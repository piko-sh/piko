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
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/framecompress"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/quickpackages/quickpackages_schema/export_cache_pwk"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	// exportCacheEntrySuffix ends the name of every export data entry, so trimming never
	// touches a file the cache did not write.
	exportCacheEntrySuffix = "-e"

	// listingCacheEntrySuffix ends the name of every persisted listing.
	listingCacheEntrySuffix = "-l"

	// exportCacheFileMode is the permission mode of a cache entry.
	exportCacheFileMode = 0o600

	// exportCacheDirectoryMode is the permission mode of a cache subdirectory.
	exportCacheDirectoryMode = 0o750

	// exportCacheTrimFile records when the cache was last trimmed.
	exportCacheTrimFile = "trim.txt"

	// exportCacheTrimInterval is how long the cache goes between trims.
	exportCacheTrimInterval = 24 * time.Hour

	// exportCacheTouchInterval is how stale an entry's modification time may grow before a
	// hit refreshes it, so trimming sees it as used without a write on every hit.
	exportCacheTouchInterval = time.Hour

	// exportCacheMaxUnusedAge is how long an entry may go unused before a trim removes it
	// whatever the cache's size.
	exportCacheMaxUnusedAge = 30 * 24 * time.Hour

	// exportCacheTrimTargetPercent is the share of the size limit a trim reduces the cache
	// to, so the next few loads do not trim again.
	exportCacheTrimTargetPercent = 80

	// defaultMaxExportCacheBytes bounds the export data cache on disk.
	defaultMaxExportCacheBytes = 2 << 30

	// exportCacheShardLength is the number of leading key characters naming an entry's
	// subdirectory.
	exportCacheShardLength = 2

	// percent converts a percentage to a fraction.
	percent = 100

	// exportCacheFrameOverhead allows for the header, directory and slab framing a cache
	// entry adds around its payload.
	exportCacheFrameOverhead = 4 << 10

	// exportCacheCompressionSlackDivisor sets the fraction of extra space allowed for
	// compression overhead.
	exportCacheCompressionSlackDivisor = 64
)

var (
	// errExportCacheKeyInvalid reports a key too short to name an entry.
	errExportCacheKeyInvalid = errors.New("export cache key is too short")

	// errExportCacheEntryCorrupt reports an entry that fails verification, for example one
	// cut short by a crash or written with another schema.
	errExportCacheEntryCorrupt = errors.New("export cache entry is corrupt")

	// errExportCacheEntryTooLarge reports an entry above its size limit.
	errExportCacheEntryTooLarge = errors.New("export cache entry is too large")

	// cacheEncodeOptions enables checksums and rejects invalid UTF-8 in cache frames.
	cacheEncodeOptions = wire.ApplyEncodeOptions(
		wire.WithChecksum(true),
		wire.WithInvalidUTF8(wire.UTF8Reject),
	)
)

// exportCache stores dependency export data and package listings for reuse across loads.
type exportCache struct {
	// sandbox confines every write and removal to the cache directory.
	sandbox safedisk.Sandbox

	// clock supplies the time entries are touched and trimmed at.
	clock clock.Clock

	// exports encodes and decodes export data entries.
	exports *exportEntryCodec

	// listingCodec compresses and restores persisted listings.
	listingCodec *framecompress.Codec

	// shards remembers the subdirectories already created, so a store does not create its
	// directory again.
	shards sync.Map

	// maxBytes bounds the size of the cache on disk.
	maxBytes int64

	// maxListingBytes bounds one persisted listing frame.
	maxListingBytes int
}

// lookup finds the entry for a key and refreshes its modification time when it is stale,
// so trimming keeps entries that loads still use.
//
// Takes key (string) which is the package's export key.
//
// Returns string which is the entry's absolute path.
// Returns bool which is true when the entry exists.
func (c *exportCache) lookup(key string) (string, bool) {
	relative, err := cacheEntryPath(key, exportCacheEntrySuffix)
	if err != nil {
		return "", false
	}
	if !c.touch(relative) {
		return "", false
	}
	return filepath.Join(c.sandbox.Root(), relative), true
}

// touch refreshes an entry's modification time when it is stale.
//
// Takes relative (string) which is the entry's path relative to the cache directory.
//
// Returns bool which is true when the entry exists.
func (c *exportCache) touch(relative string) bool {
	info, err := c.sandbox.Stat(relative)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if now := c.clock.Now(); now.Sub(info.ModTime()) > exportCacheTouchInterval {
		_ = c.sandbox.Chtimes(relative, now, now)
	}
	return true
}

