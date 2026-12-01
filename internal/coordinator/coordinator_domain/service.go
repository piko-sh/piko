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

package coordinator_domain

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

// coordinatorOptions holds configuration for the coordinator service. Fields are ordered
// for optimal memory alignment.
type coordinatorOptions struct {
	// fileHashCache stores file hashes to avoid reading files that have not changed.
	fileHashCache FileHashCachePort

	// typeUniverse adds external type-resolution inputs to the introspection key when
	// configured.
	typeUniverse TypeUniverseFingerprintPort

	// diagnosticOutput specifies where to write diagnostic messages; nil means silent.
	diagnosticOutput DiagnosticOutputPort

	// clock provides time operations; nil defaults to RealClock.
	clock clock.Clock

	// baseDirSandbox provides file access within the project base directory.
	baseDirSandbox safedisk.Sandbox

	// sandboxFactory creates sandboxes with validated paths. When set and baseDirSandbox is
	// nil, the factory is used before falling back to NewNoOpSandbox.
	sandboxFactory safedisk.Factory

	// debounceDuration is the wait time before processing changes; 0 means immediate.
	debounceDuration time.Duration

	// maxBuildWaitDuration limits how long a caller waits for a build result and defaults to
	// defaultMaxBuildWaitDuration.
	maxBuildWaitDuration time.Duration

	// scriptFactsMemoLimit bounds the script cache, with nonpositive values selecting the
	// default.
	scriptFactsMemoLimit int

	// verifyFileHashesOnHit distrusts every cached file hash, for debugging the cache.
	verifyFileHashesOnHit bool
}

// CoordinatorOption is a functional option for configuring the coordinator service.
type CoordinatorOption func(*coordinatorOptions)

// coordinatorService implements the CoordinatorService interface. It is the stateful,
// long-lived service that manages the entire build lifecycle, including caching, state
// management, debouncing, and preventing concurrent builds (cache stampede protection).
type coordinatorService struct {
	// lastTriggerTime records when the last build was triggered; zero means no build has
	// happened yet.
	lastTriggerTime time.Time

	// diagnosticOutput sends diagnostics to the user; nil in LSP mode.
	diagnosticOutput DiagnosticOutputPort

	// introspectionCache stores tier 1 type introspection results.
	introspectionCache IntrospectionCachePort

	// resolver provides path resolution and base directory access.
	resolver resolver_domain.ResolverPort

	// fsReader reads source files from the file system.
	fsReader annotator_domain.FSReaderPort

	// annotator handles code annotation and runs introspection phases.
	annotator annotator_domain.AnnotatorPort

	// debounceTimer schedules the next rebuild; nil when no build is waiting.
	debounceTimer clock.Timer

	// cache stores complete annotation results for Tier 2 caching.
	cache BuildResultCachePort

	// clock provides time functions for debounce timing.
	clock clock.Clock

	// fileHashCache stores file hashes to avoid reading unchanged files; nil disables
	// caching.
	fileHashCache FileHashCachePort

	// typeUniverse adds external type-resolution inputs to the introspection key when
	// configured.
	typeUniverse TypeUniverseFingerprintPort

	// results holds the last full-build result and the last successful one under mu.
	results lastResults

	// baseDirSandbox provides file access within the project base directory.
	baseDirSandbox safedisk.Sandbox

	// sandboxFactory creates sandboxes with validated paths. When set, the factory is
	// preferred over NewNoOpSandbox for fallback sandbox creation.
	sandboxFactory safedisk.Factory

	// pendingBuilds holds the most recent queued build request per target signature.
	pendingBuilds map[string]*coordinator_dto.BuildRequest

	// inFlight identifies the running build and is nil while the loop is idle.
	inFlight atomic.Pointer[inFlightBuild]

	// shutdown signals the coordinator to stop processing.
	shutdown chan struct{}

	// subscribers maps unique IDs to active subscribers.
	subscribers map[uint64]subscriber

	// rebuildSignal wakes the build loop when one or more builds are queued.
	rebuildSignal chan struct{}

	// pendingPrepared stores the prepared sources for each queued request under pendingMu.
	// Replacing a request drops its snapshot.
	pendingPrepared map[*coordinator_dto.BuildRequest]*preparedSources

	// heldForRunning holds requests that may match a running build once its input hash is
	// known. The pendingMu lock protects the list.
	heldForRunning []heldRequest

	// styleDependencies records which stylesheets each module's components import.
	styleDependencies *styleDependencyIndex

	// status holds the current build state and most recent result.
	status buildStatus

	// waiters stores pending build requests, keyed by input hash.
	waiters sync.Map

	// baseDirSandboxPath is the path for which the cached sandbox was created.
	baseDirSandboxPath string

	// pendingOrder lists queued build signatures in their original arrival order.
	pendingOrder []string

	// scriptFacts caches script hashes, imports and template inputs to introspection.
	scriptFacts scriptFactsMemo

	// wg tracks the build loop goroutine for graceful shutdown.
	wg sync.WaitGroup

	// maxBuildWaitDuration is the longest time a caller waits for a build result.
	maxBuildWaitDuration time.Duration

	// fastPathFallbacks counts fast path builds that fell back to the slow path.
	fastPathFallbacks atomic.Uint64

	// generationSeq is the last build generation handed out.
	generationSeq atomic.Uint64

	// invalidationEpoch is incremented by Invalidate(). Builds that started before the
	// current epoch must not write to the cache, as their results are stale.
	invalidationEpoch atomic.Uint64

	// nextSubID is the next subscription ID to assign.
	nextSubID uint64

	// debounceDuration is the shortest time allowed between build triggers.
	debounceDuration time.Duration

	// mu guards access to coordinator state fields.
	mu sync.RWMutex

	// subMutex guards access to the subscribers map.
	subMutex sync.RWMutex

	// buildMu serialises invalidation with the build loop until each build's waiters are
	// notified.
	buildMu sync.Mutex

	// debounceMutex guards access to the debounce timer.
	debounceMutex sync.Mutex

	// pendingMu guards access to the pendingBuilds map.
	pendingMu sync.Mutex

	// shutdownOnce makes Shutdown safe to call more than once.
	shutdownOnce sync.Once

	// verifyFileHashesOnHit distrusts every cached file hash, for debugging the cache.
	verifyFileHashesOnHit bool
}

