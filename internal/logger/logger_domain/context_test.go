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

package logger_domain

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/testutil/allocbudget"
)

type recordedEntry struct {
	attrs   map[string]string
	message string
}

type recordingSink struct {
	entries []recordedEntry
	mu      sync.Mutex
}

func (*recordingSink) Enabled(context.Context, slog.Level) bool { return true }

func (s *recordingSink) Handle(_ context.Context, record slog.Record) error {
	flat := make(map[string]string, record.NumAttrs())
	record.Attrs(func(attribute slog.Attr) bool {
		flat[attribute.Key] = attribute.Value.String()
		return true
	})

	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, recordedEntry{attrs: flat, message: record.Message})

	return nil
}

func (s *recordingSink) WithAttrs([]slog.Attr) slog.Handler { return s }

func (s *recordingSink) WithGroup(string) slog.Handler { return s }

func (s *recordingSink) attrsFor(t *testing.T, message string) map[string]string {
	t.Helper()

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range s.entries {
		if entry.message == message {
			return entry.attrs
		}
	}
	require.Failf(t, "message not logged", "no record with message %q", message)

	return nil
}

type recordingSpan struct {
	noop.Span
	spanContext trace.SpanContext
}

func (*recordingSpan) IsRecording() bool { return true }

func (s *recordingSpan) SpanContext() trace.SpanContext { return s.spanContext }

func newRecordingLogger() (*Logger, *recordingSink) {
	sink := &recordingSink{}
	return New(slog.New(NewRequestContextHandler(sink)), "piko/context_test"), sink
}

func newRequest(clientIP string) (context.Context, *daemon_dto.PikoRequestCtx) {
	requestCarrier := daemon_dto.AcquirePikoRequestCtx()
	requestCarrier.ClientIP = clientIP
	return daemon_dto.WithPikoRequestCtx(context.Background(), requestCarrier), requestCarrier
}

func TestFrom_DetachedContextKeepsLoggingTheOriginalRequestAfterRelease(t *testing.T) {
	fallback, sink := newRecordingLogger()

	requestCtx, requestCarrier := newRequest("10.0.0.1")
	_, requestLogger := From(requestCtx, fallback)
	requestLogger.Info(requestCtx, "request handled")

	backgroundCtx := daemon_dto.DetachRequestContext(requestCtx)
	start := make(chan struct{})
	var waitGroup sync.WaitGroup
	waitGroup.Go(func() {
		<-start
		_, backgroundLogger := From(backgroundCtx, fallback)
		backgroundLogger.Error(backgroundCtx, "background persistence failed")
	})

	daemon_dto.ReleasePikoRequestCtx(requestCarrier)

	nextCtx, next := newRequest("192.168.9.9")
	defer daemon_dto.ReleasePikoRequestCtx(next)
	close(start)
	_, nextLogger := From(nextCtx, fallback)
	nextLogger.Info(nextCtx, "next request")
	waitGroup.Wait()

	assert.Equal(t, "10.0.0.1", sink.attrsFor(t, "request handled")["client_ip"])
	assert.Equal(t, "10.0.0.1", sink.attrsFor(t, "background persistence failed")["client_ip"],
		"background work must keep the tags of the request that started it")
	assert.Equal(t, "192.168.9.9", sink.attrsFor(t, "next request")["client_ip"])
}

func TestFrom_ConcurrentCallsShareOneRequestLogger(t *testing.T) {
	fallback, _ := newRecordingLogger()
	requestCtx, requestCarrier := newRequest("10.0.0.1")
	defer daemon_dto.ReleasePikoRequestCtx(requestCarrier)

	const callers = 8
	loggers := make([]*Logger, callers)
	var waitGroup sync.WaitGroup
	for caller := range callers {
		waitGroup.Go(func() {
			_, loggers[caller] = From(requestCtx, fallback)
		})
	}
	waitGroup.Wait()

	for caller, l := range loggers {
		assert.Same(t, requestCarrier.CachedLoggerValue(), l, "caller %d received a logger that was not cached", caller)
	}
}

func TestFrom_WithoutCarrierStoresTheFallbackOnTheContext(t *testing.T) {
	fallback, _ := newRecordingLogger()

	ctx, l := From(t.Context(), fallback)

	assert.Same(t, fallback, l)
	_, again := From(ctx, nil)
	assert.Same(t, fallback, again, "the stored logger wins over the fallback")
}

