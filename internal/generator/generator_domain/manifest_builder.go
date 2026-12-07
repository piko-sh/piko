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

package generator_domain

import (
	"cmp"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/config/config_domain"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/route_pattern"
)

const (
	// rootURLPath is the root URL path prefix used when building route patterns.
	rootURLPath = "/"
)

// ManifestBuilder creates a complete Manifest from compiled and annotated artefacts. It
// applies rules to tell pages from partials and gathers their metadata into the final
// manifest structure.
type ManifestBuilder struct {
	// baseDir is the absolute path to the project root (where go.mod is found). It is used
	// to build paths relative to the project for manifest keys.
	baseDir string

	// pagesSourceDir is the directory name for page components.
	pagesSourceDir string

	// e2eSourceDir is the directory name for E2E test pages.
	e2eSourceDir string

	// baseServePath is the URL path prefix for serving pages.
	baseServePath string

	// i18nDefaultLocale is the default locale for i18n.
	i18nDefaultLocale string

	// websiteConfig is the website configuration bootstrap resolved for this process. Its
	// i18n settings decide each page's locale route patterns.
	websiteConfig config.WebsiteConfig
}

// NewManifestBuilder creates a new ManifestBuilder with the given settings.
//
// Takes pathsConfig (GeneratorPathsConfig) which provides path settings.
// Takes i18nDefaultLocale (string) which is the default locale for i18n.
// Takes baseDir (string) which specifies the base directory for calculating relative
// paths.
// Takes websiteConfig (config.WebsiteConfig) which is the website configuration bootstrap
// resolved once for the process. The builder never reads a configuration file.
//
// Returns *ManifestBuilder which is ready to build manifests.
func NewManifestBuilder(
	pathsConfig GeneratorPathsConfig,
	i18nDefaultLocale string,
	baseDir string,
	websiteConfig config.WebsiteConfig,
) *ManifestBuilder {
	return &ManifestBuilder{
		websiteConfig:     websiteConfig,
		baseDir:           baseDir,
		pagesSourceDir:    pathsConfig.PagesSourceDir,
		e2eSourceDir:      pathsConfig.E2ESourceDir,
		baseServePath:     pathsConfig.BaseServePath,
		i18nDefaultLocale: i18nDefaultLocale,
	}
}

// Build creates a complete Manifest from the generated artefacts for a project. A pure
// transformation with no side effects.
//
// Takes artefacts ([]*EmittedComponent) which contains all generated artefacts for the
// project.
//
// Returns *pagecontract_dto.Manifest which is the complete manifest object.
// Returns error when an artefact cannot be processed.
func (mb *ManifestBuilder) Build(artefacts []*EmittedComponent) (*pagecontract_dto.Manifest, error) {
	return mb.BuildWithContext(artefacts, nil)
}

// BuildWithContext builds a manifest with references resolved against artefacts and
// contextArtefacts.
//
// Entries in artefacts take precedence over matching contextArtefacts.
//
// Takes artefacts ([]*EmittedComponent) which are the artefacts to create entries for.
// Takes contextArtefacts ([]*EmittedComponent) which are other artefacts of the project,
// used only for lookups. With nil, artefacts is the whole project.
//
// Returns *pagecontract_dto.Manifest which holds entries for artefacts only.
// Returns error which wraps ErrInvalidWebsiteConfig when the website configuration's i18n
// settings are invalid, or when an artefact cannot be processed.
func (mb *ManifestBuilder) BuildWithContext(artefacts, contextArtefacts []*EmittedComponent) (*pagecontract_dto.Manifest, error) {
	if err := config_domain.ValidateWebsiteConfig(mb.websiteConfig); err != nil {
		return nil, err
	}

	manifest := &pagecontract_dto.Manifest{
		Pages:                    make(map[string]pagecontract_dto.ManifestPageEntry),
		Partials:                 make(map[string]pagecontract_dto.ManifestPartialEntry),
		Emails:                   make(map[string]pagecontract_dto.ManifestEmailEntry),
		Pdfs:                     make(map[string]pagecontract_dto.ManifestPdfEntry),
		ErrorPages:               make(map[string]pagecontract_dto.ManifestErrorPageEntry),
		PartialScripts:           nil,
		WebsiteConfigFingerprint: "",
	}

	resolverArtefacts := artefacts
	if len(contextArtefacts) > 0 {
		resolverArtefacts = make([]*EmittedComponent, 0, len(contextArtefacts)+len(artefacts))
		resolverArtefacts = append(resolverArtefacts, contextArtefacts...)
		resolverArtefacts = append(resolverArtefacts, artefacts...)
	}
	jsResolver := newPartialJSDependencyResolver(resolverArtefacts)

	for _, artefact := range artefacts {
		if err := mb.processArtefact(artefact, manifest, jsResolver); err != nil {
			return nil, fmt.Errorf("processing artefact %q: %w", artefact.SuggestedPath, err)
		}
	}
	manifest.PartialScripts = jsResolver.PartialScriptNames()

	return manifest, nil
}

