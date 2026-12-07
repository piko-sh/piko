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

package layouter_adapters

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/segmenter"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"

	"piko.sh/piko/internal/layouter/layouter_domain"
	"piko.sh/piko/internal/layouter/layouter_dto"
	"piko.sh/safeconv"
)

const (
	// variableWeightStep is the increment between weight stops when registering a variable
	// font's weight axis.
	variableWeightStep = 100

	// shapeCacheMaxEntries limits the size of shapeCache. When it is full the whole cache is
	// emptied instead of removing single entries, which keeps the fast path simple.
	shapeCacheMaxEntries = 8192

	// shapeCacheInitialCapacity is the starting capacity of shapeCache.
	shapeCacheInitialCapacity = shapeCacheMaxEntries / 8

	// shapeCacheMaxTextBytes is the longest text, in bytes, that shapeCache stores. Line
	// breaking repeats short words and segments, while long texts are rarely shaped twice
	// and would make each entry costly to keep.
	shapeCacheMaxTextBytes = 1024

	// defaultShapeCacheMaxBytes is the default byte budget for shapeCache entries (text keys
	// plus positioned glyph slices).
	defaultShapeCacheMaxBytes = 32 << 20

	// shapeCacheEntryOverheadBytes approximates per-entry map and struct overhead.
	shapeCacheEntryOverheadBytes = 128

	// shapeCacheGlyphBytes approximates the memory size of one GlyphPosition element.
	shapeCacheGlyphBytes = 64

	// fallbackAdvanceFraction is the fraction of the font size used as the advance width
	// when no matching font is found.
	fallbackAdvanceFraction = 0.5

	// defaultAscentFraction is the fraction of font size used as ascent when real font
	// metrics are unavailable.
	defaultAscentFraction = 0.8

	// defaultDescentFraction is the fraction of font size used as descent when real font
	// metrics are unavailable.
	defaultDescentFraction = 0.2

	// defaultUnitsPerEm is the fallback units-per-em value when no real font metrics are
	// available.
	defaultUnitsPerEm = 1000

	// defaultFallbackWeight is the normal CSS font-weight used as a last resort when
	// resolving a font descriptor.
	defaultFallbackWeight = 400

	// fixedPointScale converts a floating-point ppem value to the fixed.Int26_6
	// representation used by go-text.
	fixedPointScale = 64.0

	// asciiDelete is the DEL control character, which shaping replaces like the C0 controls
	// below it.
	asciiDelete = 0x7f
)

// fontKey uniquely identifies a registered font by family, weight, and style.
type fontKey struct {
	// family is the CSS font-family name.
	family string

	// weight is the CSS font-weight value.
	weight int

	// style is the font style variant.
	style layouter_domain.FontStyle
}

// fontRecord stores a parsed font together with its registration metadata. A record is
// immutable once registered and is shared by every goroutine; per-goroutine shaping state
// (faces and their glyph caches) lives in a shapingSession instead.
type fontRecord struct {
	// font is the parsed font file. Its methods are read-only, so it is safe to share across
	// goroutines.
	font *font.Font

	// family is the CSS font-family name.
	family string

	// data is the raw TTF or OTF font bytes.
	data []byte

	// coords holds the normalised variation coordinates of the instance, or nil for a static
	// font.
	coords []tables.Coord

	// style is the font style variant.
	style layouter_domain.FontStyle

	// weight is the CSS font-weight value.
	weight int

	// extents holds the unscaled horizontal font extents in font units.
	extents font.FontExtents

	// capHeight holds the unscaled capital letter height in font units.
	capHeight float32

	// xHeight holds the unscaled x-height in font units.
	xHeight float32

	// unitsPerEm holds the number of font units per em.
	unitsPerEm uint16

	// hasExtents reports whether the font defines its horizontal extents.
	hasExtents bool
}

// recordShaper pairs a goroutine-local face for one font record with a HarfBuzz shaper
// used only for that face, so the shaper's internal font cache (keyed by the shared font
// file) never mixes the variation coordinates of different instances.
type recordShaper struct {
	// face is the goroutine-local face for the record. Faces cache glyph data and are not
	// safe for concurrent use.
	face *font.Face

	// shaper is the HarfBuzz shaper dedicated to face.
	shaper shaping.HarfbuzzShaper
}

