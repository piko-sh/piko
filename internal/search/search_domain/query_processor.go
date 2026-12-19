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
	"cmp"
	"container/heap"
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
	"unicode/utf8"

	"piko.sh/piko/internal/linguistics/linguistics_domain"
	"piko.sh/piko/internal/search/search_dto"
)

const (
	// DefaultMaxQueryBytes is the longest query, in bytes, a processor accepts by default.
	DefaultMaxQueryBytes = 4096

	// DefaultMaxQueryTerms is the largest number of analysed terms a processor accepts in
	// one query by default.
	DefaultMaxQueryTerms = 64

	// defaultFuzzySimilarity is the Jaro-Winkler similarity used when a search sets no
	// threshold.
	defaultFuzzySimilarity = 0.85

	// defaultFuzzyMaxResults is the number of fuzzy expansions used when a search sets no
	// limit.
	defaultFuzzyMaxResults = 3

	// vocabularyCancelCheckInterval is how many vocabulary terms a fuzzy scan reads between
	// context cancellation checks.
	vocabularyCancelCheckInterval = 1024
)

var (
	// ErrQueryTooLong is returned when a query exceeds the processor's byte limit.
	ErrQueryTooLong = errors.New("search query exceeds maximum length")

	// ErrTooManyQueryTerms is returned when a query has more terms than the processor
	// allows.
	ErrTooManyQueryTerms = errors.New("search query has too many terms")
)

// QueryProcessorOption configures a QueryProcessor at construction.
type QueryProcessorOption func(*QueryProcessor)

// QueryProcessor runs Fast or Smart queries and supports concurrent searches against the
// same index.
type QueryProcessor struct {
	// analyser processes query text into tokens for search matching.
	analyser linguistics_domain.AnalyserPort

	// phoneticEncoder computes the phonetic code of a query term in Smart mode.
	phoneticEncoder *linguistics_domain.PhoneticEncoder

	// maxQueryBytes bounds the byte length of a query.
	maxQueryBytes int

	// maxQueryTerms bounds the number of analysed terms in a query.
	maxQueryTerms int
}

// resultHeap is a min-heap of query results that keeps the best results seen so far.
type resultHeap []QueryResult

// Len returns the number of results in the heap.
//
// Returns int which is the heap size.
func (h resultHeap) Len() int { return len(h) }

// Less reports whether result i ranks below result j, so the worst result is on top.
//
// Takes i (int) which is the first position.
// Takes j (int) which is the second position.
//
// Returns bool which is true when result i ranks after result j.
func (h resultHeap) Less(i, j int) bool { return compareQueryResults(h[i], h[j]) > 0 }

