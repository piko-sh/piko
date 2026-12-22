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
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace/noop"

	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/tlscert"
)

const (
	serverTestTimeout = 10 * time.Second
)

func TestFormatServerURL_PortOnly(t *testing.T) {
	t.Parallel()

	result := formatServerURL(":8080", false)
	assert.Equal(t, "http://localhost:8080", result)
}

func TestFormatServerURL_HostAndPort(t *testing.T) {
	t.Parallel()

	result := formatServerURL("0.0.0.0:8080", false)
	assert.Equal(t, "http://0.0.0.0:8080", result)
}

func TestFormatServerURL_LocalhostAndPort(t *testing.T) {
	t.Parallel()

	result := formatServerURL("localhost:3000", false)
	assert.Equal(t, "http://localhost:3000", result)
}

func TestFormatServerURL_EmptyString(t *testing.T) {
	t.Parallel()

	result := formatServerURL("", false)
	assert.Equal(t, "http://", result)
}

func TestFormatServerURL_DomainAndPort(t *testing.T) {
	t.Parallel()

	result := formatServerURL("example.com:443", false)
	assert.Equal(t, "http://example.com:443", result)
}

func TestFormatServerURL_IPV4Address(t *testing.T) {
	t.Parallel()

	result := formatServerURL("192.168.1.1:9000", false)
	assert.Equal(t, "http://192.168.1.1:9000", result)
}

func TestFormatServerURL_PortOnlyZero(t *testing.T) {
	t.Parallel()

	result := formatServerURL(":0", false)
	assert.Equal(t, "http://localhost:0", result)
}

func TestNewDriverHTTPServerAdapter_ReturnsNonNil(t *testing.T) {
	t.Parallel()

	adapter := NewDriverHTTPServerAdapter()
	require.NotNil(t, adapter)
}

func TestNewDriverHTTPServerAdapter_ImplementsInterface(t *testing.T) {
	t.Parallel()

	adapter := NewDriverHTTPServerAdapter()
	_, ok := adapter.(*driverHTTPServerAdapter)
	assert.True(t, ok)
}

func TestNewDriverHTTPServerAdapter_HasMainPurpose(t *testing.T) {
	t.Parallel()

	adapter, ok := NewDriverHTTPServerAdapter().(*driverHTTPServerAdapter)
	require.True(t, ok, "expected *driverHTTPServerAdapter")
	assert.Equal(t, serverPurposeMain, adapter.purpose)
}

func TestShutdown_NilServer_ReturnsNil(t *testing.T) {
	t.Parallel()

	adapter := &driverHTTPServerAdapter{purpose: serverPurposeMain}
	err := adapter.Shutdown(t.Context())
	assert.NoError(t, err)
}

func TestRecordServerCompletion_NilError_SetsOkStatus(t *testing.T) {
	t.Parallel()

	span := newNoopSpan()

	recordServerCompletion(t.Context(), span, nil)

	assert.True(t, span.statusSet)
	assert.Equal(t, codes.Ok, span.statusCode)
	assert.Equal(t, "HTTP server started successfully", span.statusDesc)
}

func TestRecordServerCompletion_ServerClosedError_SetsOkStatus(t *testing.T) {
	t.Parallel()

	span := newNoopSpan()

	recordServerCompletion(t.Context(), span, http.ErrServerClosed)

	assert.True(t, span.statusSet)
	assert.Equal(t, codes.Ok, span.statusCode)
	assert.Equal(t, "HTTP server closed gracefully", span.statusDesc)
}

func TestRecordServerCompletion_OtherError_SetsErrorStatus(t *testing.T) {
	t.Parallel()

	span := newNoopSpan()

	recordServerCompletion(t.Context(), span, errors.New("bind failed"))

	assert.True(t, span.statusSet)
	assert.Equal(t, codes.Error, span.statusCode)
	assert.Equal(t, "HTTP server failed", span.statusDesc)
	assert.True(t, span.errorRecorded)
}

