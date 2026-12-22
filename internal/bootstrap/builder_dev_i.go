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
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/daemon/daemon_adapters"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/lifecycle/lifecycle_adapters"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/monitoring/monitoring_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/templater/templater_adapters"
	"piko.sh/piko/internal/templater/templater_domain"
)

// interpretedDaemonBuilder holds the state and logic needed to build the daemon in
// interpreted development mode.
type interpretedDaemonBuilder struct {
	// services holds the request-path services, resolved once and shared with the router.
	services *requestPathServices

	// registryService provides access to the template registry for builds and routing.
	registryService registry_domain.RegistryService

	// orchestratorService manages starting and stopping services for the daemon.
	orchestratorService orchestrator_domain.OrchestratorService

	// i18nService provides translation and locale handling for templates.
	i18nService i18n_domain.Service

	// renderer handles HTML template rendering for the daemon.
	renderer render_domain.RenderService

	// renderRegistry holds the registry used to flush data loaders.
	renderRegistry render_domain.RegistryPort

	// coordinatorService manages project builds and caching for interpreted mode.
	coordinatorService coordinator_domain.CoordinatorService

	// runner runs manifest templates for page and email rendering.
	runner templater_domain.ManifestRunnerPort

	// publisher applies every build, from the initial one on, to the runner and router.
	publisher *lifecycle_domain.GenerationPublisher

	// templaterService provides template rendering with hot-swappable runners.
	templaterService templater_domain.TemplaterService

	// resolver provides module path lookup and module name retrieval.
	resolver resolver_domain.ResolverPort

	// routerManager builds the routers each published generation serves.
	routerManager *daemon_adapters.RouterManager

	// buildOrchestrator creates and installs interpreted runners from build results.
	buildOrchestrator *lifecycle_adapters.InterpretedBuildOrchestrator

	// devEventBroadcaster sends build-complete events to connected browsers via SSE. Created
	// at build time and shared between the lifecycle service and the router.
	devEventBroadcaster *daemon_adapters.DevEventBroadcaster

	// devAPIHandler serves the /_piko/dev/api/* REST endpoints for the dev tools overlay
	// widget.
	devAPIHandler *daemon_adapters.DevAPIHandler

	// c is the dependency injection container for retrieving services.
	c *Container

	// dependencies holds external dependencies from the application layer.
	dependencies *Dependencies

	// interpreterPool provides a pool of interpreters for JIT compilation.
	interpreterPool templater_domain.InterpreterPoolPort

	// entryPoints stores the entry points found for the daemon, handed to the lifecycle
	// service as its initial set.
	entryPoints []annotator_dto.EntryPoint

	// mu guards the builder's shared state during concurrent operations.
	mu sync.RWMutex
}

// build assembles the daemon by calling helper methods in sequence.
//
// Returns daemon_domain.DaemonService which is the fully assembled daemon ready for use.
// Returns error when service setup, template building, or the initial build fails.
func (b *interpretedDaemonBuilder) build(ctx context.Context) (daemon_domain.DaemonService, error) {
	_, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Assembling daemon for INTERPRETED DEVELOPMENT mode (Alpha)...")
	b.c.useDevelopmentTypeBuilds()

	if err := b.resolveServices(ctx); err != nil {
		return nil, fmt.Errorf("resolving interpreted mode services: %w", err)
	}

	ensureTypeDefinitions(ctx, b.c)

	b.prepareProviders(ctx)

	buildService, err := b.assembleBuildService()
	if err != nil {
		return nil, err
	}

	l.Internal(ctx, "Performing initial asset seeding and processing...")
	result, err := buildService.RunBuild(ctx)
	if err != nil {
		return nil, fmt.Errorf("initial asset seeding and processing failed: %w", err)
	}
	summary := lifecycle_adapters.FormatBuildSummary(result)
	_, _ = fmt.Fprint(os.Stderr, summary)

	if result.HasFailures() {
		return nil, fmt.Errorf("initial asset seeding failed: %w: %s", lifecycle_domain.ErrBuildHasFailures, result.FailureSummary())
	}
	l.Internal(ctx, "Initial asset pipeline complete.")

	if err := b.buildTemplaterAndRunner(); err != nil {
		return nil, fmt.Errorf("building templater and runner for interpreted mode: %w", err)
	}

	enableDevProfilingPortFallback(b.c)
	b.wireMonitoringInspectors()

	if err := b.buildRouter(ctx); err != nil {
		return nil, fmt.Errorf("building router for interpreted mode: %w", err)
	}

	if err := b.triggerInitialBuild(ctx); err != nil {
		return nil, fmt.Errorf("initial blocking JIT build failed: %w", err)
	}

	return b.buildFinalDaemon(ctx)
}

