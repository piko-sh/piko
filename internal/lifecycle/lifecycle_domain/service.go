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
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/captcha/captcha_domain"
	"piko.sh/piko/internal/component/component_domain"
	"piko.sh/piko/internal/component/component_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/limitutil"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/piko/wdk/clock"
)

const (
	// themeArtefactPath is the artefact path for the generated theme CSS file.
	themeArtefactPath = "theme.css"

	// gcDelayAfterStartup is the delay before forcing garbage collection after initial
	// tasks.
	gcDelayAfterStartup = 30 * time.Second

	// concurrencyMultiplier is the multiplier for NumCPU to determine worker pool size.
	concurrencyMultiplier = 4

	// fieldPath is the logging field name for file paths.
	fieldPath = "path"

	// rebuildDrainTimeout bounds how long Stop waits for in-flight targeted rebuild
	// goroutines to complete before reporting a drain error.
	rebuildDrainTimeout = 30 * time.Second
)

// lifecycleService is the core domain service for build-to-runtime lifecycle management.
// It implements LifecycleService, handling file watching, build notifications, asset
// pipeline orchestration, and router hot-reload.
type lifecycleService struct {
	// gcTimer holds the post-startup GC timer. spawnMu prevents arming the timer once
	// shutdown starts.
	gcTimer clock.Timer

	// componentRegistry holds the PKC component registry for deterministic tag lookup.
	componentRegistry component_domain.ComponentRegistry

	// coordinatorService handles build coordination; nil disables rebuild requests.
	coordinatorService CoordinatorPort

	// resolver provides module path lookup; nil when path lookup is not available.
	resolver resolver_domain.ResolverPort

	// renderRegistryPort provides access to the render registry for clearing SVG and
	// component caches; nil disables cache clearing.
	renderRegistryPort render_domain.RegistryPort

	// renderer builds CSS and other rendered assets; nil if rendering is disabled.
	renderer render_domain.RenderService

	// fs provides file system operations for joining paths.
	fs FileSystem

	// clock provides time functions; replaced during testing.
	clock clock.Clock

	// captchaService provides access to captcha providers for seeding init scripts. Nil when
	// captcha is not configured.
	captchaService captcha_domain.CaptchaServicePort

	// interpretedOrchestrator manages builds and runner lifecycle in interpreted mode.
	interpretedOrchestrator InterpretedBuildOrchestrator

	// registryService handles storage and retrieval of artefacts.
	registryService registry_domain.RegistryService

	// watcherAdapter monitors file system changes; nil disables watching.
	watcherAdapter FileSystemWatcher

	// assetPipeline processes asset manifests from build results.
	assetPipeline AssetPipelinePort

	// devEventNotifier broadcasts build-complete events to connected browsers via SSE. Nil
	// in production mode.
	devEventNotifier RebuildNotifier

	// schemaRegenerator updates packages on schema changes unless nil.
	schemaRegenerator SchemaRegenerator

	// diagnosticOutput prints schema diagnostics unless nil.
	diagnosticOutput coordinator_domain.DiagnosticOutputPort

	// schemaDiagnosticNotifier sends schema diagnostics to browsers unless nil.
	schemaDiagnosticNotifier SchemaDiagnosticNotifier

	// lifetime is the context the service owns for background rebuild work; beginStopping
	// cancels it. Built on first use by lifetimeContext.
	lifetime context.Context

	// styleDependencies tracks stylesheet imports when builds are enabled.
	styleDependencies StyleDependencyRecord

	// artefactReconciler dispatches, at startup, the desired profiles an earlier run left
	// unbuilt; nil skips the check.
	artefactReconciler ArtefactReconciler

	// stopChan signals goroutines to stop; closed by Stop.
	stopChan chan struct{}

	// classifier caches source classification rules for the resolver's current module name.
	classifier atomic.Pointer[moduleClassifier]

	// targetedRebuilds batches source changes into targeted rebuilds that run one at a time;
	// built on first use by targetedRebuildBatcher.
	targetedRebuilds *targetedRebuildBatcher

	// publisher applies interpreted build results when configured.
	publisher *GenerationPublisher

	// cancelLifetime cancels lifetime.
	cancelLifetime context.CancelCauseFunc

	// unsubscribe cancels the build notification subscription, or is nil when inactive.
	unsubscribe func()

	// echoes tracks recent generated writes to avoid duplicate rebuilds.
	echoes generatedEchoes

	// pathsConfig holds the resolved source directory paths for this lifecycle instance. All
	// fields are value types; pointer-to-value conversion is performed in the bootstrap
	// layer.
	pathsConfig LifecyclePathsConfig

	// websiteConfig supplies the theme, font and favicon settings.
	websiteConfig config.WebsiteConfig

	// externalComponents holds component definitions from WithComponents() that need module
	// resolution at build time.
	externalComponents []component_dto.ComponentDefinition

	// initialEntryPoints is the entry point set the origin discovered, adopted by Start.
	initialEntryPoints []annotator_dto.EntryPoint

	// entryPoints holds the discovered package entry points; protected by mu.
	entryPoints []annotator_dto.EntryPoint

	// schemaReloader runs schema regeneration off the watch loop with concurrency 1.
	schemaReloader schemaReloadRunner

	// schemaRegenerationTimeout limits one regeneration.
	schemaRegenerationTimeout time.Duration

	// rebuildWG tracks in-flight targeted rebuild goroutines so Stop can wait for them to
	// drain before returning.
	rebuildWG sync.WaitGroup

	// generations remembers the newest build seen, so only it reprocesses assets.
	generations generationWatermark

	// mu guards access to entryPoints for safe concurrent reads and writes.
	mu sync.RWMutex

	// targetedRebuildsOnce guards building targetedRebuilds.
	targetedRebuildsOnce sync.Once

	// lifetimeOnce guards building lifetime.
	lifetimeOnce sync.Once

	// stopOnce guards single execution of Stop.
	stopOnce sync.Once

	// spawnMu prevents new background work from joining rebuildWG once Stop begins.
	spawnMu sync.Mutex

	// fullRecoveryPending prevents duplicate recovery requests until a full build reaches
	// the publisher.
	fullRecoveryPending atomic.Bool

	// stopping is set when Stop begins; no background rebuild work starts after it.
	stopping bool

	// productionMode reports whether this is a compiled production run, in which external
	// component source is not present and re-seeding it from disk is redundant.
	productionMode bool

	// registryBlobsReadOnly reports whether registry blob storage resolves to the read-only
	// embedded base with no writable overlay. When true the initial seed skips artefact
	// writes, since the content is already baked into the base and the writes would fail.
	registryBlobsReadOnly bool
}

