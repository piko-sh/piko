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

package collection_domain

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"math"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
)

type mockIndexReader struct{}

type testDoc struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	Score int    `json:"score"`
}

type nonComparableIndexReader struct {
	*mockIndexReader
	terms []string
}

func mustCastToSearchService(t *testing.T, service SearchServicePort) *searchService {
	t.Helper()
	ss, ok := service.(*searchService)
	require.True(t, ok)
	return ss
}

func (m *mockIndexReader) GetTermPostings(_ string) ([]search_domain.PostingInfo, float64, error) {
	return nil, 0, nil
}
func (m *mockIndexReader) LookupPosting(_ string, _ uint32) (search_domain.PostingInfo, float64, bool, error) {
	return search_domain.PostingInfo{}, 0, false, nil
}
func (m *mockIndexReader) Postings(_ string) (search_domain.PostingList, float64, error) {
	return nil, 0, nil
}
func (m *mockIndexReader) GetDocMetadata(documentID uint32) (search_domain.DocMetadataInfo, error) {
	return search_domain.DocMetadataInfo{DocumentID: documentID, Slug: strconv.FormatUint(uint64(documentID), 10)}, nil
}
func (m *mockIndexReader) GetCorpusStats() search_domain.CorpusStats {
	return search_domain.CorpusStats{}
}
func (m *mockIndexReader) GetMode() search_dto.SearchMode {
	return search_dto.SearchModeFast
}
func (m *mockIndexReader) GetLanguage() string                          { return "english" }
func (m *mockIndexReader) FindPhoneticTerms(_ string) ([]string, error) { return nil, nil }
func (m *mockIndexReader) Vocabulary() (iter.Seq[string], error) {
	return slices.Values([]string(nil)), nil
}
func (m *mockIndexReader) GetIndexParameters() (search_domain.IndexParametersInformation, bool) {
	return search_domain.IndexParametersInformation{}, false
}
func (m *mockIndexReader) FindTermsWithPrefix(_ string) ([]string, error) { return nil, nil }

func positionalItemsLoader(items []map[string]any) *MockCollectionItemsLoader {
	return &MockCollectionItemsLoader{
		GetItemMetadataFunc: func(_ context.Context, _ string, slug string) (collection_dto.ItemMetadata, error) {
			position, err := strconv.Atoi(slug)
			if err != nil || position < 0 || position >= len(items) {
				return nil, errSlugNotFound
			}
			return collection_dto.MetadataMap(items[position]), nil
		},
	}
}

func newHydrationService(t *testing.T, items []map[string]any) *searchService {
	t.Helper()
	return mustCastToSearchService(t, NewSearchService(withItemsLoader(positionalItemsLoader(items))))
}

func TestNewSearchService_DefaultDependencies(t *testing.T) {
	service := NewSearchService()
	require.NotNil(t, service)
}

func TestNewSearchService_withIndexLoader(t *testing.T) {
	mockLoader := &MockSearchIndexLoader{}
	service := NewSearchService(withIndexLoader(mockLoader))

	require.NotNil(t, service)

	s := mustCastToSearchService(t, service)
	assert.Same(t, mockLoader, s.indexLoader, "withIndexLoader did not inject the mock loader")
}

func TestNewSearchService_withItemsLoader(t *testing.T) {
	mockLoader := &MockCollectionItemsLoader{}
	service := NewSearchService(withItemsLoader(mockLoader))

	require.NotNil(t, service)

	s := mustCastToSearchService(t, service)
	assert.Same(t, mockLoader, s.itemsLoader, "withItemsLoader did not inject the mock loader")
}

func TestNewSearchService_withQueryProcessorFactory(t *testing.T) {
	factoryCalled := false
	mockFactory := func(_ search_domain.IndexReaderPort) search_domain.QueryProcessorPort {
		factoryCalled = true
		return &MockQueryProcessor{}
	}

	service := NewSearchService(withQueryProcessorFactory(mockFactory))
	require.NotNil(t, service)

	_ = factoryCalled
}

