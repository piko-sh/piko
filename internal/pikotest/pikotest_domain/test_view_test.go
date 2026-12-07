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

package pikotest_domain_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/pikotest/pikotest_domain"
	"piko.sh/piko/internal/pikotest/pikotest_dto"
	"piko.sh/piko/internal/templater/templater_dto"
)

func renderView(t *testing.T, nodes []*ast_domain.TemplateNode, metadata templater_dto.InternalMetadata) *pikotest_domain.TestView {
	t.Helper()

	buildAST := func(_ *templater_dto.RequestData, _ any) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, []*pikotest_dto.RuntimeDiagnostic) {
		return &ast_domain.TemplateAST{
			RootNodes: nodes,
		}, metadata, nil
	}

	tester := pikotest_domain.NewComponentTester(t, buildAST)
	request := pikotest_domain.NewRequest("GET", "/test").Build(t.Context())
	return tester.Render(request, nil)
}

func emptyMeta() templater_dto.InternalMetadata {
	return templater_dto.InternalMetadata{}
}

func TestTestView_State(t *testing.T) {

	view := renderView(t, nil, emptyMeta())
	assert.Nil(t, view.State())
}

func TestTestView_AssertState(t *testing.T) {
	view := renderView(t, nil, emptyMeta())

	var called bool
	view.AssertState(func(state any) {
		called = true
	})
	assert.True(t, called)
}

func TestTestView_Metadata(t *testing.T) {
	meta := templater_dto.InternalMetadata{
		Title:       "Test Title",
		Description: "A description",
		Language:    "en",
	}
	view := renderView(t, nil, meta)

	assert.Equal(t, "Test Title", view.Metadata().Title)
	assert.Equal(t, "A description", view.Metadata().Description)
	assert.Equal(t, "en", view.Metadata().Language)
}

func TestTestView_AST(t *testing.T) {
	h1 := makeElementNode("h1")
	view := renderView(t, []*ast_domain.TemplateNode{h1}, emptyMeta())

	ast := view.AST()
	require.NotNil(t, ast)
	require.Len(t, ast.RootNodes, 1)
	assert.Equal(t, "h1", ast.RootNodes[0].TagName)
}

func TestTestView_AssertTitle(t *testing.T) {
	tests := []struct {
		name     string
		title    string
		expected string
	}{
		{name: "matching title", title: "My Page", expected: "My Page"},
		{name: "empty title", title: "", expected: ""},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			meta := templater_dto.InternalMetadata{
				Title: testCase.title,
			}
			view := renderView(t, nil, meta)
			view.AssertTitle(testCase.expected)
		})
	}
}

func TestTestView_AssertStatusCode(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		expected int
	}{
		{name: "explicit 200", status: 200, expected: 200},
		{name: "zero means 200", status: 0, expected: 200},
		{name: "404 status", status: 404, expected: 404},
		{name: "500 status", status: 500, expected: 500},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			meta := templater_dto.InternalMetadata{
				Status: testCase.status,
			}
			view := renderView(t, nil, meta)
			view.AssertStatusCode(testCase.expected)
		})
	}
}

func TestTestView_AssertDefaultStatusCode(t *testing.T) {
	view := renderView(t, nil, emptyMeta())
	view.AssertDefaultStatusCode()
}

func TestTestView_AssertDescription(t *testing.T) {
	meta := templater_dto.InternalMetadata{
		Description: "A test page",
	}
	view := renderView(t, nil, meta)
	view.AssertDescription("A test page")
}

func TestTestView_AssertHasMetaTag(t *testing.T) {
	meta := templater_dto.InternalMetadata{
		MetaTags: []templater_dto.MetaTag{
			{Name: "author", Content: "Piko"},
			{Name: "robots", Content: "noindex"},
		},
	}
	view := renderView(t, nil, meta)
	view.AssertHasMetaTag("author", "Piko")
	view.AssertHasMetaTag("robots", "noindex")
}

func TestTestView_AssertHasOGTag(t *testing.T) {
	meta := templater_dto.InternalMetadata{
		OGTags: []templater_dto.OGTag{
			{Property: "og:title", Content: "My Page"},
			{Property: "og:type", Content: "website"},
		},
	}
	view := renderView(t, nil, meta)
	view.AssertHasOGTag("og:title", "My Page")
	view.AssertHasOGTag("og:type", "website")
}

func TestTestView_AssertClientRedirect(t *testing.T) {
	meta := templater_dto.InternalMetadata{
		ClientRedirect: "/dashboard",
	}
	view := renderView(t, nil, meta)
	view.AssertClientRedirect("/dashboard")
}

func TestTestView_AssertServerRedirect(t *testing.T) {
	meta := templater_dto.InternalMetadata{
		ServerRedirect: "/login",
	}
	view := renderView(t, nil, meta)
	view.AssertServerRedirect("/login")
}

func TestTestView_AssertLanguage(t *testing.T) {
	meta := templater_dto.InternalMetadata{
		Language: "fr",
	}
	view := renderView(t, nil, meta)
	view.AssertLanguage("fr")
}

func TestTestView_AssertCanonicalURL(t *testing.T) {
	meta := templater_dto.InternalMetadata{
		CanonicalURL: "https://example.com/page",
	}
	view := renderView(t, nil, meta)
	view.AssertCanonicalURL("https://example.com/page")
}

