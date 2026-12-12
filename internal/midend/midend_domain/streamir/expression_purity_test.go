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

package streamir

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

func buildDeepUnaryExpr(depth int, leafName string) ast_domain.Expression {
	var expr ast_domain.Expression = &ast_domain.Identifier{Name: leafName}
	for range depth {
		expr = &ast_domain.UnaryExpression{
			Operator: ast_domain.OpNot,
			Right:    expr,
		}
	}
	return expr
}

func buildDeepTemplateNode(depth int, leafIdentName string) *ast_domain.TemplateNode {
	leaf := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
	leaf.SetRichText([]ast_domain.TextPart{
		{IsLiteral: false, Expression: &ast_domain.Identifier{Name: leafIdentName}},
	})
	current := leaf
	for range depth {
		current = ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{current})
	}
	return current
}

func typedIdentWithType(name, canonicalType string) *ast_domain.Identifier {
	return &ast_domain.Identifier{
		Name: name,
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: canonicalType},
		},
	}
}

func typedMemberExpr(baseName, propName, canonicalType string) *ast_domain.MemberExpression {
	return &ast_domain.MemberExpression{
		Base:     &ast_domain.Identifier{Name: baseName},
		Property: &ast_domain.Identifier{Name: propName},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: canonicalType},
		},
	}
}

func TestCollectFreeIdentifiers_PropagatesDepthTruncation(t *testing.T) {
	t.Parallel()

	t.Run("shallow expression is complete", func(t *testing.T) {
		t.Parallel()

		out := make(map[string]struct{})
		truncated := collectFreeIdentifiers(buildDeepUnaryExpr(ast_domain.MaxCloneDepth, "leaf"), out)
		assert.False(t, truncated)
		assert.Contains(t, out, "leaf")
	})

	t.Run("deep expression reports truncation", func(t *testing.T) {
		t.Parallel()

		out := make(map[string]struct{})
		deepExpr := buildDeepUnaryExpr(ast_domain.MaxCloneDepth+1, "hiddenLeaf")
		truncated := collectFreeIdentifiers(deepExpr, out)
		assert.True(t, truncated)
		assert.NotContains(t, out, "hiddenLeaf")
		assert.True(t, exprSharesAnyName(deepExpr, map[string]struct{}{"item": {}}),
			"exprSharesAnyName must fail closed on depth truncation")
	})

	t.Run("deep template node reports truncation", func(t *testing.T) {
		t.Parallel()

		out := make(map[string]struct{})
		deepNode := buildDeepTemplateNode(ast_domain.MaxCloneDepth+1, "hiddenNodeVar")
		truncated := collectNodeFreeIdentifiers(deepNode, out)
		assert.True(t, truncated)

		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpTreeHole, Node: deepNode},
			},
		}
		assert.True(t, collectOpFreeIdentifiers(program, program.Ops[0], make(map[string]struct{})))

		used, progTruncated := collectProgramIdentifiers(program)
		assert.True(t, progTruncated)
		assert.Nil(t, used)
	})
}

func TestOptStreamDCE_FailsClosedOnDepthTruncation(t *testing.T) {
	t.Parallel()

	t.Run("keeps candidate let when a live op hits depth truncation", func(t *testing.T) {
		t.Parallel()

		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{
					Kind:    midend_dto.OpLet,
					Name:    "hiddenLeaf",
					LetKind: midend_dto.LetKindFormatEscaped,
					Expr:    &ast_domain.StringLiteral{Value: "keep-me"},
				},
				{
					Kind:   midend_dto.OpWriteExpr,
					Format: midend_dto.ExprFormatEscapedString,
					Expr:   buildDeepUnaryExpr(ast_domain.MaxCloneDepth+2, "hiddenLeaf"),
				},
			},
		}
		linkControlFlowMatches(program)

		changed, err := optStreamDCE(t.Context(), program, nil)
		require.NoError(t, err)
		assert.False(t, changed, "DCE must fail closed and drop nothing when identifier collection truncates")
		require.Len(t, program.Ops, 2)
		assert.Equal(t, midend_dto.OpLet, program.Ops[0].Kind)
	})

	t.Run("drops unread candidate let when live ops stay within depth limit", func(t *testing.T) {
		t.Parallel()

		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{
					Kind:    midend_dto.OpLet,
					Name:    "unusedLet",
					LetKind: midend_dto.LetKindFormatEscaped,
					Expr:    &ast_domain.StringLiteral{Value: "drop-me"},
				},
				{
					Kind:   midend_dto.OpWriteExpr,
					Format: midend_dto.ExprFormatEscapedString,
					Expr:   buildDeepUnaryExpr(4, "otherVar"),
				},
			},
		}
		linkControlFlowMatches(program)

		changed, err := optStreamDCE(t.Context(), program, nil)
		require.NoError(t, err)
		assert.True(t, changed)
		require.Len(t, program.Ops, 1)
		assert.Equal(t, midend_dto.OpWriteExpr, program.Ops[0].Kind)
	})
}

