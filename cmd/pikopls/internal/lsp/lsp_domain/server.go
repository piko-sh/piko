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
	"path/filepath"
	"sync"
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"go.lsp.dev/jsonrpc2"
	"golang.org/x/sync/errgroup"
	"piko.sh/piko/cmd/pikopls/internal/lsp/gopls_bridge"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/formatter/formatter_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/typegen/typegen_adapters"
	"piko.sh/piko/internal/typegen/typegen_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// shutdownGracePeriod is the longest time to wait for background goroutines to finish
	// during server shutdown.
	shutdownGracePeriod = 10 * time.Second

	// maxConcurrentAnalysis limits how many analysis tasks can run at the same time. This
	// applies to bulk operations like DidChangeWatchedFiles and ExecuteCommand.
	maxConcurrentAnalysis = 4

	// defaultEditAnalysisDelay sets the quiet period before a new edit is analysed.
	defaultEditAnalysisDelay = 75 * time.Millisecond

	// DefaultMaxEditAnalysisWait caps how long continuous edits can delay analysis after the
	// first edit in a burst.
	DefaultMaxEditAnalysisWait = 400 * time.Millisecond

	// defaultServerVersion is the serverInfo version reported when the composition root does
	// not supply one.
	defaultServerVersion = "dev"

	// serverName is the serverInfo name reported to clients.
	serverName = "pikopls"
)

var (
	// errServerShuttingDown cancels outstanding work on shutdown and wraps context.Canceled.
	errServerShuttingDown = fmt.Errorf("LSP server shutting down: %w", context.Canceled)

	// errServerReinitialised is the cancellation cause of a session's work when the client
	// initialises the server again.
	errServerReinitialised = fmt.Errorf("LSP server re-initialised: %w", context.Canceled)

	// errServerClosed is returned when a client initialises a server whose connection has
	// already ended.
	errServerClosed = errors.New("LSP server connection closed")
)

// Server holds the state for the language server. It implements the protocol.Server
// interface and manages the workspace which tracks all open documents.
type Server struct {
	// formatter provides document formatting using the FormatterService interface.
	formatter formatter_domain.FormatterService

	// goScript answers queries in lang="gs" client scripts; nil leaves them unanswered.
	goScript GoScriptLanguagePort

	// conn is the JSON-RPC connection used to send messages to the client.
	conn jsonrpc2.Conn

	// serverCtx is the root context for all server operations. It is cancelled during
	// Shutdown to signal background goroutines to stop.
	serverCtx context.Context

	// fsReader reads files from the file system for LSP operations.
	fsReader annotator_domain.FSReaderPort

	// client sends messages to the LSP client.
	client protocol.Client

	// coordinator provides core service dependencies set up during bootstrap.
	coordinator ProjectBuilder

	// resolver looks up module and import paths.
	resolver resolver_domain.ResolverPort

	// clock provides time operations for shutdown timeouts.
	clock clock.Clock

	// analysisSemaphore bounds how many single-document didOpen/didChange/didSave analyses
	// run concurrently, so a burst (e.g. a session restore opening many files) cannot launch
	// unbounded concurrent coordinator builds and overlay syncs.
	analysisSemaphore chan struct{}

	// schemas tracks open Periwinkle schema documents.
	schemas *schemaDocuments

	// watchedPending accumulates URIs from didChangeWatchedFiles notifications that still
	// need re-analysis. A checkout/regenerate storm coalesces into this set rather than
	// spawning a background fan-out per notification.
	watchedPending map[protocol.DocumentURI]struct{}

	// initialisationParameters stores the LSP setup parameters sent by the client.
	initialisationParameters *protocol.InitializeParams

	// docCache stores document contents for formatting and save operations.
	docCache *DocumentCache

	// serverCancel stops background goroutines when called during shutdown.
	serverCancel context.CancelCauseFunc

	// workspace manages document tracking and analysis.
	workspace *workspace

	// typeFacts provides a type inspector for each analysis.
	typeFacts TypeFactsInspectorPort

	// componentFacts identifies edits confined to Go function bodies.
	componentFacts ComponentFactsPort

	// memory connects the server to the process's memory management.
	memory MemoryHooks

	// memoryBudget is this connection's share of the memory limiter, opened at Initialize
	// and closed at teardown, or nil. Guarded by mu.
	memoryBudget *memoryBudget

	// goplsManager owns the shared gopls child processes used to answer Go-block requests.
	// It is shared across connections and may be disabled.
	goplsManager *gopls_bridge.Manager

	// goplsUnsubscribe removes this connection's gopls diagnostics subscriber during
	// shutdown. Nil when the bridge is inactive for this connection.
	goplsUnsubscribe func()

	// goplsSatellites caches, per module root, the synthetic satellite-overlay URI set and
	// the VirtualModule generation it was synced for, so the O(components) satellite walk
	// runs only when analysis advances, not on every keystroke. Guarded by mu.
	goplsSatellites map[string]*goplsSatelliteState

	// teardownDone is nil until session teardown starts and closes when teardown finishes.
	// The server reads and sets the channel under mu.
	teardownDone chan struct{}

	// pathsConfig holds the workspace path settings.
	pathsConfig *config.PathsConfig

	// moduleRoot is this connection's Go module root, captured under mu at Initialize so
	// request goroutines never read the shared, mutable pathsConfig.BaseDir.
	moduleRoot string

	// serverVersion is the version reported to clients in serverInfo.
	serverVersion string

	// backgroundWg tracks background goroutines started by the server. Shutdown waits for
	// all tracked goroutines to finish before it returns.
	backgroundWg sync.WaitGroup

	// goplsConnectionID is this connection's overlay-ownership token, vended by the shared
	// Manager so reference-counted overlays know which connection holds them.
	goplsConnectionID uint64

	// connectionID identifies this connection's watched folders in the shared document
	// cache.
	connectionID uint64

	// editAnalysisDelay is how long a didChange analysis waits for a newer edit before it
	// starts.
	editAnalysisDelay time.Duration

	// maxEditAnalysisWait bounds the delay during continuous edits when positive.
	maxEditAnalysisWait time.Duration

	// watchedMu guards watchedPending and watchedRunning.
	watchedMu sync.Mutex

	// mu guards mutable server state during concurrent access.
	mu sync.Mutex

	// formattingEnabled indicates whether formatting features are active.
	formattingEnabled bool

	// goplsBridgeEnabled is the process-level default for the Go-block gopls bridge, used
	// unless a client overrides it via initialisation options.
	goplsBridgeEnabled bool

	// shuttingDown is set under mu once teardownConnection begins, before it waits on
	// backgroundWg.
	shuttingDown bool

	// watchedRunning is true while a single background goroutine is draining watchedPending,
	// so concurrent notifications add to the set instead of starting competing analyses.
	watchedRunning bool

	// closed is set under mu once the connection has ended, after which Initialize refuses
	// to start a new session.
	closed bool
}

