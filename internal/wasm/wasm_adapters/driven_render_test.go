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

package wasm_adapters

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/render/render_adapters"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/internal/wasm/wasm_data"
	"piko.sh/piko/internal/wasm/wasm_domain"
	"piko.sh/piko/internal/wasm/wasm_dto"
)

type captureHeadlessRenderer struct {
	err         error
	html        string
	lastOptions wasm_domain.HeadlessRenderOptions
}

func (c *captureHeadlessRenderer) RenderASTToString(_ context.Context, options wasm_domain.HeadlessRenderOptions) (string, error) {
	c.lastOptions = options
	return c.html, c.err
}

func TestRenderAdapter_RenderFromAST_OmitsDocumentWrapper(t *testing.T) {
	t.Parallel()

	capture := &captureHeadlessRenderer{html: "<p>x</p>"}
	adapter := NewRenderAdapter(WithHeadlessRenderer(capture))

	response, err := adapter.RenderFromAST(t.Context(), &wasm_dto.RenderFromASTRequest{
		AST:      &ast_domain.TemplateAST{},
		Metadata: &templater_dto.InternalMetadata{},
		CSS:      "p { color: red; }",
	})
	require.NoError(t, err)
	require.True(t, response.Success)
	assert.False(t, capture.lastOptions.IncludeDocumentWrapper,
		"dynamic-render contract requires the body-only option")
	assert.Equal(t, "p { color: red; }", capture.lastOptions.Styling,
		"CSS must reach the headless renderer for AST-aware styling logic")
	assert.Equal(t, "<p>x</p>", response.HTML)
	assert.Equal(t, "p { color: red; }", response.CSS, "response CSS echoes the request")
}

func TestRenderAdapter_RenderFromAST_NilASTReturnsBlankHTML(t *testing.T) {
	t.Parallel()

	adapter := NewRenderAdapter()

	response, err := adapter.RenderFromAST(t.Context(), &wasm_dto.RenderFromASTRequest{
		AST: nil, CSS: "x",
	})
	require.NoError(t, err)
	assert.True(t, response.Success)
	assert.Empty(t, response.HTML)
	assert.Equal(t, "x", response.CSS)
}

func TestRenderAdapter_RenderFromAST_NoRendererConfigured(t *testing.T) {
	t.Parallel()

	adapter := NewRenderAdapter()
	response, err := adapter.RenderFromAST(t.Context(), &wasm_dto.RenderFromASTRequest{
		AST: &ast_domain.TemplateAST{},
	})
	require.NoError(t, err)
	assert.False(t, response.Success)
	assert.Contains(t, response.Error, "headless renderer not configured")
}

func previewedAnnotation(template *ast_domain.TemplateAST, component *annotator_dto.VirtualComponent) *annotator_dto.AnnotationResult {
	sourcePath := "/app/" + component.HashedName + ".pk"
	template.SourcePath = &sourcePath
	result := &annotator_dto.AnnotationResult{AnnotatedAST: template}
	result.VirtualModule = &annotator_dto.VirtualModule{
		ComponentsByHash: map[string]*annotator_dto.VirtualComponent{component.HashedName: component},
		Graph:            &annotator_dto.ComponentGraph{PathToHashedName: map[string]string{sourcePath: component.HashedName}},
	}
	return result
}

