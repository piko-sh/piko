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
	"path/filepath"

	"piko.sh/piko/internal/daemon/daemon_adapters"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/fonts"
	"piko.sh/piko/internal/layouter/layouter_adapters"
	"piko.sh/piko/internal/layouter/layouter_domain"
	"piko.sh/piko/internal/layouter/layouter_dto"
	"piko.sh/piko/internal/lifecycle/lifecycle_adapters"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/monitoring/monitoring_adapters"
	"piko.sh/piko/internal/monitoring/monitoring_domain"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters/driven_svgwriter"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_domain"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/typegen/typegen_adapters"
	"piko.sh/piko/wdk/goroutine"
	"piko.sh/safedisk"
)

// runInitialTasksInBackground starts the lifecycle service's one-time startup tasks.
//
// Takes lifecycleService (lifecycle_domain.LifecycleService) which runs the tasks.
//
// Returns <-chan struct{} which closes after the tasks finish.
//
// Concurrency: The tasks run in a goroutine under the application's context. Errors are
// logged unless the context has already been cancelled.
func runInitialTasksInBackground(appCtx context.Context, lifecycleService lifecycle_domain.LifecycleService) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer goroutine.RecoverPanic(appCtx, "bootstrap.runInitialTasks")
		if err := lifecycleService.RunInitialTasks(appCtx); err != nil && appCtx.Err() == nil {
			_, l := logger_domain.From(appCtx, log)
			l.Error(appCtx, "Initial tasks failed", logger_domain.Error(err))
		}
	}()
	return done
}

// wireMonitoringInspectors connects the orchestrator and registry inspectors to the
// monitoring service if it is enabled, then starts the service.
//
// Takes c (*Container) which provides access to the monitoring and inspector services.
// Takes renderRegistry (render_domain.RegistryPort) which may implement the render cache
// stats provider interface.
func wireMonitoringInspectors(c *Container, renderRegistry render_domain.RegistryPort) {
	ctx, l := logger_domain.From(c.GetAppContext(), log)

	monitoringService := c.GetMonitoringService()
	if monitoringService != nil {
		monitoringService.SetInspectors(
			c.GetOrchestratorInspector(),
			c.GetRegistryInspector(),
			c.GetMonitoringHealthProbeService(),
			c.GetDispatcherInspector(),
			c.GetRateLimiterInspector(),
		)

		if inspector := createProviderInfoAggregator(c); inspector != nil {
			monitoringService.SetProviderInfoInspector(inspector)
		}

		if cacheStats, ok := renderRegistry.(monitoring_domain.RenderCacheStatsProvider); ok {
			monitoringService.SetRenderCacheStatsProvider(cacheStats)
		}

		l.Internal(ctx, "Wired monitoring inspectors")

		c.StartMonitoringService()
	}

	c.StartProfilingServer()
}

// enableDevProfilingPortFallback lets a development server take the next free profiling
// port instead of failing to profile at all.
//
// Takes c (*Container) which holds the profiling configuration.
func enableDevProfilingPortFallback(c *Container) {
	if profilingConfig := c.GetProfilingConfig(); profilingConfig != nil {
		profilingConfig.AutoNextPort = true
	}
}

