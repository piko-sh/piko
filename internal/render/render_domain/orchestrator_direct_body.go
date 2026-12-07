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
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sync"

	qt "github.com/valyala/quicktemplate"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/render/render_dto"
)

const (
	// bodyBufferInitialCapacity is the starting capacity for pooled body byte slices.
	bodyBufferInitialCapacity = 32 * 1024

	// bodyBufferMaxRetainedCapacity caps the capacity of a body buffer kept in the pool; a
	// larger buffer is dropped on release.
	bodyBufferMaxRetainedCapacity = 1 << 20

	// shellBufferInitialCapacity is the starting capacity for pooled page shell byte slices
	// that hold <head> and <footer> segments.
	shellBufferInitialCapacity = 8 * 1024

	// shellBufferMaxRetainedCapacity caps the shell buffer capacity kept in the pool; a
	// larger buffer is dropped on release.
	shellBufferMaxRetainedCapacity = 64 << 10

	// DefaultMaxPageBodyBytes is the default cap on a compiled page body, 256 MiB. It is far
	// above any real page and only stops a runaway loop from exhausting memory.
	DefaultMaxPageBodyBytes = 256 << 20
)

var (
	// errNoDirectBody reports a RenderBody call for a template without a DirectBody.
	errNoDirectBody = errors.New("template has no compiled DirectBody")

	// errForeignRenderedBody reports a rendered body that was released or was made by
	// another renderer.
	errForeignRenderedBody = errors.New("rendered body was released or was not made by this renderer")

	// ErrPageBodyTooLarge reports a compiled page body that grew past the renderer's
	// MaxPageBodyBytes cap. The body is incomplete, so it is never sent.
	ErrPageBodyTooLarge = errors.New("page body exceeds the maximum size")

	// requestRenderCarrierPool reuses coalesced per-request render carriers across
	// RenderBody and RenderAST calls so a page render performs one pool checkout instead of
	// separate checkouts for body session, render context, and shell buffer.
	requestRenderCarrierPool = sync.Pool{
		New: func() any {
			return newRequestRenderCarrier()
		},
	}

	_ ast_domain.DirectHoleResolver = (*requestRenderCarrier)(nil)

	_ render_dto.RenderedBodySession = (*requestRenderCarrier)(nil)
)

// bodySliceWriter adapts a *[]byte to io.Writer so quicktemplate writers used by cold
// tree holes append directly into a byte slice.
type bodySliceWriter struct {
	// buffer points to the active byte slice (typically &carrier.emit.Buf or
	// &carrier.bodyBuffer).
	buffer *[]byte
}

// Write appends data directly to the target byte slice.
//
// Takes data ([]byte) which is the chunk to append.
//
// Returns int which is len(data).
// Returns error which is always nil.
func (w *bodySliceWriter) Write(data []byte) (int, error) {
	*w.buffer = append(*w.buffer, data...)
	return len(data), nil
}

// requestRenderCarrier holds pooled state and HTML buffers for a request.
type requestRenderCarrier struct {
	// ro is the orchestrator whose element code cold holes use.
	ro *RenderOrchestrator

	// qw writes into sliceWriter lazily when a cold hole (Nodes, SVGHole) or tree render
	// runs.
	qw *qt.Writer

	// sliceWriter adapts &emit.Buf (or &bodyBuffer) to io.Writer for lazy qt.Writer
	// creation.
	sliceWriter bodySliceWriter

	// body is the handle returned to RenderBody callers. Its Session points back here.
	body render_dto.RenderedBody

	// bodyBuffer retains the reusable backing byte slice for rendered body bytes across
	// pooled requests.
	bodyBuffer []byte

	// shellBuffer retains the reusable backing byte slice for <head> and <footer> shell
	// bytes across pooled requests.
	shellBuffer []byte

	// emit is the context passed to the compiled DirectBody. It lives inline here so it does
	// not escape separately on every request.
	emit ast_domain.DirectEmitContext

	// renderCtx is the per-request renderContext embedded inline so RenderBody and RenderAST
	// share one pooled allocation. Placed after pointer-heavy fields so its non-pointer
	// mutex/flag tail stays out of the GC pointer prefix.
	renderCtx renderContext

	// inUseByRenderAST reports that RenderAST took ownership of this carrier from a
	// RenderedBody, so ReleaseBody leaves the carrier alive until RenderAST calls release.
	inUseByRenderAST bool

	// released guards idempotent return to requestRenderCarrierPool.
	released bool
}

