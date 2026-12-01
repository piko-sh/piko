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

package quickpackages

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
	"piko.sh/piko/wdk/clock"
)

func TestSessionReloadRecordsTheBytesItReparsed(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(t.TempDir(), "a")
	original := "package a\n\nvar X = 1\n"
	listed := listedPackage(t, directory, "example.com/m/a", map[string]string{"a.go": original})
	session := seedFromListing(t, &packages.Config{}, listed)
	path := filepath.Join(directory, "a.go")

	compared := "package a\n\nvar X = 2\n"
	parsed := "package a\n\nvar X = 3\n"
	var reads atomic.Int32
	session.readFile = func(name string) ([]byte, error) {
		if name != path {
			return os.ReadFile(name)
		}
		if reads.Add(1) == 2 {
			return []byte(parsed), nil
		}
		return []byte(compared), nil
	}
	session.statFile = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }

	_, first, err := session.Reload(t.Context(), ReloadRequest{Overlay: nil, Universe: "universe", Load: LoadOptions{}})
	require.NoError(t, err)
	assert.Equal(t, []string{"example.com/m/a"}, first.Rechecked)
	assert.Equal(t, xxhash.Sum64String(parsed), first.Stats.SourceHashes[path])

	_, second, err := session.Reload(t.Context(), ReloadRequest{Overlay: nil, Universe: "universe", Load: LoadOptions{}})
	require.NoError(t, err)
	assert.Equal(t, []string{"example.com/m/a"}, second.Rechecked, "the session holds the parsed bytes, so the compared ones are a change")
}

func TestSessionReloadTreatsARootFileJoiningOrLeavingTheOverlayAsAnEdit(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(t.TempDir(), "a")
	original := "package a\n\nvar X = 1\n"
	listed := listedPackage(t, directory, "example.com/m/a", map[string]string{"a.go": original})
	session := seedFromListing(t, &packages.Config{}, listed)
	path := filepath.Join(directory, "a.go")

	_, opened, err := session.Reload(t.Context(), ReloadRequest{Overlay: map[string][]byte{path: []byte(original)}, Universe: "universe", Load: LoadOptions{}})
	require.NoError(t, err, "opening a root file in the editor is no change")
	assert.Empty(t, opened.Rechecked)

	_, typed, err := session.Reload(t.Context(), ReloadRequest{Overlay: map[string][]byte{path: []byte("package a\n\nvar X = 2\n")}, Universe: "universe", Load: LoadOptions{}})
	require.NoError(t, err)
	assert.Equal(t, []string{"example.com/m/a"}, typed.Rechecked)

	_, closed, err := session.Reload(t.Context(), ReloadRequest{Overlay: nil, Universe: "universe", Load: LoadOptions{}})
	require.NoError(t, err, "closing an unsaved buffer reverts to the file on disk")
	assert.Equal(t, []string{"example.com/m/a"}, closed.Rechecked)
	assert.Equal(t, xxhash.Sum64String(original), closed.Stats.SourceHashes[path])
}

func TestSessionReloadGoesStaleWhenAFileOutsideTheRootsLeavesTheOverlay(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	listed := listedPackage(t, filepath.Join(root, "a"), "example.com/m/a", map[string]string{"a.go": "package a\n"})
	extra := filepath.Join(root, "notes.go")
	session := seedFromListing(t, &packages.Config{Overlay: map[string][]byte{extra: []byte("package notes\n")}}, listed)

	_, _, err := session.Reload(t.Context(), ReloadRequest{Overlay: nil, Universe: "universe", Load: LoadOptions{}})
	require.ErrorIs(t, err, ErrSessionStale)
	assert.ErrorContains(t, err, reasonOverlaySetChanged)
}

func TestSessionReloadMarksTheSessionStaleWhenACheckPanics(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(t.TempDir(), "a")
	listed := listedPackage(t, directory, "example.com/m/a", map[string]string{"a.go": "package a\n\nvar X = 1\n"})
	session := seedFromListing(t, &packages.Config{}, listed)
	path := filepath.Join(directory, "a.go")
	panicking := SlotAcquirer(func(context.Context) (func(), error) { panic("slot table corrupted") })

	_, _, err := session.Reload(t.Context(), ReloadRequest{
		Overlay:  map[string][]byte{path: []byte("package a\n\nvar X = 2\n")},
		Universe: "universe",
		Load:     LoadOptions{AcquireTypeCheckSlot: panicking, RecordDefinitionsOnly: false},
	})
	require.ErrorIs(t, err, ErrSessionStale)
	assert.ErrorContains(t, err, reasonCheckPanicked)
}

