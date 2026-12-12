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

package templater_domain

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/templater/templater_dto"
)

const (
	// logFieldOriginalPath is the log field key for the original request path.
	logFieldOriginalPath = "originalPath"

	// logFieldPhase is the log field key naming the render phase (Page or Partial).
	logFieldPhase = "phase"

	// headerXRobotsTag is the HTTP header name for per-response indexing directives.
	headerXRobotsTag = "X-Robots-Tag"

	// headerSetCookie is the canonical HTTP header name for response cookies.
	headerSetCookie = "Set-Cookie"

	// errFormatBodyFailed formats a failed compiled body from the render label, the page
	// path and the cause.
	errFormatBodyFailed = "render%s: body failed for %s: %w"
)

// runnerHolder boxes the runner, an interface value, for atomic.Pointer.
type runnerHolder struct {
	// runner is the installed runner.
	runner ManifestRunnerPort
}

// pinnedRunnerKey is the context key carrying the runner PinRunner captured.
type pinnedRunnerKey struct{}

// carrierCookieBinding is the cookie accumulator a request carrier held before a render
// replaced it, kept so it can be put back afterwards.
type carrierCookieBinding struct {
	// accumulator is the previous carrier accumulator value.
	accumulator any

	// generation is the previous carrier accumulator generation.
	generation uint64
}

var (
	// errNoRunner reports a render or probe before any runner was installed.
	errNoRunner = errors.New("no manifest runner is installed")

	// internalMetaPool reuses InternalMetadata structs across renderDirect passes so passing
	// metadata to the renderer does not allocate on every request.
	internalMetaPool = sync.Pool{
		New: func() any { return new(templater_dto.InternalMetadata) },
	}
)

// templaterService provides template rendering and page probing functions. It implements
// TemplaterService and the lifecycle's RunnerInstaller port.
type templaterService struct {
	// runner holds the ManifestRunnerPort that runs page and partial templates. It is
	// swapped by SetRunner while requests are served, so every read goes through runnerFor.
	runner atomic.Pointer[runnerHolder]

	// renderer handles page and partial rendering and metadata collection.
	renderer RendererPort

	// directRenderer is renderer when it implements DirectBodyExecutor, or nil.
	directRenderer DirectBodyExecutor

	// i18nService provides translation and localisation support.
	i18nService i18n_domain.Service
}

// RenderPage renders a page template to the given writer.
//
// Takes request (RenderRequest) which bundles all values needed for rendering.
//
// Returns error when rendering fails.
func (t *templaterService) RenderPage(ctx context.Context, request RenderRequest) error {
	runner := t.runnerFor(ctx)
	if runner == nil {
		return errNoRunner
	}
	if t.directRenderer != nil {
		if directRunner, ok := runner.(DirectManifestRunnerPort); ok {
			handled, err := t.renderDirect(ctx, "Page", request, directRunner, false)
			if handled || err != nil {
				return err
			}
		}
	}
	return t.renderGeneric(ctx, "Page", request, runner.RunPage, t.renderer.RenderPage)
}

// RenderPartial renders a partial page template to the given writer.
//
// Takes request (RenderRequest) which bundles all values needed for rendering.
//
// Returns error when rendering fails.
func (t *templaterService) RenderPartial(ctx context.Context, request RenderRequest) error {
	runner := t.runnerFor(ctx)
	if runner == nil {
		return errNoRunner
	}
	if t.directRenderer != nil {
		if directRunner, ok := runner.(DirectManifestRunnerPort); ok {
			handled, err := t.renderDirect(ctx, "Partial", request, directRunner, true)
			if handled || err != nil {
				return err
			}
		}
	}
	return t.renderGeneric(ctx, "Partial", request, runner.RunPartial, t.renderer.RenderPartial)
}

// ProbePage checks whether a page template can be rendered successfully.
//
// Takes page (templater_dto.PageDefinition) which specifies the page to probe.
// Takes request (*http.Request) which provides the HTTP request context.
// Takes websiteConfig (*config.WebsiteConfig) which contains the website settings.
//
// Returns templater_dto.PageProbeResult which contains the probe outcome.
// Returns error when the probe fails.
func (t *templaterService) ProbePage(
	ctx context.Context,
	page templater_dto.PageDefinition,
	request *http.Request,
	websiteConfig *config.WebsiteConfig,
) (templater_dto.PageProbeResult, error) {
	return t.probeGeneric(ctx, "Page", page, request, websiteConfig)
}

