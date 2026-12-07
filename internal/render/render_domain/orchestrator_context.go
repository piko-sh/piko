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
	"net/http"
	"sync"

	qt "github.com/valyala/quicktemplate"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/mem"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/internal/security/security_dto"
)

const (
	// byteBufferMaxRetainedCapacity caps the pool-retained capacity of frozen byte buffers;
	// oversize buffers are dropped on release.
	byteBufferMaxRetainedCapacity = 64 * 1024

	// csrfBufMaxRetainedCapacity caps the pool-retained capacity of CSRF buffers; oversize
	// buffers are dropped on release.
	csrfBufMaxRetainedCapacity = 4 * 1024

	// renderContextDiagSliceCap caps the pool-retained capacity of renderContext diagnostic,
	// link-header, SVG symbol, and frozen-buffer slices.
	renderContextDiagSliceCap = 256

	// renderContextMapMaxRetainedEntries caps the number of entries a pooled map on
	// renderContext may hold before reset drops it to nil instead of keeping oversized
	// buckets in sync.Pool.
	renderContextMapMaxRetainedEntries = 256

	// svgSymbolLinearScanLimit sets the symbol count at which registration starts using a
	// map.
	svgSymbolLinearScanLimit = 16
)

var (
	// errPrerenderedHTMLInEmail reports an email tree containing prerendered bytes.
	errPrerenderedHTMLInEmail = errors.New("an email template node carries prerendered HTML")
)

// populateLocaleFromRequest extracts the locale from the request context.
//
// Takes request (*http.Request) which provides the request context containing the locale
// value. If request is nil, returns without changing state.
func (rc *renderContext) populateLocaleFromRequest(request *http.Request) {
	if request == nil {
		return
	}
	if requestCarrier := daemon_dto.PikoRequestCtxFromContext(request.Context()); requestCarrier != nil {
		rc.currentLocale = requestCarrier.Locale
	} else {
		rc.currentLocale = ""
	}
}

// populateI18nFromConfig sets the i18n strategy and default locale from the site
// settings.
//
// Takes siteConfig (*config.WebsiteConfig) which provides the i18n settings to use. When
// nil, the strategy and locale are cleared.
func (rc *renderContext) populateI18nFromConfig(siteConfig *config.WebsiteConfig) {
	if siteConfig != nil {
		rc.i18nStrategy = siteConfig.I18n.Strategy
		rc.defaultLocale = siteConfig.I18n.DefaultLocale
	} else {
		rc.i18nStrategy = ""
		rc.defaultLocale = ""
	}
}

// initRenderContext populates renderCtx for a single HTTP render request using this
// orchestrator's registry, CSRF service, and comment-stripping setting.
//
// Takes renderCtx (*renderContext) which holds the request's render state.
// Takes pageID (string) which identifies the rendered page.
// Takes response (http.ResponseWriter) which provides the HTTP response headers.
// Takes request (*http.Request) which supplies the incoming HTTP request.
// Takes siteConfig (*config.WebsiteConfig) which supplies the site's rendering settings.
func (ro *RenderOrchestrator) initRenderContext(
	ctx context.Context,
	renderCtx *renderContext,
	pageID string,
	response http.ResponseWriter,
	request *http.Request,
	siteConfig *config.WebsiteConfig,
) {
	renderCtx.originalCtx = ctx
	renderCtx.pageID = pageID
	renderCtx.registry = ro.registry
	renderCtx.csrfService = ro.csrfService
	renderCtx.httpRequest = request
	renderCtx.httpResponse = response
	renderCtx.stripHTMLComments = ro.stripHTMLComments

	renderCtx.populateLocaleFromRequest(request)
	renderCtx.populateI18nFromConfig(siteConfig)
	renderCtx.clearCaches()
	renderCtx.resetDiagnosticsAndCSRF()
}

// clearCaches resets all cached data so the context can be reused.
func (rc *renderContext) clearCaches() {
	clearMapIfNonEmpty(rc.linkHeaderSet)
	rc.collectedLinkHeaders = rc.collectedLinkHeaders[:0]
	clear(rc.requiredSvgSymbols)
	rc.requiredSvgSymbols = rc.requiredSvgSymbols[:0]
	clearMapIfNonEmpty(rc.svgSymbolSeen)
	clearMapIfNonEmpty(rc.mergedAttrsCache)
	clearMapIfNonEmpty(rc.registeredDynamicAssets)
	clearMapIfNonEmpty(rc.srcsetCache)
	clearMapIfNonEmpty(rc.collectedCaptchaScripts)
}

