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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHTTPSRedirectMiddleware(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	redirect, err := newHTTPSRedirectMiddleware(nil, "")
	require.NoError(t, err)
	handler := redirect(next)

	testCases := []struct {
		name         string
		method       string
		target       string
		headers      map[string]string
		tls          bool
		wantStatus   int
		wantLocation string
	}{
		{name: "plain GET redirects with 301", method: http.MethodGet, target: "http://example.com/a/b?x=1", wantStatus: http.StatusMovedPermanently, wantLocation: "https://example.com/a/b?x=1"},
		{name: "plain POST redirects with 308", method: http.MethodPost, target: "http://example.com/_piko/actions/x", wantStatus: http.StatusPermanentRedirect, wantLocation: "https://example.com/_piko/actions/x"},
		{name: "TLS request passes", method: http.MethodGet, target: "https://example.com/", tls: true, wantStatus: http.StatusTeapot},
		{name: "X-Forwarded-Proto https passes", method: http.MethodGet, target: "http://example.com/", headers: map[string]string{"X-Forwarded-Proto": "https"}, wantStatus: http.StatusTeapot},
		{name: "X-Forwarded-Proto list uses first hop", method: http.MethodGet, target: "http://example.com/", headers: map[string]string{"X-Forwarded-Proto": "http, https"}, wantStatus: http.StatusMovedPermanently, wantLocation: "https://example.com/"},
		{name: "Forwarded proto https passes", method: http.MethodGet, target: "http://example.com/", headers: map[string]string{"Forwarded": `for=1.2.3.4;proto="https";host=example.com`}, wantStatus: http.StatusTeapot},
		{name: "Forwarded proto http redirects", method: http.MethodGet, target: "http://example.com/", headers: map[string]string{"Forwarded": "proto=http"}, wantStatus: http.StatusMovedPermanently, wantLocation: "https://example.com/"},
		{name: "X-Forwarded-Ssl on passes", method: http.MethodGet, target: "http://example.com/", headers: map[string]string{"X-Forwarded-Ssl": "on"}, wantStatus: http.StatusTeapot},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.target, nil)
			if !tc.tls {
				req.TLS = nil
			} else {
				req.TLS = &tls.ConnectionState{}
			}
			for key, value := range tc.headers {
				req.Header.Set(key, value)
			}
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code)
			if tc.wantLocation != "" {
				assert.Equal(t, tc.wantLocation, rec.Header().Get("Location"))
			}
		})
	}
}

