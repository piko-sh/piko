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

package piko

import (
	"context"
	"crypto/tls"
	"errors"
	goast "go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/capabilities"
	"piko.sh/piko/internal/config/config_domain"
	"piko.sh/piko/internal/crypto/crypto_domain"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/email/email_domain"
	"piko.sh/piko/internal/email/email_dto"
	"piko.sh/piko/internal/events/events_domain"
	"piko.sh/piko/internal/highlight/highlight_domain"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/image/image_domain"
	"piko.sh/piko/internal/llm/llm_domain"
	"piko.sh/piko/internal/markdown/markdown_domain"
	"piko.sh/piko/internal/monitoring/monitoring_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/pml/pml_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/internal/storage/storage_domain"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/internal/video/video_domain"
)

type stubHTTPServerProvider struct {
	name string
}

type stubCapabilityService struct{ capabilities.Service }

type stubEmailService struct{ email_domain.Service }

type stubCacheService struct {
	cache_domain.Service
	closed bool
}

type stubCryptoService struct {
	crypto_domain.CryptoServicePort
}

type stubImageService struct{ image_domain.Service }

type stubVideoService struct{ video_domain.Service }

type stubLLMService struct{ llm_domain.Service }

type stubStorageService struct{ storage_domain.Service }

type stubEventsProvider struct{ events_domain.Provider }

type stubHighlighter struct{ highlight_domain.Highlighter }

type stubMarkdownParser struct {
	markdown_domain.MarkdownParserPort
}

type stubStructValidator struct{ bootstrap.StructValidator }

type stubMetricsExporter struct {
	monitoring_domain.MetricsExporter
}

type stubSpanProcessor struct {
	monitoring_domain.SpanProcessor
}

type stubQueryObserver struct {
	monitoring_domain.QueryObserver
}

type staticConfigResolver struct {
	prefix string
	values map[string]string
}

type recordingJSONProvider struct {
	activations int
}

var (
	serviceTypeSuffixes = []string{"Service", "ServicePort", "Bus", "Provider", "Transformer", "Port", "Store"}
)

type serviceOverrideCase struct {
	apply func() (Option, any)
	get   func(t *testing.T, container *bootstrap.Container) any
}

var (
	nonResolvedServiceOptions = map[string]string{
		"WithAuthProvider":          "the auth provider is read per request, never resolved once and shared",
		"WithEmailDeadLetterQueue":  "the dead letter queue is a dependency of the email service, not a resolved service",
		"WithHTTPServerProvider":    "the HTTP server provider is consulted when the daemon starts, not resolved by a getter",
		"WithJSONProvider":          "the JSON provider is activated process-wide when the option is applied",
		"WithMarkdownParser":        "the markdown parser is a dependency of the collection service, not a resolved service",
		"WithSpamFeedbackStore":     "the feedback store is a dependency of the spam detect service, not a resolved service",
		"WithSystemStorageProvider": "a storage provider registers into the storage service, which has its own override",
	}
)

type stubEventBus struct{ orchestrator_domain.EventBus }

type stubRegistryService struct {
	registry_domain.RegistryService
}

type stubOrchestratorService struct {
	orchestrator_domain.OrchestratorService
}

type stubI18nService struct{ i18n_domain.Service }

type stubPMLTransformer struct{ pml_domain.Transformer }

func (p stubHTTPServerProvider) Name() string { return p.name }

func (p stubHTTPServerProvider) NewServerAdapter(daemon_domain.ServerOptions) daemon_domain.ServerAdapter {
	return nil
}

func (s *stubCacheService) Close(context.Context) error {
	s.closed = true
	return nil
}

func (*stubCryptoService) Close(context.Context) error { return nil }

func (*stubStorageService) Close(context.Context) error { return nil }

func (*stubLLMService) Close(context.Context) error { return nil }

func (*stubEventsProvider) Close() error { return nil }

func (*stubEventBus) Close(context.Context) error { return nil }

func TestFacadeEmissionAndRuntimeOptions(t *testing.T) {
	t.Parallel()

	t.Run("WithHTTPServerProvider forwards provider to container", func(t *testing.T) {
		t.Parallel()

		provider := stubHTTPServerProvider{name: "custom-http"}
		container := bootstrap.NewContainer(WithHTTPServerProvider(provider))
		assert.Equal(t, provider, container.GetHTTPServerProvider())
	})

	t.Run("WithOptimisationKinds forwards kind selection and validates unsupported passes", func(t *testing.T) {
		t.Parallel()

		valid := bootstrap.NewContainer(WithOptimisationKinds(PassPrerenderStaticSubtrees, ComponentPage))
		require.NoError(t, valid.ValidateProviderConfiguration())
		assert.True(t, valid.IsExperimentalPrerenderingEnabled())

		invalid := bootstrap.NewContainer(WithOptimisationKinds(PassDeduplicateStreamExpressions, ComponentPage))
		require.ErrorIs(t, invalid.ValidateProviderConfiguration(), bootstrap.ErrUnsupportedOptimisationKindsPass)
	})

	t.Run("WithDisabledPasses applies without error", func(t *testing.T) {
		t.Parallel()

		container := bootstrap.NewContainer(WithDisabledPasses(PassDeduplicateStreamExpressions, PassSpecialisePartials))
		require.NoError(t, container.ValidateProviderConfiguration())
	})

	t.Run("WithEmissionTarget applies without error", func(t *testing.T) {
		t.Parallel()

		container := bootstrap.NewContainer(WithEmissionTarget(TargetTree, ComponentPage, ComponentPartial))
		require.NoError(t, container.ValidateProviderConfiguration())
	})

	t.Run("WithRenderArenaRetainedBytes applies without error", func(t *testing.T) {
		t.Parallel()

		container := bootstrap.NewContainer(WithRenderArenaRetainedBytes(32 * 1024 * 1024))
		require.NoError(t, container.ValidateProviderConfiguration())
	})
}

func resolvedServerConfig(t *testing.T, opts ...Option) *bootstrap.ServerConfig {
	t.Helper()

	server := New(append([]Option{WithBaseDir(t.TempDir())}, opts...)...)
	require.NoError(t, server.Setup())
	t.Cleanup(server.Close)
	return server.Container.GetServerConfig()
}

func assertPointsTo[T any](t *testing.T, want T, got *T) {
	t.Helper()

	require.NotNil(t, got)
	assert.Equal(t, want, *got)
}

