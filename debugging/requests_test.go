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

package debugging

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

func withRequestRing(ring *requestRing) Option {
	return func(c *config) {
		c.requests = func() *requestRing { return ring }
	}
}

func allowAllRequests(*http.Request) bool {
	return true
}

func TestCorrelationMiddlewareIgnoresUnmarkedRequests(t *testing.T) {
	ring := newRequestRing(4)
	handler := CorrelationMiddleware(http.NotFoundHandler(), withRequestRing(ring), WithCorrelationFilter(allowAllRequests))

	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/action", nil))

	assert.Empty(t, ring.snapshot().Entries)
}

func TestCorrelationMiddlewareRecordsMarkedRequestsUnderTheParentTrace(t *testing.T) {
	ring := newRequestRing(4)
	mockClock := newMockClock()
	traceID, err := trace.TraceIDFromHex("11111111111111111111111111111111")
	require.NoError(t, err)
	spanID, err := trace.SpanIDFromHex("2222222222222222")
	require.NoError(t, err)
	parent := trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled})
	handler := CorrelationMiddleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		assert.Equal(t, traceID, trace.SpanContextFromContext(r.Context()).TraceID())
		mockClock.Advance(5 * time.Millisecond)
	}), withRequestRing(ring), WithClock(mockClock), WithCorrelationFilter(allowAllRequests))

	request := httptest.NewRequestWithContext(trace.ContextWithSpanContext(t.Context(), parent), http.MethodGet, "http://example.test/action?secret=not-recorded", nil)
	request.Header.Set(CorrelationHeader, "session.3.42:7_a-b")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	log := ring.snapshot()
	require.Len(t, log.Entries, 1)
	entry := log.Entries[0]
	assert.Equal(t, "session.3.42:7_a-b", entry.Correlation)
	assert.Equal(t, traceID.String(), entry.TraceID)
	assert.Equal(t, "/action", entry.Path)
	assert.Equal(t, http.MethodGet, entry.Method)
	assert.Equal(t, (5 * time.Millisecond).Nanoseconds(), entry.DurationNS)
	assert.Equal(t, "session.3.42:7_a-b", recorder.Header().Get(CorrelationHeader))
	assert.Equal(t, traceID.String(), recorder.Header().Get(traceHeader))
}

func TestCorrelationMiddlewareRejectsUnsafeValues(t *testing.T) {
	ring := newRequestRing(4)
	handler := CorrelationMiddleware(http.NotFoundHandler(), withRequestRing(ring), WithCorrelationFilter(allowAllRequests))
	for _, value := range []string{strings.Repeat("a", maxCorrelationLength+1), "has space", "line\nbreak", "quote\"", "é"} {
		t.Run(value, func(t *testing.T) {
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/action", nil)
			request.Header.Set(CorrelationHeader, value)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			assert.Empty(t, recorder.Header().Get(CorrelationHeader))
		})
	}
	assert.Empty(t, ring.snapshot().Entries)
}

func TestCorrelationMiddlewareOnlyTrustsLoopbackPeersByDefault(t *testing.T) {
	testCases := []struct {
		remoteAddress string
		recorded      bool
	}{
		{remoteAddress: "127.0.0.1:4000", recorded: true},
		{remoteAddress: "[::1]:4000", recorded: true},
		{remoteAddress: "[::ffff:127.0.0.1]:4000", recorded: true},
		{remoteAddress: "192.0.2.10:4000", recorded: false},
		{remoteAddress: "not an address", recorded: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.remoteAddress, func(t *testing.T) {
			ring := newRequestRing(4)
			handler := CorrelationMiddleware(http.NotFoundHandler(), withRequestRing(ring))
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/action", nil)
			request.RemoteAddr = testCase.remoteAddress
			request.Header.Set(CorrelationHeader, "session.1")

			handler.ServeHTTP(httptest.NewRecorder(), request)

			assert.Equal(t, testCase.recorded, len(ring.snapshot().Entries) == 1)
		})
	}
}

func TestCorrelationMiddlewareCutsLongPathsOnARuneBoundary(t *testing.T) {
	ring := newRequestRing(4)
	handler := CorrelationMiddleware(http.NotFoundHandler(), withRequestRing(ring), WithCorrelationFilter(allowAllRequests))
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	request.URL.Path = "/" + strings.Repeat("é", maxRecordedPathBytes)
	request.Header.Set(CorrelationHeader, "session.1")

	handler.ServeHTTP(httptest.NewRecorder(), request)

	entries := ring.snapshot().Entries
	require.Len(t, entries, 1)
	assert.LessOrEqual(t, len(entries[0].Path), maxRecordedPathBytes)
	assert.True(t, strings.HasSuffix(entries[0].Path, "é"))
}

func TestRequestRingKeepsTheNewestEntriesInOrder(t *testing.T) {
	ring := newRequestRing(3)
	for _, correlation := range []string{"a", "b", "c", "d", "e"} {
		ring.add(RequestEvent{Correlation: correlation})
	}

	log := ring.snapshot()

	require.Len(t, log.Entries, 3)
	assert.Equal(t, []string{"c", "d", "e"}, []string{log.Entries[0].Correlation, log.Entries[1].Correlation, log.Entries[2].Correlation})
	assert.Equal(t, uint64(2), log.Dropped)
	assert.Equal(t, RequestLogSchema, log.Schema)
}

func TestNewRequestRingKeepsAtLeastOneEntry(t *testing.T) {
	ring := newRequestRing(0)
	ring.add(RequestEvent{Correlation: "a"})
	ring.add(RequestEvent{Correlation: "b"})

	log := ring.snapshot()

	require.Len(t, log.Entries, 1)
	assert.Equal(t, "b", log.Entries[0].Correlation)
}

func TestRequestSnapshotReadsTheProcessLog(t *testing.T) {
	log := RequestSnapshot()

	assert.Equal(t, RequestLogSchema, log.Schema)
	assert.NotNil(t, log.Entries)
}

func TestIsLoopbackRequestAcceptsAnAddressWithoutAPort(t *testing.T) {
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	request.RemoteAddr = "127.0.0.1"

	assert.True(t, isLoopbackRequest(request))
}
