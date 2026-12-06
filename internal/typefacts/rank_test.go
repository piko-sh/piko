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

package typefacts

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRank(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		typeRef  TypeRef
		expected int
	}{
		{name: "decimal", typeRef: ref(t, "maths.Decimal"), expected: 12},
		{name: "bigint", typeRef: ref(t, "maths.BigInt"), expected: 11},
		{name: "float64", typeRef: ref(t, "float64"), expected: 10},
		{name: "float32", typeRef: ref(t, "float32"), expected: 9},
		{name: "int64", typeRef: ref(t, "int64"), expected: 6},
		{name: "uint64", typeRef: ref(t, "uint64"), expected: 6},
		{name: "int", typeRef: ref(t, "int"), expected: 5},
		{name: "uintptr", typeRef: ref(t, "uintptr"), expected: 5},
		{name: "rune", typeRef: ref(t, "rune"), expected: 4},
		{name: "uint16", typeRef: ref(t, "uint16"), expected: 3},
		{name: "byte", typeRef: ref(t, "byte"), expected: 2},
		{name: "bool", typeRef: ref(t, "bool"), expected: 1},
		{name: "named int64", typeRef: named(t, "Cents", "example.com/shop", "int64"), expected: 6},
		{name: "error", typeRef: ref(t, "error"), expected: rankNone},
		{name: "any", typeRef: ref(t, "any"), expected: rankNone},
		{name: "complex64", typeRef: ref(t, "complex64"), expected: rankNone},
		{name: "money", typeRef: ref(t, "maths.Money"), expected: rankNone},
		{name: "string", typeRef: ref(t, "string"), expected: rankNone},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.expected, rank(testCase.typeRef))
		})
	}
}
