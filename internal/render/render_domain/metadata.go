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
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/maypok86/otter/v2"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/mem"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/internal/templater/templater_dto"
)

const (
	// devWidgetTag is the custom element tag name for the dev tools overlay widget.
	devWidgetTag = "piko-dev-widget"

	// preloadAsScript marks a preload link as fetching a script.
	preloadAsScript = "script"
)

const (
	// defaultSVGIDSliceCapacity is the starting capacity for SVG ID slices. Set to 32
	// elements, which is enough for most pages.
	defaultSVGIDSliceCapacity = 32

	// spriteSheetOpenTag is the sprite root element.
	//
	// It is hidden by a zero-size absolutely positioned rule in theme.css rather than
	// `display:none`, because some browsers drop paint servers such as gradients when their
	// host is `display:none`. It carries no style attribute, which a Content Security Policy
	// without 'unsafe-inline' would block. The zero width and height attributes keep it out
	// of the way if theme.css is missing.
	spriteSheetOpenTag = `<svg xmlns="http://www.w3.org/2000/svg" id="sprite" aria-hidden="true" width="0" height="0">`
)

// ParsedSvgData contains the parsed content and attributes of an SVG asset. CachedSymbol
// and CachedDefs are pre-computed at load time to avoid per-request allocation overhead.
type ParsedSvgData struct {
	// InnerHTML is the content between the opening and closing SVG tags.
	InnerHTML string

	// CachedSymbol is the pre-computed SVG symbol string for this asset, with referenceable
	// definitions hoisted out and identifiers namespaced.
	CachedSymbol string

	// CachedDefs holds the asset's referenceable definitions (gradients, patterns, filters,
	// clip paths, masks, markers) hoisted out of the symbol, or empty when it has none.
	CachedDefs string

	// EscapedArtefactID holds the HTML-escaped ID, or is empty when the renderer must escape
	// the ID on use.
	EscapedArtefactID string

	// Attributes holds the parsed root <svg> attributes such as viewBox, with entity
	// references decoded. Every writer must HTML-escape these values; the tree path escapes
	// them in appendLoadedAttrsFiltered and appendMergedClassAttribute.
	Attributes []ast_domain.HTMLAttribute
}

// appendDevWidgetTagWhen appends the dev widget custom element tag when enabled is true
// and the tag is not already present.
//
// Takes tags ([]string) which contains the existing element names.
// Takes enabled (bool) which reports whether the feature is enabled.
//
// Returns []string which contains the resulting element names.
func appendDevWidgetTagWhen(tags []string, enabled bool) []string {
	if !enabled {
		return tags
	}
	if slices.Contains(tags, devWidgetTag) {
		return tags
	}
	return append(tags, devWidgetTag)
}

var (
	// svgIDSlicePool reuses string slices to reduce allocation pressure during SVG
	// sprite-sheet key computation.
	svgIDSlicePool = sync.Pool{
		New: func() any {
			return new(make([]string, 0, defaultSVGIDSliceCapacity))
		},
	}

	// spriteSheetCacheBuilt reports whether the lazily initialised sprite sheet cache has
	// been created. Invalidation and shutdown consult it so they never force the cache, and
	// its background goroutine, into existence when no sprite sheet has been assembled.
	spriteSheetCacheBuilt atomic.Bool

	// getSpriteSheetCache returns the lazily initialised sprite sheet cache.
	getSpriteSheetCache = sync.OnceValue(func() *otter.Cache[uint64, string] {
		cache := otter.Must(&otter.Options[uint64, string]{
			MaximumSize:      500,
			InitialCapacity:  32,
			ExpiryCalculator: otter.ExpiryWriting[uint64, string](30 * time.Minute),
		})
		spriteSheetCacheBuilt.Store(true)
		return cache
	})
)

