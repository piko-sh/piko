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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/security/security_dto"
)

func TestSecurityHeadersMiddleware_SetSecurityHeaders(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		expectedHeader  map[string]string
		name            string
		reportingConfig ReportingValues
		config          SecurityHeadersValues
		absentHeaders   []string
		forceHTTPS      bool
	}{
		{
			name:   "XFrameOptions set",
			config: SecurityHeadersValues{XFrameOptions: "DENY"},
			expectedHeader: map[string]string{
				"X-Frame-Options": "DENY",
			},
		},
		{
			name:          "XFrameOptions empty not set",
			config:        SecurityHeadersValues{},
			absentHeaders: []string{"X-Frame-Options"},
		},
		{
			name:   "XContentTypeOptions set",
			config: SecurityHeadersValues{XContentTypeOptions: "nosniff"},
			expectedHeader: map[string]string{
				"X-Content-Type-Options": "nosniff",
			},
		},
		{
			name:   "ReferrerPolicy set",
			config: SecurityHeadersValues{ReferrerPolicy: "strict-origin-when-cross-origin"},
			expectedHeader: map[string]string{
				"Referrer-Policy": "strict-origin-when-cross-origin",
			},
		},
		{
			name:       "HSTS set when forceHTTPS true",
			config:     SecurityHeadersValues{StrictTransportSecurity: "max-age=31536000"},
			forceHTTPS: true,
			expectedHeader: map[string]string{
				"Strict-Transport-Security": "max-age=31536000",
			},
		},
		{
			name:          "HSTS absent when forceHTTPS false",
			config:        SecurityHeadersValues{StrictTransportSecurity: "max-age=31536000"},
			forceHTTPS:    false,
			absentHeaders: []string{"Strict-Transport-Security"},
		},
		{
			name:   "COOP set",
			config: SecurityHeadersValues{CrossOriginOpenerPolicy: "same-origin"},
			expectedHeader: map[string]string{
				"Cross-Origin-Opener-Policy": "same-origin",
			},
		},
		{
			name:   "CORP set",
			config: SecurityHeadersValues{CrossOriginResourcePolicy: "same-origin"},
			expectedHeader: map[string]string{
				"Cross-Origin-Resource-Policy": "same-origin",
			},
		},
		{
			name:   "PermissionsPolicy set",
			config: SecurityHeadersValues{PermissionsPolicy: "camera=(), microphone=()"},
			expectedHeader: map[string]string{
				"Permissions-Policy": "camera=(), microphone=()",
			},
		},
		{
			name:          "PermissionsPolicy empty not set",
			config:        SecurityHeadersValues{},
			absentHeaders: []string{"Permissions-Policy"},
		},
		{
			name:   "X-XSS-Protection always zero",
			config: SecurityHeadersValues{},
			expectedHeader: map[string]string{
				"X-XSS-Protection": "0",
			},
		},
		{
			name:            "ReportingEndpoints set",
			config:          SecurityHeadersValues{},
			reportingConfig: ReportingValues{HeaderValue: `default="https://example.com/reports"`},
			expectedHeader: map[string]string{
				"Reporting-Endpoints": `default="https://example.com/reports"`,
			},
		},
		{
			name:            "ReportingEndpoints absent when disabled",
			config:          SecurityHeadersValues{},
			reportingConfig: ReportingValues{},
			absentHeaders:   []string{"Reporting-Endpoints"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			m := NewSecurityHeadersMiddleware(tc.config, tc.forceHTTPS, security_dto.CSPRuntimeConfig{}, tc.reportingConfig)
			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

			m.setSecurityHeadersWithToken(w.Header(), r, "")

			for header, expected := range tc.expectedHeader {
				assert.Equal(t, expected, w.Header().Get(header), "header %s", header)
			}
			for _, header := range tc.absentHeaders {
				assert.Empty(t, w.Header().Get(header), "header %s should be absent", header)
			}
		})
	}
}

