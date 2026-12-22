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
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/pprof"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/json"
	"piko.sh/piko/wdk/clock"
)

func withCoordinator(gate *profileCoordinator) Option {
	return func(c *config) {
		c.coordinator = gate
	}
}

func preserveRuntimeRates(t *testing.T) {
	t.Helper()
	previousMutex := runtime.SetMutexProfileFraction(-1)
	coordinator.mu.Lock()
	previousBlock, previousKnown := coordinator.blockRate, coordinator.blockKnown
	coordinator.mu.Unlock()
	t.Cleanup(func() {
		coordinator.mu.Lock()
		coordinator.blockRate, coordinator.blockKnown = previousBlock, previousKnown
		coordinator.mu.Unlock()
		runtime.SetBlockProfileRate(previousBlock)
		runtime.SetMutexProfileFraction(previousMutex)
	})
}

func newMockClock() *clock.MockClock {
	return clock.NewMockClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
}

func serveCapture(t *testing.T, handler http.HandlerFunc, ctx context.Context, query string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler(recorder, httptest.NewRequestWithContext(ctx, http.MethodPost, "/capture?"+query, nil))
	return recorder
}

func captureInBackground(t *testing.T, handler http.HandlerFunc, query string) <-chan *httptest.ResponseRecorder {
	t.Helper()
	ctx := t.Context()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		recorder := httptest.NewRecorder()
		handler(recorder, httptest.NewRequestWithContext(ctx, http.MethodPost, "/capture?"+query, nil))
		done <- recorder
	}()
	return done
}

func receiveRecorder(t *testing.T, done <-chan *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	select {
	case recorder := <-done:
		return recorder
	case <-t.Context().Done():
		require.FailNow(t, "capture did not finish")
		return nil
	}
}

func TestBeginProfileRefusesASecondCaptureUntilReleased(t *testing.T) {
	release, err := BeginProfile("heap")
	require.NoError(t, err)

	_, err = BeginProfile("cpu")
	require.ErrorIs(t, err, ErrProfileBusy)
	assert.ErrorContains(t, err, "cpu capture")

	release()
	release()

	again, err := BeginProfile("cpu")
	require.NoError(t, err)
	again()
}

func TestCaptureIsRefusedWhileAnotherCaptureHoldsTheGate(t *testing.T) {
	gate := &profileCoordinator{}
	release, err := gate.tryBegin("owned", time.Now())
	require.NoError(t, err)
	defer release()

	recorder := serveCapture(t, NewCaptureHandler(withCoordinator(gate)), t.Context(), "kind=heap")

	assert.Equal(t, http.StatusConflict, recorder.Code)
	assert.Equal(t, cacheControlNoStore, recorder.Header().Get(headerCacheControl))
}

func TestCaptureReturnsAHeapProfileAndReleasesTheGate(t *testing.T) {
	gate := &profileCoordinator{}

	recorder := serveCapture(t, NewCaptureHandler(withCoordinator(gate)), t.Context(), "kind=heap")

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.NotZero(t, recorder.Body.Len())
	assert.Equal(t, "true", recorder.Header().Get("X-Piko-Profile-Coordinated"))
	assert.Equal(t, "heap", recorder.Header().Get("X-Piko-Profile-Kind"))
	assert.Equal(t, contentTypeBinary, recorder.Header().Get(headerContentType))
	assert.Equal(t, cacheControlNoStore, recorder.Header().Get(headerCacheControl))
	assert.Empty(t, gate.state().active)
}

func TestDefaultCaptureHandlerUsesTheSharedGate(t *testing.T) {
	release, err := BeginProfile("owned")
	require.NoError(t, err)
	defer release()

	recorder := serveCapture(t, NewCaptureHandler(), t.Context(), "kind=heap")

	assert.Equal(t, http.StatusConflict, recorder.Code)
}

func TestCaptureRejectsInvalidRequests(t *testing.T) {
	handler := NewCaptureHandler(withCoordinator(&profileCoordinator{}))
	for _, query := range []string{
		"kind=unknown",
		"kind=cpu&seconds=0",
		"kind=cpu&seconds=61",
		"kind=cpu&seconds=many",
		"kind=block",
		"kind=block&block_rate=0",
		"kind=mutex&mutex_fraction=1000000001",
	} {
		t.Run(query, func(t *testing.T) {
			recorder := serveCapture(t, handler, t.Context(), query)
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
		})
	}
}

