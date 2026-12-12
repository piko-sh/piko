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
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	qt "github.com/valyala/quicktemplate"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/internal/testutil/allocbudget"
)

type directBodyPage struct {
	header http.Header
	body   string
	status int
}

type directBodyFixture struct {
	ro *RenderOrchestrator
}

type heldResourceProbe struct {
	releases int
}

type recordingWholePageWriter struct {
	*httptest.ResponseRecorder
	headerSeg  string
	bodySeg    string
	footerSeg  string
	statusCode int
	called     bool
}

const (
	testPageBodyLimit = 32
)

func renderDirectBody(
	ctx context.Context,
	ro *RenderOrchestrator,
	response http.ResponseWriter,
	request *http.Request,
	options RenderASTOptions,
	callback func(emitContext *ast_domain.DirectEmitContext) error,
) (*render_dto.RenderedBody, error) {
	emitContext, body, err := ro.BeginDirectBody(ctx, response, request, options)
	if err != nil {
		return nil, err
	}
	if err := callback(emitContext); err != nil {
		body.Release()
		return nil, err
	}
	if err := ro.FinishDirectBody(ctx, body, options.PageID); err != nil {
		return nil, err
	}
	return body, nil
}

func (f directBodyFixture) render(t *testing.T, template *ast_domain.TemplateAST, isFragment bool) directBodyPage {
	t.Helper()
	page, err := f.renderWithBody(t, template, nil, isFragment)
	require.NoError(t, err)
	return page
}

func (f directBodyFixture) renderWithBody(
	t *testing.T,
	template *ast_domain.TemplateAST,
	body *render_dto.RenderedBody,
	isFragment bool,
) (directBodyPage, error) {
	t.Helper()
	response := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/direct", nil)
	var buffer bytes.Buffer
	err := f.ro.RenderAST(t.Context(), &buffer, response, request, RenderASTOptions{
		Template:   template,
		Metadata:   directBodyMetadata(),
		Body:       body,
		PageID:     "pages/direct.pk",
		IsFragment: isFragment,
	})
	return directBodyPage{header: response.Header(), body: buffer.String(), status: response.Code}, err
}

func (p *heldResourceProbe) Release() { p.releases++ }

func (w *recordingWholePageWriter) WriteWholePage(statusCode int, header, body, footer []byte) error {
	w.called = true
	w.statusCode = statusCode
	w.headerSeg = string(header)
	w.bodySeg = string(body)
	w.footerSeg = string(footer)
	if statusCode != 0 {
		w.WriteHeader(statusCode)
	}
	_, _ = w.Write(header)
	_, _ = w.Write(body)
	_, _ = w.Write(footer)
	return nil
}

func newDirectBodyFixture() directBodyFixture {
	registry := newTestRegistryBuilder().
		withSVG("icon-a", `<path d="A"/>`, ast_domain.HTMLAttribute{Name: "viewBox", Value: "0 0 24 24"}).
		build()
	return directBodyFixture{
		ro: NewTestOrchestratorBuilder().
			WithRegistry(registry).
			WithCSRFService(newTestCSRFMock()).
			Build(),
	}
}

func directBodyMetadata() *templater_dto.InternalMetadata {
	return &templater_dto.InternalMetadata{Title: "Direct", RobotsRule: "noindex"}
}

func directTemplate(body func(*ast_domain.DirectEmitContext)) *ast_domain.TemplateAST {
	return &ast_domain.TemplateAST{DirectBody: body}
}

func treeTemplate(nodes ...*ast_domain.TemplateNode) *ast_domain.TemplateAST {
	return &ast_domain.TemplateAST{RootNodes: nodes}
}

func dbText(text string) *ast_domain.TemplateNode {
	return &ast_domain.TemplateNode{NodeType: ast_domain.NodeText, TextContent: text}
}

func dbElement(tag string, children ...*ast_domain.TemplateNode) *ast_domain.TemplateNode {
	return &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: tag, Children: children}
}

func svgIsland() *ast_domain.TemplateNode {
	return &ast_domain.TemplateNode{
		NodeType:   ast_domain.NodeElement,
		TagName:    ast_domain.TagPikoSVG,
		Attributes: []ast_domain.HTMLAttribute{{Name: "src", Value: "icon-a"}, {Name: "class", Value: "icon"}},
	}
}

func linkIsland() *ast_domain.TemplateNode {
	return &ast_domain.TemplateNode{
		NodeType:   ast_domain.NodeElement,
		TagName:    ast_domain.TagPikoA,
		Attributes: []ast_domain.HTMLAttribute{{Name: "href", Value: "/about"}},
		Children:   []*ast_domain.TemplateNode{dbText("About")},
	}
}

