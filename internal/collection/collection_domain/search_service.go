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
	"reflect"
	"sync"

	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/search/search_adapters"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
)

const (
	// defaultFuzzySimilarityThreshold is the minimum Jaro-Winkler similarity score (85%)
	// required for fuzzy matching results.
	defaultFuzzySimilarityThreshold = 0.85

	// defaultFuzzyMaxResults limits fuzzy matching to the top 3 results.
	defaultFuzzyMaxResults = 3

	// pageDataKeyURL is the lower-case URL key some page data uses.
	pageDataKeyURL = "url"
)

var (
	_ SearchServicePort = (*searchService)(nil)

	_ SearchIndexLoaderPort = (*defaultSearchIndexLoader)(nil)

	_ CollectionItemsLoaderPort = (*defaultCollectionItemsLoader)(nil)
)

// SearchResult represents a single search result with its score and field-level scores.
type SearchResult struct {
	// Item reads the matched document's stored metadata.
	Item collection_dto.ItemMetadata

	// FieldScores maps field names to their match scores.
	FieldScores map[string]float64

	// Score is the overall BM25 relevance score (unbounded, higher is more relevant).
	Score float64
}

// SearchConfig holds the settings for searching a collection.
type SearchConfig struct {
	// Query is the search text to match against indexed fields.
	Query string

	// Fields specifies which fields to search and their relative weights.
	Fields []search_dto.SearchField

	// FuzzyThreshold controls fuzzy matching tolerance from 0.0 to 1.0. Lower values are
	// more strict; higher values allow more typos.
	FuzzyThreshold float64

	// MinScore filters out results below this BM25 score threshold; 0 means no filtering.
	MinScore float64

	// Limit sets the maximum number of results to return; 0 means no limit.
	Limit int

	// Offset skips the first N results for pagination; 0 starts from the beginning.
	Offset int

	// CaseSensitive determines whether matching is case-sensitive.
	CaseSensitive bool
}

// searchService implements SearchServicePort with parts that can be swapped.
type searchService struct {
	// indexLoader loads pre-built search indexes for collections.
	indexLoader SearchIndexLoaderPort

	// itemsLoader fetches collection items for adding data to search results.
	itemsLoader CollectionItemsLoaderPort

	// queryFactory creates query processors for search operations.
	queryFactory queryProcessorFactory

	// scorerFactory creates Scorer instances for ranking search results.
	scorerFactory scorerFactory

	// scorer is built once by scorerFactory and shared across requests.
	scorer search_domain.ScorerPort

	// processors caches one reader and query processor per collection and mode.
	processors sync.Map
}

// processorCacheKey identifies a cached query processor slot by collection and mode.
type processorCacheKey struct {
	// collection holds the registered name.
	collection string

	// mode is the search mode for the index.
	mode search_dto.SearchMode
}

// cachedProcessor pairs an index reader with the query processor built for it.
type cachedProcessor struct {
	// reader identifies the index used to build the processor.
	reader search_domain.IndexReaderPort

	// processor handles queries while reader remains current.
	processor search_domain.QueryProcessorPort
}

// queryProcessorFactory creates query processors for search indexes.
type queryProcessorFactory func(reader search_domain.IndexReaderPort) search_domain.QueryProcessorPort

// scorerFactory creates scorers for search operations.
type scorerFactory func() search_domain.ScorerPort

// SearchServiceOption configures a search service created by NewSearchService.
type SearchServiceOption func(*searchService)

