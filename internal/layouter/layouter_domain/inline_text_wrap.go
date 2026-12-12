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

package layouter_domain

import (
	"context"
	"strings"
)

// wrappedWordState holds mutable state and per-run constants during wrapped text layout.
type wrappedWordState struct {
	// segmentText collects the bytes of the current line segment.
	//
	// It reuses the arena's segmentScratch buffer so each segment does not allocate a new
	// string. The string a segment box keeps is copied out with arenaStringIn when the
	// segment is emitted.
	segmentText []byte

	// child holds the original text run box being wrapped.
	child *LayoutBox

	// font holds the resolved font descriptor for measurement.
	font FontDescriptor

	// segmentStartX holds the horizontal start position of the current segment.
	segmentStartX float64

	// fontSize holds the font size in points.
	fontSize float64

	// spaceWidth holds the measured width of a single space character.
	spaceWidth float64

	// textLineHeight holds the computed line height for the text run.
	textLineHeight float64

	// parentMetrics holds the parent element's font metrics for vertical-align
	// sub/super/text-top/text-bottom calculation.
	parentMetrics FontMetrics

	// direction holds the text direction (LTR or RTL).
	direction DirectionType

	// effectiveVA holds the alignment to apply to each emitted segment.
	effectiveVA VerticalAlignType

	// segmentEmpty indicates whether the current segment has no text yet.
	segmentEmpty bool

	// lastWasSoftHyphen indicates whether the last word ended with a soft hyphen.
	lastWasSoftHyphen bool
}

// clusterSegmentParams groups the invariant styling parameters passed while emitting
// wrapped grapheme-cluster segments.
type clusterSegmentParams struct {
	// box is the original text run box being split.
	box *LayoutBox

	// font is the resolved font descriptor.
	font FontDescriptor

	// verticalAlign carries the parent font metrics and effective vertical alignment.
	verticalAlign verticalAlignInputs

	// fontSize is the font size in points.
	fontSize float64

	// textLineHeight is the computed line height for the run.
	textLineHeight float64
}

// layoutWrappedTextRun splits a text run across lines at word boundaries when it exceeds
// the available width. Each line segment gets its own cloned LayoutBox with the segment's
// text and shaped glyphs, so that writeFragmentsToBoxTree assigns correct positions and
// the PDF painter renders each segment independently.
//
// Takes child (*LayoutBox) which is the text run box to lay out.
// Takes font (FontDescriptor) which is the resolved font descriptor for measurement.
// Takes fontSize (float64) which is the font size in points.
// Takes textLineHeight (float64) which is the line height for the text run.
// Takes parentMetrics (FontMetrics) which are the parent element's font metrics.
// Takes effectiveVA (VerticalAlignType) which is the alignment to apply.
func (c *inlineLayoutContext) layoutWrappedTextRun(
	ctx context.Context, child *LayoutBox, font FontDescriptor, fontSize, textLineHeight float64,
	parentMetrics FontMetrics, effectiveVA VerticalAlignType,
) {
	text := child.Text

	collapsible := !preservesWhitespace(child.Style.WhiteSpace)
	hasLeadingSpace := collapsible && c.cursorX > 0 && strings.HasPrefix(text, spaceChar)
	hasTrailingSpace := collapsible && strings.HasSuffix(text, spaceChar)

	words := prepareWrappedWords(text, child.Style.Hyphens, child.Style.Language)
	if len(words) == 0 {
		return
	}

	direction := child.Style.Direction
	spaceWidth := c.fontMetrics.MeasureText(font, fontSize, spaceChar, direction)
	if child.Style.WordSpacing != 0 {
		spaceWidth += child.Style.WordSpacing
	}

	if hasLeadingSpace {
		c.cursorX += spaceWidth
		c.breakOK = true
	}

	state := wrappedWordState{
		child:             child,
		font:              font,
		fontSize:          fontSize,
		spaceWidth:        spaceWidth,
		textLineHeight:    textLineHeight,
		parentMetrics:     parentMetrics,
		direction:         direction,
		effectiveVA:       effectiveVA,
		segmentStartX:     c.cursorX,
		segmentEmpty:      true,
		segmentText:       nil,
		lastWasSoftHyphen: false,
	}
	if c.input.Arena != nil {
		state.segmentText = c.input.Arena.segmentScratch[:0]
	}

	for _, word := range words {
		if ctx.Err() != nil {
			break
		}
		isHyphenFragment := strings.HasSuffix(word, softHyphen)
		displayWord := strings.ReplaceAll(word, softHyphen, "")
		wordWidth := c.fontMetrics.MeasureText(font, fontSize, displayWord, direction)
		if child.Style.LetterSpacing != 0 {
			wordWidth += child.Style.LetterSpacing * float64(len([]rune(displayWord)))
		}

		c.tryFitWordOnLine(ctx, displayWord, wordWidth, isHyphenFragment, &state)
	}

	c.emitFinalWrappedSegment(&state, hasTrailingSpace)

	if c.input.Arena != nil {
		c.input.Arena.segmentScratch = state.segmentText[:0]
	}
}

