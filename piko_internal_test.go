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

package piko

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/bootstrap/embedregistry"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/pikotest/pikotest_dto"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/internal/templater/templater_dto"
)

type fakeLifecycleComponent struct {
	recorder *callRecorder
	startErr error
	name     string
}

func (f *fakeLifecycleComponent) OnStart(_ context.Context) error {
	return f.startErr
}

func (f *fakeLifecycleComponent) OnStop(_ context.Context) error {
	f.recorder.append(f.name)
	return nil
}

func (f *fakeLifecycleComponent) Name() string {
	return f.name
}

type callRecorder struct {
	mu    sync.Mutex
	calls []string
}

func (r *callRecorder) append(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, name)
}

func (r *callRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.calls))
	copy(out, r.calls)
	return out
}

func TestEnsurePikoInternalDir(t *testing.T) {
	t.Parallel()

	t.Run("creates internal directory", func(t *testing.T) {
		t.Parallel()
		baseDir := t.TempDir()

		err := ensurePikoInternalDir(baseDir, ".piko")

		require.NoError(t, err)
	})

	t.Run("returns error for invalid base directory", func(t *testing.T) {
		t.Parallel()

		err := ensurePikoInternalDir("/nonexistent/path/that/cannot/exist", ".piko")

		assert.Error(t, err)
	})
}

func TestRegisterLifecycleShutdownHooksOrder(t *testing.T) {
	shutdown.Reset()
	t.Cleanup(shutdown.Reset)

	recorder := &callRecorder{}

	server := &SSRServer{
		lifecycleComponents: []LifecycleComponent{
			&fakeLifecycleComponent{name: "A", recorder: recorder},
			&fakeLifecycleComponent{name: "B", recorder: recorder},
			&fakeLifecycleComponent{name: "C", recorder: recorder},
		},
	}

	ctx, cancel := context.WithCancelCause(t.Context())
	t.Cleanup(func() { cancel(nil) })

	server.registerLifecycleShutdownHooks(ctx)
	require.NoError(t, server.startLifecycleComponents(ctx))
	shutdown.Cleanup(ctx, 5*time.Second)

	assert.Equal(t, []string{"C", "B", "A"}, recorder.snapshot(),
		"components must be stopped in reverse-of-registration order (LIFO)")
}

func TestLifecycleOnStopSkipsComponentsThatDidNotStart(t *testing.T) {
	shutdown.Reset()
	t.Cleanup(shutdown.Reset)

	recorder := &callRecorder{}

	server := &SSRServer{
		lifecycleComponents: []LifecycleComponent{
			&fakeLifecycleComponent{name: "A", recorder: recorder},
			&fakeLifecycleComponent{name: "B", recorder: recorder, startErr: errors.New("boom")},
			&fakeLifecycleComponent{name: "C", recorder: recorder},
		},
	}

	server.registerLifecycleShutdownHooks(t.Context())
	require.Error(t, server.startLifecycleComponents(t.Context()))
	shutdown.Cleanup(t.Context(), 5*time.Second)

	assert.Equal(t, []string{"A"}, recorder.snapshot(),
		"only components whose OnStart succeeded must be stopped")
}

func TestRegisterLifecycleShutdownHooksEmptySliceNoop(t *testing.T) {
	shutdown.Reset()
	t.Cleanup(shutdown.Reset)

	server := &SSRServer{}
	recorder := &callRecorder{}

	server.registerLifecycleShutdownHooks(t.Context())

	shutdown.Register(t.Context(), "sentinel", func(_ context.Context) error {
		recorder.append("sentinel")
		return nil
	})

	shutdown.Cleanup(t.Context(), 5*time.Second)

	assert.Equal(t, []string{"sentinel"}, recorder.snapshot(),
		"only the sentinel hook should run; no lifecycle hooks were registered")
}