func TestMustFrom(t *testing.T) {
	fallback, sink := newRecordingLogger()

	testCases := []struct {
		build     func(t *testing.T) context.Context
		name      string
		wantPanic bool
	}{
		{
			name: "returns the logger cached on the carrier",
			build: func(t *testing.T) context.Context {
				t.Helper()
				ctx, requestCarrier := newRequest("10.0.0.1")
				t.Cleanup(func() { daemon_dto.ReleasePikoRequestCtx(requestCarrier) })
				_, _ = From(ctx, fallback)
				return ctx
			},
		},
		{
			name: "returns a context logger on a detached carrier",
			build: func(t *testing.T) context.Context {
				t.Helper()
				ctx, requestCarrier := newRequest("10.0.0.1")
				ctx = WithLogger(ctx, fallback)
				detached := daemon_dto.DetachRequestContext(ctx)
				daemon_dto.ReleasePikoRequestCtx(requestCarrier)
				return detached
			},
		},
		{
			name: "returns a context logger without a carrier",
			build: func(t *testing.T) context.Context {
				t.Helper()
				return WithLogger(t.Context(), fallback)
			},
		},
		{
			name: "panics without any logger",
			build: func(t *testing.T) context.Context {
				t.Helper()
				ctx, requestCarrier := newRequest("10.0.0.1")
				t.Cleanup(func() { daemon_dto.ReleasePikoRequestCtx(requestCarrier) })
				return ctx
			},
			wantPanic: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := testCase.build(t)
			if testCase.wantPanic {
				assert.Panics(t, func() { MustFrom(ctx) })
				return
			}

			l := MustFrom(ctx)
			require.NotNil(t, l)
			l.Info(ctx, testCase.name)
			if daemon_dto.PikoRequestCtxFromContext(ctx) != nil {
				assert.Equal(t, "10.0.0.1", sink.attrsFor(t, testCase.name)["client_ip"])
			}
		})
	}
}

func TestHasLogger(t *testing.T) {
	fallback, _ := newRecordingLogger()

	cachedCtx, cachedCarrier := newRequest("10.0.0.1")
	defer daemon_dto.ReleasePikoRequestCtx(cachedCarrier)
	_, _ = From(cachedCtx, fallback)

	emptyCtx, emptyCarrier := newRequest("10.0.0.2")
	defer daemon_dto.ReleasePikoRequestCtx(emptyCarrier)

	testCases := []struct {
		ctx  context.Context
		name string
		want bool
	}{
		{name: "logger cached on the carrier", ctx: cachedCtx, want: true},
		{name: "carrier without a logger", ctx: emptyCtx, want: false},
		{name: "context logger", ctx: WithLogger(t.Context(), fallback), want: true},
		{name: "no logger", ctx: t.Context(), want: false},
		{name: "a nil logger hides an outer one", ctx: WithLogger(WithLogger(t.Context(), fallback), nil), want: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, HasLogger(testCase.ctx))
		})
	}
}

func TestFrom_IgnoresAForeignValueCachedOnTheCarrier(t *testing.T) {
	fallback, _ := newRecordingLogger()
	requestCtx, requestCarrier := newRequest("10.0.0.1")
	defer daemon_dto.ReleasePikoRequestCtx(requestCarrier)
	requestCarrier.StoreCachedLogger("not a logger")

	_, l := From(requestCtx, fallback)

	require.NotNil(t, l)
	assert.False(t, HasLogger(requestCtx), "a foreign value is not a logger")
}

func TestFrom_LoggingBelowTheEnabledLevelAllocatesNothing(t *testing.T) {
	fallback := New(slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo})), "piko/context_test")
	requestCtx, requestCarrier := newRequest("10.0.0.1")
	defer daemon_dto.ReleasePikoRequestCtx(requestCarrier)
	ctx, plainLogger := From(t.Context(), fallback)
	_, requestLogger := From(requestCtx, fallback)
	page, kind := "pages/index.pk", "partial"

	testCases := []struct {
		log  func()
		name string
	}{
		{
			name: "trace with two string attributes",
			log:  func() { plainLogger.Trace(ctx, "rendering", String("page", page), String("kind", kind)) },
		},
		{
			name: "internal with int and bool attributes",
			log:  func() { plainLogger.Internal(ctx, "cached", Int("entries", len(page)), Bool("hit", kind == "")) },
		},
		{
			name: "debug with a duration attribute",
			log:  func() { plainLogger.Debug(ctx, "timed", Duration("elapsed", time.Second)) },
		},
		{
			name: "trace through the logger cached on a request",
			log:  func() { requestLogger.Trace(requestCtx, "rendering", String("page", page), String("kind", kind)) },
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			allocbudget.Assert(t, allocbudget.Budget{Allocs: 0}, testCase.log)
		})
	}
}

