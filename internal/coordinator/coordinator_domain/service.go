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
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

// coordinatorOptions holds configuration for the coordinator service. Fields are ordered
// for optimal memory alignment.
type coordinatorOptions struct {
	// annotationPersistence persists per-entry annotation results across processes, or nil
	// to select NoPersistedAnnotations.
	annotationPersistence *AnnotationPersistence

	// fileHashCache stores file hashes to avoid reading files that have not changed.
	fileHashCache FileHashCachePort

	// sourceIndex replaces per-build walks and stats when the process maintains one.
	sourceIndex SourceIndexPort

	// contentVersion digests collection content into both cache keys when configured.
	contentVersion ContentVersionPort

	// typeUniverse adds external type-resolution inputs to the introspection key when
	// configured.
	typeUniverse TypeUniverseFingerprintPort

	// componentFacts serves component facts, or nil to select the annotator when it serves
	// them, else a facts source of the coordinator's own.
	componentFacts ComponentFactsPort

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

	// editorDebounceDuration delays an editor analysis, with zero starting it immediately.
	editorDebounceDuration time.Duration

	// maxBuildWaitDuration limits how long a caller waits for a build result and defaults to
	// defaultMaxBuildWaitDuration.
	maxBuildWaitDuration time.Duration

	// shutdownTimeout bounds Shutdown's waits for the build lanes and the persist writer
	// together, and defaults to DefaultShutdownTimeout.
	shutdownTimeout time.Duration

	// recentContentsBytes bounds the source bytes remembered between builds.
	recentContentsBytes int64

	// entryResultCacheBytes bounds the estimated memory of the per-entry annotation results
	// kept for reuse.
	entryResultCacheBytes int64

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
	// entryResults keeps per-entry annotation results for reuse by later full builds.
	entryResults *entryResultCache

	// annotationPersistence persists per-entry annotation results across processes.
	annotationPersistence *AnnotationPersistence

	// persistWriter writes persisted annotation entries off the build's critical path.
	persistWriter *annotationPersistWriter

	// diagnosticOutput sends diagnostics to the user; nil in LSP mode.
	diagnosticOutput DiagnosticOutputPort

	// introspectionCache stores tier 1 type introspection results.
	introspectionCache IntrospectionCachePort

	// resolver provides path resolution and base directory access.
	resolver resolver_domain.ResolverPort

	// fsReader reads source files from the file system.
	fsReader annotator_domain.FSReaderPort

	// indexedHashes holds content hashes keyed by source index stamps.
	indexedHashes stampedHashes

	// recentContents remembers the bytes earlier builds read.
	recentContents recentContents

	// annotator handles code annotation and runs introspection phases.
	annotator annotator_domain.AnnotatorPort

	// cache stores complete annotation results for Tier 2 caching.
	cache BuildResultCachePort

	// clock provides time functions for debounce timing.
	clock clock.Clock

	// fileHashCache stores file hashes to avoid reading unchanged files; nil disables
	// caching.
	fileHashCache FileHashCachePort

	// sourceIndex supplies source sets and change stamps, or nil to walk and stat files per
	// build.
	sourceIndex SourceIndexPort

	// contentVersion digests collection content into both cache keys, or nil to leave it
	// out.
	contentVersion ContentVersionPort

	// typeUniverse adds external type-resolution inputs to the introspection key when
	// configured.
	typeUniverse TypeUniverseFingerprintPort

	// componentFacts serves the facts of .pk contents for both keys and discovery.
	componentFacts ComponentFactsPort

	// results holds the last full-build result and the last successful one under mu.
	results lastResults

	// baseDirSandbox provides file access within the project base directory.
	baseDirSandbox safedisk.Sandbox

	// sandboxFactory creates sandboxes with validated paths. When set, the factory is
	// preferred over NewNoOpSandbox for fallback sandbox creation.
	sandboxFactory safedisk.Factory

	// shutdown signals the coordinator to stop processing.
	shutdown chan struct{}

	// subscribers maps unique IDs to active subscribers.
	subscribers map[uint64]subscriber

	// lanes routes builds to one FIFO lane per module root.
	lanes *buildLaneRouter

	// styleDependencies records which stylesheets each module's components import.
	styleDependencies *styleDependencyIndex

	// status holds the current build state and most recent result.
	status buildStatus

	// waiters registers pending build requests by input hash, under waitersMu.
	waiters buildWaiters

	// scriptFacts caches script hashes, imports and template inputs to introspection.
	scriptFacts *boundedmemo.Memo[scriptFactsKey, scriptFacts]

	// baseDirSandboxPath is the path for which the cached sandbox was created.
	baseDirSandboxPath string

	// wg tracks the build lane goroutines for graceful shutdown.
	wg sync.WaitGroup

	// maxBuildWaitDuration is the longest time a caller waits for a build result.
	maxBuildWaitDuration time.Duration

	// shutdownTimeout bounds Shutdown's waits for the build lanes and the persist writer,
	// together.
	shutdownTimeout time.Duration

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

	// editorDebounceDuration is the shortest time allowed between editor analysis triggers.
	editorDebounceDuration time.Duration

	// mu guards access to coordinator state fields.
	mu sync.RWMutex

	// subMutex guards access to the subscribers map.
	subMutex sync.RWMutex

	// waitersMu guards waiter registration and removal when the last caller leaves.
	waitersMu sync.Mutex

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
		l.Trace(ctx, "LastResultOrBuild: returning the last successful build.")
		span.SetAttributes(attribute.String("result.source", "memory"))
		return result, nil
	}

	l.Trace(ctx, "LastResultOrBuild: no successful build yet, building.")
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
	l.Trace(ctx, "Rebuild requested.")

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

