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
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

type releasedAnnotator struct {
	*mockAnnotator
	release chan struct{}
}

func (a *releasedAnnotator) RunPhase1IntrospectionAndAnnotate(
	ctx context.Context,
	entryPoints []annotator_dto.EntryPoint,
	opts ...annotator_domain.AnnotationOption,
) (*annotator_domain.Phase1Result, error) {
	select {
	case <-a.release:
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
	return a.mockAnnotator.RunPhase1IntrospectionAndAnnotate(ctx, entryPoints, opts...)
}

func noopSpan() trace.Span {
	_, span := noop.NewTracerProvider().Tracer("test").Start(context.Background(), "test")
	return span
}

func TestGetOrBuildProject_NoEntryPoints(t *testing.T) {
	t.Parallel()

	annotator := &mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{}}
	cache := newMockCache()
	introspectionCache := newMockIntrospectionCache()
	fsReader := &mockFSReader{Files: make(map[string][]byte)}
	resolver := &resolver_domain.MockResolver{
		GetBaseDirFunc:    func() string { return "/project" },
		GetModuleNameFunc: func() string { return "test-module" },
	}
	service := newCoordinatorService(annotator, cache, introspectionCache, fsReader, resolver, applyCoordinatorOptions())

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	result, err := service.GetOrBuildProject(ctx, coordinator_dto.NewFullBuild(nil, ""))

	require.NoError(t, err)
	assert.Nil(t, result, "an empty entry-point set must short-circuit to a nil result without enqueuing a build")
}

func TestWithMaxBuildWaitDuration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		duration time.Duration
		want     time.Duration
	}{
		{
			name:     "positive duration is applied",
			duration: 60 * time.Second,
			want:     60 * time.Second,
		},
		{
			name:     "zero duration is ignored",
			duration: 0,
			want:     defaultMaxBuildWaitDuration,
		},
		{
			name:     "negative duration is ignored",
			duration: -5 * time.Second,
			want:     defaultMaxBuildWaitDuration,
		},
		{
			name:     "very small positive duration is applied",
			duration: 1 * time.Millisecond,
			want:     1 * time.Millisecond,
		},
		{
			name:     "very large duration is applied",
			duration: 24 * time.Hour,
			want:     24 * time.Hour,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := applyCoordinatorOptions(WithMaxBuildWaitDuration(tt.duration))
			assert.Equal(t, tt.want, opts.maxBuildWaitDuration)
		})
	}
}

func TestWithMaxBuildWaitDuration_PropagatedToService(t *testing.T) {
	t.Parallel()

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithMaxBuildWaitDuration(45*time.Second)),
	)

	assert.Equal(t, 45*time.Second, service.maxBuildWaitDuration)
}

func TestNewService_ReturnsCoordinatorService(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)

	service := NewService(
		t.Context(),
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		WithBaseDirSandbox(sandbox),
		WithDebounceDuration(100*time.Millisecond),
		WithMaxBuildWaitDuration(10*time.Second),
	)

	require.NotNil(t, service)
	concrete, ok := service.(*coordinatorService)
	require.True(t, ok, "NewService should return *coordinatorService")
	assert.Equal(t, 100*time.Millisecond, concrete.debounceDuration)
	assert.Equal(t, 10*time.Second, concrete.maxBuildWaitDuration)

	service.Shutdown(t.Context())
}

func TestNewService_BuildLoopIsRunning(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)

	service := NewService(
		t.Context(),
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		WithBaseDirSandbox(sandbox),
	)

	concrete, ok := service.(*coordinatorService)
	if !ok {
		t.Fatal("expected *coordinatorService")
	}

	concrete.Shutdown(t.Context())
}

func TestNewService_WithAllOptions(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	fhCache := newMockFileHashCache()
	diagOut := &mockDiagnosticOutput{}
	mockClock := clock.NewMockClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

	service := NewService(
		t.Context(),
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		WithBaseDirSandbox(sandbox),
		WithFileHashCache(fhCache),
		WithDiagnosticOutput(diagOut),
		WithDebounceDuration(200*time.Millisecond),
		WithMaxBuildWaitDuration(5*time.Second),
		withClock(mockClock),
	)

	concrete, ok := service.(*coordinatorService)
	if !ok {
		t.Fatal("expected *coordinatorService")
	}
	assert.Same(t, fhCache, concrete.fileHashCache)
	assert.Same(t, diagOut, concrete.diagnosticOutput)
	assert.Same(t, sandbox, concrete.baseDirSandbox)
	assert.Equal(t, 200*time.Millisecond, concrete.debounceDuration)
	assert.Equal(t, 5*time.Second, concrete.maxBuildWaitDuration)

	service.Shutdown(t.Context())
}

func TestCheckCacheHit_Hit(t *testing.T) {
	t.Parallel()

	expected := &annotator_dto.ProjectAnnotationResult{}
	cache := newMockCache()
	cache.setArgs["test-hash"] = expected

	service := newCoordinatorService(
		&mockAnnotator{},
		cache,
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	buildOpts := &coordinator_dto.BuildRequest{}
	buildOpts.CausationID = "cause-1"

	outcome, hit := service.checkCacheHit(t.Context(), noopSpan(), &preparedSources{inputHash: "test-hash", generation: coordinator_dto.BuildGeneration{Seq: 1, Kind: coordinator_dto.RequestFull}}, buildOpts)

	require.True(t, hit)
	assert.Same(t, expected, outcome.Result)
	assert.False(t, outcome.Generation.IsZero(), "a served hit is numbered")
	assert.Equal(t, stateReady, service.GetStatus().State)
}

func TestCheckCacheHit_Miss(t *testing.T) {
	t.Parallel()

	cache := newMockCache()

	service := newCoordinatorService(
		&mockAnnotator{},
		cache,
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	buildOpts := &coordinator_dto.BuildRequest{}

	outcome, hit := service.checkCacheHit(t.Context(), noopSpan(), &preparedSources{inputHash: "nonexistent-hash", generation: coordinator_dto.BuildGeneration{Seq: 1, Kind: coordinator_dto.RequestFull}}, buildOpts)

	assert.False(t, hit)
	assert.Nil(t, outcome.Result)
}

func TestCheckCacheHit_CacheError(t *testing.T) {
	t.Parallel()

	cache := newMockCache()
	cache.getError = errors.New("cache unavailable")

	service := newCoordinatorService(
		&mockAnnotator{},
		cache,
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	buildOpts := &coordinator_dto.BuildRequest{}

	outcome, hit := service.checkCacheHit(t.Context(), noopSpan(), &preparedSources{inputHash: "test-hash", generation: coordinator_dto.BuildGeneration{Seq: 1, Kind: coordinator_dto.RequestFull}}, buildOpts)

	assert.False(t, hit)
	assert.Nil(t, outcome.Result)
}

func TestCheckTier1Cache_CacheMiss(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte(`<script lang="go">
package pages
</script>`))

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte(`<script lang="go">
package pages
</script>`),
		},
	}

	introCache := newMockIntrospectionCache()

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		introCache,
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	request := &coordinator_dto.BuildRequest{
		CausationID:   "cause-1",
		EntryPoints:   []annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}},
		Resolver:      nil,
		FaultTolerant: false,
	}

	result := service.checkTier1Cache(t.Context(), noopSpan(), request, newTestSnapshot(service))

	assert.False(t, result.useFastPath)
	assert.Nil(t, result.entry)
	assert.NotEmpty(t, result.introspectionHash)
}

