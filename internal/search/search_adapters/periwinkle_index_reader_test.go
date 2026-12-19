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
	"fmt"
	"maps"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
	"piko.sh/piko/internal/search/search_schema/search_index_pwk"
)

var (
	rankingQueries = append(slices.Clone(testQueries),
		"component", "con", "search", "collection index render", "piko", "the", "templat",
		"cach", "kari", "karimo tela",
	)
)

type materialisingReader struct {
	search_domain.IndexReaderPort
}

type postingSlice []search_domain.PostingInfo

func (s postingSlice) Len() int { return len(s) }

func (s postingSlice) At(index int) search_domain.PostingInfo { return s[index] }

func (r materialisingReader) LookupPosting(term string, documentID uint32) (search_domain.PostingInfo, float64, bool, error) {
	postings, idf, err := r.GetTermPostings(term)
	if err != nil || len(postings) == 0 {
		return search_domain.PostingInfo{}, 0, false, err
	}
	for _, posting := range postings {
		if posting.DocumentID == documentID {
			return posting, idf, true, nil
		}
	}
	return search_domain.PostingInfo{}, idf, false, nil
}

func (r materialisingReader) Postings(term string) (search_domain.PostingList, float64, error) {
	postings, idf, err := r.GetTermPostings(term)
	if err != nil || postings == nil {
		return nil, idf, err
	}
	return postingSlice(postings), idf, nil
}

func rankedResultFingerprint(results []search_domain.QueryResult) []string {
	fingerprint := make([]string, 0, len(results))
	for _, result := range results {
		fields := make([]string, 0, len(result.FieldScores))
		for _, field := range slices.Sorted(maps.Keys(result.FieldScores)) {
			fields = append(fields, fmt.Sprintf("%s=%016x", field, math.Float64bits(result.FieldScores[field])))
		}
		fingerprint = append(fingerprint, fmt.Sprintf("%d %016x %v", result.DocumentID, math.Float64bits(result.Score), fields))
	}
	return fingerprint
}

func runRankedQuery(t *testing.T, reader search_domain.IndexReaderPort, query string) []search_domain.QueryResult {
	t.Helper()
	config := search_dto.DefaultSearchConfig(query)
	config.Limit = 0
	results, err := search_domain.NewQueryProcessorForIndex(reader).Search(t.Context(), query, reader, search_domain.NewBM25Scorer(0, 0), config)
	require.NoError(t, err)
	return results
}

func assertPostingViewsMatchSlices(t *testing.T, reader search_domain.IndexReaderPort) {
	t.Helper()
	terms := collectVocabulary(t, reader)
	totalDocuments := reader.GetCorpusStats().TotalDocuments
	for _, term := range append(terms, "", "zzqxnotaterm") {
		want, wantIDF, wantErr := reader.GetTermPostings(term)
		require.NoError(t, wantErr)

		list, listIDF, listErr := reader.Postings(term)
		require.NoError(t, listErr)
		require.Equal(t, wantIDF, listIDF, "IDF of %q", term)
		if want == nil {
			require.Nil(t, list, "postings of absent term %q", term)
		} else {
			require.NotNil(t, list, "postings of %q", term)
			got := make([]search_domain.PostingInfo, list.Len())
			for index := range got {
				got[index] = list.At(index)
			}
			require.Equal(t, want, got, "postings of %q", term)
		}

		for _, documentID := range []uint32{0, totalDocuments / 2, totalDocuments - 1, totalDocuments, math.MaxUint32} {
			wantPosting, wantLookupIDF, wantFound, _ := materialisingReader{reader}.LookupPosting(term, documentID)
			gotPosting, gotLookupIDF, gotFound, gotErr := reader.LookupPosting(term, documentID)
			require.NoError(t, gotErr)
			require.Equal(t, wantFound, gotFound, "lookup of %q in %d", term, documentID)
			require.Equal(t, wantPosting, gotPosting, "lookup of %q in %d", term, documentID)
			if wantFound {
				require.Equal(t, wantLookupIDF, gotLookupIDF, "lookup IDF of %q", term)
			}
		}
		for _, posting := range want {
			gotPosting, _, gotFound, gotErr := reader.LookupPosting(term, posting.DocumentID)
			require.NoError(t, gotErr)
			require.True(t, gotFound, "lookup of %q in %d", term, posting.DocumentID)
			require.Equal(t, posting, gotPosting, "lookup of %q in %d", term, posting.DocumentID)
		}
	}
}

