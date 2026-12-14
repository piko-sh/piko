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

package inspector_adapters

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sync"
	"sync/atomic"
	"time"

	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	// defaultDirPerm is the permission mode for creating cache directories.
	defaultDirPerm = 0o750

	// defaultFilePerm is the permission mode for cache files.
	defaultFilePerm = 0o600

	// typeCacheFileSuffix is the file extension of binary type cache entries.
	typeCacheFileSuffix = ".bin"

	// claimLockAttempts bounds how many times a contending segment removal tries to take the
	// claim lock before giving up.
	claimLockAttempts = 200

	// claimLockRetryInterval sets how long a contending segment removal waits between lock
	// attempts.
	claimLockRetryInterval = 5 * time.Millisecond
)

var (
	// errCorruptTypeData reports invalid encoded type data.
	errCorruptTypeData = errors.New("corrupt type data")

	// errTypeCacheUninitialised reports a cache used without a sandbox or with an empty key.
	errTypeCacheUninitialised = errors.New("binary type cache requires a sandbox and key")
)

// BinaryTypeCache stores checksummed type data and prunes entries according to its
// retention policy.
//
// Reads require a matching schema fingerprint and valid checksums. Type data frames are
// compressed on disk unless compression is turned off. Call Close to release the
// compression state.
type BinaryTypeCache struct {
	// sandbox provides sandboxed file system operations for cache access.
	sandbox safedisk.Sandbox

	// retention prunes entries on first use and after each entry save, and rate-limits
	// pruning after segment saves.
	retention *typeCacheRetention

	// clock supplies the save times recorded in headers and times lock retries.
	clock clock.Clock

	// files encodes and decodes cache entries and store segments.
	files *typeCacheFileCodec

	// lastSavedAt records the last timestamp issued by this cache in Unix nanoseconds.
	lastSavedAt atomic.Int64

	// maxFileBytes limits the size of cache files read into memory.
	maxFileBytes int64

	// startupPrune limits initial pruning to one attempt per cache.
	startupPrune sync.Once

	// compress turns on compression of type data frames on write.
	compress bool
}

// BinaryTypeCacheOption configures a BinaryTypeCache.
type BinaryTypeCacheOption func(*BinaryTypeCache)

var (
	_ inspector_domain.TypeDataProvider = (*BinaryTypeCache)(nil)
)

// NewBinaryTypeCache creates a cache rooted in the supplied sandbox with the default
// retention policy unless overridden.
//
// The largest file read back is the limit registered with ConfigureFrameLimits, so the
// cache and its frames share one setting.
//
// Takes sandbox (safedisk.Sandbox) which provides sandboxed filesystem access to the
// cache directory.
// Takes opts (...BinaryTypeCacheOption) which adjust the cache.
//
// Returns *BinaryTypeCache which is ready for use.
func NewBinaryTypeCache(sandbox safedisk.Sandbox, opts ...BinaryTypeCacheOption) *BinaryTypeCache {
	realClock := clock.RealClock()
	cache := &BinaryTypeCache{
		sandbox:      sandbox,
		retention:    nil,
		clock:        realClock,
		files:        nil,
		startupPrune: sync.Once{},
		lastSavedAt:  atomic.Int64{},
		maxFileBytes: registeredMaxCacheFileBytes(),
		compress:     true,
	}
	cache.retention = newTypeCacheRetention(sandbox, cache.readModuleRoot, DefaultTypeCacheRetentionPolicy(), realClock)
	for _, opt := range opts {
		opt(cache)
	}
	cache.files = newTypeCacheFileCodec(cache.maxFileBytes, cache.compress)
	return cache
}

// GetTypeData reads a cached type build and updates its last-use time.
//
// The cache tries to remove corrupt entries and entries with an incompatible schema. It
// keeps entries in an unknown format or over the configured limits.
//
// Takes cacheKey (string) which identifies the entry to retrieve.
//
// Returns *inspector_dto.TypeCacheEntry which holds the decoded type data and header.
// Returns error when the cache or key is invalid, the entry is missing or unreadable, or
// decoding fails.
func (c *BinaryTypeCache) GetTypeData(ctx context.Context, cacheKey string) (*inspector_dto.TypeCacheEntry, error) {
	if err := validateTypeCacheKey(c.sandbox, cacheKey); err != nil {
		return nil, err
	}
	c.pruneOnFirstUse(ctx)

	fileName := typeCacheFileName(cacheKey)
	data, _, err := c.sandbox.ReadFileLimit(fileName, c.maxFileBytes)
	if err != nil {
		return nil, fmt.Errorf("cache miss or read error for key %s: %w", cacheKey, err)
	}

	entry, _, err := c.files.decode(data)
	if err != nil {
		return nil, c.discardEntry(fileName, fmt.Errorf("unusable cache file for key %s: %w", cacheKey, err))
	}
	c.retention.touchAndLog(ctx, fileName)
	return entry, nil
}