func TestServerConfigOptions_ResolveIntoTheServerConfig(t *testing.T) {
	testCases := []struct {
		name   string
		option Option
		check  func(t *testing.T, serverConfig *bootstrap.ServerConfig)
	}{
		{name: "WithPort", option: WithPort(4321), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "4321", c.Network.Port)
		}},
		{name: "WithPublicDomain", option: WithPublicDomain("example.com"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "example.com", c.Network.PublicDomain)
		}},
		{name: "WithForceHTTPS", option: WithForceHTTPS(true), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, true, c.Network.ForceHTTPS)
		}},
		{name: "WithRequestTimeout", option: WithRequestTimeout(45 * time.Second), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 45, c.Network.RequestTimeoutSeconds)
		}},
		{name: "WithMaxConcurrentRequests", option: WithMaxConcurrentRequests(77), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 77, c.Network.MaxConcurrentRequests)
		}},
		{name: "WithActionMaxBodyBytes", option: WithActionMaxBodyBytes(2048), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, int64(2048), c.Network.ActionMaxBodyBytes)
		}},
		{name: "WithMaxActionQueryArguments", option: WithMaxActionQueryArguments(12), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 12, c.Network.MaxActionQueryArguments)
		}},
		{name: "WithMaxMultipartFormBytes", option: WithMaxMultipartFormBytes(4096), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, int64(4096), c.Network.MaxMultipartFormBytes)
		}},
		{name: "WithDefaultMaxSSEDuration", option: WithDefaultMaxSSEDuration(2 * time.Minute), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 120, c.Network.DefaultMaxSSEDurationSeconds)
		}},
		{name: "WithAutoNextPort", option: WithAutoNextPort(true), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, true, c.Network.AutoNextPort)
		}},
		{name: "WithBindAddress", option: WithBindAddress("127.0.0.1"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "127.0.0.1", c.Network.BindAddress)
		}},
		{name: "WithMaxPageBodyBytes", option: WithMaxPageBodyBytes(9000), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 9000, c.Network.MaxPageBodyBytes)
		}},
		{name: "WithActionCompression", option: WithActionCompression(false), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, false, c.Network.ActionCompression)
		}},
		{name: "WithMaxParallelBatchWorkers", option: WithMaxParallelBatchWorkers(3), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 3, c.Network.MaxParallelBatchWorkers)
		}},
		{name: "WithEncryptionKey", option: WithEncryptionKey("secret-key"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "secret-key", c.Security.EncryptionKey)
		}},
		{name: "WithDataKeyCacheTTL", option: WithDataKeyCacheTTL(7 * time.Minute), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 7*time.Minute, c.Security.DataKeyCacheTTL)
		}},
		{name: "WithDataKeyCacheMaxSize", option: WithDataKeyCacheMaxSize(55), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 55, c.Security.DataKeyCacheMaxSize)
		}},
		{name: "WithSecurityHeaders", option: WithSecurityHeaders(SecurityHeadersConfig{XFrameOptions: new("SAMEORIGIN")}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "SAMEORIGIN", c.Security.Headers.XFrameOptions)
		}},
		{name: "WithCookieSecurity", option: WithCookieSecurity(CookieSecurityConfig{DefaultSameSite: new("Strict")}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "Strict", c.Security.Cookies.DefaultSameSite)
		}},
		{name: "WithRateLimit", option: WithRateLimit(RateLimitConfig{Enabled: new(true)}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, true, c.Security.RateLimit.Enabled)
		}},
		{name: "WithTrustedProxies", option: WithTrustedProxies("10.0.0.0/8"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assert.Equal(t, []string{"10.0.0.0/8"}, c.Security.RateLimit.TrustedProxies)
		}},
		{name: "WithCloudflareEnabled", option: WithCloudflareEnabled(true), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, true, c.Security.RateLimit.CloudflareEnabled)
		}},
		{name: "WithRateLimitIPv6PrefixBits", option: WithRateLimitIPv6PrefixBits(56), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 56, c.Security.RateLimit.IPv6PrefixBits)
		}},
		{name: "WithRateLimitEnabled", option: WithRateLimitEnabled(false), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, false, c.Security.RateLimit.Enabled)
		}},
		{name: "WithCSRFSecFetchSiteEnforcement", option: WithCSRFSecFetchSiteEnforcement(false), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, false, c.Security.CSRF.SecFetchSiteEnforcement)
		}},
		{name: "WithSandbox", option: WithSandbox(SandboxConfig{Enabled: new(false)}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, false, c.Security.Sandbox.Enabled)
		}},
		{name: "WithReporting", option: WithReporting(ReportingConfig{Enabled: new(true)}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, true, c.Security.Reporting.Enabled)
		}},
		{name: "WithCaptcha", option: WithCaptcha(CaptchaOptions{SecretKey: "captcha-secret", ScoreThreshold: 0.7}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "captcha-secret", c.Security.CaptchaSecretKey)
			assertPointsTo(t, 0.7, c.Security.CaptchaScoreThreshold)
		}},
		{name: "WithSpamDetection", option: WithSpamDetection(SpamDetectionOptions{Enabled: true, ScoreThreshold: 0.6, BlocklistPatterns: []string{"casino"}}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, true, c.Security.SpamDetectEnabled)
			assertPointsTo(t, 0.6, c.Security.SpamDetectScoreThreshold)
			assert.Equal(t, []string{"casino"}, c.Security.SpamDetectBlocklistPatterns)
		}},
		{name: "WithAWSKMS", option: WithAWSKMS(AWSKMSConfig{Region: new("eu-west-2")}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "eu-west-2", c.Security.AWSKMS.Region)
		}},
		{name: "WithGCPKMS", option: WithGCPKMS(GCPKMSConfig{ProjectID: new("project-1")}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "project-1", c.Security.GCPKMS.ProjectID)
		}},
		{name: "WithDeprecatedKeyIDs", option: WithDeprecatedKeyIDs("old-1", "old-2"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assert.Equal(t, []string{"old-1", "old-2"}, c.Security.DeprecatedKeyIDs)
		}},
		{name: "WithActiveKeyID", option: WithActiveKeyID("key-2"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "key-2", c.Security.ActiveKeyID)
		}},
		{name: "WithLogLevel", option: WithLogLevel("warn"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assert.Equal(t, "warn", c.Logger.Level)
		}},
		{name: "WithLogger", option: WithLogger(LoggerConfig{Level: "error"}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assert.Equal(t, "error", c.Logger.Level)
		}},
		{name: "WithDatabaseDriver", option: WithDatabaseDriver("sqlite"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "sqlite", c.Database.Driver)
		}},
		{name: "WithPostgresURL", option: WithPostgresURL("postgres://localhost/db"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "postgres://localhost/db", c.Database.Postgres.URL)
		}},
		{name: "WithPostgresMaxConns", option: WithPostgresMaxConns(20), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, int32(20), c.Database.Postgres.MaxConns)
		}},
		{name: "WithPostgresMinConns", option: WithPostgresMinConns(2), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, int32(2), c.Database.Postgres.MinConns)
		}},
		{name: "WithD1APIToken", option: WithD1APIToken("token"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "token", c.Database.D1.APIToken)
		}},
		{name: "WithD1AccountID", option: WithD1AccountID("account"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "account", c.Database.D1.AccountID)
		}},
		{name: "WithD1DatabaseID", option: WithD1DatabaseID("database"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "database", c.Database.D1.DatabaseID)
		}},
		{name: "WithOTLP", option: WithOTLP(OtlpConfig{Enabled: new(false), Endpoint: new("collector:4317")}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, false, c.Otlp.Enabled)
			assertPointsTo(t, "collector:4317", c.Otlp.Endpoint)
		}},
		{name: "WithOTLPEnabled", option: WithOTLPEnabled(false), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, false, c.Otlp.Enabled)
		}},
		{name: "WithOTLPEndpoint", option: WithOTLPEndpoint("otel:4318"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "otel:4318", c.Otlp.Endpoint)
		}},
		{name: "WithOTLPProtocol", option: WithOTLPProtocol("grpc"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "grpc", c.Otlp.Protocol)
		}},
		{name: "WithOTLPTraceSampleRate", option: WithOTLPTraceSampleRate(0.25), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 0.25, c.Otlp.TraceSampleRate)
		}},
		{name: "WithOTLPHeaders", option: WithOTLPHeaders(map[string]string{"x-team": "web"}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assert.Equal(t, map[string]string{"x-team": "web"}, c.Otlp.Headers)
		}},
		{name: "WithOTLPInsecureTLS", option: WithOTLPInsecureTLS(true), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, true, c.Otlp.TLS.Insecure)
		}},
		{name: "WithHealthEnabled", option: WithHealthEnabled(false), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, false, c.HealthProbe.Enabled)
		}},
		{name: "WithHealthBindAddress", option: WithHealthBindAddress("0.0.0.0"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "0.0.0.0", c.HealthProbe.BindAddress)
		}},
		{name: "WithHealthMetricsEnabled", option: WithHealthMetricsEnabled(false), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, false, c.HealthProbe.MetricsEnabled)
		}},
		{name: "WithHealthMetricsPath", option: WithHealthMetricsPath("/m"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "/m", c.HealthProbe.MetricsPath)
		}},
		{name: "WithHealthLivePath", option: WithHealthLivePath("/alive"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "/alive", c.HealthProbe.LivePath)
		}},
		{name: "WithHealthReadyPath", option: WithHealthReadyPath("/up"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "/up", c.HealthProbe.ReadyPath)
		}},
		{name: "WithHealthCheckTimeout", option: WithHealthCheckTimeout(9 * time.Second), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 9, c.HealthProbe.CheckTimeoutSeconds)
		}},
		{name: "WithHealthAutoNextPort", option: WithHealthAutoNextPort(true), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, true, c.HealthProbe.AutoNextPort)
		}},
		{name: "WithHealthProbePort", option: WithHealthProbePort(9191), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "9191", c.HealthProbe.Port)
		}},
		{name: "WithShutdownDrainDelay", option: WithShutdownDrainDelay(4 * time.Second), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 4, c.HealthProbe.ShutdownDrainDelay)
		}},
		{name: "WithComponentsSourceDir", option: WithComponentsSourceDir("widgets"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "widgets", c.Paths.ComponentsSourceDir)
		}},
		{name: "WithPagesSourceDir", option: WithPagesSourceDir("views"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "views", c.Paths.PagesSourceDir)
		}},
		{name: "WithPartialsSourceDir", option: WithPartialsSourceDir("fragments"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "fragments", c.Paths.PartialsSourceDir)
		}},
		{name: "WithEmailsSourceDir", option: WithEmailsSourceDir("mail"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "mail", c.Paths.EmailsSourceDir)
		}},
		{name: "WithPdfsSourceDir", option: WithPdfsSourceDir("documents"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "documents", c.Paths.PdfsSourceDir)
		}},
		{name: "WithE2ESourceDir", option: WithE2ESourceDir("browser-tests"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "browser-tests", c.Paths.E2ESourceDir)
		}},
		{name: "WithAssetsSourceDir", option: WithAssetsSourceDir("static"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "static", c.Paths.AssetsSourceDir)
		}},
		{name: "WithSVGProjectRoots", option: WithSVGProjectRoots("icons", "logos"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assert.Equal(t, []string{"icons", "logos"}, c.Paths.SVGProjectRoots)
		}},
		{name: "WithSchemasSourceDir", option: WithSchemasSourceDir("data/schemas"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "data/schemas", c.Paths.SchemasSourceDir)
		}},
		{name: "WithI18nSourceDir", option: WithI18nSourceDir("locales"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "locales", c.Paths.I18nSourceDir)
		}},
		{name: "WithBaseServePath", option: WithBaseServePath("/app"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "/app", c.Paths.BaseServePath)
		}},
		{name: "WithPartialServePath", option: WithPartialServePath("/_parts"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "/_parts", c.Paths.PartialServePath)
		}},
		{name: "WithActionServePath", option: WithActionServePath("/_actions"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "/_actions", c.Paths.ActionServePath)
		}},
		{name: "WithLibServePath", option: WithLibServePath("/_lib"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "/_lib", c.Paths.LibServePath)
		}},
		{name: "WithDistServePath", option: WithDistServePath("/_dist"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "/_dist", c.Paths.DistServePath)
		}},
		{name: "WithArtefactServePath", option: WithArtefactServePath("/_artefacts"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "/_artefacts", c.Paths.ArtefactServePath)
		}},
		{name: "WithDefaultServeMode", option: WithDefaultServeMode("render"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "render", c.Build.DefaultServeMode)
		}},
		{name: "WithWatchMode", option: WithWatchMode(true), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, true, c.Build.WatchMode)
		}},
		{name: "WithE2EMode", option: WithE2EMode(true), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, true, c.Build.E2EMode)
		}},
		{name: "WithCSSImportMaxDepth", option: WithCSSImportMaxDepth(6), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 6, c.Build.CSSImportMaxDepth)
		}},
		{name: "WithCSSImportMaxBytes", option: WithCSSImportMaxBytes(65536), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 65536, c.Build.CSSImportMaxBytes)
		}},
		{name: "WithStoragePresign", option: WithStoragePresign(StoragePresignConfig{RateLimitPerMinute: new(30)}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 30, c.Storage.Presign.RateLimitPerMinute)
		}},
		{name: "WithStoragePresignSecret", option: WithStoragePresignSecret("presign-secret"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "presign-secret", c.Storage.Presign.Secret)
		}},
		{name: "WithStoragePresignDefaultExpiry", option: WithStoragePresignDefaultExpiry(10 * time.Minute), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 10*time.Minute, c.Storage.Presign.DefaultExpiry)
		}},
		{name: "WithStoragePresignMaxExpiry", option: WithStoragePresignMaxExpiry(2 * time.Hour), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 2*time.Hour, c.Storage.Presign.MaxExpiry)
		}},
		{name: "WithStoragePresignDefaultMaxSize", option: WithStoragePresignDefaultMaxSize(1024), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, int64(1024), c.Storage.Presign.DefaultMaxSize)
		}},
		{name: "WithStoragePresignMaxMaxSize", option: WithStoragePresignMaxMaxSize(4096), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, int64(4096), c.Storage.Presign.MaxMaxSize)
		}},
		{name: "WithStoragePresignRateLimit", option: WithStoragePresignRateLimit(15), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 15, c.Storage.Presign.RateLimitPerMinute)
		}},
		{name: "WithI18nDefaultLocale", option: WithI18nDefaultLocale("fr"), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, "fr", c.I18nDefaultLocale)
		}},
		{name: "WithPdfLayoutLimits", option: WithPdfLayoutLimits(PdfLayoutLimits{MaxNestingDepth: 64, MaxBoxNodes: 1000}), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 64, c.Pdf.MaxNestingDepth)
			assertPointsTo(t, 1000, c.Pdf.MaxBoxNodes)
		}},
		{name: "WithPdfMaxImagePixels", option: WithPdfMaxImagePixels(1_000_000), check: func(t *testing.T, c *bootstrap.ServerConfig) {
			assertPointsTo(t, 1_000_000, c.Pdf.MaxImagePixels)
		}},
		{
			name: "WithTLS",
			option: WithTLS(
				WithTLSCertFile("cert.pem"),
				WithTLSKeyFile("key.pem"),
				WithTLSClientCA("ca.pem"),
				WithTLSClientAuth("require_and_verify"),
				WithTLSMinVersion("1.3"),
				WithTLSHotReload(true),
				WithTLSRedirectHTTP(8080),
			),
			check: func(t *testing.T, c *bootstrap.ServerConfig) {
				tlsConfig := c.Network.TLS
				assertPointsTo(t, true, tlsConfig.Enabled)
				assertPointsTo(t, "cert.pem", tlsConfig.CertFile)
				assertPointsTo(t, "key.pem", tlsConfig.KeyFile)
				assertPointsTo(t, "ca.pem", tlsConfig.ClientCAFile)
				assertPointsTo(t, "require_and_verify", tlsConfig.ClientAuthType)
				assertPointsTo(t, "1.3", tlsConfig.MinVersion)
				assertPointsTo(t, true, tlsConfig.HotReload)
				assertPointsTo(t, "8080", tlsConfig.RedirectHTTPPort)
			},
		},
		{
			name: "WithHealthTLS",
			option: WithHealthTLS(
				WithHealthTLSCertFile("health-cert.pem"),
				WithHealthTLSKeyFile("health-key.pem"),
				WithHealthTLSMinVersion("1.2"),
			),
			check: func(t *testing.T, c *bootstrap.ServerConfig) {
				healthTLS := c.HealthProbe.TLS
				assertPointsTo(t, true, healthTLS.Enabled)
				assertPointsTo(t, "health-cert.pem", healthTLS.CertFile)
				assertPointsTo(t, "health-key.pem", healthTLS.KeyFile)
				assertPointsTo(t, "1.2", healthTLS.MinVersion)
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			testCase.check(t, resolvedServerConfig(t, testCase.option))
		})
	}
}

