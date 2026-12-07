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

package render_domain

import (
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/daemon/daemon_dto"
)

const (
	// scriptStartTag is how every framework-built script element starts.
	scriptStartTag = "<script "

	// modulePreloadStartTag is how every framework-built module preload link starts.
	modulePreloadStartTag = `<link rel="modulepreload" `

	// scriptTagPrefix is scriptStartTag without its trailing space.
	scriptTagPrefix = "<script"

	// modulePreloadTagPrefix is modulePreloadStartTag without its trailing space.
	modulePreloadTagPrefix = `<link rel="modulepreload"`

	// cspTokenAttrStackSize holds a typical formatted CSP token attribute on the stack
	// without heap allocation.
	cspTokenAttrStackSize = 128
)

// cspSplitBytes holds a static HTML chunk both as a contiguous byte slice (for requests
// without a CSP token) and pre-split at each CSP token attribute insertion point (for
// requests with a CSP token).
type cspSplitBytes struct {
	// raw is the full static markup emitted unchanged when no CSP token is active.
	raw []byte

	// parts holds the contiguous chunks between CSP token attribute insertion points.
	// Joining parts with cspAttr reproduces the tokenised markup without scanning.
	parts [][]byte
}

// appendTo appends the static chunk to dst, inserting cspAttr at every pre-computed
// insertion point when cspAttr is non-empty.
//
// Takes dst ([]byte) which receives the appended markup.
// Takes cspAttr ([]byte) which is the formatted CSP token attribute, or empty.
//
// Returns []byte which is dst with the markup appended.
func (s *cspSplitBytes) appendTo(dst, cspAttr []byte) []byte {
	if len(s.raw) == 0 {
		return dst
	}
	if len(cspAttr) == 0 || len(s.parts) <= 1 {
		return append(dst, s.raw...)
	}
	dst = append(dst, s.parts[0]...)
	for index := 1; index < len(s.parts); index++ {
		dst = append(dst, cspAttr...)
		dst = append(dst, s.parts[index]...)
	}
	return dst
}

// cspToken returns the Content Security Policy token of the request being rendered.
//
// Returns string which is the token, or empty when the policy uses none or the render has
// no request.
func (rctx *renderContext) cspToken() string {
	if rctx.httpRequest == nil {
		return ""
	}
	return daemon_dto.CSPTokenFromContext(rctx.httpRequest.Context())
}

// appendCSPTokenAttribute appends the formatted CSP token attribute to dst. For tokens
// without HTML-special characters it writes directly into dst without heap allocation;
// otherwise it delegates to daemon_dto.CSPTokenAttribute so escaping stays in one place.
//
// Takes dst ([]byte) which receives the formatted attribute.
// Takes token (string) which is the request's CSP token, or empty.
//
// Returns []byte which is dst with the attribute appended when token is non-empty.
func appendCSPTokenAttribute(dst []byte, token string) []byte {
	if token == "" {
		return dst
	}
	if ast_domain.NeedsStaticHTMLEscape(token) {
		return append(dst, daemon_dto.CSPTokenAttribute(token)...)
	}
	dst = append(dst, ` nonce="`...)
	dst = append(dst, token...)
	return append(dst, '"')
}

// appendWithCSPToken appends framework-built markup to dst, inserting cspAttr into every
// script and modulepreload start tag when cspAttr is non-empty.
//
// Takes dst ([]byte) which receives the appended markup.
// Takes markup (string) which holds framework-built elements.
// Takes cspAttr ([]byte) which is the pre-formatted CSP token attribute, or empty.
//
// Returns []byte which is dst with the markup appended.
func appendWithCSPToken(dst []byte, markup string, cspAttr []byte) []byte {
	if markup == "" {
		return dst
	}
	if len(cspAttr) == 0 {
		return append(dst, markup...)
	}

	offset, prefix, matchLen := nextCSPTagMatch(markup, 0)
	if offset < 0 {
		return append(dst, markup...)
	}

	cursor := 0
	for offset >= 0 {
		dst = append(dst, markup[cursor:offset]...)
		dst = append(dst, prefix...)
		dst = append(dst, cspAttr...)
		dst = append(dst, ' ')
		cursor = offset + matchLen
		offset, prefix, matchLen = nextCSPTagMatch(markup, cursor)
	}
	return append(dst, markup[cursor:]...)
}