// RenderBody renders a compiled body before the page shell.
//
// A failed partial empties the body, drops registered SVG symbols and captcha scripts,
// and sets RenderedBody.Failed. The caller can fail the page before writing the shell.
// RenderAST takes ownership of the template when called.
//
// Takes response (http.ResponseWriter) which receives any CSRF cookie.
// Takes request (*http.Request) which supplies the render context.
// Takes options (RenderASTOptions) which names the page and supplies its template.
//
// Returns *render_dto.RenderedBody which must be passed to RenderAST or released.
// Returns error when the body is missing, exceeds its limit or aborts, or when the
// request is cancelled.
func (ro *RenderOrchestrator) RenderBody(
	ctx context.Context,
	response http.ResponseWriter,
	request *http.Request,
	options RenderASTOptions,
) (*render_dto.RenderedBody, error) {
	if options.Template == nil || options.Template.DirectBody == nil {
		return nil, fmt.Errorf("rendering body of page %s: %w", options.PageID, errNoDirectBody)
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("rendering cancelled for page %s: %w", options.PageID, context.Cause(ctx))
	}

	carrier := acquireRequestRenderCarrier()
	carrier.ro = ro
	ro.initRenderContext(ctx, &carrier.renderCtx, options.PageID, response, request, options.SiteConfig)
	carrier.emit = ast_domain.NewDirectEmitContext(carrier.ensureBodyBuffer()[:0], carrier, carrier.renderCtx.stripHTMLComments)
	carrier.emit.MaxBodyBytes = ro.pageBodyCap()
	carrier.sliceWriter.buffer = &carrier.emit.Buf

	options.Template.WriteDirectBody(&carrier.emit)
	carrier.bodyBuffer = carrier.emit.Buf

	failed, aborted := carrier.emit.Outcome()
	if aborted != nil {
		carrier.release()
		return nil, fmt.Errorf("rendering body of page %s: %w", options.PageID, aborted)
	}
	if err := carrier.oversizedBodyError(options.PageID); err != nil {
		return nil, err
	}
	if failed != nil {
		carrier.discardBody(ctx, options.PageID, failed)
	}

	carrier.body = render_dto.RenderedBody{
		Session:     carrier,
		Failed:      failed,
		Diagnostics: carrier.emit.Diagnostics,
	}
	return &carrier.body, nil
}

// RenderDirectBodyToString renders the compiled body without a document shell. It takes
// ownership of template and returns it to the pool on success or error.
//
// Takes template (*ast_domain.TemplateAST) which carries the compiled DirectBody.
// Takes pageID (string) which names the page for diagnostics and errors.
//
// Returns string which holds the rendered body HTML.
// Returns error when template has no DirectBody, the request was cancelled, or body
// rendering failed or aborted.
func (ro *RenderOrchestrator) RenderDirectBodyToString(
	ctx context.Context,
	template *ast_domain.TemplateAST,
	pageID string,
) (string, error) {
	body, err := ro.RenderBody(ctx, nil, nil, RenderASTOptions{
		Template:   template,
		Metadata:   nil,
		SiteConfig: nil,
		ProbeData:  nil,
		Body:       nil,
		PageID:     pageID,
		Styling:    "",
		IsFragment: false,
	})
	if template != nil {
		ast_domain.PutTree(template)
	}
	if err != nil {
		return "", err
	}
	defer body.Release()
	if body.Failed != nil {
		return "", fmt.Errorf("rendering direct body for %s: %w", pageID, body.Failed)
	}
	carrier := bodyCarrierOf(body)
	if carrier == nil {
		return "", nil
	}
	return string(carrier.bodyBytes()), nil
}

