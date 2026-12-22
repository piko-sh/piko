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

package lsp_domain

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"sync"
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"go.lsp.dev/jsonrpc2"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/wdk/goroutine"
	"piko.sh/safeconv"
)

const (
	// workspaceShutdownTimeout caps how long Close waits for tracked workspace goroutines to
	// finish so a wedged goroutine cannot block server shutdown.
	workspaceShutdownTimeout = 30 * time.Second
)

var (
	// errAnalysisSuperseded identifies work superseded by a newer edit and wraps
	// context.Canceled.
	errAnalysisSuperseded = fmt.Errorf("analysis superseded by a newer document version: %w", context.Canceled)

	// errDocumentRemoved is the cancellation cause of an analysis whose document was closed.
	errDocumentRemoved = fmt.Errorf("document removed from workspace: %w", context.Canceled)
)

// analysisCompleteParams defines the payload for the custom piko/analysisComplete
// notification. This notification signals to LSP clients that analysis for a document has
// finished, regardless of outcome.
type analysisCompleteParams struct {
	// URI is the document URI that was analysed.
	URI protocol.DocumentURI `json:"uri"`

	// Version is the latest editor document version recorded when this analysis completed.
	//
	// It is 0 when the document has no recorded version. Once edits settle it equals the
	// analysed version, so a client can wait for completed-version to reach the version it
	// last sent rather than racing a version-less, fire-once signal across a burst of rapid
	// edits.
	Version int32 `json:"version"`
}

// analysisOwner identifies the analysis currently responsible for a URI: a process-unique
// token (so ownership transfers correctly even when two analyses share a generation) and
// the content generation that analysis satisfies.
type analysisOwner struct {
	// token is the process-unique identifier of the owning analysis.
	token uint64

	// gen is the content generation that owning analysis satisfies.
	gen uint64
}

// analysisRequest names the generation an analysis serves.
type analysisRequest struct {
	// generation is the content generation the analysis satisfies.
	generation uint64

	// forced records that the bounded edit wait started the analysis while edits kept
	// arriving.
	forced bool
}

// forcedAnalysis is an analysis the bounded edit wait forced to start.
type forcedAnalysis struct {
	// content retains the analysed bytes if later edits arrive before the forced analysis
	// commits.
	content []byte

	// token is the forced analysis's token.
	token uint64

	// version is the editor version of the generation it analyses.
	version int32
}

// workspace manages open documents and analysis results for the LSP server. It implements
// WorkspacePort and keeps an in-memory cache of semantic analysis results for .pk files.
type workspace struct {
	// conn is the JSON-RPC connection for sending notifications to the client.
	conn jsonrpc2.Conn

	// goScript supplies the diagnostics of lang="gs" component scripts; nil skips them.
	goScript GoScriptLanguagePort

	// coordinator manages analysis across the whole project.
	coordinator ProjectBuilder

	// client sends diagnostics and notifications to the connected LSP client.
	client protocol.Client

	// goplsDiagnostics holds the latest gopls diagnostics for each document, already
	// reverse-mapped to .pk coordinates, to be merged into the published diagnostics.
	// Guarded by goplsDiagnosticsMu.
	goplsDiagnostics map[protocol.DocumentURI][]protocol.Diagnostic

	// typeFacts provides a type inspector for each analysis.
	typeFacts TypeFactsInspectorPort

	// memoryBudget tracks module sizes after full analyses and refreshes the limit after
	// scoped analyses when set.
	memoryBudget *memoryBudget

	// componentFacts identifies edits confined to Go function bodies when set.
	componentFacts ComponentFactsPort

	// docCache stores the content of open documents for quick access.
	docCache *DocumentCache

	// publisher sends each document's diagnostics in generation order.
	publisher *diagnosticsPublisher

	// actionProviders maps provider names to their action info providers.
	actionProviders map[string]annotator_domain.ActionInfoProvider

	// cancelFuncs maps document URIs to their cancel functions. When a document is closed or
	// re-analysed, the cancel function is called to stop any running analysis for that
	// document.
	cancelFuncs map[protocol.DocumentURI]context.CancelCauseFunc

	// analysisDone maps document URIs to channels that close when analysis finishes.
	analysisDone map[protocol.DocumentURI]chan struct{}

	// versions maps document URIs to the latest content version the editor sent, so the
	// piko/analysisComplete notification can report which version an analysis reflects.
	// Decoupled from the document object because analysis replaces that object wholesale,
	// which would otherwise drop the version.
	versions map[protocol.DocumentURI]int32

	// committedVersion maps document URIs to the editor version of the latest analysis that
	// actually committed a result. piko/analysisComplete reports THIS, not the latest
	// requested version, so a superseded analysis that committed nothing cannot signal a
	// version it never produced and unblock a client prematurely.
	committedVersion map[protocol.DocumentURI]int32

	// requestedGeneration maps each document to its latest edit generation under mu.
	requestedGeneration map[protocol.DocumentURI]uint64

	// committed records the last committed analysis token and generation for each document
	// under mu.
	committed map[protocol.DocumentURI]analysisOwner

	// inFlight records the analysis currently owning each URI.
	//
	// Each entry holds the owning analysis's unique token and the content generation it
	// satisfies, or is absent when none owns it. Written under mu by setupAnalysisContext
	// and cleared by cleanupAnalysisContext. The unique token makes ownership transfer
	// correct even when two analyses share a generation (a re-arm racing a completion), and
	// the generation lets a newer analysis supersede an older owner while an older one
	// defers to a newer.
	inFlight map[protocol.DocumentURI]analysisOwner

	// scheduledEdits records the generation waiting for each document's edit delay under mu.
	scheduledEdits map[protocol.DocumentURI]uint64

	// analysedContents remembers recent committed content digests for each open document
	// under mu.
	analysedContents map[protocol.DocumentURI]*analysedContentDigests

	// lastEditAt records when each open document was last edited under mu.
	lastEditAt map[protocol.DocumentURI]time.Time

	// burstStart records the first pending edit for each document under mu and clears when
	// analysis starts.
	burstStart map[protocol.DocumentURI]time.Time

	// forced tracks analyses that reached the edit wait limit under mu. They may commit an
	// older generation after newer edits arrive.
	forced map[protocol.DocumentURI]forcedAnalysis

	// moduleManager caches module resolvers and entry points for each module.
	moduleManager *ModuleContextManager

	// goplsOverlays maps a virtual Go overlay URI to its .pk URI and position mapper so
	// gopls diagnostics can be reverse-mapped. Guarded by goplsDiagnosticsMu.
	goplsOverlays map[protocol.DocumentURI]*goplsOverlayInfo

	// documents maps document URIs to their state for tracking open files.
	documents map[protocol.DocumentURI]*document

	// modules maps module roots to their analysis state under mu.
	modules map[string]*moduleAnalysisState

	// rootURI is the base path for all files in the workspace folder.
	rootURI protocol.DocumentURI

	// nextGeneration numbers edits across all documents under mu so their generations can be
	// compared.
	nextGeneration uint64

	// connectionID identifies the connection whose documents this workspace opens in the
	// shared document cache.
	connectionID uint64

	// analysisCounter assigns each analysis setup a process-unique token.
	//
	// Guarded by mu. Placed among the non-pointer fields so it does not split the
	// pointer-scan region (fieldalignment).
	analysisCounter uint64

	// goroutineWG tracks every goroutine spawned by the workspace so Close can wait for them
	// to drain. Without this, server shutdown can race with diagnostic publishes, leaking
	// goroutines under goleak.
	goroutineWG sync.WaitGroup

	// spawnMu guards closing and serialises spawnTracked's Add against Close's Wait.
	//
	// This stops a late diagnostic publish adding to goroutineWG after Close has begun
	// draining it (which would panic with "WaitGroup is reused before previous Wait has
	// returned"). It is a dedicated lock, never nested with mu, so spawnTracked stays safe
	// to call whether or not the caller holds mu.
	spawnMu sync.Mutex

	// closing is set under spawnMu once Close begins draining; spawnTracked then skips its
	// Add so no goroutine is registered after the Wait has started.
	closing bool

	// mu guards access to the workspace fields during concurrent operations.
	mu sync.RWMutex

	// goplsDiagnosticsMu guards goplsDiagnostics and goplsOverlays. It is independent of mu
	// because it is written from gopls callback goroutines and held only briefly.
	goplsDiagnosticsMu sync.Mutex
}

