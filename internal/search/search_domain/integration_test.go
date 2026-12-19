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
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/search/search_adapters"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
)

func TestIntegration_EndToEnd_FastMode(t *testing.T) {
	t.Parallel()

	testDocuments := []collection_dto.ContentItem{
		{
			URL: "/golang-tutorial",
			Metadata: map[string]any{
				"title":       "Introduction to Go Programming",
				"description": "Learn the basics of Go programming language",
			},
			RawContent: "Go is a statically typed, compiled programming language designed at Google.",
		},
		{
			URL: "/python-guide",
			Metadata: map[string]any{
				"title":       "Python for Beginners",
				"description": "Start your journey with Python",
			},
			RawContent: "Python is an interpreted, high-level programming language.",
		},
	}

	builder := search_domain.NewIndexBuilder(search_adapters.NewPeriwinkleIndexEncoder())
	config := search_domain.DefaultIndexBuildConfig()
	config.AnalysisMode = search_dto.SearchModeFast

	indexData, err := builder.BuildIndex(
		context.Background(),
		"test-collection",
		testDocuments,
		search_dto.SearchModeFast,
		config,
	)
	require.NoError(t, err)

	require.NotEmpty(t, indexData, "index data")

	reader := search_adapters.NewPeriwinkleIndexReader()
	require.NoError(t, reader.LoadIndex(indexData), "loading index")

	corpusStats := reader.GetCorpusStats()
	assert.EqualValues(t, len(testDocuments), corpusStats.TotalDocuments, "document count")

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
		"programming",
		reader,
		scorer,
		searchConfig,
	)
	require.NoError(t, err)

	assert.NotEmpty(t, results, "results for 'programming'")

	for i := 1; i < len(results); i++ {
		assert.LessOrEqual(t, results[i].Score, results[i-1].Score, "result %d is ranked above a better result", i)
	}
}

func TestIntegration_IndexBuilder_MultipleDocuments(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name             string
		docs             []collection_dto.ContentItem
		validateTerms    []string
		expectedMinVocab uint32
		expectedDocCount uint32
	}{
		{
			name: "single document",
			docs: []collection_dto.ContentItem{
				{
					URL: "/test",
					Metadata: map[string]any{
						"title": "Test Document",
					},
					RawContent: "This is a test document with some content.",
				},
			},
			expectedMinVocab: 3,
			expectedDocCount: 1,
			validateTerms:    []string{"test", "document"},
		},
		{
			name: "multiple documents",
			docs: []collection_dto.ContentItem{
				{
					URL: "/doc1",
					Metadata: map[string]any{
						"title": "First Document",
					},
					RawContent: "Content of the first document.",
				},
				{
					URL: "/doc2",
					Metadata: map[string]any{
						"title": "Second Document",
					},
					RawContent: "Content of the second document.",
				},
			},
			expectedMinVocab: 3,
			expectedDocCount: 2,
			validateTerms:    []string{"first", "second", "document"},
		},
		{
			name: "empty documents",
			docs: []collection_dto.ContentItem{
				{
					URL:        "/empty",
					Metadata:   map[string]any{},
					RawContent: "",
				},
			},
			expectedMinVocab: 0,
			expectedDocCount: 1,
			validateTerms:    []string{},
		},
	}

	builder := search_domain.NewIndexBuilder(search_adapters.NewPeriwinkleIndexEncoder())
	config := search_domain.DefaultIndexBuildConfig()

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			indexData, err := builder.BuildIndex(
				context.Background(),
				"test-collection",
				tc.docs,
				search_dto.SearchModeFast,
				config,
			)
			require.NoError(t, err)

			reader := search_adapters.NewPeriwinkleIndexReader()
			require.NoError(t, reader.LoadIndex(indexData), "loading index")

			stats := reader.GetCorpusStats()
			assert.Equal(t, tc.expectedDocCount, stats.TotalDocuments, "document count")

			for _, term := range tc.validateTerms {
				postings, _, err := reader.GetTermPostings(term)
				assert.NoError(t, err, "term %q", term)
				assert.NotEmpty(t, postings, "term %q must be in the index", term)
			}
		})
	}
}

