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

package coordinator_adapters

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	// AnnotationEntryDirectory is the directory, relative to the project's .piko directory,
	// that holds persisted annotation entries.
	AnnotationEntryDirectory = "cache/annotations"

	// annotationEntryExtension ends every persisted entry's file name.
	annotationEntryExtension = ".pkae"

	// annotationEntryTemporaryPattern names an entry being written.
	annotationEntryTemporaryPattern = "entry-*.tmp"

	// annotationEntryFilePermission is the permission of a persisted entry.
	annotationEntryFilePermission fs.FileMode = 0o640

	// defaultMaxAnnotationEntries bounds the entries kept.
	defaultMaxAnnotationEntries = 4096

	// defaultMaxAnnotationStoreBytes bounds the total size of the entries kept.
	defaultMaxAnnotationStoreBytes int64 = 512 << 20

	// defaultMaxAnnotationEntryBytes bounds one entry.
	defaultMaxAnnotationEntryBytes int64 = 32 << 20

	// staleTemporaryEntryAge is how old an abandoned temporary entry must be before it is
	// removed, so a write in progress in another process is left alone.
	staleTemporaryEntryAge = time.Hour

	// annotationEntryTombstonePattern names a pruned entry moved aside before it is removed.
	// It ends like a temporary entry, so an abandoned one is cleaned up the same way.
	annotationEntryTombstonePattern = "tombstone-*.tmp"
)

var (
	_ coordinator_domain.AnnotationEntryStorePort = (*DiskAnnotationEntryStore)(nil)

	// errNoAnnotationEntrySandbox reports a store constructed without a sandbox.
	errNoAnnotationEntrySandbox = errors.New("the annotation entry store needs a read-write sandbox")

	// errNoAnnotationEntryIdentity reports a store constructed without a build identity.
	errNoAnnotationEntryIdentity = errors.New("the annotation entry store needs the piko build identity")

	// errInvalidAnnotationStoreLimit reports a non-positive bound.
	errInvalidAnnotationStoreLimit = errors.New("annotation entry store bounds must be positive")

	// errInvalidAnnotationEntryKey reports a key that is not a lower-case hexadecimal
	// digest.
	errInvalidAnnotationEntryKey = errors.New("an annotation entry key must be lower-case hexadecimal")

	// errNoAnnotationStoreClock reports a store configured with a nil clock.
	errNoAnnotationStoreClock = errors.New("the annotation entry store needs a clock")

	// errAnnotationEntryTooLarge reports an entry beyond the per-entry bound.
	errAnnotationEntryTooLarge = errors.New("annotation entry is larger than the per-entry bound")
)

// storedAnnotationEntry is what the store's index knows about one persisted entry.
type storedAnnotationEntry struct {
	// size is the entry's size in bytes.
	size int64

	// usedNanos is when the entry was last written or served, in Unix nanoseconds.
	usedNanos int64
}

// annotationEntryStoreHooks run at the points where concurrent loads, stores and prunes
// interleave, so tests can force an interleaving. Every hook is nil outside tests.
type annotationEntryStoreHooks struct {
	// beforeMarkUsed runs after a load read an entry and before its recency is refreshed.
	beforeMarkUsed func(key string)

	// beforeRemove runs after a store pruned an entry from the index and before its file is
	// removed.
	beforeRemove func(key string)

	// afterTombstone runs after a pruned entry's file was moved aside and before the removal
	// decides whether to delete or restore it.
	afterTombstone func(key string)
}