func TestCaptureOnlyAcceptsPost(t *testing.T) {
	recorder := httptest.NewRecorder()
	NewCaptureHandler()(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/capture?kind=heap", nil))

	assert.Equal(t, http.StatusMethodNotAllowed, recorder.Code)
	assert.Equal(t, http.MethodPost, recorder.Header().Get(headerAllow))
}

func TestCaptureLengthIsKeptBelowTheServerWriteTimeout(t *testing.T) {
	handler := NewCaptureHandler(withCoordinator(&profileCoordinator{}))
	server := &http.Server{WriteTimeout: 30 * time.Second}
	ctx := context.WithValue(t.Context(), http.ServerContextKey, server)

	recorder := serveCapture(t, handler, ctx, "kind=heap&seconds=30")
	assert.Equal(t, http.StatusBadRequest, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "1..29")

	recorder = serveCapture(t, handler, ctx, "kind=heap&seconds=29")
	assert.Equal(t, http.StatusOK, recorder.Code)
}

func TestMaxCaptureSecondsFollowsTheConfiguredLimit(t *testing.T) {
	testCases := []struct {
		server   *http.Server
		name     string
		maximum  time.Duration
		expected int
	}{
		{name: "no server", maximum: DefaultMaxCaptureDuration, expected: 60},
		{name: "no write timeout", server: &http.Server{}, maximum: DefaultMaxCaptureDuration, expected: 60},
		{name: "write timeout lowers it", server: &http.Server{WriteTimeout: 30 * time.Second}, maximum: DefaultMaxCaptureDuration, expected: 29},
		{name: "part second write timeout", server: &http.Server{WriteTimeout: 1500 * time.Millisecond}, maximum: DefaultMaxCaptureDuration, expected: 1},
		{name: "tiny write timeout keeps one second", server: &http.Server{WriteTimeout: time.Millisecond}, maximum: DefaultMaxCaptureDuration, expected: 1},
		{name: "configured limit is lower", server: &http.Server{WriteTimeout: time.Minute}, maximum: 10 * time.Second, expected: 10},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			c := newConfig([]Option{WithMaxCaptureDuration(testCase.maximum)})
			ctx := t.Context()
			if testCase.server != nil {
				ctx = context.WithValue(ctx, http.ServerContextKey, testCase.server)
			}
			request := httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
			assert.Equal(t, testCase.expected, c.maxCaptureSeconds(request))
		})
	}
}

func TestOptionsIgnoreValuesThatWouldDisableALimit(t *testing.T) {
	c := newConfig([]Option{
		nil,
		WithClock(nil),
		WithMaxCaptureDuration(0),
		WithMaxCaptureBytes(-1),
		WithMonitoringTimeout(0),
		WithCorrelationFilter(nil),
	})

	assert.NotNil(t, c.clock)
	assert.NotNil(t, c.correlationFilter)
	assert.Equal(t, DefaultMaxCaptureDuration, c.maxCaptureDuration)
	assert.Equal(t, DefaultMaxCaptureBytes, c.maxCaptureBytes)
	assert.Equal(t, DefaultMonitoringTimeout, c.monitoringTimeout)
}

func TestBlockCaptureNeedsAKnownBaseline(t *testing.T) {
	preserveRuntimeRates(t)
	handler := NewCaptureHandler(withCoordinator(&profileCoordinator{}))

	recorder := serveCapture(t, handler, t.Context(), "kind=block&block_rate=1")

	assert.Equal(t, http.StatusConflict, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "block profile rate")
}

func TestSamplingIsRestoredAfterACancelledCapture(t *testing.T) {
	preserveRuntimeRates(t)
	gate := &profileCoordinator{}
	gate.setBlockProfileRate(77)
	gate.setMutexProfileFraction(11)
	handler := NewCaptureHandler(withCoordinator(gate))

	for _, kind := range []string{kindBlock, kindMutex} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			recorder := serveCapture(t, handler, ctx, "kind="+kind+"&block_rate=1&mutex_fraction=1")

			assert.Equal(t, http.StatusRequestTimeout, recorder.Code)
			state := gate.state()
			assert.Equal(t, 77, state.blockRate)
			assert.Equal(t, 11, state.mutexFraction)
		})
	}
}