func newRecordingSpan(traceByte, spanByte byte) *recordingSpan {
	return &recordingSpan{
		Span: noop.Span{},
		spanContext: trace.NewSpanContext(trace.SpanContextConfig{
			TraceID:    trace.TraceID{traceByte},
			SpanID:     trace.SpanID{spanByte},
			TraceFlags: trace.FlagsSampled,
			TraceState: trace.TraceState{},
			Remote:     false,
		}),
	}
}

func TestFrom_RequestLogsCarryTheTraceAndSpanOfTheCallContext(t *testing.T) {
	sink := &recordingSink{}
	fallback := New(slog.New(NewOTelSlogHandler(NewRequestContextHandler(sink))), "piko/context_test")
	requestCtx, requestCarrier := newRequest("10.0.0.1")
	defer daemon_dto.ReleasePikoRequestCtx(requestCarrier)

	requestSpan := newRecordingSpan(1, 1)
	requestSpanCtx := trace.ContextWithSpan(requestCtx, requestSpan)
	childSpan := newRecordingSpan(1, 2)
	childCtx := trace.ContextWithSpan(requestSpanCtx, childSpan)
	otherRequestSpan := newRecordingSpan(3, 3)
	otherRequestCtx := trace.ContextWithSpan(requestCtx, otherRequestSpan)

	testCases := []struct {
		ctx  context.Context
		span *recordingSpan
		name string
	}{
		{name: "the request's span", ctx: requestSpanCtx, span: requestSpan},
		{name: "a child span of the request, through the logger cached for the request", ctx: childCtx, span: childSpan},
		{name: "another trace on the same carrier", ctx: otherRequestCtx, span: otherRequestSpan},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctx, l := From(testCase.ctx, fallback)
			l.Info(ctx, testCase.name)

			attrs := sink.attrsFor(t, testCase.name)
			assert.Equal(t, testCase.span.spanContext.TraceID().String(), attrs["trace_id"])
			assert.Equal(t, testCase.span.spanContext.SpanID().String(), attrs["span_id"])
			assert.Equal(t, "10.0.0.1", attrs["client_ip"])
		})
	}
}

func TestFrom_SpanLoggerWinsOverTheRequestLogger(t *testing.T) {
	var output bytes.Buffer
	fallback := New(slog.New(NewRequestContextHandler(slog.NewJSONHandler(&output, nil))), "piko/context_test")
	requestCtx, requestCarrier := newRequest("10.0.0.1")
	defer daemon_dto.ReleasePikoRequestCtx(requestCarrier)
	_, requestLogger := From(requestCtx, fallback)

	err := requestLogger.RunInSpan(requestCtx, "operation", func(spanCtx context.Context) error {
		_, l := From(spanCtx, fallback)
		l.Info(spanCtx, "inside span")
		MustFrom(spanCtx).Info(spanCtx, "inside span via MustFrom")
		return nil
	}, String("spanKey", "spanValue"))
	require.NoError(t, err)

	_, afterLogger := From(requestCtx, fallback)
	afterLogger.Info(requestCtx, "after span")

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	require.Len(t, lines, 3)
	for _, line := range lines[:2] {
		assert.Contains(t, line, `"spanKey":"spanValue"`)
		assert.Contains(t, line, `"client_ip":"10.0.0.1"`)
	}
	assert.NotContains(t, lines[2], "spanKey")
	assert.Same(t, requestLogger, afterLogger)
}

func TestFrom_DefaultContextLoggerConcurrentSafe(t *testing.T) {
	t.Parallel()

	var waitGroup sync.WaitGroup
	for range 16 {
		waitGroup.Go(func() {
			for range 50 {
				_, l := From(t.Context(), nil)
				assert.NotNil(t, l)
			}
		})
	}
	waitGroup.Wait()
}