// DiskAnnotationEntryStore caches annotation entries on disk within per-process entry and
// byte limits.
//
// Entries are stored as compressed Periwinkle frames. Writes replace files by rename, and
// reads verify their checksums. A hit refreshes the modification time used for eviction
// after restart.
//
// Each process indexes existing files once. Files created later by other processes can
// push a shared directory past the limits until it is indexed again.
type DiskAnnotationEntryStore struct {
	// cache is the read-write sandbox rooted at the entry directory.
	cache safedisk.Sandbox

	// clock supplies the times recorded for recency and temporary file ages.
	clock clock.Clock

	// index maps keys to what is known about their files, under mu, or nil until first use.
	index map[string]storedAnnotationEntry

	// writing counts the stores of each key whose file is being written, under mu. A key is
	// present only while it has one.
	writing map[string]int

	// removing holds each key whose pruned file is being removed, under mu, mapped to
	// whether a store of that key started during the removal.
	removing map[string]bool

	// hooks lets tests force interleavings, or zero outside tests.
	hooks annotationEntryStoreHooks

	// codec encodes, compresses and verifies entries.
	codec *annotationEntryCodec

	// buildIdentity identifies the piko build every entry is written and read by.
	buildIdentity string

	// recency orders the indexed keys least recently used first, under mu.
	recency entryRecency

	// totalBytes is the indexed entries' total size, under mu.
	totalBytes int64

	// maxEntries bounds the entries kept.
	maxEntries int

	// maxBytes bounds the total size of the entries kept.
	maxBytes int64

	// maxEntryBytes bounds one stored entry. ConfigureFrameLimits bounds its uncompressed
	// frame.
	maxEntryBytes int64

	// uncompressed is true when entries are stored as plain frames.
	uncompressed bool

	// mu guards index, recency, totalBytes, writing and removing. It is never held across
	// file input or output.
	mu sync.Mutex
}

// DiskAnnotationEntryStoreOption configures a disk annotation entry store.
type DiskAnnotationEntryStoreOption func(*DiskAnnotationEntryStore)

// WithMaxAnnotationEntries bounds the number of entries kept.
//
// Takes limit (int) which must be positive.
//
// Returns DiskAnnotationEntryStoreOption which sets the bound.
func WithMaxAnnotationEntries(limit int) DiskAnnotationEntryStoreOption {
	return func(store *DiskAnnotationEntryStore) {
		store.maxEntries = limit
	}
}

// WithMaxAnnotationStoreBytes bounds the total size of the entries kept.
//
// Takes limit (int64) which must be positive.
//
// Returns DiskAnnotationEntryStoreOption which sets the bound.
func WithMaxAnnotationStoreBytes(limit int64) DiskAnnotationEntryStoreOption {
	return func(store *DiskAnnotationEntryStore) {
		store.maxBytes = limit
	}
}

// WithMaxAnnotationEntryBytes bounds the size of one entry. A larger entry is not
// persisted and a larger file is not read.
//
// Takes limit (int64) which must be positive.
//
// Returns DiskAnnotationEntryStoreOption which sets the bound.
func WithMaxAnnotationEntryBytes(limit int64) DiskAnnotationEntryStoreOption {
	return func(store *DiskAnnotationEntryStore) {
		store.maxEntryBytes = limit
	}
}

// WithAnnotationEntryCompression controls compression of new cache entries.
//
// Readers accept both plain and compressed entries.
//
// Takes enabled (bool) which defaults to true.
//
// Returns DiskAnnotationEntryStoreOption which configures compression.
func WithAnnotationEntryCompression(enabled bool) DiskAnnotationEntryStoreOption {
	return func(store *DiskAnnotationEntryStore) {
		store.uncompressed = !enabled
	}
}

// WithAnnotationStoreClock sets the clock the store records recency with.
//
// Takes storeClock (clock.Clock) which must not be nil.
//
// Returns DiskAnnotationEntryStoreOption which sets the clock.
func WithAnnotationStoreClock(storeClock clock.Clock) DiskAnnotationEntryStoreOption {
	return func(store *DiskAnnotationEntryStore) {
		store.clock = storeClock
	}
}