// store writes export data atomically so concurrent readers see only complete entries.
//
// Writes skip the disk sync. Readers treat a failed checksum as a cache miss.
//
// Takes key (string) which identifies the package's export data.
// Takes data ([]byte) which holds the export data to store.
//
// Returns string which is the entry's absolute path.
// Returns error when the key is invalid or the entry cannot be encoded or written.
func (c *exportCache) store(key string, data []byte) (string, error) {
	relative, err := cacheEntryPath(key, exportCacheEntrySuffix)
	if err != nil {
		return "", err
	}
	stored, err := c.exports.encode(data)
	if err != nil {
		return "", err
	}
	if err := c.write(relative, stored); err != nil {
		return "", err
	}
	return filepath.Join(c.sandbox.Root(), relative), nil
}

// storeListing writes a package listing and its inputs atomically.
//
// Takes key (string) which identifies the listing.
// Takes entry (*export_cache_pwk.ListingEntry) which supplies the package and input
// records.
//
// Returns error when the key is invalid or the entry exceeds the limits or cannot be
// encoded or written.
func (c *exportCache) storeListing(key string, entry *export_cache_pwk.ListingEntry) error {
	relative, err := cacheEntryPath(key, listingCacheEntrySuffix)
	if err != nil {
		return err
	}
	listingEntryDefault.Ensure()
	frame, err := export_cache_pwk.EncodeListingEntryWithOptions(nil, entry, cacheEncodeOptions)
	if errors.Is(err, wire.ErrLimitExceeded) {
		return fmt.Errorf("%w: persisted listing: %w", errExportCacheEntryTooLarge, err)
	}
	if err != nil {
		return fmt.Errorf("encoding the persisted listing: %w", err)
	}
	if bound := storedFrameBound(int64(c.maxListingBytes)); int64(len(frame)) > bound {
		return fmt.Errorf("%w: persisted listing of %d bytes, limit %d", errExportCacheEntryTooLarge, len(frame), bound)
	}
	stored, err := c.listingCodec.Encode(frame)
	if err != nil {
		return fmt.Errorf("compressing the persisted listing: %w", err)
	}
	return c.write(relative, stored)
}

// readListing reads and verifies a cached package listing.
//
// Takes key (string) which identifies the listing.
//
// Returns export_cache_pwk.ListingEntry which holds the packages and their recorded
// inputs.
// Returns error when the key is invalid or the entry is missing, unreadable, oversized or
// corrupt.
func (c *exportCache) readListing(key string) (export_cache_pwk.ListingEntry, error) {
	relative, err := cacheEntryPath(key, listingCacheEntrySuffix)
	if err != nil {
		return export_cache_pwk.ListingEntry{}, err
	}
	if !c.touch(relative) {
		return export_cache_pwk.ListingEntry{}, fs.ErrNotExist
	}
	stored, _, err := c.sandbox.ReadFileLimit(relative, storedEntryBound(int64(c.maxListingBytes)))
	if errors.Is(err, safedisk.ErrFileExceedsLimit) {
		return export_cache_pwk.ListingEntry{}, fmt.Errorf("%w: persisted listing: %w", errGoListOutputTooLarge, err)
	}
	if err != nil {
		return export_cache_pwk.ListingEntry{}, fmt.Errorf("reading the persisted listing: %w", err)
	}
	frame, err := c.listingCodec.Decode(stored)
	if err != nil {
		return export_cache_pwk.ListingEntry{}, corruptEntryError(err)
	}
	listingEntryDefault.Ensure()
	view, err := export_cache_pwk.OpenListingEntry(frame, nil)
	if err != nil {
		return export_cache_pwk.ListingEntry{}, corruptEntryError(err)
	}
	return view.Decode(), nil
}

// write writes an entry atomically under its shard directory.
//
// Takes relative (string) which is the entry's path relative to the cache directory.
// Takes data ([]byte) which is the entry's payload.
//
// Returns error when the entry cannot be written.
func (c *exportCache) write(relative string, data []byte) error {
	shard := filepath.Dir(relative)
	if _, created := c.shards.Load(shard); !created {
		if err := c.sandbox.MkdirAll(shard, exportCacheDirectoryMode); err != nil {
			return fmt.Errorf("creating export cache directory: %w", err)
		}
		c.shards.Store(shard, struct{}{})
	}
	temporary, err := c.sandbox.CreateTemp(shard, "."+filepath.Base(relative)+".tmp.*")
	if err != nil {
		return fmt.Errorf("creating export cache entry: %w", err)
	}
	temporaryPath := c.sandbox.RelPath(temporary.Name())
	_, writeErr := temporary.Write(data)
	if closeErr := temporary.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr == nil {
		writeErr = c.sandbox.Rename(temporaryPath, relative)
	}
	if writeErr != nil {
		_ = c.sandbox.Remove(temporaryPath)
		return fmt.Errorf("writing export cache entry: %w", writeErr)
	}
	return nil
}

