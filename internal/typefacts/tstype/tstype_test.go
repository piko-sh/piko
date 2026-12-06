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

package tstype

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestOf(t *testing.T) {
	t.Parallel()

	item := &inspector_dto.CompositePart{TypeString: "*models.Item", CompositeType: inspector_dto.CompositeTypePointer,
		CompositeParts: []*inspector_dto.CompositePart{{TypeString: "models.Item"}}}
	testCases := []struct {
		field    *inspector_dto.Field
		name     string
		declared string
		wire     string
	}{
		{name: "string", field: &inspector_dto.Field{TypeString: "string"}, declared: "string", wire: "string"},
		{name: "named int", field: &inspector_dto.Field{TypeString: "app.Count", UnderlyingTypeString: "int"}, declared: "number", wire: "number"},
		{name: "any", field: &inspector_dto.Field{TypeString: "any"}, declared: "unknown", wire: "unknown"},
		{name: "error", field: &inspector_dto.Field{TypeString: "error"}, declared: "Error | null", wire: "Error | null"},
		{name: "time", field: &inspector_dto.Field{TypeString: "time.Time", UnderlyingTypeString: "struct{}"}, declared: "Time", wire: "string"},
		{name: "uuid", field: &inspector_dto.Field{TypeString: "uuid.UUID"}, declared: "UUID", wire: "string"},
		{name: "slice of pointers", field: &inspector_dto.Field{TypeString: "[]*models.Item", CompositeType: inspector_dto.CompositeTypeSlice,
			CompositeParts: []*inspector_dto.CompositePart{item}}, declared: "(Item | null)[]", wire: "(Item | null)[]"},
		{name: "map", field: &inspector_dto.Field{TypeString: "map[string]int", CompositeType: inspector_dto.CompositeTypeMap,
			CompositeParts: []*inspector_dto.CompositePart{{Role: "key", TypeString: "string"}, {Role: "value", TypeString: "int"}}},
			declared: "Record<string, number>", wire: "Record<string, number>"},
		{name: "nil field", field: nil, declared: "unknown", wire: "unknown"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.declared, Of(testCase.field, ModeDeclared))
			assert.Equal(t, testCase.wire, Of(testCase.field, ModeWire))
		})
	}
}

func TestOfTypeString(t *testing.T) {
	t.Parallel()

	testCases := map[string]string{
		"string":                  "string",
		"*int64":                  "number | null",
		"[]string":                "string[]",
		"[]*models.Item":          "(Item | null)[]",
		"map[string][]int":        "Record<string, number[]>",
		"map[string]map[int]bool": "Record<string, Record<number, boolean>>",
		"time.Time":               "string",
		"any":                     "unknown",
		"map[broken":              "Record<string, unknown>",
	}
	for typeString, want := range testCases {
		assert.Equal(t, want, OfTypeString(typeString, ModeWire), typeString)
	}
}

func TestOfTypeString_GenericInstantiations(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		typeString string
		declared   string
		wire       string
	}{
		{name: "canonical qualified argument", typeString: "example.org/m.Page[example.org/m.User]", declared: "Page<User>", wire: "Page<User>"},
		{name: "alias qualified argument", typeString: "m.Page[m.User]", declared: "Page<User>", wire: "Page<User>"},
		{name: "dotted module path", typeString: "gopkg.in/yaml.v3.Box[gopkg.in/yaml.v3.Node]", declared: "Box<Node>", wire: "Box<Node>"},
		{name: "several arguments", typeString: "example.org/m.Pair[string, example.org/m.Cents]", declared: "Pair<string, Cents>", wire: "Pair<string, Cents>"},
		{name: "nested instantiation", typeString: "example.org/m.Page[example.org/m.Box[int]]", declared: "Page<Box<number>>", wire: "Page<Box<number>>"},
		{name: "composite argument", typeString: "example.org/m.Page[map[string][]*example.org/m.User]", declared: "Page<Record<string, (User | null)[]>>", wire: "Page<Record<string, (User | null)[]>>"},
		{name: "wire string argument", typeString: "example.org/m.Page[time.Time]", declared: "Page<Time>", wire: "Page<string>"},
		{name: "unqualified generic", typeString: "Box[int]", declared: "Box<number>", wire: "Box<number>"},
		{name: "unbalanced brackets", typeString: "example.org/m.Page[example.org/m.User", declared: "Page[example.org/m.User", wire: "Page[example.org/m.User"},
		{name: "trailing text after arguments", typeString: "example.org/m.Page[int]x", declared: "Page[int]x", wire: "Page[int]x"},
		{name: "closed before end", typeString: "example.org/m.Page[int][int]", declared: "Page[int][int]", wire: "Page[int][int]"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.declared, OfTypeString(testCase.typeString, ModeDeclared))
			assert.Equal(t, testCase.wire, OfTypeString(testCase.typeString, ModeWire))
		})
	}
}

