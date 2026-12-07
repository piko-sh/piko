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
	"sync/atomic"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/render/render_dto"
)

// MockStaticRenderer is a test double for StaticRenderer where nil function fields return
// zero values and call counts are tracked atomically.
type MockStaticRenderer struct {
	// RenderStaticNodeFunc supplies the mock's rendering behaviour.
	//
	// Takes node (*ast_domain.TemplateNode) which roots the subtree to render.
	// Takes options (render_dto.StaticRenderOptions) which configure the render.
	//
	// Returns []byte which holds the rendered HTML.
	// Returns error which reports a failed render.
	RenderStaticNodeFunc func(ctx context.Context, node *ast_domain.TemplateNode, options render_dto.StaticRenderOptions) ([]byte, error)

	// IsEnabledFunc supplies the mock's availability.
	//
	// Returns bool which reports whether rendering is available.
	IsEnabledFunc func() bool

	// RenderStaticNodeCallCount tracks how many times RenderStaticNode was called.
	RenderStaticNodeCallCount atomic.Int64

	// IsEnabledCallCount tracks how many times IsEnabled was called.
	IsEnabledCallCount atomic.Int64
}

var (
	_ StaticRenderer = (*MockStaticRenderer)(nil)
)

// RenderStaticNode delegates to RenderStaticNodeFunc if set.
//
// Takes node (*ast_domain.TemplateNode) which roots the static subtree.
// Takes options (render_dto.StaticRenderOptions) which configure the render.
//
// Returns []byte which holds the rendered HTML, or nil when no callback is configured.
// Returns error which reports a render failure, or nil when no callback is configured.
func (m *MockStaticRenderer) RenderStaticNode(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	options render_dto.StaticRenderOptions,
) ([]byte, error) {
	m.RenderStaticNodeCallCount.Add(1)
	if m.RenderStaticNodeFunc != nil {
		return m.RenderStaticNodeFunc(ctx, node, options)
	}
	return nil, nil
}

// IsEnabled delegates to IsEnabledFunc if set.
//
// Returns bool which is the callback result, or false when no callback is configured.
func (m *MockStaticRenderer) IsEnabled() bool {
	m.IsEnabledCallCount.Add(1)
	if m.IsEnabledFunc != nil {
		return m.IsEnabledFunc()
	}
	return false
}
