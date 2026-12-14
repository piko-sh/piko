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

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestRepository(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	runGit := func(arguments ...string) {
		t.Helper()
		command := exec.CommandContext(t.Context(), "git", append([]string{"-C", root}, arguments...)...)
		command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		output, err := command.CombinedOutput()
		require.NoError(t, err, string(output))
	}
	runGit("init", "--quiet")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "_shared"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "_shared", "point.pwk"), []byte("shared"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes.txt"), []byte("notes"), 0o600))
	runGit("add", ".")
	runGit("-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--quiet", "-m", "initial")
	return root
}

func TestGitSourceReadsTheBaseRevision(t *testing.T) {
	t.Parallel()

	root := newTestRepository(t)
	source := newGitSource(root, "HEAD")

	content, err := source.ReadFile(t.Context(), "_shared/point.pwk", 1024)
	require.NoError(t, err)
	assert.Equal(t, "shared", string(content))

	_, err = source.ReadFile(t.Context(), "_shared/point.pwk", 2)
	require.ErrorIs(t, err, errOutputTooLarge)

	_, err = source.ReadFile(t.Context(), "missing.pwk", 1024)
	require.Error(t, err)

	names, err := source.ListSchemaFiles(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"_shared/point.pwk"}, names)

	_, err = newGitSource(filepath.Join(root, "missing"), "HEAD").ListSchemaFiles(t.Context())
	require.Error(t, err)
}

func TestGitSourceRejectsUnsafeArgumentsBeforeRunningGit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	_, err := newGitSource("relative", "HEAD").ListSchemaFiles(t.Context())
	require.ErrorIs(t, err, errInvalidRoot)

	_, err = newGitSource(root, "--output=/dev/null").ListSchemaFiles(t.Context())
	require.ErrorIs(t, err, errInvalidRevision)

	_, err = newGitSource(root, "").ReadFile(t.Context(), "_shared/point.pwk", 1024)
	require.ErrorIs(t, err, errInvalidRevision)

	_, err = newGitSource(root, "HEAD").ReadFile(t.Context(), "../escape.pwk", 1024)
	require.ErrorIs(t, err, errInvalidPath)
}