// buildDaemonWithWatcher builds a development daemon with a filesystem watcher.
//
// Takes modeName (string) which describes the mode for error messages.
// Takes sandboxFactory (safedisk.Factory) which creates sandboxes for filesystem access
// within the watcher.
// Takes sourceIndex (*sourceset_domain.SourceIndex) which the watcher's events maintain.
// Nil leaves the watcher unwrapped.
// Takes replaceClosure (*lifecycle_adapters.ReplaceClosureWatch) which the watcher
// serves, or nil.
// Takes buildDependencies (func(lifecycle_domain.FileSystemWatcher)
// (*daemon_domain.DaemonServiceDependencies, error)) which constructs the daemon's
// dependencies for the watcher.
//
// Returns daemon_domain.DaemonService which is the initialised daemon.
// Returns error when the watcher fails to start or dependencies cannot be built.
func buildDaemonWithWatcher(
	ctx context.Context,
	modeName string,
	sandboxFactory safedisk.Factory,
	sourceIndex *sourceset_domain.SourceIndex,
	replaceClosure *lifecycle_adapters.ReplaceClosureWatch,
	buildDependencies func(lifecycle_domain.FileSystemWatcher) (*daemon_domain.DaemonServiceDependencies, error),
) (daemon_domain.DaemonService, error) {
	fsWatcher, err := newDevWatcher(sandboxFactory, sourceIndex, replaceClosure)
	if err != nil {
		return nil, fmt.Errorf("failed to initialise file system watcher for %s: %w", modeName, err)
	}

	_, l := logger_domain.From(ctx, log)

	var success bool
	defer func() {
		if !success {
			if closeErr := fsWatcher.Close(); closeErr != nil {
				l.Warn(ctx, "Failed to close file watcher during cleanup", logger_domain.Error(closeErr))
			}
		}
	}()

	dependencies, err := buildDependencies(fsWatcher)
	if err != nil {
		return nil, fmt.Errorf("building %s daemon dependencies: %w", modeName, err)
	}

	success = true
	return daemon_domain.NewService(dependencies), nil
}

// wireDevAPIOptionalDependencies attaches available monitoring providers to the
// development API and event broadcaster.
//
// Unavailable providers are logged and their endpoints report that they are unavailable.
//
// Takes c (*Container) which provides the dependency injection container.
// Takes devAPIHandler (*daemon_adapters.DevAPIHandler) which is the handler to configure.
// Takes devEventBroadcaster (*daemon_adapters.DevEventBroadcaster) which is the
// broadcaster to configure.
func wireDevAPIOptionalDependencies(
	ctx context.Context,
	c *Container,
	devAPIHandler *daemon_adapters.DevAPIHandler,
	devEventBroadcaster *daemon_adapters.DevEventBroadcaster,
) {
	_, l := logger_domain.From(ctx, log)

	if healthService, err := c.GetHealthProbeService(); err == nil {
		adapter := monitoring_adapters.NewHealthProbeAdapter(healthService)
		devAPIHandler.SetHealthProbeService(adapter)
		devEventBroadcaster.SetHealthProbeService(adapter)
	} else {
		l.Trace(ctx, "Health probe service not available for dev widget", logger_domain.Error(err))
	}

	resourceCollector := monitoring_domain.NewResourceCollector()
	resourceCollector.Start(c.GetAppContext())
	devAPIHandler.SetResourceProvider(resourceCollector)
	devEventBroadcaster.SetResourceProvider(resourceCollector)

	if inspector := createProviderInfoAggregator(c); inspector != nil {
		devAPIHandler.SetProviderInfoInspector(inspector)
		devEventBroadcaster.SetProviderInfoInspector(inspector)
	}
}

// ensureTypeDefinitions writes TypeScript type definitions to dist/ts/ for IDE
// integration, enabling autocomplete for the piko namespace and server-side actions.
// Errors are logged but do not fail the build.
//
// Takes c (*Container) which provides the application context and server configuration.
func ensureTypeDefinitions(ctx context.Context, c *Container) {
	_, l := logger_domain.From(ctx, log)
	appCtx := c.GetAppContext()
	typegenService := typegen_adapters.NewTypeDefinitionService()
	baseDir := deref(c.serverConfig.Paths.BaseDir, ".")
	distTsDir := filepath.Join(baseDir, "dist", "ts")

	if err := typegenService.EnsureTypeDefinitions(appCtx, distTsDir); err != nil {
		l.Warn(ctx, "Failed to write TypeScript type definitions",
			logger_domain.Error(err),
			logger_domain.String("dist_ts_dir", distTsDir),
		)
		return
	}

	l.Internal(ctx, "TypeScript type definitions written to dist/ts/")
}