// addLinkHeaderIfUnique adds a link header to the collection if it is not already
// present. Uses O(1) map-based deduplication instead of O(n) linear search.
//
// Takes lh (render_dto.LinkHeader) which is the link header to add.
//
// Safe for concurrent use.
func (rctx *renderContext) addLinkHeaderIfUnique(lh render_dto.LinkHeader) {
	rctx.muCollectedLinkHeaders.Lock()
	defer rctx.muCollectedLinkHeaders.Unlock()

	key := linkHeaderKey{
		URL: lh.URL,
		Rel: lh.Rel,
		As:  lh.As,
	}

	if _, exists := rctx.linkHeaderSet[key]; exists {
		return
	}

	if rctx.linkHeaderSet == nil {
		rctx.linkHeaderSet = make(map[linkHeaderKey]struct{}, renderContextMapCapacity)
	}
	rctx.linkHeaderSet[key] = struct{}{}
	rctx.collectedLinkHeaders = append(rctx.collectedLinkHeaders, lh)
}

// CollectMetadata gathers and generates Link headers for preloading assets. It preloads
// component JavaScript modules, SVG assets, fonts, and generates appropriate preconnect
// headers for external resources.
//
// Takes request (*http.Request) which provides request context for asset paths.
// Takes metadata (*templater_dto.InternalMetadata) which contains asset refs and custom
// tags to process.
// Takes siteConfig (*config.WebsiteConfig) which provides font configurations; may be
// nil.
//
// Returns []render_dto.LinkHeader which contains the collected Link headers for
// preloading.
// Returns *ProbeData which contains component probe metadata, or nil when no component
// metadata is present.
// Returns error when metadata collection fails.
func (ro *RenderOrchestrator) CollectMetadata(
	ctx context.Context,
	request *http.Request,
	metadata *templater_dto.InternalMetadata,
	siteConfig *config.WebsiteConfig,
) ([]render_dto.LinkHeader, *render_dto.ProbeData, error) {
	CollectMetadataCount.Add(ctx, 1)

	tempRenderCtx := ro.getRenderContext(ctx, "", nil, request, nil)

	ro.preloadAssetsAndComponentsForTags(
		ctx, metadata.CustomTags, tempRenderCtx)
	addStandardLinkHeaders(tempRenderCtx, ro.frameworkAssets, ro.coreRuntimeBuild)
	addComponentsExtensionLinkHeader(tempRenderCtx, ro.frameworkAssets, ro.coreRuntimeBuild)
	addJSLinkHeaders(metadata.JSScriptMetas, tempRenderCtx)

	if siteConfig != nil {
		processFontConfigurations(siteConfig.Fonts, tempRenderCtx)
	}

	var captchaScripts map[string]*render_dto.CaptchaScriptProbeData
	if metadata.UsesCaptcha {
		captchaScripts = ro.resolveCaptchaScriptPaths(ctx)
	}

	var probeData *render_dto.ProbeData
	if tempRenderCtx.componentMetadata != nil || len(captchaScripts) > 0 {
		probeData = render_dto.AcquireProbeData()
		if tempRenderCtx.componentMetadata != nil {
			probeData.ComponentMetadata = tempRenderCtx.componentMetadata
			tempRenderCtx.componentMetadata = nil
		}
		probeData.CaptchaScripts = captchaScripts
	}

	headers := slices.Clone(tempRenderCtx.collectedLinkHeaders)
	ro.putRenderContext(tempRenderCtx)

	return headers, probeData, nil
}

// resolveCaptchaScriptPaths resolves the registry serve paths for all client-side captcha
// provider init scripts. Called once during the probe phase so the render phase can emit
// correct URLs without repeating registry lookups.
//
// Returns map[string]*render_dto.CaptchaScriptProbeData mapping provider names to their
// resolved paths, or nil when no client-side providers are registered.
func (ro *RenderOrchestrator) resolveCaptchaScriptPaths(
	ctx context.Context,
) map[string]*render_dto.CaptchaScriptProbeData {
	if ro.captchaService == nil || !ro.captchaService.IsEnabled() || ro.registry == nil {
		return nil
	}

	providers := ro.captchaService.ListProviders(ctx)
	if len(providers) == 0 {
		return nil
	}

	_, l := logger_domain.From(ctx, log)
	result := make(map[string]*render_dto.CaptchaScriptProbeData, len(providers))

	for _, providerInfo := range providers {
		provider, err := ro.captchaService.GetProviderByName(ctx, providerInfo.Name)
		if err != nil {
			l.Warn(ctx, "Failed to resolve captcha provider for probe",
				logger_domain.String("provider", providerInfo.Name),
				logger_domain.Error(err))
			continue
		}

		requirements := provider.RenderRequirements()
		if requirements == nil || requirements.InitScript == nil || requirements.ServerSideToken {
			continue
		}

		artefactID := fmt.Sprintf("captcha/init-%s.js", providerInfo.Name)
		servePath := ro.registry.GetArtefactServePath(ctx, artefactID)

		if servePath == "" {
			l.Warn(ctx, "Captcha init script artefact not found in registry",
				logger_domain.String("provider", providerInfo.Name),
				logger_domain.String("artefactID", artefactID))
		}

		result[providerInfo.Name] = &render_dto.CaptchaScriptProbeData{
			InitScriptServePath: servePath,
			SDKScriptURLs:       requirements.ScriptURLs,
		}
	}

	if len(result) == 0 {
		return nil
	}

	return result
}