func openTagFrame(t *testing.T, tag string) *ast_domain.TemplateNode {
	t.Helper()
	class := ast_domain.GetDirectWriter()
	class.SetName("class")
	class.AppendString("card active")
	empty := ast_domain.GetDirectWriter()
	empty.SetName("title")
	t.Cleanup(func() {
		ast_domain.PutDirectWriter(class)
		ast_domain.PutDirectWriter(empty)
	})
	return &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  tag,
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "id", Value: "main"},
			{Name: "class", Value: "shadowed"},
			{Name: "title", Value: "kept &amp; escaped"},
		},
		AttributeWriters:   []*ast_domain.DirectWriter{class, empty},
		RuntimeAnnotations: &ast_domain.RuntimeAnnotation{NeedsCSRF: true},
	}
}

func inheritedAttributes() []ast_domain.HTMLAttribute {
	return []ast_domain.HTMLAttribute{{Name: "partial", Value: "p_1"}, {Name: "id", Value: "ignored"}}
}

func TestWriteCSRFAttrs_WritesTheSameBytesAsRenderElement(t *testing.T) {
	ro := newDirectBodyFixture().ro
	renderCtx := NewTestRenderContextBuilder().
		WithCSRFService(newTestCSRFMock()).
		WithHTTPRequest(testHTTPRequest()).
		WithHTTPResponse(httptest.NewRecorder()).
		Build()

	var tree bytes.Buffer
	qw := qt.AcquireWriter(&tree)
	formNode := &ast_domain.TemplateNode{
		NodeType:           ast_domain.NodeElement,
		TagName:            "form",
		RuntimeAnnotations: &ast_domain.RuntimeAnnotation{NeedsCSRF: true},
	}
	require.NoError(t, ro.renderElement(t.Context(), formNode, qw, renderCtx, nil))
	qt.ReleaseWriter(qw)

	carrier := &requestRenderCarrier{ro: ro}
	ro.initRenderContext(t.Context(), &carrier.renderCtx, renderCtx.pageID, renderCtx.httpResponse, renderCtx.httpRequest, nil)
	carrier.emit = ast_domain.NewDirectEmitContext(nil, carrier, false)
	carrier.sliceWriter.buffer = &carrier.emit.Buf
	carrier.emit.Buf = append(carrier.emit.Buf, "<form"...)
	carrier.emit.WriteCSRFAttrs()
	carrier.emit.Buf = append(carrier.emit.Buf, "></form>"...)

	assert.Equal(t, tree.String(), string(carrier.emit.Buf))
	assert.Contains(t, tree.String(), `data-csrf-ephemeral-token="test-ephemeral-token"`)
}

func TestRenderAST_StaticDirectBodyMatchesTheTree(t *testing.T) {
	for _, isFragment := range []bool{false, true} {
		f := newDirectBodyFixture()
		tree := f.render(t, treeTemplate(
			dbElement("main", dbElement("h1", dbText("Hello")), &ast_domain.TemplateNode{
				NodeType: ast_domain.NodeComment, TextContent: " note ",
			}),
		), isFragment)
		direct := f.render(t, directTemplate(func(ec *ast_domain.DirectEmitContext) {
			ec.Buf = append(ec.Buf, "<main><h1>Hello</h1>"...)
			if !ec.StripHTMLComments {
				ec.Buf = append(ec.Buf, "<!-- note -->"...)
			}
			ec.Buf = append(ec.Buf, "</main>"...)
		}), isFragment)

		assert.Equal(t, tree, direct, "fragment=%v", isFragment)
		assert.Contains(t, direct.body, "<main><h1>Hello</h1><!-- note --></main>")
	}
}

func TestRenderAST_DirectBodyWriterMatchesTheTreeTextWriter(t *testing.T) {
	textWriter := func() *ast_domain.DirectWriter {
		dw := ast_domain.GetDirectWriter()
		dw.AppendString("count: ")
		dw.AppendInt(42)
		dw.AppendEscapeString(" <&>")
		t.Cleanup(func() { ast_domain.PutDirectWriter(dw) })
		return dw
	}
	f := newDirectBodyFixture()
	paragraph := dbElement("p")
	paragraph.TextContentWriter = textWriter()
	tree := f.render(t, treeTemplate(paragraph), true)

	direct := f.render(t, directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.Buf = append(ec.Buf, "<p>"...)
		ec.Buf = append(ec.Buf, "count: "...)
		ec.Buf = ast_domain.AppendIntFast(ec.Buf, 42)
		ec.Buf = ast_domain.AppendHTMLEscaped(ec.Buf, " <&>")
		ec.Buf = append(ec.Buf, "</p>"...)
	}), true)

	assert.Equal(t, tree, direct)
	assert.Contains(t, direct.body, "<p>count: 42 &lt;&amp;&gt;</p>")
}

