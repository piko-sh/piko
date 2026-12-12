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

package lifecycle_domain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/component/component_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/email/email_dto"
	"piko.sh/piko/internal/lifecycle/lifecycle_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/wdk/clock"
)

func mustBuildLifecycleService(t *testing.T, dependencies *LifecycleServiceDependencies) *lifecycleService {
	t.Helper()
	service := NewLifecycleService(dependencies)
	ls, ok := service.(*lifecycleService)
	require.True(t, ok, "expected *lifecycleService")
	return ls
}

func TestNewLifecycleService(t *testing.T) {
	t.Parallel()

	t.Run("creates service with all dependencies", func(t *testing.T) {
		t.Parallel()

		service := newLifecycleTestBuilder().
			WithMockFileSystem().
			WithMockWatcher().
			WithMockClock().
			Build()

		require.NotNil(t, service)
	})

	t.Run("defaults to OS filesystem when nil", func(t *testing.T) {
		t.Parallel()

		dependencies := &LifecycleServiceDependencies{
			PathsConfig: LifecyclePathsConfig{
				BaseDir: "/test",
			},
			FileSystem: nil,
		}

		service := NewLifecycleService(dependencies)
		require.NotNil(t, service)
	})

	t.Run("defaults to real clock when nil", func(t *testing.T) {
		t.Parallel()

		dependencies := &LifecycleServiceDependencies{
			PathsConfig: LifecyclePathsConfig{
				BaseDir: "/test",
			},
			Clock: nil,
		}

		service := NewLifecycleService(dependencies)
		require.NotNil(t, service)
	})
}

func TestLifecycleTestBuilder(t *testing.T) {
	t.Parallel()

	t.Run("builder with all options", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockWatcher := &MockFileSystemWatcher{}

		builder := newLifecycleTestBuilder().
			WithFileSystem(mockFS).
			WithWatcher(mockWatcher).
			WithMockClock().
			WithBaseDir("/custom/base")

		service := builder.Build()
		require.NotNil(t, service)

		mockClock := builder.GetMockClock()
		require.NotNil(t, mockClock)
	})

	t.Run("builder with mock clock at specific time", func(t *testing.T) {
		t.Parallel()

		fixedTime := time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC)

		builder := newLifecycleTestBuilder().WithMockClockAt(fixedTime)

		mockClock := builder.GetMockClock()
		require.NotNil(t, mockClock)
		assert.Equal(t, fixedTime, mockClock.Now())
	})

	t.Run("GetDeps returns modifiable deps", func(t *testing.T) {
		t.Parallel()

		builder := newLifecycleTestBuilder()
		dependencies := builder.GetDependencies()

		dependencies.PathsConfig.BaseDir = "/modified"

		service := builder.Build()
		require.NotNil(t, service)
	})

	t.Run("builder with mock file system helper", func(t *testing.T) {
		t.Parallel()

		service := newLifecycleTestBuilder().
			WithMockFileSystem().
			Build()

		require.NotNil(t, service)
	})

	t.Run("builder with mock watcher helper", func(t *testing.T) {
		t.Parallel()

		service := newLifecycleTestBuilder().
			WithMockWatcher().
			Build()

		require.NotNil(t, service)
	})

	t.Run("builder with website config", func(t *testing.T) {
		t.Parallel()

		service := newLifecycleTestBuilder().
			WithWebsiteConfig(config.WebsiteConfig{}).
			Build()

		require.NotNil(t, service)
	})

	t.Run("builder with asset pipeline", func(t *testing.T) {
		t.Parallel()

		mockPipeline := &daemon_domain.MockAssetPipeline{}
		builder := newLifecycleTestBuilder().WithAssetPipeline(mockPipeline)

		dependencies := builder.GetDependencies()
		assert.Equal(t, mockPipeline, dependencies.AssetPipeline)
	})

	t.Run("builder with interpreted orchestrator", func(t *testing.T) {
		t.Parallel()

		mockOrchestrator := &MockInterpretedOrchestrator{}
		builder := newLifecycleTestBuilder().WithInterpretedOrchestrator(mockOrchestrator)

		dependencies := builder.GetDependencies()
		assert.Equal(t, mockOrchestrator, dependencies.InterpretedOrchestrator)
	})

	t.Run("builder with clock", func(t *testing.T) {
		t.Parallel()

		mockClk := clock.NewMockClock(time.Now())
		builder := newLifecycleTestBuilder().WithClock(mockClk)

		dependencies := builder.GetDependencies()
		assert.Equal(t, mockClk, dependencies.Clock)
	})

	t.Run("GetMockClock returns nil when not set", func(t *testing.T) {
		t.Parallel()

		builder := newLifecycleTestBuilder()
		assert.Nil(t, builder.GetMockClock())
	})
}

func TestLifecycleService_GetEntryPoints(t *testing.T) {
	t.Parallel()

	t.Run("returns empty slice when no entry points", func(t *testing.T) {
		t.Parallel()

		service := newLifecycleTestBuilder().BuildInternal(t)

		result := service.GetEntryPoints()
		assert.Empty(t, result)
	})

	t.Run("returns copy of entry points", func(t *testing.T) {
		t.Parallel()

		service := newLifecycleTestBuilder().BuildInternal(t)

		service.addEntryPointIfNotExists(t.Context(), annotator_dto.EntryPoint{Path: "pages/home.pk", IsPage: true, IsPublic: true})
		service.addEntryPointIfNotExists(t.Context(), annotator_dto.EntryPoint{Path: "pages/about.pk", IsPage: true, IsPublic: true})

		result := service.GetEntryPoints()
		assert.Len(t, result, 2)

		result[0].Path = "modified"
		original := service.GetEntryPoints()
		assert.NotEqual(t, "modified", original[0].Path)
	})
}

func TestLifecycleService_RequestRebuild(t *testing.T) {
	t.Parallel()

	t.Run("no-op when coordinator is nil", func(t *testing.T) {
		t.Parallel()

		service := newLifecycleTestBuilder().BuildInternal(t)
		service.coordinatorService = nil

		service.RequestRebuild(t.Context(), "test-causation")
	})

	t.Run("calls coordinator with entry points", func(t *testing.T) {
		t.Parallel()

		mockCoordinator := &mockTrackingCoordinatorService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.CoordinatorService = mockCoordinator
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.PagesSourceDir = "pages"

		service := mustBuildLifecycleService(t, dependencies)

		service.addEntryPointIfNotExists(t.Context(), annotator_dto.EntryPoint{Path: "pages/home.pk", IsPage: true, IsPublic: true})

		service.RequestRebuild(t.Context(), "test-causation")

		assert.True(t, mockCoordinator.rebuildCalled)
	})
}

func TestLifecycleService_Stop(t *testing.T) {
	t.Parallel()

	t.Run("stops cleanly with mock watcher", func(t *testing.T) {
		t.Parallel()

		mockWatcher := &MockFileSystemWatcher{}
		service := newLifecycleTestBuilder().
			WithWatcher(mockWatcher).
			BuildInternal(t)

		service.stopChan = make(chan struct{})

		err := service.Stop(t.Context())
		assert.NoError(t, err)
	})

	t.Run("stop is idempotent", func(t *testing.T) {
		t.Parallel()

		mockWatcher := &MockFileSystemWatcher{}
		service := newLifecycleTestBuilder().
			WithWatcher(mockWatcher).
			BuildInternal(t)

		service.stopChan = make(chan struct{})

		err := service.Stop(t.Context())
		assert.NoError(t, err)

		err = service.Stop(t.Context())
		assert.NoError(t, err)
	})

	t.Run("stops cleanly without watcher", func(t *testing.T) {
		t.Parallel()

		service := newLifecycleTestBuilder().BuildInternal(t)

		service.stopChan = make(chan struct{})
		service.watcherAdapter = nil

		err := service.Stop(t.Context())
		assert.NoError(t, err)
	})
}

func TestLifecycleService_getAssetSourceDirs(t *testing.T) {
	t.Parallel()

	t.Run("returns all configured asset dirs", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.PathsConfig.AssetsSourceDir = "assets"
		dependencies.PathsConfig.PagesSourceDir = "pages"
		dependencies.PathsConfig.ComponentsSourceDir = "components"
		dependencies.PathsConfig.PartialsSourceDir = "partials"
		dependencies.PathsConfig.I18nSourceDir = "i18n"

		service := mustBuildLifecycleService(t, dependencies)

		dirs := service.getAssetSourceDirs()

		assert.Len(t, dirs, 5)
	})

	t.Run("skips empty directory configs", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.PathsConfig.AssetsSourceDir = "assets"
		dependencies.PathsConfig.PagesSourceDir = ""
		dependencies.PathsConfig.ComponentsSourceDir = ""

		service := mustBuildLifecycleService(t, dependencies)

		dirs := service.getAssetSourceDirs()

		assert.Len(t, dirs, 1)
		assert.Contains(t, dirs[0], "assets")
	})
}

func TestLifecycleService_addEntryPointIfNotExists(t *testing.T) {
	t.Parallel()

	t.Run("adds new entry point", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		service := mustBuildLifecycleService(t, dependencies)

		service.addEntryPointIfNotExists(t.Context(), annotator_dto.EntryPoint{Path: "module/pages/home.pk", IsPage: true, IsPublic: true})

		assert.Len(t, service.entryPoints, 1)
		assert.Equal(t, "module/pages/home.pk", service.entryPoints[0].Path)
		assert.True(t, service.entryPoints[0].IsPage)
	})

	t.Run("does not add duplicate entry point", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		service := mustBuildLifecycleService(t, dependencies)

		service.addEntryPointIfNotExists(t.Context(), annotator_dto.EntryPoint{Path: "module/pages/home.pk", IsPage: true, IsPublic: true})
		service.addEntryPointIfNotExists(t.Context(), annotator_dto.EntryPoint{Path: "module/pages/home.pk", IsPage: true, IsPublic: true})

		assert.Len(t, service.entryPoints, 1)
	})
}

func TestLifecycleService_removeEntryPoint(t *testing.T) {
	t.Parallel()

	t.Run("removes existing entry point", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		service := mustBuildLifecycleService(t, dependencies)

		service.addEntryPointIfNotExists(t.Context(), annotator_dto.EntryPoint{Path: "module/pages/home.pk", IsPage: true, IsPublic: true})
		service.addEntryPointIfNotExists(t.Context(), annotator_dto.EntryPoint{Path: "module/pages/about.pk", IsPage: true, IsPublic: true})

		service.removeEntryPoint("module/pages/home.pk")

		assert.Len(t, service.entryPoints, 1)
		assert.Equal(t, "module/pages/about.pk", service.entryPoints[0].Path)
	})

	t.Run("does nothing for non-existent entry point", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		service := mustBuildLifecycleService(t, dependencies)

		service.addEntryPointIfNotExists(t.Context(), annotator_dto.EntryPoint{Path: "module/pages/home.pk", IsPage: true, IsPublic: true})
		service.removeEntryPoint("module/pages/nonexistent.pk")

		assert.Len(t, service.entryPoints, 1)
	})
}

