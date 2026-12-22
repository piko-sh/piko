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

package htmllexer

import (
	"bytes"
	"fmt"
)

const (
	// maxForeignDepth caps how many elements with the root's name may nest inside an <svg>
	// or <math> block. Past it the lexer stops looking for the closing tag, runs the block
	// to the end of the source and reports ErrUnterminatedForeignContent.
	maxForeignDepth = 4096
)

var (
	// foreignObjectTagName holds the lowercase name of the SVG element whose content is
	// HTML.
	foreignObjectTagName = []byte("foreignobject")

	// annotationXMLTagName holds the lowercase name of the MathML element whose content is
	// HTML when its encoding attribute names an HTML type.
	annotationXMLTagName = []byte("annotation-xml")

	// encodingAttributeName holds the name of the attribute that gives the encoding of an
	// <annotation-xml> element.
	encodingAttributeName = []byte("encoding")

	// htmlEncodingValues holds the encoding values that make an <annotation-xml> element
	// an HTML integration point.
	htmlEncodingValues = [...][]byte{[]byte("text/html"), []byte("application/xhtml+xml")}

	// tagCloseSequence holds the '>' that ends a tag, bogus comment or processing
	// instruction.
	tagCloseSequence = []byte{angleBracketClose}

	// cdataCloseSequence holds the "]]>" sequence that ends a CDATA section.
	cdataCloseSequence = []byte("]]>")

	// commentDashSequence holds the "--" sequence that starts a comment close.
	commentDashSequence = []byte("--")
)

// foreignScan holds the state of one scan through an <svg> or <math> block.
type foreignScan struct {
	// rootName holds the tag name of the element that opened the block.
	rootName []byte

	// depth counts the open elements that share the root's name, the root included.
	depth int

	// foreignObjectDepth counts the open <foreignObject> elements.
	foreignObjectDepth int

	// annotationDepth counts the open <annotation-xml> elements.
	annotationDepth int

	// htmlAnnotationLevel holds the annotationDepth at which the outermost open HTML
	// <annotation-xml> element began, or zero when none is open.
	htmlAnnotationLevel int

	// tooDeep is true when depth went past maxForeignDepth.
	tooDeep bool
}

// foreignTagEnd describes how the markup of a tag inside foreign content ended.
type foreignTagEnd struct {
	// closed is true when a '>' ended the tag before the end of the source.
	closed bool

	// selfClosing is true when the tag ended with "/>".
	selfClosing bool

	// htmlEncoding is true when the tag has an encoding attribute that names an HTML type.
	htmlEncoding bool
}

// identifyTagOpening classifies the markup starting at '<' without consuming any bytes.
//
// Returns tagOpeningKind which indicates the type of markup, or tagOpeningNone if the '<'
// is not the start of any recognised markup.
func (l *Lexer) identifyTagOpening() tagOpeningKind {
	if l.isStartTagOpening() {
		return tagOpeningStartTag
	}

	if l.isEndTagOpening() {
		return tagOpeningEndTag
	}

	if l.isCommentOpening() {
		return tagOpeningComment
	}

	if l.isCDATAOpening() {
		return tagOpeningCDATA
	}

	if l.isDoctypeOpening() {
		return tagOpeningDoctype
	}

	if l.isMarkupDeclarationOpening() {
		return tagOpeningMarkupDeclaration
	}

	if l.isProcessingInstructionOpening() {
		return tagOpeningProcessingInstr
	}

	return tagOpeningNone
}

// dispatchTagOpening routes to the correct parser for the identified tag opening kind.
//
// Takes kind (tagOpeningKind) which specifies the type of tag opening to dispatch.
//
// Returns TokenType which indicates the kind of token produced by the parser.
func (l *Lexer) dispatchTagOpening(kind tagOpeningKind) TokenType {
	switch kind {
	case tagOpeningStartTag:
		return l.parseStartTag()
	case tagOpeningEndTag:
		return l.parseEndTag()
	case tagOpeningComment:
		return l.parseComment()
	case tagOpeningCDATA:
		return l.parseCDATA()
	case tagOpeningDoctype:
		return l.parseDoctype()
	case tagOpeningMarkupDeclaration, tagOpeningProcessingInstr:
		return l.parseBogusComment()
	default:
		l.advanceOne()

		return l.nextContent()
	}
}

