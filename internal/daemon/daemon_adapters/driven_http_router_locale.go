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

package daemon_adapters

import (
	"cmp"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/go-chi/chi/v5"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/seo/seo_dto"
	"piko.sh/piko/internal/templater/templater_domain"
)

const (
	// originSchemeSeparator separates the URL scheme from the host in a derived origin.
	originSchemeSeparator = "://"
)

// cachedHostLocaleHead stores an immutable LocaleSEOHead keyed by the derived request
// origin and active locale for a static route when CanonicalBaseURL is empty.
type cachedHostLocaleHead struct {
	// head is the immutable LocaleSEOHead built for baseURL and locale.
	head *templater_domain.LocaleSEOHead

	// baseURL is the request origin ("http://host" or "https://host") used to build head.
	baseURL string

	// locale is the active request locale used to build head.
	locale string
}

// staticHostLocaleHeadCache caches the latest immutable LocaleSEOHead for a static route
// whose origin comes from the live request when CanonicalBaseURL is unset.
type staticHostLocaleHeadCache struct {
	// cached holds the most recently published origin and locale entry.
	cached atomic.Pointer[cachedHostLocaleHead]

	// patterns holds the route's static per-locale patterns captured at registration time.
	patterns map[string]string

	// websiteConfig provides i18n locale ordering and the default locale.
	websiteConfig *config.WebsiteConfig
}

// resolve shares immutable locale metadata across requests with the same origin and
// locale.
//
// Readers can use an earlier result while another goroutine publishes a replacement.
//
// Takes request (*http.Request) which supplies the host, TLS state and active locale.
//
// Returns *templater_domain.LocaleSEOHead which can be shared across concurrent requests.
func (c *staticHostLocaleHeadCache) resolve(request *http.Request) *templater_domain.LocaleSEOHead {
	currentLocale := ""
	if pctx := daemon_dto.PikoRequestCtxFromContext(request.Context()); pctx != nil {
		currentLocale = pctx.Locale
	}
	scheme := requestScheme(request)
	host := request.Host

	if entry := c.cached.Load(); entry != nil &&
		entry.locale == currentLocale &&
		matchesOrigin(entry.baseURL, scheme, host) {
		return entry.head
	}

	baseURL := scheme + originSchemeSeparator + host
	var head *templater_domain.LocaleSEOHead
	if len(c.patterns) < 2 {
		head = singleLocaleHead(currentLocale, baseURL, c.patterns, nil)
	} else {
		head = localeAlternatesHead(currentLocale, c.websiteConfig.I18n.DefaultLocale, baseURL,
			c.websiteConfig.I18n.Locales, c.patterns, nil)
	}
	c.cached.Store(&cachedHostLocaleHead{
		baseURL: baseURL,
		locale:  currentLocale,
		head:    head,
	})
	return head
}

// redirectToCanonicalSlash redirects a request to its canonical trailing-slash form.
//
// It issues a permanent (308) redirect to the trailing-slash-toggled form of the request
// path when that form matches a registered route but the requested form does not. This
// gives every page a single canonical URL per locale: directory-index pages are
// slash-canonical and leaf pages are slashless, and the non-canonical form is redirected
// to the registered one symmetrically for all locales (so /fr/x redirects to /fr/x/
// exactly as /x redirects to /x/). The 308 status preserves the request method.
//
// Takes router (chi.Router) which supplies the registered routes to match.
// Takes w (http.ResponseWriter) which receives the redirect response.
// Takes request (*http.Request) which is the incoming request whose path is
// canonicalised.
//
// Returns bool which is true when a redirect response was written.
func redirectToCanonicalSlash(router chi.Router, w http.ResponseWriter, request *http.Request) bool {
	toggled := toggleTrailingSlash(request.URL.Path)
	if toggled == request.URL.Path {
		return false
	}

	if !strings.HasPrefix(toggled, "/") || strings.HasPrefix(toggled, "//") {
		return false
	}
	if !router.Match(chi.NewRouteContext(), request.Method, toggled) {
		return false
	}
	location := toggleTrailingSlash(request.URL.EscapedPath())
	if !strings.HasPrefix(location, "/") || strings.HasPrefix(location, "//") {
		return false
	}
	if request.URL.RawQuery != "" {
		location += "?" + request.URL.RawQuery
	}
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusPermanentRedirect)
	return true
}

