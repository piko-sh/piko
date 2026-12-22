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
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"reflect"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/bootstrap/embedregistry"
	"piko.sh/piko/internal/buildcapture"
	"piko.sh/piko/internal/component/component_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/config/config_domain"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/email/email_dto"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/logger/logger_dto"
	"piko.sh/piko/internal/monitoring/monitoring_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/piko/internal/seo/seo_domain"
	"piko.sh/piko/internal/seo/seo_dto"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/wdk/email/email_provider_mock"
	"piko.sh/piko/wdk/goroutine"
	"piko.sh/piko/wdk/logger"
	"piko.sh/safedisk"
)

const (
	// RunModeDev is the development mode with hot reloading.
	RunModeDev = "dev"

	// RunModeDevInterpreted is the run mode for development with interpreted code.
	RunModeDevInterpreted = "dev-i"

	// RunModeProd is the production run mode for the SSR server.
	RunModeProd = "prod"

	// dirPermOwnerRWX is the file permission for directories (rwxr-x---).
	dirPermOwnerRWX = 0750

	// envDwarfLineDirectives names the environment variable that turns on compiler-honoured
	// //line directives in generated code, so debuggers can set breakpoints in .pk files.
	envDwarfLineDirectives = "PIKO_DWARF_LINE_DIRECTIVES"

	// envSchemasCompatibility names the variable that selects the schema compatibility mode.
	envSchemasCompatibility = "PIKO_SCHEMAS_COMPATIBILITY"

	// envSchemasCompatibilityOverride names the variable a piko CLI flag sets to choose the
	// schema compatibility mode for one invocation. It wins over every option.
	envSchemasCompatibilityOverride = "PIKO_SCHEMAS_COMPATIBILITY_OVERRIDE"

	// envTypeCacheCompression names the variable that turns type cache compression on or
	// off.
	envTypeCacheCompression = "PIKO_TYPE_CACHE_COMPRESSION"

	// envAnnotationCacheCompression names the variable that turns annotation cache
	// compression on or off.
	envAnnotationCacheCompression = "PIKO_ANNOTATION_CACHE_COMPRESSION"

	// envAnnotationCacheMaxStringBytes names the variable that limits one string in a
	// persisted annotation cache entry.
	envAnnotationCacheMaxStringBytes = "PIKO_ANNOTATION_CACHE_MAX_STRING_BYTES"

	// envAnnotationCacheMaxDepth names the variable that limits the nesting depth of a
	// persisted annotation cache entry.
	envAnnotationCacheMaxDepth = "PIKO_ANNOTATION_CACHE_MAX_DEPTH"

	// envPort names the environment variable that supplies the HTTP port unless WithPort
	// overrides it.
	envPort = "PIKO_PORT"

	// envHealthProbePort names the environment variable for the default health probe port.
	envHealthProbePort = "PIKO_HEALTH_PROBE_PORT"

	// maxPort is the highest TCP port number.
	maxPort = 65535

	// defaultComponentStartTimeout is the maximum time allowed for a lifecycle component to
	// start before the start is considered failed.
	defaultComponentStartTimeout = 30 * time.Second

	// serverIdle is the lifecycle state of a server that Setup, Generate, Run and Start
	// have not touched yet.
	serverIdle int32 = 0

	// serverBuilt is the lifecycle state of a server that Setup, Generate, RetireRelease
	// or Run has built a container for. Start is refused from here on.
	serverBuilt int32 = 1

	// serverStarted is the lifecycle state of a server that Start has been called on,
	// whether that Start succeeded or not. Every other entry point is refused from here on.
	serverStarted int32 = 2

	// serverClosed is the lifecycle state of a server that can never start: Close or
	// Shutdown has been called on it, or its Start was refused because another server owns
	// the process. Start returns ErrServerClosed from here on.
	serverClosed int32 = 3

	// stopTimeout bounds closing or stopping the SSR server, the daemon stop that Close
	// performs for a server that Start brought up, and stopping the previous daemon during
	// a dev-i rebuild.
	stopTimeout = 10 * time.Second

	// GenerateModeManifest is the generation mode for manifest output.
	GenerateModeManifest = bootstrap.GenerateModeManifest

	// GenerateModeAll generates all build outputs including SQL, manifest, and assets.
	GenerateModeAll = bootstrap.GenerateModeAll

	// GenerateModeSQL runs the querier code generator against registered databases.
	GenerateModeSQL = bootstrap.GenerateModeSQL

	// GenerateModeSchemas generates only the Go packages defined by Periwinkle schemas.
	GenerateModeSchemas = bootstrap.GenerateModeSchemas

	// GenerateModeAssets runs annotation to discover template-derived asset requirements,
	// then builds static assets. Code emission is skipped.
	GenerateModeAssets = bootstrap.GenerateModeAssets

	// LevelDebug is the debug log level for detailed diagnostic information.
	LevelDebug = slog.LevelDebug

	// LevelInfo is the info logging level from the standard slog package.
	LevelInfo = slog.LevelInfo

	// LevelWarn is the warning log level for conditions that may need attention.
	LevelWarn = slog.LevelWarn

	// LevelError is the error severity level for log messages.
	LevelError = slog.LevelError
)

var (
	// Version holds the current version of Piko. This can be overridden at build time using:
	// go build -ldflags "-X piko.sh/piko.Version=1.0.0".
	Version = "0.1.0-alpha"

	// log is the package-level logger for the piko package.
	log = logger_domain.GetLogger("piko")

	// errInvalidEnvironmentValue is returned when a consulted environment variable holds a
	// value that cannot be parsed.
	errInvalidEnvironmentValue = errors.New("invalid environment variable value")

	// coreRuntimeBuilds maps each run mode to the core runtime build the server sends.
	//
	// Production sends the minified build, so the development checks and warnings never run
	// there. A mode not listed sends the unminified build.
	coreRuntimeBuilds = map[string]daemon_frontend.CoreRuntimeBuild{
		RunModeProd: daemon_frontend.CoreRuntimeBuildProduction,
	}
	// ErrServerAlreadyStarted is returned when Start is called on a server that Start has
	// already been called on, or while another server in the same process is started, and
	// when Setup, Generate, Run or RetireRelease is called on a server that Start has been
	// called on.
	ErrServerAlreadyStarted = errors.New("piko: server already started")

	// ErrServerAlreadyBuilt is returned when Start is called on a server that Setup,
	// Generate, Run or RetireRelease has already built.
	ErrServerAlreadyBuilt = errors.New("piko: server already built")

	// ErrMonitoringUnavailable reports that application monitoring is not enabled, so no
	// diagnostic snapshot can be collected. Enable it with WithMonitoring.
	ErrMonitoringUnavailable = monitoring_domain.ErrDiagnosticsUnavailable

	// ErrNativeAOTUnavailable means the generator requested native outputs without a producer.
	ErrNativeAOTUnavailable = errors.New("piko: native AOT output requested; add aotgen.Option() to cmd/generator")

	// ErrServerClosed is returned when Start is called on a server that Close or Shutdown
	// has been called on, or whose earlier Start was refused because another server owned
	// the process.
	ErrServerClosed = errors.New("piko: server closed")

	// ErrShutdownIncomplete is returned, joined with the context's cause, when Shutdown's
	// context ends before the teardown finished. The server keeps the process, so call
	// Shutdown or Close again to finish it.
	ErrShutdownIncomplete = errors.New("piko: shutdown incomplete")

	// errServerShuttingDown is the cause given to an in-flight Start that Shutdown ends.
	errServerShuttingDown = errors.New("piko: server is shutting down")

	// errDrainTimeout is the cause of the context that bounds Close's wait for in-flight
	// in-process requests.
	errDrainTimeout = fmt.Errorf("piko: waiting for in-process requests exceeded %s", stopTimeout)

	// errServerClosing is the cause given to an in-flight Start that Close ends.
	errServerClosing = errors.New("piko: server is closing")

	// errServerStopping is the cause given to an in-flight Start that Stop ends.
	errServerStopping = errors.New("piko: server is stopping")

	// errStartReturned is the cause that ends Start's own context once Start returns.
	errStartReturned = errors.New("piko: Start returned")

	// errStopTimeout is the cause of the context that bounds stopping the daemon.
	errStopTimeout = fmt.Errorf("piko: stopping the daemon exceeded %s", stopTimeout)

	// errCloseTimeout is the cause of the context that bounds Close's cleanup.
	errCloseTimeout = fmt.Errorf("piko: Close cleanup exceeded %s", stopTimeout)

	// processStartOwner is the server that Start has claimed this process for, or nil.
	// piko keeps process-wide state, so only one server may be started at a time.
	processStartOwner atomic.Pointer[SSRServer]

	// WithComponents registers external PKC components with the Piko framework, letting
	// third-party component libraries provide components that can be used in templates.
	//
	// Components registered via WithComponents are validated at startup:
	//   - Tag names must contain a hyphen (e.g., "my-button", not "button")
	//   - Tag names must not shadow HTML elements (e.g., "div", "span")
	//   - Tag names must not use reserved prefixes (piko:, pml-)
	//   - Duplicate tag names result in a startup error
	//
	// Takes components (...ComponentDefinition) which specifies the external components to
	// register.
	//
	// Returns Option which configures the container with the external components.
	//
	// Example: server := piko.New(
	//
	// 	piko.WithComponents(
	// 	    piko.ComponentDefinition{
	// 	        TagName:    "my-button",
	// 	        ModulePath: "github.com/myorg/piko-components",
	// 	    },
	// 	    piko.ComponentDefinition{
	// 	        TagName:    "my-card",
	// 	        ModulePath: "github.com/myorg/piko-components",
	// 	    },
	// 	),
	//
	// )
	WithComponents = bootstrap.WithComponents

	// WithSEO provides the SEO configuration for sitemap and robots.txt generation. SEO is
	// only active when this option is provided with an enabled configuration and a non-empty
	// sitemap hostname.
	WithSEO = bootstrap.WithSEO

	// WithSitemapURLProvider registers a build-time, in-process provider of additional
	// sitemap URLs for dynamic routes whose slugs come from application data rather than
	// content collections (which are expanded automatically). Requires WithSEO.
	WithSitemapURLProvider = bootstrap.WithSitemapURLProvider

	// WithRouteSource registers a composable build-time RouteSource for a bound page.
	//
	// The RouteSource enumerates the concrete URLs for a page bound to it with the
	// p-route-source directive, expanding param values against the page's real route pattern
	// so localised paths and hreflang are correct. Prefer it over WithSitemapURLProvider for
	// dynamic pages templated over a Go registry (e.g. location-specific service pages).
	// Requires WithSEO.
	WithRouteSource = bootstrap.WithRouteSource

	// WithAssets provides the asset configuration including image/video profiles, screen
	// breakpoints, and default densities for responsive images. These settings are used at
	// compile time for static asset analysis.
	WithAssets = bootstrap.WithAssets

	// WithWebsiteConfig provides the website configuration programmatically, replacing the
	// file-based config.json loading entirely. When set, the config.json file is not read.
	//
	// Use it for programmatic server setup where the website settings are defined in Go code
	// rather than a JSON file.
	WithWebsiteConfig = bootstrap.WithWebsiteConfig

	// WithStandardLoader causes the type inspector to use the standard
	// golang.org/x/tools/go/packages.Load instead of the faster quickpackages loader.
	//
	// This is slower but always stable, since it is maintained by the Go team. Useful as a
	// fallback when quickpackages encounters issues with specific dependency configurations
	// (e.g. complex CGo setups).
	WithStandardLoader = bootstrap.WithStandardLoader
)

// SymbolExports is a type alias for registering exported symbols with the template
// interpreter. It maps package names to symbol names to their values, and is compatible
// with SymbolExports from the interpreter provider.
type SymbolExports = templater_domain.SymbolExports

// PublicConfig defines the set of configurable options that can be set programmatically
// when embedding the Piko server.
type PublicConfig struct {
	// BaseDir is the base directory path for server files; empty uses the default.
	BaseDir string

	// AssetsSourceDir is the path to the folder that holds static assets.
	AssetsSourceDir string

	// PagesSourceDir is the path to the folder containing page templates.
	PagesSourceDir string

	// Port specifies the TCP port number; 0 uses the default from the config.
	Port int

	// WatchMode enables automatic rebuilding when source files change.
	WatchMode bool
}

