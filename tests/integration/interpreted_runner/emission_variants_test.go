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

package interpreted_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/piko"
	"piko.sh/piko/internal/bootstrap"
)

type emissionVariant struct {
	name         string
	hoisting     bool
	prerendering bool
	classFolding bool
	styleFolding bool
}

type emissionTarget struct {
	name   string
	target piko.EmissionTarget
}

var (
	emissionTargets = []emissionTarget{
		{name: "tree target", target: piko.TargetTree},
		{name: "html target", target: piko.TargetHTML},
	}
	emissionVariants = []emissionVariant{
		{name: "every optimisation", hoisting: true, prerendering: true, classFolding: true, styleFolding: true},
		{name: "without prerendering", hoisting: true, prerendering: false, classFolding: true, styleFolding: true},
		{name: "without hoisting or prerendering", hoisting: false, prerendering: false, classFolding: true, styleFolding: true},
		{name: "without the class fold", hoisting: true, prerendering: true, classFolding: false, styleFolding: true},
		{name: "without the style fold", hoisting: true, prerendering: true, classFolding: true, styleFolding: false},
		{name: "only hoisting and prerendering", hoisting: true, prerendering: true, classFolding: false, styleFolding: false},
		{name: "only hoisting", hoisting: true, prerendering: false, classFolding: false, styleFolding: false},
		{name: "no optimisation", hoisting: false, prerendering: false, classFolding: false, styleFolding: false},
	}
)

func TestInterpretedRunner_EmissionVariantsRenderTheGolden(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the emission variant lane in short mode")
	}
	if *updateGoldenFiles {
		t.Skip("goldens are blessed by TestInterpretedRunner_Integration only")
	}

	entries, err := os.ReadDir("testdata")
	require.NoError(t, err, "reading the testdata directory")
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		tc := testCase{Name: entry.Name(), Path: filepath.Join("testdata", entry.Name())}
		if _, statErr := os.Stat(filepath.Join(tc.Path, "golden", "golden.html")); statErr != nil {
			continue
		}
		for _, variant := range emissionVariants {
			for _, target := range emissionTargets {
				t.Run(tc.Name+"/"+variant.name+"/"+target.name, func(t *testing.T) {
					runTestCase(t, tc,
						bootstrap.WithStaticHoisting(variant.hoisting),
						piko.WithExperimentalPrerendering(variant.prerendering),
						bootstrap.WithClassObjectFolding(variant.classFolding),
						bootstrap.WithStyleObjectFolding(variant.styleFolding),
						piko.WithEmissionTarget(target.target, piko.ComponentPage, piko.ComponentPartial),
					)
				})
			}
		}
	}
}