func TestLifecycleService_clearSvgCacheIfNeeded(t *testing.T) {
	t.Parallel()

	t.Run("clears cache for SVG files", func(t *testing.T) {
		t.Parallel()

		mockRenderRegistry := &mockRenderRegistryPort{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RenderRegistryPort = mockRenderRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			event:      lifecycle_dto.FileEvent{Path: "/test/icons/logo.svg"},
			artefactID: "icons/logo.svg",
		}

		service.clearSvgCacheIfNeeded(t.Context(), change)

		assert.Contains(t, mockRenderRegistry.clearedSvgIDs, "icons/logo.svg")
	})

	t.Run("does not clear cache for non-SVG files", func(t *testing.T) {
		t.Parallel()

		mockRenderRegistry := &mockRenderRegistryPort{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RenderRegistryPort = mockRenderRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			event:      lifecycle_dto.FileEvent{Path: "/test/images/logo.png"},
			artefactID: "images/logo.png",
		}

		service.clearSvgCacheIfNeeded(t.Context(), change)

		assert.Empty(t, mockRenderRegistry.clearedSvgIDs)
	})

	t.Run("no-op when render registry nil", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RenderRegistryPort = nil

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			event:      lifecycle_dto.FileEvent{Path: "/test/icons/logo.svg"},
			artefactID: "icons/logo.svg",
		}

		service.clearSvgCacheIfNeeded(t.Context(), change)
	})
}

type mockRenderRegistryPort struct {
	clearedSvgIDs []string
}

func (m *mockRenderRegistryPort) ClearSvgCache(_ context.Context, svgID string) {
	m.clearedSvgIDs = append(m.clearedSvgIDs, svgID)
}

func (m *mockRenderRegistryPort) ClearComponentCache(_ context.Context, _ string) {}
func (m *mockRenderRegistryPort) GetComponentMetadata(_ context.Context, _ string) (*render_dto.ComponentMetadata, error) {
	return nil, nil
}
func (m *mockRenderRegistryPort) GetAssetRawSVG(_ context.Context, _ string) (*render_domain.ParsedSvgData, error) {
	return nil, nil
}
func (m *mockRenderRegistryPort) BulkGetAssetRawSVG(_ context.Context, _ []string) (map[string]*render_domain.ParsedSvgData, error) {
	return nil, nil
}
func (m *mockRenderRegistryPort) BulkGetComponentMetadata(_ context.Context, _ []string) (map[string]*render_dto.ComponentMetadata, error) {
	return nil, nil
}
func (m *mockRenderRegistryPort) GetStats() render_domain.RegistryAdapterStats {
	return render_domain.RegistryAdapterStats{}
}
func (m *mockRenderRegistryPort) GetArtefactServePath(_ context.Context, _ string) string {
	return ""
}
func (m *mockRenderRegistryPort) UpsertArtefact(_ context.Context, _ string, _ string, _ io.Reader, _ string, _ []registry_dto.NamedProfile) (*registry_dto.ArtefactMeta, error) {
	return nil, nil
}

func TestLifecycleService_buildFileEventContext(t *testing.T) {
	t.Parallel()

	t.Run("builds context for valid file", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.BaseDir = "/project"
		dependencies.PathsConfig.AssetsSourceDir = "assets"

		service := mustBuildLifecycleService(t, dependencies)

		event := lifecycle_dto.FileEvent{
			Path: "/project/assets/logo.png",
			Type: lifecycle_dto.FileEventTypeCreate,
		}

		change, ok := service.buildFileEvent(t.Context(), event)

		assert.True(t, ok)
		assert.Equal(t, "assets/logo.png", change.relPath)
		assert.Contains(t, change.artefactID, "assets/logo.png")
	})

	t.Run("returns false for irrelevant file", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.PathsConfig.BaseDir = "/project"

		service := mustBuildLifecycleService(t, dependencies)

		event := lifecycle_dto.FileEvent{
			Path: "/project/node_modules/package.json",
			Type: lifecycle_dto.FileEventTypeCreate,
		}

		_, ok := service.buildFileEvent(t.Context(), event)

		assert.False(t, ok)
	})
}

func TestLifecycleService_updateBuildContext(t *testing.T) {
	t.Parallel()

	t.Run("adds entry point on create event", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.PagesSourceDir = "pages"

		service := mustBuildLifecycleService(t, dependencies)

		event := lifecycle_dto.FileEvent{
			Path: "/project/pages/new.pk",
			Type: lifecycle_dto.FileEventTypeCreate,
		}

		service.updateBuildContext(t.Context(), event, "pages/new.pk")

		assert.Len(t, service.entryPoints, 1)
	})

	t.Run("removes entry point on remove event", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.PagesSourceDir = "pages"

		service := mustBuildLifecycleService(t, dependencies)

		event := lifecycle_dto.FileEvent{
			Path: "/project/pages/old.pk",
			Type: lifecycle_dto.FileEventTypeCreate,
		}
		service.updateBuildContext(t.Context(), event, "pages/old.pk")
		assert.Len(t, service.entryPoints, 1)

		event.Type = lifecycle_dto.FileEventTypeRemove
		service.updateBuildContext(t.Context(), event, "pages/old.pk")

		assert.Empty(t, service.entryPoints)
	})

	t.Run("no-op without resolver", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.Resolver = nil

		service := mustBuildLifecycleService(t, dependencies)

		event := lifecycle_dto.FileEvent{
			Path: "/project/pages/new.pk",
			Type: lifecycle_dto.FileEventTypeCreate,
		}

		service.updateBuildContext(t.Context(), event, "pages/new.pk")

		assert.Empty(t, service.entryPoints)
	})

	t.Run("no-op for non-pk file", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.PagesSourceDir = "pages"

		service := mustBuildLifecycleService(t, dependencies)

		event := lifecycle_dto.FileEvent{
			Path: "/project/pages/style.css",
			Type: lifecycle_dto.FileEventTypeCreate,
		}

		service.updateBuildContext(t.Context(), event, "pages/style.css")

		assert.Empty(t, service.entryPoints)
	})
}

func TestLifecycleService_handleCoreSourceChange(t *testing.T) {
	t.Parallel()

	t.Run("requests a rebuild when a coordinator is present", func(t *testing.T) {
		t.Parallel()

		mockCoordinator := &mockTrackingCoordinatorService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.CoordinatorService = mockCoordinator
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.PagesSourceDir = "pages"

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "pages/home.pk",
			artefactID: "test-module/pages/home.pk",
			event: lifecycle_dto.FileEvent{
				Path: "/project/pages/home.pk",
				Type: lifecycle_dto.FileEventTypeWrite,
			},
		}

		service.handleCoreSourceChange(t.Context(), change, false)

		assert.True(t, mockCoordinator.rebuildCalled)
	})

	t.Run("skips the rebuild on initial seed", func(t *testing.T) {
		t.Parallel()

		mockCoordinator := &mockTrackingCoordinatorService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.CoordinatorService = mockCoordinator
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.PagesSourceDir = "pages"

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath: "pages/home.pk",
			event: lifecycle_dto.FileEvent{
				Path: "/project/pages/home.pk",
				Type: lifecycle_dto.FileEventTypeCreate,
			},
		}

		service.handleCoreSourceChange(t.Context(), change, true)

		assert.False(t, mockCoordinator.rebuildCalled)
	})
}

func TestLifecycleService_handleFileEvent(t *testing.T) {
	t.Parallel()

	t.Run("routes core source to handleCoreSourceChange", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockCoordinator := &mockTrackingCoordinatorService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.CoordinatorService = mockCoordinator
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.BaseDir = "/project"
		dependencies.PathsConfig.PagesSourceDir = "pages"

		service := mustBuildLifecycleService(t, dependencies)

		event := lifecycle_dto.FileEvent{
			Path: "/project/pages/home.pk",
			Type: lifecycle_dto.FileEventTypeWrite,
		}

		service.handleFileEvent(t.Context(), event, false)

		assert.True(t, mockCoordinator.rebuildCalled)
	})

	t.Run("routes asset files to handleAssetChange", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddFile("/project/assets/logo.png", []byte("png data"))

		mockRegistry := &mockTrackingRegistryService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.RegistryService = mockRegistry
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.BaseDir = "/project"
		dependencies.PathsConfig.AssetsSourceDir = "assets"

		service := mustBuildLifecycleService(t, dependencies)

		event := lifecycle_dto.FileEvent{
			Path: "/project/assets/logo.png",
			Type: lifecycle_dto.FileEventTypeCreate,
		}

		service.handleFileEvent(t.Context(), event, false)

		assert.Len(t, mockRegistry.upsertedArtefacts, 1)
	})

	t.Run("ignores irrelevant files", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockRegistry := &mockTrackingRegistryService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.RegistryService = mockRegistry
		dependencies.PathsConfig.BaseDir = "/project"

		service := mustBuildLifecycleService(t, dependencies)

		event := lifecycle_dto.FileEvent{
			Path: "/project/node_modules/package.json",
			Type: lifecycle_dto.FileEventTypeCreate,
		}

		service.handleFileEvent(t.Context(), event, false)

		assert.Empty(t, mockRegistry.upsertedArtefacts)
	})
}

func TestLifecycleService_handleAssetChange(t *testing.T) {
	t.Parallel()

	t.Run("upserts on create event", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddFile("/project/assets/logo.png", []byte("png data"))

		mockRegistry := &mockTrackingRegistryService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.RegistryService = mockRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "assets/logo.png",
			artefactID: "test-module/assets/logo.png",
			event: lifecycle_dto.FileEvent{
				Path: "/project/assets/logo.png",
				Type: lifecycle_dto.FileEventTypeCreate,
			},
		}

		service.handleAssetChange(t.Context(), change)

		assert.Len(t, mockRegistry.upsertedArtefacts, 1)
		assert.Equal(t, "test-module/assets/logo.png", mockRegistry.upsertedArtefacts[0])
	})

	t.Run("upserts on write event", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddFile("/project/assets/style.css", []byte("css data"))

		mockRegistry := &mockTrackingRegistryService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.RegistryService = mockRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "assets/style.css",
			artefactID: "test-module/assets/style.css",
			event: lifecycle_dto.FileEvent{
				Path: "/project/assets/style.css",
				Type: lifecycle_dto.FileEventTypeWrite,
			},
		}

		service.handleAssetChange(t.Context(), change)

		assert.Len(t, mockRegistry.upsertedArtefacts, 1)
	})

	t.Run("deletes on remove event", func(t *testing.T) {
		t.Parallel()

		mockRegistry := &mockTrackingRegistryService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RegistryService = mockRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "assets/old.png",
			artefactID: "test-module/assets/old.png",
			event: lifecycle_dto.FileEvent{
				Path: "/project/assets/old.png",
				Type: lifecycle_dto.FileEventTypeRemove,
			},
		}

		service.handleAssetChange(t.Context(), change)

		assert.Len(t, mockRegistry.deletedArtefacts, 1)
		assert.Equal(t, "test-module/assets/old.png", mockRegistry.deletedArtefacts[0])
	})

	t.Run("deletes on rename event", func(t *testing.T) {
		t.Parallel()

		mockRegistry := &mockTrackingRegistryService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RegistryService = mockRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "assets/renamed.png",
			artefactID: "test-module/assets/renamed.png",
			event: lifecycle_dto.FileEvent{
				Path: "/project/assets/renamed.png",
				Type: lifecycle_dto.FileEventTypeRename,
			},
		}

		service.handleAssetChange(t.Context(), change)

		assert.Len(t, mockRegistry.deletedArtefacts, 1)
	})
}