// Invalidate discards queued builds and clears cached annotation state after every lane's
// running build finishes.
//
// The invalidation epoch prevents the running build from publishing stale results.
// Discarded requests receive ErrBuildInvalidated.
//
// Returns error when the annotation cache cannot be cleared.
//
// Concurrency: Concurrent callers can invalidate the cache. Calling Invalidate from a
// running build or one of its synchronous notification handlers deadlocks because
// Invalidate waits for the build.
func (s *coordinatorService) Invalidate(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "CoordinatorService.Invalidate")
	defer span.End()

	l.Internal(ctx, "Invalidating Tier 2 (annotation cache) only. Tier 1 (introspection) preserved for fast-path rebuilds.")

	s.invalidationEpoch.Add(1)

	lanes := s.lanes.all()
	for _, lane := range lanes {
		lane.stopDebounce()
	}

	s.drainRebuildTrigger(ctx)

	unlock := lockLaneBuilds(lanes)
	defer unlock()

	if err := s.cache.Clear(ctx); err != nil {
		l.ReportError(ctx, span, err, "Failed to clear annotation cache")
		cacheErrorCount.Add(ctx, 1)
		return fmt.Errorf("clearing annotation cache: %w", err)
	}
	s.entryResults.clear()
	l.Internal(ctx, "Annotation cache (Tier 2) and per-entry results cleared.")

	s.mu.Lock()
	s.results.forget()
	s.status.Result = nil
	s.mu.Unlock()

	l.Internal(ctx, "In-memory status result cleared. Full invalidation complete.")
	return nil
}

