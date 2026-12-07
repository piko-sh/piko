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

package annotator_dto

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// ScopeSelectorFilter conservatively describes which elements in a scope can match at
// least one scoped CSS rule for ScopeID. When MatchAll is true, every element in ScopeID
// must retain its scope token.
type ScopeSelectorFilter struct {
	// ScopeID is the component scope identifier this filter describes.
	ScopeID string `json:"scopeID"`

	// Tags lists sorted, lowercased concrete HTML tag names matched by scoped rules.
	Tags []string `json:"tags,omitempty"`

	// Classes lists sorted concrete CSS class names matched by scoped rules.
	Classes []string `json:"classes,omitempty"`

	// IDs lists sorted concrete HTML id values matched by scoped rules.
	IDs []string `json:"ids,omitempty"`

	// AttrNames lists sorted, lowercased concrete HTML attribute names matched by scoped
	// rules.
	AttrNames []string `json:"attrNames,omitempty"`

	// MatchAll is true when any element in ScopeID may match a scoped CSS rule.
	MatchAll bool `json:"matchAll,omitempty"`
}

// ScopedCSSSummary records which component scope identifiers actually received at least
// one scoped CSS rule during annotation, together with conservative selector reachability
// filters per scope.
type ScopedCSSSummary struct {
	// StyledScopeIDs holds the sorted, deduplicated scope identifiers that received at least
	// one scoped CSS rule.
	StyledScopeIDs []string `json:"styledScopeIDs,omitempty"`

	// SelectorFilters holds the sorted, deduplicated conservative selector filters keyed by
	// ScopeID.
	SelectorFilters []ScopeSelectorFilter `json:"selectorFilters,omitempty"`
}

// NewScopedCSSSummary builds a normalised ScopedCSSSummary with sorted, deduplicated
// non-empty scope identifiers.
//
// Takes scopeIDs ([]string) which are the collected styled scope identifiers.
//
// Returns ScopedCSSSummary which has StyledScopeIDs sorted and deduplicated, or nil when
// no non-empty identifiers were supplied.
func NewScopedCSSSummary(scopeIDs []string) ScopedCSSSummary {
	return NewScopedCSSSummaryWithFilters(scopeIDs, nil)
}

// NewScopedCSSSummaryWithFilters builds a normalised ScopedCSSSummary with sorted,
// deduplicated scope identifiers and conservative selector reachability filters.
//
// Takes scopeIDs ([]string) which are the collected styled scope identifiers.
// Takes filters ([]ScopeSelectorFilter) which are the collected per-scope filters.
//
// Returns ScopedCSSSummary with sorted, deduplicated StyledScopeIDs and SelectorFilters.
func NewScopedCSSSummaryWithFilters(scopeIDs []string, filters []ScopeSelectorFilter) ScopedCSSSummary {
	cleanedScopes := normaliseStringSet(scopeIDs, false)
	cleanedFilters := normaliseSelectorFilters(filters)
	return ScopedCSSSummary{
		StyledScopeIDs:  cleanedScopes,
		SelectorFilters: cleanedFilters,
	}
}

// HasStyledScope reports whether scopeID received at least one scoped CSS rule.
//
// Takes scopeID (string) which is the scope identifier to check.
//
// Returns bool which is true when scopeID is present in StyledScopeIDs.
func (s ScopedCSSSummary) HasStyledScope(scopeID string) bool {
	if scopeID == "" || len(s.StyledScopeIDs) == 0 {
		return false
	}
	_, found := slices.BinarySearch(s.StyledScopeIDs, scopeID)
	return found
}

// FilterFor returns the conservative selector filter for scopeID when present.
//
// Takes scopeID (string) which is the scope identifier to look up.
//
// Returns ScopeSelectorFilter which is the matching filter, or zero when absent.
// Returns bool which is true when a filter exists for scopeID.
func (s ScopedCSSSummary) FilterFor(scopeID string) (ScopeSelectorFilter, bool) {
	if scopeID == "" || len(s.SelectorFilters) == 0 {
		return ScopeSelectorFilter{}, false
	}
	index, found := slices.BinarySearchFunc(s.SelectorFilters, scopeID, func(filter ScopeSelectorFilter, target string) int {
		return cmp.Compare(filter.ScopeID, target)
	})
	if !found {
		return ScopeSelectorFilter{}, false
	}
	return s.SelectorFilters[index], true
}

