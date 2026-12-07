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

package generator_helpers

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

func TestMidendStaticActionPayloadMatchesRuntimeEncoder(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		payload pagecontract_dto.ActionPayload
	}{
		{name: "nil arguments", payload: pagecontract_dto.ActionPayload{Function: "handle"}},
		{name: "empty arguments", payload: pagecontract_dto.ActionPayload{Function: "handle", Args: []pagecontract_dto.ActionArgument{}}},
		{
			name: "event and form markers",
			payload: pagecontract_dto.ActionPayload{Function: "submit", Args: []pagecontract_dto.ActionArgument{
				{Type: "e"},
				{Type: "f"},
			}},
		},
		{
			name: "scalar literals",
			payload: pagecontract_dto.ActionPayload{Function: "save", Args: []pagecontract_dto.ActionArgument{
				{Type: analysis.StaticArgumentType, Value: `say "hi" & <42>`},
				{Type: analysis.StaticArgumentType, Value: int64(-7)},
				{Type: analysis.StaticArgumentType, Value: 1.5},
				{Type: analysis.StaticArgumentType, Value: 1e21},
				{Type: analysis.StaticArgumentType, Value: true},
			}},
		},
		{
			name: "unicode and control characters",
			payload: pagecontract_dto.ActionPayload{Function: "café", Args: []pagecontract_dto.ActionArgument{
				{Type: analysis.StaticArgumentType, Value: "東京 \U0001F680\n\t\x01"},
			}},
		},
		{
			name: "nested object and array literals",
			payload: pagecontract_dto.ActionPayload{Function: "update", Args: []pagecontract_dto.ActionArgument{
				{Type: analysis.StaticArgumentType, Value: map[string]any{
					"zeta":  int64(1),
					"alpha": []any{"a", int64(2), 2.5, false, map[string]any{"y": "b", "x": int64(3)}},
				}},
			}},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, encodeActionPayloadString(testCase.payload), analysis.EncodeStaticActionPayload(testCase.payload))
		})
	}
}
