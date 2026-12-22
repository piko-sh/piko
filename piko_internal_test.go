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
	"maps"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/bootstrap/embedregistry"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/pikotest/pikotest_dto"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/internal/templater/templater_domain"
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
		assert.True(t, isGenerateMode(GenerateModeSchemas))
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

	t.Run("a health probe port reaches the resolved health probe config", func(t *testing.T) {
		t.Parallel()

		options, err := environmentDefaultOptions(environment(map[string]string{envHealthProbePort: " 9555 "}))
		require.NoError(t, err)
		container, err := bootstrap.ConfigAndContainer(t.Context(), &bootstrap.Dependencies{AppRouter: chi.NewRouter()}, options...)
		require.NoError(t, err)
		assert.Equal(t, "9555", *container.GetServerConfig().HealthProbe.Port)
		assert.Equal(t, "9555", bootstrap.NewDaemonConfig(container.GetServerConfig()).HealthPort)
	})

	t.Run("an invalid health probe port is reported and ignored", func(t *testing.T) {
		t.Parallel()

		options, err := environmentDefaultOptions(environment(map[string]string{envHealthProbePort: "70000"}))
		require.ErrorIs(t, err, errInvalidEnvironmentValue)
		assert.ErrorContains(t, err, envHealthProbePort)
		assert.Empty(t, options)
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

	t.Run("a schema compatibility mode reaches the container", func(t *testing.T) {
		t.Parallel()

		options, err := environmentDefaultOptions(environment(map[string]string{envSchemasCompatibility: " accept-breaking "}))
		require.NoError(t, err)
		assert.Equal(t, schemagen_dto.CompatibilityAcceptBreaking, bootstrap.NewContainer(options...).GetSchemaCompatibilityMode())
	})

	t.Run("an unknown schema compatibility mode is reported and ignored", func(t *testing.T) {
		t.Parallel()

		options, err := environmentDefaultOptions(environment(map[string]string{envSchemasCompatibility: "loose"}))
		require.ErrorIs(t, err, errInvalidEnvironmentValue)
		require.ErrorIs(t, err, schemagen_dto.ErrUnknownCompatibilityMode)
		assert.ErrorContains(t, err, envSchemasCompatibility)
		assert.Empty(t, options)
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

type recordingInterpreterPool struct {
	loadErr error
	loads   int
}

func (p *recordingInterpreterPool) LoadModules(context.Context) error {
	p.loads++
	return p.loadErr
}

func (*recordingInterpreterPool) Get() (templater_domain.InterpreterPort, error) {
	return nil, errors.New("no interpreter in tests")
}

type recordingInterpreterProvider struct {
	pool    *recordingInterpreterPool
	symbols []templater_domain.SymbolExports
}

func (p *recordingInterpreterProvider) RegisterSymbols(exports templater_domain.SymbolExports) {
	p.symbols = append(p.symbols, exports)
}

func (p *recordingInterpreterProvider) NewInterpreterPool() templater_domain.InterpreterPoolPort {
	return p.pool
}

type runnableDaemon struct {
	runProdErr error
	runDevErr  error
	calls      []string
}

func (d *runnableDaemon) RunDev(context.Context) error {
	d.calls = append(d.calls, "dev")
	return d.runDevErr
}

func (d *runnableDaemon) RunProd(context.Context) error {
	d.calls = append(d.calls, "prod")
	return d.runProdErr
}

func (*runnableDaemon) Stop(context.Context) error { return nil }

func (*runnableDaemon) GetHandler() http.Handler { return http.NotFoundHandler() }

func (*runnableDaemon) InProcessHandler(context.Context) http.Handler { return http.NotFoundHandler() }

func TestConfigure_AppliesThePublicConfigToTheServerConfig(t *testing.T) {
	baseDirectory := t.TempDir()
	server := New()
	server.Configure(PublicConfig{
		Port:            5151,
		BaseDir:         baseDirectory,
		PagesSourceDir:  "views",
		AssetsSourceDir: "static",
		WatchMode:       true,
	})
	t.Cleanup(server.Close)

	require.NoError(t, server.Setup())

	serverConfig := server.container.Load().GetServerConfig()
	assert.Equal(t, "5151", *serverConfig.Network.Port)
	assert.Equal(t, baseDirectory, *serverConfig.Paths.BaseDir)
	assert.Equal(t, "views", *serverConfig.Paths.PagesSourceDir)
	assert.Equal(t, "static", *serverConfig.Paths.AssetsSourceDir)
	assert.True(t, *serverConfig.Build.WatchMode)
}

func TestSetup_ReportsInvalidProviderConfiguration(t *testing.T) {
	server := New(WithBaseDir(t.TempDir()), WithDefaultCacheProvider("missing"))
	t.Cleanup(server.Close)

	err := server.Setup()

	require.Error(t, err)
	assert.ErrorContains(t, err, "failed to initialise container")
	assert.Nil(t, server.container.Load())
}

func TestRegisterLifecycle_IgnoresNilAndStartsComponentsInOrder(t *testing.T) {
	t.Parallel()

	recorder := &callRecorder{}
	server := New()
	server.RegisterLifecycle(nil)
	server.RegisterLifecycle(&fakeLifecycleComponent{name: "first", recorder: recorder})
	server.RegisterLifecycle(&fakeLifecycleComponent{name: "second", recorder: recorder})

	require.NoError(t, server.startLifecycleComponents(t.Context()))

	require.Len(t, server.lifecycleComponents, 2)
	assert.Equal(t, "first", server.lifecycleComponents[0].Name())
	assert.Equal(t, int64(2), server.lifecycleStartedCount.Load())
}

func TestWithSymbols_MergesExportsBeforeTheyReachTheInterpreter(t *testing.T) {
	t.Parallel()

	provider := &recordingInterpreterProvider{pool: &recordingInterpreterPool{}}
	server := New()
	server.WithInterpreterProvider(provider)
	server.WithSymbols(
		templater_domain.SymbolExports{"example/a": {"One": reflect.ValueOf(1)}},
		templater_domain.SymbolExports{"example/a": {"Two": reflect.ValueOf(2)}, "example/empty": {}},
	)

	dependencies, err := server.buildDependencies(t.Context(), RunModeDevInterpreted)

	require.NoError(t, err)
	assert.Same(t, provider.pool, dependencies.InterpreterPool)
	assert.Same(t, provider, dependencies.InterpreterProvider)
	assert.Equal(t, 1, provider.pool.loads)
	require.Len(t, provider.symbols, 1)
	assert.ElementsMatch(t, []string{"example/a"}, slices.Collect(maps.Keys(provider.symbols[0])))
	assert.ElementsMatch(t, []string{"One", "Two"}, slices.Collect(maps.Keys(provider.symbols[0]["example/a"])))
}

func TestBuildDependencies_LeavesTheInterpreterOutsideDevInterpretedMode(t *testing.T) {
	t.Parallel()

	server := New()

	dependencies, err := server.buildDependencies(t.Context(), RunModeProd)

	require.NoError(t, err)
	assert.Same(t, server.AppRouter, dependencies.AppRouter)
	assert.Nil(t, dependencies.InterpreterPool)
	assert.Nil(t, dependencies.InterpreterProvider)
}

func TestDevInterpretedMode_ReportsInterpreterProblems(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		provider *recordingInterpreterProvider
		wantErr  string
	}{
		{name: "no interpreter provider", provider: nil, wantErr: "requires an interpreter provider"},
		{name: "modules that fail to load", provider: &recordingInterpreterProvider{pool: &recordingInterpreterPool{loadErr: errors.New("bad module")}}, wantErr: "bad module"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			server := New()
			if testCase.provider != nil {
				server.WithInterpreterProvider(testCase.provider)
			}

			generateErr := server.Generate(t.Context(), RunModeDevInterpreted)
			runErr := server.Run(RunModeDevInterpreted)

			require.Error(t, generateErr)
			assert.ErrorContains(t, generateErr, testCase.wantErr)
			require.Error(t, runErr)
			assert.ErrorContains(t, runErr, testCase.wantErr)
		})
	}
}

func TestStopAndGetHandler_DependOnTheDaemon(t *testing.T) {
	t.Parallel()

	t.Run("before the daemon is built", func(t *testing.T) {
		t.Parallel()

		server := New()

		assert.NoError(t, server.Stop())
		assert.Nil(t, server.GetHandler())
	})

	t.Run("after the daemon is built", func(t *testing.T) {
		t.Parallel()

		daemon := &stoppableDaemon{}
		server := &SSRServer{}
		server.daemon.Store(newDaemonHandle(daemon))

		require.NoError(t, server.Stop())
		assert.Equal(t, 1, daemon.stops)
		assert.NotNil(t, server.GetHandler())
	})
}

func TestRunDaemonForMode_SelectsTheRunMethodForTheMode(t *testing.T) {
	t.Parallel()

	failure := errors.New("listener failed")

	testCases := []struct {
		name      string
		runMode   string
		daemon    *runnableDaemon
		wantCalls []string
		wantErr   error
		wantText  string
	}{
		{name: "prod runs the production server", runMode: RunModeProd, daemon: &runnableDaemon{}, wantCalls: []string{"prod"}},
		{name: "dev runs the development server", runMode: RunModeDev, daemon: &runnableDaemon{}, wantCalls: []string{"dev"}},
		{name: "dev-i runs the development server", runMode: RunModeDevInterpreted, daemon: &runnableDaemon{}, wantCalls: []string{"dev"}},
		{name: "a closed server is a graceful stop", runMode: RunModeProd, daemon: &runnableDaemon{runProdErr: http.ErrServerClosed}, wantCalls: []string{"prod"}},
		{name: "an unexpected error is returned", runMode: RunModeDev, daemon: &runnableDaemon{runDevErr: failure}, wantCalls: []string{"dev"}, wantErr: failure},
		{name: "an unknown mode is rejected", runMode: "staging", daemon: &runnableDaemon{}, wantCalls: nil, wantText: "invalid run mode"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			server := &SSRServer{}
			server.daemon.Store(newDaemonHandle(testCase.daemon))

			err := server.runDaemonForMode(t.Context(), testCase.runMode)

			assert.Equal(t, testCase.wantCalls, testCase.daemon.calls)
			switch {
			case testCase.wantErr != nil:
				assert.ErrorIs(t, err, testCase.wantErr)
			case testCase.wantText != "":
				assert.ErrorContains(t, err, testCase.wantText)
			default:
				assert.NoError(t, err)
			}
		})
	}
}

func TestInstallCrashOutput_MirrorsCrashesToTheConfiguredFile(t *testing.T) {
	shutdown.Reset()
	t.Cleanup(shutdown.Reset)

	testCases := []struct {
		name     string
		option   func(directory string) Option
		wantFile func(directory string) string
	}{
		{
			name:     "an explicit crash output path",
			option:   func(directory string) Option { return WithCrashOutput(filepath.Join(directory, "explicit.log")) },
			wantFile: func(directory string) string { return filepath.Join(directory, "explicit.log") },
		},
		{
			name:     "a diagnostic directory",
			option:   WithDiagnosticDirectory,
			wantFile: func(directory string) string { return filepath.Join(directory, "crash.log") },
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			directory := t.TempDir()
			container := bootstrap.NewContainer(testCase.option(directory))

			require.NoError(t, (&SSRServer{}).installCrashOutput(t.Context(), container))
			shutdown.Cleanup(t.Context(), 5*time.Second)

			assert.FileExists(t, testCase.wantFile(directory))
		})
	}
}