// LifecycleServiceDependencies contains all dependencies needed to create a
// LifecycleService.
type LifecycleServiceDependencies struct {
	// WatcherAdapter watches the file system for changes.
	WatcherAdapter FileSystemWatcher

	// Renderer provides document rendering services.
	Renderer render_domain.RenderService

	// RegistryService provides access to the service registry.
	RegistryService registry_domain.RegistryService

	// Clock provides time functions; nil uses the real system clock.
	Clock clock.Clock

	// Resolver provides module path and directory resolution for lifecycle operations.
	Resolver resolver_domain.ResolverPort

	// RenderRegistryPort gives access to the render registry.
	RenderRegistryPort render_domain.RegistryPort

	// AssetPipeline handles asset processing and bundling.
	AssetPipeline AssetPipelinePort

	// InitialEntryPoints seeds the entry points that watcher events subsequently maintain.
	InitialEntryPoints []annotator_dto.EntryPoint

	// InterpretedOrchestrator manages the build process for interpreted assets.
	InterpretedOrchestrator InterpretedBuildOrchestrator

	// CoordinatorService manages the ordering and timing of lifecycle operations.
	CoordinatorService CoordinatorPort

	// DevEventNotifier broadcasts build-complete events to connected browsers. Nil in
	// production mode.
	DevEventNotifier RebuildNotifier

	// SchemaRegenerator handles schema reloads when set.
	SchemaRegenerator SchemaRegenerator

	// DiagnosticOutput prints schema diagnostics in the terminal when set.
	DiagnosticOutput coordinator_domain.DiagnosticOutputPort

	// SchemaDiagnosticNotifier sends schema diagnostics to connected browsers when set.
	SchemaDiagnosticNotifier SchemaDiagnosticNotifier

	// StyleDependencies identifies the components to rebuild after a stylesheet edit when
	// builds are enabled.
	StyleDependencies StyleDependencyRecord

	// Publisher applies interpreted builds and is nil where builds take effect on restart.
	Publisher *GenerationPublisher

	// ArtefactReconciler dispatches, at startup, the desired profiles an earlier run left
	// unbuilt, such as those whose tasks were lost when it stopped mid-task. Nil skips the
	// check, as a process that cannot write the registry's blobs must.
	ArtefactReconciler ArtefactReconciler

	// FileSystem provides filesystem operations; nil uses the OS filesystem.
	FileSystem FileSystem

	// ComponentRegistry holds the PKC component registry for auto-discovery. If nil,
	// component auto-discovery is disabled.
	ComponentRegistry component_domain.ComponentRegistry

	// CaptchaService provides access to captcha providers for seeding init scripts into the
	// registry. Nil when captcha is not configured.
	CaptchaService captcha_domain.CaptchaServicePort

	// PathsConfig holds the resolved source directory paths. All fields are value types; the
	// bootstrap layer converts pointer config fields before passing this in.
	PathsConfig LifecyclePathsConfig

	// ExternalComponents holds component definitions from WithComponents() that require
	// module resolution. The lifecycle service resolves their ModulePath to disk directories
	// and discovers .pkc files there.
	ExternalComponents []component_dto.ComponentDefinition

	// WebsiteConfig provides theme/font/favicon metadata for the lifecycle service's theme
	// rebuild step.
	WebsiteConfig config.WebsiteConfig

	// SchemaReloadLimits bounds schema regeneration in the development watcher.
	SchemaReloadLimits SchemaReloadLimits

	// ProductionMode reports whether this is a compiled production run, which skips
	// re-seeding external components from source that is not present in the image.
	ProductionMode bool

	// RegistryBlobsReadOnly reports whether registry blob storage is the read-only embedded
	// base with no writable overlay, so the initial seed skips artefact writes that would
	// fail and serves the baked-in assets instead.
	RegistryBlobsReadOnly bool
}

