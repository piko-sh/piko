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

package logger_state

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/logger/logger_domain"
)

type discardHandler struct{}

func (h *discardHandler) Enabled(_ context.Context, _ slog.Level) bool  { return false }
func (h *discardHandler) Handle(_ context.Context, _ slog.Record) error { return nil }
func (h *discardHandler) WithAttrs(_ []slog.Attr) slog.Handler          { return h }
func (h *discardHandler) WithGroup(_ string) slog.Handler               { return h }

type trackingCloser struct {
	closed bool
}

func (c *trackingCloser) Close() error {
	c.closed = true
	return nil
}

var (
	_ slog.Handler = (*discardHandler)(nil)
	_ io.Closer    = (*trackingCloser)(nil)
)

type wrappingRoundTripper struct {
	next http.RoundTripper
}

func (w wrappingRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return w.next.RoundTrip(request)
}

type receivedRecord struct {
	attrs   map[string]string
	message string
	level   slog.Level
}

type receivedRecords struct {
	records []receivedRecord
	mu      sync.Mutex
}

func (r *receivedRecords) add(record slog.Record, handlerAttrs []slog.Attr) {
	attrs := make(map[string]string, len(handlerAttrs)+record.NumAttrs())
	for _, attribute := range handlerAttrs {
		attrs[attribute.Key] = attribute.Value.String()
	}
	record.Attrs(func(attribute slog.Attr) bool {
		attrs[attribute.Key] = attribute.Value.String()
		return true
	})

	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, receivedRecord{attrs: attrs, message: record.Message, level: record.Level})
}

func (r *receivedRecords) messages() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	messages := make([]string, 0, len(r.records))
	for _, record := range r.records {
		messages = append(messages, record.message)
	}
	return messages
}

func (r *receivedRecords) find(t *testing.T, message string) receivedRecord {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, record := range r.records {
		if record.message == message {
			return record
		}
	}
	require.Failf(t, "record not received", "no record with message %q", message)
	return receivedRecord{}
}

type userHandler struct {
	received *receivedRecords
	attrs    []slog.Attr
	minimum  slog.Level
}

func (h *userHandler) Enabled(_ context.Context, level slog.Level) bool { return level >= h.minimum }

func (h *userHandler) Handle(_ context.Context, record slog.Record) error {
	h.received.add(record, h.attrs)
	return nil
}

func (h *userHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &userHandler{received: h.received, attrs: slices.Concat(h.attrs, attrs), minimum: h.minimum}
}

func (h *userHandler) WithGroup(string) slog.Handler { return h }

type observingWrapper struct {
	next     slog.Handler
	observed *receivedRecords
}

func (w *observingWrapper) Enabled(ctx context.Context, level slog.Level) bool {
	return w.next.Enabled(ctx, level)
}

func (w *observingWrapper) Handle(ctx context.Context, record slog.Record) error {
	w.observed.add(record, nil)
	return w.next.Handle(ctx, record)
}

func (w *observingWrapper) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &observingWrapper{next: w.next.WithAttrs(attrs), observed: w.observed}
}

func (w *observingWrapper) WithGroup(name string) slog.Handler {
	return &observingWrapper{next: w.next.WithGroup(name), observed: w.observed}
}

func resetTestState(t *testing.T) {
	t.Helper()
	ResetState()
}

func TestHasExplicitHandlers(t *testing.T) {
	t.Run("returns false after reset", func(t *testing.T) {
		resetTestState(t)

		assert.False(t, HasExplicitHandlers())
	})

	t.Run("returns true after adding handler", func(t *testing.T) {
		resetTestState(t)

		AddHandler(&discardHandler{}, nil)

		assert.True(t, HasExplicitHandlers())
	})

	t.Run("returns false after clear", func(t *testing.T) {
		resetTestState(t)

		AddHandler(&discardHandler{}, nil)
		ClearAllHandlers()

		assert.False(t, HasExplicitHandlers())
	})
}

func TestAddHandler(t *testing.T) {
	t.Run("adds handler without closer", func(t *testing.T) {
		resetTestState(t)

		AddHandler(&discardHandler{}, nil)

		assert.True(t, HasExplicitHandlers())
	})

	t.Run("adds handler with closer", func(t *testing.T) {
		resetTestState(t)

		closer := &trackingCloser{}
		AddHandler(&discardHandler{}, closer)

		assert.True(t, HasExplicitHandlers())

		shutdown := GetShutdownFunc()
		err := shutdown(context.Background())
		require.NoError(t, err)
		assert.True(t, closer.closed)
	})

	t.Run("replaces default handler", func(t *testing.T) {
		resetTestState(t)

		assert.False(t, HasExplicitHandlers())
		AddHandler(&discardHandler{}, nil)
		assert.True(t, HasExplicitHandlers())
	})
}

func TestAddWrapper(t *testing.T) {
	resetTestState(t)

	called := false
	AddWrapper(func(h slog.Handler) slog.Handler {
		called = true
		return h
	})

	assert.True(t, called)
}

func TestClearAllHandlers(t *testing.T) {
	t.Run("removes all handlers", func(t *testing.T) {
		resetTestState(t)

		AddHandler(&discardHandler{}, nil)
		AddHandler(&discardHandler{}, nil)
		assert.True(t, HasExplicitHandlers())

		ClearAllHandlers()

		assert.False(t, HasExplicitHandlers())
	})

	t.Run("closes active closers", func(t *testing.T) {
		resetTestState(t)

		closer := &trackingCloser{}
		AddHandler(&discardHandler{}, closer)

		ClearAllHandlers()

		assert.True(t, closer.closed)
	})
}

