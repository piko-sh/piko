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

package midend_test

import (
	"context"
	"runtime"
	"testing"
	"weak"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestCollectability_CompileReleasesASTResultAndSlabs(t *testing.T) {
	for _, target := range []midend_dto.Target{midend_dto.TargetTree, midend_dto.TargetHTML} {
		t.Run(target.String(), func(t *testing.T) {
			weakInputAST, weakInputRoot, weakResult, weakTreeUnit, weakOutputRoot, weakStream := runCompileForCollectability(t, target)

			requireWeakCollected(t, "input TemplateAST", weakInputAST)
			requireWeakCollected(t, "input root TemplateNode", weakInputRoot)
			requireWeakCollected(t, "CompileResult", weakResult)
			requireWeakCollected(t, "TreeUnit", weakTreeUnit)
			requireWeakCollected(t, "slab-allocated output root TemplateNode", weakOutputRoot)
			if target == midend_dto.TargetHTML {
				requireWeakCollected(t, "StreamProgram", weakStream)
			}
		})
	}
}

func TestCollectability_DroppingResultDoesNotPinSlabsWhileInputLives(t *testing.T) {
	inputTemplate := buildRichStageTemplate()
	component := &annotator_dto.VirtualComponent{HashedName: "page_live_input", IsPage: true}
	catalogue := sampleSVGCatalogue()
	policy := midend_dto.DefaultPolicy()
	policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
	policy.VerifyAfterPasses = true
	policy.CollectRemarks = true

	weakResult, weakStream, weakSlabNode := compileAndReturnResultWeaks(t, inputTemplate, component, catalogue, policy)

	requireWeakCollected(t, "CompileResult while input stays alive", weakResult)
	requireWeakCollected(t, "StreamProgram while input stays alive", weakStream)
	requireWeakCollected(t, "rewritten slab node while input stays alive", weakSlabNode)
	runtime.KeepAlive(inputTemplate)
}

func TestCollectability_RepeatedCompileLoopHasBoundedHeapGrowth(t *testing.T) {
	const (
		warmupIterations = 25
		shortIterations  = 500
		fullIterations   = 10_000
		maxHeapGrowth    = 32 << 20
		maxObjectGrowth  = 25_000
	)
	iterations := fullIterations
	if testing.Short() {
		iterations = shortIterations
	}

	catalogue := sampleSVGCatalogue()
	renderer := newStaticRendererMock([]byte("<aside>prerendered</aside>"), nil)
	deps := midend_domain.CompilerDependencies{
		StaticRenderer: renderer,
		SVGCatalogue:   newSVGCatalogueMock(catalogue),
	}

	treePolicy := midend_dto.DefaultPolicy()
	treePolicy.Prerendering = midend_dto.KindsOf(midend_dto.ComponentPage)
	treePolicy.CollectRemarks = true
	treePolicy.VerifyAfterPasses = true

	htmlPolicy := midend_dto.DefaultPolicy()
	htmlPolicy.Targets = htmlPolicy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
	htmlPolicy.Prerendering = midend_dto.KindsOf(midend_dto.ComponentPage)
	htmlPolicy.CollectRemarks = true
	htmlPolicy.VerifyAfterPasses = true

	runOnce := func(ctx context.Context, iteration int) {
		template := buildRichStageTemplate()
		policy := htmlPolicy
		if iteration%2 == 0 {
			policy = treePolicy
		}
		result, err := midend_domain.Compile(ctx, deps, midend_dto.CompileRequest{
			Template:            template,
			MainComponent:       &annotator_dto.VirtualComponent{HashedName: "page_loop_mem", IsPage: true},
			SVGCatalogue:        catalogue,
			Policy:              policy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: true,
			I18nEnabled:         true,
		})
		require.NoError(t, err)
		require.NotNil(t, result)
	}

	for index := range warmupIterations {
		runOnce(t.Context(), index)
	}

	runtime.GC()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	for index := range iterations {
		runOnce(t.Context(), index)
	}

	runtime.GC()
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	var heapDelta uint64
	if after.HeapAlloc > before.HeapAlloc {
		heapDelta = after.HeapAlloc - before.HeapAlloc
	}
	var liveObjectDelta uint64
	if after.HeapObjects > before.HeapObjects {
		liveObjectDelta = after.HeapObjects - before.HeapObjects
	}

	t.Logf("compile cycles=%d heapDelta=%dB liveObjectDelta=%d", iterations, heapDelta, liveObjectDelta)
	require.LessOrEqual(t, heapDelta, uint64(maxHeapGrowth), "repeated compile cycles must not leak heap memory")
	require.LessOrEqual(t, liveObjectDelta, uint64(maxObjectGrowth), "repeated compile cycles must not leak live heap objects")
}

func runCompileForCollectability(
	t *testing.T,
	target midend_dto.Target,
) (
	weak.Pointer[ast_domain.TemplateAST],
	weak.Pointer[ast_domain.TemplateNode],
	weak.Pointer[midend_dto.CompileResult],
	weak.Pointer[midend_dto.TreeUnit],
	weak.Pointer[ast_domain.TemplateNode],
	weak.Pointer[midend_dto.StreamProgram],
) {
	t.Helper()

	template := buildRichStageTemplate()
	catalogue := sampleSVGCatalogue()
	renderer := newStaticRendererMock([]byte("<aside>prerendered</aside>"), nil)

	policy := midend_dto.DefaultPolicy()
	policy.Targets = policy.Targets.With(target, midend_dto.KindsOf(midend_dto.ComponentPage))
	policy.Prerendering = midend_dto.KindsOf(midend_dto.ComponentPage)
	policy.CollectRemarks = true
	policy.VerifyAfterPasses = true

	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(renderer), midend_dto.CompileRequest{
		Template:            template,
		MainComponent:       &annotator_dto.VirtualComponent{HashedName: "page_collect", IsPage: true},
		SVGCatalogue:        catalogue,
		Policy:              policy,
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: true,
		I18nEnabled:         true,
	})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, result.Tree)
	require.NotEmpty(t, result.Tree.Template.RootNodes)

	var weakStream weak.Pointer[midend_dto.StreamProgram]
	if result.Stream != nil {
		weakStream = weak.Make(result.Stream)
	}

	return weak.Make(template),
		weak.Make(template.RootNodes[0]),
		weak.Make(result),
		weak.Make(result.Tree),
		weak.Make(result.Tree.Template.RootNodes[0]),
		weakStream
}