// LastResultOrBuild returns the last successful full result or builds one on a cold
// start.
//
// Callers can read the shared result concurrently. Once populated, the result is reused
// regardless of the supplied request.
//
// Takes request (coordinator_dto.PreparedRequest) which describes the cold-start build.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the annotation data for
// the project.
// Returns error when the cold-start build fails or cannot be completed.
func (s *coordinatorService) LastResultOrBuild(
	ctx context.Context,
	request coordinator_dto.PreparedRequest,
) (*annotator_dto.ProjectAnnotationResult, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "CoordinatorService.LastResultOrBuild")
	defer span.End()

	if result, ok := s.GetLastSuccessfulBuild(); ok {
		l.Trace("LastResultOrBuild: returning the last successful build.")
		span.SetAttributes(attribute.String("result.source", "memory"))
		return result, nil
	}

	l.Trace("LastResultOrBuild: no successful build yet, building.")
	span.SetAttributes(attribute.String("result.source", "build"))
	return s.GetOrBuildProject(ctx, request)
}

// Shutdown stops the coordinator and releases build waiters and subscribers.
//
// All callers wait for the same shutdown. The wait for the build loop ends at the
// shutdown deadline.
func (s *coordinatorService) Shutdown(ctx context.Context) {
	s.shutdownOnce.Do(func() {
		s.shutdownNow(ctx)
	})
}

// RequestRebuild queues a build without waiting for completion.
//
// Requests from multiple callers share a debounce timer. The first request after a
// cooldown wakes the build loop immediately.
//
// Takes request (coordinator_dto.PreparedRequest) which describes the build.
func (s *coordinatorService) RequestRebuild(ctx context.Context, request coordinator_dto.PreparedRequest) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "CoordinatorService.RequestRebuild")
	defer span.End()
	l.Trace("Rebuild requested.")

	s.requestRebuild(ctx, request.BuildRequest(), nil)
}

// GetStatus returns the current build status.
//
// Returns buildStatus which shows the current state of the build.
//
// Safe for concurrent use.
func (s *coordinatorService) GetStatus() buildStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}

// GetLastSuccessfulBuild returns the most recent successfully completed build result.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the build result, or nil
// if no successful build exists.
// Returns bool which indicates whether a successful build result was found.
//
// Safe for concurrent use. Uses a read lock to protect access to the status.
func (s *coordinatorService) GetLastSuccessfulBuild() (*annotator_dto.ProjectAnnotationResult, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.results.successful != nil {
		return s.results.successful, true
	}
	return nil, false
}

