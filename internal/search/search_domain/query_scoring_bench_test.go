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
	"fmt"
	"strings"
	"testing"

	"piko.sh/piko/internal/search/search_adapters"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
	"piko.sh/piko/internal/testutil/searchcorpus"
)

const (
	scoringBenchmarkDocuments        = 1_000
	scoringBenchmarkWordsPerDocument = 250
)

var (
	scoringBenchmarkQueries = []string{
		"search index",
		"render partial component",
		"goroutine channel memory",
		"transl",
	}
)

func buildScoringBenchmarkReader(b *testing.B, mode search_dto.SearchMode) search_domain.IndexReaderPort {
	b.Helper()
	items := searchcorpus.Generated(scoringBenchmarkDocuments, scoringBenchmarkWordsPerDocument)
	blob, err := search_domain.NewIndexBuilder(search_adapters.NewPeriwinkleIndexEncoder()).BuildIndex(b.Context(), "bench", items, mode, search_domain.DefaultIndexBuildConfig())
	if err != nil {
		b.Fatalf("building benchmark index: %v", err)
	}
	reader := search_adapters.NewPeriwinkleIndexReader()
	if err := reader.LoadIndex(blob); err != nil {
		b.Fatalf("loading benchmark index: %v", err)
	}
	return reader
}

func BenchmarkBM25Score(b *testing.B) {
	reader := buildScoringBenchmarkReader(b, search_dto.SearchModeFast)
	scorer := search_domain.NewBM25Scorer(0, 0)
	queryTerms := []string{"search", "index", "goroutine"}
	config := search_dto.DefaultSearchConfig("search index goroutine")
	documentCount := reader.GetCorpusStats().TotalDocuments

	b.ReportAllocs()
	for b.Loop() {
		for documentID := range documentCount {
			if _, err := scorer.Score(b.Context(), queryTerms, documentID, reader, config); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkQueryProcessorSearch(b *testing.B) {
	for _, mode := range []search_dto.SearchMode{search_dto.SearchModeFast, search_dto.SearchModeSmart} {
		reader := buildScoringBenchmarkReader(b, mode)
		processor := search_domain.NewQueryProcessorForIndex(reader)
		scorer := search_domain.NewBM25Scorer(0, 0)
		for _, query := range scoringBenchmarkQueries {
			b.Run(fmt.Sprintf("%s/%s", mode, strings.ReplaceAll(query, " ", "_")), func(b *testing.B) {
				config := search_dto.DefaultSearchConfig(query)
				config.Limit = 10
				b.ReportAllocs()
				for b.Loop() {
					if _, err := processor.Search(b.Context(), query, reader, scorer, config); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