// shapingSession holds the mutable shaping state used by one goroutine at a time.
// Sessions are pooled so concurrent renders shape in parallel instead of serialising on a
// single shaper.
type shapingSession struct {
	// shapers maps each font record to its goroutine-local face and shaper, created on first
	// use.
	shapers map[*fontRecord]*recordShaper
}

// GoTextFontMetrics implements FontMetricsPort using the go-text/typesetting library for
// HarfBuzz-based text shaping with full GSUB/GPOS support.
//
// It is safe for concurrent use. The registered fonts do not change after construction,
// and shaping runs on pooled per-goroutine sessions, so concurrent renders do not wait on
// one another while shaping. Only writes to the shared shape cache take an exclusive
// lock.
type GoTextFontMetrics struct {
	// sessions pools the per-goroutine shaping state.
	sessions sync.Pool

	// fonts maps font keys to their parsed records.
	fonts map[fontKey]*fontRecord

	// shapeCache stores ShapeAndMeasureText results.
	//
	// Line breaking shapes the same strings many times while it looks for break points, and
	// each shape runs a full HarfBuzz pass. The result for a given font, size, direction and
	// text never changes, so it is safe to reuse. The cache is emptied when it reaches
	// shapeCacheMaxEntries, and texts longer than shapeCacheMaxTextBytes are not stored, so
	// large documents cannot grow it without limit. Cached glyph slices are shared between
	// callers and must not be changed. Guarded by shapeCacheMu.
	shapeCache map[shapeCacheKey]shapeCacheEntry

	// fallback lists every font record in registration order. It is the deterministic order
	// used when resolving descriptors without an exact match and when searching for a font
	// that covers a character.
	fallback []*fontRecord

	// shapeCacheBytes tracks the estimated byte size currently held in shapeCache. Guarded
	// by shapeCacheMu.
	shapeCacheBytes int

	// shapeCacheMaxBytes limits cached shaping data in estimated bytes under shapeCacheMu.
	shapeCacheMaxBytes int

	// shapeCacheMu guards shapeCache, shapeCacheBytes, and shapeCacheMaxBytes.
	//
	// Shaping runs outside the lock on pooled sessions. Lookups share a read lock, so only a
	// cache write makes other callers wait.
	shapeCacheMu sync.RWMutex
}

// shapeCacheKey identifies one ShapeAndMeasureText computation.
type shapeCacheKey struct {
	// record is the resolved font record. Comparing by pointer is correct because each
	// record is created once, when the adapter is built.
	record *fontRecord

	// text is the shaped text. It is cloned before the key is stored, so a long-lived cache
	// entry never shares memory with a pooled layout arena.
	text string

	// size is the font size in points.
	size float64

	// direction is the text direction.
	direction layouter_domain.DirectionType
}

// shapeCacheEntry holds one memoised ShapeAndMeasureText result.
type shapeCacheEntry struct {
	// glyphs holds the positioned glyphs, shared read-only between callers.
	glyphs []layouter_domain.GlyphPosition

	// width is the total advance width in points.
	width float64
}

// NewGoTextFontMetrics creates a new GoTextFontMetrics from a slice of font registration
// entries.
//
// Takes entries ([]layouter_dto.FontEntry) which describes the fonts to register.
//
// Returns *GoTextFontMetrics which is the configured metrics adapter.
// Returns error which is non-nil if any font data fails to parse.
func NewGoTextFontMetrics(entries []layouter_dto.FontEntry) (*GoTextFontMetrics, error) {
	fonts := make(map[fontKey]*fontRecord, len(entries))
	fallback := make([]*fontRecord, 0, len(entries))

	for _, entry := range entries {
		records, err := newFontRecords(entry)
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			fonts[newFontKey(record)] = record
			fallback = append(fallback, record)
		}
	}

	return &GoTextFontMetrics{
		sessions: sync.Pool{
			New: func() any { return newShapingSession() },
		},
		fonts:              fonts,
		shapeCache:         make(map[shapeCacheKey]shapeCacheEntry, shapeCacheInitialCapacity),
		fallback:           fallback,
		shapeCacheBytes:    0,
		shapeCacheMaxBytes: defaultShapeCacheMaxBytes,
		shapeCacheMu:       sync.RWMutex{},
	}, nil
}