func encodeTestPeriwinkleIndex(t testing.TB, index *search_index_pwk.SearchIndex) []byte {
	t.Helper()

	encoded, err := search_index_pwk.EncodeSearchIndex(nil, index, wire.WithChecksum(true))
	require.NoError(t, err)
	return encoded
}

func buildTestPeriwinkleIndex(t testing.TB) []byte {
	t.Helper()

	return encodeTestPeriwinkleIndex(t, &search_index_pwk.SearchIndex{
		Mode: search_index_pwk.SearchModeFast,
		Terms: []search_index_pwk.Term{
			{Text: "api", Postings: []search_index_pwk.Posting{{DocumentID: 0, TermFrequency: 2, FieldID: 1}}, InverseDocumentFrequency: 1.2},
			{Text: "guide", Postings: []search_index_pwk.Posting{{DocumentID: 1, TermFrequency: 1, FieldID: 0}}, InverseDocumentFrequency: 0.8},
			{Text: "search", Postings: []search_index_pwk.Posting{{DocumentID: 0, TermFrequency: 3, FieldID: 0}, {DocumentID: 2, TermFrequency: 1, FieldID: 1}}, InverseDocumentFrequency: 1.5},
			{Text: "tutorial", Postings: []search_index_pwk.Posting{{DocumentID: 1, TermFrequency: 1, FieldID: 0}}, InverseDocumentFrequency: 0.9},
		},
		Documents: []search_index_pwk.DocumentMetadata{
			{FieldLength: 20, Route: "/api/search"},
			{FieldLength: 12, Route: "/guide"},
			{FieldLength: 14, Route: "/tutorial"},
		},
		TotalDocuments:     3,
		AverageFieldLength: 15.5,
		VocabularySize:     4,
		CollectionName:     "docs",
		Language:           "english",
		Parameters: &search_index_pwk.IndexParameters{
			BM25K1:           1.2,
			BM25B:            0.75,
			MinTokenLength:   2,
			MaxTokenLength:   50,
			StopWordsEnabled: true,
			FieldWeights:     []float32{1.0, 0.5, 0.3},
		},
	})
}

func buildEmptyTestPeriwinkleIndex(t testing.TB) []byte {
	t.Helper()

	return encodeTestPeriwinkleIndex(t, &search_index_pwk.SearchIndex{
		Mode:           search_index_pwk.SearchModeFast,
		CollectionName: "empty",
		Language:       "english",
	})
}

func buildSmartTestPeriwinkleIndex(t testing.TB) []byte {
	t.Helper()

	return encodeTestPeriwinkleIndex(t, &search_index_pwk.SearchIndex{
		Mode: search_index_pwk.SearchModeSmart,
		Terms: []search_index_pwk.Term{
			{Text: "api", Phonetic: "AP", Postings: []search_index_pwk.Posting{{DocumentID: 0, TermFrequency: 2, FieldID: 1}}, InverseDocumentFrequency: 1.2},
			{Text: "guide", Phonetic: "KT", Postings: []search_index_pwk.Posting{{DocumentID: 1, TermFrequency: 1, FieldID: 0}}, InverseDocumentFrequency: 0.8},
		},
		Documents: []search_index_pwk.DocumentMetadata{
			{FieldLength: 10, Route: "/api"},
			{FieldLength: 8, Route: "/guide"},
		},
		PhoneticMap: []search_index_pwk.PhoneticMapping{
			{Code: "AP", TermIndices: []uint32{0}},
			{Code: "KT", TermIndices: []uint32{1}},
		},
		TotalDocuments:     2,
		AverageFieldLength: 9.0,
		VocabularySize:     2,
		CollectionName:     "smart-docs",
		Language:           "english",
	})
}