// Search finds matching documents and loads their collection metadata.
//
// A missing slug skips that result. When currentPageData is present, only items
// with the same URL remain in the requested page.
//
// Takes collectionName (string) which identifies the collection to search.
// Takes currentPageData (map[string]any) which supplies the URL filter, or nil.
// Takes config (SearchConfig) which specifies the search query and options.
// Takes searchMode (string) which determines which search index to use.
//
// Returns []SearchResult which holds scored matches, or nil for an empty query.
// Returns error when reading the index, running the query or loading metadata fails.
func (s *searchService) Search(
	ctx context.Context,
	collectionName string,
	currentPageData map[string]any,
	config SearchConfig,
	searchMode string,
) ([]SearchResult, error) {
	if config.Query == "" {
		return nil, nil
	}

	readerAny, err := s.indexLoader.GetIndex(collectionName, searchMode)
	if err != nil {
		return nil, fmt.Errorf("loading search index for collection %q: %w", collectionName, err)
	}

	reader, ok := readerAny.(search_domain.IndexReaderPort)
	if !ok {
		return nil, fmt.Errorf("invalid index reader type for collection %q", collectionName)
	}

	queryProcessor := s.processorFor(collectionName, reader.GetMode(), reader)
	searchConfig := buildSearchDTO(config)

	queryResults, err := queryProcessor.Search(ctx, config.Query, reader, s.scorer, searchConfig)
	if err != nil {
		return nil, fmt.Errorf("executing search query: %w", err)
	}

	return s.hydrateSearchResults(ctx, collectionName, queryResults, reader, currentPageData)
}

// processorFor reuses a query processor for the same collection, mode and reader.
//
// A different comparable reader replaces the cached entry. Readers that cannot be
// compared get a new processor on each call.
//
// Takes collectionName (string) which identifies the collection.
// Takes mode (search_dto.SearchMode) which identifies the search mode.
// Takes reader (search_domain.IndexReaderPort) which is the index to query.
//
// Returns search_domain.QueryProcessorPort which is configured for reader.
func (s *searchService) processorFor(
	collectionName string,
	mode search_dto.SearchMode,
	reader search_domain.IndexReaderPort,
) search_domain.QueryProcessorPort {
	if !reflect.TypeOf(reader).Comparable() {
		return s.queryFactory(reader)
	}

	key := processorCacheKey{collection: collectionName, mode: mode}
	if cached, found := s.processors.Load(key); found {
		if processor, matches := processorForReader(cached, reader); matches {
			return processor
		}
	}

	entry := cachedProcessor{reader: reader, processor: s.queryFactory(reader)}
	if stored, loaded := s.processors.LoadOrStore(key, entry); loaded {
		if processor, matches := processorForReader(stored, reader); matches {
			return processor
		}
		s.processors.Store(key, entry)
	}
	return entry.processor
}

// defaultSearchIndexLoader implements SearchIndexLoaderPort using search adapters.
type defaultSearchIndexLoader struct{}

// GetIndex retrieves a search index for the given collection and mode. Implements
// SearchIndexLoaderPort.
//
// Takes collectionName (string) which identifies the collection to search.
// Takes searchMode (string) which specifies the search strategy to use.
//
// Returns any which is the search index for the collection.
// Returns error when the index cannot be retrieved.
func (*defaultSearchIndexLoader) GetIndex(collectionName, searchMode string) (any, error) {
	return search_adapters.GetSearchIndex(collectionName, searchMode)
}

// defaultCollectionItemsLoader implements CollectionItemsLoaderPort using the static
// collection registry.
type defaultCollectionItemsLoader struct{}

// GetItemMetadata looks up a static item's stored metadata by slug.
//
// Takes collectionName (string) which identifies the collection.
// Takes slug (string) which is the item's lookup key.
//
// Returns collection_dto.ItemMetadata which reads the item's stored metadata.
// Returns error when the collection or item cannot be found or read.
func (*defaultCollectionItemsLoader) GetItemMetadata(ctx context.Context, collectionName, slug string) (collection_dto.ItemMetadata, error) {
	return LookupStaticCollectionItem(ctx, collectionName, slug)
}