// Close waits for tracked workspace goroutines until the shutdown timeout.
//
// Stop issuing new work before calling Close. Repeated calls are safe.
//
// Returns error which is nil after draining, or reports a shutdown timeout.
//
// Concurrency: Protects tracked goroutine registration with spawnMu.
func (w *workspace) Close(ctx context.Context) error {
	if w == nil {
		return nil
	}

	_, l := logger_domain.From(ctx, log)

	w.spawnMu.Lock()
	w.closing = true
	w.spawnMu.Unlock()

	done := make(chan struct{})
	go func() {
		defer goroutine.RecoverPanic(context.WithoutCancel(ctx), "lsp.workspace.closeWait")
		w.goroutineWG.Wait()
		close(done)
	}()

	select {
	case <-done:
		l.Debug(ctx, "LSP workspace goroutines drained")
		return nil
	case <-time.After(workspaceShutdownTimeout):
		l.Warn(ctx, "LSP workspace goroutines did not drain within timeout",
			logger_domain.String("timeout", workspaceShutdownTimeout.String()))
		return fmt.Errorf("workspace shutdown timed out after %s", workspaceShutdownTimeout)
	}
}

// workspaceDependencies bundles dependencies for creating a [workspace].
type workspaceDependencies struct {
	// Coordinator manages document coordination across the workspace.
	Coordinator ProjectBuilder

	// GoScript supplies the diagnostics of lang="gs" component scripts.
	GoScript GoScriptLanguagePort

	// TypeFacts provides a type inspector for each analysis.
	TypeFacts TypeFactsInspectorPort

	// ModuleManager provides resolvers and caches entry points for each module.
	ModuleManager *ModuleContextManager

	// Client provides the LSP client interface for sending notifications and requests.
	Client protocol.Client

	// Conn is the JSON-RPC connection used to send messages to the client.
	Conn jsonrpc2.Conn

	// DocCache holds parsed documents for quick lookup by the workspace.
	DocCache *DocumentCache

	// MemoryBudget tracks module sizes after full analyses when set.
	MemoryBudget *memoryBudget

	// ComponentFacts identifies edits confined to Go function bodies when set.
	ComponentFacts ComponentFactsPort

	// ConnectionID identifies the connection whose documents the workspace opens in
	// DocCache.
	ConnectionID uint64
}

// GetDocument retrieves a document from the workspace cache.
//
// Takes uri (protocol.DocumentURI) which identifies the document to retrieve.
//
// Returns *document which is the cached document if found.
// Returns bool which indicates whether the document exists in the cache.
//
// Concurrency: Safe for concurrent use.
func (w *workspace) GetDocument(uri protocol.DocumentURI) (*document, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	document, exists := w.documents[uri]
	return document, exists
}

// UpdateDocument updates document content, records its version and marks it dirty.
//
// Only positive versions replace the version reported by piko/analysisComplete.
//
// Takes uri (protocol.DocumentURI) which identifies the document to update.
// Takes content ([]byte) which the workspace retains without copying.
// Takes version (int32) which is the editor's document version, or 0 if unknown.
//
// Returns uint64 which is the new content generation, greater than every generation
// issued before it for any document.
//
// Concurrency: Records the content and generation under the workspace lock.
func (w *workspace) UpdateDocument(uri protocol.DocumentURI, content []byte, version int32) uint64 {
	w.mu.Lock()

	w.docCache.setForConnection(w.connectionID, uri, content)

	if w.requestedGeneration == nil {
		w.requestedGeneration = make(map[protocol.DocumentURI]uint64)
	}
	w.nextGeneration++
	generation := w.nextGeneration
	w.requestedGeneration[uri] = generation

	if version > 0 {
		if w.versions == nil {
			w.versions = make(map[protocol.DocumentURI]int32)
		}
		w.versions[uri] = version
	}

	if existing, exists := w.documents[uri]; exists {
		existing.dirty = true
	} else {
		w.documents[uri] = &document{
			URI:           uri,
			Content:       content,
			dirty:         true,
			Resolver:      nil,
			TypeInspector: nil,
			component:     nil,
			module:        nil,
			SFCResult:     nil,
			pkcMeta:       nil,
			sfcOnce:       sync.Once{},
			pkcOnce:       sync.Once{},
			script:        nil,
			scriptErr:     nil,
			scriptOnce:    sync.Once{},

			orderedFallbackScopes: nil,
			fallbackScopesOnce:    sync.Once{},
		}
	}
	w.mu.Unlock()

	w.invalidateGoplsDiagnostics(uri)

	return generation
}

// RemoveDocument removes a document from the workspace and clears its diagnostics.
//
// Takes uri (protocol.DocumentURI) which identifies the document to remove.
//
// Concurrency: Cancels the active analysis and clears diagnostics asynchronously using a
// new generation, so an older publish cannot follow.
func (w *workspace) RemoveDocument(ctx context.Context, uri protocol.DocumentURI) {
	ctx, l := logger_domain.From(ctx, log)

	w.mu.Lock()

	if cancelFunc, exists := w.cancelFuncs[uri]; exists {
		l.Debug(ctx, "Cancelling in-flight analysis for closed document", logger_domain.String(keyURI, uri.Filename()))
		cancelFunc(errDocumentRemoved)
		delete(w.cancelFuncs, uri)
	}

	if doneChan, exists := w.analysisDone[uri]; exists {
		select {
		case <-doneChan:
		default:
			close(doneChan)
		}
		delete(w.analysisDone, uri)
	}

	w.nextGeneration++
	w.publisher.submit(uri, publishStamp{generation: w.nextGeneration, token: 0, phase: phaseFull},
		safeconv.Int32ToUint32(w.versions[uri]), noDiagnostics, true)

	delete(w.documents, uri)
	delete(w.versions, uri)
	delete(w.committedVersion, uri)
	delete(w.committed, uri)
	delete(w.requestedGeneration, uri)
	delete(w.inFlight, uri)
	delete(w.scheduledEdits, uri)
	delete(w.analysedContents, uri)
	delete(w.lastEditAt, uri)
	delete(w.burstStart, uri)
	delete(w.forced, uri)
	isOpen := w.openComponentsLocked()
	for _, state := range w.modules {
		state.retainComponents(isOpen)
	}

	w.docCache.closeForConnection(w.connectionID, uri)
	w.mu.Unlock()

	w.invalidateGoplsDiagnostics(uri)

	detached := context.WithoutCancel(ctx)
	w.spawnTracked(detached, "lsp.workspace.removeDocument.publishDiagnostics", func() {
		w.publisher.flush(detached, uri)
	})

	l.Debug(ctx, "Document removed from workspace", logger_domain.String(keyURI, uri.Filename()))
}

// RunAnalysisForURI analyses the latest requested generation of a document.
//
// A request calling it releases the in-order message dispatch once the generation is
// read, so later edits are not held behind the analysis.
//
// Takes uri (protocol.DocumentURI) which identifies the document to analyse.
//
// Returns *document which contains the analysis result for the URI.
// Returns error when analysis fails or is cancelled.
func (w *workspace) RunAnalysisForURI(ctx context.Context, uri protocol.DocumentURI) (*document, error) {
	return w.runAnalysisForGeneration(ctx, uri, analysisRequest{generation: w.beginRequest(ctx, uri).generation, forced: false})
}

