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
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/buildcapture"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/healthprobe/healthprobe_dto"
	"piko.sh/piko/internal/monitoring/monitoring_domain"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/internal/templater/templater_domain"
)

var (
	// errUnexpectedDaemonCall is returned by stubDaemonService methods; a test that
	// expects the daemon to be left alone asserts the call count stays at zero.
	errUnexpectedDaemonCall = errors.New("stub daemon: unexpected call")
)

// stubDaemonService is a DaemonService that records calls and does nothing else.
type stubDaemonService struct {
	// stopErr is what Stop returns.
	stopErr error

	// calls counts every method call.
	calls atomic.Int64

	// stopCalls counts calls to Stop.
	stopCalls atomic.Int64
}

func (s *stubDaemonService) RunDev(_ context.Context) error {
	s.calls.Add(1)
	return errUnexpectedDaemonCall
}

func (s *stubDaemonService) RunProd(_ context.Context) error {
	s.calls.Add(1)
	return errUnexpectedDaemonCall
}

func (s *stubDaemonService) Stop(_ context.Context) error {
	s.calls.Add(1)
	s.stopCalls.Add(1)
	return s.stopErr
}

func (s *stubDaemonService) GetHandler() http.Handler {
	s.calls.Add(1)
	return nil
}

func (s *stubDaemonService) InProcessHandler(_ context.Context) http.Handler {
	s.calls.Add(1)
	return nil
}

func TestStart_RejectsNonRunModes(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		mode string
	}{
		{name: "an empty mode", mode: ""},
		{name: "the generate-all mode", mode: GenerateModeAll},
		{name: "the manifest mode", mode: GenerateModeManifest},
		{name: "an unknown mode", mode: "bogus"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			server := New()
			handler, err := server.Start(t.Context(), testCase.mode)

			require.Error(t, err, "mode %q must be rejected", testCase.mode)
			assert.ErrorContains(t, err, "is not one of")
			assert.Nil(t, handler)
			assert.Nil(t, server.currentDaemon(), "a rejected mode must not build a daemon")
			assert.Nil(t, server.container.Load(), "a rejected mode must not bootstrap a container")
		})
	}
}

// panickingInterpreterProvider is an interpreter provider whose NewInterpreterPool panics,
// the first call Start makes in dev-i mode (no symbols are registered), so a Start with it panics before it touches
// any process-wide state. Nothing else is implemented; the embedded interface is nil.
type panickingInterpreterProvider struct {
	templater_domain.InterpreterProviderPort
}

func (*panickingInterpreterProvider) NewInterpreterPool() templater_domain.InterpreterPoolPort {
	panic("interpreter provider exploded")
}

// TestStart_RejectsSecondStart is not parallel: one case claims the process, which a
// parallel Start elsewhere would be refused for.
func TestStart_RejectsSecondStart(t *testing.T) {

	testCases := []struct {
		// prepare returns the server in the state under test and the stub daemon it
		// holds, or nil when it holds none.
		prepare func(t *testing.T) (*SSRServer, *stubDaemonService)
		want    error
		name    string
		mode    string
	}{
		{
			name: "a daemon from Run, production", mode: RunModeProd,
			prepare: withStubDaemon(serverBuilt), want: ErrServerAlreadyBuilt,
		},
		{
			name: "a daemon from Start, development", mode: RunModeDev,
			prepare: withStubDaemon(serverStarted), want: ErrServerAlreadyStarted,
		},
		{
			name: "a daemon from Generate, development interpreted", mode: RunModeDevInterpreted,
			prepare: withStubDaemon(serverBuilt), want: ErrServerAlreadyBuilt,
		},
		{
			name: "a container from Generate, Setup or Run, but no daemon", mode: RunModeProd,
			want: ErrServerAlreadyBuilt,
			prepare: func(*testing.T) (*SSRServer, *stubDaemonService) {
				server := serverWithContainer(&bootstrap.Container{})
				server.lifecycleState.Store(serverBuilt)
				return server, nil
			},
		},
		{
			// dev-i without an interpreter provider fails in buildDependencies, before
			// any container or daemon exists: only the attempt itself is recorded.
			name: "a Start that failed before the container was built", mode: RunModeProd,
			want: ErrServerAlreadyStarted,
			prepare: func(t *testing.T) (*SSRServer, *stubDaemonService) {
				t.Helper()
				server := New()
				_, err := server.Start(t.Context(), RunModeDevInterpreted)
				require.ErrorContains(t, err, "requires an interpreter provider")
				require.Nil(t, server.container.Load(), "the first Start must fail before bootstrapping")
				require.Nil(t, server.currentDaemon())
				return server, nil
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			server, stub := testCase.prepare(t)
			containerBefore := server.container.Load()

			handler, err := server.Start(t.Context(), testCase.mode)

			require.ErrorIs(t, err, testCase.want)
			assert.Nil(t, handler)
			assert.Same(t, containerBefore, server.container.Load(), "a refused Start must not bootstrap a container")
			if stub != nil {
				assert.Same(t, stub, server.currentDaemon(), "the daemon must be left in place")
				assert.Zero(t, stub.calls.Load(), "a refused Start must not touch the daemon")
			} else {
				assert.Nil(t, server.currentDaemon(), "a refused Start must not build a daemon")
			}
		})
	}
}

func TestEntryPointsAfterStartAreRefused(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		call func(t *testing.T, server *SSRServer) error
		name string
	}{
		{
			name: "Setup",
			call: func(_ *testing.T, server *SSRServer) error { return server.Setup() },
		},
		{
			name: "Generate",
			call: func(t *testing.T, server *SSRServer) error {
				t.Helper()
				return server.Generate(t.Context(), RunModeDevInterpreted)
			},
		},
		{
			name: "Run",
			call: func(_ *testing.T, server *SSRServer) error { return server.Run(RunModeProd) },
		},
		{
			name: "RetireRelease",
			call: func(t *testing.T, server *SSRServer) error {
				t.Helper()
				return server.RetireRelease(t.Context(), "release-1")
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			server, stub := withStubDaemon(serverStarted)(t)

			err := testCase.call(t, server)

			require.ErrorIs(t, err, ErrServerAlreadyStarted)
			assert.Nil(t, server.container.Load(), "a refused call must not bootstrap a container")
			assert.Same(t, stub, server.currentDaemon(), "a refused call must not replace the daemon")
			assert.Zero(t, stub.calls.Load(), "a refused call must not touch the daemon")
		})
	}
}

func TestMarkBuilt(t *testing.T) {
	t.Parallel()

	t.Run("moves an idle server to built and stays there", func(t *testing.T) {
		t.Parallel()

		server := New()
		require.NoError(t, server.markBuilt())
		require.NoError(t, server.markBuilt(), "built entry points may be called again")
		assert.Equal(t, serverBuilt, server.lifecycleState.Load())
	})

	t.Run("refuses a started server", func(t *testing.T) {
		t.Parallel()

		server := New()
		server.lifecycleState.Store(serverStarted)
		require.ErrorIs(t, server.markBuilt(), ErrServerAlreadyStarted)
		assert.Equal(t, serverStarted, server.lifecycleState.Load())
	})
}

// TestStart_ConcurrentCallsStartOnce is not parallel: the Start that runs claims the
// process, which a parallel Start elsewhere would be refused for.
func TestStart_ConcurrentCallsStartOnce(t *testing.T) {

	server := New()
	const callers = 8
	errs := make([]error, callers)

	var wg sync.WaitGroup
	for index := range callers {
		wg.Go(func() {
			_, errs[index] = server.Start(t.Context(), RunModeDevInterpreted)
		})
	}
	wg.Wait()

	refused := 0
	for _, err := range errs {
		require.Error(t, err)
		if errors.Is(err, ErrServerAlreadyStarted) {
			refused++
		} else {
			assert.ErrorContains(t, err, "requires an interpreter provider")
		}
	}
	assert.Equal(t, callers-1, refused, "exactly one Start may run")
}

