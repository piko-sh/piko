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
	"encoding/binary"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/maypok86/otter/v2"

	"piko.sh/safeconv"
)

const (
	// fontSubsetCacheMaxBytes bounds the total size of cached keys, subset fonts and
	// compressed streams. A process embeds a small fixed font set and templates soon settle
	// on the same glyphs, so the bound is generous; when it is reached the cache evicts, and
	// a miss costs one subset plus one deflate.
	fontSubsetCacheMaxBytes = 64 << 20

	// fontSubsetCacheInitialCapacity is the starting size of the cache's internal tables.
	fontSubsetCacheInitialCapacity = 8

	// fontSubsetCacheTTL removes entries that have not been written for this long, so the
	// cache does not keep fonts that are no longer rendered.
	fontSubsetCacheTTL = 30 * time.Minute

	// fontSubsetCacheKeyHeaderLength is the largest size of the fixed part of a cache key:
	// the font length (8 bytes) and the flate level as a varint.
	fontSubsetCacheKeyHeaderLength = 8 + binary.MaxVarintLen64

	// fontSubsetCacheKeyGlyphLength is the usual size of one glyph in a cache key: the glyph
	// ID (2 bytes) and its rune as a varint, which is at most 3 bytes for BMP characters and
	// is only used to size the key buffer.
	fontSubsetCacheKeyGlyphLength = 5
)

// fontSubsetEntry holds the cached results of subsetting and compressing one font for one
// glyph set at one flate level. No field changes after the entry is stored.
type fontSubsetEntry struct {
	// tag holds the six-letter subset tag derived from the glyph set.
	tag string

	// subset holds the uncompressed subset font bytes; the width array builder reads hmtx
	// from these.
	subset []byte

	// compressed holds the zlib-compressed subset bytes ready for the FontFile2 stream, or
	// nil when compression failed and the stream must be written uncompressed.
	compressed []byte
}

var (
	// fontSubsetCacheMu serialises lazy creation and shutdown of the font subset cache.
	fontSubsetCacheMu sync.Mutex

	// fontSubsetCacheStore holds the lazily created process-wide cache of subset fonts.
	fontSubsetCacheStore atomic.Pointer[otter.Cache[string, *fontSubsetEntry]]
)

// getFontSubsetCache opens the shared cache of compressed font subsets on first use.
//
// Returns *otter.Cache[string, *fontSubsetEntry] which holds the active cache.
//
// Concurrency: Concurrent callers share one cache until ShutdownFontSubsetCache detaches
// it.
func getFontSubsetCache() *otter.Cache[string, *fontSubsetEntry] {
	if cache := fontSubsetCacheStore.Load(); cache != nil {
		return cache
	}

	fontSubsetCacheMu.Lock()
	defer fontSubsetCacheMu.Unlock()

	if cache := fontSubsetCacheStore.Load(); cache != nil {
		return cache
	}

	cache := otter.Must(&otter.Options[string, *fontSubsetEntry]{
		MaximumWeight:    fontSubsetCacheMaxBytes,
		Weigher:          fontSubsetEntryWeight,
		InitialCapacity:  fontSubsetCacheInitialCapacity,
		ExpiryCalculator: otter.ExpiryWriting[string, *fontSubsetEntry](fontSubsetCacheTTL),
	})
	fontSubsetCacheStore.Store(cache)
	return cache
}

// ShutdownFontSubsetCache stops the font subset cache's background goroutines when the
// cache has been initialised and clears the parsed font table cache. Calling it when the
// subset cache was never used does not create the cache or start any goroutines.
//
// Concurrency: Shutdown detaches the cache under a lock before stopping its workers.
func ShutdownFontSubsetCache() {
	clearTTFTablesCache()

	fontSubsetCacheMu.Lock()
	cache := fontSubsetCacheStore.Swap(nil)
	fontSubsetCacheMu.Unlock()

	if cache != nil {
		cache.StopAllGoroutines()
	}
}

// fontSubsetEntryWeight returns the memory weight of one cache entry in bytes.
//
// Takes key (string) which is the entry's cache key.
// Takes entry (*fontSubsetEntry) which is the cached value.
//
// Returns uint32 which is the combined size of the key and the entry's byte slices.
func fontSubsetEntryWeight(key string, entry *fontSubsetEntry) uint32 {
	size := len(key)
	if entry != nil {
		size += len(entry.tag) + len(entry.subset) + len(entry.compressed)
	}
	return safeconv.IntToUint32(size)
}

// fontSubsetCacheKey builds the exact cache key for one font, glyph set and flate level.
//
// The font is identified by its length and its header and table directory, which hold a
// checksum for every table (the head table's checksum adjustment covers the whole file).
// Using content rather than the slice address means a freed and reused buffer cannot
// match by mistake. The glyph set is sorted, so map order cannot change the key, and
// stored in full rather than hashed, so a collision cannot put the wrong font stream into
// a document.
//
// Takes rawFont ([]byte) which holds the original font bytes.
// Takes glyphs (map[uint16]rune) which maps each used glyph ID to its first rune.
// Takes level (int) which is the flate level the stream will be compressed at.
//
// Returns string which is the cache key.
func fontSubsetCacheKey(rawFont []byte, glyphs map[uint16]rune, level int) string {
	glyphIDs := make([]uint16, 0, len(glyphs))
	for glyphID := range glyphs {
		glyphIDs = append(glyphIDs, glyphID)
	}
	slices.Sort(glyphIDs)

	fingerprint := fontDirectoryFingerprint(rawFont)

	key := make([]byte, 0, fontSubsetCacheKeyHeaderLength+len(fingerprint)+len(glyphIDs)*fontSubsetCacheKeyGlyphLength)
	key = binary.LittleEndian.AppendUint64(key, safeconv.IntToUint64(len(rawFont)))
	key = binary.AppendVarint(key, int64(level))
	key = append(key, fingerprint...)
	for _, glyphID := range glyphIDs {
		key = binary.LittleEndian.AppendUint16(key, glyphID)
		key = binary.AppendVarint(key, int64(glyphs[glyphID]))
	}
	return string(key)
}