// GetDocumentForCompletion analyses the generation current when the completion request
// starts. It releases message ordering before waiting and joins an existing analysis when
// possible.
//
// Takes uri (protocol.DocumentURI) which identifies the document to retrieve for
// completion.
//
// Returns *document which is the analysed document of the request's generation.
// Returns error when a newer edit superseded the generation, the analysis failed, or ctx
// ended first (its cause).
func (w *workspace) GetDocumentForCompletion(ctx context.Context, uri protocol.DocumentURI) (*document, error) {
	request := w.beginRequest(ctx, uri)
	if request.inFlight {
		select {
		case <-request.done:
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
	if document, found := w.documentAt(uri, request.generation); found {
		return document, nil
	}
	if w.currentGeneration(uri) != request.generation {
		return nil, errAnalysisSuperseded
	}
	return w.runAnalysisForGeneration(ctx, uri, analysisRequest{generation: request.generation, forced: false})
}

// requestState records a document's generation and active analysis before message
// ordering is released.
type requestState struct {
	// done closes when the observed analysis finishes and is nil when none was running.
	done chan struct{}

	// generation is the document's latest edit generation at the read.
	generation uint64

	// inFlight records that an analysis was running at the read.
	inFlight bool
}

// beginRequest reads the document generation and active analysis before releasing message
// ordering.
//
// Takes uri (protocol.DocumentURI) which identifies the request's document.
//
// Returns requestState which holds the generation and any running analysis.
//
// Concurrency: Safe for concurrent use. Acquires the workspace read lock.
func (w *workspace) beginRequest(ctx context.Context, uri protocol.DocumentURI) requestState {
	w.mu.RLock()
	state := requestState{done: nil, generation: w.requestedGeneration[uri], inFlight: false}
	state.done, state.inFlight = w.analysisDone[uri]
	w.mu.RUnlock()
	releaseOrdering(ctx)
	return state
}

// spawnTracked runs operation in a tracked goroutine with panic recovery.
//
// The caller must detach ctx when the operation should outlive the request.
//
// Takes component (string) which identifies the goroutine in panic logs (use the form
// "lsp.workspace.<name>").
// Takes operation (func()) which is the function body to run.
//
// Returns bool which is false when the workspace is closing and operation was not run.
func (w *workspace) spawnTracked(ctx context.Context, component string, operation func()) bool {
	w.spawnMu.Lock()
	defer w.spawnMu.Unlock()
	if w.closing {
		return false
	}
	w.goroutineWG.Go(func() {
		defer goroutine.RecoverPanic(ctx, component)
		operation()
	})
	return true
}

// runFullAnalysis executes a full project build with all entry points.
//
// Takes uri (protocol.DocumentURI) which identifies the changed document.
// Takes moduleCtx (*ModuleContext) which provides the module root and resolver.
// Takes entryPoints ([]annotator_dto.EntryPoint) which is the full set of entry points.
// Takes gen (uint64) which identifies the analysis generation so superseded results can
// be discarded.
// Takes token (uint64) which is the analysis's process-unique token.
//
// Returns *document which contains the analysis result for the URI.
// Returns error when the build fails or is cancelled.
//
// Concurrency: Safe for concurrent use. Acquires the workspace mutex to update the cached
// project result and documents.
func (w *workspace) runFullAnalysis(
	ctx context.Context,
	analysisCtx context.Context,
	uri protocol.DocumentURI,
	moduleCtx *ModuleContext,
	entryPoints []annotator_dto.EntryPoint,
	gen uint64,
	token uint64,
) (*document, error) {
	_, l := logger_domain.From(ctx, log)

	l.Debug(ctx, "Running full analysis (all entry points)",
		logger_domain.String(keyURI, uri.Filename()),
		logger_domain.Int("entryPoints", len(entryPoints)))

	owner := analysisOwner{token: token, gen: gen}
	analysis, err := w.runCoordinatorAnalysis(analysisCtx, uri, owner, entryPoints, moduleCtx.Resolver)
	if err != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || analysisCtx.Err() != nil) {
		cause := context.Cause(analysisCtx)
		if cause == nil {
			cause = err
		}
		l.Debug(ctx, "Analysis cancelled or timed out for URI (expected during rapid edits)",
			logger_domain.String(keyURI, uri.Filename()),
			logger_domain.String("cause", cause.Error()))
		return nil, err
	}

	if analysis == nil {
		return w.handleNilProjectResult(ctx, uri, moduleCtx, err, owner)
	}

	if err != nil {
		l.Warn(ctx, "Analysis completed with errors, but returning partial result for intelligence features",
			logger_domain.Error(err),
			logger_domain.String(keyURI, uri.Filename()))
	}

	w.mu.Lock()
	state := w.moduleStateLocked(moduleCtx.ModuleRoot)
	_, committed := state.apply(moduleCtx, analysis, token)
	snapshot := state.retainComponents(w.openComponentsLocked())
	module := state.snapshot
	w.mu.Unlock()
	if !committed {
		l.Trace(ctx, "Dropping a full analysis superseded by a newer one; the document takes the module's current snapshot",
			logger_domain.String(keyURI, uri.Filename()))
	} else if !analysis.IsDelta {
		w.memoryBudget.ObserveModule(moduleCtx.ModuleRoot, analysis.ModuleComponentCount())
	}

	newDoc := w.createDocumentFromAnalysis(ctx, uri, snapshot, module, moduleCtx)

	if !w.commitAnalysedDocument(uri, newDoc, owner, w.documentDiagnostics(uri, newDoc)) {
		l.Trace(ctx, "Discarding superseded full-analysis result (newer edit arrived mid-build)",
			logger_domain.String(keyURI, uri.Filename()))
		return nil, errAnalysisSuperseded
	}
	w.publisher.flush(context.WithoutCancel(ctx), uri)

	return newDoc, nil
}

// runScopedAnalysis executes a targeted build that only re-annotates the changed
// component and its transitive dependents.
//
// Takes uri (protocol.DocumentURI) which identifies the changed document.
// Takes moduleCtx (*ModuleContext) which provides the module root and resolver.
// Takes entryPoints ([]annotator_dto.EntryPoint) which is the full set of entry points.
// Takes gen (uint64) which identifies the analysis generation so superseded results can
// be discarded.
// Takes token (uint64) which is the analysis's process-unique token.
//
// Returns *document which contains the analysis result for the URI, or nil if the scoped
// build could not proceed (caller should fall back to full build).
// Returns error when the build fails or is cancelled.
func (w *workspace) runScopedAnalysis(
	ctx context.Context,
	analysisCtx context.Context,
	uri protocol.DocumentURI,
	moduleCtx *ModuleContext,
	entryPoints []annotator_dto.EntryPoint,
	gen uint64,
	token uint64,
) (*document, error) {
	_, l := logger_domain.From(ctx, log)

	targetedEntryPoints, affected, err := w.resolveAffectedEntryPoints(uri, moduleCtx, entryPoints)
	if err != nil {
		return nil, err
	}

	if len(targetedEntryPoints) == 0 {
		l.Debug(ctx, "No matching entry points for scoped build, falling back to full build",
			logger_domain.String(keyURI, uri.Filename()))
		return nil, nil
	}

	l.Debug(ctx, "Running scoped analysis (targeted entry points)",
		logger_domain.String(keyURI, uri.Filename()),
		logger_domain.Int("targetedEntryPoints", len(targetedEntryPoints)),
		logger_domain.Int("totalEntryPoints", len(entryPoints)),
		logger_domain.Int("affectedComponents", len(affected)+1))

	owner := analysisOwner{token: token, gen: gen}
	delta, buildErr := w.runScopedCoordinatorAnalysis(analysisCtx, uri, owner, targetedEntryPoints, entryPoints, moduleCtx.Resolver)
	if buildErr != nil && (errors.Is(buildErr, context.Canceled) || errors.Is(buildErr, context.DeadlineExceeded)) {
		return nil, buildErr
	}
	if buildErr != nil && analysisCtx.Err() != nil {
		return nil, context.Cause(analysisCtx)
	}

	if delta == nil {
		l.Debug(ctx, "Scoped analysis returned nil result, falling back to full build",
			logger_domain.String(keyURI, uri.Filename()))
		return nil, nil
	}

	if buildErr != nil {
		l.Warn(ctx, "Scoped analysis completed with errors, returning partial result",
			logger_domain.Error(buildErr),
			logger_domain.String(keyURI, uri.Filename()))
	}

	snapshot, module := w.applyScopedAnalysis(uri, gen, token, delta, affected, moduleCtx)
	if snapshot == nil {
		l.Trace(ctx, "Discarding superseded scoped-analysis result before applying it (newer edit arrived)",
			logger_domain.String(keyURI, uri.Filename()))
		return nil, errAnalysisSuperseded
	}

	newDoc := w.createDocumentFromAnalysis(ctx, uri, snapshot, module, moduleCtx)

	if !w.commitAnalysedDocument(uri, newDoc, owner, w.documentDiagnostics(uri, newDoc)) {
		l.Trace(ctx, "Discarding superseded scoped-analysis result (newer edit arrived mid-build)",
			logger_domain.String(keyURI, uri.Filename()))
		return nil, errAnalysisSuperseded
	}
	w.flushScopedDiagnostics(context.WithoutCancel(ctx), uri, snapshot, affected, moduleCtx, owner)
	w.memoryBudget.Refresh()

	return newDoc, nil
}

// flushScopedDiagnostics sends the committed scoped analysis's diagnostics for its
// triggering document, then submits and sends those of its open dependents.
//
// Takes uri (protocol.DocumentURI) which identifies the triggering document.
// Takes snapshot (*annotator_dto.EditorAnalysis) which holds the applied diagnostics.
// Takes affected ([]string) which are the dependents' project-relative paths.
// Takes moduleCtx (*ModuleContext) which provides the module root.
// Takes owner (analysisOwner) which is the scoped analysis.
func (w *workspace) flushScopedDiagnostics(
	ctx context.Context,
	uri protocol.DocumentURI,
	snapshot *annotator_dto.EditorAnalysis,
	affected []string,
	moduleCtx *ModuleContext,
	owner analysisOwner,
) {
	w.publisher.flush(ctx, uri)
	for _, affectedURI := range w.submitAffectedDiagnostics(snapshot, affected, moduleCtx, owner) {
		w.publisher.flush(ctx, affectedURI)
	}
}

// resolveAffectedEntryPoints finds the entry points and dependent paths affected by a
// change using a read-locked snapshot of the module dependencies.
//
// Takes uri (protocol.DocumentURI) which identifies the changed document.
// Takes moduleCtx (*ModuleContext) which provides the module root.
// Takes entryPoints ([]annotator_dto.EntryPoint) which is the full entry point set to
// filter.
//
// Returns []annotator_dto.EntryPoint which contains the affected entry points.
// Returns []string which holds the relative paths of transitive dependents.
// Returns error when the URI or its module-relative path cannot be resolved.
func (w *workspace) resolveAffectedEntryPoints(
	uri protocol.DocumentURI,
	moduleCtx *ModuleContext,
	entryPoints []annotator_dto.EntryPoint,
) ([]annotator_dto.EntryPoint, []string, error) {
	changedAbsPath, err := uriToPath(uri)
	if err != nil {
		return nil, nil, fmt.Errorf("converting URI to path: %w", err)
	}

	changedRelPath, err := filepath.Rel(moduleCtx.ModuleRoot, changedAbsPath)
	if err != nil {
		return nil, nil, fmt.Errorf("computing relative path: %w", err)
	}
	changedRelPath = filepath.ToSlash(changedRelPath)

	affected := annotator_dto.GetTransitiveDependents(w.moduleReverseDependencies(moduleCtx.ModuleRoot), changedRelPath)
	allAffectedRelPaths := append([]string{changedRelPath}, affected...)

	targetedEntryPoints := annotator_dto.FilterEntryPointsByRelativePaths(
		entryPoints, allAffectedRelPaths, moduleCtx.ModuleName,
	)

	return targetedEntryPoints, affected, nil
}

// applyScopedAnalysis applies a current targeted delta to its module's snapshot.
//
// Takes uri (protocol.DocumentURI) which identifies the document whose scoped analysis is
// being applied.
// Takes gen (uint64) which identifies the analysis generation so superseded results can
// be discarded.
// Takes token (uint64) which is the analysis token, so an analysis that finishes after a
// newer one merges without overwriting the newer one's paths.
// Takes delta (*annotator_dto.EditorAnalysis) which holds the re-annotated components.
// Takes affectedRelPaths ([]string) which are the transitive dependents to invalidate.
// Takes moduleCtx (*ModuleContext) which provides module root and name.
//
// Returns *annotator_dto.EditorAnalysis which is the applied snapshot, or nil when a
// newer generation superseded the build.
// Returns *editorModuleSnapshot which is the module's shared snapshot holder.
//
// Concurrency: Holds the write lock across the apply to prevent lost updates.
func (w *workspace) applyScopedAnalysis(
	uri protocol.DocumentURI,
	gen uint64,
	token uint64,
	delta *annotator_dto.EditorAnalysis,
	affectedRelPaths []string,
	moduleCtx *ModuleContext,
) (*annotator_dto.EditorAnalysis, *editorModuleSnapshot) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.requestedGeneration[uri] != gen {
		return nil, nil
	}

	state := w.moduleStateLocked(moduleCtx.ModuleRoot)
	state.apply(moduleCtx, delta, token)
	snapshot := state.retainComponents(w.openComponentsLocked())

	for _, relPath := range affectedRelPaths {
		absPath := filepath.Join(moduleCtx.ModuleRoot, relPath)
		affectedURI := documentURIForPath(absPath)
		if doc, exists := w.documents[affectedURI]; exists {
			doc.dirty = true
		}
	}

	return snapshot, state.snapshot
}

