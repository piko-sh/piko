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
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/tlscert"
)

type testResponse struct {
	tls        *tls.ConnectionState
	header     http.Header
	body       string
	statusCode int
	protoMajor int
}

func legacyListenerTLSConfig(config *TLSAdapterConfig) *tls.Config {
	return &tls.Config{
		GetCertificate: config.GetCertificate,
		ClientAuth:     config.ClientAuth,
		ClientCAs:      config.ClientCAs,
		MinVersion:     max(config.MinVersion, tls.VersionTLS12),
		NextProtos:     alpnProtocols(config.NextProtos),
	}
}

func TestNewStdlibServerProvider_ImplementsInterface(t *testing.T) {
	t.Parallel()

	provider := NewStdlibServerProvider()
	require.NotNil(t, provider)
	_, ok := provider.(stdlibServerProvider)
	assert.True(t, ok)
}

func TestDefaultServerOptions_CarriesThePackageDefaults(t *testing.T) {
	t.Parallel()

	options := DefaultServerOptions(serverPurposeMain, nil)

	assert.Equal(t, string(serverPurposeMain), options.Purpose)
	assert.Nil(t, options.TLSConfig)
	assert.Equal(t, defaultReadTimeout, options.ReadTimeout)
	assert.Equal(t, defaultWriteTimeout, options.WriteTimeout)
	assert.Equal(t, defaultIdleTimeout, options.IdleTimeout)
	assert.Equal(t, defaultReadHeaderTimeout, options.ReadHeaderTimeout)
	assert.Equal(t, defaultMaxHeaderBytes, options.MaxHeaderBytes)
	assert.Equal(t, defaultMaxRequestBodyBytes, options.MaxRequestBodyBytes)
}

func TestStdlibProvider_NewServerAdapter_HonoursPurposeAndTLS(t *testing.T) {
	t.Parallel()

	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS13}

	adapter := NewStdlibServerProvider().NewServerAdapter(DefaultServerOptions(serverPurposeHealth, tlsConfig))

	a, ok := adapter.(*driverHTTPServerAdapter)
	require.True(t, ok)
	assert.Equal(t, serverPurposeHealth, a.purpose)
	assert.Same(t, tlsConfig, a.tlsConfig)
}

func TestStdlibProvider_DefaultOptionsBuildTheLegacyServer(t *testing.T) {
	t.Parallel()

	handler := http.NotFoundHandler()

	for _, tlsConfig := range []*tls.Config{nil, {MinVersion: tls.VersionTLS12}} {
		legacy := (&driverHTTPServerAdapter{purpose: serverPurposeMain, tlsConfig: tlsConfig}).
			buildServer(t.Context(), ":0", handler)

		adapter, ok := NewStdlibServerProvider().
			NewServerAdapter(DefaultServerOptions(serverPurposeMain, tlsConfig)).(*driverHTTPServerAdapter)
		require.True(t, ok)
		provided := adapter.buildServer(t.Context(), ":0", handler)

		assert.Equal(t, legacy.ReadTimeout, provided.ReadTimeout)
		assert.Equal(t, legacy.WriteTimeout, provided.WriteTimeout)
		assert.Equal(t, legacy.IdleTimeout, provided.IdleTimeout)
		assert.Equal(t, legacy.ReadHeaderTimeout, provided.ReadHeaderTimeout)
		assert.Equal(t, legacy.MaxHeaderBytes, provided.MaxHeaderBytes)
		assert.Equal(t, legacy.Protocols.String(), provided.Protocols.String())
		assert.Equal(t, legacy.HTTP2.MaxConcurrentStreams, provided.HTTP2.MaxConcurrentStreams)
		assert.Equal(t, legacy.HTTP2.SendPingTimeout, provided.HTTP2.SendPingTimeout)
		assert.Equal(t, legacy.HTTP2.PingTimeout, provided.HTTP2.PingTimeout)
		assert.NotNil(t, provided.HTTP2.CountError)
		assert.NotNil(t, provided.ErrorLog)
	}
}

