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

package bootstrap

import (
	"slices"
	"strconv"
	"time"

	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/logger/logger_dto"
)

// CaptchaOptions sets the hmac_challenge secret and the default captcha score threshold.
//
// Cloud providers (Turnstile, reCAPTCHA v3, hCaptcha) are built by the caller with their
// own Config, which carries their site key and secret key, and registered via
// WithCaptchaProvider. These options never reach them.
type CaptchaOptions struct {
	// SecretKey is the HMAC secret of the built-in hmac_challenge provider, selected with
	// the captchaProvider config key.
	//
	// When it is empty, a persisted or generated secret is used. Cloud providers take their
	// secret key from their own Config.
	SecretKey string

	// ScoreThreshold is the minimum acceptable score, from 0 to 1, for score-based providers
	// such as reCAPTCHA v3.
	//
	// Zero means the provider's default threshold applies, and a value outside the range
	// fails start-up.
	ScoreThreshold float64
}

// WithPublicDomain sets the public domain used for CORS allowed origins and absolute
// URLs. Empty string allows all origins.
//
// Takes domain (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithPublicDomain(domain string) Option {
	return func(c *Container) {
		c.ensureOverrides().Network.PublicDomain = new(domain)
	}
}

// WithForceHTTPS makes the site HTTPS-only. Plain HTTP requests are redirected to the
// same URL over HTTPS (301 for GET and HEAD, 308 for other methods).
//
// The option also sends HSTS, allows only https origins through CORS and marks the CSRF
// cookie Secure. Requests count as HTTPS when they arrive over TLS or when a reverse
// proxy reports https through X-Forwarded-Proto, Forwarded or X-Forwarded-Ssl. When
// WithTrustedProxies is set, those headers count only on connections from a trusted
// proxy, and otherwise they count from any peer. Enabling TLS on the server implies the
// same behaviour.
//
// Takes enabled (bool) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithForceHTTPS(enabled bool) Option {
	return func(c *Container) {
		c.ensureOverrides().Network.ForceHTTPS = new(enabled)
	}
}

// WithRequestTimeout sets the maximum duration for dynamic HTTP requests (pages,
// partials, actions). Zero disables the timeout middleware.
//
// Takes d (time.Duration) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithRequestTimeout(d time.Duration) Option {
	return func(c *Container) {
		c.ensureOverrides().Network.RequestTimeoutSeconds = new(int(d.Seconds()))
	}
}

// WithMaxConcurrentRequests sets the maximum number of in-flight requests the server will
// process simultaneously. Zero disables the concurrency limit.
//
// Takes n (int) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithMaxConcurrentRequests(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Network.MaxConcurrentRequests = new(n)
	}
}

// WithActionMaxBodyBytes sets the maximum size in bytes for action request bodies.
//
// Takes n (int64) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithActionMaxBodyBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Network.ActionMaxBodyBytes = new(n)
	}
}

// WithMaxActionQueryArguments limits query parameters for GET and HEAD actions.
//
// The default is 1000 name=value pairs. Requests over the limit receive HTTP 400 with the
// code TOO_MANY_QUERY_ARGUMENTS.
//
// Takes n (int) which sets the limit and must be positive.
//
// Returns Option which applies the query limit.
func WithMaxActionQueryArguments(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Network.MaxActionQueryArguments = new(n)
	}
}

// WithMaxMultipartFormBytes sets the maximum in-memory size for multipart form data.
// Files exceeding this limit are stored in temporary files on disk.
//
// Takes n (int64) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithMaxMultipartFormBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Network.MaxMultipartFormBytes = new(n)
	}
}

// WithDefaultMaxSSEDuration sets the maximum lifetime for SSE connections that do not
// specify their own limit. Zero means unlimited.
//
// Takes d (time.Duration) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithDefaultMaxSSEDuration(d time.Duration) Option {
	return func(c *Container) {
		c.ensureOverrides().Network.DefaultMaxSSEDurationSeconds = new(int(d.Seconds()))
	}
}

// WithAutoNextPort enables automatic port selection when the configured port is already
// in use. Applies to the main HTTP server.
//
// Takes enabled (bool) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithAutoNextPort(enabled bool) Option {
	return func(c *Container) {
		c.ensureOverrides().Network.AutoNextPort = new(enabled)
	}
}

// WithBindAddress sets the network address the main HTTP server binds to. Empty, the
// default, binds every interface; 127.0.0.1 keeps a development server off the network.
//
// Takes address (string) which is the address to bind to.
//
// Returns Option which applies the setting to the container.
func WithBindAddress(address string) Option {
	return func(c *Container) {
		c.ensureOverrides().Network.BindAddress = new(address)
	}
}

// WithEncryptionKey sets the base64-encoded 32-byte (256-bit) encryption key used by the
// default local AES-GCM crypto provider. In production prefer loading this from a secret
// manager rather than hard-coding.
//
// Takes key (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithEncryptionKey(key string) Option {
	return func(c *Container) {
		c.ensureOverrides().Security.EncryptionKey = new(key)
	}
}

