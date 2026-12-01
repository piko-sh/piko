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
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

type mockDiagnosticOutput struct {
	Diagnostics []*ast_domain.Diagnostic
	Calls       int
	IsError     bool
}

func (m *mockDiagnosticOutput) OutputDiagnostics(diagnostics []*ast_domain.Diagnostic, _ map[string][]byte, isError bool) {
	m.Calls++
	m.Diagnostics = diagnostics
	m.IsError = isError
}

func TestOutputDiagnosticsIfPresent(t *testing.T) {
	t.Run("returns false when build result is nil", func(t *testing.T) {
		s := &coordinatorService{}
		result := s.outputDiagnosticsIfPresent(t.Context(), nil, nil, nil)
		assert.False(t, result)
	})

	t.Run("returns false when diagnostics are empty", func(t *testing.T) {
		s := &coordinatorService{}
		buildResult := &annotator_dto.ProjectAnnotationResult{}
		result := s.outputDiagnosticsIfPresent(t.Context(), buildResult, nil, nil)
		assert.False(t, result)
	})

	t.Run("outputs diagnostics as errors when build failed", func(t *testing.T) {
		diagOutput := &mockDiagnosticOutput{}
		s := &coordinatorService{
			diagnosticOutput: diagOutput,
		}
		buildResult := &annotator_dto.ProjectAnnotationResult{
			AllDiagnostics: []*ast_domain.Diagnostic{
				{Message: "test error"},
			},
		}
		buildErr := errors.New("build failed")

		result := s.outputDiagnosticsIfPresent(t.Context(), buildResult, buildErr, nil)

		assert.True(t, result)
		assert.Equal(t, 1, diagOutput.Calls)
		assert.True(t, diagOutput.IsError)
		assert.Len(t, diagOutput.Diagnostics, 1)
	})

	t.Run("outputs diagnostics as warnings when build succeeded", func(t *testing.T) {
		diagOutput := &mockDiagnosticOutput{}
		s := &coordinatorService{
			diagnosticOutput: diagOutput,
		}
		buildResult := &annotator_dto.ProjectAnnotationResult{
			AllDiagnostics: []*ast_domain.Diagnostic{
				{Message: "test warning"},
			},
		}

		result := s.outputDiagnosticsIfPresent(t.Context(), buildResult, nil, nil)

		assert.True(t, result)
		assert.Equal(t, 1, diagOutput.Calls)
		assert.False(t, diagOutput.IsError)
	})

	t.Run("handles nil diagnostic output gracefully", func(t *testing.T) {
		s := &coordinatorService{}
		buildResult := &annotator_dto.ProjectAnnotationResult{
			AllDiagnostics: []*ast_domain.Diagnostic{
				{Message: "test diagnostic"},
			},
		}

		result := s.outputDiagnosticsIfPresent(t.Context(), buildResult, nil, nil)
		assert.True(t, result)
	})
}

func TestTier1CacheResult(t *testing.T) {
	t.Run("correctly represents cache miss", func(t *testing.T) {
		result := tier1CacheResult{
			scriptHashes:      map[string]string{"file.pk": "hash1"},
			entry:             nil,
			introspectionHash: "abc123",
			useFastPath:       false,
		}

		assert.False(t, result.useFastPath)
		assert.Nil(t, result.entry)
		assert.NotEmpty(t, result.introspectionHash)
	})

	t.Run("correctly represents cache hit", func(t *testing.T) {
		entry := &IntrospectionCacheEntry{
			Version:   1,
			Timestamp: time.Now(),
		}
		result := tier1CacheResult{
			scriptHashes:      map[string]string{"file.pk": "hash1"},
			entry:             entry,
			introspectionHash: "abc123",
			useFastPath:       true,
		}

		assert.True(t, result.useFastPath)
		assert.NotNil(t, result.entry)
	})
}

func TestCacheIntrospectionResults(t *testing.T) {
	t.Run("does nothing when introspection hash is empty", func(t *testing.T) {
		cache := newMockIntrospectionCache()
		s := &coordinatorService{
			introspectionCache: cache,
		}

		tier1Result := tier1CacheResult{}

		s.cacheIntrospectionResults(
			t.Context(),
			tier1Result,
			&annotator_dto.ComponentGraph{},
			&annotator_dto.VirtualModule{},
			&annotator_domain.TypeResolver{},
		)

		assert.Equal(t, 0, cache.setCalls)
	})

	t.Run("does nothing when script hashes are nil", func(t *testing.T) {
		cache := newMockIntrospectionCache()
		s := &coordinatorService{
			introspectionCache: cache,
		}

		tier1Result := tier1CacheResult{
			introspectionHash: "hash123",
			scriptHashes:      nil,
		}

		s.cacheIntrospectionResults(
			t.Context(),
			tier1Result,
			&annotator_dto.ComponentGraph{},
			&annotator_dto.VirtualModule{},
			&annotator_domain.TypeResolver{},
		)

		assert.Equal(t, 0, cache.setCalls)
	})

	t.Run("does nothing when component graph is nil", func(t *testing.T) {
		cache := newMockIntrospectionCache()
		s := &coordinatorService{
			introspectionCache: cache,
		}

		tier1Result := tier1CacheResult{
			introspectionHash: "hash123",
			scriptHashes:      map[string]string{"file.pk": "hash"},
		}

		s.cacheIntrospectionResults(
			t.Context(),
			tier1Result,
			nil,
			&annotator_dto.VirtualModule{},
			&annotator_domain.TypeResolver{},
		)

		assert.Equal(t, 0, cache.setCalls)
	})

	t.Run("caches results when all parameters are valid", func(t *testing.T) {
		cache := newMockIntrospectionCache()
		s := &coordinatorService{
			introspectionCache: cache,
		}

		tier1Result := tier1CacheResult{
			introspectionHash: "hash123",
			scriptHashes:      map[string]string{"file.pk": "scripthash"},
		}

		s.cacheIntrospectionResults(
			t.Context(),
			tier1Result,
			&annotator_dto.ComponentGraph{},
			&annotator_dto.VirtualModule{},
			&annotator_domain.TypeResolver{},
		)

		assert.Equal(t, 1, cache.setCalls)
	})
}

