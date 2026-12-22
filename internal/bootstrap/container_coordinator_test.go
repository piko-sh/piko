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

package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/bootstrap/runtimeservices"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/coordinator/coordinator_adapters"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/safedisk"
)

type closeCountingSandbox struct {
	safedisk.Sandbox
	closes int
}

func (s *closeCountingSandbox) Close() error {
	s.closes++
	return s.Sandbox.Close()
}

func TestResolveTypeInspectorCacheDir_ProjectBase(t *testing.T) {
	t.Parallel()

	base := t.TempDir()

	got, err := resolveTypeInspectorCacheDir(base)
	require.NoError(t, err)

	assert.Equal(t, filepath.Join(base, ".piko", "cache", "types"), got)
}

func TestResolveTypeInspectorCacheDir_FilesystemRootFallsBackToUserCache(t *testing.T) {
	t.Parallel()

	userCacheDir, err := os.UserCacheDir()
	if err != nil {
		t.Skipf("no user cache directory available: %v", err)
	}

	got, err := resolveTypeInspectorCacheDir(string(filepath.Separator))
	require.NoError(t, err)

	assert.Equal(t, filepath.Join(userCacheDir, "piko", "cache", "types"), got)
	assert.False(t, isFilesystemRoot(filepath.Dir(got)),
		"the cache directory must not be anchored at a filesystem root")
}

func TestIsFilesystemRoot(t *testing.T) {
	t.Parallel()

	assert.True(t, isFilesystemRoot(string(filepath.Separator)))
	assert.False(t, isFilesystemRoot(t.TempDir()))
}

func TestContainerGetResolverDetectsModule(t *testing.T) {
	testCases := []struct {
		name            string
		baseDirSuffix   string
		allowModuleRoot bool
	}{
		{
			name:          "go.mod in the base directory",
			baseDirSuffix: "",
		},
		{
			name:          "go.mod above the base directory and outside the allowed paths",
			baseDirSuffix: "app",
		},
		{
			name:            "go.mod above the base directory with its directory allowed",
			baseDirSuffix:   "app",
			allowModuleRoot: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			moduleRoot := t.TempDir()
			baseDir := filepath.Join(moduleRoot, tc.baseDirSuffix)
			require.NoError(t, os.MkdirAll(baseDir, 0o750))
			require.NoError(t, os.WriteFile(filepath.Join(moduleRoot, "go.mod"), []byte("module example.com/app\n"), 0o600))

			c := NewContainer()
			c.serverConfig.Paths.BaseDir = new(baseDir)
			c.serverConfig.Security.Sandbox.Enabled = new(true)
			if tc.allowModuleRoot {
				c.serverConfig.Security.Sandbox.AllowedPaths = []string{moduleRoot}
			}

			resolver, err := c.GetResolver()

			require.NoError(t, err)
			assert.Equal(t, "example.com/app", resolver.GetModuleName())
		})
	}
}

func TestBuildModeConfig_LimitDefaultsMatchTheCode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		field string
		want  int
	}{
		{field: "PageOutputMaxRecords", want: generator_domain.DefaultMaxPageOutputRecords},
		{field: "GenerationCommitMaxFiles", want: generator_domain.DefaultMaxJournalEntries},
		{field: "ClientScriptCompileMemoBytes", want: generator_domain.DefaultCompileMemoBytes},
		{field: "CoordinatorShutdownTimeout", want: int(coordinator_domain.DefaultShutdownTimeout / time.Second)},
		{field: "CollectionContentMaxFileBytes", want: coordinator_adapters.DefaultContentVersionFileLimit},
		{field: "GenerationCommitMaxJournalBytes", want: int(generator_domain.DefaultMaxJournalBytes)},
		{field: "GenerationMaxStagedBytes", want: int(generator_domain.DefaultMaxStagedBytes)},
		{field: "TypeCacheMaxFileBytes", want: int(safedisk.DefaultReadFileMaxBytes)},
	}
	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			t.Parallel()
			field, found := reflect.TypeFor[config.BuildModeConfig]().FieldByName(tt.field)
			require.True(t, found)
			tagged, err := strconv.Atoi(field.Tag.Get("default"))
			require.NoError(t, err)
			assert.Equal(t, tt.want, tagged, "the default tag on %s matches the generator's own default", tt.field)
		})
	}
}