// NewServer creates a new language server with the given dependencies.
//
// Takes dependencies (ServerDependencies) which provides all required dependencies for
// the server.
//
// Returns *Server which is the configured language server ready for use.
func NewServer(dependencies ServerDependencies) *Server {
	clk := dependencies.Clock
	if clk == nil {
		clk = clock.RealClock()
	}
	editAnalysisDelay := dependencies.EditAnalysisDelay
	if editAnalysisDelay == 0 {
		editAnalysisDelay = defaultEditAnalysisDelay
	}
	maxEditAnalysisWait := dependencies.MaxEditAnalysisWait
	if maxEditAnalysisWait == 0 {
		maxEditAnalysisWait = DefaultMaxEditAnalysisWait
	}
	serverVersion := dependencies.ServerVersion
	if serverVersion == "" {
		serverVersion = defaultServerVersion
	}
	return &Server{
		coordinator:              trackAnalysisActivity(dependencies.Coordinator, dependencies.Memory.Activity),
		goScript:                 dependencies.GoScript,
		resolver:                 dependencies.Resolver,
		typeFacts:                dependencies.TypeFacts,
		componentFacts:           dependencies.ComponentFacts,
		docCache:                 dependencies.DocCache,
		fsReader:                 dependencies.FSReader,
		pathsConfig:              dependencies.PathsConfig,
		formatter:                dependencies.Formatter,
		formattingEnabled:        dependencies.FormattingEnabled,
		goplsManager:             dependencies.GoplsManager,
		goplsBridgeEnabled:       dependencies.GoplsBridgeEnabled,
		memory:                   dependencies.Memory,
		memoryBudget:             nil,
		clock:                    clk,
		editAnalysisDelay:        max(editAnalysisDelay, 0),
		maxEditAnalysisWait:      maxEditAnalysisWait,
		analysisSemaphore:        make(chan struct{}, maxConcurrentAnalysis),
		schemas:                  newSchemaDocuments(dependencies.SchemaLimits),
		conn:                     nil,
		serverCtx:                nil,
		client:                   nil,
		watchedPending:           nil,
		initialisationParameters: nil,
		serverCancel:             nil,
		workspace:                nil,
		goplsUnsubscribe:         nil,
		goplsSatellites:          nil,
		moduleRoot:               "",
		serverVersion:            serverVersion,
		backgroundWg:             sync.WaitGroup{},
		goplsConnectionID:        0,
		connectionID:             dependencies.DocCache.newConnectionID(),
		teardownDone:             nil,
		watchedMu:                sync.Mutex{},
		mu:                       sync.Mutex{},
		shuttingDown:             false,
		watchedRunning:           false,
		closed:                   false,
	}
}

// ServerDependencies holds the dependencies for creating a new LSP server instance.
type ServerDependencies struct {
	// Coordinator runs and controls server tasks.
	Coordinator ProjectBuilder

	// GoScript answers queries in lang="gs" client scripts. Nil leaves them unanswered.
	GoScript GoScriptLanguagePort

	// Resolver provides symbol lookup for the server.
	Resolver resolver_domain.ResolverPort

	// TypeFacts provides a type inspector for each analysis.
	TypeFacts TypeFactsInspectorPort

	// ComponentFacts identifies edits confined to Go function bodies that may skip the
	// analysis delay.
	ComponentFacts ComponentFactsPort

	// DocCache stores parsed documentation to avoid repeated parsing.
	DocCache *DocumentCache

	// FSReader reads files from the file system.
	FSReader annotator_domain.FSReaderPort

	// PathsConfig supplies workspace path settings.
	PathsConfig *config.PathsConfig

	// Formatter provides output formatting for lint results.
	Formatter formatter_domain.FormatterService

	// Clock provides time operations. If nil, defaults to the real system clock.
	Clock clock.Clock

	// GoplsManager owns the shared gopls child processes for Go-block requests. When nil or
	// disabled the server behaves as if the bridge is off.
	GoplsManager *gopls_bridge.Manager

	// Memory supplies optional hooks for memory management.
	Memory MemoryHooks

	// ServerVersion is the version reported to clients in serverInfo. Empty falls back to
	// defaultServerVersion.
	ServerVersion string

	// SchemaLimits bounds open schema documents and their checks, using defaults for
	// nonpositive limits.
	SchemaLimits SchemaDocumentLimits

	// EditAnalysisDelay sets the quiet period before analysis. Zero selects the default and
	// a negative delay starts analysis immediately.
	EditAnalysisDelay time.Duration

	// MaxEditAnalysisWait caps the delay during continuous edits. Zero selects the default
	// and a negative duration removes the cap.
	MaxEditAnalysisWait time.Duration

	// FormattingEnabled controls whether formatting features are shown to clients.
	FormattingEnabled bool

	// GoplsBridgeEnabled is the process-level default for the Go-block bridge.
	GoplsBridgeEnabled bool
}