// Start begins the lifecycle management: file watching and build notification handling.
//
// Returns error when initial entry point discovery fails or the file watcher cannot be
// started.
//
// Safe for concurrent use. Spawns background goroutines for the watch loop and build
// notification handling that run until Stop is called.
func (ls *lifecycleService) Start(ctx context.Context) error {
	ctx, span, l := log.Span(ctx, "LifecycleService.Start")
	defer span.End()

	l.Internal(ctx, "Starting lifecycle service...")

	if ls.componentRegistry != nil {
		if err := ls.discoverAndRegisterComponents(ctx); err != nil {
			l.Warn(ctx, "Failed to discover local components", logger_domain.Error(err))
		}
	}

	ls.mu.Lock()
	ls.entryPoints = slices.Clone(ls.initialEntryPoints)
	entrypoints := ls.entryPoints
	ls.mu.Unlock()
	l.Internal(ctx, "Initial entry points received", logger_domain.Int("count", len(entrypoints)))

	if ls.watcherAdapter != nil {
		staticDirs := ls.sourceClassifier().WatchRoots()
		events, err := ls.watcherAdapter.Watch(ctx, staticDirs, ls.sourceClassifier().ModuleWatchDirs())
		if err != nil {
			return fmt.Errorf("failed to start file watcher: %w", err)
		}

		go ls.watchLoop(ctx, events)
		l.Internal(ctx, "File watcher started", logger_domain.Int("watch_dirs", len(staticDirs)))
	}

	if ls.coordinatorService != nil && ls.consumesBuildNotifications() {
		notifications, unsubscribe := ls.coordinatorService.Subscribe("lifecycle-service")
		ls.unsubscribe = unsubscribe
		go ls.handleBuildNotifications(ctx, notifications)
		l.Internal(ctx, "Subscribed to build notifications")
	}

	// Style dependencies only tell the file watcher which stylesheets to watch. Without a
	// watcher (production) there is nothing to register them with, and looking them up asks
	// a coordinator that has never built for a full project build.
	if ls.coordinatorService != nil && ls.watcherAdapter != nil && len(entrypoints) > 0 {
		ls.registerInitialStyleDependencies(ctx, entrypoints)
	}

	span.SetStatus(codes.Ok, "Lifecycle service started")
	return nil
}