// SSRServer is the main struct for working with the Piko framework.
type SSRServer struct {
	// interpreterProvider supplies the interpreter pool for dev-i mode.
	interpreterProvider templater_domain.InterpreterProviderPort

	// AppRouter is the HTTP router for web requests.
	AppRouter *chi.Mux

	// symbols holds optional interpreter exports for registration.
	symbols templater_domain.SymbolExports

	// PreBuildHook is called after the previous daemon is stopped and caches are
	// invalidated, but before the new daemon starts building. This allows tests to reset spy
	// statistics in a race-free window.
	PreBuildHook func()

	// phases holds the bootstrap steps this server runs in place of piko's own; nil, or a
	// nil field, means piko's own step. Only tests set it.
	phases *serverPhases

	// inFlightStart describes the Start that is running, or nil. Guarded by startMutex.
	inFlightStart *startRun

	// requestGate is the gate in front of the handler Start returned, or nil until Start
	// has returned one. Guarded by startMutex.
	requestGate daemon_domain.InProcessGate

	// container holds the dependency injection container once Setup, Generate, Run,
	// RetireRelease or Start has built it. It is atomic because DiagnosticSnapshot,
	// ProfilingURL and the health handlers may read it from other goroutines while Start
	// is building it.
	container atomic.Pointer[bootstrap.Container]

	// teardownSlot is a one-slot semaphore that serialises Close and Shutdown, so a
	// waiting Shutdown can give up when its context ends. Created by teardownOnce.
	teardownSlot chan struct{}

	// teardown records which steps of tearing down a started server are done, so a
	// Shutdown whose context ended can be finished by a later Shutdown or Close. Guarded
	// by teardownSlot.
	teardown teardownProgress

	// daemon holds the current daemon and its single stop; nil until Run, Start or
	// Generate(dev-i) builds one. A dev-i rebuild swaps in a new handle.
	daemon atomic.Pointer[daemonHandle]

	// lifecycleComponents holds registered components for lifecycle management.
	lifecycleComponents []LifecycleComponent

	// options holds bootstrap settings passed to ConfigAndContainer.
	options []Option

	// lifecycleStartedCount is the number of leading lifecycle components whose OnStart has
	// succeeded. Shutdown hooks skip OnStop for components at or beyond this index.
	lifecycleStartedCount atomic.Int64
	// startMutex guards inFlightStart, the move into serverStarted and the list of
	// lifecycle components, so Close, Stop and RegisterLifecycle see a consistent view
	// of a Start. It is never held across a blocking call.
	startMutex sync.Mutex

	// teardownOnce creates teardownSlot.
	teardownOnce sync.Once

	// lifecycleState is serverIdle, serverBuilt, serverStarted or serverClosed. Start
	// moves it to serverStarted, and Close, Shutdown or a refused Start to serverClosed,
	// while holding startMutex.
	lifecycleState atomic.Int32

	// touchedGlobals is set before this server first touches process-wide state (the
	// shutdown manager, logger, frontend asset store), so Close and Shutdown on a server
	// that never did, such as one whose Start was refused, leave that state to its owner.
	// Cleared once a teardown has cleaned it up.
	touchedGlobals atomic.Bool

	// startAttempted is set once Start has claimed the process, so a teardown knows to
	// drain the gate and stop the daemon Start built.
	startAttempted atomic.Bool
}

// teardownProgress records the steps of a teardown that are done.
type teardownProgress struct {
	// gateDrained is set once the request gate has closed and drained.
	gateDrained bool

	// daemonStopped is set once the daemon Start built has been stopped, successfully or
	// not, so a later teardown does not report the same failure again.
	daemonStopped bool
}

// daemonHandle pairs a daemon with the result of stopping it, so the daemon is stopped
// exactly once however many callers ask, and every caller waits for that stop and sees
// its error.
type daemonHandle struct {
	// service is the daemon this handle stops.
	service daemon_domain.DaemonService

	// stopErr is the result of the single stop. It is written inside stopOnce.
	stopErr error

	// stopOnce runs the stop.
	stopOnce sync.Once
}

// startRun describes a Start in progress, so Close and Stop can end it and wait for it.
type startRun struct {
	// cancel ends the context Start checks between its steps.
	cancel context.CancelCauseFunc

	// settled is closed once Start has returned.
	settled chan struct{}
}

// DiagnosticSnapshot is a point-in-time view over the monitoring, watchdog, profiling
// and span collectors.
type DiagnosticSnapshot = monitoring_domain.DiagnosticSnapshot

// DiagnosticRequest selects the trace and the limit of a diagnostic snapshot.
type DiagnosticRequest = monitoring_domain.DiagnosticRequest

// diagnosticSource is the part of the monitoring service that collects snapshots.
type diagnosticSource interface {
	// DiagnosticSnapshot collects a snapshot, stopping when the context ends.
	DiagnosticSnapshot(ctx context.Context, request DiagnosticRequest) (DiagnosticSnapshot, error)
}

// serverPhases holds the bootstrap steps that assemble, build and run a server. Tests
// replace them to drive startup without assembling a real daemon.
type serverPhases struct {
	// buildDaemon assembles the daemon service for a run mode.
	buildDaemon func(ctx context.Context, runMode string, container *bootstrap.Container,
		deps *bootstrap.Dependencies) (daemon_domain.DaemonService, error)

	// awaitInitialTasks waits for the one-time tasks the daemon starts.
	awaitInitialTasks func(ctx context.Context, container *bootstrap.Container) error

	// buildProject runs a generate-mode build.
	buildProject func(ctx context.Context, runMode string, container *bootstrap.Container) error

	// listenForShutdown blocks until a shutdown signal arrives and then exits the process.
	listenForShutdown func()
}

// Configure appends additional bootstrap options to the server based on the supplied
// PublicConfig. Equivalent to calling the corresponding With* options at piko.New time.
//
// Takes publicConfig (PublicConfig) which specifies the configuration values to apply.
func (s *SSRServer) Configure(publicConfig PublicConfig) {
	if publicConfig.Port != 0 {
		s.options = append(s.options, bootstrap.WithPort(publicConfig.Port))
	}
	if publicConfig.BaseDir != "" {
		s.options = append(s.options, bootstrap.WithBaseDir(publicConfig.BaseDir))
	}
	if publicConfig.PagesSourceDir != "" {
		s.options = append(s.options, bootstrap.WithPagesSourceDir(publicConfig.PagesSourceDir))
	}
	if publicConfig.AssetsSourceDir != "" {
		s.options = append(s.options, bootstrap.WithAssetsSourceDir(publicConfig.AssetsSourceDir))
	}
	s.options = append(s.options, bootstrap.WithWatchMode(publicConfig.WatchMode))
}

// RegisterLifecycle adds a component to be managed during server startup and shutdown.
//
// Components are started in the order they are added. OnStart is called before the HTTP
// server starts. During shutdown, components are stopped in reverse order (last added,
// first stopped).
//
// If the component also implements HealthProbe, it will be added to the health monitoring
// system and shown via the /health, /live, and /ready endpoints.
//
// May be called many times, but must be called before Run or Start. A component
// registered once Start has been called is never started or stopped, so it is refused
// and an error is logged.
//
// Takes component (LifecycleComponent) which is the component to add.
//
// Example: ssr := piko.New() ssr.RegisterLifecycle(myDatabaseComponent)
// ssr.RegisterLifecycle(myCacheComponent) ssr.Run(actions, piko.RunModeDev)
func (s *SSRServer) RegisterLifecycle(component LifecycleComponent) {
	if component == nil {
		return
	}
	s.startMutex.Lock()
	started := s.lifecycleState.Load() == serverStarted
	if !started {
		s.lifecycleComponents = append(s.lifecycleComponents, component)
	}
	s.startMutex.Unlock()

	if started {
		ctx, l := logger_domain.From(context.Background(), log)
		l.Error(ctx, "Lifecycle component registered after Start was called; it will not be started or stopped",
			logger_domain.String(logger_domain.FieldStrComponent, component.Name()))
	}
}

// Setup bootstraps the configuration and creates the DI container without starting the
// server. Use it when you need access to services without running the daemon, such as in
// tests. A server that has been set up can no longer Start.
//
// Returns error when the container fails to initialise.
func (s *SSRServer) Setup() error {
	if err := s.markBuilt(); err != nil {
		return err
	}

	dependencies := &bootstrap.Dependencies{
		AppRouter:           s.AppRouter,
		InterpreterPool:     nil,
		InterpreterProvider: nil,
	}

	if _, err := s.buildContainer(context.Background(), dependencies, s.options); err != nil {
		return fmt.Errorf("failed to initialise container: %w", err)
	}
	return nil
}

// WithInterpreterProvider sets the interpreter provider for dev-i mode.
//
// This is required when running in RunModeDevInterpreted. The provider creates pooled
// interpreters with pre-loaded symbols for efficient JIT compilation. The standard
// provider is backed by the pipit interpreter:
//
//	import "piko.sh/piko/wdk/interp/interp_provider_pipit"
//
//	server := piko.New()
//	server.WithInterpreterProvider(interp_provider_pipit.NewProvider())
//
// Takes provider (templater_domain.InterpreterProviderPort) which provides the
// interpreter pool and symbol management.
func (s *SSRServer) WithInterpreterProvider(provider templater_domain.InterpreterProviderPort) {
	s.interpreterProvider = provider
}

// WithSymbols sets additional exported symbols for the interpreter.
//
// These symbols will be registered with the interpreter provider when running in dev-i
// mode, making custom types and functions available to interpreted template code.
//
// Takes symbolSources (...templater_domain.SymbolExports) which provide the symbols to
// expose.
func (s *SSRServer) WithSymbols(symbolSources ...templater_domain.SymbolExports) {
	for _, symbolPaths := range symbolSources {
		for importPath, packageSymbols := range symbolPaths {
			if len(packageSymbols) == 0 {
				continue
			}
			if s.symbols == nil {
				s.symbols = make(templater_domain.SymbolExports)
			}
			existing, ok := s.symbols[importPath]
			if !ok {
				existing = make(map[string]reflect.Value, len(packageSymbols))
				s.symbols[importPath] = existing
			}
			maps.Copy(existing, packageSymbols)
		}
	}
}

// Generate builds the project for the requested mode.
//
// The dev-i mode prepares the interpreter and routes. Call Run to start the HTTP server.
//
// Takes runMode (string) which specifies the execution mode for the build.
//
// Returns error when the mode is invalid, dev-i lacks an interpreter provider, or setup
// or generation fails.
func (s *SSRServer) Generate(ctx context.Context, runMode string) error {
	if !isGenerateMode(runMode) && runMode != RunModeDevInterpreted {
		return fmt.Errorf("generate mode %q is not one of %q, %q, %q, %q, %q or %q",
			runMode, GenerateModeAll, GenerateModeManifest, GenerateModeAssets, GenerateModeSQL, GenerateModeSchemas,
			RunModeDevInterpreted)
	}
	if err := s.markBuilt(); err != nil {
		return err
	}

	dependencies := &bootstrap.Dependencies{
		AppRouter:           s.AppRouter,
		InterpreterPool:     nil,
		InterpreterProvider: nil,
	}

	if runMode == RunModeDevInterpreted {
		if err := s.prepareInterpretedDependencies(ctx, dependencies); err != nil {
			return fmt.Errorf("preparing interpreted dependencies: %w", err)
		}
	}

	container, err := s.ensureContainer(ctx, dependencies, runMode)
	if err != nil {
		return err
	}

	var extension buildcapture.Extension
	if os.Getenv(buildcapture.EnvRequest) == "1" {
		if runMode != GenerateModeAll {
			return fmt.Errorf("native AOT output requires generate mode %q", GenerateModeAll)
		}
		extension = bootstrap.BuildExtension(container)
		if extension == nil {
			return ErrNativeAOTUnavailable
		}
		var endGeneration func()
		ctx, endGeneration = extension.BeginGeneration(ctx)
		defer endGeneration()
	}

	if runMode == RunModeDevInterpreted {
		return s.replaceInterpretedDaemon(ctx, container, dependencies)
	}

	if err := s.buildProject(ctx, runMode, container); err != nil {
		return err
	}

	if err := container.FlushPersistenceSnapshot(ctx); err != nil {
		return fmt.Errorf("flushing persistence snapshot after generation: %w", err)
	}

	if runMode == GenerateModeAll {
		return emitFullGenerationOutputs(ctx, container, extension)
	}

	return nil
}