func TestRenderAST_DirectBodyCommentHonoursStripping(t *testing.T) {
	f := newDirectBodyFixture()
	f.ro.stripHTMLComments = true
	direct := f.render(t, directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.Buf = append(ec.Buf, "<p>"...)
		if !ec.StripHTMLComments {
			ec.Buf = append(ec.Buf, "<!-- gone -->"...)
		}
		ec.Buf = append(ec.Buf, "</p>"...)
	}), true)
	assert.NotContains(t, direct.body, "gone")
	assert.Contains(t, direct.body, "<p></p>")
}

func TestRenderAST_IslandsThroughNodesMatchTheTree(t *testing.T) {
	f := newDirectBodyFixture()
	tree := f.render(t, treeTemplate(
		dbElement("nav", svgIsland(), linkIsland()),
		&ast_domain.TemplateNode{
			NodeType:   ast_domain.NodeFragment,
			Attributes: inheritedAttributes(),
			Children:   []*ast_domain.TemplateNode{dbElement("span", dbText("x")), svgIsland()},
		},
	), false)

	direct := f.render(t, directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.Buf = append(ec.Buf, "<nav>"...)
		ec.Nodes([]*ast_domain.TemplateNode{svgIsland(), linkIsland()}, nil)
		ec.Buf = append(ec.Buf, "</nav>"...)
		ec.Nodes([]*ast_domain.TemplateNode{dbElement("span", dbText("x")), svgIsland()}, inheritedAttributes())
	}), false)

	assert.Equal(t, tree, direct)
	assert.Contains(t, direct.body, `<use href="#icon-a"`, "the svg island renders through the transform")
	assert.Contains(t, direct.body, `id="icon-a"`, "the body's svg symbol reaches the sprite sheet in the footer")
	assert.Contains(t, direct.body, `<span partial="p_1"`, "inherited attributes reach the island")
}

func TestRenderBody_ReusedByRenderASTCarriesTheSymbols(t *testing.T) {
	f := newDirectBodyFixture()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/direct", nil)
	tmpl := directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.Nodes([]*ast_domain.TemplateNode{svgIsland()}, nil)
	})

	body, err := f.ro.RenderBody(t.Context(), httptest.NewRecorder(), request, RenderASTOptions{Template: tmpl, PageID: "p"})
	require.NoError(t, err)
	require.NoError(t, body.Failed)

	page, err := f.renderWithBody(t, tmpl, body, false)
	require.NoError(t, err)
	assert.Contains(t, page.body, `id="icon-a"`)
	assert.Nil(t, body.Session, "RenderAST releases the body")
}

func TestRenderBody_FailPartialDiscardsTheBodyAndReportsTheFailure(t *testing.T) {
	partialErr := errors.New("partial failed")
	f := newDirectBodyFixture()
	empty := f.render(t, nil, false)

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/direct", nil)
	tmpl := directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.Buf = append(ec.Buf, "<main>"...)
		ec.Nodes([]*ast_domain.TemplateNode{svgIsland()}, nil)
		ec.FailPartial(partialErr)
	})
	body, err := f.ro.RenderBody(t.Context(), httptest.NewRecorder(), request, RenderASTOptions{Template: tmpl, PageID: "p"})
	require.NoError(t, err)
	require.ErrorIs(t, body.Failed, partialErr)

	failed, err := f.renderWithBody(t, tmpl, body, false)
	require.NoError(t, err)
	assert.Equal(t, empty, failed)
	assert.NotContains(t, failed.body, "icon-a", "the failed body's symbols are dropped")
}

func TestRenderAST_AbortedBodyReturnsTheError(t *testing.T) {
	abortErr := errors.New("island failed")
	f := newDirectBodyFixture()
	resource := &heldResourceProbe{}
	tmpl := directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.Buf = append(ec.Buf, "<main>"...)
		ec.Abort(abortErr)
	})
	require.NoError(t, tmpl.HoldUntilRelease(resource))

	page, err := f.renderWithBody(t, tmpl, nil, false)

	require.ErrorIs(t, err, abortErr)
	assert.Empty(t, page.body, "nothing is written for an aborted body")
	assert.Equal(t, 1, resource.releases, "the template is released on error")
}

func TestRenderAST_ReleasesTheHeldResourceOnlyAfterTheBody(t *testing.T) {
	f := newDirectBodyFixture()
	resource := &heldResourceProbe{}
	var releasedDuringBody int
	tmpl := directTemplate(func(ec *ast_domain.DirectEmitContext) {
		releasedDuringBody = resource.releases
		ec.Buf = append(ec.Buf, "<p></p>"...)
	})
	require.NoError(t, tmpl.HoldUntilRelease(resource))

	f.render(t, tmpl, false)

	assert.Zero(t, releasedDuringBody, "the body reads held state")
	assert.Equal(t, 1, resource.releases, "RenderAST releases the template and its hold")
}