// preloadAssetsAndComponentsForTags fetches component metadata in bulk and adds
// modulepreload link headers for each component with a JS path.
//
// Takes customTags ([]string) which lists the component tags to preload.
// Takes rctx (*renderContext) which provides the registry and collects link headers.
func (ro *RenderOrchestrator) preloadAssetsAndComponentsForTags(
	ctx context.Context,
	customTags []string,
	rctx *renderContext,
) {
	ctx, l := logger_domain.From(ctx, log)

	if ro.registry == nil || len(customTags) == 0 {
		return
	}

	results, err := ro.registry.BulkGetComponentMetadata(ctx, customTags)
	if err != nil {
		l.Warn(ctx, "Error bulk-fetching component metadata for preload",
			logger_domain.Error(err))
		return
	}

	rctx.componentMetadata = results

	for _, compMeta := range results {
		if compMeta != nil && compMeta.BaseJSPath != "" {
			rctx.addLinkHeaderIfUnique(render_dto.LinkHeader{
				URL:         compMeta.BaseJSPath,
				Rel:         "modulepreload",
				As:          preloadAsScript,
				Type:        "",
				CrossOrigin: "",
			})
		}
	}
}

// ensureComponentMetadata populates rctx.componentMetadata if it has not already been
// set. This is needed because CollectMetadata and RenderAST use separate render contexts,
// so the bulk fetch from preloadAssetsAndComponentsForTags does not carry over.
//
// Takes customTags ([]string) which lists the component tags to fetch.
// Takes rctx (*renderContext) which receives the fetched metadata.
func (ro *RenderOrchestrator) ensureComponentMetadata(ctx context.Context, customTags []string, rctx *renderContext) {
	if rctx.componentMetadata != nil || ro.registry == nil || len(customTags) == 0 {
		return
	}
	ctx, l := logger_domain.From(ctx, log)
	results, err := ro.registry.BulkGetComponentMetadata(ctx, customTags)
	if err != nil {
		l.Warn(ctx, "Error bulk-fetching component metadata for render",
			logger_domain.Error(err))
		return
	}
	rctx.componentMetadata = results
}

// maxNestedComponentDepth bounds how many levels of component templates a page's
// component list follows.
const maxNestedComponentDepth = 8