// ProbePartial gets metadata for a partial template without rendering it.
//
// Takes partial (templater_dto.PageDefinition) which identifies the partial to probe.
// Takes request (*http.Request) which provides the HTTP request context.
// Takes websiteConfig (*config.WebsiteConfig) which specifies the website settings.
//
// Returns templater_dto.PageProbeResult which contains link headers and metadata for the
// partial.
// Returns error when the partial is not found in the manifest.
func (t *templaterService) ProbePartial(
	ctx context.Context,
	partial templater_dto.PageDefinition,
	request *http.Request,
	websiteConfig *config.WebsiteConfig,
) (templater_dto.PageProbeResult, error) {
	return t.probeGeneric(ctx, "Partial", partial, request, websiteConfig)
}

// SetRunner assigns the manifest runner used for template execution.
//
// Takes r (ManifestRunnerPort) which provides the runner implementation.
//
// Safe to call while requests are being served. A request uses the runner current when it
// starts.
func (t *templaterService) SetRunner(r ManifestRunnerPort) {
	t.runner.Store(&runnerHolder{runner: r})
}

// PinRunner preserves the request's first selected runner across probes and renders.
//
// Requests with a carrier store the runner there. Other callers receive a derived
// context.
//
// Returns context.Context which carries the runner.
func (t *templaterService) PinRunner(ctx context.Context) context.Context {
	if carrier := daemon_dto.PikoRequestCtxFromContext(ctx); carrier != nil {
		if runner := t.currentRunner(); runner != nil {
			carrier.StorePinnedRunner(runner)
		}
		return ctx
	}
	return context.WithValue(ctx, pinnedRunnerKey{}, t.currentRunner())
}

// runnerFor returns the runner pinned for the request, or the installed one.
//
// Returns ManifestRunnerPort which is nil when none was installed.
func (t *templaterService) runnerFor(ctx context.Context) ManifestRunnerPort {
	if carrier := daemon_dto.PikoRequestCtxFromContext(ctx); carrier != nil {
		if pinned, ok := carrier.PinnedRunnerValue().(ManifestRunnerPort); ok && pinned != nil {
			return pinned
		}
	}
	if pinned, ok := ctx.Value(pinnedRunnerKey{}).(ManifestRunnerPort); ok && pinned != nil {
		return pinned
	}
	return t.currentRunner()
}

// currentRunner returns the installed runner.
//
// Returns ManifestRunnerPort which is the runner SetRunner last installed, or nil.
func (t *templaterService) currentRunner() ManifestRunnerPort {
	if holder := t.runner.Load(); holder != nil {
		return holder.runner
	}
	return nil
}