// assembleBuildService constructs the lifecycle build service from the container's
// resolved dependencies.
//
// Dev-i serves pages itself without running the runtime start-up tasks, so its build also
// seeds captcha init scripts.
//
// Returns lifecycle_domain.BuilderAdapter which is ready to run an initial asset seeding
// pass.
// Returns error when the event bus or sandbox factory cannot be resolved.
func (b *interpretedDaemonBuilder) assembleBuildService() (lifecycle_domain.BuilderAdapter, error) {
	bridge := b.c.GetArtefactBridge()
	eventBus, err := b.c.GetEventBus()
	if err != nil {
		return nil, fmt.Errorf("getting event bus for interpreted build service: %w", err)
	}

	factory, err := b.c.GetSandboxFactory()
	if err != nil {
		return nil, fmt.Errorf("getting sandbox factory for interpreted build service: %w", err)
	}

	var opts []lifecycle_adapters.BuildServiceOption
	if b.services.captcha != nil {
		opts = append(opts, lifecycle_adapters.WithCaptchaSeeding(b.services.captcha))
	}

	return lifecycle_adapters.NewBuildService(
		&b.c.websiteConfig,
		NewLifecyclePathsConfig(&b.c.serverConfig),
		b.registryService,
		b.orchestratorService,
		bridge,
		eventBus,
		b.renderer,
		b.resolver,
		b.c.externalComponents,
		factory,
		append([]lifecycle_adapters.BuildServiceOption{lifecycle_adapters.WithFrameworkAssets(b.c.FrameworkAssets())}, opts...)...,
	), nil
}

// resolveServices fills the builder with all needed service dependencies by requesting
// them from the DI container.
//
// Returns error when any service resolution or setup step fails.
func (b *interpretedDaemonBuilder) resolveServices(ctx context.Context) error {
	if err := b.resolveCoreServices(); err != nil {
		return fmt.Errorf("resolving core services: %w", err)
	}
	if err := b.setupCoordinatorOverrides(); err != nil {
		return fmt.Errorf("setting up coordinator overrides: %w", err)
	}
	if err := b.resolveGeneratorAndCoordinator(); err != nil {
		return fmt.Errorf("resolving generator and coordinator: %w", err)
	}
	if err := b.resolveRenderingServices(ctx); err != nil {
		return fmt.Errorf("resolving rendering services: %w", err)
	}
	if err := b.resolveResolverService(); err != nil {
		return fmt.Errorf("resolving resolver service: %w", err)
	}

	return nil
}

// wireMonitoringInspectors connects the orchestrator and registry inspectors to the
// monitoring service if monitoring is enabled, then starts the service.
func (b *interpretedDaemonBuilder) wireMonitoringInspectors() {
	wireMonitoringInspectors(b.c, b.renderRegistry)
}

// resolveCoreServices resolves the core services needed for interpreted mode.
//
// Returns error when the registry, orchestrator, or i18n service cannot be obtained from
// the container.
func (b *interpretedDaemonBuilder) resolveCoreServices() error {
	var err error
	b.registryService, err = b.c.GetRegistryService()
	if err != nil {
		return fmt.Errorf("failed to get registry service for interpreted mode: %w", err)
	}
	b.orchestratorService, err = b.c.GetOrchestratorService()
	if err != nil {
		return fmt.Errorf("failed to get orchestrator service for interpreted mode: %w", err)
	}
	b.c.ScheduleGCTasks()
	b.i18nService, err = b.c.GetI18nService()
	if err != nil {
		return fmt.Errorf("failed to get i18n service for interpreted mode: %w", err)
	}
	return nil
}

// setupCoordinatorOverrides configures the daemon's annotator and source index.
//
// Returns error when the interpreted annotator service cannot be created.
func (b *interpretedDaemonBuilder) setupCoordinatorOverrides() error {
	if err := b.createInterpretedAnnotatorService(); err != nil {
		return fmt.Errorf("failed to create interpreted annotator service: %w", err)
	}
	b.c.UseSourceIndex()
	return nil
}

