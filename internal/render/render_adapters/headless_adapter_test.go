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

package render_adapters

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/internal/wasm/wasm_domain"
)

func TestHeadlessRendererAdapter_RenderASTToString(t *testing.T) {
	t.Parallel()

	orchestrator := render_domain.NewRenderOrchestrator(nil, nil, nil, nil)
	adapter := NewHeadlessRendererAdapter(orchestrator)
	require.NotNil(t, adapter)

	tmpl := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType: ast_domain.NodeElement,
				TagName:  "p",
				Children: []*ast_domain.TemplateNode{
					{
						NodeType:    ast_domain.NodeText,
						TextContent: "hello headless",
					},
				},
			},
		},
	}

	output, err := adapter.RenderASTToString(t.Context(), wasm_domain.HeadlessRenderOptions{
		Template: tmpl,
		Metadata: &templater_dto.InternalMetadata{Title: "Headless"},
	})
	require.NoError(t, err)
	assert.Contains(t, output, "<p>hello headless</p>")
}