func TestBuildWaiter(t *testing.T) {
	t.Run("done channel signals completion", func(t *testing.T) {
		waiter := &buildWaiter{
			done: make(chan struct{}),
		}

		go func() {
			waiter.result = &annotator_dto.ProjectAnnotationResult{}
			close(waiter.done)
		}()

		select {
		case <-waiter.done:
			assert.NotNil(t, waiter.result)
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for completion")
		}
	})

	t.Run("captures error on failure", func(t *testing.T) {
		waiter := &buildWaiter{
			done: make(chan struct{}),
		}

		expectedErr := errors.New("build failed")

		go func() {
			waiter.err = expectedErr
			close(waiter.done)
		}()

		select {
		case <-waiter.done:
			assert.ErrorIs(t, waiter.err, expectedErr)
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for completion")
		}
	})
}

func TestIntrospectionCacheEntry_MatchesScriptHashes(t *testing.T) {
	t.Run("returns true for matching hashes", func(t *testing.T) {
		entry := &IntrospectionCacheEntry{
			ScriptHashes: map[string]string{
				"file1.pk": "hash1",
				"file2.pk": "hash2",
			},
		}

		currentHashes := map[string]string{
			"file1.pk": "hash1",
			"file2.pk": "hash2",
		}

		assert.True(t, entry.MatchesScriptHashes(currentHashes))
	})

	t.Run("returns false when hashes differ", func(t *testing.T) {
		entry := &IntrospectionCacheEntry{
			ScriptHashes: map[string]string{
				"file1.pk": "hash1",
				"file2.pk": "hash2",
			},
		}

		currentHashes := map[string]string{
			"file1.pk": "hash1",
			"file2.pk": "different_hash",
		}

		assert.False(t, entry.MatchesScriptHashes(currentHashes))
	})

	t.Run("returns false when file count differs", func(t *testing.T) {
		entry := &IntrospectionCacheEntry{
			ScriptHashes: map[string]string{
				"file1.pk": "hash1",
				"file2.pk": "hash2",
			},
		}

		currentHashes := map[string]string{
			"file1.pk": "hash1",
		}

		assert.False(t, entry.MatchesScriptHashes(currentHashes))
	})

	t.Run("returns false when file is missing from current", func(t *testing.T) {
		entry := &IntrospectionCacheEntry{
			ScriptHashes: map[string]string{
				"file1.pk": "hash1",
				"file2.pk": "hash2",
			},
		}

		currentHashes := map[string]string{
			"file1.pk": "hash1",
			"file3.pk": "hash3",
		}

		assert.False(t, entry.MatchesScriptHashes(currentHashes))
	})

	t.Run("returns true for both empty", func(t *testing.T) {
		entry := &IntrospectionCacheEntry{
			ScriptHashes: map[string]string{},
		}

		currentHashes := map[string]string{}

		assert.True(t, entry.MatchesScriptHashes(currentHashes))
	})

	t.Run("returns false when entry script hashes are nil", func(t *testing.T) {
		entry := &IntrospectionCacheEntry{}

		assert.False(t, entry.MatchesScriptHashes(nil))
	})
}

func TestFailedBuild_KeepsTheLastSuccessfulResult(t *testing.T) {
	h := newTestHarness(t)
	defer h.service.Shutdown(context.Background())
	ctx := t.Context()

	good := &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 2}
	h.service.updateStatus(ctx, stateReady, good, nil, "good-build")

	partial := &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 1}
	_, err := h.service.handleSemanticError(ctx, &annotator_domain.SemanticError{}, partial, nil, nil,
		&coordinator_dto.BuildRequest{EntryPoints: h.entryPoints, CausationID: "failed-build"})
	_, isSemantic := errors.AsType[*annotator_domain.SemanticError](err)
	require.True(t, isSemantic, "the build fails with the semantic error")

	last, ok := h.service.GetLastSuccessfulBuild()
	require.True(t, ok)
	assert.Same(t, good, last, "GetLastSuccessfulBuild must return the previous successful result")
}
