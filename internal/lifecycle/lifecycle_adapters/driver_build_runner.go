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

package lifecycle_adapters

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"piko.sh/piko/internal/captcha/captcha_domain"
	"piko.sh/piko/internal/component/component_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/safedisk"
)

const (
	// fieldError is the logging field name for error messages.
	fieldError = "error"

	// pollInterval is the delay between checks when waiting for background tasks.
	pollInterval = 50 * time.Millisecond

	// defaultTimeout is the longest time to wait for the build's tasks to settle.
	defaultTimeout = 5 * time.Minute

	// maxReconcileRounds bounds how many times a build re-checks its artefacts for profiles
	// still to build once its tasks have settled.
	maxReconcileRounds = 2

	// buildSeedWorkers is how many files a build seeds at once.
	buildSeedWorkers = 2
)

var (
	// errBuildTimedOut reports a build whose tasks did not settle within defaultTimeout.
	errBuildTimedOut = fmt.Errorf("build tasks did not settle within %s", defaultTimeout)
)

// buildService implements lifecycle_domain.BuilderAdapter to manage the build process
// using configuration, registry, and orchestrator services.
type buildService struct {
	frameworkAssets *daemon_frontend.FrameworkAssets
	// registryService handles storing and fetching build artefacts.
	registryService registry_domain.RegistryService

	// orchestratorService provides access to the task dispatcher for coordination.
	orchestratorService orchestrator_domain.OrchestratorService

	// bridge provides artefact event processing through the lifecycle bridge.
	bridge lifecycle_domain.BridgeWithCounter

	// eventBus publishes build events for coordination.
	eventBus orchestrator_domain.EventBus

	// renderer builds CSS and other theme assets.
	renderer render_domain.RenderService

	// resolver provides module name lookup for building artefact IDs.
	resolver resolver_domain.ResolverPort

	// sandboxFactory creates sandboxes for filesystem access within the build service.
	sandboxFactory safedisk.Factory

	// websiteConfig provides theme/font/favicon metadata for theme building.
	websiteConfig *config.WebsiteConfig

	// seedBarrier closes when another producer finishes upserting the build's artefacts.
	seedBarrier <-chan struct{}

	// seeder supplies the build's system artefacts.
	seeder *lifecycle_domain.AssetSeeder

	// captchaService lists providers whose initialisation scripts are included in the build
	// when configured.
	captchaService captcha_domain.CaptchaServicePort

	// pathsConfig holds the resolved path settings for file system operations.
	pathsConfig lifecycle_domain.LifecyclePathsConfig

	// externalComponents holds component definitions needing module resolution.
	externalComponents []component_dto.ComponentDefinition

	// seedFailures collects the source files the build could not walk, read or upsert, which
	// buildResult reports so they fail the build.
	seedFailures seedFailureLog

	// upserted records the artefacts this build upserted, for reconciliation once its tasks
	// have settled.
	upserted upsertedArtefacts

	// adoptLeftovers makes the build wait for every unsettled foreground task in its store;
	// see WithLeftoverAdoption.
	adoptLeftovers bool
}

// upsertedArtefacts records the IDs of artefacts upserted during a build.
type upsertedArtefacts struct {
	// ids holds the recorded artefact IDs in upsert order; mu guards it.
	ids []string

	// mu guards ids.
	mu sync.Mutex
}

// record adds an upserted artefact ID.
//
// Takes artefactID (string) which identifies the artefact.
//
// Safe for concurrent use; guarded by mu.
func (u *upsertedArtefacts) record(artefactID string) {
	u.mu.Lock()
	u.ids = append(u.ids, artefactID)
	u.mu.Unlock()
}

// snapshot returns the recorded artefact IDs without duplicates.
//
// Returns []string which holds each recorded ID once.
//
// Safe for concurrent use; guarded by mu.
func (u *upsertedArtefacts) snapshot() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	seen := make(map[string]struct{}, len(u.ids))
	unique := make([]string, 0, len(u.ids))
	for _, id := range u.ids {
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			unique = append(unique, id)
		}
	}
	return unique
}