func newOptionContainer(t *testing.T, opts ...Option) *bootstrap.Container {
	t.Helper()

	t.Cleanup(shutdown.Reset)
	return bootstrap.NewContainer(opts...)
}

func TestServiceOverrideOptions_AreServedByTheContainer(t *testing.T) {
	eventBus := &orchestrator_domain.MockEventBus{}
	registryService := &registry_domain.MockRegistryService{}
	orchestratorService := &orchestrator_domain.MockOrchestratorService{}
	i18nService := &i18n_domain.MockService{}
	capabilityService := &stubCapabilityService{}
	emailService := &stubEmailService{}
	cacheService := &stubCacheService{}
	imageService := &stubImageService{}
	videoService := &stubVideoService{}
	llmService := &stubLLMService{}
	storageService := &stubStorageService{}
	eventsProvider := &stubEventsProvider{}

	testCases := []struct {
		name   string
		option Option
		served func(t *testing.T, container *bootstrap.Container) any
		want   any
	}{
		{name: "WithEventBus", option: WithEventBus(eventBus), want: eventBus, served: func(t *testing.T, c *bootstrap.Container) any {
			service, err := c.GetEventBus()
			require.NoError(t, err)
			return service
		}},
		{name: "WithRegistryService", option: WithRegistryService(registryService), want: registryService, served: func(t *testing.T, c *bootstrap.Container) any {
			service, err := c.GetRegistryService()
			require.NoError(t, err)
			return service
		}},
		{name: "WithCapabilityService", option: WithCapabilityService(capabilityService), want: capabilityService, served: func(t *testing.T, c *bootstrap.Container) any {
			service, err := c.GetCapabilityService()
			require.NoError(t, err)
			return service
		}},
		{name: "WithOrchestratorService", option: WithOrchestratorService(orchestratorService), want: orchestratorService, served: func(t *testing.T, c *bootstrap.Container) any {
			service, err := c.GetOrchestratorService()
			require.NoError(t, err)
			return service
		}},
		{name: "WithI18nService", option: WithI18nService(i18nService), want: i18nService, served: func(t *testing.T, c *bootstrap.Container) any {
			service, err := c.GetI18nService()
			require.NoError(t, err)
			return service
		}},
		{name: "WithEmailService", option: WithEmailService(emailService), want: emailService, served: func(t *testing.T, c *bootstrap.Container) any {
			service, err := c.GetEmailService()
			require.NoError(t, err)
			return service
		}},
		{name: "WithCacheService", option: WithCacheService(cacheService), want: cacheService, served: func(t *testing.T, c *bootstrap.Container) any {
			service, err := c.GetCacheService()
			require.NoError(t, err)
			return service
		}},
		{name: "WithImageService", option: WithImageService(imageService), want: imageService, served: func(t *testing.T, c *bootstrap.Container) any {
			service, err := c.GetImageService()
			require.NoError(t, err)
			return service
		}},
		{name: "WithVideoService", option: WithVideoService(videoService), want: videoService, served: func(t *testing.T, c *bootstrap.Container) any {
			service, err := c.GetVideoService()
			require.NoError(t, err)
			return service
		}},
		{name: "WithLLMService", option: WithLLMService(llmService), want: llmService, served: func(t *testing.T, c *bootstrap.Container) any {
			service, err := c.GetLLMService()
			require.NoError(t, err)
			return service
		}},
		{name: "WithStorageService", option: WithStorageService(storageService), want: storageService, served: func(t *testing.T, c *bootstrap.Container) any {
			service, err := c.GetStorageService()
			require.NoError(t, err)
			return service
		}},
		{name: "WithEventsProvider", option: WithEventsProvider(eventsProvider), want: eventsProvider, served: func(t *testing.T, c *bootstrap.Container) any {
			provider, err := c.GetEventsProvider()
			require.NoError(t, err)
			return provider
		}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			container := newOptionContainer(t, testCase.option)

			assert.Same(t, testCase.want, testCase.served(t, container))
		})
	}
}