// WithDataKeyCacheTTL configures how long decrypted data keys are cached for KMS
// providers. Zero disables caching.
//
// Takes d (time.Duration) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithDataKeyCacheTTL(d time.Duration) Option {
	return func(c *Container) {
		c.ensureOverrides().Security.DataKeyCacheTTL = new(d)
	}
}

// WithDataKeyCacheMaxSize sets the maximum number of cached data keys.
//
// Takes n (int) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithDataKeyCacheMaxSize(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Security.DataKeyCacheMaxSize = new(n)
	}
}

// WithSecurityHeaders sets the HTTP security header policy. Pass a fully populated
// config.SecurityHeadersConfig; unset (nil) fields fall back to secure-by-default values.
//
// Takes headers (config.SecurityHeadersConfig) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithSecurityHeaders(headers config.SecurityHeadersConfig) Option {
	return func(c *Container) {
		c.ensureOverrides().Security.Headers = headers
	}
}

// WithCookieSecurity sets the secure cookie defaults applied to all cookies the framework
// writes.
//
// Takes cookies (config.CookieSecurityConfig) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithCookieSecurity(cookies config.CookieSecurityConfig) Option {
	return func(c *Container) {
		c.ensureOverrides().Security.Cookies = cookies
	}
}

// WithRateLimit sets the request rate limiting configuration.
//
// Disabled by default. Pass Enabled=true to activate. When deployed behind a reverse
// proxy, set TrustedProxies to extract real client IPs from forwarding headers instead of
// rate-limiting the proxy itself.
//
// Takes rl (config.RateLimitConfig) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithRateLimit(rl config.RateLimitConfig) Option {
	return func(c *Container) {
		c.ensureOverrides().Security.RateLimit = rl
	}
}

// WithSandbox configures filesystem sandboxing for Piko internals. Sandboxing uses Go
// 1.24's os.Root for kernel-level path traversal protection.
//
// Takes s (config.SandboxConfig) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithSandbox(s config.SandboxConfig) Option {
	return func(c *Container) {
		c.ensureOverrides().Security.Sandbox = s
	}
}

// WithReporting configures the Reporting-Endpoints HTTP header used for CSP violation
// reports and other reporting APIs. Disabled by default.
//
// Takes r (config.ReportingConfig) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithReporting(r config.ReportingConfig) Option {
	return func(c *Container) {
		c.ensureOverrides().Security.Reporting = r
	}
}

// WithCaptcha sets the hmac_challenge secret and the default threshold for score-based
// captcha providers.
//
// Cloud providers use the keys supplied to WithCaptchaProvider through their own Config.
//
// Takes opts (CaptchaOptions) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithCaptcha(opts CaptchaOptions) Option {
	return func(c *Container) {
		ov := c.ensureOverrides()
		ov.Security.CaptchaSecretKey = new(opts.SecretKey)
		if opts.ScoreThreshold != 0 {
			ov.Security.CaptchaScoreThreshold = new(opts.ScoreThreshold)
		}
	}
}

// SpamDetectionOptions configures the built-in spam detection rules engine.
type SpamDetectionOptions struct {
	// BlocklistPatterns lists regular expressions for the built-in blocklist rule. A field
	// that matches any of them scores as spam.
	//
	// An invalid pattern fails service creation.
	BlocklistPatterns []string

	// ScoreThreshold is the composite score, from 0 to 1, at or above which a submission is
	// rejected. Zero keeps the default of 0.7, and a value outside the range fails start-up.
	//
	// It also applies when detectors are registered with WithSpamDetector.
	ScoreThreshold float64

	// Enabled turns on the built-in detectors. It has no effect when detectors are
	// registered with WithSpamDetector, because those replace the built-in set.
	Enabled bool
}

// WithSpamDetection configures the built-in spam detection rules engine that checks
// actions implementing SpamProtected.
//
// Takes opts (SpamDetectionOptions) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithSpamDetection(opts SpamDetectionOptions) Option {
	return func(c *Container) {
		ov := c.ensureOverrides()
		ov.Security.SpamDetectEnabled = new(opts.Enabled)
		if opts.ScoreThreshold != 0 {
			ov.Security.SpamDetectScoreThreshold = new(opts.ScoreThreshold)
		}
		if len(opts.BlocklistPatterns) > 0 {
			ov.Security.SpamDetectBlocklistPatterns = append([]string(nil), opts.BlocklistPatterns...)
		}
	}
}

// WithAWSKMS configures AWS Key Management Service settings. Used only when the crypto
// provider is "aws_kms".
//
// Takes k (config.AWSKMSConfig) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithAWSKMS(k config.AWSKMSConfig) Option {
	return func(c *Container) {
		c.ensureOverrides().Security.AWSKMS = k
	}
}

// WithGCPKMS configures Google Cloud KMS settings. Used only when the crypto provider is
// "gcp_kms".
//
// Takes k (config.GCPKMSConfig) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithGCPKMS(k config.GCPKMSConfig) Option {
	return func(c *Container) {
		c.ensureOverrides().Security.GCPKMS = k
	}
}