// Swap exchanges two results.
//
// Takes i (int) which is the first position.
// Takes j (int) which is the second position.
func (h resultHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

// Push appends a QueryResult to the heap and ignores other types.
//
// Takes value (any) which is the QueryResult to add.
func (h *resultHeap) Push(value any) {
	if result, ok := value.(QueryResult); ok {
		*h = append(*h, result)
	}
}

// Pop removes the last result from the heap and panics if the heap is empty.
//
// Returns any which is the removed QueryResult.
func (h *resultHeap) Pop() any {
	old := *h
	last := old[len(old)-1]
	*h = old[:len(old)-1]
	return last
}

// NewQueryProcessorForIndex creates a processor that uses the index's analysis settings.
//
// Takes reader (IndexReaderPort) which provides the index mode, language and settings.
// Takes options (...QueryProcessorOption) which configure the query limits.
//
// Returns *QueryProcessor which is ready for concurrent use.
func NewQueryProcessorForIndex(reader IndexReaderPort, options ...QueryProcessorOption) *QueryProcessor {
	processor := &QueryProcessor{
		analyser:        newQueryAnalyser(reader),
		phoneticEncoder: linguistics_domain.NewPhoneticEncoder(linguistics_domain.DefaultPhoneticCodeLength),
		maxQueryBytes:   DefaultMaxQueryBytes,
		maxQueryTerms:   DefaultMaxQueryTerms,
	}
	for _, option := range options {
		if option != nil {
			option(processor)
		}
	}
	return processor
}

// Search runs a query against an index and returns ranked results.
//
// Fast mode combines exact and prefix matches. For each term, Smart mode tries exact,
// prefix, phonetic and optional fuzzy matching in order. The first strategy to find
// matches supplies all candidates for that term.
//
// Both modes score documents against the original analysed terms.
// Equal scores sort by ascending document ID.
//
// Takes query (string) which is the search text to match.
// Takes reader (IndexReaderPort) which provides access to the index data.
// Takes scorer (ScorerPort) which calculates relevance scores for matches.
// Takes config (search_dto.SearchConfig) which sets pagination, filters and fuzzy
// matching.
//
// Returns []QueryResult which contains the ranked matching documents.
// Returns error which wraps ErrQueryTooLong or ErrTooManyQueryTerms for an oversized
// query, or reports cancellation, a lookup failure or a scoring failure.
func (qp *QueryProcessor) Search(
	ctx context.Context,
	query string,
	reader IndexReaderPort,
	scorer ScorerPort,
	config search_dto.SearchConfig,
) ([]QueryResult, error) {
	queryTerms, err := qp.analyseQuery(query, reader.GetMode())
	if err != nil {
		return nil, err
	}
	return qp.searchTerms(ctx, queryTerms, reader, scorer, config)
}

// SearchWithExplanation runs a query and explains each result's BM25 score.
//
// Takes query (string) which specifies the search terms.
// Takes reader (IndexReaderPort) which provides access to the search index.
// Takes scorer (*BM25Scorer) which calculates document relevance scores.
// Takes config (search_dto.SearchConfig) which controls search behaviour.
//
// Returns []QueryResult which contains the matched documents.
// Returns []*ScoreExplanation which lists the explanations in result order.
// Returns error when the search, query analysis or an explanation fails.
func (qp *QueryProcessor) SearchWithExplanation(
	ctx context.Context,
	query string,
	reader IndexReaderPort,
	scorer *BM25Scorer,
	config search_dto.SearchConfig,
) ([]QueryResult, []*ScoreExplanation, error) {
	queryTerms, err := qp.analyseQuery(query, reader.GetMode())
	if err != nil {
		return nil, nil, err
	}

	results, err := qp.searchTerms(ctx, queryTerms, reader, scorer, config)
	if err != nil {
		return nil, nil, fmt.Errorf("searching: %w", err)
	}

	explanations := make([]*ScoreExplanation, len(results))
	for i, result := range results {
		_, explanation, err := scorer.ScoreWithExplanation(ctx, queryTerms, result.DocumentID, reader, config)
		if err != nil {
			return nil, nil, fmt.Errorf("explaining score of document %d: %w", result.DocumentID, err)
		}
		explanations[i] = explanation
	}

	return results, explanations, nil
}

// analyseQuery checks the query against the processor limits and extracts its terms.
//
// Takes query (string) which is the raw search query.
// Takes mode (search_dto.SearchMode) which selects normalised or stemmed terms.
//
// Returns []string which holds the analysed terms.
// Returns error which wraps ErrQueryTooLong or ErrTooManyQueryTerms when a limit is
// exceeded.
func (qp *QueryProcessor) analyseQuery(query string, mode search_dto.SearchMode) ([]string, error) {
	if qp.maxQueryBytes > 0 && len(query) > qp.maxQueryBytes {
		return nil, fmt.Errorf("%w: %d bytes, limit %d", ErrQueryTooLong, len(query), qp.maxQueryBytes)
	}
	queryTerms := analyseQuery(qp.analyser, query, mode)
	if qp.maxQueryTerms > 0 && len(queryTerms) > qp.maxQueryTerms {
		return nil, fmt.Errorf("%w: %d terms, limit %d", ErrTooManyQueryTerms, len(queryTerms), qp.maxQueryTerms)
	}
	return queryTerms, nil
}

// searchTerms finds, scores, filters and pages the documents matching analysed terms.
//
// Takes queryTerms ([]string) which holds the analysed query terms.
// Takes reader (IndexReaderPort) which provides access to the index data.
// Takes scorer (ScorerPort) which calculates relevance scores.
// Takes config (search_dto.SearchConfig) which sets pagination, filters and fuzzy
// matching.
//
// Returns []QueryResult which contains the ranked page of results.
// Returns error when the context is cancelled or a lookup or score fails.
func (qp *QueryProcessor) searchTerms(
	ctx context.Context,
	queryTerms []string,
	reader IndexReaderPort,
	scorer ScorerPort,
	config search_dto.SearchConfig,
) ([]QueryResult, error) {
	if len(queryTerms) == 0 {
		return []QueryResult{}, nil
	}

	candidateDocuments, err := qp.findCandidateDocuments(ctx, queryTerms, reader, reader.GetMode(), config)
	if err != nil {
		return nil, fmt.Errorf("finding candidates: %w", err)
	}

	if len(candidateDocuments) == 0 {
		return []QueryResult{}, nil
	}

	scoredResults, err := qp.scoreDocuments(ctx, candidateDocuments, queryTerms, reader, scorer, config)
	if err != nil {
		return nil, fmt.Errorf("scoring documents: %w", err)
	}

	if config.MinScore > 0 {
		scoredResults = qp.filterByMinScore(scoredResults, config.MinScore)
	}

	return rankAndPage(scoredResults, config.Limit, config.Offset), nil
}

// findCandidateDocuments finds documents matching any query term or its expansions.
//
// Takes queryTerms ([]string) which specifies the terms to search for.
// Takes reader (IndexReaderPort) which provides access to the inverted index.
// Takes mode (search_dto.SearchMode) which controls the search behaviour.
// Takes config (search_dto.SearchConfig) which controls fuzzy matching.
//
// Returns map[uint32]bool which contains document IDs matching any query term.
// Returns error when the context is cancelled or an index lookup fails.
func (qp *QueryProcessor) findCandidateDocuments(
	ctx context.Context,
	queryTerms []string,
	reader IndexReaderPort,
	mode search_dto.SearchMode,
	config search_dto.SearchConfig,
) (map[uint32]bool, error) {
	candidates := make(map[uint32]bool)

	for _, term := range queryTerms {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}

		var err error
		if mode == search_dto.SearchModeSmart {
			err = qp.findCandidatesSmartMode(ctx, term, reader, config, candidates)
		} else {
			err = qp.findCandidatesFastMode(term, reader, candidates)
		}
		if err != nil {
			return nil, fmt.Errorf("matching term %q: %w", term, err)
		}
	}

	return candidates, nil
}

