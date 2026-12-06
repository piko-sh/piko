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
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"

	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"piko.sh/piko/internal/logger/logger_adapters/driver_handlers"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// warnHeadersOverPlaintext is logged when headers, which often carry API keys, are sent
	// to a plaintext "http://" endpoint.
	warnHeadersOverPlaintext = "OTLP gRPC headers are sent without TLS because the endpoint uses http://"

	// warnInsecureTLSWithoutScheme is logged when TLSInsecure is set on an endpoint with no
	// scheme, which connects with TLS and skips certificate verification.
	warnInsecureTLSWithoutScheme = "OTLP gRPC endpoint has no scheme, so it connects with TLS and " +
		"skips certificate verification. Use an http:// endpoint for a plaintext collector"
)

var (
	// loggedWarnings records the transport warnings already logged, keyed by message and
	// endpoint, so that the trace and metric exporters for one endpoint warn only once.
	loggedWarnings sync.Map

	// log is the package-level logger for the logger_integration_otel_grpc package.
	log = logger_domain.GetLogger("piko/wdk/logger/logger_integration_otel_grpc")

	// errInvalidEndpoint is returned when the OTLP gRPC endpoint cannot be parsed or has no
	// host.
	errInvalidEndpoint = errors.New("invalid OTLP gRPC endpoint")

	// errUnsupportedScheme is returned when the OTLP gRPC endpoint uses a scheme other than
	// http or https.
	errUnsupportedScheme = errors.New("unsupported OTLP gRPC endpoint scheme (use http or https)")

	// errEndpointHasPath reports a non-root path, query or fragment on a gRPC endpoint.
	errEndpointHasPath = errors.New("OTLP gRPC endpoint must be host:port with no path, query or fragment")
)

// grpcMetadataCreds wraps gRPC metadata for use as per-RPC credentials.
type grpcMetadataCreds struct {
	// md holds the gRPC metadata key-value pairs to attach as per-RPC credentials.
	md metadata.MD

	// requireTLS controls whether gRPC may send the headers over plaintext.
	requireTLS bool
}

// grpcEndpoint is the parsed form of the configured OTLP gRPC endpoint.
type grpcEndpoint struct {
	// target is the host:port to dial.
	target string

	// plaintext is true when the endpoint uses the http scheme (no TLS).
	plaintext bool

	// schemeless is true when the endpoint gave no scheme and TLS was chosen by default.
	schemeless bool
}

// GetRequestMetadata returns the gRPC metadata as a map for per-RPC credentials. This
// implements the credentials.PerRPCCredentials interface.
//
// Returns map[string]string which contains the metadata headers.
// Returns error which is always nil.
func (c grpcMetadataCreds) GetRequestMetadata(_ context.Context, _ ...string) (map[string]string, error) {
	headers := make(map[string]string, len(c.md))
	for k, v := range c.md {
		if len(v) > 0 {
			headers[k] = v[0]
		}
	}
	return headers, nil
}

// RequireTransportSecurity reports whether these headers require TLS.
//
// Returns bool which is true when the exporter is configured to use TLS.
func (c grpcMetadataCreds) RequireTransportSecurity() bool {
	return c.requireTLS
}

func init() {
	driver_handlers.RegisterOtlpProtocol("grpc", driver_handlers.OtlpProtocol{
		TraceExporterFactory:  createGrpcTraceExporter,
		MetricExporterFactory: createGrpcMetricExporter,
	})
}

// createGrpcExporter creates an OTLP exporter with a gRPC client for the configured
// endpoint. If exporter creation fails, the client is closed and any close error is
// joined with the exporter error.
//
// Takes config (driver_handlers.OtelSetupConfig) which sets the endpoint, transport and
// authentication.
// Takes newExporter (func(context.Context, *grpc.ClientConn) (any, error)) which
// constructs the exporter with the client.
//
// Returns any which holds the exporter.
// Returns io.Closer which the caller closes at shutdown.
// Returns error when the endpoint is invalid or the client or exporter cannot be
// created.
func createGrpcExporter(
	ctx context.Context,
	config driver_handlers.OtelSetupConfig,
	newExporter func(context.Context, *grpc.ClientConn) (any, error),
) (any, io.Closer, error) {
	ctx, l := logger_domain.From(ctx, log)

	endpoint, err := parseGrpcEndpoint(config.Endpoint)
	if err != nil {
		return nil, nil, err
	}
	for _, warning := range transportWarnings(config, endpoint) {
		if _, logged := loggedWarnings.LoadOrStore(warning+"\x00"+endpoint.target, struct{}{}); !logged {
			l.Warn(ctx, warning, logger_domain.String("endpoint", endpoint.target))
		}
	}

	conn, err := grpc.NewClient(endpoint.target, buildGrpcOptions(config, endpoint.plaintext)...)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create gRPC connection to '%s': %w", config.Endpoint, err)
	}
	exporter, err := newExporter(ctx, conn)
	if err != nil {
		return nil, nil, errors.Join(err, conn.Close())
	}
	return exporter, conn, nil
}

