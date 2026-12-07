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

package svgasset

import (
	"cmp"
	"hash/fnv"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"

	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// tagNameDefs is the SVG definitions container whose children are flattened on hoist.
	tagNameDefs = "defs"

	// attributeNameID is the SVG element identifier attribute name.
	attributeNameID = "id"

	// attributeNameHref is the SVG fragment link attribute name.
	attributeNameHref = "href"

	// attributeNameXlinkHref is the legacy XML-namespaced SVG fragment link attribute name.
	attributeNameXlinkHref = "xlink:href"

	// urlReferencePrefix is the opening of a CSS url() reference such as url(#gradient).
	urlReferencePrefix = "url("

	// symbolTagOverhead is the fixed byte count of a <symbol> wrapper with a viewBox.
	symbolTagOverhead = 36

	// rewrittenURLSpareBytes is extra builder room reserved when rewriting url() references.
	rewrittenURLSpareBytes = 16

	// idPrefixRadix is the base used to format the FNV-1a hash into a short identifier
	// prefix.
	idPrefixRadix = 36

	// idPrefixBufferSize fits the leading 's' plus the maximum 13 base-36 digits of a uint64
	// hash on the stack.
	idPrefixBufferSize = 18

	// defaultPooledBufferCapacity is the initial capacity of newly allocated pooled buffers.
	defaultPooledBufferCapacity = 256

	// maxPooledBuilderCapacity caps byte buffers retained in the pool.
	maxPooledBuilderCapacity = 64 * 1024

	// rawElementTrailingTokenCount is the number of extra tokens emitted for a <style> or
	// <script> body and its closing tag after the start tag.
	rawElementTrailingTokenCount = 2
)

// svgTokenKind classifies a token produced while tokenising SVG inner markup.
type svgTokenKind uint8

const (
	// tokenText is literal character data between tags, emitted unchanged.
	tokenText svgTokenKind = iota

	// tokenStart is an element start tag, which may be self-closing.
	tokenStart

	// tokenEnd is an element end tag.
	tokenEnd

	// tokenVerbatim is a comment, CDATA section, processing instruction, or doctype.
	tokenVerbatim

	// tokenStyleText is the raw body of a <style> element where url(#id) is rewritten.
	tokenStyleText

	// tokenScriptText is the raw body of a <script> element, emitted unchanged.
	tokenScriptText
)

var (
	// hoistElements is the set of referenceable SVG definition elements hoisted into the
	// shared sprite <defs> block.
	hoistElements = map[string]struct{}{
		"linearGradient": {},
		"radialGradient": {},
		"pattern":        {},
		"filter":         {},
		"clipPath":       {},
		"mask":           {},
		"marker":         {},
	}

	// hoistElementOpenPrefixes holds the opening tag prefixes scanned by
	// containsHoistElement without per-call string concatenation.
	hoistElementOpenPrefixes = [...]string{
		"<" + tagNameDefs,
		"<linearGradient",
		"<radialGradient",
		"<pattern",
		"<filter",
		"<clipPath",
		"<mask",
		"<marker",
	}

	// bufferPool reuses byte slices during symbol and use-tag assembly.
	bufferPool = sync.Pool{
		New: func() any {
			buffer := make([]byte, 0, defaultPooledBufferCapacity)
			return &buffer
		},
	}
)

// SymbolResult holds the pre-computed sprite <symbol> element, hoisted <defs> children,
// and escaped artefact identifier for an SVG asset.
type SymbolResult struct {
	// Symbol is the formatted <symbol id="..." ...>...</symbol> element.
	Symbol string

	// Defs holds hoisted definition elements (gradients, patterns, filters, clip paths,
	// masks, markers, and flattened <defs> children), or empty when none exist.
	Defs string

	// EscapedArtefactID is the HTML-escaped artefact identifier for <use href="#...">.
	EscapedArtefactID string

	// FellBack reports whether the symbol wraps the original inner markup after a failed
	// rewrite.
	FellBack bool
}

// svgTagAttribute holds one parsed attribute of an inner start tag, preserving its quote
// byte so re-serialisation keeps the original quoting style.
type svgTagAttribute struct {
	// name is the attribute name with its original case.
	name string

	// value is the raw attribute value between its quotes.
	value string

	// quote is the original quote byte, either a double or a single quote.
	quote byte

	// hasValue reports whether the attribute had an explicit value.
	hasValue bool
}

// svgToken is a single token from the SVG inner markup tokeniser.
type svgToken struct {
	// raw holds literal bytes for text, verbatim, style, and script tokens.
	raw string

	// name is the element name for start and end tokens.
	name string

	// attributes holds the parsed attributes for start tokens.
	attributes []svgTagAttribute

	// kind classifies the token.
	kind svgTokenKind

	// selfClose reports whether a start token closed itself.
	selfClose bool
}