// RunBuild seeds source artefacts and waits for task completion, reporting failed tasks,
// unbuilt profiles, and timeouts.
//
// Returns *lifecycle_domain.BuildResult which holds task counts and failure details. This
// is nil when an infrastructure error prevents the build from completing.
// Returns error when an infrastructure failure prevents the build from completing
// (context cancelled, theme build failure).
func (bs *buildService) RunBuild(ctx context.Context) (*lifecycle_domain.BuildResult, error) {
	ctx, span, l := log.Span(ctx, "runBuild")
	defer span.End()

	startTime := time.Now()

	if locality, ok := bs.eventBus.(orchestrator_domain.NodeLocality); ok && !locality.NodeLocal() {
		return nil, lifecycle_domain.ErrDistributedEventBus
	}

	dispatcher := bs.orchestratorService.GetTaskDispatcher()
	buildTag := uuid.NewString()
	endBuild := dispatcher.BeginBuild(buildTag)
	defer endBuild()
	startStats := dispatcher.Stats()

	l.Internal(ctx, "Starting full build process...")

	sink := &buildSeedSink{bs: bs, external: atomic.Pointer[externalSandboxes]{}, files: atomic.Int64{}}
	if err := bs.assetSeeder().SeedForBuild(ctx, bs.seedPlan(ctx), sink); err != nil {
		return nil, fmt.Errorf("seeding build artefacts: %w", err)
	}

	l.Internal(ctx, "All assets have been seeded into the registry.",
		logger_domain.Int64("fileCount", sink.files.Load()))

	if err := bs.awaitSeedBarrier(ctx); err != nil {
		return nil, buildWaitError(ctx, err)
	}

	l.Internal(ctx, "Waiting for all asset processing tasks to complete...")
	timedOut, err := bs.waitForBuild(ctx, dispatcher, buildTag, startTime)
	if err == nil && !timedOut {
		timedOut, err = bs.reconcileArtefacts(ctx, dispatcher, buildTag, startTime)
	}
	if err != nil {
		return nil, buildWaitError(ctx, err)
	}

	if !timedOut {
		cleanup, cancel := context.WithDeadlineCause(ctx, startTime.Add(defaultTimeout), errBuildTimedOut)
		bs.drainGCHints(cleanup)
		cancel()
		if ctx.Err() != nil {
			return nil, buildWaitError(ctx, context.Cause(ctx))
		}
	}

	result := bs.buildResult(ctx, startTime, startStats)
	result.TimedOut = timedOut
	bs.reportUnbuiltProfiles(ctx, result)
	if result.HasFailures() {
		span.SetStatus(codes.Error, "Build completed with task failures")
	} else {
		span.SetStatus(codes.Ok, "Build completed successfully")
	}
	return result, nil
}

// waitForBuild waits until every task of the build has settled.
//
// The build is complete when the dispatcher's counters show nothing outstanding, the
// bridge has handled every artefact event the registry issued, and the task store has no
// unsettled task with the build tag. Artefact events whose publish failed are retried
// while waiting.
//
// Takes dispatcher (orchestrator_domain.TaskDispatcher) which runs the build's tasks.
// Takes buildTag (string) which identifies the build's tasks.
// Takes startTime (time.Time) which is when the build started, for the timeout.
//
// Returns bool which is true when the build ran out of time before its tasks settled.
// Returns error when the context is cancelled or the store cannot be read.
func (bs *buildService) waitForBuild(
	ctx context.Context,
	dispatcher orchestrator_domain.TaskDispatcher,
	buildTag string,
	startTime time.Time,
) (bool, error) {
	ctx, span, l := log.Span(ctx, "buildService.waitForBuild")
	defer span.End()

	check := orchestrator_domain.BuildCompletionCheck{
		Dispatcher:    dispatcher,
		Outstanding:   bs.outstandingArtefactEvents,
		BuildTag:      buildTag,
		AllForeground: bs.adoptLeftovers,
		Store:         nil,
	}
	settleSignal := settleSignalOf(dispatcher)
	lastLogTime := time.Now()

	for {
		if err := ctx.Err(); err != nil {
			return false, fmt.Errorf("waiting for build tasks: %w", err)
		}

		bs.registryService.FlushArtefactEvents(ctx)
		progress, complete, err := orchestrator_domain.CheckBuildComplete(ctx, check)
		if err != nil {
			return false, fmt.Errorf("checking build completion: %w", err)
		}
		if complete {
			l.Internal(ctx, "All build tasks have settled",
				logger_domain.Duration("waitDuration", time.Since(startTime)),
				logger_domain.Int64("tasksDispatched", progress.Dispatched),
				logger_domain.Int64("tasksCompleted", progress.Completed),
				logger_domain.Int64("tasksFailed", progress.Failed))
			span.SetStatus(codes.Ok, "Build tasks settled")
			return false, nil
		}

		if time.Since(startTime) > defaultTimeout {
			l.ReportError(ctx, span, errBuildTimedOut, "Build timed out with tasks outstanding",
				buildProgressAttrs(progress)...)
			return true, nil
		}

		if time.Since(lastLogTime) >= time.Second {
			l.Notice(ctx, "Waiting for build tasks to settle", buildProgressAttrs(progress)...)
			lastLogTime = time.Now()
		}
		waitForSettle(ctx, settleSignal)
	}
}

