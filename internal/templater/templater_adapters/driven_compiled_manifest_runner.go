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

package templater_adapters

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

// CompiledManifestRunner is a stateless adapter that handles requests in production mode.
// It implements ManifestRunnerPort by querying a pre-loaded, in-memory ManifestStore.
type CompiledManifestRunner struct {
	// store provides read access to manifest entries for page lookup.
	store templater_domain.ManifestStoreView

	// i18nService provides translation stores for request data; nil disables translations.
	i18nService i18n_domain.Service

	// defaultLocale is the fallback locale for request parsing when none is specified.
	defaultLocale string
}

var (
	_ templater_domain.ManifestRunnerPort = (*CompiledManifestRunner)(nil)

	_ templater_domain.DirectManifestRunnerPort = (*CompiledManifestRunner)(nil)
)

const (
	// maxServerRedirectHops is the maximum number of server redirect hops allowed before
	// returning an error to prevent infinite loops.
	maxServerRedirectHops = 3
)

// RunPage handles a request for a page in production.
//
// It looks up the component, prepares the request context, and executes the component's
// compiled BuildAST function. It delegates to runPageWithRedirectLoop to handle
// ServerRedirect logic.
//
// Takes pageDef (templater_dto.PageDefinition) which specifies the page to render.
// Takes request (*http.Request) which provides the incoming HTTP request data.
//
// Returns *ast_domain.TemplateAST which is the rendered template structure.
// Returns templater_dto.InternalMetadata which contains internal page metadata.
// Returns string which is the final resolved page path.
// Returns error when the page cannot be rendered or a redirect loop is detected.
func (r *CompiledManifestRunner) RunPage(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
	return r.runPageWithRedirectLoop(ctx, pageDef, request, 0)
}

// RunPartial handles a request for a partial component. In the compiled runner, the
// lookup and execution logic is the same as for a page.
//
// Takes pageDef (templater_dto.PageDefinition) which specifies the partial component to
// render.
// Takes request (*http.Request) which provides the HTTP request context.
//
// Returns *ast_domain.TemplateAST which is the parsed template structure.
// Returns templater_dto.InternalMetadata which contains rendering metadata.
// Returns string which is the rendered output.
// Returns error when the partial component cannot be processed.
func (r *CompiledManifestRunner) RunPartial(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
	ctx, l := logger_domain.From(ctx, log)

	l.Trace(ctx, "Delegating partial run to page run logic",
		logger_domain.String(logFieldPath, pageDef.OriginalPath))
	return r.RunPage(ctx, pageDef, request)
}

// RunPageDirect runs a page's compiled RenderDirect entry point straight into emitContext
// without allocating a TemplateAST or body-state wrapper. When the initial page has no
// RenderDirect function, it returns handled=false with a nil error before running any
// user code so the caller falls back to RunPage cleanly.
//
// Takes pageDef (templater_dto.PageDefinition) which specifies the page to render.
// Takes request (*http.Request) which provides the incoming HTTP request data.
// Takes emitContext (*ast_domain.DirectEmitContext) which receives the rendered body
// bytes.
//
// Returns templater_dto.InternalMetadata which contains internal page metadata.
// Returns string which is the page's scoped CSS.
// Returns bool which reports whether the direct path handled the request.
// Returns error when execution fails or a redirect loop is detected.
func (r *CompiledManifestRunner) RunPageDirect(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	emitContext *ast_domain.DirectEmitContext,
) (templater_dto.InternalMetadata, string, bool, error) {
	return r.runPageDirectWithRedirectLoop(ctx, pageDef, request, emitContext, 0)
}

// RunPartialDirect runs a partial's compiled RenderDirect entry point straight into
// emitContext.
//
// Takes pageDef (templater_dto.PageDefinition) which specifies the partial to render.
// Takes request (*http.Request) which provides the incoming HTTP request data.
// Takes emitContext (*ast_domain.DirectEmitContext) which receives the rendered body
// bytes.
//
// Returns templater_dto.InternalMetadata which contains rendering metadata.
// Returns string which is the partial's scoped CSS.
// Returns bool which reports whether the direct path handled the request.
// Returns error when execution fails.
func (r *CompiledManifestRunner) RunPartialDirect(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	emitContext *ast_domain.DirectEmitContext,
) (templater_dto.InternalMetadata, string, bool, error) {
	return r.RunPageDirect(ctx, pageDef, request, emitContext)
}

