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

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_domain/passes"
	"piko.sh/piko/internal/midend/midend_dto"
)

func keyedElement(tag string, key string, attrs ...ast_domain.HTMLAttribute) *ast_domain.TemplateNode {
	node := ast_domain.NewElementNode(tag, attrs, nil)
	node.Key = &ast_domain.StringLiteral{Value: key}
	return node
}

func runElideKeys(
	t *testing.T,
	roots []*ast_domain.TemplateNode,
	options passes.ElideHydrationKeysOptions,
) (*ast_domain.TemplateAST, passes.PassOutcome, *midend_dto.RemarkSink) {
	t.Helper()

	template := &ast_domain.TemplateAST{RootNodes: roots}
	var bounds passes.SlabBounds
	for _, root := range template.RootNodes {
		require.NoError(t, passes.CountElideHydrationKeys(&bounds, root))
	}
	slabs := midend_domain.NewSlabs(bounds)
	remarks := midend_dto.NewRemarkSink(true, 64)
	outcome, err := passes.ElideHydrationKeysWithOptions(template, slabs, options, remarks)
	require.NoError(t, err)
	return template, outcome, remarks
}

func TestElideHydrationKeys_StaticPageElidesKeysAndRespectsNil(t *testing.T) {
	t.Parallel()

	outcome, err := passes.ElideHydrationKeys(nil, midend_domain.NewSlabs(passes.SlabBounds{}), nil)
	require.NoError(t, err)
	assert.False(t, outcome.Changed)

	child := keyedElement("p", "k1")
	root := keyedElement("div", "k0")
	root.Children = []*ast_domain.TemplateNode{child}

	template, outcome, remarks := runElideKeys(t, []*ast_domain.TemplateNode{root}, passes.ElideHydrationKeysOptions{
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: false,
	})
	assert.True(t, outcome.Changed)
	assert.Equal(t, 2, outcome.Rewrites)
	assert.Nil(t, template.RootNodes[0].Key)
	assert.Nil(t, template.RootNodes[0].Children[0].Key)
	assert.Positive(t, remarks.Count())
}

func TestElideHydrationKeys_RetainsPBindSpreadAndHandlesCaseInsensitiveID(t *testing.T) {
	t.Parallel()

	spreadNode := keyedElement("div", "k-spread")
	spreadNode.SetBinds(map[string]*ast_domain.Directive{
		"": {Type: ast_domain.DirectiveBind, Expression: &ast_domain.Identifier{Name: "attrs"}},
	})

	inputWithUpperID := keyedElement("input", "k-id", ast_domain.HTMLAttribute{Name: "ID", Value: "email"})
	inputWithoutID := keyedElement("input", "k-no-id")
	customEl := keyedElement("my-widget", "k-custom")
	vtNode := keyedElement("div", "k-vt", ast_domain.HTMLAttribute{Name: "style", Value: "view-transition-name: hero"})
	plainSpan := keyedElement("span", "k-span")

	root := keyedElement("main", "k-root")
	root.Children = []*ast_domain.TemplateNode{
		spreadNode,
		inputWithUpperID,
		inputWithoutID,
		customEl,
		vtNode,
		plainSpan,
	}

	template, outcome, _ := runElideKeys(t, []*ast_domain.TemplateNode{root}, passes.ElideHydrationKeysOptions{
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: true,
	})
	assert.True(t, outcome.Changed)
	children := template.RootNodes[0].Children

	assert.NotNil(t, children[0].Key, "bare p-bind spread must retain hydration key")
	assert.Nil(t, children[1].Key, "input with case-insensitive ID attribute can elide key")
	assert.NotNil(t, children[2].Key, "stateful input without id must retain hydration key")
	assert.NotNil(t, children[3].Key, "custom element must retain hydration key")
	assert.NotNil(t, children[4].Key, "view-transition-name element must retain hydration key")
	assert.Nil(t, children[5].Key, "plain span can elide key")
}

