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
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/component/component_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/healthprobe/healthprobe_dto"
	"piko.sh/piko/internal/i18n/i18n_adapters"
	"piko.sh/piko/internal/image/image_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/security/security_domain"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/internal/video/video_adapters/transcoder_mock"
	"piko.sh/piko/internal/video/video_domain"
	"piko.sh/safedisk"
)

type stubCSRFCookieSource struct {
	security_domain.CSRFCookieSourceAdapter
}

func TestGetCSRFService_EmptySecretFallsBackToGeneratedSecret(t *testing.T) {
	t.Parallel()

	for _, secret := range [][]byte{nil, {}} {
		c := NewContainer(WithCSRFSecret(secret))

		service, err := c.GetCSRFService()

		require.NoError(t, err)
		assert.NotNil(t, service)
		assert.NotNil(t, c.GetCSRFCookieSource())
	}
}

func TestGetCSRFService_ReturnsStoredConstructionError(t *testing.T) {
	t.Parallel()

	setupErr := errors.New("csrf setup failed")
	c := NewContainer()
	c.csrfOnce.Do(func() { c.csrfErr = setupErr })

	service, err := c.GetCSRFService()

	require.ErrorIs(t, err, setupErr)
	assert.Nil(t, service)
}

func TestGetCSRFService_UsesOverride(t *testing.T) {
	t.Parallel()

	override := &stubCSRFTokenService{}
	c := NewContainer()
	c.csrfServiceOverride = override

	service, err := c.GetCSRFService()

	require.NoError(t, err)
	assert.Same(t, override, service)
}

func TestGetCSRFCookieSource_ReturnsTheSourceEvenWhenTheServiceFailed(t *testing.T) {
	t.Parallel()

	source := &stubCSRFCookieSource{}
	c := NewContainer()
	c.SetCSRFCookieSource(source)
	c.csrfOnce.Do(func() { c.csrfErr = errors.New("csrf setup failed") })

	assert.Same(t, source, c.GetCSRFCookieSource())
}

func TestPageRenderOptions_WritesThePageSettingsOfTheContainer(t *testing.T) {
	daemon_frontend.SetSRIEnabled(true)
	t.Cleanup(func() { daemon_frontend.SetSRIEnabled(false) })
	require.NoError(t, daemon_frontend.InitAssetStore(t.Context()))

	const viewTransitionsMeta = `<meta name="pk-view-transitions" content="off">`

	testCases := []struct {
		name                   string
		options                []Option
		wantViewTransitionsOff bool
		wantBuild              daemon_frontend.CoreRuntimeBuild
	}{
		{
			name:      "pages leave View Transitions on and carry the unminified core hash by default",
			wantBuild: daemon_frontend.CoreRuntimeBuildDevelopment,
		},
		{
			name:                   "pages turn View Transitions off when the app asked",
			options:                []Option{WithoutViewTransitions()},
			wantViewTransitionsOff: true,
			wantBuild:              daemon_frontend.CoreRuntimeBuildDevelopment,
		},
		{
			name:      "pages carry the hash of the core runtime build the server sends",
			options:   []Option{WithCoreRuntimeBuild(daemon_frontend.CoreRuntimeBuildProduction)},
			wantBuild: daemon_frontend.CoreRuntimeBuildProduction,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			output := renderContainerPage(t, NewContainer(testCase.options...))

			assert.Equal(t, testCase.wantViewTransitionsOff, bytes.Contains(output, []byte(viewTransitionsMeta)))
			wantIntegrity := `integrity="` + daemon_frontend.Default().CoreModuleSRIHash(testCase.wantBuild) + `"`
			require.NotEqual(t, `integrity=""`, wantIntegrity)
			assert.Contains(t, string(output), `<script type="module" src="`+testCase.wantBuild.CoreModuleURL()+`" `+wantIntegrity)
		})
	}
}

func TestPageRenderOptions_StripCommentsExactlyWhenTheEmissionSettingsDo(t *testing.T) {
	daemon_frontend.SetSRIEnabled(true)
	t.Cleanup(func() { daemon_frontend.SetSRIEnabled(false) })
	require.NoError(t, daemon_frontend.InitAssetStore(t.Context()))

	for _, strip := range []bool{false, true} {
		c := NewContainer(WithExperimentalCommentStripping(strip))
		output := renderContainerPage(t, c, &ast_domain.TemplateNode{NodeType: ast_domain.NodeComment, TextContent: "authored note"})

		assert.Equal(t, strip, c.emissionSettings().StripHTMLComments)
		assert.Equal(t, !c.emissionSettings().StripHTMLComments, bytes.Contains(output, []byte("<!--authored note-->")),
			"the page render strips comments exactly when the prerender row does")
	}
}