// resetDiagnosticsAndCSRF clears all warnings, errors, and CSRF state to prepare for a
// new request.
func (rc *renderContext) resetDiagnosticsAndCSRF() {
	rc.diagnostics.Warnings = rc.diagnostics.Warnings[:0]
	rc.diagnostics.Errors = rc.diagnostics.Errors[:0]
	rc.csrfPair = nil
	rc.csrfPairStorage = security_dto.CSRFPair{}
	rc.csrfOnce = sync.Once{}
	rc.csrfError = nil
}

// putRenderContext returns a render context to its owning pool after clearing its fields.
//
// Takes renderCtx (*renderContext) which is the context to clear and return.
func (*RenderOrchestrator) putRenderContext(renderCtx *renderContext) {
	if renderCtx.carrier != nil {
		renderCtx.carrier.release()
		return
	}
	renderCtx.resetForPool()
	renderContextPool.Put(renderCtx)
}

// resetForPool clears all references, releases pooled buffers, and bounds retained map
// and slice capacities on the render context before returning it to a pool.
func (rc *renderContext) resetForPool() {
	rc.resetReferences()
	rc.clearPooledCollections()
	rc.releasePooledBuffers()
}

// resetReferences clears request-scoped pointers and scalar fields on the render context.
func (rc *renderContext) resetReferences() {
	rc.originalCtx = nil
	rc.httpRequest = nil
	rc.httpResponse = nil
	rc.registry = nil
	rc.csrfService = nil

	rc.pageID = ""
	rc.currentLocale = ""
	rc.i18nStrategy = ""
	rc.defaultLocale = ""
	rc.isEmailMode = false
	rc.stripHTMLComments = false

	if rc.probeData != nil {
		render_dto.ReleaseProbeData(rc.probeData)
		rc.probeData = nil
	}
	rc.componentMetadata = nil
	rc.csrfPair = nil
	rc.csrfPairStorage = security_dto.CSRFPair{}
	rc.csrfOnce = sync.Once{}
	rc.csrfError = nil
}

// clearPooledCollections empties maps and zeroes slice elements so nothing stays pinned
// while the render context sits idle in a pool, dropping any map or slice that exceeded
// its retained capacity cap.
func (rc *renderContext) clearPooledCollections() {
	resetPooledMap(&rc.linkHeaderSet)
	resetPooledMap(&rc.svgSymbolSeen)
	resetPooledMap(&rc.mergedAttrsCache)
	resetPooledMap(&rc.registeredDynamicAssets)
	resetPooledMap(&rc.srcsetCache)
	resetPooledMap(&rc.collectedCaptchaScripts)

	rc.collectedLinkHeaders = resetPooledSlice(rc.collectedLinkHeaders)
	rc.requiredSvgSymbols = resetPooledSlice(rc.requiredSvgSymbols)
	rc.diagnostics.Warnings = resetPooledSlice(rc.diagnostics.Warnings)
	rc.diagnostics.Errors = resetPooledSlice(rc.diagnostics.Errors)
}

// recordSVGSymbol retains the first entry for each ID in registration order.
//
// Takes entry (svgSymbolEntry) which is the symbol entry to record.
func (rc *renderContext) recordSVGSymbol(entry svgSymbolEntry) {
	if rc.svgSymbolSeen != nil || len(rc.requiredSvgSymbols) >= svgSymbolLinearScanLimit {
		rc.recordSVGSymbolMapped(entry)
		return
	}

	for existingIndex := range rc.requiredSvgSymbols {
		if rc.requiredSvgSymbols[existingIndex].id == entry.id {
			return
		}
	}
	rc.requiredSvgSymbols = append(rc.requiredSvgSymbols, entry)
}

// recordSVGSymbolMapped indexes existing symbols before adding a previously unseen ID.
//
// Takes entry (svgSymbolEntry) which is the symbol entry to record.
func (rc *renderContext) recordSVGSymbolMapped(entry svgSymbolEntry) {
	if rc.svgSymbolSeen == nil {
		rc.svgSymbolSeen = make(map[string]struct{}, len(rc.requiredSvgSymbols)+1)
	}
	if len(rc.svgSymbolSeen) < len(rc.requiredSvgSymbols) {
		for existingIndex := range rc.requiredSvgSymbols {
			rc.svgSymbolSeen[rc.requiredSvgSymbols[existingIndex].id] = struct{}{}
		}
	}
	if _, exists := rc.svgSymbolSeen[entry.id]; exists {
		return
	}
	rc.svgSymbolSeen[entry.id] = struct{}{}
	rc.requiredSvgSymbols = append(rc.requiredSvgSymbols, entry)
}