func TestBlockCaptureKeepsARateChangedWhileItRuns(t *testing.T) {
	preserveRuntimeRates(t)
	mockClock := newMockClock()
	gate := &profileCoordinator{}
	gate.setBlockProfileRate(77)
	handler := NewCaptureHandler(withCoordinator(gate), WithClock(mockClock))
	baseline := mockClock.TimerCount()

	done := captureInBackground(t, handler, "kind=block&block_rate=5&seconds=2")
	require.True(t, mockClock.AwaitTimerSetup(baseline, 5*time.Second))
	assert.Equal(t, 5, gate.state().blockRate)
	gate.setBlockProfileRate(0)
	mockClock.Advance(2 * time.Second)

	recorder := receiveRecorder(t, done)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "5", recorder.Header().Get("X-Piko-Profile-block_rate"))
	assert.Equal(t, 0, gate.state().blockRate)
}

func TestMutexCaptureKeepsAFractionChangedWhileItRuns(t *testing.T) {
	preserveRuntimeRates(t)
	mockClock := newMockClock()
	gate := &profileCoordinator{}
	gate.setMutexProfileFraction(11)
	handler := NewCaptureHandler(withCoordinator(gate), WithClock(mockClock))
	baseline := mockClock.TimerCount()

	done := captureInBackground(t, handler, "kind=mutex&mutex_fraction=5")
	require.True(t, mockClock.AwaitTimerSetup(baseline, 5*time.Second))
	gate.setMutexProfileFraction(3)
	mockClock.Advance(time.Second)

	recorder := receiveRecorder(t, done)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, 3, gate.state().mutexFraction)
}

func TestCPUCaptureRunsForTheRequestedDuration(t *testing.T) {
	mockClock := newMockClock()
	handler := NewCaptureHandler(withCoordinator(&profileCoordinator{}), WithClock(mockClock))
	baseline := mockClock.TimerCount()

	done := captureInBackground(t, handler, "kind=cpu&seconds=2")
	require.True(t, mockClock.AwaitTimerSetup(baseline, 5*time.Second))
	mockClock.Advance(2 * time.Second)

	recorder := receiveRecorder(t, done)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "2", recorder.Header().Get("X-Piko-Profile-Seconds"))
}

func TestTraceCaptureRunsForTheRequestedDuration(t *testing.T) {
	mockClock := newMockClock()
	handler := NewCaptureHandler(withCoordinator(&profileCoordinator{}), WithClock(mockClock))
	baseline := mockClock.TimerCount()

	done := captureInBackground(t, handler, "kind=trace")
	require.True(t, mockClock.AwaitTimerSetup(baseline, 5*time.Second))
	mockClock.Advance(time.Second)

	recorder := receiveRecorder(t, done)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.NotZero(t, recorder.Body.Len())
}

func TestCPUCaptureReportsARuntimeProfilerOwnedElsewhere(t *testing.T) {
	require.NoError(t, pprof.StartCPUProfile(io.Discard))
	defer pprof.StopCPUProfile()

	recorder := serveCapture(t, NewCaptureHandler(withCoordinator(&profileCoordinator{})), t.Context(), "kind=cpu")

	assert.Equal(t, http.StatusConflict, recorder.Code)
}

func TestCaptureReportsAProfileLargerThanTheLimit(t *testing.T) {
	handler := NewCaptureHandler(withCoordinator(&profileCoordinator{}), WithMaxCaptureBytes(1))

	recorder := serveCapture(t, handler, t.Context(), "kind=goroutine")

	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "size limit")
}

func TestCoordinatedHandlerSharesTheGate(t *testing.T) {
	ran := false
	handler := CoordinatedHandler("cpu", func(http.ResponseWriter, *http.Request) { ran = true })
	release, err := BeginProfile("heap")
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	handler(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusConflict, recorder.Code)
	assert.False(t, ran)

	release()
	handler(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	assert.True(t, ran)
}

func TestRegisterProfilesServesTheStatusDocument(t *testing.T) {
	mux := http.NewServeMux()
	RegisterProfiles(mux, WithPathPrefix("/_piko"), withCoordinator(&profileCoordinator{}))

	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, profileStatusPath, nil))

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, cacheControlNoStore, recorder.Header().Get(headerCacheControl))
	var status ProfileStatus
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &status))
	assert.Equal(t, ProfileStatusSchema, status.Schema)
	assert.Equal(t, "/_piko"+profileCapturePath, status.CapturePath)
	assert.Equal(t, "/_piko"+profileRequestsPath, status.RequestsPath)
	assert.Equal(t, 60, status.MaxSeconds)
	assert.Equal(t, DefaultMaxCaptureBytes, status.MaxBytes)
	assert.Contains(t, status.SupportedKinds, kindTrace)
}