func newPeriwinkleTestReader(t *testing.T) *PeriwinkleIndexReader {
	t.Helper()

	reader := NewPeriwinkleIndexReader()
	err := reader.LoadIndex(buildTestPeriwinkleIndex(t))
	require.NoError(t, err)
	return reader
}

func TestPeriwinkleIndexReader_LoadIndex_ValidData(t *testing.T) {
	t.Parallel()

	reader := NewPeriwinkleIndexReader()
	err := reader.LoadIndex(buildTestPeriwinkleIndex(t))
	require.NoError(t, err)
	assert.True(t, reader.loaded)
	assert.NotNil(t, reader.data)
}

func TestPeriwinkleIndexReader_GetCorpusStats_LoadedIndex(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)
	stats := reader.GetCorpusStats()

	assert.Equal(t, uint32(3), stats.TotalDocuments)
	assert.InDelta(t, 15.5, float64(stats.AverageFieldLength), 0.01)
	assert.Equal(t, uint32(4), stats.VocabSize)
}

func TestPeriwinkleIndexReader_GetMode_LoadedFastIndex(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)
	assert.Equal(t, search_dto.SearchModeFast, reader.GetMode())
}

func TestPeriwinkleIndexReader_GetLanguage_LoadedIndex(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)
	assert.Equal(t, "english", reader.GetLanguage())
}

func TestPeriwinkleIndexReader_GetTermPostings_FoundTerm(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	postings, idf, err := reader.GetTermPostings("search")
	require.NoError(t, err)
	assert.Len(t, postings, 2)
	assert.InDelta(t, 1.5, idf, 0.01)
}

func TestPeriwinkleIndexReader_GetTermPostings_FirstTerm(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	postings, idf, err := reader.GetTermPostings("api")
	require.NoError(t, err)
	assert.Len(t, postings, 1)
	assert.InDelta(t, 1.2, idf, 0.01)
	assert.Equal(t, uint32(0), postings[0].DocumentID)
	assert.Equal(t, uint16(2), postings[0].TermFrequency)
	assert.Equal(t, uint8(1), postings[0].FieldID)
}

func TestPeriwinkleIndexReader_GetTermPostings_LastTerm(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	postings, idf, err := reader.GetTermPostings("tutorial")
	require.NoError(t, err)
	assert.Len(t, postings, 1)
	assert.InDelta(t, 0.9, idf, 0.01)
}

func TestPeriwinkleIndexReader_GetTermPostings_NotFound(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	postings, idf, err := reader.GetTermPostings("nonexistent")
	require.NoError(t, err)
	assert.Nil(t, postings)
	assert.Equal(t, 0.0, idf)
}

func TestPeriwinkleIndexReader_GetDocMetadata_ValidDocument(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	document, err := reader.GetDocMetadata(0)
	require.NoError(t, err)
	assert.Equal(t, uint32(0), document.DocumentID)
	assert.Equal(t, "/api/search", document.Route)
	assert.Equal(t, uint32(20), document.FieldLength)
}

func TestPeriwinkleIndexReader_GetDocMetadata_AllDocuments(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	doc1, err := reader.GetDocMetadata(1)
	require.NoError(t, err)
	assert.Equal(t, "/guide", doc1.Route)
	assert.Equal(t, uint32(12), doc1.FieldLength)

	doc2, err := reader.GetDocMetadata(2)
	require.NoError(t, err)
	assert.Equal(t, "/tutorial", doc2.Route)
	assert.Equal(t, uint32(14), doc2.FieldLength)
}

func TestPeriwinkleIndexReader_GetDocMetadata_OutOfBounds(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	_, err := reader.GetDocMetadata(99)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "out of range")
}

func TestPeriwinkleIndexReader_GetAllTerms_LoadedIndex(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	terms, err := reader.GetAllTerms()
	require.NoError(t, err)
	assert.Equal(t, []string{"api", "guide", "search", "tutorial"}, terms)
}

