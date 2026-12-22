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
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"syscall"

	qt "github.com/valyala/quicktemplate"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/internal/captcha/captcha_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/pml/pml_domain"
	"piko.sh/piko/internal/premailer"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/internal/security/security_domain"
	"piko.sh/piko/internal/security/security_dto"
	"piko.sh/piko/internal/templater/templater_dto"
)

const (
	// profileKeyFormat is the key for image format in profile parameters and tags.
	profileKeyFormat = "format"

	// profileKeyWidth is the key for the image width in profile parameters.
	profileKeyWidth = "width"

	// profileKeyDensity is the key for setting image density in profile parameters.
	profileKeyDensity = "density"

	// decimalBase is base 10, used when formatting numbers as strings.
	decimalBase = 10

	// tagStorageBackendID is the tag key for the storage backend ID.
	tagStorageBackendID = "storageBackendId"

	// tagType is the tag key for the image variant type.
	tagType = "type"

	// tagFileExtension is the tag name for the file extension of an output file.
	tagFileExtension = "fileExtension"

	// tagMimeType is the tag name for the MIME type of an asset variant.
	tagMimeType = "mimeType"

	// defaultStorageBackend is the storage backend used for image variant tags.
	defaultStorageBackend = "local_disk_cache"

	// defaultImageVariantType is the default type tag for image variant profiles.
	defaultImageVariantType = "image-variant"

	// defaultImageExtension is the file extension used for image variants.
	defaultImageExtension = ".img"

	// renderContextMapCapacity is the initial capacity for render context maps tracking
	// components, hints, symbols, and tags.
	renderContextMapCapacity = 16

	// renderContextCacheCapacity is the starting size for smaller render context caches such
	// as registered assets and srcset caches.
	renderContextCacheCapacity = 8

	// byteBufferInitialCapacity is the initial capacity for byte buffers used during
	// rendering.
	byteBufferInitialCapacity = 256
)

var (
	// byteBufferPool reuses byte-slice buffers to reduce allocation pressure during
	// rendering.
	byteBufferPool = sync.Pool{
		New: func() any {
			return new(make([]byte, 0, byteBufferInitialCapacity))
		},
	}

	// csrfBufPool provides reusable bytes.Buffer instances for CSRF token generation. The
	// buffer is owned by renderContext for the request duration.
	csrfBufPool = sync.Pool{
		New: func() any {
			b := &bytes.Buffer{}
			b.Grow(128)
			return b
		},
	}

	// openBracket is the pre-computed byte representation of "<".
	openBracket = []byte{'<'}

	// closeBracket is the pre-computed byte representation of ">".
	closeBracket = []byte{'>'}

	// space is the pre-computed byte representation of " ".
	space = []byte{' '}

	// quote is the pre-computed byte representation of a double-quote character.
	quote = []byte{'"'}

	// equalsQuote is the pre-computed byte representation of `="`.
	equalsQuote = []byte{'=', '"'}

	// selfClose is the pre-computed byte representation of " />".
	selfClose = []byte{' ', '/', '>'}

	// closeTagPrefix is the pre-computed byte representation of "</".
	closeTagPrefix = []byte{'<', '/'}

	// dot is the pre-computed byte representation of ".".
	dot = []byte{'.'}

	// pOnPrefix is the pre-computed byte representation of the p-on: attribute prefix.
	pOnPrefix = []byte(` p-on:`)

	// pEventPrefix is the pre-computed byte representation of the p-event: attribute prefix.
	pEventPrefix = []byte(` p-event:`)

	// pRefPrefix is the pre-computed byte representation of the p-ref attribute opening.
	pRefPrefix = []byte(` p-ref="`)

	// commentOpen is the pre-computed byte representation of "<!--".
	commentOpen = []byte("<!--")

	// commentClose is the pre-computed byte representation of "-->".
	commentClose = []byte("-->")

	// csrfEphemeralAttrName is the pre-computed byte representation of the CSRF ephemeral
	// token attribute name.
	csrfEphemeralAttrName = []byte("data-csrf-ephemeral-token")

	// csrfActionAttrName is the pre-computed byte representation of the CSRF action token
	// attribute name.
	csrfActionAttrName = []byte("data-csrf-action-token")

	// errCSRFDependenciesMissing reports that CSRF token generation was attempted without a
	// CSRF service, HTTP request, or HTTP response writer.
	errCSRFDependenciesMissing = errors.New("CSRF service, HTTP request, or HTTP response is nil")

	// renderContextPool reuses standalone renderContext instances for metadata probing,
	// email rendering, and headless rendering.
	renderContextPool = sync.Pool{
		New: func() any {
			return new(newRenderContextFields())
		},
	}
)

// RenderASTOptions contains all options for rendering an AST to HTML output. Using an
// options struct reduces the argument count and makes the API more flexible.
type RenderASTOptions struct {
	// Template is the parsed AST to render. It is returned to the pool after use.
	Template *ast_domain.TemplateAST

	// Metadata holds page details such as title, description, and canonical URL.
	Metadata *templater_dto.InternalMetadata

	// SiteConfig holds website settings for fonts and favicons; nil skips these.
	SiteConfig *config.WebsiteConfig

	// ProbeData holds pre-fetched data from the probe phase. When non-nil, RenderAST reuses
	// it instead of fetching component metadata again.
	ProbeData *render_dto.ProbeData

	// Body supplies a pre-rendered template body to RenderAST.
	//
	// RenderAST reuses the body's render context and releases it after use. When Body is
	// nil, RenderAST renders the template itself.
	Body *render_dto.RenderedBody

	// PageID identifies the page for render context and error messages.
	PageID string

	// Styling specifies the CSS styles to apply to the rendered output.
	Styling string

	// IsFragment indicates whether to render a page fragment instead of a full page.
	IsFragment bool
}

// RenderEmailOptions contains all options for rendering an email from an AST.
type RenderEmailOptions struct {
	// Template is the parsed template AST; nil uses a default template.
	Template *ast_domain.TemplateAST

	// Metadata holds the email metadata used when rendering the template.
	Metadata *templater_dto.InternalMetadata

	// PremailerOptions sets the CSS inlining settings; nil uses defaults.
	PremailerOptions *premailer.Options

	// PageID is the unique identifier for the email page to render.
	PageID string

	// Styling specifies the CSS styles to apply during email rendering.
	Styling string

	// IsPreviewMode indicates browser preview mode. When true, local image paths are
	// resolved to served asset URLs instead of CID references.
	IsPreviewMode bool
}

// linkHeaderKey identifies a link header for fast deduplication in a map. It uses URL,
// Rel, and As fields for comparison.
type linkHeaderKey struct {
	// URL is the target address from the link header.
	URL string

	// Rel is the link relation type.
	Rel string

	// As is the string form of this link header key.
	As string
}