// BeginDirectBody prepares an HTML output buffer for compiled body rendering.
//
// FinishDirectBody finalises the body before RenderAST consumes it. Release the body if
// the request ends before finalisation.
//
// Takes response (http.ResponseWriter) which receives any CSRF cookie.
// Takes request (*http.Request) which supplies the render context.
// Takes options (RenderASTOptions) which names the page and supplies site configuration.
//
// Returns *ast_domain.DirectEmitContext which receives the rendered bytes.
// Returns *render_dto.RenderedBody which owns the buffer until RenderAST or Release.
// Returns error when the request context is cancelled.
func (ro *RenderOrchestrator) BeginDirectBody(
	ctx context.Context,
	response http.ResponseWriter,
	request *http.Request,
	options RenderASTOptions,
) (*ast_domain.DirectEmitContext, *render_dto.RenderedBody, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, fmt.Errorf("rendering cancelled for page %s: %w", options.PageID, context.Cause(ctx))
	}

	carrier := acquireRequestRenderCarrier()
	carrier.ro = ro
	ro.initRenderContext(ctx, &carrier.renderCtx, options.PageID, response, request, options.SiteConfig)
	carrier.emit = ast_domain.NewDirectEmitContext(carrier.ensureBodyBuffer()[:0], carrier, carrier.renderCtx.stripHTMLComments)
	carrier.emit.MaxBodyBytes = ro.pageBodyCap()
	carrier.sliceWriter.buffer = &carrier.emit.Buf
	carrier.body = render_dto.RenderedBody{Session: carrier, Failed: nil, Diagnostics: nil}
	return &carrier.emit, &carrier.body, nil
}

// FinishDirectBody finalises a body started by BeginDirectBody.
//
// A failed partial leaves the body empty and sets RenderedBody.Failed. An abort or a body
// that exceeds its size limit releases the body and returns an error.
//
// Takes body (*render_dto.RenderedBody) which was returned by BeginDirectBody.
// Takes pageID (string) which names the page for diagnostics and error messages.
//
// Returns error when the body handle is invalid, rendering aborted, or the body is too
// large.
func (*RenderOrchestrator) FinishDirectBody(
	ctx context.Context,
	body *render_dto.RenderedBody,
	pageID string,
) error {
	carrier := bodyCarrierOf(body)
	if carrier == nil || carrier.renderCtx.originalCtx == nil || carrier.inUseByRenderAST {
		return fmt.Errorf("finishing direct body of page %s: %w", pageID, errForeignRenderedBody)
	}

	carrier.bodyBuffer = carrier.emit.Buf
	failed, aborted := carrier.emit.Outcome()
	if aborted != nil {
		carrier.release()
		return fmt.Errorf("rendering body of page %s: %w", pageID, aborted)
	}
	if err := carrier.oversizedBodyError(pageID); err != nil {
		return err
	}
	if failed != nil {
		carrier.discardBody(ctx, pageID, failed)
	}
	carrier.body.Failed = failed
	carrier.body.Diagnostics = carrier.emit.Diagnostics
	return nil
}

// Nodes renders nodes through the tree path, including the piko:* transforms.
//
// Takes nodes ([]*ast_domain.TemplateNode) which are the nodes to render.
// Takes inherited ([]ast_domain.HTMLAttribute) which are the enclosing fragment's
// attributes, or nil.
//
// Returns error when a node fails to render.
func (c *requestRenderCarrier) Nodes(nodes []*ast_domain.TemplateNode, inherited []ast_domain.HTMLAttribute) error {
	ctx := c.renderCtx.originalCtx
	qw := c.ensureWriter()
	for _, node := range nodes {
		var err error
		if inherited == nil {
			err = c.ro.renderNode(ctx, node, qw, &c.renderCtx)
		} else {
			err = c.ro.renderFragmentChild(ctx, node, inherited, qw, &c.renderCtx)
		}
		if err != nil {
			return fmt.Errorf("rendering body node: %w", err)
		}
	}
	return nil
}

