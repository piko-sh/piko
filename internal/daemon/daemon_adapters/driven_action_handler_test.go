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
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
	"piko.sh/json"
	"piko.sh/piko/internal/binder"
	"piko.sh/piko/internal/cache/cache_adapters/provider_otter"
	"piko.sh/piko/internal/cache/cache_dto"
	"piko.sh/piko/internal/captcha/captcha_domain"
	"piko.sh/piko/internal/captcha/captcha_dto"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/healthprobe/healthprobe_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/provider/provider_domain"
	"piko.sh/piko/internal/ratelimiter/ratelimiter_dto"
	"piko.sh/piko/internal/safeerror"
	"piko.sh/piko/internal/security/security_domain"
	"piko.sh/piko/internal/security/security_dto"
)

type configurableCSRFService struct {
	validateErr    error
	validateResult bool
}

func (m *configurableCSRFService) Name() string { return "ConfigurableCSRF" }

func (m *configurableCSRFService) Check(_ context.Context, _ healthprobe_dto.CheckType) healthprobe_dto.Status {
	return healthprobe_dto.Status{Name: "ConfigurableCSRF"}
}

func (m *configurableCSRFService) GenerateCSRFPair(
	_ http.ResponseWriter,
	_ *http.Request,
	_ *bytes.Buffer,
) (security_dto.CSRFPair, error) {
	return security_dto.CSRFPair{}, nil
}

func (m *configurableCSRFService) ValidateCSRFPair(
	_ *http.Request,
	_ string,
	_ []byte,
) (bool, error) {
	return m.validateResult, m.validateErr
}

var (
	_ security_domain.CSRFTokenService = (*configurableCSRFService)(nil)
)

func TestNewActionHandler(t *testing.T) {
	t.Run("creates handler with empty registry", func(t *testing.T) {
		handler := NewActionHandler(nil, 10*1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

		require.NotNil(t, handler)
		assert.Empty(t, handler.registry)
		assert.Equal(t, int64(10*1024*1024), handler.maxBodyBytes)
	})

	t.Run("creates handler with custom max body bytes", func(t *testing.T) {
		handler := NewActionHandler(nil, 5*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

		assert.Equal(t, int64(5*1024), handler.maxBodyBytes)
	})
}

func TestActionHandler_Register(t *testing.T) {
	t.Run("adds action to registry", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

		entry := ActionHandlerEntry{
			Name:   "user.create",
			Method: http.MethodPost,
			Create: func() any { return nil },
			Invoke: func(_ context.Context, action any, arguments map[string]any) (any, error) { return nil, nil },
		}

		handler.Register(entry)

		assert.Contains(t, handler.registry, "user.create")
		assert.Equal(t, "user.create", handler.registry["user.create"].Name)
	})

	t.Run("overwrites existing entry with same name", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

		entry1 := ActionHandlerEntry{
			Name:   "test.action",
			Method: http.MethodGet,
		}
		entry2 := ActionHandlerEntry{
			Name:   "test.action",
			Method: http.MethodPost,
		}

		handler.Register(entry1)
		handler.Register(entry2)

		assert.Equal(t, http.MethodPost, handler.registry["test.action"].Method)
	})
}

func TestActionHandler_RegisterAll(t *testing.T) {
	t.Run("registers multiple actions", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

		entries := map[string]ActionHandlerEntry{
			"action.one": {Method: http.MethodGet},
			"action.two": {Method: http.MethodPost},
		}

		handler.RegisterAll(entries)

		assert.Len(t, handler.registry, 2)
		assert.Contains(t, handler.registry, "action.one")
		assert.Contains(t, handler.registry, "action.two")
	})

	t.Run("sets name from map key", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

		entries := map[string]ActionHandlerEntry{
			"correct.name": {Name: "wrong.name", Method: http.MethodGet},
		}

		handler.RegisterAll(entries)

		assert.Equal(t, "correct.name", handler.registry["correct.name"].Name)
	})

	t.Run("handles empty map", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

		handler.RegisterAll(map[string]ActionHandlerEntry{})

		assert.Empty(t, handler.registry)
	})
}

func TestActionHandler_Mount(t *testing.T) {
	t.Run("registers routes for all actions", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		handler.Register(ActionHandlerEntry{
			Name:   "test.action",
			Method: http.MethodPost,
			Create: func() any { return &struct{}{} },
			Invoke: func(_ context.Context, action any, arguments map[string]any) (any, error) {
				return map[string]string{"status": "ok"}, nil
			},
		})

		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/test.action", strings.NewReader("{}"))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.NotEqual(t, http.StatusNotFound, recorder.Code)
	})

	t.Run("registers batch endpoint", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", strings.NewReader(`{"actions":[]}`))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusOK, recorder.Code)
	})
}

func TestActionHandler_ShouldUseSSE(t *testing.T) {
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	testCases := []struct {
		name     string
		accept   string
		hasSSE   bool
		expected bool
	}{
		{
			name:     "returns false when action does not support SSE",
			hasSSE:   false,
			accept:   "text/event-stream",
			expected: false,
		},
		{
			name:     "returns false when accept header is not SSE",
			hasSSE:   true,
			accept:   "application/json",
			expected: false,
		},
		{
			name:     "returns true when action supports SSE and accept is event-stream",
			hasSSE:   true,
			accept:   "text/event-stream",
			expected: true,
		},
		{
			name:     "returns false when accept header is empty",
			hasSSE:   true,
			accept:   "",
			expected: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			entry := ActionHandlerEntry{HasSSE: tc.hasSSE}
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			request.Header.Set("Accept", tc.accept)

			result := handler.shouldUseSSE(request, entry)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestActionHandler_ParseRequestBody(t *testing.T) {
	handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	t.Run("returns empty map for GET request", func(t *testing.T) {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

		arguments, err := handler.parseRequestBody(request)

		require.NoError(t, err)
		assert.Empty(t, arguments)
	})

	t.Run("returns empty map for zero content length", func(t *testing.T) {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		request.ContentLength = 0

		arguments, err := handler.parseRequestBody(request)

		require.NoError(t, err)
		assert.Empty(t, arguments)
	})

	t.Run("parses JSON body", func(t *testing.T) {
		body := `{"name": "test", "count": 42}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")

		arguments, err := handler.parseRequestBody(request)

		require.NoError(t, err)
		assert.Equal(t, "test", arguments["name"])
		assert.Equal(t, float64(42), arguments["count"])
	})

	t.Run("returns error for invalid JSON", func(t *testing.T) {
		body := `{invalid json}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")

		_, err := handler.parseRequestBody(request)

		assert.Error(t, err)
		assert.Contains(t, err.Error(), "decoding request body")
	})

	t.Run("rejects deeply nested JSON", func(t *testing.T) {
		var builder strings.Builder
		depth := defaultMaxJSONBodyDepth + 1
		builder.WriteString(`{"k":`)
		for range depth - 1 {
			builder.WriteString(`{"k":`)
		}
		builder.WriteString(`null`)
		for range depth {
			builder.WriteByte('}')
		}
		body := builder.String()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.ContentLength = int64(len(body))

		_, err := handler.parseRequestBody(request)

		require.Error(t, err)
		assert.ErrorIs(t, err, errJSONDepthExceeded)
	})
}

func TestValidateJSONStructuralDepth(t *testing.T) {
	t.Parallel()

	t.Run("accepts payload at limit", func(t *testing.T) {
		t.Parallel()

		var builder strings.Builder
		for range 5 {
			builder.WriteString(`{"k":`)
		}
		builder.WriteString(`null`)
		for range 5 {
			builder.WriteByte('}')
		}
		assert.NoError(t, validateJSONStructuralDepth([]byte(builder.String()), 5))
	})

	t.Run("rejects payload over limit", func(t *testing.T) {
		t.Parallel()

		var builder strings.Builder
		for range 6 {
			builder.WriteString(`{"k":`)
		}
		builder.WriteString(`null`)
		for range 6 {
			builder.WriteByte('}')
		}
		err := validateJSONStructuralDepth([]byte(builder.String()), 5)
		require.Error(t, err)
		assert.ErrorIs(t, err, errJSONDepthExceeded)
	})

	t.Run("ignores braces inside string literals", func(t *testing.T) {
		t.Parallel()

		body := `{"escape":"a\"{{{{{{","real":[1,2,3]}`
		assert.NoError(t, validateJSONStructuralDepth([]byte(body), 4))
	})
}

func TestActionHandler_ParseMultipartBody(t *testing.T) {
	handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	t.Run("parses form values", func(t *testing.T) {
		body := &bytes.Buffer{}
		writer := multipart.NewWriter(body)
		_ = writer.WriteField("name", "test-value")
		_ = writer.WriteField("email", "test@example.com")
		_ = writer.Close()

		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", body)
		request.Header.Set("Content-Type", writer.FormDataContentType())

		arguments, err := handler.parseMultipartBody(request)

		require.NoError(t, err)
		assert.Equal(t, "test-value", arguments["name"])
		assert.Equal(t, "test@example.com", arguments["email"])
	})

	t.Run("handles multiple values for same field", func(t *testing.T) {
		body := &bytes.Buffer{}
		writer := multipart.NewWriter(body)
		_ = writer.WriteField("tags", "tag1")
		_ = writer.WriteField("tags", "tag2")
		_ = writer.WriteField("tags", "tag3")
		_ = writer.Close()

		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", body)
		request.Header.Set("Content-Type", writer.FormDataContentType())

		arguments, err := handler.parseMultipartBody(request)

		require.NoError(t, err)
		tags, ok := arguments["tags"].([]string)
		require.True(t, ok)
		assert.Equal(t, []string{"tag1", "tag2", "tag3"}, tags)
	})

	t.Run("parses file uploads", func(t *testing.T) {
		body := &bytes.Buffer{}
		writer := multipart.NewWriter(body)
		fileWriter, _ := writer.CreateFormFile("document", "test.txt")
		_, _ = fileWriter.Write([]byte("file content"))
		_ = writer.Close()

		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", body)
		request.Header.Set("Content-Type", writer.FormDataContentType())

		arguments, err := handler.parseMultipartBody(request)

		require.NoError(t, err)
		assert.Contains(t, arguments, "document")
	})
}

func TestActionHandler_ParseRawBody(t *testing.T) {
	handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	t.Run("reads entire body as raw bytes", func(t *testing.T) {
		content := "raw binary content here"
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(content))
		request.Header.Set("Content-Type", "application/octet-stream")

		arguments := make(map[string]any)
		err := handler.parseRawBody(request, arguments)

		require.NoError(t, err)
		assert.Contains(t, arguments, "_rawBody")

		rawBody, ok := arguments["_rawBody"].(daemon_dto.RawBody)
		require.True(t, ok)
		assert.Equal(t, "application/octet-stream", rawBody.ContentType)
		assert.Equal(t, []byte(content), rawBody.Bytes())
	})
}

func TestActionHandler_BuildFullResponse(t *testing.T) {
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	t.Run("returns raw result when no helpers", func(t *testing.T) {
		result := map[string]string{"key": "value"}

		response := handler.buildFullResponse(&struct{}{}, result)

		assert.Equal(t, result, response)
	})

	t.Run("wraps result with helpers when present", func(t *testing.T) {
		result := map[string]string{"key": "value"}
		action := &mockActionWithResponse{
			response: daemon_dto.NewResponseWriter(),
		}
		action.response.AddHelper("updateCounter", map[string]any{"value": 1})

		response := handler.buildFullResponse(action, result)

		fullResp, ok := response.(daemon_dto.ActionFullResponse)
		require.True(t, ok)
		assert.Equal(t, result, fullResp.Data)
		assert.Len(t, fullResp.Helpers, 1)
	})
}

func TestActionHandler_BuildBatchErrorResult(t *testing.T) {
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	t.Run("builds result from ActionError", func(t *testing.T) {
		err := &daemon_dto.ValidationError{
			Fields: map[string]string{"name": "required"},
		}

		result := handler.buildBatchErrorResult(t.Context(), "test.action", err, false)

		assert.Equal(t, "test.action", result.Name)
		assert.Equal(t, http.StatusUnprocessableEntity, result.Status)
		assert.Equal(t, "VALIDATION_FAILED", result.Code)
		assert.Contains(t, result.Error, "validation failed")
	})

	t.Run("builds generic error for non-ActionError", func(t *testing.T) {
		err := errors.New("something went wrong")

		result := handler.buildBatchErrorResult(t.Context(), "test.action", err, false)

		assert.Equal(t, "test.action", result.Name)
		assert.Equal(t, http.StatusInternalServerError, result.Status)
		assert.Equal(t, "INTERNAL_ERROR", result.Code)
		assert.Equal(t, "An internal error occurred", result.Error)
	})
}

func TestActionHandler_WriteJSON(t *testing.T) {
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	t.Run("writes JSON with correct content type", func(t *testing.T) {
		recorder := httptest.NewRecorder()

		handler.writeJSON(recorder, http.StatusOK, map[string]string{"status": "ok"})

		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
		assert.Contains(t, recorder.Body.String(), `"status":"ok"`)
	})

	t.Run("handles nil data", func(t *testing.T) {
		recorder := httptest.NewRecorder()

		handler.writeJSON(recorder, http.StatusNoContent, nil)

		assert.Equal(t, http.StatusNoContent, recorder.Code)
		assert.Empty(t, recorder.Body.String())
	})

	t.Run("writes custom status code", func(t *testing.T) {
		recorder := httptest.NewRecorder()

		handler.writeJSON(recorder, http.StatusCreated, map[string]int{"id": 123})

		assert.Equal(t, http.StatusCreated, recorder.Code)
	})
}

func TestActionHandler_WriteError(t *testing.T) {
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	t.Run("development mode exposes raw error details", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		err := errors.New("database connection failed")

		handler.writeError(recorder, http.StatusInternalServerError, "Internal Server Error", err, true)

		assert.Equal(t, http.StatusInternalServerError, recorder.Code)
		assert.Contains(t, recorder.Body.String(), "Internal Server Error")
		assert.Contains(t, recorder.Body.String(), "database connection failed")
	})

	t.Run("production mode hides raw error details for plain errors", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		err := errors.New("database connection failed")

		handler.writeError(recorder, http.StatusInternalServerError, "Internal Server Error", err, false)

		assert.Equal(t, http.StatusInternalServerError, recorder.Code)
		assert.Contains(t, recorder.Body.String(), "Internal Server Error")
		assert.NotContains(t, recorder.Body.String(), "database connection failed")
		assert.Contains(t, recorder.Body.String(), "An internal error occurred")
	})

	t.Run("production mode surfaces SafeMessage when error implements safeerror.Error", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		err := safeerror.NewError("user-friendly hint", errors.New("internal connection bounced"))

		handler.writeError(recorder, http.StatusInternalServerError, "Internal Server Error", err, false)

		body := recorder.Body.String()
		assert.Equal(t, http.StatusInternalServerError, recorder.Code)
		assert.Contains(t, body, "user-friendly hint")
		assert.NotContains(t, body, "internal connection bounced")
	})
}

