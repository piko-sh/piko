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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

func cacheFilesIn(t *testing.T, directory string) map[string]int64 {
	t.Helper()
	entries, err := os.ReadDir(directory)
	require.NoError(t, err)
	files := make(map[string]int64)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), typeCacheFilePrefix) {
			continue
		}
		info, err := entry.Info()
		require.NoError(t, err)
		files[entry.Name()] = info.Size()
	}
	return files
}

func totalSize(files map[string]int64) int64 {
	var total int64
	for _, size := range files {
		total += size
	}
	return total
}

func saveAged(t *testing.T, cache *FlatBufferCache, directory, key, moduleRoot string, age time.Duration) {
	t.Helper()
	entry := inspector_dto.TypeCacheEntry{TypeData: testTypeData(), ModuleRoot: moduleRoot, EncoderVersion: 1}
	require.NoError(t, cache.SaveTypeData(t.Context(), key, entry))
	stamp := time.Now().Add(-age)
	require.NoError(t, os.Chtimes(filepath.Join(directory, flatBufferCacheFileName(key)), stamp, stamp))
}

func newDirectoryCache(t *testing.T, opts ...FlatBufferCacheOption) (*FlatBufferCache, string) {
	t.Helper()
	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	return NewFlatBufferCache(sandbox, opts...), directory
}

func TestSelectTypeCacheFilesToRemove(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	file := func(name, moduleRoot string, minutes int, size int64) typeCacheFile {
		return typeCacheFile{modified: base.Add(time.Duration(minutes) * time.Minute), name: name, moduleRoot: moduleRoot, size: size}
	}

	testCases := []struct {
		name     string
		files    []typeCacheFile
		policy   TypeCacheRetentionPolicy
		expected []string
	}{
		{
			name:     "within budget keeps everything",
			files:    []typeCacheFile{file("a", "/m", 1, 10), file("b", "/m", 2, 10)},
			policy:   TypeCacheRetentionPolicy{MaxEntriesPerModule: 2, MaxTotalBytes: 100},
			expected: nil,
		},
		{
			name:     "count bound removes the oldest of each module",
			files:    []typeCacheFile{file("a1", "/a", 1, 1), file("a2", "/a", 2, 1), file("a3", "/a", 3, 1), file("b1", "/b", 0, 1), file("b2", "/b", 4, 1)},
			policy:   TypeCacheRetentionPolicy{MaxEntriesPerModule: 2, MaxTotalBytes: 100},
			expected: []string{"a1"},
		},
		{
			name:     "byte bound removes the least recently used first",
			files:    []typeCacheFile{file("old", "/a", 1, 40), file("mid", "/b", 2, 40), file("new", "/a", 3, 40)},
			policy:   TypeCacheRetentionPolicy{MaxEntriesPerModule: 16, MaxTotalBytes: 90},
			expected: []string{"old"},
		},
		{
			name:     "an entry larger than the budget is removed with the rest",
			files:    []typeCacheFile{file("huge", "/a", 3, 500), file("small", "/a", 1, 10)},
			policy:   TypeCacheRetentionPolicy{MaxEntriesPerModule: 16, MaxTotalBytes: 100},
			expected: []string{"small", "huge"},
		},
		{
			name:     "entries without a readable module root share one group",
			files:    []typeCacheFile{file("x", "", 1, 1), file("y", "", 2, 1)},
			policy:   TypeCacheRetentionPolicy{MaxEntriesPerModule: 1, MaxTotalBytes: 100},
			expected: []string{"x"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.expected, selectTypeCacheFilesToRemove(testCase.files, testCase.policy))
		})
	}
}

func TestTypeCacheStaysWithinBudgetAfterTwentySaves(t *testing.T) {
	t.Parallel()

	cache, directory := newDirectoryCache(t)
	for index := range 20 {
		saveAged(t, cache, directory, fmt.Sprintf("edit-%02d", index), "/project", time.Duration(20-index)*time.Minute)
	}

	files := cacheFilesIn(t, directory)
	assert.Len(t, files, defaultTypeCacheEntriesPerModule)
	for index := range 4 {
		assert.NotContains(t, files, flatBufferCacheFileName(fmt.Sprintf("edit-%02d", index)))
	}
	for index := 4; index < 20; index++ {
		assert.Contains(t, files, flatBufferCacheFileName(fmt.Sprintf("edit-%02d", index)))
	}
}

