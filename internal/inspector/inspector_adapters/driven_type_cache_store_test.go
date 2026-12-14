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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	storeTestKey = "0123456789abcdef"
)

func storeTestEntry(paths ...string) inspector_dto.TypeCacheEntry {
	packages := make(map[string]*inspector_dto.Package, len(paths))
	for _, path := range paths {
		packages[path] = &inspector_dto.Package{
			Path:        path,
			Name:        filepath.Base(path),
			FileImports: map[string]map[string]string{},
			NamedTypes:  map[string]*inspector_dto.Type{},
			Funcs:       map[string]*inspector_dto.Function{},
		}
	}
	return inspector_dto.TypeCacheEntry{
		TypeData:       &inspector_dto.TypeData{Packages: packages, FileToPackage: map[string]string{}},
		ModuleRoot:     "/project",
		EncoderVersion: 2,
	}
}

func newStoreTestCache(t *testing.T) (*BinaryTypeCache, string) {
	t.Helper()
	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	return NewBinaryTypeCache(sandbox), directory
}

func saveTestSegment(t *testing.T, provider inspector_domain.TypeStoreProvider, storeKey string, entry inspector_dto.TypeCacheEntry) string {
	t.Helper()
	name, err := provider.SaveStoreSegment(t.Context(), storeKey, entry)
	require.NoError(t, err)
	return name
}

func TestBinaryTypeCacheStoreSegmentsAreOrderedByTheirRecordedSaveTime(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	saveClock := clock.NewMockClock(time.Unix(1_000, 0))
	cache := NewBinaryTypeCache(sandbox, withBinaryTypeCacheClock(saveClock))
	older := storeTestEntry("example.com/app")
	older.ModulePackageKeys = map[string]string{"example.com/app": "older"}
	newer := storeTestEntry("example.com/app")
	newer.ModulePackageKeys = map[string]string{"example.com/app": "newer"}

	olderName := saveTestSegment(t, cache, storeTestKey, older)
	saveClock.Advance(time.Second)
	newerName := saveTestSegment(t, cache, storeTestKey, newer)
	require.NoError(t, os.Chtimes(filepath.Join(directory, olderName), time.Now(), time.Now().Add(time.Hour)))
	require.NoError(t, os.Chtimes(filepath.Join(directory, newerName), time.Now(), time.Now().Add(-time.Hour)))

	segments, err := cache.LoadStoreSegments(t.Context(), storeTestKey)
	require.NoError(t, err)
	savedAt := map[string]time.Time{}
	for _, segment := range segments {
		savedAt[segment.Entry.ModulePackageKeys["example.com/app"]] = segment.SavedAt
	}
	assert.Equal(t, time.Unix(1_000, 0), savedAt["older"])
	assert.Equal(t, time.Unix(1_001, 0), savedAt["newer"], "file times moved by use never reorder saves")
}

func TestBinaryTypeCacheSaveTimesNeverRepeat(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	cache := NewBinaryTypeCache(sandbox, withBinaryTypeCacheClock(clock.NewMockClock(time.Unix(1_000, 0))))

	first := cache.nextSavedAt()
	second := cache.nextSavedAt()

	assert.Equal(t, time.Unix(1_000, 0).UnixNano(), first)
	assert.Equal(t, first+1, second, "a clock that has not moved still orders two saves")
}

func TestBinaryTypeCacheStoreSegmentsRoundTrip(t *testing.T) {
	t.Parallel()
	cache, _ := newStoreTestCache(t)
	ctx := t.Context()

	saveTestSegment(t, cache, storeTestKey, storeTestEntry("fmt", "strings"))
	saveTestSegment(t, cache, storeTestKey, storeTestEntry("encoding/csv"))
	saveTestSegment(t, cache, "fedcba9876543210", storeTestEntry("os"))

	segments, err := cache.LoadStoreSegments(ctx, storeTestKey)
	require.NoError(t, err)
	require.Len(t, segments, 2)
	loaded := map[string]bool{}
	for _, segment := range segments {
		assert.Equal(t, storeTestKey, segment.Entry.StoreKey)
		assert.Equal(t, "/project", segment.Entry.ModuleRoot)
		assert.Equal(t, 2, segment.Entry.EncoderVersion)
		assert.Nil(t, segment.Entry.TypeData)
		for _, encoded := range segment.Packages {
			loaded[encoded.Path()] = true
		}
	}
	assert.Equal(t, map[string]bool{"fmt": true, "strings": true, "encoding/csv": true}, loaded)

	require.NoError(t, cache.InvalidateStoreSegment(ctx, segments[0].Name))
	remaining, err := cache.LoadStoreSegments(ctx, storeTestKey)
	require.NoError(t, err)
	assert.Len(t, remaining, 1)
}