func TestIntegration_QueryProcessor_Search(t *testing.T) {
	t.Parallel()

	docs := []collection_dto.ContentItem{
		{
			URL: "/go-tutorial",
			Metadata: map[string]any{
				"title": "Go Programming Tutorial",
			},
			RawContent: "Learn Go programming with examples.",
		},
		{
			URL: "/python-basics",
			Metadata: map[string]any{
				"title": "Python Basics",
			},
			RawContent: "Python programming fundamentals.",
		},
	}

	builder := search_domain.NewIndexBuilder(search_adapters.NewPeriwinkleIndexEncoder())
	config := search_domain.DefaultIndexBuildConfig()

	indexData, err := builder.BuildIndex(
		context.Background(),
		"test",
		docs,
		search_dto.SearchModeFast,
		config,
	)
	require.NoError(t, err)

	reader := search_adapters.NewPeriwinkleIndexReader()
	require.NoError(t, reader.LoadIndex(indexData), "loading index")

	processor := search_domain.NewQueryProcessorForIndex(reader)
	scorer := search_domain.NewBM25Scorer(search_domain.BM25DefaultK1, search_domain.BM25DefaultB)

	testCases := []struct {
		name       string
		query      string
		minResults int
		maxResults int
	}{
		{
			name:       "single term",
			query:      "programming",
			minResults: 1,
			maxResults: 2,
		},
		{
			name:       "no results",
			query:      "quantum",
			minResults: 0,
			maxResults: 0,
		},
		{
			name:       "empty query",
			query:      "",
			minResults: 0,
			maxResults: 0,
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
				Limit: 10,
			}

			results, err := processor.Search(
				context.Background(),
				tc.query,
				reader,
				scorer,
				searchConfig,
			)
			require.NoError(t, err)

			assert.GreaterOrEqual(t, len(results), tc.minResults, "result count")
			assert.LessOrEqual(t, len(results), tc.maxResults, "result count")
		})
	}
}

func TestIntegration_ContextCancellation(t *testing.T) {
	t.Parallel()

	docs := make([]collection_dto.ContentItem, 100)
	for i := range 100 {
		docs[i] = collection_dto.ContentItem{
			URL:        "/doc",
			Metadata:   map[string]any{"title": "Test"},
			RawContent: "Content",
		}
	}

	builder := search_domain.NewIndexBuilder(search_adapters.NewPeriwinkleIndexEncoder())
	config := search_domain.DefaultIndexBuildConfig()

	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(fmt.Errorf("test: simulating cancelled context"))

	_, err := builder.BuildIndex(ctx, "test", docs, search_dto.SearchModeFast, config)
	assert.Error(t, err)
}

func TestIntegration_RepeatedQueryReturnsTheSameOrder(t *testing.T) {
	t.Parallel()

	docs := make([]collection_dto.ContentItem, 0, 12)
	for index := range 12 {
		docs = append(docs, collection_dto.ContentItem{
			URL:        fmt.Sprintf("/docs/routing-%02d", index),
			Metadata:   map[string]any{"title": "Routing guide"},
			RawContent: "Routing and route matching for pages.",
		})
	}
	builder := search_domain.NewIndexBuilder(search_adapters.NewPeriwinkleIndexEncoder())
	indexData, err := builder.BuildIndex(t.Context(), "test", docs, search_dto.SearchModeSmart, search_domain.DefaultIndexBuildConfig())
	require.NoError(t, err, "building the index")
	reader := search_adapters.NewPeriwinkleIndexReader()
	require.NoError(t, reader.LoadIndex(indexData), "loading the index")
	searchConfig := search_dto.SearchConfig{
		Fields: []search_dto.SearchField{
			{Name: "title", Weight: search_domain.DefaultFieldWeightTitle},
			{Name: "content", Weight: search_domain.DefaultFieldWeightContent},
		},
		Limit: 4,
	}

	var first []uint32
	for run := range 200 {
		processor := search_domain.NewQueryProcessorForIndex(reader)
		scorer := search_domain.NewBM25Scorer(search_domain.BM25DefaultK1, search_domain.BM25DefaultB)
		results, searchErr := processor.Search(t.Context(), "routing", reader, scorer, searchConfig)
		require.NoError(t, searchErr, "run %d", run)
		ids := make([]uint32, 0, len(results))
		for _, result := range results {
			ids = append(ids, result.DocumentID)
		}
		if run == 0 {
			require.Len(t, ids, 4, "expected the top 4 of 12 tied documents")
			first = ids
			continue
		}
		require.Equal(t, first, ids, "run %d returned a different order from the first run", run)
	}
}
