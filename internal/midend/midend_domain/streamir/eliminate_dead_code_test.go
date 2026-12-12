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

package streamir_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/streamir"
	"piko.sh/piko/internal/midend/midend_dto"
)

func makeElseIfNode(cond ast_domain.Expression, chainID uint32, children ...*ast_domain.TemplateNode) *ast_domain.TemplateNode {
	div := ast_domain.NewElementNode("div", nil, children)
	div.SetDirective(ast_domain.DirectiveElseIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveElseIf,
		Expression: cond,
		ChainID:    chainID,
	})
	return div
}

func makeChainedIfNode(cond ast_domain.Expression, chainID uint32, children ...*ast_domain.TemplateNode) *ast_domain.TemplateNode {
	div := ast_domain.NewElementNode("div", nil, children)
	div.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: cond,
		ChainID:    chainID,
	})
	return div
}

func makeChainedElseNode(chainID uint32, children ...*ast_domain.TemplateNode) *ast_domain.TemplateNode {
	div := ast_domain.NewElementNode("div", nil, children)
	div.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{
		Type:    ast_domain.DirectiveElse,
		ChainID: chainID,
	})
	return div
}

func countOpKind(program *midend_dto.StreamProgram, kind midend_dto.StreamOpKind) int {
	total := 0
	for _, op := range program.Ops {
		if op.Kind == kind {
			total++
		}
	}
	return total
}

