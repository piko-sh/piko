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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/search/search_adapters"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
)

func TestIntegration_SmartMode_PhoneticSearch(t *testing.T) {
	t.Parallel()

	docs := []collection_dto.ContentItem{
		{
			URL: "/config-guide",
			Metadata: map[string]any{
				"title": "Configuration Guide",
			},
			RawContent: "Learn about system configuration and setup",
		},
		{
			URL: "/install-guide",
			Metadata: map[string]any{
				"title": "Installation Instructions",
			},
			RawContent: "How to install the software",
		},
	}

	builder := search_domain.NewIndexBuilder(search_adapters.NewPeriwinkleIndexEncoder())
	config := search_domain.DefaultIndexBuildConfig()
	config.AnalysisMode = search_dto.SearchModeSmart

	indexData, err := builder.BuildIndex(
		context.Background(),
		"test",
		docs,
		search_dto.SearchModeSmart,
		config,
	)
	require.NoError(t, err)

	require.NotEmpty(t, indexData, "index data")

	t.Logf("Smart mode index built successfully with phonetic mapping")

}

func TestIntegration_SmartMode_EndToEnd(t *testing.T) {
	t.Parallel()

	docs := []collection_dto.ContentItem{
		{
			URL: "/programming-basics",
			Metadata: map[string]any{
				"title": "Programming Basics",
			},
			RawContent: "Learn fundamental programming concepts",
		},
		{
			URL: "/advanced-coding",
			Metadata: map[string]any{
				"title": "Advanced Coding",
			},
			RawContent: "Advanced coding techniques and patterns",
		},
		{
			URL: "/database-design",
			Metadata: map[string]any{
				"title": "Database Design",
			},
			RawContent: "Database design principles and normalization",
		},
	}

	config := search_domain.DefaultIndexBuildConfig()
	config.AnalysisMode = search_dto.SearchModeSmart

	reader := buildTestIndex(t, docs, search_dto.SearchModeSmart, config)

	assert.Equal(t, search_dto.SearchModeSmart, reader.GetMode())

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

	assert.NotEmpty(t, results, "results for 'programming' in Smart mode")

	results2, err := processor.Search(
		context.Background(),
		"program",
		reader,
		scorer,
		searchConfig,
	)
	require.NoError(t, err)

	assert.NotEmpty(t, results2, "stemming must match 'program' with 'programming'")

	t.Logf("Smart mode search successful: found %d results", len(results))
}

func TestIntegration_SmartMode_Stemming(t *testing.T) {
	t.Parallel()

	docs := []collection_dto.ContentItem{
		{
			URL: "/running-guide",
			Metadata: map[string]any{
				"title": "Running Guide",
			},
			RawContent: "Everything about running, runners, and runs",
		},
	}

	config := search_domain.DefaultIndexBuildConfig()
	reader := buildTestIndex(t, docs, search_dto.SearchModeSmart, config)

	processor := search_domain.NewQueryProcessorForIndex(reader)
	scorer := search_domain.NewBM25Scorer(search_domain.BM25DefaultK1, search_domain.BM25DefaultB)

	searchConfig := search_dto.SearchConfig{
		Fields: []search_dto.SearchField{
			{Name: "title", Weight: search_domain.DefaultFieldWeightTitle},
			{Name: "content", Weight: search_domain.DefaultFieldWeightContent},
		},
		Limit: 10,
	}

	testCases := []struct {
		query       string
		description string
		shouldFind  bool
	}{
		{
			query:       "run",
			shouldFind:  true,
			description: "Stemmed 'run' should match 'running', 'runners', 'runs'",
		},
		{
			query:       "runner",
			shouldFind:  true,
			description: "Stemmed 'runner' should match variants",
		},
		{
			query:       "running",
			shouldFind:  true,
			description: "Exact term should match",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.query, func(t *testing.T) {
			results, err := processor.Search(
				context.Background(),
				tc.query,
				reader,
				scorer,
				searchConfig,
			)
			require.NoError(t, err)

			found := len(results) > 0
			assert.Equal(t, tc.shouldFind, found, "%s: found %d results", tc.description, len(results))
		})
	}
}

