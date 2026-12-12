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
	"html"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

// routeType groups route patterns by how specific they are. Static routes are most
// specific, then dynamic segments, then catch-alls.
type routeType int

const (
	// routeTypeStatic represents routes with no dynamic segments (e.g., "/docs", "/about").
	routeTypeStatic routeType = iota

	// routeTypeDynamic represents routes with dynamic segments (e.g., "/docs/{id}").
	routeTypeDynamic

	// routeTypeCatchAll represents catch-all routes (e.g., "/docs/{path}*").
	routeTypeCatchAll
)

const (
	// pathSeparator is the separator used between path segments.
	pathSeparator = "/"
)

// ManifestStore is the runtime representation of the compiled manifest. It implements
// ManifestStoreView and loads static data from a provider (JSON or FlatBuffers),
// dynamically linking it with the live function pointers registered by the compiled
// components' init() functions.
type ManifestStore struct {
	// registry provides template functions; uses the global registry if nil.
	registry templater_domain.FunctionRegistry

	// pages maps source paths to page entries for template lookup.
	pages map[string]*PageEntry

	// partials maps partial names to their page entries.
	partials map[string]*PageEntry

	// emails maps email template paths to their page entries.
	emails map[string]*PageEntry

	// pdfs maps PDF template paths to their page entries.
	pdfs map[string]*PageEntry

	// errorPages maps HTTP status codes to sorted lists of error page entries. Each list is
	// sorted by scope specificity (longest ScopePath first) so the most specific error page
	// for a request path is found first.
	errorPages map[int][]*errorPageEntry

	// rangeErrorPages holds range-based error pages (e.g., !400-499.pk). Sorted by scope
	// specificity (longest ScopePath first).
	rangeErrorPages []*rangeErrorPageEntry

	// catchAllErrorPages holds catch-all error pages (!error.pk). Sorted by scope
	// specificity (longest ScopePath first).
	catchAllErrorPages []*errorPageEntry

	// jsArtefactToPartialName maps JS artefact IDs to their partial names, enabling the
	// frontend to scope partial JS functions by their friendly partial name (e.g.,
	// "modal-wrapper") rather than the hashed ID. It comes from the manifest and holds every
	// partial with a script, public or not.
	jsArtefactToPartialName map[string]string

	// baseDir is the project root folder used to build full paths from relative paths in
	// runtime error messages.
	baseDir string

	// keys holds all template keys sorted by route specificity.
	keys []string
}

// errorPageEntry pairs an error page's scope path with its linked PageEntry for runtime
// rendering.
type errorPageEntry struct {
	// pageEntry is the linked page entry used for rendering.
	pageEntry *PageEntry

	// scopePath is the URL path prefix this error page covers (e.g., "/", "/app/").
	scopePath string
}

// rangeErrorPageEntry extends errorPageEntry with status code range bounds.
type rangeErrorPageEntry struct {
	errorPageEntry

	// statusCodeMin is the lower bound of the range (inclusive).
	statusCodeMin int

	// statusCodeMax is the upper bound of the range (inclusive).
	statusCodeMax int
}

// ErrorPageDispatch holds the routing metadata for an error page entry. It is set on
// PageEntry when the entry originates from an error page (!NNN.pk, !NNN-NNN.pk, or
// !error.pk) so the interpreted store can look the entry up by status code and scope
// without a parallel indexing structure.
type ErrorPageDispatch struct {
	// ScopePath is the URL path prefix this error page covers, derived from the directory
	// the error page lives in relative to pages/.
	ScopePath string

	// StatusCode is the exact HTTP status code the page handles (non-zero only for exact
	// !NNN.pk entries).
	StatusCode int

	// StatusCodeMin is the lower bound of a range error page (non-zero only for !NNN-NNN.pk
	// entries).
	StatusCodeMin int

	// StatusCodeMax is the upper bound of a range error page (non-zero only for !NNN-NNN.pk
	// entries).
	StatusCodeMax int

	// IsCatchAll is true for !error.pk pages that handle every status.
	IsCatchAll bool
}

// PageEntry is the concrete, in-memory implementation of the PageEntryView interface. It
// holds both the static data loaded from the manifest file and the dynamic function
// pointers retrieved from the runtime registry.
type PageEntry struct {
	// ModTime is when the page was last modified.
	ModTime time.Time

	// ErrorDispatch carries error page routing metadata when the entry originates from a
	// !NNN.pk/!NNN-NNN.pk/!error.pk file; nil for regular pages and partials.
	ErrorDispatch *ErrorPageDispatch

	// registry is the function registry used to look up compiled functions. It is injected
	// from the ManifestStore; nil uses the default registry.
	registry templater_domain.FunctionRegistry

	// astFunc holds the compiled AST builder for this component, set by LinkFuncs or
	// SetASTFunc.
	astFunc templater_domain.ASTFunc

	// directRenderFunc holds the compiled RenderDirect entry point for island-free HTML
	// components, set by LinkFuncs or SetDirectRenderFunc.
	directRenderFunc templater_domain.DirectRenderFunc

	// cachePolicyFunc returns the cache policy for a given request.
	cachePolicyFunc templater_domain.CachePolicyFunc

	// middlewareFunc returns the middleware chain for this page.
	middlewareFunc templater_domain.MiddlewareFunc

	// supportedLocalesFunc returns the list of supported locales for this page.
	supportedLocalesFunc templater_domain.SupportedLocalesFunc

	// authPolicyFunc returns the auth requirements for this page.
	authPolicyFunc templater_domain.AuthPolicyFunc

	// previewFunc returns preview scenarios for dev-mode previewing.
	previewFunc templater_domain.PreviewFunc

	// jsArtefactToPartialName maps JS artefact IDs to partial names. Used by
	// GetJSScriptMetas for frontend function scoping; an empty string means a page-level
	// script.
	jsArtefactToPartialName map[string]string

	// localStore holds the pre-built translation Store for this page's local translations,
	// built once at manifest load time from LocalTranslations.
	localStore *i18n_domain.Store

	// baseDir is the project root folder used to make relative paths into full paths when
	// showing runtime errors.
	baseDir string

	// cachedJSScriptMetas holds pre-computed JS script metadata to avoid per-request
	// allocations. Computed once during manifest loading.
	cachedJSScriptMetas []templater_dto.JSScriptMeta

	// ManifestPageEntry contains static metadata loaded from the manifest file.
	pagecontract_dto.ManifestPageEntry

	// cachedStaticMetadata holds pre-computed static metadata (AssetRefs, CustomTags,
	// SupportedLocales) to avoid per-request allocations.
	cachedStaticMetadata templater_dto.InternalMetadata
}

