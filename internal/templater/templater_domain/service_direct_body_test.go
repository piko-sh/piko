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

package templater_domain_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/pml/pml_domain"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/internal/security/security_domain"
	"piko.sh/piko/internal/security/security_dto"
	"piko.sh/piko/internal/templater/templater_adapters"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

type runResult struct {
	ast  *ast_domain.TemplateAST
	err  error
	meta templater_dto.InternalMetadata
}

type renderedResponse struct {
	header http.Header
	body   string
	status int
}

type releaseProbe struct {
	releases int
}

func (p *releaseProbe) Release() { p.releases++ }

type singlePageManifestStore struct {
	entries map[string]*templater_adapters.PageEntry
}

func (s *singlePageManifestStore) GetKeys() []string { return nil }

func (s *singlePageManifestStore) GetPageEntry(path string) (templater_domain.PageEntryView, bool) {
	entry, ok := s.entries[path]
	return entry, ok
}

func (*singlePageManifestStore) FindErrorPage(int, string) (templater_domain.PageEntryView, bool) {
	return nil, false
}

func (*singlePageManifestStore) ListPreviewEntries() []templater_domain.PreviewCatalogueEntry {
	return nil
}

type stubDirectRunner struct {
	*templater_domain.MockManifestRunnerPort
	runDirect func() (templater_dto.InternalMetadata, string, bool, error)
}

func (s *stubDirectRunner) RunPageDirect(
	_ context.Context,
	_ templater_dto.PageDefinition,
	_ *http.Request,
	_ *ast_domain.DirectEmitContext,
) (templater_dto.InternalMetadata, string, bool, error) {
	return s.runDirect()
}

func (s *stubDirectRunner) RunPartialDirect(
	_ context.Context,
	_ templater_dto.PageDefinition,
	_ *http.Request,
	_ *ast_domain.DirectEmitContext,
) (templater_dto.InternalMetadata, string, bool, error) {
	return s.runDirect()
}

type directBodyRenderer struct {
	*templater_domain.MockRendererPort
	*templater_domain.MockDirectBodyExecutor
}

func newDirectBodyRenderer(
	onPage func(params templater_domain.RenderPageParams) error,
	onBegin func(params templater_domain.RenderPageParams),
) *directBodyRenderer {
	body := &render_dto.RenderedBody{}
	return &directBodyRenderer{
		MockRendererPort: &templater_domain.MockRendererPort{
			RenderPageFunc: func(_ context.Context, params templater_domain.RenderPageParams) error {
				if onPage != nil {
					return onPage(params)
				}
				return nil
			},
		},
		MockDirectBodyExecutor: &templater_domain.MockDirectBodyExecutor{
			BeginDirectBodyFunc: func(_ context.Context, params templater_domain.RenderPageParams) (*ast_domain.DirectEmitContext, *render_dto.RenderedBody, error) {
				if onBegin != nil {
					onBegin(params)
				}
				return nil, body, nil
			},
		},
	}
}

func cookieCSRFService() *security_domain.MockCSRFTokenService {
	return &security_domain.MockCSRFTokenService{
		GenerateCSRFPairFunc: func(w http.ResponseWriter, _ *http.Request, buffer *bytes.Buffer) (security_dto.CSRFPair, error) {
			http.SetCookie(w, &http.Cookie{Name: "csrf", Value: "binding"})
			buffer.Reset()
			buffer.WriteString("action-token")
			return security_dto.CSRFPair{RawEphemeralToken: "ephemeral", ActionToken: buffer.Bytes()}, nil
		},
	}
}