// redirectCatchAllTrailingSlash redirects a catch-all page request whose capture ends in
// a slash to the slashless form.
//
// Takes w (http.ResponseWriter) which receives the redirect response.
// Takes request (*http.Request) whose chi route context holds the catch-all capture.
//
// Returns bool which is true when a redirect response was written.
func redirectCatchAllTrailingSlash(w http.ResponseWriter, request *http.Request) bool {
	rctx := chi.RouteContext(request.Context())
	if rctx == nil {
		return false
	}
	capture, found := "", false
	for i, key := range slices.Backward(rctx.URLParams.Keys) {
		if key == chiCatchAll {
			capture, found = rctx.URLParams.Values[i], true
			break
		}
	}
	if !found {
		return false
	}
	trimmedCapture := strings.TrimRight(capture, "/")
	if trimmedCapture == capture || trimmedCapture == "" {
		return false
	}

	target := strings.TrimRight(request.URL.EscapedPath(), "/")
	if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") {
		return false
	}
	if request.URL.RawQuery != "" {
		target += "?" + request.URL.RawQuery
	}
	w.Header().Set("Location", target)
	w.WriteHeader(http.StatusPermanentRedirect)
	return true
}

// toggleTrailingSlash returns the path with its trailing slash toggled: a trailing slash
// is stripped, or one is added when absent. The root path is returned unchanged.
//
// Takes path (string) which is the request path.
//
// Returns string which is the path with its trailing slash flipped.
func toggleTrailingSlash(path string) string {
	if path == "" || path == "/" {
		return path
	}
	if trimmed, found := strings.CutSuffix(path, "/"); found {
		return trimmed
	}
	return path + "/"
}

// precomputeStaticAutoLocaleHead builds an immutable LocaleSEOHead once at route
// registration time when CanonicalBaseURL is configured and no route pattern has path
// parameters, avoiding per-request map scans, URL escaping, and allocations.
//
// Takes locale (string) which is the registered route's locale.
// Takes entry (templater_domain.PageEntryView) which provides the page's route patterns.
// Takes websiteConfig (*config.WebsiteConfig) which provides CanonicalBaseURL and
// locales.
//
// Returns *templater_domain.LocaleSEOHead which is safe to share across concurrent
// requests, or nil when the head must be derived per request.
func precomputeStaticAutoLocaleHead(
	locale string,
	entry templater_domain.PageEntryView,
	websiteConfig *config.WebsiteConfig,
) *templater_domain.LocaleSEOHead {
	if websiteConfig == nil || websiteConfig.CanonicalBaseURL == "" || entry == nil {
		return nil
	}
	patterns := entry.GetRoutePatterns()
	if len(patterns) == 0 || patternsHavePlaceholders(patterns) {
		return nil
	}
	baseURL := strings.TrimRight(websiteConfig.CanonicalBaseURL, "/")
	if len(patterns) < 2 {
		return singleLocaleHead(locale, baseURL, patterns, nil)
	}
	return localeAlternatesHead(locale, websiteConfig.I18n.DefaultLocale, baseURL,
		websiteConfig.I18n.Locales, patterns, nil)
}

