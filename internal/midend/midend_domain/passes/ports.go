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

package passes

import (
	"context"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/render/render_dto"
)

// NodeAllocator hands out copy-on-write storage for AST rewrite passes.
type NodeAllocator interface {
	// Node returns a shallow copy of original backed by the allocator.
	//
	// Takes original (*ast_domain.TemplateNode) which supplies the source to copy.
	//
	// Returns *ast_domain.TemplateNode which is the allocator-backed shallow copy.
	Node(original *ast_domain.TemplateNode) *ast_domain.TemplateNode

	// EmptyNode returns a zeroed TemplateNode backed by the allocator.
	//
	// Returns *ast_domain.TemplateNode which is the allocator-backed zeroed node.
	EmptyNode() *ast_domain.TemplateNode

	// Annotation returns a shallow copy of original backed by the allocator.
	//
	// Takes original (*ast_domain.GoGeneratorAnnotation) which supplies the source to copy.
	//
	// Returns *ast_domain.GoGeneratorAnnotation which is the allocator-backed shallow copy.
	Annotation(original *ast_domain.GoGeneratorAnnotation) *ast_domain.GoGeneratorAnnotation

	// ChildSlice allocates child slots.
	//
	// Takes length (int) which sets both the length and capacity of the slice.
	//
	// Returns []*ast_domain.TemplateNode which holds the allocated child slots.
	ChildSlice(length int) []*ast_domain.TemplateNode

	// AttributeSlice allocates attribute slots.
	//
	// Takes length (int) which sets both the length and capacity of the slice.
	//
	// Returns []ast_domain.HTMLAttribute which holds the allocated attribute slots.
	AttributeSlice(length int) []ast_domain.HTMLAttribute
}

// StaticNodeRenderer renders a context-free static subtree to HTML bytes at build time.
type StaticNodeRenderer interface {
	// RenderStaticNode renders node to static HTML bytes using options.
	//
	// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
	// Takes options (render_dto.StaticRenderOptions) which configures static rendering.
	//
	// Returns []byte which contains the rendered HTML.
	// Returns error which is non-nil when rendering fails.
	RenderStaticNode(
		ctx context.Context,
		node *ast_domain.TemplateNode,
		options render_dto.StaticRenderOptions,
	) ([]byte, error)
}
