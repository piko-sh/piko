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

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safeconv"
)

const (
	// DefaultFontTableCacheMaxEntries is the default number of font blobs the parsed table
	// cache holds. When it is full, the least recently used entries are evicted, so
	// short-lived blobs (such as subset or instanced fonts) cannot keep long-lived fonts
	// out.
	DefaultFontTableCacheMaxEntries = 64

	// DefaultFontTableCacheMaxBytes is the default bound on the total memory held by cached
	// directory fingerprints and table span slices. Cached entries never pin raw font
	// buffers.
	DefaultFontTableCacheMaxBytes = 512 << 10

	// ttfTablesCacheTTL removes parsed directory entries after this duration.
	ttfTablesCacheTTL = 30 * time.Minute

	// ttfTablesCacheKeyOverheadBytes approximates the per-entry map key and metadata cost.
	ttfTablesCacheKeyOverheadBytes = 128

	// ttfTableSpanBytes approximates the byte cost of one cached table span and its tag.
	ttfTableSpanBytes = 36

	// fontDirectoryFingerprintMaxLength caps how many bytes of the TTF header and table
	// directory are used as a font fingerprint. Real fonts have far fewer tables than this
	// allows, so the cap only matters for broken or hostile input.
	fontDirectoryFingerprintMaxLength = ttfHeaderSize + 256*ttfDirectoryEntrySize
)

// FontDescriptorInfo holds the metrics extracted from a TrueType font, needed for the PDF
// FontDescriptor dictionary.
type FontDescriptorInfo struct {
	// PostScriptName holds the font's PostScript name from the name table.
	PostScriptName string

	// BBox holds the font bounding box as [xMin, yMin, xMax, yMax] in font units.
	BBox [4]int

	// ItalicAngle holds the italic angle in degrees from the post table.
	ItalicAngle float64

	// UnitsPerEm holds the number of font design units per em.
	UnitsPerEm int

	// Ascent holds the typographic ascent in font design units.
	Ascent int

	// Descent holds the typographic descent in font design units (typically negative).
	Descent int

	// CapHeight holds the height of capital letters in font design units.
	CapHeight int

	// StemV holds the dominant vertical stem width estimate.
	StemV int

	// Flags holds the PDF font descriptor flags bitmask.
	Flags int
}

// FontHorizontalMetrics holds parsed views of the tables needed for per-glyph advance
// width and unitsPerEm queries.
//
// Parsing the TTF table directory is costly, and the painter asks for an advance for each
// glyph of each text run, so a font is parsed once and the result reused. The hmtx slice
// points into the raw font bytes and does not copy them.
type FontHorizontalMetrics struct {
	// hmtx is a view over the raw font's hmtx table.
	hmtx []byte

	// unitsPerEmValue is the head table's unitsPerEm, or the default when absent.
	unitsPerEmValue int

	// numberOfHMetrics is the hhea table's numberOfHMetrics count.
	numberOfHMetrics int
}

// ttfTableSpan records one table's tag and byte range within a raw TTF blob without
// holding any reference to the raw font slice.
type ttfTableSpan struct {
	// tag is the four-byte OpenType table tag.
	tag string

	// offset is the starting byte offset of the table in the font.
	offset int

	// length is the byte length of the table in the font.
	length int
}

// ttfTablesCacheKey identifies a font blob by its byte length and the SHA-256 digest of
// its header and table directory.
type ttfTablesCacheKey struct {
	// length is the font byte length.
	length int

	// digest is the SHA-256 hash of the font's header and table directory.
	digest [sha256.Size]byte
}

// ttfTablesCacheEntry holds parsed table spans for one font in the table cache. It keeps
// only the small table directory copy and offset spans, never referencing raw font bytes.
type ttfTablesCacheEntry struct {
	// expiresAt is the time after which this entry is no longer served.
	expiresAt time.Time

	// directory is a copy of the font's header and table directory at parse time, used to
	// guard against hash collisions.
	directory []byte

	// spans records each table's tag, offset, and length in the font.
	spans []ttfTableSpan

	// byteWeight is the estimated memory footprint of this entry in bytes.
	byteWeight int
}

// FontTableCacheLimits bounds the process-wide cache of parsed TrueType table
// directories.
type FontTableCacheLimits struct {
	// MaxEntries is the largest number of fonts held. Zero or less keeps
	// DefaultFontTableCacheMaxEntries.
	MaxEntries int

	// MaxBytes is the largest total estimated size, in bytes, of cached entries. Zero or
	// less keeps DefaultFontTableCacheMaxBytes.
	MaxBytes int64
}