// emitFinalWrappedSegment emits the trailing segment left over after the word loop
// completes, appending a collapsible trailing space when the run abuts following inline
// content on the same line. A segment that is empty produces no fragment.
//
// Takes state (*wrappedWordState) which holds the residual segment to emit.
// Takes hasTrailingSpace (bool) which indicates a collapsible trailing space.
func (c *inlineLayoutContext) emitFinalWrappedSegment(state *wrappedWordState, hasTrailingSpace bool) {
	if state.segmentEmpty {
		return
	}
	emitText := state.segmentText

	if hasTrailingSpace {
		emitText = append(emitText, spaceChar...)
		c.cursorX += state.spaceWidth
		c.breakOK = true
	}
	c.emitTextSegment(
		state.child, state.font, state.fontSize, arenaStringIn(c.input.Arena, emitText),
		state.segmentStartX, state.textLineHeight,
		verticalAlignInputs{parentMetrics: state.parentMetrics, effective: state.effectiveVA},
	)
}

// tryFitWordOnLine checks whether a word fits on the current line, flushing the line if
// not, and handles overflow-wrap break-word for single oversized words that exceed the
// full available width.
//
// Takes displayWord (string) which is the visible word text.
// Takes wordWidth (float64) which is the measured word width.
// Takes isHyphenFragment (bool) which indicates a soft-hyphen break.
// Takes state (*wrappedWordState) which holds the mutable wrap state.
func (c *inlineLayoutContext) tryFitWordOnLine(
	ctx context.Context, displayWord string, wordWidth float64, isHyphenFragment bool,
	state *wrappedWordState,
) {
	needsSpace := !state.segmentEmpty && !isHyphenFragment
	requiredWidth := wordWidth
	if needsSpace {
		requiredWidth += state.spaceWidth
	}

	breakAllowed := needsSpace || c.breakOK || state.lastWasSoftHyphen
	if c.overflowsLine(c.cursorX+requiredWidth) && c.cursorX > 0 && breakAllowed {
		if !state.segmentEmpty {
			emitText := state.segmentText
			if state.lastWasSoftHyphen {
				emitText = append(emitText, '-')
			}
			c.emitTextSegment(
				state.child, state.font, state.fontSize, arenaStringIn(c.input.Arena, emitText),
				state.segmentStartX, state.textLineHeight,
				verticalAlignInputs{parentMetrics: state.parentMetrics, effective: state.effectiveVA},
			)
		}
		c.flushLine()
		state.segmentStartX = 0
		state.segmentText = state.segmentText[:0]
		state.segmentEmpty = true
		state.lastWasSoftHyphen = false
		needsSpace = false
	}

	if c.overflowsLine(wordWidth) && c.cursorX == 0 &&
		state.child.Style.OverflowWrap != OverflowWrapNormal {
		verticalAlign := verticalAlignInputs{parentMetrics: state.parentMetrics, effective: state.effectiveVA}
		c.layoutCharacterBreakSingleWord(ctx, state.child, state.font, state.fontSize, displayWord, state.textLineHeight, verticalAlign)
		state.segmentStartX = c.cursorX
		state.segmentText = state.segmentText[:0]
		state.segmentEmpty = true
		state.lastWasSoftHyphen = false
		c.breakOK = false
		return
	}

	if needsSpace {
		c.cursorX += state.spaceWidth
		state.segmentText = append(state.segmentText, spaceChar...)
	}
	c.cursorX += wordWidth
	c.breakOK = false
	state.segmentText = append(state.segmentText, displayWord...)
	state.segmentEmpty = false
	state.lastWasSoftHyphen = isHyphenFragment
	if state.textLineHeight > c.currentLineHeight {
		c.currentLineHeight = state.textLineHeight
	}
	c.currentLineHeight = extendLineHeightForVerticalAlign(c.currentLineHeight, state.textLineHeight, state.parentMetrics, state.effectiveVA)

	if isHyphenFragment {
		c.handleSoftHyphenBreak(state)
	}
}

