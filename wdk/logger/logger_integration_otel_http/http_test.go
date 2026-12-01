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
package logger_integration_otel_http

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/trace"
	"piko.sh/piko/internal/logger/logger_adapters/driver_handlers"
)

func TestNormaliseHTTPEndpoint(t *testing.T) {
	testCases := []struct {
		name     string
		endpoint string
		protocol string
		want     httpEndpoint
	}{
		{name: "explicit https keeps TLS", endpoint: "https://collector.example.com:4318/otlp", protocol: "http", want: httpEndpoint{host: "collector.example.com:4318", path: "/otlp"}},
		{name: "explicit http is plaintext", endpoint: "http://localhost:4318", protocol: "https", want: httpEndpoint{host: "localhost:4318", plaintext: true}},
		{name: "bare endpoint with https protocol uses TLS", endpoint: "collector.example.com:4318", protocol: "https", want: httpEndpoint{host: "collector.example.com:4318", schemeless: true}},
		{name: "bare endpoint with http protocol is plaintext", endpoint: "localhost:4318", protocol: "http", want: httpEndpoint{host: "localhost:4318", plaintext: true, schemeless: true}},
		{name: "scheme is case-insensitive", endpoint: "HTTPS://collector.example.com", protocol: "http", want: httpEndpoint{host: "collector.example.com"}},
		{name: "bare host starting with http is not a scheme", endpoint: "httpbin.local:4318", protocol: "https", want: httpEndpoint{host: "httpbin.local:4318", schemeless: true}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := normaliseHTTPEndpoint(driver_handlers.OtelSetupConfig{Endpoint: testCase.endpoint, Protocol: testCase.protocol})
			require.NoError(t, err)
			assert.Equal(t, testCase.want, got)
		})
	}
}

func TestNormaliseHTTPEndpointRejectsUnusableEndpoints(t *testing.T) {
	testCases := []struct {
		want     error
		name     string
		endpoint string
	}{
		{name: "unsupported scheme", endpoint: "grpc://collector:4317", want: errUnsupportedScheme},
		{name: "missing host", endpoint: "https://", want: errInvalidEndpoint},
		{name: "unparseable", endpoint: "http://collector:port", want: errInvalidEndpoint},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := normaliseHTTPEndpoint(driver_handlers.OtelSetupConfig{Endpoint: testCase.endpoint, Protocol: "http"})
			require.ErrorIs(t, err, testCase.want)
		})
	}
}

func TestTransportWarnings(t *testing.T) {
	headers := map[string]string{"api-key": "secret"}

	assert.Empty(t, transportWarnings(driver_handlers.OtelSetupConfig{Headers: headers}, httpEndpoint{}))
	assert.Empty(t, transportWarnings(driver_handlers.OtelSetupConfig{}, httpEndpoint{plaintext: true}))
	assert.Empty(t, transportWarnings(driver_handlers.OtelSetupConfig{TLSInsecure: true}, httpEndpoint{}))

	assert.Equal(t, []string{warnHeadersOverPlaintext},
		transportWarnings(driver_handlers.OtelSetupConfig{Headers: headers}, httpEndpoint{plaintext: true}))
	assert.Equal(t, []string{warnInsecureTLSWithoutScheme},
		transportWarnings(driver_handlers.OtelSetupConfig{TLSInsecure: true}, httpEndpoint{schemeless: true}))
}

func TestHTTPTLSConfig(t *testing.T) {
	assert.Nil(t, httpTLSConfig(driver_handlers.OtelSetupConfig{TLSInsecure: false}), "default verified TLS")

	config := httpTLSConfig(driver_handlers.OtelSetupConfig{TLSInsecure: true})
	require.NotNil(t, config)
	assert.True(t, config.InsecureSkipVerify)
}

func TestCreateOtlpHTTPExporters(t *testing.T) {
	configs := map[string]driver_handlers.OtelSetupConfig{
		"plaintext with headers":    {Endpoint: "http://127.0.0.1:4318", Headers: map[string]string{"api-key": "x"}},
		"TLS skipping verification": {Endpoint: "127.0.0.1:4318", Protocol: "https", TLSInsecure: true},
		"verified TLS":              {Endpoint: "https://127.0.0.1:4318/prefix"},
	}

	for name, config := range configs {
		t.Run(name, func(t *testing.T) {
			traceExporter, err := createOtlpHTTPTraceExporter(t.Context(), config)
			require.NoError(t, err)
			spanExporter, ok := traceExporter.(trace.SpanExporter)
			require.True(t, ok, "trace factory returns a span exporter")
			require.NoError(t, spanExporter.Shutdown(t.Context()))

			metricExporter, err := createOtlpHTTPMetricExporter(t.Context(), config)
			require.NoError(t, err)
			exporter, ok := metricExporter.(metric.Exporter)
			require.True(t, ok, "metric factory returns a metric exporter")
			require.NoError(t, exporter.Shutdown(t.Context()))
		})
	}
}

func TestCreateOtlpHTTPExporterRejectsInvalidEndpoint(t *testing.T) {
	_, err := createOtlpHTTPTraceExporter(t.Context(), driver_handlers.OtelSetupConfig{Endpoint: "grpc://collector:4317"})
	require.ErrorIs(t, err, errUnsupportedScheme)
}

func TestHTTPProtocolsAreRegistered(t *testing.T) {
	for _, name := range []string{"http", "https"} {
		protocol, ok := driver_handlers.GetOtlpProtocol(name)
		require.True(t, ok, name)

		traceExporter, closer, err := protocol.TraceExporterFactory(context.Background(), driver_handlers.OtelSetupConfig{Endpoint: "http://127.0.0.1:4318"})
		require.NoError(t, err)
		assert.Nil(t, closer)
		require.NoError(t, traceExporter.(trace.SpanExporter).Shutdown(t.Context()))

		metricExporter, closer, err := protocol.MetricExporterFactory(context.Background(), driver_handlers.OtelSetupConfig{Endpoint: "http://127.0.0.1:4318"})
		require.NoError(t, err)
		assert.Nil(t, closer)
		require.NoError(t, metricExporter.(metric.Exporter).Shutdown(t.Context()))

		_, _, err = protocol.TraceExporterFactory(context.Background(), driver_handlers.OtelSetupConfig{Endpoint: "grpc://x"})
		require.Error(t, err)
		_, _, err = protocol.MetricExporterFactory(context.Background(), driver_handlers.OtelSetupConfig{Endpoint: "grpc://x"})
		require.Error(t, err)
	}
}
