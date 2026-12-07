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
	"bytes"
	goast "go/ast"
	"go/printer"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestEmitClassAttribute_LowersBoolObjectToSortedClassParts(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		staticClass string
		pairs       map[string]ast_domain.Expression
		want        string
	}{
		{
			name:        "static class and one key",
			staticClass: "nav-link",
			pairs:       map[string]ast_domain.Expression{"active": createTypedIdentifier("isActive", "bool")},
			want:        `pikoruntime.BuildClassBytes2Arena(arena, "nav-link", pikoruntime.ClassIf(isActive, " active"))`,
		},
		{
			name:        "static class and keys in sorted order",
			staticClass: "card",
			pairs: map[string]ast_domain.Expression{
				"card--error":  createTypedIdentifier("hasError", "bool"),
				"card--active": createTypedIdentifier("isActive", "bool"),
			},
			want: `pikoruntime.BuildClassBytes4Arena(arena, "card", pikoruntime.ClassIf(isActive, " card--active"), pikoruntime.ClassIf(hasError, " card--error"), "")`,
		},
		{
			name:  "no static class",
			pairs: map[string]ast_domain.Expression{"b": createTypedIdentifier("second", "bool"), "a": createTypedIdentifier("first", "bool")},
			want:  `pikoruntime.BuildClassBytes2Arena(arena, pikoruntime.ClassIf(first, "a"), pikoruntime.ClassIf(second, " b"))`,
		},
		{
			name:        "empty object",
			staticClass: "base",
			pairs:       map[string]ast_domain.Expression{},
			want:        `pikoruntime.BuildClassBytes2Arena(arena, "base", "")`,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			mockExpr := &mockExpressionEmitter{
				emitFunc: func(expression ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
					identifier, ok := expression.(*ast_domain.Identifier)
					require.True(t, ok)
					return cachedIdent(identifier.Name), nil, nil
				},
			}
			ae := newAttributeEmitter(&emitter{ctx: NewEmitterContext()}, mockExpr)

			node := createMockTemplateNode(ast_domain.NodeElement, "a", "")
			if testCase.staticClass != "" {
				node.Attributes = []ast_domain.HTMLAttribute{{Name: "class", Value: testCase.staticClass}}
			}
			node.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Expression: &ast_domain.ObjectLiteral{
				Pairs:         testCase.pairs,
				GoAnnotations: createMockAnnotationWithTypeExpr(&goast.MapType{Key: cachedIdent("string"), Value: cachedIdent("bool")}, inspector_dto.StringableNone),
			}})

			statements, diagnostics := ae.emitClassAttribute(cachedIdent("node"), materialised(t, node, midend_dto.CompileRequest{Policy: policyForSettings(foldingSettings)}))

			assert.Empty(t, diagnostics)
			require.NotEmpty(t, statements)
			assert.Equal(t, testCase.want, classHelperCallText(t, statements))
			for _, statement := range statements {
				assert.False(t, containsHelperCall(statement, mergeClassesBytesArenaHelper))
			}
		})
	}
}

func TestEmitClassAttribute_WithoutTheFoldKeepsTheRuntimeMerge(t *testing.T) {
	t.Parallel()

	mockExpr := &mockExpressionEmitter{
		emitFunc: func(ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
			return cachedIdent("classes"), nil, nil
		},
	}
	ae := newAttributeEmitter(&emitter{ctx: NewEmitterContext()}, mockExpr)
	node := createMockTemplateNode(ast_domain.NodeElement, "a", "")
	node.Attributes = []ast_domain.HTMLAttribute{{Name: "class", Value: "card"}}
	node.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Expression: &ast_domain.ObjectLiteral{
		Pairs:         map[string]ast_domain.Expression{"active": createTypedIdentifier("isActive", "bool")},
		GoAnnotations: createMockAnnotationWithTypeExpr(&goast.MapType{Key: cachedIdent("string"), Value: cachedIdent("bool")}, inspector_dto.StringableNone),
	}})

	statements, diagnostics := ae.emitClassAttribute(cachedIdent("node"), materialised(t, node, midend_dto.CompileRequest{Policy: policyForSettings(generator_dto.EmissionSettings{FoldStyleObjects: midend_dto.AllKinds})}))

	assert.Empty(t, diagnostics)
	assert.True(t, slicesContainHelperCall(statements, mergeClassesBytesArenaHelper))
	assert.False(t, slicesContainHelperCall(statements, "ClassIf"))
}

