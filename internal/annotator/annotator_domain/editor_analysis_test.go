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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func editorOriginResult(annotated ...string) *annotator_dto.ProjectAnnotationResult {
	graph := &annotator_dto.ComponentGraph{
		Components: map[string]*annotator_dto.ParsedComponent{
			"index_hash": {SourcePath: "/p/pages/index.pk", PikoImports: []annotator_dto.PikoImport{{Path: "mod/partials/card.pk"}}},
			"card_hash":  {SourcePath: "/p/partials/card.pk"},
			"other_hash": {SourcePath: "/p/pages/other.pk"},
		},
		PathToHashedName: map[string]string{"/p/pages/index.pk": "index_hash", "/p/partials/card.pk": "card_hash", "/p/pages/other.pk": "other_hash"},
		HashedNameToPath: map[string]string{"index_hash": "/p/pages/index.pk", "card_hash": "/p/partials/card.pk", "other_hash": "/p/pages/other.pk"},
	}
	results := make(map[string]*annotator_dto.AnnotationResult, len(annotated))
	for _, hashedName := range annotated {
		results[hashedName] = &annotator_dto.AnnotationResult{}
	}
	return &annotator_dto.ProjectAnnotationResult{
		ComponentResults: results,
		VirtualModule:    &annotator_dto.VirtualModule{Graph: graph},
		AllDiagnostics:   []*ast_domain.Diagnostic{{Message: "bad", SourcePath: "/p/pages/index.pk"}},
	}
}

func TestAssembleEditorAnalysis_NilResult(t *testing.T) {
	assert.Nil(t, AssembleEditorAnalysis(nil, EditorAnalysisScope{}))
}

func TestAssembleEditorAnalysis_FullCarriesEveryAnnotatedComponent(t *testing.T) {
	result := editorOriginResult("index_hash", "card_hash", "other_hash")

	analysis := AssembleEditorAnalysis(result, EditorAnalysisScope{ModuleRoot: "/p", Generation: 4})

	require.NotNil(t, analysis)
	assert.False(t, analysis.IsDelta)
	assert.Nil(t, analysis.DiagnosticPaths)
	assert.Equal(t, uint64(4), analysis.Generation)
	assert.Len(t, analysis.Components, 3)
	component := analysis.Component("/p/pages/index.pk")
	require.NotNil(t, component)
	assert.Equal(t, "index_hash", component.HashedName)
	assert.Same(t, result.ComponentResults["index_hash"], component.Annotation)
	assert.Equal(t, []string{"pages/index.pk"}, analysis.ReverseDeps["partials/card.pk"])
	assert.Len(t, analysis.Diagnostics.For("/p/pages/index.pk"), 1)
	assert.Same(t, result.VirtualModule, analysis.VirtualModule)
}

func TestAssembleEditorAnalysis_DeltaNamesTheRederivedPaths(t *testing.T) {
	analysis := AssembleEditorAnalysis(editorOriginResult("index_hash"), EditorAnalysisScope{ModuleRoot: "/p", IsDelta: true})

	require.NotNil(t, analysis)
	assert.True(t, analysis.IsDelta)
	assert.Len(t, analysis.Components, 1, "a delta carries only the re-annotated components")
	assert.Equal(t, map[string]bool{"/p/pages/index.pk": true, "/p/partials/card.pk": true}, analysis.DiagnosticPaths,
		"a delta re-derives its entries and the partials they inline")
}

func TestAssembleEditorAnalysis_WithoutGraphHasNoComponents(t *testing.T) {
	analysis := AssembleEditorAnalysis(&annotator_dto.ProjectAnnotationResult{
		ComponentResults: map[string]*annotator_dto.AnnotationResult{"index_hash": {}},
	}, EditorAnalysisScope{IsDelta: true})

	require.NotNil(t, analysis)
	assert.Empty(t, analysis.Components)
	assert.Empty(t, analysis.DiagnosticPaths)
	assert.Nil(t, analysis.ReverseDeps)
}

func TestAnnotatorDTOEditorAnalysisComponentIsNilSafe(t *testing.T) {
	var analysis *annotator_dto.EditorAnalysis

	assert.Nil(t, analysis.Component("/p/pages/index.pk"))
}

func TestRederivedDiagnosticPaths_FollowsTransitiveImportsThroughCycles(t *testing.T) {
	graph := &annotator_dto.ComponentGraph{
		Components: map[string]*annotator_dto.ParsedComponent{
			"page_hash":   {SourcePath: "/p/pages/page.pk"},
			"outer_hash":  {SourcePath: "/p/partials/outer.pk"},
			"inner_hash":  {SourcePath: "/p/partials/inner.pk"},
			"loose_hash":  {SourcePath: "/p/partials/loose.pk"},
			"parent_hash": {SourcePath: "/p/pages/parent.pk"},
		},
		HashedNameToPath: map[string]string{"page_hash": "/p/pages/page.pk"},
	}
	reverseDeps := map[string][]string{
		"partials/outer.pk": {"pages/page.pk", "partials/inner.pk"},
		"partials/inner.pk": {"partials/outer.pk"},
		"pages/page.pk":     {"pages/parent.pk"},
	}
	result := &annotator_dto.ProjectAnnotationResult{
		ComponentResults: map[string]*annotator_dto.AnnotationResult{"page_hash": {}},
	}

	paths := rederivedDiagnosticPaths(result, graph, reverseDeps, "/p")

	assert.Equal(t, map[string]bool{
		"/p/pages/page.pk":     true,
		"/p/partials/outer.pk": true,
		"/p/partials/inner.pk": true,
	}, paths)
}

func TestModuleRelativePath(t *testing.T) {
	testCases := []struct {
		name       string
		moduleRoot string
		sourcePath string
		want       string
	}{
		{name: "a path inside the root is made relative", moduleRoot: "/p", sourcePath: "/p/pages/index.pk", want: "pages/index.pk"},
		{name: "a path outside the root keeps its slashed form", moduleRoot: "/p", sourcePath: "/q/pages/index.pk", want: "/q/pages/index.pk"},
		{name: "a sibling with a shared prefix is outside the root", moduleRoot: "/p", sourcePath: "/pp/index.pk", want: "/pp/index.pk"},
		{name: "the root itself is the current directory", moduleRoot: "/p", sourcePath: "/p", want: "."},
		{name: "a relative path against an absolute root keeps its slashed form", moduleRoot: "/p", sourcePath: "pages/index.pk", want: "pages/index.pk"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, moduleRelativePath(testCase.moduleRoot, testCase.sourcePath))
		})
	}
}
