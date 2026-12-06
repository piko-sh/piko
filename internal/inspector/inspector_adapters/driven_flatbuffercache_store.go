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
)

var (
	_ inspector_domain.TypeStoreProvider = (*FlatBufferCache)(nil)

	// errInvalidStoreKey reports a store key that cannot be used in a file name.
	errInvalidStoreKey = errors.New("store key must be a non-empty hexadecimal string")
)

// LoadStoreSegments recovers interrupted removals before reading the store's segments. It
// skips corrupt segments after attempting to delete them and marks decoded segments as
// used.
//
// Takes storeKey (string) which identifies the store.
//
// Returns []inspector_domain.TypeStoreSegment which holds the decoded segments, not yet
// admitted.
// Returns error when the store key is invalid or the directory cannot be listed.
func (fc *FlatBufferCache) LoadStoreSegments(ctx context.Context, storeKey string) ([]inspector_domain.TypeStoreSegment, error) {
	if err := validateStoreKey(storeKey); err != nil {
		return nil, err
	}
	fc.pruneOnFirstUse(ctx)
	entries, err := fc.sandbox.ReadDir(".")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing type store segments: %w", err)
	}

	ctx, l := logger_domain.From(ctx, log)
	if fc.recoverClaimedSegments(ctx, entries, storeKey) {
		entries, err = fc.sandbox.ReadDir(".")
		if err != nil {
			return nil, fmt.Errorf("listing type store segments: %w", err)
		}
	}
	prefix := typeStoreFilePrefix + storeKey + storeKeySeparator
	segments := make([]inspector_domain.TypeStoreSegment, 0)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, flatBufferCacheSuffix) {
			continue
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("loading type store segments: %w", context.Cause(ctx))
		}
		segment, err := fc.readStoreSegment(ctx, name)
		if err != nil {
			l.Warn(ctx, "Discarded an unusable type store segment.", logger_domain.String("segment", name), logger_domain.Error(err))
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
// Returns error when the store key is invalid or the file cannot be written.
func (fc *FlatBufferCache) SaveStoreSegment(ctx context.Context, storeKey string, entry inspector_dto.TypeCacheEntry) (string, error) {
	if err := validateStoreKey(storeKey); err != nil {
		return "", err
	}
	if entry.TypeData == nil {
		return "", errors.New("type store segment has no type data")
	}
	if err := fc.sandbox.MkdirAll(".", defaultDirPerm); err != nil {
		return "", fmt.Errorf("failed to create cache directory: %w", err)
	}
	fc.pruneOnFirstUse(ctx)

	entry.StoreKey = storeKey
	name := typeStoreSegmentFileName(storeKey, entry)
	if err := fc.sandbox.WriteFileAtomic(name, encodeTypeCacheFile(entry, fc.nextSavedAt()), defaultFilePerm); err != nil {
		return "", fmt.Errorf("failed to write type store segment atomically: %w", err)
	}
	fc.pruneIfDueAndLog(ctx)
	return name, nil
}

// InvalidateStoreSegment removes a segment that failed admission.
//
// Takes name (string) which is the segment's file name.
//
// Returns error when the file exists but cannot be removed.
func (fc *FlatBufferCache) InvalidateStoreSegment(_ context.Context, name string) error {
	if err := validateStoreSegmentName(name); err != nil {
		return err
	}
	if err := fc.sandbox.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to remove type store segment %s: %w", name, err)
	}
	return nil
}

// LoadStoreSegment reads one persisted segment by name.
//
// Takes name (string) which is the segment's file name.
//
// Returns inspector_domain.TypeStoreSegment which holds the decoded segment, not yet
// admitted.
// Returns error when the name is not a segment's or the file cannot be read or decoded.
func (fc *FlatBufferCache) LoadStoreSegment(ctx context.Context, name string) (inspector_domain.TypeStoreSegment, error) {
	if err := validateStoreSegmentName(name); err != nil {
		return inspector_domain.TypeStoreSegment{}, err
	}
	return fc.readStoreSegment(ctx, name)
}

