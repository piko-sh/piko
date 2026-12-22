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
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/component/component_dto"
	"piko.sh/piko/internal/email/email_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/monitoring/monitoring_domain"
	"piko.sh/piko/internal/profiler"
	"piko.sh/piko/internal/shutdown"
)

type startRecordingMonitoringService struct {
	monitoring_domain.MonitoringService
	started chan struct{}
	stopped atomic.Bool
}

func (s *startRecordingMonitoringService) Start(context.Context) error {
	close(s.started)
	return nil
}

func (s *startRecordingMonitoringService) Stop(context.Context) { s.stopped.Store(true) }

func (*startRecordingMonitoringService) Address() string { return "127.0.0.1:0" }

func TestLogProfilingEndpoints(t *testing.T) {
	testCases := []struct {
		name                string
		rollingTraceEnabled bool
	}{
		{name: "without the rolling trace endpoint"},
		{name: "with the rolling trace endpoint", rollingTraceEnabled: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				logProfilingEndpoints(context.Background(), "http://127.0.0.1:6060/_piko/profiler", "127.0.0.1:6060", tc.rollingTraceEnabled)
			})
		})
	}
}

func TestApplyAutoMemoryLimitLogs(t *testing.T) {
	testCases := []struct {
		limitErr error
		name     string
		want     string
		notWant  string
		limit    int64
	}{
		{name: "applied", limit: 512 * bytesPerMebibyte, want: "Auto memory limit applied", notWant: "skipped"},
		{name: "nothing applied", limit: 0, want: "Auto memory limit skipped", notWant: "MiB"},
		{name: "detection error", limitErr: errors.New("no cgroup"), want: "detection skipped", notWant: "MiB"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var buffer bytes.Buffer
			l := logger_domain.New(slog.New(slog.NewTextHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelDebug})), "test")
			ctx := logger_domain.WithLogger(t.Context(), l)

			c := &Container{autoMemoryLimitFunc: func() (int64, error) { return tc.limit, tc.limitErr }}
			c.applyAutoMemoryLimit(ctx)

			assert.Contains(t, buffer.String(), tc.want)
			assert.NotContains(t, buffer.String(), tc.notWant)
		})
	}
}

func TestGetComponentRegistry_RegistersExternalAndLocalComponents(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	componentsDir := filepath.Join(baseDir, "components")
	require.NoError(t, os.MkdirAll(filepath.Join(componentsDir, "cards"), 0o750))
	for _, name := range []string{"site-header.pkc", "cards/price-card.PKC", "notes.txt", "external-widget.pkc"} {
		require.NoError(t, os.WriteFile(filepath.Join(componentsDir, name), []byte("<template></template>"), 0o600))
	}

	c := NewContainer(WithComponents(
		component_dto.ComponentDefinition{TagName: "external-widget", SourcePath: "lib/widget.pkc", IsExternal: true},
		component_dto.ComponentDefinition{TagName: "invalid", IsExternal: true},
	))
	c.serverConfig.Paths.BaseDir = &baseDir

	registry := c.GetComponentRegistry()

	assert.True(t, registry.IsRegistered("site-header"))
	assert.True(t, registry.IsRegistered("price-card"))
	assert.True(t, registry.IsRegistered("external-widget"))
	assert.False(t, registry.IsRegistered("invalid"))
	assert.False(t, registry.IsRegistered("notes"))
}

func TestGetComponentRegistry_SkipsMissingOrInvalidComponentDirectories(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(baseDir, "components"), []byte("not a directory"), 0o600))

	testCases := map[string]func(c *Container){
		"missing directory":  func(c *Container) { c.serverConfig.Paths.BaseDir = new(t.TempDir()) },
		"file not directory": func(c *Container) { c.serverConfig.Paths.BaseDir = &baseDir },
		"discovery disabled": func(c *Container) { c.serverConfig.Paths.ComponentsSourceDir = new("") },
	}

	for name, configure := range testCases {
		c := NewContainer()
		configure(c)

		assert.False(t, c.GetComponentRegistry().IsRegistered("site-header"), name)
	}
}

