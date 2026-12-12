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
	"errors"
	"fmt"
	"html"
	"strings"
)

const (
	// DefaultMaxInputBytes caps raw SVG byte input at 1 MiB.
	DefaultMaxInputBytes = 1 << 20

	// DefaultMaxTokens caps the number of XML tokens scanned per SVG asset.
	DefaultMaxTokens = 100000

	// DefaultMaxNestingDepth caps the element nesting depth inside an SVG asset.
	DefaultMaxNestingDepth = 256

	// DefaultMaxIDs caps the number of distinct element identifiers namespaced per SVG.
	DefaultMaxIDs = 20000

	// tagNameSVG is the root element name of an SVG document.
	tagNameSVG = "svg"

	// tagNameStyle is the SVG inline stylesheet element.
	tagNameStyle = "style"

	// tagNameScript is the SVG inline script element.
	tagNameScript = "script"

	// attributeNameViewBox is the case-sensitive SVG viewBox attribute name.
	attributeNameViewBox = "viewBox"

	// attributeNameWidth is the SVG width attribute name.
	attributeNameWidth = "width"

	// attributeNameHeight is the SVG height attribute name.
	attributeNameHeight = "height"

	// utf8BOM is the optional three-byte UTF-8 byte order mark at the start of an SVG file.
	utf8BOM = "\xef\xbb\xbf"

	// rootAttributeInitialCapacity is the initial slice capacity for root attribute parsing.
	rootAttributeInitialCapacity = 8

	// closeTagPrefix is the two-byte opening delimiter of an XML closing tag.
	closeTagPrefix = "</"

	// commentOpen is the opening delimiter of an XML comment.
	commentOpen = "<!--"

	// commentClose is the closing delimiter of an XML comment.
	commentClose = "-->"

	// cdataOpen is the opening delimiter of an XML CDATA section.
	cdataOpen = "<![CDATA["

	// cdataClose is the closing delimiter of an XML CDATA section.
	cdataClose = "]]>"

	// processingInstructionOpen is the opening delimiter of an XML processing instruction.
	processingInstructionOpen = "<?"

	// processingInstructionClose is the closing delimiter of an XML processing instruction.
	processingInstructionClose = "?>"

	// rawElementTokenCount is the number of tokens emitted for a <style> or <script> block.
	rawElementTokenCount = 3

	// unboundedRootAttributes disables the attribute count limit in ParseRootAttributes.
	unboundedRootAttributes = -1
)

var (
	// ErrInputTooLarge reports that raw SVG bytes exceed the configured byte limit.
	ErrInputTooLarge = errors.New("svg input exceeds maximum byte limit")

	// ErrTooManyTokens reports that an SVG asset exceeds the configured token limit.
	ErrTooManyTokens = errors.New("svg exceeds maximum token limit")

	// ErrNestingTooDeep reports that an SVG asset exceeds the configured nesting depth.
	ErrNestingTooDeep = errors.New("svg exceeds maximum nesting depth")

	// ErrTooManyIDs reports that an SVG asset exceeds the configured identifier limit.
	ErrTooManyIDs = errors.New("svg exceeds maximum identifier limit")

	// ErrMalformedSVG reports that the input does not contain well-formed SVG markup.
	ErrMalformedSVG = errors.New("svg markup is malformed")

	// verbatimMarkers pairs opening and closing delimiters of verbatim XML constructs.
	verbatimMarkers = [][2]string{
		{commentOpen, commentClose},
		{cdataOpen, cdataClose},
		{processingInstructionOpen, processingInstructionClose},
	}
)

// Attr holds an SVG element attribute name and value pair.
type Attr struct {
	// Name is the attribute name with its original case preserved.
	Name string

	// Value is the attribute value with entity references decoded. Writers escape it exactly
	// once, through ast_domain.AppendHTMLEscaped.
	Value string
}

// ParsedSVG holds the extracted root attributes, inner markup, and root dimensions of a
// parsed SVG document.
type ParsedSVG struct {
	// InnerHTML holds the raw markup between the root <svg> opening and closing tags.
	InnerHTML string

	// ViewBox holds the root viewBox attribute value, or empty when absent.
	ViewBox string

	// Width holds the root width attribute value, or empty when absent.
	Width string

	// Height holds the root height attribute value, or empty when absent.
	Height string

	// RootAttributes holds the root <svg> attributes in source order.
	RootAttributes []Attr
}

