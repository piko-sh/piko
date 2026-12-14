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

package quickpackages

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/framecompress"
	"piko.sh/piko/internal/quickpackages/quickpackages_schema/export_cache_pwk"
	"piko.sh/piko/wdk/clock"
)

func newTestExportCache(t *testing.T, maxBytes int64) (*exportCache, *clock.MockClock) {
	t.Helper()
	cache, err := openExportCache(LoadOptions{ExportCacheDirectory: t.TempDir()}.WithLimits(WithMaxExportCacheBytes(maxBytes)))
	require.NoError(t, err)
	t.Cleanup(cache.close)
	mockClock := clock.NewMockClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	cache.clock = mockClock
	return cache, mockClock
}

func testExportEntryCodec(t *testing.T) *exportEntryCodec {
	t.Helper()
	exports := newExportEntryCodec(LoadOptions{})
	t.Cleanup(func() { require.NoError(t, exports.close()) })
	return exports
}

func testKey(index int) string {
	return strings.Repeat(strconv.Itoa(index%10), 64)
}

func TestExportCacheStoresAndFindsEntries(t *testing.T) {
	cache, _ := newTestExportCache(t, 0)
	_, found := cache.lookup(testKey(1))
	assert.False(t, found)

	entry, err := cache.store(testKey(1), []byte("export data"))
	require.NoError(t, err)
	found1, found := cache.lookup(testKey(1))
	require.True(t, found)
	assert.Equal(t, entry, found1)
	content, err := os.ReadFile(entry)
	require.NoError(t, err)
	payload, err := cache.exports.decode(content)
	require.NoError(t, err)
	assert.Equal(t, "export data", string(payload))
	assert.True(t, strings.HasPrefix(entry, cache.sandbox.Root()))
	assert.Equal(t, testKey(1)[:exportCacheShardLength], filepath.Base(filepath.Dir(entry)))
}

func TestExportCacheRejectsShortKeys(t *testing.T) {
	cache, _ := newTestExportCache(t, 0)
	_, err := cache.store("ab", []byte("data"))
	require.ErrorIs(t, err, errExportCacheKeyInvalid)
	_, found := cache.lookup("")
	assert.False(t, found)
}

func TestExportCacheLookupRefreshesStaleEntries(t *testing.T) {
	cache, mockClock := newTestExportCache(t, 0)
	entry, err := cache.store(testKey(2), []byte("data"))
	require.NoError(t, err)
	old := mockClock.Now().Add(-2 * exportCacheTouchInterval)
	require.NoError(t, os.Chtimes(entry, old, old))

	_, found := cache.lookup(testKey(2))
	require.True(t, found)
	info, err := os.Stat(entry)
	require.NoError(t, err)
	assert.True(t, info.ModTime().Equal(mockClock.Now()), "a hit on a stale entry marks it used")
}

func TestExportCacheTrimRemovesLeastRecentlyUsedEntriesPastTheLimit(t *testing.T) {
	probe, _ := newTestExportCache(t, 0)
	sized, err := probe.store(testKey(9), []byte(strings.Repeat("x", 40)))
	require.NoError(t, err)
	info, err := os.Stat(sized)
	require.NoError(t, err)
	entrySize := info.Size()
	cache, mockClock := newTestExportCache(t, entrySize*5/2)
	for index := range 5 {
		entry, err := cache.store(testKey(index), []byte(strings.Repeat("x", 40)))
		require.NoError(t, err)
		used := mockClock.Now().Add(time.Duration(index-10) * time.Hour)
		require.NoError(t, os.Chtimes(entry, used, used))
	}

	cache.trimIfDue(t.Context())

	for index := range 5 {
		_, found := cache.lookup(testKey(index))
		assert.Equal(t, index >= 3, found, "entry %d", index)
	}
}

