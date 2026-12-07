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
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"strings"
	"sync"
	"unicode/utf8"

	nethtml "golang.org/x/net/html"

	"piko.sh/piko/internal/htmllexer"
	"piko.sh/safeconv"
)

const (
	// lowerBufferSize is the size of the parser's scratch buffer for lowercasing tag and
	// attribute names. 64 bytes covers all standard HTML names.
	lowerBufferSize = 64

	// maxPooledElementScratch is the largest element buffer capacity returned to the pool.
	maxPooledElementScratch = 64

	// textPartPreallocCapacity is the initial slice capacity for TextPart slices.
	textPartPreallocCapacity = 4

	// directivePrefixOn is the attribute prefix for DOM event handler directives.
	directivePrefixOn = "p-on:"

	// directivePrefixEvent is the attribute prefix for custom event handler directives.
	directivePrefixEvent = "p-event:"

	// directivePrefixBind is the attribute prefix for attribute binding directives.
	directivePrefixBind = "p-bind:"

	// directivePrefixTimeline is the attribute prefix for timeline directives.
	directivePrefixTimeline = "p-timeline:"

	// maxSourceBytes limits template size so source positions fit in 32 bits.
	maxSourceBytes = math.MaxInt32 - 1
)

var (
	// ErrSourceTooLarge identifies a template of math.MaxInt32 bytes or more.
	ErrSourceTooLarge = errors.New("template source is too large for 32-bit positions")
)

var (
	// flagDirectives lists directives whose missing attribute value means "true".
	flagDirectives = map[DirectiveType]bool{ //nolint:exhaustive // exhaustive case-set intentionally partial; missing entries are no-ops
		DirectiveScaffold: true,
	}

	// internedStrings contains pre-allocated strings for common tag and attribute names.
	internedStrings = map[string]string{
		"div": "div", "span": "span", "p": "p", "a": "a", "img": "img",
		"ul": "ul", "ol": "ol", "li": "li", "table": "table", "tr": "tr",
		"td": "td", "th": "th", "thead": "thead", "tbody": "tbody", "tfoot": "tfoot",
		"form": "form", "input": "input", "button": "button", "label": "label",
		"select": "select", "option": "option", "textarea": "textarea",
		"h1": "h1", "h2": "h2", "h3": "h3", "h4": "h4", "h5": "h5", "h6": "h6",
		"header": "header", "footer": "footer", "nav": "nav", "main": "main",
		"section": "section", "article": "article", "aside": "aside",
		"figure": "figure", "figcaption": "figcaption",
		"script": "script", "style": "style", "link": "link", "meta": "meta",
		"title": "title", "head": "head", "body": "body", "html": "html",
		"br": "br", "hr": "hr", "strong": "strong", "em": "em", "b": "b", "i": "i",
		"code": "code", "pre": "pre", "blockquote": "blockquote",
		"iframe": "iframe", "video": "video", "audio": "audio", "source": "source",
		"canvas": "canvas", "svg": "svg", "path": "path", "g": "g",
		"fragment": "fragment", "template": "template", "slot": "slot", "component": "component",
		"class": "class", "id": "id", "href": "href", "src": "src",
		"alt": "alt", "type": "type", "name": "name", "value": "value",
		"placeholder": "placeholder", "disabled": "disabled", "readonly": "readonly",
		"checked": "checked", "selected": "selected", "hidden": "hidden",
		"width": "width", "height": "height", "rel": "rel", "target": "target",
		"action": "action", "method": "method", "enctype": "enctype",
		"for": "for", "autocomplete": "autocomplete", "autofocus": "autofocus",
		"required": "required", "pattern": "pattern", "min": "min", "max": "max",
		"step": "step", "rows": "rows", "cols": "cols", "wrap": "wrap",
		"role": "role", "tabindex": "tabindex", "contenteditable": "contenteditable",
		"draggable": "draggable", "spellcheck": "spellcheck",
		"data-id": "data-id", "data-value": "data-value", "data-type": "data-type",
		"aria-label": "aria-label", "aria-hidden": "aria-hidden", "aria-expanded": "aria-expanded",
	}

	// svgCaseSensitiveAttrs lists the SVG attribute names that retain their case.
	svgCaseSensitiveAttrs = map[string]struct{}{
		"attributeName":       {},
		"attributeType":       {},
		"baseFrequency":       {},
		"baseProfile":         {},
		"calcMode":            {},
		"clipPathUnits":       {},
		"diffuseConstant":     {},
		"edgeMode":            {},
		"filterUnits":         {},
		"glyphRef":            {},
		"gradientTransform":   {},
		"gradientUnits":       {},
		"kernelMatrix":        {},
		"kernelUnitLength":    {},
		"keyPoints":           {},
		"keySplines":          {},
		"keyTimes":            {},
		"lengthAdjust":        {},
		"limitingConeAngle":   {},
		"markerHeight":        {},
		"markerUnits":         {},
		"markerWidth":         {},
		"maskContentUnits":    {},
		"maskUnits":           {},
		"numOctaves":          {},
		"pathLength":          {},
		"patternContentUnits": {},
		"patternTransform":    {},
		"patternUnits":        {},
		"pointsAtX":           {},
		"pointsAtY":           {},
		"pointsAtZ":           {},
		"preserveAlpha":       {},
		"preserveAspectRatio": {},
		"primitiveUnits":      {},
		"refX":                {},
		"refY":                {},
		"repeatCount":         {},
		"repeatDur":           {},
		"specularConstant":    {},
		"specularExponent":    {},
		"spreadMethod":        {},
		"startOffset":         {},
		"stdDeviation":        {},
		"stitchTiles":         {},
		"surfaceScale":        {},
		"tableValues":         {},
		"targetX":             {},
		"targetY":             {},
		"textLength":          {},
		"viewBox":             {},
		"viewTarget":          {},
		"xChannelSelector":    {},
		"yChannelSelector":    {},
		"zoomAndPan":          {},
	}

	// interpolationScannerPool provides pooled scanner instances to reduce allocations.
	interpolationScannerPool = sync.Pool{
		New: func() any {
			return &interpolationScanner{}
		},
	}

	// elementScratchPool reuses buffers for directive and dynamic attributes during parsing.
	elementScratchPool = sync.Pool{
		New: func() any {
			return &elementScratch{}
		},
	}
)

