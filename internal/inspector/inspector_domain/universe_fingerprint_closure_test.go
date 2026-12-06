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

package inspector_domain

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

type fakeClosureWatch struct {
	watched   map[string]bool
	versions  map[string]uint64
	announced [][]string
	limit     int
	mu        sync.Mutex
}

func newFakeClosureWatch(limit int) *fakeClosureWatch {
	return &fakeClosureWatch{watched: map[string]bool{}, versions: map[string]uint64{}, limit: limit}
}

func (f *fakeClosureWatch) RootsVersion(roots []string) (uint64, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var combined uint64
	for _, root := range roots {
		if !f.watched[root] {
			return 0, false
		}
		combined = combined*31 + f.versions[root] + 1
	}
	return combined, true
}

func (f *fakeClosureWatch) WatchReplaceDirectories(_ context.Context, directories []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.announced = append(f.announced, slices.Clone(directories))
	for _, directory := range directories {
		if f.limit > 0 && len(f.watched) >= f.limit && !f.watched[directory] {
			continue
		}
		f.watched[directory] = true
	}
}

func (f *fakeClosureWatch) report(directory string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.watched[directory] {
		f.versions[directory]++
	}
}

func (f *fakeClosureWatch) lastAnnouncement() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.announced) == 0 {
		return nil
	}
	return f.announced[len(f.announced)-1]
}

type closureFixture struct {
	fingerprinter *UniverseFingerprinter
	watch         *fakeClosureWatch
	config        inspector_dto.Config
	library       string
	touches       int
}

func newClosureFixture(t *testing.T, versions ReplaceTargetVersionsPort) *closureFixture {
	t.Helper()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"site/go.mod":    "module example.org/site\n\nreplace example.org/lib => ../lib\n",
		"lib/go.mod":     "module example.org/lib\n",
		"lib/used/a.go":  "package used\n",
		"lib/other/b.go": "package other\n",
	})
	config := inspector_dto.Config{}
	config.BaseDir = filepath.Join(root, "site")
	var options []FingerprintOption
	if versions != nil {
		options = append(options, WithReplaceTargetVersions(versions))
	}
	fixture := &closureFixture{
		fingerprinter: NewUniverseFingerprinter(nil, options...),
		watch:         nil,
		config:        config,
		library:       filepath.Join(root, "lib"),
	}
	if watch, ok := versions.(*fakeClosureWatch); ok {
		fixture.watch = watch
	}
	return fixture
}

func (f *closureFixture) key(t *testing.T) string {
	t.Helper()
	key, err := f.fingerprinter.UniverseKey(t.Context(), f.config)
	require.NoError(t, err)
	return key.Fingerprint
}

func (f *closureFixture) walks() int64 {
	return f.fingerprinter.Stats().ReplaceWalks
}

func (f *closureFixture) touch(t *testing.T, relative ...string) {
	t.Helper()
	f.touches++
	moment := time.Now().Add(time.Duration(f.touches) * time.Hour)
	path := filepath.Join(append([]string{f.library}, relative...)...)
	require.NoError(t, os.Chtimes(path, moment, moment))
}

func (f *closureFixture) directory(name string) string {
	return filepath.Join(f.library, name)
}

func TestUniverseFingerprinterWalksAnUnwatchedReplaceTargetOnEveryBuild(t *testing.T) {
	t.Parallel()
	versions := &fakeReplaceTargetVersions{}
	fixture := newClosureFixture(t, versions)

	for range 5 {
		fixture.key(t)
	}

	assert.Equal(t, int64(5), fixture.walks(), "a replace target nothing vouches for is walked on every build")
}

func TestUniverseFingerprinterStopsWalkingOnceTheClosureIsWatched(t *testing.T) {
	t.Parallel()
	fixture := newClosureFixture(t, newFakeClosureWatch(0))

	first := fixture.key(t)
	fixture.fingerprinter.closures.record(fixture.config.BaseDir, []string{fixture.directory("used")})
	confirmed := fixture.key(t)
	walksAfterConfirmation := fixture.walks()
	for range 5 {
		assert.Equal(t, first, fixture.key(t))
	}

	assert.Equal(t, first, confirmed, "the confirming walk keeps the key")
	assert.Equal(t, int64(2), walksAfterConfirmation, "the first build walks, and the build after the closure is recorded walks once to confirm it")
	assert.Equal(t, walksAfterConfirmation, fixture.walks(), "unchanged rebuilds walk nothing")
	assert.Equal(t, []string{fixture.library, fixture.directory("used")}, fixture.watch.lastAnnouncement(), "the watched set is each target root and each closure directory")
}