// Run is the high-level API for starting the Piko server. It spawns a goroutine that
// listens for shutdown signals and runs until a shutdown signal is received.
//
// Takes runMode (string) which specifies the execution mode (prod, dev, or
// dev-interpreted).
//
// Returns error when configuration bootstrap fails, global setup fails, lifecycle
// components fail to start, daemon bootstrap fails, or the daemon exits with an
// unexpected error.
func (s *SSRServer) Run(runMode string) error {
	if err := s.markBuilt(); err != nil {
		return err
	}

	ctx, l := logger_domain.From(context.Background(), log)
	l = l.With(logger_domain.String(logger_domain.FieldStrContext, "piko.Run"))

	dependencies, err := s.buildDependencies(ctx, runMode)
	if err != nil {
		return err
	}
	container, err := s.prepareRun(ctx, runMode, dependencies, withCoreRuntimeBuild(runMode, withEmbeddedDefaults(runMode, s.options)))
	if err != nil {
		return err
	}

	defer func() {
		if r := recover(); r != nil {
			l.Error(ctx, fmt.Sprintf("Panic in main: %v", r))
			shutdown.Cleanup(ctx, shutdown.DefaultTimeout)
			os.Exit(1)
		}
	}()

	s.registerLifecycleHealthProbes(container)
	s.registerLifecycleShutdownHooks(ctx)

	listenForShutdown := s.listenForShutdown
	go func() {
		defer goroutine.RecoverPanic(ctx, "piko.signalShutdownListener")
		listenForShutdown()
	}()

	if err := s.startLifecycleComponents(ctx); err != nil {
		l.Error(ctx, "Lifecycle component startup failed, running cleanup", logger_domain.Error(err))
		shutdown.Cleanup(ctx, shutdown.DefaultTimeout)
		return fmt.Errorf("failed to start lifecycle components: %w", err)
	}

	return s.startAndRunDaemon(ctx, runMode, container, dependencies)
}

// Start assembles the server for runMode exactly as Run does, starts its lifecycle
// components and background services, waits for the one-time initial tasks (theme
// seeding, asset seeding) to finish, and returns an http.Handler that serves the
// application in-process. It opens no network listener, installs no signal handlers and
// never calls os.Exit; the embedding host owns the process.
//
// The returned handler wraps the final router with the same per-request carrier and
// trace-context extraction the network server uses. Embedders use it and never
// GetHandler, which returns the raw router. It is safe for concurrent use. Once Shutdown,
// Stop or Close has begun it answers every new request 503 Service Unavailable with
// Retry-After: 0, so a request never reaches a daemon that is being stopped.
//
// In RunModeProd the daemon turns watch mode off, as Run does. In RunModeDev and
// RunModeDevInterpreted it subscribes to coordinator build notifications, as Run does;
// the teardown ends that subscription.
//
// Unlike Run, which serves while the initial tasks run and only logs their failure, Start
// returns only once they have finished and returns their error, so /theme.css is served
// on the first request. Startup therefore takes longer as the asset count grows.
//
// ctx is checked before Start begins and between its assembly steps, and it bounds the
// lifecycle component starts and the wait for the initial tasks. When ctx ends, Start
// returns early with an error that wraps its cause. Building the container and the daemon
// cannot be interrupted, so Start notices only once that step is done.
//
// The services Start builds are detached from ctx, so ending ctx after Start returns does
// not stop them. A ctx that has already ended when the wait begins is reported even if the
// tasks have finished too, so a cancelled Start fails the same way every time.
//
// RunModeDevInterpreted starts no initial tasks, so there Start does not wait for theme
// seeding: /theme.css is not guaranteed on the first request in that mode.
//
// Start sets the shutdown drain delay to zero, because there is no load balancer to drain
// in-process; WithShutdownDrainDelay still overrides it.
//
// Teardown: call Shutdown with a deadline. It refuses new requests, waits for the
// in-flight ones, stops the daemon, runs the cleanup and frees the process for another
// server. Close does the same with fixed time limits and no error. Both may be called
// while Start is still running: they end it and wait for it to return first.
//
// Start may be called at most once per server, and not after Run, Generate, Setup or
// RetireRelease; those are refused after Start in turn. A failed Start still counts: a
// second call is refused whatever stage the first one reached. Only one server per process
// may be started at a time. The process is claimed before anything is built, so a Start
// refused because another server owns the process builds nothing, touches no
// process-wide state and leaves the server closed; Close on it is safe and does nothing.
// A Start that fails before it touches process-wide state frees the process at once.
// Otherwise the process is freed by Shutdown or Close, after which a new server may Start.
// piko keeps process-wide state (shutdown manager, frontend asset store and module HTML,
// SRI flag, logger, OTel propagator, render caches), which the teardown cleans up.
//
// Takes runMode (string) which is RunModeProd, RunModeDev or RunModeDevInterpreted.
//
// Returns http.Handler which serves the application in-process.
// Returns error when runMode is not a run mode, ctx has already ended, Start already ran
// on this server (ErrServerAlreadyStarted), another server in the process is started
// (ErrServerAlreadyStarted), Run, Generate, Setup or RetireRelease already built its
// container (ErrServerAlreadyBuilt), Close or Shutdown was called (ErrServerClosed),
// bootstrap or daemon assembly fails, a lifecycle component fails to start, a panic
// occurs during startup, ctx ends or a teardown begins during startup, or an initial task
// fails.
func (s *SSRServer) Start(ctx context.Context, runMode string) (handler http.Handler, err error) {
	if !isRunMode(runMode) {
		return nil, fmt.Errorf("run mode %q is not one of %q, %q or %q",
			runMode, RunModeProd, RunModeDev, RunModeDevInterpreted)
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("start cancelled before it began: %w", context.Cause(ctx))
	}

	startCtx, run, err := s.beginStart(ctx)
	if err != nil {
		return nil, err
	}
	defer s.finishStart(run)

	serviceCtx, l := logger_domain.From(context.WithoutCancel(ctx), log)
	l = l.With(logger_domain.String(logger_domain.FieldStrContext, "piko.Start"))

	defer func() {
		if recovered := recover(); recovered != nil {
			l.Warn(serviceCtx, "Panic during Start",
				logger_domain.String("panic", fmt.Sprint(recovered)),
				logger_domain.String("stack", string(debug.Stack())))
			panicErr := s.stopAfterFailedStart(fmt.Errorf("piko: panic during Start: %v", recovered))
			if s.touchedGlobals.Load() {
				shutdown.Cleanup(serviceCtx, shutdown.DefaultTimeout)
			}
			s.releaseUntouchedProcess()
			handler = nil
			err = panicErr
		}
	}()

	daemonService, container, err := s.startInProcess(startCtx, serviceCtx, runMode)
	if err != nil {
		s.releaseUntouchedProcess()
		return nil, err
	}

	if awaitErr := s.awaitInitialTasks(startCtx, container); awaitErr != nil {
		return nil, s.stopAfterFailedStart(fmt.Errorf("waiting for initial tasks: %w", awaitErr))
	}

	inProcess := daemonService.InProcessHandler(serviceCtx)
	s.recordRequestGate(inProcess)
	return inProcess, nil
}

// Shutdown tears down a server brought up with Start, honouring ctx's deadline
// throughout. In order it:
//
//  1. ends a Start that is still running and waits for it to return;
//  2. closes the in-process request gate, so new requests are answered 503, and waits
//     for the requests already admitted to return;
//  3. stops the daemon, bounded by ctx;
//  4. runs the process-wide cleanup (lifecycle components' OnStop, logger, services)
//     with the time ctx has left;
//  5. frees the process, so another server may Start.
//
// If ctx ends first, Shutdown returns an error that wraps ErrShutdownIncomplete and the
// cause, and the server keeps the process: call Shutdown or Close again to finish. The
// steps already done are not repeated; cleanup functions the deadline skipped are not
// run again. A long-lived in-flight request (an event stream, a hijacked connection)
// keeps step 2 waiting until it returns, so end those before calling Shutdown or give
// it a deadline.
//
// Shutdown is safe to call concurrently and more than once: concurrent calls run one at
// a time, and a call after a completed teardown returns nil. A server that never touched
// process-wide state (it was never built, or its Start was refused) has nothing to clean
// up, so Shutdown only marks it closed. After Shutdown, Start returns ErrServerClosed.
//
// Shutdown does not stop a daemon that Run or Generate built; those are stopped by the
// shutdown hooks the cleanup runs, as with Close.
//
// Returns error wrapping ErrShutdownIncomplete and the context's cause when ctx ends
// before the teardown finished, or the daemon's stop error when the daemon failed to
// stop for another reason; the teardown still completes in that case.
func (s *SSRServer) Shutdown(ctx context.Context) error {
	release, err := s.acquireTeardown(ctx)
	if err != nil {
		return shutdownIncomplete(err)
	}
	defer release()

	if err := s.settleInFlightStartWithin(ctx, errServerShuttingDown); err != nil {
		return shutdownIncomplete(err)
	}
	s.markClosed()

	var stopErr error
	if s.startAttempted.Load() {
		if err := s.drainRequestGate(ctx); err != nil {
			return shutdownIncomplete(err)
		}
		stopErr = s.stopStartedDaemon(ctx)
		if ctx.Err() != nil {
			return shutdownIncomplete(errors.Join(stopErr, context.Cause(ctx)))
		}
	}

	if err := s.cleanupGlobals(ctx); err != nil {
		return shutdownIncomplete(err)
	}
	s.releaseProcess()
	return stopErr
}

// Close performs graceful cleanup of all services created during Generate, Run or Start.
// Call this after Generate when you do not intend to call Run. For a server brought up
// with Start, prefer Shutdown, which honours a deadline and reports an incomplete
// teardown; Close is Shutdown with fixed time limits that logs instead of returning.
//
// For a server brought up with Start, Close also refuses new in-process requests, waits
// for the in-flight ones and stops the daemon when Stop has not already done so, so no
// background work outlives it. A Start that is still running is ended first, and Close
// waits for it to return. Waiting for requests, stopping the daemon and running the
// cleanup each have their own time limit, so a slow step does not take time from the
// next.
//
// Close on a server that never touched process-wide state, such as one whose Start was
// refused because another server owns the process, does nothing to that state, so it
// never stops the server that is already running. After Close, Start returns
// ErrServerClosed.
//
// Safe to call multiple times.
func (s *SSRServer) Close() {
	ctx, l := logger_domain.From(context.Background(), log)
	release, _ := s.acquireTeardown(ctx)
	defer release()

	s.settleInFlightStart(errServerClosing)
	s.markClosed()

	if s.startAttempted.Load() {
		drainCtx, cancelDrain := context.WithTimeoutCause(ctx, stopTimeout, errDrainTimeout)
		if err := s.drainRequestGate(drainCtx); err != nil {
			l.Warn(ctx, "In-process requests were still running when Close stopped waiting", logger_domain.Error(err))
		}
		cancelDrain()

		stopCtx, cancelStop := context.WithTimeoutCause(ctx, stopTimeout, errStopTimeout)
		if err := s.stopStartedDaemon(stopCtx); err != nil {
			l.Warn(ctx, "Stopping the daemon during Close failed", logger_domain.Error(err))
		}
		cancelStop()
	}

	cleanupCtx, cancelCleanup := context.WithTimeoutCause(ctx, stopTimeout, errCloseTimeout)
	defer cancelCleanup()
	if err := s.cleanupGlobals(cleanupCtx); err != nil {
		l.Warn(ctx, "Close cleanup did not finish in time", logger_domain.Error(err))
	}
	s.releaseProcess()
}

