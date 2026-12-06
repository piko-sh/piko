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

package generator_domain

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/workbudget"
)

func missingResultProject(componentCount int) *annotator_dto.ProjectAnnotationResult {
	components := make(map[string]*annotator_dto.VirtualComponent, componentCount)
	for index := range componentCount {
		hashedName := fmt.Sprintf("hash_%02d", index)
		components[hashedName] = &annotator_dto.VirtualComponent{
			HashedName: hashedName,
			Source:     &annotator_dto.ParsedComponent{SourcePath: fmt.Sprintf("/test/pages/page%02d.pk", index)},
		}
	}
	return &annotator_dto.ProjectAnnotationResult{
		VirtualModule:    &annotator_dto.VirtualModule{ComponentsByHash: components},
		ComponentResults: map[string]*annotator_dto.AnnotationResult{},
	}
}

func TestWithWorkBudgetSetsTheEmissionBudget(t *testing.T) {
	t.Parallel()

	budget := workbudget.New(2, 0)
	options := &generatorServiceOptions{}
	WithWorkBudget(budget)(options)
	assert.Same(t, budget, options.workBudget)
}

func TestEmissionTakesSlotsFromTheBudget(t *testing.T) {
	t.Parallel()

	budget := workbudget.New(3, 0)
	s := newTestService(func(s *generatorService) { s.workBudget = budget })

	artefactMap, err := emitEveryComponentAtJoin(t.Context(), s, missingResultProject(12))
	require.NoError(t, err)
	stored := 0
	artefactMap.Range(func(_, value any) bool {
		_, isErr := value.(error)
		assert.True(t, isErr)
		stored++
		return true
	})
	assert.Equal(t, 12, stored)
	assert.Equal(t, uint64(12), budget.Stats().BackgroundAcquired)
	assert.LessOrEqual(t, budget.Stats().PeakInUse, 3)
}

func TestEmissionStopsWhenCancelled(t *testing.T) {
	t.Parallel()

	s := newTestService(func(s *generatorService) { s.workBudget = workbudget.New(1, 0) })
	cause := errors.New("build abandoned")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	_, err := emitEveryComponentAtJoin(ctx, s, missingResultProject(3))
	require.ErrorIs(t, err, cause)
}