// RunPartialWithProps runs a partial and passes props to the compiled BuildAST function.
//
// Takes pageDef (templater_dto.PageDefinition) which specifies the page to render.
// Takes request (*http.Request) which provides the HTTP request context.
// Takes props (any) which contains the properties to pass to the template.
//
// Returns *ast_domain.TemplateAST which is the rendered template AST.
// Returns templater_dto.InternalMetadata which contains page metadata.
// Returns string which is the page styling content.
// Returns error when the page entry cannot be found or request parsing fails.
func (r *CompiledManifestRunner) RunPartialWithProps(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	props any,
) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
	ctx, l := logger_domain.From(ctx, log)

	CompiledManifestRunnerRunPageCount.Add(ctx, 1)
	startTime := time.Now()
	defer func() {
		duration := time.Since(startTime)
		CompiledManifestRunnerRunPageDuration.Record(ctx, float64(duration.Milliseconds()))
	}()

	pageEntry, err := r.GetPageEntry(ctx, pageDef.OriginalPath)
	if err != nil {
		l.Error(ctx, "Failed to get page entry from manifest store",
			logger_domain.Error(err),
			logger_domain.String(logFieldPath, pageDef.OriginalPath))
		CompiledManifestRunnerRunPageErrorCount.Add(ctx, 1)
		return nil, templater_dto.InternalMetadata{}, "", fmt.Errorf("getting page entry for %q: %w", pageDef.OriginalPath, err)
	}

	requestData, err := templater_domain.ParseRequestData(request, r.defaultLocale)
	if err != nil {
		l.Error(ctx, "Failed to parse incoming request data",
			logger_domain.Error(err),
			logger_domain.String("path", pageDef.NormalisedPath))
		CompiledManifestRunnerRunPageErrorCount.Add(ctx, 1)
		return nil, templater_dto.InternalMetadata{}, "", fmt.Errorf("bad request for %s: %w", pageDef.NormalisedPath, err)
	}

	if r.i18nService != nil {
		if store := r.i18nService.GetStore(); store != nil {
			requestData.SetI18n(store, pageEntry.GetLocalStore(), r.i18nService.GetStrBufPool())
		}
	}

	astRoot, internalMetadata := pageEntry.GetASTRootWithProps(requestData, props)
	if err := releaseOrHold(astRoot, requestData); err != nil {
		return nil, templater_dto.InternalMetadata{}, "", err
	}

	internalMetadata.JSScriptMetas = pageEntry.GetJSScriptMetas()

	if internalMetadata.RenderError != nil {
		releaseUnrendered(astRoot)
		return nil, templater_dto.InternalMetadata{}, "", internalMetadata.RenderError
	}

	return astRoot, internalMetadata, pageEntry.GetStyling(), nil
}

// GetPageEntry retrieves a view of a single component's metadata from the store.
//
// Takes manifestKey (string) which identifies the component to retrieve.
//
// Returns templater_domain.PageEntryView which contains the component metadata.
// Returns error when the component with the given key is not found.
func (r *CompiledManifestRunner) GetPageEntry(ctx context.Context, manifestKey string) (templater_domain.PageEntryView, error) {
	CompiledManifestRunnerGetPageEntryCount.Add(ctx, 1)
	startTime := time.Now()
	defer func() {
		duration := time.Since(startTime)
		CompiledManifestRunnerGetPageEntryDuration.Record(ctx, float64(duration.Milliseconds()))
	}()

	ctx, l := logger_domain.From(ctx, log)
	pageEntry, found := r.store.GetPageEntry(manifestKey)
	if !found {
		err := fmt.Errorf("component with key '%s' not found in manifest", manifestKey)
		l.Warn(ctx, "Component not found in manifest store",
			logger_domain.Error(err),
			logger_domain.String("key", manifestKey))
		CompiledManifestRunnerGetPageEntryErrorCount.Add(ctx, 1)
		return nil, err
	}
	return pageEntry, nil
}

