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

package daemon_domain

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
)

const (
	// gateClosedBit marks the gate closed in inProcessHandler.state. It sits above every
	// count the low bits can reach, so one atomic word carries both the closed flag and the
	// in-flight count and a request can never be admitted after the gate has closed.
	gateClosedBit int64 = 1 << 62

	// gateShuttingDownBody is the body of the response a closed gate sends.
	gateShuttingDownBody = "piko: server is shutting down"
)

// InProcessGate is implemented by the handler InProcessHandler returns. An embedding host
// shuts down by closing the gate, so new requests are answered 503 instead of reaching a
// daemon that is being stopped, and then waiting for the requests already admitted.
//
// Only the in-process handler pays for the gate: the network server has its own drain
// through http.Server.Shutdown.
type InProcessGate interface {
	http.Handler

	// CloseGate stops admitting requests. Every request that arrives afterwards is
	// answered 503 Service Unavailable with Retry-After: 0. Safe to call more than once.
	CloseGate()

	// AwaitDrained waits until the gate is closed and every admitted request has returned.
	//
	// Returns error carrying the context cause when ctx ends first.
	AwaitDrained(ctx context.Context) error

	// InFlight reports how many admitted requests have not yet returned.
	//
	// Returns int64 which is the in-flight count.
	InFlight() int64
}

// inProcessHandler is the handler InProcessHandler returns: the tracing handler the main
// server uses, held behind one pointer so that every call returns the same, comparable
// value and in-process requests are identifiable in stack traces, with a request gate in
// front of it.
type inProcessHandler struct {
	// traced is the tracing handler from createTracingHandler.
	traced http.Handler

	// drained is closed once the gate is closed and no admitted request is in flight.
	drained chan struct{}

	// state holds the in-flight count in its low bits and gateClosedBit once closed.
	state atomic.Int64

	// drainOnce guards closing drained.
	drainOnce sync.Once
}

var _ InProcessGate = (*inProcessHandler)(nil)

// NewInProcessGate wraps next in the request gate the in-process handler uses. The daemon
// builds its own; this constructor lets an embedder's tests drive the same gate.
//
// Takes next (http.Handler) which serves admitted requests.
//
// Returns InProcessGate which admits requests to next until it is closed.
func NewInProcessGate(next http.Handler) InProcessGate {
	return newInProcessHandler(next)
}

// newInProcessHandler builds an open gate in front of traced.
//
// Takes traced (http.Handler) which serves admitted requests.
//
// Returns *inProcessHandler which is open and has nothing in flight.
func newInProcessHandler(traced http.Handler) *inProcessHandler {
	return &inProcessHandler{traced: traced, drained: make(chan struct{})}
}

// ServeHTTP admits the request to the tracing handler while the gate is open and answers
// 503 once it has closed.
//
// The request is counted before the closed bit is read, in the same atomic add, so a
// request is either admitted and waited for, or refused; none slips past a closing gate
// uncounted.
//
// Takes w (http.ResponseWriter) which receives the response.
// Takes r (*http.Request) which is the in-process request.
func (h *inProcessHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	admitted := h.state.Add(1)
	defer h.release()

	if admitted&gateClosedBit != 0 {
		w.Header().Set("Retry-After", "0")
		http.Error(w, gateShuttingDownBody, http.StatusServiceUnavailable)
		return
	}
	h.traced.ServeHTTP(w, r)
}

// CloseGate stops admitting requests and, when nothing is in flight, marks the gate
// drained at once.
func (h *inProcessHandler) CloseGate() {
	previous := h.state.Or(gateClosedBit)
	if previous&^gateClosedBit == 0 {
		h.markDrained()
	}
}

// AwaitDrained waits until the gate is closed and nothing admitted is in flight.
//
// Returns error carrying the context cause when ctx ends first.
func (h *inProcessHandler) AwaitDrained(ctx context.Context) error {
	select {
	case <-h.drained:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting for %d in-process requests to finish: %w", h.InFlight(), context.Cause(ctx))
	}
}

// InFlight reports how many requests are being served or refused right now.
//
// Returns int64 which is the in-flight count.
func (h *inProcessHandler) InFlight() int64 {
	return h.state.Load() &^ gateClosedBit
}

// release counts one request out and marks the gate drained when it was the last one on a
// closed gate.
func (h *inProcessHandler) release() {
	if h.state.Add(-1) == gateClosedBit {
		h.markDrained()
	}
}

// markDrained closes the drained channel once.
func (h *inProcessHandler) markDrained() {
	h.drainOnce.Do(func() { close(h.drained) })
}
