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

// This project stands against fascism, authoritarianism, and all
// forms of oppression. We built this to empower people, not to
// enable those who would strip others of their rights and dignity.

package searchcorpus

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"testing"

	"piko.sh/piko/internal/collection/collection_dto"
)

const (
	// markdownDirectory holds the embedded Markdown pages.
	markdownDirectory = "testdata/markdown"

	// markdownExtension is the file extension of each Markdown page.
	markdownExtension = ".md"

	// bodyWordStride spreads the body words of neighbouring documents across the
	// vocabulary.
	bodyWordStride = 7

	// titleWordStride picks the second title word of each document.
	titleWordStride = 3

	// subjectWordStride picks the first description word of each document.
	subjectWordStride = 5

	// objectWordStride picks the second description word of each document.
	objectWordStride = 11
)

var (
	// markdownFiles holds the fixed Markdown pages.
	//
	//go:embed testdata/markdown/*.md
	markdownFiles embed.FS

	// vocabulary is the word pool that Generated draws from.
	vocabulary = []string{
		"search", "index", "collection", "component", "template", "render", "server",
		"client", "request", "response", "routing", "middleware", "cache", "storage",
		"database", "query", "schema", "migration", "action", "partial", "layout",
		"style", "script", "asset", "image", "video", "build", "deploy", "config",
		"logging", "metrics", "tracing", "security", "session", "cookie", "header",
		"markdown", "content", "metadata", "navigation", "section", "heading", "slug",
		"locale", "translation", "plural", "format", "number", "currency", "date",
		"testing", "benchmark", "profile", "memory", "allocation", "goroutine", "channel",
		"interface", "struct", "method", "function", "package", "module", "import",
	}
)

// Markdown loads the embedded pages in file name order.
//
// Takes tb (testing.TB) which fails the caller when a page cannot be read.
//
// Returns []collection_dto.ContentItem which holds one item per page.
func Markdown(tb testing.TB) []collection_dto.ContentItem {
	tb.Helper()
	entries, err := fs.ReadDir(markdownFiles, markdownDirectory)
	if err != nil {
		tb.Fatalf("reading the Markdown corpus: %v", err)
	}
	items := make([]collection_dto.ContentItem, 0, len(entries))
	for _, entry := range entries {
		content, readErr := fs.ReadFile(markdownFiles, path.Join(markdownDirectory, entry.Name()))
		if readErr != nil {
			tb.Fatalf("reading Markdown page %s: %v", entry.Name(), readErr)
		}
		name := strings.TrimSuffix(entry.Name(), markdownExtension)
		items = append(items, contentItem("/docs/"+name, map[string]any{"title": name}, string(content)))
	}
	return items
}

// Generated builds a repeatable set of documents from a fixed vocabulary.
//
// Takes documents (int) which sets the number of documents.
// Takes wordsPerDocument (int) which sets the word count of each document body.
//
// Returns []collection_dto.ContentItem which is empty when documents is non-positive.
func Generated(documents, wordsPerDocument int) []collection_dto.ContentItem {
	items := make([]collection_dto.ContentItem, max(documents, 0))
	for documentIndex := range items {
		var body strings.Builder
		for wordIndex := range wordsPerDocument {
			body.WriteString(word(documentIndex*bodyWordStride + wordIndex*wordIndex + wordIndex))
			body.WriteByte(' ')
		}
		metadata := map[string]any{
			"title":       fmt.Sprintf("%s %s guide %d", word(documentIndex), word(documentIndex*titleWordStride), documentIndex),
			"description": fmt.Sprintf("How to use %s with %s", word(documentIndex*subjectWordStride), word(documentIndex*objectWordStride)),
		}
		items[documentIndex] = contentItem(fmt.Sprintf("/docs/page-%d", documentIndex), metadata, body.String())
	}
	return items
}

// word selects a vocabulary entry by index, wrapping at the end of the list.
//
// Takes index (int) which is a non-negative position.
//
// Returns string which is the selected word.
func word(index int) string {
	return vocabulary[index%len(vocabulary)]
}

// contentItem builds a page from a URL, metadata and raw content.
//
// Takes url (string) which is the page URL.
// Takes metadata (map[string]any) which the page shares with the caller.
// Takes rawContent (string) which is the Markdown body.
//
// Returns collection_dto.ContentItem which leaves every other field empty.
func contentItem(url string, metadata map[string]any, rawContent string) collection_dto.ContentItem {
	return collection_dto.ContentItem{
		Metadata:       metadata,
		ExcerptAST:     nil,
		ContentAST:     nil,
		PlainContent:   "",
		TranslationKey: "",
		RawContent:     rawContent,
		ID:             "",
		Locale:         "",
		Slug:           "",
		URL:            url,
		CreatedAt:      "",
		UpdatedAt:      "",
		PublishedAt:    "",
		ReadingTime:    0,
	}
}