// SetClient assigns the LSP client interface for server-to-client messages.
//
// Takes client (protocol.Client) which handles messages sent from server to client.
//
// Safe for concurrent use. Acquires both the server and workspace mutexes to ensure
// client updates are atomic.
func (s *Server) SetClient(client protocol.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.client = client
	if s.workspace != nil {
		s.workspace.setClient(client)
	}
}

// SetConn assigns the JSON-RPC connection for bidirectional communication.
//
// Takes conn (jsonrpc2.Conn) which is the connection to use for messaging.
//
// Safe for concurrent use. Acquires both the server and workspace mutexes to ensure
// connection updates are atomic.
func (s *Server) SetConn(conn jsonrpc2.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.conn = conn
	if s.workspace != nil {
		s.workspace.setConn(conn)
	}
}

// Initialize configures the workspace and reports the server's capabilities.
//
// Shutdown cancels the session's background work.
//
// Takes params (*protocol.InitializeParams) which contains the client's initialisation
// settings and workspace information.
//
// Returns *protocol.InitializeResult which contains the server's capabilities and version
// information.
// Returns error when the server's connection has already closed.
//
// Concurrency: Holds mu while installing the session.
func (s *Server) Initialize(ctx context.Context, params *protocol.InitializeParams) (*protocol.InitializeResult, error) {
	ctx, l := logger_domain.From(ctx, log)

	if s.isClosed() {
		return nil, errServerClosed
	}

	s.releasePriorGoplsSession(ctx)

	s.watchedMu.Lock()
	s.watchedRunning = false
	s.watchedPending = nil
	s.watchedMu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil, errServerClosed
	}

	s.shuttingDown = false
	s.serverCtx, s.serverCancel = context.WithCancelCause(context.WithoutCancel(ctx))

	rootURI := s.extractRootURI(params)
	l.Debug(ctx, "Setup request received", logger_domain.String("rootURI", string(rootURI)))

	s.initialisationParameters = params
	s.applyGoplsInitOptions(params)
	s.memoryBudget = s.memory.Budget.newBudget()
	s.applyMemoryInitOptions(ctx, params)

	if err := s.configureWorkspacePaths(ctx, rootURI); err != nil {
		l.Warn(ctx, "Error configuring workspace paths", logger_domain.Error(err))
	}

	rootPath, _ := uriToPath(rootURI)
	s.moduleRoot = rootPath
	moduleManager := NewModuleContextManager(s.pathsConfig, rootPath, nil)

	s.workspace = newWorkspace(workspaceDependencies{
		Coordinator:    s.coordinator,
		TypeFacts:      s.typeFacts,
		ModuleManager:  moduleManager,
		Client:         s.client,
		Conn:           s.conn,
		DocCache:       s.docCache,
		MemoryBudget:   s.memoryBudget,
		ComponentFacts: s.componentFacts,
		ConnectionID:   s.connectionID,
		GoScript:       s.goScript,
	}, rootURI)
	l.Debug(ctx, "Workspace created")

	s.subscribeToGoplsLocked()
	s.maybeStartGopls(s.serverCtx, rootPath)

	return &protocol.InitializeResult{
		Capabilities: buildServerCapabilities(s.formattingEnabled),
		ServerInfo:   &protocol.ServerInfo{Name: serverName, Version: s.serverVersion},
	}, nil
}

