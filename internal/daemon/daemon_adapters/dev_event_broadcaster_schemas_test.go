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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/wdk/clock"
)

func schemaTestDiagnostic(severity ast_domain.Severity, code, message string) *ast_domain.Diagnostic {
	return ast_domain.NewDiagnosticWithCode(severity, message, "", code, ast_domain.Location{Line: 4, Column: 2}, "schemas/order.pwk")
}

func TestDevEventBroadcaster_NotifySchemaDiagnostics_BroadcastsAndClears(t *testing.T) {
	t.Parallel()
	broadcaster := NewDevEventBroadcaster()
	defer func() { _ = broadcaster.Close() }()
	client := make(chan []byte, 4)
	broadcaster.addClient(client)

	broadcaster.NotifySchemaDiagnostics(t.Context(), "schemas/order", []*ast_domain.Diagnostic{
		schemaTestDiagnostic(ast_domain.Error, "P050", "unknown type"),
		schemaTestDiagnostic(ast_domain.Warning, "S005", "breaking change"),
	})

	msg := string(<-client)
	assert.True(t, strings.HasPrefix(msg, "event: schema-diagnostics\n"))
	assert.Contains(t, msg, `"scope":"schemas/order"`)
	assert.Contains(t, msg, `"errorCount":1`)
	assert.Contains(t, msg, `"warningCount":1`)
	assert.Contains(t, msg, `"code":"P050"`)
	assert.Contains(t, msg, `"line":4`)
	assert.Len(t, broadcaster.schemaDiagnostics, 1)

	broadcaster.NotifySchemaDiagnostics(t.Context(), "schemas/order", nil)

	cleared := string(<-client)
	assert.Contains(t, cleared, `"diagnostics":[]`)
	assert.Empty(t, broadcaster.schemaDiagnostics, "a clean package is forgotten")
}

func TestDevEventBroadcaster_NotifySchemaDiagnostics_IgnoresNilAndEmptyScope(t *testing.T) {
	t.Parallel()
	var nilBroadcaster *DevEventBroadcaster
	nilBroadcaster.NotifySchemaDiagnostics(t.Context(), "schemas/order", nil)

	broadcaster := NewDevEventBroadcaster()
	defer func() { _ = broadcaster.Close() }()
	client := make(chan []byte, 1)
	broadcaster.addClient(client)

	broadcaster.NotifySchemaDiagnostics(t.Context(), "", []*ast_domain.Diagnostic{schemaTestDiagnostic(ast_domain.Error, "P050", "x")})

	assert.Empty(t, client)
	assert.Empty(t, broadcaster.schemaDiagnostics)
}

func TestDevEventBroadcaster_NewClientReceivesStoredSchemaDiagnostics(t *testing.T) {
	t.Parallel()
	broadcaster := NewDevEventBroadcaster()
	defer func() { _ = broadcaster.Close() }()
	broadcaster.NotifySchemaDiagnostics(t.Context(), "schemas/billing", []*ast_domain.Diagnostic{schemaTestDiagnostic(ast_domain.Error, "S001", "ambiguous")})
	broadcaster.NotifySchemaDiagnostics(t.Context(), "schemas/order", []*ast_domain.Diagnostic{schemaTestDiagnostic(ast_domain.Warning, "S005", "breaking")})

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/dev/events", nil)
	writer := &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
	done := make(chan struct{})
	go func() {
		defer close(done)
		broadcaster.ServeHTTP(writer, request)
	}()

	require.Eventually(t, func() bool { return broadcaster.ClientCount() == 1 }, time.Second, time.Millisecond)
	body := writer.Body()
	billing := strings.Index(body, `"scope":"schemas/billing"`)
	order := strings.Index(body, `"scope":"schemas/order"`)
	require.NotEqual(t, -1, billing)
	require.NotEqual(t, -1, order)
	assert.Less(t, billing, order, "stored scopes are replayed in order")

	require.NoError(t, broadcaster.Close())
	<-done
}

func TestDevEventBroadcaster_SchemaScopesAreBounded(t *testing.T) {
	t.Parallel()
	broadcaster := NewDevEventBroadcaster()
	defer func() { _ = broadcaster.Close() }()
	diagnostics := []*ast_domain.Diagnostic{schemaTestDiagnostic(ast_domain.Error, "P050", "x")}

	for index := range defaultMaxDevSchemaScopes + 5 {
		broadcaster.NotifySchemaDiagnostics(t.Context(), fmt.Sprintf("schemas/p%d", index), diagnostics)
	}
	assert.Len(t, broadcaster.schemaDiagnostics, defaultMaxDevSchemaScopes)

	broadcaster.NotifySchemaDiagnostics(t.Context(), "schemas/p0", diagnostics)
	assert.Len(t, broadcaster.schemaDiagnostics, defaultMaxDevSchemaScopes, "a known scope is still updated when full")
}

