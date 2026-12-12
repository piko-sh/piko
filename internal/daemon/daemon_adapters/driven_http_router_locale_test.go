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
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/seo/seo_dto"
	"piko.sh/piko/internal/templater/templater_domain"
)

var (
	referenceRouteParamPattern = regexp.MustCompile(`\{([a-zA-Z_][a-zA-Z0-9_]*)(?::[^}]*)?\}`)
)

func TestSubstituteRouteParams_EscapesUnsafeCharacters(t *testing.T) {
	t.Parallel()

	const pattern = "/docs/{slug}"
	params := map[string]string{"slug": `a"><script>alert(1)</script>`}

	got := seo_dto.EscapePathSegments(substituteRouteParams(pattern, params))

	assert.NotContains(t, got, "<", "raw '<' must be percent-encoded to %%3C")
	assert.NotContains(t, got, ">", "raw '>' must be percent-encoded to %%3E")
	assert.NotContains(t, got, `"`, "raw '\"' must be percent-encoded to %%22")

	assert.Contains(t, got, "%3C", "'<' should encode to %%3C")
	assert.Contains(t, got, "%3E", "'>' should encode to %%3E")
	assert.Contains(t, got, "%22", "'\"' should encode to %%22")

	assert.True(t, strings.HasPrefix(got, "/docs/"), "static path structure must be preserved")
}

func TestRedirectCatchAllTrailingSlash(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		target   string
		location string
		redirect bool
	}{
		{name: "slashed capture redirects", target: "/articles/hello/", location: "/articles/hello", redirect: true},
		{name: "repeated slashes collapse", target: "/articles/hello//", location: "/articles/hello", redirect: true},
		{name: "nested capture redirects", target: "/docs/a/b/", location: "/docs/a/b", redirect: true},
		{name: "query string preserved", target: "/articles/hello/?ref=nav", location: "/articles/hello?ref=nav", redirect: true},
		{name: "escaped segment preserved", target: "/articles/caf%C3%A9%2Fx/", location: "/articles/caf%C3%A9%2Fx", redirect: true},
		{name: "slashless capture served", target: "/articles/hello"},
		{name: "nested slashless capture served", target: "/docs/a/b"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var redirected bool
			router := chi.NewRouter()
			handler := func(w http.ResponseWriter, request *http.Request) {
				redirected = redirectCatchAllTrailingSlash(w, request)
			}
			router.Get("/articles/*", handler)
			router.Get("/docs/*", handler)

			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.com"+testCase.target, nil)
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			assert.Equal(t, testCase.redirect, redirected)
			if testCase.redirect {
				assert.Equal(t, http.StatusPermanentRedirect, recorder.Code)
				assert.Equal(t, testCase.location, recorder.Header().Get("Location"))
			}
		})
	}
}

func TestRedirectCatchAllTrailingSlash_NoRouteContext(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.com/articles/hello/", nil)
	recorder := httptest.NewRecorder()

	assert.False(t, redirectCatchAllTrailingSlash(recorder, request))
}

func substituteWithRegex(pattern string, params map[string]string) string {
	if len(params) == 0 {
		return pattern
	}
	return referenceRouteParamPattern.ReplaceAllStringFunc(pattern, func(match string) string {
		name := match[1 : len(match)-1]
		if colon := strings.IndexByte(name, ':'); colon >= 0 {
			name = name[:colon]
		}
		if value, ok := params[name]; ok {
			return value
		}
		return match
	})
}