func TestCheckTier1Cache_CacheHit_MatchingHashes(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte(`<script lang="go">
package pages
</script>`))

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte(`<script lang="go">
package pages
</script>`),
		},
	}

	introCache := newMockIntrospectionCache()

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		introCache,
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	request := &coordinator_dto.BuildRequest{
		CausationID:   "",
		EntryPoints:   []annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}},
		Resolver:      nil,
		FaultTolerant: false,
	}

	firstResult := service.checkTier1Cache(t.Context(), noopSpan(), request, newTestSnapshot(service))
	require.False(t, firstResult.useFastPath)

	entry := &IntrospectionCacheEntry{
		VirtualModule: &annotator_dto.VirtualModule{},
		TypeResolver:  &annotator_domain.TypeResolver{},
		ComponentGraph: &annotator_dto.ComponentGraph{
			PathToHashedName: map[string]string{"/project/pages/index.pk": "pages_index"},
		},
		Timestamp: time.Now(),
		Version:   CurrentIntrospectionCacheVersion,
	}
	err := introCache.Set(t.Context(), firstResult.introspectionHash, entry)
	require.NoError(t, err)

	secondResult := service.checkTier1Cache(t.Context(), noopSpan(), request, newTestSnapshot(service))

	assert.True(t, secondResult.useFastPath)
	assert.NotNil(t, secondResult.entry)
	assert.Same(t, entry, secondResult.entry)
}

func TestCheckTier1Cache_CacheHit_SubsetGraphIsStale(t *testing.T) {
	t.Parallel()

	const (
		indexSource = "<script lang=\"go\">\npackage pages\n</script>"
		aboutSource = "<script lang=\"go\">\npackage about\n</script>"
	)

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte(indexSource))
	sandbox.AddFile("pages/about.pk", []byte(aboutSource))

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte(indexSource),
			"/project/pages/about.pk": []byte(aboutSource),
		},
	}

	introCache := newMockIntrospectionCache()

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		introCache,
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				if after, ok := strings.CutPrefix(importPath, "test-module/"); ok {
					return filepath.Join("/project", after), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	request := &coordinator_dto.BuildRequest{
		EntryPoints: []annotator_dto.EntryPoint{
			{Path: "test-module/pages/index.pk", IsPage: true},
			{Path: "test-module/pages/about.pk", IsPage: true},
			{Path: "test-module/pages/blog/{slug}.pk", IsPage: true, VirtualPageSource: &annotator_dto.VirtualPageSource{}},
		},
	}

	firstResult := service.checkTier1Cache(t.Context(), noopSpan(), request, newTestSnapshot(service))
	require.False(t, firstResult.useFastPath)

	subsetEntry := &IntrospectionCacheEntry{
		VirtualModule: &annotator_dto.VirtualModule{},
		TypeResolver:  &annotator_domain.TypeResolver{},
		ComponentGraph: &annotator_dto.ComponentGraph{
			PathToHashedName: map[string]string{"/project/pages/index.pk": "pages_index"},
		},
		Timestamp: time.Now(),
		Version:   CurrentIntrospectionCacheVersion,
	}
	require.NoError(t, introCache.Set(t.Context(), firstResult.introspectionHash, subsetEntry))

	subsetResult := service.checkTier1Cache(t.Context(), noopSpan(), request, newTestSnapshot(service))

	assert.False(t, subsetResult.useFastPath, "a graph built from a subset of the entry points must not serve the fast path")
	assert.Nil(t, subsetResult.entry)
	assert.Equal(t, firstResult.introspectionHash, subsetResult.introspectionHash,
		"the slow path must still be able to overwrite the subset entry under the same hash")

	fullEntry := &IntrospectionCacheEntry{
		VirtualModule: &annotator_dto.VirtualModule{},
		TypeResolver:  &annotator_domain.TypeResolver{},
		ComponentGraph: &annotator_dto.ComponentGraph{
			PathToHashedName: map[string]string{
				"/project/pages/index.pk": "pages_index",
				"/project/pages/about.pk": "pages_about",
			},
		},
		Timestamp: time.Now(),
		Version:   CurrentIntrospectionCacheVersion,
	}
	require.NoError(t, introCache.Set(t.Context(), firstResult.introspectionHash, fullEntry))

	fullResult := service.checkTier1Cache(t.Context(), noopSpan(), request, newTestSnapshot(service))

	assert.True(t, fullResult.useFastPath, "a graph covering every file-backed entry point must serve the fast path")
	assert.Same(t, fullEntry, fullResult.entry)
}

func TestCheckTier1Cache_CacheHit_StaleHashes(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte(`<script lang="go">
package pages
</script>`))

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte(`<script lang="go">
package pages
</script>`),
		},
	}

	introCache := newMockIntrospectionCache()

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		introCache,
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	request := &coordinator_dto.BuildRequest{
		CausationID:   "",
		EntryPoints:   []annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}},
		Resolver:      nil,
		FaultTolerant: false,
	}

	firstResult := service.checkTier1Cache(t.Context(), noopSpan(), request, newTestSnapshot(service))

	entry := &IntrospectionCacheEntry{
		VirtualModule:  &annotator_dto.VirtualModule{},
		TypeResolver:   &annotator_domain.TypeResolver{},
		ComponentGraph: &annotator_dto.ComponentGraph{},
		Timestamp:      time.Now(),
		Version:        CurrentIntrospectionCacheVersion,
	}
	err := introCache.Set(t.Context(), firstResult.introspectionHash, entry)
	require.NoError(t, err)

	secondResult := service.checkTier1Cache(t.Context(), noopSpan(), request, newTestSnapshot(service))

	assert.False(t, secondResult.useFastPath)
	assert.Nil(t, secondResult.entry)
	assert.NotEmpty(t, secondResult.introspectionHash)
}

func TestCheckTier1Cache_IntrospectionCacheError(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte(`<script lang="go">
package pages
</script>`))

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte(`<script lang="go">
package pages
</script>`),
		},
	}

	failCache := &failingIntrospectionCache{setErr: errors.New("broken")}

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		failCache,
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	request := &coordinator_dto.BuildRequest{
		CausationID:   "",
		EntryPoints:   []annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}},
		Resolver:      nil,
		FaultTolerant: false,
	}

	result := service.checkTier1Cache(t.Context(), noopSpan(), request, newTestSnapshot(service))

	assert.False(t, result.useFastPath)
	assert.Nil(t, result.entry)
}

func TestCalculateHashForBuild_Success(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte("content"))

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte("content"),
		},
	}

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/index.pk", IsPage: true},
	}
	buildOpts := &coordinator_dto.BuildRequest{}

	hash, err := service.calculateHashForBuild(t.Context(), noopSpan(), requestWithEntryPoints(buildOpts, entryPoints))

	require.NoError(t, err)
	assert.NotEmpty(t, hash)
}