func TestStop(t *testing.T) {
	t.Parallel()

	t.Run("no daemon is a no-op", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, New().Stop())
	})

	t.Run("stops the daemon once", func(t *testing.T) {
		t.Parallel()

		server, stub := withStubDaemon(serverStarted)(t)
		stub.stopErr = nil

		require.NoError(t, server.Stop())
		require.NoError(t, server.Stop())
		assert.Equal(t, int64(1), stub.stopCalls.Load())
	})

	t.Run("wraps a stop failure", func(t *testing.T) {
		t.Parallel()

		server, _ := withStubDaemon(serverStarted)(t)

		err := server.Stop()
		require.ErrorIs(t, err, errUnexpectedDaemonCall)
		assert.ErrorContains(t, err, "stopping the daemon")
	})
}

func TestStopAfterFailedStart(t *testing.T) {
	t.Parallel()

	cause := errors.New("initial tasks failed")

	t.Run("returns the cause when the daemon stops", func(t *testing.T) {
		t.Parallel()

		server, stub := withStubDaemon(serverStarted)(t)
		stub.stopErr = nil

		err := server.stopAfterFailedStart(cause)
		assert.Same(t, cause, err)
		assert.Equal(t, int64(1), stub.stopCalls.Load())
	})

	t.Run("joins a stop failure to the cause", func(t *testing.T) {
		t.Parallel()

		server, _ := withStubDaemon(serverStarted)(t)

		err := server.stopAfterFailedStart(cause)
		require.ErrorIs(t, err, cause)
		require.ErrorIs(t, err, errUnexpectedDaemonCall)
	})
}

func TestStartCancelled(t *testing.T) {
	t.Parallel()

	require.NoError(t, startCancelled(t.Context(), "a step"))

	ctx, cancel := context.WithCancelCause(t.Context())
	stopped := errors.New("embedder gave up")
	cancel(stopped)

	err := startCancelled(ctx, "building the daemon")
	require.ErrorIs(t, err, stopped)
	assert.ErrorContains(t, err, "after building the daemon")
}

// TestClose_StopsAStartedDaemon is not parallel: Close runs the process-wide shutdown
// hooks.
func TestClose_StopsAStartedDaemon(t *testing.T) {
	shutdown.Reset()
	t.Cleanup(shutdown.Reset)

	server, stub := withStubDaemon(serverStarted)(t)
	stub.stopErr = nil

	server.Close()
	server.Close()

	assert.Equal(t, int64(1), stub.stopCalls.Load(), "Close stops a started daemon once")
}

// TestClose_LeavesABuiltDaemon is not parallel: Close runs the process-wide shutdown
// hooks.
func TestClose_LeavesABuiltDaemon(t *testing.T) {
	shutdown.Reset()
	t.Cleanup(shutdown.Reset)

	server, stub := withStubDaemon(serverBuilt)(t)

	server.Close()

	assert.Zero(t, stub.calls.Load(), "Close leaves a daemon from Generate or Run to the shutdown hooks")
}

// blockingStopDaemon is a DaemonService whose Stop blocks until release is closed.
type blockingStopDaemon struct {
	// entered is closed when the first Stop begins.
	entered chan struct{}

	// release is closed by the test to let Stop return.
	release chan struct{}

	stubDaemonService

	// enteredOnce guards closing entered.
	enteredOnce sync.Once
}

func (d *blockingStopDaemon) Stop(ctx context.Context) error {
	d.enteredOnce.Do(func() { close(d.entered) })
	<-d.release
	return d.stubDaemonService.Stop(ctx)
}

func TestStop_ConcurrentCallersWaitForTheSingleStop(t *testing.T) {
	t.Parallel()

	daemon := &blockingStopDaemon{entered: make(chan struct{}), release: make(chan struct{})}
	daemon.stopErr = errUnexpectedDaemonCall
	server := newServerWithDaemon(daemon)

	first := make(chan error, 1)
	go func() { first <- server.Stop() }()
	waitForChannel(t, daemon.entered)

	second := make(chan error, 1)
	go func() { second <- server.Stop() }()
	select {
	case <-second:
		t.Fatal("a second Stop returned before the daemon had stopped")
	default:
	}

	close(daemon.release)
	require.ErrorIs(t, receiveError(t, first), errUnexpectedDaemonCall)
	require.ErrorIs(t, receiveError(t, second), errUnexpectedDaemonCall, "every caller sees the stop's result")
	assert.Equal(t, int64(1), daemon.stopCalls.Load(), "the daemon is stopped once")
}

func TestRegisterLifecycle_RefusesAComponentAfterStart(t *testing.T) {
	t.Parallel()

	server, _ := withStubDaemon(serverStarted)(t)

	server.RegisterLifecycle(&scriptedLifecycleComponent{name: "late"})

	assert.Empty(t, server.lifecycleComponents, "a component Start will never start must not be kept")
}

func TestStart_RefusesAnEndedContextWithoutStarting(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancelCause(t.Context())
	gaveUp := errors.New("embedder gave up")
	cancel(gaveUp)
	server := New()

	handler, err := server.Start(ctx, RunModeProd)

	require.ErrorIs(t, err, gaveUp)
	assert.Nil(t, handler)
	assert.Equal(t, serverIdle, server.lifecycleState.Load(), "the one Start is not used up")
	assert.Nil(t, server.container.Load())
}

// TestClose_GivesCleanupItsOwnTimeLimit is not parallel: Close runs the process-wide
// shutdown hooks.
func TestClose_GivesCleanupItsOwnTimeLimit(t *testing.T) {
	shutdown.Reset()
	t.Cleanup(shutdown.Reset)

	daemon := &deadlineRecordingDaemon{}
	server := newServerWithDaemon(daemon)
	server.lifecycleState.Store(serverStarted)
	server.startAttempted.Store(true)
	server.touchedGlobals.Store(true)

	var cleanupErr error
	var cleanupDeadline time.Time
	shutdown.Register(t.Context(), "recorder", func(ctx context.Context) error {
		cleanupErr = ctx.Err()
		cleanupDeadline, _ = ctx.Deadline()
		return nil
	})

	server.Close()

	require.NoError(t, cleanupErr, "the cleanup must not be handed an ended context")
	require.False(t, cleanupDeadline.IsZero())
	assert.False(t, cleanupDeadline.Before(daemon.deadline),
		"the cleanup time limit starts once the daemon has stopped")
}

// deadlineRecordingDaemon is a DaemonService that records the deadline Stop was given.
type deadlineRecordingDaemon struct {
	// deadline is the deadline of the context Stop was given.
	deadline time.Time

	stubDaemonService
}

func (d *deadlineRecordingDaemon) Stop(ctx context.Context) error {
	d.deadline, _ = ctx.Deadline()
	return nil
}

// waitForChannel waits for channel to close, failing the test if it ends first.
//
// Takes channel (<-chan struct{}) which is the channel to wait for.
func waitForChannel(t *testing.T, channel <-chan struct{}) {
	t.Helper()

	select {
	case <-channel:
	case <-t.Context().Done():
		t.Fatal("timed out waiting for a channel to close")
	}
}

// receiveError receives one error from channel, failing the test if it ends first.
//
// Takes channel (<-chan error) which delivers the error.
//
// Returns error which is the received error.
func receiveError(t *testing.T, channel <-chan error) error {
	t.Helper()

	select {
	case err := <-channel:
		return err
	case <-t.Context().Done():
		t.Fatal("timed out waiting for an error")
		return nil
	}
}

// withStubDaemon returns a function that makes a server in the given lifecycle state
// that already holds a daemon and has touched process-wide state, as after Run, Start or
// Generate in dev-i mode.
func withStubDaemon(state int32) func(*testing.T) (*SSRServer, *stubDaemonService) {
	return func(*testing.T) (*SSRServer, *stubDaemonService) {
		stub := &stubDaemonService{stopErr: errUnexpectedDaemonCall}
		server := newServerWithDaemon(stub)
		server.lifecycleState.Store(state)
		server.startAttempted.Store(state == serverStarted)
		server.touchedGlobals.Store(true)
		return server, stub
	}
}