// Stop shuts down the file watcher and cancels background rebuilds.
//
// Shutdown rejects new rebuilds, discards queued schema changes and waits up to
// rebuildDrainTimeout for outstanding work.
//
// Returns error if the watcher fails to close or the wait ends early.
//
// Concurrency: Shutdown runs once. Concurrent callers wait for it to finish.
// Only the caller that performs shutdown receives any shutdown error.
func (ls *lifecycleService) Stop(ctx context.Context) error {
	ctx, span, l := log.Span(ctx, "LifecycleService.Stop")
	defer span.End()

	var stopErr error
	ls.stopOnce.Do(func() {
		l.Internal(ctx, "Stopping lifecycle service...")
		ls.beginStopping()
		close(ls.stopChan)

		if ls.stopStartupGC() {
			l.Internal(ctx, "Stopped post-startup GC timer")
		}

		if ls.unsubscribe != nil {
			ls.unsubscribe()
		}

		ls.targetedRebuildBatcher().stop()
		ls.schemaReloader.clearPending()

		drainCtx, cancel := context.WithTimeoutCause(ctx, rebuildDrainTimeout,
			fmt.Errorf("targeted rebuild drain exceeded %s", rebuildDrainTimeout))
		defer cancel()

		done := make(chan struct{})
		go func() {
			ls.rebuildWG.Wait()
			close(done)
		}()

		select {
		case <-done:
		case <-drainCtx.Done():
			stopErr = errors.Join(stopErr, fmt.Errorf("waiting for rebuilds to drain: %w", context.Cause(drainCtx)))
		}

		if ls.watcherAdapter != nil {
			if err := ls.watcherAdapter.Close(); err != nil {
				stopErr = errors.Join(stopErr, fmt.Errorf("failed to close file watcher: %w", err))
			}
		}
	})

	return stopErr
}

// RunInitialTasks schedules outstanding profiles and seeds startup assets.
//
// Startup waits for concurrent seeding to finish before scheduling garbage collection.
//
// Returns error when a startup seeding task fails or is cancelled.
func (ls *lifecycleService) RunInitialTasks(ctx context.Context) error {
	ctx, span, l := log.Span(ctx, "RunInitialTasks")
	defer span.End()

	l.Internal(ctx, "Running initial tasks...")

	if ls.registryBlobsReadOnly {
		l.Warn(ctx, "Registry blob storage is read-only (embedded build with no writable overlay); "+
			"runtime asset writes are skipped and the baked-in release assets are served as-is. "+
			"Register a writable blob store (piko.WithSystemStorageProvider) to persist assets "+
			"rendered or derived after the release.")
	}

	ls.reconcileUnbuiltProfiles(ctx)

	plan := ls.runtimeSeedPlan()
	l.Internal(ctx, "Concurrency limit set for initial tasks", logger_domain.Int("workers", plan.Workers))
	span.SetAttributes(attribute.Int("workerLimit", plan.Workers))
	if ls.registryBlobsReadOnly && ls.captchaService != nil && ls.captchaService.IsEnabled() {
		l.Warn(ctx, "Registry blob storage is read-only but captcha is enabled; the init script can only "+
			"be served if the release already contains it. Register a writable blob store "+
			"(piko.WithSystemStorageProvider) so captcha assets can be seeded at runtime.")
	}

	if err := ls.assetSeeder().seedForRuntime(ctx, plan, runtimeSeedSink{ls: ls}); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "A parallel initial task failed")
		return fmt.Errorf("running initial tasks: %w", err)
	}

	ls.armStartupGC(func() {
		l.Internal(ctx, "Initial build period has passed. Forcing GC and attempting to release OS memory.")
		runtime.GC()
		debug.FreeOSMemory()
	})

	l.Internal(ctx, "All initial tasks have been launched concurrently.")
	span.SetStatus(codes.Ok, "Initial tasks completed successfully")
	return nil
}

// GetEntryPoints returns the current set of discovered entry points.
//
// Returns []annotator_dto.EntryPoint which is a copy of the internal entry points slice.
//
// Safe for concurrent use. Returns a defensive copy to prevent data races.
func (ls *lifecycleService) GetEntryPoints() []annotator_dto.EntryPoint {
	ls.mu.RLock()
	defer ls.mu.RUnlock()

	result := make([]annotator_dto.EntryPoint, len(ls.entryPoints))
	copy(result, ls.entryPoints)
	return result
}