// ttfTablesMemo is the bounded memo backing the parsed table cache.
type ttfTablesMemo = boundedmemo.Memo[ttfTablesCacheKey, ttfTablesCacheEntry]

// ttfTablesClockHolder wraps the clock used for table cache TTL expiry so it can be
// swapped atomically.
type ttfTablesClockHolder struct {
	// clock provides the current time for TTL checks.
	clock clock.Clock
}

// glyphTextMapping pairs a glyph ID with its display text.
type glyphTextMapping struct {
	// text holds the Unicode display text for this glyph.
	text string

	// glyphID holds the font glyph identifier.
	glyphID uint16
}

// lineBuilder accumulates text output into a byte slice.
type lineBuilder struct {
	// data holds the accumulated output bytes.
	data []byte
}

var (
	// ttfTablesCache keeps parsed table spans for each font blob in a boundedmemo.Memo
	// bounded by entry count and estimated bytes, evicting the least recently used fonts
	// first. clearTTFTablesCache swaps in a fresh memo.
	//
	// A paint parses the same few fonts several times (metrics, subsetting, name lookup), so
	// caching the parsed spans saves directory decoding work while never pinning caller font
	// buffers in memory.
	ttfTablesCache atomic.Pointer[ttfTablesMemo]

	// ttfTablesCacheClock holds the clock used for TTL expiry, or nil for the real system
	// clock.
	ttfTablesCacheClock atomic.Pointer[ttfTablesClockHolder]

	// ttfTablesCacheLimits holds the configured cache limits, or nil for the defaults.
	ttfTablesCacheLimits atomic.Pointer[FontTableCacheLimits]
)

// UnitsPerEm returns the font's unitsPerEm, using the same fallback as FontUnitsPerEm.
//
// Returns int which is the unitsPerEm value.
func (metrics *FontHorizontalMetrics) UnitsPerEm() int {
	return metrics.unitsPerEmValue
}

// AdvanceWidth returns the advance width in font design units for the given glyph ID.
//
// Takes glyphID (uint16) which is the glyph to query.
//
// Returns int which is the advance width in font design units, or 0 when the hmtx table
// does not cover the glyph.
func (metrics *FontHorizontalMetrics) AdvanceWidth(glyphID uint16) int {
	glyphIndex := int(glyphID)

	entryIndex := glyphIndex
	if glyphIndex >= metrics.numberOfHMetrics {
		if metrics.numberOfHMetrics <= 0 {
			return 0
		}
		entryIndex = metrics.numberOfHMetrics - 1
	}

	offset := entryIndex * hmtxBytesPerEntry
	if offset+fieldSize16 > len(metrics.hmtx) {
		return 0
	}
	return int(binary.BigEndian.Uint16(metrics.hmtx[offset:]))
}

// writeString appends a literal string to the output.
//
// Takes text (string) which holds the text to append.
func (b *lineBuilder) writeString(text string) {
	b.data = append(b.data, text...)
}

// writeFormatted appends a formatted string to the output.
//
// Takes format (string) which holds the format specifier.
// Takes arguments (...any) which supplies the values substituted into the format string.
func (b *lineBuilder) writeFormatted(format string, arguments ...any) {
	b.data = fmt.Appendf(b.data, format, arguments...)
}

// string returns the accumulated output as a string.
//
// Returns string which holds the complete output text.
func (b *lineBuilder) string() string {
	return string(b.data)
}

// FontUnitsPerEm returns the unitsPerEm value from the font's head table.
// Returns 1000 as a fallback if the table is missing or too short.
//
// Takes rawFont ([]byte) which is the raw TTF file.
//
// Returns the unitsPerEm value.
func FontUnitsPerEm(rawFont []byte) int {
	tables, err := parseTTFTables(rawFont)
	if err != nil {
		return defaultUnitsPerEm
	}
	headData, exists := tables[tableTagHead]
	if !exists || len(headData) < headUnitsPerEmEnd {
		return defaultUnitsPerEm
	}
	return int(binary.BigEndian.Uint16(headData[headUnitsPerEmOffset:headUnitsPerEmEnd]))
}

