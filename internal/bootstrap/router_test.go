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
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/captcha/captcha_domain"
	"piko.sh/piko/internal/captcha/captcha_dto"
	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/pagecontract/pagecontract_adapters"
	"piko.sh/piko/internal/provider/provider_domain"
	"piko.sh/piko/internal/security/security_domain"
	"piko.sh/piko/internal/security/security_dto"
	"piko.sh/piko/internal/storage/storage_domain"
	"piko.sh/piko/internal/templater/templater_domain"
)

type presignConfiguredStorage struct {
	storage_domain.Service
	config storage_domain.PresignConfig
}

func (s *presignConfiguredStorage) GetPresignConfig() storage_domain.PresignConfig {
	return s.config
}

func newPresignConfig(secret string, perMinute int) storage_domain.PresignConfig {
	config := storage_domain.DefaultPresignConfig()
	config.Secret = []byte(secret)
	config.RateLimitPerMinute = perMinute
	return config
}

func TestPresignConfigFor(t *testing.T) {
	configured := newPresignConfig("secret", 30)

	testCases := []struct {
		storage storage_domain.Service
		name    string
		want    storage_domain.PresignConfig
	}{
		{name: "uses the storage service's own configuration", storage: &presignConfiguredStorage{config: configured}, want: configured},
		{name: "falls back to the defaults", storage: &stubStorageService{}, want: storage_domain.DefaultPresignConfig()},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, presignConfigFor(tc.storage))
		})
	}
}

func TestNewPresignHandlers(t *testing.T) {
	testCases := []struct {
		storage         storage_domain.Service
		rateLimit       security_domain.RateLimitService
		name            string
		wantUpload      bool
		wantPublic      bool
		storageUnusable bool
	}{
		{name: "no storage service disables every handler", storageUnusable: true},
		{
			name:       "no presign secret leaves only public downloads",
			storage:    &presignConfiguredStorage{config: newPresignConfig("", 0)},
			wantPublic: true,
		},
		{
			name:       "a presign secret enables every handler",
			storage:    &presignConfiguredStorage{config: newPresignConfig("secret", 0)},
			rateLimit:  &security_domain.MockRateLimitService{},
			wantUpload: true,
			wantPublic: true,
		},
		{
			name:       "a presign rate limit without a service is reported but does not disable uploads",
			storage:    &presignConfiguredStorage{config: newPresignConfig("secret", 30)},
			wantUpload: true,
			wantPublic: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := NewContainer()
			if tc.storageUnusable {
				c.storageOnce.Do(func() {})
				c.storageErr = errors.New("storage unavailable")
			} else {
				c.SetStorageService(tc.storage)
			}

			upload, download, public := newPresignHandlers(t.Context(), c, tc.rateLimit)

			assert.Equal(t, tc.wantUpload, upload != nil, "upload handler")
			assert.Equal(t, tc.wantUpload, download != nil, "download handler")
			assert.Equal(t, tc.wantPublic, public != nil, "public download handler")
		})
	}
}

func TestNewActionResponseCache(t *testing.T) {
	t.Run("builds a weighted cache from the cache service", func(t *testing.T) {
		c := NewContainer()

		cache := newActionResponseCache(t.Context(), c)

		require.NotNil(t, cache)
		t.Cleanup(func() { _ = cache.Close(context.Background()) })
		require.NoError(t, cache.SetWithTTL(t.Context(), "response", []byte("{}"), time.Minute))
		value, found, err := cache.GetIfPresent(t.Context(), "response")
		require.NoError(t, err)
		assert.True(t, found)
		assert.Equal(t, []byte("{}"), value)
	})

	t.Run("disables caching without a cache service", func(t *testing.T) {
		c := NewContainer()
		c.cacheOnce.Do(func() {})
		c.cacheErr = errors.New("cache unavailable")

		assert.Nil(t, newActionResponseCache(t.Context(), c))
	})
}

func TestCreateManifestProvider(t *testing.T) {
	testCases := []struct {
		configure func(t *testing.T, container *Container)
		name      string
		wantErr   bool
	}{
		{
			name: "an embedded manifest is served from memory",
			configure: func(_ *testing.T, container *Container) {
				container.embeddedManifest = []byte("manifest")
			},
		},
		{
			name: "an embedded piko folder without an embedded manifest is rejected",
			configure: func(_ *testing.T, container *Container) {
				container.embeddedPikoFS = fstest.MapFS{}
			},
			wantErr: true,
		},
		{
			name: "a missing dist directory is reported instead of reading without a sandbox",
			configure: func(t *testing.T, container *Container) {
				container.serverConfig.Paths.BaseDir = new(filepath.Join(t.TempDir(), "absent"))
			},
			wantErr: true,
		},
		{
			name: "an existing dist directory is read through a sandbox",
			configure: func(t *testing.T, container *Container) {
				baseDir := t.TempDir()
				require.NoError(t, os.Mkdir(filepath.Join(baseDir, distDirName), 0o750))
				container.serverConfig.Paths.BaseDir = new(baseDir)
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			container := NewContainer()
			testCase.configure(t, container)

			provider, err := createManifestProvider(t.Context(), container)

			if testCase.wantErr {
				require.Error(t, err)
				assert.Nil(t, provider)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, provider)
		})
	}
}