// svgFrame tracks one open element while serialising inner SVG markup.
type svgFrame struct {
	// tagDestination receives this element's own tags and children.
	tagDestination *[]byte

	// parentDestination is restored when this element closes.
	parentDestination *[]byte

	// name is the element name matched against the corresponding end tag.
	name string

	// emitTags reports whether this element's own start and end tags are written.
	emitTags bool
}

// svgRewriter routes tokens into the symbol body or the hoisted definitions while
// rewriting identifiers and fragment references.
type svgRewriter struct {
	// rename maps each original identifier to its namespaced form.
	rename map[string]string

	// body receives the drawable symbol content.
	body *[]byte

	// defs receives hoisted definition elements.
	defs *[]byte

	// current is the active destination for the element being processed.
	current *[]byte

	// stack holds the currently open elements, innermost last.
	stack []svgFrame

	// maxDepth caps the stack depth.
	maxDepth int
}

// writeToken dispatches one token to the active destination.
//
// Takes token (svgToken) which contains the token to process.
//
// Returns bool which reports whether the token fits the nesting limit and open elements.
func (rewriter *svgRewriter) writeToken(token svgToken) bool {
	switch token.kind {
	case tokenText, tokenVerbatim, tokenScriptText:
		*rewriter.current = append(*rewriter.current, token.raw...)
	case tokenStyleText:
		*rewriter.current = append(*rewriter.current, rewriteURLRefs(token.raw, rewriter.rename)...)
	case tokenStart:
		return rewriter.openElement(token)
	case tokenEnd:
		return rewriter.closeElement(token)
	}
	return true
}

// openElement writes a start tag and pushes a frame for non-self-closing elements.
//
// Takes token (svgToken) which contains the token to process.
//
// Returns bool which reports whether the element fits the nesting limit.
func (rewriter *svgRewriter) openElement(token svgToken) bool {
	if len(rewriter.stack)+1 > rewriter.maxDepth {
		return false
	}

	tagDestination := rewriter.current
	emitTags := true
	switch {
	case token.name == tagNameDefs:
		tagDestination = rewriter.defs
		emitTags = false
	case isHoistElement(token.name):
		tagDestination = rewriter.defs
	}

	if emitTags {
		writeStartTag(tagDestination, token, rewriter.rename)
	}

	if !token.selfClose {
		rewriter.stack = append(rewriter.stack, svgFrame{
			tagDestination:    tagDestination,
			parentDestination: rewriter.current,
			name:              token.name,
			emitTags:          emitTags,
		})
		rewriter.current = tagDestination
	}

	return true
}

// closeElement pops the open element matching token and restores the parent destination.
//
// Takes token (svgToken) which contains the token to process.
//
// Returns bool which reports whether the tag matches the last open element.
func (rewriter *svgRewriter) closeElement(token svgToken) bool {
	if len(rewriter.stack) == 0 {
		return false
	}
	top := rewriter.stack[len(rewriter.stack)-1]
	if top.name != token.name {
		return false
	}
	rewriter.stack = rewriter.stack[:len(rewriter.stack)-1]
	if top.emitTags {
		*top.tagDestination = append(*top.tagDestination, closeTagPrefix...)
		*top.tagDestination = append(*top.tagDestination, token.name...)
		*top.tagDestination = append(*top.tagDestination, '>')
	}
	rewriter.current = top.parentDestination
	return true
}

// svgTokeniser collects markup and text tokens and charges attributes to the same budget.
type svgTokeniser struct {
	// tokens holds the accumulated token stream in document order.
	tokens []svgToken

	// usedTokens tracks total tokens charged across markup, text, and attributes.
	usedTokens int

	// maxTokens sets the largest token count the parser accepts.
	maxTokens int
}

// chargeTokens adds count to usedTokens and reports whether the total stays within limit.
//
// Takes count (int) which specifies how many tokens to charge.
//
// Returns bool which reports whether the token budget was not exceeded.
func (tokeniser *svgTokeniser) chargeTokens(count int) bool {
	tokeniser.usedTokens += count
	return tokeniser.usedTokens <= tokeniser.maxTokens
}

// remainingTokens returns how many tokens remain before maxTokens is reached.
//
// Returns int which is the non-negative remaining token budget.
func (tokeniser *svgTokeniser) remainingTokens() int {
	return max(tokeniser.maxTokens-tokeniser.usedTokens, 0)
}