func renderContainerPage(t *testing.T, c *Container, extraRoots ...*ast_domain.TemplateNode) []byte {
	t.Helper()

	var output bytes.Buffer
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	renderer := render_domain.NewRenderOrchestrator(nil, nil, nil, nil, c.pageRenderOptions()...)
	err := renderer.RenderAST(t.Context(), &output, httptest.NewRecorder(), request, render_domain.RenderASTOptions{
		Template: &ast_domain.TemplateAST{
			RootNodes: append([]*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText, TextContent: "page body"}}, extraRoots...),
		},
		Metadata: &templater_dto.InternalMetadata{},
		PageID:   "pages/test",
	})
	require.NoError(t, err)
	return output.Bytes()
}

func TestEmailRenderOptions_AddsTheBreakpointOnlyWhenSet(t *testing.T) {
	t.Parallel()

	withoutBreakpoint := NewContainer()
	withBreakpoint := NewContainer()
	withBreakpoint.SetPMLBreakpoint("600px")

	assert.Equal(t, "600px", withBreakpoint.pmlBreakpoint)
	assert.Len(t, withBreakpoint.emailRenderOptions(), len(withoutBreakpoint.emailRenderOptions())+1)
}

type configuredTranscoder struct {
	*transcoder_mock.Provider
	config video_domain.ServiceConfig
}

func (t configuredTranscoder) VideoServiceConfig() video_domain.ServiceConfig {
	return t.config
}

func TestResolveVideoServiceConfig(t *testing.T) {
	t.Parallel()

	t.Run("defaults without any configuration", func(t *testing.T) {
		t.Parallel()

		c := NewContainer()
		c.AddVideoTranscoder("mock", transcoder_mock.NewProvider())

		assert.Equal(t, video_domain.DefaultServiceConfig(), c.resolveVideoServiceConfig())
	})

	t.Run("the default transcoder's own limits apply", func(t *testing.T) {
		t.Parallel()

		c := NewContainer()
		c.AddVideoTranscoder("astiav", configuredTranscoder{
			Provider: transcoder_mock.NewProvider(),
			config:   video_domain.ServiceConfig{MaxFileSizeBytes: 42},
		})

		assert.Equal(t, int64(42), c.resolveVideoServiceConfig().MaxFileSizeBytes)
	})

	t.Run("an explicit config wins", func(t *testing.T) {
		t.Parallel()

		c := NewContainer()
		c.AddVideoTranscoder("astiav", configuredTranscoder{
			Provider: transcoder_mock.NewProvider(),
			config:   video_domain.ServiceConfig{MaxFileSizeBytes: 42},
		})
		c.SetVideoServiceConfig(video_domain.ServiceConfig{MaxFileSizeBytes: 7})

		assert.Equal(t, int64(7), c.resolveVideoServiceConfig().MaxFileSizeBytes)
	})
}

func TestContainer_I18nServiceOptions(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.serverConfig.Build.I18nManifestMaxBytes = new(int64(1 << 20))

	assert.Len(t, c.i18nServiceOptions(), 2)
}

func TestI18nConfigDefaultsMatchTheService(t *testing.T) {
	t.Parallel()

	field, found := reflect.TypeFor[config.BuildModeConfig]().FieldByName("I18nManifestMaxBytes")
	require.True(t, found)
	assert.Equal(t, strconv.FormatInt(i18n_adapters.ManifestMaxBytes, 10), field.Tag.Get("default"))
}

type namedHealthProbe struct{ name string }

func (p *namedHealthProbe) Name() string { return p.name }

func (*namedHealthProbe) Check(context.Context, healthprobe_dto.CheckType) healthprobe_dto.Status {
	return healthprobe_dto.Status{}
}

func TestGetCSRFCookieSource_BuildsCSRFService(t *testing.T) {
	c := newShutdownScopedContainer(t)

	source := c.GetCSRFCookieSource()

	assert.NotNil(t, source)
	service, err := c.GetCSRFService()
	require.NoError(t, err)
	assert.NotNil(t, service)
}