func TestActionHandler_MountGETAliasIsOptIn(t *testing.T) {
	mountStreamAction := func(t *testing.T, alias bool) *chi.Mux {
		t.Helper()

		handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		handler.Register(ActionHandlerEntry{
			Name:        "stream.Events",
			Method:      "POST",
			HasSSE:      true,
			SSEGetAlias: alias,
			Create:      func() any { return &struct{}{} },
			Invoke:      func(_ context.Context, _ any, _ map[string]any) (any, error) { return nil, nil },
		})

		router := chi.NewRouter()
		handler.Mount(router, "/_piko/actions")

		return router
	}

	t.Run("a streaming action gets no GET route by default", func(t *testing.T) {
		router := mountStreamAction(t, false)

		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/actions/stream.Events", nil)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusMethodNotAllowed, recorder.Code,
			"a mutating action must not answer GET unless it opted in")
	})

	t.Run("opting in registers the GET route", func(t *testing.T) {
		router := mountStreamAction(t, true)

		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/actions/stream.Events", nil)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)

		assert.NotEqual(t, http.StatusMethodNotAllowed, recorder.Code)
	})

	t.Run("the declared method still answers either way", func(t *testing.T) {
		router := mountStreamAction(t, false)

		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/stream.Events", nil)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)

		assert.NotEqual(t, http.StatusMethodNotAllowed, recorder.Code)
	})
}

func TestIsSSEGetAliasRequest(t *testing.T) {
	streamEntry := ActionHandlerEntry{Method: http.MethodPost, HasSSE: true, SSEGetAlias: true}

	testCases := []struct {
		name     string
		method   string
		accept   string
		entry    ActionHandlerEntry
		expected bool
	}{
		{
			name:     "GET asking for a stream over an opted-in alias",
			entry:    streamEntry,
			method:   http.MethodGet,
			accept:   "text/event-stream",
			expected: true,
		},
		{
			name:     "a ranked Accept still selects the stream",
			entry:    streamEntry,
			method:   http.MethodGet,
			accept:   "text/event-stream, */*;q=0.1",
			expected: true,
		},
		{
			name:     "a GET that does not ask for a stream is not exempt",
			entry:    streamEntry,
			method:   http.MethodGet,
			accept:   "*/*",
			expected: false,
		},
		{
			name:     "a GET with no Accept header is not exempt",
			entry:    streamEntry,
			method:   http.MethodGet,
			accept:   "",
			expected: false,
		},
		{
			name:     "a browser navigation is not exempt",
			entry:    streamEntry,
			method:   http.MethodGet,
			accept:   "text/html,application/xhtml+xml",
			expected: false,
		},
		{
			name:     "the declared method is never the alias",
			entry:    streamEntry,
			method:   http.MethodPost,
			accept:   "text/event-stream",
			expected: false,
		},
		{
			name:     "GET without the opt-in",
			entry:    ActionHandlerEntry{Method: http.MethodPost, HasSSE: true},
			method:   http.MethodGet,
			accept:   "text/event-stream",
			expected: false,
		},
		{
			name:     "GET on a non-streaming action",
			entry:    ActionHandlerEntry{Method: http.MethodPost, SSEGetAlias: true},
			method:   http.MethodGet,
			accept:   "text/event-stream",
			expected: false,
		},
		{
			name:     "an action already declared as GET still gets the exemption it opted into",
			entry:    ActionHandlerEntry{Method: http.MethodGet, HasSSE: true, SSEGetAlias: true},
			method:   http.MethodGet,
			accept:   "text/event-stream",
			expected: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequestWithContext(t.Context(), testCase.method, "/_piko/actions/stream.Events", nil)
			if testCase.accept != "" {
				request.Header.Set("Accept", testCase.accept)
			}

			assert.Equal(t, testCase.expected, isSSEGetAliasRequest(request, testCase.entry))
		})
	}
}

func TestSSEGetAliasDoesNotExemptAPlainGetFromCSRF(t *testing.T) {
	validated := false

	handler := NewActionHandler(
		&security_domain.MockCSRFTokenService{
			ValidateCSRFPairFunc: func(*http.Request, string, []byte) (bool, error) {
				validated = true

				return false, nil
			},
		},
		1<<20, nil, security_dto.RateLimitValues{}, true, nil, nil,
	)

	invoked := false
	handler.Register(ActionHandlerEntry{
		Name:        "stream.Events",
		Method:      http.MethodPost,
		HasSSE:      true,
		SSEGetAlias: true,
		Create:      func() any { return &struct{}{} },
		Invoke: func(context.Context, any, map[string]any) (any, error) {
			invoked = true

			return nil, nil
		},
		Bind: func(context.Context, any, map[string]any) error { return nil },
	})

	router := chi.NewRouter()
	handler.Mount(router, "/_piko/actions")

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/actions/stream.Events", nil)
	request.Header.Set("Accept", "*/*")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	request.Header.Set("X-CSRF-Action-Token", "forged")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	assert.True(t, validated, "a plain GET must still reach CSRF validation")
	assert.False(t, invoked, "the action must not run when CSRF validation fails")
	assert.Equal(t, http.StatusForbidden, recorder.Code)
}