// TestStart_PanicBecomesAnError is not parallel: Start's recovery runs the process-wide
// shutdown hooks, which this test replaces with a sentinel.
func TestStart_PanicBecomesAnError(t *testing.T) {
	t.Run("before process-wide state is touched", func(t *testing.T) {
		shutdown.Reset()
		t.Cleanup(shutdown.Reset)

		recorder := &callRecorder{}
		shutdown.Register(t.Context(), "sentinel", func(context.Context) error {
			recorder.append("sentinel")
			return nil
		})

		server := &SSRServer{}
		server.WithInterpreterProvider(&panickingInterpreterProvider{})

		handler, err := server.Start(t.Context(), RunModeDevInterpreted)

		require.Error(t, err, "a panic during Start must come back as an error")
		assert.ErrorContains(t, err, "panic during Start")
		assert.ErrorContains(t, err, "interpreter provider exploded")
		assert.NotContains(t, err.Error(), "goroutine ", "the returned error must not carry a stack")
		assert.Nil(t, handler)
		assert.Empty(t, recorder.snapshot(), "hooks this server never registered must not run")
		assert.Nil(t, processStartOwner.Load(), "a Start that touched nothing frees the process")

		_, again := server.Start(t.Context(), RunModeDevInterpreted)
		require.ErrorIs(t, again, ErrServerAlreadyStarted, "a Start that panicked still counts")

		server.Close()
		assert.Empty(t, recorder.snapshot(), "Close of a server that touched nothing must not run the hooks")
	})

	t.Run("after the container is built", func(t *testing.T) {
		phases := scriptedPhases(nil)
		phases.buildDaemon = func(context.Context, string, *bootstrap.Container, *bootstrap.Dependencies) (daemon_domain.DaemonService, error) {
			panic("daemon assembly exploded")
		}
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, phases)
		recorder := &callRecorder{}
		server.RegisterLifecycle(&recordingLifecycleComponent{name: "cache", recorder: recorder})

		handler, err := server.Start(t.Context(), RunModeProd)

		require.ErrorContains(t, err, "daemon assembly exploded")
		assert.Nil(t, handler)
		assert.Equal(t, []string{"cache"}, recorder.snapshot(), "the recovery must run the shutdown hooks")
		assert.Same(t, server, processStartOwner.Load(), "the process stays claimed until Close")

		server.Close()
		assert.Equal(t, []string{"cache"}, recorder.snapshot(), "Close after a failed Start must not run the hooks again")
		assert.Nil(t, processStartOwner.Load())
	})
}

// recordingLifecycleComponent is a lifecycle component that records its stop.
type recordingLifecycleComponent struct {
	// recorder receives the component's name when it stops.
	recorder *callRecorder

	// name is the component name.
	name string
}

// OnStart starts nothing.
//
// Returns error which is always nil.
func (*recordingLifecycleComponent) OnStart(context.Context) error { return nil }

// OnStop records the stop.
//
// Returns error which is always nil.
func (c *recordingLifecycleComponent) OnStop(context.Context) error {
	c.recorder.append(c.name)
	return nil
}

// Name returns the component name.
//
// Returns string which is the name.
func (c *recordingLifecycleComponent) Name() string { return c.name }

func TestGetHandler_NilBeforeStart(t *testing.T) {
	t.Parallel()

	assert.Nil(t, New().GetHandler(), "GetHandler must return nil before any daemon is built")
}

// TestPikotestWithRendererDoesNotPanic is not parallel: it swaps the process-wide slog
// default, which parallel tests would write to at the same time.
var (
	// errScriptedFailure is the failure the scripted fakes return when a test asks them
	// to fail.
	errScriptedFailure = errors.New("scripted failure")
)

// scriptedDaemonService is a DaemonService whose results the test chooses.
type scriptedDaemonService struct {
	// handler is what GetHandler and InProcessHandler return.
	handler http.Handler

	// runErr is what RunDev and RunProd return.
	runErr error

	// stopErr is what Stop returns.
	stopErr error

	// runProdCalls counts calls to RunProd.
	runProdCalls atomic.Int64

	// runDevCalls counts calls to RunDev.
	runDevCalls atomic.Int64

	// stopCalls counts calls to Stop.
	stopCalls atomic.Int64
}

func (s *scriptedDaemonService) RunDev(_ context.Context) error {
	s.runDevCalls.Add(1)
	return s.runErr
}

func (s *scriptedDaemonService) RunProd(_ context.Context) error {
	s.runProdCalls.Add(1)
	return s.runErr
}

func (s *scriptedDaemonService) Stop(_ context.Context) error {
	s.stopCalls.Add(1)
	return s.stopErr
}

func (s *scriptedDaemonService) GetHandler() http.Handler {
	return s.handler
}

func (s *scriptedDaemonService) InProcessHandler(_ context.Context) http.Handler {
	return s.handler
}

// scriptedInterpreterProvider is an interpreter provider that records the symbols it is
// given and hands out a pool whose LoadModules returns loadErr.
type scriptedInterpreterProvider struct {
	templater_domain.InterpreterProviderPort

	// loadErr is what the pool's LoadModules returns.
	loadErr error

	// registered holds the symbols passed to RegisterSymbols.
	registered templater_domain.SymbolExports
}

func (p *scriptedInterpreterProvider) RegisterSymbols(exports templater_domain.SymbolExports) {
	p.registered = exports
}

func (p *scriptedInterpreterProvider) NewInterpreterPool() templater_domain.InterpreterPoolPort {
	return &scriptedInterpreterPool{loadErr: p.loadErr}
}

// scriptedInterpreterPool is an interpreter pool whose LoadModules returns loadErr.
type scriptedInterpreterPool struct {
	templater_domain.InterpreterPoolPort

	// loadErr is what LoadModules returns.
	loadErr error
}

func (p *scriptedInterpreterPool) LoadModules(_ context.Context) error {
	return p.loadErr
}

// scriptedLifecycleComponent is a lifecycle component whose OnStart runs onStart.
type scriptedLifecycleComponent struct {
	// onStart runs when the component starts; nil starts cleanly.
	onStart func(ctx context.Context) error

	// name is the component name.
	name string

	// stopped counts calls to OnStop.
	stopped atomic.Int64
}

func (c *scriptedLifecycleComponent) OnStart(ctx context.Context) error {
	if c.onStart == nil {
		return nil
	}
	return c.onStart(ctx)
}

func (c *scriptedLifecycleComponent) OnStop(_ context.Context) error {
	c.stopped.Add(1)
	return nil
}

func (c *scriptedLifecycleComponent) Name() string {
	return c.name
}

// scriptedProbingLifecycleComponent is a lifecycle component that is also a health probe and has
// its own start timeout.
type scriptedProbingLifecycleComponent struct {
	scriptedLifecycleComponent
}

func (*scriptedProbingLifecycleComponent) Check(_ context.Context, _ healthprobe_dto.CheckType) healthprobe_dto.Status {
	return healthprobe_dto.Status{Name: "probing", State: healthprobe_dto.StateHealthy}
}

func (*scriptedProbingLifecycleComponent) StartTimeout() time.Duration {
	return time.Minute
}

// TestConfigureAppliesPublicConfig is not parallel: Setup initialises the process-wide
// logger and shutdown manager.
func TestConfigureAppliesPublicConfig(t *testing.T) {
	baseDir := t.TempDir()
	server := newIsolatedServer(t)

	server.Configure(PublicConfig{
		BaseDir:         baseDir,
		PagesSourceDir:  "views",
		AssetsSourceDir: "static",
		Port:            9123,
		WatchMode:       true,
	})
	require.NoError(t, server.Setup())

	serverConfig := server.container.Load().GetServerConfig()
	assert.Equal(t, "9123", *serverConfig.Network.Port)
	assert.Equal(t, baseDir, *serverConfig.Paths.BaseDir)
	assert.Equal(t, "views", *serverConfig.Paths.PagesSourceDir)
	assert.Equal(t, "static", *serverConfig.Paths.AssetsSourceDir)
	assert.True(t, *serverConfig.Build.WatchMode)
}

func TestConfigureWithEmptyConfigOnlySetsWatchMode(t *testing.T) {
	t.Parallel()

	server := &SSRServer{}
	server.Configure(PublicConfig{})

	assert.Len(t, server.options, 1, "only the watch mode option is added for an empty config")
}

