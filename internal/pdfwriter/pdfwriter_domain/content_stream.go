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

package pdfwriter_domain

// Builds a PDF content stream from drawing operations. Each method appends raw PDF
// operators to an internal buffer. The final string is used as the stream body of a
// page's content object.

import (
	"math"
	"strconv"
	"strings"
)

const (
	// glyphHexHighShift selects the highest hexadecimal digit of a glyph ID.
	glyphHexHighShift = 12

	// glyphHexMiddleShift selects the second hexadecimal digit of a glyph ID.
	glyphHexMiddleShift = 8

	// glyphHexLowShift selects the third hexadecimal digit of a glyph ID.
	glyphHexLowShift = 4

	// glyphHexDigitMask isolates one hexadecimal digit of a glyph ID.
	glyphHexDigitMask = 0xF

	// thousandthsOfEm is the number of font design units per em, used to convert point-based
	// advance differences to TJ adjustment values.
	thousandthsOfEm = 1000

	// hexDigitsUpper is the digit table for the 4-digit uppercase glyph-ID hex form.
	hexDigitsUpper = "0123456789ABCDEF"

	// decimalBase is the base passed to strconv.AppendInt for base-10 integer formatting.
	decimalBase = 10

	// floatBitSize is the bit size passed to strconv.AppendFloat when formatting float64
	// values.
	floatBitSize = 64
)

// ContentStream accumulates PDF drawing operators for a single page.
//
// Numbers are formatted into a reused scratch buffer and appended straight to the
// builder. A page writes thousands of operators, so avoiding fmt here keeps the paint
// stage from allocating for each one.
type ContentStream struct {
	// builder holds the accumulated PDF operator text.
	builder strings.Builder

	// scratch is the reused number-formatting buffer for writeFloat and writeInt.
	scratch []byte
}

// SaveState pushes the current graphics state onto the stack (q operator).
func (stream *ContentStream) SaveState() {
	stream.builder.WriteString("q\n")
}

// RestoreState pops the graphics state from the stack (Q operator).
func (stream *ContentStream) RestoreState() {
	stream.builder.WriteString("Q\n")
}

// SetFillColourRGB sets the fill colour using RGB values in [0, 1].
//
// Takes red (float64) which sets the red channel from 0 to 1.
// Takes green (float64) which sets the green channel from 0 to 1.
// Takes blue (float64) which sets the blue channel from 0 to 1.
func (stream *ContentStream) SetFillColourRGB(red, green, blue float64) {
	stream.writeFloat(red)
	stream.builder.WriteByte(' ')
	stream.writeFloat(green)
	stream.builder.WriteByte(' ')
	stream.writeFloat(blue)
	stream.builder.WriteString(" rg\n")
}

// SetStrokeColourRGB sets the stroke colour using RGB values in [0, 1].
//
// Takes red (float64) which sets the red channel from 0 to 1.
// Takes green (float64) which sets the green channel from 0 to 1.
// Takes blue (float64) which sets the blue channel from 0 to 1.
func (stream *ContentStream) SetStrokeColourRGB(red, green, blue float64) {
	stream.writeFloat(red)
	stream.builder.WriteByte(' ')
	stream.writeFloat(green)
	stream.builder.WriteByte(' ')
	stream.writeFloat(blue)
	stream.builder.WriteString(" RG\n")
}

// SetFillColourGrey sets the fill colour using a greyscale value in [0, 1].
//
// Takes grey (float64) which is the greyscale intensity in [0, 1].
func (stream *ContentStream) SetFillColourGrey(grey float64) {
	stream.writeFloat(grey)
	stream.builder.WriteString(" g\n")
}

// SetStrokeColourGrey sets the stroke colour using a greyscale value in [0, 1].
//
// Takes grey (float64) which is the greyscale intensity in [0, 1].
func (stream *ContentStream) SetStrokeColourGrey(grey float64) {
	stream.writeFloat(grey)
	stream.builder.WriteString(" G\n")
}