// shape runs HarfBuzz over the whole of runes with the record's face at the given CSS
// pixel size.
//
// Takes record (*fontRecord) which identifies the font to shape with.
// Takes runes ([]rune) which is the text to shape; it must not be empty.
// Takes cssPixelSize (float64) which is the font size in CSS pixels.
// Takes direction (layouter_domain.DirectionType) which is the text direction.
//
// Returns shaping.Output which holds the shaped glyphs and total advance.
func (s *shapingSession) shape(
	record *fontRecord,
	runes []rune,
	cssPixelSize float64,
	direction layouter_domain.DirectionType,
) shaping.Output {
	state := s.shaperFor(record)
	script, lang := detectScriptAndLanguage(runes)
	return state.shaper.Shape(shaping.Input{
		Text:      runes,
		RunStart:  0,
		RunEnd:    len(runes),
		Direction: mapDirection(direction),
		Face:      state.face,
		Size:      cssPixelsToFixedSize(cssPixelSize),
		Script:    script,
		Language:  lang,
	})
}

// shaperFor returns the session's face and shaper for the record, creating them on first
// use.
//
// Takes record (*fontRecord) which identifies the font.
//
// Returns *recordShaper which is owned by this session.
func (s *shapingSession) shaperFor(record *fontRecord) *recordShaper {
	if state, exists := s.shapers[record]; exists {
		return state
	}
	state := &recordShaper{face: record.newFace(), shaper: shaping.HarfbuzzShaper{}}
	s.shapers[record] = state
	return state
}

// newFace creates a fresh face for the record with its variation coordinates applied. The
// face is owned by the caller and must not be shared between goroutines.
//
// Returns *font.Face which is ready for shaping or glyph queries.
func (r *fontRecord) newFace() *font.Face {
	face := font.NewFace(r.font)
	if len(r.coords) > 0 {
		face.SetCoords(r.coords)
	}
	return face
}

// covers reports whether the record's font maps the character to a glyph.
//
// Takes character (rune) which is the character to look up.
//
// Returns bool which is true when the font has a glyph for the character.
func (r *fontRecord) covers(character rune) bool {
	_, hasGlyph := r.font.Cmap.Lookup(character)
	return hasGlyph
}

// descriptor returns the font descriptor under which the record is registered.
//
// Returns layouter_domain.FontDescriptor which identifies the record.
func (r *fontRecord) descriptor() layouter_domain.FontDescriptor {
	return layouter_domain.FontDescriptor{
		Family: r.family,
		Weight: r.weight,
		Style:  r.style,
	}
}

// MeasureText returns the width in points of the given text string when rendered with the
// specified font and size, using HarfBuzz shaping for accurate GSUB/GPOS-aware
// measurement.
//
// The shaper is invoked at CSS pixel ppem rather than point ppem. go-text's HarfBuzz
// wrapper applies Ceil() to the ppem before computing the font scale, which distorts
// fractional ppem values. Since CSS pixel sizes are typically integers (e.g. font-size:
// 14px becomes 10.5pt, but 14px is integer), shaping at CSS pixels avoids this rounding
// and matches Chrome's HarfBuzz behaviour. The output is then converted back to points.
//
// Takes fontDescriptor (FontDescriptor) which identifies the typeface.
// Takes size (float64) which is the font size in points.
// Takes text (string) which is the text to measure.
// Takes direction (DirectionType) which is the text direction.
//
// Returns the total advance width in points.
//
// Each shaping call uses its own pooled session, allowing calls to run concurrently.
func (m *GoTextFontMetrics) MeasureText(
	fontDescriptor layouter_domain.FontDescriptor,
	size float64,
	text string,
	direction layouter_domain.DirectionType,
) float64 {
	_, width := m.ShapeAndMeasureText(fontDescriptor, size, text, direction)
	return width
}

