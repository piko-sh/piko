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

package schemagen_domain

import (
	"bytes"
	"maps"
	"slices"
	"unicode"
	"unicode/utf8"
)

const (
	// importKeyword starts an import declaration.
	importKeyword = "import"
)

// importDeclaration locates one import declaration in a schema.
type importDeclaration struct {
	// path is the quoted import path without its quotes.
	path string

	// line is the one-based line of the declaration.
	line int

	// column is the one-based column of the declaration in Unicode code points.
	column int
}

// importedFiles links each imported file to an import in the entry schema.
type importedFiles struct {
	// files maps each import path to its text.
	files map[string][]byte

	// origins maps each import path to the declaration in the importing schema that reached
	// it, directly or through other imports.
	origins map[string]importDeclaration
}

// origin finds the declaration through which an imported file was reached.
//
// Takes importPath (string) which is the path a finding names.
//
// Returns importDeclaration which locates the declaration, or is zero when unknown.
// Returns bool which is true when importPath is one of the imported files.
func (f *importedFiles) origin(importPath string) (importDeclaration, bool) {
	if f == nil || importPath == "" {
		return importDeclaration{}, false
	}
	if _, found := f.files[importPath]; !found {
		return importDeclaration{}, false
	}
	return f.origins[importPath], true
}

// paths lists the imported files in sorted order.
//
// Returns []string which holds the import paths, or nil for none.
func (f *importedFiles) paths() []string {
	if f == nil || len(f.files) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(f.files))
}

// contents returns the imported files.
//
// Returns map[string][]byte which shares the stored paths and text, or nil for none.
func (f *importedFiles) contents() map[string][]byte {
	if f == nil {
		return nil
	}
	return f.files
}

// newImportedFiles links each file to the first direct import that leads to it.
//
// Takes entry ([]byte) which is the text of the importing schema.
// Takes files (map[string][]byte) which maps import paths to text and is retained without
// copying.
//
// Returns *importedFiles which holds the files, or nil when there are none.
func newImportedFiles(entry []byte, files map[string][]byte) *importedFiles {
	if len(files) == 0 {
		return nil
	}
	origins := make(map[string]importDeclaration, len(files))
	for _, declaration := range scanImports(entry) {
		queue := []string{declaration.path}
		for len(queue) > 0 {
			current := queue[0]
			queue = queue[1:]
			if _, seen := origins[current]; seen {
				continue
			}
			content, found := files[current]
			if !found {
				continue
			}
			origins[current] = declaration
			for _, nested := range scanImports(content) {
				queue = append(queue, nested.path)
			}
		}
	}
	return &importedFiles{files: files, origins: origins}
}

// scanImports finds the import declarations at the start of a schema.
//
// The scan stops at the first line that starts a type declaration or an annotation,
// because imports must come before those.
//
// Takes content ([]byte) which is the schema text.
//
// Returns []importDeclaration which lists each declaration in source order.
func scanImports(content []byte) []importDeclaration {
	var declarations []importDeclaration
	line := 0
	for rest := content; len(rest) > 0; {
		var current []byte
		current, rest, _ = bytes.Cut(rest, []byte("\n"))
		line++
		trimmed := bytes.TrimLeft(current, " \t\r")
		if bytes.HasPrefix(trimmed, []byte("type")) || bytes.HasPrefix(trimmed, []byte("@")) {
			break
		}
		importPath, ok := importPathOf(trimmed)
		if !ok {
			continue
		}
		column := utf8.RuneCount(current[:len(current)-len(trimmed)]) + 1
		declarations = append(declarations, importDeclaration{path: importPath, line: line, column: column})
	}
	return declarations
}

// importPathOf reads the path from a line holding an import declaration.
//
// Takes line ([]byte) which is the line with leading space removed.
//
// Returns string which is the import path.
// Returns bool which is false when the line is not an import declaration.
func importPathOf(line []byte) (string, bool) {
	rest, found := bytes.CutPrefix(line, []byte(importKeyword))
	if !found || len(rest) == 0 || (rest[0] != ' ' && rest[0] != '\t') {
		return "", false
	}
	rest = bytes.TrimLeft(rest, " \t")
	rest = bytes.TrimLeftFunc(rest, func(character rune) bool {
		return character == '_' || unicode.IsLetter(character) || unicode.IsDigit(character)
	})
	rest = bytes.TrimLeft(rest, " \t")
	quoted, found := bytes.CutPrefix(rest, []byte(`"`))
	if !found {
		return "", false
	}
	importPath, _, found := bytes.Cut(quoted, []byte(`"`))
	if !found {
		return "", false
	}
	return string(importPath), true
}
