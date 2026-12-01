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

func TestIsNillable(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		typeRef  TypeRef
		expected bool
	}{
		{name: "pointer", typeRef: ref(t, "*models.User"), expected: true},
		{name: "slice", typeRef: ref(t, "[]int"), expected: true},
		{name: "fixed array", typeRef: ref(t, "[3]int"), expected: false},
		{name: "map", typeRef: ref(t, "map[string]int"), expected: true},
		{name: "func", typeRef: ref(t, "func(int)"), expected: true},
		{name: "chan", typeRef: ref(t, "chan int"), expected: true},
		{name: "interface literal", typeRef: ref(t, "interface{}"), expected: true},
		{name: "error", typeRef: ref(t, "error"), expected: true},
		{name: "any", typeRef: ref(t, "any"), expected: true},
		{name: "int", typeRef: ref(t, "int"), expected: false},
		{name: "string", typeRef: ref(t, "string"), expected: false},
		{name: "nil literal", typeRef: ref(t, "nil"), expected: false},
		{name: "struct", typeRef: named(t, "models.User", "example.com/models", "struct{Name string}"), expected: false},
		{name: "named slice", typeRef: named(t, "Items", "example.com/shop", "[]string"), expected: true},
		{name: "named map", typeRef: named(t, "shop.Index", "example.com/shop", "map[string]int"), expected: true},
		{name: "named func", typeRef: named(t, "Handler", "example.com/shop", "func(int) error"), expected: true},
		{name: "named chan", typeRef: named(t, "Events", "example.com/shop", "chan string"), expected: true},
		{name: "named receive chan", typeRef: named(t, "Inbox", "example.com/shop", "<-chan string"), expected: true},
		{name: "named pointer", typeRef: named(t, "Ref", "example.com/shop", "*int"), expected: true},
		{name: "named interface", typeRef: named(t, "Reader", "example.com/shop", "interface{Read() int}"), expected: true},
		{name: "named array", typeRef: named(t, "Triple", "example.com/shop", "[3]int"), expected: false},
		{name: "named int", typeRef: named(t, "Cents", "example.com/shop", "int64"), expected: false},
		{name: "missing expression", typeRef: TypeRef{Expression: nil, PackageAlias: "", CanonicalPackagePath: "", Underlying: ""}, expected: false},
		{name: "unsafe pointer", typeRef: ref(t, "unsafe.Pointer"), expected: true},
		{name: "aliased unsafe pointer", typeRef: named(t, "u.Pointer", "unsafe", ""), expected: true},
		{name: "pointer type of another package", typeRef: named(t, "unsafe.Pointer", "example.com/unsafe", ""), expected: false},
		{name: "named unsafe pointer", typeRef: named(t, "Handle", "example.com/shop", "unsafe.Pointer"), expected: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.expected, IsNillable(testCase.typeRef))
		})
	}
}
