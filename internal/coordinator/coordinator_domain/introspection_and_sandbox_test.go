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
	"io/fs"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"path/filepath"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/safedisk"
)

func TestStatFile_WithBaseDirSandbox(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("main.go", []byte("package main"))

	service := &coordinatorService{
		baseDirSandbox: sandbox,
		resolver: &resolver_domain.MockResolver{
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
	}

	info, err := service.statFile(t.Context(), "/project/main.go")
	require.NoError(t, err)
	require.NotNil(t, info)
	assert.Equal(t, "main.go", info.Name())
}

func TestStatFile_WithBaseDirSandbox_OutsideBaseDir(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)

	service := &coordinatorService{
		baseDirSandbox: sandbox,
		resolver: &resolver_domain.MockResolver{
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
	}

	_, err := service.statFile(t.Context(), "/other/path/file.go")

	assert.Error(t, err)
}

func TestStatFile_WithoutBaseDirSandbox(t *testing.T) {
	t.Parallel()

	service := &coordinatorService{
		baseDirSandbox: nil,
		resolver: &resolver_domain.MockResolver{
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
	}

	_, err := service.statFile(t.Context(), "/nonexistent/path/file.go")
	assert.Error(t, err)
}

func TestStatFile_EmptyBaseDir(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("", safedisk.ModeReadOnly)

	service := &coordinatorService{
		baseDirSandbox: sandbox,
		resolver:       &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "" }},
	}

	_, err := service.statFile(t.Context(), "/some/file.go")
	assert.Error(t, err)
}

func TestGetOrCreateSandbox_ExistingMatchingSandbox(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	service := &coordinatorService{
		baseDirSandbox:     sandbox,
		baseDirSandboxPath: "/project",
	}

	result, needsClose, err := service.getOrCreateSandbox("/project")
	require.NoError(t, err)
	assert.Same(t, sandbox, result)
	assert.False(t, needsClose, "existing sandbox should not need closing")
}

func TestGetOrCreateSandbox_DifferentPath(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	service := &coordinatorService{
		baseDirSandbox:     sandbox,
		baseDirSandboxPath: "/project",
	}

	_, _, err := service.getOrCreateSandbox("/other-project")

	_ = err
}

func TestGetOrCreateSandbox_NilExistingSandbox(t *testing.T) {
	t.Parallel()

	service := &coordinatorService{}

	_, _, err := service.getOrCreateSandbox("/nonexistent")

	_ = err
}

func TestHandleDirEntry_EmptyName(t *testing.T) {
	t.Parallel()

	s := &coordinatorService{}
	err := s.handleDirEntry("")
	assert.NoError(t, err, "empty name should not be skipped")
}

func TestHandleDirEntry_AllSkippedDirs(t *testing.T) {
	t.Parallel()

	s := &coordinatorService{}

	skippedDirs := []string{"vendor", "dist", "node_modules", ".git", ".idea", ".vscode"}
	for _, directory := range skippedDirs {
		err := s.handleDirEntry(directory)
		assert.ErrorIs(t, err, fs.SkipDir, "directory %s should be skipped", directory)
	}
}

func TestHandleDirEntry_AllowedDirs(t *testing.T) {
	t.Parallel()

	s := &coordinatorService{}

	allowedDirs := []string{"src", "pkg", "internal", "cmd", "actions", "pages", "components"}
	for _, directory := range allowedDirs {
		err := s.handleDirEntry(directory)
		assert.NoError(t, err, "directory %s should not be skipped", directory)
	}
}

func TestCollectOriginalGoFilePaths_EmptyBaseDir(t *testing.T) {
	t.Parallel()

	service := &coordinatorService{}
	resolver := &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "" }}

	paths, err := service.collectOriginalGoFilePaths(t.Context(), resolver)
	require.NoError(t, err)
	assert.Nil(t, paths)
}

func TestCollectOriginalGoFilePaths_WithSandbox(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("main.go", []byte("package main"))

	service := &coordinatorService{
		baseDirSandbox:     sandbox,
		baseDirSandboxPath: "/project",
	}
	resolver := &resolver_domain.MockResolver{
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
	}

	paths, err := service.collectOriginalGoFilePaths(t.Context(), resolver)
	require.NoError(t, err)

	assert.Nil(t, paths)
}

func TestCollectOriginalGoFilePaths_StatDotFails(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.StatErr = errors.New("stat error")

	service := &coordinatorService{
		baseDirSandbox:     sandbox,
		baseDirSandboxPath: "/project",
	}
	resolver := &resolver_domain.MockResolver{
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
	}

	paths, err := service.collectOriginalGoFilePaths(t.Context(), resolver)
	require.NoError(t, err)
	assert.Nil(t, paths)
}

