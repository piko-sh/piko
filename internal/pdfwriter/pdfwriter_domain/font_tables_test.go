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

//go:build !integration

package pdfwriter_domain

import (
	"crypto/sha256"
	"encoding/binary"
	"runtime"
	"testing"
	"time"
	"weak"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/fonts"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safeconv"
)

const (
	os2FSTypeEmbedding uint16 = 0x0008
)

func TestFontUnitsPerEm(t *testing.T) {
	t.Parallel()

	t.Run("NotoSans regular returns correct unitsPerEm", func(t *testing.T) {
		t.Parallel()
		got := FontUnitsPerEm(fonts.NotoSansRegularTTF)

		assert.EqualValues(t, 1000, got)
	})

	t.Run("empty data returns fallback", func(t *testing.T) {
		t.Parallel()
		got := FontUnitsPerEm(nil)
		assert.EqualValues(t, 1000, got, "expected fallback")
	})

	t.Run("truncated data returns fallback", func(t *testing.T) {
		t.Parallel()
		got := FontUnitsPerEm([]byte{0, 1, 0, 0})
		assert.EqualValues(t, 1000, got, "expected fallback")
	})
}

func TestHasFvarTable(t *testing.T) {
	t.Parallel()

	t.Run("NotoSans regular is not variable", func(t *testing.T) {
		t.Parallel()
		assert.False(t, HasFvarTable(fonts.NotoSansRegularTTF), "expected NotoSans regular to NOT have fvar table")
	})

	t.Run("empty data returns false", func(t *testing.T) {
		t.Parallel()
		assert.False(t, HasFvarTable(nil), "expected nil data to return false")
	})

	t.Run("truncated data returns false", func(t *testing.T) {
		t.Parallel()
		assert.False(t, HasFvarTable([]byte{0, 1, 0, 0, 0, 1}), "expected truncated data to return false")
	})
}

