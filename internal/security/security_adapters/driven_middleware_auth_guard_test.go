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

package security_adapters

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/daemon/daemon_dto"
)

func TestAuthGuardMiddleware_PublicPaths(t *testing.T) {
	t.Parallel()

	guard := NewAuthGuardMiddleware(daemon_dto.AuthGuardConfig{
		PublicPaths:    []string{"/login", "/signup"},
		PublicPrefixes: []string{"/static/", "/_piko/"},
	})

	tests := []struct {
		name string
		path string
	}{
		{"exact public path", "/login"},
		{"exact public path signup", "/signup"},
		{"public prefix static", "/static/style.css"},
		{"public prefix piko", "/_piko/dev/events"},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			called := false
			handler := guard.Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				called = true
			}))
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, testCase.path, nil)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			assert.True(t, called)
		})
	}
}

func TestAuthGuardMiddleware_PublicPrefixBoundaries(t *testing.T) {
	t.Parallel()

	guard := NewAuthGuardMiddleware(daemon_dto.AuthGuardConfig{
		PublicPaths:    []string{"/login"},
		PublicPrefixes: []string{"/static", "/assets/"},
		LoginPath:      "/login",
	})

	tests := []struct {
		name   string
		target string
		public bool
	}{
		{name: "prefix itself", target: "/static", public: true},
		{name: "path under prefix", target: "/static/logo.svg", public: true},
		{name: "trailing-slash prefix keeps its slash", target: "/assets/", public: true},
		{name: "trailing-slash prefix without slash", target: "/assets", public: false},
		{name: "sibling sharing the prefix text", target: "/staticx", public: false},
		{name: "dot segments leaving the prefix", target: "/static/../account", public: false},
		{name: "encoded slashes leaving the prefix", target: "/static%2F..%2Faccount", public: false},
		{name: "dot segments staying inside the prefix", target: "/static/./logo.svg", public: false},
		{name: "dot segments reaching a public path", target: "/account/../login", public: false},
		{name: "repeated slashes", target: "//static//logo.svg", public: false},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			called := false
			handler := guard.Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				called = true
			}))
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, testCase.target, nil)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			assert.Equal(t, testCase.public, called, "target %s", testCase.target)
		})
	}
}

func TestAuthGuardMiddleware_ProtectedRoute_Unauthenticated(t *testing.T) {
	t.Parallel()

	guard := NewAuthGuardMiddleware(daemon_dto.AuthGuardConfig{
		PublicPaths: []string{"/login"},
		LoginPath:   "/login",
	})

	called := false
	handler := guard.Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/dashboard", nil)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	assert.False(t, called)
	assert.Equal(t, http.StatusSeeOther, recorder.Code)
	assert.Contains(t, recorder.Header().Get("Location"), "/login")
	assert.Contains(t, recorder.Header().Get("Location"), "redirect=%2Fdashboard")
}

func TestAuthGuardMiddleware_ProtectedRoute_Authenticated(t *testing.T) {
	t.Parallel()

	guard := NewAuthGuardMiddleware(daemon_dto.AuthGuardConfig{
		PublicPaths: []string{"/login"},
	})

	called := false
	handler := guard.Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))

	pctx := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(pctx)
	pctx.CachedAuth = &stubAuthContext{authenticated: true, userID: "user-1"}

	ctx := daemon_dto.WithPikoRequestCtx(context.Background(), pctx)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/dashboard", nil)
	request = request.WithContext(ctx)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	assert.True(t, called)
	assert.Equal(t, http.StatusOK, recorder.Code)
}

func TestAuthGuardMiddleware_OnUnauthenticated_Callback(t *testing.T) {
	t.Parallel()

	callbackInvoked := false
	var receivedAuth daemon_dto.AuthContext

	guard := NewAuthGuardMiddleware(daemon_dto.AuthGuardConfig{
		OnUnauthenticated: func(writer http.ResponseWriter, _ *http.Request, auth daemon_dto.AuthContext) {
			callbackInvoked = true
			receivedAuth = auth
			writer.WriteHeader(http.StatusForbidden)
		},
	})

	handler := guard.Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("handler should not be called")
	}))

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/protected", nil)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	assert.True(t, callbackInvoked)
	assert.Nil(t, receivedAuth)
	assert.Equal(t, http.StatusForbidden, recorder.Code)
}

func TestAuthGuardMiddleware_DefaultLoginPath(t *testing.T) {
	t.Parallel()

	guard := NewAuthGuardMiddleware(daemon_dto.AuthGuardConfig{})

	handler := guard.Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("handler should not be called")
	}))

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/secret", nil)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusSeeOther, recorder.Code)
	assert.Contains(t, recorder.Header().Get("Location"), "/login")
}

