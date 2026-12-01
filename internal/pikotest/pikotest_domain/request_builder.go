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

package pikotest_domain

import (
	"context"
	"maps"
	"net/http"
	"net/url"

	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

// RequestBuilder provides a fluent API for constructing RequestData for tests. It
// simplifies the creation of test requests with proper context injection for mocks.
type RequestBuilder struct {
	// collectionData holds extra data passed to the request for use in templates.
	collectionData any

	// globalTranslations holds translation strings mapped by language code and then by
	// translation key.
	globalTranslations map[string]map[string]string

	// queryParams holds URL query parameters mapped by name.
	queryParams map[string][]string

	// formData holds form field values, keyed by field name.
	formData map[string][]string

	// pathParams holds URL path parameters to replace in the request path.
	pathParams map[string]string

	// localTranslations holds translations for specific components, grouped by locale.
	localTranslations map[string]map[string]string

	// headers stores HTTP headers to add to the request.
	headers map[string]string

	// locale is the locale code for the request (e.g. "es").
	locale string

	// defaultLocale is the fallback locale used when the primary locale is not set.
	defaultLocale string

	// host is the value for the HTTP Host header.
	host string

	// method is the HTTP method for the request (e.g. GET, POST).
	method string

	// path is the URL path for the HTTP request.
	path string
}

// NewRequest creates a test request builder for a method and path.
//
// Takes method (string) which specifies the HTTP method (e.g. GET, POST).
// Takes path (string) which supplies the request path and optional query string.
//
// Returns *RequestBuilder which configures the test request.
func NewRequest(method, path string) *RequestBuilder {
	return &RequestBuilder{
		collectionData:     nil,
		globalTranslations: nil,
		queryParams:        make(map[string][]string),
		formData:           make(map[string][]string),
		pathParams:         make(map[string]string),
		localTranslations:  nil,
		headers:            make(map[string]string),
		locale:             "en",
		defaultLocale:      "en",
		host:               "localhost",
		method:             method,
		path:               path,
	}
}

// WithQueryParam adds a single query parameter to the request. Call multiple times to add
// more than one value for the same key.
//
// Takes key (string) which is the query parameter name.
// Takes value (string) which is the query parameter value.
//
// Returns *RequestBuilder which allows method chaining.
func (b *RequestBuilder) WithQueryParam(key, value string) *RequestBuilder {
	b.queryParams[key] = append(b.queryParams[key], value)
	return b
}

// WithQueryParams adds multiple query parameters at once using a map.
//
// Takes params (map[string][]string) which maps parameter names to their values.
//
// Returns *RequestBuilder which allows method chaining.
func (b *RequestBuilder) WithQueryParams(params map[string][]string) *RequestBuilder {
	for key, values := range params {
		b.queryParams[key] = append(b.queryParams[key], values...)
	}
	return b
}

// WithFormData adds a single form field to the request. Call multiple times to add
// multiple values for the same key.
//
// Takes key (string) which specifies the form field name.
// Takes value (string) which specifies the form field value.
//
// Returns *RequestBuilder which allows method chaining.
func (b *RequestBuilder) WithFormData(key, value string) *RequestBuilder {
	b.formData[key] = append(b.formData[key], value)
	return b
}

// WithFormDataMap adds multiple form fields at once using a map.
//
// Takes data (map[string][]string) which contains the form field names and their values
// to add.
//
// Returns *RequestBuilder which allows method chaining.
func (b *RequestBuilder) WithFormDataMap(data map[string][]string) *RequestBuilder {
	for key, values := range data {
		b.formData[key] = append(b.formData[key], values...)
	}
	return b
}

// WithPathParam adds a path parameter to the request URL.
//
// Takes key (string) which specifies the parameter name without the colon.
// Takes value (string) which specifies the value to use in its place.
//
// Returns *RequestBuilder which allows method chaining.
func (b *RequestBuilder) WithPathParam(key, value string) *RequestBuilder {
	b.pathParams[key] = value
	return b
}

// WithPathParams adds multiple path parameters at once.
//
// Takes params (map[string]string) which contains the path parameters to add.
//
// Returns *RequestBuilder which allows method chaining.
func (b *RequestBuilder) WithPathParams(params map[string]string) *RequestBuilder {
	maps.Copy(b.pathParams, params)
	return b
}

// WithLocale sets the locale for the request. This affects translation lookups.
//
// Takes locale (string) which specifies the locale code for translations.
//
// Returns *RequestBuilder which allows method chaining.
func (b *RequestBuilder) WithLocale(locale string) *RequestBuilder {
	b.locale = locale
	return b
}

// WithDefaultLocale sets the default/fallback locale for the request.
//
// Takes locale (string) which specifies the fallback locale code.
//
// Returns *RequestBuilder which allows method chaining.
func (b *RequestBuilder) WithDefaultLocale(locale string) *RequestBuilder {
	b.defaultLocale = locale
	return b
}

// WithHost sets the host header for the request.
//
// Takes host (string) which specifies the host header value.
//
// Returns *RequestBuilder which allows method chaining.
func (b *RequestBuilder) WithHost(host string) *RequestBuilder {
	b.host = host
	return b
}

// WithHeader adds an HTTP header to the request.
//
// Takes key (string) which specifies the header name.
// Takes value (string) which specifies the header value.
//
// Returns *RequestBuilder which allows method chaining.
func (b *RequestBuilder) WithHeader(key, value string) *RequestBuilder {
	b.headers[key] = value
	return b
}

// WithGlobalTranslations sets the global translation map for the request. The format is
// map[locale]map[key]translation.
//
// Takes translations (map[string]map[string]string) which maps locales to their key-value
// translation pairs.
//
// Returns *RequestBuilder which allows method chaining.
func (b *RequestBuilder) WithGlobalTranslations(translations map[string]map[string]string) *RequestBuilder {
	b.globalTranslations = translations
	return b
}

// WithLocalTranslations sets the local translation map for the request. The format is
// map[locale]map[key]translation for component-specific translations.
//
// Takes translations (map[string]map[string]string) which provides the
// locale-to-key-to-translation mapping.
//
// Returns *RequestBuilder which allows method chaining.
func (b *RequestBuilder) WithLocalTranslations(translations map[string]map[string]string) *RequestBuilder {
	b.localTranslations = translations
	return b
}

// WithCollectionData sets the collection data for p-collection virtual pages. Only needed
// when testing p-collection components.
//
// Takes data (any) which specifies the collection items for the virtual page.
//
// Returns *RequestBuilder which allows method chaining.
func (b *RequestBuilder) WithCollectionData(data any) *RequestBuilder {
	b.collectionData = data
	return b
}

// Build constructs the final RequestData from the builder's configuration.
//
// Mock dependencies can be injected through ctx values.
//
// Returns *templater_dto.RequestData which contains the fully configured request data
// ready for use.
func (b *RequestBuilder) Build(ctx context.Context) *templater_dto.RequestData {
	parsedURL, _ := url.Parse(b.path)

	builder := templater_dto.NewRequestDataBuilder().
		WithContext(ctx).
		WithMethod(b.method).
		WithHost(b.host).
		WithURL(parsedURL).
		WithLocale(b.locale).
		WithDefaultLocale(b.defaultLocale).
		WithCollectionData(b.collectionData)

	for key, value := range b.pathParams {
		builder.AddPathParam(key, value)
	}
	for key, values := range b.queryValues(parsedURL) {
		builder.AddQueryParam(key, values)
	}
	for key, values := range b.formData {
		builder.AddFormData(key, values)
	}

	reqData := builder.Build()
	b.applyTranslations(ctx, reqData)

	return reqData
}

// BuildHTTPRequest creates an actual *http.Request in addition to RequestData. Use it in
// tests that need to simulate the full HTTP layer.
//
// Mock dependencies can be injected through ctx values.
//
// Returns *http.Request which is the constructed HTTP request ready for use.
// Returns *templater_dto.RequestData which contains the parsed request data.
func (b *RequestBuilder) BuildHTTPRequest(ctx context.Context) (*http.Request, *templater_dto.RequestData) {
	parsedURL, _ := url.Parse(b.path)
	query := b.queryValues(parsedURL)
	if len(b.queryParams) > 0 {
		parsedURL.RawQuery = query.Encode()
	}

	httpReq, _ := http.NewRequestWithContext(ctx, b.method, parsedURL.String(), nil)
	httpReq.Host = b.host

	for key, value := range b.headers {
		httpReq.Header.Set(key, value)
	}

	builder := templater_dto.NewRequestDataBuilder().
		WithContext(httpReq.Context()).
		WithMethod(httpReq.Method).
		WithHost(httpReq.Host).
		WithURL(httpReq.URL).
		WithLocale(b.locale).
		WithDefaultLocale(b.defaultLocale).
		WithCollectionData(b.collectionData)

	for key, value := range b.pathParams {
		builder.AddPathParam(key, value)
	}
	for key, values := range query {
		builder.AddQueryParam(key, values)
	}
	for key, values := range b.formData {
		builder.AddFormData(key, values)
	}

	reqData := builder.Build()
	b.applyTranslations(ctx, reqData)

	return httpReq, reqData
}

// queryValues merges query parameters from the request path with those added by the
// builder. For each key, values from the path come first.
//
// Takes parsedURL (*url.URL) which is the parsed request path, or nil when the path could
// not be parsed.
//
// Returns url.Values which holds every query parameter of the request.
func (b *RequestBuilder) queryValues(parsedURL *url.URL) url.Values {
	query := url.Values{}
	if parsedURL != nil {
		query = parsedURL.Query()
	}
	for key, values := range b.queryParams {
		query[key] = append(query[key], values...)
	}
	return query
}

// applyTranslations builds the global and local translation stores configured on the
// builder and sets them on reqData. Templates that cannot be parsed render as literal
// text and are reported once per build through the logger carried by ctx.
//
// Takes reqData (*templater_dto.RequestData) which receives the stores.
func (b *RequestBuilder) applyTranslations(ctx context.Context, reqData *templater_dto.RequestData) {
	if b.globalTranslations != nil {
		store := i18n_domain.NewStore(b.defaultLocale)
		i18n_domain.ReportTemplateProblems(ctx, "pikotest global translations", store.AddAllTranslations(ctx, b.globalTranslations))
		reqData.SetGlobalStore(store)
	}
	if b.localTranslations != nil {
		store := i18n_domain.NewStore(b.defaultLocale)
		i18n_domain.ReportTemplateProblems(ctx, "pikotest local translations", store.AddAllTranslations(ctx, b.localTranslations))
		reqData.SetLocalStore(store)
	}
}