func TestRenderASTToString_RefusesADirectBody(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()
	_, err := ro.RenderASTToString(t.Context(), RenderASTToStringOptions{
		Template: directTemplate(func(*ast_domain.DirectEmitContext) {}),
	})
	require.ErrorIs(t, err, ast_domain.ErrDirectBodyNotSerialisable)
}

func TestRenderDirectBodyToString_RendersBodyAndReleasesTemplate(t *testing.T) {
	t.Parallel()

	ro := NewTestOrchestratorBuilder().Build()
	resource := &heldResourceProbe{}
	tmpl := directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.Buf = append(ec.Buf, `<div data-layout-id="box">hello</div>`...)
	})
	require.NoError(t, tmpl.HoldUntilRelease(resource))

	htmlOut, err := ro.RenderDirectBodyToString(t.Context(), tmpl, "pages/main.pk")
	require.NoError(t, err)
	assert.Equal(t, `<div data-layout-id="box">hello</div>`, htmlOut)
	assert.Equal(t, 1, resource.releases)

	_, missingErr := ro.RenderDirectBodyToString(t.Context(), &ast_domain.TemplateAST{}, "pages/tree.pk")
	require.ErrorIs(t, missingErr, errNoDirectBody)

	partialErr := errors.New("partial boom")
	failedTmpl := directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.FailPartial(partialErr)
	})
	_, failErr := ro.RenderDirectBodyToString(t.Context(), failedTmpl, "pages/fail.pk")
	require.ErrorIs(t, failErr, partialErr)
}

func TestRenderAST_ThreeSegmentDeliveryUsesDirectPageWriter(t *testing.T) {
	t.Parallel()

	f := newDirectBodyFixture()
	writer := &recordingWholePageWriter{ResponseRecorder: httptest.NewRecorder()}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/direct", nil)

	tmpl := directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.RegisterSVGSymbols([]ast_domain.SVGSymbolRef{{
			AssetID:      "static-icon",
			EscapedID:    "static-icon",
			SymbolMarkup: `<symbol id="static-icon"><path d="M0 0"/></symbol>`,
		}})
		ec.Buf = append(ec.Buf, `<main><svg><use href="#static-icon"></use></svg><form`...)
		ec.WriteCSRFAttrs()
		ec.Buf = append(ec.Buf, `></form></main>`...)
	})

	err := f.ro.RenderAST(t.Context(), writer, writer, request, RenderASTOptions{
		Template:   tmpl,
		Metadata:   directBodyMetadata(),
		PageID:     "pages/direct.pk",
		IsFragment: false,
	})
	require.NoError(t, err)
	assert.True(t, writer.called, "directPageWriter.WriteWholePage must be used for three-segment delivery")
	assert.Zero(t, writer.statusCode)
	assert.Equal(t, http.StatusOK, writer.Code)
	assert.Contains(t, writer.headerSeg, "<!DOCTYPE html>")
	assert.Contains(t, writer.bodySeg, `data-csrf-ephemeral-token="test-ephemeral-token"`)
	assert.Contains(t, writer.footerSeg, `<symbol id="static-icon">`)
	assert.Empty(t, writer.Header().Get("Content-Length"), "directPageWriter skips allocating a throwaway Content-Length header")
}

func TestRenderAST_ThreeSegmentDeliveryPreservesPreWrittenStatus(t *testing.T) {
	t.Parallel()

	f := newDirectBodyFixture()
	writer := &recordingWholePageWriter{ResponseRecorder: httptest.NewRecorder()}
	writer.WriteHeader(http.StatusNotFound)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/missing", nil)

	tmpl := directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.Buf = append(ec.Buf, `<main>not found</main>`...)
	})

	err := f.ro.RenderAST(t.Context(), writer, writer, request, RenderASTOptions{
		Template:   tmpl,
		Metadata:   directBodyMetadata(),
		PageID:     "pages/!404.pk",
		IsFragment: false,
	})
	require.NoError(t, err)
	assert.True(t, writer.called)
	assert.Zero(t, writer.statusCode)
	assert.Equal(t, http.StatusNotFound, writer.Code, "pre-written 404 status must be preserved")
	assert.Contains(t, writer.bodySeg, "<main>not found</main>")
}

