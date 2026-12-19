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
	"iter"
	"strings"

	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
	"piko.sh/piko/internal/search/search_schema/search_index_pwk"
	"piko.sh/safeconv"
)

const (
	// metadataKeyLoaded is the index metadata key reporting whether an index is loaded.
	metadataKeyLoaded = "loaded"

	// metadataKeyFormat is the index metadata key naming the index encoding.
	metadataKeyFormat = "format"

	// metadataKeyMode is the index metadata key naming the search mode.
	metadataKeyMode = "mode"

	// metadataKeyLanguage is the index metadata key naming the stemmer language.
	metadataKeyLanguage = "language"

	// metadataKeyCollection is the index metadata key naming the indexed collection.
	metadataKeyCollection = "collection"

	// metadataKeyTotalDocuments is the index metadata key for the document count.
	metadataKeyTotalDocuments = "total_docs"

	// metadataKeyVocabularySize is the index metadata key for the number of terms.
	metadataKeyVocabularySize = "vocab_size"

	// metadataKeyAverageFieldLength is the index metadata key for the mean document length.
	metadataKeyAverageFieldLength = "avg_field_length"

	// metadataKeyDataSize is the index metadata key for the encoded index size.
	metadataKeyDataSize = "data_size_bytes"

	// metadataKeyBM25K1 is the index metadata key for the BM25 k1 parameter.
	metadataKeyBM25K1 = "bm25_k1"

	// metadataKeyBM25B is the index metadata key for the BM25 b parameter.
	metadataKeyBM25B = "bm25_b"

	// indexFormatNamePeriwinkle is the metadata name of the binary index encoding.
	indexFormatNamePeriwinkle = "periwinkle"
)

var (
	// errIndexNotLoaded is the error returned when the index is nil.
	errIndexNotLoaded = errors.New("index not loaded")

	// errIndexDataEmpty is returned when index data has zero length.
	errIndexDataEmpty = errors.New("index data is empty")

	// errSearchSchemaVersionMismatch identifies an index that needs rebuilding for the
	// current schema.
	errSearchSchemaVersionMismatch = errors.New("search index schema version mismatch")

	// errSearchIndexTruncated reports an incomplete search index.
	errSearchIndexTruncated = errors.New("search index is truncated")

	// errSearchIndexCorrupt indicates the search index failed verification.
	errSearchIndexCorrupt = errors.New("search index is corrupt")

	// errSearchIndexInconsistent reports an index whose counts or references disagree with
	// its contents.
	errSearchIndexInconsistent = errors.New("search index is inconsistent")

	// errPhoneticSearchRequiresSmartMode is returned by FindPhoneticTerms on a Fast index.
	errPhoneticSearchRequiresSmartMode = errors.New("phonetic search requires Smart mode index")

	// errDocumentOutOfRange is returned when a document ID is not in the index.
	errDocumentOutOfRange = errors.New("document ID out of range")

	// errTermNotFound is returned when a term is not in the index.
	errTermNotFound = errors.New("term not found")
)

// periwinkleIndexReaderOption configures a PeriwinkleIndexReader at construction.
type periwinkleIndexReaderOption func(*PeriwinkleIndexReader)

// PeriwinkleIndexReader queries a verified binary index in place.
//
// After loading, concurrent reads share immutable index bytes, including the storage for
// returned strings.
type PeriwinkleIndexReader struct {
	// data holds the frame bytes the view and every pinned string borrow from.
	data []byte

	// view holds the verified index root and borrows its bytes from data.
	view search_index_pwk.SearchIndexView

	// maxPrefixTerms bounds the number of terms returned by FindTermsWithPrefix.
	maxPrefixTerms int

	// loaded reports whether LoadIndex has succeeded.
	loaded bool
}

var (
	_ search_domain.IndexReaderPort = (*PeriwinkleIndexReader)(nil)

	_ search_domain.PostingList = periwinklePostingList{}
)

// periwinklePostingList is a PostingList that reads one term's postings in place from a
// verified index.
type periwinklePostingList struct {
	// term provides the postings from the verified index.
	term search_index_pwk.TermView
}

// Len returns the number of postings of the term.
//
// Returns int which is the posting count.
func (l periwinklePostingList) Len() int {
	return l.term.PostingsLen()
}

