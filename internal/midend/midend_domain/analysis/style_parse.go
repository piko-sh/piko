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

package analysis

import (
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// asciiCaseOffset converts an ASCII uppercase letter to lowercase.
	asciiCaseOffset = 'a' - 'A'
)

// StylePropertyName converts a camelCase style map key to the kebab-case CSS property
// name used by runtime style merging.
//
// Takes key (string) which is the style map key.
//
// Returns string which is the normalised CSS property name.
func StylePropertyName(key string) string {
	if key == "" {
		return ""
	}
	hasUpper := false
	for index := range len(key) {
		if key[index] >= 'A' && key[index] <= 'Z' {
			hasUpper = true
			break
		}
	}
	if !hasUpper {
		return key
	}
	buffer := make([]byte, 0, len(key)+len(key)/2)
	for index := range len(key) {
		character := key[index]
		if character >= 'A' && character <= 'Z' {
			if index > 0 {
				buffer = append(buffer, '-')
			}
			buffer = append(buffer, character+asciiCaseOffset)
		} else {
			buffer = append(buffer, character)
		}
	}
	return string(buffer)
}

// StyleDeclarationsFromString parses a semicolon-delimited static CSS style attribute
// string into a map of property names to trimmed values.
//
// Declarations are split with ast_domain.CutStyleDeclaration, so semicolons inside quoted
// strings or parenthesised CSS functions such as data-URI url(...) values are preserved.
// Later declarations override earlier ones for the same property.
//
// Takes style (string) which is the static style attribute value.
//
// Returns map[string]string which maps property names to trimmed values.
func StyleDeclarationsFromString(style string) map[string]string {
	declarations := make(map[string]string)
	for remaining := style; remaining != ""; {
		declaration, rest, found := ast_domain.CutStyleDeclaration(remaining)
		addStyleDeclaration(declarations, declaration)
		if !found {
			break
		}
		remaining = rest
	}
	return declarations
}

// addStyleDeclaration parses one "property: value" fragment into declarations.
//
// Takes declarations (map[string]string) which receives the parsed property and value.
// Takes raw (string) which contains one CSS declaration.
func addStyleDeclaration(declarations map[string]string, raw string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return
	}
	key, value, found := strings.Cut(trimmed, ":")
	if !found {
		return
	}
	key = strings.TrimSpace(key)
	value = strings.TrimSpace(value)
	if key != "" && value != "" {
		declarations[key] = value
	}
}