// NewDiskAnnotationEntryStore creates a store over a cache directory. The caller owns the
// sandbox.
//
// Takes cache (safedisk.Sandbox) which is the read-write entry directory.
// Takes buildIdentity (string) which identifies the running piko build. Entries written
// by another build are ignored.
// Takes options (...DiskAnnotationEntryStoreOption) which adjust the bounds.
//
// Returns *DiskAnnotationEntryStore which persists entries.
// Returns error when the sandbox, identity or clock is missing or a bound is not
// positive.
func NewDiskAnnotationEntryStore(cache safedisk.Sandbox, buildIdentity string, options ...DiskAnnotationEntryStoreOption) (*DiskAnnotationEntryStore, error) {
	if cache == nil || cache.IsReadOnly() {
		return nil, errNoAnnotationEntrySandbox
	}
	if buildIdentity == "" {
		return nil, errNoAnnotationEntryIdentity
	}
	store := &DiskAnnotationEntryStore{
		cache:         cache,
		clock:         clock.RealClock(),
		index:         nil,
		recency:       newEntryRecency(0),
		writing:       make(map[string]int),
		removing:      make(map[string]bool),
		hooks:         annotationEntryStoreHooks{beforeMarkUsed: nil, beforeRemove: nil, afterTombstone: nil},
		codec:         nil,
		buildIdentity: buildIdentity,
		totalBytes:    0,
		maxEntries:    defaultMaxAnnotationEntries,
		maxBytes:      defaultMaxAnnotationStoreBytes,
		maxEntryBytes: defaultMaxAnnotationEntryBytes,
		uncompressed:  false,
		mu:            sync.Mutex{},
	}
	for _, option := range options {
		option(store)
	}
	if store.maxEntries <= 0 || store.maxBytes <= 0 || store.maxEntryBytes <= 0 {
		return nil, errInvalidAnnotationStoreLimit
	}
	if store.clock == nil {
		return nil, errNoAnnotationStoreClock
	}
	store.codec = newAnnotationEntryCodec(!store.uncompressed)
	return store, nil
}

// Close releases the store's compression codecs. The caller still owns the sandbox.
//
// Returns error when a codec fails to close.
func (s *DiskAnnotationEntryStore) Close() error {
	return s.codec.close()
}

// Load returns the entry persisted under key, refreshing its recency.
//
// Takes key (string) which is the entry-result key.
//
// Returns *coordinator_domain.PersistedAnnotationEntry which is the validated entry.
// Returns error which wraps coordinator_domain.ErrAnnotationEntryNotFound when none is
// stored, or errAnnotationEntryInvalid when it fails validation.
func (s *DiskAnnotationEntryStore) Load(ctx context.Context, key string) (*coordinator_domain.PersistedAnnotationEntry, error) {
	return s.load(ctx, key, s.codec.decode)
}

// LoadFacts returns the entry persisted under key without decoding its annotated tree,
// refreshing its recency.
//
// Takes key (string) which is the entry-result key.
//
// Returns *coordinator_domain.PersistedAnnotationEntry which is the validated entry
// without its tree.
// Returns error which wraps coordinator_domain.ErrAnnotationEntryNotFound when none is
// stored, or errAnnotationEntryInvalid when it fails validation.
func (s *DiskAnnotationEntryStore) LoadFacts(ctx context.Context, key string) (*coordinator_domain.PersistedAnnotationEntry, error) {
	return s.load(ctx, key, s.codec.decodeFacts)
}

// Store persists an entry under key, then prunes the least recently used entries beyond
// the bounds.
//
// Takes key (string) which is the entry-result key.
// Takes entry (*coordinator_domain.PersistedAnnotationEntry) which is read, never
// written.
//
// Returns error when the entry cannot be encoded, is too large or cannot be written.
func (s *DiskAnnotationEntryStore) Store(ctx context.Context, key string, entry *coordinator_domain.PersistedAnnotationEntry) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("storing an annotation entry: %w", context.Cause(ctx))
	}
	name, err := entryFileName(key)
	if err != nil {
		return err
	}
	data, err := s.codec.encode(s.buildIdentity, key, entry)
	if err != nil {
		return fmt.Errorf("encoding annotation entry %s: %w", key, err)
	}
	if int64(len(data)) > s.maxEntryBytes {
		return fmt.Errorf("entry %s of %d bytes: %w", key, len(data), errAnnotationEntryTooLarge)
	}
	s.ensureIndex(ctx)
	s.beginWrite(key)
	if err := s.writeReplacing(name, data); err != nil {
		if s.endFailedWrite(key) {
			s.indexOrphan(ctx, key, name)
		}
		return fmt.Errorf("writing annotation entry %s: %w", key, err)
	}
	victims, kept := s.recordStored(key, int64(len(data)))
	s.removePruned(ctx, victims, kept)
	return nil
}

