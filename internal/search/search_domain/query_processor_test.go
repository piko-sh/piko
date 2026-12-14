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

package search_domain_test

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/search/search_adapters"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
)

const (
	determinismRepeats          = 12
	determinismMaximumDocuments = 24
)

var (
	determinismVocabulary = []string{
		"routing", "router", "route", "routes", "rooting", "render", "renderer", "rendering",
		"template", "templates", "partial", "partials", "cache", "caches", "cached", "search",
	}
)

type rankedResult struct {
	route string
	score float64
}

func TestQueryProcessor_Pagination_EdgeCases(t *testing.T) {
	t.Parallel()

	docs := createTestDocuments(15, "Test")

	config := search_domain.DefaultIndexBuildConfig()
	reader := buildTestIndex(t, docs, search_dto.SearchModeFast, config)

	processor := search_domain.NewQueryProcessorForIndex(reader)
	scorer := search_domain.NewBM25Scorer(search_domain.BM25DefaultK1, search_domain.BM25DefaultB)

	testCases := []struct {
		name          string
		description   string
		limit         int
		offset        int
		expectedCount int
	}{
		{
			name:          "no pagination returns all results",
			limit:         0,
			offset:        0,
			expectedCount: 15,
			description:   "Should return all matching documents",
		},
		{
			name:          "limit trims results",
			limit:         5,
			offset:        0,
			expectedCount: 5,
			description:   "Should return only first 5 results",
		},
		{
			name:          "offset skips results",
			limit:         0,
			offset:        5,
			expectedCount: 10,
			description:   "Should skip first 5 and return remaining 10",
		},
		{
			name:          "offset beyond results returns empty",
			limit:         10,
			offset:        20,
			expectedCount: 0,
			description:   "Should return empty when offset exceeds result count",
		},
		{
			name:          "offset at boundary",
			limit:         10,
			offset:        15,
			expectedCount: 0,
			description:   "Should return empty when offset equals result count",
		},
		{
			name:          "limit + offset combination",
			limit:         3,
			offset:        2,
			expectedCount: 3,
			description:   "Should skip 2 and return 3",
		},
		{
			name:          "large limit returns all available",
			limit:         100,
			offset:        0,
			expectedCount: 15,
			description:   "Should return all 15 when limit exceeds available",
		},
		{
			name:          "offset near end with limit",
			limit:         10,
			offset:        12,
			expectedCount: 3,
			description:   "Should return remaining 3 documents",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			searchConfig := search_dto.SearchConfig{
				Fields: []search_dto.SearchField{
					{Name: "title", Weight: search_domain.DefaultFieldWeightTitle},
					{Name: "content", Weight: search_domain.DefaultFieldWeightContent},
				},
				Limit:  tc.limit,
				Offset: tc.offset,
			}

			results, err := processor.Search(
				context.Background(),
				"document",
				reader,
				scorer,
				searchConfig,
			)
			require.NoError(t, err)

			assert.Len(t, results, tc.expectedCount, tc.description)
		})
	}
}

func TestQueryProcessor_MinScoreFilter(t *testing.T) {
	t.Parallel()

	docs := []collection_dto.ContentItem{
		{
			URL: "/highly-relevant",
			Metadata: map[string]any{
				"title": "Programming Programming Programming",
			},
			RawContent: "Programming is about programming and more programming",
		},
		{
			URL: "/somewhat-relevant",
			Metadata: map[string]any{
				"title": "Introduction to Programming",
			},
			RawContent: "This is a basic introduction",
		},
		{
			URL: "/barely-relevant",
			Metadata: map[string]any{
				"title": "Random Topic",
			},
			RawContent: "This document mentions programming once",
		},
	}

	config := search_domain.DefaultIndexBuildConfig()
	reader := buildTestIndex(t, docs, search_dto.SearchModeFast, config)

	processor := search_domain.NewQueryProcessorForIndex(reader)
	scorer := search_domain.NewBM25Scorer(search_domain.BM25DefaultK1, search_domain.BM25DefaultB)

	baselineConfig := search_dto.SearchConfig{
		Fields: []search_dto.SearchField{
			{Name: "title", Weight: search_domain.DefaultFieldWeightTitle},
			{Name: "content", Weight: search_domain.DefaultFieldWeightContent},
		},
		MinScore: 0.0,
		Limit:    10,
	}

	baselineResults, err := processor.Search(
		context.Background(),
		"programming",
		reader,
		scorer,
		baselineConfig,
	)
	require.NoError(t, err)

	require.GreaterOrEqual(t, len(baselineResults), 2, "the test needs at least two results")

	t.Logf("Baseline search found %d results", len(baselineResults))
	for i, result := range baselineResults {
		t.Logf("  Result %d: DocumentID=%d, Score=%.4f", i, result.DocumentID, result.Score)
	}

	highScoreConfig := search_dto.SearchConfig{
		Fields: []search_dto.SearchField{
			{Name: "title", Weight: search_domain.DefaultFieldWeightTitle},
			{Name: "content", Weight: search_domain.DefaultFieldWeightContent},
		},
		MinScore: 1000.0,
		Limit:    10,
	}

	highScoreResults, err := processor.Search(
		context.Background(),
		"programming",
		reader,
		scorer,
		highScoreConfig,
	)
	require.NoError(t, err)

	assert.LessOrEqual(t, len(highScoreResults), len(baselineResults), "a high MinScore must not add results")

	t.Logf("MinScore filtering: baseline=%d results, high_threshold=%d results",
		len(baselineResults), len(highScoreResults))
}