func TestServerPurposeMain_Value(t *testing.T) {
	t.Parallel()
	assert.Equal(t, serverPurpose("main"), serverPurposeMain)
}

func TestServerPurposeHealth_Value(t *testing.T) {
	t.Parallel()
	assert.Equal(t, serverPurpose("health"), serverPurposeHealth)
}

func TestFormatServerURL_WithTLS_PortOnly(t *testing.T) {
	t.Parallel()
	result := formatServerURL(":8443", true)
	assert.Equal(t, "https://localhost:8443", result)
}

func TestFormatServerURL_WithTLS_HostAndPort(t *testing.T) {
	t.Parallel()
	result := formatServerURL("0.0.0.0:443", true)
	assert.Equal(t, "https://0.0.0.0:443", result)
}

func TestAlpnProtocols(t *testing.T) {
	t.Parallel()

	t.Run("keeps a configured preference order", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, []string{"http/1.1"}, alpnProtocols([]string{"http/1.1"}),
			"an explicit list is the caller's choice, including one that omits h2")
	})

	t.Run("defaults to HTTP/2 then HTTP/1.1", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, []string{alpnProtocolHTTP2, alpnProtocolHTTP11}, alpnProtocols(nil),
			"the server declares HTTP/2, so the listener must be able to negotiate it")
		assert.Equal(t, []string{alpnProtocolHTTP2, alpnProtocolHTTP11}, alpnProtocols([]string{}))
	})
}

func TestNewDriverHTTPServerAdapter_NoTLSConfig(t *testing.T) {
	t.Parallel()

	adapter := NewDriverHTTPServerAdapter()
	a, ok := adapter.(*driverHTTPServerAdapter)
	require.True(t, ok)
	assert.Nil(t, a.tlsConfig)
}

func TestFormatTLSVersion_Known(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "TLS 1.2", formatTLSVersion(0x0303))
	assert.Equal(t, "TLS 1.3", formatTLSVersion(0x0304))
}

func TestFormatTLSVersion_Unknown(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "unknown", formatTLSVersion(0x0000))
}

func TestDriverHTTPServerAdapter_BuildServerConfiguresHTTP2(t *testing.T) {
	t.Parallel()

	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	t.Run("without TLS accepts cleartext HTTP/2", func(t *testing.T) {
		t.Parallel()

		adapter := &driverHTTPServerAdapter{}
		server := adapter.buildServer(t.Context(), ":0", handler)

		require.NotNil(t, server.Protocols, "protocols must be configured")
		assert.True(t, server.Protocols.UnencryptedHTTP2(),
			"cleartext HTTP/2 replaces the h2c handler wrapper when TLS is off")
		assert.True(t, server.Protocols.HTTP1(), "HTTP/1.1 must remain available")
		assert.True(t, server.Protocols.HTTP2(), "HTTP/2 must remain available")
	})

	t.Run("with TLS negotiates HTTP/2 over ALPN only", func(t *testing.T) {
		t.Parallel()

		adapter := &driverHTTPServerAdapter{tlsConfig: &tls.Config{}}
		server := adapter.buildServer(t.Context(), ":0", handler)

		require.NotNil(t, server.Protocols, "protocols must be configured")
		assert.False(t, server.Protocols.UnencryptedHTTP2(),
			"a TLS listener carries no cleartext connections to upgrade")
		assert.True(t, server.Protocols.HTTP2(), "HTTP/2 must be offered over ALPN")
	})

	t.Run("carries the standard timeouts", func(t *testing.T) {
		t.Parallel()

		adapter := &driverHTTPServerAdapter{}
		server := adapter.buildServer(t.Context(), ":0", handler)

		assert.Equal(t, defaultReadTimeout, server.ReadTimeout)
		assert.Equal(t, defaultWriteTimeout, server.WriteTimeout)
		assert.Equal(t, defaultIdleTimeout, server.IdleTimeout,
			"HTTP/2 has no idle setting of its own, so it inherits this one")
		assert.Equal(t, defaultReadHeaderTimeout, server.ReadHeaderTimeout)
		assert.Equal(t, defaultMaxHeaderBytes, server.MaxHeaderBytes)
	})

	t.Run("preserves HTTP/2 tuning", func(t *testing.T) {
		t.Parallel()

		adapter := &driverHTTPServerAdapter{}
		server := adapter.buildServer(t.Context(), ":0", handler)

		require.NotNil(t, server.HTTP2, "HTTP/2 configuration must be set")
		assert.Equal(t, http2MaxConcurrentStreams, server.HTTP2.MaxConcurrentStreams)
		assert.Equal(t, http2SendPingTimeout, server.HTTP2.SendPingTimeout)
		assert.Equal(t, http2PingTimeout, server.HTTP2.PingTimeout)
	})

	t.Run("counts protocol errors after the starting context is cancelled", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		adapter := &driverHTTPServerAdapter{}
		server := adapter.buildServer(ctx, ":0", handler)
		cancel()

		require.NotNil(t, server.HTTP2.CountError, "protocol errors must still be counted")
		assert.NotPanics(t, func() { server.HTTP2.CountError("frame_headers_bad_path") },
			"the server outlives the context that started it, so counting must survive cancellation")
	})
}