// load reads, validates and decodes the entry persisted under key, refreshing its
// recency.
//
// Takes key (string) which is the entry-result key.
// Takes decode (func(ctx context.Context, data []byte, buildIdentity, key string)
// (*coordinator_domain.PersistedAnnotationEntry, error)) which decodes the entry, with or
// without its tree.
//
// Returns *coordinator_domain.PersistedAnnotationEntry which is the validated entry.
// Returns error which wraps coordinator_domain.ErrAnnotationEntryNotFound when none is
// stored, or errAnnotationEntryInvalid when it fails validation.
func (s *DiskAnnotationEntryStore) load(
	ctx context.Context,
	key string,
	decode func(ctx context.Context, data []byte, buildIdentity, key string) (*coordinator_domain.PersistedAnnotationEntry, error),
) (*coordinator_domain.PersistedAnnotationEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("loading an annotation entry: %w", context.Cause(ctx))
	}
	name, err := entryFileName(key)
	if err != nil {
		return nil, err
	}
	data, err := s.readEntry(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("entry %s: %w", key, coordinator_domain.ErrAnnotationEntryNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("reading annotation entry %s: %w", key, err)
	}
	entry, err := decode(ctx, data, s.buildIdentity, key)
	if err != nil {
		return nil, fmt.Errorf("annotation entry %s: %w", key, err)
	}
	if s.hooks.beforeMarkUsed != nil {
		s.hooks.beforeMarkUsed(key)
	}
	s.markUsed(ctx, key, name, int64(len(data)))
	return entry, nil
}

// beginWrite registers a store of key whose file is about to be written, so a removal of
// the key neither starts nor keeps a file this store may have put in place.
//
// Takes key (string) which is the entry's key.
//
// Concurrency: The store lock protects the index and pending writes and removals.
func (s *DiskAnnotationEntryStore) beginWrite(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writing[key]++
	if _, removing := s.removing[key]; removing {
		s.removing[key] = true
	}
}

// endFailedWrite deregisters a store of key whose file write failed.
//
// A prune that chose the key while the write was in progress either skipped its file or
// moved it back into place, leaving the previous entry on disk for this store to index.
//
// Takes key (string) which is the entry's key.
//
// Returns bool which is true when the file is unindexed and no other store or removal is
// pending.
//
// Concurrency: The store lock protects the index and pending writes and removals.
func (s *DiskAnnotationEntryStore) endFailedWrite(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endWriteLocked(key)
	return s.unaccountedLocked(key)
}

// unaccountedLocked reports whether nothing accounts for a key's file. The caller holds
// mu.
//
// Takes key (string) which is the entry's key.
//
// Returns bool which is true when the key is not indexed, no store of it is writing and
// no removal of it is in progress.
func (s *DiskAnnotationEntryStore) unaccountedLocked(key string) bool {
	if _, indexed := s.index[key]; indexed {
		return false
	}
	if s.writing[key] > 0 {
		return false
	}
	_, removing := s.removing[key]
	return !removing
}

// indexOrphan records a surviving entry file after a failed store so it counts towards
// the cache bounds and can be pruned.
//
// Takes key (string) which is the entry's key.
// Takes name (string) which is its file name.
func (s *DiskAnnotationEntryStore) indexOrphan(ctx context.Context, key, name string) {
	ctx, l := logger_domain.From(ctx, log)
	info, err := s.cache.Stat(name)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			l.Trace(ctx, "Cannot inspect an unindexed annotation entry", logger_domain.String("key", key), logger_domain.Error(err))
		}
		return
	}
	victims, kept, indexed := s.recordOrphan(key, info.Size())
	if indexed {
		s.removePruned(ctx, victims, kept)
	}
}