func TestLifecycleService_upsertAssetArtefact(t *testing.T) {
	t.Parallel()

	t.Run("successfully upserts artefact", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddFile("/project/assets/logo.png", []byte("png content"))

		mockRegistry := &mockTrackingRegistryService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.RegistryService = mockRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "assets/logo.png",
			artefactID: "test-module/assets/logo.png",
			event: lifecycle_dto.FileEvent{
				Path: "/project/assets/logo.png",
				Type: lifecycle_dto.FileEventTypeCreate,
			},
		}

		service.upsertAssetArtefact(t.Context(), change)

		assert.Len(t, mockRegistry.upsertedArtefacts, 1)
		assert.Equal(t, "test-module/assets/logo.png", mockRegistry.upsertedArtefacts[0])
		assert.Equal(t, []bool{true}, mockRegistry.profileMerges,
			"the watcher must merge its file-type profiles so the annotation pipeline's profiles survive an edit")
	})

	t.Run("ignores a file that no longer exists without logging an error", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()

		mockRegistry := &mockTrackingRegistryService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.RegistryService = mockRegistry

		service := mustBuildLifecycleService(t, dependencies)

		logOutput := new(bytes.Buffer)
		ctx := logger_domain.WithLogger(t.Context(),
			logger_domain.New(slog.New(slog.NewTextHandler(logOutput, nil)), "lifecycle-test"))

		change := fileEvent{
			relPath:    "assets/missing.png",
			artefactID: "test-module/assets/missing.png",
			event: lifecycle_dto.FileEvent{
				Path: "/project/assets/missing.png",
				Type: lifecycle_dto.FileEventTypeCreate,
			},
		}

		service.upsertAssetArtefact(ctx, change)

		assert.Empty(t, mockRegistry.upsertedArtefacts)
		assert.NotContains(t, logOutput.String(), "Failed to read updated asset file",
			"a file removed before it is read (an editor or sed temporary file) is not an error")
	})

	t.Run("logs error when registry upsert fails", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddFile("/project/assets/logo.png", []byte("png content"))

		mockRegistry := &mockTrackingRegistryService{
			upsertError: errors.New("registry error"),
		}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.RegistryService = mockRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "assets/logo.png",
			artefactID: "test-module/assets/logo.png",
			event: lifecycle_dto.FileEvent{
				Path: "/project/assets/logo.png",
				Type: lifecycle_dto.FileEventTypeCreate,
			},
		}

		service.upsertAssetArtefact(t.Context(), change)
	})
}

func TestLifecycleService_deleteAssetArtefact(t *testing.T) {
	t.Parallel()

	t.Run("successfully deletes artefact", func(t *testing.T) {
		t.Parallel()

		mockRegistry := &mockTrackingRegistryService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RegistryService = mockRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			artefactID: "test-module/assets/old.png",
		}

		service.deleteAssetArtefact(t.Context(), change)

		assert.Len(t, mockRegistry.deletedArtefacts, 1)
		assert.Equal(t, "test-module/assets/old.png", mockRegistry.deletedArtefacts[0])
	})

	t.Run("ignores ErrArtefactNotFound error", func(t *testing.T) {
		t.Parallel()

		mockRegistry := &mockTrackingRegistryService{
			deleteError: registry_domain.ErrArtefactNotFound,
		}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RegistryService = mockRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			artefactID: "test-module/assets/nonexistent.png",
		}

		service.deleteAssetArtefact(t.Context(), change)
	})

	t.Run("logs other delete errors", func(t *testing.T) {
		t.Parallel()

		mockRegistry := &mockTrackingRegistryService{
			deleteError: errors.New("storage error"),
		}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RegistryService = mockRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			artefactID: "test-module/assets/problematic.png",
		}

		service.deleteAssetArtefact(t.Context(), change)
	})
}

func TestLifecycleService_processBuildNotification(t *testing.T) {
	t.Parallel()

	t.Run("handles nil result gracefully", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		service := mustBuildLifecycleService(t, dependencies)

		notification := coordinator_domain.BuildNotification{
			CausationID: "test-123",
			Result:      nil,
		}

		service.processBuildNotification(t.Context(), notification)
	})

	t.Run("processes asset manifest when pipeline present", func(t *testing.T) {
		t.Parallel()

		mockPipeline := &mockTrackingAssetPipeline{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.AssetPipeline = mockPipeline

		service := mustBuildLifecycleService(t, dependencies)

		notification := coordinator_domain.BuildNotification{
			CausationID: "test-123",
			Result: &annotator_dto.ProjectAnnotationResult{
				FinalAssetManifest: []*annotator_dto.FinalAssetDependency{
					{SourcePath: "test-artefact"},
				},
			},
		}

		service.processBuildNotification(t.Context(), notification)

		assert.True(t, mockPipeline.processed)
	})
}

func TestLifecycleService_processAssetManifest(t *testing.T) {
	t.Parallel()

	t.Run("no-op when pipeline is nil", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.AssetPipeline = nil

		service := mustBuildLifecycleService(t, dependencies)

		result := &annotator_dto.ProjectAnnotationResult{
			FinalAssetManifest: []*annotator_dto.FinalAssetDependency{
				{SourcePath: "test-artefact"},
			},
		}

		service.processAssetManifest(t.Context(), result)
	})

	t.Run("no-op when manifest is empty", func(t *testing.T) {
		t.Parallel()

		mockPipeline := &mockTrackingAssetPipeline{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.AssetPipeline = mockPipeline

		service := mustBuildLifecycleService(t, dependencies)

		result := &annotator_dto.ProjectAnnotationResult{
			FinalAssetManifest: []*annotator_dto.FinalAssetDependency{},
		}

		service.processAssetManifest(t.Context(), result)

		assert.False(t, mockPipeline.processed)
	})

	t.Run("processes manifest when pipeline present and manifest non-empty", func(t *testing.T) {
		t.Parallel()

		mockPipeline := &mockTrackingAssetPipeline{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.AssetPipeline = mockPipeline

		service := mustBuildLifecycleService(t, dependencies)

		result := &annotator_dto.ProjectAnnotationResult{
			FinalAssetManifest: []*annotator_dto.FinalAssetDependency{
				{SourcePath: "test-artefact"},
			},
		}

		service.processAssetManifest(t.Context(), result)

		assert.True(t, mockPipeline.processed)
	})

	t.Run("logs error when pipeline processing fails", func(t *testing.T) {
		t.Parallel()

		mockPipeline := &mockTrackingAssetPipeline{
			processError: errors.New("pipeline error"),
		}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.AssetPipeline = mockPipeline

		service := mustBuildLifecycleService(t, dependencies)

		result := &annotator_dto.ProjectAnnotationResult{
			FinalAssetManifest: []*annotator_dto.FinalAssetDependency{
				{SourcePath: "test-artefact"},
			},
		}

		service.processAssetManifest(t.Context(), result)

		assert.True(t, mockPipeline.processed)
	})
}

type mockTrackingRegistryService struct {
	upsertError       error
	deleteError       error
	upsertedArtefacts []string
	deletedArtefacts  []string
	profileMerges     []bool
	mu                sync.Mutex
}

func (m *mockTrackingRegistryService) UpsertArtefact(_ context.Context, artefactID string, _ string, _ io.Reader, _ string, _ []registry_dto.NamedProfile, opts ...registry_domain.UpsertOption) (*registry_dto.ArtefactMeta, error) {
	m.mu.Lock()
	m.upsertedArtefacts = append(m.upsertedArtefacts, artefactID)
	m.profileMerges = append(m.profileMerges, registry_domain.UpsertMergesProfiles(opts...))
	upsertError := m.upsertError
	m.mu.Unlock()

	if upsertError != nil {
		return nil, upsertError
	}
	return &registry_dto.ArtefactMeta{}, nil
}

func (m *mockTrackingRegistryService) DeleteArtefact(_ context.Context, artefactID string) error {
	m.mu.Lock()
	m.deletedArtefacts = append(m.deletedArtefacts, artefactID)
	deleteError := m.deleteError
	m.mu.Unlock()

	return deleteError
}

func (m *mockTrackingRegistryService) AddVariant(_ context.Context, _ string, _ *registry_dto.Variant) (*registry_dto.ArtefactMeta, error) {
	return nil, nil
}
func (m *mockTrackingRegistryService) GetArtefact(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) {
	return nil, nil
}
func (m *mockTrackingRegistryService) GetMultipleArtefacts(_ context.Context, _ []string) ([]*registry_dto.ArtefactMeta, error) {
	return nil, nil
}
func (m *mockTrackingRegistryService) ListAllArtefactIDs(_ context.Context) ([]string, error) {
	return nil, nil
}
func (m *mockTrackingRegistryService) SearchArtefacts(_ context.Context, _ registry_domain.SearchQuery) ([]*registry_dto.ArtefactMeta, error) {
	return nil, nil
}
func (m *mockTrackingRegistryService) SearchArtefactsByTagValues(_ context.Context, _ string, _ []string) ([]*registry_dto.ArtefactMeta, error) {
	return nil, nil
}
func (m *mockTrackingRegistryService) FindArtefactByVariantStorageKey(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) {
	return nil, nil
}
func (m *mockTrackingRegistryService) GetVariantData(_ context.Context, _ *registry_dto.Variant) (io.ReadCloser, error) {
	return nil, nil
}
func (m *mockTrackingRegistryService) GetVariantChunk(_ context.Context, _ *registry_dto.Variant, _ string) (io.ReadCloser, error) {
	return nil, nil
}
func (m *mockTrackingRegistryService) GetVariantDataRange(_ context.Context, _ *registry_dto.Variant, _, _ int64) (io.ReadCloser, error) {
	return nil, nil
}
func (m *mockTrackingRegistryService) GetBlobStore(_ string) (registry_domain.BlobStore, error) {
	return nil, nil
}
func (m *mockTrackingRegistryService) PopGCHints(_ context.Context, _ int) ([]registry_dto.GCHint, error) {
	return nil, nil
}
func (m *mockTrackingRegistryService) GetBlobRefCount(_ context.Context, _ string) (int, error) {
	return 0, nil
}
func (m *mockTrackingRegistryService) ListBlobStoreIDs() []string {
	return nil
}
func (m *mockTrackingRegistryService) ArtefactEventsPublished() int64 {
	return 0
}

func (m *mockTrackingRegistryService) ArtefactEventsIssued() int64 {
	return 0
}

func (m *mockTrackingRegistryService) FlushArtefactEvents(context.Context) int {
	return 0
}

type mockTrackingAssetPipeline struct {
	processError error
	processed    bool
}

func (m *mockTrackingAssetPipeline) ProcessBuildResult(_ context.Context, _ *annotator_dto.ProjectAnnotationResult) error {
	m.processed = true
	return m.processError
}

type mockTrackingInterpretedOrchestrator struct {
	buildError            error
	markDirtyError        error
	runner                templater_domain.ManifestRunnerPort
	removedComponentPath  string
	initialised           bool
	buildCalled           bool
	markDirtyCalled       bool
	removeComponentCalled bool
	invalidatedPackages   bool
}

func (m *mockTrackingInterpretedOrchestrator) InvalidateUserPackages() {
	m.invalidatedPackages = true
}

func (m *mockTrackingInterpretedOrchestrator) BuildRunner(_ context.Context, _ *annotator_dto.ProjectAnnotationResult, _ coordinator_dto.BuildGeneration) (templater_domain.ManifestRunnerPort, error) {
	m.buildCalled = true
	if m.buildError != nil {
		return nil, m.buildError
	}
	return m.runner, nil
}

func (m *mockTrackingInterpretedOrchestrator) MarkDirty(_ context.Context, _ *annotator_dto.ProjectAnnotationResult, _ coordinator_dto.BuildGeneration) error {
	m.markDirtyCalled = true
	return m.markDirtyError
}

func (m *mockTrackingInterpretedOrchestrator) MarkComponentsDirty(_ context.Context, _ *annotator_dto.ProjectAnnotationResult, _ coordinator_dto.BuildGeneration) error {
	return nil
}

func (m *mockTrackingInterpretedOrchestrator) IsInitialised() bool {
	return m.initialised
}

func (m *mockTrackingInterpretedOrchestrator) GetAffectedComponents(_ string) []string { return nil }

func (m *mockTrackingInterpretedOrchestrator) ProactiveRecompile(_ context.Context) error {
	return nil
}

func (m *mockTrackingInterpretedOrchestrator) RemoveComponent(_ context.Context, relPath string) {
	m.removeComponentCalled = true
	m.removedComponentPath = relPath
}

type mockTrackingCoordinatorService struct {
	rebuildCalled bool
}

func (m *mockTrackingCoordinatorService) Subscribe(_ string) (<-chan coordinator_domain.BuildNotification, coordinator_domain.UnsubscribeFunc) {
	return make(chan coordinator_domain.BuildNotification), func() {}
}

func (m *mockTrackingCoordinatorService) LastResultOrBuild(_ context.Context, _ coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
	return nil, nil
}

func (m *mockTrackingCoordinatorService) GetOrBuildGeneration(_ context.Context, _ coordinator_dto.PreparedRequest) (coordinator_dto.BuildOutcome, error) {
	return coordinator_dto.BuildOutcome{}, nil
}

func (m *mockTrackingCoordinatorService) RequestRebuild(_ context.Context, _ coordinator_dto.PreparedRequest) {
	m.rebuildCalled = true
}

func (m *mockTrackingCoordinatorService) GetLastSuccessfulBuild() (*annotator_dto.ProjectAnnotationResult, bool) {
	return nil, false
}

func (m *mockTrackingCoordinatorService) Invalidate(_ context.Context) error {
	return nil
}

func (m *mockTrackingCoordinatorService) Shutdown(_ context.Context) {}

func TestLifecycleService_watchLoop(t *testing.T) {
	t.Parallel()

	t.Run("exits on context cancellation", func(t *testing.T) {
		t.Parallel()

		events := make(chan lifecycle_dto.FileEvent, 10)
		service := newLifecycleTestBuilder().BuildInternal(t)
		service.stopChan = make(chan struct{})

		ctx, cancel := context.WithCancelCause(t.Context())

		done := make(chan struct{})
		go func() {
			service.watchLoop(ctx, events)
			close(done)
		}()

		cancel(fmt.Errorf("test: simulating cancelled context"))

		select {
		case <-done:

		case <-time.After(time.Second):
			t.Error("watchLoop did not exit on context cancellation")
		}
	})

	t.Run("exits on stop channel close", func(t *testing.T) {
		t.Parallel()

		events := make(chan lifecycle_dto.FileEvent, 10)
		service := newLifecycleTestBuilder().BuildInternal(t)
		service.stopChan = make(chan struct{})

		ctx := t.Context()

		done := make(chan struct{})
		go func() {
			service.watchLoop(ctx, events)
			close(done)
		}()

		close(service.stopChan)

		select {
		case <-done:

		case <-time.After(time.Second):
			t.Error("watchLoop did not exit on stop channel close")
		}
	})

	t.Run("exits on events channel close", func(t *testing.T) {
		t.Parallel()

		events := make(chan lifecycle_dto.FileEvent, 10)
		service := newLifecycleTestBuilder().BuildInternal(t)
		service.stopChan = make(chan struct{})

		ctx := t.Context()

		done := make(chan struct{})
		go func() {
			service.watchLoop(ctx, events)
			close(done)
		}()

		close(events)

		select {
		case <-done:

		case <-time.After(time.Second):
			t.Error("watchLoop did not exit on events channel close")
		}
	})

	t.Run("processes file events", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddDir("/project/assets")
		mockFS.AddFile("/project/assets/test.css", []byte("css content"))

		events := make(chan lifecycle_dto.FileEvent, 10)
		mockRegistry := &mockTrackingRegistryService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.RegistryService = mockRegistry
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.BaseDir = "/project"
		dependencies.PathsConfig.AssetsSourceDir = "assets"

		service := mustBuildLifecycleService(t, dependencies)
		service.stopChan = make(chan struct{})

		ctx, cancel := context.WithCancelCause(t.Context())

		done := make(chan struct{})
		go func() {
			service.watchLoop(ctx, events)
			close(done)
		}()

		events <- lifecycle_dto.FileEvent{
			Path: "/project/assets/test.css",
			Type: lifecycle_dto.FileEventTypeCreate,
		}

		time.Sleep(50 * time.Millisecond)

		cancel(fmt.Errorf("test: cleanup"))
		<-done

		assert.GreaterOrEqual(t, len(mockRegistry.upsertedArtefacts), 1)
	})
}