func TestRecentContentsBytes_TheEditorRemembersLess(t *testing.T) {
	t.Parallel()

	assert.Equal(t, int64(coordinator_domain.EditorRecentContentsBytes), (&Container{typeOrigin: typeOriginEditor}).recentContentsBytes())
	assert.Equal(t, int64(coordinator_domain.DefaultRecentContentsBytes), (&Container{typeOrigin: typeOriginBuild}).recentContentsBytes())
}

func TestEntryResultCacheBytes_TheEditorRemembersLess(t *testing.T) {
	t.Parallel()

	assert.Equal(t, int64(coordinator_domain.EditorEntryResultCacheBytes), (&Container{typeOrigin: typeOriginEditor}).entryResultCacheBytes())
	assert.Equal(t, int64(coordinator_domain.DefaultEntryResultCacheBytes), (&Container{typeOrigin: typeOriginBuild}).entryResultCacheBytes())
	assert.Equal(t, int64(4096), NewContainer(WithEntryResultCacheBytes(4096)).entryResultCacheBytes(), "a configured bound overrides the origin's default")
}

func TestTypeInspectorConfig_CarriesTheLoadLimits(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.serverConfig.Build.TypeExportCacheDirectory = new("/configured/exportdata")
	c.serverConfig.Build.TypeExportCacheMaxBytes = new(int64(1 << 20))
	c.serverConfig.Build.TypeLoadGoListTimeout = new(90)
	c.serverConfig.Build.TypeLoadMaxGoListOutputBytes = new(4096)
	c.serverConfig.Build.TypeLoadWorkers = new(3)
	c.serverConfig.Build.TypeLoadDisableListingCache = new(true)

	inspectorConfig := c.typeInspectorConfig(".", "example.com/site")

	assert.Equal(t, "/configured/exportdata", inspectorConfig.ExportCacheDirectory)
	assert.Equal(t, int64(1<<20), inspectorConfig.MaxExportCacheBytes)
	assert.Equal(t, 90*time.Second, inspectorConfig.GoListTimeout)
	assert.Equal(t, 4096, inspectorConfig.MaxGoListOutputBytes)
	assert.Equal(t, 3, inspectorConfig.LoadWorkers)
	assert.True(t, inspectorConfig.DisableListingCache)

	optionDirectory := t.TempDir()
	withOption := NewContainer(WithTypeExportCacheDirectory(optionDirectory))
	withOption.serverConfig.Build.TypeExportCacheDirectory = new("/configured/exportdata")
	assert.Equal(t, optionDirectory, withOption.typeInspectorConfig(".", "example.com/site").ExportCacheDirectory,
		"the option takes precedence over the configured directory")
}

func TestTypeCacheMaxFileBytes_ReadsTheConfiguredBound(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	assert.Zero(t, c.typeCacheMaxFileBytes(), "an unset bound keeps the cache's default")
	c.serverConfig.Build.TypeCacheMaxFileBytes = new(int64(2048))
	assert.Equal(t, int64(2048), c.typeCacheMaxFileBytes())
}