var (
	_ templater_domain.ManifestStoreView = (*ManifestStore)(nil)

	_ templater_domain.PageEntryView = (*PageEntry)(nil)

	// missingAuthPolicyWarnings records the package paths already warned about a declared
	// but unlinked auth policy, so each is logged once.
	missingAuthPolicyWarnings sync.Map
)

// ManifestStoreOption is a function type that sets options for a ManifestStore.
type ManifestStoreOption func(*ManifestStore)

// LoadManifestStore links manifest entries to registered functions.
//
// Exact routes are checked before dynamic routes.
//
// Takes provider (pagecontract_domain.ManifestProviderPort) which loads the manifest
// data.
// Takes opts (...ManifestStoreOption) which configure the store.
//
// Returns *ManifestStore which contains the linked entries.
// Returns error when the provider cannot load the manifest.
func LoadManifestStore(ctx context.Context, provider pagecontract_domain.ManifestProviderPort, opts ...ManifestStoreOption) (*ManifestStore, error) {
	manifest, err := provider.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to load manifest: %w", err)
	}

	store := &ManifestStore{
		pages:                   make(map[string]*PageEntry, len(manifest.Pages)),
		partials:                make(map[string]*PageEntry, len(manifest.Partials)),
		emails:                  make(map[string]*PageEntry, len(manifest.Emails)),
		pdfs:                    make(map[string]*PageEntry, len(manifest.Pdfs)),
		errorPages:              make(map[int][]*errorPageEntry),
		keys:                    make([]string, 0, len(manifest.Pages)+len(manifest.Partials)+len(manifest.Emails)+len(manifest.Pdfs)),
		registry:                templater_domain.GetDefaultRegistry(),
		jsArtefactToPartialName: manifest.PartialScripts,
		rangeErrorPages:         nil,
		catchAllErrorPages:      nil,
		baseDir:                 "",
	}

	for _, opt := range opts {
		opt(store)
	}

	processPartials(store, manifest.Partials)
	processPages(ctx, store, manifest.Pages)
	processEmails(store, manifest.Emails)
	processPdfs(store, manifest.Pdfs)
	processErrorPages(store, manifest.ErrorPages)

	sortKeysByRouteSpecificity(store)
	warnUnlinkedPages(ctx, store)
	return store, nil
}

// FindErrorPage looks up the most specific error page for the given HTTP status code and
// request path, using a three-tier fallback chain (exact match, range match, catch-all)
// where the longest matching ScopePath takes priority within each tier.
//
// Takes statusCode (int) which is the HTTP status code to find a page for.
// Takes requestPath (string) which is the URL path being requested.
//
// Returns PageEntryView which is the matching error page entry.
// Returns bool which is true if a matching error page was found.
func (s *ManifestStore) FindErrorPage(statusCode int, requestPath string) (templater_domain.PageEntryView, bool) {
	if entry, ok := s.findExactErrorPage(statusCode, requestPath); ok {
		return entry, true
	}
	if entry, ok := s.findRangeErrorPage(statusCode, requestPath); ok {
		return entry, true
	}
	return s.findCatchAllErrorPage(requestPath)
}

// LinkFuncs connects a static manifest entry to the compiled functions that were
// registered under its package path during the application's init phase.
func (pe *PageEntry) LinkFuncs() {
	pe.LinkFuncsFor(pe.PackagePath)
}

// LinkFuncsFor connects the entry to every function registered under packagePath and
// rebuilds the cached JS script and static metadata. The compiled manifest store and the
// interpreted build both link through here, so a newly registered function kind only
// needs adding once.
//
// Takes packagePath (string) which is the registry key the component's functions were
// registered under.
func (pe *PageEntry) LinkFuncsFor(packagePath string) {
	registry := pe.registry
	if registry == nil {
		registry = templater_domain.GetDefaultRegistry()
	}

	pe.astFunc, _ = registry.GetASTFunc(packagePath)
	pe.directRenderFunc, _ = registry.GetDirectRenderFunc(packagePath)
	pe.cachePolicyFunc = registry.GetCachePolicyFunc(packagePath)
	pe.middlewareFunc = registry.GetMiddlewareFunc(packagePath)
	pe.supportedLocalesFunc = registry.GetSupportedLocalesFunc(packagePath)
	pe.authPolicyFunc, _ = registry.GetAuthPolicyFunc(packagePath)
	pe.previewFunc, _ = registry.GetPreviewFunc(packagePath)
	pe.initialiseCachedJSScriptMetas()
	pe.initialiseCachedStaticMetadata()
}

// SetBaseDir sets the project root directory used to build full paths from relative paths
// in runtime error diagnostics.
//
// Takes dir (string) which specifies the project root directory path.
func (pe *PageEntry) SetBaseDir(dir string) {
	pe.baseDir = dir
}

// SetJSArtefactToPartialNameMap sets the shared mapping from JS artefact IDs to partial
// names. This is used by initialiseCachedJSScriptMetas to populate the PartialName field
// for frontend function scoping.
//
// Takes m (map[string]string) which maps artefact IDs to partial names.
func (pe *PageEntry) SetJSArtefactToPartialNameMap(m map[string]string) {
	pe.jsArtefactToPartialName = m
}

// InitialiseLocalStore builds the pre-computed translation store from LocalTranslations
// if any are present.
//
// This must be called during entry setup for pages and emails that use component-scoped
// i18n. Templates that cannot be parsed render as literal text; they are reported as
// warnings when the component is compiled, so loading stays silent.
func (pe *PageEntry) InitialiseLocalStore(ctx context.Context) {
	if len(pe.LocalTranslations) > 0 {
		store := i18n_domain.NewStore("")
		store.AddAllTranslations(ctx, pe.LocalTranslations)
		pe.localStore = store
	}
}