func TestUniverseFingerprinterInvalidatesOnAClosureFileChange(t *testing.T) {
	t.Parallel()
	fixture := newClosureFixture(t, newFakeClosureWatch(0))
	first := fixture.key(t)
	fixture.fingerprinter.closures.record(fixture.config.BaseDir, []string{fixture.directory("used")})
	fixture.key(t)

	fixture.touch(t, "used", "a.go")
	fixture.watch.report(fixture.directory("used"))
	changed := fixture.key(t)
	walks := fixture.walks()
	unchanged := fixture.key(t)

	assert.NotEqual(t, first, changed, "an edit in a closure package directory changes the key")
	assert.Equal(t, changed, unchanged)
	assert.Equal(t, walks, fixture.walks(), "the recomputed key is trusted again")
}

func TestUniverseFingerprinterInvalidatesOnAReplaceTargetGoModChange(t *testing.T) {
	t.Parallel()
	fixture := newClosureFixture(t, newFakeClosureWatch(0))
	first := fixture.key(t)
	fixture.fingerprinter.closures.record(fixture.config.BaseDir, []string{fixture.directory("used")})
	fixture.key(t)

	fixture.touch(t, "go.mod")
	fixture.watch.report(fixture.library)

	assert.NotEqual(t, first, fixture.key(t), "an edit of the target's go.mod changes the key")
}

func TestUniverseFingerprinterIgnoresChangesOutsideTheClosure(t *testing.T) {
	t.Parallel()
	fixture := newClosureFixture(t, newFakeClosureWatch(0))
	first := fixture.key(t)
	fixture.fingerprinter.closures.record(fixture.config.BaseDir, []string{fixture.directory("used")})
	fixture.key(t)
	walks := fixture.walks()

	fixture.touch(t, "other", "b.go")

	assert.Equal(t, first, fixture.key(t), "no build loaded the package, so no build served under the key depends on it")
	assert.Equal(t, walks, fixture.walks())
}

func TestUniverseFingerprinterConfirmsAGrownClosureByWalking(t *testing.T) {
	t.Parallel()
	fixture := newClosureFixture(t, newFakeClosureWatch(0))
	first := fixture.key(t)
	fixture.fingerprinter.closures.record(fixture.config.BaseDir, []string{fixture.directory("used")})
	fixture.key(t)

	fixture.touch(t, "other", "b.go")
	fixture.fingerprinter.closures.record(fixture.config.BaseDir, []string{fixture.directory("other")})
	grown := fixture.key(t)

	assert.NotEqual(t, first, grown, "a package that changed while unwatched is caught by the walk that confirms the grown closure")
	assert.Contains(t, fixture.watch.lastAnnouncement(), fixture.directory("other"), "the new directory is announced to the watcher")
}

func TestUniverseFingerprinterKeepsWalkingBeyondTheWatchLimit(t *testing.T) {
	t.Parallel()
	fixture := newClosureFixture(t, newFakeClosureWatch(1))
	fixture.key(t)
	fixture.fingerprinter.closures.record(fixture.config.BaseDir, []string{fixture.directory("used")})

	for range 3 {
		fixture.key(t)
	}

	assert.Equal(t, int64(4), fixture.walks(), "a closure the watcher cannot hold is walked on every build")
}

func TestUniverseFingerprinterKeepsWalkingBeyondTheClosureBound(t *testing.T) {
	t.Parallel()
	fixture := newClosureFixture(t, newFakeClosureWatch(0))
	fixture.key(t)
	directories := make([]string, 0, maxReplaceClosureDirectories+1)
	for index := range maxReplaceClosureDirectories + 1 {
		directories = append(directories, fixture.directory(fmt.Sprintf("p%04d", index)))
	}
	fixture.fingerprinter.closures.record(fixture.config.BaseDir, directories)

	for range 3 {
		fixture.key(t)
	}

	assert.Equal(t, int64(4), fixture.walks())
}