func TestWithCryptoService_IsServedByTheContainer(t *testing.T) {
	cryptoService := &stubCryptoService{}
	container := newOptionContainer(t, WithCryptoService(cryptoService))

	served, err := container.GetCryptoService()

	require.NoError(t, err)
	assert.Same(t, cryptoService, served, "GetCryptoService replaces the service supplied through WithCryptoService")
}

func TestComponentOptions_AreExposedByTheContainer(t *testing.T) {
	highlighter := &stubHighlighter{}
	markdownParser := &stubMarkdownParser{}
	validator := &stubStructValidator{}
	transformer := &pml_domain.MockTransformer{}
	exporter := &stubMetricsExporter{}
	processor := &stubSpanProcessor{}
	observer := &stubQueryObserver{}

	testCases := []struct {
		name  string
		opts  []Option
		check func(t *testing.T, container *bootstrap.Container)
	}{
		{name: "WithHighlighter", opts: []Option{WithHighlighter(highlighter)}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.Same(t, highlighter, c.GetHighlighter())
		}},
		{name: "WithMarkdownParser", opts: []Option{WithMarkdownParser(markdownParser)}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.Same(t, markdownParser, c.GetMarkdownParser())
		}},
		{name: "WithValidator", opts: []Option{WithValidator(validator)}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.Same(t, validator, c.GetValidator())
		}},
		{name: "WithPMLTransformer", opts: []Option{WithPMLTransformer(transformer)}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.Same(t, transformer, c.GetPMLTransformer())
		}},
		{name: "WithMetricsExporter", opts: []Option{WithMetricsExporter(exporter)}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.Same(t, exporter, c.GetMetricsExporter())
		}},
		{name: "WithSpanProcessor", opts: []Option{WithSpanProcessor(processor)}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.Equal(t, []monitoring_domain.SpanProcessor{processor}, c.GetSpanProcessors())
		}},
		{name: "WithQueryObserver", opts: []Option{WithQueryObserver(observer)}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.Same(t, observer, c.GetQueryObserver())
		}},
		{name: "WithCSSTreeShaking", opts: []Option{WithCSSTreeShaking(), WithCSSTreeShakingSafelist("open", "active")}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.True(t, c.IsCSSTreeShakingEnabled())
			assert.Equal(t, []string{"open", "active"}, c.GetCSSTreeShakingSafelist())
		}},
		{name: "WithCSSReset simple", opts: []Option{WithCSSReset()}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.NotEmpty(t, c.GetCSSResetCSS())
		}},
		{name: "WithCSSReset complete", opts: []Option{WithCSSReset(WithCSSResetComplete())}, check: func(t *testing.T, c *bootstrap.Container) {
			simple := newOptionContainer(t, WithCSSReset()).GetCSSResetCSS()
			assert.NotEqual(t, simple, c.GetCSSResetCSS())
			assert.Greater(t, len(c.GetCSSResetCSS()), len(simple))
		}},
		{name: "WithCSSReset override", opts: []Option{WithCSSReset(WithCSSResetPKOverride("* { margin: 0 }"))}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.Equal(t, "* { margin: 0 }", c.GetCSSResetCSS())
		}},
		{name: "WithStartupBanner", opts: []Option{WithStartupBanner(false)}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.False(t, c.IsStartupBannerEnabled())
		}},
		{name: "WithIAmACatPerson", opts: []Option{WithIAmACatPerson()}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.True(t, c.IsIAmACatPerson())
		}},
		{name: "WithSRI", opts: []Option{WithSRI(false)}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.False(t, c.IsSRIEnabled())
		}},
		{name: "WithDevWidget", opts: []Option{WithDevWidget()}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.True(t, c.IsDevWidgetEnabled())
		}},
		{name: "WithDevHotreload", opts: []Option{WithDevHotreload()}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.True(t, c.IsDevHotreloadEnabled())
		}},
		{name: "WithExperimentalPrerendering", opts: []Option{WithExperimentalPrerendering(true)}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.True(t, c.IsExperimentalPrerenderingEnabled())
		}},
		{name: "WithExperimentalCommentStripping", opts: []Option{WithExperimentalCommentStripping(true)}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.True(t, c.IsExperimentalCommentStrippingEnabled())
		}},
		{name: "WithExperimentalDwarfLineDirectives", opts: []Option{WithExperimentalDwarfLineDirectives(true)}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.True(t, c.IsExperimentalDwarfLineDirectivesEnabled())
		}},
		{name: "WithFrontendModule", opts: []Option{WithFrontendModule(ModuleModals, ModalsConfig{})}, check: func(t *testing.T, c *bootstrap.Container) {
			modules := c.GetFrontendModules()
			require.Len(t, modules, 1)
			assert.Equal(t, ModuleModals, modules[0].Module)
		}},
		{name: "WithCustomFrontendModule", opts: []Option{WithCustomFrontendModule("tracking", []byte("console.log(1)"), map[string]any{"debug": true})}, check: func(t *testing.T, c *bootstrap.Container) {
			modules := c.GetCustomFrontendModules()
			require.Contains(t, modules, "tracking")
			assert.Equal(t, []byte("console.log(1)"), modules["tracking"].Content)
		}},
		{name: "WithCrossOriginResourcePolicy", opts: []Option{WithCrossOriginResourcePolicy(CORPSameSite)}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.Equal(t, CORPSameSite, c.GetCrossOriginResourcePolicy())
		}},
		{name: "WithReportingEndpoints", opts: []Option{WithReportingEndpoints(ReportingEndpoint{Name: "csp", URL: "https://example.com/report"})}, check: func(t *testing.T, c *bootstrap.Container) {
			reporting := c.GetReportingConfig()
			assertPointsTo(t, true, reporting.Enabled)
			assert.Equal(t, []ReportingEndpoint{{Name: "csp", URL: "https://example.com/report"}}, reporting.Endpoints)
		}},
		{name: "WithEmbeddedPikoFolder", opts: []Option{WithEmbeddedPikoFolder(fstest.MapFS{})}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.True(t, c.IsEmbeddedMode())
		}},
		{name: "WithoutEmbeddedRuntime", opts: []Option{WithEmbeddedPikoFolder(fstest.MapFS{}), WithEmbeddedManifest([]byte("manifest")), WithoutEmbeddedRuntime()}, check: func(t *testing.T, c *bootstrap.Container) {
			assert.False(t, c.IsEmbeddedMode())
		}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			testCase.check(t, newOptionContainer(t, testCase.opts...))
		})
	}
}