func TestCalculateHashForBuild_ContextCancelled(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(fmt.Errorf("test: simulating cancelled context"))

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/missing.pk", IsPage: true},
	}
	buildOpts := &coordinator_dto.BuildRequest{}

	_, err := service.calculateHashForBuild(ctx, noopSpan(), requestWithEntryPoints(buildOpts, entryPoints))

	assert.Error(t, err)
}

func TestCalculateInputHash_Success(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte("content"))

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte("content"),
		},
	}

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/index.pk", IsPage: true},
	}

	hash, contents, err := service.calculateInputHash(t.Context(), &coordinator_dto.BuildRequest{EntryPoints: entryPoints, Kind: coordinator_dto.RequestFull})

	require.NoError(t, err)
	assert.NotEmpty(t, hash)
	assert.NotEmpty(t, contents)
	assert.Contains(t, contents, "/project/pages/index.pk")
}

func TestCalculateInputHash_Deterministic(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte("deterministic content"))

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte("deterministic content"),
		},
	}

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/index.pk", IsPage: true},
	}

	hash1, _, err1 := service.calculateInputHash(t.Context(), &coordinator_dto.BuildRequest{EntryPoints: entryPoints, Kind: coordinator_dto.RequestFull})
	hash2, _, err2 := service.calculateInputHash(t.Context(), &coordinator_dto.BuildRequest{EntryPoints: entryPoints, Kind: coordinator_dto.RequestFull})

	require.NoError(t, err1)
	require.NoError(t, err2)
	assert.Equal(t, hash1, hash2)
}

func TestCalculateInputHash_ChangedContent(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte("original"))

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte("original"),
		},
	}

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/index.pk", IsPage: true},
	}

	hash1, _, err1 := service.calculateInputHash(t.Context(), &coordinator_dto.BuildRequest{EntryPoints: entryPoints, Kind: coordinator_dto.RequestFull})
	require.NoError(t, err1)

	fsReader.Files["/project/pages/index.pk"] = []byte("modified content")

	hash2, _, err2 := service.calculateInputHash(t.Context(), &coordinator_dto.BuildRequest{EntryPoints: entryPoints, Kind: coordinator_dto.RequestFull})
	require.NoError(t, err2)

	assert.NotEqual(t, hash1, hash2)
}

func TestCalculateIntrospectionHash_Success(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	rootDir := sandbox.AddFile(".", nil)
	rootDir.StatInfo = mockDirStatInfo{}
	sandbox.AddFile("pages/index.pk", []byte(`<script lang="go">
package pages
</script>
<template><div>hello</div></template>`))

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte(`<script lang="go">
package pages
</script>
<template><div>hello</div></template>`),
		},
	}

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)
	service.baseDirSandboxPath = "/project"

	buildOpts := &coordinator_dto.BuildRequest{}

	hash, err := service.calculateIntrospectionHash(t.Context(), buildOpts, newTestSnapshot(service))

	require.NoError(t, err)
	assert.NotEmpty(t, hash)
}

func TestCalculateIntrospectionHash_TemplateChangeDoesNotAffectHash(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte(`<script lang="go">
package pages
</script>
<template><div>version 1</div></template>`))

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte(`<script lang="go">
package pages
</script>
<template><div>version 1</div></template>`),
		},
	}

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	buildOpts := &coordinator_dto.BuildRequest{}

	hash1, err1 := service.calculateIntrospectionHash(t.Context(), buildOpts, newTestSnapshot(service))
	require.NoError(t, err1)

	fsReader.Files["/project/pages/index.pk"] = []byte(`<script lang="go">
package pages
</script>
<template><div>version 2 changed</div></template>`)

	hash2, err2 := service.calculateIntrospectionHash(t.Context(), buildOpts, newTestSnapshot(service))
	require.NoError(t, err2)

	assert.Equal(t, hash1, hash2, "introspection hash should not change when only template changes")
}

func TestWaitForBuildResult_ContextCancelled(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte("content"))

	service := newCoordinatorService(
		&mockAnnotator{BuildDelay: 5 * time.Second, ResultToReturn: &annotator_dto.ProjectAnnotationResult{}},
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte("content"),
			},
		},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(
			WithBaseDirSandbox(sandbox),
			WithMaxBuildWaitDuration(10*time.Second),
		),
	)

	service.startBuildLoop(t.Context())
	defer service.Shutdown(context.Background())

	ctx, cancel := context.WithCancelCause(t.Context())

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/index.pk", IsPage: true},
	}

	var wg sync.WaitGroup
	var result *annotator_dto.ProjectAnnotationResult
	var waitErr error

	wg.Go(func() {
		var outcome coordinator_dto.BuildOutcome
		outcome, waitErr = service.waitForBuildResult(ctx, &preparedSources{inputHash: "test-hash"}, coordinator_dto.NewFullBuild(entryPoints, "").BuildRequest())
		result = outcome.Result
	})

	time.Sleep(50 * time.Millisecond)
	cancel(fmt.Errorf("test: simulating cancelled context"))
	wg.Wait()

	assert.Error(t, waitErr)
	assert.ErrorIs(t, waitErr, context.Canceled)
	assert.Nil(t, result)
}

func TestWaitForBuildResult_Timeout(t *testing.T) {
	t.Parallel()

	mockClock := clock.NewMockClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	annotator := &releasedAnnotator{mockAnnotator: &mockAnnotator{}, release: make(chan struct{})}

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte("content"))

	service := newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte("content"),
			},
		},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(
			WithBaseDirSandbox(sandbox),
			WithMaxBuildWaitDuration(100*time.Millisecond),
			withClock(mockClock),
		),
	)

	service.startBuildLoop(t.Context())
	defer service.Shutdown(context.Background())
	defer close(annotator.release)

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/index.pk", IsPage: true},
	}

	var wg sync.WaitGroup
	var waitErr error

	baseline := mockClock.TimerCount()
	wg.Go(func() {
		_, waitErr = service.waitForBuildResult(t.Context(), &preparedSources{inputHash: "timeout-hash"}, coordinator_dto.NewFullBuild(entryPoints, "").BuildRequest())
	})

	require.True(t, mockClock.AwaitTimerSetup(baseline, 10*time.Second), "the wait arms its deadline")
	mockClock.Advance(200 * time.Millisecond)

	wg.Wait()

	assert.Error(t, waitErr)
	assert.ErrorIs(t, waitErr, context.DeadlineExceeded)
}

