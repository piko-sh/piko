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
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	// defaultTypeCacheEntriesPerModule is how many persisted entries retention keeps per
	// module root.
	defaultTypeCacheEntriesPerModule = 16

	// defaultTypeCacheMaxBytes is the total size retention keeps the cache directory under.
	defaultTypeCacheMaxBytes int64 = 1 << 30

	// typeCacheFilePrefix starts the name of every persisted type cache entry.
	typeCacheFilePrefix = "typedata-"

	// typeCacheLockName is the lock file a process holds while it prunes the directory.
	typeCacheLockName = ".retention.lock"

	// defaultTypeCacheMinPruneInterval limits how often saving store segments triggers
	// pruning.
	defaultTypeCacheMinPruneInterval = 30 * time.Second
)

// TypeCacheRetentionPolicy bounds a persisted type cache directory.
type TypeCacheRetentionPolicy struct {
	// MaxEntriesPerModule is how many entries are kept per module root, newest first.
	MaxEntriesPerModule int

	// MaxTotalBytes is the total size of the entries kept. The least recently used go first.
	MaxTotalBytes int64

	// MinPruneInterval limits how often segment saves trigger pruning. Zero prunes after
	// each segment save, and whole-build saves always prune.
	MinPruneInterval time.Duration
}

// moduleRootReader reads the module root recorded in one cache file.
type moduleRootReader func(sandbox safedisk.Sandbox, fileName string) (string, error)

// typeCacheRetention prunes cache entries by count and total size. Processes sharing a
// directory skip pruning while another process holds the lock.
type typeCacheRetention struct {
	// sandbox provides access to the cache directory.
	sandbox safedisk.Sandbox

	// readModuleRoot reads the module root recorded in a cache file.
	readModuleRoot moduleRootReader

	// clock supplies the current time for pruning.
	clock clock.Clock

	// policy holds the bounds to prune to.
	policy TypeCacheRetentionPolicy

	// lastPrune is when this process last pruned, in Unix nanoseconds, or zero before the
	// first prune.
	lastPrune atomic.Int64
}

// typeCacheFile describes one persisted entry for pruning.
type typeCacheFile struct {
	// modified is the last write or use of the entry.
	modified time.Time

	// name is the file name inside the cache directory.
	name string

	// moduleRoot is the module root the entry was built for, or empty when unreadable.
	moduleRoot string

	// size is the file size in bytes.
	size int64

	// storeSegment excludes shared store segments from per-module counts. The byte budget
	// can still evict them by last use.
	storeSegment bool
}

// prune removes entries beyond the retention policy. It skips pruning when another
// process holds the directory lock or the receiver is nil.
//
// Returns int which is the number of entries removed.
// Returns error when the directory cannot be listed or an entry cannot be removed.
func (r *typeCacheRetention) prune() (removed int, pruneErr error) {
	if r == nil {
		return 0, nil
	}
	release, acquired, err := newDirectoryLock(r.sandbox, r.clock, typeCacheLockName).tryAcquire()
	if err != nil || !acquired {
		return 0, err
	}
	var errs []error
	defer func() {
		if releaseErr := release(); releaseErr != nil {
			pruneErr = errors.Join(pruneErr, releaseErr)
		}
	}()
	r.lastPrune.Store(r.clock.Now().UnixNano())

	files, err := r.list()
	if err != nil {
		return 0, err
	}
	for _, name := range selectTypeCacheFilesToRemove(files, r.policy) {
		if err := r.sandbox.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("removing %s: %w", name, err))
			continue
		}
		removed++
	}
	return removed, errors.Join(errs...)
}

// pruneIfDue prunes the cache at most once per interval across concurrent callers.
//
// A nil retention policy disables pruning.
//
// Returns int which is the number of entries removed.
// Returns error when pruning fails.
func (r *typeCacheRetention) pruneIfDue() (int, error) {
	if r == nil {
		return 0, nil
	}
	last := r.lastPrune.Load()
	nowNano := r.clock.Now().UnixNano()
	if last != 0 && time.Duration(nowNano-last) < r.policy.MinPruneInterval {
		return 0, nil
	}
	if !r.lastPrune.CompareAndSwap(last, nowNano) {
		return 0, nil
	}
	return r.prune()
}

// touchAndLog marks an entry as used now and logs a failure, which only shortens how long
// retention keeps the entry.
//
// Takes fileName (string) which is the entry that was read.
func (r *typeCacheRetention) touchAndLog(ctx context.Context, fileName string) {
	ctx, l := logger_domain.From(ctx, log)
	if err := r.touch(fileName); err != nil {
		l.Debug(ctx, "Failed to mark a type cache entry as used.", logger_domain.String("entry", fileName), logger_domain.Error(err))
	}
}