func TestResetState(t *testing.T) {
	t.Run("resets to default state", func(t *testing.T) {
		AddHandler(&discardHandler{}, nil)
		assert.True(t, HasExplicitHandlers())

		ResetState()

		assert.False(t, HasExplicitHandlers())
	})

	t.Run("closes existing closers", func(t *testing.T) {
		closer := &trackingCloser{}
		AddHandler(&discardHandler{}, closer)

		ResetState()

		assert.True(t, closer.closed)
	})
}

func TestAddShutdownHook(t *testing.T) {
	resetTestState(t)

	hookCalled := false
	AddShutdownHook(func(_ context.Context) error {
		hookCalled = true
		return nil
	})

	shutdown := GetShutdownFunc()
	err := shutdown(context.Background())
	require.NoError(t, err)
	assert.True(t, hookCalled)
}

func TestGetShutdownFunc(t *testing.T) {
	t.Run("executes shutdown hooks", func(t *testing.T) {
		resetTestState(t)

		var order []int
		AddShutdownHook(func(_ context.Context) error {
			order = append(order, 1)
			return nil
		})
		AddShutdownHook(func(_ context.Context) error {
			order = append(order, 2)
			return nil
		})

		shutdown := GetShutdownFunc()
		err := shutdown(context.Background())

		require.NoError(t, err)
		assert.Equal(t, []int{1, 2}, order)
	})

	t.Run("closes active closers", func(t *testing.T) {
		resetTestState(t)

		closer := &trackingCloser{}
		AddHandler(&discardHandler{}, closer)

		shutdown := GetShutdownFunc()
		err := shutdown(context.Background())

		require.NoError(t, err)
		assert.True(t, closer.closed)
	})
}

func TestGetSharedHTTPClient(t *testing.T) {
	client := GetSharedHTTPClient()

	require.NotNil(t, client)

	client2 := GetSharedHTTPClient()
	assert.Same(t, client, client2)
}

func TestGetSentryInitOnce(t *testing.T) {
	once := GetSentryInitOnce()
	require.NotNil(t, once)

	once2 := GetSentryInitOnce()
	assert.Same(t, once, once2)
}

func TestCloneBaseTransport(t *testing.T) {
	t.Parallel()

	proxyURL, err := url.Parse("http://proxy.example:3128")
	require.NoError(t, err)
	configured := &http.Transport{Proxy: http.ProxyURL(proxyURL), MaxIdleConns: 7}

	testCases := []struct {
		base          http.RoundTripper
		name          string
		wantSameProxy bool
	}{
		{name: "a plain transport is cloned with its settings", base: configured, wantSameProxy: true},
		{name: "a wrapped transport falls back to a fresh transport", base: wrappingRoundTripper{next: configured}, wantSameProxy: false},
		{name: "a nil transport falls back to a fresh transport", base: nil, wantSameProxy: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			transport := cloneBaseTransport(testCase.base)

			require.NotNil(t, transport)
			assert.NotSame(t, configured, transport, "the result must never alias the base transport")
			require.NotNil(t, transport.Proxy)
			request, requestErr := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://service.example/", nil)
			require.NoError(t, requestErr)
			proxy, proxyErr := transport.Proxy(request)
			require.NoError(t, proxyErr)
			if testCase.wantSameProxy {
				assert.Equal(t, proxyURL, proxy)
				assert.Equal(t, 7, transport.MaxIdleConns)
			}
		})
	}
}

func TestAddHandler_UserHandlerReceivesRecordsFromAContextLogger(t *testing.T) {
	resetTestState(t)
	t.Cleanup(ResetState)
	received := &receivedRecords{}
	AddHandler(&userHandler{received: received, minimum: slog.LevelInfo}, nil)

	ctx, l := logger_domain.From(context.Background(), logger_domain.GetLogger("piko/logger_state_test"))
	l.Trace(ctx, "trace is below the handler level", logger_domain.String("page", "index"))
	l.Debug(ctx, "debug is below the handler level")
	l.With(logger_domain.String("component", "checkout")).Info(ctx, "order placed",
		logger_domain.String("order", "A-1"), logger_domain.Int("items", 3))
	l.Warn(ctx, "stock low", logger_domain.Bool("reorder", true))

	assert.Equal(t, []string{"order placed", "stock low"}, received.messages())
	placed := received.find(t, "order placed")
	assert.Equal(t, slog.LevelInfo, placed.level)
	assert.Equal(t, "checkout", placed.attrs["component"])
	assert.Equal(t, "A-1", placed.attrs["order"])
	assert.Equal(t, "3", placed.attrs["items"])
	assert.Equal(t, "true", received.find(t, "stock low").attrs["reorder"])
}

func TestAddWrapper_WrapperSeesRecordsFromAContextLogger(t *testing.T) {
	resetTestState(t)
	t.Cleanup(ResetState)
	received := &receivedRecords{}
	observed := &receivedRecords{}
	AddHandler(&userHandler{received: received, minimum: slog.LevelInfo}, nil)
	AddWrapper(func(next slog.Handler) slog.Handler {
		return &observingWrapper{next: next, observed: observed}
	})

	ctx, l := logger_domain.From(context.Background(), logger_domain.GetLogger("piko/logger_state_test"))
	l.Debug(ctx, "debug is below the handler level")
	l.Info(ctx, "payment captured", logger_domain.String("provider", "stripe"))

	assert.Equal(t, []string{"payment captured"}, observed.messages())
	assert.Equal(t, "stripe", observed.find(t, "payment captured").attrs["provider"])
	assert.Equal(t, []string{"payment captured"}, received.messages())
}