func TestExecuteBuild_Tier2CacheHit(t *testing.T) {
	t.Parallel()

	expected := &annotator_dto.ProjectAnnotationResult{}
	cache := newMockCache()
	cache.setArgs["input-hash"] = expected

	service := newCoordinatorService(
		&mockAnnotator{},
		cache,
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	request := &coordinator_dto.BuildRequest{
		CausationID:   "test-cause",
		EntryPoints:   nil,
		Resolver:      nil,
		FaultTolerant: false,
	}

	result, err := service.executeBuild(t.Context(), "input-hash", request, staticContents(nil), newTestSnapshot(service))

	require.NoError(t, err)
	assert.Same(t, expected, result)
	assert.Equal(t, stateReady, service.GetStatus().State)
}

func TestExecuteBuild_Tier2CacheError(t *testing.T) {
	t.Parallel()

	cache := newMockCache()
	cache.getError = errors.New("cache backend error")

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte(`<script lang="go">
package pages
</script>`))

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte(`<script lang="go">
package pages
</script>`),
		},
	}

	annotator := &mockAnnotator{
		ResultToReturn: &annotator_dto.ProjectAnnotationResult{},
	}

	service := newCoordinatorService(
		annotator,
		cache,
		newMockIntrospectionCache(),
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	request := &coordinator_dto.BuildRequest{
		CausationID:   "test",
		EntryPoints:   []annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}},
		Resolver:      nil,
		FaultTolerant: false,
	}

	allSourceContents := map[string][]byte{
		"/project/pages/index.pk": []byte(`<script lang="go">
package pages
</script>`),
	}

	result, err := service.executeBuild(t.Context(), "missing-hash", request, staticContents(allSourceContents), newTestSnapshot(service))

	require.NoError(t, err)
	assert.NotNil(t, result)
}

func TestExecuteSlowPathBuild_Success(t *testing.T) {
	t.Parallel()

	expected := &annotator_dto.ProjectAnnotationResult{}
	annotator := &mockAnnotator{
		ResultToReturn: expected,
	}

	cache := newMockCache()
	introCache := newMockIntrospectionCache()

	service := newCoordinatorService(
		annotator,
		cache,
		introCache,
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	request := &coordinator_dto.BuildRequest{
		CausationID:   "slow-path-test",
		EntryPoints:   nil,
		Resolver:      nil,
		FaultTolerant: false,
	}

	tier1Result := tier1CacheResult{}

	allSourceContents := map[string][]byte{
		"/project/pages/index.pk": []byte("content"),
	}

	result, err := service.executeSlowPathBuild(
		t.Context(),
		request,
		allSourceContents,
		"test-input-hash",
		tier1Result, 0, nil,
	)

	require.NoError(t, err)
	assert.Same(t, expected, result)
	assert.Equal(t, stateReady, service.GetStatus().State)
	assert.Equal(t, 1, cache.setCalls, "result should be cached in Tier 2")
}

func TestExecuteSlowPathBuild_AnnotatorError(t *testing.T) {
	t.Parallel()

	annotator := &mockAnnotator{
		ErrorToReturn: errors.New("annotator failed"),
	}

	service := newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	request := &coordinator_dto.BuildRequest{
		CausationID:   "fail-test",
		EntryPoints:   nil,
		Resolver:      nil,
		FaultTolerant: false,
	}

	tier1Result := tier1CacheResult{}

	result, err := service.executeSlowPathBuild(
		t.Context(),
		request,
		nil,
		"hash",
		tier1Result, 0, nil,
	)

	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Equal(t, stateFailed, service.GetStatus().State)
}

func TestExecuteSlowPathBuild_SemanticError(t *testing.T) {
	t.Parallel()

	semErr := annotator_domain.NewSemanticError([]*ast_domain.Diagnostic{
		{Message: "type error", SourcePath: "/test.pk"},
	})
	logStore := annotator_domain.NewCompilationLogStore(false, "", slog.LevelDebug)

	annotator := &mockAnnotatorWithSemanticError{
		partialResult: &annotator_dto.ProjectAnnotationResult{
			ComponentResults: map[string]*annotator_dto.AnnotationResult{},
		},
		semanticErr: semErr,
		logs:        logStore,
	}

	service := newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	request := &coordinator_dto.BuildRequest{
		CausationID:   "sem-err-test",
		EntryPoints:   nil,
		Resolver:      nil,
		FaultTolerant: true,
	}

	tier1Result := tier1CacheResult{}

	allSourceContents := map[string][]byte{
		"/test.pk": []byte("content"),
	}

	result, err := service.executeSlowPathBuild(
		t.Context(),
		request,
		allSourceContents,
		"hash",
		tier1Result, 0, nil,
	)

	assert.Error(t, err)
	assert.NotNil(t, result, "should return partial result on semantic error")
	assert.Equal(t, stateFailed, service.GetStatus().State)
}

func TestExecuteSlowPathBuild_WithFaultTolerance(t *testing.T) {
	t.Parallel()

	expected := &annotator_dto.ProjectAnnotationResult{}
	annotator := &mockAnnotator{
		ResultToReturn: expected,
	}

	service := newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	request := &coordinator_dto.BuildRequest{
		CausationID:   "ft-test",
		EntryPoints:   nil,
		Resolver:      nil,
		FaultTolerant: true,
	}

	tier1Result := tier1CacheResult{}

	result, err := service.executeSlowPathBuild(
		t.Context(),
		request,
		nil,
		"hash",
		tier1Result, 0, nil,
	)

	require.NoError(t, err)
	assert.Same(t, expected, result)
}

func TestExecuteSlowPathBuild_WithResolverOverride(t *testing.T) {
	t.Parallel()

	expected := &annotator_dto.ProjectAnnotationResult{}
	annotator := &mockAnnotator{
		ResultToReturn: expected,
	}

	overrideResolver := &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/other" }}

	service := newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	request := &coordinator_dto.BuildRequest{
		CausationID:   "resolver-test",
		EntryPoints:   nil,
		Resolver:      overrideResolver,
		FaultTolerant: false,
	}

	tier1Result := tier1CacheResult{}

	result, err := service.executeSlowPathBuild(
		t.Context(),
		request,
		nil,
		"hash",
		tier1Result, 0, nil,
	)

	require.NoError(t, err)
	assert.Same(t, expected, result)
}

func TestExecuteSlowPathBuild_CachesIntrospectionResults(t *testing.T) {
	t.Parallel()

	expected := &annotator_dto.ProjectAnnotationResult{}
	annotator := &mockAnnotator{
		ResultToReturn: expected,
	}

	introCache := newMockIntrospectionCache()

	service := newCoordinatorService(
		annotator,
		newMockCache(),
		introCache,
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	request := &coordinator_dto.BuildRequest{
		CausationID:   "cache-intro-test",
		EntryPoints:   nil,
		Resolver:      nil,
		FaultTolerant: false,
	}

	tier1Result := tier1CacheResult{
		entry:             nil,
		introspectionHash: "intro-hash-123",
		useFastPath:       false,
	}

	result, err := service.executeSlowPathBuild(
		t.Context(),
		request,
		nil,
		"input-hash",
		tier1Result, 0, nil,
	)

	require.NoError(t, err)
	assert.Same(t, expected, result)

}

func TestExecutePartialBuild_Success(t *testing.T) {
	t.Parallel()

	expected := &annotator_dto.ProjectAnnotationResult{}
	cache := newMockCache()

	annotator := &mockAnnotatorWithCachedIntrospection{
		resultToReturn: expected,
	}

	service := newCoordinatorService(
		annotator,
		cache,
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	entry := &IntrospectionCacheEntry{
		VirtualModule:  &annotator_dto.VirtualModule{},
		TypeResolver:   &annotator_domain.TypeResolver{},
		ComponentGraph: &annotator_dto.ComponentGraph{},
		Timestamp:      time.Now(),
		Version:        CurrentIntrospectionCacheVersion,
	}

	request := &coordinator_dto.BuildRequest{
		CausationID:   "partial-build",
		EntryPoints:   nil,
		Resolver:      nil,
		FaultTolerant: false,
	}

	allSourceContents := map[string][]byte{
		"/project/pages/index.pk": []byte("content"),
	}

	result, err := service.executePartialBuild(
		t.Context(),
		tier1CacheResult{entry: entry, introspectionHash: "", useFastPath: true},
		request,
		allSourceContents,
		"full-hash-123", 0, nil,
	)

	require.NoError(t, err)
	assert.Same(t, expected, result)
	assert.Equal(t, stateReady, service.GetStatus().State)
	assert.Equal(t, 1, cache.setCalls, "result should be cached")
}

func TestExecutePartialBuild_AnnotatorError(t *testing.T) {
	t.Parallel()

	annotator := &mockAnnotatorWithCachedIntrospection{
		errorToReturn: errors.New("partial build failed"),
	}

	service := newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	entry := &IntrospectionCacheEntry{
		VirtualModule:  &annotator_dto.VirtualModule{},
		TypeResolver:   &annotator_domain.TypeResolver{},
		ComponentGraph: &annotator_dto.ComponentGraph{},
		Timestamp:      time.Now(),
		Version:        CurrentIntrospectionCacheVersion,
	}

	request := &coordinator_dto.BuildRequest{
		CausationID:   "fail",
		EntryPoints:   nil,
		Resolver:      nil,
		FaultTolerant: false,
	}

	result, err := service.executePartialBuild(
		t.Context(),
		tier1CacheResult{entry: entry, introspectionHash: "", useFastPath: true},
		request,
		nil,
		"hash", 0, nil,
	)

	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Equal(t, stateFailed, service.GetStatus().State)
}

func TestExecutePartialBuild_SemanticError(t *testing.T) {
	t.Parallel()

	semErr := annotator_domain.NewSemanticError([]*ast_domain.Diagnostic{
		{Message: "type mismatch", SourcePath: "/comp.pk"},
	})
	logStore := annotator_domain.NewCompilationLogStore(false, "", slog.LevelDebug)

	partialResult := &annotator_dto.ProjectAnnotationResult{
		ComponentResults: map[string]*annotator_dto.AnnotationResult{},
	}

	annotator := &mockAnnotatorWithCachedIntrospection{
		resultToReturn: partialResult,
		errorToReturn:  semErr,
		logsToReturn:   logStore,
	}

	service := newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	entry := &IntrospectionCacheEntry{
		VirtualModule:  &annotator_dto.VirtualModule{},
		TypeResolver:   &annotator_domain.TypeResolver{},
		ComponentGraph: &annotator_dto.ComponentGraph{},
		Timestamp:      time.Now(),
		Version:        CurrentIntrospectionCacheVersion,
	}

	request := &coordinator_dto.BuildRequest{
		CausationID:   "sem-err",
		EntryPoints:   nil,
		Resolver:      nil,
		FaultTolerant: true,
	}

	result, err := service.executePartialBuild(
		t.Context(),
		tier1CacheResult{entry: entry, introspectionHash: "", useFastPath: true},
		request,
		map[string][]byte{"/comp.pk": []byte("content")},
		"hash", 0, nil,
	)

	assert.Error(t, err)
	assert.NotNil(t, result, "should return partial result on semantic error")
}

func TestRequestRebuild_ImmediateTrigger(t *testing.T) {
	t.Parallel()

	mockClock := clock.NewMockClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(
			WithDebounceDuration(100*time.Millisecond),
			withClock(mockClock),
		),
	)

	service.lanes.primary.lastTriggerTime = mockClock.Now().Add(-200 * time.Millisecond)

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/index.pk", IsPage: true},
	}

	service.RequestRebuild(t.Context(), coordinator_dto.NewFullBuild(entryPoints, "immediate"))

	select {
	case <-service.lanes.primary.rebuildSignal:
	case <-time.After(time.Second):
		t.Fatal("expected the build loop to be signalled immediately")
	}

	request, _, found := service.lanes.primary.takeNextPendingBuild()
	require.True(t, found, "expected a queued build request")
	require.NotNil(t, request)
	assert.Equal(t, "immediate", request.CausationID)
}

func TestRequestRebuild_DebouncedTrigger(t *testing.T) {
	t.Parallel()

	mockClock := clock.NewMockClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(
			WithDebounceDuration(500*time.Millisecond),
			withClock(mockClock),
		),
	)

	service.lanes.primary.lastTriggerTime = mockClock.Now().Add(-100 * time.Millisecond)

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/index.pk", IsPage: true},
	}

	baseline := mockClock.TimerCount()
	service.RequestRebuild(t.Context(), coordinator_dto.NewFullBuild(entryPoints, "debounced"))

	mockClock.AwaitTimerSetup(baseline, 2*time.Second)

	assert.Equal(t, stateBuilding, service.GetStatus().State)

	select {
	case <-service.lanes.primary.rebuildSignal:
		t.Fatal("did not expect a wake signal before the debounce elapsed")
	default:
	}

	mockClock.Advance(600 * time.Millisecond)

	select {
	case <-service.lanes.primary.rebuildSignal:
	case <-time.After(2 * time.Second):
		t.Fatal("expected a wake signal after debounce")
	}

	request, _, found := service.lanes.primary.takeNextPendingBuild()
	require.True(t, found, "expected a queued build request after debounce")
	require.NotNil(t, request)
	assert.Equal(t, "debounced", request.CausationID)
}

