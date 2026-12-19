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
	"fmt"
	"testing"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_adapters"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/pwkframe/pwkframetest"
)

const (
	benchmarkCollectionCount = 10
)

var (
	benchmarkBlobSizes = []int{100, 10_000}
)

func benchmarkCollectionNames() []string {
	names := make([]string, benchmarkCollectionCount)
	for index := range names {
		names[index] = fmt.Sprintf("bench-%d", index)
	}
	return names
}

func registerBenchmarkCollections(ctx context.Context, names []string, blob []byte) {
	ResetStaticCollectionRegistry()
	for _, name := range names {
		RegisterStaticCollectionBlob(ctx, name, blob)
	}
}

func warmBenchmarkCollection(b *testing.B, slugs []string) {
	b.Helper()
	for _, slug := range slugs {
		if _, _, _, err := GetStaticCollectionItem(b.Context(), "bench", slug); err != nil {
			b.Fatal(err)
		}
	}
}

func encodeBenchmarkBlob(b *testing.B, count int) ([]byte, []string) {
	b.Helper()
	items := make([]collection_dto.ContentItem, count)
	slugs := make([]string, count)
	for index := range count {
		slug := fmt.Sprintf("post-%05d", index)
		if index%2 == 1 {
			slug = fmt.Sprintf("café/記事-%05d", index)
		}
		slugs[index] = slug
		items[index] = collection_dto.ContentItem{
			ID:   fmt.Sprintf("item-%d", index),
			Slug: slug,
			URL:  "/blog/" + slug,
			Metadata: map[string]any{
				"ID":     fmt.Sprintf("item-%d", index),
				"Slug":   slug,
				"URL":    "/blog/" + slug,
				"Title":  fmt.Sprintf("Post number %d", index),
				"Tags":   []any{"go", "templates"},
				"Weight": float64(index % 50),
			},
			ContentAST: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
				NodeType: ast_domain.NodeElement,
				TagName:  "p",
				Children: []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText, TextContent: "Body text"}},
			}}},
		}
	}
	blob, err := collection_adapters.NewPeriwinkleEncoder().EncodeCollection(items)
	if err != nil {
		b.Fatal(err)
	}
	return blob, slugs
}

func BenchmarkRegisterStaticCollectionBlob(b *testing.B) {
	for _, size := range benchmarkBlobSizes {
		blob, _ := encodeBenchmarkBlob(b, size)
		b.Run(fmt.Sprintf("items=%d", size), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				RegisterStaticCollectionBlob(b.Context(), "bench", blob)
			}
			ResetStaticCollectionRegistry()
		})
	}
}

func BenchmarkCollectUsableMetadata(b *testing.B) {
	for _, size := range benchmarkBlobSizes {
		blob, _ := encodeBenchmarkBlob(b, size)
		b.Run(fmt.Sprintf("items=%d", size), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				opened := openStaticCollection(b.Context(), collectionEncoder(), "bench", blob)
				items := collectUsableMetadata(b.Context(), opened)
				if len(items) != size {
					b.Fatalf("decoded %d items, want %d", len(items), size)
				}
			}
		})
	}
}

func BenchmarkGetStaticCollectionItem(b *testing.B) {
	for _, size := range benchmarkBlobSizes {
		blob, slugs := encodeBenchmarkBlob(b, size)
		b.Run(fmt.Sprintf("items=%d", size), func(b *testing.B) {
			ResetStaticCollectionRegistry()
			b.Cleanup(ResetStaticCollectionRegistry)
			RegisterStaticCollectionBlob(b.Context(), "bench", blob)
			warmBenchmarkCollection(b, slugs)
			b.ReportAllocs()
			index := 0
			for b.Loop() {
				if _, _, _, err := GetStaticCollectionItem(b.Context(), "bench", slugs[index%len(slugs)]); err != nil {
					b.Fatal(err)
				}
				index++
			}
		})
	}
}