// processArtefact processes a single artefact and adds its entry to the manifest.
//
// Takes artefact (*EmittedComponent) which is the generated artefact to process.
// Takes manifest (*pagecontract_dto.Manifest) which receives the new entry.
// Takes jsResolver (*partialJSDependencyResolver) which computes partial JS dependencies
// for pages.
//
// Returns error when the artefact is missing component metadata or the manifest key
// cannot be computed.
func (mb *ManifestBuilder) processArtefact(
	artefact *EmittedComponent,
	manifest *pagecontract_dto.Manifest,
	jsResolver *partialJSDependencyResolver,
) error {
	vc := artefact.Component
	if vc == nil {
		return fmt.Errorf("failed to build manifest, artefact for path %s is missing component metadata", artefact.SuggestedPath)
	}

	manifestKey, err := mb.computeManifestKey(vc)
	if err != nil {
		return fmt.Errorf("computing manifest key for %q: %w", artefact.SuggestedPath, err)
	}

	if vc.IsErrorPage {
		mb.addErrorPageEntry(manifest, artefact, vc, manifestKey)
		return nil
	}

	switch vc.Source.ComponentType {
	case "page":
		mb.addPageEntry(manifest, artefact, vc, manifestKey, jsResolver)
	case "partial":
		mb.addPartialEntry(manifest, artefact, vc, manifestKey)
	case "email":
		mb.addEmailEntry(manifest, artefact, vc, manifestKey)
	case "pdf":
		mb.addPdfEntry(manifest, artefact, vc, manifestKey)
	}

	return nil
}

// computeManifestKey finds the unique key for a component in the manifest.
//
// Takes vc (*annotator_dto.VirtualComponent) which is the component to create a key for.
//
// Returns string which is the manifest key for the component.
// Returns error when the relative path cannot be computed for local components.
func (mb *ManifestBuilder) computeManifestKey(vc *annotator_dto.VirtualComponent) (string, error) {
	if vc.Source.IsExternal {
		return vc.Source.ModuleImportPath, nil
	}

	relPath, err := filepath.Rel(mb.baseDir, vc.Source.SourcePath)
	if err != nil {
		return "", fmt.Errorf("could not compute relative path for '%s': %w", vc.Source.SourcePath, err)
	}
	return filepath.ToSlash(relPath), nil
}