// renderGeneric renders a page with the template returned by the manifest runner.
//
// A compiled DirectBody runs before the page shell so body failures leave the response
// unwritten.
//
// Takes label (string) which identifies the render operation for logging.
// Takes request (RenderRequest) which supplies the page, request and response.
// Takes run (func(context.Context, templater_dto.PageDefinition, *http.Request)
// (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error)) which
// executes the page or partial.
// Takes render (func(context.Context, RenderPageParams) error) which writes the response.
//
// Returns error when execution or rendering fails.
func (t *templaterService) renderGeneric(
	ctx context.Context,
	label string,
	request RenderRequest,
	run func(context.Context, templater_dto.PageDefinition, *http.Request) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error),
	render func(context.Context, RenderPageParams) error,
) error {
	ctx, l := logger_domain.From(ctx, log)

	cookieAccumulator := templater_dto.GetCookieAccumulator()
	runRequest, requestCarrier, previousBinding := attachCookieAccumulator(request.Request, cookieAccumulator)
	defer func() {
		restoreCookieAccumulator(requestCarrier, previousBinding)
		templater_dto.PutCookieAccumulator(cookieAccumulator)
	}()

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "Running manifest runner",
			logger_domain.String(logFieldPhase, label),
			logger_domain.String(logFieldOriginalPath, request.Page.OriginalPath))
	}
	ast, internalMeta, styling, err := run(ctx, request.Page, runRequest)

	for _, cookie := range cookieAccumulator.Drain() {
		http.SetCookie(request.Response, cookie)
	}

	if err != nil {
		releaseDirectBody(ast)
		return fmt.Errorf("render%s: run%s failed for %s: %w", label, label, request.Page.OriginalPath, err)
	}

	if hasRedirect(&internalMeta) {
		l.Trace(ctx, "Redirect detected in metadata, returning RedirectRequired",
			logger_domain.String("serverRedirect", internalMeta.ServerRedirect),
			logger_domain.String("clientRedirect", internalMeta.ClientRedirect))
		releaseDirectBody(ast)
		return &templater_dto.RedirectRequired{Metadata: internalMeta}
	}

	if ast != nil && ast.DirectBody != nil {
		return t.renderDirectBody(ctx, label, request, pageParams(request, ast, &internalMeta, styling), cookieAccumulator, render)
	}

	applyAutoLocaleHead(&internalMeta, request.AutoLocaleHead)
	applyRobotsHeader(request.Response, &internalMeta)

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "Rendering through renderer",
			logger_domain.String(logFieldPhase, label),
			logger_domain.String(logFieldOriginalPath, request.Page.OriginalPath))
	}
	return render(ctx, pageParams(request, ast, &internalMeta, styling))
}

// renderDirectBody renders a compiled body before writing its page shell.
//
// Cookies from the body are flushed before the renderer adds its CSRF cookie. If a
// partial fails, the caller receives its error and the page is left unwritten.
//
// Takes label (string) which identifies the render operation for logging.
// Takes request (RenderRequest) which supplies the page, request and response.
// Takes params (RenderPageParams) which holds the metadata and the template to release.
// Takes cookies (*templater_dto.CookieAccumulator) which collects the body's cookies.
// Takes render (func(context.Context, RenderPageParams) error) which writes the shell.
//
// Returns error when the body aborts or the shell cannot be rendered.
func (t *templaterService) renderDirectBody(
	ctx context.Context,
	label string,
	request RenderRequest,
	params RenderPageParams,
	cookies *templater_dto.CookieAccumulator,
	render func(context.Context, RenderPageParams) error,
) error {
	rendererCookies := setCookieCount(request.Response)
	body, err := t.renderer.RenderBody(ctx, params)
	if err != nil {
		flushBodyCookies(request.Response, cookies.Drain(), rendererCookies)
		ast_domain.PutTree(params.TemplateAST)
		return fmt.Errorf(errFormatBodyFailed, label, request.Page.OriginalPath, err)
	}
	params.Body = body
	if err := finishRenderedBody(ctx, request.AutoLocaleHead, params, cookies, rendererCookies); err != nil {
		return fmt.Errorf(errFormatBodyFailed, label, request.Page.OriginalPath, err)
	}
	return render(ctx, params)
}

