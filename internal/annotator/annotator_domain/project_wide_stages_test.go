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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func projectWideTestResult(diagnostics ...*ast_domain.Diagnostic) *annotator_dto.ProjectAnnotationResult {
	return &annotator_dto.ProjectAnnotationResult{
		ComponentResults: map[string]*annotator_dto.AnnotationResult{
			"page_a": {
				AnnotatedAST: &ast_domain.TemplateAST{},
				AssetDependencies: []*annotator_dto.StaticAssetDependency{
					{SourcePath: "img/hero.jpg", AssetType: "img", TransformationParams: map[string]string{}},
				},
			},
		},
		AllDiagnostics: diagnostics,
		VirtualModule: &annotator_dto.VirtualModule{ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
			"page_a": streamTestComponent("page_a", "/project/pages/a.pk"),
		}},
	}
}

func TestCompleteProjectResult_AggregatesAssetsAndDeduplicates(t *testing.T) {
	t.Parallel()

	service := NewAnnotatorService(&AnnotatorServiceConfig{})
	warning := &ast_domain.Diagnostic{Severity: ast_domain.Warning, Message: "unused", SourcePath: "/project/pages/a.pk"}
	duplicate := &ast_domain.Diagnostic{Severity: ast_domain.Warning, Message: "unused", SourcePath: "/project/pages/a.pk"}
	result := projectWideTestResult(warning, duplicate)

	require.NoError(t, service.CompleteProjectResult(t.Context(), result, false))

	assert.Equal(t, []*ast_domain.Diagnostic{warning}, result.AllDiagnostics)
	require.Len(t, result.FinalAssetManifest, 1)
	assert.Equal(t, "img/hero.jpg", result.FinalAssetManifest[0].SourcePath)
}

func TestCompleteProjectResult_DecidesTheErrorByFaultTolerance(t *testing.T) {
	t.Parallel()

	service := NewAnnotatorService(&AnnotatorServiceConfig{})
	failure := &ast_domain.Diagnostic{Severity: ast_domain.Error, Message: "bad", SourcePath: "/project/pages/a.pk"}

	err := service.CompleteProjectResult(t.Context(), projectWideTestResult(failure), false)
	_, isSemantic := errors.AsType[*annotator_dto.SemanticError](err)
	assert.True(t, isSemantic)

	assert.NoError(t, service.CompleteProjectResult(t.Context(), projectWideTestResult(failure), true))
	assert.NoError(t, service.CompleteProjectResult(t.Context(), nil, false))
}

func TestCompleteProjectResult_LeavesComponentASTsUnchanged(t *testing.T) {
	t.Parallel()

	ownSrcset := []ast_domain.ResponsiveVariantMetadata{{Density: "x2", Width: 200}}
	image := &ast_domain.TemplateNode{
		TagName:  "piko:img",
		NodeType: ast_domain.NodeElement,
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "src", Value: "img/hero.jpg"},
		},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{Srcset: ownSrcset},
	}
	result := projectWideTestResult()
	result.ComponentResults["page_a"].AnnotatedAST.RootNodes = []*ast_domain.TemplateNode{image}
	result.ComponentResults["page_a"].AssetDependencies = append(result.ComponentResults["page_a"].AssetDependencies,
		&annotator_dto.StaticAssetDependency{
			SourcePath: "img/hero.jpg", AssetType: "img",
			TransformationParams: map[string]string{"width": "900", transformKeyDensity: "x3"},
		})

	require.NoError(t, NewAnnotatorService(&AnnotatorServiceConfig{}).CompleteProjectResult(t.Context(), result, false))

	assert.Equal(t, ownSrcset, image.GoAnnotations.Srcset)
}
