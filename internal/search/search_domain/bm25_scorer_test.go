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
	"errors"
	"iter"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/search/search_dto"
)

type mockIndexReader struct {
	err           error
	docs          map[uint32]DocMetadataInfo
	terms         map[string][]PostingInfo
	idfs          map[string]float64
	phoneticTerms map[string][]string
	language      string
	allTerms      []string
	corpusStats   CorpusStats
	mode          search_dto.SearchMode
}

type postingSlice []PostingInfo

func (s postingSlice) Len() int { return len(s) }

func (s postingSlice) At(index int) PostingInfo { return s[index] }

func (m *mockIndexReader) LoadIndex(data []byte) error {
	return nil
}

func (m *mockIndexReader) GetTermPostings(term string) ([]PostingInfo, float64, error) {
	if m.err != nil {
		return nil, 0, m.err
	}
	postings, ok := m.terms[term]
	if !ok {
		return nil, 0, nil
	}
	idf := m.idfs[term]
	return postings, idf, nil
}

func (m *mockIndexReader) LookupPosting(term string, documentID uint32) (PostingInfo, float64, bool, error) {
	postings, idf, err := m.GetTermPostings(term)
	if err != nil {
		return PostingInfo{}, 0, false, err
	}
	for _, posting := range postings {
		if posting.DocumentID == documentID {
			return posting, idf, true, nil
		}
	}
	return PostingInfo{}, idf, false, nil
}

func (m *mockIndexReader) Postings(term string) (PostingList, float64, error) {
	postings, idf, err := m.GetTermPostings(term)
	if err != nil {
		return nil, 0, err
	}
	return postingSlice(postings), idf, nil
}

func (m *mockIndexReader) GetDocMetadata(documentID uint32) (DocMetadataInfo, error) {
	document, ok := m.docs[documentID]
	if !ok {
		return DocMetadataInfo{}, errors.New("document not found")
	}
	return document, nil
}

func (m *mockIndexReader) GetCorpusStats() CorpusStats {
	return m.corpusStats
}

func (m *mockIndexReader) GetMode() search_dto.SearchMode {
	return m.mode
}

func (m *mockIndexReader) GetLanguage() string {
	return m.language
}

func (m *mockIndexReader) FindPhoneticTerms(phoneticCode string) ([]string, error) {
	terms, ok := m.phoneticTerms[phoneticCode]
	if !ok {
		return nil, errors.New("phonetic code not found")
	}
	return terms, nil
}

func (m *mockIndexReader) GetAllTerms() ([]string, error) {
	return m.allTerms, nil
}

func (m *mockIndexReader) Vocabulary() (iter.Seq[string], error) {
	return slices.Values(m.allTerms), nil
}

func (*mockIndexReader) GetIndexParameters() (IndexParametersInformation, bool) {
	return IndexParametersInformation{}, false
}

func (m *mockIndexReader) FindTermsWithPrefix(prefix string) ([]string, error) {
	var result []string
	for _, term := range m.allTerms {
		if strings.HasPrefix(term, prefix) {
			result = append(result, term)
		}
	}
	return result, nil
}

func TestNewBM25Scorer(t *testing.T) {
	testCases := []struct {
		name   string
		k1     float64
		b      float64
		wantK1 float64
		wantB  float64
	}{
		{
			name:   "valid parameters",
			k1:     1.5,
			b:      0.8,
			wantK1: 1.5,
			wantB:  0.8,
		},
		{
			name:   "zero parameters default to standard values",
			k1:     0,
			b:      0,
			wantK1: 1.2,
			wantB:  0.75,
		},
		{
			name:   "negative parameters default to standard values",
			k1:     -1.0,
			b:      -0.5,
			wantK1: 1.2,
			wantB:  0.75,
		},
		{
			name:   "partial defaults",
			k1:     2.0,
			b:      0,
			wantK1: 2.0,
			wantB:  0.75,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			scorer := NewBM25Scorer(tc.k1, tc.b)

			assert.InDelta(t, tc.wantK1, scorer.k1, 1e-12, "k1")
			assert.InDelta(t, tc.wantB, scorer.b, 1e-12, "b")
		})
	}
}