// setupPdfWriterService creates the PDF writer service with the bundled Noto Sans fonts
// and registers it on the container.
//
// Takes c (*Container) which receives the PDF writer service and supplies the render
// registry for SVG data.
// Takes runner (templater_domain.ManifestRunnerPort) which renders the PDF templates.
// Takes modeName (string) which names the run mode in error messages.
//
// Returns error when the font metrics cannot be created.
func setupPdfWriterService(c *Container, runner templater_domain.ManifestRunnerPort, modeName string) error {
	fontEntries := append(newDefaultPdfFontEntries(), c.pdfFontEntries...)
	fontMetrics, fontMetricsError := layouter_adapters.NewGoTextFontMetrics(fontEntries)
	if fontMetricsError != nil {
		return fmt.Errorf("failed to create font metrics for %s: %w", modeName, fontMetricsError)
	}

	svgData := driven_svgwriter.NewRegistrySVGDataAdapter(c.GetRenderRegistry(), driven_svgwriter.NewDataURISVGDataAdapter())
	imageResolver := driven_svgwriter.NewSVGImageResolver(&layouter_adapters.MockImageResolver{}, svgData)
	serviceOptions := append(
		[]pdfwriter_domain.PdfServiceOption{pdfwriter_domain.WithSVGRenderer(driven_svgwriter.New(), svgData)},
		pdfServiceLimitOptions(c.serverConfig.Pdf)...,
	)
	c.SetPdfWriterService(pdfwriter_domain.NewPdfWriterService(
		pdfwriter_adapters.NewTemplateRunnerAdapter(runner),
		pdfwriter_adapters.NewLayouterAdapter(fontMetrics, imageResolver),
		fontEntries,
		nil,
		fontMetrics,
		serviceOptions...,
	))
	return nil
}

// newDefaultPdfFontEntries creates the font entries for the bundled Noto Sans regular and
// bold faces used by the PDF writer.
//
// Returns []layouter_dto.FontEntry which lists the regular and bold font entries.
func newDefaultPdfFontEntries() []layouter_dto.FontEntry {
	return []layouter_dto.FontEntry{
		{
			Family:     fonts.NotoSansFamilyName,
			Weight:     fontWeightNormal,
			Style:      int(layouter_domain.FontStyleNormal),
			Data:       fonts.NotoSansRegularTTF,
			WeightMin:  0,
			WeightMax:  0,
			IsVariable: false,
		},
		{
			Family:     fonts.NotoSansFamilyName,
			Weight:     fontWeightBold,
			Style:      int(layouter_domain.FontStyleNormal),
			Data:       fonts.NotoSansBoldTTF,
			WeightMin:  0,
			WeightMax:  0,
			IsVariable: false,
		},
	}
}

// newDevWatcher creates the development watcher, reporting its events and any event loss
// to the source index when there is one.
//
// Takes sandboxFactory (safedisk.Factory) which creates sandboxes for the watcher.
// Takes sourceIndex (*sourceset_domain.SourceIndex) which the events maintain, or nil.
// Takes replaceClosure (*lifecycle_adapters.ReplaceClosureWatch) which the watcher serves
// with flat watches of replace-target directories, or nil.
//
// Returns lifecycle_domain.FileSystemWatcher which is the watcher.
// Returns error when the watcher cannot be created.
func newDevWatcher(
	sandboxFactory safedisk.Factory,
	sourceIndex *sourceset_domain.SourceIndex,
	replaceClosure *lifecycle_adapters.ReplaceClosureWatch,
) (lifecycle_domain.FileSystemWatcher, error) {
	if sourceIndex == nil {
		return lifecycle_adapters.NewFSNotifyWatcher(sandboxFactory)
	}
	watcher, err := lifecycle_adapters.NewFSNotifyWatcher(sandboxFactory, lifecycle_adapters.WithOverflowHandler(sourceIndex.Reindex))
	if err != nil {
		return nil, err
	}
	if replaceClosure == nil {
		return lifecycle_adapters.NewSourceIndexingWatcher(watcher, sourceIndex, 0), nil
	}
	return lifecycle_adapters.NewSourceIndexingWatcher(watcher, sourceIndex, 0, lifecycle_adapters.WithReplaceClosureWatch(replaceClosure)), nil
}
