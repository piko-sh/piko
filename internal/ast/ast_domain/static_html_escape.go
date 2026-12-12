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

package ast_domain

import (
	"strings"
)

const (
	// htmlSpecialCharacters are the bytes that EscapeStaticHTML escapes.
	htmlSpecialCharacters = `&<>"'`
)

// EscapeStaticHTML escapes static text and attributes with the same entities used by the
// runtime writer.
//
// Takes value (string) which is the decoded source value.
//
// Returns string which is the value with &, <, >, " and ' escaped.
func EscapeStaticHTML(value string) string {
	if !NeedsStaticHTMLEscape(value) {
		return value
	}
	return string(AppendHTMLEscaped(make([]byte, 0, len(value)+len(value)/2), value))
}

// NeedsStaticHTMLEscape reports whether EscapeStaticHTML changes a value.
//
// It is the one predicate for the HTML-special character set, shared by escape elision in
// the midend and the annotator's HTML-safety analysis, so their notion of safe text
// cannot drift from the escaper's.
//
// Takes value (string) which is the decoded source value.
//
// Returns bool which is true when the value holds &, <, >, " or '.
func NeedsStaticHTMLEscape(value string) bool {
	return strings.ContainsAny(value, htmlSpecialCharacters)
}
