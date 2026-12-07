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

package midend_adapters_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_adapters"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/render/render_dto"
)

func TestNewStaticRendererAdapter_DelegatesAndEnables(t *testing.T) {
	t.Parallel()

	var gotNode *ast_domain.TemplateNode
	var gotOptions render_dto.StaticRenderOptions
	mock := &midend_domain.MockStaticRenderer{
		RenderStaticNodeFunc: func(_ context.Context, node *ast_domain.TemplateNode, options render_dto.StaticRenderOptions) ([]byte, error) {
			gotNode = node
			gotOptions = options
			return []byte("<p>hello</p>"), nil
		},
	}
	adapter := midend_adapters.NewStaticRendererAdapter(mock)
	require.True(t, adapter.IsEnabled())

	node := ast_domain.NewElementNode("p", nil, nil)
	options := render_dto.StaticRenderOptions{StripHTMLComments: true}

	rendered, err := adapter.RenderStaticNode(t.Context(), node, options)
	require.NoError(t, err)
	assert.Equal(t, []byte("<p>hello</p>"), rendered)
	assert.Same(t, node, gotNode)
	assert.Equal(t, options, gotOptions)
	assert.Equal(t, int64(1), mock.RenderStaticNodeCallCount.Load())
}

func TestNewStaticRendererAdapter_PropagatesRenderError(t *testing.T) {
	t.Parallel()

	expectedErr := errors.New("render failed")
	mock := &midend_domain.MockStaticRenderer{
		RenderStaticNodeFunc: func(context.Context, *ast_domain.TemplateNode, render_dto.StaticRenderOptions) ([]byte, error) {
			return nil, expectedErr
		},
	}
	adapter := midend_adapters.NewStaticRendererAdapter(mock)

	rendered, err := adapter.RenderStaticNode(t.Context(), ast_domain.NewElementNode("div", nil, nil), render_dto.StaticRenderOptions{})
	require.ErrorIs(t, err, expectedErr)
	assert.Nil(t, rendered)
}

func TestNewStaticRendererAdapter_NilReturnsDisabled(t *testing.T) {
	t.Parallel()

	adapter := midend_adapters.NewStaticRendererAdapter(nil)
	assert.False(t, adapter.IsEnabled())

	rendered, err := adapter.RenderStaticNode(t.Context(), ast_domain.NewElementNode("div", nil, nil), render_dto.StaticRenderOptions{})
	require.ErrorIs(t, err, midend_domain.ErrStaticRendererDisabled)
	assert.Nil(t, rendered)
}
