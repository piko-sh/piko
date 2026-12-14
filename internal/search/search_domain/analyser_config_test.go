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
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/linguistics/linguistics_domain"
	"piko.sh/piko/internal/search/search_dto"
)

func TestCreateAnalyserConfigFromSearchConfig(t *testing.T) {
	testCases := []struct {
		name             string
		language         string
		wantLanguage     string
		minTokenLength   int
		maxTokenLength   int
		wantMode         linguistics_domain.AnalysisMode
		mode             search_dto.SearchMode
		stopWordsEnabled bool
		wantStopWords    bool
	}{
		{
			name:             "fast mode with english and stop words",
			mode:             search_dto.SearchModeFast,
			language:         "english",
			minTokenLength:   2,
			maxTokenLength:   50,
			stopWordsEnabled: true,
			wantMode:         linguistics_domain.AnalysisModeFast,
			wantLanguage:     "english",
			wantStopWords:    true,
		},
		{
			name:             "smart mode with spanish and stop words",
			mode:             search_dto.SearchModeSmart,
			language:         "spanish",
			minTokenLength:   3,
			maxTokenLength:   40,
			stopWordsEnabled: true,
			wantMode:         linguistics_domain.AnalysisModeSmart,
			wantLanguage:     "spanish",
			wantStopWords:    true,
		},
		{
			name:             "fast mode with stop words disabled",
			mode:             search_dto.SearchModeFast,
			language:         "english",
			minTokenLength:   2,
			maxTokenLength:   50,
			stopWordsEnabled: false,
			wantMode:         linguistics_domain.AnalysisModeFast,
			wantLanguage:     "english",
			wantStopWords:    false,
		},
		{
			name:             "invalid mode defaults to fast",
			mode:             search_dto.SearchMode(99),
			language:         "english",
			minTokenLength:   2,
			maxTokenLength:   50,
			stopWordsEnabled: true,
			wantMode:         linguistics_domain.AnalysisModeFast,
			wantLanguage:     "english",
			wantStopWords:    true,
		},
		{
			name:             "unknown language passes through (uses NoOpStemmer)",
			mode:             search_dto.SearchModeFast,
			language:         "klingon",
			minTokenLength:   2,
			maxTokenLength:   50,
			stopWordsEnabled: true,
			wantMode:         linguistics_domain.AnalysisModeFast,
			wantLanguage:     "klingon",
			wantStopWords:    true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			config := createAnalyserConfigFromSearchConfig(
				tc.mode,
				tc.language,
				tc.minTokenLength,
				tc.maxTokenLength,
				tc.stopWordsEnabled,
			)

			assert.Equal(t, tc.wantMode, config.Mode, "Mode")
			assert.Equal(t, tc.wantLanguage, config.Language, "Language")
			assert.Equal(t, tc.minTokenLength, config.MinTokenLength, "MinTokenLength")
			assert.Equal(t, tc.maxTokenLength, config.MaxTokenLength, "MaxTokenLength")
			assert.False(t, config.PreserveCase, "PreserveCase")
			assert.Equal(t, tc.wantStopWords, len(config.StopWords) > 0, "stop words enabled")
		})
	}
}

func TestCreateAnalyserConfigFromIndex(t *testing.T) {
	testCases := []struct {
		name         string
		language     string
		wantLanguage string
		mode         search_dto.SearchMode
		wantMode     linguistics_domain.AnalysisMode
	}{
		{
			name:         "fast mode with english",
			mode:         search_dto.SearchModeFast,
			language:     "english",
			wantMode:     linguistics_domain.AnalysisModeFast,
			wantLanguage: "english",
		},
		{
			name:         "smart mode with french",
			mode:         search_dto.SearchModeSmart,
			language:     "french",
			wantMode:     linguistics_domain.AnalysisModeSmart,
			wantLanguage: "french",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			config := createAnalyserConfigFromIndex(tc.mode, tc.language)

			assert.Equal(t, tc.wantMode, config.Mode, "Mode")
			assert.Equal(t, tc.wantLanguage, config.Language, "Language")
			assert.Equal(t, DefaultMinTokenLength, config.MinTokenLength, "MinTokenLength")
			assert.Equal(t, DefaultMaxTokenLength, config.MaxTokenLength, "MaxTokenLength")
			assert.NotEmpty(t, config.StopWords, "stop words enabled")
		})
	}
}

func TestCreateAnalyserConfigFromIndexParams(t *testing.T) {
	testCases := []struct {
		name             string
		language         string
		minTokenLength   int
		maxTokenLength   int
		wantMode         linguistics_domain.AnalysisMode
		mode             search_dto.SearchMode
		stopWordsEnabled bool
	}{
		{
			name:             "fast mode with custom params",
			mode:             search_dto.SearchModeFast,
			language:         "english",
			minTokenLength:   1,
			maxTokenLength:   100,
			stopWordsEnabled: true,
			wantMode:         linguistics_domain.AnalysisModeFast,
		},
		{
			name:             "smart mode with custom params",
			mode:             search_dto.SearchModeSmart,
			language:         "russian",
			minTokenLength:   3,
			maxTokenLength:   60,
			stopWordsEnabled: false,
			wantMode:         linguistics_domain.AnalysisModeSmart,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			config := createAnalyserConfigFromIndexParams(
				tc.mode,
				tc.language,
				tc.minTokenLength,
				tc.maxTokenLength,
				tc.stopWordsEnabled,
			)

			assert.Equal(t, tc.wantMode, config.Mode, "Mode")
			assert.Equal(t, tc.minTokenLength, config.MinTokenLength, "MinTokenLength")
			assert.Equal(t, tc.maxTokenLength, config.MaxTokenLength, "MaxTokenLength")
			assert.Equal(t, tc.stopWordsEnabled, len(config.StopWords) > 0, "stop words enabled")
		})
	}
}
