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

package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"piko.sh/piko/cmd/pikopls/internal/lsp/gopls_bridge"
	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_adapters"
	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/coordinator/coordinator_adapters"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/wdk/goroutine"
	"piko.sh/piko/wdk/logger"
)

const (
	// lspMaxCachedTypeBuilds limits cached type builds across open modules.
	lspMaxCachedTypeBuilds = 8

	// defaultMaxTypeSessions is how many modules keep a resident type session by default.
	defaultMaxTypeSessions = 1

	// lspSourceReindexInterval sets how often the server checks for changes missed by file
	// watchers.
	lspSourceReindexInterval = 2 * time.Minute

	// reindexComponent names the periodic source re-index in panic logs.
	reindexComponent = "pikopls.sourceIndex.Run"

	// idleReleaseComponent names the idle memory release loop in panic logs.
	idleReleaseComponent = "pikopls.idleRelease.Run"

	// servicesShutdownTimeout bounds the container's cleanups when the server stops.
	servicesShutdownTimeout = 10 * time.Second

	// editorGCPercent sets the default heap growth target between collections to 50 percent.
	editorGCPercent = 50
)

var (
	// errServerStopped is the cause given to background work ended because the server
	// stopped.
	errServerStopped = errors.New("language server stopped")

	// errUnknownDriver is returned for a transport mode other than stdio or tcp.
	errUnknownDriver = errors.New("unknown driver mode (must be 'stdio' or 'tcp')")

	// truthyValues are the environment values that enable a setting.
	truthyValues = []string{"1", "true", "yes", "on"}

	// falsyValues are the environment values that disable a setting.
	falsyValues = []string{"", "0", "false", "no", "off"}
)

// lspServices holds the services needed for LSP operation.
type lspServices struct {
	// container provides access to dependency-injected services.
	container *bootstrap.Container

	// goScript serves lang="gs" blocks; nil when the goscript compiler could not start.
	goScript *lsp_adapters.GoScriptLanguage

	// pathsConfig supplies workspace path settings to the LSP server.
	pathsConfig *config.PathsConfig

	// docCache stores the contents of open editor buffers.
	docCache *lsp_domain.DocumentCache

	// lspReader provides file system access for the LSP server.
	lspReader annotator_domain.FSReaderPort

	// sourceWatch feeds the source index and watches local replace targets.
	sourceWatch *lsp_adapters.WatchedSourceIndex

	// stopReindex ends the source index's periodic re-index and waits for it to return.
	stopReindex func(cause error)

	// idleRelease hands freed memory back to the operating system once analyses stop.
	idleRelease *lsp_domain.IdleMemoryReleaser

	// memoryLimiter keeps the Go soft memory limit in step with the workspace.
	memoryLimiter *lsp_domain.MemoryLimiter

	// stopIdleRelease ends the idle release loop and waits for it to return.
	stopIdleRelease func(cause error)

	// closeOnce makes Close idempotent.
	closeOnce sync.Once
}

// Close stops background work and replacement watchers once, then runs container cleanup
// with its own timeout even if ctx was cancelled.
func (s *lspServices) Close(ctx context.Context) {
	s.closeOnce.Do(func() {
		s.stopIdleRelease(errServerStopped)
		s.stopReindex(errServerStopped)
		if err := s.sourceWatch.Close(); err != nil {
			getLog().Warn(ctx, "Failed to stop the replace target watchers", logger.Error(err))
		}
		if s.goScript != nil {
			if err := s.goScript.Close(); err != nil {
				getLog().Warn(ctx, "Failed to stop the GoScript language service", logger.Error(err))
			}
		}
		releaseContainer(ctx)
	})
}

// memoryHooks connects a session's analyses and workspace size to the process's memory
// controls.
//
// Returns lsp_domain.MemoryHooks which reports analyses to the idle releaser and the
// workspace's size to the memory limiter.
func (s *lspServices) memoryHooks() lsp_domain.MemoryHooks {
	return lsp_domain.MemoryHooks{Activity: s.idleRelease, Budget: s.memoryLimiter}
}