func TestOptStreamDCE_WorklistTransitiveLivenessAndZeroDeadShortCircuit(t *testing.T) {
	t.Parallel()

	t.Run("keeps transitive live chain and drops dead chains in linear time", func(t *testing.T) {
		t.Parallel()

		const liveCount = 120
		const deadCount = 60

		ops := make([]midend_dto.StreamOp, 0, liveCount+deadCount+1)
		ops = append(ops, midend_dto.StreamOp{
			Kind:    midend_dto.OpLet,
			Name:    "live0",
			LetKind: midend_dto.LetKindFormatEscaped,
			Expr:    &ast_domain.StringLiteral{Value: "seed"},
		})
		for index := 1; index < liveCount; index++ {
			ops = append(ops, midend_dto.StreamOp{
				Kind:    midend_dto.OpLet,
				Name:    fmt.Sprintf("live%d", index),
				LetKind: midend_dto.LetKindFormatEscaped,
				Expr:    &ast_domain.Identifier{Name: fmt.Sprintf("live%d", index-1)},
			})
		}
		ops = append(ops, midend_dto.StreamOp{
			Kind:    midend_dto.OpLet,
			Name:    "dead0",
			LetKind: midend_dto.LetKindFormatEscaped,
			Expr:    &ast_domain.StringLiteral{Value: "unused"},
		})
		for index := 1; index < deadCount; index++ {
			ops = append(ops, midend_dto.StreamOp{
				Kind:    midend_dto.OpLet,
				Name:    fmt.Sprintf("dead%d", index),
				LetKind: midend_dto.LetKindFormatEscaped,
				Expr:    &ast_domain.Identifier{Name: fmt.Sprintf("dead%d", index-1)},
			})
		}
		ops = append(ops, midend_dto.StreamOp{
			Kind:   midend_dto.OpWriteExpr,
			Format: midend_dto.ExprFormatRawBytes,
			Expr:   &ast_domain.Identifier{Name: fmt.Sprintf("live%d", liveCount-1)},
		})

		program := &midend_dto.StreamProgram{Ops: ops}
		linkControlFlowMatches(program)

		changed, err := optStreamDCE(t.Context(), program, nil)
		require.NoError(t, err)
		assert.True(t, changed)
		require.Len(t, program.Ops, liveCount+1)
		for index := range liveCount {
			assert.Equal(t, fmt.Sprintf("live%d", index), program.Ops[index].Name)
		}
	})

	t.Run("short-circuits without reallocating when zero candidates are dead", func(t *testing.T) {
		t.Parallel()

		ops := []midend_dto.StreamOp{
			{
				Kind:    midend_dto.OpLet,
				Name:    "usedTemp",
				LetKind: midend_dto.LetKindFormatEscaped,
				Expr:    &ast_domain.StringLiteral{Value: "ok"},
			},
			{
				Kind:   midend_dto.OpWriteExpr,
				Format: midend_dto.ExprFormatRawBytes,
				Expr:   &ast_domain.Identifier{Name: "usedTemp"},
			},
		}
		originalFirst := &ops[0]
		program := &midend_dto.StreamProgram{Ops: ops}
		linkControlFlowMatches(program)

		changed, err := optStreamDCE(t.Context(), program, nil)
		require.NoError(t, err)
		assert.False(t, changed)
		assert.Same(t, originalFirst, &program.Ops[0], "program.Ops must not be reallocated when all candidates are live")
	})
}