// expandNestedComponents adds to a page's components those used only inside other
// components' templates (ComponentMetadata.ChildTags), which no page template names, so
// their modules load with the page. A child takes its parent's load policy: a child of a
// deferred component is deferred the same way (written to the deferred manifest, where the
// application's loader finds it), and a child of any eager component is eager. A tag the
// page names itself keeps the page's policy. Metadata for the children is fetched into
// rctx, and neither argument is changed.
//
// Takes tags ([]string) which are the page's component tags.
// Takes deferred (map[string]string) which are the page's deferred tag policies.
// Takes rctx (*renderContext) which holds the component metadata.
//
// Returns []string which are the page's tags and the nested ones.
// Returns map[string]string which are the deferred policies, children included.
func (ro *RenderOrchestrator) expandNestedComponents(
	ctx context.Context,
	tags []string,
	deferred map[string]string,
	rctx *renderContext,
) ([]string, map[string]string) {
	if ro.registry == nil || rctx.componentMetadata == nil || len(tags) == 0 {
		return tags, deferred
	}
	listed := make(map[string]struct{}, len(tags))
	for _, tag := range tags {
		listed[tag] = struct{}{}
	}
	var (
		outTags     []string
		outDeferred map[string]string
		nested      map[string]struct{}
	)
	own := func() {
		if outTags != nil {
			return
		}
		outTags = append(make([]string, 0, len(tags)+4), tags...)
		outDeferred = make(map[string]string, len(deferred)+4)
		maps.Copy(outDeferred, deferred)
		nested = map[string]struct{}{}
	}
	policy := func(tag string) string {
		if outDeferred != nil {
			return outDeferred[tag]
		}
		return deferred[tag]
	}
	frontier := tags
	for depth := 0; depth < maxNestedComponentDepth && len(frontier) > 0; depth++ {
		var next []string
		found := map[string]string{}
		var order []string
		for _, parent := range frontier {
			meta := rctx.componentMetadata[parent]
			if meta == nil {
				continue
			}
			parentPolicy := policy(parent)
			for _, child := range meta.ChildTags {
				if _, ok := listed[child]; ok {
					// A nested child an eager parent also uses loads eagerly.
					if _, isNested := nested[child]; isNested && parentPolicy == "" && policy(child) != "" {
						delete(outDeferred, child)
						next = append(next, child)
					}
					continue
				}
				was, seen := found[child]
				if !seen {
					order = append(order, child)
				}
				if !seen || (was != "" && parentPolicy == "") {
					found[child] = parentPolicy
				}
			}
		}
		ro.fetchMissingComponentMetadata(ctx, order, rctx)
		for _, child := range order {
			listed[child] = struct{}{}
			if rctx.componentMetadata[child] == nil {
				// No component has the tag (a plain custom element).
				continue
			}
			own()
			nested[child] = struct{}{}
			outTags = append(outTags, child)
			if p := found[child]; p != "" {
				outDeferred[child] = p
			}
			next = append(next, child)
		}
		frontier = next
	}
	if outTags == nil {
		return tags, deferred
	}
	return outTags, outDeferred
}

// fetchMissingComponentMetadata adds the metadata of tags rctx does not hold yet.
//
// Takes tags ([]string) which are the tags to look up.
// Takes rctx (*renderContext) which receives the metadata.
func (ro *RenderOrchestrator) fetchMissingComponentMetadata(ctx context.Context, tags []string, rctx *renderContext) {
	var missing []string
	for _, tag := range tags {
		if _, ok := rctx.componentMetadata[tag]; !ok {
			missing = append(missing, tag)
		}
	}
	if len(missing) == 0 {
		return
	}
	results, err := ro.registry.BulkGetComponentMetadata(ctx, missing)
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Error bulk-fetching nested component metadata", logger_domain.Error(err))
		return
	}
	merged := make(map[string]*render_dto.ComponentMetadata, len(rctx.componentMetadata)+len(results))
	maps.Copy(merged, rctx.componentMetadata)
	for _, tag := range missing {
		// A tag with no component is remembered as nil, so it is not asked for again.
		merged[tag] = results[tag]
	}
	rctx.componentMetadata = merged
}