// computeAutoLocaleHead derives the locale SEO head for a localised page.
//
// It builds the head (language, canonical URL, and hreflang alternates) from the page's
// registered per-locale route patterns, which already carry the correct locale prefixes
// and trailing slashes. It returns nil when the page has fewer than two locale variants,
// leaving SEO head generation to the page itself.
//
// Takes request (*http.Request) which carries the active locale and matched route params.
// Takes entry (templater_domain.PageEntryView) which exposes the page's route patterns.
// Takes websiteConfig (*config.WebsiteConfig) which provides locales and the base URL.
//
// Returns *templater_domain.LocaleSEOHead which holds the derived head, or nil when the
// page is not localised.
func computeAutoLocaleHead(
	request *http.Request,
	entry templater_domain.PageEntryView,
	websiteConfig *config.WebsiteConfig,
) *templater_domain.LocaleSEOHead {
	if websiteConfig == nil {
		return nil
	}
	patterns := entry.GetRoutePatterns()
	if len(patterns) == 0 {
		return nil
	}

	currentLocale := ""
	if pctx := daemon_dto.PikoRequestCtxFromContext(request.Context()); pctx != nil {
		currentLocale = pctx.Locale
	}
	baseURL := canonicalBaseURL(websiteConfig, request)
	var params map[string]string
	if patternsHavePlaceholders(patterns) {
		params = routePathParams(request)
	}

	if len(patterns) < 2 {
		return singleLocaleHead(currentLocale, baseURL, patterns, params)
	}

	return localeAlternatesHead(currentLocale, websiteConfig.I18n.DefaultLocale, baseURL,
		websiteConfig.I18n.Locales, patterns, params)
}

// singleLocaleHead builds the SEO head for a page with a single locale variant.
//
// The head carries a self-referential canonical (every indexable page should declare one)
// but no hreflang alternates or x-default. The substituted path is escaped per segment
// (the same helper the build-time sitemap uses) so an attacker-controlled route param
// cannot break out of the href attribute, and the served canonical matches the sitemap
// URL.
//
// Takes currentLocale (string) which is the active request locale.
// Takes baseURL (string) which is the absolute site origin.
// Takes patterns (map[string]string) which holds the single locale route pattern.
// Takes params (map[string]string) which holds the matched route params.
//
// Returns *templater_domain.LocaleSEOHead, or nil when no canonical could be built.
func singleLocaleHead(currentLocale, baseURL string, patterns, params map[string]string) *templater_domain.LocaleSEOHead {
	head := &templater_domain.LocaleSEOHead{Language: currentLocale, CanonicalURL: "", AlternateLinks: nil}
	for _, pattern := range patterns {
		head.CanonicalURL = baseURL + seo_dto.EscapePathSegments(substituteRouteParams(pattern, params))
		break
	}
	if head.CanonicalURL == "" {
		return nil
	}
	return head
}

// localeAlternatesHead builds the SEO head for a multi-locale page: a self-referential
// hreflang alternate for every locale, a canonical pointing at the variant being served,
// and an x-default pointing at the default-locale variant. Each href is escaped per
// segment so it is both injection-safe and byte-identical to the build-time sitemap URL.
//
// The canonical must be self-referential per locale. Pointing a translated page's
// canonical at the default-locale variant tells search engines the translation is a
// duplicate, so it is dropped from the index ("Alternate page with proper canonical tag")
// and the hreflang cluster is contradicted.
//
// Takes currentLocale (string) which is the active request locale and selects the
// canonical variant.
// Takes defaultLocale (string) which selects the x-default variant, and the canonical
// when the current locale has no variant.
// Takes baseURL (string) which is the absolute site origin.
// Takes orderedLocales ([]string) which orders the alternates; empty sorts the pattern
// keys.
// Takes patterns (map[string]string) which maps each locale to its route pattern.
// Takes params (map[string]string) which holds the matched route params.
//
// Returns *templater_domain.LocaleSEOHead which holds the derived head.
func localeAlternatesHead(currentLocale, defaultLocale, baseURL string, orderedLocales []string, patterns, params map[string]string) *templater_domain.LocaleSEOHead {
	ordered := orderedLocales
	if len(ordered) == 0 {
		ordered = slices.Sorted(maps.Keys(patterns))
	}

	head := &templater_domain.LocaleSEOHead{Language: currentLocale, CanonicalURL: "", AlternateLinks: nil}
	alternates := make([]map[string]string, 0, len(patterns)+1)
	currentURL, defaultURL := "", ""
	for _, locale := range ordered {
		pattern, ok := patterns[locale]
		if !ok {
			continue
		}
		fullURL := baseURL + seo_dto.EscapePathSegments(substituteRouteParams(pattern, params))
		alternates = append(alternates, map[string]string{"hreflang": locale, "href": fullURL})
		if locale == currentLocale {
			currentURL = fullURL
		}
		if locale == defaultLocale {
			defaultURL = fullURL
		}
	}
	if defaultURL == "" && len(alternates) > 0 {
		defaultURL = alternates[0]["href"]
	}
	head.CanonicalURL = cmp.Or(currentURL, defaultURL)
	if defaultURL != "" {
		alternates = append(alternates, map[string]string{"hreflang": "x-default", "href": defaultURL})
	}
	head.AlternateLinks = alternates
	return head
}