func TestDriverHTTPServerAdapter_CreateListener(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		tlsConfig *tls.Config
		name      string
		address   string
		purpose   serverPurpose
		wantErr   bool
	}{
		{name: "plain listener", address: "127.0.0.1:0", purpose: serverPurposeMain},
		{name: "TLS listener", address: "127.0.0.1:0", purpose: serverPurposeMain, tlsConfig: &tls.Config{MinVersion: tls.VersionTLS13}},
		{name: "health listener", address: "127.0.0.1:0", purpose: serverPurposeHealth},
		{name: "unbindable address", address: "127.0.0.1:-1", purpose: serverPurposeMain, wantErr: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			adapter := &driverHTTPServerAdapter{}
			adapter.purpose = tc.purpose
			adapter.tlsConfig = tc.tlsConfig

			listener, err := adapter.createListener(t.Context(), tc.address)
			if tc.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "binding to address")
				return
			}
			require.NoError(t, err)
			t.Cleanup(func() { _ = listener.Close() })

			adapter.logServerReady(t.Context(), listener.Addr().String())
			assert.NotEmpty(t, listener.Addr().String())
		})
	}
}

func reserveLoopbackAddress(t *testing.T) string {
	t.Helper()

	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	require.NoError(t, listener.Close())
	return address
}

func startServerAdapter(
	t *testing.T,
	ctx context.Context,
	adapter *driverHTTPServerAdapter,
	address string,
	handler http.Handler,
) <-chan error {
	t.Helper()

	served := make(chan error, 1)
	go func() {
		served <- adapter.ListenAndServe(ctx, address, handler)
	}()

	select {
	case <-adapter.Bound():
	case err := <-served:
		require.FailNow(t, "server stopped before binding", "error: %v", err)
	case <-time.After(serverTestTimeout):
		require.FailNow(t, "server did not bind in time")
	}
	return served
}

func awaitServerStop(t *testing.T, served <-chan error) error {
	t.Helper()

	select {
	case err := <-served:
		return err
	case <-time.After(serverTestTimeout):
		require.FailNow(t, "server did not stop in time")
		return nil
	}
}

