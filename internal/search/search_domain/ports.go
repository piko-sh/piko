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

package search_domain

import (
	"context"
	"iter"

	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/search/search_dto"
)

// IndexBuilderPort builds Fast or Smart indexes from collection items.
type IndexBuilderPort interface {
	// BuildIndex analyses collection items and encodes an index using the requested mode.
	//
	// Takes collectionName (string) which identifies the collection to index.
	// Takes items ([]collection_dto.ContentItem) which contains the content to analyse.
	// Takes mode (search_dto.SearchMode) which sets the linguistic analysis level.
	// Takes config (IndexBuildConfig) which provides build settings.
	//
	// Returns []byte which is the serialised index ready for disk.
	// Returns error when indexing fails.
	BuildIndex(
		ctx context.Context,
		collectionName string,
		items []collection_dto.ContentItem,
		mode search_dto.SearchMode,
		config IndexBuildConfig,
	) ([]byte, error)
}

// IndexEncoderPort encodes a completed index in binary form.
type IndexEncoderPort interface {
	// EncodeIndex serialises a built search index.
	//
	// Takes index (*search_dto.BuiltIndex) which is the built index, with terms sorted by
	// text, postings sorted by document ID and phonetic mappings sorted by code.
	//
	// Returns []byte which is the encoded index ready for disk.
	// Returns error when the index cannot be encoded.
	EncodeIndex(index *search_dto.BuiltIndex) ([]byte, error)
}

// IndexReaderPort supports concurrent, read-only queries on a loaded search index.
type IndexReaderPort interface {
	// GetTermPostings returns the posting list for a given term.
	//
	// Takes term (string) which is the word to look up in the index.
	//
	// Returns []PostingInfo which contains the documents where the term appears.
	// Returns float64 which is the inverse document frequency of the term.
	// Returns error when the lookup fails.
	// Returns nil for the posting list if the term is not found in the index.
	GetTermPostings(term string) ([]PostingInfo, float64, error)

	// LookupPosting finds a term in one document without copying the posting list.
	//
	// Takes term (string) which is the word to look up in the index.
	// Takes documentID (uint32) which identifies the document to find.
	//
	// Returns PostingInfo which is the document's posting when found.
	// Returns float64 which is the inverse document frequency of the term, or zero when the
	// term is not in the index.
	// Returns bool which is true when the term occurs in the document.
	// Returns error when the lookup fails.
	LookupPosting(term string, documentID uint32) (posting PostingInfo, idf float64, found bool, err error)

	// Postings returns a read-only view of a term's posting list.
	//
	// Takes term (string) which is the word to look up in the index.
	//
	// Returns PostingList which reads the term's postings in document ID order, or nil when
	// the term is not in the index.
	// Returns float64 which is the inverse document frequency of the term.
	// Returns error when the lookup fails.
	Postings(term string) (PostingList, float64, error)

	// GetDocMetadata returns scoring metadata for a specific document.
	//
	// Takes documentID (uint32) which identifies the document.
	//
	// Returns DocMetadataInfo which contains the document's scoring metadata.
	// Returns error when the document cannot be found or read.
	GetDocMetadata(documentID uint32) (DocMetadataInfo, error)

	// GetCorpusStats returns global statistics needed for BM25 scoring.
	//
	// Returns CorpusStats which holds the corpus-wide scoring statistics.
	GetCorpusStats() CorpusStats

	// GetMode returns the search mode this index was built with.
	//
	// Returns search_dto.SearchMode which is the mode the index was built with.
	GetMode() search_dto.SearchMode

	// GetLanguage returns the language this index was built with.
	//
	// Returns string which is the language the index was built with.
	GetLanguage() string

	// FindPhoneticTerms returns all terms that match a phonetic code. Only works with Smart
	// mode indexes.
	//
	// Takes phoneticCode (string) which is the phonetic code to search for.
	//
	// Returns []string which contains all matching terms.
	// Returns error when the search fails.
	FindPhoneticTerms(phoneticCode string) ([]string, error)

	// Vocabulary iterates over every term in the index in sorted order without copying the
	// vocabulary.
	//
	// Returns iter.Seq[string] which yields each term once.
	// Returns error when the index is not loaded.
	Vocabulary() (iter.Seq[string], error)

	// GetIndexParameters returns the settings the index was built with.
	//
	// Returns IndexParametersInformation which holds the stored build settings.
	// Returns bool which is false when the index does not store its settings.
	GetIndexParameters() (IndexParametersInformation, bool)

	// FindTermsWithPrefix returns all terms in the index that start with the given prefix.
	//
	// Uses binary search for efficient O(log n) lookup. Used for prefix matching to expand
	// partial queries (e.g., "doc" -> ["docs", "documentation"]).
	//
	// Takes prefix (string) which is the term prefix to search for.
	//
	// Returns []string which contains all matching terms.
	// Returns error when the search operation fails.
	FindTermsWithPrefix(prefix string) ([]string, error)
}