// runPageWithRedirectLoop runs a page and follows server-side redirects. It calls itself
// again for each redirect, up to maxServerRedirectHops times.
//
// Takes pageDef (templater_dto.PageDefinition) which specifies the page to run.
// Takes request (*http.Request) which provides the HTTP request data.
// Takes hopCount (int) which tracks the current redirect depth.
//
// Returns *ast_domain.TemplateAST which is the parsed template tree.
// Returns templater_dto.InternalMetadata which contains page metadata.
// Returns string which is the page styling content.
// Returns error when page preparation fails or too many redirects occur.
func (r *CompiledManifestRunner) runPageWithRedirectLoop(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	hopCount int,
) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
	ctx, l := logger_domain.From(ctx, log)

	if hopCount >= maxServerRedirectHops {
		return r.handleRedirectLoopError(ctx, pageDef.OriginalPath)
	}

	CompiledManifestRunnerRunPageCount.Add(ctx, 1)
	startTime := time.Now()
	defer func() {
		CompiledManifestRunnerRunPageDuration.Record(ctx, float64(time.Since(startTime).Milliseconds()))
	}()

	pageEntry, requestData, err := r.preparePageExecution(ctx, pageDef, request)
	if err != nil {
		return nil, templater_dto.InternalMetadata{}, "", fmt.Errorf("preparing page execution for %q: %w", pageDef.OriginalPath, err)
	}

	l.Trace(ctx, "Executing compiled BuildAST function for page",
		logger_domain.String(logFieldPath, pageDef.OriginalPath))
	astRoot, internalMetadata := pageEntry.GetASTRoot(requestData)
	if err := releaseOrHold(astRoot, requestData); err != nil {
		return nil, templater_dto.InternalMetadata{}, "", err
	}
	internalMetadata.JSScriptMetas = pageEntry.GetJSScriptMetas()

	if internalMetadata.RenderError != nil {
		releaseUnrendered(astRoot)
		return nil, templater_dto.InternalMetadata{}, "", internalMetadata.RenderError
	}

	if internalMetadata.ServerRedirect != "" {
		releaseUnrendered(astRoot)
		return r.handleServerRedirect(ctx, internalMetadata.ServerRedirect, request, hopCount)
	}

	return astRoot, internalMetadata, pageEntry.GetStyling(), nil
}

// runPageDirectWithRedirectLoop executes RenderDirect and follows ServerRedirect hops up
// to maxServerRedirectHops. If a hop lands on a page without RenderDirect after hop 0 has
// already run, it runs the target through BuildAST and writes its output into emitContext
// so hop 0 never executes twice.
//
// Takes pageDef (templater_dto.PageDefinition) which specifies the page to run.
// Takes request (*http.Request) which provides the incoming HTTP request data.
// Takes emitContext (*ast_domain.DirectEmitContext) which receives the rendered body
// bytes.
// Takes hopCount (int) which tracks the current server redirect depth.
//
// Returns templater_dto.InternalMetadata which contains internal page metadata.
// Returns string which is the resolved page's scoped CSS.
// Returns bool which reports whether the direct path handled the request.
// Returns error when execution fails or too many redirects occur.
func (r *CompiledManifestRunner) runPageDirectWithRedirectLoop(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	emitContext *ast_domain.DirectEmitContext,
	hopCount int,
) (templater_dto.InternalMetadata, string, bool, error) {
	ctx, l := logger_domain.From(ctx, log)

	if hopCount >= maxServerRedirectHops {
		_, _, _, err := r.handleRedirectLoopError(ctx, pageDef.OriginalPath)
		return templater_dto.InternalMetadata{}, "", true, err
	}

	directEntry, handled, err := r.resolveDirectPageEntry(ctx, pageDef, hopCount)
	if err != nil {
		return templater_dto.InternalMetadata{}, "", true, err
	}
	if !handled {
		return templater_dto.InternalMetadata{}, "", false, nil
	}
	if directEntry == nil {
		emitContext.ResetForRedirect()
		return r.finishRedirectFallbackDirect(ctx, pageDef, request, emitContext, hopCount)
	}

	CompiledManifestRunnerRunPageCount.Add(ctx, 1)
	startTime := time.Now()
	defer func() {
		CompiledManifestRunnerRunPageDuration.Record(ctx, float64(time.Since(startTime).Milliseconds()))
	}()

	requestData, err := r.prepareRequestData(ctx, pageDef, request, directEntry)
	if err != nil {
		return templater_dto.InternalMetadata{}, "", true, fmt.Errorf("preparing page execution for %q: %w", pageDef.OriginalPath, err)
	}

	l.Trace(ctx, "Executing compiled RenderDirect function for page",
		logger_domain.String(logFieldPath, pageDef.OriginalPath))
	internalMetadata, ok := directEntry.RenderDirect(requestData, nil, emitContext)
	requestData.Release()
	if !ok {
		return r.fallbackWhenDirectUnavailable(ctx, pageDef, request, emitContext, hopCount)
	}
	internalMetadata.JSScriptMetas = directEntry.GetJSScriptMetas()

	if internalMetadata.RenderError != nil {
		return templater_dto.InternalMetadata{}, "", true, internalMetadata.RenderError
	}

	if internalMetadata.ServerRedirect != "" {
		emitContext.ResetForRedirect()
		targetPage := serverRedirectPage(ctx, internalMetadata.ServerRedirect, hopCount)
		return r.runPageDirectWithRedirectLoop(ctx, targetPage, request, emitContext, hopCount+1)
	}

	return internalMetadata, directEntry.GetStyling(), true, nil
}