// resetScopedAnalysisCache discards cached module state and marks all tracked documents
// dirty so the next analysis rebuilds them.
//
// Concurrency: Safe for concurrent use.
func (w *workspace) resetScopedAnalysisCache() {
	if w == nil {
		return
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	w.modules = make(map[string]*moduleAnalysisState)
	clear(w.analysedContents)
	for _, document := range w.documents {
		document.dirty = true
	}

	if w.moduleManager != nil {
		w.moduleManager.InvalidateAllEntryPoints()
	}
}

// setClient updates the LSP client used for notifications.
//
// Takes client (protocol.Client) which provides the new client instance.
//
// Concurrency: Safe for concurrent use. Acquires the workspace mutex.
func (w *workspace) setClient(client protocol.Client) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.client = client
}

// setConn updates the JSON-RPC connection for notifications.
//
// Takes conn (jsonrpc2.Conn) which provides the new connection.
//
// Concurrency: Safe for concurrent use. Acquires the workspace mutex.
func (w *workspace) setConn(conn jsonrpc2.Conn) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn = conn
}

// getClient returns the current LSP client for sending notifications.
//
// Returns protocol.Client which may be nil if not yet set.
//
// Concurrency: Safe for concurrent use. Holds a read lock while accessing the client.
func (w *workspace) getClient() protocol.Client {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.client
}

// getConn returns the current JSON-RPC connection for notifications.
//
// Returns jsonrpc2.Conn which may be nil if not yet set.
//
// Concurrency: Safe for concurrent use. Acquires a read lock.
func (w *workspace) getConn() jsonrpc2.Conn {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.conn
}