func TestCreateGeneratorSandboxesClosesSourceWhenBaseFails(t *testing.T) {
	t.Parallel()

	baseErr := errors.New("base sandbox refused")
	var source *closeCountingSandbox
	c := NewContainer(WithSandboxFactory(func(name, baseDir string, mode safedisk.Mode) (safedisk.Sandbox, error) {
		if name == "generator-base" {
			return nil, baseErr
		}
		inner, err := safedisk.NewNoOpSandbox(baseDir, mode)
		if err != nil {
			return nil, err
		}
		source = &closeCountingSandbox{Sandbox: inner}
		return source, nil
	}))
	c.serverConfig.Paths.BaseDir = new(t.TempDir())

	sandboxes, err := c.createGeneratorSandboxes(&c.serverConfig)

	require.ErrorIs(t, err, baseErr)
	assert.Nil(t, sandboxes)
	require.NotNil(t, source)
	assert.Equal(t, 1, source.closes)
}

func TestCreateDefaultGeneratorServiceClosesSandboxesOnFailure(t *testing.T) {
	t.Parallel()

	coordinatorErr := errors.New("coordinator unavailable")
	var opened []*closeCountingSandbox
	c := NewContainer(WithSandboxFactory(func(_, baseDir string, mode safedisk.Mode) (safedisk.Sandbox, error) {
		inner, err := safedisk.NewNoOpSandbox(baseDir, mode)
		if err != nil {
			return nil, err
		}
		sandbox := &closeCountingSandbox{Sandbox: inner}
		opened = append(opened, sandbox)
		return sandbox, nil
	}))
	c.serverConfig.Paths.BaseDir = new(t.TempDir())
	c.coordinatorOnce.Do(func() { c.coordinatorErr = coordinatorErr })

	c.createDefaultGeneratorService()

	require.ErrorIs(t, c.generatorErr, coordinatorErr)
	assert.Nil(t, c.generatorService)
	require.Len(t, opened, 2)
	for _, sandbox := range opened {
		assert.Equal(t, 1, sandbox.closes)
	}
	assert.Empty(t, c.resettableClosers)
}

func TestGeneratorSandboxesCloseReleasesPageOutputs(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	open := func(mode safedisk.Mode) *closeCountingSandbox {
		inner, err := safedisk.NewNoOpSandbox(baseDir, mode)
		require.NoError(t, err)
		return &closeCountingSandbox{Sandbox: inner}
	}
	source, base, pageOutputs := open(safedisk.ModeReadOnly), open(safedisk.ModeReadWrite), open(safedisk.ModeReadWrite)
	sandboxes := &generatorSandboxes{source: source, base: base, pageOutputs: pageOutputs}

	require.NoError(t, sandboxes.close())

	assert.Equal(t, 1, source.closes)
	assert.Equal(t, 1, base.closes)
	assert.Equal(t, 1, pageOutputs.closes)
}

func TestBuildResultCacheOptions_OnlyTheEditorKeepsAHistory(t *testing.T) {
	t.Parallel()

	assert.Len(t, (&Container{typeOrigin: typeOriginEditor}).buildResultCacheOptions(), 1)
	assert.Empty(t, (&Container{typeOrigin: typeOriginBuild}).buildResultCacheOptions())
	assert.Empty(t, (&Container{}).buildResultCacheOptions())
}

type stubBodyRenderer struct{}

func (stubBodyRenderer) RenderDirectBodyToString(context.Context, *ast_domain.TemplateAST, string) (string, error) {
	return "", nil
}

func TestWithdrawRuntimeBodyRenderer(t *testing.T) {
	testCases := []struct {
		name         string
		global       bool
		wantRenderer bool
	}{
		{name: "the global container withdraws its renderer on shutdown", global: true, wantRenderer: false},
		{name: "a container that is not the global one leaves the renderer alone", global: false, wantRenderer: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			c := NewContainer()
			installGlobalContainer(t, nil)
			if testCase.global {
				installGlobalContainer(t, c)
			}
			runtimeservices.SetBodyRendererSource(func() runtimeservices.BodyRenderer { return stubBodyRenderer{} })
			t.Cleanup(func() { runtimeservices.SetBodyRendererSource(nil) })

			require.NoError(t, c.withdrawRuntimeBodyRenderer(t.Context()))

			_, published := runtimeservices.AppBodyRenderer()
			assert.Equal(t, testCase.wantRenderer, published)
		})
	}
}