func TestSessionReloadComparesOnlyTheFilesTheCallerNames(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(t.TempDir(), "a")
	listed := listedPackage(t, directory, "example.com/m/a", map[string]string{"a.go": "package a\n\nvar X = 1\n", "b.go": "package a\n"})
	session := seedFromListing(t, &packages.Config{}, listed)
	edited := filepath.Join(directory, "a.go")
	require.NoError(t, os.WriteFile(edited, []byte("package a\n\nvar X = \"edited\"\n"), 0o600))

	_, result, err := session.Reload(t.Context(), ReloadRequest{Universe: "universe", DiskChanges: &DiskChanges{Paths: []string{filepath.Join(directory, "b.go")}}})
	require.NoError(t, err)
	assert.Empty(t, result.Rechecked, "a file the caller does not name is not read")

	_, result, err = session.Reload(t.Context(), ReloadRequest{Universe: "universe", DiskChanges: &DiskChanges{Paths: []string{edited + string(filepath.Separator) + "."}}})
	require.NoError(t, err)
	assert.Equal(t, []string{"example.com/m/a"}, result.Rechecked)
}

func TestSessionReloadComparesEveryFileOncePerFullScanInterval(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(t.TempDir(), "a")
	listed := listedPackage(t, directory, "example.com/m/a", map[string]string{"a.go": "package a\n\nvar X = 1\n"})
	session := seedFromListing(t, &packages.Config{}, listed)
	mockClock := clock.NewMockClock(time.Now())
	session.clock = mockClock
	session.lastFullScan = mockClock.Now()
	require.NoError(t, os.WriteFile(filepath.Join(directory, "a.go"), []byte("package a\n\nvar X = 2\n"), 0o600))
	unchanged := ReloadRequest{Universe: "universe", DiskChanges: &DiskChanges{Paths: nil}}

	_, result, err := session.Reload(t.Context(), unchanged)
	require.NoError(t, err)
	assert.Empty(t, result.Rechecked)

	mockClock.Advance(defaultFullScanInterval)
	_, result, err = session.Reload(t.Context(), unchanged)
	require.NoError(t, err)
	assert.Equal(t, []string{"example.com/m/a"}, result.Rechecked, "a change the caller missed is seen by the next full comparison")
	assert.Equal(t, mockClock.Now(), session.lastFullScan)
}

func TestSessionReloadWithAChangeSetStillComparesTheOverlay(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(t.TempDir(), "a")
	listed := listedPackage(t, directory, "example.com/m/a", map[string]string{"a.go": "package a\n\nvar X = 1\n"})
	session := seedFromListing(t, &packages.Config{}, listed)
	overlay := map[string][]byte{filepath.Join(directory, "a.go"): []byte("package a\n\nvar X = 2\n")}

	_, result, err := session.Reload(t.Context(), ReloadRequest{Overlay: overlay, Universe: "universe", DiskChanges: &DiskChanges{Paths: nil}})
	require.NoError(t, err)
	assert.Equal(t, []string{"example.com/m/a"}, result.Rechecked)

	_, result, err = session.Reload(t.Context(), ReloadRequest{Overlay: nil, Universe: "universe", DiskChanges: &DiskChanges{Paths: nil}})
	require.NoError(t, err)
	assert.Equal(t, []string{"example.com/m/a"}, result.Rechecked, "a file leaving the overlay is read from disk")
}

func TestSessionRootDirectoriesListsTheRootPackageDirectories(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	first := listedPackage(t, filepath.Join(base, "a"), "example.com/m/a", map[string]string{"a.go": "package a\n"})
	second := listedPackage(t, filepath.Join(base, "b"), "example.com/m/b", map[string]string{"b.go": "package b\n"})
	session := seedFromListing(t, &packages.Config{}, second, first)

	assert.Equal(t, []string{filepath.Join(base, "a"), filepath.Join(base, "b")}, session.RootDirectories())
}
