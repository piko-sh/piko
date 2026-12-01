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
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/workbudget"
)

func TestRequestPriorityFollowsTheRequestKind(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		request  *coordinator_dto.BuildRequest
		expected workbudget.Priority
	}{
		{name: "editor analysis", request: &coordinator_dto.BuildRequest{Kind: coordinator_dto.RequestEditor}, expected: workbudget.PriorityEditor},
		{name: "targeted editor analysis", request: &coordinator_dto.BuildRequest{Kind: coordinator_dto.RequestEditorTargeted}, expected: workbudget.PriorityEditor},
		{name: "full build", request: &coordinator_dto.BuildRequest{Kind: coordinator_dto.RequestFull}, expected: workbudget.PriorityBackground},
		{name: "targeted build", request: &coordinator_dto.BuildRequest{Kind: coordinator_dto.RequestTargeted}, expected: workbudget.PriorityBackground},
		{name: "kind left unset", request: &coordinator_dto.BuildRequest{}, expected: workbudget.PriorityBackground},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.expected, requestPriority(testCase.request))
		})
	}
}

type priorityRecordingAnnotator struct {
	*mockAnnotator
	budget *workbudget.Budget
}

func (a *priorityRecordingAnnotator) RunPhase1IntrospectionAndAnnotate(
	ctx context.Context,
	entryPoints []annotator_dto.EntryPoint,
	opts ...annotator_domain.AnnotationOption,
) (*annotator_domain.Phase1Result, error) {
	release, err := a.budget.AcquireSlot(ctx)
	if err != nil {
		return nil, err
	}
	release()
	return a.mockAnnotator.RunPhase1IntrospectionAndAnnotate(ctx, entryPoints, opts...)
}

func TestExecuteBuildRunsTheAnnotatorAtTheRequestPriority(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		request  *coordinator_dto.BuildRequest
		expected workbudget.Priority
	}{
		{name: "editor analysis", request: coordinator_dto.NewEditorAnalysis(targetedTestAll, nil, "editor").BuildRequest(), expected: workbudget.PriorityEditor},
		{name: "full build", request: coordinator_dto.NewFullBuild(targetedTestAll, "dev").BuildRequest(), expected: workbudget.PriorityBackground},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			annotator := &priorityRecordingAnnotator{
				mockAnnotator: &mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{}},
				budget:        workbudget.New(1, 0),
			}
			service := newCoordinatorService(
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
			loadContents := func(context.Context) (map[string][]byte, error) { return map[string][]byte{}, nil }

			_, _ = service.executeBuild(t.Context(), "priority-hash", testCase.request, loadContents, newTestSnapshot(service))
			stats := annotator.budget.Stats()
			require.Equal(t, uint64(1), stats.EditorAcquired+stats.BackgroundAcquired)
			if testCase.expected == workbudget.PriorityEditor {
				assert.Equal(t, uint64(1), stats.EditorAcquired)
			} else {
				assert.Equal(t, uint64(1), stats.BackgroundAcquired)
			}
		})
	}
}