func TestOptStreamLICM_SkipsHoistingOnDepthTruncation(t *testing.T) {
	t.Parallel()

	itemsExpr := typedIdentWithType("items", "[]Item")
	makeProgram := func(holeNode *ast_domain.TemplateNode) *midend_dto.StreamProgram {
		program := &midend_dto.StreamProgram{
			ForMetas: []midend_dto.StreamForMeta{
				{
					Iterable:           itemsExpr,
					IterableAnnotation: itemsExpr.GoAnnotations,
					ItemVar:            "item",
				},
			},
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpTreeHole, Node: holeNode},
				{Kind: midend_dto.OpForBegin, MetaIndex: 0},
				{
					Kind:   midend_dto.OpWriteExpr,
					Format: midend_dto.ExprFormatEscapedString,
					Expr:   typedMemberExpr("pageData", "Currency", "string"),
				},
				{Kind: midend_dto.OpForEnd},
			},
		}
		linkControlFlowMatches(program)
		return program
	}

	t.Run("skips hoisting when program identifier collection truncates", func(t *testing.T) {
		t.Parallel()

		program := makeProgram(buildDeepTemplateNode(ast_domain.MaxCloneDepth+2, "_licm1"))
		changed, err := optStreamLICM(t.Context(), program, nil)
		require.NoError(t, err)
		assert.False(t, changed, "LICM must skip hoisting when program identifier collection truncates")
		assert.Len(t, program.Ops, 4)
	})

	t.Run("hoists normally when program stays within depth limit", func(t *testing.T) {
		t.Parallel()

		program := makeProgram(buildDeepTemplateNode(3, "otherName"))
		changed, err := optStreamLICM(t.Context(), program, nil)
		require.NoError(t, err)
		assert.True(t, changed)
		assert.Equal(t, midend_dto.OpIfBegin, program.Ops[1].Kind)
		assert.Equal(t, midend_dto.OpLet, program.Ops[2].Kind)
	})
}

func TestOptStreamCSE_SkipsOnDepthTruncation(t *testing.T) {
	t.Parallel()

	itemsExpr := typedIdentWithType("items", "[]Item")
	makeProgram := func(holeNode *ast_domain.TemplateNode) *midend_dto.StreamProgram {
		program := &midend_dto.StreamProgram{
			ForMetas: []midend_dto.StreamForMeta{
				{
					Iterable:           itemsExpr,
					IterableAnnotation: itemsExpr.GoAnnotations,
					ItemVar:            "item",
				},
			},
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpTreeHole, Node: holeNode},
				{Kind: midend_dto.OpForBegin, MetaIndex: 0},
				{
					Kind:   midend_dto.OpWriteExpr,
					Format: midend_dto.ExprFormatInt64,
					Expr:   typedMemberExpr("item", "ID", "int64"),
				},
				{
					Kind:   midend_dto.OpWriteExpr,
					Format: midend_dto.ExprFormatInt64,
					Expr:   typedMemberExpr("item", "ID", "int64"),
				},
				{Kind: midend_dto.OpForEnd},
			},
		}
		linkControlFlowMatches(program)
		return program
	}

	t.Run("skips CSE when program identifier collection truncates", func(t *testing.T) {
		t.Parallel()

		program := makeProgram(buildDeepTemplateNode(ast_domain.MaxCloneDepth+2, "_pkc1"))
		changed, err := optStreamCSE(t.Context(), program, nil)
		require.NoError(t, err)
		assert.False(t, changed, "CSE must skip deduplication when program identifier collection truncates")
		assert.Len(t, program.Ops, 5)
	})

	t.Run("applies CSE normally when program stays within depth limit", func(t *testing.T) {
		t.Parallel()

		program := makeProgram(buildDeepTemplateNode(3, "otherName"))
		changed, err := optStreamCSE(t.Context(), program, nil)
		require.NoError(t, err)
		assert.True(t, changed)
		assert.Equal(t, midend_dto.OpLet, program.Ops[2].Kind)
	})
}