// findCandidatesFastMode collects both exact and prefix matches for a term.
//
// Takes term (string) which is the search term to find matches for.
// Takes reader (IndexReaderPort) which provides access to the search index.
// Takes candidates (map[uint32]bool) which collects matching document IDs.
//
// Returns error when an index lookup fails.
func (qp *QueryProcessor) findCandidatesFastMode(
	term string,
	reader IndexReaderPort,
	candidates map[uint32]bool,
) error {
	if _, err := qp.tryExactMatch(term, reader, candidates); err != nil {
		return err
	}
	_, err := qp.tryPrefixMatch(term, reader, candidates)
	return err
}

// findCandidatesSmartMode tries exact, prefix and phonetic matches until one succeeds.
// If all three miss, the search falls back to fuzzy matching when enabled.
//
// Takes term (string) which is the search term to find candidates for.
// Takes reader (IndexReaderPort) which provides access to the search index.
// Takes config (search_dto.SearchConfig) which controls fuzzy matching.
// Takes candidates (map[uint32]bool) which accumulates matching document IDs.
//
// Returns error when the context is cancelled or an index lookup fails.
func (qp *QueryProcessor) findCandidatesSmartMode(
	ctx context.Context,
	term string,
	reader IndexReaderPort,
	config search_dto.SearchConfig,
	candidates map[uint32]bool,
) error {
	found, err := qp.tryExactMatch(term, reader, candidates)
	if err != nil || found {
		return err
	}

	found, err = qp.tryPrefixMatch(term, reader, candidates)
	if err != nil || found {
		return err
	}

	found, err = qp.tryPhoneticMatch(term, reader, candidates)
	if err != nil || found {
		return err
	}

	if !config.EnableFuzzyFallback {
		return nil
	}
	_, err = qp.tryFuzzyMatch(ctx, term, reader, config, candidates)
	return err
}