func TestDriverHTTPServerAdapter_ServesUntilShutdown(t *testing.T) {
	t.Parallel()

	address := reserveLoopbackAddress(t)
	var boundAddress atomic.Value
	adapter := &driverHTTPServerAdapter{purpose: serverPurposeMain}
	adapter.SetOnBound(func(bound string) { boundAddress.Store(bound) })

	served := startServerAdapter(t, t.Context(), adapter, address, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))

	assert.Equal(t, address, boundAddress.Load())

	client := &http.Client{Timeout: serverTestTimeout}
	t.Cleanup(client.CloseIdleConnections)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+"/", nil)
	require.NoError(t, err)
	response, err := client.Do(request)
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, response.Body)
	require.NoError(t, response.Body.Close())
	assert.Equal(t, http.StatusTeapot, response.StatusCode)

	client.CloseIdleConnections()
	require.NoError(t, adapter.Shutdown(t.Context()))

	err = awaitServerStop(t, served)
	assert.ErrorIs(t, err, http.ErrServerClosed)
}

func TestDriverHTTPServerAdapter_ReportsTheResolvedAddressWhenBound(t *testing.T) {
	t.Parallel()

	var boundAddress atomic.Value
	adapter := &driverHTTPServerAdapter{purpose: serverPurposeMain}
	adapter.SetOnBound(func(bound string) { boundAddress.Store(bound) })

	served := startServerAdapter(t, t.Context(), adapter, "127.0.0.1:0", http.NotFoundHandler())

	reported, ok := boundAddress.Load().(string)
	require.True(t, ok, "onBound was not called with an address")
	host, port, err := net.SplitHostPort(reported)
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1", host)
	assert.NotEqual(t, "0", port, "the real port should be reported, not the requested port zero")

	require.NoError(t, adapter.Shutdown(t.Context()))
	err = awaitServerStop(t, served)
	assert.ErrorIs(t, err, http.ErrServerClosed)
}

func TestDriverHTTPServerAdapter_StopsWhenTheContextIsCancelled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	adapter := &driverHTTPServerAdapter{purpose: serverPurposeHealth}
	served := startServerAdapter(t, ctx, adapter, reserveLoopbackAddress(t), http.NotFoundHandler())

	cancel()

	err := awaitServerStop(t, served)
	assert.ErrorIs(t, err, http.ErrServerClosed)
}

func TestDriverHTTPServerAdapter_ReportsABindFailure(t *testing.T) {
	t.Parallel()

	occupied, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = occupied.Close() })

	adapter := &driverHTTPServerAdapter{purpose: serverPurposeMain}
	bound := adapter.Bound()

	err = adapter.ListenAndServe(t.Context(), occupied.Addr().String(), http.NotFoundHandler())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "creating listener")
	select {
	case <-bound:
		assert.Fail(t, "the bound channel must not close when the bind fails")
	default:
	}
}

func TestDriverHTTPServerAdapter_ShutdownReportsAnExpiredContext(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	release := make(chan struct{})
	address := reserveLoopbackAddress(t)
	adapter := &driverHTTPServerAdapter{purpose: serverPurposeMain}
	served := startServerAdapter(t, t.Context(), adapter, address, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
	}))

	client := &http.Client{Timeout: serverTestTimeout}
	t.Cleanup(client.CloseIdleConnections)
	requestDone := make(chan struct{})
	go func() {
		defer close(requestDone)
		request, err := http.NewRequestWithContext(context.WithoutCancel(t.Context()), http.MethodGet, "http://"+address+"/", nil)
		if err != nil {
			return
		}
		response, err := client.Do(request)
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
	}()

	select {
	case <-entered:
	case <-time.After(serverTestTimeout):
		require.FailNow(t, "request did not reach the handler in time")
	}

	expired, cancel := context.WithCancel(t.Context())
	cancel()
	shutdownErr := adapter.Shutdown(expired)

	close(release)
	<-requestDone
	require.Error(t, shutdownErr)
	assert.ErrorIs(t, shutdownErr, context.Canceled)

	assert.ErrorIs(t, awaitServerStop(t, served), http.ErrServerClosed)
	require.NoError(t, adapter.Shutdown(t.Context()))
}

