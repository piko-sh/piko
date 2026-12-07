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

package templater_domain_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/internal/testutil/allocbudget"
)

func TestNewTemplaterService(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)

	require.NotNil(t, fixture.Service, "service should not be nil")
}

func TestTemplaterService_SetRunner(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	newRunner := &templater_domain.MockManifestRunnerPort{}

	fixture.Service.SetRunner(newRunner)

	ctx := t.Context()
	page := NewTestPageDefinition("pages/home.pk")
	request := NewTestRequest("GET", "/")
	response := NewTestResponseWriter()
	websiteConfig := NewTestConfig()

	ast := NewTestAST()
	metadata := NewTestMetadata()

	var runPageCalled atomic.Int64
	newRunner.RunPageFunc = func(
		_ context.Context,
		_ templater_dto.PageDefinition,
		_ *http.Request,
	) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
		runPageCalled.Add(1)
		return ast, metadata, "", nil
	}

	mockRenderer := &templater_domain.MockRendererPort{}

	service := templater_domain.NewTemplaterService(newRunner, mockRenderer, fixture.MockI18N)

	mockRenderer.RenderPageFunc = func(_ context.Context, _ templater_domain.RenderPageParams) error {
		return nil
	}

	var buffer bytes.Buffer
	err := service.RenderPage(ctx, templater_domain.RenderRequest{
		Page:          page,
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		IsFragment:    false,
		WebsiteConfig: websiteConfig,
	})

	require.NoError(t, err)
	require.Positive(t, runPageCalled.Load(), "expected RunPage to be called on the new runner")
}

func TestTemplaterService_RenderPage_Success(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	page := NewTestPageDefinition("pages/home.pk")
	request := NewTestRequest("GET", "/")
	response := NewTestResponseWriter()
	websiteConfig := NewTestConfig()

	ast := NewTestAST()
	metadata := NewTestMetadata()

	fixture.MockRunner.RunPageFunc = func(
		_ context.Context,
		_ templater_dto.PageDefinition,
		_ *http.Request,
	) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
		return ast, metadata, "body { color: red; }", nil
	}

	fixture.MockRenderer.RenderPageFunc = func(_ context.Context, params templater_domain.RenderPageParams) error {
		assert.Same(t, ast, params.TemplateAST, "expected TemplateAST to match")
		assert.Equal(t, "body { color: red; }", params.Styling)
		assert.False(t, params.IsFragment, "expected IsFragment to be false")
		assert.Equal(t, "pages/home.pk", params.PageDefinition.OriginalPath)
		return nil
	}

	var buffer bytes.Buffer
	err := fixture.Service.RenderPage(ctx, templater_domain.RenderRequest{
		Page:          page,
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		IsFragment:    false,
		WebsiteConfig: websiteConfig,
	})

	require.NoError(t, err)
	require.Positive(t, fixture.MockRunner.RunPageCallCount.Load(), "expected RunPage to be called")
	require.Positive(t, fixture.MockRenderer.RenderPageCallCount.Load(), "expected RenderPage to be called")
}

func TestTemplaterService_RenderPage_RunnerError(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	page := NewTestPageDefinition("pages/home.pk")
	request := NewTestRequest("GET", "/")
	response := NewTestResponseWriter()
	websiteConfig := NewTestConfig()

	fixture.MockRunner.RunPageFunc = func(
		_ context.Context,
		_ templater_dto.PageDefinition,
		_ *http.Request,
	) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
		return nil, templater_dto.InternalMetadata{}, "", errors.New("runner failure")
	}

	var buffer bytes.Buffer
	err := fixture.Service.RenderPage(ctx, templater_domain.RenderRequest{
		Page:          page,
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		IsFragment:    false,
		WebsiteConfig: websiteConfig,
	})

	AssertError(t, err)
	AssertContains(t, err.Error(), "runner failure")
	AssertContains(t, err.Error(), "pages/home.pk")
}

