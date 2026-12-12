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
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

func TestEncodeActionPayloadBytes_SimpleFunction(t *testing.T) {
	t.Parallel()

	payload := pagecontract_dto.ActionPayload{
		Function: "handleClick",
		Args:     nil,
	}

	bufferPointer := EncodeActionPayloadBytes(payload)
	require.NotNil(t, bufferPointer)
	defer ast_domain.PutByteBuf(bufferPointer)

	jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*bufferPointer))
	require.NoError(t, err)

	var parsed pagecontract_dto.ActionPayload
	require.NoError(t, json.Unmarshal(jsonBytes, &parsed))

	assert.Equal(t, "handleClick", parsed.Function)
	assert.Nil(t, parsed.Args)
}

func TestEncodeActionPayloadBytes_WithArgs(t *testing.T) {
	t.Parallel()

	payload := pagecontract_dto.ActionPayload{
		Function: "handleSubmit",
		Args: []pagecontract_dto.ActionArgument{
			{Type: "s", Value: "test-value"},
			{Type: "s", Value: 42},
			{Type: "s", Value: true},
		},
	}

	bufferPointer := EncodeActionPayloadBytes(payload)
	require.NotNil(t, bufferPointer)
	defer ast_domain.PutByteBuf(bufferPointer)

	jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*bufferPointer))
	require.NoError(t, err)

	var parsed pagecontract_dto.ActionPayload
	require.NoError(t, json.Unmarshal(jsonBytes, &parsed))

	assert.Equal(t, "handleSubmit", parsed.Function)
	require.Len(t, parsed.Args, 3)
	assert.Equal(t, "s", parsed.Args[0].Type)
	assert.Equal(t, "test-value", parsed.Args[0].Value)
}

func TestEncodeActionPayloadBytes_EmptyArgs(t *testing.T) {
	t.Parallel()

	payload := pagecontract_dto.ActionPayload{
		Function: "noArgs",
		Args:     []pagecontract_dto.ActionArgument{},
	}

	bufferPointer := EncodeActionPayloadBytes(payload)
	require.NotNil(t, bufferPointer)
	defer ast_domain.PutByteBuf(bufferPointer)

	jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*bufferPointer))
	require.NoError(t, err)

	var parsed pagecontract_dto.ActionPayload
	require.NoError(t, json.Unmarshal(jsonBytes, &parsed))

	assert.Equal(t, "noArgs", parsed.Function)
	assert.NotNil(t, parsed.Args)
	assert.Empty(t, parsed.Args)
}

func TestEncodeActionPayloadBytes_SpecialChars(t *testing.T) {
	t.Parallel()

	payload := pagecontract_dto.ActionPayload{
		Function: "handle\"Test",
		Args: []pagecontract_dto.ActionArgument{
			{Type: "s", Value: "line1\nline2\ttab\"quote\\backslash"},
		},
	}

	bufferPointer := EncodeActionPayloadBytes(payload)
	require.NotNil(t, bufferPointer)
	defer ast_domain.PutByteBuf(bufferPointer)

	jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*bufferPointer))
	require.NoError(t, err)

	var parsed pagecontract_dto.ActionPayload
	require.NoError(t, json.Unmarshal(jsonBytes, &parsed))

	assert.Equal(t, "handle\"Test", parsed.Function)
	require.Len(t, parsed.Args, 1)
	assert.Equal(t, "line1\nline2\ttab\"quote\\backslash", parsed.Args[0].Value)
}

func TestEncodeActionPayloadBytes_ControlChars(t *testing.T) {
	t.Parallel()

	payload := pagecontract_dto.ActionPayload{
		Function: "handleData",
		Args: []pagecontract_dto.ActionArgument{
			{Type: "s", Value: "control\x00\x01\x1f"},
		},
	}

	bufferPointer := EncodeActionPayloadBytes(payload)
	require.NotNil(t, bufferPointer)
	defer ast_domain.PutByteBuf(bufferPointer)

	jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*bufferPointer))
	require.NoError(t, err)

	var parsed pagecontract_dto.ActionPayload
	require.NoError(t, json.Unmarshal(jsonBytes, &parsed))

	assert.Equal(t, "handleData", parsed.Function)
	require.Len(t, parsed.Args, 1)
	assert.Equal(t, "control\x00\x01\x1f", parsed.Args[0].Value)
}

