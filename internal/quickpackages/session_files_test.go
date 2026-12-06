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
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/wdk/clock"
)

func TestDiskAccessIdentifySkipsTheReadWhileATrustedStatIsUnchanged(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	modTime := now.Add(-time.Hour)
	reads := 0
	content := []byte("package a\n")
	disk := diskAccess{
		readFile: func(string) ([]byte, error) {
			reads++
			return content, nil
		},
		statFile: func(string) (os.FileInfo, error) {
			return fakeFileInfo{modTime: modTime, size: int64(len(content))}, nil
		},
		clock: clock.NewMockClock(now),
	}

	first, err := disk.identify("a.go", fileIdentity{})
	require.NoError(t, err)
	assert.True(t, first.trustStat)
	second, err := disk.identify("a.go", first)
	require.NoError(t, err)

	assert.Equal(t, 1, reads)
	assert.Equal(t, first, second)

	modTime = now.Add(-time.Minute)
	content = []byte("package a\n\nvar X = 1\n")
	third, err := disk.identify("a.go", first)
	require.NoError(t, err)
	assert.Equal(t, 2, reads)
	assert.Equal(t, xxhash.Sum64(content), third.hash)
}

func TestDiskAccessIdentifyReportsAnUnreadableFile(t *testing.T) {
	t.Parallel()

	disk := diskAccess{
		readFile: func(string) ([]byte, error) { return nil, errors.New("gone") },
		statFile: func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		clock:    clock.RealClock(),
	}
	_, err := disk.identify("a.go", fileIdentity{})
	require.Error(t, err)
}

func TestListedDirectoryFilesKeepsWhatTheGoCommandConsiders(t *testing.T) {
	t.Parallel()

	listed := &goListPkg{
		GoFiles:        []string{"b.go", "a.go"},
		CgoFiles:       []string{"c.go"},
		IgnoredGoFiles: []string{"ignored.go", "ignored_test.go", "_scratch.go", "a.go"},
	}
	assert.Equal(t, []string{"a.go", "b.go", "c.go", "ignored.go"}, listedDirectoryFiles(listed))
}

func TestListedOnDiskDropsFilesOnlyTheOverlayHolds(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(string(filepath.Separator), "module", "a")
	overlay := map[string][]byte{
		filepath.Join(directory, "virtual.go"): []byte("package a\n"),
		filepath.Join(directory, "a.go"):       []byte("package a\n"),
	}
	listed := []string{"a.go", "b.go", "virtual.go"}

	assert.Equal(t, []string{"a.go", "b.go"}, listedOnDisk(directory, listed, overlay, []string{"a.go", "b.go"}))
}

func TestSessionFilesHashesCoverTheOverlayAndDisk(t *testing.T) {
	t.Parallel()

	files := sessionFiles{
		overlay:      map[string]uint64{"virtual.go": 1},
		disk:         map[string]fileIdentity{"a.go": {modTime: time.Time{}, size: 0, hash: 2, trustStat: false}},
		owner:        nil,
		directories:  nil,
		packageNames: nil,
	}
	assert.Equal(t, map[string]uint64{"virtual.go": 1, "a.go": 2}, files.hashes())
	hash, known := files.previousHash("a.go")
	assert.True(t, known)
	assert.Equal(t, uint64(2), hash)
	_, known = files.previousHash("missing.go")
	assert.False(t, known)
}

func TestSessionReloadsPastTestFilesInTheOverlay(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	testFile := func(root string) string { return filepath.Join(root, "p", "p_test.go") }
	testCases := []struct {
		name   string
		edit   func(root string, overlay map[string][]byte) map[string][]byte
		stale  bool
		reason string
	}{
		{
			name: "new test file",
			edit: func(root string, overlay map[string][]byte) map[string][]byte {
				return editedOverlay(overlay, testFile(root), "package p\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) {}\n")
			},
		},
		{
			name: "new external test file",
			edit: func(root string, overlay map[string][]byte) map[string][]byte {
				return editedOverlay(overlay, testFile(root), "package p_test\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) {}\n")
			},
		},
		{
			name: "test file that does not parse",
			edit: func(root string, overlay map[string][]byte) map[string][]byte {
				return editedOverlay(overlay, testFile(root), "packag p\n")
			},
			stale:  true,
			reason: reasonOverlaySetChanged,
		},
		{
			name: "test file of another package",
			edit: func(root string, overlay map[string][]byte) map[string][]byte {
				return editedOverlay(overlay, testFile(root), "package other\n")
			},
			stale:  true,
			reason: reasonOverlaySetChanged,
		},
		{
			name: "test file outside the root packages",
			edit: func(root string, overlay map[string][]byte) map[string][]byte {
				return editedOverlay(overlay, filepath.Join(root, "elsewhere", "e_test.go"), "package elsewhere\n")
			},
			stale:  true,
			reason: reasonOverlaySetChanged,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			root := writeModule(t, diamondFiles())
			overlay := moduleOverlay(t, root)
			session, _, _ := seedSession(t, root, overlay, SessionOptions{})

			edited := testCase.edit(root, overlay)
			roots, result, err := session.Reload(t.Context(), ReloadRequest{Overlay: edited, Universe: "universe"})
			if testCase.stale {
				require.ErrorIs(t, err, ErrSessionStale)
				assert.ErrorContains(t, err, testCase.reason)
				return
			}
			require.NoError(t, err)
			assert.Empty(t, result.Rechecked)
			assert.Equal(t, describeRoots(freshLoad(t, root, edited)), describeRoots(roots))

			_, result = reload(t, session, overlay)
			assert.Empty(t, result.Rechecked, "a test file leaving the overlay needs no re-check")
		})
	}
}