// resolveGeneratorAndCoordinator initialises the generator and obtains the coordinator
// for interpreted builds.
//
// Generator setup creates the dist package placeholder and reports configuration errors
// before startup.
//
// Returns error when either service cannot be created or fetched from the container.
func (b *interpretedDaemonBuilder) resolveGeneratorAndCoordinator() error {
	if _, err := b.c.GetGeneratorService(); err != nil {
		return fmt.Errorf("failed to get generator service for interpreted mode: %w", err)
	}
	var err error
	b.coordinatorService, err = b.c.GetCoordinatorService()
	if err != nil {
		return fmt.Errorf("failed to get coordinator service for interpreted mode: %w", err)
	}
	return nil
}

// resolveRenderingServices configures the renderer, render registry and request services
// for this daemon.
//
// Resetting the interpreted services closes their resources.
//
// Returns error when a required request-path service cannot be created.
func (b *interpretedDaemonBuilder) resolveRenderingServices(ctx context.Context) error {
	b.renderer = b.c.GetRenderer()
	b.renderRegistry = b.c.GetRenderRegistry()
	services, err := b.c.resolveRequestPathServices(ctx)
	if err != nil {
		return fmt.Errorf("resolving request-path services: %w", err)
	}
	b.c.registerResettableCloser("InterpretedRequestPathServices", services.Close)
	b.services = services
	return nil
}

// resolveResolverService sets up the resolver service for the daemon builder.
//
// Returns error when the resolver cannot be obtained.
func (b *interpretedDaemonBuilder) resolveResolverService() error {
	var err error
	b.resolver, err = b.c.GetResolver()
	if err != nil {
		return fmt.Errorf("failed to get resolver for interpreted mode: %w", err)
	}
	return nil
}

// createInterpretedAnnotatorService creates an annotator with warning-level compile
// logging.
//
// Returns error when the resolver, reader, processor, or service instance cannot be
// created.
func (b *interpretedDaemonBuilder) createInterpretedAnnotatorService() error {
	resolver, err := b.c.GetResolver()
	if err != nil {
		return fmt.Errorf("getting resolver for annotator: %w", err)
	}
	fsReader, err := b.c.createAnnotatorFSReader(deref(b.c.serverConfig.Paths.BaseDir, "."))
	if err != nil {
		return fmt.Errorf("creating annotator reader: %w", err)
	}
	annotatorService, err := b.c.createAnnotatorServiceInstance(resolver, fsReader, b.c.annotatorProfile())
	if err != nil {
		return fmt.Errorf("creating annotator service instance: %w", err)
	}
	b.c.annotatorServiceOverride, b.c.annotatorComponentFacts = annotatorService, annotatorService
	return nil
}

// prepareProviders sets up the interpreter pool for the just-in-time compilation
// pipeline.
func (b *interpretedDaemonBuilder) prepareProviders(ctx context.Context) {
	_, l := logger_domain.From(ctx, log)
	b.interpreterPool = b.dependencies.InterpreterPool

	if b.interpreterPool == nil {
		l.Warn(ctx, "No interpreter pool provided; interpreted mode may not function correctly")
	} else {
		l.Internal(ctx, "Interpreter pool configured from provider")
	}
}