func TestCreateManifestProviderReadsWithinTheConfiguredLimit(t *testing.T) {
	baseDir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(baseDir, distDirName), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(baseDir, distDirName, manifestFilenameBinary), make([]byte, 64), 0o600))
	container := NewContainer()
	container.serverConfig.Paths.BaseDir = new(baseDir)
	container.serverConfig.Build.ManifestMaxBytes = new(16)

	provider, err := createManifestProvider(t.Context(), container)
	require.NoError(t, err)
	_, err = provider.Load(t.Context())

	require.ErrorIs(t, err, pagecontract_adapters.ErrManifestTooLarge)
}

func TestTypeCacheRetentionPolicy(t *testing.T) {
	testCases := []struct {
		maxBytes            *int
		maxEntriesPerModule *int
		name                string
		want                inspector_adapters.TypeCacheRetentionPolicy
	}{
		{name: "unset bounds keep the defaults", want: inspector_adapters.DefaultTypeCacheRetentionPolicy()},
		{
			name:                "configured bounds replace the defaults",
			maxBytes:            new(4096),
			maxEntriesPerModule: new(2),
			want: inspector_adapters.TypeCacheRetentionPolicy{
				MaxEntriesPerModule: 2,
				MaxTotalBytes:       4096,
				MinPruneInterval:    inspector_adapters.DefaultTypeCacheRetentionPolicy().MinPruneInterval,
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			container := NewContainer()
			container.serverConfig.Build.TypeCacheMaxBytes = testCase.maxBytes
			container.serverConfig.Build.TypeCacheMaxEntriesPerModule = testCase.maxEntriesPerModule

			assert.Equal(t, testCase.want, container.typeCacheRetentionPolicy())
		})
	}
}

func TestCacheWeighers(t *testing.T) {
	testCases := []struct {
		weigh func() uint32
		name  string
		want  uint32
	}{
		{
			name:  "an action response weighs its key and payload",
			weigh: func() uint32 { return actionResponseWeigher("key", []byte("payload")) },
			want:  10,
		},
		{
			name:  "an empty action response weighs nothing",
			weigh: func() uint32 { return actionResponseWeigher("", nil) },
			want:  0,
		},
		{
			name: "a hybrid collection entry weighs its key, blobs and entity tags",
			weigh: func() uint32 {
				value := collection_domain.HybridCacheValue{}
				value.CurrentBlob = []byte("current")
				value.SnapshotBlob = []byte("snap")
				value.CurrentETag = "etag-1"
				value.SnapshotETag = "e2"
				return hybridCacheValueWeigher("key", value)
			},
			want: 22,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, testCase.weigh())
		})
	}
}

func TestRouterResolveServicesFailsWhenCSRFServiceFails(t *testing.T) {
	t.Parallel()

	setupErr := errors.New("csrf setup failed")
	c := NewContainer()
	c.registryServiceOverride = &stubRegistryService{}
	c.capabilityServiceOverride = &stubCapabilityService{}
	c.renderRegistryOverride = &stubRenderRegistryPort{}
	c.csrfOnce.Do(func() { c.csrfErr = setupErr })

	operation := &routerOperation{container: c}

	err := operation.resolveServices(t.Context())

	require.ErrorIs(t, err, setupErr)
	assert.Nil(t, operation.services, "no services are kept from a failed resolution")
}

func TestBuildCacheMiddlewareConfig(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name                     string
		cspConfig                security_dto.CSPRuntimeConfig
		persistenceDisabled      bool
		wantCSPUsesRequestTokens bool
		coreRuntimeBuild         daemon_frontend.CoreRuntimeBuild
	}{
		{
			name:                     "turns the static page cache off under the strict policy, which uses request tokens",
			cspConfig:                security_domain.NewCSPBuilder().WithStrictPolicy().RuntimeConfig(),
			wantCSPUsesRequestTokens: true,
		},
		{
			name:      "keeps the static page cache under the Piko default policy",
			cspConfig: security_domain.NewCSPBuilder().WithPikoDefaults().RuntimeConfig(),
		},
		{
			name:                "keeps the static page cache under a raw policy string",
			cspConfig:           security_dto.CSPRuntimeConfig{Policy: "default-src 'self'"},
			persistenceDisabled: true,
		},
		{
			name:             "keys cached pages by the core runtime build the server sends",
			cspConfig:        security_domain.NewCSPBuilder().WithPikoDefaults().RuntimeConfig(),
			coreRuntimeBuild: daemon_frontend.CoreRuntimeBuildProduction,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			config := buildCacheMiddlewareConfig(testCase.cspConfig, testCase.persistenceDisabled, testCase.coreRuntimeBuild, 0, "")

			assert.Equal(t, testCase.wantCSPUsesRequestTokens, config.CSPUsesRequestTokens)
			assert.Equal(t, testCase.coreRuntimeBuild, config.CoreRuntimeBuild)
			assert.Equal(t, testCase.persistenceDisabled, config.PersistenceDisabled)
			assert.Equal(t, defaultCacheWriteConcurrency, config.CacheWriteConcurrency)
		})
	}
}