// buildPageAssets resolves module tags once. Fragment navigation needs the same
// scripts and deferred modules as a document load, but can skip the preload links.
func (ro *RenderOrchestrator) buildPageAssets(
	componentTypes []string,
	deferred map[string]string,
	fragment bool,
	rctx *renderContext,
) (pageShellAssets, error) {
	if len(componentTypes) == 0 || rctx.componentMetadata == nil {
		return pageShellAssets{}, nil
	}

	sortedCompTags := slices.Clone(componentTypes)
	slices.Sort(sortedCompTags)
	var assets pageShellAssets
	var preloadBuf *[]byte
	if !fragment {
		preloadBuf = rctx.getBuffer()
	}
	scriptBuf := rctx.getBuffer()

	var candidateModules []string
	var deferredEntries map[string]deferredComponent
	if len(deferred) > 0 {
		deferredEntries = make(map[string]deferredComponent)
	}

	for _, compTag := range sortedCompTags {
		meta, ok := rctx.componentMetadata[compTag]
		if !ok || meta == nil || meta.BaseJSPath == "" {
			continue
		}
		if policy, isDeferred := deferred[compTag]; isDeferred {
			deferredEntries[compTag] = deferredComponent{
				JS: meta.BaseJSPath, Integrity: meta.SRIHash, Load: policy,
			}
			continue
		}
		appendModuleScriptTag(scriptBuf, meta.BaseJSPath, meta.SRIHash)
		if !fragment {
			appendModulePreloadTag(preloadBuf, meta.BaseJSPath, meta.SRIHash)
			candidateModules = append(candidateModules, meta.RequiredModules...)
		}
	}

	if !fragment {
		for _, module := range uniqueUnpreloadedModules(candidateModules, sortedCompTags, rctx) {
			appendModulePreloadTag(preloadBuf, ro.frameworkAssets.PageURL(module), ro.frameworkAssets.PageIntegrity(module))
		}
		assets.preloadHTML = rctx.freezeToString(preloadBuf)
	}
	assets.scriptHTML = rctx.freezeToString(scriptBuf)
	var err error
	assets.deferredHTML, err = deferredManifestHTML(deferredEntries)
	return assets, err
}

// buildSvgSpriteSheet generates an SVG sprite sheet from required symbols. Results are
// cached by the hash of sorted symbol IDs for efficient reuse.
//
// Takes rctx (*renderContext) which provides the symbols to include.
//
// Returns string which is the assembled sprite sheet markup, or empty if no symbols are
// required.
// Returns error when sprite sheet generation fails.
func (*RenderOrchestrator) buildSvgSpriteSheet(rctx *renderContext) (string, error) {
	BuildSvgSpriteSheetCount.Add(rctx.originalCtx, 1)

	if len(rctx.requiredSvgSymbols) == 0 {
		return "", nil
	}

	svgIDsPtr := getSvgIDSlice()
	extractSVGIDs(rctx.requiredSvgSymbols, svgIDsPtr)
	svgIDs := *svgIDsPtr
	defer putSvgIDSlice(svgIDsPtr)

	cacheKey := computeSpriteSheetKey(svgIDs)
	cache := getSpriteSheetCache()
	if cached, ok := cache.GetIfPresent(cacheKey); ok {
		SpriteSheetCacheHitCount.Add(rctx.originalCtx, 1)
		return cached, nil
	}

	symbols := make([]string, len(rctx.requiredSvgSymbols))
	defs := make([]string, len(rctx.requiredSvgSymbols))
	for i := range rctx.requiredSvgSymbols {
		entry := &rctx.requiredSvgSymbols[i]
		if entry.data != nil {
			symbols[i] = entry.data.CachedSymbol
			defs[i] = entry.data.CachedDefs
			SVGSymbolCount.Add(rctx.originalCtx, 1)
		} else if entry.staticSymbol != "" {
			symbols[i] = entry.staticSymbol
			defs[i] = entry.staticDefs
			SVGSymbolCount.Add(rctx.originalCtx, 1)
		}
	}

	result := assembleSpriteSheet(symbols, defs, rctx)

	cache.Set(cacheKey, strings.Clone(result))
	return result, nil
}

// ShutdownSpriteSheetCache stops the sprite sheet cache's background goroutines.
func ShutdownSpriteSheetCache() {
	if !spriteSheetCacheBuilt.Load() {
		return
	}
	getSpriteSheetCache().StopAllGoroutines()
}

// ClearSpriteSheetCacheForTesting clears the sprite sheet cache. Only for use in tests.
func ClearSpriteSheetCacheForTesting() {
	getSpriteSheetCache().InvalidateAll()
}

// InvalidateSpriteSheetCache clears every assembled sprite sheet from the cache.
func InvalidateSpriteSheetCache() {
	if !spriteSheetCacheBuilt.Load() {
		return
	}
	getSpriteSheetCache().InvalidateAll()
}

