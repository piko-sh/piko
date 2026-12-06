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

package driven_code_emitter_go_literal

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/logger/logger_domain"
)

func TestBuildPartialRenderCalls_LogsThroughTheContextLogger(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		passedProps map[string]ast_domain.PropValue
		wantMessage string
	}{
		{
			name:        "a static partial reports its hoisted render call",
			passedProps: map[string]ast_domain.PropValue{},
			wantMessage: "Generating hoisted render call for static partial",
		},
		{
			name:        "a loop-dependent partial reports that it is skipped",
			passedProps: map[string]ast_domain.PropValue{"item": {IsLoopDependent: true}},
			wantMessage: "Skipping hoisted render call for loop-dependent partial",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var buffer bytes.Buffer
			handler := slog.NewJSONHandler(&buffer, &slog.HandlerOptions{Level: logger_domain.LevelTrace})
			ctx := logger_domain.WithLogger(t.Context(), logger_domain.New(slog.New(handler), "test"))

			invocations := []*annotator_dto.PartialInvocation{
				{
					InvocationKey:     "key1",
					PartialAlias:      "MyPartial",
					PartialHashedName: "partial123",
					InvokerHashedName: "main123",
					PassedProps:       tc.passedProps,
					RequestOverrides:  map[string]ast_domain.PropValue{},
					Location:          ast_domain.Location{Line: 1, Column: 1},
				},
			}

			createTestAstBuilder().buildPartialRenderCalls(ctx, createTestAnnotationResultWithInvocations(invocations), invocations)

			assert.Contains(t, buffer.String(), tc.wantMessage)
			assert.Contains(t, buffer.String(), `"invocationKey":"key1"`)
		})
	}
}