func TestAdmitReplaceClosure(t *testing.T) {
	t.Parallel()

	trusted := func(t *testing.T) (*closureFixture, inspector_dto.UniverseKey) {
		t.Helper()
		fixture := newClosureFixture(t, newFakeClosureWatch(0))
		fixture.key(t)
		fixture.fingerprinter.closures.record(fixture.config.BaseDir, []string{fixture.directory("used")})
		key, err := fixture.fingerprinter.UniverseKey(t.Context(), fixture.config)
		require.NoError(t, err)
		return fixture, key
	}

	t.Run("a closure inside the trusted one is admitted without a walk", func(t *testing.T) {
		t.Parallel()
		fixture, key := trusted(t)
		walks := fixture.walks()

		admitted := fixture.fingerprinter.admitReplaceClosure(t.Context(), fixture.config, key, []string{fixture.directory("used")}, true)

		assert.True(t, admitted)
		assert.Equal(t, walks, fixture.walks())
	})

	t.Run("a closure reaching an unchanged package is admitted by re-reading it against the walk and then trusted", func(t *testing.T) {
		t.Parallel()
		fixture, key := trusted(t)
		walks := fixture.walks()

		admitted := fixture.fingerprinter.admitReplaceClosure(t.Context(), fixture.config, key, []string{fixture.directory("other")}, true)
		after := fixture.key(t)

		assert.True(t, admitted)
		assert.Equal(t, key.Fingerprint, after)
		assert.Equal(t, walks, fixture.walks())
		assert.Equal(t, int64(1), fixture.fingerprinter.Stats().ClosureRechecks)
		assert.Contains(t, fixture.watch.lastAnnouncement(), fixture.directory("other"), "the new directory is watched before it is re-read")
	})

	t.Run("a closure admitted in a fresh process is covered by the walk that computed the key", func(t *testing.T) {
		t.Parallel()
		fixture := newClosureFixture(t, newFakeClosureWatch(0))
		key, err := fixture.fingerprinter.UniverseKey(t.Context(), fixture.config)
		require.NoError(t, err)

		admitted := fixture.fingerprinter.admitReplaceClosure(t.Context(), fixture.config, key, []string{fixture.directory("used")}, true)
		for range 3 {
			assert.Equal(t, key.Fingerprint, fixture.key(t))
		}

		assert.True(t, admitted)
		assert.Equal(t, int64(1), fixture.walks(), "one walk computes the key and vouches for the admitted closure")
	})

	t.Run("a closure package changed between the walk and the admission is refused", func(t *testing.T) {
		t.Parallel()
		fixture := newClosureFixture(t, newFakeClosureWatch(0))
		key, err := fixture.fingerprinter.UniverseKey(t.Context(), fixture.config)
		require.NoError(t, err)
		fixture.touch(t, "used", "a.go")

		admitted := fixture.fingerprinter.admitReplaceClosure(t.Context(), fixture.config, key, []string{fixture.directory("used")}, true)

		assert.False(t, admitted)
		assert.Equal(t, int64(2), fixture.walks(), "the re-read differs, so the targets are walked and the change found")
		assert.NotEqual(t, key.Fingerprint, fixture.key(t))
	})

	t.Run("a change reported in the trusted set since the walk forces a walk", func(t *testing.T) {
		t.Parallel()
		fixture, key := trusted(t)
		walks := fixture.walks()
		fixture.watch.report(fixture.directory("used"))

		admitted := fixture.fingerprinter.admitReplaceClosure(t.Context(), fixture.config, key, []string{fixture.directory("other")}, true)

		assert.True(t, admitted, "the walk finds the digest unchanged")
		assert.Equal(t, walks+1, fixture.walks())
		assert.Zero(t, fixture.fingerprinter.Stats().ClosureRechecks)
	})

	t.Run("a closure directory the walk never read forces a walk", func(t *testing.T) {
		t.Parallel()
		fixture, key := trusted(t)
		walks := fixture.walks()

		admitted := fixture.fingerprinter.admitReplaceClosure(t.Context(), fixture.config, key, []string{filepath.Join(fixture.library, "absent")}, true)

		assert.True(t, admitted)
		assert.Equal(t, walks+1, fixture.walks())
		assert.Zero(t, fixture.fingerprinter.Stats().ClosureRechecks)
	})

	t.Run("a closure reaching a package changed while unwatched is refused", func(t *testing.T) {
		t.Parallel()
		fixture, key := trusted(t)
		fixture.touch(t, "other", "b.go")

		admitted := fixture.fingerprinter.admitReplaceClosure(t.Context(), fixture.config, key, []string{fixture.directory("other")}, true)

		assert.False(t, admitted)
		assert.NotEqual(t, key.Fingerprint, fixture.key(t), "the refused key is recomputed")
	})

	t.Run("an unrecorded closure is admitted after a walk and the key is never trusted again", func(t *testing.T) {
		t.Parallel()
		fixture, key := trusted(t)
		walks := fixture.walks()

		admitted := fixture.fingerprinter.admitReplaceClosure(t.Context(), fixture.config, key, nil, false)
		fixture.key(t)
		fixture.key(t)

		assert.True(t, admitted)
		assert.Equal(t, walks+3, fixture.walks())
	})

	t.Run("a key the memo no longer holds is refused", func(t *testing.T) {
		t.Parallel()
		fixture, key := trusted(t)
		key.Fingerprint = "stale"

		assert.False(t, fixture.fingerprinter.admitReplaceClosure(t.Context(), fixture.config, key, nil, true))
	})

	t.Run("without change versions everything is admitted", func(t *testing.T) {
		t.Parallel()
		fixture := newClosureFixture(t, nil)
		key, err := fixture.fingerprinter.UniverseKey(t.Context(), fixture.config)
		require.NoError(t, err)

		assert.True(t, fixture.fingerprinter.admitReplaceClosure(t.Context(), fixture.config, key, nil, false))
	})
}

