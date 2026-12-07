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
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/templater/templater_dto"
)

const (
	// queryLocaleKey is the query parameter that selects a locale.
	queryLocaleKey = "locale"

	// customParamsKey is the query parameter that carries extra path parameters.
	customParamsKey = "params"

	// fastQueryParamsCeiling caps direct query parsing at the standard library's default
	// limit.
	fastQueryParamsCeiling = 10000

	// fallbackDefaultLocale is the locale used when no locale is provided.
	fallbackDefaultLocale = "en_GB"

	// DefaultMaxMultipartFormBytes is the fallback cap (32 MiB) used when no caller-supplied
	// limit is threaded through. Action handlers should pass their configured
	// maxMultipartFormBytes via ParseRequestDataWithLimit so the cap matches the daemon
	// configuration.
	DefaultMaxMultipartFormBytes int64 = 32 << 20
)

var (
	// DefaultMaxURLEncodedFormBytes caps url-encoded request bodies at 8 MiB.
	//
	// Applied when no caller-supplied limit is threaded through. http.Request.ParseForm has
	// no internal cap, so a pathological client could otherwise stream arbitrarily large
	// bodies into memory. It is a variable so tests can override it for regression coverage.
	DefaultMaxURLEncodedFormBytes int64 = 8 << 20

	// maxFastQueryParams returns the largest parameter count, up to fastQueryParamsCeiling,
	// that url.ParseQuery accepts in this process.
	//
	// The standard library caps the number of query parameters (10000 by default, adjustable
	// through GODEBUG=urlmaxqueryparams), and rejects a longer query outright. Probing
	// url.ParseQuery once keeps ForEachQueryValue identical to it whatever the setting.
	maxFastQueryParams = sync.OnceValue(func() int {
		accepts := func(params int) bool {
			_, err := url.ParseQuery(strings.Repeat("&", params-1))
			return err == nil
		}
		low, high := 0, fastQueryParamsCeiling
		for low < high {
			middle := (low + high + 1) / 2
			if accepts(middle) {
				low = middle
			} else {
				high = middle - 1
			}
		}
		return low
	})
)

// ParseRequestData builds a RequestData object from an HTTP request using the package
// default multipart cap. Prefer ParseRequestDataWithLimit when the daemon configuration
// supplies an explicit cap so that the parser honours the operator's setting.
//
// It extracts path parameters, query strings, form data, and detects the locale from the
// request.
//
// When the request is nil (such as for background jobs), returns a minimal default
// RequestData using the fallback locale.
//
// Takes r (*http.Request) which is the HTTP request to parse.
// Takes defaultLocale (string) which sets the fallback locale for translation lookups.
//
// Returns *templater_dto.RequestData which contains the extracted request information.
// Returns error when form data cannot be parsed.
func ParseRequestData(r *http.Request, defaultLocale string) (*templater_dto.RequestData, error) {
	return ParseRequestDataWithLimit(r, defaultLocale, DefaultMaxMultipartFormBytes)
}

// ParseRequestDataWithLimit parses a request with a caller-specified multipart limit.
//
// Takes r (*http.Request) which is the request to parse.
// Takes defaultLocale (string) which supplies the fallback locale.
// Takes maxMultipartBytes (int64) which caps multipart body size and in-memory form data.
// Values at or below zero use DefaultMaxMultipartFormBytes.
//
// Returns *templater_dto.RequestData which holds the parsed request.
// Returns error when form data cannot be parsed.
func ParseRequestDataWithLimit(r *http.Request, defaultLocale string, maxMultipartBytes int64) (*templater_dto.RequestData, error) {
	if r == nil {
		return buildDefaultRequestData(defaultLocale), nil
	}

	cookies := r.Cookies()
	b := buildBaseRequestDataBuilder(r, defaultLocale, cookies)
	extractPathParams(r, b)
	queryLocale := extractQueryParams(r.URL.RawQuery, b)
	b.WithLocale(detectLocale(r, queryLocale, cookies))

	if err := parseAndExtractFormData(r, b, maxMultipartBytes); err != nil {
		return nil, fmt.Errorf("parsing form data: %w", err)
	}

	return b.Build(), nil
}