func TestTemplaterService_RenderPage_ServerRedirect(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	page := NewTestPageDefinition("pages/home.pk")
	request := NewTestRequest("GET", "/")
	response := NewTestResponseWriter()
	websiteConfig := NewTestConfig()

	ast := NewTestAST()
	metadata := templater_dto.InternalMetadata{
		ServerRedirect: "/new-location",
	}

	fixture.MockRunner.RunPageFunc = func(
		_ context.Context,
		_ templater_dto.PageDefinition,
		_ *http.Request,
	) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
		return ast, metadata, "", nil
	}

	var buffer bytes.Buffer
	err := fixture.Service.RenderPage(ctx, templater_domain.RenderRequest{
		Page:          page,
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		IsFragment:    false,
		WebsiteConfig: websiteConfig,
	})

	AssertError(t, err)
	redirectErr, ok := errors.AsType[*templater_dto.RedirectRequired](err)
	require.True(t, ok, "error should be RedirectRequired")
	assert.Equal(t, "/new-location", redirectErr.Metadata.ServerRedirect)
}

func TestTemplaterService_RenderPage_ClientRedirect(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	page := NewTestPageDefinition("pages/home.pk")
	request := NewTestRequest("GET", "/")
	response := NewTestResponseWriter()
	websiteConfig := NewTestConfig()

	ast := NewTestAST()
	metadata := templater_dto.InternalMetadata{
		ClientRedirect: "https://example.com/login",
	}

	fixture.MockRunner.RunPageFunc = func(
		_ context.Context,
		_ templater_dto.PageDefinition,
		_ *http.Request,
	) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
		return ast, metadata, "", nil
	}

	var buffer bytes.Buffer
	err := fixture.Service.RenderPage(ctx, templater_domain.RenderRequest{
		Page:          page,
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		IsFragment:    false,
		WebsiteConfig: websiteConfig,
	})

	AssertError(t, err)
	redirectErr, ok := errors.AsType[*templater_dto.RedirectRequired](err)
	require.True(t, ok, "error should be RedirectRequired")
	assert.Equal(t, "https://example.com/login", redirectErr.Metadata.ClientRedirect)
}

func TestTemplaterService_RenderPage_Fragment(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	page := NewTestPageDefinition("pages/home.pk")
	request := NewTestRequest("GET", "/")
	response := NewTestResponseWriter()
	websiteConfig := NewTestConfig()

	ast := NewTestAST()
	metadata := NewTestMetadata()

	fixture.MockRunner.RunPageFunc = func(
		_ context.Context,
		_ templater_dto.PageDefinition,
		_ *http.Request,
	) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
		return ast, metadata, "", nil
	}

	fixture.MockRenderer.RenderPageFunc = func(_ context.Context, params templater_domain.RenderPageParams) error {
		assert.True(t, params.IsFragment, "expected IsFragment to be true")
		return nil
	}

	var buffer bytes.Buffer
	err := fixture.Service.RenderPage(ctx, templater_domain.RenderRequest{
		Page:          page,
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		IsFragment:    true,
		WebsiteConfig: websiteConfig,
	})

	AssertNoError(t, err)
}

func TestTemplaterService_RenderPage_RendererError(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	page := NewTestPageDefinition("pages/home.pk")
	request := NewTestRequest("GET", "/")
	response := NewTestResponseWriter()
	websiteConfig := NewTestConfig()

	ast := NewTestAST()
	metadata := NewTestMetadata()

	fixture.MockRunner.RunPageFunc = func(
		_ context.Context,
		_ templater_dto.PageDefinition,
		_ *http.Request,
	) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
		return ast, metadata, "", nil
	}

	fixture.MockRenderer.RenderPageFunc = func(_ context.Context, _ templater_domain.RenderPageParams) error {
		return errors.New("renderer error")
	}

	var buffer bytes.Buffer
	err := fixture.Service.RenderPage(ctx, templater_domain.RenderRequest{
		Page:          page,
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		IsFragment:    false,
		WebsiteConfig: websiteConfig,
	})

	AssertError(t, err)
	AssertContains(t, err.Error(), "renderer error")
}

func TestTemplaterService_RenderPartial_Success(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	partial := NewTestPartialDefinition("partials/header.pk")
	request := NewTestRequest("GET", "/")
	response := NewTestResponseWriter()
	websiteConfig := NewTestConfig()

	ast := NewTestAST()
	metadata := NewTestMetadata()

	fixture.MockRunner.RunPartialFunc = func(
		_ context.Context,
		_ templater_dto.PageDefinition,
		_ *http.Request,
	) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
		return ast, metadata, "h1 { font-size: 2rem; }", nil
	}

	fixture.MockRenderer.RenderPartialFunc = func(_ context.Context, params templater_domain.RenderPageParams) error {
		assert.Same(t, ast, params.TemplateAST, "expected TemplateAST to match")
		assert.Equal(t, "h1 { font-size: 2rem; }", params.Styling)
		assert.Equal(t, "partials/header.pk", params.PageDefinition.OriginalPath)
		return nil
	}

	var buffer bytes.Buffer
	err := fixture.Service.RenderPartial(ctx, templater_domain.RenderRequest{
		Page:          partial,
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		IsFragment:    false,
		WebsiteConfig: websiteConfig,
	})

	AssertNoError(t, err)
	require.Positive(t, fixture.MockRunner.RunPartialCallCount.Load(), "expected RunPartial to be called")
	require.Positive(t, fixture.MockRenderer.RenderPartialCallCount.Load(), "expected RenderPartial to be called")
}