// renderDirect runs the single-pass RenderDirect entry point straight into the renderer's
// pooled body buffer, skipping TemplateAST and body-state pool checkouts. When the target
// component does not expose RenderDirect (or needs AST caching), it releases the body
// handle and returns (false, nil) so the caller falls through to renderGeneric.
//
// Takes label (string) which identifies the render operation for logging.
// Takes request (RenderRequest) which bundles all values needed for rendering.
// Takes directRunner (DirectManifestRunnerPort) which executes RenderDirect.
// Takes isPartial (bool) which selects partial execution and rendering when true.
//
// Returns bool which reports whether the direct path handled the request.
// Returns error when execution, body finalisation, or shell rendering fails.
func (t *templaterService) renderDirect(
	ctx context.Context,
	label string,
	request RenderRequest,
	directRunner DirectManifestRunnerPort,
	isPartial bool,
) (bool, error) {
	ctx, l := logger_domain.From(ctx, log)

	cookieAccumulator := templater_dto.GetCookieAccumulator()
	runRequest, requestCarrier, previousBinding := attachCookieAccumulator(request.Request, cookieAccumulator)
	defer func() {
		restoreCookieAccumulator(requestCarrier, previousBinding)
		templater_dto.PutCookieAccumulator(cookieAccumulator)
	}()
	request.Request = runRequest

	rendererCookies := setCookieCount(request.Response)
	emitContext, body, err := t.directRenderer.BeginDirectBody(ctx, pageParams(request, nil, nil, ""))
	if err != nil {
		return true, fmt.Errorf(errFormatBodyFailed, label, request.Page.OriginalPath, err)
	}

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "Running direct manifest runner",
			logger_domain.String(logFieldPhase, label),
			logger_domain.String(logFieldOriginalPath, request.Page.OriginalPath))
	}

	meta := acquireInternalMetadata()
	defer releaseInternalMetadata(meta)

	var styling string
	var handled bool
	var runErr error
	*meta, styling, handled, runErr = invokeDirectRunner(ctx, directRunner, request.Page, runRequest, emitContext, isPartial)
	if !handled && runErr == nil {
		body.Release()
		return false, nil
	}

	if runErr != nil {
		flushBodyCookies(request.Response, cookieAccumulator.Drain(), rendererCookies)
		body.Release()
		return true, fmt.Errorf("render%s: run%s failed for %s: %w", label, label, request.Page.OriginalPath, runErr)
	}

	if hasRedirect(meta) {
		flushBodyCookies(request.Response, cookieAccumulator.Drain(), rendererCookies)
		l.Trace(ctx, "Redirect detected in metadata, returning RedirectRequired",
			logger_domain.String("serverRedirect", meta.ServerRedirect),
			logger_domain.String("clientRedirect", meta.ClientRedirect))
		body.Release()
		return true, &templater_dto.RedirectRequired{Metadata: *meta}
	}

	params := pageParams(request, nil, meta, styling)
	params.Body = body
	return true, t.finishAndRenderDirect(ctx, label, request.AutoLocaleHead, params, cookieAccumulator, rendererCookies, isPartial)
}

// finishAndRenderDirect finalises the direct body, flushes cookies, enriches metadata,
// and writes the page or partial shell around the already-rendered body bytes.
//
// Takes label (string) which identifies the render operation for errors.
// Takes autoLocaleHead (*LocaleSEOHead) which holds framework-derived locale head values.
// Takes params (RenderPageParams) which holds the rendered body, metadata, and response.
// Takes cookies (*templater_dto.CookieAccumulator) which holds response cookies.
// Takes rendererCookies (int) which is the Set-Cookie count before the direct run.
// Takes isPartial (bool) which selects partial rendering when true.
//
// Returns error when the body aborted or shell rendering fails.
func (t *templaterService) finishAndRenderDirect(
	ctx context.Context,
	label string,
	autoLocaleHead *LocaleSEOHead,
	params RenderPageParams,
	cookies *templater_dto.CookieAccumulator,
	rendererCookies int,
	isPartial bool,
) error {
	if finishErr := t.directRenderer.FinishDirectBody(ctx, params.Body, params.PageDefinition.OriginalPath); finishErr != nil {
		flushBodyCookies(params.ResponseWriter, cookies.Drain(), rendererCookies)
		return fmt.Errorf(errFormatBodyFailed, label, params.PageDefinition.OriginalPath, finishErr)
	}
	if err := finishRenderedBody(ctx, autoLocaleHead, params, cookies, rendererCookies); err != nil {
		return fmt.Errorf(errFormatBodyFailed, label, params.PageDefinition.OriginalPath, err)
	}

	if isPartial {
		return t.renderer.RenderPartial(ctx, params)
	}
	return t.renderer.RenderPage(ctx, params)
}