// svgSymbolEntry pairs an SVG artefact ID with its pre-fetched data. Storing the data at
// registration time avoids a redundant cache lookup in buildSvgSpriteSheet.
type svgSymbolEntry struct {
	// data holds the pre-fetched SVG content for a registry-loaded symbol.
	data *ParsedSvgData

	// id is the artefact identifier for the SVG symbol.
	id string

	// staticSymbol holds pre-built <symbol> markup registered by StreamIR without a registry
	// lookup or ParsedSvgData allocation.
	staticSymbol string

	// staticDefs holds pre-built hoisted <defs> markup for a static symbol, if any.
	staticDefs string
}

// renderContext holds per-request state used throughout the rendering pipeline.
type renderContext struct {
	// httpResponse is the HTTP response writer used to set CSRF cookies.
	httpResponse http.ResponseWriter

	// registry provides access to component definitions and asset data.
	registry RegistryPort

	// csrfService generates CSRF token pairs to protect forms.
	csrfService security_domain.CSRFTokenService

	// csrfError holds any error from CSRF token generation; nil means success.
	csrfError error

	// originalCtx is the original request context for cancellation and deadlines.
	originalCtx context.Context

	// linkHeaderSet tracks which link headers have been added to prevent duplicates.
	linkHeaderSet map[linkHeaderKey]struct{}

	// mergedAttrsCache stores merged SVG attribute strings for fast lookups.
	mergedAttrsCache map[svgCacheKey]string

	// registeredDynamicAssets caches assets that are registered during rendering.
	registeredDynamicAssets map[string]*registry_dto.ArtefactMeta

	// srcsetCache stores precomputed srcset attribute strings for piko:img elements. The key
	// is the artefact ID and profile hash.
	srcsetCache map[srcsetCacheKey]string

	// httpRequest holds the current HTTP request, used for CSRF token generation.
	httpRequest *http.Request

	// requiredSvgSymbols tracks which SVG symbols are needed for the sprite sheet, together
	// with their pre-fetched data from the registry cache.
	requiredSvgSymbols []svgSymbolEntry

	// svgSymbolSeen indexes registered SVG symbol IDs when map-based lookup is active.
	svgSymbolSeen map[string]struct{}

	// csrfPair points to csrfPairStorage once the render needs a CSRF token pair.
	csrfPair *security_dto.CSRFPair

	// csrfBuf holds a pooled buffer for CSRF token generation. CSRFPair.ActionToken is a
	// slice into this buffer; the buffer is returned to the pool on reset.
	csrfBuf *bytes.Buffer

	// csrfPairStorage stores the token pair in the pooled render context.
	csrfPairStorage security_dto.CSRFPair

	// collectedCaptchaScripts tracks which captcha provider init scripts are needed on this
	// page, populated by renderPikoCaptcha during rendering.
	collectedCaptchaScripts map[string]*captchaScriptInfo

	// probeData holds pre-fetched data from the probe phase. When non-nil, putRenderContext
	// releases it back to the pool.
	probeData *render_dto.ProbeData

	// carrier points to the enclosing requestRenderCarrier when this renderContext is
	// embedded inside one, or nil for standalone contexts from renderContextPool.
	carrier *requestRenderCarrier

	// componentMetadata stores bulk-fetched component metadata from the preload phase so
	// buildPageAssets can reuse it without a second fetch.
	componentMetadata map[string]*render_dto.ComponentMetadata

	// defaultLocale is the site's default locale; empty means no default is set.
	defaultLocale string

	// pageID identifies the page being rendered for error messages and diagnostics.
	pageID string

	// currentLocale holds the locale for the current request; empty means not set.
	currentLocale string

	// i18nStrategy specifies how to handle localisation; empty or "disabled" means no
	// localisation, "prefix" adds the locale to URL paths.
	i18nStrategy string

	// diagnostics gathers errors and warnings found during rendering.
	diagnostics renderDiagnostics

	// frozenBuffers holds buffers that were turned into strings without copying. These
	// buffers must stay in memory until the request ends so the strings remain valid.
	frozenBuffers []*[]byte

	// collectedLinkHeaders holds Link headers for preloading resources.
	collectedLinkHeaders []render_dto.LinkHeader

	// csrfOnce guards single execution of CSRF token generation per request.
	csrfOnce sync.Once

	// muCollectedLinkHeaders protects access to collectedLinkHeaders.
	muCollectedLinkHeaders sync.Mutex

	// muDiagnostics guards the diagnostics field during concurrent writes.
	muDiagnostics sync.Mutex

	// isEmailMode indicates whether email rendering is active. When true, internal
	// attributes like p-key and partial are removed from output.
	isEmailMode bool

	// stripHTMLComments controls whether HTML comments are removed from the output.
	stripHTMLComments bool
}

// RenderOrchestrator renders template trees to HTML and resolves their components and
// assets.
type RenderOrchestrator struct {
	frameworkAssets *daemon_frontend.FrameworkAssets
	// pmlEngine transforms PML templates into HTML for email output.
	pmlEngine pml_domain.Transformer

	// registry provides access to component metadata and asset loading.
	registry RegistryPort

	// csrfService creates and validates CSRF tokens.
	csrfService security_domain.CSRFTokenService

	// captchaService provides captcha verification and rendering requirements for
	// piko:captcha elements. Nil when captcha is disabled.
	captchaService captcha_domain.CaptchaServicePort

	// dynamicAssetCache stores artefact metadata across requests, keyed by asset path.
	// Profiles are deterministic from static template attributes, so a registered artefact
	// never changes during this process's lifetime.
	dynamicAssetCache sync.Map

	// nonPipelineImageSources remembers image sources that are not asset paths, so each is
	// logged once. It is bounded, so user-controlled sources cannot grow it.
	nonPipelineImageSources *boundedmemo.Memo[string, struct{}]

	// shellCache stores the pre-baked static full-page head and footer fragments for the
	// current runtime build and frontend assets generation.
	shellCache atomic.Pointer[shellPrebake]

	// lastSiteLinks caches the last seen site config's font and favicon HTML bytes so
	// repeated page renders avoid sync.Map lookups.
	lastSiteLinks atomic.Pointer[cachedSiteLinks]

	// cssResetCSS holds the CSS reset to prepend to theme output. When empty, no CSS reset
	// is included in the generated theme CSS.
	cssResetCSS string

	// emailTheme maps CSS custom property names (without the leading "--") to the site theme
	// values, so the email premailer can resolve var() references. Nil leaves var()
	// unresolved unless the caller supplies its own theme.
	emailTheme map[string]string

	// emailBreakpoint overrides the PML responsive breakpoint for emails, for example
	// "600px". When empty, the PML default of 480px applies.
	emailBreakpoint string

	// transformSteps holds the ordered transformation steps applied during rendering.
	transformSteps []TransformationPort

	// maxPageBodyBytes caps the size of a compiled page body; a body that grows past it
	// fails with ErrPageBodyTooLarge.
	maxPageBodyBytes int

	// coreRuntimeBuild is the build of the core runtime the server sends, whose SRI hash
	// pages carry.
	coreRuntimeBuild daemon_frontend.CoreRuntimeBuild

	// stripHTMLComments controls whether HTML comments are removed from the output.
	stripHTMLComments bool

	// viewTransitionsOff turns off View Transitions for SPA navigation in every page.
	viewTransitionsOff bool
}

