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

package annotator_domain

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/sourceset/sourceset_adapters"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
)

func TestDiscoverGoSourcePaths(t *testing.T) {
	t.Parallel()

	writeFile := func(t *testing.T, path string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte("package p\n"), 0o600))
	}

	testCases := []struct {
		name     string
		openTree func(baseDir string) sourceset_domain.SourceTreePort
		symlink  bool
		want     []string
		wantErr  error
	}{
		{
			name:     "an unwired tree is an error",
			openTree: nil,
			wantErr:  errGoSourceTreeUnwired,
		},
		{
			name:     "the project's Go sources are listed in lexical order",
			openTree: sourceset_adapters.NewReadOnlyDiskTree,
			want:     []string{"main.go", "pkg/b.go"},
		},
		{
			name:     "a symlink out of the project is not followed",
			openTree: sourceset_adapters.NewReadOnlyDiskTree,
			symlink:  true,
			want:     []string{"main.go", "pkg/b.go"},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			baseDir := t.TempDir()
			writeFile(t, filepath.Join(baseDir, "main.go"))
			writeFile(t, filepath.Join(baseDir, "pkg", "b.go"))
			if testCase.symlink {
				outside := t.TempDir()
				writeFile(t, filepath.Join(outside, "secret.go"))
				require.NoError(t, os.Symlink(outside, filepath.Join(baseDir, "linked")))
			}

			paths, err := discoverGoSourcePaths(testCase.openTree, baseDir)

			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
				return
			}
			require.NoError(t, err)
			want := make([]string, len(testCase.want))
			for index, relativePath := range testCase.want {
				want[index] = filepath.Join(baseDir, filepath.FromSlash(relativePath))
			}
			assert.Equal(t, want, paths)
		})
	}
}
