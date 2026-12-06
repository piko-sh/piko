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

package optimisation

import (
	"context"
	"errors"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/render/render_dto"
)

var (
	// ErrMissingStaticRenderer reports a run that selects the prerender row without a static
	// renderer.
	ErrMissingStaticRenderer = errors.New("the prerender row needs a static renderer")
)

// StaticRenderer renders a static subtree to HTML bytes at build time. The prerender row
// stores the bytes on the hoisted node.
type StaticRenderer interface {
	// RenderStaticNode renders a static subtree to HTML bytes.
	//
	// Takes node (*ast_domain.TemplateNode) which is the root of the subtree's runtime form.
	// Takes options (render_dto.StaticRenderOptions) which holds the render's settings.
	//
	// Returns []byte which holds the rendered HTML.
	// Returns error when rendering fails.
	RenderStaticNode(ctx context.Context, node *ast_domain.TemplateNode, options render_dto.StaticRenderOptions) ([]byte, error)
}