// isStartTagOpening checks for < followed by an ASCII letter.
//
// Returns bool which indicates true when the cursor is at a start tag opening.
func (l *Lexer) isStartTagOpening() bool {
	return l.peek(1) != forwardSlash && isASCIILetter(l.peek(1))
}

// isEndTagOpening checks for </ followed by an ASCII letter.
//
// Returns bool which indicates true when the cursor is at an end tag opening.
func (l *Lexer) isEndTagOpening() bool {
	return l.peek(1) == forwardSlash && isASCIILetter(l.peek(2))
}

// isCommentOpening checks for the <!-- sequence.
//
// Returns bool which indicates true when the cursor is at a comment opening.
func (l *Lexer) isCommentOpening() bool {
	return l.peek(1) == exclamationMark &&
		l.peek(2) == hyphenMinus &&
		l.peek(commentOpenLength-1) == hyphenMinus
}

// isCDATAOpening checks for the <![CDATA[ sequence.
//
// Returns bool which indicates true when the cursor is at a CDATA opening.
func (l *Lexer) isCDATAOpening() bool {
	if l.peek(1) != exclamationMark || l.peek(2) != '[' {
		return false
	}

	remaining := l.source[l.cursor:]
	cdataPrefix := []byte("<![CDATA[")

	return len(remaining) >= len(cdataPrefix) &&
		bytes.Equal(remaining[:len(cdataPrefix)], cdataPrefix)
}

// isDoctypeOpening checks for <!DOCTYPE (case-insensitive).
//
// Returns bool which indicates true when the cursor is at a DOCTYPE opening.
func (l *Lexer) isDoctypeOpening() bool {
	if l.peek(1) != exclamationMark {
		return false
	}

	remaining := l.source[l.cursor+2:]
	if len(remaining) < doctypeKeywordLength {
		return false
	}

	return bytes.EqualFold(remaining[:doctypeKeywordLength], []byte("DOCTYPE"))
}

// isMarkupDeclarationOpening checks for <! that is not a comment, CDATA, or doctype.
//
// Returns bool which indicates true when the cursor is at a markup declaration opening.
func (l *Lexer) isMarkupDeclarationOpening() bool {
	return l.peek(1) == exclamationMark
}

// isProcessingInstructionOpening checks for <?.
//
// Returns bool which indicates true when the cursor is at a processing instruction
// opening.
func (l *Lexer) isProcessingInstructionOpening() bool {
	return l.peek(1) == questionMark
}

// parseStartTag reads a start tag name, classifies it, and returns the appropriate token
// type.
//
// Returns TokenType which indicates the kind of token produced.
func (l *Lexer) parseStartTag() TokenType {
	l.advanceOne()
	nameStart := l.cursor

	l.scanTagName()

	l.text = l.source[nameStart:l.cursor]

	tagKind := classifyTagName(l.text)

	if tagKind == foreignTagSVG {
		return l.parseForeignContent(SVGToken)
	}

	if tagKind == foreignTagMath {
		return l.parseForeignContent(MathToken)
	}

	if tagKind != foreignTagNone {
		l.rawTextTag = tagKindToRawText(tagKind)
	}

	l.insideTag = true
	l.finaliseToken()

	return StartTagToken
}

// parseEndTag reads a closing tag name and consumes through the closing >.
//
// Returns TokenType which is always EndTagToken.
func (l *Lexer) parseEndTag() TokenType {
	l.advanceCursor(2)
	nameStart := l.cursor

	for !l.atEnd() && l.source[l.cursor] != angleBracketClose {
		l.advanceOne()
	}

	nameEnd := l.cursor

	for nameEnd > nameStart && isHTMLWhitespace(l.source[nameEnd-1]) {
		nameEnd--
	}

	l.text = l.source[nameStart:nameEnd]

	if !l.atEnd() && l.source[l.cursor] == angleBracketClose {
		l.advanceOne()
	}

	l.finaliseToken()

	return EndTagToken
}

// parseComment consumes an HTML comment from <!-- through --> or --!>.
//
// Returns TokenType which is always CommentToken.
func (l *Lexer) parseComment() TokenType {
	l.advanceCursor(commentOpenLength)
	contentStart := l.cursor

	for !l.atEnd() {
		if l.matchesCommentClose() {
			l.text = l.source[contentStart:l.cursor]
			l.advanceCursor(commentCloseLength)
			l.finaliseToken()

			return CommentToken
		}

		if l.matchesBangCommentClose() {
			l.text = l.source[contentStart:l.cursor]
			l.advanceCursor(bangCommentCloseLength)
			l.finaliseToken()

			return CommentToken
		}

		l.advanceOne()
	}

	l.text = l.source[contentStart:l.cursor]
	l.finaliseToken()

	return CommentToken
}

