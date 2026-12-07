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

package midend_domain_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/render/render_dto"
)

func TestMockStaticRenderer_ZeroValueIsUsable(t *testing.T) {
	t.Parallel()

	var mock midend_domain.MockStaticRenderer

	rendered, err := mock.RenderStaticNode(t.Context(), nil, render_dto.StaticRenderOptions{})
	require.NoError(t, err)
	assert.Nil(t, rendered)
	assert.False(t, mock.IsEnabled())
	assert.Equal(t, int64(1), mock.RenderStaticNodeCallCount.Load())
	assert.Equal(t, int64(1), mock.IsEnabledCallCount.Load())
}

func TestMockStaticRenderer_DelegatesToFunctions(t *testing.T) {
	t.Parallel()

	expectedErr := errors.New("render failed")
	node := ast_domain.NewElementNode("p", nil, nil)
	mock := &midend_domain.MockStaticRenderer{
		RenderStaticNodeFunc: func(_ context.Context, gotNode *ast_domain.TemplateNode, options render_dto.StaticRenderOptions) ([]byte, error) {
			assert.Same(t, node, gotNode)
			assert.True(t, options.StripHTMLComments)
			return []byte("<p></p>"), expectedErr
		},
		IsEnabledFunc: func() bool { return true },
	}

	rendered, err := mock.RenderStaticNode(t.Context(), node, render_dto.StaticRenderOptions{StripHTMLComments: true})
	require.ErrorIs(t, err, expectedErr)
	assert.Equal(t, []byte("<p></p>"), rendered)
	assert.True(t, mock.IsEnabled())
}

func TestMockSVGCatalogue_ZeroValueIsUsable(t *testing.T) {
	t.Parallel()

	var mock midend_domain.MockSVGCatalogue

	assert.Nil(t, mock.Snapshot())
	assert.False(t, mock.IsEnabled())
	assert.Equal(t, int64(1), mock.SnapshotCallCount.Load())
	assert.Equal(t, int64(1), mock.IsEnabledCallCount.Load())
}

func TestMockSVGCatalogue_DelegatesToFunctions(t *testing.T) {
	t.Parallel()

	snapshot := &midend_dto.SVGCatalogueSnapshot{}
	mock := &midend_domain.MockSVGCatalogue{
		SnapshotFunc:  func() *midend_dto.SVGCatalogueSnapshot { return snapshot },
		IsEnabledFunc: func() bool { return true },
	}

	assert.Same(t, snapshot, mock.Snapshot())
	assert.True(t, mock.IsEnabled())
}