func TestTemplaterService_RenderPartial_RunnerError(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	partial := NewTestPartialDefinition("partials/header.pk")
	request := NewTestRequest("GET", "/")
	response := NewTestResponseWriter()
	websiteConfig := NewTestConfig()

	fixture.MockRunner.RunPartialFunc = func(
		_ context.Context,
		_ templater_dto.PageDefinition,
		_ *http.Request,
	) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
		return nil, templater_dto.InternalMetadata{}, "", errors.New("partial runner failure")
	}

	var buffer bytes.Buffer
	err := fixture.Service.RenderPartial(ctx, templater_domain.RenderRequest{
		Page:          partial,
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		IsFragment:    false,
		WebsiteConfig: websiteConfig,
	})

	AssertError(t, err)
	AssertContains(t, err.Error(), "partial runner failure")
}

func TestTemplaterService_RenderPartial_Redirect(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	partial := NewTestPartialDefinition("partials/header.pk")
	request := NewTestRequest("GET", "/")
	response := NewTestResponseWriter()
	websiteConfig := NewTestConfig()

	ast := NewTestAST()
	metadata := templater_dto.InternalMetadata{
		ClientRedirect: "/redirected",
	}

	fixture.MockRunner.RunPartialFunc = func(
		_ context.Context,
		_ templater_dto.PageDefinition,
		_ *http.Request,
	) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
		return ast, metadata, "", nil
	}

	var buffer bytes.Buffer
	err := fixture.Service.RenderPartial(ctx, templater_domain.RenderRequest{
		Page:          partial,
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		IsFragment:    false,
		WebsiteConfig: websiteConfig,
	})

	AssertError(t, err)
	_, ok := errors.AsType[*templater_dto.RedirectRequired](err)
	require.True(t, ok, "error should be RedirectRequired")
}

func TestTemplaterService_ProbePage_Success(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	page := NewTestPageDefinition("pages/home.pk")
	request := NewTestRequest("GET", "/")
	websiteConfig := NewTestConfig()

	staticMeta := &templater_dto.InternalMetadata{
		AssetRefs: []pagecontract_dto.AssetRef{
			{Kind: "css", Path: "/assets/style.css"},
		},
	}
	mockEntry := &templater_domain.MockPageEntryView{
		GetStaticMetadataFunc: func() *templater_dto.InternalMetadata {
			return staticMeta
		},
	}

	fixture.MockRunner.GetPageEntryFunc = func(_ context.Context, manifestKey string) (templater_domain.PageEntryView, error) {
		assert.Equal(t, "pages/home.pk", manifestKey)
		return mockEntry, nil
	}

	linkHeaders := []render_dto.LinkHeader{
		{URL: "/assets/style.css", Rel: "preload", As: "style"},
	}
	fixture.MockRenderer.CollectMetadataFunc = func(
		_ context.Context,
		_ *http.Request,
		_ *templater_dto.InternalMetadata,
		_ *config.WebsiteConfig,
	) ([]render_dto.LinkHeader, *render_dto.ProbeData, error) {
		return linkHeaders, nil, nil
	}

	result, err := fixture.Service.ProbePage(ctx, page, request, websiteConfig)

	AssertNoError(t, err)
	require.Len(t, result.LinkHeaders, 1)
	assert.Equal(t, "/assets/style.css", result.LinkHeaders[0].URL)
}