// newStaticHostLocaleHeadCache builds a per-route lock-free cache for static routes when
// CanonicalBaseURL is empty, so repeated requests for the same host, scheme, and locale
// reuse an immutable LocaleSEOHead without allocating.
//
// Takes entry (templater_domain.PageEntryView) which provides the page's route patterns.
// Takes websiteConfig (*config.WebsiteConfig) which provides CanonicalBaseURL and
// locales.
//
// Returns *staticHostLocaleHeadCache when the route is static and has no
// CanonicalBaseURL, or nil otherwise.
func newStaticHostLocaleHeadCache(
	entry templater_domain.PageEntryView,
	websiteConfig *config.WebsiteConfig,
) *staticHostLocaleHeadCache {
	if websiteConfig == nil || websiteConfig.CanonicalBaseURL != "" || entry == nil {
		return nil
	}
	patterns := entry.GetRoutePatterns()
	if len(patterns) == 0 || patternsHavePlaceholders(patterns) {
		return nil
	}
	return &staticHostLocaleHeadCache{
		cached:        atomic.Pointer[cachedHostLocaleHead]{},
		patterns:      patterns,
		websiteConfig: websiteConfig,
	}
}

// canonicalBaseURL returns the absolute site origin for canonical and hreflang URLs. It
// prefers the configured WebsiteConfig.CanonicalBaseURL (so cached pages do not bake in a
// stale request host) and falls back to the live request host, mirroring the request
// scheme, when unset.
//
// Takes websiteConfig (*config.WebsiteConfig) which may carry the configured base URL.
// Takes request (*http.Request) which provides the fallback host and scheme.
//
// Returns string which is the scheme+host origin with any trailing slash removed.
func canonicalBaseURL(websiteConfig *config.WebsiteConfig, request *http.Request) string {
	if websiteConfig != nil && websiteConfig.CanonicalBaseURL != "" {
		return strings.TrimRight(websiteConfig.CanonicalBaseURL, "/")
	}
	return requestScheme(request) + originSchemeSeparator + request.Host
}

// requestScheme returns "https" when request arrived over HTTPS, as decided by
// isHTTPSRequest with the trusted-proxy flag the request context carries, or "http"
// otherwise.
//
// Takes request (*http.Request) which carries the TLS connection state and headers.
//
// Returns string which is "https" or "http".
func requestScheme(request *http.Request) string {
	pctx := daemon_dto.PikoRequestCtxFromContext(request.Context())
	if isHTTPSRequest(request, pctx != nil && pctx.FromTrustedProxy) {
		return "https"
	}
	return "http"
}

// matchesOrigin reports whether baseURL equals scheme + "://" + host without allocating.
//
// Takes baseURL (string) which is the cached origin string.
// Takes scheme (string) which is "http" or "https".
// Takes host (string) which is the request Host header.
//
// Returns bool which is true when baseURL matches scheme and host exactly.
func matchesOrigin(baseURL, scheme, host string) bool {
	prefixLen := len(scheme) + len(originSchemeSeparator)
	return len(baseURL) == prefixLen+len(host) &&
		strings.HasPrefix(baseURL, scheme) &&
		baseURL[len(scheme):prefixLen] == originSchemeSeparator &&
		baseURL[prefixLen:] == host
}

// routePathParams reads the matched path parameters from the request's chi route context.
//
// Takes request (*http.Request) which holds the matched chi route context.
//
// Returns map[string]string which maps each captured parameter name to its value.
func routePathParams(request *http.Request) map[string]string {
	routeCtx := chi.RouteContext(request.Context())
	if routeCtx == nil || len(routeCtx.URLParams.Keys) == 0 {
		return nil
	}
	params := make(map[string]string, len(routeCtx.URLParams.Keys))
	for i, key := range routeCtx.URLParams.Keys {
		if i < len(routeCtx.URLParams.Values) {
			params[key] = routeCtx.URLParams.Values[i]
		}
	}
	return params
}

