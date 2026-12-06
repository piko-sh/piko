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

func TestIsNumeric(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		typeRef  TypeRef
		expected bool
	}{
		{name: "int", typeRef: ref(t, "int"), expected: true},
		{name: "uint8", typeRef: ref(t, "uint8"), expected: true},
		{name: "float64", typeRef: ref(t, "float64"), expected: true},
		{name: "named int64", typeRef: named(t, "Cents", "example.com/shop", "int64"), expected: true},
		{name: "duration", typeRef: named(t, "time.Duration", "time", "int64"), expected: true},
		{name: "error", typeRef: ref(t, "error"), expected: false},
		{name: "any", typeRef: ref(t, "any"), expected: false},
		{name: "comparable", typeRef: ref(t, "comparable"), expected: false},
		{name: "complex64", typeRef: ref(t, "complex64"), expected: false},
		{name: "map", typeRef: ref(t, "map[string]int"), expected: false},
		{name: "slice", typeRef: ref(t, "[]int"), expected: false},
		{name: "chan", typeRef: ref(t, "chan int"), expected: false},
		{name: "func", typeRef: ref(t, "func() int"), expected: false},
		{name: "bool", typeRef: ref(t, "bool"), expected: false},
		{name: "string", typeRef: ref(t, "string"), expected: false},
		{name: "nil", typeRef: ref(t, "nil"), expected: false},
		{name: "decimal", typeRef: ref(t, "maths.Decimal"), expected: false},
		{name: "named string", typeRef: named(t, "Label", "example.com/shop", "string"), expected: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.expected, IsNumeric(testCase.typeRef))
		})
	}
}

func TestIsInteger(t *testing.T) {
	t.Parallel()

	assert.True(t, IsInteger(ref(t, "int32")))
	assert.True(t, IsInteger(named(t, "Count", "example.com/shop", "uint")))
	assert.False(t, IsInteger(ref(t, "float32")))
	assert.False(t, IsInteger(ref(t, "maths.BigInt")))
}

func TestFamilyOf(t *testing.T) {
	t.Parallel()

	assert.Equal(t, FamilyStandard, FamilyOf(ref(t, "int")))
	assert.Equal(t, FamilyStandard, FamilyOf(named(t, "Cents", "example.com/shop", "int64")))
	assert.Equal(t, FamilyDecimal, FamilyOf(ref(t, "maths.Decimal")))
	assert.Equal(t, FamilyBigInt, FamilyOf(named(t, "m.BigInt", MathsPackagePath, "struct{}")))
	assert.Equal(t, FamilyNone, FamilyOf(ref(t, "error")))
	assert.Equal(t, FamilyNone, FamilyOf(ref(t, "maths.Money")))
	assert.Equal(t, FamilyNone, FamilyOf(ref(t, "complex128")))
}