// ParseOption configures bounded limits for Parse and BuildSymbolAndDefs.
type ParseOption func(*parseConfig)

// parseConfig holds active parsing and transform limits.
type parseConfig struct {
	// maxBytes caps the input size in bytes.
	maxBytes int

	// maxTokens caps the number of markup tokens scanned.
	maxTokens int

	// maxDepth caps element nesting depth inside the root <svg>.
	maxDepth int

	// maxIDs caps distinct element identifiers rewritten during symbol building.
	maxIDs int
}

// innerScanState holds counters and the open-element stack while scanning an SVG body.
type innerScanState struct {
	// stack holds open inner element names, innermost last.
	stack []string

	// tokenCount counts root and inner tokens seen so far.
	tokenCount int

	// config holds the active token and depth limits.
	config parseConfig
}

// scanInner finds the byte offset of the root </svg> closing tag while enforcing token,
// depth, and well-formedness limits across all inner markup.
//
// Takes source (string) which contains the SVG source text.
// Takes bodyStart (int) which marks the first byte after the opening tag.
//
// Returns int which marks the root closing tag or is -1 on failure.
// Returns error which reports malformed markup or a resource limit violation.
func (state *innerScanState) scanInner(source string, bodyStart int) (int, error) {
	position := bodyStart
	for position < len(source) {
		if source[position] != '<' {
			next, err := state.consumeText(source, position)
			if err != nil {
				return -1, err
			}
			position = next
			continue
		}

		next, closePosition, done, err := state.consumeMarkup(source, position)
		if err != nil {
			return -1, err
		}
		if done {
			return closePosition, nil
		}
		position = next
	}

	return -1, fmt.Errorf("%w: missing closing </svg> tag", ErrMalformedSVG)
}

// consumeText advances past character data up to the next '<' byte.
//
// Takes source (string) which contains the SVG source text.
// Takes position (int) which sets the starting byte offset.
//
// Returns int which marks the next tag or the end of the source.
// Returns error which reports a token limit violation.
func (state *innerScanState) consumeText(source string, position int) (int, error) {
	state.tokenCount++
	if state.tokenCount > state.config.maxTokens {
		return 0, fmt.Errorf("%w: exceeded %d tokens", ErrTooManyTokens, state.config.maxTokens)
	}
	next := strings.IndexByte(source[position:], '<')
	if next < 0 {
		return len(source), nil
	}
	return position + next, nil
}

// consumeMarkup validates one markup construct starting at position. When the root </svg>
// tag is reached, done is true and closePosition is its starting offset.
//
// Takes source (string) which contains the SVG source text.
// Takes position (int) which sets the starting byte offset.
//
// Returns int which marks the next unread byte.
// Returns int which marks the root closing tag or is -1.
// Returns bool which reports whether the root closed.
// Returns error which reports invalid markup or a resource limit violation.
func (state *innerScanState) consumeMarkup(source string, position int) (next int, closePosition int, done bool, err error) {
	remaining := source[position:]

	for _, marker := range verbatimMarkers {
		if !strings.HasPrefix(remaining, marker[0]) {
			continue
		}
		_, used, found := sliceUntil(source, position, marker[0], marker[1])
		if !found {
			return 0, -1, false, fmt.Errorf("%w: unterminated %s construct", ErrMalformedSVG, marker[0])
		}
		if err := state.addTokens(1); err != nil {
			return 0, -1, false, err
		}
		return position + used, -1, false, nil
	}

	if strings.HasPrefix(remaining, closeTagPrefix) {
		return state.consumeEndTag(source, position)
	}

	if strings.HasPrefix(remaining, "<!") {
		end, ok := indexDeclarationEnd(source, position)
		if !ok {
			return 0, -1, false, fmt.Errorf("%w: unterminated declaration", ErrMalformedSVG)
		}
		if err := state.addTokens(1); err != nil {
			return 0, -1, false, err
		}
		return end + 1, -1, false, nil
	}

	nextPosition, err := state.consumeStartTag(source, position)
	return nextPosition, -1, false, err
}