func TestBM25Scorer_Score(t *testing.T) {
	mockReader := &mockIndexReader{
		docs: map[uint32]DocMetadataInfo{
			0: {
				DocumentID:  0,
				FieldLength: 100,
				Route:       "/doc0",
			},
			1: {
				DocumentID:  1,
				FieldLength: 200,
				Route:       "/doc1",
			},
		},
		terms: map[string][]PostingInfo{
			"test": {
				{
					DocumentID:    0,
					TermFrequency: 5,
					FieldID:       0,
				},
				{
					DocumentID:    1,
					TermFrequency: 2,
					FieldID:       1,
				},
			},
			"query": {
				{
					DocumentID:    0,
					TermFrequency: 3,
					FieldID:       1,
				},
			},
		},
		idfs: map[string]float64{
			"test":  1.5,
			"query": 2.0,
		},
		corpusStats: CorpusStats{
			TotalDocuments:     2,
			AverageFieldLength: 150,
			VocabSize:          10,
		},
		mode:     search_dto.SearchModeFast,
		language: "english",
	}

	testCases := []struct {
		name       string
		queryTerms []string
		config     search_dto.SearchConfig
		wantScore  float64
		documentID uint32
		wantErr    bool
	}{
		{
			name:       "single term match",
			queryTerms: []string{"test"},
			documentID: 0,
			config:     search_dto.DefaultSearchConfig("test"),
			wantScore:  0.0,
			wantErr:    false,
		},
		{
			name:       "multiple terms",
			queryTerms: []string{"test", "query"},
			documentID: 0,
			config:     search_dto.DefaultSearchConfig("test query"),
			wantScore:  0.0,
			wantErr:    false,
		},
		{
			name:       "term not in document",
			queryTerms: []string{"missing"},
			documentID: 0,
			config:     search_dto.DefaultSearchConfig("missing"),
			wantScore:  0.0,
			wantErr:    false,
		},
		{
			name:       "document not found",
			queryTerms: []string{"test"},
			documentID: 999,
			config:     search_dto.DefaultSearchConfig("test"),
			wantScore:  0.0,
			wantErr:    true,
		},
		{
			name:       "duplicate query terms deduplication",
			queryTerms: []string{"test", "test", "test"},
			documentID: 0,
			config:     search_dto.DefaultSearchConfig("test test test"),
			wantScore:  0.0,
			wantErr:    false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			scorer := NewBM25Scorer(1.2, 0.75)
			result, err := scorer.Score(context.Background(), tc.queryTerms, tc.documentID, mockReader, tc.config)

			if tc.wantErr {
				assert.Error(t, err)
				return
			}

			require.NoError(t, err)

			if tc.name == "single term match" || tc.name == "multiple terms" || tc.name == "duplicate query terms deduplication" {
				assert.Positive(t, result.Score)

				assert.NotNil(t, result.FieldScores)
			}

			if tc.name == "term not in document" {
				assert.Zero(t, result.Score, "score for a missing term")
			}
		})
	}
}

func TestBM25Scorer_Score_WithFieldWeights(t *testing.T) {
	mockReader := &mockIndexReader{
		docs: map[uint32]DocMetadataInfo{
			0: {
				DocumentID:  0,
				FieldLength: 100,
				Route:       "/doc0",
			},
		},
		terms: map[string][]PostingInfo{
			"test": {
				{
					DocumentID:    0,
					TermFrequency: 5,
					FieldID:       0,
				},
			},
		},
		idfs: map[string]float64{
			"test": 1.5,
		},
		corpusStats: CorpusStats{
			TotalDocuments:     1,
			AverageFieldLength: 100,
			VocabSize:          5,
		},
		mode:     search_dto.SearchModeFast,
		language: "english",
	}

	scorer := NewBM25Scorer(1.2, 0.75)

	configNoWeight := search_dto.DefaultSearchConfig("test")
	resultNoWeight, err := scorer.Score(context.Background(), []string{"test"}, 0, mockReader, configNoWeight)
	require.NoError(t, err)

	configWithWeight := search_dto.SearchConfig{
		Query: "test",
		Fields: []search_dto.SearchField{
			{
				Name:   "title",
				Weight: 2.0,
			},
		},
	}
	resultWithWeight, err := scorer.Score(context.Background(), []string{"test"}, 0, mockReader, configWithWeight)
	require.NoError(t, err)

	assert.Greater(t, resultWithWeight.Score, resultNoWeight.Score, "weighted score must exceed unweighted score")
	assert.NotEmpty(t, resultWithWeight.FieldScores)
	assert.Contains(t, resultWithWeight.FieldScores, "title")
}

