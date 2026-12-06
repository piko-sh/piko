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

package lifecycle_adapters

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/sourceset/sourceset_adapters"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

func TestLocalReplaceTargetsReadsDirectoryReplacements(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	goMod := "module example.com/app\n\ngo 1.27.0\n\nreplace example.com/lib => ../lib\n\nreplace example.com/remote => example.com/fork v1.0.0\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte(goMod), 0o600))
	closure := NewReplaceClosureWatch(0)

	assert.Equal(t, []string{filepath.Join(filepath.Dir(root), "lib")}, closure.LocalReplaceTargets(t.Context(), root))
	assert.Empty(t, closure.LocalReplaceTargets(t.Context(), filepath.Join(root, "missing")))
}

type countingSandbox struct {
	safedisk.Sandbox
	reads *int
}

func (s countingSandbox) ReadFile(name string) ([]byte, error) {
	*s.reads++
	return s.Sandbox.ReadFile(name)
}

func TestLocalReplaceTargetsReadsGoModOnlyWhenItChanges(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	goModPath := filepath.Join(root, "go.mod")
	settled := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	writeGoMod := func(content string) {
		require.NoError(t, os.WriteFile(goModPath, []byte(content), 0o600))
		require.NoError(t, os.Chtimes(goModPath, settled, settled))
		settled = settled.Add(time.Second)
	}
	writeGoMod("module example.com/app\n\nreplace example.com/lib => ../lib\n")
	reads := 0
	mockClock := clock.NewMockClock(settled.Add(time.Hour))
	cache := newReplaceTargetCache()
	cache.clock = mockClock
	cache.openSandbox = func(directory string) (safedisk.Sandbox, error) {
		sandbox, err := safedisk.NewSandbox(directory, safedisk.ModeReadOnly)
		return countingSandbox{Sandbox: sandbox, reads: &reads}, err
	}

	first := cache.targetsOf(t.Context(), root)
	assert.Equal(t, first, cache.targetsOf(t.Context(), root))
	assert.Equal(t, 1, reads, "an unchanged go.mod is parsed once")

	writeGoMod("module example.com/app\n\nreplace example.com/lib => ../library\n")
	assert.Equal(t, []string{filepath.Join(filepath.Dir(root), "library")}, cache.targetsOf(t.Context(), root))
	assert.Equal(t, 2, reads)

	mockClock.Set(settled)
	cache.targetsOf(t.Context(), root)
	assert.Equal(t, 3, reads, "a go.mod changed within the timestamp granularity is read again")
}