func TestStdlibProvider_ExplicitOptionsOverrideTheDefaults(t *testing.T) {
	t.Parallel()

	adapter, ok := NewStdlibServerProvider().NewServerAdapter(daemon_domain.ServerOptions{
		Purpose:           string(serverPurposeMain),
		ReadTimeout:       time.Second,
		WriteTimeout:      2 * time.Second,
		IdleTimeout:       3 * time.Second,
		ReadHeaderTimeout: 4 * time.Second,
		MaxHeaderBytes:    4096,
	}).(*driverHTTPServerAdapter)
	require.True(t, ok)

	server := adapter.buildServer(t.Context(), ":0", http.NotFoundHandler())

	assert.Equal(t, time.Second, server.ReadTimeout)
	assert.Equal(t, 2*time.Second, server.WriteTimeout)
	assert.Equal(t, 3*time.Second, server.IdleTimeout)
	assert.Equal(t, 4*time.Second, server.ReadHeaderTimeout)
	assert.Equal(t, 4096, server.MaxHeaderBytes)
}

func TestResolveServerTLSConfig_Disabled_ReturnsNilConfig(t *testing.T) {
	t.Parallel()

	tlsConfig, cleanup, err := ResolveServerTLSConfig(t.Context(), tlscert.TLSValues{Mode: tlscert.TLSModeOff}, nil)

	require.NoError(t, err)
	assert.Nil(t, tlsConfig)
	require.NotNil(t, cleanup)
	assert.NoError(t, cleanup())
}

func TestResolveServerTLSConfig_MatchesTheLegacyListenerConfig(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	certPath, keyPath := generateTestCertPair(t, directory, 365*24*time.Hour)
	caPath := generateTestCA(t, directory)

	for _, minVersion := range []uint16{0, tls.VersionTLS10, tls.VersionTLS12, tls.VersionTLS13} {
		tlsValues := tlscert.TLSValues{
			Mode:           tlscert.TLSModeCertFile,
			CertFile:       certPath,
			KeyFile:        keyPath,
			ClientCAFile:   caPath,
			ClientAuthType: tls.VerifyClientCertIfGiven,
			MinVersion:     minVersion,
		}

		adapterConfig, adapterCleanup, err := buildTLSAdapterConfig(t.Context(), tlsValues, nil)
		require.NoError(t, err)
		legacy := legacyListenerTLSConfig(adapterConfig)

		resolved, cleanup, err := ResolveServerTLSConfig(t.Context(), tlsValues, nil)
		require.NoError(t, err)
		require.NotNil(t, resolved)

		assert.Equal(t, legacy.MinVersion, resolved.MinVersion)
		assert.Equal(t, legacy.NextProtos, resolved.NextProtos)
		assert.Equal(t, legacy.ClientAuth, resolved.ClientAuth)
		assert.True(t, legacy.ClientCAs.Equal(resolved.ClientCAs))
		assert.NotNil(t, resolved.GetCertificate)
		assert.Nil(t, resolved.Certificates)
		assert.Zero(t, resolved.MaxVersion)

		require.NoError(t, cleanup())
		require.NoError(t, adapterCleanup())
	}
}

func TestResolveServerTLSConfig_InvalidCert_ReturnsError(t *testing.T) {
	t.Parallel()

	_, cleanup, err := ResolveServerTLSConfig(t.Context(), tlscert.TLSValues{
		Mode:     tlscert.TLSModeCertFile,
		CertFile: "/nonexistent/cert.pem",
		KeyFile:  "/nonexistent/key.pem",
	}, nil)

	require.Error(t, err)
	assert.Nil(t, cleanup)
}

func startProvidedServer(t *testing.T, tlsConfig *tls.Config, handler http.Handler) (string, daemon_domain.ServerAdapter) {
	t.Helper()

	adapter := NewStdlibServerProvider().NewServerAdapter(DefaultServerOptions(serverPurposeMain, tlsConfig))
	driver, ok := adapter.(*driverHTTPServerAdapter)
	require.True(t, ok)

	address := reserveLoopbackAddress(t)
	served := startServerAdapter(t, t.Context(), driver, address, handler)
	t.Cleanup(func() {
		_ = adapter.Shutdown(context.Background())
		_ = awaitServerStop(t, served)
	})
	return address, adapter
}

func newTestTLSConfig(t *testing.T) *tls.Config {
	t.Helper()

	certPath, keyPath := generateTestCertPair(t, t.TempDir(), time.Hour)
	tlsConfig, cleanup, err := ResolveServerTLSConfig(t.Context(), tlscert.TLSValues{
		Mode:       tlscert.TLSModeCertFile,
		CertFile:   certPath,
		KeyFile:    keyPath,
		MinVersion: tls.VersionTLS12,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cleanup() })
	return tlsConfig
}