func TestRequestRebuild_ReplacesDebounceTimer(t *testing.T) {
	t.Parallel()

	mockClock := clock.NewMockClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(
			WithDebounceDuration(500*time.Millisecond),
			withClock(mockClock),
		),
	)

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/index.pk", IsPage: true},
	}

	service.lanes.primary.lastTriggerTime = mockClock.Now().Add(-100 * time.Millisecond)

	baseline := mockClock.TimerCount()

	service.RequestRebuild(t.Context(), coordinator_dto.NewFullBuild(entryPoints, "first"))
	mockClock.AwaitTimerSetup(baseline, 2*time.Second)

	baseline = mockClock.TimerCount()

	service.RequestRebuild(t.Context(), coordinator_dto.NewFullBuild(entryPoints, "second"))
	mockClock.AwaitTimerSetup(baseline, 2*time.Second)

	request := onlyPendingBuild(t, service)
	assert.Equal(t, "second", request.CausationID)
}

func TestRequestRebuild_TrailingTimerTakesDebounceLock(t *testing.T) {
	t.Parallel()

	const debounce = 500 * time.Millisecond
	entryPoints := []annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}

	for range 10 {
		mockClock := clock.NewMockClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		start := mockClock.Now()

		service := newCoordinatorService(
			&mockAnnotator{},
			newMockCache(),
			newMockIntrospectionCache(),
			&mockFSReader{Files: make(map[string][]byte)},
			&resolver_domain.MockResolver{
				GetBaseDirFunc:                         func() string { return "/project" },
				GetModuleNameFunc:                      func() string { return "test-module" },
				ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
			},
			applyCoordinatorOptions(
				WithDebounceDuration(debounce),
				withClock(mockClock),
			),
		)
		service.lanes.primary.lastTriggerTime = start.Add(-100 * time.Millisecond)

		baseline := mockClock.TimerCount()
		service.RequestRebuild(t.Context(), coordinator_dto.NewFullBuild(entryPoints, "first"))
		mockClock.AwaitTimerSetup(baseline, 2*time.Second)

		var wg sync.WaitGroup
		wg.Go(func() { mockClock.Advance(debounce + 100*time.Millisecond) })
		wg.Go(func() {
			service.RequestRebuild(t.Context(), coordinator_dto.NewFullBuild(entryPoints, "second"))
		})
		wg.Wait()

		mockClock.Advance(2 * debounce)

		service.lanes.primary.debounceMutex.Lock()
		lastTrigger := service.lanes.primary.lastTriggerTime
		service.lanes.primary.debounceMutex.Unlock()
		assert.False(t, lastTrigger.Before(start.Add(debounce)),
			"the trailing-edge timer must record when it fired")
	}
}