func TestSubscribeConcurrent(t *testing.T) {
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

	var wg sync.WaitGroup
	unsubFuncs := make([]UnsubscribeFunc, 20)

	for i := range 20 {
		wg.Go(func() {
			_, unsub := service.Subscribe("concurrent-sub")
			unsubFuncs[i] = unsub
		})
	}
	wg.Wait()

	assert.Equal(t, 20, len(service.subscribers))

	for _, unsub := range unsubFuncs {
		wg.Go(func() {
			unsub()
		})
	}
	wg.Wait()

	assert.Equal(t, 0, len(service.subscribers))
}

func TestPublishConcurrent(t *testing.T) {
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

	notificationChannel, unsub := service.Subscribe("test-sub")
	defer unsub()

	var wg sync.WaitGroup

	for range 10 {
		wg.Go(func() {
			service.publish(t.Context(), BuildNotification{CausationID: "test"})
		})
	}
	wg.Wait()

	select {
	case n := <-notificationChannel:
		assert.Equal(t, "test", n.CausationID)
	case <-time.After(time.Second):
		t.Fatal("expected at least one notification")
	}
}

func TestGetResult_FastPath(t *testing.T) {
	t.Parallel()

	expected := &annotator_dto.ProjectAnnotationResult{}
	service := newCoordinatorService(
		&mockAnnotator{ResultToReturn: expected},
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

	service.updateStatus(t.Context(), stateReady, expected, nil, "seed")

	result, err := service.LastResultOrBuild(t.Context(), coordinator_dto.NewFullBuild(nil, ""))
	require.NoError(t, err)
	assert.Same(t, expected, result)
}

func TestInvalidateConcurrent(t *testing.T) {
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

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			_ = service.Invalidate(t.Context())
		})
	}
	wg.Wait()

	assert.Equal(t, 10, cache.clearCalls)
	assert.Nil(t, service.status.Result)
}

func TestShutdown_WithFileHashCache(t *testing.T) {
	t.Parallel()

	cache := newMockFileHashCache()
	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)

	service := newCoordinatorService(
		&mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{}},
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
			WithFileHashCache(cache),
			WithBaseDirSandbox(sandbox),
		),
	)

	service.wg.Add(1)
	go service.buildLoop(t.Context())

	service.Shutdown(t.Context())

}

func TestShutdown_WithFileHashCachePersistError(t *testing.T) {
	t.Parallel()

	cache := newMockFileHashCache()
	cache.persistErr = errors.New("persist failed")
	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)

	service := newCoordinatorService(
		&mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{}},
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
			WithFileHashCache(cache),
			WithBaseDirSandbox(sandbox),
		),
	)

	service.wg.Add(1)
	go service.buildLoop(t.Context())

	assert.NotPanics(t, func() {
		service.Shutdown(t.Context())
	})
}

func TestShutdown_WithoutFileHashCache(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)

	service := newCoordinatorService(
		&mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{}},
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
			WithBaseDirSandbox(sandbox),
		),
	)

	service.wg.Add(1)
	go service.buildLoop(t.Context())

	assert.NotPanics(t, func() {
		service.Shutdown(t.Context())
	})
}

func TestShutdown_WithDebounceTimer(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)

	service := newCoordinatorService(
		&mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{}},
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
			WithBaseDirSandbox(sandbox),
		),
	)

	service.wg.Add(1)
	go service.buildLoop(t.Context())

	service.debounceMutex.Lock()
	service.debounceTimer = service.clock.AfterFunc(10*time.Second, func() {

	})
	service.debounceMutex.Unlock()

	assert.NotPanics(t, func() {
		service.Shutdown(t.Context())
	})
}

func TestInitPostCreation_WithFileHashCacheLoadError(t *testing.T) {
	t.Parallel()

	loadErr := errors.New("load failed")
	cache := &failingFileHashCache{loadErr: loadErr}

	service := &coordinatorService{
		fileHashCache:  cache,
		baseDirSandbox: safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly),
		resolver: &resolver_domain.MockResolver{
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
	}

	assert.NotPanics(t, func() {
		service.initialisePostCreation(t.Context())
	})
}

