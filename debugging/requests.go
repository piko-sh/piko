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
	"context"
	"net"
	"net/http"
	"net/netip"
	"runtime/pprof"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"piko.sh/piko/internal/runeutil"
)

const (
	// CorrelationHeader is the request header that marks a browser request for
	// correlation, and the response header that echoes the accepted value.
	CorrelationHeader = "X-Piko-Debug-Correlation"

	// RequestLogSchema names the version of the RequestLog shape.
	RequestLogSchema = "piko.requests/1"

	// maxCorrelationLength is the longest correlation value accepted. It matches the
	// longest value the browser runtime sends.
	maxCorrelationLength = 256

	// maxRecordedPathBytes is the longest request path recorded, cut on a rune boundary.
	maxRecordedPathBytes = 256

	// requestRingCapacity is how many correlated requests are kept.
	requestRingCapacity = 1024

	// traceHeader is the response header that carries the trace ID of the request span.
	traceHeader = "X-Piko-Debug-Trace"

	// correlationAttribute is the span attribute and pprof label holding the value.
	correlationAttribute = "piko.debug.correlation"

	// requestClockNote explains how the recorded times relate to each other.
	requestClockNote = "server wall start plus monotonic duration; link entries by correlation, not by wall-clock equality"
)

var (
	// requestLogOnce guards allocating requestLog.
	requestLogOnce sync.Once

	// requestLog is the process-wide log of correlated requests; read it through
	// recordedRequests.
	requestLog *requestRing
)

// recordedRequests returns the process-wide log of correlated requests, allocated on
// first use: every binary that links piko links this package, and a server that never
// records a request must not pay for the ring at start-up. A sync.Once with a function
// that captures nothing allocates nothing at package initialisation, unlike
// sync.OnceValue, which allocates its state when the variable is initialised.
//
// Returns *requestRing which is the log.
func recordedRequests() *requestRing {
	requestLogOnce.Do(func() { requestLog = newRequestRing(requestRingCapacity) })
	return requestLog
}

// RequestEvent links one correlated browser request to its server span. It holds no
// payload or query string.
type RequestEvent struct {
	// Started is when the server began handling the request.
	Started time.Time `json:"started"`

	// Correlation is the value of the correlation header.
	Correlation string `json:"correlation"`

	// TraceID is the trace of the request span; omitted when tracing is off.
	TraceID string `json:"trace_id,omitzero"`

	// SpanID is the request span; omitted when tracing is off.
	SpanID string `json:"span_id,omitzero"`

	// Method is the HTTP method.
	Method string `json:"method"`

	// Path is the request path, cut to a bounded length.
	Path string `json:"path"`

	// DurationNS is how long the request took, in nanoseconds.
	DurationNS int64 `json:"duration_ns"`
}

// RequestLog is a copy of the correlated request log.
type RequestLog struct {
	// Schema names the version of this shape.
	Schema string `json:"schema"`

	// Clock explains how the recorded times relate to each other.
	Clock string `json:"clock"`

	// Entries are the recorded requests, oldest first.
	Entries []RequestEvent `json:"entries"`

	// Dropped counts the requests pushed out of the full log.
	Dropped uint64 `json:"dropped"`
}

// requestRing is a fixed-size circular log of correlated requests.
type requestRing struct {
	// entries holds the slots; its length never changes.
	entries []RequestEvent

	// dropped counts the entries overwritten.
	dropped uint64

	// next is the slot the next entry is written to.
	next int

	// count is the number of slots in use.
	count int

	// mu guards every field.
	mu sync.Mutex
}

// add records an entry, overwriting the oldest when the log is full.
//
// Takes event (RequestEvent) which is recorded.
func (r *requestRing) add(event RequestEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.count == len(r.entries) {
		r.dropped++
	} else {
		r.count++
	}
	r.entries[r.next] = event
	r.next = (r.next + 1) % len(r.entries)
}