func TestCSPOptions_SetTheContentSecurityPolicy(t *testing.T) {
	testCases := []struct {
		name         string
		option       Option
		wantContains string
	}{
		{name: "WithCSP", option: WithCSP(func(builder *CSPBuilder) { builder.DefaultSrc(CSPSelf) }), wantContains: "default-src 'self'"},
		{name: "WithCSP without a configure function", option: WithCSP(nil), wantContains: ""},
		{name: "WithCSPString", option: WithCSPString("default-src 'none'"), wantContains: "default-src 'none'"},
		{name: "WithPikoDefaultCSP", option: WithPikoDefaultCSP(), wantContains: "default-src"},
		{name: "WithStrictCSP", option: WithStrictCSP(), wantContains: "default-src"},
		{name: "WithRelaxedCSP", option: WithRelaxedCSP(), wantContains: "default-src"},
		{name: "WithAPICSP", option: WithAPICSP(), wantContains: "default-src 'none'"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			container := newOptionContainer(t, testCase.option)

			policy := container.GetCSPPolicy()

			assert.Contains(t, policy, testCase.wantContains)
			if testCase.wantContains == "" {
				assert.Empty(t, policy)
			}
		})
	}
}

func TestDefaultProviderOptions_AreCheckedAgainstRegisteredProviders(t *testing.T) {
	testCases := []struct {
		name        string
		opts        []Option
		wantMessage string
	}{
		{name: "cache provider registered", opts: []Option{WithCacheProvider("otter", nil), WithDefaultCacheProvider("otter")}},
		{name: "cache default without providers", opts: []Option{WithDefaultCacheProvider("redis")}, wantMessage: `cache default provider "redis" specified but no providers registered`},
		{name: "rate limiter cache provider registered", opts: []Option{WithCacheProvider("valkey", nil), WithRateLimiterCacheProvider("valkey")}},
		{name: "rate limiter cache provider unknown", opts: []Option{WithCacheProvider("valkey", nil), WithRateLimiterCacheProvider("redis")}, wantMessage: `rate limiter cache provider "redis" not found`},
		{name: "LLM cache provider unknown", opts: []Option{WithLLMCacheProvider("redis")}, wantMessage: `LLM cache provider "redis" specified but no cache providers registered`},
		{name: "crypto provider registered", opts: []Option{WithCryptoProvider("local", nil), WithDefaultCryptoProvider("local")}},
		{name: "crypto default unknown", opts: []Option{WithCryptoProvider("local", nil), WithDefaultCryptoProvider("kms")}, wantMessage: `crypto default provider "kms" not found`},
		{name: "email provider registered", opts: []Option{WithEmailProvider("smtp", nil), WithDefaultEmailProvider("smtp")}},
		{name: "email default without providers", opts: []Option{WithDefaultEmailProvider("smtp")}, wantMessage: `email default provider "smtp" specified but no providers registered`},
		{name: "notification provider registered", opts: []Option{WithNotificationProvider("slack", nil), WithDefaultNotificationProvider("slack")}},
		{name: "notification default without providers", opts: []Option{WithDefaultNotificationProvider("slack")}, wantMessage: `notification default provider "slack" specified but no providers registered`},
		{name: "image provider registered", opts: []Option{WithImageProvider("vips", nil), WithDefaultImageProvider("vips")}},
		{name: "image default unknown", opts: []Option{WithImageProvider("vips", nil), WithDefaultImageProvider("imaging")}, wantMessage: `image default transformer "imaging" not found`},
		{name: "video provider registered", opts: []Option{WithVideoProvider("ffmpeg", nil), WithDefaultVideoProvider("ffmpeg")}},
		{name: "video default without providers", opts: []Option{WithDefaultVideoProvider("ffmpeg")}, wantMessage: `video default transcoder "ffmpeg" specified but no transcoders registered`},
		{name: "LLM provider registered", opts: []Option{WithLLMProvider("openai", nil), WithDefaultLLMProvider("openai")}},
		{name: "LLM default without providers", opts: []Option{WithDefaultLLMProvider("openai")}, wantMessage: `llm default provider "openai" specified but no providers registered`},
		{name: "storage provider registered", opts: []Option{WithStorageProvider("disk", nil), WithDefaultStorageProvider("disk")}},
		{name: "storage default unknown", opts: []Option{WithSystemStorageProvider(nil), WithDefaultStorageProvider("s3")}, wantMessage: `storage default provider "s3" not found`},
		{name: "valid PML breakpoint", opts: []Option{WithPMLBreakpoint("480px")}},
		{name: "invalid PML breakpoint", opts: []Option{WithPMLBreakpoint("wide")}, wantMessage: `PML breakpoint "wide"`},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			container := newOptionContainer(t, testCase.opts...)

			err := container.ValidateProviderConfiguration()

			if testCase.wantMessage == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.wantMessage)
		})
	}
}