func TestOptStreamDCE_ConstantBranchFolding(t *testing.T) {
	t.Parallel()

	t.Run("static true unwraps body and drops tail branches", func(t *testing.T) {
		t.Parallel()

		remarks := midend_dto.NewRemarkSink(true, 32)
		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					makeChainedIfNode(&ast_domain.BooleanLiteral{Value: true}, 1, ast_domain.NewTextNode("kept")),
					makeElseIfNode(typedIdent("cond", "bool"), 1, ast_domain.NewTextNode("dropped-elseif")),
					makeChainedElseNode(1, ast_domain.NewTextNode("dropped-else")),
				},
			},
			Remarks: remarks,
		})

		assert.Equal(t, 0, countOpKind(program, midend_dto.OpIfBegin))
		require.Len(t, program.Ops, 1)
		assert.Equal(t, "<div>kept</div>", program.LiteralText(program.Ops[0]))
		assert.Positive(t, remarks.Count())
	})

	t.Run("static false promotes else-if to if-begin", func(t *testing.T) {
		t.Parallel()

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					makeChainedIfNode(&ast_domain.BooleanLiteral{Value: false}, 2, ast_domain.NewTextNode("dead")),
					makeElseIfNode(typedIdent("flag", "bool"), 2, ast_domain.NewTextNode("live")),
					makeChainedElseNode(2, ast_domain.NewTextNode("fallback")),
				},
			},
		})

		assert.Equal(t, 1, countOpKind(program, midend_dto.OpIfBegin))
		assert.Equal(t, 0, countOpKind(program, midend_dto.OpElseIf))
		assert.Equal(t, 1, countOpKind(program, midend_dto.OpElse))
		assert.NotContains(t, program.StaticText, "dead")
		assert.Contains(t, program.StaticText, "live")
		assert.Contains(t, program.StaticText, "fallback")
	})

	t.Run("static false with else unwraps else body", func(t *testing.T) {
		t.Parallel()

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					makeChainedIfNode(&ast_domain.StringLiteral{Value: "false"}, 3, ast_domain.NewTextNode("dead-str-false")),
					makeElseIfNode(&ast_domain.StringLiteral{Value: "0"}, 3, ast_domain.NewTextNode("dead-str-zero")),
					makeElseIfNode(&ast_domain.IntegerLiteral{Value: 0}, 3, ast_domain.NewTextNode("dead-int-zero")),
					makeChainedElseNode(3, ast_domain.NewTextNode("winner")),
				},
			},
		})

		assert.Equal(t, 0, countOpKind(program, midend_dto.OpIfBegin))
		require.Len(t, program.Ops, 1)
		assert.Equal(t, "<div>winner</div>", program.LiteralText(program.Ops[0]))
	})

	t.Run("dynamic if followed by static true else-if becomes else", func(t *testing.T) {
		t.Parallel()

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					makeChainedIfNode(typedIdent("flag", "bool"), 4, ast_domain.NewTextNode("first")),
					makeElseIfNode(&ast_domain.BinaryExpression{
						Operator: ast_domain.OpEq,
						Left:     &ast_domain.IntegerLiteral{Value: 2},
						Right:    &ast_domain.IntegerLiteral{Value: 2},
					}, 4, ast_domain.NewTextNode("second")),
					makeChainedElseNode(4, ast_domain.NewTextNode("unreachable")),
				},
			},
		})

		assert.Equal(t, 1, countOpKind(program, midend_dto.OpIfBegin))
		assert.Equal(t, 0, countOpKind(program, midend_dto.OpElseIf))
		assert.Equal(t, 1, countOpKind(program, midend_dto.OpElse))
		assert.NotContains(t, program.StaticText, "unreachable")
		assert.Contains(t, program.StaticText, "second")
	})

	t.Run("constant unary and logical binary expressions fold accurately", func(t *testing.T) {
		t.Parallel()

		condTrue := &ast_domain.BinaryExpression{
			Operator: ast_domain.OpAnd,
			Left: &ast_domain.UnaryExpression{
				Operator: ast_domain.OpNot,
				Right:    &ast_domain.BooleanLiteral{Value: false},
			},
			Right: &ast_domain.BinaryExpression{
				Operator: ast_domain.OpOr,
				Left:     &ast_domain.StringLiteral{Value: ""},
				Right:    &ast_domain.StringLiteral{Value: "ok"},
			},
		}
		condFalse := &ast_domain.BinaryExpression{
			Operator: ast_domain.OpNe,
			Left:     &ast_domain.StringLiteral{Value: "same"},
			Right:    &ast_domain.StringLiteral{Value: "same"},
		}

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					makeIfNode(condTrue, ast_domain.NewTextNode("kept-expr")),
					makeIfNode(condFalse, ast_domain.NewTextNode("dropped-expr")),
				},
			},
		})

		assert.Equal(t, 0, countOpKind(program, midend_dto.OpIfBegin))
		require.Len(t, program.Ops, 1)
		assert.Equal(t, "<div>kept-expr</div>", program.LiteralText(program.Ops[0]))
	})

	t.Run("dead branch SVG is eliminated along with unused SVG symbol table", func(t *testing.T) {
		t.Parallel()

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					makeIfNode(&ast_domain.BooleanLiteral{Value: false}, makeStaticSVGNode("@/lib/icons/a.svg")),
					ast_domain.NewTextNode("alive"),
				},
			},
			SVGCatalogue: multiIconSVGCatalogue(),
		})

		assert.Equal(t, 0, countOpKind(program, midend_dto.OpRegisterSVGSymbols))
		assert.Empty(t, program.StaticSVGSymbols)
		assert.False(t, program.HasCapability(midend_dto.CapUsesSVGSprite))
	})
}

