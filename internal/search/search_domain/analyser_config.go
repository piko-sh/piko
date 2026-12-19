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
	"piko.sh/piko/internal/linguistics/linguistics_domain"
	"piko.sh/piko/internal/search/search_dto"
)

// createAnalyserConfigFromSearchConfig builds an analyser configuration from search
// settings.
//
// Takes mode (search_dto.SearchMode) which selects Smart analysis for SearchModeSmart and
// Fast otherwise.
// Takes language (string) which supplies the language to validate for stop words.
// Takes minTokenLength (int) which sets the minimum token length to keep.
// Takes maxTokenLength (int) which sets the maximum token length to keep.
// Takes stopWordsEnabled (bool) which controls whether language-specific stop words are
// loaded.
//
// Returns linguistics_domain.AnalyserConfig which configures case-insensitive analysis.
func createAnalyserConfigFromSearchConfig(
	mode search_dto.SearchMode,
	language string,
	minTokenLength int,
	maxTokenLength int,
	stopWordsEnabled bool,
) linguistics_domain.AnalyserConfig {
	var analysisMode linguistics_domain.AnalysisMode

	switch mode {
	case search_dto.SearchModeSmart:
		analysisMode = linguistics_domain.AnalysisModeSmart
	default:
		analysisMode = linguistics_domain.AnalysisModeFast
	}

	language = linguistics_domain.ValidateLanguage(language)

	var stopWords map[string]bool
	if stopWordsEnabled {
		stopWords = linguistics_domain.DefaultStopWords(language)
	}

	return linguistics_domain.AnalyserConfig{
		Mode:           analysisMode,
		Language:       language,
		StopWords:      stopWords,
		MinTokenLength: minTokenLength,
		MaxTokenLength: maxTokenLength,
		PreserveCase:   false,
	}
}

// createAnalyserConfigFromIndex filters out stop words and keeps tokens of 2 to 50 runes.
//
// Takes mode (search_dto.SearchMode) which specifies the search mode.
// Takes language (string) which specifies the language for analysis.
//
// Returns linguistics_domain.AnalyserConfig which is ready for query processing.
func createAnalyserConfigFromIndex(mode search_dto.SearchMode, language string) linguistics_domain.AnalyserConfig {
	const defaultMinTokenLength = 2
	const defaultMaxTokenLength = 50

	return createAnalyserConfigFromSearchConfig(
		mode,
		language,
		defaultMinTokenLength,
		defaultMaxTokenLength,
		true,
	)
}

// createAnalyserConfigFromIndexParams configures analysis from the stored index
// parameters.
//
// Takes mode (search_dto.SearchMode) which specifies the search mode to use.
// Takes language (string) which specifies the language for text analysis.
// Takes minTokenLength (int) which sets the minimum token length to index.
// Takes maxTokenLength (int) which sets the maximum token length to index.
// Takes stopWordsEnabled (bool) which controls whether stop words are filtered.
//
// Returns linguistics_domain.AnalyserConfig which is configured for the given params.
func createAnalyserConfigFromIndexParams(
	mode search_dto.SearchMode,
	language string,
	minTokenLength int,
	maxTokenLength int,
	stopWordsEnabled bool,
) linguistics_domain.AnalyserConfig {
	return createAnalyserConfigFromSearchConfig(
		mode,
		language,
		minTokenLength,
		maxTokenLength,
		stopWordsEnabled,
	)
}
