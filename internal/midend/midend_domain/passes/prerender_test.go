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
	"context"
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_domain/passes"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/render/render_dto"
)

func TestMaterialiseFoldHoistAndPrerender(t *testing.T) {
	t.Parallel()

	boolMapAnnotation := &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{
			TypeExpression: &goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("bool")},
		},
	}
	stringMapAnnotation := &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{
			TypeExpression: &goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("string")},
		},
	}

	dynamicNode := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
		{Name: "class", Value: "card"},
		{Name: "style", Value: "margin: 0; color: red"},
	}, nil)
	dynamicNode.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
		Type: ast_domain.DirectiveClass,
		Expression: &ast_domain.ObjectLiteral{
			GoAnnotations: boolMapAnnotation,
			Pairs: map[string]ast_domain.Expression{
				"active": &ast_domain.Identifier{Name: "isActive"},
			},
		},
	})
	dynamicNode.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
		Type: ast_domain.DirectiveStyle,
		Expression: &ast_domain.ObjectLiteral{
			GoAnnotations: stringMapAnnotation,
			Pairs: map[string]ast_domain.Expression{
				"color": &ast_domain.Identifier{Name: "colour"},
			},
		},
	})

	staticNode := ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("a < b")})
	staticNode.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		IsStatic:             true,
		IsFullyPrerenderable: true,
	}

	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{dynamicNode, staticNode}}
	mainComponent := &annotator_dto.VirtualComponent{HashedName: "page_demo", IsPage: true}
	planContext := analysis.PlanContext{
		MainComponent: mainComponent,
		Mode:          analysis.PlanModeCompiled,
	}
	slabs := midend_domain.NewSlabs(passes.SlabBounds{Nodes: 32, Children: 32, Attributes: 32, Annotations: 8})
	remarks := midend_dto.NewRemarkSink(true, 64)

	materialiseOutcome, err := passes.MaterialiseStaticAttributes(tree, slabs, planContext, remarks)
	require.NoError(t, err)
	assert.True(t, materialiseOutcome.Changed)
	assert.Equal(t, "a &lt; b", tree.RootNodes[1].Children[0].TextContent)

	classOutcome, err := passes.FoldClassObjects(tree, slabs, remarks)
	require.NoError(t, err)
	assert.Equal(t, 1, classOutcome.Rewrites)
	assert.Equal(t, `classParts("card", isActive ? "active")`, (*analysis.DynamicClassExpression(tree.RootNodes[0])).String())

	styleOutcome, err := passes.FoldStyleObjects(tree, slabs, remarks)
	require.NoError(t, err)
	assert.Equal(t, 1, styleOutcome.Rewrites)
	assert.Equal(t, `styleDeclarations("color": colour, "margin": "0")`, (*analysis.DynamicStyleExpression(tree.RootNodes[0])).String())

	hoistOutcome, err := passes.HoistStaticSubtrees(tree, slabs, remarks)
	require.NoError(t, err)
	assert.Equal(t, 1, hoistOutcome.Rewrites)
	assert.True(t, tree.RootNodes[1].IsHoisted)

	renderer := newFixedStaticRenderer([]byte("<p>a &lt; b</p>"))
	prerenderOutcome, err := passes.PrerenderStaticSubtrees(t.Context(), tree, slabs, planContext, renderer, false, remarks)
	require.NoError(t, err)
	assert.Equal(t, 1, prerenderOutcome.Rewrites)
	assert.Equal(t, int64(1), renderer.RenderStaticNodeCallCount.Load())
	assert.Equal(t, []byte("<p>a &lt; b</p>"), tree.RootNodes[1].PrerenderedHTML)
}

func TestHoistSplitsStaticLoopAndConditionalAndPrerenderRefusesContextBound(t *testing.T) {
	t.Parallel()

	loopNode := ast_domain.NewElementNode("li", nil, []*ast_domain.TemplateNode{
		{NodeType: ast_domain.NodeText, TextContent: "static item", GoAnnotations: &ast_domain.GoGeneratorAnnotation{IsStatic: true}},
	})
	loopNode.Key = &ast_domain.StringLiteral{Value: "loop-k"}
	loopNode.GoAnnotations = &ast_domain.GoGeneratorAnnotation{IsStructurallyStatic: true}
	loopNode.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			ItemVariable: &ast_domain.Identifier{Name: "item"},
			Collection:   &ast_domain.Identifier{Name: "items"},
		},
	})

	conditionalNode := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{
		{NodeType: ast_domain.NodeElement, TagName: ast_domain.TagPikoSVG, GoAnnotations: &ast_domain.GoGeneratorAnnotation{IsStatic: true}},
	})
	conditionalNode.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		IsStructurallyStatic: true,
		IsFullyPrerenderable: true,
	}
	conditionalNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: &ast_domain.Identifier{Name: "show"},
		ChainID:    1,
	})

	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode, conditionalNode}}
	bounds := passes.SlabBounds{}
	for _, root := range tree.RootNodes {
		require.NoError(t, passes.CountHoistStaticSubtrees(&bounds, root))
		require.NoError(t, passes.CountPrerenderStaticSubtrees(&bounds, root))
	}
	slabs := midend_domain.NewSlabs(bounds)
	remarks := midend_dto.NewRemarkSink(true, 64)

	hoistOutcome, err := passes.HoistStaticSubtrees(tree, slabs, remarks)
	require.NoError(t, err)
	assert.Equal(t, 2, hoistOutcome.Rewrites)
	assert.Equal(t, ast_domain.NodeFragment, tree.RootNodes[0].NodeType)
	assert.NotNil(t, tree.RootNodes[0].GetDirective(ast_domain.DirectiveFor))
	assert.True(t, tree.RootNodes[0].Children[0].IsHoisted)
	assert.Nil(t, tree.RootNodes[0].Children[0].GetDirective(ast_domain.DirectiveFor))

	hoistAgain, err := passes.HoistStaticSubtrees(tree, slabs, remarks)
	require.NoError(t, err)
	assert.Zero(t, hoistAgain.Rewrites)

	renderer := newFixedStaticRenderer([]byte("<span></span>"))
	planContext := analysis.PlanContext{
		MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_hoist", IsPage: true},
		Mode:          analysis.PlanModeCompiled,
	}
	prerenderOutcome, err := passes.PrerenderStaticSubtrees(t.Context(), tree, slabs, planContext, renderer, true, remarks)
	require.NoError(t, err)
	assert.Zero(t, prerenderOutcome.Rewrites)
	assert.Equal(t, 1, prerenderOutcome.Refused)
	assert.Zero(t, renderer.RenderStaticNodeCallCount.Load())
}

func newFixedStaticRenderer(html []byte) *midend_domain.MockStaticRenderer {
	return &midend_domain.MockStaticRenderer{
		RenderStaticNodeFunc: func(context.Context, *ast_domain.TemplateNode, render_dto.StaticRenderOptions) ([]byte, error) {
			return html, nil
		},
		IsEnabledFunc: func() bool { return true },
	}
}