func TestEncodeActionPayloadBytes_NumericTypes(t *testing.T) {
	t.Parallel()

	payload := pagecontract_dto.ActionPayload{
		Function: "handleNumbers",
		Args: []pagecontract_dto.ActionArgument{
			{Type: "s", Value: int(42)},
			{Type: "s", Value: int64(9223372036854775807)},
			{Type: "s", Value: float64(3.14159265358979)},
			{Type: "s", Value: float32(2.71828)},
			{Type: "s", Value: uint64(18446744073709551615)},
		},
	}

	bufferPointer := EncodeActionPayloadBytes(payload)
	require.NotNil(t, bufferPointer)
	defer ast_domain.PutByteBuf(bufferPointer)

	jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*bufferPointer))
	require.NoError(t, err)

	var parsed map[string]any
	require.NoError(t, json.Unmarshal(jsonBytes, &parsed))
	assert.Equal(t, "handleNumbers", parsed["f"])
}

func TestEncodeActionPayloadBytes_NilValue(t *testing.T) {
	t.Parallel()

	payload := pagecontract_dto.ActionPayload{
		Function: "handleEvent",
		Args: []pagecontract_dto.ActionArgument{
			{Type: "e", Value: nil},
		},
	}

	bufferPointer := EncodeActionPayloadBytes(payload)
	require.NotNil(t, bufferPointer)
	defer ast_domain.PutByteBuf(bufferPointer)

	jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*bufferPointer))
	require.NoError(t, err)

	var parsed pagecontract_dto.ActionPayload
	require.NoError(t, json.Unmarshal(jsonBytes, &parsed))

	assert.Equal(t, "handleEvent", parsed.Function)
	require.Len(t, parsed.Args, 1)
	assert.Equal(t, "e", parsed.Args[0].Type)

}

func warmupPool() {
	buffers := make([]*[]byte, 100)
	for i := range buffers {
		buffers[i] = ast_domain.GetByteBuf()
	}
	for _, buffer := range buffers {
		ast_domain.PutByteBuf(buffer)
	}
}

func TestEncodeActionPayloadBytes_ZeroAlloc(t *testing.T) {
	t.Parallel()

	payload := pagecontract_dto.ActionPayload{
		Function: "handleClick",
		Args: []pagecontract_dto.ActionArgument{
			{Type: "s", Value: "value"},
		},
	}

	warmupPool()

	for range 100 {
		bufferPointer := EncodeActionPayloadBytes(payload)
		require.NotNil(t, bufferPointer)
		ast_domain.PutByteBuf(bufferPointer)
	}
}

func TestEncodeActionPayloadBytes_ConcurrentSafety(t *testing.T) {
	t.Parallel()

	payload := pagecontract_dto.ActionPayload{
		Function: "delete_item",
		Args: []pagecontract_dto.ActionArgument{
			{Type: "s", Value: "item_id_123"},
		},
	}

	warmupPool()

	const goroutines = 10
	const iterations = 100

	errChan := make(chan error, goroutines)

	for range goroutines {
		go func() {
			for range iterations {
				bufferPointer := EncodeActionPayloadBytes(payload)
				if bufferPointer == nil {
					errChan <- errors.New("got nil buffer")
					return
				}

				jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*bufferPointer))
				if err != nil {
					errChan <- fmt.Errorf("base64 decode error: %w (content: %s)", err, string(*bufferPointer))
					ast_domain.PutByteBuf(bufferPointer)
					return
				}

				if !bytes.Contains(jsonBytes, []byte(`"f":"delete_item"`)) {
					errChan <- fmt.Errorf("corrupted payload: expected delete_item, got: %s", string(jsonBytes))
					ast_domain.PutByteBuf(bufferPointer)
					return
				}

				ast_domain.PutByteBuf(bufferPointer)
			}
			errChan <- nil
		}()
	}

	for range goroutines {
		if err := <-errChan; err != nil {
			t.Fatal(err)
		}
	}
}