// matchesBangCommentClose checks whether the cursor is at a --!> sequence.
//
// Returns bool which indicates true when the cursor is at the --!> sequence.
func (l *Lexer) matchesBangCommentClose() bool {
	return l.peek(0) == hyphenMinus &&
		l.peek(1) == hyphenMinus &&
		l.peek(2) == exclamationMark &&
		l.peek(bangCommentCloseLength-1) == angleBracketClose
}

// parseCDATA consumes a <![CDATA[...]]> section and returns it as TextToken.
//
// Returns TokenType which is always TextToken.
func (l *Lexer) parseCDATA() TokenType {
	l.advanceCursor(cdataPrefixLength)
	contentStart := l.cursor

	for !l.atEnd() {
		if l.peek(0) == ']' && l.peek(1) == ']' && l.peek(2) == angleBracketClose {
			l.text = l.source[contentStart:l.cursor]
			l.advanceCursor(cdataCloseLength)
			l.finaliseToken()

			return TextToken
		}

		l.advanceOne()
	}

	l.text = l.source[contentStart:l.cursor]
	l.finaliseToken()

	return TextToken
}

// parseDoctype consumes a <!DOCTYPE ...> declaration silently and continues scanning for
// the next real token.
//
// Returns TokenType which indicates the kind of token produced after the DOCTYPE.
func (l *Lexer) parseDoctype() TokenType {
	for !l.atEnd() && l.source[l.cursor] != angleBracketClose {
		l.advanceOne()
	}

	if !l.atEnd() {
		l.advanceOne()
	}

	return l.nextContent()
}

// parseBogusComment consumes a bogus comment (<?...> or <!...>) and returns it as
// CommentToken.
//
// Returns TokenType which is always CommentToken.
func (l *Lexer) parseBogusComment() TokenType {
	l.advanceCursor(2)
	contentStart := l.cursor

	for !l.atEnd() && l.source[l.cursor] != angleBracketClose {
		l.advanceOne()
	}

	l.text = l.source[contentStart:l.cursor]

	if !l.atEnd() {
		l.advanceOne()
	}

	l.finaliseToken()

	return CommentToken
}

// parseRawText consumes raw text content until the matching closing tag.
//
// Raw-text mode is opaque: only `</tagname` followed by an HTML5 end-tag boundary
// character (whitespace, `>`, or `/`) ends the block. Sequences that look meaningful in
// normal HTML (`<!--`, `<![CDATA[`, nested `<tagname>` openings) are treated as plain
// bytes, because no embedded language we support (JavaScript, TypeScript, Go, CSS, plain
// text) uses HTML-style comments or CDATA sections.
//
// This deliberately diverges from HTML5's "script data escaped" state, which would let
// `<!-- ... </script> ... -->` keep the script open. That legacy behaviour exists for
// 1990s "hide JS from old browsers" patterns and has no modern callers; treating script
// content as opaque matches every script language's lexer and matches HTML5 RAWTEXT
// semantics for `<style>`, `<textarea>`, and `<title>`.
//
// Takes contentStart (int) which specifies the byte offset where the raw text content
// began.
//
// Returns TokenType which indicates the kind of token produced.
func (l *Lexer) parseRawText(contentStart int) TokenType {
	closingTag := rawTextTagNames[l.rawTextTag]

	for !l.atEnd() {
		if !l.isClosingTagForRawText(closingTag) {
			l.advanceOne()

			continue
		}

		if contentStart == l.cursor {
			l.rawTextTag = rawTextNone

			return l.nextContent()
		}

		return l.emitRawText(contentStart)
	}

	if contentStart == l.cursor {
		l.rawTextTag = rawTextNone
		l.finaliseToken()

		return ErrorToken
	}

	return l.emitRawText(contentStart)
}

// isClosingTagForRawText checks whether the cursor is at a closing tag that matches the
// given tag name (case-insensitive) and is followed by an HTML5 end-tag boundary
// character: whitespace, `>`, or `/`. The boundary check prevents false matches like
// `</scripttype>` ending a `<script>` block.
//
// Takes tagName ([]byte) which specifies the expected tag name to match against.
//
// Returns bool which indicates true when a matching closing tag is found at the cursor.
func (l *Lexer) isClosingTagForRawText(tagName []byte) bool {
	if l.peek(0) != angleBracketOpen {
		return false
	}

	if l.peek(1) != forwardSlash {
		return false
	}

	remaining := l.source[l.cursor+2:]
	if len(remaining) < len(tagName) {
		return false
	}

	if !bytes.EqualFold(remaining[:len(tagName)], tagName) {
		return false
	}

	if len(remaining) == len(tagName) {
		return true
	}
	return isEndTagBoundary(remaining[len(tagName)])
}