// GetStaticMetadata returns a pointer to the pre-computed static metadata. This avoids
// per-request allocations for probe operations.
//
// Returns *templater_dto.InternalMetadata which contains the cached static metadata. The
// caller MUST NOT modify this data.
func (pe *PageEntry) GetStaticMetadata() *templater_dto.InternalMetadata {
	return &pe.cachedStaticMetadata
}

// SetASTFunc sets the function used to build the AST.
//
// Takes registryFunction (templater_domain.ASTFunc) which is the function to build the
// AST.
func (pe *PageEntry) SetASTFunc(registryFunction templater_domain.ASTFunc) {
	pe.astFunc = registryFunction
}

// SetDirectRenderFunc sets the direct render function for this page entry.
//
// Takes registryFunction (templater_domain.DirectRenderFunc) which renders the component
// straight into a DirectEmitContext.
func (pe *PageEntry) SetDirectRenderFunc(registryFunction templater_domain.DirectRenderFunc) {
	pe.directRenderFunc = registryFunction
}

// HasDirectRender reports whether a compiled RenderDirect function is linked for this
// component.
//
// Returns bool which is true when RenderDirect can be called.
func (pe *PageEntry) HasDirectRender() bool {
	return pe.directRenderFunc != nil
}

// RenderDirect executes the compiled RenderDirect function, writing the component body
// straight into ec without allocating a TemplateAST.
//
// Takes r (*templater_dto.RequestData) which provides the request context.
// Takes props (any) which supplies optional component props.
// Takes ec (*ast_domain.DirectEmitContext) which receives the rendered body bytes.
//
// Returns templater_dto.InternalMetadata which holds the component's metadata.
// Returns bool which is false when no RenderDirect function is linked.
func (pe *PageEntry) RenderDirect(
	r *templater_dto.RequestData,
	props any,
	ec *ast_domain.DirectEmitContext,
) (templater_dto.InternalMetadata, bool) {
	if pe.directRenderFunc == nil {
		return templater_dto.InternalMetadata{}, false
	}
	metadata, diagnostics := pe.directRenderFunc(r, props, ec)
	if len(diagnostics) > 0 {
		pe.logRenderDiagnostics(r.Context(), diagnostics)
	}
	return metadata, true
}

// SetCachePolicyFunc sets the cache policy function for this page entry.
//
// Takes registryFunction (CachePolicyFunc) which specifies the cache policy to apply.
func (pe *PageEntry) SetCachePolicyFunc(registryFunction templater_domain.CachePolicyFunc) {
	pe.cachePolicyFunc = registryFunction
}

// SetMiddlewareFunc sets the middleware function pointer directly.
//
// Takes registryFunction (MiddlewareFunc) which provides the middleware handling logic.
func (pe *PageEntry) SetMiddlewareFunc(registryFunction templater_domain.MiddlewareFunc) {
	pe.middlewareFunc = registryFunction
}

// SetSupportedLocalesFunc sets the function used to look up supported locales.
//
// Takes registryFunction (SupportedLocalesFunc) which provides the locale lookup
// function.
func (pe *PageEntry) SetSupportedLocalesFunc(registryFunction templater_domain.SupportedLocalesFunc) {
	pe.supportedLocalesFunc = registryFunction
}

// GetASTRoot executes the compiled BuildAST function for the component.
//
// If the function was not found in the registry, it returns a diagnostic AST to display
// the error.
//
// Takes r (*templater_dto.RequestData) which provides the request context for AST
// generation.
//
// Returns *ast_domain.TemplateAST which is the generated AST for the component.
// Returns templater_dto.InternalMetadata which contains metadata from the AST function.
func (pe *PageEntry) GetASTRoot(r *templater_dto.RequestData) (*ast_domain.TemplateAST, templater_dto.InternalMetadata) {
	return pe.GetASTRootWithProps(r, nil)
}

// GetASTRootWithProps executes the compiled BuildAST function with the provided props
// data.
//
// Takes r (*templater_dto.RequestData) which provides the request context.
// Takes props (any) which contains the properties to pass to the AST function.
//
// Returns *ast_domain.TemplateAST which is the generated template AST, or an error AST if
// the function is not registered.
// Returns templater_dto.InternalMetadata which contains metadata from the AST generation.
func (pe *PageEntry) GetASTRootWithProps(r *templater_dto.RequestData, props any) (*ast_domain.TemplateAST, templater_dto.InternalMetadata) {
	if pe.astFunc == nil {
		registry := pe.registry
		if registry == nil {
			registry = templater_domain.GetDefaultRegistry()
		}

		var err error
		if len(registry.List()) == 0 {
			err = fmt.Errorf(
				"AST function for component '%s' (package: %s) not found: the runtime registry is empty. "+
					"Add a blank import to your main.go:  _ \"<module>/dist\"",
				pe.OriginalSourcePath,
				pe.PackagePath,
			)
		} else {
			err = fmt.Errorf(
				"AST function for component '%s' (package: %s) not found in runtime registry; "+
					"the generated code in dist/ may be out of date; try re-running the generator",
				pe.OriginalSourcePath,
				pe.PackagePath,
			)
		}
		return buildErrorAST(err, pe.OriginalSourcePath), templater_dto.InternalMetadata{}
	}

	ast, metadata, diagnostics := pe.astFunc(r, props)
	if len(diagnostics) > 0 {
		pe.logRenderDiagnostics(r.Context(), diagnostics)
	}
	return ast, metadata
}

// GetKeys returns a sorted list of all known component paths, including both pages and
// partials.
//
// Returns []string which contains the component paths in sorted order.
func (s *ManifestStore) GetKeys() []string {
	return s.keys
}

// GetPageEntry provides a unified lookup for pages, partials, and emails by their
// original source path.
//
// Takes path (string) which is the original source path to look up.
//
// Returns templater_domain.PageEntryView which is the found entry.
// Returns bool which indicates whether the entry was found.
func (s *ManifestStore) GetPageEntry(path string) (templater_domain.PageEntryView, bool) {
	if entry, ok := s.pages[path]; ok {
		return entry, true
	}
	if entry, ok := s.partials[path]; ok {
		return entry, true
	}
	if entry, ok := s.emails[path]; ok {
		return entry, true
	}
	if entry, ok := s.pdfs[path]; ok {
		return entry, true
	}
	return nil, false
}