// Initialized handles the notification that the client has finished its initialisation.
//
// Returns error which is nil even if watcher registration fails.
//
// Concurrency: Registers watchers in the background. Shutdown coordinates registration
// and withdrawal under s.mu so coverage ends with the connection.
func (s *Server) Initialized(ctx context.Context, _ *protocol.InitializedParams) error {
	_, l := logger_domain.From(ctx, log)

	l.Debug(ctx, "Client is initialised")

	s.mu.Lock()
	client := s.client
	register := clientSupportsWatchedFilesRegistration(s.initialisationParameters)
	workspaceRoots := workspaceFolderPaths(s.initialisationParameters, s.moduleRoot)
	s.mu.Unlock()

	if !register {
		return nil
	}
	if client == nil {
		l.Warn(ctx, "Skipping workspace file watcher registration: no client connection is set")
		return nil
	}

	s.goBackground(func(backgroundCtx context.Context) {
		if !registerWatchedFiles(backgroundCtx, client) {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.shuttingDown {
			s.docCache.declareWatchedCoverage(s.connectionID, workspaceRoots)
		}
	})
	return nil
}

// SetTrace sets the trace level for logging output.
//
// Takes params (*protocol.SetTraceParams) which specifies the new trace level.
//
// Returns error when the trace level cannot be set.
func (*Server) SetTrace(ctx context.Context, params *protocol.SetTraceParams) error {
	_, l := logger_domain.From(ctx, log)

	l.Debug(ctx, "SetTrace", logger_domain.Field("value", params.Value))
	return nil
}

// LogTrace handles trace logging messages from the client.
//
// Takes params (*protocol.LogTraceParams) which contains the trace message and verbosity
// level.
//
// Returns error which is always nil as logging does not fail.
func (*Server) LogTrace(ctx context.Context, params *protocol.LogTraceParams) error {
	_, l := logger_domain.From(ctx, log)

	l.Debug(ctx, "LogTrace", logger_domain.String("message", params.Message), logger_domain.Field("verbose", params.Verbose))
	return nil
}

// WorkDoneProgressCancel handles a request to cancel an in-flight progress operation.
//
// Takes params (*protocol.WorkDoneProgressCancelParams) which identifies the operation to
// cancel.
//
// Returns error when the cancellation fails.
func (*Server) WorkDoneProgressCancel(ctx context.Context, params *protocol.WorkDoneProgressCancelParams) error {
	_, l := logger_domain.From(ctx, log)

	l.Debug(ctx, "WorkDoneProgressCancel", logger_domain.Field("token", params.Token))
	return nil
}

// Request handles custom or non-standard LSP requests. This includes LSP 3.17 features
// like Inlay Hints that are not in the protocol library's Server interface.
//
// Takes method (string) which specifies the LSP method name to handle.
// Takes params (any) which contains the request parameters.
//
// Returns any which is the method-specific response data.
// Returns error when the method is not found.
func (s *Server) Request(ctx context.Context, method string, params any) (any, error) {
	ctx, l := logger_domain.From(ctx, log)

	l.Debug(ctx, "Non-standard request", logger_domain.String("method", method))

	switch method {
	case "textDocument/inlayHint":
		return s.handleInlayHint(ctx, params)
	case "textDocument/prepareTypeHierarchy":
		return s.handlePrepareTypeHierarchy(ctx, params)
	case "typeHierarchy/supertypes":
		return s.handleTypeHierarchySupertypes(ctx, params)
	case "typeHierarchy/subtypes":
		return s.handleTypeHierarchySubtypes(ctx, params)
	default:
		return nil, jsonrpc2.ErrMethodNotFound
	}
}

// Shutdown cancels the server's background work and closes the workspace.
//
// The server waits up to shutdownGracePeriod for its background goroutines before closing
// the workspace, which drains its own goroutines.
//
// Returns error which wraps the cancellation cause if the wait for another teardown is
// cancelled.
//
// Concurrency: The first caller tears the session down. Other callers wait for that
// teardown or their own cancellation.
func (s *Server) Shutdown(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Shutdown request received")

	s.mu.Lock()
	teardownDone := s.teardownDone
	first := teardownDone == nil
	if first {
		teardownDone = make(chan struct{})
		s.teardownDone = teardownDone
	}
	s.mu.Unlock()

	if first {
		defer close(teardownDone)
		s.teardownConnection(ctx)
		return nil
	}
	select {
	case <-teardownDone:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting for the LSP server teardown: %w", context.Cause(ctx))
	}
}

// Close permanently closes the connection's session and rejects later initialisation.
//
// The server releases the connection's open documents only after teardown finishes.
//
// Returns error which wraps the cancellation cause if the wait for another teardown is
// cancelled.
//
// Concurrency: Safe for concurrent use.
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	if err := s.Shutdown(ctx); err != nil {
		return fmt.Errorf("closing the LSP server: %w", err)
	}
	if s.schemas != nil {
		s.schemas.clear()
	}
	s.docCache.releaseConnection(s.connectionID)
	return nil
}

// Exit handles the exit notification and stops the server.
//
// Returns error when the shutdown cannot be completed.
func (*Server) Exit(ctx context.Context) error {
	_, l := logger_domain.From(ctx, log)

	l.Debug(ctx, "Exit notification received")
	return nil
}

// runEditAnalysis schedules analysis for an edit and supersedes older, unforced work.
//
// An isolated cache hit can start immediately. Script-only bursts use an adaptive delay.
// A bounded wait forces analysis to start even if typing continues.
//
// Takes uri (protocol.DocumentURI) which identifies the edited document.
// Takes gen (uint64) which is the content generation of the edit.
// Takes content ([]byte) which is the edited content.
// Takes after (func(ctx context.Context, document *document)) which receives the analysed
// document when set.
func (s *Server) runEditAnalysis(uri protocol.DocumentURI, gen uint64, content []byte, after func(ctx context.Context, document *document)) {
	s.workspace.supersede(uri, gen)
	if s.editAnalysisDelay > 0 {
		s.workspace.scheduleEdit(uri, gen)
	}
	previous := s.workspace.recordEditGap(uri, s.now())
	s.goBackground(func(ctx context.Context) {
		if s.workspace.currentGeneration(uri) > gen {
			return
		}
		delay, forced := s.boundEditDelay(previous.burstStart, s.editAnalysisDelayFor(ctx, uri, gen, content, previous))
		s.analyseGenerationAfter(ctx, uri, "didChange", analysisRequest{generation: gen, forced: forced}, delay, after)
	})
}