func TestLocalReplaceTargetsRemembersABoundedNumberOfModules(t *testing.T) {
	t.Parallel()

	cache := newReplaceTargetCache()
	cache.clock = clock.NewMockClock(time.Now().Add(time.Hour))
	for index := range maxReplaceTargetModules + 2 {
		root := filepath.Join(t.TempDir(), strconv.Itoa(index))
		require.NoError(t, os.MkdirAll(root, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n"), 0o600))
		cache.targetsOf(t.Context(), root)
	}

	assert.Len(t, cache.entries, maxReplaceTargetModules)
	assert.Len(t, cache.order, maxReplaceTargetModules)
}

func TestLocalReplaceTargetsOfAnUnparsableGoModIsEmpty(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\nreplace (\n"), 0o600))

	assert.Empty(t, NewReplaceClosureWatch(0).LocalReplaceTargets(t.Context(), root))
}

type replaceClosureFixture struct {
	index   *sourceset_domain.SourceIndex
	closure *ReplaceClosureWatch
	library string
}

func newReplaceClosureFixture(t *testing.T, limit int) replaceClosureFixture {
	t.Helper()
	root := t.TempDir()
	project := filepath.Join(root, "app")
	library := filepath.Join(root, "lib")
	for _, directory := range []string{project, filepath.Join(library, "used"), filepath.Join(library, "unused")} {
		require.NoError(t, os.MkdirAll(directory, 0o750))
	}
	for path, content := range map[string]string{
		filepath.Join(project, "go.mod"):              "module example.com/app\n\nreplace example.com/lib => ../lib\n",
		filepath.Join(library, "go.mod"):              "module example.com/lib\n",
		filepath.Join(library, "used", "used.go"):     "package used\n",
		filepath.Join(library, "unused", "unused.go"): "package unused\n",
	} {
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}

	index := sourceset_domain.NewSourceIndex(func(baseDir string) sourceset_domain.SourceTreePort {
		return sourceset_adapters.NewDiskTree(baseDir, func() (safedisk.Sandbox, error) {
			return safedisk.NewNoOpSandbox(baseDir, safedisk.ModeReadOnly)
		})
	})
	inner, err := NewFSNotifyWatcher(nil)
	require.NoError(t, err)
	closure := NewReplaceClosureWatch(limit)
	watcher := NewSourceIndexingWatcher(inner, index, time.Hour, WithReplaceClosureWatch(closure))
	ctx, cancel := context.WithCancelCause(context.Background())
	events, err := watcher.Watch(ctx, nil, []string{project})
	require.NoError(t, err)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for range events {
		}
	}()
	t.Cleanup(func() {
		cancel(errors.New("test finished"))
		require.NoError(t, watcher.Close())
		<-drained
	})
	return replaceClosureFixture{index: index, closure: closure, library: library}
}

func (f replaceClosureFixture) path(parts ...string) string {
	return filepath.Join(append([]string{f.library}, parts...)...)
}

func TestReplaceClosureWatchCoversOnlyTheDirectoriesAskedFor(t *testing.T) {
	fixture := newReplaceClosureFixture(t, 0)
	watched := []string{fixture.library, fixture.path("used")}

	_, covered := fixture.index.RootsVersion(watched)
	require.False(t, covered, "nothing is vouched for before the closure is announced")

	fixture.closure.WatchReplaceDirectories(t.Context(), watched)
	before, covered := fixture.index.RootsVersion(watched)
	require.True(t, covered)
	_, covered = fixture.index.RootsVersion([]string{fixture.path("unused")})
	assert.False(t, covered, "a replace-target directory outside the closure is not vouched for")

	require.NoError(t, os.WriteFile(fixture.path("used", "used.go"), []byte("package used\n\nconst Changed = 1\n"), 0o600))
	require.Eventually(t, func() bool {
		after, ok := fixture.index.RootsVersion(watched)
		return ok && after != before
	}, 5*time.Second, 10*time.Millisecond, "an edit in a closure directory changes the version")

	middle, _ := fixture.index.RootsVersion(watched)
	require.NoError(t, os.WriteFile(fixture.path("go.mod"), []byte("module example.com/lib\n\ngo 1.26\n"), 0o600))
	require.Eventually(t, func() bool {
		after, ok := fixture.index.RootsVersion(watched)
		return ok && after != middle
	}, 5*time.Second, 10*time.Millisecond, "an edit of the target's go.mod changes the version")
}

func TestReplaceClosureWatchStopsAtItsLimit(t *testing.T) {
	fixture := newReplaceClosureFixture(t, 1)

	fixture.closure.WatchReplaceDirectories(t.Context(), []string{fixture.library, fixture.path("used")})

	assert.True(t, fixture.closure.Covers(fixture.path("go.mod")))
	assert.False(t, fixture.closure.Covers(fixture.path("used", "used.go")))
	_, covered := fixture.index.RootsVersion([]string{fixture.library, fixture.path("used")})
	assert.False(t, covered, "a set beyond the limit is not vouched for")
	fixture.closure.mu.Lock()
	defer fixture.closure.mu.Unlock()
	assert.True(t, fixture.closure.limitReported, "reaching the limit is reported")
}

func TestReplaceClosureWatchWatchesARecreatedDirectoryAgain(t *testing.T) {
	fixture := newReplaceClosureFixture(t, 0)
	used := fixture.path("used")
	fixture.closure.WatchReplaceDirectories(t.Context(), []string{fixture.library, used})
	require.True(t, fixture.closure.Covers(filepath.Join(used, "used.go")))

	require.NoError(t, os.RemoveAll(used))
	require.Eventually(t, func() bool {
		return !fixture.closure.Covers(filepath.Join(used, "used.go"))
	}, 5*time.Second, 10*time.Millisecond, "a removed directory is no longer covered")

	require.NoError(t, os.MkdirAll(used, 0o750))
	fixture.closure.WatchReplaceDirectories(t.Context(), []string{fixture.library, used})
	assert.True(t, fixture.closure.Covers(filepath.Join(used, "used.go")), "announcing the closure again watches the recreated directory")
}

func TestReplaceClosureWatchIgnoresRequestsBeforeItIsAttached(t *testing.T) {
	t.Parallel()
	closure := NewReplaceClosureWatch(0)

	closure.WatchReplaceDirectories(t.Context(), []string{t.TempDir()})

	assert.False(t, closure.Covers(filepath.Join(t.TempDir(), "file.go")))
}