func TestTypeCacheKeepsTheNewestEntriesWithinTheByteBudget(t *testing.T) {
	t.Parallel()

	probe, probeDirectory := newDirectoryCache(t)
	saveAged(t, probe, probeDirectory, "probe", "/project", 0)
	entrySize := totalSize(cacheFilesIn(t, probeDirectory))
	require.Positive(t, entrySize)

	budget := 5*entrySize + entrySize/2
	cache, directory := newDirectoryCache(t, WithFlatBufferCacheRetention(TypeCacheRetentionPolicy{MaxEntriesPerModule: 16, MaxTotalBytes: budget}))
	for index := range 20 {
		moduleRoot := "/project-a"
		if index%2 == 1 {
			moduleRoot = "/project-b"
		}
		saveAged(t, cache, directory, fmt.Sprintf("edit-%02d", index), moduleRoot, time.Duration(20-index)*time.Minute)
	}

	files := cacheFilesIn(t, directory)
	assert.LessOrEqual(t, totalSize(files), budget)
	assert.Len(t, files, 5)
	for index := 15; index < 20; index++ {
		assert.Contains(t, files, flatBufferCacheFileName(fmt.Sprintf("edit-%02d", index)))
	}
}

func TestTypeCacheReadMarksAnEntryAsRecentlyUsed(t *testing.T) {
	t.Parallel()

	cache, directory := newDirectoryCache(t, WithFlatBufferCacheRetention(TypeCacheRetentionPolicy{MaxEntriesPerModule: 2, MaxTotalBytes: defaultTypeCacheMaxBytes}))
	saveAged(t, cache, directory, "oldest", "/project", 3*time.Minute)
	saveAged(t, cache, directory, "middle", "/project", 2*time.Minute)

	_, err := cache.GetTypeData(t.Context(), "oldest")
	require.NoError(t, err)
	saveAged(t, cache, directory, "newest", "/project", time.Minute)

	files := cacheFilesIn(t, directory)
	assert.Contains(t, files, flatBufferCacheFileName("oldest"))
	assert.NotContains(t, files, flatBufferCacheFileName("middle"))
}

func TestTypeCachePruneSkipsWhileAnotherProcessHoldsTheLock(t *testing.T) {
	t.Parallel()

	cache, directory := newDirectoryCache(t, WithFlatBufferCacheRetention(TypeCacheRetentionPolicy{MaxEntriesPerModule: 1, MaxTotalBytes: defaultTypeCacheMaxBytes}))
	saveAged(t, cache, directory, "first", "/project", 2*time.Minute)
	require.NoError(t, os.WriteFile(filepath.Join(directory, typeCacheLockName), nil, 0o644))

	saveAged(t, cache, directory, "second", "/project", time.Minute)
	assert.Len(t, cacheFilesIn(t, directory), 2)

	stale := time.Now().Add(-2 * typeCacheLockStaleAfter)
	require.NoError(t, os.Chtimes(filepath.Join(directory, typeCacheLockName), stale, stale))
	removed, err := cache.retention.prune()
	require.NoError(t, err)
	assert.Equal(t, 1, removed)
	assert.Contains(t, cacheFilesIn(t, directory), flatBufferCacheFileName("second"))
	_, statErr := os.Stat(filepath.Join(directory, typeCacheLockName))
	assert.True(t, os.IsNotExist(statErr))
}

func TestTypeCacheLockReleaseLeavesALockAnotherProcessTookOver(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	retention := newTypeCacheRetention(sandbox, flatBufferCacheSuffix, readTypeCacheHeaderModuleRoot, DefaultTypeCacheRetentionPolicy(), clock.RealClock())
	release, acquired, err := retention.acquireLock()
	require.NoError(t, err)
	require.True(t, acquired)

	lockPath := filepath.Join(directory, typeCacheLockName)
	require.NoError(t, os.WriteFile(lockPath, []byte("another holder"), 0o644))
	release()

	held, err := os.ReadFile(lockPath)
	require.NoError(t, err)
	assert.Equal(t, "another holder", string(held))

	require.NoError(t, os.Remove(lockPath))
	release, acquired, err = retention.acquireLock()
	require.NoError(t, err)
	require.True(t, acquired)
	release()
	_, statErr := os.Stat(lockPath)
	assert.True(t, os.IsNotExist(statErr), "a holder removes its own lock")
}

func TestTypeCacheLockStalenessFollowsTheInjectedClock(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	pruneClock := clock.NewMockClock(time.Now())
	retention := newTypeCacheRetention(sandbox, flatBufferCacheSuffix, readTypeCacheHeaderModuleRoot, DefaultTypeCacheRetentionPolicy(), pruneClock)
	require.NoError(t, os.WriteFile(filepath.Join(directory, typeCacheLockName), nil, 0o644))

	assert.False(t, retention.lockIsStale())
	pruneClock.Advance(2 * typeCacheLockStaleAfter)
	assert.True(t, retention.lockIsStale())
}

