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
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/piko/wdk/clock"
)

const (
	indexRoot = "/project"
)

func coversAll(string) bool { return true }

func newIndexFixture(files map[string]string, options ...sourceset_domain.SourceIndexOption) (*sourceset_domain.SourceIndex, mapFSTree) {
	tree := newMapFSTree(files)
	index := sourceset_domain.NewSourceIndex(func(string) sourceset_domain.SourceTreePort { return tree }, options...)
	index.SetCoverage(coversAll, true)
	return index, tree
}

func stampOf(t *testing.T, index *sourceset_domain.SourceIndex, path string) uint64 {
	t.Helper()
	stamp, ok := index.Stamp(path)
	require.True(t, ok, "the index vouches for %s", path)
	return stamp
}

func TestSourceIndex_VouchesOnlyForWalkedSources(t *testing.T) {
	t.Parallel()

	index, _ := newIndexFixture(indexFiles())
	_, unwalked := index.Stamp(indexRoot + "/main.go")
	_, err := index.Sources(indexRoot)
	require.NoError(t, err)
	_, styles := index.Stamp(indexRoot + "/styles/site.css")
	_, testFile := index.Stamp(indexRoot + "/pkg/util/x_test.go")
	_, member := index.Stamp(indexRoot + "/main.go")

	assert.False(t, unwalked)
	assert.False(t, styles)
	assert.False(t, testFile)
	assert.True(t, member)
}

func indexFiles() map[string]string {
	return map[string]string{
		"go.mod":             "module example.com/project\n",
		"main.go":            "package main\n",
		"pages/index.pk":     "<template></template>",
		"partials/card.pk":   "<template></template>",
		"pkg/util/util.go":   "package util\n",
		"pkg/util/x_test.go": "package util\n",
	}
}

func TestSourceIndex_WalksEachRootOnce(t *testing.T) {
	t.Parallel()

	index, _ := newIndexFixture(indexFiles())

	first, err := index.Sources(indexRoot)
	require.NoError(t, err)
	for range 5 {
		again, err := index.Sources(indexRoot)
		require.NoError(t, err)
		assert.Equal(t, first, again)
	}

	assert.Equal(t, []string{"main.go", "pkg/util/util.go"}, first.GoFiles)
	assert.Equal(t, []string{"pages/index.pk", "partials/card.pk"}, first.PKFiles)
	assert.Equal(t, uint64(1), index.Stats().Walks)
}

func TestSourceIndex_ContentChangeKeepsTheWalkAndChangesTheStamp(t *testing.T) {
	t.Parallel()

	index, _ := newIndexFixture(indexFiles())
	_, err := index.Sources(indexRoot)
	require.NoError(t, err)
	page := indexRoot + "/pages/index.pk"
	card := indexRoot + "/partials/card.pk"
	pageBefore, cardBefore, versionBefore := stampOf(t, index, page), stampOf(t, index, card), index.Version()

	index.FileChanged(page)

	assert.NotEqual(t, pageBefore, stampOf(t, index, page))
	assert.Equal(t, cardBefore, stampOf(t, index, card))
	assert.Greater(t, index.Version(), versionBefore)
	_, err = index.Sources(indexRoot)
	require.NoError(t, err)
	assert.Equal(t, uint64(1), index.Stats().Walks)
}

func TestSourceIndex_AddedFileRewalksItsRoot(t *testing.T) {
	t.Parallel()

	index, tree := newIndexFixture(indexFiles())
	_, err := index.Sources(indexRoot)
	require.NoError(t, err)
	other, err := index.Sources("/elsewhere")
	require.NoError(t, err)
	tree.files["pages/about.pk"] = &fstest.MapFile{Data: []byte("<template></template>")}

	index.FileAddedOrRemoved(indexRoot + "/pages/about.pk")

	sources, err := index.Sources(indexRoot)
	require.NoError(t, err)
	assert.Contains(t, sources.PKFiles, "pages/about.pk")
	again, err := index.Sources("/elsewhere")
	require.NoError(t, err)
	assert.Equal(t, other, again)
	assert.Equal(t, uint64(3), index.Stats().Walks)
}