// probeGeneric gets page metadata and link headers without rendering the page.
//
// Takes label (string) which identifies the page type for logging.
// Takes page (templater_dto.PageDefinition) which identifies the page to probe.
// Takes request (*http.Request) which provides the HTTP request context.
// Takes websiteConfig (*config.WebsiteConfig) which specifies the website settings.
//
// Returns templater_dto.PageProbeResult which contains the link headers for the page.
// Returns error when the page is not found in the manifest.
func (t *templaterService) probeGeneric(
	ctx context.Context,
	label string,
	page templater_dto.PageDefinition,
	request *http.Request,
	websiteConfig *config.WebsiteConfig,
) (templater_dto.PageProbeResult, error) {
	ctx, l := logger_domain.From(ctx, log)

	runner := t.runnerFor(ctx)
	if runner == nil {
		return templater_dto.PageProbeResult{}, errNoRunner
	}
	entry, err := runner.GetPageEntry(ctx, page.OriginalPath)
	if err != nil {
		l.Error(ctx, label+" not found in manifest",
			logger_domain.Error(err),
			logger_domain.String(logFieldOriginalPath, page.OriginalPath))
		if errors.Is(err, os.ErrNotExist) {
			return templater_dto.PageProbeResult{}, daemon_dto.NotFound(strings.ToLower(label), page.OriginalPath)
		}
		return templater_dto.PageProbeResult{}, fmt.Errorf("probe%s: %s not found in manifest: %s", label, label, page.OriginalPath)
	}

	staticMeta := entry.GetStaticMetadata()

	linkHeaders, probeData, err := t.renderer.CollectMetadata(ctx, request, staticMeta, websiteConfig)
	if err != nil {
		l.Warn(ctx, "Failed to collect static link headers for "+label,
			logger_domain.Error(err))
	}

	return templater_dto.PageProbeResult{
		LinkHeaders: linkHeaders,
		ProbeData:   probeData,
	}, nil
}

// NewTemplaterService creates a new templater service that orchestrates template
// rendering.
//
// Takes runner (ManifestRunnerPort) which executes manifest operations.
// Takes renderer (RendererPort) which renders templates.
// Takes i18nService (i18n_domain.Service) which provides internationalisation.
//
// Returns TemplaterService which is ready for use.
func NewTemplaterService(runner ManifestRunnerPort, renderer RendererPort, i18nService i18n_domain.Service) TemplaterService {
	var directRenderer DirectBodyExecutor
	if direct, ok := renderer.(DirectBodyExecutor); ok {
		directRenderer = direct
	}
	service := &templaterService{
		runner:         atomic.Pointer[runnerHolder]{},
		renderer:       renderer,
		directRenderer: directRenderer,
		i18nService:    i18nService,
	}
	service.SetRunner(runner)
	return service
}

// pageParams builds the renderer's parameters for a page from the request and the run's
// results.
//
// Takes request (RenderRequest) which bundles the request values.
// Takes ast (*ast_domain.TemplateAST) which is the run's template.
// Takes internalMeta (*templater_dto.InternalMetadata) which is the run's metadata.
// Takes styling (string) which is the page's CSS.
//
// Returns RenderPageParams which has no rendered body.
func pageParams(
	request RenderRequest,
	ast *ast_domain.TemplateAST,
	internalMeta *templater_dto.InternalMetadata,
	styling string,
) RenderPageParams {
	return RenderPageParams{
		Writer:         request.Writer,
		ResponseWriter: request.Response,
		Request:        request.Request,
		PageDefinition: request.Page,
		TemplateAST:    ast,
		Metadata:       internalMeta,
		IsFragment:     request.IsFragment,
		Config:         request.WebsiteConfig,
		Styling:        styling,
		ProbeData:      request.ProbeData,
		Body:           nil,
	}
}

// invokeDirectRunner calls either RunPartialDirect or RunPageDirect on directRunner
// without allocating a method-value closure.
//
// Takes directRunner (DirectManifestRunnerPort) which executes RenderDirect.
// Takes page (templater_dto.PageDefinition) which identifies the component.
// Takes request (*http.Request) which carries the HTTP request context.
// Takes emitContext (*ast_domain.DirectEmitContext) which receives rendered body bytes.
// Takes isPartial (bool) which selects RunPartialDirect when true.
//
// Returns templater_dto.InternalMetadata which holds the component metadata.
// Returns string which is the component's scoped CSS.
// Returns bool which reports whether the direct path handled the component.
// Returns error when execution fails.
func invokeDirectRunner(
	ctx context.Context,
	directRunner DirectManifestRunnerPort,
	page templater_dto.PageDefinition,
	request *http.Request,
	emitContext *ast_domain.DirectEmitContext,
	isPartial bool,
) (templater_dto.InternalMetadata, string, bool, error) {
	if isPartial {
		return directRunner.RunPartialDirect(ctx, page, request, emitContext)
	}
	return directRunner.RunPageDirect(ctx, page, request, emitContext)
}

