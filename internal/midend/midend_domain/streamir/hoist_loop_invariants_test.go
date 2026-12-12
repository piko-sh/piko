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
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_domain/streamir"
	"piko.sh/piko/internal/midend/midend_dto"
)

func makeRichTextNode(exprs ...ast_domain.Expression) *ast_domain.TemplateNode {
	parts := make([]ast_domain.TextPart, 0, len(exprs)*2)
	for index, expr := range exprs {
		if index > 0 {
			parts = append(parts, ast_domain.TextPart{IsLiteral: true, Literal: "-"})
		}
		parts = append(parts, ast_domain.TextPart{IsLiteral: false, Expression: expr})
	}
	node := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
	node.SetRichText(parts)
	return node
}

func memberExpr(baseName, fieldName, canonicalType string) *ast_domain.MemberExpression {
	return &ast_domain.MemberExpression{
		Base:     &ast_domain.Identifier{Name: baseName},
		Property: &ast_domain.Identifier{Name: fieldName},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: canonicalType},
		},
	}
}

func TestOptStreamLICM_HoistsInvariantExpressionsBehindNonEmptyGuard(t *testing.T) {
	t.Parallel()

	currency := memberExpr("pageData", "Currency", "string")
	count := memberExpr("pageData", "Count", "int64")
	itemName := memberExpr("item", "Name", "string")

	li := makeForNode(
		typedIdent("items", "[]Item"),
		"item",
		makeRichTextNode(currency, count, currency, itemName),
	)

	remarks := midend_dto.NewRemarkSink(true, 32)
	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{li}},
		Remarks:  remarks,
	})

	require.GreaterOrEqual(t, len(program.Ops), 6)
	assert.Equal(t, midend_dto.OpIfBegin, program.Ops[0].Kind)
	assert.Equal(t, midend_dto.StreamOpFlagIfNonEmpty, program.Ops[0].Flags)
	assert.Equal(t, midend_dto.OpIfEnd, program.Ops[len(program.Ops)-1].Kind)

	var lets []midend_dto.StreamOp
	var rawWrites, escapedWrites int
	for _, op := range program.Ops {
		switch op.Kind {
		case midend_dto.OpLet:
			lets = append(lets, op)
		case midend_dto.OpWriteExpr:
			if op.Format == midend_dto.ExprFormatRawBytes {
				rawWrites++
			}
			if op.Format == midend_dto.ExprFormatEscapedString {
				escapedWrites++
			}
		default:
		}
	}

	require.Len(t, lets, 2, "duplicate invariant currency should share one OpLet")
	assert.Equal(t, midend_dto.LetKindFormatEscaped, lets[0].LetKind)
	assert.Equal(t, midend_dto.LetKindFormatInt64, lets[1].LetKind)
	assert.Equal(t, 3, rawWrites, "both currency writes and count write must read hoisted raw bytes")
	assert.Equal(t, 1, escapedWrites, "loop-variant item.Name must stay formatted inside the loop")
	assert.Positive(t, remarks.Count())
}

func TestOptStreamLICM_HoistsInvariantPurePartialAndDownstreamRead(t *testing.T) {
	t.Parallel()

	pureBadge := &annotator_dto.VirtualComponent{
		HashedName: "badge_hash",
		RenderPurity: annotator_dto.RenderPurityFacts{
			ReturnsEmptyMeta: true,
			ReturnsNilError:  true,
			IsSideEffectFree: true,
		},
	}

	partialRead := &ast_domain.Identifier{
		Name: "badgeLabel",
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			BaseCodeGenVarName: new("badge_hashData_inv_1.Label"),
			ResolvedType:       &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "string"},
		},
	}
	badgeSpan := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{
		makeRichTextNode(partialRead, typedIdent("item", "string")),
	})
	badgeSpan.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		PartialInfo: &ast_domain.PartialInvocationInfo{
			InvocationKey:      "inv_1",
			PartialPackageName: "badge_hash",
		},
	}

	loopNode := makeForNode(typedIdent("items", "[]string"), "item", badgeSpan)
	inv := &annotator_dto.PartialInvocation{
		InvocationKey:     "inv_1",
		PartialHashedName: "badge_hash",
		PassedProps: map[string]ast_domain.PropValue{
			"title": {Expression: memberExpr("pageData", "SiteName", "string"), GoFieldName: "Title"},
		},
	}

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
		Components: map[string]*annotator_dto.VirtualComponent{
			"badge_hash": pureBadge,
		},
		Invocations: []*annotator_dto.PartialInvocation{inv},
		PartialPlacement: analysis.PartialPlacementSummary{
			LoopDependentKeys: map[string]bool{"inv_1": true},
		},
	})

	partialIdx := -1
	letIdx := -1
	forIdx := -1
	for index, op := range program.Ops {
		switch op.Kind {
		case midend_dto.OpPartialCall:
			partialIdx = index
		case midend_dto.OpLet:
			letIdx = index
		case midend_dto.OpForBegin:
			forIdx = index
		default:
		}
	}

	assert.Equal(t, midend_dto.OpIfBegin, program.Ops[0].Kind)
	assert.Greater(t, partialIdx, 0, "invariant pure partial must be hoisted inside the guard")
	assert.Less(t, partialIdx, forIdx, "hoisted partial must execute before OpForBegin")
	assert.Greater(t, letIdx, partialIdx, "downstream read of hoisted partial must hoist after the partial")
	assert.Less(t, letIdx, forIdx, "downstream read must execute before OpForBegin")
}