// WithDeprecatedKeyIDs lists key IDs that remain valid for decryption but are not used
// for new encryption. Supports gradual key rotation.
//
// Takes ids (...string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithDeprecatedKeyIDs(ids ...string) Option {
	return func(c *Container) {
		c.ensureOverrides().Security.DeprecatedKeyIDs = ids
	}
}

// WithActiveKeyID names the key that a crypto provider registered with WithCryptoProvider
// uses for new encryptions. Without it, the provider uses the key from its own
// configuration.
//
// Takes keyID (string) which is the provider's key identifier, such as a KMS key ID, ARN
// or alias.
//
// Returns Option which the bootstrap consumes when applied.
func WithActiveKeyID(keyID string) Option {
	return func(c *Container) {
		c.ensureOverrides().Security.ActiveKeyID = new(keyID)
	}
}

// WithLogLevel sets the application log level.
//
// The PIKO_LOG_LEVEL environment variable, when set, provides the default level.
// WithLogLevel overrides it. Logs emitted before options apply (the init-time bootstrap
// logger) follow PIKO_LOG_LEVEL alone.
//
// Takes level (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithLogLevel(level string) Option {
	return func(c *Container) {
		c.ensureOverrides().Logger.Level = level
	}
}

// WithLogger replaces the entire logger configuration.
//
// Takes cfg (logger_dto.Config) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithLogger(cfg logger_dto.Config) Option {
	return func(c *Container) {
		c.ensureOverrides().Logger = cfg
	}
}

// WithDatabaseDriver selects the database backend. Valid values: "sqlite" (default),
// "postgres", "d1".
//
// Takes driver (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithDatabaseDriver(driver string) Option {
	return func(c *Container) {
		c.ensureOverrides().Database.Driver = new(driver)
	}
}

// WithPostgresURL sets the PostgreSQL connection URL. Required when the driver is
// "postgres".
//
// Takes url (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithPostgresURL(url string) Option {
	return func(c *Container) {
		c.ensureOverrides().Database.Postgres.URL = new(url)
	}
}

// WithPostgresMaxConns sets the maximum number of connections in the PostgreSQL pool.
//
// Takes n (int32) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithPostgresMaxConns(n int32) Option {
	return func(c *Container) {
		c.ensureOverrides().Database.Postgres.MaxConns = new(n)
	}
}

// WithPostgresMinConns sets the minimum number of connections held in the PostgreSQL
// pool.
//
// Takes n (int32) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithPostgresMinConns(n int32) Option {
	return func(c *Container) {
		c.ensureOverrides().Database.Postgres.MinConns = new(n)
	}
}

// WithD1APIToken sets the Cloudflare API token used for D1 access. Required when the
// driver is "d1".
//
// Takes token (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithD1APIToken(token string) Option {
	return func(c *Container) {
		c.ensureOverrides().Database.D1.APIToken = new(token)
	}
}

// WithD1AccountID sets the Cloudflare account ID for D1 access.
//
// Takes id (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithD1AccountID(id string) Option {
	return func(c *Container) {
		c.ensureOverrides().Database.D1.AccountID = new(id)
	}
}

// WithD1DatabaseID sets the D1 database UUID.
//
// Takes id (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithD1DatabaseID(id string) Option {
	return func(c *Container) {
		c.ensureOverrides().Database.D1.DatabaseID = new(id)
	}
}

// WithOTLP replaces the entire OpenTelemetry Protocol exporter configuration. Use this
// when you want to set multiple OTLP fields at once; otherwise the per-field WithOTLP*
// options below are more ergonomic.
//
// Takes o (config.OtlpConfig) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithOTLP(o config.OtlpConfig) Option {
	return func(c *Container) {
		c.ensureOverrides().Otlp = o
	}
}

// WithOTLPEnabled controls whether OTLP exporting is active.
//
// Takes enabled (bool) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithOTLPEnabled(enabled bool) Option {
	return func(c *Container) {
		c.ensureOverrides().Otlp.Enabled = new(enabled)
	}
}

// WithOTLPEndpoint sets the OTLP collector endpoint (e.g. "localhost:4317").
//
// Takes endpoint (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithOTLPEndpoint(endpoint string) Option {
	return func(c *Container) {
		c.ensureOverrides().Otlp.Endpoint = new(endpoint)
	}
}

// WithOTLPProtocol sets the OTLP transport protocol. Valid values: "grpc", "http",
// "https".
//
// Takes protocol (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithOTLPProtocol(protocol string) Option {
	return func(c *Container) {
		c.ensureOverrides().Otlp.Protocol = new(protocol)
	}
}

// WithOTLPTraceSampleRate sets the fraction of traces to sample (0.0 to 1.0). Applies
// regardless of whether OTLP export is enabled.
//
// Takes rate (float64) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithOTLPTraceSampleRate(rate float64) Option {
	return func(c *Container) {
		c.ensureOverrides().Otlp.TraceSampleRate = new(rate)
	}
}

// WithOTLPHeaders sets the HTTP headers sent with OTLP requests. Useful for adding
// authentication headers to managed collectors.
//
// Takes headers (map[string]string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithOTLPHeaders(headers map[string]string) Option {
	return func(c *Container) {
		c.ensureOverrides().Otlp.Headers = headers
	}
}