// boundEditDelay caps a wait at the deadline for the burst's first pending edit.
//
// Takes burstStart (time.Time) which is when the burst's first edit arrived.
// Takes delay (time.Duration) which is the wait the edit would otherwise take.
//
// Returns time.Duration which is the capped wait.
// Returns bool which is true when the cap applied, so the analysis is forced.
func (s *Server) boundEditDelay(burstStart time.Time, delay time.Duration) (time.Duration, bool) {
	if s.maxEditAnalysisWait <= 0 || delay <= 0 {
		return delay, false
	}
	remaining := burstStart.Add(s.maxEditAnalysisWait).Sub(s.now())
	if delay < remaining {
		return delay, false
	}
	return max(remaining, 0), true
}

// now reads the server's clock, defaulting to real time.
//
// Returns time.Time which is the current time.
func (s *Server) now() time.Time {
	if s.clock == nil {
		return time.Now()
	}
	return s.clock.Now()
}

// editGap is the gap between an edit and the previous edit of the same document.
type editGap struct {
	// burstStart is when the first edit not yet covered by a started analysis arrived.
	burstStart time.Time

	// gap is the time since the previous edit.
	gap time.Duration

	// seen is false when no earlier edit of the document is recorded.
	seen bool
}

// editAnalysisDelayFor returns how long the analysis of an edit waits for a newer edit.
//
// Takes uri (protocol.DocumentURI) which identifies the edited document.
// Takes gen (uint64) which is the content generation of the edit.
// Takes content ([]byte) which is the edited content.
// Takes previous (editGap) which is the gap since the document's previous edit.
//
// Returns time.Duration which is zero for an isolated cache hit, a cadence-based delay
// for a script-only burst, or the configured edit delay otherwise.
func (s *Server) editAnalysisDelayFor(ctx context.Context, uri protocol.DocumentURI, gen uint64, content []byte, previous editGap) time.Duration {
	if s.editAnalysisDelay <= 0 {
		return s.editAnalysisDelay
	}
	if previous.seen && previous.gap < s.editAnalysisDelay {
		if s.workspace.scriptOnlyEdit(uri, content) {
			return scriptBurstDelay(previous.gap, s.editAnalysisDelay)
		}
		return s.editAnalysisDelay
	}
	if !s.workspace.answerableFromCache(ctx, uri, content) {
		return s.editAnalysisDelay
	}
	s.workspace.finishScheduledEdit(uri, gen)
	return 0
}

// runDocumentAnalysisAfter analyses one document generation on the tracked background
// executor after an optional delay, skipping it when a newer generation arrives first.
//
// Takes uri (protocol.DocumentURI) which identifies the document to analyse.
// Takes operation (string) which names the originating request for logging.
// Takes gen (uint64) which is the content generation this analysis targets.
// Takes delay (time.Duration) which sets the wait before analysis. A nonpositive delay
// skips the wait.
// Takes after (func(ctx context.Context, document *document)) which receives the analysed
// document when set.
func (s *Server) runDocumentAnalysisAfter(uri protocol.DocumentURI, operation string, gen uint64, delay time.Duration, after func(ctx context.Context, document *document)) {
	s.goBackground(func(ctx context.Context) {
		s.analyseGenerationAfter(ctx, uri, operation, analysisRequest{generation: gen, forced: false}, delay, after)
	})
}

// analyseGenerationAfter analyses a document generation after the edit delay unless
// superseded. It waits up to the forced-analysis timeout for an earlier forced build.
//
// Takes uri (protocol.DocumentURI) which identifies the document to analyse.
// Takes operation (string) which names the originating request for logging.
// Takes request (analysisRequest) which is the content generation this analysis targets
// and whether the bounded edit wait forced it.
// Takes delay (time.Duration) which sets the wait before analysis. A nonpositive delay
// skips the wait.
// Takes after (func(ctx context.Context, document *document)) which receives the analysed
// document when set.
func (s *Server) analyseGenerationAfter(
	ctx context.Context,
	uri protocol.DocumentURI,
	operation string,
	request analysisRequest,
	delay time.Duration,
	after func(ctx context.Context, document *document),
) {
	ctx, l := logger_domain.From(ctx, log)

	if !s.waitForQuietEdits(ctx, uri, request.generation, delay) {
		return
	}

	if !s.awaitForcedAnalysis(ctx, uri) || s.workspace.currentGeneration(uri) > request.generation {
		return
	}

	if delay > 0 && s.joinInFlightAnalysis(ctx, uri, request.generation, after) {
		return
	}

	s.workspace.supersede(uri, request.generation)

	document, acquired, err := s.analyseWithinSlot(ctx, uri, request)
	if !acquired {
		return
	}

	if err != nil {
		l.Trace(ctx, "Analysis did not complete (superseded or cancelled, expected during rapid edits)",
			logger_domain.String(keyOperation, operation),
			logger_domain.String(keyURI, uri.Filename()),
			logger_domain.Error(err))
	} else if after != nil {
		after(ctx, document)
	}

	if pending := s.workspace.settleGeneration(uri, request.generation); pending != 0 {
		s.runDocumentAnalysisAfter(uri, operation+"(re-arm)", pending, 0, after)
	}
}