// resolveDirectPageEntry finds the compiled entry for direct rendering.
//
// An initial page without a direct entry yields to RunPage. A redirect to a page without
// direct rendering uses the tree fallback. A missing redirect target is an error.
//
// Takes pageDef (templater_dto.PageDefinition) which identifies the target page.
// Takes hopCount (int) which tracks the current server redirect depth.
//
// Returns *PageEntry which is non-nil when direct rendering can run.
// Returns bool which is false when hop 0 should fall back to RunPage before running code.
// Returns error when a redirect target is missing from the manifest store.
func (r *CompiledManifestRunner) resolveDirectPageEntry(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	hopCount int,
) (*PageEntry, bool, error) {
	if hopCount == 0 {
		entry, found := r.store.GetPageEntry(pageDef.OriginalPath)
		if !found {
			return nil, false, nil
		}
		directEntry, hasDirect := entry.(*PageEntry)
		if !hasDirect || !directEntry.HasDirectRender() {
			return nil, false, nil
		}
		return directEntry, true, nil
	}

	ctx, l := logger_domain.From(ctx, log)
	pageEntry, err := r.GetPageEntry(ctx, pageDef.OriginalPath)
	if err != nil {
		l.Error(ctx, "Failed to get page entry from manifest store",
			logger_domain.Error(err),
			logger_domain.String(logFieldPath, pageDef.OriginalPath))
		CompiledManifestRunnerRunPageErrorCount.Add(ctx, 1)
		return nil, true, fmt.Errorf("preparing page execution for %q: getting page entry: %w", pageDef.OriginalPath, err)
	}
	directEntry, hasDirect := pageEntry.(*PageEntry)
	if !hasDirect || !directEntry.HasDirectRender() {
		return nil, true, nil
	}
	return directEntry, true, nil
}

// fallbackWhenDirectUnavailable resets the output buffer when direct rendering is
// unavailable.
//
// The initial request yields to RunPage. A redirect target renders through BuildAST.
//
// Takes pageDef (templater_dto.PageDefinition) which identifies the target page.
// Takes request (*http.Request) which provides the HTTP request data.
// Takes emitContext (*ast_domain.DirectEmitContext) which holds the active body buffer.
// Takes hopCount (int) which tracks the current server redirect depth.
//
// Returns templater_dto.InternalMetadata which contains fallback metadata.
// Returns string which is the page's scoped CSS.
// Returns bool which reports whether the request was handled.
// Returns error when fallback execution fails.
func (r *CompiledManifestRunner) fallbackWhenDirectUnavailable(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	emitContext *ast_domain.DirectEmitContext,
	hopCount int,
) (templater_dto.InternalMetadata, string, bool, error) {
	emitContext.ResetForRedirect()
	if hopCount == 0 {
		return templater_dto.InternalMetadata{}, "", false, nil
	}
	return r.finishRedirectFallbackDirect(ctx, pageDef, request, emitContext, hopCount)
}