// RemoveSupersededStoreSegment removes the loaded version of a segment after compaction.
//
// It claims the file before checking its saved timestamp. A differing timestamp
// identifies a concurrent rewrite and the claimed file is restored.
//
// Takes segment (inspector_domain.TypeStoreSegment) which is the segment as it was
// loaded.
//
// Returns error when the name is not a segment's or the file cannot be renamed or
// removed. A segment that no longer exists is not an error.
func (fc *FlatBufferCache) RemoveSupersededStoreSegment(_ context.Context, segment inspector_domain.TypeStoreSegment) error {
	if err := validateStoreSegmentName(segment.Name); err != nil {
		return err
	}
	suffix := make([]byte, claimSuffixBytes)
	if _, err := rand.Read(suffix); err != nil {
		return fmt.Errorf("naming the claim on type store segment %s: %w", segment.Name, err)
	}
	claimed := "." + segment.Name + claimMarker + hex.EncodeToString(suffix)
	if err := fc.sandbox.Rename(segment.Name, claimed); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("claiming superseded type store segment %s: %w", segment.Name, err)
	}
	if fc.claimedSegmentWasRewritten(claimed, segment.SavedAt) {
		if err := fc.sandbox.Rename(claimed, segment.Name); err != nil {
			return fmt.Errorf("restoring rewritten type store segment %s: %w", segment.Name, err)
		}
		return nil
	}
	if err := fc.sandbox.Remove(claimed); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to remove superseded type store segment %s: %w", segment.Name, err)
	}
	return nil
}

// recoverClaimedSegments restores files left behind by interrupted segment removals. It
// discards a claim when a newer file already occupies the original name.
//
// Takes entries ([]fs.DirEntry) which lists the cache directory.
// Takes storeKey (string) which identifies the store.
//
// Returns bool which is true when any claim was found, so the directory is listed again.
func (fc *FlatBufferCache) recoverClaimedSegments(ctx context.Context, entries []fs.DirEntry, storeKey string) bool {
	_, l := logger_domain.From(ctx, log)
	prefix := "." + typeStoreFilePrefix + storeKey + storeKeySeparator
	found := false
	for _, entry := range entries {
		claimed := entry.Name()
		name, _, isClaim := strings.Cut(strings.TrimPrefix(claimed, "."), claimMarker)
		if entry.IsDir() || !strings.HasPrefix(claimed, prefix) || !isClaim {
			continue
		}
		found = true
		if _, err := fc.sandbox.Stat(name); errors.Is(err, fs.ErrNotExist) {
			if err := fc.sandbox.Rename(claimed, name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				l.Warn(ctx, "Failed to restore a claimed type store segment.", logger_domain.String("segment", name), logger_domain.Error(err))
			}
			continue
		}
		if err := fc.sandbox.Remove(claimed); err != nil && !errors.Is(err, fs.ErrNotExist) {
			l.Warn(ctx, "Failed to remove a claimed type store segment.", logger_domain.String("segment", name), logger_domain.Error(err))
		}
	}
	return found
}

// claimedSegmentWasRewritten compares a claimed segment's saved timestamp with the one
// previously loaded.
//
// Takes claimed (string) which is the claimed file's name.
// Takes loadedAt (time.Time) which is the loaded segment's save time.
//
// Returns bool which is true when the header is readable and the timestamps differ.
func (fc *FlatBufferCache) claimedSegmentWasRewritten(claimed string, loadedAt time.Time) bool {
	header, err := readTypeCacheHeader(fc.sandbox, claimed, fc.maxFileBytes)
	return err == nil && header.savedAtUnixNano != loadedAt.UnixNano()
}

// readStoreSegment decodes a segment and attempts to delete it if decoding fails. Its
// header records the save time independently of the last-use time used for retention.
//
// Takes name (string) which is the segment's file name.
//
// Returns inspector_domain.TypeStoreSegment which holds the decoded segment.
// Returns error when the file cannot be read or decoded.
func (fc *FlatBufferCache) readStoreSegment(ctx context.Context, name string) (inspector_domain.TypeStoreSegment, error) {
	data, _, err := fc.sandbox.ReadFileLimit(name, fc.maxFileBytes)
	if err != nil {
		return inspector_domain.TypeStoreSegment{}, fmt.Errorf("reading type store segment %s: %w", name, err)
	}
	entry, savedAtUnixNano, err := decodeTypeCacheFile(ctx, data)
	if err != nil {
		return inspector_domain.TypeStoreSegment{}, fc.discardEntry(name, err)
	}
	fc.retention.touch(name)
	return inspector_domain.TypeStoreSegment{Entry: entry, SavedAt: time.Unix(0, savedAtUnixNano), Name: name}, nil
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
	return typeStoreFilePrefix + storeKey + storeKeySeparator + hex.EncodeToString(hasher.Sum(nil)) + flatBufferCacheSuffix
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