// waitForQuietEdits waits out the edit delay and releases the edit's schedule.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes gen (uint64) which is the generation waiting to be analysed.
// Takes delay (time.Duration) which sets the wait. A nonpositive delay skips the wait.
//
// Returns bool which is false when a newer generation superseded the wait or ctx ended.
func (s *Server) waitForQuietEdits(ctx context.Context, uri protocol.DocumentURI, gen uint64, delay time.Duration) bool {
	defer s.workspace.finishScheduledEdit(uri, gen)
	if delay <= 0 {
		return true
	}
	timer := s.clock.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C():
	case <-ctx.Done():
		return false
	}
	return s.workspace.currentGeneration(uri) <= gen
}

// awaitForcedAnalysis waits for a forced analysis to finish or for the maximum edit wait
// to expire. After that deadline, a later edit may supersede the stalled analysis.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
//
// Returns bool which is false when ctx ended first.
func (s *Server) awaitForcedAnalysis(ctx context.Context, uri protocol.DocumentURI) bool {
	done, running := s.workspace.forcedInFlight(uri)
	if !running {
		return true
	}
	timer := s.clock.NewTimer(max(s.maxEditAnalysisWait, 0))
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C():
		return true
	case <-ctx.Done():
		return false
	}
}

// joinInFlightAnalysis waits for an existing analysis of the same or a newer generation.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes gen (uint64) which is the edit's generation.
// Takes after (func(ctx context.Context, document *document)) which receives a clean
// document when set.
//
// Returns bool which is false when no such analysis was running, or when it ended without
// a result for the edit's still current generation, so the caller analyses it.
func (s *Server) joinInFlightAnalysis(ctx context.Context, uri protocol.DocumentURI, gen uint64, after func(ctx context.Context, document *document)) bool {
	done, running := s.workspace.inFlightAnalysis(uri, gen)
	if !running {
		return false
	}
	select {
	case <-done:
	case <-ctx.Done():
		return true
	}
	document := s.workspace.getCachedCleanDocument(ctx, uri)
	if document == nil {
		return s.workspace.currentGeneration(uri) > gen
	}
	if after != nil {
		after(ctx, document)
	}
	return true
}

// analyseWithinSlot runs the piko analysis for a generation while holding one analysis
// slot.
//
// Takes uri (protocol.DocumentURI) which identifies the document to analyse.
// Takes request (analysisRequest) which is the content generation this analysis targets.
//
// Returns *document which is the freshly analysed document.
// Returns bool which is false when the context was cancelled before a slot was acquired.
// Returns error when the analysis itself failed.
func (s *Server) analyseWithinSlot(ctx context.Context, uri protocol.DocumentURI, request analysisRequest) (*document, bool, error) {
	select {
	case s.analysisSemaphore <- struct{}{}:
		defer func() { <-s.analysisSemaphore }()
	case <-ctx.Done():
		return nil, false, context.Cause(ctx)
	}

	document, err := s.workspace.runAnalysisForGeneration(ctx, uri, request)
	return document, true, err
}

// releasePriorGoplsSession tears down any prior session before a re-Initialize.
//
// Concurrency: takes s.mu only to snapshot and re-arm the shutdown guard, releasing it
// before performing gopls I/O.
func (s *Server) releasePriorGoplsSession(ctx context.Context) {
	s.mu.Lock()
	cancel := s.serverCancel
	unsubscribe := s.goplsUnsubscribe
	hadPriorSession := s.serverCancel != nil || s.workspace != nil
	s.goplsUnsubscribe = nil
	priorBudget := s.memoryBudget
	s.memoryBudget = nil
	s.mu.Unlock()
	priorBudget.Close()

	if !hadPriorSession {
		return
	}
	if cancel != nil {
		cancel(errServerReinitialised)
	}
	if unsubscribe != nil {
		unsubscribe()
	}
	s.releaseGoplsOverlays(ctx)

	s.mu.Lock()
	s.teardownDone = nil
	s.mu.Unlock()
}

// teardownConnection stops the server and closes the workspace.
//
// The connection drops its schema buffers, gopls subscription and overlays.
//
// Concurrency: Shutdown blocks new work before releasing s.mu. The server waits up
// to shutdownGracePeriod for background work before closing the workspace.
func (s *Server) teardownConnection(ctx context.Context) {
	ctx, l := logger_domain.From(ctx, log)
	s.mu.Lock()
	s.shuttingDown = true
	s.docCache.withdrawWatchedCoverage(s.connectionID)
	if s.serverCancel != nil {
		l.Trace(ctx, "Cancelling server context")
		s.serverCancel(errServerShuttingDown)
	}
	workspace := s.workspace
	unsubscribe := s.goplsUnsubscribe
	s.goplsUnsubscribe = nil
	budget := s.memoryBudget
	s.memoryBudget = nil
	s.mu.Unlock()
	if s.schemas != nil {
		s.schemas.clear()
	}
	budget.Close()

	if unsubscribe != nil {
		unsubscribe()
	}
	s.releaseGoplsOverlays(ctx)

	done := make(chan struct{})
	go func() {
		defer goroutine.RecoverPanic(context.WithoutCancel(ctx), "lsp.shutdownWait")
		s.backgroundWg.Wait()
		close(done)
	}()

	clk := s.clock
	if clk == nil {
		clk = clock.RealClock()
	}

	select {
	case <-done:
		l.Trace(ctx, "All background goroutines stopped cleanly")
	case <-clk.NewTimer(shutdownGracePeriod).C():
		l.Warn(ctx, "Shutdown timed out waiting for background goroutines",
			logger_domain.String("gracePeriod", shutdownGracePeriod.String()))
	}

	if workspace != nil {
		if err := workspace.Close(context.WithoutCancel(ctx)); err != nil {
			l.Warn(ctx, "Workspace drain timed out during shutdown", logger_domain.Error(err))
		}
	}

	l.Trace(ctx, "LSP server shutdown complete")
}