func renderThroughTemplater(
	t *testing.T,
	isFragment bool,
	run func(request *http.Request) runResult,
) (renderedResponse, error) {
	t.Helper()
	runner := &templater_domain.MockManifestRunnerPort{
		RunPageFunc: func(_ context.Context, _ templater_dto.PageDefinition, request *http.Request) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
			result := run(request)
			return result.ast, result.meta, ".page{}", result.err
		},
	}
	orchestrator := render_domain.NewRenderOrchestrator(
		&pml_domain.MockTransformer{}, nil, &render_domain.MockRegistryPort{}, cookieCSRFService(),
	)
	service := templater_domain.NewTemplaterService(runner, templater_adapters.NewDrivenRenderer(orchestrator), nil)

	response := httptest.NewRecorder()
	var buffer bytes.Buffer
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/direct", nil)
	request = request.WithContext(context.WithValue(request.Context(), chi.RouteCtxKey, chi.NewRouteContext()))
	err := service.RenderPage(t.Context(), templater_domain.RenderRequest{
		Writer:     &buffer,
		Response:   response,
		Request:    request,
		Page:       templater_dto.PageDefinition{OriginalPath: "pages/direct.pk", NormalisedPath: "/direct"},
		IsFragment: isFragment,
		AutoLocaleHead: &templater_domain.LocaleSEOHead{
			Language:     "en",
			CanonicalURL: "https://example.test/direct",
		},
	})
	return renderedResponse{header: response.Header(), body: buffer.String(), status: response.Code}, err
}

func mustRender(t *testing.T, isFragment bool, run func(request *http.Request) runResult) renderedResponse {
	t.Helper()
	response, err := renderThroughTemplater(t, isFragment, run)
	require.NoError(t, err)
	return response
}

func pageMetadata() templater_dto.InternalMetadata {
	return templater_dto.InternalMetadata{
		Title:         "Direct page",
		Description:   "described",
		RobotsRule:    "noindex",
		JSScriptMetas: []templater_dto.JSScriptMeta{{URL: "/_piko/assets/pk-js/pages/direct.js"}},
	}
}

func addCookie(request *http.Request, name string) {
	templater_dto.CookieAccumulatorFromContext(request.Context()).Add(&http.Cookie{Name: name, Value: "v"})
}

func csrfForm() *ast_domain.TemplateNode {
	return &ast_domain.TemplateNode{
		NodeType:           ast_domain.NodeElement,
		TagName:            "form",
		Attributes:         []ast_domain.HTMLAttribute{{Name: "method", Value: "post"}},
		RuntimeAnnotations: &ast_domain.RuntimeAnnotation{NeedsCSRF: true},
	}
}

func directAST(body func(*ast_domain.DirectEmitContext)) *ast_domain.TemplateAST {
	return &ast_domain.TemplateAST{DirectBody: body}
}

func TestRenderPage_StaticDirectBodyMatchesTheTree(t *testing.T) {
	for _, isFragment := range []bool{false, true} {
		tree := mustRender(t, isFragment, func(*http.Request) runResult {
			return runResult{meta: pageMetadata(), ast: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
				NodeType: ast_domain.NodeElement,
				TagName:  "main",
				Children: []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText, TextContent: "Hello"}},
			}}}}
		})
		direct := mustRender(t, isFragment, func(*http.Request) runResult {
			return runResult{meta: pageMetadata(), ast: directAST(func(emitContext *ast_domain.DirectEmitContext) {
				emitContext.Buf = append(emitContext.Buf, "<main>Hello</main>"...)
			})}
		})

		assert.Equal(t, tree, direct, "fragment=%v", isFragment)
		assert.Contains(t, direct.body, "<main>Hello</main>")
		assert.Equal(t, "noindex", direct.header.Get("X-Robots-Tag"))
	}
}

func TestRenderPage_FailPartialFailsThePageAsTheTreeDoes(t *testing.T) {
	for _, isFragment := range []bool{false, true} {
		partialErr := errors.New("partial render failed")
		tree, treeErr := renderThroughTemplater(t, isFragment, func(request *http.Request) runResult {
			addCookie(request, "run")
			addCookie(request, "partial")
			return runResult{err: partialErr}
		})
		probe := &releaseProbe{}
		direct, directErr := renderThroughTemplater(t, isFragment, func(request *http.Request) runResult {
			addCookie(request, "run")
			ast := directAST(func(emitContext *ast_domain.DirectEmitContext) {
				emitContext.Buf = append(emitContext.Buf, "<main><form"...)
				emitContext.WriteCSRFAttrs()
				emitContext.Buf = append(emitContext.Buf, ">"...)
				addCookie(request, "partial")
				emitContext.FailPartial(partialErr)
			})
			require.NoError(t, ast.HoldUntilRelease(probe))
			return runResult{meta: pageMetadata(), ast: ast}
		})

		require.ErrorIs(t, treeErr, partialErr, "fragment=%v", isFragment)
		require.ErrorIs(t, directErr, partialErr, "fragment=%v", isFragment)
		assert.Empty(t, tree.body)
		assert.Empty(t, direct.body, "nothing of the page is written, so the router can send its error page")
		assert.Equal(t, http.StatusOK, direct.status, "the status is left for the router to set")
		assert.Empty(t, direct.header.Values("X-Robots-Tag"))
		assert.Equal(t, []string{"run=v", "partial=v"}, tree.header.Values("Set-Cookie"))
		assert.Equal(t, []string{"run=v", "partial=v", "csrf=binding"}, direct.header.Values("Set-Cookie"))
		assert.Equal(t, 1, probe.releases, "the template is released although the page is not rendered")
	}
}