// ScoreResult contains the complete result of scoring a document against a query. This
// enables both aggregate relevance ranking and per-field score breakdown.
type ScoreResult struct {
	// FieldScores holds the score contribution from each field, keyed by field name (e.g.,
	// "title", "content", "excerpt"). Useful for understanding why a document ranked where
	// it did.
	FieldScores map[string]float64

	// Score is the total BM25 relevance score for the document. It is the sum of all field
	// scores and is used to rank search results.
	Score float64
}

// ScorerPort scores documents against a query and must support concurrent searches.
type ScorerPort interface {
	// Score calculates how relevant a document is for the given query terms.
	//
	// Takes queryTerms ([]string) which contains the words to search for.
	// Takes documentID (uint32) which identifies the document to score.
	// Takes reader (IndexReaderPort) which provides access to the search index.
	// Takes config (search_dto.SearchConfig) which controls how scoring works.
	//
	// Returns ScoreResult which contains the total score and a breakdown by field.
	// Returns error when the score cannot be calculated.
	Score(
		ctx context.Context,
		queryTerms []string,
		documentID uint32,
		reader IndexReaderPort,
		config search_dto.SearchConfig,
	) (ScoreResult, error)
}

// QueryProcessorPort runs queries and must support concurrent searches on the same index.
type QueryProcessorPort interface {
	// Search runs a query against an index and returns ranked results. The results contain
	// document IDs that can be used to fetch full documents from the collection.
	//
	// Takes query (string) which is the search text to match.
	// Takes reader (IndexReaderPort) which provides access to the search index.
	// Takes scorer (ScorerPort) which ranks the matching results.
	// Takes config (search_dto.SearchConfig) which sets search options.
	//
	// Returns []QueryResult which contains the ranked document matches.
	// Returns error when the search fails.
	Search(
		ctx context.Context,
		query string,
		reader IndexReaderPort,
		scorer ScorerPort,
		config search_dto.SearchConfig,
	) ([]QueryResult, error)
}

// IndexBuildConfig contains parameters for index construction.
type IndexBuildConfig struct {
	// FieldWeights maps field names to their weight multipliers for scoring.
	FieldWeights map[string]float64

	// Language specifies the language for stemming, defaulting to "english" with support for
	// "spanish", "french", "russian", "swedish", "norwegian", and "hungarian".
	Language string

	// SearchableMetadataFields specifies which metadata fields to index for search. The
	// index builder checks both lowercase and capitalised variants of each field name.
	//
	// Supported field types:
	//   - String fields: "title", "description", "author"
	//   - Array fields: "tags", "keywords", "categories" (joined with spaces)
	//   - Field names are case-insensitive: "tags" matches both "tags" and "Tags"
	//
	// The RawContent field (the markdown body) is always indexed regardless of this setting.
	SearchableMetadataFields []string

	// BM25K1 controls how fast term frequency gains shrink; default is 1.2.
	BM25K1 float64

	// BM25B is the length normalisation factor for BM25 scoring; default is 0.75.
	BM25B float64

	// MinTokenLength is the shortest token length to index; default is 2.
	MinTokenLength int

	// MaxTokenLength is the maximum length of tokens to index; default is 50.
	MaxTokenLength int

	// AnalysisMode specifies how text is processed during indexing.
	AnalysisMode search_dto.SearchMode

	// StopWordsEnabled controls whether to filter out stop words; default is true.
	StopWordsEnabled bool
}