func TestSourceIndex_RemovedDirectoryRestampsItsFiles(t *testing.T) {
	t.Parallel()

	index, _ := newIndexFixture(indexFiles())
	_, err := index.Sources(indexRoot)
	require.NoError(t, err)
	util := indexRoot + "/pkg/util/util.go"
	before := stampOf(t, index, util)

	index.FileAddedOrRemoved(indexRoot + "/pkg")
	_, err = index.Sources(indexRoot)
	require.NoError(t, err)

	assert.NotEqual(t, before, stampOf(t, index, util))
}

func TestSourceIndex_PeriodicReindexRepairsAMissedEvent(t *testing.T) {
	t.Parallel()

	mockClock := clock.NewMockClock(time.Unix(0, 0))
	index, tree := newIndexFixture(indexFiles(), sourceset_domain.WithSourceIndexClock(mockClock))
	_, err := index.Sources(indexRoot)
	require.NoError(t, err)
	page := indexRoot + "/pages/index.pk"
	stampBefore := stampOf(t, index, page)
	tree.files["pages/missed.pk"] = &fstest.MapFile{Data: []byte("<template></template>")}

	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	baseline := mockClock.TimerCount()
	go func() {
		defer close(done)
		index.Run(ctx, time.Minute)
	}()
	require.True(t, mockClock.AwaitTimerSetup(baseline, time.Second))
	mockClock.Advance(time.Minute)
	require.Eventually(t, func() bool { return index.Stats().Reindexes == 1 }, time.Second, time.Millisecond)
	cancel(errors.New("test finished"))
	<-done

	sources, err := index.Sources(indexRoot)
	require.NoError(t, err)
	assert.Contains(t, sources.PKFiles, "pages/missed.pk")
	assert.NotEqual(t, stampBefore, stampOf(t, index, page))
}

func TestSourceIndex_ConcurrentChangesAndReads(t *testing.T) {
	t.Parallel()

	index, _ := newIndexFixture(indexFiles())
	page := indexRoot + "/pages/index.pk"
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Go(func() {
			for iteration := range 200 {
				switch (worker + iteration) % 4 {
				case 0:
					index.FileChanged(page)
				case 1:
					_, _ = index.Stamp(page)
				case 2:
					_, _ = index.Sources(indexRoot)
				default:
					_ = index.Version()
				}
			}
		})
	}
	wg.Wait()

	sources, err := index.Sources(indexRoot)
	require.NoError(t, err)
	assert.Len(t, sources.PKFiles, 2)
}

func TestSourceIndex_MissingRootHasNoSources(t *testing.T) {
	t.Parallel()

	index := sourceset_domain.NewSourceIndex(func(string) sourceset_domain.SourceTreePort { return newMapFSTree(map[string]string{}) })

	sources, err := index.Sources("/missing")

	require.NoError(t, err)
	assert.Empty(t, sources.GoFiles)
	assert.Empty(t, sources.PKFiles)
}

func TestSourceIndex_CoverageLimitsWhatIsVouchedFor(t *testing.T) {
	t.Parallel()

	index, _ := newIndexFixture(indexFiles())
	index.SetCoverage(func(path string) bool { return strings.HasPrefix(path, indexRoot+"/pages/") }, true)
	_, err := index.Sources(indexRoot)
	require.NoError(t, err)

	_, page := index.Stamp(indexRoot + "/pages/index.pk")
	_, util := index.Stamp(indexRoot + "/pkg/util/util.go")

	assert.True(t, page)
	assert.False(t, util)
}

func TestSourceIndex_WalkPerUseFindsUnreportedAdditions(t *testing.T) {
	t.Parallel()

	index, tree := newIndexFixture(indexFiles())
	index.SetCoverage(coversAll, false)
	_, err := index.Sources(indexRoot)
	require.NoError(t, err)
	tree.files["models/user.go"] = &fstest.MapFile{Data: []byte("package models\n")}

	sources, err := index.Sources(indexRoot)
	require.NoError(t, err)

	assert.Contains(t, sources.GoFiles, "models/user.go")
	assert.Equal(t, uint64(2), index.Stats().Walks)
}

