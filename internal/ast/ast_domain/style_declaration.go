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

// CutStyleDeclaration splits style around its first top-level semicolon, returning the
// text before and after it.
//
// A semicolon is top-level when it sits outside every quoted CSS string and every
// parenthesised group, so data-URI url(...) values and quoted content keep their
// semicolons. Inside a quoted string a backslash escapes the next byte, so an escaped
// quote does not close the string. A closing parenthesis with no matching opener is
// ignored, and an unterminated string or group runs to the end of style. The scan is a
// single pass with no allocation and no nesting limit.
//
// Callers walk every declaration by cutting repeatedly until found is false, which
// matches strings.Cut on a plain semicolon for input with no quotes or parentheses.
//
// Takes style (string) which holds semicolon-separated CSS declarations.
//
// Returns declaration (string) which is the text before the top-level semicolon, or all
// of style when there is none.
// Returns rest (string) which is the text after the semicolon, or empty when there is
// none.
// Returns found (bool) which reports whether a top-level semicolon was found.
func CutStyleDeclaration(style string) (declaration, rest string, found bool) {
	prefix, after, hasSemi := strings.Cut(style, ";")
	if !hasSemi {
		return style, "", false
	}
	if isTopLevelStylePrefix(prefix) {
		return prefix, after, true
	}
	return cutStyleDeclarationSlow(style)
}

// isTopLevelStylePrefix reports whether prefix contains no unclosed quotes or
// parentheses, guaranteeing the immediately following semicolon sits at top level.
//
// Takes prefix (string) which is the substring before the first semicolon.
//
// Returns bool which is true when prefix has no quotes and at most one balanced
// parenthesised group.
func isTopLevelStylePrefix(prefix string) bool {
	if strings.IndexByte(prefix, '"') >= 0 || strings.IndexByte(prefix, '\'') >= 0 {
		return false
	}
	_, afterOpen, hasOpen := strings.Cut(prefix, "(")
	if !hasOpen {
		return true
	}
	return strings.IndexByte(afterOpen, '(') < 0 && strings.IndexByte(afterOpen, ')') >= 0
}

// cutStyleDeclarationSlow performs the full quote- and parenthesis-aware scan when a
// quote or opening parenthesis precedes the first semicolon in style.
//
// Takes style (string) which holds semicolon-separated CSS declarations.
//
// Returns declaration (string) which is the text before the first top-level semicolon, or
// all of style when there is none.
// Returns rest (string) which is the text after the semicolon, or empty when there is
// none.
// Returns found (bool) which reports whether a top-level semicolon was found.
func cutStyleDeclarationSlow(style string) (declaration, rest string, found bool) {
	var quote byte
	parenthesisDepth := 0
	escaped := false
	for index := range len(style) {
		character := style[index]
		if quote != 0 {
			quote, escaped = advanceQuotedStyleByte(character, quote, escaped)
			continue
		}
		switch character {
		case ';':
			if parenthesisDepth == 0 {
				return style[:index], style[index+1:], true
			}
		case '\'', '"':
			quote = character
		case '(':
			parenthesisDepth++
		case ')':
			if parenthesisDepth > 0 {
				parenthesisDepth--
			}
		}
	}
	return style, "", false
}

// advanceQuotedStyleByte updates quote and escape tracking inside a CSS string literal.
//
// Takes character (byte) which is the CSS byte to consume.
// Takes quote (byte) which identifies the open quote.
// Takes escaped (bool) which reports whether the preceding backslash escapes character.
//
// Returns nextQuote (byte) which identifies the still-open quote, or zero once closed.
// Returns nextEscaped (bool) which reports whether the next byte is escaped.
func advanceQuotedStyleByte(character byte, quote byte, escaped bool) (nextQuote byte, nextEscaped bool) {
	switch {
	case escaped:
		return quote, false
	case character == '\\':
		return quote, true
	case character == quote:
		return 0, false
	default:
		return quote, false
	}
}