func TestInitPostCreation_WithNilCacheAndEmptyBaseDir(t *testing.T) {
	t.Parallel()

	service := &coordinatorService{
		fileHashCache:  nil,
		baseDirSandbox: nil,
		resolver:       &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "" }},
	}

	assert.NotPanics(t, func() {
		service.initialisePostCreation(t.Context())
	})
	assert.Nil(t, service.baseDirSandbox)
}

func TestInitPostCreation_WithExistingSandbox(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	service := &coordinatorService{
		fileHashCache:  nil,
		baseDirSandbox: sandbox,
		resolver: &resolver_domain.MockResolver{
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
	}

	service.initialisePostCreation(t.Context())

	assert.Same(t, sandbox, service.baseDirSandbox)
	assert.Equal(t, "/project", service.baseDirSandboxPath)
}

type failingFileHashCache struct {
	loadErr    error
	persistErr error
}

func (f *failingFileHashCache) Get(_ context.Context, _ string, _ time.Time, _ int64) (string, bool) {
	return "", false
}
func (f *failingFileHashCache) Set(_ context.Context, _ string, _ time.Time, _ int64, _ string) {}
func (f *failingFileHashCache) Load(_ context.Context) error                                    { return f.loadErr }
func (f *failingFileHashCache) Persist(_ context.Context) error                                 { return f.persistErr }

func TestDiscoverImportsFromFile_ReadError(t *testing.T) {
	t.Parallel()

	discoverer := &hasherDependencyDiscoverer{
		resolver: &resolver_domain.MockResolver{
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
		importsOf: importsFromReader(&mockFSReader{Files: map[string][]byte{}}),
	}

	queue := []string{"/project/pages/index.pk"}
	visited := map[string]bool{"/project/pages/index.pk": true}

	err := discoverer.discoverImportsFromFile(t.Context(), "/project/pages/index.pk", &queue, visited)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "extracting imports from")
}

func TestDiscoverImportsFromFile_NoImports(t *testing.T) {
	t.Parallel()

	discoverer := &hasherDependencyDiscoverer{
		resolver: &resolver_domain.MockResolver{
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
		importsOf: importsFromReader(&mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte(`<script lang="go">
package pages
</script>`),
			},
		}),
	}

	queue := []string{"/project/pages/index.pk"}
	visited := map[string]bool{"/project/pages/index.pk": true}

	err := discoverer.discoverImportsFromFile(t.Context(), "/project/pages/index.pk", &queue, visited)
	require.NoError(t, err)
	assert.Len(t, queue, 1, "queue should not grow without imports")
}

func TestDiscoverImportsFromFile_WithPKImports(t *testing.T) {
	t.Parallel()

	discoverer := &hasherDependencyDiscoverer{
		resolver: &resolver_domain.MockResolver{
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
		importsOf: importsFromReader(&mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte(`<script lang="go">
package pages

import "test-module/components/header.pk"
</script>`),
			},
		}),
	}

	queue := []string{"/project/pages/index.pk"}
	visited := map[string]bool{"/project/pages/index.pk": true}

	err := discoverer.discoverImportsFromFile(t.Context(), "/project/pages/index.pk", &queue, visited)
	require.NoError(t, err)
	assert.Len(t, queue, 2)
	assert.True(t, visited["/project/components/header.pk"])
}

func TestDiscoverImportsFromFile_SkipsDuplicate(t *testing.T) {
	t.Parallel()

	discoverer := &hasherDependencyDiscoverer{
		resolver: &resolver_domain.MockResolver{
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
		importsOf: importsFromReader(&mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte(`<script lang="go">
package pages

import "test-module/components/header.pk"
</script>`),
			},
		}),
	}

	queue := []string{"/project/pages/index.pk"}
	visited := map[string]bool{
		"/project/pages/index.pk":       true,
		"/project/components/header.pk": true,
	}

	err := discoverer.discoverImportsFromFile(t.Context(), "/project/pages/index.pk", &queue, visited)
	require.NoError(t, err)
	assert.Len(t, queue, 1, "should not add already visited import")
}

func TestDiscover_EmptyEntryPoints(t *testing.T) {
	t.Parallel()

	discoverer := &hasherDependencyDiscoverer{
		resolver: &resolver_domain.MockResolver{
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
		importsOf: importsFromReader(&mockFSReader{Files: map[string][]byte{}}),
	}

	paths, err := discoverer.Discover(t.Context(), nil)
	require.NoError(t, err)
	assert.Empty(t, paths)
}

func TestDiscover_SingleEntryNoImports(t *testing.T) {
	t.Parallel()

	discoverer := &hasherDependencyDiscoverer{
		resolver: &resolver_domain.MockResolver{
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
		importsOf: importsFromReader(&mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte(`<template><div>Hello</div></template>`),
			},
		}),
	}

	paths, err := discoverer.Discover(t.Context(), []string{"test-module/pages/index.pk"})
	require.NoError(t, err)
	assert.Len(t, paths, 1)
}

