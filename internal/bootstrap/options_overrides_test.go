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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/logger/logger_dto"
)

func TestOverrideOptions_PopulateServerConfigOverrides(t *testing.T) {
	t.Parallel()

	headers := config.SecurityHeadersConfig{XFrameOptions: new("SAMEORIGIN")}
	cookies := config.CookieSecurityConfig{DefaultSameSite: new("Strict")}
	rateLimit := config.RateLimitConfig{Global: config.RateLimitTierConfig{RequestsPerMinute: new(42)}}
	sandbox := config.SandboxConfig{Enabled: new(false)}
	reporting := config.ReportingConfig{Enabled: new(true)}
	awsKMS := config.AWSKMSConfig{KeyID: new("aws-key")}
	gcpKMS := config.GCPKMSConfig{ProjectID: new("gcp-project")}
	otlpHeaders := map[string]string{"authorisation": "token"}

	c := NewContainer(
		WithPublicDomain("example.test"),
		WithForceHTTPS(true),
		WithRequestTimeout(30*time.Second),
		WithMaxConcurrentRequests(7),
		WithActionMaxBodyBytes(1024),
		WithMaxMultipartFormBytes(2048),
		WithDefaultMaxSSEDuration(time.Minute),
		WithAutoNextPort(true),
		WithBindAddress("127.0.0.1"),
		WithEncryptionKey("encryption-key"),
		WithDataKeyCacheTTL(time.Hour),
		WithDataKeyCacheMaxSize(99),
		WithSecurityHeaders(headers),
		WithCookieSecurity(cookies),
		WithRateLimit(rateLimit),
		WithSandbox(sandbox),
		WithReporting(reporting),
		WithCaptcha(CaptchaOptions{SecretKey: "secret", ScoreThreshold: 0.7}),
		WithAWSKMS(awsKMS),
		WithGCPKMS(gcpKMS),
		WithDeprecatedKeyIDs("old-1", "old-2"),
		WithLogger(logger_dto.Config{Level: "warn", AddSource: true}),
		WithLogLevel("debug"),
		WithDatabaseDriver("postgres"),
		WithPostgresURL("postgres://localhost/db"),
		WithPostgresMaxConns(10),
		WithPostgresMinConns(2),
		WithD1APIToken("d1-token"),
		WithD1AccountID("d1-account"),
		WithD1DatabaseID("d1-database"),
		WithOTLP(config.OtlpConfig{Protocol: new("grpc")}),
		WithOTLPEnabled(true),
		WithOTLPEndpoint("otel:4317"),
		WithOTLPProtocol("http"),
		WithOTLPTraceSampleRate(0.25),
		WithOTLPHeaders(otlpHeaders),
		WithOTLPInsecureTLS(true),
		WithHealthEnabled(true),
		WithHealthBindAddress("0.0.0.0"),
		WithHealthMetricsEnabled(true),
		WithHealthMetricsPath("/metrics"),
		WithHealthLivePath("/live"),
		WithHealthReadyPath("/ready"),
		WithHealthCheckTimeout(5*time.Second),
		WithHealthAutoNextPort(true),
		WithHealthProbePort(9191),
		WithBaseDir("/srv/site"),
		WithComponentsSourceDir("components"),
		WithPagesSourceDir("pages"),
		WithPartialsSourceDir("partials"),
		WithEmailsSourceDir("emails"),
		WithPdfsSourceDir("pdfs"),
		WithE2ESourceDir("e2e"),
		WithAssetsSourceDir("assets"),
		WithSVGProjectRoots("assets", "components/icons"),
		WithMaxPageBodyBytes(4096),
		WithI18nSourceDir("i18n"),
		WithSchemasSourceDir("wire"),
		WithBaseServePath("/base"),
		WithPartialServePath("/partials"),
		WithActionServePath("/actions"),
		WithActionCompression(true),
		WithMaxParallelBatchWorkers(3),
		WithLibServePath("/lib"),
		WithDistServePath("/dist"),
		WithArtefactServePath("/artefacts"),
		WithDefaultServeMode("render"),
		WithStoragePresign(config.StoragePresignConfig{Secret: new("initial")}),
		WithStoragePresignSecret("presign-secret"),
		WithStoragePresignDefaultExpiry(time.Minute),
		WithStoragePresignMaxExpiry(time.Hour),
		WithStoragePresignDefaultMaxSize(100),
		WithStoragePresignMaxMaxSize(200),
		WithStoragePresignRateLimit(60),
		WithI18nDefaultLocale("en-GB"),
		WithCSSImportMaxDepth(4),
		WithCSSImportMaxBytes(4096),
		WithPageOutputMaxRecords(12),
		WithGenerationCommitMaxFiles(34),
		WithClientScriptCompileMemoBytes(56),
		WithCoordinatorShutdownTimeout(7*time.Second),
		WithManifestMaxBytes(8192),
		WithASTCacheMaxFrameBytes(1<<20),
		WithASTCacheMaxPruneEntries(500),
		WithASTCacheCompression(false),
		WithI18nManifestMaxBytes(2<<20),
		WithI18nJSONFileMaxBytes(3<<20),
		WithSearchIndexMaxBytes(4<<20),
		WithSearchIndexMaxRecords(5000),
		WithSearchIndexMaxStrings(600),
		WithSearchMaxPrefixTerms(70),
		WithSearchMaxQueryBytes(800),
		WithSearchMaxQueryTerms(9),
		WithCollectionMaxBytes(10<<20),
		WithCollectionMaxItems(1100),
		WithAnnotationCacheCompression(false),
		WithAnnotationCacheMaxStringBytes(2048),
		WithAnnotationCacheMaxDepth(32),
		WithTaskDataLimits(TaskDataLimits{MaxDataBytes: 1 << 20, MaxConfigBytes: 2048, MaxDataDepth: 16, MaxDataValues: 1000}),
		WithPersistenceMaxRecordBytes(8<<20),
		WithRegistryMetadataMaxBytes(9<<20),
		WithStorageObjectMetadataMaxBytes(12288),
		WithStorageTransformerChainMaxBytes(1536),
		WithTypeLoadMaxExportEntryBytes(1<<24),
		WithTypeCacheMaxBytes(16384),
		WithTypeCacheMaxEntriesPerModule(3),
		WithGenerationCommitMaxJournalBytes(4096),
		WithGenerationMaxStagedBytes(8192),
		WithPageOutputMaxFileBytes(2048),
		WithTypeCacheMaxFileBytes(1024),
		WithTypeExportCacheMaxBytes(32768),
		WithTypeLoadGoListTimeout(9*time.Second),
		WithTypeLoadMaxGoListOutputBytes(65536),
		WithTypeLoadWorkers(5),
		WithTypeLoadDisableListingCache(true),
	)

	overrides := c.configServerOverrides
	require.NotNil(t, overrides)

	network := overrides.Network
	assert.Equal(t, "example.test", *network.PublicDomain)
	assert.True(t, *network.ForceHTTPS)
	assert.Equal(t, 30, *network.RequestTimeoutSeconds)
	assert.Equal(t, 7, *network.MaxConcurrentRequests)
	assert.Equal(t, int64(1024), *network.ActionMaxBodyBytes)
	assert.Equal(t, int64(2048), *network.MaxMultipartFormBytes)
	assert.Equal(t, 60, *network.DefaultMaxSSEDurationSeconds)
	assert.True(t, *network.AutoNextPort)
	assert.Equal(t, "127.0.0.1", *network.BindAddress)
	assert.True(t, *network.ActionCompression)
	assert.Equal(t, 4096, *network.MaxPageBodyBytes)
	assert.Equal(t, 3, *network.MaxParallelBatchWorkers)

	security := overrides.Security
	assert.Equal(t, "encryption-key", *security.EncryptionKey)
	assert.Equal(t, time.Hour, *security.DataKeyCacheTTL)
	assert.Equal(t, 99, *security.DataKeyCacheMaxSize)
	assert.Equal(t, headers, security.Headers)
	assert.Equal(t, cookies, security.Cookies)
	assert.Equal(t, rateLimit, security.RateLimit)
	assert.Equal(t, sandbox, security.Sandbox)
	assert.Equal(t, reporting, security.Reporting)
	assert.Equal(t, "secret", *security.CaptchaSecretKey)
	assert.InDelta(t, 0.7, *security.CaptchaScoreThreshold, 0.0001)
	assert.Equal(t, awsKMS, security.AWSKMS)
	assert.Equal(t, gcpKMS, security.GCPKMS)
	assert.Equal(t, []string{"old-1", "old-2"}, security.DeprecatedKeyIDs)

	assert.Equal(t, "debug", overrides.Logger.Level)
	assert.True(t, overrides.Logger.AddSource)

	database := overrides.Database
	assert.Equal(t, "postgres", *database.Driver)
	assert.Equal(t, "postgres://localhost/db", *database.Postgres.URL)
	assert.Equal(t, int32(10), *database.Postgres.MaxConns)
	assert.Equal(t, int32(2), *database.Postgres.MinConns)
	assert.Equal(t, "d1-token", *database.D1.APIToken)
	assert.Equal(t, "d1-account", *database.D1.AccountID)
	assert.Equal(t, "d1-database", *database.D1.DatabaseID)

	otlp := overrides.Otlp
	assert.True(t, *otlp.Enabled)
	assert.Equal(t, "otel:4317", *otlp.Endpoint)
	assert.Equal(t, "http", *otlp.Protocol)
	assert.InDelta(t, 0.25, *otlp.TraceSampleRate, 0.0001)
	assert.Equal(t, otlpHeaders, otlp.Headers)
	assert.True(t, *otlp.TLS.Insecure)

	health := overrides.HealthProbe
	assert.True(t, *health.Enabled)
	assert.Equal(t, "0.0.0.0", *health.BindAddress)
	assert.True(t, *health.MetricsEnabled)
	assert.Equal(t, "/metrics", *health.MetricsPath)
	assert.Equal(t, "/live", *health.LivePath)
	assert.Equal(t, "/ready", *health.ReadyPath)
	assert.Equal(t, 5, *health.CheckTimeoutSeconds)
	assert.True(t, *health.AutoNextPort)
	assert.Equal(t, "9191", *health.Port)

	paths := overrides.Paths
	assert.Equal(t, "/srv/site", *paths.BaseDir)
	assert.Equal(t, "components", *paths.ComponentsSourceDir)
	assert.Equal(t, "pages", *paths.PagesSourceDir)
	assert.Equal(t, "partials", *paths.PartialsSourceDir)
	assert.Equal(t, "emails", *paths.EmailsSourceDir)
	assert.Equal(t, "pdfs", *paths.PdfsSourceDir)
	assert.Equal(t, "e2e", *paths.E2ESourceDir)
	assert.Equal(t, "assets", *paths.AssetsSourceDir)
	assert.Equal(t, []string{"assets", "components/icons"}, paths.SVGProjectRoots)
	assert.Equal(t, "i18n", *paths.I18nSourceDir)
	assert.Equal(t, "wire", *paths.SchemasSourceDir)
	assert.Equal(t, "/base", *paths.BaseServePath)
	assert.Equal(t, "/partials", *paths.PartialServePath)
	assert.Equal(t, "/actions", *paths.ActionServePath)
	assert.Equal(t, "/lib", *paths.LibServePath)
	assert.Equal(t, "/dist", *paths.DistServePath)
	assert.Equal(t, "/artefacts", *paths.ArtefactServePath)

	assert.Equal(t, "render", *overrides.Build.DefaultServeMode)
	assert.Equal(t, 4, *overrides.Build.CSSImportMaxDepth)
	assert.Equal(t, 4096, *overrides.Build.CSSImportMaxBytes)
	assert.Equal(t, 12, *overrides.Build.PageOutputMaxRecords)
	assert.Equal(t, 34, *overrides.Build.GenerationCommitMaxFiles)
	assert.Equal(t, 56, *overrides.Build.ClientScriptCompileMemoBytes)
	assert.Equal(t, 7, *overrides.Build.CoordinatorShutdownTimeout)
	assert.Equal(t, 8192, *overrides.Build.ManifestMaxBytes)
	assert.Equal(t, int64(1<<20), *overrides.Build.ASTCacheMaxFrameBytes)
	assert.Equal(t, 500, *overrides.Build.ASTCacheMaxPruneEntries)
	assert.False(t, *overrides.Build.ASTCacheCompression)
	assert.Equal(t, int64(2<<20), *overrides.Build.I18nManifestMaxBytes)
	assert.Equal(t, int64(3<<20), *overrides.Build.I18nJSONFileMaxBytes)
	assert.Equal(t, int64(4<<20), *overrides.Build.SearchIndexMaxBytes)
	assert.Equal(t, int64(5000), *overrides.Build.SearchIndexMaxRecords)
	assert.Equal(t, 600, *overrides.Build.SearchIndexMaxStrings)
	assert.Equal(t, 70, *overrides.Build.SearchMaxPrefixTerms)
	assert.Equal(t, 800, *overrides.Build.SearchMaxQueryBytes)
	assert.Equal(t, 9, *overrides.Build.SearchMaxQueryTerms)
	assert.Equal(t, int64(10<<20), *overrides.Build.CollectionMaxBytes)
	assert.Equal(t, 1100, *overrides.Build.CollectionMaxItems)
	assert.False(t, *overrides.Build.AnnotationCacheCompression)
	assert.Equal(t, 2048, *overrides.Build.AnnotationCacheMaxStringBytes)
	assert.Equal(t, 32, *overrides.Build.AnnotationCacheMaxDepth)
	assert.Equal(t, int64(1<<20), *overrides.Build.TaskDataMaxBytes)
	assert.Equal(t, int64(2048), *overrides.Build.TaskConfigMaxBytes)
	assert.Equal(t, 16, *overrides.Build.TaskDataMaxDepth)
	assert.Equal(t, 1000, *overrides.Build.TaskDataMaxValues)
	assert.Equal(t, int64(8<<20), *overrides.Build.PersistenceMaxRecordBytes)
	assert.Equal(t, int64(9<<20), *overrides.Build.RegistryMetadataMaxBytes)
	assert.Equal(t, int64(12288), *overrides.Build.StorageObjectMetadataMaxBytes)
	assert.Equal(t, int64(1536), *overrides.Build.StorageTransformerChainMaxBytes)
	assert.Equal(t, int64(1<<24), *overrides.Build.TypeLoadMaxExportEntryBytes)
	assert.Equal(t, 16384, *overrides.Build.TypeCacheMaxBytes)
	assert.Equal(t, 3, *overrides.Build.TypeCacheMaxEntriesPerModule)
	assert.Equal(t, int64(4096), *overrides.Build.GenerationCommitMaxJournalBytes)
	assert.Equal(t, int64(8192), *overrides.Build.GenerationMaxStagedBytes)
	assert.Equal(t, int64(2048), *overrides.Build.PageOutputMaxFileBytes)
	assert.Equal(t, int64(1024), *overrides.Build.TypeCacheMaxFileBytes)
	assert.Equal(t, int64(32768), *overrides.Build.TypeExportCacheMaxBytes)
	assert.Equal(t, 9, *overrides.Build.TypeLoadGoListTimeout)
	assert.Equal(t, 65536, *overrides.Build.TypeLoadMaxGoListOutputBytes)
	assert.Equal(t, 5, *overrides.Build.TypeLoadWorkers)
	assert.True(t, *overrides.Build.TypeLoadDisableListingCache)

	presign := overrides.Storage.Presign
	assert.Equal(t, "presign-secret", *presign.Secret)
	assert.Equal(t, time.Minute, *presign.DefaultExpiry)
	assert.Equal(t, time.Hour, *presign.MaxExpiry)
	assert.Equal(t, int64(100), *presign.DefaultMaxSize)
	assert.Equal(t, int64(200), *presign.MaxMaxSize)
	assert.Equal(t, 60, *presign.RateLimitPerMinute)

	assert.Equal(t, "en-GB", *overrides.I18nDefaultLocale)
}

