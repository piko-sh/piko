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

package search_domain

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/linguistics/linguistics_domain"
	"piko.sh/piko/internal/search/search_dto"
)

func TestIndexBuilder_NewIndexBuilder(t *testing.T) {
	builder := NewIndexBuilder(nil)

	require.NotNil(t, builder)
}

func TestIndexBuilder_detectLanguage(t *testing.T) {
	testCases := []struct {
		name         string
		wantLanguage string
		items        []collection_dto.ContentItem
	}{
		{
			name:         "empty items defaults to english",
			items:        []collection_dto.ContentItem{},
			wantLanguage: "english",
		},
		{
			name: "language from metadata field",
			items: []collection_dto.ContentItem{
				{
					URL: "/test",
					Metadata: map[string]any{
						"language": "spanish",
					},
				},
			},
			wantLanguage: "spanish",
		},
		{
			name: "lang from metadata field",
			items: []collection_dto.ContentItem{
				{
					URL: "/test",
					Metadata: map[string]any{
						"lang": "french",
					},
				},
			},
			wantLanguage: "french",
		},
		{
			name: "locale from metadata field extracts language",
			items: []collection_dto.ContentItem{
				{
					URL: "/test",
					Metadata: map[string]any{
						"locale": "es-ES",
					},
				},
			},
			wantLanguage: "spanish",
		},
		{
			name: "unknown language passes through (stemmer uses NoOpStemmer)",
			items: []collection_dto.ContentItem{
				{
					URL: "/test",
					Metadata: map[string]any{
						"language": "klingon",
					},
				},
			},
			wantLanguage: "klingon",
		},
		{
			name: "no language metadata defaults to english",
			items: []collection_dto.ContentItem{
				{
					URL: "/test",
					Metadata: map[string]any{
						"title": "Test",
					},
				},
			},
			wantLanguage: "english",
		},
		{
			name: "nil metadata defaults to english",
			items: []collection_dto.ContentItem{
				{
					URL:      "/test",
					Metadata: nil,
				},
			},
			wantLanguage: "english",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			builder := NewIndexBuilder(nil)
			language := builder.detectLanguage(tc.items)

			assert.Equal(t, tc.wantLanguage, language, "detectLanguage")
		})
	}
}

func TestMapLanguageCode(t *testing.T) {
	testCases := []struct {
		code         string
		wantLanguage string
	}{
		{
			code:         "en",
			wantLanguage: "english",
		},
		{
			code:         "es",
			wantLanguage: "spanish",
		},
		{
			code:         "fr",
			wantLanguage: "french",
		},
		{
			code:         "ru",
			wantLanguage: "russian",
		},
		{
			code:         "sv",
			wantLanguage: "swedish",
		},
		{
			code:         "no",
			wantLanguage: "norwegian",
		},
		{
			code:         "nb",
			wantLanguage: "norwegian",
		},
		{
			code:         "nn",
			wantLanguage: "norwegian",
		},
		{
			code:         "hu",
			wantLanguage: "hungarian",
		},
		{
			code:         "xx",
			wantLanguage: "english",
		},
		{
			code:         "unknown",
			wantLanguage: "english",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.code, func(t *testing.T) {
			language := mapLanguageCode(tc.code)

			assert.Equal(t, tc.wantLanguage, language, "mapLanguageCode(%s)", tc.code)
		})
	}
}

func TestIndexBuilder_calculateCorpusStats(t *testing.T) {
	testCases := []struct {
		name                string
		docMeta             []docMetadata
		wantTotalDocuments  uint32
		wantAverageFieldLen float32
		wantVocabSize       uint32
	}{
		{
			name:                "empty documents",
			docMeta:             []docMetadata{},
			wantTotalDocuments:  0,
			wantAverageFieldLen: 0,
			wantVocabSize:       0,
		},
		{
			name: "single document",
			docMeta: []docMetadata{
				{
					documentID:  0,
					fieldLength: 100,
					route:       "/doc0",
				},
			},
			wantTotalDocuments:  1,
			wantAverageFieldLen: 100,
			wantVocabSize:       0,
		},
		{
			name: "multiple documents with varying lengths",
			docMeta: []docMetadata{
				{
					documentID:  0,
					fieldLength: 100,
					route:       "/doc0",
				},
				{
					documentID:  1,
					fieldLength: 200,
					route:       "/doc1",
				},
				{
					documentID:  2,
					fieldLength: 150,
					route:       "/doc2",
				},
			},
			wantTotalDocuments:  3,
			wantAverageFieldLen: 150,
			wantVocabSize:       0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			builder := NewIndexBuilder(nil)
			stats := builder.calculateCorpusStats(tc.docMeta)

			assert.Equal(t, tc.wantTotalDocuments, stats.TotalDocuments, "TotalDocuments")
			assert.Equal(t, tc.wantAverageFieldLen, stats.AverageFieldLength, "AverageFieldLength")
			assert.Equal(t, tc.wantVocabSize, stats.VocabSize, "VocabSize")
		})
	}
}