func TestOptStreamCSE_BottomUpNestedBarriersAndUnchangedZeroCopy(t *testing.T) {
	t.Parallel()

	t.Run("propagates barrier from deeply nested loop to enclosing loops", func(t *testing.T) {
		t.Parallel()

		rows := typedIdentWithType("rows", "[]Row")
		groups := typedIdentWithType("groups", "[]Group")
		cells := typedIdentWithType("cells", "[]Cell")

		program := &midend_dto.StreamProgram{
			ForMetas: []midend_dto.StreamForMeta{
				{Iterable: rows, IterableAnnotation: rows.GoAnnotations, ItemVar: "row"},
				{Iterable: groups, IterableAnnotation: groups.GoAnnotations, ItemVar: "group"},
				{Iterable: cells, IterableAnnotation: cells.GoAnnotations, ItemVar: "cell"},
			},
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpForBegin, MetaIndex: 0},
				{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: typedMemberExpr("row", "Name", "string")},
				{Kind: midend_dto.OpForBegin, MetaIndex: 1},
				{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: typedMemberExpr("row", "Name", "string")},
				{Kind: midend_dto.OpForBegin, MetaIndex: 2},
				{Kind: midend_dto.OpTreeHole, Node: ast_domain.NewElementNode("piko:captcha", nil, nil)},
				{Kind: midend_dto.OpForEnd},
				{Kind: midend_dto.OpForEnd},
				{Kind: midend_dto.OpForEnd},
			},
		}
		linkControlFlowMatches(program)

		changed, err := optStreamCSE(t.Context(), program, nil)
		require.NoError(t, err)
		assert.False(t, changed, "barrier inside innermost loop must propagate to middle loop and block outer CSE reuse")
	})

	t.Run("does not copy program.Ops when zero CSE candidates are promoted", func(t *testing.T) {
		t.Parallel()

		items := typedIdentWithType("items", "[]Item")
		ops := []midend_dto.StreamOp{
			{Kind: midend_dto.OpForBegin, MetaIndex: 0},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatInt64, Expr: typedMemberExpr("item", "ID", "int64")},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: typedMemberExpr("item", "Name", "string")},
			{Kind: midend_dto.OpForEnd},
		}
		originalFirst := &ops[0]
		program := &midend_dto.StreamProgram{
			ForMetas: []midend_dto.StreamForMeta{
				{Iterable: items, IterableAnnotation: items.GoAnnotations, ItemVar: "item"},
			},
			Ops: ops,
		}
		linkControlFlowMatches(program)

		changed, err := optStreamCSE(t.Context(), program, nil)
		require.NoError(t, err)
		assert.False(t, changed)
		assert.Same(t, originalFirst, &program.Ops[0], "program.Ops must not be copied when nothing is promoted")
	})
}

func TestStreamOptimisationPasses_HonourContextCancellation(t *testing.T) {
	t.Parallel()

	cancelReason := errors.New("test cancel")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cancelReason)

	items := typedIdentWithType("items", "[]Item")
	makeProgram := func() *midend_dto.StreamProgram {
		program := &midend_dto.StreamProgram{
			ForMetas: []midend_dto.StreamForMeta{
				{Iterable: items, IterableAnnotation: items.GoAnnotations, ItemVar: "item"},
			},
			StaticSVGSymbols: []midend_dto.StreamStaticSVGSymbol{
				{AssetID: "icon", SymbolMarkup: "<symbol/>"},
			},
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpRegisterSVGSymbols},
				{Kind: midend_dto.OpForBegin, MetaIndex: 0},
				{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: &ast_domain.StringLiteral{Value: "x"}},
				{Kind: midend_dto.OpForEnd},
			},
		}
		linkControlFlowMatches(program)
		return program
	}

	_, err := optStreamDCE(ctx, makeProgram(), nil)
	require.ErrorIs(t, err, cancelReason)

	var rawText strings.Builder
	err = optEscapeElision(ctx, makeProgram(), &rawText, nil, nil, nil, nil)
	require.ErrorIs(t, err, cancelReason)

	_, err = optSVGRegistration(ctx, makeProgram(), nil)
	require.ErrorIs(t, err, cancelReason)

	_, err = optStreamLICM(ctx, makeProgram(), nil)
	require.ErrorIs(t, err, cancelReason)

	_, err = optStreamCSE(ctx, makeProgram(), nil)
	require.ErrorIs(t, err, cancelReason)
}