// settleSignaller is implemented by dispatchers that signal as their tasks settle.
type settleSignaller interface {
	// SettleSignal returns a channel that receives after tasks settle.
	//
	// Returns <-chan struct{} which receives task settlement notifications.
	SettleSignal() <-chan struct{}
}

// reconcileArtefacts dispatches any required artefact work missing from the build.
//
// Takes dispatcher (orchestrator_domain.TaskDispatcher) which runs the build's tasks.
// Takes buildTag (string) which identifies the build's tasks.
// Takes startTime (time.Time) which is when the build started, for the timeout.
//
// Returns bool which is true when the build ran out of time.
// Returns error when the context is cancelled or the store cannot be read.
func (bs *buildService) reconcileArtefacts(
	ctx context.Context,
	dispatcher orchestrator_domain.TaskDispatcher,
	buildTag string,
	startTime time.Time,
) (bool, error) {
	reconciler, ok := bs.bridge.(lifecycle_domain.ArtefactReconciler)
	if !ok {
		return false, nil
	}
	ctx, l := logger_domain.From(ctx, log)
	artefactIDs := bs.upserted.snapshot()

	for round := range maxReconcileRounds {
		dispatched, err := reconciler.ReconcileArtefacts(ctx, artefactIDs)
		if err != nil {
			l.Warn(ctx, "Some artefacts could not be re-checked after the build", logger_domain.Error(err))
		}
		if dispatched == 0 {
			return false, nil
		}
		l.Warn(ctx, "Dispatched profiles that were missing after the build's tasks settled",
			logger_domain.Int("tasks", dispatched),
			logger_domain.Int("round", round+1))
		timedOut, err := bs.waitForBuild(ctx, dispatcher, buildTag, startTime)
		if err != nil || timedOut {
			return timedOut, err
		}
	}
	return false, nil
}

// reportUnbuiltProfiles records failures for desired profiles that remain unbuilt despite
// having ready dependencies.
//
// Takes result (*lifecycle_domain.BuildResult) which receives the failures.
func (bs *buildService) reportUnbuiltProfiles(ctx context.Context, result *lifecycle_domain.BuildResult) {
	reconciler, ok := bs.bridge.(lifecycle_domain.ArtefactReconciler)
	if !ok || result.TimedOut {
		return
	}
	ctx, l := logger_domain.From(ctx, log)
	unbuilt, err := reconciler.UnbuiltProfiles(ctx, bs.upserted.snapshot())
	if err != nil {
		l.Warn(ctx, "Some artefacts could not be checked for unbuilt profiles", logger_domain.Error(err))
	}
	artefactIDs := slices.Sorted(maps.Keys(unbuilt))
	for _, artefactID := range artefactIDs {
		for _, profile := range unbuilt[artefactID] {
			result.Failures = append(result.Failures, lifecycle_domain.BuildFailure{
				ArtefactID: artefactID,
				Executor:   "",
				Profile:    profile,
				Error:      "profile was never built",
				Attempt:    0,
				IsFatal:    false,
			})
		}
	}
}

// outstandingArtefactEvents returns how many artefact events the registry has issued that
// the bridge has not handled yet.
//
// Returns int64 which is the number of events still to handle.
func (bs *buildService) outstandingArtefactEvents() int64 {
	return max(bs.registryService.ArtefactEventsIssued()-bs.bridge.ArtefactEventsProcessed(), 0)
}