// TestSetup is not parallel: Setup initialises the process-wide logger and shutdown
// manager.
func TestSetup(t *testing.T) {
	t.Run("builds the container", func(t *testing.T) {
		server := newIsolatedServer(t)

		require.NoError(t, server.Setup())

		require.NotNil(t, server.container.Load())
		assert.Equal(t, serverBuilt, server.lifecycleState.Load())
		_, err := server.Start(t.Context(), RunModeProd)
		require.ErrorIs(t, err, ErrServerAlreadyBuilt, "a server that has been set up cannot Start")
	})

	t.Run("reports an invalid provider configuration", func(t *testing.T) {
		server := newIsolatedServer(t, WithDefaultCacheProvider("missing"))

		err := server.Setup()

		require.Error(t, err)
		assert.ErrorContains(t, err, "failed to initialise container")
		assert.Nil(t, server.container.Load())
	})
}

func TestRegisterLifecycle(t *testing.T) {
	t.Parallel()

	server := New()
	component := &scriptedLifecycleComponent{name: "database"}

	server.RegisterLifecycle(nil)
	server.RegisterLifecycle(component)

	require.Len(t, server.lifecycleComponents, 1, "a nil component is ignored")
	assert.Same(t, component, server.lifecycleComponents[0])
}

func TestWithSymbols(t *testing.T) {
	t.Parallel()

	first := reflect.ValueOf(1)
	second := reflect.ValueOf("two")
	third := reflect.ValueOf(3.0)

	server := New()
	server.WithSymbols(SymbolExports{"example.com/empty": {}})
	assert.Nil(t, server.symbols, "packages with no symbols are skipped")

	server.WithSymbols(
		SymbolExports{"example.com/a": {"First": first}},
		SymbolExports{"example.com/a": {"Second": second}, "example.com/b": {"Third": third}},
	)

	require.Len(t, server.symbols, 2)
	assert.Equal(t, first, server.symbols["example.com/a"]["First"])
	assert.Equal(t, second, server.symbols["example.com/a"]["Second"], "symbols for the same package are merged")
	assert.Equal(t, third, server.symbols["example.com/b"]["Third"])
}

// TestGenerate is not parallel: it builds containers that initialise the process-wide
// logger and shutdown manager.
func TestGenerate(t *testing.T) {
	t.Run("runs the build for a generate mode", func(t *testing.T) {
		var builtMode string
		phases := scriptedPhases(&scriptedDaemonService{})
		phases.buildProject = func(_ context.Context, runMode string, _ *bootstrap.Container) error {
			builtMode = runMode
			return nil
		}
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, phases)

		require.NoError(t, server.Generate(t.Context(), GenerateModeManifest))

		assert.Equal(t, GenerateModeManifest, builtMode)
		assert.NotNil(t, server.container.Load())
		assert.Nil(t, server.currentDaemon(), "a generate mode builds no daemon")
	})

	t.Run("returns a build failure", func(t *testing.T) {
		phases := scriptedPhases(&scriptedDaemonService{})
		phases.buildProject = func(context.Context, string, *bootstrap.Container) error { return errScriptedFailure }
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, phases)

		require.ErrorIs(t, server.Generate(t.Context(), GenerateModeAssets), errScriptedFailure)
	})

	t.Run("emits the embedded runtime for a full build", func(t *testing.T) {
		server := newIsolatedServer(t, WithEmbedScope(EmbedSourceOnly))
		replaceBootstrapPhases(server, scriptedPhases(&scriptedDaemonService{}))

		err := server.Generate(t.Context(), GenerateModeAll)

		require.ErrorIs(t, err, bootstrap.ErrEmbedSourceOnlyUnimplemented)
		assert.ErrorContains(t, err, "emitting embedded runtime payload")
	})

	t.Run("full generation writes no native manifest unless native AOT is on", func(t *testing.T) {
		base := t.TempDir()
		server := newIsolatedServer(t, WithBaseDir(base))
		replaceBootstrapPhases(server, scriptedPhases(&scriptedDaemonService{}))

		require.NoError(t, server.Generate(t.Context(), GenerateModeAll))

		assert.NoFileExists(t, filepath.Join(base, "dist", "aot", "manifest.json"))
	})

	t.Run("a requested full generation brackets build and emit with capture", func(t *testing.T) {
		t.Setenv(buildcapture.EnvRequest, "1")
		var calls []string
		extension := &testBuildExtension{record: func(step string) { calls = append(calls, step) }}
		server := newIsolatedServer(t, WithBaseDir(t.TempDir()), bootstrap.WithBuildExtension(func(*bootstrap.Container) buildcapture.Extension { return extension }))
		phases := scriptedPhases(&scriptedDaemonService{})
		phases.buildProject = func(context.Context, string, *bootstrap.Container) error { calls = append(calls, "build"); return nil }
		replaceBootstrapPhases(server, phases)
		require.NoError(t, server.Generate(t.Context(), GenerateModeAll))
		assert.Equal(t, []string{"begin", "build", "emit", "end"}, calls)
	})

	t.Run("native output requires a registered generator extension", func(t *testing.T) {
		t.Setenv("PIKO_NATIVE_AOT", "1")
		server := newIsolatedServer(t, WithBaseDir(t.TempDir()))
		replaceBootstrapPhases(server, scriptedPhases(&scriptedDaemonService{}))
		require.ErrorIs(t, server.Generate(t.Context(), GenerateModeAll), ErrNativeAOTUnavailable)
	})

	t.Run("reports an invalid provider configuration", func(t *testing.T) {
		server := newIsolatedServer(t, WithDefaultCacheProvider("missing"))
		replaceBootstrapPhases(server, scriptedPhases(&scriptedDaemonService{}))

		err := server.Generate(t.Context(), GenerateModeSQL)

		assert.ErrorContains(t, err, "failed during configuration bootstrap")
	})

	t.Run("dev-i requires an interpreter provider", func(t *testing.T) {
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, scriptedPhases(&scriptedDaemonService{}))

		err := server.Generate(t.Context(), RunModeDevInterpreted)

		assert.ErrorContains(t, err, "preparing interpreted dependencies")
	})

	t.Run("dev-i builds a daemon and replaces it on the next build", func(t *testing.T) {
		first := &scriptedDaemonService{handler: http.NotFoundHandler()}
		second := &scriptedDaemonService{}
		daemons := []*scriptedDaemonService{first, second}
		phases := scriptedPhases(nil)
		phases.buildDaemon = func(context.Context, string, *bootstrap.Container, *bootstrap.Dependencies) (daemon_domain.DaemonService, error) {
			next := daemons[0]
			daemons = daemons[1:]
			return next, nil
		}
		server := newIsolatedServer(t, WithDevHotreload(), WithDevWidget())
		replaceBootstrapPhases(server, phases)
		server.WithInterpreterProvider(&scriptedInterpreterProvider{})
		preBuildCalls := 0
		server.PreBuildHook = func() { preBuildCalls++ }

		require.NoError(t, server.Generate(t.Context(), RunModeDevInterpreted))
		assert.Same(t, first, server.currentDaemon())
		assert.NotNil(t, server.GetHandler(), "the handler comes from the built daemon")

		require.NoError(t, server.Generate(t.Context(), RunModeDevInterpreted))
		assert.Same(t, second, server.currentDaemon())
		assert.Equal(t, int64(1), first.stopCalls.Load(), "the previous daemon is stopped before the rebuild")
		assert.Equal(t, 2, preBuildCalls, "the pre-build hook runs before each build, once the previous daemon is gone")
	})

	t.Run("dev-i stops each daemon once when Stop runs between rebuilds", func(t *testing.T) {
		first := &scriptedDaemonService{}
		second := &scriptedDaemonService{}
		daemons := []*scriptedDaemonService{first, second}
		phases := scriptedPhases(nil)
		phases.buildDaemon = func(context.Context, string, *bootstrap.Container, *bootstrap.Dependencies) (daemon_domain.DaemonService, error) {
			next := daemons[0]
			daemons = daemons[1:]
			return next, nil
		}
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, phases)
		server.WithInterpreterProvider(&scriptedInterpreterProvider{})

		require.NoError(t, server.Generate(t.Context(), RunModeDevInterpreted))
		require.NoError(t, server.Stop())
		require.NoError(t, server.Generate(t.Context(), RunModeDevInterpreted))
		require.NoError(t, server.Stop())

		assert.Equal(t, int64(1), first.stopCalls.Load(), "the first daemon is stopped once, not again on rebuild")
		assert.Equal(t, int64(1), second.stopCalls.Load(), "the rebuilt daemon is stopped by the second Stop")
	})

	t.Run("dev-i reports a daemon that fails to build", func(t *testing.T) {
		phases := scriptedPhases(nil)
		phases.buildDaemon = func(context.Context, string, *bootstrap.Container, *bootstrap.Dependencies) (daemon_domain.DaemonService, error) {
			return nil, errScriptedFailure
		}
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, phases)
		server.WithInterpreterProvider(&scriptedInterpreterProvider{})

		err := server.Generate(t.Context(), RunModeDevInterpreted)

		require.ErrorIs(t, err, errScriptedFailure)
		assert.ErrorContains(t, err, "failed to build daemon for dev-i mode")
	})
}