func TestLifecycleService_buildFileEventContext_pathConversion(t *testing.T) {
	t.Parallel()

	t.Run("converts backslashes to forward slashes", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddDir("/project/assets")
		mockFS.AddDir("/project/assets/nested")
		mockFS.AddDir("/project/assets/nested/deep")
		mockFS.AddFile("/project/assets/nested/deep/file.css", []byte("css"))

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.BaseDir = "/project"
		dependencies.PathsConfig.AssetsSourceDir = "assets"

		service := mustBuildLifecycleService(t, dependencies)

		event := lifecycle_dto.FileEvent{
			Path: "/project/assets/nested/deep/file.css",
			Type: lifecycle_dto.FileEventTypeCreate,
		}

		change, ok := service.buildFileEvent(t.Context(), event)

		assert.True(t, ok)

		assert.Equal(t, "assets/nested/deep/file.css", change.relPath)
		assert.NotContains(t, change.relPath, "\\")
	})

	t.Run("builds correct artefact ID with module name", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddDir("/project/assets")
		mockFS.AddFile("/project/assets/logo.png", []byte("png"))

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.BaseDir = "/project"
		dependencies.PathsConfig.AssetsSourceDir = "assets"

		service := mustBuildLifecycleService(t, dependencies)

		event := lifecycle_dto.FileEvent{
			Path: "/project/assets/logo.png",
			Type: lifecycle_dto.FileEventTypeCreate,
		}

		change, ok := service.buildFileEvent(t.Context(), event)

		assert.True(t, ok)
		assert.Equal(t, "test-module/assets/logo.png", change.artefactID)
	})

	t.Run("handles relative path computation error", func(t *testing.T) {
		t.Parallel()

		mockFS := &mockFailingRelFileSystem{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.PathsConfig.BaseDir = "/project"

		service := mustBuildLifecycleService(t, dependencies)

		event := lifecycle_dto.FileEvent{
			Path: "/completely/different/path/file.css",
			Type: lifecycle_dto.FileEventTypeCreate,
		}

		_, ok := service.buildFileEvent(t.Context(), event)

		assert.False(t, ok)
	})
}

type mockTrackingRenderer struct {
	buildThemeCSSError  error
	buildThemeCSSResult []byte
}

func (m *mockTrackingRenderer) BuildThemeCSS(_ context.Context, _ *config.WebsiteConfig) ([]byte, error) {
	if m.buildThemeCSSError != nil {
		return nil, m.buildThemeCSSError
	}
	return m.buildThemeCSSResult, nil
}

func (m *mockTrackingRenderer) CollectMetadata(_ context.Context, _ *http.Request, _ *templater_dto.InternalMetadata, _ *config.WebsiteConfig) ([]render_dto.LinkHeader, *render_dto.ProbeData, error) {
	return nil, nil, nil
}

func (m *mockTrackingRenderer) RenderAST(_ context.Context, _ io.Writer, _ http.ResponseWriter, _ *http.Request, _ render_domain.RenderASTOptions) error {
	return nil
}

func (*mockTrackingRenderer) RenderBody(_ context.Context, _ http.ResponseWriter, _ *http.Request, _ render_domain.RenderASTOptions) (*render_dto.RenderedBody, error) {
	return nil, nil
}

func (m *mockTrackingRenderer) RenderEmail(_ context.Context, _ io.Writer, _ *http.Request, _ render_domain.RenderEmailOptions) ([]*email_dto.EmailAssetRequest, error) {
	return nil, nil
}

func (m *mockTrackingRenderer) RenderASTToPlainText(_ context.Context, _ *ast_domain.TemplateAST) (string, error) {
	return "", nil
}

type mockFailingRelFileSystem struct{}

func (m *mockFailingRelFileSystem) WalkDir(_ string, _ fs.WalkDirFunc) error {
	return nil
}

func (m *mockFailingRelFileSystem) Open(_ string) (io.ReadCloser, error) {
	return nil, fs.ErrNotExist
}

func (m *mockFailingRelFileSystem) Stat(_ string) (fs.FileInfo, error) {
	return nil, fs.ErrNotExist
}

func (m *mockFailingRelFileSystem) Rel(_, _ string) (string, error) {
	return "", errors.New("cannot compute relative path")
}

func (m *mockFailingRelFileSystem) Join(element ...string) string {
	return filepath.Join(element...)
}

func (m *mockFailingRelFileSystem) IsNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}

type mockCountingRegistryService struct {
	upsertCount atomic.Int64
}

func (m *mockCountingRegistryService) UpsertArtefact(_ context.Context, _ string, _ string, _ io.Reader, _ string, _ []registry_dto.NamedProfile, _ ...registry_domain.UpsertOption) (*registry_dto.ArtefactMeta, error) {
	m.upsertCount.Add(1)
	return &registry_dto.ArtefactMeta{}, nil
}

func (m *mockCountingRegistryService) DeleteArtefact(_ context.Context, _ string) error {
	return nil
}

