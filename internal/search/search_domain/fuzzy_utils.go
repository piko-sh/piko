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
	"iter"
	"slices"

	"piko.sh/piko/internal/linguistics/linguistics_domain"
)

// fuzzyMatchResult represents a fuzzy match result with its similarity score.
type fuzzyMatchResult struct {
	// Term is the matched term from the vocabulary.
	Term string

	// Similarity is the match score from 0.0 (no match) to 1.0 (exact match).
	Similarity float64

	// Distance is the edit distance from the query term.
	Distance int
}

// findSimilarTermsJaroWinkler ranks non-exact matches by Jaro-Winkler similarity.
//
// A Jaro score above 0.7 earns a bonus for up to four matching prefix bytes.
// Once the result limit is met, a match above 0.98 ends the scan. Later terms
// may therefore score higher than the returned matches.
//
// Takes queryTerm (string) which is the term to compare.
// Takes vocabulary (iter.Seq[string]) which yields candidate terms.
// Takes minSimilarity (float64) which is the lowest accepted score.
// Takes maxResults (int) which caps the number of matches when positive.
//
// Returns []fuzzyMatchResult which lists matches by descending score, breaking ties
// by ascending term. An empty query or nil vocabulary returns nil.
func findSimilarTermsJaroWinkler(
	queryTerm string,
	vocabulary iter.Seq[string],
	minSimilarity float64,
	maxResults int,
) []fuzzyMatchResult {
	if queryTerm == "" || vocabulary == nil {
		return nil
	}

	results := make([]fuzzyMatchResult, 0, max(maxResults, 0))

	const boostThreshold = 0.7
	const prefixSize = 4

	for vocabTerm := range vocabulary {
		if vocabTerm == queryTerm {
			continue
		}

		similarity := linguistics_domain.JaroWinkler(queryTerm, vocabTerm, boostThreshold, prefixSize)

		if similarity >= minSimilarity {
			results = append(results, fuzzyMatchResult{
				Term:       vocabTerm,
				Similarity: similarity,
				Distance:   0,
			})

			if similarity > fuzzyMatchHighSimilarity && maxResults > 0 && len(results) >= maxResults {
				break
			}
		}
	}

	slices.SortFunc(results, func(a, b fuzzyMatchResult) int {
		return cmp.Or(cmp.Compare(b.Similarity, a.Similarity), cmp.Compare(a.Term, b.Term))
	})

	if maxResults > 0 && len(results) > maxResults {
		results = results[:maxResults]
	}

	return results
}

// findTermsWithinEditDistance finds non-exact matches within a weighted edit distance.
//
// Each byte insertion or deletion costs one and each substitution costs two.
// Similarity is one minus the distance divided by the longer byte length, so a
// match can have negative similarity.
//
// Takes queryTerm (string) which is the term to compare.
// Takes vocabulary ([]string) which holds candidate terms.
// Takes maxDistance (int) which is the largest accepted distance.
//
// Returns []fuzzyMatchResult which lists matches by ascending distance and then term.
// Empty inputs or a negative distance limit return nil.
func findTermsWithinEditDistance(
	queryTerm string,
	vocabulary []string,
	maxDistance int,
) []fuzzyMatchResult {
	if queryTerm == "" || len(vocabulary) == 0 || maxDistance < 0 {
		return nil
	}

	results := make([]fuzzyMatchResult, 0)

	const insertionCost = 1
	const deletionCost = 1
	const substitutionCost = 2

	for _, vocabTerm := range vocabulary {
		if vocabTerm == queryTerm {
			continue
		}

		distance := linguistics_domain.WagnerFischer(queryTerm, vocabTerm, insertionCost, deletionCost, substitutionCost)

		if distance <= maxDistance {
			maxLen := max(len(queryTerm), len(vocabTerm))
			similarity := 1.0 - (float64(distance) / float64(maxLen))

			results = append(results, fuzzyMatchResult{
				Term:       vocabTerm,
				Similarity: similarity,
				Distance:   distance,
			})
		}
	}

	slices.SortFunc(results, func(a, b fuzzyMatchResult) int {
		return cmp.Or(cmp.Compare(a.Distance, b.Distance), cmp.Compare(a.Term, b.Term))
	})

	return results
}

// findBestFuzzyMatch prefers a single edit and falls back to Jaro-Winkler similarity.
//
// Both searches skip exact matches. The fallback requires a score of at least 0.8
// regardless of maxDistance.
//
// Takes queryTerm (string) which is the term to search for.
// Takes vocabulary ([]string) which is the list of valid terms to match against.
// Takes maxDistance (int) which limits the initial edit-distance search.
//
// Returns string which is the best matching term, or empty if none found.
// Returns float64 which is the match's similarity score, or zero without a match.
func findBestFuzzyMatch(
	queryTerm string,
	vocabulary []string,
	maxDistance int,
) (string, float64) {
	if queryTerm == "" || len(vocabulary) == 0 {
		return "", 0.0
	}

	distanceMatches := findTermsWithinEditDistance(queryTerm, vocabulary, maxDistance)

	if len(distanceMatches) > 0 && distanceMatches[0].Distance <= 1 {
		return distanceMatches[0].Term, distanceMatches[0].Similarity
	}

	similarityMatches := findSimilarTermsJaroWinkler(queryTerm, slices.Values(vocabulary), fuzzyMatchLowSimilarity, 1)

	if len(similarityMatches) > 0 {
		return similarityMatches[0].Term, similarityMatches[0].Similarity
	}

	return "", 0.0
}

// rankTermsBySimilarity ranks non-exact matches by Jaro-Winkler similarity.
//
// Takes queryTerm (string) which is the partial or complete search term.
// Takes vocabulary ([]string) which is the list of candidate terms.
// Takes limit (int) which caps the results and allows early termination when positive.
//
// Returns []fuzzyMatchResult which lists matches in descending score order.
func rankTermsBySimilarity(
	queryTerm string,
	vocabulary []string,
	limit int,
) []fuzzyMatchResult {
	return findSimilarTermsJaroWinkler(queryTerm, slices.Values(vocabulary), 0.0, limit)
}
