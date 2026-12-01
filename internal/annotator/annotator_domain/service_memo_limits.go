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

package annotator_domain

// annotatorMemoLimits sets the cache limits across builds, with defaults for nonpositive
// values.
type annotatorMemoLimits struct {
	// collectionExpansions bounds the memoised collection expansions.
	collectionExpansions int

	// componentFacts limits the number of component fact entries.
	componentFacts int

	// componentParseFailures bounds how many failed parses are remembered.
	componentParseFailures int

	// virtualisedComponents bounds how many rewritten components are remembered.
	virtualisedComponents int

	// virtualisationBytes bounds the estimated resident size of the rewritten components.
	virtualisationBytes int64
}

// withDefaults replaces each nonpositive limit with its default.
//
// Returns annotatorMemoLimits which holds only positive limits.
func (l annotatorMemoLimits) withDefaults() annotatorMemoLimits {
	if l.collectionExpansions < 1 {
		l.collectionExpansions = defaultCollectionExpansionMemoLimit
	}
	if l.componentFacts < 1 {
		l.componentFacts = defaultComponentFactsMemoLimit
	}
	if l.componentParseFailures < 1 {
		l.componentParseFailures = defaultComponentParseFailureLimit
	}
	if l.virtualisedComponents < 1 {
		l.virtualisedComponents = defaultVirtualisationMemoEntries
	}
	if l.virtualisationBytes < 1 {
		l.virtualisationBytes = defaultVirtualisationMemoBytes
	}
	return l
}

// WithCollectionExpansionMemoLimit limits the number of collection expansions cached
// across builds.
//
// The cache evicts the least recently used expansion first.
//
// Takes limit (int) which sets the entry limit. Nonpositive values select the default.
//
// Returns AnnotatorServiceOption which sets the limit.
func WithCollectionExpansionMemoLimit(limit int) AnnotatorServiceOption {
	return func(opts *annotatorServiceOptions) {
		opts.memoLimits.collectionExpansions = limit
	}
}

// WithComponentFactsMemoLimit limits the number of component fact entries cached across
// builds.
//
// Takes limit (int) which sets the entry limit. Nonpositive values select the default.
//
// Returns AnnotatorServiceOption which sets the limit.
func WithComponentFactsMemoLimit(limit int) AnnotatorServiceOption {
	return func(opts *annotatorServiceOptions) {
		opts.memoLimits.componentFacts = limit
	}
}

// WithComponentParseFailureLimit limits the number of cached parse failures.
//
// Takes limit (int) which sets the entry limit. Nonpositive values select the default.
//
// Returns AnnotatorServiceOption which sets the limit.
func WithComponentParseFailureLimit(limit int) AnnotatorServiceOption {
	return func(opts *annotatorServiceOptions) {
		opts.memoLimits.componentParseFailures = limit
	}
}

// WithVirtualisationMemoLimits bounds the rewritten components the service remembers
// across builds.
//
// Takes entries (int) which is the most components kept. Values below one keep the
// default.
// Takes maximumBytes (int64) which bounds their estimated resident size. Values below one
// keep the default.
//
// Returns AnnotatorServiceOption which sets the limits.
func WithVirtualisationMemoLimits(entries int, maximumBytes int64) AnnotatorServiceOption {
	return func(opts *annotatorServiceOptions) {
		opts.memoLimits.virtualisedComponents = entries
		opts.memoLimits.virtualisationBytes = maximumBytes
	}
}