// sessionDependencies collects the services and settings shared by the transports.
//
// Takes parsed (*options) which holds the command-line settings.
// Takes version (string) which is the server version reported to clients.
//
// Returns lsp_adapters.SessionDependencies which is shared by the transports.
// Returns error when the coordinator, resolver or component facts are unavailable.
func (s *lspServices) sessionDependencies(ctx context.Context, parsed *options, version string) (lsp_adapters.SessionDependencies, error) {
	coordinatorService, err := s.container.GetCoordinatorService()
	if err != nil {
		return lsp_adapters.SessionDependencies{}, fmt.Errorf("getting the coordinator service: %w", err)
	}
	resolver, err := s.container.GetResolver()
	if err != nil {
		return lsp_adapters.SessionDependencies{}, fmt.Errorf("getting the resolver: %w", err)
	}
	componentFacts, err := s.container.GetComponentFacts()
	if err != nil {
		return lsp_adapters.SessionDependencies{}, fmt.Errorf("getting component facts: %w", err)
	}
	goplsManager, goplsBridgeEnabled := buildGoplsManager(ctx, parsed)
	var goScript lsp_domain.GoScriptLanguagePort
	if s.goScript == nil {
		if language, err := lsp_adapters.NewGoScriptLanguage(); err != nil {
			getLog().Warn(ctx, "The GoScript language service is unavailable; lang=\"gs\" blocks get no answers", logger.Error(err))
		} else {
			s.goScript = language
		}
	}
	if s.goScript != nil {
		goScript = s.goScript
	}
	return lsp_adapters.SessionDependencies{
		CoordinatorService:  coordinatorService,
		GoScript:            goScript,
		ComponentFacts:      componentFacts,
		Resolver:            resolver,
		LSPReader:           s.lspReader,
		DocCache:            s.docCache,
		PathsConfig:         s.pathsConfig,
		GoplsManager:        goplsManager,
		Memory:              s.memoryHooks(),
		ServerVersion:       version,
		MaxMessageBytes:     parsed.maxMessageBytes,
		MaxPendingMessages:  parsed.maxPendingMessages,
		MaxEditAnalysisWait: parsed.editMaxWait,
		SchemaLimits:        parsed.schemaLimits,
		FormattingEnabled:   parsed.formatting,
		GoplsBridgeEnabled:  goplsBridgeEnabled,
	}, nil
}

// newMemoryLimiter applies the initial memory and garbage collection settings, preserving
// explicit GOMEMLIMIT and GOGC values.
//
// Takes setting (lsp_domain.MemoryLimitSetting) which is the --memory-limit setting.
// Takes operatorSet (bool) which is true when --memory-limit was given explicitly.
// Takes acceptClientSettings (bool) which is true when the process serves one client,
// which may then choose the limit.
//
// Returns *lsp_domain.MemoryLimiter which keeps the limit in step with the workspace.
// Returns error when the limiter cannot be created.
func newMemoryLimiter(ctx context.Context, setting lsp_domain.MemoryLimitSetting, operatorSet, acceptClientSettings bool) (*lsp_domain.MemoryLimiter, error) {
	userLimit := strings.TrimSpace(os.Getenv("GOMEMLIMIT")) != ""
	gcPercentApplied := strings.TrimSpace(os.Getenv("GOGC")) == ""
	if gcPercentApplied {
		debug.SetGCPercent(editorGCPercent)
	}
	limiter, err := lsp_domain.NewMemoryLimiter(lsp_domain.MemoryLimiterConfig{
		Clock:                nil,
		SetLimit:             debug.SetMemoryLimit,
		LiveHeap:             lsp_adapters.LiveHeap,
		Setting:              setting,
		OperatorSet:          operatorSet,
		UserLimit:            userLimit,
		AcceptClientSettings: acceptClientSettings,
	})
	if err != nil {
		return nil, fmt.Errorf("creating the memory limiter: %w", err)
	}
	getLog().Info(ctx, "Memory limit configured",
		logger.Int64("limitBytes", limiter.Apply()),
		logger.Bool("fromGOMEMLIMIT", userLimit),
		logger.Bool("editorGCPercent", gcPercentApplied))
	return limiter, nil
}

