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
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_domain/streamir"
	"piko.sh/piko/internal/midend/midend_dto"
)

func multiIconSVGCatalogue() *midend_dto.SVGCatalogueSnapshot {
	return &midend_dto.SVGCatalogueSnapshot{
		Assets: map[string]midend_dto.SVGAssetEntry{
			"@/lib/icons/a.svg": {
				AssetID:      "app/lib/icons/a.svg",
				EscapedID:    "app/lib/icons/a.svg",
				OpenTagAttrs: `viewBox="0 0 24 24"`,
				SymbolMarkup: `<symbol id="app/lib/icons/a.svg"><path d="M1 1"/></symbol>`,
				Valid:        true,
			},
			"@/lib/icons/b.svg": {
				AssetID:      "app/lib/icons/b.svg",
				EscapedID:    "app/lib/icons/b.svg",
				OpenTagAttrs: `viewBox="0 0 24 24"`,
				SymbolMarkup: `<symbol id="app/lib/icons/b.svg"><path d="M2 2"/></symbol>`,
				Valid:        true,
			},
			"@/lib/icons/c.svg": {
				AssetID:      "app/lib/icons/c.svg",
				EscapedID:    "app/lib/icons/c.svg",
				OpenTagAttrs: `viewBox="0 0 24 24"`,
				SymbolMarkup: `<symbol id="app/lib/icons/c.svg"><path d="M3 3"/></symbol>`,
				Valid:        true,
			},
		},
	}
}

func makeStaticSVGNode(src string) *ast_domain.TemplateNode {
	return ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
		{Name: "src", Value: src},
	}, nil)
}

func makeForNode(iterable ast_domain.Expression, itemVar string, children ...*ast_domain.TemplateNode) *ast_domain.TemplateNode {
	li := ast_domain.NewElementNode("li", nil, children)
	li.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			ItemVariable: &ast_domain.Identifier{Name: itemVar},
			Collection:   iterable,
		},
	})
	return li
}

func makeIfNode(cond ast_domain.Expression, children ...*ast_domain.TemplateNode) *ast_domain.TemplateNode {
	div := ast_domain.NewElementNode("div", nil, children)
	div.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: cond,
	})
	return div
}

func makeElseNode(children ...*ast_domain.TemplateNode) *ast_domain.TemplateNode {
	div := ast_domain.NewElementNode("div", nil, children)
	div.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{
		Type: ast_domain.DirectiveElse,
	})
	return div
}

func collectSVGRegOps(program *midend_dto.StreamProgram) []midend_dto.StreamOp {
	var regs []midend_dto.StreamOp
	for _, op := range program.Ops {
		if op.Kind == midend_dto.OpRegisterSVGSymbols {
			regs = append(regs, op)
		}
	}
	return regs
}

func TestCoalesce_PreservesSVGRegisterMatchIndexWhenOptDisabled(t *testing.T) {
	t.Parallel()

	policy := midend_dto.DefaultPolicy()
	policy.DisabledPasses = midend_dto.NewDisabledPasses(midend_dto.PassOptimiseSVGRegistration)

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				makeStaticSVGNode("@/lib/icons/a.svg"),
				makeIfNode(typedIdent("show", "bool"), makeStaticSVGNode("@/lib/icons/b.svg")),
			},
		},
		SVGCatalogue: multiIconSVGCatalogue(),
		Policy:       policy,
	})

	require.Len(t, program.StaticSVGSymbols, 2)
	regs := collectSVGRegOps(program)
	require.Len(t, regs, 2)
	assert.Equal(t, uint32(0), regs[0].MetaIndex)
	assert.Equal(t, uint32(1), regs[0].MatchIndex, "leading entry registration must cover only [0:1]")
	assert.Equal(t, uint32(1), regs[1].MetaIndex)
	assert.Equal(t, uint32(2), regs[1].MatchIndex, "branch registration must cover only [1:2]")
}

