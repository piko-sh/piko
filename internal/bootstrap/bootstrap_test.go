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
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/config/config_domain"
	"piko.sh/piko/internal/monitoring/monitoring_domain"
	"piko.sh/piko/internal/shutdown"
)

type otelStubMonitoringService struct {
	monitoring_domain.MonitoringService
}

type otelStubMetricsExporter struct {
	monitoring_domain.MetricsExporter
}

func (*otelStubMonitoringService) SpanProcessor() monitoring_domain.SpanProcessor { return nil }

func (*otelStubMonitoringService) MetricsReader() monitoring_domain.MetricReader { return nil }

func (*otelStubMetricsExporter) Reader() monitoring_domain.MetricReader { return nil }

type noopSpanProcessor struct{}

func (*noopSpanProcessor) Shutdown(context.Context) error { return nil }

func (*noopSpanProcessor) ForceFlush(context.Context) error { return nil }

func TestBuildersDispatchTable(t *testing.T) {

	expectedModes := []string{runModeProd, runModeDev, runModeDevInterpreted}

	for _, mode := range expectedModes {
		t.Run("mode_"+mode, func(t *testing.T) {
			builder, ok := builders[mode]
			assert.True(t, ok, "expected builder for mode %q to be registered", mode)
			assert.NotNil(t, builder, "builder for mode %q should not be nil", mode)
		})
	}

	assert.Len(t, builders, len(expectedModes), "unexpected number of registered builders")
}

func TestRunModeConstants(t *testing.T) {

	assert.Equal(t, "dev", runModeDev)
	assert.Equal(t, "dev-i", runModeDevInterpreted)
	assert.Equal(t, "prod", runModeProd)
}

func TestManifestConstants(t *testing.T) {

	assert.Equal(t, "manifest.bin", manifestFilenameBinary)
}

func TestWithCSRFSecret(t *testing.T) {
	container := &Container{}
	secret := []byte("my-secret-key")

	opt := WithCSRFSecret(secret)
	opt(container)

	require.NotNil(t, container.csrfSecretKeyProvider)
	result := container.csrfSecretKeyProvider()
	assert.Equal(t, secret, result)
}

func TestWithMemoryRegistryCache(t *testing.T) {
	container := &Container{}

	opt := WithMemoryRegistryCache()
	opt(container)

	require.NotNil(t, container.registryMetadataCacheConfig)
	assert.Equal(t, uint64(defaultRegistryCacheSizeMB*megabyte), container.registryMetadataCacheConfig.MaxWeight)
	assert.Equal(t, int64(defaultRegistryCacheTTLMinutes*60*1e9), int64(container.registryMetadataCacheConfig.TTL))
	assert.True(t, container.registryMetadataCacheConfig.StatsEnabled)
}

func TestWithValidator(t *testing.T) {
	container := &Container{}
	customValidator := &testStructValidator{}

	opt := WithValidator(customValidator)
	opt(container)

	assert.Same(t, customValidator, container.validatorOverride)
}

type testStructValidator struct{}

func (*testStructValidator) Struct(any) error { return nil }

func TestNewContainer(t *testing.T) {
	container := NewContainer()

	assert.NotNil(t, container)
	assert.NotNil(t, container.metadataCacheProvider)
	assert.NotNil(t, container.csrfSecretKeyProvider)
}

func TestNewContainerWithOptions(t *testing.T) {
	secret := []byte("test-secret")

	container := NewContainer(
		WithCSRFSecret(secret),
		WithMemoryRegistryCache(),
	)

	assert.NotNil(t, container)
	assert.Equal(t, secret, container.csrfSecretKeyProvider())
	assert.NotNil(t, container.registryMetadataCacheConfig)
}

