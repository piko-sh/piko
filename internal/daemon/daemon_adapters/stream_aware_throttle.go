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

package daemon_adapters

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"piko.sh/piko/internal/daemon/daemon_dto"
)

const (
	// defaultThrottleBacklogTimeout bounds how long a request waits for a slot before it is
	// shed. It matches the value the previous middleware used, so behaviour under load is
	// unchanged.
	defaultThrottleBacklogTimeout = 60 * time.Second

	// throttleBacklogMultiplier sets the admitted queue cap as a multiple of the active
	// request limit.
	throttleBacklogMultiplier = 2

	// headerContentTypeKey is the canonical map key for the Content-Type response header.
	headerContentTypeKey = "Content-Type"
)

// throttleState tracks admitted requests and active concurrency slots using lock-free
// atomic counters on the fast path, falling back to a wakeup channel only when all slots
// are full.
type throttleState struct {
	// wakeup signals waiting requests when an active slot becomes free.
	wakeup chan struct{}

	// limit is the maximum number of concurrently executing requests.
	limit int64

	// backlogLimit is the maximum number of requests allowed to run or wait at once.
	backlogLimit int64

	// queued counts requests currently running or waiting in the backlog.
	queued atomic.Int64

	// inFlight counts requests currently holding an execution slot.
	inFlight atomic.Int64

	// waiters counts requests blocked until an execution slot becomes available.
	waiters atomic.Int64
}

// tryEnterBacklog admits one request into the backlog if space remains.
//
// Returns bool which reports whether the request claimed a backlog place.
func (s *throttleState) tryEnterBacklog() bool {
	for {
		current := s.queued.Load()
		if current >= s.backlogLimit {
			return false
		}
		if s.queued.CompareAndSwap(current, current+1) {
			return true
		}
	}
}

// leaveBacklog removes one request from the backlog count.
func (s *throttleState) leaveBacklog() {
	s.queued.Add(-1)
}

// tryAcquireSlot takes an execution slot without blocking when capacity is available.
//
// Returns bool which reports whether the request acquired a slot.
func (s *throttleState) tryAcquireSlot() bool {
	for {
		current := s.inFlight.Load()
		if current >= s.limit {
			return false
		}
		if s.inFlight.CompareAndSwap(current, current+1) {
			return true
		}
	}
}

// releaseSlot frees an execution slot and signals a waiter when contention is active.
func (s *throttleState) releaseSlot() {
	s.inFlight.Add(-1)
	s.notifyWaiter()
}

// notifyWaiter performs a non-blocking wakeup send if any goroutine is waiting for a
// slot.
func (s *throttleState) notifyWaiter() {
	if s.waiters.Load() > 0 {
		select {
		case s.wakeup <- struct{}{}:
		default:
		}
	}
}

// tryAcquireAndChainWakeup acquires a slot and nudges wakeup if additional capacity and
// waiters remain.
//
// Returns bool which reports whether the request acquired a slot.
func (s *throttleState) tryAcquireAndChainWakeup() bool {
	if !s.tryAcquireSlot() {
		return false
	}
	if s.inFlight.Load() < s.limit {
		s.notifyWaiter()
	}
	return true
}

// awaitSlot acquires an execution slot, waiting up to backlogTimeout when saturated.
//
// Takes writer (http.ResponseWriter) which receives the response.
// Takes request (*http.Request) which supplies the incoming HTTP request.
// Takes backlogTimeout (time.Duration) which limits how long a request may wait.
//
// Returns bool which reports whether the request acquired a slot.
func (s *throttleState) awaitSlot(
	writer http.ResponseWriter,
	request *http.Request,
	backlogTimeout time.Duration,
) bool {
	if s.tryAcquireSlot() {
		return true
	}

	s.waiters.Add(1)
	defer s.waiters.Add(-1)

	if s.tryAcquireAndChainWakeup() {
		return true
	}

	timer := time.NewTimer(backlogTimeout)
	defer timer.Stop()

	for {
		select {
		case <-s.wakeup:
			if s.tryAcquireAndChainWakeup() {
				return true
			}
		case <-timer.C:
			writeThrottled(writer, backlogTimeout)
			return false
		case <-request.Context().Done():
			writeThrottled(writer, backlogTimeout)
			return false
		}
	}
}

// throttleReleasingWriter releases a concurrency slot as soon as the response it wraps
// declares itself a stream.
type throttleReleasingWriter struct {
	// ResponseWriter is the underlying writer the response is written to.
	http.ResponseWriter

	// state owns the active concurrency slot to release.
	state *throttleState

	// released ensures the slot is released at most once.
	released atomic.Bool
}

// WriteHeader releases the slot when the response declares itself a stream, then writes
// the status.
//
// Takes status (int) which is the response status code.
func (w *throttleReleasingWriter) WriteHeader(status int) {
	w.releaseIfStream()

	w.ResponseWriter.WriteHeader(status)
}

// Write releases the slot when the response declares itself a stream, then writes the
// body.
//
// Takes data ([]byte) which is the body to write.
//
// Returns int which is the number of bytes written.
// Returns error which is any write failure.
func (w *throttleReleasingWriter) Write(data []byte) (int, error) {
	w.releaseIfStream()

	return w.ResponseWriter.Write(data)
}