// formatComponentNotFoundError creates an error message for when a component cannot be
// found.
//
// Takes componentTag (string) which is the name of the missing component.
//
// Returns string which contains the error message with steps to fix the issue.
func formatComponentNotFoundError(componentTag string) string {
	return fmt.Sprintf(
		"Component '%s' is referenced in your page but does not exist.\n"+
			"To fix this:\n"+
			"  1. Create the component file: components/%s.pkc\n"+
			"  2. Or remove the <%s> tag from your page if it's not needed\n"+
			"  3. Run the build generator to register the component\n\n"+
			"See: https://piko.sh/docs/reference/client-components",
		componentTag, componentTag, componentTag,
	)
}

// addStandardLinkHeaders adds the standard framework preload headers to the render
// context. These headers tell the browser to fetch key assets early.
//
// Takes rctx (*renderContext) which receives the link headers.
// Takes assets (*daemon_frontend.FrameworkAssets) which selects the URL scheme.
// Takes build (daemon_frontend.CoreRuntimeBuild) which is the core runtime build the
// server sends, whose URL the page loads.
func addStandardLinkHeaders(rctx *renderContext, assets *daemon_frontend.FrameworkAssets, build daemon_frontend.CoreRuntimeBuild) {
	rctx.addLinkHeaderIfUnique(render_dto.LinkHeader{
		URL:         getCoreJSURL(assets, build),
		Rel:         "preload",
		As:          preloadAsScript,
		Type:        "",
		CrossOrigin: "",
	})
	rctx.addLinkHeaderIfUnique(render_dto.LinkHeader{
		URL:         "/theme.css",
		Rel:         "preload",
		As:          "style",
		Type:        "",
		CrossOrigin: "",
	})
}

// addComponentsExtensionLinkHeader adds a modulepreload link header for the components
// extension when the page contains PKC components. This allows HTTP 103 Early Hints to
// fetch the component runtime before the HTML body arrives.
//
// Takes rctx (*renderContext) which provides the component metadata and receives the link
// header.
// Takes assets (*daemon_frontend.FrameworkAssets) which selects the URL scheme.
// Takes build (daemon_frontend.CoreRuntimeBuild) which is the build the server sends,
// whose components URL the page loads.
func addComponentsExtensionLinkHeader(rctx *renderContext, assets *daemon_frontend.FrameworkAssets, build daemon_frontend.CoreRuntimeBuild) {
	if rctx.componentMetadata == nil {
		return
	}
	rctx.addLinkHeaderIfUnique(render_dto.LinkHeader{
		URL:         getComponentsJSURL(assets, build),
		Rel:         "modulepreload",
		As:          preloadAsScript,
		Type:        "",
		CrossOrigin: "",
	})
}

// addJSLinkHeaders adds modulepreload link headers for client-side JavaScript needed by
// the page. This includes the page's own script and scripts from embedded partials,
// allowing HTTP 103 Early Hints for parallel downloads.
//
// Takes jsMetas ([]templater_dto.JSScriptMeta) which contains the script metadata.
// Takes rctx (*renderContext) which receives the link headers.
func addJSLinkHeaders(jsMetas []templater_dto.JSScriptMeta, rctx *renderContext) {
	for _, meta := range jsMetas {
		rctx.addLinkHeaderIfUnique(render_dto.LinkHeader{
			URL:         meta.URL,
			Rel:         "modulepreload",
			As:          preloadAsScript,
			Type:        "",
			CrossOrigin: "",
		})
	}
}

// processFontConfigurations adds link headers for font preloading and preconnect to
// Google Fonts servers.
//
// Takes fonts ([]config.FontDefinition) which contains the font definitions to process.
// Takes rctx (*renderContext) which receives the link headers that are added.
func processFontConfigurations(fonts []config.FontDefinition, rctx *renderContext) {
	for _, font := range fonts {
		if isGoogleFontsURL(font.URL) {
			rctx.addLinkHeaderIfUnique(render_dto.LinkHeader{
				URL:         "https://fonts.googleapis.com",
				Rel:         "preconnect",
				As:          "",
				Type:        "",
				CrossOrigin: "",
			})
			rctx.addLinkHeaderIfUnique(render_dto.LinkHeader{
				URL:         "https://fonts.gstatic.com",
				Rel:         "preconnect",
				As:          "",
				Type:        "",
				CrossOrigin: "anonymous",
			})
		}

		asType, fontType := determineFontAssetType(font.URL)
		rctx.addLinkHeaderIfUnique(render_dto.LinkHeader{
			URL:         font.URL,
			Rel:         "preload",
			As:          asType,
			Type:        fontType,
			CrossOrigin: "anonymous",
		})
	}
}