// isEndTagBoundary reports whether the given byte is a valid HTML5 end-tag boundary
// character: whitespace (per isHTMLWhitespace), `>`, or `/`.
//
// Takes b (byte) which is the byte that follows a tag name.
//
// Returns bool which indicates true when b is a valid end-tag terminator.
func isEndTagBoundary(b byte) bool {
	return b == angleBracketClose || b == forwardSlash || isHTMLWhitespace(b)
}

// matchesCommentClose checks whether the cursor is at a --> sequence.
//
// Returns bool which indicates true when the cursor is at the --> sequence.
func (l *Lexer) matchesCommentClose() bool {
	return l.peek(0) == hyphenMinus &&
		l.peek(1) == hyphenMinus &&
		l.peek(2) == angleBracketClose
}

// parseAttribute reads an attribute name and optional value from within a start tag.
//
// Returns TokenType which is always AttributeToken.
func (l *Lexer) parseAttribute() TokenType {
	nameStart := l.cursor

	l.scanAttributeName()

	nameEnd := l.cursor
	l.text = l.source[nameStart:nameEnd]

	l.skipWhitespace()

	if l.atEnd() || l.source[l.cursor] != equalsSign {
		l.finaliseToken()

		return AttributeToken
	}

	l.parseAttributeValue()
	l.finaliseToken()

	return AttributeToken
}

// parseAttributeValue reads the value portion of an attribute after the '=' sign. Handles
// quoted (double or single), and unquoted values.
func (l *Lexer) parseAttributeValue() {
	l.advanceOne()
	l.skipWhitespace()

	if l.atEnd() {
		return
	}

	l.attributeValueStart = l.cursor
	current := l.source[l.cursor]

	if current == doubleQuote || current == singleQuote {
		l.parseQuotedAttributeValue(current)

		return
	}

	l.parseUnquotedAttributeValue()
}

// parseQuotedAttributeValue reads a quoted attribute value, consuming the opening and
// closing delimiter.
//
// Takes delimiter (byte) which specifies the quote character that delimits the value.
func (l *Lexer) parseQuotedAttributeValue(delimiter byte) {
	valueStart := l.cursor
	l.advanceOne()

	for !l.atEnd() && l.source[l.cursor] != delimiter {
		l.advanceOne()
	}

	if !l.atEnd() {
		l.advanceOne()
	}

	l.attributeValue = l.source[valueStart:l.cursor]
}

// parseUnquotedAttributeValue reads an unquoted attribute value until whitespace or >.
func (l *Lexer) parseUnquotedAttributeValue() {
	valueStart := l.cursor

	for !l.atEnd() {
		current := l.source[l.cursor]
		if isHTMLWhitespace(current) || current == angleBracketClose {
			break
		}

		l.advanceOne()
	}

	l.attributeValue = l.source[valueStart:l.cursor]
}

// parseForeignContent consumes an entire SVG or Math element including all nested content
// and the closing tag.
//
// The scan follows the HTML rules closely enough to find the right closing tag:
//   - A '<' starts markup only when an ASCII letter, '/', '!' or '?' follows it, so "1 < 2"
//     in character data stays text.
//   - A quote delimits an attribute value only where the value starts. Quotes in character
//     data and inside unquoted values are ordinary characters.
//   - Comments, CDATA sections, bogus comments and processing instructions are skipped
//     whole.
//   - Elements with the same name as the root nest, and only the matching end tag closes
//     the block. A self-closing root ends the block at once.
//   - Inside <foreignObject> or an HTML <annotation-xml>, raw text elements such as
//     <style> and <script> are skipped to their own end tag.
//
// When the source ends before the closing tag, the block runs to the end of the source and
// Err reports ErrUnterminatedForeignContent. The scan is a single forward pass, so it is
// linear in the size of the block.
//
// Takes tokenType (TokenType) which specifies whether to emit SVGToken or MathToken.
//
// Returns TokenType which holds the token type passed as tokenType.
func (l *Lexer) parseForeignContent(tokenType TokenType) TokenType {
	blockStart := l.tokenStartOffset
	scan := foreignScan{
		rootName:            l.text,
		depth:               1,
		foreignObjectDepth:  0,
		annotationDepth:     0,
		htmlAnnotationLevel: 0,
		tooDeep:             false,
	}

	if rootEnd := l.scanForeignTagMarkup(false); rootEnd.selfClosing {
		scan.depth = 0
	}

	for scan.depth > 0 && !l.atEnd() {
		l.scanForeignNext(&scan)
	}

	if scan.depth > 0 {
		l.err = l.unterminatedForeignError(&scan)
	}

	l.text = l.source[blockStart:l.cursor]
	l.insideTag = false
	l.finaliseToken()

	return tokenType
}