// At reads one posting by position.
//
// An index outside [0, Len()) causes a panic.
//
// Takes index (int) which selects the posting in document ID order.
//
// Returns search_domain.PostingInfo which is the decoded posting.
func (l periwinklePostingList) At(index int) search_domain.PostingInfo {
	return toPostingInfo(l.term.PostingsAt(index))
}

// NewPeriwinkleIndexReader creates a new index reader for Periwinkle data.
//
// Takes options (...periwinkleIndexReaderOption) which configure reader limits.
//
// Returns *PeriwinkleIndexReader which is ready for LoadIndex.
func NewPeriwinkleIndexReader(options ...periwinkleIndexReaderOption) *PeriwinkleIndexReader {
	reader := &PeriwinkleIndexReader{
		data:           nil,
		view:           search_index_pwk.SearchIndexView{},
		maxPrefixTerms: defaultMaxPrefixTerms,
		loaded:         false,
	}
	for _, option := range options {
		if option != nil {
			option(reader)
		}
	}
	return reader
}

// LoadIndex verifies a binary index before opening it for queries.
//
// Verification checks the checksum, schema, configured limits and strict ordering of
// terms, phonetic codes and postings. The reader then checks the stored counts,
// document IDs and phonetic term references. A failed load leaves the previous index
// intact.
//
// Keep data unchanged while the reader, its views or any returned strings are in use.
// A load must not overlap queries or another load on the same reader.
//
// Takes data ([]byte) which contains the encoded index.
//
// Returns error when the data is empty, truncated, corrupt, inconsistent or encoded with
// an incompatible schema.
func (r *PeriwinkleIndexReader) LoadIndex(data []byte) error {
	if len(data) == 0 {
		return errIndexDataEmpty
	}

	view, err := pwkframe.OpenWithScratch(searchIndexDefault, data, search_index_pwk.OpenSearchIndex)
	if err != nil {
		return describeSearchIndexOpenError(data, err)
	}

	if err := checkIndexConsistency(&view); err != nil {
		return fmt.Errorf("%w: %w", errSearchIndexCorrupt, err)
	}

	r.view = view
	r.data = data
	r.loaded = true
	return nil
}

// GetTermPostings copies a term's postings in document ID order.
//
// Takes term (string) which is the search term to look up.
//
// Returns []search_domain.PostingInfo which contains the posting list entries, or nil
// when the term is not in the index.
// Returns float64 which is the term's stored float32 IDF, or zero for an absent term.
// Returns error when the index is not loaded.
func (r *PeriwinkleIndexReader) GetTermPostings(term string) ([]search_domain.PostingInfo, float64, error) {
	if !r.loaded {
		return nil, 0, errIndexNotLoaded
	}

	termView, found := r.view.FindTerms(term)
	if !found {
		return nil, 0, nil
	}

	postingsCount := termView.PostingsLen()
	postings := make([]search_domain.PostingInfo, postingsCount)
	for index := range postingsCount {
		postings[index] = toPostingInfo(termView.PostingsAt(index))
	}

	return postings, float64(termView.InverseDocumentFrequency()), nil
}

// LookupPosting finds a term in one document without copying the posting list.
//
// Takes term (string) which is the search term to look up.
// Takes documentID (uint32) which identifies the document to find.
//
// Returns search_domain.PostingInfo which is the document's posting when found.
// Returns float64 which is the term's IDF widened from the stored float32, or zero when
// the term is not in the index.
// Returns bool which is true when the term occurs in the document.
// Returns error when the index is not loaded.
func (r *PeriwinkleIndexReader) LookupPosting(term string, documentID uint32) (search_domain.PostingInfo, float64, bool, error) {
	if !r.loaded {
		return search_domain.PostingInfo{}, 0, false, errIndexNotLoaded
	}

	termView, found := r.view.FindTerms(term)
	if !found {
		return search_domain.PostingInfo{}, 0, false, nil
	}

	idf := float64(termView.InverseDocumentFrequency())
	posting, found := termView.FindPostings(documentID)
	if !found {
		return search_domain.PostingInfo{}, idf, false, nil
	}

	return toPostingInfo(posting), idf, true, nil
}