func TestOptStreamDCE_DeadPartialElimination(t *testing.T) {
	t.Parallel()

	pureComponent := &annotator_dto.VirtualComponent{
		HashedName: "badge_hash",
		RenderPurity: annotator_dto.RenderPurityFacts{
			ReturnsEmptyMeta: true,
			ReturnsNilError:  true,
			IsSideEffectFree: true,
		},
	}
	impureComponent := &annotator_dto.VirtualComponent{
		HashedName: "impure_hash",
		RenderPurity: annotator_dto.RenderPurityFacts{
			ReturnsEmptyMeta: false,
			ReturnsNilError:  false,
			IsSideEffectFree: false,
		},
	}

	t.Run("drops unread pure partial and keeps live or impure partials", func(t *testing.T) {
		t.Parallel()

		deadEl := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("static")})
		deadEl.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
			PartialInfo: &ast_domain.PartialInvocationInfo{
				InvocationKey:      "dead_1",
				PartialPackageName: "badge_hash",
			},
		}
		deadEl.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
			Type:       ast_domain.DirectiveIf,
			Expression: typedIdent("showA", "bool"),
		})

		liveText := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
		liveText.SetRichText([]ast_domain.TextPart{{
			IsLiteral: false,
			Expression: &ast_domain.Identifier{
				Name: "label",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: new("badge_hashData_live_2.Label"),
					ResolvedType:       &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "string"},
				},
			},
		}})
		liveEl := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{liveText})
		liveEl.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
			PartialInfo: &ast_domain.PartialInvocationInfo{
				InvocationKey:      "live_2",
				PartialPackageName: "badge_hash",
			},
		}
		liveEl.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
			Type:       ast_domain.DirectiveIf,
			Expression: typedIdent("showB", "bool"),
		})

		impureEl := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("side-effect")})
		impureEl.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
			PartialInfo: &ast_domain.PartialInvocationInfo{
				InvocationKey:      "impure_3",
				PartialPackageName: "impure_hash",
			},
		}
		impureEl.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
			Type:       ast_domain.DirectiveIf,
			Expression: typedIdent("showC", "bool"),
		})

		remarks := midend_dto.NewRemarkSink(true, 32)
		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{deadEl, liveEl, impureEl}},
			Components: map[string]*annotator_dto.VirtualComponent{
				"badge_hash":  pureComponent,
				"impure_hash": impureComponent,
			},
			Invocations: []*annotator_dto.PartialInvocation{
				{InvocationKey: "dead_1", PartialHashedName: "badge_hash"},
				{InvocationKey: "live_2", PartialHashedName: "badge_hash"},
				{InvocationKey: "impure_3", PartialHashedName: "impure_hash"},
			},
			Remarks: remarks,
		})

		var survivingKeys []string
		for _, op := range program.Ops {
			if op.Kind == midend_dto.OpPartialCall {
				survivingKeys = append(survivingKeys, program.PartialCalls[op.MetaIndex].InvocationKey)
			}
		}
		assert.Equal(t, []string{"live_2", "impure_3"}, survivingKeys)
		assert.Positive(t, remarks.Count())
	})

	t.Run("preserves pure partial referenced inside an OpTreeHole", func(t *testing.T) {
		t.Parallel()

		hole := ast_domain.NewElementNode("piko:captcha", nil, nil)
		hole.SetDynamicAttributes([]ast_domain.DynamicAttribute{{
			Name: "data-val",
			Expression: &ast_domain.Identifier{
				Name: "label",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: new("badge_hashData_hole_1.Label"),
				},
			},
		}})
		wrapper := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{hole})
		wrapper.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
			PartialInfo: &ast_domain.PartialInvocationInfo{
				InvocationKey:      "hole_1",
				PartialPackageName: "badge_hash",
			},
		}
		wrapper.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
			Type:       ast_domain.DirectiveIf,
			Expression: typedIdent("show", "bool"),
		})

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{wrapper}},
			Components: map[string]*annotator_dto.VirtualComponent{
				"badge_hash": pureComponent,
			},
			Invocations: []*annotator_dto.PartialInvocation{
				{InvocationKey: "hole_1", PartialHashedName: "badge_hash"},
			},
		})

		assert.Equal(t, 1, countOpKind(program, midend_dto.OpPartialCall))
	})

	t.Run("preserves blank OpLet from p-model and respects DisabledPasses", func(t *testing.T) {
		t.Parallel()

		inputEl := ast_domain.NewElementNode("input", nil, nil)
		inputEl.SetDirective(ast_domain.DirectiveModel, &ast_domain.Directive{
			Type:       ast_domain.DirectiveModel,
			Expression: typedIdent("formVal", "string"),
		})
		constIf := makeIfNode(&ast_domain.BooleanLiteral{Value: false}, ast_domain.NewTextNode("folded"))

		enabled := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{inputEl, constIf}},
		})
		assert.Equal(t, 1, countOpKind(enabled, midend_dto.OpLet), "blank p-model OpLet must be preserved")
		assert.Equal(t, 0, countOpKind(enabled, midend_dto.OpIfBegin))

		policy := midend_dto.DefaultPolicy()
		policy.DisabledPasses = midend_dto.NewDisabledPasses(midend_dto.PassEliminateDeadStreamCode)
		disabled := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{inputEl, constIf}},
			Policy:   policy,
		})
		assert.Equal(t, 1, countOpKind(disabled, midend_dto.OpIfBegin), "disabling PassEliminateDeadStreamCode must skip folding")
	})
}
