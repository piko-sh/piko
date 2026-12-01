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

package daemon_domain

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/seo/seo_adapters"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// gracefulShutdownTimeout bounds how long the daemon waits for its services to shut down
	// after a stop signal.
	gracefulShutdownTimeout = 10 * time.Second
)

// DaemonServiceDependencies contains all dependencies needed to create a DaemonService.
// Struct-based dependency injection improves testability by making dependencies explicit
// and easier to mock.
//
// Build-triggered operations (asset manifest, interpreted mode, routing) are handled by
// the lifecycle service. The daemon focuses on HTTP serving, signal handling, and SEO
// artefact generation.
type DaemonServiceDependencies struct {
	// OrchestratorService handles task scheduling and coordination.
	OrchestratorService orchestrator_domain.OrchestratorService

	// SignalNotifier is optional - if nil, defaults to osSignalNotifier. Inject a mock to
	// control shutdown timing in tests without real OS signals.
	SignalNotifier SignalNotifier

	// HealthServer is the server for health checks; nil disables health checks.
	HealthServer ServerAdapter

	// TLSRedirectServer is the plain HTTP server that redirects to HTTPS; nil disables the
	// redirect.
	TLSRedirectServer ServerAdapter

	// HealthRouter serves health check endpoint requests.
	HealthRouter http.Handler

	// BuildEvents supplies full-build notifications for SEO regeneration and is nil in
	// production serving mode.
	BuildEvents BuildEventSource

	// DrainSignaller marks readiness probes as unhealthy during shutdown. When nil, no drain
	// signal is sent before shutting down servers.
	DrainSignaller DrainSignaller

	// Server is the HTTP server adapter for handling requests.
	Server ServerAdapter

	// FinalRouter is the fully configured HTTP handler for the daemon.
	FinalRouter http.Handler

	// SEOService provides search engine optimisation operations.
	SEOService SEOServicePort

	// I18nLocales is the full configured locale set, forwarded to the SEO translator so
	// pages that declare a SupportedLocales() function receive hreflang alternates.
	I18nLocales []string

	// OnServerBound is an optional callback invoked after the main HTTP server successfully
	// binds to a port, receiving the resolved listen address.
	OnServerBound func(address string)

	// WatchMode points to the build config's WatchMode flag, allowing RunProd to disable
	// file watching. Nil is safe and means no mutation occurs.
	WatchMode *bool

	// OnHealthBound is an optional callback invoked after the health server successfully
	// binds to a port, receiving the resolved listen address.
	OnHealthBound func(address string)

	// DaemonConfig holds the resolved network and health probe values needed by the daemon
	// lifecycle. All fields are value types; pointer-to-value conversion is performed in the
	// bootstrap layer.
	DaemonConfig DaemonConfig
}

// daemonService is the core domain service for the Piko runtime daemon. It implements
// DaemonService and manages the application lifecycle, including starting and stopping
// the HTTP server and handling graceful shutdown.
//
// Build-triggered operations (asset manifest processing, interpreted mode handling, route
// reloading) are handled by the lifecycle service. The daemon only processes SEO
// artefacts from build notifications.
type daemonService struct {
	// buildEvents supplies notifications when the daemon runs with a build event source.
	buildEvents BuildEventSource

	// healthRouter is the HTTP handler for health check endpoints.
	healthRouter http.Handler

	// healthServer is the HTTP server adapter for health check endpoints.
	healthServer ServerAdapter

	// orchestratorService manages task orchestration; nil until the daemon starts.
	orchestratorService orchestrator_domain.OrchestratorService

	// drainSignaller marks readiness probes as unhealthy during shutdown; nil when health
	// probes are disabled.
	drainSignaller DrainSignaller

	// signalNotifier handles OS signal listening for graceful shutdown.
	signalNotifier SignalNotifier

	// serverAdapter handles HTTP server operations for the main server.
	serverAdapter ServerAdapter

	// tlsRedirectServer handles HTTP-to-HTTPS redirect; nil when disabled.
	tlsRedirectServer ServerAdapter

	// seoService generates SEO output for projects; nil disables SEO processing.
	seoService SEOServicePort

	// i18nLocales is the full configured locale set, forwarded to the SEO translator so
	// pages that declare a SupportedLocales() function receive hreflang alternates.
	i18nLocales []string

	// finalRouter is the HTTP handler that processes requests after tracing is set up.
	finalRouter http.Handler

	// stopChan signals the service to begin shutdown when Stop is called.
	stopChan chan struct{}

	// seo runs SEO regeneration one build at a time, latest generation wins.
	seo *seoCoalescer

	// watchMode points to the build config's WatchMode flag.
	watchMode *bool

	// daemonConfig holds resolved network and health probe values as plain types.
	daemonConfig DaemonConfig

	// stopOnce guards single closure of the stop channel.
	stopOnce sync.Once
}