// recordOrphan indexes a key's file if nothing accounts for it yet, then prunes from the
// index the least recently used entries beyond the bounds.
//
// Takes key (string) which is the entry's key.
// Takes size (int64) which is its file's size.
//
// Returns []string which lists the pruned keys, whose files the caller removes.
// Returns int which is the number of entries kept.
// Returns bool which is false when something else accounted for the key meanwhile.
//
// Concurrency: The store lock protects the index and pending writes and removals.
func (s *DiskAnnotationEntryStore) recordOrphan(key string, size int64) ([]string, int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.unaccountedLocked(key) {
		return nil, len(s.index), false
	}
	s.setLocked(key, storedAnnotationEntry{size: size, usedNanos: s.clock.Now().UnixNano()})
	return s.evictLocked(), len(s.index), true
}

// endWriteLocked deregisters a store of key. The caller holds mu.
//
// Takes key (string) which is the entry's key.
func (s *DiskAnnotationEntryStore) endWriteLocked(key string) {
	s.writing[key]--
	if s.writing[key] <= 0 {
		delete(s.writing, key)
	}
}

// readEntry reads an entry file no larger than the per-entry bound into a buffer of its
// exact size.
//
// Takes name (string) which is the entry's file name.
//
// Returns []byte which is the content.
// Returns error which wraps fs.ErrNotExist when the file is missing, or another error
// when it cannot be read, is too large or changed size while read.
func (s *DiskAnnotationEntryStore) readEntry(name string) ([]byte, error) {
	file, err := s.cache.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > s.maxEntryBytes {
		return nil, fmt.Errorf("%s of %d bytes: %w", name, info.Size(), errAnnotationEntryTooLarge)
	}
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(file, data); err != nil {
		return nil, err
	}
	var probe [1]byte
	if read, _ := file.Read(probe[:]); read != 0 {
		return nil, fmt.Errorf("%s grew while it was read: %w", name, errAnnotationEntryInvalid)
	}
	return data, nil
}

// writeReplacing writes data to a temporary file beside name and renames it into place.
//
// Takes name (string) which is the entry's file name.
// Takes data ([]byte) which is the content.
//
// Returns error when the file cannot be written or renamed.
func (s *DiskAnnotationEntryStore) writeReplacing(name string, data []byte) error {
	file, err := s.cache.CreateTemp(".", annotationEntryTemporaryPattern)
	if err != nil {
		return err
	}
	temporary := filepath.Base(file.Name())
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = s.cache.Remove(temporary)
		return err
	}
	if err := s.cache.Chmod(temporary, annotationEntryFilePermission); err != nil {
		_ = s.cache.Remove(temporary)
		return err
	}
	if err := s.cache.Rename(temporary, name); err != nil {
		_ = s.cache.Remove(temporary)
		return err
	}
	return nil
}

// markUsed refreshes an entry's last-use time on disk and in the index.
//
// An entry pruned since the read stays out of the index. A failed timestamp update still
// refreshes the indexed time for this process.
//
// Takes key (string) which is the entry's key.
// Takes name (string) which is its file name.
// Takes size (int64) which is its size.
//
// Concurrency: The store lock protects the index and pending writes and removals.
func (s *DiskAnnotationEntryStore) markUsed(ctx context.Context, key, name string, size int64) {
	now := s.clock.Now()
	if err := s.cache.Chtimes(name, now, now); err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "Cannot refresh the time of an annotation entry", logger_domain.String("key", key), logger_domain.Error(err))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, indexed := s.index[key]; !indexed {
		return
	}
	s.setLocked(key, storedAnnotationEntry{size: size, usedNanos: now.UnixNano()})
}

// recordStored indexes a written entry and prunes from the index the least recently used
// entries beyond the bounds.
//
// Takes key (string) which is the entry's key.
// Takes size (int64) which is its size.
//
// Returns []string which lists the pruned keys, whose files the caller removes.
// Returns int which is the number of entries kept.
//
// Concurrency: The store lock protects the index and pending writes and removals.
func (s *DiskAnnotationEntryStore) recordStored(key string, size int64) ([]string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endWriteLocked(key)
	s.setLocked(key, storedAnnotationEntry{size: size, usedNanos: s.clock.Now().UnixNano()})
	victims := s.evictLocked()
	return victims, len(s.index)
}