func TestMonitoringOptions_ConfigureTheMonitoringService(t *testing.T) {
	testCases := []struct {
		name   string
		option MonitoringOption
		check  func(t *testing.T, serviceConfig *monitoring_domain.ServiceConfig)
	}{
		{name: "WithMonitoringAddress", option: WithMonitoringAddress(":9191"), check: func(t *testing.T, c *monitoring_domain.ServiceConfig) {
			assert.Equal(t, ":9191", c.Address)
		}},
		{name: "WithMonitoringBindAddress", option: WithMonitoringBindAddress("0.0.0.0"), check: func(t *testing.T, c *monitoring_domain.ServiceConfig) {
			assert.Equal(t, "0.0.0.0", c.BindAddress)
		}},
		{name: "WithMonitoringAutoNextPort", option: WithMonitoringAutoNextPort(true), check: func(t *testing.T, c *monitoring_domain.ServiceConfig) {
			assert.True(t, c.AutoNextPort)
		}},
		{name: "WithMonitoringProfiling", option: WithMonitoringProfiling(), check: func(t *testing.T, c *monitoring_domain.ServiceConfig) {
			assert.True(t, c.ProfilingEnabled)
		}},
		{name: "WithMonitoringTransport", option: WithMonitoringTransport(nil), check: func(t *testing.T, c *monitoring_domain.ServiceConfig) {
			assert.Nil(t, c.TransportFactory)
		}},
		{name: "WithMonitoringOtelFactories", option: WithMonitoringOtelFactories(monitoring_domain.ServiceFactories{}), check: func(t *testing.T, c *monitoring_domain.ServiceConfig) {
			assert.NotNil(t, c.Factories)
		}},
		{name: "WithWatchdogNotifier", option: WithWatchdogNotifier(nil), check: func(t *testing.T, c *monitoring_domain.ServiceConfig) {
			assert.Nil(t, c.WatchdogNotifier)
		}},
		{name: "WithWatchdogProfileUploader", option: WithWatchdogProfileUploader(nil), check: func(t *testing.T, c *monitoring_domain.ServiceConfig) {
			assert.Nil(t, c.WatchdogProfileUploader)
		}},
		{
			name: "WithMonitoringTLS",
			option: WithMonitoringTLS(
				WithMonitoringTLSCertFile("monitor-cert.pem"),
				WithMonitoringTLSKeyFile("monitor-key.pem"),
				WithMonitoringTLSClientCA("monitor-ca.pem"),
				WithMonitoringTLSClientAuth("require_and_verify"),
				WithMonitoringTLSMinVersion("1.3"),
				WithMonitoringTLSHotReload(true),
			),
			check: func(t *testing.T, c *monitoring_domain.ServiceConfig) {
				assert.Equal(t, "monitor-cert.pem", c.TLS.CertFile)
				assert.Equal(t, "monitor-key.pem", c.TLS.KeyFile)
				assert.Equal(t, "monitor-ca.pem", c.TLS.ClientCAFile)
				assert.Equal(t, tls.RequireAndVerifyClientCert, c.TLS.ClientAuthType)
				assert.Equal(t, uint16(tls.VersionTLS13), c.TLS.MinVersion)
				assert.True(t, c.TLS.HotReload)
			},
		},
		{
			name: "WithMonitoringWatchdog",
			option: WithMonitoringWatchdog(
				WithWatchdogHeapThresholdPercent(0.8),
				WithWatchdogHeapThresholdBytes(1<<30),
				WithWatchdogGoroutineThreshold(5000),
				WithWatchdogCheckInterval(time.Second),
				WithWatchdogMaxProfilesPerType(4),
				WithWatchdogCooldown(time.Minute),
				WithWatchdogProfileDirectory("profiles"),
				WithWatchdogDeltaProfiling(),
				WithWatchdogIncludeGoroutineStacks(true),
				WithWatchdogRSSThresholdPercent(0.9),
				WithWatchdogFDPressureThresholdPercent(0.7),
				WithWatchdogSchedulerLatencyP99Threshold(5*time.Millisecond),
				WithWatchdogMaxWarningsPerWindow(3),
				WithWatchdogContinuousProfiling(),
				WithWatchdogContinuousProfilingInterval(time.Hour),
				WithWatchdogContinuousProfilingTypes("heap", "cpu"),
				WithWatchdogContinuousProfilingRetention(6),
				WithWatchdogContinuousProfilingNotify(),
				WithWatchdogContinuousProfilingUpload(),
				WithWatchdogContentionDiagnosticWindow(30*time.Second),
				WithWatchdogContentionDiagnosticAutoFire(),
				WithWatchdogContentionDiagnosticBlockProfileRate(100),
				WithWatchdogContentionDiagnosticMutexProfileFraction(10),
			),
			check: func(t *testing.T, c *monitoring_domain.ServiceConfig) {
				require.NotNil(t, c.WatchdogConfig)
				watchdog := c.WatchdogConfig
				assert.InDelta(t, 0.8, watchdog.HeapThresholdPercent, 1e-9)
				assert.Equal(t, uint64(1<<30), watchdog.HeapThresholdBytes)
				assert.Equal(t, 5000, watchdog.GoroutineThreshold)
				assert.Equal(t, time.Second, watchdog.CheckInterval)
				assert.Equal(t, 4, watchdog.MaxProfilesPerType)
				assert.Equal(t, time.Minute, watchdog.Cooldown)
				assert.Equal(t, "profiles", watchdog.ProfileDirectory)
				assert.True(t, watchdog.DeltaProfilingEnabled)
				assert.True(t, watchdog.IncludeGoroutineStacks)
				assert.InDelta(t, 0.9, watchdog.RSSThresholdPercent, 1e-9)
				assert.InDelta(t, 0.7, watchdog.FDPressureThresholdPercent, 1e-9)
				assert.Equal(t, 5*time.Millisecond, watchdog.SchedulerLatencyP99Threshold)
				assert.Equal(t, 3, watchdog.MaxWarningsPerWindow)
				assert.True(t, watchdog.ContinuousProfilingEnabled)
				assert.Equal(t, time.Hour, watchdog.ContinuousProfilingInterval)
				assert.Equal(t, []string{"heap", "cpu"}, watchdog.ContinuousProfilingTypes)
				assert.Equal(t, 6, watchdog.ContinuousProfilingRetention)
				assert.True(t, watchdog.ContinuousProfilingNotify)
				assert.True(t, watchdog.ContinuousProfilingUpload)
				assert.Equal(t, 30*time.Second, watchdog.ContentionDiagnosticWindowDuration)
				assert.True(t, watchdog.ContentionDiagnosticAutoFire)
				assert.Equal(t, 100, watchdog.ContentionDiagnosticBlockProfileRate)
				assert.Equal(t, 10, watchdog.ContentionDiagnosticMutexProfileFraction)
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			serviceConfig := monitoring_domain.DefaultServiceConfig()
			testCase.option(&serviceConfig)
			testCase.check(t, &serviceConfig)
		})
	}
}

func TestWithMonitoring_InstallsAMonitoringService(t *testing.T) {
	container := newOptionContainer(t, WithMonitoring(WithMonitoringAddress(":9393"), WithMonitoringBindAddress("127.0.0.1")))

	service := container.GetMonitoringService()

	require.NotNil(t, service)
	assert.Contains(t, service.Address(), "9393")
}

func TestProfilingOptions_ConfigureTheProfiler(t *testing.T) {
	container := newOptionContainer(t, WithProfiling(
		WithProfilingAutoNextPort(true),
		WithProfilingPort(6161),
		WithProfilingBindAddress("0.0.0.0"),
		WithProfilingBlockRate(50),
		WithProfilingMutexFraction(5),
		WithProfilingMemProfileRate(4096),
		WithProfilingRollingTrace(),
		WithProfilingRollingTraceMinAge(30*time.Second),
		WithProfilingRollingTraceMaxBytes(1<<20),
	))

	profilingConfig := container.GetProfilingConfig()

	require.NotNil(t, profilingConfig)
	assert.True(t, profilingConfig.AutoNextPort)
	assert.Equal(t, 6161, profilingConfig.Port)
	assert.Equal(t, "0.0.0.0", profilingConfig.BindAddress)
	assert.Equal(t, 50, profilingConfig.BlockProfileRate)
	assert.Equal(t, 5, profilingConfig.MutexProfileFraction)
	assert.Equal(t, 4096, profilingConfig.MemProfileRate)
	assert.True(t, profilingConfig.EnableRollingTrace)
	assert.Equal(t, 30*time.Second, profilingConfig.RollingTraceMinAge)
	assert.Equal(t, uint64(1<<20), profilingConfig.RollingTraceMaxBytes)
}

func TestGeneratorProfilingOptions_ConfigureTheGeneratorProfiler(t *testing.T) {
	container := newOptionContainer(t, WithGeneratorProfiling(
		WithGeneratorProfilingOutputDir("generator-profiles"),
		WithGeneratorProfilingBlockRate(25),
		WithGeneratorProfilingMutexFraction(2),
		WithGeneratorProfilingMemProfileRate(1024),
	))

	profilingConfig := container.GetGeneratorProfilingConfig()

	require.NotNil(t, profilingConfig)
	assert.Equal(t, "generator-profiles", profilingConfig.OutputDir)
	assert.Equal(t, 25, profilingConfig.BlockProfileRate)
	assert.Equal(t, 2, profilingConfig.MutexProfileFraction)
	assert.Equal(t, 1024, profilingConfig.MemProfileRate)
}

func TestDefaultRegistryMetadataCacheConfig_ReturnsTheDocumentedDefaults(t *testing.T) {
	t.Parallel()

	registryCacheConfig := DefaultRegistryMetadataCacheConfig()

	assert.Equal(t, int64(defaultRegistryCacheMaxWeightMB*bytesPerMB), int64(registryCacheConfig.MaxWeight))
	assert.Equal(t, defaultRegistryCacheTTLMinutes*time.Minute, registryCacheConfig.TTL)
	assert.False(t, registryCacheConfig.StatsEnabled)
}

func TestNewCSPBuilder_BuildsAPolicy(t *testing.T) {
	t.Parallel()

	policy := NewCSPBuilder().DefaultSrc(CSPSelf).Build()

	assert.Equal(t, "default-src 'self'", policy)
}