func TestRequestRebuild_WithFaultTolerance(t *testing.T) {
	t.Parallel()

	mockClock := clock.NewMockClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(
			WithDebounceDuration(100*time.Millisecond),
			withClock(mockClock),
		),
	)

	service.lanes.primary.lastTriggerTime = mockClock.Now().Add(-200 * time.Millisecond)

	service.RequestRebuild(
		t.Context(),
		coordinator_dto.NewEditorAnalysis([]annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}, nil, "ft-rebuild"),
	)

	request := onlyPendingBuild(t, service)
	assert.True(t, request.FaultTolerant)
	assert.Equal(t, "ft-rebuild", request.CausationID)
}

func TestBuildLoop_NilRequest(t *testing.T) {
	t.Parallel()

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	service.startBuildLoop(t.Context())

	service.triggerBuild(t.Context(), nil)

	time.Sleep(50 * time.Millisecond)

	close(service.shutdown)
	service.wg.Wait()
}

func TestBuildLoop_ProcessesBuildRequest(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte("content"))

	expected := &annotator_dto.ProjectAnnotationResult{}
	annotator := &mockAnnotator{ResultToReturn: expected}

	service := newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte("content"),
			},
		},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	service.startBuildLoop(t.Context())

	request := &coordinator_dto.BuildRequest{
		EntryPoints: []annotator_dto.EntryPoint{
			{Path: "test-module/pages/index.pk", IsPage: true},
		},
		CausationID:   "loop-test",
		Resolver:      nil,
		FaultTolerant: false,
	}

	service.triggerBuild(t.Context(), request)

	time.Sleep(200 * time.Millisecond)

	assert.True(t, annotator.GetCallCount() >= 1)

	close(service.shutdown)
	service.wg.Wait()
}

func TestBuildLoop_BuildError(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte("content"))

	annotator := &mockAnnotator{
		ErrorToReturn: errors.New("build failed"),
	}

	service := newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte("content"),
			},
		},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	service.startBuildLoop(t.Context())

	request := &coordinator_dto.BuildRequest{
		EntryPoints: []annotator_dto.EntryPoint{
			{Path: "test-module/pages/index.pk", IsPage: true},
		},
		CausationID:   "err-test",
		Resolver:      nil,
		FaultTolerant: false,
	}

	service.triggerBuild(t.Context(), request)

	time.Sleep(200 * time.Millisecond)

	close(service.shutdown)
	service.wg.Wait()

}

func TestGetOrBuildProject_CacheHitPath(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte("content"))

	expected := &annotator_dto.ProjectAnnotationResult{}
	cache := newMockCache()

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte("content"),
		},
	}

	service := newCoordinatorService(
		&mockAnnotator{},
		cache,
		newMockIntrospectionCache(),
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/index.pk", IsPage: true},
	}
	hash, _, err := service.calculateInputHash(t.Context(), &coordinator_dto.BuildRequest{EntryPoints: entryPoints, Kind: coordinator_dto.RequestFull})
	require.NoError(t, err)

	cache.setArgs[hash] = expected

	service.startBuildLoop(t.Context())
	defer service.Shutdown(context.Background())

	result, err := service.GetOrBuildProject(t.Context(), coordinator_dto.NewFullBuild(entryPoints, ""))

	require.NoError(t, err)
	assert.Same(t, expected, result)
	assert.Equal(t, stateReady, service.GetStatus().State)
}

func TestGetResult_SlowPath_FallsBackToGetOrBuildProject(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte("content"))

	expected := &annotator_dto.ProjectAnnotationResult{}
	annotator := &mockAnnotator{ResultToReturn: expected}
	cache := newMockCache()

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte("content"),
		},
	}

	service := newCoordinatorService(
		annotator,
		cache,
		newMockIntrospectionCache(),
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	service.startBuildLoop(t.Context())
	defer service.Shutdown(context.Background())

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/index.pk", IsPage: true},
	}

	result, err := service.LastResultOrBuild(t.Context(), coordinator_dto.NewFullBuild(entryPoints, ""))

	require.NoError(t, err)
	assert.Same(t, expected, result)
}

type mockAnnotatorWithSemanticError struct {
	partialResult *annotator_dto.ProjectAnnotationResult
	semanticErr   *annotator_domain.SemanticError
	logs          *annotator_domain.CompilationLogStore
}

func (m *mockAnnotatorWithSemanticError) AnnotateProject(
	_ context.Context,
	_ []annotator_dto.EntryPoint,
	_ ...annotator_domain.AnnotationOption,
) (*annotator_dto.ProjectAnnotationResult, *annotator_domain.CompilationLogStore, error) {
	return m.partialResult, m.logs, m.semanticErr
}

func (m *mockAnnotatorWithSemanticError) RunPhase1IntrospectionAndAnnotate(
	_ context.Context,
	_ []annotator_dto.EntryPoint,
	_ ...annotator_domain.AnnotationOption,
) (*annotator_domain.Phase1Result, error) {
	if m.semanticErr != nil {
		return &annotator_domain.Phase1Result{
			Annotations: m.partialResult,
			Logs:        m.logs,
		}, m.semanticErr
	}
	return &annotator_domain.Phase1Result{
		Annotations: m.partialResult,
		Logs:        m.logs,
	}, nil
}

func (m *mockAnnotatorWithSemanticError) AnnotateProjectWithCachedIntrospection(
	_ context.Context,
	_ *annotator_dto.ComponentGraph,
	_ *annotator_dto.VirtualModule,
	_ *annotator_domain.TypeResolver,
	_ ...annotator_domain.AnnotationOption,
) (*annotator_dto.ProjectAnnotationResult, *annotator_domain.IntrospectionSnapshot, *annotator_domain.CompilationLogStore, error) {
	return nil, nil, nil, errors.New("not implemented")
}

type mockAnnotatorWithCachedIntrospection struct {
	resultToReturn   *annotator_dto.ProjectAnnotationResult
	errorToReturn    error
	logsToReturn     *annotator_domain.CompilationLogStore
	snapshotToReturn *annotator_domain.IntrospectionSnapshot
}

func (m *mockAnnotatorWithCachedIntrospection) AnnotateProject(
	_ context.Context,
	_ []annotator_dto.EntryPoint,
	_ ...annotator_domain.AnnotationOption,
) (*annotator_dto.ProjectAnnotationResult, *annotator_domain.CompilationLogStore, error) {
	return nil, nil, errors.New("not implemented")
}