func TestSecurityHeadersMiddleware_CSP(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		expectedHeader string
		expectedValue  string
		cspConfig      security_dto.CSPRuntimeConfig
		absent         bool
	}{
		{
			name:           "normal policy",
			cspConfig:      security_dto.CSPRuntimeConfig{Policy: "default-src 'self'"},
			expectedHeader: "Content-Security-Policy",
			expectedValue:  "default-src 'self'",
		},
		{
			name:           "report-only policy",
			cspConfig:      security_dto.CSPRuntimeConfig{Policy: "default-src 'self'", ReportOnly: true},
			expectedHeader: "Content-Security-Policy-Report-Only",
			expectedValue:  "default-src 'self'",
		},
		{
			name:      "empty policy not set",
			cspConfig: security_dto.CSPRuntimeConfig{},
			absent:    true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			m := NewSecurityHeadersMiddleware(SecurityHeadersValues{}, false, tc.cspConfig, ReportingValues{})
			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

			m.setCSPHeaderWithToken(w.Header(), r, "")

			if tc.absent {
				assert.Empty(t, w.Header().Get("Content-Security-Policy"))
				assert.Empty(t, w.Header().Get("Content-Security-Policy-Report-Only"))
			} else {
				assert.Equal(t, tc.expectedValue, w.Header().Get(tc.expectedHeader))
			}
		})
	}
}

func TestSecurityHeadersMiddleware_CSP_RequestTokenReplacement(t *testing.T) {
	t.Parallel()

	cspConfig := security_dto.CSPRuntimeConfig{
		Policy:            "script-src {{REQUEST_TOKEN}}",
		UsesRequestTokens: true,
	}

	m := NewSecurityHeadersMiddleware(SecurityHeadersValues{}, false, cspConfig, ReportingValues{})
	m.tokenGenerator = func() string { return "test-token-123" }

	var capturedToken string
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		capturedToken = daemon_dto.CSPTokenFromContext(r.Context())
	})

	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r = r.WithContext(daemon_dto.WithPikoRequestCtx(r.Context(), &daemon_dto.PikoRequestCtx{}))

	m.Handler(next).ServeHTTP(w, r)

	assert.Equal(t, "test-token-123", capturedToken)
	assert.Equal(t, "script-src 'nonce-test-token-123'", w.Header().Get("Content-Security-Policy"))
}

func TestSecurityHeadersMiddleware_CSP_RequestTokenOmittedWithoutPikoRequestCtx(t *testing.T) {
	t.Parallel()

	cspConfig := security_dto.CSPRuntimeConfig{
		Policy:            "script-src {{REQUEST_TOKEN}}",
		UsesRequestTokens: true,
	}

	generatorCalled := false
	m := NewSecurityHeadersMiddleware(SecurityHeadersValues{}, false, cspConfig, ReportingValues{})
	m.tokenGenerator = func() string {
		generatorCalled = true
		return "should-not-emit"
	}

	var capturedToken string
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		capturedToken = daemon_dto.CSPTokenFromContext(r.Context())
	})

	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

	m.Handler(next).ServeHTTP(w, r)

	assert.False(t, generatorCalled, "token generator must not run when PikoRequestCtx is absent")
	assert.Empty(t, capturedToken)
	assert.Empty(t, w.Header().Get("Content-Security-Policy"))
}

func TestSecurityHeadersMiddleware_Handler_StripHeaders(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name             string
		headerToSet      string
		headerValue      string
		stripServer      bool
		stripPoweredBy   bool
		expectHeaderGone bool
	}{
		{
			name:             "strips Server header",
			stripServer:      true,
			headerToSet:      "Server",
			headerValue:      "Apache",
			expectHeaderGone: true,
		},
		{
			name:             "strips X-Powered-By header",
			stripPoweredBy:   true,
			headerToSet:      "X-Powered-By",
			headerValue:      "Express",
			expectHeaderGone: true,
		},
		{
			name:             "preserves Server when not stripping",
			stripServer:      false,
			headerToSet:      "Server",
			headerValue:      "Apache",
			expectHeaderGone: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			config := SecurityHeadersValues{
				StripServerHeader:    tc.stripServer,
				StripPoweredByHeader: tc.stripPoweredBy,
			}
			m := NewSecurityHeadersMiddleware(config, false, security_dto.CSPRuntimeConfig{}, ReportingValues{})

			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set(tc.headerToSet, tc.headerValue)
				w.WriteHeader(http.StatusOK)
			})

			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

			m.Handler(next).ServeHTTP(w, r)

			if tc.expectHeaderGone {
				assert.Empty(t, w.Header().Get(tc.headerToSet))
			} else {
				assert.Equal(t, tc.headerValue, w.Header().Get(tc.headerToSet))
			}
		})
	}
}