// ShapeText produces positioned glyphs for the given text using HarfBuzz shaping,
// applying kerning, GSUB, and GPOS. Like MeasureText, the shaper is invoked at CSS pixel
// ppem to avoid go-text's Ceil() rounding on fractional ppem values, and the output is
// converted back to points.
//
// Takes fontDescriptor (FontDescriptor) which identifies the typeface.
// Takes size (float64) which is the font size in points.
// Takes text (string) which is the text to shape.
// Takes direction (DirectionType) which is the text direction.
//
// Returns a slice of glyph positions, one per output glyph.
//
// Each shaping call uses its own pooled session, allowing calls to run concurrently.
func (m *GoTextFontMetrics) ShapeText(
	fontDescriptor layouter_domain.FontDescriptor,
	size float64,
	text string,
	direction layouter_domain.DirectionType,
) []layouter_domain.GlyphPosition {
	glyphs, _ := m.ShapeAndMeasureText(fontDescriptor, size, text, direction)
	return glyphs
}

// ShapeAndMeasureText shapes the text once and returns both the positioned glyphs and the
// total advance width, giving the same results as ShapeText and MeasureText without
// shaping the text twice.
//
// Takes fontDescriptor (layouter_domain.FontDescriptor) which identifies the typeface.
// Takes size (float64) which is the font size in points.
// Takes text (string) which is the text to shape.
// Takes direction (layouter_domain.DirectionType) which is the text direction.
//
// Returns []layouter_domain.GlyphPosition which holds one position per output glyph.
// Returns float64 which is the total advance width in points.
//
// Each shaping call uses its own pooled session, allowing calls to run concurrently.
func (m *GoTextFontMetrics) ShapeAndMeasureText(
	fontDescriptor layouter_domain.FontDescriptor,
	size float64,
	text string,
	direction layouter_domain.DirectionType,
) ([]layouter_domain.GlyphPosition, float64) {
	record := m.resolveFont(fontDescriptor)
	if record == nil {
		return fallbackShapeText(size, text), float64(utf8.RuneCountInString(text)) * size * fallbackAdvanceFraction
	}

	if text == "" {
		return nil, 0
	}

	invalidSize := math.IsNaN(size) || math.IsInf(size, 0) || size <= 0
	cacheKey := shapeCacheKey{record: record, text: text, size: size, direction: direction}
	cacheable := !invalidSize && len(text) <= shapeCacheMaxTextBytes
	if cacheable {
		if entry, cached := m.lookupShapeResult(cacheKey); cached {
			return entry.glyphs, entry.width
		}
	}

	runes := []rune(text)
	replaceControlCharacters(runes)

	session := m.acquireSession()
	output := session.shape(record, runes, size/layouter_domain.PixelsToPoints, direction)
	m.sessions.Put(session)

	entry := shapeCacheEntry{
		glyphs: convertGlyphs(output.Glyphs),
		width:  fixedToFloat(output.Advance) * layouter_domain.PixelsToPoints,
	}

	if cacheable {
		m.storeShapeResult(cacheKey, entry)
	}

	return entry.glyphs, entry.width
}

// GetMetrics returns the vertical metrics (ascent, descent, line gap, cap height,
// x-height) for the specified font at the given size.
//
// Takes fontDescriptor (FontDescriptor) which identifies the typeface.
// Takes size (float64) which is the font size in points.
//
// Returns the vertical metrics for the font at the given size.
//
// Metric lookups read immutable values captured during registration and can run
// concurrently.
func (m *GoTextFontMetrics) GetMetrics(
	fontDescriptor layouter_domain.FontDescriptor,
	size float64,
) layouter_domain.FontMetrics {
	record := m.resolveFont(fontDescriptor)
	if record == nil {
		return layouter_domain.FontMetrics{
			Ascent:     size * defaultAscentFraction,
			Descent:    size * defaultDescentFraction,
			UnitsPerEm: defaultUnitsPerEm,
			LineGap:    0,
			CapHeight:  0,
			XHeight:    0,
		}
	}

	if !record.hasExtents {
		return layouter_domain.FontMetrics{
			Ascent:     size * defaultAscentFraction,
			Descent:    size * defaultDescentFraction,
			UnitsPerEm: int(record.unitsPerEm),
			LineGap:    0,
			CapHeight:  0,
			XHeight:    0,
		}
	}

	scale := size / float64(record.unitsPerEm)
	return layouter_domain.FontMetrics{
		Ascent:     float64(record.extents.Ascender) * scale,
		Descent:    -float64(record.extents.Descender) * scale,
		LineGap:    float64(record.extents.LineGap) * scale,
		CapHeight:  float64(record.capHeight) * scale,
		XHeight:    float64(record.xHeight) * scale,
		UnitsPerEm: int(record.unitsPerEm),
	}
}