func TestBM25Scorer_Score_ContextCancellation(t *testing.T) {
	mockReader := &mockIndexReader{
		docs: map[uint32]DocMetadataInfo{
			0: {
				DocumentID:  0,
				FieldLength: 100,
				Route:       "/doc0",
			},
		},
		terms: map[string][]PostingInfo{
			"test": {
				{
					DocumentID:    0,
					TermFrequency: 5,
					FieldID:       0,
				},
			},
		},
		idfs: map[string]float64{
			"test": 1.5,
		},
		corpusStats: CorpusStats{
			TotalDocuments:     1,
			AverageFieldLength: 100,
			VocabSize:          5,
		},
	}

	scorer := NewBM25Scorer(1.2, 0.75)
	cause := errors.New("test: simulating cancelled context")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(cause)

	config := search_dto.DefaultSearchConfig("test")
	result, err := scorer.Score(ctx, []string{"test"}, 0, mockReader, config)

	require.ErrorIs(t, err, cause)
	assert.Zero(t, result.Score)
}

func TestBM25Scorer_getFieldWeight(t *testing.T) {
	scorer := NewBM25Scorer(1.2, 0.75)

	testCases := []struct {
		name       string
		config     search_dto.SearchConfig
		wantWeight float64
		fieldID    uint8
	}{
		{
			name:    "title field with weight",
			fieldID: 0,
			config: search_dto.SearchConfig{
				Fields: []search_dto.SearchField{
					{
						Name:   "title",
						Weight: 2.5,
					},
				},
			},
			wantWeight: 2.5,
		},
		{
			name:    "content field with default weight",
			fieldID: 1,
			config: search_dto.SearchConfig{
				Fields: []search_dto.SearchField{
					{
						Name:   "content",
						Weight: 0,
					},
				},
			},
			wantWeight: 1.0,
		},
		{
			name:       "field not in config",
			fieldID:    2,
			config:     search_dto.SearchConfig{},
			wantWeight: 1.0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			weight := scorer.getFieldWeight(tc.fieldID, buildFieldWeightMap(tc.config))
			assert.InDelta(t, tc.wantWeight, weight, 1e-12, "getFieldWeight")
		})
	}
}

func TestBM25Scorer_getFieldName(t *testing.T) {
	scorer := NewBM25Scorer(1.2, 0.75)

	testCases := []struct {
		wantName string
		fieldID  uint8
	}{
		{
			fieldID:  0,
			wantName: "title",
		},
		{
			fieldID:  1,
			wantName: "content",
		},
		{
			fieldID:  2,
			wantName: "excerpt",
		},
		{
			fieldID:  99,
			wantName: "unknown",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.wantName, func(t *testing.T) {
			name := scorer.getFieldName(tc.fieldID)
			assert.Equal(t, tc.wantName, name, "getFieldName(%d)", tc.fieldID)
		})
	}
}