func TestSecurityHeadersMiddleware_Handler_CallsNext(t *testing.T) {
	t.Parallel()

	m := NewSecurityHeadersMiddleware(SecurityHeadersValues{}, false, security_dto.CSPRuntimeConfig{}, ReportingValues{})

	called := false
	next := http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		called = true
	})

	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

	m.Handler(next).ServeHTTP(w, r)
	assert.True(t, called)
}

func TestHeaderStripperWriter_WriteHeader_CalledOnce(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	writer := &headerStripperWriter{
		ResponseWriter: recorder,
		stripServer:    true,
	}

	writer.WriteHeader(http.StatusCreated)
	writer.WriteHeader(http.StatusNotFound)

	assert.Equal(t, http.StatusCreated, recorder.Code, "second WriteHeader should be ignored")
}

func TestHeaderStripperWriter_Write_ImplicitWriteHeader(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	writer := &headerStripperWriter{
		ResponseWriter: recorder,
	}

	_, err := writer.Write([]byte("hello"))
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, recorder.Code, "Write should trigger implicit 200 WriteHeader")
}

func TestHeaderStripperWriter_Unwrap(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	writer := &headerStripperWriter{
		ResponseWriter: recorder,
	}

	assert.Equal(t, recorder, writer.Unwrap())
}

func TestHeaderStripperWriter_Flush(t *testing.T) {
	t.Parallel()

	t.Run("forwards flush to underlying flusher", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		writer := acquireHeaderStripperWriter(recorder, true, true)
		defer releaseHeaderStripperWriter(writer)

		flusher, ok := writer.(http.Flusher)
		require.True(t, ok, "flushing writer must be wrapped with http.Flusher")

		_, err := writer.Write([]byte("data"))
		require.NoError(t, err)
		flusher.Flush()

		assert.True(t, recorder.Flushed, "underlying recorder should be flushed")
	})

	t.Run("triggers implicit WriteHeader and strips headers before flush", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		recorder.Header().Set("Server", "Apache")
		writer := acquireHeaderStripperWriter(recorder, true, true)
		defer releaseHeaderStripperWriter(writer)

		flusher, ok := writer.(http.Flusher)
		require.True(t, ok)
		flusher.Flush()

		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Empty(t, recorder.Header().Get("Server"))
		assert.True(t, recorder.Flushed)
	})

	t.Run("omits http.Flusher when wrapping non-flushing writer", func(t *testing.T) {
		t.Parallel()

		underlying := &statusRecordingWriter{header: make(http.Header)}
		writer := acquireHeaderStripperWriter(underlying, true, true)
		defer releaseHeaderStripperWriter(writer)

		_, implementsFlusher := writer.(http.Flusher)
		assert.False(t, implementsFlusher, "non-flushing underlying writer must not be masked as http.Flusher")
		assert.False(t, daemon_dto.SupportsFlushing(writer))
		assert.ErrorIs(t, http.NewResponseController(writer).Flush(), http.ErrNotSupported)
	})

	t.Run("detects flusher through Unwrap chain", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		pctx := &daemon_dto.PikoRequestCtx{ResponseWriter: recorder}
		writer := acquireHeaderStripperWriter(pctx, true, true)
		defer releaseHeaderStripperWriter(writer)

		flusher, ok := writer.(http.Flusher)
		require.True(t, ok)
		flusher.Flush()
		assert.True(t, recorder.Flushed)
	})
}

func TestHeaderStripperWriter_WriteWholePagePreservesPriorStatus(t *testing.T) {
	t.Parallel()

	underlying := &statusRecordingWriter{header: make(http.Header)}
	underlying.Header().Set("Server", "Apache")
	writer := acquireHeaderStripperWriter(underlying, true, false)
	defer releaseHeaderStripperWriter(writer)

	writer.WriteHeader(http.StatusNotFound)
	wholeWriter, ok := writer.(daemon_dto.WholePageWriter)
	require.True(t, ok)
	require.NoError(t, wholeWriter.WriteWholePage(0, []byte("<h>"), []byte("404"), []byte("<f>")))

	assert.Equal(t, []int{http.StatusNotFound}, underlying.statuses)
	assert.Empty(t, underlying.Header().Get("Server"))
}

