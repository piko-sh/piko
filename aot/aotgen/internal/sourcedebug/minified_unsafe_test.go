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

//go:build !safe && !(js && wasm)

package sourcedebug

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/json"
)

func TestInputOffset_FindsSlicesOfTheInputOnly(t *testing.T) {
	input := []byte("ident😀")

	assert.Equal(t, 0, inputOffset(input, input))
	assert.Equal(t, 2, inputOffset(input, input[2:4]))
	assert.Equal(t, noOrigin, inputOffset(input, append([]byte{}, input...)))
	assert.Equal(t, noOrigin, inputOffset(input, nil))
	assert.Equal(t, noOrigin, inputOffset(nil, input))
	assert.Equal(t, noOrigin, inputOffset(input[2:], input[:1]))
	assert.Equal(t, noOrigin, inputOffset(input[:2], input[1:4]))
}

func TestMinifiedWriter_TheMinifierWritesSlicesOfItsInput(t *testing.T) {
	input := []byte("function greet(name) { return console.log(name.length); }")
	original := make([]byte, len(input), len(input)+1)
	copy(original, input)
	writer := &minifiedWriter{input: original, maximum: maximumMapBytes, maximumMarks: maximumMarks}

	require.NoError(t, minifyForMap(writer, bytes.NewBuffer(original)))

	anchored := 0
	for _, mark := range writer.marks {
		if mark.origin != noOrigin {
			anchored++
		}
	}
	assert.Positive(t, anchored, "the minifier no longer writes slices of its input, so minified maps would always be unavailable")
}

func TestMinifyWithMap_PreservesBytesAndComposesPartialTokenOrigins(t *testing.T) {
	input := "function greet(name) { return console.log(name.length); }\ngreet(1234);"
	upstream, want := upstreamMap(t, input)
	ctx, store, _ := newTestStore(t)
	require.NoError(t, Write(ctx, input, string(upstream)))

	result, err := MinifyWithMap(ctx, []byte(input), minifyForMap)

	require.NoError(t, err)
	require.NoError(t, result.MapError)
	assert.Equal(t, want, string(result.Output))
	data, reason, err := Read(store, digest(result.Output))
	require.NoError(t, err)
	require.Empty(t, reason)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(data, &decoded))
	assert.Equal(t, digest(result.Output), decoded["x_piko_generated_sha256"])
	assert.Equal(t, "partial-minifier-token-anchors", decoded["x_piko_precision"])
	assert.Equal(t, []any{"original.ts"}, decoded["sources"])
	anchors, ok := decoded["x_piko_mapped_anchors"].(float64)
	require.True(t, ok)
	assert.Positive(t, anchors)

	parsed, err := parseMinifiedSourceMap(data)
	require.NoError(t, err)
	mapped, unmapped := false, false
	for _, segment := range parsed.segments {
		mapped = mapped || segment.source >= 0
		unmapped = unmapped || segment.source < 0
	}
	assert.True(t, mapped)
	assert.True(t, unmapped, "generated and renamed writes stay unmapped")
}

func TestMinifyWithMap_RecordsWhyNoMapExists(t *testing.T) {
	testCases := []struct {
		minify     func(io.Writer, io.Reader) error
		name       string
		wantReason string
		store      bool
	}{
		{name: "no upstream map", minify: minifyForMap, wantReason: "no unique preserved source map"},
		{
			name:  "the minifier changes its input",
			store: true,
			minify: func(writer io.Writer, reader io.Reader) error {
				buffer, ok := reader.(*bytes.Buffer)
				if !ok {
					return errors.New("unexpected reader")
				}
				content := buffer.Bytes()
				content[0] = 'X'
				_, err := writer.Write(content)
				return err
			},
			wantReason: "unmutated input lines",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			input := "console.log('hello');"
			upstream, _ := upstreamMap(t, input)
			ctx, store, _ := newTestStore(t)
			if testCase.store {
				require.NoError(t, Write(ctx, input, string(upstream)))
			}

			result, err := MinifyWithMap(ctx, []byte(input), testCase.minify)

			require.NoError(t, err)
			assert.ErrorContains(t, result.MapError, testCase.wantReason)
			data, reason, err := Read(store, digest(result.Output))
			require.NoError(t, err)
			assert.Empty(t, data)
			assert.Contains(t, reason, minifierReasonPrefix)
			assert.Contains(t, reason, testCase.wantReason)
		})
	}
}

func TestMinifyWithMap_FallsBackWhenTheMappingLimitIsReached(t *testing.T) {
	ctx, store, _ := newTestStore(t)
	input := []byte("let a = 1;")
	overLimit := func(writer io.Writer, reader io.Reader) error {
		minifiedWriter, ok := writer.(*minifiedWriter)
		if ok {
			minifiedWriter.maximum = 0
		}
		return minifyForMap(writer, reader)
	}

	result, err := MinifyWithMap(ctx, input, overLimit)

	require.NoError(t, err)
	assert.Equal(t, "let a=1", string(result.Output))
	assert.ErrorContains(t, result.MapError, "mapping limit")
	_, reason, err := Read(store, digest(result.Output))
	require.NoError(t, err)
	assert.Contains(t, reason, "mapping limit")
}
