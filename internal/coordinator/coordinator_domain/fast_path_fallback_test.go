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
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

type staleFastPathAnnotator struct {
	*mockAnnotator
}

func (staleFastPathAnnotator) AnnotateProjectWithCachedIntrospection(
	_ context.Context,
	_ *annotator_dto.ComponentGraph,
	_ *annotator_dto.VirtualModule,
	_ *annotator_domain.TypeResolver,
	_ ...annotator_domain.AnnotationOption,
) (*annotator_dto.ProjectAnnotationResult, *annotator_domain.IntrospectionSnapshot, *annotator_domain.CompilationLogStore, error) {
	return nil, nil, nil, fmt.Errorf("refresh: %w", annotator_domain.ErrIntrospectionStale)
}

func TestExecuteBuild_StaleFastPathFallsBackWithinTheBuild(t *testing.T) {
	t.Parallel()

	inner := &mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 1}}
	introspectionCache := newMockIntrospectionCache()
	service := newTargetedTestService(inner)
	service.annotator = staleFastPathAnnotator{mockAnnotator: inner}
	service.introspectionCache = introspectionCache

	introspectionHash, err := service.calculateIntrospectionHash(t.Context(), &coordinator_dto.BuildRequest{}, newTestSnapshot(service))
	require.NoError(t, err)
	require.NoError(t, introspectionCache.Set(t.Context(), introspectionHash, &IntrospectionCacheEntry{
		VirtualModule:  &annotator_dto.VirtualModule{},
		TypeResolver:   &annotator_domain.TypeResolver{},
		ComponentGraph: &annotator_dto.ComponentGraph{},
		Timestamp:      time.Now(),
		Version:        CurrentIntrospectionCacheVersion,
	}))

	result, err := service.executeBuild(t.Context(), "input-hash",
		&coordinator_dto.BuildRequest{CausationID: "template-edit"}, staticContents(nil), newTestSnapshot(service))

	require.NoError(t, err)
	assert.Same(t, inner.ResultToReturn, result, "the slow path produced the result")
	assert.Equal(t, 1, inner.GetCallCount(), "phase 1 ran once, in the same build")
	assert.Equal(t, uint64(1), service.FastPathFallbacks())
	assert.Equal(t, stateReady, service.GetStatus().State, "a stale fast path is not a failed build")
}