func (m *mockCountingRegistryService) AddVariant(_ context.Context, _ string, _ *registry_dto.Variant) (*registry_dto.ArtefactMeta, error) {
	return nil, nil
}
func (m *mockCountingRegistryService) GetArtefact(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) {
	return nil, nil
}
func (m *mockCountingRegistryService) GetMultipleArtefacts(_ context.Context, _ []string) ([]*registry_dto.ArtefactMeta, error) {
	return nil, nil
}
func (m *mockCountingRegistryService) ListAllArtefactIDs(_ context.Context) ([]string, error) {
	return nil, nil
}
func (m *mockCountingRegistryService) SearchArtefacts(_ context.Context, _ registry_domain.SearchQuery) ([]*registry_dto.ArtefactMeta, error) {
	return nil, nil
}
func (m *mockCountingRegistryService) SearchArtefactsByTagValues(_ context.Context, _ string, _ []string) ([]*registry_dto.ArtefactMeta, error) {
	return nil, nil
}
func (m *mockCountingRegistryService) FindArtefactByVariantStorageKey(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) {
	return nil, nil
}
func (m *mockCountingRegistryService) GetVariantData(_ context.Context, _ *registry_dto.Variant) (io.ReadCloser, error) {
	return nil, nil
}
func (m *mockCountingRegistryService) GetVariantChunk(_ context.Context, _ *registry_dto.Variant, _ string) (io.ReadCloser, error) {
	return nil, nil
}
func (m *mockCountingRegistryService) GetVariantDataRange(_ context.Context, _ *registry_dto.Variant, _, _ int64) (io.ReadCloser, error) {
	return nil, nil
}
func (m *mockCountingRegistryService) GetBlobStore(_ string) (registry_domain.BlobStore, error) {
	return nil, nil
}
func (m *mockCountingRegistryService) PopGCHints(_ context.Context, _ int) ([]registry_dto.GCHint, error) {
	return nil, nil
}
func (m *mockCountingRegistryService) GetBlobRefCount(_ context.Context, _ string) (int, error) {
	return 0, nil
}
func (m *mockCountingRegistryService) ListBlobStoreIDs() []string {
	return nil
}
func (m *mockCountingRegistryService) ArtefactEventsPublished() int64 {
	return 0
}

func (m *mockCountingRegistryService) ArtefactEventsIssued() int64 {
	return 0
}

func (m *mockCountingRegistryService) FlushArtefactEvents(context.Context) int {
	return 0
}

type mockTrackingClearComponentRenderRegistry struct {
	mockRenderRegistryPort
	clearedComponentIDs []string
}

func (m *mockTrackingClearComponentRenderRegistry) ClearComponentCache(_ context.Context, componentType string) {
	m.clearedComponentIDs = append(m.clearedComponentIDs, componentType)
}

type mockTrackingFileSystemWatcher struct {
	eventsChan   chan lifecycle_dto.FileEvent
	updateError  error
	updatedFiles []string
	updateCalled bool
}

func (w *mockTrackingFileSystemWatcher) Watch(_ context.Context, _, _ []string) (<-chan lifecycle_dto.FileEvent, error) {
	return w.eventsChan, nil
}

func (w *mockTrackingFileSystemWatcher) UpdateWatchedFiles(_ context.Context, files []string) error {
	w.updateCalled = true
	w.updatedFiles = files
	return w.updateError
}

func (w *mockTrackingFileSystemWatcher) Close() error {
	return nil
}

type mockTrackingComponentRegistry struct {
	registerError        error
	registeredComponents []component_dto.ComponentDefinition
}

func (m *mockTrackingComponentRegistry) Register(definition component_dto.ComponentDefinition) error {
	if m.registerError != nil {
		return m.registerError
	}
	m.registeredComponents = append(m.registeredComponents, definition)
	return nil
}

func (m *mockTrackingComponentRegistry) RegisterBatch(_ []component_dto.ComponentDefinition) error {
	return nil
}

func (m *mockTrackingComponentRegistry) IsRegistered(_ string) bool {
	return false
}

func (m *mockTrackingComponentRegistry) Get(_ string) (*component_dto.ComponentDefinition, bool) {
	return nil, false
}

func (m *mockTrackingComponentRegistry) All() []component_dto.ComponentDefinition {
	return m.registeredComponents
}

func (m *mockTrackingComponentRegistry) Count() int {
	return len(m.registeredComponents)
}

func (m *mockTrackingComponentRegistry) TagNames() []string {
	names := make([]string, len(m.registeredComponents))
	for i, c := range m.registeredComponents {
		names[i] = c.TagName
	}
	return names
}

type moduleBoundaryResult struct {
	err        error
	moduleBase string
	subpath    string
}

type moduleDirResult struct {
	err       error
	directory string
}

type mockTrackingResolver struct {
	moduleBoundaries map[string]moduleBoundaryResult
	moduleDirs       map[string]moduleDirResult
	moduleName       string
}

func (m *mockTrackingResolver) DetectLocalModule(_ context.Context) error { return nil }
func (m *mockTrackingResolver) GetModuleName() string                     { return m.moduleName }
func (m *mockTrackingResolver) GetBaseDir() string                        { return "/test" }
func (m *mockTrackingResolver) ResolvePKPath(_ context.Context, _, _ string) (string, error) {
	return "", nil
}
func (m *mockTrackingResolver) ResolveCSSPath(_ context.Context, _, _ string) (string, error) {
	return "", nil
}
func (m *mockTrackingResolver) ResolveAssetPath(_ context.Context, _, _ string) (string, error) {
	return "", nil
}
func (m *mockTrackingResolver) ConvertEntryPointPathToManifestKey(_ string) string { return "" }

func (m *mockTrackingResolver) GetModuleDir(_ context.Context, moduleBase string) (string, error) {
	if result, ok := m.moduleDirs[moduleBase]; ok {
		return result.directory, result.err
	}
	return "", errors.New("module not found: " + moduleBase)
}

func (m *mockTrackingResolver) FindModuleBoundary(_ context.Context, modulePath string) (string, string, error) {
	if result, ok := m.moduleBoundaries[modulePath]; ok {
		return result.moduleBase, result.subpath, result.err
	}
	return "", "", errors.New("boundary not found: " + modulePath)
}

func TestLifecycleService_clearComponentCacheIfNeeded(t *testing.T) {
	t.Parallel()

	t.Run("clears component cache for pkc files", func(t *testing.T) {
		t.Parallel()

		mockRenderRegistry := &mockTrackingClearComponentRenderRegistry{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RenderRegistryPort = mockRenderRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "components/my-button.pkc",
			artefactID: "test-module/components/my-button.pkc",
			event: lifecycle_dto.FileEvent{
				Path: "/project/components/my-button.pkc",
				Type: lifecycle_dto.FileEventTypeWrite,
			},
		}

		service.clearComponentCacheIfNeeded(t.Context(), change)

		require.Len(t, mockRenderRegistry.clearedComponentIDs, 1)
		assert.Equal(t, "my-button", mockRenderRegistry.clearedComponentIDs[0])
	})

	t.Run("does not clear cache for non-pkc files", func(t *testing.T) {
		t.Parallel()

		mockRenderRegistry := &mockTrackingClearComponentRenderRegistry{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RenderRegistryPort = mockRenderRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "assets/style.css",
			artefactID: "test-module/assets/style.css",
			event: lifecycle_dto.FileEvent{
				Path: "/project/assets/style.css",
				Type: lifecycle_dto.FileEventTypeWrite,
			},
		}

		service.clearComponentCacheIfNeeded(t.Context(), change)

		assert.Empty(t, mockRenderRegistry.clearedComponentIDs)
	})

	t.Run("no-op when render registry is nil", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RenderRegistryPort = nil

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "components/my-button.pkc",
			artefactID: "test-module/components/my-button.pkc",
			event: lifecycle_dto.FileEvent{
				Path: "/project/components/my-button.pkc",
				Type: lifecycle_dto.FileEventTypeWrite,
			},
		}

		service.clearComponentCacheIfNeeded(t.Context(), change)
	})

	t.Run("derives tag name from filename without extension", func(t *testing.T) {
		t.Parallel()

		mockRenderRegistry := &mockTrackingClearComponentRenderRegistry{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RenderRegistryPort = mockRenderRegistry

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "components/nested/fancy-card.pkc",
			artefactID: "test-module/components/nested/fancy-card.pkc",
			event: lifecycle_dto.FileEvent{
				Path: "/project/components/nested/fancy-card.pkc",
				Type: lifecycle_dto.FileEventTypeWrite,
			},
		}

		service.clearComponentCacheIfNeeded(t.Context(), change)

		require.Len(t, mockRenderRegistry.clearedComponentIDs, 1)
		assert.Equal(t, "fancy-card", mockRenderRegistry.clearedComponentIDs[0])
	})
}

func TestLifecycleService_extractAssetPathsFromManifest(t *testing.T) {
	t.Parallel()

	t.Run("extracts paths with module prefix stripped", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.BaseDir = "/project"

		service := mustBuildLifecycleService(t, dependencies)

		result := &annotator_dto.ProjectAnnotationResult{
			FinalAssetManifest: []*annotator_dto.FinalAssetDependency{
				{
					SourcePath:           "test-module/assets/logo.png",
					AssetType:            "img",
					TransformationParams: nil,
				},
				{
					SourcePath:           "test-module/assets/style.css",
					AssetType:            "css",
					TransformationParams: nil,
				},
			},
		}

		paths := service.extractAssetPathsFromManifest(result)

		require.Len(t, paths, 2)
		assert.Contains(t, paths[0], "assets/logo.png")
		assert.Contains(t, paths[1], "assets/style.css")
	})

	t.Run("handles paths without module prefix", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.Resolver = nil
		dependencies.PathsConfig.BaseDir = "/project"

		service := mustBuildLifecycleService(t, dependencies)

		result := &annotator_dto.ProjectAnnotationResult{
			FinalAssetManifest: []*annotator_dto.FinalAssetDependency{
				{
					SourcePath:           "assets/image.jpg",
					AssetType:            "img",
					TransformationParams: nil,
				},
			},
		}

		paths := service.extractAssetPathsFromManifest(result)

		require.Len(t, paths, 1)
		assert.Contains(t, paths[0], "assets/image.jpg")
	})

	t.Run("returns empty for empty manifest", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()

		service := mustBuildLifecycleService(t, dependencies)

		result := &annotator_dto.ProjectAnnotationResult{
			FinalAssetManifest: []*annotator_dto.FinalAssetDependency{},
		}

		paths := service.extractAssetPathsFromManifest(result)

		assert.Empty(t, paths)
	})
}

