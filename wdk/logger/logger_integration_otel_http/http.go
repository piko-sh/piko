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
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"

	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"piko.sh/piko/internal/logger/logger_adapters/driver_handlers"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// warnHeadersOverPlaintext is logged when headers, which often carry API keys, are sent
	// to a plaintext endpoint.
	warnHeadersOverPlaintext = "OTLP HTTP headers are sent without TLS because the endpoint is plaintext"

	// warnInsecureTLSWithoutScheme is logged when TLSInsecure is set on an endpoint with no
	// scheme, where the protocol alone decides between TLS and plaintext.
	warnInsecureTLSWithoutScheme = "OTLP HTTP endpoint has no scheme, so the protocol decides whether TLS " +
		"is used and TLSInsecure only applies to the https protocol. Give the endpoint an " +
		"http:// or https:// scheme to make the transport explicit"
)

var (
	// loggedWarnings records the transport warnings already logged, keyed by message and
	// endpoint, so that the trace and metric exporters for one endpoint warn only once.
	loggedWarnings sync.Map

	// log is the package-level logger for the logger_integration_otel_http package.
	log = logger_domain.GetLogger("piko/wdk/logger/logger_integration_otel_http")

	// errInvalidEndpoint is returned when the OTLP HTTP endpoint cannot be parsed or has no
	// host.
	errInvalidEndpoint = errors.New("invalid OTLP HTTP endpoint")

	// errUnsupportedScheme is returned when the OTLP HTTP endpoint uses a scheme other than
	// http or https.
	errUnsupportedScheme = errors.New("unsupported OTLP HTTP endpoint scheme (use http or https)")
)

// otlpHTTPOptionBuilders constructs transport options for an OTLP trace or metric
// exporter.
type otlpHTTPOptionBuilders[O any] struct {
	// withEndpoint constructs the endpoint option.
	withEndpoint func(string) O

	// withURLPath constructs the URL-path option.
	withURLPath func(string) O

	// withInsecure constructs the plaintext (no TLS) transport option.
	withInsecure func() O

	// withTLSClientConfig constructs the custom TLS client configuration option.
	withTLSClientConfig func(*tls.Config) O

	// withHeaders constructs the headers option.
	withHeaders func(map[string]string) O
}

// httpEndpoint is the parsed form of the configured OTLP HTTP endpoint.
type httpEndpoint struct {
	// host is the host and optional port of the collector.
	host string

	// path is the URL path prefix, without the signal suffix.
	path string

	// plaintext is true when the endpoint uses the http scheme (no TLS).
	plaintext bool

	// schemeless is true when the endpoint gave no scheme and the protocol chose the
	// transport.
	schemeless bool
}

func init() {
	httpTraceFactory := func(ctx context.Context, config driver_handlers.OtelSetupConfig) (any, io.Closer, error) {
		exp, err := createOtlpHTTPTraceExporter(ctx, config)
		if err != nil {
			return nil, nil, err
		}
		return exp, nil, nil
	}
	httpMetricFactory := func(ctx context.Context, config driver_handlers.OtelSetupConfig) (any, io.Closer, error) {
		exp, err := createOtlpHTTPMetricExporter(ctx, config)
		if err != nil {
			return nil, nil, err
		}
		return exp, nil, nil
	}
	driver_handlers.RegisterOtlpProtocol("http", driver_handlers.OtlpProtocol{
		TraceExporterFactory:  httpTraceFactory,
		MetricExporterFactory: httpMetricFactory,
	})
	driver_handlers.RegisterOtlpProtocol("https", driver_handlers.OtlpProtocol{
		TraceExporterFactory:  httpTraceFactory,
		MetricExporterFactory: httpMetricFactory,
	})
}

// createOtlpHTTPExporter builds an OTLP HTTP exporter using SDK-specific option
// constructors supplied by the caller.
//
// Takes config (driver_handlers.OtelSetupConfig) which provides exporter transport,
// endpoint, and authentication settings.
// Takes pathSuffix (string) which is appended to the URL path (e.g. "/v1/metrics").
// Takes builders (otlpHTTPOptionBuilders[O]) which bundles the SDK-specific option
// constructors.
// Takes newExporter (func(context.Context, ...O) (any, error)) which constructs the final
// exporter from the collected options.
//
// Returns any which is the constructed exporter.
// Returns error when the endpoint is invalid or the exporter cannot be created.
func createOtlpHTTPExporter[O any](
	ctx context.Context,
	config driver_handlers.OtelSetupConfig,
	pathSuffix string,
	builders otlpHTTPOptionBuilders[O],
	newExporter func(context.Context, ...O) (any, error),
) (any, error) {
	ctx, l := logger_domain.From(ctx, log)

	target, err := normaliseHTTPEndpoint(config)
	if err != nil {
		return nil, fmt.Errorf("normalising HTTP endpoint: %w", err)
	}
	for _, warning := range transportWarnings(config, target) {
		if _, logged := loggedWarnings.LoadOrStore(warning+"\x00"+target.host, struct{}{}); !logged {
			l.Warn(ctx, warning, logger_domain.String("endpoint", target.host))
		}
	}

	opts := []O{
		builders.withEndpoint(target.host),
		builders.withURLPath(target.path + pathSuffix),
	}

	if target.plaintext {
		opts = append(opts, builders.withInsecure())
	} else if tlsConfig := httpTLSConfig(config); tlsConfig != nil {
		opts = append(opts, builders.withTLSClientConfig(tlsConfig))
	}
	if len(config.Headers) > 0 {
		opts = append(opts, builders.withHeaders(config.Headers))
	}

	return newExporter(ctx, opts...)
}