func TestStartMonitoringService_StartsAndRegistersShutdown(t *testing.T) {
	runGlobalShutdownOnCleanup(t)

	service := &startRecordingMonitoringService{started: make(chan struct{})}
	c := NewContainer()
	c.SetMonitoringService(service)

	c.StartMonitoringService()

	select {
	case <-service.started:
	case <-t.Context().Done():
		t.Fatal("monitoring service was not started")
	}
	assert.False(t, service.stopped.Load())
}

func TestStartMonitoringService_WithoutAServiceDoesNothing(t *testing.T) {
	t.Parallel()

	assert.NotPanics(t, NewContainer().StartMonitoringService)
}

func TestStartProfilingServer_ServesTheProfilerStatus(t *testing.T) {
	runGlobalShutdownOnCleanup(t)

	c := NewContainer(WithProfiling(
		WithProfilingPort(0),
		WithProfilingBindAddress("127.0.0.1"),
		WithProfilingBlockRate(0),
		WithProfilingMutexFraction(0),
		WithProfilingMemProfileRate(0),
		WithProfilingRollingTrace(),
	))

	c.StartProfilingServer()

	require.NotNil(t, c.profilingServer.Load())
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+c.profilingServer.Load().Address()+profiler.ProfilerStatusPath, nil)
	require.NoError(t, err)
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	assert.Equal(t, http.StatusOK, response.StatusCode)
}

func TestStartProfilingServer_WithoutConfigurationDoesNothing(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.StartProfilingServer()

	assert.Nil(t, c.profilingServer.Load())
}

func TestStartGeneratorProfiling_WritesProfilesOnCleanup(t *testing.T) {
	runGlobalShutdownOnCleanup(t)

	baseDir := t.TempDir()
	outputDir := filepath.Join(baseDir, "profiles")
	require.NoError(t, os.MkdirAll(outputDir, 0o750))
	c := NewContainer(WithGeneratorProfiling(
		WithGeneratorProfilingOutputDir(outputDir),
		WithGeneratorProfilingBlockRate(0),
		WithGeneratorProfilingMutexFraction(0),
		WithGeneratorProfilingMemProfileRate(0),
	))
	c.serverConfig.Paths.BaseDir = &baseDir

	cleanup := c.StartGeneratorProfiling()

	require.NotNil(t, cleanup)
	cleanup()
	assert.FileExists(t, filepath.Join(outputDir, "cpu.pprof"))
	assert.FileExists(t, filepath.Join(outputDir, "trace.out"))
}

func TestStartGeneratorProfiling_WithoutConfigurationReturnsNil(t *testing.T) {
	t.Parallel()

	assert.Nil(t, NewContainer().StartGeneratorProfiling())
}

type contextCloserService struct{ closed bool }

func (s *contextCloserService) Close(context.Context) error {
	s.closed = true
	return nil
}

type contextShutdownService struct{ shutDown bool }

func (s *contextShutdownService) Shutdown(context.Context) error {
	s.shutDown = true
	return nil
}

type contextStopperService struct{ stopped bool }

func (s *contextStopperService) Stop(context.Context) error {
	s.stopped = true
	return nil
}

type plainCloserService struct{ closed bool }

func (s *plainCloserService) Close() error {
	s.closed = true
	return nil
}

// recordedLog is one log record captured by logRecorder.
type recordedLog struct {
	message string
	level   slog.Level
}

// logRecorder is a slog handler that keeps every record it is given, so a test can
// check what a function logged.
type logRecorder struct {
	records []recordedLog
	mu      sync.Mutex
}

func (*logRecorder) Enabled(context.Context, slog.Level) bool { return true }

func (r *logRecorder) Handle(_ context.Context, record slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, recordedLog{message: record.Message, level: record.Level})
	return nil
}

func (r *logRecorder) WithAttrs([]slog.Attr) slog.Handler { return r }

func (r *logRecorder) WithGroup(string) slog.Handler { return r }

// logged reports whether a record at the given level or above holds the given text.
func (r *logRecorder) logged(level slog.Level, text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, record := range r.records {
		if record.level >= level && strings.Contains(record.message, text) {
			return true
		}
	}
	return false
}

// countAtOrAbove returns how many records were logged at the given level or above.
func (r *logRecorder) countAtOrAbove(level slog.Level) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, record := range r.records {
		if record.level >= level {
			count++
		}
	}
	return count
}