// RequestRebuild triggers a rebuild via the coordinator.
//
// Takes causationID (string) which identifies the cause of the rebuild request.
//
// Safe for concurrent use. Acquires a read lock to access entry points and action
// providers before delegating to the coordinator service.
func (ls *lifecycleService) RequestRebuild(ctx context.Context, causationID string) {
	if ls.coordinatorService == nil {
		return
	}

	ls.mu.RLock()
	currentEntryPoints := ls.entryPoints
	ls.mu.RUnlock()

	ls.coordinatorService.RequestRebuild(ctx, coordinator_dto.NewFullBuild(currentEntryPoints, causationID))
}

// consumesBuildNotifications reports whether any part of the service acts on build
// notifications.
//
// Build results feed the file watcher, the dev-i publisher, the interpreted runner and
// the asset pipeline. When none of these is set, as in production, there is no reason to
// subscribe and keep a goroutine listening.
//
// Returns bool which is true when at least one consumer of build results is set.
func (ls *lifecycleService) consumesBuildNotifications() bool {
	return ls.watcherAdapter != nil ||
		ls.publisher != nil ||
		ls.interpretedOrchestrator != nil ||
		ls.assetPipeline != nil
}

// registerInitialStyleDependencies registers CSS @import dependency watches from the
// initial build.
//
// The lookup waits for the coordinator's first build, which can take seconds on a cold
// cache. It is only a lookup, so Stop cancels the wait rather than draining it: trySpawn
// tracks the goroutine in rebuildWG and ends its context when the service stops, so a
// wait nobody cancelled cannot hold Stop until the build finishes or the drain times out.
//
// Takes entrypoints ([]annotator_dto.EntryPoint) which identify the project's entry
// points.
func (ls *lifecycleService) registerInitialStyleDependencies(ctx context.Context, entrypoints []annotator_dto.EntryPoint) {
	ls.trySpawn(ctx, "lifecycle.registerInitialStyleDeps", func(ctx context.Context) {
		result, err := ls.coordinatorService.LastResultOrBuild(ctx, coordinator_dto.NewFullBuild(entrypoints, "initial-style-deps"))
		if err != nil || result == nil {
			return
		}
		ls.updateWatchedFilesFromBuild(ctx, result)
	})
}

// getAssetSourceDirs returns the full paths to all source directories.
//
// Returns []string which contains paths to configured source directories, including
// assets, pages, components, partials, and i18n.
func (ls *lifecycleService) getAssetSourceDirs() []string {
	var dirs []string
	paths := &ls.pathsConfig

	if paths.AssetsSourceDir != "" {
		dirs = append(dirs, ls.fs.Join(paths.BaseDir, paths.AssetsSourceDir))
	}
	if paths.PagesSourceDir != "" {
		dirs = append(dirs, ls.fs.Join(paths.BaseDir, paths.PagesSourceDir))
	}
	if paths.ComponentsSourceDir != "" {
		dirs = append(dirs, ls.fs.Join(paths.BaseDir, paths.ComponentsSourceDir))
	}
	if paths.PartialsSourceDir != "" {
		dirs = append(dirs, ls.fs.Join(paths.BaseDir, paths.PartialsSourceDir))
	}
	if paths.I18nSourceDir != "" {
		dirs = append(dirs, ls.fs.Join(paths.BaseDir, paths.I18nSourceDir))
	}

	return dirs
}

