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

package ast_domain

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

func TestEncodeActionValueJSON_AllNumericTypes(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		value any
		want  string
	}{
		{name: "int8", value: int8(42), want: "42"},
		{name: "int16", value: int16(1000), want: "1000"},
		{name: "int32", value: int32(100000), want: "100000"},
		{name: "int64", value: int64(9223372036854775807), want: "9223372036854775807"},
		{name: "uint", value: uint(42), want: "42"},
		{name: "uint8", value: uint8(255), want: "255"},
		{name: "uint16", value: uint16(65535), want: "65535"},
		{name: "uint32", value: uint32(4294967295), want: "4294967295"},
		{name: "uint64", value: uint64(18446744073709551615), want: "18446744073709551615"},
		{name: "float32", value: float32(3.14), want: "3.14"},
		{name: "float64", value: float64(2.718281828), want: "2.718281828"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var buffer []byte
			encodeActionValueJSON(&buffer, tc.value, 0)
			assert.Equal(t, tc.want, string(buffer))
		})
	}
}

func TestEncodeActionValueJSON_DefaultFallback(t *testing.T) {
	t.Parallel()

	t.Run("byte slice", func(t *testing.T) {
		t.Parallel()

		var buffer []byte
		encodeActionValueJSON(&buffer, []byte("hello"), 0)

		assert.Equal(t, `"hello"`, string(buffer))
	})

	t.Run("struct via Sprintf", func(t *testing.T) {
		t.Parallel()

		type custom struct{ X int }
		var buffer []byte
		encodeActionValueJSON(&buffer, custom{X: 42}, 0)

		assert.Contains(t, string(buffer), "42")
	})
}

func TestActionValueText(t *testing.T) {
	t.Parallel()

	t.Run("string passthrough", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, "hello", actionValueText("hello"))
	})

	t.Run("byte slice", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, "world", actionValueText([]byte("world")))
	})

	t.Run("other type fallback", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, "42", actionValueText(42))
	})

	t.Run("bool fallback", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, "true", actionValueText(true))
	})
}

func TestEncodeActionPayloadJSON_NonFiniteFloatsEncodeAsNull(t *testing.T) {
	t.Parallel()

	for _, value := range []any{math.NaN(), math.Inf(1), float32(math.Inf(-1))} {
		var buffer []byte
		EncodeActionPayloadJSON(&buffer, &pagecontract_dto.ActionPayload{
			Function: "fn",
			Args:     []pagecontract_dto.ActionArgument{{Type: "s", Value: value}},
		})
		assert.Equal(t, `{"f":"fn","a":[{"t":"s","v":null}]}`, string(buffer))
	}
}

func TestEncodeActionValueJSON_DepthLimit(t *testing.T) {
	t.Parallel()

	nestedSlices := func(levels int) any {
		var value any = 1
		for range levels {
			value = []any{value}
		}
		return value
	}
	nestedMaps := func(levels int) any {
		var value any = 1
		for range levels {
			value = map[string]any{"k": value}
		}
		return value
	}
	t.Run("slices at exactly the limit keep the innermost value", func(t *testing.T) {
		t.Parallel()

		var buffer []byte
		encodeActionValueJSON(&buffer, nestedSlices(MaxActionPayloadDepth), 0)

		want := strings.Repeat("[", MaxActionPayloadDepth) + "1" + strings.Repeat("]", MaxActionPayloadDepth)
		assert.Equal(t, want, string(buffer))
	})

	t.Run("slices one past the limit write null for the deepest array", func(t *testing.T) {
		t.Parallel()

		var buffer []byte
		encodeActionValueJSON(&buffer, nestedSlices(MaxActionPayloadDepth+1), 0)

		want := strings.Repeat("[", MaxActionPayloadDepth) + "null" + strings.Repeat("]", MaxActionPayloadDepth)
		assert.Equal(t, want, string(buffer))
	})

	t.Run("maps one past the limit write null for the deepest object", func(t *testing.T) {
		t.Parallel()

		var atLimit, pastLimit []byte
		encodeActionValueJSON(&atLimit, nestedMaps(MaxActionPayloadDepth), 0)
		encodeActionValueJSON(&pastLimit, nestedMaps(MaxActionPayloadDepth+1), 0)

		assert.Equal(t, strings.Repeat(`{"k":`, MaxActionPayloadDepth)+"1"+strings.Repeat("}", MaxActionPayloadDepth), string(atLimit))
		assert.Equal(t, strings.Repeat(`{"k":`, MaxActionPayloadDepth)+"null"+strings.Repeat("}", MaxActionPayloadDepth), string(pastLimit))
	})

	t.Run("a slice that contains itself stops at the limit", func(t *testing.T) {
		t.Parallel()

		self := []any{nil}
		self[0] = self
		var buffer []byte
		encodeActionValueJSON(&buffer, self, 0)

		want := strings.Repeat("[", MaxActionPayloadDepth) + "null" + strings.Repeat("]", MaxActionPayloadDepth)
		assert.Equal(t, want, string(buffer))
	})

	t.Run("a map that contains itself stops at the limit", func(t *testing.T) {
		t.Parallel()

		self := map[string]any{}
		self["self"] = self
		var buffer []byte
		encodeActionValueJSON(&buffer, self, 0)

		want := strings.Repeat(`{"self":`, MaxActionPayloadDepth) + "null" + strings.Repeat("}", MaxActionPayloadDepth)
		assert.Equal(t, want, string(buffer))
	})

	t.Run("reflected containers that contain themselves stop at the limit", func(t *testing.T) {
		t.Parallel()

		type selfSlice []any
		sliceSelf := selfSlice{nil}
		sliceSelf[0] = sliceSelf
		type selfMap map[string]any
		mapSelf := selfMap{}
		mapSelf["self"] = mapSelf

		var sliceBuffer, mapBuffer []byte
		encodeActionValueJSON(&sliceBuffer, sliceSelf, 0)
		encodeActionValueJSON(&mapBuffer, mapSelf, 0)

		assert.Equal(t, strings.Repeat("[", MaxActionPayloadDepth)+"null"+strings.Repeat("]", MaxActionPayloadDepth), string(sliceBuffer))
		assert.Equal(t, strings.Repeat(`{"self":`, MaxActionPayloadDepth)+"null"+strings.Repeat("}", MaxActionPayloadDepth), string(mapBuffer))
	})
}