// consumeEndTag validates an XML end tag and detects the matching root </svg> tag.
//
// Takes source (string) which contains the SVG source text.
// Takes position (int) which sets the starting byte offset.
//
// Returns int which marks the next unread byte.
// Returns int which marks the root closing tag or is -1.
// Returns bool which reports whether the root closed.
// Returns error which reports an invalid closing tag or a token limit violation.
func (state *innerScanState) consumeEndTag(source string, position int) (next int, closePosition int, done bool, err error) {
	endOffset := strings.IndexByte(source[position:], '>')
	if endOffset < 0 {
		return 0, -1, false, fmt.Errorf("%w: unterminated closing tag", ErrMalformedSVG)
	}
	name := strings.TrimSpace(source[position+len(closeTagPrefix) : position+endOffset])
	if name == "" {
		return 0, -1, false, fmt.Errorf("%w: empty closing tag", ErrMalformedSVG)
	}
	if err := state.addTokens(1); err != nil {
		return 0, -1, false, err
	}

	if len(state.stack) == 0 {
		if strings.EqualFold(name, tagNameSVG) {
			return position + endOffset + 1, position, true, nil
		}
		return 0, -1, false, fmt.Errorf("%w: unexpected closing tag </%s>", ErrMalformedSVG, name)
	}

	top := state.stack[len(state.stack)-1]
	if top != name {
		return 0, -1, false, fmt.Errorf("%w: mismatched closing tag </%s> for <%s>", ErrMalformedSVG, name, top)
	}
	state.stack = state.stack[:len(state.stack)-1]
	return position + endOffset + 1, -1, false, nil
}

// consumeStartTag validates an inner start tag, checking depth, raw-text elements, and
// token budgets.
//
// Takes source (string) which contains the SVG source text.
// Takes position (int) which sets the starting byte offset.
//
// Returns int which marks the next unread byte.
// Returns error which reports malformed markup or a resource limit violation.
func (state *innerScanState) consumeStartTag(source string, position int) (int, error) {
	tagEnd := indexTagEnd(source, position)
	if tagEnd < 0 {
		return 0, fmt.Errorf("%w: unterminated start tag", ErrMalformedSVG)
	}

	inner := source[position+1 : tagEnd]
	selfClose := false
	if strings.HasSuffix(inner, "/") {
		selfClose = true
		inner = inner[:len(inner)-1]
	}

	name, _ := splitTagName(inner)
	if name == "" {
		return 0, fmt.Errorf("%w: empty start tag name", ErrMalformedSVG)
	}

	if len(state.stack)+1 > state.config.maxDepth {
		return 0, fmt.Errorf("%w: exceeded depth %d", ErrNestingTooDeep, state.config.maxDepth)
	}

	bodyStart := tagEnd + 1
	if !selfClose && (name == tagNameStyle || name == tagNameScript) {
		return state.consumeRawTextElement(source, bodyStart, name)
	}

	if err := state.addTokens(1); err != nil {
		return 0, err
	}
	if !selfClose {
		state.stack = append(state.stack, name)
	}
	return bodyStart, nil
}

// consumeRawTextElement skips the raw body and matching end tag of a <style> or <script>.
//
// Takes source (string) which contains the SVG source text.
// Takes bodyStart (int) which marks the first byte after the opening tag.
// Takes name (string) which names the element or attribute to match.
//
// Returns int which marks the byte after the closing tag.
// Returns error which reports malformed markup or a token limit violation.
func (state *innerScanState) consumeRawTextElement(source string, bodyStart int, name string) (int, error) {
	closeStart := indexCloseTag(source, bodyStart, name)
	if closeStart < 0 {
		return 0, fmt.Errorf("%w: unterminated <%s> element", ErrMalformedSVG, name)
	}
	closeEnd := strings.IndexByte(source[closeStart:], '>')
	if closeEnd < 0 {
		return 0, fmt.Errorf("%w: unterminated </%s> tag", ErrMalformedSVG, name)
	}
	if err := state.addTokens(rawElementTokenCount); err != nil {
		return 0, err
	}
	return closeStart + closeEnd + 1, nil
}

// addTokens increments the scanned token count and returns ErrTooManyTokens past limit.
//
// Takes count (int) which specifies how many tokens to charge.
//
// Returns error which wraps ErrTooManyTokens when the total exceeds the limit.
func (state *innerScanState) addTokens(count int) error {
	state.tokenCount += count
	if state.tokenCount > state.config.maxTokens {
		return fmt.Errorf("%w: exceeded %d tokens", ErrTooManyTokens, state.config.maxTokens)
	}
	return nil
}

