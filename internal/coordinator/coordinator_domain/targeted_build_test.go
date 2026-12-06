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

package coordinator_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

var (
	targetedTestAll = []annotator_dto.EntryPoint{
		{Path: "test-module/pages/index.pk", IsPage: true},
		{Path: "test-module/pages/about.pk", IsPage: true},
		{Path: "test-module/partials/card.pk"},
	}
	targetedTestSubset = []annotator_dto.EntryPoint{
		{Path: "test-module/pages/about.pk", IsPage: true},
	}
)

func newTargetedTestService(annotator *mockAnnotator) *coordinatorService {
	return newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:                         func() string { return "/project" },
			GetModuleNameFunc:                      func() string { return "test-module" },
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)
}

func TestBuildRequest_IntrospectionEntryPoints(t *testing.T) {
	t.Parallel()

	full := &coordinator_dto.BuildRequest{EntryPoints: targetedTestAll}
	assert.False(t, full.IsTargeted())
	assert.Equal(t, targetedTestAll, full.IntrospectionEntryPoints())

	extra := annotator_dto.EntryPoint{Path: "test-module/pages/new.pk", IsPage: true}
	targeted := &coordinator_dto.BuildRequest{
		EntryPoints:    append([]annotator_dto.EntryPoint{extra}, targetedTestSubset...),
		AllEntryPoints: targetedTestAll,
		Kind:           coordinator_dto.RequestTargeted,
	}
	require.True(t, targeted.IsTargeted())
	assert.Equal(t, append(append([]annotator_dto.EntryPoint{}, targetedTestAll...), extra), targeted.IntrospectionEntryPoints(),
		"introspection covers the full set plus any requested entry point it lacks, each once")

	var missing *coordinator_dto.BuildRequest
	assert.False(t, missing.IsTargeted())
}

func TestExecuteSlowPathBuild_TargetedIntrospectsTheUnion(t *testing.T) {
	t.Parallel()

	annotator := &mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{}}
	service := newTargetedTestService(annotator)

	request := &coordinator_dto.BuildRequest{
		CausationID:    "targeted:pages/about.pk",
		EntryPoints:    targetedTestSubset,
		AllEntryPoints: targetedTestAll,
		Kind:           coordinator_dto.RequestTargeted,
	}
	_, err := service.executeSlowPathBuild(t.Context(), request, nil, "input-hash", tier1CacheResult{}, 0, nil)
	require.NoError(t, err)

	entryPoints, optionCount := annotator.lastPhase1Call()
	assert.Equal(t, targetedTestAll, entryPoints,
		"Phase 1 must run over the whole project so the cached introspection is complete")
	assert.Equal(t, 2, optionCount, "annotation must be scoped to the requested entry points and release templates")

	untargeted := &coordinator_dto.BuildRequest{EntryPoints: targetedTestSubset}
	_, err = service.executeSlowPathBuild(t.Context(), untargeted, nil, "input-hash-2", tier1CacheResult{}, 0, nil)
	require.NoError(t, err)

	entryPoints, optionCount = annotator.lastPhase1Call()
	assert.Equal(t, targetedTestSubset, entryPoints)
	assert.Equal(t, 1, optionCount, "every build releases templates")
}

func TestMarkReady_TargetedBuildKeepsTheLastFullResult(t *testing.T) {
	t.Parallel()

	service := newTargetedTestService(&mockAnnotator{})
	notifications, unsubscribe := service.Subscribe("targeted-test")
	t.Cleanup(unsubscribe)

	full := &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 3}
	service.markReady(t.Context(), full, "full-build", false)
	require.Same(t, full, (<-notifications).Result)

	subset := &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 1}
	service.markReady(t.Context(), subset, "targeted:pages/about.pk", true)

	status := service.GetStatus()
	assert.Equal(t, stateReady, status.State)
	assert.Same(t, full, status.Result, "a targeted result covers only part of the project")
	last, ok := service.GetLastSuccessfulBuild()
	require.True(t, ok)
	assert.Same(t, full, last)

	notification := <-notifications
	assert.Same(t, subset, notification.Result, "targeted results are still published")
	assert.True(t, notification.Targeted)
}