func BenchmarkStaticCollectionStartup(b *testing.B) {
	names := benchmarkCollectionNames()
	for _, size := range benchmarkBlobSizes {
		blob, _ := encodeBenchmarkBlob(b, size)
		b.Run(fmt.Sprintf("collections=%d/items=%d", len(names), size), func(b *testing.B) {
			b.Cleanup(ResetStaticCollectionRegistry)
			b.ReportAllocs()
			for b.Loop() {
				registerBenchmarkCollections(b.Context(), names, blob)
			}
			ResetStaticCollectionRegistry()
			pwkframetest.ReportRetainedHeap(b, func() any {
				registerBenchmarkCollections(b.Context(), names, blob)
				return loadStaticCollections()
			})
		})
	}
}

func BenchmarkStaticCollectionRetainedAfterFirstItem(b *testing.B) {
	names := benchmarkCollectionNames()
	for _, size := range benchmarkBlobSizes {
		blob, slugs := encodeBenchmarkBlob(b, size)
		b.Run(fmt.Sprintf("collections=%d/items=%d", len(names), size), func(b *testing.B) {
			b.Cleanup(ResetStaticCollectionRegistry)
			for b.Loop() {
				registerBenchmarkCollections(b.Context(), names, blob)
				for _, name := range names {
					if _, _, _, err := GetStaticCollectionItem(b.Context(), name, slugs[0]); err != nil {
						b.Fatal(err)
					}
				}
			}
			ResetStaticCollectionRegistry()
			pwkframetest.ReportRetainedHeap(b, func() any {
				registerBenchmarkCollections(b.Context(), names, blob)
				for _, name := range names {
					if _, _, _, err := GetStaticCollectionItem(b.Context(), name, slugs[0]); err != nil {
						b.Fatal(err)
					}
				}
				return loadStaticCollections()
			})
		})
	}
}

func BenchmarkStaticCollectionFirstGetItem(b *testing.B) {
	for _, size := range benchmarkBlobSizes {
		blob, slugs := encodeBenchmarkBlob(b, size)
		slug := slugs[len(slugs)/2]
		b.Run(fmt.Sprintf("items=%d", size), func(b *testing.B) {
			b.Cleanup(ResetStaticCollectionRegistry)
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				ResetStaticCollectionRegistry()
				RegisterStaticCollectionBlob(b.Context(), "bench", blob)
				b.StartTimer()
				if _, _, _, err := GetStaticCollectionItem(b.Context(), "bench", slug); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkStaticCollectionTimeToFirstItem(b *testing.B) {
	for _, size := range benchmarkBlobSizes {
		blob, slugs := encodeBenchmarkBlob(b, size)
		slug := slugs[len(slugs)/2]
		b.Run(fmt.Sprintf("items=%d", size), func(b *testing.B) {
			b.Cleanup(ResetStaticCollectionRegistry)
			b.ReportAllocs()
			for b.Loop() {
				ResetStaticCollectionRegistry()
				RegisterStaticCollectionBlob(b.Context(), "bench", blob)
				if _, _, _, err := GetStaticCollectionItem(b.Context(), "bench", slug); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkStaticCollectionFirstGetAllItems(b *testing.B) {
	for _, size := range benchmarkBlobSizes {
		blob, _ := encodeBenchmarkBlob(b, size)
		b.Run(fmt.Sprintf("items=%d", size), func(b *testing.B) {
			b.Cleanup(ResetStaticCollectionRegistry)
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				ResetStaticCollectionRegistry()
				RegisterStaticCollectionBlob(b.Context(), "bench", blob)
				b.StartTimer()
				items, err := GetStaticCollectionItems(context.Background(), "bench")
				if err != nil {
					b.Fatal(err)
				}
				if len(items) != size {
					b.Fatalf("got %d items, want %d", len(items), size)
				}
			}
		})
	}
}

func BenchmarkStaticCollectionGetAllItemsSteady(b *testing.B) {
	for _, size := range benchmarkBlobSizes {
		blob, _ := encodeBenchmarkBlob(b, size)
		b.Run(fmt.Sprintf("items=%d", size), func(b *testing.B) {
			ResetStaticCollectionRegistry()
			b.Cleanup(ResetStaticCollectionRegistry)
			RegisterStaticCollectionBlob(b.Context(), "bench", blob)
			if _, err := GetStaticCollectionItems(context.Background(), "bench"); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				items, err := GetStaticCollectionItems(context.Background(), "bench")
				if err != nil {
					b.Fatal(err)
				}
				if len(items) != size {
					b.Fatalf("got %d items, want %d", len(items), size)
				}
			}
		})
	}
}