// elementScratch holds the directives and dynamic attributes of the element being read,
// until they are copied to the node at exact size.
type elementScratch struct {
	// directives holds the element's directives in source order.
	directives []Directive

	// dynamicAttributes holds the element's :attr="expr" attributes.
	dynamicAttributes []DynamicAttribute
}

// ParseOptions configures the behaviour of the HTML parser.
type ParseOptions struct {
	// RawMode treats all attributes as plain HTML attributes and skips directive parsing.
	RawMode bool

	// DecodeStaticAttributes supplies decoded HTML attribute values for rendering.
	DecodeStaticAttributes bool

	// PreserveRawText keeps script and style text as written for formatting.
	PreserveRawText bool
}

// Parser transforms raw HTML input into a TemplateAST.
type Parser struct {
	// tree holds the template AST being built during parsing.
	tree *TemplateAST

	// scratch holds the directives and dynamic attributes of the element being read.
	scratch *elementScratch

	// opts holds the parse options. Nil means default behaviour.
	opts *ParseOptions

	// sourcePath is the file path of the source being parsed.
	sourcePath string

	// nodeStack holds the stack of parent nodes during parsing.
	nodeStack []*TemplateNode

	// lexer breaks the HTML input into tokens for parsing.
	lexer htmllexer.Lexer

	// startLine is the line number where parsing begins.
	startLine int

	// startCol is the starting column in the source file for offset calculations.
	startCol int

	// lowerBuf is a scratch buffer for lowercasing tag names and attribute names without
	// allocating. 64 bytes covers all standard HTML names.
	lowerBuf [lowerBufferSize]byte
}

// toLower lowercases the bytes of a tag or attribute name.
//
// Takes src ([]byte) which is the byte slice to lowercase.
//
// Returns []byte which may alias scratch storage reused by later calls.
func (p *Parser) toLower(src []byte) []byte {
	if len(src) > len(p.lowerBuf) {
		return bytes.ToLower(src)
	}
	dst := p.lowerBuf[:len(src)]
	for i, b := range src {
		if b >= 'A' && b <= 'Z' {
			dst[i] = b + ('a' - 'A')
		} else {
			dst[i] = b
		}
	}
	return dst
}

// adjustLocation converts a position within a template to a position in the original
// source file.
//
// Takes line (int) which is the line number within the template.
// Takes column (int) which is the column number within the template.
//
// Returns Location which holds the line and column in the original source file.
func (p *Parser) adjustLocation(line, column int) Location {
	finalLine := p.startLine + line - 1

	finalColumn := column
	if line == 1 {
		finalColumn = p.startCol + column - 1
	}

	return Location{Line: safeconv.IntToInt32(finalLine), Column: safeconv.IntToInt32(finalColumn)}
}

// run executes the main parsing loop, reading tokens from the lexer.
//
// Returns error when the lexer returns an error other than end of file.
func (p *Parser) run() error {
	head := new(TemplateNode)
	p.nodeStack = []*TemplateNode{head}
	p.scratch = acquireElementScratch()
	defer releaseElementScratch(p.scratch)

	for {
		tt := p.lexer.Next()

		if tt == htmllexer.ErrorToken {
			err := p.lexer.Err()
			if errors.Is(err, io.EOF) {
				p.tree.RootNodes = head.Children
				return nil
			}
			return fmt.Errorf("lexer error: %w", err)
		}

		switch tt {
		case htmllexer.TextToken:
			p.processText(p.lexer.Text())
		case htmllexer.StartTagToken:
			p.processElement()
		case htmllexer.EndTagToken:
			p.processEndTag()
		case htmllexer.CommentToken:
			p.processComment()
		case htmllexer.SVGToken, htmllexer.MathToken:
			p.processForeignToken()
		default:
		}
	}
}

// currentParent returns the node at the top of the parsing stack.
//
// Returns *TemplateNode which is the current parent node for nested elements.
func (p *Parser) currentParent() *TemplateNode {
	return p.nodeStack[len(p.nodeStack)-1]
}

// processText sends text content to the correct handler based on its type.
//
// Takes data ([]byte) which contains the text to process.
func (p *Parser) processText(data []byte) {
	if p.opts != nil && p.opts.PreserveRawText && isScriptOrStyle(p.currentParent()) {
		p.handleVerbatimText(data)
	} else if isRawTextParent(p.currentParent()) {
		p.handleRawText(data)
	} else if bytes.Contains(data, []byte("{{")) {
		p.handleInterpolatedText(data)
	} else {
		p.handlePlainText(data)
	}
}

// handleRawText processes text within elements like textarea or script, where the content
// should be kept as-is without parsing.
//
// Takes data ([]byte) which contains the raw text to process.
func (p *Parser) handleRawText(data []byte) {
	node := &TemplateNode{}
	node.TextContent = html.UnescapeString(string(data))
	node.NodeType = NodeText
	node.PreserveWhitespace = true
	p.currentParent().Children = append(p.currentParent().Children, node)
}