// appendMarkup appends the tokens for one markup construct.
//
// Takes content (string) which contains the markup to scan.
// Takes position (int) which sets the starting byte offset.
//
// Returns int which counts the bytes consumed.
// Returns bool which reports whether the construct was parsed within the token budget.
func (tokeniser *svgTokeniser) appendMarkup(content string, position int) (int, bool) {
	remaining := content[position:]

	for _, marker := range verbatimMarkers {
		if !strings.HasPrefix(remaining, marker[0]) {
			continue
		}
		segment, used, found := sliceUntil(content, position, marker[0], marker[1])
		if !found || !tokeniser.chargeTokens(1) {
			return 0, false
		}
		tokeniser.tokens = append(tokeniser.tokens, svgToken{
			raw:        segment,
			name:       "",
			attributes: nil,
			kind:       tokenVerbatim,
			selfClose:  false,
		})
		return used, true
	}

	if afterClose, ok := strings.CutPrefix(remaining, closeTagPrefix); ok {
		namePart, _, found := strings.Cut(afterClose, ">")
		if !found || !tokeniser.chargeTokens(1) {
			return 0, false
		}
		tokeniser.tokens = append(tokeniser.tokens, svgToken{
			raw:        "",
			name:       strings.TrimSpace(namePart),
			attributes: nil,
			kind:       tokenEnd,
			selfClose:  false,
		})
		return len(closeTagPrefix) + len(namePart) + 1, true
	}

	if strings.HasPrefix(remaining, "<!") {
		end, ok := indexDeclarationEnd(content, position)
		if !ok || !tokeniser.chargeTokens(1) {
			return 0, false
		}
		tokeniser.tokens = append(tokeniser.tokens, svgToken{
			raw:        content[position : end+1],
			name:       "",
			attributes: nil,
			kind:       tokenVerbatim,
			selfClose:  false,
		})
		return (end + 1) - position, true
	}

	return tokeniser.appendStartTag(content, position)
}

// appendStartTag records a start tag, including the body and end tag for raw text.
//
// Takes content (string) which contains the markup to scan.
// Takes position (int) which sets the starting byte offset.
//
// Returns int which counts the bytes consumed.
// Returns bool which is false for malformed markup or a token count above the limit.
func (tokeniser *svgTokeniser) appendStartTag(content string, position int) (int, bool) {
	tagEnd := indexTagEnd(content, position)
	if tagEnd < 0 {
		return 0, false
	}

	inner := content[position+1 : tagEnd]
	selfClose := false
	if strings.HasSuffix(inner, "/") {
		selfClose = true
		inner = inner[:len(inner)-1]
	}

	name, attributeBody := splitTagName(inner)
	if name == "" || !tokeniser.chargeTokens(1) {
		return 0, false
	}

	attributes, attributesOK := parseTagAttributes(attributeBody, tokeniser.remainingTokens())
	if !attributesOK {
		return 0, false
	}
	tokeniser.usedTokens += len(attributes)

	startToken := svgToken{
		raw:        "",
		name:       name,
		attributes: attributes,
		kind:       tokenStart,
		selfClose:  selfClose,
	}

	bodyStart := tagEnd + 1
	if selfClose || (name != tagNameStyle && name != tagNameScript) {
		tokeniser.tokens = append(tokeniser.tokens, startToken)
		return bodyStart - position, true
	}

	return tokeniser.appendRawTextElement(content, position, bodyStart, name, startToken)
}

// appendRawTextElement records the opening tag, raw body and closing tag.
//
// Takes content (string) which contains the markup to scan.
// Takes position (int) which sets the starting byte offset.
// Takes bodyStart (int) which marks the first byte after the opening tag.
// Takes name (string) which names the element to match.
// Takes startToken (svgToken) which contains the opening tag.
//
// Returns int which counts the bytes consumed from the opening tag.
// Returns bool which reports whether the closing tag was found within the token budget.
func (tokeniser *svgTokeniser) appendRawTextElement(
	content string,
	position int,
	bodyStart int,
	name string,
	startToken svgToken,
) (int, bool) {
	closeStart := indexCloseTag(content, bodyStart, name)
	if closeStart < 0 {
		return 0, false
	}
	closeEnd := strings.IndexByte(content[closeStart:], '>')
	if closeEnd < 0 || !tokeniser.chargeTokens(rawElementTrailingTokenCount) {
		return 0, false
	}

	bodyKind := tokenScriptText
	if name == tagNameStyle {
		bodyKind = tokenStyleText
	}

	tokeniser.tokens = append(
		tokeniser.tokens,
		startToken,
		svgToken{
			raw:        content[bodyStart:closeStart],
			name:       "",
			attributes: nil,
			kind:       bodyKind,
			selfClose:  false,
		},
		svgToken{
			raw:        "",
			name:       name,
			attributes: nil,
			kind:       tokenEnd,
			selfClose:  false,
		},
	)
	return (closeStart + closeEnd + 1) - position, true
}