// trimIfDue removes unused entries, oldest first, when the last trim was long enough ago,
// until the cache is under its size limit and holds no entry unused for too long.
func (c *exportCache) trimIfDue(ctx context.Context) {
	ctx, l := logger_domain.From(ctx, log)
	now := c.clock.Now()
	if last, err := c.sandbox.ReadFile(exportCacheTrimFile); err == nil {
		if seconds, parseErr := strconv.ParseInt(strings.TrimSpace(string(last)), 10, 64); parseErr == nil && now.Sub(time.Unix(seconds, 0)) < exportCacheTrimInterval {
			return
		}
	}
	if err := c.sandbox.WriteFileAtomic(exportCacheTrimFile, []byte(strconv.FormatInt(now.Unix(), 10)), exportCacheFileMode); err != nil {
		l.Warn(ctx, "could not record the export cache trim", logger_domain.Error(err))
		return
	}
	removed, err := c.trim(ctx, now)
	if err != nil {
		l.Warn(ctx, "could not trim the export cache", logger_domain.Error(err))
		return
	}
	l.Internal(ctx, "trimmed the export cache", logger_domain.Int("removed", removed))
}

// trim removes entries unused since the maximum age, then the least recently used entries
// until the cache is under its target size.
//
// Takes now (time.Time) which is the time of the trim.
//
// Returns int which counts the entries removed.
// Returns error when the cache cannot be walked.
func (c *exportCache) trim(ctx context.Context, now time.Time) (int, error) {
	entries, total, err := c.entries(ctx)
	if err != nil {
		return 0, err
	}
	slices.SortFunc(entries, func(a, b exportCacheEntry) int { return a.modTime.Compare(b.modTime) })
	target := c.maxBytes * exportCacheTrimTargetPercent / percent
	removed := 0
	for _, entry := range entries {
		if total <= target && now.Sub(entry.modTime) <= exportCacheMaxUnusedAge {
			break
		}
		if err := c.sandbox.Remove(entry.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		total -= entry.size
		removed++
	}
	return removed, nil
}

// entries lists every entry the cache wrote, with the total size.
//
// Returns []exportCacheEntry which holds the entries in walk order.
// Returns int64 which is the total size of the entries.
// Returns error when the walk fails or the context ends.
func (c *exportCache) entries(ctx context.Context) ([]exportCacheEntry, int64, error) {
	var entries []exportCacheEntry
	var total int64
	err := c.sandbox.WalkDir(".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if entry.IsDir() || (!strings.HasSuffix(path, exportCacheEntrySuffix) && !strings.HasSuffix(path, listingCacheEntrySuffix)) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		entries = append(entries, exportCacheEntry{path: path, modTime: info.ModTime(), size: info.Size()})
		total += info.Size()
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("walking the export cache: %w", err)
	}
	return entries, total, nil
}

// close releases the cache's sandbox and compression codecs.
func (c *exportCache) close() {
	_ = errors.Join(c.exports.close(), c.listingCodec.Close(), c.sandbox.Close())
}

// exportEntryCodec reads and writes checksummed export data frames with optional
// compression.
//
// Concurrency: The codec is safe for concurrent use.
type exportEntryCodec struct {
	// codec compresses and restores frames.
	codec *framecompress.Codec

	// maxEntryBytes bounds the export data of one entry.
	maxEntryBytes int64
}

// encode wraps export data in an entry.
//
// Takes data ([]byte) which is the export data.
//
// Returns []byte which is the entry to store.
// Returns error when the data is too large or cannot be encoded.
func (e *exportEntryCodec) encode(data []byte) ([]byte, error) {
	if int64(len(data)) > e.maxEntryBytes {
		return nil, fmt.Errorf("%w: export data of %d bytes, limit %d", errExportCacheEntryTooLarge, len(data), e.maxEntryBytes)
	}
	exportEntryDefault.Ensure()
	frame, err := export_cache_pwk.EncodeExportEntryWithOptions(nil, &export_cache_pwk.ExportEntry{Data: data}, cacheEncodeOptions)
	if err != nil {
		return nil, fmt.Errorf("encoding export cache entry: %w", err)
	}
	stored, err := e.codec.Encode(frame)
	if err != nil {
		return nil, fmt.Errorf("compressing export cache entry: %w", err)
	}
	return stored, nil
}

// decode verifies a stored entry before exposing the package's export data.
//
// Takes stored ([]byte) which holds the plain or compressed frame.
//
// Returns []byte which borrows the plain frame or the decompressed buffer.
// Returns error which wraps errExportCacheEntryCorrupt for a cache miss caused by a
// decoding or verification failure.
func (e *exportEntryCodec) decode(stored []byte) ([]byte, error) {
	frame, err := e.codec.Decode(stored)
	if err != nil {
		return nil, corruptEntryError(err)
	}
	exportEntryDefault.Ensure()
	view, err := export_cache_pwk.OpenExportEntry(frame, nil)
	if err != nil {
		return nil, corruptEntryError(err)
	}
	return view.Data(), nil
}

// maxStoredBytes bounds the size on disk of an entry.
//
// Returns int64 which allows for framing and for data that compression cannot shrink.
func (e *exportEntryCodec) maxStoredBytes() int64 {
	return storedEntryBound(e.maxEntryBytes)
}

// close releases the compression codecs.
//
// Returns error when a codec fails to close.
func (e *exportEntryCodec) close() error {
	return e.codec.Close()
}

// exportCacheEntry is one entry found by a trim.
type exportCacheEntry struct {
	// modTime is when the entry was written or last used.
	modTime time.Time

	// path is the entry's path relative to the cache directory.
	path string

	// size is the entry's size in bytes.
	size int64
}

// openExportCache opens the dependency cache for a package load.
//
// Takes options (LoadOptions) which specify the cache directory and size limits.
//
// Returns *exportCache which the caller must close, or nil on failure.
// Returns error when the cache directory cannot be located or opened.
func openExportCache(options LoadOptions) (*exportCache, error) {
	directory := options.ExportCacheDirectory
	if directory == "" {
		userCache, err := os.UserCacheDir()
		if err != nil {
			return nil, fmt.Errorf("finding the user cache directory: %w", err)
		}
		directory = filepath.Join(userCache, "piko", "exportdata")
	}
	sandbox, err := safedisk.NewSandbox(directory, safedisk.ModeReadWrite)
	if err != nil {
		return nil, fmt.Errorf("opening the export cache: %w", err)
	}
	return newExportCache(sandbox, options), nil
}

// newExportCache builds a cache over an opened sandbox.
//
// Takes sandbox (safedisk.Sandbox) which holds the cache directory.
// Takes options (LoadOptions) which bound the cache and its entries and choose whether
// entries are compressed.
//
// Returns *exportCache which owns sandbox.
func newExportCache(sandbox safedisk.Sandbox, options LoadOptions) *exportCache {
	limits := options.resolvedLimits()
	return &exportCache{
		sandbox:         sandbox,
		clock:           clock.RealClock(),
		exports:         newExportEntryCodec(options),
		listingCodec:    framecompress.New(listingEntryDefault.Limits(), cacheCompression(options)),
		shards:          sync.Map{},
		maxBytes:        limits.maxExportCacheBytes,
		maxListingBytes: limits.maxGoListOutputBytes,
	}
}

// newExportEntryCodec configures an export data codec for a package load.
//
// Takes options (LoadOptions) which set the entry size and compression policy.
//
// Returns *exportEntryCodec which the caller must close.
func newExportEntryCodec(options LoadOptions) *exportEntryCodec {
	maxEntryBytes := options.resolvedLimits().maxExportEntryBytes
	return &exportEntryCodec{
		codec:         framecompress.New(exportEntryDefault.Limits(), cacheCompression(options)),
		maxEntryBytes: maxEntryBytes,
	}
}

// cacheCompression selects how to store new export data and listings.
//
// Takes options (LoadOptions) which may disable compression.
//
// Returns framecompress.Option which enables compression by default.
func cacheCompression(options LoadOptions) framecompress.Option {
	return framecompress.WithCompression(!options.DisableExportCacheCompression)
}

// storedFrameBound allows room for a cache frame's metadata.
//
// Takes payloadBytes (int64) which limits the payload size.
//
// Returns int64 which is the payload limit plus exportCacheFrameOverhead bytes.
func storedFrameBound(payloadBytes int64) int64 {
	return payloadBytes + exportCacheFrameOverhead
}

// storedEntryBound allows for compression that increases the frame size.
//
// Takes payloadBytes (int64) which limits the uncompressed payload size.
//
// Returns int64 which is the maximum stored entry size in bytes, including framing and
// compression overhead.
func storedEntryBound(payloadBytes int64) int64 {
	frame := storedFrameBound(payloadBytes)
	return frame + frame/exportCacheCompressionSlackDivisor + exportCacheFrameOverhead
}

// cacheEntryPath names a key's entry relative to the cache directory.
//
// Takes key (string) which is the hex key.
// Takes suffix (string) which ends the entry's name and says what it holds.
//
// Returns string which is the entry's relative path.
// Returns error when the key is too short.
func cacheEntryPath(key, suffix string) (string, error) {
	if len(key) <= exportCacheShardLength {
		return "", errExportCacheKeyInvalid
	}
	return filepath.Join(key[:exportCacheShardLength], key+suffix), nil
}

// corruptEntryError marks a verification failure as a corrupt entry.
//
// Takes err (error) which is the failure.
//
// Returns error which wraps errExportCacheEntryCorrupt and err.
func corruptEntryError(err error) error {
	return fmt.Errorf("%w: %w", errExportCacheEntryCorrupt, err)
}