// runAnalysisForGeneration analyses a document generation and rejects obsolete work
// during setup or commit.
//
// Requests can overlap. A forced analysis can commit an older generation while leaving
// the document dirty.
//
// Takes uri (protocol.DocumentURI) which identifies the document to analyse.
// Takes request (analysisRequest) which identifies the content to analyse.
//
// Returns *document which contains the analysis result for the URI.
// Returns error when analysis fails or is cancelled.
func (w *workspace) runAnalysisForGeneration(ctx context.Context, uri protocol.DocumentURI, request analysisRequest) (*document, error) {
	ctx, l := logger_domain.From(ctx, log)

	l.Debug(ctx, "Running analysis for URI", logger_domain.String(keyURI, uri.Filename()))

	if document := w.getCachedCleanDocument(ctx, uri); document != nil {
		return document, nil
	}

	l.Debug(ctx, "Document is dirty, running analysis", logger_domain.String(keyURI, uri.Filename()))

	analysisCtx, doneChan, token := w.setupAnalysisContext(ctx, uri, request)

	defer w.cleanupAnalysisContext(ctx, uri, doneChan, token)

	if analysisCtx.Err() != nil {
		return nil, context.Cause(analysisCtx)
	}

	moduleCtx, entryPoints, err := w.prepareAnalysisInputs(analysisCtx, uri, analysisOwner{token: token, gen: request.generation})
	if err != nil {
		return nil, fmt.Errorf("preparing analysis inputs for %s: %w", uri.Filename(), err)
	}

	if w.hasModuleBaseResult(moduleCtx.ModuleRoot) {
		doc, scopedErr := w.runScopedAnalysis(ctx, analysisCtx, uri, moduleCtx, entryPoints, request.generation, token)
		if scopedErr == nil && doc != nil {
			return doc, nil
		}
		if analysisCtx.Err() != nil {
			return nil, context.Cause(analysisCtx)
		}

		if scopedErr != nil {
			if errors.Is(scopedErr, context.Canceled) || errors.Is(scopedErr, context.DeadlineExceeded) {
				return nil, scopedErr
			}
			l.Debug(ctx, "Scoped analysis failed, falling back to full build",
				logger_domain.Error(scopedErr),
				logger_domain.String(keyURI, uri.Filename()))
		}
	}

	return w.runFullAnalysis(ctx, analysisCtx, uri, moduleCtx, entryPoints, request.generation, token)
}

// getCachedCleanDocument returns the cached document if it exists and is clean, or nil if
// not found or dirty.
//
// Takes uri (protocol.DocumentURI) which identifies the document to retrieve.
//
// Returns *document which is the cached document, or nil if not found or dirty.
//
// Concurrency: Safe for concurrent use. Uses a read lock to access the document cache.
func (w *workspace) getCachedCleanDocument(ctx context.Context, uri protocol.DocumentURI) *document {
	_, l := logger_domain.From(ctx, log)

	w.mu.RLock()
	document, exists := w.documents[uri]
	isDirty := !exists || document.dirty
	w.mu.RUnlock()

	if !isDirty {
		l.Debug(ctx, "Document is clean, using cached result", logger_domain.String(keyURI, uri.Filename()))
		return document
	}
	return nil
}

// setupAnalysisContext replaces an equal-or-older analysis with one for the requested
// generation.
//
// If a newer generation already owns the URI, it returns a cancelled context and closed
// done channel.
//
// Takes uri (protocol.DocumentURI) which identifies the document being analysed.
// Takes request (analysisRequest) which is the content generation this analysis intends
// to satisfy, and whether the bounded edit wait forced it.
//
// Returns context.Context which is cancelled when superseded or when ctx ends.
// Returns chan struct{} which closes when this analysis finishes or is superseded.
// Returns uint64 which is the ownership token for cleanupAnalysisContext, or zero if
// superseded.
//
// Concurrency: Safe for concurrent use. Acquires the workspace mutex.
func (w *workspace) setupAnalysisContext(ctx context.Context, uri protocol.DocumentURI, request analysisRequest) (context.Context, chan struct{}, uint64) {
	ctx, l := logger_domain.From(ctx, log)

	w.mu.Lock()
	defer w.mu.Unlock()

	if owner, owned := w.inFlight[uri]; owned && owner.gen > request.generation {
		l.Debug(ctx, "Newer analysis already owns URI, aborting older setup",
			logger_domain.String(keyURI, uri.Filename()))
		deadCtx, cancel := context.WithCancelCause(ctx)
		cancel(errAnalysisSuperseded)
		closed := make(chan struct{})
		close(closed)
		return deadCtx, closed, 0
	}

	if cancelFunc, exists := w.cancelFuncs[uri]; exists {
		l.Debug(ctx, "Cancelling previous analysis for URI", logger_domain.String(keyURI, uri.Filename()))
		cancelFunc(errAnalysisSuperseded)
		delete(w.cancelFuncs, uri)
	}

	if doneChan, exists := w.analysisDone[uri]; exists {
		select {
		case <-doneChan:
		default:
			close(doneChan)
		}
	}

	analysisCtx, cancel := context.WithCancelCause(ctx)
	w.cancelFuncs[uri] = cancel
	w.analysisCounter++
	if w.analysisCounter == 0 {
		w.analysisCounter++
	}
	token := w.analysisCounter
	if w.inFlight == nil {
		w.inFlight = make(map[protocol.DocumentURI]analysisOwner)
	}
	w.inFlight[uri] = analysisOwner{token: token, gen: request.generation}
	delete(w.burstStart, uri)
	delete(w.forced, uri)
	if request.forced && w.requestedGeneration[uri] == request.generation {
		content, _ := w.docCache.Get(uri)
		w.forced[uri] = forcedAnalysis{content: content, token: token, version: w.versions[uri]}
	}

	doneChan := make(chan struct{})
	w.analysisDone[uri] = doneChan

	return analysisCtx, doneChan, token
}

// supersede cancels any active analysis for uri whose generation is older than gen,
// unless the bounded edit wait forced it.
//
// Cancellation leaves ownership with the cancelled analysis until cleanup.
//
// Takes uri (protocol.DocumentURI) which identifies the document whose older analysis to
// cancel.
// Takes gen (uint64) which is the generation that any older analysis must defer to.
//
// Concurrency: Safe for concurrent use. Acquires the workspace mutex.
func (w *workspace) supersede(uri protocol.DocumentURI, gen uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if owner, owned := w.inFlight[uri]; owned && owner.gen < gen && w.forced[uri].token != owner.token {
		if cancelFunc, exists := w.cancelFuncs[uri]; exists {
			cancelFunc(errAnalysisSuperseded)
			delete(w.cancelFuncs, uri)
		}
	}
}

// cleanupAnalysisContext releases this analysis if it still owns the URI and signals
// completion.
//
// Takes uri (protocol.DocumentURI) which identifies the document to clean up.
// Takes doneChan (chan struct{}) which is the channel to close when done.
// Takes token (uint64) which is the ownership token from setupAnalysisContext.
//
// Concurrency: Safe for concurrent use. Acquires the workspace mutex to modify internal
// maps before signalling completion.
func (w *workspace) cleanupAnalysisContext(ctx context.Context, uri protocol.DocumentURI, doneChan chan struct{}, token uint64) {
	w.mu.Lock()
	if owner, owned := w.inFlight[uri]; owned && owner.token == token {
		delete(w.inFlight, uri)
		delete(w.cancelFuncs, uri)
	}
	if w.forced[uri].token == token {
		delete(w.forced, uri)
	}
	if existingDoneChan, exists := w.analysisDone[uri]; exists && existingDoneChan == doneChan {
		close(doneChan)
		delete(w.analysisDone, uri)
	}
	w.mu.Unlock()

	w.signalAnalysisComplete(context.WithoutCancel(ctx), uri)
}

// settleGeneration reports the generation that still needs analysing for uri.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes attemptedGen (uint64) which is the generation whose analysis just finished.
//
// Returns uint64 which is the pending generation, or zero when none remains.
//
// Concurrency: Safe for concurrent use. Acquires the workspace mutex.
func (w *workspace) settleGeneration(uri protocol.DocumentURI, attemptedGen uint64) uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	document, exists := w.documents[uri]
	stillDirty := !exists || document.dirty
	latest := w.requestedGeneration[uri]
	if w.scheduledEdits[uri] >= latest {
		return 0
	}
	if _, owned := w.inFlight[uri]; stillDirty && !owned && latest > attemptedGen {
		return latest
	}
	return 0
}