// WithOTLPInsecureTLS controls whether TLS certificate verification is skipped for the
// OTLP connection, and defaults to false.
//
// The connection still uses TLS, so this suits collectors with self-signed certificates
// in test environments. For a plaintext connection, for example to a local collector, use
// an "http://" endpoint with WithOTLPEndpoint instead.
//
// Takes insecure (bool) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithOTLPInsecureTLS(insecure bool) Option {
	return func(c *Container) {
		c.ensureOverrides().Otlp.TLS.Insecure = new(insecure)
	}
}

// WithHealthEnabled controls whether the health probe server starts.
//
// Takes enabled (bool) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithHealthEnabled(enabled bool) Option {
	return func(c *Container) {
		c.ensureOverrides().HealthProbe.Enabled = new(enabled)
	}
}

// WithHealthBindAddress sets the network address to bind the health probe server to.
//
// Use "0.0.0.0" to expose externally (e.g. for Docker health checks). The default is
// "127.0.0.1".
//
// Takes addr (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithHealthBindAddress(addr string) Option {
	return func(c *Container) {
		c.ensureOverrides().HealthProbe.BindAddress = new(addr)
	}
}

// WithHealthMetricsEnabled controls whether the Prometheus metrics endpoint is exposed on
// the health probe server.
//
// Takes enabled (bool) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithHealthMetricsEnabled(enabled bool) Option {
	return func(c *Container) {
		c.ensureOverrides().HealthProbe.MetricsEnabled = new(enabled)
	}
}

// WithHealthMetricsPath sets the URL path for the Prometheus metrics endpoint.
//
// Takes path (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithHealthMetricsPath(path string) Option {
	return func(c *Container) {
		c.ensureOverrides().HealthProbe.MetricsPath = new(path)
	}
}

// WithHealthLivePath sets the URL path for the liveness probe endpoint.
//
// Takes path (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithHealthLivePath(path string) Option {
	return func(c *Container) {
		c.ensureOverrides().HealthProbe.LivePath = new(path)
	}
}

// WithHealthReadyPath sets the URL path for the readiness probe endpoint.
//
// Takes path (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithHealthReadyPath(path string) Option {
	return func(c *Container) {
		c.ensureOverrides().HealthProbe.ReadyPath = new(path)
	}
}

// WithHealthCheckTimeout sets the maximum time for each individual health check.
//
// Takes d (time.Duration) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithHealthCheckTimeout(d time.Duration) Option {
	return func(c *Container) {
		c.ensureOverrides().HealthProbe.CheckTimeoutSeconds = new(int(d.Seconds()))
	}
}

// WithHealthAutoNextPort enables automatic port selection for the health probe server
// when the configured port is already in use.
//
// Takes enabled (bool) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithHealthAutoNextPort(enabled bool) Option {
	return func(c *Container) {
		c.ensureOverrides().HealthProbe.AutoNextPort = new(enabled)
	}
}

// WithHealthProbePort sets the port for the health probe server.
//
// Takes port (int) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithHealthProbePort(port int) Option {
	return func(c *Container) {
		c.ensureOverrides().HealthProbe.Port = new(strconv.Itoa(port))
	}
}

// WithBaseDir sets the root directory of the website project.
//
// Takes dir (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithBaseDir(dir string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.BaseDir = new(dir)
	}
}

// WithComponentsSourceDir sets the directory for .pkc/.sfc component files.
//
// Takes dir (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithComponentsSourceDir(dir string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.ComponentsSourceDir = new(dir)
	}
}

// WithPagesSourceDir sets the directory for page definition files.
//
// Takes dir (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithPagesSourceDir(dir string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.PagesSourceDir = new(dir)
	}
}

// WithPartialsSourceDir sets the directory for partial definition files.
//
// Takes dir (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithPartialsSourceDir(dir string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.PartialsSourceDir = new(dir)
	}
}

// WithEmailsSourceDir sets the directory for email template source files.
//
// Takes dir (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithEmailsSourceDir(dir string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.EmailsSourceDir = new(dir)
	}
}

// WithPdfsSourceDir sets the directory for PDF template source files.
//
// Takes dir (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithPdfsSourceDir(dir string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.PdfsSourceDir = new(dir)
	}
}

// WithE2ESourceDir sets the directory for E2E test pages and partials. Only scanned when
// E2E mode is enabled.
//
// Takes dir (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithE2ESourceDir(dir string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.E2ESourceDir = new(dir)
	}
}

// WithAssetsSourceDir sets the directory for asset files.
//
// Takes dir (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithAssetsSourceDir(dir string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.AssetsSourceDir = new(dir)
	}
}

