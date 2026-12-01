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
	"net"
	"testing"
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.lsp.dev/jsonrpc2"
	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/piko/wdk/goroutine"
)

var (
	errReplyFailed = errors.New("reply failed")
)

type panickingProtocolServer struct {
	protocol.Server
}

func (panickingProtocolServer) Hover(context.Context, *protocol.HoverParams) (*protocol.Hover, error) {
	panic("hover exploded")
}

func (panickingProtocolServer) Shutdown(context.Context) error {
	return nil
}

type initialisingProtocolServer struct {
	protocol.Server
}

func (initialisingProtocolServer) Initialize(context.Context, *protocol.InitializeParams) (*protocol.InitializeResult, error) {
	return &protocol.InitializeResult{
		Capabilities: protocol.ServerCapabilities{HoverProvider: true},
		ServerInfo:   &protocol.ServerInfo{Name: "pikopls", Version: "9.9.9"},
	}, nil
}

func (initialisingProtocolServer) Shutdown(context.Context) error {
	return nil
}

type releaseKey struct{}

type orderedRecorder struct {
	replies chan string
	handled chan string
	gates   map[string]chan struct{}
}

func TestRecoverHandlerPanics(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		handler     jsonrpc2.Handler
		wantErr     error
		name        string
		wantReplies int
		replyPanic  bool
		returnPanic bool
	}{
		{
			name: "a panic before replying is sent as the reply",
			handler: func(context.Context, jsonrpc2.Replier, jsonrpc2.Request) error {
				panic("boom")
			},
			wantReplies: 1,
			replyPanic:  true,
		},
		{
			name: "a panic after replying is returned without a second reply",
			handler: func(ctx context.Context, reply jsonrpc2.Replier, _ jsonrpc2.Request) error {
				_ = reply(ctx, "partial", nil)
				panic("boom")
			},
			wantReplies: 1,
			returnPanic: true,
		},
		{
			name: "a handler error passes through unchanged",
			handler: func(ctx context.Context, reply jsonrpc2.Replier, _ jsonrpc2.Request) error {
				_ = reply(ctx, nil, nil)
				return errReplyFailed
			},
			wantReplies: 1,
			wantErr:     errReplyFailed,
		},
		{
			name: "a successful handler returns nil",
			handler: func(ctx context.Context, reply jsonrpc2.Replier, _ jsonrpc2.Request) error {
				return reply(ctx, "ok", nil)
			},
			wantReplies: 1,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			request, err := jsonrpc2.NewCall(jsonrpc2.NewNumberID(1), protocol.MethodTextDocumentHover, nil)
			require.NoError(t, err)
			var replyErrors []error
			reply := func(_ context.Context, _ any, replyErr error) error {
				replyErrors = append(replyErrors, replyErr)
				return nil
			}

			err = recoverHandlerPanics(testCase.handler)(t.Context(), reply, request)

			require.Len(t, replyErrors, testCase.wantReplies)
			switch {
			case testCase.replyPanic:
				require.NoError(t, err)
				requirePanicError(t, replyErrors[0])
			case testCase.returnPanic:
				requirePanicError(t, err)
			default:
				assert.Equal(t, testCase.wantErr, err)
			}
		})
	}
}

func TestServeProtocolAnswersPanickingRequestsWithErrors(t *testing.T) {
	t.Parallel()

	serverEnd, clientEnd := net.Pipe()
	serverConn, _, _ := serveProtocol(t.Context(), panickingProtocolServer{}, jsonrpc2.NewStream(serverEnd), DefaultMaxPendingMessages)
	clientConn := jsonrpc2.NewConn(jsonrpc2.NewStream(clientEnd))
	clientConn.Go(t.Context(), jsonrpc2.MethodNotFoundHandler)
	t.Cleanup(func() {
		_ = clientConn.Close()
		_ = serverConn.Close()
		<-clientConn.Done()
		<-serverConn.Done()
	})

	params := &protocol.HoverParams{}
	params.TextDocument.URI = "untitled:Untitled-1"

	for _, method := range []string{protocol.MethodTextDocumentHover, protocol.MethodTextDocumentDefinition} {
		var result any
		_, err := clientConn.Call(t.Context(), method, params, &result)

		require.Error(t, err, "%s is answered with an error", method)
		assert.Contains(t, err.Error(), "panic in "+requestPanicComponentPrefix+method)
	}

	select {
	case <-serverConn.Done():
		t.Fatal("the connection must stay open after a handler panics")
	default:
	}
}

func requirePanicError(t *testing.T, err error) {
	t.Helper()

	panicErr, ok := errors.AsType[*goroutine.PanicError](err)
	require.True(t, ok, "the panic is reported as a PanicError")
	assert.Equal(t, requestPanicComponentPrefix+protocol.MethodTextDocumentHover, panicErr.Component)
	assert.Equal(t, "boom", panicErr.Value)
	assert.NotContains(t, err.Error(), "goroutine ", "the error carries no stack trace")
}

