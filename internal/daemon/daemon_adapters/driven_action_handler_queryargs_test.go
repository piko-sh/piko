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
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/security/security_dto"
	pikobinder "piko.sh/piko/wdk/binder"
)

func TestQueryArguments(t *testing.T) {
	read := func(t *testing.T, target string, limit int) (map[string]any, error) {
		t.Helper()

		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		return queryArguments(request, limit)
	}

	t.Run("a parameter given once stays scalar", func(t *testing.T) {
		arguments, err := read(t, "/?repo=prick&limit=50", defaultMaxQueryArguments)

		require.NoError(t, err)
		assert.Equal(t, map[string]any{"repo": "prick", "limit": "50"}, arguments)
	})

	t.Run("a repeated parameter becomes a slice in query order", func(t *testing.T) {
		arguments, err := read(t, "/?ref=main&ref=next", defaultMaxQueryArguments)

		require.NoError(t, err)
		assert.Equal(t, map[string]any{"ref": []any{"main", "next"}}, arguments)
	})

	t.Run("path syntax in a name is passed through unchanged", func(t *testing.T) {
		arguments, err := read(t, "/?address.city=London&tags%5B0%5D=a&meta%5B%27k%27%5D=v", defaultMaxQueryArguments)

		require.NoError(t, err)
		assert.Equal(t, map[string]any{"address.city": "London", "tags[0]": "a", "meta['k']": "v"}, arguments)
	})

	t.Run("no query string yields an empty map, never nil", func(t *testing.T) {
		arguments, err := read(t, "/", defaultMaxQueryArguments)

		require.NoError(t, err)
		require.NotNil(t, arguments)
		assert.Empty(t, arguments)
	})

	t.Run("the ephemeral CSRF token is transport plumbing, not input", func(t *testing.T) {
		arguments, err := read(t, "/?repo=prick&"+csrfEphemeralTokenKey+"=abc123", 1)

		require.NoError(t, err)
		assert.Equal(t, map[string]any{"repo": "prick"}, arguments,
			"binding the framework's own token would expose it to the action's input, "+
				"and it does not count towards the limit")
	})

	t.Run("a query exactly at the limit keeps every parameter", func(t *testing.T) {
		values := url.Values{}
		for index := range 8 {
			values.Set("k"+strconv.Itoa(index), "v")
		}

		arguments, err := read(t, "/?"+values.Encode(), 8)

		require.NoError(t, err)
		assert.Len(t, arguments, 8)
	})

	t.Run("a query over the limit is refused rather than truncated", func(t *testing.T) {
		values := url.Values{}
		for index := range 9 {
			values.Set("k"+strconv.Itoa(index), "v")
		}

		_, err := read(t, "/?"+values.Encode(), 8)

		require.ErrorIs(t, err, errTooManyQueryArguments)
	})

	t.Run("repeated values count towards the limit", func(t *testing.T) {
		_, err := read(t, "/?a=1&a=2&a=3", 2)

		require.ErrorIs(t, err, errTooManyQueryArguments)
	})

	t.Run("a pathological query is refused before it is parsed", func(t *testing.T) {
		_, err := read(t, "/?"+strings.Repeat("k=v&", defaultMaxQueryArguments*4), defaultMaxQueryArguments)

		require.ErrorIs(t, err, errTooManyQueryArguments)
	})

	t.Run("a malformed query is refused", func(t *testing.T) {
		_, err := read(t, "/?name=%zz", defaultMaxQueryArguments)

		require.ErrorIs(t, err, errInvalidQuery)
	})
}

func TestGetActionRejectsQueryOverTheLimit(t *testing.T) {
	invoked := false

	handler := NewActionHandler(nil, 1<<20, nil, security_dto.RateLimitValues{}, false, nil, nil)
	handler.maxQueryArguments = 2
	handler.Register(ActionHandlerEntry{
		Name:   "resource.Fetch",
		Method: http.MethodGet,
		Create: func() any { return &struct{}{} },
		Invoke: func(context.Context, any, map[string]any) (any, error) {
			invoked = true

			return nil, nil
		},
	})

	router := chi.NewRouter()
	handler.Mount(router, "/_piko/actions")

	testCases := []struct {
		name     string
		target   string
		wantCode string
	}{
		{name: "too many parameters", target: "/_piko/actions/resource.Fetch?a=1&b=2&c=3", wantCode: errorCodeTooManyQueryArguments},
		{name: "malformed query", target: "/_piko/actions/resource.Fetch?a=%zz", wantCode: errorCodeInvalidQuery},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tc.target, nil)
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			assert.Contains(t, recorder.Body.String(), tc.wantCode)
		})
	}
	assert.False(t, invoked, "a refused query must not reach the action")
}

func TestRequestArgumentsIgnoresHeadAndGetBodies(t *testing.T) {
	handler := NewActionHandler(nil, 1<<20, nil, security_dto.RateLimitValues{}, false, nil, nil)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			request := httptest.NewRequestWithContext(t.Context(), method, "/?id=42", strings.NewReader(`{"id":"from-body"}`))
			request.Header.Set("Content-Type", "application/json")

			arguments, err := handler.requestArguments(request)

			require.NoError(t, err)
			assert.Equal(t, map[string]any{"id": "42"}, arguments)
		})
	}
}

