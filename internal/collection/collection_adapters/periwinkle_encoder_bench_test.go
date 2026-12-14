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

package collection_adapters

import (
	"fmt"
	"testing"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_dto"
)

var (
	benchmarkCollectionSizes = []int{100, 10_000}
)

func buildCollectionFixture(count int) []collection_dto.ContentItem {
	items := make([]collection_dto.ContentItem, count)
	for index := range count {
		slug := fixtureSlug(index)
		items[count-1-index] = collection_dto.ContentItem{
			ID:         fmt.Sprintf("item-%d", index),
			Slug:       slug,
			URL:        "/blog/" + slug,
			Metadata:   fixtureMetadata(index, slug),
			ContentAST: fixtureAST(index, 6),
			ExcerptAST: fixtureExcerpt(index),
		}
	}
	return items
}

func fixtureSlug(index int) string {
	switch index % 4 {
	case 0:
		return fmt.Sprintf("post-%05d", index)
	case 1:
		return fmt.Sprintf("guides/section-%d/page-%05d", index%7, index)
	case 2:
		return fmt.Sprintf("café-résumé-%05d", index)
	default:
		return fmt.Sprintf("日本語/記事-%05d", index)
	}
}

func fixtureMetadata(index int, slug string) map[string]any {
	if index%10 == 9 {
		return nil
	}
	return map[string]any{
		"ID":          fmt.Sprintf("item-%d", index),
		"Slug":        slug,
		"URL":         "/blog/" + slug,
		"Title":       fmt.Sprintf("Post number %d about café culture", index),
		"Description": "A reasonably long description that a real front matter block would carry for search and previews.",
		"Date":        "2026-01-02",
		"Draft":       index%3 == 0,
		"Weight":      float64(index % 50),
		"Tags":        []any{"go", "templates", fmt.Sprintf("tag-%d", index%13)},
		"Author":      map[string]any{"Name": "A. Writer", "Email": "writer@example.com"},
	}
}

func fixtureAST(index int, paragraphs int) *ast_domain.TemplateAST {
	children := make([]*ast_domain.TemplateNode, 0, paragraphs+1)
	children = append(children, &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "h1",
		Children: []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText, TextContent: fmt.Sprintf("Heading %d", index)}},
	})
	for paragraph := range paragraphs {
		children = append(children, &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "p",
			Children: []*ast_domain.TemplateNode{{
				NodeType:    ast_domain.NodeText,
				TextContent: fmt.Sprintf("Paragraph %d of item %d with some body text to give it weight.", paragraph, index),
			}},
		})
	}
	return &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
		NodeType: ast_domain.NodeElement,
		TagName:  "article",
		Children: children,
	}}}
}

func fixtureExcerpt(index int) *ast_domain.TemplateAST {
	if index%3 == 2 {
		return nil
	}
	return fixtureAST(index, 1)
}

func BenchmarkCollectionEncode(b *testing.B) {
	for _, size := range benchmarkCollectionSizes {
		items := buildCollectionFixture(size)
		codec := NewPeriwinkleEncoder()
		b.Run(fmt.Sprintf("items=%d", size), func(b *testing.B) {
			b.ReportAllocs()
			var blob []byte
			for b.Loop() {
				var err error
				blob, err = codec.EncodeCollection(items)
				if err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(blob)), "blob-B")
		})
	}
}

func BenchmarkCollectionFind(b *testing.B) {
	for _, size := range benchmarkCollectionSizes {
		items := buildCollectionFixture(size)
		codec := NewPeriwinkleEncoder()
		blob, err := codec.EncodeCollection(items)
		if err != nil {
			b.Fatal(err)
		}
		slugs := make([]string, len(items))
		for index := range items {
			slugs[index] = items[index].Slug
		}
		collection, err := codec.OpenCollection(blob)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(fmt.Sprintf("items=%d", size), func(b *testing.B) {
			b.ReportAllocs()
			index := 0
			for b.Loop() {
				if _, found := collection.Find(slugs[index%len(slugs)]); !found {
					b.Fatal("slug not found")
				}
				index++
			}
		})
	}
}