// count returns how many records were logged at any level.
func (r *logRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.records)
}

type fakeMonitoringService struct {
	monitoring_domain.MonitoringService
	started chan struct{}
	stopped chan struct{}
	failure error
}

func newFakeMonitoringService(failure error) *fakeMonitoringService {
	return &fakeMonitoringService{
		started: make(chan struct{}),
		stopped: make(chan struct{}, 1),
		failure: failure,
	}
}

func (s *fakeMonitoringService) Start(ctx context.Context) error {
	close(s.started)
	if s.failure != nil {
		return s.failure
	}
	<-ctx.Done()
	return ctx.Err()
}

func (s *fakeMonitoringService) Stop(context.Context) { s.stopped <- struct{}{} }

func (*fakeMonitoringService) Address() string { return "127.0.0.1:0" }

type stubSpanProcessor struct {
	monitoring_domain.SpanProcessor
}

type stubQueryObserver struct {
	monitoring_domain.QueryObserver
}

type stubEmailDispatcher struct {
	email_domain.EmailDispatcherPort
}

// newRecordingContext returns a context whose logger writes to a new logRecorder.
func newRecordingContext(t *testing.T) (context.Context, *logRecorder) {
	t.Helper()

	recorder := &logRecorder{}
	logger := logger_domain.New(slog.New(recorder), "bootstrap-test")
	return logger_domain.WithLogger(t.Context(), logger), recorder
}

// recordAppContextLogs makes the container's application context carry a recording
// logger, so code that logs through the application context can be checked. The
// context is cancelled on shutdown, as the container's own application context is.
func recordAppContextLogs(t *testing.T, c *Container) *logRecorder {
	t.Helper()

	recorder := &logRecorder{}
	logger := logger_domain.New(slog.New(recorder), "bootstrap-test")
	c.appCtxOnce.Do(func() {
		c.appCtx, c.appCancel = context.WithCancelCause(logger_domain.WithLogger(context.Background(), logger))
		shutdown.Register(c.appCtx, "AppCancel", func(context.Context) error {
			c.appCancel(errors.New("application shutting down"))
			return nil
		})
	})
	return recorder
}

func newShutdownScopedContainer(t *testing.T, opts ...Option) *Container {
	t.Helper()
	c := NewContainer(opts...)
	c.serverConfig.Paths.BaseDir = new(t.TempDir())
	t.Cleanup(func() {
		shutdown.Cleanup(context.Background(), 10*time.Second)
	})
	return c
}

func TestContainerFeatureFlagDefaults(t *testing.T) {
	t.Parallel()

	c := NewContainer()

	assert.False(t, c.IsDevHotreloadEnabled())
	assert.False(t, c.IsEmbeddedMode())
	assert.True(t, c.IsSRIEnabled())
	assert.True(t, c.IsStartupBannerEnabled())
	assert.False(t, c.IsIAmACatPerson())
	assert.False(t, c.IsCSSTreeShakingEnabled())
	assert.Empty(t, c.GetCSSTreeShakingSafelist())
	assert.Empty(t, c.GetCSSResetCSS())
	assert.False(t, c.IsExperimentalPrerenderingEnabled())
	assert.False(t, c.IsExperimentalCommentStrippingEnabled())
	assert.False(t, c.IsExperimentalDwarfLineDirectivesEnabled())
	assert.Nil(t, c.OnServerBound())
	assert.Nil(t, c.OnHealthBound())
	assert.Nil(t, c.GetSpanProcessors())
	assert.Nil(t, c.GetQueryObserver())
	assert.Nil(t, c.GetReadinessInfoKeyFilter())
	assert.Nil(t, c.GetProfilingConfig())
	assert.Nil(t, c.GetGeneratorProfilingConfig())
	assert.Nil(t, c.GetDispatcherInspector())
}

func TestContainerBoundCallbacks(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	var serverAddress, healthAddress string
	c.SetOnServerBound(func(address string) { serverAddress = address })
	c.SetOnHealthBound(func(address string) { healthAddress = address })

	c.OnServerBound()("127.0.0.1:8080")
	c.OnHealthBound()("127.0.0.1:9090")

	assert.Equal(t, "127.0.0.1:8080", serverAddress)
	assert.Equal(t, "127.0.0.1:9090", healthAddress)
}