// discoverAndRegisterComponents walks the components directory and registers all .pkc
// files in the component registry for deterministic tag lookup.
//
// Component tag names are derived from the filename (without the .pkc extension). For
// example, "my-button.pkc" registers as tag name "my-button".
//
// Returns error when the directory cannot be walked.
func (ls *lifecycleService) discoverAndRegisterComponents(ctx context.Context) error {
	ctx, span, l := log.Span(ctx, "LifecycleService.discoverAndRegisterComponents")
	defer span.End()

	var totalRegistered int
	var totalErrors []string

	componentsDir := ls.pathsConfig.ComponentsSourceDir
	if componentsDir != "" {
		absDir := ls.fs.Join(ls.pathsConfig.BaseDir, componentsDir)
		registered, regErrors, err := ls.walkAndRegisterLocalComponents(ctx, absDir, ls.pathsConfig.BaseDir)
		if err != nil && !ls.fs.IsNotExist(err) {
			return fmt.Errorf("failed to walk components directory: %w", err)
		}
		totalRegistered += registered
		totalErrors = append(totalErrors, regErrors...)
	}

	for _, absDir := range slices.Sorted(maps.Keys(ls.externalComponentDirs(ctx))) {
		registered, regErrors, err := ls.walkAndRegisterLocalComponents(ctx, absDir, absDir)
		if err != nil && !ls.fs.IsNotExist(err) {
			l.Warn(ctx, "Failed to walk external component directory",
				logger_domain.String("dir", absDir),
				logger_domain.Error(err))
		}
		totalRegistered += registered
		totalErrors = append(totalErrors, regErrors...)
	}

	l.Internal(ctx, "Component discovery complete",
		logger_domain.Int("registered", totalRegistered),
		logger_domain.Int("errors", len(totalErrors)),
	)

	return nil
}

// walkAndRegisterLocalComponents walks the directory and registers .pkc files.
//
// Takes absDir (string) which is the absolute path to walk.
// Takes baseDir (string) which is the base for computing relative paths.
//
// Returns int which is the count of successfully registered components.
// Returns []string which contains error messages for failed registrations.
// Returns error when the directory walk itself fails.
func (ls *lifecycleService) walkAndRegisterLocalComponents(ctx context.Context, absDir, baseDir string) (int, []string, error) {
	ctx, l := logger_domain.From(ctx, log)
	var registered int
	var regErrors []string

	err := ls.fs.WalkDir(absDir, func(absPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if ls.fs.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".pkc") {
			return nil
		}

		tagName := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
		relPath, _ := ls.fs.Rel(baseDir, absPath)

		definition := component_dto.ComponentDefinition{
			TagName:    tagName,
			SourcePath: relPath,
			IsExternal: false,
		}

		if regErr := ls.componentRegistry.Register(definition); regErr != nil {
			regErrors = append(regErrors, fmt.Sprintf("%s: %v", tagName, regErr))
			l.Warn(ctx, "Failed to register component",
				logger_domain.String("tag_name", tagName),
				logger_domain.String(fieldPath, relPath),
				logger_domain.Error(regErr),
			)
		} else {
			registered++
			l.Internal(ctx, "Registered local component",
				logger_domain.String("tag_name", tagName),
				logger_domain.String(fieldPath, relPath),
			)
		}
		return nil
	})

	return registered, regErrors, err
}

// reconcileUnbuiltProfiles dispatches the profiles an earlier run left unbuilt.
//
// It runs before the initial seed, so it repairs what the earlier run left while the
// seed's own events handle anything that changed since. It logs what it dispatched, and
// does nothing when registry blobs are read-only, since nothing could be rebuilt.
func (ls *lifecycleService) reconcileUnbuiltProfiles(ctx context.Context) {
	if ls.artefactReconciler == nil || ls.registryService == nil || ls.registryBlobsReadOnly {
		return
	}
	_, l := logger_domain.From(ctx, log)
	dispatched, err := ReconcileUnbuiltProfiles(ctx, ls.registryService, ls.artefactReconciler)
	if err != nil {
		l.Warn(ctx, "Some artefacts could not be checked for profiles an earlier run left unbuilt",
			logger_domain.Error(err))
	}
	if dispatched > 0 {
		l.Notice(ctx, "Rebuilding profiles an earlier run left unbuilt", logger_domain.Int("tasks", dispatched))
	}
}

// sourceClassifier returns the classifier for the service's source layout.
//
// Returns *sourceset_domain.Classifier which classifies, filters and watches sources.
func (ls *lifecycleService) sourceClassifier() *sourceset_domain.Classifier {
	moduleName := ResolverModuleName(ls.resolver)
	if cached := ls.classifier.Load(); cached != nil && cached.moduleName == moduleName {
		return cached.classifier
	}
	built := &moduleClassifier{
		classifier: sourceset_domain.NewClassifier(ls.pathsConfig.Layout(moduleName)),
		moduleName: moduleName,
	}
	ls.classifier.Store(built)
	return built.classifier
}

