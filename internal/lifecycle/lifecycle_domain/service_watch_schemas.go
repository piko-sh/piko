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
	"slices"
	"sync"
	"time"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/limitutil"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// defaultSchemaRegenerationTimeout limits regeneration time after a save.
	defaultSchemaRegenerationTimeout = 2 * time.Minute

	// defaultGeneratedEchoWindow sets how long the watcher ignores changes to generated
	// files after regeneration.
	defaultGeneratedEchoWindow = 3 * time.Second

	// defaultMaxGeneratedEchoes caps how many generated files are remembered at once.
	defaultMaxGeneratedEchoes = 4096

	// defaultMaxPendingSchemaChanges caps queued schema changes waiting behind an active
	// regeneration.
	defaultMaxPendingSchemaChanges = 256
)

var (
	// errSchemaRegenerationTimeout reports regeneration that exceeded the time limit.
	errSchemaRegenerationTimeout = errors.New("schema regeneration timed out")

	// errSchemaRegenerationSuperseded reports an in-flight regeneration cancelled because a
	// newer change arrived for the same schema package.
	errSchemaRegenerationSuperseded = errors.New("schema regeneration superseded by a newer save")

	// errSchemaReloadWorkerAborted cancels an in-flight regeneration whose worker stopped
	// after a panic.
	errSchemaReloadWorkerAborted = errors.New("schema reload worker stopped unexpectedly")
)

// SchemaRegeneration describes the outcome of regenerating one package.
type SchemaRegeneration struct {
	// Sources maps diagnostic paths to schema text for displaying source lines.
	Sources map[string][]byte

	// Scope names the affected package or the changed file when no package was found.
	Scope string

	// Diagnostics lists the findings for the package, including breaking changes as
	// warnings.
	Diagnostics []*ast_domain.Diagnostic

	// ChangedImportPaths lists packages whose generated Go files changed, using directory
	// names when import paths are unknown.
	ChangedImportPaths []string

	// GeneratedFiles lists project-relative paths of written or removed Go files with slash
	// separators.
	GeneratedFiles []string

	// HasErrors is true when at least one diagnostic is an error.
	HasErrors bool

	// Skipped reports whether the watcher skipped regeneration for the path.
	Skipped bool
}

// SchemaReloadLimits bounds schema regeneration in the development watcher.
//
// Zero or negative fields use the defaults.
type SchemaReloadLimits struct {
	// RegenerationTimeout limits how long one regeneration may run.
	RegenerationTimeout time.Duration

	// EchoWindow is how long events for just-generated files are ignored.
	EchoWindow time.Duration

	// MaxGeneratedEchoes caps how many generated files are remembered at once.
	MaxGeneratedEchoes int

	// MaxPendingChanges caps queued schema changes waiting behind a regeneration.
	MaxPendingChanges int
}

// generatedEchoes tracks recent writes and removals to prevent duplicate rebuilds.
type generatedEchoes struct {
	// expiries maps a project-relative path to the time after which its events count again.
	expiries map[string]time.Time

	// window is how long a path is ignored.
	window time.Duration

	// limit caps the remembered paths.
	limit int

	// mu guards expiries.
	mu sync.Mutex
}

// pendingSchemaChange pairs a queued schema file event with its package identity.
type pendingSchemaChange struct {
	// packageKey identifies the affected schema package for coalescing and cancellation.
	packageKey string

	// change is the file event to process.
	change fileEvent
}

// schemaReloadRunner queues schema changes for a single worker.
//
// A new change for the active package cancels its current regeneration.
type schemaReloadRunner struct {
	// cancelActive cancels the in-flight regeneration when superseded.
	cancelActive context.CancelCauseFunc

	// activePackage names the package currently regenerating.
	activePackage string

	// pending holds queued schema changes in arrival order, deduplicated by packageKey.
	pending []pendingSchemaChange

	// mu guards pending, activePackage, cancelActive, and running.
	mu sync.Mutex

	// maxPending caps the queued changes.
	maxPending int

	// running reports whether the single worker goroutine is active.
	running bool
}