func TestNewDevSchemaDiagnosticsEvent_BoundsSizes(t *testing.T) {
	t.Parallel()
	diagnostics := make([]*ast_domain.Diagnostic, 0, defaultMaxDevSchemaDiagnostics+3)
	for range defaultMaxDevSchemaDiagnostics + 2 {
		diagnostics = append(diagnostics, schemaTestDiagnostic(ast_domain.Error, "P050", strings.Repeat("é", defaultMaxDevSchemaTextRunes+10)))
	}
	diagnostics = append(diagnostics, nil, schemaTestDiagnostic(ast_domain.Info, "P001", "note"))

	event := newDevSchemaDiagnosticsEvent("schemas/order", diagnostics, time.UnixMilli(42), SchemaDiagnosticLimits{}.withDefaults())

	assert.Len(t, event.Diagnostics, defaultMaxDevSchemaDiagnostics)
	assert.True(t, event.Truncated)
	assert.Equal(t, defaultMaxDevSchemaDiagnostics+2, event.ErrorCount)
	assert.Zero(t, event.WarningCount)
	assert.Equal(t, int64(42), event.TimestampMs)
	message := event.Diagnostics[0].Message
	assert.True(t, utf8.ValidString(message))
	assert.LessOrEqual(t, utf8.RuneCountInString(message), defaultMaxDevSchemaTextRunes)
	assert.Equal(t, "error", event.Diagnostics[0].Severity)
	assert.Equal(t, "schemas/order.pwk", event.Diagnostics[0].File)
}

func TestDevEventBroadcaster_NotifySchemaDiagnostics_IgnoresAfterClose(t *testing.T) {
	t.Parallel()
	broadcaster := NewDevEventBroadcaster()
	require.NoError(t, broadcaster.Close())

	broadcaster.NotifySchemaDiagnostics(t.Context(), "schemas/order", []*ast_domain.Diagnostic{
		schemaTestDiagnostic(ast_domain.Error, "P050", "after close"),
	})

	broadcaster.schemaMu.Lock()
	defer broadcaster.schemaMu.Unlock()
	assert.Empty(t, broadcaster.schemaDiagnostics, "closed broadcaster must not store new schema diagnostics")
}

func TestDevEventBroadcaster_HonoursConfiguredSchemaLimits(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	broadcaster := NewDevEventBroadcaster(
		WithSchemaDiagnosticLimits(SchemaDiagnosticLimits{MaxDiagnostics: 1, MaxScopes: 1, MaxTextRunes: 3}),
		WithDevEventClock(clock.NewMockClock(now)),
		WithDevEventClock(nil),
	)
	defer func() { _ = broadcaster.Close() }()
	diagnostics := []*ast_domain.Diagnostic{
		schemaTestDiagnostic(ast_domain.Error, "P050", "a long message"),
		schemaTestDiagnostic(ast_domain.Warning, "P051", "x"),
	}

	broadcaster.NotifySchemaDiagnostics(t.Context(), "schemas/a", diagnostics)
	broadcaster.NotifySchemaDiagnostics(t.Context(), "schemas/b", diagnostics)
	assert.Len(t, broadcaster.schemaDiagnostics, 1)

	event := newDevSchemaDiagnosticsEvent("schemas/a", diagnostics, broadcaster.clock.Now(), broadcaster.schemaLimits)
	assert.Len(t, event.Diagnostics, 1)
	assert.True(t, event.Truncated)
	assert.LessOrEqual(t, utf8.RuneCountInString(event.Diagnostics[0].Message), 3)
	assert.Equal(t, now.UnixMilli(), event.TimestampMs)
}

func TestSchemaDiagnosticLimits_WithDefaults(t *testing.T) {
	t.Parallel()

	assert.Equal(t, SchemaDiagnosticLimits{
		MaxDiagnostics: defaultMaxDevSchemaDiagnostics,
		MaxScopes:      defaultMaxDevSchemaScopes,
		MaxTextRunes:   defaultMaxDevSchemaTextRunes,
	}, SchemaDiagnosticLimits{MaxScopes: -1}.withDefaults())
}