// addPageEntry creates and adds a page entry to the manifest.
//
// Plain pages and collection-backed pages register a single manifest entry whose route
// pattern is derived from the page's file location, so a page at
// `pages/examples/{slug}.pk` registers `/examples/{slug}` regardless of the consumed
// collection's name and resolves items at runtime by looking up the collection by the
// matched slug.
//
// Takes manifest (*pagecontract_dto.Manifest) which receives the new page entry.
// Takes artefact (*EmittedComponent) which provides the generated output paths and
// identifiers.
// Takes vc (*annotator_dto.VirtualComponent) which describes the page being added.
// Takes manifestKey (string) which uniquely identifies this entry.
// Takes jsResolver (*partialJSDependencyResolver) which computes partial JS dependencies
// for the page.
func (mb *ManifestBuilder) addPageEntry(
	manifest *pagecontract_dto.Manifest,
	artefact *EmittedComponent,
	vc *annotator_dto.VirtualComponent,
	manifestKey string,
	jsResolver *partialJSDependencyResolver,
) {
	baseRoutePattern := mb.calculatePageRoutePattern(vc)

	if vc.Source != nil && vc.Source.HasCollection {
		baseRoutePattern = promoteToCatchAll(baseRoutePattern)
	}
	routePatterns, i18nStrategy := mb.computeRoutePatterns(baseRoutePattern, vc)

	jsArtefactIDs := buildJSArtefactIDs(artefact.JSArtefactID, jsResolver.ResolveForPage(vc.HashedName))

	pageEntry := pagecontract_dto.ManifestPageEntry{
		PackagePath:              vc.CanonicalGoPackagePath,
		OriginalSourcePath:       manifestKey,
		RoutePatterns:            routePatterns,
		I18nStrategy:             i18nStrategy,
		StyleBlock:               artefact.effectiveStyleBlock(),
		AssetRefs:                artefact.Result.AssetRefs,
		CustomTags:               artefact.Result.CustomTags,
		JSArtefactIDs:            jsArtefactIDs,
		HasCachePolicy:           vc.Source.Script.HasCachePolicy,
		CachePolicyFuncName:      vc.Source.Script.CachePolicyFuncName,
		HasMiddleware:            vc.Source.Script.HasMiddleware,
		MiddlewareFuncName:       vc.Source.Script.MiddlewaresFuncName,
		HasSupportedLocales:      vc.Source.Script.HasSupportedLocales,
		SupportedLocalesFuncName: vc.Source.Script.SupportedLocalesFuncName,
		HasAuthPolicy:            vc.Source.Script.HasAuthPolicy,
		AuthPolicyFuncName:       vc.Source.Script.AuthPolicyFuncName,
		LocalTranslations:        vc.Source.LocalTranslations,
		IsE2EOnly:                vc.IsE2EOnly,
		HasPreview:               vc.Source.Script.HasPreview,
		UsesCaptcha:              artefact.Result.UsesCaptcha,
	}
	manifest.Pages[manifestKey] = pageEntry
}

// addErrorPageEntry creates and adds an error page entry to the manifest. Error pages are
// not added to the Pages map - they are stored separately in the ErrorPages map and
// rendered by the server when the corresponding HTTP error occurs.
//
// Takes manifest (*pagecontract_dto.Manifest) which is the target manifest.
// Takes artefact (*EmittedComponent) which provides generated output data.
// Takes vc (*annotator_dto.VirtualComponent) which describes the error page component.
// Takes manifestKey (string) which identifies the entry in the manifest.
func (mb *ManifestBuilder) addErrorPageEntry(
	manifest *pagecontract_dto.Manifest,
	artefact *EmittedComponent,
	vc *annotator_dto.VirtualComponent,
	manifestKey string,
) {
	scopePath := mb.calculateErrorPageScopePath(vc)

	entry := pagecontract_dto.ManifestErrorPageEntry{
		PackagePath:        vc.CanonicalGoPackagePath,
		OriginalSourcePath: manifestKey,
		ScopePath:          scopePath,
		StyleBlock:         artefact.effectiveStyleBlock(),
		JSArtefactIDs:      buildJSArtefactIDs(artefact.JSArtefactID, nil),
		CustomTags:         artefact.Result.CustomTags,
		StatusCode:         vc.ErrorStatusCode,
		StatusCodeMin:      vc.ErrorStatusCodeMin,
		StatusCodeMax:      vc.ErrorStatusCodeMax,
		IsCatchAll:         vc.IsCatchAllError,
		IsE2EOnly:          vc.IsE2EOnly,
	}
	manifest.ErrorPages[manifestKey] = entry
}

// calculateErrorPageScopePath derives the URL path prefix that an error page covers,
// based on the error page's directory relative to the pages/ source directory.
//
// Takes vc (*annotator_dto.VirtualComponent) which is the error page component.
//
// Returns string which is the scope path prefix.
func (mb *ManifestBuilder) calculateErrorPageScopePath(vc *annotator_dto.VirtualComponent) string {
	var pagesSourceBase string
	if vc.IsE2EOnly {
		pagesSourceBase = filepath.Join(mb.baseDir, mb.e2eSourceDir, "pages")
	} else {
		pagesSourceBase = filepath.Join(mb.baseDir, mb.pagesSourceDir)
	}

	relToPages, err := filepath.Rel(pagesSourceBase, vc.Source.SourcePath)
	if err != nil {
		return "/"
	}

	directory := filepath.Dir(filepath.ToSlash(relToPages))
	if directory == "." || directory == "" {
		return "/"
	}

	return "/" + directory + "/"
}