func TestOf_QualifiedGenericField(t *testing.T) {
	t.Parallel()

	field := &inspector_dto.Field{
		TypeString:          "models.Page[models.User]",
		CanonicalTypeString: "example.org/app/models.Page[example.org/app/models.User]",
		CompositeType:       inspector_dto.CompositeTypeGeneric,
	}

	assert.Equal(t, "Page<User>", Of(field, ModeDeclared))
	assert.Equal(t, "Page<User>", Of(field, ModeWire))
}

func TestOf_CompositeEdgeCases(t *testing.T) {
	t.Parallel()

	nested := &inspector_dto.Field{CompositeType: inspector_dto.CompositeTypeSlice, CompositeParts: []*inspector_dto.CompositePart{{
		CompositeType: inspector_dto.CompositeTypeMap,
		CompositeParts: []*inspector_dto.CompositePart{
			{Role: "key", TypeString: "string"},
			{Role: "value", CompositeType: inspector_dto.CompositeTypeArray, CompositeParts: []*inspector_dto.CompositePart{{TypeString: "int"}}},
		},
	}}}

	assert.Equal(t, "Record<string, number[]>[]", Of(nested, ModeDeclared))
	assert.Equal(t, "unknown[]", Of(&inspector_dto.Field{CompositeType: inspector_dto.CompositeTypeSlice}, ModeDeclared))
	assert.Equal(t, "unknown | null", Of(&inspector_dto.Field{CompositeType: inspector_dto.CompositeTypePointer}, ModeDeclared))
	assert.Equal(t, "unknown[]", Of(&inspector_dto.Field{CompositeType: inspector_dto.CompositeTypeSlice, CompositeParts: []*inspector_dto.CompositePart{nil}}, ModeDeclared))
	assert.Equal(t, "Record<string, unknown>", Of(&inspector_dto.Field{CompositeType: inspector_dto.CompositeTypeMap}, ModeDeclared))
	assert.Equal(t, "unknown", Of(&inspector_dto.Field{CompositeType: inspector_dto.CompositeType(99)}, ModeDeclared))
	assert.Equal(t, "Box<number>", Of(&inspector_dto.Field{TypeString: "pkg.Box[int]", CompositeType: inspector_dto.CompositeTypeGeneric}, ModeDeclared))
}

func TestPrimitiveToTypeScript(t *testing.T) {
	testCases := []struct {
		name               string
		typeString         string
		underlyingType     string
		expectedTypeScript string
	}{
		{name: "string maps to string", typeString: "string", underlyingType: "", expectedTypeScript: "string"},
		{name: "int maps to number", typeString: "int", underlyingType: "", expectedTypeScript: "number"},
		{name: "bool maps to boolean", typeString: "bool", underlyingType: "", expectedTypeScript: "boolean"},
		{name: "any maps to unknown", typeString: "any", underlyingType: "", expectedTypeScript: "unknown"},
		{name: "error maps to Error or null", typeString: "error", underlyingType: "", expectedTypeScript: "Error | null"},
		{name: "qualified type strips package prefix", typeString: "pkg.Foo", underlyingType: "", expectedTypeScript: "Foo"},
		{name: "named type with underlying int maps to number", typeString: "MyCounter", underlyingType: "int", expectedTypeScript: "number"},
		{name: "float32 maps to number", typeString: "float32", underlyingType: "", expectedTypeScript: "number"},
		{name: "float64 maps to number", typeString: "float64", underlyingType: "", expectedTypeScript: "number"},
		{name: "interface{} maps to unknown", typeString: "interface{}", underlyingType: "", expectedTypeScript: "unknown"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := Of(&inspector_dto.Field{TypeString: tc.typeString, UnderlyingTypeString: tc.underlyingType}, ModeDeclared)
			assert.Equal(t, tc.expectedTypeScript, got, "type %q with underlying %q", tc.typeString, tc.underlyingType)
		})
	}
}

