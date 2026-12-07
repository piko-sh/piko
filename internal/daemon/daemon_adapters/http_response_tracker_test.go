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
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/daemon/daemon_dto"
)

func TestResponseTracker_Interim1xxDoesNotMarkStarted(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	tracker := getResponseTracker(recorder)
	defer putResponseTracker(tracker)

	tracker.WriteHeader(http.StatusEarlyHints)
	assert.False(t, tracker.started, "103 Early Hints must not mark response as started")

	tracker.WriteHeader(http.StatusOK)
	assert.True(t, tracker.started)
}

func TestResponseTracker_WriteWholePageZeroStatus(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	tracker := getResponseTracker(recorder)
	defer putResponseTracker(tracker)

	tracker.WriteHeader(http.StatusNotFound)
	require.NoError(t, tracker.WriteWholePage(0, []byte("<h>"), []byte("404"), []byte("<f>")))
	assert.True(t, tracker.started)
	assert.Equal(t, http.StatusNotFound, recorder.Code)
	assert.Equal(t, "<h>404<f>", recorder.Body.String())
}

func TestRequestScheme_TrustedProxyForwardedProto(t *testing.T) {
	t.Parallel()

	t.Run("untrusted proxy ignores X-Forwarded-Proto", func(t *testing.T) {
		t.Parallel()

		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.test/", nil)
		request.Header.Set("X-Forwarded-Proto", "https")
		request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), &daemon_dto.PikoRequestCtx{
			FromTrustedProxy: false,
		}))

		assert.Equal(t, "http", requestScheme(request))
	})

	t.Run("trusted proxy honours X-Forwarded-Proto", func(t *testing.T) {
		t.Parallel()

		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.test/", nil)
		request.Header.Set("X-Forwarded-Proto", "https, http")
		request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), &daemon_dto.PikoRequestCtx{
			FromTrustedProxy: true,
		}))

		assert.Equal(t, "https", requestScheme(request))
	})

	t.Run("trusted proxy ignores invalid X-Forwarded-Proto", func(t *testing.T) {
		t.Parallel()

		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.test/", nil)
		request.Header.Set("X-Forwarded-Proto", "javascript")
		request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), &daemon_dto.PikoRequestCtx{
			FromTrustedProxy: true,
		}))

		assert.Equal(t, "http", requestScheme(request))
	})

	t.Run("direct TLS returns https", func(t *testing.T) {
		t.Parallel()

		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.test/", nil)
		request.TLS = &tls.ConnectionState{}

		assert.Equal(t, "https", requestScheme(request))
	})
	for _, header := range [][2]string{{"Forwarded", "for=1.2.3.4;proto=https"}, {"X-Forwarded-Ssl", "on"}} {
		t.Run("trusted proxy honours "+header[0]+" like the HTTPS redirect", func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.test/", nil)
			request.Header.Set(header[0], header[1])
			request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), &daemon_dto.PikoRequestCtx{
				FromTrustedProxy: true,
			}))

			assert.Equal(t, "https", requestScheme(request))
			assert.True(t, requestIsHTTPS(request, nil))
		})
	}
}

func TestRedirectToCanonicalSlash_PreservesEscapedPath(t *testing.T) {
	t.Parallel()

	router := chi.NewRouter()
	router.Get("/docs/hello world/", func(http.ResponseWriter, *http.Request) {})

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/docs/hello%20world?tab=1", nil)
	recorder := httptest.NewRecorder()

	redirected := redirectToCanonicalSlash(router, recorder, request)
	require.True(t, redirected)
	assert.Equal(t, http.StatusPermanentRedirect, recorder.Code)
	assert.Equal(t, "/docs/hello%20world/?tab=1", recorder.Header().Get("Location"))
}