// Postings returns a read-only view of a term's postings.
//
// Takes term (string) which is the search term to look up.
//
// Returns search_domain.PostingList which reads the term's postings, or nil when the term
// is not in the index.
// Returns float64 which is the stored float32 IDF widened to float64, or zero for an
// absent term.
// Returns error when the index is not loaded.
func (r *PeriwinkleIndexReader) Postings(term string) (search_domain.PostingList, float64, error) {
	if !r.loaded {
		return nil, 0, errIndexNotLoaded
	}

	termView, found := r.view.FindTerms(term)
	if !found {
		return nil, 0, nil
	}

	return periwinklePostingList{term: termView}, float64(termView.InverseDocumentFrequency()), nil
}

// GetDocMetadata returns metadata for a document by its position in the index.
//
// Takes documentID (uint32) which is the document identifier to look up.
//
// Returns search_domain.DocMetadataInfo which borrows the route and slug from the index.
// Returns error when the index is not loaded or the document ID is out of range.
func (r *PeriwinkleIndexReader) GetDocMetadata(documentID uint32) (search_domain.DocMetadataInfo, error) {
	if !r.loaded {
		return search_domain.DocMetadataInfo{}, errIndexNotLoaded
	}

	if uint64(documentID) >= safeconv.IntToUint64(r.view.DocumentsLen()) {
		return search_domain.DocMetadataInfo{}, fmt.Errorf("%w: %d", errDocumentOutOfRange, documentID)
	}

	document := r.view.DocumentsAt(int(documentID))
	return search_domain.DocMetadataInfo{
		DocumentID:  documentID,
		FieldLength: document.FieldLength(),
		Route:       document.RoutePinned(),
		Slug:        document.SlugPinned(),
	}, nil
}

// GetCorpusStats returns corpus-wide statistics.
//
// Returns search_domain.CorpusStats which contains document count, average field length,
// and vocabulary size, or an empty value when the index is not loaded.
func (r *PeriwinkleIndexReader) GetCorpusStats() search_domain.CorpusStats {
	if !r.loaded {
		return search_domain.CorpusStats{}
	}

	return search_domain.CorpusStats{
		TotalDocuments:     r.view.TotalDocuments(),
		AverageFieldLength: r.view.AverageFieldLength(),
		VocabSize:          r.view.VocabularySize(),
	}
}

// GetMode returns the index's search mode.
//
// Returns search_dto.SearchMode which defaults to SearchModeFast before loading.
func (r *PeriwinkleIndexReader) GetMode() search_dto.SearchMode {
	if !r.loaded {
		return search_dto.SearchModeFast
	}
	return fromPeriwinkleSearchMode(r.view.Mode())
}

// GetLanguage returns the index's language.
//
// Returns string which borrows the language name from the index, or "english" before
// loading.
func (r *PeriwinkleIndexReader) GetLanguage() string {
	if !r.loaded {
		return search_domain.LanguageEnglish
	}
	return r.view.LanguagePinned()
}

// GetIndexParameters returns the analysis settings stored in the index.
//
// Returns search_domain.IndexParametersInformation which holds the stored settings.
// Returns bool which is false when the index is not loaded or stores no settings.
func (r *PeriwinkleIndexReader) GetIndexParameters() (search_domain.IndexParametersInformation, bool) {
	if !r.loaded {
		return search_domain.IndexParametersInformation{}, false
	}
	params, found := r.view.Parameters()
	if !found {
		return search_domain.IndexParametersInformation{}, false
	}
	return search_domain.IndexParametersInformation{
		MinTokenLength:   int(params.MinTokenLength()),
		MaxTokenLength:   int(params.MaxTokenLength()),
		StopWordsEnabled: params.StopWordsEnabled(),
	}, true
}

// FindPhoneticTerms finds the Smart mode terms that share a phonetic code.
//
// Takes phoneticCode (string) which specifies the phonetic code to search for.
//
// Returns []string which contains all terms matching the phonetic code, or nil when the
// code is not in the index.
// Returns error when the index is not loaded or is not in Smart mode.
func (r *PeriwinkleIndexReader) FindPhoneticTerms(phoneticCode string) ([]string, error) {
	if !r.loaded {
		return nil, errIndexNotLoaded
	}

	if r.view.Mode() != search_index_pwk.SearchModeSmart {
		return nil, errPhoneticSearchRequiresSmartMode
	}

	mapping, found := r.view.FindPhoneticMap(phoneticCode)
	if !found {
		return nil, nil
	}

	terms := make([]string, 0, mapping.TermIndicesLen())
	for termIndex := range mapping.TermIndices() {
		terms = append(terms, r.view.TermsAt(int(termIndex)).TextPinned())
	}

	return terms, nil
}