func TestEmitMergedClassWriter_StringConcatenationBecomesClassParts(t *testing.T) {
	t.Parallel()

	concatenation := &goast.BinaryExpr{X: strLit("category-"), Op: token.ADD, Y: &goast.ParenExpr{X: &goast.BinaryExpr{X: cachedIdent("name"), Op: token.ADD, Y: strLit("-x")}}}
	mockExpr := &mockExpressionEmitter{
		emitFunc: func(ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
			return concatenation, nil, nil
		},
	}
	ae := newAttributeEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)
	expression := &ast_domain.BinaryExpression{Operator: ast_domain.OpPlus, GoAnnotations: createMockAnnotation("string", inspector_dto.StringablePrimitive)}

	statements, diagnostics := ae.emitMergedClassWriter(cachedIdent("node"), "product-category", expression)

	assert.Empty(t, diagnostics)
	assert.Equal(t, `pikoruntime.BuildClassBytes6Arena(arena, "product-category", " ", "category-", name, "-x", "")`, classHelperCallText(t, statements))
}

func TestEmitDynamicOnlyClassWriter_StringConcatenationBecomesClassParts(t *testing.T) {
	t.Parallel()

	mockExpr := &mockExpressionEmitter{
		emitFunc: func(ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
			return &goast.BinaryExpr{X: strLit("btn-"), Op: token.ADD, Y: cachedIdent("size")}, nil, nil
		},
	}
	ae := newAttributeEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)
	expression := &ast_domain.BinaryExpression{Operator: ast_domain.OpPlus, GoAnnotations: createMockAnnotation("string", inspector_dto.StringablePrimitive)}

	statements, diagnostics := ae.emitDynamicOnlyClassWriter(cachedIdent("node"), expression)

	assert.Empty(t, diagnostics)
	assert.Equal(t, `pikoruntime.BuildClassBytes2Arena(arena, "btn-", size)`, classHelperCallText(t, statements))
}

func TestPadClassParts(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		count int
		want  int
	}{
		{count: 0, want: 2},
		{count: 1, want: 2},
		{count: 2, want: 2},
		{count: 3, want: 4},
		{count: 5, want: 6},
		{count: 7, want: 8},
		{count: 8, want: 8},
		{count: 9, want: 9},
	}

	for _, testCase := range testCases {
		parts := make([]goast.Expr, testCase.count)
		assert.Len(t, padClassParts(parts), testCase.want, "count %d", testCase.count)
	}
}

func TestEmit_ProvenBoolOrUsesTheGoOperator(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		leftType  string
		rightType string
		wantGoOr  bool
	}{
		{name: "bool || bool", leftType: "bool", rightType: "bool", wantGoOr: true},
		{name: "string || bool", leftType: "string", rightType: "bool", wantGoOr: false},
		{name: "bool || any", leftType: "bool", rightType: "any", wantGoOr: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			be := newBinaryOpEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, &mockExpressionEmitter{})
			result, _, diagnostics := be.emit(createMockBinaryExpr(ast_domain.OpOr, testCase.leftType, testCase.rightType))

			assert.Empty(t, diagnostics)
			binary, isBinary := result.(*goast.BinaryExpr)
			assert.Equal(t, testCase.wantGoOr, isBinary && binary.Op == token.LOR)
		})
	}
}

func TestEmit_ProvenBoolOrKeepsRightPrerequisitesShortCircuited(t *testing.T) {
	t.Parallel()

	prerequisite := &goast.ExprStmt{X: &goast.CallExpr{Fun: cachedIdent("prepare")}}
	mockExpr := &mockExpressionEmitter{
		emitFunc: func(expression ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
			identifier, ok := expression.(*ast_domain.Identifier)
			require.True(t, ok)
			if identifier.Name == "y" {
				return cachedIdent("y"), []goast.Stmt{prerequisite}, nil
			}
			return cachedIdent("x"), nil, nil
		},
	}
	be := newBinaryOpEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)

	result, statements, _ := be.emit(createMockBinaryExpr(ast_domain.OpOr, "bool", "bool"))

	assert.Empty(t, statements)
	binary, ok := result.(*goast.BinaryExpr)
	require.True(t, ok)
	assert.Equal(t, token.LOR, binary.Op)
	call, ok := binary.Y.(*goast.CallExpr)
	require.True(t, ok, "the right operand's prerequisites must run only when the left operand is false")
	closure, ok := call.Fun.(*goast.FuncLit)
	require.True(t, ok)
	assert.Equal(t, prerequisite, closure.Body.List[0])
}

func classHelperCallText(t *testing.T, statements []goast.Stmt) string {
	t.Helper()
	for _, statement := range statements {
		assignment, ok := statement.(*goast.AssignStmt)
		if !ok || len(assignment.Rhs) != 1 {
			continue
		}
		var buffer bytes.Buffer
		require.NoError(t, printer.Fprint(&buffer, token.NewFileSet(), assignment.Rhs[0]))
		return buffer.String()
	}
	require.Fail(t, "no class helper call found")
	return ""
}