func TestAuthGuardDoesNotLoopOnItsOwnLoginPage(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		config    daemon_dto.AuthGuardConfig
		path      string
		expectHit bool
	}{
		{name: "default config exempts /login", config: daemon_dto.AuthGuardConfig{}, path: "/login", expectHit: true},
		{
			name:      "a custom login path is exempt",
			config:    daemon_dto.AuthGuardConfig{LoginPath: "/sign-in"},
			path:      "/sign-in",
			expectHit: true,
		},
		{
			name:      "a login path carrying a query is exempt by its path",
			config:    daemon_dto.AuthGuardConfig{LoginPath: "/sign-in?next=1"},
			path:      "/sign-in",
			expectHit: true,
		},
		{name: "trailing slash matches", config: daemon_dto.AuthGuardConfig{}, path: "/login/", expectHit: true},
		{name: "the captcha challenge is exempt", config: daemon_dto.AuthGuardConfig{}, path: captchaChallengePath, expectHit: true},
		{name: "an ordinary page is still guarded", config: daemon_dto.AuthGuardConfig{}, path: "/dashboard", expectHit: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			reached := false
			guard := NewAuthGuardMiddleware(testCase.config)
			handler := guard.Handler(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				reached = true
				writer.WriteHeader(http.StatusOK)
			}))

			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, testCase.path, nil))

			assert.Equal(t, testCase.expectHit, reached,
				"a guarded login page redirects to itself, which loops until the browser gives up")
		})
	}
}

func TestRespondUnauthenticatedNegotiates(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		headers    map[string]string
		wantStatus int
	}{
		{
			name:       "a browser navigation is redirected",
			headers:    map[string]string{"Sec-Fetch-Dest": "document", "Accept": "text/html"},
			wantStatus: http.StatusSeeOther,
		},
		{
			name:       "a fetch call gets a status it can read",
			headers:    map[string]string{"Sec-Fetch-Dest": "empty"},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "a stream gets a status",
			headers:    map[string]string{"Accept": "text/event-stream"},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "a JSON client gets a status",
			headers:    map[string]string{"Accept": "application/json"},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "a browser asking for both prefers the page",
			headers:    map[string]string{"Accept": "text/html,application/json"},
			wantStatus: http.StatusSeeOther,
		},
		{
			name:       "an XHR gets a status",
			headers:    map[string]string{"X-Requested-With": "XMLHttpRequest"},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "a JSON post gets a status",
			headers:    map[string]string{"Content-Type": "application/json"},
			wantStatus: http.StatusUnauthorized,
		},
		{name: "an unmarked request is redirected", headers: nil, wantStatus: http.StatusSeeOther},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/dashboard", nil)
			for header, value := range testCase.headers {
				request.Header.Set(header, value)
			}

			recorder := httptest.NewRecorder()
			RespondUnauthenticated(recorder, request, nil, daemon_dto.AuthGuardConfig{})

			assert.Equal(t, testCase.wantStatus, recorder.Code)

			if testCase.wantStatus == http.StatusUnauthorized {
				assert.Contains(t, recorder.Body.String(), `"login"`,
					"a machine caller needs to be told where to authenticate")
				assert.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
			}
		})
	}
}

func TestRespondUnauthenticatedPrefersACustomHandler(t *testing.T) {
	t.Parallel()

	called := false
	config := daemon_dto.AuthGuardConfig{
		OnUnauthenticated: func(writer http.ResponseWriter, _ *http.Request, _ daemon_dto.AuthContext) {
			called = true
			writer.WriteHeader(http.StatusTeapot)
		},
	}

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/dashboard", nil)
	request.Header.Set("Accept", "application/json")
	recorder := httptest.NewRecorder()

	RespondUnauthenticated(recorder, request, nil, config)

	assert.True(t, called)
	assert.Equal(t, http.StatusTeapot, recorder.Code)
}

func TestAuthGuardMiddlewareJudgesThePathTheRouterServes(t *testing.T) {
	t.Parallel()

	guard := NewAuthGuardMiddleware(daemon_dto.AuthGuardConfig{
		PublicPaths:    []string{"/login"},
		PublicPrefixes: []string{"/static"},
		LoginPath:      "/login",
	})
	router := chi.NewRouter()
	router.Use(guard.Handler)
	served := make(chan string, 1)
	record := func(name string) http.HandlerFunc {
		return func(http.ResponseWriter, *http.Request) { served <- name }
	}
	router.Get("/login", record("login"))
	router.Get("/account/{id}", record("account"))
	router.Get("/static/*", record("static"))
	router.Get("/*", record("catch-all"))

	tests := []struct {
		name   string
		target string
	}{
		{name: "encoded slash climbing to a public page", target: "/account/..%2Flogin"},
		{name: "encoded slash climbing into a public prefix", target: "/account/..%2Fstatic%2Fx"},
		{name: "literal dot segments reaching a public page", target: "/private/../login"},
		{name: "literal dot segments leaving a public prefix", target: "/static/../private"},
		{name: "encoded dot segments leaving a public prefix", target: "/static/%2e%2e/private"},
		{name: "repeated slashes", target: "//login"},
		{name: "encoded backslash", target: "/static/..%5Cprivate"},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.test/", nil)
			request.URL = mustParseRequestURI(t, testCase.target)
			request.RequestURI = testCase.target
			recorder := httptest.NewRecorder()

			router.ServeHTTP(recorder, request)

			select {
			case name := <-served:
				assert.Failf(t, "unauthenticated request was served", "%s reached the %s handler", testCase.target, name)
			default:
			}
		})
	}

	for _, target := range []string{"/login", "/static/logo.svg"} {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		router.ServeHTTP(httptest.NewRecorder(), request)
		require.Len(t, served, 1, "%s must stay public", target)
		<-served
	}
}

func mustParseRequestURI(t *testing.T, target string) *url.URL {
	t.Helper()
	parsed, err := url.ParseRequestURI(target)
	require.NoError(t, err)
	return parsed
}