// subscribeToGoplsLocked registers the new workspace for the shared gopls children's
// diagnostics and deaths. The caller holds mu.
func (s *Server) subscribeToGoplsLocked() {
	if s.goplsManager == nil {
		return
	}
	s.goplsConnectionID = s.goplsManager.NewConnectionID()
	s.goplsUnsubscribe = s.goplsManager.Subscribe(gopls_bridge.Subscriber{
		Diagnostics: s.workspace.handleGoplsDiagnostics,
		ChildDied:   s.workspace.onGoplsChildDeath,
	})
}

// isClosed reports whether the server's connection has ended.
//
// Returns bool which is true once Close has run.
//
// Concurrency: Takes mu to read the flag.
func (s *Server) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// maybeStartGopls warms a gopls child for the workspace root in the background when the
// Go-block bridge is enabled, so Go features are ready by the time the user navigates
// into a script block. It is a no-op when the bridge is off.
//
// Takes moduleRoot (string) which is the Go module root to warm a gopls child for.
//
// Must be called while holding s.mu (it reads serverCtx and tracks the spawn in
// backgroundWg without re-locking).
func (s *Server) maybeStartGopls(serverCtx context.Context, moduleRoot string) {
	if s.shuttingDown || moduleRoot == "" || !s.goplsBridgeEnabled || s.goplsManager == nil || !s.goplsManager.Enabled(serverCtx) {
		return
	}

	manager := s.goplsManager
	s.backgroundWg.Go(func() {
		defer goroutine.RecoverPanic(serverCtx, "lsp.maybeStartGopls")
		if _, err := manager.Acquire(serverCtx, moduleRoot); err != nil {
			return
		}
	})
}

// goBackground spawns a tracked background task that respects server shutdown, adding it
// to the WaitGroup so Shutdown waits for it to finish.
//
// Takes operation (func(context.Context)) which is the function to run. The function
// receives the server context, which will be cancelled during Shutdown.
//
// Concurrent use is safe. Spawns a goroutine that runs operation with the server context.
// The goroutine is tracked by backgroundWg so Shutdown waits for it to finish.
func (s *Server) goBackground(operation func(context.Context)) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.shuttingDown {
		return
	}

	ctx := s.serverCtx
	if ctx == nil {
		ctx = context.Background()
	}

	s.backgroundWg.Go(func() {
		defer goroutine.RecoverPanic(ctx, "lsp.goBackground")
		operation(ctx)
	})
}