// GetIsPage determines if the entry is a page or a partial based on its route patterns.
//
// Returns bool which is true if the entry is a page, false if it is a partial.
func (pe *PageEntry) GetIsPage() bool {
	for _, pattern := range pe.RoutePatterns {
		return pattern != "" && !strings.HasPrefix(pattern, "/_piko/")
	}
	return false
}

// GetCachePolicy executes the compiled CachePolicy function for the component.
//
// Takes r (*templater_dto.RequestData) which provides the request context.
//
// Returns templater_dto.CachePolicy which specifies the caching behaviour; caching is
// disabled when no function is linked.
func (pe *PageEntry) GetCachePolicy(r *templater_dto.RequestData) templater_dto.CachePolicy {
	if pe.cachePolicyFunc == nil {
		return templater_dto.CachePolicy{}
	}
	return pe.cachePolicyFunc(r)
}

// GetMiddlewares executes the compiled Middlewares function for the component.
//
// Returns []func(http.Handler) http.Handler which contains the middleware chain for this
// page entry, or nil when no function is linked.
func (pe *PageEntry) GetMiddlewares() []func(http.Handler) http.Handler {
	if pe.middlewareFunc == nil {
		return nil
	}
	return pe.middlewareFunc()
}

// GetHasAuthPolicy reports whether the page declares auth requirements.
//
// Returns bool which is true when an AuthPolicy function is registered.
func (pe *PageEntry) GetHasAuthPolicy() bool {
	return pe.HasAuthPolicy
}

// GetAuthPolicy executes the compiled AuthPolicy function for the component.
//
// It fails closed. When the page declares an auth policy but no function is linked (for
// example because the generated code is stale), the returned policy requires an
// authenticated user, and the missing function is logged once per package.
//
// Takes r (*templater_dto.RequestData) which provides request details.
//
// Returns daemon_dto.AuthPolicy which specifies the auth requirements.
func (pe *PageEntry) GetAuthPolicy(r *templater_dto.RequestData) daemon_dto.AuthPolicy {
	if pe.authPolicyFunc != nil {
		return pe.authPolicyFunc(r)
	}
	if !pe.HasAuthPolicy {
		return daemon_dto.AuthPolicy{}
	}
	warnMissingAuthPolicy(r, pe.PackagePath)
	return daemon_dto.AuthPolicy{Roles: nil, Required: true}
}

// GetSupportedLocales executes the compiled SupportedLocales function.
//
// Returns []string which contains the locale codes supported by this page, or nil when no
// function is linked.
func (pe *PageEntry) GetSupportedLocales() []string {
	if pe.supportedLocalesFunc == nil {
		return nil
	}
	return pe.supportedLocalesFunc()
}

// GetStyling returns the combined and scoped CSS for the component.
//
// Returns string which contains the CSS style block for this page entry.
func (pe *PageEntry) GetStyling() string {
	return pe.StyleBlock
}

// GetAssetRefs returns the static list of asset references.
//
// Returns []pagecontract_dto.AssetRef which contains the page's asset references.
func (pe *PageEntry) GetAssetRefs() []pagecontract_dto.AssetRef {
	return pe.AssetRefs
}

// GetCustomTags returns the static list of potential custom tags.
//
// Returns []string which contains the allowed custom tag names.
func (pe *PageEntry) GetCustomTags() []string {
	return pe.CustomTags
}

// GetHasCachePolicy returns the static boolean flag from the manifest.
//
// Returns bool which is true if the page has a cache policy defined.
func (pe *PageEntry) GetHasCachePolicy() bool {
	return pe.HasCachePolicy
}

// GetHasMiddleware returns the static boolean flag from the manifest.
//
// Returns bool which indicates whether the page uses middleware.
func (pe *PageEntry) GetHasMiddleware() bool {
	return pe.HasMiddleware
}

// GetHasSupportedLocales returns the static boolean flag from the manifest.
//
// Returns bool which indicates whether the page has supported locales defined.
func (pe *PageEntry) GetHasSupportedLocales() bool {
	return pe.HasSupportedLocales
}

// GetHasPreview reports whether this component defines a Preview function.
//
// Returns bool which is true when a Preview function is registered.
func (pe *PageEntry) GetHasPreview() bool {
	return pe.HasPreview
}

// GetPreviewScenarios returns the preview scenarios for this component.
//
// Returns []templater_dto.PreviewScenario which contains the scenarios, or nil if no
// Preview function is defined.
func (pe *PageEntry) GetPreviewScenarios() []templater_dto.PreviewScenario {
	if pe.previewFunc == nil {
		return nil
	}
	return pe.previewFunc()
}

// GetLocalStore returns the pre-built translation Store for this page's local
// translations. Returns nil if the page has no local translations.
//
// Returns *i18n_domain.Store which provides pre-parsed, zero-allocation lookups for
// component-scoped translations.
func (pe *PageEntry) GetLocalStore() *i18n_domain.Store {
	return pe.localStore
}

// GetJSScriptMetas returns metadata for all client-side JavaScript modules needed by this
// page.
//
// This includes the page's own script plus scripts from all embedded partials. Each
// artefact ID is resolved to the standard asset serving URL pattern. Partial scripts
// include their friendly partial name for frontend function scoping.
//
// Returns []templater_dto.JSScriptMeta which contains script URLs and partial names, or
// nil if there are no scripts.
func (pe *PageEntry) GetJSScriptMetas() []templater_dto.JSScriptMeta {
	return pe.cachedJSScriptMetas
}

// GetOriginalPath returns the project-relative source path.
//
// Returns string which is the path to the original source file.
func (pe *PageEntry) GetOriginalPath() string {
	return pe.OriginalSourcePath
}

// GetRoutePattern returns the first route pattern from RoutePatterns.
//
// This is primarily used for partials (which have a single pattern) and for logging. For
// pages with i18n routing, use GetRoutePatterns instead.
//
// Returns string which is the first route pattern, or empty if none exist.
func (pe *PageEntry) GetRoutePattern() string {
	for _, pattern := range pe.RoutePatterns {
		return pattern
	}
	return ""
}

// GetRoutePatterns returns the full map of route patterns with their locale keys.
//
// Returns map[string]string which maps locale keys to their route patterns.
func (pe *PageEntry) GetRoutePatterns() map[string]string {
	return pe.RoutePatterns
}

