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
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/wdk/maths"
)

func TestValueToString_MatchesHTMLTargetRuntimeFormatter(t *testing.T) {
	t.Parallel()

	five := 5
	label := `a <b> & "c"`
	var nilInt *int
	var nilStringer *time.Time
	type point struct {
		X *int
		Y int
	}

	testCases := []struct {
		value any
		name  string
		want  string
	}{
		{name: "nil", value: nil, want: ""},
		{name: "string", value: label, want: label},
		{name: "bytes", value: []byte("xy"), want: "xy"},
		{name: "int", value: 42, want: "42"},
		{name: "float", value: 1.5, want: "1.5"},
		{name: "bool", value: true, want: "true"},
		{name: "pointer to int", value: &five, want: "5"},
		{name: "pointer to string", value: &label, want: label},
		{name: "typed nil pointer", value: nilInt, want: ""},
		{name: "typed nil Stringer", value: nilStringer, want: ""},
		{name: "slice", value: []string{"a", "b"}, want: "[a b]"},
		{name: "map", value: map[string]int{"k": 1}, want: "map[k:1]"},
		{name: "Stringer", value: time.Duration(1500) * time.Millisecond, want: "1.5s"},
		{name: "maths decimal", value: maths.NewDecimalFromString("1.50"), want: maths.NewDecimalFromString("1.50").MustString()},
		{name: "struct holding a pointer", value: point{X: &five, Y: 2}, want: ast_domain.FormatDereferenced(point{X: &five, Y: 2})},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			treeText := ValueToString(testCase.value)
			assert.Equal(t, testCase.want, treeText)
			assert.Equal(t, treeText, string(ast_domain.AppendValueText(nil, testCase.value)))
			assert.Equal(t, string(ast_domain.AppendHTMLEscaped(nil, treeText)), string(ast_domain.AppendValueEscaped(nil, testCase.value)))
		})
	}
}

type formatTextMarshaler struct {
	Value string
}

func (marshaler formatTextMarshaler) MarshalText() ([]byte, error) {
	return []byte("text:" + marshaler.Value), nil
}

type formatPointerStringer struct {
	Value string
}

func (stringer *formatPointerStringer) String() string {
	return "pointer:" + stringer.Value
}

func formatParityValues(text string, integer int64, floatBits uint64, flag bool) map[string]any {
	number := int(integer)
	float := math.Float64frombits(floatBits)
	var (
		nilInt        *int
		nilString     *string
		nilDoubleText **string
		nilStruct     *formatPlain
		nilStringer   *testStringer
		nilPointerStr *formatPointerStringer
		nilMarshaler  *formatTextMarshaler
		nilDecimal    *maths.Decimal
		nilSlice      []string
		nilMap        map[string]int
		nilInterface  fmt.Stringer
		typedNilError error = (*formatCycleError)(nil)
		textPointer         = &text
		numberPointer       = &number
	)
	return map[string]any{
		"string":                    text,
		"bytes":                     []byte(text),
		"int":                       number,
		"int8":                      int8(integer),
		"int16":                     int16(integer),
		"int32":                     int32(integer),
		"int64":                     integer,
		"uint":                      uint(integer),
		"uint8":                     uint8(integer),
		"uint16":                    uint16(integer),
		"uint32":                    uint32(integer),
		"uint64":                    uint64(integer),
		"float32":                   math.Float32frombits(uint32(floatBits)),
		"float64":                   float,
		"bool":                      flag,
		"string pointer":            textPointer,
		"int pointer":               numberPointer,
		"float pointer":             &float,
		"bool pointer":              &flag,
		"double string pointer":     &textPointer,
		"nil int pointer":           nilInt,
		"nil string pointer":        nilString,
		"nil double string":         nilDoubleText,
		"nil struct pointer":        nilStruct,
		"nil stringer pointer":      nilStringer,
		"nil pointer receiver":      nilPointerStr,
		"nil marshaler pointer":     nilMarshaler,
		"nil decimal pointer":       nilDecimal,
		"nil slice":                 nilSlice,
		"nil map":                   nilMap,
		"nil interface":             nilInterface,
		"typed nil error":           typedNilError,
		"untyped nil":               nil,
		"string slice":              []string{text, "second"},
		"int slice":                 []int{number, 2},
		"float slice":               []float64{float, 0.5},
		"pointer slice":             []*int{numberPointer, nil},
		"any slice":                 []any{text, number, nil, numberPointer},
		"string map":                map[string]int{text: number, "zz": 1},
		"pointer map":               map[string]*int{text: numberPointer, "nil": nil},
		"struct":                    formatPlain{Name: text, Count: number},
		"struct pointer":            &formatPlain{Name: text, Count: number},
		"struct with pointer":       formatWithPointer{Ref: textPointer, Name: text},
		"stringer":                  testStringer{value: text},
		"stringer pointer":          &testStringer{value: text},
		"pointer receiver stringer": &formatPointerStringer{Value: text},
		"text marshaler":            formatTextMarshaler{Value: text},
		"text marshaler pointer":    &formatTextMarshaler{Value: text},
		"error":                     errors.New(text),
		"decimal":                   maths.NewDecimalFromInt(integer),
		"decimal pointer":           new(maths.NewDecimalFromInt(integer)),
		"bigint":                    maths.NewBigIntFromInt(integer),
		"nested pointers":           formatWithNestedPointer{Inner: &formatInner{Label: text}, Items: []formatWithPointer{{Ref: textPointer, Name: text}}},
	}
}

type formatCycleError struct{}

func (*formatCycleError) Error() string {
	return "cycle"
}

func assertValueTextParity(t *testing.T, values map[string]any) {
	t.Helper()
	for name, value := range values {
		treeText := ValueToString(value)
		assert.Equal(t, treeText, string(ast_domain.AppendValueText(nil, value)), "%s: unescaped text", name)
		assert.Equal(t, string(ast_domain.AppendHTMLEscaped(nil, treeText)), string(ast_domain.AppendValueEscaped(nil, value)), "%s: escaped text", name)
		assert.NotContains(t, treeText, "0xc0", "%s: the text must not leak a heap address", name)
	}
}

func FuzzValueToString_MatchesTheHTMLTargetFormatter(f *testing.F) {
	f.Add("plain", int64(42), uint64(0x3ff8000000000000), true)
	f.Add(`<b>&"'`, int64(math.MinInt64), uint64(0x7ff8000000000001), false)
	f.Add("", int64(0), uint64(0x8000000000000000), false)
	f.Add("\xff\xfe", int64(-1), uint64(0x7ff0000000000000), true)
	f.Add("map key", int64(math.MaxInt64), uint64(0xfff0000000000000|0x7f800000), true)

	f.Fuzz(func(t *testing.T, text string, integer int64, floatBits uint64, flag bool) {
		assertValueTextParity(t, formatParityValues(text, integer, floatBits, flag))
	})
}

func TestValueToString_MatchesTheHTMLTargetFormatterForEveryValueKind(t *testing.T) {
	t.Parallel()

	assertValueTextParity(t, formatParityValues(`<b>&"'`, -7, math.Float64bits(math.NaN()), true))
	assertValueTextParity(t, formatParityValues("", 0, math.Float64bits(math.Inf(-1)), false))
}