func TestNewSearchService_withScorerFactory(t *testing.T) {
	factoryCalled := false
	mockFactory := func() search_domain.ScorerPort {
		factoryCalled = true
		return &MockScorer{}
	}

	service := NewSearchService(withScorerFactory(mockFactory))
	require.NotNil(t, service)

	_ = factoryCalled
}

func TestNewSearchService_MultipleOptions(t *testing.T) {
	mockIndexLoader := &MockSearchIndexLoader{}
	mockItemsLoader := &MockCollectionItemsLoader{}

	service := NewSearchService(
		withIndexLoader(mockIndexLoader),
		withItemsLoader(mockItemsLoader),
	)

	require.NotNil(t, service)

	s := mustCastToSearchService(t, service)
	assert.Same(t, mockIndexLoader, s.indexLoader, "indexLoader not injected")
	assert.Same(t, mockItemsLoader, s.itemsLoader, "itemsLoader not injected")
}

func TestSearch_EmptyQuery(t *testing.T) {
	service := NewSearchService()

	results, err := service.Search(
		context.Background(),
		"test-collection",
		nil,
		SearchConfig{},
		"fast",
	)

	require.NoError(t, err)

	assert.Nil(t, results)
}

func TestSearch_IndexLoadError(t *testing.T) {
	expectedErr := errors.New("index not found")
	mockLoader := &MockSearchIndexLoader{
		GetIndexFunc: func(_, _ string) (any, error) {
			return nil, expectedErr
		},
	}

	service := NewSearchService(withIndexLoader(mockLoader))

	_, err := service.Search(
		context.Background(),
		"test-collection",
		nil,
		SearchConfig{Query: "test"},
		"fast",
	)

	assert.Error(t, err)
}

func TestSearch_InvalidIndexReaderType(t *testing.T) {
	mockLoader := &MockSearchIndexLoader{
		GetIndexFunc: func(_, _ string) (any, error) {

			return "not an index reader", nil
		},
	}

	service := NewSearchService(withIndexLoader(mockLoader))

	_, err := service.Search(
		context.Background(),
		"test-collection",
		nil,
		SearchConfig{Query: "test"},
		"fast",
	)

	assert.Error(t, err)
}

func TestSearch_Success(t *testing.T) {
	mockReader := &mockIndexReader{}
	mockLoader := &MockSearchIndexLoader{
		GetIndexFunc: func(_, _ string) (any, error) {
			return mockReader, nil
		},
	}

	mockItemsLoader := positionalItemsLoader([]map[string]any{
		{"title": "Doc 1", "url": "/doc/1"},
		{"title": "Doc 2", "url": "/doc/2"},
	})

	mockProcessor := &MockQueryProcessor{
		SearchFunc: func(_ context.Context, _ string, _ search_domain.IndexReaderPort, _ search_domain.ScorerPort, _ search_dto.SearchConfig) ([]search_domain.QueryResult, error) {
			return []search_domain.QueryResult{
				{DocumentID: 0, Score: 0.9, FieldScores: map[string]float64{"title": 0.9}},
			}, nil
		},
	}

	service := NewSearchService(
		withIndexLoader(mockLoader),
		withItemsLoader(mockItemsLoader),
		withQueryProcessorFactory(func(_ search_domain.IndexReaderPort) search_domain.QueryProcessorPort {
			return mockProcessor
		}),
		withScorerFactory(func() search_domain.ScorerPort {
			return &MockScorer{}
		}),
	)

	results, err := service.Search(
		context.Background(),
		"test-collection",
		nil,
		SearchConfig{Query: "test"},
		"fast",
	)

	require.NoError(t, err)

	require.Len(t, results, 1)

	assert.InDelta(t, 0.9, results[0].Score, 1e-9)

	assert.Equal(t, "Doc 1", results[0].Item.(collection_dto.MetadataMap)["title"])
}