// RegisterSVGSymbol records the first static sprite symbol for each asset ID.
//
// Takes symbol (ast_domain.SVGSymbolRef) which is the symbol required by the body.
func (c *requestRenderCarrier) RegisterSVGSymbol(symbol ast_domain.SVGSymbolRef) {
	c.renderCtx.recordSVGSymbol(svgSymbolEntry{
		data:         nil,
		id:           symbol.AssetID,
		staticSymbol: symbol.SymbolMarkup,
		staticDefs:   symbol.DefsMarkup,
	})
}

// RegisterSVGSymbols records pre-built static SVG sprite symbols on the active render
// context without heap-allocating ParsedSvgData wrappers.
//
// Takes symbols ([]ast_domain.SVGSymbolRef) which are the symbols required by the body.
func (c *requestRenderCarrier) RegisterSVGSymbols(symbols []ast_domain.SVGSymbolRef) {
	for index := range symbols {
		c.RegisterSVGSymbol(symbols[index])
	}
}

// SVGHole delegates an uninlined or dynamic-miss <piko:svg> node to renderPikoSvg.
//
// Takes node (*ast_domain.TemplateNode) which is the fallback SVG node.
//
// Returns error when rendering the SVG hole fails.
func (c *requestRenderCarrier) SVGHole(node *ast_domain.TemplateNode) error {
	return renderPikoSvg(c.ro, node, c.ensureWriter(), &c.renderCtx)
}

// WriteCSRFAttrs appends request-time CSRF attributes directly onto DirectEmitContext.Buf
// without acquiring a quicktemplate writer.
func (c *requestRenderCarrier) WriteCSRFAttrs() {
	generateCSRFOnce(&c.renderCtx, "Failed to generate CSRF pair")
	if c.renderCtx.csrfError != nil || c.renderCtx.csrfPair == nil {
		return
	}
	pair := c.renderCtx.csrfPair
	buffer := c.emit.Buf
	buffer = append(buffer, ' ')
	buffer = append(buffer, csrfEphemeralAttrName...)
	buffer = append(buffer, '=', '"')
	buffer = append(buffer, pair.RawEphemeralToken...)
	buffer = append(buffer, '"', ' ')
	buffer = append(buffer, csrfActionAttrName...)
	buffer = append(buffer, '=', '"')
	buffer = append(buffer, pair.ActionToken...)
	buffer = append(buffer, '"')
	c.emit.Buf = buffer
}

// ResolveLocaleHref applies the active locale routing strategy to rawHref.
//
// Takes rawHref (string) which is the unlocalised link target.
// Takes langOverride (string) which replaces the request locale when hasLang is true.
// Takes hasLang (bool) which reports whether an explicit lang override was supplied.
//
// Returns string which is the locale-resolved href.
func (c *requestRenderCarrier) ResolveLocaleHref(rawHref, langOverride string, hasLang bool) string {
	return transformHrefForLocale(rawHref, langOverride, hasLang, &c.renderCtx)
}