// FormatEscapedArtefactID returns the HTML-escaped form of artefactID suitable for
// embedding inside <use href="#..."> and <symbol id="..."> attributes.
//
// Takes artefactID (string) which identifies the sprite symbol.
//
// Returns string which contains the escaped identifier.
func FormatEscapedArtefactID(artefactID string) string {
	return string(ast_domain.AppendHTMLEscaped(nil, artefactID))
}

// BuildSymbolAndDefs builds a sprite symbol with namespaced identifiers and hoisted
// definitions. If rewriting fails, the symbol wraps the original inner markup and
// FellBack is true.
//
// Takes artefactID (string) which identifies the sprite symbol.
// Takes parsed (*ParsedSVG) which contains the parsed asset or is nil.
// Takes options (...ParseOption) which override the default resource limits in order.
//
// Returns SymbolResult which contains the symbol and definitions or is zero for a nil
// asset.
func BuildSymbolAndDefs(artefactID string, parsed *ParsedSVG, options ...ParseOption) SymbolResult {
	if parsed == nil {
		return SymbolResult{}
	}

	config := buildParseConfig(options)
	escapedID := FormatEscapedArtefactID(artefactID)
	viewBox := parsed.ViewBox
	if viewBox == "" && len(parsed.RootAttributes) > 0 {
		viewBox = extractAttrValue(parsed.RootAttributes, attributeNameViewBox)
	}

	inner := parsed.InnerHTML
	if !svgNeedsTransform(inner) {
		return SymbolResult{
			Symbol:            formatSymbolTag(escapedID, viewBox, inner),
			Defs:              "",
			EscapedArtefactID: escapedID,
			FellBack:          false,
		}
	}

	body, hoisted, ok := transformSVG(svgIDPrefix(artefactID), inner, config)
	if !ok {
		return SymbolResult{
			Symbol:            formatSymbolTag(escapedID, viewBox, inner),
			Defs:              "",
			EscapedArtefactID: escapedID,
			FellBack:          true,
		}
	}

	return SymbolResult{
		Symbol:            formatSymbolTag(escapedID, viewBox, body),
		Defs:              hoisted,
		EscapedArtefactID: escapedID,
		FellBack:          false,
	}
}

// formatSymbolTag formats a <symbol> element with an already-escaped identifier and
// optional viewBox wrapping content.
//
// Takes escapedID (string) which contains the HTML-escaped symbol identifier.
// Takes viewBox (string) which sets the viewport when nonempty.
// Takes content (string) which contains the symbol body.
//
// Returns string which contains the complete symbol element.
func formatSymbolTag(escapedID string, viewBox string, content string) string {
	buffer := getBuffer()
	defer putBuffer(buffer)

	*buffer = slices.Grow(*buffer, symbolTagOverhead+len(escapedID)+len(viewBox)+len(content))
	*buffer = append(*buffer, `<symbol id="`...)
	*buffer = append(*buffer, escapedID...)
	*buffer = append(*buffer, '"')

	if viewBox != "" {
		*buffer = append(*buffer, ` viewBox="`...)
		*buffer = ast_domain.AppendHTMLEscaped(*buffer, viewBox)
		*buffer = append(*buffer, '"')
	}

	*buffer = append(*buffer, '>')
	*buffer = append(*buffer, content...)
	*buffer = append(*buffer, `</symbol>`...)
	return string(*buffer)
}

// svgIDPrefix derives a deterministic identifier prefix for artefactID using FNV-1a 64.
//
// Takes artefactID (string) which identifies the sprite symbol.
//
// Returns string which contains the namespace prefix.
func svgIDPrefix(artefactID string) string {
	hasher := fnv.New64a()
	_, _ = io.WriteString(hasher, artefactID)

	var buffer [idPrefixBufferSize]byte
	buffer[0] = 's'
	return string(strconv.AppendUint(buffer[:1], hasher.Sum64(), idPrefixRadix))
}

// svgNeedsTransform reports whether inner contains fragment references or hoistable
// definitions requiring tokenisation and identifier namespacing.
//
// Takes inner (string) which contains the inner markup.
//
// Returns bool which reports whether the markup may need rewriting.
func svgNeedsTransform(inner string) bool {
	if indexFoldURLPrefix(inner) >= 0 {
		return true
	}
	if containsLocalHref(inner) {
		return true
	}
	return containsHoistElement(inner)
}