// Stop initiates a graceful shutdown of the running daemon service, bounded by a fixed
// time limit. Prefer Shutdown, which also drains requests, runs the cleanup and honours
// the caller's deadline.
//
// After Start, Stop closes the in-process request gate, so later requests are answered
// 503, but does not wait for the requests already in flight: call it only once they have
// finished, then call Close. It ends the development build subscription Start set up, and
// with a zero shutdown drain delay (the default for Start) it returns without a drain
// wait. A Start that is still running is ended first, and Stop waits for it to return.
//
// The daemon is stopped once: concurrent and later calls wait for that stop and return
// its result.
//
// Returns error when the shutdown fails or times out.
func (s *SSRServer) Stop() error {
	s.settleInFlightStart(errServerStopping)
	if gate := s.currentRequestGate(); gate != nil {
		gate.CloseGate()
	}
	ctx, cancel := context.WithTimeoutCause(context.Background(), stopTimeout, errStopTimeout)
	defer cancel()
	return s.stopDaemon(ctx)
}

// GetHandler returns the raw router for serving requests, or nil if the daemon has not
// been built yet.
//
// The raw router has no per-request carrier or trace extraction; RealIPMiddleware
// backfills a bare carrier without DevelopmentMode or OtelExtracted. Embedders must use
// the handler returned by Start. GetHandler remains for piko's own test harnesses, which
// build the daemon with Generate in dev-i mode.
//
// Returns http.Handler which processes incoming HTTP requests, or nil before the daemon
// is built.
func (s *SSRServer) GetHandler() http.Handler {
	daemon := s.currentDaemon()
	if daemon == nil {
		return nil
	}
	return daemon.GetHandler()
}

// DiagnosticSnapshot collects a snapshot from the running server's monitoring
// collectors. It starts no polling and enables no collector. The server satisfies
// debugging.MonitoringProvider, so it can be passed to debugging.MonitoringHandler;
// mount that handler only where trusted clients can reach it.
//
// Takes request (DiagnosticRequest) which selects the trace and the limit.
//
// Returns DiagnosticSnapshot which holds what was collected.
// Returns error wrapping ErrMonitoringUnavailable when monitoring is not enabled, or
// carrying the context cause when the context ends during collection.
func (s *SSRServer) DiagnosticSnapshot(ctx context.Context, request DiagnosticRequest) (DiagnosticSnapshot, error) {
	source := s.diagnosticSource()
	if source == nil {
		var missing *monitoring_domain.Service
		return missing.DiagnosticSnapshot(ctx, request)
	}
	return source.DiagnosticSnapshot(ctx, request)
}

// RetireRelease garbage-collects a retired release from the registry backend.
//
// It removes that release's build variants while preserving runtime data (uploads,
// on-demand variants) and every other release's variants, deleting any artefact left
// empty. Call it from deploy tooling once a release has been scaled to zero (the deploy
// controller, not Piko, knows which releases are still live). On a shared Postgres
// backend the operation is serialised by an advisory lock so it is safe to run while
// other instances are serving.
//
// Takes release (string) which is the BuildRelease to retire (the same identifier passed
// to WithReleaseID at build time, or the VCS revision when none was set).
//
// Returns error when the container cannot be initialised or the retire fails.
func (s *SSRServer) RetireRelease(ctx context.Context, release string) error {
	if err := s.markBuilt(); err != nil {
		return err
	}

	dependencies, err := s.buildDependencies(ctx, RunModeProd)
	if err != nil {
		return fmt.Errorf("building dependencies to retire release %q: %w", release, err)
	}
	container, err := s.ensureContainer(ctx, dependencies, RunModeProd)
	if err != nil {
		return fmt.Errorf("initialising container to retire release %q: %w", release, err)
	}
	return container.RetireRegistryRelease(ctx, release)
}

// diagnosticSource resolves the monitoring service from the container at call time,
// because the container is built after the application obtains the server.
//
// Returns diagnosticSource which collects snapshots, or nil when monitoring is off.
func (s *SSRServer) diagnosticSource() diagnosticSource {
	if s == nil {
		return nil
	}
	container := s.container.Load()
	if container == nil {
		return nil
	}
	source, ok := container.GetMonitoringService().(diagnosticSource)
	if !ok {
		return nil
	}
	return source
}

// buildContainer builds the server's container from options and publishes it. It marks
// the server as having touched process-wide state first, because configuration
// bootstrap sets up the logger and registers shutdown hooks even when it then fails.
//
// Takes deps (*bootstrap.Dependencies) which carries the router and interpreter
// dependencies.
// Takes options ([]bootstrap.Option) which are the options to build the container with.
//
// Returns *bootstrap.Container which is the built container, also stored on s.
// Returns error when configuration bootstrap fails.
func (s *SSRServer) buildContainer(
	ctx context.Context,
	deps *bootstrap.Dependencies,
	options []bootstrap.Option,
) (*bootstrap.Container, error) {
	s.touchedGlobals.Store(true)
	container, err := bootstrap.ConfigAndContainer(ctx, deps, options...)
	if err != nil {
		return nil, err
	}
	s.container.Store(container)
	return container, nil
}

// prepareRun performs the part of startup that Run and Start share once the
// dependencies are built: it builds the container for runMode, installs the crash-output
// mirror, enables the development frontend modules in dev modes and performs the global
// setup.
//
// Takes runMode (string) which is the requested run mode.
// Takes deps (*bootstrap.Dependencies) which carries the router and interpreter
// dependencies.
// Takes options ([]bootstrap.Option) which are the options to build the container with.
//
// Returns *bootstrap.Container which is the initialised container, also stored on s.
// Returns error when the configuration bootstrap, crash output or global setup fail.
func (s *SSRServer) prepareRun(
	ctx context.Context,
	runMode string,
	deps *bootstrap.Dependencies,
	options []bootstrap.Option,
) (*bootstrap.Container, error) {
	container, err := s.buildContainer(ctx, deps, options)
	if err != nil {
		return nil, fmt.Errorf("failed during configuration bootstrap: %w", err)
	}

	if err := s.installCrashOutput(ctx, container); err != nil {
		return nil, err
	}

	if err := prepareContainerForMode(ctx, container, runMode); err != nil {
		return nil, err
	}

	return container, nil
}

// startInProcess performs Start's assembly: the startup Run and Start share, the
// lifecycle health probes and shutdown hooks, the lifecycle components and the daemon.
// Unlike Run it starts no signal listener, no banner callbacks and no network servers.
//
// The container and the daemon are built under serviceCtx, which never ends, because
// they outlive Start. The lifecycle components start under startCtx, whose end they see,
// because each start is bounded and nothing outlives it. startCtx is also checked between
// the steps, so an embedder that gives up is told so at the next step instead of after
// the whole assembly.
//
// Takes startCtx (context.Context) which ends when the caller's context ends or a
// teardown ends the Start.
// Takes serviceCtx (context.Context) which the long-lived services are built under.
// Takes runMode (string) which is the requested run mode.
//
// Returns daemon_domain.DaemonService which is the assembled daemon, also stored on s.
// Returns *bootstrap.Container which is the container the daemon was built from.
// Returns error when any assembly step fails or startCtx ends between steps.
func (s *SSRServer) startInProcess(
	startCtx context.Context,
	serviceCtx context.Context,
	runMode string,
) (daemon_domain.DaemonService, *bootstrap.Container, error) {
	deps, err := s.buildDependencies(serviceCtx, runMode)
	if err != nil {
		return nil, nil, err
	}

	options := append([]bootstrap.Option{bootstrap.WithShutdownDrainDelay(0)}, s.options...)
	container, err := s.prepareRun(serviceCtx, runMode, deps, withCoreRuntimeBuild(runMode, withEmbeddedDefaults(runMode, options)))
	if err != nil {
		return nil, nil, err
	}
	if err := startCancelled(startCtx, "building the container"); err != nil {
		return nil, nil, err
	}

	s.registerLifecycleHealthProbes(container)
	s.registerLifecycleShutdownHooks(serviceCtx)

	if err := s.startLifecycleComponents(startCtx); err != nil {
		shutdown.Cleanup(serviceCtx, shutdown.DefaultTimeout)
		return nil, nil, fmt.Errorf("failed to start lifecycle components: %w", err)
	}
	if err := startCancelled(startCtx, "starting the lifecycle components"); err != nil {
		return nil, nil, err
	}

	daemonService, err := s.buildDaemon(serviceCtx, runMode, container, deps)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to bootstrap daemon: %w", err)
	}
	s.daemon.Store(newDaemonHandle(daemonService))
	if err := startCancelled(startCtx, "building the daemon"); err != nil {
		return nil, nil, s.stopAfterFailedStart(err)
	}

	return daemonService, container, nil
}

// beginStart claims the process for this server, moves it into serverStarted and records
// the Start as in flight, so Close, Stop and Shutdown can end it and wait for it.
//
// The process is claimed here, before any dependency or container is built, so a Start
// refused because another server owns the process has built nothing and touched no
// process-wide state. Such a server moves to serverClosed: it can never start, and
// Close on it does nothing to the owner's state.
//
// Returns context.Context which ends when ctx ends, when a teardown ends the Start, or
// once Start returns.
// Returns *startRun which describes the Start; pass it to finishStart.
// Returns error which wraps ErrServerAlreadyStarted, ErrServerAlreadyBuilt or
// ErrServerClosed when the server cannot start.
func (s *SSRServer) beginStart(ctx context.Context) (context.Context, *startRun, error) {
	s.startMutex.Lock()
	defer s.startMutex.Unlock()

	if err := startRefusal(s.lifecycleState.Load()); err != nil {
		return nil, nil, err
	}
	if !processStartOwner.CompareAndSwap(nil, s) {
		s.lifecycleState.CompareAndSwap(serverIdle, serverClosed)
		return nil, nil, fmt.Errorf("%w: another server in this process has been started and not closed",
			ErrServerAlreadyStarted)
	}
	if !s.lifecycleState.CompareAndSwap(serverIdle, serverStarted) {
		// Setup, Generate, Run or RetireRelease won the race to build the server.
		processStartOwner.CompareAndSwap(s, nil)
		return nil, nil, startRefusal(s.lifecycleState.Load())
	}
	s.startAttempted.Store(true)

	startCtx, cancel := context.WithCancelCause(ctx)
	run := &startRun{cancel: cancel, settled: make(chan struct{})}
	s.inFlightStart = run
	return startCtx, run, nil
}

// startRefusal returns why a server in state cannot Start, or nil when it can.
//
// Takes state (int32) which is the server's lifecycle state.
//
// Returns error which wraps ErrServerAlreadyBuilt, ErrServerAlreadyStarted or
// ErrServerClosed, or nil for an idle server.
func startRefusal(state int32) error {
	switch state {
	case serverIdle:
		return nil
	case serverBuilt:
		return fmt.Errorf("%w: Start cannot follow Run, Generate, Setup or RetireRelease", ErrServerAlreadyBuilt)
	case serverClosed:
		return fmt.Errorf("%w: Start cannot follow Close or Shutdown, or a Start refused for another server", ErrServerClosed)
	default:
		return fmt.Errorf("%w: Start runs at most once per server", ErrServerAlreadyStarted)
	}
}

// finishStart marks the Start described by run as returned and wakes every teardown
// waiting for it.
//
// Takes run (*startRun) which beginStart returned.
func (s *SSRServer) finishStart(run *startRun) {
	s.startMutex.Lock()
	s.inFlightStart = nil
	s.startMutex.Unlock()

	run.cancel(errStartReturned)
	close(run.settled)
}

// settleInFlightStart ends a Start that is still running and waits for it to return. It
// returns at once when no Start is running.
//
// Takes cause (error) which is given to the Start as the reason it was ended.
func (s *SSRServer) settleInFlightStart(cause error) {
	_ = s.settleInFlightStartWithin(context.Background(), cause)
}

// settleInFlightStartWithin ends a Start that is still running and waits for it to
// return, or for ctx to end. Building the container or the daemon cannot be interrupted,
// so the wait can outlast the cancel.
//
// Takes cause (error) which is given to the Start as the reason it was ended.
//
// Returns error carrying the context cause when ctx ends before the Start returned.
func (s *SSRServer) settleInFlightStartWithin(ctx context.Context, cause error) error {
	s.startMutex.Lock()
	run := s.inFlightStart
	s.startMutex.Unlock()

	if run == nil {
		return nil
	}
	run.cancel(cause)
	select {
	case <-run.settled:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting for the in-flight Start to return: %w", context.Cause(ctx))
	}
}