// createGrpcTraceExporter creates an OTLP trace exporter that uses gRPC.
//
// Takes config (driver_handlers.OtelSetupConfig) which specifies the OTLP endpoint and
// TLS settings.
//
// Returns any which is the trace exporter.
// Returns io.Closer which is the gRPC connection to close on shutdown.
// Returns error when the gRPC connection or exporter cannot be created.
func createGrpcTraceExporter(ctx context.Context, config driver_handlers.OtelSetupConfig) (any, io.Closer, error) {
	return createGrpcExporter(ctx, config, func(ctx context.Context, conn *grpc.ClientConn) (any, error) {
		return otlptracegrpc.New(ctx, otlptracegrpc.WithGRPCConn(conn))
	})
}

// createGrpcMetricExporter creates an OTLP metric exporter using gRPC.
//
// Takes config (driver_handlers.OtelSetupConfig) which specifies the OTLP endpoint and
// TLS settings.
//
// Returns any which is the metric exporter.
// Returns io.Closer which is the gRPC connection to close on shutdown.
// Returns error when the gRPC connection or exporter cannot be created.
func createGrpcMetricExporter(ctx context.Context, config driver_handlers.OtelSetupConfig) (any, io.Closer, error) {
	return createGrpcExporter(ctx, config, func(ctx context.Context, conn *grpc.ClientConn) (any, error) {
		return otlpmetricgrpc.New(ctx, otlpmetricgrpc.WithGRPCConn(conn))
	})
}

// parseGrpcEndpoint converts the OTLP endpoint to a gRPC dial target.
//
// HTTP selects plaintext. HTTPS and bare hosts select TLS. A trailing slash is allowed.
//
// Takes endpoint (string) which supplies the configured collector address.
//
// Returns grpcEndpoint which holds the dial target and transport settings.
// Returns error when the URL is invalid, the host is missing or the address contains an
// unsupported scheme, non-root path, query or fragment.
func parseGrpcEndpoint(endpoint string) (grpcEndpoint, error) {
	schemeless := !strings.Contains(endpoint, "://")
	fullURL := endpoint
	if schemeless {
		fullURL = "https://" + endpoint
	}

	parsed, err := url.Parse(fullURL)
	if err != nil {
		return grpcEndpoint{}, fmt.Errorf("%w %q: %w", errInvalidEndpoint, endpoint, err)
	}

	var plaintext bool
	switch strings.ToLower(parsed.Scheme) {
	case "http":
		plaintext = true
	case "https":
		plaintext = false
	default:
		return grpcEndpoint{}, fmt.Errorf("%w: %q", errUnsupportedScheme, parsed.Scheme)
	}

	if parsed.Host == "" {
		return grpcEndpoint{}, fmt.Errorf("%w %q: missing host", errInvalidEndpoint, endpoint)
	}
	if strings.TrimSuffix(parsed.Path, "/") != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return grpcEndpoint{}, fmt.Errorf("%w: %q", errEndpointHasPath, endpoint)
	}

	return grpcEndpoint{target: parsed.Host, plaintext: plaintext, schemeless: schemeless}, nil
}

// transportWarnings lists the warnings to log for a risky transport setup.
//
// Takes config (driver_handlers.OtelSetupConfig) which provides the headers and the
// TLSInsecure flag.
// Takes endpoint (grpcEndpoint) which is the parsed endpoint.
//
// Returns []string which holds one message per risk found, or nil when there is none.
func transportWarnings(config driver_handlers.OtelSetupConfig, endpoint grpcEndpoint) []string {
	var warnings []string
	if endpoint.plaintext && len(config.Headers) > 0 {
		warnings = append(warnings, warnHeadersOverPlaintext)
	}
	if config.TLSInsecure && endpoint.schemeless {
		warnings = append(warnings, warnInsecureTLSWithoutScheme)
	}
	return warnings
}

// grpcTLSConfig builds the TLS client configuration for a TLS connection.
//
// Takes config (driver_handlers.OtelSetupConfig) which provides the TLSInsecure flag.
//
// Returns *tls.Config which verifies the server certificate unless TLSInsecure is set.
func grpcTLSConfig(config driver_handlers.OtelSetupConfig) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: config.TLSInsecure, //nolint:gosec // only when requested via WithOTLPInsecureTLS
	}
}

// buildGrpcOptions builds gRPC dial options from OTLP settings.
//
// Takes config (driver_handlers.OtelSetupConfig) which specifies TLS and header settings.
// Takes plaintext (bool) which selects a connection without TLS.
//
// Returns []grpc.DialOption which contains the configured dial options.
func buildGrpcOptions(config driver_handlers.OtelSetupConfig, plaintext bool) []grpc.DialOption {
	var grpcOpts []grpc.DialOption
	if plaintext {
		grpcOpts = append(grpcOpts, grpc.WithTransportCredentials(insecure.NewCredentials()))
	} else {
		grpcOpts = append(grpcOpts, grpc.WithTransportCredentials(credentials.NewTLS(grpcTLSConfig(config))))
	}
	if len(config.Headers) > 0 {
		grpcOpts = append(grpcOpts, grpc.WithPerRPCCredentials(grpcMetadataCreds{
			md:         metadata.New(config.Headers),
			requireTLS: !plaintext,
		}))
	}
	return grpcOpts
}