func TestIsAuthenticated_ReportsTheRequestAuthState(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		request *RequestData
		want    bool
	}{
		{name: "a nil request", request: nil, want: false},
		{name: "a request without auth", request: templater_dto.NewRequestDataBuilder().Build(), want: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, IsAuthenticated(testCase.request))
		})
	}
}

func TestPdfFontStyle_MapsItalicToTheItalicStyle(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		italic bool
		want   int
	}{
		{name: "upright", italic: false, want: 0},
		{name: "italic", italic: true, want: 1},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, pdfFontStyle(testCase.italic))
		})
	}
}

func (r *staticConfigResolver) GetPrefix() string { return r.prefix }

func (r *staticConfigResolver) Resolve(_ context.Context, value string) (string, error) {
	resolved, ok := r.values[value]
	if !ok {
		return "", errors.New("unknown key " + value)
	}
	return resolved, nil
}

func TestWithConfigResolvers_ResolvesPrefixedOptionValues(t *testing.T) {
	resolver := &staticConfigResolver{prefix: "optionstest:", values: map[string]string{"domain": "resolved.example.com"}}
	t.Cleanup(func() { config_domain.GetGlobalResolverRegistry().Unregister(resolver.prefix) })

	serverConfig := resolvedServerConfig(t, WithConfigResolvers(resolver), WithPublicDomain("optionstest:domain"))

	assertPointsTo(t, "resolved.example.com", serverConfig.Network.PublicDomain)
}

func TestWithAutoMemoryLimit_IsConsultedDuringSetup(t *testing.T) {
	calls := 0
	provider := func() (int64, error) {
		calls++
		return 0, nil
	}

	resolvedServerConfig(t, WithAutoMemoryLimit(provider))

	assert.Equal(t, 1, calls)
}

func TestWithWebsiteConfigMaxBytes_RejectsLargerConfigFiles(t *testing.T) {
	baseDirectory := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(baseDirectory, "config.json"), []byte(`{"name": "a site with a long enough name"}`), 0o600))

	testCases := []struct {
		name     string
		maxBytes int64
		wantErr  bool
	}{
		{name: "a limit below the file size", maxBytes: 8, wantErr: true},
		{name: "a limit above the file size", maxBytes: 1 << 20, wantErr: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			server := New(WithBaseDir(baseDirectory), WithWebsiteConfigMaxBytes(testCase.maxBytes))
			t.Cleanup(server.Close)

			err := server.Setup()

			if testCase.wantErr {
				require.Error(t, err)
				assert.Nil(t, server.Container)
				return
			}
			require.NoError(t, err)
		})
	}
}

func (p *recordingJSONProvider) Activate() { p.activations++ }

func TestWithJSONProvider_ActivatesTheProviderWhenApplied(t *testing.T) {
	t.Parallel()

	provider := &recordingJSONProvider{}
	option := WithJSONProvider(provider)

	assert.Zero(t, provider.activations)
	option(&bootstrap.Container{})
	assert.Equal(t, 1, provider.activations)
}

func TestTuningOptions_AreAcceptedDuringSetup(t *testing.T) {
	serverConfig := resolvedServerConfig(t,
		WithMemoryRegistryCache(),
		WithCSRFSecret([]byte("0123456789abcdef0123456789abcdef")),
		WithCSRFTokenMaxAge(time.Hour),
		WithHybridCacheMaxBytes(1<<20),
		WithLLMCacheMaxBytes(1<<20),
		WithHybridCacheWriteExpiration(time.Minute),
		WithActionResponseCacheMaxBytes(1<<20),
		WithScriptFactsMemoLimit(128),
		WithSourceDiscoveryMaxEntries(1000),
		WithTypeUniverseMaxReplaceTargetEntries(1000),
		WithTypeExportCacheDirectory(t.TempDir()),
		WithEntryResultCacheBytes(1<<20),
		WithoutViewTransitions(),
		WithCaptchaProvider("", nil),
		WithDefaultCaptchaProvider(""),
		WithEmailDispatcher(email_dto.DispatcherConfig{}),
		WithEmailDeadLetterQueue(nil),
		WithEmbeddingProvider("embeddings", nil),
		WithDefaultEmbeddingProvider("embeddings"),
		WithImage(nil),
		WithVideoServiceConfig(video_domain.ServiceConfig{}),
		WithDatabase("analytics", &bootstrap.DatabaseRegistration{}),
		WithRegistryMetadataCacheConfig(DefaultRegistryMetadataCacheConfig()),
		WithStorageDispatcher(storage_domain.DispatcherConfig{}),
		WithStoragePresignBaseURL("https://files.example.com"),
		WithStoragePublicBaseURL("https://cdn.example.com"),
		WithAuthProvider(nil),
		WithAuthGuard(AuthGuardConfig{}),
		WithBackendAnalytics(),
		WithEmbeddedManifest(nil),
		WithEmbedScope(EmbedSourceOnly),
		WithModuleName("example.com/site"),
		WithReleaseID("release-1"),
		WithInMemoryRuntimeStore(1<<20),
		WithFormattedGeneratedCode(true),
		WithVerifiedGeneratedCode(true),
		WithSpamDetector("", nil),
		WithSpamFeedbackStore(nil),
		WithPdfFont("Body", 400, false, []byte("font")),
		WithPdfVariableFont("Display", 100, 900, true, []byte("font")),
	)

	assert.NotNil(t, serverConfig)
}

func TestServiceOverrideOptions_AreRejectedOnceTheServiceIsBuilt(t *testing.T) {
	testCases := []struct {
		name    string
		option  func(service any) Option
		first   any
		second  any
		resolve func(t *testing.T, container *bootstrap.Container) any
	}{
		{
			name:   "WithCacheService",
			option: func(s any) Option { return WithCacheService(s.(*stubCacheService)) },
			first:  &stubCacheService{}, second: &stubCacheService{},
			resolve: func(t *testing.T, c *bootstrap.Container) any {
				service, err := c.GetCacheService()
				require.NoError(t, err)
				return service
			},
		},
		{
			name:   "WithCryptoService",
			option: func(s any) Option { return WithCryptoService(s.(*stubCryptoService)) },
			first:  &stubCryptoService{}, second: &stubCryptoService{},
			resolve: func(t *testing.T, c *bootstrap.Container) any {
				service, err := c.GetCryptoService()
				require.NoError(t, err)
				return service
			},
		},
		{
			name:   "WithEmailService",
			option: func(s any) Option { return WithEmailService(s.(*stubEmailService)) },
			first:  &stubEmailService{}, second: &stubEmailService{},
			resolve: func(t *testing.T, c *bootstrap.Container) any {
				service, err := c.GetEmailService()
				require.NoError(t, err)
				return service
			},
		},
		{
			name:   "WithStorageService",
			option: func(s any) Option { return WithStorageService(s.(*stubStorageService)) },
			first:  &stubStorageService{}, second: &stubStorageService{},
			resolve: func(t *testing.T, c *bootstrap.Container) any {
				service, err := c.GetStorageService()
				require.NoError(t, err)
				return service
			},
		},
		{
			name:   "WithImageService",
			option: func(s any) Option { return WithImageService(s.(*stubImageService)) },
			first:  &stubImageService{}, second: &stubImageService{},
			resolve: func(t *testing.T, c *bootstrap.Container) any {
				service, err := c.GetImageService()
				require.NoError(t, err)
				return service
			},
		},
		{
			name:   "WithLLMService",
			option: func(s any) Option { return WithLLMService(s.(*stubLLMService)) },
			first:  &stubLLMService{}, second: &stubLLMService{},
			resolve: func(t *testing.T, c *bootstrap.Container) any {
				service, err := c.GetLLMService()
				require.NoError(t, err)
				return service
			},
		},
		{
			name:   "WithEventsProvider",
			option: func(s any) Option { return WithEventsProvider(s.(*stubEventsProvider)) },
			first:  &stubEventsProvider{}, second: &stubEventsProvider{},
			resolve: func(t *testing.T, c *bootstrap.Container) any {
				provider, err := c.GetEventsProvider()
				require.NoError(t, err)
				return provider
			},
		},
		{
			name:   "WithEventBus",
			option: func(s any) Option { return WithEventBus(s.(*orchestrator_domain.MockEventBus)) },
			first:  &orchestrator_domain.MockEventBus{}, second: &orchestrator_domain.MockEventBus{},
			resolve: func(t *testing.T, c *bootstrap.Container) any {
				bus, err := c.GetEventBus()
				require.NoError(t, err)
				return bus
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			container := newOptionContainer(t, testCase.option(testCase.first))
			assert.Same(t, testCase.first, testCase.resolve(t, container))

			testCase.option(testCase.second)(container)

			assert.Same(t, testCase.first, testCase.resolve(t, container), "a service supplied after the container built it is ignored")
		})
	}
}