func TestServeProtocolAdvertisesExtensionCapabilitiesOnInitialise(t *testing.T) {
	t.Parallel()

	serverEnd, clientEnd := net.Pipe()
	serverConn, _, _ := serveProtocol(t.Context(), initialisingProtocolServer{}, jsonrpc2.NewStream(serverEnd), DefaultMaxPendingMessages)
	clientConn := jsonrpc2.NewConn(jsonrpc2.NewStream(clientEnd))
	clientConn.Go(t.Context(), jsonrpc2.MethodNotFoundHandler)
	t.Cleanup(func() {
		_ = clientConn.Close()
		_ = serverConn.Close()
		<-clientConn.Done()
		<-serverConn.Done()
	})

	var result struct {
		Capabilities map[string]any      `json:"capabilities"`
		ServerInfo   protocol.ServerInfo `json:"serverInfo"`
	}
	_, err := clientConn.Call(t.Context(), protocol.MethodInitialize, &protocol.InitializeParams{}, &result)
	require.NoError(t, err)

	assert.Equal(t, true, result.Capabilities["hoverProvider"])
	assert.Equal(t, true, result.Capabilities["inlayHintProvider"])
	assert.Equal(t, true, result.Capabilities["typeHierarchyProvider"])
	assert.Equal(t, "9.9.9", result.ServerInfo.Version)
}

func TestAdvertiseExtensionCapabilities(t *testing.T) {
	t.Parallel()

	initialiseResult := &protocol.InitializeResult{}
	testCases := []struct {
		result      any
		replyErr    error
		name        string
		method      string
		wantWrapped bool
	}{
		{name: "initialisation replies are decorated", method: protocol.MethodInitialize, result: initialiseResult, wantWrapped: true},
		{name: "initialisation errors pass through", method: protocol.MethodInitialize, result: nil, replyErr: errReplyFailed},
		{name: "other methods pass through", method: protocol.MethodTextDocumentHover, result: "hover"},
		{name: "unexpected initialisation results pass through", method: protocol.MethodInitialize, result: "unexpected"},
		{name: "nil initialisation results pass through", method: protocol.MethodInitialize, result: (*protocol.InitializeResult)(nil)},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			request, err := jsonrpc2.NewCall(jsonrpc2.NewNumberID(1), testCase.method, nil)
			require.NoError(t, err)

			var replied any
			var repliedErr error
			reply := func(_ context.Context, result any, replyErr error) error {
				replied = result
				repliedErr = replyErr
				return nil
			}
			handler := func(ctx context.Context, innerReply jsonrpc2.Replier, _ jsonrpc2.Request) error {
				return innerReply(ctx, testCase.result, testCase.replyErr)
			}

			require.NoError(t, advertiseExtensionCapabilities(handler)(t.Context(), reply, request))

			assert.Equal(t, testCase.replyErr, repliedErr)
			if testCase.wantWrapped {
				extended, ok := replied.(*lsp_domain.ExtendedInitialiseResult)
				require.True(t, ok, "the initialisation result is replaced by the extended form")
				assert.NotNil(t, extended)
				return
			}
			assert.Equal(t, testCase.result, replied)
		})
	}
}

type orderingProtocolServer struct {
	protocol.Server
	started           chan struct{}
	changed           chan struct{}
	completionUnblock chan struct{}
	order             chan string
}

func (s *orderingProtocolServer) Completion(ctx context.Context, _ *protocol.CompletionParams) (*protocol.CompletionList, error) {
	close(s.started)
	select {
	case <-s.completionUnblock:
	case <-ctx.Done():
	}
	s.order <- "completion"
	return &protocol.CompletionList{}, nil
}

func (s *orderingProtocolServer) DidChange(context.Context, *protocol.DidChangeTextDocumentParams) error {
	s.order <- "didChange"
	close(s.changed)
	return nil
}

func (*orderingProtocolServer) Shutdown(context.Context) error {
	return nil
}

func startOrderingConnection(t *testing.T, server *orderingProtocolServer) jsonrpc2.Conn {
	t.Helper()
	serverEnd, clientEnd := net.Pipe()
	serverConn, _, _ := serveProtocol(t.Context(), server, jsonrpc2.NewStream(serverEnd), DefaultMaxPendingMessages)
	clientConn := jsonrpc2.NewConn(jsonrpc2.NewStream(clientEnd))
	clientConn.Go(t.Context(), jsonrpc2.MethodNotFoundHandler)
	t.Cleanup(func() {
		_ = clientConn.Close()
		_ = serverConn.Close()
		<-clientConn.Done()
		<-serverConn.Done()
	})
	return clientConn
}

