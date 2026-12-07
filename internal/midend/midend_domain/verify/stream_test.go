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

package verify

import (
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestVerifyStream_ValidBalancedProgram(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		StaticText: "<ul><li></li></ul>",
		ForMetas:   []midend_dto.StreamForMeta{{ItemVar: "item"}},
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 4},
			{Kind: midend_dto.OpLet, Name: "_pkc1", LetKind: midend_dto.LetKindFormatInt64},
			{Kind: midend_dto.OpForBegin, MetaIndex: 0, MatchIndex: 9},
			{Kind: midend_dto.OpIfBegin, MatchIndex: 8},
			{Kind: midend_dto.OpLiteral, TextOffset: 4, TextLength: 9},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatRawBytes},
			{Kind: midend_dto.OpElse},
			{Kind: midend_dto.OpLiteral, TextOffset: 4, TextLength: 9},
			{Kind: midend_dto.OpIfEnd, MatchIndex: 3},
			{Kind: midend_dto.OpForEnd, MatchIndex: 2},
			{Kind: midend_dto.OpLiteral, TextOffset: 13, TextLength: 5},
		},
	}

	require.NoError(t, VerifyStream(program))
}

func TestVerifyStream_RejectsMalformedPrograms(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		wantErr error
		program *midend_dto.StreamProgram
		name    string
		maxOps  int
	}{
		{
			name:    "nil program",
			program: nil,
			wantErr: midend_dto.ErrNilStreamProgram,
		},
		{
			name: "exceeds max ops",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpLiteral}, {Kind: midend_dto.OpLiteral}},
			},
			maxOps:  1,
			wantErr: midend_dto.ErrStreamOpLimitExceeded,
		},
		{
			name: "unknown op kind",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{{Kind: midend_dto.StreamOpKind(255)}},
			},
			wantErr: ErrInvalidStreamOpKind,
		},
		{
			name: "out of bounds static text span",
			program: &midend_dto.StreamProgram{
				StaticText: "hi",
				Ops:        []midend_dto.StreamOp{{Kind: midend_dto.OpLiteral, TextOffset: 1, TextLength: 5}},
			},
			wantErr: ErrInvalidStaticTextSpan,
		},
		{
			name: "unclosed if",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpIfBegin}},
			},
			wantErr: midend_dto.ErrUnbalancedControlFlow,
		},
		{
			name: "stray for end",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpForEnd}},
			},
			wantErr: midend_dto.ErrUnbalancedControlFlow,
		},
		{
			name: "cross-nested if and for",
			program: &midend_dto.StreamProgram{
				ForMetas: []midend_dto.StreamForMeta{{ItemVar: "x"}},
				Ops: []midend_dto.StreamOp{
					{Kind: midend_dto.OpForBegin, MetaIndex: 0},
					{Kind: midend_dto.OpIfBegin},
					{Kind: midend_dto.OpForEnd},
					{Kind: midend_dto.OpIfEnd},
				},
			},
			wantErr: midend_dto.ErrUnbalancedControlFlow,
		},
		{
			name: "else outside if",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpElse}},
			},
			wantErr: ErrInvalidElsePlacement,
		},
		{
			name: "else-if after else",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{
					{Kind: midend_dto.OpIfBegin},
					{Kind: midend_dto.OpElse},
					{Kind: midend_dto.OpElseIf},
					{Kind: midend_dto.OpIfEnd},
				},
			},
			wantErr: ErrInvalidElsePlacement,
		},
		{
			name: "duplicate else",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{
					{Kind: midend_dto.OpIfBegin},
					{Kind: midend_dto.OpElse},
					{Kind: midend_dto.OpElse},
					{Kind: midend_dto.OpIfEnd},
				},
			},
			wantErr: ErrInvalidElsePlacement,
		},
		{
			name: "out of range ForMetas index",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{
					{Kind: midend_dto.OpForBegin, MetaIndex: 1},
					{Kind: midend_dto.OpForEnd},
				},
			},
			wantErr: ErrInvalidMetaIndex,
		},
		{
			name: "mismatched MatchIndex",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{
					{Kind: midend_dto.OpIfBegin, MatchIndex: 5},
					{Kind: midend_dto.OpIfEnd, MatchIndex: 0},
				},
			},
			wantErr: ErrInvalidMetaIndex,
		},
		{
			name: "HoleCount lower than OpTreeHole count",
			program: &midend_dto.StreamProgram{
				HoleCount: 0,
				Ops:       []midend_dto.StreamOp{{Kind: midend_dto.OpTreeHole}},
			},
			wantErr: ErrInvalidHoleCount,
		},
		{
			name: "unknown write expression format",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpWriteExpr, Format: midend_dto.StreamExprFormat(255)}},
			},
			wantErr: ErrInvalidExprFormat,
		},
		{
			name: "unknown let kind",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpLet, Name: "_pkc1", LetKind: midend_dto.StreamLetKind(255)}},
			},
			wantErr: ErrInvalidLetKind,
		},
		{
			name: "OpRegisterSVGSymbols full-table registration with non-zero MetaIndex",
			program: &midend_dto.StreamProgram{
				StaticSVGSymbols: []midend_dto.StreamStaticSVGSymbol{{AssetID: "a.svg"}},
				Ops:              []midend_dto.StreamOp{{Kind: midend_dto.OpRegisterSVGSymbols, MetaIndex: 1, MatchIndex: 0}},
			},
			wantErr: ErrInvalidMetaIndex,
		},
		{
			name: "OpElseIf mismatched MatchIndex",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{
					{Kind: midend_dto.OpIfBegin, MatchIndex: 2},
					{Kind: midend_dto.OpElseIf, MatchIndex: 9},
					{Kind: midend_dto.OpIfEnd, MatchIndex: 0},
				},
			},
			wantErr: ErrInvalidMetaIndex,
		},
		{
			name: "OpElse mismatched MatchIndex",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{
					{Kind: midend_dto.OpIfBegin, MatchIndex: 2},
					{Kind: midend_dto.OpElse, MatchIndex: 7},
					{Kind: midend_dto.OpIfEnd, MatchIndex: 0},
				},
			},
			wantErr: ErrInvalidMetaIndex,
		},
		{
			name: "HoleCount lower than OpContentSlot count",
			program: &midend_dto.StreamProgram{
				HoleCount: 0,
				Ops:       []midend_dto.StreamOp{{Kind: midend_dto.OpContentSlot}},
			},
			wantErr: ErrInvalidHoleCount,
		},
		{
			name: "DynamicSVGRefs ValueOps literal out of bounds",
			program: &midend_dto.StreamProgram{
				DynamicSVGRefs: []midend_dto.StreamDynamicSVGRef{
					{
						DynamicAttrs: []midend_dto.StreamDynamicSVGAttr{
							{
								Name:      "title",
								ValueText: "hi",
								ValueOps: []midend_dto.StreamOp{
									{Kind: midend_dto.OpLiteral, TextOffset: 1, TextLength: 5},
								},
							},
						},
					},
				},
				Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpDynamicSVGCall, MetaIndex: 0}},
			},
			wantErr: ErrInvalidStaticTextSpan,
		},
		{
			name: "static OpLocaleHref with empty TextLength",
			program: &midend_dto.StreamProgram{
				StaticText: "/about",
				Ops:        []midend_dto.StreamOp{{Kind: midend_dto.OpLocaleHref, Name: "fr"}},
			},
			wantErr: ErrInvalidLocaleHref,
		},
		{
			name: "dynamic OpLocaleHref with non-zero TextLength",
			program: &midend_dto.StreamProgram{
				StaticText: "/about",
				Ops: []midend_dto.StreamOp{{
					Kind:       midend_dto.OpLocaleHref,
					Expr:       &ast_domain.Identifier{Name: "href"},
					TextOffset: 0,
					TextLength: 6,
				}},
			},
			wantErr: ErrInvalidLocaleHref,
		},
		{
			name: "dynamic OpLocaleHref with unknown expression format",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{{
					Kind:   midend_dto.OpLocaleHref,
					Expr:   &ast_domain.Identifier{Name: "href"},
					Format: midend_dto.StreamExprFormat(255),
				}},
			},
			wantErr: ErrInvalidExprFormat,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			err := verifyStreamWithLimit(testCase.program, testCase.maxOps)
			require.ErrorIs(t, err, testCase.wantErr)
		})
	}
}

func TestVerifyStream_AcceptsValidStaticAndDynamicLocaleHref(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		StaticText: "/search?a=1&b=2",
		Ops: []midend_dto.StreamOp{
			{
				Kind:       midend_dto.OpLocaleHref,
				Name:       "fr",
				TextOffset: 0,
				TextLength: 15,
			},
			{
				Kind:   midend_dto.OpLocaleHref,
				Name:   "de",
				Expr:   &ast_domain.Identifier{Name: "path"},
				Format: midend_dto.ExprFormatEscapedString,
			},
		},
	}
	require.NoError(t, VerifyStream(program))
}
