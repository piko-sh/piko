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
	// variadicPrefix marks a variadic parameter type inside a rendered type string.
	variadicPrefix = "..."
)

// CanonicalIdentity identifies a resolved type independently of import aliases.
//
// Unqualified types identify themselves. A qualified type needs a canonical spelling with
// matching names and structure, so a canonical pointer type cannot identify its
// dereferenced element.
//
// Takes plain (string) which is the alias-qualified type string.
// Takes canonical (string) which is the canonical type string recorded for the type, or
// empty when none was recorded.
//
// Returns string which is the identity to compare.
// Returns bool which is false when the type is qualified and has no matching canonical
// string, so the caller must fall back to comparing plain strings.
func CanonicalIdentity(plain, canonical string) (string, bool) {
	if len(qualifiedNames(plain)) == 0 {
		return plain, true
	}
	if canonical == "" || !SameShape(plain, canonical) {
		return "", false
	}
	return canonical, true
}

// SameShape reports whether two rendered type strings describe the same type shape with
// the same type names, ignoring how their packages are qualified.
//
// Takes first (string) which is one rendered type string.
// Takes second (string) which is the other rendered type string.
//
// Returns bool which is true when both strings are equal once every package qualifier is
// removed.
func SameShape(first, second string) bool {
	return unqualified(first) == unqualified(second)
}

// unqualified removes package qualifiers throughout a rendered type string.
//
// Takes typeString (string) which is the rendered type.
//
// Returns string which is the type string without qualifiers.
func unqualified(typeString string) string {
	if !strings.Contains(typeString, ".") {
		return typeString
	}
	var builder strings.Builder
	builder.Grow(len(typeString))
	tokenStart := -1
	for position, character := range typeString {
		if isQualifiedNameDelimiter(character) {
			if tokenStart >= 0 {
				builder.WriteString(unqualifiedToken(typeString[tokenStart:position]))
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
		builder.WriteString(unqualifiedToken(typeString[tokenStart:]))
	}
	return builder.String()
}

// unqualifiedToken drops the package qualifier from one token of a type string, keeping a
// variadic prefix.
//
// Takes token (string) which is a run of characters between delimiters.
//
// Returns string which is the token without its qualifier.
func unqualifiedToken(token string) string {
	prefix := ""
	if rest, found := strings.CutPrefix(token, variadicPrefix); found {
		prefix, token = variadicPrefix, rest
	}
	if _, name, found := strings.CutLast(token, "."); found {
		return prefix + name
	}
	return prefix + token
}
