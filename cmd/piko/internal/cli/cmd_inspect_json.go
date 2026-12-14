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

package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
)

const (
	// jsonIndentUnit is the indentation written per nesting level.
	jsonIndentUnit = "  "
)

var (
	// errMalformedJSON reports raw JSON whose strings or brackets do not balance.
	errMalformedJSON = errors.New("malformed JSON")
)

// rawJSON is JSON text that is printed without decoding.
type rawJSON []byte

// jsonIndenter re-indents JSON text as it streams to a writer.
//
// Streaming avoids holding a second copy of the inspection output in memory.
type jsonIndenter struct {
	// output receives the indented text.
	output *bufio.Writer

	// containers holds the closing bracket of each open object or array.
	containers []byte

	// inString is true inside a string literal.
	inString bool

	// escaped is true after a backslash inside a string literal.
	escaped bool

	// openPending is true after an opening bracket until its first value or its close.
	openPending bool
}

// write adds one byte of JSON text.
//
// Takes symbol (byte) which is the next input byte.
//
// Returns error which wraps errMalformedJSON for a mismatched bracket or an unexpected
// comma.
func (j *jsonIndenter) write(symbol byte) error {
	if j.inString {
		j.writeStringByte(symbol)
		return nil
	}
	switch symbol {
	case ' ', '\t', '\r', '\n':
		return nil
	case '{', '[':
		j.startValue()
		_ = j.output.WriteByte(symbol)
		j.containers = append(j.containers, closingBracket(symbol))
		j.openPending = true
		return nil
	case '}', ']':
		return j.closeContainer(symbol)
	case ',':
		if j.openPending || len(j.containers) == 0 {
			return fmt.Errorf("%w: unexpected ','", errMalformedJSON)
		}
		_ = j.output.WriteByte(',')
		j.newline()
		return nil
	case ':':
		_, _ = j.output.WriteString(": ")
		return nil
	case '"':
		j.startValue()
		_ = j.output.WriteByte(symbol)
		j.inString = true
		return nil
	default:
		j.startValue()
		_ = j.output.WriteByte(symbol)
		return nil
	}
}

// writeStringByte copies one byte of a string literal and tracks its end.
//
// Takes symbol (byte) which is the byte inside the string.
func (j *jsonIndenter) writeStringByte(symbol byte) {
	_ = j.output.WriteByte(symbol)
	switch {
	case j.escaped:
		j.escaped = false
	case symbol == '\\':
		j.escaped = true
	case symbol == '"':
		j.inString = false
	}
}

// startValue breaks the line after an opening bracket before its first value.
func (j *jsonIndenter) startValue() {
	if j.openPending {
		j.openPending = false
		j.newline()
	}
}

// closeContainer closes the innermost object or array.
//
// Takes symbol (byte) which is the closing bracket.
//
// Returns error which wraps errMalformedJSON if the closing bracket has no matching
// opening bracket.
func (j *jsonIndenter) closeContainer(symbol byte) error {
	last := len(j.containers) - 1
	if last < 0 || j.containers[last] != symbol {
		return fmt.Errorf("%w: unexpected %q", errMalformedJSON, symbol)
	}
	j.containers = j.containers[:last]
	if j.openPending {
		j.openPending = false
	} else {
		j.newline()
	}
	_ = j.output.WriteByte(symbol)
	return nil
}

// newline starts a new line at the current nesting depth.
func (j *jsonIndenter) newline() {
	_ = j.output.WriteByte('\n')
	for range j.containers {
		_, _ = j.output.WriteString(jsonIndentUnit)
	}
}

// finish checks that every string and container was closed.
//
// Returns error which wraps errMalformedJSON when the text ends early.
func (j *jsonIndenter) finish() error {
	if j.inString || len(j.containers) > 0 {
		return fmt.Errorf("%w: unexpected end of input", errMalformedJSON)
	}
	return nil
}

// writeIndentedJSON writes raw JSON text indented by two spaces per level.
//
// The structural check rejects unbalanced strings or brackets before writing anything.
// Callers must supply otherwise valid JSON.
//
// Takes w (io.Writer) which receives the indented text.
// Takes raw (rawJSON) which is the JSON text.
//
// Returns error which wraps errMalformedJSON on a structural failure or reports a
// write failure.
func writeIndentedJSON(w io.Writer, raw rawJSON) error {
	if err := indentJSON(io.Discard, raw); err != nil {
		return err
	}
	return indentJSON(w, raw)
}

// indentJSON streams indented JSON and flushes the writer on success.
//
// Takes w (io.Writer) which receives the indented text.
// Takes raw (rawJSON) which is the JSON text.
//
// Returns error which wraps errMalformedJSON on a structural failure or reports a
// write failure.
func indentJSON(w io.Writer, raw rawJSON) error {
	output, buffered := w.(*bufio.Writer)
	if !buffered {
		output = bufio.NewWriter(w)
	}
	indenter := jsonIndenter{output: output, containers: nil, inString: false, escaped: false, openPending: false}
	for _, symbol := range raw {
		if err := indenter.write(symbol); err != nil {
			return err
		}
	}
	if err := indenter.finish(); err != nil {
		return err
	}
	return indenter.output.Flush()
}

// closingBracket returns the bracket that closes an opening bracket.
//
// Takes opening (byte) which is '{' or '['.
//
// Returns byte which is '}' or ']'.
func closingBracket(opening byte) byte {
	if opening == '{' {
		return '}'
	}
	return ']'
}
