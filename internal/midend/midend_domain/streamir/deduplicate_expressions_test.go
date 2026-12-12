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

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/streamir"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestOptStreamCSE_DeduplicatesRepeatedLoopKeysAndExpressions(t *testing.T) {
	t.Parallel()

	itemID := memberExpr("item", "ID", "int64")
	itemSlug := memberExpr("item", "Slug", "string")

	child1 := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{
		makeRichTextNode(itemID),
	})
	child1.Key = &ast_domain.TemplateLiteral{
		Parts: []ast_domain.TemplateLiteralPart{
			{IsLiteral: true, Literal: "row-"},
			{IsLiteral: false, Expression: itemID.Clone()},
			{IsLiteral: true, Literal: "-"},
			{IsLiteral: false, Expression: itemSlug.Clone()},
		},
	}

	child2 := ast_domain.NewElementNode("a", nil, []*ast_domain.TemplateNode{
		makeRichTextNode(itemID.Clone()),
	})
	child2.Key = &ast_domain.TemplateLiteral{
		Parts: []ast_domain.TemplateLiteralPart{
			{IsLiteral: true, Literal: "link-"},
			{IsLiteral: false, Expression: itemID.Clone()},
			{IsLiteral: true, Literal: "-"},
			{IsLiteral: false, Expression: itemSlug.Clone()},
		},
	}

	loopNode := makeForNode(typedIdent("items", "[]Item"), "item", child1, child2)

	remarks := midend_dto.NewRemarkSink(true, 32)
	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
		Remarks:  remarks,
	})

	var lets []midend_dto.StreamOp
	rawWrites := 0
	for _, op := range program.Ops {
		if op.Kind == midend_dto.OpLet {
			lets = append(lets, op)
		}
		if op.Kind == midend_dto.OpWriteExpr && op.Format == midend_dto.ExprFormatRawBytes {
			rawWrites++
		}
	}

	require.Len(t, lets, 2)
	assert.Equal(t, midend_dto.LetKindFormatInt64, lets[0].LetKind)
	assert.Equal(t, midend_dto.LetKindFormatFNVString, lets[1].LetKind)
	assert.Equal(t, 6, rawWrites)
	assert.Positive(t, remarks.Count())
}