func TestInstallCrashOutput_RejectsAnUnknownTracebackLevel(t *testing.T) {
	t.Cleanup(shutdown.Reset)

	container := bootstrap.NewContainer(WithCrashTraceback("everything"))

	err := (&SSRServer{}).installCrashOutput(t.Context(), container)

	require.Error(t, err)
	assert.ErrorContains(t, err, "installing crash output")
}

func TestPrepareContainerForMode_RunsGlobalSetup(t *testing.T) {
	baseDirectory := t.TempDir()
	server := New(
		WithBaseDir(baseDirectory),
		WithSRI(false),
		WithFrontendModule(ModuleToasts),
		WithCustomFrontendModule("prepare-test", []byte("export const ready = true;")),
	)
	t.Cleanup(server.Close)
	require.NoError(t, server.Setup())

	require.NoError(t, prepareContainerForMode(t.Context(), server.container.Load(), RunModeProd))

	assert.DirExists(t, filepath.Join(baseDirectory, config.PikoInternalPath))
	assets := server.container.Load().FrameworkAssets()
	assert.False(t, assets.IsSRIEnabled())
	assert.Contains(t, assets.GetModuleScriptHTML(), "prepare-test")
}

func TestGenerate_SQLModeOnAProjectWithoutDatabases(t *testing.T) {
	baseDirectory := t.TempDir()
	server := New(WithBaseDir(baseDirectory))
	t.Cleanup(server.Close)

	require.NoError(t, server.Generate(t.Context(), GenerateModeSQL))

	require.NotNil(t, server.container.Load())
	assert.DirExists(t, filepath.Join(baseDirectory, config.PikoInternalPath))
}