func TestTemplaterService_ProbePage_NotFound(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	page := NewTestPageDefinition("pages/nonexistent.pk")
	request := NewTestRequest("GET", "/")
	websiteConfig := NewTestConfig()

	fixture.MockRunner.GetPageEntryFunc = func(_ context.Context, _ string) (templater_domain.PageEntryView, error) {
		return nil, errors.New("not found")
	}

	result, err := fixture.Service.ProbePage(ctx, page, request, websiteConfig)

	AssertError(t, err)
	assert.Zero(t, result, "a failed probe returns the zero result")
	AssertContains(t, err.Error(), "not found in manifest")
}

func TestTemplaterService_ProbePage_NotFoundReturns404(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	page := NewTestPageDefinition("pages/scan.pk")
	request := NewTestRequest("GET", "/")
	websiteConfig := NewTestConfig()

	fixture.MockRunner.GetPageEntryFunc = func(_ context.Context, _ string) (templater_domain.PageEntryView, error) {
		return nil, os.ErrNotExist
	}

	result, err := fixture.Service.ProbePage(ctx, page, request, websiteConfig)

	AssertError(t, err)
	assert.Zero(t, result, "a failed probe returns the zero result")

	actionError, ok := errors.AsType[daemon_dto.ActionError](err)
	require.True(t, ok, "expected error to satisfy daemon_dto.ActionError, got %T", err)
	assert.Equal(t, http.StatusNotFound, actionError.StatusCode())
}

func TestTemplaterService_ProbePage_MetadataCollectionError(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	page := NewTestPageDefinition("pages/home.pk")
	request := NewTestRequest("GET", "/")
	websiteConfig := NewTestConfig()

	staticMeta := &templater_dto.InternalMetadata{}
	mockEntry := &templater_domain.MockPageEntryView{
		GetStaticMetadataFunc: func() *templater_dto.InternalMetadata {
			return staticMeta
		},
	}

	fixture.MockRunner.GetPageEntryFunc = func(_ context.Context, _ string) (templater_domain.PageEntryView, error) {
		return mockEntry, nil
	}

	fixture.MockRenderer.CollectMetadataFunc = func(
		_ context.Context,
		_ *http.Request,
		_ *templater_dto.InternalMetadata,
		_ *config.WebsiteConfig,
	) ([]render_dto.LinkHeader, *render_dto.ProbeData, error) {
		return nil, nil, errors.New("collection error")
	}

	result, err := fixture.Service.ProbePage(ctx, page, request, websiteConfig)

	AssertNoError(t, err)
	assert.Empty(t, result.LinkHeaders)
}

func TestTemplaterService_ProbePartial_Success(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	partial := NewTestPartialDefinition("partials/header.pk")
	request := NewTestRequest("GET", "/")
	websiteConfig := NewTestConfig()

	staticMeta := &templater_dto.InternalMetadata{}
	mockEntry := &templater_domain.MockPageEntryView{
		GetStaticMetadataFunc: func() *templater_dto.InternalMetadata {
			return staticMeta
		},
	}

	fixture.MockRunner.GetPageEntryFunc = func(_ context.Context, _ string) (templater_domain.PageEntryView, error) {
		return mockEntry, nil
	}

	fixture.MockRenderer.CollectMetadataFunc = func(
		_ context.Context,
		_ *http.Request,
		_ *templater_dto.InternalMetadata,
		_ *config.WebsiteConfig,
	) ([]render_dto.LinkHeader, *render_dto.ProbeData, error) {
		return nil, nil, nil
	}

	result, err := fixture.Service.ProbePartial(ctx, partial, request, websiteConfig)

	AssertNoError(t, err)
	assert.Empty(t, result.LinkHeaders)
}

func TestTemplaterService_ProbePartial_NotFound(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	partial := NewTestPartialDefinition("partials/missing.pk")
	request := NewTestRequest("GET", "/")
	websiteConfig := NewTestConfig()

	fixture.MockRunner.GetPageEntryFunc = func(_ context.Context, _ string) (templater_domain.PageEntryView, error) {
		return nil, errors.New("not found")
	}

	result, err := fixture.Service.ProbePartial(ctx, partial, request, websiteConfig)

	AssertError(t, err)
	assert.Zero(t, result, "a failed probe returns the zero result")
	AssertContains(t, err.Error(), "Partial not found in manifest")
}