// handleSoftHyphenBreak checks whether a visible hyphen fits at the end of the current
// line after a soft-hyphen fragment. If it does not fit, the segment is emitted with a
// trailing hyphen and the line is flushed.
//
// Takes state (*wrappedWordState) which holds the mutable wrap state.
func (c *inlineLayoutContext) handleSoftHyphenBreak(state *wrappedWordState) {
	hyphenWidth := c.fontMetrics.MeasureText(state.font, state.fontSize, "-", state.direction)
	if c.overflowsLine(c.cursorX + hyphenWidth) {
		if !state.segmentEmpty {
			c.cursorX += hyphenWidth
			c.emitTextSegment(
				state.child, state.font, state.fontSize, arenaStringIn(c.input.Arena, append(state.segmentText, '-')),
				state.segmentStartX, state.textLineHeight,
				verticalAlignInputs{parentMetrics: state.parentMetrics, effective: state.effectiveVA},
			)
		}
		c.flushLine()
		state.segmentStartX = 0
		state.segmentText = state.segmentText[:0]
		state.segmentEmpty = true
		state.lastWasSoftHyphen = false
	}
}

// layoutCharacterBreakTextRun splits a text run at grapheme cluster boundaries when
// word-break: break-all is set.
//
// Each line segment gets its own cloned LayoutBox. The growing string is measured as a
// whole to account for kerning. Grapheme cluster iteration ensures multi-codepoint
// sequences (emoji ZWJ, combining marks) are kept intact.
//
// Takes child (*LayoutBox) which is the text run box to lay out.
// Takes font (FontDescriptor) which is the resolved font descriptor for measurement.
// Takes fontSize (float64) which is the font size in points.
// Takes textLineHeight (float64) which is the line height for the text run.
// Takes parentMetrics (FontMetrics) which are the parent element's font metrics.
// Takes effectiveVA (VerticalAlignType) which is the alignment to apply.
func (c *inlineLayoutContext) layoutCharacterBreakTextRun(
	ctx context.Context, child *LayoutBox, font FontDescriptor, fontSize, textLineHeight float64,
	parentMetrics FontMetrics, effectiveVA VerticalAlignType,
) {
	clusters := c.fontMetrics.SplitGraphemeClusters(child.Text)
	c.breakClustersAtBoundaries(ctx, child, clusters, font, fontSize, textLineHeight, verticalAlignInputs{parentMetrics: parentMetrics, effective: effectiveVA})
}

