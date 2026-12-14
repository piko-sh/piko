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
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/i18n/i18n_adapters"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/security/security_domain"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/internal/video/video_adapters/transcoder_mock"
	"piko.sh/piko/internal/video/video_domain"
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
			wantIntegrity := `integrity="` + testCase.wantBuild.CoreModuleSRIHash() + `"`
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