// RenderOrchestratorOption configures a RenderOrchestrator.
type RenderOrchestratorOption func(*RenderOrchestrator)

// NewRenderOrchestrator creates a new render orchestrator with the provided dependencies.
//
// Takes pmlEngine (pml_domain.Transformer) which handles PML transformation.
// Takes transforms ([]TransformationPort) which defines the transformation steps to
// apply.
// Takes registry (RegistryPort) which provides access to registered components.
// Takes csrfService (security_domain.CSRFTokenService) which generates CSRF tokens for
// security.
// Takes opts (...RenderOrchestratorOption) which provides optional configuration.
//
// Returns *RenderOrchestrator which is ready to orchestrate email rendering.
func NewRenderOrchestrator(
	pmlEngine pml_domain.Transformer,
	transforms []TransformationPort,
	registry RegistryPort,
	csrfService security_domain.CSRFTokenService,
	opts ...RenderOrchestratorOption,
) *RenderOrchestrator {
	ro := &RenderOrchestrator{
		pmlEngine:         pmlEngine,
		transformSteps:    transforms,
		registry:          registry,
		csrfService:       csrfService,
		captchaService:    nil,
		dynamicAssetCache: sync.Map{},
		nonPipelineImageSources: boundedmemo.New(
			boundedmemo.WithMaxEntries[string, struct{}](maxRememberedNonPipelineImageSources),
		),
		shellCache:         atomic.Pointer[shellPrebake]{},
		lastSiteLinks:      atomic.Pointer[cachedSiteLinks]{},
		cssResetCSS:        "",
		coreRuntimeBuild:   daemon_frontend.CoreRuntimeBuildDevelopment,
		maxPageBodyBytes:   DefaultMaxPageBodyBytes,
		stripHTMLComments:  false,
		viewTransitionsOff: false,
		emailTheme:         nil,
		emailBreakpoint:    "",
		frameworkAssets:    daemon_frontend.Default(),
	}
	for _, opt := range opts {
		opt(ro)
	}
	return ro
}

// RenderAST renders an AST into HTML and writes it to the provided writer. It handles
// both full pages and fragments, manages component preloading, generates SVG sprite
// sheets, and applies i18n transformations.
//
// Takes w (io.Writer) which receives the rendered HTML output.
// Takes response (http.ResponseWriter) which provides response headers and state.
// Takes request (*http.Request) which supplies request context for rendering.
// Takes opts (RenderASTOptions) which configures rendering behaviour.
//
// Returns error when rendering fails for fragments or full pages.
func (ro *RenderOrchestrator) RenderAST(
	ctx context.Context,
	w io.Writer,
	response http.ResponseWriter,
	request *http.Request,
	opts RenderASTOptions,
) error {
	metricsEnabled := renderASTDurationEnabled(ctx)
	startTime := nowIfEnabled(metricsEnabled)
	recordRenderASTCount(ctx)

	carrier, err := ro.pageRenderCarrier(ctx, response, request, &opts)
	if err != nil {
		ast_domain.PutTree(opts.Template)
		if bodyCarrier := bodyCarrierOf(opts.Body); bodyCarrier == nil || !bodyCarrier.inUseByRenderAST {
			opts.Body.Release()
		}
		recordRenderASTError(ctx)
		return err
	}

	renderCtx := &carrier.renderCtx
	prebake := ro.getShellPrebake()
	customTags := appendDevWidgetTagWhen(opts.Metadata.CustomTags, prebake.hasDevWidget)
	if opts.ProbeData != nil {
		renderCtx.probeData = opts.ProbeData
		if opts.ProbeData.ComponentMetadata != nil {
			renderCtx.componentMetadata = opts.ProbeData.ComponentMetadata
		}
	}
	if renderCtx.componentMetadata == nil {
		ro.ensureComponentMetadata(ctx, customTags, renderCtx)
	}
	pageTags, pageDeferred := ro.expandNestedComponents(ctx, customTags, deferredTags(opts.Metadata, opts.Template), renderCtx)
	shellAssets, renderErr := ro.buildPageAssets(pageTags, pageDeferred, opts.IsFragment, renderCtx)
	if renderErr != nil {
		releaseRenderInputs(opts)
	} else {
		shellAssets.prebake = prebake
		if opts.Body != nil {
			renderErr = ro.renderAndDeliverThreeSegmentPage(ctx, w, response, carrier, opts, shellAssets)
		} else {
			renderErr = ro.renderAndDeliverTreePage(ctx, w, response, carrier, opts, shellAssets)
		}
	}
	if renderErr != nil {
		carrier.release()
		recordRenderASTDuration(ctx, metricsEnabled, startTime)
		recordRenderASTError(ctx)
		return renderErr
	}

	logCollectedDiagnostics(ctx, renderCtx)
	carrier.release()
	recordRenderASTDuration(ctx, metricsEnabled, startTime)
	return nil
}

// RenderASTToPlainText converts an AST to plain text format. Use it to generate email
// plain-text alternatives.
//
// Takes templateAST (*ast_domain.TemplateAST) which is the parsed template to render.
//
// Returns string which is the plain text representation of the template.
// Returns error when the walking process fails.
func (*RenderOrchestrator) RenderASTToPlainText(
	_ context.Context,
	templateAST *ast_domain.TemplateAST,
) (string, error) {
	if templateAST == nil {
		return "", nil
	}

	walker := newPlainTextWalker()
	return walker.Walk(templateAST)
}

// RenderASTToString renders an AST to an HTML string without requiring HTTP context.
// Designed for headless rendering scenarios like WASM, testing, and static site
// generation.
//
// Unlike RenderAST:
//   - Does not require http.Request or http.ResponseWriter
//   - Skips CSRF token generation
//   - Does not collect Link headers
//   - Does not extract locale from request headers
//
// Takes opts (RenderASTToStringOptions) which configures the rendering.
//
// Returns string which contains the rendered HTML.
// Returns error when rendering fails.
func (ro *RenderOrchestrator) RenderASTToString(
	ctx context.Context,
	opts RenderASTToStringOptions,
) (string, error) {
	if opts.Template == nil {
		return "", nil
	}
	if err := opts.Template.RequireTree(); err != nil {
		return "", fmt.Errorf("rendering AST to string: %w", err)
	}

	rctx := ro.getHeadlessRenderContext(ctx)
	defer ro.putRenderContext(rctx)

	var buffer bytes.Buffer
	qw := qt.AcquireWriter(&buffer)
	defer qt.ReleaseWriter(qw)

	if opts.IncludeDocumentWrapper {
		if err := ro.renderHeadlessFullPage(ctx, qw, rctx, opts); err != nil {
			return "", fmt.Errorf("rendering headless full page: %w", err)
		}
	} else {
		if err := ro.renderASTToWriter(opts.Template, qw, rctx); err != nil {
			return "", fmt.Errorf("rendering AST: %w", err)
		}
	}

	if opts.Template != nil {
		ast_domain.PutTree(opts.Template)
	}

	return buffer.String(), nil
}