func TestActionHandler_HandleBatch(t *testing.T) {
	t.Run("returns empty results for empty batch", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		body := `{"actions":[]}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Contains(t, recorder.Body.String(), `"success":true`)
		assert.Contains(t, recorder.Body.String(), `"results":[]`)
	})

	t.Run("executes multiple actions", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		handler.Register(ActionHandlerEntry{
			Name:   "test.add",
			Method: http.MethodPost,
			Create: func() any { return &struct{}{} },
			Invoke: func(_ context.Context, action any, arguments map[string]any) (any, error) {
				return map[string]int{"sum": 42}, nil
			},
		})

		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		body := `{"actions":[{"name":"test.add","args":{"a":1,"b":2}}]}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Contains(t, recorder.Body.String(), `"success":true`)
	})

	t.Run("reports not found for unknown action", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		body := `{"actions":[{"name":"unknown.action"}]}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Contains(t, recorder.Body.String(), `"success":false`)
		assert.Contains(t, recorder.Body.String(), "NOT_FOUND")
	})

	t.Run("returns error for invalid JSON", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		body := `{invalid}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusBadRequest, recorder.Code)
	})

	t.Run("rejects unknown fields in batch request", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		body := `{"actions":[],"unexpected":true}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusBadRequest, recorder.Code)
	})

	t.Run("rejects deeply nested batch payload", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		var builder strings.Builder
		builder.WriteString(`{"actions":[{"name":"x","args":`)
		depth := defaultMaxJSONBodyDepth + 2
		for range depth {
			builder.WriteString(`{"k":`)
		}
		builder.WriteString(`null`)
		for range depth {
			builder.WriteByte('}')
		}
		builder.WriteString(`}]}`)

		body := builder.String()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusBadRequest, recorder.Code)
	})
}

func TestActionHandler_HandleActionError(t *testing.T) {
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	t.Run("writes ValidationError with field errors", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
		err := &daemon_dto.ValidationError{
			Fields: map[string]string{
				"email": "must be a valid email",
				"name":  "is required",
			},
		}

		handler.handleActionError(recorder, request, &struct{}{}, err)

		assert.Equal(t, http.StatusUnprocessableEntity, recorder.Code)
		body := recorder.Body.String()
		assert.Contains(t, body, "VALIDATION_FAILED")
		assert.Contains(t, body, "must be a valid email")
	})

	t.Run("writes generic error for non-ActionError", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
		err := errors.New("unexpected error")

		handler.handleActionError(recorder, request, &struct{}{}, err)

		assert.Equal(t, http.StatusInternalServerError, recorder.Code)
		body := recorder.Body.String()
		assert.Contains(t, body, "INTERNAL_ERROR")
		assert.Contains(t, body, "An internal error occurred")
	})

	t.Run("includes helpers in error response when present", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
		action := &mockActionWithResponse{
			response: daemon_dto.NewResponseWriter(),
		}
		action.response.AddHelper("showError", map[string]string{"message": "error"})

		err := errors.New("some error")
		handler.handleActionError(recorder, request, action, err)

		body := recorder.Body.String()
		assert.Contains(t, body, "_helpers")
		assert.Contains(t, body, "showError")
	})
}

func TestActionHandler_CreateHandler(t *testing.T) {
	t.Run("returns handler that processes requests", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		entry := ActionHandlerEntry{
			Name:   "test.action",
			Method: http.MethodPost,
			Create: func() any { return &struct{}{} },
			Invoke: func(_ context.Context, action any, arguments map[string]any) (any, error) {
				return map[string]string{"result": "success"}, nil
			},
		}

		httpHandler := handler.createHandler(entry)

		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()

		httpHandler.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Contains(t, recorder.Body.String(), "success")
	})
}

type mockActionWithResponse struct {
	response *daemon_dto.ResponseWriter
	ctx      context.Context
	request  *daemon_dto.RequestMetadata
}

func (m *mockActionWithResponse) Response() *daemon_dto.ResponseWriter {
	return m.response
}

func (m *mockActionWithResponse) SetContext(ctx context.Context) {
	m.ctx = ctx
}

func (m *mockActionWithResponse) SetRequest(request *daemon_dto.RequestMetadata) {
	m.request = request
}

func (m *mockActionWithResponse) SetResponse(response *daemon_dto.ResponseWriter) {
	m.response = response
}

func TestActionHandler_ValidateCSRF(t *testing.T) {
	t.Run("skips validation when csrfService is nil", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		arguments := map[string]any{
			"_csrf_ephemeral_token": "some-token",
			"name":                  "test",
		}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		request.Header.Set("X-CSRF-Action-Token", "action-token")

		err := handler.validateCSRF(request, arguments)

		assert.NoError(t, err)

		assert.NotContains(t, arguments, "_csrf_ephemeral_token")
		assert.Contains(t, arguments, "name")
	})

	t.Run("skips validation when both tokens are empty", func(t *testing.T) {
		csrf := &configurableCSRFService{validateResult: true}
		handler := NewActionHandler(csrf, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		arguments := map[string]any{"name": "test"}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

		err := handler.validateCSRF(request, arguments)

		assert.NoError(t, err)
	})

	t.Run("validates when tokens are present and valid", func(t *testing.T) {
		csrf := &configurableCSRFService{validateResult: true}
		handler := NewActionHandler(csrf, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		arguments := map[string]any{
			"_csrf_ephemeral_token": "ephemeral-123",
			"data":                  "value",
		}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		request.Header.Set("X-CSRF-Action-Token", "action-token-456")

		err := handler.validateCSRF(request, arguments)

		assert.NoError(t, err)
		assert.NotContains(t, arguments, "_csrf_ephemeral_token")
	})

	t.Run("returns error when validation fails with csrf_expired", func(t *testing.T) {
		csrf := &configurableCSRFService{
			validateResult: false,
			validateErr:    &security_domain.CSRFValidationError{Code: "csrf_expired", Message: "token expired"},
		}
		handler := NewActionHandler(csrf, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		arguments := map[string]any{"_csrf_ephemeral_token": "ephemeral"}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		request.Header.Set("X-CSRF-Action-Token", "action-token")

		err := handler.validateCSRF(request, arguments)

		require.Error(t, err)
		csrfErr, ok := errors.AsType[*security_domain.CSRFValidationError](err)
		require.True(t, ok)
		assert.Equal(t, "csrf_expired", csrfErr.Code)
	})

	t.Run("returns error when validation fails with csrf_invalid", func(t *testing.T) {
		csrf := &configurableCSRFService{
			validateResult: false,
			validateErr:    &security_domain.CSRFValidationError{Code: "csrf_invalid", Message: "bad token"},
		}
		handler := NewActionHandler(csrf, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		arguments := map[string]any{"_csrf_ephemeral_token": "ephemeral"}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		request.Header.Set("X-CSRF-Action-Token", "action-token")

		err := handler.validateCSRF(request, arguments)

		require.Error(t, err)
		csrfErr, ok := errors.AsType[*security_domain.CSRFValidationError](err)
		require.True(t, ok)
		assert.Equal(t, "csrf_invalid", csrfErr.Code)
	})

	t.Run("reads ephemeral token from query param for GET requests", func(t *testing.T) {
		csrf := &configurableCSRFService{validateResult: true}
		handler := NewActionHandler(csrf, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		arguments := map[string]any{}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/?_csrf_ephemeral_token=from-query", nil)
		request.Header.Set("X-CSRF-Action-Token", "action-token")

		err := handler.validateCSRF(request, arguments)

		assert.NoError(t, err)
	})

	t.Run("strips ephemeral token from arguments even when validation fails", func(t *testing.T) {
		csrf := &configurableCSRFService{
			validateResult: false,
			validateErr:    &security_domain.CSRFValidationError{Code: "csrf_invalid", Message: "bad"},
		}
		handler := NewActionHandler(csrf, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		arguments := map[string]any{
			"_csrf_ephemeral_token": "ephemeral",
			"name":                  "test",
		}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		request.Header.Set("X-CSRF-Action-Token", "action-token")

		_ = handler.validateCSRF(request, arguments)

		assert.NotContains(t, arguments, "_csrf_ephemeral_token")
		assert.Contains(t, arguments, "name")
	})

	t.Run("returns error when only action token present but no ephemeral", func(t *testing.T) {
		csrf := &configurableCSRFService{
			validateResult: false,
			validateErr:    &security_domain.CSRFValidationError{Code: "csrf_invalid", Message: "empty"},
		}
		handler := NewActionHandler(csrf, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		arguments := map[string]any{}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		request.Header.Set("X-CSRF-Action-Token", "action-token")

		err := handler.validateCSRF(request, arguments)

		require.Error(t, err)
	})
}

func TestActionHandler_SecFetchSiteEnforcement(t *testing.T) {
	t.Run("rejects browser request when enforcement enabled and tokens empty", func(t *testing.T) {
		csrf := &configurableCSRFService{validateResult: true}
		handler := NewActionHandler(csrf, 1024, nil, security_dto.RateLimitValues{}, true, nil, nil)
		arguments := map[string]any{}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		request.Header.Set("Sec-Fetch-Site", "same-origin")

		err := handler.validateCSRF(request, arguments)

		require.Error(t, err)
		csrfErr, ok := errors.AsType[*security_domain.CSRFValidationError](err)
		require.True(t, ok)
		assert.Equal(t, security_domain.CSRFErrorCodeMissing, csrfErr.Code)
	})

	t.Run("allows server-to-server request when enforcement enabled and tokens empty", func(t *testing.T) {
		csrf := &configurableCSRFService{validateResult: true}
		handler := NewActionHandler(csrf, 1024, nil, security_dto.RateLimitValues{}, true, nil, nil)
		arguments := map[string]any{}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

		err := handler.validateCSRF(request, arguments)

		assert.NoError(t, err)
	})

	t.Run("allows browser request when enforcement enabled and tokens provided", func(t *testing.T) {
		csrf := &configurableCSRFService{validateResult: true}
		handler := NewActionHandler(csrf, 1024, nil, security_dto.RateLimitValues{}, true, nil, nil)
		arguments := map[string]any{"_csrf_ephemeral_token": "ephemeral-123"}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		request.Header.Set("Sec-Fetch-Site", "same-origin")
		request.Header.Set("X-CSRF-Action-Token", "action-token-456")

		err := handler.validateCSRF(request, arguments)

		assert.NoError(t, err)
	})

	t.Run("allows browser request without tokens when enforcement disabled", func(t *testing.T) {
		csrf := &configurableCSRFService{validateResult: true}
		handler := NewActionHandler(csrf, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		arguments := map[string]any{}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		request.Header.Set("Sec-Fetch-Site", "cross-site")

		err := handler.validateCSRF(request, arguments)

		assert.NoError(t, err)
	})
}

func TestActionHandler_WriteCSRFError(t *testing.T) {
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	t.Run("writes csrf_expired error response", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		csrfErr := &security_domain.CSRFValidationError{Code: "csrf_expired", Message: "CSRF token has expired"}

		handler.writeCSRFError(recorder, csrfErr)

		assert.Equal(t, http.StatusForbidden, recorder.Code)
		body := recorder.Body.String()
		assert.Contains(t, body, "csrf_expired")
		assert.Contains(t, body, "CSRF token has expired")
	})

	t.Run("writes csrf_invalid error response", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		csrfErr := &security_domain.CSRFValidationError{Code: "csrf_invalid", Message: "CSRF token is invalid"}

		handler.writeCSRFError(recorder, csrfErr)

		assert.Equal(t, http.StatusForbidden, recorder.Code)
		body := recorder.Body.String()
		assert.Contains(t, body, "csrf_invalid")
	})

	t.Run("writes generic error for non-CSRFValidationError", func(t *testing.T) {
		recorder := httptest.NewRecorder()

		handler.writeCSRFError(recorder, errors.New("something else"))

		assert.Equal(t, http.StatusForbidden, recorder.Code)
		body := recorder.Body.String()
		assert.Contains(t, body, "csrf_invalid")
		assert.Contains(t, body, "CSRF validation failed")
	})
}

func TestActionHandler_HandleHTTP_CSRF(t *testing.T) {
	t.Run("action proceeds when CSRF validation passes", func(t *testing.T) {
		csrf := &configurableCSRFService{validateResult: true}
		handler := NewActionHandler(csrf, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		handler.Register(ActionHandlerEntry{
			Name:   "test.action",
			Method: http.MethodPost,
			Create: func() any { return &struct{}{} },
			Invoke: func(_ context.Context, action any, arguments map[string]any) (any, error) {
				return map[string]string{"ok": "true"}, nil
			},
		})

		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		body := `{"name":"test","_csrf_ephemeral_token":"eph-123"}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/test.action", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-CSRF-Action-Token", "act-456")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Contains(t, recorder.Body.String(), "true")
	})

	t.Run("returns 403 when CSRF validation fails", func(t *testing.T) {
		csrf := &configurableCSRFService{
			validateResult: false,
			validateErr:    &security_domain.CSRFValidationError{Code: "csrf_expired", Message: "expired"},
		}
		handler := NewActionHandler(csrf, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		handler.Register(ActionHandlerEntry{
			Name:   "test.action",
			Method: http.MethodPost,
			Create: func() any { return &struct{}{} },
			Invoke: func(_ context.Context, action any, arguments map[string]any) (any, error) {
				require.FailNow(t, "Invoke should not be called when CSRF fails")
				return nil, nil
			},
		})

		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		body := `{"_csrf_ephemeral_token":"bad-token"}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/test.action", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-CSRF-Action-Token", "bad-action")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusForbidden, recorder.Code)
		assert.Contains(t, recorder.Body.String(), "csrf_expired")
	})

	t.Run("strips ephemeral token from arguments before invoking action", func(t *testing.T) {
		csrf := &configurableCSRFService{validateResult: true}
		handler := NewActionHandler(csrf, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

		var capturedArgs map[string]any
		handler.Register(ActionHandlerEntry{
			Name:   "test.action",
			Method: http.MethodPost,
			Create: func() any { return &struct{}{} },
			Invoke: func(_ context.Context, action any, arguments map[string]any) (any, error) {
				capturedArgs = arguments
				return map[string]string{"ok": "true"}, nil
			},
		})

		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		body := `{"name":"test","_csrf_ephemeral_token":"eph-token"}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/test.action", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-CSRF-Action-Token", "act-token")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.NotContains(t, capturedArgs, "_csrf_ephemeral_token")
		assert.Equal(t, "test", capturedArgs["name"])
	})

	t.Run("existing tests still pass with nil csrfService", func(t *testing.T) {
		handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		handler.Register(ActionHandlerEntry{
			Name:   "test.action",
			Method: http.MethodPost,
			Create: func() any { return &struct{}{} },
			Invoke: func(_ context.Context, action any, arguments map[string]any) (any, error) {
				return map[string]string{"result": "ok"}, nil
			},
		})

		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		body := `{"data":"value"}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/test.action", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusOK, recorder.Code)
	})
}

func TestActionHandler_HandleBatch_CSRF(t *testing.T) {
	t.Run("batch proceeds when CSRF validation passes", func(t *testing.T) {
		csrf := &configurableCSRFService{validateResult: true}
		handler := NewActionHandler(csrf, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
		handler.Register(ActionHandlerEntry{
			Name:   "test.action",
			Method: http.MethodPost,
			Create: func() any { return &struct{}{} },
			Invoke: func(_ context.Context, action any, arguments map[string]any) (any, error) {
				return map[string]string{"ok": "true"}, nil
			},
		})

		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		body := `{"actions":[{"name":"test.action","args":{"a":1}}],"_csrf_ephemeral_token":"eph-123"}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-CSRF-Action-Token", "act-456")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Contains(t, recorder.Body.String(), `"success":true`)
	})

	t.Run("batch returns 403 when CSRF validation fails", func(t *testing.T) {
		csrf := &configurableCSRFService{
			validateResult: false,
			validateErr:    &security_domain.CSRFValidationError{Code: "csrf_invalid", Message: "invalid"},
		}
		handler := NewActionHandler(csrf, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

		r := chi.NewRouter()
		handler.Mount(r, "/_piko/actions")

		body := `{"actions":[{"name":"test.action"}],"_csrf_ephemeral_token":"bad"}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-CSRF-Action-Token", "bad-action")
		recorder := httptest.NewRecorder()

		r.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusForbidden, recorder.Code)
		assert.Contains(t, recorder.Body.String(), "csrf_invalid")
	})
}

func TestBuildCacheKey_BasicKey(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
	arguments := map[string]any{"name": "test"}
	cc := &daemon_domain.CacheConfig{TTL: time.Minute}

	key := handler.buildCacheKey(request, nil, arguments, ActionHandlerEntry{Name: "user.get"}, cc)

	assert.Contains(t, key, "user.get:")
	assert.Contains(t, key, `"name":"test"`)
}

func TestBuildCacheKey_EmptyArgs(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
	arguments := map[string]any{}
	cc := &daemon_domain.CacheConfig{TTL: time.Minute}

	key := handler.buildCacheKey(request, nil, arguments, ActionHandlerEntry{Name: "user.get"}, cc)

	assert.Contains(t, key, "user.get:{}")
}

func TestBuildCacheKey_WithVaryHeaders(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
	request.Header.Set("Accept-Language", "en-US")
	request.Header.Set("Accept", "application/json")

	arguments := map[string]any{}
	cc := &daemon_domain.CacheConfig{
		TTL:         time.Minute,
		VaryHeaders: []string{"Accept-Language", "Accept"},
	}

	key := handler.buildCacheKey(request, nil, arguments, ActionHandlerEntry{Name: "user.get"}, cc)

	assert.Contains(t, key, "Accept-Language=en-US")
	assert.Contains(t, key, "Accept=application/json")
}

func TestBuildCacheKey_VaryHeader_EmptyValue(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)

	arguments := map[string]any{}
	cc := &daemon_domain.CacheConfig{
		TTL:         time.Minute,
		VaryHeaders: []string{"X-Custom-Header"},
	}

	key := handler.buildCacheKey(request, nil, arguments, ActionHandlerEntry{Name: "user.get"}, cc)

	assert.Contains(t, key, "X-Custom-Header=")
}

func TestBuildCacheKey_DifferentActions_DifferentKeys(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
	arguments := map[string]any{"id": 1}
	cc := &daemon_domain.CacheConfig{TTL: time.Minute}

	key1 := handler.buildCacheKey(request, nil, arguments, ActionHandlerEntry{Name: "user.get"}, cc)
	key2 := handler.buildCacheKey(request, nil, arguments, ActionHandlerEntry{Name: "post.get"}, cc)

	assert.NotEqual(t, key1, key2)
}

func TestBuildCacheKey_DifferentArgs_DifferentKeys(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
	cc := &daemon_domain.CacheConfig{TTL: time.Minute}

	key1 := handler.buildCacheKey(request, nil, map[string]any{"id": 1}, ActionHandlerEntry{Name: "user.get"}, cc)
	key2 := handler.buildCacheKey(request, nil, map[string]any{"id": 2}, ActionHandlerEntry{Name: "user.get"}, cc)

	assert.NotEqual(t, key1, key2)
}

func TestRecordSlowAction_ZeroThreshold_NoWarning(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	handler.recordSlowAction(context.Background(), "test.action", time.Now().Add(-time.Hour), 0)
}

func TestRecordSlowAction_NegativeThreshold_NoWarning(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	handler.recordSlowAction(context.Background(), "test.action", time.Now().Add(-time.Hour), -time.Second)
}

func TestRecordSlowAction_UnderThreshold_NoWarning(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	handler.recordSlowAction(context.Background(), "test.action", time.Now(), 5*time.Second)
}

func TestRecordSlowAction_OverThreshold_Warning(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	handler.recordSlowAction(context.Background(), "test.action", time.Now().Add(-10*time.Second), time.Millisecond)
}

func TestCheckRateLimit_NilMiddleware_ReturnsTrue(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	result := handler.checkRateLimit(context.Background(), recorder, request, struct{}{}, ActionHandlerEntry{Name: "test"})

	assert.True(t, result)
}

func TestCheckRateLimit_ActionNotRateLimitable_ReturnsTrue(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, &security_domain.MockRateLimitService{
		CheckLimitFunc: func(_ context.Context, _ string, _ int, _ time.Duration) (ratelimiter_dto.Result, error) {
			return ratelimiter_dto.Result{Allowed: true}, nil
		},
	}, security_dto.RateLimitValues{Enabled: true}, false, nil, nil)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	result := handler.checkRateLimit(context.Background(), recorder, request, struct{}{}, ActionHandlerEntry{Name: "test"})

	assert.True(t, result)
}

func TestCheckRateLimit_NilRateLimit_ReturnsTrue(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, &security_domain.MockRateLimitService{
		CheckLimitFunc: func(_ context.Context, _ string, _ int, _ time.Duration) (ratelimiter_dto.Result, error) {
			return ratelimiter_dto.Result{Allowed: true}, nil
		},
	}, security_dto.RateLimitValues{Enabled: true}, false, nil, nil)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	action := &mockRateLimitableAction{}

	result := handler.checkRateLimit(context.Background(), recorder, request, action, ActionHandlerEntry{Name: "test"})

	assert.True(t, result)
}

type mockRateLimitableAction struct {
	rateLimit *daemon_domain.RateLimit
}

func (m *mockRateLimitableAction) RateLimit() *daemon_domain.RateLimit {
	return m.rateLimit
}

type mockMetadataInjector struct {
	reqMeta  *daemon_dto.RequestMetadata
	response *daemon_dto.ResponseWriter
}

func (m *mockMetadataInjector) SetRequest(request *daemon_dto.RequestMetadata) {
	m.reqMeta = request
}

func (m *mockMetadataInjector) SetResponse(response *daemon_dto.ResponseWriter) {
	m.response = response
}

func TestInjectMetadata_SetsRequestMetadata(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	action := &mockMetadataInjector{}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/test/path?q=1", nil)
	request.Header.Set("X-Custom", "value")

	handler.injectMetadata(request, action)

	require.NotNil(t, action.reqMeta)
	assert.Equal(t, http.MethodPost, action.reqMeta.Method)
	assert.Equal(t, "/test/path", action.reqMeta.Path)
	assert.Equal(t, "value", action.reqMeta.Headers.Get("X-Custom"))
	assert.Equal(t, "1", action.reqMeta.QueryParams.Get("q"))
}

func TestInjectMetadata_SetsResponseWriter(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	action := &mockMetadataInjector{}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	handler.injectMetadata(request, action)

	assert.NotNil(t, action.response)
}

func TestInjectMetadata_NonInjectable_NoOp(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	action := struct{}{}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	assert.NotPanics(t, func() {
		handler.injectMetadata(request, action)
	})
}

type mockResponseGetterAction struct {
	response *daemon_dto.ResponseWriter
}

func (m *mockResponseGetterAction) Response() *daemon_dto.ResponseWriter {
	return m.response
}

func TestApplyResponseMetadata_SetsCookies(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	recorder := httptest.NewRecorder()

	response := daemon_dto.NewResponseWriter()
	response.SetCookie(&http.Cookie{Name: "session", Value: "abc123"})

	action := &mockResponseGetterAction{response: response}
	handler.applyResponseMetadata(recorder, action)

	cookies := recorder.Result().Cookies()
	require.Len(t, cookies, 1)
	assert.Equal(t, "session", cookies[0].Name)
	assert.Equal(t, "abc123", cookies[0].Value)
}

func TestApplyResponseMetadata_SetsHeaders(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	recorder := httptest.NewRecorder()

	response := daemon_dto.NewResponseWriter()
	response.AddHeader("X-Custom", "value1")

	action := &mockResponseGetterAction{response: response}
	handler.applyResponseMetadata(recorder, action)

	assert.Equal(t, "value1", recorder.Header().Get("X-Custom"))
}

func TestApplyResponseMetadata_NilResponse_NoOp(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	recorder := httptest.NewRecorder()

	action := &mockResponseGetterAction{}
	handler.applyResponseMetadata(recorder, action)

	assert.Empty(t, recorder.Result().Cookies())
}

func TestApplyResponseMetadata_NonResponseGetter_NoOp(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	recorder := httptest.NewRecorder()

	action := struct{}{}
	assert.NotPanics(t, func() {
		handler.applyResponseMetadata(recorder, action)
	})
}

func TestExecuteBatchActions_AllSuccess(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	handler.Register(ActionHandlerEntry{
		Name:   "test.action",
		Method: http.MethodPost,
		Create: func() any { return struct{}{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) {
			return map[string]string{"ok": "true"}, nil
		},
	})

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	actions := []daemon_dto.BatchActionItem{
		{Name: "test.action", Args: map[string]any{}},
	}

	results, allSuccess := handler.executeBatchActions(context.Background(), httptest.NewRecorder(), request, actions, false)

	assert.True(t, allSuccess)
	require.Len(t, results, 1)
	assert.Equal(t, http.StatusOK, results[0].Status)
	assert.Equal(t, "test.action", results[0].Name)
}

func TestExecuteBatchActions_UnknownAction_NotFound(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	actions := []daemon_dto.BatchActionItem{
		{Name: "nonexistent.action"},
	}

	results, allSuccess := handler.executeBatchActions(context.Background(), httptest.NewRecorder(), request, actions, false)

	assert.False(t, allSuccess)
	require.Len(t, results, 1)
	assert.Equal(t, http.StatusNotFound, results[0].Status)
	assert.Equal(t, "NOT_FOUND", results[0].Code)
}

func TestExecuteBatchActions_MixedResults(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	handler.Register(ActionHandlerEntry{
		Name:   "success.action",
		Method: http.MethodPost,
		Create: func() any { return struct{}{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) { return "ok", nil },
	})
	handler.Register(ActionHandlerEntry{
		Name:   "fail.action",
		Method: http.MethodPost,
		Create: func() any { return struct{}{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) {
			return nil, errors.New("something failed")
		},
	})

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	actions := []daemon_dto.BatchActionItem{
		{Name: "success.action"},
		{Name: "fail.action"},
	}

	results, allSuccess := handler.executeBatchActions(context.Background(), httptest.NewRecorder(), request, actions, false)

	assert.False(t, allSuccess)
	require.Len(t, results, 2)
	assert.Equal(t, http.StatusOK, results[0].Status)
	assert.Equal(t, http.StatusInternalServerError, results[1].Status)
}

func TestExecuteSingleAction_NotFound(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	result, _ := handler.executeSingleAction(context.Background(), request, daemon_dto.BatchActionItem{Name: "missing"})

	assert.Equal(t, http.StatusNotFound, result.Status)
	assert.Contains(t, result.Error, "not found")
	assert.Equal(t, "NOT_FOUND", result.Code)
}

func TestExecuteSingleAction_Success(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	handler.Register(ActionHandlerEntry{
		Name:   "test.action",
		Method: http.MethodPost,
		Create: func() any { return struct{}{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) { return "result", nil },
	})

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	result, _ := handler.executeSingleAction(context.Background(), request, daemon_dto.BatchActionItem{
		Name: "test.action",
		Args: map[string]any{"key": "value"},
	})

	assert.Equal(t, http.StatusOK, result.Status)
	assert.Equal(t, "test.action", result.Name)
	assert.Equal(t, "result", result.Data)
}

func TestExecuteSingleAction_NilArgs_DefaultsToEmptyMap(t *testing.T) {
	t.Parallel()

	var receivedArgs map[string]any
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	handler.Register(ActionHandlerEntry{
		Name:   "test.action",
		Method: http.MethodPost,
		Create: func() any { return struct{}{} },
		Invoke: func(_ context.Context, _ any, arguments map[string]any) (any, error) {
			receivedArgs = arguments
			return nil, nil
		},
	})

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	handler.executeSingleAction(context.Background(), request, daemon_dto.BatchActionItem{
		Name: "test.action",
		Args: nil,
	})

	assert.NotNil(t, receivedArgs)
	assert.Empty(t, receivedArgs)
}

func TestExecuteSingleAction_InvokeError_ReturnsErrorResult(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	handler.Register(ActionHandlerEntry{
		Name:   "test.action",
		Method: http.MethodPost,
		Create: func() any { return struct{}{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) {
			return nil, errors.New("invoke failed")
		},
	})

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	result, _ := handler.executeSingleAction(context.Background(), request, daemon_dto.BatchActionItem{
		Name: "test.action",
	})

	assert.Equal(t, http.StatusInternalServerError, result.Status)
	assert.Equal(t, "INTERNAL_ERROR", result.Code)
}

func TestTrackBatchMetrics_DoesNotPanic(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", nil)

	assert.NotPanics(t, func() {
		handler.trackBatchMetrics(context.Background(), request)
	})
}

func TestHandleBatch_EmptyActions_ReturnsSuccess(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	r := chi.NewRouter()
	handler.Mount(r, "/_piko/actions")

	body := `{"actions":[]}`
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()

	r.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"success":true`)
}

func TestHandleBatch_InvalidJSON_ReturnsBadRequest(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	r := chi.NewRouter()
	handler.Mount(r, "/_piko/actions")

	body := `{invalid json`
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()

	r.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusBadRequest, recorder.Code)
}