func TestRenderPage_CookiesSetInTheBodyReachTheResponseInTreeOrder(t *testing.T) {
	tree := mustRender(t, false, func(request *http.Request) runResult {
		addCookie(request, "run")
		addCookie(request, "partial")
		return runResult{meta: pageMetadata(), ast: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{csrfForm()}}}
	})
	direct := mustRender(t, false, func(request *http.Request) runResult {
		addCookie(request, "run")
		return runResult{meta: pageMetadata(), ast: directAST(func(emitContext *ast_domain.DirectEmitContext) {
			emitContext.Buf = append(emitContext.Buf, `<form method="post"`...)
			emitContext.WriteCSRFAttrs()
			emitContext.Buf = append(emitContext.Buf, "></form>"...)
			addCookie(request, "partial")
		})}
	})

	assert.Equal(t, tree, direct)
	assert.Equal(t, []string{"run=v", "partial=v", "csrf=binding"}, direct.header.Values("Set-Cookie"),
		"the body's cookie lands before the CSRF cookie the body caused, as in the tree path")
	assert.Contains(t, direct.body, `data-csrf-ephemeral-token="ephemeral"`)
}

func TestRenderPage_AbortedBodyReturnsAnErrorAndReleasesTheTemplate(t *testing.T) {
	abortErr := errors.New("island failed")
	probe := &releaseProbe{}
	response, err := renderThroughTemplater(t, false, func(*http.Request) runResult {
		ast := directAST(func(emitContext *ast_domain.DirectEmitContext) {
			emitContext.Buf = append(emitContext.Buf, "<main>"...)
			emitContext.Abort(abortErr)
		})
		require.NoError(t, ast.HoldUntilRelease(probe))
		return runResult{meta: pageMetadata(), ast: ast}
	})

	require.ErrorIs(t, err, abortErr)
	assert.Empty(t, response.body)
	assert.Equal(t, 1, probe.releases)
}

func TestRenderPage_RedirectReleasesADirectBodyWithoutRenderingIt(t *testing.T) {
	probe := &releaseProbe{}
	bodyRan := false
	response, err := renderThroughTemplater(t, false, func(*http.Request) runResult {
		ast := directAST(func(*ast_domain.DirectEmitContext) { bodyRan = true })
		require.NoError(t, ast.HoldUntilRelease(probe))
		meta := pageMetadata()
		meta.ServerRedirect = "/elsewhere"
		return runResult{meta: meta, ast: ast}
	})

	var redirect *templater_dto.RedirectRequired
	require.ErrorAs(t, err, &redirect)
	assert.False(t, bodyRan, "no body is rendered for a redirect")
	assert.Equal(t, 1, probe.releases, "the redirect releases the template's hold")
	assert.Empty(t, response.body)
}

func TestRenderPage_RunErrorReleasesADirectBody(t *testing.T) {
	probe := &releaseProbe{}
	_, err := renderThroughTemplater(t, false, func(*http.Request) runResult {
		ast := directAST(func(*ast_domain.DirectEmitContext) {})
		require.NoError(t, ast.HoldUntilRelease(probe))
		return runResult{ast: ast, err: errors.New("run failed")}
	})

	require.Error(t, err)
	assert.Equal(t, 1, probe.releases)
}

