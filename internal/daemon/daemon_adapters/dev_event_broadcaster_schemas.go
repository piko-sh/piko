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
	"context"
	"net/http"
	"slices"
	"time"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/limitutil"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/runeutil"
)

const (
	// schemaDiagnosticsEventName is the SSE event that carries schema diagnostics.
	schemaDiagnosticsEventName = "schema-diagnostics"

	// defaultMaxDevSchemaDiagnostics caps how many diagnostics one schema-diagnostics event
	// carries.
	defaultMaxDevSchemaDiagnostics = 100

	// defaultMaxDevSchemaScopes caps how many schema scopes are kept for newly connected
	// clients.
	defaultMaxDevSchemaScopes = 256

	// defaultMaxDevSchemaTextRunes caps the length of a message, code or path in a schema
	// diagnostic.
	defaultMaxDevSchemaTextRunes = 2000
)

// SchemaDiagnosticLimits bounds the schema diagnostics sent to the dev tools.
//
// Zero or negative fields use the defaults.
type SchemaDiagnosticLimits struct {
	// MaxDiagnostics caps how many diagnostics one event carries.
	MaxDiagnostics int

	// MaxScopes caps how many schema scopes are kept for newly connected clients.
	MaxScopes int

	// MaxTextRunes caps the length of a message, code or path.
	MaxTextRunes int
}

// DevSchemaDiagnostic is one schema finding shown in the dev tools.
type DevSchemaDiagnostic struct {
	// Severity is "error", "warning", "info" or "debug".
	Severity string `json:"severity"`

	// Code identifies the rule, such as a Periwinkle code.
	Code string `json:"code"`

	// Message explains the finding.
	Message string `json:"message"`

	// File is the schema file or directory the finding is about.
	File string `json:"file"`

	// Line is the one-based line, or zero when unknown.
	Line int32 `json:"line"`

	// Column is the one-based column, or zero when unknown.
	Column int32 `json:"column"`
}

// DevSchemaDiagnosticsEvent reports schema findings for a scope or clears them when the
// list is empty.
type DevSchemaDiagnosticsEvent struct {
	// Scope names the schema package or file the diagnostics belong to.
	Scope string `json:"scope"`

	// Diagnostics lists up to the configured number of findings.
	Diagnostics []DevSchemaDiagnostic `json:"diagnostics"`

	// ErrorCount is the number of errors, counting any left out of Diagnostics.
	ErrorCount int `json:"errorCount"`

	// WarningCount is the number of warnings, counting any left out of Diagnostics.
	WarningCount int `json:"warningCount"`

	// TimestampMs records the event time in milliseconds since the Unix epoch.
	TimestampMs int64 `json:"timestampMs"`

	// Truncated is true when some diagnostics were left out.
	Truncated bool `json:"truncated"`
}

// NotifySchemaDiagnostics broadcasts the latest findings for a schema.
//
// An empty list clears the scope. Clients with full queues miss the event. Once the cache
// fills, new scopes are broadcast without being saved for later clients.
//
// Takes scope (string) which names the schema package or file.
// Takes diagnostics ([]*ast_domain.Diagnostic) which lists the findings.
//
// Concurrency: Callers can broadcast diagnostics concurrently.
func (b *DevEventBroadcaster) NotifySchemaDiagnostics(ctx context.Context, scope string, diagnostics []*ast_domain.Diagnostic) {
	if b == nil || scope == "" {
		return
	}
	event := newDevSchemaDiagnosticsEvent(scope, diagnostics, b.clock.Now(), b.schemaLimits)
	msg := formatSSEMessage(schemaDiagnosticsEventName, event)
	if msg == nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Failed to marshal schema diagnostics SSE message",
			logger_domain.String("scope", event.Scope))
		return
	}

	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return
	}
	b.rememberSchemaDiagnostics(event.Scope, msg, len(event.Diagnostics) == 0)
	for ch := range b.clients {
		select {
		case ch <- msg:
		default:
		}
	}
}

