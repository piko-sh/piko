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

package service_project_test

import (
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
)

func TestEditorScopes_EveryNodeOfAnEditorAnnotationHasAScope(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping annotator service project integration tests in short mode")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	require.NoError(t, err)

	testCases := []struct {
		name            string
		sourceDirectory string
	}{
		{name: "a multi-page project", sourceDirectory: filepath.Join("testdata", "01_multi_page_simple", "src")},
		{name: "the editor stress fixture", sourceDirectory: filepath.Join(repoRoot, "tests", "integration", "lsp", "testdata", "stress_project", "src")},
		{name: "the editor gopls bridge fixture", sourceDirectory: filepath.Join(repoRoot, "tests", "integration", "lsp", "testdata", "gopls_bridge_project", "src")},
		{name: "slots, loops and nested partials", sourceDirectory: buildRetentionFixtureWithCopies(t, 0)},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			sourceDirectory, err := filepath.Abs(testCase.sourceDirectory)
			require.NoError(t, err)
			results := annotateForTheEditor(t, sourceDirectory)
			require.NotEmpty(t, results)

			for _, hashedName := range slices.Sorted(maps.Keys(results)) {
				component := results[hashedName]
				if component.AnnotatedAST == nil {
					continue
				}
				require.NotNil(t, component.EditorScopes, hashedName)
				var scoped int
				for node, scope := range annotator_domain.EditorScopesOf(component) {
					scoped++
					single, ok := annotator_domain.EditorScopeOf(component, node)
					require.True(t, ok, "%s <%s>", hashedName, node.TagName)
					assert.Equal(t, scope.CurrentGoFullPackagePath, single.CurrentGoFullPackagePath, "%s <%s>", hashedName, node.TagName)
					assert.Equal(t, scope.Symbols.AllSymbolNames(), single.Symbols.AllSymbolNames(), "%s <%s>", hashedName, node.TagName)
				}
				var nodes int
				for range component.AnnotatedAST.Nodes() {
					nodes++
				}
				assert.Equal(t, nodes, scoped, "%s: every node's context has a recorded frame", hashedName)
			}
		})
	}
}

func annotateForTheEditor(t *testing.T, sourceDirectory string) map[string]*annotator_dto.AnnotationResult {
	t.Helper()
	service, resolver := newRetentionTestService(t, sourceDirectory)
	entryPoints := discoverAllEntryPoints(t, sourceDirectory, resolver.GetModuleName())
	results := make(map[string]*annotator_dto.AnnotationResult)
	result, _, err := service.AnnotateProject(t.Context(), entryPoints,
		annotator_domain.WithFaultTolerance(), annotator_domain.WithEditorScopes())
	if result != nil {
		maps.Copy(results, result.ComponentResults)
		return results
	}
	t.Logf("the project does not annotate as a whole, annotating each entry point: %v", err)
	for _, entryPoint := range entryPoints {
		single, _, singleErr := service.AnnotateProject(t.Context(), []annotator_dto.EntryPoint{entryPoint},
			annotator_domain.WithFaultTolerance(), annotator_domain.WithEditorScopes())
		if singleErr == nil && single != nil {
			maps.Copy(results, single.ComponentResults)
		}
	}
	return results
}

func discoverAllEntryPoints(t *testing.T, sourceDirectory, moduleName string) []annotator_dto.EntryPoint {
	t.Helper()
	var entryPoints []annotator_dto.EntryPoint
	require.NoError(t, filepath.WalkDir(sourceDirectory, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path != sourceDirectory && (retentionSkippedDirectories[entry.Name()] || strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".pk") {
			return nil
		}
		relative, err := filepath.Rel(sourceDirectory, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		entryPoints = append(entryPoints, annotator_dto.EntryPoint{
			Path:   moduleName + "/" + relative,
			IsPage: strings.HasPrefix(relative, "pages/") || relative == "main.pk",
		})
		return nil
	}))
	return entryPoints
}