// PostingInfo represents a decoded posting entry from the search index.
type PostingInfo struct {
	// DocumentID is the unique document identifier used to find and score documents.
	DocumentID uint32

	// TermFrequency is the number of times the term appears in the document.
	TermFrequency uint16

	// FieldID identifies which field this posting is from (0=title, 1=content).
	FieldID uint8
}

// PostingList provides a read-only view of postings sorted by document ID.
//
// Concurrent reads are safe. Keep the reader alive while using the list.
type PostingList interface {
	// Len returns the number of postings in the list.
	//
	// Returns int which is the posting count.
	Len() int

	// At reads one posting by position.
	//
	// An out-of-range index can panic.
	//
	// Takes index (int) which is a position in [0, Len()).
	//
	// Returns PostingInfo which is the posting at that position.
	At(index int) PostingInfo
}

// DocMetadataInfo holds metadata about a document in the search index.
type DocMetadataInfo struct {
	// Route is the URL path of the collection item.
	Route string

	// Slug is the lookup key of the collection item.
	Slug string

	// DocumentID is the document's position in the index.
	DocumentID uint32

	// FieldLength is the number of tokens in the document.
	FieldLength uint32
}

// IndexParametersInformation holds the analysis settings an index was built with, so
// queries can be analysed the same way.
type IndexParametersInformation struct {
	// MinTokenLength is the shortest token, in runes, the index keeps.
	MinTokenLength int

	// MaxTokenLength is the longest token, in runes, the index keeps.
	MaxTokenLength int

	// StopWordsEnabled reports whether stop words were removed while indexing.
	StopWordsEnabled bool
}

// CorpusStats holds statistics about the full document collection for search scoring.
type CorpusStats struct {
	// TotalDocuments is the total number of documents in the corpus.
	TotalDocuments uint32

	// AverageFieldLength is the average document length across the corpus.
	AverageFieldLength float32

	// VocabSize is the total number of unique terms in the corpus.
	VocabSize uint32
}

// QueryResult holds a search result before it is hydrated with full data.
type QueryResult struct {
	// FieldScores maps each field name to its individual score.
	FieldScores map[string]float64

	// Score is the BM25 relevance score; higher values indicate better matches.
	Score float64

	// DocumentID is the unique document identifier used to look up document metadata.
	DocumentID uint32
}

// TermStats holds statistics about a term in the search index.
type TermStats struct {
	// Term is the text being analysed.
	Term string

	// DocumentCount is the number of documents that contain this term.
	DocumentCount uint32

	// TotalOccurrences is the total number of times this term appears.
	TotalOccurrences uint64

	// IDF holds the pre-computed inverse document frequency.
	IDF float64
}

// DefaultIndexBuildConfig returns default settings for building a search index.
//
// Returns IndexBuildConfig which contains settings for English language.
func DefaultIndexBuildConfig() IndexBuildConfig {
	return DefaultIndexBuildConfigForLanguage(LanguageEnglish)
}

// DefaultIndexBuildConfigForLanguage returns default index settings for a specific
// language.
//
// Takes language (string) which specifies the language used for text analysis.
//
// Returns IndexBuildConfig which contains the default settings for the given language.
func DefaultIndexBuildConfigForLanguage(language string) IndexBuildConfig {
	return IndexBuildConfig{
		BM25K1:           BM25DefaultK1,
		BM25B:            BM25DefaultB,
		Language:         language,
		MinTokenLength:   DefaultMinTokenLength,
		MaxTokenLength:   DefaultMaxTokenLength,
		StopWordsEnabled: true,
		FieldWeights: map[string]float64{
			"title":   DefaultFieldWeightTitle,
			"content": DefaultFieldWeightContent,
			"excerpt": DefaultFieldWeightExcerpt,
		},
		AnalysisMode: search_dto.SearchModeFast,
		SearchableMetadataFields: []string{
			"title",
			"description",
			"tags",
			"keywords",
			"category",
			"section",
		},
	}
}