// rememberSchemaDiagnostics saves or clears a scope unless the cache has no space for a
// new scope.
//
// Takes scope (string) which names the schema package or file.
// Takes msg ([]byte) which must remain unchanged while cached.
// Takes forget (bool) which removes the scope instead of storing it.
//
// Concurrency: schemaMu guards the cache.
func (b *DevEventBroadcaster) rememberSchemaDiagnostics(scope string, msg []byte, forget bool) {
	b.schemaMu.Lock()
	defer b.schemaMu.Unlock()

	if forget {
		delete(b.schemaDiagnostics, scope)
		return
	}
	if b.schemaDiagnostics == nil {
		b.schemaDiagnostics = make(map[string][]byte)
	}
	if _, known := b.schemaDiagnostics[scope]; !known && len(b.schemaDiagnostics) >= b.schemaLimits.MaxScopes {
		return
	}
	b.schemaDiagnostics[scope] = msg
}

// writeInitialSchemaDiagnostics sends stored diagnostics to a new client in scope order.
//
// Takes w (http.ResponseWriter) which is the client's response writer.
//
// Concurrency: The broadcaster releases schemaMu before writing to the client.
func (b *DevEventBroadcaster) writeInitialSchemaDiagnostics(w http.ResponseWriter) {
	b.schemaMu.Lock()
	scopes := make([]string, 0, len(b.schemaDiagnostics))
	for scope := range b.schemaDiagnostics {
		scopes = append(scopes, scope)
	}
	slices.Sort(scopes)
	messages := make([][]byte, 0, len(scopes))
	for _, scope := range scopes {
		messages = append(messages, b.schemaDiagnostics[scope])
	}
	b.schemaMu.Unlock()

	for _, msg := range messages {
		_, _ = w.Write(msg)
	}
}

// withDefaults fills non-positive limits with their defaults.
//
// Returns SchemaDiagnosticLimits which has every field positive.
func (l SchemaDiagnosticLimits) withDefaults() SchemaDiagnosticLimits {
	return SchemaDiagnosticLimits{
		MaxDiagnostics: limitutil.PositiveOr(l.MaxDiagnostics, defaultMaxDevSchemaDiagnostics),
		MaxScopes:      limitutil.PositiveOr(l.MaxScopes, defaultMaxDevSchemaScopes),
		MaxTextRunes:   limitutil.PositiveOr(l.MaxTextRunes, defaultMaxDevSchemaTextRunes),
	}
}

// newDevSchemaDiagnosticsEvent builds the SSE payload for a schema scope, keeping text
// and list sizes bounded.
//
// Takes scope (string) which names the schema package or file.
// Takes diagnostics ([]*ast_domain.Diagnostic) which lists the findings.
// Takes now (time.Time) which stamps the event.
// Takes limits (SchemaDiagnosticLimits) which bound the event, with defaults applied.
//
// Returns DevSchemaDiagnosticsEvent which holds at most limits.MaxDiagnostics findings.
func newDevSchemaDiagnosticsEvent(scope string, diagnostics []*ast_domain.Diagnostic, now time.Time, limits SchemaDiagnosticLimits) DevSchemaDiagnosticsEvent {
	event := DevSchemaDiagnosticsEvent{
		Scope:        runeutil.TruncateWithEllipsis(scope, limits.MaxTextRunes),
		Diagnostics:  make([]DevSchemaDiagnostic, 0, min(len(diagnostics), limits.MaxDiagnostics)),
		ErrorCount:   0,
		WarningCount: 0,
		TimestampMs:  now.UnixMilli(),
		Truncated:    false,
	}
	for _, diagnostic := range diagnostics {
		if diagnostic == nil {
			continue
		}
		switch diagnostic.Severity {
		case ast_domain.Error:
			event.ErrorCount++
		case ast_domain.Warning:
			event.WarningCount++
		default:
		}
		if len(event.Diagnostics) >= limits.MaxDiagnostics {
			event.Truncated = true
			continue
		}
		event.Diagnostics = append(event.Diagnostics, DevSchemaDiagnostic{
			Severity: diagnostic.Severity.String(),
			Code:     runeutil.TruncateWithEllipsis(diagnostic.Code, limits.MaxTextRunes),
			Message:  runeutil.TruncateWithEllipsis(diagnostic.Message, limits.MaxTextRunes),
			File:     runeutil.TruncateWithEllipsis(diagnostic.SourcePath, limits.MaxTextRunes),
			Line:     diagnostic.Location.Line,
			Column:   diagnostic.Location.Column,
		})
	}
	return event
}
