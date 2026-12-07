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

package daemon_dto

import (
	"net/http"
)

const (
	// maxResponseWriterUnwrapDepth caps Unwrap traversal so a cyclic wrapper cannot loop
	// indefinitely.
	maxResponseWriterUnwrapDepth = 32
)

// responseWriterUnwrapper matches the standard net/http Unwrap convention used by
// http.ResponseController.
type responseWriterUnwrapper interface {
	// Unwrap exposes the underlying response writer.
	//
	// Returns http.ResponseWriter which is the underlying response writer.
	Unwrap() http.ResponseWriter
}

// flushErrorWriter matches the optional FlushError interface recognised by
// http.ResponseController.Flush.
type flushErrorWriter interface {
	// FlushError flushes buffered output.
	//
	// Returns error which reports a flush failure.
	FlushError() error
}

// controllerFlusher adapts http.ResponseController.Flush to http.Flusher for writers that
// expose flushing through FlushError or an Unwrap chain.
type controllerFlusher struct {
	// controller drives Flush through the full wrapper chain.
	controller *http.ResponseController
}

// Flush flushes buffered response data through the wrapped ResponseController.
func (f controllerFlusher) Flush() {
	_ = f.controller.Flush()
}

// SupportsFlushing reports whether writer or any ResponseWriter reachable through Unwrap
// implements http.Flusher or FlushError() error.
//
// Takes writer (http.ResponseWriter) which is the response writer to inspect.
//
// Returns bool which is true when flushing is supported.
func SupportsFlushing(writer http.ResponseWriter) bool {
	current := writer
	for range maxResponseWriterUnwrapDepth {
		if current == nil {
			return false
		}
		if _, ok := current.(http.Flusher); ok {
			return true
		}
		if _, ok := current.(flushErrorWriter); ok {
			return true
		}
		unwrapper, ok := current.(responseWriterUnwrapper)
		if !ok {
			return false
		}
		current = unwrapper.Unwrap()
	}
	return false
}

// ResolveFlusher inspects writer and any Unwrap chain to obtain an http.Flusher only when
// the underlying response writer genuinely supports flushing.
//
// Takes writer (http.ResponseWriter) which is the response writer to inspect.
//
// Returns http.Flusher which flushes writer when supported, or nil otherwise.
// Returns bool which is true when writer supports flushing.
func ResolveFlusher(writer http.ResponseWriter) (http.Flusher, bool) {
	if !SupportsFlushing(writer) {
		return nil, false
	}
	if flusher, ok := writer.(http.Flusher); ok {
		return flusher, true
	}
	return controllerFlusher{controller: http.NewResponseController(writer)}, true
}
