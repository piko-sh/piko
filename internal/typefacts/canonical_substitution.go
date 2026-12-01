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

// CanonicalTypeArguments returns the type arguments of an instantiated named type in a
// canonical type string, seen through at most one pointer.
//
// Takes canonical (string) which is a canonical type string such as
// example.org/a.Box[example.org/b.V, map[string]int].
//
// Returns []string which holds each type argument in order.
// Returns bool which is false when the string is not an instantiated named type.
func CanonicalTypeArguments(canonical string) ([]string, bool) {
	head, bracketed, found := strings.Cut(strings.TrimPrefix(canonical, "*"), "[")
	if !found || head == "" || !strings.HasSuffix(bracketed, "]") {
		return nil, false
	}
	if _, ok := KeyOfCanonical(head); !ok {
		return nil, false
	}
	inner := strings.TrimSuffix(bracketed, "]")
	if matchingBracket(inner+"]") != len(inner) {
		return nil, false
	}
	var arguments []string
	depth := 0
	start := 0
	for position, character := range inner {
		switch character {
		case '[', '(', '{':
			depth++
		case ']', ')', '}':
			depth--
		case ',':
			if depth == 0 {
				arguments = append(arguments, strings.TrimSpace(inner[start:position]))
				start = position + 1
			}
		}
	}
	return append(arguments, strings.TrimSpace(inner[start:])), true
}

// SubstituteCanonical replaces unqualified type parameter names in type positions with
// their canonical arguments.
//
// Qualified names, struct fields, function parameters and method names remain unchanged
// even when they have the same spelling as a type parameter.
//
// Takes canonical (string) which is the canonical type string as declared.
// Takes arguments (map[string]string) which maps each type parameter to its canonical
// argument.
//
// Returns string which is the substituted canonical type string.
func SubstituteCanonical(canonical string, arguments map[string]string) string {
	if len(arguments) == 0 {
		return canonical
	}
	var builder strings.Builder
	builder.Grow(len(canonical))
	tokenStart := -1
	for position, character := range canonical {
		if isQualifiedNameDelimiter(character) {
			if tokenStart >= 0 {
				builder.WriteString(substitutedToken(canonical, tokenStart, position, arguments))
				tokenStart = -1
			}
			_, _ = builder.WriteRune(character)
			continue
		}
		if tokenStart < 0 {
			tokenStart = position
		}
	}
	if tokenStart >= 0 {
		builder.WriteString(substitutedToken(canonical, tokenStart, len(canonical), arguments))
	}
	return builder.String()
}

// substitutedToken returns one token of a canonical type string with a type parameter in
// a type position replaced by its argument.
//
// Takes canonical (string) which is the whole canonical type string.
// Takes start (int) which is where the token starts.
// Takes end (int) which is where the token ends.
// Takes arguments (map[string]string) which maps type parameters to their arguments.
//
// Returns string which is the token, replaced or as it was.
func substitutedToken(canonical string, start, end int, arguments map[string]string) string {
	token := canonical[start:end]
	prefix := ""
	if rest, found := strings.CutPrefix(token, variadicPrefix); found {
		prefix, token = variadicPrefix, rest
	}
	namesAField := end < len(canonical) && (canonical[end] == ' ' || canonical[end] == '(')
	if argument, found := arguments[token]; found && !namesAField {
		token = argument
	}
	return prefix + token
}