func TestPeriwinkleIndexReader_FindTermsWithPrefix_MatchingPrefix(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	terms, err := reader.FindTermsWithPrefix("s")
	require.NoError(t, err)
	assert.Equal(t, []string{"search"}, terms)
}

func TestPeriwinkleIndexReader_FindTermsWithPrefix_MultipleMatches(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	terms, err := reader.FindTermsWithPrefix("gu")
	require.NoError(t, err)
	assert.Equal(t, []string{"guide"}, terms)
}

func TestPeriwinkleIndexReader_FindTermsWithPrefix_NoMatches(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	terms, err := reader.FindTermsWithPrefix("z")
	require.NoError(t, err)
	assert.Nil(t, terms)
}

func TestPeriwinkleIndexReader_FindTermsWithPrefix_EmptyPrefix(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	terms, err := reader.FindTermsWithPrefix("")
	require.NoError(t, err)
	assert.Len(t, terms, 4)
}

func TestPeriwinkleIndexReader_FindTermsWithPrefix_ExactMatch(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	terms, err := reader.FindTermsWithPrefix("tutorial")
	require.NoError(t, err)
	assert.Equal(t, []string{"tutorial"}, terms)
}

func TestPeriwinkleIndexReader_GetTermStats_FoundTerm(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	stats, err := reader.GetTermStats("api")
	require.NoError(t, err)
	require.NotNil(t, stats)
	assert.Equal(t, "api", stats.Term)
	assert.Equal(t, uint32(1), stats.DocumentCount)
	assert.Equal(t, uint64(2), stats.TotalOccurrences)
	assert.InDelta(t, 1.2, stats.IDF, 0.01)
}

func TestPeriwinkleIndexReader_GetTermStats_MultiPostingTerm(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	stats, err := reader.GetTermStats("search")
	require.NoError(t, err)
	require.NotNil(t, stats)
	assert.Equal(t, "search", stats.Term)
	assert.Equal(t, uint32(2), stats.DocumentCount)
	assert.Equal(t, uint64(4), stats.TotalOccurrences)
}

func TestPeriwinkleIndexReader_GetTermStats_NotFound(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	_, err := reader.GetTermStats("nonexistent")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "term not found")
}

func TestPeriwinkleIndexReader_FindPhoneticTerms_FastMode(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	_, err := reader.FindPhoneticTerms("AP")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Smart mode")
}

func TestPeriwinkleIndexReader_GetIndexMetadata_LoadedIndex(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)

	metadata := reader.GetIndexMetadata()
	assert.Equal(t, true, metadata["loaded"])
	assert.Equal(t, search_dto.SearchModeNameFast, metadata["mode"])
	assert.Equal(t, "english", metadata["language"])
	assert.Equal(t, uint32(3), metadata["total_docs"])
	assert.Equal(t, uint32(4), metadata["vocab_size"])
	assert.NotZero(t, metadata["data_size_bytes"])
}

func TestPeriwinkleIndexReader_SmartMode_LoadIndex(t *testing.T) {
	t.Parallel()

	reader := NewPeriwinkleIndexReader()
	err := reader.LoadIndex(buildSmartTestPeriwinkleIndex(t))
	require.NoError(t, err)

	assert.Equal(t, search_dto.SearchModeSmart, reader.GetMode())
}

func TestPeriwinkleIndexReader_SmartMode_FindPhoneticTerms_Found(t *testing.T) {
	t.Parallel()

	reader := NewPeriwinkleIndexReader()
	require.NoError(t, reader.LoadIndex(buildSmartTestPeriwinkleIndex(t)))

	terms, err := reader.FindPhoneticTerms("AP")
	require.NoError(t, err)
	assert.Equal(t, []string{"api"}, terms)
}