// recordRequestGate keeps the gate in front of the handler Start is about to return, so
// a teardown can close it. A handler that is not a gate (a test daemon's) is not kept.
//
// Takes handler (http.Handler) which is the handler Start returns.
func (s *SSRServer) recordRequestGate(handler http.Handler) {
	gate, ok := handler.(daemon_domain.InProcessGate)
	if !ok {
		return
	}
	s.startMutex.Lock()
	s.requestGate = gate
	s.startMutex.Unlock()
}

// currentRequestGate returns the gate in front of the handler Start returned, or nil.
//
// Returns daemon_domain.InProcessGate which is the gate, or nil before Start returned.
func (s *SSRServer) currentRequestGate() daemon_domain.InProcessGate {
	s.startMutex.Lock()
	defer s.startMutex.Unlock()
	return s.requestGate
}

// markClosed moves an idle or started server into serverClosed, so Start is refused with
// ErrServerClosed from now on. A built server stays built: Setup, Generate and Run may
// still be called on it, as before Close.
func (s *SSRServer) markClosed() {
	s.startMutex.Lock()
	defer s.startMutex.Unlock()

	if !s.lifecycleState.CompareAndSwap(serverIdle, serverClosed) {
		s.lifecycleState.CompareAndSwap(serverStarted, serverClosed)
	}
}

// acquireTeardown takes the teardown slot, so only one Close or Shutdown tears the server
// down at a time.
//
// Returns func() which gives the slot back.
// Returns error carrying the context cause when ctx ends before the slot is free.
func (s *SSRServer) acquireTeardown(ctx context.Context) (func(), error) {
	s.teardownOnce.Do(func() { s.teardownSlot = make(chan struct{}, 1) })
	select {
	case s.teardownSlot <- struct{}{}:
		return func() { <-s.teardownSlot }, nil
	case <-ctx.Done():
		return func() {}, fmt.Errorf("waiting for another teardown of this server: %w", context.Cause(ctx))
	}
}

// drainRequestGate closes the in-process request gate and waits for the admitted
// requests to return. It does nothing when Start returned no gate or the gate has
// already drained. Called with the teardown slot held.
//
// Returns error carrying the context cause when ctx ends before the requests return.
func (s *SSRServer) drainRequestGate(ctx context.Context) error {
	if s.teardown.gateDrained {
		return nil
	}
	gate := s.currentRequestGate()
	if gate == nil {
		s.teardown.gateDrained = true
		return nil
	}
	gate.CloseGate()
	if err := gate.AwaitDrained(ctx); err != nil {
		return err
	}
	s.teardown.gateDrained = true
	return nil
}

// stopStartedDaemon stops the daemon Start built, once per teardown. Called with the
// teardown slot held.
//
// Returns error when the stop fails or ctx ends during it.
func (s *SSRServer) stopStartedDaemon(ctx context.Context) error {
	if s.teardown.daemonStopped {
		return nil
	}
	err := s.stopDaemon(ctx)
	s.teardown.daemonStopped = true
	return err
}

// cleanupGlobals runs the process-wide cleanup and resets the shutdown manager, but only
// when this server touched process-wide state, so a server that never did cannot clean
// up what belongs to the server that owns the process. Called with the teardown slot held.
//
// The cleanup gets the time ctx has left, or stopTimeout when ctx has no deadline.
//
// Returns error carrying the context cause when ctx ended before the cleanup finished;
// the server is then still marked as having touched process-wide state.
func (s *SSRServer) cleanupGlobals(ctx context.Context) error {
	if !s.touchedGlobals.Load() {
		return nil
	}
	budget := stopTimeout
	if deadline, ok := ctx.Deadline(); ok {
		budget = time.Until(deadline)
	}
	shutdown.Cleanup(ctx, budget)
	if ctx.Err() != nil {
		return fmt.Errorf("running the process cleanup: %w", context.Cause(ctx))
	}
	shutdown.Reset()
	s.touchedGlobals.Store(false)
	return nil
}

// releaseProcess frees the process for another server when this server owns it.
func (s *SSRServer) releaseProcess() {
	processStartOwner.CompareAndSwap(s, nil)
}

// releaseUntouchedProcess frees the process after a failed Start that touched no
// process-wide state, so another server may Start without a Close of this one. A Start
// that did touch it keeps the process until Close or Shutdown cleans up.
func (s *SSRServer) releaseUntouchedProcess() {
	if s.touchedGlobals.Load() {
		return
	}
	s.releaseProcess()
}

// shutdownIncomplete marks err as an incomplete teardown.
//
// Takes err (error) which carries the context cause.
//
// Returns error which wraps ErrShutdownIncomplete and err.
func shutdownIncomplete(err error) error {
	return errors.Join(ErrShutdownIncomplete, err)
}

// stopDaemon stops the current daemon, once. Concurrent and later calls wait for that
// stop and return its result.
//
// Returns error when the stop fails or times out.
func (s *SSRServer) stopDaemon(ctx context.Context) error {
	handle := s.daemon.Load()
	if handle == nil {
		return nil
	}
	if err := handle.stop(ctx); err != nil {
		return fmt.Errorf("stopping the daemon: %w", err)
	}
	return nil
}

// stopAfterFailedStart stops the daemon Start built when a later step of Start fails, so
// an embedder that answers a Start error with Close alone still releases it. The stop is
// bounded by stopTimeout. The server stays started, so a later Start is still refused.
//
// Takes cause (error) which is why Start failed.
//
// Returns error which is cause, joined with any error from stopping the daemon.
func (s *SSRServer) stopAfterFailedStart(cause error) error {
	ctx, cancel := context.WithTimeoutCause(context.Background(), stopTimeout, errStopTimeout)
	defer cancel()
	if stopErr := s.stopDaemon(ctx); stopErr != nil {
		return errors.Join(cause, fmt.Errorf("stopping the daemon after a failed start: %w", stopErr))
	}
	return cause
}

// currentDaemon returns the daemon the server holds, or nil before one is built.
//
// Returns daemon_domain.DaemonService which is the current daemon, or nil.
func (s *SSRServer) currentDaemon() daemon_domain.DaemonService {
	handle := s.daemon.Load()
	if handle == nil {
		return nil
	}
	return handle.service
}

// The bootstrap steps below each call piko's own step unless a test replaced it. They are
// separate methods, not one table of function values, so that the linker sees only the
// steps an entry point really reaches: a table would make Run reach BuildProject, and
// with it the whole generator (goimports, the x/tools stdlib index), in every web-only
// binary.

// buildDaemon assembles the daemon service for a run mode.
//
// Takes runMode (string) which is the run mode.
// Takes container (*bootstrap.Container) which provides the services.
// Takes deps (*bootstrap.Dependencies) which carries the router and interpreter.
//
// Returns daemon_domain.DaemonService which is the assembled daemon.
// Returns error when assembly fails.
func (s *SSRServer) buildDaemon(ctx context.Context, runMode string, container *bootstrap.Container,
	deps *bootstrap.Dependencies) (daemon_domain.DaemonService, error) {
	if s.phases != nil && s.phases.buildDaemon != nil {
		return s.phases.buildDaemon(ctx, runMode, container, deps)
	}
	return bootstrap.Daemon(ctx, runMode, container, deps)
}

// awaitInitialTasks waits for the one-time tasks the daemon starts.
//
// Takes container (*bootstrap.Container) which records the tasks.
//
// Returns error when a task fails or ctx ends first.
func (s *SSRServer) awaitInitialTasks(ctx context.Context, container *bootstrap.Container) error {
	if s.phases != nil && s.phases.awaitInitialTasks != nil {
		return s.phases.awaitInitialTasks(ctx, container)
	}
	return bootstrap.AwaitInitialTasks(ctx, container)
}

// buildProject runs a generate-mode build.
//
// Takes runMode (string) which is the generate mode.
// Takes container (*bootstrap.Container) which provides the services.
//
// Returns error when the build fails.
func (s *SSRServer) buildProject(ctx context.Context, runMode string, container *bootstrap.Container) error {
	if s.phases != nil && s.phases.buildProject != nil {
		return s.phases.buildProject(ctx, runMode, container)
	}
	return bootstrap.BuildProject(ctx, runMode, container)
}

// listenForShutdown blocks until a shutdown signal arrives and then exits the process.
func (s *SSRServer) listenForShutdown() {
	if s.phases != nil && s.phases.listenForShutdown != nil {
		s.phases.listenForShutdown()
		return
	}
	shutdown.ListenAndShutdown(shutdown.DefaultTimeout)
}

// markBuilt moves the server into the built state for Setup, Generate, RetireRelease and
// Run. These may be called again on a built server, but never on a server Start has been
// called on.
//
// Returns error which wraps ErrServerAlreadyStarted when Start has been called.
func (s *SSRServer) markBuilt() error {
	for {
		current := s.lifecycleState.Load()
		if current == serverStarted {
			return fmt.Errorf("%w: Setup, Generate, Run and RetireRelease cannot follow Start", ErrServerAlreadyStarted)
		}
		if current == serverBuilt || s.lifecycleState.CompareAndSwap(current, serverBuilt) {
			return nil
		}
	}
}

// prepareInterpretedDependencies builds the interpreter pool and loads queued modules for
// interpreted development. Module load failures prevent startup.
//
// Takes dependencies (*bootstrap.Dependencies) which receives the interpreter pool and
// provider.
//
// Returns error when no interpreter provider has been set or a module fails to load.
func (s *SSRServer) prepareInterpretedDependencies(ctx context.Context, dependencies *bootstrap.Dependencies) error {
	if s.interpreterProvider == nil {
		return errors.New("dev-i mode requires an interpreter provider; call WithInterpreterProvider() first")
	}
	if s.symbols != nil {
		s.interpreterProvider.RegisterSymbols(s.symbols)
	}
	pool := s.interpreterProvider.NewInterpreterPool()
	if err := pool.LoadModules(ctx); err != nil {
		return fmt.Errorf("loading interpreter modules: %w", err)
	}
	dependencies.InterpreterPool = pool
	dependencies.InterpreterProvider = s.interpreterProvider
	return nil
}

// replaceInterpretedDaemon stops the previous dev-i daemon, resets the services it owned
// and builds the next one.
//
// Takes container (*bootstrap.Container) which owns the dev-i services.
// Takes dependencies (*bootstrap.Dependencies) which carries the interpreter.
//
// Returns error when the previous daemon cannot be stopped or the next cannot be built.
func (s *SSRServer) replaceInterpretedDaemon(ctx context.Context, container *bootstrap.Container, dependencies *bootstrap.Dependencies) error {
	if err := s.stopPreviousDaemon(ctx, container); err != nil {
		return err
	}
	daemon, err := s.buildDaemon(ctx, RunModeDevInterpreted, container, dependencies)
	if err != nil {
		return fmt.Errorf("failed to build daemon for dev-i mode: %w", err)
	}
	s.daemon.Store(newDaemonHandle(daemon))
	return nil
}

// stopPreviousDaemon stops the previous interpreted daemon before resetting its services
// and running the pre-build hook. A daemon that Stop has already stopped is not stopped
// again.
//
// A stop failure prevents the reset because the daemon may still use its services.
//
// Takes container (*bootstrap.Container) which owns the dev-i services.
//
// Returns error when the previous daemon cannot be stopped.
func (s *SSRServer) stopPreviousDaemon(ctx context.Context, container *bootstrap.Container) error {
	if previous := s.daemon.Load(); previous != nil {
		stopCtx, stopCancel := context.WithTimeoutCause(ctx, stopTimeout,
			errors.New("stopping previous daemon exceeded 10s timeout"))
		stopErr := previous.stop(stopCtx)
		stopCancel()
		if stopErr != nil {
			return fmt.Errorf("stopping the previous dev-i daemon: %w", stopErr)
		}
		s.daemon.CompareAndSwap(previous, nil)
	}

	container.ResetInterpretedServices(ctx)

	if s.PreBuildHook != nil {
		s.PreBuildHook()
	}
	return nil
}