func FuzzSubstituteRouteParams(f *testing.F) {
	for _, seed := range []string{
		"/", "/blog/{slug}", "/{id}/{slug:.+}", "/{missing}/{slug}", "/{1bad}/{slug}", "/{}",
		"/{slug", "/{slug:[a-z]+}/end", "/{_x}{id}", "/a{slug}b", "{slug}", "{{slug}}", "{slug:{id}}",
		"/posts/{id:[0-9]{4}}", "/{slug:}", "{a:b}c}", "{\u00e9}",
	} {
		f.Add(seed, "v")
	}
	f.Fuzz(func(t *testing.T, pattern, value string) {
		params := map[string]string{"slug": value, "id": "7", "_x": "u", "a": "{slug}"}
		got := substituteRouteParams(pattern, params)
		if !hasNestedOrEscapedRegexBraces(pattern) {
			assert.Equal(t, substituteWithRegex(pattern, params), got, "pattern %q", pattern)
		}
	})
}

func hasNestedOrEscapedRegexBraces(pattern string) bool {
	if !strings.Contains(pattern, ":") {
		return false
	}
	return strings.Contains(pattern, `\`) || strings.Count(pattern, "{") > 1
}

func TestSubstituteRouteParams_MatchesTheRegexForm(t *testing.T) {
	t.Parallel()

	params := map[string]string{"slug": "a b", "id": "7", "_x": "u"}
	patterns := []string{
		"/", "/blog", "/blog/{slug}", "/{id}/{slug:.+}", "/{missing}/{slug}", "/{1bad}/{slug}",
		"/{}", "/{slug", "/{slug:[a-z]+}/end", "/{_x}{id}", "/a{slug}b", "{slug}",
	}
	for _, pattern := range patterns {
		assert.Equal(t, substituteWithRegex(pattern, params), substituteRouteParams(pattern, params), "pattern %q", pattern)
	}
	assert.Equal(t, "/blog/{slug}", substituteRouteParams("/blog/{slug}", nil))
}

func TestSubstituteRouteParams_PatternWithoutPlaceholdersDoesNotAllocate(t *testing.T) {
	params := map[string]string{"slug": "a"}
	allocations := testing.AllocsPerRun(100, func() {
		_ = substituteRouteParams("/about/team", params)
	})
	assert.Zero(t, allocations)
}

func TestPatternsHavePlaceholders(t *testing.T) {
	t.Parallel()

	assert.True(t, patternsHavePlaceholders(map[string]string{"en": "/about", "fr": "/blog/{slug}"}))
	assert.False(t, patternsHavePlaceholders(map[string]string{"en": "/about"}))
	assert.False(t, patternsHavePlaceholders(nil))
}

func TestNewStaticHostLocaleHeadCache_Eligibility(t *testing.T) {
	t.Parallel()

	staticEntry := &templater_domain.MockPageEntryView{
		GetRoutePatternsFunc: func() map[string]string { return map[string]string{"en": "/about"} },
	}
	dynamicEntry := &templater_domain.MockPageEntryView{
		GetRoutePatternsFunc: func() map[string]string { return map[string]string{"en": "/blog/{slug}"} },
	}
	emptyEntry := &templater_domain.MockPageEntryView{
		GetRoutePatternsFunc: func() map[string]string { return map[string]string{} },
	}

	assert.Nil(t, newStaticHostLocaleHeadCache(nil, &config.WebsiteConfig{}))
	assert.Nil(t, newStaticHostLocaleHeadCache(staticEntry, nil))
	assert.Nil(t, newStaticHostLocaleHeadCache(staticEntry, &config.WebsiteConfig{CanonicalBaseURL: "https://example.com"}))
	assert.Nil(t, newStaticHostLocaleHeadCache(dynamicEntry, &config.WebsiteConfig{}))
	assert.Nil(t, newStaticHostLocaleHeadCache(emptyEntry, &config.WebsiteConfig{}))
	assert.NotNil(t, newStaticHostLocaleHeadCache(staticEntry, &config.WebsiteConfig{}))
}

func TestStaticHostLocaleHeadCache_ZeroAllocsOnRepeatedRequests(t *testing.T) {
	t.Run("single locale", func(t *testing.T) {
		entry := &templater_domain.MockPageEntryView{
			GetRoutePatternsFunc: func() map[string]string { return map[string]string{"en": "/simple"} },
		}
		configuration := &config.WebsiteConfig{I18n: config.I18nConfig{Locales: []string{"en"}, DefaultLocale: "en"}}
		cache := newStaticHostLocaleHeadCache(entry, configuration)
		require.NotNil(t, cache)

		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://localhost:8080/simple", nil)
		request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), &daemon_dto.PikoRequestCtx{Locale: "en"}))

		first := cache.resolve(request)
		require.NotNil(t, first)
		assert.Equal(t, "http://localhost:8080/simple", first.CanonicalURL)

		samePointer := true
		allocations := testing.AllocsPerRun(100, func() {
			if cache.resolve(request) != first {
				samePointer = false
			}
		})
		assert.True(t, samePointer, "expected cached LocaleSEOHead pointer")
		assert.Zero(t, allocations)
	})

	t.Run("multi locale", func(t *testing.T) {
		entry := &templater_domain.MockPageEntryView{
			GetRoutePatternsFunc: func() map[string]string {
				return map[string]string{"en": "/about", "fr": "/fr/about"}
			},
		}
		configuration := &config.WebsiteConfig{I18n: config.I18nConfig{Locales: []string{"en", "fr"}, DefaultLocale: "en"}}
		cache := newStaticHostLocaleHeadCache(entry, configuration)
		require.NotNil(t, cache)

		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.test/fr/about", nil)
		request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), &daemon_dto.PikoRequestCtx{Locale: "fr"}))

		first := cache.resolve(request)
		require.NotNil(t, first)
		assert.Equal(t, "https://example.test/fr/about", first.CanonicalURL)
		require.Len(t, first.AlternateLinks, 3)

		samePointer := true
		allocations := testing.AllocsPerRun(100, func() {
			if cache.resolve(request) != first {
				samePointer = false
			}
		})
		assert.True(t, samePointer, "expected cached LocaleSEOHead pointer")
		assert.Zero(t, allocations)
	})
}

func TestStaticHostLocaleHeadCache_IsolatesHostSchemeAndLocaleChanges(t *testing.T) {
	t.Parallel()

	entry := &templater_domain.MockPageEntryView{
		GetRoutePatternsFunc: func() map[string]string {
			return map[string]string{"en": "/pricing", "fr": "/fr/pricing"}
		},
	}
	configuration := &config.WebsiteConfig{I18n: config.I18nConfig{Locales: []string{"en", "fr"}, DefaultLocale: "en"}}
	cache := newStaticHostLocaleHeadCache(entry, configuration)
	require.NotNil(t, cache)

	buildRequest := func(host string, useTLS bool, locale, forwardedProto string) *http.Request {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+host+"/pricing", nil)
		if useTLS {
			request.TLS = &tls.ConnectionState{}
		}
		if forwardedProto != "" {
			request.Header.Set("X-Forwarded-Proto", forwardedProto)
		}
		return request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), &daemon_dto.PikoRequestCtx{Locale: locale}))
	}

	requestHTTP := buildRequest("alpha.example.test", false, "en", "")
	headHTTP := cache.resolve(requestHTTP)
	require.NotNil(t, headHTTP)
	assert.Equal(t, "http://alpha.example.test/pricing", headHTTP.CanonicalURL)
	assert.Equal(t, "en", headHTTP.Language)

	requestOtherHost := buildRequest("beta.example.test", false, "en", "")
	headOtherHost := cache.resolve(requestOtherHost)
	require.NotNil(t, headOtherHost)
	assert.Equal(t, "http://beta.example.test/pricing", headOtherHost.CanonicalURL)
	assert.Equal(t, "http://alpha.example.test/pricing", headHTTP.CanonicalURL)
	assert.NotSame(t, headHTTP, headOtherHost)

	requestForwarded := buildRequest("beta.example.test", false, "en", "https")
	headForwarded := cache.resolve(requestForwarded)
	assert.Equal(t, computeAutoLocaleHead(requestForwarded, entry, configuration), headForwarded)
	assert.Equal(t, "http://beta.example.test/pricing", headForwarded.CanonicalURL)

	requestTLS := buildRequest("beta.example.test", true, "en", "https")
	headTLS := cache.resolve(requestTLS)
	require.NotNil(t, headTLS)
	assert.Equal(t, "https://beta.example.test/pricing", headTLS.CanonicalURL)
	assert.Equal(t, "http://beta.example.test/pricing", headOtherHost.CanonicalURL)
	assert.NotSame(t, headOtherHost, headTLS)

	requestFrench := buildRequest("beta.example.test", true, "fr", "https")
	headFrench := cache.resolve(requestFrench)
	require.NotNil(t, headFrench)
	assert.Equal(t, "fr", headFrench.Language)
	assert.Equal(t, "https://beta.example.test/fr/pricing", headFrench.CanonicalURL)
	assert.Equal(t, "en", headTLS.Language)
	assert.Equal(t, "https://beta.example.test/pricing", headTLS.CanonicalURL)
}

func TestStaticHostLocaleHeadCache_ConcurrentAccessIsRaceFree(t *testing.T) {
	t.Parallel()

	entry := &templater_domain.MockPageEntryView{
		GetRoutePatternsFunc: func() map[string]string {
			return map[string]string{"en": "/docs", "fr": "/fr/docs"}
		},
	}
	configuration := &config.WebsiteConfig{I18n: config.I18nConfig{Locales: []string{"en", "fr"}, DefaultLocale: "en"}}
	cache := newStaticHostLocaleHeadCache(entry, configuration)
	require.NotNil(t, cache)

	type variant struct {
		host   string
		locale string
		useTLS bool
	}
	variants := []variant{
		{host: "one.example.test", locale: "en", useTLS: false},
		{host: "one.example.test", locale: "en", useTLS: true},
		{host: "two.example.test", locale: "fr", useTLS: false},
		{host: "two.example.test", locale: "fr", useTLS: true},
	}

	const workers = 16
	const iterations = 100
	var waitGroup sync.WaitGroup
	for worker := range workers {
		waitGroup.Go(func() {
			for step := range iterations {
				selected := variants[(worker+step)%len(variants)]
				request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+selected.host+"/docs", nil)
				if selected.useTLS {
					request.TLS = &tls.ConnectionState{}
				}
				request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), &daemon_dto.PikoRequestCtx{Locale: selected.locale}))

				got := cache.resolve(request)
				want := computeAutoLocaleHead(request, entry, configuration)
				assert.Equal(t, want, got)
			}
		})
	}
	waitGroup.Wait()
}

func TestSubstituteRouteParams_NestedRegexBraces(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		pattern string
		params  map[string]string
		want    string
	}{
		{
			name:    "single quantifier brace",
			pattern: "/posts/{id:[0-9]{4}}/view",
			params:  map[string]string{"id": "2026"},
			want:    "/posts/2026/view",
		},
		{
			name:    "multiple nested quantifier braces",
			pattern: "/archive/{year:[0-9]{4}}/{code:[a-z]{1,3}-[0-9]{2,4}}",
			params:  map[string]string{"year": "2026", "code": "ab-42"},
			want:    "/archive/2026/ab-42",
		},
		{
			name:    "escaped braces in regex",
			pattern: `/item/{key:\{[a-z]+\}}`,
			params:  map[string]string{"key": "{abc}"},
			want:    "/item/{abc}",
		},
		{
			name:    "unbalanced nested brace stays untouched",
			pattern: "/posts/{id:[0-9]{4}",
			params:  map[string]string{"id": "2026"},
			want:    "/posts/{id:[0-9]{4}",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, substituteRouteParams(testCase.pattern, testCase.params))
		})
	}
}