func TestHasRedirect_NoRedirect(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	page := NewTestPageDefinition("pages/home.pk")
	request := NewTestRequest("GET", "/")
	response := NewTestResponseWriter()
	websiteConfig := NewTestConfig()

	ast := NewTestAST()
	metadata := templater_dto.InternalMetadata{}

	fixture.MockRunner.RunPageFunc = func(
		_ context.Context,
		_ templater_dto.PageDefinition,
		_ *http.Request,
	) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
		return ast, metadata, "", nil
	}

	fixture.MockRenderer.RenderPageFunc = func(_ context.Context, _ templater_domain.RenderPageParams) error {
		return nil
	}

	var buffer bytes.Buffer
	err := fixture.Service.RenderPage(ctx, templater_domain.RenderRequest{
		Page:          page,
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		IsFragment:    false,
		WebsiteConfig: websiteConfig,
	})

	AssertNoError(t, err)
	require.Positive(t, fixture.MockRenderer.RenderPageCallCount.Load(), "expected RenderPage to be called")
}

func TestTemplaterService_RenderPage_PassesAllParamsToRenderer(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	ctx := t.Context()
	page := NewTestPageDefinition("pages/home.pk")
	request := httptest.NewRequestWithContext(t.Context(), "GET", "/home", nil)
	response := NewTestResponseWriter()
	websiteConfig := NewTestConfig()

	ast := NewTestAST()
	metadata := NewTestMetadata()
	styling := "h1 { color: blue; }"

	fixture.MockRunner.RunPageFunc = func(
		_ context.Context,
		_ templater_dto.PageDefinition,
		_ *http.Request,
	) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
		return ast, metadata, styling, nil
	}

	var capturedParams templater_domain.RenderPageParams
	fixture.MockRenderer.RenderPageFunc = func(_ context.Context, params templater_domain.RenderPageParams) error {
		capturedParams = params
		return nil
	}

	var buffer bytes.Buffer
	err := fixture.Service.RenderPage(ctx, templater_domain.RenderRequest{
		Page:          page,
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		IsFragment:    true,
		WebsiteConfig: websiteConfig,
	})

	AssertNoError(t, err)
	assert.Same(t, &buffer, capturedParams.Writer, "expected Writer to match")
	assert.Equal(t, response, capturedParams.ResponseWriter, "expected ResponseWriter to match")
	assert.Same(t, request, capturedParams.Request, "expected Request to match")
	assert.Same(t, ast, capturedParams.TemplateAST, "expected TemplateAST to match")
	assert.Equal(t, styling, capturedParams.Styling)
	assert.True(t, capturedParams.IsFragment, "expected IsFragment to be true")
	assert.Same(t, websiteConfig, capturedParams.Config, "expected Config to match")
	assert.Equal(t, page, capturedParams.PageDefinition, "expected PageDefinition to match")
}

func TestTemplaterService_RenderPage_RobotsHeader(t *testing.T) {
	t.Parallel()

	renderWithRule := func(t *testing.T, robotsRule string, existing string) *httptest.ResponseRecorder {
		t.Helper()

		fixture := NewTestFixture(t)
		response := NewTestResponseWriter()
		if existing != "" {
			response.Header().Set("X-Robots-Tag", existing)
		}

		metadata := NewTestMetadata()
		metadata.RobotsRule = robotsRule

		fixture.MockRunner.RunPageFunc = func(
			_ context.Context,
			_ templater_dto.PageDefinition,
			_ *http.Request,
		) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
			return NewTestAST(), metadata, "", nil
		}
		fixture.MockRenderer.RenderPageFunc = func(_ context.Context, _ templater_domain.RenderPageParams) error {
			return nil
		}

		var buffer bytes.Buffer
		require.NoError(t, fixture.Service.RenderPage(t.Context(), templater_domain.RenderRequest{
			Page:          NewTestPageDefinition("pages/home.pk"),
			Writer:        &buffer,
			Response:      response,
			Request:       NewTestRequest("GET", "/"),
			WebsiteConfig: NewTestConfig(),
		}))
		return response
	}

	t.Run("emits the page rule", func(t *testing.T) {
		t.Parallel()
		response := renderWithRule(t, "noindex, nofollow", "")

		require.Equal(t, []string{"noindex, nofollow"}, response.Header().Values("X-Robots-Tag"))
	})

	t.Run("emits nothing when the page sets no rule", func(t *testing.T) {
		t.Parallel()
		response := renderWithRule(t, "", "")

		require.Empty(t, response.Header().Values("X-Robots-Tag"))
	})

	t.Run("adds to a site-wide block rather than replacing it", func(t *testing.T) {
		t.Parallel()
		response := renderWithRule(t, "index, follow", "noindex, nofollow")

		require.Equal(t, []string{"noindex, nofollow", "index, follow"}, response.Header().Values("X-Robots-Tag"),
			"a page rule must not erase a site-wide block")
	})
}