// ensureContainer creates and initialises the bootstrap Container if one has not already
// been assigned. Dev mode front-end modules and global setup are applied on first
// creation.
//
// Takes dependencies (*bootstrap.Dependencies) which provides the application
// dependencies.
// Takes runMode (string) which is either a run mode (prod, dev, dev-interpreted) or a
// generate mode (all, manifest, assets, sql).
//
// Returns *bootstrap.Container which is the initialised container.
// Returns error when configuration bootstrap or global setup fails.
func (s *SSRServer) ensureContainer(ctx context.Context, dependencies *bootstrap.Dependencies, runMode string) (*bootstrap.Container, error) {
	if existing := s.container.Load(); existing != nil {
		return existing, nil
	}

	container, err := s.buildContainer(ctx, dependencies, withCoreRuntimeBuild(runMode, s.options))
	if err != nil {
		return nil, fmt.Errorf("failed during configuration bootstrap for generate command: %w", err)
	}

	if err := prepareContainerForMode(ctx, container, runMode); err != nil {
		return nil, err
	}
	return container, nil
}

// stop stops the daemon the first time it is called, bounded by the first caller's ctx;
// each caller sets its own limit (Shutdown its caller's deadline, Stop and Close
// stopTimeout). Concurrent callers wait for that stop; every caller gets its result.
//
// Returns error when the daemon's stop fails or ctx ends during it.
func (h *daemonHandle) stop(ctx context.Context) error {
	h.stopOnce.Do(func() {
		h.stopErr = h.service.Stop(ctx)
	})
	return h.stopErr
}

// newDaemonHandle wraps a daemon so it is stopped exactly once.
//
// Takes service (daemon_domain.DaemonService) which is the daemon to wrap.
//
// Returns *daemonHandle which stops service at most once.
func newDaemonHandle(service daemon_domain.DaemonService) *daemonHandle {
	return &daemonHandle{service: service, stopErr: nil, stopOnce: sync.Once{}}
}

// emitFullGenerationOutputs writes the outputs only a full generation produces: the
// embedded runtime payload and, when a build-capture extension is registered (native
// AOT), that extension's outputs such as the native AOT manifest.
//
// Takes container (*bootstrap.Container) which writes the outputs.
//
// Returns error when either output cannot be written.
func emitFullGenerationOutputs(ctx context.Context, container *bootstrap.Container, extension buildcapture.Extension) error {
	if err := container.EmitEmbeddedRuntime(ctx); err != nil {
		return fmt.Errorf("emitting embedded runtime payload: %w", err)
	}
	if extension == nil {
		return nil
	}
	if err := extension.AfterEmit(ctx); err != nil {
		return fmt.Errorf("emitting native AOT manifest: %w", err)
	}
	return nil
}

// startCancelled reports whether ctx has ended, so Start can stop between its assembly
// steps.
//
// Takes step (string) which names the step that has just finished.
//
// Returns error which wraps the cause of ctx ending, or nil while ctx is live.
func startCancelled(ctx context.Context, step string) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("start cancelled after %s: %w", step, context.Cause(ctx))
}

// installCrashOutput wires the runtime crash mirror into the running process.
//
// Called from Run as early as possible, before any application goroutines are spawned, so
// the runtime can mirror unrecovered panics and fatal errors to the configured file even
// when stderr is lost (container kill, etc.). The closeFn returned by InstallCrashOutput
// is registered with the shutdown pipeline so it runs at graceful shutdown alongside
// other lifecycle cleanup.
//
// Takes container (*bootstrap.Container) which provides the configured crash-output path
// and traceback level.
//
// Returns error wrapping the bootstrap failure when the configured traceback level is
// invalid; file-open failures are best-effort and do not propagate.
func (*SSRServer) installCrashOutput(ctx context.Context, container *bootstrap.Container) error {
	crashOutputClose, err := bootstrap.InstallCrashOutput(ctx, container)
	if err != nil {
		return fmt.Errorf("installing crash output: %w", err)
	}
	if crashOutputClose != nil {
		shutdown.Register(ctx, "CrashOutput", func(_ context.Context) error {
			crashOutputClose()
			return nil
		})
	}
	return nil
}

// buildDependencies creates the bootstrap dependencies struct from the SSRServer's
// configured providers.
//
// Takes runMode (string) which specifies the server execution mode (RunModeDev,
// RunModeDevInterpreted, or RunModeProd).
//
// Returns *bootstrap.Dependencies which contains the configured dependencies.
// Returns error when dev-i mode is requested but no interpreter provider is set, or its
// modules fail to load.
func (s *SSRServer) buildDependencies(ctx context.Context, runMode string) (*bootstrap.Dependencies, error) {
	dependencies := &bootstrap.Dependencies{
		AppRouter:           s.AppRouter,
		InterpreterPool:     nil,
		InterpreterProvider: nil,
	}

	if runMode == RunModeDevInterpreted {
		if err := s.prepareInterpretedDependencies(ctx, dependencies); err != nil {
			return nil, err
		}
	}

	return dependencies, nil
}

// startAndRunDaemon bootstraps and runs the daemon service.
//
// Takes runMode (string) which specifies the execution mode (prod, dev, or
// dev-interpreted).
// Takes container (*bootstrap.Container) which provides the application container.
// Takes dependencies (*bootstrap.Dependencies) which provides the application
// dependencies.
//
// Returns error when bootstrapping fails, the run mode is invalid, or the daemon exits
// unexpectedly.
func (s *SSRServer) startAndRunDaemon(ctx context.Context, runMode string, container *bootstrap.Container, dependencies *bootstrap.Dependencies) error {
	daemonConfig := bootstrap.NewDaemonConfig(container.GetServerConfig())
	daemonConfig.IAmACatPerson = container.IsIAmACatPerson()
	bannerInfo := daemon_domain.BuildStartupBannerInfo(daemonConfig, runMode, Version)
	bannerEnabled := container.IsStartupBannerEnabled()

	var healthAddress atomic.Value

	container.SetOnHealthBound(func(address string) {
		healthAddress.Store(address)
	})

	container.SetOnServerBound(func(address string) {
		bannerInfo.ServerURL = bannerURL(daemonConfig.TLS.Enabled(), address)
		bannerInfo.AutoPort = false

		if resolved, ok := healthAddress.Load().(string); ok && resolved != "" {
			bannerInfo.HealthProbeURL = bannerURL(daemonConfig.HealthTLS.Enabled(), resolved)
			bannerInfo.LivePath = daemonConfig.HealthLivePath
			bannerInfo.ReadyPath = daemonConfig.HealthReadyPath
			bannerInfo.HealthExposed = daemon_domain.IsExposedHostPort(resolved)
		}

		if monitoringService := container.GetMonitoringService(); monitoringService != nil {
			bannerInfo.MonitoringURL = monitoringService.Address()
			bannerInfo.MonitoringExposed = daemon_domain.IsExposedHostPort(monitoringService.Address())
		}

		if profilingConfig := container.GetProfilingConfig(); profilingConfig != nil {
			if profilingAddress := container.GetProfilingAddress(); profilingAddress != "" {
				bannerInfo.ProfilingURL = profilingURLFor(profilingAddress)
				bannerInfo.ProfilingExposed = daemon_domain.IsExposedBindAddress(profilingConfig.BindAddress)
			}
		}

		daemon_domain.PrintStartupBanner(ctx, bannerEnabled, bannerInfo)
	})

	daemonService, err := s.buildDaemon(ctx, runMode, container, dependencies)
	if err != nil {
		return fmt.Errorf("failed to bootstrap daemon: %w", err)
	}
	s.daemon.Store(newDaemonHandle(daemonService))

	return s.runDaemonForMode(ctx, runMode)
}

// runDaemonForMode selects the appropriate daemon run method based on the mode, executes
// it, and interprets the result. A normal server-closed error is treated as a graceful
// stop.
//
// Takes runMode (string) which selects between prod and dev execution paths.
//
// Returns error when the run mode is invalid or the daemon exits unexpectedly.
func (s *SSRServer) runDaemonForMode(ctx context.Context, runMode string) error {
	ctx, l := logger_domain.From(ctx, log)

	var runErr error
	switch runMode {
	case RunModeProd:
		runErr = s.currentDaemon().RunProd(ctx)
	case RunModeDev, RunModeDevInterpreted:
		runErr = s.currentDaemon().RunDev(ctx)
	default:
		return fmt.Errorf("invalid run mode: %s", runMode)
	}

	if runErr != nil && !errors.Is(runErr, http.ErrServerClosed) {
		l.Error(ctx, "Daemon exited with an unexpected error", logger_domain.Error(runErr))
		return runErr
	}

	l.Notice(ctx, "Daemon stopped gracefully.")
	return nil
}

// startLifecycleComponents calls OnStart on all registered lifecycle components in the
// order they were added.
//
// Returns error when any component fails to start within the 30-second timeout.
func (s *SSRServer) startLifecycleComponents(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)

	if len(s.lifecycleComponents) == 0 {
		return nil
	}

	l.Internal(ctx, "Starting lifecycle components...", logger_domain.Int("count", len(s.lifecycleComponents)))

	for i, component := range s.lifecycleComponents {
		componentLog := l.With(logger_domain.String(logger_domain.FieldStrComponent, component.Name()))
		componentLog.Internal(ctx, "Starting lifecycle component...")

		timeout := defaultComponentStartTimeout
		if t, ok := component.(LifecycleStartTimeout); ok {
			timeout = t.StartTimeout()
		}

		startCtx, cancel := context.WithTimeoutCause(ctx, timeout,
			fmt.Errorf("component start exceeded %s timeout", timeout))
		err := component.OnStart(startCtx)
		cancel()

		if err != nil {
			componentLog.Error(ctx, "Failed to start lifecycle component", logger_domain.Error(err))
			return fmt.Errorf("lifecycle component %q failed to start: %w", component.Name(), err)
		}

		s.lifecycleStartedCount.Store(int64(i + 1))
		componentLog.Internal(ctx, "Lifecycle component started successfully")
	}

	l.Internal(ctx, "All lifecycle components started successfully")
	return nil
}

// registerLifecycleShutdownHooks registers shutdown hooks with the shutdown system.
// Components are stopped in reverse order (LIFO), so the last component added is stopped
// first.
//
// Registration order matters: shutdown.Cleanup runs registered functions in LIFO order,
// so iterating forward (oldest-first) means the most recently added component runs first
// during shutdown.
func (s *SSRServer) registerLifecycleShutdownHooks(ctx context.Context) {
	if len(s.lifecycleComponents) == 0 {
		return
	}

	ctx, l := logger_domain.From(ctx, log)
	shutdownCtx := context.WithoutCancel(ctx)

	for i, component := range s.lifecycleComponents {
		index := int64(i)
		shutdown.Register(shutdownCtx, "LifecycleComponent:"+component.Name(), func(ctx context.Context) error {
			ctx, componentLog := logger_domain.From(ctx, log)
			componentLog = componentLog.With(logger_domain.String(logger_domain.FieldStrComponent, component.Name()))
			if index >= s.lifecycleStartedCount.Load() {
				componentLog.Internal(ctx, "Skipping OnStop for lifecycle component that did not start")
				return nil
			}
			componentLog.Internal(ctx, "Stopping lifecycle component...")

			if err := component.OnStop(ctx); err != nil {
				return fmt.Errorf("stopping lifecycle component %q: %w", component.Name(), err)
			}

			componentLog.Internal(ctx, "Lifecycle component stopped successfully")
			return nil
		})
	}

	l.Internal(ctx, "Registered shutdown hooks for lifecycle components", logger_domain.Int("count", len(s.lifecycleComponents)))
}

// registerLifecycleHealthProbes registers health probes for lifecycle components. If a
// component implements HealthProbe, it adds the component to the health monitoring
// system.
//
// Takes container (*bootstrap.Container) which provides the health probe registration
// system.
func (s *SSRServer) registerLifecycleHealthProbes(container *bootstrap.Container) {
	if len(s.lifecycleComponents) == 0 {
		return
	}

	ctx, l := logger_domain.From(container.GetAppContext(), log)
	probeCount := 0
	for _, component := range s.lifecycleComponents {
		if probe, ok := component.(LifecycleHealthProbe); ok {
			adapter := &lifecycleProbeAdapter{
				component: component,
				probe:     probe,
			}

			container.AddCustomHealthProbe(adapter)
			probeCount++

			l.Internal(ctx, "Registered health probe for lifecycle component", logger_domain.String(logger_domain.FieldStrComponent, component.Name()))
		}
	}

	if probeCount > 0 {
		l.Internal(ctx, "Registered health probes for lifecycle components", logger_domain.Int("count", probeCount))
	}
}

