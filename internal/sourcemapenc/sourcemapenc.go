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

// Package sourcemapenc holds the Source Map v3 encoding the compiler and the native AOT
// producer share: the document shape, the Base64 VLQ number format and an index from byte
// offsets to JavaScript lines and UTF-16 columns.
//
// It is split out of the source-map store so the compiler can encode a component's map
// without linking the store, and it has no package initialisation: the VLQ digit lookup is
// a switch over the alphabet's ranges, not a table built at start-up.
package sourcemapenc

import (
	"errors"
	"math"
	"sort"
	"unicode/utf16"
	"unicode/utf8"

	"piko.sh/safeconv"
)

const (
	// SourceMapVersion is the version of the source map format.
	SourceMapVersion = 3

	// lineSeparator is U+2028, which ends a line in JavaScript.
	lineSeparator = '\u2028'

	// paragraphSeparator is U+2029, which ends a line in JavaScript.
	paragraphSeparator = '\u2029'

	// vlqAlphabet is the Base64 alphabet a source map's VLQ digits use.
	vlqAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

	// vlqDigitBits is the number of value bits each VLQ digit carries.
	vlqDigitBits = 5

	// vlqDigitMask selects the value bits of a digit.
	vlqDigitMask = 1<<vlqDigitBits - 1

	// vlqContinuationBit marks a digit that is followed by another digit.
	vlqContinuationBit = 1 << vlqDigitBits

	// vlqMaximumShift is the largest shift a digit may have, which allows up to seven
	// digits. Seven digits hold every value a 32-bit signed integer can.
	vlqMaximumShift = 30

	// invalidDigit marks a byte that is not in the VLQ alphabet.
	invalidDigit = -1

	// lowerCaseBase is the digit value of 'a'.
	lowerCaseBase = 26

	// numeralBase is the digit value of '0'.
	numeralBase = 52

	// plusDigit is the digit value of '+'.
	plusDigit = 62

	// slashDigit is the digit value of '/'.
	slashDigit = 63
)

var (
	// ErrInvalidVLQ is returned when a byte that is not a VLQ digit is found where a
	// digit is expected.
	ErrInvalidVLQ = errors.New("invalid source map VLQ digit")

	// ErrTruncatedVLQ is returned when the text ends inside a VLQ value.
	ErrTruncatedVLQ = errors.New("truncated source map VLQ value")

	// ErrVLQOverflow is returned when a VLQ value does not fit a 32-bit signed integer.
	ErrVLQOverflow = errors.New("source map VLQ value out of range")
)

// Document is a Source Map v3 document for one generated file. The fields that start
// with "x_piko_" are extensions that say how precise the map is, or why it is empty.
type Document struct {
	// Mappings holds the encoded mappings.
	Mappings string `json:"mappings"`

	// Precision says how precise the mappings are.
	Precision string `json:"x_piko_precision,omitzero"`

	// Unavailable says why the mappings are empty.
	Unavailable string `json:"x_piko_unavailable,omitzero"`

	// Sources lists the original source paths.
	Sources []string `json:"sources"`

	// SourcesContent holds the text of each original source.
	SourcesContent []string `json:"sourcesContent"`

	// Names lists the original names the mappings refer to.
	Names []string `json:"names"`

	// Version is always SourceMapVersion.
	Version int `json:"version"`
}

// LineIndex turns byte offsets in a text into zero-based lines and UTF-16 columns,
// and back. A line ends at "\n", "\r", "\r\n", U+2028 or U+2029, the line terminators
// of JavaScript, so that positions agree with how browsers count source map lines.
//
// Lines that hold only ASCII are answered without a scan. For other lines a table of
// UTF-16 columns is built the first time the line is asked about and kept, so every
// later lookup is a binary search. The index is not safe for concurrent use.
type LineIndex struct {
	// columnTables holds, per non-ASCII line, the UTF-16 column of every byte of the
	// line's content plus one entry for its end.
	columnTables map[int][]int32

	// text is the indexed text.
	text string

	// starts holds the byte offset where each line starts.
	starts []int

	// ends holds the byte offset where each line's content ends, which is where its
	// terminator starts.
	ends []int

	// asciiLines records, per line, whether the line's content is all ASCII.
	asciiLines []bool
}