// SaveTypeData atomically replaces the entry for a cache key and then prunes the
// directory. Concurrent readers see only complete entries.
//
// Pruning failures are logged and do not fail the save.
//
// Takes cacheKey (string) which identifies the cache entry.
// Takes entry (inspector_dto.TypeCacheEntry) which holds the type data and its header.
//
// Returns error for an uninitialised cache, an empty key or a failure to create the
// directory, encode the data or write the file.
func (c *BinaryTypeCache) SaveTypeData(ctx context.Context, cacheKey string, entry inspector_dto.TypeCacheEntry) error {
	if err := validateTypeCacheKey(c.sandbox, cacheKey); err != nil {
		return err
	}

	if err := c.sandbox.MkdirAll(".", defaultDirPerm); err != nil {
		return fmt.Errorf("failed to create cache directory: %w", err)
	}
	c.pruneOnFirstUse(ctx)

	file, err := c.files.encode(entry, c.nextSavedAt())
	if err != nil {
		return fmt.Errorf("failed to encode cache file: %w", err)
	}
	if err := c.sandbox.WriteFileAtomic(typeCacheFileName(cacheKey), file, defaultFilePerm); err != nil {
		return fmt.Errorf("failed to write cache file atomically: %w", err)
	}

	c.pruneAndLog(ctx)
	return nil
}

// InvalidateCache removes the cached TypeData for the given key.
//
// Takes cacheKey (string) which identifies the cache entry to remove.
//
// Returns error when the sandbox is missing, the key is empty or the file cannot be
// removed.
func (c *BinaryTypeCache) InvalidateCache(_ context.Context, cacheKey string) error {
	if err := validateTypeCacheKey(c.sandbox, cacheKey); err != nil {
		return err
	}

	fileName := typeCacheFileName(cacheKey)
	err := c.sandbox.Remove(fileName)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to remove cache file %s: %w", fileName, err)
	}
	return nil
}

// Close releases the compression state. The cache must not be used afterwards.
//
// Returns error when the compression state cannot be released.
func (c *BinaryTypeCache) Close() error {
	if c.files == nil {
		return nil
	}
	return c.files.close()
}

// ClearCache removes all cached data from the cache directory.
//
// Returns error when the sandbox is not set or the directory cannot be removed.
func (c *BinaryTypeCache) ClearCache(_ context.Context) error {
	if c.sandbox == nil {
		return errors.New("binary type cache requires a sandbox to clear")
	}

	if err := c.sandbox.RemoveAll("."); err != nil {
		return fmt.Errorf("failed to clear cache directory: %w", err)
	}
	return nil
}

// pruneOnFirstUse prunes the directory once, on the cache's first read or write in this
// process.
func (c *BinaryTypeCache) pruneOnFirstUse(ctx context.Context) {
	c.startupPrune.Do(func() { c.pruneAndLog(ctx) })
}

// pruneAndLog prunes the directory and logs pruning errors without failing the build.
func (c *BinaryTypeCache) pruneAndLog(ctx context.Context) {
	logPrune(ctx, c.retention.prune)
}

// readModuleRoot reads the module root of a cache file from its verified header, without
// reading the type data.
//
// Takes sandbox (safedisk.Sandbox) which holds the cache directory.
// Takes fileName (string) which is the cache file.
//
// Returns string which is the module root.
// Returns error when the header cannot be read or fails verification.
func (c *BinaryTypeCache) readModuleRoot(sandbox safedisk.Sandbox, fileName string) (string, error) {
	header, err := readTypeCacheHeader(sandbox, fileName, c.maxFileBytes)
	if err != nil {
		return "", err
	}
	return header.moduleRoot, nil
}

// pruneIfDueAndLog prunes at the configured interval and logs failures.
func (c *BinaryTypeCache) pruneIfDueAndLog(ctx context.Context) {
	logPrune(ctx, c.retention.pruneIfDue)
}