// runBoundedAnalysis runs analysis on multiple URIs with limited concurrency. This stops
// resource exhaustion when many files change at once.
//
// Takes uris ([]protocol.DocumentURI) which specifies the files to analyse.
// Takes operationName (string) which describes the operation for logging.
func (s *Server) runBoundedAnalysis(ctx context.Context, uris []protocol.DocumentURI, operationName string) {
	ctx, l := logger_domain.From(ctx, log)

	if len(uris) == 0 {
		return
	}

	l.Debug(ctx, "Starting bounded analysis",
		logger_domain.String(keyOperation, operationName),
		logger_domain.Int("uris", len(uris)))

	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(maxConcurrentAnalysis)

	for _, uri := range uris {
		g.Go(func() error {
			defer goroutine.RecoverPanic(gCtx, "lsp.runBoundedAnalysis.worker")
			if gCtx.Err() != nil {
				return gCtx.Err()
			}
			_, err := s.workspace.RunAnalysisForURI(gCtx, uri)
			switch {
			case err == nil:
			case errors.Is(err, context.Canceled):
				l.Debug(ctx, "Analysis superseded or cancelled",
					logger_domain.Error(err),
					logger_domain.String(keyOperation, operationName),
					logger_domain.String(keyURI, uri.Filename()))
			default:
				l.Error(ctx, "Failed to run analysis",
					logger_domain.Error(err),
					logger_domain.String(keyOperation, operationName),
					logger_domain.String(keyURI, uri.Filename()))
			}
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		l.Debug(ctx, "Bounded analysis stopped",
			logger_domain.Error(err),
			logger_domain.String(keyOperation, operationName))
	} else {
		l.Debug(ctx, "Bounded analysis completed",
			logger_domain.String(keyOperation, operationName),
			logger_domain.Int("uris", len(uris)))
	}
}

// scheduleWatchedAnalysis coalesces watched-file re-analysis into a single drainer.
//
// It adds uris to a pending set and starts a single background drainer if one is not
// already running. A checkout or regenerate storm then produces one bounded analysis loop
// (re-running while fresh changes accumulate) instead of a background fan-out per
// notification, each with its own pool.
//
// Takes uris ([]protocol.DocumentURI) which are the watched files needing re-analysis.
//
// Safe for concurrent use; guarded by watchedMu.
func (s *Server) scheduleWatchedAnalysis(uris []protocol.DocumentURI) {
	if len(uris) == 0 {
		return
	}

	s.watchedMu.Lock()
	if s.watchedPending == nil {
		s.watchedPending = make(map[protocol.DocumentURI]struct{}, len(uris))
	}
	for _, uri := range uris {
		s.watchedPending[uri] = struct{}{}
	}
	if s.watchedRunning {
		s.watchedMu.Unlock()
		return
	}
	s.watchedRunning = true
	s.watchedMu.Unlock()

	s.goBackground(func(ctx context.Context) {
		for {
			s.watchedMu.Lock()
			if len(s.watchedPending) == 0 {
				s.watchedRunning = false
				s.watchedMu.Unlock()
				return
			}
			batch := make([]protocol.DocumentURI, 0, len(s.watchedPending))
			for uri := range s.watchedPending {
				batch = append(batch, uri)
			}
			clear(s.watchedPending)
			s.watchedMu.Unlock()

			s.runBoundedAnalysis(ctx, batch, "watched file change")
		}
	})
}

// openURIs filters uris to those the editor currently has open, so watched-file
// re-analysis never commits documents (and publishes diagnostics) for files the editor
// never opened and no DidClose will ever remove.
//
// Takes uris ([]protocol.DocumentURI) which are the candidate files to filter.
//
// Returns []protocol.DocumentURI which contains only the URIs the editor currently has
// open.
func (s *Server) openURIs(uris []protocol.DocumentURI) []protocol.DocumentURI {
	open := make([]protocol.DocumentURI, 0, len(uris))
	for _, uri := range uris {
		if _, isOpen := s.docCache.Get(uri); isOpen {
			open = append(open, uri)
		}
	}
	return open
}

// workspaceFolderPaths returns the absolute paths of the client's workspace folders, the
// directories its watched-file globs apply to.
//
// Takes params (*protocol.InitializeParams) which holds the workspace folders, or nil.
// Takes rootPath (string) which is the root used when the client names no folders.
//
// Returns []string which lists the folder paths.
func workspaceFolderPaths(params *protocol.InitializeParams, rootPath string) []string {
	var paths []string
	if params != nil {
		for _, folder := range params.WorkspaceFolders {
			if path, err := uriToPath(protocol.DocumentURI(folder.URI)); err == nil && path != "" {
				paths = append(paths, path)
			}
		}
	}
	if len(paths) == 0 && rootPath != "" {
		paths = append(paths, rootPath)
	}
	return paths
}

// extractRootURI gets the root URI from the given parameters. It prefers WorkspaceFolders
// over the older RootURI field.
//
// Takes params (*protocol.InitializeParams) which holds the workspace folders and root
// URI from the client.
//
// Returns protocol.DocumentURI which is the root URI of the workspace.
func (*Server) extractRootURI(params *protocol.InitializeParams) protocol.DocumentURI {
	if len(params.WorkspaceFolders) > 0 {
		return protocol.DocumentURI(params.WorkspaceFolders[0].URI)
	}
	return params.RootURI //nolint:staticcheck // fallback for older clients
}

// configureWorkspacePaths sets up the configuration with the workspace root path.
//
// Takes rootURI (protocol.DocumentURI) which specifies the workspace root as a URI to be
// converted to a file system path.
//
// Returns error when the URI cannot be converted to a valid path.
func (s *Server) configureWorkspacePaths(ctx context.Context, rootURI protocol.DocumentURI) error {
	ctx, l := logger_domain.From(ctx, log)

	rootPath, err := uriToPath(rootURI)
	if err != nil {
		return fmt.Errorf("converting root URI to path: %w", err)
	}

	l.Debug(ctx, "Workspace root path", logger_domain.String("path", rootPath))

	s.pathsConfig.BaseDir = &rootPath
	s.pathsConfig.ComponentsSourceDir = new("components")
	s.pathsConfig.PagesSourceDir = new("pages")
	s.pathsConfig.PartialsSourceDir = new("partials")
	s.pathsConfig.AssetsSourceDir = new("lib")

	s.ensureTypeDefinitionsIfNotExists(ctx, rootPath)

	l.Debug(ctx, "Configuration updated with workspace root")
	return nil
}

// ensureTypeDefinitionsIfNotExists writes TypeScript type definitions to dist/ts/ only if
// they do not already exist. This provides a way to set up IDE support before the dev
// server has been run.
//
// The dev server writes type definitions when it starts, so this only fills in the gap
// when the LSP is opened before the dev server.
//
// Takes rootPath (string) which is the project root directory containing the dist folder.
//
// Errors are logged but do not stop LSP startup.
func (*Server) ensureTypeDefinitionsIfNotExists(ctx context.Context, rootPath string) {
	_, l := logger_domain.From(ctx, log)

	typegenService := typegen_adapters.NewTypeDefinitionService()
	distTsDir := filepath.Join(rootPath, "dist", "ts")

	opts := typegen_domain.EnsureOptions{
		OnlyIfNotExists: true,
	}

	if err := typegenService.EnsureTypeDefinitionsWithOptions(ctx, distTsDir, opts); err != nil {
		l.Warn(ctx, "Failed to write TypeScript type definitions",
			logger_domain.Error(err),
			logger_domain.String("dist_ts_dir", distTsDir),
		)
		return
	}

	l.Internal(ctx, "TypeScript type definitions ensured for IDE (only if not present)")
}