// buildResult collects dispatcher statistics and any failure details into a BuildResult
// struct for the caller to inspect and format. It also takes the seed failures recorded
// during the walk, so they are reported once.
//
// Failures are read from the task store by build tag rather than inferred from the
// dispatcher's counters, so a task failed outside the counted paths still fails the
// build.
//
// Takes buildStartTime (time.Time) which marks when the build started.
// Takes startStats (orchestrator_domain.DispatcherStats) which holds the counter snapshot
// taken at the beginning of the build so that only the delta for this run is reported.
//
// Returns *lifecycle_domain.BuildResult which holds the build outcome.
func (bs *buildService) buildResult(
	ctx context.Context,
	buildStartTime time.Time,
	startStats orchestrator_domain.DispatcherStats,
) *lifecycle_domain.BuildResult {
	ctx, l := logger_domain.From(ctx, log)
	dispatcher := bs.orchestratorService.GetTaskDispatcher()
	endStats := dispatcher.Stats()

	result := &lifecycle_domain.BuildResult{
		TotalDispatched:  endStats.TasksDispatched - startStats.TasksDispatched,
		TotalCompleted:   endStats.TasksCompleted - startStats.TasksCompleted,
		TotalFailed:      endStats.TasksFailed - startStats.TasksFailed,
		TotalFatalFailed: endStats.TasksFatalFailed - startStats.TasksFatalFailed,
		TotalRetried:     endStats.TasksRetried - startStats.TasksRetried,
		Duration:         time.Since(buildStartTime),
		Failures:         nil,
		SeedFailures:     bs.seedFailures.take(),
		TimedOut:         false,
	}

	failures, err := dispatcher.FailedTasks(ctx)
	if err != nil {
		l.Warn(ctx, "Failed to retrieve task failure details", logger_domain.Error(err))
	} else {
		result.TotalFailed = max(result.TotalFailed, int64(len(failures)))
		result.Failures = make([]lifecycle_domain.BuildFailure, len(failures))
		for i, f := range failures {
			result.Failures[i] = lifecycle_domain.BuildFailure{
				ArtefactID: f.WorkflowID,
				Executor:   f.Executor,
				Error:      f.LastError,
				Attempt:    f.Attempt,
				IsFatal:    f.IsFatal,
				Profile:    "",
			}
		}
	}

	return result
}

// sandboxedFile wraps a file handle and its sandbox, ensuring both are closed when the
// file is closed.
type sandboxedFile struct {
	// file is the underlying file handle for read operations.
	file io.ReadCloser

	// sandbox provides safe file system operations for the sandboxed file.
	sandbox safedisk.Sandbox
}

// Read reads from the underlying file.
//
// Takes p ([]byte) which is the buffer to read into.
//
// Returns n (int) which is the number of bytes read.
// Returns err (error) when the read fails.
func (sf *sandboxedFile) Read(p []byte) (n int, err error) {
	return sf.file.Read(p)
}

// Close closes both the file and the sandbox.
//
// Returns error when closing the file or sandbox fails.
func (sf *sandboxedFile) Close() error {
	fileErr := sf.file.Close()
	sandboxErr := sf.sandbox.Close()
	if fileErr != nil {
		return fmt.Errorf("closing sandboxed file: %w", fileErr)
	}
	if sandboxErr != nil {
		return fmt.Errorf("closing sandbox: %w", sandboxErr)
	}
	return nil
}

// seekableSandboxedFile is a sandboxedFile over a file that can seek. Exposing Seek lets
// the registry hash the file first and skip storing content it already holds, which is
// most of every warm build.
type seekableSandboxedFile struct {
	sandboxedFile

	// seeker is the underlying file's seek method.
	seeker io.Seeker
}

// Seek sets the offset of the next read on the underlying file.
//
// Takes offset (int64) which is the new offset, relative to whence.
// Takes whence (int) which is io.SeekStart, io.SeekCurrent or io.SeekEnd.
//
// Returns int64 which is the new offset from the start of the file.
// Returns error when the seek fails.
func (sf *seekableSandboxedFile) Seek(offset int64, whence int) (int64, error) {
	return sf.seeker.Seek(offset, whence)
}