func TestRunRegistersLifecycleHooksBeforeSpawningSignalListener(t *testing.T) {
	shutdown.Reset()
	t.Cleanup(shutdown.Reset)

	recorder := &callRecorder{}

	server := &SSRServer{
		lifecycleComponents: []LifecycleComponent{
			&fakeLifecycleComponent{name: "DB", recorder: recorder},
			&fakeLifecycleComponent{name: "Cache", recorder: recorder},
		},
	}

	server.registerLifecycleShutdownHooks(t.Context())
	require.NoError(t, server.startLifecycleComponents(t.Context()))

	shutdown.Cleanup(t.Context(), 5*time.Second)

	got := recorder.snapshot()
	require.Len(t, got, 2, "both registered hooks must run during Cleanup")
	assert.Equal(t, []string{"Cache", "DB"}, got,
		"hooks registered before startup must stop every started component")
}

func TestLifecycleOnStopSkippedWhenNothingStarted(t *testing.T) {
	shutdown.Reset()
	t.Cleanup(shutdown.Reset)

	recorder := &callRecorder{}

	server := &SSRServer{
		lifecycleComponents: []LifecycleComponent{
			&fakeLifecycleComponent{name: "DB", recorder: recorder},
		},
	}

	server.registerLifecycleShutdownHooks(t.Context())
	shutdown.Cleanup(t.Context(), 5*time.Second)

	assert.Empty(t, recorder.snapshot(),
		"a shutdown before any OnStart must not call OnStop")
}

func TestPikotestWithRendererNilKeepsDefault(t *testing.T) {
	t.Parallel()

	option := WithRenderer(nil)
	require.NotNil(t, option, "WithRenderer must return a non-nil ComponentOption")

	cfg := pikotest_dto.DefaultComponentConfig()
	require.NotPanics(t, func() { option(&cfg) })
	assert.Nil(t, cfg.Renderer, "a nil renderer must leave the default in place")
}

func TestPikotestWithRendererAttachesRenderService(t *testing.T) {
	t.Parallel()

	renderer := render_domain.NewRenderOrchestrator(nil, nil, nil, nil)
	cfg := pikotest_dto.DefaultComponentConfig()
	WithRenderer(renderer)(&cfg)

	assert.Same(t, renderer, cfg.Renderer, "a render service must be attached to the config")
}

func TestGetErrorContext(t *testing.T) {
	t.Parallel()

	t.Run("returns nil for nil request", func(t *testing.T) {
		t.Parallel()

		result := GetErrorContext(nil)
		assert.Nil(t, result)
	})

	t.Run("returns nil when no error context in request", func(t *testing.T) {
		t.Parallel()

		rd := templater_dto.NewRequestDataBuilder().Build()
		defer rd.Release()

		result := GetErrorContext(rd)
		assert.Nil(t, result)
	})

	t.Run("returns error context when present", func(t *testing.T) {
		t.Parallel()

		epc := daemon_dto.ErrorPageContext{
			StatusCode:   404,
			Message:      "page not found",
			OriginalPath: "/missing",
		}
		ctx := daemon_dto.WithErrorPageContext(t.Context(), epc)
		rd := templater_dto.NewRequestDataBuilder().
			WithContext(ctx).
			Build()
		defer rd.Release()

		result := GetErrorContext(rd)
		require.NotNil(t, result)
		assert.Equal(t, 404, result.StatusCode)
		assert.Equal(t, "page not found", result.Message)
		assert.Equal(t, "/missing", result.OriginalPath)
	})
}

func TestWithEmbeddedDefaults(t *testing.T) {
	embedregistry.Reset()
	t.Cleanup(embedregistry.Reset)

	userOption := func(*bootstrap.Container) {}
	base := []bootstrap.Option{userOption}

	t.Run("prod without a registered payload leaves options untouched", func(t *testing.T) {
		result := withEmbeddedDefaults(RunModeProd, base)
		assert.Len(t, result, 1, "no defaults may be prepended when nothing registered")
	})

	embedregistry.Register(t.Context(), fstest.MapFS{}, []byte("manifest"))

	t.Run("prod with a registered payload prepends the embed options", func(t *testing.T) {
		result := withEmbeddedDefaults(RunModeProd, base)
		assert.Len(t, result, 4, "the embedded folder, manifest and module name options must be prepended together")
	})

	t.Run("dev modes never pick the payload up", func(t *testing.T) {
		assert.Len(t, withEmbeddedDefaults(RunModeDev, base), 1, "dev must keep serving from files")
		assert.Len(t, withEmbeddedDefaults(RunModeDevInterpreted, base), 1, "dev-i must keep serving from files")
	})

	t.Run("user options are applied after the prepended defaults", func(t *testing.T) {
		result := withEmbeddedDefaults(RunModeProd, []bootstrap.Option{bootstrap.WithoutEmbeddedRuntime()})
		container := bootstrap.NewContainer(result...)
		assert.False(t, container.IsEmbeddedMode(), "an explicit WithoutEmbeddedRuntime must override the prepended default")
	})
}