func TestServiceOverrideOptions_CloseARejectedService(t *testing.T) {
	first := &stubCacheService{}
	late := &stubCacheService{}
	container := newOptionContainer(t, WithCacheService(first))
	_, err := container.GetCacheService()
	require.NoError(t, err)

	WithCacheService(late)(container)

	assert.True(t, late.closed, "a service supplied too late is closed")
	assert.False(t, first.closed, "the service in use stays open")
}

func TestServiceOverrideOptions_LastSuppliedServiceWinsBeforeTheServiceIsBuilt(t *testing.T) {
	first := &stubCacheService{}
	second := &stubCacheService{}
	container := newOptionContainer(t, WithCacheService(first), WithCacheService(second))

	service, err := container.GetCacheService()

	require.NoError(t, err)
	assert.Same(t, second, service)
}

func serviceOverrideCases() map[string]serviceOverrideCase {
	return map[string]serviceOverrideCase{
		"WithEventBus": {
			apply: func() (Option, any) { s := &stubEventBus{}; return WithEventBus(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return servedService(t)(c.GetEventBus())
			},
		},
		"WithRegistryService": {
			apply: func() (Option, any) { s := &stubRegistryService{}; return WithRegistryService(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return servedService(t)(c.GetRegistryService())
			},
		},
		"WithCapabilityService": {
			apply: func() (Option, any) { s := &stubCapabilityService{}; return WithCapabilityService(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return servedService(t)(c.GetCapabilityService())
			},
		},
		"WithOrchestratorService": {
			apply: func() (Option, any) { s := &stubOrchestratorService{}; return WithOrchestratorService(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return servedService(t)(c.GetOrchestratorService())
			},
		},
		"WithI18nService": {
			apply: func() (Option, any) { s := &stubI18nService{}; return WithI18nService(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return servedService(t)(c.GetI18nService())
			},
		},
		"WithCacheService": {
			apply: func() (Option, any) { s := &stubCacheService{}; return WithCacheService(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return servedService(t)(c.GetCacheService())
			},
		},
		"WithCryptoService": {
			apply: func() (Option, any) { s := &stubCryptoService{}; return WithCryptoService(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return servedService(t)(c.GetCryptoService())
			},
		},
		"WithEmailService": {
			apply: func() (Option, any) { s := &stubEmailService{}; return WithEmailService(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return servedService(t)(c.GetEmailService())
			},
		},
		"WithEventsProvider": {
			apply: func() (Option, any) { s := &stubEventsProvider{}; return WithEventsProvider(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return servedService(t)(c.GetEventsProvider())
			},
		},
		"WithLLMService": {
			apply: func() (Option, any) { s := &stubLLMService{}; return WithLLMService(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return servedService(t)(c.GetLLMService())
			},
		},
		"WithImageService": {
			apply: func() (Option, any) { s := &stubImageService{}; return WithImageService(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return servedService(t)(c.GetImageService())
			},
		},
		"WithVideoService": {
			apply: func() (Option, any) { s := &stubVideoService{}; return WithVideoService(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return servedService(t)(c.GetVideoService())
			},
		},
		"WithPMLTransformer": {
			apply: func() (Option, any) { s := &stubPMLTransformer{}; return WithPMLTransformer(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return c.GetPMLTransformer()
			},
		},
		"WithStorageService": {
			apply: func() (Option, any) { s := &stubStorageService{}; return WithStorageService(s), s },
			get: func(t *testing.T, c *bootstrap.Container) any {
				t.Helper()
				return servedService(t)(c.GetStorageService())
			},
		},
	}
}

func servedService(t *testing.T) func(any, error) any {
	t.Helper()
	return func(service any, err error) any {
		t.Helper()
		require.NoError(t, err, "the getter must return the supplied service without building a default")
		return service
	}
}

func discoverServiceOverrideOptions(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	fileSet := token.NewFileSet()
	var files []*goast.File
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fileSet, entry.Name(), nil, parser.SkipObjectResolution)
		require.NoError(t, parseErr)
		if file.Name.Name == "piko" {
			files = append(files, file)
		}
	}
	require.NotEmpty(t, files, "the root package sources must parse")

	var names []string
	for _, file := range files {
		for _, declaration := range file.Decls {
			function, isFunction := declaration.(*goast.FuncDecl)
			if !isFunction || function.Recv != nil || !function.Name.IsExported() || !strings.HasPrefix(function.Name.Name, "With") {
				continue
			}
			if isServiceOverrideSignature(function.Type) {
				names = append(names, function.Name.Name)
			}
		}
	}
	slices.Sort(names)
	return names
}

func isServiceOverrideSignature(functionType *goast.FuncType) bool {
	if functionType.Results == nil || len(functionType.Results.List) != 1 {
		return false
	}
	if result, isIdent := functionType.Results.List[0].Type.(*goast.Ident); !isIdent || result.Name != "Option" {
		return false
	}
	if functionType.Params == nil || len(functionType.Params.List) != 1 || len(functionType.Params.List[0].Names) > 1 {
		return false
	}
	var typeName string
	switch parameterType := functionType.Params.List[0].Type.(type) {
	case *goast.Ident:
		typeName = parameterType.Name
	case *goast.SelectorExpr:
		typeName = parameterType.Sel.Name
	default:
		return false
	}
	return slices.ContainsFunc(serviceTypeSuffixes, func(suffix string) bool {
		return strings.HasSuffix(typeName, suffix)
	})
}

func TestServiceOverrideOptions_EveryOptionHasACase(t *testing.T) {
	t.Parallel()

	discovered := discoverServiceOverrideOptions(t)
	require.NotEmpty(t, discovered)

	covered := slices.Sorted(maps.Keys(serviceOverrideCases()))
	for _, name := range discovered {
		_, hasCase := serviceOverrideCases()[name]
		_, exempt := nonResolvedServiceOptions[name]
		assert.True(t, hasCase || exempt,
			"%s hands the container a service but has no case in serviceOverrideCases; add one that observes it through its getter, or list it in nonResolvedServiceOptions with the reason", name)
		assert.False(t, hasCase && exempt, "%s is both covered and exempt", name)
	}
	for _, name := range covered {
		assert.Contains(t, discovered, name, "%s has a case but is no longer a service-override option", name)
	}
	for name := range nonResolvedServiceOptions {
		assert.Contains(t, discovered, name, "%s is exempt but is no longer a service-override option", name)
	}
}

func TestServiceOverrideOptions_RejectALateOverride(t *testing.T) {
	shutdown.Reset()
	t.Cleanup(shutdown.Reset)

	for name, testCase := range serviceOverrideCases() {
		t.Run(name, func(t *testing.T) {
			option, supplied := testCase.apply()
			container := bootstrap.NewContainer(option)

			assert.Same(t, supplied, testCase.get(t, container), "%s must be the service the container hands out", name)

			lateOption, late := testCase.apply()
			lateOption(container)

			resolved := testCase.get(t, container)
			assert.Same(t, supplied, resolved, "%s supplied after the service was resolved must be rejected", name)
			assert.NotSame(t, late, resolved)
		})
	}
}

func TestSchemaAccessorConstants_CoverAccessorsAll(t *testing.T) {
	t.Parallel()

	combined := SchemaAccessorPinned |
		SchemaAccessorBytes |
		SchemaAccessorReference |
		SchemaAccessorIter |
		SchemaAccessorCounts
	assert.Equal(t, SchemaAccessorsAll, combined)
}