func TestCheckCacheHit_TargetedHitKeepsTheLastFullResult(t *testing.T) {
	t.Parallel()

	service := newTargetedTestService(&mockAnnotator{})
	full := &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 3}
	service.markReady(t.Context(), full, "full-build", false)

	subset := &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 1}
	cache, ok := service.cache.(*mockCache)
	require.True(t, ok)
	require.NoError(t, cache.Set(t.Context(), "subset-hash", subset))

	hit, _ := service.checkCacheHit(t.Context(), noopSpan(), &preparedSources{inputHash: "subset-hash", generation: coordinator_dto.BuildGeneration{Seq: 1, Kind: coordinator_dto.RequestFull}}, coordinator_dto.NewTargetedBuild(targetedTestSubset, targetedTestAll, "").BuildRequest())

	assert.Same(t, subset, hit.Result)
	assert.Same(t, full, service.GetStatus().Result)
}

func TestEditorTargetedAnalysisLeavesTheLastSuccessfulResult(t *testing.T) {
	t.Parallel()

	service := newTargetedTestService(&mockAnnotator{})
	full := &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 3}
	service.updateStatus(t.Context(), stateReady, full, nil, "full-build")

	subset := &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 1}
	cache, ok := service.cache.(*mockCache)
	require.True(t, ok)
	require.NoError(t, cache.Set(t.Context(), "editor-subset-hash", subset))

	request := coordinator_dto.NewEditorTargetedAnalysis(targetedTestSubset, targetedTestAll, nil, "editor").BuildRequest()
	hit, _ := service.checkCacheHit(t.Context(), noopSpan(), &preparedSources{inputHash: "editor-subset-hash", generation: coordinator_dto.BuildGeneration{Seq: 1, Kind: coordinator_dto.RequestFull}}, request)

	assert.Same(t, subset, hit.Result)
	last, found := service.GetLastSuccessfulBuild()
	require.True(t, found)
	assert.Same(t, full, last, "a scoped editor analysis must not replace the last full result")
}

func TestFullEditorAnalysisIsNotKeptAsTheLastResult(t *testing.T) {
	t.Parallel()

	service := newTargetedTestService(&mockAnnotator{})
	full := &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 3}
	service.updateStatus(t.Context(), stateReady, full, nil, "full-build")
	notifications, unsubscribe := service.Subscribe("editor-test")
	defer unsubscribe()

	editor := &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 3}
	service.markReadyFor(t.Context(), editor, coordinator_dto.NewEditorAnalysis(targetedTestAll, nil, "editor").BuildRequest())

	last, found := service.GetLastSuccessfulBuild()
	require.True(t, found)
	assert.Same(t, full, last, "a full editor analysis must not replace the last full result")
	assert.Same(t, full, service.GetStatus().Result)
	assert.Equal(t, stateReady, service.GetStatus().State)
	notification := <-notifications
	assert.Same(t, editor, notification.Result, "subscribers still hear of the editor analysis")
	assert.False(t, notification.Targeted)
}

func TestKeepsResultOnlyDropsFullEditorAnalyses(t *testing.T) {
	t.Parallel()

	assert.False(t, keepsResult(coordinator_dto.NewEditorAnalysis(targetedTestAll, nil, "editor").BuildRequest()))
	assert.True(t, keepsResult(coordinator_dto.NewEditorTargetedAnalysis(targetedTestSubset, targetedTestAll, nil, "editor").BuildRequest()))
	assert.True(t, keepsResult(coordinator_dto.NewTargetedBuild(targetedTestSubset, targetedTestAll, "").BuildRequest()))
	assert.True(t, keepsResult(&coordinator_dto.BuildRequest{}))
}