func TestIsRunMode(t *testing.T) {
	t.Parallel()

	t.Run("run modes are recognised", func(t *testing.T) {
		t.Parallel()
		assert.True(t, isRunMode(RunModeProd))
		assert.True(t, isRunMode(RunModeDev))
		assert.True(t, isRunMode(RunModeDevInterpreted))
	})

	t.Run("generate modes are not run modes", func(t *testing.T) {
		t.Parallel()
		assert.False(t, isRunMode(GenerateModeAll))
		assert.False(t, isRunMode(GenerateModeManifest))
		assert.False(t, isRunMode(GenerateModeAssets))
		assert.False(t, isRunMode(GenerateModeSQL))
	})

	t.Run("unknown values are not run modes", func(t *testing.T) {
		t.Parallel()
		assert.False(t, isRunMode(""))
		assert.False(t, isRunMode("production"))
	})
}

func TestIsGenerateMode(t *testing.T) {
	t.Parallel()

	t.Run("generate modes are recognised", func(t *testing.T) {
		t.Parallel()
		assert.True(t, isGenerateMode(GenerateModeAll))
		assert.True(t, isGenerateMode(GenerateModeManifest))
		assert.True(t, isGenerateMode(GenerateModeAssets))
		assert.True(t, isGenerateMode(GenerateModeSQL))
	})

	t.Run("run modes are not generate modes", func(t *testing.T) {
		t.Parallel()
		assert.False(t, isGenerateMode(RunModeProd))
		assert.False(t, isGenerateMode(RunModeDev))
		assert.False(t, isGenerateMode(RunModeDevInterpreted))
	})

	t.Run("unknown values are not generate modes", func(t *testing.T) {
		t.Parallel()
		assert.False(t, isGenerateMode(""))
		assert.False(t, isGenerateMode("build"))
	})
}

func TestSEOProductionSignal(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		want *bool
		name string
		mode string
	}{
		{name: "prod is production", mode: RunModeProd, want: new(true)},
		{name: "dev is not production", mode: RunModeDev, want: new(false)},
		{name: "dev-interpreted is not production", mode: RunModeDevInterpreted, want: new(false)},
		{name: "generate all carries no signal", mode: GenerateModeAll, want: nil},
		{name: "generate manifest carries no signal", mode: GenerateModeManifest, want: nil},
		{name: "generate assets carries no signal", mode: GenerateModeAssets, want: nil},
		{name: "generate sql carries no signal", mode: GenerateModeSQL, want: nil},
		{name: "an unknown mode carries no signal", mode: "build", want: nil},
		{name: "an empty mode carries no signal", mode: "", want: nil},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			got := seoProductionSignal(testCase.mode)

			if testCase.want == nil {
				assert.Nil(t, got, "a mode that says nothing about deployment must leave the signal unset")
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, *testCase.want, *got)
		})
	}
}

func TestGenerate_RejectsNonGenerateModes(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{RunModeProd, RunModeDev, "", "build"} {
		server := &SSRServer{}
		err := server.Generate(context.Background(), mode)

		require.Error(t, err, "mode %q must be rejected", mode)
		assert.ErrorContains(t, err, "is not one of")
	}
}