// addPartialEntry creates and adds a partial entry to the manifest if the component is
// public.
//
// Takes manifest (*pagecontract_dto.Manifest) which is the manifest to add the entry to.
// Takes artefact (*EmittedComponent) which provides the style and JavaScript artefact
// data.
// Takes vc (*annotator_dto.VirtualComponent) which is the virtual component to create an
// entry for.
// Takes manifestKey (string) which is the key to use in the manifest's partials map.
func (*ManifestBuilder) addPartialEntry(manifest *pagecontract_dto.Manifest, artefact *EmittedComponent, vc *annotator_dto.VirtualComponent, manifestKey string) {
	if !vc.IsPublic {
		return
	}

	partialEntry := pagecontract_dto.ManifestPartialEntry{
		PackagePath:        vc.CanonicalGoPackagePath,
		OriginalSourcePath: manifestKey,
		PartialName:        vc.PartialName,
		PartialSrc:         vc.PartialSrc,
		RoutePattern:       vc.PartialSrc,
		StyleBlock:         artefact.effectiveStyleBlock(),
		JSArtefactID:       artefact.JSArtefactID,
		IsE2EOnly:          vc.IsE2EOnly,
		HasPreview:         vc.Source != nil && vc.Source.Script != nil && vc.Source.Script.HasPreview,
	}
	manifest.Partials[manifestKey] = partialEntry
}

// addEmailEntry creates and adds an email entry to the manifest.
//
// Takes manifest (*pagecontract_dto.Manifest) which is the manifest to add the entry to.
// Takes artefact (*EmittedComponent) which provides the style block for the entry.
// Takes vc (*annotator_dto.VirtualComponent) which provides the package path and locale
// settings.
// Takes manifestKey (string) which is the key used to store the email entry.
func (*ManifestBuilder) addEmailEntry(manifest *pagecontract_dto.Manifest, artefact *EmittedComponent, vc *annotator_dto.VirtualComponent, manifestKey string) {
	emailEntry := pagecontract_dto.ManifestEmailEntry{
		PackagePath:         vc.CanonicalGoPackagePath,
		OriginalSourcePath:  manifestKey,
		StyleBlock:          artefact.effectiveStyleBlock(),
		HasSupportedLocales: vc.Source.Script.HasSupportedLocales,
		LocalTranslations:   vc.Source.LocalTranslations,
		HasPreview:          vc.Source.Script.HasPreview,
	}
	manifest.Emails[manifestKey] = emailEntry
}

// addPdfEntry creates and adds a PDF entry to the manifest.
//
// Takes manifest (*pagecontract_dto.Manifest) which is the manifest to add the entry to.
// Takes artefact (*EmittedComponent) which provides the style block for the entry.
// Takes vc (*annotator_dto.VirtualComponent) which provides the package path and locale
// settings.
// Takes manifestKey (string) which is the key used to store the PDF entry.
func (*ManifestBuilder) addPdfEntry(manifest *pagecontract_dto.Manifest, artefact *EmittedComponent, vc *annotator_dto.VirtualComponent, manifestKey string) {
	pdfEntry := pagecontract_dto.ManifestPdfEntry{
		PackagePath:         vc.CanonicalGoPackagePath,
		OriginalSourcePath:  manifestKey,
		StyleBlock:          artefact.effectiveStyleBlock(),
		HasSupportedLocales: vc.Source.Script.HasSupportedLocales,
		LocalTranslations:   vc.Source.LocalTranslations,
		HasPreview:          vc.Source.Script.HasPreview,
	}
	manifest.Pdfs[manifestKey] = pdfEntry
}

// promoteToCatchAll widens the trailing dynamic parameter of a route pattern.
//
// chi's bare `{name}` pattern only matches a single URL segment; using the regex form
// `{name:.+}` lets the named parameter capture multi-segment suffixes such as
// `/docs/get-started/intro`, which is the path-relative-to-collection identifier the
// runtime lookup keys on. Patterns without a trailing dynamic param (`/about`, `/`) and
// patterns already widened are returned unchanged.
//
// Takes pattern (string) which is the source route pattern.
//
// Returns string which is the widened pattern, or the input when it has no trailing
// dynamic parameter to widen.
func promoteToCatchAll(pattern string) string {
	parsed := route_pattern.ParseTrailing(pattern)
	if !parsed.Found || parsed.HasRegex {
		return pattern
	}
	return parsed.Prefix + "{" + parsed.Name + ":.+}"
}

