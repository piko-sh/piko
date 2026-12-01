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

package sfcparser

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"piko.sh/piko/internal/htmllexer"
)

const (
	// tagNameTemplate is the HTML tag name for Piko template blocks.
	tagNameTemplate = "template"

	// tagNameScript is the tag name for script blocks in SFC files.
	tagNameScript = "script"

	// tagNameStyle is the tag name for style blocks in Piko SFC files.
	tagNameStyle = "style"

	// tagNameI18n is the tag name for i18n blocks in SFC files.
	tagNameI18n = "i18n"

	// tagNameTimeline is the tag name for piko:timeline blocks in SFC files.
	tagNameTimeline = "piko:timeline"

	// commentOpenSequence opens an HTML comment.
	commentOpenSequence = "<!--"

	// commentCloseSequence closes an HTML comment.
	commentCloseSequence = "-->"

	// bangCommentCloseSequence is the alternative closing sequence the lexer accepts for an
	// HTML comment.
	bangCommentCloseSequence = "--!>"

	// bangClosedCommentMinimum is the shortest comment that can be closed by
	// bangCommentCloseSequence without the two delimiters overlapping.
	bangClosedCommentMinimum = len(commentOpenSequence) + len(bangCommentCloseSequence)
)

// parser processes HTML tokens and builds a structured parse result.
type parser struct {
	// result holds the parsed template, script, and style blocks.
	result *ParseResult

	// lexer tokenises HTML input for parsing. Held by value so it lives inside the parser's
	// heap allocation rather than as a separate allocation.
	lexer htmllexer.Lexer

	// unclosedCommentFound suppresses a second unclosed-block error for the same
	// unterminated comment.
	unclosedCommentFound bool

	// skipNestableContent omits the bodies of template, i18n and timeline blocks.
	skipNestableContent bool

	// templateSkipped records that the first nonempty template was skipped so later
	// templates are ignored.
	templateSkipped bool
}

// blockTag names a block the parser handles.
type blockTag uint8

const (
	// blockTagNone is a tag the parser does not handle.
	blockTagNone blockTag = iota

	// blockTagTemplate is a template block.
	blockTagTemplate

	// blockTagScript is a script block.
	blockTagScript

	// blockTagStyle is a style block.
	blockTagStyle

	// blockTagI18n is an i18n block.
	blockTagI18n

	// blockTagTimeline is a piko:timeline block.
	blockTagTimeline
)

// parse processes the token stream and returns the parsed result.
//
// Returns *ParseResult which contains the parsed output.
// Returns error when an error token is found or tag handling fails.
func (p *parser) parse() (*ParseResult, error) {
	for {
		tt := p.lexer.Next()

		switch tt {
		case htmllexer.ErrorToken:
			return p.handleErrorToken()

		case htmllexer.StartTagToken:
			result, err := p.handleStartTag()
			if err != nil {
				return nil, fmt.Errorf("handling SFC start tag: %w", err)
			}
			if result != nil {
				return result, nil
			}

		case htmllexer.CommentToken:
			p.checkCommentClosed()

		default:
		}
	}
}

// addDiagnostic records a structural problem in the parse result.
//
// Takes message (string) which explains the problem.
// Takes location (Location) which is where the problem starts.
func (p *parser) addDiagnostic(message string, location Location) {
	p.result.Diagnostics = append(p.result.Diagnostics, Diagnostic{Message: message, Location: location})
}

// checkCommentClosed reports the current comment token when it runs to the end of the
// input without a closing sequence.
func (p *parser) checkCommentClosed() {
	raw := p.lexer.SourceBytes()[p.lexer.TokenStart():p.lexer.TokenEnd()]
	if !isUnclosedComment(raw) {
		return
	}
	p.unclosedCommentFound = true
	p.addDiagnostic(
		"comment is never closed with "+commentCloseSequence+", so the rest of the file is treated as part of it",
		Location{Line: p.lexer.TokenLine(), Column: p.lexer.TokenCol()},
	)
}