// ResolveFallback returns a font descriptor for a font that contains the given character,
// walking the fallback chain if the primary font lacks coverage.
//
// The chain is searched in font registration order, so the result is deterministic. A
// covering font with the requested weight and style is preferred; otherwise the first
// registered font that covers the character is used.
//
// Takes fontDescriptor (FontDescriptor) which is the primary font.
// Takes character (rune) which is the character needing a fallback.
//
// Returns a FontDescriptor for a font containing the character, or the original if no
// fallback has coverage.
//
// Fallback lookups read immutable font coverage and can run concurrently.
func (m *GoTextFontMetrics) ResolveFallback(
	fontDescriptor layouter_domain.FontDescriptor,
	character rune,
) layouter_domain.FontDescriptor {
	if primaryRecord := m.resolveFont(fontDescriptor); primaryRecord != nil && primaryRecord.covers(character) {
		return fontDescriptor
	}

	firstCovering := slices.IndexFunc(m.fallback, func(record *fontRecord) bool {
		return record.covers(character)
	})
	if firstCovering < 0 {
		return fontDescriptor
	}

	for _, record := range m.fallback[firstCovering:] {
		if record.weight == fontDescriptor.Weight && record.style == fontDescriptor.Style && record.covers(character) {
			return record.descriptor()
		}
	}
	return m.fallback[firstCovering].descriptor()
}

// GetFontData returns the raw TTF bytes for the font matching the given descriptor. This
// is used by the PDF embedder for font subsetting.
//
// Takes fontDescriptor (FontDescriptor) which identifies the font.
//
// Returns the raw font bytes and true if found, or nil and false otherwise.
func (m *GoTextFontMetrics) GetFontData(
	fontDescriptor layouter_domain.FontDescriptor,
) ([]byte, bool) {
	record := m.resolveFont(fontDescriptor)
	if record == nil {
		return nil, false
	}
	return record.data, true
}

// GetFontFace returns a go-text Face for the font matching the given descriptor, with the
// instance's variation coordinates applied. Used by the PDF pipeline to compute
// variation-aware glyph advance widths for variable fonts.
//
// Each call returns a new Face owned by the caller, because faces cache glyph data and
// are not safe for concurrent use.
//
// Takes fontDescriptor (FontDescriptor) which identifies the font.
//
// Returns the *font.Face if found, or nil otherwise.
func (m *GoTextFontMetrics) GetFontFace(
	fontDescriptor layouter_domain.FontDescriptor,
) *font.Face {
	record := m.resolveFont(fontDescriptor)
	if record == nil {
		return nil
	}
	return record.newFace()
}

// SplitGraphemeClusters segments text into grapheme clusters using Unicode UAX #29 rules
// via the go-text/typesetting segmenter.
//
// Takes text (string) which is the text to segment.
//
// Returns []string which is the list of grapheme clusters.
func (*GoTextFontMetrics) SplitGraphemeClusters(text string) []string {
	if text == "" {
		return nil
	}

	runes := []rune(text)
	var seg segmenter.Segmenter
	seg.Init(runes)
	iter := seg.GraphemeIterator()

	clusters := make([]string, 0, len(runes))
	for iter.Next() {
		clusters = append(clusters, string(iter.Grapheme().Text))
	}
	return clusters
}

