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

package midend_domain

import (
	"context"
	"errors"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/render/render_dto"
)

var (
	// ErrNoMainComponent reports a compile or preview request without a main component.
	ErrNoMainComponent = errors.New("midend compilation needs the main component")

	// ErrMissingStaticRenderer reports a compilation that enables prerendering without an
	// active StaticRenderer.
	ErrMissingStaticRenderer = errors.New("prerender-static-subtrees needs an enabled static renderer")

	// ErrStaticRendererDisabled reports a direct call to a disabled StaticRenderer port.
	ErrStaticRendererDisabled = errors.New("static renderer is disabled")

	// ErrPassRequirement reports a policy that enables a pass for a component kind while a
	// pass it requires is disabled or off for that kind.
	ErrPassRequirement = errors.New("midend pass requires another pass that is disabled or turned off")

	// ErrPassUnsupported reports a policy that enables a pass for a component kind it does
	// not support.
	ErrPassUnsupported = errors.New("midend pass is turned on for a component kind it does not support")

	// ErrMandatoryPassDisabled reports an attempt to disable a mandatory pass through
	// Policy.DisabledPasses.
	ErrMandatoryPassDisabled = errors.New("mandatory midend pass cannot be disabled")

	// ErrUnknownPass reports an unrecognised PassID in Policy.DisabledPasses.
	ErrUnknownPass = errors.New("unknown midend pass identifier")

	// ErrTargetUnsupported reports a target selected for an unsupported component kind.
	ErrTargetUnsupported = errors.New("midend target is selected for a component kind it does not support")

	_ StaticRenderer = disabledStaticRenderer{}

	_ SVGCataloguePort = disabledSVGCatalogue{}
)

// StaticRenderer renders a context-free static subtree to HTML bytes at build time.
// Callers without static prerendering supply DisabledStaticRenderer().
type StaticRenderer interface {
	// RenderStaticNode renders node to HTML bytes using options.
	//
	// Takes node (*ast_domain.TemplateNode) which roots the static subtree.
	// Takes options (render_dto.StaticRenderOptions) which configure the render.
	//
	// Returns []byte which contains the rendered HTML.
	// Returns error which reports a rendering failure.
	RenderStaticNode(
		ctx context.Context,
		node *ast_domain.TemplateNode,
		options render_dto.StaticRenderOptions,
	) ([]byte, error)

	// IsEnabled reports whether static prerendering is available.
	//
	// Returns bool which reports whether static prerendering is available.
	IsEnabled() bool
}

// SVGCataloguePort supplies an immutable build-time SVG catalogue snapshot to the pure
// midend. Callers without SVG inlining supply DisabledSVGCatalogue().
type SVGCataloguePort interface {
	// Snapshot returns the immutable SVG catalogue snapshot, or nil when disabled.
	//
	// Returns *midend_dto.SVGCatalogueSnapshot which is nil when lookup is disabled.
	Snapshot() *midend_dto.SVGCatalogueSnapshot

	// IsEnabled reports whether build-time SVG catalogue lookup is available.
	//
	// Returns bool which reports whether catalogue lookup is available.
	IsEnabled() bool
}

// CompilerDependencies groups the narrow driven ports supplied to Compile.
type CompilerDependencies struct {
	// StaticRenderer renders hoisted static subtrees when prerendering runs. Use
	// DisabledStaticRenderer() when prerendering is unavailable.
	StaticRenderer StaticRenderer

	// SVGCatalogue provides an immutable build-time SVG snapshot when available. Use
	// DisabledSVGCatalogue() when SVG inlining is unavailable.
	SVGCatalogue SVGCataloguePort
}

// disabledStaticRenderer is the named no-op StaticRenderer returned by
// DisabledStaticRenderer.
type disabledStaticRenderer struct{}

// RenderStaticNode always fails loudly with ErrStaticRendererDisabled.
//
// Returns []byte which is always nil.
// Returns error which is always ErrStaticRendererDisabled.
func (disabledStaticRenderer) RenderStaticNode(
	_ context.Context,
	_ *ast_domain.TemplateNode,
	_ render_dto.StaticRenderOptions,
) ([]byte, error) {
	return nil, ErrStaticRendererDisabled
}

// IsEnabled always returns false.
//
// Returns bool which is false.
func (disabledStaticRenderer) IsEnabled() bool {
	return false
}

// disabledSVGCatalogue is the named disabled SVGCataloguePort returned by
// DisabledSVGCatalogue.
type disabledSVGCatalogue struct{}

// Snapshot always returns nil.
//
// Returns *midend_dto.SVGCatalogueSnapshot which is nil.
func (disabledSVGCatalogue) Snapshot() *midend_dto.SVGCatalogueSnapshot {
	return nil
}

// IsEnabled always returns false.
//
// Returns bool which is false.
func (disabledSVGCatalogue) IsEnabled() bool {
	return false
}

// DefaultCompilerDependencies builds CompilerDependencies with renderer and
// DisabledSVGCatalogue(). When renderer is nil, DisabledStaticRenderer() is used.
//
// Takes renderer (StaticRenderer) which renders static subtrees, or nil.
//
// Returns CompilerDependencies which has safe non-nil static renderer and SVG catalogue
// ports.
func DefaultCompilerDependencies(renderer StaticRenderer) CompilerDependencies {
	if renderer == nil {
		renderer = DisabledStaticRenderer()
	}
	return CompilerDependencies{
		StaticRenderer: renderer,
		SVGCatalogue:   DisabledSVGCatalogue(),
	}
}

// DisabledStaticRenderer returns an explicit disabled StaticRenderer port for
// environments that do not support build-time prerendering such as WASM builds.
//
// Returns StaticRenderer which reports that the service is disabled.
func DisabledStaticRenderer() StaticRenderer {
	return disabledStaticRenderer{}
}

// DisabledSVGCatalogue returns an explicit disabled SVGCataloguePort for environments
// without build-time SVG catalogue access.
//
// Returns SVGCataloguePort which reports that the service is disabled.
func DisabledSVGCatalogue() SVGCataloguePort {
	return disabledSVGCatalogue{}
}