func TestBinaryTypeCacheStoreRejectsUnsafeKeysAndNames(t *testing.T) {
	t.Parallel()
	cache, _ := newStoreTestCache(t)
	ctx := t.Context()

	for _, key := range []string{"", "../escape", "not-hex!", strings.Repeat("a", maxStoreKeyFileNameLength+1)} {
		_, err := cache.SaveStoreSegment(ctx, key, storeTestEntry("fmt"))
		require.ErrorIs(t, err, errInvalidStoreKey, key)
		_, err = cache.LoadStoreSegments(ctx, key)
		require.ErrorIs(t, err, errInvalidStoreKey, key)
	}
	require.Error(t, cache.InvalidateStoreSegment(ctx, "typedata-x.bin"))
	require.Error(t, cache.InvalidateStoreSegment(ctx, typeStoreFilePrefix+"a/../../x"))
}

func TestBinaryTypeCacheStoreDiscardsCorruptSegments(t *testing.T) {
	t.Parallel()
	cache, directory := newStoreTestCache(t)
	ctx := t.Context()
	saveTestSegment(t, cache, storeTestKey, storeTestEntry("fmt"))
	corrupt := filepath.Join(directory, typeStoreFilePrefix+storeTestKey+"-corrupt"+typeCacheFileSuffix)
	require.NoError(t, os.WriteFile(corrupt, []byte("PKTYPES6 not a segment"), 0o644))

	segments, err := cache.LoadStoreSegments(ctx, storeTestKey)
	require.NoError(t, err)
	assert.Len(t, segments, 1)
	_, statErr := os.Stat(corrupt)
	assert.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestLayeredEntryHeaderRoundTrip(t *testing.T) {
	t.Parallel()
	cache, _ := newStoreTestCache(t)
	ctx := t.Context()
	entry := storeTestEntry("example.com/app")
	entry.StoreKey = storeTestKey
	entry.ExternalPackages = []string{"fmt", "strings"}
	entry.ModulePackageKeys = map[string]string{"example.com/app": "abc", "example.com/lib": "def"}
	entry.ReplaceDirectories = []string{"/lib", "/lib/inner"}
	entry.ReplaceDirectoriesRecorded = true

	require.NoError(t, cache.SaveTypeData(ctx, "layered", entry))
	loaded, err := cache.GetTypeData(ctx, "layered")
	require.NoError(t, err)
	assert.Equal(t, storeTestKey, loaded.StoreKey)
	assert.Equal(t, []string{"fmt", "strings"}, loaded.ExternalPackages)
	assert.Equal(t, map[string]string{"example.com/app": "abc", "example.com/lib": "def"}, loaded.ModulePackageKeys)
	assert.Equal(t, "/project", loaded.ModuleRoot)
	assert.Equal(t, []string{"/lib", "/lib/inner"}, loaded.ReplaceDirectories)
	assert.True(t, loaded.ReplaceDirectoriesRecorded)
	assert.Contains(t, loaded.TypeData.Packages, "example.com/app")
}

func TestRetentionPrunesStoreSegmentsByLastUseOnly(t *testing.T) {
	t.Parallel()
	base := time.Unix(1_700_000_000, 0)
	files := []typeCacheFile{
		{modified: base.Add(4 * time.Minute), name: "typedata-a.bin", moduleRoot: "/m", size: 10},
		{modified: base.Add(3 * time.Minute), name: "typedata-b.bin", moduleRoot: "/m", size: 10},
		{modified: base.Add(2 * time.Minute), name: "typestore-k-1.bin", moduleRoot: "/m", size: 10, storeSegment: true},
		{modified: base.Add(1 * time.Minute), name: "typestore-k-2.bin", moduleRoot: "/m", size: 10, storeSegment: true},
	}

	assert.Equal(t, []string{"typedata-b.bin"}, selectTypeCacheFilesToRemove(files, TypeCacheRetentionPolicy{MaxEntriesPerModule: 1, MaxTotalBytes: 0}))
	assert.Equal(t, []string{"typedata-b.bin", "typestore-k-2.bin"}, selectTypeCacheFilesToRemove(files, TypeCacheRetentionPolicy{MaxEntriesPerModule: 1, MaxTotalBytes: 20}))
}

func TestInMemoryStoreSegments(t *testing.T) {
	t.Parallel()
	provider := NewInMemoryProvider(nil)
	ctx := t.Context()
	saveTestSegment(t, provider, storeTestKey, storeTestEntry("fmt"))
	saveTestSegment(t, provider, "other", storeTestEntry("os"))

	segments, err := provider.LoadStoreSegments(ctx, storeTestKey)
	require.NoError(t, err)
	require.Len(t, segments, 1)
	assert.Equal(t, storeTestKey, segments[0].Entry.StoreKey)
	assert.Contains(t, segments[0].Entry.TypeData.Packages, "fmt")

	require.NoError(t, provider.InvalidateStoreSegment(ctx, segments[0].Name))
	require.NoError(t, provider.ClearCache(ctx))
	segments, err = provider.LoadStoreSegments(ctx, "other")
	require.NoError(t, err)
	assert.Empty(t, segments)
}

func TestModuleSegmentsOfOnePackageKeepEveryEncoding(t *testing.T) {
	t.Parallel()
	cache, _ := newStoreTestCache(t)
	ctx := t.Context()
	first := storeTestEntry("example.com/app")
	first.ModulePackageKeys = map[string]string{"example.com/app": "aaaa"}
	second := storeTestEntry("example.com/app")
	second.ModulePackageKeys = map[string]string{"example.com/app": "bbbb"}

	saveTestSegment(t, cache, storeTestKey, first)
	saveTestSegment(t, cache, storeTestKey, second)

	segments, err := cache.LoadStoreSegments(ctx, storeTestKey)
	require.NoError(t, err)
	keys := map[string]bool{}
	for _, segment := range segments {
		keys[segment.Entry.ModulePackageKeys["example.com/app"]] = true
	}
	assert.Equal(t, map[string]bool{"aaaa": true, "bbbb": true}, keys)
}

func TestBinaryTypeCacheStoreRemovesASupersededSegmentOnlyWhileItIsTheOneLoaded(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		wantSavedAt time.Time
		meanwhile   func(t *testing.T, cache *BinaryTypeCache, saveClock *clock.MockClock, entry inspector_dto.TypeCacheEntry)
		name        string
		wantKept    bool
	}{
		{
			name:      "unchanged since it was loaded",
			meanwhile: func(*testing.T, *BinaryTypeCache, *clock.MockClock, inspector_dto.TypeCacheEntry) {},
			wantKept:  false,
		},
		{
			name: "saved again by another process",
			meanwhile: func(t *testing.T, cache *BinaryTypeCache, saveClock *clock.MockClock, entry inspector_dto.TypeCacheEntry) {
				saveClock.Advance(time.Minute)
				saveTestSegment(t, cache, storeTestKey, entry)
			},
			wantSavedAt: time.Unix(1_060, 0),
			wantKept:    true,
		},
		{
			name: "already removed",
			meanwhile: func(t *testing.T, cache *BinaryTypeCache, _ *clock.MockClock, entry inspector_dto.TypeCacheEntry) {
				require.NoError(t, cache.InvalidateStoreSegment(t.Context(), typeStoreSegmentFileName(storeTestKey, entry)))
			},
			wantKept: false,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			directory := t.TempDir()
			sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
			require.NoError(t, err)
			saveClock := clock.NewMockClock(time.Unix(1_000, 0))
			cache := NewBinaryTypeCache(sandbox, withBinaryTypeCacheClock(saveClock))
			entry := storeTestEntry("example.com/app")
			entry.ModulePackageKeys = map[string]string{"example.com/app": "aaaa"}
			saveTestSegment(t, cache, storeTestKey, entry)
			loaded, err := cache.LoadStoreSegments(t.Context(), storeTestKey)
			require.NoError(t, err)
			require.Len(t, loaded, 1)

			testCase.meanwhile(t, cache, saveClock, entry)
			require.NoError(t, cache.RemoveSupersededStoreSegment(t.Context(), loaded[0]))

			remaining, err := cache.LoadStoreSegments(t.Context(), storeTestKey)
			require.NoError(t, err)
			files, err := os.ReadDir(directory)
			require.NoError(t, err)
			for _, file := range files {
				assert.NotContains(t, file.Name(), ".superseded-", "no claimed file is left behind")
			}
			if !testCase.wantKept {
				assert.Empty(t, remaining)
				return
			}
			require.Len(t, remaining, 1)
			assert.Equal(t, loaded[0].Name, remaining[0].Name)
			assert.Equal(t, testCase.wantSavedAt, remaining[0].SavedAt)
		})
	}
}