// acquireSession takes a shaping session from the pool, creating one when the pool is
// empty. The caller returns it with m.sessions.Put once shaping is complete.
//
// Returns *shapingSession which is owned by the caller until it is put back.
func (m *GoTextFontMetrics) acquireSession() *shapingSession {
	if session, ok := m.sessions.Get().(*shapingSession); ok {
		return session
	}
	return newShapingSession()
}

// lookupShapeResult returns the cached shaping result for key, if there is one.
//
// Takes key (shapeCacheKey) which identifies the result.
//
// Returns shapeCacheEntry which is the cached result.
// Returns bool which is true when the result was found.
//
// Safe for concurrent use. Acquires shapeCacheMu for reading. The returned glyph slice is
// shared and must not be modified.
func (m *GoTextFontMetrics) lookupShapeResult(key shapeCacheKey) (shapeCacheEntry, bool) {
	m.shapeCacheMu.RLock()
	defer m.shapeCacheMu.RUnlock()
	entry, found := m.shapeCache[key]
	return entry, found
}

// storeShapeResult adds a shaping result to shapeCache, emptying the cache first when
// either the entry cap or byte budget would be exceeded.
//
// The key's text is cloned first. The caller's string may share memory with a pooled
// layout arena that is reused once the document is released, which would corrupt this
// long-lived cache. The lookup in ShapeAndMeasureText can use the caller's string because
// it stays valid for that call.
//
// Takes key (shapeCacheKey) which identifies the result.
// Takes entry (shapeCacheEntry) which is the result to store.
//
// Safe for concurrent use. Acquires shapeCacheMu for writing. The stored glyph slice is
// shared and must not be modified after publication.
func (m *GoTextFontMetrics) storeShapeResult(key shapeCacheKey, entry shapeCacheEntry) {
	entryBytes := shapeCacheEntryBytes(key, entry)
	key.text = strings.Clone(key.text)
	m.shapeCacheMu.Lock()
	defer m.shapeCacheMu.Unlock()
	maxBytes := m.shapeCacheMaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultShapeCacheMaxBytes
	}
	if entryBytes > maxBytes {
		return
	}
	if m.shapeCache == nil {
		m.shapeCache = make(map[shapeCacheKey]shapeCacheEntry, shapeCacheInitialCapacity)
	}
	if _, exists := m.shapeCache[key]; exists {
		return
	}
	if len(m.shapeCache) >= shapeCacheMaxEntries || m.shapeCacheBytes+entryBytes > maxBytes {
		clear(m.shapeCache)
		m.shapeCacheBytes = 0
	}
	m.shapeCache[key] = entry
	m.shapeCacheBytes += entryBytes
}

// resolveFont looks up the best matching fontRecord for the given descriptor, falling
// back through style, weight, and the registration-ordered fallback chain.
//
// Takes fontDescriptor (FontDescriptor) which identifies the desired font.
//
// Returns *fontRecord which is the matched record, or nil if no fonts are registered.
func (m *GoTextFontMetrics) resolveFont(
	fontDescriptor layouter_domain.FontDescriptor,
) *fontRecord {
	key := fontKey{
		family: fontDescriptor.Family,
		weight: fontDescriptor.Weight,
		style:  fontDescriptor.Style,
	}
	if record, exists := m.fonts[key]; exists {
		return record
	}

	key.style = layouter_domain.FontStyleNormal
	if record, exists := m.fonts[key]; exists {
		return record
	}

	key.weight = defaultFallbackWeight
	if record, exists := m.fonts[key]; exists {
		return record
	}

	for _, record := range m.fallback {
		if record.weight == fontDescriptor.Weight && record.style == fontDescriptor.Style {
			return record
		}
	}
	for _, record := range m.fallback {
		if record.weight == fontDescriptor.Weight && record.style == layouter_domain.FontStyleNormal {
			return record
		}
	}

	if len(m.fallback) > 0 {
		return m.fallback[0]
	}

	return nil
}