func TestSecurityHeadersMiddleware_BuildDynamicCSP(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		policy   string
		token    string
		expected string
	}{
		{
			name:     "single placeholder",
			policy:   "script-src {{REQUEST_TOKEN}}",
			token:    "abc123",
			expected: "script-src 'nonce-abc123'",
		},
		{
			name:     "multiple placeholders",
			policy:   "script-src {{REQUEST_TOKEN}}; style-src {{REQUEST_TOKEN}}",
			token:    "dGVzdA==",
			expected: "script-src 'nonce-dGVzdA=='; style-src 'nonce-dGVzdA=='",
		},
		{
			name:     "empty token",
			policy:   "script-src {{REQUEST_TOKEN}}",
			token:    "",
			expected: "script-src 'nonce-'",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			m := NewSecurityHeadersMiddleware(SecurityHeadersValues{}, false, security_dto.CSPRuntimeConfig{
				Policy:            tc.policy,
				UsesRequestTokens: true,
			}, ReportingValues{})
			assert.Equal(t, tc.expected, m.buildDynamicCSP(tc.token))
		})
	}
}

type statusRecordingWriter struct {
	header   http.Header
	statuses []int
}

func (w *statusRecordingWriter) Header() http.Header       { return w.header }
func (*statusRecordingWriter) Write(b []byte) (int, error) { return len(b), nil }
func (w *statusRecordingWriter) WriteHeader(statusCode int) {
	w.statuses = append(w.statuses, statusCode)
}

func TestHeaderStripperWriter_Interim1xxDoesNotLockFinalStatus(t *testing.T) {
	t.Parallel()

	for _, finalStatus := range []int{http.StatusOK, http.StatusNotFound} {
		t.Run(http.StatusText(finalStatus), func(t *testing.T) {
			t.Parallel()

			underlying := &statusRecordingWriter{header: make(http.Header)}
			underlying.Header().Set("Server", "Apache")
			underlying.Header().Set("X-Powered-By", "Express")

			writer := &headerStripperWriter{
				ResponseWriter: underlying,
				stripServer:    true,
				stripPoweredBy: true,
			}

			writer.WriteHeader(http.StatusEarlyHints)
			assert.False(t, writer.wroteHeader, "103 Early Hints must not commit headers")

			writer.WriteHeader(finalStatus)
			assert.True(t, writer.wroteHeader)
			assert.Equal(t, []int{http.StatusEarlyHints, finalStatus}, underlying.statuses)
			assert.Empty(t, underlying.Header().Get("Server"))
			assert.Empty(t, underlying.Header().Get("X-Powered-By"))
		})
	}
}

func TestGenerateSecureToken(t *testing.T) {
	t.Parallel()

	first := generateSecureToken()
	second := generateSecureToken()
	assert.NotEmpty(t, first)
	assert.NotEqual(t, first, second)
}

func TestSecurityHeadersMiddleware_COEP(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		path     string
		expected string
		config   SecurityHeadersValues
	}{
		{
			name:   "off by default",
			path:   "/",
			config: SecurityHeadersValues{CrossOriginOpenerPolicy: "same-origin"},
		},
		{
			name:     "require-corp on every route without paths",
			path:     "/anything",
			config:   SecurityHeadersValues{CrossOriginEmbedderPolicy: "require-corp"},
			expected: "require-corp",
		},
		{
			name:     "credentialless on every route without paths",
			path:     "/",
			config:   SecurityHeadersValues{CrossOriginEmbedderPolicy: "credentialless"},
			expected: "credentialless",
		},
		{
			name: "opted-in route receives header",
			path: "/editor/main",
			config: SecurityHeadersValues{
				CrossOriginEmbedderPolicy:      "require-corp",
				CrossOriginEmbedderPolicyPaths: []string{"/docs", "/editor"},
			},
			expected: "require-corp",
		},
		{
			name: "other route does not receive header",
			path: "/blog/post",
			config: SecurityHeadersValues{
				CrossOriginEmbedderPolicy:      "require-corp",
				CrossOriginEmbedderPolicyPaths: []string{"/editor"},
			},
		},
		{
			name: "paths without policy stay off",
			path: "/editor",
			config: SecurityHeadersValues{
				CrossOriginEmbedderPolicyPaths: []string{"/editor"},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			m := NewSecurityHeadersMiddleware(tc.config, false, security_dto.CSPRuntimeConfig{}, ReportingValues{})
			handler := m.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tc.path, nil)

			handler.ServeHTTP(w, r)

			_, present := w.Header()["Cross-Origin-Embedder-Policy"]
			if tc.expected == "" {
				assert.False(t, present, "COEP should be absent")
				return
			}
			assert.Equal(t, tc.expected, w.Header().Get("Cross-Origin-Embedder-Policy"))
		})
	}
}