// attachCookieAccumulator binds accumulator to request without copying the request when a
// PikoRequestCtx carrier is present, falling back to context.WithValue otherwise.
//
// Takes request (*http.Request) which is the incoming HTTP request, or nil.
// Takes accumulator (*templater_dto.CookieAccumulator) which collects response cookies
// during rendering.
//
// Returns *http.Request which is either request itself or a shallow copy carrying
// accumulator.
// Returns *daemon_dto.PikoRequestCtx which is the carrier whose CookieAccumulator was
// updated, or nil.
// Returns carrierCookieBinding which is the previous carrier binding to restore on
// return.
func attachCookieAccumulator(
	request *http.Request,
	accumulator *templater_dto.CookieAccumulator,
) (*http.Request, *daemon_dto.PikoRequestCtx, carrierCookieBinding) {
	if request == nil {
		return nil, nil, carrierCookieBinding{}
	}
	if carrier := daemon_dto.PikoRequestCtxFromContext(request.Context()); carrier != nil {
		previous := carrierCookieBinding{
			accumulator: carrier.CookieAccumulator,
			generation:  carrier.CookieAccumulatorGeneration,
		}
		carrier.CookieAccumulator = accumulator
		carrier.CookieAccumulatorGeneration = accumulator.Generation()
		return request, carrier, previous
	}
	return request.WithContext(templater_dto.WithCookieAccumulator(request.Context(), accumulator)), nil, carrierCookieBinding{}
}

// restoreCookieAccumulator puts back the carrier binding that attachCookieAccumulator
// replaced. It must run before the accumulator goes back to its pool.
//
// Takes carrier (*daemon_dto.PikoRequestCtx) which is the carrier that was changed, or
// nil when the accumulator was attached through the context instead.
// Takes previous (carrierCookieBinding) which is the binding to restore.
func restoreCookieAccumulator(carrier *daemon_dto.PikoRequestCtx, previous carrierCookieBinding) {
	if carrier == nil {
		return
	}
	carrier.CookieAccumulator = previous.accumulator
	carrier.CookieAccumulatorGeneration = previous.generation
}

// releaseDirectBody releases a template with a compiled DirectBody that will not be
// rendered, so the request state it holds is returned. A tree is left as it is.
//
// Takes ast (*ast_domain.TemplateAST) which is the template, or nil.
func releaseDirectBody(ast *ast_domain.TemplateAST) {
	if ast != nil && ast.DirectBody != nil {
		ast_domain.PutTree(ast)
	}
}

// setCookieCount returns how many Set-Cookie headers the response holds.
//
// Takes response (http.ResponseWriter) which is the response, or nil.
//
// Returns int which is the number of Set-Cookie header values.
func setCookieCount(response http.ResponseWriter) int {
	if response == nil {
		return 0
	}
	return len(response.Header()[headerSetCookie])
}

// flushBodyCookies sets the cookies added while a body rendered, placing them before any
// Set-Cookie header the renderer added during the body.
//
// Takes response (http.ResponseWriter) which receives the cookies, or nil.
// Takes cookies ([]*http.Cookie) which are the body's cookies in order.
// Takes before (int) which is the Set-Cookie count before the body rendered.
func flushBodyCookies(response http.ResponseWriter, cookies []*http.Cookie, before int) {
	if response == nil || len(cookies) == 0 {
		return
	}
	header := response.Header()
	values := header[headerSetCookie]
	var rendererValues []string
	if len(values) > before {
		rendererValues = slices.Clone(values[before:])
		header[headerSetCookie] = values[:before]
	}
	for _, cookie := range cookies {
		http.SetCookie(response, cookie)
	}
	if len(rendererValues) > 0 {
		header[headerSetCookie] = append(header[headerSetCookie], rendererValues...)
	}
}

