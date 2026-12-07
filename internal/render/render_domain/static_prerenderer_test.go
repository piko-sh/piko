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

package render_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/render/render_dto"
)

func TestRenderStaticNode_FailsOnDiagnostics(t *testing.T) {
	t.Parallel()

	orchestrator := &RenderOrchestrator{}
	node := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "piko:svg",
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "src", Value: "@/lib/icons/missing.svg"},
		},
	}

	rendered, err := orchestrator.RenderStaticNode(t.Context(), node, render_dto.StaticRenderOptions{})
	require.Error(t, err, "RenderStaticNode must fail loudly when rendering records diagnostics")
	assert.Nil(t, rendered)
}

func TestRenderStaticNode_RendersCleanStaticSubtree(t *testing.T) {
	t.Parallel()

	orchestrator := &RenderOrchestrator{}
	node := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Children: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeText, TextContent: "hello"},
		},
	}

	rendered, err := orchestrator.RenderStaticNode(t.Context(), node, render_dto.StaticRenderOptions{})
	require.NoError(t, err)
	assert.Equal(t, "<div>hello</div>", string(rendered))
}
