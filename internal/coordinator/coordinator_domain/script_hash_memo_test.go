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

package coordinator_domain

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScriptFactsMemo_EvictsTheLeastRecentlyUsedEntryAtItsLimit(t *testing.T) {
	t.Parallel()

	memo := newScriptFactsMemo(2)
	require.NoError(t, memo.Put(scriptFactsKey{path: "first"}, scriptFacts{scriptHash: "1"}))
	require.NoError(t, memo.Put(scriptFactsKey{path: "second"}, scriptFacts{scriptHash: "2"}))
	_, firstFound := memo.Get(scriptFactsKey{path: "first"})
	require.True(t, firstFound)
	require.NoError(t, memo.Put(scriptFactsKey{path: "third"}, scriptFacts{scriptHash: "3"}))

	_, secondKept := memo.Get(scriptFactsKey{path: "second"})
	assert.False(t, secondKept, "the least recently used entry is evicted once the limit is reached")
	third, thirdKept := memo.Get(scriptFactsKey{path: "third"})
	require.True(t, thirdKept)
	assert.Equal(t, "3", third.scriptHash)
	assert.Equal(t, 2, memo.Stats().Entries)
}

func TestScriptFactsMemo_NonPositiveLimitUsesTheDefault(t *testing.T) {
	t.Parallel()

	memo := newScriptFactsMemo(0)
	for index := range defaultScriptFactsMemoLimit + 1 {
		require.NoError(t, memo.Put(scriptFactsKey{path: strconv.Itoa(index)}, scriptFacts{}))
	}

	assert.Equal(t, defaultScriptFactsMemoLimit, memo.Stats().Entries)
}

func TestWithScriptFactsMemoLimit(t *testing.T) {
	t.Parallel()

	options := applyCoordinatorOptions(WithScriptFactsMemoLimit(7))

	assert.Equal(t, 7, options.scriptFactsMemoLimit)
}