func TestExportCacheTrimRemovesEntriesUnusedPastTheMaximumAge(t *testing.T) {
	cache, mockClock := newTestExportCache(t, 0)
	stale, err := cache.store(testKey(1), []byte("stale"))
	require.NoError(t, err)
	_, err = cache.store(testKey(2), []byte("fresh"))
	require.NoError(t, err)
	old := mockClock.Now().Add(-exportCacheMaxUnusedAge - time.Hour)
	require.NoError(t, os.Chtimes(stale, old, old))

	cache.trimIfDue(t.Context())

	_, found := cache.lookup(testKey(1))
	assert.False(t, found)
	_, found = cache.lookup(testKey(2))
	assert.True(t, found)
}

func TestExportCacheTrimsAtMostOncePerInterval(t *testing.T) {
	cache, mockClock := newTestExportCache(t, 0)
	cache.trimIfDue(t.Context())
	stale, err := cache.store(testKey(3), []byte("stale"))
	require.NoError(t, err)
	old := mockClock.Now().Add(-exportCacheMaxUnusedAge - time.Hour)
	require.NoError(t, os.Chtimes(stale, old, old))

	mockClock.Advance(exportCacheTrimInterval / 2)
	cache.trimIfDue(t.Context())
	_, err = os.Stat(stale)
	require.NoError(t, err, "a trim within the interval of the last one does nothing")

	mockClock.Advance(exportCacheTrimInterval)
	cache.trimIfDue(t.Context())
	_, err = os.Stat(stale)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestExportCacheTrimLeavesFilesItDidNotWrite(t *testing.T) {
	cache, _ := newTestExportCache(t, 1)
	foreign := filepath.Join(cache.sandbox.Root(), "notes.txt")
	require.NoError(t, os.WriteFile(foreign, []byte(strings.Repeat("y", 100)), 0o600))
	_, err := cache.store(testKey(4), []byte(strings.Repeat("x", 100)))
	require.NoError(t, err)

	cache.trimIfDue(t.Context())

	_, err = os.Stat(foreign)
	require.NoError(t, err)
	_, found := cache.lookup(testKey(4))
	assert.False(t, found)
}

func TestOpenExportCacheDefaultsToTheUserCacheDirectory(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	cache, err := openExportCache(LoadOptions{})
	require.NoError(t, err)
	t.Cleanup(cache.close)
	userCache, err := os.UserCacheDir()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(userCache, "piko", "exportdata"), cache.sandbox.Root())
	assert.Equal(t, int64(defaultMaxExportCacheBytes), cache.maxBytes)
}

func TestExportCacheCompressesEntries(t *testing.T) {
	cache, _ := newTestExportCache(t, 0)
	data := []byte(strings.Repeat("compressible export data ", 400))
	entry, err := cache.store(testKey(5), data)
	require.NoError(t, err)
	content, err := os.ReadFile(entry)
	require.NoError(t, err)
	assert.Less(t, len(content), len(data), "entries are stored compressed")

	payload, err := cache.exports.decode(content)
	require.NoError(t, err)
	assert.Equal(t, data, payload)
}

func TestExportCacheWithCompressionDisabledStoresPlainFrames(t *testing.T) {
	directory := t.TempDir()
	plain, err := openExportCache(LoadOptions{ExportCacheDirectory: directory, DisableExportCacheCompression: true})
	require.NoError(t, err)
	t.Cleanup(plain.close)
	entry, err := plain.store(testKey(6), []byte("plain data"))
	require.NoError(t, err)
	content, err := os.ReadFile(entry)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(content), "PWK1"))

	compressed, err := openExportCache(LoadOptions{ExportCacheDirectory: directory})
	require.NoError(t, err)
	t.Cleanup(compressed.close)
	payload, err := compressed.exports.decode(content)
	require.NoError(t, err, "a compressing cache still reads plain entries")
	assert.Equal(t, "plain data", string(payload))
}

func TestExportCacheReadsOlderEntriesAsCorrupt(t *testing.T) {
	cache, _ := newTestExportCache(t, 0)
	legacy := append([]byte("qpx1"), make([]byte, 8)...)
	legacy = append(legacy, "export data"...)

	_, err := cache.exports.decode(legacy)
	require.ErrorIs(t, err, errExportCacheEntryCorrupt)
	require.ErrorIs(t, err, framecompress.ErrUnknownFormat)
}