// NewRequestDataFromAction creates a RequestData object for server actions. Unlike
// ParseRequestData, it does not parse form bodies and assumes the request is already
// complete.
//
// Takes r (*http.Request) which provides the HTTP request to extract data from.
//
// Returns *templater_dto.RequestData which contains the extracted request metadata
// including path parameters, query parameters, and existing form data.
func NewRequestDataFromAction(r *http.Request) *templater_dto.RequestData {
	cookies := r.Cookies()
	b := templater_dto.NewRequestDataBuilder().
		WithContext(r.Context()).
		WithMethod(r.Method).
		WithHost(r.Host).
		WithURL(r.URL).
		WithDefaultLocale(fallbackDefaultLocale).
		WithCookies(cookies)

	queryLocale := ""
	ForEachQueryValue(r.URL.RawQuery, func(key, value string) {
		b.AddQueryParamValue(key, value)
		if key == queryLocaleKey && queryLocale == "" {
			queryLocale = value
		}
	})
	b.WithLocale(detectLocale(r, queryLocale, cookies))
	extractPathParams(r, b)

	if r.PostForm != nil {
		for key, values := range r.PostForm {
			b.AddFormData(key, values)
		}
	}
	if r.MultipartForm != nil && r.MultipartForm.Value != nil {
		for key, values := range r.MultipartForm.Value {
			b.AddFormData(key, values)
		}
	}

	return b.Build()
}

// detectLocale selects the request locale in priority order.
//
// The route locale takes precedence over the query locale and the first piko_locale
// cookie. If all three are empty, the first Accept-Language entry or the fallback default
// supplies the locale.
//
// Takes r (*http.Request) which provides context and headers.
// Takes queryLocale (string) which is the first locale query parameter, or "".
// Takes cookies ([]*http.Cookie) which are the already-parsed request cookies.
//
// Returns string which is the detected locale code.
func detectLocale(r *http.Request, queryLocale string, cookies []*http.Cookie) string {
	if pctx := daemon_dto.PikoRequestCtxFromContext(r.Context()); pctx != nil && pctx.Locale != "" {
		return pctx.Locale
	}

	if queryLocale != "" {
		return queryLocale
	}

	for _, cookie := range cookies {
		if cookie.Name == "piko_locale" {
			if cookie.Value != "" {
				return cookie.Value
			}
			break
		}
	}

	if acceptLang := r.Header.Get("Accept-Language"); acceptLang != "" {
		primary, _, _ := strings.Cut(acceptLang, ",")
		return primary
	}

	return fallbackDefaultLocale
}

// buildDefaultRequestData creates a minimal RequestData for use outside HTTP contexts.
//
// Takes defaultLocale (string) which sets the locale. Uses a fallback value if empty.
//
// Returns *templater_dto.RequestData which contains default request data with GET method
// and the given locale.
func buildDefaultRequestData(defaultLocale string) *templater_dto.RequestData {
	if defaultLocale == "" {
		defaultLocale = fallbackDefaultLocale
	}
	return templater_dto.NewRequestDataBuilder().
		WithMethod("GET").
		WithURL(&url.URL{}).
		WithLocale(defaultLocale).
		WithDefaultLocale(defaultLocale).
		Build()
}

// buildBaseRequestDataBuilder creates a RequestDataBuilder with standard HTTP request
// fields filled in.
//
// Takes r (*http.Request) which provides the HTTP request to extract data from.
// Takes defaultLocale (string) which specifies the fallback locale when none is detected.
// Takes cookies ([]*http.Cookie) which are the already-parsed request cookies.
//
// Returns *templater_dto.RequestDataBuilder which is set up with the request context,
// method, host, URL and default locale. The caller sets the locale once the query has
// been read.
func buildBaseRequestDataBuilder(r *http.Request, defaultLocale string, cookies []*http.Cookie) *templater_dto.RequestDataBuilder {
	if defaultLocale == "" {
		defaultLocale = fallbackDefaultLocale
	}
	return templater_dto.NewRequestDataBuilder().
		WithContext(r.Context()).
		WithMethod(r.Method).
		WithHost(r.Host).
		WithURL(r.URL).
		WithDefaultLocale(defaultLocale).
		WithCookies(cookies)
}