func TestHandleBatch_WithActions_ReturnsResults(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	handler.Register(ActionHandlerEntry{
		Name:   "test.action",
		Method: http.MethodPost,
		Create: func() any { return struct{}{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) {
			return map[string]string{"message": "hello"}, nil
		},
	})

	r := chi.NewRouter()
	handler.Mount(r, "/_piko/actions")

	body := `{"actions":[{"name":"test.action","args":{}}]}`
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()

	r.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	assert.Contains(t, recorder.Body.String(), "hello")
}

func TestHandleHTTP_SimpleAction_ReturnsJSON(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	handler.Register(ActionHandlerEntry{
		Name:   "test.action",
		Method: http.MethodPost,
		Create: func() any { return struct{}{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) {
			return map[string]string{"result": "ok"}, nil
		},
	})

	r := chi.NewRouter()
	handler.Mount(r, "/_piko/actions")

	body := `{"key":"value"}`
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/test.action", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()

	r.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "ok")
}

func TestHandleHTTP_InvokeError_ReturnsError(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	handler.Register(ActionHandlerEntry{
		Name:   "failing.action",
		Method: http.MethodPost,
		Create: func() any { return struct{}{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) {
			return nil, errors.New("something went wrong")
		},
	})

	r := chi.NewRouter()
	handler.Mount(r, "/_piko/actions")

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/failing.action", strings.NewReader("{}"))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()

	r.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "INTERNAL_ERROR")
}

func TestBuildFullResponse_NoHelpers_ReturnsRawResult(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	action := &mockResponseGetterAction{response: daemon_dto.NewResponseWriter()}

	result := handler.buildFullResponse(action, "raw-data")

	assert.Equal(t, "raw-data", result)
}

func TestBuildFullResponse_WithHelpers_WrapsResult(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	response := daemon_dto.NewResponseWriter()
	response.AddHelper("toast", map[string]any{"message": "saved"})
	action := &mockResponseGetterAction{response: response}

	result := handler.buildFullResponse(action, "raw-data")

	fullResp, ok := result.(daemon_dto.ActionFullResponse)
	require.True(t, ok)
	assert.Equal(t, "raw-data", fullResp.Data)
	assert.Len(t, fullResp.Helpers, 1)
}

func TestBuildFullResponse_NonResponseGetter_ReturnsRaw(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	action := struct{}{}

	result := handler.buildFullResponse(action, "data")

	assert.Equal(t, "data", result)
}

func TestCreateHandler_ReturnsHandler(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	entry := ActionHandlerEntry{
		Name:   "test.action",
		Method: http.MethodPost,
		Create: func() any { return struct{}{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) { return nil, nil },
	}

	h := handler.createHandler(entry)
	assert.NotNil(t, h)
}

func TestNewActionHandler_WithRateLimit_CreatesMiddleware(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, &security_domain.MockRateLimitService{
		CheckLimitFunc: func(_ context.Context, _ string, _ int, _ time.Duration) (ratelimiter_dto.Result, error) {
			return ratelimiter_dto.Result{Allowed: true}, nil
		},
	}, security_dto.RateLimitValues{Enabled: true}, false, nil, nil)

	assert.NotNil(t, handler)
}

func TestNewActionHandler_WithoutRateLimit_NilMiddleware(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	assert.Nil(t, handler.rateLimitMw)
}

func TestNewActionHandler_ResponseCacheNilWhenNotProvided(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	assert.Nil(t, handler.responseCache)
}

func TestHandleCachedAction_StoresAndRetrievesFromCache(t *testing.T) {
	t.Parallel()

	responseCache, err := provider_otter.OtterProviderFactory(cache_dto.Options[string, []byte]{
		Namespace:      "test-action-responses",
		MaximumEntries: 100,
	})
	require.NoError(t, err)
	defer func() { _ = responseCache.Close(context.Background()) }()

	invocations := 0
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, responseCache, nil)
	handler.Register(ActionHandlerEntry{
		Name:   "cached.action",
		Method: http.MethodPost,
		Create: func() any { return &cacheableAction{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) {
			invocations++
			return map[string]any{"result": "ok"}, nil
		},
	})

	r := chi.NewRouter()
	handler.Mount(r, "/_piko/actions")

	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/cached.action", nil))
	assert.Equal(t, http.StatusOK, w1.Code)
	assert.Equal(t, "MISS", w1.Header().Get("X-Action-Cache"))
	assert.Equal(t, 1, invocations)

	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/cached.action", nil))
	assert.Equal(t, http.StatusOK, w2.Code)
	assert.Equal(t, "HIT", w2.Header().Get("X-Action-Cache"))
	assert.Equal(t, 1, invocations, "action should not be invoked on cache hit")

	assert.JSONEq(t, w1.Body.String(), w2.Body.String())
}

func TestHandleCachedAction_NilCache_SkipsCaching(t *testing.T) {
	t.Parallel()

	invocations := 0
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	handler.Register(ActionHandlerEntry{
		Name:   "cached.action",
		Method: http.MethodPost,
		Create: func() any { return &cacheableAction{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) {
			invocations++
			return map[string]any{"result": "ok"}, nil
		},
	})

	r := chi.NewRouter()
	handler.Mount(r, "/_piko/actions")

	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/cached.action", nil))
	assert.Equal(t, http.StatusOK, w1.Code)
	assert.Empty(t, w1.Header().Get("X-Action-Cache"))

	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/cached.action", nil))
	assert.Equal(t, http.StatusOK, w2.Code)
	assert.Equal(t, 2, invocations, "action should be invoked every time without cache")
}

type cacheableAction struct{}

func (*cacheableAction) CacheConfig() *daemon_domain.CacheConfig {
	return &daemon_domain.CacheConfig{TTL: time.Minute}
}

type mockCaptchaService struct {
	verifyErr    error
	lastRemoteIP string
	lastToken    string
	enabled      bool
}

func (m *mockCaptchaService) Verify(_ context.Context, _, _, _ string) error {
	return m.verifyErr
}

func (m *mockCaptchaService) VerifyWithScore(_ context.Context, token, remoteIP, _ string, _ float64) (*captcha_dto.VerifyResponse, error) {
	m.lastToken = token
	m.lastRemoteIP = remoteIP
	return nil, m.verifyErr
}

func (m *mockCaptchaService) VerifyWithProvider(_ context.Context, _, _, remoteIP, _ string, _ float64) (*captcha_dto.VerifyResponse, error) {
	m.lastRemoteIP = remoteIP
	return nil, m.verifyErr
}

func (m *mockCaptchaService) IsEnabled() bool {
	return m.enabled
}

func (*mockCaptchaService) SiteKey() string   { return "" }
func (*mockCaptchaService) ScriptURL() string { return "" }

func (*mockCaptchaService) GetDefaultProvider(_ context.Context) (captcha_domain.CaptchaProvider, error) {
	return nil, captcha_dto.ErrCaptchaDisabled
}

func (*mockCaptchaService) GetProviderByName(_ context.Context, _ string) (captcha_domain.CaptchaProvider, error) {
	return nil, captcha_dto.ErrCaptchaDisabled
}

func (*mockCaptchaService) RegisterProvider(_ context.Context, _ string, _ captcha_domain.CaptchaProvider) error {
	return nil
}

func (*mockCaptchaService) SetDefaultProvider(_ string) error { return nil }

func (*mockCaptchaService) GetProviders(_ context.Context) []string { return nil }

func (*mockCaptchaService) HasProvider(_ string) bool { return false }

func (*mockCaptchaService) ListProviders(_ context.Context) []provider_domain.ProviderInfo {
	return nil
}

func (*mockCaptchaService) HealthCheck(_ context.Context) error { return nil }

func (*mockCaptchaService) Close(_ context.Context) error { return nil }

var (
	_ captcha_domain.CaptchaServicePort = (*mockCaptchaService)(nil)
)

type mockCaptchaAction struct{}

func (mockCaptchaAction) CaptchaConfig() *daemon_domain.CaptchaConfig {
	return &daemon_domain.CaptchaConfig{}
}

type mockNilCaptchaConfigAction struct{}

func (mockNilCaptchaConfigAction) CaptchaConfig() *daemon_domain.CaptchaConfig {
	return nil
}

func TestValidateCaptcha_NoInterface(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	arguments := map[string]any{
		"_captcha_token": "some-token",
		"name":           "test",
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	err := handler.validateCaptcha(t.Context(), request, struct{}{}, arguments, "test.action")

	assert.NoError(t, err)
	assert.NotContains(t, arguments, "_captcha_token")
	assert.Contains(t, arguments, "name")
}

func TestValidateCaptcha_NilConfig(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	arguments := map[string]any{
		"_captcha_token": "some-token",
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	err := handler.validateCaptcha(t.Context(), request, mockNilCaptchaConfigAction{}, arguments, "test.action")

	assert.NoError(t, err)
	assert.NotContains(t, arguments, "_captcha_token")
}

func TestValidateCaptcha_ServiceUnavailable(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	arguments := map[string]any{
		"_captcha_token": "some-token",
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	err := handler.validateCaptcha(t.Context(), request, mockCaptchaAction{}, arguments, "test.action")

	require.Error(t, err)
	assert.ErrorIs(t, err, captcha_dto.ErrCaptchaDisabled)
}

func TestValidateCaptcha_ServiceDisabled(t *testing.T) {
	t.Parallel()

	captchaSvc := &mockCaptchaService{}
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, captchaSvc)
	arguments := map[string]any{
		"_captcha_token": "some-token",
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	err := handler.validateCaptcha(t.Context(), request, mockCaptchaAction{}, arguments, "test.action")

	require.Error(t, err)
	assert.ErrorIs(t, err, captcha_dto.ErrCaptchaDisabled)
}

func TestValidateCaptcha_ValidToken(t *testing.T) {
	t.Parallel()

	captchaSvc := &mockCaptchaService{enabled: true, verifyErr: nil}
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, captchaSvc)
	arguments := map[string]any{
		"_captcha_token": "valid-token",
		"name":           "test",
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	err := handler.validateCaptcha(t.Context(), request, mockCaptchaAction{}, arguments, "test.action")

	assert.NoError(t, err)
	assert.NotContains(t, arguments, "_captcha_token")
	assert.Contains(t, arguments, "name")
}

func TestValidateCaptcha_ReadsCustomTokenField(t *testing.T) {
	t.Parallel()

	captchaSvc := &mockCaptchaService{enabled: true, verifyErr: nil}
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, captchaSvc)
	arguments := map[string]any{
		"_captcha_field": "botCheck",
		"botCheck":       "custom-token",
		"name":           "test",
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	err := handler.validateCaptcha(t.Context(), request, mockCaptchaAction{}, arguments, "test.action")

	require.NoError(t, err)
	assert.Equal(t, "custom-token", captchaSvc.lastToken)
	assert.NotContains(t, arguments, "_captcha_field")
	assert.NotContains(t, arguments, "botCheck")
	assert.Contains(t, arguments, "name")
}

func TestValidateCaptcha_CustomTokenFieldMissing(t *testing.T) {
	t.Parallel()

	captchaSvc := &mockCaptchaService{enabled: true, verifyErr: nil}
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, captchaSvc)
	arguments := map[string]any{
		"_captcha_field": "botCheck",
		"_captcha_token": "default-token",
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	err := handler.validateCaptcha(t.Context(), request, mockCaptchaAction{}, arguments, "test.action")

	assert.ErrorIs(t, err, captcha_dto.ErrTokenMissing)
	assert.NotContains(t, arguments, "_captcha_token")
}

func TestValidateCaptcha_NonStringFieldMarkerIsRejected(t *testing.T) {
	t.Parallel()

	captchaSvc := &mockCaptchaService{enabled: true, verifyErr: nil}
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, captchaSvc)
	arguments := map[string]any{
		"_captcha_field": []any{"botCheck", "other"},
		"_captcha_token": "default-token",
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	err := handler.validateCaptcha(t.Context(), request, mockCaptchaAction{}, arguments, "test.action")

	require.ErrorIs(t, err, errInvalidCaptchaMarker)
	assert.Empty(t, captchaSvc.lastToken, "a malformed marker must not reach verification")
	assert.NotContains(t, arguments, "_captcha_field")
	assert.NotContains(t, arguments, "_captcha_token")
}

func TestValidateCaptcha_UnprotectedActionDropsNonStringFieldMarker(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	arguments := map[string]any{"_captcha_field": 42, "name": "test"}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	err := handler.validateCaptcha(t.Context(), request, struct{}{}, arguments, "test.action")

	require.NoError(t, err)
	assert.Equal(t, map[string]any{"name": "test"}, arguments)
}

func TestValidateCaptcha_UnprotectedActionDropsFieldMarker(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	arguments := map[string]any{
		"_captcha_field": "captchaToken",
		"captchaToken":   "token",
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	err := handler.validateCaptcha(t.Context(), request, struct{}{}, arguments, "test.action")

	require.NoError(t, err)
	assert.NotContains(t, arguments, "_captcha_field")
	assert.Equal(t, "token", arguments["captchaToken"], "an action that verifies the token itself still receives it")
}

func TestValidateCaptcha_PassesThePeerWithoutItsPort(t *testing.T) {
	t.Parallel()

	captchaSvc := &mockCaptchaService{enabled: true, verifyErr: nil}
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, captchaSvc)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	request.RemoteAddr = "203.0.113.5:4321"

	err := handler.validateCaptcha(t.Context(), request, mockCaptchaAction{}, map[string]any{"_captcha_token": "token"}, "test.action")

	require.NoError(t, err)
	assert.Equal(t, "203.0.113.5", captchaSvc.lastRemoteIP,
		"a port in the key would give one peer a fresh bucket for every connection")
}

func TestValidateCaptcha_InvalidToken(t *testing.T) {
	t.Parallel()

	captchaSvc := &mockCaptchaService{enabled: true, verifyErr: errors.New("captcha verification failed")}
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, captchaSvc)
	arguments := map[string]any{
		"_captcha_token": "bad-token",
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	err := handler.validateCaptcha(t.Context(), request, mockCaptchaAction{}, arguments, "test.action")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "captcha verification failed")
}

func TestActionHandler_WriteCaptchaError(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)

	recorder := httptest.NewRecorder()

	handler.writeCaptchaError(recorder)

	assert.Equal(t, http.StatusForbidden, recorder.Code)
	assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
	body := recorder.Body.String()
	assert.Contains(t, body, "CAPTCHA_FAILED")
}

func TestExecuteSingleAction_CaptchaRateLimited_Returns429(t *testing.T) {
	t.Parallel()

	captchaSvc := &mockCaptchaService{enabled: true, verifyErr: captcha_dto.ErrRateLimited}
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, captchaSvc)
	handler.Register(ActionHandlerEntry{
		Name:   "captcha.action",
		Method: http.MethodPost,
		Create: func() any { return mockCaptchaAction{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) {
			return "ok", nil
		},
	})

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	result, _ := handler.executeSingleAction(t.Context(), request, daemon_dto.BatchActionItem{
		Name: "captcha.action",
		Args: map[string]any{"_captcha_token": "rate-limited-token"},
	})

	assert.Equal(t, http.StatusTooManyRequests, result.Status)
	assert.Equal(t, "RATE_LIMITED", result.Code)
	assert.Equal(t, "Too many captcha attempts", result.Error)
	assert.Equal(t, "captcha.action", result.Name)
}

func TestExecuteSingleAction_CaptchaFailure_Returns403(t *testing.T) {
	t.Parallel()

	captchaSvc := &mockCaptchaService{enabled: true, verifyErr: captcha_dto.ErrVerificationFailed}
	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, captchaSvc)
	handler.Register(ActionHandlerEntry{
		Name:   "captcha.action",
		Method: http.MethodPost,
		Create: func() any { return mockCaptchaAction{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) {
			return "ok", nil
		},
	})

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	result, _ := handler.executeSingleAction(t.Context(), request, daemon_dto.BatchActionItem{
		Name: "captcha.action",
		Args: map[string]any{"_captcha_token": "bad-token"},
	})

	assert.Equal(t, http.StatusForbidden, result.Status)
	assert.Equal(t, "CAPTCHA_FAILED", result.Code)
	assert.Equal(t, "Captcha validation failed", result.Error)
	assert.Equal(t, "captcha.action", result.Name)
}

func TestHandleBatch_CaptchaRateLimited_Returns429InResults(t *testing.T) {
	t.Parallel()

	captchaSvc := &mockCaptchaService{enabled: true, verifyErr: captcha_dto.ErrRateLimited}
	handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, captchaSvc)
	handler.Register(ActionHandlerEntry{
		Name:   "captcha.action",
		Method: http.MethodPost,
		Create: func() any { return mockCaptchaAction{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) {
			return "ok", nil
		},
	})

	r := chi.NewRouter()
	handler.Mount(r, "/_piko/actions")

	body := `{"actions":[{"name":"captcha.action","args":{"_captcha_token":"rate-limited"}}]}`
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/_batch", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()

	r.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusOK, recorder.Code)
	responseBody := recorder.Body.String()
	assert.Contains(t, responseBody, `"success":false`)
	assert.Contains(t, responseBody, `"code":"RATE_LIMITED"`)
	assert.Contains(t, responseBody, `"status":429`)
	assert.NotContains(t, responseBody, `"code":"CAPTCHA_FAILED"`)
}

func serveProbeAction(t *testing.T, handler *ActionHandler) *httptest.ResponseRecorder {
	t.Helper()

	router := chi.NewRouter()
	handler.Mount(router, "/_piko/actions")

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/probe.action", strings.NewReader(`{}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	return recorder
}

func TestActionHandler_APanickingActionIsContained(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	handler.Register(ActionHandlerEntry{
		Name:   "probe.action",
		Method: http.MethodPost,
		Create: func() any { return &struct{}{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) {
			panic("the application's action exploded")
		},
	})

	var recorder *httptest.ResponseRecorder
	require.NotPanics(t, func() {
		recorder = serveProbeAction(t, handler)
	}, "a panicking action must not escape the action handler")

	assert.GreaterOrEqual(t, recorder.Code, http.StatusInternalServerError,
		"a panicking action is reported as a server error")
}

type keyedAction struct {
	daemon_dto.ActionMetadata
}

func newKeyedAction(t *testing.T, request *http.Request) *keyedAction {
	t.Helper()

	action := &keyedAction{}
	action.SetRequest(newRequestMetadata(request))

	return action
}

func TestBuildCacheKey_UsesTheActionsKeyFunc(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
	request.Header.Set("X-Tenant", "acme")

	cc := &daemon_domain.CacheConfig{
		TTL: time.Minute,
		KeyFunc: func(metadata *daemon_dto.RequestMetadata, _ map[string]any) string {
			return metadata.Headers.Get("X-Tenant")
		},
	}

	key := handler.buildCacheKey(request, newKeyedAction(t, request), map[string]any{}, ActionHandlerEntry{Name: "user.get"}, cc)

	assert.Equal(t, "user.get:acme", key, "the key func decides the identity, namespaced by action")
}

func TestBuildCacheKey_KeyFuncSeparatesTenants(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	cc := &daemon_domain.CacheConfig{
		TTL: time.Minute,
		KeyFunc: func(metadata *daemon_dto.RequestMetadata, _ map[string]any) string {
			return metadata.Headers.Get("X-Tenant")
		},
	}
	entry := ActionHandlerEntry{Name: "user.get"}
	arguments := map[string]any{"id": 1}

	first := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
	first.Header.Set("X-Tenant", "acme")
	second := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
	second.Header.Set("X-Tenant", "globex")

	keyFirst := handler.buildCacheKey(first, newKeyedAction(t, first), arguments, entry, cc)
	keySecond := handler.buildCacheKey(second, newKeyedAction(t, second), arguments, entry, cc)

	assert.NotEqual(t, keyFirst, keySecond,
		"identical arguments from different tenants must not share a cache entry")
}

func TestBuildCacheKey_FallsBackWhenTheKeyFuncGivesNothing(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
	cc := &daemon_domain.CacheConfig{
		TTL:     time.Minute,
		KeyFunc: func(_ *daemon_dto.RequestMetadata, _ map[string]any) string { return "  " },
	}

	key := handler.buildCacheKey(request, newKeyedAction(t, request), map[string]any{"id": 1}, ActionHandlerEntry{Name: "user.get"}, cc)

	assert.Contains(t, key, `"id":1`, "the default key is used when the key func gives nothing")
}

func TestBuildCacheKey_FallsBackWhenTheKeyFuncPanics(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
	cc := &daemon_domain.CacheConfig{
		TTL: time.Minute,
		KeyFunc: func(_ *daemon_dto.RequestMetadata, _ map[string]any) string {
			panic("the application's key func exploded")
		},
	}

	var key string
	require.NotPanics(t, func() {
		key = handler.buildCacheKey(request, newKeyedAction(t, request), map[string]any{"id": 1}, ActionHandlerEntry{Name: "user.get"}, cc)
	}, "a panicking key func must not escape the cache path")

	assert.Contains(t, key, `"id":1`, "the default key is used when the key func panics")
}

func TestBuildCacheKey_FallsBackWithoutRequestMetadata(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
	cc := &daemon_domain.CacheConfig{
		TTL:     time.Minute,
		KeyFunc: func(_ *daemon_dto.RequestMetadata, _ map[string]any) string { return "tenant" },
	}

	key := handler.buildCacheKey(request, &struct{}{}, map[string]any{"id": 1}, ActionHandlerEntry{Name: "user.get"}, cc)

	assert.Contains(t, key, `"id":1`, "the default key is used when the action exposes no metadata")
}

type statusRecordingSpan struct {
	noop.Span
	status         codes.Code
	recordedErrors int
}

func (*statusRecordingSpan) IsRecording() bool { return true }

func (s *statusRecordingSpan) SetStatus(code codes.Code, _ string) { s.status = code }

func (s *statusRecordingSpan) RecordError(_ error, _ ...trace.EventOption) { s.recordedErrors++ }

type failingStreamAction struct {
	err error
}

func (a *failingStreamAction) StreamProgress(_ *daemon_domain.SSEStream) error {
	return a.err
}

type actionFailureCase struct {
	err          error
	name         string
	wantStatus   int
	wantReported bool
}

func actionFailureCases() []actionFailureCase {
	return []actionFailureCase{
		{
			name:         "not found is left to the client",
			err:          daemon_dto.NotFound("order", "42"),
			wantStatus:   http.StatusNotFound,
			wantReported: false,
		},
		{
			name:         "forbidden is left to the client",
			err:          daemon_dto.Forbidden("not your order"),
			wantStatus:   http.StatusForbidden,
			wantReported: false,
		},
		{
			name:         "validation error is left to the client",
			err:          daemon_dto.NewValidationError(map[string]string{"email": "is required"}),
			wantStatus:   http.StatusUnprocessableEntity,
			wantReported: false,
		},
		{
			name:         "binding failure is left to the client",
			err:          binder.MultiError{"Quantity": errors.New("could not convert")},
			wantStatus:   http.StatusUnprocessableEntity,
			wantReported: false,
		},
		{
			name:         "5xx action error is reported",
			err:          daemon_dto.PageError(http.StatusServiceUnavailable, "payments are down"),
			wantStatus:   http.StatusServiceUnavailable,
			wantReported: true,
		},
		{
			name:         "plain error is reported",
			err:          errors.New("database unreachable"),
			wantStatus:   http.StatusInternalServerError,
			wantReported: true,
		},
	}
}

func failingActionEntry(err error) ActionHandlerEntry {
	return ActionHandlerEntry{
		Name:   "order.create",
		Method: http.MethodPost,
		Create: func() any { return &struct{}{} },
		Invoke: func(_ context.Context, _ any, _ map[string]any) (any, error) { return nil, err },
	}
}

func assertSpanReport(t *testing.T, span *statusRecordingSpan, wantReported bool) {
	t.Helper()

	if wantReported {
		assert.Equal(t, codes.Error, span.status, "a server fault must mark the span failed")
		assert.Equal(t, 1, span.recordedErrors, "a server fault must be recorded on the span once")
		return
	}

	assert.Equal(t, codes.Unset, span.status, "a request fault must not mark the span failed")
	assert.Zero(t, span.recordedErrors, "a request fault must not be recorded on the span")
}

func TestHandleHTTP_ReportsOnlyServerFaults(t *testing.T) {
	t.Parallel()

	for _, testCase := range actionFailureCases() {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			handler := NewActionHandler(nil, 1024*1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/order.create", strings.NewReader("{}"))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			span := &statusRecordingSpan{}

			handler.handleHTTP(request.Context(), recorder, request, failingActionEntry(testCase.err), span)

			assert.Equal(t, testCase.wantStatus, recorder.Code)
			assertSpanReport(t, span, testCase.wantReported)
		})
	}
}

func TestHandleCachedAction_ReportsOnlyServerFaults(t *testing.T) {
	t.Parallel()

	responseCache, err := provider_otter.OtterProviderFactory(cache_dto.Options[string, []byte]{
		Namespace:      "test-action-failures",
		MaximumEntries: 100,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = responseCache.Close(context.Background()) })

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, responseCache, nil)

	for _, testCase := range actionFailureCases() {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/order.create", nil)
			recorder := httptest.NewRecorder()
			span := &statusRecordingSpan{}

			written := handler.handleCachedAction(request.Context(), recorder, request, cachedActionParams{
				StartTime:       time.Now(),
				Action:          &cacheableAction{},
				Span:            span,
				Args:            map[string]any{"case": testCase.name},
				Entry:           failingActionEntry(testCase.err),
				SlowThreshold:   0,
				MaxResponseSize: 0,
			})

			require.True(t, written, "a cacheable action must be answered by the cache path")
			assert.Equal(t, testCase.wantStatus, recorder.Code)
			assertSpanReport(t, span, testCase.wantReported)
		})
	}
}