func TestIndexBuilder_LanguageDetection(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name             string
		metadata         map[string]any
		expectedLanguage string
		description      string
	}{
		{
			name: "explicit language field",
			metadata: map[string]any{
				"title":    "Test Document",
				"language": "spanish",
			},
			expectedLanguage: "spanish",
			description:      "Should use explicit language field",
		},
		{
			name: "lang field (HTML style)",
			metadata: map[string]any{
				"title": "Test Document",
				"lang":  "french",
			},
			expectedLanguage: "french",
			description:      "Should use lang field",
		},
		{
			name: "locale field with language extraction",
			metadata: map[string]any{
				"title":  "Test Document",
				"locale": "es-ES",
			},
			expectedLanguage: "spanish",
			description:      "Should extract language from locale",
		},
		{
			name: "locale field french",
			metadata: map[string]any{
				"title":  "Test Document",
				"locale": "fr-FR",
			},
			expectedLanguage: "french",
			description:      "Should extract French from locale",
		},
		{
			name: "no language defaults to english",
			metadata: map[string]any{
				"title": "Test Document",
			},
			expectedLanguage: "english",
			description:      "Should default to English when no language specified",
		},
		{
			name: "empty language field defaults to english",
			metadata: map[string]any{
				"title":    "Test Document",
				"language": "",
			},
			expectedLanguage: "english",
			description:      "Should default to English when language is empty",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			docs := []collection_dto.ContentItem{
				createTestDocWithMetadata("/test", tc.metadata, "Some test content"),
			}

			config := search_domain.DefaultIndexBuildConfig()
			config.Language = ""

			reader := buildTestIndex(t, docs, search_dto.SearchModeFast, config)

			actualLanguage := reader.GetLanguage()
			assert.Equal(t, tc.expectedLanguage, actualLanguage, tc.description)
		})
	}
}

func TestIndexBuilder_FieldWeight_EdgeCases(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		fieldWeights map[string]float64
		name         string
		description  string
		shouldWork   bool
	}{
		{
			name: "zero weight should fallback",
			fieldWeights: map[string]float64{
				"title":   0.0,
				"content": 1.0,
			},
			shouldWork:  true,
			description: "Zero weight should fallback to 1",
		},
		{
			name: "negative weight should fallback",
			fieldWeights: map[string]float64{
				"title":   -1.0,
				"content": 1.0,
			},
			shouldWork:  true,
			description: "Negative weight should fallback to 1",
		},
		{
			name: "very high weight",
			fieldWeights: map[string]float64{
				"title":   100.0,
				"content": 1.0,
			},
			shouldWork:  true,
			description: "Very high weight should work",
		},
		{
			name: "fractional weight",
			fieldWeights: map[string]float64{
				"title":   0.5,
				"content": 1.0,
			},
			shouldWork:  true,
			description: "Fractional weight should work",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			docs := []collection_dto.ContentItem{{
				URL: "/test",
				Metadata: map[string]any{
					"title": "Important Title",
				},
				RawContent: "Some content here",
			}}

			builder := search_domain.NewIndexBuilder(search_adapters.NewPeriwinkleIndexEncoder())
			config := search_domain.DefaultIndexBuildConfig()
			config.FieldWeights = tc.fieldWeights

			_, err := builder.BuildIndex(
				context.Background(),
				"test",
				docs,
				search_dto.SearchModeFast,
				config,
			)

			if tc.shouldWork {
				assert.NoError(t, err, tc.description)
			} else {
				assert.Error(t, err, tc.description)
			}
		})
	}
}