func TestServeProtocolKeepsMessagesInOrderWithoutARelease(t *testing.T) {
	t.Parallel()

	server := &orderingProtocolServer{
		started:           make(chan struct{}),
		changed:           make(chan struct{}),
		completionUnblock: make(chan struct{}),
		order:             make(chan string, 2),
	}
	clientConn := startOrderingConnection(t, server)
	completionDone := make(chan error, 1)
	go func() {
		var result any
		params := &protocol.CompletionParams{}
		params.TextDocument.URI = "file:///page.pk"
		_, err := clientConn.Call(context.WithoutCancel(t.Context()), protocol.MethodTextDocumentCompletion, params, &result)
		completionDone <- err
	}()
	<-server.started
	change := &protocol.DidChangeTextDocumentParams{}
	change.TextDocument.URI = "file:///page.pk"
	require.NoError(t, clientConn.Notify(t.Context(), protocol.MethodTextDocumentDidChange, change))
	close(server.completionUnblock)

	require.NoError(t, <-completionDone)
	<-server.changed
	assert.Equal(t, "completion", <-server.order)
	assert.Equal(t, "didChange", <-server.order)
}

func newOrderedRecorder(gated ...string) *orderedRecorder {
	recorder := &orderedRecorder{
		replies: make(chan string, 8),
		handled: make(chan string, 8),
		gates:   make(map[string]chan struct{}, len(gated)),
	}
	for _, method := range gated {
		recorder.gates[method] = make(chan struct{})
	}
	return recorder
}

func (r *orderedRecorder) handler(ctx context.Context, reply jsonrpc2.Replier, request jsonrpc2.Request) error {
	r.handled <- request.Method()
	if gate, gated := r.gates[request.Method()]; gated {
		if release, ok := ctx.Value(releaseKey{}).(func()); ok && request.Method() == "release/first" {
			release()
		}
		<-gate
	}
	return reply(ctx, request.Method(), nil)
}

func (r *orderedRecorder) reply(method string) jsonrpc2.Replier {
	return func(_ context.Context, _ any, err error) error {
		if errors.Is(err, protocol.ErrRequestCancelled) {
			r.replies <- method + ":cancelled"
			return nil
		}
		r.replies <- method
		return nil
	}
}

func attachTestRelease(ctx context.Context, release func()) context.Context {
	return context.WithValue(ctx, releaseKey{}, release)
}

func mustCall(t *testing.T, id int32, method string) jsonrpc2.Request {
	t.Helper()
	call, err := jsonrpc2.NewCall(jsonrpc2.NewNumberID(id), method, nil)
	require.NoError(t, err)
	return call
}

func mustNotify(t *testing.T, method string) jsonrpc2.Request {
	t.Helper()
	notification, err := jsonrpc2.NewNotification(method, nil)
	require.NoError(t, err)
	return notification
}

func TestOrderedHandler_ARequestThatReleasesLetsTheNextMessageRun(t *testing.T) {
	recorder := newOrderedRecorder("release/first")
	handler := newOrderedDispatcher(recorder.handler, attachTestRelease, nil, DefaultMaxPendingMessages).handle

	require.NoError(t, handler(t.Context(), recorder.reply("release/first"), mustCall(t, 1, "release/first")))
	require.NoError(t, handler(t.Context(), recorder.reply("textDocument/didChange"), mustNotify(t, "textDocument/didChange")))

	assert.Equal(t, "release/first", <-recorder.handled)
	assert.Equal(t, "textDocument/didChange", <-recorder.handled, "the edit runs while the released request still waits")
	assert.Equal(t, "textDocument/didChange", <-recorder.replies)
	close(recorder.gates["release/first"])
	assert.Equal(t, "release/first", <-recorder.replies)
}

func TestOrderedHandler_AQueuedRequestCancelledWhileWaitingIsAnsweredAtOnce(t *testing.T) {
	recorder := newOrderedRecorder("slow/first")
	handler := newOrderedDispatcher(recorder.handler, attachTestRelease, nil, DefaultMaxPendingMessages).handle
	cancelledCtx, cancel := context.WithCancelCause(t.Context())

	require.NoError(t, handler(t.Context(), recorder.reply("slow/first"), mustCall(t, 1, "slow/first")))
	assert.Equal(t, "slow/first", <-recorder.handled)
	require.NoError(t, handler(cancelledCtx, recorder.reply("queued/second"), mustCall(t, 2, "queued/second")))
	require.NoError(t, handler(t.Context(), recorder.reply("textDocument/didChange"), mustNotify(t, "textDocument/didChange")))
	cancel(errors.New("client cancelled the request"))

	assert.Equal(t, "queued/second:cancelled", <-recorder.replies, "the cancelled request does not wait for its turn to be answered")
	select {
	case method := <-recorder.handled:
		t.Fatalf("%s ran before the request ahead of it replied", method)
	default:
	}
	close(recorder.gates["slow/first"])

	assert.Equal(t, "slow/first", <-recorder.replies)
	assert.Equal(t, "textDocument/didChange", <-recorder.handled, "the chain stays in order: the edit runs after the first request")
	assert.Equal(t, "textDocument/didChange", <-recorder.replies)
}