func TestExecuteSSEStream_ReportsOnlyServerFaults(t *testing.T) {
	t.Parallel()

	for _, testCase := range actionFailureCases() {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_piko/actions/order.create", nil)
			recorder := httptest.NewRecorder()
			span := &statusRecordingSpan{}
			action := &failingStreamAction{err: testCase.err}

			handler.executeSSEStream(request.Context(), recorder, request, action, failingActionEntry(testCase.err), span)

			assert.Contains(t, recorder.Body.String(), "event: error",
				"the client must still be told the stream failed")
			assertSpanReport(t, span, testCase.wantReported)
		})
	}
}

func TestIsRequestFault(t *testing.T) {
	t.Parallel()

	orderNotFound := daemon_dto.NotFound("order", "42")
	var tooManyFields struct{ Name, Email, Phone string }
	limitErr := binder.NewASTBinder().Bind(t.Context(), &tooManyFields, map[string][]string{
		"Name": {"a"}, "Email": {"b"}, "Phone": {"c"},
	}, binder.WithMaxFieldCount(2))
	require.Error(t, limitErr)

	testCases := []struct {
		err        error
		name       string
		wantStatus int
		wantFault  bool
	}{
		{
			name:       "validation error",
			err:        daemon_dto.NewValidationError(map[string]string{"email": "is required"}),
			wantStatus: http.StatusUnprocessableEntity,
			wantFault:  true,
		},
		{
			name:       "single field validation error",
			err:        daemon_dto.ValidationField("email", "is required"),
			wantStatus: http.StatusUnprocessableEntity,
			wantFault:  true,
		},
		{
			name:       "not found",
			err:        orderNotFound,
			wantStatus: http.StatusNotFound,
			wantFault:  true,
		},
		{
			name:       "not found without an id",
			err:        daemon_dto.NotFoundResource("order"),
			wantStatus: http.StatusNotFound,
			wantFault:  true,
		},
		{
			name:       "conflict",
			err:        daemon_dto.Conflict("order is already paid"),
			wantStatus: http.StatusConflict,
			wantFault:  true,
		},
		{
			name:       "conflict with a code",
			err:        daemon_dto.ConflictWithCode("order is already paid", "ALREADY_PAID"),
			wantStatus: http.StatusConflict,
			wantFault:  true,
		},
		{
			name:       "forbidden",
			err:        daemon_dto.Forbidden("not your order"),
			wantStatus: http.StatusForbidden,
			wantFault:  true,
		},
		{
			name:       "unauthorised",
			err:        daemon_dto.Unauthorised(""),
			wantStatus: http.StatusUnauthorized,
			wantFault:  true,
		},
		{
			name:       "bad request",
			err:        daemon_dto.BadRequest("missing order id"),
			wantStatus: http.StatusBadRequest,
			wantFault:  true,
		},
		{
			name:       "teapot",
			err:        daemon_dto.Teapot(""),
			wantStatus: http.StatusTeapot,
			wantFault:  true,
		},
		{
			name:       "page error with a 4xx status",
			err:        daemon_dto.PageError(http.StatusGone, "order was removed"),
			wantStatus: http.StatusGone,
			wantFault:  true,
		},
		{
			name:       "binding failure",
			err:        binder.MultiError{"Quantity": errors.New("could not convert")},
			wantStatus: http.StatusUnprocessableEntity,
			wantFault:  true,
		},
		{
			name:       "validate tag failure",
			err:        &binder.ValidationFailedError{Err: errors.New("email is required"), Fields: nil},
			wantStatus: http.StatusUnprocessableEntity,
			wantFault:  true,
		},
		{
			name:       "wrapped 4xx error",
			err:        fmt.Errorf("loading order: %w", orderNotFound),
			wantStatus: http.StatusNotFound,
			wantFault:  true,
		},
		{
			name:       "4xx error behind a safe message",
			err:        safeerror.NewError("you cannot see this order", daemon_dto.Forbidden("")),
			wantStatus: http.StatusForbidden,
			wantFault:  true,
		},
		{
			name:       "joined error that hides a server fault behind a 4xx",
			err:        errors.Join(errors.New("writing audit entry"), orderNotFound),
			wantStatus: http.StatusNotFound,
			wantFault:  false,
		},
		{
			name:       "4xx joined with a cancelled request",
			err:        errors.Join(orderNotFound, context.Canceled),
			wantStatus: http.StatusNotFound,
			wantFault:  true,
		},
		{
			name:       "4xx joined with a deadline",
			err:        errors.Join(orderNotFound, context.DeadlineExceeded),
			wantStatus: http.StatusNotFound,
			wantFault:  false,
		},
		{
			name:       "deadline",
			err:        fmt.Errorf("loading order: %w", context.DeadlineExceeded),
			wantStatus: http.StatusInternalServerError,
			wantFault:  false,
		},
		{
			name:       "binder size limit",
			err:        limitErr,
			wantStatus: http.StatusRequestEntityTooLarge,
			wantFault:  true,
		},
		{
			name:       "5xx action error",
			err:        daemon_dto.PageError(http.StatusServiceUnavailable, "payments are down"),
			wantStatus: http.StatusServiceUnavailable,
			wantFault:  false,
		},
		{
			name:       "500 action error",
			err:        daemon_dto.PageError(http.StatusInternalServerError, "broken"),
			wantStatus: http.StatusInternalServerError,
			wantFault:  false,
		},
		{
			name:       "action error whose status is not an error",
			err:        daemon_dto.PageError(http.StatusOK, "nothing went wrong"),
			wantStatus: http.StatusInternalServerError,
			wantFault:  false,
		},
		{
			name:       "plain error",
			err:        errors.New("database unreachable"),
			wantStatus: http.StatusInternalServerError,
			wantFault:  false,
		},
		{
			name:       "joined plain errors",
			err:        errors.Join(errors.New("database unreachable"), errors.New("cache unreachable")),
			wantStatus: http.StatusInternalServerError,
			wantFault:  false,
		},
		{
			name:       "joined error answered with its 5xx",
			err:        errors.Join(daemon_dto.PageError(http.StatusBadGateway, "upstream failed"), orderNotFound),
			wantStatus: http.StatusBadGateway,
			wantFault:  false,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.wantFault, isRequestFault(t.Context(), testCase.err))

			handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
			recorder := httptest.NewRecorder()
			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/action", nil)
			handler.handleActionError(recorder, request, &struct{}{}, testCase.err)

			assert.Equal(t, testCase.wantStatus, recorder.Code,
				"the fault must match the status the client is answered with")
		})
	}
}

