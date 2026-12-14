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
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"go.lsp.dev/jsonrpc2"
	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// requestPanicComponentPrefix prefixes the method name in the component reported for a
	// request handler that panicked.
	requestPanicComponentPrefix = "lsp.request."

	// DefaultMaxPendingMessages limits queued and running messages per connection when no
	// limit is configured.
	DefaultMaxPendingMessages = 1024

	// handlerDrainTimeout bounds how long a closing connection waits for its message
	// handlers to return before it tears the session down.
	handlerDrainTimeout = 10 * time.Second

	// turnReady means the previous message has released the next message.
	turnReady turnOutcome = 0

	// turnCancelled means the client cancelled the call before its turn came.
	turnCancelled turnOutcome = 1

	// turnConnectionClosed means the connection ended before the message's turn came.
	turnConnectionClosed turnOutcome = 2
)

var (
	// errTooManyPendingMessages reports that a connection has reached its pending message
	// limit.
	errTooManyPendingMessages = errors.New("lsp: too many messages waiting to be handled")

	// errConnectionClosed marks handlers cancelled when their connection closes.
	errConnectionClosed = errors.New("lsp: connection closed")
)

// turnOutcome identifies why a message stopped waiting for its turn.
type turnOutcome int

// orderedDispatcher starts a connection's messages in order and limits how many may be
// queued or running.
type orderedDispatcher struct {
	// handler handles each message and replies to it.
	handler jsonrpc2.Handler

	// attachRelease makes the release function available to the handler.
	//
	// Takes release (func()) which lets the next message start and may be called repeatedly.
	//
	// Returns context.Context which carries release.
	attachRelease func(ctx context.Context, release func()) context.Context

	// connectionDone closes when the connection stops reading messages.
	connectionDone <-chan struct{}

	// cancelHandlers cancels outstanding handlers when the connection ends.
	cancelHandlers context.CancelCauseFunc

	// previousDone signals when the last admitted message releases its successor. Only the
	// connection's read loop reads or replaces the channel.
	previousDone chan struct{}

	// pending holds one slot for every message waiting for its turn or running.
	pending chan struct{}

	// handlers tracks dispatched messages until their goroutines return.
	handlers activityTracker
}

// handle queues a message for ordered dispatch on its own goroutine.
//
// The connection's read loop must call handle serially. Each message waits for the
// previous handler to reply, release its successor or return. A call cancelled while
// waiting receives RequestCancelled immediately. Its successor still waits for the
// earlier handler.
//
// At the pending limit the connection fails, since dropping a notification would leave
// the client and server out of sync.
//
// Takes reply (jsonrpc2.Replier) which answers the message.
// Takes request (jsonrpc2.Request) which is the message to dispatch.
//
// Returns error which wraps errTooManyPendingMessages when the limit is reached.
func (d *orderedDispatcher) handle(ctx context.Context, reply jsonrpc2.Replier, request jsonrpc2.Request) error {
	select {
	case d.pending <- struct{}{}:
	default:
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Closing LSP connection: too many messages are waiting to be handled",
			logger_domain.Int("limit", cap(d.pending)),
			logger_domain.String("method", request.Method()))
		return fmt.Errorf("%w: limit %d", errTooManyPendingMessages, cap(d.pending))
	}

	waitForPrevious := d.previousDone
	done := make(chan struct{})
	d.previousDone = done
	release := sync.OnceFunc(func() { close(done) })
	d.handlers.Go(func() {
		defer func() { <-d.pending }()
		defer release()
		switch d.awaitTurn(ctx, waitForPrevious, request) {
		case turnReady:
			releasingReply := func(replyCtx context.Context, result any, replyErr error) error {
				release()
				return reply(replyCtx, result, replyErr)
			}
			_ = d.handler(d.attachRelease(ctx, release), releasingReply, request)
		case turnCancelled:
			_ = reply(ctx, nil, protocol.ErrRequestCancelled)
			select {
			case <-waitForPrevious:
			case <-d.connectionDone:
			}
		case turnConnectionClosed:
		}
	})
	return nil
}

// drain cancels the handlers of the ended connection and waits for them to return.
//
// Takes drainClock (clock.Clock) which times the deadline.
// Takes timeout (time.Duration) which bounds the wait.
//
// Returns bool which is true when every handler returned in time.
func (d *orderedDispatcher) drain(drainClock clock.Clock, timeout time.Duration) bool {
	d.cancelHandlers(errConnectionClosed)
	return d.handlers.wait(drainClock, timeout)
}

// awaitTurn waits for the preceding message to release request.
//
// A call can start if its turn is ready when cancellation is observed. A notification
// waits for its turn or for the connection to close.
//
// Takes waitForPrevious (chan struct{}) which closes when the previous message lets this
// one start.
// Takes request (jsonrpc2.Request) which is the waiting message.
//
// Returns turnOutcome which is turnReady, turnCancelled or turnConnectionClosed.
func (d *orderedDispatcher) awaitTurn(ctx context.Context, waitForPrevious chan struct{}, request jsonrpc2.Request) turnOutcome {
	if _, isCall := request.(*jsonrpc2.Call); !isCall {
		select {
		case <-waitForPrevious:
			return turnReady
		case <-d.connectionDone:
			return turnConnectionClosed
		}
	}
	select {
	case <-waitForPrevious:
		return turnReady
	case <-d.connectionDone:
		return turnConnectionClosed
	case <-ctx.Done():
		select {
		case <-waitForPrevious:
			return turnReady
		default:
			return turnCancelled
		}
	}
}

