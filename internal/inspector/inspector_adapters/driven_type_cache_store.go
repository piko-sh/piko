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
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/cespare/xxhash/v2"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// typeStoreFilePrefix starts the name of every external type store segment.
	typeStoreFilePrefix = "typestore-"

	// maxStoreKeyFileNameLength bounds the store key used in a segment file name.
	maxStoreKeyFileNameLength = 64

	// storeKeySeparator ends the store key in a segment's file name.
	storeKeySeparator = "-"

	// claimMarker separates a segment's name from the random suffix of its claim name.
	claimMarker = ".superseded-"

	// claimSuffixBytes is how many random bytes make a superseded segment's claim name
	// unique among processes.
	claimSuffixBytes = 8

	// typeStoreClaimLockName serialises segment claim removals and crash recovery across
	// processes.
	typeStoreClaimLockName = ".typestore-claim.lock"
)

var (
	_ inspector_domain.TypeStoreProvider = (*BinaryTypeCache)(nil)

	// errInvalidStoreKey reports a store key that cannot be used in a file name.
	errInvalidStoreKey = errors.New("store key must be a non-empty hexadecimal string")

	// errClaimLockContended reports that another process held the segment claim lock for the
	// entire wait budget.
	errClaimLockContended = errors.New("type store claim lock is held by another process")
)

// LoadStoreSegments opens the store's segments after attempting to recover interrupted
// removals.
//
// The cache skips unreadable segments, tries to delete corrupt ones and marks opened
// segments as used. Package decoding waits until first use.
//
// Takes storeKey (string) which identifies the store.
//
// Returns []inspector_domain.TypeStoreSegment which holds the opened segments for
// admission.
// Returns error when the key is invalid, directory listing fails or cancellation
// interrupts loading.
func (c *BinaryTypeCache) LoadStoreSegments(ctx context.Context, storeKey string) ([]inspector_domain.TypeStoreSegment, error) {
	ctx, l := logger_domain.From(ctx, log)
	if err := validateStoreKey(storeKey); err != nil {
		return nil, err
	}
	c.pruneOnFirstUse(ctx)
	entries, err := c.sandbox.ReadDir(".")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing type store segments: %w", err)
	}

	if c.recoverClaimedSegments(ctx, entries, storeKey) {
		entries, err = c.sandbox.ReadDir(".")
		if err != nil {
			return nil, fmt.Errorf("listing type store segments: %w", err)
		}
	}
	prefix := typeStoreFilePrefix + storeKey + storeKeySeparator
	segments := make([]inspector_domain.TypeStoreSegment, 0)
	var scratch wire.VerifyScratch
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, typeCacheFileSuffix) {
			continue
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("loading type store segments: %w", context.Cause(ctx))
		}
		segment, err := c.readStoreSegment(ctx, name, &scratch)
		scratch.Reset()
		if err != nil {
			l.Warn(ctx, "Skipped an unusable type store segment.", logger_domain.String("segment", name), logger_domain.Error(err))
			continue
		}
		segments = append(segments, segment)
	}
	return segments, nil
}

// SaveStoreSegment writes a batch of packages and its save timestamp to a segment.
//
// Takes storeKey (string) which identifies the store.
// Takes entry (inspector_dto.TypeCacheEntry) which holds the packages.
//
// Returns string which is the written segment's name.
// Returns error when the store key is invalid or the segment cannot be encoded or
// written.
func (c *BinaryTypeCache) SaveStoreSegment(ctx context.Context, storeKey string, entry inspector_dto.TypeCacheEntry) (string, error) {
	if err := validateStoreKey(storeKey); err != nil {
		return "", err
	}
	if entry.TypeData == nil {
		return "", errors.New("type store segment has no type data")
	}
	if err := c.sandbox.MkdirAll(".", defaultDirPerm); err != nil {
		return "", fmt.Errorf("failed to create cache directory: %w", err)
	}
	c.pruneOnFirstUse(ctx)

	entry.StoreKey = storeKey
	name := typeStoreSegmentFileName(storeKey, entry)
	file, err := c.files.encode(entry, c.nextSavedAt())
	if err != nil {
		return "", fmt.Errorf("failed to encode type store segment: %w", err)
	}
	if err := c.sandbox.WriteFileAtomic(name, file, defaultFilePerm); err != nil {
		return "", fmt.Errorf("failed to write type store segment atomically: %w", err)
	}
	c.pruneIfDueAndLog(ctx)
	return name, nil
}

// InvalidateStoreSegment removes a segment that failed admission.
//
// Takes name (string) which is the segment's file name.
//
// Returns error when the file exists but cannot be removed.
func (c *BinaryTypeCache) InvalidateStoreSegment(_ context.Context, name string) error {
	if err := validateStoreSegmentName(name); err != nil {
		return err
	}
	if err := c.sandbox.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to remove type store segment %s: %w", name, err)
	}
	return nil
}