func TestIndexBuilder_calculateIDF(t *testing.T) {
	builder := NewIndexBuilder(nil)

	index := map[string]*termInfo{
		"test": {
			text:     "test",
			docCount: 2,
			postings: make(map[uint32]*posting),
		},
		"rare": {
			text:     "rare",
			docCount: 1,
			postings: make(map[uint32]*posting),
		},
		"common": {
			text:     "common",
			docCount: 10,
			postings: make(map[uint32]*posting),
		},
	}

	totalDocuments := uint32(10)
	builder.calculateIDF(index, totalDocuments)

	for term, info := range index {
		assert.NotZero(t, info.idf, "IDF of term %q", term)

		if term == "rare" {
			rareIDF := info.idf
			commonIDF := index["common"].idf
			assert.Greater(t, rareIDF, commonIDF, "rare term IDF must exceed common term IDF")
		}
	}
}

func TestIndexBuilder_stripMarkdown(t *testing.T) {
	builder := NewIndexBuilder(nil)

	testCases := []struct {
		name     string
		markdown string
		want     string
	}{
		{
			name:     "plain text returns as-is",
			markdown: "Hello world",
			want:     "Hello world\n",
		},
		{
			name:     "markdown with code blocks",
			markdown: "# Title\n\n```go\ncode\n```\n\nContent",
			want:     "Title\n\n\nContent\n",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := builder.stripMarkdown(tc.markdown)

			assert.Equal(t, tc.want, result, "stripMarkdown")
		})
	}
}

func TestRepeatedTermsCountEachDocumentOnce(t *testing.T) {
	builder := NewIndexBuilder(nil)
	config := DefaultIndexBuildConfig()
	analyser := linguistics_domain.NewAnalyser(builder.createAnalysisConfig(search_dto.SearchModeFast, config))
	docs := []collection_dto.ContentItem{
		{URL: "/one", PlainContent: "zephyr zephyr zephyr zephyr"},
		{URL: "/two", PlainContent: "zephyr spruce spruce spruce"},
	}
	index, _, _, err := builder.buildInvertedIndex(t.Context(), docs, analyser)
	require.NoError(t, err)
	term := index["zephyr"]
	require.NotNil(t, term)
	assert.Equal(t, uint32(2), term.docCount, "each document counts once")
	require.Len(t, term.postings, 2)
	assert.Equal(t, uint16(4), term.postings[0].termFrequency)
	assert.Equal(t, uint16(1), term.postings[1].termFrequency)
}

func TestBuildInvertedIndex_KeepsPositionsOfDocumentsWithoutText(t *testing.T) {
	builder := NewIndexBuilder(nil)
	config := DefaultIndexBuildConfig()
	analyser := linguistics_domain.NewAnalyser(builder.createAnalysisConfig(search_dto.SearchModeFast, config))
	docs := []collection_dto.ContentItem{
		{URL: "/empty", Slug: "empty"},
		{URL: "/full", Slug: "full", PlainContent: "zephyr"},
	}

	index, docMeta, skipped, err := builder.buildInvertedIndex(t.Context(), docs, analyser)
	require.NoError(t, err)
	require.Len(t, docMeta, 2)
	assert.Equal(t, uint32(0), docMeta[0].documentID)
	assert.Equal(t, "/empty", docMeta[0].route)
	assert.Equal(t, "empty", docMeta[0].slug)
	assert.Equal(t, uint32(1), docMeta[1].documentID)
	assert.Equal(t, 1, skipped.count)
	assert.Equal(t, []string{"/empty"}, skipped.examples)
	assert.Contains(t, index, "zephyr")

	reportSkippedDocuments(t.Context(), "docs", skipped)
	reportSkippedDocuments(t.Context(), "docs", skippedDocuments{})
}

func TestSkippedDocuments_BoundsExamples(t *testing.T) {
	var skipped skippedDocuments
	for range maxSkippedDocumentExamples + 3 {
		skipped.record("/route")
	}
	assert.Equal(t, maxSkippedDocumentExamples+3, skipped.count)
	assert.Len(t, skipped.examples, maxSkippedDocumentExamples)
}

func TestBuildInvertedIndex_StopsOnCancelledContext(t *testing.T) {
	builder := NewIndexBuilder(nil)
	analyser := linguistics_domain.NewAnalyser(builder.createAnalysisConfig(search_dto.SearchModeFast, DefaultIndexBuildConfig()))
	cause := errors.New("test: cancelled build")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)

	_, _, _, err := builder.buildInvertedIndex(ctx, []collection_dto.ContentItem{{PlainContent: "zephyr"}}, analyser)
	require.ErrorIs(t, err, cause)
}

func TestProcessToken_SaturatesTermFrequency(t *testing.T) {
	builder := NewIndexBuilder(nil)
	analyser := linguistics_domain.NewAnalyser(builder.createAnalysisConfig(search_dto.SearchModeFast, DefaultIndexBuildConfig()))
	index := make(map[string]*termInfo)
	termCounts := map[string]*posting{"zephyr": {termFrequency: math.MaxUint16}}
	index["zephyr"] = &termInfo{postings: map[uint32]*posting{}}

	builder.processToken(0, linguistics_domain.Token{Normalised: "zephyr"}, fieldIDContent, index, termCounts, analyser)
	assert.Equal(t, uint16(math.MaxUint16), termCounts["zephyr"].termFrequency)
}

func TestEncodeIndex_RequiresEncoderForBinary(t *testing.T) {
	_, err := NewIndexBuilder(nil).encodeIndex(&search_dto.BuiltIndex{})
	require.ErrorIs(t, err, errNoIndexEncoder)
}