func TestDiscover_ChainedImports(t *testing.T) {
	t.Parallel()

	discoverer := &hasherDependencyDiscoverer{
		resolver: &resolver_domain.MockResolver{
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
		importsOf: importsFromReader(&mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte(`<script lang="go">
package pages
import "test-module/components/header.pk"
</script>`),
				"/project/components/header.pk": []byte(`<script lang="go">
package components
import "test-module/components/logo.pk"
</script>`),
				"/project/components/logo.pk": []byte(`<script lang="go">
package components
</script>`),
			},
		}),
	}

	paths, err := discoverer.Discover(t.Context(), []string{"test-module/pages/index.pk"})
	require.NoError(t, err)
	assert.Len(t, paths, 3)
}

func TestDiscover_CircularImports(t *testing.T) {
	t.Parallel()

	discoverer := &hasherDependencyDiscoverer{
		resolver: &resolver_domain.MockResolver{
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
		importsOf: importsFromReader(&mockFSReader{
			Files: map[string][]byte{
				"/project/a.pk": []byte(`<script lang="go">
package a
import "test-module/b.pk"
</script>`),
				"/project/b.pk": []byte(`<script lang="go">
package b
import "test-module/a.pk"
</script>`),
			},
		}),
	}

	paths, err := discoverer.Discover(t.Context(), []string{"test-module/a.pk"})
	require.NoError(t, err)
	assert.Len(t, paths, 2, "circular imports should be handled via visited set")
}

func TestResolveEntryPoint_ErrorFromResolver(t *testing.T) {
	t.Parallel()

	resolver := &errorResolver{err: errors.New("resolve failed")}
	discoverer := &hasherDependencyDiscoverer{
		resolver:  resolver,
		importsOf: importsFromReader(&mockFSReader{Files: map[string][]byte{}}),
	}

	_, err := discoverer.resolveEntryPoint(t.Context(), "pages/index.pk", "test-module")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "cannot resolve entry point")
}

type errorResolver struct {
	err error
}

func (r *errorResolver) DetectLocalModule(_ context.Context) error { return nil }
func (r *errorResolver) GetBaseDir() string                        { return "/project" }
func (r *errorResolver) GetModuleName() string                     { return "test-module" }
func (r *errorResolver) ResolvePKPath(_ context.Context, _ string, _ string) (string, error) {
	return "", r.err
}
func (r *errorResolver) ResolveCSSPath(_ context.Context, _ string, _ string) (string, error) {
	return "", r.err
}
func (r *errorResolver) ResolveAssetPath(_ context.Context, _ string, _ string) (string, error) {
	return "", r.err
}
func (r *errorResolver) ConvertEntryPointPathToManifestKey(p string) string { return p }
func (r *errorResolver) GetModuleDir(_ context.Context, _ string) (string, error) {
	return "", r.err
}
func (r *errorResolver) FindModuleBoundary(_ context.Context, _ string) (string, string, error) {
	return "", "", r.err
}

func TestEnqueueEntryPoints_ResolveError(t *testing.T) {
	t.Parallel()

	discoverer := &hasherDependencyDiscoverer{
		resolver:  &errorResolver{err: errors.New("resolve failed")},
		importsOf: importsFromReader(&mockFSReader{Files: map[string][]byte{}}),
	}

	var queue []string
	visited := make(map[string]bool)

	err := discoverer.enqueueEntryPoints(t.Context(), []string{"pages/index.pk"}, &queue, visited)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "resolving entry point")
}

func TestGetEffectiveResolver_NilBuildOpts(t *testing.T) {
	t.Parallel()

	defaultResolver := &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/default" }}
	service := &coordinatorService{resolver: defaultResolver}

	result := service.getEffectiveResolver(nil)
	assert.Same(t, defaultResolver, result)
}

func TestGetEffectiveResolver_NilResolver(t *testing.T) {
	t.Parallel()

	defaultResolver := &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/default" }}
	service := &coordinatorService{resolver: defaultResolver}

	result := service.getEffectiveResolver(&coordinator_dto.BuildRequest{})
	assert.Same(t, defaultResolver, result)
}