func TestIndexBuilder_PlainContentField(t *testing.T) {
	t.Parallel()

	docs := []collection_dto.ContentItem{{
		URL: "/test",
		Metadata: map[string]any{
			"title": "Test Title",
		},
		PlainContent: "This is plain content that should be indexed as body text",
	}}

	config := search_domain.DefaultIndexBuildConfig()
	reader := buildTestIndex(t, docs, search_dto.SearchModeFast, config)

	processor := search_domain.NewQueryProcessorForIndex(reader)
	scorer := search_domain.NewBM25Scorer(search_domain.BM25DefaultK1, search_domain.BM25DefaultB)

	searchConfig := search_dto.SearchConfig{
		Fields: []search_dto.SearchField{
			{Name: "title", Weight: search_domain.DefaultFieldWeightTitle},
			{Name: "content", Weight: search_domain.DefaultFieldWeightContent},
		},
		Limit: 10,
	}

	results, err := processor.Search(
		context.Background(),
		"plain",
		reader,
		scorer,
		searchConfig,
	)
	require.NoError(t, err)

	require.NotEmpty(t, results, "the document with plain content must be found")
	assert.Equal(t, uint32(0), results[0].DocumentID)
}

func generateDeterminismCorpus(seed uint64) []collection_dto.ContentItem {
	random := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	count := random.IntN(determinismMaximumDocuments) + 2
	documents := make([]collection_dto.ContentItem, 0, count)
	for index := range count {
		words := make([]string, random.IntN(12)+3)
		for wordIndex := range words {
			words[wordIndex] = determinismVocabulary[random.IntN(len(determinismVocabulary))]
		}
		if index > 0 && random.IntN(3) == 0 {
			documents = append(documents, collection_dto.ContentItem{
				URL:        fmt.Sprintf("/docs/%02d", index),
				Metadata:   documents[index-1].Metadata,
				RawContent: documents[index-1].RawContent,
			})
			continue
		}
		documents = append(documents, collection_dto.ContentItem{
			URL:        fmt.Sprintf("/docs/%02d", index),
			Metadata:   map[string]any{"title": strings.Join(words[:len(words)/2+1], " ")},
			RawContent: strings.Join(words, " "),
		})
	}
	return documents
}

func searchRanked(
	t *testing.T,
	documents []collection_dto.ContentItem,
	mode search_dto.SearchMode,
	config search_dto.SearchConfig,
	query string,
) []rankedResult {
	t.Helper()
	reader := buildTestIndex(t, documents, mode, search_domain.DefaultIndexBuildConfig())
	results := runRankedQuery(t, reader, config, query)
	return results
}

func runRankedQuery(t *testing.T, reader search_domain.IndexReaderPort, config search_dto.SearchConfig, query string) []rankedResult {
	t.Helper()
	processor := search_domain.NewQueryProcessorForIndex(reader)
	scorer := search_domain.NewBM25Scorer(search_domain.BM25DefaultK1, search_domain.BM25DefaultB)
	results, err := processor.Search(context.Background(), query, reader, scorer, config)
	require.NoError(t, err)
	ranked := make([]rankedResult, 0, len(results))
	for _, result := range results {
		metadata, metadataErr := reader.GetDocMetadata(result.DocumentID)
		require.NoError(t, metadataErr)
		ranked = append(ranked, rankedResult{route: metadata.Route, score: result.Score})
	}
	return ranked
}

func scoresByRoute(results []rankedResult) map[string]float64 {
	scores := make(map[string]float64, len(results))
	for _, result := range results {
		scores[result.route] = result.score
	}
	return scores
}

func rankedScores(results []rankedResult) []float64 {
	scores := make([]float64, 0, len(results))
	for _, result := range results {
		scores = append(scores, result.score)
	}
	return scores
}

