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

package lsp_adapters

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	protocol "github.com/politepixels/golang-language-server"
	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	// lspLogFilePermissions is the file permission for LSP log files.
	lspLogFilePermissions = 0660
)

// stdioAdapter is a driving adapter for the LSP hexagon.
//
// It implements lsp_domain.LSPServerPort to connect the core LSP domain logic to an
// external communication channel provided as an io.ReadWriteCloser (typically
// stdin/stdout).
//
// It is also the composition root. It receives pre-built dependencies and uses them to
// instantiate the lsp_domain.Server. It then drives the domain by connecting it to the
// JSON-RPC stream.
type stdioAdapter struct {
	// sandboxFactory creates sandboxes for filesystem access. When nil, a sandbox scoped to
	// the protocol log directory is used as a fallback.
	sandboxFactory safedisk.Factory

	// clock times the drain of the session's message handlers.
	clock clock.Clock

	// protocolLogPath is the file that receives the JSON-RPC protocol log; empty disables
	// protocol logging.
	protocolLogPath string

	// session supplies the services and settings for the stdio session.
	session SessionDependencies
}

var (
	_ lsp_domain.LSPServerPort = (*stdioAdapter)(nil)
)

// lspLogResources holds the log file and sandbox used by the LSP server.
type lspLogResources struct {
	// logFile is the file handle for writing LSP protocol debug logs.
	logFile safedisk.FileHandle

	// sandbox is the isolated file system for LSP logging; nil means no sandbox.
	sandbox safedisk.Sandbox
}

// close releases all log resources held by the LSP logger.
func (r *lspLogResources) close() {
	if r == nil {
		return
	}
	if r.logFile != nil {
		_ = r.logFile.Close()
	}
	if r.sandbox != nil {
		_ = r.sandbox.Close()
	}
}

// Run serves a language server session until the editor disconnects or the context is
// cancelled.
//
// Takes stream (io.ReadWriteCloser) which carries the JSON-RPC messages.
//
// Returns error when the connection fails, or nil on EOF.
func (a *stdioAdapter) Run(ctx context.Context, stream io.ReadWriteCloser) error {
	ctx, l := logger_domain.From(ctx, log)

	logRes := setupLogFile(ctx, a.protocolLogPath, nil, a.sandboxFactory)
	defer logRes.close()

	if a.session.GoplsManager != nil {
		defer func() { _ = a.session.GoplsManager.Close(context.WithoutCancel(ctx)) }()
	}

	rpcStream := newBoundedStream(stream, a.session.messageLimit())
	loggingStream := rpcStream
	if logRes != nil && logRes.logFile != nil {
		loggingStream = protocol.LoggingStream(rpcStream, logRes.logFile)
	}

	pikoServer := newSessionServer(&a.session)
	defer closeSessionServer(ctx, pikoServer)

	conn, client, dispatcher := serveProtocol(ctx, pikoServer, loggingStream, a.session.pendingLimit())
	pikoServer.SetClient(client)
	pikoServer.SetConn(conn)

	l.Debug(ctx, "Piko LSP server is running over stdio. Waiting for connection to close.")
	select {
	case <-conn.Done():
	case <-ctx.Done():
		_ = conn.Close()
	}
	drainSessionHandlers(ctx, dispatcher, a.clock)

	if err := conn.Err(); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("serving the editor over stdio: %w", err)
	}
	return nil
}

// StdioAdapterDependencies holds the dependencies for creating a stdio driving adapter.
type StdioAdapterDependencies struct {
	// ProtocolLogPath is the file that receives the JSON-RPC protocol log. Empty disables
	// protocol logging, which is the default so nothing is written unless file logging is
	// enabled.
	ProtocolLogPath string

	// Session supplies the services and settings for the stdio session.
	Session SessionDependencies
}

// NewStdioAdapter creates a language server for a stdio connection.
//
// Takes dependencies (StdioAdapterDependencies) which supplies the session settings and
// services.
//
// Returns lsp_domain.LSPServerPort which serves JSON-RPC over stdio.
// Returns error when a required session dependency is missing or a limit is invalid.
func NewStdioAdapter(dependencies StdioAdapterDependencies) (lsp_domain.LSPServerPort, error) {
	if err := dependencies.Session.validate(); err != nil {
		return nil, fmt.Errorf("NewStdioAdapter: %w", err)
	}
	return &stdioAdapter{
		sandboxFactory:  nil,
		clock:           clock.RealClock(),
		protocolLogPath: dependencies.ProtocolLogPath,
		session:         dependencies.Session,
	}, nil
}

// setupLogFile creates the log file and sandbox for LSP protocol logging.
//
// Takes logPath (string) which is the protocol log file path. When empty, protocol
// logging is disabled and nil is returned without touching the filesystem.
// Takes injectedSandbox (safedisk.Sandbox) which is an optional sandbox for testing. When
// nil, a sandbox is created for the directory containing logPath.
// Takes factory (safedisk.Factory) which creates sandboxes for filesystem access. When
// nil, a real sandbox scoped to the log directory is created directly, so the protocol
// log writer is still confined and never falls back to unsandboxed access.
//
// Returns *lspLogResources which holds the log file and sandbox handles, or nil if
// protocol logging is disabled or the log file could not be created. The LSP server will
// continue without protocol logging in that case.
func setupLogFile(ctx context.Context, logPath string, injectedSandbox safedisk.Sandbox, factory safedisk.Factory) *lspLogResources {
	if logPath == "" {
		return nil
	}

	_, l := logger_domain.From(ctx, log)

	logDirectory := filepath.Dir(logPath)

	sandbox := injectedSandbox
	sandboxOwned := false
	if sandbox == nil {
		created, err := openLogSandbox(logDirectory, factory)
		if err != nil {
			l.Warn(ctx, "LSP protocol logging disabled: could not create sandbox for log directory",
				logger_domain.String("directory", logDirectory),
				logger_domain.Error(err))
			return nil
		}
		sandbox = created
		sandboxOwned = true
	}

	logFile, err := sandbox.OpenFile(filepath.Base(logPath), os.O_CREATE|os.O_RDWR|os.O_APPEND, lspLogFilePermissions)
	if err != nil {
		if sandboxOwned {
			err = errors.Join(err, sandbox.Close())
		}
		l.Warn(ctx, "LSP protocol logging disabled: could not open log file",
			logger_domain.String("path", logPath),
			logger_domain.Error(err))
		return nil
	}

	if !sandboxOwned {
		return &lspLogResources{logFile: logFile, sandbox: nil}
	}
	return &lspLogResources{logFile: logFile, sandbox: sandbox}
}

// openLogSandbox opens a read-write sandbox rooted at the protocol log directory.
//
// Takes logDirectory (string) which is the directory that holds the protocol log.
// Takes factory (safedisk.Factory) which creates the sandbox, or nil to create a real
// sandbox directly.
//
// Returns safedisk.Sandbox which is scoped to logDirectory.
// Returns error when the sandbox cannot be created.
func openLogSandbox(logDirectory string, factory safedisk.Factory) (safedisk.Sandbox, error) {
	if factory != nil {
		sandbox, err := factory.Create("lsp-log", logDirectory, safedisk.ModeReadWrite)
		if err != nil {
			return nil, fmt.Errorf("creating log sandbox from factory: %w", err)
		}
		return sandbox, nil
	}
	sandbox, err := safedisk.NewSandbox(logDirectory, safedisk.ModeReadWrite)
	if err != nil {
		return nil, fmt.Errorf("creating log sandbox: %w", err)
	}
	return sandbox, nil
}
