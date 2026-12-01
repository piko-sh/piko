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

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnnotatorMemoLimits_WithDefaultsFillsUnsetLimits(t *testing.T) {
	t.Parallel()

	limits := annotatorMemoLimits{collectionExpansions: 3, componentFacts: -1}.withDefaults()

	assert.Equal(t, annotatorMemoLimits{
		collectionExpansions:   3,
		componentFacts:         defaultComponentFactsMemoLimit,
		componentParseFailures: defaultComponentParseFailureLimit,
		virtualisedComponents:  defaultVirtualisationMemoEntries,
		virtualisationBytes:    defaultVirtualisationMemoBytes,
	}, limits)
}

func TestAnnotatorMemoLimits_OptionsSetEachLimit(t *testing.T) {
	t.Parallel()

	options := annotatorServiceOptions{}
	for _, option := range []AnnotatorServiceOption{
		WithCollectionExpansionMemoLimit(5),
		WithComponentFactsMemoLimit(6),
		WithComponentParseFailureLimit(7),
		WithVirtualisationMemoLimits(8, 9),
	} {
		option(&options)
	}

	assert.Equal(t, annotatorMemoLimits{
		collectionExpansions:   5,
		componentFacts:         6,
		componentParseFailures: 7,
		virtualisedComponents:  8,
		virtualisationBytes:    9,
	}, options.memoLimits)
}

func TestComponentParses_RemembersAtMostTheFailureLimit(t *testing.T) {
	t.Parallel()

	parses := newComponentParses(2)
	for _, key := range []string{"a", "b", "c"} {
		require.NoError(t, parses.failures.Put(key, componentParseFailure{}))
	}

	assert.Equal(t, 2, parses.failures.Stats().Entries)
}