// GlyphAdvanceWidth returns the advance width in font design units for the given glyph
// ID, reading directly from the hmtx table.
//
// Takes rawFont ([]byte) which is the raw TTF file.
// Takes glyphID (uint16) which is the glyph to query.
//
// Returns the advance width in font design units.
func GlyphAdvanceWidth(rawFont []byte, glyphID uint16) int {
	tables, err := parseTTFTables(rawFont)
	if err != nil {
		return 0
	}
	metrics := horizontalMetricsFromTables(tables)
	return metrics.AdvanceWidth(glyphID)
}

// ParseFontHorizontalMetrics parses a raw TrueType font's horizontal metric tables once,
// for repeated AdvanceWidth and UnitsPerEm queries.
//
// Takes rawFont ([]byte) which is the raw TTF file; the result points into it.
//
// Returns *FontHorizontalMetrics which answers metric queries without parsing again.
// Returns error when the font's table directory cannot be parsed.
func ParseFontHorizontalMetrics(rawFont []byte) (*FontHorizontalMetrics, error) {
	tables, err := parseTTFTables(rawFont)
	if err != nil {
		return nil, fmt.Errorf("parsing horizontal metrics: %w", err)
	}
	return new(horizontalMetricsFromTables(tables)), nil
}

// horizontalMetricsFromTables reads the unitsPerEm and hmtx details from parsed tables.
//
// Takes tables (map[string][]byte) which holds the parsed TTF tables.
//
// Returns FontHorizontalMetrics which holds the metric views. When hhea or hmtx is
// missing or too short, AdvanceWidth answers 0 for every glyph.
func horizontalMetricsFromTables(tables map[string][]byte) FontHorizontalMetrics {
	unitsPerEm := defaultUnitsPerEm
	if headData, exists := tables[tableTagHead]; exists && len(headData) >= headUnitsPerEmEnd {
		unitsPerEm = int(binary.BigEndian.Uint16(headData[headUnitsPerEmOffset:headUnitsPerEmEnd]))
	}

	var hmtx []byte
	numberOfHMetrics := 0
	hheaData, hheaExists := tables["hhea"]
	hmtxData, hmtxExists := tables["hmtx"]
	if hheaExists && hmtxExists && len(hheaData) >= hheaMinBytes {
		numberOfHMetrics = int(binary.BigEndian.Uint16(hheaData[hheaNumHMetricsOffset:hheaNumHMetricsEnd]))
		hmtx = hmtxData
	}

	return FontHorizontalMetrics{
		hmtx:             hmtx,
		unitsPerEmValue:  unitsPerEm,
		numberOfHMetrics: numberOfHMetrics,
	}
}

// ExtractFontDescriptor reads a raw TrueType font and extracts the metrics needed for a
// PDF FontDescriptor dictionary.
//
// Takes rawFont ([]byte) which is the raw TTF file bytes.
//
// Returns *FontDescriptorInfo with the extracted metrics.
// Returns error if required tables are missing or malformed.
func ExtractFontDescriptor(rawFont []byte) (*FontDescriptorInfo, error) {
	tables, err := parseTTFTables(rawFont)
	if err != nil {
		return nil, err
	}

	headData, headExists := tables[tableTagHead]
	if !headExists || len(headData) < headMinBytes {
		return nil, errors.New("font_tables: missing or too short head table")
	}

	info := &FontDescriptorInfo{}
	info.UnitsPerEm = int(binary.BigEndian.Uint16(headData[headUnitsPerEmOffset:headUnitsPerEmEnd]))
	info.BBox = readHeadBBox(headData)

	populateOS2Metrics(tables, info)
	populateItalicAngle(tables, info)

	info.PostScriptName = extractPostScriptName(tables)
	if info.PostScriptName == "" {
		info.PostScriptName = "Unknown"
	}

	return info, nil
}

// readHeadBBox reads the four bounding-box values from the head table.
//
// Takes headData ([]byte) which holds the raw head table bytes.
//
// Returns [fieldSize32]int which holds the bounding box values as [xMin, yMin, xMax,
// yMax] in font design units.
func readHeadBBox(headData []byte) [fieldSize32]int {
	return [fieldSize32]int{
		int(safeconv.Uint16ToInt16(binary.BigEndian.Uint16(headData[headBBoxOffset : headBBoxOffset+fieldSize16]))),
		int(safeconv.Uint16ToInt16(binary.BigEndian.Uint16(headData[headBBoxOffset+fieldSize16 : headBBoxOffset+fieldSize32]))),
		int(safeconv.Uint16ToInt16(binary.BigEndian.Uint16(headData[headBBoxOffset+fieldSize32 : headBBoxOffset+maxpMinBytes]))),
		int(safeconv.Uint16ToInt16(binary.BigEndian.Uint16(headData[headBBoxOffset+maxpMinBytes : headBBoxOffset+hheaMinDataEndOffset]))),
	}
}