func TestTemplaterService_RenderPage_CookieAccumulatorViaPikoRequestCtx(t *testing.T) {
	t.Parallel()

	t.Run("reuses request pointer without WithContext copy and clears carrier after render", func(t *testing.T) {
		t.Parallel()

		fixture := NewTestFixture(t)
		carrier := daemon_dto.AcquirePikoRequestCtx()
		defer daemon_dto.ReleasePikoRequestCtx(carrier)

		ctx := daemon_dto.WithPikoRequestCtx(t.Context(), carrier)
		request := httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
		response := NewTestResponseWriter()

		var receivedRequest *http.Request
		fixture.MockRunner.RunPageFunc = func(
			_ context.Context,
			_ templater_dto.PageDefinition,
			runReq *http.Request,
		) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
			receivedRequest = runReq
			acc := templater_dto.CookieAccumulatorFromContext(runReq.Context())
			require.NotNil(t, acc)
			acc.Add(&http.Cookie{Name: "session", Value: "tok123"})
			return NewTestAST(), NewTestMetadata(), "", nil
		}
		fixture.MockRenderer.RenderPageFunc = func(_ context.Context, _ templater_domain.RenderPageParams) error {
			return nil
		}

		var buffer bytes.Buffer
		err := fixture.Service.RenderPage(ctx, templater_domain.RenderRequest{
			Page:          NewTestPageDefinition("pages/home.pk"),
			Writer:        &buffer,
			Response:      response,
			Request:       request,
			WebsiteConfig: NewTestConfig(),
		})
		require.NoError(t, err)

		assert.Same(t, request, receivedRequest, "request must not be copied via WithContext when PikoRequestCtx is present")
		assert.Equal(t, []string{"session=tok123"}, response.Header().Values("Set-Cookie"))
		assert.Nil(t, carrier.CookieAccumulator, "carrier.CookieAccumulator must be cleared before returning to pool")
	})

	t.Run("clears carrier when runner returns an error", func(t *testing.T) {
		t.Parallel()

		fixture := NewTestFixture(t)
		carrier := daemon_dto.AcquirePikoRequestCtx()
		defer daemon_dto.ReleasePikoRequestCtx(carrier)

		ctx := daemon_dto.WithPikoRequestCtx(t.Context(), carrier)
		request := httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
		response := NewTestResponseWriter()

		fixture.MockRunner.RunPageFunc = func(
			_ context.Context,
			_ templater_dto.PageDefinition,
			_ *http.Request,
		) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
			return nil, templater_dto.InternalMetadata{}, "", errors.New("boom")
		}

		var buffer bytes.Buffer
		err := fixture.Service.RenderPage(ctx, templater_domain.RenderRequest{
			Page:          NewTestPageDefinition("pages/home.pk"),
			Writer:        &buffer,
			Response:      response,
			Request:       request,
			WebsiteConfig: NewTestConfig(),
		})
		require.Error(t, err)
		assert.Nil(t, carrier.CookieAccumulator)
	})

	t.Run("clears carrier on redirect", func(t *testing.T) {
		t.Parallel()

		fixture := NewTestFixture(t)
		carrier := daemon_dto.AcquirePikoRequestCtx()
		defer daemon_dto.ReleasePikoRequestCtx(carrier)

		ctx := daemon_dto.WithPikoRequestCtx(t.Context(), carrier)
		request := httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
		response := NewTestResponseWriter()

		fixture.MockRunner.RunPageFunc = func(
			_ context.Context,
			_ templater_dto.PageDefinition,
			runReq *http.Request,
		) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
			templater_dto.CookieAccumulatorFromContext(runReq.Context()).Add(&http.Cookie{Name: "flash", Value: "bye"})
			return NewTestAST(), templater_dto.InternalMetadata{ClientRedirect: "/login"}, "", nil
		}

		var buffer bytes.Buffer
		err := fixture.Service.RenderPage(ctx, templater_domain.RenderRequest{
			Page:          NewTestPageDefinition("pages/home.pk"),
			Writer:        &buffer,
			Response:      response,
			Request:       request,
			WebsiteConfig: NewTestConfig(),
		})
		_, isRedirect := templater_dto.IsRedirect(err)
		require.True(t, isRedirect)
		assert.Equal(t, []string{"flash=bye"}, response.Header().Values("Set-Cookie"))
		assert.Nil(t, carrier.CookieAccumulator)
	})
}