func TestPeriwinkleIndexReader_SmartMode_FindPhoneticTerms_NotFound(t *testing.T) {
	t.Parallel()

	reader := NewPeriwinkleIndexReader()
	require.NoError(t, reader.LoadIndex(buildSmartTestPeriwinkleIndex(t)))

	terms, err := reader.FindPhoneticTerms("ZZZZ")
	require.NoError(t, err)
	assert.Nil(t, terms)
}

func TestPeriwinkleIndexReader_SmartMode_CorpusStats(t *testing.T) {
	t.Parallel()

	reader := NewPeriwinkleIndexReader()
	require.NoError(t, reader.LoadIndex(buildSmartTestPeriwinkleIndex(t)))

	stats := reader.GetCorpusStats()
	assert.Equal(t, uint32(2), stats.TotalDocuments)
	assert.Equal(t, uint32(2), stats.VocabSize)
}

func TestGetSearchIndex_PeriwinkleFormat(t *testing.T) {
	registryTestCleanup(t)

	data := buildTestPeriwinkleIndex(t)
	require.NoError(t, RegisterSearchIndex("fb-test", "fast", data))

	reader, err := GetSearchIndex("fb-test", "fast")
	require.NoError(t, err)
	require.NotNil(t, reader)

	stats := reader.GetCorpusStats()
	assert.Equal(t, uint32(3), stats.TotalDocuments)
}

func TestGetSearchIndexMetadata_PeriwinkleReader(t *testing.T) {
	registryTestCleanup(t)

	data := buildTestPeriwinkleIndex(t)
	require.NoError(t, RegisterSearchIndex("fb-meta", "fast", data))

	metadata, err := GetSearchIndexMetadata("fb-meta", "fast")
	require.NoError(t, err)

	assert.Equal(t, true, metadata["loaded"])
	assert.Equal(t, search_dto.SearchModeNameFast, metadata["mode"])
	assert.Equal(t, "english", metadata["language"])
	assert.Equal(t, uint32(3), metadata["total_docs"])
}

func TestPeriwinkleIndexReader_LoadIndex_RejectsInconsistentIndex(t *testing.T) {
	t.Parallel()

	validIndex := func() *search_index_pwk.SearchIndex {
		return &search_index_pwk.SearchIndex{
			Mode: search_index_pwk.SearchModeSmart,
			Terms: []search_index_pwk.Term{
				{Text: "api", Postings: []search_index_pwk.Posting{{DocumentID: 0, TermFrequency: 1}}},
			},
			Documents:      []search_index_pwk.DocumentMetadata{{FieldLength: 1, Route: "/api"}},
			PhoneticMap:    []search_index_pwk.PhoneticMapping{{Code: "AP", TermIndices: []uint32{0}}},
			TotalDocuments: 1,
			VocabularySize: 1,
		}
	}

	testCases := []struct {
		mutate func(*search_index_pwk.SearchIndex)
		name   string
	}{
		{name: "phonetic term index out of range", mutate: func(index *search_index_pwk.SearchIndex) {
			index.PhoneticMap[0].TermIndices = []uint32{0, 4_000_000_000}
		}},
		{name: "posting document out of range", mutate: func(index *search_index_pwk.SearchIndex) {
			index.Terms[0].Postings[0].DocumentID = 5
		}},
		{name: "vocabulary size mismatch", mutate: func(index *search_index_pwk.SearchIndex) {
			index.VocabularySize = 2
		}},
		{name: "total documents mismatch", mutate: func(index *search_index_pwk.SearchIndex) {
			index.TotalDocuments = 3
		}},
	}

	require.NoError(t, NewPeriwinkleIndexReader().LoadIndex(encodeTestPeriwinkleIndex(t, validIndex())))
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			index := validIndex()
			testCase.mutate(index)
			err := NewPeriwinkleIndexReader().LoadIndex(encodeTestPeriwinkleIndex(t, index))
			require.ErrorIs(t, err, errSearchIndexCorrupt)
			require.ErrorIs(t, err, errSearchIndexInconsistent)
		})
	}
}

