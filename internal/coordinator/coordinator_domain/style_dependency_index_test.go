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

package coordinator_domain

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

func styleResult(imports map[string][]string) *annotator_dto.ProjectAnnotationResult {
	result := &annotator_dto.ProjectAnnotationResult{
		ComponentResults: make(map[string]*annotator_dto.AnnotationResult, len(imports)),
		VirtualModule:    &annotator_dto.VirtualModule{ComponentsByHash: make(map[string]*annotator_dto.VirtualComponent, len(imports))},
	}
	for component, stylesheets := range imports {
		result.ComponentResults[component] = &annotator_dto.AnnotationResult{ImportedStylePaths: stylesheets}
		result.VirtualModule.ComponentsByHash[component] = &annotator_dto.VirtualComponent{
			Source: &annotator_dto.ParsedComponent{SourcePath: component},
		}
	}
	return result
}

func TestStyleDependencyIndex_RecordUnionAndImporters(t *testing.T) {
	t.Parallel()
	index := newStyleDependencyIndex()

	index.Record("/proj", styleResult(map[string][]string{
		"/proj/pages/a.pk": {"/proj/shared.css", "/proj/a.css"},
		"/proj/pages/b.pk": {"/proj/shared.css"},
		"/proj/pages/c.pk": nil,
	}), true)

	assert.Equal(t, []string{"/proj/a.css", "/proj/shared.css"}, index.Union("/proj"))
	assert.Equal(t, []string{"/proj/pages/a.pk", "/proj/pages/b.pk"}, index.importersOf("/proj", "/proj/shared.css"))
	assert.Nil(t, index.importersOf("/proj", "/proj/unused.css"))
}

func TestStyleDependencyIndex_FullBuildReplacesTargetedBuildMerges(t *testing.T) {
	t.Parallel()
	index := newStyleDependencyIndex()
	index.Record("/proj", styleResult(map[string][]string{
		"/proj/pages/a.pk": {"/proj/a.css"},
		"/proj/pages/b.pk": {"/proj/b.css"},
	}), true)

	index.Record("/proj", styleResult(map[string][]string{"/proj/pages/a.pk": {"/proj/a2.css"}}), false)
	assert.Equal(t, []string{"/proj/a2.css", "/proj/b.css"}, index.Union("/proj"), "a targeted build updates only its components")

	index.Record("/proj", styleResult(map[string][]string{"/proj/pages/a.pk": {"/proj/a2.css"}}), true)
	assert.Equal(t, []string{"/proj/a2.css"}, index.Union("/proj"), "a full build without page b forgets its stylesheet")
}

func TestStyleDependencyIndex_ForgetDropsAComponent(t *testing.T) {
	t.Parallel()
	index := newStyleDependencyIndex()
	index.Record("/proj", styleResult(map[string][]string{"/proj/pages/a.pk": {"/proj/a.css"}}), true)

	index.forget("/proj", "/proj/pages/a.pk")

	assert.Nil(t, index.Union("/proj"))
}

func TestStyleDependencyIndex_ModulesStayApart(t *testing.T) {
	t.Parallel()
	index := newStyleDependencyIndex()

	index.Record("/one", styleResult(map[string][]string{"/one/pages/a.pk": {"/one/a.css"}}), true)
	index.Record("/two", styleResult(map[string][]string{"/two/pages/b.pk": {"/two/b.css"}}), true)

	assert.Equal(t, []string{"/one/a.css"}, index.Union("/one"), "one module's stylesheets never enter another's key")
	assert.Equal(t, []string{"/two/b.css"}, index.Union("/two"))
}

func TestIncludeKnownStyleDependencies(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	existing := filepath.Join(tempDir, "theme.css")
	require.NoError(t, os.WriteFile(existing, []byte(".a{}"), 0o600))
	missing := filepath.Join(tempDir, "gone.css")
	alreadyTracked := filepath.Join(tempDir, "tracked.css")

	s := &coordinatorService{
		resolver:          &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return tempDir }},
		styleDependencies: newStyleDependencyIndex(),
	}
	s.styleDependencies.Record(tempDir, styleResult(map[string][]string{
		filepath.Join(tempDir, "pages", "a.pk"): {existing, missing, alreadyTracked},
	}), true)
	s.styleDependencies.Record("/other", styleResult(map[string][]string{"/other/pages/b.pk": {"/other/b.css"}}), true)

	allSourceFiles := map[string]struct{}{alreadyTracked: {}}
	s.includeKnownStyleDependencies(t.Context(), tempDir, allSourceFiles)

	_, hasExisting := allSourceFiles[existing]
	_, hasMissing := allSourceFiles[missing]
	assert.True(t, hasExisting, "an existing stylesheet should be added to the hashable set")
	assert.False(t, hasMissing, "a deleted stylesheet should be skipped")
	assert.Len(t, allSourceFiles, 2, "another module's stylesheets are not hashed")
}

func TestStyleDependencies_ForgetARemovedPage(t *testing.T) {
	s := &coordinatorService{styleDependencies: newStyleDependencyIndex()}
	s.styleDependencies.Record("/proj", styleResult(map[string][]string{
		"/proj/pages/removed.pk": {"/proj/removed.css"},
		"/proj/pages/kept.pk":    {"/proj/kept.css"},
	}), true)
	s.styleDependencies.Record("/proj", styleResult(map[string][]string{
		"/proj/pages/kept.pk": {"/proj/kept.css"},
	}), true)

	assert.Equal(t, []string{"/proj/kept.css"}, s.styleDependencies.Union("/proj"),
		"a full build without the removed page must drop its stylesheet from the hash input")
}