// removePruned removes the files of pruned entries, leaving any stored again since.
//
// Takes victims ([]string) which lists the pruned keys.
// Takes kept (int) which is the number of entries kept, for the log.
func (s *DiskAnnotationEntryStore) removePruned(ctx context.Context, victims []string, kept int) {
	if len(victims) == 0 {
		return
	}
	ctx, l := logger_domain.From(ctx, log)
	removed := 0
	for _, victim := range victims {
		if s.hooks.beforeRemove != nil {
			s.hooks.beforeRemove(victim)
		}
		removedOne, err := s.removeUnlessStored(ctx, victim)
		if err != nil {
			l.Trace(ctx, "Cannot remove a pruned annotation entry", logger_domain.String("key", victim), logger_domain.Error(err))
		}
		if removedOne {
			removed++
		}
	}
	l.Trace(ctx, "Pruned persisted annotation entries", logger_domain.Int("removed", removed), logger_domain.Int("kept", kept))
}

// removeUnlessStored removes a pruned entry unless a concurrent store has replaced or
// claimed it.
//
// The store lock is released during file operations. If a new store claims the key during
// removal, the previous file is restored and accounted for even if that store fails.
//
// Takes key (string) which is the pruned key.
//
// Returns bool which is true when the file was removed or already gone.
// Returns error when the file cannot be moved aside, restored or removed.
func (s *DiskAnnotationEntryStore) removeUnlessStored(ctx context.Context, key string) (bool, error) {
	if !s.beginRemove(key) {
		return false, nil
	}
	tombstone, moved, err := s.moveAside(key + annotationEntryExtension)
	if s.hooks.afterTombstone != nil {
		s.hooks.afterTombstone(key)
	}
	storedDuring := s.endRemove(key)
	if err != nil || !moved {
		return err == nil, err
	}
	if storedDuring {
		if err := s.cache.Rename(tombstone, key+annotationEntryExtension); err != nil {
			_ = s.cache.Remove(tombstone)
			return false, fmt.Errorf("restoring an entry stored again during its removal: %w", err)
		}
		s.indexOrphan(ctx, key, key+annotationEntryExtension)
		return false, nil
	}
	if err := s.cache.Remove(tombstone); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return true, nil
}

// beginRemove registers the removal of a pruned key unless the key was stored again or is
// being written.
//
// Takes key (string) which is the pruned key.
//
// Returns bool which is true when the removal may proceed.
//
// Concurrency: The store lock protects the index and pending writes and removals.
func (s *DiskAnnotationEntryStore) beginRemove(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, storedAgain := s.index[key]; storedAgain {
		return false
	}
	if s.writing[key] > 0 {
		return false
	}
	if _, removing := s.removing[key]; removing {
		return false
	}
	s.removing[key] = false
	return true
}

// endRemove deregisters the removal of a pruned key.
//
// Takes key (string) which is the pruned key.
//
// Returns bool which is true when a store of the key started during the removal.
//
// Concurrency: The store lock protects the index and pending writes and removals.
func (s *DiskAnnotationEntryStore) endRemove(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	storedDuring := s.removing[key]
	delete(s.removing, key)
	return storedDuring
}

