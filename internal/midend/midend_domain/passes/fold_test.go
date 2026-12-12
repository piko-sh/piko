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
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestFoldStyleObjectsRefusesReorderingKeysAndHandlesShowOnlyMerge(t *testing.T) {
	t.Parallel()

	reorderedNode := ast_domain.NewElementNode("p", nil, nil)
	reorderedNode.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
		Type: ast_domain.DirectiveStyle,
		Expression: &ast_domain.ObjectLiteral{
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "map[string]string"},
			},
			Pairs: map[string]ast_domain.Expression{
				"fontSize":    &ast_domain.Identifier{Name: "size"},
				"font-weight": &ast_domain.Identifier{Name: "weight"},
			},
		},
	})

	showNode := ast_domain.NewElementNode("p", []ast_domain.HTMLAttribute{{Name: "style", Value: "color: red"}}, nil)
	showNode.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{
		Type:       ast_domain.DirectiveShow,
		Expression: &ast_domain.Identifier{Name: "visible"},
	})

	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{reorderedNode, showNode}}
	bounds := passes.SlabBounds{}
	for _, root := range tree.RootNodes {
		require.NoError(t, passes.CountMaterialise(&bounds, root))
		require.NoError(t, passes.CountFoldStyleObjects(&bounds, root))
		require.NoError(t, passes.CountFoldClassObjects(&bounds, root))
		require.NoError(t, passes.CountLowerIfChains(&bounds, root))
		require.NoError(t, passes.CountElideHydrationKeys(&bounds, root))
	}
	slabs := midend_domain.NewSlabs(bounds)
	planContext := analysis.PlanContext{
		MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_style", IsPage: true},
		Mode:          analysis.PlanModeCompiled,
	}
	remarks := midend_dto.NewRemarkSink(true, 64)

	_, err := passes.MaterialiseStaticAttributes(tree, slabs, planContext, remarks)
	require.NoError(t, err)
	staticStyle, dynamicStyle := analysis.WrittenStyle(tree.RootNodes[1])
	assert.Equal(t, "color: red", staticStyle)
	assert.Nil(t, dynamicStyle)

	styleOutcome, err := passes.FoldStyleObjects(tree, slabs, remarks)
	require.NoError(t, err)
	assert.Zero(t, styleOutcome.Rewrites)
	assert.Equal(t, 1, styleOutcome.Refused)
}

func TestFoldDynamicAttributesAndCloneDepthGuard(t *testing.T) {
	t.Parallel()

	node := ast_domain.NewElementNode("p", []ast_domain.HTMLAttribute{{Name: "class", Value: "base"}}, nil)
	node.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name: "class",
			Expression: &ast_domain.ObjectLiteral{
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "map[string]bool"},
				},
				Pairs: map[string]ast_domain.Expression{"on": &ast_domain.Identifier{Name: "isOn"}},
			},
		},
	})
	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}
	slabs := midend_domain.NewSlabs(passes.SlabBounds{Nodes: 8, Attributes: 8})
	planContext := analysis.PlanContext{
		MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_dyn", IsPage: true},
		Mode:          analysis.PlanModeCompiled,
	}
	_, err := passes.MaterialiseStaticAttributes(tree, slabs, planContext, nil)
	require.NoError(t, err)
	outcome, err := passes.FoldClassObjects(tree, slabs, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, outcome.Rewrites)
	assert.Equal(t, `classParts("base", isOn ? "on")`, (*analysis.DynamicClassExpression(tree.RootNodes[0])).String())

	deepRoot := ast_domain.NewElementNode("div", nil, nil)
	cursor := deepRoot
	for range ast_domain.MaxCloneDepth + 2 {
		child := ast_domain.NewElementNode("div", nil, nil)
		cursor.Children = []*ast_domain.TemplateNode{child}
		cursor = child
	}
	deepTree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{deepRoot}}
	_, err = passes.FoldClassObjects(deepTree, slabs, nil)
	require.ErrorIs(t, err, ast_domain.ErrCloneDepthExceeded)
}