// GetI18nStrategy returns the internationalisation strategy for the page.
//
// Returns string which is the strategy name from the manifest entry.
func (pe *PageEntry) GetI18nStrategy() string {
	return pe.I18nStrategy
}

// GetMiddlewareFuncName returns the original name of the middleware function, used for
// runtime logging, debugging, and observability.
//
// Returns string which is the middleware function name from the manifest.
func (pe *PageEntry) GetMiddlewareFuncName() string {
	return pe.MiddlewareFuncName
}

// GetCachePolicyFuncName returns the original name of the cache policy function, useful
// for runtime logging and debugging.
//
// Returns string which is the function name from the manifest.
func (pe *PageEntry) GetCachePolicyFuncName() string {
	return pe.CachePolicyFuncName
}

// GetIsE2EOnly reports whether this entry is from the e2e/ directory. E2E components are
// only served when Build.E2EMode is enabled at runtime.
//
// Returns bool which is true if this is an E2E-only component.
func (pe *PageEntry) GetIsE2EOnly() bool {
	return pe.IsE2EOnly
}

// logRenderDiagnostics logs the most severe render diagnostic.
//
// Errors include formatted details on stderr. Warnings include diagnostic codes and a
// documentation link.
//
// Takes diagnostics ([]*pagecontract_dto.RuntimeDiagnostic) which are the render
// diagnostics to log.
func (pe *PageEntry) logRenderDiagnostics(ctx context.Context, diagnostics []*pagecontract_dto.RuntimeDiagnostic) {
	_, l := logger_domain.From(ctx, log)
	diagnosticCount := logger_domain.Int("diagnostic_count", len(diagnostics))

	if maxDiagnosticSeverity(diagnostics) >= pagecontract_dto.Error {
		l.Error(ctx, "Error running AST function", diagnosticCount)
		_, _ = fmt.Fprintf(os.Stderr, "\n%s\n", pagecontract_domain.FormatRuntimeDiagnostics(diagnostics, pe.baseDir))
		return
	}

	first := firstDiagnostic(diagnostics)
	if first == nil {
		l.Warn(ctx, "AST function reported diagnostics", diagnosticCount)
		return
	}
	l.Warn(ctx, "AST function reported diagnostics",
		diagnosticCount,
		logger_domain.String("codes", strings.Join(diagnosticCodes(diagnostics), ",")),
		logger_domain.String("first", fmt.Sprintf("%s:%d:%d: %s", first.SourcePath, first.Line, first.Column, first.Message)),
		logger_domain.String("docs", ast_domain.DiagnosticDocsURL(first.Code)),
	)
}

// initialiseCachedJSScriptMetas pre-computes JS script metadata once during manifest load
// to avoid per-request allocations.
func (pe *PageEntry) initialiseCachedJSScriptMetas() {
	ids := pe.JSArtefactIDs
	if len(ids) == 0 {
		return
	}
	pe.cachedJSScriptMetas = make([]templater_dto.JSScriptMeta, len(ids))
	for i, id := range ids {
		pe.cachedJSScriptMetas[i] = templater_dto.JSScriptMeta{
			URL:         "/_piko/assets/" + id,
			PartialName: pe.jsArtefactToPartialName[id],
			SRIHash:     "",
		}
	}
}

// initialiseCachedStaticMetadata pre-computes static metadata once during manifest load
// to avoid per-request struct allocations in ProbePage/ProbePartial.
func (pe *PageEntry) initialiseCachedStaticMetadata() {
	metadata := templater_dto.InternalMetadata{}
	metadata.AssetRefs = pe.AssetRefs
	metadata.CustomTags = pe.CustomTags
	metadata.SupportedLocales = pe.GetSupportedLocales()
	metadata.UsesCaptcha = pe.UsesCaptcha
	pe.cachedStaticMetadata = metadata
}

// ListPreviewEntries returns all manifest entries that have a Preview function defined,
// sorted by source path.
//
// Returns []templater_domain.PreviewCatalogueEntry which contains the filtered and sorted
// preview entries.
func (s *ManifestStore) ListPreviewEntries() []templater_domain.PreviewCatalogueEntry {
	var entries []templater_domain.PreviewCatalogueEntry

	collectFrom := func(componentMap map[string]*PageEntry, componentType string) {
		for _, entry := range componentMap {
			if !entry.HasPreview || entry.previewFunc == nil {
				continue
			}
			scenarios := entry.previewFunc()
			entries = append(entries, templater_domain.PreviewCatalogueEntry{
				OriginalSourcePath: entry.OriginalSourcePath,
				ComponentType:      componentType,
				Scenarios:          scenarios,
			})
		}
	}

	collectFrom(s.pages, "page")
	collectFrom(s.partials, "partial")
	collectFrom(s.emails, "email")
	collectFrom(s.pdfs, "pdf")

	slices.SortFunc(entries, func(a, b templater_domain.PreviewCatalogueEntry) int {
		return cmp.Compare(a.OriginalSourcePath, b.OriginalSourcePath)
	})

	return entries
}

// findExactErrorPage searches for an error page matching the exact status code and
// request path scope.
//
// Takes statusCode (int) which is the HTTP status code to match.
// Takes requestPath (string) which is the URL path being requested.
//
// Returns templater_domain.PageEntryView which is the matching entry.
// Returns bool which is true when a match is found.
func (s *ManifestStore) findExactErrorPage(statusCode int, requestPath string) (templater_domain.PageEntryView, bool) {
	entries, ok := s.errorPages[statusCode]
	if !ok {
		return nil, false
	}
	for _, epe := range entries {
		if strings.HasPrefix(requestPath, epe.scopePath) {
			return epe.pageEntry, true
		}
	}
	return nil, false
}

// findRangeErrorPage searches for an error page whose status code range contains the
// given code and whose scope path matches the request path.
//
// Takes statusCode (int) which is the HTTP status code to match.
// Takes requestPath (string) which is the URL path being requested.
//
// Returns templater_domain.PageEntryView which is the matching entry.
// Returns bool which is true when a match is found.
func (s *ManifestStore) findRangeErrorPage(statusCode int, requestPath string) (templater_domain.PageEntryView, bool) {
	for _, rpe := range s.rangeErrorPages {
		if statusCode >= rpe.statusCodeMin && statusCode <= rpe.statusCodeMax {
			if strings.HasPrefix(requestPath, rpe.scopePath) {
				return rpe.pageEntry, true
			}
		}
	}
	return nil, false
}

