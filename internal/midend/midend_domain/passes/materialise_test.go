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

package passes_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_domain/passes"
)

func TestMaterialisePreview_ClearsStaticEventsButKeepsDynamicEvents(t *testing.T) {
	t.Parallel()

	node := ast_domain.NewElementNode("button", nil, nil)
	node.SetOnEvents(map[string][]ast_domain.Directive{
		"click": {
			{
				Type:          ast_domain.DirectiveOn,
				Modifier:      analysis.ActionModifierName,
				IsStaticEvent: true,
				Expression:    &ast_domain.CallExpression{Callee: &ast_domain.Identifier{Name: "save"}},
			},
			{
				Type:          ast_domain.DirectiveOn,
				Modifier:      analysis.ActionModifierName,
				IsStaticEvent: false,
				Expression:    &ast_domain.CallExpression{Callee: &ast_domain.Identifier{Name: "del"}, Args: []ast_domain.Expression{&ast_domain.Identifier{Name: "id"}}},
			},
		},
	})
	node.SetCustomEvents(map[string][]ast_domain.Directive{
		"ping": {
			{
				Type:          ast_domain.DirectiveEvent,
				Modifier:      analysis.HelperModifierName,
				IsStaticEvent: true,
				Expression:    &ast_domain.CallExpression{Callee: &ast_domain.Identifier{Name: "pong"}},
			},
		},
	})
	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}
	slabs := midend_domain.NewSlabs(passes.SlabBounds{Nodes: 8, Attributes: 8})
	planContext := analysis.PlanContext{
		MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_evt", IsPage: true},
		Mode:          analysis.PlanModePreview,
	}

	outcome, err := passes.MaterialiseStaticAttributes(tree, slabs, planContext, nil)
	require.NoError(t, err)
	assert.True(t, outcome.Changed)
	outNode := tree.RootNodes[0]
	assert.Len(t, outNode.OnEvents()["click"], 1, "only dynamic click handler remains")
	assert.Nil(t, outNode.CustomEvents(), "all static custom event handlers cleared")
	_, hasOnClick := outNode.GetAttribute("p-on:click")
	assert.True(t, hasOnClick)
	_, hasCustom := outNode.GetAttribute("p-event:ping")
	assert.True(t, hasCustom)
}

func TestMaterialiseStaticAttributes_LeavesRawTextUnescaped(t *testing.T) {
	t.Parallel()

	rawHTML := &ast_domain.TemplateNode{NodeType: ast_domain.NodeRawHTML, TextContent: "<b>A & B</b>"}
	comment := &ast_domain.TemplateNode{NodeType: ast_domain.NodeComment, TextContent: " a < b & c "}
	script := ast_domain.NewElementNode("script", nil, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode("const ok = a < b && c > d;"),
	})
	style := ast_domain.NewElementNode("STYLE", nil, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode(".a > .b { content: 'x & y'; }"),
	})
	paragraph := ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode("x < y & z"),
	})

	tree := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{rawHTML, comment, script, style, paragraph},
	}
	var bounds passes.SlabBounds
	for _, root := range tree.RootNodes {
		require.NoError(t, passes.CountMaterialise(&bounds, root))
	}
	slabs := midend_domain.NewSlabs(bounds)
	planContext := analysis.PlanContext{
		MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_mat", IsPage: true},
		Mode:          analysis.PlanModeCompiled,
	}

	_, err := passes.MaterialiseStaticAttributes(tree, slabs, planContext, nil)
	require.NoError(t, err)

	assert.Equal(t, "<b>A & B</b>", tree.RootNodes[0].TextContent)
	assert.Same(t, rawHTML, tree.RootNodes[0], "untouched NodeRawHTML stays shared copy-on-write")
	assert.Equal(t, " a < b & c ", tree.RootNodes[1].TextContent)
	assert.Same(t, comment, tree.RootNodes[1], "untouched NodeComment stays shared copy-on-write")
	assert.Equal(t, "const ok = a < b && c > d;", tree.RootNodes[2].Children[0].TextContent)
	assert.Equal(t, ".a > .b { content: 'x & y'; }", tree.RootNodes[3].Children[0].TextContent)
	assert.Equal(t, "x &lt; y &amp; z", tree.RootNodes[4].Children[0].TextContent)
}