// populateOS2Metrics fills ascent, descent, cap height, stemV, and flags from the OS/2
// table (falling back to hhea if OS/2 is absent).
//
// Takes tables (map[string][]byte) which holds the parsed TTF tables.
// Takes info (*FontDescriptorInfo) which holds the descriptor to populate.
func populateOS2Metrics(tables map[string][]byte, info *FontDescriptorInfo) {
	if os2Data, exists := tables["OS/2"]; exists && len(os2Data) >= os2MinBytes {
		info.Ascent = int(safeconv.Uint16ToInt16(binary.BigEndian.Uint16(os2Data[os2AscentOffset:os2AscentEnd])))
		info.Descent = int(safeconv.Uint16ToInt16(binary.BigEndian.Uint16(os2Data[os2DescentOffset:os2DescentEnd])))

		weightClass := int(binary.BigEndian.Uint16(os2Data[os2WeightClassOffset:os2WeightClassEnd]))
		info.StemV = stemVBase + stemVScale*(weightClass-stemVWeightOffset)/stemVWeightDivisor

		if len(os2Data) >= os2CapHeightMinBytes {
			info.CapHeight = int(safeconv.Uint16ToInt16(binary.BigEndian.Uint16(os2Data[os2CapHeightOffset:os2CapHeightEnd])))
		}

		info.Flags = deriveFlags(os2Data)
	} else if hheaData, exists := tables["hhea"]; exists && len(hheaData) >= hheaMinDataEndOffset {
		info.Ascent = int(safeconv.Uint16ToInt16(binary.BigEndian.Uint16(hheaData[hheaAscentOffset:hheaDescentOffset])))
		info.Descent = int(safeconv.Uint16ToInt16(binary.BigEndian.Uint16(hheaData[hheaDescentOffset:hheaMinDataEndOffset])))
		info.StemV = stemVFallback
		info.Flags = pdfFlagNonSymbolic
	}

	if info.CapHeight == 0 {
		info.CapHeight = info.Ascent
	}
}

// populateItalicAngle reads the italic angle from the post table.
//
// Takes tables (map[string][]byte) which holds the parsed TTF tables.
// Takes info (*FontDescriptorInfo) which holds the descriptor to populate.
func populateItalicAngle(tables map[string][]byte, info *FontDescriptorInfo) {
	postData, exists := tables["post"]
	if !exists || len(postData) < postItalicAngleEnd {
		return
	}
	fixedAngle := binary.BigEndian.Uint32(postData[postItalicAngleOffset:postItalicAngleEnd])
	integerPart := safeconv.Uint32ToInt16(fixedAngle >> ttfDirectoryEntrySize)
	fractionalPart := float64(fixedAngle&bmpMaxCodepoint) / postFixedPointDivisor
	info.ItalicAngle = float64(integerPart) + fractionalPart
}

// parseTTFTables finds the tables in a TTF file.
//
// The returned slices alias raw and must be treated as read-only. Concurrent calls are
// safe while raw is immutable. The cache retains table locations rather than raw.
//
// Takes raw ([]byte) which holds the raw TTF file bytes.
//
// Returns map[string][]byte which maps each table tag to its data slice.
// Returns error when the file is too short or a table extends beyond the file.
func parseTTFTables(raw []byte) (map[string][]byte, error) {
	if len(raw) < ttfHeaderSize {
		return parseTTFTablesUncached(raw)
	}
	numberOfTables := int(binary.BigEndian.Uint16(raw[fieldSize32:maxpMinBytes]))
	directoryLength := ttfHeaderSize + numberOfTables*ttfDirectoryEntrySize
	if directoryLength > len(raw) || directoryLength > fontDirectoryFingerprintMaxLength {
		return parseTTFTablesUncached(raw)
	}

	fingerprint := raw[:directoryLength]
	key := ttfTablesCacheKey{
		length: len(raw),
		digest: sha256.Sum256(fingerprint),
	}
	memo := loadTTFTablesCache()
	now := ttfTablesCacheNow()
	if cached, exists := memo.Get(key); exists && !now.After(cached.expiresAt) && bytes.Equal(fingerprint, cached.directory) {
		return tablesFromSpans(raw, cached.spans), nil
	}

	spans, err := parseTTFTableSpans(raw)
	if err != nil {
		return nil, err
	}

	directoryCopy := bytes.Clone(fingerprint)
	weight := ttfTablesCacheKeyOverheadBytes + len(directoryCopy) + len(spans)*ttfTableSpanBytes
	storeParsedTables(memo, key, ttfTablesCacheEntry{
		expiresAt:  now.Add(ttfTablesCacheTTL),
		directory:  directoryCopy,
		spans:      spans,
		byteWeight: weight,
	})
	return tablesFromSpans(raw, spans), nil
}