// reportUnclosedBlock reports a block whose closing tag is never found, unless an
// unclosed comment already explains why.
//
// Takes tagName (string) which is the block's tag name.
// Takes location (Location) which is where the block's start tag begins.
func (p *parser) reportUnclosedBlock(tagName string, location Location) {
	if p.unclosedCommentFound {
		return
	}
	p.addDiagnostic(fmt.Sprintf("<%s> block is never closed with </%s>", tagName, tagName), location)
}

// handleErrorToken processes an error token from the lexer.
//
// Returns *ParseResult which contains the parsed result when the error is EOF or when no
// error occurred.
// Returns error when the lexer encountered an error that is not EOF.
func (p *parser) handleErrorToken() (*ParseResult, error) {
	err := p.lexer.Err()
	if errors.Is(err, io.EOF) {
		return p.result, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lexing SFC input: %w", err)
	}
	return p.result, nil
}

// handleStartTag processes a start tag found during parsing.
//
// Returns *ParseResult which is the parse result when the handler signals EOF.
// Returns error when the tag handler fails.
func (p *parser) handleStartTag() (*ParseResult, error) {
	location := Location{Line: p.lexer.TokenLine(), Column: p.lexer.TokenCol()}
	tagName := p.lexer.Text()

	tag := blockTagOf(tagName)
	if tag == blockTagNone {
		return nil, nil
	}

	err := p.handleBlockTag(tag, location)
	if err == nil {
		return nil, nil
	}
	if errors.Is(err, io.EOF) {
		p.addDiagnostic(fmt.Sprintf("<%s> start tag is never closed with >", bytes.ToLower(tagName)), location)
		return p.result, nil
	}
	return nil, fmt.Errorf("handling SFC tag: %w", err)
}

// handleTemplateTag processes a template tag and stores its content.
//
// Takes location (Location) which specifies where the tag begins.
//
// Returns error when attribute parsing fails.
func (p *parser) handleTemplateTag(location Location) error {
	tagName := tagNameTemplate
	if p.result.Template == "" && !p.templateSkipped {
		attrs, isVoid, err := p.parseAttributes()
		if err != nil {
			return fmt.Errorf("parsing template tag attributes: %w", err)
		}

		p.result.TemplateAttributes = attrs

		if isVoid {
			p.result.TemplateLocation = location
			return nil
		}

		contentLine, contentCol := p.lexer.PositionAt(p.lexer.TokenEnd())
		p.result.TemplateLocation = location
		p.result.TemplateContentLocation = Location{Line: contentLine, Column: contentCol}
		contentStart := p.lexer.TokenEnd()
		p.result.Template = p.extractArbitraryContent(tagName, location)
		p.templateSkipped = p.skipNestableContent && p.lexer.TokenStart() > contentStart
	} else {
		p.consumeAndDiscardContent(tagName, location)
	}
	return nil
}

// handleScriptTag parses a script tag and adds it to the result.
//
// Takes location (Location) which specifies where the script tag starts.
//
// Returns error when the script content cannot be parsed.
func (p *parser) handleScriptTag(location Location) error {
	attrs, content, contentLocation, err := p.parseBlockContent(tagNameScript, location)
	if err != nil {
		return fmt.Errorf("parsing script tag content: %w", err)
	}
	p.result.Scripts = append(p.result.Scripts, Script{
		Content:         content,
		Attributes:      attrs,
		Location:        location,
		ContentLocation: contentLocation,
	})
	return nil
}

// handleStyleTag parses a style tag and adds it to the parse result.
//
// Takes location (Location) which specifies the position of the style tag.
//
// Returns error when the block content cannot be parsed.
func (p *parser) handleStyleTag(location Location) error {
	attrs, content, contentLocation, err := p.parseBlockContent(tagNameStyle, location)
	if err != nil {
		return fmt.Errorf("parsing style tag content: %w", err)
	}
	p.result.Styles = append(p.result.Styles, Style{
		Content:         content,
		Attributes:      attrs,
		Location:        location,
		ContentLocation: contentLocation,
	})
	return nil
}