func TestSourceIndex_TrustsNothingUntilCoverageIsDeclared(t *testing.T) {
	t.Parallel()

	tree := newMapFSTree(indexFiles())
	index := sourceset_domain.NewSourceIndex(func(string) sourceset_domain.SourceTreePort { return tree })
	_, err := index.Sources(indexRoot)
	require.NoError(t, err)
	_, err = index.Sources(indexRoot)
	require.NoError(t, err)

	_, vouched := index.Stamp(indexRoot + "/main.go")

	assert.False(t, vouched)
	assert.Equal(t, uint64(2), index.Stats().Walks)
}

func TestSourceIndex_RootsVersionTracksChangesBeneathCoveredRoots(t *testing.T) {
	t.Parallel()

	index, _ := newIndexFixture(indexFiles())
	roots := []string{"/replaced/lib"}

	first, ok := index.RootsVersion(roots)
	require.True(t, ok)
	index.FileChanged("/project/pages/index.pk")
	unrelated, ok := index.RootsVersion(roots)
	require.True(t, ok)
	assert.Equal(t, first, unrelated, "changes elsewhere leave the version alone")

	index.FileChanged("/replaced/lib/lib.go")
	changed, ok := index.RootsVersion(roots)
	require.True(t, ok)
	assert.NotEqual(t, first, changed)

	index.SetCoverage(func(path string) bool { return strings.HasPrefix(path, "/project/") }, true)
	_, ok = index.RootsVersion(roots)
	assert.False(t, ok, "an unwatched root cannot be vouched for")
}

func TestSourceIndex_StampsHoldOnlyWalkedFiles(t *testing.T) {
	t.Parallel()

	index, _ := newIndexFixture(indexFiles())
	_, err := index.Sources(indexRoot)
	require.NoError(t, err)
	member := stampOf(t, index, indexRoot+"/main.go")

	for event := range 100 {
		index.FileChanged(indexRoot + "/dist/output-" + strings.Repeat("x", event%7) + ".js")
		index.FileAddedOrRemoved(indexRoot + "/node_modules/package-" + strings.Repeat("y", event%5))
	}

	assert.Equal(t, 1, index.Stats().TrackedFiles, "events for files no walked root lists hold no stamp")
	_, err = index.Sources(indexRoot)
	require.NoError(t, err)
	index.FileChanged(indexRoot + "/main.go")
	assert.NotEqual(t, member, stampOf(t, index, indexRoot+"/main.go"))
}

func TestSourceIndex_AdditionsForgetOnlyTheStampsBeneathThem(t *testing.T) {
	t.Parallel()

	files := indexFiles()
	const tracked = 200
	for index := range tracked {
		files["pkg/many/file"+strings.Repeat("x", index%7)+string(rune('a'+index%26))+string(rune('a'+index/26))+".go"] = "package many\n"
	}
	index, _ := newIndexFixture(files)
	sources, err := index.Sources(indexRoot)
	require.NoError(t, err)
	for _, relativePath := range sources.GoFiles {
		stampOf(t, index, indexRoot+"/"+relativePath)
	}
	stampsHeld := index.Stats().TrackedFiles
	require.Greater(t, stampsHeld, tracked/2)

	const additions = 50
	for addition := range additions {
		index.FileAddedOrRemoved(indexRoot + "/generated/out" + string(rune('a'+addition%26)) + string(rune('a'+addition/26)) + ".go")
	}

	assert.Equal(t, uint64(0), index.Stats().ForgottenStamps, "additions beside the tracked files visit none of their stamps")
	assert.Equal(t, stampsHeld, index.Stats().TrackedFiles)

	index.FileAddedOrRemoved(indexRoot + "/pkg/many")

	assert.Equal(t, uint64(stampsHeld-2), index.Stats().ForgottenStamps, "removing a directory forgets exactly the stamps beneath it")
	assert.Equal(t, 2, index.Stats().TrackedFiles)
}