// isGoogleFontsURL checks whether the given URL points to a Google Fonts domain.
//
// Takes url (string) which is the URL to check.
//
// Returns bool which is true if the URL contains fonts.googleapis.com or
// fonts.gstatic.com.
func isGoogleFontsURL(url string) bool {
	lower := strings.ToLower(url)
	return strings.Contains(lower, "fonts.googleapis.com") ||
		strings.Contains(lower, "fonts.gstatic.com")
}

// determineFontAssetType returns the asset type and MIME type for a font URL.
//
// Takes url (string) which is the font URL to check.
//
// Returns asType (string) which is "font" for woff2 files or "style" for other files.
// Returns fontType (string) which is the MIME type for woff2 files or empty for other
// files.
func determineFontAssetType(url string) (asType, fontType string) {
	if strings.HasSuffix(url, ".woff2") {
		return "font", "font/woff2"
	}
	return "style", ""
}

// appendModuleScriptTag writes an eager module entry point with its integrity metadata.
func appendModuleScriptTag(script *[]byte, jsFile, sriHash string) {
	*script = append(*script, `<script type="module" src="`...)
	*script = append(*script, ast_domain.EscapeStaticHTML(jsFile)...)
	appendScriptAttributes(script, sriHash)
	*script = append(*script, `></script>`...)
}

// uniqueUnpreloadedModules sorts the gathered library URLs, drops repeats, and drops any
// that a component entry point has already claimed.
//
// Takes modules ([]string) which are the library URLs gathered from every component.
// Takes sortedCompTags ([]string) which name the components already preloaded.
// Takes rctx (*renderContext) which provides render metadata and the modules already
// marked for preloading.
//
// Returns []string which contains the modules to preload, in a stable order.
func uniqueUnpreloadedModules(modules, sortedCompTags []string, rctx *renderContext) []string {
	if len(modules) == 0 {
		return nil
	}

	preloadedHrefs := make(map[string]struct{}, len(sortedCompTags))
	for _, compTag := range sortedCompTags {
		if meta, ok := rctx.componentMetadata[compTag]; ok && meta != nil {
			preloadedHrefs[meta.BaseJSPath] = struct{}{}
		}
	}

	slices.SortFunc(modules, strings.Compare)
	modules = slices.Compact(modules)

	return slices.DeleteFunc(modules, func(module string) bool {
		_, preloaded := preloadedHrefs[module]

		return preloaded
	})
}

// appendModulePreloadTag emits a modulepreload link for a library module a component
// imports.
//
// Takes preload (*[]byte) which receives the modulepreload link tag.
// Takes moduleURL (string) which is the served URL of the module.
// Takes integrity (string) which is the SRI hash of the module, or empty to omit it.
func appendModulePreloadTag(preload *[]byte, moduleURL, integrity string) {
	*preload = append(*preload, `<link rel="modulepreload" href="`...)
	*preload = append(*preload, ast_domain.EscapeStaticHTML(moduleURL)...)
	appendScriptAttributes(preload, integrity)
	*preload = append(*preload, '>')
}

// appendScriptAttributes closes the URL attribute and adds the integrity attributes.
//
// The CSP token is added when the page writes the markup, so it is not written here.
//
// Takes buf (*[]byte) which receives the attributes.
// Takes integrity (string) which is the SRI hash, or empty to omit it.
func appendScriptAttributes(buf *[]byte, integrity string) {
	*buf = append(*buf, '"')
	if integrity != "" {
		*buf = append(*buf, ` integrity="`...)
		*buf = append(*buf, ast_domain.EscapeStaticHTML(integrity)...)
		*buf = append(*buf, `" crossorigin="anonymous"`...)
	}
}

