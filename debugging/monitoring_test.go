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
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/json"
	"piko.sh/piko/internal/monitoring/monitoring_domain"
)

const (
	validTestTraceID = "0123456789abcdef0123456789ABCDEF"
)

type monitorFunc func(context.Context, DiagnosticRequest) (DiagnosticSnapshot, error)

func (f monitorFunc) DiagnosticSnapshot(ctx context.Context, request DiagnosticRequest) (DiagnosticSnapshot, error) {
	return f(ctx, request)
}

func serveMonitoring(t *testing.T, handler http.HandlerFunc, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler(recorder, httptest.NewRequestWithContext(t.Context(), method, target, nil))
	return recorder
}

func TestMonitoringHandlerRejectsInvalidQueriesBeforeCollecting(t *testing.T) {
	calls := 0
	handler := MonitoringHandler(monitorFunc(func(context.Context, DiagnosticRequest) (DiagnosticSnapshot, error) {
		calls++
		return DiagnosticSnapshot{}, nil
	}))

	for _, query := range []string{"?limit=0", "?limit=257", "?limit=many", "?trace_id=no", "?trace_id=0000", "?trace_id=0123456789abcdef0123456789abcdeg"} {
		t.Run(query, func(t *testing.T) {
			recorder := serveMonitoring(t, handler, http.MethodGet, "/monitoring"+query)
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
		})
	}
	assert.Zero(t, calls)
}

func TestMonitoringHandlerPassesTheRequestAndABoundedContext(t *testing.T) {
	handler := MonitoringHandler(monitorFunc(func(ctx context.Context, request DiagnosticRequest) (DiagnosticSnapshot, error) {
		assert.Equal(t, validTestTraceID, request.TraceID)
		assert.Equal(t, 12, request.Limit)
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		assert.LessOrEqual(t, time.Until(deadline), 3*time.Second)
		return DiagnosticSnapshot{
			Schema:    monitoring_domain.DiagnosticSnapshotSchema,
			Available: monitoring_domain.DiagnosticAvailability{OTel: true},
			Limit:     request.Limit,
		}, nil
	}), WithMonitoringTimeout(3*time.Second))

	recorder := serveMonitoring(t, handler, http.MethodGet, "/monitoring?trace_id="+validTestTraceID+"&limit=12")

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, cacheControlNoStore, recorder.Header().Get(headerCacheControl))
	assert.Equal(t, contentTypeJSON, recorder.Header().Get(headerContentType))
	var snapshot DiagnosticSnapshot
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &snapshot))
	assert.True(t, snapshot.Available.OTel)
	assert.Equal(t, 12, snapshot.Limit)
}

func TestMonitoringHandlerUsesTheDefaultLimit(t *testing.T) {
	handler := MonitoringHandler(monitorFunc(func(_ context.Context, request DiagnosticRequest) (DiagnosticSnapshot, error) {
		return DiagnosticSnapshot{Limit: request.Limit}, nil
	}))

	recorder := serveMonitoring(t, handler, http.MethodHead, "/monitoring")

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"limit":64`)
}

func TestMonitoringHandlerAnswersNotImplementedForMissingProviders(t *testing.T) {
	var service *monitoring_domain.Service
	testCases := []struct {
		provider MonitoringProvider
		name     string
	}{
		{name: "nil interface", provider: nil},
		{name: "typed nil service", provider: service},
		{name: "nil function", provider: monitorFunc(nil)},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := serveMonitoring(t, MonitoringHandler(testCase.provider), http.MethodGet, "/monitoring")
			assert.Equal(t, http.StatusNotImplemented, recorder.Code)
		})
	}
}

func TestMonitoringHandlerMapsProviderErrors(t *testing.T) {
	testCases := []struct {
		err      error
		name     string
		expected int
	}{
		{name: "monitoring off", err: ErrMonitoringUnavailable, expected: http.StatusNotImplemented},
		{name: "budget spent", err: errMonitoringSnapshotTimeout, expected: http.StatusGatewayTimeout},
		{name: "deadline", err: context.DeadlineExceeded, expected: http.StatusGatewayTimeout},
		{name: "client gone", err: context.Canceled, expected: http.StatusRequestTimeout},
		{name: "other failure", err: errors.New("collector failed"), expected: http.StatusInternalServerError},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			handler := MonitoringHandler(monitorFunc(func(context.Context, DiagnosticRequest) (DiagnosticSnapshot, error) {
				return DiagnosticSnapshot{}, testCase.err
			}))
			recorder := serveMonitoring(t, handler, http.MethodGet, "/monitoring")
			assert.Equal(t, testCase.expected, recorder.Code)
		})
	}
}

func TestMonitoringHandlerGivesTheTimeoutCauseToTheProvider(t *testing.T) {
	handler := MonitoringHandler(monitorFunc(func(ctx context.Context, _ DiagnosticRequest) (DiagnosticSnapshot, error) {
		<-ctx.Done()
		return DiagnosticSnapshot{}, context.Cause(ctx)
	}), WithMonitoringTimeout(time.Millisecond))

	recorder := serveMonitoring(t, handler, http.MethodGet, "/monitoring")

	assert.Equal(t, http.StatusGatewayTimeout, recorder.Code)
	assert.Contains(t, recorder.Body.String(), errMonitoringSnapshotTimeout.Error())
}

func TestMonitoringHandlerServesTheRealService(t *testing.T) {
	factories := monitoring_domain.ServiceFactories{
		SpanProcessorFactory: func(*monitoring_domain.TelemetryStore) monitoring_domain.SpanProcessor {
			return nil
		},
		MetricsCollectorFactory: func(*monitoring_domain.TelemetryStore, time.Duration) monitoring_domain.MetricsCollectorAdapter {
			return nil
		},
	}
	service := monitoring_domain.NewService(monitoring_domain.MonitoringDependencies{}, factories)

	recorder := serveMonitoring(t, MonitoringHandler(service), http.MethodGet, "/monitoring?limit=5")

	require.Equal(t, http.StatusOK, recorder.Code)
	var snapshot DiagnosticSnapshot
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &snapshot))
	assert.Equal(t, monitoring_domain.DiagnosticSnapshotSchema, snapshot.Schema)
	assert.Equal(t, 5, snapshot.Limit)
	assert.True(t, snapshot.Available.OTel)
	assert.True(t, snapshot.Available.System)
}

func TestMonitoringHandlerRejectsOtherMethods(t *testing.T) {
	handler := MonitoringHandler(monitorFunc(func(context.Context, DiagnosticRequest) (DiagnosticSnapshot, error) {
		return DiagnosticSnapshot{}, nil
	}))

	recorder := serveMonitoring(t, handler, http.MethodPost, "/monitoring")

	assert.Equal(t, http.StatusMethodNotAllowed, recorder.Code)
	assert.Equal(t, "GET, HEAD", recorder.Header().Get(headerAllow))
}