// remember records paths to ignore until the current window expires.
//
// Expired entries are discarded before the limit applies. Events for untracked paths may
// trigger extra rebuilds.
//
// Takes paths ([]string) which are the project-relative paths of the generated files.
// Takes now (time.Time) which is the current time.
//
// Returns int which is the number of paths that could not be recorded.
//
// Concurrency: The mutex protects expiry times across concurrent calls.
func (g *generatedEchoes) remember(paths []string, now time.Time) int {
	if len(paths) == 0 {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.expiries == nil {
		g.expiries = make(map[string]time.Time, len(paths))
	}
	for filePath, expiry := range g.expiries {
		if !now.Before(expiry) {
			delete(g.expiries, filePath)
		}
	}
	dropped := 0
	expiry := now.Add(g.window)
	for _, filePath := range paths {
		if _, known := g.expiries[filePath]; !known && len(g.expiries) >= g.limit {
			dropped++
			continue
		}
		g.expiries[filePath] = expiry
	}
	return dropped
}

// isEcho reports whether the path is still within its suppression window.
//
// One write can cause several events, so a match leaves the entry in place.
//
// Takes filePath (string) which is the project-relative path of the changed file.
// Takes now (time.Time) which is the current time.
//
// Returns bool which is true when the event should be ignored.
//
// Concurrency: The mutex protects expiry times across concurrent calls.
func (g *generatedEchoes) isEcho(filePath string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()

	expiry, ok := g.expiries[filePath]
	if !ok {
		return false
	}
	if now.Before(expiry) {
		return true
	}
	delete(g.expiries, filePath)
	return false
}

// enqueue queues the latest change for a package and cancels any active run for it.
//
// Pending changes are discarded if no worker is running and tryStart fails.
//
// Takes packageKey (string) which identifies the affected schema package.
// Takes change (fileEvent) which describes the latest file change.
// Takes tryStart (func() bool) which registers a worker unless shutdown has begun.
//
// Returns bool which reports whether the caller must start the worker.
// Returns bool which reports whether the queue limit displaced the oldest change.
//
// Concurrency: The queue lock protects worker registration and pending changes.
func (r *schemaReloadRunner) enqueue(packageKey string, change fileEvent, tryStart func() bool) (startWorker, evicted bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.running && r.cancelActive != nil && r.activePackage == packageKey {
		r.cancelActive(errSchemaRegenerationSuperseded)
	}
	evicted = r.upsertPendingLocked(packageKey, change)
	if r.running {
		return false, evicted
	}
	if !tryStart() {
		r.pending = nil
		return false, evicted
	}
	r.running = true
	return true, evicted
}

// upsertPendingLocked replaces a package's pending change or appends a new one.
//
// The caller must hold r.mu.
//
// Takes packageKey (string) which identifies the affected schema package.
// Takes change (fileEvent) which describes the latest file change.
//
// Returns bool which reports whether the queue limit displaced the oldest change.
func (r *schemaReloadRunner) upsertPendingLocked(packageKey string, change fileEvent) bool {
	if index := slices.IndexFunc(r.pending, func(item pendingSchemaChange) bool {
		return item.packageKey == packageKey
	}); index >= 0 {
		r.pending[index].change = change
		return false
	}
	evicted := false
	if len(r.pending) >= max(r.maxPending, 1) {
		r.pending = r.pending[1:]
		evicted = true
	}
	r.pending = append(r.pending, pendingSchemaChange{packageKey: packageKey, change: change})
	return evicted
}

// takeNext starts the next queued regeneration or marks the worker as stopped.
//
// An empty queue, cancellation or service shutdown stops the worker and clears
// the queue. In that case the context and cleanup function are nil.
//
// Takes lifetimeDone (<-chan struct{}) which closes when the service starts stopping.
//
// Returns pendingSchemaChange which identifies the change to process.
// Returns context.Context which a newer change for the same package cancels.
// Returns func() which the worker must call after processing the change.
// Returns bool which reports whether the worker has a change to process.
//
// Concurrency: The worker updates the queue and active package under the same lock.
func (r *schemaReloadRunner) takeNext(
	ctx context.Context,
	lifetimeDone <-chan struct{},
) (pendingSchemaChange, context.Context, func(), bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.pending) == 0 || ctx.Err() != nil || isChannelClosed(lifetimeDone) {
		r.pending = nil
		r.activePackage = ""
		r.cancelActive = nil
		r.running = false
		return pendingSchemaChange{}, nil, nil, false
	}
	item := r.pending[0]
	r.pending = r.pending[1:]
	runCtx, cancelRun := context.WithCancelCause(ctx)
	r.activePackage = item.packageKey
	r.cancelActive = cancelRun
	finish := func() {
		r.mu.Lock()
		if r.activePackage == item.packageKey {
			r.activePackage = ""
			r.cancelActive = nil
		}
		r.mu.Unlock()
		cancelRun(nil)
	}
	return item, runCtx, finish, true
}

// clearPending discards queued schema changes during shutdown.
//
// Concurrency: The queue lock protects pending changes. An active run can continue.
func (r *schemaReloadRunner) clearPending() {
	r.mu.Lock()
	r.pending = nil
	r.mu.Unlock()
}

