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
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"piko.sh/goastutil"
	"piko.sh/piko/internal/ast/ast_domain"
)

func newTypeFactsTestEmitters(currentPackage string) (*emitter, *expressionEmitter, *binaryOpEmitter) {
	mockEmitter := &emitter{
		config: EmitterConfig{CanonicalGoPackagePath: currentPackage},
		ctx:    NewEmitterContext(),
	}
	binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
	expressions := newExpressionEmitter(mockEmitter, binaryEmitter, newStringConverter())
	binaryEmitter.expressionEmitter = expressions
	return mockEmitter, expressions, binaryEmitter
}

func TestEmitNativeBinaryOpPromotesNamedNumericsWithImport(t *testing.T) {
	t.Parallel()

	mockEmitter, _, binaryEmitter := newTypeFactsTestEmitters("example.com/app/pages/home")
	cents := &ast_domain.ResolvedTypeInfo{
		TypeExpression:       &goast.SelectorExpr{X: cachedIdent("shop"), Sel: cachedIdent("Cents")},
		PackageAlias:         "shop",
		CanonicalPackagePath: "example.com/app/shop",
		UnderlyingTypeString: "int64",
	}
	plainInt := &ast_domain.ResolvedTypeInfo{TypeExpression: cachedIdent("int")}

	result := binaryEmitter.emitNativeBinaryOp(token.ADD, cachedIdent("price"), cents, cachedIdent("one"), plainInt)

	assert.Equal(t, "price + shop.Cents(one)", goastutil.ASTToTypeString(result))
	_, imported := mockEmitter.ctx.requiredImports["example.com/app/shop"]
	assert.True(t, imported)
}

func TestEmitNativeBinaryOpPromotesToFloatWithoutImport(t *testing.T) {
	t.Parallel()

	mockEmitter, _, binaryEmitter := newTypeFactsTestEmitters("example.com/app/pages/home")
	cents := &ast_domain.ResolvedTypeInfo{
		TypeExpression:       &goast.SelectorExpr{X: cachedIdent("shop"), Sel: cachedIdent("Cents")},
		PackageAlias:         "shop",
		CanonicalPackagePath: "example.com/app/shop",
		UnderlyingTypeString: "int64",
	}
	ratio := &ast_domain.ResolvedTypeInfo{TypeExpression: cachedIdent("float64")}

	result := binaryEmitter.emitNativeBinaryOp(token.MUL, cachedIdent("price"), cents, cachedIdent("ratio"), ratio)

	assert.Equal(t, "float64(price) * ratio", goastutil.ASTToTypeString(result))
	assert.Empty(t, mockEmitter.ctx.requiredImports)
}

func TestIsNillableTypeUsesTheUnderlyingType(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		typeInfo *ast_domain.ResolvedTypeInfo
		name     string
		want     bool
	}{
		{name: "missing type", typeInfo: nil, want: true},
		{name: "fixed array", typeInfo: &ast_domain.ResolvedTypeInfo{TypeExpression: &goast.ArrayType{Len: &goast.BasicLit{Kind: token.INT, Value: "3"}, Elt: cachedIdent("int")}}, want: false},
		{name: "error", typeInfo: &ast_domain.ResolvedTypeInfo{TypeExpression: cachedIdent("error")}, want: true},
		{name: "named slice", typeInfo: &ast_domain.ResolvedTypeInfo{TypeExpression: cachedIdent("Items"), UnderlyingTypeString: "[]string"}, want: true},
		{name: "named struct", typeInfo: &ast_domain.ResolvedTypeInfo{TypeExpression: cachedIdent("Cart"), UnderlyingTypeString: "struct{}"}, want: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, isNillableType(testCase.typeInfo))
		})
	}
}

func TestMathsCoercionTypeNameMatchesTheCanonicalPath(t *testing.T) {
	t.Parallel()

	aliased := &ast_domain.ResolvedTypeInfo{
		TypeExpression:       &goast.SelectorExpr{X: cachedIdent("pm"), Sel: cachedIdent("Decimal")},
		PackageAlias:         "pm",
		CanonicalPackagePath: "piko.sh/piko/wdk/maths",
	}
	legacy := &ast_domain.ResolvedTypeInfo{TypeExpression: &goast.SelectorExpr{X: cachedIdent("maths"), Sel: cachedIdent("BigInt")}}
	foreign := &ast_domain.ResolvedTypeInfo{
		TypeExpression:       &goast.SelectorExpr{X: cachedIdent("maths"), Sel: cachedIdent("Decimal")},
		CanonicalPackagePath: "example.com/maths",
	}

	assert.Equal(t, mathsDecimalTypeName, mathsCoercionTypeName(aliased))
	assert.Equal(t, mathsBigIntTypeName, mathsCoercionTypeName(legacy))
	assert.Empty(t, mathsCoercionTypeName(foreign))
}