func TestOrderedHandler_ANotificationAlwaysWaitsItsTurn(t *testing.T) {
	recorder := newOrderedRecorder("slow/first")
	handler := newOrderedDispatcher(recorder.handler, attachTestRelease, nil, DefaultMaxPendingMessages).handle
	cancelledCtx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("connection closing"))

	require.NoError(t, handler(t.Context(), recorder.reply("slow/first"), mustCall(t, 1, "slow/first")))
	assert.Equal(t, "slow/first", <-recorder.handled)
	require.NoError(t, handler(cancelledCtx, recorder.reply("textDocument/didChange"), mustNotify(t, "textDocument/didChange")))
	close(recorder.gates["slow/first"])

	assert.Equal(t, "slow/first", <-recorder.replies)
	assert.Equal(t, "textDocument/didChange", <-recorder.handled, "an edit is never skipped")
}

func TestOrderedDispatcher_FailsTheConnectionWhenTooManyMessagesArePending(t *testing.T) {
	recorder := newOrderedRecorder("slow/first")
	dispatcher := newOrderedDispatcher(recorder.handler, attachTestRelease, nil, 1)

	require.NoError(t, dispatcher.handle(t.Context(), recorder.reply("slow/first"), mustCall(t, 1, "slow/first")))
	assert.Equal(t, "slow/first", <-recorder.handled)

	err := dispatcher.handle(t.Context(), recorder.reply("textDocument/didChange"), mustNotify(t, "textDocument/didChange"))
	require.ErrorIs(t, err, errTooManyPendingMessages)

	close(recorder.gates["slow/first"])
	assert.Equal(t, "slow/first", <-recorder.replies)
	require.True(t, dispatcher.handlers.wait(clock.RealClock(), testTrackerTimeout))
	require.NoError(t, dispatcher.handle(t.Context(), recorder.reply("textDocument/didChange"), mustNotify(t, "textDocument/didChange")),
		"a freed slot accepts the next message")
	assert.Equal(t, "textDocument/didChange", <-recorder.handled)
	assert.Equal(t, "textDocument/didChange", <-recorder.replies)
	require.True(t, dispatcher.drain(clock.RealClock(), testTrackerTimeout))
}

func TestOrderedDispatcher_AMessageWaitingWhenTheConnectionEndsNeverRuns(t *testing.T) {
	recorder := newOrderedRecorder("slow/first")
	connectionDone := make(chan struct{})
	dispatcher := newOrderedDispatcher(recorder.handler, attachTestRelease, connectionDone, DefaultMaxPendingMessages)

	require.NoError(t, dispatcher.handle(t.Context(), recorder.reply("slow/first"), mustCall(t, 1, "slow/first")))
	assert.Equal(t, "slow/first", <-recorder.handled)
	require.NoError(t, dispatcher.handle(t.Context(), recorder.reply("textDocument/didChange"), mustNotify(t, "textDocument/didChange")))

	close(connectionDone)
	require.Eventually(t, func() bool {
		dispatcher.handlers.mu.Lock()
		defer dispatcher.handlers.mu.Unlock()
		return dispatcher.handlers.running == 1
	}, testTimerSetupWait, time.Millisecond, "the waiting notification returns without its turn")

	close(recorder.gates["slow/first"])
	assert.Equal(t, "slow/first", <-recorder.replies)
	require.True(t, dispatcher.drain(clock.RealClock(), testTrackerTimeout))
	assert.Empty(t, recorder.handled, "the notification never ran")
}

func TestOrderedDispatcher_DrainCancelsTheHandlers(t *testing.T) {
	started := make(chan struct{})
	handler := func(ctx context.Context, reply jsonrpc2.Replier, _ jsonrpc2.Request) error {
		close(started)
		<-ctx.Done()
		return reply(ctx, nil, context.Cause(ctx))
	}
	handlerCtx, cancelHandlers := context.WithCancelCause(t.Context())
	dispatcher := newOrderedDispatcher(handler, attachTestRelease, nil, DefaultMaxPendingMessages)
	dispatcher.cancelHandlers = cancelHandlers
	replies := make(chan error, 1)

	require.NoError(t, dispatcher.handle(handlerCtx, func(_ context.Context, _ any, err error) error {
		replies <- err
		return nil
	}, mustCall(t, 1, "slow/first")))
	<-started

	require.True(t, dispatcher.drain(clock.RealClock(), testTrackerTimeout))
	assert.ErrorIs(t, <-replies, errConnectionClosed)
}
