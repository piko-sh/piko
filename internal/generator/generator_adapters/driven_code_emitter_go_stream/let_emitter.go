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
	"fmt"
	goast "go/ast"
	"go/token"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// letIntBufSize is the stack buffer size for base-10 int64 and uint64 formatting
	// (longest 64-bit decimal is "-9223372036854775808", 20 bytes).
	letIntBufSize = 20

	// letEscapedBufSize is the stack buffer size for HTML-escaped string formatting.
	letEscapedBufSize = 64

	// letFNVBufSize is the stack buffer size for 32-bit FNV-1a hex formatting.
	letFNVBufSize = 16

	// letBufVarSuffix names the stack array backing a formatted OpLet slice.
	letBufVarSuffix = "Buf"

	// typeNameInt64 is Go's predeclared signed 64-bit integer type name.
	typeNameInt64 = "int64"

	// typeNameUint64 is Go's predeclared unsigned 64-bit integer type name.
	typeNameUint64 = "uint64"

	// typeNameFloat64 is Go's predeclared 64-bit float type name.
	typeNameFloat64 = "float64"
)

// emitLet introduces a hoisted local binding inside pikoDirectBody, formats a value into
// a stack byte array for formatted let kinds, or discards the expression when op.Name is
// "_".
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which evaluates the local binding.
// Returns error when the binding name is invalid or its format is unsupported.
func (state *streamEmitState) emitLet(op midend_dto.StreamOp) ([]goast.Stmt, error) {
	if !isValidGoIdentifier(op.Name) {
		return nil, fmt.Errorf("op let name %q: %w", op.Name, ErrInvalidLetBinding)
	}
	expr, prereqs := state.emitExpr(op.Expr)
	if op.LetKind == midend_dto.LetKindExpr {
		if op.Name == identBlank {
			return append(prereqs, assignBlank(expr)), nil
		}
		state.bindOuter(op.Name)
		return append(prereqs, defineVar(op.Name, expr)), nil
	}
	if op.Name == identBlank {
		return nil, fmt.Errorf("formatted op let requires non-blank name: %w", ErrInvalidLetBinding)
	}
	bufName := op.Name + letBufVarSuffix
	bufSize, formatCall, err := buildLetFormatCall(op.LetKind, ident(bufName), expr, op.ExprAnnotation)
	if err != nil {
		return nil, err
	}
	state.bindOuter(bufName)
	state.bindOuter(op.Name)
	return append(prereqs, declareStackByteArray(bufName, bufSize), defineVar(op.Name, formatCall)), nil
}

// declareStackByteArray emits `var name [size]byte`.
//
// Takes name (string) which supplies the Go name.
// Takes size (int) which sets the array length in bytes.
//
// Returns *goast.DeclStmt which declares the fixed-size byte array.
func declareStackByteArray(name string, size int) *goast.DeclStmt {
	return &goast.DeclStmt{
		Decl: &goast.GenDecl{
			Tok: token.VAR,
			Specs: []goast.Spec{
				&goast.ValueSpec{
					Names: []*goast.Ident{ident(name)},
					Type: &goast.ArrayType{
						Len: intLit(size),
						Elt: ident("byte"),
					},
				},
			},
		},
	}
}

// buildLetFormatCall selects the stack buffer size and runtime append call for a
// formatted OpLet instruction.
//
// Takes kind (midend_dto.StreamLetKind) which identifies the stream operation kind.
// Takes bufIdent (*goast.Ident) which names the formatting buffer.
// Takes expr (goast.Expr) which supplies the expression to process.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which describes the resolved
// expression type.
//
// Returns int which specifies the buffer size in bytes.
// Returns goast.Expr which formats the bound value.
// Returns error when the format is unsupported.
func buildLetFormatCall(
	kind midend_dto.StreamLetKind,
	bufIdent *goast.Ident,
	expr goast.Expr,
	annotation *ast_domain.GoGeneratorAnnotation,
) (int, goast.Expr, error) {
	sliceZero := &goast.SliceExpr{X: bufIdent, High: intLit(0)}
	switch kind {
	case midend_dto.LetKindFormatInt64:
		return letIntBufSize, callRuntime("AppendIntFast", sliceZero, castToType(typeNameInt64, expr)), nil
	case midend_dto.LetKindFormatUint64:
		return letIntBufSize, callRuntime("AppendUintFast", sliceZero, castToType(typeNameUint64, expr)), nil
	case midend_dto.LetKindFormatEscaped:
		if isByteSliceAnnotation(annotation) {
			return letEscapedBufSize, callRuntime("AppendHTMLEscapedBytes", sliceZero, expr), nil
		}
		return letEscapedBufSize, callRuntime("AppendHTMLEscaped", sliceZero, expr), nil
	case midend_dto.LetKindFormatFNVInt64:
		return letFNVBufSize, callRuntime("AppendFNVInt64", sliceZero, castToType(typeNameInt64, expr)), nil
	case midend_dto.LetKindFormatFNVString:
		return letFNVBufSize, callRuntime("AppendFNVString", sliceZero, expr), nil
	default:
		return 0, nil, fmt.Errorf("op let kind %d: %w", kind, ErrInvalidLetBinding)
	}
}