// renderAndDeliverThreeSegmentPage renders only the small <head> and <footer> shell
// segments into the carrier's shellBuffer and writes [head, body, footer] directly to w,
// avoiding copying the pre-rendered body into an intermediate page buffer.
//
// Takes w (io.Writer) which receives the rendered output.
// Takes response (http.ResponseWriter) which provides the HTTP response headers.
// Takes carrier (*requestRenderCarrier) which owns the request's render state and
// buffers.
// Takes options (RenderASTOptions) which supplies the page rendering options.
// Takes assets (pageShellAssets) which contains the assets needed to render the page.
//
// Returns error which reports a rendering or delivery failure.
func (ro *RenderOrchestrator) renderAndDeliverThreeSegmentPage(
	ctx context.Context,
	w io.Writer,
	response http.ResponseWriter,
	carrier *requestRenderCarrier,
	options RenderASTOptions,
	assets pageShellAssets,
) error {
	renderCtx := &carrier.renderCtx
	var cspAttrStack [cspTokenAttrStackSize]byte
	cspAttr := appendCSPTokenAttribute(cspAttrStack[:0], renderCtx.cspToken())

	shell := carrier.ensureShellBuffer()[:0]
	var headLen int
	if options.IsFragment {
		shell = ro.appendFragmentHeader(ctx, shell, renderCtx, options, assets.deferredHTML)
		headLen = len(shell)
		shell = ro.appendFragmentFooter(ctx, shell, renderCtx, options, assets.scriptHTML, cspAttr)
	} else {
		shell = ro.appendFullPageHeader(ctx, shell, renderCtx, options, assets, cspAttr)
		headLen = len(shell)
		shell = ro.appendFullPageFooter(ctx, shell, renderCtx, options, assets.prebake, assets.scriptHTML, cspAttr)
	}
	carrier.shellBuffer = shell

	head := shell[:headLen]
	foot := shell[headLen:]
	writeErr := writeThreeSegmentPage(w, response, head, carrier.bodyBytes(), foot)
	releaseRenderInputs(options)
	return pageWriteError(ctx, writeErr)
}

// renderAndDeliverTreePage renders a tree-based page (without a DirectBody) into the
// carrier's bodyBuffer and writes the rendered bytes to w in a single write.
//
// A failed render writes nothing, so the caller can still send a clean error page instead
// of a truncated document. A tree render cannot stop part way, so a page that grows past
// the page body cap is refused after rendering and never sent.
//
// Takes w (io.Writer) which receives the rendered output.
// Takes response (http.ResponseWriter) which provides the HTTP response headers.
// Takes carrier (*requestRenderCarrier) which owns the request's render state and
// buffers.
// Takes options (RenderASTOptions) which supplies the page rendering options.
// Takes assets (pageShellAssets) which contains the assets needed to render the page.
//
// Returns error which reports a rendering or delivery failure.
func (ro *RenderOrchestrator) renderAndDeliverTreePage(
	ctx context.Context,
	w io.Writer,
	response http.ResponseWriter,
	carrier *requestRenderCarrier,
	options RenderASTOptions,
	assets pageShellAssets,
) error {
	renderCtx := &carrier.renderCtx
	var cspAttrStack [cspTokenAttrStackSize]byte
	cspAttr := appendCSPTokenAttribute(cspAttrStack[:0], renderCtx.cspToken())

	page := carrier.ensureBodyBuffer()[:0]
	if options.IsFragment {
		page = ro.appendFragmentHeader(ctx, page, renderCtx, options, assets.deferredHTML)
	} else {
		page = ro.appendFullPageHeader(ctx, page, renderCtx, options, assets, cspAttr)
	}
	carrier.bodyBuffer = page
	carrier.sliceWriter.buffer = &carrier.bodyBuffer

	qw := carrier.ensureWriter()
	renderErr := ro.renderASTToWriter(options.Template, qw, renderCtx)
	if renderErr == nil {
		if options.IsFragment {
			carrier.bodyBuffer = ro.appendFragmentFooter(ctx, carrier.bodyBuffer, renderCtx, options, assets.scriptHTML, cspAttr)
		} else {
			carrier.bodyBuffer = ro.appendFullPageFooter(ctx, carrier.bodyBuffer, renderCtx, options, assets.prebake, assets.scriptHTML, cspAttr)
		}
	} else if options.IsFragment {
		renderErr = fmt.Errorf("streaming AST for fragment %s: %w", options.PageID, renderErr)
	} else {
		renderErr = fmt.Errorf("streaming AST for page %s: %w", options.PageID, renderErr)
	}

	releaseRenderInputs(options)
	if renderErr != nil {
		return renderErr
	}
	if limit := ro.pageBodyCap(); len(carrier.bodyBuffer) > limit {
		return fmt.Errorf("rendering page %s: %d bytes passed the %d byte cap: %w",
			options.PageID, len(carrier.bodyBuffer), limit, ErrPageBodyTooLarge)
	}
	return pageWriteError(ctx, writePageBytes(w, response, carrier.bodyBuffer))
}

// getRenderContext obtains a render context from the pool and initialises it.
//
// Takes pageID (string) which identifies the page being rendered.
// Takes response (http.ResponseWriter) which receives the rendered output.
// Takes request (*http.Request) which provides the incoming request data.
// Takes siteConfig (*config.WebsiteConfig) which provides site settings.
//
// Returns *renderContext which is ready for template rendering.
func (ro *RenderOrchestrator) getRenderContext(
	ctx context.Context,
	pageID string,
	response http.ResponseWriter,
	request *http.Request,
	siteConfig *config.WebsiteConfig,
) *renderContext {
	renderCtx, ok := renderContextPool.Get().(*renderContext)
	if !ok {
		var l *logger_domain.Logger
		ctx, l = logger_domain.From(ctx, log)
		l.Error(ctx, "renderContextPool returned unexpected type, allocating new instance")
		renderCtx = newRenderContext()
	}

	ro.initRenderContext(ctx, renderCtx, pageID, response, request, siteConfig)
	return renderCtx
}

// buildSvgSpriteSheetIfNeeded builds an SVG sprite sheet if there are any required
// symbols.
//
// Takes rctx (*renderContext) which provides the required SVG symbols.
//
// Returns string which contains the sprite sheet, or empty if none is needed.
func (ro *RenderOrchestrator) buildSvgSpriteSheetIfNeeded(
	ctx context.Context,
	rctx *renderContext,
) string {
	if len(rctx.requiredSvgSymbols) == 0 {
		return ""
	}

	ctx, l := logger_domain.From(ctx, log)
	spriteSheet, err := ro.buildSvgSpriteSheet(rctx)
	if err != nil {
		l.Error(ctx, "Failed to build SVG sprite sheet", logger_domain.Error(err))
		BuildSvgSpriteSheetErrorCount.Add(ctx, 1)
		return ""
	}
	return spriteSheet
}