// NewSearchService creates a search service with defaults for omitted dependencies.
//
// Requests share a read-only scorer and cached query processors.
//
// Takes opts (...SearchServiceOption) which configures the service behaviour.
//
// Returns SearchServicePort which is the configured search service.
func NewSearchService(opts ...SearchServiceOption) SearchServicePort {
	s := &searchService{
		indexLoader:   &defaultSearchIndexLoader{},
		itemsLoader:   &defaultCollectionItemsLoader{},
		queryFactory:  defaultQueryProcessorFactory,
		scorerFactory: defaultScorerFactory,
		scorer:        nil,
		processors:    sync.Map{},
	}

	for _, opt := range opts {
		opt(s)
	}

	s.scorer = s.scorerFactory()

	return s
}

// withIndexLoader sets a custom index loader for the search service.
//
// Takes loader (SearchIndexLoaderPort) which provides the index loading behaviour.
//
// Returns SearchServiceOption which sets up the search service to use the given loader.
func withIndexLoader(loader SearchIndexLoaderPort) SearchServiceOption {
	return func(s *searchService) {
		s.indexLoader = loader
	}
}

// withItemsLoader sets a custom items loader for the search service.
//
// Takes loader (CollectionItemsLoaderPort) which provides the items loading behaviour.
//
// Returns SearchServiceOption which configures the service with the given loader.
func withItemsLoader(loader CollectionItemsLoaderPort) SearchServiceOption {
	return func(s *searchService) {
		s.itemsLoader = loader
	}
}

// withQueryProcessorFactory sets a custom query processor factory.
//
// Takes factory (queryProcessorFactory) which creates query processors for search
// operations.
//
// Returns SearchServiceOption which configures the search service to use the given
// factory.
func withQueryProcessorFactory(factory queryProcessorFactory) SearchServiceOption {
	return func(s *searchService) {
		s.queryFactory = factory
	}
}

// withScorerFactory sets a custom scorer factory for the search service.
//
// Takes factory (scorerFactory) which provides the scoring logic.
//
// Returns SearchServiceOption which configures the search service.
func withScorerFactory(factory scorerFactory) SearchServiceOption {
	return func(s *searchService) {
		s.scorerFactory = factory
	}
}

// buildSearchDTO converts a SearchConfig to its DTO form for search operations.
//
// Takes config (SearchConfig) which specifies the search parameters.
//
// Returns search_dto.SearchConfig which is the DTO with fuzzy matching enabled.
func buildSearchDTO(config SearchConfig) search_dto.SearchConfig {
	return search_dto.SearchConfig{
		Query:                    config.Query,
		Fields:                   config.Fields,
		FuzzyThreshold:           config.FuzzyThreshold,
		Limit:                    config.Limit,
		Offset:                   config.Offset,
		MinScore:                 config.MinScore,
		CaseSensitive:            config.CaseSensitive,
		EnableFuzzyFallback:      true,
		FuzzySimilarityThreshold: defaultFuzzySimilarityThreshold,
		FuzzyMaxResults:          defaultFuzzyMaxResults,
	}
}

// WithSearchQueryLimits bounds the queries the search service accepts.
//
// Non-positive limits use the defaults.
//
// Takes maxQueryBytes (int) which limits the raw query length in bytes.
// Takes maxQueryTerms (int) which limits the number of terms after analysis.
//
// Returns SearchServiceOption which configures the query processors.
func WithSearchQueryLimits(maxQueryBytes, maxQueryTerms int) SearchServiceOption {
	return withQueryProcessorFactory(func(reader search_domain.IndexReaderPort) search_domain.QueryProcessorPort {
		return search_domain.NewQueryProcessorForIndex(reader,
			search_domain.WithMaxQueryBytes(maxQueryBytes),
			search_domain.WithMaxQueryTerms(maxQueryTerms))
	})
}

// defaultQueryProcessorFactory creates a QueryProcessor for the given index reader.
//
// Takes reader (search_domain.IndexReaderPort) which provides access to the search index.
//
// Returns search_domain.QueryProcessorPort which processes queries against the index.
func defaultQueryProcessorFactory(reader search_domain.IndexReaderPort) search_domain.QueryProcessorPort {
	return search_domain.NewQueryProcessorForIndex(reader)
}

