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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/fonts"
)

func TestFontSubsetCacheKey(t *testing.T) {
	t.Parallel()

	glyphs := map[uint16]rune{36: 'A', 68: 'e', 3: ' '}

	t.Run("is stable across map iteration order", func(t *testing.T) {
		t.Parallel()
		first := fontSubsetCacheKey(fonts.NotoSansRegularTTF, glyphs, 6)
		for range 20 {
			copied := map[uint16]rune{3: ' ', 68: 'e', 36: 'A'}
			assert.Equal(t, first, fontSubsetCacheKey(fonts.NotoSansRegularTTF, copied, 6))
		}
	})

	t.Run("differs by flate level including negative levels", func(t *testing.T) {
		t.Parallel()
		keys := map[string]int{}
		for _, level := range []int{-2, -1, 0, 1, 6, 9} {
			keys[fontSubsetCacheKey(fonts.NotoSansRegularTTF, glyphs, level)] = level
		}
		assert.Len(t, keys, 6)
	})

	t.Run("differs by rune and by glyph", func(t *testing.T) {
		t.Parallel()
		base := fontSubsetCacheKey(fonts.NotoSansRegularTTF, map[uint16]rune{36: 'A'}, 6)
		otherRune := fontSubsetCacheKey(fonts.NotoSansRegularTTF, map[uint16]rune{36: 'B'}, 6)
		otherGlyph := fontSubsetCacheKey(fonts.NotoSansRegularTTF, map[uint16]rune{37: 'A'}, 6)
		negativeRune := fontSubsetCacheKey(fonts.NotoSansRegularTTF, map[uint16]rune{36: -1}, 6)
		zeroRune := fontSubsetCacheKey(fonts.NotoSansRegularTTF, map[uint16]rune{36: 0}, 6)
		assert.NotEqual(t, base, otherRune)
		assert.NotEqual(t, base, otherGlyph)
		assert.NotEqual(t, negativeRune, zeroRune)
	})

	t.Run("differs by font content", func(t *testing.T) {
		t.Parallel()
		regular := fontSubsetCacheKey(fonts.NotoSansRegularTTF, glyphs, 6)
		bold := fontSubsetCacheKey(fonts.NotoSansBoldTTF, glyphs, 6)
		assert.NotEqual(t, regular, bold)
	})

	t.Run("handles empty input", func(t *testing.T) {
		t.Parallel()
		assert.NotEmpty(t, fontSubsetCacheKey(nil, nil, 6))
	})
}

func TestFontSubsetEntryWeight(t *testing.T) {
	t.Parallel()

	t.Run("sums the key and entry sizes", func(t *testing.T) {
		t.Parallel()
		entry := &fontSubsetEntry{tag: "ABCDEF", subset: make([]byte, 100), compressed: make([]byte, 40)}
		assert.Equal(t, uint32(4+6+100+40), fontSubsetEntryWeight("abcd", entry))
	})

	t.Run("counts only the key for a nil entry", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, uint32(3), fontSubsetEntryWeight("abc", nil))
	})
}

func TestGetFontSubsetCache_ReturnsSameInstance(t *testing.T) {
	t.Parallel()

	require.Same(t, getFontSubsetCache(), getFontSubsetCache())
}

func TestShutdownFontSubsetCache_DoesNotInitialiseUnusedCache(t *testing.T) {
	ShutdownFontSubsetCache()
	require.Nil(t, fontSubsetCacheStore.Load())

	ShutdownFontSubsetCache()
	assert.Nil(t, fontSubsetCacheStore.Load(), "shutting down an unused cache must not instantiate otter")
}