// newFontRecords parses a font entry into one record for a static font or one record per
// weight step for a variable font.
//
// Takes entry (layouter_dto.FontEntry) which describes the font to register.
//
// Returns []*fontRecord which holds the records in weight order.
// Returns error when the font data cannot be parsed.
func newFontRecords(entry layouter_dto.FontEntry) ([]*fontRecord, error) {
	face, parseError := font.ParseTTF(bytes.NewReader(entry.Data))
	if parseError != nil {
		if entry.IsVariable {
			return nil, fmt.Errorf("parse variable font %q: %w", entry.Family, parseError)
		}
		return nil, fmt.Errorf("parse font %q weight=%d style=%d: %w",
			entry.Family, entry.Weight, entry.Style, parseError)
	}

	if !entry.IsVariable {
		return []*fontRecord{newFontRecord(face, entry, entry.Weight)}, nil
	}

	var records []*fontRecord
	for weight := entry.WeightMin; weight <= entry.WeightMax; weight += variableWeightStep {
		instance := font.NewFace(face.Font)
		instance.SetVariations([]font.Variation{
			{Tag: mustTag("wght"), Value: float32(weight)},
		})
		records = append(records, newFontRecord(instance, entry, weight))
	}
	return records, nil
}

// newFontRecord creates a fontRecord for a parsed face, registered under the entry's
// family and style at the given weight. The face's variation coordinates and unscaled
// vertical metrics are captured so the record never needs the face again.
//
// Takes face (*font.Face) which is the parsed font face with any variations applied.
// Takes entry (layouter_dto.FontEntry) which supplies the family, style and raw font
// bytes.
// Takes weight (int) which is the CSS font-weight the face is registered at.
//
// Returns *fontRecord which holds the font and its registration metadata.
func newFontRecord(face *font.Face, entry layouter_dto.FontEntry, weight int) *fontRecord {
	extents, hasExtents := face.FontHExtents()
	return &fontRecord{
		font:       face.Font,
		family:     entry.Family,
		data:       entry.Data,
		coords:     slices.Clone(face.Coords()),
		extents:    extents,
		capHeight:  face.LineMetric(font.CapHeight),
		xHeight:    face.LineMetric(font.XHeight),
		unitsPerEm: face.Upem(),
		style:      layouter_domain.FontStyle(entry.Style),
		weight:     weight,
		hasExtents: hasExtents,
	}
}

// newFontKey creates the lookup key under which a fontRecord is registered.
//
// Takes record (*fontRecord) which is the record to key.
//
// Returns fontKey which identifies the record by family, weight and style.
func newFontKey(record *fontRecord) fontKey {
	return fontKey{
		family: record.family,
		weight: record.weight,
		style:  record.style,
	}
}

// newShapingSession creates an empty shaping session.
//
// Returns *shapingSession which creates faces and shapers lazily.
func newShapingSession() *shapingSession {
	return &shapingSession{shapers: make(map[*fontRecord]*recordShaper)}
}

// mustTag converts a 4-character string to an OpenType tag (uint32).
//
// Takes s (string) which is the 4-character tag string.
//
// Returns font.Tag which is the corresponding OpenType tag.
func mustTag(s string) font.Tag {
	return opentype.MustNewTag(s)
}

// convertGlyphs converts shaped go-text glyphs into layouter glyph positions, scaling the
// CSS pixel output back to points.
//
// Takes glyphs ([]shaping.Glyph) which holds the shaper output.
//
// Returns []layouter_domain.GlyphPosition which holds one position per glyph.
func convertGlyphs(glyphs []shaping.Glyph) []layouter_domain.GlyphPosition {
	scale := layouter_domain.PixelsToPoints
	positions := make([]layouter_domain.GlyphPosition, len(glyphs))
	for index, glyph := range glyphs {
		var glyphID uint16
		if uint32(glyph.GlyphID) <= math.MaxUint16 {
			glyphID = uint16(glyph.GlyphID) //nolint:gosec // guarded by the bounds check above
		}
		positions[index] = layouter_domain.GlyphPosition{
			GlyphID:      glyphID,
			XOffset:      fixedToFloat(glyph.XOffset) * scale,
			YOffset:      fixedToFloat(glyph.YOffset) * scale,
			XAdvance:     fixedToFloat(glyph.Advance) * scale,
			ClusterIndex: glyph.TextIndex(),
			RuneCount:    glyph.RunesCount(),
		}
	}
	return positions
}