func TestBinaryTypeCacheStoreLoadsOneSegmentByName(t *testing.T) {
	t.Parallel()
	cache, _ := newStoreTestCache(t)
	ctx := t.Context()
	entry := storeTestEntry("example.com/app")
	entry.ModulePackageKeys = map[string]string{"example.com/app": "aaaa"}
	name := saveTestSegment(t, cache, storeTestKey, entry)
	saveTestSegment(t, cache, storeTestKey, storeTestEntry("fmt"))

	segment, err := cache.LoadStoreSegment(ctx, name)
	require.NoError(t, err)

	assert.Equal(t, name, segment.Name)
	assert.Equal(t, map[string]string{"example.com/app": "aaaa"}, segment.Entry.ModulePackageKeys)
	assert.Nil(t, segment.Entry.TypeData, "a segment's packages are served lazily")
	require.Len(t, segment.Packages, 1)
	assert.Equal(t, "example.com/app", segment.Packages[0].Path())
	for _, unsafe := range []string{"typedata-x.bin", typeStoreFilePrefix + "a/../../x"} {
		_, err := cache.LoadStoreSegment(ctx, unsafe)
		require.Error(t, err, unsafe)
		require.Error(t, cache.RemoveSupersededStoreSegment(ctx, inspector_domain.TypeStoreSegment{Name: unsafe}), unsafe)
	}
}