func TestSanitisePostScriptName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "already valid", input: "NotoSans-Regular", want: "NotoSans-Regular"},
		{name: "spaces become hyphens", input: "Noto Sans", want: "Noto-Sans"},
		{name: "brackets removed", input: "Font[1]", want: "Font1"},
		{name: "parentheses removed", input: "Font(Bold)", want: "FontBold"},
		{name: "braces removed", input: "Font{var}", want: "Fontvar"},
		{name: "angle brackets removed", input: "Font<name>", want: "Fontname"},
		{name: "slash removed", input: "Font/Sub", want: "FontSub"},
		{name: "percent removed", input: "Font%20", want: "Font20"},
		{name: "non-ASCII removed", input: "Fonte\u00e9", want: "Fonte"},
		{name: "empty string", input: "", want: ""},
		{name: "all special chars", input: "[](){}<>/%", want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := SanitisePostScriptName(test.input)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestGenerateSubsetTag(t *testing.T) {
	t.Parallel()

	t.Run("produces 6 uppercase letters", func(t *testing.T) {
		t.Parallel()
		glyphs := map[uint16]rune{
			0:  0,
			36: 'A',
			68: 'e',
		}
		tag := GenerateSubsetTag(glyphs)
		assert.Len(t, tag, 6, "expected 6-character tag")
		for _, c := range tag {
			if c < 'A' || c > 'Z' {
				assert.Failf(t, "non-uppercase character", "expected uppercase letters only, got %c in %q", c, tag)
				break
			}
		}
	})

	t.Run("deterministic for same input", func(t *testing.T) {
		t.Parallel()
		glyphs := map[uint16]rune{0: 0, 42: 'X'}
		tag1 := GenerateSubsetTag(glyphs)
		tag2 := GenerateSubsetTag(glyphs)
		assert.Equal(t, tag1, tag2, "expected deterministic tags")
	})

	t.Run("different glyphs produce different tags", func(t *testing.T) {
		t.Parallel()
		tag1 := GenerateSubsetTag(map[uint16]rune{0: 0, 1: 'A'})
		tag2 := GenerateSubsetTag(map[uint16]rune{0: 0, 999: 'Z'})
		assert.NotEqual(t, tag1, tag2, "expected different tags for different glyph sets")
	})

	t.Run("empty glyph map", func(t *testing.T) {
		t.Parallel()
		tag := GenerateSubsetTag(map[uint16]rune{})
		assert.Len(t, tag, 6, "expected 6-character tag even for empty map")
	})
}

func TestExtractFontDescriptor(t *testing.T) {
	t.Parallel()

	t.Run("NotoSans regular succeeds", func(t *testing.T) {
		t.Parallel()
		info, err := ExtractFontDescriptor(fonts.NotoSansRegularTTF)
		require.NoError(t, err)
		require.NotNil(t, info, "expected non-nil descriptor")
		assert.EqualValues(t, 1000, info.UnitsPerEm)
		assert.NotZero(t, info.Ascent, "expected non-zero Ascent")
		assert.NotZero(t, info.Descent, "expected non-zero Descent")
		assert.NotEqual(t, "", info.PostScriptName)
		assert.NotEqual(t, "Unknown", info.PostScriptName)
	})

	t.Run("nil data returns error", func(t *testing.T) {
		t.Parallel()
		_, err := ExtractFontDescriptor(nil)
		assert.Error(t, err, "expected error for nil data")
	})

	t.Run("truncated data returns error", func(t *testing.T) {
		t.Parallel()
		_, err := ExtractFontDescriptor([]byte{0, 1, 0, 0})
		assert.Error(t, err, "expected error for truncated data")
	})
}

func TestGlyphAdvanceWidth(t *testing.T) {
	t.Parallel()

	t.Run("valid glyph returns non-zero width", func(t *testing.T) {
		t.Parallel()

		width := GlyphAdvanceWidth(fonts.NotoSansRegularTTF, 0)
		assert.NotZero(t, width, "expected non-zero width for glyph 0")
	})

	t.Run("nil data returns zero", func(t *testing.T) {
		t.Parallel()
		width := GlyphAdvanceWidth(nil, 0)
		assert.Zero(t, width, "expected 0 for nil data")
	})
}

func TestBuildToUnicodeCMap(t *testing.T) {
	t.Parallel()

	t.Run("basic mapping", func(t *testing.T) {
		t.Parallel()
		glyphs := map[uint16]string{
			36: "A",
			68: "e",
		}
		cmap := BuildToUnicodeCMap(glyphs)

		assert.Contains(t, cmap, "beginbfchar")
		assert.Contains(t, cmap, "endbfchar")
		assert.Contains(t, cmap, "begincmap")
		assert.Contains(t, cmap, "endcmap")
		assert.Contains(t, cmap, "<0024>", "expected glyph 36 (0x0024) in CMap")
		assert.Contains(t, cmap, "<0044>", "expected glyph 68 (0x0044) in CMap")
	})

	t.Run("skips glyph 0 in bfchar entries", func(t *testing.T) {
		t.Parallel()
		glyphs := map[uint16]string{
			0:  ".notdef",
			36: "A",
		}
		cmap := BuildToUnicodeCMap(glyphs)

		assert.Contains(t, cmap, "1 beginbfchar", "expected exactly 1 bfchar entry (glyph 0 should be excluded)")
	})

	t.Run("empty glyph map", func(t *testing.T) {
		t.Parallel()
		cmap := BuildToUnicodeCMap(map[uint16]string{})
		assert.Contains(t, cmap, "begincmap", "expected begincmap even for empty map")

		assert.NotContains(t, cmap, "beginbfchar", "expected no bfchar entries for empty map")
	})

	t.Run("ligature mapping", func(t *testing.T) {
		t.Parallel()
		glyphs := map[uint16]string{
			100: "fi",
		}
		cmap := BuildToUnicodeCMap(glyphs)
		assert.Contains(t, cmap, "<0064>", "expected glyph 100 (0x0064) in CMap")
		assert.Contains(t, cmap, "<00660069>", "expected ligature decomposed to f+i (<00660069>) in CMap value")
	})

	t.Run("astral codepoint as surrogate pair", func(t *testing.T) {
		t.Parallel()
		glyphs := map[uint16]string{
			200: "\U0001F600",
		}
		cmap := BuildToUnicodeCMap(glyphs)
		assert.Contains(t, cmap, "<D83DDE00>", "expected emoji encoded as UTF-16 surrogate pair")
	})

	t.Run("mixed bmp and astral preserved", func(t *testing.T) {
		t.Parallel()
		glyphs := map[uint16]string{
			201: "x\U0001D400",
		}
		cmap := BuildToUnicodeCMap(glyphs)
		assert.Contains(t, cmap, "<0078D835DC00>", "expected x + astral preserved (<0078D835DC00>)")
	})
}

func TestMissingToUnicodeGlyphs(t *testing.T) {
	t.Parallel()

	t.Run("full coverage reports none", func(t *testing.T) {
		t.Parallel()
		glyphs := map[uint16]string{0: "", 36: "A", 68: "e", 100: "fi"}
		assert.Empty(t, missingToUnicodeGlyphs(glyphs), "expected no missing glyphs")
	})

	t.Run("reports drawn glyphs with no text", func(t *testing.T) {
		t.Parallel()
		glyphs := map[uint16]string{36: "A", 70: "", 50: ""}
		missing := missingToUnicodeGlyphs(glyphs)
		assert.Equal(t, []uint16{50, 70}, missing, "expected sorted [50 70]")
	})
}

func TestDecodeUTF16BE_CombinesSurrogatePairs(t *testing.T) {
	data := []byte{0xD8, 0x3D, 0xDE, 0x00}
	assert.Equal(t, "\U0001F600", decodeUTF16BE(data), "decodeUTF16BE surrogate pair")
	assert.Equal(t, "AB", decodeUTF16BE([]byte{0x00, 0x41, 0x00, 0x42}), "decodeUTF16BE BMP")
}

func TestDeriveFlags_EmbeddingBitDoesNotSetItalic(t *testing.T) {

	os2Data := make([]byte, 96)
	binary.BigEndian.PutUint16(os2Data[os2FSTypeOffset:os2FSTypeEnd], os2FSTypeEmbedding)

	flags := deriveFlags(os2Data)

	require.Zero(t, flags&pdfFlagItalic, "embedding fsType bit must not set the italic flag")
	require.NotZero(t, flags&pdfFlagNonSymbolic, "non-symbolic flag should always be set")
}

func TestDeriveFlags_FSSelectionItalicBitSetsItalic(t *testing.T) {

	os2Data := make([]byte, 96)
	os2Data[os2FSSelectionFieldLen-1] |= os2FSSelectionItalicBit

	flags := deriveFlags(os2Data)

	require.NotZero(t, flags&pdfFlagItalic, "fsSelection italic bit should set the italic flag")
}

func TestFontEmbedder_UnmappedGlyphCount(t *testing.T) {
	embedder := &FontEmbedder{fonts: map[string]*embeddedFontState{
		"F1": {usedGlyphs: map[uint16]string{1: "A", 2: ""}},
		"F2": {usedGlyphs: map[uint16]string{3: "", 0: ""}},
	}}
	assert.Equal(t, 2, embedder.UnmappedGlyphCount())
}

func TestParseFontHorizontalMetrics(t *testing.T) {
	t.Parallel()

	t.Run("matches GlyphAdvanceWidth for real glyphs", func(t *testing.T) {
		t.Parallel()
		metrics, err := ParseFontHorizontalMetrics(fonts.NotoSansRegularTTF)
		require.NoError(t, err)
		assert.Equal(t, FontUnitsPerEm(fonts.NotoSansRegularTTF), metrics.UnitsPerEm())
		for _, glyphID := range []uint16{0, 1, 36, 68, 500, 65535} {
			assert.Equal(t, GlyphAdvanceWidth(fonts.NotoSansRegularTTF, glyphID), metrics.AdvanceWidth(glyphID))
		}
	})

	t.Run("returns a wrapped error for invalid data", func(t *testing.T) {
		t.Parallel()
		metrics, err := ParseFontHorizontalMetrics([]byte{1, 2, 3})
		require.Error(t, err)
		assert.Nil(t, metrics)
		assert.Contains(t, err.Error(), "parsing horizontal metrics")
	})

	t.Run("uses defaults when head and hhea are missing", func(t *testing.T) {
		t.Parallel()
		metrics, err := ParseFontHorizontalMetrics(buildSyntheticTTF(t, "abcd", []byte{1, 2, 3, 4}))
		require.NoError(t, err)
		assert.Equal(t, defaultUnitsPerEm, metrics.UnitsPerEm())
		assert.Zero(t, metrics.AdvanceWidth(0))
	})
}

func TestFontHorizontalMetrics_AdvanceWidth(t *testing.T) {
	t.Parallel()

	hmtx := []byte{0x01, 0xF4, 0, 0, 0x02, 0x58, 0, 0}

	testCases := []struct {
		name             string
		hmtx             []byte
		numberOfHMetrics int
		glyphID          uint16
		expected         int
	}{
		{name: "glyph inside the long metrics", hmtx: hmtx, numberOfHMetrics: 2, glyphID: 0, expected: 500},
		{name: "second long metric", hmtx: hmtx, numberOfHMetrics: 2, glyphID: 1, expected: 600},
		{name: "glyph past the long metrics uses the last entry", hmtx: hmtx, numberOfHMetrics: 2, glyphID: 9, expected: 600},
		{name: "no long metrics returns zero", hmtx: hmtx, numberOfHMetrics: 0, glyphID: 0, expected: 0},
		{name: "truncated hmtx returns zero", hmtx: hmtx[:1], numberOfHMetrics: 2, glyphID: 0, expected: 0},
		{name: "count beyond the table returns zero", hmtx: hmtx, numberOfHMetrics: 10, glyphID: 20, expected: 0},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			metrics := FontHorizontalMetrics{hmtx: testCase.hmtx, numberOfHMetrics: testCase.numberOfHMetrics}
			assert.Equal(t, testCase.expected, metrics.AdvanceWidth(testCase.glyphID))
		})
	}
}

