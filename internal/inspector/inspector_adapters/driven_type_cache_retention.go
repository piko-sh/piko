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
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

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

	// typeCacheLockStaleAfter sets the age at which another process may take over a prune
	// lock.
	typeCacheLockStaleAfter = 2 * time.Minute

	// typeCacheLockTokenBytes sets the number of random bytes identifying a prune lock
	// holder.
	typeCacheLockTokenBytes = 16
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

	// suffix is the file extension of the cache's entries.
	suffix string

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

// newTypeCacheRetention creates the pruner for one cache directory.
//
// Takes sandbox (safedisk.Sandbox) which provides access to the cache directory.
// Takes suffix (string) which is the file extension of the cache's entries.
// Takes readModuleRoot (moduleRootReader) which reads an entry's module root.
// Takes policy (TypeCacheRetentionPolicy) which bounds the directory.
// Takes pruneClock (clock.Clock) which supplies the current time.
//
// Returns *typeCacheRetention which is ready to prune.
func newTypeCacheRetention(
	sandbox safedisk.Sandbox,
	suffix string,
	readModuleRoot moduleRootReader,
	policy TypeCacheRetentionPolicy,
	pruneClock clock.Clock,
) *typeCacheRetention {
	return &typeCacheRetention{
		sandbox:        sandbox,
		readModuleRoot: readModuleRoot,
		clock:          pruneClock,
		suffix:         suffix,
		policy:         policy,
		lastPrune:      atomic.Int64{},
	}
}

// prune removes entries beyond the retention policy. It skips pruning when another
// process holds the directory lock or the receiver is nil.
//
// Returns int which is the number of entries removed.
// Returns error when the directory cannot be listed or an entry cannot be removed.
func (r *typeCacheRetention) prune() (int, error) {
	if r == nil {
		return 0, nil
	}
	release, acquired, err := r.acquireLock()
	if err != nil || !acquired {
		return 0, err
	}
	defer release()
	r.lastPrune.Store(r.clock.Now().UnixNano())

	files, err := r.list()
	if err != nil {
		return 0, err
	}
	var errs []error
	removed := 0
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

// touch marks an entry as used now, so pruning by last use keeps it longer. A nil
// retention does nothing.
//
// Takes fileName (string) which is the entry that was read.
func (r *typeCacheRetention) touch(fileName string) {
	if r == nil {
		return
	}
	now := r.clock.Now()
	_ = r.sandbox.Chtimes(fileName, now, now)
}

// acquireLock tries to take the directory's prune lock, reclaiming a stale lock when
// possible.
//
// Two processes can both reclaim a stale lock, so pruning must tolerate files already
// removed by another process.
//
// Returns func() which releases the lock, or nil if no lock was acquired.
// Returns bool which reports whether the lock was acquired.
// Returns error when token generation or lock creation fails for a reason other than
// contention.
func (r *typeCacheRetention) acquireLock() (func(), bool, error) {
	token := make([]byte, typeCacheLockTokenBytes)
	if _, err := rand.Read(token); err != nil {
		return nil, false, fmt.Errorf("generating type cache lock token: %w", err)
	}
	encodedToken := []byte(hex.EncodeToString(token))
	for range 2 {
		err := r.createLock(encodedToken)
		if err == nil {
			return func() { r.releaseLock(encodedToken) }, true, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, false, err
		}
		if !r.lockIsStale() {
			return nil, false, nil
		}
		_ = r.sandbox.Remove(typeCacheLockName)
	}
	return nil, false, nil
}

// createLock creates the directory's prune lock holding a token.
//
// Takes token ([]byte) which identifies the holder.
//
// Returns error which wraps fs.ErrExist when another process holds the lock, or reports a
// lock that could not be created or written.
func (r *typeCacheRetention) createLock(token []byte) error {
	lock, err := r.sandbox.OpenFile(typeCacheLockName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, defaultFilePerm)
	if err != nil {
		return fmt.Errorf("creating type cache lock: %w", err)
	}
	_, writeErr := lock.Write(token)
	if err := errors.Join(writeErr, lock.Close()); err != nil {
		_ = r.sandbox.Remove(typeCacheLockName)
		return fmt.Errorf("writing type cache lock: %w", err)
	}
	return nil
}

// releaseLock checks the holder's token before removing the prune lock.
//
// The check and removal are separate operations. A concurrent stale-lock takeover can
// replace the file between them.
//
// Takes token ([]byte) which is the token the holder wrote into the lock file.
func (r *typeCacheRetention) releaseLock(token []byte) {
	held, err := r.sandbox.ReadFile(typeCacheLockName)
	if err != nil || !bytes.Equal(held, token) {
		return
	}
	_ = r.sandbox.Remove(typeCacheLockName)
}

// lockIsStale reports whether the existing lock file is old enough to take over.
//
// Returns bool which is true when the lock is stale or already gone.
func (r *typeCacheRetention) lockIsStale() bool {
	info, err := r.sandbox.Stat(typeCacheLockName)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	return r.clock.Now().Sub(info.ModTime()) > typeCacheLockStaleAfter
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
		if entry.IsDir() || (!storeSegment && !strings.HasPrefix(name, typeCacheFilePrefix)) || !strings.HasSuffix(name, r.suffix) {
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