func TestQueryArgumentLimitDefaultsWhenUnset(t *testing.T) {
	handler := NewActionHandler(nil, 1<<20, nil, security_dto.RateLimitValues{}, false, nil, nil)
	assert.Equal(t, defaultMaxQueryArguments, handler.queryArgumentLimit())

	handler.maxQueryArguments = 5
	assert.Equal(t, 5, handler.queryArgumentLimit())
}

var (
	errRejectedInput = errors.New("input rejected")
)

type aliasStreamInput struct {
	Repo  string `json:"repo" validate:"required"`
	Limit int    `json:"limit"`
}

func TestSSEGetAliasBindsRequiredInputFromTheQueryString(t *testing.T) {

	bind := func(bound *aliasStreamInput) func(context.Context, any, map[string]any) error {
		return func(ctx context.Context, _ any, arguments map[string]any) error {
			return pikobinder.BindMap(ctx, bound,
				pikobinder.ActionInputSource(arguments, "input"),
				pikobinder.IgnoreUnknownKeys(true),
				pikobinder.WithDocumentScaleLimits(),
				pikobinder.WithValidation(true),
			)
		}
	}

	serve := func(t *testing.T, target string) (*aliasStreamInput, *httptest.ResponseRecorder) {
		t.Helper()

		var bound aliasStreamInput

		handler := NewActionHandler(nil, 1<<20, nil, security_dto.RateLimitValues{}, false, nil, nil)
		handler.Register(ActionHandlerEntry{
			Name:        "stream.Events",
			Method:      http.MethodPost,
			HasSSE:      true,
			SSEGetAlias: true,
			Create:      func() any { return &struct{}{} },
			Invoke:      func(context.Context, any, map[string]any) (any, error) { return nil, nil },
			Bind:        bind(&bound),
		})

		router := chi.NewRouter()
		handler.Mount(router, "/_piko/actions")

		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		request.Header.Set("Accept", "text/event-stream")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)

		return &bound, recorder
	}

	t.Run("the query satisfies a required field", func(t *testing.T) {
		bound, recorder := serve(t, "/_piko/actions/stream.Events?repo=prick&limit=50")

		assert.NotEqual(t, http.StatusUnprocessableEntity, recorder.Code,
			"a required field must be satisfiable over the alias an EventSource has to use")
		assert.Equal(t, "prick", bound.Repo)
		assert.Equal(t, 50, bound.Limit,
			"the binder's converters turn the query's strings into the declared types")
	})

	t.Run("an absent parameter is left absent, not fabricated", func(t *testing.T) {

		bound, _ := serve(t, "/_piko/actions/stream.Events?limit=50")

		assert.Empty(t, bound.Repo, "a parameter the query never carried must stay zero")
		assert.Equal(t, 50, bound.Limit)
	})

	t.Run("a bind failure still refuses the stream", func(t *testing.T) {
		handler := NewActionHandler(nil, 1<<20, nil, security_dto.RateLimitValues{}, false, nil, nil)
		handler.Register(ActionHandlerEntry{
			Name:        "stream.Events",
			Method:      http.MethodPost,
			HasSSE:      true,
			SSEGetAlias: true,
			Create:      func() any { return &struct{}{} },
			Invoke: func(context.Context, any, map[string]any) (any, error) {
				t.Error("the action ran despite its input failing to bind")

				return nil, nil
			},
			Bind: func(context.Context, any, map[string]any) error {
				return errRejectedInput
			},
		})

		router := chi.NewRouter()
		handler.Mount(router, "/_piko/actions")

		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/actions/stream.Events?repo=prick", nil)
		request.Header.Set("Accept", "text/event-stream")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)

		assert.NotEqual(t, http.StatusOK, recorder.Code,
			"carrying input over the alias must not make its rejection unreportable")
	})
}

func TestGetActionReadsQueryArguments(t *testing.T) {
	var received map[string]any

	handler := NewActionHandler(nil, 1<<20, nil, security_dto.RateLimitValues{}, false, nil, nil)
	handler.Register(ActionHandlerEntry{
		Name:   "resource.Fetch",
		Method: http.MethodGet,
		Create: func() any { return &struct{}{} },
		Invoke: func(_ context.Context, _ any, arguments map[string]any) (any, error) {
			received = arguments

			return nil, nil
		},
	})

	router := chi.NewRouter()
	handler.Mount(router, "/_piko/actions")

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/actions/resource.Fetch?id=42", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, map[string]any{"id": "42"}, received,
		"a GET action has no body, so its arguments must come from the query string")

	postRequest := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/resource.Fetch", nil)
	postRecorder := httptest.NewRecorder()
	router.ServeHTTP(postRecorder, postRequest)

	assert.Equal(t, http.StatusMethodNotAllowed, postRecorder.Code,
		"an action registered for GET must not also answer POST")
}
