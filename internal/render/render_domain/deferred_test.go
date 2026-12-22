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

package render_domain

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/internal/templater/templater_dto"
)

func TestDeferredTagsPrefersTheCompiledPolicies(t *testing.T) {
	t.Parallel()

	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
		NodeType:   ast_domain.NodeElement,
		TagName:    "pk-palette",
		Attributes: []ast_domain.HTMLAttribute{{Name: ast_domain.DeferredLoadAttribute, Value: "idle"}},
	}}}

	require.Nil(t, deferredTags(nil, nil), "no metadata and no tree defers nothing")
	require.Equal(t, map[string]string{"pk-palette": "idle"}, deferredTags(nil, tree),
		"without compiled policies the tree is read")
	require.Equal(t, map[string]string{"pk-palette": "idle"}, deferredTags(&templater_dto.InternalMetadata{}, tree),
		"metadata without the field falls back to the tree")

	compiled := map[string]string{"pk-settings": "manual"}
	require.Equal(t, compiled, deferredTags(&templater_dto.InternalMetadata{DeferredComponents: compiled}, tree),
		"the generator's policies win over the tree")
	require.Equal(t, compiled, deferredTags(&templater_dto.InternalMetadata{DeferredComponents: compiled},
		&ast_domain.TemplateAST{}), "an html-target page has no nodes; its metadata carries the policies")
}

func TestDeferredManifestHTML(t *testing.T) {
	empty, err := deferredManifestHTML(nil)
	require.NoError(t, err)
	require.Empty(t, empty, "no components writes no island")

	html, err := deferredManifestHTML(map[string]deferredComponent{
		"pk-settings": {JS: "/_piko/assets/pk-settings.js", Integrity: "sha384-abc", Load: "manual"},
		"pk-palette":  {JS: "/_piko/assets/pk-palette.js", Load: "idle"},
	})
	require.NoError(t, err)
	require.Contains(t, html, `<script type="application/json" id="piko-deferred-components">`)

	manifest := deferredManifestOf(t, html)
	require.Equal(t, deferredManifestSchema, manifest.Schema)
	require.Equal(t, "manual", manifest.Components["pk-settings"].Load)
	require.Equal(t, "sha384-abc", manifest.Components["pk-settings"].Integrity)
	require.Equal(t, "idle", manifest.Components["pk-palette"].Load)

	// A field that tries to close the script element is escaped by the encoder.
	escaped, err := deferredManifestHTML(map[string]deferredComponent{
		"pk-x": {JS: "</script><script>alert(1)</script>", Load: "manual"},
	})
	require.NoError(t, err)
	require.NotContains(t, escaped, "</script><script>alert(1)")
	require.Contains(t, escaped, `\u003c/script`)
}

// renderDeferredPage renders a page whose custom elements are pk-settings and
// pk-palette, with the given template and compiled deferral policies, and returns its
// HTML.
func renderDeferredPage(t *testing.T, template *ast_domain.TemplateAST, deferred map[string]string) string {
	t.Helper()
	f := newDirectBodyFixture()
	response := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/deferred", nil)
	metadata := directBodyMetadata()
	metadata.CustomTags = []string{"pk-palette", "pk-settings"}
	metadata.DeferredComponents = deferred
	var buffer bytes.Buffer
	err := f.ro.RenderAST(t.Context(), &buffer, response, request, RenderASTOptions{
		Template: template,
		Metadata: metadata,
		ProbeData: &render_dto.ProbeData{ComponentMetadata: map[string]*render_dto.ComponentMetadata{
			"pk-palette":  {TagName: "pk-palette", BaseJSPath: "/_piko/assets/pk-palette.js"},
			"pk-settings": {TagName: "pk-settings", BaseJSPath: "/_piko/assets/pk-settings.js", SRIHash: "sha384-settings"},
		}},
		PageID: "pages/deferred.pk",
	})
	require.NoError(t, err)
	return buffer.String()
}

// deferredManifestOf extracts and decodes the deferred manifest island of a page.
func deferredManifestOf(t *testing.T, page string) deferredManifest {
	t.Helper()
	open := `<script type="application/json" id="` + deferredManifestID + `">`
	_, rest, found := strings.Cut(page, open)
	require.True(t, found, "the page carries the deferred manifest")
	encoded, _, closed := strings.Cut(rest, "</script>")
	require.True(t, closed, "the deferred manifest must have a closing tag")
	var manifest deferredManifest
	require.NoError(t, json.Unmarshal([]byte(encoded), &manifest))
	return manifest
}