type recordedLog struct {
	attrs   map[string]string
	message string
	level   slog.Level
}

type recordingLogHandler struct {
	records []recordedLog
	mu      sync.Mutex
}

func (*recordingLogHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordingLogHandler) Handle(_ context.Context, record slog.Record) error {
	attrs := make(map[string]string, record.NumAttrs())
	record.Attrs(func(attr slog.Attr) bool {
		attrs[attr.Key] = attr.Value.String()
		return true
	})

	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, recordedLog{attrs: attrs, message: record.Message, level: record.Level})
	return nil
}

func (h *recordingLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *recordingLogHandler) WithGroup(string) slog.Handler { return h }

func (h *recordingLogHandler) atLevel(level slog.Level) []recordedLog {
	h.mu.Lock()
	defer h.mu.Unlock()

	var matching []recordedLog
	for _, record := range h.records {
		if record.level == level {
			matching = append(matching, record)
		}
	}
	return matching
}

func newLogRecordingRequest(t *testing.T, method, target, body string) (*http.Request, *recordingLogHandler) {
	t.Helper()

	logHandler := &recordingLogHandler{}
	ctx := logger_domain.WithLogger(t.Context(), logger_domain.New(slog.New(logHandler), "test"))
	request := httptest.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	return request, logHandler
}