// SetFillColourCMYK sets the fill colour using CMYK values in [0, 1].
//
// Takes cyan (float64) which sets the cyan channel from 0 to 1.
// Takes magenta (float64) which sets the magenta channel from 0 to 1.
// Takes yellow (float64) which sets the yellow channel from 0 to 1.
// Takes key (float64) which sets the black channel from 0 to 1.
func (stream *ContentStream) SetFillColourCMYK(cyan, magenta, yellow, key float64) {
	stream.writeFloat(cyan)
	stream.builder.WriteByte(' ')
	stream.writeFloat(magenta)
	stream.builder.WriteByte(' ')
	stream.writeFloat(yellow)
	stream.builder.WriteByte(' ')
	stream.writeFloat(key)
	stream.builder.WriteString(" k\n")
}

// SetStrokeColourCMYK sets the stroke colour using CMYK values in [0, 1].
//
// Takes cyan (float64) which sets the cyan channel from 0 to 1.
// Takes magenta (float64) which sets the magenta channel from 0 to 1.
// Takes yellow (float64) which sets the yellow channel from 0 to 1.
// Takes key (float64) which sets the black channel from 0 to 1.
func (stream *ContentStream) SetStrokeColourCMYK(cyan, magenta, yellow, key float64) {
	stream.writeFloat(cyan)
	stream.builder.WriteByte(' ')
	stream.writeFloat(magenta)
	stream.builder.WriteByte(' ')
	stream.writeFloat(yellow)
	stream.builder.WriteByte(' ')
	stream.writeFloat(key)
	stream.builder.WriteString(" K\n")
}

// SetLineWidth sets the stroke line width in points.
//
// Takes width (float64) which is the line width in points.
func (stream *ContentStream) SetLineWidth(width float64) {
	stream.writeFloat(width)
	stream.builder.WriteString(" w\n")
}

// Rectangle appends a rectangle path. PDF coordinates: x, y is the lower-left corner.
//
// Takes x (float64) which is the left edge position in PDF coordinates.
// Takes y (float64) which is the bottom edge position in PDF coordinates.
// Takes width (float64) which is the rectangle width in points.
// Takes height (float64) which is the rectangle height in points.
func (stream *ContentStream) Rectangle(x, y, width, height float64) {
	stream.writeFloat(x)
	stream.builder.WriteByte(' ')
	stream.writeFloat(y)
	stream.builder.WriteByte(' ')
	stream.writeFloat(width)
	stream.builder.WriteByte(' ')
	stream.writeFloat(height)
	stream.builder.WriteString(" re\n")
}

// Fill fills the current path using the non-zero winding rule.
func (stream *ContentStream) Fill() {
	stream.builder.WriteString("f\n")
}

// FillEvenOdd fills the current path using the even-odd rule.
func (stream *ContentStream) FillEvenOdd() {
	stream.builder.WriteString("f*\n")
}

// Stroke strokes the current path.
func (stream *ContentStream) Stroke() {
	stream.builder.WriteString("S\n")
}

// FillAndStroke fills and strokes the current path.
func (stream *ContentStream) FillAndStroke() {
	stream.builder.WriteString("B\n")
}

// MoveTo starts a new subpath at the given point.
//
// Takes x (float64) which is the horizontal position in PDF coordinates.
// Takes y (float64) which is the vertical position in PDF coordinates.
func (stream *ContentStream) MoveTo(x, y float64) {
	stream.writeFloat(x)
	stream.builder.WriteByte(' ')
	stream.writeFloat(y)
	stream.builder.WriteString(" m\n")
}

// LineTo appends a straight line segment from the current point.
//
// Takes x (float64) which is the horizontal position in PDF coordinates.
// Takes y (float64) which is the vertical position in PDF coordinates.
func (stream *ContentStream) LineTo(x, y float64) {
	stream.writeFloat(x)
	stream.builder.WriteByte(' ')
	stream.writeFloat(y)
	stream.builder.WriteString(" l\n")
}

