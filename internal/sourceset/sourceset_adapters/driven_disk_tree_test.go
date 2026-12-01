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

package sourceset_adapters

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/safedisk"
)

func newSandboxedTree(t *testing.T, baseDir string) *DiskTree {
	t.Helper()
	return NewDiskTree(baseDir, func() (safedisk.Sandbox, error) {
		return safedisk.NewSandbox(baseDir, safedisk.ModeReadOnly)
	})
}

func TestDiskTree_WalksInLexicalOrderWithSlashPaths(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	for _, relPath := range []string{"pages/b.pk", "pages/a.pk", "pages/nested/c.pk"} {
		absPath := filepath.Join(baseDir, filepath.FromSlash(relPath))
		require.NoError(t, os.MkdirAll(filepath.Dir(absPath), 0o755))
		require.NoError(t, os.WriteFile(absPath, nil, 0o600))
	}

	var walked []string
	err := newSandboxedTree(t, baseDir).WalkDir("pages", func(relPath string, entry fs.DirEntry, walkErr error) error {
		require.NoError(t, walkErr)
		if !entry.IsDir() {
			walked = append(walked, relPath)
		}
		return nil
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"pages/a.pk", "pages/b.pk", "pages/nested/c.pk"}, walked)
}

func TestDiskTree_StatsThroughTheSandbox(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(baseDir, "pages"), 0o755))
	tree := newSandboxedTree(t, baseDir)

	info, err := tree.Stat("pages")
	require.NoError(t, err)
	assert.True(t, info.IsDir())
	_, err = tree.Stat("../outside")
	assert.Error(t, err, "the sandbox refuses paths outside the project")
}

func TestDiskTree_WithoutASandboxReadsNothing(t *testing.T) {
	t.Parallel()

	tree := NewDiskTree(t.TempDir(), nil)

	_, statErr := tree.Stat("pages")
	walkErr := tree.WalkDir("pages", func(string, fs.DirEntry, error) error { return nil })

	require.ErrorIs(t, statErr, errNoSourceSandbox)
	require.ErrorIs(t, walkErr, errNoSourceSandbox)
}