func TestEnvironmentDefaultOptions(t *testing.T) {
	t.Parallel()

	environment := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}

	t.Run("nothing set seeds nothing", func(t *testing.T) {
		t.Parallel()

		options, err := environmentDefaultOptions(environment(nil))
		require.NoError(t, err)
		assert.Empty(t, options)
	})

	t.Run("a true value turns line directives on", func(t *testing.T) {
		t.Parallel()

		options, err := environmentDefaultOptions(environment(map[string]string{envDwarfLineDirectives: " true "}))
		require.NoError(t, err)
		assert.True(t, bootstrap.NewContainer(options...).IsExperimentalDwarfLineDirectivesEnabled())
	})

	t.Run("a false value keeps line directives off", func(t *testing.T) {
		t.Parallel()

		options, err := environmentDefaultOptions(environment(map[string]string{envDwarfLineDirectives: "0"}))
		require.NoError(t, err)
		require.Len(t, options, 1)
		assert.False(t, bootstrap.NewContainer(options...).IsExperimentalDwarfLineDirectivesEnabled())
	})

	t.Run("an unparsable value is reported and ignored", func(t *testing.T) {
		t.Parallel()

		options, err := environmentDefaultOptions(environment(map[string]string{
			envDwarfLineDirectives: "sometimes",
			"PIKO_LOG_LEVEL":       "debug",
		}))
		require.ErrorIs(t, err, errInvalidEnvironmentValue)
		assert.ErrorContains(t, err, envDwarfLineDirectives)
		assert.Len(t, options, 1, "the valid log level is still seeded")
	})

	t.Run("a port seeds the port option", func(t *testing.T) {
		t.Parallel()

		options, err := environmentDefaultOptions(environment(map[string]string{envPort: " 8181 "}))
		require.NoError(t, err)
		assert.Len(t, options, 1)
	})

	t.Run("a port that is not a number or out of range is reported and ignored", func(t *testing.T) {
		t.Parallel()

		for _, port := range []string{"http", "-1", "65536"} {
			options, err := environmentDefaultOptions(environment(map[string]string{envPort: port, "PIKO_LOG_LEVEL": "debug"}))
			require.ErrorIs(t, err, errInvalidEnvironmentValue, port)
			assert.ErrorContains(t, err, envPort)
			assert.Len(t, options, 1, "the valid log level is still seeded for %q", port)
		}
	})

	t.Run("every invalid variable is reported", func(t *testing.T) {
		t.Parallel()

		_, err := environmentDefaultOptions(environment(map[string]string{envPort: "http", envDwarfLineDirectives: "sometimes"}))
		assert.ErrorContains(t, err, envPort)
		assert.ErrorContains(t, err, envDwarfLineDirectives)
	})

	t.Run("an explicit option overrides the environment", func(t *testing.T) {
		t.Parallel()

		seeded, err := environmentDefaultOptions(environment(map[string]string{envDwarfLineDirectives: "1"}))
		require.NoError(t, err)
		options := append(seeded, bootstrap.WithExperimentalDwarfLineDirectives(false))
		assert.False(t, bootstrap.NewContainer(options...).IsExperimentalDwarfLineDirectivesEnabled())
	})

	t.Run("the log level is still seeded", func(t *testing.T) {
		t.Parallel()

		options, err := environmentDefaultOptions(environment(map[string]string{"PIKO_LOG_LEVEL": "debug"}))
		require.NoError(t, err)
		assert.Len(t, options, 1)
	})
}

func TestBannerURL(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		address    string
		expected   string
		tlsEnabled bool
	}{
		{name: "IPv6 wildcard health listener", address: "[::]:9090", expected: "http://localhost:9090"},
		{name: "IPv4 wildcard listener", address: "0.0.0.0:8080", expected: "http://localhost:8080"},
		{name: "loopback listener is kept", address: "127.0.0.1:9090", expected: "http://127.0.0.1:9090"},
		{name: "TLS listener", address: "[::]:8443", tlsEnabled: true, expected: "https://localhost:8443"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.expected, bannerURL(testCase.tlsEnabled, testCase.address))
		})
	}
}

func TestCoreRuntimeBuildFor(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		runMode string
		want    daemon_frontend.CoreRuntimeBuild
	}{
		{runMode: RunModeProd, want: daemon_frontend.CoreRuntimeBuildProduction},
		{runMode: RunModeDev, want: daemon_frontend.CoreRuntimeBuildDevelopment},
		{runMode: RunModeDevInterpreted, want: daemon_frontend.CoreRuntimeBuildDevelopment},
		{runMode: GenerateModeAll, want: daemon_frontend.CoreRuntimeBuildDevelopment},
	}

	for _, testCase := range testCases {
		t.Run(testCase.runMode, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, coreRuntimeBuildFor(testCase.runMode))
		})
	}
}
