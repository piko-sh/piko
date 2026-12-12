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

package midend_adapters

import (
	"context"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_domain/passes"
	"piko.sh/piko/internal/render/render_dto"
)

var (
	_ midend_domain.StaticRenderer = (*staticRendererAdapter)(nil)
)

// StaticNodeRenderer is an alias for passes.StaticNodeRenderer so callers adapt any
// build-time static HTML renderer (such as RenderOrchestrator) without duplicating the
// interface definition.
type StaticNodeRenderer = passes.StaticNodeRenderer

// staticRendererAdapter adapts a StaticNodeRenderer to midend_domain.StaticRenderer.
type staticRendererAdapter struct {
	// renderer is the underlying static HTML node renderer.
	renderer StaticNodeRenderer
}

// RenderStaticNode delegates build-time static HTML rendering to the wrapped renderer.
//
// Takes node (*ast_domain.TemplateNode) which is the runtime form to render.
// Takes options (render_dto.StaticRenderOptions) which configures rendering.
//
// Returns []byte which contains the rendered HTML.
// Returns error which reports a rendering failure.
func (adapter *staticRendererAdapter) RenderStaticNode(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	options render_dto.StaticRenderOptions,
) ([]byte, error) {
	return adapter.renderer.RenderStaticNode(ctx, node, options)
}

// IsEnabled reports that static prerendering is active.
//
// Returns bool which is always true for an active adapter.
func (*staticRendererAdapter) IsEnabled() bool {
	return true
}

// NewStaticRendererAdapter wraps renderer as a midend_domain.StaticRenderer. When
// renderer is nil, midend_domain.DisabledStaticRenderer() is returned so callers never
// observe a nil-dereference panic.
//
// Takes renderer (StaticNodeRenderer) which renders static subtrees, or nil.
//
// Returns midend_domain.StaticRenderer which is ready for CompilerDependencies.
func NewStaticRendererAdapter(renderer StaticNodeRenderer) midend_domain.StaticRenderer {
	if renderer == nil {
		return midend_domain.DisabledStaticRenderer()
	}
	return &staticRendererAdapter{renderer: renderer}
}
