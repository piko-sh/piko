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
	"sync"

	"piko.sh/piko/internal/daemon/daemon_dto"
)

// responseTracker wraps an http.ResponseWriter to track whether a response body or status
// code has been written.
type responseTracker struct {
	http.ResponseWriter

	// started is true once Write or WriteHeader has been called.
	started bool
}

var (
	// responseTrackerPool reuses responseTracker wrappers across page requests.
	responseTrackerPool = sync.Pool{
		New: func() any { return &responseTracker{} },
	}
)

// Write delegates to the underlying ResponseWriter and marks the response as started.
//
// Takes b ([]byte) which is the data to write to the response body.
//
// Returns int which is the number of bytes written.
// Returns error when the underlying writer fails.
func (rt *responseTracker) Write(b []byte) (int, error) {
	rt.started = true
	return rt.ResponseWriter.Write(b)
}

// WriteHeader delegates to the underlying ResponseWriter and marks the response as
// started for final status codes. Interim 1xx status codes are forwarded without marking
// the response as started.
//
// Takes code (int) which is the HTTP status code to send.
func (rt *responseTracker) WriteHeader(code int) {
	if !daemon_dto.IsInterimStatusCode(code) {
		rt.started = true
	}
	rt.ResponseWriter.WriteHeader(code)
}

// WriteWholePage marks the response as started for zero or non-interim status codes and
// forwards a three-segment page write when the underlying ResponseWriter supports it.
//
// Takes statusCode (int) which sets the HTTP status, or zero to use the writer's current
// status.
// Takes header ([]byte) which holds the leading page segment.
// Takes body ([]byte) which holds the rendered body segment.
// Takes footer ([]byte) which holds the trailing page segment.
//
// Returns error which reports the first write failure.
func (rt *responseTracker) WriteWholePage(statusCode int, header, body, footer []byte) error {
	if statusCode == 0 || !daemon_dto.IsInterimStatusCode(statusCode) {
		rt.started = true
	}
	return daemon_dto.ForwardWholePage(rt.ResponseWriter, statusCode, header, body, footer)
}

// Unwrap returns the underlying ResponseWriter for middleware that needs to inspect it.
//
// Returns http.ResponseWriter which is the wrapped response writer.
func (rt *responseTracker) Unwrap() http.ResponseWriter {
	return rt.ResponseWriter
}

// getResponseTracker acquires a pooled responseTracker wrapping writer.
//
// Takes writer (http.ResponseWriter) which is the underlying HTTP response writer.
//
// Returns *responseTracker which must be returned via putResponseTracker once rendering
// finishes.
func getResponseTracker(writer http.ResponseWriter) *responseTracker {
	tracker, ok := responseTrackerPool.Get().(*responseTracker)
	if !ok {
		tracker = &responseTracker{}
	}
	tracker.ResponseWriter = writer
	tracker.started = false
	return tracker
}

// putResponseTracker clears tracker and returns it to the pool so the wrapped
// ResponseWriter is not retained between requests.
//
// Takes tracker (*responseTracker) which is the wrapper to recycle; nil is a no-op.
func putResponseTracker(tracker *responseTracker) {
	if tracker == nil {
		return
	}
	tracker.ResponseWriter = nil
	tracker.started = false
	responseTrackerPool.Put(tracker)
}