// fallbackSignalNotifier implements SignalNotifier using signal.NotifyContext. It is used
// when no notifier is provided, to avoid a circular dependency.
type fallbackSignalNotifier struct{}

// NotifyContext returns a context that is cancelled on SIGINT or SIGTERM.
//
// Returns context.Context which is cancelled when a signal is received.
// Returns context.CancelFunc which stops listening for signals when called.
func (*fallbackSignalNotifier) NotifyContext(parent context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(parent, syscall.SIGINT, syscall.SIGTERM)
}

// RunDev starts the daemon in development mode. It launches the server, file watcher, and
// asset orchestrator at the same time.
//
// Returns error when setup fails or a fatal error occurs during operation.
func (ds *daemonService) RunDev(parentCtx context.Context) error {
	ctx, span, l := log.Span(parentCtx, "DaemonService.RunDev")
	defer span.End()

	l.Internal(ctx, "Daemon service is starting up in Development Mode...")
	checkHostConfiguration(ctx)
	fileEventsProcessed.Add(ctx, 1)

	signalCtx, cancelSignal := ds.signalNotifier.NotifyContext(ctx)
	defer cancelSignal()
	l.Internal(ctx, "Setting up signal handlers for graceful shutdown")

	serverErrChan := ds.launchDaemonProcess(signalCtx)
	unsubscribe := ds.subscribeToCoordinator(signalCtx)
	defer unsubscribe()

	return ds.awaitShutdownDev(signalCtx, span, serverErrChan)
}

// RunProd starts the daemon in production mode. It does not start the file watcher and
// assumes all artefacts are pre-built.
//
// Returns error when the daemon main process fails.
func (ds *daemonService) RunProd(parentCtx context.Context) error {
	ctx, span, l := log.Span(parentCtx, "DaemonService.RunProd")
	defer span.End()

	l.Internal(ctx, "Daemon service is starting up in Production Mode...")

	checkHostConfiguration(ctx)

	fileEventsProcessed.Add(ctx, 1)

	signalCtx, cancel := ds.signalNotifier.NotifyContext(ctx)
	defer cancel()
	l.Internal(ctx, "Setting up signal handlers for graceful shutdown")

	if ds.watchMode != nil {
		*ds.watchMode = false
	}

	l.Internal(ctx, "Delegating to main daemon process")
	err := ds.runDaemonMain(signalCtx)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		l.ReportError(ctx, span, err, "Daemon main process failed")
	}

	if err != nil {
		return fmt.Errorf("running daemon main process: %w", err)
	}
	return nil
}

// Stop shuts down the daemon service in an orderly way.
//
// Returns error when the shutdown process fails.
func (ds *daemonService) Stop(ctx context.Context) error {
	ctx, span, l := log.Span(ctx, "DaemonService.Stop")
	defer span.End()

	l.Internal(ctx, "Stop requested, initiating graceful shutdown...")

	l.Internal(ctx, "Closing stop channel to signal shutdown")
	ds.stopOnce.Do(func() {
		close(ds.stopChan)
	})

	l.Internal(ctx, "Stopping SEO artefact generation...")
	ds.seo.stop(errSEOGenerationStopped)

	l.Internal(ctx, "Stopping orchestrator service")
	if ds.orchestratorService != nil {
		ds.orchestratorService.Stop()
	}

	l.Internal(ctx, "Delegating to shutdown process")
	err := ds.shutdown(ctx)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "Shutdown process failed")
		return fmt.Errorf("shutting down daemon services: %w", err)
	}
	span.SetStatus(codes.Ok, "Shutdown completed successfully")
	return nil
}