// finishRedirectFallbackDirect executes a non-direct server redirect target via BuildAST
// and streams its output into emitContext so an already-executed hop 0 never runs a
// second time.
//
// Takes pageDef (templater_dto.PageDefinition) which identifies the redirect target.
// Takes request (*http.Request) which provides the HTTP request data.
// Takes emitContext (*ast_domain.DirectEmitContext) which receives the rendered body
// bytes.
// Takes hopCount (int) which tracks the current redirect depth.
//
// Returns templater_dto.InternalMetadata which holds the target page's metadata.
// Returns string which is the target page's scoped CSS.
// Returns bool which is always true because the request was handled.
// Returns error when running the target page fails.
func (r *CompiledManifestRunner) finishRedirectFallbackDirect(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	emitContext *ast_domain.DirectEmitContext,
	hopCount int,
) (templater_dto.InternalMetadata, string, bool, error) {
	astRoot, internalMetadata, styling, err := r.runPageWithRedirectLoop(ctx, pageDef, request, hopCount)
	if err != nil {
		return templater_dto.InternalMetadata{}, "", true, err
	}
	if internalMetadata.ClientRedirect != "" || internalMetadata.ServerRedirect != "" {
		releaseUnrendered(astRoot)
		return internalMetadata, styling, true, nil
	}
	if astRoot != nil {
		if astRoot.DirectBody != nil {
			astRoot.WriteDirectBody(emitContext)
		} else if len(astRoot.RootNodes) > 0 {
			emitContext.Nodes(astRoot.RootNodes, nil)
		}
		ast_domain.PutTree(astRoot)
	}
	return internalMetadata, styling, true, nil
}

// handleRedirectLoopError returns an error when the maximum redirect hops are exceeded.
//
// Takes originalPath (string) which is the path that caused the loop.
//
// Returns *ast_domain.TemplateAST which is always nil on error.
// Returns templater_dto.InternalMetadata which is always empty on error.
// Returns string which is always empty on error.
// Returns error when the redirect hop limit has been exceeded.
func (*CompiledManifestRunner) handleRedirectLoopError(
	ctx context.Context,
	originalPath string,
) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
	ctx, l := logger_domain.From(ctx, log)

	err := fmt.Errorf("maximum server redirect hops (%d) exceeded for %s", maxServerRedirectHops, originalPath)
	l.Error(ctx, "Server redirect loop detected",
		logger_domain.Error(err),
		logger_domain.String("path", originalPath))
	CompiledManifestRunnerRunPageErrorCount.Add(ctx, 1)
	return nil, templater_dto.InternalMetadata{}, "", err
}

// preparePageExecution retrieves the page entry and prepares request data.
//
// Takes pageDef (templater_dto.PageDefinition) which defines the page to load.
// Takes request (*http.Request) which provides the incoming HTTP request data.
//
// Returns templater_domain.PageEntryView which is the loaded page entry.
// Returns *templater_dto.RequestData which contains parsed request information.
// Returns error when the page entry cannot be found or request parsing fails.
func (r *CompiledManifestRunner) preparePageExecution(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
) (templater_domain.PageEntryView, *templater_dto.RequestData, error) {
	ctx, l := logger_domain.From(ctx, log)

	pageEntry, err := r.GetPageEntry(ctx, pageDef.OriginalPath)
	if err != nil {
		l.Error(ctx, "Failed to get page entry from manifest store",
			logger_domain.Error(err),
			logger_domain.String(logFieldPath, pageDef.OriginalPath))
		CompiledManifestRunnerRunPageErrorCount.Add(ctx, 1)
		return nil, nil, fmt.Errorf("getting page entry for %q: %w", pageDef.OriginalPath, err)
	}

	requestData, err := r.prepareRequestData(ctx, pageDef, request, pageEntry)
	if err != nil {
		return nil, nil, err
	}

	return pageEntry, requestData, nil
}