// extractPathParams gets path parameters from the chi router context and adds them to the
// request data builder.
//
// Takes r (*http.Request) which provides the request with its route context.
// Takes b (*templater_dto.RequestDataBuilder) which receives the path parameters.
func extractPathParams(r *http.Request, b *templater_dto.RequestDataBuilder) {
	routeCtx := chi.RouteContext(r.Context())
	if routeCtx == nil {
		return
	}
	for i, key := range routeCtx.URLParams.Keys {
		if i < len(routeCtx.URLParams.Values) {
			b.AddPathParam(key, routeCtx.URLParams.Values[i])
		}
	}
}

// extractQueryParams reads the raw query once and adds each parameter to the request
// builder, without building an intermediate url.Values map. It skips the special "params"
// key, whose first value it parses separately and adds as path parameters, after the
// route's own path parameters.
//
// Takes rawQuery (string) which is the URL's raw query.
// Takes b (*templater_dto.RequestDataBuilder) which receives the parameters.
//
// Returns string which is the first locale query parameter, or "".
func extractQueryParams(rawQuery string, b *templater_dto.RequestDataBuilder) string {
	queryLocale := ""
	customParams := ""
	hasCustomParams := false
	ForEachQueryValue(rawQuery, func(key, value string) {
		if key == customParamsKey {
			if !hasCustomParams {
				customParams = value
				hasCustomParams = true
			}
			return
		}
		b.AddQueryParamValue(key, value)
		if key == queryLocaleKey && queryLocale == "" {
			queryLocale = value
		}
	})
	if hasCustomParams {
		parseCustomParamsCallback(customParams, func(k, v string) {
			b.AddPathParam(k, v)
		})
	}
	return queryLocale
}

// ForEachQueryValue visits each decoded key and value in a URL query.
//
// Within the direct parsing limit, valid pairs are visited in query order. Empty pairs
// and pairs with raw semicolons or invalid escapes are skipped. Unescaped keys and values
// share the rawQuery string's storage. Larger queries use url.ParseQuery and visit values
// grouped by key in unspecified key order. A parse error in that path prevents all
// visits.
//
// Takes rawQuery (string) which is the URL query without the leading '?'.
// Takes visit (func(key, value string)) which receives each valid pair.
func ForEachQueryValue(rawQuery string, visit func(key, value string)) {
	if rawQuery == "" {
		return
	}
	if strings.Count(rawQuery, "&")+1 > maxFastQueryParams() {
		forEachParsedQueryValue(rawQuery, visit)
		return
	}
	for rawQuery != "" {
		var pair string
		pair, rawQuery, _ = strings.Cut(rawQuery, "&")
		if pair == "" || strings.Contains(pair, ";") {
			continue
		}
		rawKey, rawValue, _ := strings.Cut(pair, "=")
		key, err := url.QueryUnescape(rawKey)
		if err != nil {
			continue
		}
		value, err := url.QueryUnescape(rawValue)
		if err != nil {
			continue
		}
		visit(key, value)
	}
}

// forEachParsedQueryValue visits all decoded query values when the entire query parses
// successfully.
//
// Takes rawQuery (string) which contains the encoded query string.
// Takes visit (func(key, value string)) which receives each decoded key and value.
func forEachParsedQueryValue(rawQuery string, visit func(key, value string)) {
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return
	}
	for key, keyValues := range values {
		for _, value := range keyValues {
			visit(key, value)
		}
	}
}

