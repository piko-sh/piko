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
	"strconv"
)

// SearchMode selects the linguistic analysis used for indexing and querying.
type SearchMode int8

const (
	// SearchModeFast applies basic tokenisation and normalisation only.
	SearchModeFast SearchMode = 0

	// SearchModeSmart additionally applies stemming, phonetic encoding and fuzzy matching.
	SearchModeSmart SearchMode = 1
)

const (
	// SearchModeNameFast is the wire and configuration name of SearchModeFast.
	SearchModeNameFast = "fast"

	// SearchModeNameSmart is the wire and configuration name of SearchModeSmart.
	SearchModeNameSmart = "smart"
)

// Name returns the wire and configuration name of the search mode.
//
// Returns string which is SearchModeNameSmart for SearchModeSmart and SearchModeNameFast
// for any other value.
func (mode SearchMode) Name() string {
	if mode == SearchModeSmart {
		return SearchModeNameSmart
	}
	return SearchModeNameFast
}

// String returns the human-readable name of the search mode.
//
// Returns string which is "Fast" or "Smart" for known modes, or "SearchMode(n)" for any
// other value.
func (mode SearchMode) String() string {
	switch mode {
	case SearchModeFast:
		return "Fast"
	case SearchModeSmart:
		return "Smart"
	default:
		return "SearchMode(" + strconv.FormatInt(int64(mode), 10) + ")"
	}
}

// ParseSearchMode converts a wire or configuration name into a search mode.
//
// Takes name (string) which is SearchModeNameFast or SearchModeNameSmart.
//
// Returns SearchMode which is the matching mode or SearchModeFast for an unknown name.
// Returns bool which reports whether the name is recognised.
func ParseSearchMode(name string) (SearchMode, bool) {
	switch name {
	case SearchModeNameFast:
		return SearchModeFast, true
	case SearchModeNameSmart:
		return SearchModeSmart, true
	default:
		return SearchModeFast, false
	}
}
