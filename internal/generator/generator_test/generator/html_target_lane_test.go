// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

package generator_test

import (
	"bytes"
	"flag"
	"go/format"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

var (
	htmlTargetLane = flag.Bool("html-target-lane", false, "generate every golden on the html target and log the share of nodes left to islands; it is off by default because the package already runs close to go test's default timeout")
)

func htmlTargetPolicy() generator_dto.EmissionPolicy {
	settings := productionGoldenSettings()
	settings.Targets = settings.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial))
	return generator_dto.ProductionPolicy(settings)
}

func TestGeneratorService_HTMLTargetLowersEveryGolden(t *testing.T) {
	if !*htmlTargetLane {
		t.Skip("skipping the html target golden lane; run with -html-target-lane")
	}
	resetGoldenCaches()

	var (
		mutex sync.Mutex
		total generator_dto.EmissionStats
	)
	t.Cleanup(func() {
		nodes := total.HTMLLoweredNodes + total.HTMLIslandNodes
		if nodes == 0 {
			return
		}
		t.Logf("html target over the goldens: %d islands; %d of %d nodes (%.1f%%) in islands; %d components kept on the tree by a cache policy",
			total.HTMLIslands, total.HTMLIslandNodes, nodes, 100*float64(total.HTMLIslandNodes)/float64(nodes), total.HTMLCachePolicyFallbacks)
	})

	for _, tc := range goldenTestCases(t) {
		t.Run(tc.Name, func(t *testing.T) {
			stats := runHTMLTargetCase(t, tc)
			mutex.Lock()
			total = total.Add(stats)
			mutex.Unlock()
		})
	}
}

func runHTMLTargetCase(t *testing.T, tc testCase) generator_dto.EmissionStats {
	t.Helper()
	spec := loadTestSpec(t, tc)
	stack := newGoldenStack(t, filepath.Join(tc.Path, "src"), spec, htmlTargetPolicy())

	staged, err := stack.generatorService.GenerateProject(t.Context(), stack.entryPoints)
	artefacts, _ := stagedOutput(staged)
	if spec.ShouldError {
		require.Error(t, err, "the html target must reject what the tree target rejects")
		return generator_dto.EmissionStats{}
	}
	require.NoError(t, err)

	for _, artefact := range artefacts {
		component := artefact.Component
		if component == nil || !bytes.Contains(artefact.Content, []byte("func BuildAST(")) {
			continue
		}
		if artefact.EmissionStats.HTMLCachePolicyFallbacks > 0 {
			continue
		}
		require.Contains(t, string(artefact.Content), ".SetDirectBody(", "%s is lowered to a compiled body", component.HashedName)
		_, fmtErr := format.Source(artefact.Content)
		require.NoError(t, fmtErr, "gofmt of the html target output for %s", component.HashedName)
	}
	return generator_domain.SumEmissionStats(artefacts)
}
