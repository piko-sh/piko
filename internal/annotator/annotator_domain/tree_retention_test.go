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
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

func retentionComponent(sourcePath string, isPage bool) *annotator_dto.VirtualComponent {
	return &annotator_dto.VirtualComponent{
		Source:     &annotator_dto.ParsedComponent{SourcePath: sourcePath},
		HashedName: "hashed",
		IsPage:     isPage,
	}
}

func retentionResult(sourcePath string) *annotator_dto.AnnotationResult {
	tree := &ast_domain.TemplateAST{
		SourcePath: new(sourcePath),
		RootNodes: []*ast_domain.TemplateNode{{
			TagName:    "button",
			Attributes: []ast_domain.HTMLAttribute{{Name: "p-modal:selector", Value: "[modal=quote]", Location: ast_domain.Location{Line: 2, Column: 9}}},
		}, {
			TagName:    "pp-modal",
			Attributes: []ast_domain.HTMLAttribute{{Name: "modal", Value: "confirm"}},
		}},
	}
	return &annotator_dto.AnnotationResult{
		AnnotatedAST:      tree,
		EditorScopes:      annotator_dto.NewEditorScopeFrames(annotator_dto.EditorScopeFrameKey{}, &annotator_dto.EditorScope{}),
		StyleBlock:        ".a{}",
		AssetRefs:         []pagecontract_dto.AssetRef{{Path: "a.png"}},
		CustomTags:        []string{"pp-modal"},
		AssetDependencies: []*annotator_dto.StaticAssetDependency{{SourcePath: "a.png", AssetType: "img"}},
		UsesCaptcha:       true,
	}
}

func TestReleasedTreeResult_KeepsFactsAndLeavesTheOriginal(t *testing.T) {
	original := retentionResult("/app/home.pk")
	recordTreeFacts(original, retentionComponent("/app/home.pk", true))
	tree := original.AnnotatedAST

	released := releasedTreeResult(original)

	require.True(t, released.TreeReleased)
	require.Nil(t, released.AnnotatedAST)
	require.Nil(t, released.EditorScopes)
	assert.Equal(t, original.StyleBlock, released.StyleBlock)
	assert.Equal(t, original.AssetRefs, released.AssetRefs)
	assert.Equal(t, original.CustomTags, released.CustomTags)
	assert.Equal(t, original.AssetDependencies, released.AssetDependencies)
	assert.True(t, released.UsesCaptcha)
	assert.Same(t, original.ModalFacts, released.ModalFacts)

	assert.Same(t, tree, original.AnnotatedAST, "the sinks' result is never changed")
	assert.NotNil(t, original.EditorScopes)
	assert.False(t, original.TreeReleased)
}

func TestRecordTreeFacts(t *testing.T) {
	srcsetImage := &ast_domain.TemplateNode{
		TagName:       "img",
		Attributes:    []ast_domain.HTMLAttribute{{Name: "src", Value: "/assets/hero.png"}},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{Srcset: []ast_domain.ResponsiveVariantMetadata{{VariantKey: "w320"}, {VariantKey: "w640"}, {VariantKey: "w320"}}},
	}
	testCases := []struct {
		name           string
		result         *annotator_dto.AnnotationResult
		component      *annotator_dto.VirtualComponent
		wantModalFacts *annotator_dto.PageModalFacts
		wantSrcset     map[string][]string
	}{
		{
			name:      "a page records its modal facts",
			result:    retentionResult("/app/home.pk"),
			component: retentionComponent("/app/home.pk", true),
			wantModalFacts: &annotator_dto.PageModalFacts{
				Modals:    []string{"confirm"},
				Selectors: []annotator_dto.ModalSelectorUse{{SourcePath: "/app/home.pk", Value: "[modal=quote]", Location: ast_domain.Location{Line: 2, Column: 9}}},
			},
		},
		{
			name:      "a partial records no modal facts",
			result:    retentionResult("/app/partials/card.pk"),
			component: retentionComponent("/app/partials/card.pk", false),
		},
		{
			name: "srcset variants are recorded once per image",
			result: &annotator_dto.AnnotationResult{AnnotatedAST: &ast_domain.TemplateAST{
				SourcePath: new("/app/partials/hero.pk"),
				RootNodes:  []*ast_domain.TemplateNode{srcsetImage},
			}},
			component:  retentionComponent("/app/partials/hero.pk", false),
			wantSrcset: map[string][]string{"/assets/hero.png": {"w320", "w640"}},
		},
		{
			name:      "a result without a tree records nothing",
			result:    &annotator_dto.AnnotationResult{},
			component: retentionComponent("/app/home.pk", true),
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			recordTreeFacts(testCase.result, testCase.component)

			assert.Equal(t, testCase.wantModalFacts, testCase.result.ModalFacts)
			assert.Equal(t, testCase.wantSrcset, testCase.result.SrcsetVariants)
			assert.Equal(t, testCase.wantSrcset, testCase.result.SrcsetVariantReferences())
		})
	}
	recordTreeFacts(nil, retentionComponent("/app/home.pk", true))
}