// ResetForRedirect discards the previous response body, collected assets, headers and
// diagnostics while retaining the request context for the redirect target.
func (c *requestRenderCarrier) ResetForRedirect() {
	if c.qw != nil {
		qt.ReleaseWriter(c.qw)
		c.qw = nil
	}
	c.bodyBuffer = c.bodyBuffer[:0]
	c.body.Failed = nil
	c.body.Diagnostics = nil
	clear(c.renderCtx.requiredSvgSymbols)
	c.renderCtx.requiredSvgSymbols = c.renderCtx.requiredSvgSymbols[:0]
	clearMapIfNonEmpty(c.renderCtx.svgSymbolSeen)
	clearMapIfNonEmpty(c.renderCtx.collectedCaptchaScripts)
	clear(c.renderCtx.collectedLinkHeaders)
	c.renderCtx.collectedLinkHeaders = c.renderCtx.collectedLinkHeaders[:0]
	clearMapIfNonEmpty(c.renderCtx.linkHeaderSet)
	clear(c.renderCtx.diagnostics.Warnings)
	c.renderCtx.diagnostics.Warnings = c.renderCtx.diagnostics.Warnings[:0]
	clear(c.renderCtx.diagnostics.Errors)
	c.renderCtx.diagnostics.Errors = c.renderCtx.diagnostics.Errors[:0]
}

// ReleaseBody releases the carrier when RenderAST has not claimed ownership of it. When
// RenderAST owns the carrier, ReleaseBody clears the RenderedBody handle and lets
// RenderAST return the carrier once page delivery and diagnostics finish.
func (c *requestRenderCarrier) ReleaseBody() {
	c.body = render_dto.RenderedBody{Session: nil, Failed: nil, Diagnostics: nil}
	if c.inUseByRenderAST {
		return
	}
	c.release()
}

// release resets all carrier state, enforces retained capacity caps, and returns the
// carrier to requestRenderCarrierPool. It is safe to call more than once.
func (c *requestRenderCarrier) release() {
	if c.released {
		return
	}
	c.released = true

	if c.qw != nil {
		qt.ReleaseWriter(c.qw)
		c.qw = nil
	}
	c.ro = nil
	c.sliceWriter.buffer = nil
	c.body = render_dto.RenderedBody{Session: nil, Failed: nil, Diagnostics: nil}
	c.emit = ast_domain.DirectEmitContext{}
	c.inUseByRenderAST = false

	c.renderCtx.resetForPool()
	c.renderCtx.carrier = c

	if cap(c.bodyBuffer) > bodyBufferMaxRetainedCapacity {
		c.bodyBuffer = nil
	} else {
		c.bodyBuffer = c.bodyBuffer[:0]
	}

	if cap(c.shellBuffer) > shellBufferMaxRetainedCapacity {
		c.shellBuffer = nil
	} else {
		c.shellBuffer = c.shellBuffer[:0]
	}

	requestRenderCarrierPool.Put(c)
}

// pageBodyCap reports the configured limit on compiled page bodies.
//
// Returns int which is the limit in bytes, or math.MaxInt when unconfigured.
func (ro *RenderOrchestrator) pageBodyCap() int {
	if ro.maxPageBodyBytes > 0 {
		return ro.maxPageBodyBytes
	}
	return math.MaxInt
}

// oversizedBodyError releases a body that exceeds its size limit.
//
// Generated loops can stop at the limit, leaving the body incomplete.
//
// Takes pageID (string) which names the page for the error.
//
// Returns error which wraps ErrPageBodyTooLarge for oversized bodies, or nil.
func (c *requestRenderCarrier) oversizedBodyError(pageID string) error {
	if !c.emit.BodyExceedsLimit() {
		return nil
	}
	size, limit := len(c.emit.Buf), c.emit.MaxBodyBytes
	c.release()
	return fmt.Errorf("rendering body of page %s: %d bytes passed the %d byte cap: %w", pageID, size, limit, ErrPageBodyTooLarge)
}

// ensureWriter lazily acquires a quicktemplate writer bound to sliceWriter when a cold
// hole or tree render runs. Island-free DirectBody pages never acquire a quicktemplate
// writer.
//
// Returns *qt.Writer which writes to the carrier's current output slice.
func (c *requestRenderCarrier) ensureWriter() *qt.Writer {
	if c.qw == nil {
		c.qw = qt.AcquireWriter(&c.sliceWriter)
	}
	return c.qw
}

