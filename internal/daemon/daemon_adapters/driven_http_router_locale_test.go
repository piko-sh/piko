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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"piko.sh/piko/internal/seo/seo_dto"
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

	cases := []struct {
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

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var redirected bool
			router := chi.NewRouter()
			handler := func(w http.ResponseWriter, request *http.Request) {
				redirected = redirectCatchAllTrailingSlash(w, request)
			}
			router.Get("/articles/*", handler)
			router.Get("/docs/*", handler)

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.com"+tc.target, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, tc.redirect, redirected)
			if tc.redirect {
				assert.Equal(t, http.StatusPermanentRedirect, rec.Code)
				assert.Equal(t, tc.location, rec.Header().Get("Location"))
			}
		})
	}
}

func TestRedirectCatchAllTrailingSlash_NoRouteContext(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.com/articles/hello/", nil)
	rec := httptest.NewRecorder()

	assert.False(t, redirectCatchAllTrailingSlash(rec, req))
}