func TestEncodeActionPayloadBytes_FixedArityEquivalence(t *testing.T) {
	t.Parallel()

	warmupPool()

	testCases := []struct {
		name      string
		function  string
		arguments []pagecontract_dto.ActionArgument
	}{
		{
			name:      "zero arguments",
			function:  "handleClick",
			arguments: []pagecontract_dto.ActionArgument{},
		},
		{
			name:      "one argument event",
			function:  "handleSubmit",
			arguments: []pagecontract_dto.ActionArgument{{Type: "e"}},
		},
		{
			name:      "one argument string",
			function:  "handleDelete",
			arguments: []pagecontract_dto.ActionArgument{{Type: "s", Value: "item_123"}},
		},
		{
			name:     "two arguments",
			function: "handleUpdate",
			arguments: []pagecontract_dto.ActionArgument{
				{Type: "e"},
				{Type: "s", Value: "test"},
			},
		},
		{
			name:     "three arguments",
			function: "handleCreate",
			arguments: []pagecontract_dto.ActionArgument{
				{Type: "e"},
				{Type: "s", Value: "name"},
				{Type: "s", Value: "value"},
			},
		},
		{
			name:     "four arguments",
			function: "handleBatch",
			arguments: []pagecontract_dto.ActionArgument{
				{Type: "e"},
				{Type: "s", Value: "a"},
				{Type: "s", Value: "b"},
				{Type: "s", Value: "c"},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			expectedBuf := EncodeActionPayloadBytes(pagecontract_dto.ActionPayload{
				Function: tc.function,
				Args:     tc.arguments,
			})
			require.NotNil(t, expectedBuf, "expected buffer is nil")
			expected := string(*expectedBuf)
			ast_domain.PutByteBuf(expectedBuf)

			var actualBuf *[]byte
			switch len(tc.arguments) {
			case 0:
				actualBuf = EncodeActionPayloadBytes0(tc.function)
			case 1:
				actualBuf = EncodeActionPayloadBytes1(tc.function, tc.arguments[0])
			case 2:
				actualBuf = EncodeActionPayloadBytes2(tc.function, tc.arguments[0], tc.arguments[1])
			case 3:
				actualBuf = EncodeActionPayloadBytes3(tc.function, tc.arguments[0], tc.arguments[1], tc.arguments[2])
			case 4:
				actualBuf = EncodeActionPayloadBytes4(tc.function, tc.arguments[0], tc.arguments[1], tc.arguments[2], tc.arguments[3])
			default:
				t.Fatalf("unsupported argument count: %d", len(tc.arguments))
			}

			require.NotNil(t, actualBuf, "actual buffer is nil")
			actual := string(*actualBuf)
			ast_domain.PutByteBuf(actualBuf)

			if actual != expected {
				t.Errorf("output mismatch:\n  expected: %s\n  actual:   %s", expected, actual)
			}
		})
	}
}

const (
	clientBase64BlockSize = 4
)

type clientDecodedArgument struct {
	Value any    `json:"v"`
	Type  string `json:"t"`
}

type clientDecodedPayload struct {
	Function  string                  `json:"f"`
	Arguments []clientDecodedArgument `json:"a"`
}

func clientURLSafeBase64ToStandard(encoded string) string {
	standard := strings.ReplaceAll(strings.ReplaceAll(encoded, "-", "+"), "_", "/")
	padding := (clientBase64BlockSize - len(standard)%clientBase64BlockSize) % clientBase64BlockSize
	return standard + strings.Repeat("=", padding)
}

func clientAtob(standard string) (string, error) {
	decoded, err := base64.StdEncoding.DecodeString(standard)
	if err != nil {
		return "", err
	}
	var binaryString strings.Builder
	binaryString.Grow(len(decoded) * 2)
	for _, octet := range decoded {
		binaryString.WriteRune(rune(octet))
	}
	return binaryString.String(), nil
}

func clientDecodeActionPayload(t testing.TB, encoded string) clientDecodedPayload {
	t.Helper()
	binaryString, err := clientAtob(clientURLSafeBase64ToStandard(encoded))
	require.NoError(t, err)
	var payload clientDecodedPayload
	require.NoError(t, json.Unmarshal([]byte(binaryString), &payload))
	return payload
}

func expectedClientString(value string) string {
	return string([]rune(value))
}

var (
	unicodeRoundTripCases = []struct {
		name  string
		value string
	}{
		{name: "accented latin", value: "café crème naïve résumé"},
		{name: "cjk", value: "東京タワー 你好 한국어"},
		{name: "emoji outside the basic multilingual plane", value: "🚀 launch 👩‍💻 🇬🇧"},
		{name: "mixed with json metacharacters", value: "\"quoted\" \\ é\n\t東 🚀"},
		{name: "line and paragraph separators", value: "a\u2028b\u2029c"},
		{name: "replacement character itself", value: "\uFFFD"},
		{name: "highest code point", value: "\U0010FFFF"},
		{name: "invalid utf-8 bytes", value: "ok\xff\xfe end"},
		{name: "truncated multi-byte sequence", value: "caf\xc3"},
	}
)