// Invalidate discards queued builds and clears cached annotation state after the running
// build finishes.
//
// The invalidation epoch prevents the running build from publishing stale results.
// Discarded requests receive ErrBuildInvalidated.
//
// Returns error when the annotation cache cannot be cleared.
//
// Safe for concurrent use. Must not be called from inside a build (for example from a
// build notification handled synchronously by the build loop), since it waits for the
// running build and would deadlock.
func (s *coordinatorService) Invalidate(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "CoordinatorService.Invalidate")
	defer span.End()

	l.Internal("Invalidating Tier 2 (annotation cache) only. Tier 1 (introspection) preserved for fast-path rebuilds.")

	s.invalidationEpoch.Add(1)

	s.debounceMutex.Lock()
	if s.debounceTimer != nil {
		s.debounceTimer.Stop()
	}
	s.debounceMutex.Unlock()

	s.drainRebuildTrigger(ctx)

	s.buildMu.Lock()
	defer s.buildMu.Unlock()

	if err := s.cache.Clear(ctx); err != nil {
		l.ReportError(span, err, "Failed to clear annotation cache")
		cacheErrorCount.Add(ctx, 1)
		return fmt.Errorf("clearing annotation cache: %w", err)
	}
	l.Internal("Annotation cache (Tier 2) cleared.")

	s.mu.Lock()
	s.results.forget()
	s.status.Result = nil
	s.mu.Unlock()

	l.Internal("In-memory status result cleared. Full invalidation complete.")
	return nil
}

// shutdownNow stops the build loop and its debounce timer, then releases waiters and
// subscribers.
//
// Concurrency: Shutdown calls this method once. It bounds the wait for the build loop
// before releasing waiters and stopping subscribers.
func (s *coordinatorService) shutdownNow(ctx context.Context) {
	shutdownCtx := context.WithoutCancel(ctx)
	shutdownCtx, sl := logger_domain.From(shutdownCtx, log)
	sl.Internal("Shutting down coordinator service...")
	close(s.shutdown)

	s.debounceMutex.Lock()
	if s.debounceTimer != nil {
		s.debounceTimer.Stop()
	}
	s.debounceMutex.Unlock()

	loopStopped := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(loopStopped)
	}()
	shutdownTimer := s.clock.NewTimer(coordinatorShutdownTimeout)
	defer shutdownTimer.Stop()
	select {
	case <-loopStopped:
	case <-shutdownTimer.C():
		sl.Warn("Coordinator build loop did not stop within the deadline; abandoning the wait",
			logger_domain.String("timeout", coordinatorShutdownTimeout.String()))
	}

	s.drainRebuildTrigger(shutdownCtx)
	s.notifyAllWaiters(shutdownCtx, ErrBuildInvalidated)
	s.stopNotificationPumps()

	if s.fileHashCache != nil {
		if err := s.fileHashCache.Persist(shutdownCtx); err != nil {
			sl.Error("Failed to persist file hash cache during shutdown.", logger_domain.Error(err))
		}
	}

	sl.Internal("Coordinator service shut down gracefully.")
}

// drainRebuildTrigger discards any queued build requests and the pending wake signal.
//
// Concurrency: acquires pendingMu while clearing the pendingBuilds map, then drains the
// rebuildSignal channel.
func (s *coordinatorService) drainRebuildTrigger(ctx context.Context) {
	s.pendingMu.Lock()
	discarded := make([]string, 0, len(s.pendingBuilds))
	for signature := range s.pendingBuilds {
		discarded = append(discarded, signature)
	}
	clear(s.pendingBuilds)
	clear(s.pendingPrepared)
	s.pendingOrder = nil
	s.pendingMu.Unlock()

	for _, signature := range discarded {
		s.notifyWaiters(ctx, signature, nil, coordinator_dto.BuildGeneration{}, ErrBuildInvalidated)
	}
	for {
		select {
		case <-s.rebuildSignal:
		default:
			return
		}
	}
}