// inFlightAnalysis returns the done channel of the analysis that owns uri when it
// analyses gen or a newer generation.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes gen (uint64) which is the generation the caller would analyse.
//
// Returns chan struct{} which closes when that analysis finishes.
// Returns bool which is false when no such analysis is running.
//
// Concurrency: Safe for concurrent use. Acquires the workspace read lock.
func (w *workspace) inFlightAnalysis(uri protocol.DocumentURI, gen uint64) (chan struct{}, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	owner, owned := w.inFlight[uri]
	if !owned || owner.gen < gen {
		return nil, false
	}
	done, exists := w.analysisDone[uri]
	return done, exists
}

// scheduleEdit records that the analysis of an edit's generation is waiting out the edit
// analysis delay.
//
// Takes uri (protocol.DocumentURI) which identifies the edited document.
// Takes gen (uint64) which is the edit's generation.
//
// Concurrency: Safe for concurrent use. Acquires the workspace mutex.
func (w *workspace) scheduleEdit(uri protocol.DocumentURI, gen uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.scheduledEdits == nil {
		w.scheduledEdits = make(map[protocol.DocumentURI]uint64)
	}
	w.scheduledEdits[uri] = max(w.scheduledEdits[uri], gen)
}

// finishScheduledEdit forgets a scheduled edit once its wait is over, unless a newer edit
// has been scheduled since.
//
// Takes uri (protocol.DocumentURI) which identifies the edited document.
// Takes gen (uint64) which is the generation whose wait ended.
//
// Concurrency: Safe for concurrent use. Acquires the workspace mutex.
func (w *workspace) finishScheduledEdit(uri protocol.DocumentURI, gen uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.scheduledEdits[uri] <= gen {
		delete(w.scheduledEdits, uri)
	}
}

// currentGeneration returns the latest requested content generation for uri.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
//
// Returns uint64 which is the latest requested generation, or zero before the first
// update.
//
// Concurrency: Safe for concurrent use. Acquires the workspace read lock.
func (w *workspace) currentGeneration(uri protocol.DocumentURI) uint64 {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.requestedGeneration[uri]
}

// commitAnalysedDocument records the document and queues its diagnostics when the
// generation is current. Flush the publisher after a successful commit.
//
// A forced analysis may commit superseded content if its generation is newer than the
// last commit. The document remains dirty until the latest edits are analysed.
//
// Takes uri (protocol.DocumentURI) which identifies the document to commit.
// Takes newDoc (*document) which is the analysed document to store.
// Takes owner (analysisOwner) which is the analysis and the generation it satisfies.
// Takes render (diagnosticsRenderer) which produces the diagnostics to publish for it.
//
// Returns bool which is true when the document was committed.
//
// Concurrency: Safe for concurrent use. Commits and submits under the workspace mutex, so
// no newer edit can slip between them.
func (w *workspace) commitAnalysedDocument(uri protocol.DocumentURI, newDoc *document, owner analysisOwner, render diagnosticsRenderer) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	version := w.versions[uri]
	if w.requestedGeneration[uri] == owner.gen {
		w.rememberAnalysedContentLocked(uri, newDoc.Content)
	} else {
		forced, isForced := w.forced[uri]
		if !isForced || forced.token != owner.token || owner.gen <= w.committed[uri].gen {
			return false
		}
		newDoc.Content = forced.content
		newDoc.dirty = true
		version = forced.version
	}
	w.documents[uri] = newDoc

	if w.committedVersion == nil {
		w.committedVersion = make(map[protocol.DocumentURI]int32)
	}
	w.committedVersion[uri] = version
	if w.committed == nil {
		w.committed = make(map[protocol.DocumentURI]analysisOwner)
	}
	w.committed[uri] = owner
	w.publisher.submit(uri, publishStamp{generation: owner.gen, token: owner.token, phase: phaseFull},
		safeconv.Int32ToUint32(version), render, false)
	return true
}

// forcedInFlight returns the done channel of the forced analysis running for uri.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
//
// Returns chan struct{} which closes when the forced analysis finishes.
// Returns bool which is false when no forced analysis is running.
//
// Concurrency: Safe for concurrent use. Acquires the workspace read lock.
func (w *workspace) forcedInFlight(uri protocol.DocumentURI) (chan struct{}, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	forced, isForced := w.forced[uri]
	if !isForced || w.inFlight[uri].token != forced.token {
		return nil, false
	}
	done, exists := w.analysisDone[uri]
	return done, exists
}

// documentAt returns the document analysed for exactly the given generation.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes gen (uint64) which is the generation the caller read before it waited.
//
// Returns *document which is the committed document of that generation.
// Returns bool which is true when that generation is committed.
//
// Concurrency: Safe for concurrent use. Acquires the workspace read lock.
func (w *workspace) documentAt(uri protocol.DocumentURI, gen uint64) (*document, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	document, exists := w.documents[uri]
	if !exists || document.dirty || w.committed[uri].gen != gen {
		return nil, false
	}
	return document, true
}

// signalAnalysisComplete sends the piko/analysisComplete notification.
//
// Takes uri (protocol.DocumentURI) which identifies the document that was analysed.
//
// Concurrency: Uses a read lock on mu to read the committed version before notifying.
func (w *workspace) signalAnalysisComplete(ctx context.Context, uri protocol.DocumentURI) {
	ctx, l := logger_domain.From(ctx, log)

	conn := w.getConn()
	if conn == nil {
		l.Warn(ctx, "Cannot send piko/analysisComplete notification: conn is nil",
			logger_domain.String(keyURI, uri.Filename()))
		return
	}

	w.mu.RLock()
	version := w.committedVersion[uri]
	w.mu.RUnlock()

	l.Debug(ctx, "Sending piko/analysisComplete notification", logger_domain.String(keyURI, uri.Filename()))
	if err := conn.Notify(ctx, "piko/analysisComplete", &analysisCompleteParams{URI: uri, Version: version}); err != nil {
		l.Error(ctx, "Failed to send piko/analysisComplete notification",
			logger_domain.Error(err),
			logger_domain.String(keyURI, uri.Filename()))
	}
}

// prepareAnalysisInputs finds the document's module and entry points. Cancellation
// suppresses failure diagnostics.
//
// Takes uri (protocol.DocumentURI) which identifies the file being analysed.
// Takes owner (analysisOwner) which is the analysis, so a failure is shown only while its
// generation is current.
//
// Returns moduleCtx (*ModuleContext) which contains the resolver for the file's module.
// Returns entryPoints ([]annotator_dto.EntryPoint) which contains the module's entry
// points.
// Returns err (error) when module or entry point discovery fails, or the cancellation
// cause if the analysis was cancelled.
func (w *workspace) prepareAnalysisInputs(
	ctx context.Context,
	uri protocol.DocumentURI,
	owner analysisOwner,
) (moduleCtx *ModuleContext, entryPoints []annotator_dto.EntryPoint, err error) {
	ctx, l := logger_domain.From(ctx, log)

	filePath, err := uriToPath(uri)
	if err != nil {
		return nil, nil, w.analysisInputFailure(ctx, uri, owner, fmt.Errorf("invalid file URI: %w", err))
	}

	moduleCtx, err = w.moduleManager.GetContextForFile(ctx, filePath)
	if err != nil {
		return nil, nil, w.analysisInputFailure(ctx, uri, owner, fmt.Errorf("failed to get module context: %w", err))
	}
	if w.docCache != nil {
		w.docCache.watchModule(ctx, moduleCtx.ModuleRoot)
	}

	entryPoints, err = moduleCtx.GetEntryPoints(ctx)
	if err != nil {
		return nil, nil, w.analysisInputFailure(ctx, uri, owner, fmt.Errorf("failed to discover project entry points: %w", err))
	}

	if len(entryPoints) == 0 {
		l.Warn(ctx, "No entry points (.pk files in pages/emails) found in module",
			logger_domain.String("moduleRoot", moduleCtx.ModuleRoot))
	}

	return moduleCtx, entryPoints, nil
}

