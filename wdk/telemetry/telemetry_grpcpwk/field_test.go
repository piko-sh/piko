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

package telemetry_grpcpwk

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
)

type textStruct struct {
	Name string
}

func TestFieldValueKeepsTypes(t *testing.T) {
	instant := time.Date(2026, 3, 4, 5, 6, 7, 0, time.FixedZone("", 7200))
	tests := []struct {
		input any
		name  string
		want  wire.Value
	}{
		{name: "string", input: "text", want: wire.StringValue("text")},
		{name: "int", input: 42, want: wire.IntValue(42)},
		{name: "small uint", input: uint64(7), want: wire.IntValue(7)},
		{name: "float", input: 1.5, want: wire.FloatValue(1.5)},
		{name: "bool", input: true, want: wire.BoolValue(true)},
		{name: "duration", input: 2 * time.Second, want: wire.IntValue(int64(2 * time.Second))},
		{name: "time", input: instant, want: wire.TimeValue(instant)},
		{name: "nil", input: nil, want: wire.NullValue()},
		{name: "error", input: errors.New("boom"), want: wire.StringValue("boom")},
		{name: "struct", input: textStruct{Name: "a"}, want: wire.StringValue("{a}")},
		{name: "list", input: []int{1, 2}, want: wire.ListValue(wire.IntValue(1), wire.IntValue(2))},
		{name: "map", input: map[string]any{"k": "v"}, want: wire.MapValue(map[string]wire.Value{"k": wire.StringValue("v")})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := FieldValue(tc.input, FieldLimits{})
			assert.False(t, changed)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestFieldValueAppliesLimits(t *testing.T) {
	t.Run("long strings are shortened at a rune boundary", func(t *testing.T) {
		got, changed := FieldValue(strings.Repeat("é", 10), FieldLimits{MaxStringBytes: 5})
		require.True(t, changed)
		text, ok := got.AsString()
		require.True(t, ok)
		assert.Equal(t, "éé", text)
	})
	t.Run("lists keep their first values", func(t *testing.T) {
		got, changed := FieldValue([]int{1, 2, 3, 4, 5}, FieldLimits{MaxNodes: 3})
		require.True(t, changed)
		assert.Equal(t, wire.ListValue(wire.IntValue(1), wire.IntValue(2)), got)
	})
	t.Run("maps keep their first keys in order", func(t *testing.T) {
		got, changed := FieldValue(map[string]int{"c": 3, "a": 1, "b": 2}, FieldLimits{MaxNodes: 3})
		require.True(t, changed)
		assert.Equal(t, wire.MapValue(map[string]wire.Value{"a": wire.IntValue(1), "b": wire.IntValue(2)}), got)
	})
	t.Run("map keys are shortened", func(t *testing.T) {
		got, changed := FieldValue(map[string]string{strings.Repeat("k", 9): "v"}, FieldLimits{MaxStringBytes: 3})
		require.True(t, changed)
		assert.Equal(t, wire.MapValue(map[string]wire.Value{"kkk": wire.StringValue("v")}), got)
	})
	t.Run("deep values become a marker", func(t *testing.T) {
		got, changed := FieldValue([]any{[]any{[]any{1}}}, FieldLimits{MaxDepth: 2})
		require.True(t, changed)
		assert.Equal(t, wire.StringValue(valueTooLargeText), got)
	})
	t.Run("long byte slices are shortened", func(t *testing.T) {
		got, changed := FieldValue([]byte("abcdef"), FieldLimits{MaxStringBytes: 4})
		require.True(t, changed)
		assert.Equal(t, wire.BytesValue([]byte("abcd")), got)
	})
}

func TestValueCapsPrunesWithoutTouchingTheOriginal(t *testing.T) {
	var truncations atomic.Uint64
	caps := valueCaps{truncations: &truncations, maxStringBytes: 6, maxDepth: 2, maxNodes: 5}
	original := wire.MapValue(map[string]wire.Value{
		"deep":  wire.ListValue(wire.ListValue(wire.IntValue(1))),
		"short": wire.StringValue("ok"),
		"text":  wire.StringValue(strings.Repeat("x", 20)),
		"zz":    wire.IntValue(9),
	})
	snapshot := original

	got, changed := caps.apply(original)
	require.True(t, changed)
	assert.Equal(t, snapshot, original)
	assert.Equal(t, wire.MapValue(map[string]wire.Value{
		"deep":  wire.ListValue(wire.NullValue()),
		"short": wire.StringValue("ok"),
		"text":  wire.StringValue("xxxxxx"),
	}), got)
	assert.Equal(t, uint64(3), truncations.Load(), "one deep list, one long string and one dropped entry")

	same, changed := caps.apply(got)
	assert.False(t, changed)
	assert.Equal(t, got, same)
}

func TestValueCapsRepairsInvalidUTF8(t *testing.T) {
	caps := valueCaps{maxStringBytes: 6, maxDepth: 4, maxNodes: 4}
	got, changed := caps.apply(wire.ListValue(wire.StringValue("ab\xffcd\xff")))
	require.True(t, changed)
	items, ok := got.AsList()
	require.True(t, ok)
	text, ok := items[0].AsString()
	require.True(t, ok)
	assert.True(t, utf8.ValidString(text))
	assert.LessOrEqual(t, len(text), 6)
}

func TestStringFieldHoldsAString(t *testing.T) {
	field := StringField("key", "value")
	assert.Equal(t, "key", field.Key)
	require.NotNil(t, field.Value)
	text, ok := field.Value.AsString()
	require.True(t, ok)
	assert.Equal(t, "value", text)
}

func TestSendableCapsFieldValues(t *testing.T) {
	long := strings.Repeat("v", maxStringBytes+10)
	value := wire.ListValue(wire.StringValue(long))
	small := wire.IntValue(1)
	batch := &Batch{
		Spans:  []Span{{Attributes: []Field{{Key: "small", Value: &small}, {Key: "long", Value: &value}, {Key: "absent"}}}},
		Errors: []ErrorEvent{{Context: []Field{{Key: "long", Value: &value}}}},
	}
	sendable := batch.sendable()

	assert.Same(t, batch.Spans[0].Attributes[0].Value, sendable.Spans[0].Attributes[0].Value, "a value within the limits is shared")
	assert.Nil(t, sendable.Spans[0].Attributes[2].Value)
	for _, field := range []Field{sendable.Spans[0].Attributes[1], sendable.Errors[0].Context[0]} {
		items, ok := field.Value.AsList()
		require.True(t, ok)
		text, ok := items[0].AsString()
		require.True(t, ok)
		assert.Len(t, text, maxStringBytes)
	}
	original, _ := batch.Spans[0].Attributes[1].Value.AsList()
	originalText, _ := original[0].AsString()
	assert.Equal(t, long, originalText, "the caller's value is never changed")

	got := roundTrip(t, batch)
	require.Len(t, got.Spans[0].Attributes, 3)
	assert.Nil(t, got.Spans[0].Attributes[2].Value)
}