// tryExactMatch looks for documents that contain the given term exactly.
//
// Takes term (string) which is the exact term to search for.
// Takes reader (IndexReaderPort) which provides access to the term index.
// Takes candidates (map[uint32]bool) which collects matching document IDs.
//
// Returns bool which is true if matches were found.
// Returns error when the lookup fails.
func (*QueryProcessor) tryExactMatch(
	term string,
	reader IndexReaderPort,
	candidates map[uint32]bool,
) (bool, error) {
	return addTermCandidates(term, reader, candidates)
}

// tryPhoneticMatch finds documents with terms that share the query term's phonetic code.
//
// Takes term (string) which is the search term to encode phonetically.
// Takes reader (IndexReaderPort) which provides access to the search index.
// Takes candidates (map[uint32]bool) which collects matching document IDs.
//
// Returns bool which reports whether the index contained any terms with that code.
// Returns error when a lookup fails.
func (qp *QueryProcessor) tryPhoneticMatch(
	term string,
	reader IndexReaderPort,
	candidates map[uint32]bool,
) (bool, error) {
	phoneticCode := qp.phoneticEncoder.Encode(term)
	if phoneticCode == "" {
		return false, nil
	}

	matchingTerms, err := reader.FindPhoneticTerms(phoneticCode)
	if err != nil {
		return false, fmt.Errorf("finding phonetic matches: %w", err)
	}

	return addTermsCandidates(matchingTerms, reader, candidates)
}

// tryFuzzyMatch finds documents by comparing terms with Jaro-Winkler similarity.
//
// Takes term (string) which is the search term to match.
// Takes reader (IndexReaderPort) which provides access to the search index.
// Takes config (search_dto.SearchConfig) which sets the similarity threshold and the
// number of expansions.
// Takes candidates (map[uint32]bool) which collects matching document IDs.
//
// Returns bool which reports whether any terms met the similarity threshold.
// Returns error when the context is cancelled or a lookup fails.
func (*QueryProcessor) tryFuzzyMatch(
	ctx context.Context,
	term string,
	reader IndexReaderPort,
	config search_dto.SearchConfig,
	candidates map[uint32]bool,
) (bool, error) {
	vocabulary, err := reader.Vocabulary()
	if err != nil {
		return false, fmt.Errorf("reading vocabulary for fuzzy matching: %w", err)
	}

	minSimilarity := cmp.Or(config.FuzzySimilarityThreshold, defaultFuzzySimilarity)
	maxResults := cmp.Or(config.FuzzyMaxResults, defaultFuzzyMaxResults)

	fuzzyMatches := findSimilarTermsJaroWinkler(term, cancellableTerms(ctx, vocabulary), minSimilarity, maxResults)
	if ctx.Err() != nil {
		return false, context.Cause(ctx)
	}

	similarTerms := make([]string, len(fuzzyMatches))
	for i, match := range fuzzyMatches {
		similarTerms[i] = match.Term
	}

	return addTermsCandidates(similarTerms, reader, candidates)
}

// tryPrefixMatch finds documents with longer terms that start with the query term.
// The prefix must exceed DefaultMinTokenLength runes.
//
// Takes term (string) which specifies the search term to expand.
// Takes reader (IndexReaderPort) which provides access to the term index.
// Takes candidates (map[uint32]bool) which collects matching document IDs.
//
// Returns bool which indicates whether any matches were found.
// Returns error when a lookup fails.
func (*QueryProcessor) tryPrefixMatch(
	term string,
	reader IndexReaderPort,
	candidates map[uint32]bool,
) (bool, error) {
	if utf8.RuneCountInString(term) < DefaultMinTokenLength+1 {
		return false, nil
	}

	expandedTerms, err := reader.FindTermsWithPrefix(term)
	if err != nil {
		return false, fmt.Errorf("finding prefix matches: %w", err)
	}

	foundAny := false
	for _, expandedTerm := range expandedTerms {
		if expandedTerm == term {
			continue
		}
		found, err := addTermCandidates(expandedTerm, reader, candidates)
		if err != nil {
			return false, err
		}
		foundAny = foundAny || found
	}

	return foundAny, nil
}

