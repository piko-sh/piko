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

package search_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSearchModeString(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		expected string
		mode     SearchMode
	}{
		{name: "fast", mode: SearchModeFast, expected: "Fast"},
		{name: "smart", mode: SearchModeSmart, expected: "Smart"},
		{name: "unknown", mode: SearchMode(7), expected: "SearchMode(7)"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.expected, testCase.mode.String())
		})
	}
}

func TestSearchModeValuesMatchWireEncoding(t *testing.T) {
	t.Parallel()

	assert.Equal(t, SearchMode(0), SearchModeFast)
	assert.Equal(t, SearchMode(1), SearchModeSmart)
}

func TestSearchModeName(t *testing.T) {
	t.Parallel()

	assert.Equal(t, SearchModeNameFast, SearchModeFast.Name())
	assert.Equal(t, SearchModeNameSmart, SearchModeSmart.Name())
	assert.Equal(t, SearchModeNameFast, SearchMode(7).Name())
}

func TestParseSearchMode(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		input     string
		expected  SearchMode
		wantKnown bool
	}{
		{name: "fast", input: SearchModeNameFast, expected: SearchModeFast, wantKnown: true},
		{name: "smart", input: SearchModeNameSmart, expected: SearchModeSmart, wantKnown: true},
		{name: "unknown", input: "Smart", expected: SearchModeFast, wantKnown: false},
		{name: "empty", input: "", expected: SearchModeFast, wantKnown: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			mode, known := ParseSearchMode(testCase.input)
			assert.Equal(t, testCase.expected, mode)
			assert.Equal(t, testCase.wantKnown, known)
		})
	}
}