// CurveTo appends a cubic Bezier curve from the current point using two control points
// (x1, y1) and (x2, y2) and the endpoint (x3, y3).
//
// Takes x1 (float64) which is the horizontal coordinate of the first control point.
// Takes y1 (float64) which is the vertical coordinate of the first control point.
// Takes x2 (float64) which is the horizontal coordinate of the second control point.
// Takes y2 (float64) which is the vertical coordinate of the second control point.
// Takes x3 (float64) which is the horizontal coordinate of the curve endpoint.
// Takes y3 (float64) which is the vertical coordinate of the curve endpoint.
func (stream *ContentStream) CurveTo(x1, y1, x2, y2, x3, y3 float64) {
	for _, value := range [...]float64{x1, y1, x2, y2, x3} {
		stream.writeFloat(value)
		stream.builder.WriteByte(' ')
	}
	stream.writeFloat(y3)
	stream.builder.WriteString(" c\n")
}

// ClosePath closes the current subpath by appending a straight line segment from the
// current point to the starting point of the subpath.
func (stream *ContentStream) ClosePath() {
	stream.builder.WriteString("h\n")
}

// Circle appends a closed circular path centred at (cx, cy) with radius r, using four
// cubic Bezier curves (the standard kappa approximation with k = 0.5522847498).
//
// Takes cx (float64) which is the horizontal centre coordinate in points.
// Takes cy (float64) which is the vertical centre coordinate in points.
// Takes r (float64) which is the circle radius in points.
func (stream *ContentStream) Circle(cx, cy, r float64) {
	const kappa = 0.5522847498
	kr := kappa * r
	stream.MoveTo(cx+r, cy)
	stream.CurveTo(cx+r, cy+kr, cx+kr, cy+r, cx, cy+r)
	stream.CurveTo(cx-kr, cy+r, cx-r, cy+kr, cx-r, cy)
	stream.CurveTo(cx-r, cy-kr, cx-kr, cy-r, cx, cy-r)
	stream.CurveTo(cx+kr, cy-r, cx+r, cy-kr, cx+r, cy)
	stream.ClosePath()
}

// ClipNonZero intersects the current clipping path with the current path using the
// non-zero winding rule, then ends the path without painting (W n operators).
func (stream *ContentStream) ClipNonZero() {
	stream.builder.WriteString("W n\n")
}

// ClipEvenOdd intersects the current clipping path with the current path using the
// even-odd rule, then ends the path without painting (W* n operators).
func (stream *ContentStream) ClipEvenOdd() {
	stream.builder.WriteString("W* n\n")
}

// FillEvenOddAndStroke fills the current path using the even-odd rule and then strokes it
// (B* operator).
func (stream *ContentStream) FillEvenOddAndStroke() {
	stream.builder.WriteString("B*\n")
}

// EndPath ends the current path without painting it (n operator). Used after clipping
// operations to consume the path.
func (stream *ContentStream) EndPath() {
	stream.builder.WriteString("n\n")
}

// SetMiterLimit sets the mitre limit for stroke joins (M operator). When the ratio of
// mitre length to line width exceeds this limit, mitreed joins are converted to bevel
// joins.
//
// Takes limit (float64) which is the mitre limit ratio.
func (stream *ContentStream) SetMiterLimit(limit float64) {
	stream.writeFloat(limit)
	stream.builder.WriteString(" M\n")
}

// SetDashPattern sets the dash pattern for subsequent strokes.
//
// Takes array ([]float64) which holds alternating dash and gap lengths in points.
// Takes phase (float64) which is the starting offset into the pattern.
func (stream *ContentStream) SetDashPattern(array []float64, phase float64) {
	stream.builder.WriteByte('[')
	for i, value := range array {
		if i > 0 {
			stream.builder.WriteByte(' ')
		}
		stream.writeFloat(value)
	}
	stream.builder.WriteString("] ")
	stream.writeFloat(phase)
	stream.builder.WriteString(" d\n")
}