// pageRenderCarrier returns the coalesced per-request render carrier for a page render. A
// page whose body was rendered ahead reuses that body's carrier with zero pool checkouts;
// a template with a DirectBody and no rendered body renders its body here first; a tree
// template acquires one fresh carrier.
//
// Takes response (http.ResponseWriter) which provides response headers and state.
// Takes request (*http.Request) which supplies request context for rendering.
// Takes options (*RenderASTOptions) which names the page; its Body is set when the body
// is rendered here.
//
// Returns *requestRenderCarrier which is owned by RenderAST until release.
// Returns error when the body aborts or the rendered body is not usable.
func (ro *RenderOrchestrator) pageRenderCarrier(
	ctx context.Context,
	response http.ResponseWriter,
	request *http.Request,
	options *RenderASTOptions,
) (*requestRenderCarrier, error) {
	if options.Body == nil {
		if options.Template == nil || options.Template.DirectBody == nil {
			carrier := acquireRequestRenderCarrier()
			carrier.ro = ro
			ro.initRenderContext(ctx, &carrier.renderCtx, options.PageID, response, request, options.SiteConfig)
			return carrier, nil
		}
		body, err := ro.RenderBody(ctx, response, request, *options)
		if err != nil {
			return nil, err
		}
		options.Body = body
	}
	carrier := bodyCarrierOf(options.Body)
	if carrier == nil || carrier.ro != ro || carrier.renderCtx.originalCtx == nil || carrier.inUseByRenderAST {
		return nil, fmt.Errorf("rendering page %s: %w", options.PageID, errForeignRenderedBody)
	}
	carrier.inUseByRenderAST = true
	return carrier, nil
}

// renderASTToWriter renders the template AST nodes to the given writer.
//
// Takes tmplAST (*ast_domain.TemplateAST) which is the parsed template to render.
// Takes qw (*qt.Writer) which is the output destination.
// Takes rctx (*renderContext) which provides the rendering state.
//
// Returns error when any node fails to render.
func (ro *RenderOrchestrator) renderASTToWriter(tmplAST *ast_domain.TemplateAST, qw *qt.Writer, rctx *renderContext) error {
	if tmplAST == nil {
		return nil
	}
	for _, node := range tmplAST.RootNodes {
		if err := ro.renderNode(rctx.originalCtx, node, qw, rctx); err != nil {
			return fmt.Errorf("rendering AST node: %w", err)
		}
	}
	return nil
}

// renderNode renders a single template node to the writer.
//
// Takes node (*ast_domain.TemplateNode) which is the AST node to render.
// Takes qw (*qt.Writer) which receives the rendered output.
// Takes rctx (*renderContext) which provides the rendering state.
//
// Returns error when the context is cancelled or element rendering fails.
func (ro *RenderOrchestrator) renderNode(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	qw *qt.Writer,
	rctx *renderContext,
) error {
	select {
	case <-rctx.originalCtx.Done():
		return fmt.Errorf("rendering cancelled for page %s: %w", rctx.pageID, rctx.originalCtx.Err())
	default:
	}

	if len(node.PrerenderedHTML) > 0 {
		return writePrerenderedHTML(node, qw, rctx)
	}

	switch node.NodeType {
	case ast_domain.NodeText:
		writeTextNode(node, qw)

	case ast_domain.NodeElement:
		return ro.renderElement(ctx, node, qw, rctx, nil)

	case ast_domain.NodeComment:
		if !rctx.stripHTMLComments {
			writeCommentNode(node.TextContent, qw)
		}

	case ast_domain.NodeRawHTML:
		qw.N().Z([]byte(node.TextContent))

	case ast_domain.NodeFragment:
		return ro.renderFragmentChildren(ctx, node, qw, rctx)
	}

	return nil
}

// renderFragmentChildren renders all children of a NodeFragment, passing attributes to
// child elements.
//
// Takes node (*ast_domain.TemplateNode) which provides the fragment whose children will
// be rendered.
// Takes qw (*qt.Writer) which receives the rendered output.
// Takes rctx (*renderContext) which holds the current rendering state.
//
// Returns error when any child fails to render.
func (ro *RenderOrchestrator) renderFragmentChildren(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	qw *qt.Writer,
	rctx *renderContext,
) error {
	for _, child := range node.Children {
		if err := ro.renderFragmentChild(ctx, child, node.Attributes, qw, rctx); err != nil {
			return fmt.Errorf("rendering fragment child: %w", err)
		}
	}
	return nil
}

// renderFragmentChild renders a fragment child, applying fragment attributes only to
// elements rendered from the tree.
//
// Takes child (*ast_domain.TemplateNode) which is the child node to render.
// Takes parentAttrs ([]ast_domain.HTMLAttribute) which contains attributes inherited from
// the parent fragment.
// Takes qw (*qt.Writer) which is the output writer for rendered content.
// Takes rctx (*renderContext) which provides the current rendering state.
//
// Returns error when rendering the child fails.
func (ro *RenderOrchestrator) renderFragmentChild(
	ctx context.Context,
	child *ast_domain.TemplateNode,
	parentAttrs []ast_domain.HTMLAttribute,
	qw *qt.Writer,
	rctx *renderContext,
) error {
	if child.NodeType == ast_domain.NodeElement && len(child.PrerenderedHTML) == 0 {
		return ro.renderElement(ctx, child, qw, rctx, parentAttrs)
	}
	return ro.renderNode(ctx, child, qw, rctx)
}

// renderElement writes a single HTML element node to the output writer.
//
// Takes node (*ast_domain.TemplateNode) which is the element to render.
// Takes qw (*qt.Writer) which receives the rendered output.
// Takes rctx (*renderContext) which holds the rendering state and settings.
// Takes fragmentAttrs ([]ast_domain.HTMLAttribute) which are extra attributes to add to
// the element.
//
// Returns error when rendering the element content fails.
func (ro *RenderOrchestrator) renderElement(
	_ context.Context,
	node *ast_domain.TemplateNode,
	qw *qt.Writer,
	rctx *renderContext,
	fragmentAttrs []ast_domain.HTMLAttribute,
) error {
	switch node.TagName {
	case ast_domain.TagPikoSVG:
		return renderPikoSvg(ro, node, qw, rctx)
	case ast_domain.TagPikoA:
		return renderPikoA(ro, node, qw, rctx)
	case ast_domain.TagPikoImg:
		return renderPikoImg(ro, node, qw, rctx)
	case ast_domain.TagPikoVideo:
		return renderPikoVideo(ro, node, qw, rctx)
	case ast_domain.TagPikoPicture:
		return renderPikoPicture(ro, node, qw, rctx)
	case ast_domain.TagPikoCaptcha:
		return renderPikoCaptcha(ro, node, qw, rctx)
	}

	if ro.writeOpenTag(node, qw, rctx, fragmentAttrs) {
		return nil
	}

	if err := ro.renderNodeContent(node, qw, rctx); err != nil {
		return fmt.Errorf("rendering content for element <%s>: %w", node.TagName, err)
	}

	writeCloseTag(node.TagName, qw)

	return nil
}