// hasRedirect checks if metadata contains any redirect directive.
//
// Takes meta (*templater_dto.InternalMetadata) which contains the page metadata to check.
//
// Returns bool which is true if ServerRedirect or ClientRedirect is set.
func hasRedirect(meta *templater_dto.InternalMetadata) bool {
	return meta.ServerRedirect != "" || meta.ClientRedirect != ""
}

// applyAutoLocaleHead fills the locale SEO head fields (language, canonical URL, and
// hreflang alternates) from the framework-derived values, but only for fields the page
// did not set itself, so a value the page assigns in its metadata still takes precedence.
//
// Takes meta (*templater_dto.InternalMetadata) which is the page metadata to enrich.
// Takes auto (*LocaleSEOHead) which holds the derived values, or nil when the page is not
// localised.
func applyAutoLocaleHead(meta *templater_dto.InternalMetadata, auto *LocaleSEOHead) {
	if auto == nil {
		return
	}
	if meta.Language == "" {
		meta.Language = auto.Language
	}
	if meta.CanonicalURL == "" {
		meta.CanonicalURL = auto.CanonicalURL
	}
	if len(meta.AlternateLinks) == 0 {
		meta.AlternateLinks = auto.AlternateLinks
	}
}

// applyRobotsHeader copies the page's robots rule into the X-Robots-Tag response header,
// so a HEAD request sees the rule without reading the body.
//
// Takes response (http.ResponseWriter) which receives the header, or nil when the caller
// renders without one.
// Takes meta (*templater_dto.InternalMetadata) which carries the page's robots rule.
func applyRobotsHeader(response http.ResponseWriter, meta *templater_dto.InternalMetadata) {
	if response == nil || meta.RobotsRule == "" {
		return
	}
	response.Header().Add(headerXRobotsTag, meta.RobotsRule)
}

// acquireInternalMetadata returns a zeroed InternalMetadata pointer from
// internalMetaPool.
//
// Returns *templater_dto.InternalMetadata which must be returned via
// releaseInternalMetadata once the render pass finishes.
func acquireInternalMetadata() *templater_dto.InternalMetadata {
	meta, ok := internalMetaPool.Get().(*templater_dto.InternalMetadata)
	if !ok {
		return new(templater_dto.InternalMetadata)
	}
	return meta
}

// releaseInternalMetadata clears every field of meta so no pointers, slices, or strings
// remain pinned in internalMetaPool, then returns meta to the pool.
//
// Takes meta (*templater_dto.InternalMetadata) which is the pooled struct to clear and
// recycle.
func releaseInternalMetadata(meta *templater_dto.InternalMetadata) {
	if meta == nil {
		return
	}
	*meta = templater_dto.InternalMetadata{}
	internalMetaPool.Put(meta)
}

// logDirectBodyDiagnostics logs any runtime diagnostics recorded during DirectBody
// execution so they are never silently dropped.
//
// Takes originalPath (string) which identifies the rendered component.
// Takes diagnostics ([]*pagecontract_dto.RuntimeDiagnostic) which are the recorded
// diagnostics.
func logDirectBodyDiagnostics(ctx context.Context, originalPath string, diagnostics []*pagecontract_dto.RuntimeDiagnostic) {
	if len(diagnostics) == 0 {
		return
	}
	ctx, l := logger_domain.From(ctx, log)

	maxSeverity, first, codes := summariseDirectBodyDiagnostics(diagnostics)
	fields := buildDirectBodyDiagnosticFields(originalPath, len(diagnostics), first, codes)
	if maxSeverity >= pagecontract_dto.Error {
		l.Error(ctx, "Error running direct body", fields...)
		return
	}
	l.Warn(ctx, "Direct body reported diagnostics", fields...)
}

