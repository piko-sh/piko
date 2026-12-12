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

package generator_domain

import (
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

const (
	// cssScopeAttrName is the attribute name used in scoped CSS selectors ([partial~=id]).
	cssScopeAttrName = "partial"
)

// partialAttrMatch holds byte offsets for one matched `[partial~=token]` CSS selector.
type partialAttrMatch struct {
	// tokenStart is the byte index where the scope token begins (inside any quotes).
	tokenStart int

	// tokenEnd marks the exclusive end of the token text.
	tokenEnd int

	// nextIndex is the byte index immediately following the closing ']'.
	nextIndex int
}

// resolveComponentStyleBlock selects manifest CSS and shortens scope tokens when enabled.
//
// Takes annotationResult (*annotator_dto.AnnotationResult) which supplies the canonical
// style block and project scope table.
// Takes useShortScopes (bool) which reports whether short scope tokens are emitted.
//
// Returns string which holds the effective CSS for the component.
func resolveComponentStyleBlock(annotationResult *annotator_dto.AnnotationResult, useShortScopes bool) string {
	if annotationResult == nil || annotationResult.StyleBlock == "" {
		return ""
	}
	if !useShortScopes {
		return annotationResult.StyleBlock
	}
	var (
		scopeTable *annotator_dto.ScopeTable
		components map[string]*annotator_dto.VirtualComponent
	)
	if annotationResult.VirtualModule != nil {
		scopeTable = annotationResult.VirtualModule.ScopeTable
		components = annotationResult.VirtualModule.ComponentsByHash
	}
	return shortenCSSScopes(annotationResult.StyleBlock, scopeTable, components)
}

// shortenCSSScopes replaces mapped scope tokens in [partial~=token] selectors outside
// strings and comments.
//
// If no token changes, shortenCSSScopes returns the original string without allocating.
//
// Takes css (string) which contains the aggregated scoped CSS.
// Takes scopeTable (*annotator_dto.ScopeTable) which maps hashed names to short tokens.
// Takes components (map[string]*annotator_dto.VirtualComponent) which supplies fallback
// short scope lookups when scopeTable is nil or lacks an entry.
//
// Returns string which holds the CSS with matching scope tokens shortened.
func shortenCSSScopes(
	css string,
	scopeTable *annotator_dto.ScopeTable,
	components map[string]*annotator_dto.VirtualComponent,
) string {
	if css == "" || (scopeTable == nil && len(components) == 0) || !strings.ContainsRune(css, '[') {
		return css
	}

	var builder strings.Builder
	lastFlush := 0
	index := 0
	for index < len(css) {
		switch css[index] {
		case '"', '\'':
			index = skipCSSQuotedString(css, index)
		case '/':
			index = advanceCSSSlash(css, index)
		case '[':
			index, lastFlush = rewritePartialSelectorAt(css, index, lastFlush, &builder, scopeTable, components)
		default:
			index++
		}
	}

	if lastFlush == 0 {
		return css
	}
	builder.WriteString(css[lastFlush:])
	return builder.String()
}

// advanceCSSSlash skips a `/* ... */` comment starting at index, or advances by one byte
// when '/' does not open a comment.
//
// Takes css (string) which holds the CSS source.
// Takes index (int) which is the byte index of '/'.
//
// Returns int which is the next byte index to inspect.
func advanceCSSSlash(css string, index int) int {
	if index+1 < len(css) && css[index+1] == '*' {
		return skipCSSComment(css, index)
	}
	return index + 1
}

// rewritePartialSelectorAt copies pending CSS and replaces a mapped scope token at index.
//
// Takes css (string) which holds the CSS source.
// Takes index (int) which is the byte index of '['.
// Takes lastFlush (int) which indexes the first byte still to copy.
// Takes builder (*strings.Builder) which receives rewritten CSS chunks lazily.
// Takes scopeTable (*annotator_dto.ScopeTable) which maps hashed names to short tokens.
// Takes components (map[string]*annotator_dto.VirtualComponent) which supplies fallback
// short scope lookups.
//
// Returns nextIndex (int) which is the next byte index to scan.
// Returns updatedFlush (int) which indexes the first byte still to copy.
func rewritePartialSelectorAt(
	css string,
	index int,
	lastFlush int,
	builder *strings.Builder,
	scopeTable *annotator_dto.ScopeTable,
	components map[string]*annotator_dto.VirtualComponent,
) (nextIndex, updatedFlush int) {
	match, ok := parsePartialAttrSelector(css, index)
	if !ok {
		return index + 1, lastFlush
	}
	rawToken := css[match.tokenStart:match.tokenEnd]
	shortToken := annotator_dto.ResolveShortScopeToken(rawToken, scopeTable, components)
	if shortToken == "" || shortToken == rawToken {
		return match.nextIndex, lastFlush
	}
	if builder.Len() == 0 {
		builder.Grow(len(css))
	}
	builder.WriteString(css[lastFlush:match.tokenStart])
	builder.WriteString(shortToken)
	return match.nextIndex, match.tokenEnd
}

// parsePartialAttrSelector finds the token in a [partial~=token] selector.
//
// The attribute name is case-insensitive. The token may be quoted and followed by a case
// flag.
//
// Takes css (string) which holds the full CSS text.
// Takes openBracket (int) which is the byte index of '['.
//
// Returns partialAttrMatch which holds the token and selector byte spans.
// Returns bool which reports whether the selector matched `[partial~=token]`.
func parsePartialAttrSelector(css string, openBracket int) (partialAttrMatch, bool) {
	pos := skipCSSWhitespace(css, openBracket+1)
	nameEnd := pos + len(cssScopeAttrName)
	if nameEnd > len(css) || !strings.EqualFold(css[pos:nameEnd], cssScopeAttrName) {
		return partialAttrMatch{}, false
	}

	pos = skipCSSWhitespace(css, nameEnd)
	if pos+1 >= len(css) || css[pos] != '~' || css[pos+1] != '=' {
		return partialAttrMatch{}, false
	}

	pos = skipCSSWhitespace(css, pos+2)
	tokenStart, tokenEnd, afterValue, ok := parseCSSAttrValue(css, pos)
	if !ok {
		return partialAttrMatch{}, false
	}

	closingPos := skipOptionalCSSAttrFlag(css, skipCSSWhitespace(css, afterValue))
	if closingPos >= len(css) || css[closingPos] != ']' {
		return partialAttrMatch{}, false
	}
	return partialAttrMatch{
		tokenStart: tokenStart,
		tokenEnd:   tokenEnd,
		nextIndex:  closingPos + 1,
	}, true
}

// parseCSSAttrValue parses an unquoted or quoted attribute selector value starting at
// pos.
//
// Takes css (string) which holds the CSS source.
// Takes pos (int) which is the first byte of the attribute value.
//
// Returns tokenStart (int) which is the start byte of the token text.
// Returns tokenEnd (int) which is the exclusive end of the token text.
// Returns afterValue (int) which is the byte immediately after the value (including any
// closing quote).
// Returns ok (bool) which reports whether a non-empty value was parsed.
func parseCSSAttrValue(css string, pos int) (tokenStart, tokenEnd, afterValue int, ok bool) {
	if pos >= len(css) {
		return 0, 0, 0, false
	}
	if css[pos] == '"' || css[pos] == '\'' {
		return parseQuotedCSSAttrValue(css, pos)
	}
	tokenStart = pos
	for pos < len(css) && !isCSSWhitespace(css[pos]) && css[pos] != ']' {
		pos++
	}
	if pos <= tokenStart {
		return 0, 0, 0, false
	}
	return tokenStart, pos, pos, true
}

// parseQuotedCSSAttrValue finds a nonempty quoted scope token and rejects backslash
// escapes.
//
// Takes css (string) which holds the CSS source.
// Takes pos (int) which is the byte index of the opening quote.
//
// Returns tokenStart (int) which is the start byte inside the quotes.
// Returns tokenEnd (int) which is the closing quote byte index.
// Returns afterValue (int) which is the byte index after the closing quote.
// Returns ok (bool) which reports whether a non-empty unescaped quoted value was parsed.
func parseQuotedCSSAttrValue(css string, pos int) (tokenStart, tokenEnd, afterValue int, ok bool) {
	quote := css[pos]
	tokenStart = pos + 1
	cursor := tokenStart
	for cursor < len(css) && css[cursor] != quote {
		if css[cursor] == '\\' {
			return 0, 0, 0, false
		}
		cursor++
	}
	if cursor >= len(css) || cursor <= tokenStart {
		return 0, 0, 0, false
	}
	return tokenStart, cursor, cursor + 1, true
}

// skipOptionalCSSAttrFlag skips an i or s flag in either case and any following
// whitespace.
//
// Takes css (string) which holds the CSS source.
// Takes pos (int) which is the byte index after the attribute value.
//
// Returns int which is the byte index expected to hold ']'.
func skipOptionalCSSAttrFlag(css string, pos int) int {
	if pos >= len(css) {
		return pos
	}
	switch css[pos] {
	case 'i', 'I', 's', 'S':
		return skipCSSWhitespace(css, pos+1)
	default:
		return pos
	}
}

// skipCSSQuotedString advances past a quoted CSS string literal starting at start,
// honouring backslash escapes.
//
// Takes css (string) which holds the CSS source.
// Takes start (int) which is the byte index of the opening quote.
//
// Returns int which is the byte index after the closing quote, or len(css) if
// unterminated.
func skipCSSQuotedString(css string, start int) int {
	quote := css[start]
	pos := start + 1
	length := len(css)
	for pos < length {
		switch css[pos] {
		case '\\':
			pos += 2
		case quote:
			return pos + 1
		default:
			pos++
		}
	}
	return length
}

// skipCSSComment advances past a `/* ... */` comment starting at start.
//
// Takes css (string) which holds the CSS source.
// Takes start (int) which is the byte index of '/'.
//
// Returns int which is the byte index after `*/`, or len(css) if unterminated.
func skipCSSComment(css string, start int) int {
	end := strings.Index(css[start+2:], "*/")
	if end < 0 {
		return len(css)
	}
	return start + 2 + end + 2
}

// skipCSSWhitespace skips consecutive CSS whitespace bytes.
//
// Takes css (string) which holds the CSS source.
// Takes start (int) which is the starting byte index.
//
// Returns int which is the first non-whitespace byte index at or after start.
func skipCSSWhitespace(css string, start int) int {
	pos := start
	for pos < len(css) && isCSSWhitespace(css[pos]) {
		pos++
	}
	return pos
}

// isCSSWhitespace reports whether ch is an ASCII CSS whitespace byte.
//
// Takes ch (byte) which is the byte to test.
//
// Returns bool which is true for space, tab, newline, carriage return, or form feed.
func isCSSWhitespace(ch byte) bool {
	return ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\f'
}