// TestRun is not parallel: Run sets up the process-wide logger, frontend modules and
// shutdown manager.
func TestRun(t *testing.T) {
	t.Run("serves in production until the server closes", func(t *testing.T) {
		daemon := &scriptedDaemonService{runErr: http.ErrServerClosed}
		crashPath := filepath.Join(t.TempDir(), "crash.log")
		component := &scriptedProbingLifecycleComponent{scriptedLifecycleComponent{name: "probing"}}
		server := newIsolatedServer(t,
			WithCrashOutput(crashPath),
			WithCustomFrontendModule("custom", []byte("export const a = 1;")),
			WithProfiling(),
		)
		replaceBootstrapPhases(server, scriptedPhases(daemon))
		server.RegisterLifecycle(component)

		require.NoError(t, server.Run(RunModeProd))

		assert.Equal(t, int64(1), daemon.runProdCalls.Load())
		assert.FileExists(t, crashPath, "the crash output file is opened during startup")

		server.container.Load().OnHealthBound()("127.0.0.1:9090")
		server.container.Load().OnServerBound()("127.0.0.1:8080")

		server.Close()
		assert.Equal(t, int64(1), component.stopped.Load(), "Close runs the lifecycle shutdown hooks")
	})

	t.Run("serves in development and reports an unexpected exit", func(t *testing.T) {
		daemon := &scriptedDaemonService{runErr: errScriptedFailure}
		server := newIsolatedServer(t, WithDevHotreload(), WithDevWidget())
		replaceBootstrapPhases(server, scriptedPhases(daemon))

		require.ErrorIs(t, server.Run(RunModeDev), errScriptedFailure)
		assert.Equal(t, int64(1), daemon.runDevCalls.Load())
	})

	t.Run("reports a daemon that fails to build", func(t *testing.T) {
		phases := scriptedPhases(nil)
		phases.buildDaemon = func(context.Context, string, *bootstrap.Container, *bootstrap.Dependencies) (daemon_domain.DaemonService, error) {
			return nil, errScriptedFailure
		}
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, phases)

		err := server.Run(RunModeProd)

		require.ErrorIs(t, err, errScriptedFailure)
		assert.ErrorContains(t, err, "failed to bootstrap daemon")
	})

	t.Run("reports a lifecycle component that fails to start", func(t *testing.T) {
		component := &scriptedLifecycleComponent{
			name:    "database",
			onStart: func(context.Context) error { return errScriptedFailure },
		}
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, scriptedPhases(&scriptedDaemonService{}))
		server.RegisterLifecycle(component)

		err := server.Run(RunModeProd)

		require.ErrorIs(t, err, errScriptedFailure)
		assert.ErrorContains(t, err, "failed to start lifecycle components")
		assert.Zero(t, component.stopped.Load(), "a component that never started is not stopped by the shutdown hooks")
	})

	t.Run("reports an invalid configuration", func(t *testing.T) {
		server := newIsolatedServer(t, WithDefaultCacheProvider("missing"))
		replaceBootstrapPhases(server, scriptedPhases(&scriptedDaemonService{}))

		assert.ErrorContains(t, server.Run(RunModeProd), "failed during configuration bootstrap")
	})

	t.Run("reports an invalid crash traceback level", func(t *testing.T) {
		server := newIsolatedServer(t, WithCrashTraceback("loudly"))
		replaceBootstrapPhases(server, scriptedPhases(&scriptedDaemonService{}))

		assert.ErrorContains(t, server.Run(RunModeProd), "installing crash output")
	})

	t.Run("dev-i requires an interpreter provider", func(t *testing.T) {
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, scriptedPhases(&scriptedDaemonService{}))

		assert.ErrorContains(t, server.Run(RunModeDevInterpreted), "requires an interpreter provider")
	})

	t.Run("rejects an unknown run mode", func(t *testing.T) {
		daemon := &scriptedDaemonService{}
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, scriptedPhases(daemon))

		assert.ErrorContains(t, server.Run("bogus"), "invalid run mode")
		assert.Zero(t, daemon.runProdCalls.Load()+daemon.runDevCalls.Load())
	})
}

// TestStart_Succeeds is not parallel: Start sets up the process-wide logger, frontend
// modules and shutdown manager.
func TestStart_Succeeds(t *testing.T) {
	daemon := &scriptedDaemonService{handler: http.NotFoundHandler()}
	component := &scriptedLifecycleComponent{name: "cache"}
	server := newIsolatedServer(t)
	replaceBootstrapPhases(server, scriptedPhases(daemon))
	server.RegisterLifecycle(component)

	handler, err := server.Start(t.Context(), RunModeProd)

	require.NoError(t, err)
	assert.NotNil(t, handler)
	drainDelay := server.container.Load().GetServerConfig().HealthProbe.ShutdownDrainDelay
	require.NotNil(t, drainDelay, "Start sets the drain delay")
	assert.Zero(t, *drainDelay, "there is no load balancer to drain in-process")
	assert.Same(t, daemon, server.currentDaemon())

	require.NoError(t, server.Stop())
	assert.Equal(t, int64(1), daemon.stopCalls.Load())
	server.Close()
	assert.Equal(t, int64(1), daemon.stopCalls.Load(), "Close does not stop a daemon Stop has already stopped")
	assert.Equal(t, int64(1), component.stopped.Load())
}