func TestExportCacheRejectsDamagedEntries(t *testing.T) {
	cache, _ := newTestExportCache(t, 0)
	entry, err := cache.store(testKey(7), []byte(strings.Repeat("data", 100)))
	require.NoError(t, err)
	content, err := os.ReadFile(entry)
	require.NoError(t, err)

	_, err = cache.exports.decode(content[:len(content)/2])
	require.ErrorIs(t, err, errExportCacheEntryCorrupt)

	plain, err := openExportCache(LoadOptions{ExportCacheDirectory: t.TempDir(), DisableExportCacheCompression: true})
	require.NoError(t, err)
	t.Cleanup(plain.close)
	plainEntry, err := plain.store(testKey(7), []byte(strings.Repeat("data", 100)))
	require.NoError(t, err)
	plainContent, err := os.ReadFile(plainEntry)
	require.NoError(t, err)
	plainContent[len(plainContent)-1] ^= 0xff
	_, err = plain.exports.decode(plainContent)
	require.ErrorIs(t, err, errExportCacheEntryCorrupt)
}

func TestExportCacheRejectsOversizedEntries(t *testing.T) {
	cache, err := openExportCache(LoadOptions{ExportCacheDirectory: t.TempDir()}.WithLimits(WithMaxExportEntryBytes(16)))
	require.NoError(t, err)
	t.Cleanup(cache.close)

	_, err = cache.store(testKey(8), []byte(strings.Repeat("x", 17)))
	require.ErrorIs(t, err, errExportCacheEntryTooLarge)
	assert.Equal(t, storedEntryBound(16), cache.exports.maxStoredBytes())
}

func TestExportCacheListingRoundTrip(t *testing.T) {
	cache, _ := newTestExportCache(t, 0)
	_, err := cache.readListing(testKey(1))
	require.ErrorIs(t, err, os.ErrNotExist)

	listing := testListingEntry(t)
	require.NoError(t, cache.storeListing(testKey(1), listing))
	restored, err := cache.readListing(testKey(1))
	require.NoError(t, err)
	assert.Equal(t, listing.Packages[0].ImportPath, restored.Packages[0].ImportPath)
	assert.Same(t, restored.Packages[0].Module, restored.Packages[1].Module, "a shared module is stored once")

	require.ErrorIs(t, cache.storeListing("ab", listing), errExportCacheKeyInvalid)
	_, err = cache.readListing("ab")
	require.ErrorIs(t, err, errExportCacheKeyInvalid)
}

func TestExportCacheListingRejectsDamagedAndOversizedEntries(t *testing.T) {
	cache, err := openExportCache(LoadOptions{ExportCacheDirectory: t.TempDir()}.WithLimits(WithMaxGoListOutputBytes(64)))
	require.NoError(t, err)
	t.Cleanup(cache.close)

	oversized := &export_cache_pwk.ListingEntry{Present: []string{strings.Repeat("p", 16384)}}
	require.ErrorIs(t, cache.storeListing(testKey(2), oversized), errExportCacheEntryTooLarge)

	relative, err := cacheEntryPath(testKey(3), listingCacheEntrySuffix)
	require.NoError(t, err)
	require.NoError(t, cache.write(relative, []byte("qpx1 an older listing")))
	_, err = cache.readListing(testKey(3))
	require.ErrorIs(t, err, errExportCacheEntryCorrupt)

	require.NoError(t, cache.write(relative, make([]byte, storedEntryBound(64)+1)))
	_, err = cache.readListing(testKey(3))
	require.ErrorIs(t, err, errGoListOutputTooLarge)

	exportFrame, err := cache.exports.encode([]byte("export data"))
	require.NoError(t, err)
	require.NoError(t, cache.write(relative, exportFrame))
	_, err = cache.readListing(testKey(3))
	require.ErrorIs(t, err, errExportCacheEntryCorrupt, "an export entry is not a listing")
}