func TestCompositeToTypeScript(t *testing.T) {
	testCases := []struct {
		name     string
		field    *inspector_dto.Field
		expected string
	}{
		{
			name: "slice of string produces string[]",
			field: &inspector_dto.Field{
				CompositeType: inspector_dto.CompositeTypeSlice,
				CompositeParts: []*inspector_dto.CompositePart{
					{
						TypeString:    "string",
						CompositeType: inspector_dto.CompositeTypeNone,
					},
				},
			},
			expected: "string[]",
		},
		{
			name: "map of string to int produces Record",
			field: &inspector_dto.Field{
				CompositeType: inspector_dto.CompositeTypeMap,
				CompositeParts: []*inspector_dto.CompositePart{
					{
						TypeString:    "string",
						Role:          "key",
						CompositeType: inspector_dto.CompositeTypeNone,
					},
					{
						TypeString:    "int",
						Role:          "value",
						CompositeType: inspector_dto.CompositeTypeNone,
					},
				},
			},
			expected: "Record<string, number>",
		},
		{
			name: "pointer to string produces string or null",
			field: &inspector_dto.Field{
				CompositeType: inspector_dto.CompositeTypePointer,
				CompositeParts: []*inspector_dto.CompositePart{
					{
						TypeString:    "string",
						CompositeType: inspector_dto.CompositeTypeNone,
					},
				},
			},
			expected: "string | null",
		},
		{
			name: "array of int produces number[]",
			field: &inspector_dto.Field{
				CompositeType: inspector_dto.CompositeTypeArray,
				CompositeParts: []*inspector_dto.CompositePart{
					{
						TypeString:    "int",
						CompositeType: inspector_dto.CompositeTypeNone,
					},
				},
			},
			expected: "number[]",
		},
		{
			name: "generic type falls back to primitive conversion",
			field: &inspector_dto.Field{
				CompositeType:  inspector_dto.CompositeTypeGeneric,
				TypeString:     "pkg.Box",
				CompositeParts: nil,
			},
			expected: "Box",
		},
		{
			name: "unknown composite type returns unknown",
			field: &inspector_dto.Field{
				CompositeType: inspector_dto.CompositeTypeChan,
			},
			expected: "unknown",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, Of(tc.field, ModeDeclared))
		})
	}
}

