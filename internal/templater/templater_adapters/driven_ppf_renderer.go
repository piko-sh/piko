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

package templater_adapters

import (
	"context"
	"net/http"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/email/email_dto"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

// directBodyRenderService is the narrow subset of RenderOrchestrator used to run compiled
// RenderDirect entry points without allocating a TemplateAST.
type directBodyRenderService interface {
	// BeginDirectBody checks out a pooled carrier and prepares its DirectEmitContext.
	//
	// Takes response (http.ResponseWriter) which provides the HTTP response headers.
	// Takes request (*http.Request) which supplies the incoming HTTP request.
	// Takes opts (render_domain.RenderASTOptions) which supplies the page rendering options.
	//
	// Returns *ast_domain.DirectEmitContext which receives the body bytes.
	// Returns *render_dto.RenderedBody which owns the pooled render state.
	// Returns error which reports cancellation.
	BeginDirectBody(
		ctx context.Context,
		response http.ResponseWriter,
		request *http.Request,
		opts render_domain.RenderASTOptions,
	) (*ast_domain.DirectEmitContext, *render_dto.RenderedBody, error)

	// FinishDirectBody finalises the bytes written into the DirectEmitContext.
	//
	// Takes body (*render_dto.RenderedBody) which owns the carrier obtained from
	// BeginDirectBody.
	// Takes pageID (string) which identifies the rendered page.
	//
	// Returns error which reports an invalid body handle or a rendering failure.
	FinishDirectBody(ctx context.Context, body *render_dto.RenderedBody, pageID string) error
}

// DrivenRenderer is a production renderer implementation that delegates all rendering
// operations to the core render service. It implements RendererPort.
type DrivenRenderer struct {
	// renderService handles rendering of pages, partials, and emails.
	renderService render_domain.RenderService
}

// directDrivenRenderer wraps DrivenRenderer when the underlying RenderService supports
// BeginDirectBody and FinishDirectBody, exposing templater_domain.DirectBodyExecutor.
type directDrivenRenderer struct {
	*DrivenRenderer

	// directService executes the pooled direct body lifecycle.
	directService directBodyRenderService
}

var (
	_ templater_domain.DirectBodyExecutor = (*directDrivenRenderer)(nil)
)

// BeginDirectBody delegates direct body carrier checkout to the underlying render
// service.
//
// Takes params (templater_domain.RenderPageParams) which supplies page metadata,
// response, request, and site config.
//
// Returns *ast_domain.DirectEmitContext which receives the rendered body bytes.
// Returns *render_dto.RenderedBody which owns the pooled carrier.
// Returns error when the context is cancelled.
func (r *directDrivenRenderer) BeginDirectBody(
	ctx context.Context,
	params templater_domain.RenderPageParams,
) (*ast_domain.DirectEmitContext, *render_dto.RenderedBody, error) {
	return r.directService.BeginDirectBody(ctx, params.ResponseWriter, params.Request, render_domain.RenderASTOptions{
		PageID:     params.PageDefinition.OriginalPath,
		Template:   nil,
		Metadata:   params.Metadata,
		IsFragment: params.IsFragment,
		Styling:    params.Styling,
		SiteConfig: params.Config,
		ProbeData:  nil,
		Body:       nil,
	})
}

// FinishDirectBody delegates direct body finalisation to the underlying render service.
//
// Takes body (*render_dto.RenderedBody) which was returned by BeginDirectBody.
// Takes pageID (string) which identifies the page for diagnostics.
//
// Returns error when the body aborted or the handle is invalid.
func (r *directDrivenRenderer) FinishDirectBody(
	ctx context.Context,
	body *render_dto.RenderedBody,
	pageID string,
) error {
	return r.directService.FinishDirectBody(ctx, body, pageID)
}

// RenderPage delegates page rendering to the render service.
//
// Takes params (templater_domain.RenderPageParams) which supplies the template and
// response.
//
// Returns error when the render service fails.
func (r *DrivenRenderer) RenderPage(ctx context.Context, params templater_domain.RenderPageParams) error {
	return r.renderService.RenderAST(ctx, params.Writer, params.ResponseWriter, params.Request, render_domain.RenderASTOptions{
		PageID:     params.PageDefinition.OriginalPath,
		Template:   params.TemplateAST,
		Metadata:   params.Metadata,
		IsFragment: params.IsFragment,
		Styling:    params.Styling,
		SiteConfig: params.Config,
		ProbeData:  params.ProbeData,
		Body:       params.Body,
	})
}

// RenderBody delegates rendering a compiled body ahead of its page to the render service.
//
// Takes params (templater_domain.RenderPageParams) which names the page and holds its
// template.
//
// Returns *render_dto.RenderedBody which the page render takes back.
// Returns error when the body aborts.
func (r *DrivenRenderer) RenderBody(ctx context.Context, params templater_domain.RenderPageParams) (*render_dto.RenderedBody, error) {
	return r.renderService.RenderBody(ctx, params.ResponseWriter, params.Request, render_domain.RenderASTOptions{
		PageID:     params.PageDefinition.OriginalPath,
		Template:   params.TemplateAST,
		Metadata:   params.Metadata,
		IsFragment: params.IsFragment,
		Styling:    params.Styling,
		SiteConfig: params.Config,
		ProbeData:  nil,
		Body:       nil,
	})
}

// RenderPartial delegates partial rendering to the render service.
//
// Takes params (templater_domain.RenderPageParams) which contains the page definition,
// template AST, metadata, and styling for the partial render.
//
// Returns error when the underlying render service fails to render the AST.
func (r *DrivenRenderer) RenderPartial(ctx context.Context, params templater_domain.RenderPageParams) error {
	return r.renderService.RenderAST(ctx, params.Writer, params.ResponseWriter, params.Request, render_domain.RenderASTOptions{
		PageID:     params.PageDefinition.OriginalPath,
		Template:   params.TemplateAST,
		Metadata:   params.Metadata,
		IsFragment: params.IsFragment,
		Styling:    params.Styling,
		SiteConfig: params.Config,
		ProbeData:  params.ProbeData,
		Body:       params.Body,
	})
}

// RenderEmail delegates email rendering to the render service.
//
// Takes params (templater_domain.RenderEmailParams) which contains the email template and
// rendering configuration.
//
// Returns []*email_dto.EmailAssetRequest which lists the assets this render needs
// embedded by Content-ID.
// Returns error when the render service fails to produce the email output.
func (r *DrivenRenderer) RenderEmail(ctx context.Context, params templater_domain.RenderEmailParams) ([]*email_dto.EmailAssetRequest, error) {
	return r.renderService.RenderEmail(ctx, params.Writer, params.Request, render_domain.RenderEmailOptions{
		PageID:           params.PageID,
		Template:         params.TemplateAST,
		Metadata:         params.Metadata,
		Styling:          params.Styling,
		PremailerOptions: params.PremailerOptions,
		IsPreviewMode:    params.IsPreviewMode,
	})
}

// CollectMetadata extracts link headers and metadata from the internal metadata.
//
// Takes request (*http.Request) which provides the current HTTP request context.
// Takes metadata (*templater_dto.InternalMetadata) which contains the internal metadata
// to extract from.
// Takes websiteConfig (*config.WebsiteConfig) which specifies the website configuration.
//
// Returns []render_dto.LinkHeader which contains the extracted link headers.
// Returns *ProbeData which contains component probe metadata, or nil when unavailable.
// Returns error when metadata extraction fails.
func (r *DrivenRenderer) CollectMetadata(
	ctx context.Context,
	request *http.Request,
	metadata *templater_dto.InternalMetadata,
	websiteConfig *config.WebsiteConfig,
) ([]render_dto.LinkHeader, *render_dto.ProbeData, error) {
	return r.renderService.CollectMetadata(ctx, request, metadata, websiteConfig)
}

// RenderASTToPlainText converts an AST to plain text for email rendering.
//
// Takes templateAST (*ast_domain.TemplateAST) which contains the parsed template
// structure to render.
//
// Returns string which is the rendered plain text output.
// Returns error when rendering fails.
func (r *DrivenRenderer) RenderASTToPlainText(
	ctx context.Context,
	templateAST *ast_domain.TemplateAST,
) (string, error) {
	return r.renderService.RenderASTToPlainText(ctx, templateAST)
}

// NewDrivenRenderer creates a new production renderer adapter.
//
// Takes service (render_domain.RenderService) which provides the rendering functionality.
//
// Returns templater_domain.RendererPort which is the configured renderer ready for use.
func NewDrivenRenderer(service render_domain.RenderService) templater_domain.RendererPort {
	base := &DrivenRenderer{
		renderService: service,
	}
	if direct, ok := service.(directBodyRenderService); ok {
		return &directDrivenRenderer{
			DrivenRenderer: base,
			directService:  direct,
		}
	}
	return base
}