// buildTemplaterAndRunner creates the core JIT templating engine.
//
// Returns error when the absolute project root path cannot be found.
func (b *interpretedDaemonBuilder) buildTemplaterAndRunner() error {
	projectRoot, err := filepath.Abs(deref(b.c.serverConfig.Paths.BaseDir, "."))
	if err != nil {
		return fmt.Errorf("failed to get absolute project root: %w", err)
	}

	defaultLocale := deref(b.c.serverConfig.I18nDefaultLocale, "en")

	orchFactory, orchFactoryErr := b.c.GetSandboxFactory()
	if orchFactoryErr != nil {
		return fmt.Errorf("getting sandbox factory for interpreted build orchestrator: %w", orchFactoryErr)
	}

	moduleName := b.resolver.GetModuleName()
	emission, err := b.c.newInterpretedEmission(b.resolver.GetBaseDir(), moduleName)
	if err != nil {
		return fmt.Errorf("creating interpreted emission: %w", err)
	}
	b.buildOrchestrator = lifecycle_adapters.NewInterpretedBuildOrchestrator(
		&lifecycle_adapters.InterpretedBuildOrchestratorDependencies{
			InterpreterPool:     b.interpreterPool,
			Emission:            emission,
			InterpreterProvider: b.dependencies.InterpreterProvider,
			Clock:               nil,
			I18nService:         b.i18nService,
			WebsiteConfig:       b.c.websiteConfig,
			PathsConfig:         NewGeneratorPathsConfig(&b.c.serverConfig),
			I18nDefaultLocale:   defaultLocale,
			ModuleName:          moduleName,
			ProjectRoot:         projectRoot,
			SandboxFactory:      orchFactory,
			JITCompileTimeout:   0,
		},
	)

	b.runner = templater_adapters.NewInterpretedManifestRunner(
		b.i18nService,
		nil,
		b.buildOrchestrator,
		defaultLocale,
	)

	b.templaterService = templater_domain.NewTemplaterService(
		b.runner,
		templater_adapters.NewDrivenRenderer(b.renderer),
		b.i18nService,
	)

	b.c.SetEmailTemplateService(templater_domain.NewEmailTemplateService(
		b.runner,
		templater_adapters.NewDrivenRenderer(b.renderer),
	))

	return b.setupPdfWriter()
}

// setupPdfWriter configures the PDF writer service with font entries and metrics for
// interpreted mode.
//
// Returns error when font metrics cannot be created.
func (b *interpretedDaemonBuilder) setupPdfWriter() error {
	return setupPdfWriterService(b.c, b.runner, "interpreted mode")
}

// buildRouter creates the router manager which handles dynamic route loading and prepares
// the final wrapped http.Handler.
//
// The router manager must receive the same request path services as the compiled router
// (auth provider and guard, analytics, rate limiting, storage handlers, the action
// response cache and the release identity), so dev and production enforce the same rules.
//
// Returns error when the rate limit service cannot be created.
func (b *interpretedDaemonBuilder) buildRouter(ctx context.Context) error {
	b.setupDevEventBroadcaster()

	if b.c.IsDevWidgetEnabled() {
		systemCollector := monitoring_domain.NewSystemCollector()
		systemCollector.Start(b.c.GetAppContext())
		b.c.registerResettableCloser("DevSystemCollector", func(context.Context) error {
			systemCollector.Stop()
			return nil
		})
		if b.devEventBroadcaster != nil {
			b.devEventBroadcaster.SetSystemStatsProvider(systemCollector)
			b.devEventBroadcaster.SetOrchestratorInspector(b.c.GetOrchestratorInspector())
		}
		b.devAPIHandler = daemon_adapters.NewDevAPIHandler(
			systemCollector,
			b.c.GetOrchestratorInspector(),
		)
		b.wireDevAPIOptionalDependencies(ctx)
	}

	managerConfig, err := b.newRouterManagerConfig()
	if err != nil {
		return err
	}
	routerManager := daemon_adapters.NewRouterManager(managerConfig)
	b.routerManager = routerManager
	b.c.registerResettableCloser("InterpretedRouterManager", func(_ context.Context) error {
		routerManager.Close()
		return nil
	})

	return nil
}

// newRouterManagerConfig assembles the router manager configuration with the same
// request-path services the compiled router installs.
//
// Returns *daemon_adapters.RouterManagerConfig which configures the router manager.
// Returns error when the request-path services have not been resolved.
func (b *interpretedDaemonBuilder) newRouterManagerConfig() (*daemon_adapters.RouterManagerConfig, error) {
	if b.services == nil {
		return nil, errRequestPathServicesUnresolved
	}
	return &daemon_adapters.RouterManagerConfig{
		RouterConfig:  b.buildRouterConfig(),
		RouteSettings: buildRouteSettings(&b.c.serverConfig),
		CSPConfig:     buildCSPRuntimeConfig(b.c),
		Dependencies: &daemon_domain.HTTPHandlerDependencies{
			Templater: b.templaterService,
		},
		CSRFService:            b.services.csrf,
		SiteSettings:           &b.c.websiteConfig,
		Actions:                b.c.GetActionRegistry(),
		CacheMiddleware:        nil,
		RegistryService:        b.services.registry,
		VariantGenerator:       b.services.variantGenerator,
		AppRouter:              b.dependencies.AppRouter,
		AuthGuardConfig:        b.services.authGuardConfig,
		AuthProvider:           b.services.authProvider,
		AnalyticsService:       b.services.analytics,
		CaptchaService:         b.services.captcha,
		SpamDetectService:      b.services.spamDetect,
		ArtefactCache:          b.services.artefactCache,
		ActionResponseCache:    b.services.actionResponseCache,
		PresignDownloadHandler: b.services.presignDownload,
		PresignUploadHandler:   b.services.presignUpload,
		PublicDownloadHandler:  b.services.publicDownload,
		RateLimitService:       b.services.rateLimit,
		RateLimitConfig:        NewRateLimitValues(&b.c.serverConfig.Security.RateLimit),
		InstanceRelease:        b.services.instanceRelease,
	}, nil
}