func TestRenderAST_ResolveLocaleHrefHonoursLangOverride(t *testing.T) {
	t.Parallel()

	f := newDirectBodyFixture()
	writer := &recordingWholePageWriter{ResponseRecorder: httptest.NewRecorder()}
	pikoCtx := &daemon_dto.PikoRequestCtx{Locale: "en"}
	reqCtx := daemon_dto.WithPikoRequestCtx(t.Context(), pikoCtx)
	request := httptest.NewRequestWithContext(reqCtx, http.MethodGet, "/en/home", nil)
	siteConfig := &config.WebsiteConfig{
		I18n: config.I18nConfig{
			DefaultLocale: "en",
			Strategy:      "prefix",
			Locales:       []string{"en", "fr"},
		},
	}

	tmpl := directTemplate(func(ec *ast_domain.DirectEmitContext) {
		defaultHref := ec.ResolveLocaleHref("/about", "", false)
		overrideHref := ec.ResolveLocaleHref("/about", "fr", true)
		ec.Buf = append(ec.Buf, `<a href="`...)
		ec.Buf = ast_domain.AppendHTMLEscaped(ec.Buf, defaultHref)
		ec.Buf = append(ec.Buf, `"></a><a href="`...)
		ec.Buf = ast_domain.AppendHTMLEscaped(ec.Buf, overrideHref)
		ec.Buf = append(ec.Buf, `"></a>`...)
	})

	err := f.ro.RenderAST(reqCtx, writer, writer, request, RenderASTOptions{
		Template:   tmpl,
		Metadata:   directBodyMetadata(),
		PageID:     "pages/home.pk",
		IsFragment: false,
		SiteConfig: siteConfig,
	})
	require.NoError(t, err)
	assert.Equal(t, `<a href="/en/about"></a><a href="/fr/about"></a>`, writer.bodySeg)
}

func TestRenderBody_PreservesDirectBodyDiagnostics(t *testing.T) {
	t.Parallel()

	f := newDirectBodyFixture()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/diag", nil)
	wantDiag := &pagecontract_dto.RuntimeDiagnostic{
		Code:     "W123",
		Message:  "something warned",
		Severity: pagecontract_dto.Warning,
	}

	tmpl := directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.Diagnostics = append(ec.Diagnostics, wantDiag)
		ec.Buf = append(ec.Buf, "<p>ok</p>"...)
	})

	body, err := f.ro.RenderBody(t.Context(), recorder, request, RenderASTOptions{
		Template: tmpl,
		Metadata: directBodyMetadata(),
		PageID:   "pages/diag.pk",
	})
	require.NoError(t, err)
	defer body.Release()
	require.Len(t, body.Diagnostics, 1)
	assert.Same(t, wantDiag, body.Diagnostics[0])
}

