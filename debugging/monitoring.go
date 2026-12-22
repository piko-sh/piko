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
	"fmt"
	"net/http"
	"reflect"
	"strconv"

	"piko.sh/piko/internal/monitoring/monitoring_domain"
)

const (
	// traceIDLength is the length of a hexadecimal trace ID.
	traceIDLength = 32
)

var (
	// ErrMonitoringUnavailable reports that application monitoring is not enabled.
	ErrMonitoringUnavailable = monitoring_domain.ErrDiagnosticsUnavailable

	// errMonitoringSnapshotTimeout is the cause given when a snapshot outlasts its
	// budget.
	errMonitoringSnapshotTimeout = errors.New("monitoring snapshot exceeded its time budget")
)

// DiagnosticSnapshot is a point-in-time view over the monitoring collectors.
type DiagnosticSnapshot = monitoring_domain.DiagnosticSnapshot

// DiagnosticRequest selects the trace and limit of a diagnostic snapshot.
type DiagnosticRequest = monitoring_domain.DiagnosticRequest

// MonitoringProvider collects diagnostic snapshots. The server returned by piko.New
// implements it.
type MonitoringProvider interface {
	// DiagnosticSnapshot collects a snapshot, stopping when the context ends.
	DiagnosticSnapshot(ctx context.Context, request DiagnosticRequest) (DiagnosticSnapshot, error)
}

// MonitoringHandler serves a diagnostic snapshot as JSON. Mount it only where trusted
// clients can reach it.
//
// The request must use GET or HEAD and may set limit (1 to 256) and trace_id (32
// hexadecimal characters). The snapshot is given the monitoring timeout. The response is
// 501 Not Implemented when monitoring is off and 504 Gateway Timeout when the snapshot
// outlasts its budget.
//
// Takes provider (MonitoringProvider) which collects the snapshot; nil, including a
// typed nil, answers 501.
// Takes opts (...Option) which set the timeout and size limit.
//
// Returns http.HandlerFunc which serves the snapshot.
func MonitoringHandler(provider MonitoringProvider, opts ...Option) http.HandlerFunc {
	c := newConfig(opts)
	available := !isNilProvider(provider)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(headerCacheControl, cacheControlNoStore)
		if !allowMethods(w, r, http.MethodGet, http.MethodHead) {
			return
		}
		request, err := parseDiagnosticRequest(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if !available {
			http.Error(w, ErrMonitoringUnavailable.Error(), http.StatusNotImplemented)
			return
		}

		ctx, cancel := context.WithTimeoutCause(r.Context(), c.monitoringTimeout, errMonitoringSnapshotTimeout)
		defer cancel()
		snapshot, err := provider.DiagnosticSnapshot(ctx, request)
		if err != nil {
			http.Error(w, err.Error(), monitoringErrorStatus(err))
			return
		}
		writeJSON(w, c.maxCaptureBytes, snapshot)
	}
}

// parseDiagnosticRequest validates the limit and trace ID in the query string.
//
// Takes r (*http.Request) which holds the query.
//
// Returns DiagnosticRequest which holds the validated settings.
// Returns error describing the first invalid setting.
func parseDiagnosticRequest(r *http.Request) (DiagnosticRequest, error) {
	query := r.URL.Query()
	request := DiagnosticRequest{TraceID: "", Limit: monitoring_domain.DefaultDiagnosticLimit}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > monitoring_domain.MaxDiagnosticLimit {
			return request, fmt.Errorf("limit must be 1..%d", monitoring_domain.MaxDiagnosticLimit)
		}
		request.Limit = limit
	}
	if traceID := query.Get("trace_id"); traceID != "" {
		if !validTraceID(traceID) {
			return request, errors.New("trace_id must be 32 hexadecimal characters")
		}
		request.TraceID = traceID
	}
	return request, nil
}

// validTraceID reports whether a value is a 32-character hexadecimal trace ID.
//
// Takes value (string) which is checked.
//
// Returns bool which is true for a well-formed trace ID.
func validTraceID(value string) bool {
	if len(value) != traceIDLength {
		return false
	}
	for index := range len(value) {
		character := value[index]
		isDigit := character >= '0' && character <= '9'
		isLowerHex := character >= 'a' && character <= 'f'
		isUpperHex := character >= 'A' && character <= 'F'
		if !isDigit && !isLowerHex && !isUpperHex {
			return false
		}
	}
	return true
}

// monitoringErrorStatus chooses the HTTP status for a failed snapshot.
//
// Takes err (error) which is the snapshot failure.
//
// Returns int which is the HTTP status code.
func monitoringErrorStatus(err error) int {
	switch {
	case errors.Is(err, ErrMonitoringUnavailable):
		return http.StatusNotImplemented
	case errors.Is(err, errMonitoringSnapshotTimeout), errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout
	case errors.Is(err, context.Canceled):
		return http.StatusRequestTimeout
	default:
		return http.StatusInternalServerError
	}
}

// isNilProvider reports whether a provider is nil, including a nil pointer held in the
// interface.
//
// Takes provider (MonitoringProvider) which is checked.
//
// Returns bool which is true when calling the provider would use a nil value.
func isNilProvider(provider MonitoringProvider) bool {
	if provider == nil {
		return true
	}
	value := reflect.ValueOf(provider)
	switch value.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Interface, reflect.Chan:
		return value.IsNil()
	default:
		return false
	}
}
