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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScriptFactsMemo_EvictsTheOldestEntryAtItsLimit(t *testing.T) {
	t.Parallel()

	memo := scriptFactsMemo{limit: 2}
	memo.put(scriptFactsKey{path: "first"}, scriptFacts{scriptHash: "1"})
	memo.put(scriptFactsKey{path: "second"}, scriptFacts{scriptHash: "2"})
	memo.put(scriptFactsKey{path: "third"}, scriptFacts{scriptHash: "3"})

	_, firstKept := memo.get(scriptFactsKey{path: "first"})
	assert.False(t, firstKept, "the oldest entry is evicted once the limit is reached")
	third, thirdKept := memo.get(scriptFactsKey{path: "third"})
	require.True(t, thirdKept)
	assert.Equal(t, "3", third.scriptHash)
	assert.Len(t, memo.order, 2)
}

func TestScriptFactsMemo_ZeroLimitUsesTheDefault(t *testing.T) {
	t.Parallel()

	memo := scriptFactsMemo{}
	memo.put(scriptFactsKey{path: "only"}, scriptFacts{})

	_, kept := memo.get(scriptFactsKey{path: "only"})
	assert.True(t, kept)
}

func TestWithScriptFactsMemoLimit(t *testing.T) {
	t.Parallel()

	options := applyCoordinatorOptions(WithScriptFactsMemoLimit(7))

	assert.Equal(t, 7, options.scriptFactsMemoLimit)
}

func TestPKImportsOf_ReadsBackquotedImports(t *testing.T) {
	t.Parallel()

	imports, err := pkImportsOf("package main\n\nimport (\n\tcard `partials/card.pk`\n\t\"strings\"\n\tbadge \"partials/badge.pk\"\n)\n")

	require.NoError(t, err)
	assert.Equal(t, []string{"partials/card.pk", "partials/badge.pk"}, imports)
}

func TestComputeScriptFacts_KeysAnUnparsableComponentByItsContent(t *testing.T) {
	t.Parallel()

	first, err := computeScriptFacts(t.Context(), "broken.pk", []byte("<template><p>{{ a + }}</p></template>"))
	require.NoError(t, err)
	second, err := computeScriptFacts(t.Context(), "broken.pk", []byte("<template><p>{{ a - }}</p></template>"))
	require.NoError(t, err)

	assert.True(t, strings.HasPrefix(first.phase1Digest, unparsablePhase1Prefix), "a parse failure is marked, not dropped")
	assert.NotEqual(t, first.phase1Digest, second.phase1Digest, "two different broken files do not share a key")
}
