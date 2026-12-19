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

package archtest

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func listTrackedFiles(t *testing.T, repositoryRoot string, pathspecs ...string) []string {
	t.Helper()

	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not available, so the repository file list cannot be read")
	}

	arguments := append([]string{"-C", repositoryRoot, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--"}, pathspecs...)
	output, err := exec.CommandContext(t.Context(), gitPath, arguments...).Output()
	if err != nil {
		if exitError, ok := errors.AsType[*exec.ExitError](err); ok {
			t.Skipf("git ls-files failed, so this is not a usable git checkout: %s", bytes.TrimSpace(exitError.Stderr))
		}
		require.NoError(t, err, "running git ls-files")
	}

	var files []string
	for entry := range bytes.SplitSeq(output, []byte{0}) {
		relativePath := string(entry)
		if relativePath == "" {
			continue
		}
		if !repositoryFileExists(t, repositoryRoot, relativePath) {
			continue
		}
		files = append(files, relativePath)
	}
	slices.Sort(files)
	return slices.Compact(files)
}

func repositoryFileExists(t *testing.T, repositoryRoot, relativePath string) bool {
	t.Helper()

	_, err := os.Stat(filepath.Join(repositoryRoot, filepath.FromSlash(relativePath)))
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	require.NoError(t, err, "checking %s", relativePath)
	return true
}
