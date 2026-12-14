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

package query_collector_grpcpwk

import (
	"context"
	"fmt"
	"regexp"
	"runtime/debug"
	"time"

	"piko.sh/piko"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk"
)

const (
	// maxStatementLen bounds the redacted SQL text per record so one pathological statement
	// cannot bloat a telemetry frame.
	maxStatementLen = 4096

	// maxErrorLen bounds the redacted error string per record so one pathological error
	// cannot bloat a telemetry frame.
	maxErrorLen = 512

	// maxDBSystemLen bounds the db.system label. Every real value is a short dialect name.
	maxDBSystemLen = 64

	// rawInputCap bounds the raw statement/error text fed to the redaction regexps before
	// the final cap is applied.
	rawInputCap = 16 * maxStatementLen
)

var (
	_ piko.QueryObserver = (*Collector)(nil)

	// sqlDollarStringLit matches Postgres dollar-quoted string literals ($tag$...$tag$,
	// including the empty-tag $$...$$ form).
	sqlDollarStringLit = regexp.MustCompile(`\$[A-Za-z0-9_]*\$.*?\$[A-Za-z0-9_]*\$`)

	// sqlEStringLit matches Postgres escape-string literals (E'...'), whose bodies may
	// contain backslash escapes (\') as well as doubled single-quote escapes (two single
	// quotes).
	sqlEStringLit = regexp.MustCompile(`[eE]'(?:[^'\\]|''|\\.)*'`)

	// sqlStringLit matches single-quoted SQL string literals, handling doubled single-quote
	// escapes. Redacting these to '?' keeps PII in non-parameterised SQL or DB error strings
	// from reaching the remote sink, and tightens grouping.
	sqlStringLit = regexp.MustCompile(`'(?:[^']|'')*'`)

	// sqlHexLit matches hexadecimal integer literals (0x1A). Redacting these keeps PII
	// encoded in hex off-box; it runs before sqlNumLit so the leading 0 is not consumed.
	sqlHexLit = regexp.MustCompile(`\b0[xX][0-9A-Fa-f]+\b`)

	// sqlNumLit matches standalone numeric literals, including an optional leading sign, a
	// decimal part, and a scientific exponent.
	sqlNumLit = regexp.MustCompile(`(^|[^\w.])[-+]?\d+(?:\.\d+)?(?:[eE][-+]?\d+)?\b`)
)

// Collector queues query statistics for the telemetry client.
type Collector struct {
	// client queues query statistics for delivery.
	client *telemetry_grpcpwk.Client
}

// ObserveQuery masks common SQL literals and queues a query sample without waiting for
// delivery.
//
// Use parameterised queries because literal matching can miss sensitive data. The
// collector logs and recovers panics during processing.
//
// Takes obs (*piko.QueryObservation) which supplies the query details and is never
// retained.
func (c *Collector) ObserveQuery(ctx context.Context, obs *piko.QueryObservation) {
	if c == nil || c.client == nil || obs == nil {
		return
	}

	defer func() {
		if r := recover(); r != nil {
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "recovered panic while observing query",
				logger_domain.String("panic", fmt.Sprint(r)),
				logger_domain.String("stack", string(debug.Stack())))
		}
	}()

	var attributes []telemetry_grpcpwk.KeyValue

	rawStatement, statementTruncated := telemetry_grpcpwk.TruncateUTF8(obs.Statement, rawInputCap)
	statement, statementCapped := telemetry_grpcpwk.TruncateUTF8(redactSQL(rawStatement), maxStatementLen)
	if statementTruncated || statementCapped {
		attributes = append(attributes, telemetry_grpcpwk.KeyValue{Key: "truncated", Value: "statement"})
	}

	if obs.System != "" {
		system, systemTruncated := telemetry_grpcpwk.TruncateUTF8(obs.System, maxDBSystemLen)
		attributes = append(attributes, telemetry_grpcpwk.KeyValue{Key: "db.system", Value: system})
		if systemTruncated {
			attributes = append(attributes, telemetry_grpcpwk.KeyValue{Key: "truncated", Value: "db.system"})
		}
	}

	status, errorMessage := telemetry_grpcpwk.OutcomeOk, ""
	if obs.Err != nil {
		status = telemetry_grpcpwk.OutcomeError
		rawError, errorTruncated := telemetry_grpcpwk.TruncateUTF8(obs.Err.Error(), rawInputCap)
		var errorCapped bool
		errorMessage, errorCapped = telemetry_grpcpwk.TruncateUTF8(redactSQL(rawError), maxErrorLen)
		if errorTruncated || errorCapped {
			attributes = append(attributes, telemetry_grpcpwk.KeyValue{Key: "truncated", Value: "error"})
		}
	}

	c.client.AddQueryStatistic(ctx, telemetry_grpcpwk.QueryStatistic{
		Connection:            obs.Connection,
		Statement:             statement,
		Operation:             obs.Operation,
		Status:                status,
		Error:                 errorMessage,
		Attributes:            attributes,
		DurationMilliseconds:  obs.DurationMs,
		Rows:                  obs.Rows,
		Calls:                 1,
		TimestampMilliseconds: time.Now().UnixMilli(),
	})
}

// New creates a query observer for a shared telemetry client.
//
// Takes client (*telemetry_grpcpwk.Client) which the caller owns and closes.
//
// Returns *Collector which queues observations without waiting and may drop them under
// load.
func New(client *telemetry_grpcpwk.Client) *Collector {
	return &Collector{client: client}
}

// redactSQL masks common literals in SQL statements and database errors.
//
// Matching covers single-quoted strings, PostgreSQL escape strings and single-line
// dollar-quoted strings. Multiline dollar-quoted text and dialect-specific forms such as
// double-quoted strings can remain visible.
//
// Takes s (string) which contains the statement or error text.
//
// Returns string which replaces matched strings with '?' and decimal, scientific and
// hexadecimal numbers with ?.
func redactSQL(s string) string {
	s = sqlDollarStringLit.ReplaceAllString(s, "'?'")
	s = sqlEStringLit.ReplaceAllString(s, "'?'")
	s = sqlStringLit.ReplaceAllString(s, "'?'")
	s = sqlHexLit.ReplaceAllString(s, "?")
	s = sqlNumLit.ReplaceAllString(s, "${1}?")
	return s
}