func TestStaticPageCacheTurnedOffByCSP(t *testing.T) {
	t.Parallel()

	storeOf := func(hasCachePolicy ...bool) *templater_domain.MockManifestStoreView {
		keys := make([]string, len(hasCachePolicy))
		entries := make(map[string]templater_domain.PageEntryView, len(hasCachePolicy))
		for index, has := range hasCachePolicy {
			keys[index] = fmt.Sprintf("pages/page%d.pk", index)
			entries[keys[index]] = &templater_domain.MockPageEntryView{
				GetHasCachePolicyFunc: func() bool { return has },
			}
		}
		return &templater_domain.MockManifestStoreView{
			GetKeysFunc: func() []string { return keys },
			GetPageEntryFunc: func(key string) (templater_domain.PageEntryView, bool) {
				entry, found := entries[key]
				return entry, found
			},
		}
	}
	strict := security_domain.NewCSPBuilder().WithStrictPolicy().RuntimeConfig()

	testCases := []struct {
		store     templater_domain.ManifestStoreView
		name      string
		cspConfig security_dto.CSPRuntimeConfig
		want      bool
	}{
		{name: "a token policy and a page with a cache policy", cspConfig: strict, store: storeOf(false, true), want: true},
		{name: "a token policy and no page with a cache policy", cspConfig: strict, store: storeOf(false, false), want: false},
		{name: "a token policy and no pages", cspConfig: strict, store: storeOf(), want: false},
		{name: "a token policy and no manifest", cspConfig: strict, store: nil, want: false},
		{
			name:      "a policy without tokens",
			cspConfig: security_domain.NewCSPBuilder().WithPikoDefaults().RuntimeConfig(),
			store:     storeOf(true),
			want:      false,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, staticPageCacheTurnedOffByCSP(testCase.cspConfig, testCase.store))
		})
	}
}

func TestBuildRouterConfig_SendsTheCoreRuntimeBuildOfTheContainer(t *testing.T) {
	t.Parallel()

	builds := []daemon_frontend.CoreRuntimeBuild{
		daemon_frontend.CoreRuntimeBuildDevelopment,
		daemon_frontend.CoreRuntimeBuildProduction,
	}

	for _, build := range builds {
		t.Run(build.CoreFileName(), func(t *testing.T) {
			t.Parallel()

			operation := &routerOperation{container: NewContainer(WithCoreRuntimeBuild(build))}

			assert.Equal(t, build, operation.buildRouterConfig(t.Context()).CoreRuntimeBuild)
		})
	}
}

type renderRequirementsCaptchaProvider struct {
	captcha_domain.CaptchaProvider
	requirements *captcha_dto.RenderRequirements
}

func (p *renderRequirementsCaptchaProvider) RenderRequirements() *captcha_dto.RenderRequirements {
	return p.requirements
}

type stubRouterCaptchaService struct {
	captcha_domain.CaptchaServicePort
	providers map[string]captcha_domain.CaptchaProvider
	names     []string
	enabled   bool
}

func (s *stubRouterCaptchaService) IsEnabled() bool { return s.enabled }

func (s *stubRouterCaptchaService) ListProviders(context.Context) []provider_domain.ProviderInfo {
	infos := make([]provider_domain.ProviderInfo, 0, len(s.names))
	for _, name := range s.names {
		infos = append(infos, provider_domain.ProviderInfo{Name: name})
	}
	return infos
}

func (s *stubRouterCaptchaService) GetProviderByName(_ context.Context, name string) (captcha_domain.CaptchaProvider, error) {
	provider, ok := s.providers[name]
	if !ok {
		return nil, errors.New("unknown provider")
	}
	return provider, nil
}

func useCaptchaService(c *Container, service captcha_domain.CaptchaServicePort) {
	c.captchaOnce.Do(func() {})
	c.captchaService = service
}