func TestSearch_QueryProcessorError(t *testing.T) {
	mockReader := &mockIndexReader{}
	mockLoader := &MockSearchIndexLoader{
		GetIndexFunc: func(_, _ string) (any, error) {
			return mockReader, nil
		},
	}

	expectedErr := errors.New("query processing failed")
	mockProcessor := &MockQueryProcessor{
		SearchFunc: func(_ context.Context, _ string, _ search_domain.IndexReaderPort, _ search_domain.ScorerPort, _ search_dto.SearchConfig) ([]search_domain.QueryResult, error) {
			return nil, expectedErr
		},
	}

	service := NewSearchService(
		withIndexLoader(mockLoader),
		withQueryProcessorFactory(func(_ search_domain.IndexReaderPort) search_domain.QueryProcessorPort {
			return mockProcessor
		}),
	)

	_, err := service.Search(
		context.Background(),
		"test-collection",
		nil,
		SearchConfig{Query: "test"},
		"fast",
	)

	assert.Error(t, err)
}

func TestSearch_ItemsLoadError(t *testing.T) {
	mockReader := &mockIndexReader{}
	mockLoader := &MockSearchIndexLoader{
		GetIndexFunc: func(_, _ string) (any, error) {
			return mockReader, nil
		},
	}

	expectedErr := errors.New("items load failed")
	mockItemsLoader := &MockCollectionItemsLoader{
		GetItemMetadataFunc: func(context.Context, string, string) (collection_dto.ItemMetadata, error) {
			return nil, expectedErr
		},
	}

	mockProcessor := &MockQueryProcessor{
		SearchFunc: func(_ context.Context, _ string, _ search_domain.IndexReaderPort, _ search_domain.ScorerPort, _ search_dto.SearchConfig) ([]search_domain.QueryResult, error) {
			return []search_domain.QueryResult{{DocumentID: 0}}, nil
		},
	}

	service := NewSearchService(
		withIndexLoader(mockLoader),
		withItemsLoader(mockItemsLoader),
		withQueryProcessorFactory(func(_ search_domain.IndexReaderPort) search_domain.QueryProcessorPort {
			return mockProcessor
		}),
	)

	_, err := service.Search(
		context.Background(),
		"test-collection",
		nil,
		SearchConfig{Query: "test"},
		"fast",
	)

	assert.Error(t, err)
}

func TestSearch_WithCurrentPageData(t *testing.T) {
	mockReader := &mockIndexReader{}
	mockLoader := &MockSearchIndexLoader{
		GetIndexFunc: func(_, _ string) (any, error) {
			return mockReader, nil
		},
	}

	mockItemsLoader := positionalItemsLoader([]map[string]any{
		{"title": "Doc 1", "url": "/doc/1"},
		{"title": "Doc 2", "url": "/doc/2"},
		{"title": "Doc 3", "url": "/doc/3"},
	})

	mockProcessor := &MockQueryProcessor{
		SearchFunc: func(_ context.Context, _ string, _ search_domain.IndexReaderPort, _ search_domain.ScorerPort, _ search_dto.SearchConfig) ([]search_domain.QueryResult, error) {

			return []search_domain.QueryResult{
				{DocumentID: 0, Score: 0.9},
				{DocumentID: 1, Score: 0.8},
				{DocumentID: 2, Score: 0.7},
			}, nil
		},
	}

	service := NewSearchService(
		withIndexLoader(mockLoader),
		withItemsLoader(mockItemsLoader),
		withQueryProcessorFactory(func(_ search_domain.IndexReaderPort) search_domain.QueryProcessorPort {
			return mockProcessor
		}),
		withScorerFactory(func() search_domain.ScorerPort {
			return &MockScorer{}
		}),
	)

	currentPageData := map[string]any{"url": "/doc/2"}
	results, err := service.Search(
		context.Background(),
		"test-collection",
		currentPageData,
		SearchConfig{Query: "test"},
		"fast",
	)

	require.NoError(t, err)

	require.Len(t, results, 1)

	assert.Equal(t, "/doc/2", results[0].Item.(collection_dto.MetadataMap)["url"])
}