func TestTestView_AssertJSScriptURLs(t *testing.T) {
	meta := templater_dto.InternalMetadata{
		JSScriptMetas: []templater_dto.JSScriptMeta{
			{URL: "/js/app.js"},
			{URL: "/js/vendor.js"},
		},
	}
	view := renderView(t, nil, meta)
	view.AssertJSScriptURLs([]string{"/js/app.js", "/js/vendor.js"})
}

func TestTestView_AssertHasJSScript(t *testing.T) {
	meta := templater_dto.InternalMetadata{
		JSScriptMetas: []templater_dto.JSScriptMeta{
			{URL: "/js/app.js"},
		},
	}
	view := renderView(t, nil, meta)
	view.AssertHasJSScript()
}

func TestTestView_AssertNoJSScript(t *testing.T) {
	view := renderView(t, nil, emptyMeta())
	view.AssertNoJSScript()
}

func TestTestView_AssertJSScriptURLContains(t *testing.T) {
	meta := templater_dto.InternalMetadata{
		JSScriptMetas: []templater_dto.JSScriptMeta{
			{URL: "/js/app.abc123.js"},
		},
	}
	view := renderView(t, nil, meta)
	view.AssertJSScriptURLContains("abc123")
}

func TestTestView_QueryAST(t *testing.T) {
	h1 := makeElementWithChildren("h1", makeTextNode("Title"))
	p := makeElementWithChildren("p", makeTextNode("Body"))
	view := renderView(t, []*ast_domain.TemplateNode{h1, p}, emptyMeta())

	result := view.QueryAST("h1")
	require.Equal(t, 1, result.Len())
	result.HasText("Title")
}

func TestTestView_QueryAST_NoMatch(t *testing.T) {
	h1 := makeElementNode("h1")
	view := renderView(t, []*ast_domain.TemplateNode{h1}, emptyMeta())

	result := view.QueryAST("h2")
	assert.Equal(t, 0, result.Len())
}

func TestTestView_HTMLAndWriteTo(t *testing.T) {
	h1 := makeElementWithChildren("h1", makeTextNode("Hello Piko"))
	view := renderView(t, []*ast_domain.TemplateNode{h1}, emptyMeta())

	htmlString := view.HTMLString()
	assert.Contains(t, htmlString, "<h1>Hello Piko</h1>")
	assert.Equal(t, htmlString, string(view.HTML()))

	var buffer bytes.Buffer
	written, err := view.WriteTo(&buffer)
	require.NoError(t, err)
	assert.Equal(t, int64(len(htmlString)), written)
	assert.Equal(t, htmlString, buffer.String())
}

func TestTestView_MatchSnapshot(t *testing.T) {
	workDirectory := t.TempDir()
	t.Chdir(workDirectory)

	h1 := makeElementWithChildren("h1", makeTextNode("Snapshot Heading"))
	view := renderView(t, []*ast_domain.TemplateNode{h1}, emptyMeta())

	t.Setenv("PIKO_UPDATE_SNAPSHOTS", "1")
	view.MatchSnapshot("heading")

	snapshotPath := filepath.Join(workDirectory, "__snapshots__", ".", "heading.golden.html")
	content, err := os.ReadFile(snapshotPath)
	require.NoError(t, err)
	assert.Contains(t, string(content), "<h1>Snapshot Heading</h1>")

	t.Setenv("PIKO_UPDATE_SNAPSHOTS", "")
	t.Setenv("UPDATE_SNAPSHOTS", "")
	view.MatchSnapshot("heading")
}

func renderDirectBodyView(t *testing.T, body string) *pikotest_domain.TestView {
	t.Helper()

	buildAST := func(_ *templater_dto.RequestData, _ any) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, []*pikotest_dto.RuntimeDiagnostic) {
		tree := &ast_domain.TemplateAST{}
		tree.SetDirectBody(func(emitContext *ast_domain.DirectEmitContext) {
			emitContext.Buf = append(emitContext.Buf, body...)
		}, nil)
		return tree, emptyMeta(), nil
	}

	tester := pikotest_domain.NewComponentTester(t, buildAST)
	request := pikotest_domain.NewRequest("GET", "/test").Build(t.Context())
	return tester.Render(request, nil)
}

func TestTestView_QueryAST_DirectBody(t *testing.T) {
	view := renderDirectBodyView(t, `<div><h1>Welcome Home</h1><p class="description">Static text.</p></div>`)

	heading := view.QueryAST("h1")
	require.Equal(t, 1, heading.Len())
	heading.HasText("Welcome Home")

	paragraph := view.QueryAST("p.description")
	require.Equal(t, 1, paragraph.Len())
	paragraph.HasText("Static text.")
}

func TestTestView_QueryAST_DirectBodyExcludesTheDocumentShell(t *testing.T) {
	view := renderDirectBodyView(t, `<h1>Body only</h1>`)

	assert.Equal(t, 0, view.QueryAST("title").Len())
	assert.Equal(t, 0, view.QueryAST("meta").Len())
	assert.Equal(t, 1, view.QueryAST("h1").Len())
}

func TestTestView_QueryAST_DirectBodyAfterHTML(t *testing.T) {
	view := renderDirectBodyView(t, `<section><h2>Rendered first</h2></section>`)

	assert.Contains(t, view.HTMLString(), "<h2>Rendered first</h2>")

	heading := view.QueryAST("section h2")
	require.Equal(t, 1, heading.Len())
	heading.HasText("Rendered first")
}