// touch marks an entry as used now, so pruning by last use keeps it longer. A nil
// retention does nothing.
//
// Takes fileName (string) which is the entry that was read.
//
// Returns error when the entry's times cannot be updated.
func (r *typeCacheRetention) touch(fileName string) error {
	if r == nil {
		return nil
	}
	now := r.clock.Now()
	return r.sandbox.Chtimes(fileName, now, now)
}

// list returns the cache's entries with their size, last use and module root.
//
// Returns []typeCacheFile which holds one element per entry.
// Returns error when the directory cannot be read.
func (r *typeCacheRetention) list() ([]typeCacheFile, error) {
	entries, err := r.sandbox.ReadDir(".")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("listing type cache directory: %w", err)
	}
	files := make([]typeCacheFile, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		storeSegment := strings.HasPrefix(name, typeStoreFilePrefix)
		if entry.IsDir() || (!storeSegment && !strings.HasPrefix(name, typeCacheFilePrefix)) || !strings.HasSuffix(name, typeCacheFileSuffix) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		moduleRoot, _ := r.readModuleRoot(r.sandbox, name)
		files = append(files, typeCacheFile{modified: info.ModTime(), name: name, moduleRoot: moduleRoot, size: info.Size(), storeSegment: storeSegment})
	}
	return files, nil
}

// DefaultTypeCacheRetentionPolicy retains up to 16 entries per module within 1 GiB total,
// with at least 30 seconds between segment-triggered prunes.
//
// Returns TypeCacheRetentionPolicy which holds the default bounds.
func DefaultTypeCacheRetentionPolicy() TypeCacheRetentionPolicy {
	return TypeCacheRetentionPolicy{
		MaxEntriesPerModule: defaultTypeCacheEntriesPerModule,
		MaxTotalBytes:       defaultTypeCacheMaxBytes,
		MinPruneInterval:    defaultTypeCacheMinPruneInterval,
	}
}

// newTypeCacheRetention creates the pruner for one cache directory.
//
// Takes sandbox (safedisk.Sandbox) which provides access to the cache directory.
// Takes readModuleRoot (moduleRootReader) which reads an entry's module root.
// Takes policy (TypeCacheRetentionPolicy) which bounds the directory.
// Takes pruneClock (clock.Clock) which supplies the current time.
//
// Returns *typeCacheRetention which is ready to prune.
func newTypeCacheRetention(
	sandbox safedisk.Sandbox,
	readModuleRoot moduleRootReader,
	policy TypeCacheRetentionPolicy,
	pruneClock clock.Clock,
) *typeCacheRetention {
	return &typeCacheRetention{
		sandbox:        sandbox,
		readModuleRoot: readModuleRoot,
		clock:          pruneClock,
		policy:         policy,
		lastPrune:      atomic.Int64{},
	}
}

// selectTypeCacheFilesToRemove selects the oldest entries exceeding each module's count
// limit. It then selects the oldest remaining entries and store segments until the total
// fits the byte budget.
//
// Takes files ([]typeCacheFile) which lists the directory's entries.
// Takes policy (TypeCacheRetentionPolicy) which bounds the directory.
//
// Returns []string which names the entries to remove.
func selectTypeCacheFilesToRemove(files []typeCacheFile, policy TypeCacheRetentionPolicy) []string {
	ranked := slices.Clone(files)
	slices.SortFunc(ranked, func(a, b typeCacheFile) int {
		return cmp.Or(b.modified.Compare(a.modified), cmp.Compare(a.name, b.name))
	})

	var remove []string
	kept := make([]typeCacheFile, 0, len(ranked))
	perModule := make(map[string]int)
	var total int64
	for _, file := range ranked {
		if !file.storeSegment {
			perModule[file.moduleRoot]++
		}
		if !file.storeSegment && policy.MaxEntriesPerModule > 0 && perModule[file.moduleRoot] > policy.MaxEntriesPerModule {
			remove = append(remove, file.name)
			continue
		}
		kept = append(kept, file)
		total += file.size
	}
	for index := len(kept) - 1; index >= 0 && policy.MaxTotalBytes > 0 && total > policy.MaxTotalBytes; index-- {
		remove = append(remove, kept[index].name)
		total -= kept[index].size
	}
	return remove
}