// openFileForProcessing opens a file and returns the file handle.
//
// Takes filePath (string) which specifies the path to the file to open.
// Takes parentSpan (trace.Span) which receives error status on failure.
//
// Returns io.ReadCloser which provides access to the file contents, and also implements
// io.Seeker when the file can seek.
// Returns error when the sandbox cannot be created or the file cannot be opened.
func (bs *buildService) openFileForProcessing(
	ctx context.Context,
	filePath string,
	parentSpan trace.Span,
) (io.ReadCloser, error) {
	spanCtx, readSpan, readLog := log.Span(ctx, "readFile",
		logger_domain.String("path", filePath),
	)
	defer readSpan.End()

	parentDir := filepath.Dir(filePath)
	fileName := filepath.Base(filePath)
	var sandbox safedisk.Sandbox
	var err error
	if bs.sandboxFactory != nil {
		sandbox, err = bs.sandboxFactory.Create("build-read-file", parentDir, safedisk.ModeReadOnly)
	} else {
		sandbox, err = safedisk.NewNoOpSandbox(parentDir, safedisk.ModeReadOnly)
	}
	if err != nil {
		readLog.Error(spanCtx, "Failed to create sandbox for file", logger_domain.String(fieldError, err.Error()))
		readSpan.RecordError(err)
		readSpan.SetStatus(codes.Error, "Failed to create sandbox")
		parentSpan.RecordError(err)
		parentSpan.SetStatus(codes.Error, "File event processing failed")
		return nil, fmt.Errorf("creating sandbox for %q: %w", filePath, err)
	}

	fileData, err := sandbox.Open(fileName)
	if err != nil {
		_ = sandbox.Close()
		readLog.Error(spanCtx, "Failed to read updated file", logger_domain.String(fieldError, err.Error()))
		readSpan.RecordError(err)
		readSpan.SetStatus(codes.Error, "Failed to read file")
		parentSpan.RecordError(err)
		parentSpan.SetStatus(codes.Error, "File event processing failed")
		return nil, fmt.Errorf("opening file %q: %w", filePath, err)
	}

	readSpan.SetStatus(codes.Ok, "File read successfully")
	opened := sandboxedFile{file: fileData, sandbox: sandbox}
	if seeker, ok := fileData.(io.Seeker); ok {
		return &seekableSandboxedFile{sandboxedFile: opened, seeker: seeker}, nil
	}
	return &opened, nil
}

// getDirectories returns the list of source directories to watch for changes.
//
// Returns []string which contains the full paths for assets and components directories
// based on the current settings.
func (bs *buildService) getDirectories(ctx context.Context) []string {
	ctx, l := logger_domain.From(ctx, log)
	spanCtx, span, l := l.Span(ctx, "getDirectories")
	defer span.End()

	var dirs []string

	l.Internal(spanCtx, "Determining directories from configuration")

	if bs.pathsConfig.AssetsSourceDir != "" {
		path := filepath.Join(bs.pathsConfig.BaseDir, bs.pathsConfig.AssetsSourceDir)
		dirs = append(dirs, path)
		l.Trace(spanCtx, "Added assets directory to list", logger_domain.String(fieldDir, path))
		span.SetAttributes(attribute.String("assetsDir", path))
	}

	if bs.pathsConfig.ComponentsSourceDir != "" {
		path := filepath.Join(bs.pathsConfig.BaseDir, bs.pathsConfig.ComponentsSourceDir)
		dirs = append(dirs, path)
		l.Trace(spanCtx, "Added components directory to list", logger_domain.String(fieldDir, path))
		span.SetAttributes(attribute.String("componentsDir", path))
	}

	l.Internal(spanCtx, "Directories determined", logger_domain.Int("dirCount", len(dirs)))
	span.SetAttributes(attribute.Int("dirCount", len(dirs)))
	return dirs
}

// BuildServiceOption configures a build service.
type BuildServiceOption func(*buildService)

// assetSeeder returns the configured build seeder or creates one for this call.
//
// Returns *lifecycle_domain.AssetSeeder which seeds the build.
func (bs *buildService) assetSeeder() *lifecycle_domain.AssetSeeder {
	if bs.seeder != nil {
		return bs.seeder
	}
	return bs.newAssetSeeder()
}

// newAssetSeeder builds a seeder from the build's own collaborators.
//
// Returns *lifecycle_domain.AssetSeeder which seeds the build.
func (bs *buildService) newAssetSeeder() *lifecycle_domain.AssetSeeder {
	return lifecycle_domain.NewAssetSeeder(lifecycle_domain.AssetSeederDependencies{
		Renderer:           bs.renderer,
		Resolver:           bs.resolver,
		CaptchaService:     bs.captchaService,
		FileSystem:         nil,
		WebsiteConfig:      bs.websiteConfig,
		ExternalComponents: bs.externalComponents,
	})
}