// Option is a functional option used to customise the Piko server during initialisation.
type Option = bootstrap.Option

// Container is the Dependency Injection container that holds all application services. It
// is exposed for advanced use cases where direct access to a service is needed.
type Container = bootstrap.Container

// ConfigResolver enables integration with secret managers such as AWS Secrets Manager or
// HashiCorp Vault for custom configuration value resolution.
type ConfigResolver = config_domain.Resolver

// ComponentDefinition describes a PKC component that can be used in templates.
//
// Tag names must contain a hyphen (per Web Components specification) and must not shadow
// HTML element names or use reserved prefixes (piko:, pml-).
type ComponentDefinition = component_dto.ComponentDefinition

// OtlpConfig holds configuration for OpenTelemetry Protocol exporting. Pass to WithOTLP.
type OtlpConfig = config.OtlpConfig

// OtlpTLSConfig holds TLS settings for the OTLP exporter connection.
type OtlpTLSConfig = config.OtlpTLSConfig

// LoggerConfig holds settings for the application logger. Pass to WithLogger.
type LoggerConfig = logger_dto.Config

// LoggerIntegrationConfig enables a third-party logging integration (such as Sentry) in
// LoggerConfig.Integrations. The integration's adapter package must be imported, for
// example piko.sh/piko/wdk/logger/logger_integration_sentry.
type LoggerIntegrationConfig = logger_dto.IntegrationConfig

// LoggerSentryConfig holds the Sentry settings for a LoggerIntegrationConfig whose Type
// is "sentry".
type LoggerSentryConfig = logger_dto.SentryConfig

// StoragePresignConfig configures presigned URL support for storage operations. Pass to
// WithStoragePresign.
type StoragePresignConfig = config.StoragePresignConfig

// SecurityHeadersConfig configures HTTP security headers following OWASP best practices.
// Pass to WithSecurityHeaders.
type SecurityHeadersConfig = config.SecurityHeadersConfig

// CookieSecurityConfig holds secure defaults for HTTP cookies.
type CookieSecurityConfig = config.CookieSecurityConfig

// RateLimitConfig configures request rate limiting with trusted proxy support.
type RateLimitConfig = config.RateLimitConfig

// RateLimitTierConfig configures rate limits for a tier (global or actions).
type RateLimitTierConfig = config.RateLimitTierConfig

// SandboxConfig configures filesystem sandboxing for Piko internals.
type SandboxConfig = config.SandboxConfig

// ReportingConfig configures the Reporting-Endpoints HTTP header.
type ReportingConfig = config.ReportingConfig

// AWSKMSConfig holds settings for AWS Key Management Service.
type AWSKMSConfig = config.AWSKMSConfig

// GCPKMSConfig holds settings for Google Cloud Key Management Service.
type GCPKMSConfig = config.GCPKMSConfig

// SEOConfig holds settings for SEO artefact generation including sitemap.xml and
// robots.txt. Use WithSEO to provide this configuration.
type SEOConfig = config.SEOConfig

// SitemapConfig holds settings for sitemap.xml generation.
type SitemapConfig = config.SitemapConfig

// SitemapEntryDefaults provides default values for sitemap entries.
type SitemapEntryDefaults = config.SitemapEntryDefaults

// SitemapRouteRule assigns per-route SEO metadata (priority, changefreq, robots,
// exclusion) by matching a route-pattern glob, without editing pages.
type SitemapRouteRule = config.SitemapRouteRule

// SitemapChunkConfig defines a named sitemap chunk with its own sources.
type SitemapChunkConfig = config.SitemapChunkConfig

// SitemapURLInput is one URL entry supplied to a sitemap URL provider.
type SitemapURLInput = seo_dto.SitemapURLInput

// RouteSource is a build-time, in-process enumerator of the concrete URLs for a page
// whose dynamic route segment is not a content collection. Register one with
// WithRouteSource and bind a page to it with the p-route-source directive.
type RouteSource = seo_domain.RouteSource

// RouteSourceFunc adapts a bare closure to the RouteSource interface.
type RouteSourceFunc = seo_domain.RouteSourceFunc

// RouteContext carries a page's real route pattern and i18n configuration to a
// RouteSource so it can build localised URLs that match the served routes.
type RouteContext = seo_domain.RouteContext

// RouteURL is one concrete URL (with its per-URL SEO) enumerated by a RouteSource.
type RouteURL = seo_domain.RouteURL

// AlternateLink is one hreflang alternate link for a sitemap URL.
type AlternateLink = seo_dto.AlternateLink

// RobotsConfig holds settings for robots.txt generation.
type RobotsConfig = config.RobotsConfig

// RobotsRuleGroup holds a set of rules for one or more user agents.
type RobotsRuleGroup = config.RobotsRuleGroup

// AssetsConfig holds settings for image and video asset processing including
// transformation profiles, screen breakpoints, and default densities.
type AssetsConfig = config.AssetsConfig

// ImageAssetsConfig holds image-specific asset configuration.
type ImageAssetsConfig = config.ImageAssetsConfig

// VideoAssetsConfig holds video-specific asset configuration.
type VideoAssetsConfig = config.VideoAssetsConfig

// AssetTransformationStep represents a single transformation to apply to an asset.
type AssetTransformationStep = config.AssetTransformationStep

// WebsiteConfig defines the user-facing properties of the website being served, including
// theme, favicons, fonts, and i18n settings.
type WebsiteConfig = config.WebsiteConfig

// FaviconDefinition describes a single favicon link element for a website.
type FaviconDefinition = config.FaviconDefinition

// FontDefinition defines a font to be loaded by the website.
type FontDefinition = config.FontDefinition

// Translation represents a translatable string returned by r.T() and r.LT(). It supports
// variables and pluralisation, and implements fmt.Stringer.
type Translation = i18n_domain.Translation

// I18nConfig contains the internationalisation configuration for a website. It defines
// the supported locales, default locale, and URL strategy for i18n routing.
//
// Use I18nConfig when populating WebsiteConfig.I18n via WithWebsiteConfig. The framework
// derives per-page SEO metadata (canonical and hreflang alternates) automatically from
// the registered locale routes.
//
// Strategy values:
//   - "query-only": Single bare path; locale is read from a query parameter or detection
//     (e.g., /about?lang=fr).
//   - "prefix": All routes are prefixed with the locale (e.g., /en/about, /fr/about).
//   - "prefix_except_default": Only non-default locales get a prefix (e.g., /about,
//     /fr/about).
type I18nConfig = config.I18nConfig

// withEmbeddedDefaults prepends the embedded-runtime options when applicable.
//
// The defaults are prepended when a piko_embed-tagged build registered a payload and the
// run mode is production. Prepending means explicit user options still win (options apply
// in order, last writer wins), mirroring how the log-level default is applied.
// Development modes never pick the payload up, so a tagged binary run as dev keeps
// serving from files.
//
// Takes runMode (string) which is the requested run mode.
// Takes options ([]bootstrap.Option) which are the user's options.
//
// Returns []bootstrap.Option with the embedded defaults prepended when applicable.
func withEmbeddedDefaults(runMode string, options []bootstrap.Option) []bootstrap.Option {
	if runMode != RunModeProd {
		return options
	}
	fsys, manifest, ok := embedregistry.Payload()
	if !ok {
		return options
	}
	return append([]bootstrap.Option{
		bootstrap.WithEmbeddedPikoFolder(fsys),
		bootstrap.WithEmbeddedManifest(manifest),
		bootstrap.WithEmbeddedModuleName(embedregistry.ModuleName()),
	}, options...)
}

// withCoreRuntimeBuild prepends the option that picks the core runtime build for the run
// mode.
//
// It is set when the container is created, before any service exists, so the renderer and
// the router always agree on the build and the SRI hash in each page matches the bytes
// served.
//
// Takes runMode (string) which is the requested run mode.
// Takes options ([]bootstrap.Option) which are the other container options.
//
// Returns []bootstrap.Option with the build option prepended.
func withCoreRuntimeBuild(runMode string, options []bootstrap.Option) []bootstrap.Option {
	return append([]bootstrap.Option{bootstrap.WithCoreRuntimeBuild(coreRuntimeBuildFor(runMode))}, options...)
}

// coreRuntimeBuildFor returns the core runtime build a run mode sends.
//
// Takes runMode (string) which is the requested run mode.
//
// Returns daemon_frontend.CoreRuntimeBuild which is the minified build for production and
// the unminified build for every other mode.
func coreRuntimeBuildFor(runMode string) daemon_frontend.CoreRuntimeBuild {
	if build, found := coreRuntimeBuilds[runMode]; found {
		return build
	}
	return daemon_frontend.CoreRuntimeBuildDevelopment
}

// isRunMode reports whether mode names a run mode (prod, dev, dev-interpreted) rather
// than a generate mode (all, manifest, assets, sql).
//
// Takes mode (string) which is the requested run or generate mode.
//
// Returns bool which is true when mode is a run mode.
func isRunMode(mode string) bool {
	switch mode {
	case RunModeProd, RunModeDev, RunModeDevInterpreted:
		return true
	default:
		return false
	}
}

// isGenerateMode recognises all, manifest, assets, sql and schemas.
//
// Takes mode (string) which is the requested generate mode.
//
// Returns bool which is true when mode is a generate mode.
func isGenerateMode(mode string) bool {
	switch mode {
	case GenerateModeAll, GenerateModeManifest, GenerateModeAssets, GenerateModeSQL, GenerateModeSchemas:
		return true
	default:
		return false
	}
}

// seoProductionSignal reports whether a mode says the build is for production, and
// returns nil when the mode says nothing about it.
//
// Takes mode (string) which is the requested run or generate mode.
//
// Returns *bool which is the production signal, or nil when the mode carries none.
func seoProductionSignal(mode string) *bool {
	if !isRunMode(mode) {
		return nil
	}
	return new(mode == RunModeProd)
}

// New creates an SSR server with a default router.
//
// Explicit options override defaults from PIKO_LOG_LEVEL, PIKO_PORT,
// PIKO_HEALTH_PROBE_PORT and PIKO_DWARF_LINE_DIRECTIVES. The server resolves its website
// configuration at startup.
//
// Takes opts (...bootstrap.Option) which configure the server.
//
// Returns *SSRServer which is ready to configure or run.
func New(opts ...bootstrap.Option) *SSRServer {
	environmentOptions, err := environmentDefaultOptions(os.Getenv)
	if err != nil {
		ctx, l := logger_domain.From(context.Background(), log)
		l.Warn(ctx, "Ignoring an invalid environment variable", logger_domain.Error(err))
	}
	opts = append(environmentOptions, opts...)
	overrideOptions, err := environmentOverrideOptions(os.Getenv)
	if err != nil {
		ctx, l := logger_domain.From(context.Background(), log)
		l.Warn(ctx, "Ignoring an invalid environment variable", logger_domain.Error(err))
	}
	opts = append(opts, overrideOptions...)
	server := SSRServer{}
	server.AppRouter = chi.NewRouter()
	server.options = opts
	return &server
}

// RunHeadless bootstraps Piko's global services for headless use cases such as CLI tools,
// import scripts, background workers, and microservices.
//
// This initialises the framework's service container (image processing, storage, cache,
// persistence) without starting an HTTP server, loading configuration files, or setting
// up frontend assets. Call this before any code that uses framework services via global
// access functions (e.g., media.GetImageDimensions, storage.GetDefaultService).
//
// Takes opts (...Option) which configure providers, identical to New.
//
// Returns *bootstrap.Container which provides direct service access if needed.
// Returns error when provider configuration is invalid.
//
// Example:
//
//	container, err := piko.RunHeadless(
//		persistence.WithDriver(sqlite.New(sqlite.Config{})),
//		piko.WithImageProvider("imaging", imagingProvider),
//		piko.WithStorageProvider("media", diskProvider),
//	)
//	if err != nil {
//		log.Fatal(err)
//	}
//
//	// Framework services are now available globally
//	width, height, err := media.GetImageDimensions(ctx, reader)
func RunHeadless(opts ...Option) (*bootstrap.Container, error) {
	return bootstrap.InitialiseHeadless(opts...)
}

