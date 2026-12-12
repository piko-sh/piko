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

package driven_code_emitter_go_literal

import (
	goast "go/ast"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestIsElseClauseNode(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		node *ast_domain.TemplateNode
		name string
		want bool
	}{
		{name: "a node without a branch directive", node: &ast_domain.TemplateNode{TagName: "div"}, want: false},
		{name: "a p-else branch", node: (&ast_domain.TemplateNode{TagName: "div"}).SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{}), want: true},
		{name: "a p-else-if branch", node: (&ast_domain.TemplateNode{TagName: "div"}).SetDirective(ast_domain.DirectiveElseIf, &ast_domain.Directive{}), want: true},
		{name: "a p-if branch", node: (&ast_domain.TemplateNode{TagName: "div"}).SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{}), want: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, isElseClauseNode(tc.node))
		})
	}
}

func staticChild(tagName string) *ast_domain.TemplateNode {
	return &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  tagName,
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			IsStatic:             true,
			IsStructurallyStatic: true,
		},
		Children: []*ast_domain.TemplateNode{
			{
				NodeType:      ast_domain.NodeText,
				TextContent:   "text",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{IsStatic: true, IsStructurallyStatic: true},
			},
		},
	}
}

func hoistableBodyRoot(children []*ast_domain.TemplateNode) *ast_domain.TemplateNode {
	return &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "section",
		Key:      &ast_domain.StringLiteral{Value: "r.0"},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			IsStatic:             false,
			IsStructurallyStatic: true,
		},
		Children: children,
	}
}

func statementsAppendHoistedNode(statements []goast.Stmt) bool {
	if len(statements) != 1 {
		return false
	}
	assignment, ok := statements[0].(*goast.AssignStmt)
	if !ok || len(assignment.Rhs) != 1 {
		return false
	}
	call, ok := assignment.Rhs[0].(*goast.CallExpr)
	if !ok || len(call.Args) != 2 {
		return false
	}
	identifier, ok := call.Args[1].(*goast.Ident)
	return ok && strings.HasPrefix(identifier.Name, staticNodeNamePrefix)
}

func optimisedRoots(t *testing.T, hoisting bool, roots ...*ast_domain.TemplateNode) []*ast_domain.TemplateNode {
	t.Helper()
	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		Template:      &ast_domain.TemplateAST{RootNodes: roots},
		MainComponent: &annotator_dto.VirtualComponent{IsPage: true},
		Policy:        policyForSettings(generator_dto.EmissionSettings{StaticHoisting: allKindsWhen(hoisting)}),
		Kind:          midend_dto.ComponentPage,
	})
	require.NoError(t, err)
	return result.Tree.Template.RootNodes
}

func hoistingEmitter(t *testing.T, hoisting bool) *emitter {
	t.Helper()
	em := requireEmitter(t)
	em.ctx = NewEmitterContext()
	return em
}

func TestHoistedBody_ABranchBodyTheStageHoistedAppendsTheSharedStaticNode(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		structural ast_domain.DirectiveType
		hoisting   bool
	}{
		{name: "a hoisted p-if body", structural: ast_domain.DirectiveIf, hoisting: true},
		{name: "a hoisted p-else body", structural: ast_domain.DirectiveElse, hoisting: true},
		{name: "a p-if body the stage left alone is emitted dynamically", structural: ast_domain.DirectiveIf, hoisting: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			root := hoistableBodyRoot([]*ast_domain.TemplateNode{staticChild("p"), staticChild("span")})
			root.SetDirective(testCase.structural, &ast_domain.Directive{Type: testCase.structural, Expression: &ast_domain.Identifier{Name: "state"}})
			branch := optimisedRoots(t, testCase.hoisting, root)[0]
			em := hoistingEmitter(t, testCase.hoisting)
			conditionalEmitter := newIfEmitter(em, em.astBuilder.expressionEmitter, em.astBuilder)

			_, body, diagnostics := conditionalEmitter.buildConditionalBody(t.Context(), branch, cachedIdent("children"), func(node *ast_domain.TemplateNode) { node.SetDirective(testCase.structural, nil) })

			require.Empty(t, diagnostics)
			assert.Equal(t, testCase.hoisting, statementsAppendHoistedNode(body))
			assert.NotNil(t, branch.GetDirective(testCase.structural), "lowering never writes the stage tree")
		})
	}
}

func TestHoistedBody_ALoopBodyTheStageHoistedAppendsTheSharedStaticNode(t *testing.T) {
	t.Parallel()

	for _, hoisting := range []bool{true, false} {
		root := hoistableBodyRoot([]*ast_domain.TemplateNode{staticChild("p")})
		root.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{Type: ast_domain.DirectiveFor, Expression: &ast_domain.ForInExpression{
			ItemVariable: &ast_domain.Identifier{Name: "item"},
			Collection:   &ast_domain.Identifier{Name: "items"},
		}})
		loop := optimisedRoots(t, hoisting, root)[0]
		em := hoistingEmitter(t, hoisting)
		loopEmitter := newForEmitter(em, em.astBuilder.expressionEmitter, em.astBuilder)

		body, diagnostics := loopEmitter.generateLoopItemCode(t.Context(), loop, cachedIdent("children"))

		require.Empty(t, diagnostics)
		assert.Equal(t, hoisting, statementsAppendHoistedNode(body), "hoisting %v", hoisting)
		assert.NotNil(t, loop.GetDirective(ast_domain.DirectiveFor), "lowering never writes the stage tree")
	}
}

func TestHoistedBody_AChainOfWrappersLowersAsOneChain(t *testing.T) {
	t.Parallel()

	key := &ast_domain.StringLiteral{Value: "r.0"}
	branch := func(structural ast_domain.DirectiveType, expression ast_domain.Expression) *ast_domain.TemplateNode {
		node := hoistableBodyRoot([]*ast_domain.TemplateNode{staticChild("p")})
		node.Key = key
		directive := &ast_domain.Directive{Type: structural, Expression: expression}
		if structural != ast_domain.DirectiveIf {
			directive.ChainKey = key
		}
		return node.SetDirective(structural, directive)
	}
	roots := optimisedRoots(t, true,
		branch(ast_domain.DirectiveIf, &ast_domain.BooleanLiteral{Value: true}),
		branch(ast_domain.DirectiveElseIf, &ast_domain.BooleanLiteral{Value: false}),
		branch(ast_domain.DirectiveElse, nil),
	)
	em := hoistingEmitter(t, true)
	conditionalEmitter := newIfEmitter(em, em.astBuilder.expressionEmitter, em.astBuilder)

	statements, consumed, diagnostics := conditionalEmitter.emitChain(t.Context(), roots[0], roots, 0, cachedIdent("children"), "", "")

	require.Empty(t, diagnostics)
	assert.Equal(t, 3, consumed, "the p-else-if and p-else wrappers join the chain")
	ifStatement, ok := statements[len(statements)-1].(*goast.IfStmt)
	require.True(t, ok)
	elseIf, ok := ifStatement.Else.(*goast.IfStmt)
	require.True(t, ok)
	elseBlock, ok := elseIf.Else.(*goast.BlockStmt)
	require.True(t, ok)
	for _, body := range [][]goast.Stmt{ifStatement.Body.List, elseIf.Body.List, elseBlock.List} {
		assert.True(t, statementsAppendHoistedNode(body))
	}
}

func allKindsWhen(on bool) midend_dto.ComponentKinds {
	if on {
		return midend_dto.AllKinds
	}
	return midend_dto.NoKinds
}
