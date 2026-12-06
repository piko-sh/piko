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
package logger_integration_otel_grpc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/trace"
	"google.golang.org/grpc"
	"piko.sh/piko/internal/logger/logger_adapters/driver_handlers"
)

func TestParseGrpcEndpoint(t *testing.T) {
	testCases := []struct {
		name     string
		endpoint string
		want     grpcEndpoint
	}{
		{name: "bare endpoint uses TLS", endpoint: "collector:4317", want: grpcEndpoint{target: "collector:4317", schemeless: true}},
		{name: "https scheme uses TLS", endpoint: "https://collector:4317/", want: grpcEndpoint{target: "collector:4317"}},
		{name: "http scheme is plaintext", endpoint: "http://localhost:4317", want: grpcEndpoint{target: "localhost:4317", plaintext: true}},
		{name: "scheme is case-insensitive", endpoint: "HTTP://localhost:4317", want: grpcEndpoint{target: "localhost:4317", plaintext: true}},
		{name: "IPv6 host keeps its brackets", endpoint: "http://[::1]:4317", want: grpcEndpoint{target: "[::1]:4317", plaintext: true}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := parseGrpcEndpoint(testCase.endpoint)
			require.NoError(t, err)
			assert.Equal(t, testCase.want, got)
		})
	}
}

func TestParseGrpcEndpointRejectsUnusableTargets(t *testing.T) {
	testCases := []struct {
		want     error
		name     string
		endpoint string
	}{
		{name: "path on a bare endpoint", endpoint: "collector:4317/otlp", want: errEndpointHasPath},
		{name: "path on an https endpoint", endpoint: "https://collector:4317/otlp", want: errEndpointHasPath},
		{name: "query string", endpoint: "http://collector:4317?x=1", want: errEndpointHasPath},
		{name: "fragment", endpoint: "http://collector:4317#x", want: errEndpointHasPath},
		{name: "unknown scheme", endpoint: "grpc://collector:4317", want: errUnsupportedScheme},
		{name: "dns resolver scheme", endpoint: "dns:///collector:4317", want: errUnsupportedScheme},
		{name: "missing host", endpoint: "http://", want: errInvalidEndpoint},
		{name: "unparseable", endpoint: "http://collector:port", want: errInvalidEndpoint},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := parseGrpcEndpoint(testCase.endpoint)
			require.ErrorIs(t, err, testCase.want)
		})
	}
}

func TestTransportWarnings(t *testing.T) {
	headers := map[string]string{"api-key": "secret"}

	assert.Empty(t, transportWarnings(driver_handlers.OtelSetupConfig{Headers: headers}, grpcEndpoint{}))
	assert.Empty(t, transportWarnings(driver_handlers.OtelSetupConfig{}, grpcEndpoint{plaintext: true}))
	assert.Empty(t, transportWarnings(driver_handlers.OtelSetupConfig{TLSInsecure: true}, grpcEndpoint{}))

	assert.Equal(t, []string{warnHeadersOverPlaintext},
		transportWarnings(driver_handlers.OtelSetupConfig{Headers: headers}, grpcEndpoint{plaintext: true}))
	assert.Equal(t, []string{warnInsecureTLSWithoutScheme},
		transportWarnings(driver_handlers.OtelSetupConfig{TLSInsecure: true}, grpcEndpoint{schemeless: true}))
}

func TestGrpcTLSConfig(t *testing.T) {
	verified := grpcTLSConfig(driver_handlers.OtelSetupConfig{TLSInsecure: false})
	assert.False(t, verified.InsecureSkipVerify, "certificates are verified by default")

	skipped := grpcTLSConfig(driver_handlers.OtelSetupConfig{TLSInsecure: true})
	assert.True(t, skipped.InsecureSkipVerify, "TLSInsecure skips certificate verification")
}

func TestBuildGrpcOptions(t *testing.T) {
	assert.Len(t, buildGrpcOptions(driver_handlers.OtelSetupConfig{}, true), 1)
	assert.Len(t, buildGrpcOptions(driver_handlers.OtelSetupConfig{}, false), 1)

	withHeaders := driver_handlers.OtelSetupConfig{Headers: map[string]string{"api-key": "x"}}
	assert.Len(t, buildGrpcOptions(withHeaders, true), 2, "transport and per-RPC credential options")
	assert.Len(t, buildGrpcOptions(withHeaders, false), 2, "transport and per-RPC credential options")
}

func TestGrpcMetadataCreds(t *testing.T) {
	creds := grpcMetadataCreds{md: map[string][]string{"api-key": {"one", "two"}, "empty": nil}, requireTLS: true}

	headers, err := creds.GetRequestMetadata(context.Background())
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"api-key": "one"}, headers)
	assert.True(t, creds.RequireTransportSecurity())
	assert.False(t, grpcMetadataCreds{}.RequireTransportSecurity())
}

func TestCreateGrpcExportersBuildWithoutDialling(t *testing.T) {
	config := driver_handlers.OtelSetupConfig{
		Endpoint: "http://127.0.0.1:4317",
		Headers:  map[string]string{"api-key": "x"},
	}

	traceExporter, traceCloser, err := createGrpcTraceExporter(t.Context(), config)
	require.NoError(t, err)
	require.NotNil(t, traceCloser)
	spanExporter, ok := traceExporter.(trace.SpanExporter)
	require.True(t, ok, "trace factory returns a span exporter")
	require.NoError(t, spanExporter.Shutdown(t.Context()))
	require.NoError(t, traceCloser.Close())

	metricExporter, metricCloser, err := createGrpcMetricExporter(t.Context(), config)
	require.NoError(t, err)
	require.NotNil(t, metricCloser)
	exporter, ok := metricExporter.(metric.Exporter)
	require.True(t, ok, "metric factory returns a metric exporter")
	require.NoError(t, exporter.Shutdown(t.Context()))
	require.NoError(t, metricCloser.Close())
}

func TestCreateGrpcExporterRejectsInvalidEndpoint(t *testing.T) {
	_, closer, err := createGrpcTraceExporter(t.Context(), driver_handlers.OtelSetupConfig{Endpoint: "collector:4317/otlp"})
	require.ErrorIs(t, err, errEndpointHasPath)
	assert.Nil(t, closer)
}

func TestCreateGrpcExporterClosesTheConnectionWhenTheExporterFails(t *testing.T) {
	_, closer, err := createGrpcExporter(t.Context(), driver_handlers.OtelSetupConfig{Endpoint: "https://collector:4317"},
		func(context.Context, *grpc.ClientConn) (any, error) { return nil, assert.AnError })
	require.ErrorIs(t, err, assert.AnError)
	assert.Nil(t, closer)
}

func TestGrpcProtocolIsRegistered(t *testing.T) {
	protocol, ok := driver_handlers.GetOtlpProtocol("grpc")
	require.True(t, ok)
	assert.NotNil(t, protocol.TraceExporterFactory)
	assert.NotNil(t, protocol.MetricExporterFactory)
}