// calculatePageRoutePattern computes the Chi route pattern for a page component.
//
// Takes vc (*annotator_dto.VirtualComponent) which is the page component to calculate the
// route for.
//
// Returns string which is the URL route pattern, or empty if the component is not a
// public page.
func (mb *ManifestBuilder) calculatePageRoutePattern(vc *annotator_dto.VirtualComponent) string {
	if !vc.IsPage || !vc.IsPublic {
		return ""
	}

	var pagesSourceBase string
	if vc.IsE2EOnly {
		pagesSourceBase = filepath.Join(mb.baseDir, mb.e2eSourceDir, "pages")
	} else {
		pagesSourceBase = filepath.Join(mb.baseDir, mb.pagesSourceDir)
	}

	relToPages, err := filepath.Rel(pagesSourceBase, vc.Source.SourcePath)
	if err != nil {
		relToPages, _ = filepath.Rel(mb.baseDir, vc.Source.SourcePath)
	}
	relToPages = filepath.ToSlash(relToPages)

	route := strings.TrimSuffix(relToPages, ".pk")

	isIndex := false
	if strings.HasSuffix(route, "/index") {
		route = strings.TrimSuffix(route, "index")
		isIndex = true
	} else if route == "index" {
		route = ""
		isIndex = true
	}

	result := path.Join(rootURLPath, mb.baseServePath, route)

	if isIndex && !strings.HasSuffix(result, rootURLPath) {
		result += rootURLPath
	}

	return result
}

// computeRoutePatterns generates locale-specific route patterns for a page based on i18n
// configuration and the page's SupportedLocales setting.
//
// If the page has no SupportedLocales, returns a single pattern for the default locale
// only (opt-in model). If the page has SupportedLocales, generates patterns for all
// locales from WebsiteConfig. The runtime will call SupportedLocales to validate if a
// specific locale is actually supported.
//
// Takes basePattern (string) which is the base route pattern to localise.
// Takes vc (*annotator_dto.VirtualComponent) which provides the page metadata.
//
// Returns map[string]string which maps locale codes to their route patterns.
// Returns string which indicates the i18n strategy used (e.g. "disabled").
func (mb *ManifestBuilder) computeRoutePatterns(
	basePattern string,
	vc *annotator_dto.VirtualComponent,
) (map[string]string, string) {
	i18nConfig := mb.websiteConfig.I18n
	defaultLocale := mb.getDefaultLocale()
	if len(i18nConfig.Locales) == 0 {
		return map[string]string{defaultLocale: basePattern}, i18n_domain.StrategyDisabled
	}

	defaultLocale = cmp.Or(i18nConfig.DefaultLocale, defaultLocale)
	if !vc.Source.Script.HasSupportedLocales {
		return map[string]string{defaultLocale: basePattern}, i18n_domain.StrategyDisabled
	}

	strategy := cmp.Or(i18nConfig.Strategy, i18n_domain.StrategyQueryOnly)

	return i18n_domain.RoutesByStrategy(strategy, basePattern, defaultLocale, i18nConfig.Locales), strategy
}

// getDefaultLocale returns the default locale for the manifest.
//
// Returns string which is the configured default locale, or "en" if none is set.
func (mb *ManifestBuilder) getDefaultLocale() string {
	if mb.i18nDefaultLocale != "" {
		return mb.i18nDefaultLocale
	}
	return "en"
}

// buildJSArtefactIDs combines the page's own JavaScript artefact ID with partial IDs into
// a single slice. The page's own script (if any) comes first, followed by partial
// scripts.
//
// Takes pageJSArtefactID (string) which is the page's JavaScript artefact ID. May be
// empty if the page has no client-side script.
// Takes partialJSArtefactIDs ([]string) which are the JavaScript artefact IDs from
// embedded partials.
//
// Returns []string containing all JavaScript artefact IDs, or nil if there are none.
func buildJSArtefactIDs(pageJSArtefactID string, partialJSArtefactIDs []string) []string {
	hasPageJS := pageJSArtefactID != ""
	hasPartialJS := len(partialJSArtefactIDs) > 0

	if !hasPageJS && !hasPartialJS {
		return nil
	}

	capacity := len(partialJSArtefactIDs)
	if hasPageJS {
		capacity++
	}

	result := make([]string, 0, capacity)

	if hasPageJS {
		result = append(result, pageJSArtefactID)
	}

	result = append(result, partialJSArtefactIDs...)

	return result
}