// discardEntry tries to remove an unusable file unless its format is unknown or it
// exceeds the read limits.
//
// Takes fileName (string) which names the cache file.
// Takes cause (error) which describes the read failure.
//
// Returns error which joins cause with any removal error except a missing file.
func (c *BinaryTypeCache) discardEntry(fileName string, cause error) error {
	if !discardable(cause) {
		return cause
	}
	if err := c.sandbox.Remove(fileName); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(cause, fmt.Errorf("removing unusable cache file %s: %w", fileName, err))
	}
	return cause
}

// nextSavedAt issues strictly increasing timestamps across concurrent saves on this
// cache. When the clock has not advanced, the timestamp increases by one nanosecond.
//
// Returns int64 which is the save time in Unix nanoseconds.
func (c *BinaryTypeCache) nextSavedAt() int64 {
	now := c.clock.Now().UnixNano()
	for {
		last := c.lastSavedAt.Load()
		next := max(now, last+1)
		if c.lastSavedAt.CompareAndSwap(last, next) {
			return next
		}
	}
}

// WithBinaryTypeCacheRetention replaces the retention policy of a BinaryTypeCache.
//
// Takes policy (TypeCacheRetentionPolicy) which bounds the cache directory.
//
// Returns BinaryTypeCacheOption which applies the policy.
func WithBinaryTypeCacheRetention(policy TypeCacheRetentionPolicy) BinaryTypeCacheOption {
	return func(cache *BinaryTypeCache) {
		cache.retention.policy = policy
	}
}

// withBinaryTypeCacheMaxFileBytes sets the largest file the cache can read, in place of
// the limit registered with ConfigureFrameLimits.
//
// Reads of larger files return a cache miss.
//
// Takes maxFileBytes (int64) which sets the byte limit when positive.
//
// Returns BinaryTypeCacheOption which applies the bound.
func withBinaryTypeCacheMaxFileBytes(maxFileBytes int64) BinaryTypeCacheOption {
	return func(cache *BinaryTypeCache) {
		if maxFileBytes > 0 {
			cache.maxFileBytes = maxFileBytes
		}
	}
}

// withBinaryTypeCacheClock sets the clock for save timestamps and pruning.
//
// Takes saveClock (clock.Clock) which supplies the current time. A nil clock leaves the
// setting unchanged.
//
// Returns BinaryTypeCacheOption which applies the clock.
func withBinaryTypeCacheClock(saveClock clock.Clock) BinaryTypeCacheOption {
	return func(cache *BinaryTypeCache) {
		if saveClock != nil {
			cache.clock = saveClock
			cache.retention.clock = saveClock
		}
	}
}

// WithBinaryTypeCacheCompression controls compression when writing type data frames.
//
// Takes enabled (bool) which selects compression when true, the default.
//
// Returns BinaryTypeCacheOption which leaves both plain and compressed frames readable.
func WithBinaryTypeCacheCompression(enabled bool) BinaryTypeCacheOption {
	return func(cache *BinaryTypeCache) {
		cache.compress = enabled
	}
}

// logPrune runs one prune and logs its outcome.
//
// Takes prune (func() (int, error)) which prunes the directory.
func logPrune(ctx context.Context, prune func() (int, error)) {
	ctx, l := logger_domain.From(ctx, log)
	removed, err := prune()
	if err != nil {
		l.Warn(ctx, "Pruning the type cache failed", logger_domain.Error(err))
		return
	}
	if removed > 0 {
		l.Internal(ctx, "[INSPECTOR] Pruned type cache entries beyond the retention budget.", logger_domain.Int("removed", removed))
	}
}

// validateTypeCacheKey checks that the cache is usable and the key is not empty.
//
// Takes sandbox (safedisk.Sandbox) which is the cache's sandbox.
// Takes cacheKey (string) which identifies an entry.
//
// Returns error when the sandbox is missing or the key is empty.
func validateTypeCacheKey(sandbox safedisk.Sandbox, cacheKey string) error {
	if sandbox == nil || cacheKey == "" {
		return errTypeCacheUninitialised
	}
	return nil
}

// typeCacheFileName returns the file name of the entry for a cache key.
//
// Takes cacheKey (string) which identifies the entry.
//
// Returns string which is the file name inside the cache directory.
func typeCacheFileName(cacheKey string) string {
	return typeCacheFilePrefix + cacheKey + typeCacheFileSuffix
}