// scoreDocuments scores each candidate against the original analysed query terms.
//
// Takes candidates (map[uint32]bool) which contains the document IDs to score.
// Takes queryTerms ([]string) which holds the search terms to match against.
// Takes reader (IndexReaderPort) which provides access to the index data.
// Takes scorer (ScorerPort) which calculates document relevance scores.
// Takes config (search_dto.SearchConfig) which specifies scoring parameters.
//
// Returns []QueryResult which contains the scored documents.
// Returns error when the context is cancelled or a document cannot be scored.
func (*QueryProcessor) scoreDocuments(
	ctx context.Context,
	candidates map[uint32]bool,
	queryTerms []string,
	reader IndexReaderPort,
	scorer ScorerPort,
	config search_dto.SearchConfig,
) ([]QueryResult, error) {
	results := make([]QueryResult, 0, len(candidates))

	for documentID := range candidates {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}

		scoreResult, err := scorer.Score(ctx, queryTerms, documentID, reader, config)
		if err != nil {
			return nil, fmt.Errorf("scoring document %d: %w", documentID, err)
		}

		results = append(results, QueryResult{
			DocumentID:  documentID,
			Score:       scoreResult.Score,
			FieldScores: scoreResult.FieldScores,
		})
	}

	return results, nil
}

// filterByMinScore removes results below the minimum score threshold.
//
// Takes results ([]QueryResult) which contains the results to filter.
// Takes minScore (float64) which specifies the minimum score threshold.
//
// Returns []QueryResult which contains only results with scores at or above the
// threshold.
func (*QueryProcessor) filterByMinScore(results []QueryResult, minScore float64) []QueryResult {
	filtered := make([]QueryResult, 0, len(results))
	for _, result := range results {
		if result.Score >= minScore {
			filtered = append(filtered, result)
		}
	}
	return filtered
}

// WithMaxQueryBytes limits the size of a query before analysis.
//
// Takes limit (int) which sets the byte limit when positive.
//
// Returns QueryProcessorOption which configures the limit.
func WithMaxQueryBytes(limit int) QueryProcessorOption {
	return func(processor *QueryProcessor) {
		if limit > 0 {
			processor.maxQueryBytes = limit
		}
	}
}

// WithMaxQueryTerms limits the number of terms in an analysed query.
//
// Takes limit (int) which sets the term limit when positive.
//
// Returns QueryProcessorOption which configures the limit.
func WithMaxQueryTerms(limit int) QueryProcessorOption {
	return func(processor *QueryProcessor) {
		if limit > 0 {
			processor.maxQueryTerms = limit
		}
	}
}

// newQueryAnalyser builds the analyser for queries against an index.
//
// Takes reader (IndexReaderPort) which provides the index mode, language and stored
// analysis settings.
//
// Returns linguistics_domain.AnalyserPort which tokenises queries like the index text.
func newQueryAnalyser(reader IndexReaderPort) linguistics_domain.AnalyserPort {
	mode := reader.GetMode()
	language := reader.GetLanguage()

	config := createAnalyserConfigFromIndex(mode, language)
	if params, found := reader.GetIndexParameters(); found && params.MaxTokenLength > 0 {
		config = createAnalyserConfigFromIndexParams(mode, language, params.MinTokenLength, params.MaxTokenLength, params.StopWordsEnabled)
	}

	stemmer := linguistics_domain.CreateStemmer(language)
	return linguistics_domain.NewAnalyser(config, linguistics_domain.WithStemmer(stemmer))
}

// analyseQuery extracts search terms from the query.
//
// Takes analyser (linguistics_domain.AnalyserPort) which tokenises the query.
// Takes query (string) which is the raw search query to process.
// Takes mode (search_dto.SearchMode) which controls how terms are processed.
//
// Returns []string which contains the processed search terms, or nil when the query has
// none.
func analyseQuery(analyser linguistics_domain.AnalyserPort, query string, mode search_dto.SearchMode) []string {
	tokens := analyser.Analyse(query)
	if len(tokens) == 0 {
		return nil
	}

	terms := make([]string, len(tokens))
	for i, token := range tokens {
		if mode == search_dto.SearchModeFast {
			terms[i] = token.Normalised
		} else {
			terms[i] = token.Stemmed
		}
	}
	return terms
}

