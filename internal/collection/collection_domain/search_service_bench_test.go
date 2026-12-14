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
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"piko.sh/piko/internal/collection/collection_adapters"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/search/search_adapters"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
)

const (
	searchBenchmarkCollection = "search-service-bench"
)

var (
	searchBenchmarkQueries = []string{
		"search index",
		"render partial component",
		"collection markdown frontmatter",
		"middleware authentication policy",
		"compil",
	}
)

const (
	searchBenchmarkTypoQuery = "seach indx"
)

var (
	searchBenchmarkModes = []struct {
		name string

		mode search_dto.SearchMode
	}{
		{name: "fast", mode: search_dto.SearchModeFast},
		{name: "smart", mode: search_dto.SearchModeSmart},
	}
)

var (
	searchBenchmarkCorpus = sync.OnceValue(loadSearchBenchmarkCorpus)
)

func loadSearchBenchmarkCorpus() []collection_dto.ContentItem {
	root, err := filepath.Abs(filepath.Join("..", "..", "..", "docs"))
	if err != nil {
		return nil
	}
	var items []collection_dto.ContentItem
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() || !strings.HasSuffix(path, ".md") {
			return walkErr
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		relative, relativeErr := filepath.Rel(root, path)
		if relativeErr != nil {
			return relativeErr
		}
		slug := strings.TrimSuffix(filepath.ToSlash(relative), ".md")
		title := strings.TrimSuffix(entry.Name(), ".md")
		items = append(items, collection_dto.ContentItem{
			ID:   slug,
			Slug: slug,
			URL:  "/docs/" + slug,
			Metadata: map[string]any{
				"ID":    slug,
				"Slug":  slug,
				"URL":   "/docs/" + slug,
				"title": title,
			},
			RawContent: string(data),
		})
		return nil
	})
	if walkErr != nil {
		return nil
	}
	return items
}

func registerSearchBenchmarkFixture(tb testing.TB) {
	tb.Helper()
	items := searchBenchmarkCorpus()
	if len(items) == 0 {
		tb.Skip("no documentation corpus found")
	}

	collectionBlob, err := collection_adapters.NewPeriwinkleEncoder().EncodeCollection(items)
	if err != nil {
		tb.Fatalf("encoding benchmark collection: %v", err)
	}
	ResetStaticCollectionRegistry()
	tb.Cleanup(ResetStaticCollectionRegistry)
	RegisterStaticCollectionBlob(tb.Context(), searchBenchmarkCollection, collectionBlob)

	builder := search_domain.NewIndexBuilder(search_adapters.NewPeriwinkleIndexEncoder())
	for _, mode := range searchBenchmarkModes {
		indexBlob, buildErr := builder.BuildIndex(tb.Context(), searchBenchmarkCollection, items, mode.mode, search_domain.DefaultIndexBuildConfig())
		if buildErr != nil {
			tb.Fatalf("building %s benchmark index: %v", mode.name, buildErr)
		}
		if registerErr := search_adapters.RegisterSearchIndex(searchBenchmarkCollection, mode.name, indexBlob); registerErr != nil {
			tb.Fatalf("registering %s benchmark index: %v", mode.name, registerErr)
		}
	}
}

func runSearchBenchmarkQuery(b *testing.B, service SearchServicePort, mode, query string) int {
	b.Helper()
	results, err := service.Search(b.Context(), searchBenchmarkCollection, nil, SearchConfig{Query: query, Limit: 10}, mode)
	if err != nil {
		b.Fatalf("searching %q: %v", query, err)
	}
	return len(results)
}

func BenchmarkSearchServiceSearch(b *testing.B) {
	registerSearchBenchmarkFixture(b)
	service := NewSearchService()

	for _, mode := range searchBenchmarkModes {
		b.Run(fmt.Sprintf("%s/queries", mode.name), func(b *testing.B) {
			b.ReportAllocs()
			total := 0
			for b.Loop() {
				for _, query := range searchBenchmarkQueries {
					total += runSearchBenchmarkQuery(b, service, mode.name, query)
				}
			}
			if total == 0 {
				b.Fatal("expected search results")
			}
		})
		b.Run(fmt.Sprintf("%s/typo", mode.name), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				runSearchBenchmarkQuery(b, service, mode.name, searchBenchmarkTypoQuery)
			}
		})
	}
}