// scanForeignNext advances the cursor to the next '<' inside foreign content and consumes
// the markup it starts, or the '<' alone when it starts no markup.
//
// Takes scan (*foreignScan) which holds the nesting state of the block.
func (l *Lexer) scanForeignNext(scan *foreignScan) {
	next := bytes.IndexByte(l.source[l.cursor:], angleBracketOpen)
	if next == -1 {
		l.advanceToEnd()

		return
	}

	l.advanceCursor(next)

	switch following := l.peek(1); {
	case isASCIILetter(following):
		l.scanForeignStartTag(scan)
	case following == forwardSlash:
		l.scanForeignEndTag(scan)
	case following == exclamationMark:
		l.skipForeignDeclaration()
	case following == questionMark:
		l.skipPastSequence(2, tagCloseSequence)
	default:
		l.advanceOne()
	}
}

// scanForeignStartTag consumes a start tag inside foreign content and updates the
// nesting state.
//
// Takes scan (*foreignScan) which holds the nesting state of the block.
func (l *Lexer) scanForeignStartTag(scan *foreignScan) {
	l.advanceOne()
	nameStart := l.cursor
	l.scanTagName()
	name := l.source[nameStart:l.cursor]

	isAnnotation := bytes.EqualFold(name, annotationXMLTagName)
	tagEnd := l.scanForeignTagMarkup(isAnnotation)
	if !tagEnd.closed || tagEnd.selfClosing {
		return
	}

	switch {
	case bytes.EqualFold(name, scan.rootName):
		scan.depth++
		if scan.depth > maxForeignDepth {
			scan.tooDeep = true
			l.advanceToEnd()
		}
	case bytes.EqualFold(name, foreignObjectTagName):
		scan.foreignObjectDepth++
	case isAnnotation:
		scan.openAnnotation(tagEnd.htmlEncoding)
	case scan.insideIntegrationPoint():
		l.skipIntegrationRawText(name)
	}
}

// scanForeignEndTag consumes an end tag inside foreign content and updates the nesting
// state. A "</" that is not followed by a letter is skipped as a bogus comment.
//
// Takes scan (*foreignScan) which holds the nesting state of the block.
func (l *Lexer) scanForeignEndTag(scan *foreignScan) {
	if !isASCIILetter(l.peek(2)) {
		l.skipPastSequence(2, tagCloseSequence)

		return
	}

	l.advanceCursor(2)
	nameStart := l.cursor
	l.scanTagName()
	name := l.source[nameStart:l.cursor]

	if !l.scanForeignTagMarkup(false).closed {
		return
	}

	switch {
	case bytes.EqualFold(name, scan.rootName):
		scan.depth--
	case bytes.EqualFold(name, foreignObjectTagName):
		scan.foreignObjectDepth = max(scan.foreignObjectDepth-1, 0)
	case bytes.EqualFold(name, annotationXMLTagName):
		scan.closeAnnotation()
	}
}

// scanForeignTagMarkup consumes the rest of a tag inside foreign content after its name,
// up to and including the '>' that ends it.
//
// Takes wantEncoding (bool) which asks the scan to check for an encoding attribute that
// names an HTML type.
//
// Returns foreignTagEnd which describes how the tag ended.
func (l *Lexer) scanForeignTagMarkup(wantEncoding bool) foreignTagEnd {
	var tagEnd foreignTagEnd

	for !l.atEnd() {
		switch current := l.source[l.cursor]; {
		case isHTMLWhitespace(current):
			l.advanceOne()
		case current == angleBracketClose:
			l.advanceOne()
			tagEnd.closed = true

			return tagEnd
		case current == forwardSlash && l.peek(1) == angleBracketClose:
			l.advanceCursor(2)
			tagEnd.closed = true
			tagEnd.selfClosing = true

			return tagEnd
		case current == forwardSlash:
			l.advanceOne()
		default:
			name, value := l.scanForeignAttribute()
			if wantEncoding && isHTMLEncodingAttribute(name, value) {
				tagEnd.htmlEncoding = true
			}
		}
	}

	return tagEnd
}