func TestBinaryTypeCacheStoreLoadResolvesClaimsAnInterruptedRemovalLeft(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		wantSavedAt   time.Time
		name          string
		segmentExists bool
	}{
		{name: "a claim whose segment name is free is restored", segmentExists: false, wantSavedAt: time.Unix(1_000, 0)},
		{name: "a claim whose segment was saved again is deleted", segmentExists: true, wantSavedAt: time.Unix(1_060, 0)},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			directory := t.TempDir()
			sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
			require.NoError(t, err)
			saveClock := clock.NewMockClock(time.Unix(1_000, 0))
			cache := NewBinaryTypeCache(sandbox, withBinaryTypeCacheClock(saveClock))
			entry := storeTestEntry("example.com/app")
			entry.ModulePackageKeys = map[string]string{"example.com/app": "aaaa"}
			name := saveTestSegment(t, cache, storeTestKey, entry)
			claimed := "." + name + claimMarker + "0123456789abcdef"
			require.NoError(t, os.Rename(filepath.Join(directory, name), filepath.Join(directory, claimed)))
			otherStoreClaim := "." + typeStoreFilePrefix + "fedcba9876543210-x.bin" + claimMarker + "00"
			require.NoError(t, os.WriteFile(filepath.Join(directory, otherStoreClaim), []byte("claim"), 0o644))
			if testCase.segmentExists {
				saveClock.Advance(time.Minute)
				saveTestSegment(t, cache, storeTestKey, entry)
			}

			segments, err := cache.LoadStoreSegments(t.Context(), storeTestKey)
			require.NoError(t, err)

			require.Len(t, segments, 1)
			assert.Equal(t, name, segments[0].Name)
			assert.Equal(t, testCase.wantSavedAt, segments[0].SavedAt)
			_, err = os.Stat(filepath.Join(directory, claimed))
			require.ErrorIs(t, err, os.ErrNotExist, "the claim is resolved")
			_, err = os.Stat(filepath.Join(directory, otherStoreClaim))
			require.NoError(t, err, "another store's claim is left to that store's next load")
		})
	}
}