func TestGetImageService(t *testing.T) {
	t.Run("disabled without transformers", func(t *testing.T) {
		c := newShutdownScopedContainer(t)

		service, err := c.GetImageService()

		require.NoError(t, err)
		assert.Nil(t, service)
	})

	t.Run("built from registered transformers", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		c.AddImageTransformer("primary", &stubImageTransformerPort{})

		service, err := c.GetImageService()

		require.NoError(t, err)
		assert.NotNil(t, service)
	})

	t.Run("uses a configuration override", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		c.AddImageTransformer("primary", &stubImageTransformerPort{})
		imageConfig := image_domain.DefaultServiceConfig()
		c.imageServiceConfigOverride = &imageConfig

		service, err := c.GetImageService()

		require.NoError(t, err)
		assert.NotNil(t, service)
	})

	t.Run("fails when the default transformer is missing", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		c.imageTransformers = map[string]image_domain.TransformerPort{"primary": &stubImageTransformerPort{}}
		c.defaultImageTransformer = "missing"

		service, err := c.GetImageService()

		require.Error(t, err)
		assert.Nil(t, service)
	})
}

func TestSetImageService_TakesPrecedence(t *testing.T) {
	c := newShutdownScopedContainer(t)
	provided := &stubImageService{}

	c.SetImageService(provided)
	service, err := c.GetImageService()

	require.NoError(t, err)
	assert.Same(t, provided, service)
}

func TestGetVideoService(t *testing.T) {
	t.Run("disabled without transcoders", func(t *testing.T) {
		c := newShutdownScopedContainer(t)

		service, err := c.GetVideoService()

		require.NoError(t, err)
		assert.Nil(t, service)
	})

	t.Run("built from registered transcoders", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		c.videoTranscoders = map[string]video_domain.TranscoderPort{"primary": &stubVideoTranscoderPort{}}
		c.SetDefaultVideoTranscoder("primary")

		service, err := c.GetVideoService()

		require.NoError(t, err)
		assert.NotNil(t, service)
	})

	t.Run("fails without a default transcoder", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		c.videoTranscoders = map[string]video_domain.TranscoderPort{"primary": &stubVideoTranscoderPort{}}

		service, err := c.GetVideoService()

		require.Error(t, err)
		assert.Nil(t, service)
	})
}

func TestSetVideoService_TakesPrecedence(t *testing.T) {
	c := newShutdownScopedContainer(t)
	provided := &stubVideoService{}

	c.SetVideoService(provided)
	service, err := c.GetVideoService()

	require.NoError(t, err)
	assert.Same(t, provided, service)
}

func TestGetSEOService_BuildsServiceFromConfig(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.registryServiceOverride = &registry_domain.MockRegistryService{}
	c.seoConfigOverride = &config.SEOConfig{Enabled: true, Sitemap: config.SitemapConfig{Hostname: "example.com"}}
	c.websiteConfig.CanonicalBaseURL = "https://www.example.com/"
	c.websiteConfig.I18n = config.I18nConfig{Strategy: "prefix", Locales: []string{"en", "not a locale"}}
	c.seoURLProvider = nil
	c.AddRouteSource(nil)
	c.SetSEOProductionMode(true)

	service, err := c.GetSEOService()

	require.NoError(t, err)
	assert.NotNil(t, service)
}

func TestGetSEOService_FailsWhenRegistryUnavailable(t *testing.T) {
	c := newShutdownScopedContainer(t)
	registryErr := errors.New("registry unavailable")
	c.registryOnce.Do(func() {})
	c.registryErr = registryErr
	c.seoConfigOverride = &config.SEOConfig{Enabled: true, Sitemap: config.SitemapConfig{Hostname: "https://example.com"}}

	service, err := c.GetSEOService()

	require.ErrorIs(t, err, registryErr)
	assert.Nil(t, service)
}

func TestSetSEOService_TakesPrecedence(t *testing.T) {
	c := newShutdownScopedContainer(t)
	provided := &stubSEOService{}

	c.SetSEOService(provided)
	service, err := c.GetSEOService()

	require.NoError(t, err)
	assert.Same(t, provided, service)
}

