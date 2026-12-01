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
	"piko.sh/goastutil"
)

type primitiveCase struct {
	name                 string
	predeclared          bool
	comparablePrimitive  bool
	coerciblePrimitive   bool
	parsablePrimitive    bool
	markupFreePrimitive  bool
	expectedStringerKind StringerKind
}

func primitiveCases() []primitiveCase {
	return []primitiveCase{
		{name: NameBool, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: true, expectedStringerKind: StringerBool},
		{name: NameString, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: false, expectedStringerKind: StringerIdentity},
		{name: NameInt, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: true, expectedStringerKind: StringerSignedInteger},
		{name: NameInt8, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: true, expectedStringerKind: StringerSignedInteger},
		{name: NameInt16, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: true, expectedStringerKind: StringerSignedInteger},
		{name: NameInt32, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: true, expectedStringerKind: StringerSignedInteger},
		{name: NameInt64, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: true, expectedStringerKind: StringerSignedInteger},
		{name: NameRune, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: false, markupFreePrimitive: false, expectedStringerKind: StringerRune},
		{name: NameUint, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: true, expectedStringerKind: StringerUnsignedInteger},
		{name: NameUint8, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: true, expectedStringerKind: StringerUnsignedInteger},
		{name: NameUint16, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: true, expectedStringerKind: StringerUnsignedInteger},
		{name: NameUint32, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: true, expectedStringerKind: StringerUnsignedInteger},
		{name: NameUint64, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: true, expectedStringerKind: StringerUnsignedInteger},
		{name: nameUintptr, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: false, markupFreePrimitive: true, expectedStringerKind: StringerUnsignedInteger},
		{name: NameByte, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: false, markupFreePrimitive: true, expectedStringerKind: StringerUnsignedInteger},
		{name: NameFloat32, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: true, expectedStringerKind: StringerFloat32},
		{name: NameFloat64, predeclared: true, comparablePrimitive: true, coerciblePrimitive: true, parsablePrimitive: true, markupFreePrimitive: true, expectedStringerKind: StringerFloat64},
		{name: NameComplex64, predeclared: true, comparablePrimitive: true, coerciblePrimitive: false, parsablePrimitive: false, markupFreePrimitive: true, expectedStringerKind: StringerNone},
		{name: NameComplex128, predeclared: true, comparablePrimitive: true, coerciblePrimitive: false, parsablePrimitive: false, markupFreePrimitive: true, expectedStringerKind: StringerNone},
		{name: nameAny, predeclared: true, comparablePrimitive: false, coerciblePrimitive: false, parsablePrimitive: false, markupFreePrimitive: false, expectedStringerKind: StringerNone},
		{name: NameError, predeclared: true, comparablePrimitive: false, coerciblePrimitive: false, parsablePrimitive: false, markupFreePrimitive: false, expectedStringerKind: StringerNone},
		{name: nameComparable, predeclared: true, comparablePrimitive: false, coerciblePrimitive: false, parsablePrimitive: false, markupFreePrimitive: false, expectedStringerKind: StringerNone},
		{name: NameEmptyInterface, predeclared: true, comparablePrimitive: false, coerciblePrimitive: false, parsablePrimitive: false, markupFreePrimitive: false, expectedStringerKind: StringerNone},
		{name: nameNil, predeclared: true, comparablePrimitive: false, coerciblePrimitive: false, parsablePrimitive: false, markupFreePrimitive: false, expectedStringerKind: StringerNone},
		{name: "Cents", predeclared: false, comparablePrimitive: false, coerciblePrimitive: false, parsablePrimitive: false, markupFreePrimitive: false, expectedStringerKind: StringerNone},
		{name: "time.Time", predeclared: false, comparablePrimitive: false, coerciblePrimitive: false, parsablePrimitive: false, markupFreePrimitive: false, expectedStringerKind: StringerNone},
		{name: "", predeclared: false, comparablePrimitive: false, coerciblePrimitive: false, parsablePrimitive: false, markupFreePrimitive: false, expectedStringerKind: StringerNone},
	}
}

func TestIsPredeclared(t *testing.T) {
	t.Parallel()

	for _, testCase := range primitiveCases() {
		assert.Equal(t, testCase.predeclared, IsPredeclared(testCase.name), testCase.name)
	}
}

func TestIsTypeExpressionKeyword(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		keyword bool
	}{
		{name: "function", keyword: true},
		{name: "builtin_function", keyword: true},
		{name: "struct", keyword: true},
		{name: "map", keyword: true},
		{name: "slice", keyword: true},
		{name: "chan", keyword: true},
		{name: "func", keyword: true},
		{name: "true", keyword: true},
		{name: "false", keyword: true},
		{name: NameInt, keyword: false},
		{name: nameNil, keyword: false},
		{name: "Function", keyword: false},
		{name: "", keyword: false},
	}
	for _, testCase := range testCases {
		assert.Equal(t, testCase.keyword, IsTypeExpressionKeyword(testCase.name), testCase.name)
	}
}

func TestPredeclaredAndKeywordsTogetherMatchTheSetTheyReplace(t *testing.T) {
	t.Parallel()

	names := []string{
		"function", "builtin_function", "struct", "map", "slice", "chan", "func", "true", "false",
		"interface{}", "Cents", "time.Time", "", "slices", "Map", "comparablething",
	}
	for _, testCase := range primitiveCases() {
		names = append(names, testCase.name)
	}
	for _, name := range names {
		assert.Equal(t, goastutil.IsPrimitiveOrBuiltin(name), IsPredeclared(name) || IsTypeExpressionKeyword(name), name)
	}
}

func TestIsComparablePrimitive(t *testing.T) {
	t.Parallel()

	for _, testCase := range primitiveCases() {
		assert.Equal(t, testCase.comparablePrimitive, IsComparablePrimitive(testCase.name), testCase.name)
	}
}

func TestIsCoerciblePrimitive(t *testing.T) {
	t.Parallel()

	for _, testCase := range primitiveCases() {
		assert.Equal(t, testCase.coerciblePrimitive, IsCoerciblePrimitive(testCase.name), testCase.name)
	}
}

func TestIsParsablePrimitive(t *testing.T) {
	t.Parallel()

	for _, testCase := range primitiveCases() {
		assert.Equal(t, testCase.parsablePrimitive, IsParsablePrimitive(testCase.name), testCase.name)
	}
}

func TestIsMarkupFreePrimitive(t *testing.T) {
	t.Parallel()

	for _, testCase := range primitiveCases() {
		assert.Equal(t, testCase.markupFreePrimitive, IsMarkupFreePrimitive(testCase.name), testCase.name)
	}
}

func TestStringerKindOf(t *testing.T) {
	t.Parallel()

	for _, testCase := range primitiveCases() {
		assert.Equal(t, testCase.expectedStringerKind, StringerKindOf(testCase.name), testCase.name)
	}
}

func TestBasicKindCoversEveryName(t *testing.T) {
	t.Parallel()

	for _, testCase := range primitiveCases() {
		if testCase.predeclared {
			_, ok := basicKinds[testCase.name]
			assert.True(t, ok, testCase.name)
		}
	}
	assert.Len(t, basicKinds, 24)
}