func TestWithCaptcha_ZeroScoreThresholdKeepsDefault(t *testing.T) {
	t.Parallel()

	c := NewContainer(WithCaptcha(CaptchaOptions{SecretKey: "secret"}))

	require.NotNil(t, c.configServerOverrides)
	assert.Equal(t, "secret", *c.configServerOverrides.Security.CaptchaSecretKey)
	assert.Nil(t, c.configServerOverrides.Security.CaptchaScoreThreshold)
}

func TestWithCaptcha_NegativeScoreThresholdFailsValidation(t *testing.T) {
	t.Parallel()

	c := NewContainer(WithCaptcha(CaptchaOptions{ScoreThreshold: -0.5}))

	err := c.ValidateProviderConfiguration()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "captcha score threshold")
}

func TestWithActiveKeyID_SetsTheActiveKey(t *testing.T) {
	t.Parallel()

	keyID := "alias/piko-data"
	c := NewContainer(WithActiveKeyID(keyID))

	require.NotNil(t, c.configServerOverrides.Security.ActiveKeyID)
	assert.Equal(t, "alias/piko-data", *c.configServerOverrides.Security.ActiveKeyID)
}

func TestWithMaxActionQueryArguments(t *testing.T) {
	t.Parallel()

	c := NewContainer(WithMaxActionQueryArguments(250))

	require.NotNil(t, c.configServerOverrides.Network.MaxActionQueryArguments)
	assert.Equal(t, 250, *c.configServerOverrides.Network.MaxActionQueryArguments)
	require.NoError(t, c.ValidateProviderConfiguration())
}