// shutdownNow stops the build lanes and releases waiters and subscribers. Shutdown calls
// it once and limits how long it waits for the lanes and pending writes.
func (s *coordinatorService) shutdownNow(ctx context.Context) {
	shutdownCtx := context.WithoutCancel(ctx)
	shutdownCtx, sl := logger_domain.From(shutdownCtx, log)
	sl.Internal(shutdownCtx, "Shutting down coordinator service...")
	deadline := s.clock.NewTimer(s.shutdownTimeout)
	defer deadline.Stop()
	s.lanes.close()
	close(s.shutdown)

	for _, lane := range s.lanes.all() {
		lane.stopDebounce()
		lane.abandonForShutdown()
	}

	remaining := s.awaitBuildLanes(shutdownCtx, deadline.C())
	s.drainRebuildTrigger(shutdownCtx)
	s.notifyAllWaiters(shutdownCtx, ErrBuildInvalidated)
	s.stopNotificationPumps()
	if !s.persistWriter.close(remaining) {
		sl.Warn(shutdownCtx, "Persisted annotation entries were not all written within the deadline; cancelling the writes",
			logger_domain.String("timeout", s.shutdownTimeout.String()))
	}

	if s.fileHashCache != nil {
		if err := s.fileHashCache.Persist(shutdownCtx); err != nil {
			sl.Error(shutdownCtx, "Failed to persist file hash cache during shutdown.", logger_domain.Error(err))
		}
	}

	sl.Internal(shutdownCtx, "Coordinator service shut down gracefully.")
}

// awaitBuildLanes waits for every build lane to stop, until the shutdown deadline.
//
// Takes deadline (<-chan time.Time) which fires at the shutdown deadline.
//
// Returns <-chan time.Time which is the deadline channel, or a closed channel if the
// deadline has passed.
//
// Concurrency: Spawns one goroutine that waits for the lanes' wait group. It exits once
// the lanes stop, which shutdown has asked them to.
func (s *coordinatorService) awaitBuildLanes(ctx context.Context, deadline <-chan time.Time) <-chan time.Time {
	loopStopped := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(loopStopped)
	}()
	select {
	case <-loopStopped:
		return deadline
	case <-deadline:
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Coordinator build lanes did not stop within the deadline; abandoning the wait",
			logger_domain.String("timeout", s.shutdownTimeout.String()))
		passed := make(chan time.Time)
		close(passed)
		return passed
	}
}

// drainRebuildTrigger discards every lane's queued build requests and pending wake
// signal, failing their waiters with ErrBuildInvalidated.
func (s *coordinatorService) drainRebuildTrigger(ctx context.Context) {
	for _, lane := range s.lanes.all() {
		lane.drainQueue(ctx)
	}
}

// lockLaneBuilds holds every given lane's build lock, in the order given, so no lane
// starts or finishes a build until the returned function releases them.
//
// Takes lanes ([]*buildLane) which are locked, in the router's fixed order.
//
// Returns func() which releases the locks.
//
// Concurrency: Callers must use the same lane order and release the locks after use.
func lockLaneBuilds(lanes []*buildLane) func() {
	for _, lane := range lanes {
		lane.buildMu.Lock()
	}
	return func() {
		for _, lane := range slices.Backward(lanes) {
			lane.buildMu.Unlock()
		}
	}
}