// NewLineIndex indexes the lines of text.
//
// Takes text (string) which is the text to index.
//
// Returns *LineIndex which answers position lookups for text.
func NewLineIndex(text string) *LineIndex {
	index := &LineIndex{
		columnTables: nil,
		text:         text,
		starts:       []int{0},
		ends:         nil,
		asciiLines:   nil,
	}
	ascii := true
	for position := 0; position < len(text); {
		character := text[position]
		switch {
		case character == '\n':
			index.endLine(position, position+1, ascii)
			ascii = true
			position++
		case character == '\r':
			next := position + 1
			if next < len(text) && text[next] == '\n' {
				next++
			}
			index.endLine(position, next, ascii)
			ascii = true
			position = next
		case character < utf8.RuneSelf:
			position++
		default:
			decoded, size := utf8.DecodeRuneInString(text[position:])
			if decoded == lineSeparator || decoded == paragraphSeparator {
				index.endLine(position, position+size, ascii)
				ascii = true
			} else {
				ascii = false
			}
			position += size
		}
	}
	index.ends = append(index.ends, len(text))
	index.asciiLines = append(index.asciiLines, ascii)
	return index
}

// LineCount returns the number of lines in the text. An empty text has one line.
//
// Returns int which is the number of lines.
func (index *LineIndex) LineCount() int {
	return len(index.starts)
}

// Position returns the zero-based line and UTF-16 column of a byte offset. An offset
// before the text is treated as zero, one past it as the end of the text, and one
// inside a line terminator as the end of that line's content.
//
// Takes offset (int) which is the byte offset to look up.
//
// Returns line (int) which is the zero-based line.
// Returns column (int) which is the UTF-16 column within the line.
func (index *LineIndex) Position(offset int) (line int, column int) {
	offset = max(0, min(offset, len(index.text)))
	line = sort.Search(len(index.starts), func(candidate int) bool { return index.starts[candidate] > offset }) - 1
	offset = min(offset, index.ends[line])
	start := index.starts[line]
	if index.asciiLines[line] {
		return line, offset - start
	}
	return line, int(index.columnTable(line)[offset-start])
}

// Offset returns the byte offset of a zero-based line and UTF-16 column. A column past
// the end of the line's content gives the end of the content, and a column inside a
// character that takes two UTF-16 units gives the start of the next character.
//
// Takes line (int) which is the zero-based line.
// Takes column (int) which is the UTF-16 column within the line.
//
// Returns int which is the byte offset, or -1 when the line is not in the text.
func (index *LineIndex) Offset(line, column int) int {
	if line < 0 || line >= len(index.starts) {
		return -1
	}
	start, end := index.starts[line], index.ends[line]
	if column <= 0 {
		return start
	}
	if index.asciiLines[line] {
		return min(start+column, end)
	}
	table := index.columnTable(line)
	target := safeconv.IntToInt32(min(column, int(table[len(table)-1])))
	return start + sort.Search(len(table), func(candidate int) bool { return table[candidate] >= target })
}

// endLine records the end of a line and the start of the next one.
//
// Takes contentEnd (int) which is where the line's terminator starts.
// Takes nextStart (int) which is where the next line starts.
// Takes ascii (bool) which records whether the line's content is all ASCII.
func (index *LineIndex) endLine(contentEnd, nextStart int, ascii bool) {
	index.ends = append(index.ends, contentEnd)
	index.asciiLines = append(index.asciiLines, ascii)
	index.starts = append(index.starts, nextStart)
}

// columnTable returns the UTF-16 column of every byte of a line's content, building
// and keeping it on first use. Every byte of a character has the column where the
// character starts, and the last entry is the column of the content's end.
//
// Takes line (int) which is the zero-based line.
//
// Returns []int32 which has one entry per content byte plus one.
func (index *LineIndex) columnTable(line int) []int32 {
	if table, found := index.columnTables[line]; found {
		return table
	}
	content := index.text[index.starts[line]:index.ends[line]]
	table := make([]int32, len(content)+1)
	var column int32
	for position, character := range content {
		size := utf8.RuneLen(character)
		if character == utf8.RuneError {
			_, size = utf8.DecodeRuneInString(content[position:])
		}
		for offset := range size {
			table[position+offset] = column
		}
		column += safeconv.IntToInt32(utf16.RuneLen(character))
	}
	table[len(content)] = column
	if index.columnTables == nil {
		index.columnTables = make(map[int][]int32)
	}
	index.columnTables[line] = table
	return table
}