// InitialiseForTesting initialises Piko's global services with minimal dependencies
// suitable for unit and integration tests.
//
// Creates a fully mocked Piko environment with:
//   - In-memory cache provider (no Redis/external cache required)
//   - In-memory storage provider (no S3/disk writes)
//   - In-memory registry (no metadata.db SQLite file created)
//   - Mock email provider (no actual emails sent)
//   - Mock email template service
//   - Mock image transformer (no actual image processing)
//   - In-memory event bus
//
// This keeps tests:
//   - Fast (no I/O operations)
//   - Isolated (no shared state between tests)
//   - Portable (no external dependencies)
//   - Clean (no persistent state or files created)
//
// Takes opts (...Option) which configure the container exactly as the application does.
// Pass the same WithValidator the application uses, otherwise `validate:"..."` tags stay
// inert under test while the served application enforces them, and an action can pass its
// tests yet answer 422 in production.
//
// Returns *bootstrap.Container which can be used to access services or for cleanup.
//
// Example usage:
//
//	func TestMain(m *testing.M) {
//	    piko.InitialiseForTesting(piko.WithValidator(validation_provider_playground.NewValidator()))
//	    os.Exit(m.Run())
//	}
//
// This initialisation is lightweight and does not start the full daemon. It provides a
// complete mocked Piko environment suitable for testing. Tests should defer cleanup of
// any resources if needed.
func InitialiseForTesting(opts ...Option) *bootstrap.Container {
	mockProvider := email_provider_mock.NewMockEmailProvider()

	return bootstrap.InitialiseForTesting(mockProvider, email_dto.EmailNameDefault, opts...)
}

// performGlobalSetup sets up global services and registers custom modules.
//
// Takes container (*bootstrap.Container) which holds the resolved server configuration
// and custom frontend modules.
// Takes devMode (bool) which enables development-specific module setup.
//
// Returns error when logger setup fails, directory creation fails, or module registration
// fails.
func performGlobalSetup(ctx context.Context, container *bootstrap.Container, devMode bool) error {
	serverConfig := container.GetServerConfig()
	if err := logger.Apply(bootstrap.NewOtelSetupConfig(serverConfig)); err != nil {
		return fmt.Errorf("failed to apply logger configuration: %w", err)
	}
	if loggerShutdown := logger.GetShutdownFunc(); loggerShutdown != nil {
		shutdown.Register(ctx, "Logger", loggerShutdown)
	}

	baseDir := "."
	if serverConfig.Paths.BaseDir != nil {
		baseDir = *serverConfig.Paths.BaseDir
	}

	if container == nil || !container.IsEmbeddedMode() {
		if err := ensurePikoInternalDir(baseDir, config.PikoInternalPath); err != nil {
			return fmt.Errorf("ensuring piko internal directory: %w", err)
		}
	}

	if err := container.FrameworkAssets().InitAssetStore(ctx); err != nil {
		return fmt.Errorf("failed to initialise embedded asset store: %w", err)
	}

	if container != nil {
		if err := setupFrontendModules(ctx, container, devMode); err != nil {
			return err
		}
	}

	return nil
}

// setupFrontendModules configures frontend SRI, custom modules, and module HTML from the
// container.
//
// Takes container (*bootstrap.Container) which provides frontend module configuration.
// Takes devMode (bool) which enables development-specific module setup.
//
// Returns error when a custom frontend module fails to register.
func setupFrontendModules(ctx context.Context, container *bootstrap.Container, devMode bool) error {
	ctx, l := logger_domain.From(ctx, log)

	if devMode {
		container.FrameworkAssets().SetSRIEnabled(false)
	} else {
		container.FrameworkAssets().SetSRIEnabled(container.IsSRIEnabled())
	}
	for name, module := range container.GetCustomFrontendModules() {
		if err := container.FrameworkAssets().RegisterCustomModule(ctx, name, module.Content, module.ETag); err != nil {
			return fmt.Errorf("failed to register custom frontend module %q: %w", name, err)
		}
	}

	preloadHTML, scriptHTML, configHTML := container.FrameworkAssets().GenerateModuleHTML(
		container.CoreRuntimeBuild(),
		container.GetFrontendModules(),
		container.GetCustomFrontendModules(),
	)
	container.FrameworkAssets().SetModuleHTML(preloadHTML, scriptHTML, configHTML)

	if preloadHTML != "" || scriptHTML != "" {
		l.Internal(ctx, "Frontend modules configured",
			logger_domain.Int("builtin_count", len(container.GetFrontendModules())),
			logger_domain.Int("custom_count", len(container.GetCustomFrontendModules())))
	}

	return nil
}

// ensurePikoInternalDir creates the .piko internal directory using a sandboxed filesystem
// operation.
//
// Takes baseDir (string) which is the project root directory.
// Takes internalPath (string) which is the relative path for the internal directory.
//
// Returns error when sandbox creation or directory creation fails.
func ensurePikoInternalDir(baseDir, internalPath string) error {
	factory, factoryErr := safedisk.NewCLIFactory(baseDir)
	if factoryErr != nil {
		return fmt.Errorf("could not create sandbox factory for .piko directory: %w", factoryErr)
	}

	sandbox, err := factory.Create("piko-internal-dir", baseDir, safedisk.ModeReadWrite)
	if err != nil {
		return fmt.Errorf("could not create sandbox for .piko directory: %w", err)
	}
	defer func() { _ = sandbox.Close() }()

	if err := sandbox.MkdirAll(internalPath, dirPermOwnerRWX); err != nil {
		return fmt.Errorf("could not create .piko directory: %w", err)
	}
	return nil
}

// environmentDefaultOptions reads default server options from the environment.
//
// A malformed variable does not prevent other defaults from being read.
//
// Takes lookup (func(string) string) which reads an environment variable, returning empty
// when it is unset.
//
// Returns []bootstrap.Option which holds the defaults that explicit options override.
// Returns error which joins errInvalidEnvironmentValue errors for malformed variables.
func environmentDefaultOptions(lookup func(string) string) ([]bootstrap.Option, error) {
	var options []bootstrap.Option
	var problems []error
	if level := lookup("PIKO_LOG_LEVEL"); level != "" {
		options = append(options, bootstrap.WithLogLevel(level))
	}

	for _, portVariable := range []struct {
		apply func(int) bootstrap.Option
		name  string
	}{
		{apply: bootstrap.WithPort, name: envPort},
		{apply: bootstrap.WithHealthProbePort, name: envHealthProbePort},
	} {
		port, present, err := environmentPort(lookup, portVariable.name)
		switch {
		case err != nil:
			problems = append(problems, err)
		case present:
			options = append(options, portVariable.apply(port))
		}
	}

	if rawDwarf := strings.TrimSpace(lookup(envDwarfLineDirectives)); rawDwarf != "" {
		enabled, err := strconv.ParseBool(rawDwarf)
		if err != nil {
			problems = append(problems, fmt.Errorf("%w: %s=%q is not a boolean: %w", errInvalidEnvironmentValue, envDwarfLineDirectives, rawDwarf, err))
		} else {
			options = append(options, bootstrap.WithExperimentalDwarfLineDirectives(enabled))
		}
	}

	options, problems = appendSchemaCompatibility(options, problems, lookup, envSchemasCompatibility)
	options, problems = appendCacheEnvironmentOptions(options, problems, lookup)
	return options, errors.Join(problems...)
}

// environmentOverrideOptions reads the variables that a piko CLI flag sets for one
// invocation. They are applied after every explicit option, so the flag wins.
//
// Takes lookup (func(string) string) which reads an environment variable.
//
// Returns []bootstrap.Option which holds the overrides.
// Returns error which wraps errInvalidEnvironmentValue for a malformed variable.
func environmentOverrideOptions(lookup func(string) string) ([]bootstrap.Option, error) {
	options, problems := appendSchemaCompatibility(nil, nil, lookup, envSchemasCompatibilityOverride)
	return options, errors.Join(problems...)
}

// appendSchemaCompatibility appends the schema compatibility mode a variable names.
//
// Takes options ([]bootstrap.Option) which receives the option.
// Takes problems ([]error) which receives a parse failure.
// Takes lookup (func(string) string) which reads an environment variable.
// Takes name (string) which names the variable.
//
// Returns []bootstrap.Option which holds options with the mode appended when set.
// Returns []error which holds problems with any parse failure appended.
func appendSchemaCompatibility(options []bootstrap.Option, problems []error, lookup func(string) string, name string) ([]bootstrap.Option, []error) {
	rawMode := strings.TrimSpace(lookup(name))
	if rawMode == "" {
		return options, problems
	}
	mode, err := schemagen_dto.ParseCompatibilityMode(rawMode)
	if err != nil {
		return options, append(problems, fmt.Errorf("%w: %s: %w", errInvalidEnvironmentValue, name, err))
	}
	return append(options, bootstrap.WithSchemaCompatibilityMode(mode)), problems
}

// appendCacheEnvironmentOptions appends the cache settings the environment supplies.
//
// Takes options ([]bootstrap.Option) which receives the options.
// Takes problems ([]error) which receives parse failures.
// Takes lookup (func(string) string) which reads an environment variable.
//
// Returns []bootstrap.Option which holds options with the cache settings appended.
// Returns []error which holds problems with any parse failures appended.
func appendCacheEnvironmentOptions(options []bootstrap.Option, problems []error, lookup func(string) string) ([]bootstrap.Option, []error) {
	for _, variable := range []struct {
		apply func(bool) bootstrap.Option
		name  string
	}{
		{apply: bootstrap.WithTypeCacheCompression, name: envTypeCacheCompression},
		{apply: bootstrap.WithAnnotationCacheCompression, name: envAnnotationCacheCompression},
	} {
		raw := strings.TrimSpace(lookup(variable.name))
		if raw == "" {
			continue
		}
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			problems = append(problems, fmt.Errorf("%w: %s=%q is not a boolean: %w", errInvalidEnvironmentValue, variable.name, raw, err))
			continue
		}
		options = append(options, variable.apply(enabled))
	}
	for _, variable := range []struct {
		apply func(int) bootstrap.Option
		name  string
	}{
		{apply: bootstrap.WithAnnotationCacheMaxStringBytes, name: envAnnotationCacheMaxStringBytes},
		{apply: bootstrap.WithAnnotationCacheMaxDepth, name: envAnnotationCacheMaxDepth},
	} {
		raw := strings.TrimSpace(lookup(variable.name))
		if raw == "" {
			continue
		}
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			problems = append(problems, fmt.Errorf("%w: %s=%q is not a non-negative number", errInvalidEnvironmentValue, variable.name, raw))
			continue
		}
		options = append(options, variable.apply(value))
	}
	return options, problems
}

// environmentPort reads a TCP port from an environment variable.
//
// Takes lookup (func(string) string) which reads an environment variable.
// Takes name (string) which names the variable.
//
// Returns int which is the port from 0 to 65535, or zero if there is no valid port.
// Returns bool which reports whether the variable contains a valid port.
// Returns error which wraps errInvalidEnvironmentValue for a nonblank invalid value.
func environmentPort(lookup func(string) string, name string) (int, bool, error) {
	rawPort := strings.TrimSpace(lookup(name))
	if rawPort == "" {
		return 0, false, nil
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil {
		return 0, false, fmt.Errorf("%w: %s=%q is not a number: %w", errInvalidEnvironmentValue, name, rawPort, err)
	}
	if port < 0 || port > maxPort {
		return 0, false, fmt.Errorf("%w: %s=%q is not a port from 0 to %d", errInvalidEnvironmentValue, name, rawPort, maxPort)
	}
	return port, true, nil
}

// bannerURL builds the URL the startup banner shows for a bound listener.
//
// A wildcard host such as [::] or 0.0.0.0 is shown as localhost, so the URL can be opened
// as it is. Whether the listener is exposed is judged from the raw address.
//
// Takes tlsEnabled (bool) which selects https over http.
// Takes address (string) which is the host:port the listener bound to.
//
// Returns string which is the URL to show.
func bannerURL(tlsEnabled bool, address string) string {
	return fmt.Sprintf("%s://%s", daemon_domain.BannerScheme(tlsEnabled), daemon_domain.BannerServerAddress(address))
}