// handleVerbatimText keeps script or style text exactly as written.
//
// Takes data ([]byte) which contains the text.
func (p *Parser) handleVerbatimText(data []byte) {
	line, column := p.lexer.TokenLine(), p.lexer.TokenCol()
	node := newTextNode(string(data), p.adjustLocation(line, column))
	node.PreserveWhitespace = true
	p.currentParent().Children = append(p.currentParent().Children, node)
}

// interpolationScanner holds state while parsing `{{...}}` expressions.
type interpolationScanner struct {
	// p is the parent parser used to track input positions.
	p *Parser

	// data holds the raw input bytes being scanned.
	data []byte

	// cursor is the current read position in the input byte slice.
	cursor int

	// tokenStartOffset is the byte position where the current token starts.
	tokenStartOffset int
}

// handleInterpolatedText parses text that contains `{{...}}` expressions and builds a
// RichText node.
//
// Takes data ([]byte) which contains the text with interpolation expressions.
func (p *Parser) handleInterpolatedText(data []byte) {
	scanner := p.acquireScanner(data)
	parts, hasContent := scanner.scanAllParts()
	releaseScanner(scanner)

	if hasContent {
		baseLine, baseCol := p.lexer.TokenLine(), p.lexer.TokenCol()
		node := newRichTextNode(parts, p.adjustLocation(baseLine, baseCol))
		p.currentParent().Children = append(p.currentParent().Children, node)
	}
}

// acquireScanner gets a scanner from the pool and sets it up for use.
//
// Takes data ([]byte) which contains the input to scan.
//
// Returns *interpolationScanner which is ready to scan the input.
func (p *Parser) acquireScanner(data []byte) *interpolationScanner {
	scanner, ok := interpolationScannerPool.Get().(*interpolationScanner)
	if !ok {
		scanner = &interpolationScanner{}
	}
	scanner.p = p
	scanner.data = data
	scanner.cursor = 0
	scanner.tokenStartOffset = p.lexer.TokenStart()
	return scanner
}

// scanAllParts reads through the text data and splits it into parts.
//
// Returns []TextPart which contains the parsed literal and expression parts.
// Returns bool which is true when any parts were found.
func (s *interpolationScanner) scanAllParts() ([]TextPart, bool) {
	parts := make([]TextPart, 0, textPartPreallocCapacity)

	for s.cursor < len(s.data) {
		remainingBytes := s.data[s.cursor:]
		openDelimOffset := bytes.Index(remainingBytes, []byte("{{"))

		if openDelimOffset == -1 {
			if len(remainingBytes) > 0 {
				absLiteralStartOffset := s.tokenStartOffset + s.cursor
				line, column := s.p.lexer.PositionAt(absLiteralStartOffset)
				finalLocation := s.p.adjustLocation(line, column)

				parts = append(parts, TextPart{
					Expression:    nil,
					GoAnnotations: nil,
					Literal:       html.UnescapeString(string(remainingBytes)),
					RawExpression: "",
					Location:      finalLocation,
					IsLiteral:     true,
				})
			}
			break
		}

		if openDelimOffset > 0 {
			literalPartBytes := remainingBytes[:openDelimOffset]

			absLiteralStartOffset := s.tokenStartOffset + s.cursor
			line, column := s.p.lexer.PositionAt(absLiteralStartOffset)
			finalLocation := s.p.adjustLocation(line, column)

			parts = append(parts, TextPart{
				Expression:    nil,
				GoAnnotations: nil,
				Literal:       html.UnescapeString(string(literalPartBytes)),
				RawExpression: "",
				Location:      finalLocation,
				IsLiteral:     true,
			})
		}

		part, consumed, ok := s.scanExpressionPart(openDelimOffset)
		if ok {
			parts = append(parts, part)
		}
		s.cursor += consumed
	}
	return parts, len(parts) > 0
}

// scanExpressionPart finds and processes a single `{{...}}` block.
//
// Takes openDelimOffset (int) which is the byte offset to the opening delimiter within
// the current data slice.
//
// Returns TextPart which contains the parsed expression or literal text.
// Returns int which is the number of bytes read from the input.
// Returns bool which indicates whether a part was found.
func (s *interpolationScanner) scanExpressionPart(openDelimOffset int) (TextPart, int, bool) {
	expressionStartRelativeOffset := openDelimOffset + 2
	expressionStartAbsoluteOffset := s.cursor + expressionStartRelativeOffset
	closeDelimOffset := bytes.Index(s.data[expressionStartAbsoluteOffset:], []byte("}}"))

	if closeDelimOffset == -1 {
		absOpenDelimOffset := s.tokenStartOffset + s.cursor + openDelimOffset
		errRelLine, errRelCol := s.p.lexer.PositionAt(absOpenDelimOffset)
		errAbsLocation := s.p.adjustLocation(errRelLine, errRelCol)
		remainingString := string(s.data[s.cursor+openDelimOffset:])
		s.p.tree.Diagnostics = append(s.p.tree.Diagnostics, NewDiagnosticWithCode(
			Error, "Unterminated text interpolation: missing '}}'", remainingString,
			CodeUnterminatedInterpolation, errAbsLocation, s.p.sourcePath,
		))
		return TextPart{
			Expression:    nil,
			GoAnnotations: nil,
			Literal:       html.UnescapeString(remainingString),
			RawExpression: "",
			Location:      Location{},
			IsLiteral:     true,
		}, len(s.data) - s.cursor, true
	}

	expressionBytesWithWhitespace := s.data[expressionStartAbsoluteOffset : expressionStartAbsoluteOffset+closeDelimOffset]
	expressionBytes := bytes.TrimSpace(expressionBytesWithWhitespace)
	rawExprString := string(expressionBytes)
	consumedBytes := expressionStartRelativeOffset + closeDelimOffset + 2

	if len(expressionBytes) > 0 {
		leadingWhitespaceLen := bytes.Index(expressionBytesWithWhitespace, expressionBytes)
		expressionStartPosition := s.tokenStartOffset + expressionStartAbsoluteOffset + leadingWhitespaceLen
		expressionRelativeLine, expressionRelativeColumn := s.p.lexer.PositionAt(expressionStartPosition)

		return TextPart{
			Expression:    nil,
			GoAnnotations: nil,
			Literal:       "",
			RawExpression: rawExprString,
			Location:      s.p.adjustLocation(expressionRelativeLine, expressionRelativeColumn),
			IsLiteral:     false,
		}, consumedBytes, true
	}
	return TextPart{}, consumedBytes, false
}