func TestSearch_DocumentIDOutOfBounds(t *testing.T) {
	mockReader := &mockIndexReader{}
	mockLoader := &MockSearchIndexLoader{
		GetIndexFunc: func(_, _ string) (any, error) {
			return mockReader, nil
		},
	}

	mockItemsLoader := positionalItemsLoader([]map[string]any{
		{"title": "Doc 1"},
	})

	mockProcessor := &MockQueryProcessor{
		SearchFunc: func(_ context.Context, _ string, _ search_domain.IndexReaderPort, _ search_domain.ScorerPort, _ search_dto.SearchConfig) ([]search_domain.QueryResult, error) {

			return []search_domain.QueryResult{
				{DocumentID: 0, Score: 0.9},
				{DocumentID: 999, Score: 0.8},
			}, nil
		},
	}

	service := NewSearchService(
		withIndexLoader(mockLoader),
		withItemsLoader(mockItemsLoader),
		withQueryProcessorFactory(func(_ search_domain.IndexReaderPort) search_domain.QueryProcessorPort {
			return mockProcessor
		}),
		withScorerFactory(func() search_domain.ScorerPort {
			return &MockScorer{}
		}),
	)

	results, err := service.Search(
		context.Background(),
		"test-collection",
		nil,
		SearchConfig{Query: "test"},
		"fast",
	)

	require.NoError(t, err)

	assert.Len(t, results, 1)
}

func TestBuildSearchDTO(t *testing.T) {
	config := SearchConfig{
		Query:          "test query",
		FuzzyThreshold: 0.5,
		MinScore:       0.3,
		Limit:          10,
		Offset:         5,
		CaseSensitive:  true,
		Fields: []search_dto.SearchField{
			{Name: "title", Weight: 2.0},
		},
	}

	dto := buildSearchDTO(config)

	assert.Equal(t, "test query", dto.Query)

	assert.InDelta(t, 0.5, dto.FuzzyThreshold, 1e-9)

	assert.InDelta(t, 0.3, dto.MinScore, 1e-9)

	assert.Equal(t, 10, dto.Limit)

	assert.Equal(t, 5, dto.Offset)

	assert.True(t, dto.CaseSensitive)

	assert.True(t, dto.EnableFuzzyFallback)

	assert.InDelta(t, defaultFuzzySimilarityThreshold, dto.FuzzySimilarityThreshold, 1e-9)

	assert.Equal(t, defaultFuzzyMaxResults, dto.FuzzyMaxResults)
}

func TestHydrateSearchResults_Empty(t *testing.T) {
	results, err := newHydrationService(t, nil).hydrateSearchResults(t.Context(), "docs", nil, &mockIndexReader{}, nil)
	require.NoError(t, err)
	assert.NotNil(t, results)
	assert.Len(t, results, 0)
}

func TestHydrateSearchResults_Basic(t *testing.T) {
	queryResults := []search_domain.QueryResult{
		{DocumentID: 0, Score: 0.9, FieldScores: map[string]float64{"title": 0.9}},
		{DocumentID: 1, Score: 0.7, FieldScores: map[string]float64{"title": 0.7}},
	}

	allItems := []map[string]any{
		{"title": "First Doc"},
		{"title": "Second Doc"},
	}

	results, err := newHydrationService(t, allItems).hydrateSearchResults(t.Context(), "docs", queryResults, &mockIndexReader{}, nil)
	require.NoError(t, err)

	require.Len(t, results, 2)

	assert.Equal(t, "First Doc", results[0].Item.(collection_dto.MetadataMap)["title"])

	assert.InDelta(t, 0.9, results[0].Score, 1e-9)
}

func TestHydrateSearchResults_WithTargetPage(t *testing.T) {
	queryResults := []search_domain.QueryResult{
		{DocumentID: 0, Score: 0.9},
		{DocumentID: 1, Score: 0.8},
	}

	allItems := []map[string]any{
		{"title": "Doc 1", "url": "/doc/1"},
		{"title": "Doc 2", "url": "/doc/2"},
	}

	targetPage := map[string]any{"url": "/doc/2"}

	results, err := newHydrationService(t, allItems).hydrateSearchResults(t.Context(), "docs", queryResults, &mockIndexReader{}, targetPage)
	require.NoError(t, err)

	require.Len(t, results, 1)

	assert.Equal(t, "/doc/2", results[0].Item.(collection_dto.MetadataMap)["url"])
}

func TestMatchesTargetPage_Match(t *testing.T) {
	item := collection_dto.MetadataMap{"url": "/test/page"}
	target := map[string]any{"url": "/test/page"}

	assert.True(t, matchesTargetPage(item, target))
}