func (m *mockAnnotatorWithCachedIntrospection) RunPhase1IntrospectionAndAnnotate(
	_ context.Context,
	_ []annotator_dto.EntryPoint,
	_ ...annotator_domain.AnnotationOption,
) (*annotator_domain.Phase1Result, error) {
	return nil, errors.New("not implemented")
}

func (m *mockAnnotatorWithCachedIntrospection) AnnotateProjectWithCachedIntrospection(
	_ context.Context,
	_ *annotator_dto.ComponentGraph,
	_ *annotator_dto.VirtualModule,
	_ *annotator_domain.TypeResolver,
	_ ...annotator_domain.AnnotationOption,
) (*annotator_dto.ProjectAnnotationResult, *annotator_domain.IntrospectionSnapshot, *annotator_domain.CompilationLogStore, error) {
	logs := m.logsToReturn
	if logs == nil {
		logs = annotator_domain.NewCompilationLogStore(false, "", slog.LevelDebug)
	}
	return m.resultToReturn, m.snapshotToReturn, logs, m.errorToReturn
}

func TestExecutePartialBuild_StoresForkedSnapshotInTier1(t *testing.T) {
	t.Parallel()

	const introspectionHash = "introspection-hash"

	newEntry := func() *IntrospectionCacheEntry {
		return &IntrospectionCacheEntry{
			VirtualModule:  &annotator_dto.VirtualModule{},
			TypeResolver:   &annotator_domain.TypeResolver{},
			ComponentGraph: &annotator_dto.ComponentGraph{},
			Timestamp:      time.Now(),
			Version:        CurrentIntrospectionCacheVersion,
		}
	}

	run := func(t *testing.T, entry *IntrospectionCacheEntry, snapshot *annotator_domain.IntrospectionSnapshot, hash string) *mockIntrospectionCache {
		t.Helper()
		introCache := newMockIntrospectionCache()
		service := newCoordinatorService(
			&mockAnnotatorWithCachedIntrospection{
				resultToReturn:   &annotator_dto.ProjectAnnotationResult{ComponentResults: map[string]*annotator_dto.AnnotationResult{}},
				snapshotToReturn: snapshot,
			},
			newMockCache(),
			introCache,
			&mockFSReader{Files: make(map[string][]byte)},
			&resolver_domain.MockResolver{
				GetBaseDirFunc:                         func() string { return "/project" },
				GetModuleNameFunc:                      func() string { return "test-module" },
				ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
			},
			applyCoordinatorOptions(),
		)

		_, err := service.executePartialBuild(t.Context(), tier1CacheResult{entry: entry, introspectionHash: hash, useFastPath: true}, &coordinator_dto.BuildRequest{}, nil, "full-hash", 0, nil)
		require.NoError(t, err)
		return introCache
	}

	t.Run("a forked snapshot replaces the entry", func(t *testing.T) {
		t.Parallel()

		entry := newEntry()
		fork := &annotator_domain.IntrospectionSnapshot{
			ComponentGraph: &annotator_dto.ComponentGraph{},
			VirtualModule:  &annotator_dto.VirtualModule{},
			TypeResolver:   &annotator_domain.TypeResolver{},
		}

		introCache := run(t, entry, fork, introspectionHash)

		stored, ok := introCache.entries[introspectionHash]
		require.True(t, ok, "the fork must be stored under the key the entry was found under")
		assert.NotSame(t, entry, stored, "the cached entry is replaced, not written to")
		assert.Same(t, fork.ComponentGraph, stored.ComponentGraph)
		assert.Same(t, fork.VirtualModule, stored.VirtualModule)
		assert.Same(t, fork.TypeResolver, stored.TypeResolver)
		assert.True(t, stored.IsValid())
	})

	t.Run("an unchanged snapshot is not stored again", func(t *testing.T) {
		t.Parallel()

		entry := newEntry()
		unchanged := &annotator_domain.IntrospectionSnapshot{
			ComponentGraph: entry.ComponentGraph,
			VirtualModule:  entry.VirtualModule,
			TypeResolver:   entry.TypeResolver,
		}

		introCache := run(t, entry, unchanged, introspectionHash)

		assert.Zero(t, introCache.setCalls)
	})

	t.Run("nothing is stored without a key or a snapshot", func(t *testing.T) {
		t.Parallel()

		fork := &annotator_domain.IntrospectionSnapshot{
			ComponentGraph: &annotator_dto.ComponentGraph{},
			VirtualModule:  &annotator_dto.VirtualModule{},
			TypeResolver:   &annotator_domain.TypeResolver{},
		}

		assert.Zero(t, run(t, newEntry(), fork, "").setCalls)
		assert.Zero(t, run(t, newEntry(), nil, introspectionHash).setCalls)
	})
}

func TestExecuteBuild_SingleflightWithErrorAndPartialResult(t *testing.T) {
	t.Parallel()

	semErr := annotator_domain.NewSemanticError([]*ast_domain.Diagnostic{
		{Message: "type error", SourcePath: "/test.pk"},
	})
	logStore := annotator_domain.NewCompilationLogStore(false, "", slog.LevelDebug)

	partialResult := &annotator_dto.ProjectAnnotationResult{
		ComponentResults: map[string]*annotator_dto.AnnotationResult{},
	}

	annotator := &mockAnnotatorWithSemanticError{
		partialResult: partialResult,
		semanticErr:   semErr,
		logs:          logStore,
	}

	cache := newMockCache()
	cache.getError = ErrCacheMiss

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte(`<script lang="go">
package pages
</script>`))

	service := newCoordinatorService(
		annotator,
		cache,
		newMockIntrospectionCache(),
		&mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte(`<script lang="go">
package pages
</script>`),
			},
		},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	request := &coordinator_dto.BuildRequest{
		EntryPoints: []annotator_dto.EntryPoint{
			{Path: "test-module/pages/index.pk", IsPage: true},
		},
		CausationID:   "sf-err",
		Resolver:      nil,
		FaultTolerant: true,
	}

	allSourceContents := map[string][]byte{
		"/test.pk": []byte("content"),
	}

	result, err := service.executeBuild(t.Context(), "sf-hash", request, staticContents(allSourceContents), newTestSnapshot(service))

	assert.Error(t, err)
	assert.NotNil(t, result)
}

func TestExecutePartialBuild_WithFaultToleranceAndResolver(t *testing.T) {
	t.Parallel()

	expected := &annotator_dto.ProjectAnnotationResult{}
	overrideResolver := &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/other" }}

	annotator := &mockAnnotatorWithCachedIntrospection{
		resultToReturn: expected,
	}

	service := newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	entry := &IntrospectionCacheEntry{
		VirtualModule:  &annotator_dto.VirtualModule{},
		TypeResolver:   &annotator_domain.TypeResolver{},
		ComponentGraph: &annotator_dto.ComponentGraph{},
		Timestamp:      time.Now(),
		Version:        CurrentIntrospectionCacheVersion,
	}

	request := &coordinator_dto.BuildRequest{
		CausationID:   "ft-resolver",
		EntryPoints:   nil,
		Resolver:      overrideResolver,
		FaultTolerant: true,
	}

	result, err := service.executePartialBuild(
		t.Context(),
		tier1CacheResult{entry: entry, introspectionHash: "", useFastPath: true},
		request,
		nil,
		"hash", 0, nil,
	)

	require.NoError(t, err)
	assert.Same(t, expected, result)
}