// WithMaxInputBytes configures the maximum SVG size in bytes.
//
// Takes limit (int) which overrides the current limit when positive.
//
// Returns ParseOption which sets the input size limit.
func WithMaxInputBytes(limit int) ParseOption {
	return func(config *parseConfig) {
		if limit > 0 {
			config.maxBytes = limit
		}
	}
}

// WithMaxTokens configures the token limit per SVG asset.
//
// Takes limit (int) which overrides the current limit when positive.
//
// Returns ParseOption which sets the token limit.
func WithMaxTokens(limit int) ParseOption {
	return func(config *parseConfig) {
		if limit > 0 {
			config.maxTokens = limit
		}
	}
}

// WithMaxNestingDepth configures the nesting limit inside the root element.
//
// Takes limit (int) which overrides the current limit when positive.
//
// Returns ParseOption which sets the nesting limit.
func WithMaxNestingDepth(limit int) ParseOption {
	return func(config *parseConfig) {
		if limit > 0 {
			config.maxDepth = limit
		}
	}
}

// WithMaxIDs configures the maximum number of distinct identifiers per symbol.
//
// Takes limit (int) which overrides the current limit when positive.
//
// Returns ParseOption which sets the identifier limit.
func WithMaxIDs(limit int) ParseOption {
	return func(config *parseConfig) {
		if limit > 0 {
			config.maxIDs = limit
		}
	}
}

// Parse validates and parses raw SVG bytes into root attributes, inner markup, and root
// dimension metadata. It enforces bounded byte, token, and nesting depth limits and
// performs no filesystem I/O.
//
// Takes raw ([]byte) which contains the input bytes.
// Takes options (...ParseOption) which override the default resource limits in order.
//
// Returns *ParsedSVG which contains the parsed asset on success.
// Returns error which reports malformed markup or a resource limit violation.
func Parse(raw []byte, options ...ParseOption) (*ParsedSVG, error) {
	config := buildParseConfig(options)
	if len(raw) > config.maxBytes {
		return nil, fmt.Errorf("%w: %d bytes exceeds limit of %d", ErrInputTooLarge, len(raw), config.maxBytes)
	}

	source := strings.TrimPrefix(string(raw), utf8BOM)
	openStart, prologTokens, err := locateRootSVG(source, config.maxTokens)
	if err != nil {
		return nil, err
	}

	tagEnd := indexTagEnd(source, openStart)
	if tagEnd < 0 {
		return nil, fmt.Errorf("%w: unterminated root <svg> tag", ErrMalformedSVG)
	}

	tagContentStart := openStart + 1 + len(tagNameSVG)
	selfClose := tagEnd > tagContentStart && source[tagEnd-1] == '/'
	tagContentEnd := tagEnd
	if selfClose {
		tagContentEnd--
	}

	remainingRootTokens := config.maxTokens - prologTokens - 1
	if remainingRootTokens < 0 {
		return nil, fmt.Errorf("%w: root attributes exceed %d tokens", ErrTooManyTokens, config.maxTokens)
	}
	rootAttributes, err := parseRootAttributesStrict(source[tagContentStart:tagContentEnd], remainingRootTokens)
	if err != nil {
		return nil, err
	}
	tokenCount := prologTokens + 1 + len(rootAttributes)

	innerHTML := ""
	if !selfClose {
		scanner := innerScanState{
			stack:      nil,
			tokenCount: tokenCount,
			config:     config,
		}
		closePosition, scanErr := scanner.scanInner(source, tagEnd+1)
		if scanErr != nil {
			return nil, scanErr
		}
		innerHTML = source[tagEnd+1 : closePosition]
	}

	viewBox, width, height := extractRootDimensions(rootAttributes)
	return &ParsedSVG{
		InnerHTML:      innerHTML,
		ViewBox:        viewBox,
		Width:          width,
		Height:         height,
		RootAttributes: rootAttributes,
	}, nil
}