func assertSearchIsDeterministic(t *testing.T, seed uint64, query string, smart bool, limit int) []rankedResult {
	t.Helper()
	documents := generateDeterminismCorpus(seed)
	mode := search_dto.SearchModeFast
	if smart {
		mode = search_dto.SearchModeSmart
	}
	config := search_dto.SearchConfig{
		Fields: []search_dto.SearchField{
			{Name: "title", Weight: search_domain.DefaultFieldWeightTitle},
			{Name: "content", Weight: search_domain.DefaultFieldWeightContent},
		},
		Limit:                    limit,
		EnableFuzzyFallback:      smart,
		FuzzySimilarityThreshold: 0.6,
		FuzzyMaxResults:          3,
	}

	reader := buildTestIndex(t, documents, mode, search_domain.DefaultIndexBuildConfig())
	first := runRankedQuery(t, reader, config, query)
	for range determinismRepeats {
		require.Equal(t, first, runRankedQuery(t, reader, config, query), "a repeated query must return the same ranking")
	}

	unlimited := config
	unlimited.Limit = 0
	unshuffled := searchRanked(t, documents, mode, unlimited, query)
	shuffled := slices.Clone(documents)
	rand.New(rand.NewPCG(seed, ^seed)).Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	reordered := searchRanked(t, shuffled, mode, unlimited, query)

	assert.Equal(t, scoresByRoute(unshuffled), scoresByRoute(reordered), "a document's score must not depend on the order the corpus was indexed in")
	assert.True(t, slices.IsSortedFunc(rankedScores(reordered), func(a, b float64) int { return cmp.Compare(b, a) }), "results must be ranked by descending score")
	return first
}

func TestQueryProcessor_SearchIsDeterministic(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		query string
		seed  uint64
		limit int
		smart bool
	}{
		{name: "single term over tied documents", query: "routing", seed: 1, limit: 4},
		{name: "several terms summed in a fixed order", query: "render cache routing template partial", seed: 2, limit: 5},
		{name: "repeated terms", query: "cache cache routing cache", seed: 3, limit: 3},
		{name: "fuzzy fallback with similarity ties", query: "rooter rendr", seed: 4, limit: 2, smart: true},
		{name: "smart mode without a limit", query: "templat partials cached", seed: 5, smart: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.NotEmpty(t, assertSearchIsDeterministic(t, testCase.seed, testCase.query, testCase.smart, testCase.limit), "the query must match documents for the check to mean anything")
		})
	}
}

func FuzzQueryProcessor_SearchIsDeterministic(f *testing.F) {
	f.Add(uint64(1), "routing", false, uint8(4))
	f.Add(uint64(2), "render cache routing template partial", false, uint8(5))
	f.Add(uint64(3), "cache cache routing cache", false, uint8(3))
	f.Add(uint64(4), "rooter rendr", true, uint8(2))
	f.Add(uint64(5), "templat partials cached", true, uint8(0))
	f.Add(uint64(6), "Route-ROUTES   routers!", true, uint8(1))
	f.Add(uint64(7), "", false, uint8(0))

	f.Fuzz(func(t *testing.T, seed uint64, query string, smart bool, limit uint8) {
		if len(query) > 256 {
			t.Skip("long queries add nothing over short ones")
		}
		_ = assertSearchIsDeterministic(t, seed, query, smart, int(limit%8))
	})
}

func TestCompareQueryResults_BreaksScoreTiesByDocumentID(t *testing.T) {
	t.Parallel()

	results := []search_domain.QueryResult{
		{DocumentID: 9, Score: 1.5},
		{DocumentID: 3, Score: 2.0},
		{DocumentID: 7, Score: 1.5},
		{DocumentID: 1, Score: 1.5},
	}
	for range 20 {
		shuffled := slices.Clone(results)
		slices.Reverse(shuffled)
		slices.SortFunc(shuffled, search_domain.CompareQueryResults)
		ids := make([]uint32, 0, len(shuffled))
		for _, result := range shuffled {
			ids = append(ids, result.DocumentID)
		}
		assert.Equal(t, []uint32{3, 1, 7, 9}, ids)
		results[0], results[2] = results[2], results[0]
	}
}

func TestQueryProcessor_RejectsQueriesOverTheLimits(t *testing.T) {
	t.Parallel()

	reader := buildTestIndex(t, createTestDocuments(3, "Limit"), search_dto.SearchModeFast, search_domain.DefaultIndexBuildConfig())
	scorer := search_domain.NewBM25Scorer(0, 0)
	config := search_dto.DefaultSearchConfig("")

	t.Run("too long", func(t *testing.T) {
		t.Parallel()
		processor := search_domain.NewQueryProcessorForIndex(reader, search_domain.WithMaxQueryBytes(8))
		_, err := processor.Search(t.Context(), "document content", reader, scorer, config)
		require.ErrorIs(t, err, search_domain.ErrQueryTooLong)
	})

	t.Run("too many terms", func(t *testing.T) {
		t.Parallel()
		processor := search_domain.NewQueryProcessorForIndex(reader, search_domain.WithMaxQueryTerms(1))
		_, err := processor.Search(t.Context(), "document content", reader, scorer, config)
		require.ErrorIs(t, err, search_domain.ErrTooManyQueryTerms)
	})

	t.Run("non-positive options keep defaults", func(t *testing.T) {
		t.Parallel()
		processor := search_domain.NewQueryProcessorForIndex(reader, search_domain.WithMaxQueryBytes(0), search_domain.WithMaxQueryTerms(-1), nil)
		results, err := processor.Search(t.Context(), "document", reader, scorer, config)
		require.NoError(t, err)
		assert.NotEmpty(t, results)
	})
}