// initialisePostCreation handles post-creation initialisation: loading the file hash
// cache and creating the sandbox.
func (s *coordinatorService) initialisePostCreation(ctx context.Context) {
	ctx, il := logger_domain.From(ctx, log)
	if s.fileHashCache != nil {
		if err := s.fileHashCache.Load(ctx); err != nil {
			il.Warn("Failed to load file hash cache, performance may be degraded.", logger_domain.Error(err))
		}
	}

	if s.baseDirSandbox == nil {
		baseDir := s.resolver.GetBaseDir()
		if baseDir != "" {
			var sandbox safedisk.Sandbox
			var err error
			if s.sandboxFactory != nil {
				sandbox, err = s.sandboxFactory.Create("coordinator base dir", baseDir, safedisk.ModeReadOnly)
			} else {
				sandbox, err = safedisk.NewNoOpSandbox(baseDir, safedisk.ModeReadOnly)
			}
			if err != nil {
				il.Warn("Failed to create base directory sandbox, file operations may use direct OS calls.",
					logger_domain.Error(err),
					logger_domain.String("base_dir", baseDir))
			} else {
				s.baseDirSandbox = sandbox
				s.baseDirSandboxPath = baseDir
			}
		}
	} else {
		s.baseDirSandboxPath = s.resolver.GetBaseDir()
	}
}

// requestRebuild queues a request, with the sources already prepared for it when the
// caller has them, and wakes the build loop subject to debouncing.
//
// Takes requestToBuild (*coordinator_dto.BuildRequest) which is the request to queue.
// Takes prepared (*preparedSources) which supplies a reusable snapshot, or is nil to
// prepare one on the build loop.
func (s *coordinatorService) requestRebuild(ctx context.Context, requestToBuild *coordinator_dto.BuildRequest, prepared *preparedSources) {
	s.markBuilding()
	s.enqueuePreparedBuild(ctx, requestToBuild, prepared)
	s.wakeBuildLoop(ctx)
}

// requestRebuildForWaiter queues the waiter's request unless the running build covers the
// same inputs.
//
// Takes requestToBuild (*coordinator_dto.BuildRequest) which is the waiter's request.
// Takes prepared (*preparedSources) which carries its snapshot and input hash.
func (s *coordinatorService) requestRebuildForWaiter(ctx context.Context, requestToBuild *coordinator_dto.BuildRequest, prepared *preparedSources) {
	s.markBuilding()
	if !s.enqueueUnlessInFlight(ctx, requestToBuild, prepared) {
		return
	}
	s.wakeBuildLoop(ctx)
}

// markBuilding records that a build has been requested.
//
// Concurrency: The status lock protects the update.
func (s *coordinatorService) markBuilding() {
	s.mu.Lock()
	s.status.State = stateBuilding
	s.mu.Unlock()
}

// wakeBuildLoop signals the build loop straight away when the debounce cooldown has
// elapsed, and otherwise schedules a trailing-edge signal.
//
// Concurrency: Concurrent rebuild requests share the debounce timer.
func (s *coordinatorService) wakeBuildLoop(ctx context.Context) {
	ctx, l := logger_domain.From(ctx, log)
	s.debounceMutex.Lock()
	defer s.debounceMutex.Unlock()

	now := s.clock.Now()
	if s.lastTriggerTime.IsZero() || now.Sub(s.lastTriggerTime) > s.debounceDuration {
		l.Trace("Debounce cooldown elapsed (or first trigger). Triggering immediate build.")
		s.lastTriggerTime = now
		s.signalRebuild(ctx)
		return
	}

	if s.debounceTimer != nil {
		s.debounceTimer.Stop()
	}

	l.Trace("Within debounce window. Scheduling trailing-edge rebuild.")
	s.debounceTimer = s.clock.AfterFunc(s.debounceDuration, func() {
		_, dl := logger_domain.From(ctx, log)
		dl.Trace("Trailing-edge debounce timer fired.")
		s.debounceMutex.Lock()
		defer s.debounceMutex.Unlock()
		s.lastTriggerTime = s.clock.Now()
		s.signalRebuild(ctx)
	})
}

// WithDebounceDuration sets the debounce duration for build requests.
//
// Takes d (time.Duration) which sets how long to wait before processing a build request.
// Values of zero or less are ignored.
//
// Returns CoordinatorOption which configures the coordinator's debounce behaviour.
func WithDebounceDuration(d time.Duration) CoordinatorOption {
	return func(o *coordinatorOptions) {
		if d > 0 {
			o.debounceDuration = d
		}
	}
}

// WithMaxBuildWaitDuration sets the maximum time a caller waits for a build result before
// timing out, defaulting to 5 minutes and worth increasing for integration tests under
// heavy system load.
//
// Takes d (time.Duration) which sets the maximum wait time. Values of zero or less are
// ignored.
//
// Returns CoordinatorOption which configures the coordinator's build wait timeout.
func WithMaxBuildWaitDuration(d time.Duration) CoordinatorOption {
	return func(o *coordinatorOptions) {
		if d > 0 {
			o.maxBuildWaitDuration = d
		}
	}
}