// layoutCharacterBreakSingleWord breaks a single word at grapheme cluster boundaries when
// overflow-wrap: break-word or anywhere is active and the word exceeds the available
// width.
//
// Takes original (*LayoutBox) which is the text run box.
// Takes font (FontDescriptor) which is the font descriptor.
// Takes fontSize (float64) which is the font size.
// Takes word (string) which is the word to break.
// Takes textLineHeight (float64) which is the line height.
// Takes verticalAlign (verticalAlignInputs) which holds the parent font metrics and
// effective vertical alignment.
func (c *inlineLayoutContext) layoutCharacterBreakSingleWord(
	ctx context.Context, original *LayoutBox, font FontDescriptor, fontSize float64,
	word string, textLineHeight float64,
	verticalAlign verticalAlignInputs,
) {
	clusters := c.fontMetrics.SplitGraphemeClusters(word)
	c.breakClustersAtBoundaries(ctx, original, clusters, font, fontSize, textLineHeight, verticalAlign)
}

// breakClustersAtBoundaries splits grapheme clusters across lines when they exceed the
// available width, using binary search to find each line break in logarithmic shaping
// calls. Each line segment gets its own cloned LayoutBox via emitTextSegment.
//
// Takes box (*LayoutBox) which is the original text run box.
// Takes clusters ([]string) which holds the grapheme clusters.
// Takes font (FontDescriptor) which is the resolved font.
// Takes fontSize (float64) which is the font size in points.
// Takes textLineHeight (float64) which is the line height.
// Takes verticalAlign (verticalAlignInputs) which holds the parent font metrics and
// effective vertical alignment.
func (c *inlineLayoutContext) breakClustersAtBoundaries(
	ctx context.Context, box *LayoutBox, clusters []string, font FontDescriptor, fontSize, textLineHeight float64,
	verticalAlign verticalAlignInputs,
) {
	segmentStart := 0
	segmentStartX := c.cursorX
	direction := box.Style.Direction
	params := clusterSegmentParams{
		box:            box,
		font:           font,
		verticalAlign:  verticalAlign,
		fontSize:       fontSize,
		textLineHeight: textLineHeight,
	}

	for segmentStart < len(clusters) {
		if ctx.Err() != nil {
			return
		}
		remaining := strings.Join(clusters[segmentStart:], "")
		remainingWidth := c.fontMetrics.MeasureText(font, fontSize, remaining, direction)
		if !c.overflowsLine(segmentStartX+remainingWidth) || segmentStart+1 == len(clusters) {
			c.emitClusterSegment(params, remaining, segmentStartX, remainingWidth)
			return
		}

		bestCount, bestSegment, bestWidth, cancelled := c.findFittingClusterPrefix(
			ctx, clusters[segmentStart:], segmentStartX, font, fontSize, direction,
		)
		if cancelled {
			return
		}

		c.emitClusterSegment(params, bestSegment, segmentStartX, bestWidth)
		c.flushLine()
		segmentStart += bestCount
		segmentStartX = 0
	}
}

// emitClusterSegment updates cursor and line-height metrics and emits one wrapped
// grapheme-cluster segment box.
//
// Takes params (clusterSegmentParams) which holds the run's styling and box metadata.
// Takes segment (string) which is the text for this line segment.
// Takes startX (float64) which is the horizontal offset of the segment start.
// Takes width (float64) which is the measured width of segment.
func (c *inlineLayoutContext) emitClusterSegment(params clusterSegmentParams, segment string, startX, width float64) {
	c.cursorX = startX + width
	if params.textLineHeight > c.currentLineHeight {
		c.currentLineHeight = params.textLineHeight
	}
	c.currentLineHeight = extendLineHeightForVerticalAlign(
		c.currentLineHeight, params.textLineHeight, params.verticalAlign.parentMetrics, params.verticalAlign.effective,
	)
	c.emitTextSegment(
		params.box, params.font, params.fontSize, segment, startX, params.textLineHeight, params.verticalAlign,
	)
}