func TestLifecycleService_updateWatchedFilesFromBuild(t *testing.T) {
	t.Parallel()

	t.Run("no-op when watcher is nil", func(t *testing.T) {
		t.Parallel()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.WatcherAdapter = nil

		service := mustBuildLifecycleService(t, dependencies)

		result := &annotator_dto.ProjectAnnotationResult{
			FinalAssetManifest: []*annotator_dto.FinalAssetDependency{
				{SourcePath: "test-artefact", AssetType: "img", TransformationParams: nil},
			},
		}

		service.updateWatchedFilesFromBuild(t.Context(), result)
	})

	t.Run("no-op when manifest is nil", func(t *testing.T) {
		t.Parallel()

		mockWatcher := &MockFileSystemWatcher{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.WatcherAdapter = mockWatcher

		service := mustBuildLifecycleService(t, dependencies)

		result := &annotator_dto.ProjectAnnotationResult{}

		service.updateWatchedFilesFromBuild(t.Context(), result)
	})

	t.Run("updates watcher with asset paths", func(t *testing.T) {
		t.Parallel()

		mockWatcher := &mockTrackingFileSystemWatcher{
			eventsChan: make(chan lifecycle_dto.FileEvent, 100),
		}
		mockFS := NewMockFileSystem()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.WatcherAdapter = mockWatcher
		dependencies.FileSystem = mockFS
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.BaseDir = "/project"

		service := mustBuildLifecycleService(t, dependencies)

		result := &annotator_dto.ProjectAnnotationResult{
			FinalAssetManifest: []*annotator_dto.FinalAssetDependency{
				{SourcePath: "test-module/assets/logo.png", AssetType: "img", TransformationParams: nil},
			},
		}

		service.updateWatchedFilesFromBuild(t.Context(), result)

		assert.True(t, mockWatcher.updateCalled)
		require.Len(t, mockWatcher.updatedFiles, 1)
	})

	t.Run("logs error when update fails", func(t *testing.T) {
		t.Parallel()

		mockWatcher := &mockTrackingFileSystemWatcher{
			eventsChan:  make(chan lifecycle_dto.FileEvent, 100),
			updateError: errors.New("update failed"),
		}
		mockFS := NewMockFileSystem()

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.WatcherAdapter = mockWatcher
		dependencies.FileSystem = mockFS
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.BaseDir = "/project"

		service := mustBuildLifecycleService(t, dependencies)

		result := &annotator_dto.ProjectAnnotationResult{
			FinalAssetManifest: []*annotator_dto.FinalAssetDependency{
				{SourcePath: "test-module/assets/logo.png", AssetType: "img", TransformationParams: nil},
			},
		}

		service.updateWatchedFilesFromBuild(t.Context(), result)
		assert.True(t, mockWatcher.updateCalled)
	})
}

func TestLifecycleService_handleCoreSourceChange_pkcFile(t *testing.T) {
	t.Parallel()

	t.Run("upserts artefact for pkc file change", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddFile("/project/components/my-comp.pkc", []byte("component source"))

		mockRegistry := &mockTrackingRegistryService{}
		mockRenderRegistry := &mockTrackingClearComponentRenderRegistry{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.RegistryService = mockRegistry
		dependencies.RenderRegistryPort = mockRenderRegistry
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.BaseDir = "/project"
		dependencies.PathsConfig.ComponentsSourceDir = "components"

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "components/my-comp.pkc",
			artefactID: "test-module/components/my-comp.pkc",
			event: lifecycle_dto.FileEvent{
				Path: "/project/components/my-comp.pkc",
				Type: lifecycle_dto.FileEventTypeWrite,
			},
		}

		service.handleCoreSourceChange(t.Context(), change, false)

		require.Len(t, mockRenderRegistry.clearedComponentIDs, 1)
		assert.Equal(t, "my-comp", mockRenderRegistry.clearedComponentIDs[0])
		assert.Len(t, mockRegistry.upsertedArtefacts, 1)
	})

	t.Run("does not upsert pkc on initial seed", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddFile("/project/components/my-comp.pkc", []byte("component source"))

		mockRegistry := &mockTrackingRegistryService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.RegistryService = mockRegistry
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.BaseDir = "/project"
		dependencies.PathsConfig.ComponentsSourceDir = "components"

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "components/my-comp.pkc",
			artefactID: "test-module/components/my-comp.pkc",
			event: lifecycle_dto.FileEvent{
				Path: "/project/components/my-comp.pkc",
				Type: lifecycle_dto.FileEventTypeCreate,
			},
		}

		service.handleCoreSourceChange(t.Context(), change, true)

		assert.Empty(t, mockRegistry.upsertedArtefacts)
	})

	t.Run("requests rebuild when a coordinator is present", func(t *testing.T) {
		t.Parallel()

		mockCoordinator := &mockTrackingCoordinatorService{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.CoordinatorService = mockCoordinator
		dependencies.Resolver = &resolver_domain.MockResolver{
			GetModuleNameFunc: func() string { return "test-module" },
			GetBaseDirFunc:    func() string { return "/test" },
		}
		dependencies.PathsConfig.PagesSourceDir = "pages"

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "pages/home.pk",
			artefactID: "test-module/pages/home.pk",
			event: lifecycle_dto.FileEvent{
				Path: "/project/pages/home.pk",
				Type: lifecycle_dto.FileEventTypeWrite,
			},
		}

		service.handleCoreSourceChange(t.Context(), change, false)

		assert.True(t, mockCoordinator.rebuildCalled)
	})
}

func TestLifecycleService_discoverAndRegisterComponents(t *testing.T) {
	t.Parallel()

	t.Run("registers local pkc files", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddDir("/project/components")
		mockFS.AddFile("/project/components/my-button.pkc", []byte("button"))
		mockFS.AddFile("/project/components/my-card.pkc", []byte("card"))

		mockComponentRegistry := &mockTrackingComponentRegistry{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.ComponentRegistry = mockComponentRegistry
		dependencies.PathsConfig.BaseDir = "/project"
		dependencies.PathsConfig.ComponentsSourceDir = "components"

		service := mustBuildLifecycleService(t, dependencies)

		err := service.discoverAndRegisterComponents(t.Context())

		assert.NoError(t, err)
		assert.Len(t, mockComponentRegistry.registeredComponents, 2)
	})

	t.Run("handles non-existent components directory", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()

		mockComponentRegistry := &mockTrackingComponentRegistry{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.ComponentRegistry = mockComponentRegistry
		dependencies.PathsConfig.BaseDir = "/project"
		dependencies.PathsConfig.ComponentsSourceDir = "components"

		service := mustBuildLifecycleService(t, dependencies)

		err := service.discoverAndRegisterComponents(t.Context())

		assert.NoError(t, err)
		assert.Empty(t, mockComponentRegistry.registeredComponents)
	})

	t.Run("skips non-pkc files", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddDir("/project/components")
		mockFS.AddFile("/project/components/my-button.pkc", []byte("button"))
		mockFS.AddFile("/project/components/readme.md", []byte("docs"))
		mockFS.AddFile("/project/components/style.css", []byte("css"))

		mockComponentRegistry := &mockTrackingComponentRegistry{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.ComponentRegistry = mockComponentRegistry
		dependencies.PathsConfig.BaseDir = "/project"
		dependencies.PathsConfig.ComponentsSourceDir = "components"

		service := mustBuildLifecycleService(t, dependencies)

		err := service.discoverAndRegisterComponents(t.Context())

		assert.NoError(t, err)
		assert.Len(t, mockComponentRegistry.registeredComponents, 1)
		assert.Equal(t, "my-button", mockComponentRegistry.registeredComponents[0].TagName)
	})

	t.Run("handles empty components directory config", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockComponentRegistry := &mockTrackingComponentRegistry{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.ComponentRegistry = mockComponentRegistry
		dependencies.PathsConfig.BaseDir = "/project"
		dependencies.PathsConfig.ComponentsSourceDir = ""

		service := mustBuildLifecycleService(t, dependencies)

		err := service.discoverAndRegisterComponents(t.Context())

		assert.NoError(t, err)
		assert.Empty(t, mockComponentRegistry.registeredComponents)
	})

	t.Run("records registration errors without failing", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddDir("/project/components")
		mockFS.AddFile("/project/components/my-button.pkc", []byte("button"))

		mockComponentRegistry := &mockTrackingComponentRegistry{
			registerError: errors.New("duplicate tag name"),
		}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.ComponentRegistry = mockComponentRegistry
		dependencies.PathsConfig.BaseDir = "/project"
		dependencies.PathsConfig.ComponentsSourceDir = "components"

		service := mustBuildLifecycleService(t, dependencies)

		err := service.discoverAndRegisterComponents(t.Context())

		assert.NoError(t, err)
	})
}

func TestLifecycleService_walkAndRegisterLocalComponents(t *testing.T) {
	t.Parallel()

	t.Run("registers components and returns count", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddDir("/project/components")
		mockFS.AddFile("/project/components/my-button.pkc", []byte("button"))
		mockFS.AddFile("/project/components/my-card.pkc", []byte("card"))

		mockComponentRegistry := &mockTrackingComponentRegistry{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.ComponentRegistry = mockComponentRegistry
		dependencies.PathsConfig.BaseDir = "/project"

		service := mustBuildLifecycleService(t, dependencies)

		registered, regErrors, err := service.walkAndRegisterLocalComponents(t.Context(), "/project/components", "/project")

		assert.NoError(t, err)
		assert.Equal(t, 2, registered)
		assert.Empty(t, regErrors)
	})

	t.Run("returns not-exist error for missing directory", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockComponentRegistry := &mockTrackingComponentRegistry{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.ComponentRegistry = mockComponentRegistry
		dependencies.PathsConfig.BaseDir = "/project"

		service := mustBuildLifecycleService(t, dependencies)

		_, _, err := service.walkAndRegisterLocalComponents(t.Context(), "/project/nonexistent", "/project")

		assert.Error(t, err)
	})

	t.Run("collects registration errors", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddDir("/project/components")
		mockFS.AddFile("/project/components/bad-comp.pkc", []byte("bad"))

		mockComponentRegistry := &mockTrackingComponentRegistry{
			registerError: errors.New("registration failed"),
		}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.FileSystem = mockFS
		dependencies.ComponentRegistry = mockComponentRegistry
		dependencies.PathsConfig.BaseDir = "/project"

		service := mustBuildLifecycleService(t, dependencies)

		registered, regErrors, err := service.walkAndRegisterLocalComponents(t.Context(), "/project/components", "/project")

		assert.NoError(t, err)
		assert.Equal(t, 0, registered)
		assert.Len(t, regErrors, 1)
	})
}

func TestSandboxedFileSystem_Rel(t *testing.T) {
	t.Parallel()

	fsys := &sandboxedFileSystem{}

	rel, err := fsys.Rel("/home/user/project", "/home/user/project/src/main.go")
	require.NoError(t, err)
	assert.Equal(t, "src/main.go", rel)
}

func TestSandboxedFileSystem_Join(t *testing.T) {
	t.Parallel()

	fsys := &sandboxedFileSystem{}

	result := fsys.Join("a", "b", "c")
	assert.Equal(t, "a/b/c", result)
}

func TestSandboxedFileSystem_IsNotExist(t *testing.T) {
	t.Parallel()

	t.Run("returns true for os.ErrNotExist", func(t *testing.T) {
		t.Parallel()

		fsys := &sandboxedFileSystem{}

		assert.True(t, fsys.IsNotExist(os.ErrNotExist))
	})

	t.Run("returns false for other errors", func(t *testing.T) {
		t.Parallel()

		fsys := &sandboxedFileSystem{}

		assert.False(t, fsys.IsNotExist(os.ErrPermission))
	})

	t.Run("returns false for nil error", func(t *testing.T) {
		t.Parallel()

		fsys := &sandboxedFileSystem{}

		assert.False(t, fsys.IsNotExist(nil))
	})
}