// scanForeignAttribute consumes one attribute of a tag inside foreign content. The cursor
// must be on the first byte of the attribute name.
//
// Returns name ([]byte) which holds the attribute name.
// Returns value ([]byte) which holds the attribute value without quotes, or nil when the
// attribute has no value.
func (l *Lexer) scanForeignAttribute() (name []byte, value []byte) {
	nameStart := l.cursor
	l.advanceOne()

	for !l.atEnd() && !isForeignAttributeNameEnd(l.source[l.cursor]) {
		l.advanceOne()
	}

	name = l.source[nameStart:l.cursor]

	l.skipWhitespace()

	if l.atEnd() || l.source[l.cursor] != equalsSign {
		return name, nil
	}

	l.advanceOne()
	l.skipWhitespace()

	return name, l.scanForeignAttributeValue()
}

// scanForeignAttributeValue consumes an attribute value inside foreign content. A quote
// opens a quoted value only as the first byte of the value; inside an unquoted value a
// quote is an ordinary character.
//
// Returns []byte which holds the value without quotes. An unterminated quoted value runs
// to the end of the source.
func (l *Lexer) scanForeignAttributeValue() []byte {
	if l.atEnd() {
		return nil
	}

	quote := l.source[l.cursor]
	if quote != doubleQuote && quote != singleQuote {
		valueStart := l.cursor
		for !l.atEnd() && !isHTMLWhitespace(l.source[l.cursor]) && l.source[l.cursor] != angleBracketClose {
			l.advanceOne()
		}

		return l.source[valueStart:l.cursor]
	}

	valueStart := l.cursor + 1
	closing := bytes.IndexByte(l.source[valueStart:], quote)
	if closing == -1 {
		l.advanceToEnd()

		return l.source[valueStart:]
	}

	l.advanceCursor(closing + 2)

	return l.source[valueStart : valueStart+closing]
}

// skipForeignDeclaration consumes the markup starting with "<!" inside foreign content: a
// comment, a CDATA section, or a bogus comment that ends at the next '>'.
func (l *Lexer) skipForeignDeclaration() {
	switch {
	case l.isCommentOpening():
		l.skipForeignComment()
	case l.isCDATAOpening():
		l.skipPastSequence(cdataPrefixLength, cdataCloseSequence)
	default:
		l.skipPastSequence(2, tagCloseSequence)
	}
}

// skipForeignComment consumes a comment inside foreign content. The empty comments
// "<!-->" and "<!--->" are complete, and "-->" or "--!>" ends any other comment. An
// unterminated comment runs to the end of the source.
func (l *Lexer) skipForeignComment() {
	if l.peek(commentOpenLength) == angleBracketClose {
		l.advanceCursor(commentOpenLength + 1)

		return
	}

	if l.peek(commentOpenLength) == hyphenMinus && l.peek(commentOpenLength+1) == angleBracketClose {
		l.advanceCursor(commentOpenLength + 2)

		return
	}

	searchFrom := l.cursor + commentOpenLength

	for {
		found := bytes.Index(l.source[searchFrom:], commentDashSequence)
		if found == -1 {
			l.advanceToEnd()

			return
		}

		closeStart := searchFrom + found + len(commentDashSequence)
		if closeLength := commentCloseAfterDashes(l.source[closeStart:]); closeLength > 0 {
			l.advanceCursor(closeStart + closeLength - l.cursor)

			return
		}

		searchFrom += found + 1
	}
}

// skipIntegrationRawText consumes the content of an HTML raw text element that opened
// inside <foreignObject> or an HTML <annotation-xml>, up to but not including its end
// tag. Names that are not raw text elements consume nothing.
//
// Takes name ([]byte) which holds the name of the element that just opened.
func (l *Lexer) skipIntegrationRawText(name []byte) {
	rawKind := tagKindToRawText(classifyTagName(name))
	if rawKind == rawTextNone || rawKind == rawTextPlaintext {
		return
	}

	closingTag := rawTextTagNames[rawKind]

	for !l.atEnd() {
		next := bytes.IndexByte(l.source[l.cursor:], angleBracketOpen)
		if next == -1 {
			l.advanceToEnd()

			return
		}

		l.advanceCursor(next)

		if l.isClosingTagForRawText(closingTag) {
			return
		}

		l.advanceOne()
	}
}