func TestGetEffectiveResolver_WithOverride(t *testing.T) {
	t.Parallel()

	defaultResolver := &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/default" }}
	overrideResolver := &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/override" }}
	service := &coordinatorService{resolver: defaultResolver}

	result := service.getEffectiveResolver(&coordinator_dto.BuildRequest{Resolver: overrideResolver})
	assert.Same(t, overrideResolver, result)
}

func TestGetEntrypointPaths_Nil(t *testing.T) {
	t.Parallel()

	result := getEntrypointPaths(nil)
	assert.NotNil(t, result)
	assert.Empty(t, result)
}

func TestGetEntrypointPaths_Empty(t *testing.T) {
	t.Parallel()

	result := getEntrypointPaths([]annotator_dto.EntryPoint{})
	assert.NotNil(t, result)
	assert.Empty(t, result)
}

func TestGetEntrypointPaths_Single(t *testing.T) {
	t.Parallel()

	eps := []annotator_dto.EntryPoint{
		{Path: "/a.pk", IsPage: true},
	}
	result := getEntrypointPaths(eps)
	assert.Equal(t, []string{"/a.pk"}, result)
}

func TestGetEntrypointPaths_Multiple(t *testing.T) {
	t.Parallel()

	eps := []annotator_dto.EntryPoint{
		{Path: "/a.pk", IsPage: true},
		{Path: "/b.pk", IsPage: false},
		{Path: "/c.pk", IsPage: true},
	}
	result := getEntrypointPaths(eps)
	assert.Equal(t, []string{"/a.pk", "/b.pk", "/c.pk"}, result)
}

func TestIsRelevantGoFile_Additional(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		input    string
		expected bool
	}{
		{name: "simple go file", input: "main.go", expected: true},
		{name: "test file", input: "main_test.go", expected: false},
		{name: "not go file", input: "main.txt", expected: false},
		{name: "go in name but not extension", input: "gopher", expected: false},
		{name: "empty string", input: "", expected: false},
		{name: "dot go only", input: ".go", expected: true},
		{name: "underscore test dot go", input: "_test.go", expected: false},
		{name: "nested test", input: "foo_test.go", expected: false},
		{name: "go file with path", input: "pkg/handler.go", expected: true},
		{name: "go file with dotted name", input: "my.file.go", expected: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.expected, isRelevantGoFile(tc.input))
		})
	}
}

func TestTriggerBuild_EmptyRequest(t *testing.T) {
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

	request := &coordinator_dto.BuildRequest{}
	assert.NotPanics(t, func() {
		service.triggerBuild(t.Context(), request)
	})

	select {
	case <-service.rebuildSignal:
	case <-time.After(time.Second):
		t.Fatal("expected the build loop to be signalled")
	}

	queued, _, found := service.takeNextPendingBuild()
	require.True(t, found, "expected a queued build request")
	assert.Same(t, request, queued)
}

func TestUpdateStatus_IdleState(t *testing.T) {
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

	service.updateStatus(t.Context(), stateIdle, nil, nil, "")

	status := service.GetStatus()
	assert.Equal(t, stateIdle, status.State)
	assert.Nil(t, status.Result)
	assert.Nil(t, status.LastBuildError)
	assert.False(t, status.LastBuildTime.IsZero())
}

func TestUpdateStatus_ReadyWithResult_PublishesNotification(t *testing.T) {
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

	notificationChannel, unsub := service.Subscribe("test")
	defer unsub()

	result := &annotator_dto.ProjectAnnotationResult{}
	service.updateStatus(t.Context(), stateReady, result, nil, "cause-123")

	select {
	case n := <-notificationChannel:
		assert.Same(t, result, n.Result)
		assert.Equal(t, "cause-123", n.CausationID)
	case <-time.After(time.Second):
		t.Fatal("expected notification")
	}
}

func TestUpdateStatus_FailedDoesNotPublish(t *testing.T) {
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

	notificationChannel, unsub := service.Subscribe("test")
	defer unsub()

	service.updateStatus(t.Context(), stateFailed, &annotator_dto.ProjectAnnotationResult{}, errors.New("fail"), "cause")

	select {
	case <-notificationChannel:
		t.Fatal("should not receive notification for failed state")
	case <-time.After(50 * time.Millisecond):

	}
}

func TestNotifyWaiters_ResultAndError(t *testing.T) {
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

	waiter := &buildWaiter{done: make(chan struct{}), signature: "hash-both"}
	service.waiters.Store("hash-both", waiter)

	result := &annotator_dto.ProjectAnnotationResult{}
	expectedErr := errors.New("partial failure")
	service.notifyWaiters(t.Context(), "hash-both", result, coordinator_dto.BuildGeneration{}, expectedErr)

	select {
	case <-waiter.done:
		assert.Same(t, result, waiter.result)
		assert.ErrorIs(t, waiter.err, expectedErr)
	case <-time.After(time.Second):
		t.Fatal("timed out")
	}

	_, loaded := service.waiters.Load("hash-both")
	assert.False(t, loaded)
}