func TestRenderPage_HoldLastsUntilThePageIsRendered(t *testing.T) {
	probe := &releaseProbe{}
	releasesDuringBody := -1
	mustRender(t, false, func(*http.Request) runResult {
		ast := directAST(func(emitContext *ast_domain.DirectEmitContext) {
			releasesDuringBody = probe.releases
			emitContext.Buf = append(emitContext.Buf, "<p></p>"...)
		})
		require.NoError(t, ast.HoldUntilRelease(probe))
		return runResult{meta: pageMetadata(), ast: ast}
	})

	assert.Zero(t, releasesDuringBody)
	assert.Equal(t, 1, probe.releases)
}

func renderCompiledDirectPage(
	t *testing.T,
	isFragment bool,
	entries map[string]*templater_adapters.PageEntry,
	pagePath string,
) (renderedResponse, error) {
	t.Helper()
	store := &singlePageManifestStore{entries: entries}
	runner := templater_adapters.NewCompiledManifestRunner(store, nil, "en")
	orchestrator := render_domain.NewRenderOrchestrator(
		&pml_domain.MockTransformer{}, nil, &render_domain.MockRegistryPort{}, cookieCSRFService(),
	)
	service := templater_domain.NewTemplaterService(runner, templater_adapters.NewDrivenRenderer(orchestrator), nil)

	response := httptest.NewRecorder()
	var buffer bytes.Buffer
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/direct", nil)
	request = request.WithContext(context.WithValue(request.Context(), chi.RouteCtxKey, chi.NewRouteContext()))
	err := service.RenderPage(t.Context(), templater_domain.RenderRequest{
		Writer:     &buffer,
		Response:   response,
		Request:    request,
		Page:       templater_dto.PageDefinition{OriginalPath: pagePath, NormalisedPath: "/direct"},
		IsFragment: isFragment,
		AutoLocaleHead: &templater_domain.LocaleSEOHead{
			Language:     "en",
			CanonicalURL: "https://example.test/direct",
		},
	})
	return renderedResponse{header: response.Header(), body: buffer.String(), status: response.Code}, err
}

func TestRenderPage_RenderDirectFastPathMatchesTreeAndSkipsBuildAST(t *testing.T) {
	for _, isFragment := range []bool{false, true} {
		tree := mustRender(t, isFragment, func(*http.Request) runResult {
			return runResult{meta: pageMetadata(), ast: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
				NodeType: ast_domain.NodeElement,
				TagName:  "main",
				Children: []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText, TextContent: "Hello"}},
			}}}}
		})

		buildASTCalled := false
		entry := &templater_adapters.PageEntry{
			OriginalSourcePath: "pages/direct.pk",
			StyleBlock:         ".page{}",
			JSArtefactIDs:      []string{"pk-js/pages/direct.js"},
		}
		entry.LinkFuncs()
		entry.SetASTFunc(func(_ *templater_dto.RequestData, _ any) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, []*pagecontract_dto.RuntimeDiagnostic) {
			buildASTCalled = true
			return nil, templater_dto.InternalMetadata{}, nil
		})
		entry.SetDirectRenderFunc(func(_ *templater_dto.RequestData, _ any, emitContext *ast_domain.DirectEmitContext) (templater_dto.InternalMetadata, []*pagecontract_dto.RuntimeDiagnostic) {
			emitContext.Buf = append(emitContext.Buf, "<main>Hello</main>"...)
			meta := pageMetadata()
			meta.JSScriptMetas = nil
			return meta, nil
		})

		direct, err := renderCompiledDirectPage(t, isFragment, map[string]*templater_adapters.PageEntry{
			"pages/direct.pk": entry,
		}, "pages/direct.pk")
		require.NoError(t, err)
		assert.False(t, buildASTCalled, "RenderDirect fast path must not call BuildAST")
		assert.Equal(t, tree, direct, "fragment=%v", isFragment)
	}
}