// parseAndExtractFormData adds multipart or URL-encoded form values to a request builder.
//
// Takes r (*http.Request) which supplies the form and its Content-Type.
// Takes b (*templater_dto.RequestDataBuilder) which receives the parsed values.
// Takes maxMultipartBytes (int64) which caps multipart data size. Values at or below zero
// use DefaultMaxMultipartFormBytes.
//
// Returns error when the form cannot be parsed.
func parseAndExtractFormData(r *http.Request, b *templater_dto.RequestDataBuilder, maxMultipartBytes int64) error {
	contentType := r.Header.Get("Content-Type")
	if contentType == "" {
		return nil
	}

	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType, _, _ = strings.Cut(contentType, ";")
		mediaType = strings.TrimSpace(mediaType)
	}

	switch {
	case strings.EqualFold(mediaType, "multipart/form-data"):
		return parseMultipartFormData(r, b, maxMultipartBytes)
	case strings.EqualFold(mediaType, "application/x-www-form-urlencoded"):
		return parseURLEncodedFormData(r, b, 0)
	default:
		return nil
	}
}

// parseMultipartFormData adds multipart form values to a request builder.
//
// The body limit bounds disk use. Temporary files are removed once parsing and copying
// finish, including on a parse error.
//
// Takes r (*http.Request) which supplies the multipart form.
// Takes b (*templater_dto.RequestDataBuilder) which receives the parsed values.
// Takes maxMultipartBytes (int64) which caps the body and in-memory form data. Values at
// or below zero use DefaultMaxMultipartFormBytes.
//
// Returns error when the form cannot be parsed or the body exceeds the limit.
func parseMultipartFormData(r *http.Request, b *templater_dto.RequestDataBuilder, maxMultipartBytes int64) error {
	if maxMultipartBytes <= 0 {
		maxMultipartBytes = DefaultMaxMultipartFormBytes
	}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(nil, r.Body, maxMultipartBytes)
	}
	if err := r.ParseMultipartForm(maxMultipartBytes); err != nil { //nolint:gosec // body capped by MaxBytesReader
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
		return fmt.Errorf("parsing multipart form data: %w", err)
	}
	if r.MultipartForm != nil {
		defer func() {
			_ = r.MultipartForm.RemoveAll()
		}()
		if r.MultipartForm.Value != nil {
			for key, values := range r.MultipartForm.Value {
				b.AddFormData(key, values)
			}
		}
	}
	return nil
}

// parseURLEncodedFormData parses URL-encoded form data and adds it to the builder. The
// request body is bounded by http.MaxBytesReader so a pathological client cannot stream
// an arbitrarily large body into memory.
//
// Takes r (*http.Request) which provides the form data to parse.
// Takes b (*templater_dto.RequestDataBuilder) which stores the parsed data.
// Takes maxBodyBytes (int64) which caps the request body; values <= 0 fall back to
// DefaultMaxURLEncodedFormBytes.
//
// Returns error when the form data cannot be parsed or the body exceeds the configured
// cap.
func parseURLEncodedFormData(r *http.Request, b *templater_dto.RequestDataBuilder, maxBodyBytes int64) error {
	if maxBodyBytes <= 0 {
		maxBodyBytes = DefaultMaxURLEncodedFormBytes
	}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(nil, r.Body, maxBodyBytes)
	}
	if err := r.ParseForm(); err != nil { //nolint:gosec // body capped by MaxBytesReader above
		return fmt.Errorf("parsing URL-encoded form data: %w", err)
	}
	for key, values := range r.PostForm {
		b.AddFormData(key, values)
	}
	return nil
}

// parseCustomParamsCallback extracts key-value pairs from a bracketed parameter string
// using zero-allocation manual parsing. The expected format is [key=value][key2=value2].
//
// Takes raw (string) which contains the parameter string to parse.
// Takes callback (func(k, v string)) which receives each key-value pair.
func parseCustomParamsCallback(raw string, callback func(k, v string)) {
	if len(raw) == 0 {
		return
	}

	for len(raw) > 0 {
		start := strings.IndexByte(raw, '[')
		if start == -1 {
			break
		}

		end := strings.IndexByte(raw[start:], ']')
		if end == -1 {
			break
		}

		inner := raw[start+1 : start+end]

		if key, val, ok := strings.Cut(inner, "="); ok && key != "" && val != "" {
			callback(key, val)
		}

		raw = raw[start+end+1:]
	}
}