func TestDriverHTTPServerAdapter_MarkBoundIsIdempotent(t *testing.T) {
	t.Parallel()

	adapter := &driverHTTPServerAdapter{}
	adapter.markBound()

	assert.NotPanics(t, adapter.markBound, "the port retry loop can bind more than once")
	select {
	case <-adapter.Bound():
	default:
		assert.Fail(t, "the bound channel must be closed after binding")
	}
}

func TestDriverHTTPServerAdapter_RecordServerSpanAttributes(t *testing.T) {
	t.Parallel()

	handler := http.NotFoundHandler()

	for _, tlsConfig := range []*tls.Config{nil, {MinVersion: tls.VersionTLS13}} {
		adapter := &driverHTTPServerAdapter{tlsConfig: tlsConfig}
		server := adapter.buildServer(t.Context(), ":0", handler)

		assert.NotPanics(t, func() { adapter.recordServerSpanAttributes(noop.Span{}, server) })
	}
}

func TestHTTPServerErrorWriter_Write(t *testing.T) {
	t.Parallel()

	writer := &httpServerErrorWriter{}

	for _, message := range []string{
		"http: TLS handshake error from 127.0.0.1:1234: EOF\n",
		"http: Accept error: too many open files\n",
	} {
		written, err := writer.Write([]byte(message))

		require.NoError(t, err)
		assert.Equal(t, len(message), written)
	}
}

// TestHealthAdapter_ShutdownWhenNeverStarted covers the health adapter exactly as
// bootstrap builds it (NewServerAdapterFromTLSConfig with the health purpose) when
// ListenAndServe never runs, which is what an in-process Start does: the daemon builds
// the adapter, serves through InProcessHandler without a listener, and Stop still shuts
// the adapter down.
func TestHealthAdapter_ShutdownWhenNeverStarted(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		tlsValues func(t *testing.T) tlscert.TLSValues
		name      string
	}{
		{
			name:      "plain",
			tlsValues: func(*testing.T) tlscert.TLSValues { return tlscert.TLSValues{} },
		},
		{
			name: "tls from certificate files",
			tlsValues: func(t *testing.T) tlscert.TLSValues {
				certPath, keyPath := generateTestCertPair(t, t.TempDir(), 365*24*time.Hour)
				return tlscert.TLSValues{Mode: tlscert.TLSModeCertFile, CertFile: certPath, KeyFile: keyPath}
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			health, cleanup, err := NewServerAdapterFromTLSConfig(
				t.Context(), testCase.tlsValues(t), serverPurposeHealth, nil)
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, cleanup()) })

			adapter, ok := health.(*driverHTTPServerAdapter)
			require.True(t, ok, "expected *driverHTTPServerAdapter, got %T", health)
			require.Nil(t, adapter.server.Load(), "a freshly built adapter holds no server")

			assert.NoError(t, health.Shutdown(t.Context()), "the first Shutdown of a never-started adapter")
			assert.NoError(t, health.Shutdown(t.Context()), "Shutdown is safe to repeat")

			ctx, cancel := context.WithCancelCause(t.Context())
			cancel(errors.New("health shutdown context ended"))
			assert.NoError(t, health.Shutdown(ctx), "an ended context changes nothing: there is no server to wait for")

			daemon := daemon_domain.NewService(&daemon_domain.DaemonServiceDependencies{
				Server:       NewDriverHTTPServerAdapter(),
				HealthServer: health,
				HealthRouter: http.NotFoundHandler(),
				FinalRouter: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusNoContent)
				}),
			})
			recorder := httptest.NewRecorder()
			daemon.InProcessHandler(t.Context()).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
			assert.Equal(t, http.StatusNoContent, recorder.Code, "the in-process handler serves without a listener")

			assert.NoError(t, daemon.Stop(t.Context()),
				"Stop shuts the never-started health adapter down without error")
			assert.Nil(t, adapter.server.Load(), "Stop did not start the health server")
			select {
			case <-health.Bound():
				assert.Fail(t, "a health adapter that never started must never report itself bound")
			default:
			}
		})
	}
}