// WithFileHashCache sets the file hash cache for read optimisation. If not provided, all
// files will be read in full during hash calculation.
//
// Takes cache (FileHashCachePort) which provides the cache for file hash lookups.
//
// Returns CoordinatorOption which configures the coordinator with the cache.
func WithFileHashCache(cache FileHashCachePort) CoordinatorOption {
	return func(o *coordinatorOptions) {
		o.fileHashCache = cache
	}
}

// WithTypeUniverseFingerprint includes external type-resolution inputs in the
// introspection cache key.
//
// Takes port (TypeUniverseFingerprintPort) which computes the fingerprint.
//
// Returns CoordinatorOption which applies it.
func WithTypeUniverseFingerprint(port TypeUniverseFingerprintPort) CoordinatorOption {
	return func(o *coordinatorOptions) {
		o.typeUniverse = port
	}
}

// WithVerifyFileHashesOnHit forces source content verification on matching file metadata.
//
// Takes verify (bool) which enables the behaviour.
//
// Returns CoordinatorOption which applies it.
func WithVerifyFileHashesOnHit(verify bool) CoordinatorOption {
	return func(o *coordinatorOptions) {
		o.verifyFileHashesOnHit = verify
	}
}

// WithScriptFactsMemoLimit sets the maximum number of cached script facts. A nonpositive
// limit uses the default of 4096.
//
// Takes limit (int) which is the most entries kept.
//
// Returns CoordinatorOption which applies it.
func WithScriptFactsMemoLimit(limit int) CoordinatorOption {
	return func(o *coordinatorOptions) {
		o.scriptFactsMemoLimit = limit
	}
}

// WithDiagnosticOutput sets how diagnostic messages are shown to users. Command-line
// tools use rich ANSI-formatted output, while LSP mode stays silent.
//
// Takes output (DiagnosticOutputPort) which specifies how to display messages.
//
// Returns CoordinatorOption which sets the coordinator's diagnostic output.
func WithDiagnosticOutput(output DiagnosticOutputPort) CoordinatorOption {
	return func(o *coordinatorOptions) {
		o.diagnosticOutput = output
	}
}

// WithBaseDirSandbox sets a custom sandbox for the project base directory. Use it with
// mock sandboxes for testing filesystem operations.
//
// If not provided, a real sandbox is created using safedisk.NewNoOpSandbox during service
// setup.
//
// Takes sandbox (safedisk.Sandbox) which provides filesystem access within the project
// base directory.
//
// Returns CoordinatorOption which sets up the coordinator with the given sandbox.
func WithBaseDirSandbox(sandbox safedisk.Sandbox) CoordinatorOption {
	return func(o *coordinatorOptions) {
		o.baseDirSandbox = sandbox
	}
}

// WithSandboxFactory sets the sandbox factory used for fallback sandbox creation. When
// baseDirSandbox is nil, the factory is tried before falling back to NewNoOpSandbox.
//
// Takes factory (safedisk.Factory) which creates sandboxes with validated paths.
//
// Returns CoordinatorOption which configures the coordinator with the factory.
func WithSandboxFactory(factory safedisk.Factory) CoordinatorOption {
	return func(o *coordinatorOptions) {
		o.sandboxFactory = factory
	}
}

// NewService creates a coordinator from its required dependencies and optional
// configuration.
//
// Takes annotator (AnnotatorPort) which provides code annotation capabilities.
// Takes cache (BuildResultCachePort) which stores build results.
// Takes introspectionCache (IntrospectionCachePort) which caches introspection data.
// Takes fsReader (FSReaderPort) which reads from the file system.
// Takes resolver (ResolverPort) which resolves package dependencies.
// Takes opts (CoordinatorOption) which configures optional behaviour.
//
// Returns CoordinatorService which is ready for use.
//
// Spawns a background goroutine that runs the build loop until the service is stopped.
func NewService(
	ctx context.Context,
	annotator annotator_domain.AnnotatorPort,
	cache BuildResultCachePort,
	introspectionCache IntrospectionCachePort,
	fsReader annotator_domain.FSReaderPort,
	resolver resolver_domain.ResolverPort,
	opts ...CoordinatorOption,
) CoordinatorService {
	options := applyCoordinatorOptions(opts...)
	service := newCoordinatorService(annotator, cache, introspectionCache, fsReader, resolver, options)
	service.initialisePostCreation(ctx)
	service.wg.Add(1)
	go service.buildLoop(ctx)
	return service
}