func TestContainerObservabilityAccessors(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	processor := &stubSpanProcessor{}
	observer := &stubQueryObserver{}

	c.AddSpanProcessor(nil)
	c.AddSpanProcessor(processor)
	c.SetQueryObserver(observer)
	c.SetReadinessInfoKeyFilter(func(key string) bool { return key == "keep" })

	require.Len(t, c.GetSpanProcessors(), 1)
	assert.Same(t, processor, c.GetSpanProcessors()[0])
	assert.Same(t, observer, c.GetQueryObserver())
	filter := c.GetReadinessInfoKeyFilter()
	require.NotNil(t, filter)
	assert.True(t, filter("keep"))
	assert.False(t, filter("drop"))
}

func TestContainerProfilingConfigAccessors(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	runtimeConfig := &profiler.Config{Port: 6060}
	generatorConfig := &profiler.Config{OutputDir: "profiles"}

	c.SetProfilingConfig(runtimeConfig)
	c.SetGeneratorProfilingConfig(generatorConfig)

	assert.Same(t, runtimeConfig, c.GetProfilingConfig())
	assert.Same(t, generatorConfig, c.GetGeneratorProfilingConfig())
}

func TestContainerAddRouteSource(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.AddRouteSource(nil)

	assert.Len(t, c.routeSources, 1)
}

func TestGetDispatcherInspector_ReturnsInspectorWhenDispatcherConfigured(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.emailDispatcher = &stubEmailDispatcher{}

	assert.NotNil(t, c.GetDispatcherInspector())
}

func TestGetRateLimiterInspector_ReturnsLimiter(t *testing.T) {
	c := newShutdownScopedContainer(t)

	inspector := c.GetRateLimiterInspector()

	require.NotNil(t, inspector)
	limiter, err := c.GetRateLimiter()
	require.NoError(t, err)
	assert.Same(t, limiter, inspector)
}

func TestGetRateLimiterInspector_NilWhenLimiterFails(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.rateLimiterOnce.Do(func() {})
	c.rateLimiterErr = errors.New("limiter unavailable")

	assert.Nil(t, c.GetRateLimiterInspector())
}

func TestGetMonitoringHealthProbeService(t *testing.T) {
	t.Run("wraps the health probe service", func(t *testing.T) {
		c := newShutdownScopedContainer(t)

		assert.NotNil(t, c.GetMonitoringHealthProbeService())
	})

	t.Run("returns nil when the health probe service fails", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		c.healthProbeOnce.Do(func() {})
		c.healthProbeErr = errors.New("probe unavailable")

		assert.Nil(t, c.GetMonitoringHealthProbeService())
	})
}

func TestGetAppContext_CancelledOnShutdown(t *testing.T) {
	c := NewContainer()
	ctx := c.GetAppContext()
	assert.Same(t, ctx, c.GetAppContext())
	require.NoError(t, ctx.Err())

	shutdown.Cleanup(t.Context(), 10*time.Second)

	require.Error(t, ctx.Err())
	assert.EqualError(t, context.Cause(ctx), "application shutting down")
}

func TestStartMonitoringService(t *testing.T) {
	t.Run("does nothing without a monitoring service", func(t *testing.T) {
		c := newShutdownScopedContainer(t)

		c.StartMonitoringService()

		assert.Nil(t, c.GetMonitoringService())
	})

	t.Run("starts the service and stops it on shutdown", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		monitoringService := newFakeMonitoringService(nil)
		c.SetMonitoringService(monitoringService)

		c.StartMonitoringService()
		<-monitoringService.started
		shutdown.Cleanup(t.Context(), 10*time.Second)

		select {
		case <-monitoringService.stopped:
		default:
			require.FailNow(t, "expected the monitoring service to be stopped on shutdown")
		}
	})

	t.Run("logs a start failure", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		recorder := recordAppContextLogs(t, c)
		monitoringService := newFakeMonitoringService(errors.New("bind failed"))
		c.SetMonitoringService(monitoringService)

		c.StartMonitoringService()

		require.Eventually(t, func() bool {
			return recorder.logged(slog.LevelError, "Monitoring gRPC server failed")
		}, 10*time.Second, 5*time.Millisecond)
	})
}