func TestWithMaxActionQueryArguments_RejectsANonPositiveLimit(t *testing.T) {
	t.Parallel()

	for _, limit := range []int{0, -1} {
		c := NewContainer(WithMaxActionQueryArguments(limit))

		err := c.ValidateProviderConfiguration()

		require.Error(t, err, "limit %d must be rejected", limit)
		assert.Contains(t, err.Error(), "max action query arguments")
	}
}

func TestOverrideOptions_SetServerConfigFields(t *testing.T) {
	headers := config.SecurityHeadersConfig{XFrameOptions: new("SAMEORIGIN")}
	cookies := config.CookieSecurityConfig{DefaultSameSite: new("Strict")}
	rateLimit := config.RateLimitConfig{Enabled: new(true)}
	sandbox := config.SandboxConfig{Enabled: new(false)}
	reporting := config.ReportingConfig{Enabled: new(true)}
	awsKMS := config.AWSKMSConfig{KeyID: new("aws-key")}
	gcpKMS := config.GCPKMSConfig{ProjectID: new("gcp-project")}
	otlp := config.OtlpConfig{Protocol: new("grpc")}
	presign := config.StoragePresignConfig{Secret: new("presign-secret")}
	loggerConfig := logger_dto.Config{Level: "debug"}

	testCases := []struct {
		option Option
		check  func(t *testing.T, overrides *ServerConfig)
		name   string
	}{
		{name: "public domain", option: WithPublicDomain("example.com"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "example.com", *o.Network.PublicDomain)
		}},
		{name: "force https", option: WithForceHTTPS(true), check: func(t *testing.T, o *ServerConfig) {
			assert.True(t, *o.Network.ForceHTTPS)
		}},
		{name: "request timeout", option: WithRequestTimeout(90 * time.Second), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, 90, *o.Network.RequestTimeoutSeconds)
		}},
		{name: "max concurrent requests", option: WithMaxConcurrentRequests(64), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, 64, *o.Network.MaxConcurrentRequests)
		}},
		{name: "action max body bytes", option: WithActionMaxBodyBytes(2048), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, int64(2048), *o.Network.ActionMaxBodyBytes)
		}},
		{name: "max multipart form bytes", option: WithMaxMultipartFormBytes(4096), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, int64(4096), *o.Network.MaxMultipartFormBytes)
		}},
		{name: "default max sse duration", option: WithDefaultMaxSSEDuration(2 * time.Minute), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, 120, *o.Network.DefaultMaxSSEDurationSeconds)
		}},
		{name: "auto next port", option: WithAutoNextPort(true), check: func(t *testing.T, o *ServerConfig) {
			assert.True(t, *o.Network.AutoNextPort)
		}},
		{name: "bind address", option: WithBindAddress("127.0.0.1"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "127.0.0.1", *o.Network.BindAddress)
		}},
		{name: "action compression", option: WithActionCompression(true), check: func(t *testing.T, o *ServerConfig) {
			assert.True(t, *o.Network.ActionCompression)
		}},
		{name: "max parallel batch workers", option: WithMaxParallelBatchWorkers(8), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, 8, *o.Network.MaxParallelBatchWorkers)
		}},
		{name: "encryption key", option: WithEncryptionKey("secret-key"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "secret-key", *o.Security.EncryptionKey)
		}},
		{name: "data key cache ttl", option: WithDataKeyCacheTTL(time.Hour), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, time.Hour, *o.Security.DataKeyCacheTTL)
		}},
		{name: "data key cache max size", option: WithDataKeyCacheMaxSize(32), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, 32, *o.Security.DataKeyCacheMaxSize)
		}},
		{name: "security headers", option: WithSecurityHeaders(headers), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, headers, o.Security.Headers)
		}},
		{name: "cookie security", option: WithCookieSecurity(cookies), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, cookies, o.Security.Cookies)
		}},
		{name: "rate limit", option: WithRateLimit(rateLimit), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, rateLimit, o.Security.RateLimit)
		}},
		{name: "sandbox", option: WithSandbox(sandbox), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, sandbox, o.Security.Sandbox)
		}},
		{name: "reporting", option: WithReporting(reporting), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, reporting, o.Security.Reporting)
		}},
		{name: "aws kms", option: WithAWSKMS(awsKMS), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, awsKMS, o.Security.AWSKMS)
		}},
		{name: "gcp kms", option: WithGCPKMS(gcpKMS), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, gcpKMS, o.Security.GCPKMS)
		}},
		{name: "deprecated key ids", option: WithDeprecatedKeyIDs("old-1", "old-2"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, []string{"old-1", "old-2"}, o.Security.DeprecatedKeyIDs)
		}},
		{name: "log level", option: WithLogLevel("warn"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "warn", o.Logger.Level)
		}},
		{name: "logger", option: WithLogger(loggerConfig), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, loggerConfig, o.Logger)
		}},
		{name: "database driver", option: WithDatabaseDriver("postgres"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "postgres", *o.Database.Driver)
		}},
		{name: "postgres url", option: WithPostgresURL("postgres://localhost/db"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "postgres://localhost/db", *o.Database.Postgres.URL)
		}},
		{name: "postgres max conns", option: WithPostgresMaxConns(20), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, int32(20), *o.Database.Postgres.MaxConns)
		}},
		{name: "postgres min conns", option: WithPostgresMinConns(2), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, int32(2), *o.Database.Postgres.MinConns)
		}},
		{name: "d1 api token", option: WithD1APIToken("token"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "token", *o.Database.D1.APIToken)
		}},
		{name: "d1 account id", option: WithD1AccountID("account"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "account", *o.Database.D1.AccountID)
		}},
		{name: "d1 database id", option: WithD1DatabaseID("database"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "database", *o.Database.D1.DatabaseID)
		}},
		{name: "otlp", option: WithOTLP(otlp), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, otlp, o.Otlp)
		}},
		{name: "otlp enabled", option: WithOTLPEnabled(true), check: func(t *testing.T, o *ServerConfig) {
			assert.True(t, *o.Otlp.Enabled)
		}},
		{name: "otlp endpoint", option: WithOTLPEndpoint("collector:4317"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "collector:4317", *o.Otlp.Endpoint)
		}},
		{name: "otlp protocol", option: WithOTLPProtocol("grpc"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "grpc", *o.Otlp.Protocol)
		}},
		{name: "otlp trace sample rate", option: WithOTLPTraceSampleRate(0.25), check: func(t *testing.T, o *ServerConfig) {
			assert.InDelta(t, 0.25, *o.Otlp.TraceSampleRate, 0)
		}},
		{name: "otlp headers", option: WithOTLPHeaders(map[string]string{"key": "value"}), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, map[string]string{"key": "value"}, o.Otlp.Headers)
		}},
		{name: "otlp insecure tls", option: WithOTLPInsecureTLS(true), check: func(t *testing.T, o *ServerConfig) {
			assert.True(t, *o.Otlp.TLS.Insecure)
		}},
		{name: "health enabled", option: WithHealthEnabled(false), check: func(t *testing.T, o *ServerConfig) {
			assert.False(t, *o.HealthProbe.Enabled)
		}},
		{name: "health bind address", option: WithHealthBindAddress("0.0.0.0"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "0.0.0.0", *o.HealthProbe.BindAddress)
		}},
		{name: "health metrics enabled", option: WithHealthMetricsEnabled(true), check: func(t *testing.T, o *ServerConfig) {
			assert.True(t, *o.HealthProbe.MetricsEnabled)
		}},
		{name: "health metrics path", option: WithHealthMetricsPath("/m"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "/m", *o.HealthProbe.MetricsPath)
		}},
		{name: "health live path", option: WithHealthLivePath("/l"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "/l", *o.HealthProbe.LivePath)
		}},
		{name: "health ready path", option: WithHealthReadyPath("/r"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "/r", *o.HealthProbe.ReadyPath)
		}},
		{name: "health check timeout", option: WithHealthCheckTimeout(7 * time.Second), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, 7, *o.HealthProbe.CheckTimeoutSeconds)
		}},
		{name: "health auto next port", option: WithHealthAutoNextPort(true), check: func(t *testing.T, o *ServerConfig) {
			assert.True(t, *o.HealthProbe.AutoNextPort)
		}},
		{name: "health probe port", option: WithHealthProbePort(9090), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "9090", *o.HealthProbe.Port)
		}},
		{name: "base dir", option: WithBaseDir("/srv/app"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "/srv/app", *o.Paths.BaseDir)
		}},
		{name: "components source dir", option: WithComponentsSourceDir("c"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "c", *o.Paths.ComponentsSourceDir)
		}},
		{name: "pages source dir", option: WithPagesSourceDir("p"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "p", *o.Paths.PagesSourceDir)
		}},
		{name: "partials source dir", option: WithPartialsSourceDir("pa"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "pa", *o.Paths.PartialsSourceDir)
		}},
		{name: "emails source dir", option: WithEmailsSourceDir("e"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "e", *o.Paths.EmailsSourceDir)
		}},
		{name: "pdfs source dir", option: WithPdfsSourceDir("pdf"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "pdf", *o.Paths.PdfsSourceDir)
		}},
		{name: "e2e source dir", option: WithE2ESourceDir("e2e"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "e2e", *o.Paths.E2ESourceDir)
		}},
		{name: "assets source dir", option: WithAssetsSourceDir("a"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "a", *o.Paths.AssetsSourceDir)
		}},
		{name: "i18n source dir", option: WithI18nSourceDir("i"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "i", *o.Paths.I18nSourceDir)
		}},
		{name: "base serve path", option: WithBaseServePath("/base"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "/base", *o.Paths.BaseServePath)
		}},
		{name: "partial serve path", option: WithPartialServePath("/partial"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "/partial", *o.Paths.PartialServePath)
		}},
		{name: "action serve path", option: WithActionServePath("/action"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "/action", *o.Paths.ActionServePath)
		}},
		{name: "lib serve path", option: WithLibServePath("/lib"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "/lib", *o.Paths.LibServePath)
		}},
		{name: "dist serve path", option: WithDistServePath("/dist"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "/dist", *o.Paths.DistServePath)
		}},
		{name: "artefact serve path", option: WithArtefactServePath("/artefact"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "/artefact", *o.Paths.ArtefactServePath)
		}},
		{name: "default serve mode", option: WithDefaultServeMode("render"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "render", *o.Build.DefaultServeMode)
		}},
		{name: "storage presign", option: WithStoragePresign(presign), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, presign, o.Storage.Presign)
		}},
		{name: "storage presign secret", option: WithStoragePresignSecret("s"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "s", *o.Storage.Presign.Secret)
		}},
		{name: "storage presign default expiry", option: WithStoragePresignDefaultExpiry(time.Minute), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, time.Minute, *o.Storage.Presign.DefaultExpiry)
		}},
		{name: "storage presign max expiry", option: WithStoragePresignMaxExpiry(time.Hour), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, time.Hour, *o.Storage.Presign.MaxExpiry)
		}},
		{name: "storage presign default max size", option: WithStoragePresignDefaultMaxSize(100), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, int64(100), *o.Storage.Presign.DefaultMaxSize)
		}},
		{name: "storage presign max max size", option: WithStoragePresignMaxMaxSize(200), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, int64(200), *o.Storage.Presign.MaxMaxSize)
		}},
		{name: "storage presign rate limit", option: WithStoragePresignRateLimit(30), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, 30, *o.Storage.Presign.RateLimitPerMinute)
		}},
		{name: "i18n default locale", option: WithI18nDefaultLocale("en-GB"), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, "en-GB", *o.I18nDefaultLocale)
		}},
		{name: "css import max depth", option: WithCSSImportMaxDepth(5), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, 5, *o.Build.CSSImportMaxDepth)
		}},
		{name: "css import max bytes", option: WithCSSImportMaxBytes(1024), check: func(t *testing.T, o *ServerConfig) {
			assert.Equal(t, 1024, *o.Build.CSSImportMaxBytes)
		}},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := &Container{}

			tc.option(c)

			require.NotNil(t, c.configServerOverrides)
			tc.check(t, c.configServerOverrides)
		})
	}
}

func TestOverrideOptions_AccumulateOnOneServerConfig(t *testing.T) {
	c := NewContainer(WithBindAddress("127.0.0.1"), WithLogLevel("error"))

	require.NotNil(t, c.configServerOverrides)
	assert.Equal(t, "127.0.0.1", *c.configServerOverrides.Network.BindAddress)
	assert.Equal(t, "error", c.configServerOverrides.Logger.Level)
}

func TestWithCaptcha_SetsTheSecretAndOnlyPositiveThreshold(t *testing.T) {
	testCases := []struct {
		expectedThreshold *float64
		name              string
		options           CaptchaOptions
	}{
		{name: "positive threshold", options: CaptchaOptions{SecretKey: "secret", ScoreThreshold: 0.5}, expectedThreshold: new(0.5)},
		{name: "zero threshold keeps provider default", options: CaptchaOptions{SecretKey: "secret"}},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := &Container{}

			WithCaptcha(tc.options)(c)

			security := c.configServerOverrides.Security
			assert.Equal(t, "secret", *security.CaptchaSecretKey)
			assert.Equal(t, tc.expectedThreshold, security.CaptchaScoreThreshold)
		})
	}
}