// findFittingClusterPrefix binary-searches for the longest non-empty prefix of clusters
// (strictly shorter than len(clusters)) that fits on the current line from startX.
//
// Takes clusters ([]string) which holds at least two remaining grapheme clusters.
// Takes startX (float64) which is the horizontal offset of the segment start.
// Takes font (FontDescriptor) which is the resolved font.
// Takes fontSize (float64) which is the font size in points.
// Takes direction (DirectionType) which is the text direction.
//
// Returns count (int) which is the number of clusters chosen (at least 1).
// Returns segment (string) which is the joined cluster prefix.
// Returns width (float64) which is the measured width of segment.
// Returns cancelled (bool) which is true when measurement was cancelled.
func (c *inlineLayoutContext) findFittingClusterPrefix(
	ctx context.Context, clusters []string, startX float64,
	font FontDescriptor, fontSize float64, direction DirectionType,
) (count int, segment string, width float64, cancelled bool) {
	low := 1
	high := len(clusters) - 1
	bestCount := 1
	bestSegment := ""
	bestWidth := 0.0
	hasBest := false

	for low <= high {
		if ctx.Err() != nil {
			return 0, "", 0, true
		}
		mid := low + (high-low)/2
		candidate := strings.Join(clusters[:mid], "")
		candidateWidth := c.fontMetrics.MeasureText(font, fontSize, candidate, direction)
		if c.overflowsLine(startX + candidateWidth) {
			high = mid - 1
			continue
		}
		bestCount = mid
		bestSegment = candidate
		bestWidth = candidateWidth
		hasBest = true
		low = mid + 1
	}

	if !hasBest {
		bestSegment = clusters[0]
		bestWidth = c.fontMetrics.MeasureText(font, fontSize, bestSegment, direction)
	}
	return bestCount, bestSegment, bestWidth, false
}

// prepareWrappedWords normalises a text run's soft hyphens and splits it into the word
// list that the wrapping loop consumes.
//
// Takes text (string) which is the run's text after whitespace handling.
// Takes hyphens (HyphensType) which selects the hyphenation behaviour.
// Takes language (string) which is the language code for auto-hyphenation.
//
// Returns []string which is the (possibly fragment-expanded) word list.
func prepareWrappedWords(text string, hyphens HyphensType, language string) []string {
	if hyphens == HyphensNone {
		text = strings.ReplaceAll(text, softHyphen, "")
	}

	if hyphens == HyphensAuto {
		text = autoHyphenateText(text, language)
	}

	words := splitIntoWords(text)
	if len(words) == 0 {
		return nil
	}

	if hyphens != HyphensNone {
		words = expandSoftHyphens(words)
	}
	return words
}

// autoHyphenateText inserts soft hyphens into each word using the Liang-Knuth algorithm
// for the given language. The existing soft hyphen pipeline then handles the rest.
//
// Takes text (string) which is the text to hyphenate.
// Takes language (string) which is the language code for hyphenation patterns.
//
// Returns string which is the text with soft hyphens inserted.
func autoHyphenateText(text, language string) string {
	h := DefaultRegistry().Get(language)
	words := strings.Fields(text)
	for i, word := range words {
		words[i] = h.InsertSoftHyphens(word)
	}
	return strings.Join(words, spaceChar)
}

// expandSoftHyphens splits words containing soft hyphens into fragments. Each fragment
// except the last retains a trailing soft hyphen marker so the caller knows a visible
// hyphen should appear when the break is taken.
//
// Takes words ([]string) which is the word list to expand.
//
// Returns []string which is the expanded fragment list.
func expandSoftHyphens(words []string) []string {
	var result []string
	for _, word := range words {
		if !strings.Contains(word, softHyphen) {
			result = append(result, word)
			continue
		}
		parts := strings.Split(word, softHyphen)
		for partIndex, part := range parts {
			if part == "" {
				continue
			}
			if partIndex < len(parts)-1 {
				result = append(result, part+softHyphen)
			} else {
				result = append(result, part)
			}
		}
	}
	return result
}