func TestReleaseUnretainedTree(t *testing.T) {
	keepHome := annotator_dto.TreeRetention{Keep: func(sourcePath string) bool { return sourcePath == "/app/home.pk" }}
	testCases := []struct {
		name         string
		options      *annotationOptions
		component    *annotator_dto.VirtualComponent
		result       *annotator_dto.AnnotationResult
		wantReleased bool
	}{
		{name: "nil options keep the tree", options: nil, component: retentionComponent("/app/other.pk", true), result: retentionResult("/app/other.pk")},
		{name: "the zero retention keeps every tree", options: &annotationOptions{}, component: retentionComponent("/app/other.pk", true), result: retentionResult("/app/other.pk")},
		{name: "a kept path keeps its tree", options: &annotationOptions{treeRetention: keepHome}, component: retentionComponent("/app/home.pk", true), result: retentionResult("/app/home.pk")},
		{name: "another path is released", options: &annotationOptions{treeRetention: keepHome}, component: retentionComponent("/app/other.pk", true), result: retentionResult("/app/other.pk"), wantReleased: true},
		{name: "a result without a tree is kept as it is", options: &annotationOptions{treeRetention: keepHome}, component: retentionComponent("/app/other.pk", true), result: &annotator_dto.AnnotationResult{}},
		{name: "a tree of another source path is kept as it is", options: &annotationOptions{treeRetention: keepHome}, component: retentionComponent("/app/other.pk", true), result: retentionResult("/app/elsewhere.pk")},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			jobResult := &annotationJobResult{result: testCase.result, sourcePath: testCase.component.Source.SourcePath}

			testCase.options.releaseUnretainedTree(testCase.component, jobResult)

			if testCase.wantReleased {
				require.NotSame(t, testCase.result, jobResult.result)
				require.True(t, jobResult.result.TreeReleased)
				return
			}
			require.Same(t, testCase.result, jobResult.result)
		})
	}
}

func TestReleaseUnretainedTree_NilInputs(t *testing.T) {
	options := &annotationOptions{treeRetention: annotator_dto.TreeRetention{Keep: func(string) bool { return false }}}
	options.releaseUnretainedTree(nil, &annotationJobResult{})
	options.releaseUnretainedTree(retentionComponent("/a.pk", true), nil)
	options.releaseUnretainedTree(retentionComponent("/a.pk", true), &annotationJobResult{})
	options.releaseUnretainedTree(&annotator_dto.VirtualComponent{}, &annotationJobResult{result: retentionResult("/a.pk")})
}

func TestMainComponentOf_ReleasedResultIsMatchedBySourcePath(t *testing.T) {
	component := retentionComponent("/app/home.pk", true)
	virtualModule := &annotator_dto.VirtualModule{
		Graph:            &annotator_dto.ComponentGraph{PathToHashedName: map[string]string{"/app/home.pk": "hashed"}},
		ComponentsByHash: map[string]*annotator_dto.VirtualComponent{"hashed": component},
	}
	full := retentionResult("/app/home.pk")
	full.VirtualModule = virtualModule
	released := releasedTreeResult(full)

	found, err := mainComponentOf(&annotationJobResult{result: released, sourcePath: "/app/home.pk"})
	require.NoError(t, err)
	require.Same(t, component, found)

	_, err = mainComponentOf(&annotationJobResult{result: released, sourcePath: "/app/missing.pk"})
	require.Error(t, err)

	orphan := *released
	orphan.VirtualModule = nil
	_, err = mainComponentOf(&annotationJobResult{result: &orphan, sourcePath: "/app/home.pk"})
	require.Error(t, err)
}

