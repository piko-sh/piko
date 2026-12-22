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

	"piko.sh/json"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/render/render_templates"
	"piko.sh/piko/internal/templater/templater_dto"
)

const (
	// fullPageDocOpenPrefix is the fixed document start before the language code.
	fullPageDocOpenPrefix = `<!DOCTYPE html><html lang="`

	// fullPageDefaultLang is the fallback HTML lang attribute when none is supplied.
	fullPageDefaultLang = `en`

	// fullPageHeadOpen is the fixed head opening through the viewport meta element.
	fullPageHeadOpen = `"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1" />`

	// defaultTitleTag is the fallback title element emitted when a page supplies no title.
	defaultTitleTag = `<title>Piko Page</title>`

	// viewTransitionsOffMeta disables View Transitions for SPA navigation.
	viewTransitionsOffMeta = `<meta name="pk-view-transitions" content="off">`

	// appFooterOpen closes the #app wrapper at the start of the page footer.
	appFooterOpen = `    </div>`

	// actionsJSURL is the fixed URL of the generated actions runtime module.
	actionsJSURL = `/_piko/assets/pk-js/pk/actions.gen.js`

	// attrCloseTag terminates an attribute value and closes its HTML tag.
	attrCloseTag = `">`

	// attrQuote is a double-quote delimiter for HTML attributes.
	attrQuote = `"`

	// maxShellPrebakeAttempts bounds retry loops when frontend assets generations advance
	// concurrently during prebake construction.
	maxShellPrebakeAttempts = 4
)

// pageShellAssets bundles the pre-baked static shell snapshot with per-page preload and
// script markup passed to page delivery helpers.
type pageShellAssets struct {
	// prebake holds the cached static head and footer chunks.
	prebake *shellPrebake

	// preloadHTML holds per-page component modulepreload tags.
	preloadHTML string

	// deferredHTML contains the JSON module manifest for both navigation paths.
	deferredHTML string

	// scriptHTML holds per-page component module script tags.
	scriptHTML string
}

// shellPrebake holds pre-assembled static full-page head and footer fragments for one
// RenderOrchestrator configuration and frontend assets generation. Requests splice only
// per-request metadata and CSP tokens without re-reading SRI hashes or rescanning static
// module HTML.
type shellPrebake struct {
	// headRuntimePrePreload holds the runtime recovery script (when configured), the core
	// modulepreload link, and any global module preload links, pre-split for CSP tokens.
	headRuntimePrePreload cspSplitBytes

	// footerRuntimePreScript holds the core JS script, actions.gen.js script, and global
	// module config script, pre-split for CSP tokens.
	footerRuntimePreScript cspSplitBytes

	// footerModuleScript holds global module script tags, pre-split for CSP tokens.
	footerModuleScript cspSplitBytes

	// headThemeCSS holds the pre-baked theme.css preload and stylesheet link elements with
	// any configured SRI integrity attributes.
	headThemeCSS []byte

	// footerClosing holds any configured dev widget markup followed by </body></html>.
	footerClosing []byte

	// generation records the frontend assets generation at which this prebake was built.
	generation uint64

	// coreRuntimeBuild records the runtime build this prebake was built for.
	coreRuntimeBuild daemon_frontend.CoreRuntimeBuild

	// hasDevWidget reports whether the dev widget overlay is active.
	hasDevWidget bool
}