func TestElideHydrationKeys_ConditionalLoopAndPartialRules(t *testing.T) {
	t.Parallel()

	posLoop := keyedElement("li", "k-pos")
	posLoop.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			Collection: &ast_domain.Identifier{
				Name: "items",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					CollectionKind: ast_domain.CollectionPositional,
				},
			},
		},
	})
	ulPos := keyedElement("ul", "k-ul-pos")
	ulPos.Children = []*ast_domain.TemplateNode{posLoop}

	mapLoop := keyedElement("li", "k-map")
	mapLoop.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			Collection: &ast_domain.Identifier{Name: "m"},
		},
	})
	ulMap := keyedElement("ul", "k-ul-map")
	ulMap.Children = []*ast_domain.TemplateNode{mapLoop}

	condEl := keyedElement("p", "k-if")
	condEl.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: &ast_domain.Identifier{Name: "ok"},
	})

	authorKey := keyedElement("div", "k-author")
	authorKey.SetDirective(ast_domain.DirectiveKey, &ast_domain.Directive{
		Type:       ast_domain.DirectiveKey,
		Expression: &ast_domain.StringLiteral{Value: "explicit"},
	})

	partialRoot := keyedElement("section", "k-partial", ast_domain.HTMLAttribute{Name: "partial_name", Value: "card"})

	root := keyedElement("div", "k-root")
	root.Children = []*ast_domain.TemplateNode{ulPos, ulMap, condEl, authorKey, partialRoot}

	template, _, _ := runElideKeys(t, []*ast_domain.TemplateNode{root}, passes.ElideHydrationKeysOptions{
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: true,
	})
	children := template.RootNodes[0].Children

	assert.Nil(t, children[0].Children[0].Key, "positional sole-child loop elides generated key")
	assert.NotNil(t, children[1].Children[0].Key, "non-positional loop retains key")
	assert.NotNil(t, children[2].Key, "conditional node retains key")
	assert.NotNil(t, children[3].Key, "explicit author p-key retains key")
	assert.NotNil(t, children[4].Key, "partial root retains key")
}

func TestElideHydrationKeys_RetainsDynamicStyleViewTransitionAndOpaqueStyles(t *testing.T) {
	t.Parallel()

	pStyleVT := keyedElement("div", "k-pstyle-vt")
	pStyleVT.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
		Type: ast_domain.DirectiveStyle,
		Expression: &ast_domain.ObjectLiteral{
			Pairs: map[string]ast_domain.Expression{
				"viewTransitionName": &ast_domain.StringLiteral{Value: "card"},
			},
		},
	})

	dynStyleDeclVT := keyedElement("div", "k-decl-vt")
	dynStyleDeclVT.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name: "style",
			Expression: &midend_dto.StyleDeclarations{
				Declarations: []midend_dto.StyleDeclaration{
					{Property: "view-transition-name", Value: &ast_domain.StringLiteral{Value: "hero"}},
				},
			},
		},
	})

	opaqueDynStyle := keyedElement("div", "k-opaque")
	opaqueDynStyle.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name:       "style",
			Expression: &ast_domain.Identifier{Name: "dynamicStyles"},
		},
	})

	staticMergeVT := keyedElement("div", "k-merge-vt")
	staticMergeVT.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
		Type: ast_domain.DirectiveStyle,
		Expression: midend_dto.NewStaticMerge(
			"view-transition-name: badge",
			&ast_domain.ObjectLiteral{
				Pairs: map[string]ast_domain.Expression{"color": &ast_domain.StringLiteral{Value: "red"}},
			},
		),
	})

	safeObjStyle := keyedElement("div", "k-safe-style")
	safeObjStyle.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
		Type: ast_domain.DirectiveStyle,
		Expression: &ast_domain.ObjectLiteral{
			Pairs: map[string]ast_domain.Expression{"color": &ast_domain.Identifier{Name: "colour"}},
		},
	})

	root := keyedElement("main", "k-root")
	root.Children = []*ast_domain.TemplateNode{pStyleVT, dynStyleDeclVT, opaqueDynStyle, staticMergeVT, safeObjStyle}

	template, _, _ := runElideKeys(t, []*ast_domain.TemplateNode{root}, passes.ElideHydrationKeysOptions{
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: true,
	})
	children := template.RootNodes[0].Children

	assert.NotNil(t, children[0].Key, "p-style with viewTransitionName must retain p-key")
	assert.NotNil(t, children[1].Key, ":style StyleDeclarations with view-transition-name must retain p-key")
	assert.NotNil(t, children[2].Key, "opaque dynamic :style expression must conservatively retain p-key")
	assert.NotNil(t, children[3].Key, "StaticMerge carrying view-transition-name must retain p-key")
	assert.Nil(t, children[4].Key, "safe object p-style without view-transition-name can elide p-key")
}