func TestRetireRelease_ReportsAContainerThatCannotBeBuilt(t *testing.T) {
	server := New(WithBaseDir(t.TempDir()), WithDefaultCacheProvider("missing"))
	t.Cleanup(server.Close)

	err := server.RetireRelease(t.Context(), "release-1")

	require.Error(t, err)
	assert.ErrorContains(t, err, `initialising container to retire release "release-1"`)
}

func TestRetireRelease_IgnoresRegistriesWithoutReleases(t *testing.T) {
	t.Cleanup(shutdown.Reset)

	server := &SSRServer{}
	server.container.Store(bootstrap.NewContainer(WithRegistryService(&registry_domain.MockRegistryService{})))

	assert.NoError(t, server.RetireRelease(t.Context(), "release-1"))
}

func TestRunHeadless_ReportsInvalidProviderConfiguration(t *testing.T) {
	t.Cleanup(shutdown.Reset)

	container, err := RunHeadless(WithDefaultCacheProvider("missing"))

	require.Error(t, err)
	assert.Nil(t, container)
}

func TestEnvironmentDefaultOptions_ReadsCacheSettings(t *testing.T) {
	t.Parallel()

	values := map[string]string{
		envTypeCacheCompression:          "false",
		envAnnotationCacheCompression:    "0",
		envAnnotationCacheMaxStringBytes: "4096",
		envAnnotationCacheMaxDepth:       "64",
	}
	options, err := environmentDefaultOptions(func(key string) string { return values[key] })

	require.NoError(t, err)
	assert.Len(t, options, 4)

	invalid := map[string]string{
		envTypeCacheCompression:    "sometimes",
		envAnnotationCacheMaxDepth: "-1",
	}
	options, err = environmentDefaultOptions(func(key string) string { return invalid[key] })
	require.ErrorIs(t, err, errInvalidEnvironmentValue)
	assert.Empty(t, options)
}