func mountFailingAction(t *testing.T, maxBodyBytes int64, invoke func(ctx context.Context) error) http.Handler {
	t.Helper()

	handler := NewActionHandler(nil, maxBodyBytes, nil, security_dto.RateLimitValues{}, false, nil, nil)
	handler.Register(ActionHandlerEntry{
		Name:   "order.create",
		Method: http.MethodPost,
		Create: func() any { return &struct{}{} },
		Invoke: func(ctx context.Context, _ any, _ map[string]any) (any, error) {
			return nil, invoke(ctx)
		},
	})

	router := chi.NewRouter()
	handler.Mount(router, "/_piko/actions")
	return router
}

func TestHandleRequest_LogsRequestFaultsOnce(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		err       error
		name      string
		wantCode  string
		wantLevel slog.Level
	}{
		{name: "not found is logged at info", err: daemon_dto.NotFound("order", "42"), wantCode: "NOT_FOUND", wantLevel: slog.LevelInfo},
		{name: "conflict is logged at info", err: daemon_dto.Conflict("already paid"), wantCode: "CONFLICT", wantLevel: slog.LevelInfo},
		{name: "forbidden is logged at warn", err: daemon_dto.Forbidden("not yours"), wantCode: "FORBIDDEN", wantLevel: slog.LevelWarn},
		{name: "unauthorised is logged at warn", err: daemon_dto.Unauthorised(""), wantCode: "UNAUTHORISED", wantLevel: slog.LevelWarn},
		{name: "too many requests is logged at warn", err: daemon_dto.PageError(http.StatusTooManyRequests, "slow down"), wantCode: "PAGE_ERROR", wantLevel: slog.LevelWarn},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			router := mountFailingAction(t, 1024, func(context.Context) error { return testCase.err })
			request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/order.create", "{}")
			recorder := httptest.NewRecorder()

			router.ServeHTTP(recorder, request)

			records := logs.atLevel(testCase.wantLevel)
			require.Len(t, records, 1, "a refused request must be logged exactly once")
			assert.Equal(t, "order.create", records[0].attrs[attributeKeyAction])
			assert.Equal(t, strconv.Itoa(recorder.Code), records[0].attrs["status"])
			assert.Equal(t, testCase.wantCode, records[0].attrs["code"])
			assert.Empty(t, logs.atLevel(slog.LevelError), "a refused request is not a server fault")
		})
	}
}

func TestHandleRequest_ReportsServerFaultsHiddenBehindA4xx(t *testing.T) {
	t.Parallel()

	databaseErr := errors.New("database unreachable")
	router := mountFailingAction(t, 1024, func(context.Context) error {
		return errors.Join(databaseErr, daemon_dto.NotFound("order", "42"))
	})
	request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/order.create", "{}")
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusNotFound, recorder.Code, "the client is still answered with the status the action chose")
	errorsLogged := logs.atLevel(slog.LevelError)
	require.Len(t, errorsLogged, 1, "the database failure must be reported")
	assert.Equal(t, "Action execution failed", errorsLogged[0].message)
}

func TestHandleRequest_ReportsABindDeadlineAsAServerFault(t *testing.T) {
	t.Parallel()

	router := mountFailingAction(t, 1024, func(ctx context.Context) error {
		expired, cancel := context.WithDeadline(ctx, time.Unix(0, 0))
		defer cancel()

		source := make(map[string][]string, 600)
		for index := range 600 {
			source["Unknown"+strconv.Itoa(index)] = []string{"value"}
		}
		var destination struct{ Name string }
		return binder.NewASTBinder().Bind(expired, &destination, source, binder.IgnoreUnknownKeys(true))
	})
	request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/order.create", "{}")
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
	errorsLogged := logs.atLevel(slog.LevelError)
	require.Len(t, errorsLogged, 1, "a bind that ran out of time is a server fault and must be reported")
	assert.Equal(t, "Action execution failed", errorsLogged[0].message)
}

func TestHandleRequest_OversizedBodyAnswersPayloadTooLarge(t *testing.T) {
	t.Parallel()

	invoked := false
	router := mountFailingAction(t, 64, func(context.Context) error {
		invoked = true
		return nil
	})
	body := `{"name":"` + strings.Repeat("a", 512) + `"}`
	request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/order.create", body)
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, request)

	assert.False(t, invoked)
	assertPayloadTooLarge(t, recorder)
	assert.Empty(t, logs.atLevel(slog.LevelError), "an oversized body is the client's fault")
	infoLogged := logs.atLevel(slog.LevelInfo)
	require.Len(t, infoLogged, 1)
	assert.Equal(t, "64", infoLogged[0].attrs["limit_bytes"])
	assert.NotContains(t, infoLogged[0].attrs, "error", "the body must not be logged")
}

func TestHandleRequest_MalformedBodyAnswersBadRequestWithoutReporting(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		body string
	}{
		{name: "malformed JSON", body: `{"name":`},
		{name: "nesting past the depth limit", body: strings.Repeat("[", defaultMaxJSONBodyDepth+1) + strings.Repeat("]", defaultMaxJSONBodyDepth+1)},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			router := mountFailingAction(t, 1<<20, func(context.Context) error { return nil })
			request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/order.create", testCase.body)
			recorder := httptest.NewRecorder()

			router.ServeHTTP(recorder, request)

			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			assert.Empty(t, logs.atLevel(slog.LevelError), "a malformed body is the client's fault")
			assert.Len(t, logs.atLevel(slog.LevelInfo), 1)
		})
	}
}

func TestHandleBatch_OversizedBodyAnswersPayloadTooLarge(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 64, nil, security_dto.RateLimitValues{}, false, nil, nil)
	body := `{"actions":[{"name":"` + strings.Repeat("a", 512) + `"}]}`
	request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/_batch", body)
	recorder := httptest.NewRecorder()

	handler.handleBatch(recorder, request)

	assertPayloadTooLarge(t, recorder)
	assert.Empty(t, logs.atLevel(slog.LevelError), "an oversized body is the client's fault")
}

func TestHandleBatch_MalformedBodyAnswersBadRequestWithoutReporting(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1<<20, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/_batch", `{"actions":[`)
	recorder := httptest.NewRecorder()

	handler.handleBatch(recorder, request)

	assert.Equal(t, http.StatusBadRequest, recorder.Code)
	assert.Empty(t, logs.atLevel(slog.LevelError), "a malformed body is the client's fault")
	assert.Len(t, logs.atLevel(slog.LevelInfo), 1)
}

func TestHandleActionError_ClampsAStatusThatIsNotAnError(t *testing.T) {
	t.Parallel()

	for _, status := range []int{http.StatusOK, http.StatusFound, 600, 0} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			t.Parallel()

			handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
			request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/order.create", "{}")
			recorder := httptest.NewRecorder()

			handler.handleActionError(recorder, request, &struct{}{}, daemon_dto.PageError(status, "odd"))

			assert.Equal(t, http.StatusInternalServerError, recorder.Code)
			assert.Contains(t, recorder.Body.String(), `"code":"INTERNAL_ERROR"`)
			assert.Empty(t, logs.atLevel(slog.LevelError),
				"the bad status is reported once by reportActionFailure, not when the answer is written")
		})
	}
}