// NewDocument returns a document for one original source with no mappings yet.
//
// Takes source (string) which is the original source path.
// Takes content (string) which is the original source text.
//
// Returns Document which has empty mappings and names.
func NewDocument(source, content string) Document {
	return Document{
		Mappings:       "",
		Precision:      "",
		Unavailable:    "",
		Sources:        []string{source},
		SourcesContent: []string{content},
		Names:          []string{},
		Version:        SourceMapVersion,
	}
}

// AppendVLQ appends value to destination as a Base64 VLQ, the number format of the
// "mappings" field of a source map.
//
// Takes destination ([]byte) which the digits are appended to.
// Takes value (int) which is the number to encode.
//
// Returns []byte which is destination with the digits appended.
func AppendVLQ(destination []byte, value int) []byte {
	magnitude := value
	var sign uint64
	if value < 0 {
		magnitude = -value
		sign = 1
	}
	remaining := safeconv.IntToUint64(magnitude)<<1 | sign
	for {
		digit := remaining & vlqDigitMask
		remaining >>= vlqDigitBits
		if remaining != 0 {
			digit |= vlqContinuationBit
		}
		destination = append(destination, vlqAlphabet[digit])
		if remaining == 0 {
			return destination
		}
	}
}

// DecodeVLQ reads one Base64 VLQ value that starts at position.
//
// Takes text (Text) which holds the encoded mappings.
// Takes position (int) which is where the value starts.
//
// Returns value (int) which is the decoded number.
// Returns next (int) which is the position just after the value.
// Returns err (error) which wraps ErrInvalidVLQ, ErrTruncatedVLQ or ErrVLQOverflow
// when the value is malformed.
func DecodeVLQ[Text ~string | ~[]byte](text Text, position int) (value int, next int, err error) {
	if position < 0 || position >= len(text) {
		return 0, position, ErrTruncatedVLQ
	}
	var accumulated int64
	shift := 0
	for position < len(text) {
		digit := vlqDigit(text[position])
		if digit == invalidDigit {
			return 0, position, ErrInvalidVLQ
		}
		position++
		accumulated |= int64(digit&vlqDigitMask) << shift
		if digit&vlqContinuationBit == 0 {
			return finishVLQ(accumulated, position)
		}
		shift += vlqDigitBits
		if shift > vlqMaximumShift {
			return 0, position, ErrVLQOverflow
		}
	}
	return 0, position, ErrTruncatedVLQ
}

// IsLineTerminator reports whether character ends a line in JavaScript.
//
// Takes character (rune) which is the character to check.
//
// Returns bool which is true for "\n", "\r", U+2028 and U+2029.
func IsLineTerminator(character rune) bool {
	return character == '\n' || character == '\r' || character == lineSeparator || character == paragraphSeparator
}

// finishVLQ turns the accumulated bits of a VLQ value into a signed number.
//
// Takes accumulated (int64) which holds the value bits with the sign in bit zero.
// Takes position (int) which is the position after the value.
//
// Returns value (int) which is the signed value.
// Returns next (int) which is position, unchanged.
// Returns err (error) which wraps ErrVLQOverflow when the value is out of range.
func finishVLQ(accumulated int64, position int) (value int, next int, err error) {
	magnitude := accumulated >> 1
	if magnitude > math.MaxInt32 {
		return 0, position, ErrVLQOverflow
	}
	if accumulated&1 != 0 {
		magnitude = -magnitude
	}
	return safeconv.Int64ToInt(magnitude), position, nil
}

// vlqDigit returns the digit value of one byte of the VLQ alphabet.
//
// Takes character (byte) which is the byte to read.
//
// Returns int8 which is the digit value, or invalidDigit.
func vlqDigit(character byte) int8 {
	switch {
	case character >= 'A' && character <= 'Z':
		return safeconv.IntToInt8(int(character - 'A'))
	case character >= 'a' && character <= 'z':
		return safeconv.IntToInt8(int(character-'a') + lowerCaseBase)
	case character >= '0' && character <= '9':
		return safeconv.IntToInt8(int(character-'0') + numeralBase)
	case character == '+':
		return plusDigit
	case character == '/':
		return slashDigit
	default:
		return invalidDigit
	}
}