// setupDevEventBroadcaster creates the dev event broadcaster if dev widget or hot-reload
// mode is enabled, and registers it for shutdown cleanup.
func (b *interpretedDaemonBuilder) setupDevEventBroadcaster() {
	if b.c.IsDevWidgetEnabled() || b.c.IsDevHotreloadEnabled() {
		broadcaster := daemon_adapters.NewDevEventBroadcaster()
		b.devEventBroadcaster = broadcaster
		b.c.registerResettableCloser("DevEventBroadcaster", func(_ context.Context) error {
			return broadcaster.Close()
		})
	}
}

// wireDevAPIOptionalDependencies attaches optional monitoring providers to the dev API
// handler.
func (b *interpretedDaemonBuilder) wireDevAPIOptionalDependencies(ctx context.Context) {
	wireDevAPIOptionalDependencies(ctx, b.c, b.devAPIHandler, b.devEventBroadcaster)
}

// buildRouterConfig constructs the typed RouterConfig for the HTTP router.
//
// Returns *daemon_domain.RouterConfig which contains the assembled router settings.
func (b *interpretedDaemonBuilder) buildRouterConfig() *daemon_domain.RouterConfig {
	return b.c.newRouterConfig(b.c.GetAppContext(), b.devRouterHandlers(), true)
}

// devRouterHandlers collects dev-i's dev handlers, leaving out any that were not created.
//
// Returns devRouterHandlers which holds the handlers.
func (b *interpretedDaemonBuilder) devRouterHandlers() devRouterHandlers {
	var handlers devRouterHandlers
	if b.devEventBroadcaster != nil {
		handlers.eventsBroadcaster = b.devEventBroadcaster
	}
	if b.devAPIHandler != nil {
		handlers.apiHandler = b.devAPIHandler
	}
	if b.c.IsDevWidgetEnabled() {
		if interpRunner, ok := b.runner.(*templater_adapters.InterpretedManifestRunner); ok {
			handlers.previewHandler = daemon_adapters.NewDevPreviewHandler(
				templater_adapters.NewInterpretedManifestStoreView(interpRunner),
				b.runner,
				templater_adapters.NewDrivenRenderer(b.renderer),
				b.c.GetEmailTemplateService(),
				b.c.GetPdfWriterService(),
				b.renderRegistry,
				b.c.FrameworkAssets().GetDevWidgetHTML(),
			)
		}
	}
	return handlers
}

// buildFinalDaemon builds the final daemon service with all its parts, including the file
// watcher and live-reloading services.
//
// Returns daemon_domain.DaemonService which is the fully configured daemon.
// Returns error when the file system watcher cannot be started or when building the
// daemon parts fails.
func (b *interpretedDaemonBuilder) buildFinalDaemon(ctx context.Context) (daemon_domain.DaemonService, error) {
	factory, err := b.c.GetSandboxFactory()
	if err != nil {
		return nil, fmt.Errorf("getting sandbox factory for interpreted mode watcher: %w", err)
	}

	replaceClosure := b.c.devReplaceClosureWatch()
	buildDependencies := func(fsWatcher lifecycle_domain.FileSystemWatcher) (*daemon_domain.DaemonServiceDependencies, error) {
		return b.buildInterpretedDaemonDependencies(ctx, fsWatcher)
	}
	return buildDaemonWithWatcher(ctx, "interpreted mode", factory, b.c.sourceIndex, replaceClosure, buildDependencies)
}