// splitMarkupForCSP pre-splits framework-built static markup around every script and
// modulepreload start tag so requests can splice in a CSP token attribute without
// rescanning the static markup.
//
// Takes markup (string) which holds static framework-built elements.
//
// Returns cspSplitBytes which holds both the raw bytes and pre-split parts.
func splitMarkupForCSP(markup string) cspSplitBytes {
	if markup == "" {
		return cspSplitBytes{raw: nil, parts: nil}
	}
	raw := []byte(markup)
	offset, prefix, matchLen := nextCSPTagMatch(markup, 0)
	if offset < 0 {
		return cspSplitBytes{raw: raw, parts: nil}
	}

	var parts [][]byte
	cursor := 0
	for offset >= 0 {
		partEnd := offset + len(prefix)
		parts = append(parts, raw[cursor:partEnd])
		cursor = offset + matchLen - 1
		offset, prefix, matchLen = nextCSPTagMatch(markup, offset+matchLen)
	}
	parts = append(parts, raw[cursor:])
	return cspSplitBytes{raw: raw, parts: parts}
}

// joinCSPSplitBytes merges an ordered sequence of pre-split chunks into one cspSplitBytes
// so a single appendTo call writes all static elements in one pass.
//
// Takes chunks (...cspSplitBytes) which are the ordered chunks to merge.
//
// Returns cspSplitBytes which combines all input chunks.
func joinCSPSplitBytes(chunks ...cspSplitBytes) cspSplitBytes {
	totalRaw := 0
	for index := range chunks {
		totalRaw += len(chunks[index].raw)
	}
	if totalRaw == 0 {
		return cspSplitBytes{raw: nil, parts: nil}
	}

	raw := make([]byte, 0, totalRaw)
	var parts [][]byte
	for index := range chunks {
		chunk := &chunks[index]
		if len(chunk.raw) == 0 {
			continue
		}
		raw = append(raw, chunk.raw...)
		if len(chunk.parts) <= 1 {
			parts = appendTrailingCSPSegment(parts, chunk.raw)
			continue
		}
		parts = appendTrailingCSPSegment(parts, chunk.parts[0])
		for partIndex := 1; partIndex < len(chunk.parts); partIndex++ {
			partCopy := make([]byte, len(chunk.parts[partIndex]))
			copy(partCopy, chunk.parts[partIndex])
			parts = append(parts, partCopy)
		}
	}
	if len(parts) <= 1 {
		return cspSplitBytes{raw: raw, parts: nil}
	}
	return cspSplitBytes{raw: raw, parts: parts}
}

// appendTrailingCSPSegment appends bytes onto the final part of parts, or starts parts
// when empty.
//
// Takes parts ([][]byte) which contains the existing markup segments.
// Takes segment ([]byte) which contains the bytes to append.
//
// Returns [][]byte which contains the updated markup segments.
func appendTrailingCSPSegment(parts [][]byte, segment []byte) [][]byte {
	if len(parts) == 0 {
		first := make([]byte, len(segment))
		copy(first, segment)
		return [][]byte{first}
	}
	last := len(parts) - 1
	parts[last] = append(parts[last], segment...)
	return parts
}

// nextCSPTagMatch finds the earliest framework-built script or modulepreload start tag in
// markup at or after start.
//
// Takes markup (string) which contains the HTML to search.
// Takes start (int) which is a byte offset from zero through len(markup).
//
// Returns index (int) which is the byte offset of the tag, or -1 if absent.
// Returns prefix (string) which contains the corresponding prefix, or an empty string if
// absent.
// Returns matchLen (int) which is the matched length in bytes, or zero if absent.
func nextCSPTagMatch(markup string, start int) (index int, prefix string, matchLen int) {
	rest := markup[start:]
	scriptOffset := strings.Index(rest, scriptStartTag)
	preloadOffset := strings.Index(rest, modulePreloadStartTag)

	if scriptOffset < 0 && preloadOffset < 0 {
		return -1, "", 0
	}
	if preloadOffset < 0 || (scriptOffset >= 0 && scriptOffset < preloadOffset) {
		return start + scriptOffset, scriptTagPrefix, len(scriptStartTag)
	}
	return start + preloadOffset, modulePreloadTagPrefix, len(modulePreloadStartTag)
}