// SetLineCap sets the line cap style: 0 = butt, 1 = round, 2 = projecting square.
//
// Takes style (int) which is the cap style index.
func (stream *ContentStream) SetLineCap(style int) {
	stream.writeInt(style)
	stream.builder.WriteString(" J\n")
}

// SetLineJoin sets the line join style: 0 = mitre, 1 = round, 2 = bevel.
//
// Takes join (int) which is the join style index.
func (stream *ContentStream) SetLineJoin(join int) {
	stream.writeInt(join)
	stream.builder.WriteString(" j\n")
}

// SetExtGState applies a named graphics state parameter dictionary from the page
// resources.
//
// Takes name (string) which is the resource dictionary key.
func (stream *ContentStream) SetExtGState(name string) {
	stream.builder.WriteByte('/')
	stream.builder.WriteString(name)
	stream.builder.WriteString(" gs\n")
}

// ConcatMatrix concatenates a 2D affine transformation matrix with the current
// transformation matrix. The six values [a b c d e f] define the matrix.
//
// Takes a (float64) which is the horizontal scale component of the affine matrix.
// Takes b (float64) which is the vertical shear component of the affine matrix.
// Takes c (float64) which is the horizontal shear component of the affine matrix.
// Takes d (float64) which is the vertical scale component of the affine matrix.
// Takes e (float64) which is the horizontal translation component of the affine matrix.
// Takes f (float64) which is the vertical translation component of the affine matrix.
func (stream *ContentStream) ConcatMatrix(a, b, c, d, e, f float64) {
	for _, value := range [...]float64{a, b, c, d, e} {
		stream.writeFloat(value)
		stream.builder.WriteByte(' ')
	}
	stream.writeFloat(f)
	stream.builder.WriteString(" cm\n")
}

// PaintXObject paints the named XObject (image or form) from the page resources.
//
// Takes name (string) which is the XObject resource key.
func (stream *ContentStream) PaintXObject(name string) {
	stream.builder.WriteByte('/')
	stream.builder.WriteString(name)
	stream.builder.WriteString(" Do\n")
}

// PaintShading paints a shading pattern identified by name.
//
// Takes name (string) which is the shading resource key.
func (stream *ContentStream) PaintShading(name string) {
	stream.builder.WriteByte('/')
	stream.builder.WriteString(name)
	stream.builder.WriteString(" sh\n")
}

// BeginText begins a text object.
func (stream *ContentStream) BeginText() {
	stream.builder.WriteString("BT\n")
}

// EndText ends a text object.
func (stream *ContentStream) EndText() {
	stream.builder.WriteString("ET\n")
}

// SetCharSpacing sets extra spacing between characters in points (Tc operator). A value
// of 0 resets to the default.
//
// Takes spacing (float64) which is the extra character spacing in points.
func (stream *ContentStream) SetCharSpacing(spacing float64) {
	stream.writeFloat(spacing)
	stream.builder.WriteString(" Tc\n")
}

// SetWordSpacing sets extra spacing added after each ASCII space character (code 0x20) in
// points (Tw operator).
//
// A value of 0 resets to the default. For CIDFont Type2 with identity encoding, Tw may
// not apply because the space glyph has a CID other than 32; use glyph advance
// adjustments instead.
//
// Takes spacing (float64) which is the extra word spacing in points.
func (stream *ContentStream) SetWordSpacing(spacing float64) {
	stream.writeFloat(spacing)
	stream.builder.WriteString(" Tw\n")
}

// SetTextRenderingMode sets how text characters are painted (Tr operator). Mode 0 = fill
// (default), 1 = stroke, 2 = fill then stroke, 3 = invisible, 4 = fill then clip, 5 =
// stroke then clip, 6 = fill stroke then clip, 7 = clip only.
//
// Takes mode (int) which is the rendering mode index.
func (stream *ContentStream) SetTextRenderingMode(mode int) {
	stream.writeInt(mode)
	stream.builder.WriteString(" Tr\n")
}