// handlePlainText turns raw text into a text node after trimming extra spaces.
//
// Takes data ([]byte) which contains the raw text to process.
func (p *Parser) handlePlainText(data []byte) {
	line, column := p.lexer.TokenLine(), p.lexer.TokenCol()
	finalLocation := p.adjustLocation(line, column)

	start, end := 0, len(data)
	for start < end && isSpace(rune(data[start])) {
		start++
	}
	for end > start && isSpace(rune(data[end-1])) {
		end--
	}

	if start == end {
		if bytes.ContainsRune(data, ' ') && !bytes.ContainsRune(data, '\n') {
			p.currentParent().Children = append(p.currentParent().Children, newTextNode(" ", finalLocation))
		}
		return
	}

	finalText := collapseWhitespace(data, start, end)
	if finalText != "" {
		p.currentParent().Children = append(p.currentParent().Children, newTextNode(html.UnescapeString(finalText), finalLocation))
	}
}

// decodeStaticAttribute decodes the current static attribute's character references.
//
// HTML attribute rules preserve strings such as the query parameter "&copy=1".
//
// Takes rawVal (string) which supplies the undecoded fallback.
//
// Returns string which holds the decoded value, or rawVal if tokenisation fails.
func (p *Parser) decodeStaticAttribute(rawVal string) string {
	tokenizer := nethtml.NewTokenizer(strings.NewReader("<i a=" + string(p.lexer.AttrVal()) + ">"))
	if tokenizer.Next() != nethtml.StartTagToken {
		return rawVal
	}
	_, decoded, _ := tokenizer.TagAttr()
	return string(decoded)
}

// processElement handles a start tag token and creates a new template node.
func (p *Parser) processElement() {
	tagNameBytes := p.lexer.Text()
	tagName := internBytes(p.toLower(tagNameBytes))

	if skipTopWrapper(tagName) {
		p.consumeUntilTagClose()
		return
	}

	line, column := p.lexer.TokenLine(), p.lexer.TokenCol()
	startLocation := p.adjustLocation(line, column)

	element := newElementNode(tagName, startLocation)

	isVoid := p.collectDirectivesAndAttrs(element)

	if tagName == "fragment" || (tagName == "template" && !hasAttribute(element, "shadowrootmode")) {
		element.NodeType = NodeFragment
	}

	node := placeBuiltNode(element, p.scratch.directives, p.scratch.dynamicAttributes)
	p.scratch.reset()

	p.currentParent().Children = append(p.currentParent().Children, node)

	if !isVoid {
		p.nodeStack = append(p.nodeStack, node)
	}
}

// processEndTag handles an end tag token by removing the top node from the stack.
func (p *Parser) processEndTag() {
	tagName := string(p.toLower(p.lexer.Text()))
	if skipTopWrapper(tagName) {
		return
	}

	if len(p.nodeStack) > 1 {
		closingNode := p.nodeStack[len(p.nodeStack)-1]

		startLine, startCol := p.lexer.TokenLine(), p.lexer.TokenCol()
		endLine, endCol := p.lexer.PositionAt(p.lexer.TokenEnd())

		closingNode.ClosingTagRange = Range{
			Start: p.adjustLocation(startLine, startCol),
			End:   p.adjustLocation(endLine, endCol),
		}

		closingNode.NodeRange.End = closingNode.ClosingTagRange.End

		p.detectFormattingHint(closingNode)

		p.nodeStack = p.nodeStack[:len(p.nodeStack)-1]
	}
}

// detectFormattingHint checks how a node is laid out in the source code and sets
// PreferredFormat to keep the user's chosen style.
//
// Takes node (*TemplateNode) which is the element node to check.
func (*Parser) detectFormattingHint(node *TemplateNode) {
	if node == nil || node.NodeType != NodeElement {
		return
	}

	openingLine := node.OpeningTagRange.End.Line
	closingLine := node.ClosingTagRange.Start.Line

	if openingLine == closingLine {
		node.PreferredFormat = FormatInline
		return
	}

	if len(node.Children) > 0 {
		firstChild := node.Children[0]
		lastChild := node.Children[len(node.Children)-1]

		if firstChild.Location.Line > openingLine {
			node.PreferredFormat = FormatBlock
			return
		}

		if len(node.Children) > 1 {
			firstChildLine := firstChild.Location.Line
			lastChildLine := lastChild.NodeRange.End.Line
			if lastChildLine > firstChildLine {
				node.PreferredFormat = FormatBlock
				return
			}
		}
	}

	node.PreferredFormat = FormatAuto
}

// processComment handles a CommentToken by creating a comment node.
func (p *Parser) processComment() {
	commentContent := string(p.lexer.Text())
	line, column := p.lexer.TokenLine(), p.lexer.TokenCol()
	endLine, endColumn := p.lexer.PositionAt(p.lexer.TokenEnd())
	startLocation := p.adjustLocation(line, column)
	endLocation := p.adjustLocation(endLine, endColumn)
	node := &TemplateNode{}
	node.TextContent = commentContent
	node.Location = p.adjustLocation(line, column)
	node.NodeRange = Range{Start: startLocation, End: endLocation}
	node.NodeType = NodeComment
	p.currentParent().Children = append(p.currentParent().Children, node)
}

