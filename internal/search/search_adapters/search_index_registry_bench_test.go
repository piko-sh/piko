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
	"testing"

	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
	"piko.sh/piko/internal/testutil/searchcorpus"
)

const (
	benchmarkDocumentCount    = 500
	benchmarkWordsPerDocument = 300
)

func buildBenchmarkSearchIndex(b *testing.B, mode search_dto.SearchMode) []byte {
	b.Helper()

	items := searchcorpus.Generated(benchmarkDocumentCount, benchmarkWordsPerDocument)

	config := search_domain.DefaultIndexBuildConfig()

	blob, err := search_domain.NewIndexBuilder(NewPeriwinkleIndexEncoder()).BuildIndex(b.Context(), "bench", items, mode, config)
	if err != nil {
		b.Fatalf("building benchmark index: %v", err)
	}
	return blob
}

func BenchmarkGetSearchIndexAndQuery(b *testing.B) {
	testCases := []struct {
		name         string
		registryMode string
		query        string
		mode         search_dto.SearchMode
	}{
		{name: "fast", registryMode: "fast", mode: search_dto.SearchModeFast, query: "search index"},
		{name: "smart", registryMode: "smart", mode: search_dto.SearchModeSmart, query: "searching indexes"},
	}

	for _, testCase := range testCases {
		b.Run(testCase.name, func(b *testing.B) {
			registryTestCleanup(b)

			blob := buildBenchmarkSearchIndex(b, testCase.mode)
			if err := RegisterSearchIndex("bench", testCase.registryMode, blob); err != nil {
				b.Fatalf("registering benchmark index: %v", err)
			}

			searchConfig := search_dto.SearchConfig{Limit: 10}
			ctx := b.Context()

			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				reader, err := GetSearchIndex("bench", testCase.registryMode)
				if err != nil {
					b.Fatalf("getting search index: %v", err)
				}
				processor := search_domain.NewQueryProcessorForIndex(reader)
				results, err := processor.Search(ctx, testCase.query, reader, search_domain.NewBM25Scorer(0, 0), searchConfig)
				if err != nil {
					b.Fatalf("searching: %v", err)
				}
				if len(results) == 0 {
					b.Fatal("expected at least one search result")
				}
			}
		})
	}
}