// SetFont selects a font by its resource name and size in points.
//
// Takes name (string) which is the font resource key.
// Takes size (float64) which is the font size in points.
func (stream *ContentStream) SetFont(name string, size float64) {
	stream.builder.WriteByte('/')
	stream.builder.WriteString(name)
	stream.builder.WriteByte(' ')
	stream.writeFloat(size)
	stream.builder.WriteString(" Tf\n")
}

// MoveText moves the text position by the given offsets.
//
// Takes x (float64) which is the horizontal text offset.
// Takes y (float64) which is the vertical text offset.
func (stream *ContentStream) MoveText(x, y float64) {
	stream.writeFloat(x)
	stream.builder.WriteByte(' ')
	stream.writeFloat(y)
	stream.builder.WriteString(" Td\n")
}

// SetTextMatrix sets the text matrix and text line matrix (Tm operator). The six values
// [a b c d e f] define an affine transformation applied to text drawn within the current
// text object.
//
// Takes a (float64) which is the horizontal scale component of the affine matrix.
// Takes b (float64) which is the vertical shear component of the affine matrix.
// Takes c (float64) which is the horizontal shear component of the affine matrix.
// Takes d (float64) which is the vertical scale component of the affine matrix.
// Takes e (float64) which is the horizontal translation component of the affine matrix.
// Takes f (float64) which is the vertical translation component of the affine matrix.
func (stream *ContentStream) SetTextMatrix(a, b, c, d, e, f float64) {
	for _, value := range [...]float64{a, b, c, d, e} {
		stream.writeFloat(value)
		stream.builder.WriteByte(' ')
	}
	stream.writeFloat(f)
	stream.builder.WriteString(" Tm\n")
}

// ShowText paints the given text string using the Tj operator (Type1 fonts).
//
// Takes text (string) which is the text to render.
func (stream *ContentStream) ShowText(text string) {
	stream.builder.WriteString(escapeString(text))
	stream.builder.WriteString(" Tj\n")
}

// ShowGlyphs emits a TJ operator that renders the given glyphs with per-glyph positioning
// adjustments. Each glyph is placed using its shaped advance (from harfbuzz) rather than
// the font's default advance, so kerning and GPOS adjustments are honoured in the PDF
// output.
//
// Takes glyphIDs ([]uint16) which are the glyph identifiers.
// Takes shapedAdvances ([]float64) which are the harfbuzz-shaped advances in points.
// Takes defaultAdvances ([]float64) which are the font's default advances in points (from
// the hmtx table, scaled to fontSize).
// Takes fontSize (float64) which is the font size in points.
func (stream *ContentStream) ShowGlyphs(glyphIDs []uint16, shapedAdvances []float64, defaultAdvances []float64, fontSize float64) {
	if len(glyphIDs) == 0 {
		return
	}

	stream.builder.WriteByte('[')
	for i, glyphID := range glyphIDs {
		stream.writeGlyphHex(glyphID)
		if i < len(glyphIDs)-1 && i < len(shapedAdvances) && i < len(defaultAdvances) {
			diffPt := defaultAdvances[i] - shapedAdvances[i]
			if diffPt != 0 && fontSize > 0 {
				adjustment := diffPt * thousandthsOfEm / fontSize
				stream.builder.WriteByte(' ')
				stream.writeFloat(adjustment)
			}
		}
	}
	stream.builder.WriteString("] TJ\n")
}

// BeginMarkedContent starts a marked content sequence with the given structure tag and
// marked content ID (BDC operator). Used for tagged PDF.
//
// Takes tag (string) which is the structure element type.
// Takes mcid (int) which is the marked content identifier.
func (stream *ContentStream) BeginMarkedContent(tag string, mcid int) {
	stream.builder.WriteByte('/')
	stream.builder.WriteString(tag)
	stream.builder.WriteString(" <</MCID ")
	stream.writeInt(mcid)
	stream.builder.WriteString(">> BDC\n")
}