// initialiseLSP creates the language server services and starts their background loops.
//
// If setup fails, initialiseLSP cleans up the services already created.
//
// Takes parsed (*options) which holds the command-line settings.
// Takes memoryLimiter (*lsp_domain.MemoryLimiter) which keeps the Go soft memory limit in
// step with the workspace.
//
// Returns *lspServices which owns the services and background loops until Close.
// Returns error when the container, idle releaser or file reader cannot be created.
func initialiseLSP(ctx context.Context, parsed *options, memoryLimiter *lsp_domain.MemoryLimiter) (*lspServices, error) {
	container, err := bootstrap.ConfigAndContainer(ctx, &bootstrap.Dependencies{
		AppRouter:           chi.NewRouter(),
		InterpreterPool:     nil,
		InterpreterProvider: nil,
	})
	if err != nil {
		releaseContainer(ctx)
		return nil, fmt.Errorf("bootstrapping the container: %w", err)
	}

	container.SetCompilerDebugLogsEnabled(false)
	container.SetTypeInspectorMaxCachedBuilds(lspMaxCachedTypeBuilds)
	container.SetTypeInspectorMaxResidentModules(parsed.maxTypeSessions)
	container.UseEditorTypeBuilds()

	sourceIndex := container.UseSourceIndex()
	sandboxFactory, err := container.GetSandboxFactory()
	if err != nil {
		getLog().Warn(ctx, "No sandbox factory for the replace target watchers; they watch without one", logger.Error(err))
		sandboxFactory = nil
	}
	sourceWatch := lsp_adapters.NewWatchedSourceIndex(sourceIndex, lsp_adapters.NewFSNotifyWatcherFactory(sandboxFactory))
	docCache := lsp_domain.NewDocumentCache(lsp_domain.WithSourceIndex(sourceWatch))
	lspReader, err := lsp_adapters.NewLspFSReader(docCache, lsp_adapters.NewOsFSReader())
	if err != nil {
		return nil, abandonServices(ctx, sourceWatch, fmt.Errorf("creating the LSP file reader: %w", err))
	}
	idleRelease, err := lsp_domain.NewIdleMemoryReleaser(lsp_domain.IdleMemoryReleaserConfig{
		Clock:        nil,
		Release:      debug.FreeOSMemory,
		OnIdle:       []func(ctx context.Context){func(ctx context.Context) { container.ReleaseTypeSessions(ctx) }},
		AfterRelease: []func(){func() { memoryLimiter.Apply() }},
		IdlePeriod:   parsed.idleRelease,
	})
	if err != nil {
		return nil, abandonServices(ctx, sourceWatch, fmt.Errorf("creating the idle memory releaser: %w", err))
	}

	container.UseReplaceDirectoryWatcher(sourceWatch)
	container.SetCoordinatorDiagnosticOutputOverride(coordinator_adapters.NewSilentDiagnosticOutput())
	container.SetFSReaderOverride(lspReader)
	container.SetRenderRegistryOverride(lsp_adapters.NewNoopRenderRegistry())

	memoryLimiter.OnFullAnalysis(idleRelease.RequestRelease)
	return &lspServices{
		container:   container,
		pathsConfig: &container.GetServerConfig().Paths,
		docCache:    docCache,
		lspReader:   lspReader,
		sourceWatch: sourceWatch,
		stopReindex: startBackground(reindexComponent, func(ctx context.Context) {
			sourceIndex.Run(ctx, lspSourceReindexInterval)
		}),
		idleRelease:     idleRelease,
		memoryLimiter:   memoryLimiter,
		stopIdleRelease: startBackground(idleReleaseComponent, idleRelease.Run),
		closeOnce:       sync.Once{},
	}, nil
}

// createDriver creates the transport adapter for the mode.
//
// Takes driverMode (string) which specifies the driver type ("stdio" or "tcp").
// Takes tcpAddr (string) which specifies the TCP address when using TCP mode.
// Takes version (string) which is the server version reported in serverInfo.
// Takes protocolLogPath (string) which is the stdio JSON-RPC protocol log file, or empty
// to disable protocol logging.
// Takes parsed (*options) which holds the command-line settings.
// Takes services (*lspServices) which provides the required service dependencies.
//
// Returns lsp_domain.LSPServerPort which is the configured LSP server driver.
// Returns error when the session dependencies are unavailable, the adapter rejects them,
// or the mode is unknown.
func createDriver(ctx context.Context, driverMode, tcpAddr, version, protocolLogPath string, parsed *options, services *lspServices) (lsp_domain.LSPServerPort, error) {
	if driverMode != driverStdio && driverMode != driverTCP {
		return nil, fmt.Errorf("%w: %q", errUnknownDriver, driverMode)
	}
	session, err := services.sessionDependencies(ctx, parsed, version)
	if err != nil {
		return nil, err
	}
	if driverMode == driverTCP {
		getLog().Info(ctx, "Creating TCP driver adapter", logger.String("address", tcpAddr))
		return lsp_adapters.NewTCPAdapter(lsp_adapters.TCPAdapterDependencies{
			Addr:                        tcpAddr,
			Session:                     session,
			MaxConcurrentConnections:    parsed.maxConnections,
			ConnectionInactivityTimeout: 0,
			Listen:                      nil,
		})
	}
	getLog().Info(ctx, "Creating STDIO driver adapter")
	return lsp_adapters.NewStdioAdapter(lsp_adapters.StdioAdapterDependencies{
		ProtocolLogPath: protocolLogPath,
		Session:         session,
	})
}