// WithSVGProjectRoots sets the directories, relative to the base directory, that the
// build scans for the SVGs a fully dynamic piko:svg :src may name.
//
// An SVG inside these directories is inlined at build time; one outside them falls back
// to a runtime lookup, which in a production build only finds SVGs under the asset and
// component source directories. With no roots set, the asset source directory is scanned.
// Each call replaces the roots set before it.
//
// Takes roots (...string) which lists the directories to scan.
//
// Returns Option which the bootstrap consumes when applied.
func WithSVGProjectRoots(roots ...string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.SVGProjectRoots = slices.Clone(roots)
	}
}

// WithMaxPageBodyBytes sets the size limit for a rendered page body.
//
// A body that exceeds the limit fails the request. The default is 256 MiB.
//
// Takes limit (int) which is the cap in bytes.
//
// Returns Option which the bootstrap consumes when applied.
func WithMaxPageBodyBytes(limit int) Option {
	return func(c *Container) {
		c.ensureOverrides().Network.MaxPageBodyBytes = new(limit)
	}
}

// WithSchemasSourceDir sets the directory of Periwinkle schema (.pwk) files.
//
// Takes dir (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithSchemasSourceDir(dir string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.SchemasSourceDir = new(dir)
	}
}

// WithI18nSourceDir sets the directory containing locale and translation JSON files.
//
// Takes dir (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithI18nSourceDir(dir string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.I18nSourceDir = new(dir)
	}
}

// WithBaseServePath sets the URL path prefix for serving pages.
//
// Takes path (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithBaseServePath(path string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.BaseServePath = new(path)
	}
}

// WithPartialServePath sets the URL path prefix for serving partials.
//
// Takes path (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithPartialServePath(path string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.PartialServePath = new(path)
	}
}

// WithActionServePath sets the URL path prefix for server actions.
//
// Takes path (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithActionServePath(path string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.ActionServePath = new(path)
	}
}

// WithActionCompression compresses action responses when the client accepts gzip or
// brotli. Enabled by default; streaming responses are never compressed.
//
// Takes enabled (bool) which turns action response compression on or off.
//
// Returns Option which configures action response compression.
func WithActionCompression(enabled bool) Option {
	return func(c *Container) {
		c.ensureOverrides().Network.ActionCompression = new(enabled)
	}
}

// WithMaxParallelBatchWorkers bounds how many entries of one parallel action batch run at
// once. A batch asks for parallelism; this decides how much of it the server will give.
//
// Takes workers (int) which is the bound; 0 restores the default.
//
// Returns Option which configures the parallel batch bound.
func WithMaxParallelBatchWorkers(workers int) Option {
	return func(c *Container) {
		c.ensureOverrides().Network.MaxParallelBatchWorkers = new(workers)
	}
}

// WithLibServePath sets the URL path prefix for serving internal library files.
//
// Takes path (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithLibServePath(path string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.LibServePath = new(path)
	}
}

// WithDistServePath sets the URL path prefix for serving frontend distribution files.
//
// Takes path (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithDistServePath(path string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.DistServePath = new(path)
	}
}

// WithArtefactServePath sets the URL path prefix for serving compiled assets.
//
// Takes path (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithArtefactServePath(path string) Option {
	return func(c *Container) {
		c.ensureOverrides().Paths.ArtefactServePath = new(path)
	}
}

// WithDefaultServeMode selects the default page serving mode. Valid values: "preview"
// (dynamic) or "render" (static).
//
// Takes mode (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithDefaultServeMode(mode string) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.DefaultServeMode = new(mode)
	}
}

// WithStoragePresign replaces the entire presigned URL configuration.
//
// Takes p (config.StoragePresignConfig) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithStoragePresign(p config.StoragePresignConfig) Option {
	return func(c *Container) {
		c.ensureOverrides().Storage.Presign = p
	}
}

// WithStoragePresignSecret sets the HMAC secret for signing presign tokens.
//
// The secret must be at least 32 bytes. For multi-instance deployments, set this so all
// instances share the same secret.
//
// Takes secret (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithStoragePresignSecret(secret string) Option {
	return func(c *Container) {
		c.ensureOverrides().Storage.Presign.Secret = new(secret)
	}
}

// WithStoragePresignDefaultExpiry sets the default validity duration for presigned URLs.
//
// Takes d (time.Duration) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithStoragePresignDefaultExpiry(d time.Duration) Option {
	return func(c *Container) {
		c.ensureOverrides().Storage.Presign.DefaultExpiry = new(d)
	}
}

// WithStoragePresignMaxExpiry sets the maximum validity duration for presigned URLs.
//
// Takes d (time.Duration) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithStoragePresignMaxExpiry(d time.Duration) Option {
	return func(c *Container) {
		c.ensureOverrides().Storage.Presign.MaxExpiry = new(d)
	}
}

// WithStoragePresignDefaultMaxSize sets the default maximum upload size in bytes.
//
// Takes size (int64) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithStoragePresignDefaultMaxSize(size int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Storage.Presign.DefaultMaxSize = new(size)
	}
}

// WithStoragePresignMaxMaxSize sets the absolute maximum upload size in bytes.
//
// Takes size (int64) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithStoragePresignMaxMaxSize(size int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Storage.Presign.MaxMaxSize = new(size)
	}
}