func TestBuildCSPRuntimeConfig_SelectsPolicySource(t *testing.T) {
	t.Run("builder wins", func(t *testing.T) {
		c := NewContainer()
		c.SetCSPConfig(security_domain.NewCSPBuilder().DefaultSrc(security_domain.Self))

		runtimeConfig := buildCSPRuntimeConfig(c)

		assert.Contains(t, runtimeConfig.Policy, "default-src 'self'")
	})

	t.Run("raw policy string", func(t *testing.T) {
		c := NewContainer()
		c.SetCSPPolicyString("default-src 'none'")

		runtimeConfig := buildCSPRuntimeConfig(c)

		assert.Equal(t, "default-src 'none'", runtimeConfig.Policy)
		assert.False(t, runtimeConfig.ReportOnly)
	})

	t.Run("server config policy", func(t *testing.T) {
		c := NewContainer()
		c.serverConfig.Security.Headers.ContentSecurityPolicy = new("img-src 'self'")

		runtimeConfig := buildCSPRuntimeConfig(c)

		assert.Equal(t, "img-src 'self'", runtimeConfig.Policy)
	})

	t.Run("piko defaults merge captcha domains", func(t *testing.T) {
		c := NewContainer()
		useCaptchaService(c, &stubRouterCaptchaService{
			enabled: true,
			names:   []string{"missing", "server-side", "widget"},
			providers: map[string]captcha_domain.CaptchaProvider{
				"server-side": &renderRequirementsCaptchaProvider{requirements: &captcha_dto.RenderRequirements{
					ServerSideToken:  true,
					CSPScriptDomains: []string{"https://ignored.example"},
				}},
				"widget": &renderRequirementsCaptchaProvider{requirements: &captcha_dto.RenderRequirements{
					CSPScriptDomains:  []string{"https://script.example"},
					CSPFrameDomains:   []string{"https://frame.example"},
					CSPConnectDomains: []string{"https://connect.example"},
				}},
			},
		})

		policy := buildCSPRuntimeConfig(c).Policy

		assert.Contains(t, policy, "https://script.example")
		assert.Contains(t, policy, "https://frame.example")
		assert.Contains(t, policy, "https://connect.example")
		assert.NotContains(t, policy, "https://ignored.example")
	})

	t.Run("disabled captcha adds nothing", func(t *testing.T) {
		c := NewContainer()
		useCaptchaService(c, &stubRouterCaptchaService{
			names: []string{"widget"},
			providers: map[string]captcha_domain.CaptchaProvider{
				"widget": &renderRequirementsCaptchaProvider{requirements: &captcha_dto.RenderRequirements{
					CSPScriptDomains: []string{"https://script.example"},
				}},
			},
		})

		assert.NotContains(t, buildCSPRuntimeConfig(c).Policy, "https://script.example")
	})
}

func TestAllowGoScriptWasm_KeepsThePagesScriptsAndTheImportMap(t *testing.T) {
	builder := security_domain.NewCSPBuilder().WithPikoDefaults()

	allowGoScriptWasm(builder)
	allowGoScriptWasm(builder)
	policy := security_domain.RuntimeConfigForFramework(builder, `{"imports":{}}`).Policy

	assert.Contains(t, policy, "script-src 'self' 'wasm-unsafe-eval';",
		"script-src starts from default-src, so the page's own scripts still load, and the source is added once")
	assert.Regexp(t, `script-src-elem 'self' 'wasm-unsafe-eval' 'sha256-[A-Za-z0-9+/=]+'`, policy,
		"the framework's import map is authorised in script-src-elem")
}

func TestBuildRouter_ServesThroughTheAssembledRouter(t *testing.T) {
	c := newConfiguredTestContainer(t)
	c.SetCrossOriginResourcePolicy("cross-origin")
	deps := &Dependencies{AppRouter: chi.NewRouter()}
	devHandlers := &devRouterHandlers{eventsBroadcaster: http.NotFoundHandler()}

	handler, err := buildRouter(t.Context(), deps, c, &templater_domain.MockManifestStoreView{}, nil, true, devHandlers)

	require.NoError(t, err)
	require.NotNil(t, handler)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/missing-page", nil))
	assert.Equal(t, http.StatusNotFound, recorder.Code)
	assert.Equal(t, "cross-origin", recorder.Header().Get("Cross-Origin-Resource-Policy"))
}

func TestBuildRouter_FailsWhenRateLimitServiceIsUnavailable(t *testing.T) {
	c := newConfiguredTestContainer(t)
	c.rateLimitServiceOnce.Do(func() {})
	c.rateLimitServiceErr = errors.New("rate limiter offline")

	_, err := buildRouter(t.Context(), &Dependencies{AppRouter: chi.NewRouter()}, c, &templater_domain.MockManifestStoreView{}, nil, false, nil)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "rate limiter offline")
}