// analysisInputFailure publishes the failure unless the analysis was cancelled.
//
// Takes uri (protocol.DocumentURI) which identifies the document being analysed.
// Takes owner (analysisOwner) which is the analysis that failed.
// Takes failure (error) which is the failure to report.
//
// Returns error which is the cancellation cause, or failure.
func (w *workspace) analysisInputFailure(ctx context.Context, uri protocol.DocumentURI, owner analysisOwner, failure error) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	w.publishFailure(context.WithoutCancel(ctx), uri, owner, failure.Error())
	return failure
}

// runCoordinatorAnalysis runs the coordinator to build the project.
//
// The triggering document's diagnostics are published early, as soon as its component is
// annotated.
//
// Takes uri (protocol.DocumentURI) which identifies the document to analyse.
// Takes owner (analysisOwner) which is the analysis and the generation it serves.
// Takes entryPoints ([]annotator_dto.EntryPoint) which specifies the starting points for
// analysis.
// Takes resolver (resolver_domain.ResolverPort) which provides path resolution for this
// build.
//
// Returns *annotator_dto.EditorAnalysis which is the module's full editor analysis.
// Returns error when the coordinator fails to build the project.
func (w *workspace) runCoordinatorAnalysis(
	ctx context.Context,
	uri protocol.DocumentURI,
	owner analysisOwner,
	entryPoints []annotator_dto.EntryPoint,
	resolver resolver_domain.ResolverPort,
) (*annotator_dto.EditorAnalysis, error) {
	causationID := fmt.Sprintf("workspace-analysis-%s", uri)
	request := coordinator_dto.NewEditorAnalysis(entryPoints, resolver, causationID).
		WithAnnotatedComponentSink(w.earlyDiagnosticsSink(ctx, uri, owner)).
		WithTreeRetention(w.openTreeRetention(uri)).
		WithParseRetention(w.openParseRetention(uri))
	return w.buildWithChangeSet(ctx, request, resolver)
}

// runScopedCoordinatorAnalysis analyses the affected entry points using types from the
// whole module.
//
// The coordinator preserves its last full result. The triggering document's diagnostics
// are published early, as soon as its component is annotated.
//
// Takes uri (protocol.DocumentURI) which identifies the document that triggered the
// analysis.
// Takes owner (analysisOwner) which is the analysis and the generation it serves.
// Takes changed ([]annotator_dto.EntryPoint) which lists the entry points to analyse.
// Takes all ([]annotator_dto.EntryPoint) which is the module's whole entry point set.
// Takes resolver (resolver_domain.ResolverPort) which provides path resolution for this
// build.
//
// Returns *annotator_dto.EditorAnalysis which is the delta of the analysed subset.
// Returns error when the coordinator fails to build.
func (w *workspace) runScopedCoordinatorAnalysis(
	ctx context.Context,
	uri protocol.DocumentURI,
	owner analysisOwner,
	changed, all []annotator_dto.EntryPoint,
	resolver resolver_domain.ResolverPort,
) (*annotator_dto.EditorAnalysis, error) {
	causationID := fmt.Sprintf("workspace-scoped-analysis-%s", uri)
	request := coordinator_dto.NewEditorTargetedAnalysis(changed, all, resolver, causationID).
		WithAnnotatedComponentSink(w.earlyDiagnosticsSink(ctx, uri, owner)).
		WithParseRetention(w.openParseRetention(uri))
	return w.buildWithChangeSet(ctx, request, resolver)
}

// openTreeRetention keeps the annotated trees for the triggering document and the
// documents open when analysis starts. The predicate uses a private snapshot that other
// requests cannot change.
//
// Takes uri (protocol.DocumentURI) which identifies the document that triggered the
// analysis.
//
// Returns annotator_dto.TreeRetention which keeps the open documents' trees.
func (w *workspace) openTreeRetention(uri protocol.DocumentURI) annotator_dto.TreeRetention {
	return annotator_dto.TreeRetention{Keep: w.openOrTriggering(uri)}
}

// openParseRetention keeps parsed templates for the triggering document and the documents
// open when analysis starts. The predicate uses a private snapshot that other requests
// cannot change.
//
// Takes uri (protocol.DocumentURI) which identifies the document that triggered the
// analysis.
//
// Returns annotator_dto.ParseRetention which keeps the open documents' templates.
func (w *workspace) openParseRetention(uri protocol.DocumentURI) annotator_dto.ParseRetention {
	return annotator_dto.ParseRetention{Keep: w.openOrTriggering(uri)}
}

// openOrTriggering returns a predicate accepting the source paths of the documents open
// now and of the document that triggered an analysis.
//
// Takes uri (protocol.DocumentURI) which identifies the triggering document.
//
// Returns func(sourcePath string) bool which checks its own copy of the open set.
//
// Concurrency: Safe for concurrent use. Acquires a read lock once.
func (w *workspace) openOrTriggering(uri protocol.DocumentURI) func(sourcePath string) bool {
	w.mu.RLock()
	isOpen := w.openComponentsLocked()
	w.mu.RUnlock()
	triggering, err := uriToPath(uri)
	if err != nil {
		triggering = ""
	}
	return func(sourcePath string) bool {
		return sourcePath == triggering || isOpen(sourcePath)
	}
}

// buildWithChangeSet runs an analysis with the changes since the module's previous
// analysis and advances the change base when a result is available.
//
// Takes request (coordinator_dto.PreparedRequest) which is the analysis request.
// Takes resolver (resolver_domain.ResolverPort) which identifies the module.
//
// Returns *annotator_dto.EditorAnalysis which is the coordinator's analysis.
// Returns error when the coordinator fails to build.
func (w *workspace) buildWithChangeSet(
	ctx context.Context,
	request coordinator_dto.PreparedRequest,
	resolver resolver_domain.ResolverPort,
) (*annotator_dto.EditorAnalysis, error) {
	request, head, tracked := w.withChangeSet(request, resolver)
	analysis, err := w.coordinator.BuildEditorAnalysis(ctx, request)
	if tracked && analysis != nil {
		w.recordChangeBase(resolver, head)
	}
	return analysis, err
}

// copyActionProviders returns a copy of the action providers map.
//
// Returns map[string]annotator_domain.ActionInfoProvider which is a shallow copy of the
// current action providers.
//
// Concurrency: Safe for concurrent use. Acquires a read lock.
func (w *workspace) copyActionProviders() map[string]annotator_domain.ActionInfoProvider {
	w.mu.RLock()
	defer w.mu.RUnlock()
	providers := make(map[string]annotator_domain.ActionInfoProvider, len(w.actionProviders))
	maps.Copy(providers, w.actionProviders)
	return providers
}

// handleNilProjectResult builds a fallback document when analysis yields none.
//
// Cancellation publishes nothing. A failure publishes a diagnostic only if its generation
// is still current.
//
// Takes uri (protocol.DocumentURI) which identifies the document that failed.
// Takes moduleCtx (*ModuleContext) which provides the resolver for the document's module.
// Takes analysisErr (error) which is the analysis error, if any.
// Takes owner (analysisOwner) which identifies the analysis and its generation, so
// superseded results can be discarded.
//
// Returns *document which is a fallback document with cached content.
// Returns error when the analysis was cancelled or a newer generation superseded it.
func (w *workspace) handleNilProjectResult(
	ctx context.Context,
	uri protocol.DocumentURI,
	moduleCtx *ModuleContext,
	analysisErr error,
	owner analysisOwner,
) (*document, error) {
	ctx, l := logger_domain.From(ctx, log)

	if errors.Is(analysisErr, context.Canceled) || errors.Is(analysisErr, context.DeadlineExceeded) {
		l.Debug(ctx, "Analysis cancelled or timed out with no partial result (expected during rapid edits)",
			logger_domain.String(keyURI, uri.Filename()),
			logger_domain.Error(analysisErr))
		return nil, analysisErr
	}

	message := "Analysis completed but produced no result"
	if analysisErr != nil {
		message = fmt.Sprintf("Analysis failed: %s", analysisErr.Error())
	}

	content, _ := w.docCache.Get(uri)
	errorDoc := &document{}
	errorDoc.URI = uri
	errorDoc.Content = content
	errorDoc.Resolver = moduleCtx.Resolver

	if !w.commitAnalysedDocument(uri, errorDoc, owner, failureDiagnostics(message)) {
		l.Trace(ctx, "Discarding superseded nil-result document (newer edit arrived mid-build)",
			logger_domain.String(keyURI, uri.Filename()))
		return nil, errAnalysisSuperseded
	}
	l.Error(ctx, "Analysis produced no result",
		logger_domain.Error(analysisErr),
		logger_domain.String(keyURI, uri.Filename()))
	w.publisher.flush(context.WithoutCancel(ctx), uri)

	return errorDoc, nil
}