func TestStartProfilingServer(t *testing.T) {
	t.Run("does nothing without a profiling config", func(t *testing.T) {
		c := newShutdownScopedContainer(t)

		c.StartProfilingServer()

		assert.Nil(t, c.profilingServer.Load())
	})

	t.Run("starts a server on a free port", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		c.SetProfilingConfig(&profiler.Config{
			BindAddress:          "127.0.0.1",
			Port:                 0,
			EnableRollingTrace:   true,
			RollingTraceMinAge:   time.Second,
			RollingTraceMaxBytes: 1 << 20,
		})

		c.StartProfilingServer()

		require.NotNil(t, c.profilingServer.Load())
		assert.NotEmpty(t, c.GetProfilingAddress())
	})

	t.Run("logs a failure for an invalid port", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		c.SetProfilingConfig(&profiler.Config{BindAddress: "127.0.0.1", Port: -1})

		c.StartProfilingServer()

		assert.Nil(t, c.profilingServer.Load())
	})
}

func TestStartGeneratorProfiling(t *testing.T) {
	t.Run("returns nil without a profiling config", func(t *testing.T) {
		c := newShutdownScopedContainer(t)

		assert.Nil(t, c.StartGeneratorProfiling())
	})

	t.Run("captures profiles into the output directory", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		outputDirectory := t.TempDir()
		c.SetGeneratorProfilingConfig(&profiler.Config{OutputDir: outputDirectory})

		stop := c.StartGeneratorProfiling()
		require.NotNil(t, stop)
		stop()

		assert.FileExists(t, filepath.Join(outputDirectory, "cpu.pprof"))
	})
}

func TestApplyAutoMemoryLimit(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		limitFunc func() (int64, error)
		name      string
		wantCall  bool
	}{
		{name: "skips without a limit function"},
		{
			name:      "applies the detected limit",
			limitFunc: func() (int64, error) { return 512 * 1024 * 1024, nil },
			wantCall:  true,
		},
		{
			name:      "logs a detection failure",
			limitFunc: func() (int64, error) { return 0, errors.New("no cgroup") },
			wantCall:  true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewContainer()
			called := false
			if tc.limitFunc != nil {
				c.autoMemoryLimitFunc = func() (int64, error) {
					called = true
					return tc.limitFunc()
				}
			}

			c.applyAutoMemoryLimit(t.Context())

			assert.Equal(t, tc.wantCall, called)
		})
	}
}