// processForeignToken adds parsed SVG or MathML content to the template tree.
func (p *Parser) processForeignToken() {
	data := p.lexer.Text()
	line, column := p.lexer.TokenLine(), p.lexer.TokenCol()
	baseLocation := p.adjustLocation(line, column)

	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Strict = false

	var stack []*TemplateNode

	foreignParent := func() *TemplateNode {
		if len(stack) > 0 {
			return stack[len(stack)-1]
		}
		return p.currentParent()
	}

	for {
		token, err := decoder.Token()
		if err != nil {
			break
		}

		switch t := token.(type) {
		case xml.StartElement:
			node := buildForeignElementNode(t, baseLocation)
			foreignParent().Children = append(foreignParent().Children, node)
			stack = append(stack, node)

		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}

		case xml.CharData:
			trimmed := strings.TrimSpace(string(t))
			if trimmed != "" {
				textNode := newTextNode(trimmed, baseLocation)
				foreignParent().Children = append(foreignParent().Children, textNode)
			}
		}
	}
}

// collectDirectivesAndAttrs goes through the attributes of an element.
//
// Takes tn (*TemplateNode) which receives the collected directives and attributes.
//
// Returns isVoidTag (bool) which indicates whether the element is a void tag.
func (p *Parser) collectDirectivesAndAttrs(tn *TemplateNode) (isVoidTag bool) {
	for {
		tt := p.lexer.Next()
		switch tt {
		case htmllexer.AttributeToken:
			p.processAttribute(tn)
		case htmllexer.StartTagVoidToken, htmllexer.ErrorToken:
			endLine, endCol := p.lexer.PositionAt(p.lexer.TokenEnd())
			endLocation := p.adjustLocation(endLine, endCol)

			tn.OpeningTagRange.End = endLocation
			tn.NodeRange.End = endLocation
			return true
		case htmllexer.StartTagCloseToken:
			endLine, endCol := p.lexer.PositionAt(p.lexer.TokenEnd())
			endLocation := p.adjustLocation(endLine, endCol)
			tn.OpeningTagRange.End = endLocation

			return IsVoidElement(tn.TagName)
		default:
		}
	}
}

// processAttribute parses a single attribute and stores it in the node, or in the
// parser's element scratch when it is a directive or dynamic attribute.
//
// Takes tn (*TemplateNode) which receives the parsed attribute data.
func (p *Parser) processAttribute(tn *TemplateNode) {
	keyBytes := p.lexer.Text()
	keyLine, keyCol := p.lexer.TokenLine(), p.lexer.TokenCol()
	keyLocation := p.adjustLocation(keyLine, keyCol)

	rawVal, valLocation := p.unquoteAttrVal()

	endOffset := p.lexer.TokenEnd()
	endLine, endCol := p.lexer.PositionAt(endOffset)
	attributeEndLocation := p.adjustLocation(endLine, endCol)

	attributeRange := Range{Start: keyLocation, End: attributeEndLocation}

	if bytes.EqualFold(keyBytes, []byte("contenteditable")) {
		if html.UnescapeString(rawVal) != "false" {
			tn.IsContentEditable = true
		}
	}

	if p.opts != nil && p.opts.RawMode {
		tn.Attributes = append(tn.Attributes, HTMLAttribute{
			Name:           internBytes(p.toLower(keyBytes)),
			Value:          rawVal,
			Location:       valLocation,
			NameLocation:   keyLocation,
			AttributeRange: attributeRange,
		})
		return
	}

	if d, found := interpretDirective(keyBytes, rawVal, valLocation); found {
		d.NameLocation = keyLocation
		d.AttributeRange = attributeRange
		p.scratch.directives = append(p.scratch.directives, d)
	} else if bytes.HasPrefix(keyBytes, []byte(":")) {
		p.scratch.dynamicAttributes = append(p.scratch.dynamicAttributes, DynamicAttribute{
			Expression:     nil,
			GoAnnotations:  nil,
			Name:           internBytes(keyBytes[1:]),
			RawExpression:  rawVal,
			Location:       valLocation,
			NameLocation:   keyLocation,
			AttributeRange: attributeRange,
		})
	} else {
		if p.opts != nil && p.opts.DecodeStaticAttributes && strings.Contains(rawVal, "&") {
			rawVal = p.decodeStaticAttribute(rawVal)
		}
		tn.Attributes = append(tn.Attributes, HTMLAttribute{
			Name:           internBytes(p.toLower(keyBytes)),
			Value:          rawVal,
			Location:       valLocation,
			NameLocation:   keyLocation,
			AttributeRange: attributeRange,
		})
	}
}

// unquoteAttrVal extracts the attribute value, removes surrounding quotes if present, and
// finds its exact position in the source.
//
// Returns string which is the attribute value with quotes removed.
// Returns Location which is the exact position of the value in the source.
func (p *Parser) unquoteAttrVal() (string, Location) {
	valBytes := p.lexer.AttrVal()
	valStartOffset := p.lexer.AttrValStart()
	var relLine, relCol int

	if valStartOffset != -1 {
		relLine, relCol = p.lexer.PositionAt(valStartOffset)
	} else {
		relLine, relCol = p.lexer.TokenLine(), p.lexer.TokenCol()
	}

	if len(valBytes) > 1 && (valBytes[0] == '"' || valBytes[0] == '\'') {
		relCol++
		return string(valBytes[1 : len(valBytes)-1]), p.adjustLocation(relLine, relCol)
	}
	return string(valBytes), p.adjustLocation(relLine, relCol)
}