// createOtlpHTTPMetricExporter creates an OTLP HTTP exporter for metrics.
//
// Takes config (driver_handlers.OtelSetupConfig) which specifies the OTLP endpoint and
// protocol.
//
// Returns any which is the metric exporter.
// Returns error when the endpoint is invalid or the exporter cannot be created.
func createOtlpHTTPMetricExporter(ctx context.Context, config driver_handlers.OtelSetupConfig) (any, error) {
	return createOtlpHTTPExporter(
		ctx, config, "/v1/metrics",
		otlpHTTPOptionBuilders[otlpmetrichttp.Option]{
			withEndpoint:        otlpmetrichttp.WithEndpoint,
			withURLPath:         otlpmetrichttp.WithURLPath,
			withInsecure:        otlpmetrichttp.WithInsecure,
			withTLSClientConfig: otlpmetrichttp.WithTLSClientConfig,
			withHeaders:         otlpmetrichttp.WithHeaders,
		},
		func(ctx context.Context, opts ...otlpmetrichttp.Option) (any, error) {
			return otlpmetrichttp.New(ctx, opts...)
		},
	)
}

// createOtlpHTTPTraceExporter creates an OTLP HTTP trace exporter.
//
// Takes config (driver_handlers.OtelSetupConfig) which specifies the OTLP endpoint and
// protocol.
//
// Returns any which is the trace exporter.
// Returns error when the endpoint is invalid or the exporter cannot be created.
func createOtlpHTTPTraceExporter(ctx context.Context, config driver_handlers.OtelSetupConfig) (any, error) {
	return createOtlpHTTPExporter(
		ctx, config, "/v1/traces",
		otlpHTTPOptionBuilders[otlptracehttp.Option]{
			withEndpoint:        otlptracehttp.WithEndpoint,
			withURLPath:         otlptracehttp.WithURLPath,
			withInsecure:        otlptracehttp.WithInsecure,
			withTLSClientConfig: otlptracehttp.WithTLSClientConfig,
			withHeaders:         otlptracehttp.WithHeaders,
		},
		func(ctx context.Context, opts ...otlptracehttp.Option) (any, error) {
			return otlptracehttp.New(ctx, opts...)
		},
	)
}

// normaliseHTTPEndpoint extracts the host, path and transport security from the OTLP
// endpoint.
//
// An explicit "http://" or "https://" scheme in the endpoint decides whether TLS is used.
// A bare "host:port" endpoint uses TLS when the protocol is "https" and plain HTTP when
// the protocol is "http".
//
// Takes config (driver_handlers.OtelSetupConfig) which provides the endpoint and
// protocol.
//
// Returns httpEndpoint which holds the host, path and whether plaintext is used.
// Returns error when the URL cannot be parsed, has no host or uses an unsupported scheme.
func normaliseHTTPEndpoint(config driver_handlers.OtelSetupConfig) (httpEndpoint, error) {
	fullURL := config.Endpoint
	schemeless := !strings.Contains(fullURL, "://")
	if schemeless {
		if strings.EqualFold(config.Protocol, "https") {
			fullURL = "https://" + fullURL
		} else {
			fullURL = "http://" + fullURL
		}
	}

	u, err := url.Parse(fullURL)
	if err != nil {
		return httpEndpoint{}, fmt.Errorf("%w %q: %w", errInvalidEndpoint, config.Endpoint, err)
	}

	var plaintext bool
	switch strings.ToLower(u.Scheme) {
	case "http":
		plaintext = true
	case "https":
		plaintext = false
	default:
		return httpEndpoint{}, fmt.Errorf("%w: %q", errUnsupportedScheme, u.Scheme)
	}

	if u.Host == "" {
		return httpEndpoint{}, fmt.Errorf("%w %q: missing host", errInvalidEndpoint, config.Endpoint)
	}

	return httpEndpoint{host: u.Host, path: u.Path, plaintext: plaintext, schemeless: schemeless}, nil
}

// transportWarnings lists the warnings to log for a risky transport setup.
//
// Takes config (driver_handlers.OtelSetupConfig) which provides the headers and the
// TLSInsecure flag.
// Takes endpoint (httpEndpoint) which is the parsed endpoint.
//
// Returns []string which holds one message per risk found, or nil when there is none.
func transportWarnings(config driver_handlers.OtelSetupConfig, endpoint httpEndpoint) []string {
	var warnings []string
	if endpoint.plaintext && len(config.Headers) > 0 {
		warnings = append(warnings, warnHeadersOverPlaintext)
	}
	if config.TLSInsecure && endpoint.schemeless {
		warnings = append(warnings, warnInsecureTLSWithoutScheme)
	}
	return warnings
}

// httpTLSConfig builds the TLS client configuration for a TLS endpoint.
//
// Takes config (driver_handlers.OtelSetupConfig) which provides the TLSInsecure flag.
//
// Returns *tls.Config which skips certificate verification when TLSInsecure is set, or
// nil to use the exporter's default verified TLS.
func httpTLSConfig(config driver_handlers.OtelSetupConfig) *tls.Config {
	if !config.TLSInsecure {
		return nil
	}
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec // explicitly requested via WithOTLPInsecureTLS
	}
}