// MergeScopeSelectorFilters combines two conservative selector filters for the same scope
// by taking the union of their matched guards.
//
// Takes first (ScopeSelectorFilter) which is the existing filter.
// Takes second (ScopeSelectorFilter) which is the additional filter to merge.
//
// Returns ScopeSelectorFilter which conservatively matches everything matched by either
// input.
func MergeScopeSelectorFilters(first, second ScopeSelectorFilter) ScopeSelectorFilter {
	scopeID := cmp.Or(first.ScopeID, second.ScopeID)
	if first.MatchAll || second.MatchAll {
		return ScopeSelectorFilter{
			ScopeID:   scopeID,
			Tags:      nil,
			Classes:   nil,
			IDs:       nil,
			AttrNames: nil,
			MatchAll:  true,
		}
	}
	return ScopeSelectorFilter{
		ScopeID:   scopeID,
		Tags:      normaliseStringSet(slices.Concat(first.Tags, second.Tags), true),
		Classes:   normaliseStringSet(slices.Concat(first.Classes, second.Classes), false),
		IDs:       normaliseStringSet(slices.Concat(first.IDs, second.IDs), false),
		AttrNames: normaliseStringSet(slices.Concat(first.AttrNames, second.AttrNames), true),
		MatchAll:  false,
	}
}

// normaliseSelectorFilters deduplicates, merges, and sorts selector filters by ScopeID.
//
// Takes filters ([]ScopeSelectorFilter) which are the raw filters to normalise.
//
// Returns []ScopeSelectorFilter which is sorted by ScopeID, or nil when empty.
func normaliseSelectorFilters(filters []ScopeSelectorFilter) []ScopeSelectorFilter {
	if len(filters) == 0 {
		return nil
	}
	mergedByScope := make(map[string]ScopeSelectorFilter, len(filters))
	for _, filter := range filters {
		if filter.ScopeID == "" {
			continue
		}
		normalised := normaliseSingleFilter(filter)
		if existing, exists := mergedByScope[filter.ScopeID]; exists {
			mergedByScope[filter.ScopeID] = MergeScopeSelectorFilters(existing, normalised)
		} else {
			mergedByScope[filter.ScopeID] = normalised
		}
	}
	if len(mergedByScope) == 0 {
		return nil
	}
	return slices.SortedFunc(maps.Values(mergedByScope), func(a, b ScopeSelectorFilter) int {
		return cmp.Compare(a.ScopeID, b.ScopeID)
	})
}

// normaliseSingleFilter normalises a single ScopeSelectorFilter's slices and MatchAll
// invariant.
//
// Takes filter (ScopeSelectorFilter) which is the filter to normalise.
//
// Returns ScopeSelectorFilter with sorted, deduplicated slices or empty slices when
// MatchAll is true.
func normaliseSingleFilter(filter ScopeSelectorFilter) ScopeSelectorFilter {
	if filter.MatchAll {
		return ScopeSelectorFilter{
			ScopeID:   filter.ScopeID,
			Tags:      nil,
			Classes:   nil,
			IDs:       nil,
			AttrNames: nil,
			MatchAll:  true,
		}
	}
	return ScopeSelectorFilter{
		ScopeID:   filter.ScopeID,
		Tags:      normaliseStringSet(filter.Tags, true),
		Classes:   normaliseStringSet(filter.Classes, false),
		IDs:       normaliseStringSet(filter.IDs, false),
		AttrNames: normaliseStringSet(filter.AttrNames, true),
		MatchAll:  false,
	}
}

// normaliseStringSet filters empty strings, optionally lowercases values, sorts, and
// deduplicates the slice.
//
// Takes values ([]string) which are the candidate strings.
// Takes lowercase (bool) which converts values to lowercase when true.
//
// Returns []string which is sorted and deduplicated, or nil when empty.
func normaliseStringSet(values []string, lowercase bool) []string {
	if len(values) == 0 {
		return nil
	}
	cleaned := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if lowercase {
			value = strings.ToLower(value)
		}
		cleaned = append(cleaned, value)
	}
	if len(cleaned) == 0 {
		return nil
	}
	slices.Sort(cleaned)
	return slices.Compact(cleaned)
}