// TestStart_Fails is not parallel for the same reason as TestStart_Succeeds.
func TestStart_Fails(t *testing.T) {
	t.Run("stops the daemon when the initial tasks fail", func(t *testing.T) {
		daemon := &scriptedDaemonService{}
		phases := scriptedPhases(daemon)
		phases.awaitInitialTasks = func(context.Context, *bootstrap.Container) error { return errScriptedFailure }
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, phases)

		handler, err := server.Start(t.Context(), RunModeDev)

		require.ErrorIs(t, err, errScriptedFailure)
		assert.ErrorContains(t, err, "waiting for initial tasks")
		assert.Nil(t, handler)
		assert.Equal(t, int64(1), daemon.stopCalls.Load())
	})

	t.Run("reports a daemon that fails to build", func(t *testing.T) {
		phases := scriptedPhases(nil)
		phases.buildDaemon = func(context.Context, string, *bootstrap.Container, *bootstrap.Dependencies) (daemon_domain.DaemonService, error) {
			return nil, errScriptedFailure
		}
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, phases)

		_, err := server.Start(t.Context(), RunModeProd)

		require.ErrorIs(t, err, errScriptedFailure)
		assert.ErrorContains(t, err, "failed to bootstrap daemon")
	})

	t.Run("reports a lifecycle component that fails to start", func(t *testing.T) {
		component := &scriptedLifecycleComponent{
			name:    "database",
			onStart: func(context.Context) error { return errScriptedFailure },
		}
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, scriptedPhases(&scriptedDaemonService{}))
		server.RegisterLifecycle(component)

		_, err := server.Start(t.Context(), RunModeProd)

		require.ErrorIs(t, err, errScriptedFailure)
		assert.ErrorContains(t, err, "failed to start lifecycle components")
		assert.Zero(t, component.stopped.Load(), "a component that never started is not stopped")

		server.Close()
		assert.Zero(t, component.stopped.Load(), "Close after a failed Start must not stop the component either")
	})

	t.Run("reports an invalid configuration", func(t *testing.T) {
		server := newIsolatedServer(t, WithDefaultCacheProvider("missing"))
		replaceBootstrapPhases(server, scriptedPhases(&scriptedDaemonService{}))

		_, err := server.Start(t.Context(), RunModeProd)

		assert.ErrorContains(t, err, "failed during configuration bootstrap")
	})

	t.Run("stops between steps when the caller gives up", func(t *testing.T) {
		gaveUp := errors.New("embedder gave up")

		steps := []struct {
			arrange func(cancel context.CancelCauseFunc, phases *serverPhases, server *SSRServer)
			name    string
			step    string
		}{
			{
				name: "while the lifecycle components start",
				step: "starting the lifecycle components",
				arrange: func(cancel context.CancelCauseFunc, _ *serverPhases, server *SSRServer) {
					server.RegisterLifecycle(&scriptedLifecycleComponent{
						name:    "slow",
						onStart: func(context.Context) error { cancel(gaveUp); return nil },
					})
				},
			},
			{
				name: "while the daemon is built",
				step: "building the daemon",
				arrange: func(cancel context.CancelCauseFunc, phases *serverPhases, _ *SSRServer) {
					build := phases.buildDaemon
					phases.buildDaemon = func(ctx context.Context, runMode string, container *bootstrap.Container, deps *bootstrap.Dependencies) (daemon_domain.DaemonService, error) {
						cancel(gaveUp)
						return build(ctx, runMode, container, deps)
					}
				},
			},
		}

		for _, step := range steps {
			t.Run(step.name, func(t *testing.T) {
				daemon := &scriptedDaemonService{}
				phases := scriptedPhases(daemon)
				server := newIsolatedServer(t)
				ctx, cancel := context.WithCancelCause(t.Context())
				t.Cleanup(func() { cancel(nil) })
				step.arrange(cancel, &phases, server)
				replaceBootstrapPhases(server, phases)

				_, err := server.Start(ctx, RunModeProd)

				require.ErrorIs(t, err, gaveUp)
				assert.ErrorContains(t, err, step.step)
			})
		}
	})
}

// TestStart_CloseEndsAStartInProgress is not parallel for the same reason as
// TestStart_Succeeds.
func TestStart_CloseEndsAStartInProgress(t *testing.T) {
	daemon := &scriptedDaemonService{}
	waiting := make(chan struct{})
	var waitEnded atomic.Bool
	phases := scriptedPhases(daemon)
	phases.awaitInitialTasks = func(ctx context.Context, _ *bootstrap.Container) error {
		close(waiting)
		<-ctx.Done()
		waitEnded.Store(true)
		return context.Cause(ctx)
	}
	server := newIsolatedServer(t)
	replaceBootstrapPhases(server, phases)

	startErr := make(chan error, 1)
	go func() {
		_, err := server.Start(t.Context(), RunModeProd)
		startErr <- err
	}()
	waitForChannel(t, waiting)

	server.Close()

	assert.True(t, waitEnded.Load(), "Close waits for the Start it ended")
	require.ErrorIs(t, receiveError(t, startErr), errServerClosing, "Start reports that Close ended it")
	assert.Equal(t, int64(1), daemon.stopCalls.Load(), "the daemon the ended Start built is stopped once")
}

// TestStart_OneServerPerProcess is not parallel for the same reason as
// TestStart_Succeeds.
func TestStart_OneServerPerProcess(t *testing.T) {
	first := newIsolatedServer(t)
	replaceBootstrapPhases(first, scriptedPhases(&scriptedDaemonService{}))
	_, err := first.Start(t.Context(), RunModeProd)
	require.NoError(t, err)

	second := New(WithBaseDir(t.TempDir()), WithStartupBanner(false))
	replaceBootstrapPhases(second, scriptedPhases(&scriptedDaemonService{}))
	_, err = second.Start(t.Context(), RunModeProd)
	require.ErrorIs(t, err, ErrServerAlreadyStarted)
	assert.ErrorContains(t, err, "another server in this process")
	assert.Nil(t, second.container.Load(), "the refused server must not touch process-wide state")
	second.Close()
	assert.Same(t, first, processStartOwner.Load(), "closing the refused server must leave the owner")

	_, err = second.Start(t.Context(), RunModeProd)
	require.ErrorIs(t, err, ErrServerClosed, "a refused server is closed for good")

	first.Close()

	third := newIsolatedServer(t)
	replaceBootstrapPhases(third, scriptedPhases(&scriptedDaemonService{}))
	_, err = third.Start(t.Context(), RunModeProd)
	require.NoError(t, err, "Close frees the process for another server")
}

// TestRetireRelease is not parallel: it builds containers that initialise the
// process-wide logger and shutdown manager.
func TestRetireRelease(t *testing.T) {
	t.Run("retires a release from a fresh server", func(t *testing.T) {
		server := newIsolatedServer(t)

		require.NoError(t, server.RetireRelease(t.Context(), "release-1"))
		assert.NotNil(t, server.container.Load())
	})

	t.Run("reports an invalid configuration", func(t *testing.T) {
		server := newIsolatedServer(t, WithDefaultCacheProvider("missing"))

		err := server.RetireRelease(t.Context(), "release-1")

		assert.ErrorContains(t, err, "initialising container to retire release")
	})
}

// TestHeadlessAndTestingInitialisation is not parallel: both set up process-wide
// services.
func TestHeadlessAndTestingInitialisation(t *testing.T) {
	shutdown.Reset()
	t.Cleanup(func() {
		shutdown.Cleanup(context.Background(), stopTimeout)
		shutdown.Reset()
	})

	container, err := RunHeadless(WithBaseDir(t.TempDir()))
	require.NoError(t, err)
	assert.NotNil(t, container)

	_, err = RunHeadless(WithDefaultCacheProvider("missing"))
	assert.Error(t, err, "an invalid provider configuration is reported")

	testingContainer := InitialiseForTesting()
	require.NotNil(t, testingContainer)
	emailService, err := testingContainer.GetEmailService()
	require.NoError(t, err)
	assert.NotNil(t, emailService, "the testing container has a mock email service")
}

// newIsolatedServer returns a server rooted in a temporary directory with the startup
// banner off. It resets the process-wide shutdown manager first and closes the server
// when the test ends.
//
// Takes opts (...Option) which are added after the defaults.
//
// Returns *SSRServer which is ready for Setup, Generate, Run or Start.
func newIsolatedServer(t *testing.T, opts ...Option) *SSRServer {
	t.Helper()

	shutdown.Reset()
	server := New(append([]Option{WithBaseDir(t.TempDir()), WithStartupBanner(false)}, opts...)...)
	t.Cleanup(server.Close)
	return server
}

// replaceBootstrapPhases gives server its own bootstrap phases in place of the defaults.
//
// Takes server (*SSRServer) which receives the phases.
// Takes phases (serverPhases) which are the phases to use.
func replaceBootstrapPhases(server *SSRServer, phases serverPhases) {
	server.phases = &phases
}

// newServerWithDaemon returns a server that already holds daemon, as after Run, Start
// or Generate in dev-i mode.
//
// Takes daemon (daemon_domain.DaemonService) which is the daemon the server holds.
//
// Returns *SSRServer which holds daemon.
func newServerWithDaemon(daemon daemon_domain.DaemonService) *SSRServer {
	server := &SSRServer{}
	server.daemon.Store(newDaemonHandle(daemon))
	return server
}

// serverWithContainer returns a server that already holds container, as after Setup.
//
// Takes container (*bootstrap.Container) which is the container the server holds.
//
// Returns *SSRServer which holds container.
func serverWithContainer(container *bootstrap.Container) *SSRServer {
	server := &SSRServer{}
	server.container.Store(container)
	return server
}

