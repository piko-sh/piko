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
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

func TestEncodeActionPayloadString(t *testing.T) {
	t.Parallel()

	t.Run("zero arguments", func(t *testing.T) {
		t.Parallel()

		payload := pagecontract_dto.ActionPayload{
			Function: "handleClick",
			Args:     []pagecontract_dto.ActionArgument{},
		}

		result := encodeActionPayloadString(payload)
		assert.NotEmpty(t, result)

		jsonBytes, err := base64.RawURLEncoding.DecodeString(result)
		require.NoError(t, err)

		var parsed pagecontract_dto.ActionPayload
		require.NoError(t, json.Unmarshal(jsonBytes, &parsed))
		assert.Equal(t, "handleClick", parsed.Function)
		assert.NotNil(t, parsed.Args)
		assert.Empty(t, parsed.Args)
	})

	t.Run("with arguments", func(t *testing.T) {
		t.Parallel()

		payload := pagecontract_dto.ActionPayload{
			Function: "handleSubmit",
			Args: []pagecontract_dto.ActionArgument{
				{Type: "s", Value: "hello"},
			},
		}

		result := encodeActionPayloadString(payload)
		assert.NotEmpty(t, result)

		jsonBytes, err := base64.RawURLEncoding.DecodeString(result)
		require.NoError(t, err)

		var parsed pagecontract_dto.ActionPayload
		require.NoError(t, json.Unmarshal(jsonBytes, &parsed))
		assert.Equal(t, "handleSubmit", parsed.Function)
		require.Len(t, parsed.Args, 1)
		assert.Equal(t, "s", parsed.Args[0].Type)
	})

	t.Run("nil arguments", func(t *testing.T) {
		t.Parallel()

		payload := pagecontract_dto.ActionPayload{
			Function: "noArgs",
			Args:     nil,
		}

		result := encodeActionPayloadString(payload)
		assert.NotEmpty(t, result)

		jsonBytes, err := base64.RawURLEncoding.DecodeString(result)
		require.NoError(t, err)

		var parsed pagecontract_dto.ActionPayload
		require.NoError(t, json.Unmarshal(jsonBytes, &parsed))
		assert.Equal(t, "noArgs", parsed.Function)
		assert.Nil(t, parsed.Args)
	})
}

func TestEncodeActionPayloadBytesArena(t *testing.T) {
	t.Parallel()

	arena := ast_domain.GetArena()
	defer ast_domain.PutArena(arena)

	payload := pagecontract_dto.ActionPayload{
		Function: "handleClick",
		Args: []pagecontract_dto.ActionArgument{
			{Type: "s", Value: "val"},
		},
	}

	result := EncodeActionPayloadBytesArena(arena, payload)
	require.NotNil(t, result)

	jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*result))
	require.NoError(t, err)

	var parsed pagecontract_dto.ActionPayload
	require.NoError(t, json.Unmarshal(jsonBytes, &parsed))
	assert.Equal(t, "handleClick", parsed.Function)
}

func TestEncodeActionPayloadBytes0Arena(t *testing.T) {
	t.Parallel()

	arena := ast_domain.GetArena()
	defer ast_domain.PutArena(arena)

	result := EncodeActionPayloadBytes0Arena(arena, "handleClick")
	require.NotNil(t, result)

	jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*result))
	require.NoError(t, err)

	var parsed pagecontract_dto.ActionPayload
	require.NoError(t, json.Unmarshal(jsonBytes, &parsed))
	assert.Equal(t, "handleClick", parsed.Function)
	assert.Empty(t, parsed.Args)
}

func TestEncodeActionPayloadBytes1Arena(t *testing.T) {
	t.Parallel()

	arena := ast_domain.GetArena()
	defer ast_domain.PutArena(arena)

	result := EncodeActionPayloadBytes1Arena(arena, "handleDelete",
		pagecontract_dto.ActionArgument{Type: "s", Value: "item_1"},
	)
	require.NotNil(t, result)

	jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*result))
	require.NoError(t, err)

	var parsed pagecontract_dto.ActionPayload
	require.NoError(t, json.Unmarshal(jsonBytes, &parsed))
	assert.Equal(t, "handleDelete", parsed.Function)
	require.Len(t, parsed.Args, 1)
}