// abortActive cancels the active regeneration after a worker panic.
//
// Concurrency: The worker clears its active state under the queue lock.
func (r *schemaReloadRunner) abortActive() {
	r.mu.Lock()
	if r.cancelActive != nil {
		r.cancelActive(errSchemaReloadWorkerAborted)
	}
	r.activePackage = ""
	r.cancelActive = nil
	r.running = false
	r.mu.Unlock()
}

// isGeneratedEcho reports whether the watcher should ignore a recently generated path.
//
// Takes relPath (string) which is the project-relative path of the changed file.
//
// Returns bool which is true when the event should be ignored.
func (ls *lifecycleService) isGeneratedEcho(relPath string) bool {
	return ls.schemaRegenerator != nil && ls.echoes.isEcho(relPath, ls.clock.Now())
}

// handleSchemaChange queues a changed schema for regeneration when enabled.
//
// Takes change (fileEvent) which identifies the changed file and its resolved paths.
//
// Concurrency: A single background worker processes the queue so regeneration
// does not block the file watcher.
func (ls *lifecycleService) handleSchemaChange(ctx context.Context, change fileEvent) {
	ctx, l := logger_domain.From(ctx, log)
	if ls.schemaRegenerator == nil {
		l.Trace(ctx, "Schema changed but schema generation is not set up",
			logger_domain.String(fieldPath, change.relPath))
		return
	}

	packageKey := ls.sourceClassifier().SchemaPackageKey(change.relPath)
	startWorker, evicted := ls.schemaReloader.enqueue(packageKey, change, ls.tryStartRebuild)
	if evicted {
		l.Warn(ctx, "Schema reload queue reached its limit; dropped the oldest queued change",
			logger_domain.Int("limit", ls.schemaReloader.maxPending))
	}
	if startWorker {
		go ls.runSchemaReloadWorker(ctx)
	}
}

// runSchemaReloadWorker processes queued schema changes one at a time until the queue is
// drained or the service stops.
func (ls *lifecycleService) runSchemaReloadWorker(ctx context.Context) {
	exitedCleanly := false
	defer ls.finishRebuild()
	defer goroutine.RecoverPanic(ctx, "lifecycle.schemaReloadWorker")
	defer func() {
		if !exitedCleanly {
			ls.schemaReloader.abortActive()
		}
	}()

	lifetimeDone := ls.lifetimeContext().Done()
	for {
		item, runCtx, finish, ok := ls.schemaReloader.takeNext(ctx, lifetimeDone)
		if !ok {
			exitedCleanly = true
			return
		}
		ls.processSchemaChange(runCtx, item.change)
		finish()
	}
}

// processSchemaChange regenerates a package and reports its diagnostics.
//
// Generated file events are suppressed to avoid duplicate rebuilds. A change
// to the generated Go packages triggers a rebuild.
//
// Takes change (fileEvent) which identifies the changed schema file.
func (ls *lifecycleService) processSchemaChange(ctx context.Context, change fileEvent) {
	ctx, l := logger_domain.From(ctx, log)

	result, err := ls.regenerateSchema(ctx, change.event.Path)
	ls.rememberGeneratedEchoes(ctx, result.GeneratedFiles)
	if err != nil {
		if errors.Is(err, errSchemaRegenerationSuperseded) || errors.Is(err, errLifecycleStopping) {
			l.Trace(ctx, "Schema regeneration cancelled",
				logger_domain.String(fieldPath, change.relPath), logger_domain.Error(err))
			return
		}
		l.Error(ctx, "Failed to regenerate the schema package",
			logger_domain.String(fieldPath, change.relPath), logger_domain.Error(err))
		ls.reportSchemaRegenerationFailure(ctx, change, result.Scope, err)
		return
	}
	if result.Skipped {
		l.Trace(ctx, "Ignoring a schema file that the project does not generate",
			logger_domain.String(fieldPath, change.relPath))
		return
	}

	ls.reportSchemaDiagnostics(ctx, result)

	if len(result.ChangedImportPaths) == 0 {
		l.Trace(ctx, "Schema package unchanged on disk, no rebuild needed",
			logger_domain.String(fieldPath, change.relPath))
		return
	}

	l.Internal(ctx, "Schema package regenerated, rebuilding",
		logger_domain.String(fieldPath, change.relPath),
		logger_domain.Strings("packages", result.ChangedImportPaths))
	ls.RequestRebuild(ctx, fmt.Sprintf("schema-change:%s", change.relPath))
}