// containsLocalHref reports whether inner contains an href attribute whose value starts
// with '#' (quoted or unquoted, with optional ASCII whitespace around '=').
//
// Takes inner (string) which contains the inner markup.
//
// Returns bool which reports whether a local href was found.
func containsLocalHref(inner string) bool {
	search := 0
	for {
		offset := strings.Index(inner[search:], attributeNameHref)
		if offset < 0 {
			return false
		}
		position := search + offset + len(attributeNameHref)
		search = position

		position = skipWhitespaceASCII(inner, position)
		if position >= len(inner) || inner[position] != '=' {
			continue
		}
		position = skipWhitespaceASCII(inner, position+1)
		if position >= len(inner) {
			return false
		}
		if inner[position] == '"' || inner[position] == '\'' {
			position++
		}
		if position < len(inner) && inner[position] == '#' {
			return true
		}
	}
}

// containsHoistElement reports whether inner mentions <defs or any hoistable definition
// element.
//
// Takes inner (string) which contains the inner markup.
//
// Returns bool which reports whether the markup may contain a hoistable element.
func containsHoistElement(inner string) bool {
	for _, prefix := range hoistElementOpenPrefixes {
		if strings.Contains(inner, prefix) {
			return true
		}
	}
	return false
}

// isHoistElement reports whether an element name is hoisted into the shared <defs> block.
//
// Takes name (string) which names the element or attribute to match.
//
// Returns bool which reports whether the element belongs in the shared definitions.
func isHoistElement(name string) bool {
	_, ok := hoistElements[name]
	return ok
}

// transformSVG tokenises inner, namespaces every defined identifier with prefix, and
// serialises the result into a symbol body and hoisted definitions string.
//
// Takes prefix (string) which prefixes identifiers defined in the asset.
// Takes inner (string) which contains the inner markup.
// Takes config (parseConfig) which sets the transform limits.
//
// Returns string which contains drawable markup.
// Returns string which contains hoisted definitions.
// Returns bool which reports whether transformation succeeded within the limits.
func transformSVG(prefix string, inner string, config parseConfig) (body string, defs string, ok bool) {
	if len(inner) > config.maxBytes {
		return "", "", false
	}

	tokens, tokenOK := tokeniseSVG(inner, config.maxTokens)
	if !tokenOK {
		return "", "", false
	}

	renameMap, idsOK := collectSVGIDs(tokens, prefix, config.maxIDs)
	if !idsOK {
		return "", "", false
	}

	return serialiseSVG(tokens, renameMap, config.maxDepth)
}

// collectSVGIDs builds the rename map from every element id defined in tokens to its
// namespaced form, returning ok false when maxIDs is exceeded.
//
// Takes tokens ([]svgToken) which contains the tokens in document order.
// Takes prefix (string) which prefixes identifiers defined in the asset.
// Takes maxIDs (int) which limits the number of distinct identifiers.
//
// Returns map[string]string which maps identifiers to their namespaced forms.
// Returns bool which reports whether the distinct identifiers fit the limit.
func collectSVGIDs(tokens []svgToken, prefix string, maxIDs int) (map[string]string, bool) {
	renameMap := make(map[string]string)
	for index := range tokens {
		if tokens[index].kind != tokenStart {
			continue
		}
		if !collectTokenIDs(tokens[index], prefix, maxIDs, renameMap) {
			return nil, false
		}
	}
	return renameMap, true
}

// collectTokenIDs records each non-empty id attribute on token into renameMap.
//
// Takes token (svgToken) which contains the token to process.
// Takes prefix (string) which prefixes identifiers defined in the asset.
// Takes maxIDs (int) which limits the number of distinct identifiers.
// Takes renameMap (map[string]string) which maps original identifiers to namespaced
// identifiers.
//
// Returns bool which reports whether the identifiers fit the limit.
func collectTokenIDs(token svgToken, prefix string, maxIDs int, renameMap map[string]string) bool {
	for _, attribute := range token.attributes {
		if attribute.name != attributeNameID || !attribute.hasValue || attribute.value == "" {
			continue
		}
		if _, exists := renameMap[attribute.value]; exists {
			continue
		}
		renameMap[attribute.value] = prefix + "-" + attribute.value
		if len(renameMap) > maxIDs {
			return false
		}
	}
	return true
}