// storeParsedTables caches parsed table spans within the entry and byte limits.
//
// Cache updates are serialised and evict the least recently used entries first. An
// oversized entry replaces any older entry for its key with a cache miss.
//
// Takes memo (*ttfTablesMemo) which is the active table cache.
// Takes key (ttfTablesCacheKey) which identifies the font blob by content and length.
// Takes entry (ttfTablesCacheEntry) which holds the parsed table spans and weight.
func storeParsedTables(memo *ttfTablesMemo, key ttfTablesCacheKey, entry ttfTablesCacheEntry) {
	_ = memo.Put(key, entry)
}

// loadTTFTablesCache returns the active parsed table cache, creating it on first use.
//
// If several callers initialise the cache together, they all receive the same cache.
//
// Returns *ttfTablesMemo which is the active table cache.
func loadTTFTablesCache() *ttfTablesMemo {
	if memo := ttfTablesCache.Load(); memo != nil {
		return memo
	}
	ttfTablesCache.CompareAndSwap(nil, newTTFTablesMemo())
	return ttfTablesCache.Load()
}

// newTTFTablesMemo builds an empty parsed table cache bounded by entry count and bytes.
//
// Returns *ttfTablesMemo which is empty and ready for use.
func newTTFTablesMemo() *ttfTablesMemo {
	limits := activeFontTableCacheLimits()
	return boundedmemo.New(
		boundedmemo.WithMaxEntries[ttfTablesCacheKey, ttfTablesCacheEntry](limits.MaxEntries),
		boundedmemo.WithMaxBytes(limits.MaxBytes, ttfTablesCacheEntryWeight),
	)
}

// DefaultFontTableCacheLimits returns the limits the parsed font table cache uses when
// none are configured.
//
// Returns FontTableCacheLimits which holds the default limits.
func DefaultFontTableCacheLimits() FontTableCacheLimits {
	return FontTableCacheLimits{
		MaxEntries: DefaultFontTableCacheMaxEntries,
		MaxBytes:   DefaultFontTableCacheMaxBytes,
	}
}

// configureTTFTablesCache replaces the table cache with one that uses new limits.
//
// Nonpositive limits use their defaults. A render that already holds the old cache may
// still finish using it.
//
// Takes limits (FontTableCacheLimits) which holds the requested limits.
func configureTTFTablesCache(limits FontTableCacheLimits) {
	resolved := DefaultFontTableCacheLimits()
	if limits.MaxEntries > 0 {
		resolved.MaxEntries = limits.MaxEntries
	}
	if limits.MaxBytes > 0 {
		resolved.MaxBytes = limits.MaxBytes
	}
	ttfTablesCacheLimits.Store(&resolved)
	clearTTFTablesCache()
}

// activeFontTableCacheLimits returns the configured cache limits, or the defaults.
//
// Returns FontTableCacheLimits which holds the limits new memos are built with.
func activeFontTableCacheLimits() FontTableCacheLimits {
	if limits := ttfTablesCacheLimits.Load(); limits != nil {
		return *limits
	}
	return DefaultFontTableCacheLimits()
}

// ttfTablesCacheEntryWeight returns the estimated byte weight of a cached entry.
//
// Takes entry (ttfTablesCacheEntry) which is the entry to measure.
//
// Returns int64 which is the entry's recorded byte weight.
func ttfTablesCacheEntryWeight(_ ttfTablesCacheKey, entry ttfTablesCacheEntry) int64 {
	return int64(entry.byteWeight)
}

// ttfTablesCacheNow returns the current time from the table cache clock.
//
// Returns time.Time which is the injected clock's time, or the real system time.
func ttfTablesCacheNow() time.Time {
	if holder := ttfTablesCacheClock.Load(); holder != nil && holder.clock != nil {
		return holder.clock.Now()
	}
	return clock.RealClock().Now()
}

// clearTTFTablesCache atomically replaces the cache with an empty one.
func clearTTFTablesCache() {
	ttfTablesCache.Store(newTTFTablesMemo())
}