func TestGoTypeToTypeScriptCompletionDetailStrings(t *testing.T) {
	testCases := []struct {
		field *inspector_dto.Field
		want  string
	}{
		{field: &inspector_dto.Field{TypeString: "string"}, want: "string"},
		{field: &inspector_dto.Field{TypeString: "int64"}, want: "number"},
		{field: &inspector_dto.Field{TypeString: "bool"}, want: "boolean"},
		{field: &inspector_dto.Field{TypeString: "any"}, want: "unknown"},
		{field: &inspector_dto.Field{TypeString: "error"}, want: "Error | null"},
		{field: &inspector_dto.Field{TypeString: "models.Status", UnderlyingTypeString: "string"}, want: "string"},
		{field: &inspector_dto.Field{TypeString: "time.Time", UnderlyingTypeString: "struct{}"}, want: "Time"},
		{field: &inspector_dto.Field{
			TypeString:     "[]string",
			CompositeType:  inspector_dto.CompositeTypeSlice,
			CompositeParts: []*inspector_dto.CompositePart{{TypeString: "string"}},
		}, want: "string[]"},
		{field: &inspector_dto.Field{
			TypeString:    "map[string]int",
			CompositeType: inspector_dto.CompositeTypeMap,
			CompositeParts: []*inspector_dto.CompositePart{
				{Role: "key", TypeString: "string"},
				{Role: "value", TypeString: "int"},
			},
		}, want: "Record<string, number>"},
		{field: &inspector_dto.Field{
			TypeString:     "*models.User",
			CompositeType:  inspector_dto.CompositeTypePointer,
			CompositeParts: []*inspector_dto.CompositePart{{TypeString: "models.User"}},
		}, want: "User | null"},
	}
	for _, testCase := range testCases {
		assert.Equal(t, testCase.want, Of(testCase.field, ModeDeclared), testCase.field.TypeString)
	}
}

func TestOfRecognisesWireStringsByIdentity(t *testing.T) {
	t.Parallel()

	aliasedTime := &inspector_dto.Field{TypeString: "stdtime.Time", CanonicalTypeString: "time.Time", UnderlyingTypeString: "struct{}"}
	localTime := &inspector_dto.Field{TypeString: "time.Time", CanonicalTypeString: "example.com/app/time.Time", UnderlyingTypeString: "struct{}"}
	aliasedUUID := &inspector_dto.Field{TypeString: "id.UUID", CanonicalTypeString: "github.com/google/uuid.UUID", UnderlyingTypeString: "[16]byte"}
	timeElement := &inspector_dto.Field{TypeString: "[]stdtime.Time", CompositeType: inspector_dto.CompositeTypeSlice,
		CompositeParts: []*inspector_dto.CompositePart{{TypeString: "stdtime.Time", CanonicalTypeString: "time.Time"}}}

	assert.Equal(t, "string", Of(aliasedTime, ModeWire), "time.Time imported under an alias travels as a string")
	assert.Equal(t, "Time", Of(aliasedTime, ModeDeclared))
	assert.Equal(t, "Time", Of(localTime, ModeWire), "a type named Time in another package is not time.Time")
	assert.Equal(t, "string", Of(aliasedUUID, ModeWire))
	assert.Equal(t, "string[]", Of(timeElement, ModeWire))
}

func TestOfMapsEveryPredeclaredTypeByKind(t *testing.T) {
	t.Parallel()

	testCases := map[string]string{
		"uintptr":    "number",
		"rune":       "number",
		"complex128": "unknown",
		"comparable": "unknown",
		"bool":       "boolean",
	}
	for typeString, want := range testCases {
		assert.Equal(t, want, Of(&inspector_dto.Field{TypeString: typeString}, ModeDeclared), typeString)
	}
	assert.Equal(t, "number", Of(&inspector_dto.Field{TypeString: "app.Handle", UnderlyingTypeString: "uintptr"}, ModeDeclared))
}

func TestOfEncodesByteSlicesAsStringsOnTheWire(t *testing.T) {
	t.Parallel()

	bytesField := &inspector_dto.Field{TypeString: "[]byte", CompositeType: inspector_dto.CompositeTypeSlice,
		CompositeParts: []*inspector_dto.CompositePart{{TypeString: "byte"}}}
	byteArray := &inspector_dto.Field{TypeString: "[4]byte", CompositeType: inspector_dto.CompositeTypeArray,
		CompositeParts: []*inspector_dto.CompositePart{{TypeString: "byte"}}}

	assert.Equal(t, "string", Of(bytesField, ModeWire))
	assert.Equal(t, "number[]", Of(bytesField, ModeDeclared))
	assert.Equal(t, "number[]", Of(byteArray, ModeWire), "only slices are base64 encoded")
	assert.Equal(t, "string", OfTypeString("[]uint8", ModeWire))
	assert.Equal(t, "number[]", OfTypeString("[]byte", ModeDeclared))
}