// handleI18nTag parses an i18n tag and adds it to the result.
//
// Takes location (Location) which specifies where the tag starts.
//
// Returns error when the block content cannot be parsed.
func (p *parser) handleI18nTag(location Location) error {
	attrs, content, contentLocation, err := p.parseBlockContent(tagNameI18n, location)
	if err != nil {
		return fmt.Errorf("parsing i18n tag content: %w", err)
	}
	p.result.I18nBlocks = append(p.result.I18nBlocks, I18nBlock{
		Content:         content,
		Attributes:      attrs,
		Location:        location,
		ContentLocation: contentLocation,
	})
	return nil
}

// handleTimelineTag parses a piko:timeline tag and appends it to the list of timeline
// blocks. Multiple blocks are supported so that each can target a different viewport via
// a media attribute.
//
// Takes location (Location) which specifies where the tag starts.
//
// Returns error when the block content cannot be parsed.
func (p *parser) handleTimelineTag(location Location) error {
	attrs, content, contentLocation, err := p.parseBlockContent(tagNameTimeline, location)
	if err != nil {
		return fmt.Errorf("parsing piko:timeline tag content: %w", err)
	}
	p.result.Timelines = append(p.result.Timelines, TimelineBlock{
		Content:         content,
		Attributes:      attrs,
		Location:        location,
		ContentLocation: contentLocation,
	})
	return nil
}

// parseBlockContent parses attributes and extracts content for a block tag.
//
// Takes tagName (string) which specifies the tag name for content extraction.
// Takes location (Location) which is where the block's start tag begins.
//
// Returns map[string]string which contains the parsed attributes.
// Returns string which holds the extracted content, or empty if the tag has no body.
// Returns Location which marks where the content starts in the source.
// Returns error when attribute parsing fails.
func (p *parser) parseBlockContent(tagName string, location Location) (map[string]string, string, Location, error) {
	attrs, isVoid, err := p.parseAttributes()
	if err != nil {
		return nil, "", Location{}, err
	}

	if isVoid {
		return attrs, "", Location{}, nil
	}

	contentLine, contentCol := p.lexer.PositionAt(p.lexer.TokenEnd())
	contentLocation := Location{Line: contentLine, Column: contentCol}

	return attrs, p.extractArbitraryContent(tagName, location), contentLocation, nil
}

// parseAttributes reads attribute tokens until the tag closes.
//
// Returns map[string]string which contains the parsed attribute key-value pairs.
// Returns bool which is true when the tag is self-closing.
// Returns error when the lexer encounters an error.
func (p *parser) parseAttributes() (map[string]string, bool, error) {
	attrs := make(map[string]string)
	for {
		tt := p.lexer.Next()
		switch tt {
		case htmllexer.AttributeToken:
			key := strings.ToLower(string(p.lexer.Text()))
			value := unquoteAttrVal(p.lexer.AttrVal())
			attrs[key] = value
		case htmllexer.StartTagCloseToken:
			return attrs, false, nil
		case htmllexer.StartTagVoidToken:
			return attrs, true, nil
		case htmllexer.ErrorToken:
			return attrs, true, p.lexer.Err()
		default:
		}
	}
}

// extractArbitraryContent extracts content from inside a tag based on its type.
//
// Takes parentTagName (string) which specifies the containing tag name.
// Takes location (Location) which is where the block's start tag begins.
//
// Returns string which is the extracted content.
func (p *parser) extractArbitraryContent(parentTagName string, location Location) string {
	startOffset := p.lexer.TokenEnd()
	isRawTextElement := parentTagName == tagNameScript || parentTagName == tagNameStyle

	if isRawTextElement {
		return p.extractRawTextContent(parentTagName, startOffset, location)
	}

	if p.skipNestableContent {
		p.consumeAndDiscardContent(parentTagName, location)
		return ""
	}
	return p.extractNestableContent(parentTagName, startOffset, location)
}