// ParseRootAttributes parses raw SVG opening-tag attribute text while preserving exact
// attribute name casing (such as viewBox and strokeWidth). It returns nil for empty or
// whitespace-only input.
//
// Takes tagContent (string) which contains the root attribute text.
//
// Returns []Attr which contains the attributes read before scanning stopped.
func ParseRootAttributes(tagContent string) []Attr {
	attributes, _ := parseRootAttributes(tagContent, false, unboundedRootAttributes)
	return attributes
}

// parseRootAttributesStrict parses root opening-tag attributes, rejects invalid XML
// attribute names with ErrMalformedSVG, and aborts with ErrTooManyTokens if more than
// maxAttributes are found.
//
// Takes tagContent (string) which contains the root attribute text.
// Takes maxAttributes (int) which caps the number of attributes parsed when non-negative.
//
// Returns []Attr which contains the root attributes on success.
// Returns error which reports an invalid attribute name or a token limit violation.
func parseRootAttributesStrict(tagContent string, maxAttributes int) ([]Attr, error) {
	return parseRootAttributes(tagContent, true, maxAttributes)
}

// parseRootAttributes reads root attributes until an invalid name, the attribute limit,
// or the end of the tag.
//
// Takes tagContent (string) which contains the root attribute text.
// Takes strict (bool) which rejects invalid attribute names when true.
// Takes maxAttributes (int) which caps the number of attributes parsed when non-negative.
//
// Returns []Attr which holds the parsed attributes or is nil on error.
// Returns error which reports an invalid name in strict mode or a token limit violation.
func parseRootAttributes(tagContent string, strict bool, maxAttributes int) ([]Attr, error) {
	if !hasNonWhitespaceASCII(tagContent) {
		return nil, nil
	}

	attributes := make([]Attr, 0, rootAttributeCapacity(maxAttributes))
	position := 0
	for position < len(tagContent) {
		attribute, nextPosition, found, err := parseSingleRootAttribute(tagContent, position)
		if err != nil {
			if strict {
				return nil, err
			}
			break
		}
		if !found {
			break
		}
		position = nextPosition
		if attribute.Name == "" {
			continue
		}
		if maxAttributes >= 0 && len(attributes) >= maxAttributes {
			return nil, fmt.Errorf("%w: root attributes exceed %d tokens", ErrTooManyTokens, maxAttributes)
		}
		attributes = append(attributes, attribute)
	}

	if len(attributes) == 0 {
		return nil, nil
	}
	return attributes, nil
}

// rootAttributeCapacity caps the initial allocation at the root attribute limit.
//
// Takes maxAttributes (int) which sets the limit when non-negative.
//
// Returns int which is the initial slice capacity.
func rootAttributeCapacity(maxAttributes int) int {
	if maxAttributes >= 0 && maxAttributes < rootAttributeInitialCapacity {
		return maxAttributes
	}
	return rootAttributeInitialCapacity
}

// buildParseConfig constructs a parseConfig with default limits and applies options.
//
// Takes options ([]ParseOption) which override the default resource limits in order.
//
// Returns parseConfig which contains the effective limits.
func buildParseConfig(options []ParseOption) parseConfig {
	config := parseConfig{
		maxBytes:  DefaultMaxInputBytes,
		maxTokens: DefaultMaxTokens,
		maxDepth:  DefaultMaxNestingDepth,
		maxIDs:    DefaultMaxIDs,
	}
	for _, option := range options {
		if option != nil {
			option(&config)
		}
	}
	return config
}

// locateRootSVG skips leading whitespace, XML processing instructions, comments, and
// doctype declarations to find the starting offset of the root <svg> opening tag while
// charging each prolog construct against maxTokens.
//
// Takes source (string) which contains the SVG source text.
// Takes maxTokens (int) which limits the number of tokens.
//
// Returns int which marks the root tag or is -1 on failure.
// Returns int which counts the prolog tokens.
// Returns error which reports an invalid prolog, missing root or token limit violation.
func locateRootSVG(source string, maxTokens int) (openStart int, prologTokens int, err error) {
	position := 0
	for position < len(source) {
		position = skipWhitespaceASCII(source, position)
		if position >= len(source) {
			break
		}
		if source[position] != '<' {
			return -1, 0, fmt.Errorf("%w: unexpected text before <svg>", ErrMalformedSVG)
		}

		nextPosition, foundSVG, prologErr := inspectPrologMarkup(source, position)
		if prologErr != nil {
			return -1, 0, prologErr
		}
		if foundSVG {
			return position, prologTokens, nil
		}
		prologTokens++
		if prologTokens > maxTokens {
			return -1, 0, fmt.Errorf("%w: prolog exceeds %d tokens", ErrTooManyTokens, maxTokens)
		}
		position = nextPosition
	}
	return -1, 0, fmt.Errorf("%w: missing root <svg> element", ErrMalformedSVG)
}