// addTermCandidates adds the documents containing one term to the candidates.
//
// Takes term (string) which is the term to look up.
// Takes reader (IndexReaderPort) which provides the posting lists.
// Takes candidates (map[uint32]bool) which collects matching document IDs.
//
// Returns bool which is true when the term occurs in at least one document.
// Returns error when the lookup fails.
func addTermCandidates(term string, reader IndexReaderPort, candidates map[uint32]bool) (bool, error) {
	postings, _, err := reader.Postings(term)
	if err != nil {
		return false, fmt.Errorf("reading postings of %q: %w", term, err)
	}
	if postings == nil || postings.Len() == 0 {
		return false, nil
	}
	for index := range postings.Len() {
		candidates[postings.At(index).DocumentID] = true
	}
	return true, nil
}

// addTermsCandidates adds the documents containing any of the terms to the candidates.
//
// Takes terms ([]string) which lists the terms to look up.
// Takes reader (IndexReaderPort) which provides the posting lists.
// Takes candidates (map[uint32]bool) which collects matching document IDs.
//
// Returns bool which is true when any term was given.
// Returns error when a lookup fails.
func addTermsCandidates(terms []string, reader IndexReaderPort, candidates map[uint32]bool) (bool, error) {
	for _, term := range terms {
		if _, err := addTermCandidates(term, reader, candidates); err != nil {
			return false, err
		}
	}
	return len(terms) > 0, nil
}

// cancellableTerms checks for cancellation every vocabularyCancelCheckInterval terms.
//
// Takes vocabulary (iter.Seq[string]) which yields the terms.
//
// Returns iter.Seq[string] which yields terms until the scan detects cancellation.
func cancellableTerms(ctx context.Context, vocabulary iter.Seq[string]) iter.Seq[string] {
	return func(yield func(string) bool) {
		count := 0
		for term := range vocabulary {
			count++
			if count%vocabularyCancelCheckInterval == 0 && ctx.Err() != nil {
				return
			}
			if !yield(term) {
				return
			}
		}
	}
}

// rankAndPage orders results by relevance and returns the requested page.
//
// A page that ends before the last result uses a separate slice. Otherwise the
// function sorts results in place and the page may share the input's backing array.
//
// Takes results ([]QueryResult) which contains every scored result.
// Takes limit (int) which caps the page size when positive.
// Takes offset (int) which skips that many results when positive.
//
// Returns []QueryResult which contains the ranked page.
func rankAndPage(results []QueryResult, limit, offset int) []QueryResult {
	offset = max(offset, 0)
	if limit > 0 && offset+limit < len(results) {
		results = topResults(results, offset+limit)
	} else {
		slices.SortFunc(results, compareQueryResults)
	}

	if offset >= len(results) {
		return []QueryResult{}
	}
	results = results[offset:]
	if limit > 0 && len(results) > limit {
		results = results[:limit]
	}
	return results
}

// topResults returns the best count results in rank order.
//
// A negative count causes a panic, as does a zero count when results is non-empty.
//
// Takes results ([]QueryResult) which contains every scored result.
// Takes count (int) which limits the number of results to keep.
//
// Returns []QueryResult which holds a shallow copy of the selected results.
func topResults(results []QueryResult, count int) []QueryResult {
	best := make(resultHeap, 0, count)
	for _, result := range results {
		if len(best) < count {
			heap.Push(&best, result)
			continue
		}
		if compareQueryResults(result, best[0]) < 0 {
			best[0] = result
			heap.Fix(&best, 0)
		}
	}
	slices.SortFunc(best, compareQueryResults)
	return best
}

// compareQueryResults orders results by descending score, breaking ties by ascending
// document ID, so equal scores always come back in the same order whatever order the
// candidates were scored in.
//
// Takes a (QueryResult) which is the first result.
// Takes b (QueryResult) which is the second result.
//
// Returns int which is negative when a sorts first, positive when b does, and zero only
// for the same document.
func compareQueryResults(a, b QueryResult) int {
	if byScore := cmp.Compare(b.Score, a.Score); byScore != 0 {
		return byScore
	}
	return cmp.Compare(a.DocumentID, b.DocumentID)
}