// tablesFromSpans materialises a table slice map pointing into raw from cached spans.
//
// Takes raw ([]byte) which holds the caller's raw TTF bytes.
// Takes spans ([]ttfTableSpan) which holds validated table ranges.
//
// Returns map[string][]byte which maps each table tag to its slice in raw.
func tablesFromSpans(raw []byte, spans []ttfTableSpan) map[string][]byte {
	tables := make(map[string][]byte, len(spans))
	for _, span := range spans {
		tables[span.tag] = raw[span.offset : span.offset+span.length]
	}
	return tables
}

// fontDirectoryFingerprint returns the font's TTF header and table directory, which hold
// a checksum for every table, as a short view that identifies the font content. The view
// is capped at fontDirectoryFingerprintMaxLength bytes and never runs past the end of
// raw.
//
// Takes raw ([]byte) which holds the raw TTF file bytes.
//
// Returns []byte which is a view into raw; callers that keep it must copy it.
func fontDirectoryFingerprint(raw []byte) []byte {
	length := len(raw)
	if length >= ttfHeaderSize {
		numberOfTables := int(binary.BigEndian.Uint16(raw[fieldSize32:maxpMinBytes]))
		length = min(length, ttfHeaderSize+numberOfTables*ttfDirectoryEntrySize)
	}
	return raw[:min(length, fontDirectoryFingerprintMaxLength)]
}

// parseTTFTableSpans validates a raw TTF directory and returns its table spans.
//
// Takes raw ([]byte) which holds the raw TTF file bytes.
//
// Returns []ttfTableSpan which holds each table's tag and byte range.
// Returns error when the file is too short or a table extends beyond the file.
func parseTTFTableSpans(raw []byte) ([]ttfTableSpan, error) {
	if len(raw) < ttfHeaderSize {
		return nil, errors.New("font_tables: file too short for TTF header")
	}

	numberOfTables := int(binary.BigEndian.Uint16(raw[fieldSize32:maxpMinBytes]))
	if len(raw) < ttfHeaderSize+numberOfTables*ttfDirectoryEntrySize {
		return nil, errors.New("font_tables: file too short for table directory")
	}

	spans := make([]ttfTableSpan, 0, numberOfTables)
	for i := range numberOfTables {
		directoryOffset := ttfHeaderSize + i*ttfDirectoryEntrySize
		tag := string(raw[directoryOffset : directoryOffset+fieldSize32])
		tableOffset := int64(binary.BigEndian.Uint32(
			raw[directoryOffset+hheaMinDataEndOffset : directoryOffset+cmapHeaderLength],
		))
		tableLength := int64(binary.BigEndian.Uint32(
			raw[directoryOffset+cmapHeaderLength : directoryOffset+ttfDirectoryEntrySize],
		))
		if tableOffset < 0 || tableLength < 0 || tableOffset+tableLength > int64(len(raw)) {
			return nil, fmt.Errorf("font_tables: table %q extends beyond file", tag)
		}
		spans = append(spans, ttfTableSpan{
			tag:    tag,
			offset: int(tableOffset),
			length: int(tableLength),
		})
	}

	return spans, nil
}

// parseTTFTablesUncached parses a raw TTF file into a map of table tag to table data.
//
// Takes raw ([]byte) which holds the raw TTF file bytes.
//
// Returns map[string][]byte which maps each table tag to its data slice.
// Returns error when the file is too short or a table extends beyond the file.
func parseTTFTablesUncached(raw []byte) (map[string][]byte, error) {
	spans, err := parseTTFTableSpans(raw)
	if err != nil {
		return nil, err
	}
	return tablesFromSpans(raw, spans), nil
}

// extractPostScriptName reads the PostScript name (name ID 6) from the name table,
// preferring Windows platform encoding.
//
// Takes tables (map[string][]byte) which holds the parsed TTF tables.
//
// Returns string which holds the PostScript name, or empty if not found.
func extractPostScriptName(tables map[string][]byte) string {
	nameData, exists := tables["name"]
	if !exists || len(nameData) < nameMinBytes {
		return ""
	}

	numberOfRecords := int(binary.BigEndian.Uint16(nameData[fieldSize16:fieldSize32]))
	stringOffset := int(binary.BigEndian.Uint16(nameData[fieldSize32:nameMinBytes]))

	for i := range numberOfRecords {
		recordOffset := nameMinBytes + i*nameRecordSize
		if recordOffset+nameRecordSize > len(nameData) {
			break
		}

		platformID := binary.BigEndian.Uint16(nameData[recordOffset:])
		nameID := binary.BigEndian.Uint16(nameData[recordOffset+nameMinBytes:])
		stringLength := int(binary.BigEndian.Uint16(nameData[recordOffset+hheaMinDataEndOffset:]))
		stringStart := stringOffset + int(binary.BigEndian.Uint16(nameData[recordOffset+glyfHeaderMinBytes:]))

		if nameID != nameIDPostScript {
			continue
		}
		if stringStart+stringLength > len(nameData) {
			continue
		}

		rawString := nameData[stringStart : stringStart+stringLength]

		if platformID == namePlatformWindows {
			return decodeUTF16BE(rawString)
		}
		if platformID == namePlatformMacintosh {
			return string(rawString)
		}
	}

	return ""
}