func newPublishingService(t *testing.T, orchestrator *mockTrackingInterpretedOrchestrator, withRoutes bool) (*lifecycleService, *publisherFakes) {
	t.Helper()
	fakes := &publisherFakes{}
	publisherDependencies := GenerationPublisherDependencies{
		Orchestrator: orchestrator,
		Runners:      fakes,
		Routes:       nil,
		Views:        fakes,
		Notifier:     fakes,
	}
	if withRoutes {
		publisherDependencies.Routes = fakes
	}

	dependencies := newLifecycleTestBuilder().GetDependencies()
	dependencies.PathsConfig.BaseDir = "/proj"
	dependencies.InterpretedOrchestrator = orchestrator
	dependencies.FileSystem = NewMockFileSystem()
	dependencies.Publisher = NewGenerationPublisher(publisherDependencies)
	return mustBuildLifecycleService(t, dependencies), fakes
}

func TestFullBuildNotificationReloadsRoutes(t *testing.T) {
	t.Parallel()

	orchestrator := &mockTrackingInterpretedOrchestrator{initialised: true}
	service, fakes := newPublishingService(t, orchestrator, true)
	service.publisher.runner = &fakeRunner{name: "runner"}

	service.processBuildNotification(t.Context(), coordinator_domain.BuildNotification{Result: &annotator_dto.ProjectAnnotationResult{}})

	assert.True(t, orchestrator.markDirtyCalled)
	assert.Len(t, fakes.committed, 1)
}

func TestFullBuildNotificationSkipsReloadWithoutRouter(t *testing.T) {
	t.Parallel()

	orchestrator := &mockTrackingInterpretedOrchestrator{initialised: true}
	service, fakes := newPublishingService(t, orchestrator, false)
	service.publisher.runner = &fakeRunner{name: "runner"}

	service.processBuildNotification(t.Context(), coordinator_domain.BuildNotification{Result: &annotator_dto.ProjectAnnotationResult{}})

	assert.True(t, orchestrator.markDirtyCalled)
	assert.Empty(t, fakes.committed)
}

func TestFirstFullBuildNotificationInstallsTheRunner(t *testing.T) {
	t.Parallel()

	runner := &fakeRunner{name: "initial"}
	orchestrator := &mockTrackingInterpretedOrchestrator{runner: runner}
	service, fakes := newPublishingService(t, orchestrator, true)

	service.processBuildNotification(t.Context(), coordinator_domain.BuildNotification{Result: &annotator_dto.ProjectAnnotationResult{}})

	assert.Same(t, runner, service.publisher.Runner())
	assert.Equal(t, []templater_domain.ManifestRunnerPort{runner}, fakes.installed)
	assert.Len(t, fakes.committed, 1)
}

func TestHandlePageRemovalCleansDependenciesAndReloadsRoutes(t *testing.T) {
	t.Parallel()

	orchestrator := &mockTrackingInterpretedOrchestrator{initialised: true}
	service, fakes := newPublishingService(t, orchestrator, true)
	service.publisher.runner = &fakeRunner{name: "runner"}
	withStyleImports(service, "/proj/pages/old.pk", "/proj/lib/theme.css")

	service.handlePageRemoval(t.Context(), "pages/old.pk")

	assert.Nil(t, service.importersOfStyle("/proj/lib/theme.css"))
	assert.True(t, orchestrator.removeComponentCalled)
	assert.Equal(t, "pages/old.pk", orchestrator.removedComponentPath)
	assert.Len(t, fakes.committed, 1)
}

func TestHandlePageRemovalCleansDependenciesWithoutRouterReload(t *testing.T) {
	t.Parallel()

	dependencies := newLifecycleTestBuilder().GetDependencies()
	dependencies.PathsConfig.BaseDir = "/proj"
	dependencies.FileSystem = NewMockFileSystem()

	service := mustBuildLifecycleService(t, dependencies)
	withStyleImports(service, "/proj/pages/old.pk", "/proj/lib/theme.css")

	service.handlePageRemoval(t.Context(), "pages/old.pk")

	assert.Nil(t, service.importersOfStyle("/proj/lib/theme.css"))
}

func TestHandleAssetChangeReregistersUpdatedSvg(t *testing.T) {
	t.Parallel()

	mockFS := NewMockFileSystem()
	mockFS.AddFile("/test/assets/icon.svg", []byte("<svg>updated</svg>"))

	mockRegistry := &mockTrackingRegistryService{}
	mockRenderRegistry := &mockRenderRegistryPort{}

	dependencies := newLifecycleTestBuilder().GetDependencies()
	dependencies.FileSystem = mockFS
	dependencies.RegistryService = mockRegistry
	dependencies.RenderRegistryPort = mockRenderRegistry

	service := mustBuildLifecycleService(t, dependencies)

	change := fileEvent{
		relPath:    "assets/icon.svg",
		artefactID: "test-module/assets/icon.svg",
		event: lifecycle_dto.FileEvent{
			Path: "/test/assets/icon.svg",
			Type: lifecycle_dto.FileEventTypeWrite,
		},
	}

	service.handleAssetChange(t.Context(), change)

	assert.Contains(t, mockRenderRegistry.clearedSvgIDs, "test-module/assets/icon.svg")
	assert.Len(t, mockRegistry.upsertedArtefacts, 1)
	assert.Equal(t, "test-module/assets/icon.svg", mockRegistry.upsertedArtefacts[0])
}

func TestHandleAssetChangeRegistersNewSvg(t *testing.T) {
	t.Parallel()

	mockFS := NewMockFileSystem()
	mockFS.AddFile("/test/assets/new.svg", []byte("<svg>new</svg>"))

	mockRegistry := &mockTrackingRegistryService{}
	mockRenderRegistry := &mockRenderRegistryPort{}

	dependencies := newLifecycleTestBuilder().GetDependencies()
	dependencies.FileSystem = mockFS
	dependencies.RegistryService = mockRegistry
	dependencies.RenderRegistryPort = mockRenderRegistry

	service := mustBuildLifecycleService(t, dependencies)

	change := fileEvent{
		relPath:    "assets/new.svg",
		artefactID: "test-module/assets/new.svg",
		event: lifecycle_dto.FileEvent{
			Path: "/test/assets/new.svg",
			Type: lifecycle_dto.FileEventTypeCreate,
		},
	}

	service.handleAssetChange(t.Context(), change)

	assert.Len(t, mockRegistry.upsertedArtefacts, 1)
	assert.Equal(t, "test-module/assets/new.svg", mockRegistry.upsertedArtefacts[0])
}

type mockTrackingDevEventNotifier struct {
	notifiedPaths [][]string
	mu            sync.Mutex
}

func (m *mockTrackingDevEventNotifier) NotifyRebuildComplete(_ context.Context, affectedPaths []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notifiedPaths = append(m.notifiedPaths, affectedPaths)
}

func (m *mockTrackingDevEventNotifier) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.notifiedPaths)
}

func TestHandleAssetChangeNotifiesReload(t *testing.T) {
	t.Parallel()

	t.Run("write notifies browser reload exactly once", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddFile("/proj/lib/icon.svg", []byte("<svg>icon</svg>"))

		mockRegistry := &mockTrackingRegistryService{}
		mockNotifier := &mockTrackingDevEventNotifier{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.PathsConfig.BaseDir = "/proj"
		dependencies.PathsConfig.AssetsSourceDir = "lib"
		dependencies.FileSystem = mockFS
		dependencies.RegistryService = mockRegistry
		dependencies.DevEventNotifier = mockNotifier

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "lib/icon.svg",
			artefactID: "test-module/lib/icon.svg",
			event: lifecycle_dto.FileEvent{
				Path: "/proj/lib/icon.svg",
				Type: lifecycle_dto.FileEventTypeWrite,
			},
		}

		service.handleAssetChange(t.Context(), change)

		assert.Len(t, mockRegistry.upsertedArtefacts, 1)
		assert.Equal(t, 1, mockNotifier.calls())
		require.Len(t, mockNotifier.notifiedPaths, 1)
		assert.Equal(t, []string{"lib/icon.svg"}, mockNotifier.notifiedPaths[0])
	})

	t.Run("remove notifies browser reload exactly once", func(t *testing.T) {
		t.Parallel()

		mockRegistry := &mockTrackingRegistryService{}
		mockNotifier := &mockTrackingDevEventNotifier{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RegistryService = mockRegistry
		dependencies.DevEventNotifier = mockNotifier

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "lib/icon.svg",
			artefactID: "test-module/lib/icon.svg",
			event: lifecycle_dto.FileEvent{
				Path: "/proj/lib/icon.svg",
				Type: lifecycle_dto.FileEventTypeRemove,
			},
		}

		service.handleAssetChange(t.Context(), change)

		assert.Len(t, mockRegistry.deletedArtefacts, 1)
		assert.Equal(t, 1, mockNotifier.calls())
	})

	t.Run("unknown event type does not notify", func(t *testing.T) {
		t.Parallel()

		mockNotifier := &mockTrackingDevEventNotifier{}

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.RegistryService = &mockTrackingRegistryService{}
		dependencies.DevEventNotifier = mockNotifier

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "lib/icon.svg",
			artefactID: "test-module/lib/icon.svg",
			event: lifecycle_dto.FileEvent{
				Path: "/proj/lib/icon.svg",
				Type: lifecycle_dto.FileEventType(99),
			},
		}

		service.handleAssetChange(t.Context(), change)

		assert.Equal(t, 0, mockNotifier.calls())
	})

	t.Run("nil notifier does not panic", func(t *testing.T) {
		t.Parallel()

		mockFS := NewMockFileSystem()
		mockFS.AddFile("/proj/lib/icon.svg", []byte("<svg>icon</svg>"))

		dependencies := newLifecycleTestBuilder().GetDependencies()
		dependencies.PathsConfig.BaseDir = "/proj"
		dependencies.PathsConfig.AssetsSourceDir = "lib"
		dependencies.FileSystem = mockFS
		dependencies.RegistryService = &mockTrackingRegistryService{}
		dependencies.DevEventNotifier = nil

		service := mustBuildLifecycleService(t, dependencies)

		change := fileEvent{
			relPath:    "lib/icon.svg",
			artefactID: "test-module/lib/icon.svg",
			event: lifecycle_dto.FileEvent{
				Path: "/proj/lib/icon.svg",
				Type: lifecycle_dto.FileEventTypeWrite,
			},
		}

		assert.NotPanics(t, func() {
			service.handleAssetChange(t.Context(), change)
		})
	})
}

func TestHandleCoreSourceChangePageRemovalNonInterpretedRequestsRebuild(t *testing.T) {
	t.Parallel()

	mockCoordinator := &mockTrackingCoordinatorService{}

	dependencies := newLifecycleTestBuilder().GetDependencies()
	dependencies.PathsConfig.BaseDir = "/proj"
	dependencies.PathsConfig.PagesSourceDir = "pages"
	dependencies.CoordinatorService = mockCoordinator
	dependencies.Resolver = &resolver_domain.MockResolver{
		GetModuleNameFunc: func() string { return "test-module" },
		GetBaseDirFunc:    func() string { return "/proj" },
	}
	dependencies.FileSystem = NewMockFileSystem()

	service := mustBuildLifecycleService(t, dependencies)
	withStyleImports(service, "/proj/pages/old.pk", "/proj/lib/theme.css")

	change := fileEvent{
		relPath:    "pages/old.pk",
		artefactID: "test-module/pages/old.pk",
		event: lifecycle_dto.FileEvent{
			Path: "/proj/pages/old.pk",
			Type: lifecycle_dto.FileEventTypeRemove,
		},
	}

	service.handleCoreSourceChange(t.Context(), change, false)

	assert.True(t, mockCoordinator.rebuildCalled)
	assert.Nil(t, service.importersOfStyle("/proj/lib/theme.css"))
}