func TestEnvironmentOverrideOptions_WinOverExplicitOptions(t *testing.T) {
	t.Parallel()

	values := map[string]string{envSchemasCompatibilityOverride: "accept-breaking"}
	overrides, err := environmentOverrideOptions(func(key string) string { return values[key] })
	require.NoError(t, err)
	require.Len(t, overrides, 1)

	options := append([]bootstrap.Option{bootstrap.WithSchemaCompatibilityMode(SchemaCompatibilityEnforce)}, overrides...)
	assert.Equal(t, SchemaCompatibilityAcceptBreaking, bootstrap.NewContainer(options...).GetSchemaCompatibilityMode())

	_, err = environmentOverrideOptions(func(string) string { return "sideways" })
	require.ErrorIs(t, err, errInvalidEnvironmentValue)

	none, err := environmentOverrideOptions(func(string) string { return "" })
	require.NoError(t, err)
	assert.Empty(t, none)
}

func (*probingLifecycleComponent) StartTimeout() time.Duration {
	return time.Minute
}

func TestPrepareInterpretedDeps(t *testing.T) {
	t.Parallel()

	t.Run("requires an interpreter provider", func(t *testing.T) {
		t.Parallel()

		err := New().prepareInterpretedDependencies(t.Context(), &bootstrap.Dependencies{})
		assert.ErrorContains(t, err, "requires an interpreter provider")
	})

	t.Run("registers symbols and installs the pool", func(t *testing.T) {
		t.Parallel()

		provider := &scriptedInterpreterProvider{}
		server := New()
		server.WithInterpreterProvider(provider)
		server.WithSymbols(SymbolExports{"example.com/a": {"Value": reflect.ValueOf(1)}})
		deps := &bootstrap.Dependencies{}

		require.NoError(t, server.prepareInterpretedDependencies(t.Context(), deps))

		assert.Contains(t, provider.registered, "example.com/a")
		assert.NotNil(t, deps.InterpreterPool)
		assert.Same(t, provider, deps.InterpreterProvider)
	})

	t.Run("reports a module that fails to load", func(t *testing.T) {
		t.Parallel()

		server := New()
		server.WithInterpreterProvider(&scriptedInterpreterProvider{loadErr: errScriptedFailure})

		err := server.prepareInterpretedDependencies(t.Context(), &bootstrap.Dependencies{})
		require.ErrorIs(t, err, errScriptedFailure)
		assert.ErrorContains(t, err, "loading interpreter modules")
	})
}

func TestRunDaemonForModeRejectsUnknownModes(t *testing.T) {
	t.Parallel()

	server := newServerWithDaemon(&scriptedDaemonService{})

	assert.ErrorContains(t, server.runDaemonForMode(t.Context(), "bogus"), "invalid run mode")
}