// decodeUTF16BE decodes a big-endian UTF-16 byte slice into a Go string, combining
// surrogate pairs into supplementary-plane runes. A trailing odd byte is ignored.
//
// Takes data ([]byte) which holds the UTF-16 BE encoded bytes.
//
// Returns string which holds the decoded text.
func decodeUTF16BE(data []byte) string {
	units := make([]uint16, 0, len(data)/fieldSize16)
	for index := 0; index+1 < len(data); index += fieldSize16 {
		units = append(units, binary.BigEndian.Uint16(data[index:]))
	}
	return string(utf16.Decode(units))
}

// deriveFlags computes PDF font descriptor flags from the OS/2 table data.
//
// Takes os2Data ([]byte) which holds the raw OS/2 table bytes.
//
// Returns int which holds the PDF font descriptor flags bitmask.
func deriveFlags(os2Data []byte) int {
	flags := 0

	panoseFamily := os2Data[os2PanoseFamilyOffset]
	if panoseFamily == os2PanoseFamilySerif {
		flags |= pdfFlagSerif
	}
	if panoseFamily == os2PanoseFamilyScript {
		flags |= pdfFlagFixedPitch
	}

	flags |= pdfFlagNonSymbolic

	italicFlag := binary.BigEndian.Uint16(os2Data[os2FSTypeOffset:os2FSTypeEnd])
	if italicFlag&os2FSSelectionItalic != 0 ||
		(len(os2Data) >= os2FSSelectionFieldLen && os2Data[os2FSSelectionFieldLen-1]&os2FSSelectionItalicBit != 0) {
		flags |= pdfFlagItalic
	}

	return flags
}

// HasFvarTable reports whether the raw TrueType font data contains an fvar table,
// indicating it is a variable font.
//
// Takes rawFont ([]byte) which holds the raw TTF file bytes.
//
// Returns bool indicating whether an fvar table is present.
func HasFvarTable(rawFont []byte) bool {
	tables, err := parseTTFTables(rawFont)
	if err != nil {
		return false
	}
	_, exists := tables["fvar"]
	return exists
}

// SanitisePostScriptName ensures a PostScript name is valid for PDF.
//
// Takes name (string) which holds the raw PostScript name to sanitise.
//
// Returns string which holds the sanitised name with invalid characters removed.
func SanitisePostScriptName(name string) string {
	result := make([]byte, 0, len(name))
	for _, character := range name {
		switch {
		case character == ' ':
			result = append(result, '-')
		case character >= '!' && character <= '~' &&
			character != '[' && character != ']' &&
			character != '(' && character != ')' &&
			character != '{' && character != '}' &&
			character != '<' && character != '>' &&
			character != '/' && character != '%':
			result = append(result, safeconv.RuneToByte(character))
		}
	}
	return string(result)
}

// GenerateSubsetTag produces a 6-letter uppercase tag from used glyph IDs.
//
// Takes glyphs (map[uint16]rune) which maps glyph IDs to their Unicode codepoints.
//
// Returns string which holds the 6-letter subset tag.
func GenerateSubsetTag(glyphs map[uint16]rune) string {
	var hash uint32
	for glyphID := range glyphs {
		hash ^= uint32(glyphID) * subsetTagHashMultiplier
	}
	var tag [subsetTagLength]byte
	for i := range tag {
		tag[i] = 'A' + safeconv.Uint32ToByte(hash%subsetTagAlphabetSize) //nolint:gosec // loop bounded by array size
		hash /= subsetTagAlphabetSize
	}
	return string(tag[:])
}