// WithStoragePresignRateLimit sets the per-IP rate limit for presigned upload requests,
// in requests per minute. Zero disables rate limiting.
//
// Takes rpm (int) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithStoragePresignRateLimit(rpm int) Option {
	return func(c *Container) {
		c.ensureOverrides().Storage.Presign.RateLimitPerMinute = new(rpm)
	}
}

// WithI18nDefaultLocale sets the default locale used for internationalisation when a
// translation is missing or no locale is selected.
//
// Takes locale (string) which is the value to apply.
//
// Returns Option which the bootstrap consumes when applied.
func WithI18nDefaultLocale(locale string) Option {
	return func(c *Container) {
		c.ensureOverrides().I18nDefaultLocale = new(locale)
	}
}

// WithCSSImportMaxDepth sets how deep a chain of CSS @import rules may nest before the
// build fails.
//
// Takes n (int) which is the maximum nesting depth.
//
// Returns Option which the bootstrap consumes when applied.
func WithCSSImportMaxDepth(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.CSSImportMaxDepth = new(n)
	}
}

// WithCoordinatorShutdownTimeout bounds how long shutdown waits for the build
// coordinator's cancelled builds and pending annotation cache writes, together.
//
// Takes timeout (time.Duration) which is the bound, rounded down to whole seconds.
//
// Returns Option which applies the setting.
func WithCoordinatorShutdownTimeout(timeout time.Duration) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.CoordinatorShutdownTimeout = new(int(timeout / time.Second))
	}
}

// WithPageOutputMaxRecords limits the number of page outputs retained for reuse.
//
// Pages beyond the limit are regenerated on the next build.
//
// Takes n (int) which is the maximum number of records.
//
// Returns Option which applies the setting.
func WithPageOutputMaxRecords(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.PageOutputMaxRecords = new(n)
	}
}

// WithGenerationCommitMaxFiles rejects a generation that replaces too many files before
// writing any of them.
//
// Takes n (int) which is the maximum number of files.
//
// Returns Option which applies the setting.
func WithGenerationCommitMaxFiles(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.GenerationCommitMaxFiles = new(n)
	}
}

// WithClientScriptCompileMemoBytes bounds the compiled client scripts the build remembers
// between builds.
//
// Takes n (int) which is the bound in bytes.
//
// Returns Option which applies the setting.
func WithClientScriptCompileMemoBytes(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.ClientScriptCompileMemoBytes = new(n)
	}
}

// WithGenerationCommitMaxJournalBytes rejects a generation whose commit journal would be
// larger than the bound before replacing any file.
//
// Takes n (int64) which is the maximum journal size in bytes.
//
// Returns Option which applies the setting.
func WithGenerationCommitMaxJournalBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.GenerationCommitMaxJournalBytes = new(n)
	}
}

// WithGenerationMaxStagedBytes bounds the file and client script content one generation
// may stage.
//
// Takes n (int64) which is the bound in bytes.
//
// Returns Option which applies the setting.
func WithGenerationMaxStagedBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.GenerationMaxStagedBytes = new(n)
	}
}

// WithPageOutputMaxFileBytes bounds the size of a generated file the page output ledger
// hashes for reuse.
//
// Takes n (int64) which is the bound in bytes.
//
// Returns Option which applies the setting.
func WithPageOutputMaxFileBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.PageOutputMaxFileBytes = new(n)
	}
}

// WithManifestMaxBytes limits the size of the manifest file the server will load.
//
// Takes n (int) which is the maximum size in bytes.
//
// Returns Option which applies the setting.
func WithManifestMaxBytes(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.ManifestMaxBytes = new(n)
	}
}

// WithASTCacheMaxFrameBytes limits the size of a template AST frame before compression.
//
// Takes n (int64) which is the byte limit. Non-positive values use 256 MiB.
//
// Returns Option which sets the frame size limit.
func WithASTCacheMaxFrameBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.ASTCacheMaxFrameBytes = new(n)
	}
}

// WithASTCacheMaxPruneEntries limits how many entries the AST cache checks for stale
// temporary files at startup.
//
// Directories and current cache files do not count towards the limit.
//
// Takes n (int) which is the entry limit. Non-positive values use 100,000.
//
// Returns Option which sets the startup scan limit.
func WithASTCacheMaxPruneEntries(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.ASTCacheMaxPruneEntries = new(n)
	}
}

// WithASTCacheCompression controls compression of persisted template ASTs.
//
// Takes enabled (bool) which defaults to true.
//
// Returns Option which selects compressed or plain cache files.
func WithASTCacheCompression(enabled bool) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.ASTCacheCompression = new(enabled)
	}
}

// WithI18nManifestMaxBytes limits the size of the compiled translation manifest.
//
// Takes n (int64) which is the byte limit. Non-positive values use 64 MiB.
//
// Returns Option which sets the manifest size limit.
func WithI18nManifestMaxBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.I18nManifestMaxBytes = new(n)
	}
}

// WithI18nJSONFileMaxBytes limits the size of each JSON translation file.
//
// Takes n (int64) which is the byte limit. Non-positive values use 16 MiB.
//
// Returns Option which sets the file size limit.
func WithI18nJSONFileMaxBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.I18nJSONFileMaxBytes = new(n)
	}
}