func TestBuildLoop_HashCalculationError(t *testing.T) {
	t.Parallel()

	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: make(map[string][]byte)},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(),
	)

	service.startBuildLoop(t.Context())

	request := &coordinator_dto.BuildRequest{
		EntryPoints: []annotator_dto.EntryPoint{
			{Path: "test-module/nonexistent.pk", IsPage: true},
		},
		CausationID:   "hash-fail",
		Resolver:      nil,
		FaultTolerant: false,
	}

	service.triggerBuild(t.Context(), request)

	time.Sleep(100 * time.Millisecond)

	close(service.shutdown)
	service.wg.Wait()
}

func TestBuildLoop_NotifiesWaiters(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte("content"))

	expected := &annotator_dto.ProjectAnnotationResult{}
	annotator := &mockAnnotator{ResultToReturn: expected}

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/index.pk": []byte("content"),
		},
	}

	service := newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		fsReader,
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	service.startBuildLoop(t.Context())

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/index.pk", IsPage: true},
	}
	inputHash, _, err := service.calculateInputHash(t.Context(), &coordinator_dto.BuildRequest{EntryPoints: entryPoints, Kind: coordinator_dto.RequestFull})
	require.NoError(t, err)

	waiter := &buildWaiter{result: nil, err: nil, done: make(chan struct{}), signature: buildRequestSignature(coordinator_dto.NewFullBuild(entryPoints, "").BuildRequest())}
	storeWaiter(service, inputHash, waiter)

	request := &coordinator_dto.BuildRequest{
		EntryPoints:   entryPoints,
		CausationID:   "notify-test",
		Resolver:      nil,
		FaultTolerant: false,
	}

	service.triggerBuild(t.Context(), request)

	select {
	case <-waiter.done:
		assert.NotNil(t, waiter.result)
		assert.NoError(t, waiter.err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for build notification")
	}

	close(service.shutdown)
	service.wg.Wait()
}

func TestBuildLoop_NotifiesAllConcurrentDistinctTargets(t *testing.T) {
	t.Parallel()

	pages := []string{"home", "about", "contact", "blog", "pricing"}

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	files := map[string][]byte{}
	for _, page := range pages {
		sandbox.AddFile("pages/"+page+".pk", []byte("content of "+page))
		files["/project/pages/"+page+".pk"] = []byte("content of " + page)
	}

	annotator := &mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{}}

	service := newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: files},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					return filepath.Join("/project", after), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)

	service.startBuildLoop(t.Context())

	waiters := make([]*buildWaiter, len(pages))
	for i, page := range pages {
		entryPoints := []annotator_dto.EntryPoint{
			{Path: "test-module/pages/" + page + ".pk", IsPage: true},
		}
		inputHash, _, err := service.calculateInputHash(t.Context(), &coordinator_dto.BuildRequest{EntryPoints: entryPoints, Kind: coordinator_dto.RequestFull})
		require.NoError(t, err)
		waiter := &buildWaiter{result: nil, err: nil, done: make(chan struct{}), signature: buildRequestSignature(coordinator_dto.NewFullBuild(entryPoints, "").BuildRequest())}
		storeWaiter(service, inputHash, waiter)
		waiters[i] = waiter
	}

	var wg sync.WaitGroup
	for _, page := range pages {
		wg.Go(func() {
			service.triggerBuild(t.Context(), &coordinator_dto.BuildRequest{
				EntryPoints: []annotator_dto.EntryPoint{
					{Path: "test-module/pages/" + page + ".pk", IsPage: true},
				},
				CausationID: page,
			})
		})
	}
	wg.Wait()

	for i, page := range pages {
		select {
		case <-waiters[i].done:
		case <-time.After(10 * time.Second):
			t.Fatalf("waiter for %q was never notified (orphaned build request)", page)
		}
	}

	close(service.shutdown)
	service.wg.Wait()
}

type mockDirStatInfo struct{}

func (mockDirStatInfo) Name() string       { return "." }
func (mockDirStatInfo) Size() int64        { return 0 }
func (mockDirStatInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o755 }
func (mockDirStatInfo) ModTime() time.Time { return time.Time{} }
func (mockDirStatInfo) IsDir() bool        { return true }
func (mockDirStatInfo) Sys() any           { return nil }

func onlyPendingBuild(t *testing.T, service *coordinatorService) *coordinator_dto.BuildRequest {
	t.Helper()
	service.lanes.primary.pendingMu.Lock()
	defer service.lanes.primary.pendingMu.Unlock()
	require.Len(t, service.lanes.primary.pendingOrder, 1, "exactly one queued build request")
	return service.lanes.primary.pendingBuilds[service.lanes.primary.pendingOrder[0]]
}

func TestWaitForBuildResult_JoinerOutlivesCancelledOwner(t *testing.T) {
	t.Parallel()

	service := newCoordinatorService(
		&mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{}},
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: map[string][]byte{}},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:                         func() string { return "/project" },
			GetModuleNameFunc:                      func() string { return "test-module" },
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithMaxBuildWaitDuration(time.Minute)),
	)
	defer service.Shutdown(t.Context())

	entryPoints := []annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}
	request := coordinator_dto.NewFullBuild(entryPoints, "").BuildRequest()
	prepared := &preparedSources{inputHash: "shared-hash"}
	callersOf := func() int {
		service.waitersMu.Lock()
		defer service.waitersMu.Unlock()
		waiter, ok := service.waiters.get("shared-hash")
		if !ok {
			return 0
		}
		return waiter.callers
	}

	ownerCtx, cancelOwner := context.WithCancelCause(t.Context())
	ownerDone := make(chan error, 1)
	go func() {
		_, err := service.waitForBuildResult(ownerCtx, prepared, request)
		ownerDone <- err
	}()
	require.Eventually(t, func() bool { return callersOf() == 1 }, 5*time.Second, time.Millisecond)

	joinerDone := make(chan coordinator_dto.BuildOutcome, 1)
	go func() {
		outcome, _ := service.waitForBuildResult(t.Context(), prepared, request)
		joinerDone <- outcome
	}()
	require.Eventually(t, func() bool { return callersOf() == 2 }, 5*time.Second, time.Millisecond)

	cancelOwner(errors.New("owner superseded by a newer document version"))
	require.ErrorIs(t, <-ownerDone, context.Canceled)
	require.Equal(t, 1, callersOf(), "the joiner still waits on the build the owner requested")

	expected := &annotator_dto.ProjectAnnotationResult{}
	service.notifyWaiters(t.Context(), signatureOf(request, prepared), expected, coordinator_dto.BuildGeneration{}, nil)

	select {
	case outcome := <-joinerDone:
		assert.Same(t, expected, outcome.Result)
	case <-time.After(5 * time.Second):
		t.Fatal("the joiner was orphaned when the owner that registered the waiter gave up")
	}
}
