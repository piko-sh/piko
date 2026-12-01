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

package typefacts

import (
	"strings"
)

const (
	// qualifiedNameDelimiters are the characters that separate qualified names inside a
	// rendered type string.
	qualifiedNameDelimiters = " *[](){},;<"

	// asciiLimit is the first byte value outside ASCII. Bytes at or above it belong to
	// multi-byte runes, which are never delimiters.
	asciiLimit = 0x80
)

// QualifierPaths matches package qualifiers with the full import paths in a type's
// canonical spelling.
//
// Qualified names appear in the same order in both spellings.
//
// Takes plain (string) which is the alias-qualified type string.
// Takes canonical (string) which is the canonical type string of the same type.
//
// Returns map[string]string which maps each qualifier to its import path, or empty when
// the type has no qualified names.
// Returns bool which is false when the two strings do not have the same shape or one
// qualifier would map to two paths.
func QualifierPaths(plain, canonical string) (map[string]string, bool) {
	plainNames := qualifiedNames(plain)
	canonicalNames := qualifiedNames(canonical)
	if len(plainNames) != len(canonicalNames) {
		return nil, false
	}

	paths := make(map[string]string, len(plainNames))
	for index, plainName := range plainNames {
		qualifier, name, ok := splitQualifiedName(plainName)
		if !ok {
			return nil, false
		}
		path, canonicalName, ok := splitQualifiedName(canonicalNames[index])
		if !ok || name != canonicalName {
			return nil, false
		}
		if existing, seen := paths[qualifier]; seen && existing != path {
			return nil, false
		}
		paths[qualifier] = path
	}
	return paths, true
}

// qualifiedNames returns the qualified names of a rendered type string in order.
//
// Takes typeString (string) which is the rendered type.
//
// Returns []string which holds each token that contains a package qualifier.
func qualifiedNames(typeString string) []string {
	var names []string
	for token := range strings.FieldsFuncSeq(typeString, isQualifiedNameDelimiter) {
		token = strings.TrimPrefix(token, "...")
		if strings.Contains(token, ".") {
			names = append(names, token)
		}
	}
	return names
}

// isQualifiedNameDelimiter reports whether a character separates qualified names.
//
// Takes character (rune) which is the character to classify.
//
// Returns bool which is true for delimiters.
func isQualifiedNameDelimiter(character rune) bool {
	return strings.ContainsRune(qualifiedNameDelimiters, character)
}

// splitQualifiedName splits a qualified name at its last dot.
//
// Takes qualifiedName (string) which is a name such as models.User or
// example.org/models.User.
//
// Returns qualifier (string) which is the part before the last dot.
// Returns name (string) which is the part after it.
// Returns ok (bool) which is false when either part is empty.
func splitQualifiedName(qualifiedName string) (qualifier, name string, ok bool) {
	qualifier, name, ok = strings.CutLast(qualifiedName, ".")
	if !ok || qualifier == "" || name == "" {
		return "", "", false
	}
	return qualifier, name, true
}

// AppendQualifiedKeys appends the named types a canonical type string refers to, in the
// order they appear, so map[example.org/a.X][]example.org/b.Y yields a.X then b.Y.
//
// A caller that only reads the keys can pass a stack buffer, so listing them allocates
// nothing for the usual handful of names.
//
// Takes keys ([]TypeKey) which is the slice to append to.
// Takes canonical (string) which is a canonical type string.
//
// Returns []TypeKey which is keys with one key per qualified name appended. Unqualified
// names, including predeclared types, are omitted. It is nil when the bool is false.
// Returns bool which is false when a qualified name cannot be split into a path and a
// name.
func AppendQualifiedKeys(keys []TypeKey, canonical string) ([]TypeKey, bool) {
	tokenStart := -1
	for position := 0; position <= len(canonical); position++ {
		if position < len(canonical) && !isQualifiedNameDelimiterByte(canonical[position]) {
			if tokenStart < 0 {
				tokenStart = position
			}
			continue
		}
		if tokenStart < 0 {
			continue
		}
		token := strings.TrimPrefix(canonical[tokenStart:position], "...")
		tokenStart = -1
		if !strings.Contains(token, ".") {
			continue
		}
		packagePath, name, ok := splitQualifiedName(token)
		if !ok {
			return nil, false
		}
		keys = append(keys, TypeKey{PackagePath: packagePath, Name: name})
	}
	return keys, true
}

// isQualifiedNameDelimiterByte reports whether a byte ends a qualified-name token. The
// delimiters are all ASCII, so multi-byte runes are never delimiters.
//
// Takes character (byte) which is the byte to test.
//
// Returns bool which is true for a delimiter.
func isQualifiedNameDelimiterByte(character byte) bool {
	return character < asciiLimit && strings.IndexByte(qualifiedNameDelimiters, character) >= 0
}