// WithSearchIndexMaxBytes limits the encoded size of a search index.
//
// Takes n (int64) which is the byte limit. Non-positive values use 512 MiB.
//
// Returns Option which sets the index size limit.
func WithSearchIndexMaxBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.SearchIndexMaxBytes = new(n)
	}
}

// WithSearchIndexMaxRecords limits the combined number of records and posting entries
// in a search index.
//
// Takes n (int64) which is the combined limit. Non-positive values use 64,000,000.
//
// Returns Option which sets the record limit.
func WithSearchIndexMaxRecords(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.SearchIndexMaxRecords = new(n)
	}
}

// WithSearchIndexMaxStrings limits the number of strings in a search index.
//
// Takes n (int) which is the string count limit. Non-positive values use 16,000,000.
//
// Returns Option which sets the index string limit.
func WithSearchIndexMaxStrings(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.SearchIndexMaxStrings = new(n)
	}
}

// WithSearchMaxPrefixTerms limits how many terms one prefix lookup returns.
//
// Takes n (int) which is the term limit. Non-positive values use 1,000.
//
// Returns Option which sets the prefix lookup limit.
func WithSearchMaxPrefixTerms(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.SearchMaxPrefixTerms = new(n)
	}
}

// WithSearchMaxQueryBytes limits the size of a search query before analysis.
//
// Takes n (int) which is the byte limit. Non-positive values use 4,096.
//
// Returns Option which sets the query size limit.
func WithSearchMaxQueryBytes(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.SearchMaxQueryBytes = new(n)
	}
}

// WithSearchMaxQueryTerms limits the number of terms in an analysed search query.
//
// Takes n (int) which is the term limit. Non-positive values use 64.
//
// Returns Option which sets the query term limit.
func WithSearchMaxQueryTerms(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.SearchMaxQueryTerms = new(n)
	}
}

// WithCollectionMaxBytes limits the encoded size of a static collection.
//
// Takes n (int64) which is the byte limit. Non-positive values use 1 GiB.
//
// Returns Option which sets the collection size limit.
func WithCollectionMaxBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.CollectionMaxBytes = new(n)
	}
}

// WithCollectionMaxItems limits the number of items in a static collection.
//
// Takes n (int) which is the item limit. Non-positive values use 100,000.
//
// Returns Option which sets the collection item limit.
func WithCollectionMaxItems(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.CollectionMaxItems = new(n)
	}
}

// WithAnnotationCacheCompression controls compression of persisted annotation results.
//
// Takes enabled (bool) which overrides PIKO_ANNOTATION_CACHE_COMPRESSION and defaults
// to true.
//
// Returns Option which configures annotation cache writes.
func WithAnnotationCacheCompression(enabled bool) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.AnnotationCacheCompression = new(enabled)
	}
}

// WithAnnotationCacheMaxStringBytes limits each string in a persisted annotation entry.
//
// Takes n (int) which overrides PIKO_ANNOTATION_CACHE_MAX_STRING_BYTES. Non-positive
// values leave strings bounded only by the entry size.
//
// Returns Option which sets the per-string byte limit.
func WithAnnotationCacheMaxStringBytes(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.AnnotationCacheMaxStringBytes = new(n)
	}
}

// WithAnnotationCacheMaxDepth limits nesting in a persisted annotation entry.
//
// Takes n (int) which overrides PIKO_ANNOTATION_CACHE_MAX_DEPTH. Non-positive values
// use the default depth of 65.
//
// Returns Option which sets the nesting limit.
func WithAnnotationCacheMaxDepth(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.AnnotationCacheMaxDepth = new(n)
	}
}

// TaskDataLimits sets the size and complexity limits for stored task data.
//
// Non-positive fields use the defaults of 64 MiB per payload or result, 4 KiB per
// configuration, 128 levels of nesting and 1,048,576 values.
type TaskDataLimits struct {
	// MaxDataBytes limits the encoded size of each payload or result in the database.
	MaxDataBytes int64

	// MaxConfigBytes limits the encoded size of one task config.
	MaxConfigBytes int64

	// MaxDataDepth limits how deeply a payload or result may nest.
	MaxDataDepth int

	// MaxDataValues limits the number of values in a payload or result.
	MaxDataValues int
}

// WithTaskDataLimits limits stored task payloads, results and configurations.
//
// The database applies the byte limit to each payload and result separately.
// In the embedded log, WithPersistenceMaxRecordBytes limits the entire task record,
// including any rerun payload.
//
// Takes limits (TaskDataLimits) which overrides the defaults for positive fields.
//
// Returns Option which sets the task data limits.
func WithTaskDataLimits(limits TaskDataLimits) Option {
	return func(c *Container) {
		build := &c.ensureOverrides().Build
		build.TaskDataMaxBytes = new(limits.MaxDataBytes)
		build.TaskConfigMaxBytes = new(limits.MaxConfigBytes)
		build.TaskDataMaxDepth = new(limits.MaxDataDepth)
		build.TaskDataMaxValues = new(limits.MaxDataValues)
	}
}

