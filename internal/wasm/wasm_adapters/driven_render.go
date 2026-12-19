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

package wasm_adapters

import (
	"context"
	"fmt"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/internal/wasm/wasm_domain"
	"piko.sh/piko/internal/wasm/wasm_dto"
)

// RenderAdapter implements RenderPort by using the annotator to parse templates and a
// HeadlessRendererPort to convert the AST to HTML.
//
// This adapter only supports static templates (no Go code execution). Templates with Go
// handlers or expressions will render with placeholder values.
type RenderAdapter struct {
	// headlessRenderer converts TemplateAST to HTML strings.
	headlessRenderer wasm_domain.HeadlessRendererPort

	// stdlibDataGetter retrieves bundled type information once the data is available.
	//
	// Returns wasm_domain.StdlibTypes which provides the bundled types.
	// Returns error which reports a load failure.
	stdlibDataGetter func() (wasm_domain.StdlibTypes, error)

	// moduleName is the Go module name used for generated code.
	moduleName string
}

var (
	_ wasm_domain.RenderPort = (*RenderAdapter)(nil)
)

// RenderAdapterOption configures a RenderAdapter.
type RenderAdapterOption func(*RenderAdapter)

// NewRenderAdapter creates a new render adapter with the given options.
//
// Takes opts (...RenderAdapterOption) which configure the adapter.
//
// Returns *RenderAdapter which is ready to render templates.
func NewRenderAdapter(opts ...RenderAdapterOption) *RenderAdapter {
	a := &RenderAdapter{
		moduleName:       "playground",
		headlessRenderer: nil,
		stdlibDataGetter: nil,
	}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// Render produces static HTML from in-memory sources.
//
// Takes request (*wasm_dto.RenderFromSourcesRequest) which supplies the sources and
// rendering options.
//
// Returns *wasm_dto.RenderFromSourcesResponse which contains HTML and CSS or reports a
// failure.
// Returns error which is always nil.
func (a *RenderAdapter) Render(
	ctx context.Context,
	request *wasm_dto.RenderFromSourcesRequest,
) (*wasm_dto.RenderFromSourcesResponse, error) {
	stdlibData, errResp := a.validateAndGetStdlib()
	if errResp != nil {
		return errResp, nil
	}

	moduleName := request.ModuleName
	if moduleName == "" {
		moduleName = a.moduleName
	}

	annotator := NewInMemoryAnnotatorService(request.Sources, moduleName, stdlibData.Packages())

	entryPoints := a.findEntryPoints(request.Sources, moduleName, request.EntryPoint)
	if len(entryPoints) == 0 {
		return a.errorResponse("no .pk files found in sources"), nil
	}

	result, _, err := annotator.AnnotateProject(ctx, entryPoints)
	if err != nil {
		return a.errorResponse(fmt.Sprintf("annotation failed: %v", err)), nil
	}

	component, styling := a.selectComponentToRender(result, request.EntryPoint)
	if component == nil {
		return a.errorResponse("no component found to render"), nil
	}

	if component.AnnotatedAST == nil {
		return a.errorResponse("component has no annotated AST"), nil
	}

	html, errResp := a.renderToHTML(ctx, component, styling)
	if errResp != nil {
		return errResp, nil
	}

	return &wasm_dto.RenderFromSourcesResponse{
		Success:      true,
		HTML:         html,
		CSS:          styling,
		Diagnostics:  a.convertDiagnostics(result.AllDiagnostics),
		IsStaticOnly: true,
		Error:        "",
	}, nil
}

// RenderFromAST produces HTML from a pre-built TemplateAST. This is used for dynamic
// rendering where the AST comes from interpreter execution rather than annotation.
//
// Takes request (*wasm_dto.RenderFromASTRequest) which contains the AST and metadata.
//
// Returns *wasm_dto.RenderFromASTResponse which contains the rendered HTML.
// Returns error when rendering fails.
func (a *RenderAdapter) RenderFromAST(
	ctx context.Context,
	request *wasm_dto.RenderFromASTRequest,
) (*wasm_dto.RenderFromASTResponse, error) {
	if request.AST == nil {
		return &wasm_dto.RenderFromASTResponse{
			Success: true,
			HTML:    "",
			CSS:     request.CSS,
			Error:   "",
		}, nil
	}

	if a.headlessRenderer == nil {
		return &wasm_dto.RenderFromASTResponse{
			Success: false,
			Error:   "headless renderer not configured",
			HTML:    "",
			CSS:     "",
		}, nil
	}

	html, err := a.headlessRenderer.RenderASTToString(ctx, wasm_domain.HeadlessRenderOptions{
		Template:               request.AST,
		Metadata:               request.Metadata,
		Styling:                request.CSS,
		IncludeDocumentWrapper: false,
	})
	if err != nil {
		return &wasm_dto.RenderFromASTResponse{
			Success: false,
			Error:   fmt.Sprintf("rendering failed: %v", err),
			HTML:    "",
			CSS:     "",
		}, nil
	}

	return &wasm_dto.RenderFromASTResponse{
		Success: true,
		HTML:    html,
		CSS:     request.CSS,
		Error:   "",
	}, nil
}

// validateAndGetStdlib loads the standard library types for rendering.
//
// Returns wasm_domain.StdlibTypes which supplies the bundled types on success.
// Returns *wasm_dto.RenderFromSourcesResponse which reports a missing getter, a load
// error or missing types and is nil on success.
func (a *RenderAdapter) validateAndGetStdlib() (wasm_domain.StdlibTypes, *wasm_dto.RenderFromSourcesResponse) {
	if a.stdlibDataGetter == nil {
		return nil, a.errorResponse("render adapter not configured: stdlib data getter is nil")
	}
	stdlibData, err := a.stdlibDataGetter()
	if err != nil {
		return nil, a.errorResponse(fmt.Sprintf("failed to get stdlib data: %v", err))
	}
	if stdlibData == nil {
		return nil, a.errorResponse("failed to get stdlib data: no standard library types loaded")
	}
	return stdlibData, nil
}

// renderToHTML renders the component to HTML using the headless renderer.
//
// Takes component (*annotator_dto.AnnotationResult) which provides the annotated AST to
// render.
// Takes styling (string) which specifies the styling to apply.
//
// Returns string which contains the rendered HTML output.
// Returns *wasm_dto.RenderFromSourcesResponse which contains error details when rendering
// fails, or nil on success.
func (a *RenderAdapter) renderToHTML(ctx context.Context, component *annotator_dto.AnnotationResult, styling string) (string, *wasm_dto.RenderFromSourcesResponse) {
	if a.headlessRenderer == nil {
		return "", a.errorResponse("headless renderer not configured")
	}

	template, err := previewTemplate(ctx, component)
	if err != nil {
		return "", a.errorResponse(fmt.Sprintf("preparing the preview template: %v", err))
	}

	html, err := a.headlessRenderer.RenderASTToString(ctx, wasm_domain.HeadlessRenderOptions{
		Template:               template,
		Metadata:               a.buildMetadata(component),
		Styling:                styling,
		IncludeDocumentWrapper: true,
	})
	if err != nil {
		return "", a.errorResponse(fmt.Sprintf("rendering failed: %v", err))
	}
	return html, nil
}

// previewTemplate prepares a copy of the annotated template for preview. It normalises
// static attributes without applying row optimisations or attaching writers.
//
// Takes component (*annotator_dto.AnnotationResult) which holds the annotated template
// and the virtual module it belongs to.
//
// Returns *ast_domain.TemplateAST which is the stage's copy of the template.
// Returns error when the component cannot be found in its virtual module or the stage
// fails.
func previewTemplate(ctx context.Context, component *annotator_dto.AnnotationResult) (*ast_domain.TemplateAST, error) {
	mainComponent, err := generator_domain.GetMainComponent(component)
	if err != nil {
		return nil, fmt.Errorf("finding the previewed component: %w", err)
	}
	kind := previewComponentKind(mainComponent)
	compiled, err := midend_domain.PreparePreview(ctx, midend_dto.PreviewRequest{
		Template:          component.AnnotatedAST,
		MainComponent:     mainComponent,
		Components:        component.VirtualModule.ComponentsByHash,
		ClientScripts:     component.ClientScriptFacts,
		Kind:              kind,
		StripHTMLComments: false,
		CollectRemarks:    false,
		VerifyAfterPasses: false,
	})
	if err != nil {
		return nil, fmt.Errorf("preparing the previewed template: %w", err)
	}
	return compiled.Tree.Template, nil
}

// errorResponse creates a failed response with the given error message.
//
// Takes message (string) which contains the error message to include.
//
// Returns *wasm_dto.RenderFromSourcesResponse which is the failed response.
func (*RenderAdapter) errorResponse(message string) *wasm_dto.RenderFromSourcesResponse {
	response := wasm_dto.RenderFromSourcesResponse{}
	response.Error = message
	return &response
}

// findEntryPoints discovers .pk files from the sources map.
//
// Takes sources (map[string]string) which contains the source files to search.
// Takes moduleName (string) which specifies the module prefix for paths.
// Takes preferredEntry (string) which filters to a specific entry point if set.
//
// Returns []annotator_dto.EntryPoint which contains the discovered entry points.
func (*RenderAdapter) findEntryPoints(
	sources map[string]string,
	moduleName string,
	preferredEntry string,
) []annotator_dto.EntryPoint {
	entryPoints := make([]annotator_dto.EntryPoint, 0, len(sources))

	for path := range sources {
		if !strings.HasSuffix(path, ".pk") {
			continue
		}

		if preferredEntry != "" && !strings.HasSuffix(path, preferredEntry) && path != preferredEntry {
			continue
		}

		entryPoints = append(entryPoints, newSourceEntryPoint(moduleName, path))
	}

	return entryPoints
}

// selectComponentToRender chooses which component to render from the results.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which contains the annotated
// components to select from.
// Takes preferredEntry (string) which specifies a preferred component name to match.
//
// Returns *annotator_dto.AnnotationResult which is the selected component, or nil if none
// found.
// Returns string which is the style block for the selected component.
func (*RenderAdapter) selectComponentToRender(
	result *annotator_dto.ProjectAnnotationResult,
	preferredEntry string,
) (*annotator_dto.AnnotationResult, string) {
	if result == nil {
		return nil, ""
	}

	for key, comp := range result.ComponentResults {
		if comp == nil {
			continue
		}

		if preferredEntry != "" {
			if strings.Contains(key, preferredEntry) || strings.HasSuffix(key, preferredEntry) {
				return comp, comp.StyleBlock
			}
			continue
		}

		return comp, comp.StyleBlock
	}

	return nil, ""
}

// buildMetadata creates InternalMetadata from a component's annotation result.
//
// Takes component (*annotator_dto.AnnotationResult) which provides the annotation data to
// convert.
//
// Returns *templater_dto.InternalMetadata which contains the converted metadata, or an
// empty instance if component is nil.
func (*RenderAdapter) buildMetadata(component *annotator_dto.AnnotationResult) *templater_dto.InternalMetadata {
	if component == nil {
		return &templater_dto.InternalMetadata{}
	}

	metadata := new(templater_dto.InternalMetadata)
	metadata.AssetRefs = component.AssetRefs
	metadata.CustomTags = component.CustomTags
	return metadata
}

// convertDiagnostics converts annotator diagnostics to WASM DTOs.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which contains the diagnostics to convert.
//
// Returns []wasm_dto.Diagnostic which contains the converted diagnostics ready for WASM
// transport.
func (*RenderAdapter) convertDiagnostics(diagnostics []*ast_domain.Diagnostic) []wasm_dto.Diagnostic {
	if len(diagnostics) == 0 {
		return nil
	}

	result := make([]wasm_dto.Diagnostic, 0, len(diagnostics))
	for _, d := range diagnostics {
		if d == nil {
			continue
		}
		result = append(result, wasm_dto.Diagnostic{
			Severity: d.Severity.String(),
			Message:  d.Message,
			Code:     d.Code,
			Location: wasm_dto.Location{
				FilePath: d.SourcePath,
				Line:     int(d.Location.Line),
				Column:   int(d.Location.Column),
			},
		})
	}

	return result
}

// WithRendererStdlibDataGetter selects the source of standard library types for
// rendering.
//
// Takes getter (func() (wasm_domain.StdlibTypes, error)) which loads the types.
//
// Returns RenderAdapterOption which installs the getter.
func WithRendererStdlibDataGetter(getter func() (wasm_domain.StdlibTypes, error)) RenderAdapterOption {
	return func(a *RenderAdapter) {
		a.stdlibDataGetter = getter
	}
}

// WithRendererModuleName sets the Go module name for generated code.
//
// Takes moduleName (string) which specifies the module name to use.
//
// Returns RenderAdapterOption which configures the adapter.
func WithRendererModuleName(moduleName string) RenderAdapterOption {
	return func(a *RenderAdapter) {
		a.moduleName = moduleName
	}
}

// WithHeadlessRenderer sets the headless renderer for AST-to-HTML conversion.
//
// Takes renderer (wasm_domain.HeadlessRendererPort) which provides headless rendering
// features.
//
// Returns RenderAdapterOption which configures the adapter.
func WithHeadlessRenderer(renderer wasm_domain.HeadlessRendererPort) RenderAdapterOption {
	return func(a *RenderAdapter) {
		a.headlessRenderer = renderer
	}
}

// previewComponentKind classifies component using generator_dto.ComponentKindOf.
//
// Takes component (*annotator_dto.VirtualComponent) which describes the previewed file.
//
// Returns midend_dto.ComponentKind matching email, PDF, page or partial.
func previewComponentKind(component *annotator_dto.VirtualComponent) midend_dto.ComponentKind {
	if component == nil {
		return midend_dto.ComponentPartial
	}
	var request generator_dto.GenerateRequest
	request.IsEmail = component.IsEmail
	request.IsPdf = component.IsPdf
	request.IsPage = component.IsPage
	return generator_dto.ComponentKindOf(request)
}
