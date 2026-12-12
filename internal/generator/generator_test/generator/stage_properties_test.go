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
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_adapters"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/render/render_domain"
)

var (
	dumpPasses = flag.Bool("dump-passes", false, "write each component's template dump after normalisation and after each optimisation row, with the stage report, to the test's artefact directory (kept with -artefacts)")
	rowMarkers = []struct {
		row    midend_dto.PassID
		marker string
	}{
		{row: midend_dto.PassFoldClassObjects, marker: "classParts("},
		{row: midend_dto.PassFoldStyleObjects, marker: "styleDeclarations("},
		{row: midend_dto.PassHoistStaticSubtrees, marker: "[HOISTED]"},
		{row: midend_dto.PassPrerenderStaticSubtrees, marker: "[PRERENDERED "},
	}
)

func assertStageProperties(t *testing.T, policy generator_dto.EmissionPolicy, artefacts []*generator_domain.EmittedComponent) {
	t.Helper()
	for _, artefact := range artefacts {
		if artefact.Component == nil || artefact.Result == nil || artefact.Result.AnnotatedAST == nil {
			continue
		}
		component := artefact.Component
		kind := generator_dto.ComponentKindOf(generator_dto.GenerateRequest{
			IsPage: component.IsPage, IsEmail: component.IsEmail, IsPdf: component.IsPdf,
		})
		midendPolicy := generator_domain.MidendPolicyFromEmissionSettings(policy.EmissionSettings)
		require.NoError(t, midend_domain.ValidatePolicy(midendPolicy))

		req := midend_dto.CompileRequest{
			Template:      artefact.Result.AnnotatedAST,
			MainComponent: component,
			ClientScripts: artefact.Result.ClientScriptFacts,
			Policy:        midendPolicy,
			Kind:          kind,
		}
		if artefact.Result.VirtualModule != nil {
			req.Components = artefact.Result.VirtualModule.ComponentsByHash
		}
		frozen := dumpTemplate(t, req.Template)

		full := runStageWithPolicy(t, req, midendPolicy)
		assert.Equal(t, dumpTemplate(t, full.Tree.Template), dumpTemplate(t, runStageWithPolicy(t, req, midendPolicy).Tree.Template), "%s: two runs differ", component.HashedName)

		basePolicy := midendPolicy
		basePolicy.StaticHoisting = midend_dto.NoKinds
		basePolicy.Prerendering = midend_dto.NoKinds
		basePolicy.FoldClassObjects = midend_dto.NoKinds
		basePolicy.FoldStyleObjects = midend_dto.NoKinds

		previous := runStageWithPolicy(t, req, basePolicy)
		stages := []stageDump{{name: "normalise", result: previous}}
		prefix := basePolicy
		for _, row := range rowMarkers {
			if !passEnabledForKind(midendPolicy, row.row, kind) {
				continue
			}
			prefix = enablePassForKind(prefix, row.row, kind)
			current := runStageWithPolicy(t, req, prefix)
			assertRowShowsAndKeepsEarlierRows(t, component.HashedName, row.row, previous, current)
			stages = append(stages, stageDump{name: string(row.row), result: current})
			previous = current
		}
		assert.Equal(t, dumpTemplate(t, full.Tree.Template), dumpTemplate(t, previous.Tree.Template), "%s: the rows applied one by one differ from one run", component.HashedName)

		assert.Equal(t, frozen, dumpTemplate(t, req.Template), "%s: the stage wrote the shared annotated template", component.HashedName)
		for _, row := range rowMarkers {
			assert.NotContains(t, frozen, row.marker, "%s: an annotated template carries a stage form", component.HashedName)
		}
		if *dumpPasses {
			writeStageDumps(t, component.HashedName, stages)
		}
	}
}

type stageDump struct {
	result *midend_dto.CompileResult
	name   string
}

func passEnabledForKind(policy midend_dto.Policy, id midend_dto.PassID, kind midend_dto.ComponentKind) bool {
	if policy.IsPassDisabled(id) {
		return false
	}
	switch id {
	case midend_dto.PassFoldClassObjects:
		return policy.FoldClassObjects.Has(kind)
	case midend_dto.PassFoldStyleObjects:
		return policy.FoldStyleObjects.Has(kind)
	case midend_dto.PassHoistStaticSubtrees:
		return policy.StaticHoisting.Has(kind)
	case midend_dto.PassPrerenderStaticSubtrees:
		return policy.Prerendering.Has(kind)
	default:
		return false
	}
}

func enablePassForKind(policy midend_dto.Policy, id midend_dto.PassID, kind midend_dto.ComponentKind) midend_dto.Policy {
	kinds := midend_dto.KindsOf(kind)
	switch id {
	case midend_dto.PassFoldClassObjects:
		policy.FoldClassObjects |= kinds
	case midend_dto.PassFoldStyleObjects:
		policy.FoldStyleObjects |= kinds
	case midend_dto.PassHoistStaticSubtrees:
		policy.StaticHoisting |= kinds
	case midend_dto.PassPrerenderStaticSubtrees:
		policy.Prerendering |= kinds
	}
	return policy
}

func passRewrites(result *midend_dto.CompileResult, id midend_dto.PassID) int {
	for _, report := range result.PassReports {
		if report.Pass == id {
			return report.Rewrites
		}
	}
	return 0
}

func assertRowShowsAndKeepsEarlierRows(t *testing.T, componentName string, row midend_dto.PassID, before, after *midend_dto.CompileResult) {
	t.Helper()
	beforeDump, afterDump := dumpTemplate(t, before.Tree.Template), dumpTemplate(t, after.Tree.Template)
	if rewrites := passRewrites(after, row); rewrites > 0 {
		assert.NotEqual(t, beforeDump, afterDump, "%s: row %s reports %d rewrites but the tree did not change", componentName, row, rewrites)
	} else {
		assert.Equal(t, beforeDump, afterDump, "%s: row %s reports no rewrite but the tree changed", componentName, row)
	}
	for _, earlier := range rowMarkers {
		if earlier.row == row {
			break
		}
		assert.Equal(t, strings.Count(beforeDump, earlier.marker), strings.Count(afterDump, earlier.marker), "%s: row %s changed the result of row %s", componentName, row, earlier.row)
		assert.Equal(t, passRewrites(before, earlier.row), passRewrites(after, earlier.row))
	}
}

func runStageWithPolicy(t *testing.T, req midend_dto.CompileRequest, policy midend_dto.Policy) *midend_dto.CompileResult {
	t.Helper()
	req.Policy = policy
	renderer := midend_adapters.NewStaticRendererAdapter(render_domain.NewRenderOrchestrator(nil, nil, nil, nil))
	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(renderer), req)
	require.NoError(t, err)
	return result
}

func dumpTemplate(t *testing.T, template *ast_domain.TemplateAST) string {
	t.Helper()
	return ast_domain.DumpAST(t.Context(), template)
}

func writeStageDumps(t *testing.T, componentName string, stages []stageDump) {
	t.Helper()
	directory := filepath.Join(t.ArtifactDir(), componentName)
	require.NoError(t, os.MkdirAll(directory, 0o750))
	for index, stage := range stages {
		content := fmt.Sprintf("%s\nreports %+v\n", dumpTemplate(t, stage.result.Tree.Template), stage.result.PassReports)
		path := filepath.Join(directory, fmt.Sprintf("%02d-%s.dump", index, stage.name))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	t.Logf("optimisation dumps of %s in %s", componentName, directory)
}