// WithPersistenceMaxRecordBytes limits the size of each artefact or task record in the
// embedded persistence log.
//
// Takes n (int64) which is the byte limit. Non-positive values use 64 MiB.
//
// Returns Option which sets the record size limit.
func WithPersistenceMaxRecordBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.PersistenceMaxRecordBytes = new(n)
	}
}

// WithRegistryMetadataMaxBytes limits the size of each artefact metadata or profile
// settings frame in the registry.
//
// Takes n (int64) which is the byte limit. Non-positive values use 64 MiB.
//
// Returns Option which sets the registry metadata limit.
func WithRegistryMetadataMaxBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.RegistryMetadataMaxBytes = new(n)
	}
}

// WithStorageObjectMetadataMaxBytes limits the size of the metadata file stored
// alongside each object.
//
// Takes n (int64) which is the byte limit. Non-positive values use 1 MiB.
//
// Returns Option which sets the metadata size limit.
func WithStorageObjectMetadataMaxBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.StorageObjectMetadataMaxBytes = new(n)
	}
}

// WithStorageTransformerChainMaxBytes limits the encoded size of the transformer list
// for each stored object.
//
// Takes n (int64) which is the byte limit. Non-positive values use 16 KiB.
//
// Returns Option which sets the transformer list size limit.
func WithStorageTransformerChainMaxBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.StorageTransformerChainMaxBytes = new(n)
	}
}

// WithTypeLoadMaxExportEntryBytes limits the cached export data for one Go dependency
// package.
//
// Takes n (int64) which is the byte limit. Non-positive values use 256 MiB.
//
// Returns Option which sets the size limit per package.
func WithTypeLoadMaxExportEntryBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.TypeLoadMaxExportEntryBytes = new(n)
	}
}

// WithTypeCacheMaxBytes sets the total size the persisted Go type cache is kept under.
//
// Takes n (int) which is the maximum total size in bytes.
//
// Returns Option which applies the setting.
func WithTypeCacheMaxBytes(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.TypeCacheMaxBytes = new(n)
	}
}

// WithTypeCacheMaxEntriesPerModule sets how many persisted Go type cache entries are kept
// per module root.
//
// Takes n (int) which is the maximum number of entries.
//
// Returns Option which applies the setting.
func WithTypeCacheMaxEntriesPerModule(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.TypeCacheMaxEntriesPerModule = new(n)
	}
}

// WithTypeCacheMaxFileBytes sets the largest persisted Go type cache file read back.
//
// Takes n (int64) which is the maximum file size in bytes.
//
// Returns Option which applies the setting.
func WithTypeCacheMaxFileBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.TypeCacheMaxFileBytes = new(n)
	}
}

// WithTypeCacheCompression controls compression of the Go type and package export
// caches.
//
// Takes enabled (bool) which overrides PIKO_TYPE_CACHE_COMPRESSION and defaults to
// true.
//
// Returns Option which configures both caches.
func WithTypeCacheCompression(enabled bool) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.TypeCacheCompression = new(enabled)
	}
}

// WithTypeExportCacheMaxBytes sets the total size the Go dependency export data cache is
// kept under.
//
// Takes n (int64) which is the maximum total size in bytes.
//
// Returns Option which applies the setting.
func WithTypeExportCacheMaxBytes(n int64) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.TypeExportCacheMaxBytes = new(n)
	}
}

// WithTypeLoadGoListTimeout bounds how long one go list run may take while loading Go
// packages for type inspection.
//
// Takes timeout (time.Duration) which is the bound, rounded down to whole seconds.
//
// Returns Option which applies the setting.
func WithTypeLoadGoListTimeout(timeout time.Duration) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.TypeLoadGoListTimeout = new(int(timeout / time.Second))
	}
}

// WithTypeLoadMaxGoListOutputBytes bounds the JSON one go list run may write while
// loading Go packages for type inspection.
//
// Takes n (int) which is the bound in bytes.
//
// Returns Option which applies the setting.
func WithTypeLoadMaxGoListOutputBytes(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.TypeLoadMaxGoListOutputBytes = new(n)
	}
}

// WithTypeLoadWorkers bounds the goroutines that load Go packages concurrently for type
// inspection.
//
// Takes n (int) which is the maximum number of workers.
//
// Returns Option which applies the setting.
func WithTypeLoadWorkers(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.TypeLoadWorkers = new(n)
	}
}

// WithTypeLoadDisableListingCache makes every type load run go list instead of reusing a
// listing saved by an earlier load.
//
// Takes disable (bool) which turns the saved listing off when true.
//
// Returns Option which applies the setting.
func WithTypeLoadDisableListingCache(disable bool) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.TypeLoadDisableListingCache = new(disable)
	}
}

// WithCSSImportMaxBytes sets how much CSS one component may pull in through @import rules
// before the build fails.
//
// Takes n (int) which is the maximum total size in bytes.
//
// Returns Option which the bootstrap consumes when applied.
func WithCSSImportMaxBytes(n int) Option {
	return func(c *Container) {
		c.ensureOverrides().Build.CSSImportMaxBytes = new(n)
	}
}