// defaultScorerFactory creates a BM25 scorer with default settings.
//
// Returns search_domain.ScorerPort which is a scorer using the default BM25 settings.
func defaultScorerFactory() search_domain.ScorerPort {
	return search_domain.NewBM25Scorer(0, 0)
}

// newDefaultCollectionItemsLoader creates a CollectionItemsLoaderPort that uses the
// default global functions for loading.
//
// Returns CollectionItemsLoaderPort which provides collection loading using the standard
// global implementations.
func newDefaultCollectionItemsLoader() CollectionItemsLoaderPort {
	return &defaultCollectionItemsLoader{}
}

// hydrateSearchResults adds item metadata to ranked documents by slug.
//
// Matches whose slugs are missing from the collection are skipped.
//
// Takes collectionName (string) which identifies the collection.
// Takes queryResults ([]search_domain.QueryResult) which holds the ranked documents.
// Takes reader (search_domain.IndexReaderPort) which supplies each document's slug.
// Takes targetPageData (map[string]any) which filters results to a single page when not
// nil.
//
// Returns []SearchResult which holds matching items in their original rank order.
// Returns error when a document or its item cannot be read.
func (s *searchService) hydrateSearchResults(
	ctx context.Context,
	collectionName string,
	queryResults []search_domain.QueryResult,
	reader search_domain.IndexReaderPort,
	targetPageData map[string]any,
) ([]SearchResult, error) {
	results := make([]SearchResult, 0, len(queryResults))

	for _, queryResult := range queryResults {
		document, err := reader.GetDocMetadata(queryResult.DocumentID)
		if err != nil {
			return nil, fmt.Errorf("reading search document %d: %w", queryResult.DocumentID, err)
		}

		item, err := s.itemsLoader.GetItemMetadata(ctx, collectionName, document.Slug)
		if errors.Is(err, errSlugNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("fetching collection item %q for hydration: %w", document.Slug, err)
		}
		if item == nil {
			item = collection_dto.MetadataMap(nil)
		}

		if targetPageData != nil && !matchesTargetPage(item, targetPageData) {
			continue
		}

		results = append(results, SearchResult{
			Item:        item,
			FieldScores: queryResult.FieldScores,
			Score:       queryResult.Score,
		})
	}

	return results, nil
}

// matchesTargetPage checks if an item matches the target page by comparing their URLs.
//
// Takes item (collection_dto.ItemMetadata) which reads the item data with its URL.
// Takes targetPageData (map[string]any) which contains the target page data with its URL.
//
// Returns bool which reports whether both URL strings are present and equal.
func matchesTargetPage(item collection_dto.ItemMetadata, targetPageData map[string]any) bool {
	targetURL, ok := pageURL(collection_dto.MetadataMap(targetPageData))
	if !ok {
		return false
	}

	itemURL, ok := pageURL(item)
	if !ok {
		return false
	}

	return targetURL == itemURL
}

// pageURL looks for a string under "URL" before trying "url".
//
// Takes data (collection_dto.ItemMetadata) which reads the item or page data.
//
// Returns string which is the URL.
// Returns bool which is false when no URL string is present.
func pageURL(data collection_dto.ItemMetadata) (string, bool) {
	if url, ok := data.LookupString(collection_dto.MetaKeyURL); ok {
		return url, true
	}
	return data.LookupString(pageDataKeyURL)
}

// processorForReader returns the cached processor when it was built for reader.
//
// Takes cached (any) which is a value from the processor cache.
// Takes reader (search_domain.IndexReaderPort) which is the index being queried.
//
// Returns search_domain.QueryProcessorPort which is the cached processor.
// Returns bool which is false when the cached processor belongs to another reader.
func processorForReader(cached any, reader search_domain.IndexReaderPort) (search_domain.QueryProcessorPort, bool) {
	entry, ok := cached.(cachedProcessor)
	if !ok || entry.reader != reader {
		return nil, false
	}
	return entry.processor, true
}