// patternsHavePlaceholders reports whether any route pattern holds a {name} placeholder,
// so the matched path parameters are only collected when a URL needs them.
//
// Takes patterns (map[string]string) which maps each locale to its route pattern.
//
// Returns bool which is true when some pattern contains '{'.
func patternsHavePlaceholders(patterns map[string]string) bool {
	for _, pattern := range patterns {
		if strings.IndexByte(pattern, '{') >= 0 {
			return true
		}
	}
	return false
}

// substituteRouteParams replaces {name} and {name:regex} placeholders in a route pattern
// with the matched parameter values to form a concrete path. Unknown placeholders stay.
//
// Takes pattern (string) which is the route pattern containing placeholders.
// Takes params (map[string]string) which maps placeholder names to their values.
//
// Returns string which is the pattern with known parameters substituted.
func substituteRouteParams(pattern string, params map[string]string) string {
	if len(params) == 0 || strings.IndexByte(pattern, '{') < 0 {
		return pattern
	}
	var builder strings.Builder
	copied := 0
	for index := 0; index < len(pattern); {
		end, name, ok := routePlaceholderAt(pattern, index)
		if !ok {
			index++
			continue
		}
		value, known := params[name]
		if !known {
			index = end
			continue
		}
		if copied == 0 {
			builder.Grow(len(pattern) + len(value))
		}
		builder.WriteString(pattern[copied:index])
		builder.WriteString(value)
		copied = end
		index = end
	}
	if copied == 0 {
		return pattern
	}
	builder.WriteString(pattern[copied:])
	return builder.String()
}

// routePlaceholderAt reports whether a {name} or {name:regex} placeholder starts at
// pattern[start]: a name of a letter or underscore followed by letters, digits or
// underscores, then an optional ':' part up to the closing brace.
//
// Takes pattern (string) which is the route pattern.
// Takes start (int) which is the index to test.
//
// Returns end (int) which is the index after the closing brace.
// Returns name (string) which is the placeholder name.
// Returns ok (bool) which is true when a placeholder starts there.
func routePlaceholderAt(pattern string, start int) (end int, name string, ok bool) {
	if pattern[start] != '{' {
		return 0, "", false
	}
	index := start + 1
	for index < len(pattern) && isRouteNameByte(pattern[index], index == start+1) {
		index++
	}
	if index == start+1 || index >= len(pattern) {
		return 0, "", false
	}
	name = pattern[start+1 : index]
	if pattern[index] == ':' {
		closing := findMatchingClosingBrace(pattern, index+1)
		if closing < 0 {
			return 0, "", false
		}
		return closing + 1, name, true
	}
	if pattern[index] != '}' {
		return 0, "", false
	}
	return index + 1, name, true
}

// findMatchingClosingBrace scans pattern starting at start for the closing '}' of a
// placeholder regex, tracking nested quantifier braces such as {id:[0-9]{4}} and skipping
// backslash-escaped bytes.
//
// Takes pattern (string) which is the route pattern.
// Takes start (int) which is the index immediately after ':'.
//
// Returns int which is the index of the matching '}', or -1 when unbalanced.
func findMatchingClosingBrace(pattern string, start int) int {
	depth := 1
	for index := start; index < len(pattern); index++ {
		switch pattern[index] {
		case '\\':
			index++
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return index
			}
		}
	}
	return -1
}

// isRouteNameByte reports whether c may appear in a route placeholder name at this
// position: a letter or underscore first, then letters, digits or underscores.
//
// Takes c (byte) which is the character to test.
// Takes first (bool) which is true for the name's first character.
//
// Returns bool which is true when the character is allowed.
func isRouteNameByte(c byte, first bool) bool {
	switch {
	case c == '_', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		return true
	case c >= '0' && c <= '9':
		return !first
	default:
		return false
	}
}