// moveAside renames an entry file to a fresh tombstone.
//
// Takes name (string) which is the entry's file name.
//
// Returns string which is the tombstone's name.
// Returns bool which is false when the entry file did not exist.
// Returns error when the tombstone cannot be created or the file cannot be moved.
func (s *DiskAnnotationEntryStore) moveAside(name string) (string, bool, error) {
	file, err := s.cache.CreateTemp(".", annotationEntryTombstonePattern)
	if err != nil {
		return "", false, err
	}
	tombstone := filepath.Base(file.Name())
	if err := file.Close(); err != nil {
		_ = s.cache.Remove(tombstone)
		return "", false, err
	}
	if err := s.cache.Rename(name, tombstone); err != nil {
		_ = s.cache.Remove(tombstone)
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	return tombstone, true, nil
}

// setLocked records an entry in the index. The caller holds mu.
//
// Takes key (string) which is the entry's key.
// Takes stored (storedAnnotationEntry) which describes it.
func (s *DiskAnnotationEntryStore) setLocked(key string, stored storedAnnotationEntry) {
	if previous, ok := s.index[key]; ok {
		s.totalBytes -= previous.size
	}
	s.index[key] = stored
	s.totalBytes += stored.size
	s.recency.touch(key, stored.usedNanos)
}

// ensureIndex builds the entry index and removes abandoned temporary files.
//
// Concurrency: Directory reads run outside the store lock. The first completed index is
// kept.
func (s *DiskAnnotationEntryStore) ensureIndex(ctx context.Context) {
	s.mu.Lock()
	indexed := s.index != nil
	s.mu.Unlock()
	if indexed {
		return
	}
	listing := s.listEntries(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.index != nil {
		return
	}
	s.index = make(map[string]storedAnnotationEntry, len(listing))
	s.recency = newEntryRecency(len(listing))
	s.totalBytes = 0
	for key, stored := range listing {
		s.setLocked(key, stored)
	}
}

// listEntries reads the entry directory, removing temporary files abandoned longer than
// staleTemporaryEntryAge.
//
// Returns map[string]storedAnnotationEntry which describes each entry file found.
func (s *DiskAnnotationEntryStore) listEntries(ctx context.Context) map[string]storedAnnotationEntry {
	listing := make(map[string]storedAnnotationEntry)
	entries, err := s.cache.ReadDir(".")
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "Cannot list the annotation entry directory", logger_domain.Error(err))
		return listing
	}
	cutoff := s.clock.Now().Add(-staleTemporaryEntryAge)
	for _, directoryEntry := range entries {
		info, err := directoryEntry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		name := directoryEntry.Name()
		if strings.HasSuffix(name, ".tmp") {
			if info.ModTime().Before(cutoff) {
				_ = s.cache.Remove(name)
			}
			continue
		}
		key, ok := strings.CutSuffix(name, annotationEntryExtension)
		if !ok || validEntryKey(key) != nil {
			continue
		}
		listing[key] = storedAnnotationEntry{size: info.Size(), usedNanos: info.ModTime().UnixNano()}
	}
	return listing
}

// evictLocked drops the least recently used entries from the index until both bounds
// hold. The caller holds mu and removes the returned entries' files.
//
// The recency order finds each victim in logarithmic time, so evicting many entries at
// once, as after lowering a bound, is not quadratic.
//
// Returns []string which lists the evicted keys.
func (s *DiskAnnotationEntryStore) evictLocked() []string {
	var victims []string
	for len(s.index) > 0 && (len(s.index) > s.maxEntries || s.totalBytes > s.maxBytes) {
		victim := s.recency.popOldest()
		s.totalBytes -= s.index[victim].size
		delete(s.index, victim)
		victims = append(victims, victim)
	}
	return victims
}

// entryFileName returns the file name of a key's entry.
//
// Takes key (string) which is the entry-result key.
//
// Returns string which is the file name.
// Returns error which wraps errInvalidAnnotationEntryKey when the key is not a lower-case
// hexadecimal digest.
func entryFileName(key string) (string, error) {
	if err := validEntryKey(key); err != nil {
		return "", err
	}
	return key + annotationEntryExtension, nil
}

// validEntryKey checks that a key is a lower-case hexadecimal digest, so it is a safe
// file name.
//
// Takes key (string) which is the key.
//
// Returns error which wraps errInvalidAnnotationEntryKey otherwise.
func validEntryKey(key string) error {
	if key == "" || len(key) > maxAnnotationEntryKeyLength {
		return fmt.Errorf("key of %d characters: %w", len(key), errInvalidAnnotationEntryKey)
	}
	for _, character := range key {
		if (character < '0' || character > '9') && (character < 'a' || character > 'f') {
			return fmt.Errorf("key %q: %w", key, errInvalidAnnotationEntryKey)
		}
	}
	return nil
}