// LoadStoreSegment opens one persisted segment without decoding its packages.
//
// Takes name (string) which is the segment's file name.
//
// Returns inspector_domain.TypeStoreSegment which holds the opened segment for admission.
// Returns error when the name is invalid or the file cannot be read or verified.
func (c *BinaryTypeCache) LoadStoreSegment(ctx context.Context, name string) (inspector_domain.TypeStoreSegment, error) {
	if err := validateStoreSegmentName(name); err != nil {
		return inspector_domain.TypeStoreSegment{}, err
	}
	return c.readStoreSegment(ctx, name, nil)
}

// RemoveSupersededStoreSegment removes the loaded version of a segment after compaction.
//
// It serialises with claim recovery through a directory lock file and claims the file
// before checking its saved timestamp. A differing timestamp identifies a concurrent
// rewrite, and the claimed file is restored without overwriting any newer file at the
// segment name.
//
// Takes segment (inspector_domain.TypeStoreSegment) which is the segment as it was
// loaded.
//
// Returns error when the name is not a segment's or the file cannot be locked, renamed,
// restored, or removed. A segment that no longer exists is not an error.
func (c *BinaryTypeCache) RemoveSupersededStoreSegment(ctx context.Context, segment inspector_domain.TypeStoreSegment) (removeErr error) {
	if err := validateStoreSegmentName(segment.Name); err != nil {
		return err
	}
	release, acquired, err := c.acquireClaimLock(ctx, true)
	if err != nil {
		return fmt.Errorf("acquiring claim lock for type store segment %s: %w", segment.Name, err)
	}
	if !acquired {
		return fmt.Errorf("acquiring claim lock for type store segment %s: %w", segment.Name, errClaimLockContended)
	}
	defer func() {
		if releaseErr := release(); releaseErr != nil {
			removeErr = errors.Join(removeErr, releaseErr)
		}
	}()

	suffix := make([]byte, claimSuffixBytes)
	if _, err := rand.Read(suffix); err != nil {
		return fmt.Errorf("naming the claim on type store segment %s: %w", segment.Name, err)
	}
	claimed := "." + segment.Name + claimMarker + hex.EncodeToString(suffix)
	if err := c.sandbox.Rename(segment.Name, claimed); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("claiming superseded type store segment %s: %w", segment.Name, err)
	}
	if c.claimedSegmentWasRewritten(claimed, segment.SavedAt) {
		if err := c.restoreClaimedSegment(claimed, segment.Name); err != nil {
			return fmt.Errorf("restoring rewritten type store segment %s: %w", segment.Name, err)
		}
		return nil
	}
	if err := c.sandbox.Remove(claimed); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to remove superseded type store segment %s: %w", segment.Name, err)
	}
	return nil
}

// recoverClaimedSegments restores files left behind by interrupted segment removals. It
// skips recovery while another process holds the claim lock, and never overwrites a newer
// file already occupying the original segment name.
//
// Takes entries ([]fs.DirEntry) which lists the cache directory.
// Takes storeKey (string) which identifies the store.
//
// Returns bool which is true when claims were recovered, so the directory is listed
// again.
func (c *BinaryTypeCache) recoverClaimedSegments(ctx context.Context, entries []fs.DirEntry, storeKey string) bool {
	prefix := "." + typeStoreFilePrefix + storeKey + storeKeySeparator
	hasClaim := false
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), prefix) && strings.Contains(entry.Name(), claimMarker) {
			hasClaim = true
			break
		}
	}
	if !hasClaim {
		return false
	}

	ctx, l := logger_domain.From(ctx, log)
	release, acquired, err := c.acquireClaimLock(ctx, false)
	if err != nil {
		l.Warn(ctx, "Failed to acquire type store claim lock for recovery.", logger_domain.Error(err))
		return false
	}
	if !acquired {
		return false
	}
	defer func() {
		if releaseErr := release(); releaseErr != nil {
			l.Warn(ctx, "Failed to release the type store claim lock.", logger_domain.Error(releaseErr))
		}
	}()

	for _, entry := range entries {
		claimed := entry.Name()
		name, _, isClaim := strings.Cut(strings.TrimPrefix(claimed, "."), claimMarker)
		if entry.IsDir() || !strings.HasPrefix(claimed, prefix) || !isClaim {
			continue
		}
		if err := c.restoreClaimedSegment(claimed, name); err != nil {
			l.Warn(ctx, "Failed to restore a claimed type store segment.", logger_domain.String("segment", name), logger_domain.Error(err))
		}
	}
	return true
}

// restoreClaimedSegment restores a claimed segment to target without overwriting an
// existing file, then removes the claim path.
//
// Takes claimed (string) which is the temporary claim file name.
// Takes target (string) which is the original segment file name.
//
// Returns error when linking or cleaning up fails for a reason other than a missing claim
// or an existing target.
func (c *BinaryTypeCache) restoreClaimedSegment(claimed, target string) error {
	err := c.sandbox.Link(claimed, target)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if removeErr := c.sandbox.Remove(claimed); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
		return removeErr
	}
	return nil
}