func compileAndReturnResultWeaks(
	t *testing.T,
	inputTemplate *ast_domain.TemplateAST,
	component *annotator_dto.VirtualComponent,
	catalogue *midend_dto.SVGCatalogueSnapshot,
	policy midend_dto.Policy,
) (
	weak.Pointer[midend_dto.CompileResult],
	weak.Pointer[midend_dto.StreamProgram],
	weak.Pointer[ast_domain.TemplateNode],
) {
	t.Helper()

	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		Template:            inputTemplate,
		MainComponent:       component,
		SVGCatalogue:        catalogue,
		Policy:              policy,
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: true,
		I18nEnabled:         true,
	})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, result.Stream)
	require.NotSame(t, inputTemplate.RootNodes[0], result.Tree.Template.RootNodes[0], "first root node must be rewritten on slabs")

	return weak.Make(result), weak.Make(result.Stream), weak.Make(result.Tree.Template.RootNodes[0])
}

func requireWeakCollected[T any](t *testing.T, label string, pointer weak.Pointer[T]) {
	t.Helper()

	const maxGCRounds = 20
	for range maxGCRounds {
		runtime.GC()
		if pointer.Value() == nil {
			return
		}
		runtime.Gosched()
	}
	require.Nil(t, pointer.Value(), "%s must be reclaimed by GC once dropped", label)
}