func TestBuildBatchErrorResult_ClampsAStatusThatIsNotAnError(t *testing.T) {
	t.Parallel()

	handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
	request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/_batch", "{}")

	result := handler.buildBatchErrorResult(request.Context(), "order.create", daemon_dto.PageError(http.StatusFound, "moved"), false)

	assert.Equal(t, http.StatusInternalServerError, result.Status)
	assert.Equal(t, "INTERNAL_ERROR", result.Code)
	errorsLogged := logs.atLevel(slog.LevelError)
	require.NotEmpty(t, errorsLogged)
	assert.Equal(t, "order.create", errorsLogged[0].attrs[attributeKeyAction])
}

func TestBuildBatchErrorResult_LogsEachFailureOnce(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		err       error
		name      string
		wantLevel slog.Level
	}{
		{name: "server fault is reported", err: errors.New("database unreachable"), wantLevel: slog.LevelError},
		{name: "refused request is logged at info", err: daemon_dto.NotFound("order", "42"), wantLevel: slog.LevelInfo},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			handler := NewActionHandler(nil, 1024, nil, security_dto.RateLimitValues{}, false, nil, nil)
			request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/_batch", "{}")

			handler.buildBatchErrorResult(request.Context(), "order.create", testCase.err, false)

			records := logs.atLevel(testCase.wantLevel)
			require.Len(t, records, 1)
			assert.Equal(t, "order.create", records[0].attrs[attributeKeyAction])
		})
	}
}

func assertPayloadTooLarge(t *testing.T, recorder *httptest.ResponseRecorder) {
	t.Helper()

	require.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code)
	var body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Status  int    `json:"status"`
	}
	require.NoError(t, json.ConfigDefault.Unmarshal(recorder.Body.Bytes(), &body))
	assert.Equal(t, http.StatusRequestEntityTooLarge, body.Status)
	assert.Equal(t, "PAYLOAD_TOO_LARGE", body.Code)
}

func TestHandleRequest_OversizedMultipartBodyAnswersPayloadTooLarge(t *testing.T) {
	t.Parallel()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("name", strings.Repeat("a", 4096)))
	require.NoError(t, writer.Close())

	router := mountFailingAction(t, 256, func(context.Context) error { return nil })
	request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/order.create", body.String())
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, request)

	assertPayloadTooLarge(t, recorder)
	assert.Empty(t, logs.atLevel(slog.LevelError))
}

func bindUnknownFields(ctx context.Context) error {
	source := make(map[string][]string, 600)
	for index := range 600 {
		source["Unknown"+strconv.Itoa(index)] = []string{"value"}
	}
	var destination struct{ Name string }
	return binder.NewASTBinder().Bind(ctx, &destination, source, binder.IgnoreUnknownKeys(true))
}

func cancelledBindError(t *testing.T, cause error) error {
	t.Helper()

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	err := bindUnknownFields(ctx)
	require.ErrorIs(t, err, context.Canceled)
	return err
}

func expiredBindError(t *testing.T) error {
	t.Helper()

	ctx, cancel := context.WithDeadlineCause(t.Context(), time.Unix(0, 0), errors.New("action ran out of time"))
	defer cancel()
	err := bindUnknownFields(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	return err
}

func TestHandleRequest_ClientAbortDuringBindIsNotReported(t *testing.T) {
	t.Parallel()

	request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/order.create", "{}")
	ctx, cancel := context.WithCancelCause(request.Context())
	t.Cleanup(func() { cancel(nil) })
	request = request.WithContext(ctx)

	router := mountFailingAction(t, 1024, func(ctx context.Context) error {
		cancel(errors.New("client went away"))
		return bindUnknownFields(ctx)
	})
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, request)

	assert.Empty(t, logs.atLevel(slog.LevelError), "a client that went away is not a server fault")
	assert.Empty(t, logs.atLevel(slog.LevelWarn))
	aborts := logs.atLevel(slog.LevelDebug)
	require.Len(t, aborts, 1, "a client abort must be logged exactly once")
	assert.Equal(t, "order.create", aborts[0].attrs[attributeKeyAction])
	assert.Empty(t, recorder.Body.String(), "nothing is written to a client that has gone")
}

func TestReportActionFailure_ClientAbortsAreNotReported(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		buildErr     func(t *testing.T, cause error) error
		name         string
		wantReported bool
	}{
		{
			name:         "plain cancellation",
			buildErr:     func(*testing.T, error) error { return context.Canceled },
			wantReported: false,
		},
		{
			name:         "bind cancelled without a cause",
			buildErr:     func(t *testing.T, _ error) error { return cancelledBindError(t, nil) },
			wantReported: false,
		},
		{
			name:         "bind cancelled with the request cause",
			buildErr:     func(t *testing.T, cause error) error { return cancelledBindError(t, cause) },
			wantReported: false,
		},
		{
			name: "cancellation seen after the call returned",
			buildErr: func(t *testing.T, cause error) error {
				return fmt.Errorf("provider action returned error after context cancellation: %w", cancelledBindError(t, cause))
			},
			wantReported: false,
		},
		{
			name:         "bind deadline with a cause",
			buildErr:     func(t *testing.T, _ error) error { return expiredBindError(t) },
			wantReported: true,
		},
		{
			name: "cancellation joined with a deadline",
			buildErr: func(*testing.T, error) error {
				return errors.Join(context.Canceled, context.DeadlineExceeded)
			},
			wantReported: true,
		},
		{
			name: "cancellation joined with a wrapped server failure",
			buildErr: func(*testing.T, error) error {
				return errors.Join(context.Canceled, fmt.Errorf("querying orders: %w", errors.New("database unreachable")))
			},
			wantReported: true,
		},
		{
			name: "cancellation joined with a bare server failure that is not the request cause",
			buildErr: func(*testing.T, error) error {
				return errors.Join(context.Canceled, errors.New("database unreachable"))
			},
			wantReported: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			cause := errors.New("client went away")
			requestCtx, cancel := context.WithCancelCause(t.Context())
			cancel(cause)
			span := &statusRecordingSpan{}
			reportActionFailure(requestCtx, span, "order.create", testCase.buildErr(t, cause), "Action execution failed")

			assertSpanReport(t, span, testCase.wantReported)
		})
	}
}

func TestReportActionFailure_CancellationWhileTheRequestIsAliveIsReported(t *testing.T) {
	t.Parallel()

	span := &statusRecordingSpan{}
	reportActionFailure(t.Context(), span, "order.create", context.Canceled, "Action execution failed")

	assertSpanReport(t, span, true)
}

func TestIsRequestFault_CancellationCauseBesideARefusal(t *testing.T) {
	t.Parallel()

	cause := errors.New("client went away")
	requestCtx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	err := errors.Join(daemon_dto.NotFound("order", "42"), cancelledBindError(t, cause))

	assert.True(t, isRequestFault(requestCtx, err),
		"the request's own cancellation cause beside context.Canceled is part of the abort")
	assert.False(t, isRequestFault(t.Context(), err),
		"without a matching request cause the extra leaf is not treated as part of the abort")
}

func TestHandleRequest_ReportsAnInvalidActionStatusOnce(t *testing.T) {
	t.Parallel()

	router := mountFailingAction(t, 1024, func(context.Context) error {
		return daemon_dto.PageError(http.StatusFound, "moved")
	})
	request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/order.create", "{}")
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
	errorsLogged := logs.atLevel(slog.LevelError)
	require.Len(t, errorsLogged, 1, "an invalid status must be reported exactly once")
	assert.Equal(t, strconv.Itoa(http.StatusFound), errorsLogged[0].attrs[logFieldInvalidStatus])
}

func TestHandleRequest_ReportsAPanicOnce(t *testing.T) {
	t.Parallel()

	router := mountFailingAction(t, 1024, func(context.Context) error {
		panic("action exploded")
	})
	request, logs := newLogRecordingRequest(t, http.MethodPost, "/_piko/actions/order.create", "{}")
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
	assert.Len(t, logs.atLevel(slog.LevelError), 1, "a recovered panic is already logged where it was recovered")
}

const (
	cacheTestActionName   = "cache.Test"
	cacheTestActionPath   = "/_piko/actions/" + cacheTestActionName
	cacheTestActionPolicy = "private, max-age=30"
	cacheTestNoStore      = "no-store"
)

func mountCacheTestAction(t *testing.T, handler *ActionHandler, entry ActionHandlerEntry) *chi.Mux {
	t.Helper()

	entry.Name = cacheTestActionName
	if entry.Method == "" {
		entry.Method = http.MethodPost
	}
	if entry.Create == nil {
		entry.Create = func() any { return &struct{}{} }
	}
	if entry.Invoke == nil {
		entry.Invoke = func(context.Context, any, map[string]any) (any, error) {
			return map[string]string{"ok": "true"}, nil
		}
	}
	handler.Register(entry)

	router := chi.NewRouter()
	handler.Mount(router, "/_piko/actions")
	return router
}

func serveCacheTestAction(t *testing.T, router http.Handler, method string) *httptest.ResponseRecorder {
	t.Helper()

	request := httptest.NewRequestWithContext(t.Context(), method, cacheTestActionPath, nil)
	request.Header.Set("X-CSRF-Action-Token", "action-token")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestActionResponsesDefaultCacheControl(t *testing.T) {
	t.Parallel()

	refusingCSRF := &configurableCSRFService{
		validateResult: false,
		validateErr:    &security_domain.CSRFValidationError{Code: "csrf_expired", Message: "expired"},
	}

	testCases := []struct {
		csrf             security_domain.CSRFTokenService
		name             string
		method           string
		wantCacheControl string
		entry            ActionHandlerEntry
		wantStatus       int
	}{
		{
			name:             "POST response gets the default",
			method:           http.MethodPost,
			wantStatus:       http.StatusOK,
			wantCacheControl: cacheTestNoStore,
		},
		{
			name:             "GET response gets the default",
			method:           http.MethodGet,
			entry:            ActionHandlerEntry{Method: http.MethodGet},
			wantStatus:       http.StatusOK,
			wantCacheControl: cacheTestNoStore,
		},
		{
			name:   "failed action gets the default",
			method: http.MethodPost,
			entry: ActionHandlerEntry{Invoke: func(context.Context, any, map[string]any) (any, error) {
				return nil, errors.New("action failed")
			}},
			wantStatus:       http.StatusInternalServerError,
			wantCacheControl: cacheTestNoStore,
		},
		{
			name:             "refused CSRF check gets the default",
			csrf:             refusingCSRF,
			method:           http.MethodPost,
			wantStatus:       http.StatusForbidden,
			wantCacheControl: cacheTestNoStore,
		},
		{
			name:   "action that sets its own policy keeps it",
			method: http.MethodPost,
			entry: ActionHandlerEntry{
				Create: func() any { return &mockActionWithResponse{} },
				Invoke: func(_ context.Context, action any, _ map[string]any) (any, error) {
					action.(*mockActionWithResponse).response.SetHeader("Cache-Control", cacheTestActionPolicy)
					return map[string]string{"ok": "true"}, nil
				},
			},
			wantStatus:       http.StatusOK,
			wantCacheControl: cacheTestActionPolicy,
		},
		{
			name:   "middleware that sets a policy keeps it",
			method: http.MethodPost,
			entry: ActionHandlerEntry{
				Middlewares: []func(http.Handler) http.Handler{setsCacheControl(cacheTestActionPolicy)},
			},
			wantStatus:       http.StatusOK,
			wantCacheControl: cacheTestActionPolicy,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			handler := NewActionHandler(testCase.csrf, 1<<20, nil, security_dto.RateLimitValues{}, false, nil, nil)
			router := mountCacheTestAction(t, handler, testCase.entry)

			recorder := serveCacheTestAction(t, router, testCase.method)

			assert.Equal(t, testCase.wantStatus, recorder.Code)
			assert.Equal(t, []string{testCase.wantCacheControl}, recorder.Header().Values("Cache-Control"))
		})
	}
}

func TestCachedActionResponsesDefaultCacheControl(t *testing.T) {
	t.Parallel()

	responseCache, err := provider_otter.OtterProviderFactory(cache_dto.Options[string, []byte]{
		Namespace:      "test-action-cache-control",
		MaximumEntries: 10,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = responseCache.Close(context.Background()) })

	handler := NewActionHandler(nil, 1<<20, nil, security_dto.RateLimitValues{}, false, responseCache, nil)
	router := mountCacheTestAction(t, handler, ActionHandlerEntry{Create: func() any { return &cacheableAction{} }})

	miss := serveCacheTestAction(t, router, http.MethodPost)
	hit := serveCacheTestAction(t, router, http.MethodPost)

	assert.Equal(t, "MISS", miss.Header().Get("X-Action-Cache"))
	assert.Equal(t, []string{cacheTestNoStore}, miss.Header().Values("Cache-Control"))
	assert.Equal(t, "HIT", hit.Header().Get("X-Action-Cache"))
	assert.Equal(t, []string{cacheTestNoStore}, hit.Header().Values("Cache-Control"))
}