// consumeUntilTagClose reads tokens from the lexer until it finds the end of the current
// start tag.
func (p *Parser) consumeUntilTagClose() {
	for {
		tt := p.lexer.Next()
		if tt == htmllexer.StartTagCloseToken || tt == htmllexer.StartTagVoidToken || tt == htmllexer.ErrorToken {
			break
		}
	}
}

// ParseAndTransform parses, validates and tidies a template with default options.
//
// Takes raw (string) which contains the template source to parse.
// Takes sourcePath (string) which identifies the file for error messages.
//
// Returns *TemplateAST which is the validated and transformed syntax tree.
// Returns error when parsing fails.
func ParseAndTransform(ctx context.Context, raw string, sourcePath string) (*TemplateAST, error) {
	return ParseAndTransformWithOptions(ctx, raw, sourcePath, nil)
}

// ParseAndTransformWithOptions parses, validates and tidies a template with the given
// options.
//
// Takes raw (string) which contains the template source.
// Takes sourcePath (string) which identifies the source in locations and diagnostics.
// Takes opts (*ParseOptions) which selects the attribute representation and parsing
// behaviour.
//
// Returns *TemplateAST which contains the tidied tree, or nil if parsing fails.
// Returns error when the parser cannot finish.
func ParseAndTransformWithOptions(ctx context.Context, raw string, sourcePath string, opts *ParseOptions) (*TemplateAST, error) {
	newAst, err := ParseWithOptions(ctx, raw, sourcePath, &Location{Line: 1, Column: 1}, opts)
	if err != nil {
		return newAst, fmt.Errorf("parsing template: %w", err)
	}
	ValidateAST(newAst)
	TidyAST(ctx, newAst)
	return newAst, nil
}

// Parse parses a raw string into a TemplateAST.
//
// Takes raw (string) which contains the template content to parse.
// Takes sourcePath (string) which identifies the source file for error messages.
// Takes startLocation (*Location) which offsets all line and column numbers if set.
//
// Returns *TemplateAST which contains the parsed template structure.
// Returns error when the template has invalid syntax.
func Parse(ctx context.Context, raw string, sourcePath string, startLocation *Location) (*TemplateAST, error) {
	return ParseWithOptions(ctx, raw, sourcePath, startLocation, nil)
}

// ParseWithOptions parses a template with the supplied options.
//
// Takes raw (string) which contains the template content to parse.
// Takes sourcePath (string) which identifies the source file for diagnostics.
// Takes startLocation (*Location) which optionally offsets all generated locations.
// Takes opts (*ParseOptions) which configures parser behaviour. Nil uses defaults.
//
// Returns *TemplateAST which contains the parsed template structure.
// Returns error when parsing fails due to invalid syntax, when the source exceeds
// maxSourceBytes, or when the context ends before every expression is parsed.
func ParseWithOptions(ctx context.Context, raw string, sourcePath string, startLocation *Location, opts *ParseOptions) (*TemplateAST, error) {
	if err := checkSourceSize(len(raw)); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", sourcePath, err)
	}
	var location Location
	if startLocation != nil {
		location = *startLocation
	} else {
		location = Location{Line: 1, Column: 1}
	}

	p := &Parser{
		scratch: nil,
		tree: &TemplateAST{
			SourcePath:        &sourcePath,
			ExpiresAtUnixNano: nil,
			Metadata:          nil,
			queryContext:      nil,
			RootNodes:         nil,
			Diagnostics:       nil,
			SourceSize:        int64(len(raw)),
			DirectBody:        nil,
			releaseDirectBody: nil,
			heldResource:      nil,
			Tidied:            false,
			isPooled:          false,
			arena:             nil,
		},
		sourcePath: sourcePath,
		nodeStack:  nil,
		startLine:  int(location.Line),
		startCol:   int(location.Column),
		opts:       opts,
		lexer:      htmllexer.Lexer{},
		lowerBuf:   [lowerBufferSize]byte{},
	}
	p.lexer.Init([]byte(raw))

	err := p.run()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("running parser: %w", err)
	}

	if err := applyTemplateTransformations(ctx, p.tree); err != nil {
		return nil, fmt.Errorf("transforming template: %w", err)
	}
	return p.tree, nil
}

// normaliseForeignAttrName preserves SVG-spec case-sensitive attribute names and
// lowercases everything else for fast comparison at runtime.
//
// Takes raw (string) which is the attribute name to normalise.
//
// Returns string which is the original name if it is case-sensitive per the SVG spec, or
// the lowercased name otherwise.
func normaliseForeignAttrName(raw string) string {
	if _, ok := svgCaseSensitiveAttrs[raw]; ok {
		return raw
	}
	return strings.ToLower(raw)
}

// acquireElementScratch gets empty element buffers from the pool.
//
// Returns *elementScratch which is ready for the first element.
func acquireElementScratch() *elementScratch {
	scratch, ok := elementScratchPool.Get().(*elementScratch)
	if !ok {
		return &elementScratch{}
	}
	return scratch
}

// releaseElementScratch returns the buffers to the pool unless a capacity exceeds
// maxPooledElementScratch.
//
// Takes scratch (*elementScratch) which is the buffers to release.
func releaseElementScratch(scratch *elementScratch) {
	scratch.reset()
	if cap(scratch.directives) > maxPooledElementScratch || cap(scratch.dynamicAttributes) > maxPooledElementScratch {
		return
	}
	elementScratchPool.Put(scratch)
}

// reset empties the buffers for the next element, dropping their references.
func (s *elementScratch) reset() {
	clear(s.directives)
	s.directives = s.directives[:0]
	clear(s.dynamicAttributes)
	s.dynamicAttributes = s.dynamicAttributes[:0]
}