func doRequest(t *testing.T, client *http.Client, request *http.Request) testResponse {
	t.Helper()

	response, err := client.Do(request)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return testResponse{
		tls:        response.TLS,
		header:     response.Header,
		body:       string(body),
		statusCode: response.StatusCode,
		protoMajor: response.ProtoMajor,
	}
}

func protoHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Proto)
	})
}

func TestStdlibProvider_ServesCleartextHTTP2(t *testing.T) {
	t.Parallel()

	address, _ := startProvidedServer(t, nil, protoHandler())

	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: protocols}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: serverTestTimeout}

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+"/", nil)
	require.NoError(t, err)
	response := doRequest(t, client, request)

	assert.Equal(t, 2, response.protoMajor)
	assert.Equal(t, "HTTP/2.0", response.body)
}

func TestStdlibProvider_NegotiatesHTTP2OverTLS(t *testing.T) {
	t.Parallel()

	address, _ := startProvidedServer(t, newTestTLSConfig(t), protoHandler())

	transport := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		ForceAttemptHTTP2: true,
	}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: serverTestTimeout}

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+address+"/", nil)
	require.NoError(t, err)
	response := doRequest(t, client, request)

	require.NotNil(t, response.tls)
	assert.Equal(t, "h2", response.tls.NegotiatedProtocol)
	assert.GreaterOrEqual(t, response.tls.Version, uint16(tls.VersionTLS12))
	assert.Equal(t, "HTTP/2.0", response.body)
}

func TestStdlibProvider_PassesEarlyHintsThrough(t *testing.T) {
	t.Parallel()

	const link = "</style.css>; rel=preload; as=style"
	address, _ := startProvidedServer(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Add(headerLink, link)
		w.WriteHeader(http.StatusEarlyHints)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	}))

	var (
		mu    sync.Mutex
		hints []string
	)
	trace := &httptrace.ClientTrace{
		Got1xxResponse: func(code int, header textproto.MIMEHeader) error {
			if code == http.StatusEarlyHints {
				mu.Lock()
				hints = append(hints, header.Values(headerLink)...)
				mu.Unlock()
			}
			return nil
		},
	}

	client := &http.Client{Timeout: serverTestTimeout}
	t.Cleanup(client.CloseIdleConnections)
	request, err := http.NewRequestWithContext(httptrace.WithClientTrace(t.Context(), trace), http.MethodGet, "http://"+address+"/", nil)
	require.NoError(t, err)
	response := doRequest(t, client, request)

	assert.Equal(t, http.StatusOK, response.statusCode)
	assert.Equal(t, "ok", response.body)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{link}, hints)
}

func TestStdlibProvider_ServesTheHTTPSRedirect(t *testing.T) {
	t.Parallel()

	redirect, err := newHTTPSRedirectMiddleware(nil, "")
	require.NoError(t, err)
	address, _ := startProvidedServer(t, nil, redirect(protoHandler()))

	client := &http.Client{
		Timeout:       serverTestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	t.Cleanup(client.CloseIdleConnections)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+"/page?x=1", nil)
	require.NoError(t, err)
	response := doRequest(t, client, request)

	assert.Equal(t, http.StatusMovedPermanently, response.statusCode)
	assert.Equal(t, "https://"+address+"/page?x=1", response.header.Get("Location"))
}

func TestStdlibProvider_ShutdownWaitsForInFlightRequests(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	release := make(chan struct{})
	address, adapter := startProvidedServer(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		_, _ = io.WriteString(w, "done")
	}))

	client := &http.Client{Timeout: serverTestTimeout}
	t.Cleanup(client.CloseIdleConnections)
	type result struct {
		err  error
		body string
	}
	results := make(chan result, 1)
	go func() {
		request, err := http.NewRequestWithContext(context.WithoutCancel(t.Context()), http.MethodGet, "http://"+address+"/", nil)
		if err != nil {
			results <- result{err: err}
			return
		}
		response, err := client.Do(request)
		if err != nil {
			results <- result{err: err}
			return
		}
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		results <- result{body: string(body), err: err}
	}()

	<-entered
	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- adapter.Shutdown(t.Context()) }()

	select {
	case err := <-shutdownDone:
		require.FailNow(t, "shutdown returned before the in-flight request finished", "error: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	got := <-results
	require.NoError(t, got.err)
	assert.Equal(t, "done", got.body)
	require.NoError(t, <-shutdownDone)
}