func TestWarnSEOHostnameMismatch_WarnsOnlyWhenTheHostsDiffer(t *testing.T) {
	testCases := []struct {
		name          string
		canonicalBase string
		hostname      string
		wantWarning   bool
	}{
		{name: "no canonical base URL", hostname: "https://other.example.com"},
		{name: "no sitemap hostname", canonicalBase: "https://example.com"},
		{name: "matching hosts", canonicalBase: "https://example.com/", hostname: "https://example.com"},
		{name: "different hosts", canonicalBase: "https://example.com", hostname: "https://other.example.com", wantWarning: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newShutdownScopedContainer(t)
			recorder := recordAppContextLogs(t, c)
			c.websiteConfig.CanonicalBaseURL = tc.canonicalBase

			c.warnSEOHostnameMismatch(config.SEOConfig{Sitemap: config.SitemapConfig{Hostname: tc.hostname}})

			assert.Equal(t, tc.wantWarning, recorder.logged(slog.LevelWarn, "sitemap hostname and canonical base URL differ"))
		})
	}
}

func TestResolveSEODefaultLocale(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		websiteLocale string
		serverLocale  *string
		name          string
		want          string
	}{
		{name: "falls back to English", want: "en"},
		{name: "uses the server default locale", serverLocale: new("fr"), want: "fr"},
		{name: "prefers the website default locale", websiteLocale: "de", serverLocale: new("fr"), want: "de"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewContainer()
			c.websiteConfig.I18n.DefaultLocale = tc.websiteLocale
			c.serverConfig.I18nDefaultLocale = tc.serverLocale

			assert.Equal(t, tc.want, c.resolveSEODefaultLocale())
		})
	}
}

func TestAddCustomHealthProbe(t *testing.T) {
	t.Run("registers probes before the service is built", func(t *testing.T) {
		c := newShutdownScopedContainer(t)

		c.AddCustomHealthProbe(&namedHealthProbe{name: "custom"})

		require.Len(t, c.customHealthProbes, 1)
		service, err := c.GetHealthProbeService()
		require.NoError(t, err)
		assert.NotNil(t, service)
	})

	t.Run("ignores probes added after the service is built", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		_, err := c.GetHealthProbeService()
		require.NoError(t, err)

		c.AddCustomHealthProbe(&namedHealthProbe{name: "late"})

		assert.Empty(t, c.customHealthProbes)
	})
}

func TestAddExternalComponents(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.AddExternalComponents(
		component_dto.ComponentDefinition{TagName: "ext-one"},
		component_dto.ComponentDefinition{TagName: "ext-two"},
	)

	require.Len(t, c.externalComponents, 2)
	assert.Equal(t, "ext-two", c.externalComponents[1].TagName)
}

func TestCreateSandbox(t *testing.T) {
	t.Run("uses an injected factory", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		directory := t.TempDir()
		var gotName string
		c.sandboxFactory = func(name, baseDir string, mode safedisk.Mode) (safedisk.Sandbox, error) {
			gotName = name
			return safedisk.NewNoOpSandbox(baseDir, mode)
		}

		sandbox, err := c.createSandbox("custom", directory, safedisk.ModeReadOnly)

		require.NoError(t, err)
		require.NotNil(t, sandbox)
		assert.Equal(t, "custom", gotName)
		require.NoError(t, sandbox.Close())
	})

	t.Run("wraps an injected factory failure", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		factoryErr := errors.New("factory failed")
		c.sandboxFactory = func(string, string, safedisk.Mode) (safedisk.Sandbox, error) {
			return nil, factoryErr
		}

		sandbox, err := c.createSandbox("custom", t.TempDir(), safedisk.ModeReadOnly)

		require.ErrorIs(t, err, factoryErr)
		assert.Nil(t, sandbox)
	})

	t.Run("wraps a configured factory failure", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		factoryErr := errors.New("factory unavailable")
		c.sandboxFactoryOnce.Do(func() {})
		c.sandboxFactoryErr = factoryErr

		sandbox, err := c.createSandbox("custom", t.TempDir(), safedisk.ModeReadOnly)

		require.ErrorIs(t, err, factoryErr)
		assert.Nil(t, sandbox)
	})

	t.Run("wraps a sandbox creation failure", func(t *testing.T) {
		c := newShutdownScopedContainer(t)

		sandbox, err := c.createSandbox("custom", "/definitely/not/allowed", safedisk.ModeReadOnly)

		require.Error(t, err)
		assert.Nil(t, sandbox)
	})
}