// findCatchAllErrorPage searches for a catch-all error page whose scope path matches the
// request path.
//
// Takes requestPath (string) which is the URL path being requested.
//
// Returns templater_domain.PageEntryView which is the matching entry.
// Returns bool which is true when a match is found.
func (s *ManifestStore) findCatchAllErrorPage(requestPath string) (templater_domain.PageEntryView, bool) {
	for _, epe := range s.catchAllErrorPages {
		if strings.HasPrefix(requestPath, epe.scopePath) {
			return epe.pageEntry, true
		}
	}
	return nil, false
}

// warnUnlinkedPages checks whether any pages failed to link their AST functions from the
// runtime registry and logs a diagnostic warning. If the registry is entirely empty it
// hints at a missing dist import.
//
// Takes store (*ManifestStore) which is the manifest store to inspect for unlinked pages.
func warnUnlinkedPages(ctx context.Context, store *ManifestStore) {
	ctx, l := logger_domain.From(ctx, log)
	var unlinked []string
	for key, entry := range store.pages {
		if entry.astFunc == nil {
			unlinked = append(unlinked, key)
		}
	}
	if len(unlinked) == 0 {
		return
	}

	registry := store.registry
	if registry == nil {
		registry = templater_domain.GetDefaultRegistry()
	}

	if len(registry.List()) == 0 {
		l.Warn(ctx,
			"No component functions are registered in the runtime registry. "+
				"This usually means the generated dist package is not imported. "+
				"Add a blank import to your main.go:  _ \"<module>/dist\"",
			logger_domain.Int("unlinked_page_count", len(unlinked)),
		)
		_, _ = fmt.Fprintf(os.Stderr,
			"\n⚠ Piko: %d page(s) have no registered AST function because the runtime registry is empty.\n"+
				"  Add a blank import to your main.go:\n\n"+
				"      import _ \"<module>/dist\"\n\n"+
				"  This ensures the generated init() functions run and register your components.\n\n",
			len(unlinked),
		)
	} else {
		l.Warn(ctx,
			"Some pages could not be linked to their compiled AST functions. "+
				"The generated code in dist/ may be out of date; try re-running the generator.",
			logger_domain.Int("unlinked_page_count", len(unlinked)),
			logger_domain.String("example", unlinked[0]),
		)
	}
}

// WithBaseDir sets the project root directory for the manifest store. Used to build full
// paths from relative paths in runtime diagnostics, making error messages easier to use
// for IDE navigation.
//
// Takes baseDir (string) which specifies the project root directory path.
//
// Returns ManifestStoreOption which configures the base directory setting.
func WithBaseDir(baseDir string) ManifestStoreOption {
	return func(store *ManifestStore) {
		store.baseDir = baseDir
	}
}

// withRegistry sets a custom function registry, mainly for testing. If not set, the store
// uses the global default registry.
//
// Takes registry (FunctionRegistry) which provides the custom registry to use.
//
// Returns ManifestStoreOption which sets the registry on the store.
func withRegistry(registry templater_domain.FunctionRegistry) ManifestStoreOption {
	return func(store *ManifestStore) {
		store.registry = registry
	}
}

// processPages loads and links all page entries from the manifest.
//
// Takes store (*ManifestStore) which receives the processed page entries.
// Takes pages (map[string]pagecontract_dto.ManifestPageEntry) which contains the raw
// manifest page data to process.
func processPages(ctx context.Context, store *ManifestStore, pages map[string]pagecontract_dto.ManifestPageEntry) {
	for key := range pages {
		entry := NewPageEntry(pages[key])
		entry.jsArtefactToPartialName = store.jsArtefactToPartialName
		entry.InitialiseLocalStore(ctx)
		store.linkEntry(entry)
		store.pages[key] = entry
		store.keys = append(store.keys, key)
	}
}

// processPartials loads and links all partial entries, adapting them to the PageEntry
// structure.
//
// Partials use single-pattern routing with query-only locale detection.
//
// Takes store (*ManifestStore) which receives the processed partial entries.
// Takes partials (map[string]pagecontract_dto.ManifestPartialEntry) which provides the
// raw partial data to process.
func processPartials(store *ManifestStore, partials map[string]pagecontract_dto.ManifestPartialEntry) {
	for key, partialData := range partials {
		entry := NewPartialPageEntry(partialData)
		entry.jsArtefactToPartialName = store.jsArtefactToPartialName
		store.linkEntry(entry)
		store.partials[key] = entry
		store.keys = append(store.keys, key)
	}
}

// processEmails loads and links all email entries, adapting them to the PageEntry
// structure.
//
// Takes store (*ManifestStore) which receives the processed email entries.
// Takes emails (map[string]pagecontract_dto.ManifestEmailEntry) which provides the raw
// email manifest data to process.
func processEmails(store *ManifestStore, emails map[string]pagecontract_dto.ManifestEmailEntry) {
	for key, emailData := range emails {
		entry := NewEmailPageEntry(emailData)
		store.linkEntry(entry)
		store.emails[key] = entry
		store.keys = append(store.keys, key)
	}
}

// processPdfs loads and links the PDF entries from the manifest.
//
// Takes store (*ManifestStore) which receives the processed PDF entries.
// Takes pdfs (map[string]pagecontract_dto.ManifestPdfEntry) which provides the raw PDF
// manifest data to process.
func processPdfs(store *ManifestStore, pdfs map[string]pagecontract_dto.ManifestPdfEntry) {
	for key, pdfData := range pdfs {
		entry := NewPdfPageEntry(pdfData)
		store.linkEntry(entry)
		store.pdfs[key] = entry
		store.keys = append(store.keys, key)
	}
}