// serialiseSVG routes hoisted definition subtrees into defs and drawable markup into
// body.
//
// Takes tokens ([]svgToken) which contains the tokens in document order.
// Takes renameMap (map[string]string) which maps original identifiers to namespaced
// identifiers.
// Takes maxDepth (int) which limits element nesting.
//
// Returns string which contains drawable markup.
// Returns string which contains hoisted definitions.
// Returns bool which reports whether nesting was balanced and within the limit.
func serialiseSVG(tokens []svgToken, renameMap map[string]string, maxDepth int) (body string, defs string, ok bool) {
	bodyBuffer := getBuffer()
	defsBuffer := getBuffer()
	defer putBuffer(bodyBuffer)
	defer putBuffer(defsBuffer)

	rewriter := &svgRewriter{
		rename:   renameMap,
		body:     bodyBuffer,
		defs:     defsBuffer,
		current:  bodyBuffer,
		stack:    nil,
		maxDepth: maxDepth,
	}

	for index := range tokens {
		if !rewriter.writeToken(tokens[index]) {
			return "", "", false
		}
	}

	if len(rewriter.stack) != 0 {
		return "", "", false
	}
	return string(*bodyBuffer), string(*defsBuffer), true
}

// writeStartTag serialises a start tag while rewriting its id and reference attributes.
//
// Takes buffer (*[]byte) which receives the formatted markup.
// Takes token (svgToken) which contains the token to process.
// Takes renameMap (map[string]string) which maps original identifiers to namespaced
// identifiers.
func writeStartTag(buffer *[]byte, token svgToken, renameMap map[string]string) {
	*buffer = append(*buffer, '<')
	*buffer = append(*buffer, token.name...)

	for _, attribute := range token.attributes {
		*buffer = append(*buffer, ' ')
		*buffer = append(*buffer, attribute.name...)
		if !attribute.hasValue {
			continue
		}
		quote := cmp.Or(attribute.quote, byte('"'))
		*buffer = append(*buffer, '=', quote)
		writeEscapedTagAttrValue(buffer, rewriteAttributeValue(attribute.name, attribute.value, renameMap), quote)
		*buffer = append(*buffer, quote)
	}

	if token.selfClose {
		*buffer = append(*buffer, "/>"...)
	} else {
		*buffer = append(*buffer, '>')
	}
}

// writeEscapedTagAttrValue writes an inner attribute value so it cannot break out of its
// surrounding quote delimiter or inject a raw '<'.
//
// Takes buffer (*[]byte) which receives the formatted markup.
// Takes value (string) which contains the attribute text.
// Takes quote (byte) which specifies the quote delimiter.
func writeEscapedTagAttrValue(buffer *[]byte, value string, quote byte) {
	if strings.IndexByte(value, quote) < 0 && strings.IndexByte(value, '<') < 0 {
		*buffer = append(*buffer, value...)
		return
	}

	escapedQuote := "&#34;"
	if quote == '\'' {
		escapedQuote = "&#39;"
	}

	last := 0
	for index := range len(value) {
		switch value[index] {
		case quote:
			*buffer = append(*buffer, value[last:index]...)
			*buffer = append(*buffer, escapedQuote...)
			last = index + 1
		case '<':
			*buffer = append(*buffer, value[last:index]...)
			*buffer = append(*buffer, "&lt;"...)
			last = index + 1
		}
	}
	*buffer = append(*buffer, value[last:]...)
}

// rewriteAttributeValue rewrites identifier definitions, fragment href references, and
// CSS url(#id) references inside one attribute value.
//
// Takes name (string) which names the element or attribute to match.
// Takes value (string) which contains the attribute text.
// Takes renameMap (map[string]string) which maps original identifiers to namespaced
// identifiers.
//
// Returns string which contains the rewritten attribute value.
func rewriteAttributeValue(name string, value string, renameMap map[string]string) string {
	if name == attributeNameID {
		if renamed, ok := renameMap[value]; ok {
			return renamed
		}
		return value
	}
	if isHrefAttribute(name) {
		return rewriteFragmentRef(value, renameMap)
	}
	return rewriteURLRefs(value, renameMap)
}

// isHrefAttribute reports whether name is href, xlink:href, or another *:href attribute.
//
// Takes name (string) which names the element or attribute to match.
//
// Returns bool which reports whether the attribute names an href.
func isHrefAttribute(name string) bool {
	return name == attributeNameHref || name == attributeNameXlinkHref || strings.HasSuffix(name, ":"+attributeNameHref)
}

// rewriteFragmentRef rewrites a local #id fragment reference when id is in renameMap.
//
// Takes value (string) which contains the attribute text.
// Takes renameMap (map[string]string) which maps original identifiers to namespaced
// identifiers.
//
// Returns string which contains the rewritten reference or the original text if unmapped.
func rewriteFragmentRef(value string, renameMap map[string]string) string {
	if len(value) < 2 || value[0] != '#' {
		return value
	}
	if renamed, ok := renameMap[value[1:]]; ok {
		return "#" + renamed
	}
	return value
}