func TestOptSVGRegistration_HoistsLoopRegistrationsAndMergesContiguousRanges(t *testing.T) {
	t.Parallel()

	remarks := midend_dto.NewRemarkSink(true, 32)
	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				makeStaticSVGNode("@/lib/icons/a.svg"),
				makeForNode(
					typedIdent("items", "[]string"),
					"item",
					makeStaticSVGNode("@/lib/icons/b.svg"),
					makeStaticSVGNode("@/lib/icons/c.svg"),
					makeStaticSVGNode("@/lib/icons/b.svg"),
				),
			},
		},
		SVGCatalogue: multiIconSVGCatalogue(),
		Remarks:      remarks,
	})

	require.Len(t, program.StaticSVGSymbols, 3)

	require.Len(t, program.Ops, 8)
	assert.Equal(t, midend_dto.OpRegisterSVGSymbols, program.Ops[0].Kind)
	assert.Equal(t, uint32(0), program.Ops[0].MetaIndex)
	assert.Equal(t, uint32(1), program.Ops[0].MatchIndex)

	assert.Equal(t, midend_dto.OpIfBegin, program.Ops[2].Kind)
	assert.Equal(t, midend_dto.StreamOpFlagIfNonEmpty, program.Ops[2].Flags)

	assert.Equal(t, midend_dto.OpRegisterSVGSymbols, program.Ops[3].Kind)
	assert.Equal(t, uint32(1), program.Ops[3].MetaIndex)
	assert.Equal(t, uint32(3), program.Ops[3].MatchIndex)

	assert.Equal(t, midend_dto.OpIfEnd, program.Ops[4].Kind)
	assert.Equal(t, midend_dto.OpForBegin, program.Ops[5].Kind)
	assert.Equal(t, midend_dto.OpLiteral, program.Ops[6].Kind, "removing in-loop registrations lets body literals coalesce")
	assert.Equal(t, midend_dto.OpForEnd, program.Ops[7].Kind)
}

func TestOptSVGRegistration_IfElseJoinIntersectionDeduplicatesPostJoin(t *testing.T) {
	t.Parallel()

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				makeIfNode(typedIdent("cond", "bool"),
					makeStaticSVGNode("@/lib/icons/a.svg"),
					makeStaticSVGNode("@/lib/icons/b.svg"),
				),
				makeElseNode(
					makeStaticSVGNode("@/lib/icons/a.svg"),
				),
				makeStaticSVGNode("@/lib/icons/a.svg"),
				makeStaticSVGNode("@/lib/icons/b.svg"),
			},
		},
		SVGCatalogue: multiIconSVGCatalogue(),
	})

	require.Len(t, program.StaticSVGSymbols, 2)

	ifEndIndex := -1
	for index, op := range program.Ops {
		if op.Kind == midend_dto.OpIfEnd {
			ifEndIndex = index
			break
		}
	}
	require.Greater(t, ifEndIndex, 0)

	var postJoinRegs []midend_dto.StreamOp
	for _, op := range program.Ops[ifEndIndex+1:] {
		if op.Kind == midend_dto.OpRegisterSVGSymbols {
			postJoinRegs = append(postJoinRegs, op)
		}
	}
	require.Len(t, postJoinRegs, 1, "only b.svg should remain unregistered after the if/else join")
	assert.Equal(t, uint32(1), postJoinRegs[0].MetaIndex)
	assert.Equal(t, uint32(2), postJoinRegs[0].MatchIndex)
}

func TestOptSVGRegistration_RespectsConditionalOrderBarrierInsideLoop(t *testing.T) {
	t.Parallel()

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				makeForNode(
					typedIdent("items", "[]string"),
					"item",
					makeIfNode(typedIdent("cond", "bool"), makeStaticSVGNode("@/lib/icons/a.svg")),
					makeStaticSVGNode("@/lib/icons/b.svg"),
					makeStaticSVGNode("@/lib/icons/b.svg"),
				),
			},
		},
		SVGCatalogue: multiIconSVGCatalogue(),
	})

	require.Len(t, program.StaticSVGSymbols, 2)
	assert.Equal(t, midend_dto.OpForBegin, program.Ops[0].Kind, "must not hoist past an earlier conditional SVG")

	regs := collectSVGRegOps(program)
	require.Len(t, regs, 2, "one for conditional a.svg and one deduplicated for b.svg")
}