func TestCacheIntrospectionResults_Success(t *testing.T) {
	t.Parallel()

	cache := newMockIntrospectionCache()
	service := &coordinatorService{introspectionCache: cache}

	tier1Result := tier1CacheResult{
		introspectionHash: "hash123",
		scriptHashes:      map[string]string{"file.pk": "scripthash"},
	}

	service.cacheIntrospectionResults(
		t.Context(),
		tier1Result,
		&annotator_dto.ComponentGraph{},
		&annotator_dto.VirtualModule{},
		&annotator_domain.TypeResolver{},
	)

	assert.Equal(t, 1, cache.setCalls)

	entry, err := cache.Get(t.Context(), "hash123")
	require.NoError(t, err)
	require.NotNil(t, entry)
	assert.Equal(t, CurrentIntrospectionCacheVersion, entry.Version)
	assert.Equal(t, map[string]string{"file.pk": "scripthash"}, entry.ScriptHashes)
}

func TestNewCoordinatorService_ChannelCapacity(t *testing.T) {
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

	assert.Equal(t, 1, cap(service.rebuildSignal))
}

func TestNewCoordinatorService_SubscriberMapInitialised(t *testing.T) {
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

	assert.NotNil(t, service.subscribers)
	assert.Empty(t, service.subscribers)
}

func TestOutputDiagnosticsIfPresent_NilBuildResult(t *testing.T) {
	t.Parallel()

	service := &coordinatorService{}
	result := service.outputDiagnosticsIfPresent(t.Context(), nil, nil, nil)
	assert.False(t, result)
}

func TestOutputDiagnosticsIfPresent_WithDiagnosticsAndError(t *testing.T) {
	t.Parallel()

	diagOut := &mockDiagnosticOutput{}
	service := &coordinatorService{diagnosticOutput: diagOut}

	buildResult := &annotator_dto.ProjectAnnotationResult{
		AllDiagnostics: []*ast_domain.Diagnostic{
			{Message: "error 1", SourcePath: "/a.pk"},
			{Message: "error 2", SourcePath: "/b.pk"},
		},
	}
	buildErr := errors.New("build failed")
	sourceContents := map[string][]byte{
		"/a.pk": []byte("content a"),
		"/b.pk": []byte("content b"),
	}

	result := service.outputDiagnosticsIfPresent(t.Context(), buildResult, buildErr, sourceContents)
	assert.True(t, result)
	assert.Equal(t, 1, diagOut.Calls)
	assert.True(t, diagOut.IsError)
	assert.Len(t, diagOut.Diagnostics, 2)
}

func TestOutputDiagnosticsIfPresent_WithDiagnosticsNoError(t *testing.T) {
	t.Parallel()

	diagOut := &mockDiagnosticOutput{}
	service := &coordinatorService{diagnosticOutput: diagOut}

	buildResult := &annotator_dto.ProjectAnnotationResult{
		AllDiagnostics: []*ast_domain.Diagnostic{
			{Message: "warning 1"},
		},
	}

	result := service.outputDiagnosticsIfPresent(t.Context(), buildResult, nil, nil)
	assert.True(t, result)
	assert.Equal(t, 1, diagOut.Calls)
	assert.False(t, diagOut.IsError)
}

func TestMockFileHashCache_GetSet_ModTimeMatching(t *testing.T) {
	t.Parallel()

	cache := newMockFileHashCache()
	ctx := t.Context()
	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)

	cache.Set(ctx, "/file.go", t1, 0, "hash1")

	hash, found := cache.Get(ctx, "/file.go", t1, 0)
	assert.True(t, found)
	assert.Equal(t, "hash1", hash)

	hash, found = cache.Get(ctx, "/file.go", t2, 0)
	assert.False(t, found)
	assert.Empty(t, hash)

	hash, found = cache.Get(ctx, "/other.go", t1, 0)
	assert.False(t, found)
	assert.Empty(t, hash)

	cache.Set(ctx, "/file.go", t2, 0, "hash2")
	hash, found = cache.Get(ctx, "/file.go", t2, 0)
	assert.True(t, found)
	assert.Equal(t, "hash2", hash)
}