func TestRenderAST_RegisterSVGSymbolDeduplicatesAndPreservesOrder(t *testing.T) {
	t.Parallel()

	f := newDirectBodyFixture()
	writer := &recordingWholePageWriter{ResponseRecorder: httptest.NewRecorder()}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/svg-single", nil)

	first := ast_domain.SVGSymbolRef{
		AssetID:      "star-fill",
		EscapedID:    "star-fill",
		SymbolMarkup: `<symbol id="star-fill"><path d="M1 1"/></symbol>`,
	}
	second := ast_domain.SVGSymbolRef{
		AssetID:      "star-empty",
		EscapedID:    "star-empty",
		SymbolMarkup: `<symbol id="star-empty"><path d="M2 2"/></symbol>`,
	}

	tmpl := directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.RegisterSVGSymbol(first)
		ec.RegisterSVGSymbol(first)
		ec.RegisterSVGSymbol(second)
		ec.RegisterSVGSymbol(first)
		ec.Buf = append(ec.Buf, `<main><svg><use href="#star-fill"></use></svg><svg><use href="#star-empty"></use></svg></main>`...)
	})

	err := f.ro.RenderAST(t.Context(), writer, writer, request, RenderASTOptions{
		Template:   tmpl,
		Metadata:   directBodyMetadata(),
		PageID:     "pages/svg_single.pk",
		IsFragment: false,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, bytes.Count([]byte(writer.footerSeg), []byte(`<symbol id="star-fill">`)))
	assert.Equal(t, 1, bytes.Count([]byte(writer.footerSeg), []byte(`<symbol id="star-empty">`)))
	assert.Less(t, bytes.Index([]byte(writer.footerSeg), []byte(`star-fill`)), bytes.Index([]byte(writer.footerSeg), []byte(`star-empty`)))

	writer2 := &recordingWholePageWriter{ResponseRecorder: httptest.NewRecorder()}
	tmpl2 := directTemplate(func(ec *ast_domain.DirectEmitContext) {
		ec.RegisterSVGSymbol(first)
		ec.RegisterSVGSymbol(second)
		ec.Buf = append(ec.Buf, `<main><svg><use href="#star-fill"></use></svg><svg><use href="#star-empty"></use></svg></main>`...)
	})
	err = f.ro.RenderAST(t.Context(), writer2, writer2, request, RenderASTOptions{
		Template:   tmpl2,
		Metadata:   directBodyMetadata(),
		PageID:     "pages/svg_single.pk",
		IsFragment: false,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, bytes.Count([]byte(writer2.footerSeg), []byte(`<symbol id="star-fill">`)))
	assert.Equal(t, 1, bytes.Count([]byte(writer2.footerSeg), []byte(`<symbol id="star-empty">`)))
}

func TestRenderDirectBody_ZeroAllocsAndTemplateNilRenderAST(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()
	writer := &discardWholePageWriter{header: make(http.Header)}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/direct", nil)
	request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), &daemon_dto.PikoRequestCtx{
		CSPToken: "dGVzdC1jc3AtdG9rZW4=",
	}))
	meta := &templater_dto.InternalMetadata{Title: "Zero"}

	body, err := renderDirectBody(t.Context(), ro, writer, request, RenderASTOptions{
		PageID: "pages/direct.pk",
	}, func(ec *ast_domain.DirectEmitContext) error {
		ec.Buf = append(ec.Buf, "<main>Zero</main>"...)
		return nil
	})
	require.NoError(t, err)
	require.NotNil(t, body)

	var capture bytes.Buffer
	err = ro.RenderAST(t.Context(), &capture, httptest.NewRecorder(), request, RenderASTOptions{
		Template:   nil,
		Metadata:   meta,
		Body:       body,
		PageID:     "pages/direct.pk",
		IsFragment: true,
	})
	require.NoError(t, err)
	assert.Contains(t, capture.String(), "<main>Zero</main>")

	ctx := t.Context()
	options := RenderASTOptions{
		Template:   nil,
		Metadata:   meta,
		PageID:     "pages/direct.pk",
		IsFragment: true,
	}
	renderBody := func(emitContext *ast_domain.DirectEmitContext) error {
		emitContext.Buf = append(emitContext.Buf, "<main>Zero</main>"...)
		return nil
	}
	var cycleErr error
	renderCycle := func() {
		renderedBody, bodyErr := renderDirectBody(ctx, ro, writer, request, options, renderBody)
		if bodyErr != nil {
			cycleErr = bodyErr
			return
		}
		renderOptions := options
		renderOptions.Body = renderedBody
		if renderErr := ro.RenderAST(ctx, writer, writer, request, renderOptions); renderErr != nil {
			cycleErr = renderErr
		}
	}

	renderCycle()
	require.NoError(t, cycleErr)

	allocbudget.SkipIfUnmeasurable(t)
	allocs := testing.AllocsPerRun(50, renderCycle)
	require.NoError(t, cycleErr)
	assert.Zero(t, allocs, "BeginDirectBody, FinishDirectBody and RenderAST with Template: nil must allocate 0 objects per run")
}

func TestBeginFinishDirectBody_Outcomes(t *testing.T) {
	t.Parallel()

	t.Run("FailPartial", func(t *testing.T) {
		t.Parallel()
		f := newDirectBodyFixture()
		partialErr := errors.New("partial failed")
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/direct", nil)
		ec, body, err := f.ro.BeginDirectBody(t.Context(), httptest.NewRecorder(), request, RenderASTOptions{PageID: "p"})
		require.NoError(t, err)

		ec.Buf = append(ec.Buf, "<main>"...)
		ec.FailPartial(partialErr)
		require.NoError(t, f.ro.FinishDirectBody(t.Context(), body, "p"))
		require.ErrorIs(t, body.Failed, partialErr)
		body.Release()
	})

	t.Run("Abort", func(t *testing.T) {
		t.Parallel()
		f := newDirectBodyFixture()
		abortErr := errors.New("abort failed")
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/direct", nil)
		ec, body, err := f.ro.BeginDirectBody(t.Context(), httptest.NewRecorder(), request, RenderASTOptions{PageID: "p"})
		require.NoError(t, err)

		ec.Abort(abortErr)
		err = f.ro.FinishDirectBody(t.Context(), body, "p")
		require.ErrorIs(t, err, abortErr)
	})

	t.Run("RunFnErrorReleasesCarrier", func(t *testing.T) {
		t.Parallel()
		f := newDirectBodyFixture()
		sentinel := errors.New("callback error")
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/direct", nil)
		body, err := renderDirectBody(t.Context(), f.ro, httptest.NewRecorder(), request, RenderASTOptions{PageID: "p"}, func(*ast_domain.DirectEmitContext) error {
			return sentinel
		})
		require.ErrorIs(t, err, sentinel)
		assert.Nil(t, body)
	})
}

