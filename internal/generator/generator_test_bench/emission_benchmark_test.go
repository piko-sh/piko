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

//go:build bench

package generator_test_bench

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	generator_adapters_driven_code_emitter_go_literal "piko.sh/piko/internal/generator/generator_adapters/driven_code_emitter_go_literal"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_adapters"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/render/render_domain"
)

func BenchmarkComponentArtefactBuilder_Build(b *testing.B) {
	policies := map[string]generator_dto.EmissionPolicy{
		"hoisting":     generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{StaticHoisting: midend_dto.AllKinds, FoldClassObjects: midend_dto.AllKinds, FoldStyleObjects: midend_dto.AllKinds}),
		"prerendering": generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{StaticHoisting: midend_dto.AllKinds, Prerendering: midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial), FoldClassObjects: midend_dto.AllKinds, FoldStyleObjects: midend_dto.AllKinds}),
	}
	entries, err := os.ReadDir("./testdata")
	require.NoError(b, err)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		tc := testCase{Name: entry.Name(), Path: filepath.Join("./testdata", entry.Name())}
		annotation, builder := annotateForEmission(b, tc)
		for _, policyName := range []string{"hoisting", "prerendering"} {
			policy := policies[policyName]
			b.Run(tc.Name+"/"+policyName, func(b *testing.B) {
				components := len(annotation.ComponentResults)
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				var iterations int
				b.ReportAllocs()
				for b.Loop() {
					if _, _, buildErr := builder.Build(b.Context(), annotation, policy); buildErr != nil {
						b.Fatal(buildErr)
					}
					iterations++
				}
				runtime.ReadMemStats(&after)
				runs := float64(iterations) * float64(components)
				b.ReportMetric(float64(b.Elapsed().Nanoseconds())/runs, "ns/component")
				b.ReportMetric(float64(after.Mallocs-before.Mallocs)/runs, "allocs/component")
				b.ReportMetric(float64(components), "components")
			})
		}
	}
}

func annotateForEmission(b testing.TB, tc testCase) (*annotator_dto.ProjectAnnotationResult, *generator_domain.ComponentArtefactBuilder) {
	b.Helper()
	stack, _ := createServiceStack(b, tc, nil)
	var annotation *annotator_dto.ProjectAnnotationResult
	_, err := stack.generatorService.GenerateProject(b.Context(), stack.entryPoints,
		generator_domain.WithAnnotationReady(func(result *annotator_dto.ProjectAnnotationResult) {
			annotation = result
		}))
	require.NoError(b, err)
	require.NotNil(b, annotation)
	resolver := stack.generatorService.Resolver()
	factory := generator_adapters_driven_code_emitter_go_literal.NewEmitterFactory()
	builder, err := generator_domain.NewComponentArtefactBuilder(factory, midend_adapters.NewStaticRendererAdapter(render_domain.NewRenderOrchestrator(nil, nil, nil, nil)), generator_domain.DisabledPKJSEmitter(), nil, resolver.GetBaseDir(), resolver.GetModuleName())
	require.NoError(b, err)
	return annotation, builder
}

var (
	runAllocationBudgets = map[string]float64{
		"01_small_dynamic_page":      14,
		"02_medium_nested_partials":  68,
		"03_large_complex_dashboard": 109,
		"04_class_style_objects":     134,
	}
)

func TestRun_StaysWithinItsAllocationBudget(t *testing.T) {
	policy := generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{
		StaticHoisting: midend_dto.AllKinds, Prerendering: midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial), FoldClassObjects: midend_dto.AllKinds, FoldStyleObjects: midend_dto.AllKinds,
	})
	renderer := midend_adapters.NewStaticRendererAdapter(render_domain.NewRenderOrchestrator(nil, nil, nil, nil))
	deps := midend_domain.DefaultCompilerDependencies(renderer)
	midendPolicy := generator_domain.MidendPolicyFromEmissionSettings(policy.EmissionSettings)
	for fixture, budget := range runAllocationBudgets {
		t.Run(fixture, func(t *testing.T) {
			annotation, _ := annotateForEmission(t, testCase{Name: fixture, Path: filepath.Join("./testdata", fixture)})
			inputs := make([]midend_dto.CompileRequest, 0, len(annotation.ComponentResults))
			for hashedName, result := range annotation.ComponentResults {
				component := annotation.VirtualModule.ComponentsByHash[hashedName]
				inputs = append(inputs, midend_dto.CompileRequest{
					Template:      result.AnnotatedAST,
					MainComponent: component,
					Components:    annotation.VirtualModule.ComponentsByHash,
					ClientScripts: result.ClientScriptFacts,
					Policy:        midendPolicy,
					Kind:          generator_dto.ComponentKindOf(generator_dto.GenerateRequest{IsPage: component.IsPage}),
				})
			}

			allocations := testing.AllocsPerRun(20, func() {
				for _, input := range inputs {
					_, err := midend_domain.Compile(t.Context(), deps, input)
					require.NoError(t, err)
				}
			})

			t.Logf("%s: %.0f allocations per stage run over %d components", fixture, allocations, len(inputs))
			assert.LessOrEqual(t, allocations, budget)
		})
	}
}
