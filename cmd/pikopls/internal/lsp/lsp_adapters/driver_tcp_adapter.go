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
	"net"
	"sync"
	"time"

	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// defaultLSPConnectionWriteTimeout bounds a single write to an editor. A wedged editor
	// that stops reading must not block the server (and, for the shared gopls child, must
	// not stall diagnostics fan-out to co-tenant connections); the write fails after this
	// deadline and the connection is torn down.
	defaultLSPConnectionWriteTimeout = 15 * time.Second

	// DefaultMaxConcurrentLSPConnections caps concurrent in-flight LSP connections handled
	// by the TCP adapter when no explicit cap is configured. Excess connections are accepted
	// and immediately closed so a hostile peer cannot exhaust file descriptors or
	// goroutines.
	DefaultMaxConcurrentLSPConnections = 64

	// defaultLSPConnectionInactivityTimeout is how long the TCP adapter waits without
	// incoming data before closing a connection. Each read restarts the idle window.
	defaultLSPConnectionInactivityTimeout = 30 * time.Minute

	// shutdownDrainTimeout caps how long Run waits for in-flight handler goroutines to
	// finish after the listener returns. Keeps the shutdown path bounded if a misbehaving
	// peer wedges a handler.
	shutdownDrainTimeout = 30 * time.Second

	// minAcceptBackoff and maxAcceptBackoff bound the exponential backoff applied after a
	// transient listener Accept error (e.g. fd exhaustion), so the accept loop throttles
	// instead of spinning until descriptors free up.
	minAcceptBackoff = 5 * time.Millisecond

	// maxAcceptBackoff is the upper bound on the exponential accept backoff delay.
	maxAcceptBackoff = 1 * time.Second

	// attributeKeyRemoteAddr is the structured-log attribute key for the remote address of
	// an accepted TCP connection.
	attributeKeyRemoteAddr = "remoteAddr"
)

// tcpAdapter listens on a TCP socket and creates a new LSP server for each client
// connection. It implements LSPServerPort.
type tcpAdapter struct {
	// connectionSemaphore caps concurrent in-flight handler goroutines. Its capacity is the
	// configured connection cap, which is always at least one; the nil checks in the slot
	// helpers only guard a zero-value adapter.
	connectionSemaphore chan struct{}

	// listen opens the listener.
	listen func(network, address string) (net.Listener, error)

	// clock times the shutdown drains.
	clock clock.Clock

	// addr is the TCP address to listen on (e.g. "localhost:8080").
	addr string

	// handlers tracks TCP connections still being served.
	handlers activityTracker

	// session supplies the services and settings shared by TCP sessions.
	session SessionDependencies

	// connectionInactivityTimeout is the idle window applied as a read deadline that is
	// refreshed before every read.
	connectionInactivityTimeout time.Duration
}

var (
	_ lsp_domain.LSPServerPort = (*tcpAdapter)(nil)
)

// TCPAdapterDependencies holds the dependencies for creating a TCP adapter.
type TCPAdapterDependencies struct {
	// Listen opens the TCP listener and defaults to net.Listen when nil.
	Listen func(network, address string) (net.Listener, error)

	// Addr is the TCP address to listen on (e.g. "localhost:8080").
	Addr string

	// Session supplies the services and settings shared by TCP sessions.
	Session SessionDependencies

	// MaxConcurrentConnections caps concurrent handler goroutines. Zero or negative falls
	// back to DefaultMaxConcurrentLSPConnections; pass a very large value to effectively
	// disable the cap.
	MaxConcurrentConnections int

	// ConnectionInactivityTimeout is the idle window after which a silent connection is
	// closed; the read deadline is refreshed before every read. Zero or negative falls back
	// to defaultLSPConnectionInactivityTimeout.
	ConnectionInactivityTimeout time.Duration
}