// WriteWholePage forwards a three-segment page write to the underlying writer when it
// supports direct whole-page delivery.
//
// Takes statusCode (int) which sets the HTTP status, or zero to use the writer's current
// status.
// Takes header ([]byte) which holds the leading page segment.
// Takes body ([]byte) which holds the rendered body segment.
// Takes footer ([]byte) which holds the trailing page segment.
//
// Returns error which reports the first write failure.
func (w *throttleReleasingWriter) WriteWholePage(statusCode int, header, body, footer []byte) error {
	w.releaseIfStream()
	return daemon_dto.ForwardWholePage(w.ResponseWriter, statusCode, header, body, footer)
}

// Unwrap returns the underlying writer so http.ResponseController can reach the
// connection, which the streaming write deadline depends on.
//
// Returns http.ResponseWriter which is the writer this one wraps.
func (w *throttleReleasingWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// releaseIfStream returns the slot when the response has declared itself a stream.
func (w *throttleReleasingWriter) releaseIfStream() {
	if w.released.Load() {
		return
	}
	values := w.Header()[headerContentTypeKey]
	if len(values) > 0 && isEventStreamContentType(values[0]) {
		w.releaseOnce()
	}
}

// releaseOnce returns the active slot and backlog reservation to the pool, and does
// nothing on any later call.
func (w *throttleReleasingWriter) releaseOnce() {
	if w.released.CompareAndSwap(false, true) && w.state != nil {
		w.state.releaseSlot()
		w.state.leaveBacklog()
	}
}

var (
	// throttleWriterPool reuses throttleReleasingWriter wrappers across requests to keep the
	// uncontended throttle path allocation-free.
	throttleWriterPool = sync.Pool{
		New: func() any {
			return &throttleReleasingWriter{
				ResponseWriter: nil,
				state:          nil,
				released:       atomic.Bool{},
			}
		},
	}
)

// newThrottleState builds a throttle state for limit concurrent requests.
//
// Takes limit (int) which sets the concurrent request limit.
//
// Returns *throttleState which tracks admission and available execution slots.
func newThrottleState(limit int) *throttleState {
	limit64 := int64(limit)
	return &throttleState{
		wakeup:       make(chan struct{}, limit),
		limit:        limit64,
		backlogLimit: limit64 * throttleBacklogMultiplier,
		queued:       atomic.Int64{},
		inFlight:     atomic.Int64{},
		waiters:      atomic.Int64{},
	}
}

// acquireThrottleWriter obtains a pooled throttleReleasingWriter bound to writer and
// state.
//
// Takes writer (http.ResponseWriter) which receives the response.
// Takes state (*throttleState) which tracks the throttle slots.
//
// Returns *throttleReleasingWriter which releases the slot when the response starts
// streaming.
func acquireThrottleWriter(writer http.ResponseWriter, state *throttleState) *throttleReleasingWriter {
	if pooled, ok := throttleWriterPool.Get().(*throttleReleasingWriter); ok {
		pooled.ResponseWriter = writer
		pooled.state = state
		pooled.released.Store(false)
		return pooled
	}
	return &throttleReleasingWriter{
		ResponseWriter: writer,
		state:          state,
		released:       atomic.Bool{},
	}
}

// releaseThrottleWriter clears the wrapper and returns it to the pool.
//
// Takes writer (*throttleReleasingWriter) which is the wrapper to recycle.
func releaseThrottleWriter(writer *throttleReleasingWriter) {
	writer.ResponseWriter = nil
	writer.state = nil
	writer.released.Store(false)
	throttleWriterPool.Put(writer)
}

// streamAwareThrottle bounds how many requests run at once, releasing a stream's slot as
// soon as it starts streaming.
//
// Takes limit (int) which is the number of concurrent requests allowed, or zero to
// disable.
// Takes backlogTimeout (time.Duration) which bounds the wait for a slot.
//
// Returns func(http.Handler) http.Handler which is the middleware.
func streamAwareThrottle(limit int, backlogTimeout time.Duration) func(http.Handler) http.Handler {
	if limit <= 0 {
		return func(next http.Handler) http.Handler { return next }
	}

	if backlogTimeout <= 0 {
		backlogTimeout = defaultThrottleBacklogTimeout
	}

	state := newThrottleState(limit)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if !state.tryEnterBacklog() {
				writeThrottled(writer, backlogTimeout)
				return
			}

			if !state.awaitSlot(writer, request, backlogTimeout) {
				state.leaveBacklog()
				return
			}

			throttled := acquireThrottleWriter(writer, state)
			defer func() {
				throttled.releaseOnce()
				releaseThrottleWriter(throttled)
			}()

			next.ServeHTTP(throttled, request)
		})
	}
}

// isEventStreamContentType reports whether contentType declares the text/event-stream
// media type using an ASCII case-insensitive prefix match without allocating.
//
// Takes contentType (string) which contains the response media type.
//
// Returns bool which reports whether the media type is text/event-stream.
func isEventStreamContentType(contentType string) bool {
	if len(contentType) < len(mediaTypeEventStream) {
		return false
	}
	if !strings.EqualFold(contentType[:len(mediaTypeEventStream)], mediaTypeEventStream) {
		return false
	}
	if len(contentType) == len(mediaTypeEventStream) {
		return true
	}
	next := contentType[len(mediaTypeEventStream)]
	return next == ';' || next == ' ' || next == '\t'
}

// writeThrottled reports that the server is already running as many requests as it
// allows.
//
// Takes writer (http.ResponseWriter) which receives the response.
// Takes retryAfter (time.Duration) which tells the caller when to try again.
func writeThrottled(writer http.ResponseWriter, retryAfter time.Duration) {
	writer.Header().Set(headerRetryAfter, strconv.Itoa(retryAfterSeconds(retryAfter)))
	http.Error(writer, "Too Many Requests", http.StatusTooManyRequests)
}