func TestApplyCoordinatorOptions_NoOptions(t *testing.T) {
	t.Parallel()

	opts := applyCoordinatorOptions()
	assert.NotNil(t, opts.clock)
	assert.Equal(t, defaultDebounceDuration, opts.debounceDuration)
	assert.Nil(t, opts.fileHashCache)
	assert.Nil(t, opts.diagnosticOutput)
	assert.Nil(t, opts.baseDirSandbox)
}

func TestWithDebounceDuration_Positive(t *testing.T) {
	t.Parallel()

	opts := applyCoordinatorOptions(WithDebounceDuration(100 * time.Millisecond))
	assert.Equal(t, 100*time.Millisecond, opts.debounceDuration)
}

func TestWithDebounceDuration_VeryLarge(t *testing.T) {
	t.Parallel()

	opts := applyCoordinatorOptions(WithDebounceDuration(1 * time.Hour))
	assert.Equal(t, 1*time.Hour, opts.debounceDuration)
}

func TestSubscribe_IncrementsNextSubID(t *testing.T) {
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

	assert.Equal(t, uint64(0), service.nextSubID)

	_, unsub1 := service.Subscribe("sub-1")
	assert.Equal(t, uint64(1), service.nextSubID)

	_, unsub2 := service.Subscribe("sub-2")
	assert.Equal(t, uint64(2), service.nextSubID)

	_, unsub3 := service.Subscribe("sub-3")
	assert.Equal(t, uint64(3), service.nextSubID)

	unsub1()
	unsub2()
	unsub3()

	assert.Equal(t, uint64(3), service.nextSubID)

	_, unsub4 := service.Subscribe("sub-4")
	assert.Equal(t, uint64(4), service.nextSubID)
	unsub4()
}

func TestBuildWaiter_ZeroValue(t *testing.T) {
	t.Parallel()

	var w buildWaiter
	assert.Nil(t, w.result)
	assert.Nil(t, w.err)
	assert.Nil(t, w.done)
}

func TestDiscoverAndSortAllSourcePaths_SortedOutput(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("main.go", []byte("package main"))
	sandbox.AddFile("pages/z.pk", nil)
	sandbox.AddFile("pages/a.pk", nil)

	fsReader := &mockFSReader{
		Files: map[string][]byte{
			"/project/pages/z.pk": []byte(`<script lang="go">
package pages
</script>`),
			"/project/pages/a.pk": []byte(`<script lang="go">
package pages
</script>`),
			"/project/main.go": []byte("package main"),
		},
	}

	baseDir := "/project"
	service := &coordinatorService{
		fsReader:       fsReader,
		baseDirSandbox: sandbox,
		resolver: &resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return baseDir },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join(baseDir, relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
	}

	entryPoints := []annotator_dto.EntryPoint{
		{Path: "test-module/pages/z.pk"},
		{Path: "test-module/pages/a.pk"},
	}

	paths, err := service.discoverAndSortAllSourcePaths(
		t.Context(),
		newSourceSnapshot(service.fsReader, time.Now()),
		entryPoints,
		service.resolver,
	)
	require.NoError(t, err)
	assert.True(t, len(paths) >= 2, "should have at least 2 paths")

	for i := 1; i < len(paths); i++ {
		assert.True(t, paths[i-1] <= paths[i], "paths should be sorted: %s <= %s", paths[i-1], paths[i])
	}
}

func TestHandleSemanticError_NilDiagnosticOutput(t *testing.T) {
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

	semErr := annotator_domain.NewSemanticError([]*ast_domain.Diagnostic{
		{Message: "error", SourcePath: "/a.pk"},
	})

	logStore := annotator_domain.NewCompilationLogStore(false, "", 0)
	request := &coordinator_dto.BuildRequest{CausationID: "cause"}
	partialResult := &annotator_dto.ProjectAnnotationResult{}

	result, err := service.handleSemanticError(
		t.Context(),
		semErr,
		partialResult,
		nil,
		logStore,
		request,
	)

	assert.Error(t, err)
	assert.Same(t, partialResult, result)
}

func TestBuildLoop_ShutdownStops(t *testing.T) {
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

	service.wg.Add(1)
	go service.buildLoop(t.Context())

	close(service.shutdown)
	service.wg.Wait()
}

func TestConcurrentStatusAndBuild(t *testing.T) {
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

	var wg sync.WaitGroup
	for i := range 100 {
		wg.Go(func() {
			_ = service.GetStatus()
		})
		wg.Go(func() {
			_, _ = service.GetLastSuccessfulBuild()
		})
		wg.Go(func() {
			if i%2 == 0 {
				service.updateStatus(t.Context(), stateReady, &annotator_dto.ProjectAnnotationResult{}, nil, "c")
			} else {
				service.updateStatus(t.Context(), stateFailed, nil, errors.New("err"), "c")
			}
		})
	}
	wg.Wait()
}