func TestHTTPSRedirectMiddlewareTrustedProxies(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	redirect, err := newHTTPSRedirectMiddleware([]string{"10.0.0.0/8"}, "")
	require.NoError(t, err)
	handler := redirect(next)

	testCases := []struct {
		name       string
		remoteAddr string
		headers    map[string]string
		wantStatus int
	}{
		{name: "trusted proxy reporting https passes", remoteAddr: "10.1.2.3:4567", headers: map[string]string{"X-Forwarded-Proto": "https"}, wantStatus: http.StatusTeapot},
		{name: "trusted proxy Forwarded https passes", remoteAddr: "10.1.2.3:4567", headers: map[string]string{"Forwarded": "proto=https"}, wantStatus: http.StatusTeapot},
		{name: "trusted proxy reporting http redirects", remoteAddr: "10.1.2.3:4567", headers: map[string]string{"X-Forwarded-Proto": "http"}, wantStatus: http.StatusMovedPermanently},
		{name: "direct client claiming X-Forwarded-Proto https redirects", remoteAddr: "203.0.113.7:4567", headers: map[string]string{"X-Forwarded-Proto": "https"}, wantStatus: http.StatusMovedPermanently},
		{name: "direct client claiming Forwarded https redirects", remoteAddr: "203.0.113.7:4567", headers: map[string]string{"Forwarded": "proto=https"}, wantStatus: http.StatusMovedPermanently},
		{name: "direct client claiming X-Forwarded-Ssl redirects", remoteAddr: "203.0.113.7:4567", headers: map[string]string{"X-Forwarded-Ssl": "on"}, wantStatus: http.StatusMovedPermanently},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.com/", nil)
			req.RemoteAddr = tc.remoteAddr
			for key, value := range tc.headers {
				req.Header.Set(key, value)
			}
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}

func TestHTTPSRedirectMiddlewareRejectsInvalidTrustedProxy(t *testing.T) {
	_, err := newHTTPSRedirectMiddleware([]string{"not-a-cidr"}, "")
	require.Error(t, err)
}

func TestHTTPSRedirectMiddlewareHostSelection(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})

	testCases := []struct {
		name         string
		publicDomain string
		host         string
		wantLocation string
		wantStatus   int
	}{
		{name: "public domain replaces a forged Host", publicDomain: "example.com", host: "evil.test", wantStatus: http.StatusMovedPermanently, wantLocation: "https://example.com/a?b=1"},
		{name: "public domain keeps its port", publicDomain: "example.com:8443", host: "example.com", wantStatus: http.StatusMovedPermanently, wantLocation: "https://example.com:8443/a?b=1"},
		{name: "public domain serves a request without Host", publicDomain: "example.com", host: "", wantStatus: http.StatusMovedPermanently, wantLocation: "https://example.com/a?b=1"},
		{name: "loopback public domain falls back to Host", publicDomain: "localhost:8080", host: "shop.example.com", wantStatus: http.StatusMovedPermanently, wantLocation: "https://shop.example.com/a?b=1"},
		{name: "no public domain uses Host", publicDomain: "", host: "shop.example.com:8080", wantStatus: http.StatusMovedPermanently, wantLocation: "https://shop.example.com:8080/a?b=1"},
		{name: "IPv6 Host is kept bracketed", publicDomain: "", host: "[2001:db8::1]:8080", wantStatus: http.StatusMovedPermanently, wantLocation: "https://[2001:db8::1]:8080/a?b=1"},
		{name: "empty Host without public domain is rejected", publicDomain: "", host: "", wantStatus: http.StatusBadRequest},
		{name: "malformed Host is rejected", publicDomain: "", host: "evil.test/path", wantStatus: http.StatusBadRequest},
		{name: "Host with userinfo is rejected", publicDomain: "", host: "user@evil.test", wantStatus: http.StatusBadRequest},
		{name: "Host with bad port is rejected", publicDomain: "", host: "example.com:99999", wantStatus: http.StatusBadRequest},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			redirect, err := newHTTPSRedirectMiddleware(nil, tc.publicDomain)
			require.NoError(t, err)

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://placeholder/a?b=1", nil)
			req.Host = tc.host
			rec := httptest.NewRecorder()

			redirect(next).ServeHTTP(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code)
			assert.Equal(t, tc.wantLocation, rec.Header().Get("Location"))
		})
	}
}

func TestHTTPSRedirectMiddlewareRejectsInvalidPublicDomain(t *testing.T) {
	for _, publicDomain := range []string{"https://example.com", "example.com/", "exa mple.com", "example.com:0"} {
		_, err := newHTTPSRedirectMiddleware(nil, publicDomain)
		assert.ErrorIs(t, err, errInvalidPublicDomain, "public domain %q", publicDomain)
	}
}

func TestIsValidRedirectHost(t *testing.T) {
	testCases := []struct {
		host string
		want bool
	}{
		{host: "example.com", want: true},
		{host: "EXAMPLE.com:443", want: true},
		{host: "my_host.internal", want: true},
		{host: "192.0.2.1", want: true},
		{host: "192.0.2.1:8080", want: true},
		{host: "[2001:db8::1]", want: true},
		{host: "[2001:db8::1]:443", want: true},
		{host: "", want: false},
		{host: "2001:db8::1", want: false},
		{host: "[192.0.2.1]", want: false},
		{host: "[2001:db8::1", want: false},
		{host: "example.com:", want: false},
		{host: "example.com:http", want: false},
		{host: "example.com:65536", want: false},
		{host: "-example.com", want: false},
		{host: "example-.com", want: false},
		{host: "example..com", want: false},
		{host: "example.com.", want: false},
		{host: "exa\nmple.com", want: false},
		{host: strings.Repeat("a", 64) + ".com", want: false},
		{host: strings.Repeat("a.", 130) + "com", want: false},
	}

	for _, tc := range testCases {
		assert.Equal(t, tc.want, isValidRedirectHost(tc.host), "host %q", tc.host)
	}
}

func TestIsLoopbackHost(t *testing.T) {
	assert.True(t, isLoopbackHost("localhost"))
	assert.True(t, isLoopbackHost("LOCALHOST:8080"))
	assert.True(t, isLoopbackHost("app.localhost"))
	assert.True(t, isLoopbackHost("127.0.0.1:8080"))
	assert.True(t, isLoopbackHost("[::1]:8080"))
	assert.False(t, isLoopbackHost("example.com"))
	assert.False(t, isLoopbackHost("192.0.2.1"))
}