func TestTemplaterService_RenderPage_CookieAccumulatorFallbackWithoutCarrier(t *testing.T) {
	t.Parallel()

	fixture := NewTestFixture(t)
	request := NewTestRequest(http.MethodGet, "/")
	response := NewTestResponseWriter()

	var receivedRequest *http.Request
	fixture.MockRunner.RunPageFunc = func(
		_ context.Context,
		_ templater_dto.PageDefinition,
		runReq *http.Request,
	) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
		receivedRequest = runReq
		acc := templater_dto.CookieAccumulatorFromContext(runReq.Context())
		require.NotNil(t, acc)
		acc.Add(&http.Cookie{Name: "fallback", Value: "ok"})
		return NewTestAST(), NewTestMetadata(), "", nil
	}
	fixture.MockRenderer.RenderPageFunc = func(_ context.Context, _ templater_domain.RenderPageParams) error {
		return nil
	}

	var buffer bytes.Buffer
	err := fixture.Service.RenderPage(t.Context(), templater_domain.RenderRequest{
		Page:          NewTestPageDefinition("pages/home.pk"),
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		WebsiteConfig: NewTestConfig(),
	})
	require.NoError(t, err)

	assert.NotSame(t, request, receivedRequest, "fallback path attaches accumulator via WithContext")
	assert.Nil(t, templater_dto.CookieAccumulatorFromContext(request.Context()), "original request context must remain untouched")
	assert.Equal(t, []string{"fallback=ok"}, response.Header().Values("Set-Cookie"))
}

func TestTemplaterService_RenderPage_CookieAccumulatorViaCarrierZeroAllocs(t *testing.T) {
	allocbudget.SkipIfUnmeasurable(t)

	ast := NewTestAST()
	metadata := NewTestMetadata()
	runner := &templater_domain.MockManifestRunnerPort{
		RunPageFunc: func(
			_ context.Context,
			_ templater_dto.PageDefinition,
			runReq *http.Request,
		) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
			if templater_dto.CookieAccumulatorFromContext(runReq.Context()) == nil {
				return nil, templater_dto.InternalMetadata{}, "", errors.New("missing accumulator")
			}
			return ast, metadata, "", nil
		},
	}
	renderer := &templater_domain.MockRendererPort{
		RenderPageFunc: func(_ context.Context, _ templater_domain.RenderPageParams) error {
			return nil
		},
	}
	service := templater_domain.NewTemplaterService(runner, renderer, nil)

	carrier := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(carrier)

	ctx := daemon_dto.WithPikoRequestCtx(t.Context(), carrier)
	request := httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	var buffer bytes.Buffer
	renderRequest := templater_domain.RenderRequest{
		Page:          NewTestPageDefinition("pages/home.pk"),
		Writer:        &buffer,
		Response:      response,
		Request:       request,
		WebsiteConfig: NewTestConfig(),
	}

	require.NoError(t, service.RenderPage(ctx, renderRequest))

	var carrierErr error
	allocsWithCarrier := testing.AllocsPerRun(100, func() {
		if err := service.RenderPage(ctx, renderRequest); err != nil {
			carrierErr = err
		}
	})
	require.NoError(t, carrierErr)
	assert.LessOrEqual(t, allocsWithCarrier, float64(1),
		"RenderPage with PikoRequestCtx should only allocate internalMeta (no CookieAccumulator, context.WithValue, or http.Request copy)")
	assert.Nil(t, carrier.CookieAccumulator)

	plainCtx := t.Context()
	plainRequest := renderRequest
	plainRequest.Request = httptest.NewRequestWithContext(plainCtx, http.MethodGet, "/", nil)
	require.NoError(t, service.RenderPage(plainCtx, plainRequest))
	var plainErr error
	allocsWithoutCarrier := testing.AllocsPerRun(100, func() {
		if err := service.RenderPage(plainCtx, plainRequest); err != nil {
			plainErr = err
		}
	})
	require.NoError(t, plainErr)
	assert.GreaterOrEqual(t, allocsWithoutCarrier-allocsWithCarrier, float64(2),
		"carrier path must save at least the context.WithValue and http.Request copy allocations")
}