func TestRenderPage_RenderDirectHandlesFailPartialCookiesAndRedirects(t *testing.T) {
	t.Run("FailPartial", func(t *testing.T) {
		entry := &templater_adapters.PageEntry{
			OriginalSourcePath: "pages/direct.pk",
			StyleBlock:         ".page{}",
			JSArtefactIDs:      []string{"pk-js/pages/direct.js"},
		}
		entry.LinkFuncs()
		entry.SetDirectRenderFunc(func(r *templater_dto.RequestData, _ any, emitContext *ast_domain.DirectEmitContext) (templater_dto.InternalMetadata, []*pagecontract_dto.RuntimeDiagnostic) {
			r.SetCookie(&http.Cookie{Name: "run", Value: "v"})
			emitContext.Buf = append(emitContext.Buf, "<main><form"...)
			emitContext.WriteCSRFAttrs()
			emitContext.Buf = append(emitContext.Buf, ">"...)
			r.SetCookie(&http.Cookie{Name: "partial", Value: "v"})
			emitContext.FailPartial(errors.New("partial boom"))
			return pageMetadata(), nil
		})

		direct, err := renderCompiledDirectPage(t, false, map[string]*templater_adapters.PageEntry{
			"pages/direct.pk": entry,
		}, "pages/direct.pk")
		require.ErrorContains(t, err, "partial boom")
		assert.Empty(t, direct.header.Values("X-Robots-Tag"))
		assert.Empty(t, direct.body, "nothing of the page is written, so the router can send its error page")
		assert.Equal(t, []string{"run=v", "partial=v", "csrf=binding"}, direct.header.Values("Set-Cookie"))
	})

	t.Run("ClientRedirect", func(t *testing.T) {
		entry := &templater_adapters.PageEntry{
			OriginalSourcePath: "pages/direct.pk",
		}
		entry.SetDirectRenderFunc(func(r *templater_dto.RequestData, _ any, _ *ast_domain.DirectEmitContext) (templater_dto.InternalMetadata, []*pagecontract_dto.RuntimeDiagnostic) {
			r.SetCookie(&http.Cookie{Name: "flash", Value: "bye"})
			meta := pageMetadata()
			meta.ClientRedirect = "/login"
			return meta, nil
		})

		direct, err := renderCompiledDirectPage(t, false, map[string]*templater_adapters.PageEntry{
			"pages/direct.pk": entry,
		}, "pages/direct.pk")
		var redirect *templater_dto.RedirectRequired
		require.ErrorAs(t, err, &redirect)
		assert.Equal(t, "/login", redirect.Metadata.ClientRedirect)
		assert.Equal(t, []string{"flash=bye"}, direct.header.Values("Set-Cookie"))
		assert.Empty(t, direct.body)
	})

	t.Run("RenderError", func(t *testing.T) {
		renderErr := errors.New("render boom")
		entry := &templater_adapters.PageEntry{
			OriginalSourcePath: "pages/direct.pk",
		}
		entry.SetDirectRenderFunc(func(r *templater_dto.RequestData, _ any, _ *ast_domain.DirectEmitContext) (templater_dto.InternalMetadata, []*pagecontract_dto.RuntimeDiagnostic) {
			r.SetCookie(&http.Cookie{Name: "errcookie", Value: "1"})
			return templater_dto.InternalMetadata{RenderError: renderErr}, nil
		})

		direct, err := renderCompiledDirectPage(t, false, map[string]*templater_adapters.PageEntry{
			"pages/direct.pk": entry,
		}, "pages/direct.pk")
		require.ErrorIs(t, err, renderErr)
		assert.Equal(t, []string{"errcookie=1"}, direct.header.Values("Set-Cookie"))
		assert.Empty(t, direct.body)
	})

	t.Run("ServerRedirectToDirectTarget", func(t *testing.T) {
		sourceEntry := &templater_adapters.PageEntry{
			OriginalSourcePath: "pages/direct.pk",
		}
		sourceEntry.SetDirectRenderFunc(func(_ *templater_dto.RequestData, _ any, emitContext *ast_domain.DirectEmitContext) (templater_dto.InternalMetadata, []*pagecontract_dto.RuntimeDiagnostic) {
			emitContext.RegisterSVGSymbol(ast_domain.SVGSymbolRef{
				AssetID:      "hop0-icon",
				EscapedID:    "hop0-icon",
				SymbolMarkup: `<symbol id="hop0-icon"><path d="M0 0"/></symbol>`,
			})
			emitContext.Diagnostics = append(emitContext.Diagnostics, &pagecontract_dto.RuntimeDiagnostic{
				Code:     "W001",
				Message:  "hop0 stale diagnostic",
				Severity: pagecontract_dto.Warning,
			})
			emitContext.FailPartial(errors.New("hop0 stale partial failure"))
			emitContext.Buf = append(emitContext.Buf, "<stale>"...)
			return templater_dto.InternalMetadata{ServerRedirect: "/target"}, nil
		})

		targetEntry := &templater_adapters.PageEntry{
			OriginalSourcePath: "pages/target.pk",
		}
		targetEntry.SetDirectRenderFunc(func(_ *templater_dto.RequestData, _ any, emitContext *ast_domain.DirectEmitContext) (templater_dto.InternalMetadata, []*pagecontract_dto.RuntimeDiagnostic) {
			emitContext.RegisterSVGSymbol(ast_domain.SVGSymbolRef{
				AssetID:      "hop1-icon",
				EscapedID:    "hop1-icon",
				SymbolMarkup: `<symbol id="hop1-icon"><path d="M1 1"/></symbol>`,
			})
			emitContext.Buf = append(emitContext.Buf, "<main>Target</main>"...)
			return templater_dto.InternalMetadata{Title: "Target"}, nil
		})

		direct, err := renderCompiledDirectPage(t, false, map[string]*templater_adapters.PageEntry{
			"pages/direct.pk": sourceEntry,
			"pages/target.pk": targetEntry,
		}, "pages/direct.pk")
		require.NoError(t, err)
		assert.Contains(t, direct.body, "<main>Target</main>")
		assert.Contains(t, direct.body, `<symbol id="hop1-icon">`)
		assert.NotContains(t, direct.body, "<stale>")
		assert.NotContains(t, direct.body, "hop0-icon", "SVG symbols from hop 0 must not leak into hop 1 after ServerRedirect")
	})

	t.Run("FallbackWhenDirectRenderAbsent", func(t *testing.T) {
		buildASTCalled := false
		entry := &templater_adapters.PageEntry{
			OriginalSourcePath: "pages/tree.pk",
		}
		entry.SetASTFunc(func(_ *templater_dto.RequestData, _ any) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, []*pagecontract_dto.RuntimeDiagnostic) {
			buildASTCalled = true
			return &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
				NodeType: ast_domain.NodeElement,
				TagName:  "p",
				Children: []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText, TextContent: "Fallback"}},
			}}}, templater_dto.InternalMetadata{Title: "Tree"}, nil
		})

		direct, err := renderCompiledDirectPage(t, false, map[string]*templater_adapters.PageEntry{
			"pages/tree.pk": entry,
		}, "pages/tree.pk")
		require.NoError(t, err)
		assert.True(t, buildASTCalled)
		assert.Contains(t, direct.body, "<p>Fallback</p>")
	})
}

