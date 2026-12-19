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

package search_adapters

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/pwkframe/pwkframetest"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
	"piko.sh/piko/internal/search/search_schema/search_index_pwk"
	"piko.sh/piko/internal/testutil/searchcorpus"
)

const (
	syntheticCorpusDocuments        = 1_200
	syntheticCorpusWordsPerDocument = 200
	syntheticVocabularySize         = 6_000
)

var (
	testQueries = []string{
		"search index",
		"render partial component",
		"type inspector cache",
		"middleware auth policy",
		"translation plural forms",
		"seach indx",
		"compil",
		"zzqxnotaterm",
	}
	syntheticSyllables = []string{
		"ka", "ri", "mo", "te", "lu", "sa", "no", "vi", "pe", "da", "gro", "shi", "tra",
		"bel", "con", "dex", "fin", "hal", "jor", "kel", "mar", "nix", "pol", "quin",
	}
	testModes = []struct {
		name string
		mode search_dto.SearchMode
	}{
		{name: "fast", mode: search_dto.SearchModeFast},
		{name: "smart", mode: search_dto.SearchModeSmart},
	}
)

type testCorpus struct {
	name  string
	items []collection_dto.ContentItem
}

type capturingIndexEncoder struct {
	index *search_dto.BuiltIndex
}

func (c *capturingIndexEncoder) EncodeIndex(index *search_dto.BuiltIndex) ([]byte, error) {
	c.index = index
	return []byte{}, nil
}

func TestPeriwinkleIndexDecodesToBuiltIndex(t *testing.T) {
	for _, corpus := range loadTestCorpora(t) {
		for _, mode := range testModes {
			t.Run(corpus.name+"/"+mode.name, func(t *testing.T) {
				built := buildTestBuiltIndex(t, corpus.items, mode.mode)

				reader := NewPeriwinkleIndexReader()
				require.NoError(t, reader.LoadIndex(buildTestIndex(t, corpus.items, mode.mode)))
				decoded := reader.view.Decode()

				pwkframetest.AssertEquivalent(t, "root", *toPeriwinkleSearchIndex(new(search_index_pwk.SearchIndexBuilder), built), decoded)
			})
		}
	}
}

func loadTestCorpora(tb testing.TB) []testCorpus {
	tb.Helper()
	return []testCorpus{
		{name: "synthetic", items: syntheticCorpus()},
		{name: "markdown", items: searchcorpus.Markdown(tb)},
	}
}

func syntheticWord(index int) string {
	count := len(syntheticSyllables)
	return syntheticSyllables[index%count] +
		syntheticSyllables[(index/count)%count] +
		syntheticSyllables[(index*7+index/(count*count))%count]
}

func syntheticCorpus() []collection_dto.ContentItem {
	items := make([]collection_dto.ContentItem, syntheticCorpusDocuments)
	for documentIndex := range syntheticCorpusDocuments {
		var body strings.Builder
		for wordIndex := range syntheticCorpusWordsPerDocument {
			seed := (documentIndex*31 + wordIndex*wordIndex*17 + wordIndex) % (syntheticVocabularySize * 4)
			rank := (seed * seed / (syntheticVocabularySize * 4)) % syntheticVocabularySize
			body.WriteString(syntheticWord(rank))
			body.WriteByte(' ')
		}
		items[documentIndex] = collection_dto.ContentItem{
			URL: fmt.Sprintf("/synthetic/page-%d", documentIndex),
			Metadata: map[string]any{
				"title":       syntheticWord(documentIndex%syntheticVocabularySize) + " " + syntheticWord((documentIndex*13)%syntheticVocabularySize),
				"description": "About " + syntheticWord((documentIndex*29)%syntheticVocabularySize),
				"tags":        []any{syntheticWord(documentIndex % 50), syntheticWord(documentIndex % 7)},
			},
			RawContent: body.String(),
		}
	}
	return items
}

func buildTestIndex(tb testing.TB, items []collection_dto.ContentItem, mode search_dto.SearchMode) []byte {
	tb.Helper()
	blob, err := search_domain.NewIndexBuilder(NewPeriwinkleIndexEncoder()).BuildIndex(context.Background(), "corpus", items, mode, search_domain.DefaultIndexBuildConfig())
	require.NoError(tb, err)
	return blob
}

func buildTestBuiltIndex(tb testing.TB, items []collection_dto.ContentItem, mode search_dto.SearchMode) *search_dto.BuiltIndex {
	tb.Helper()
	capture := &capturingIndexEncoder{}
	_, err := search_domain.NewIndexBuilder(capture).BuildIndex(context.Background(), "corpus", items, mode, search_domain.DefaultIndexBuildConfig())
	require.NoError(tb, err)
	require.NotNil(tb, capture.index)
	return capture.index
}