// EndMarkedContent ends the current marked content sequence (EMC operator).
func (stream *ContentStream) EndMarkedContent() {
	stream.builder.WriteString("EMC\n")
}

// String returns the accumulated PDF operators as a string.
//
// Returns string which holds the complete content stream text.
func (stream *ContentStream) String() string {
	return stream.builder.String()
}

// writeFloat appends a number in the same compact form as formatFloat without allocating.
//
// Takes value (float64) which is the number to append.
func (stream *ContentStream) writeFloat(value float64) {
	stream.scratch = appendPdfFloat(stream.scratch[:0], value)
	_, _ = stream.builder.Write(stream.scratch)
}

// writeInt appends a decimal integer without allocating.
//
// Takes value (int) which is the number to append.
func (stream *ContentStream) writeInt(value int) {
	stream.scratch = strconv.AppendInt(stream.scratch[:0], int64(value), decimalBase)
	_, _ = stream.builder.Write(stream.scratch)
}

// writeGlyphHex appends a glyph ID as <XXXX> (four uppercase hex digits) without
// allocating.
//
// Takes glyphID (uint16) which is the glyph to encode.
func (stream *ContentStream) writeGlyphHex(glyphID uint16) {
	stream.builder.WriteByte('<')
	stream.builder.WriteByte(hexDigitsUpper[glyphID>>glyphHexHighShift&glyphHexDigitMask])
	stream.builder.WriteByte(hexDigitsUpper[glyphID>>glyphHexMiddleShift&glyphHexDigitMask])
	stream.builder.WriteByte(hexDigitsUpper[glyphID>>glyphHexLowShift&glyphHexDigitMask])
	stream.builder.WriteByte(hexDigitsUpper[glyphID&glyphHexDigitMask])
	stream.builder.WriteByte('>')
}

// formatFloat formats a float64 as a compact string for PDF output. Whole numbers are
// rendered without a decimal point; all others use two decimal places.
//
// Takes value (float64) which is the number to format.
//
// Returns string which holds the formatted representation.
func formatFloat(value float64) string {
	return string(appendPdfFloat(nil, value))
}

// appendPdfFloat appends a compact PDF number.
//
// Nonfinite values become zero. Finite values are clamped to the range from -1e15 to
// 1e15. Whole numbers use no decimal point. Other values use two decimal places.
//
// Takes buffer ([]byte) which receives the formatted number.
// Takes value (float64) which is the number to format.
//
// Returns []byte which is the buffer with the number appended.
func appendPdfFloat(buffer []byte, value float64) []byte {
	const (
		maxPdfFloatMagnitude = 1e15
		minInt64Float        = -9223372036854775808.0
		maxInt64Float        = 9223372036854775808.0
	)
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return append(buffer, '0')
	}
	if value > maxPdfFloatMagnitude {
		value = maxPdfFloatMagnitude
	} else if value < -maxPdfFloatMagnitude {
		value = -maxPdfFloatMagnitude
	}
	if math.Trunc(value) == value && value >= minInt64Float && value < maxInt64Float {
		return strconv.AppendInt(buffer, int64(value), decimalBase)
	}
	return strconv.AppendFloat(buffer, value, 'f', 2, floatBitSize)
}

// escapeString wraps text in PDF literal string delimiters and escapes parentheses and
// backslashes.
//
// Takes text (string) which is the raw text to escape.
//
// Returns string which holds the parenthesised PDF string literal.
func escapeString(text string) string {
	var builder strings.Builder
	builder.WriteByte('(')
	for _, character := range text {
		switch character {
		case '(', ')':
			builder.WriteByte('\\')
			_, _ = builder.WriteRune(character)
		case '\\':
			builder.WriteString("\\\\")
		default:
			_, _ = builder.WriteRune(character)
		}
	}
	builder.WriteByte(')')
	return builder.String()
}