// rewriteURLRefs rewrites every local url(#id) reference in value while preserving
// surrounding text such as fallback paint colours.
//
// Takes value (string) which contains the attribute text.
// Takes renameMap (map[string]string) which maps original identifiers to namespaced
// identifiers.
//
// Returns string which contains the text with mapped local references replaced.
func rewriteURLRefs(value string, renameMap map[string]string) string {
	if indexFoldURLPrefix(value) < 0 {
		return value
	}

	var builder strings.Builder
	builder.Grow(len(value) + rewrittenURLSpareBytes)

	rest := value
	for {
		start := indexFoldURLPrefix(rest)
		if start < 0 {
			builder.WriteString(rest)
			break
		}
		builder.WriteString(rest[:start])
		rest = rest[start:]

		segmentBody, after, found := strings.Cut(rest, ")")
		if !found {
			builder.WriteString(rest)
			break
		}

		writeRewrittenURL(&builder, segmentBody, renameMap)
		rest = after
	}

	return builder.String()
}

// indexFoldURLPrefix returns the first byte offset of a case-insensitive ASCII "url("
// prefix in text, or -1 when none is present.
//
// Takes text (string) which contains the text to search.
//
// Returns int which marks the first matching prefix or is -1 if absent.
func indexFoldURLPrefix(text string) int {
	limit := len(text) - len(urlReferencePrefix)
	for index := 0; index <= limit; index++ {
		first := text[index]
		if first != 'u' && first != 'U' {
			continue
		}
		second := text[index+1]
		if second != 'r' && second != 'R' {
			continue
		}
		third := text[index+2]
		if third != 'l' && third != 'L' {
			continue
		}
		if text[index+len(urlReferencePrefix)-1] == '(' {
			return index
		}
	}
	return -1
}

// writeRewrittenURL writes a single url(...) segment to builder, rewriting it when it
// points to a namespaced local fragment identifier.
//
// Takes builder (*strings.Builder) which receives the rewritten or original segment.
// Takes segmentBody (string) which contains the URL expression without its closing ')'.
// Takes renameMap (map[string]string) which maps original identifiers to namespaced
// identifiers.
func writeRewrittenURL(builder *strings.Builder, segmentBody string, renameMap map[string]string) {
	inner := segmentBody[len(urlReferencePrefix):]
	trimmed := strings.TrimSpace(inner)

	var quote byte
	if len(trimmed) > 0 && (trimmed[0] == '\'' || trimmed[0] == '"') {
		quote = trimmed[0]
		trimmed = trimmed[1:]
		if len(trimmed) > 0 && trimmed[len(trimmed)-1] == quote {
			trimmed = trimmed[:len(trimmed)-1]
		}
	}

	if !strings.HasPrefix(trimmed, "#") {
		builder.WriteString(segmentBody)
		builder.WriteByte(')')
		return
	}

	renamed, ok := renameMap[trimmed[1:]]
	if !ok {
		builder.WriteString(segmentBody)
		builder.WriteByte(')')
		return
	}

	builder.WriteString(urlReferencePrefix)
	if quote != 0 {
		builder.WriteByte(quote)
	}
	builder.WriteByte('#')
	builder.WriteString(renamed)
	if quote != 0 {
		builder.WriteByte(quote)
	}
	builder.WriteByte(')')
}

// tokeniseSVG splits inner SVG content into an ordered token stream bounded by maxTokens.
//
// Takes content (string) which contains the markup to scan.
// Takes maxTokens (int) which limits the number of tokens.
//
// Returns []svgToken which contains the tokens in source order.
// Returns bool which reports whether tokenisation succeeded within the limit.
func tokeniseSVG(content string, maxTokens int) ([]svgToken, bool) {
	tokeniser := svgTokeniser{
		tokens:     nil,
		usedTokens: 0,
		maxTokens:  maxTokens,
	}
	position := 0

	for position < len(content) {
		if content[position] != '<' {
			if !tokeniser.chargeTokens(1) {
				return nil, false
			}
			text, consumed := tokeniseText(content, position)
			tokeniser.tokens = append(tokeniser.tokens, text)
			position += consumed
			continue
		}

		consumed, success := tokeniser.appendMarkup(content, position)
		if !success {
			return nil, false
		}
		position += consumed
	}

	return tokeniser.tokens, true
}