func TestGetComponentRegistry_DiscoversLocalComponents(t *testing.T) {
	c := newShutdownScopedContainer(t)
	baseDir := *c.serverConfig.Paths.BaseDir
	componentsDirectory := filepath.Join(baseDir, "components")
	require.NoError(t, os.MkdirAll(filepath.Join(componentsDirectory, "nested"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(componentsDirectory, "my-button.pkc"), []byte("<template></template>"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(componentsDirectory, "nested", "my-card.PKC"), []byte("<template></template>"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(componentsDirectory, "button.pkc"), []byte("<template></template>"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(componentsDirectory, "notes.txt"), []byte("ignored"), 0o600))
	c.externalComponents = []component_dto.ComponentDefinition{
		{TagName: "ext-widget", SourcePath: "lib/ext-widget.pkc", IsExternal: true},
		{TagName: "invalid", SourcePath: "lib/invalid.pkc", IsExternal: true},
	}

	registry := c.GetComponentRegistry()

	assert.Same(t, registry, c.GetComponentRegistry())
	assert.True(t, registry.IsRegistered("ext-widget"))
	assert.False(t, registry.IsRegistered("invalid"))
	assert.True(t, registry.IsRegistered("my-button"))
	assert.True(t, registry.IsRegistered("my-card"))
	assert.False(t, registry.IsRegistered("button"))
}

func TestDiscoverLocalComponents_SkipsMissingOrInvalidDirectories(t *testing.T) {
	testCases := []struct {
		setup func(t *testing.T, baseDir string) string
		name  string
	}{
		{
			name:  "empty components directory setting",
			setup: func(*testing.T, string) string { return "" },
		},
		{
			name:  "components directory does not exist",
			setup: func(*testing.T, string) string { return "missing" },
		},
		{
			name: "components path is a file",
			setup: func(t *testing.T, baseDir string) string {
				t.Helper()
				require.NoError(t, os.WriteFile(filepath.Join(baseDir, "components-file"), nil, 0o600))
				return "components-file"
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newShutdownScopedContainer(t)
			c.serverConfig.Paths.ComponentsSourceDir = new(tc.setup(t, *c.serverConfig.Paths.BaseDir))

			registry := c.GetComponentRegistry()

			require.NotNil(t, registry)
			assert.False(t, registry.IsRegistered("my-button"))
		})
	}
}

func TestValidateComponentsDirectory_StatFailure(t *testing.T) {
	t.Parallel()

	assert.False(t, validateComponentsDirectory(t.Context(), "bad\x00path"))
}

func TestWalkAndRegisterComponents_WalkFailure(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.GetComponentRegistry()

	registered, registrationErrors := c.walkAndRegisterComponents(filepath.Join(t.TempDir(), "missing"), t.TempDir())

	assert.Zero(t, registered)
	assert.Empty(t, registrationErrors)
}

func TestRegisterCloseableForShutdown(t *testing.T) {
	contextCloser := &contextCloserService{}
	contextShutdowner := &contextShutdownService{}
	contextStopper := &contextStopperService{}
	plainCloser := &plainCloserService{}
	ctx := t.Context()

	registerCloseableForShutdown(ctx, "nil", nil)
	registerCloseableForShutdown(ctx, "no-interface", struct{}{})
	registerCloseableForShutdown(ctx, "context-closer", contextCloser)
	registerCloseableForShutdown(ctx, "context-shutdown", contextShutdowner)
	registerCloseableForShutdown(ctx, "context-stopper", contextStopper)
	registerCloseableForShutdown(ctx, "plain-closer", plainCloser)
	shutdown.Cleanup(ctx, 10*time.Second)

	assert.True(t, contextCloser.closed)
	assert.True(t, contextShutdowner.shutDown)
	assert.True(t, contextStopper.stopped)
	assert.True(t, plainCloser.closed)
}

func TestResolveActionResponseCacheMaxBytes(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	assert.Equal(t, uint64(defaultActionResponseCacheMaxBytes), c.resolveActionResponseCacheMaxBytes())

	c.actionResponseCacheMaxBytesOverride = 4096
	assert.Equal(t, uint64(4096), c.resolveActionResponseCacheMaxBytes())
}

func TestContainerFeatureFlagsReflectConfiguredValues(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.devHotreloadEnabled = true
	c.embeddedPikoFS = fstest.MapFS{}
	c.sriEnabled = new(false)
	c.startupBannerEnabled = new(false)
	c.iAmACatPerson = new(true)
	c.cssTreeShaking = true
	c.cssTreeShakingSafelist = []string{"keep-me"}
	c.cssResetCSS = "* { margin: 0 }"
	WithExperimentalPrerendering(true)(c)
	c.experimentalCommentStripping = true
	c.experimentalDwarfLineDirectives = true
	c.SetCompilerDebugLogsEnabled(true)

	assert.True(t, c.IsDevHotreloadEnabled())
	assert.True(t, c.IsEmbeddedMode())
	assert.False(t, c.IsSRIEnabled())
	assert.False(t, c.IsStartupBannerEnabled())
	assert.True(t, c.IsIAmACatPerson())
	assert.True(t, c.IsCSSTreeShakingEnabled())
	assert.Equal(t, []string{"keep-me"}, c.GetCSSTreeShakingSafelist())
	assert.Equal(t, "* { margin: 0 }", c.GetCSSResetCSS())
	assert.True(t, c.IsExperimentalPrerenderingEnabled())
	assert.True(t, c.IsExperimentalCommentStrippingEnabled())
	assert.True(t, c.IsExperimentalDwarfLineDirectivesEnabled())
	require.NotNil(t, c.compilerDebugLogsEnabled)
	assert.True(t, *c.compilerDebugLogsEnabled)
}