func TestMatchesTargetPage_NoMatch(t *testing.T) {
	item := collection_dto.MetadataMap{"url": "/test/page1"}
	target := map[string]any{"url": "/test/page2"}

	assert.False(t, matchesTargetPage(item, target), "expected no match for different URLs")
}

func TestMatchesTargetPage_MissingTargetURL(t *testing.T) {
	item := collection_dto.MetadataMap{"url": "/test/page"}
	target := map[string]any{"title": "No URL"}

	assert.False(t, matchesTargetPage(item, target), "expected no match when target has no URL")
}

func TestMatchesTargetPage_MissingItemURL(t *testing.T) {
	item := collection_dto.MetadataMap{"title": "No URL"}
	target := map[string]any{"url": "/test/page"}

	assert.False(t, matchesTargetPage(item, target), "expected no match when item has no URL")
}

func TestMatchesTargetPage_InvalidURLTypes(t *testing.T) {
	item := collection_dto.MetadataMap{"url": 123}
	target := map[string]any{"url": "/test"}

	assert.False(t, matchesTargetPage(item, target), "expected no match for invalid URL type")
}

func TestSearchService_ReplacingReaderEvictsOldReader(t *testing.T) {
	t.Parallel()

	type distinctIndexReader struct {
		*mockIndexReader
		id int
	}

	firstReader := &distinctIndexReader{mockIndexReader: &mockIndexReader{}, id: 1}
	secondReader := &distinctIndexReader{mockIndexReader: &mockIndexReader{}, id: 2}
	var activeReader search_domain.IndexReaderPort = firstReader

	var factoryCalls int
	firstProcessor := &MockQueryProcessor{}
	secondProcessor := &MockQueryProcessor{}

	service := mustCastToSearchService(t, NewSearchService(
		withIndexLoader(&MockSearchIndexLoader{
			GetIndexFunc: func(_, _ string) (any, error) {
				return activeReader, nil
			},
		}),
		withItemsLoader(&MockCollectionItemsLoader{}),
		withQueryProcessorFactory(func(reader search_domain.IndexReaderPort) search_domain.QueryProcessorPort {
			factoryCalls++
			if reader == firstReader {
				return firstProcessor
			}
			return secondProcessor
		}),
	))

	_, err := service.Search(t.Context(), "docs", nil, SearchConfig{Query: "hello"}, "fast")
	require.NoError(t, err)
	_, err = service.Search(t.Context(), "docs", nil, SearchConfig{Query: "hello"}, "fast")
	require.NoError(t, err)
	assert.Equal(t, 1, factoryCalls, "same reader must reuse cached processor")

	activeReader = secondReader
	_, err = service.Search(t.Context(), "docs", nil, SearchConfig{Query: "hello"}, "fast")
	require.NoError(t, err)
	assert.Equal(t, 2, factoryCalls, "replaced reader must build a new processor")

	entryCount := 0
	var retainedReader search_domain.IndexReaderPort
	service.processors.Range(func(_, value any) bool {
		entryCount++
		entry, ok := value.(cachedProcessor)
		require.True(t, ok)
		retainedReader = entry.reader
		return true
	})

	assert.Equal(t, 1, entryCount, "replacing a reader must overwrite the (collection, mode) slot rather than growing the cache")
	assert.Same(t, secondReader, retainedReader, "old reader must be evicted so it can be garbage-collected")
}

func TestHydrateSearchResults_SkipsMissingItemsAndReportsErrors(t *testing.T) {
	queryResults := []search_domain.QueryResult{{DocumentID: 0}, {DocumentID: 9}}

	results, err := newHydrationService(t, []map[string]any{{"title": "Only"}}).hydrateSearchResults(t.Context(), "docs", queryResults, &mockIndexReader{}, nil)
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "Only", results[0].Item.(collection_dto.MetadataMap)["title"])

	loadErr := errors.New("load failed")
	failing := mustCastToSearchService(t, NewSearchService(withItemsLoader(&MockCollectionItemsLoader{
		GetItemMetadataFunc: func(context.Context, string, string) (collection_dto.ItemMetadata, error) { return nil, loadErr },
	})))
	_, err = failing.hydrateSearchResults(t.Context(), "docs", queryResults, &mockIndexReader{}, nil)
	require.ErrorIs(t, err, loadErr)
}

