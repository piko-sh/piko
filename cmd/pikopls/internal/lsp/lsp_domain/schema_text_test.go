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

package lsp_domain

import (
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
)

const (
	schemaTextSample = "ab\n😀x é y\n\nlast"
)

func TestSchemaText_UTF16Column(t *testing.T) {
	t.Parallel()
	text := newSchemaText([]byte(schemaTextSample))

	testCases := []struct {
		name   string
		line   int
		column int
		want   int
	}{
		{name: "ascii", line: 1, column: 2, want: 2},
		{name: "start of line", line: 2, column: 1, want: 1},
		{name: "after an emoji", line: 2, column: 2, want: 3},
		{name: "after a two byte rune", line: 2, column: 5, want: 6},
		{name: "end of line", line: 2, column: 7, want: 8},
		{name: "past the end of the line", line: 2, column: 9, want: 10},
		{name: "empty line", line: 3, column: 2, want: 2},
		{name: "unknown line", line: 9, column: 4, want: 4},
		{name: "zero line", line: 0, column: 4, want: 4},
		{name: "zero column", line: 2, column: 0, want: 0},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, text.utf16Column(testCase.line, testCase.column))
		})
	}
}

func TestSchemaText_OffsetOf(t *testing.T) {
	t.Parallel()
	text := newSchemaText([]byte(schemaTextSample))

	assert.Equal(t, 0, text.offsetOf(0, 1))
	assert.Equal(t, 1, text.offsetOf(1, 2))
	assert.Equal(t, 3, text.offsetOf(2, 1))
	assert.Equal(t, 7, text.offsetOf(2, 2), "the emoji takes four bytes")
	assert.Equal(t, 9, text.offsetOf(2, 4))
	assert.Equal(t, 13, text.offsetOf(2, 99), "a column past the end stays on its line")
	assert.Equal(t, len(schemaTextSample), text.offsetOf(9, 1))
}

func TestSchemaText_PositionAt(t *testing.T) {
	t.Parallel()
	text := newSchemaText([]byte(schemaTextSample))

	assert.Equal(t, protocol.Position{Line: 0, Character: 0}, text.positionAt(-5))
	assert.Equal(t, protocol.Position{Line: 0, Character: 2}, text.positionAt(2))
	assert.Equal(t, protocol.Position{Line: 1, Character: 0}, text.positionAt(3))
	assert.Equal(t, protocol.Position{Line: 1, Character: 2}, text.positionAt(7))
	assert.Equal(t, protocol.Position{Line: 1, Character: 5}, text.positionAt(11))
	assert.Equal(t, protocol.Position{Line: 2, Character: 0}, text.positionAt(14))
	assert.Equal(t, protocol.Position{Line: 3, Character: 0}, text.positionAt(15))
	assert.Equal(t, protocol.Position{Line: 3, Character: 4}, text.positionAt(999))
}

func TestSchemaText_OffsetAtPosition(t *testing.T) {
	t.Parallel()
	text := newSchemaText([]byte(schemaTextSample))

	testCases := []struct {
		name     string
		position protocol.Position
		want     int
		found    bool
	}{
		{name: "first line", position: protocol.Position{Line: 0, Character: 1}, want: 1, found: true},
		{name: "after an emoji", position: protocol.Position{Line: 1, Character: 2}, want: 7, found: true},
		{name: "inside a surrogate pair", position: protocol.Position{Line: 1, Character: 1}, want: 7, found: true},
		{name: "after a two byte rune", position: protocol.Position{Line: 1, Character: 5}, want: 11, found: true},
		{name: "past the end of the line", position: protocol.Position{Line: 1, Character: 50}, want: 13, found: true},
		{name: "last line", position: protocol.Position{Line: 3, Character: 2}, want: 17, found: true},
		{name: "unknown line", position: protocol.Position{Line: 4, Character: 0}, want: 0, found: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			offset, found := text.offsetAtPosition(testCase.position)
			assert.Equal(t, testCase.found, found)
			assert.Equal(t, testCase.want, offset)
		})
	}
}

func TestSchemaText_RoundTripsEveryRuneBoundary(t *testing.T) {
	t.Parallel()
	text := newSchemaText([]byte(schemaTextSample))
	for offset := range schemaTextSample {
		position := text.positionAt(offset)
		back, found := text.offsetAtPosition(position)
		assert.True(t, found)
		assert.Equal(t, offset, back, "offset %d", offset)
	}
}

func TestLineIndexForOffset(t *testing.T) {
	t.Parallel()
	lineStarts := []int{0, 3, 15, 16}

	assert.Equal(t, 0, lineIndexForOffset(lineStarts, 0))
	assert.Equal(t, 0, lineIndexForOffset(lineStarts, 2))
	assert.Equal(t, 1, lineIndexForOffset(lineStarts, 3))
	assert.Equal(t, 2, lineIndexForOffset(lineStarts, 15))
	assert.Equal(t, 3, lineIndexForOffset(lineStarts, 40))
}