// BuildToUnicodeCMap generates a ToUnicode CMap stream mapping glyph IDs to Unicode
// strings for text search and copy-paste support.
//
// Each glyph maps to the full cluster string, so ligature glyphs (e.g. "fi") produce
// multi-character entries that PDF viewers can extract correctly.
//
// Takes usedGlyphs (map[uint16]string) which maps glyph IDs to their display text
// strings.
//
// Returns string which holds the complete CMap stream content.
func BuildToUnicodeCMap(usedGlyphs map[uint16]string) string {
	mappings := collectGlyphMappings(usedGlyphs)

	var builder lineBuilder
	writeCMapHeader(&builder)
	writeCMapMappings(&builder, mappings)
	writeCMapFooter(&builder)

	return builder.string()
}

// collectGlyphMappings returns the mappable glyph-to-text pairs from usedGlyphs, sorted
// by glyph ID.
//
// Glyphs are kept regardless of plane: supplementary-plane (astral) text such as emoji is
// encoded as UTF-16 surrogate pairs by the CMap writer, so only the notdef glyph and
// glyphs with no recorded text are dropped.
//
// Takes usedGlyphs (map[uint16]string) which maps glyph IDs to their display text.
//
// Returns []glyphTextMapping sorted by glyph ID.
func collectGlyphMappings(usedGlyphs map[uint16]string) []glyphTextMapping {
	var mappings []glyphTextMapping
	for glyphID, text := range usedGlyphs {
		if glyphID == 0 || text == "" {
			continue
		}
		mappings = append(mappings, glyphTextMapping{glyphID: glyphID, text: text})
	}
	slices.SortFunc(mappings, func(a, b glyphTextMapping) int {
		return cmp.Compare(a.glyphID, b.glyphID)
	})
	return mappings
}

// missingToUnicodeGlyphs returns the IDs of glyphs that are drawn but carry no recorded
// Unicode text and so would extract as nothing.
//
// The notdef glyph (0) is excluded. A well-formed render leaves this empty; a non-empty
// result means some on-page text is not machine-readable.
//
// Takes usedGlyphs (map[uint16]string) which maps glyph IDs to their display text.
//
// Returns []uint16 sorted ascending.
func missingToUnicodeGlyphs(usedGlyphs map[uint16]string) []uint16 {
	var missing []uint16
	for glyphID, text := range usedGlyphs {
		if glyphID == 0 {
			continue
		}
		if text == "" {
			missing = append(missing, glyphID)
		}
	}
	slices.Sort(missing)
	return missing
}

// writeCMapHeader writes the CMap preamble.
//
// Takes builder (*lineBuilder) which holds the output builder to write into.
func writeCMapHeader(builder *lineBuilder) {
	builder.writeString("/CIDInit /ProcSet findresource begin\n")
	builder.writeString("12 dict begin\n")
	builder.writeString("begincmap\n")
	builder.writeString("/CIDSystemInfo\n")
	builder.writeString("<< /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n")
	builder.writeString("/CMapName /Adobe-Identity-UCS def\n")
	builder.writeString("/CMapType 2 def\n")
	builder.writeString("1 begincodespacerange\n")
	builder.writeString("<0000> <FFFF>\n")
	builder.writeString("endcodespacerange\n")
}

// writeCMapMappings writes the bfchar chunks for the given mappings.
//
// Takes builder (*lineBuilder) which holds the output builder to write into.
// Takes mappings ([]glyphTextMapping) which holds the glyph-to-text pairs to write.
func writeCMapMappings(builder *lineBuilder, mappings []glyphTextMapping) {
	for chunkStart := 0; chunkStart < len(mappings); chunkStart += toUnicodeChunkSize {
		chunkEnd := min(chunkStart+toUnicodeChunkSize, len(mappings))
		chunk := mappings[chunkStart:chunkEnd]

		builder.writeFormatted("%d beginbfchar\n", len(chunk))
		for _, entry := range chunk {
			builder.writeFormatted("<%04X> ", entry.glyphID)
			builder.writeString("<")
			for _, r := range entry.text {
				builder.writeString(utf16BEUnitsHex(r))
			}
			builder.writeString(">\n")
		}
		builder.writeString("endbfchar\n")
	}
}

// writeCMapFooter writes the CMap closing lines.
//
// Takes builder (*lineBuilder) which holds the output builder to write into.
func writeCMapFooter(builder *lineBuilder) {
	builder.writeString("endcmap\n")
	builder.writeString("CMapName currentdict /CMap defineresource pop\n")
	builder.writeString("end\n")
	builder.writeString("end\n")
}
