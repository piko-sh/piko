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

package boundedmemo

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type memoStep struct {
	wantErr error
	key     string
	value   string
	get     bool
}

func lengthOf(_ string, value string) int64 {
	return int64(len(value))
}

func TestMemo(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		options     []Option[string, string]
		steps       []memoStep
		wantPresent []string
		wantAbsent  []string
		wantStats   Stats
	}{
		{
			name:        "the least recently stored entry is evicted beyond the entry bound",
			options:     []Option[string, string]{WithMaxEntries[string, string](2)},
			steps:       []memoStep{{key: "a", value: "1"}, {key: "b", value: "2"}, {key: "c", value: "3"}},
			wantPresent: []string{"b", "c"},
			wantAbsent:  []string{"a"},
			wantStats:   Stats{Hits: 2, Misses: 1, Evictions: 1, Refused: 0, Bytes: 0, Entries: 2},
		},
		{
			name:        "a lookup keeps an entry from eviction",
			options:     []Option[string, string]{WithMaxEntries[string, string](2)},
			steps:       []memoStep{{key: "a", value: "1"}, {key: "b", value: "2"}, {key: "a", get: true}, {key: "c", value: "3"}},
			wantPresent: []string{"a", "c"},
			wantAbsent:  []string{"b"},
			wantStats:   Stats{Hits: 3, Misses: 1, Evictions: 1, Refused: 0, Bytes: 0, Entries: 2},
		},
		{
			name:        "replacing a value keeps one entry",
			options:     []Option[string, string]{WithMaxEntries[string, string](2)},
			steps:       []memoStep{{key: "a", value: "1"}, {key: "a", value: "2"}, {key: "b", value: "3"}},
			wantPresent: []string{"a", "b"},
			wantStats:   Stats{Hits: 2, Misses: 0, Evictions: 0, Refused: 0, Bytes: 0, Entries: 2},
		},
		{
			name:        "entries are evicted until the bytes fit",
			options:     []Option[string, string]{WithMaxBytes(int64(6), lengthOf)},
			steps:       []memoStep{{key: "a", value: "xxx"}, {key: "b", value: "yy"}, {key: "c", value: "zzzz"}},
			wantPresent: []string{"c", "b"},
			wantAbsent:  []string{"a"},
			wantStats:   Stats{Hits: 2, Misses: 1, Evictions: 1, Refused: 0, Bytes: 6, Entries: 2},
		},
		{
			name:        "a value larger than the byte bound is refused and drops the old value",
			options:     []Option[string, string]{WithMaxBytes(int64(4), lengthOf)},
			steps:       []memoStep{{key: "a", value: "xx"}, {key: "b", value: "yy"}, {key: "a", value: "zzzzz", wantErr: errEntryTooLarge}},
			wantPresent: []string{"b"},
			wantAbsent:  []string{"a"},
			wantStats:   Stats{Hits: 1, Misses: 1, Evictions: 0, Refused: 1, Bytes: 2, Entries: 1},
		},
		{
			name:        "both bounds apply together",
			options:     []Option[string, string]{WithMaxEntries[string, string](3), WithMaxBytes(int64(100), lengthOf)},
			steps:       []memoStep{{key: "a", value: "1"}, {key: "b", value: "2"}, {key: "c", value: "3"}, {key: "d", value: "4"}},
			wantPresent: []string{"b", "c", "d"},
			wantAbsent:  []string{"a"},
			wantStats:   Stats{Hits: 3, Misses: 1, Evictions: 1, Refused: 0, Bytes: 3, Entries: 3},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			memo := New(testCase.options...)
			for _, step := range testCase.steps {
				if step.get {
					_, _ = memo.Get(step.key)
					continue
				}
				err := memo.Put(step.key, step.value)
				if step.wantErr != nil {
					require.ErrorIs(t, err, step.wantErr)
					continue
				}
				require.NoError(t, err)
			}
			for _, key := range testCase.wantPresent {
				_, ok := memo.Get(key)
				assert.True(t, ok, "%s is held", key)
			}
			for _, key := range testCase.wantAbsent {
				_, ok := memo.Get(key)
				assert.False(t, ok, "%s is not held", key)
			}
			assert.Equal(t, testCase.wantStats, memo.Stats())
		})
	}
}

func TestMemoGetReturnsTheStoredValue(t *testing.T) {
	t.Parallel()

	memo := New[string, int]()
	require.NoError(t, memo.Put("answer", 42))

	value, ok := memo.Get("answer")
	missing, missingOK := memo.Get("question")

	assert.True(t, ok)
	assert.Equal(t, 42, value)
	assert.False(t, missingOK)
	assert.Zero(t, missing)
}

func TestMemoRemove(t *testing.T) {
	t.Parallel()

	memo := New(WithMaxBytes(int64(10), lengthOf))
	require.NoError(t, memo.Put("a", "xyz"))
	memo.Remove("a")
	memo.Remove("never stored")

	_, ok := memo.Get("a")
	assert.False(t, ok)
	assert.Equal(t, Stats{Hits: 0, Misses: 1, Evictions: 0, Refused: 0, Bytes: 0, Entries: 0}, memo.Stats())
}

func TestMemoWithoutABoundUsesTheDefaultEntryBound(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		options []Option[int, int]
	}{
		{name: "no options", options: nil},
		{name: "a zero entry bound", options: []Option[int, int]{WithMaxEntries[int, int](0)}},
		{name: "a byte bound without a size function", options: []Option[int, int]{WithMaxBytes[int, int](10, nil)}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			memo := New(testCase.options...)
			for index := range defaultMaxEntries + 1 {
				require.NoError(t, memo.Put(index, index))
			}

			_, oldest := memo.Get(0)
			assert.False(t, oldest)
			assert.Equal(t, defaultMaxEntries, memo.Stats().Entries)
		})
	}
}

func TestMemoIsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()

	memo := New(WithMaxEntries[string, string](16), WithMaxBytes(int64(64), lengthOf))
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Go(func() {
			for index := range 200 {
				key := fmt.Sprintf("%d-%d", worker, index%20)
				_ = memo.Put(key, key)
				_, _ = memo.Get(key)
				if index%7 == 0 {
					memo.Remove(key)
				}
			}
		})
	}
	wg.Wait()

	stats := memo.Stats()
	assert.LessOrEqual(t, stats.Entries, 16)
	assert.LessOrEqual(t, stats.Bytes, int64(64))
}