func TestRenderAdapter_RenderToHTML_RendersTheStageTemplate(t *testing.T) {
	t.Parallel()

	paragraph := &ast_domain.TemplateNode{
		NodeType:   ast_domain.NodeElement,
		TagName:    "p",
		Attributes: []ast_domain.HTMLAttribute{{Name: "title", Value: `say "hi" & <wave>`}},
		Children: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeText, TextContent: "<b>bold</b> & more"},
		},
	}
	paragraph.SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{Type: ast_domain.DirectiveRef, RawExpression: "intro"})
	source := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{paragraph}}
	component := &annotator_dto.VirtualComponent{HashedName: "partials_card_1a2b3c4d", PartialName: "card"}
	capture := &captureHeadlessRenderer{html: "<p></p>"}
	adapter := NewRenderAdapter(WithHeadlessRenderer(capture))

	html, failure := adapter.renderToHTML(t.Context(), previewedAnnotation(source, component), "")
	require.Nil(t, failure)
	assert.Equal(t, "<p></p>", html)

	rendered := capture.lastOptions.Template
	require.NotNil(t, rendered)
	require.Len(t, rendered.RootNodes, 1)
	assert.Equal(t, []ast_domain.HTMLAttribute{
		{Name: "p-ref", Value: "intro"},
		{Name: "title", Value: "say &quot;hi&quot; &amp; &lt;wave&gt;"},
		{Name: "partial", Value: "partials_card_1a2b3c4d"},
		{Name: "partial_name", Value: "card"},
	}, attributeNamesAndValues(rendered.RootNodes[0].Attributes))
	assert.Nil(t, rendered.RootNodes[0].GetDirective(ast_domain.DirectiveRef), "the renderer must not write the ref a second time")
	assert.Equal(t, "&lt;b&gt;bold&lt;/b&gt; &amp; more", rendered.RootNodes[0].Children[0].TextContent)

	assert.NotSame(t, source, rendered)
	assert.Equal(t, []ast_domain.HTMLAttribute{{Name: "title", Value: `say "hi" & <wave>`}}, source.RootNodes[0].Attributes)
	assert.NotNil(t, source.RootNodes[0].GetDirective(ast_domain.DirectiveRef))
	assert.Equal(t, "<b>bold</b> & more", source.RootNodes[0].Children[0].TextContent)
}

func TestRenderAdapter_RenderToHTML_WithoutAVirtualModuleIsAnError(t *testing.T) {
	t.Parallel()

	sourcePath := "/app/page.pk"
	capture := &captureHeadlessRenderer{html: "<p></p>"}
	adapter := NewRenderAdapter(WithHeadlessRenderer(capture))

	html, failure := adapter.renderToHTML(t.Context(), &annotator_dto.AnnotationResult{
		AnnotatedAST: &ast_domain.TemplateAST{SourcePath: &sourcePath},
	}, "")

	assert.Empty(t, html)
	require.NotNil(t, failure)
	assert.Contains(t, failure.Error, "finding the previewed component")
	assert.Nil(t, capture.lastOptions.Template, "nothing is rendered")
}

func TestRenderAdapter_Render_PreviewWritesProductionStaticAttributesOnce(t *testing.T) {
	t.Parallel()

	adapter := NewRenderAdapter(
		WithRendererStdlibDataGetter(wasm_data.GetStdlibTypeData),
		WithHeadlessRenderer(render_adapters.NewHeadlessRendererAdapter(render_domain.NewRenderOrchestrator(nil, nil, nil, nil))),
	)
	response, err := adapter.Render(t.Context(), &wasm_dto.RenderFromSourcesRequest{
		Sources: map[string]string{"pages/home.pk": `<template><div class="a&amp;b" p-key="'k'">` +
			`<input p-ref="email" title="x &lt; y"/><p :class="'x'" class="s">T &amp; U</p></div></template>`},
		ModuleName: "example.test/app",
	})

	require.NoError(t, err)
	require.True(t, response.Success, response.Error)
	assert.Contains(t, response.HTML, `<div partial="pages_home_dab9c3dd" p-key="k" class="a&amp;b">`+
		`<input partial="pages_home_dab9c3dd" p-key="k:0" p-ref="email" title="x &lt; y" />`+
		`<p partial="pages_home_dab9c3dd" p-key="k:1" class="s">T &amp; U</p></div>`)
}

func TestRenderAdapter_Render_PreviewKeepsTheStaticPartOfAFoldableClassOrStyle(t *testing.T) {
	t.Parallel()

	adapter := NewRenderAdapter(
		WithRendererStdlibDataGetter(wasm_data.GetStdlibTypeData),
		WithHeadlessRenderer(render_adapters.NewHeadlessRendererAdapter(render_domain.NewRenderOrchestrator(nil, nil, nil, nil))),
	)
	response, err := adapter.Render(t.Context(), &wasm_dto.RenderFromSourcesRequest{
		Sources: map[string]string{"pages/home.pk": `<template><p class="card" p-class="{active: true}" ` +
			`style="margin: 0" p-style="{color: 'red'}">T</p></template>`},
		ModuleName: "example.test/app",
	})

	require.NoError(t, err)
	require.True(t, response.Success, response.Error)
	assert.Contains(t, response.HTML, `class="card"`, "the preview runs no fold row and keeps the static class")
	assert.Contains(t, response.HTML, `style="margin: 0"`, "the preview runs no fold row and keeps the static style")
	assert.NotContains(t, response.HTML, "classParts")
	assert.NotContains(t, response.HTML, "styleDeclarations")
}