func TestBuildOperationHasPublicEntryPoint(t *testing.T) {
	tests := []struct {
		name        string
		entryPoints []annotator_dto.EntryPoint
		expected    bool
	}{
		{
			name:        "empty entry points",
			entryPoints: []annotator_dto.EntryPoint{},
			expected:    false,
		},
		{
			name: "only private partials",
			entryPoints: []annotator_dto.EntryPoint{
				{Path: "partials/header.pk", IsPage: false, IsPublic: false},
				{Path: "partials/footer.pk", IsPage: false, IsPublic: false},
			},
			expected: false,
		},
		{
			name: "has public page",
			entryPoints: []annotator_dto.EntryPoint{
				{Path: "pages/index.pk", IsPage: true, IsPublic: true},
			},
			expected: true,
		},
		{
			name: "has explicitly public partial",
			entryPoints: []annotator_dto.EntryPoint{
				{Path: "partials/card.pk", IsPage: false, IsPublic: true},
			},
			expected: true,
		},
		{
			name: "mixed public page and private partial",
			entryPoints: []annotator_dto.EntryPoint{
				{Path: "partials/header.pk", IsPage: false, IsPublic: false},
				{Path: "pages/index.pk", IsPage: true, IsPublic: true},
			},
			expected: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			op := &buildOperation{
				entryPoints: tc.entryPoints,
			}
			result := op.hasPublicEntryPoint()
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestServiceProbesTable(t *testing.T) {

	expectedServices := []string{
		"RegistryService",
		"CollectionService",
		"OrchestratorService",
		"EventsProvider",
		"StorageService",
		"EmailService",
		"CryptoService",
		"CacheService",
		"SEOService",
		"ImageService",
		"VideoService",
		"LLMService",
		"DatabaseService",
		"CaptchaService",
		"SpamDetectService",
	}

	serviceNames := make(map[string]bool)
	for _, probe := range serviceProbes {
		serviceNames[probe.name] = true
		assert.NotNil(t, probe.getter, "getter for %q should not be nil", probe.name)
	}

	for _, expected := range expectedServices {
		assert.True(t, serviceNames[expected], "expected service %q in serviceProbes table", expected)
	}

	assert.Len(t, serviceProbes, len(expectedServices), "unexpected number of service probes")
}

func TestConfigAndContainer_ResolvesTheServerAndWebsiteConfiguration(t *testing.T) {
	useGlobalContainer(t, nil)
	runGlobalShutdownOnCleanup(t)
	baseDir := t.TempDir()
	website := config.WebsiteConfig{Name: "Example"}

	container, err := ConfigAndContainer(
		context.Background(),
		&Dependencies{AppRouter: chi.NewRouter()},
		WithBaseDir(baseDir),
		WithPort(9999),
		WithWebsiteConfig(website),
		WithAutoMemoryLimit(func() (int64, error) { return 256 << 20, nil }),
		WithSpanProcessor(&stubOptionsSpanProcessor{}),
	)

	require.NoError(t, err)
	require.NotNil(t, container)
	assert.Equal(t, baseDir, *container.GetServerConfig().Paths.BaseDir)
	assert.Equal(t, "9999", *container.GetServerConfig().Network.Port)
	assert.Equal(t, "Example", container.GetWebsiteConfig().Name)
}

func TestConfigAndContainer_UsesDefaultWebsiteConfiguration(t *testing.T) {
	useGlobalContainer(t, nil)
	runGlobalShutdownOnCleanup(t)

	container, err := ConfigAndContainer(
		context.Background(),
		&Dependencies{AppRouter: chi.NewRouter()},
		WithBaseDir(t.TempDir()),
		WithAutoMemoryLimit(func() (int64, error) { return 0, errors.New("no cgroup limit") }),
	)

	require.NoError(t, err)
	assert.Empty(t, container.GetWebsiteConfig().Name)
}

func TestConfigAndContainer_RejectsBadInput(t *testing.T) {
	notADirectory := filepath.Join(t.TempDir(), "file.txt")
	require.NoError(t, os.WriteFile(notADirectory, []byte("x"), 0o600))

	testCases := []struct {
		deps        *Dependencies
		name        string
		wantErrText string
		options     []Option
	}{
		{
			name:        "missing router",
			deps:        &Dependencies{},
			wantErrText: "appRouter dependency cannot be nil",
		},
		{
			name:        "missing base directory",
			deps:        &Dependencies{AppRouter: chi.NewRouter()},
			options:     []Option{WithBaseDir(filepath.Join(t.TempDir(), "absent"))},
			wantErrText: "website base directory not found",
		},
		{
			name:        "base directory is a file",
			deps:        &Dependencies{AppRouter: chi.NewRouter()},
			options:     []Option{WithBaseDir(notADirectory)},
			wantErrText: "baseDir is not a directory",
		},
		{
			name:        "invalid provider configuration",
			deps:        &Dependencies{AppRouter: chi.NewRouter()},
			options:     []Option{func(c *Container) { c.SetEmailDefaultProvider("missing") }},
			wantErrText: "validating provider configuration",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			shutdown.Reset()
			t.Cleanup(shutdown.Reset)

			container, err := ConfigAndContainer(context.Background(), testCase.deps, testCase.options...)

			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.wantErrText)
			assert.Nil(t, container)
		})
	}
}

func TestDaemon_RejectsAnUnknownRunMode(t *testing.T) {
	t.Parallel()

	container := NewContainer()

	daemon, err := Daemon(t.Context(), "staging", container, &Dependencies{})

	require.Error(t, err)
	assert.Contains(t, err.Error(), `invalid or unknown run mode: "staging"`)
	assert.Nil(t, daemon)
	assert.False(t, container.daemonAssembled)
}

func TestBuildOtelSetupOptions_CollectsTheConfiguredComponents(t *testing.T) {
	t.Parallel()

	t.Run("nothing configured", func(t *testing.T) {
		t.Parallel()

		assert.Nil(t, buildOtelSetupOptions(t.Context(), NewContainer()))
	})

	t.Run("an extra span processor only", func(t *testing.T) {
		t.Parallel()

		c := NewContainer()
		processor := &noopSpanProcessor{}
		c.AddSpanProcessor(processor)

		options := buildOtelSetupOptions(t.Context(), c)

		require.NotNil(t, options)
		require.Len(t, options.AdditionalSpanProcessors, 1)
		assert.Same(t, processor, options.AdditionalSpanProcessors[0])
		assert.Empty(t, options.AdditionalMetricReaders)
	})

	t.Run("monitoring, a metrics exporter and an extra span processor", func(t *testing.T) {
		t.Parallel()

		c := NewContainer()
		c.SetMonitoringService(&otelStubMonitoringService{})
		c.SetMetricsExporter(&otelStubMetricsExporter{})
		c.AddSpanProcessor(&stubOptionsSpanProcessor{})

		options := buildOtelSetupOptions(t.Context(), c)

		require.NotNil(t, options)
		assert.Len(t, options.AdditionalSpanProcessors, 2)
		assert.Len(t, options.AdditionalMetricReaders, 2)
	})
}

type prefixedTestResolver struct {
	values map[string]string
}

func (*prefixedTestResolver) GetPrefix() string { return "test:" }

func (r *prefixedTestResolver) Resolve(_ context.Context, value string) (string, error) {
	return r.values[value], nil
}

func TestResolveServerConfig_ResolvesOptionPlaceholders(t *testing.T) {
	t.Cleanup(config_domain.ResetGlobalResolverRegistry)

	baseDir := t.TempDir()
	t.Setenv("PIKO_TEST_RESOLVER_BASE_DIR", baseDir)

	c := NewContainer(
		WithBaseDir("env:PIKO_TEST_RESOLVER_BASE_DIR"),
		WithPublicDomain("test:domain"),
		WithConfigResolvers(&prefixedTestResolver{values: map[string]string{"domain": "example.com"}}),
	)

	_, err := resolveServerConfig(&c.serverConfig, c.configServerOverrides, c.configResolvers)
	require.NoError(t, err)

	require.NotNil(t, c.serverConfig.Paths.BaseDir)
	assert.Equal(t, baseDir, *c.serverConfig.Paths.BaseDir)
	require.NotNil(t, c.serverConfig.Network.PublicDomain)
	assert.Equal(t, "example.com", *c.serverConfig.Network.PublicDomain)

	assert.Equal(t, "test:domain", *c.configServerOverrides.Network.PublicDomain,
		"the override struct must keep the raw placeholder")
}

func TestRegisterConfigResolvers_ReachesSecrets(t *testing.T) {
	t.Cleanup(config_domain.ResetGlobalResolverRegistry)
	t.Cleanup(config_domain.ResetSecretManager)

	resolver := &prefixedTestResolver{values: map[string]string{"api-key": "s3cret"}}
	require.NoError(t, registerConfigResolvers([]config_domain.Resolver{resolver}))

	var secret config_domain.Secret[string]
	require.NoError(t, secret.UnmarshalText([]byte("test:api-key")))

	handle, err := secret.Acquire(t.Context())
	require.NoError(t, err)
	defer handle.Release()

	value, err := handle.Value()
	require.NoError(t, err)
	assert.Equal(t, "s3cret", value)
}