// skipPastSequence advances the cursor past the first closer found after the opener at
// the cursor, or to the end of the source when there is none.
//
// Takes openLength (int) which is the byte length of the opener to step over first.
// Takes closer ([]byte) which is the sequence that ends the construct.
func (l *Lexer) skipPastSequence(openLength int, closer []byte) {
	searchFrom := min(l.cursor+openLength, len(l.source))

	found := bytes.Index(l.source[searchFrom:], closer)
	if found == -1 {
		l.advanceToEnd()

		return
	}

	l.advanceCursor(searchFrom + found + len(closer) - l.cursor)
}

// advanceToEnd moves the cursor to the end of the source.
func (l *Lexer) advanceToEnd() {
	l.advanceCursor(len(l.source) - l.cursor)
}

// unterminatedForeignError builds the error reported when a foreign block has no closing
// tag before the end of the source.
//
// Takes scan (*foreignScan) which holds the final state of the block.
//
// Returns error which wraps ErrUnterminatedForeignContent with the tag name and the
// position where the block starts.
func (l *Lexer) unterminatedForeignError(scan *foreignScan) error {
	if scan.tooDeep {
		return fmt.Errorf("%w: <%s> at line %d, column %d: %w (limit %d)",
			ErrUnterminatedForeignContent, scan.rootName, l.tokenLine, l.tokenColumn,
			errForeignContentTooDeep, maxForeignDepth)
	}

	return fmt.Errorf("%w: <%s> at line %d, column %d has no closing tag",
		ErrUnterminatedForeignContent, scan.rootName, l.tokenLine, l.tokenColumn)
}

// openAnnotation records an <annotation-xml> start tag.
//
// Takes htmlEncoding (bool) which is true when the element's encoding attribute names an
// HTML type, which makes it an HTML integration point.
func (s *foreignScan) openAnnotation(htmlEncoding bool) {
	s.annotationDepth++
	if htmlEncoding && s.htmlAnnotationLevel == 0 {
		s.htmlAnnotationLevel = s.annotationDepth
	}
}

// closeAnnotation records an </annotation-xml> end tag.
func (s *foreignScan) closeAnnotation() {
	if s.annotationDepth == 0 {
		return
	}

	if s.annotationDepth == s.htmlAnnotationLevel {
		s.htmlAnnotationLevel = 0
	}

	s.annotationDepth--
}

// insideIntegrationPoint reports whether the scan is inside an element whose content is
// HTML rather than foreign content.
//
// Returns bool which is true inside <foreignObject> or an HTML <annotation-xml>.
func (s *foreignScan) insideIntegrationPoint() bool {
	return s.foreignObjectDepth > 0 || s.htmlAnnotationLevel > 0
}

// scanTagName advances the cursor past a tag name (ASCII letters, digits, hyphens, and
// colons).
func (l *Lexer) scanTagName() {
	for !l.atEnd() {
		current := l.source[l.cursor]
		if isHTMLWhitespace(current) ||
			current == angleBracketClose ||
			current == forwardSlash {
			break
		}

		l.advanceOne()
	}
}

// scanAttributeName advances the cursor past an attribute name.
//
// When a forward slash is encountered, scanning stops only if it is immediately followed
// by '>' (the self-closing '/>' sequence). A standalone '/' is consumed as part of the
// attribute name to avoid producing zero-length names on stray slashes, which would cause
// an infinite loop.
func (l *Lexer) scanAttributeName() {
	for !l.atEnd() {
		current := l.source[l.cursor]
		if isHTMLWhitespace(current) ||
			current == equalsSign ||
			current == angleBracketClose {
			break
		}

		if current == forwardSlash && l.peek(1) == angleBracketClose {
			break
		}

		l.advanceOne()
	}
}

// specialTagEntry pairs a tag name with its classification.
type specialTagEntry struct {
	// name holds the lowercase tag name bytes used for case-insensitive matching.
	name []byte

	// kind holds the classification of this tag as foreign content or raw text.
	kind tagKindType
}