// seedPlan selects theme, source and external artefacts for the build, plus captcha
// scripts when configured.
//
// Returns lifecycle_domain.SeedPlan which is the build's plan.
func (bs *buildService) seedPlan(ctx context.Context) lifecycle_domain.SeedPlan {
	return lifecycle_domain.SeedPlan{
		SourceFilter:    nil,
		BaseDir:         bs.pathsConfig.BaseDir,
		SourceRoots:     bs.getDirectories(ctx),
		Workers:         buildSeedWorkers,
		Theme:           true,
		Captcha:         bs.captchaService != nil,
		ExternalSources: true,
	}
}

// awaitSeedBarrier blocks until the seed barrier closes, when one is set.
//
// Returns error when the context ends first.
func (bs *buildService) awaitSeedBarrier(ctx context.Context) error {
	if bs.seedBarrier == nil {
		return nil
	}
	select {
	case <-bs.seedBarrier:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting for other artefact producers: %w", ctx.Err())
	}
}

// drainGCHints reclaims unreferenced blobs after the dispatcher becomes idle.
func (bs *buildService) drainGCHints(ctx context.Context) {
	ctx, l := logger_domain.From(ctx, log)
	totalDeleted := 0
	remaining := registry_dto.MaxGCItems
	for remaining > 0 {
		limit := min(remaining, registry_dto.DefaultGCBatchSize)
		popped, deleted, err := registry_domain.CollectBlobHints(ctx, bs.registryService, limit)
		totalDeleted += deleted
		if err != nil {
			if ctx.Err() == nil {
				l.Warn(ctx, "Could not finish build cleanup", logger_domain.Error(err))
			}
			break
		}
		if popped < limit {
			break
		}
		remaining -= popped
	}

	if remaining == 0 {
		l.Internal(ctx, "Reached the build cleanup limit, leaving later hints queued",
			logger_domain.Int("limit", registry_dto.MaxGCItems))
	}

	if totalDeleted > 0 {
		l.Internal(ctx, "Cleaned up obsolete blobs after build",
			logger_domain.Int("deleted_count", totalDeleted))
	}
}

// buildWaitError wraps a failure from waiting for, or reconciling, a build's tasks. A
// cancelled or timed-out build context is logged with its cause.
//
// Takes err (error) which is the failure returned while waiting.
//
// Returns error which wraps err with the stage that failed.
func buildWaitError(ctx context.Context, err error) error {
	ctx, l := logger_domain.From(ctx, log)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		cause := context.Cause(ctx)
		if cause == nil {
			cause = err
		}
		l.Warn(ctx, "Build context cancelled while waiting for tasks to complete.",
			logger_domain.Error(err),
			logger_domain.String("cause", cause.Error()))
		return fmt.Errorf("waiting for build tasks to complete: %w", err)
	}
	return fmt.Errorf("asset processing failed while waiting for completion: %w", err)
}

// settleSignalOf returns the dispatcher's settle signal, or nil when it has none.
//
// Takes dispatcher (orchestrator_domain.TaskDispatcher) which runs the build's tasks.
//
// Returns <-chan struct{} which receives after tasks settle, or nil.
func settleSignalOf(dispatcher orchestrator_domain.TaskDispatcher) <-chan struct{} {
	if signaller, ok := dispatcher.(settleSignaller); ok {
		return signaller.SettleSignal()
	}
	return nil
}

// waitForSettle waits until a task settles or pollInterval passes, whichever is first.
// The interval bounds the wait for changes that do not signal, such as artefact events.
//
// Takes signal (<-chan struct{}) which receives after tasks settle; nil waits the
// interval.
func waitForSettle(ctx context.Context, signal <-chan struct{}) {
	timer := time.NewTimer(pollInterval)
	defer timer.Stop()
	select {
	case <-signal:
	case <-timer.C:
	case <-ctx.Done():
	}
}

// buildProgressAttrs converts build progress into log attributes.
//
// Takes progress (orchestrator_domain.BuildProgress) which is the snapshot to describe.
//
// Returns []logger_domain.Attr which holds one attribute per counter.
func buildProgressAttrs(progress orchestrator_domain.BuildProgress) []logger_domain.Attr {
	return []logger_domain.Attr{
		logger_domain.Int64("tasksDispatched", progress.Dispatched),
		logger_domain.Int64("tasksCompleted", progress.Completed),
		logger_domain.Int64("tasksFailed", progress.Failed),
		logger_domain.Int64("tasksRetried", progress.Retried),
		logger_domain.Int("tasksHeld", progress.Held),
		logger_domain.Int("tasksInFlight", progress.InFlight),
		logger_domain.Int("tasksDelayed", progress.Delayed),
		logger_domain.Int("pendingReruns", progress.PendingReruns),
		logger_domain.Int64("artefactEventsOutstanding", progress.Outstanding),
		logger_domain.Int64("tasksUnsettled", progress.Unsettled),
	}
}