// writeOpenTag writes an element's open tag: the tag name, its own and inherited
// attributes, its directives and attribute writers, then ">" or " />".
//
// Plain elements on the tree path have their open tag written here.
//
// Takes node (*ast_domain.TemplateNode) which is the element.
// Takes qw (*qt.Writer) which receives the tag.
// Takes rctx (*renderContext) which holds the rendering state and settings.
// Takes fragmentAttrs ([]ast_domain.HTMLAttribute) which are attributes inherited from an
// enclosing fragment, or nil.
//
// Returns bool which is true when the element closed itself and has no content or close
// tag.
func (ro *RenderOrchestrator) writeOpenTag(
	node *ast_domain.TemplateNode,
	qw *qt.Writer,
	rctx *renderContext,
	fragmentAttrs []ast_domain.HTMLAttribute,
) bool {
	qw.N().Z(openBracket)
	qw.N().S(node.TagName)

	writeNodeAndFragmentAttributes(node.Attributes, fragmentAttrs, node.AttributeWriters, qw, rctx)

	ro.writeElementDirectives(node, qw, rctx)

	if ast_domain.ElementSelfCloses(node) {
		qw.N().Z(selfClose)
		return true
	}
	qw.N().Z(closeBracket)
	return false
}

// writeCloseTag writes an element's close tag.
//
// Takes tag (string) which is the element's tag name.
// Takes qw (*qt.Writer) which receives the tag.
func writeCloseTag(tag string, qw *qt.Writer) {
	qw.N().Z(closeTagPrefix)
	qw.N().S(tag)
	qw.N().Z(closeBracket)
}

// renderNodeContent renders the content inside an element (innerHTML, textContent, or
// children). This helper reduces nesting depth in renderElement.
//
// Takes node (*ast_domain.TemplateNode) which contains the content to render.
// Takes qw (*qt.Writer) which writes the rendered output.
// Takes rctx (*renderContext) which provides the rendering state.
//
// Returns error when child nodes cannot be rendered.
func (ro *RenderOrchestrator) renderNodeContent(node *ast_domain.TemplateNode, qw *qt.Writer, rctx *renderContext) error {
	if node.InnerHTML != "" {
		qw.N().S(node.InnerHTML)
		return nil
	}

	if node.TextContentWriter.HasParts() {
		writeDirectWriterParts(node.TextContentWriter, qw)
		return nil
	}

	if node.TextContent != "" {
		qw.N().S(node.TextContent)
		return nil
	}

	if len(node.Children) == 0 {
		return nil
	}

	for _, child := range node.Children {
		if err := ro.renderNode(rctx.originalCtx, child, qw, rctx); err != nil {
			return fmt.Errorf("rendering AST node: %w", err)
		}
	}
	return nil
}

// writeElementDirectives writes all common directives for an element: CSRF, events, and
// p-ref. This is shared between renderElement and specialised renderers (renderPikoA,
// renderPikoImg, renderPikoSvg) to avoid code duplication and ensure consistent directive
// handling.
//
// Takes node (*ast_domain.TemplateNode) which provides the template node containing
// directives to write.
// Takes qw (*qt.Writer) which receives the rendered output.
// Takes rctx (*renderContext) which provides the current rendering context.
func (ro *RenderOrchestrator) writeElementDirectives(
	node *ast_domain.TemplateNode,
	qw *qt.Writer,
	rctx *renderContext,
) {
	csrfPair := ro.getCSRFIfNeeded(node, rctx)
	if csrfPair != nil {
		qw.N().Z(space)
		qw.N().Z(csrfEphemeralAttrName)
		qw.N().Z(equalsQuote)
		qw.N().S(csrfPair.RawEphemeralToken)
		qw.N().Z(quote)

		qw.N().Z(space)
		qw.N().Z(csrfActionAttrName)
		qw.N().Z(equalsQuote)
		qw.N().Z(csrfPair.ActionToken)
		qw.N().Z(quote)
	}

	writeEventDirectives(node.OnEvents(), pOnPrefix, qw)
	writeEventDirectives(node.CustomEvents(), pEventPrefix, qw)

	writeRefDirective(node.GetDirective(ast_domain.DirectiveRef), qw)

	writeAttributeWriters(node.AttributeWriters, qw)
}

// writeElementDirectivesExcluding is like writeElementDirectives but excludes the
// specified attributes from AttributeWriters. Used by piko:img which handles src and
// srcset specially.
//
// Takes node (*ast_domain.TemplateNode) which is the template node to render.
// Takes qw (*qt.Writer) which is the output writer for the rendered content.
// Takes rctx (*renderContext) which provides the current render state.
// Takes excludeAttrs (...string) which lists attribute names to skip.
func (ro *RenderOrchestrator) writeElementDirectivesExcluding(
	node *ast_domain.TemplateNode,
	qw *qt.Writer,
	rctx *renderContext,
	excludeAttrs ...string,
) {
	csrfPair := ro.getCSRFIfNeeded(node, rctx)
	if csrfPair != nil {
		qw.N().Z(space)
		qw.N().Z(csrfEphemeralAttrName)
		qw.N().Z(equalsQuote)
		qw.N().S(csrfPair.RawEphemeralToken)
		qw.N().Z(quote)

		qw.N().Z(space)
		qw.N().Z(csrfActionAttrName)
		qw.N().Z(equalsQuote)
		qw.N().Z(csrfPair.ActionToken)
		qw.N().Z(quote)
	}

	writeEventDirectives(node.OnEvents(), pOnPrefix, qw)
	writeEventDirectives(node.CustomEvents(), pEventPrefix, qw)

	writeRefDirective(node.GetDirective(ast_domain.DirectiveRef), qw)

	writeAttributeWritersExcluding(node.AttributeWriters, qw, excludeAttrs...)
}

// writeRefDirective writes the escaped source of a non-empty p-ref directive.
//
// Takes directive (*ast_domain.Directive) which is the node's p-ref directive. Nil writes
// nothing.
// Takes qw (*qt.Writer) which receives the rendered output.
func writeRefDirective(directive *ast_domain.Directive, qw *qt.Writer) {
	if directive == nil || directive.RawExpression == "" {
		return
	}
	qw.N().Z(pRefPrefix)
	qw.N().S(ast_domain.EscapeStaticHTML(directive.RawExpression))
	qw.N().Z(quote)
}