// inspectPrologMarkup checks whether source at position is the root <svg> tag or a valid
// XML prolog construct (comment, processing instruction, or doctype).
//
// Takes source (string) which contains the SVG source text.
// Takes position (int) which sets the starting byte offset.
//
// Returns int which marks the root tag or the byte after the prolog construct.
// Returns bool which reports whether the root tag starts here.
// Returns error which reports an unexpected or unterminated construct.
func inspectPrologMarkup(source string, position int) (nextPosition int, foundSVG bool, err error) {
	remaining := source[position:]

	if strings.HasPrefix(remaining, processingInstructionOpen) {
		_, used, found := sliceUntil(source, position, processingInstructionOpen, processingInstructionClose)
		if !found {
			return 0, false, fmt.Errorf("%w: unterminated processing instruction", ErrMalformedSVG)
		}
		return position + used, false, nil
	}

	if strings.HasPrefix(remaining, commentOpen) {
		_, used, found := sliceUntil(source, position, commentOpen, commentClose)
		if !found {
			return 0, false, fmt.Errorf("%w: unterminated comment before <svg>", ErrMalformedSVG)
		}
		return position + used, false, nil
	}

	if strings.HasPrefix(remaining, "<!") {
		end, ok := indexDeclarationEnd(source, position)
		if !ok {
			return 0, false, fmt.Errorf("%w: unterminated declaration before <svg>", ErrMalformedSVG)
		}
		return end + 1, false, nil
	}

	if isRootSVGStart(remaining) {
		return position, true, nil
	}

	return 0, false, fmt.Errorf("%w: expected root <svg> element", ErrMalformedSVG)
}

// isRootSVGStart reports whether remaining begins with an <svg opening tag (ignoring
// case) followed by whitespace, '>', or '/'.
//
// Takes remaining (string) which starts at the candidate root tag.
//
// Returns bool which reports whether a root tag starts here.
func isRootSVGStart(remaining string) bool {
	prefixLength := 1 + len(tagNameSVG)
	if len(remaining) <= prefixLength || remaining[0] != '<' {
		return false
	}
	if !strings.EqualFold(remaining[1:prefixLength], tagNameSVG) {
		return false
	}
	boundary := remaining[prefixLength]
	return isWhitespaceASCII(boundary) || boundary == '>' || boundary == '/'
}

// indexDeclarationEnd finds the closing '>' of an XML declaration such as <!DOCTYPE ...>,
// skipping quoted strings and optional [...] internal subsets.
//
// Takes source (string) which contains the SVG source text.
// Takes position (int) which sets the starting byte offset.
//
// Returns int which marks the closing delimiter or is -1 if absent.
// Returns bool which reports whether the declaration closed.
func indexDeclarationEnd(source string, position int) (int, bool) {
	index := position + 2
	bracketDepth := 0
	for index < len(source) {
		character := source[index]
		if character == '"' || character == '\'' {
			nextIndex, ok := skipQuoted(source, index, character)
			if !ok {
				return -1, false
			}
			index = nextIndex
			continue
		}
		switch character {
		case '[':
			bracketDepth++
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
		case '>':
			if bracketDepth == 0 {
				return index, true
			}
		}
		index++
	}
	return -1, false
}

// skipQuoted advances past a quoted literal starting at position (the opening quote).
//
// Takes source (string) which contains the SVG source text.
// Takes position (int) which sets the starting byte offset.
// Takes quote (byte) which specifies the quote delimiter.
//
// Returns int which marks the byte after the closing quote.
// Returns bool which reports whether the quote closed.
func skipQuoted(source string, position int, quote byte) (int, bool) {
	index := position + 1
	for index < len(source) && source[index] != quote {
		index++
	}
	if index >= len(source) {
		return 0, false
	}
	return index + 1, true
}