func attributeNamesAndValues(attributes []ast_domain.HTMLAttribute) []ast_domain.HTMLAttribute {
	pairs := make([]ast_domain.HTMLAttribute, 0, len(attributes))
	for _, attribute := range attributes {
		pairs = append(pairs, ast_domain.HTMLAttribute{Name: attribute.Name, Value: attribute.Value})
	}
	return pairs
}

func TestRenderAdapterBuildMetadata(t *testing.T) {
	t.Parallel()
	adapter := NewRenderAdapter()

	empty := adapter.buildMetadata(nil)
	require.NotNil(t, empty)
	assert.Empty(t, empty.AssetRefs)

	metadata := adapter.buildMetadata(&annotator_dto.AnnotationResult{
		AssetRefs:  []pagecontract_dto.AssetRef{{Kind: "img", Path: "lib/icon.svg"}},
		CustomTags: []string{"piko-card"},
	})
	require.NotNil(t, metadata)
	assert.Len(t, metadata.AssetRefs, 1)
	assert.Equal(t, []string{"piko-card"}, metadata.CustomTags)
}

func TestRenderAdapter_FindEntryPoints(t *testing.T) {
	t.Parallel()

	sources := map[string]string{
		"pages/home.pk":    "<template></template>",
		"pages/about.pk":   "<template></template>",
		"partials/card.pk": "<template></template>",
		"main.go":          "package main",
	}
	testCases := []struct {
		name           string
		preferredEntry string
		wantPaths      []string
	}{
		{
			name:           "every template is an entry point without a preference",
			preferredEntry: "",
			wantPaths:      []string{"playground/pages/home.pk", "playground/pages/about.pk", "playground/partials/card.pk"},
		},
		{
			name:           "a file name selects the matching template",
			preferredEntry: "about.pk",
			wantPaths:      []string{"playground/pages/about.pk"},
		},
		{
			name:           "a full source path selects the matching template",
			preferredEntry: "partials/card.pk",
			wantPaths:      []string{"playground/partials/card.pk"},
		},
		{
			name:           "an unknown preference selects nothing",
			preferredEntry: "missing.pk",
			wantPaths:      []string{},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			entryPoints := NewRenderAdapter().findEntryPoints(sources, "playground", testCase.preferredEntry)

			paths := make([]string, 0, len(entryPoints))
			for _, entryPoint := range entryPoints {
				paths = append(paths, entryPoint.Path)
			}
			assert.ElementsMatch(t, testCase.wantPaths, paths)
		})
	}
}

func TestNewInMemoryAnnotatorService(t *testing.T) {
	t.Parallel()

	annotator := NewInMemoryAnnotatorService(map[string]string{"pages/home.pk": "<template></template>"}, "playground", nil)

	assert.NotNil(t, annotator)
}

func TestPreviewComponentKind(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		component *annotator_dto.VirtualComponent
		want      midend_dto.ComponentKind
	}{
		{name: "nil defaults to partial", component: nil, want: midend_dto.ComponentPartial},
		{name: "partial", component: &annotator_dto.VirtualComponent{}, want: midend_dto.ComponentPartial},
		{name: "page", component: &annotator_dto.VirtualComponent{IsPage: true}, want: midend_dto.ComponentPage},
		{name: "email takes precedence over page and pdf", component: &annotator_dto.VirtualComponent{IsEmail: true, IsPdf: true, IsPage: true}, want: midend_dto.ComponentEmail},
		{name: "pdf takes precedence over page", component: &annotator_dto.VirtualComponent{IsPdf: true, IsPage: true}, want: midend_dto.ComponentPDF},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, previewComponentKind(testCase.component))
		})
	}
}
