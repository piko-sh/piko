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

package lsp_adapters

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/inspector/inspector_domain"
)

type emptyTypeFacts struct{}

func (emptyTypeFacts) TypeFactsKey() string {
	return "empty"
}

func (emptyTypeFacts) Weaken() annotator_dto.WeakTypeFacts {
	return nil
}

type emptyPreparedTypeFacts struct {
	emptyTypeFacts
}

func (emptyPreparedTypeFacts) Prepared() *inspector_domain.PreparedTypes {
	return nil
}

func TestTypeFactsInspector_RejectsHandlesWithoutPreparedTypes(t *testing.T) {
	t.Parallel()
	inspector := NewTypeFactsInspector()

	testCases := []struct {
		facts annotator_dto.TypeFacts
		name  string
	}{
		{name: "nil handle", facts: nil},
		{name: "handle of another kind", facts: emptyTypeFacts{}},
		{name: "handle without prepared types", facts: emptyPreparedTypeFacts{}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			querier, ok := inspector.InspectorFor(testCase.facts)

			assert.False(t, ok)
			assert.Nil(t, querier)
			symbols, err := inspector.WorkspaceSymbols(t.Context(), testCase.facts)
			require.NoError(t, err)
			assert.Empty(t, symbols)
		})
	}
}