// GetHandler returns the HTTP handler for serving requests. Use it to test without
// starting the full server.
//
// Returns http.Handler which processes incoming HTTP requests.
func (ds *daemonService) GetHandler() http.Handler {
	return ds.finalRouter
}

// launchDaemonProcess starts the main daemon process in a background task, running the
// main loop and closing the error channel on exit.
//
// Returns chan error which receives any fatal errors from the daemon process and is
// closed when the process exits.
//
// Concurrent goroutine is spawned to run the main daemon loop in the background.
func (ds *daemonService) launchDaemonProcess(ctx context.Context) chan error {
	ctx, l := logger_domain.From(ctx, log)
	serverErrChan := make(chan error, 1)

	go func() {
		defer close(serverErrChan)
		defer goroutine.RecoverPanicToChannel(ctx, "daemon.launchDaemonProcess", serverErrChan)
		l.Internal(ctx, "Launching main daemon process in background...")
		err := ds.runDaemonMain(ctx)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			l.Error(ctx, "Daemon main process failed", logger_domain.Error(err))
			serverErrChan <- err
		}
	}()

	l.Internal(ctx, "HTTP server is starting...")
	return serverErrChan
}

// subscribeToCoordinator subscribes the daemon to its configured build event source.
//
// Returns func() which ends the subscription, or does nothing without an event source.
//
// Spawns a goroutine to handle incoming build notifications. The goroutine runs until the
// context is cancelled.
func (ds *daemonService) subscribeToCoordinator(ctx context.Context) func() {
	if ds.buildEvents == nil {
		return func() {}
	}

	buildNotifications, unsubscribe := ds.buildEvents.Subscribe("daemon-watcher")
	go ds.handleBuildNotifications(ctx, buildNotifications)
	return unsubscribe
}

// awaitShutdownDev waits for a shutdown signal or server error in dev mode.
//
// Takes span (trace.Span) which records the shutdown status.
// Takes serverErrChan (chan error) which receives server errors.
//
// Returns error when the server fails or when shutdown fails.
func (ds *daemonService) awaitShutdownDev(
	signalCtx context.Context,
	span trace.Span,
	serverErrChan chan error,
) error {
	signalCtx, l := logger_domain.From(signalCtx, log)
	select {
	case <-signalCtx.Done():
		cause := context.Cause(signalCtx)
		causeMessage := "unknown"
		if cause != nil {
			causeMessage = cause.Error()
		}
		l.Notice(signalCtx, "Shutdown signal received, initiating graceful shutdown.",
			logger_domain.String("cause", causeMessage),
		)
		span.SetStatus(codes.Ok, "Shutdown signal received")

	case err := <-serverErrChan:

		if err == nil && signalCtx.Err() != nil {
			l.Notice(signalCtx, "Shutdown signal received, initiating graceful shutdown.",
				logger_domain.String("cause", signalCtx.Err().Error()),
			)
			span.SetStatus(codes.Ok, "Shutdown signal received")
			break
		}
		if err == nil {
			err = errors.New("server exited without error")
		}
		l.Error(signalCtx, "HTTP server stopped unexpectedly", logger_domain.Error(err))
		span.RecordError(err)
		span.SetStatus(codes.Error, "HTTP server failed")
		return fmt.Errorf("HTTP server stopped unexpectedly: %w", err)
	}

	l.Internal(signalCtx, "Starting graceful shutdown of services...")
	shutdownCtx, cancelShutdown := context.WithTimeoutCause(context.WithoutCancel(signalCtx), gracefulShutdownTimeout,
		errors.New("graceful shutdown exceeded 10s timeout"))
	defer cancelShutdown()

	if err := ds.shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutting down daemon services: %w", err)
	}
	return nil
}