func TestFontDirectoryFingerprint(t *testing.T) {
	t.Parallel()

	t.Run("returns short input unchanged", func(t *testing.T) {
		t.Parallel()
		raw := []byte{1, 2, 3}
		assert.Equal(t, raw, fontDirectoryFingerprint(raw))
	})

	t.Run("covers the header and table directory", func(t *testing.T) {
		t.Parallel()
		raw := buildSyntheticTTF(t, "abcd", []byte{9, 9, 9, 9})
		assert.Len(t, fontDirectoryFingerprint(raw), ttfHeaderSize+ttfDirectoryEntrySize)
	})

	t.Run("does not run past the end of a truncated directory", func(t *testing.T) {
		t.Parallel()
		raw := make([]byte, ttfHeaderSize+4)
		binary.BigEndian.PutUint16(raw[4:6], 10)
		assert.Len(t, fontDirectoryFingerprint(raw), len(raw))
	})

	t.Run("caps a hostile table count", func(t *testing.T) {
		t.Parallel()
		raw := make([]byte, ttfHeaderSize+65535*ttfDirectoryEntrySize)
		binary.BigEndian.PutUint16(raw[4:6], 65535)
		assert.Len(t, fontDirectoryFingerprint(raw), fontDirectoryFingerprintMaxLength)
	})
}