func TestMatchesTargetPage_AcceptsMetadataURLKey(t *testing.T) {
	assert.True(t, matchesTargetPage(collection_dto.MetadataMap{"URL": "/a"}, map[string]any{"url": "/a"}))
	assert.False(t, matchesTargetPage(collection_dto.MetadataMap{"title": "x"}, map[string]any{"URL": "/a"}))
}

func TestWithSearchQueryLimits_SetsTheQueryProcessorFactory(t *testing.T) {
	t.Parallel()

	service := mustCastToSearchService(t, NewSearchService(WithSearchQueryLimits(16, 2)))

	require.NotNil(t, service.queryFactory)
	assert.NotNil(t, service.queryFactory(&mockIndexReader{}))
}

func searchResultFingerprint(results []SearchResult) []string {
	fingerprint := make([]string, len(results))
	for index, result := range results {
		url, _ := result.Item.LookupString("URL")
		fingerprint[index] = fmt.Sprintf("%s %016x", url, math.Float64bits(result.Score))
	}
	return fingerprint
}

func TestSearchService_ConcurrentSearchesShareCachedProcessor(t *testing.T) {
	registerSearchBenchmarkFixture(t)

	var processorsBuilt atomic.Int32
	service := NewSearchService(withQueryProcessorFactory(func(reader search_domain.IndexReaderPort) search_domain.QueryProcessorPort {
		processorsBuilt.Add(1)
		return search_domain.NewQueryProcessorForIndex(reader)
	}))

	queries := append(slices.Clone(searchBenchmarkQueries), searchBenchmarkTypoQuery)
	search := func(mode, query string) ([]string, error) {
		results, err := service.Search(t.Context(), searchBenchmarkCollection, nil, SearchConfig{Query: query}, mode)
		return searchResultFingerprint(results), err
	}

	expected := make(map[string][]string)
	for _, mode := range searchBenchmarkModes {
		for _, query := range queries {
			results, err := search(mode.name, query)
			require.NoError(t, err)
			expected[mode.name+"/"+query] = results
		}
	}
	require.NotEmpty(t, expected["fast/search index"])

	const goroutines = 32
	const iterations = 10
	var waitGroup sync.WaitGroup
	failures := make(chan string, goroutines)
	for worker := range goroutines {
		waitGroup.Go(func() {
			for iteration := range iterations {
				mode := searchBenchmarkModes[(worker+iteration)%len(searchBenchmarkModes)].name
				query := queries[(worker*3+iteration)%len(queries)]
				results, err := search(mode, query)
				if err != nil {
					failures <- fmt.Sprintf("%s %q: %v", mode, query, err)
					return
				}
				if !slices.Equal(results, expected[mode+"/"+query]) {
					failures <- fmt.Sprintf("%s %q returned different results", mode, query)
					return
				}
			}
		})
	}
	waitGroup.Wait()
	close(failures)
	var failed []string
	for failure := range failures {
		failed = append(failed, failure)
	}
	require.Empty(t, failed, "concurrent searches must match the serial results")

	require.Equal(t, int32(len(searchBenchmarkModes)), processorsBuilt.Load(), "one processor per cached reader")
}

func TestSearchService_NonComparableReaderIsNotCached(t *testing.T) {
	var processorsBuilt atomic.Int32
	service := NewSearchService(withQueryProcessorFactory(func(search_domain.IndexReaderPort) search_domain.QueryProcessorPort {
		processorsBuilt.Add(1)
		return &MockQueryProcessor{}
	}))
	searchServiceImplementation := mustCastToSearchService(t, service)

	reader := nonComparableIndexReader{mockIndexReader: &mockIndexReader{}, terms: []string{"a"}}
	searchServiceImplementation.processorFor("docs", reader.GetMode(), reader)
	searchServiceImplementation.processorFor("docs", reader.GetMode(), reader)
	require.Equal(t, int32(2), processorsBuilt.Load())
}