// initialisePostCreation handles post-creation initialisation: loading the file hash
// cache and creating the sandbox.
func (s *coordinatorService) initialisePostCreation(ctx context.Context) {
	ctx, il := logger_domain.From(ctx, log)
	if s.fileHashCache != nil {
		if err := s.fileHashCache.Load(ctx); err != nil {
			il.Warn(ctx, "Failed to load file hash cache, performance may be degraded.", logger_domain.Error(err))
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
				il.Warn(ctx, "Failed to create base directory sandbox, file operations may use direct OS calls.",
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

// requestRebuild queues a request on its module's lane, with the sources already prepared
// for it when the caller has them, and wakes that lane subject to debouncing.
//
// Takes requestToBuild (*coordinator_dto.BuildRequest) which is the request to queue.
// Takes prepared (*preparedSources) which supplies a reusable snapshot, or is nil to
// prepare one on the build loop.
func (s *coordinatorService) requestRebuild(ctx context.Context, requestToBuild *coordinator_dto.BuildRequest, prepared *preparedSources) {
	for {
		lane := s.lanes.laneFor(requestToBuild)
		s.markBuilding(lane)
		if lane.enqueuePreparedBuild(ctx, requestToBuild, prepared) {
			lane.wakeBuildLoop(ctx, s.debounceFor(requestToBuild))
			return
		}
	}
}

// requestRebuildForWaiter queues the waiter's request on its module's lane unless that
// lane's running build covers the same inputs.
//
// Takes requestToBuild (*coordinator_dto.BuildRequest) which is the waiter's request.
// Takes prepared (*preparedSources) which carries its snapshot and input hash.
func (s *coordinatorService) requestRebuildForWaiter(ctx context.Context, requestToBuild *coordinator_dto.BuildRequest, prepared *preparedSources) {
	for {
		lane := s.lanes.laneFor(requestToBuild)
		s.markBuilding(lane)
		switch lane.enqueueUnlessInFlight(ctx, requestToBuild, prepared) {
		case admissionQueued:
			lane.wakeBuildLoop(ctx, s.debounceFor(requestToBuild))
			return
		case admissionCovered:
			return
		case admissionRetired:
		}
	}
}

// markBuilding records that a build has been requested on the primary lane. The other
// lanes serve other modules and leave the coordinator's status alone.
//
// Takes lane (*buildLane) which will run the build.
//
// Concurrency: The status lock protects the update.
func (s *coordinatorService) markBuilding(lane *buildLane) {
	if lane != s.lanes.primary {
		return
	}
	s.mu.Lock()
	s.status.State = stateBuilding
	s.mu.Unlock()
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

// WithEditorDebounceDuration sets the debounce duration for editor analyses, which the
// language server requests on every keystroke.
//
// Takes d (time.Duration) which sets how long an editor analysis requested within the
// window of the previous trigger waits. Zero starts it at once and negative values are
// ignored.
//
// Returns CoordinatorOption which configures the coordinator's editor debounce.
func WithEditorDebounceDuration(d time.Duration) CoordinatorOption {
	return func(o *coordinatorOptions) {
		if d >= 0 {
			o.editorDebounceDuration = d
		}
	}
}

// debounceFor selects the editor delay for an editor analysis or the build delay for
// other requests.
//
// Takes request (*coordinator_dto.BuildRequest) which is the request being woken for.
//
// Returns time.Duration which is the debounce window.
func (s *coordinatorService) debounceFor(request *coordinator_dto.BuildRequest) time.Duration {
	if request != nil && request.RequestKind().IsEditor() {
		return s.editorDebounceDuration
	}
	return s.debounceDuration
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

// WithShutdownTimeout bounds how long Shutdown waits for the running builds, which it
// cancels, and for the annotation entries still being written, which it cancels at the
// deadline.
//
// Takes d (time.Duration) which is the bound shared by both waits. A non-positive value
// keeps the default.
//
// Returns CoordinatorOption which sets the bound.
func WithShutdownTimeout(d time.Duration) CoordinatorOption {
	return func(o *coordinatorOptions) {
		if d > 0 {
			o.shutdownTimeout = d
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

// WithSourceIndex makes builds read source sets and change stamps from a maintained index
// instead of walking the project and stating its files.
//
// Takes index (SourceIndexPort) which is the process's source index.
//
// Returns CoordinatorOption which configures the coordinator with the index.
func WithSourceIndex(index SourceIndexPort) CoordinatorOption {
	return func(o *coordinatorOptions) {
		o.sourceIndex = index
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

// NewService creates a coordinator and starts its primary build lane.
//
// The persistence worker starts when a store is configured. Other module lanes start on
// demand and live until Shutdown.
//
// Takes annotator (annotator_domain.AnnotatorPort) which provides code annotation
// capabilities.
// Takes cache (BuildResultCachePort) which stores build results.
// Takes introspectionCache (IntrospectionCachePort) which caches introspection data.
// Takes fsReader (annotator_domain.FSReaderPort) which reads from the file system.
// Takes resolver (resolver_domain.ResolverPort) which resolves package dependencies.
// Takes opts (...CoordinatorOption) which configures optional behaviour.
//
// Returns CoordinatorService which is ready for use.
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
	service.persistWriter.start(ctx)
	service.startBuildLoop(ctx)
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
	options.editorDebounceDuration = defaultEditorDebounceDuration
	options.maxBuildWaitDuration = defaultMaxBuildWaitDuration
	options.shutdownTimeout = DefaultShutdownTimeout
	options.recentContentsBytes = DefaultRecentContentsBytes
	options.entryResultCacheBytes = DefaultEntryResultCacheBytes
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
	service := &coordinatorService{
		clock:                  options.clock,
		resolver:               resolver,
		fsReader:               fsReader,
		annotator:              annotator,
		diagnosticOutput:       options.diagnosticOutput,
		cache:                  cache,
		introspectionCache:     introspectionCache,
		fileHashCache:          options.fileHashCache,
		sourceIndex:            options.sourceIndex,
		contentVersion:         options.contentVersion,
		indexedHashes:          stampedHashes{entries: nil, mu: sync.Mutex{}},
		recentContents:         newRecentContents(options.recentContentsBytes),
		typeUniverse:           options.typeUniverse,
		componentFacts:         componentFactsFor(options.componentFacts, annotator),
		scriptFacts:            newScriptFactsMemo(options.scriptFactsMemoLimit),
		verifyFileHashesOnHit:  options.verifyFileHashesOnHit,
		baseDirSandbox:         options.baseDirSandbox,
		sandboxFactory:         options.sandboxFactory,
		baseDirSandboxPath:     "",
		shutdown:               make(chan struct{}),
		shutdownOnce:           sync.Once{},
		subscribers:            make(map[uint64]subscriber),
		status:                 buildStatus{State: stateIdle, LastBuildTime: time.Time{}, LastBuildError: nil, Result: nil},
		results:                lastResults{current: nil, successful: nil},
		waiters:                buildWaiters{byInputHash: nil, signatures: nil},
		waitersMu:              sync.Mutex{},
		wg:                     sync.WaitGroup{},
		debounceDuration:       options.debounceDuration,
		editorDebounceDuration: options.editorDebounceDuration,
		maxBuildWaitDuration:   options.maxBuildWaitDuration,
		shutdownTimeout:        options.shutdownTimeout,
		nextSubID:              0,
		mu:                     sync.RWMutex{},
		subMutex:               sync.RWMutex{},
		styleDependencies:      newStyleDependencyIndex(),
		entryResults:           newEntryResultCache(defaultEntryResultCacheLimit, options.entryResultCacheBytes),
		annotationPersistence:  annotationPersistenceOrNone(options.annotationPersistence),
		persistWriter:          nil,
		invalidationEpoch:      atomic.Uint64{},
		fastPathFallbacks:      atomic.Uint64{},
		generationSeq:          atomic.Uint64{},
		lanes:                  nil,
	}
	service.lanes = newBuildLaneRouter(service, primaryModuleRoot(resolver))
	service.persistWriter = newAnnotationPersistWriter(service.annotationPersistence)
	return service
}

// primaryModuleRoot returns the coordinator's own module root, which its primary build
// lane serves.
//
// Takes resolver (resolver_domain.ResolverPort) which is the coordinator's resolver, or
// nil.
//
// Returns string which is empty without a resolver.
func primaryModuleRoot(resolver resolver_domain.ResolverPort) string {
	if resolver == nil {
		return ""
	}
	return resolver.GetBaseDir()
}

// annotationPersistenceOrNone returns the configured persistence, or
// NoPersistedAnnotations when none was configured.
//
// Takes persistence (*AnnotationPersistence) which may be nil.
//
// Returns *AnnotationPersistence which is never nil.
func annotationPersistenceOrNone(persistence *AnnotationPersistence) *AnnotationPersistence {
	if persistence == nil {
		return NoPersistedAnnotations()
	}
	return persistence
}