// acquireClaimLock tries to acquire the directory's segment claim lock, taking over stale
// locks when possible.
//
// Takes wait (bool) which enables bounded retries when another process holds the lock.
//
// Returns func() error which releases the lock, or nil when not acquired.
// Returns bool which reports whether the lock was acquired.
// Returns error which reports a lock failure or the cancellation cause, or nil on
// contention alone.
func (c *BinaryTypeCache) acquireClaimLock(ctx context.Context, wait bool) (func() error, bool, error) {
	lock := newDirectoryLock(c.sandbox, c.clock, typeStoreClaimLockName)
	for range claimLockAttempts {
		if ctx.Err() != nil {
			return nil, false, context.Cause(ctx)
		}
		release, acquired, err := lock.tryAcquire()
		if acquired {
			return release, true, nil
		}
		if err != nil || !wait {
			return nil, false, err
		}
		if waitErr := c.waitForClaimLockRetry(ctx); waitErr != nil {
			return nil, false, waitErr
		}
	}
	return nil, false, nil
}

// waitForClaimLockRetry waits between lock attempts unless ctx ends first.
//
// Returns error which is the cause of ctx when cancelled, or nil after the retry interval
// elapses.
func (c *BinaryTypeCache) waitForClaimLockRetry(ctx context.Context) error {
	timer := c.clock.NewTimer(claimLockRetryInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-timer.C():
		return nil
	}
}

// claimedSegmentWasRewritten compares a claimed segment's saved timestamp with the one
// previously loaded.
//
// Takes claimed (string) which is the claimed file's name.
// Takes loadedAt (time.Time) which is the loaded segment's save time.
//
// Returns bool which is true when the header is readable and the timestamps differ.
func (c *BinaryTypeCache) claimedSegmentWasRewritten(claimed string, loadedAt time.Time) bool {
	header, err := readTypeCacheHeader(c.sandbox, claimed, c.files.maxFileBytes)
	return err == nil && header.savedAtUnixNano != loadedAt.UnixNano()
}

// readStoreSegment validates a segment before making its packages available on demand.
//
// Package views and their strings borrow a private, immutable buffer. The header
// preserves the original save time even when retention updates the last-use time. The
// cache tries to remove invalid segments unless their format is unknown or they exceed
// the configured limits.
//
// Takes name (string) which is the segment's file name.
// Takes scratch (*wire.VerifyScratch) which supplies reusable verification storage, or
// nil.
//
// Returns inspector_domain.TypeStoreSegment which holds the opened segment.
// Returns error when the file cannot be read, opened or validated.
func (c *BinaryTypeCache) readStoreSegment(ctx context.Context, name string, scratch *wire.VerifyScratch) (inspector_domain.TypeStoreSegment, error) {
	data, _, err := c.sandbox.ReadFileLimit(name, c.maxFileBytes)
	if err != nil {
		return inspector_domain.TypeStoreSegment{}, fmt.Errorf("reading type store segment %s: %w", name, err)
	}
	entry, packages, savedAtUnixNano, err := c.files.openSegment(data, scratch)
	if err != nil {
		return inspector_domain.TypeStoreSegment{}, c.discardEntry(name, err)
	}
	c.retention.touchAndLog(ctx, name)
	return inspector_domain.TypeStoreSegment{Entry: entry, Packages: packages, SavedAt: time.Unix(0, savedAtUnixNano), Name: name}, nil
}

// typeStoreSegmentFileName identifies a segment by store key, package paths and any
// module package memo keys.
//
// Takes storeKey (string) which identifies the store.
// Takes entry (inspector_dto.TypeCacheEntry) which is the segment.
//
// Returns string which is the file name.
func typeStoreSegmentFileName(storeKey string, entry inspector_dto.TypeCacheEntry) string {
	var paths []string
	if entry.TypeData != nil {
		paths = slices.Sorted(maps.Keys(entry.TypeData.Packages))
	}
	hasher := xxhash.New()
	for _, path := range paths {
		_, _ = hasher.WriteString(path + "\x1f" + entry.ModulePackageKeys[path] + "\x1e")
	}
	return typeStoreFilePrefix + storeKey + storeKeySeparator + hex.EncodeToString(hasher.Sum(nil)) + typeCacheFileSuffix
}

// validateStoreSegmentName checks that a name is a segment's file name inside the cache
// directory.
//
// Takes name (string) which is the name to check.
//
// Returns error when the name does not start with the segment prefix or holds a path
// separator.
func validateStoreSegmentName(name string) error {
	if !strings.HasPrefix(name, typeStoreFilePrefix) || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("%q is not a type store segment", name)
	}
	return nil
}

// validateStoreKey checks that a store key is safe to use in a file name.
//
// Takes storeKey (string) which is the key to check.
//
// Returns error when the key is empty, too long or not hexadecimal.
func validateStoreKey(storeKey string) error {
	if storeKey == "" || len(storeKey) > maxStoreKeyFileNameLength {
		return errInvalidStoreKey
	}
	if _, err := hex.DecodeString(storeKey); err != nil {
		return errInvalidStoreKey
	}
	return nil
}
