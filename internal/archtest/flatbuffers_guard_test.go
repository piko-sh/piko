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
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"
)

const (
	flatbuffersModule = "github.com/google/flatbuffers"
	flatcCommand      = "flatc"
)

var (
	flatbuffersTransitiveProviders = []string{
		"github.com/apache/arrow-go/v18",
		"github.com/duckdb/duckdb-go/v2",
		"pipit.sh/pipit",
	}
)

func TestNoFlatBuffersRemain(t *testing.T) {
	t.Parallel()

	repositoryRoot := mustFindModuleRoot(t)
	files := listRepositoryFiles(t, repositoryRoot)
	require.NotEmpty(t, files, "git listed no files under %s", repositoryRoot)

	fileSet := token.NewFileSet()
	for _, relativePath := range files {
		absolutePath := filepath.Join(repositoryRoot, filepath.FromSlash(relativePath))
		switch {
		case strings.HasSuffix(relativePath, ".fbs"):
			assert.Failf(t, "FlatBuffers schema found",
				"%s is a FlatBuffers schema; use a Periwinkle (.pwk) schema instead", relativePath)
		case strings.HasSuffix(relativePath, ".go"):
			assertGoFileDoesNotImportFlatBuffers(t, fileSet, relativePath, absolutePath)
		case relativePath == "go.mod" || strings.HasSuffix(relativePath, "/go.mod"):
			assertModuleDoesNotRequireFlatBuffers(t, relativePath, absolutePath)
		case relativePath == "go.sum" || strings.HasSuffix(relativePath, "/go.sum") ||
			relativePath == "go.work.sum" || strings.HasSuffix(relativePath, "/go.work.sum"):
			assertChecksumsNeedAProvider(t, relativePath, absolutePath)
		case isBuildScript(relativePath):
			assertScriptDoesNotRunFlatc(t, relativePath, absolutePath)
		}
	}
}

func listRepositoryFiles(t *testing.T, repositoryRoot string) []string {
	t.Helper()

	return listTrackedFiles(t, repositoryRoot,
		"*.go", "*go.mod", "*go.sum", "*go.work.sum", "*.fbs", "*Makefile", "*.mk", "*.sh", "*.bash")
}

func assertGoFileDoesNotImportFlatBuffers(t *testing.T, fileSet *token.FileSet, relativePath, absolutePath string) {
	t.Helper()

	parsed, err := parser.ParseFile(fileSet, absolutePath, nil, parser.ImportsOnly)
	if err != nil {
		content, readErr := os.ReadFile(absolutePath)
		require.NoError(t, readErr, "reading %s", relativePath)
		assert.NotContains(t, string(content), flatbuffersModule,
			"%s does not parse as Go, so its imports cannot be read, and it mentions %s", relativePath, flatbuffersModule)
		return
	}
	for _, importSpec := range parsed.Imports {
		importPath, unquoteErr := strconv.Unquote(importSpec.Path.Value)
		if unquoteErr != nil {
			assert.Failf(t, "unreadable import path", "%s has import %s: %v", relativePath, importSpec.Path.Value, unquoteErr)
			continue
		}
		if importPath == flatbuffersModule || strings.HasPrefix(importPath, flatbuffersModule+"/") {
			assert.Failf(t, "FlatBuffers import found", "%s imports %s", relativePath, importPath)
		}
	}
}

func assertModuleDoesNotRequireFlatBuffers(t *testing.T, relativePath, absolutePath string) {
	t.Helper()

	content, err := os.ReadFile(absolutePath)
	require.NoError(t, err, "reading %s", relativePath)

	parsed, err := modfile.ParseLax(absolutePath, content, nil)
	if err != nil {
		assert.NotContains(t, string(content), flatbuffersModule,
			"%s does not parse as a go.mod, so its requirements cannot be read, and it mentions %s", relativePath, flatbuffersModule)
		return
	}

	requiresProvider := requiresTransitiveProvider(parsed)
	for _, requirement := range parsed.Require {
		if requirement.Mod.Path != flatbuffersModule {
			continue
		}
		if requirement.Indirect && requiresProvider {
			continue
		}
		assert.Failf(t, "FlatBuffers requirement found",
			"%s requires %s %s; drop it with hack/go/drop-dependency.sh %s",
			relativePath, flatbuffersModule, requirement.Mod.Version, flatbuffersModule)
	}
}

func requiresTransitiveProvider(parsed *modfile.File) bool {
	return slices.ContainsFunc(parsed.Require, func(requirement *modfile.Require) bool {
		return slices.Contains(flatbuffersTransitiveProviders, requirement.Mod.Path)
	})
}

func assertChecksumsNeedAProvider(t *testing.T, relativePath, absolutePath string) {
	t.Helper()

	content, err := os.ReadFile(absolutePath)
	require.NoError(t, err, "reading %s", relativePath)
	if !bytes.Contains(content, []byte(flatbuffersModule+" ")) {
		return
	}
	if strings.HasSuffix(relativePath, "go.work.sum") {
		assert.Failf(t, "FlatBuffers checksum found",
			"%s lists %s; regenerate workspace checksums after removing FlatBuffers",
			relativePath, flatbuffersModule)
		return
	}
	modulePath := filepath.Join(filepath.Dir(absolutePath), "go.mod")
	moduleContent, err := os.ReadFile(modulePath)
	if err == nil {
		parsed, parseErr := modfile.ParseLax(modulePath, moduleContent, nil)
		if parseErr == nil && requiresTransitiveProvider(parsed) {
			return
		}
	}
	assert.Failf(t, "FlatBuffers checksum found",
		"%s lists %s, but its go.mod requires none of %v; run go mod tidy in that module",
		relativePath, flatbuffersModule, flatbuffersTransitiveProviders)
}

func isBuildScript(relativePath string) bool {
	base := filepath.Base(relativePath)
	return base == "Makefile" || strings.HasSuffix(base, ".mk") ||
		strings.HasSuffix(base, ".sh") || strings.HasSuffix(base, ".bash")
}

func assertScriptDoesNotRunFlatc(t *testing.T, relativePath, absolutePath string) {
	t.Helper()

	content, err := os.ReadFile(absolutePath)
	require.NoError(t, err, "reading %s", relativePath)
	for lineIndex, line := range strings.Split(string(content), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		for _, word := range strings.FieldsFunc(trimmed, isCommandSeparator) {
			if word == flatcCommand {
				assert.Failf(t, "flatc invocation found",
					"%s:%d runs %s; schemas are generated with hack/generate/periwinkle.sh now", relativePath, lineIndex+1, flatcCommand)
			}
		}
	}
}

func isCommandSeparator(r rune) bool {
	switch r {
	case ' ', '\t', ';', '|', '&', '(', ')', '`', '$', '{', '}', '"', '\'', '=', '/':
		return true
	default:
		return false
	}
}
