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
	"context"
	"runtime"
	"slices"
	"testing"

	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
	"piko.sh/piko/internal/testutil/searchcorpus"
)

var (
	readerBenchmarkQueries = []string{
		"type inspector cache",
		"search index",
		"render partial component",
		"collection markdown",
		"middleware auth policy",
	}
)

type readerBenchmarkFixture struct {
	reader  *PeriwinkleIndexReader
	hitTerm string
	blob    []byte
}

func loadReaderBenchmarkFixture(b *testing.B, mode search_dto.SearchMode) *readerBenchmarkFixture {
	b.Helper()
	blob := buildTestIndex(b, searchcorpus.Markdown(b), mode)
	reader := NewPeriwinkleIndexReader()
	if err := reader.LoadIndex(blob); err != nil {
		b.Fatalf("loading benchmark index: %v", err)
	}
	terms, err := reader.GetAllTerms()
	if err != nil {
		b.Fatalf("listing terms: %v", err)
	}
	type termPostings struct {
		text  string
		count int
	}
	var candidates []termPostings
	for _, term := range terms {
		postings, _, postingsErr := reader.GetTermPostings(term)
		if postingsErr != nil {
			b.Fatalf("reading postings: %v", postingsErr)
		}
		if len(postings) >= 5 {
			candidates = append(candidates, termPostings{text: term, count: len(postings)})
		}
	}
	if len(candidates) == 0 {
		b.Fatal("the corpus has no term with five or more postings")
	}
	slices.SortStableFunc(candidates, func(left, right termPostings) int { return left.count - right.count })
	return &readerBenchmarkFixture{reader: reader, hitTerm: candidates[len(candidates)/2].text, blob: blob}
}

func BenchmarkSearchIndexReader(b *testing.B) {
	for _, mode := range testModes {
		fixture := loadReaderBenchmarkFixture(b, mode.mode)

		b.Run(mode.name+"/GetTermPostings/hit", func(b *testing.B) {
			b.ReportAllocs()
			var postings []search_domain.PostingInfo
			for b.Loop() {
				postings, _, _ = fixture.reader.GetTermPostings(fixture.hitTerm)
			}
			runtime.KeepAlive(postings)
		})
		b.Run(mode.name+"/GetTermPostings/miss", func(b *testing.B) {
			b.ReportAllocs()
			var postings []search_domain.PostingInfo
			for b.Loop() {
				postings, _, _ = fixture.reader.GetTermPostings("zzqxnotaterm")
			}
			runtime.KeepAlive(postings)
		})
		b.Run(mode.name+"/LookupPosting", func(b *testing.B) {
			totalDocuments := fixture.reader.GetCorpusStats().TotalDocuments
			b.ReportAllocs()
			found := 0
			for b.Loop() {
				for documentID := range totalDocuments {
					if _, _, ok, _ := fixture.reader.LookupPosting(fixture.hitTerm, documentID); ok {
						found++
					}
				}
			}
			runtime.KeepAlive(found)
		})
		b.Run(mode.name+"/FindTermsWithPrefix", func(b *testing.B) {
			b.ReportAllocs()
			var terms []string
			for b.Loop() {
				terms, _ = fixture.reader.FindTermsWithPrefix("comp")
			}
			runtime.KeepAlive(terms)
		})
		b.Run(mode.name+"/GetAllTerms", func(b *testing.B) {
			b.ReportAllocs()
			var terms []string
			for b.Loop() {
				terms, _ = fixture.reader.GetAllTerms()
			}
			runtime.KeepAlive(terms)
		})
		b.Run(mode.name+"/Query5", func(b *testing.B) {
			ctx := context.Background()
			b.ReportAllocs()
			for b.Loop() {
				for _, query := range readerBenchmarkQueries {
					config := search_dto.DefaultSearchConfig(query)
					config.Limit = 10
					if _, err := search_domain.NewQueryProcessorForIndex(fixture.reader).Search(ctx, query, fixture.reader, search_domain.NewBM25Scorer(0, 0), config); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
		b.Run(mode.name+"/LoadIndex", func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(fixture.blob)))
			for b.Loop() {
				if err := NewPeriwinkleIndexReader().LoadIndex(fixture.blob); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(mode.name+"/Size", func(b *testing.B) {
			for b.Loop() {
				runtime.KeepAlive(fixture.blob)
			}
			b.ReportMetric(float64(len(fixture.blob)), "index-B")
		})
	}
}