// extractRootDimensions finds the first nonempty viewBox, width and height values.
//
// Takes attributes ([]Attr) which contains the root attributes in source order.
//
// Returns string which contains the viewBox attribute.
// Returns string which contains the width attribute.
// Returns string which contains the height attribute.
func extractRootDimensions(attributes []Attr) (viewBox string, width string, height string) {
	for _, attribute := range attributes {
		switch attribute.Name {
		case attributeNameViewBox:
			if viewBox == "" {
				viewBox = attribute.Value
			}
		case attributeNameWidth:
			if width == "" {
				width = attribute.Value
			}
		case attributeNameHeight:
			if height == "" {
				height = attribute.Value
			}
		}
	}
	return viewBox, width, height
}

// extractAttrValue returns the first attribute value with the exact name in attributes.
//
// Takes attributes ([]Attr) which contains the root attributes in source order.
// Takes name (string) which names the element or attribute to match.
//
// Returns string which contains the first matching value or is empty if absent.
func extractAttrValue(attributes []Attr, name string) string {
	for _, attribute := range attributes {
		if attribute.Name == name {
			return attribute.Value
		}
	}
	return ""
}

// hasNonWhitespaceASCII reports whether a byte falls outside ASCII whitespace.
//
// Takes s (string) which contains the bytes to inspect.
//
// Returns bool which reports whether any byte falls outside ASCII whitespace.
func hasNonWhitespaceASCII(s string) bool {
	for index := range len(s) {
		if !isWhitespaceASCII(s[index]) {
			return true
		}
	}
	return false
}

// parseSingleRootAttribute parses one attribute from raw opening-tag content.
//
// Takes source (string) which contains the SVG source text.
// Takes position (int) which sets the starting byte offset.
//
// Returns Attr which contains the parsed attribute when present.
// Returns int which marks the next scan position.
// Returns bool which reports whether scanning advanced over an attribute or separator.
// Returns error which reports an invalid attribute name.
func parseSingleRootAttribute(source string, position int) (attribute Attr, newPosition int, found bool, err error) {
	position = skipWhitespaceASCII(source, position)
	if position >= len(source) {
		return Attr{}, position, false, nil
	}

	name, position, valid := parseAttrName(source, position)
	if !valid {
		return Attr{}, position, false, fmt.Errorf("%w: invalid attribute name", ErrMalformedSVG)
	}
	if name == "" {
		return Attr{}, position + 1, true, nil
	}

	position = skipWhitespaceASCII(source, position)
	if position >= len(source) || source[position] != '=' {
		return Attr{Name: name, Value: ""}, position, true, nil
	}
	position = skipWhitespaceASCII(source, position+1)
	if position >= len(source) {
		return Attr{}, position, false, nil
	}

	value, position := parseRootAttrValue(source, position)
	return Attr{Name: name, Value: value}, position, true, nil
}

// parseRootAttrValue reads a quoted or unquoted attribute value starting at position and
// decodes XML/HTML character entities so downstream emitters can escape it safely once.
//
// Takes source (string) which contains the SVG source text.
// Takes position (int) which sets the starting byte offset.
//
// Returns string which contains the decoded attribute value.
// Returns int which marks the next scan position.
func parseRootAttrValue(source string, position int) (string, int) {
	quote := source[position]
	if quote == '"' || quote == '\'' {
		valueStart := position + 1
		valueEnd := valueStart
		for valueEnd < len(source) && source[valueEnd] != quote {
			valueEnd++
		}
		nextPosition := valueEnd
		if nextPosition < len(source) {
			nextPosition++
		}
		return decodeRootAttrEntities(source[valueStart:valueEnd]), nextPosition
	}

	valueStart := position
	for position < len(source) && !isWhitespaceASCII(source[position]) && source[position] != '>' {
		position++
	}
	return decodeRootAttrEntities(source[valueStart:position]), position
}

// decodeRootAttrEntities decodes XML/HTML character entities in a root attribute value,
// avoiding allocations when no ampersand is present.
//
// Takes raw (string) which contains the encoded attribute text.
//
// Returns string which contains the decoded text.
func decodeRootAttrEntities(raw string) string {
	if strings.IndexByte(raw, '&') < 0 {
		return raw
	}
	return html.UnescapeString(raw)
}