func TestParseTTFTables_ServesRepeatParsesFromCache(t *testing.T) {
	clearTTFTablesCache()
	t.Cleanup(clearTTFTablesCache)

	raw := buildSyntheticTTF(t, "abcd", []byte{1, 2, 3, 4})
	fingerprint := fontDirectoryFingerprint(raw)
	key := ttfTablesCacheKey{
		length: len(raw),
		digest: sha256.Sum256(fingerprint),
	}

	first, err := parseTTFTables(raw)
	require.NoError(t, err)
	second, err := parseTTFTables(raw)
	require.NoError(t, err)

	assert.Equal(t, first["abcd"], second["abcd"])

	_, cached := loadTTFTablesCache().Get(key)
	assert.True(t, cached, "parsed table spans should be cached by content key")

	first["probe"] = nil
	assert.NotContains(t, second, "probe", "mutating one returned map must not affect other callers")
}

func TestParseTTFTables_DoesNotPinCallerBuffer(t *testing.T) {
	clearTTFTablesCache()
	t.Cleanup(clearTTFTablesCache)

	var weakBuf weak.Pointer[byte]
	func() {
		raw := buildSyntheticTTF(t, "pin1", make([]byte, 64<<10))
		weakBuf = weak.Make(&raw[0])
		tables, err := parseTTFTables(raw)
		require.NoError(t, err)
		require.Len(t, tables["pin1"], 64<<10)
	}()

	for range 10 {
		runtime.GC()
		if weakBuf.Value() == nil {
			break
		}
	}
	assert.Nil(t, weakBuf.Value(), "table cache must not retain references to caller font buffers")
}