func TestReplaceClosureOf(t *testing.T) {
	t.Parallel()
	replaced := &packages.Module{Path: "example.org/lib", Dir: "/lib", Replace: &packages.Module{Path: "../lib", Dir: "/lib"}}
	versioned := &packages.Module{Path: "example.org/fork", Replace: &packages.Module{Path: "example.org/other", Version: "v1.0.0", Dir: "/cache/other"}}
	main := &packages.Module{Path: "example.org/site", Main: true, Dir: "/site"}

	internal := &packages.Package{PkgPath: "example.org/lib/internal/deep", Module: replaced, Imports: map[string]*packages.Package{}}
	public := &packages.Package{PkgPath: "example.org/lib/api", Module: replaced, GoFiles: []string{"/lib/api/api.go"}, Imports: map[string]*packages.Package{"example.org/lib/internal/deep": internal}}
	internal.Imports["example.org/lib/api"] = public
	fork := &packages.Package{PkgPath: "example.org/fork/x", Module: versioned, GoFiles: []string{"/cache/other/x/x.go"}, Imports: map[string]*packages.Package{"example.org/lib/api": public}}
	root := &packages.Package{PkgPath: "example.org/site/pages", Module: main, GoFiles: []string{"/site/pages/p.go"}, Imports: map[string]*packages.Package{"example.org/fork/x": fork, "fmt": {PkgPath: "fmt"}}}

	assert.Equal(t, []string{"/lib/api", "/lib/internal/deep"}, replaceClosureOf([]*packages.Package{root}))
}

func TestReplaceClosuresReadsDoNotAddRoots(t *testing.T) {
	t.Parallel()
	closures := newReplaceClosures()

	_, _, trustable := closures.snapshot("/module")
	assert.True(t, trustable)
	_, trusted := closures.generationOf("/module", "fingerprint")
	assert.True(t, trusted)
	assert.True(t, closures.coveredAt("/module", nil, 0))
	assert.False(t, closures.coveredAt("/module", []string{"/lib"}, 0))
	_, _, trustable = closures.partitionAt("/module", 0, 0)
	assert.True(t, trustable)

	assert.Empty(t, closures.roots)
}

func TestReplaceClosuresDistrustsRootsBeyondTheRootBound(t *testing.T) {
	t.Parallel()
	closures := newReplaceClosures()
	for index := range maxReplaceClosureRoots {
		closures.record(fmt.Sprintf("/module%d", index), []string{"/lib"})
	}

	closures.record("/beyond", []string{"/lib"})
	closures.distrust("/beyond", "fingerprint")

	assert.Len(t, closures.roots, maxReplaceClosureRoots)
	_, _, trustable := closures.snapshot("/beyond")
	assert.False(t, trustable)
	_, trusted := closures.generationOf("/beyond", "fingerprint")
	assert.False(t, trusted)
}

func TestReplaceClosuresStopsGrowingOnceOverflowed(t *testing.T) {
	t.Parallel()
	closures := newReplaceClosures()
	directories := make([]string, 0, maxReplaceClosureDirectories+1)
	for index := range maxReplaceClosureDirectories + 1 {
		directories = append(directories, fmt.Sprintf("/lib/p%04d", index))
	}

	closures.record("/module", directories)
	closures.record("/module", []string{"/later"})
	closures.distrust("/module", "fingerprint")

	state := closures.roots["/module"]
	require.NotNil(t, state)
	assert.True(t, state.overflow)
	assert.Empty(t, state.added)
	assert.Empty(t, state.untrusted)
	assert.False(t, closures.coveredAt("/module", nil, 0))
}

func TestReplaceClosuresOverflowsPastTheUntrustedBound(t *testing.T) {
	t.Parallel()
	closures := newReplaceClosures()
	for index := range maxUntrustedFingerprints {
		closures.distrust("/module", fmt.Sprintf("fingerprint%d", index))
	}
	_, _, trustable := closures.snapshot("/module")
	require.True(t, trustable)

	closures.distrust("/module", "one more")

	_, _, trustable = closures.snapshot("/module")
	assert.False(t, trustable)
	assert.Empty(t, closures.roots["/module"].untrusted)
}