func TestRegisterProfilesRoutesByMethod(t *testing.T) {
	mux := http.NewServeMux()
	RegisterProfiles(mux, withCoordinator(&profileCoordinator{}))
	testCases := []struct {
		method   string
		path     string
		allow    string
		expected int
	}{
		{method: http.MethodPost, path: profileStatusPath, allow: "GET, HEAD", expected: http.StatusMethodNotAllowed},
		{method: http.MethodGet, path: profileCapturePath + "?kind=heap", allow: http.MethodPost, expected: http.StatusMethodNotAllowed},
		{method: http.MethodPost, path: profileCapturePath + "?kind=heap", expected: http.StatusOK},
		{method: http.MethodGet, path: profileRequestsPath, expected: http.StatusOK},
		{method: http.MethodDelete, path: profileRequestsPath, allow: "GET, HEAD", expected: http.StatusMethodNotAllowed},
	}
	for _, testCase := range testCases {
		t.Run(testCase.method+" "+testCase.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), testCase.method, testCase.path, nil))
			assert.Equal(t, testCase.expected, recorder.Code)
			assert.Equal(t, testCase.allow, recorder.Header().Get(headerAllow))
		})
	}
}

func TestCurrentProfileStatusReportsTheSharedGate(t *testing.T) {
	preserveRuntimeRates(t)
	SetBlockProfileRate(3)
	release, err := BeginProfile("heap")
	require.NoError(t, err)
	defer release()

	status := CurrentProfileStatus(WithMaxCaptureDuration(10 * time.Second))

	assert.Equal(t, "heap", status.Active)
	assert.False(t, status.Started.IsZero())
	assert.Equal(t, 3, status.BlockProfileRate)
	assert.True(t, status.BlockRateOwned)
	assert.Equal(t, 10, status.MaxSeconds)
}

func TestSetMutexProfileFractionReturnsThePreviousFraction(t *testing.T) {
	preserveRuntimeRates(t)
	SetMutexProfileFraction(9)

	previous := SetMutexProfileFraction(4)

	assert.Equal(t, 9, previous)
	assert.Equal(t, 4, CurrentProfileStatus().MutexProfileFraction)
}

func TestLimitedBufferKeepsTheFirstError(t *testing.T) {
	output := newLimitedBuffer(4)

	written, err := output.Write([]byte("abcd"))
	require.NoError(t, err)
	assert.Equal(t, 4, written)

	_, err = output.Write([]byte("e"))
	require.ErrorIs(t, err, errCaptureTooLarge)

	written, err = output.Write(nil)
	require.ErrorIs(t, err, errCaptureTooLarge)
	assert.Zero(t, written)
	assert.Equal(t, "abcd", output.buffer.String())
}

func TestWaitProfileReturnsTheContextCause(t *testing.T) {
	cause := errors.New("client left")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)

	err := waitProfile(ctx, clock.RealClock(), time.Hour)

	require.ErrorIs(t, err, cause)
}

func TestCaptureErrorStatusMapsFailures(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	assert.Equal(t, http.StatusRequestTimeout, captureErrorStatus(cancelled, errors.New("any")))
	assert.Equal(t, http.StatusConflict, captureErrorStatus(t.Context(), ErrProfileBusy))
	assert.Equal(t, http.StatusInternalServerError, captureErrorStatus(t.Context(), errors.New("any")))
}

func TestWriteJSONReportsAResponseLargerThanTheLimit(t *testing.T) {
	recorder := httptest.NewRecorder()

	writeJSON(recorder, 1, ProfileStatus{Schema: ProfileStatusSchema})

	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
	assert.Equal(t, cacheControlNoStore, recorder.Header().Get(headerCacheControl))
}