// buildInterpretedDaemonDependencies creates the daemon service dependencies' struct.
//
// Takes fsWatcher (lifecycle_domain.FileSystemWatcher) which monitors for file system
// changes.
//
// Returns *daemon_domain.DaemonServiceDependencies which contains all configured
// dependencies for the daemon service.
// Returns error when health probe server setup fails.
func (b *interpretedDaemonBuilder) buildInterpretedDaemonDependencies(ctx context.Context, fsWatcher lifecycle_domain.FileSystemWatcher) (*daemon_domain.DaemonServiceDependencies, error) {
	_, l := logger_domain.From(ctx, log)
	seoService, err := b.c.GetSEOService()
	if err != nil {
		l.Internal(ctx, "Failed to initialise SEO service, continuing without SEO features", logger_domain.Error(err))
		seoService = nil
	}

	healthServer, healthRouter, drainSignaller, err := setupHealthProbeServer(b.c)
	if err != nil {
		return nil, fmt.Errorf("failed to setup health probe server: %w", err)
	}

	lifecycleService, err := b.buildLifecycleService(fsWatcher)
	if err != nil {
		return nil, err
	}

	appCtx := b.c.GetAppContext()
	if err := lifecycleService.Start(appCtx); err != nil {
		return nil, fmt.Errorf("failed to start lifecycle service: %w", err)
	}

	daemonConfig := newDevelopmentDaemonConfig(&b.c.serverConfig)

	serverAdapter, err := b.setupTLSServerAdapter(ctx, &daemonConfig)
	if err != nil {
		return nil, fmt.Errorf("setting up TLS server adapter: %w", err)
	}

	return &daemon_domain.DaemonServiceDependencies{
		DaemonConfig:        daemonConfig,
		WatchMode:           b.c.serverConfig.Build.WatchMode,
		Server:              serverAdapter,
		OrchestratorService: b.orchestratorService,
		FinalRouter:         b.routerManager,
		BuildEvents:         b.coordinatorService,
		SEOService:          seoService,
		I18nLocales:         b.c.GetWebsiteConfig().I18n.Locales,
		HealthServer:        healthServer,
		HealthRouter:        healthRouter,
		DrainSignaller:      drainSignaller,
		TLSRedirectServer:   newTLSRedirectServerIfConfigured(&daemonConfig),
		OnServerBound:       b.c.OnServerBound(),
		OnHealthBound:       b.c.OnHealthBound(),
		SignalNotifier:      nil,
	}, nil
}

// setupTLSServerAdapter creates the server adapter from TLS configuration and registers
// the certificate loader for shutdown cleanup.
//
// Takes daemonConfig (*daemon_domain.DaemonConfig) which provides the TLS settings.
//
// Returns daemon_domain.ServerAdapter which is the configured server adapter.
// Returns error when TLS initialisation fails.
func (b *interpretedDaemonBuilder) setupTLSServerAdapter(ctx context.Context, daemonConfig *daemon_domain.DaemonConfig) (daemon_domain.ServerAdapter, error) {
	serverAdapter, tlsCleanup, err := b.c.newMainServerAdapter(ctx, daemonConfig)
	if err != nil {
		return nil, err
	}
	b.c.registerResettableCloser("TLSCertificateLoader", func(_ context.Context) error {
		return tlsCleanup()
	})
	return serverAdapter, nil
}

// triggerInitialBuild performs a blocking initial build to ensure the service is ready
// before accepting HTTP requests.
//
// Returns error when the application context is cancelled, entry point discovery fails,
// the build fails, or route installation fails.
func (b *interpretedDaemonBuilder) triggerInitialBuild(ctx context.Context) error {
	_, l := logger_domain.From(ctx, log)
	appCtx := b.c.GetAppContext()
	l.Internal(ctx, "Performing BLOCKING initial build via coordinator...")
	b.publisher = b.newGenerationPublisher()

	if appCtx.Err() != nil {
		l.Internal(ctx, "Initial build cancelled; application is shutting down.")
		return appCtx.Err()
	}

	entryPoints, err := b.discoverAndStoreEntryPoints(ctx)
	if err != nil {
		return fmt.Errorf("discovering entry points: %w", err)
	}
	if len(entryPoints) == 0 {
		l.Warn(ctx, "No entry points found. Server will start with no routes.")
		l.Internal(ctx, "Service is now READY (no pages).")
		return nil
	}

	outcome, err := b.executeBuild(appCtx, entryPoints)
	if err != nil {
		return fmt.Errorf("executing initial build: %w", err)
	}

	if _, err := b.publisher.Publish(appCtx, lifecycle_domain.NewFullUpdate(outcome.Result, outcome.Generation)); err != nil {
		return fmt.Errorf("publishing the initial build: %w", err)
	}
	b.runner = b.publisher.Runner()
	l.Internal(ctx, "Service is now READY.")
	return nil
}