// moduleClassifier is a source classifier and the module name it was built for.
type moduleClassifier struct {
	// classifier classifies the module's sources.
	classifier *sourceset_domain.Classifier

	// moduleName is the module the classifier's layout names.
	moduleName string
}

// ReconcileUnbuiltProfiles dispatches the work every artefact in the registry still
// needs: each desired profile that has no ready variant although the profiles it depends
// on do.
//
// Takes lister (ArtefactLister) which lists the registry's artefacts.
// Takes reconciler (ArtefactReconciler) which re-checks them and dispatches their work.
//
// Returns int which is the number of tasks dispatched.
// Returns error when the artefacts cannot be listed, or some could not be re-checked.
func ReconcileUnbuiltProfiles(ctx context.Context, lister ArtefactLister, reconciler ArtefactReconciler) (int, error) {
	artefactIDs, err := lister.ListAllArtefactIDs(ctx)
	if err != nil {
		return 0, fmt.Errorf("listing artefacts to re-check: %w", err)
	}
	if len(artefactIDs) == 0 {
		return 0, nil
	}
	return reconciler.ReconcileArtefacts(ctx, artefactIDs)
}

// NewLifecycleService creates a new lifecycle service with the provided dependencies.
//
// Takes dependencies (*LifecycleServiceDependencies) which provides all required service
// dependencies. If FileSystem is nil, defaults to OS filesystem. If Clock is nil,
// defaults to real clock.
//
// Returns LifecycleService which is ready to manage lifecycle operations.
func NewLifecycleService(dependencies *LifecycleServiceDependencies) LifecycleService {
	fileSystem := dependencies.FileSystem
	if fileSystem == nil {
		fileSystem = newOSFileSystem()
	}

	clk := dependencies.Clock
	if clk == nil {
		clk = clock.RealClock()
	}

	return &lifecycleService{
		pathsConfig:               dependencies.PathsConfig,
		websiteConfig:             dependencies.WebsiteConfig,
		watcherAdapter:            dependencies.WatcherAdapter,
		productionMode:            dependencies.ProductionMode,
		registryBlobsReadOnly:     dependencies.RegistryBlobsReadOnly,
		registryService:           dependencies.RegistryService,
		coordinatorService:        dependencies.CoordinatorService,
		resolver:                  dependencies.Resolver,
		renderRegistryPort:        dependencies.RenderRegistryPort,
		renderer:                  dependencies.Renderer,
		fs:                        fileSystem,
		clock:                     clk,
		assetPipeline:             dependencies.AssetPipeline,
		interpretedOrchestrator:   dependencies.InterpretedOrchestrator,
		devEventNotifier:          dependencies.DevEventNotifier,
		schemaRegenerator:         dependencies.SchemaRegenerator,
		diagnosticOutput:          dependencies.DiagnosticOutput,
		schemaDiagnosticNotifier:  dependencies.SchemaDiagnosticNotifier,
		echoes:                    newGeneratedEchoes(dependencies.SchemaReloadLimits),
		schemaReloader:            newSchemaReloadRunner(dependencies.SchemaReloadLimits),
		schemaRegenerationTimeout: limitutil.PositiveOr(dependencies.SchemaReloadLimits.RegenerationTimeout, defaultSchemaRegenerationTimeout),
		publisher:                 dependencies.Publisher,
		generations:               generationWatermark{},
		classifier:                atomic.Pointer[moduleClassifier]{},
		fullRecoveryPending:       atomic.Bool{},
		artefactReconciler:        dependencies.ArtefactReconciler,
		componentRegistry:         dependencies.ComponentRegistry,
		externalComponents:        dependencies.ExternalComponents,
		captchaService:            dependencies.CaptchaService,
		stopChan:                  make(chan struct{}),
		unsubscribe:               nil,
		entryPoints:               nil,
		initialEntryPoints:        dependencies.InitialEntryPoints,
		mu:                        sync.RWMutex{},
		stopOnce:                  sync.Once{},
		gcTimer:                   nil,
		styleDependencies:         dependencies.StyleDependencies,
		rebuildWG:                 sync.WaitGroup{},
		targetedRebuilds:          nil,
		targetedRebuildsOnce:      sync.Once{},
		lifetime:                  nil,
		cancelLifetime:            nil,
		lifetimeOnce:              sync.Once{},
		spawnMu:                   sync.Mutex{},
		stopping:                  false,
	}
}
