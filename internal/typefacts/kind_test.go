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
	"go/parser"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ref(t *testing.T, typeString string) TypeRef {
	t.Helper()
	expression, err := parser.ParseExpr(typeString)
	require.NoError(t, err)
	return TypeRef{Expression: expression, PackageAlias: "", CanonicalPackagePath: "", Underlying: ""}
}

func named(t *testing.T, typeString, canonicalPath, underlying string) TypeRef {
	t.Helper()
	typeRef := ref(t, typeString)
	typeRef.CanonicalPackagePath = canonicalPath
	typeRef.Underlying = underlying
	return typeRef
}

func TestKindOf(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		typeRef  TypeRef
		expected Kind
	}{
		{name: "int", typeRef: ref(t, "int"), expected: KindSignedInteger},
		{name: "rune", typeRef: ref(t, "rune"), expected: KindSignedInteger},
		{name: "byte", typeRef: ref(t, "byte"), expected: KindUnsignedInteger},
		{name: "uintptr", typeRef: ref(t, "uintptr"), expected: KindUnsignedInteger},
		{name: "float32", typeRef: ref(t, "float32"), expected: KindFloat},
		{name: "complex128", typeRef: ref(t, "complex128"), expected: KindComplex},
		{name: "bool", typeRef: ref(t, "bool"), expected: KindBool},
		{name: "string", typeRef: ref(t, "string"), expected: KindString},
		{name: "error", typeRef: ref(t, "error"), expected: KindInterface},
		{name: "any", typeRef: ref(t, "any"), expected: KindInterface},
		{name: "comparable", typeRef: ref(t, "comparable"), expected: KindInterface},
		{name: "interface literal", typeRef: ref(t, "interface{}"), expected: KindInterface},
		{name: "nil", typeRef: ref(t, "nil"), expected: KindNil},
		{name: "struct", typeRef: ref(t, "models.User"), expected: KindOther},
		{name: "slice", typeRef: ref(t, "[]int"), expected: KindOther},
		{name: "named int", typeRef: named(t, "Cents", "example.com/shop", "int64"), expected: KindSignedInteger},
		{name: "named struct", typeRef: named(t, "shop.Cart", "example.com/shop", "struct{Items []string}"), expected: KindOther},
		{name: "decimal by path", typeRef: named(t, "m.Decimal", MathsPackagePath, "struct{}"), expected: KindDecimal},
		{name: "bigint legacy alias", typeRef: ref(t, "maths.BigInt"), expected: KindBigInt},
		{name: "money legacy alias", typeRef: ref(t, "maths.Money"), expected: KindMoney},
		{name: "foreign maths alias", typeRef: named(t, "maths.Decimal", "example.com/maths", "struct{}"), expected: KindOther},
		{name: "missing expression", typeRef: TypeRef{Expression: nil, PackageAlias: "", CanonicalPackagePath: "", Underlying: "int"}, expected: KindOther},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.expected, kindOf(testCase.typeRef))
		})
	}
}