// abandonServices closes the source watcher and cleans up the container after setup
// fails.
//
// Takes sourceWatch (*lsp_adapters.WatchedSourceIndex) which watches local replacement
// directories.
// Takes cause (error) which describes the setup failure.
//
// Returns error which preserves cause and includes any watcher shutdown failure.
func abandonServices(ctx context.Context, sourceWatch *lsp_adapters.WatchedSourceIndex, cause error) error {
	closeErr := sourceWatch.Close()
	releaseContainer(ctx)
	if closeErr != nil {
		return errors.Join(cause, fmt.Errorf("stopping the replace target watchers: %w", closeErr))
	}
	return cause
}

// releaseContainer runs the registered cleanups with their own timeout and clears the
// registrations.
func releaseContainer(ctx context.Context) {
	shutdown.Cleanup(context.WithoutCancel(ctx), servicesShutdownTimeout)
	shutdown.Reset()
}

// startBackground runs a loop until cancellation and logs any panic it recovers.
//
// Takes component (string) which names the loop in panic logs.
// Takes run (func(ctx context.Context)) which works until its context is cancelled.
//
// Returns func(cause error) which cancels the loop with cause and waits for it to return.
//
// Concurrency: Runs the loop on its own goroutine, which the returned function stops.
func startBackground(component string, run func(ctx context.Context)) func(cause error) {
	ctx, cancel := context.WithCancelCause(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer goroutine.RecoverPanic(ctx, component)
		run(ctx)
	}()
	return func(cause error) {
		cancel(cause)
		<-done
	}
}

// buildGoplsManager configures lazy gopls discovery and the default bridge setting.
// Clients may override the default with initializationOptions.goBridge unless the bridge
// is disabled.
//
// Takes parsed (*options) which holds the gopls flags.
//
// Returns *gopls_bridge.Manager which is the shared gopls manager.
// Returns bool which is the process-level bridge default.
func buildGoplsManager(ctx context.Context, parsed *options) (*gopls_bridge.Manager, bool) {
	return gopls_bridge.NewManager(gopls_bridge.ManagerConfig{
		GoplsPath:           cmp.Or(parsed.goplsPath, os.Getenv("PIKO_GOPLS_PATH")),
		Allow:               !parsed.goplsDisable && !envTruthy(ctx, "PIKO_LSP_GOPLS_DISABLE"),
		MaxChildren:         cmp.Or(parsed.goplsMaxChildren, envInt(ctx, "PIKO_LSP_GOPLS_MAX_CHILDREN")),
		MaxOverlaysPerChild: cmp.Or(parsed.goplsMaxOverlays, envInt(ctx, "PIKO_LSP_GOPLS_MAX_OVERLAYS")),
		Clock:               nil,
	}), parsed.goplsBridge || envTruthy(ctx, "PIKO_LSP_GOPLS_BRIDGE")
}

// envTruthy checks whether an environment switch is enabled and warns about unrecognised
// values.
//
// Takes key (string) which names the environment variable to read.
//
// Returns bool which is true for 1, true, yes or on, ignoring case and surrounding space.
func envTruthy(ctx context.Context, key string) bool {
	value := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if slices.Contains(truthyValues, value) {
		return true
	}
	if !slices.Contains(falsyValues, value) {
		getLog().Warn(ctx, "Ignoring an environment switch that is neither on nor off",
			logger.String("variable", key),
			logger.String("value", value))
	}
	return false
}

// envInt reads a nonnegative integer from the environment and warns about invalid values.
//
// Takes key (string) which names the environment variable to read.
//
// Returns int which is the parsed value, or 0 when the value is absent or invalid.
func envInt(ctx context.Context, key string) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return 0
	}
	parsed, parseErr := strconv.Atoi(value)
	if parseErr != nil || parsed < 0 {
		getLog().Warn(ctx, "Ignoring an environment setting that is not a nonnegative integer",
			logger.String("variable", key),
			logger.String("value", value))
		return 0
	}
	return parsed
}