// scriptedPhases returns bootstrap phases that build daemon, report the initial tasks and
// builds as finished, and do not wait for a shutdown signal.
//
// Takes daemon (daemon_domain.DaemonService) which is the daemon every build returns.
//
// Returns serverPhases which never assemble a real daemon.
func scriptedPhases(daemon daemon_domain.DaemonService) serverPhases {
	return serverPhases{
		buildDaemon: func(context.Context, string, *bootstrap.Container, *bootstrap.Dependencies) (daemon_domain.DaemonService, error) {
			return daemon, nil
		},
		awaitInitialTasks: func(context.Context, *bootstrap.Container) error { return nil },
		buildProject:      func(context.Context, string, *bootstrap.Container) error { return nil },
		listenForShutdown: func() {},
	}
}

// causeReportingMonitoring is a monitoring service whose DiagnosticSnapshot reports the
// cause of an ended context. Only DiagnosticSnapshot is implemented; the embedded
// interface is nil.
type causeReportingMonitoring struct {
	monitoring_domain.MonitoringService
}

func (*causeReportingMonitoring) DiagnosticSnapshot(ctx context.Context, request DiagnosticRequest) (DiagnosticSnapshot, error) {
	if ctx.Err() != nil {
		return DiagnosticSnapshot{TraceID: request.TraceID}, context.Cause(ctx)
	}
	return DiagnosticSnapshot{TraceID: request.TraceID}, nil
}

func TestDiagnosticSnapshot(t *testing.T) {
	t.Parallel()

	t.Run("reports monitoring as unavailable before a container is built", func(t *testing.T) {
		t.Parallel()

		_, err := New().DiagnosticSnapshot(t.Context(), DiagnosticRequest{})

		require.ErrorIs(t, err, ErrMonitoringUnavailable)
	})

	t.Run("reports monitoring as unavailable when it is not enabled", func(t *testing.T) {
		t.Parallel()

		server := serverWithContainer(bootstrap.NewContainer())

		_, err := server.DiagnosticSnapshot(t.Context(), DiagnosticRequest{})

		require.ErrorIs(t, err, ErrMonitoringUnavailable)
	})

	t.Run("collects a snapshot when monitoring is enabled", func(t *testing.T) {
		t.Parallel()

		container := bootstrap.NewContainer()
		container.SetMonitoringService(&monitoring_domain.Service{})
		server := serverWithContainer(container)

		snapshot, err := server.DiagnosticSnapshot(t.Context(), DiagnosticRequest{TraceID: "trace-1"})

		require.NoError(t, err)
		assert.Equal(t, "trace-1", snapshot.TraceID)
		assert.Equal(t, monitoring_domain.DefaultDiagnosticLimit, snapshot.Limit)
	})

	t.Run("passes the context through so its cause is returned", func(t *testing.T) {
		t.Parallel()

		container := bootstrap.NewContainer()
		container.SetMonitoringService(&causeReportingMonitoring{})
		server := serverWithContainer(container)
		ctx, cancel := context.WithCancelCause(t.Context())
		gaveUp := errors.New("caller gave up")
		cancel(gaveUp)

		_, err := server.DiagnosticSnapshot(ctx, DiagnosticRequest{})

		require.ErrorIs(t, err, gaveUp)
	})
}

// TestClose_RefusedServerLeavesTheOwnerServing is not parallel for the same reason as
// TestStart_Succeeds. A server refused because another owns the process must not run the
// owner's cleanup or stop the owner's daemon when it is closed.
func TestClose_RefusedServerLeavesTheOwnerServing(t *testing.T) {
	ownerDaemon := &scriptedDaemonService{}
	recorder := &callRecorder{}
	owner := newIsolatedServer(t)
	replaceBootstrapPhases(owner, scriptedPhases(ownerDaemon))
	owner.RegisterLifecycle(&recordingLifecycleComponent{name: "owner-cache", recorder: recorder})
	_, err := owner.Start(t.Context(), RunModeProd)
	require.NoError(t, err)
	hooksBefore := shutdown.Count()

	refused := New(WithBaseDir(t.TempDir()), WithStartupBanner(false))
	_, err = refused.Start(t.Context(), RunModeProd)
	require.ErrorIs(t, err, ErrServerAlreadyStarted)
	refused.Close()
	require.NoError(t, refused.Shutdown(t.Context()))

	assert.Empty(t, recorder.snapshot(), "the owner's lifecycle components must keep running")
	assert.Equal(t, hooksBefore, shutdown.Count(), "the owner's shutdown hooks must stay registered")
	assert.Zero(t, ownerDaemon.stopCalls.Load(), "the owner's daemon must keep running")
	assert.Same(t, owner, processStartOwner.Load())
}

// countingInterpreterProvider is an interpreter provider that counts the pools it builds.
// Nothing else is implemented; the embedded interface is nil.
type countingInterpreterProvider struct {
	templater_domain.InterpreterProviderPort

	// pools counts calls to NewInterpreterPool.
	pools atomic.Int64
}

// NewInterpreterPool counts the call and builds a pool that loads cleanly.
//
// Returns templater_domain.InterpreterPoolPort which loads no modules.
func (p *countingInterpreterProvider) NewInterpreterPool() templater_domain.InterpreterPoolPort {
	p.pools.Add(1)
	return &scriptedInterpreterPool{}
}

// TestStart_RefusedStartBuildsNothing is not parallel for the same reason as
// TestStart_Succeeds. The process is claimed before the dependencies are built, so a
// refused Start never builds an interpreter pool or a container.
func TestStart_RefusedStartBuildsNothing(t *testing.T) {
	owner := newIsolatedServer(t)
	replaceBootstrapPhases(owner, scriptedPhases(&scriptedDaemonService{}))
	_, err := owner.Start(t.Context(), RunModeProd)
	require.NoError(t, err)

	provider := &countingInterpreterProvider{}
	refused := New()
	refused.WithInterpreterProvider(provider)

	_, err = refused.Start(t.Context(), RunModeDevInterpreted)

	require.ErrorIs(t, err, ErrServerAlreadyStarted)
	assert.Zero(t, provider.pools.Load(), "a refused Start must not build its dependencies")
	assert.Nil(t, refused.container.Load())
	assert.False(t, refused.touchedGlobals.Load())
	assert.Equal(t, serverClosed, refused.lifecycleState.Load())
}

// TestStart_SucceedsAfterTheOwnerShutsDown is not parallel for the same reason as
// TestStart_Succeeds.
func TestStart_SucceedsAfterTheOwnerShutsDown(t *testing.T) {
	first := newIsolatedServer(t)
	replaceBootstrapPhases(first, scriptedPhases(&scriptedDaemonService{}))
	_, err := first.Start(t.Context(), RunModeProd)
	require.NoError(t, err)

	require.NoError(t, first.Shutdown(t.Context()))
	assert.Nil(t, processStartOwner.Load(), "Shutdown frees the process")

	second := newIsolatedServer(t)
	replaceBootstrapPhases(second, scriptedPhases(&scriptedDaemonService{}))
	_, err = second.Start(t.Context(), RunModeProd)
	require.NoError(t, err, "a new server may Start once the owner has shut down")
}

// TestStart_AfterTeardownReturnsErrServerClosed is not parallel for the same reason as
// TestStart_Succeeds.
func TestStart_AfterTeardownReturnsErrServerClosed(t *testing.T) {
	t.Run("Close on an idle server", func(t *testing.T) {
		server := New()
		server.Close()

		_, err := server.Start(t.Context(), RunModeProd)

		require.ErrorIs(t, err, ErrServerClosed)
	})

	t.Run("Shutdown on a started server", func(t *testing.T) {
		server := newIsolatedServer(t)
		replaceBootstrapPhases(server, scriptedPhases(&scriptedDaemonService{}))
		_, err := server.Start(t.Context(), RunModeProd)
		require.NoError(t, err)
		require.NoError(t, server.Shutdown(t.Context()))

		_, err = server.Start(t.Context(), RunModeProd)

		require.ErrorIs(t, err, ErrServerClosed)
	})
}