var (
	// specialTagsByLength indexes tag candidates by their byte length, so classifyTagName
	// can jump directly to the right bucket without scanning irrelevant entries. The array
	// is sized to cover the longest special tag name (plaintext = 9 bytes), so index 0-9 are
	// valid.
	specialTagsByLength = [10][]specialTagEntry{
		3: {{name: []byte("svg"), kind: foreignTagSVG}, {name: []byte("xmp"), kind: rawTagXmp}},
		4: {{name: []byte("math"), kind: foreignTagMath}},
		5: {{name: []byte("style"), kind: rawTagStyle}, {name: []byte("title"), kind: rawTagTitle}},
		6: {{name: []byte("script"), kind: rawTagScript}, {name: []byte("iframe"), kind: rawTagIframe}},
		8: {{name: []byte("textarea"), kind: rawTagTextarea}},
		9: {{name: []byte("plaintext"), kind: rawTagPlaintext}},
	}
)

// classifyTagName checks whether a tag name is a special element (foreign content or raw
// text) using a length-indexed lookup to minimise comparisons.
//
// Takes name ([]byte) which specifies the tag name bytes to classify.
//
// Returns tagKindType which indicates the classification of the tag.
func classifyTagName(name []byte) tagKindType {
	length := len(name)
	if length >= len(specialTagsByLength) {
		return foreignTagNone
	}

	for i := range specialTagsByLength[length] {
		if bytes.EqualFold(name, specialTagsByLength[length][i].name) {
			return specialTagsByLength[length][i].kind
		}
	}

	return foreignTagNone
}

// tagKindToRawText converts a tagKindType to the corresponding rawTextKind.
//
// Takes kind (tagKindType) which specifies the tag classification to convert.
//
// Returns rawTextKind which holds the corresponding raw text element kind.
func tagKindToRawText(kind tagKindType) rawTextKind {
	switch kind {
	case rawTagScript:
		return rawTextScript
	case rawTagStyle:
		return rawTextStyle
	case rawTagTextarea:
		return rawTextTextarea
	case rawTagTitle:
		return rawTextTitle
	case rawTagXmp:
		return rawTextXmp
	case rawTagIframe:
		return rawTextIframe
	case rawTagPlaintext:
		return rawTextPlaintext
	default:
		return rawTextNone
	}
}

// isASCIILetter reports whether b is an ASCII letter (a-z or A-Z).
//
// Takes b (byte) which specifies the byte to test.
//
// Returns bool which indicates true when b is an ASCII letter.
func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

var (
	// htmlWhitespace is a compile-time lookup table for HTML whitespace bytes.
	htmlWhitespace = [256]bool{
		' ':  true,
		'\t': true,
		'\n': true,
		'\r': true,
		'\f': true,
	}
)

// isHTMLWhitespace reports whether b is an HTML whitespace character (space, tab,
// newline, carriage return, or form feed).
//
// Takes b (byte) which specifies the byte to test.
//
// Returns bool which indicates true when b is an HTML whitespace character.
func isHTMLWhitespace(b byte) bool {
	return htmlWhitespace[b]
}

// isForeignAttributeNameEnd reports whether b ends an attribute name inside foreign
// content.
//
// Takes b (byte) which specifies the byte to test.
//
// Returns bool which is true for whitespace, '/', '>' and '='.
func isForeignAttributeNameEnd(b byte) bool {
	return isHTMLWhitespace(b) || b == forwardSlash || b == angleBracketClose || b == equalsSign
}

// isHTMLEncodingAttribute reports whether an attribute is an encoding attribute whose
// value names an HTML type.
//
// Takes name ([]byte) which holds the attribute name.
// Takes value ([]byte) which holds the attribute value without quotes.
//
// Returns bool which is true when the attribute makes an <annotation-xml> element an HTML
// integration point.
func isHTMLEncodingAttribute(name, value []byte) bool {
	if !bytes.EqualFold(name, encodingAttributeName) {
		return false
	}

	for _, encoding := range htmlEncodingValues {
		if bytes.EqualFold(value, encoding) {
			return true
		}
	}

	return false
}

// commentCloseAfterDashes returns the number of bytes after a "--" that complete a
// comment close.
//
// Takes rest ([]byte) which holds the bytes that follow the "--".
//
// Returns int which is 1 for "-->", 2 for "--!>", or 0 when the dashes do not close the
// comment.
func commentCloseAfterDashes(rest []byte) int {
	if len(rest) >= 1 && rest[0] == angleBracketClose {
		return 1
	}

	if len(rest) >= 2 && rest[0] == exclamationMark && rest[1] == angleBracketClose {
		return 2
	}

	return 0
}
