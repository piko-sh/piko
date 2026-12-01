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

package inspector_domain

import (
	"bytes"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"piko.sh/piko/internal/mem"
	"piko.sh/safedisk"
)

const (
	// declarationSourceFileBytes bounds one source file read to recover a declaration's
	// column. A larger file keeps the column export data gave.
	declarationSourceFileBytes = 8 << 20

	// declarationSourceCacheBytes bounds the source an encoder keeps between lookups. Past
	// it the cache starts again.
	declarationSourceCacheBytes = 32 << 20
)

// declarationSources recovers declaration columns from source lines when Go export data
// provides only line numbers.
type declarationSources struct {
	// files holds the content of the files read so far.
	files map[string][]byte

	// sandboxes holds one read-only sandbox per directory read.
	sandboxes map[string]safedisk.Sandbox

	// cachedBytes is the total size of files.
	cachedBytes int
}

// declarationColumn looks up the declaration name's 1-based column when export data
// reports column one. Other source columns pass through unchanged.
//
// Takes filePath (string) which is the declaring file.
// Takes line (int) which is the declaration's 1-based line.
// Takes column (int) which is the recorded 1-based column.
// Takes name (string) which is the declared name.
//
// Returns int which is the column of the declared name, or column when the line cannot be
// read or does not hold the name.
func (s *encoder) declarationColumn(filePath string, line, column int, name string) int {
	if column != 1 || filePath == "" || line <= 0 || name == "" {
		return column
	}
	content, readable := s.sources.read(filePath)
	if !readable {
		return column
	}
	if found := declaredNameColumn(mem.String(lineOf(content, line)), name); found > 0 {
		return found
	}
	return column
}

// read returns a source file's content, reading it once per encoder.
//
// Takes filePath (string) which is the absolute file path.
//
// Returns []byte which is the content.
// Returns bool which is false when the file cannot be read within the size bound.
func (d *declarationSources) read(filePath string) ([]byte, bool) {
	if content, cached := d.files[filePath]; cached {
		return content, content != nil
	}
	if d.files == nil {
		d.files = make(map[string][]byte)
		d.sandboxes = make(map[string]safedisk.Sandbox)
	}
	if d.cachedBytes > declarationSourceCacheBytes {
		clear(d.files)
		d.cachedBytes = 0
	}
	content := d.readUncached(filePath)
	d.files[filePath] = content
	d.cachedBytes += len(content)
	return content, content != nil
}

// readUncached reads a source file through a read-only sandbox on its directory.
//
// Takes filePath (string) which is the absolute file path.
//
// Returns []byte which is the content, or nil when the file cannot be read or is larger
// than declarationSourceFileBytes.
func (d *declarationSources) readUncached(filePath string) []byte {
	directory := filepath.Dir(filePath)
	sandbox, opened := d.sandboxes[directory]
	if !opened {
		created, err := safedisk.NewSandbox(directory, safedisk.ModeReadOnly)
		if err != nil {
			d.sandboxes[directory] = nil
			return nil
		}
		sandbox = created
		d.sandboxes[directory] = sandbox
	}
	if sandbox == nil {
		return nil
	}
	content, size, err := sandbox.ReadFileLimit(filepath.Base(filePath), declarationSourceFileBytes)
	if err != nil || int64(len(content)) != size {
		return nil
	}
	return content
}

// release closes the sandboxes and forgets the files read.
func (d *declarationSources) release() {
	for _, sandbox := range d.sandboxes {
		if sandbox != nil {
			_ = sandbox.Close()
		}
	}
	clear(d.sandboxes)
	clear(d.files)
	d.cachedBytes = 0
}

// lineOf returns the 1-based line of content without its line ending, or empty past the
// end.
//
// Takes content ([]byte) which is the file content.
// Takes line (int) which is the 1-based line.
//
// Returns []byte which is the line, sharing content's memory.
func lineOf(content []byte, line int) []byte {
	for current := 1; current < line; current++ {
		newline := bytes.IndexByte(content, '\n')
		if newline < 0 {
			return nil
		}
		content = content[newline+1:]
	}
	if newline := bytes.IndexByte(content, '\n'); newline >= 0 {
		content = content[:newline]
	}
	return bytes.TrimSuffix(content, []byte("\r"))
}

// declaredNameColumn returns the 1-based byte column of the first whole-word occurrence
// of a declared name on a line, after a method's receiver.
//
// Takes text (string) which is the declaration's line.
// Takes name (string) which is the declared name.
//
// Returns int which is the column, or 0 when the line does not hold the name.
func declaredNameColumn(text, name string) int {
	start := receiverEnd(text)
	for start <= len(text)-len(name) {
		offset := strings.Index(text[start:], name)
		if offset < 0 {
			return 0
		}
		at := start + offset
		if isWholeIdentifier(text, at, len(name)) {
			return at + 1
		}
		start = at + len(name)
	}
	return 0
}

// receiverEnd returns the offset just after a method declaration's receiver, or 0 for any
// other line.
//
// Takes text (string) which is the line.
//
// Returns int which is the offset to search from.
func receiverEnd(text string) int {
	trimmed := strings.TrimLeft(text, " \t")
	if !strings.HasPrefix(trimmed, "func") {
		return 0
	}
	afterFunc := strings.TrimLeft(trimmed[len("func"):], " \t")
	if !strings.HasPrefix(afterFunc, "(") {
		return 0
	}
	open := len(text) - len(afterFunc)
	depth := 0
	for index := open; index < len(text); index++ {
		switch text[index] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return index + 1
			}
		}
	}
	return 0
}

// isWholeIdentifier reports whether text holds an identifier exactly at [at, at+length).
//
// Takes text (string) which is the line.
// Takes at (int) which is the candidate's byte offset.
// Takes length (int) which is the candidate's byte length.
//
// Returns bool which is true when no identifier rune touches either end.
func isWholeIdentifier(text string, at, length int) bool {
	if at > 0 {
		before, _ := utf8.DecodeLastRuneInString(text[:at])
		if isIdentifierRune(before) {
			return false
		}
	}
	if end := at + length; end < len(text) {
		after, _ := utf8.DecodeRuneInString(text[end:])
		if isIdentifierRune(after) {
			return false
		}
	}
	return true
}

// isIdentifierRune reports whether a rune can be part of a Go identifier.
//
// Takes character (rune) which is the rune.
//
// Returns bool which is true for letters, digits and underscore.
func isIdentifierRune(character rune) bool {
	return character == '_' || unicode.IsLetter(character) || unicode.IsDigit(character)
}
