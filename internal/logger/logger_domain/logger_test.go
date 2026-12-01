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

package logger_domain_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	spanAllocationBudget = 5
)

func TestSpan_RecordsCarryEverySpanAttributeInOrder(t *testing.T) {
	var output bytes.Buffer
	base := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	logger := logger_domain.NewLogger(base, noop.NewTracerProvider().Tracer("test")).
		With(logger_domain.String("with", "1"))

	ctx, outer, outerLogger := logger.Span(t.Context(), "outer", logger_domain.String("outer", "2"))
	defer outer.End()
	spanCtx, inner, innerLogger := outerLogger.Span(ctx, "inner", logger_domain.String("inner", "3"))
	defer inner.End()

	innerLogger.Info(spanCtx, "message", logger_domain.String("record", "4"))
	innerLogger.With(logger_domain.String("later", "5")).Warn(spanCtx, "derived")

	lines := bytes.Split(bytes.TrimSpace(output.Bytes()), []byte("\n"))
	require.Len(t, lines, 2)
	assert.Contains(t, string(lines[0]), `"with":"1","outer":"2","inner":"3","record":"4"`)
	assert.Contains(t, string(lines[1]), `"with":"1","outer":"2","inner":"3","later":"5"`)
}

func TestSpan_UnrecordedSpanWithoutRecordsAllocatesLittle(t *testing.T) {
	base := slog.New(slog.NewJSONHandler(&bytes.Buffer{}, &slog.HandlerOptions{Level: slog.LevelWarn}))
	logger := logger_domain.NewLogger(base, noop.NewTracerProvider().Tracer("test"))
	ctx := t.Context()

	allocations := testing.AllocsPerRun(200, func() {
		spanCtx, span, spanLogger := logger.Span(ctx, "resolve",
			logger_domain.String("importPath", "app/partials/card.pk"),
			logger_domain.String("containingFilePath", "/app/pages/index.pk"))
		spanLogger.Trace(spanCtx, "not handled")
		span.End()
	})

	assert.LessOrEqual(t, allocations, float64(spanAllocationBudget))
}

func TestSpan_StackTraceRecordsCarrySpanAttributes(t *testing.T) {
	testCases := []struct {
		emit func(t *testing.T, ctx context.Context, spanLogger *logger_domain.Logger)
		name string
	}{
		{
			name: "Error",
			emit: func(_ *testing.T, ctx context.Context, spanLogger *logger_domain.Logger) {
				spanLogger.Error(ctx, "failed")
			},
		},
		{
			name: "ReportError",
			emit: func(_ *testing.T, ctx context.Context, spanLogger *logger_domain.Logger) {
				spanLogger.ReportError(ctx, nil, errors.New("boom"), "failed")
			},
		},
		{
			name: "Panic",
			emit: func(t *testing.T, ctx context.Context, spanLogger *logger_domain.Logger) {
				assert.PanicsWithValue(t, "failed", func() {
					spanLogger.Panic(ctx, "failed")
				})
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var output bytes.Buffer
			base := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
			logger := logger_domain.NewLogger(base, noop.NewTracerProvider().Tracer("test"))

			spanCtx, span, spanLogger := logger.Span(t.Context(), "operation", logger_domain.String("spanKey", "spanValue"))
			defer span.End()

			testCase.emit(t, spanCtx, spanLogger)

			assert.Contains(t, output.String(), `"spanKey":"spanValue"`)
			assert.Contains(t, output.String(), `"msg":"failed"`)
			assert.Contains(t, output.String(), `"stack_trace"`)
		})
	}
}