// releaseScanner clears references and returns the scanner to the pool.
//
// Takes scanner (*interpolationScanner) which is the scanner to release.
func releaseScanner(scanner *interpolationScanner) {
	scanner.p = nil
	scanner.data = nil
	interpolationScannerPool.Put(scanner)
}

// newRichTextNode creates a text TemplateNode with rich text content.
//
// Takes parts ([]TextPart) which holds the rich text segments to include.
// Takes location (Location) which sets the source location for the node.
//
// Returns *TemplateNode which is a text node with the RichText field set, allocated
// together with its extras.
func newRichTextNode(parts []TextPart, location Location) *TemplateNode {
	node := newNodeWithExtras()
	node.extras.richText = parts
	node.dropEmptyExtras()
	node.Location = location
	node.NodeType = NodeText
	return node
}

// newTextNode creates a text TemplateNode with the given content and location.
//
// Takes textContent (string) which provides the text to display.
// Takes location (Location) which specifies where the node appears in the source.
//
// Returns *TemplateNode which is a text node ready for use in the template.
func newTextNode(textContent string, location Location) *TemplateNode {
	node := TemplateNode{}
	node.TextContent = textContent
	node.Location = location
	node.NodeType = NodeText
	return &node
}

// collapseWhitespace extracts text from a byte slice and replaces any group of whitespace
// characters with a single space.
//
// Takes data ([]byte) which is the source bytes to process.
// Takes start (int) which is the position of the first byte to include.
// Takes end (int) which is the position after the last byte to include.
//
// Returns string which is the text with whitespace groups replaced by single spaces.
func collapseWhitespace(data []byte, start, end int) string {
	var b strings.Builder
	b.Grow(end - start)

	inWhitespace := false
	for i := start; i < end; {
		r, size := utf8.DecodeRune(data[i:])
		if isSpace(r) {
			if !inWhitespace {
				_ = b.WriteByte(' ')
				inWhitespace = true
			}
		} else {
			_, _ = b.WriteRune(r)
			inWhitespace = false
		}
		i += size
	}
	collapsedText := b.String()

	if start > 0 && isSpace(rune(data[0])) {
		collapsedText = " " + collapsedText
	}
	if end < len(data) && isSpace(rune(data[len(data)-1])) {
		collapsedText = collapsedText + " "
	}

	return collapsedText
}

// hasAttribute returns true if the node has an HTML attribute with the given name
// (case-insensitive comparison).
//
// Takes node (*TemplateNode) which is the node to search.
// Takes name (string) which is the attribute name to look for.
//
// Returns bool which is true if a matching attribute is found.
func hasAttribute(node *TemplateNode, name string) bool {
	for i := range node.Attributes {
		if strings.EqualFold(node.Attributes[i].Name, name) {
			return true
		}
	}
	return false
}

// newElementNode creates an element TemplateNode with the given tag name and location.
//
// Takes tagName (string) which specifies the HTML element tag name.
// Takes location (Location) which specifies the source location of the element.
//
// Returns *TemplateNode which is the new element node with default values set.
func newElementNode(tagName string, location Location) *TemplateNode {
	node := TemplateNode{}
	node.NodeType = NodeElement
	node.TagName = tagName
	node.Location = location
	node.NodeRange = Range{Start: location, End: location}
	node.OpeningTagRange = Range{Start: location, End: location}
	return &node
}

// buildForeignElementNode creates a TemplateNode from an XML start element, classifying
// each attribute as a directive, dynamic binding, or static attribute.
//
// Takes element (xml.StartElement) which provides the tag name and attributes.
// Takes baseLocation (Location) which provides the source location for all parsed items.
//
// Returns *TemplateNode which is the fully populated element node.
func buildForeignElementNode(element xml.StartElement, baseLocation Location) *TemplateNode {
	tagName := internLowerString(element.Name.Local)
	node := newElementNode(tagName, baseLocation)

	for _, attr := range element.Attr {
		classifyForeignAttribute(node, attr, baseLocation)
	}

	return node
}

// classifyForeignAttribute adds a single XML attribute to the node as either a directive,
// dynamic attribute, or static HTML attribute.
//
// Takes node (*TemplateNode) which receives the classified attribute.
// Takes attr (xml.Attr) which is the attribute to classify.
// Takes baseLocation (Location) which provides the source location.
func classifyForeignAttribute(node *TemplateNode, attr xml.Attr, baseLocation Location) {
	attributeName := attr.Name.Local

	if strings.HasPrefix(attr.Name.Space, "p-") {
		attributeName = attr.Name.Space + ":" + attr.Name.Local
	}
	attributeValue := attr.Value
	keyBytes := []byte(attributeName)

	if d, found := interpretDirective(keyBytes, attributeValue, baseLocation); found {
		d.NameLocation = baseLocation
		node.buildingExtras().directives = append(node.Directives(), d)
	} else if len(attributeName) > 0 && attributeName[0] == ':' {
		node.buildingExtras().dynamicAttributes = append(node.DynamicAttributes(), DynamicAttribute{
			Name:           internBytes([]byte(attributeName[1:])),
			RawExpression:  attributeValue,
			Location:       baseLocation,
			Expression:     nil,
			GoAnnotations:  nil,
			NameLocation:   Location{},
			AttributeRange: Range{},
		})
	} else {
		node.Attributes = append(node.Attributes, HTMLAttribute{
			Name:           normaliseForeignAttrName(attributeName),
			Value:          attributeValue,
			Location:       Location{},
			NameLocation:   Location{},
			AttributeRange: Range{},
		})
	}
}