// discoverAndStoreEntryPoints finds entry points and stores them in the builder.
//
// Returns []annotator_dto.EntryPoint which contains the found entry points.
// Returns error when entry point discovery fails.
//
// Concurrency: Protects entry point updates with the builder mutex.
func (b *interpretedDaemonBuilder) discoverAndStoreEntryPoints(ctx context.Context) ([]annotator_dto.EntryPoint, error) {
	_, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Discovering entry points...")
	entryPoints, err := b.c.discoverDevServerEntryPoints(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to discover entry points: %w", err)
	}
	b.mu.Lock()
	b.entryPoints = entryPoints
	b.mu.Unlock()
	l.Internal(ctx, "Entry points discovered", logger_domain.Int("count", len(entryPoints)))
	return entryPoints, nil
}

// executeBuild triggers a build via the coordinator.
//
// Takes entryPoints ([]annotator_dto.EntryPoint) which specifies the entry points for the
// build.
//
// Returns coordinator_dto.BuildOutcome which contains the build output and its
// generation.
// Returns error when the coordinator build fails.
func (b *interpretedDaemonBuilder) executeBuild(ctx context.Context, entryPoints []annotator_dto.EntryPoint) (coordinator_dto.BuildOutcome, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Requesting build from coordinator...")
	outcome, err := b.coordinatorService.GetOrBuildGeneration(ctx, coordinator_dto.NewFullBuild(entryPoints, "dev-i-initial-build"))
	if err != nil {
		return coordinator_dto.BuildOutcome{}, fmt.Errorf("initial build failed: %w", err)
	}
	l.Internal(ctx, "Coordinator build completed successfully")
	return outcome, nil
}

// buildLifecycleService constructs the lifecycle service, attaching the dev event
// broadcaster only when it has been created.
//
// Takes fsWatcher (lifecycle_domain.FileSystemWatcher) which feeds file-change events
// into the service.
//
// Returns lifecycle_domain.LifecycleService which is ready to start.
// Returns error when service creation fails.
//
// Concurrency: The builder copies the initial entry points under its read lock.
func (b *interpretedDaemonBuilder) buildLifecycleService(fsWatcher lifecycle_domain.FileSystemWatcher) (lifecycle_domain.LifecycleService, error) {
	b.mu.RLock()
	initialEntryPoints := slices.Clone(b.entryPoints)
	b.mu.RUnlock()

	config := &lifecycleServiceConfig{
		InitialEntryPoints:       initialEntryPoints,
		PathsConfig:              NewLifecyclePathsConfig(&b.c.serverConfig),
		WatcherAdapter:           fsWatcher,
		InterpretedOrchestrator:  b.buildOrchestrator,
		DevEventNotifier:         nil,
		SchemaDiagnosticNotifier: nil,
		Publisher:                b.publisher,
		Clock:                    nil,
	}

	if b.devEventBroadcaster != nil {
		config.DevEventNotifier = b.devEventBroadcaster
	}
	service, err := b.c.createLifecycleService(roleInterpretedDev, config)
	if err != nil {
		return nil, fmt.Errorf("failed to create lifecycle service: %w", err)
	}
	return service, nil
}

// buildDevInterpretedDaemon is the entry point for the interpreted development strategy.
//
// Takes c (*Container) which provides the dependency injection container.
// Takes dependencies (*Dependencies) which holds the resolved dependencies.
//
// Returns daemon_domain.DaemonService which is the assembled daemon service.
// Returns error when the builder fails to construct the daemon.
func buildDevInterpretedDaemon(ctx context.Context, c *Container, dependencies *Dependencies) (daemon_domain.DaemonService, error) {
	builder := &interpretedDaemonBuilder{}
	builder.c = c
	builder.dependencies = dependencies
	return builder.build(ctx)
}