// Run serves TCP clients until cancellation or listener closure.
//
// Each admitted connection runs in its own goroutine. On shutdown Run waits up to
// shutdownDrainTimeout for those connections to finish.
//
// Returns error when the TCP listener cannot be created.
func (a *tcpAdapter) Run(ctx context.Context, _ io.ReadWriteCloser) error {
	ctx, l := logger_domain.From(ctx, log)

	l.Debug(ctx, "Starting Piko LSP TCP server", logger_domain.String("address", a.addr))
	listener, err := a.listen("tcp", a.addr)
	if err != nil {
		return fmt.Errorf("listening on TCP address %s: %w", a.addr, err)
	}

	stopClosingListener := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stopClosingListener()

	var acceptBackoff time.Duration
	for {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			if ctx.Err() != nil {
				l.Debug(ctx, "LSP TCP listener stopped",
					logger_domain.String("cause", context.Cause(ctx).Error()))
				break
			}
			if errors.Is(acceptErr, net.ErrClosed) {
				l.Debug(ctx, "LSP TCP listener closed", logger_domain.Error(acceptErr))
				break
			}
			acceptBackoff = backoffOnAcceptError(ctx, acceptErr, acceptBackoff)
			continue
		}
		acceptBackoff = 0

		if !a.acquireConnectionSlot() {
			l.Warn(ctx, "Rejecting LSP TCP connection: concurrent-connection cap reached",
				logger_domain.String(attributeKeyRemoteAddr, conn.RemoteAddr().String()))
			_ = conn.Close()
			continue
		}

		a.handlers.Go(func() {
			defer a.releaseConnectionSlot()
			defer goroutine.RecoverPanic(ctx, "lsp.tcpAdapter.handleConnection")
			a.handleConnection(ctx, conn)
		})
	}

	a.drainHandlers(ctx)
	if a.session.GoplsManager != nil {
		_ = a.session.GoplsManager.Close(context.WithoutCancel(ctx))
	}
	return nil
}

// backoffOnAcceptError sleeps for an exponentially increasing, capped delay after a
// transient listener Accept error.
//
// The delay throttles the accept loop instead of spinning (e.g. under fd exhaustion)
// until descriptors free up, and returns immediately when ctx is cancelled so shutdown is
// not delayed. Mirrors net/http's Server.Serve.
//
// Takes acceptErr (error) which is the transient Accept error that triggered the backoff.
// Takes current (time.Duration) which is the previous backoff delay, doubled and capped
// to derive the next one.
//
// Returns time.Duration which is the next backoff delay.
func backoffOnAcceptError(ctx context.Context, acceptErr error, current time.Duration) time.Duration {
	ctx, l := logger_domain.From(ctx, log)
	next := minAcceptBackoff
	if current != 0 {
		next = min(current*2, maxAcceptBackoff)
	}
	l.Debug(ctx, "Error accepting LSP TCP connection; backing off",
		logger_domain.Error(acceptErr),
		logger_domain.String("retryIn", next.String()))
	timer := time.NewTimer(next)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
	return next
}

// acquireConnectionSlot reserves a semaphore slot for a new handler goroutine.
//
// Returns bool which is true when a slot was reserved, false when the cap is reached and
// the connection should be rejected.
func (a *tcpAdapter) acquireConnectionSlot() bool {
	if a.connectionSemaphore == nil {
		return true
	}
	select {
	case a.connectionSemaphore <- struct{}{}:
		return true
	default:
		return false
	}
}

// releaseConnectionSlot returns a previously reserved semaphore slot.
func (a *tcpAdapter) releaseConnectionSlot() {
	if a.connectionSemaphore == nil {
		return
	}
	<-a.connectionSemaphore
}

// drainHandlers waits up to shutdownDrainTimeout for TCP handlers to finish and logs a
// warning on timeout.
func (a *tcpAdapter) drainHandlers(ctx context.Context) {
	_, l := logger_domain.From(ctx, log)

	if !a.handlers.wait(a.clock, shutdownDrainTimeout) {
		l.Warn(ctx, "LSP TCP handlers did not drain within timeout",
			logger_domain.String("timeout", shutdownDrainTimeout.String()))
		return
	}
	l.Debug(ctx, "LSP TCP handlers drained")
}

// handleConnection serves one TCP client with a fresh inactivity deadline for each read.
//
// The stream rejects oversized bodies before allocation.
//
// Takes conn (net.Conn) which is the TCP connection to handle.
func (a *tcpAdapter) handleConnection(ctx context.Context, conn net.Conn) {
	ctx, l := logger_domain.From(ctx, log)

	remoteAddr := conn.RemoteAddr().String()
	l.Debug(ctx, "LSP client connected", logger_domain.String(attributeKeyRemoteAddr, remoteAddr))
	defer func() { _ = conn.Close() }()

	idleBounded := &readDeadlineConn{Conn: conn, timeout: a.connectionInactivityTimeout}
	deadlined := &writeDeadlineConn{Conn: idleBounded, timeout: defaultLSPConnectionWriteTimeout}
	stream := newBoundedStream(deadlined, a.session.messageLimit())
	pikoServer := newSessionServer(&a.session)

	defer closeSessionServer(ctx, pikoServer)

	jsonrpcConn, client, dispatcher := serveProtocol(ctx, pikoServer, stream, a.session.pendingLimit())
	pikoServer.SetClient(client)
	pikoServer.SetConn(jsonrpcConn)

	l.Debug(ctx, "Handling LSP connection; waiting for close",
		logger_domain.String(attributeKeyRemoteAddr, remoteAddr))
	select {
	case <-jsonrpcConn.Done():
	case <-ctx.Done():
		_ = jsonrpcConn.Close()
		<-jsonrpcConn.Done()
	}

	logConnectionClose(ctx, remoteAddr, jsonrpcConn.Err())
	drainSessionHandlers(ctx, dispatcher, a.clock)
}