// summariseDirectBodyDiagnostics extracts the highest severity, first representative
// diagnostic, and deduplicated diagnostic codes from diagnostics.
//
// Takes diagnostics ([]*pagecontract_dto.RuntimeDiagnostic) which contains the
// diagnostics in emission order.
//
// Returns pagecontract_dto.Severity which is the highest severity, or Debug when no
// diagnostics are present.
// Returns *pagecontract_dto.RuntimeDiagnostic which is the first coded diagnostic,
// otherwise the first non-nil diagnostic, or nil.
// Returns []string which lists distinct nonempty codes in emission order.
func summariseDirectBodyDiagnostics(diagnostics []*pagecontract_dto.RuntimeDiagnostic) (pagecontract_dto.Severity, *pagecontract_dto.RuntimeDiagnostic, []string) {
	maxSeverity := pagecontract_dto.Debug
	var firstCoded, firstAny *pagecontract_dto.RuntimeDiagnostic
	codes := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		if diagnostic == nil {
			continue
		}
		if firstAny == nil {
			firstAny = diagnostic
		}
		if diagnostic.Severity > maxSeverity {
			maxSeverity = diagnostic.Severity
		}
		if diagnostic.Code == "" {
			continue
		}
		if firstCoded == nil {
			firstCoded = diagnostic
		}
		if !slices.Contains(codes, diagnostic.Code) {
			codes = append(codes, diagnostic.Code)
		}
	}
	if firstCoded != nil {
		return maxSeverity, firstCoded, codes
	}
	return maxSeverity, firstAny, codes
}

// buildDirectBodyDiagnosticFields constructs structured log attributes for direct body
// diagnostics.
//
// Takes originalPath (string) which identifies the requested page.
// Takes count (int) which gives the diagnostic count.
// Takes first (*pagecontract_dto.RuntimeDiagnostic) which supplies the representative
// diagnostic.
// Takes codes ([]string) which contains the distinct diagnostic codes.
//
// Returns []logger_domain.Attr which contains the fields for logging the diagnostics.
func buildDirectBodyDiagnosticFields(
	originalPath string,
	count int,
	first *pagecontract_dto.RuntimeDiagnostic,
	codes []string,
) []logger_domain.Attr {
	fields := []logger_domain.Attr{
		logger_domain.String(logFieldOriginalPath, originalPath),
		logger_domain.Int("diagnostic_count", count),
	}
	if len(codes) > 0 {
		fields = append(fields, logger_domain.String("codes", strings.Join(codes, ",")))
	}
	if first != nil {
		fields = append(fields, logger_domain.String("first", fmt.Sprintf("%s:%d:%d: %s", first.SourcePath, first.Line, first.Column, first.Message)))
		if first.Code != "" {
			fields = append(fields, logger_domain.String("docs", ast_domain.DiagnosticDocsURL(first.Code)))
		}
	}
	return fields
}

// finishRenderedBody logs body diagnostics and flushes body cookies before renderer
// cookies.
//
// A failed partial releases the body and template and stops the render before any HTML is
// written. A successful body receives locale metadata and the robots header.
//
// Takes autoLocaleHead (*LocaleSEOHead) which supplies the locale metadata.
// Takes params (RenderPageParams) which holds the body, template, metadata and response.
// Takes cookies (*templater_dto.CookieAccumulator) which collects body cookies.
// Takes rendererCookies (int) which counts Set-Cookie headers before rendering the body.
//
// Returns error which wraps the failing partial's error, or nil when the body rendered.
func finishRenderedBody(
	ctx context.Context,
	autoLocaleHead *LocaleSEOHead,
	params RenderPageParams,
	cookies *templater_dto.CookieAccumulator,
	rendererCookies int,
) error {
	logDirectBodyDiagnostics(ctx, params.PageDefinition.OriginalPath, params.Body.Diagnostics)

	flushBodyCookies(params.ResponseWriter, cookies.Drain(), rendererCookies)

	if failed := params.Body.Failed; failed != nil {
		params.Body.Release()
		releaseDirectBody(params.TemplateAST)
		return fmt.Errorf("a partial failed: %w", failed)
	}

	applyAutoLocaleHead(params.Metadata, autoLocaleHead)
	applyRobotsHeader(params.ResponseWriter, params.Metadata)
	return nil
}