// isWhitespaceASCII reports whether c is an ASCII space, tab, newline, or carriage
// return.
//
// Takes c (byte) which is the byte to classify.
//
// Returns bool which reports whether the byte is SVG whitespace.
func isWhitespaceASCII(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// skipWhitespaceASCII returns the first index at or after position that is not ASCII
// whitespace.
//
// Takes source (string) which contains the SVG source text.
// Takes position (int) which sets the starting byte offset.
//
// Returns int which marks the next non-whitespace byte or the end of the source.
func skipWhitespaceASCII(source string, position int) int {
	for position < len(source) && isWhitespaceASCII(source[position]) {
		position++
	}
	return position
}

// parseAttrName scans an attribute name and checks for invalid name bytes.
//
// Takes source (string) which contains the SVG source text.
// Takes position (int) which sets the starting byte offset.
//
// Returns string which contains the scanned name.
// Returns int which marks the next scan position.
// Returns bool which reports whether the scanned name contains only allowed bytes.
func parseAttrName(source string, position int) (name string, newPosition int, valid bool) {
	nameStart := position
	valid = true
	for position < len(source) {
		character := source[position]
		if character == '=' || isWhitespaceASCII(character) || character == '>' || character == '/' {
			break
		}
		if character == '"' || character == '\'' || character == '<' {
			valid = false
		}
		position++
	}
	if position == nameStart {
		return "", nameStart, true
	}
	if !valid {
		return "", position, false
	}
	return source[nameStart:position], position, true
}

// sliceUntil returns the substring from an opening delimiter through its closing
// delimiter.
//
// Takes content (string) which contains the markup to scan.
// Takes position (int) which sets the starting byte offset.
// Takes opening (string) which specifies the opening delimiter.
// Takes closing (string) which specifies the closing delimiter.
//
// Returns string which contains the delimited text.
// Returns int which counts the bytes consumed.
// Returns bool which reports whether both delimiters matched.
func sliceUntil(content string, position int, opening string, closing string) (segment string, consumed int, found bool) {
	searchFrom := position + len(opening)
	if searchFrom > len(content) {
		return "", 0, false
	}
	end := strings.Index(content[searchFrom:], closing)
	if end < 0 {
		return "", 0, false
	}
	total := len(opening) + end + len(closing)
	return content[position : position+total], total, true
}

// indexTagEnd skips over quoted attribute values to find the closing '>' of a tag.
//
// Takes content (string) which contains the markup to scan.
// Takes position (int) which sets the starting byte offset.
//
// Returns int which marks the closing delimiter or is -1 if absent.
func indexTagEnd(content string, position int) int {
	index := position + 1
	for index < len(content) {
		character := content[index]
		if character == '"' || character == '\'' {
			nextIndex, ok := skipQuoted(content, index, character)
			if !ok {
				return -1
			}
			index = nextIndex
			continue
		}
		if character == '>' {
			return index
		}
		index++
	}
	return -1
}

// splitTagName separates the element name from the attribute body inside a start tag.
//
// Takes inner (string) which contains the text inside the opening tag.
//
// Returns string which contains the element name.
// Returns string which contains the remaining attribute text.
func splitTagName(inner string) (name string, attributeBody string) {
	inner = strings.TrimLeft(inner, " \t\r\n")
	index := 0
	for index < len(inner) {
		character := inner[index]
		if isWhitespaceASCII(character) || character == '/' {
			break
		}
		index++
	}
	return inner[:index], inner[index:]
}

// indexCloseTag finds the </name> closing sequence for a raw-text element, matching name
// case-insensitively and allowing only ASCII whitespace before '>'.
//
// Takes content (string) which contains the markup to scan.
// Takes from (int) which sets the first byte to search.
// Takes name (string) which names the element or attribute to match.
//
// Returns int which marks the matching closing tag or is -1 if absent.
func indexCloseTag(content string, from int, name string) int {
	search := from
	for {
		relative := strings.Index(content[search:], closeTagPrefix)
		if relative < 0 {
			return -1
		}
		nameStart := search + relative + len(closeTagPrefix)
		nameEnd := nameStart + len(name)
		if nameEnd <= len(content) && strings.EqualFold(content[nameStart:nameEnd], name) {
			afterName := skipWhitespaceASCII(content, nameEnd)
			if afterName < len(content) && content[afterName] == '>' {
				return search + relative
			}
		}
		search = nameStart
	}
}