func TestRenderPage_RenderDirectMetadataIsNotReused(t *testing.T) {
	lastMod := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	richMeta := templater_dto.InternalMetadata{
		JSScriptMetas:    []templater_dto.JSScriptMeta{{URL: "/_piko/assets/a.js"}},
		AssetRefs:        []pagecontract_dto.AssetRef{{Path: "img/hero.png"}},
		CustomTags:       []string{"piko-card"},
		SupportedLocales: []string{"en", "fr"},
		Key:              "k1",
		MaxAgeSeconds:    60,
		Enabled:          true,
		Static:           true,
		LastModified:     &lastMod,
		Language:         "en",
		Title:            "First Page",
		RobotsRule:       "noindex",
		StatusText:       "Created",
		CacheKey:         "ck1",
		Keywords:         "a,b",
		CanonicalURL:     "https://example.test/first",
		Description:      "first description",
		OGTags:           []templater_dto.OGTag{{Property: "og:title", Content: "First"}},
		AlternateLinks:   []map[string]string{{"hreflang": "en", "href": "https://example.test/first"}},
		MetaTags:         []templater_dto.MetaTag{{Name: "author", Content: "Piko"}},
		TwitterCards:     []templater_dto.MetaTag{{Name: "twitter:card", Content: "summary"}},
		StructuredData:   []string{`{"@type":"WebPage"}`},
		RedirectStatus:   http.StatusMovedPermanently,
		Status:           http.StatusCreated,
		UsesCaptcha:      true,
	}

	redirectMeta := templater_dto.InternalMetadata{
		Title:          "Redirect Title",
		ClientRedirect: "/destination",
		RedirectStatus: http.StatusFound,
		CustomTags:     []string{"redirect-tag"},
	}

	var nextMeta templater_dto.InternalMetadata
	var captured templater_dto.InternalMetadata
	runner := &stubDirectRunner{
		MockManifestRunnerPort: &templater_domain.MockManifestRunnerPort{},
		runDirect: func() (templater_dto.InternalMetadata, string, bool, error) {
			return nextMeta, "", true, nil
		},
	}
	renderer := newDirectBodyRenderer(func(params templater_domain.RenderPageParams) error {
		require.NotNil(t, params.Metadata)
		captured = *params.Metadata
		return nil
	}, nil)
	service := templater_domain.NewTemplaterService(runner, renderer, nil)

	requestCarrier := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(requestCarrier)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/direct", nil)
	request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), requestCarrier))
	pageDef := templater_dto.PageDefinition{OriginalPath: "pages/direct.pk", NormalisedPath: "/direct"}

	nextMeta = richMeta
	err := service.RenderPage(request.Context(), templater_domain.RenderRequest{
		Response: httptest.NewRecorder(),
		Request:  request,
		Page:     pageDef,
	})
	require.NoError(t, err)
	assert.Equal(t, richMeta, captured)

	nextMeta = templater_dto.InternalMetadata{}
	err = service.RenderPage(request.Context(), templater_domain.RenderRequest{
		Response: httptest.NewRecorder(),
		Request:  request,
		Page:     pageDef,
	})
	require.NoError(t, err)
	assert.Zero(t, captured, "pooled InternalMetadata must be cleared before reuse")

	nextMeta = redirectMeta
	err = service.RenderPage(request.Context(), templater_domain.RenderRequest{
		Response: httptest.NewRecorder(),
		Request:  request,
		Page:     pageDef,
	})
	var redirectErr *templater_dto.RedirectRequired
	require.ErrorAs(t, err, &redirectErr)
	assert.Equal(t, redirectMeta, redirectErr.Metadata)

	nextMeta = richMeta
	err = service.RenderPage(request.Context(), templater_domain.RenderRequest{
		Response: httptest.NewRecorder(),
		Request:  request,
		Page:     pageDef,
	})
	require.NoError(t, err)
	assert.Equal(t, "/destination", redirectErr.Metadata.ClientRedirect)
	assert.Equal(t, "Redirect Title", redirectErr.Metadata.Title)
	assert.Equal(t, http.StatusFound, redirectErr.Metadata.RedirectStatus)
	assert.Equal(t, []string{"redirect-tag"}, redirectErr.Metadata.CustomTags)
}