// extractRawTextContent reads a script or style up to the first closing tag, even when
// that tag occurs inside a string.
//
// Takes tagName (string) which specifies the tag type (e.g. "script", "style").
// Takes startOffset (int) which indicates where to begin searching in the input.
// Takes location (Location) which is where the block's start tag begins.
//
// Returns string which contains the raw text content of the block.
func (p *parser) extractRawTextContent(tagName string, startOffset int, location Location) string {
	searchBytes := p.lexer.SourceBytes()[startOffset:]
	contentEndOffset := p.findRawTextEndOffset(tagName, startOffset, searchBytes)
	if contentEndOffset == len(p.lexer.SourceBytes()) {
		p.reportUnclosedBlock(tagName, location)
	}
	content := p.lexer.SourceBytes()[startOffset:contentEndOffset]
	p.advanceLexerPastBlock(contentEndOffset)
	return string(content)
}

// findRawTextEndOffset locates the closing tag for a raw text element. It searches for
// the last closing tag before the next opening tag to handle cases where the tag name
// appears in string content.
//
// Takes tagName (string) which specifies the HTML tag name to find.
// Takes startOffset (int) which is the position to calculate the final offset from.
// Takes searchBytes ([]byte) which contains the bytes to search within.
//
// Returns int which is the offset of the closing tag, or the input length if no closing
// tag is found.
func (p *parser) findRawTextEndOffset(tagName string, startOffset int, searchBytes []byte) int {
	endTag := []byte("</" + tagName)
	nextStartTag := []byte("<" + tagName)

	searchEndRange := p.determineSearchRange(searchBytes, nextStartTag)
	endOffsetInSlice := bytes.LastIndex(searchEndRange, endTag)

	if endOffsetInSlice == -1 {
		endOffsetInSlice = bytes.LastIndex(searchBytes, endTag)
	}

	if endOffsetInSlice == -1 {
		return len(p.lexer.SourceBytes())
	}

	return startOffset + endOffsetInSlice
}

// determineSearchRange limits the search to find the closing tag by looking only before
// the next opening tag. This means the correct closing tag is found for the current
// block.
//
// Takes searchBytes ([]byte) which contains the bytes to search within.
// Takes nextStartTag ([]byte) which is the next opening tag to look for.
//
// Returns []byte which is the part of searchBytes before nextStartTag, or the original
// searchBytes if nextStartTag is not found.
func (*parser) determineSearchRange(searchBytes, nextStartTag []byte) []byte {
	before, _, found := bytes.Cut(searchBytes, nextStartTag)
	if found {
		return before
	}
	return searchBytes
}

// advanceLexerPastBlock repositions the lexer past a raw-text block.
//
// Because the byte-search in findRawTextEndOffset has already located the true end of the
// block, we resume the lexer there directly rather than token-walking through it: a
// script body often contains characters the HTML lexer would mis-interpret (an unclosed
// `<!--` literal in a JavaScript string, for example, would otherwise consume the rest of
// the file as a single HTML comment and swallow the next block).
//
// Takes contentEndOffset (int) which specifies the end position of the content.
func (p *parser) advanceLexerPastBlock(contentEndOffset int) {
	fullBlockEndOffset := p.findBlockEndOffset(contentEndOffset)
	p.lexer.ResumeAfterRawText(fullBlockEndOffset)
}

// findBlockEndOffset finds the end of the full block, including the closing tag.
//
// Takes contentEndOffset (int) which is the position where the content ends.
//
// Returns int which is the position after the closing bracket, or the end of the input if
// no closing bracket is found.
func (p *parser) findBlockEndOffset(contentEndOffset int) int {
	closingBracketIndex := bytes.IndexByte(p.lexer.SourceBytes()[contentEndOffset:], '>')
	if closingBracketIndex != -1 {
		return contentEndOffset + closingBracketIndex + 1
	}
	return len(p.lexer.SourceBytes())
}

