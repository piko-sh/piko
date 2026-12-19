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
	"errors"
	"fmt"
	"sync"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
	"piko.sh/piko/internal/search/search_schema/search_index_pwk"
)

const (
	// maxPooledSearchIndexBytes caps the encoded frame size whose builder is returned to the
	// pool, so one huge search index does not retain a large scratch allocation.
	maxPooledSearchIndexBytes = 4 << 20
)

var (
	// errNilSearchIndex is returned when a nil index is passed to the encoder.
	errNilSearchIndex = errors.New("search index is nil")

	// searchIndexBuilderPool lends each encode a builder for exclusive use.
	searchIndexBuilderPool = sync.Pool{
		New: func() any {
			return new(search_index_pwk.SearchIndexBuilder)
		},
	}

	// searchIndexEncodeOptions enables CRC32C checksums and rejects invalid UTF-8.
	searchIndexEncodeOptions = wire.ApplyEncodeOptions(
		wire.WithChecksum(true),
		wire.WithInvalidUTF8(wire.UTF8Reject),
	)
)

// PeriwinkleIndexEncoder writes binary search indexes and supports concurrent use.
type PeriwinkleIndexEncoder struct{}

var (
	_ search_domain.IndexEncoderPort = (*PeriwinkleIndexEncoder)(nil)
)

// NewPeriwinkleIndexEncoder creates an encoder for binary Periwinkle search indexes.
//
// Returns *PeriwinkleIndexEncoder which is ready for use.
func NewPeriwinkleIndexEncoder() *PeriwinkleIndexEncoder {
	return &PeriwinkleIndexEncoder{}
}

// EncodeIndex writes a checksummed index with terms sorted by text, postings sorted by
// document ID and phonetic mappings sorted by code.
//
// Phonetic term indexes are preserved and must already refer to positions in the sorted
// term list. The frame is checked against the reader limits before it is returned.
//
// Takes index (*search_dto.BuiltIndex) which is the built index.
//
// Returns []byte which holds the encoded frame independently of index.
// Returns error when index is nil, keys repeat within a sorted list, a string contains
// invalid UTF-8 or the frame exceeds the reader limits.
func (*PeriwinkleIndexEncoder) EncodeIndex(index *search_dto.BuiltIndex) ([]byte, error) {
	if index == nil {
		return nil, errNilSearchIndex
	}
	builder, ok := searchIndexBuilderPool.Get().(*search_index_pwk.SearchIndexBuilder)
	if !ok {
		builder = new(search_index_pwk.SearchIndexBuilder)
	}
	builder.Reset()
	searchIndexDefault.Ensure()
	encoded, err := builder.EncodeWithOptions(nil, toPeriwinkleSearchIndex(builder, index), searchIndexEncodeOptions)
	if err == nil && len(encoded) <= maxPooledSearchIndexBytes {
		builder.Reset()
		searchIndexBuilderPool.Put(builder)
	}
	if err != nil {
		return nil, fmt.Errorf("encoding search index for collection %q: %w", index.CollectionName, err)
	}
	return encoded, nil
}

// toPeriwinkleSearchIndex converts the built index into the generated root record.
//
// Takes builder (*search_index_pwk.SearchIndexBuilder) which holds the records until its
// next encode or reset.
// Takes index (*search_dto.BuiltIndex) which is the built index.
//
// Returns *search_index_pwk.SearchIndex which shares strings, field weights and
// phonetic term indices with index.
func toPeriwinkleSearchIndex(builder *search_index_pwk.SearchIndexBuilder, index *search_dto.BuiltIndex) *search_index_pwk.SearchIndex {
	record := builder.NewSearchIndex()
	*record = search_index_pwk.SearchIndex{
		Mode:               toPeriwinkleSearchMode(index.Mode),
		Terms:              toPeriwinkleTerms(builder, index.Terms),
		Documents:          toPeriwinkleDocuments(builder, index.Documents),
		PhoneticMap:        toPeriwinklePhoneticMap(builder, index.PhoneticMap),
		TotalDocuments:     index.TotalDocuments,
		AverageFieldLength: index.AverageFieldLength,
		VocabularySize:     index.VocabSize,
		CollectionName:     index.CollectionName,
		Language:           index.Language,
		Parameters:         toPeriwinkleIndexParameters(builder, &index.Params),
	}
	return record
}

// toPeriwinkleSearchMode maps the domain search mode onto the generated enum.
//
// Takes mode (search_dto.SearchMode) which is the mode the index was built with.
//
// Returns search_index_pwk.SearchMode which is Smart for SearchModeSmart and Fast
// otherwise.
func toPeriwinkleSearchMode(mode search_dto.SearchMode) search_index_pwk.SearchMode {
	if mode == search_dto.SearchModeSmart {
		return search_index_pwk.SearchModeSmart
	}
	return search_index_pwk.SearchModeFast
}

