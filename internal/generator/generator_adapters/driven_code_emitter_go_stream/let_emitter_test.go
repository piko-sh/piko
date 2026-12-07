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

package driven_code_emitter_go_stream

import (
	goast "go/ast"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestEmitStreamFile_FormattedLetKindsAndRawBytes(t *testing.T) {
	t.Parallel()

	byteSliceAnnotation := &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{
			TypeExpression: &goast.ArrayType{Elt: ident("byte")},
		},
	}

	program := &midend_dto.StreamProgram{
		StaticText: "<div>|</div>",
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 5},
			{Kind: midend_dto.OpLet, Name: "_pkc1", LetKind: midend_dto.LetKindFormatInt64, Expr: &ast_domain.Identifier{Name: "id"}},
			{Kind: midend_dto.OpLet, Name: "_pkc2", LetKind: midend_dto.LetKindFormatUint64, Expr: &ast_domain.Identifier{Name: "uid"}},
			{Kind: midend_dto.OpLet, Name: "_pkc3", LetKind: midend_dto.LetKindFormatEscaped, Expr: &ast_domain.Identifier{Name: "title"}},
			{Kind: midend_dto.OpLet, Name: "_pkc4", LetKind: midend_dto.LetKindFormatEscaped, Expr: &ast_domain.Identifier{Name: "rawTitle"}, ExprAnnotation: byteSliceAnnotation},
			{Kind: midend_dto.OpLet, Name: "_pkc5", LetKind: midend_dto.LetKindFormatFNVInt64, Expr: &ast_domain.Identifier{Name: "id"}},
			{Kind: midend_dto.OpLet, Name: "_pkc6", LetKind: midend_dto.LetKindFormatFNVString, Expr: &ast_domain.Identifier{Name: "title"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatRawBytes, Expr: &ast_domain.Identifier{Name: "_pkc1"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatRawBytes, Expr: &ast_domain.Identifier{Name: "_pkc2"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatRawBytes, Expr: &ast_domain.Identifier{Name: "_pkc3"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatRawBytes, Expr: &ast_domain.Identifier{Name: "_pkc4"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatRawBytes, Expr: &ast_domain.Identifier{Name: "_pkc5"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatRawBytes, Expr: &ast_domain.Identifier{Name: "_pkc6"}},
			{Kind: midend_dto.OpLiteral, TextOffset: 6, TextLength: 6},
		},
	}

	prelude := []goast.Stmt{
		&goast.AssignStmt{Lhs: []goast.Expr{ident("id")}, Tok: token.DEFINE, Rhs: []goast.Expr{intLit(1)}},
		&goast.AssignStmt{Lhs: []goast.Expr{ident("uid")}, Tok: token.DEFINE, Rhs: []goast.Expr{intLit(2)}},
		&goast.AssignStmt{Lhs: []goast.Expr{ident("title")}, Tok: token.DEFINE, Rhs: []goast.Expr{strLit("hello")}},
		&goast.AssignStmt{Lhs: []goast.Expr{ident("rawTitle")}, Tok: token.DEFINE, Rhs: []goast.Expr{ident("nil")}},
	}

	sourceBytes, output, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			Prelude: prelude,
			CaptureTypes: map[string]goast.Expr{
				"id":       ident("int64"),
				"uid":      ident("uint64"),
				"title":    ident("string"),
				"rawTitle": &goast.ArrayType{Elt: ident("byte")},
			},
			Request: generator_dto.GenerateRequest{PackageName: "optlet"},
		}),
	)
	require.NoError(t, err)
	require.NotNil(t, output)

	source := string(sourceBytes)
	assert.Equal(t, 4, output.CapturedVarCount, "only prelude vars should be captured, never _pkc* or _pkc*Buf")
	assert.Contains(t, source, "var _pkc1Buf [20]byte")
	assert.Contains(t, source, "_pkc1 := pikoruntime.AppendIntFast(_pkc1Buf[:0], int64(id))")
	assert.Contains(t, source, "var _pkc2Buf [20]byte")
	assert.Contains(t, source, "_pkc2 := pikoruntime.AppendUintFast(_pkc2Buf[:0], uint64(uid))")
	assert.Contains(t, source, "var _pkc3Buf [64]byte")
	assert.Contains(t, source, "_pkc3 := pikoruntime.AppendHTMLEscaped(_pkc3Buf[:0], title)")
	assert.Contains(t, source, "var _pkc4Buf [64]byte")
	assert.Contains(t, source, "_pkc4 := pikoruntime.AppendHTMLEscapedBytes(_pkc4Buf[:0], rawTitle)")
	assert.Contains(t, source, "var _pkc5Buf [16]byte")
	assert.Contains(t, source, "_pkc5 := pikoruntime.AppendFNVInt64(_pkc5Buf[:0], int64(id))")
	assert.Contains(t, source, "var _pkc6Buf [16]byte")
	assert.Contains(t, source, "_pkc6 := pikoruntime.AppendFNVString(_pkc6Buf[:0], title)")
	assert.Contains(t, source, "_pikoBuf = append(_pikoBuf, _pkc1...)")
	assert.Contains(t, source, "_pikoBuf = append(_pikoBuf, _pkc6...)")
}

func TestEmitStreamBody_InvalidFormattedLetReturnsError(t *testing.T) {
	t.Parallel()

	t.Run("blank name rejected for formatted let", func(t *testing.T) {
		t.Parallel()
		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{{
				Kind:    midend_dto.OpLet,
				Name:    "_",
				LetKind: midend_dto.LetKindFormatInt64,
				Expr:    &ast_domain.IntegerLiteral{Value: 1},
			}},
		}
		_, err := EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{}))
		require.ErrorIs(t, err, ErrInvalidLetBinding)
	})

	t.Run("unknown let kind rejected", func(t *testing.T) {
		t.Parallel()
		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{{
				Kind:    midend_dto.OpLet,
				Name:    "_pkc1",
				LetKind: midend_dto.StreamLetKind(255),
				Expr:    &ast_domain.IntegerLiteral{Value: 1},
			}},
		}
		_, err := EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{}))
		require.ErrorIs(t, err, ErrInvalidLetBinding)
	})
}

func TestStackBufferedFormatting_ZeroAllocsPerRun(t *testing.T) {
	buf := make([]byte, 0, 256)
	const id int64 = 123456
	const uid uint64 = 987654
	const label = "USD & GBP"

	allocs := testing.AllocsPerRun(100, func() {
		buf = buf[:0]

		var intBuf [20]byte
		intBytes := ast_domain.AppendIntFast(intBuf[:0], id)

		var uintBuf [20]byte
		uintBytes := ast_domain.AppendUintFast(uintBuf[:0], uid)

		var escBuf [64]byte
		escBytes := ast_domain.AppendHTMLEscaped(escBuf[:0], label)

		var fnvIntBuf [16]byte
		fnvIntBytes := ast_domain.AppendFNVInt64(fnvIntBuf[:0], id)

		var fnvStrBuf [16]byte
		fnvStrBytes := ast_domain.AppendFNVString(fnvStrBuf[:0], label)

		buf = append(buf, intBytes...)
		buf = append(buf, uintBytes...)
		buf = append(buf, escBytes...)
		buf = append(buf, fnvIntBytes...)
		buf = append(buf, fnvStrBytes...)
	})

	assert.Equal(t, float64(0), allocs, "stack-buffered formatting must stay on the stack with 0 allocs/run")
	assert.Contains(t, string(buf), "123456987654USD &amp; GBP")
}