func TestParseTTFTables_ParsesAgainWhenTheDirectoryChanges(t *testing.T) {
	clearTTFTablesCache()
	t.Cleanup(clearTTFTablesCache)

	raw := buildSyntheticTTF(t, "abcd", []byte{1, 2, 3, 4})

	first, err := parseTTFTables(raw)
	require.NoError(t, err)
	require.Contains(t, first, "abcd")

	copy(raw[ttfHeaderSize:], "wxyz")
	second, err := parseTTFTables(raw)
	require.NoError(t, err)
	assert.Contains(t, second, "wxyz")
	assert.NotContains(t, second, "abcd")
}

func TestParseTTFTables_EmptyInputReturnsError(t *testing.T) {
	t.Parallel()

	_, err := parseTTFTables(nil)
	require.Error(t, err)
}

func TestStoreParsedTables_EvictsWhenFull(t *testing.T) {
	clearTTFTablesCache()
	t.Cleanup(clearTTFTablesCache)

	for index := range DefaultFontTableCacheMaxEntries + 10 {
		tag := []byte{'t', byte('a' + index/26), byte('a' + index%26), '0'}
		raw := buildSyntheticTTF(t, string(tag), []byte{1, 2, 3, 4})
		_, err := parseTTFTables(raw)
		require.NoError(t, err)
	}

	stats := loadTTFTablesCache().Stats()
	assert.LessOrEqual(t, stats.Entries, DefaultFontTableCacheMaxEntries)
	assert.LessOrEqual(t, stats.Bytes, int64(DefaultFontTableCacheMaxBytes))
	assert.Positive(t, stats.Evictions, "filling past the entry limit must evict the least recently used fonts")

	latest := buildSyntheticTTF(t, "last", []byte{5, 6, 7, 8})
	_, err := parseTTFTables(latest)
	require.NoError(t, err)

	latestKey := ttfTablesCacheKey{
		length: len(latest),
		digest: sha256.Sum256(fontDirectoryFingerprint(latest)),
	}
	_, cached := loadTTFTablesCache().Get(latestKey)
	assert.True(t, cached, "a new font should still be cached once the cache is full")
}

func TestStoreParsedTables_RefusesEntriesHeavierThanTheByteLimit(t *testing.T) {
	clearTTFTablesCache()
	t.Cleanup(clearTTFTablesCache)

	memo := loadTTFTablesCache()
	key := ttfTablesCacheKey{length: 1, digest: sha256.Sum256([]byte("heavy"))}
	storeParsedTables(memo, key, ttfTablesCacheEntry{
		expiresAt:  time.Now().Add(time.Minute),
		directory:  []byte("heavy"),
		byteWeight: DefaultFontTableCacheMaxBytes + 1,
	})

	_, cached := memo.Get(key)
	assert.False(t, cached)
	assert.Equal(t, uint64(1), memo.Stats().Refused)
}