func TestTypeCacheStartUpPrunesAnOversizedDirectory(t *testing.T) {
	t.Parallel()

	writer, directory := newDirectoryCache(t, WithFlatBufferCacheRetention(TypeCacheRetentionPolicy{MaxEntriesPerModule: 100, MaxTotalBytes: defaultTypeCacheMaxBytes}))
	for index := range 5 {
		saveAged(t, writer, directory, fmt.Sprintf("edit-%d", index), "/project", time.Duration(5-index)*time.Minute)
	}
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	reader := NewFlatBufferCache(sandbox, WithFlatBufferCacheRetention(TypeCacheRetentionPolicy{MaxEntriesPerModule: 2, MaxTotalBytes: defaultTypeCacheMaxBytes}))

	_, _ = reader.GetTypeData(t.Context(), "missing")

	assert.Len(t, cacheFilesIn(t, directory), 2)
}

func TestTypeCacheConcurrentSaveAndReadAcrossProcessesIsSafe(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	policy := TypeCacheRetentionPolicy{MaxEntriesPerModule: 3, MaxTotalBytes: defaultTypeCacheMaxBytes}
	caches := make([]*FlatBufferCache, 2)
	for index := range caches {
		sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
		require.NoError(t, err)
		caches[index] = NewFlatBufferCache(sandbox, WithFlatBufferCacheRetention(policy))
	}
	expected := testTypeData()

	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for processIndex, cache := range caches {
		wg.Go(func() {
			for round := range 12 {
				key := fmt.Sprintf("key-%d", round%5)
				entry := inspector_dto.TypeCacheEntry{TypeData: testTypeData(), ModuleRoot: fmt.Sprintf("/module-%d", round%2), EncoderVersion: 1}
				if err := cache.SaveTypeData(t.Context(), key, entry); err != nil {
					errs <- fmt.Errorf("process %d save: %w", processIndex, err)
					return
				}
				loaded, err := cache.GetTypeData(t.Context(), fmt.Sprintf("key-%d", (round+1)%5))
				if err != nil {
					continue
				}
				if len(loaded.TypeData.Packages) != len(expected.Packages) || loaded.EncoderVersion != 1 {
					errs <- fmt.Errorf("process %d read a partial entry", processIndex)
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	assert.LessOrEqual(t, len(cacheFilesIn(t, directory)), 2*policy.MaxEntriesPerModule)
}

func TestTypeCacheHeaderModuleRootIsReadWithoutTheTypeData(t *testing.T) {
	t.Parallel()

	cache, directory := newDirectoryCache(t)
	saveAged(t, cache, directory, "key", "/workspace/module", 0)

	moduleRoot, err := readTypeCacheHeaderModuleRoot(cache.sandbox, flatBufferCacheFileName("key"))
	require.NoError(t, err)
	assert.Equal(t, "/workspace/module", moduleRoot)

	jsonDirectory := t.TempDir()
	jsonSandbox, err := safedisk.NewNoOpSandbox(jsonDirectory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	jsonCache := NewJSONCache(jsonSandbox)
	require.NoError(t, jsonCache.SaveTypeData(t.Context(), "key", inspector_dto.TypeCacheEntry{TypeData: testTypeData(), ModuleRoot: "/workspace/json", EncoderVersion: 1}))
	jsonModuleRoot, err := readJSONCacheModuleRoot(jsonSandbox, jsonCacheFileName("key"))
	require.NoError(t, err)
	assert.Equal(t, "/workspace/json", jsonModuleRoot)
}

func TestTypeCacheRetentionPruneIfDueWaitsForTheMinimumInterval(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	pruneClock := clock.NewMockClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	retention := newTypeCacheRetention(sandbox, flatBufferCacheSuffix, readTypeCacheHeaderModuleRoot, TypeCacheRetentionPolicy{MaxEntriesPerModule: 1, MaxTotalBytes: defaultTypeCacheMaxBytes, MinPruneInterval: time.Minute}, pruneClock)
	writer := NewFlatBufferCache(sandbox, WithFlatBufferCacheRetention(TypeCacheRetentionPolicy{MaxEntriesPerModule: 100, MaxTotalBytes: defaultTypeCacheMaxBytes}))
	saveAged(t, writer, directory, "first", "/project", 2*time.Hour)

	_, err = retention.pruneIfDue()
	require.NoError(t, err)
	saveAged(t, writer, directory, "second", "/project", time.Hour)
	saveAged(t, writer, directory, "third", "/project", 0)
	removed, err := retention.pruneIfDue()
	require.NoError(t, err)
	assert.Zero(t, removed, "a prune within the interval is skipped")
	assert.Len(t, cacheFilesIn(t, directory), 3)

	pruneClock.Advance(2 * time.Minute)
	removed, err = retention.pruneIfDue()
	require.NoError(t, err)
	assert.Equal(t, 2, removed)
	var nilRetention *typeCacheRetention
	removed, err = nilRetention.pruneIfDue()
	require.NoError(t, err)
	assert.Zero(t, removed)
}