// ensureBodyBuffer returns the carrier's body slice, allocating a fresh initial buffer if
// an earlier oversized request dropped the retained slice.
//
// Returns []byte which references the carrier's body buffer.
func (c *requestRenderCarrier) ensureBodyBuffer() []byte {
	if c.bodyBuffer == nil {
		c.bodyBuffer = make([]byte, 0, bodyBufferInitialCapacity)
	}
	return c.bodyBuffer
}

// ensureShellBuffer returns the carrier's shell slice, allocating a fresh initial buffer
// if an earlier oversized request dropped the retained slice.
//
// Returns []byte which references the carrier's shell buffer.
func (c *requestRenderCarrier) ensureShellBuffer() []byte {
	if c.shellBuffer == nil {
		c.shellBuffer = make([]byte, 0, shellBufferInitialCapacity)
	}
	return c.shellBuffer
}

// bodyBytes returns the rendered body bytes currently stored in this carrier.
//
// Returns []byte which aliases the carrier's body buffer.
func (c *requestRenderCarrier) bodyBytes() []byte {
	return c.bodyBuffer
}

// discardBody empties a body whose partial failed, and forgets the SVG symbols and
// captcha scripts it registered, so nothing of the failed body can reach a response. The
// caller fails the page with the partial's error, and the router logs it, so this only
// logs at debug level.
//
// Takes pageID (string) which names the page for the log.
// Takes failed (error) which is the partial's error.
func (c *requestRenderCarrier) discardBody(ctx context.Context, pageID string, failed error) {
	c.bodyBuffer = c.bodyBuffer[:0]
	c.emit.Reset()
	c.emit.Buf = c.bodyBuffer
	clear(c.renderCtx.requiredSvgSymbols)
	c.renderCtx.requiredSvgSymbols = c.renderCtx.requiredSvgSymbols[:0]
	clearMapIfNonEmpty(c.renderCtx.svgSymbolSeen)
	clearMapIfNonEmpty(c.renderCtx.collectedCaptchaScripts)

	ctx, l := logger_domain.From(ctx, log)
	l.Debug(ctx, "A partial failed while the page body rendered, so the body is discarded",
		logger_domain.String("page", pageID),
		logger_domain.Error(failed))
}

// newRequestRenderCarrier allocates a fresh pooled requestRenderCarrier with initial body
// and shell slices and an embedded renderContext whose cold maps start nil.
//
// Returns *requestRenderCarrier which owns the initial render buffers.
func newRequestRenderCarrier() *requestRenderCarrier {
	carrier := &requestRenderCarrier{
		renderCtx:        newRenderContextFields(),
		emit:             ast_domain.DirectEmitContext{},
		body:             render_dto.RenderedBody{Session: nil, Failed: nil, Diagnostics: nil},
		bodyBuffer:       make([]byte, 0, bodyBufferInitialCapacity),
		shellBuffer:      make([]byte, 0, shellBufferInitialCapacity),
		ro:               nil,
		qw:               nil,
		sliceWriter:      bodySliceWriter{buffer: nil},
		inUseByRenderAST: false,
		released:         false,
	}
	carrier.renderCtx.carrier = carrier
	return carrier
}

// acquireRequestRenderCarrier takes a request render carrier from the pool.
//
// Returns *requestRenderCarrier which is reset and ready for use.
func acquireRequestRenderCarrier() *requestRenderCarrier {
	if carrier, ok := requestRenderCarrierPool.Get().(*requestRenderCarrier); ok {
		carrier.released = false
		return carrier
	}
	return newRequestRenderCarrier()
}

// bodyCarrierOf returns the carrier attached to a rendered body.
//
// Takes body (*render_dto.RenderedBody) which is the rendered body.
//
// Returns *requestRenderCarrier which is the carrier, or nil when the body was released
// or was made elsewhere.
func bodyCarrierOf(body *render_dto.RenderedBody) *requestRenderCarrier {
	if body == nil {
		return nil
	}
	carrier, ok := body.Session.(*requestRenderCarrier)
	if !ok {
		return nil
	}
	return carrier
}