func TestOutputInternalCompilerLogs_WithMatchingFile(t *testing.T) {
	t.Parallel()

	logStore := annotator_domain.NewCompilationLogStore(false, "", 0)

	diagnostics := []*ast_domain.Diagnostic{
		{SourcePath: "/test.pk", Message: "error"},
	}

	assert.NotPanics(t, func() {
		outputInternalCompilerLogs(diagnostics, logStore)
	})
}

func TestSubscriber_ChannelBufferSize(t *testing.T) {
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

	notificationChannel, unsub := service.Subscribe("test")
	defer unsub()

	assert.Equal(t, 1, cap(notificationChannel), "subscriber channel should have buffer of 1")
}

func TestIntrospectionCacheEntryIsValid_AllFieldsPresent(t *testing.T) {
	t.Parallel()

	e := &IntrospectionCacheEntry{
		VirtualModule:  &annotator_dto.VirtualModule{},
		TypeResolver:   &annotator_domain.TypeResolver{},
		ComponentGraph: &annotator_dto.ComponentGraph{},
		ScriptHashes:   map[string]string{"a": "b"},
		Timestamp:      time.Now(),
		Version:        CurrentIntrospectionCacheVersion,
	}
	assert.True(t, e.IsValid())
}

func TestIntrospectionCacheEntryIsValid_WrongVersion(t *testing.T) {
	t.Parallel()

	e := &IntrospectionCacheEntry{
		VirtualModule:  &annotator_dto.VirtualModule{},
		TypeResolver:   &annotator_domain.TypeResolver{},
		ComponentGraph: &annotator_dto.ComponentGraph{},
		Version:        0,
	}
	assert.False(t, e.IsValid())
}

func TestIntrospectionCacheEntryIsValid_ZeroVersion(t *testing.T) {
	t.Parallel()

	e := &IntrospectionCacheEntry{
		VirtualModule:  &annotator_dto.VirtualModule{},
		TypeResolver:   &annotator_domain.TypeResolver{},
		ComponentGraph: &annotator_dto.ComponentGraph{},
		Version:        0,
	}
	assert.False(t, e.IsValid())
}

func TestMatchesScriptHashes_BothNonNilButOneEmpty(t *testing.T) {
	t.Parallel()

	e := &IntrospectionCacheEntry{
		ScriptHashes: map[string]string{},
	}

	assert.False(t, e.MatchesScriptHashes(map[string]string{"a": "b"}))
}

func TestMatchesScriptHashes_CachedHasMoreThanCurrent(t *testing.T) {
	t.Parallel()

	e := &IntrospectionCacheEntry{
		ScriptHashes: map[string]string{"a": "1", "b": "2"},
	}

	assert.False(t, e.MatchesScriptHashes(map[string]string{"a": "1"}))
}

func TestNewIntrospectionCacheEntry_TimestampIsRecent(t *testing.T) {
	t.Parallel()

	before := time.Now()
	entry := newIntrospectionCacheEntry(
		&annotator_dto.VirtualModule{},
		&annotator_domain.TypeResolver{},
		&annotator_dto.ComponentGraph{},
		map[string]string{},
	)
	after := time.Now()

	assert.False(t, entry.Timestamp.Before(before))
	assert.False(t, entry.Timestamp.After(after))
}

func TestErrors_AreDistinct(t *testing.T) {
	t.Parallel()

	allErrors := []error{ErrCacheMiss, ErrInvalidCacheEntry, errBuildInProgress, errNoBuildAvailable}
	for i := range allErrors {
		for j := i + 1; j < len(allErrors); j++ {
			assert.NotEqual(t, allErrors[i], allErrors[j],
				"errors %d and %d should be distinct", i, j)
			assert.False(t, errors.Is(allErrors[i], allErrors[j]),
				"errors.Is should be false for %d and %d", i, j)
		}
	}
}

func TestErrorMessages(t *testing.T) {
	t.Parallel()

	assert.Contains(t, ErrCacheMiss.Error(), "not found")
	assert.Contains(t, ErrInvalidCacheEntry.Error(), "invalid")
	assert.Contains(t, errBuildInProgress.Error(), "in progress")
	assert.Contains(t, errNoBuildAvailable.Error(), "no build")
}