// GetAllTerms builds a new slice of all terms whose strings borrow the index bytes.
//
// Returns []string which contains all terms in sorted order.
// Returns error when the index is not loaded.
func (r *PeriwinkleIndexReader) GetAllTerms() ([]string, error) {
	if !r.loaded {
		return nil, errIndexNotLoaded
	}

	terms := make([]string, r.view.TermsLen())
	for index := range terms {
		terms[index] = r.view.TermsAt(index).TextPinned()
	}

	return terms, nil
}

// Vocabulary iterates over the terms in sorted order without copying them.
//
// Returns iter.Seq[string] which yields each term, borrowed from the index bytes.
// Returns error when the index is not loaded.
func (r *PeriwinkleIndexReader) Vocabulary() (iter.Seq[string], error) {
	if !r.loaded {
		return nil, errIndexNotLoaded
	}

	return func(yield func(string) bool) {
		for term := range r.view.Terms() {
			if !yield(term.TextPinned()) {
				return
			}
		}
	}, nil
}

// GetTermStats counts a term's occurrences across the index.
//
// Takes term (string) which specifies the term to look up in the index.
//
// Returns *search_domain.TermStats which contains the term's document count, total
// occurrences, and IDF score.
// Returns error when the index is not loaded or the term is not found.
func (r *PeriwinkleIndexReader) GetTermStats(term string) (*search_domain.TermStats, error) {
	if !r.loaded {
		return nil, errIndexNotLoaded
	}

	termView, found := r.view.FindTerms(term)
	if !found {
		return nil, fmt.Errorf("%w: %q", errTermNotFound, term)
	}

	var totalOccurrences uint64
	for posting := range termView.Postings() {
		totalOccurrences += uint64(posting.TermFrequency())
	}

	return &search_domain.TermStats{
		Term:             termView.TextPinned(),
		DocumentCount:    safeconv.IntToUint32(termView.PostingsLen()),
		TotalOccurrences: totalOccurrences,
		IDF:              float64(termView.InverseDocumentFrequency()),
	}, nil
}

// FindTermsWithPrefix finds terms that start with a prefix up to the reader's limit.
//
// Takes prefix (string) which specifies the prefix to match against terms.
//
// Returns []string which contains the first matches in sorted order, or nil for no match.
// Returns error when the index is not loaded.
func (r *PeriwinkleIndexReader) FindTermsWithPrefix(prefix string) ([]string, error) {
	if !r.loaded {
		return nil, errIndexNotLoaded
	}

	termCount := r.view.TermsLen()
	var results []string
	for index := r.view.LowerBoundTerms(prefix); index < termCount && len(results) < r.maxPrefixTerms; index++ {
		termText := r.view.TermsAt(index).TextPinned()
		if !strings.HasPrefix(termText, prefix) {
			break
		}
		results = append(results, termText)
	}

	return results, nil
}

// GetIndexMetadata reports the index's load status, statistics and parameters.
//
// Returns map[string]any which contains index statistics and parameters, or a minimal map
// indicating the index is not loaded.
func (r *PeriwinkleIndexReader) GetIndexMetadata() map[string]any {
	if !r.loaded {
		return map[string]any{
			metadataKeyLoaded: false,
		}
	}

	var bm25K1, bm25B float32
	params, hasParameters := r.view.Parameters()
	if hasParameters {
		bm25K1 = params.BM25K1()
		bm25B = params.BM25B()
	}

	return map[string]any{
		metadataKeyLoaded:             true,
		metadataKeyFormat:             indexFormatNamePeriwinkle,
		metadataKeyMode:               r.GetMode().Name(),
		metadataKeyLanguage:           r.GetLanguage(),
		metadataKeyCollection:         r.view.CollectionNamePinned(),
		metadataKeyTotalDocuments:     r.view.TotalDocuments(),
		metadataKeyVocabularySize:     r.view.VocabularySize(),
		metadataKeyAverageFieldLength: r.view.AverageFieldLength(),
		metadataKeyBM25K1:             bm25K1,
		metadataKeyBM25B:              bm25B,
		metadataKeyDataSize:           len(r.data),
	}
}