func TestContainer_ConfigureFrameLimitsAcceptsConfiguredAndDefaultCollectionLimits(t *testing.T) {
	c := NewContainer()
	c.serverConfig.Build.CollectionMaxBytes = new(int64(-1))
	c.serverConfig.Build.SearchIndexMaxBytes = new(int64(1 << 30))
	c.serverConfig.Build.SearchMaxPrefixTerms = new(50)
	t.Cleanup(NewContainer().configureFrameLimits)

	assert.NotPanics(t, c.configureFrameLimits)

	service, err := c.GetSearchService()
	require.NoError(t, err)
	assert.NotNil(t, service)
}

type stubBuildResultCache struct {
	coordinator_domain.BuildResultCachePort
}

func TestLoadGlobalTranslationKeys(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		files    map[string]string
		wantKeys map[string]struct{}
		name     string
	}{
		{
			name: "union of keys across locales",
			files: map[string]string{
				"locales/en.json":       `{"greeting": {"hello": "Hello"}, "farewell": "Bye"}`,
				"locales/fr.json":       `{"greeting": {"hello": "Bonjour", "night": "Bonne nuit"}}`,
				"locales/broken.json":   `{not json`,
				"locales/notes.txt":     "ignored",
				"locales/nested/x.json": `{"ignored": "yes"}`,
			},
			wantKeys: map[string]struct{}{"greeting.hello": {}, "greeting.night": {}, "farewell": {}},
		},
		{
			name:  "no locales directory",
			files: map[string]string{"pages/index.pk": "x"},
		},
		{
			name:  "only unreadable translation files",
			files: map[string]string{"locales/broken.json": `[`},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			directory := t.TempDir()
			for name, content := range testCase.files {
				path := filepath.Join(directory, filepath.FromSlash(name))
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
				require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
			}
			c := NewContainer()
			c.serverConfig.Paths.BaseDir = new(directory)

			keys := c.loadGlobalTranslationKeys(t.Context())

			assert.Equal(t, testCase.wantKeys, keys)
		})
	}
}

func TestLoadGlobalTranslationKeys_SandboxFailure(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.sandboxFactory = func(string, string, safedisk.Mode) (safedisk.Sandbox, error) {
		return nil, errors.New("sandbox refused")
	}

	assert.Nil(t, c.loadGlobalTranslationKeys(t.Context()))
}

func TestSetIntrospectionCacheOverride(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	override := &stubIntrospectionCache{}

	c.SetIntrospectionCacheOverride(override)

	assert.Same(t, override, c.introspectionCacheOverride)
}

func TestGetTypeInspectorManager(t *testing.T) {
	directory := writeBuildTestProject(t, nil)
	c := NewContainer()
	c.serverConfig.Paths.BaseDir = new(directory)
	c.SetTypeInspectorMaxCachedBuilds(3)

	builder, err := c.GetTypeInspectorManager()

	require.NoError(t, err)
	require.NotNil(t, builder)
	assert.Equal(t, 3, c.typeInspectorMaxCachedBuilds)
	assert.DirExists(t, filepath.Join(directory, ".piko", "cache", "types"))
}

func TestGetTypeInspectorManager_WithoutADiskCache(t *testing.T) {
	directory := writeBuildTestProject(t, nil)
	c := NewContainer()
	c.serverConfig.Paths.BaseDir = new(directory)
	c.sandboxFactory = func(name, baseDir string, mode safedisk.Mode) (safedisk.Sandbox, error) {
		if name == "type-inspector-cache" {
			return nil, errors.New("read-only filesystem")
		}
		return safedisk.NewSandbox(baseDir, mode)
	}

	builder, err := c.GetTypeInspectorManager()

	require.NoError(t, err)
	assert.NotNil(t, builder)
}