func TestQueryProcessor_FuzzyFallbackFollowsConfig(t *testing.T) {
	t.Parallel()

	docs := []collection_dto.ContentItem{
		{URL: "/config", PlainContent: "configuration reference"},
	}
	reader := buildTestIndex(t, docs, search_dto.SearchModeSmart, search_domain.DefaultIndexBuildConfig())
	processor := search_domain.NewQueryProcessorForIndex(reader)
	scorer := search_domain.NewBM25Scorer(0, 0)

	disabled := search_dto.SearchConfig{EnableFuzzyFallback: false}
	results, err := processor.Search(t.Context(), "zzrefzz", reader, scorer, disabled)
	require.NoError(t, err)
	assert.Empty(t, results)

	enabled := search_dto.SearchConfig{EnableFuzzyFallback: true, FuzzySimilarityThreshold: 0.1, FuzzyMaxResults: 1}
	results, err = processor.Search(t.Context(), "zzrefzz", reader, scorer, enabled)
	require.NoError(t, err)
	assert.Len(t, results, 1)
}

func TestQueryProcessor_SearchWithExplanation(t *testing.T) {
	t.Parallel()

	reader := buildTestIndex(t, createTestDocuments(4, "Explain"), search_dto.SearchModeFast, search_domain.DefaultIndexBuildConfig())
	processor := search_domain.NewQueryProcessorForIndex(reader)
	scorer := search_domain.NewBM25Scorer(0, 0)

	results, explanations, err := processor.SearchWithExplanation(t.Context(), "explain", reader, scorer, search_dto.SearchConfig{Limit: 2})
	require.NoError(t, err)
	require.Len(t, results, 2)
	require.Len(t, explanations, 2)
	for index, explanation := range explanations {
		require.NotNil(t, explanation)
		assert.Equal(t, results[index].DocumentID, explanation.DocumentID)
	}

	_, _, err = processor.SearchWithExplanation(t.Context(), strings.Repeat("a ", search_domain.DefaultMaxQueryBytes), reader, scorer, search_dto.SearchConfig{})
	require.ErrorIs(t, err, search_domain.ErrQueryTooLong)
}

func TestRankAndPage(t *testing.T) {
	t.Parallel()

	results := make([]search_domain.QueryResult, 20)
	for index := range results {
		results[index] = search_domain.QueryResult{DocumentID: uint32(index), Score: float64(index % 7)}
	}
	reference := slices.Clone(results)
	slices.SortFunc(reference, func(a, b search_domain.QueryResult) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.DocumentID, b.DocumentID))
	})

	testCases := []struct {
		name   string
		want   []search_domain.QueryResult
		limit  int
		offset int
	}{
		{name: "no limit", limit: 0, offset: 0, want: reference},
		{name: "first page", limit: 3, offset: 0, want: reference[:3]},
		{name: "second page", limit: 3, offset: 3, want: reference[3:6]},
		{name: "offset past end", limit: 3, offset: 50, want: []search_domain.QueryResult{}},
		{name: "limit past end", limit: 30, offset: 15, want: reference[15:]},
		{name: "negative offset", limit: 2, offset: -4, want: reference[:2]},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			got := search_domain.RankAndPage(slices.Clone(results), testCase.limit, testCase.offset)
			assert.Equal(t, testCase.want, got)
		})
	}
}

func TestCancellableTermsStopsAfterCancel(t *testing.T) {
	t.Parallel()

	terms := make([]string, 5000)
	for index := range terms {
		terms[index] = fmt.Sprintf("term%d", index)
	}

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(fmt.Errorf("test: stop the scan"))

	seen := 0
	for range search_domain.CancellableTerms(ctx, slices.Values(terms)) {
		seen++
	}
	assert.Less(t, seen, len(terms))

	seen = 0
	for range search_domain.CancellableTerms(t.Context(), slices.Values(terms)) {
		seen++
		if seen == 3 {
			break
		}
	}
	assert.Equal(t, 3, seen)
}