// withMaxPrefixTerms limits the number of terms returned by FindTermsWithPrefix.
//
// Takes limit (int) which sets the maximum number of matches when positive.
//
// Returns periwinkleIndexReaderOption which configures the prefix result cap.
func withMaxPrefixTerms(limit int) periwinkleIndexReaderOption {
	return func(reader *PeriwinkleIndexReader) {
		if limit > 0 {
			reader.maxPrefixTerms = limit
		}
	}
}

// toPostingInfo converts a posting view into the domain posting.
//
// Takes posting (search_index_pwk.PostingView) which is the verified posting.
//
// Returns search_domain.PostingInfo which holds the posting's fields.
func toPostingInfo(posting search_index_pwk.PostingView) search_domain.PostingInfo {
	return search_domain.PostingInfo{
		DocumentID:    posting.DocumentID(),
		TermFrequency: posting.TermFrequency(),
		FieldID:       posting.FieldID(),
	}
}

// checkIndexConsistency checks the stored counts and references that frame verification
// treats as plain numbers.
//
// Takes view (*search_index_pwk.SearchIndexView) which is the verified index.
//
// Returns error which wraps errSearchIndexInconsistent and describes the first mismatch,
// or nil when the index is consistent.
func checkIndexConsistency(view *search_index_pwk.SearchIndexView) error {
	termCount := view.TermsLen()
	if int64(view.VocabularySize()) != int64(termCount) {
		return fmt.Errorf("%w: vocabulary size %d but %d terms", errSearchIndexInconsistent, view.VocabularySize(), termCount)
	}
	documentCount := view.DocumentsLen()
	if int64(view.TotalDocuments()) != int64(documentCount) {
		return fmt.Errorf("%w: total documents %d but %d documents", errSearchIndexInconsistent, view.TotalDocuments(), documentCount)
	}
	for term := range view.Terms() {
		if term.PostingsLen() == 0 {
			continue
		}
		last := term.PostingsAt(term.PostingsLen() - 1).DocumentID()
		if int64(last) >= int64(documentCount) {
			return fmt.Errorf("%w: term %q refers to document %d of %d", errSearchIndexInconsistent, term.Text(), last, documentCount)
		}
	}
	for mapping := range view.PhoneticMap() {
		for termIndex := range mapping.TermIndices() {
			if int64(termIndex) >= int64(termCount) {
				return fmt.Errorf("%w: phonetic code %q refers to term %d of %d", errSearchIndexInconsistent, mapping.Code(), termIndex, termCount)
			}
		}
	}
	return nil
}

// describeSearchIndexOpenError distinguishes a schema mismatch from a damaged search
// index.
//
// Takes data ([]byte) which is the index that failed to open.
// Takes err (error) which is the verification failure from Periwinkle.
//
// Returns error which wraps errSearchIndexTruncated, errSearchSchemaVersionMismatch or
// errSearchIndexCorrupt, together with err.
func describeSearchIndexOpenError(data []byte, err error) error {
	switch {
	case pwkframe.IsTruncated(data, err):
		return fmt.Errorf("%w (regenerate index): %w", errSearchIndexTruncated, err)
	case pwkframe.IsSchemaMismatch(err):
		return fmt.Errorf("%w (regenerate index): %w", errSearchSchemaVersionMismatch, err)
	default:
		return fmt.Errorf("%w: %w", errSearchIndexCorrupt, err)
	}
}

// fromPeriwinkleSearchMode converts a verified index mode to the domain search mode.
//
// Takes mode (search_index_pwk.SearchMode) which is the decoded enum value.
//
// Returns search_dto.SearchMode which is the equivalent domain search mode.
func fromPeriwinkleSearchMode(mode search_index_pwk.SearchMode) search_dto.SearchMode {
	if mode == search_index_pwk.SearchModeSmart {
		return search_dto.SearchModeSmart
	}
	return search_dto.SearchModeFast
}