// extractNestableContent reads to the matching closing tag, including nested blocks of
// the same kind.
//
// Takes parentTagName (string) which specifies the tag type to match.
// Takes startOffset (int) which marks the starting position in the input.
// Takes location (Location) which is where the block's start tag begins.
//
// Returns string which contains the content between the opening and closing tags.
func (p *parser) extractNestableContent(parentTagName string, startOffset int, location Location) string {
	level := 1
	for {
		tt := p.lexer.Next()

		switch tt {
		case htmllexer.ErrorToken:
			p.reportUnclosedBlock(parentTagName, location)
			return string(p.lexer.SourceBytes()[startOffset:p.lexer.TokenStart()])
		case htmllexer.CommentToken:
			p.checkCommentClosed()
		default:
		}

		level = p.updateNestingLevel(tt, parentTagName, level)

		if level == 0 {
			endOffset := p.lexer.TokenStart()
			return string(p.lexer.SourceBytes()[startOffset:endOffset])
		}
	}
}

// updateNestingLevel adjusts the nesting level based on start and end tags.
//
// Takes tokenType (htmllexer.TokenType) which is the type of HTML token.
// Takes tagName (string) which is the name of the HTML tag.
// Takes currentLevel (int) which is the current nesting depth.
//
// Returns int which is the new nesting level after processing the tag.
func (p *parser) updateNestingLevel(tokenType htmllexer.TokenType, tagName string, currentLevel int) int {
	switch tokenType {
	case htmllexer.StartTagToken:
		if p.isMatchingTag(tagName) {
			return currentLevel + 1
		}
		return currentLevel
	case htmllexer.EndTagToken:
		if p.isMatchingTag(tagName) {
			return currentLevel - 1
		}
		return currentLevel
	default:
		return currentLevel
	}
}

// isMatchingTag checks if the current lexer token matches the given tag name.
//
// Takes tagName (string) which specifies the tag name to match against.
//
// Returns bool which is true if the token text, when lowercased, equals the tag name.
func (p *parser) isMatchingTag(tagName string) bool {
	return equalsLowerTagName(p.lexer.Text(), tagName)
}

// consumeAndDiscardContent skips all tokens until the matching closing tag.
//
// Takes parentTagName (string) which specifies the tag name to match for tracking how
// deeply nested the tags are.
// Takes location (Location) which is where the block's start tag begins.
func (p *parser) consumeAndDiscardContent(parentTagName string, location Location) {
	level := 1
	for {
		tt := p.lexer.Next()
		switch tt {
		case htmllexer.ErrorToken:
			p.reportUnclosedBlock(parentTagName, location)
			return
		case htmllexer.CommentToken:
			p.checkCommentClosed()
		case htmllexer.StartTagToken:
			if equalsLowerTagName(p.lexer.Text(), parentTagName) {
				level++
			}
		case htmllexer.EndTagToken:
			if equalsLowerTagName(p.lexer.Text(), parentTagName) {
				level--
			}
		default:
		}
		if level == 0 {
			return
		}
	}
}

// Parse extracts template, script, style, and i18n blocks from SFC content.
//
// Takes data ([]byte) which contains the raw SFC content to parse.
//
// Returns *ParseResult which holds the parsed template, scripts, styles, and i18n blocks
// with their locations.
// Returns error when parsing fails.
func Parse(data []byte) (*ParseResult, error) {
	return newParser(data, false).parse()
}

// ParseScriptsAndStyles parses scripts, styles and diagnostics as Parse does, leaving
// template, i18n and timeline bodies empty.
//
// Takes data ([]byte) which contains the raw SFC content to parse.
//
// Returns *ParseResult which holds the scripts and styles.
// Returns error when parsing fails.
func ParseScriptsAndStyles(data []byte) (*ParseResult, error) {
	return newParser(data, true).parse()
}