// serveProtocol starts serving the language server protocol for server over stream.
//
// Takes server (protocol.Server) which handles the decoded requests.
// Takes stream (jsonrpc2.Stream) which carries the framed JSON-RPC messages.
// Takes maxPending (int) which caps the messages waiting or running at once.
//
// Returns jsonrpc2.Conn which is the running connection.
// Returns protocol.Client which sends requests and notifications to the client.
// Returns *orderedDispatcher which drains the connection's handlers once it ends.
func serveProtocol(ctx context.Context, server protocol.Server, stream jsonrpc2.Stream, maxPending int) (jsonrpc2.Conn, protocol.Client, *orderedDispatcher) {
	conn := jsonrpc2.NewConn(stream)
	client := protocol.ClientDispatcher(conn, slog.Default().With("component", "client"))
	ctx = protocol.WithClient(ctx, client)
	handlerCtx, cancelHandlers := context.WithCancelCause(ctx)

	dispatcher := newOrderedDispatcher(jsonrpc2.ReplyHandler(
		recoverHandlerPanics(advertiseExtensionCapabilities(guardSchemaDocuments(protocol.ServerHandler(server, jsonrpc2.MethodNotFoundHandler))))),
		lsp_domain.WithOrderingRelease, conn.Done(), maxPending)
	dispatcher.cancelHandlers = cancelHandlers
	conn.Go(handlerCtx, protocol.CancelHandler(dispatcher.handle))

	return conn, client, dispatcher
}

// newOrderedDispatcher creates a dispatcher for one connection.
//
// Takes handler (jsonrpc2.Handler) which handles each message and replies to it.
// Takes attachRelease (func(ctx context.Context, release func()) context.Context) which
// makes the release function available to the handler.
// Takes connectionDone (<-chan struct{}) which closes when the connection stops reading.
// Takes maxPending (int) which caps queued and running messages. Nonpositive values
// select DefaultMaxPendingMessages.
//
// Returns *orderedDispatcher which handles the connection's messages in order.
func newOrderedDispatcher(
	handler jsonrpc2.Handler,
	attachRelease func(ctx context.Context, release func()) context.Context,
	connectionDone <-chan struct{},
	maxPending int,
) *orderedDispatcher {
	if maxPending <= 0 {
		maxPending = DefaultMaxPendingMessages
	}
	previousDone := make(chan struct{})
	close(previousDone)
	return &orderedDispatcher{
		handler:        handler,
		attachRelease:  attachRelease,
		connectionDone: connectionDone,
		cancelHandlers: func(error) {},
		previousDone:   previousDone,
		pending:        make(chan struct{}, maxPending),
		handlers:       activityTracker{idle: nil, running: 0, mu: sync.Mutex{}},
	}
}

// recoverHandlerPanics wraps a JSON-RPC handler so that a panic while handling one
// message is logged once with its stack and answered with a stack-free error instead of
// crashing the process.
//
// Takes handler (jsonrpc2.Handler) which handles each message.
//
// Returns jsonrpc2.Handler which recovers panics raised by handler.
func recoverHandlerPanics(handler jsonrpc2.Handler) jsonrpc2.Handler {
	return func(ctx context.Context, reply jsonrpc2.Replier, request jsonrpc2.Request) (err error) {
		var replied atomic.Bool
		trackedReply := func(replyCtx context.Context, result any, replyErr error) error {
			replied.Store(true)
			return reply(replyCtx, result, replyErr)
		}

		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			panicErr := goroutine.HandlePanicRecovery(ctx, requestPanicComponentPrefix+request.Method(), recovered)
			if replied.Load() {
				err = panicErr
				return
			}
			err = reply(ctx, nil, panicErr)
		}()

		return handler(ctx, trackedReply, request)
	}
}

// advertiseExtensionCapabilities wraps a JSON-RPC handler so the initialisation reply
// also advertises the LSP 3.17 capabilities the protocol library has no fields for (inlay
// hints and type hierarchy). Every other message passes through untouched.
//
// Takes handler (jsonrpc2.Handler) which handles each message.
//
// Returns jsonrpc2.Handler which decorates the initialisation reply produced by handler.
func advertiseExtensionCapabilities(handler jsonrpc2.Handler) jsonrpc2.Handler {
	return func(ctx context.Context, reply jsonrpc2.Replier, request jsonrpc2.Request) error {
		if request.Method() != protocol.MethodInitialize {
			return handler(ctx, reply, request)
		}
		return handler(ctx, extendInitialiseReply(reply), request)
	}
}

// extendInitialiseReply wraps the initialisation replier so a successful reply carries
// the extension capabilities.
//
// Takes reply (jsonrpc2.Replier) which sends the reply to the client.
//
// Returns jsonrpc2.Replier which sends the decorated reply.
func extendInitialiseReply(reply jsonrpc2.Replier) jsonrpc2.Replier {
	return func(ctx context.Context, result any, replyErr error) error {
		if replyErr != nil {
			return reply(ctx, result, replyErr)
		}
		initialiseResult, ok := result.(*protocol.InitializeResult)
		if !ok || initialiseResult == nil {
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "Initialisation reply has an unexpected type; extension capabilities are not advertised",
				logger_domain.String("type", fmt.Sprintf("%T", result)))
			return reply(ctx, result, nil)
		}
		return reply(ctx, lsp_domain.ExtendInitialiseResult(initialiseResult), nil)
	}
}