func TestPeriwinkleIndexReader_UnloadedReader(t *testing.T) {
	t.Parallel()

	reader := NewPeriwinkleIndexReader()

	_, _, err := reader.GetTermPostings("api")
	assert.ErrorIs(t, err, errIndexNotLoaded)
	_, err = reader.GetDocMetadata(0)
	assert.ErrorIs(t, err, errIndexNotLoaded)
	_, err = reader.FindPhoneticTerms("AP")
	assert.ErrorIs(t, err, errIndexNotLoaded)
	_, err = reader.GetAllTerms()
	assert.ErrorIs(t, err, errIndexNotLoaded)
	_, err = reader.GetTermStats("api")
	assert.ErrorIs(t, err, errIndexNotLoaded)
	_, err = reader.FindTermsWithPrefix("a")
	assert.ErrorIs(t, err, errIndexNotLoaded)
	assert.Equal(t, search_dto.SearchModeFast, reader.GetMode())
	assert.Equal(t, "english", reader.GetLanguage())
	assert.Zero(t, reader.GetCorpusStats())
	assert.Equal(t, map[string]any{"loaded": false}, reader.GetIndexMetadata())
}

func TestPeriwinkleIndexReader_LoadIndex_EmptyData(t *testing.T) {
	t.Parallel()

	assert.ErrorIs(t, NewPeriwinkleIndexReader().LoadIndex(nil), errIndexDataEmpty)
}

func TestPeriwinkleIndexReader_LoadIndex_Truncated(t *testing.T) {
	t.Parallel()

	data := buildTestPeriwinkleIndex(t)
	for _, length := range []int{1, wire.HeaderSize - 1, wire.HeaderSize, len(data) / 2, len(data) - 1} {
		err := NewPeriwinkleIndexReader().LoadIndex(data[:length])
		assert.ErrorIs(t, err, errSearchIndexTruncated, "length %d", length)
		assert.Contains(t, err.Error(), "regenerate index")
	}
}

func TestPeriwinkleIndexReader_LoadIndex_Corrupt(t *testing.T) {
	t.Parallel()

	data := buildTestPeriwinkleIndex(t)
	corrupted := append([]byte(nil), data...)
	corrupted[len(corrupted)-1] ^= 0xff

	err := NewPeriwinkleIndexReader().LoadIndex(corrupted)
	assert.ErrorIs(t, err, errSearchIndexCorrupt)
}

func TestPeriwinkleIndexReader_LoadIndex_OtherSchema(t *testing.T) {
	t.Parallel()

	manifest, err := i18n_pwk.EncodeI18nManifest(nil, &i18n_pwk.I18nManifest{DefaultLocale: "en"}, wire.WithChecksum(true))
	require.NoError(t, err)

	err = NewPeriwinkleIndexReader().LoadIndex(manifest)
	assert.ErrorIs(t, err, errSearchSchemaVersionMismatch)
	assert.Contains(t, err.Error(), "regenerate index")
}

func TestPeriwinkleIndexReader_LoadIndex_FlatBufferEra(t *testing.T) {
	t.Parallel()

	legacy := make([]byte, 64)
	for index := range legacy {
		legacy[index] = byte(index * 7)
	}

	err := NewPeriwinkleIndexReader().LoadIndex(legacy)
	assert.ErrorIs(t, err, errSearchSchemaVersionMismatch)
}

func TestPeriwinkleIndexEncoder_RejectsNilAndDuplicateTerms(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleIndexEncoder()
	_, err := encoder.EncodeIndex(nil)
	assert.ErrorIs(t, err, errNilSearchIndex)

	_, err = encoder.EncodeIndex(&search_dto.BuiltIndex{
		Mode:  search_dto.SearchModeFast,
		Terms: []search_dto.BuiltTerm{{Text: "api"}, {Text: "api"}},
	})
	assert.Error(t, err)
}