func TestCheckUnresolvedReferences_ReleasedTreesReportTheSame(t *testing.T) {
	table := referenceTestComponent{name: "table", partialName: "table", template: `<button p-modal:selector="[modal=quote]">Edit</button>`}
	projects := map[string][]referenceTestComponent{
		"suggestion": {
			{name: "home", isPage: true, template: `<button p-modal:selector="[modal=qoute]"></button><pp-modal modal="quote"></pp-modal>`},
		},
		"partial selector across pages": {
			table,
			{name: "quotes", isPage: true, template: `<pp-modal modal="quote"></pp-modal>`, includes: []string{"table"}},
			{name: "jobs", isPage: true, template: `<main></main>`, includes: []string{"table"}},
			{name: "admin", isPage: true, template: `<main></main>`, includes: []string{"table"}},
		},
		"bound modal on the page": {
			{name: "home", isPage: true, template: `<button p-modal:selector="[modal=quote]"></button><pp-modal :modal="state.Name"></pp-modal>`, script: "pk.refs.missing.focus();"},
		},
		"refs and selectors": {
			{name: "home", isPage: true, template: `<h1 p-ref="title"><button p-modal:selector="[modal=nope]"></button></h1>`, script: "pk.refs.titel.focus();"},
		},
	}
	for name, components := range projects {
		t.Run(name, func(t *testing.T) {
			virtualModule, results := buildReferenceTestModule(t, components)
			withTrees := checkUnresolvedReferences(t.Context(), virtualModule, virtualModule.ComponentsByHash, results, "")

			released := make(map[string]*annotator_dto.AnnotationResult, len(results))
			for hashedName, result := range results {
				released[hashedName] = releasedTreeResult(result)
				require.Nil(t, released[hashedName].AnnotatedAST)
			}
			withFacts := checkUnresolvedReferences(t.Context(), virtualModule, virtualModule.ComponentsByHash, released, "")

			require.NotEmpty(t, withTrees)
			require.Equal(t, diagnosticSummaries(withTrees), diagnosticSummaries(withFacts))
		})
	}
}

func diagnosticSummaries(diagnostics []*ast_domain.Diagnostic) []string {
	summaries := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		summaries = append(summaries, fmt.Sprintf("%s|%s|%s|%s|%d:%d", diagnostic.SourcePath, diagnostic.Code, diagnostic.Message,
			diagnostic.Expression, diagnostic.Location.Line, diagnostic.Location.Column))
	}
	return summaries
}

func TestAssembleEditorAnalysis_LeavesOutReleasedTrees(t *testing.T) {
	result := editorOriginResult("index_hash", "card_hash", "other_hash")
	result.ComponentResults["other_hash"] = &annotator_dto.AnnotationResult{TreeReleased: true}

	analysis := AssembleEditorAnalysis(result, EditorAnalysisScope{ModuleRoot: "/p", Generation: 1})

	require.Len(t, analysis.Components, 2)
	assert.Nil(t, analysis.Component("/p/pages/other.pk"))
	assert.Equal(t, 2, analysis.ModuleComponentCount(), "without components by hash the analysis counts its own")
	result.VirtualModule.ComponentsByHash = map[string]*annotator_dto.VirtualComponent{"index_hash": {}, "card_hash": {}, "other_hash": {}}
	assert.Equal(t, 3, AssembleEditorAnalysis(result, EditorAnalysisScope{ModuleRoot: "/p"}).ModuleComponentCount(), "released components still count")

	delta := AssembleEditorAnalysis(result, EditorAnalysisScope{ModuleRoot: "/p", Generation: 2, IsDelta: true})
	assert.True(t, delta.DiagnosticPaths["/p/pages/other.pk"], "a released component's diagnostics are still re-derived")
}

func TestReleasedTreeResult_KeepsTheIdentity(t *testing.T) {
	original := retentionResult("/app/home.pk")
	original.Identity = nextAnnotationIdentity()

	released := releasedTreeResult(original)

	assert.Equal(t, original.Identity, released.Identity, "the released copy is the same annotation")
}

func TestNextAnnotationIdentity_IsNeverZeroOrRepeated(t *testing.T) {
	first := nextAnnotationIdentity()
	second := nextAnnotationIdentity()

	assert.NotZero(t, first)
	assert.NotEqual(t, first, second)
}
