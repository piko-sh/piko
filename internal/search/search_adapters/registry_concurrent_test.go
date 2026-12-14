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

package search_adapters

import (
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
)

func TestRegisterSearchIndex_ConcurrentAccess(t *testing.T) {
	registryTestCleanup(t)

	var waitGroup sync.WaitGroup

	for i := range 50 {
		waitGroup.Go(func() {
			collectionName := fmt.Sprintf("collection-%d", i)
			mode := "fast"
			if i%2 == 0 {
				mode = "smart"
			}

			err := RegisterSearchIndex(collectionName, mode, buildTestPeriwinkleIndex(t))
			assert.NoError(t, err)
		})
	}

	waitGroup.Wait()

	result := ListSearchIndexes()
	assert.Len(t, result, 50)
}

func TestHasSearchIndex_ConcurrentReads(t *testing.T) {
	registryTestCleanup(t)

	require.NoError(t, RegisterSearchIndex("shared", "fast", buildTestPeriwinkleIndex(t)))

	var waitGroup sync.WaitGroup

	for range 50 {
		waitGroup.Go(func() {
			assert.True(t, HasSearchIndex("shared", "fast"))
			assert.False(t, HasSearchIndex("shared", "smart"))
			assert.False(t, HasSearchIndex("nonexistent", "fast"))
		})
	}

	waitGroup.Wait()
}

func TestGetSearchIndex_ConcurrentReads(t *testing.T) {
	registryTestCleanup(t)

	require.NoError(t, RegisterSearchIndex("concurrent", "fast", buildTestPeriwinkleIndex(t)))

	var waitGroup sync.WaitGroup

	for range 20 {
		waitGroup.Go(func() {
			reader, err := GetSearchIndex("concurrent", "fast")
			require.NoError(t, err)
			require.NotNil(t, reader)

			stats := reader.GetCorpusStats()
			assert.Equal(t, uint32(3), stats.TotalDocuments)
		})
	}

	waitGroup.Wait()
}

func TestListSearchIndexes_ConcurrentReads(t *testing.T) {
	registryTestCleanup(t)

	require.NoError(t, RegisterSearchIndex("alpha", "fast", buildTestPeriwinkleIndex(t)))
	require.NoError(t, RegisterSearchIndex("beta", "smart", buildSmartTestPeriwinkleIndex(t)))

	var waitGroup sync.WaitGroup

	for range 20 {
		waitGroup.Go(func() {
			result := ListSearchIndexes()
			assert.Len(t, result, 2)
		})
	}

	waitGroup.Wait()
}

func TestGetSearchIndex_RejectsInvalidData(t *testing.T) {
	registryTestCleanup(t)

	binaryData := []byte{0x04, 0x00, 0x00, 0x00, 0xFF, 0xFE}
	require.NoError(t, RegisterSearchIndex("binary", "fast", binaryData))

	_, err := GetSearchIndex("binary", "fast")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load search index")
}

func TestRegisterSearchIndex_EmptyCollectionName(t *testing.T) {
	registryTestCleanup(t)

	err := RegisterSearchIndex("", "fast", buildTestPeriwinkleIndex(t))
	require.NoError(t, err)

	assert.True(t, HasSearchIndex("", "fast"))
}

func TestGetSearchIndexMetadata_AllFields(t *testing.T) {
	registryTestCleanup(t)

	require.NoError(t, RegisterSearchIndex("meta-test", "fast", buildTestPeriwinkleIndex(t)))

	metadata, err := GetSearchIndexMetadata("meta-test", "fast")
	require.NoError(t, err)

	assert.Equal(t, "periwinkle", metadata["format"])
	assert.Equal(t, "docs", metadata["collection"])
	assert.Equal(t, "fast", metadata["mode"])
	assert.Equal(t, uint32(3), metadata["total_docs"])
	assert.Equal(t, uint32(4), metadata["vocab_size"])
	assert.InDelta(t, 15.5, metadata["avg_field_length"], 0.01)
}

