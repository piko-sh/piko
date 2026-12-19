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
	"bytes"
	"slices"
	"unicode/utf8"

	protocol "github.com/politepixels/golang-language-server"

	"piko.sh/safeconv"
)

// schemaText indexes the lines of a schema text to convert between Periwinkle positions,
// byte offsets and LSP positions.
//
// Periwinkle counts 1-based lines and 1-based columns in Unicode code points. LSP counts
// 0-based lines and 0-based characters in UTF-16 code units.
type schemaText struct {
	// content is the indexed text.
	content []byte

	// lineStarts holds the byte offset where each line starts.
	lineStarts []int
}

// lineEnd returns the byte offset where a line ends, before its line break.
//
// Takes line (int) which is the 0-based line, which must be in range.
//
// Returns int which is the offset of the line break, or the end of the text.
func (t schemaText) lineEnd(line int) int {
	if line+1 < len(t.lineStarts) {
		return t.lineStarts[line+1] - 1
	}
	return len(t.content)
}

// offsetOf converts a Periwinkle line and code point column into a byte offset.
//
// Lines past the end map to the end of the text, and columns past the end of a line map
// to the end of that line.
//
// Takes line (int) which is the 1-based line.
// Takes column (int) which is the 1-based code point column.
//
// Returns int which is the byte offset.
func (t schemaText) offsetOf(line, column int) int {
	if line < 1 {
		return 0
	}
	if line > len(t.lineStarts) {
		return len(t.content)
	}
	offset := t.lineStarts[line-1]
	end := t.lineEnd(line - 1)
	for remaining := column - 1; remaining > 0 && offset < end; remaining-- {
		_, size := utf8.DecodeRune(t.content[offset:end])
		offset += size
	}
	return offset
}

// utf16Column converts a Periwinkle line and code point column into a 1-based UTF-16
// column.
//
// Columns past the end of the line count one unit each, so a finding just after the last
// character keeps its place.
//
// Takes line (int) which is the 1-based line.
// Takes column (int) which is the 1-based code point column.
//
// Returns int which is the 1-based UTF-16 column, or column unchanged when the line is
// not in the text.
func (t schemaText) utf16Column(line, column int) int {
	if line < 1 || line > len(t.lineStarts) || column < 1 {
		return column
	}
	offset := t.lineStarts[line-1]
	end := t.lineEnd(line - 1)
	units := 1
	remaining := column - 1
	for ; remaining > 0 && offset < end; remaining-- {
		runeValue, size := utf8.DecodeRune(t.content[offset:end])
		units += utf16UnitsForRune(runeValue)
		offset += size
	}
	return units + remaining
}

// positionAt converts a byte offset into an LSP position.
//
// Takes offset (int) which is the byte offset, clamped to the text.
//
// Returns protocol.Position which counts UTF-16 code units within the line.
func (t schemaText) positionAt(offset int) protocol.Position {
	offset = min(max(offset, 0), len(t.content))
	line := max(lineIndexForOffset(t.lineStarts, offset), 0)
	start := t.lineStarts[line]
	units := 0
	for index := start; index < offset; {
		runeValue, size := utf8.DecodeRune(t.content[index:offset])
		units += utf16UnitsForRune(runeValue)
		index += size
	}
	return protocol.Position{Line: safeconv.IntToUint32(line), Character: safeconv.IntToUint32(units)}
}

// offsetAtPosition converts an LSP position into a byte offset.
//
// A character inside a surrogate pair or past the end of the line maps to the end of that
// rune or line.
//
// Takes position (protocol.Position) which counts UTF-16 code units within the line.
//
// Returns int which is the byte offset.
// Returns bool which is false when the line is not in the text.
func (t schemaText) offsetAtPosition(position protocol.Position) (int, bool) {
	line := int(position.Line)
	if line >= len(t.lineStarts) {
		return 0, false
	}
	offset := t.lineStarts[line]
	end := t.lineEnd(line)
	for units := 0; units < int(position.Character) && offset < end; {
		runeValue, size := utf8.DecodeRune(t.content[offset:end])
		units += utf16UnitsForRune(runeValue)
		offset += size
	}
	return offset, true
}

// newSchemaText indexes the line starts of a text.
//
// Takes content ([]byte) which is the text to index.
//
// Returns schemaText which converts positions within content.
func newSchemaText(content []byte) schemaText {
	lineStarts := make([]int, 1, bytes.Count(content, []byte{'\n'})+1)
	for offset, character := range content {
		if character == '\n' {
			lineStarts = append(lineStarts, offset+1)
		}
	}
	return schemaText{content: content, lineStarts: lineStarts}
}

// lineIndexForOffset finds the 0-based line that holds a byte offset.
//
// Takes lineStarts ([]int) which holds the sorted line start offsets.
// Takes offset (int) which is the byte offset.
//
// Returns int which is the index of the last line starting at or before offset.
func lineIndexForOffset(lineStarts []int, offset int) int {
	index, found := slices.BinarySearch(lineStarts, offset)
	if found {
		return index
	}
	return index - 1
}