func TestEncodeActionPayloadBytes2Arena(t *testing.T) {
	t.Parallel()

	arena := ast_domain.GetArena()
	defer ast_domain.PutArena(arena)

	result := EncodeActionPayloadBytes2Arena(arena, "handleUpdate",
		pagecontract_dto.ActionArgument{Type: "e"},
		pagecontract_dto.ActionArgument{Type: "s", Value: "val"},
	)
	require.NotNil(t, result)

	jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*result))
	require.NoError(t, err)

	var parsed pagecontract_dto.ActionPayload
	require.NoError(t, json.Unmarshal(jsonBytes, &parsed))
	assert.Equal(t, "handleUpdate", parsed.Function)
	require.Len(t, parsed.Args, 2)
}

func TestEncodeActionPayloadBytes3Arena(t *testing.T) {
	t.Parallel()

	arena := ast_domain.GetArena()
	defer ast_domain.PutArena(arena)

	result := EncodeActionPayloadBytes3Arena(arena, "handleCreate",
		pagecontract_dto.ActionArgument{Type: "e"},
		pagecontract_dto.ActionArgument{Type: "s", Value: "a"},
		pagecontract_dto.ActionArgument{Type: "s", Value: "b"},
	)
	require.NotNil(t, result)

	jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*result))
	require.NoError(t, err)

	var parsed pagecontract_dto.ActionPayload
	require.NoError(t, json.Unmarshal(jsonBytes, &parsed))
	assert.Equal(t, "handleCreate", parsed.Function)
	require.Len(t, parsed.Args, 3)
}

func TestEncodeActionPayloadBytes4Arena(t *testing.T) {
	t.Parallel()

	arena := ast_domain.GetArena()
	defer ast_domain.PutArena(arena)

	result := EncodeActionPayloadBytes4Arena(arena, "handleBatch",
		pagecontract_dto.ActionArgument{Type: "e"},
		pagecontract_dto.ActionArgument{Type: "s", Value: "a"},
		pagecontract_dto.ActionArgument{Type: "s", Value: "b"},
		pagecontract_dto.ActionArgument{Type: "s", Value: "c"},
	)
	require.NotNil(t, result)

	jsonBytes, err := base64.RawURLEncoding.DecodeString(string(*result))
	require.NoError(t, err)

	var parsed pagecontract_dto.ActionPayload
	require.NoError(t, json.Unmarshal(jsonBytes, &parsed))
	assert.Equal(t, "handleBatch", parsed.Function)
	require.Len(t, parsed.Args, 4)
}

func TestArenaActionEncoder_EquivalenceWithPool(t *testing.T) {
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
			name:      "one argument",
			function:  "handleDelete",
			arguments: []pagecontract_dto.ActionArgument{{Type: "s", Value: "item_1"}},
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

			poolBuf := EncodeActionPayloadBytes(pagecontract_dto.ActionPayload{
				Function: tc.function,
				Args:     tc.arguments,
			})
			require.NotNil(t, poolBuf)
			poolResult := string(*poolBuf)
			ast_domain.PutByteBuf(poolBuf)

			arena := ast_domain.GetArena()
			arenaBuf := EncodeActionPayloadBytesArena(arena, pagecontract_dto.ActionPayload{
				Function: tc.function,
				Args:     tc.arguments,
			})
			require.NotNil(t, arenaBuf)
			arenaResult := string(*arenaBuf)
			ast_domain.PutArena(arena)

			assert.Equal(t, poolResult, arenaResult)
		})
	}
}

func TestEscapeJSONString_AllEscapeSequences(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "backspace", input: "\b", want: `\b`},
		{name: "form feed", input: "\f", want: `\f`},
		{name: "newline", input: "\n", want: `\n`},
		{name: "carriage return", input: "\r", want: `\r`},
		{name: "tab", input: "\t", want: `\t`},
		{name: "double quote", input: `"`, want: `\"`},
		{name: "backslash", input: `\`, want: `\\`},
		{name: "control char 0x00", input: "\x00", want: `\u0000`},
		{name: "control char 0x01", input: "\x01", want: `\u0001`},
		{name: "control char 0x1f", input: "\x1f", want: `\u001f`},
		{name: "normal ascii", input: "abc", want: "abc"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var buffer []byte
			ast_domain.EscapeActionJSONString(&buffer, tc.input)
			assert.Equal(t, tc.want, string(buffer))
		})
	}
}