func TestBinaryTypeCacheStoreLoadStopsWhenTheContextEnds(t *testing.T) {
	t.Parallel()
	cache, _ := newStoreTestCache(t)
	saveTestSegment(t, cache, storeTestKey, storeTestEntry("fmt"))
	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("build superseded")
	cancel(cause)

	segments, err := cache.LoadStoreSegments(ctx, storeTestKey)

	require.ErrorIs(t, err, cause)
	assert.Nil(t, segments)
}

func TestBinaryTypeCacheStoreLoadSkipsInFlightClaimsWhileLockIsFresh(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	saveClock := clock.NewMockClock(time.Unix(1_000, 0))
	cache := NewBinaryTypeCache(sandbox, withBinaryTypeCacheClock(saveClock))
	entry := storeTestEntry("example.com/app")
	entry.ModulePackageKeys = map[string]string{"example.com/app": "aaaa"}
	name := saveTestSegment(t, cache, storeTestKey, entry)

	claimed := "." + name + claimMarker + "0123456789abcdef"
	require.NoError(t, os.Rename(filepath.Join(directory, name), filepath.Join(directory, claimed)))

	lockPath := filepath.Join(directory, typeStoreClaimLockName)
	require.NoError(t, os.WriteFile(lockPath, []byte("0123456789abcdef0123456789abcdef"), defaultFilePerm))
	require.NoError(t, os.Chtimes(lockPath, saveClock.Now(), saveClock.Now()))

	segments, err := cache.LoadStoreSegments(t.Context(), storeTestKey)
	require.NoError(t, err)
	assert.Empty(t, segments, "in-flight claim must not be stolen while claim lock is fresh")
	_, statErr := os.Stat(filepath.Join(directory, claimed))
	require.NoError(t, statErr, "in-flight claim file stays intact")

	saveClock.Advance(typeCacheLockStaleAfter + time.Second)
	segments, err = cache.LoadStoreSegments(t.Context(), storeTestKey)
	require.NoError(t, err)
	require.Len(t, segments, 1)
	assert.Equal(t, name, segments[0].Name)
	_, statErr = os.Stat(filepath.Join(directory, claimed))
	assert.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestBinaryTypeCacheStoreRestoreNeverClobbersNewerSegment(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	saveClock := clock.NewMockClock(time.Unix(1_000, 0))
	cache := NewBinaryTypeCache(sandbox, withBinaryTypeCacheClock(saveClock))
	entry := storeTestEntry("example.com/app")
	entry.ModulePackageKeys = map[string]string{"example.com/app": "aaaa"}

	name := saveTestSegment(t, cache, storeTestKey, entry)
	claimed := "." + name + claimMarker + "0123456789abcdef"
	require.NoError(t, os.Rename(filepath.Join(directory, name), filepath.Join(directory, claimed)))

	saveClock.Advance(time.Minute)
	saveTestSegment(t, cache, storeTestKey, entry)

	require.NoError(t, cache.restoreClaimedSegment(claimed, name))

	segment, err := cache.LoadStoreSegment(t.Context(), name)
	require.NoError(t, err)
	assert.Equal(t, time.Unix(1_060, 0), segment.SavedAt, "newer segment must not be overwritten by restore")
	_, statErr := os.Stat(filepath.Join(directory, claimed))
	assert.ErrorIs(t, statErr, os.ErrNotExist, "obsolete claim must be removed")
}