// rememberGeneratedEchoes records recently written or pruned paths so the watcher ignores
// their follow-up file events.
//
// Takes paths ([]string) which are the project-relative paths of generated files.
func (ls *lifecycleService) rememberGeneratedEchoes(ctx context.Context, paths []string) {
	if dropped := ls.echoes.remember(paths, ls.clock.Now()); dropped > 0 {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Too many generated schema files to track; some may cause an extra rebuild",
			logger_domain.Int("untracked", dropped))
	}
}

// reportSchemaRegenerationFailure sends a regeneration error to connected browsers.
//
// Takes change (fileEvent) which identifies the changed schema file.
// Takes scope (string) which names the affected schema package when known.
// Takes err (error) which describes the regeneration failure.
func (ls *lifecycleService) reportSchemaRegenerationFailure(ctx context.Context, change fileEvent, scope string, err error) {
	if scope == "" {
		scope = change.relPath
	}
	diagnostic := ast_domain.NewDiagnosticWithCode(
		ast_domain.Error,
		err.Error(),
		"",
		schemagen_dto.CodeGenerateFailed,
		ast_domain.Location{Line: 0, Column: 0},
		change.event.Path,
	)
	ls.reportSchemaDiagnostics(ctx, SchemaRegeneration{
		Sources:            nil,
		Scope:              scope,
		Diagnostics:        []*ast_domain.Diagnostic{diagnostic},
		ChangedImportPaths: nil,
		GeneratedFiles:     nil,
		HasErrors:          true,
		Skipped:            false,
	})
}

// regenerateSchema runs the schema regenerator, bounded by the service lifetime and the
// configured regeneration timeout.
//
// Takes schemaPath (string) which is the changed schema file.
//
// Returns SchemaRegeneration which describes the outcome, including any partial generated
// file paths written before an error.
// Returns error when the regeneration fails, is cancelled or times out.
func (ls *lifecycleService) regenerateSchema(ctx context.Context, schemaPath string) (SchemaRegeneration, error) {
	boundedCtx, cancel := ls.withLifetime(ctx)
	defer cancel()
	boundedCtx, cancelTimeout := context.WithTimeoutCause(boundedCtx, ls.schemaRegenerationTimeout, errSchemaRegenerationTimeout)
	defer cancelTimeout()

	result, err := ls.schemaRegenerator.RegenerateSchema(boundedCtx, schemaPath)
	if err != nil {
		if cause := context.Cause(boundedCtx); cause != nil {
			return result, fmt.Errorf("regenerating %q: %w", schemaPath, errors.Join(err, cause))
		}
		return result, fmt.Errorf("regenerating %q: %w", schemaPath, err)
	}
	return result, nil
}

// reportSchemaDiagnostics sends findings to the terminal and connected browsers.
//
// An empty list clears previous findings in the browser for the same scope.
//
// Takes result (SchemaRegeneration) which holds the diagnostics.
func (ls *lifecycleService) reportSchemaDiagnostics(ctx context.Context, result SchemaRegeneration) {
	if len(result.Diagnostics) > 0 && ls.diagnosticOutput != nil {
		ls.diagnosticOutput.OutputDiagnostics(result.Diagnostics, result.Sources, result.HasErrors)
	}
	if ls.schemaDiagnosticNotifier != nil && result.Scope != "" {
		ls.schemaDiagnosticNotifier.NotifySchemaDiagnostics(ctx, result.Scope, result.Diagnostics)
	}
}

// isChannelClosed reports whether a signal channel has already been closed.
//
// Takes done (<-chan struct{}) which is the signal channel to check.
//
// Returns bool which is true when done is closed.
func isChannelClosed(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// newGeneratedEchoes creates the echo tracker with the configured window and limit.
//
// Takes limits (SchemaReloadLimits) which holds the window and the path limit.
//
// Returns generatedEchoes which is empty and ready to use.
func newGeneratedEchoes(limits SchemaReloadLimits) generatedEchoes {
	return generatedEchoes{
		expiries: nil,
		window:   limitutil.PositiveOr(limits.EchoWindow, defaultGeneratedEchoWindow),
		limit:    limitutil.PositiveOr(limits.MaxGeneratedEchoes, defaultMaxGeneratedEchoes),
		mu:       sync.Mutex{},
	}
}

// newSchemaReloadRunner creates the reload runner with the configured queue limit.
//
// Takes limits (SchemaReloadLimits) which holds the pending change limit.
//
// Returns schemaReloadRunner which is idle and ready to use.
func newSchemaReloadRunner(limits SchemaReloadLimits) schemaReloadRunner {
	return schemaReloadRunner{
		cancelActive:  nil,
		activePackage: "",
		pending:       nil,
		mu:            sync.Mutex{},
		maxPending:    limitutil.PositiveOr(limits.MaxPendingChanges, defaultMaxPendingSchemaChanges),
		running:       false,
	}
}
