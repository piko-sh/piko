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

package importguard

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	files["go.mod"] = "module piko.sh/piko\r\n\r\ngo 1.27\r\n"
	for relPath, content := range files {
		absPath := filepath.Join(root, filepath.FromSlash(relPath))
		require.NoError(t, os.MkdirAll(filepath.Dir(absPath), 0o755))
		require.NoError(t, os.WriteFile(absPath, []byte(content), 0o600))
	}
	return root
}

func TestFindForbiddenImports_ReportsTheChain(t *testing.T) {
	t.Parallel()

	root := writeModule(t, map[string]string{
		"first/first.go":   "package first\n\nimport _ \"piko.sh/piko/second\"\n",
		"second/second.go": "package second\n\nimport _ \"forbidden.example/thing\"\n",
	})

	violations, err := findForbiddenImports(root, []string{"piko.sh/piko/first"}, "forbidden.example")

	require.NoError(t, err)
	require.Len(t, violations, 1)
	assert.Equal(t, "forbidden.example/thing", violations[0].imported)
	assert.Equal(t, []string{"piko.sh/piko/first", "piko.sh/piko/second"}, violations[0].chain)
}

func TestFindForbiddenImports_SeesImportsBehindBuildTags(t *testing.T) {
	t.Parallel()

	root := writeModule(t, map[string]string{
		"guarded/guarded.go":      "package guarded\n",
		"guarded/guarded_safe.go": "//go:build safe\n\npackage guarded\n\nimport _ \"forbidden.example/safe\"\n",
		"guarded/guarded_js.go":   "package guarded\n\nimport _ \"forbidden.example/wasm\"\n",
	})

	violations, err := findForbiddenImports(root, []string{"piko.sh/piko/guarded"}, "forbidden.example")

	require.NoError(t, err)
	imported := make([]string, 0, len(violations))
	for _, found := range violations {
		imported = append(imported, found.imported)
	}
	assert.ElementsMatch(t, []string{"forbidden.example/safe", "forbidden.example/wasm"}, imported)
}

func TestFindForbiddenImports_IgnoresTestFiles(t *testing.T) {
	t.Parallel()

	root := writeModule(t, map[string]string{
		"clean/clean.go":      "package clean\n",
		"clean/clean_test.go": "package clean\n\nimport _ \"forbidden.example/test\"\n",
	})

	violations, err := findForbiddenImports(root, []string{"piko.sh/piko/clean"}, "forbidden.example")

	require.NoError(t, err)
	assert.Empty(t, violations)
}

func TestFindModuleRoot_ReadsTheModuleDirective(t *testing.T) {
	t.Parallel()

	root := writeModule(t, map[string]string{"deep/nested/file.go": "package nested\n"})

	found, err := findModuleRoot(filepath.Join(root, "deep", "nested"))
	require.NoError(t, err, "a go.mod with CRLF line endings still names the module")
	assert.Equal(t, root, found)

	_, err = findModuleRoot(t.TempDir())
	assert.ErrorIs(t, err, errNoProjectModule)
}