func TestPeriwinkleIndexEncoder_SortsTerms(t *testing.T) {
	t.Parallel()

	encoded, err := NewPeriwinkleIndexEncoder().EncodeIndex(&search_dto.BuiltIndex{
		Mode:      search_dto.SearchModeSmart,
		Terms:     []search_dto.BuiltTerm{{Text: "zeta"}, {Text: "alpha"}, {Text: "mid"}},
		VocabSize: 3,
	})
	require.NoError(t, err)

	reader := NewPeriwinkleIndexReader()
	require.NoError(t, reader.LoadIndex(encoded))
	terms, err := reader.GetAllTerms()
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha", "mid", "zeta"}, terms)
	assert.Equal(t, search_dto.SearchModeSmart, reader.GetMode())
}

func TestPeriwinkleIndexReader_FindTermsWithPrefix_RespectsLimit(t *testing.T) {
	t.Parallel()

	reader := NewPeriwinkleIndexReader(withMaxPrefixTerms(2))
	require.NoError(t, reader.LoadIndex(buildTestPeriwinkleIndex(t)))

	terms, err := reader.FindTermsWithPrefix("")
	require.NoError(t, err)
	assert.Len(t, terms, 2)
}

func TestPeriwinkleIndexReader_GetDocMetadataRejectsLargestID(t *testing.T) {
	t.Parallel()

	_, err := newPeriwinkleTestReader(t).GetDocMetadata(^uint32(0))
	require.ErrorIs(t, err, errDocumentOutOfRange)
}

func TestPeriwinkleIndexReader_VocabularyAndParameters(t *testing.T) {
	t.Parallel()

	unloaded := NewPeriwinkleIndexReader()
	_, err := unloaded.Vocabulary()
	require.ErrorIs(t, err, errIndexNotLoaded)
	_, found := unloaded.GetIndexParameters()
	assert.False(t, found)

	reader := newPeriwinkleTestReader(t)
	vocabulary, err := reader.Vocabulary()
	require.NoError(t, err)
	var terms []string
	for term := range vocabulary {
		terms = append(terms, term)
		if len(terms) == 2 {
			break
		}
	}
	assert.Equal(t, []string{"api", "guide"}, terms)

	params, found := reader.GetIndexParameters()
	require.True(t, found)
	assert.Equal(t, 2, params.MinTokenLength)
	assert.Equal(t, 50, params.MaxTokenLength)
	assert.True(t, params.StopWordsEnabled)

	smart := NewPeriwinkleIndexReader()
	require.NoError(t, smart.LoadIndex(buildSmartTestPeriwinkleIndex(t)))
	_, found = smart.GetIndexParameters()
	assert.False(t, found)
}

func TestPeriwinkleIndexReader_GetDocMetadataUsesPosition(t *testing.T) {
	t.Parallel()

	reader := newPeriwinkleTestReader(t)
	document, err := reader.GetDocMetadata(1)
	require.NoError(t, err)
	assert.Equal(t, uint32(1), document.DocumentID)
	assert.Equal(t, "/guide", document.Route)

	_, err = reader.GetDocMetadata(3)
	require.ErrorIs(t, err, errDocumentOutOfRange)

	_, err = reader.GetTermStats("absent")
	require.ErrorIs(t, err, errTermNotFound)
}

func TestPostingViewsMatchMaterialisedPostings(t *testing.T) {
	for _, corpus := range loadTestCorpora(t) {
		for _, mode := range testModes {
			t.Run(corpus.name+"/"+mode.name, func(t *testing.T) {
				reader, err := loadSearchIndexReader(buildTestIndex(t, corpus.items, mode.mode), defaultSearchIndexReaderSettings())
				require.NoError(t, err)

				assertPostingViewsMatchSlices(t, reader)

				reference := materialisingReader{reader}
				for _, query := range rankingQueries {
					want := rankedResultFingerprint(runRankedQuery(t, reference, query))
					got := rankedResultFingerprint(runRankedQuery(t, reader, query))
					require.Equal(t, want, got, "ranked results of %q", query)
				}
			})
		}
	}
}

func collectVocabulary(t testing.TB, reader search_domain.IndexReaderPort) []string {
	t.Helper()

	vocabulary, err := reader.Vocabulary()
	require.NoError(t, err)
	return slices.Collect(vocabulary)
}