// TestStart_FailureBeforePrepareReleasesTheProcess is not parallel for the same reason
// as TestStart_Succeeds. A Start that fails before it touches process-wide state frees the
// process at once, so another server may Start without a Close.
func TestStart_FailureBeforePrepareReleasesTheProcess(t *testing.T) {
	shutdown.Reset()
	failed := New()

	_, err := failed.Start(t.Context(), RunModeDevInterpreted)

	require.ErrorContains(t, err, "requires an interpreter provider")
	assert.Nil(t, processStartOwner.Load())
	assert.False(t, failed.touchedGlobals.Load())

	next := newIsolatedServer(t)
	replaceBootstrapPhases(next, scriptedPhases(&scriptedDaemonService{}))
	_, err = next.Start(t.Context(), RunModeProd)
	require.NoError(t, err)
}

// TestEmbeddedReadersRunConcurrentlyWithStart is not parallel for the same reason as
// TestStart_Succeeds. Run it with -race: the readers an embedder calls from other
// goroutines must not race Start building the container.
func TestEmbeddedReadersRunConcurrentlyWithStart(t *testing.T) {
	server := newIsolatedServer(t, WithMonitoring())
	replaceBootstrapPhases(server, scriptedPhases(&scriptedDaemonService{}))

	started := make(chan error, 1)
	go func() {
		_, err := server.Start(t.Context(), RunModeProd)
		started <- err
	}()

	var embedder EmbeddedServer = server
	for {
		_, snapshotErr := embedder.DiagnosticSnapshot(t.Context(), DiagnosticRequest{})
		if snapshotErr != nil {
			require.ErrorIs(t, snapshotErr, ErrMonitoringUnavailable)
		}
		_ = embedder.ProfilingURL()
		_ = embedder.BuildInfo()
		select {
		case err := <-started:
			require.NoError(t, err)
			_, err = embedder.DiagnosticSnapshot(t.Context(), DiagnosticRequest{})
			require.NoError(t, err, "monitoring is available once Start has built the container")
			return
		default:
		}
	}
}

// contextBoundDaemon is a DaemonService whose Stop blocks until its context ends or
// release is closed.
type contextBoundDaemon struct {
	// release is closed by the test to let Stop return.
	release chan struct{}

	stubDaemonService
}

// Stop waits for release or for ctx to end.
//
// Returns error which is the context cause when ctx ended first.
func (d *contextBoundDaemon) Stop(ctx context.Context) error {
	d.stopCalls.Add(1)
	select {
	case <-d.release:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// TestShutdown_RespectsItsDeadline is not parallel for the same reason as
// TestStart_Succeeds.
func TestShutdown_RespectsItsDeadline(t *testing.T) {
	daemon := &contextBoundDaemon{release: make(chan struct{})}
	server := newIsolatedServer(t)
	replaceBootstrapPhases(server, scriptedPhases(daemon))
	_, err := server.Start(t.Context(), RunModeProd)
	require.NoError(t, err)

	deadline := errors.New("host deadline")
	ctx, cancel := context.WithTimeoutCause(t.Context(), 50*time.Millisecond, deadline)
	defer cancel()
	began := time.Now()

	err = server.Shutdown(ctx)

	require.ErrorIs(t, err, ErrShutdownIncomplete)
	require.ErrorIs(t, err, deadline)
	assert.Less(t, time.Since(began), stopTimeout, "Shutdown must not outlast its deadline")
	assert.Same(t, server, processStartOwner.Load(), "an incomplete Shutdown keeps the process")

	require.NoError(t, server.Shutdown(t.Context()), "a later Shutdown finishes the teardown")
	assert.Equal(t, int64(1), daemon.stopCalls.Load(), "the daemon stop is not repeated")
	assert.Nil(t, processStartOwner.Load())
}

// TestShutdown_GatesAndDrains is not parallel for the same reason as TestStart_Succeeds.
// Shutdown must refuse new requests at once and wait for the admitted one before it
// stops the daemon.
func TestShutdown_GatesAndDrains(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var requests atomic.Int64
	gate := daemon_domain.NewInProcessGate(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Only the first request is held; a probe admitted before Shutdown closed the gate
		// answers at once, so the probe loop below keeps going until it sees the refusal.
		if requests.Add(1) > 1 {
			w.WriteHeader(http.StatusOK)
			return
		}
		close(entered)
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	daemon := &scriptedDaemonService{handler: gate}
	server := newIsolatedServer(t)
	replaceBootstrapPhases(server, scriptedPhases(daemon))
	handler, err := server.Start(t.Context(), RunModeProd)
	require.NoError(t, err)

	admitted := make(chan int, 1)
	go func() {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
		admitted <- recorder.Code
	}()
	waitForChannel(t, entered)

	shutdownErr := make(chan error, 1)
	go func() { shutdownErr <- server.Shutdown(t.Context()) }()

	require.Eventually(t, func() bool {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
		return recorder.Code == http.StatusServiceUnavailable && recorder.Header().Get("Retry-After") == "0"
	}, 5*time.Second, time.Millisecond, "a request after Shutdown began must be refused")
	select {
	case err := <-shutdownErr:
		t.Fatalf("Shutdown returned while a request was in flight: %v", err)
	default:
	}
	assert.Zero(t, daemon.stopCalls.Load(), "the daemon must not stop under an in-flight request")

	close(release)
	assert.Equal(t, http.StatusNoContent, <-admitted, "the admitted request completes")
	require.NoError(t, receiveError(t, shutdownErr))
	assert.Equal(t, int64(1), daemon.stopCalls.Load())
}

// TestShutdown_ConcurrentCallsAreIdempotent is not parallel for the same reason as
// TestStart_Succeeds.
func TestShutdown_ConcurrentCallsAreIdempotent(t *testing.T) {
	daemon := &scriptedDaemonService{}
	recorder := &callRecorder{}
	server := newIsolatedServer(t)
	replaceBootstrapPhases(server, scriptedPhases(daemon))
	server.RegisterLifecycle(&recordingLifecycleComponent{name: "cache", recorder: recorder})
	_, err := server.Start(t.Context(), RunModeProd)
	require.NoError(t, err)

	const callers = 8
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for index := range callers {
		wg.Go(func() { errs[index] = server.Shutdown(t.Context()) })
	}
	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}
	require.NoError(t, server.Shutdown(t.Context()), "a Shutdown after the teardown is a no-op")
	server.Close()
	assert.Equal(t, int64(1), daemon.stopCalls.Load(), "the daemon is stopped once")
	assert.Equal(t, []string{"cache"}, recorder.snapshot(), "the cleanup runs once")
	assert.Nil(t, processStartOwner.Load())
}

// TestEmbeddedIdentity checks the profiling and build readers on a server that has not
// been built, and the profiling URL's shape.
func TestEmbeddedIdentity(t *testing.T) {
	t.Parallel()

	server := New()

	assert.Empty(t, server.ProfilingAddress())
	assert.Empty(t, server.ProfilingURL())
	assert.Equal(t, BuildInfo{Release: "", PikoVersion: Version}, server.BuildInfo())
	assert.Equal(t, "http://127.0.0.1:6060/_piko/debug/pprof/", profilingURLFor("127.0.0.1:6060"))

	built := serverWithContainer(bootstrap.NewContainer(WithReleaseID("release-7")))
	info := built.BuildInfo()
	assert.Equal(t, "release-7", info.Release)
	assert.Equal(t, Version, info.PikoVersion)
	require.NotEmpty(t, info.FrameworkAssets)
	require.NotEmpty(t, info.CoreVariant)
	for _, asset := range info.FrameworkAssets {
		require.NotEmpty(t, asset.ServedURL)
		require.Contains(t, asset.ImmutableURL, "/_piko/dist/")
		require.NotEqual(t, asset.ServedURL, asset.ImmutableURL, "the immutable URL carries the runtime version")
		require.Contains(t, asset.Integrity, "sha384-")
	}
	info.FrameworkAssets[0].Variant = "edited"
	require.NotEqual(t, "edited", built.BuildInfo().FrameworkAssets[0].Variant)
}

// The scripted build does not start background workers.
type testBuildExtension struct {
	buildcapture.Extension
	record func(string)
}

func (e *testBuildExtension) BeginGeneration(ctx context.Context) (context.Context, func()) {
	e.record("begin")
	return ctx, func() { e.record("end") }
}

func (e *testBuildExtension) AfterEmit(context.Context) error { e.record("emit"); return nil }