// getShellPrebake returns the cached pre-baked static shell fragments for this
// orchestrator, rebuilding them only when process-level frontend assets or the runtime
// build change. It verifies the generation did not advance mid-build and publishes with
// CompareAndSwap so an older generation never overwrites a newer snapshot.
//
// Returns *shellPrebake which is immutable and safe for concurrent request reads.
func (ro *RenderOrchestrator) getShellPrebake() *shellPrebake {
	var built *shellPrebake
	for range maxShellPrebakeAttempts {
		generation := getFrontendAssetsGeneration(ro.frameworkAssets)
		cached := ro.shellCache.Load()
		if cached != nil &&
			cached.generation >= generation &&
			cached.coreRuntimeBuild == ro.coreRuntimeBuild {
			return cached
		}

		built = buildShellPrebake(ro.frameworkAssets, ro.coreRuntimeBuild, generation)
		if getFrontendAssetsGeneration(ro.frameworkAssets) != generation {
			continue
		}
		if ro.shellCache.CompareAndSwap(cached, built) {
			return built
		}
	}
	if cached := ro.shellCache.Load(); cached != nil &&
		cached.coreRuntimeBuild == ro.coreRuntimeBuild &&
		(built == nil || cached.generation >= built.generation) {
		return cached
	}
	return built
}