// getCSRFIfNeeded returns the CSRF pair if the node requires CSRF protection.
// Returns nil if CSRF is not needed or if generation fails.
//
// Takes node (*ast_domain.TemplateNode) which is checked for CSRF requirements.
// Takes rctx (*renderContext) which holds the request state and CSRF service.
//
// Returns *security_dto.CSRFPair which contains the token and cookie, or nil if CSRF is
// not required or generation failed.
func (*RenderOrchestrator) getCSRFIfNeeded(
	node *ast_domain.TemplateNode,
	rctx *renderContext,
) *security_dto.CSRFPair {
	if node.RuntimeAnnotations == nil || !node.RuntimeAnnotations.NeedsCSRF {
		return nil
	}

	generateCSRFOnce(rctx, "Failed to generate CSRF pair")

	if rctx.csrfError != nil || rctx.csrfPair == nil {
		return nil
	}

	return rctx.csrfPair
}

// RenderASTToStringOptions contains options for headless AST rendering.
type RenderASTToStringOptions struct {
	// Template is the parsed AST tree to render. If nil, no output is produced.
	Template *ast_domain.TemplateAST

	// Metadata holds page details such as title, description, and language.
	Metadata *templater_dto.InternalMetadata

	// Styling specifies the CSS styles to include in the output.
	Styling string

	// IncludeDocumentWrapper determines whether to wrap output in full HTML document
	// structure (<!DOCTYPE>, <html>, <head>, <body>). When false, only the AST content is
	// rendered.
	IncludeDocumentWrapper bool
}

// ensureCSRFForMeta generates CSRF tokens for page-level meta tag injection. Unlike
// getCSRFIfNeeded (which is lazy and per-node), this is called proactively at the start
// of page/fragment rendering to populate the CSRF meta tags.
//
// This enables the Global CSRF Token Strategy where tokens are available page-wide via
// <meta name="csrf-token"> and <meta name="csrf-ephemeral">, allowing client-side
// JavaScript to read tokens without per-element attributes.
//
// Takes rctx (*renderContext) which provides the request context including CSRF service
// and HTTP request/response.
//
// Returns *security_dto.CSRFPair which contains the generated CSRF tokens, or nil if
// generation fails.
func (*RenderOrchestrator) ensureCSRFForMeta(rctx *renderContext) *security_dto.CSRFPair {
	generateCSRFOnce(rctx, "Failed to generate CSRF pair for meta tags")

	if rctx.csrfError != nil || rctx.csrfPair == nil {
		return nil
	}

	return rctx.csrfPair
}

// getHeadlessRenderContext creates a render context for headless rendering without HTTP
// dependencies.
//
// Returns *renderContext which is configured for headless use.
func (ro *RenderOrchestrator) getHeadlessRenderContext(ctx context.Context) *renderContext {
	rctx, ok := renderContextPool.Get().(*renderContext)
	if !ok {
		rctx = newRenderContext()
	}

	rctx.originalCtx = ctx
	rctx.pageID = "headless"
	rctx.registry = ro.registry
	rctx.csrfService = nil
	rctx.httpRequest = nil
	rctx.httpResponse = nil

	rctx.clearCaches()
	rctx.resetDiagnosticsAndCSRF()

	return rctx
}

// renderHeadlessFullPage renders a complete HTML page for headless contexts.
//
// Takes qw (*qt.Writer) which receives the output.
// Takes rctx (*renderContext) which provides rendering state.
// Takes opts (RenderASTToStringOptions) which configures the page.
//
// Returns error when rendering fails.
func (ro *RenderOrchestrator) renderHeadlessFullPage(
	_ context.Context,
	qw *qt.Writer,
	rctx *renderContext,
	opts RenderASTToStringOptions,
) error {
	lang := ""
	if opts.Metadata != nil {
		lang = opts.Metadata.Language
	}

	qw.N().S("<!DOCTYPE html>\n<html")
	if lang != "" {
		qw.N().S(` lang="`)
		qw.E().S(lang)
		qw.N().S(`"`)
	}
	qw.N().S(">\n<head>\n")
	qw.N().S(`<meta charset="UTF-8">`)
	qw.N().S("\n")
	qw.N().S(`<meta name="viewport" content="width=device-width, initial-scale=1.0">`)
	qw.N().S("\n")

	writeHeadlessHeadMetadata(qw, opts.Metadata)

	if opts.Styling != "" {
		qw.N().S("<style>\n")
		qw.N().S(opts.Styling)
		qw.N().S("\n</style>\n")
	}

	qw.N().S("</head>\n<body>\n")

	if err := ro.renderASTToWriter(opts.Template, qw, rctx); err != nil {
		return fmt.Errorf("rendering AST content: %w", err)
	}

	writeCaptchaScriptTags(qw, rctx)

	qw.N().S("\n</body>\n</html>")

	return nil
}

// WithStripHTMLComments configures whether HTML comments (<!-- ... -->) are stripped from
// both prerendered and runtime-rendered output.
//
// Takes strip (bool) which specifies whether comments should be stripped.
//
// Returns RenderOrchestratorOption which applies the comment stripping setting.
func WithStripHTMLComments(strip bool) RenderOrchestratorOption {
	return func(ro *RenderOrchestrator) {
		ro.stripHTMLComments = strip
	}
}

// WithMaxPageBodyBytes sets the size limit for a compiled page body.
//
// A body that exceeds the cap fails with ErrPageBodyTooLarge. A nonpositive limit leaves
// the current cap in place.
//
// Takes limit (int) which is the cap in bytes.
//
// Returns RenderOrchestratorOption which applies the cap.
func WithMaxPageBodyBytes(limit int) RenderOrchestratorOption {
	return func(ro *RenderOrchestrator) {
		if limit > 0 {
			ro.maxPageBodyBytes = limit
		}
	}
}

// WithoutViewTransitions makes every page turn off View Transitions for SPA navigation.
//
// Returns RenderOrchestratorOption which turns the transitions off.
func WithoutViewTransitions() RenderOrchestratorOption {
	return func(ro *RenderOrchestrator) {
		ro.viewTransitionsOff = true
	}
}

// WithCoreRuntimeBuild sets the build of the core runtime the server sends, so the SRI
// hash in each page matches the bytes the browser receives.
//
// Takes build (daemon_frontend.CoreRuntimeBuild) which is the build the server sends.
//
// Returns RenderOrchestratorOption which sets the build.
func WithCoreRuntimeBuild(build daemon_frontend.CoreRuntimeBuild) RenderOrchestratorOption {
	return func(ro *RenderOrchestrator) {
		ro.coreRuntimeBuild = build
	}
}

// WithCSSResetCSS sets the CSS reset content to include in the generated theme CSS,
// appended after theme variables in BuildThemeCSS output. When empty, no CSS reset is
// included.
//
// Takes css (string) which is the CSS reset content to include.
//
// Returns RenderOrchestratorOption which configures the CSS reset.
func WithCSSResetCSS(css string) RenderOrchestratorOption {
	return func(ro *RenderOrchestrator) {
		ro.cssResetCSS = css
	}
}

// WithEmailTheme sets the theme map the email premailer uses to resolve CSS var()
// references when the caller does not supply its own theme.
//
// Takes theme (map[string]string) which maps custom property names, without the leading
// "--", to their values.
//
// Returns RenderOrchestratorOption which configures the email theme.
func WithEmailTheme(theme map[string]string) RenderOrchestratorOption {
	return func(ro *RenderOrchestrator) {
		ro.emailTheme = theme
	}
}