func TestRenderPage_RenderDirectZeroAllocationsAfterWarmup(t *testing.T) {
	runner := &stubDirectRunner{
		MockManifestRunnerPort: &templater_domain.MockManifestRunnerPort{},
		runDirect: func() (templater_dto.InternalMetadata, string, bool, error) {
			return templater_dto.InternalMetadata{Title: "Simple"}, "", true, nil
		},
	}
	renderer := newDirectBodyRenderer(nil, nil)
	service := templater_domain.NewTemplaterService(runner, renderer, nil)

	requestCarrier := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(requestCarrier)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/direct", nil)
	request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), requestCarrier))
	pinnedCtx := service.PinRunner(request.Context())
	request = request.WithContext(pinnedCtx)

	renderRequest := templater_domain.RenderRequest{
		Request: request,
		Page:    templater_dto.PageDefinition{OriginalPath: "pages/direct.pk", NormalisedPath: "/direct"},
	}

	require.NoError(t, service.RenderPage(pinnedCtx, renderRequest))

	var renderErr error
	allocations := testing.AllocsPerRun(100, func() {
		if err := service.RenderPage(pinnedCtx, renderRequest); err != nil {
			renderErr = err
		}
	})
	require.NoError(t, renderErr)
	assert.Zero(t, allocations, "renderDirect must not heap-allocate InternalMetadata after pool warmup")
}