// prepareRequestData parses HTTP request data and binds i18n stores for an already
// resolved page entry.
//
// Takes pageDef (templater_dto.PageDefinition) which defines the page to load.
// Takes request (*http.Request) which provides the incoming HTTP request data.
// Takes pageEntry (templater_domain.PageEntryView) which supplies the page's local i18n
// store.
//
// Returns *templater_dto.RequestData which contains parsed request information.
// Returns error when request parsing fails.
func (r *CompiledManifestRunner) prepareRequestData(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	pageEntry templater_domain.PageEntryView,
) (*templater_dto.RequestData, error) {
	ctx, l := logger_domain.From(ctx, log)

	requestData, err := templater_domain.ParseRequestData(request, r.defaultLocale)
	if err != nil {
		l.Error(ctx, "Failed to parse incoming request data",
			logger_domain.Error(err),
			logger_domain.String("path", pageDef.NormalisedPath))
		CompiledManifestRunnerRunPageErrorCount.Add(ctx, 1)
		return nil, fmt.Errorf("bad request for %s: %w", pageDef.NormalisedPath, err)
	}

	if r.i18nService != nil {
		if store := r.i18nService.GetStore(); store != nil {
			requestData.SetI18n(store, pageEntry.GetLocalStore(), r.i18nService.GetStrBufPool())
		}
	}

	return requestData, nil
}

// handleServerRedirect handles a server-side redirect by fetching the target page.
//
// Takes redirectURL (string) which is the target URL to redirect to.
// Takes request (*http.Request) which provides the original request context.
// Takes hopCount (int) which tracks the current redirect depth.
//
// Returns *ast_domain.TemplateAST which contains the parsed template from the redirected
// page.
// Returns templater_dto.InternalMetadata which holds metadata from processing.
// Returns string which provides the final resolved path.
// Returns error when the redirect fails or exceeds the maximum hop count.
func (r *CompiledManifestRunner) handleServerRedirect(
	ctx context.Context,
	redirectURL string,
	request *http.Request,
	hopCount int,
) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
	return r.runPageWithRedirectLoop(ctx, serverRedirectPage(ctx, redirectURL, hopCount), request, hopCount+1)
}

// NewCompiledManifestRunner creates a new production runner. Its sole dependency is the
// ManifestStoreView, which has already loaded and linked all components.
//
// Takes store (templater_domain.ManifestStoreView) which provides read access to compiled
// manifest entries.
// Takes i18nService (i18n_domain.Service) which provides translation stores for request
// data; nil disables translations.
// Takes defaultLocale (string) which is the fallback locale for request parsing when none
// is specified.
//
// Returns templater_domain.ManifestRunnerPort which is the configured runner ready for
// handling production requests.
func NewCompiledManifestRunner(store templater_domain.ManifestStoreView, i18nService i18n_domain.Service, defaultLocale string) templater_domain.ManifestRunnerPort {
	return &CompiledManifestRunner{
		store:         store,
		i18nService:   i18nService,
		defaultLocale: defaultLocale,
	}
}

// serverRedirectPage traces a server-side redirect and returns the definition of the page
// it fetches.
//
// Takes redirectURL (string) which is the target URL to redirect to.
// Takes hopCount (int) which is the current redirect depth.
//
// Returns templater_dto.PageDefinition which identifies the target page.
func serverRedirectPage(ctx context.Context, redirectURL string, hopCount int) templater_dto.PageDefinition {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "ServerRedirect detected, fetching alternate page",
		logger_domain.String("targetURL", redirectURL),
		logger_domain.Int("currentHop", hopCount))

	return templater_dto.PageDefinition{
		OriginalPath:   normaliseServerRedirectPath(redirectURL),
		NormalisedPath: redirectURL,
		TemplateHTML:   "",
	}
}

// normaliseServerRedirectPath converts a URL path to a manifest key by removing the
// leading slash and adding the pages folder prefix with the .pk file extension.
//
// Takes urlPath (string) which is the URL path to convert (e.g. "/about" or "/").
//
// Returns string which is the manifest key (e.g. "pages/about.pk" or "pages/index.pk").
func normaliseServerRedirectPath(urlPath string) string {
	path := cmp.Or(strings.TrimPrefix(urlPath, "/"), "index")

	return "pages/" + path + ".pk"
}