func TestElideHydrationKeys_StandaloneFallbackAndEffectiveKeyAnnotation(t *testing.T) {
	t.Parallel()

	keyExpression := &ast_domain.StringLiteral{Value: "root-if"}
	ifNode := ast_domain.NewElementNode("div", nil, nil)
	ifNode.Key = keyExpression
	ifNode.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		EffectiveKeyExpression: &ast_domain.Identifier{Name: "effKey"},
	}
	ifNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{Type: ast_domain.DirectiveIf})

	elseIfNode := ast_domain.NewElementNode("div", nil, nil)
	elseIfNode.Key = &ast_domain.StringLiteral{Value: "root-elseif"}
	elseIfNode.SetDirective(ast_domain.DirectiveElseIf, &ast_domain.Directive{Type: ast_domain.DirectiveElseIf, ChainKey: keyExpression})

	elseNode := ast_domain.NewElementNode("div", nil, nil)
	elseNode.Key = &ast_domain.StringLiteral{Value: "root-else"}
	elseNode.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{Type: ast_domain.DirectiveElse, ChainKey: keyExpression})

	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{ifNode, ast_domain.NewTextNode(" "), elseIfNode, elseNode}}
	bounds := passes.SlabBounds{}
	for _, root := range tree.RootNodes {
		require.NoError(t, passes.CountElideHydrationKeys(&bounds, root))
	}
	slabs := midend_domain.NewSlabs(bounds)

	outcome, err := passes.ElideHydrationKeys(tree, slabs, nil)
	require.NoError(t, err)
	assert.Equal(t, 3, outcome.Rewrites)
	assert.Nil(t, tree.RootNodes[0].GoAnnotations.EffectiveKeyExpression)
	assert.NotNil(t, ifNode.GoAnnotations.EffectiveKeyExpression)
	assert.Equal(t, uint32(1), tree.RootNodes[0].GetDirective(ast_domain.DirectiveIf).ChainID)
	assert.Equal(t, uint32(1), tree.RootNodes[2].GetDirective(ast_domain.DirectiveElseIf).ChainID)
	assert.Equal(t, uint32(1), tree.RootNodes[3].GetDirective(ast_domain.DirectiveElse).ChainID)

	deepRoot := ast_domain.NewElementNode("div", nil, nil)
	cursor := deepRoot
	for range ast_domain.MaxCloneDepth + 2 {
		child := ast_domain.NewElementNode("div", nil, nil)
		cursor.Children = []*ast_domain.TemplateNode{child}
		cursor = child
	}
	deepTree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{deepRoot}}
	_, err = passes.ElideHydrationKeys(deepTree, slabs, nil)
	require.ErrorIs(t, err, ast_domain.ErrCloneDepthExceeded)
}

func TestElideHydrationKeys_KeepsKeyForMixedCaseFocusableAttributes(t *testing.T) {
	t.Parallel()

	staticTabIndex := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{{Name: "tabIndex", Value: "0"}}, nil)
	staticTabIndex.Key = &ast_domain.StringLiteral{Value: "k-tab"}

	dynamicEditable := ast_domain.NewElementNode("div", nil, nil)
	dynamicEditable.Key = &ast_domain.StringLiteral{Value: "k-edit"}
	dynamicEditable.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{Name: "contentEditable", Expression: &ast_domain.BooleanLiteral{Value: true}},
	})

	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{staticTabIndex, dynamicEditable}}
	bounds := passes.SlabBounds{}
	for _, root := range tree.RootNodes {
		require.NoError(t, passes.CountElideHydrationKeys(&bounds, root))
	}
	slabs := midend_domain.NewSlabs(bounds)

	outcome, err := passes.ElideHydrationKeysWithOptions(tree, slabs, passes.ElideHydrationKeysOptions{
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: true,
	}, nil)
	require.NoError(t, err)
	assert.Equal(t, 0, outcome.Rewrites)
	assert.Equal(t, 2, outcome.Refused)
	assert.NotNil(t, tree.RootNodes[0].Key)
	assert.NotNil(t, tree.RootNodes[1].Key)
}