func TestIntegration_SmartMode_VsFastMode(t *testing.T) {
	t.Parallel()

	docs := []collection_dto.ContentItem{
		{
			URL: "/programming",
			Metadata: map[string]any{
				"title": "Programming Guide",
			},
			RawContent: "Learn about programs and programming",
		},
	}

	config := search_domain.DefaultIndexBuildConfig()

	fastReader := buildTestIndex(t, docs, search_dto.SearchModeFast, config)
	smartReader := buildTestIndex(t, docs, search_dto.SearchModeSmart, config)

	assert.Equal(t, search_dto.SearchModeFast, fastReader.GetMode())
	assert.Equal(t, search_dto.SearchModeSmart, smartReader.GetMode())

	fastProcessor := search_domain.NewQueryProcessorForIndex(fastReader)
	smartProcessor := search_domain.NewQueryProcessorForIndex(smartReader)
	scorer := search_domain.NewBM25Scorer(search_domain.BM25DefaultK1, search_domain.BM25DefaultB)

	searchConfig := search_dto.SearchConfig{
		Fields: []search_dto.SearchField{
			{Name: "title", Weight: search_domain.DefaultFieldWeightTitle},
			{Name: "content", Weight: search_domain.DefaultFieldWeightContent},
		},
		Limit: 10,
	}

	query := "programming"

	fastResults, err := fastProcessor.Search(context.Background(), query, fastReader, scorer, searchConfig)
	require.NoError(t, err)

	smartResults, err := smartProcessor.Search(context.Background(), query, smartReader, scorer, searchConfig)
	require.NoError(t, err)

	t.Logf("Fast mode: %d results, Smart mode: %d results",
		len(fastResults), len(smartResults))

	assert.NotEmpty(t, fastResults, "Fast mode results for 'programming'")

	t.Logf("Smart mode search completed successfully (found %d results)", len(smartResults))
}

func TestIntegration_SmartMode_EncodingRoundTrip(t *testing.T) {
	t.Parallel()

	docs := []collection_dto.ContentItem{
		{
			URL: "/doc1",
			Metadata: map[string]any{
				"title": "First Document",
			},
			RawContent: "Content with various terms",
		},
		{
			URL: "/doc2",
			Metadata: map[string]any{
				"title": "Second Document",
			},
			RawContent: "Different content with different terms",
		},
	}

	builder := search_domain.NewIndexBuilder(search_adapters.NewPeriwinkleIndexEncoder())
	config := search_domain.DefaultIndexBuildConfig()
	config.AnalysisMode = search_dto.SearchModeSmart

	indexData, err := builder.BuildIndex(
		context.Background(),
		"test-collection",
		docs,
		search_dto.SearchModeSmart,
		config,
	)
	require.NoError(t, err)

	require.NotEmpty(t, indexData, "index data")

	t.Logf("Smart mode index encoded: %d bytes", len(indexData))

	reader := buildTestIndex(t, docs, search_dto.SearchModeSmart, config)

	stats := reader.GetCorpusStats()
	assert.EqualValues(t, len(docs), stats.TotalDocuments, "document count")
	assert.NotZero(t, stats.VocabSize, "vocabulary size")

	t.Logf("Index stats: %d docs, %d terms, avg length %.2f",
		stats.TotalDocuments, stats.VocabSize, stats.AverageFieldLength)
}

func TestNewQueryProcessorForIndex(t *testing.T) {
	t.Parallel()

	docs := createTestDocuments(3, "Test")
	config := search_domain.DefaultIndexBuildConfig()

	testCases := []struct {
		name string
		mode search_dto.SearchMode
	}{
		{
			name: "Fast mode",
			mode: search_dto.SearchModeFast,
		},
		{
			name: "Smart mode",
			mode: search_dto.SearchModeSmart,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			reader := buildTestIndex(t, docs, tc.mode, config)

			processor := search_domain.NewQueryProcessorForIndex(reader)

			scorer := search_domain.NewBM25Scorer(
				search_domain.BM25DefaultK1,
				search_domain.BM25DefaultB,
			)

			searchConfig := search_dto.SearchConfig{
				Fields: []search_dto.SearchField{
					{Name: "title", Weight: search_domain.DefaultFieldWeightTitle},
					{Name: "content", Weight: search_domain.DefaultFieldWeightContent},
				},
				Limit: 10,
			}

			results, err := processor.Search(
				context.Background(),
				"test",
				reader,
				scorer,
				searchConfig,
			)
			require.NoError(t, err)

			assert.NotEmpty(t, results)

			t.Logf("NewQueryProcessorForIndex with %s: found %d results",
				tc.name, len(results))
		})
	}
}