// tokeniseText captures literal character data from position up to the next '<' byte.
//
// Takes content (string) which contains the markup to scan.
// Takes position (int) which sets the starting byte offset.
//
// Returns svgToken which contains the text token.
// Returns int which counts the bytes consumed.
func tokeniseText(content string, position int) (svgToken, int) {
	next := strings.IndexByte(content[position:], '<')
	if next < 0 {
		return svgToken{
			raw:        content[position:],
			name:       "",
			attributes: nil,
			kind:       tokenText,
			selfClose:  false,
		}, len(content) - position
	}
	return svgToken{
		raw:        content[position : position+next],
		name:       "",
		attributes: nil,
		kind:       tokenText,
		selfClose:  false,
	}, next
}

// parseTagAttributes parses inner start-tag attributes while preserving quote characters.
//
// Takes body (string) which contains the attribute text.
// Takes maxAttributes (int) which caps the number of attributes parsed.
//
// Returns []svgTagAttribute which contains the parsed attributes.
// Returns bool which is false for an invalid name or too many attributes.
func parseTagAttributes(body string, maxAttributes int) ([]svgTagAttribute, bool) {
	var attributes []svgTagAttribute
	position := 0
	for position < len(body) {
		attribute, newPosition, found, ok := parseOneTagAttribute(body, position)
		if !ok {
			return nil, false
		}
		position = newPosition
		if found && attribute.name != "" {
			if len(attributes) >= maxAttributes {
				return nil, false
			}
			attributes = append(attributes, attribute)
		}
	}
	return attributes, true
}

// parseOneTagAttribute parses a single inner start-tag attribute starting at position.
//
// Takes body (string) which contains the attribute text.
// Takes position (int) which sets the starting byte offset.
//
// Returns svgTagAttribute which contains the parsed attribute when present.
// Returns int which marks the next scan position.
// Returns bool which reports whether an attribute was found.
// Returns bool which reports whether the attribute name was valid.
func parseOneTagAttribute(body string, position int) (attribute svgTagAttribute, newPosition int, found bool, ok bool) {
	position = skipWhitespaceASCII(body, position)
	if position >= len(body) {
		return svgTagAttribute{}, position, false, true
	}

	name, afterName, valid := parseAttrName(body, position)
	if !valid {
		return svgTagAttribute{}, afterName, false, false
	}
	if name == "" {
		return svgTagAttribute{}, position + 1, false, true
	}

	position = skipWhitespaceASCII(body, afterName)
	if position >= len(body) || body[position] != '=' {
		return svgTagAttribute{name: name, value: "", quote: 0, hasValue: false}, position, true, true
	}

	position = skipWhitespaceASCII(body, position+1)
	if position >= len(body) {
		return svgTagAttribute{}, position, false, true
	}

	value, quote, after := parseTagAttributeValue(body, position)
	return svgTagAttribute{name: name, value: value, quote: quote, hasValue: true}, after, true, true
}

// parseTagAttributeValue reads a quoted or unquoted inner attribute value and quote byte.
//
// Takes body (string) which contains the attribute text.
// Takes position (int) which sets the starting byte offset.
//
// Returns string which contains the attribute text.
// Returns byte which specifies the output quote delimiter.
// Returns int which marks the next scan position.
func parseTagAttributeValue(body string, position int) (value string, quote byte, newPosition int) {
	quote = body[position]
	if quote == '"' || quote == '\'' {
		valueStart := position + 1
		valueEnd := valueStart
		for valueEnd < len(body) && body[valueEnd] != quote {
			valueEnd++
		}
		newPosition = valueEnd
		if newPosition < len(body) {
			newPosition++
		}
		return body[valueStart:valueEnd], quote, newPosition
	}

	valueStart := position
	for position < len(body) && !isWhitespaceASCII(body[position]) && body[position] != '>' {
		position++
	}
	return body[valueStart:position], '"', position
}

// getBuffer borrows an empty byte buffer.
//
// Returns *[]byte which is ready for appending.
func getBuffer() *[]byte {
	if buffer, ok := bufferPool.Get().(*[]byte); ok {
		*buffer = (*buffer)[:0]
		return buffer
	}
	buffer := make([]byte, 0, defaultPooledBufferCapacity)
	return &buffer
}

// putBuffer recycles buffers within the retention limit after clearing their used bytes.
// Callers must release any aliases before returning a buffer to the pool.
//
// Takes buffer (*[]byte) which is the buffer to release.
func putBuffer(buffer *[]byte) {
	if buffer == nil || cap(*buffer) > maxPooledBuilderCapacity {
		return
	}
	clear(*buffer)
	*buffer = (*buffer)[:0]
	bufferPool.Put(buffer)
}