type mockRecompilingCoordinatorService struct {
	buildCalled bool
}

func (m *mockRecompilingCoordinatorService) GetOrBuildGeneration(_ context.Context, _ coordinator_dto.PreparedRequest) (coordinator_dto.BuildOutcome, error) {
	m.buildCalled = true
	return coordinator_dto.BuildOutcome{
		Result:     &annotator_dto.ProjectAnnotationResult{},
		Generation: coordinator_dto.BuildGeneration{Seq: 1, Kind: coordinator_dto.RequestTargeted},
	}, nil
}

func (m *mockRecompilingCoordinatorService) Subscribe(_ string) (<-chan coordinator_domain.BuildNotification, coordinator_domain.UnsubscribeFunc) {
	return make(chan coordinator_domain.BuildNotification), func() {}
}

func (m *mockRecompilingCoordinatorService) LastResultOrBuild(_ context.Context, _ coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
	return nil, nil
}

func (m *mockRecompilingCoordinatorService) RequestRebuild(_ context.Context, _ coordinator_dto.PreparedRequest) {
}

func newRouteCountingService(t *testing.T, coordinator CoordinatorPort, configure func(*LifecycleServiceDependencies)) (*lifecycleService, *publisherFakes) {
	t.Helper()
	fakes := &publisherFakes{initialised: true}
	publisher := newTestPublisher(fakes)
	publisher.runner = &fakeRunner{name: "runner"}

	dependencies := newLifecycleTestBuilder().GetDependencies()
	dependencies.PathsConfig.BaseDir = "/proj"
	dependencies.InterpretedOrchestrator = &mockTrackingInterpretedOrchestrator{initialised: true}
	dependencies.CoordinatorService = coordinator
	dependencies.Publisher = publisher
	dependencies.Resolver = &resolver_domain.MockResolver{
		GetModuleNameFunc: func() string { return "test-module" },
		GetBaseDirFunc:    func() string { return "/proj" },
	}
	dependencies.FileSystem = NewMockFileSystem()
	configure(dependencies)
	return mustBuildLifecycleService(t, dependencies), fakes
}

func TestHandleCoreSourceChangePageCreateReloadsRoutes(t *testing.T) {
	t.Parallel()

	t.Run("new page reloads routes exactly once", func(t *testing.T) {
		t.Parallel()

		mockCoordinator := &mockRecompilingCoordinatorService{}
		service, fakes := newRouteCountingService(t, mockCoordinator, func(dependencies *LifecycleServiceDependencies) {
			dependencies.PathsConfig.PagesSourceDir = "pages"
		})

		change := fileEvent{
			relPath:    "pages/new.pk",
			artefactID: "test-module/pages/new.pk",
			event: lifecycle_dto.FileEvent{
				Path: "/proj/pages/new.pk",
				Type: lifecycle_dto.FileEventTypeCreate,
			},
		}

		service.handleCoreSourceChange(t.Context(), change, false)
		service.rebuildWG.Wait()

		assert.True(t, mockCoordinator.buildCalled)
		assert.Len(t, fakes.committed, 1)
		assert.Equal(t, [][]string{{"pages/new.pk"}}, fakes.notified, "browsers hear about the page once it is routed")
	})

	t.Run("pkc change does not reload routes", func(t *testing.T) {
		t.Parallel()

		service, fakes := newRouteCountingService(t, &mockRecompilingCoordinatorService{}, func(dependencies *LifecycleServiceDependencies) {
			dependencies.PathsConfig.ComponentsSourceDir = "components"
		})
		service.addEntryPointIfNotExists(t.Context(), annotator_dto.EntryPoint{Path: "test-module/components/button.pkc"})

		change := fileEvent{
			relPath:    "components/button.pkc",
			artefactID: "test-module/components/button.pkc",
			event: lifecycle_dto.FileEvent{
				Path: "/proj/components/button.pkc",
				Type: lifecycle_dto.FileEventTypeWrite,
			},
		}

		service.handleCoreSourceChange(t.Context(), change, false)
		service.rebuildWG.Wait()

		assert.Empty(t, fakes.committed)
	})
}

func TestIsRemovalEvent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		eventType lifecycle_dto.FileEventType
		want      bool
	}{
		{name: "remove", eventType: lifecycle_dto.FileEventTypeRemove, want: true},
		{name: "rename", eventType: lifecycle_dto.FileEventTypeRename, want: true},
		{name: "create", eventType: lifecycle_dto.FileEventTypeCreate, want: false},
		{name: "write", eventType: lifecycle_dto.FileEventTypeWrite, want: false},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, isRemovalEvent(testCase.eventType))
		})
	}
}

func TestSourceClassifier_WatchesEveryDirectoryDiscoveryReads(t *testing.T) {
	paths := LifecyclePathsConfig{
		BaseDir:             "/project",
		PagesSourceDir:      "pages",
		PartialsSourceDir:   "partials",
		ComponentsSourceDir: "components",
		EmailsSourceDir:     "emails",
		PdfsSourceDir:       "pdfs",
		AssetsSourceDir:     "lib",
		I18nSourceDir:       "i18n",
		E2ESourceDir:        "e2e",
		E2EEnabled:          true,
	}
	service := &lifecycleService{
		pathsConfig: paths,
		fs:          newOSFileSystem(),
		resolver:    &resolver_domain.MockResolver{GetModuleNameFunc: func() string { return "example.org/site" }},
	}
	classifier := service.sourceClassifier()

	roots := classifier.WatchRoots()
	for _, directory := range []string{"pages", "partials", "components", "emails", "pdfs", "lib", "i18n", "e2e/pages", "e2e/partials"} {
		assert.Contains(t, roots, filepath.Join("/project", directory), "the watcher must watch %s", directory)
	}
	for _, relPath := range []string{"emails/welcome.pk", "pdfs/invoice.pk", "e2e/pages/test.pk"} {
		assert.True(t, classifier.IsRelevant(relPath), "%s must be relevant", relPath)
		assert.True(t, classifier.IsCoreSource(relPath), "an edit to %s must trigger a rebuild", relPath)
	}
}

type mockSubscribeCountingCoordinatorService struct {
	mockTrackingCoordinatorService
	subscribeCalls atomic.Int64
}

func (m *mockSubscribeCountingCoordinatorService) Subscribe(name string) (<-chan coordinator_domain.BuildNotification, coordinator_domain.UnsubscribeFunc) {
	m.subscribeCalls.Add(1)
	return m.mockTrackingCoordinatorService.Subscribe(name)
}

func TestLifecycleService_Start_SkipsBuildSubscriptionWithoutWatcher(t *testing.T) {
	t.Parallel()

	mockFS := NewMockFileSystem()
	mockFS.AddDir("/project/pages")
	mockFS.AddFile("/project/pages/home.pk", []byte("home page"))

	coordinator := &mockSubscribeCountingCoordinatorService{}
	dependencies := newLifecycleTestBuilder().GetDependencies()
	dependencies.FileSystem = mockFS
	dependencies.Resolver = &resolver_domain.MockResolver{
		GetModuleNameFunc: func() string { return "test-module" },
		GetBaseDirFunc:    func() string { return "/project" },
	}
	dependencies.PathsConfig.BaseDir = "/project"
	dependencies.PathsConfig.PagesSourceDir = "pages"
	dependencies.CoordinatorService = coordinator
	dependencies.WatcherAdapter = nil

	service := mustBuildLifecycleService(t, dependencies)

	require.NoError(t, service.Start(t.Context()))
	t.Cleanup(func() {
		assert.NoError(t, service.Stop(context.WithoutCancel(t.Context())))
	})

	assert.Zero(t, coordinator.subscribeCalls.Load())
	assert.Nil(t, service.unsubscribe)
}

func TestLifecycleService_Start_SubscribesForInterpretedRunnerWithoutWatcher(t *testing.T) {
	t.Parallel()

	mockFS := NewMockFileSystem()
	mockFS.AddDir("/project/pages")

	coordinator := &mockSubscribeCountingCoordinatorService{}
	dependencies := newLifecycleTestBuilder().GetDependencies()
	dependencies.FileSystem = mockFS
	dependencies.Resolver = &resolver_domain.MockResolver{
		GetModuleNameFunc: func() string { return "test-module" },
		GetBaseDirFunc:    func() string { return "/project" },
	}
	dependencies.PathsConfig.BaseDir = "/project"
	dependencies.PathsConfig.PagesSourceDir = "pages"
	dependencies.CoordinatorService = coordinator
	dependencies.WatcherAdapter = nil
	dependencies.InterpretedOrchestrator = &mockTrackingInterpretedOrchestrator{}

	service := mustBuildLifecycleService(t, dependencies)

	require.NoError(t, service.Start(t.Context()))
	t.Cleanup(func() {
		assert.NoError(t, service.Stop(context.WithoutCancel(t.Context())))
	})

	assert.Equal(t, int64(1), coordinator.subscribeCalls.Load())
	assert.NotNil(t, service.unsubscribe)
}

func TestLifecycleService_ConsumesBuildNotifications(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		configure func(dependencies *LifecycleServiceDependencies)
		name      string
		expected  bool
	}{
		{
			name:      "no consumers",
			configure: func(dependencies *LifecycleServiceDependencies) {},
			expected:  false,
		},
		{
			name: "file watcher",
			configure: func(dependencies *LifecycleServiceDependencies) {
				dependencies.WatcherAdapter = &MockFileSystemWatcher{}
			},
			expected: true,
		},
		{
			name: "interpreted orchestrator",
			configure: func(dependencies *LifecycleServiceDependencies) {
				dependencies.InterpretedOrchestrator = &mockTrackingInterpretedOrchestrator{}
			},
			expected: true,
		},
		{
			name: "dev-i publisher",
			configure: func(dependencies *LifecycleServiceDependencies) {
				dependencies.Publisher = newTestPublisher(&publisherFakes{})
			},
			expected: true,
		},
		{
			name: "asset pipeline",
			configure: func(dependencies *LifecycleServiceDependencies) {
				dependencies.AssetPipeline = &mockTrackingAssetPipeline{}
			},
			expected: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			dependencies := newLifecycleTestBuilder().GetDependencies()
			dependencies.WatcherAdapter = nil
			dependencies.InterpretedOrchestrator = nil
			dependencies.AssetPipeline = nil
			dependencies.Publisher = nil
			testCase.configure(dependencies)

			service := mustBuildLifecycleService(t, dependencies)

			assert.Equal(t, testCase.expected, service.consumesBuildNotifications())
		})
	}
}
