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
	"time"
)

const (
	// DiagnosticSnapshotSchema names the version of the DiagnosticSnapshot shape.
	DiagnosticSnapshotSchema = "piko.monitoring/1"

	// DefaultDiagnosticLimit is the number of spans and watchdog events returned when the
	// request does not set a limit.
	DefaultDiagnosticLimit = 64

	// MaxDiagnosticLimit is the largest number of spans and watchdog events a snapshot
	// returns.
	MaxDiagnosticLimit = 256

	// diagnosticClockNote explains how to compare timestamps from different collectors.
	diagnosticClockNote = "server collector timestamps; correlate by trace ID, not by wall clock"
)

var (
	// ErrDiagnosticsUnavailable reports that application monitoring is not enabled, so
	// no diagnostic snapshot can be collected.
	ErrDiagnosticsUnavailable = errors.New("application monitoring is not enabled")
)

// DiagnosticRequest selects what a diagnostic snapshot contains.
type DiagnosticRequest struct {
	// TraceID, when set, limits the spans to one trace (32 hexadecimal characters).
	TraceID string

	// Limit caps the spans and watchdog events returned. Zero or less uses
	// DefaultDiagnosticLimit; values above MaxDiagnosticLimit are capped.
	Limit int
}

// DiagnosticAvailability reports which collectors were present for a snapshot.
type DiagnosticAvailability struct {
	// Watchdog is true when the runtime watchdog is enabled.
	Watchdog bool `json:"watchdog"`

	// Profiling is true when on-demand profiling is available.
	Profiling bool `json:"profiling"`

	// OTel is true when the in-memory span store is available.
	OTel bool `json:"otel"`

	// System is true when the system statistics collector is available.
	System bool `json:"system"`
}

// DiagnosticSnapshot is a point-in-time view over the existing monitoring collectors.
// Collecting it starts no polling and enables no collector.
type DiagnosticSnapshot struct {
	// Watchdog is the watchdog status; nil when the watchdog is not enabled.
	Watchdog *WatchdogStatusInfo `json:"watchdog,omitzero"`

	// Profiling is the on-demand profiling status; nil when profiling is not available.
	Profiling *ProfilingStatus `json:"profiling,omitzero"`

	// System holds the system statistics; nil when the collector is not available.
	System *SystemStats `json:"system,omitzero"`

	// Schema names the version of this shape.
	Schema string `json:"schema"`

	// TraceID echoes the trace filter of the request, if any.
	TraceID string `json:"trace_id,omitzero"`

	// Clock explains how to compare timestamps from different collectors.
	Clock string `json:"clock"`

	// WatchdogEvents are the most recent watchdog events.
	WatchdogEvents []WatchdogEventInfo `json:"watchdog_events,omitzero"`

	// Spans are the most recent spans, or the spans of the requested trace.
	Spans []SpanData `json:"spans,omitzero"`

	// Limit is the effective cap on spans and watchdog events.
	Limit int `json:"limit"`

	// Available reports which collectors were present.
	Available DiagnosticAvailability `json:"available"`

	// SpansTruncated is true when more spans matched than Limit allows.
	SpansTruncated bool `json:"spans_truncated,omitzero"`
}

// DiagnosticSnapshot collects a snapshot from the existing monitoring, watchdog,
// profiling and span collectors.
//
// The context is checked before each collector runs. When it ends part way through, the
// snapshot holds what was collected so far and the error carries the context cause.
//
// Takes request (DiagnosticRequest) which selects the trace and the limit.
//
// Returns DiagnosticSnapshot which holds the collected data.
// Returns error wrapping ErrDiagnosticsUnavailable when the service is nil, or the
// context cause when the context ends during collection.
func (s *Service) DiagnosticSnapshot(ctx context.Context, request DiagnosticRequest) (DiagnosticSnapshot, error) {
	limit := request.Limit
	if limit < 1 {
		limit = DefaultDiagnosticLimit
	}
	limit = min(limit, MaxDiagnosticLimit)

	result := DiagnosticSnapshot{
		Watchdog:       nil,
		Profiling:      nil,
		System:         nil,
		Schema:         DiagnosticSnapshotSchema,
		TraceID:        request.TraceID,
		Clock:          diagnosticClockNote,
		WatchdogEvents: nil,
		Spans:          nil,
		Limit:          limit,
		Available:      DiagnosticAvailability{},
		SpansTruncated: false,
	}
	if s == nil {
		return result, ErrDiagnosticsUnavailable
	}

	s.mu.RLock()
	watchdog, profiling, store, system := s.watchdogInspector, s.profilingController, s.store, s.systemCollector
	s.mu.RUnlock()

	result.Available = DiagnosticAvailability{
		Watchdog:  watchdog != nil,
		Profiling: profiling != nil,
		OTel:      store != nil,
		System:    system != nil,
	}

	if watchdog != nil {
		if err := diagnosticContextError(ctx, "watchdog"); err != nil {
			return result, err
		}
		result.Watchdog = watchdog.GetWatchdogStatus(ctx)
		result.WatchdogEvents = watchdog.ListEvents(ctx, limit, time.Time{}, "")
	}
	if profiling != nil {
		if err := diagnosticContextError(ctx, "profiling"); err != nil {
			return result, err
		}
		result.Profiling = profiling.Status(ctx)
	}
	if system != nil {
		if err := diagnosticContextError(ctx, "system"); err != nil {
			return result, err
		}
		result.System = new(system.GetStats())
	}
	if store != nil {
		if err := diagnosticContextError(ctx, "spans"); err != nil {
			return result, err
		}
		result.Spans, result.SpansTruncated = diagnosticSpans(store, request.TraceID, limit)
	}
	return result, nil
}

// diagnosticSpans returns the most recent spans, or those of one trace, capped at
// limit.
//
// Takes store (*TelemetryStore) which holds the spans.
// Takes traceID (string) which selects one trace when not empty.
// Takes limit (int) which caps the spans returned.
//
// Returns []SpanData which holds the spans.
// Returns bool which is true when more spans of the trace matched than limit allows.
func diagnosticSpans(store *TelemetryStore, traceID string, limit int) ([]SpanData, bool) {
	if traceID == "" {
		return store.GetSpans(limit, false), false
	}
	spans := store.GetSpanByTraceID(traceID)
	if len(spans) > limit {
		return spans[:limit], true
	}
	return spans, false
}

// diagnosticContextError reports the context cause when the context has ended.
//
// Takes step (string) which names the collector about to run.
//
// Returns error carrying the context cause, or nil when the context is still live.
func diagnosticContextError(ctx context.Context, step string) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("diagnostic snapshot stopped before %s: %w", step, context.Cause(ctx))
}