func TestParseTTFTables_RespectsInjectedClockTTL(t *testing.T) {
	clearTTFTablesCache()
	mockClock := clock.NewMockClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	setTTFTablesCacheClock(mockClock)
	t.Cleanup(func() {
		setTTFTablesCacheClock(nil)
		clearTTFTablesCache()
	})

	raw := buildSyntheticTTF(t, "abcd", []byte{1, 2, 3, 4})
	key := ttfTablesCacheKey{
		length: len(raw),
		digest: sha256.Sum256(fontDirectoryFingerprint(raw)),
	}

	_, err := parseTTFTables(raw)
	require.NoError(t, err)

	initialEntry, cached := loadTTFTablesCache().Get(key)
	require.True(t, cached)
	initialExpiry := initialEntry.expiresAt
	assert.Equal(t, mockClock.Now().Add(ttfTablesCacheTTL), initialExpiry)

	mockClock.Advance(ttfTablesCacheTTL + time.Second)
	_, err = parseTTFTables(raw)
	require.NoError(t, err)

	refreshedEntry, cached := loadTTFTablesCache().Get(key)
	require.True(t, cached)
	refreshedExpiry := refreshedEntry.expiresAt
	assert.Equal(t, mockClock.Now().Add(ttfTablesCacheTTL), refreshedExpiry)
}

func buildSyntheticTTF(t *testing.T, tag string, data []byte) []byte {
	t.Helper()
	require.Len(t, tag, 4)

	raw := make([]byte, ttfHeaderSize+ttfDirectoryEntrySize, ttfHeaderSize+ttfDirectoryEntrySize+len(data))
	binary.BigEndian.PutUint32(raw[0:4], 0x00010000)
	binary.BigEndian.PutUint16(raw[4:6], 1)
	copy(raw[ttfHeaderSize:], tag)
	binary.BigEndian.PutUint32(raw[ttfHeaderSize+8:], safeconv.IntToUint32(ttfHeaderSize+ttfDirectoryEntrySize))
	binary.BigEndian.PutUint32(raw[ttfHeaderSize+12:], safeconv.IntToUint32(len(data)))
	return append(raw, data...)
}

func TestWithFontTableCacheLimits_BoundsTheSharedCache(t *testing.T) {
	t.Cleanup(func() {
		configureTTFTablesCache(FontTableCacheLimits{})
	})

	NewPdfWriterService(nil, nil, nil, nil, nil, WithFontTableCacheLimits(FontTableCacheLimits{MaxEntries: 2}))
	assert.Equal(t, FontTableCacheLimits{MaxEntries: 2, MaxBytes: DefaultFontTableCacheMaxBytes}, activeFontTableCacheLimits())

	for index := range 5 {
		raw := buildSyntheticTTF(t, string([]byte{'l', 'm', byte('a' + index), '0'}), []byte{1, 2, 3, 4})
		_, err := parseTTFTables(raw)
		require.NoError(t, err)
	}
	assert.Equal(t, 2, loadTTFTablesCache().Stats().Entries)

	configureTTFTablesCache(FontTableCacheLimits{MaxEntries: -1, MaxBytes: -1})
	assert.Equal(t, DefaultFontTableCacheLimits(), activeFontTableCacheLimits())
	assert.Zero(t, loadTTFTablesCache().Stats().Entries, "reconfiguring starts an empty cache")
}

func TestWithFontTableCacheLimits_ZeroValueLeavesTheCacheAlone(t *testing.T) {
	t.Cleanup(func() {
		configureTTFTablesCache(FontTableCacheLimits{})
	})

	configureTTFTablesCache(FontTableCacheLimits{MaxEntries: 3})
	memo := loadTTFTablesCache()
	NewPdfWriterService(nil, nil, nil, nil, nil, WithFontTableCacheLimits(FontTableCacheLimits{}))

	assert.Same(t, memo, loadTTFTablesCache())
	assert.Equal(t, 3, activeFontTableCacheLimits().MaxEntries)
}

func setTTFTablesCacheClock(activeClock clock.Clock) {
	if activeClock == nil {
		ttfTablesCacheClock.Store(nil)
		return
	}
	ttfTablesCacheClock.Store(&ttfTablesClockHolder{clock: activeClock})
}