// withClock sets a custom clock for time operations. This is mainly used for testing to
// make debounce logic deterministic.
//
// Takes c (clock.Clock) which provides the clock implementation to use.
//
// Returns CoordinatorOption which configures the coordinator with the clock.
func withClock(c clock.Clock) CoordinatorOption {
	return func(o *coordinatorOptions) {
		o.clock = c
	}
}

// applyCoordinatorOptions applies the given functional options and returns the settings.
//
// Takes opts (...CoordinatorOption) which specifies the options to apply.
//
// Returns coordinatorOptions which holds the settings with defaults applied for any
// values not set.
func applyCoordinatorOptions(opts ...CoordinatorOption) coordinatorOptions {
	options := coordinatorOptions{}
	options.debounceDuration = defaultDebounceDuration
	options.maxBuildWaitDuration = defaultMaxBuildWaitDuration
	for _, opt := range opts {
		opt(&options)
	}
	if options.clock == nil {
		options.clock = clock.RealClock()
	}
	return options
}

// newCoordinatorService creates a new coordinator service with all fields initialised.
//
// Takes annotator (annotator_domain.AnnotatorPort) which provides code annotation
// capabilities.
// Takes cache (BuildResultCachePort) which stores build results.
// Takes introspectionCache (IntrospectionCachePort) which caches introspection data.
// Takes fsReader (annotator_domain.FSReaderPort) which reads from the file system.
// Takes resolver (resolver_domain.ResolverPort) which resolves package paths.
// Takes options (coordinatorOptions) which configures service behaviour.
//
// Returns *coordinatorService which is ready for use with all internal state initialised.
func newCoordinatorService(
	annotator annotator_domain.AnnotatorPort,
	cache BuildResultCachePort,
	introspectionCache IntrospectionCachePort,
	fsReader annotator_domain.FSReaderPort,
	resolver resolver_domain.ResolverPort,
	options coordinatorOptions,
) *coordinatorService {
	return &coordinatorService{
		lastTriggerTime:       time.Time{},
		clock:                 options.clock,
		resolver:              resolver,
		fsReader:              fsReader,
		annotator:             annotator,
		diagnosticOutput:      options.diagnosticOutput,
		cache:                 cache,
		introspectionCache:    introspectionCache,
		fileHashCache:         options.fileHashCache,
		typeUniverse:          options.typeUniverse,
		scriptFacts:           scriptFactsMemo{entries: nil, order: nil, limit: options.scriptFactsMemoLimit, mu: sync.Mutex{}},
		verifyFileHashesOnHit: options.verifyFileHashesOnHit,
		baseDirSandbox:        options.baseDirSandbox,
		sandboxFactory:        options.sandboxFactory,
		baseDirSandboxPath:    "",
		debounceTimer:         nil,
		shutdown:              make(chan struct{}),
		shutdownOnce:          sync.Once{},
		subscribers:           make(map[uint64]subscriber),
		rebuildSignal:         make(chan struct{}, 1),
		pendingBuilds:         make(map[string]*coordinator_dto.BuildRequest),
		pendingOrder:          nil,
		pendingPrepared:       make(map[*coordinator_dto.BuildRequest]*preparedSources),
		heldForRunning:        nil,
		status:                buildStatus{State: stateIdle, LastBuildTime: time.Time{}, LastBuildError: nil, Result: nil},
		results:               lastResults{current: nil, successful: nil},
		waiters:               sync.Map{},
		wg:                    sync.WaitGroup{},
		debounceDuration:      options.debounceDuration,
		maxBuildWaitDuration:  options.maxBuildWaitDuration,
		nextSubID:             0,
		mu:                    sync.RWMutex{},
		subMutex:              sync.RWMutex{},
		debounceMutex:         sync.Mutex{},
		pendingMu:             sync.Mutex{},
		styleDependencies:     newStyleDependencyIndex(),
		invalidationEpoch:     atomic.Uint64{},
		fastPathFallbacks:     atomic.Uint64{},
		generationSeq:         atomic.Uint64{},
		inFlight:              atomic.Pointer[inFlightBuild]{},
		buildMu:               sync.Mutex{},
	}
}