func TestOptStreamCSE_DominanceShadowingAndPurityGuards(t *testing.T) {
	t.Parallel()

	t.Run("does not hoist first occurrence from inside p-if", func(t *testing.T) {
		t.Parallel()

		cond1 := makeIfNode(typedIdent("a", "bool"), makeRichTextNode(memberExpr("item", "ID", "int64")))
		cond2 := makeIfNode(typedIdent("b", "bool"), makeRichTextNode(memberExpr("item", "ID", "int64")))
		loopNode := makeForNode(typedIdent("items", "[]Item"), "item", cond1, cond2)

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
		})

		assert.Equal(t, 0, countOpKind(program, midend_dto.OpLet), "occurrences only inside branches must not introduce an unconditional OpLet")
	})

	t.Run("replaces dominated use inside nested p-if when first use is depth zero", func(t *testing.T) {
		t.Parallel()

		first := makeRichTextNode(memberExpr("item", "ID", "int64"))
		conditionalSecond := makeIfNode(typedIdent("showDetails", "bool"), makeRichTextNode(memberExpr("item", "ID", "int64")))
		loopNode := makeForNode(typedIdent("items", "[]Item"), "item", first, conditionalSecond)

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
		})

		assert.Equal(t, 1, countOpKind(program, midend_dto.OpLet))
		rawWrites := 0
		for _, op := range program.Ops {
			if op.Kind == midend_dto.OpWriteExpr && op.Format == midend_dto.ExprFormatRawBytes {
				rawWrites++
			}
		}
		assert.Equal(t, 2, rawWrites)
	})

	t.Run("does not deduplicate impure call or division expressions", func(t *testing.T) {
		t.Parallel()

		callExpr := &ast_domain.CallExpression{
			Callee: &ast_domain.Identifier{Name: "nextID"},
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "int64"},
			},
		}
		divExpr := &ast_domain.BinaryExpression{
			Operator: ast_domain.OpDiv,
			Left:     memberExpr("item", "Total", "int64"),
			Right:    memberExpr("item", "Count", "int64"),
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "int64"},
			},
		}
		loopNode := makeForNode(
			typedIdent("items", "[]Item"),
			"item",
			makeRichTextNode(callExpr, callExpr.Clone(), divExpr, divExpr.Clone()),
		)

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
		})

		assert.Equal(t, 0, countOpKind(program, midend_dto.OpLet))
	})

	t.Run("distinguishes identical template names with different BaseCodeGenVarName", func(t *testing.T) {
		t.Parallel()

		idA := &ast_domain.Identifier{
			Name: "label",
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				BaseCodeGenVarName: new("item.Alpha"),
				ResolvedType:       &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "string"},
			},
		}
		idB := &ast_domain.Identifier{
			Name: "label",
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				BaseCodeGenVarName: new("item.Beta"),
				ResolvedType:       &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "string"},
			},
		}
		loopNode := makeForNode(typedIdent("items", "[]Item"), "item", makeRichTextNode(idA, idB))

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
		})

		assert.Equal(t, 0, countOpKind(program, midend_dto.OpLet), "distinct BaseCodeGenVarName identifiers must never alias")
	})

	t.Run("respects maxCSETempsPerLoop cap and DisabledPasses", func(t *testing.T) {
		t.Parallel()

		exprs := make([]ast_domain.Expression, 0, 40)
		for index := range 20 {
			field := fmt.Sprintf("F%d", index)
			exprs = append(exprs, memberExpr("item", field, "int64"), memberExpr("item", field, "int64"))
		}
		loopNode := makeForNode(typedIdent("items", "[]Item"), "item", makeRichTextNode(exprs...))

		enabled := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
		})
		assert.Equal(t, 16, countOpKind(enabled, midend_dto.OpLet))

		policy := midend_dto.DefaultPolicy()
		policy.DisabledPasses = midend_dto.NewDisabledPasses(midend_dto.PassDeduplicateStreamExpressions)
		disabled := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopNode}},
			Policy:   policy,
		})
		assert.Equal(t, 0, countOpKind(disabled, midend_dto.OpLet))
	})

	t.Run("does not reuse CSE temporary across mutating call or tree hole barrier", func(t *testing.T) {
		t.Parallel()

		callBarrier := &ast_domain.CallExpression{
			Callee: &ast_domain.Identifier{Name: "mutateItem"},
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "string"},
			},
		}
		loopWithCall := makeForNode(
			typedIdent("items", "[]Item"),
			"item",
			makeRichTextNode(memberExpr("item", "Name", "string"), callBarrier, memberExpr("item", "Name", "string")),
		)
		callProgram := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopWithCall}},
		})
		assert.Equal(t, 0, countOpKind(callProgram, midend_dto.OpLet), "call barrier must bump CSE epoch")

		loopWithHole := makeForNode(
			typedIdent("items", "[]Item"),
			"item",
			makeRichTextNode(memberExpr("item", "Name", "string")),
			ast_domain.NewElementNode("piko:captcha", nil, nil),
			makeRichTextNode(memberExpr("item", "Name", "string")),
		)
		holeProgram := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopWithHole}},
		})
		assert.Equal(t, 0, countOpKind(holeProgram, midend_dto.OpLet), "OpTreeHole barrier must bump CSE epoch")
	})

	t.Run("does not reuse outer CSE temporary across nested loop with side-effect barrier", func(t *testing.T) {
		t.Parallel()

		nestedWithBarrier := makeForNode(
			typedIdent("cols", "[]Col"),
			"col",
			makeRichTextNode(memberExpr("row", "Name", "string")),
			ast_domain.NewElementNode("piko:captcha", nil, nil),
		)
		outerWithBarrier := makeForNode(
			typedIdent("rows", "[]Row"),
			"row",
			makeRichTextNode(memberExpr("row", "Name", "string")),
			nestedWithBarrier,
		)
		barrierProgram := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{outerWithBarrier}},
		})
		assert.Equal(t, 0, countOpKind(barrierProgram, midend_dto.OpLet),
			"nested loop containing side-effect barrier must prevent outer CSE temporary reuse inside it")
		for _, op := range barrierProgram.Ops {
			if op.Kind == midend_dto.OpWriteExpr {
				assert.NotEqual(t, midend_dto.ExprFormatRawBytes, op.Format,
					"inner read before nested barrier must not be rewritten to outer CSE temporary")
			}
		}

		nestedPure := makeForNode(
			typedIdent("cols", "[]Col"),
			"col",
			makeRichTextNode(memberExpr("row", "Name", "string")),
		)
		outerPure := makeForNode(
			typedIdent("rows", "[]Row"),
			"row",
			makeRichTextNode(memberExpr("row", "Name", "string")),
			nestedPure,
		)
		pureProgram := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{outerPure}},
		})
		assert.Equal(t, 1, countOpKind(pureProgram, midend_dto.OpLet),
			"pure nested loop without barriers should still allow outer CSE deduplication")
	})
}