// appendFullPageHeader appends the full HTML document head and opening #app wrapper to
// destination. The output is pinned by the testdata/shell full page golden files.
//
// Takes destination ([]byte) which contains the existing output bytes.
// Takes renderCtx (*renderContext) which holds the request's render state.
// Takes options (RenderASTOptions) which supplies the page rendering options.
// Takes assets (pageShellAssets) which holds the static shell and page modules.
// Takes cspAttr ([]byte) which contains the formatted CSP attribute.
//
// Returns []byte which contains the prefix and appended markup.
func (ro *RenderOrchestrator) appendFullPageHeader(
	ctx context.Context,
	destination []byte,
	renderCtx *renderContext,
	options RenderASTOptions,
	assets pageShellAssets,
	cspAttr []byte,
) []byte {
	meta := options.Metadata
	fonts, favicons := ro.getCachedHTMLLinks(options.SiteConfig)

	destination = append(destination, fullPageDocOpenPrefix...)
	if meta.Language != "" {
		destination = ast_domain.AppendHTMLEscaped(destination, meta.Language)
	} else {
		destination = append(destination, fullPageDefaultLang...)
	}
	destination = append(destination, fullPageHeadOpen...)
	destination = appendTitleTag(destination, meta.Title)

	if meta.Description != "" {
		destination = append(destination, `<meta name="description" content="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, meta.Description)
		destination = append(destination, attrCloseTag...)
	}
	if meta.Keywords != "" {
		destination = append(destination, `<meta name="keywords" content="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, meta.Keywords)
		destination = append(destination, attrCloseTag...)
	}
	destination = appendCommonHeadMeta(destination, meta)

	if len(favicons) > 0 {
		destination = append(destination, favicons...)
	}

	destination = appendSocialAndStructuredHeadMeta(ctx, destination, meta, cspAttr)
	destination = ro.appendCSRFAndViewTransitionsMeta(destination, renderCtx)

	if len(fonts) > 0 {
		destination = append(destination, fonts...)
	}

	destination = assets.prebake.headRuntimePrePreload.appendTo(destination, cspAttr)
	destination = appendWithCSPToken(destination, assets.preloadHTML, cspAttr)
	destination = append(destination, assets.deferredHTML...)
	destination = append(destination, assets.prebake.headThemeCSS...)

	if options.Styling != "" {
		destination = append(destination, `<style pk-page`...)
		destination = append(destination, cspAttr...)
		destination = append(destination, '>')
		destination = append(destination, options.Styling...)
		destination = append(destination, `</style>`...)
	}

	destination = append(destination, `</head><body`...)
	if options.PageID != "" {
		destination = append(destination, ` data-pageid="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, options.PageID)
		destination = append(destination, '"')
	}
	return append(destination, `><div id="app">`...)
}

// appendFullPageFooter appends captcha scripts, the closing #app wrapper, any SVG sprite
// sheet, runtime and page scripts, widget meta tags, and the closing document tags to
// destination. The output is pinned by the testdata/shell full page golden files.
//
// Takes destination ([]byte) which contains the existing output bytes.
// Takes renderCtx (*renderContext) which holds the request's render state.
// Takes options (RenderASTOptions) which supplies the page rendering options.
// Takes prebake (*shellPrebake) which supplies the static shell fragments for this build.
// Takes scriptHTML (string) which contains the page script markup.
// Takes cspAttr ([]byte) which contains the formatted CSP attribute.
//
// Returns []byte which contains the prefix and appended markup.
func (ro *RenderOrchestrator) appendFullPageFooter(
	ctx context.Context,
	destination []byte,
	renderCtx *renderContext,
	options RenderASTOptions,
	prebake *shellPrebake,
	scriptHTML string,
	cspAttr []byte,
) []byte {
	destination = appendCaptchaScriptTags(destination, renderCtx, cspAttr)
	destination = append(destination, appFooterOpen...)

	if spriteSheet := ro.buildSvgSpriteSheetIfNeeded(ctx, renderCtx); spriteSheet != "" {
		destination = append(destination, spriteSheet...)
	}

	destination = prebake.footerRuntimePreScript.appendTo(destination, cspAttr)
	destination = appendWithCSPToken(destination, scriptHTML, cspAttr)
	destination = prebake.footerModuleScript.appendTo(destination, cspAttr)
	destination = appendPKScriptMetas(destination, options.Metadata.JSScriptMetas, cspAttr)
	destination = appendWidgetScriptMetas(destination, collectCaptchaWidgetScriptURLs(renderCtx))
	return append(destination, prebake.footerClosing...)
}

// appendFragmentHeader appends the fragment head and opening #app wrapper to destination.
// The output is pinned by the testdata/shell fragment golden files.
//
// Takes destination ([]byte) which contains the existing output bytes.
// Takes renderCtx (*renderContext) which holds the request's render state.
// Takes options (RenderASTOptions) which supplies the page rendering options.
//
// Returns []byte which contains the prefix and appended markup.
func (ro *RenderOrchestrator) appendFragmentHeader(
	ctx context.Context,
	destination []byte,
	renderCtx *renderContext,
	options RenderASTOptions,
	deferredHTML string,
) []byte {
	meta := options.Metadata
	destination = append(destination, `<head>`...)
	destination = appendTitleTag(destination, meta.Title)

	if meta.Description != "" {
		destination = append(destination, `<meta name="description" content="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, meta.Description)
		destination = append(destination, attrCloseTag...)
	}
	destination = appendCommonHeadMeta(destination, meta)
	destination = appendSocialAndStructuredHeadMeta(ctx, destination, meta, nil)
	destination = ro.appendCSRFAndViewTransitionsMeta(destination, renderCtx)
	destination = append(destination, deferredHTML...)

	if options.Styling != "" {
		destination = append(destination, `<style pk-page>`...)
		destination = append(destination, options.Styling...)
		destination = append(destination, `</style>`...)
	}

	destination = append(destination, `</head><body><div id="app" data-pageid="`...)
	destination = ast_domain.AppendHTMLEscaped(destination, options.PageID)
	return append(destination, attrCloseTag...)
}

// appendFragmentFooter appends captcha scripts, the closing #app wrapper, any SVG sprite
// sheet, fragment module scripts, PK script metas, widget metas, and the closing body tag
// to destination. The output is pinned by the testdata/shell fragment golden files.
//
// Takes destination ([]byte) which contains the existing output bytes.
// Takes renderCtx (*renderContext) which holds the request's render state.
// Takes options (RenderASTOptions) which supplies the page rendering options.
// Takes scriptHTML (string) which contains the page script markup.
// Takes cspAttr ([]byte) which contains the formatted CSP attribute.
//
// Returns []byte which contains the prefix and appended markup.
func (ro *RenderOrchestrator) appendFragmentFooter(
	ctx context.Context,
	destination []byte,
	renderCtx *renderContext,
	options RenderASTOptions,
	scriptHTML string,
	cspAttr []byte,
) []byte {
	destination = appendCaptchaScriptTags(destination, renderCtx, cspAttr)
	destination = append(destination, appFooterOpen...)

	if spriteSheet := ro.buildSvgSpriteSheetIfNeeded(ctx, renderCtx); spriteSheet != "" {
		destination = append(destination, spriteSheet...)
	}
	if scriptHTML != "" {
		destination = append(destination, scriptHTML...)
	}

	destination = appendPKScriptMetas(destination, options.Metadata.JSScriptMetas, nil)
	destination = appendWidgetScriptMetas(destination, collectCaptchaWidgetScriptURLs(renderCtx))
	return append(destination, `</body>`...)
}

// appendCSRFAndViewTransitionsMeta writes CSRF meta tags and the view-transitions opt-out
// meta tag.
//
// Takes destination ([]byte) which contains the existing output bytes.
// Takes renderCtx (*renderContext) which holds the request's render state.
//
// Returns []byte which contains the prefix and appended markup.
func (ro *RenderOrchestrator) appendCSRFAndViewTransitionsMeta(
	destination []byte,
	renderCtx *renderContext,
) []byte {
	if csrfPair := ro.ensureCSRFForMeta(renderCtx); csrfPair != nil {
		if len(csrfPair.ActionToken) > 0 {
			destination = append(destination, `<meta name="csrf-token" content="`...)
			destination = append(destination, csrfPair.ActionToken...)
			destination = append(destination, attrCloseTag...)
		}
		if csrfPair.RawEphemeralToken != "" {
			destination = append(destination, `<meta name="csrf-ephemeral" content="`...)
			destination = append(destination, csrfPair.RawEphemeralToken...)
			destination = append(destination, attrCloseTag...)
		}
	}
	if ro.viewTransitionsOff {
		destination = append(destination, viewTransitionsOffMeta...)
	}
	return destination
}

// buildShellPrebake builds an immutable snapshot of static head and footer fragments for
// the given runtime build and frontend assets generation.
//
// Content-addressed pages also carry the import map that points each framework bundle's
// stable specifier at its immutable URL, ahead of every module that may import one.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which holds the server's framework asset
// selection, SRI hashes and cached module HTML.
// Takes build (daemon_frontend.CoreRuntimeBuild) which supplies the build metadata.
// Takes generation (uint64) which identifies the build generation.
//
// Returns *shellPrebake which holds the static fragments for this generation.
func buildShellPrebake(
	assets *daemon_frontend.FrameworkAssets,
	build daemon_frontend.CoreRuntimeBuild,
	generation uint64,
) *shellPrebake {
	coreJSURL := getCoreJSURL(assets, build)
	coreJSSRIHash := getCoreJSSRIHash(assets, build)
	actionsJSSRIHash := getActionsJSSRIHash(assets)
	themeCSSSRIHash := getThemeCSSSRIHash(assets)
	runtimeRecoveryURL := getRuntimeRecoveryURL()
	devWidgetHTML := getDevWidgetHTML(assets)

	var headChunks []cspSplitBytes
	if importMap := getImportMap(assets); importMap != "" {
		headChunks = append(headChunks, buildSingleSlotCSPBytes(
			`<script type="importmap"`,
			`>`+importMap+`</script>`,
		))
	}
	if runtimeRecoveryURL != "" {
		headChunks = append(headChunks, buildSingleSlotCSPBytes(
			`<script defer src="`+runtimeRecoveryURL+attrQuote,
			`></script>`,
		))
	}
	headChunks = append(headChunks, buildSingleSlotCSPBytes(
		`<link rel="modulepreload" href="`+coreJSURL+attrQuote,
		formatSRISuffix(coreJSSRIHash)+`>`,
	))
	if modulePreload := getModulePreloadHTML(assets); modulePreload != "" {
		headChunks = append(headChunks, splitMarkupForCSP(modulePreload))
	}

	footerPreChunks := []cspSplitBytes{
		buildSingleSlotCSPBytes(
			`<script type="module" src="`+coreJSURL+attrQuote,
			formatSRISuffix(coreJSSRIHash)+`></script>`,
		),
		buildSingleSlotCSPBytes(
			`<script type="module" src="`+actionsJSURL+attrQuote,
			formatSRISuffix(actionsJSSRIHash)+`></script>`,
		),
	}
	if moduleConfig := getModuleConfigHTML(assets); moduleConfig != "" {
		footerPreChunks = append(footerPreChunks, splitMarkupForCSP(moduleConfig))
	}

	themeSuffix := formatSRISuffix(themeCSSSRIHash)
	headThemeCSS := []byte(
		`<link rel="preload" href="/theme.css" as="style"` + themeSuffix + `>` +
			`<link rel="stylesheet" href="/theme.css"` + themeSuffix + `>`,
	)

	footerClosing := make([]byte, 0, len(devWidgetHTML)+len(`</body></html>`))
	footerClosing = append(footerClosing, devWidgetHTML...)
	footerClosing = append(footerClosing, `</body></html>`...)

	return &shellPrebake{
		headRuntimePrePreload:  joinCSPSplitBytes(headChunks...),
		footerRuntimePreScript: joinCSPSplitBytes(footerPreChunks...),
		footerModuleScript:     splitMarkupForCSP(getModuleScriptHTML(assets)),
		headThemeCSS:           headThemeCSS,
		footerClosing:          footerClosing,
		generation:             generation,
		coreRuntimeBuild:       build,
		hasDevWidget:           devWidgetHTML != "",
	}
}

// buildSingleSlotCSPBytes builds a cspSplitBytes with one CSP token attribute slot
// between before and after.
//
// Takes before (string) which contains the markup before the attribute.
// Takes after (string) which contains the markup after the attribute.
//
// Returns cspSplitBytes which holds the two segments around the attribute slot.
func buildSingleSlotCSPBytes(before, after string) cspSplitBytes {
	raw := make([]byte, len(before)+len(after))
	copy(raw, before)
	copy(raw[len(before):], after)
	return cspSplitBytes{
		raw:   raw,
		parts: [][]byte{raw[:len(before)], raw[len(before):]},
	}
}

// formatSRISuffix returns the integrity and crossorigin attributes when sriHash is
// non-empty, or an empty string otherwise.
//
// Takes sriHash (string) which contains the script integrity hash.
//
// Returns string which contains the integrity and crossorigin attributes, or is empty
// when sriHash is empty.
func formatSRISuffix(sriHash string) string {
	if sriHash == "" {
		return ""
	}
	return ` integrity="` + sriHash + `" crossorigin="anonymous"`
}

// appendTitleTag appends the page title element, falling back to Piko Page when empty.
//
// Takes destination ([]byte) which contains the existing output bytes.
// Takes title (string) which supplies the page title.
//
// Returns []byte which contains the prefix and appended markup.
func appendTitleTag(destination []byte, title string) []byte {
	if title == "" {
		return append(destination, defaultTitleTag...)
	}
	destination = append(destination, `<title>`...)
	destination = ast_domain.AppendHTMLEscaped(destination, title)
	return append(destination, `</title>`...)
}

// appendCommonHeadMeta appends robots, canonical, and alternate link elements shared by
// full-page and fragment headers.
//
// Takes destination ([]byte) which contains the existing output bytes.
// Takes meta (*templater_dto.InternalMetadata) which supplies the page metadata.
//
// Returns []byte which contains the prefix and appended markup.
func appendCommonHeadMeta(destination []byte, meta *templater_dto.InternalMetadata) []byte {
	if meta.RobotsRule != "" {
		destination = append(destination, `<meta name="robots" content="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, meta.RobotsRule)
		destination = append(destination, attrCloseTag...)
	}
	if meta.CanonicalURL != "" {
		destination = append(destination, `<link rel="canonical" href="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, meta.CanonicalURL)
		destination = append(destination, attrCloseTag...)
	}
	for _, link := range meta.AlternateLinks {
		destination = append(destination, `<link rel="alternate" hreflang="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, link["hreflang"])
		destination = append(destination, `" href="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, link["href"])
		destination = append(destination, attrCloseTag...)
	}
	return destination
}

// appendSocialAndStructuredHeadMeta appends custom meta tags, Open Graph tags, Twitter
// Card tags, and validated JSON-LD script blocks.
//
// Takes destination ([]byte) which contains the existing output bytes.
// Takes meta (*templater_dto.InternalMetadata) which supplies the page metadata.
// Takes cspAttr ([]byte) which contains the formatted CSP attribute.
//
// Returns []byte which contains the prefix and appended markup.
func appendSocialAndStructuredHeadMeta(
	ctx context.Context,
	destination []byte,
	meta *templater_dto.InternalMetadata,
	cspAttr []byte,
) []byte {
	for _, tag := range meta.MetaTags {
		destination = append(destination, `<meta name="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, tag.Name)
		destination = append(destination, `" content="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, tag.Content)
		destination = append(destination, attrCloseTag...)
	}
	for _, og := range meta.OGTags {
		destination = append(destination, `<meta property="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, og.Property)
		destination = append(destination, `" content="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, og.Content)
		destination = append(destination, attrCloseTag...)
	}
	for _, twitterCard := range meta.TwitterCards {
		destination = append(destination, `<meta name="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, twitterCard.Name)
		destination = append(destination, `" content="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, twitterCard.Content)
		destination = append(destination, attrCloseTag...)
	}
	if len(meta.StructuredData) == 0 {
		return destination
	}

	var l *logger_domain.Logger
	for _, jsonLD := range meta.StructuredData {
		if !json.ValidString(jsonLD) {
			if l == nil {
				ctx, l = logger_domain.From(ctx, log)
			}
			l.Warn(ctx, "Dropping invalid JSON-LD structured data block")
			continue
		}
		destination = append(destination, `<script type="application/ld+json"`...)
		destination = append(destination, cspAttr...)
		destination = append(destination, '>')
		destination = render_templates.AppendSafeJSONLD(destination, jsonLD)
		destination = append(destination, `</script>`...)
	}
	return destination
}

// appendPKScriptMetas appends per-page and per-partial module script tags and their
// companion pk-script meta tags.
//
// Takes destination ([]byte) which contains the existing output bytes.
// Takes metas ([]templater_dto.JSScriptMeta) which contains the module script metadata.
// Takes cspAttr ([]byte) which contains the formatted CSP attribute.
//
// Returns []byte which contains the prefix and appended markup.
func appendPKScriptMetas(destination []byte, metas []templater_dto.JSScriptMeta, cspAttr []byte) []byte {
	for _, meta := range metas {
		destination = append(destination, `<script type="module" src="`...)
		destination = append(destination, meta.URL...)
		destination = append(destination, '"')
		destination = append(destination, cspAttr...)
		if meta.SRIHash != "" {
			destination = append(destination, ` integrity="`...)
			destination = append(destination, meta.SRIHash...)
			destination = append(destination, `" crossorigin="anonymous"`...)
		}
		destination = append(destination, `></script><meta name="pk-script" content="`...)
		destination = append(destination, meta.URL...)
		destination = append(destination, '"')
		if meta.PartialName != "" {
			destination = append(destination, ` data-partial-name="`...)
			destination = append(destination, meta.PartialName...)
			destination = append(destination, '"')
		}
		destination = append(destination, '>')
	}
	return destination
}

// appendWidgetScriptMetas appends pk-widget-script meta elements for client-side soft
// navigation discovery.
//
// Takes destination ([]byte) which contains the existing output bytes.
// Takes urls ([]string) which contains the widget script URLs.
//
// Returns []byte which contains the prefix and appended markup.
func appendWidgetScriptMetas(destination []byte, urls []string) []byte {
	for _, url := range urls {
		destination = append(destination, `<meta name="pk-widget-script" content="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, url)
		destination = append(destination, attrCloseTag...)
	}
	return destination
}