// WithEmailBreakpoint sets the screen width at which PML email layouts switch to their
// responsive (stacked) form.
//
// Takes breakpoint (string) which is a CSS length in px, em, rem or pt, such as "600px".
// An empty value keeps the PML default, and any other value is ignored with a warning
// when an email renders.
//
// Returns RenderOrchestratorOption which configures the email breakpoint.
func WithEmailBreakpoint(breakpoint string) RenderOrchestratorOption {
	return func(ro *RenderOrchestrator) {
		ro.emailBreakpoint = breakpoint
	}
}

// SiteThemeVariables converts the website theme into the variable map the email premailer
// resolves var() references against. Each theme key is exposed under the same "g-" prefix
// that BuildThemeCSS uses for the page's CSS custom properties.
//
// Takes theme (map[string]string) which is the website theme configuration.
//
// Returns map[string]string which maps "g-<key>" to each theme value, or nil when the
// theme is empty.
func SiteThemeVariables(theme map[string]string) map[string]string {
	if len(theme) == 0 {
		return nil
	}
	variables := make(map[string]string, len(theme))
	for key, value := range theme {
		variables[themeVariablePrefix+key] = value
	}
	return variables
}

// newRenderContext creates a new render context with initialised maps and default values.
//
// This is called when pool retrieval fails, which should be rare as pools normally return
// the correct type.
//
// Returns *renderContext which is ready for use.
func newRenderContext() *renderContext {
	return new(newRenderContextFields())
}

// newRenderContextFields returns a renderContext value with all cold maps and slices left
// nil so they are allocated lazily only when a request actually uses them. Shared by the
// pool constructor and the standalone fallback.
//
// Returns renderContext which is ready for use.
func newRenderContextFields() renderContext {
	return renderContext{
		requiredSvgSymbols:      nil,
		svgSymbolSeen:           nil,
		mergedAttrsCache:        nil,
		registeredDynamicAssets: nil,
		srcsetCache:             nil,
		linkHeaderSet:           nil,
		collectedLinkHeaders:    nil,
		frozenBuffers:           nil,
		httpResponse:            nil,
		registry:                nil,
		csrfService:             nil,
		csrfError:               nil,
		originalCtx:             nil,
		httpRequest:             nil,
		csrfPair:                nil,
		csrfPairStorage:         security_dto.CSRFPair{},
		csrfBuf:                 nil,
		collectedCaptchaScripts: nil,
		probeData:               nil,
		carrier:                 nil,
		componentMetadata:       nil,
		defaultLocale:           "",
		pageID:                  "",
		currentLocale:           "",
		i18nStrategy:            "",
		diagnostics:             renderDiagnostics{},
		csrfOnce:                sync.Once{},
		muCollectedLinkHeaders:  sync.Mutex{},
		muDiagnostics:           sync.Mutex{},
		isEmailMode:             false,
		stripHTMLComments:       false,
	}
}

// generateCSRFOnce generates a CSRF token pair exactly once per render context. It uses
// sync.Once to ensure the generation happens only on the first call, subsequent calls use
// the cached result.
//
// Takes rctx (*renderContext) which provides the HTTP context for CSRF generation.
// Takes errMessage (string) which is the log message prefix on failure.
func generateCSRFOnce(rctx *renderContext, errMessage string) {
	if rctx.csrfService == nil || rctx.httpRequest == nil || rctx.httpResponse == nil {
		rctx.csrfError = errCSRFDependenciesMissing
		return
	}
	rctx.csrfOnce.Do(func() {
		if rctx.csrfBuf == nil {
			if buffer, ok := csrfBufPool.Get().(*bytes.Buffer); ok {
				rctx.csrfBuf = buffer
			} else {
				rctx.csrfBuf = &bytes.Buffer{}
			}
		}
		rctx.csrfBuf.Reset()

		pair, err := rctx.csrfService.GenerateCSRFPair(rctx.httpResponse, rctx.httpRequest, rctx.csrfBuf)
		if err != nil {
			ctx, l := logger_domain.From(rctx.originalCtx, log)
			l.Error(ctx, errMessage, logger_domain.Error(err))
			rctx.csrfError = err
			return
		}

		rctx.csrfPairStorage = pair
		rctx.csrfPair = &rctx.csrfPairStorage
	})
}

// isClientDisconnectError reports whether an error was caused by the client disconnecting
// before the response was fully written. These errors are expected during normal
// operation and do not indicate a server fault.
//
// Takes err (error) which is the error to check.
//
// Returns bool which is true if the error wraps EPIPE or ECONNRESET.
func isClientDisconnectError(err error) bool {
	if errno, ok := errors.AsType[syscall.Errno](err); ok {
		return errno == syscall.EPIPE || errno == syscall.ECONNRESET
	}
	return false
}

// writeHeadlessHeadMetadata writes the title, description and robots meta tags for the
// headless document wrapper.
//
// Takes qw (*qt.Writer) which receives the rendered tags.
// Takes metadata (*templater_dto.InternalMetadata) which carries the values, or nil when
// the caller supplied none.
func writeHeadlessHeadMetadata(qw *qt.Writer, metadata *templater_dto.InternalMetadata) {
	if metadata == nil {
		return
	}

	if metadata.Title != "" {
		qw.N().S("<title>")
		qw.E().S(metadata.Title)
		qw.N().S("</title>\n")
	}

	if metadata.Description != "" {
		qw.N().S(`<meta name="description" content="`)
		qw.E().S(metadata.Description)
		qw.N().S("\">\n")
	}

	if metadata.RobotsRule != "" {
		qw.N().S(`<meta name="robots" content="`)
		qw.E().S(metadata.RobotsRule)
		qw.N().S("\">\n")
	}
}

// pageWriteError wraps errors from writing a rendered page to the response.
//
// Client disconnects and request cancellations are traced and treated as completed
// writes. The caller logs any returned error.
//
// Takes writeErr (error) which reports the page write failure, or nil.
//
// Returns error which wraps writeErr, or nil when the write succeeded or the client
// disconnected.
func pageWriteError(ctx context.Context, writeErr error) error {
	if writeErr == nil {
		return nil
	}
	ctx, l := logger_domain.From(ctx, log)
	if isClientDisconnectError(writeErr) || ctx.Err() != nil {
		l.Trace(ctx, "writing the rendered page (client disconnected)", logger_domain.Error(writeErr))
		return nil
	}
	return fmt.Errorf("writing the rendered page: %w", writeErr)
}

// releaseRenderInputs returns the template AST and direct body resources to their pools.
//
// Takes opts (RenderASTOptions) which supplies the page rendering options.
func releaseRenderInputs(opts RenderASTOptions) {
	if opts.Template != nil {
		ast_domain.PutTree(opts.Template)
	}
	if opts.Body != nil {
		opts.Body.Release()
	}
}