// createDocumentFromAnalysis builds a document from an editor analysis.
//
// Takes uri (protocol.DocumentURI) which identifies the document to create.
// Takes analysis (*annotator_dto.EditorAnalysis) which holds the document's component and
// the type facts it was annotated against.
// Takes module (*editorModuleSnapshot) which is the module's shared snapshot holder.
// Takes moduleCtx (*ModuleContext) which provides the resolver for the document's module.
//
// Returns *document which holds the module snapshot and the document's own component.
func (w *workspace) createDocumentFromAnalysis(
	ctx context.Context,
	uri protocol.DocumentURI,
	analysis *annotator_dto.EditorAnalysis,
	module *editorModuleSnapshot,
	moduleCtx *ModuleContext,
) *document {
	content, _ := w.docCache.Get(uri)
	filePath, _ := uriToPath(uri)
	component := analysis.Component(filePath)

	w.logComponentStatus(ctx, uri, filePath, analysis, component)

	return &document{
		URI:           uri,
		Content:       content,
		module:        module,
		component:     component,
		TypeInspector: w.getTypeQuerier(ctx, analysis),
		Resolver:      moduleCtx.Resolver,
		dirty:         false,
		SFCResult:     nil,
		pkcMeta:       nil,
		sfcOnce:       sync.Once{},
		pkcOnce:       sync.Once{},
		script:        nil,
		scriptErr:     nil,
		scriptOnce:    sync.Once{},

		orderedFallbackScopes: nil,
		fallbackScopesOnce:    sync.Once{},
	}
}

// logComponentStatus logs whether the analysis holds the document's component.
//
// Takes uri (protocol.DocumentURI) which identifies the document being processed.
// Takes filePath (string) which provides the file path for logging.
// Takes analysis (*annotator_dto.EditorAnalysis) which is the analysis searched.
// Takes component (*annotator_dto.EditorComponent) which is the component found, or nil.
func (*workspace) logComponentStatus(
	ctx context.Context,
	uri protocol.DocumentURI,
	filePath string,
	analysis *annotator_dto.EditorAnalysis,
	component *annotator_dto.EditorComponent,
) {
	_, l := logger_domain.From(ctx, log)

	if component != nil {
		l.Debug(ctx, "Found the document's analysed component",
			logger_domain.String(keyURI, uri.Filename()),
			logger_domain.Bool("has_annotated_ast", component.Annotation != nil && component.Annotation.AnnotatedAST != nil))
		return
	}
	l.Warn(ctx, "Analysis holds no component for the document",
		logger_domain.String(keyURI, uri.Filename()),
		logger_domain.String("filePath", filePath),
		logger_domain.Bool("has_virtual_module", analysis.VirtualModule != nil),
		logger_domain.Int("components", len(analysis.Components)))
}

// getTypeQuerier selects the type inspector for the facts used to analyse the document.
//
// Takes analysis (*annotator_dto.EditorAnalysis) which carries the facts.
//
// Returns TypeInspectorPort which provides type lookup services, or nil when the analysis
// carries no type facts.
func (w *workspace) getTypeQuerier(ctx context.Context, analysis *annotator_dto.EditorAnalysis) TypeInspectorPort {
	if w.typeFacts == nil || analysis == nil {
		return nil
	}
	typeQuerier, ok := w.typeFacts.InspectorFor(analysis.Types)
	if !ok {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "Analysis result carries no type facts")
		return nil
	}
	return typeQuerier
}

// newWorkspace creates a new workspace instance.
//
// Takes dependencies (workspaceDependencies) which provides the required dependencies.
// Takes rootURI (protocol.DocumentURI) which specifies the workspace root.
//
// Returns *workspace which is the set up workspace ready for use.
func newWorkspace(dependencies workspaceDependencies, rootURI protocol.DocumentURI) *workspace {
	w := &workspace{
		documents:           make(map[protocol.DocumentURI]*document),
		coordinator:         dependencies.Coordinator,
		goScript:            dependencies.GoScript,
		typeFacts:           dependencies.TypeFacts,
		memoryBudget:        dependencies.MemoryBudget,
		componentFacts:      dependencies.ComponentFacts,
		analysedContents:    make(map[protocol.DocumentURI]*analysedContentDigests),
		lastEditAt:          make(map[protocol.DocumentURI]time.Time),
		burstStart:          make(map[protocol.DocumentURI]time.Time),
		forced:              make(map[protocol.DocumentURI]forcedAnalysis),
		moduleManager:       dependencies.ModuleManager,
		client:              dependencies.Client,
		conn:                dependencies.Conn,
		rootURI:             rootURI,
		docCache:            dependencies.DocCache,
		connectionID:        dependencies.ConnectionID,
		actionProviders:     make(map[string]annotator_domain.ActionInfoProvider),
		cancelFuncs:         make(map[protocol.DocumentURI]context.CancelCauseFunc),
		analysisDone:        make(map[protocol.DocumentURI]chan struct{}),
		versions:            make(map[protocol.DocumentURI]int32),
		committedVersion:    make(map[protocol.DocumentURI]int32),
		committed:           make(map[protocol.DocumentURI]analysisOwner),
		requestedGeneration: make(map[protocol.DocumentURI]uint64),
		inFlight:            make(map[protocol.DocumentURI]analysisOwner),
		scheduledEdits:      make(map[protocol.DocumentURI]uint64),
		modules:             make(map[string]*moduleAnalysisState),
		goplsDiagnostics:    nil,
		goplsOverlays:       nil,
		nextGeneration:      0,
		analysisCounter:     0,
		goroutineWG:         sync.WaitGroup{},
		spawnMu:             sync.Mutex{},
		closing:             false,
		mu:                  sync.RWMutex{},
		goplsDiagnosticsMu:  sync.Mutex{},
		publisher:           nil,
	}
	w.publisher = newDiagnosticsPublisher(w.sendDiagnostics)
	return w
}

// mergeDiagnostics combines diagnostic sources, dropping a diagnostic that repeats one
// already present at the same range with the same message and code.
//
// Takes sources (...[]protocol.Diagnostic) which are the diagnostic lists to combine.
//
// Returns []protocol.Diagnostic which is the combined list, with a non-nil empty slice to
// clear the client's diagnostics when there are none.
func mergeDiagnostics(sources ...[]protocol.Diagnostic) []protocol.Diagnostic {
	type diagnosticKey struct {
		message string
		code    string
		rng     protocol.Range
	}
	merged := []protocol.Diagnostic{}
	seen := make(map[diagnosticKey]struct{})
	for _, source := range sources {
		for index := range source {
			diagnostic := &source[index]
			key := diagnosticKey{message: diagnostic.Message, code: fmt.Sprint(diagnostic.Code), rng: diagnostic.Range}
			if _, duplicate := seen[key]; duplicate {
				continue
			}
			seen[key] = struct{}{}
			merged = append(merged, *diagnostic)
		}
	}
	return merged
}

// openComponentsLocked builds a predicate matching component paths of open documents
// while the caller holds mu.
//
// Returns func(path string) bool which reports whether a path belongs to an open
// document.
func (w *workspace) openComponentsLocked() func(path string) bool {
	open := make(map[string]struct{}, len(w.documents))
	for uri := range w.documents {
		if path, err := uriToPath(uri); err == nil {
			open[path] = struct{}{}
		}
	}
	return func(path string) bool {
		_, ok := open[path]
		return ok
	}
}