// processErrorPages loads and links error page entries from the manifest. Error pages are
// grouped by status code and sorted by scope specificity (longest scope path first) so
// the most specific error page is matched.
//
// Takes store (*ManifestStore) which receives the processed error page entries.
// Takes errorPages (map[string]pagecontract_dto.ManifestErrorPageEntry) which contains
// the raw error page data to process.
func processErrorPages(store *ManifestStore, errorPages map[string]pagecontract_dto.ManifestErrorPageEntry) {
	for key := range errorPages {
		epData := errorPages[key]
		entry := NewErrorPageEntry(epData)
		store.linkEntry(entry)

		baseEntry := &errorPageEntry{
			scopePath: epData.ScopePath,
			pageEntry: entry,
		}

		switch {
		case epData.IsCatchAll:
			store.catchAllErrorPages = append(store.catchAllErrorPages, baseEntry)
		case epData.StatusCodeMin > 0 && epData.StatusCodeMax > 0:
			store.rangeErrorPages = append(store.rangeErrorPages, &rangeErrorPageEntry{
				errorPageEntry: *baseEntry,
				statusCodeMin:  epData.StatusCodeMin,
				statusCodeMax:  epData.StatusCodeMax,
			})
		default:
			store.errorPages[epData.StatusCode] = append(store.errorPages[epData.StatusCode], baseEntry)
		}

		store.keys = append(store.keys, key)
		store.pages[key] = entry
	}

	for code := range store.errorPages {
		entries := store.errorPages[code]
		slices.SortFunc(entries, func(a, b *errorPageEntry) int {
			return cmp.Compare(len(b.scopePath), len(a.scopePath))
		})
	}
	slices.SortFunc(store.rangeErrorPages, func(a, b *rangeErrorPageEntry) int {
		return cmp.Compare(len(b.scopePath), len(a.scopePath))
	})
	slices.SortFunc(store.catchAllErrorPages, func(a, b *errorPageEntry) int {
		return cmp.Compare(len(b.scopePath), len(a.scopePath))
	})
}

// partialJSArtefactIDsToSlice converts a single JS artefact ID to a slice. This handles
// the partial manifest entry format where partials have a single JSArtefactID field that
// needs to be converted to the unified JSArtefactIDs slice.
//
// Takes id (string) which is the JS artefact ID, or empty if no script exists.
//
// Returns []string which contains the ID as a single-element slice, or nil if empty.
func partialJSArtefactIDsToSlice(id string) []string {
	if id == "" {
		return nil
	}
	return []string{id}
}

// sortKeysByRouteSpecificity sorts manifest keys so that static routes come before
// dynamic routes. This order is needed for correct matching in Chi's radix tree router.
//
// Sort priority (highest to lowest):
//   - Static routes (no dynamic parts) - e.g., "/docs", "/about"
//   - Dynamic segment routes - e.g., "/docs/{id}", "/{slug}"
//   - Catch-all routes - e.g., "/docs/{path}*"
//
// Within each group, routes with more path segments come first. Alphabetical order is
// used as a tiebreaker for consistent results.
//
// Takes store (*ManifestStore) which contains the keys to sort in place.
func sortKeysByRouteSpecificity(store *ManifestStore) {
	slices.SortFunc(store.keys, func(a, b string) int {
		patternA := getPrimaryRoutePattern(store, a)
		patternB := getPrimaryRoutePattern(store, b)

		return cmp.Or(
			cmp.Compare(classifyRoutePattern(patternA), classifyRoutePattern(patternB)),
			cmp.Compare(countPathSegments(patternB), countPathSegments(patternA)),
			cmp.Compare(countStaticSegments(patternB), countStaticSegments(patternA)),
			cmp.Compare(a, b),
		)
	})
}

// sortKeysByRouteSpecificityWithLookup sorts route keys by how specific they are, with
// more specific routes first. This version accepts a lookup function instead of a store
// reference, so it works with both ManifestStore (compiled mode) and
// InterpretedManifestRunner (interpreted mode).
//
// Takes keys ([]string) which contains the route keys to sort in place.
// Takes lookup (func(string) *PageEntry) which returns the PageEntry for a given key, or
// nil if not found.
func sortKeysByRouteSpecificityWithLookup(keys []string, lookup func(string) *PageEntry) {
	slices.SortFunc(keys, func(a, b string) int {
		patternA := getPatternFromEntry(lookup(a))
		patternB := getPatternFromEntry(lookup(b))

		return cmp.Or(
			cmp.Compare(classifyRoutePattern(patternA), classifyRoutePattern(patternB)),
			cmp.Compare(countPathSegments(patternB), countPathSegments(patternA)),
			cmp.Compare(countStaticSegments(patternB), countStaticSegments(patternA)),
			cmp.Compare(a, b),
		)
	})
}

// getPatternFromEntry returns the main route pattern from a page entry.
//
// Takes entry (*PageEntry) which is the page entry to extract the pattern from.
//
// Returns string which is the canonical route pattern, or empty if entry is nil.
func getPatternFromEntry(entry *PageEntry) string {
	if entry == nil {
		return ""
	}
	return selectCanonicalRoutePattern(entry.RoutePatterns)
}

// getPrimaryRoutePattern returns the main route pattern for a manifest key.
//
// For pages, this returns a pattern from RoutePatterns, choosing the default locale when
// several are present. For partials, this is the single RoutePattern. For emails, returns
// an empty string as emails have no routes.
//
// When RoutePatterns has many entries (for example, with many locales),
// getPrimaryRoutePattern picks a pattern using locale order: empty key (default) first,
// then "en", then the first locale in alphabetical order.
//
// Takes store (*ManifestStore) which contains the manifest entries to search.
// Takes key (string) which identifies the manifest entry.
//
// Returns string which is the chosen route pattern, or empty if not found.
func getPrimaryRoutePattern(store *ManifestStore, key string) string {
	var patterns map[string]string

	if entry, ok := store.pages[key]; ok {
		patterns = entry.RoutePatterns
	} else if entry, ok := store.partials[key]; ok {
		patterns = entry.RoutePatterns
	}

	return selectCanonicalRoutePattern(patterns)
}