// NewBuildService creates a new build service for running full builds.
//
// Takes websiteConfig (*config.WebsiteConfig) which provides theme/font/ favicon metadata
// for theme building.
// Takes pathsConfig (lifecycle_domain.LifecyclePathsConfig) which holds the resolved path
// settings for filesystem operations.
// Takes registry (registry_domain.RegistryService) which manages component registration.
// Takes orchestratorService (orchestrator_domain.OrchestratorService) which coordinates
// build operations.
// Takes bridge (lifecycle_domain.BridgeWithCounter) which handles lifecycle transitions.
// Takes eventBus (orchestrator_domain.EventBus) which dispatches build events.
// Takes renderer (render_domain.RenderService) which handles output rendering.
// Takes resolver (resolver_domain.ResolverPort) which resolves dependencies.
// Takes externalComponents ([]component_dto.ComponentDefinition) which holds component
// definitions needing module resolution.
// Takes sandboxFactory (safedisk.Factory) which creates sandboxes for filesystem access.
// Takes opts (...BuildServiceOption) which adjust the build.
//
// Returns lifecycle_domain.BuilderAdapter which is the configured build service ready for
// use.
//
//nolint:revive // DI constructor
func NewBuildService(
	websiteConfig *config.WebsiteConfig,
	pathsConfig lifecycle_domain.LifecyclePathsConfig,
	registry registry_domain.RegistryService,
	orchestratorService orchestrator_domain.OrchestratorService,
	bridge lifecycle_domain.BridgeWithCounter,
	eventBus orchestrator_domain.EventBus,
	renderer render_domain.RenderService,
	resolver resolver_domain.ResolverPort,
	externalComponents []component_dto.ComponentDefinition,
	sandboxFactory safedisk.Factory,
	opts ...BuildServiceOption,
) lifecycle_domain.BuilderAdapter {
	bs := &buildService{
		websiteConfig:       websiteConfig,
		pathsConfig:         pathsConfig,
		registryService:     registry,
		orchestratorService: orchestratorService,
		bridge:              bridge,
		eventBus:            eventBus,
		renderer:            renderer,
		resolver:            resolver,
		externalComponents:  externalComponents,
		sandboxFactory:      sandboxFactory,
		seedFailures:        seedFailureLog{},
		upserted:            upsertedArtefacts{},
		adoptLeftovers:      false,
		seedBarrier:         nil,
		seeder:              nil,
		captchaService:      nil,
	}
	for _, opt := range opts {
		opt(bs)
	}
	bs.seeder = bs.newAssetSeeder()
	return bs
}

// WithFrameworkAssets registers generated asset integrity in the serving container.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which receives the SRI hashes of
// the artefacts the build seeds.
//
// Returns BuildServiceOption which applies the setting.
func WithFrameworkAssets(assets *daemon_frontend.FrameworkAssets) BuildServiceOption {
	return func(bs *buildService) { bs.frameworkAssets = assets }
}

// WithLeftoverAdoption makes a build wait for all unsettled foreground tasks in its
// store, including work from earlier builds.
//
// Returns BuildServiceOption which applies the setting.
func WithLeftoverAdoption() BuildServiceOption {
	return func(bs *buildService) {
		bs.adoptLeftovers = true
	}
}

// WithSeedBarrier makes a build wait for done to close before it checks for completion.
//
// Takes done (<-chan struct{}) which is closed once the other producer has finished
// upserting.
//
// Returns BuildServiceOption which applies the setting.
func WithSeedBarrier(done <-chan struct{}) BuildServiceOption {
	return func(bs *buildService) {
		bs.seedBarrier = done
	}
}

// WithCaptchaSeeding enables build-time seeding of client-side captcha initialisation
// scripts.
//
// Takes service (captcha_domain.CaptchaServicePort) which lists the providers.
//
// Returns BuildServiceOption which applies the setting.
func WithCaptchaSeeding(service captcha_domain.CaptchaServicePort) BuildServiceOption {
	return func(bs *buildService) {
		bs.captchaService = service
	}
}