// newParser creates a parser over data.
//
// Takes data ([]byte) which is the SFC content.
// Takes skipNestableContent (bool) which skips template, i18n and timeline content.
//
// Returns *parser which is ready to parse.
func newParser(data []byte, skipNestableContent bool) *parser {
	p := &parser{
		result: &ParseResult{
			Template:                "",
			TemplateAttributes:      nil,
			Scripts:                 make([]Script, 0),
			Styles:                  make([]Style, 0),
			I18nBlocks:              make([]I18nBlock, 0),
			TemplateLocation:        Location{},
			TemplateContentLocation: Location{},
			Timelines:               nil,
			Diagnostics:             nil,
		},
		lexer:                htmllexer.Lexer{},
		unclosedCommentFound: false,
		skipNestableContent:  skipNestableContent,
		templateSkipped:      false,
	}
	p.lexer.Init(data)
	return p
}

// unquoteAttrVal removes surrounding quotes from an attribute value.
//
// Takes valBytes ([]byte) which is the raw attribute value bytes.
//
// Returns string which is the value without quotes, or an empty string if nil.
func unquoteAttrVal(valBytes []byte) string {
	if valBytes == nil {
		return ""
	}
	if len(valBytes) >= 2 && (valBytes[0] == '"' || valBytes[0] == '\'') {
		return string(valBytes[1 : len(valBytes)-1])
	}
	return string(valBytes)
}

// blockTagOf names the block a start tag opens, ignoring case.
//
// Takes name ([]byte) which is the tag name as written.
//
// Returns blockTag which is blockTagNone for a tag the parser does not handle.
func blockTagOf(name []byte) blockTag {
	switch {
	case equalsLowerTagName(name, tagNameTemplate):
		return blockTagTemplate
	case equalsLowerTagName(name, tagNameScript):
		return blockTagScript
	case equalsLowerTagName(name, tagNameStyle):
		return blockTagStyle
	case equalsLowerTagName(name, tagNameI18n):
		return blockTagI18n
	case equalsLowerTagName(name, tagNameTimeline):
		return blockTagTimeline
	default:
		return blockTagNone
	}
}

// handleBlockTag runs the handler of a block.
//
// Takes tag (blockTag) which names the block.
// Takes location (Location) which is where the block's start tag begins.
//
// Returns error when the handler fails.
func (p *parser) handleBlockTag(tag blockTag, location Location) error {
	switch tag {
	case blockTagTemplate:
		return p.handleTemplateTag(location)
	case blockTagScript:
		return p.handleScriptTag(location)
	case blockTagStyle:
		return p.handleStyleTag(location)
	case blockTagI18n:
		return p.handleI18nTag(location)
	case blockTagTimeline:
		return p.handleTimelineTag(location)
	default:
		return nil
	}
}

// equalsLowerTagName compares an HTML tag name with its lowercase ASCII spelling.
//
// Takes name ([]byte) which is the tag name as written.
// Takes lowerName (string) which is the expected lowercase ASCII name.
//
// Returns bool which reports whether the names match ignoring ASCII case.
func equalsLowerTagName(name []byte, lowerName string) bool {
	if len(name) != len(lowerName) {
		return false
	}
	for position, character := range name {
		if 'A' <= character && character <= 'Z' {
			character += 'a' - 'A'
		}
		if character != lowerName[position] {
			return false
		}
	}
	return true
}

// isUnclosedComment detects an HTML comment with no closing delimiter at the end of the
// input.
//
// Takes raw ([]byte) which is the comment token's source, delimiters included.
//
// Returns bool which is true for an unclosed "<!--" comment.
func isUnclosedComment(raw []byte) bool {
	if !bytes.HasPrefix(raw, []byte(commentOpenSequence)) {
		return false
	}
	closedMinimum := len(commentOpenSequence) + len(commentCloseSequence)
	if len(raw) >= closedMinimum && bytes.HasSuffix(raw, []byte(commentCloseSequence)) {
		return false
	}
	return len(raw) < bangClosedCommentMinimum || !bytes.HasSuffix(raw, []byte(bangCommentCloseSequence))
}