func TestOptStreamLICM_SafetyGuards(t *testing.T) {
	t.Parallel()

	t.Run("does not hoist expressions inside nested p-if", func(t *testing.T) {
		t.Parallel()

		condBody := makeIfNode(
			typedIdent("item", "bool"),
			makeRichTextNode(memberExpr("pageData", "NullableTitle", "string")),
		)
		loopNode := makeForNode(typedIdent("items", "[]bool"), "item", condBody)

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
		})

		assert.Equal(t, midend_dto.OpForBegin, program.Ops[0].Kind, "conditional expression must not hoist out of loop")
		assert.Equal(t, 0, countOpKind(program, midend_dto.OpLet))
	})

	t.Run("does not hoist from loop containing OpTreeHole", func(t *testing.T) {
		t.Parallel()

		loopNode := makeForNode(
			typedIdent("items", "[]string"),
			"item",
			makeRichTextNode(memberExpr("pageData", "Currency", "string")),
			ast_domain.NewElementNode("piko:captcha", nil, nil),
		)

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
		})

		assert.Equal(t, midend_dto.OpForBegin, program.Ops[0].Kind)
		assert.Equal(t, 0, countOpKind(program, midend_dto.OpLet))
	})

	t.Run("does not hoist when iterable is a function call", func(t *testing.T) {
		t.Parallel()

		loopNode := makeForNode(
			&ast_domain.CallExpression{Callee: &ast_domain.Identifier{Name: "getItems"}},
			"item",
			makeRichTextNode(memberExpr("pageData", "Currency", "string")),
		)

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
		})

		assert.Equal(t, midend_dto.OpForBegin, program.Ops[0].Kind)
		assert.Equal(t, 0, countOpKind(program, midend_dto.OpLet))
	})

	t.Run("caps hoisted temps at maxLICMHoistsPerLoop and sets int-range flag", func(t *testing.T) {
		t.Parallel()

		exprs := make([]ast_domain.Expression, 0, 20)
		for index := range 20 {
			exprs = append(exprs, typedIdent(fmt.Sprintf("inv%d", index), "string"))
		}
		loopNode := makeForNode(typedIdent("count", "int"), "i", makeRichTextNode(exprs...))

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
		})

		assert.Equal(t, midend_dto.OpIfBegin, program.Ops[0].Kind)
		assert.Equal(t, midend_dto.StreamOpFlagIfNonEmpty|midend_dto.StreamOpFlagIfIntRange, program.Ops[0].Flags)
		assert.Equal(t, 16, countOpKind(program, midend_dto.OpLet))
	})

	t.Run("innermost-first respects variable shadowing in nested loops", func(t *testing.T) {
		t.Parallel()

		innerLoop := makeForNode(
			typedIdent("subItems", "[]string"),
			"label",
			makeRichTextNode(typedIdent("label", "string")),
		)
		outerLoop := makeForNode(
			typedIdent("rows", "[]string"),
			"row",
			makeRichTextNode(typedIdent("label", "string")),
			innerLoop,
		)

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{outerLoop}},
		})

		assert.Equal(t, 1, countOpKind(program, midend_dto.OpLet))
		rawWrites := 0
		escapedWrites := 0
		for _, op := range program.Ops {
			if op.Kind == midend_dto.OpWriteExpr {
				if op.Format == midend_dto.ExprFormatRawBytes {
					rawWrites++
				}
				if op.Format == midend_dto.ExprFormatEscapedString {
					escapedWrites++
				}
			}
		}
		assert.Equal(t, 1, rawWrites)
		assert.Equal(t, 1, escapedWrites, "shadowed inner loop item var must not be replaced by outer hoisted temp")
	})

	t.Run("respects DisabledPasses", func(t *testing.T) {
		t.Parallel()

		loopNode := makeForNode(
			typedIdent("items", "[]string"),
			"item",
			makeRichTextNode(memberExpr("pageData", "Currency", "string")),
		)
		policy := midend_dto.DefaultPolicy()
		policy.DisabledPasses = midend_dto.NewDisabledPasses(midend_dto.PassHoistLoopInvariants)

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
			Policy:   policy,
		})

		assert.Equal(t, midend_dto.OpForBegin, program.Ops[0].Kind)
		assert.Equal(t, 0, countOpKind(program, midend_dto.OpLet))
	})

	t.Run("does not hoist across impure partial call or mutating call expression", func(t *testing.T) {
		t.Parallel()

		impureBadge := &annotator_dto.VirtualComponent{
			HashedName: "impure_badge",
			RenderPurity: annotator_dto.RenderPurityFacts{
				ReturnsEmptyMeta: true,
				ReturnsNilError:  false,
				IsSideEffectFree: false,
			},
		}
		badgeSpan := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{
			makeRichTextNode(memberExpr("pageData", "Currency", "string")),
		})
		badgeSpan.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
			PartialInfo: &ast_domain.PartialInvocationInfo{
				InvocationKey:      "impure_1",
				PartialPackageName: "impure_badge",
			},
		}
		impureLoop := makeForNode(typedIdent("items", "[]string"), "item", badgeSpan)
		inv := &annotator_dto.PartialInvocation{
			InvocationKey:     "impure_1",
			PartialHashedName: "impure_badge",
		}

		impureProgram := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{impureLoop}},
			Components: map[string]*annotator_dto.VirtualComponent{
				"impure_badge": impureBadge,
			},
			Invocations: []*annotator_dto.PartialInvocation{inv},
			PartialPlacement: analysis.PartialPlacementSummary{
				LoopDependentKeys: map[string]bool{"impure_1": true},
			},
		})
		assert.Equal(t, midend_dto.OpForBegin, impureProgram.Ops[0].Kind)
		assert.Equal(t, 0, countOpKind(impureProgram, midend_dto.OpLet))

		callExpr := &ast_domain.CallExpression{
			Callee: &ast_domain.Identifier{Name: "mutateState"},
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "string"},
			},
		}
		callLoop := makeForNode(
			typedIdent("items", "[]string"),
			"item",
			makeRichTextNode(memberExpr("pageData", "Currency", "string"), callExpr),
		)
		callProgram := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{callLoop}},
		})
		assert.Equal(t, midend_dto.OpForBegin, callProgram.Ops[0].Kind)
		assert.Equal(t, 0, countOpKind(callProgram, midend_dto.OpLet))
	})

	t.Run("does not hoist non-len iterables such as untyped channels iter.Seq or named int", func(t *testing.T) {
		t.Parallel()

		testCases := []struct {
			iterable ast_domain.Expression
			name     string
		}{
			{
				name:     "nil annotation identifier",
				iterable: &ast_domain.Identifier{Name: "untypedItems"},
			},
			{
				name:     "channel iterable",
				iterable: typedIdent("events", "chan Event"),
			},
			{
				name:     "receive-only channel iterable",
				iterable: typedIdent("stream", "<-chan string"),
			},
			{
				name:     "iter.Seq iterable",
				iterable: typedIdent("seq", "iter.Seq[Item]"),
			},
			{
				name: "named integer without IsIntRange",
				iterable: &ast_domain.Identifier{
					Name: "count",
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{
						ResolvedType: &ast_domain.ResolvedTypeInfo{
							CanonicalTypeString:  "pkg.MyCount",
							UnderlyingTypeString: "int",
						},
					},
				},
			},
		}

		for _, testCase := range testCases {
			t.Run(testCase.name, func(t *testing.T) {
				t.Parallel()
				loopNode := makeForNode(testCase.iterable, "item", makeRichTextNode(
					memberExpr("pageData", "Currency", "string"),
				))
				program := mustLowerVerified(t, streamir.LowerInput{
					Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
				})
				assert.Equal(t, midend_dto.OpForBegin, program.Ops[0].Kind,
					"must not emit len() guard for %s", testCase.name)
				assert.Equal(t, 0, countOpKind(program, midend_dto.OpLet))
			})
		}

		hoistableCases := []struct {
			iterable   ast_domain.Expression
			name       string
			isIntRange bool
		}{
			{name: "fixed array", iterable: typedIdent("arr", "[4]Item"), isIntRange: false},
			{name: "map", iterable: typedIdent("lookup", "map[string]Item"), isIntRange: false},
			{name: "string", iterable: typedIdent("text", "string"), isIntRange: false},
			{name: "int range", iterable: typedIdent("limit", "int"), isIntRange: true},
			{name: "int literal range", iterable: &ast_domain.IntegerLiteral{Value: 5}, isIntRange: true},
		}
		for _, testCase := range hoistableCases {
			t.Run("hoists "+testCase.name, func(t *testing.T) {
				t.Parallel()
				loopNode := makeForNode(testCase.iterable, "item", makeRichTextNode(
					memberExpr("pageData", "Currency", "string"),
				))
				program := mustLowerVerified(t, streamir.LowerInput{
					Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
				})
				assert.Equal(t, midend_dto.OpIfBegin, program.Ops[0].Kind)
				assert.Equal(t, testCase.isIntRange, program.Ops[0].Flags&midend_dto.StreamOpFlagIfIntRange != 0)
				assert.Equal(t, 1, countOpKind(program, midend_dto.OpLet))
			})
		}
	})
}