// getSvgIDSlice retrieves a string slice from the pool.
//
// Returns *[]string which is a slice ready for use, either from the pool or newly
// allocated.
func getSvgIDSlice() *[]string {
	s, ok := svgIDSlicePool.Get().(*[]string)
	if !ok {
		return new(make([]string, 0, defaultSVGIDSliceCapacity))
	}
	return s
}

// putSvgIDSlice returns a string slice to the pool after clearing it.
//
// Takes s (*[]string) which is the slice to clear and return to the pool.
func putSvgIDSlice(s *[]string) {
	if s == nil {
		return
	}
	clear(*s)
	if cap(*s) > renderContextDiagSliceCap {
		return
	}
	*s = (*s)[:0]
	svgIDSlicePool.Put(s)
}

// computeSpriteSheetKey creates a stable hash of sorted symbol IDs. The IDs must be
// pre-sorted to ensure consistent keys.
//
// Takes svgIDs ([]string) which is the sorted list of SVG identifiers.
//
// Returns uint64 which is the FNV-64a hash of the concatenated IDs.
func computeSpriteSheetKey(svgIDs []string) uint64 {
	h := newFNVHasher()
	for _, id := range svgIDs {
		_, _ = h.Write(mem.Bytes(id))
		_, _ = h.Write([]byte{0})
	}
	sum := h.Sum64()
	return sum
}

// extractSVGIDs copies IDs from symbol entries into a string slice.
//
// Takes entries ([]svgSymbolEntry) which holds the SVG entries.
// Takes result (*[]string) which receives the extracted IDs.
func extractSVGIDs(entries []svgSymbolEntry, result *[]string) {
	*result = (*result)[:0]
	for i := range entries {
		*result = append(*result, entries[i].id)
	}
}

// collectAndSortSVGIDs extracts SVG IDs from symbol entries and returns them sorted for
// consistent output ordering.
//
// Takes entries ([]svgSymbolEntry) which holds the SVG entries to collect from.
//
// Returns []string which holds the sorted SVG IDs.
func collectAndSortSVGIDs(entries []svgSymbolEntry) []string {
	svgIDs := make([]string, 0, len(entries))
	for i := range entries {
		svgIDs = append(svgIDs, entries[i].id)
	}
	slices.SortFunc(svgIDs, strings.Compare)
	return svgIDs
}

// assembleSpriteSheet builds the final SVG sprite sheet from processed symbols and their
// hoisted definitions.
//
// Uses request-level buffer pooling with zero-copy string conversion. The buffer is kept
// alive until the request ends, making the conversion safe. A single shared <defs> block
// is emitted before the symbols, but only when at least one asset contributed
// definitions.
//
// Takes symbols ([]string) which contains the processed SVG symbol elements.
// Takes defs ([]string) which holds each asset's hoisted definitions in symbol order.
// Takes rctx (*renderContext) which provides the pooled buffer and conversion.
//
// Returns string which is the complete SVG sprite sheet document.
func assembleSpriteSheet(symbols []string, defs []string, rctx *renderContext) string {
	totalSize := len(spriteSheetOpenTag) + len(`</svg>`)
	for _, s := range symbols {
		totalSize += len(s)
	}

	hasDefs := false
	for _, d := range defs {
		if d != "" {
			hasDefs = true
			totalSize += len(d)
		}
	}
	if hasDefs {
		totalSize += len(`<defs></defs>`)
	}

	buffer := rctx.getBuffer()

	if cap(*buffer) < totalSize {
		newBuf := make([]byte, 0, totalSize)
		*buffer = newBuf
	}

	*buffer = append(*buffer, spriteSheetOpenTag...)
	if hasDefs {
		*buffer = append(*buffer, `<defs>`...)
		for _, d := range defs {
			if d != "" {
				*buffer = append(*buffer, d...)
			}
		}
		*buffer = append(*buffer, `</defs>`...)
	}
	for _, symbol := range symbols {
		if symbol != "" {
			*buffer = append(*buffer, symbol...)
		}
	}
	*buffer = append(*buffer, `</svg>`...)

	return rctx.freezeToString(buffer)
}
