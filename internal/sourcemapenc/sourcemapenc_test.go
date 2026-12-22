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

package sourcemapenc

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestVLQDigit_MatchesTheAlphabet checks the switch-based digit decoder against the
// alphabet the encoder writes.
func TestVLQDigit_MatchesTheAlphabet(t *testing.T) {
	for value := range len(vlqAlphabet) {
		assert.Equal(t, int8(value), vlqDigit(vlqAlphabet[value]), string(vlqAlphabet[value]))
	}
	for character := range 256 {
		if !strings.ContainsRune(vlqAlphabet, rune(character)) {
			assert.Equal(t, int8(invalidDigit), vlqDigit(byte(character)))
		}
	}
}

func TestLineIndex_StartsALineAtEveryJavaScriptTerminator(t *testing.T) {
	text := "a\nb\rc\r\nd e f"
	index := NewLineIndex(text)

	require.Equal(t, 6, index.LineCount())
	for line, letter := range []string{"a", "b", "c", "d", "e", "f"} {
		offset := strings.Index(text, letter)
		gotLine, gotColumn := index.Position(offset)
		assert.Equal(t, line, gotLine, letter)
		assert.Equal(t, 0, gotColumn, letter)
		assert.Equal(t, offset, index.Offset(line, 0), letter)
	}
}

func TestLineIndex_CountsUTF16Columns(t *testing.T) {
	text := "x\né😀y"
	index := NewLineIndex(text)

	yOffset := strings.Index(text, "y")
	line, column := index.Position(yOffset)
	assert.Equal(t, 1, line)
	assert.Equal(t, 3, column, "é is one unit and the emoji is two")
	assert.Equal(t, yOffset, index.Offset(1, 3))
}

func TestLineIndex_PositionClampsOffsets(t *testing.T) {
	text := "ab\r\ncd"
	index := NewLineIndex(text)

	testCases := []struct {
		name       string
		offset     int
		wantLine   int
		wantColumn int
	}{
		{name: "before the text", offset: -5, wantLine: 0, wantColumn: 0},
		{name: "inside a terminator", offset: 3, wantLine: 0, wantColumn: 2},
		{name: "past the end", offset: 99, wantLine: 1, wantColumn: 2},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			line, column := index.Position(testCase.offset)
			assert.Equal(t, testCase.wantLine, line)
			assert.Equal(t, testCase.wantColumn, column)
		})
	}
}

func TestLineIndex_OffsetHandlesEdgeColumns(t *testing.T) {
	text := "ab\n😀z"
	index := NewLineIndex(text)

	testCases := []struct {
		name   string
		line   int
		column int
		want   int
	}{
		{name: "line before the text", line: -1, column: 0, want: -1},
		{name: "line after the text", line: 2, column: 0, want: -1},
		{name: "negative column", line: 0, column: -3, want: 0},
		{name: "ASCII column past the end", line: 0, column: 10, want: 2},
		{name: "inside a surrogate pair", line: 1, column: 1, want: strings.Index(text, "z")},
		{name: "non-ASCII column past the end", line: 1, column: 50, want: len(text)},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, index.Offset(testCase.line, testCase.column))
		})
	}
}

func TestLineIndex_TreatsAnInvalidByteAsOneUnit(t *testing.T) {
	text := "\xffé\xfez"
	index := NewLineIndex(text)

	_, column := index.Position(strings.Index(text, "z"))
	assert.Equal(t, 3, column)
}

func TestLineIndex_IsLinearOnALongSingleLine(t *testing.T) {
	text := strings.Repeat("é", 100_000)
	index := NewLineIndex(text)

	for offset := 0; offset < len(text); offset += 2 {
		_, column := index.Position(offset)
		require.Equal(t, offset/2, column)
	}
	assert.Len(t, index.columnTables, 1, "the line's column table is built once and reused")
}

func BenchmarkLineIndex_LongSingleLine(b *testing.B) {
	text := strings.Repeat("let value = 'é';", 12_500)
	for b.Loop() {
		index := NewLineIndex(text)
		for offset := 0; offset < len(text); offset += 16 {
			index.Position(offset)
		}
	}
}

func TestAppendVLQ_EncodesKnownValues(t *testing.T) {
	testCases := []struct {
		name  string
		want  string
		value int
	}{
		{name: "zero", value: 0, want: "A"},
		{name: "one", value: 1, want: "C"},
		{name: "minus one", value: -1, want: "D"},
		{name: "fifteen", value: 15, want: "e"},
		{name: "sixteen needs two digits", value: 16, want: "gB"},
		{name: "large negative", value: -1000, want: "x+B"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, string(AppendVLQ(nil, testCase.value)))
		})
	}
}

func TestDecodeVLQ_RoundTripsEncodedValues(t *testing.T) {
	for _, value := range []int{0, 1, -1, 15, 16, -16, 1000, -1000, math.MaxInt32, -math.MaxInt32} {
		encoded := AppendVLQ([]byte("x"), value)
		decoded, next, err := DecodeVLQ(encoded, 1)
		require.NoError(t, err, value)
		assert.Equal(t, value, decoded)
		assert.Equal(t, len(encoded), next)

		decodedFromString, _, err := DecodeVLQ(string(encoded), 1)
		require.NoError(t, err)
		assert.Equal(t, value, decodedFromString)
	}
}

func TestDecodeVLQ_RejectsMalformedInput(t *testing.T) {
	testCases := []struct {
		want     error
		name     string
		text     string
		position int
	}{
		{name: "byte outside the alphabet", text: "!", want: ErrInvalidVLQ},
		{name: "newline", text: "\n", want: ErrInvalidVLQ},
		{name: "ends after a continuation digit", text: "g", want: ErrTruncatedVLQ},
		{name: "empty text", text: "", want: ErrTruncatedVLQ},
		{name: "position past the end", text: "A", position: 3, want: ErrTruncatedVLQ},
		{name: "negative position", text: "A", position: -1, want: ErrTruncatedVLQ},
		{name: "too many digits", text: "gggggggggA", want: ErrVLQOverflow},
		{name: "value above 32 bits", text: "gggggggE", want: ErrVLQOverflow},
		{name: "accepts a six digit value", text: "+////P", want: nil},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, _, err := DecodeVLQ(testCase.text, testCase.position)
			if testCase.want == nil {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, testCase.want)
		})
	}
}

func TestFinishVLQ_RejectsAValueAboveTheSignedRange(t *testing.T) {
	_, _, err := finishVLQ(int64(math.MaxInt32+1)<<1, 0)
	assert.ErrorIs(t, err, ErrVLQOverflow)
}

func FuzzDecodeVLQ(f *testing.F) {
	for _, seed := range []string{"A", "gB", "+////P", "!", "g", ""} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		value, next, err := DecodeVLQ(text, 0)
		if err != nil {
			return
		}
		require.LessOrEqual(t, next, len(text))
		require.Greater(t, next, 0)
		require.Equal(t, value, mustDecode(t, AppendVLQ(nil, value)))
	})
}

// mustDecode decodes one VLQ value from the start of encoded.
//
// Takes encoded ([]byte) which holds one VLQ value.
//
// Returns int which is the decoded value.
func mustDecode(t *testing.T, encoded []byte) int {
	t.Helper()
	value, _, err := DecodeVLQ(encoded, 0)
	require.NoError(t, err)
	return value
}