func TestBM25Scorer_ScoreWithExplanation(t *testing.T) {
	mockReader := &mockIndexReader{
		docs: map[uint32]DocMetadataInfo{
			0: {
				DocumentID:  0,
				FieldLength: 100,
				Route:       "/doc0",
			},
		},
		terms: map[string][]PostingInfo{
			"test": {
				{
					DocumentID:    0,
					TermFrequency: 5,
					FieldID:       0,
				},
			},
			"query": {
				{
					DocumentID:    0,
					TermFrequency: 3,
					FieldID:       1,
				},
			},
		},
		idfs: map[string]float64{
			"test":  1.5,
			"query": 2.0,
		},
		corpusStats: CorpusStats{
			TotalDocuments:     1,
			AverageFieldLength: 100,
			VocabSize:          5,
		},
		mode:     search_dto.SearchModeFast,
		language: "english",
	}

	scorer := NewBM25Scorer(1.2, 0.75)
	config := search_dto.DefaultSearchConfig("test query")

	score, explanation, err := scorer.ScoreWithExplanation(
		context.Background(),
		[]string{"test", "query"},
		0,
		mockReader,
		config,
	)

	require.NoError(t, err)

	assert.Positive(t, score)
	require.NotNil(t, explanation)
	assert.Equal(t, uint32(0), explanation.DocumentID)
	assert.Len(t, explanation.QueryTerms, 2)
	assert.Equal(t, uint32(100), explanation.DocumentLength)
	assert.InDelta(t, score, explanation.TotalScore, 1e-12)

	assert.Len(t, explanation.TermScores, 2)

	for _, termScore := range explanation.TermScores {
		assert.True(t, termScore.Found)
	}

	assert.NotEmpty(t, explanation.FieldScores)
}

func TestBM25Scorer_ScoreWithExplanation_MissingTerm(t *testing.T) {
	mockReader := &mockIndexReader{
		docs: map[uint32]DocMetadataInfo{
			0: {
				DocumentID:  0,
				FieldLength: 100,
				Route:       "/doc0",
			},
		},
		terms: map[string][]PostingInfo{
			"test": {
				{
					DocumentID:    0,
					TermFrequency: 5,
					FieldID:       0,
				},
			},
			"found": {
				{
					DocumentID:    1,
					TermFrequency: 3,
					FieldID:       0,
				},
			},
		},
		idfs: map[string]float64{
			"test":  1.5,
			"found": 2.0,
		},
		corpusStats: CorpusStats{
			TotalDocuments:     1,
			AverageFieldLength: 100,
			VocabSize:          5,
		},
	}

	scorer := NewBM25Scorer(1.2, 0.75)
	config := search_dto.DefaultSearchConfig("test found")

	_, explanation, err := scorer.ScoreWithExplanation(
		context.Background(),
		[]string{"test", "found"},
		0,
		mockReader,
		config,
	)

	require.NoError(t, err)

	require.NotNil(t, explanation, "Expected explanation, got nil")

	assert.Len(t, explanation.TermScores, 2)

	foundCount := 0
	notFoundCount := 0
	for _, termScore := range explanation.TermScores {
		if termScore.Found {
			foundCount++
		} else {
			notFoundCount++
		}
	}

	assert.Equal(t, 1, foundCount, "found terms")
	assert.Equal(t, 1, notFoundCount, "terms not found")
}

func TestScoreExplanation_String(t *testing.T) {
	explanation := &ScoreExplanation{
		DocumentID:            0,
		QueryTerms:            []string{"test", "query"},
		DocumentLength:        100,
		AverageDocumentLength: 150,
		LengthNorm:            1.2,
		TermScores: []TermScoreDetail{
			{
				Term:        "test",
				Found:       true,
				TF:          5,
				IDF:         1.5,
				BaseScore:   7.5,
				FieldID:     0,
				FieldName:   "title",
				FieldWeight: 2.0,
				FinalScore:  15.0,
			},
			{
				Term:  "missing",
				Found: false,
			},
		},
		FieldScores: map[string]float64{
			"title": 15.0,
		},
		TotalScore: 15.0,
	}

	result := explanation.String()

	expectedStrings := []string{
		"Document 0",
		"test",
		"query",
		"Document Length: 100",
		"NOT FOUND",
		"Total Score",
	}

	for _, expected := range expectedStrings {
		assert.True(t, strings.Contains(result, expected))
	}
}