// toPeriwinkleTerms converts the vocabulary into generated term records.
//
// Takes builder (*search_index_pwk.SearchIndexBuilder) which holds the records.
// Takes terms ([]search_dto.BuiltTerm) which holds the terms, sorted by text.
//
// Returns []search_index_pwk.Term which holds one record per term, or nil when there are
// none.
func toPeriwinkleTerms(builder *search_index_pwk.SearchIndexBuilder, terms []search_dto.BuiltTerm) []search_index_pwk.Term {
	if len(terms) == 0 {
		return nil
	}
	records := builder.MakeTerms(len(terms))
	for index := range terms {
		term := &terms[index]
		records[index] = search_index_pwk.Term{
			Text:                     term.Text,
			Original:                 term.Original,
			Phonetic:                 term.Phonetic,
			Postings:                 toPeriwinklePostings(builder, term.Postings),
			InverseDocumentFrequency: term.IDF,
		}
	}
	return records
}

// toPeriwinklePostings converts postings into generated inline posting structs.
//
// Takes builder (*search_index_pwk.SearchIndexBuilder) which holds the postings.
// Takes postings ([]search_dto.BuiltPosting) which holds the postings, sorted by document
// ID.
//
// Returns []search_index_pwk.Posting which holds one struct per posting, or nil when
// there are none.
func toPeriwinklePostings(builder *search_index_pwk.SearchIndexBuilder, postings []search_dto.BuiltPosting) []search_index_pwk.Posting {
	if len(postings) == 0 {
		return nil
	}
	converted := builder.MakePostings(len(postings))
	for index := range postings {
		converted[index] = search_index_pwk.Posting{
			DocumentID:    postings[index].DocumentID,
			TermFrequency: postings[index].TermFrequency,
			FieldID:       postings[index].FieldID,
		}
	}
	return converted
}

// toPeriwinkleDocuments converts the document metadata into generated records.
//
// Takes builder (*search_index_pwk.SearchIndexBuilder) which holds the records.
// Takes documents ([]search_dto.BuiltDocument) which holds the metadata, indexed by
// document ID.
//
// Returns []search_index_pwk.DocumentMetadata which holds one record per document, or nil
// when there are none.
func toPeriwinkleDocuments(builder *search_index_pwk.SearchIndexBuilder, documents []search_dto.BuiltDocument) []search_index_pwk.DocumentMetadata {
	if len(documents) == 0 {
		return nil
	}
	records := builder.MakeDocumentMetadatas(len(documents))
	for index := range documents {
		records[index] = search_index_pwk.DocumentMetadata{
			FieldLength: documents[index].FieldLength,
			Slug:        documents[index].Slug,
			Route:       documents[index].Route,
		}
	}
	return records
}

// toPeriwinklePhoneticMap converts the phonetic map into generated records.
//
// Takes builder (*search_index_pwk.SearchIndexBuilder) which holds the records.
// Takes mappings ([]search_dto.BuiltPhoneticMapping) which holds the mappings, sorted by
// code.
//
// Returns []search_index_pwk.PhoneticMapping which shares the term index slices with
// mappings, or nil for an empty input.
func toPeriwinklePhoneticMap(builder *search_index_pwk.SearchIndexBuilder, mappings []search_dto.BuiltPhoneticMapping) []search_index_pwk.PhoneticMapping {
	if len(mappings) == 0 {
		return nil
	}
	records := builder.MakePhoneticMappings(len(mappings))
	for index := range mappings {
		records[index] = search_index_pwk.PhoneticMapping{
			Code:        mappings[index].Code,
			TermIndices: mappings[index].TermIndices,
		}
	}
	return records
}

// toPeriwinkleIndexParameters converts the index settings and shares the field weights slice
// with params.
//
// Takes builder (*search_index_pwk.SearchIndexBuilder) which holds the record.
// Takes params (*search_dto.BuiltIndexParameters) which holds the build settings.
//
// Returns *search_index_pwk.IndexParameters which holds the index settings.
func toPeriwinkleIndexParameters(builder *search_index_pwk.SearchIndexBuilder, params *search_dto.BuiltIndexParameters) *search_index_pwk.IndexParameters {
	record := builder.NewIndexParameters()
	*record = search_index_pwk.IndexParameters{
		BM25K1:           params.BM25K1,
		BM25B:            params.BM25B,
		MinTokenLength:   params.MinTokenLength,
		MaxTokenLength:   params.MaxTokenLength,
		StopWordsEnabled: params.StopWordsEnabled,
		FieldWeights:     params.FieldWeights,
	}
	return record
}