// releasePooledBuffers returns reusable byte and CSRF buffers to their pools and zeroes
// the frozenBuffers slice so oversized buffers can be reclaimed by GC.
func (rc *renderContext) releasePooledBuffers() {
	for _, buffer := range rc.frozenBuffers {
		if cap(*buffer) > byteBufferMaxRetainedCapacity {
			continue
		}
		*buffer = (*buffer)[:0]
		byteBufferPool.Put(buffer)
	}
	rc.frozenBuffers = resetPooledSlice(rc.frozenBuffers)

	if rc.csrfBuf != nil {
		rc.csrfBuf.Reset()
		if rc.csrfBuf.Cap() <= csrfBufMaxRetainedCapacity {
			csrfBufPool.Put(rc.csrfBuf)
		}
		rc.csrfBuf = nil
	}
}

// getBuffer retrieves a reusable byte buffer from the pool. The buffer should be returned
// via freezeToString for safe zero-copy conversion.
//
// Returns *[]byte which is a buffer from the pool ready for use.
func (rc *renderContext) getBuffer() *[]byte {
	if buffer, ok := byteBufferPool.Get().(*[]byte); ok {
		return buffer
	}
	ctx, l := logger_domain.From(rc.originalCtx, log)
	l.Error(ctx, "byteBufferPool returned unexpected type, allocating new instance")
	return new(make([]byte, 0, byteBufferInitialCapacity))
}

// freezeToString converts a buffer to a string without copying using mem.String.
//
// The buffer is not returned to the pool until the request ends via putRenderContext.
// This makes the zero-copy conversion safe because the buffer lifetime exceeds the string
// lifetime.
//
// Takes buffer (*[]byte) which is the buffer to freeze.
//
// Returns string which is the zero-copy string view of the buffer contents.
//
// SAFETY: The buffer must be obtained from getBuffer and must not be modified after this
// call.
func (rc *renderContext) freezeToString(buffer *[]byte) string {
	rc.frozenBuffers = append(rc.frozenBuffers, buffer)
	return mem.String(*buffer)
}

// writePrerenderedHTML writes prerendered bytes for a page.
//
// Email rendering requires the original nodes for CSS inlining and PML transformation.
//
// Takes node (*ast_domain.TemplateNode) which carries the prerendered bytes.
// Takes qw (*qt.Writer) which receives the bytes.
// Takes renderCtx (*renderContext) which holds the render's mode.
//
// Returns error which wraps errPrerenderedHTMLInEmail when the render is an email render.
func writePrerenderedHTML(node *ast_domain.TemplateNode, qw *qt.Writer, renderCtx *renderContext) error {
	if renderCtx.isEmailMode {
		return fmt.Errorf("rendering a <%s> node of %s: %w", node.TagName, renderCtx.pageID, errPrerenderedHTMLInEmail)
	}
	qw.N().Z(node.PrerenderedHTML)
	return nil
}

// clearMapIfNonEmpty clears map target only when it holds entries, avoiding extra work on
// empty maps.
//
// Takes target (map[K]V) which is the map to empty.
func clearMapIfNonEmpty[K comparable, V any](target map[K]V) {
	if len(target) > 0 {
		clear(target)
	}
}

// resetPooledMap clears target in place when small, or drops it to nil when its entry
// count exceeded renderContextMapMaxRetainedEntries so oversized map buckets are
// reclaimed by GC.
//
// Takes target (*map[K]V) which points to the map to reset.
func resetPooledMap[K comparable, V any](target *map[K]V) {
	if len(*target) == 0 {
		return
	}
	if len(*target) > renderContextMapMaxRetainedEntries {
		*target = nil
		return
	}
	clear(*target)
}

// resetPooledSlice zeroes every active element of target and drops the backing array to
// nil if its capacity grew beyond renderContextDiagSliceCap.
//
// Takes target ([]T) which is the slice to clear for reuse.
//
// Returns []T which has length zero and is nil when the backing array exceeded the
// retention limit.
func resetPooledSlice[T any](target []T) []T {
	if len(target) > 0 {
		clear(target)
	}
	if cap(target) > renderContextDiagSliceCap {
		return nil
	}
	return target[:0]
}
