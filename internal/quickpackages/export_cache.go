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
	"encoding/binary"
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

	"github.com/cespare/xxhash/v2"

	"piko.sh/piko/internal/logger/logger_domain"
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

	// exportCacheEntryMagic opens every entry, naming the form of its header.
	exportCacheEntryMagic = "qpx1"

	// exportCacheEntryHeaderSize counts the bytes occupied by the magic number and the
	// xxhash of the export data.
	exportCacheEntryHeaderSize = len(exportCacheEntryMagic) + 8
)

var (
	// errExportCacheKeyInvalid reports a key too short to name an entry.
	errExportCacheKeyInvalid = errors.New("export cache key is too short")

	// errExportCacheEntryCorrupt reports an entry whose header or checksum does not match
	// its data, for example one cut short by a crash.
	errExportCacheEntryCorrupt = errors.New("export cache entry is corrupt")
)

// exportCache stores export data the loader wrote for dependency packages, keyed by a
// digest of everything the data depends on, so later loads decode it instead of checking
// the package again.
type exportCache struct {
	// sandbox confines every write and removal to the cache directory.
	sandbox safedisk.Sandbox

	// clock supplies the time entries are touched and trimmed at.
	clock clock.Clock

	// shards remembers the subdirectories already created, so a store does not create its
	// directory again.
	shards sync.Map

	// maxBytes bounds the size of the cache on disk.
	maxBytes int64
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

// store writes an entry atomically, so a concurrent load never reads part of one.
//
// The entry is not synced to disk. It carries a checksum instead, so an entry a crash cut
// short is read as a miss rather than as export data.
//
// Takes key (string) which is the package's export key.
// Takes data ([]byte) which is the package's export data.
//
// Returns string which is the entry's absolute path.
// Returns error when the entry cannot be written.
func (c *exportCache) store(key string, data []byte) (string, error) {
	relative, err := cacheEntryPath(key, exportCacheEntrySuffix)
	if err != nil {
		return "", err
	}
	if err := c.write(relative, data); err != nil {
		return "", err
	}
	return filepath.Join(c.sandbox.Root(), relative), nil
}

// storeListing writes a persisted listing atomically.
//
// Takes key (string) which is the listing's key.
// Takes data ([]byte) which is the encoded listing.
//
// Returns error when the entry cannot be written.
func (c *exportCache) storeListing(key string, data []byte) error {
	relative, err := cacheEntryPath(key, listingCacheEntrySuffix)
	if err != nil {
		return err
	}
	return c.write(relative, data)
}

// readListing reads a persisted listing and checks its checksum.
//
// Takes key (string) which is the listing's key.
// Takes maxBytes (int) which bounds the entry's size.
//
// Returns []byte which is the encoded listing.
// Returns error when there is no such entry, it is too large or it is corrupt.
func (c *exportCache) readListing(key string, maxBytes int) ([]byte, error) {
	relative, err := cacheEntryPath(key, listingCacheEntrySuffix)
	if err != nil {
		return nil, err
	}
	if !c.touch(relative) {
		return nil, fs.ErrNotExist
	}
	info, err := c.sandbox.Stat(relative)
	if err != nil {
		return nil, fmt.Errorf("stating the persisted listing: %w", err)
	}
	if info.Size() > int64(maxBytes)+int64(exportCacheEntryHeaderSize) {
		return nil, fmt.Errorf("%w: persisted listing of %d bytes", errGoListOutputTooLarge, info.Size())
	}
	entry, err := c.sandbox.ReadFile(relative)
	if err != nil {
		return nil, fmt.Errorf("reading the persisted listing: %w", err)
	}
	return exportCachePayload(entry)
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
	_, writeErr := temporary.Write(exportCacheEntryHeader(data))
	if writeErr == nil {
		_, writeErr = temporary.Write(data)
	}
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

// exportCacheEntryHeader returns the header an entry holding data opens with.
//
// Takes data ([]byte) which is the export data.
//
// Returns []byte which is the magic followed by the data's xxhash.
func exportCacheEntryHeader(data []byte) []byte {
	header := make([]byte, 0, exportCacheEntryHeaderSize)
	header = append(header, exportCacheEntryMagic...)
	return binary.LittleEndian.AppendUint64(header, xxhash.Sum64(data))
}

// exportCachePayload checks an entry's header and returns the export data it holds.
//
// Takes entry ([]byte) which is the entry's content.
//
// Returns []byte which is the export data, sharing entry's storage.
// Returns error when the header or checksum does not match, wrapping
// errExportCacheEntryCorrupt.
func exportCachePayload(entry []byte) ([]byte, error) {
	if len(entry) < exportCacheEntryHeaderSize || string(entry[:len(exportCacheEntryMagic)]) != exportCacheEntryMagic {
		return nil, fmt.Errorf("%w: no header", errExportCacheEntryCorrupt)
	}
	data := entry[exportCacheEntryHeaderSize:]
	if binary.LittleEndian.Uint64(entry[len(exportCacheEntryMagic):exportCacheEntryHeaderSize]) != xxhash.Sum64(data) {
		return nil, fmt.Errorf("%w: checksum mismatch", errExportCacheEntryCorrupt)
	}
	return data, nil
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

// close releases the cache's sandbox.
func (c *exportCache) close() {
	_ = c.sandbox.Close()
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

// openExportCache opens the cache directory a load reads and writes export data in.
//
// Takes options (LoadOptions) which names the directory and bounds its size.
//
// Returns *exportCache which is nil when the directory cannot be used, in which case
// every dependency is checked from source.
// Returns error when the directory cannot be opened.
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
	return &exportCache{
		sandbox:  sandbox,
		clock:    clock.RealClock(),
		shards:   sync.Map{},
		maxBytes: options.resolvedLimits().maxExportCacheBytes,
	}, nil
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