// selectCanonicalRoutePattern returns a consistent route pattern from a map of locale
// codes to patterns.
//
// It selects the pattern in this order: empty key (default locale), then "en", then the
// first locale in alphabetical order. This produces the same result each time, even
// though Go maps do not have a fixed iteration order.
//
// Takes patterns (map[string]string) which maps locale codes to route patterns.
//
// Returns string which is the selected pattern, or empty if the map is empty.
func selectCanonicalRoutePattern(patterns map[string]string) string {
	if len(patterns) == 0 {
		return ""
	}

	if pattern, ok := patterns[""]; ok {
		return pattern
	}

	if pattern, ok := patterns["en"]; ok {
		return pattern
	}

	locales := slices.Sorted(maps.Keys(patterns))

	return patterns[locales[0]]
}

// classifyRoutePattern finds what kind of route a pattern is based on its content.
//
// Takes pattern (string) which is the route pattern to check.
//
// Returns routeType which shows if the pattern is static, dynamic, or catch-all.
func classifyRoutePattern(pattern string) routeType {
	if pattern == "" {
		return routeTypeStatic
	}

	if strings.Contains(pattern, "*") {
		return routeTypeCatchAll
	}

	if strings.Contains(pattern, "{") {
		return routeTypeDynamic
	}

	return routeTypeStatic
}

// countPathSegments counts the number of path segments in a route pattern. For example,
// "/docs/api/v1" has 3 segments, while "/" has 0 segments.
//
// Takes pattern (string) which is the route pattern to count.
//
// Returns int which is the number of non-empty path segments.
func countPathSegments(pattern string) int {
	if pattern == "" || pattern == pathSeparator {
		return 0
	}

	trimmed := strings.Trim(pattern, pathSeparator)
	if trimmed == "" {
		return 0
	}

	return len(strings.Split(trimmed, pathSeparator))
}

// countStaticSegments counts the number of static (non-dynamic) segments in a route
// pattern. For example, "/docs/{id}/edit" has 2 static segments ("docs" and "edit").
//
// Takes pattern (string) which is the route pattern to analyse.
//
// Returns int which is the count of segments that do not contain placeholders.
func countStaticSegments(pattern string) int {
	if pattern == "" || pattern == pathSeparator {
		return 0
	}

	trimmed := strings.Trim(pattern, pathSeparator)
	if trimmed == "" {
		return 0
	}

	segments := strings.Split(trimmed, pathSeparator)
	count := 0
	for _, seg := range segments {
		if !strings.Contains(seg, "{") {
			count++
		}
	}
	return count
}

// warnMissingAuthPolicy logs, once per package, that a page declares an auth policy but
// has no policy function linked and is therefore being served as requiring
// authentication.
//
// Takes r (*templater_dto.RequestData) which supplies the request context, or nil.
// Takes packagePath (string) which identifies the page's package.
func warnMissingAuthPolicy(r *templater_dto.RequestData, packagePath string) {
	if _, alreadyWarned := missingAuthPolicyWarnings.LoadOrStore(packagePath, struct{}{}); alreadyWarned {
		return
	}
	ctx := context.Background()
	if r != nil {
		ctx = r.Context()
	}
	_, l := logger_domain.From(ctx, log)
	l.Warn(ctx, "Page declares an auth policy but no policy function is linked; requiring authentication",
		logger_domain.String("package_path", packagePath))
}

// buildErrorAST creates an AST that displays an error message in the browser, showing
// runtime failures to the user.
//
// Takes err (error) which is the error to display.
// Takes filePath (string) which is the name of the component that failed.
//
// The overlay is styled by classes in the framework's theme.css rather than style
// attributes, so a Content Security Policy without 'unsafe-inline' does not block it.
//
// Returns *ast_domain.TemplateAST which contains the styled error overlay.
func buildErrorAST(err error, filePath string) *ast_domain.TemplateAST {
	errorHTML := fmt.Sprintf(
		`<div class="pk-runtime-error">`+
			`<div class="pk-runtime-error__panel">`+
			`<h3 class="pk-runtime-error__title">Runtime Error</h3>`+
			`<p class="pk-runtime-error__message">`+
			`Failed to execute component: <strong class="pk-runtime-error__component">%s</strong></p>`+
			`<pre class="pk-runtime-error__detail">%s</pre>`+
			`</div>`+
			`</div>`,
		html.EscapeString(filePath),
		html.EscapeString(err.Error()),
	)

	node := ast_domain.NewElementNode("div", nil, nil)
	node.InnerHTML = errorHTML

	t := ast_domain.TemplateAST{}
	t.RootNodes = []*ast_domain.TemplateNode{node}
	return &t
}

// maxDiagnosticSeverity returns the highest severity among the diagnostics, or Debug when
// the slice is empty.
//
// Takes diagnostics ([]*pagecontract_dto.RuntimeDiagnostic) which are the diagnostics to
// scan.
//
// Returns pagecontract_dto.Severity which is the highest severity present, or Debug when
// the slice is empty.
func maxDiagnosticSeverity(diagnostics []*pagecontract_dto.RuntimeDiagnostic) pagecontract_dto.Severity {
	highest := pagecontract_dto.Debug
	for _, diagnostic := range diagnostics {
		if diagnostic != nil && diagnostic.Severity > highest {
			highest = diagnostic.Severity
		}
	}
	return highest
}

// firstDiagnostic returns the first diagnostic that carries a code, or nil when none
// does.
//
// Takes diagnostics ([]*pagecontract_dto.RuntimeDiagnostic) which are the diagnostics to
// scan.
//
// Returns *pagecontract_dto.RuntimeDiagnostic which is the first coded diagnostic, or
// nil.
func firstDiagnostic(diagnostics []*pagecontract_dto.RuntimeDiagnostic) *pagecontract_dto.RuntimeDiagnostic {
	for _, diagnostic := range diagnostics {
		if diagnostic != nil && diagnostic.Code != "" {
			return diagnostic
		}
	}
	return nil
}

// diagnosticCodes returns the distinct codes among the diagnostics, in the order they
// first appear.
//
// Takes diagnostics ([]*pagecontract_dto.RuntimeDiagnostic) which are the diagnostics to
// scan.
//
// Returns []string which is the distinct codes.
func diagnosticCodes(diagnostics []*pagecontract_dto.RuntimeDiagnostic) []string {
	var codes []string
	for _, diagnostic := range diagnostics {
		if diagnostic != nil && diagnostic.Code != "" && !slices.Contains(codes, diagnostic.Code) {
			codes = append(codes, diagnostic.Code)
		}
	}
	return codes
}
