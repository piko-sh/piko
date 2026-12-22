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
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestInProcessGate_AdmitsWhileOpen checks an open gate passes requests through and
// counts nothing once they have returned.
func TestInProcessGate_AdmitsWhileOpen(t *testing.T) {
	t.Parallel()

	gate := NewInProcessGate(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))

	recorder := httptest.NewRecorder()
	gate.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

	assert.Equal(t, http.StatusTeapot, recorder.Code)
	assert.Zero(t, gate.InFlight())
}

// TestInProcessGate_RefusesOnceClosed checks a closed gate answers 503 with
// Retry-After: 0 and never reaches the handler behind it.
func TestInProcessGate_RefusesOnceClosed(t *testing.T) {
	t.Parallel()

	reached := false
	gate := NewInProcessGate(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	gate.CloseGate()
	gate.CloseGate()

	recorder := httptest.NewRecorder()
	gate.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

	assert.False(t, reached, "a closed gate must not reach the daemon")
	assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	assert.Equal(t, "0", recorder.Header().Get("Retry-After"))
	assert.Contains(t, recorder.Body.String(), gateShuttingDownBody)
	require.NoError(t, gate.AwaitDrained(t.Context()), "a closed gate with nothing in flight is drained")
}

// TestInProcessGate_WaitsForAdmittedRequests checks AwaitDrained returns only once a
// request admitted before the gate closed has returned, and honours its context.
func TestInProcessGate_WaitsForAdmittedRequests(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	release := make(chan struct{})
	gate := NewInProcessGate(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(entered)
		<-release
	}))

	var served sync.WaitGroup
	served.Go(func() {
		gate.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	})
	<-entered
	gate.CloseGate()
	assert.Equal(t, int64(1), gate.InFlight())

	shortCtx, cancel := context.WithTimeoutCause(t.Context(), 20*time.Millisecond, errGateTestTimeout)
	defer cancel()
	err := gate.AwaitDrained(shortCtx)
	require.ErrorIs(t, err, errGateTestTimeout, "the wait ends with its context while a request runs")

	close(release)
	served.Wait()
	require.NoError(t, gate.AwaitDrained(t.Context()))
	assert.Zero(t, gate.InFlight())
}

// TestInProcessGate_ConcurrentCloseAndServe checks under -race that requests racing a
// close are either served and waited for, or refused.
func TestInProcessGate_ConcurrentCloseAndServe(t *testing.T) {
	t.Parallel()

	gate := NewInProcessGate(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	var callers sync.WaitGroup
	for range 32 {
		callers.Go(func() {
			recorder := httptest.NewRecorder()
			gate.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
			assert.Contains(t, []int{http.StatusOK, http.StatusServiceUnavailable}, recorder.Code)
		})
	}
	gate.CloseGate()
	callers.Wait()

	require.NoError(t, gate.AwaitDrained(t.Context()))
	assert.Zero(t, gate.InFlight())
}

// TestInProcessHandler_IsAGate checks the handler the daemon hands an embedder is the
// gate, so a host's Shutdown can close it.
func TestInProcessHandler_IsAGate(t *testing.T) {
	t.Parallel()

	service := mustBuildDaemonService(t, &DaemonServiceDependencies{FinalRouter: http.NotFoundHandler()})
	t.Cleanup(func() { assert.NoError(t, service.Stop(context.Background())) })

	gate, ok := service.InProcessHandler(t.Context()).(InProcessGate)
	require.True(t, ok, "the in-process handler must implement InProcessGate")
	gate.CloseGate()

	recorder := httptest.NewRecorder()
	gate.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
}

// errGateTestTimeout is the cause the gate tests give a context they let run out.
var errGateTestTimeout = errors.New("gate test: wait timed out")