func TestOptSVGRegistration_DoesNotHoistImpureCallIterable(t *testing.T) {
	t.Parallel()

	callIterable := &ast_domain.CallExpression{
		Callee: &ast_domain.Identifier{Name: "getItems"},
	}
	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				makeForNode(callIterable, "item", makeStaticSVGNode("@/lib/icons/a.svg")),
			},
		},
		SVGCatalogue: multiIconSVGCatalogue(),
	})

	assert.Equal(t, midend_dto.OpForBegin, program.Ops[0].Kind, "call iterable must not be double-evaluated by a pre-loop guard")
}

func TestOptSVGRegistration_SetsIntRangeFlagForIntegerLoop(t *testing.T) {
	t.Parallel()

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				makeForNode(typedIdent("count", "int"), "i", makeStaticSVGNode("@/lib/icons/a.svg")),
			},
		},
		SVGCatalogue: multiIconSVGCatalogue(),
	})

	require.NotEmpty(t, program.Ops)
	assert.Equal(t, midend_dto.OpIfBegin, program.Ops[0].Kind)
	assert.Equal(t, midend_dto.StreamOpFlagIfNonEmpty|midend_dto.StreamOpFlagIfIntRange, program.Ops[0].Flags)
}

func TestOptSVGRegistration_MergesStraightLineContiguousRegistrations(t *testing.T) {
	t.Parallel()

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				makeIfNode(typedIdent("flag", "bool"), ast_domain.NewElementNode("span", nil, nil)),
				makeStaticSVGNode("@/lib/icons/a.svg"),
				ast_domain.NewTextNode("middle"),
				makeStaticSVGNode("@/lib/icons/b.svg"),
			},
		},
		SVGCatalogue: multiIconSVGCatalogue(),
	})

	require.Len(t, program.StaticSVGSymbols, 2)
	regs := collectSVGRegOps(program)
	require.Len(t, regs, 1, "contiguous straight-line registrations must merge into one")
	assert.Equal(t, uint32(0), regs[0].MetaIndex)
	assert.Equal(t, uint32(0), regs[0].MatchIndex, "full-table [0:2] collapses to MatchIndex 0")
}

func TestOptSVGRegistration_DoesNotHoistUnsafeMemberIterables(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		iterable ast_domain.Expression
		name     string
	}{
		{
			name: "optional chaining member iterable",
			iterable: &ast_domain.MemberExpression{
				Base:     &ast_domain.Identifier{Name: "user"},
				Property: &ast_domain.Identifier{Name: "items"},
				Optional: true,
			},
		},
		{
			name: "computed member iterable",
			iterable: &ast_domain.MemberExpression{
				Base:     &ast_domain.Identifier{Name: "groups"},
				Property: &ast_domain.Identifier{Name: "idx"},
				Computed: true,
			},
		},
		{
			name: "map access member iterable",
			iterable: &ast_domain.MemberExpression{
				Base:     &ast_domain.Identifier{Name: "groups"},
				Property: &ast_domain.Identifier{Name: "items"},
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					IsMapAccess: true,
				},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			program := mustLowerVerified(t, streamir.LowerInput{
				Template: &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						makeForNode(testCase.iterable, "item", makeStaticSVGNode("@/lib/icons/a.svg")),
					},
				},
				SVGCatalogue: multiIconSVGCatalogue(),
			})

			assert.Equal(t, midend_dto.OpForBegin, program.Ops[0].Kind, "unsafe iterable must not be hoisted into pre-loop guard")
		})
	}
}