// mapDirection converts a layouter DirectionType to a go-text di.Direction.
//
// Takes d (DirectionType) which is the layouter direction.
//
// Returns di.Direction which is the go-text direction.
func mapDirection(d layouter_domain.DirectionType) di.Direction {
	if d == layouter_domain.DirectionRTL {
		return di.DirectionRTL
	}
	return di.DirectionLTR
}

// fallbackShapeText produces synthetic glyph positions when no real font is available,
// assigning each rune a uniform advance width.
//
// Takes size (float64) which is the font size in points.
// Takes text (string) which is the text to shape.
//
// Returns []GlyphPosition which is a position per rune with uniform advance.
func fallbackShapeText(
	size float64,
	text string,
) []layouter_domain.GlyphPosition {
	runes := []rune(text)
	positions := make([]layouter_domain.GlyphPosition, len(runes))
	advance := size * fallbackAdvanceFraction
	for index, character := range runes {
		positions[index] = layouter_domain.GlyphPosition{
			GlyphID:      safeconv.RuneToUint16(character),
			XAdvance:     advance,
			ClusterIndex: index,
			RuneCount:    1,
			XOffset:      0,
			YOffset:      0,
		}
	}
	return positions
}

// detectScriptAndLanguage examines the runes in the text to find the dominant non-Common,
// non-Inherited script and returns the corresponding HarfBuzz script tag and a default
// language for that script. Falls back to Latin/EN when the text contains only common
// characters (punctuation, digits, emoji).
//
// Takes runes ([]rune) which is the text to analyse.
//
// Returns language.Script which is the detected script tag.
// Returns language.Language which is the default language for the script.
func detectScriptAndLanguage(runes []rune) (language.Script, language.Language) {
	for _, r := range runes {
		script := language.LookupScript(r)
		if script == language.Common || script == language.Inherited || script == language.Unknown {
			continue
		}
		lang, ok := language.ScriptToLang[script]
		if ok {
			return script, lang.Language()
		}
		return script, language.NewLanguage("EN")
	}
	return language.Latin, language.NewLanguage("EN")
}

// fixedToFloat converts a fixed.Int26_6 value to float64.
//
// Takes value (fixed.Int26_6) which is the fixed-point value.
//
// Returns float64 which is the floating-point equivalent.
func fixedToFloat(value fixed.Int26_6) float64 {
	return float64(value) / fixedPointScale
}

// replaceControlCharacters turns C0 control characters and DEL into spaces before
// shaping.
//
// Takes runes ([]rune) which is the text to clean, changed in place so that each glyph
// still maps to the character at the same index.
func replaceControlCharacters(runes []rune) {
	for i, r := range runes {
		if r < ' ' || r == asciiDelete {
			runes[i] = ' '
		}
	}
}

// cssPixelsToFixedSize converts a CSS pixel size into go-text's fixed.Int26_6 scale,
// clamping invalid or overflowing values safely.
//
// Takes cssPixelSize (float64) which is the font size in CSS pixels.
//
// Returns fixed.Int26_6 which is safe to pass to HarfBuzz shaping.
func cssPixelsToFixedSize(cssPixelSize float64) fixed.Int26_6 {
	if math.IsNaN(cssPixelSize) || math.IsInf(cssPixelSize, 0) || cssPixelSize <= 0 {
		return 0
	}
	scaled := cssPixelSize * fixedPointScale
	if scaled >= float64(math.MaxInt32) {
		return fixed.Int26_6(math.MaxInt32)
	}
	return fixed.Int26_6(safeconv.Int64ToInt32(int64(scaled)))
}

// shapeCacheEntryBytes estimates the memory footprint of one shapeCache entry in bytes.
//
// Takes key (shapeCacheKey) which holds the cached text string.
// Takes entry (shapeCacheEntry) which holds the cached glyph slice.
//
// Returns int which is the estimated byte size of the entry.
func shapeCacheEntryBytes(key shapeCacheKey, entry shapeCacheEntry) int {
	return shapeCacheEntryOverheadBytes + len(key.text) + len(entry.glyphs)*shapeCacheGlyphBytes
}