// snapshot copies the log, oldest entry first.
//
// Returns RequestLog which is independent of the ring.
func (r *requestRing) snapshot() RequestLog {
	r.mu.Lock()
	defer r.mu.Unlock()
	entries := make([]RequestEvent, 0, r.count)
	oldest := (r.next - r.count + len(r.entries)) % len(r.entries)
	for offset := range r.count {
		entries = append(entries, r.entries[(oldest+offset)%len(r.entries)])
	}
	return RequestLog{
		Schema:  RequestLogSchema,
		Clock:   requestClockNote,
		Entries: entries,
		Dropped: r.dropped,
	}
}

// RequestSnapshot returns a copy of the process-wide correlated request log.
//
// Returns RequestLog which holds the entries, oldest first.
func RequestSnapshot() RequestLog {
	return recordedRequests().snapshot()
}

// CorrelationMiddleware links browser requests that carry the correlation header to a
// child span, a pprof label and an entry in the request log.
//
// Only requests accepted by the correlation filter are linked; by default that is
// requests from a loopback address (see WithCorrelationFilter). The header value must be
// 1 to 256 characters from A-Z, a-z, 0-9 and "._:-"; any other value is ignored. Any
// existing trace context stays the parent.
//
// Takes next (http.Handler) which serves the request.
// Takes opts (...Option) which set the correlation filter and clock.
//
// Returns http.Handler which wraps next.
func CorrelationMiddleware(next http.Handler, opts ...Option) http.Handler {
	c := newConfig(opts)
	tracer := otel.Tracer("piko.debugging")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		correlation := r.Header.Get(CorrelationHeader)
		if !validCorrelation(correlation) || !c.correlationFilter(r) {
			next.ServeHTTP(w, r)
			return
		}

		started := c.clock.Now()
		ctx, span := tracer.Start(r.Context(), "piko.debug.request",
			trace.WithAttributes(attribute.String(correlationAttribute, correlation)))
		defer span.End()

		event := RequestEvent{
			Started:     started,
			Correlation: correlation,
			TraceID:     "",
			SpanID:      "",
			Method:      r.Method,
			Path:        runeutil.TruncateBytes(r.URL.Path, maxRecordedPathBytes),
			DurationNS:  0,
		}
		if spanContext := span.SpanContext(); spanContext.IsValid() {
			event.TraceID = spanContext.TraceID().String()
			event.SpanID = spanContext.SpanID().String()
			w.Header().Set(traceHeader, event.TraceID)
		}
		w.Header().Set(CorrelationHeader, correlation)
		defer func() {
			event.DurationNS = c.clock.Now().Sub(started).Nanoseconds()
			c.requests().add(event)
		}()

		pprof.Do(ctx, pprof.Labels(correlationAttribute, correlation), func(labelled context.Context) {
			next.ServeHTTP(w, r.WithContext(labelled))
		})
	})
}

// newRequestRing returns an empty log with the given capacity.
//
// Takes capacity (int) which is the number of entries kept.
//
// Returns *requestRing which is ready for use.
func newRequestRing(capacity int) *requestRing {
	return &requestRing{
		entries: make([]RequestEvent, max(capacity, 1)),
		dropped: 0,
		next:    0,
		count:   0,
		mu:      sync.Mutex{},
	}
}

// validCorrelation reports whether a correlation value is short and uses only safe
// characters.
//
// Takes value (string) which is the header value.
//
// Returns bool which is true when the value may be recorded.
func validCorrelation(value string) bool {
	if value == "" || len(value) > maxCorrelationLength {
		return false
	}
	for index := range len(value) {
		if !correlationCharacter(value[index]) {
			return false
		}
	}
	return true
}

// correlationCharacter reports whether a byte may appear in a correlation value.
//
// Takes character (byte) which is checked.
//
// Returns bool which is true for A-Z, a-z, 0-9 and "._:-".
func correlationCharacter(character byte) bool {
	switch {
	case character >= 'a' && character <= 'z',
		character >= 'A' && character <= 'Z',
		character >= '0' && character <= '9':
		return true
	default:
		return character == '.' || character == '_' || character == ':' || character == '-'
	}
}

// isLoopbackRequest reports whether a request came from a loopback address.
//
// Takes r (*http.Request) which is checked.
//
// Returns bool which is true for a loopback peer.
func isLoopbackRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	address, err := netip.ParseAddr(host)
	return err == nil && address.Unmap().IsLoopback()
}