func TestRenderPage_RenderDirectPassesCookieAccumulatorRequestToBeginDirectBody(t *testing.T) {
	t.Parallel()

	var beginAccumulator *templater_dto.CookieAccumulator
	runner := &stubDirectRunner{
		MockManifestRunnerPort: &templater_domain.MockManifestRunnerPort{},
		runDirect: func() (templater_dto.InternalMetadata, string, bool, error) {
			return templater_dto.InternalMetadata{Title: "OK"}, "", true, nil
		},
	}
	renderer := newDirectBodyRenderer(nil, func(params templater_domain.RenderPageParams) {
		require.NotNil(t, params.Request)
		beginAccumulator = templater_dto.CookieAccumulatorFromContext(params.Request.Context())
	})
	service := templater_domain.NewTemplaterService(runner, renderer, nil)

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/direct", nil)
	err := service.RenderPage(t.Context(), templater_domain.RenderRequest{
		Response: httptest.NewRecorder(),
		Request:  request,
		Page:     templater_dto.PageDefinition{OriginalPath: "pages/direct.pk", NormalisedPath: "/direct"},
	})
	require.NoError(t, err)
	assert.NotNil(t, beginAccumulator, "BeginDirectBody must receive runRequest carrying CookieAccumulator when PikoRequestCtx is absent")
}

func TestRenderPartial_RenderDirectFailureWritesNothing(t *testing.T) {
	t.Parallel()

	renderErr := errors.New("partial render failed")
	runner := &stubDirectRunner{
		MockManifestRunnerPort: &templater_domain.MockManifestRunnerPort{},
		runDirect: func() (templater_dto.InternalMetadata, string, bool, error) {
			return templater_dto.InternalMetadata{}, "", true, renderErr
		},
	}
	renderer := newDirectBodyRenderer(nil, nil)
	service := templater_domain.NewTemplaterService(runner, renderer, nil)

	recorder := httptest.NewRecorder()
	err := service.RenderPartial(t.Context(), templater_domain.RenderRequest{
		Response: recorder,
		Request:  httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/partials/card", nil),
		Page:     templater_dto.PageDefinition{OriginalPath: "partials/card.pk", NormalisedPath: "/card"},
	})

	require.ErrorIs(t, err, renderErr, "the router maps the error to an error status, replacing the old 200 with an empty body")
	assert.Zero(t, recorder.Body.Len(), "nothing is written before the error, so the router can still send the error status")
	assert.False(t, recorder.Flushed)
	assert.Zero(t, renderer.RenderPartialCallCount.Load())
}

func TestRenderPage_BodyAbortStillSendsTheBodyCookies(t *testing.T) {
	t.Parallel()

	abortErr := errors.New("body aborted")
	runner := &templater_domain.MockManifestRunnerPort{
		RunPageFunc: func(context.Context, templater_dto.PageDefinition, *http.Request) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
			return &ast_domain.TemplateAST{DirectBody: func(*ast_domain.DirectEmitContext) {}}, templater_dto.InternalMetadata{}, "", nil
		},
	}
	renderer := &templater_domain.MockRendererPort{
		RenderBodyFunc: func(_ context.Context, params templater_domain.RenderPageParams) (*render_dto.RenderedBody, error) {
			templater_dto.CookieAccumulatorFromContext(params.Request.Context()).Add(&http.Cookie{Name: "session", Value: "kept"})
			return nil, abortErr
		},
	}
	service := templater_domain.NewTemplaterService(runner, renderer, nil)

	requestCarrier := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(requestCarrier)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/abort", nil)
	request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), requestCarrier))

	recorder := httptest.NewRecorder()
	err := service.RenderPage(t.Context(), templater_domain.RenderRequest{
		Response: recorder,
		Request:  request,
		Page:     templater_dto.PageDefinition{OriginalPath: "pages/abort.pk", NormalisedPath: "/abort"},
	})

	require.ErrorIs(t, err, abortErr)
	assert.Equal(t, []string{"session=kept"}, recorder.Header().Values("Set-Cookie"))
}