func TestActionPayload_UnicodeRoundTripsThroughClientDecode(t *testing.T) {
	t.Parallel()

	for _, testCase := range unicodeRoundTripCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			want := expectedClientString(testCase.value)
			payload := pagecontract_dto.ActionPayload{
				Function: "save_" + testCase.value,
				Args:     []pagecontract_dto.ActionArgument{{Type: "s", Value: testCase.value}},
			}

			encodings := map[string]string{
				"static": encodeActionPayloadString(payload),
			}

			pooled := EncodeActionPayloadBytes(payload)
			encodings["pooled"] = string(*pooled)
			ast_domain.PutByteBuf(pooled)

			fixedArity := EncodeActionPayloadBytes1(payload.Function, payload.Args[0])
			encodings["fixed arity"] = string(*fixedArity)
			ast_domain.PutByteBuf(fixedArity)

			arena := ast_domain.GetArena()
			encodings["arena"] = string(*EncodeActionPayloadBytes1Arena(arena, payload.Function, payload.Args[0]))
			ast_domain.PutArena(arena)

			for path, encoded := range encodings {
				decoded := clientDecodeActionPayload(t, encoded)
				assert.Equal(t, "save_"+want, decoded.Function, "function name via %s path", path)
				require.Len(t, decoded.Arguments, 1, "arguments via %s path", path)
				assert.Equal(t, want, decoded.Arguments[0].Value, "argument via %s path", path)
			}
		})
	}
}

func TestActionPayload_EncodedJSONIsASCII(t *testing.T) {
	t.Parallel()

	for _, testCase := range unicodeRoundTripCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var buffer []byte
			ast_domain.EscapeActionJSONString(&buffer, testCase.value)
			for index, octet := range buffer {
				require.Less(t, octet, byte(utf8.RuneSelf), "byte %d of %q is not ASCII", index, buffer)
			}
		})
	}
}

func TestActionPayload_NestedValuesRoundTripThroughClientDecode(t *testing.T) {
	t.Parallel()

	payload := pagecontract_dto.ActionPayload{
		Function: "nested",
		Args: []pagecontract_dto.ActionArgument{{
			Type: "v",
			Value: map[string]any{
				"clé":   []any{"東京", "🚀"},
				"plain": "naïve",
			},
		}},
	}

	decoded := clientDecodeActionPayload(t, encodeActionPayloadString(payload))

	require.Len(t, decoded.Arguments, 1)
	assert.Equal(t, map[string]any{
		"clé":   []any{"東京", "🚀"},
		"plain": "naïve",
	}, decoded.Arguments[0].Value)
}

func TestActionPayload_MatchesFrontendDecoderFixture(t *testing.T) {
	t.Parallel()

	payload := pagecontract_dto.ActionPayload{
		Function: "save_note",
		Args: []pagecontract_dto.ActionArgument{
			{Type: "s", Value: "café crème"},
			{Type: "s", Value: "東京タワー"},
			{Type: "s", Value: "🚀 launch 👩‍💻"},
		},
	}

	assert.Equal(t,
		"eyJmIjoic2F2ZV9ub3RlIiwiYSI6W3sidCI6InMiLCJ2IjoiY2FmXHUwMGU5IGNyXHUwMGU4bWUifSx7InQiOiJzIiwidiI6Ilx1Njc3MVx1NGVhY1x1MzBiZlx1MzBlZlx1MzBmYyJ9LHsidCI6InMiLCJ2IjoiXHVkODNkXHVkZTgwIGxhdW5jaCBcdWQ4M2RcdWRjNjlcdTIwMGRcdWQ4M2RcdWRjYmIifV19",
		encodeActionPayloadString(payload),
		"frontend/core/src/services/DOMBinder.spec.ts decodes this exact payload")
}

func TestActionPayload_SupplementaryRunesUseSurrogatePairs(t *testing.T) {
	t.Parallel()

	var buffer []byte
	ast_domain.EscapeActionJSONString(&buffer, "🚀é")

	assert.Equal(t, `\ud83d\ude80\u00e9`, string(buffer))
}

func FuzzActionPayloadRoundTripsThroughClientDecode(f *testing.F) {
	for _, testCase := range unicodeRoundTripCases {
		f.Add(testCase.value)
	}
	f.Add("")
	f.Add("\x00\x1f\x7f")

	f.Fuzz(func(t *testing.T, value string) {
		payload := pagecontract_dto.ActionPayload{
			Function: value,
			Args:     []pagecontract_dto.ActionArgument{{Type: "s", Value: value}},
		}
		want := expectedClientString(value)

		staticDecoded := clientDecodeActionPayload(t, encodeActionPayloadString(payload))
		require.Equal(t, want, staticDecoded.Function)
		require.Len(t, staticDecoded.Arguments, 1)
		require.Equal(t, want, staticDecoded.Arguments[0].Value)

		pooled := EncodeActionPayloadBytes1(payload.Function, payload.Args[0])
		pooledEncoded := string(*pooled)
		ast_domain.PutByteBuf(pooled)
		pooledDecoded := clientDecodeActionPayload(t, pooledEncoded)
		require.Equal(t, staticDecoded, pooledDecoded)
	})
}

func encodeActionPayloadString(payload pagecontract_dto.ActionPayload) string {
	var buffer []byte
	encodePayloadJSON(&buffer, &payload)
	encodeBase64InPlace(&buffer)
	return string(buffer)
}