func TestOptSVGRegistration_DoesNotHoistPastImpurePartialCallOrUnprovenIterable(t *testing.T) {
	t.Parallel()

	t.Run("impure partial call in loop body blocks subsequent SVG hoisting", func(t *testing.T) {
		t.Parallel()

		impureComp := &annotator_dto.VirtualComponent{
			HashedName: "impure_partial",
			RenderPurity: annotator_dto.RenderPurityFacts{
				ReturnsEmptyMeta: true,
				ReturnsNilError:  false,
				IsSideEffectFree: false,
			},
		}
		partialNode := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{
			makeStaticSVGNode("@/lib/icons/a.svg"),
		})
		partialNode.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
			PartialInfo: &ast_domain.PartialInvocationInfo{
				InvocationKey:      "impure_svg_1",
				PartialPackageName: impureComp.HashedName,
			},
		}
		loopNode := makeForNode(typedIdent("items", "[]string"), "item", partialNode)
		inv := &annotator_dto.PartialInvocation{
			InvocationKey:     "impure_svg_1",
			PartialHashedName: impureComp.HashedName,
		}

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
			Components: map[string]*annotator_dto.VirtualComponent{
				impureComp.HashedName: impureComp,
			},
			Invocations: []*annotator_dto.PartialInvocation{inv},
			PartialPlacement: analysis.PartialPlacementSummary{
				LoopDependentKeys: map[string]bool{"impure_svg_1": true},
			},
			SVGCatalogue: multiIconSVGCatalogue(),
		})

		assert.Equal(t, midend_dto.OpForBegin, program.Ops[0].Kind,
			"SVG registration after an impure/fallible OpPartialCall must not hoist before the loop")
	})

	t.Run("impure partial call inside nested p-if blocks later SVG hoisting", func(t *testing.T) {
		t.Parallel()

		impureComp := &annotator_dto.VirtualComponent{
			HashedName: "impure_nested",
			RenderPurity: annotator_dto.RenderPurityFacts{
				ReturnsEmptyMeta: false,
				ReturnsNilError:  false,
				IsSideEffectFree: false,
			},
		}
		partialNode := ast_domain.NewElementNode("span", nil, nil)
		partialNode.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
			PartialInfo: &ast_domain.PartialInvocationInfo{
				InvocationKey:      "impure_nested_1",
				PartialPackageName: impureComp.HashedName,
			},
		}
		nestedIf := makeIfNode(typedIdent("show", "bool"), partialNode)
		loopNode := makeForNode(
			typedIdent("items", "[]string"),
			"item",
			nestedIf,
			makeStaticSVGNode("@/lib/icons/a.svg"),
		)
		inv := &annotator_dto.PartialInvocation{
			InvocationKey:     "impure_nested_1",
			PartialHashedName: impureComp.HashedName,
		}

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
			Components: map[string]*annotator_dto.VirtualComponent{
				impureComp.HashedName: impureComp,
			},
			Invocations:  []*annotator_dto.PartialInvocation{inv},
			SVGCatalogue: multiIconSVGCatalogue(),
		})

		assert.Equal(t, midend_dto.OpForBegin, program.Ops[0].Kind,
			"impure OpPartialCall inside nested p-if must prevent hoisting later loop SVGs")
	})

	t.Run("channel and iter.Seq iterables do not hoist SVG registrations", func(t *testing.T) {
		t.Parallel()

		for _, iterable := range []ast_domain.Expression{
			&ast_domain.Identifier{Name: "untyped"},
			typedIdent("ch", "chan int"),
			typedIdent("seq", "iter.Seq[int]"),
		} {
			program := mustLowerVerified(t, streamir.LowerInput{
				Template: &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						makeForNode(iterable, "item", makeStaticSVGNode("@/lib/icons/a.svg")),
					},
				},
				SVGCatalogue: multiIconSVGCatalogue(),
			})
			assert.Equal(t, midend_dto.OpForBegin, program.Ops[0].Kind)
		}
	})
}
