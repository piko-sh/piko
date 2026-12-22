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

package monitoring_domain

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/clock"
)

func newDiagnosticTestService(t *testing.T) *Service {
	t.Helper()
	factories := newTestFactories(&mockSpanProcessor{}, &mockMetricsCollectorAdapter{})
	return NewService(MonitoringDependencies{}, factories)
}

func recordDiagnosticSpans(t *testing.T, store *TelemetryStore, traceID string, count int) {
	t.Helper()
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for index := range count {
		store.RecordSpan(InternalSpanData{
			TraceID:   traceID,
			SpanID:    fmt.Sprintf("span-%s-%d", traceID, index),
			Name:      "request",
			Kind:      "SERVER",
			Status:    "OK",
			StartTime: start,
			EndTime:   start.Add(time.Millisecond),
			Duration:  time.Millisecond,
		})
	}
}

func TestDiagnosticSnapshotOnNilServiceReportsUnavailable(t *testing.T) {
	var service *Service

	snapshot, err := service.DiagnosticSnapshot(t.Context(), DiagnosticRequest{})

	require.ErrorIs(t, err, ErrDiagnosticsUnavailable)
	assert.Equal(t, DiagnosticSnapshotSchema, snapshot.Schema)
	assert.Equal(t, DefaultDiagnosticLimit, snapshot.Limit)
}

func TestDiagnosticSnapshotCapsTheLimit(t *testing.T) {
	testCases := []struct {
		name     string
		limit    int
		expected int
	}{
		{name: "zero uses the default", limit: 0, expected: DefaultDiagnosticLimit},
		{name: "negative uses the default", limit: -4, expected: DefaultDiagnosticLimit},
		{name: "within range is kept", limit: 12, expected: 12},
		{name: "above the maximum is capped", limit: MaxDiagnosticLimit + 1, expected: MaxDiagnosticLimit},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			service := newDiagnosticTestService(t)

			snapshot, err := service.DiagnosticSnapshot(t.Context(), DiagnosticRequest{Limit: testCase.limit})

			require.NoError(t, err)
			assert.Equal(t, testCase.expected, snapshot.Limit)
		})
	}
}

func TestDiagnosticSnapshotCollectsFromTheRealCollectors(t *testing.T) {
	service := newDiagnosticTestService(t)
	recordDiagnosticSpans(t, service.store, "trace-a", 3)
	service.SetProfilingController(&mockProfilingController{})
	watchdog := newTestWatchdog(t, DefaultWatchdogConfig(), clock.NewMockClock(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)))
	service.SetWatchdogInspector(watchdog)

	snapshot, err := service.DiagnosticSnapshot(t.Context(), DiagnosticRequest{Limit: 2})

	require.NoError(t, err)
	assert.Equal(t, DiagnosticAvailability{Watchdog: true, Profiling: true, OTel: true, System: true}, snapshot.Available)
	assert.NotNil(t, snapshot.Watchdog)
	assert.NotNil(t, snapshot.Profiling)
	assert.NotNil(t, snapshot.System)
	assert.Len(t, snapshot.Spans, 2)
	assert.False(t, snapshot.SpansTruncated)
}

func TestDiagnosticSnapshotFiltersByTraceAndMarksTruncation(t *testing.T) {
	service := newDiagnosticTestService(t)
	recordDiagnosticSpans(t, service.store, "trace-a", 2)
	recordDiagnosticSpans(t, service.store, "trace-b", 5)

	snapshot, err := service.DiagnosticSnapshot(t.Context(), DiagnosticRequest{TraceID: "trace-b", Limit: 3})

	require.NoError(t, err)
	assert.Equal(t, "trace-b", snapshot.TraceID)
	require.Len(t, snapshot.Spans, 3)
	for _, span := range snapshot.Spans {
		assert.Equal(t, "trace-b", span.TraceID)
	}
	assert.True(t, snapshot.SpansTruncated)

	snapshot, err = service.DiagnosticSnapshot(t.Context(), DiagnosticRequest{TraceID: "trace-a", Limit: 3})

	require.NoError(t, err)
	assert.Len(t, snapshot.Spans, 2)
	assert.False(t, snapshot.SpansTruncated)
}

func TestDiagnosticSnapshotReportsTheContextCause(t *testing.T) {
	service := newDiagnosticTestService(t)
	service.SetProfilingController(&mockProfilingController{})
	cause := errors.New("diagnostic budget spent")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)

	snapshot, err := service.DiagnosticSnapshot(ctx, DiagnosticRequest{})

	require.ErrorIs(t, err, cause)
	assert.Contains(t, err.Error(), "before profiling")
	assert.True(t, snapshot.Available.Profiling)
	assert.Nil(t, snapshot.Profiling)
}

func TestDiagnosticSnapshotStopsCollectingWhenTheContextEnds(t *testing.T) {
	service := newDiagnosticTestService(t)
	recordDiagnosticSpans(t, service.store, "trace-a", 2)
	cause := errors.New("scan budget spent")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)

	snapshot, err := service.DiagnosticSnapshot(ctx, DiagnosticRequest{TraceID: "trace-a"})

	require.ErrorIs(t, err, cause)
	assert.Empty(t, snapshot.Spans)
}