func TestRequestRenderCarrier_RegisterSVGSymbolTransitionsToMapAtThreshold(t *testing.T) {
	t.Parallel()

	f := newDirectBodyFixture()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/icons", nil)
	ec, body, err := f.ro.BeginDirectBody(t.Context(), httptest.NewRecorder(), request, RenderASTOptions{PageID: "pages/icons.pk"})
	require.NoError(t, err)
	defer body.Release()

	carrier := bodyCarrierOf(body)
	require.NotNil(t, carrier)
	carrier.renderCtx.svgSymbolSeen = nil

	for index := range svgSymbolLinearScanLimit {
		id := "icon-" + strconv.Itoa(index)
		ec.RegisterSVGSymbol(ast_domain.SVGSymbolRef{
			AssetID:      id,
			EscapedID:    id,
			SymbolMarkup: `<symbol id="` + id + `"></symbol>`,
		})
	}
	assert.Len(t, carrier.renderCtx.requiredSvgSymbols, svgSymbolLinearScanLimit)
	assert.Nil(t, carrier.renderCtx.svgSymbolSeen, "linear scan below threshold must stay zero-alloc")

	const totalIcons = 64
	for index := range totalIcons {
		id := "icon-" + strconv.Itoa(index)
		ec.RegisterSVGSymbol(ast_domain.SVGSymbolRef{
			AssetID:      id,
			EscapedID:    id,
			SymbolMarkup: `<symbol id="` + id + `"></symbol>`,
		})
	}
	for index := totalIcons - 1; index >= 0; index-- {
		id := "icon-" + strconv.Itoa(index)
		ec.RegisterSVGSymbol(ast_domain.SVGSymbolRef{
			AssetID:      id,
			EscapedID:    id,
			SymbolMarkup: `<symbol id="` + id + `"></symbol>`,
		})
	}

	require.NotNil(t, carrier.renderCtx.svgSymbolSeen)
	require.Len(t, carrier.renderCtx.requiredSvgSymbols, totalIcons)
	assert.Len(t, carrier.renderCtx.svgSymbolSeen, totalIcons)
	for index := range totalIcons {
		assert.Equal(t, "icon-"+strconv.Itoa(index), carrier.renderCtx.requiredSvgSymbols[index].id)
	}
}

func TestRequestRenderCarrier_ResetForRedirectClearsPerHopStateOnly(t *testing.T) {
	t.Parallel()

	f := newDirectBodyFixture()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/hop0", nil)
	ec, body, err := f.ro.BeginDirectBody(t.Context(), recorder, request, RenderASTOptions{PageID: "pages/hop0.pk"})
	require.NoError(t, err)
	defer body.Release()

	carrier := bodyCarrierOf(body)
	require.NotNil(t, carrier)

	for index := range svgSymbolLinearScanLimit + 4 {
		id := "hop0-icon-" + strconv.Itoa(index)
		ec.RegisterSVGSymbol(ast_domain.SVGSymbolRef{
			AssetID:      id,
			EscapedID:    id,
			SymbolMarkup: `<symbol id="` + id + `"></symbol>`,
		})
	}
	carrier.renderCtx.collectedCaptchaScripts = map[string]*captchaScriptInfo{
		"turnstile": {InitScriptArtefactID: "captcha/init-turnstile.js"},
	}
	carrier.renderCtx.collectedLinkHeaders = append(carrier.renderCtx.collectedLinkHeaders, render_dto.LinkHeader{URL: "/a.css", Rel: "preload"})
	carrier.renderCtx.linkHeaderSet = map[linkHeaderKey]struct{}{{URL: "/a.css", Rel: "preload"}: {}}
	carrier.renderCtx.diagnostics.AddWarning("hop0", "stale warning", nil)
	_ = carrier.ensureWriter()
	require.NotNil(t, carrier.qw)

	ec.Buf = append(ec.Buf, "<stale-hop0/>"...)
	ec.Diagnostics = append(ec.Diagnostics, &pagecontract_dto.RuntimeDiagnostic{Code: "W001", Message: "hop0 diag"})
	ec.FailPartial(errors.New("hop0 partial error"))

	ec.ResetForRedirect()

	assert.Empty(t, ec.Buf)
	assert.Empty(t, ec.Diagnostics)
	failed, aborted := ec.Outcome()
	assert.NoError(t, failed)
	assert.NoError(t, aborted)

	assert.Nil(t, carrier.qw, "lazily acquired qt.Writer must be released on redirect")
	assert.Empty(t, carrier.renderCtx.requiredSvgSymbols)
	assert.Empty(t, carrier.renderCtx.svgSymbolSeen)
	assert.Empty(t, carrier.renderCtx.collectedCaptchaScripts)
	assert.Empty(t, carrier.renderCtx.collectedLinkHeaders)
	assert.Empty(t, carrier.renderCtx.linkHeaderSet)
	assert.Empty(t, carrier.renderCtx.diagnostics.Warnings)
	assert.Empty(t, carrier.renderCtx.diagnostics.Errors)

	assert.Same(t, f.ro, carrier.ro)
	assert.NotNil(t, carrier.renderCtx.originalCtx)
	assert.Equal(t, recorder, carrier.renderCtx.httpResponse)
	assert.Same(t, request, carrier.renderCtx.httpRequest)

	ec.RegisterSVGSymbol(ast_domain.SVGSymbolRef{
		AssetID:      "hop0-icon-0",
		EscapedID:    "hop0-icon-0",
		SymbolMarkup: `<symbol id="hop0-icon-0"></symbol>`,
	})
	require.Len(t, carrier.renderCtx.requiredSvgSymbols, 1)
	assert.Equal(t, "hop0-icon-0", carrier.renderCtx.requiredSvgSymbols[0].id)
}