func TestGetSearchIndexMetadata_SmartMode(t *testing.T) {
	registryTestCleanup(t)

	require.NoError(t, RegisterSearchIndex("meta-smart", "smart", buildSmartTestPeriwinkleIndex(t)))

	metadata, err := GetSearchIndexMetadata("meta-smart", "smart")
	require.NoError(t, err)

	assert.Equal(t, "periwinkle", metadata["format"])
	assert.Equal(t, "smart-docs", metadata["collection"])
	assert.Equal(t, "smart", metadata["mode"])
}

func TestRegisterSearchIndex_AllInvalidModes(t *testing.T) {
	registryTestCleanup(t)

	invalidModes := []string{"", "FAST", "SMART", "turbo", "slow", "Fast", "Smart", " fast", "fast "}

	for _, mode := range invalidModes {
		err := RegisterSearchIndex("docs", mode, []byte("data"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid search mode")
	}
}

func TestGetSearchIndex_InvalidData(t *testing.T) {
	registryTestCleanup(t)

	require.NoError(t, RegisterSearchIndex("bad-data", "fast", []byte("not a periwinkle frame")))

	_, err := GetSearchIndex("bad-data", "fast")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load search index")
}

func TestRegisterSearchIndex_OverwritePreservesOtherModes(t *testing.T) {
	registryTestCleanup(t)

	require.NoError(t, RegisterSearchIndex("multi", "fast", buildTestPeriwinkleIndex(t)))
	require.NoError(t, RegisterSearchIndex("multi", "smart", buildSmartTestPeriwinkleIndex(t)))

	require.NoError(t, RegisterSearchIndex("multi", "fast", buildEmptyTestPeriwinkleIndex(t)))

	fastReader, err := GetSearchIndex("multi", "fast")
	require.NoError(t, err)
	assert.Equal(t, uint32(0), fastReader.GetCorpusStats().TotalDocuments)

	smartReader, err := GetSearchIndex("multi", "smart")
	require.NoError(t, err)
	assert.Equal(t, uint32(2), smartReader.GetCorpusStats().TotalDocuments)
}

func TestGetSearchIndex_EmptyBlob(t *testing.T) {
	registryTestCleanup(t)

	searchIndexRegistry.mu.Lock()
	searchIndexRegistry.indexes["empty-blob"] = map[string]*searchIndexEntry{
		"fast": newSearchIndexEntry([]byte{}, defaultSearchIndexReaderSettings()),
	}
	searchIndexRegistry.mu.Unlock()

	_, err := GetSearchIndex("empty-blob", "fast")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load search index")
}

func TestGetSearchIndex_FormatDetection_OnlyWhitespace(t *testing.T) {
	registryTestCleanup(t)

	searchIndexRegistry.mu.Lock()
	searchIndexRegistry.indexes["ws-only"] = map[string]*searchIndexEntry{
		"fast": newSearchIndexEntry([]byte("   \t\n\r   "), defaultSearchIndexReaderSettings()),
	}
	searchIndexRegistry.mu.Unlock()

	_, err := GetSearchIndex("ws-only", "fast")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load search index")
}

func TestGetSearchIndex_ConcurrentRegistrationAndLookup(t *testing.T) {
	registryTestCleanup(t)

	var waitGroup sync.WaitGroup

	for i := range 10 {
		waitGroup.Go(func() {
			collectionName := fmt.Sprintf("concurrent-reg-%d", i)
			require.NoError(t, RegisterSearchIndex(collectionName, "fast", buildTestPeriwinkleIndex(t)))

			reader, err := GetSearchIndex(collectionName, "fast")
			require.NoError(t, err)
			require.NotNil(t, reader)

			stats := reader.GetCorpusStats()
			assert.Equal(t, uint32(3), stats.TotalDocuments)
		})
	}

	waitGroup.Wait()
}

func TestGetSearchIndex_ConcurrentFirstAccessSharesOneReader(t *testing.T) {
	testCases := []struct {
		blob func(t *testing.T) []byte
		name string
	}{
		{name: "fast", blob: func(t *testing.T) []byte { return buildTestPeriwinkleIndex(t) }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			registryTestCleanup(t)

			require.NoError(t, RegisterSearchIndex("first-access", "fast", testCase.blob(t)))

			const goroutineCount = 64
			readers := make([]search_domain.IndexReaderPort, goroutineCount)
			start := make(chan struct{})

			var waitGroup sync.WaitGroup
			for goroutineIndex := range goroutineCount {
				waitGroup.Go(func() {
					<-start
					reader, err := GetSearchIndex("first-access", "fast")
					if !assert.NoError(t, err) {
						return
					}
					readers[goroutineIndex] = reader

					postings, _, err := reader.GetTermPostings("search")
					assert.NoError(t, err)
					assert.NotEmpty(t, postings)
					assert.Equal(t, uint32(3), reader.GetCorpusStats().TotalDocuments)
				})
			}
			close(start)
			waitGroup.Wait()

			require.NotNil(t, readers[0])
			for _, reader := range readers {
				assert.Same(t, readers[0], reader)
			}
		})
	}
}

func TestGetSearchIndex_LoadErrorIsCached(t *testing.T) {
	registryTestCleanup(t)

	require.NoError(t, RegisterSearchIndex("corrupt", "fast", []byte("not a periwinkle frame")))

	_, firstErr := GetSearchIndex("corrupt", "fast")
	require.Error(t, firstErr)

	var waitGroup sync.WaitGroup
	for range 32 {
		waitGroup.Go(func() {
			reader, err := GetSearchIndex("corrupt", "fast")
			assert.Nil(t, reader)
			assert.Same(t, firstErr, err)
		})
	}
	waitGroup.Wait()
}

func TestRegisterSearchIndex_ReplacingEntryDiscardsCachedReader(t *testing.T) {
	registryTestCleanup(t)

	require.NoError(t, RegisterSearchIndex("replace", "fast", buildTestPeriwinkleIndex(t)))
	firstReader, err := GetSearchIndex("replace", "fast")
	require.NoError(t, err)

	require.NoError(t, RegisterSearchIndex("replace", "fast", buildEmptyTestPeriwinkleIndex(t)))

	secondReader, err := GetSearchIndex("replace", "fast")
	require.NoError(t, err)
	assert.NotSame(t, firstReader, secondReader)
	assert.Equal(t, uint32(0), secondReader.GetCorpusStats().TotalDocuments)
}

func TestGetSearchIndex_ConcurrentQueriesShareProcessor(t *testing.T) {
	registryTestCleanup(t)
	items := syntheticCorpus()
	for _, mode := range testModes {
		require.NoError(t, RegisterSearchIndex("concurrent", mode.name, buildTestIndex(t, items, mode.mode)))
	}

	const goroutines = 32
	const iterations = 20
	for _, mode := range testModes {
		t.Run(mode.name, func(t *testing.T) {
			reader, err := GetSearchIndex("concurrent", mode.name)
			require.NoError(t, err)
			processor := search_domain.NewQueryProcessorForIndex(reader)
			scorer := search_domain.NewBM25Scorer(0, 0)

			search := func(query string) ([]string, error) {
				registeredReader, lookupErr := GetSearchIndex("concurrent", mode.name)
				if lookupErr != nil {
					return nil, lookupErr
				}
				config := search_dto.DefaultSearchConfig(query)
				config.Limit = 0
				results, searchErr := processor.Search(t.Context(), query, registeredReader, scorer, config)
				return rankedResultFingerprint(results), searchErr
			}

			expected := make(map[string][]string, len(rankingQueries))
			for _, query := range rankingQueries {
				results, searchErr := search(query)
				require.NoError(t, searchErr)
				expected[query] = results
			}

			var waitGroup sync.WaitGroup
			failures := make(chan string, goroutines)
			for worker := range goroutines {
				waitGroup.Go(func() {
					for iteration := range iterations {
						query := rankingQueries[(worker+iteration)%len(rankingQueries)]
						results, searchErr := search(query)
						if searchErr != nil {
							failures <- fmt.Sprintf("query %q: %v", query, searchErr)
							return
						}
						if !slices.Equal(results, expected[query]) {
							failures <- fmt.Sprintf("query %q returned different results", query)
							return
						}
					}
				})
			}
			waitGroup.Wait()
			close(failures)
			var collected []string
			for failure := range failures {
				collected = append(collected, failure)
			}
			assert.Empty(t, collected)
		})
	}
}