// logConnectionClose logs why a TCP client disconnected and warns separately about
// oversized messages.
//
// Takes remoteAddr (string) which is the remote address of the disconnected client.
// Takes connErr (error) which is the connection's terminal error, if any.
func logConnectionClose(ctx context.Context, remoteAddr string, connErr error) {
	_, l := logger_domain.From(ctx, log)
	switch {
	case errors.Is(connErr, errMessageTooLarge):
		l.Warn(ctx, "LSP client disconnected: message exceeded the size limit",
			logger_domain.String(attributeKeyRemoteAddr, remoteAddr), logger_domain.Error(connErr))
	case connErr != nil:
		l.Debug(ctx, "LSP client disconnected", logger_domain.String(attributeKeyRemoteAddr, remoteAddr), logger_domain.Error(connErr))
	default:
		l.Debug(ctx, "LSP client disconnected", logger_domain.String(attributeKeyRemoteAddr, remoteAddr))
	}
}

// NewTCPAdapter configures the TCP language server.
//
// Nonpositive connection count and inactivity limits use their defaults.
//
// Takes dependencies (TCPAdapterDependencies) which supplies the language services,
// listener address and connection limits.
//
// Returns lsp_domain.LSPServerPort which is the configured adapter ready for use.
// Returns error when a required session dependency is missing or a limit is invalid.
func NewTCPAdapter(dependencies TCPAdapterDependencies) (lsp_domain.LSPServerPort, error) {
	if err := dependencies.Session.validate(); err != nil {
		return nil, fmt.Errorf("NewTCPAdapter: %w", err)
	}

	maxConnections := dependencies.MaxConcurrentConnections
	if maxConnections <= 0 {
		maxConnections = DefaultMaxConcurrentLSPConnections
	}

	inactivity := dependencies.ConnectionInactivityTimeout
	if inactivity <= 0 {
		inactivity = defaultLSPConnectionInactivityTimeout
	}

	listen := dependencies.Listen
	if listen == nil {
		listen = net.Listen
	}

	return &tcpAdapter{
		listen:                      listen,
		addr:                        dependencies.Addr,
		clock:                       clock.RealClock(),
		session:                     dependencies.Session,
		connectionInactivityTimeout: inactivity,
		connectionSemaphore:         make(chan struct{}, maxConnections),
		handlers:                    activityTracker{idle: nil, running: 0, mu: sync.Mutex{}},
	}, nil
}

// readDeadlineConn refreshes the read deadline before every read so the connection is
// closed only after it has been idle for the whole timeout, not a fixed time after it was
// accepted.
type readDeadlineConn struct {
	net.Conn

	// timeout is the idle window applied before each read; non-positive disables it.
	timeout time.Duration
}

// writeDeadlineConn applies a per-write deadline to an editor connection so a client that
// stops reading cannot block the server. On timeout the write returns an error, jsonrpc2
// surfaces it, and the connection is torn down.
type writeDeadlineConn struct {
	net.Conn

	// timeout bounds how long a single write to the editor may block.
	timeout time.Duration
}

// Write sets the write deadline before delegating, bounding how long a single write to a
// wedged editor can block.
//
// Takes p ([]byte) which is the bytes to write.
//
// Returns int which is the number of bytes written.
// Returns error which is the inner Write error.
func (c *writeDeadlineConn) Write(p []byte) (int, error) {
	if c.timeout > 0 {
		_ = c.SetWriteDeadline(time.Now().Add(c.timeout))
	}
	return c.Conn.Write(p)
}

// Read refreshes the read deadline before delegating, so the inactivity window restarts
// on every read rather than expiring a fixed time after the connection was accepted.
//
// Takes p ([]byte) which receives the read bytes.
//
// Returns int which is the number of bytes read.
// Returns error which is the deadline error or the inner Read error.
func (c *readDeadlineConn) Read(p []byte) (int, error) {
	if c.timeout > 0 {
		if err := c.SetReadDeadline(time.Now().Add(c.timeout)); err != nil {
			return 0, fmt.Errorf("refreshing LSP TCP read deadline: %w", err)
		}
	}
	return c.Conn.Read(p)
}