func newLimitedBodyFixture() directBodyFixture {
	fixture := newDirectBodyFixture()
	WithMaxPageBodyBytes(testPageBodyLimit)(fixture.ro)
	return fixture
}

func TestRenderBody_FailsABodyThatPassesTheCap(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		size    int
		wantErr bool
	}{
		{name: "under the cap", size: testPageBodyLimit - 1},
		{name: "exactly at the cap", size: testPageBodyLimit},
		{name: "over the cap", size: testPageBodyLimit + 1, wantErr: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			fixture := newLimitedBodyFixture()
			content := strings.Repeat("x", testCase.size)
			template := directTemplate(func(ec *ast_domain.DirectEmitContext) {
				ec.Buf = append(ec.Buf, content...)
			})
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/limited", nil)

			body, err := fixture.ro.RenderBody(t.Context(), httptest.NewRecorder(), request, RenderASTOptions{Template: template, PageID: "pages/limited.pk"})

			if testCase.wantErr {
				require.ErrorIs(t, err, ErrPageBodyTooLarge)
				assert.Nil(t, body, "an incomplete body is never handed out")
				return
			}
			require.NoError(t, err)
			defer body.Release()
			assert.Equal(t, content, string(bodyCarrierOf(body).bodyBytes()))
		})
	}
}

func TestRenderDirectBody_FailsABodyThatPassesTheCap(t *testing.T) {
	t.Parallel()

	fixture := newLimitedBodyFixture()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/limited", nil)

	body, err := renderDirectBody(t.Context(), fixture.ro, httptest.NewRecorder(), request, RenderASTOptions{PageID: "pages/limited.pk"},
		func(ec *ast_domain.DirectEmitContext) error {
			assert.Equal(t, testPageBodyLimit, ec.MaxBodyBytes)
			ec.Buf = append(ec.Buf, strings.Repeat("y", 2*testPageBodyLimit)...)
			return nil
		})

	require.ErrorIs(t, err, ErrPageBodyTooLarge)
	assert.Contains(t, err.Error(), "pages/limited.pk")
	assert.Nil(t, body)
}

func TestRenderDirectBody_GeneratedLoopGuardStopsAtTheCap(t *testing.T) {
	t.Parallel()

	fixture := newLimitedBodyFixture()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/limited", nil)
	iterations := 0

	_, err := renderDirectBody(t.Context(), fixture.ro, httptest.NewRecorder(), request, RenderASTOptions{PageID: "pages/limited.pk"},
		func(ec *ast_domain.DirectEmitContext) error {
			buffer := ec.Buf
			for range 1000 {
				if len(buffer) > ec.MaxBodyBytes {
					break
				}
				iterations++
				buffer = append(buffer, "<li>row</li>"...)
			}
			ec.Buf = buffer
			return nil
		})

	require.ErrorIs(t, err, ErrPageBodyTooLarge)
	assert.Less(t, iterations, 10, "the loop stops soon after the body passes its cap")
}

func TestWithMaxPageBodyBytes_KeepsTheDefaultForNonPositiveLimits(t *testing.T) {
	t.Parallel()

	for _, limit := range []int{0, -1} {
		orchestrator := NewRenderOrchestrator(nil, nil, nil, nil, WithMaxPageBodyBytes(limit))
		assert.Equal(t, DefaultMaxPageBodyBytes, orchestrator.maxPageBodyBytes)
	}
}

func TestDirectEmitContext_HasNoCapUntilTheRendererSetsOne(t *testing.T) {
	t.Parallel()

	emitContext := ast_domain.NewDirectEmitContext(nil, nil, false)
	assert.Equal(t, math.MaxInt, emitContext.MaxBodyBytes)
	assert.False(t, emitContext.BodyExceedsLimit())

	emitContext.MaxBodyBytes = 1
	emitContext.Buf = append(emitContext.Buf, "ab"...)
	assert.True(t, emitContext.BodyExceedsLimit())

	emitContext.Reset()
	assert.Equal(t, math.MaxInt, emitContext.MaxBodyBytes)
}