// isRawTextParent checks if the given node needs its text content treated as raw text.
//
// Takes node (*TemplateNode) which is the node to check.
//
// Returns bool which is true if the node is a pre, code, or textarea element, or if it
// has contenteditable set.
func isRawTextParent(node *TemplateNode) bool {
	return node.TagName == "pre" || node.TagName == "code" || node.TagName == "textarea" || node.IsContentEditable
}

// isScriptOrStyle reports whether a node is a script or style element, whose text the
// lexer delivers as one raw token.
//
// Takes node (*TemplateNode) which is the node to check.
//
// Returns bool which is true for script and style elements.
func isScriptOrStyle(node *TemplateNode) bool {
	return node.TagName == "script" || node.TagName == "style"
}

// isSpace reports whether a rune is a whitespace character.
//
// Takes r (rune) which is the character to check.
//
// Returns bool which is true if r is a space, tab, newline, or carriage return.
func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r'
}

// skipTopWrapper reports whether a tag is a top-level document wrapper that should be
// skipped during processing.
//
// Takes tagName (string) which is the HTML tag name to check.
//
// Returns bool which is true when the tag is html, head, or body.
func skipTopWrapper(tagName string) bool {
	return tagName == "html" || tagName == "head" || tagName == "body"
}

// interpretDirective finds a Piko directive from an HTML attribute.
//
// Takes key ([]byte) which is the attribute name to check for directives.
// Takes value (string) which is the attribute value with the expression.
// Takes location (Location) which is the source location for error reporting.
//
// Returns Directive which is the parsed directive if one was found.
// Returns bool which is true when a valid directive was found.
func interpretDirective(key []byte, value string, location Location) (Directive, bool) {
	if d, ok := parsePrefixedDirective(key, value, location); ok {
		return d, true
	}

	if dirType, found := resolveDirectiveType(key); found {
		d := Directive{}
		d.RawExpression = value
		d.Location = location
		d.Type = dirType

		if d.Type == DirectiveElse {
			d.RawExpression = ""
		} else if flagDirectives[d.Type] {
			handleFlagDirective(&d)
		}

		return d, true
	}

	return Directive{}, false
}

// handleFlagDirective sets a directive's raw expression to a boolean string.
//
// An empty value or "true" becomes "true" and "false" becomes "false", ignoring case and
// surrounding space. Any other value is left unchanged, so it is parsed as a dynamic
// expression.
//
// Takes d (*Directive) which is the directive to process.
func handleFlagDirective(d *Directive) {
	trimmedVal := strings.TrimSpace(d.RawExpression)
	switch {
	case trimmedVal == "", strings.EqualFold(trimmedVal, "true"):
		d.RawExpression = "true"
	case strings.EqualFold(trimmedVal, "false"):
		d.RawExpression = "false"
	}
}

// parsePrefixedDirective checks for and parses directive prefixes such as p-on:,
// p-event:, and p-bind: from an attribute name.
//
// Takes key ([]byte) which is the attribute name to check for a prefix.
// Takes value (string) which is the expression value for the directive.
// Takes location (Location) which specifies where the directive appears.
//
// Returns Directive which contains the parsed directive with its type and argument.
// Returns bool which is true when a prefixed directive was found.
func parsePrefixedDirective(key []byte, value string, location Location) (Directive, bool) {
	d := Directive{}
	d.RawExpression = value
	d.Location = location

	switch {
	case bytes.HasPrefix(key, []byte(directivePrefixOn)):
		base := string(key[len(directivePrefixOn):])
		arg, rest, hasModifiers := strings.Cut(base, ".")
		d.Type, d.Arg = DirectiveOn, arg
		if hasModifiers {
			d.EventModifiers = strings.Split(rest, ".")
		}
		return d, true
	case bytes.HasPrefix(key, []byte(directivePrefixEvent)):
		base := string(key[len(directivePrefixEvent):])
		arg, rest, hasModifiers := strings.Cut(base, ".")
		d.Type, d.Arg = DirectiveEvent, arg
		if hasModifiers {
			d.EventModifiers = strings.Split(rest, ".")
		}
		return d, true
	case bytes.HasPrefix(key, []byte(directivePrefixBind)):
		d.Type = DirectiveBind
		d.Arg = string(key[len(directivePrefixBind):])
		return d, true
	case bytes.HasPrefix(key, []byte(directivePrefixTimeline)):
		d.Type = DirectiveTimeline
		d.Arg = string(key[len(directivePrefixTimeline):])
		return d, true
	}

	return Directive{}, false
}

// internLowerString lowercases raw and reuses known strings.
//
// Takes raw (string) which is the tag or identifier name to normalise.
//
// Returns string which holds the lowercase name.
func internLowerString(raw string) string {
	if len(raw) <= lowerBufferSize {
		var buffer [lowerBufferSize]byte
		isASCII := true
		for index := range len(raw) {
			ch := raw[index]
			if ch >= utf8.RuneSelf {
				isASCII = false
				break
			}
			if ch >= 'A' && ch <= 'Z' {
				ch += 'a' - 'A'
			}
			buffer[index] = ch
		}
		if isASCII {
			return internBytes(buffer[:len(raw)])
		}
	}
	lower := strings.ToLower(raw)
	if interned, ok := internedStrings[lower]; ok {
		return interned
	}
	return lower
}

// checkSourceSize refuses a source too large for 32-bit positions.
//
// Takes size (int) which is the source length in bytes.
//
// Returns error which wraps ErrSourceTooLarge when size is math.MaxInt32 or more.
func checkSourceSize(size int) error {
	if size > maxSourceBytes {
		return fmt.Errorf("%d bytes: %w", size, ErrSourceTooLarge)
	}
	return nil
}