// handleBuildNotifications listens for build notifications and processes them.
//
// Takes notifications (<-chan coordinator_domain.BuildNotification) which yields build
// events from the coordinator.
//
// Blocks until the context is cancelled or the channel is closed.
func (ds *daemonService) handleBuildNotifications(ctx context.Context, notifications <-chan coordinator_domain.BuildNotification) {
	defer goroutine.RecoverPanic(ctx, "daemon.handleBuildNotifications")
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Starting to listen for build notifications from coordinator...")

	for {
		select {
		case <-ctx.Done():
			l.Internal(ctx, "Stopping build notification listener.")
			return
		case notification, ok := <-notifications:
			if !ok {
				l.Warn(ctx, "Build notification channel was closed.")
				return
			}
			ds.processNotification(ctx, &notification)
		}
	}
}

// processNotification handles a single build notification.
//
// The daemon only processes SEO artefacts from build notifications. Other updates
// triggered by builds (such as asset manifest, interpreted mode, and route reloading) are
// handled by the lifecycle service.
//
// Takes notification (*coordinator_domain.BuildNotification) which contains the build
// result to process.
func (ds *daemonService) processNotification(ctx context.Context, notification *coordinator_domain.BuildNotification) {
	_, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Received new build result", logger_domain.String("causationID", notification.CausationID))

	if notification.Result == nil {
		l.Warn(ctx, "Build notification contained no result")
		return
	}

	if notification.Targeted {
		l.Trace(ctx, "Skipping SEO regeneration for a targeted build; its result covers only the rebuilt components")
		return
	}

	ds.processSEOArtefacts(ctx, notification.Result, notification.Generation)
}

// processSEOArtefacts queues background SEO regeneration for the newest eligible build.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which provides the annotation
// data to turn into SEO artefacts.
// Takes generation (coordinator_dto.BuildGeneration) which is the build's generation.
func (ds *daemonService) processSEOArtefacts(ctx context.Context, result *annotator_dto.ProjectAnnotationResult, generation coordinator_dto.BuildGeneration) {
	if ds.seoService == nil {
		return
	}
	ds.seo.submit(ctx, result, generation)
}

// regenerateSEOArtefacts turns one build into SEO artefacts.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which supplies annotations for
// SEO regeneration.
func (ds *daemonService) regenerateSEOArtefacts(ctx context.Context, result *annotator_dto.ProjectAnnotationResult) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Regenerating SEO artefacts after build...")
	projectView := seo_adapters.NewProjectViewTranslator(ds.i18nLocales).Translate(result)
	if err := ds.seoService.GenerateArtefacts(ctx, projectView); err != nil {
		if !errors.Is(err, context.Canceled) {
			l.Error(ctx, "Failed to regenerate SEO artefacts", logger_domain.Error(err))
		}
		return
	}
	l.Trace(ctx, "SEO artefacts regenerated successfully.")
}

// NewService configures the daemon and its SEO worker.
//
// Takes dependencies (*DaemonServiceDependencies) which provides all service
// dependencies.
//
// Returns DaemonService which is the configured daemon service ready for use.
func NewService(dependencies *DaemonServiceDependencies) DaemonService {
	signalNotifier := dependencies.SignalNotifier
	if signalNotifier == nil {
		signalNotifier = &fallbackSignalNotifier{}
	}

	if dependencies.OnServerBound != nil && dependencies.Server != nil {
		dependencies.Server.SetOnBound(dependencies.OnServerBound)
	}
	if dependencies.OnHealthBound != nil && dependencies.HealthServer != nil {
		dependencies.HealthServer.SetOnBound(dependencies.OnHealthBound)
	}

	service := &daemonService{
		daemonConfig:        dependencies.DaemonConfig,
		watchMode:           dependencies.WatchMode,
		buildEvents:         dependencies.BuildEvents,
		drainSignaller:      dependencies.DrainSignaller,
		finalRouter:         dependencies.FinalRouter,
		healthServer:        dependencies.HealthServer,
		healthRouter:        dependencies.HealthRouter,
		orchestratorService: dependencies.OrchestratorService,
		serverAdapter:       dependencies.Server,
		tlsRedirectServer:   dependencies.TLSRedirectServer,
		signalNotifier:      signalNotifier,
		seoService:          dependencies.SEOService,
		i18nLocales:         dependencies.I18nLocales,
		stopChan:            make(chan struct{}),
		stopOnce:            sync.Once{},
		seo:                 nil,
	}
	service.seo = newSEOCoalescer(service.regenerateSEOArtefacts)
	return service
}