func TestBM25Scorer_Score_FieldScoresPopulated(t *testing.T) {

	mockReader := &mockIndexReader{
		docs: map[uint32]DocMetadataInfo{
			0: {
				DocumentID:  0,
				FieldLength: 100,
				Route:       "/doc0",
			},
		},
		terms: map[string][]PostingInfo{
			"title": {
				{
					DocumentID:    0,
					TermFrequency: 3,
					FieldID:       0,
				},
			},
			"content": {
				{
					DocumentID:    0,
					TermFrequency: 5,
					FieldID:       1,
				},
			},
			"excerpt": {
				{
					DocumentID:    0,
					TermFrequency: 2,
					FieldID:       2,
				},
			},
		},
		idfs: map[string]float64{
			"title":   1.5,
			"content": 1.2,
			"excerpt": 1.8,
		},
		corpusStats: CorpusStats{
			TotalDocuments:     1,
			AverageFieldLength: 100,
			VocabSize:          10,
		},
		mode:     search_dto.SearchModeFast,
		language: "english",
	}

	scorer := NewBM25Scorer(1.2, 0.75)
	config := search_dto.DefaultSearchConfig("title content excerpt")

	result, err := scorer.Score(
		context.Background(),
		[]string{"title", "content", "excerpt"},
		0,
		mockReader,
		config,
	)

	require.NoError(t, err)

	assert.Positive(t, result.Score, "aggregate score")

	require.NotNil(t, result.FieldScores)

	expectedFields := []string{"title", "content", "excerpt"}
	for _, field := range expectedFields {
		score, ok := result.FieldScores[field]
		if !assert.True(t, ok, "field %q must be in FieldScores", field) {
			continue
		}
		assert.Positive(t, score, "score of field %q", field)
	}

	var fieldScoreSum float64
	for _, score := range result.FieldScores {
		fieldScoreSum += score
	}

	const epsilon = 0.0001
	assert.InDelta(t, result.Score, fieldScoreSum, epsilon, "sum of field scores")
}

func TestBM25Scorer_Score_FieldScoresConsistentWithExplanation(t *testing.T) {

	mockReader := &mockIndexReader{
		docs: map[uint32]DocMetadataInfo{
			0: {
				DocumentID:  0,
				FieldLength: 100,
				Route:       "/doc0",
			},
		},
		terms: map[string][]PostingInfo{
			"test": {
				{
					DocumentID:    0,
					TermFrequency: 5,
					FieldID:       0,
				},
			},
			"query": {
				{
					DocumentID:    0,
					TermFrequency: 3,
					FieldID:       1,
				},
			},
		},
		idfs: map[string]float64{
			"test":  1.5,
			"query": 2.0,
		},
		corpusStats: CorpusStats{
			TotalDocuments:     1,
			AverageFieldLength: 100,
			VocabSize:          5,
		},
		mode:     search_dto.SearchModeFast,
		language: "english",
	}

	scorer := NewBM25Scorer(1.2, 0.75)
	config := search_dto.DefaultSearchConfig("test query")
	queryTerms := []string{"test", "query"}

	scoreResult, err := scorer.Score(context.Background(), queryTerms, 0, mockReader, config)
	require.NoError(t, err)

	explanationScore, explanation, err := scorer.ScoreWithExplanation(context.Background(), queryTerms, 0, mockReader, config)
	require.NoError(t, err)

	const epsilon = 0.0001
	assert.InDelta(t, scoreResult.Score, explanationScore, epsilon, "Score and ScoreWithExplanation")

	for field, scoreFromResult := range scoreResult.FieldScores {
		scoreFromExplanation, ok := explanation.FieldScores[field]
		if !assert.True(t, ok, "field %q is missing from ScoreWithExplanation", field) {
			continue
		}
		assert.InDelta(t, scoreFromResult, scoreFromExplanation, epsilon, "score of field %q", field)
	}

	for field := range explanation.FieldScores {
		assert.Contains(t, scoreResult.FieldScores, field, "field %q is missing from Score", field)
	}
}

func TestDeduplicateTerms_KeepsQueryOrder(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{"rout", "routing", "rut"}, deduplicateTerms([]string{"rout", "routing", "rout", "rut", "routing"}))
}

func TestBM25Scorer_EmptyCorpusAppliesNoLengthNormalisation(t *testing.T) {
	t.Parallel()

	reader := &mockIndexReader{
		docs:        map[uint32]DocMetadataInfo{0: {FieldLength: 0}},
		corpusStats: CorpusStats{AverageFieldLength: 0},
	}
	scorer := NewBM25Scorer(1.2, 0.75)

	norm, err := scorer.calculateLengthNorm(0, reader)
	require.NoError(t, err)
	assert.InDelta(t, 1.2, norm, 1e-12)
}