func TestRenderAST_DirectBodyPageDefersItsComponents(t *testing.T) {
	t.Parallel()

	page := renderDeferredPage(t, directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.Buf = append(ec.Buf, `<main><pk-palette></pk-palette><pk-settings piko:load="manual"></pk-settings></main>`...)
	}), map[string]string{"pk-settings": "manual"})

	assert.Contains(t, page, `/_piko/assets/pk-palette.js`, "the eager component still loads with the page")
	assert.NotContains(t, page, `src="/_piko/assets/pk-settings.js"`, "the deferred component gets no script element")
	assert.NotContains(t, page, `href="/_piko/assets/pk-settings.js"`, "and no modulepreload")

	manifest := deferredManifestOf(t, page)
	assert.Equal(t, deferredManifestSchema, manifest.Schema)
	assert.Equal(t, map[string]deferredComponent{
		"pk-settings": {JS: "/_piko/assets/pk-settings.js", Integrity: "sha384-settings", Load: "manual"},
	}, manifest.Components)
}

func TestRenderAST_DirectBodyPageWithoutPoliciesLoadsEverythingEagerly(t *testing.T) {
	t.Parallel()

	page := renderDeferredPage(t, directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.Buf = append(ec.Buf, `<main><pk-palette></pk-palette><pk-settings></pk-settings></main>`...)
	}), nil)

	assert.Contains(t, page, `/_piko/assets/pk-palette.js`)
	assert.Contains(t, page, `/_piko/assets/pk-settings.js`)
	assert.NotContains(t, page, deferredManifestID, "nothing deferred writes no island")
}

func TestRenderAST_TreeAndDirectBodyDeferTheSame(t *testing.T) {
	t.Parallel()

	settings := &ast_domain.TemplateNode{
		NodeType:   ast_domain.NodeElement,
		TagName:    "pk-settings",
		Attributes: []ast_domain.HTMLAttribute{{Name: ast_domain.DeferredLoadAttribute, Value: "idle"}},
	}
	tree := treeTemplate(dbElement("main", dbElement("pk-palette"), settings))
	fromTree := renderDeferredPage(t, tree, nil)
	fromDirect := renderDeferredPage(t, directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.Buf = append(ec.Buf, `<main><pk-palette></pk-palette><pk-settings piko:load="idle"></pk-settings></main>`...)
	}), ast_domain.DeferredComponentPolicies(tree))

	assert.Equal(t, deferredManifestOf(t, fromTree), deferredManifestOf(t, fromDirect))
	assert.NotContains(t, fromDirect, `src="/_piko/assets/pk-settings.js"`)
	assert.NotContains(t, fromTree, `src="/_piko/assets/pk-settings.js"`)
}

func TestRenderAST_FragmentCarriesDeferredModules(t *testing.T) {
	t.Parallel()

	for _, delivery := range []string{"tree", "direct"} {
		t.Run(delivery, func(t *testing.T) {
			t.Parallel()

			fixture := newDirectBodyFixture()
			response := httptest.NewRecorder()
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/editor?_f=1", nil)
			metadata := directBodyMetadata()
			metadata.CustomTags = []string{"pk-code", "pk-app"}
			metadata.DeferredComponents = map[string]string{"pk-code": "manual"}
			options := RenderASTOptions{
				Template: treeTemplate(dbElement("pk-app"), dbElement("pk-code")),
				Metadata: metadata,
				ProbeData: &render_dto.ProbeData{ComponentMetadata: map[string]*render_dto.ComponentMetadata{
					"pk-app":  {TagName: "pk-app", BaseJSPath: "/app.js"},
					"pk-code": {TagName: "pk-code", BaseJSPath: "/code.js", SRIHash: "sha384-code"},
				}},
				PageID:     "pages/editor.pk",
				IsFragment: true,
			}
			if delivery == "direct" {
				options.Template = directTemplate(func(emit *ast_domain.DirectEmitContext) {
					emit.Buf = append(emit.Buf, "<pk-app></pk-app><pk-code></pk-code>"...)
				})
				body, err := fixture.ro.RenderBody(t.Context(), response, request, options)
				require.NoError(t, err)
				options.Body = body
			}
			var page bytes.Buffer
			require.NoError(t, fixture.ro.RenderAST(t.Context(), &page, response, request, options))
			html := page.String()
			head, _, ok := strings.Cut(html, "</head>")
			require.True(t, ok)
			require.Equal(t, 1, strings.Count(html, deferredManifestID))
			manifest := deferredManifestOf(t, head)
			assert.Equal(t, deferredManifestSchema, manifest.Schema)
			assert.Equal(t, map[string]deferredComponent{
				"pk-code": {JS: "/code.js", Integrity: "sha384-code", Load: "manual"},
			}, manifest.Components)
			assert.Contains(t, html, `src="/app.js"`)
			assert.NotContains(t, html, `src="/code.js"`)
			assert.NotContains(t, html, `rel="modulepreload"`)
		})
	}
}
