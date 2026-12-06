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

package sourceset_domain_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/sourceset/sourceset_domain"
)

func TestSourceIndex_ChangesSinceNamesEachChangedFileOnce(t *testing.T) {
	t.Parallel()

	index, _ := newIndexFixture(indexFiles())
	base := index.Version()
	index.FileChanged(indexRoot + "/main.go")
	index.FileChanged(indexRoot + "/pages/index.pk")
	index.FileChanged(indexRoot + "/main.go")

	paths, head, ok := index.ChangesSince(base)

	require.True(t, ok)
	assert.Equal(t, index.Version(), head)
	assert.ElementsMatch(t, []string{indexRoot + "/main.go", indexRoot + "/pages/index.pk"}, paths)
}

func TestSourceIndex_ChangesSinceStartsAfterTheBase(t *testing.T) {
	t.Parallel()

	index, _ := newIndexFixture(indexFiles())
	index.FileChanged(indexRoot + "/main.go")
	base := index.Version()
	index.FileChanged(indexRoot + "/pages/index.pk")

	paths, _, ok := index.ChangesSince(base)

	require.True(t, ok)
	assert.Equal(t, []string{indexRoot + "/pages/index.pk"}, paths)
}

func TestSourceIndex_ChangesSinceTheHeadIsEmpty(t *testing.T) {
	t.Parallel()

	index, _ := newIndexFixture(indexFiles())
	index.FileChanged(indexRoot + "/main.go")

	paths, head, ok := index.ChangesSince(index.Version())

	require.True(t, ok)
	assert.Empty(t, paths)
	assert.Equal(t, index.Version(), head)
}

func TestSourceIndex_ChangesSinceRefusesVersionsBeforeABarrier(t *testing.T) {
	t.Parallel()

	barriers := map[string]func(index *sourceset_domain.SourceIndex){
		"addition": func(index *sourceset_domain.SourceIndex) { index.FileAddedOrRemoved(indexRoot + "/pages/new.pk") },
		"reindex":  func(index *sourceset_domain.SourceIndex) { index.Reindex() },
		"coverage": func(index *sourceset_domain.SourceIndex) { index.SetCoverage(coversAll, true) },
	}
	for name, barrier := range barriers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			index, _ := newIndexFixture(indexFiles())
			index.FileChanged(indexRoot + "/main.go")
			base := index.Version()
			barrier(index)
			after := index.Version()
			index.FileChanged(indexRoot + "/pages/index.pk")

			_, _, beforeBarrier := index.ChangesSince(base)
			paths, _, afterBarrier := index.ChangesSince(after)

			assert.False(t, beforeBarrier)
			require.True(t, afterBarrier)
			assert.Equal(t, []string{indexRoot + "/pages/index.pk"}, paths)
		})
	}
}

func TestSourceIndex_ChangesSinceRefusesAFutureVersion(t *testing.T) {
	t.Parallel()

	index, _ := newIndexFixture(indexFiles())

	_, _, ok := index.ChangesSince(index.Version() + 1)

	assert.False(t, ok)
}

func TestSourceIndex_ChangesSinceForgetsTheOldestChangesWhenFull(t *testing.T) {
	t.Parallel()

	index, _ := newIndexFixture(indexFiles())
	base := index.Version()
	for change := range 5000 {
		index.FileChanged(fmt.Sprintf("%s/pages/page%d.pk", indexRoot, change))
	}
	recent := index.Version() - 10
	paths, _, recentOK := index.ChangesSince(recent)
	_, _, baseOK := index.ChangesSince(base)

	assert.False(t, baseOK)
	require.True(t, recentOK)
	assert.Len(t, paths, 10)
}
