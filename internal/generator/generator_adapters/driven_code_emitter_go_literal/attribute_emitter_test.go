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
	"testing"

	goast "go/ast"

	"github.com/stretchr/testify/assert"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_domain/optimisation"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestEmitClassAttribute(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name            string
		staticClass     string
		dynamicType     string
		wantHelper      string
		wantStmts       int
		hasDynamicClass bool
	}{
		{
			name:        "no class",
			staticClass: "",
			wantStmts:   0,
		},
		{
			name:        "static class only is a plan slot, not a writer",
			staticClass: "container mx-auto",
			wantStmts:   0,
		},
		{
			name:            "dynamic string only",
			hasDynamicClass: true,
			dynamicType:     "string",
			wantStmts:       2,
			wantHelper:      "ClassesFromStringBytesArena",
		},
		{
			name:            "static + dynamic string",
			staticClass:     "base",
			hasDynamicClass: true,
			dynamicType:     "string",
			wantStmts:       2,
			wantHelper:      "BuildClassBytes4Arena",
		},
		{
			name:            "dynamic []string",
			hasDynamicClass: true,
			dynamicType:     "[]string",
			wantHelper:      "ClassesFromSliceBytesArena",
		},
		{
			name:            "dynamic map[string]bool",
			hasDynamicClass: true,
			dynamicType:     "map[string]bool",
			wantHelper:      "MergeClassesBytesArena",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mockExpr := &mockExpressionEmitter{
				emitFunc: func(expression ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
					return cachedIdent("dynamicClasses"), nil, nil
				},
			}

			ae := newAttributeEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)

			node := createMockTemplateNode(ast_domain.NodeElement, "div", "")
			if tc.staticClass != "" {
				node.Attributes = []ast_domain.HTMLAttribute{{Name: "class", Value: tc.staticClass}}
			}
			if tc.hasDynamicClass {
				node.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
					Expression: &ast_domain.Identifier{
						Name:          "dynamicClasses",
						GoAnnotations: createMockAnnotation(tc.dynamicType, inspector_dto.StringablePrimitive),
					},
				})
			}

			nodeVar := cachedIdent("node")
			statements, diagnostics := ae.emitClassAttribute(nodeVar, materialised(t, node, optimisation.Input{}))

			assert.Empty(t, diagnostics)

			if tc.wantStmts > 0 {
				assert.GreaterOrEqual(t, len(statements), tc.wantStmts)
			}
			if !tc.hasDynamicClass {
				assert.Empty(t, statements)
			}

			if tc.wantHelper != "" {

				foundHelper := false
				for _, statement := range statements {
					if containsHelperCall(statement, tc.wantHelper) {
						foundHelper = true
						break
					}
				}
				assert.True(t, foundHelper, "Should call %s helper", tc.wantHelper)
			}
		})
	}
}

func TestBuildActionPayload(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name         string
		expression   ast_domain.Expression
		modifier     string
		wantFuncName string
		wantArgCount int
		wantErr      bool
	}{
		{
			name:         "identifier normalised to CallExpr",
			expression:   &ast_domain.Identifier{Name: "handleClick"},
			modifier:     "action",
			wantFuncName: "handleClick",
			wantArgCount: 0,
		},
		{
			name: "CallExpr with no arguments",
			expression: &ast_domain.CallExpression{
				Callee: &ast_domain.Identifier{Name: "submitForm"},
				Args:   []ast_domain.Expression{},
			},
			wantFuncName: "submitForm",
			wantArgCount: 0,
		},
		{
			name: "CallExpr with static string argument",
			expression: &ast_domain.CallExpression{
				Callee: &ast_domain.Identifier{Name: "showAlert"},
				Args:   []ast_domain.Expression{&ast_domain.StringLiteral{Value: "Hello"}},
			},
			wantFuncName: "showAlert",
			wantArgCount: 1,
		},
		{
			name: "CallExpr with dynamic argument",
			expression: &ast_domain.CallExpression{
				Callee: &ast_domain.Identifier{Name: "updateUser"},
				Args:   []ast_domain.Expression{&ast_domain.Identifier{Name: "userId"}},
			},
			wantFuncName: "updateUser",
			wantArgCount: 1,
		},
		{
			name: "invalid expression type",
			expression: &ast_domain.BinaryExpression{
				Operator: ast_domain.OpPlus,
				Left:     &ast_domain.IntegerLiteral{Value: 1},
				Right:    &ast_domain.IntegerLiteral{Value: 2},
			},
			modifier: "action",
			wantErr:  true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mockExpr := &mockExpressionEmitter{
				emitFunc: func(expression ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
					return cachedIdent("dynamicValue"), nil, nil
				},
			}

			ae := newAttributeEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)

			directive := ast_domain.Directive{
				Expression:    tc.expression,
				Modifier:      tc.modifier,
				RawExpression: "",
				Location:      ast_domain.Location{},
			}

			statements, dwVar, bufferPointerVar, diagnostics := ae.buildActionPayload(directive)

			if tc.wantErr {
				assert.NotEmpty(t, diagnostics, "Should have diagnostics for invalid expression")
				return
			}

			assert.Empty(t, diagnostics)
			assert.NotEmpty(t, statements, "Should generate encoding statements")
			assert.NotNil(t, dwVar, "Should return DirectWriter variable")
			assert.NotNil(t, bufferPointerVar, "Should return buffer pointer variable")

			foundEncodePayload := false
			foundGetDirectWriter := false
			for _, statement := range statements {

				if containsCall(statement, "EncodeActionPayloadBytesArena") ||
					containsCall(statement, "EncodeActionPayloadBytes0Arena") ||
					containsCall(statement, "EncodeActionPayloadBytes1Arena") ||
					containsCall(statement, "EncodeActionPayloadBytes2Arena") ||
					containsCall(statement, "EncodeActionPayloadBytes3Arena") ||
					containsCall(statement, "EncodeActionPayloadBytes4Arena") {
					foundEncodePayload = true
				}
				if containsCall(statement, "GetDirectWriter") {
					foundGetDirectWriter = true
				}
			}

			assert.True(t, foundEncodePayload, "Should generate EncodeActionPayloadBytesArena call (fixed-arity or variadic)")
			assert.True(t, foundGetDirectWriter, "Should generate GetDirectWriter call")
		})
	}
}

func TestEmitActionArgValue(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		argument    ast_domain.Expression
		wantArgType string
		wantPrereqs int
	}{
		{name: "string literal (static)", argument: &ast_domain.StringLiteral{Value: "test"}, wantArgType: "s", wantPrereqs: 0},
		{name: "integer literal (static)", argument: &ast_domain.IntegerLiteral{Value: 42}, wantArgType: "s", wantPrereqs: 0},
		{name: "float literal (static)", argument: &ast_domain.FloatLiteral{Value: 3.14}, wantArgType: "s", wantPrereqs: 0},
		{name: "boolean literal (static)", argument: &ast_domain.BooleanLiteral{Value: true}, wantArgType: "s", wantPrereqs: 0},
		{name: "identifier (dynamic)", argument: &ast_domain.Identifier{Name: "userId"}, wantArgType: "v", wantPrereqs: 0},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mockExpr := &mockExpressionEmitter{}
			ae := newAttributeEmitter(&emitter{}, mockExpr)

			argType, value, prereqs, diagnostics := ae.emitActionArgumentValue(tc.argument)

			assert.Equal(t, tc.wantArgType, argType)
			assert.NotNil(t, value)
			assert.Empty(t, diagnostics)

			if tc.wantPrereqs > 0 {
				assert.Len(t, prereqs, tc.wantPrereqs)
			}
		})
	}
}

func TestEmitStyleAttribute(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		staticStyle string
		hasDynamic  bool
		hasShow     bool
		wantStmts   int
	}{
		{name: "no style", staticStyle: "", hasDynamic: false, hasShow: false, wantStmts: 0},
		{name: "static only is a plan slot, not a writer", staticStyle: "color: red", hasDynamic: false, hasShow: false, wantStmts: 0},
		{name: "dynamic only", staticStyle: "", hasDynamic: true, hasShow: false, wantStmts: 2},
		{name: "static + dynamic", staticStyle: "color: red", hasDynamic: true, hasShow: false, wantStmts: 2},
		{name: "with p-show", staticStyle: "color: red", hasDynamic: false, hasShow: true, wantStmts: 3},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mockExpr := &mockExpressionEmitter{
				emitFunc: func(expression ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
					return cachedIdent("dynamicStyle"), nil, nil
				},
			}

			ae := newAttributeEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)

			node := createMockTemplateNode(ast_domain.NodeElement, "div", "")
			if tc.staticStyle != "" {
				node.Attributes = []ast_domain.HTMLAttribute{{Name: "style", Value: tc.staticStyle}}
			}
			if tc.hasDynamic {
				node.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
					Expression: &ast_domain.Identifier{Name: "dynamicStyles"},
				})
			}
			if tc.hasShow {
				node.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{
					Expression: &ast_domain.BooleanLiteral{Value: true},
				})
			}

			nodeVar := cachedIdent("node")
			statements, diagnostics := ae.emitStyleAttribute(nodeVar, materialised(t, node, optimisation.Input{}))

			assert.Empty(t, diagnostics)

			if tc.wantStmts > 0 {
				assert.GreaterOrEqual(t, len(statements), tc.wantStmts, "Expected at least %d statements", tc.wantStmts)
			}
			if !tc.hasDynamic && !tc.hasShow {
				assert.Empty(t, statements)
			}
		})
	}
}

func TestEmitStyleAttribute_TemplateLiteral(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		parts          []ast_domain.TemplateLiteralPart
		expectedHelper string
		mockParts      []goast.Expr
	}{
		{
			name: "3 parts - CSS variable",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "--gradient-colour: var("},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "colour"}},
				{IsLiteral: true, Literal: ")"},
			},
			expectedHelper: "BuildStyleStringBytes3Arena",
			mockParts: []goast.Expr{
				strLit("--gradient-colour: var("),
				cachedIdent("colour"),
				strLit(")"),
			},
		},
		{
			name: "4 parts - two properties",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "color: "},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "fg"}},
				{IsLiteral: true, Literal: "; background: "},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "bg"}},
			},
			expectedHelper: "BuildStyleStringBytes4Arena",
			mockParts: []goast.Expr{
				strLit("color: "),
				cachedIdent("fg"),
				strLit("; background: "),
				cachedIdent("bg"),
			},
		},
		{
			name: "2 parts - simple",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "color: "},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "colour"}},
			},
			expectedHelper: "BuildStyleStringBytes2Arena",
			mockParts: []goast.Expr{
				strLit("color: "),
				cachedIdent("colour"),
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			template := &ast_domain.TemplateLiteral{Parts: tc.parts}

			mockExpr := &mockExpressionEmitter{
				emitFunc: func(expression ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
					if identifier, ok := expression.(*ast_domain.Identifier); ok {
						return cachedIdent(identifier.Name), nil, nil
					}
					return cachedIdent("expr"), nil, nil
				},
				emitTemplateLiteralPartsFunc: func(_ *ast_domain.TemplateLiteral) ([]goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
					return tc.mockParts, nil, nil
				},
			}

			ae := newAttributeEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)

			node := createMockTemplateNode(ast_domain.NodeElement, "div", "")
			node.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{Expression: template})

			nodeVar := cachedIdent("node")
			statements, diagnostics := ae.emitStyleAttribute(nodeVar, materialised(t, node, optimisation.Input{}))

			assert.Empty(t, diagnostics)
			assert.GreaterOrEqual(t, len(statements), 2, "Expected at least 2 statements for dynamic style")

			var foundHelper bool
			for _, statement := range statements {
				if containsCall(statement, tc.expectedHelper) {
					foundHelper = true
					break
				}
			}
			assert.True(t, foundHelper, "Expected to find %s call in generated code", tc.expectedHelper)
		})
	}
}

func TestIsExpressionIntrinsicallySafe(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		expression ast_domain.Expression
		name       string
		want       bool
	}{

		{name: "string literal", expression: &ast_domain.StringLiteral{Value: "test"}, want: true},
		{name: "integer literal", expression: &ast_domain.IntegerLiteral{Value: 42}, want: true},
		{name: "boolean literal", expression: &ast_domain.BooleanLiteral{Value: true}, want: true},

		{name: "identifier (could be user input)", expression: &ast_domain.Identifier{Name: "userId"}, want: false},
		{name: "member expr (could be user data)", expression: &ast_domain.MemberExpression{Base: &ast_domain.Identifier{Name: "user"}, Property: &ast_domain.Identifier{Name: "id"}}, want: false},

		{
			name: "int literal + int literal",
			expression: &ast_domain.BinaryExpression{
				Operator: ast_domain.OpPlus,
				Left:     &ast_domain.IntegerLiteral{Value: 1},
				Right:    &ast_domain.IntegerLiteral{Value: 2},
			},
			want: true,
		},

		{
			name: "string literal + unsafe identifier (XSS risk)",
			expression: &ast_domain.BinaryExpression{
				Operator: ast_domain.OpPlus,
				Left:     &ast_domain.StringLiteral{Value: "prefix-"},
				Right: &ast_domain.Identifier{
					Name: "userId",
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{
						ResolvedType: &ast_domain.ResolvedTypeInfo{
							TypeExpression: cachedIdent("string"),
						},
						Stringability: int(inspector_dto.StringablePrimitive),
					},
				},
			},
			want: false,
		},

		{
			name: "fmt.Sprintf call (not in safe list)",
			expression: &ast_domain.CallExpression{
				Callee: &ast_domain.MemberExpression{
					Base:     &ast_domain.Identifier{Name: "fmt"},
					Property: &ast_domain.Identifier{Name: "Sprintf"},
				},
				Args: []ast_domain.Expression{
					&ast_domain.StringLiteral{Value: "%s"},
					&ast_domain.Identifier{Name: "value"},
				},
			},
			want: false,
		},

		{
			name: "strconv.Itoa call (in safe list)",
			expression: &ast_domain.CallExpression{
				Callee: &ast_domain.MemberExpression{
					Base:     &ast_domain.Identifier{Name: "strconv"},
					Property: &ast_domain.Identifier{Name: "Itoa"},
				},
				Args: []ast_domain.Expression{
					&ast_domain.IntegerLiteral{Value: 42},
				},
			},
			want: true,
		},

		{
			name: "strconv.FormatInt call (in safe list)",
			expression: &ast_domain.CallExpression{
				Callee: &ast_domain.MemberExpression{
					Base:     &ast_domain.Identifier{Name: "strconv"},
					Property: &ast_domain.Identifier{Name: "FormatInt"},
				},
				Args: []ast_domain.Expression{
					&ast_domain.IntegerLiteral{Value: 123},
					&ast_domain.IntegerLiteral{Value: 10},
				},
			},
			want: true,
		},

		{
			name: "string-typed identifier (unsafe - could contain user input)",
			expression: &ast_domain.Identifier{
				Name: "username",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: cachedIdent("string"),
					},
					Stringability: int(inspector_dto.StringablePrimitive),
				},
			},
			want: false,
		},

		{
			name: "rune-typed identifier (unsafe - could contain user input)",
			expression: &ast_domain.Identifier{
				Name: "char",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: cachedIdent("rune"),
					},
					Stringability: int(inspector_dto.StringablePrimitive),
				},
			},
			want: false,
		},

		{
			name: "int-typed identifier (safe primitive)",
			expression: &ast_domain.Identifier{
				Name: "count",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: cachedIdent("int"),
					},
					Stringability: int(inspector_dto.StringablePrimitive),
				},
			},
			want: true,
		},

		{
			name: "bool-typed identifier (safe primitive)",
			expression: &ast_domain.Identifier{
				Name: "isActive",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: cachedIdent("bool"),
					},
					Stringability: int(inspector_dto.StringablePrimitive),
				},
			},
			want: true,
		},

		{
			name: "unary negation of safe number",
			expression: &ast_domain.UnaryExpression{
				Operator: ast_domain.OpNeg,
				Right:    &ast_domain.IntegerLiteral{Value: 123},
			},
			want: true,
		},
		{
			name: "unary not of safe boolean",
			expression: &ast_domain.UnaryExpression{
				Operator: ast_domain.OpNot,
				Right:    &ast_domain.BooleanLiteral{Value: true},
			},
			want: true,
		},
		{
			name: "unary negation of unsafe string",
			expression: &ast_domain.UnaryExpression{
				Operator: ast_domain.OpNeg,
				Right: &ast_domain.Identifier{
					Name: "userInput",
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{
						ResolvedType: &ast_domain.ResolvedTypeInfo{
							TypeExpression: cachedIdent("string"),
						},
						Stringability: int(inspector_dto.StringablePrimitive),
					},
				},
			},
			want: false,
		},

		{
			name: "ternary with safe branches",
			expression: &ast_domain.TernaryExpression{
				Condition:  &ast_domain.BooleanLiteral{Value: true},
				Consequent: &ast_domain.IntegerLiteral{Value: 1},
				Alternate:  &ast_domain.IntegerLiteral{Value: 2},
			},
			want: true,
		},
		{
			name: "ternary with unsafe consequent",
			expression: &ast_domain.TernaryExpression{
				Condition: &ast_domain.BooleanLiteral{Value: true},
				Consequent: &ast_domain.Identifier{
					Name: "userInput",
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{
						ResolvedType: &ast_domain.ResolvedTypeInfo{
							TypeExpression: cachedIdent("string"),
						},
						Stringability: int(inspector_dto.StringablePrimitive),
					},
				},
				Alternate: &ast_domain.IntegerLiteral{},
			},
			want: false,
		},
		{
			name: "ternary with unsafe alternate",
			expression: &ast_domain.TernaryExpression{
				Condition:  &ast_domain.BooleanLiteral{Value: true},
				Consequent: &ast_domain.IntegerLiteral{Value: 1},
				Alternate: &ast_domain.Identifier{
					Name: "userInput",
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{
						ResolvedType: &ast_domain.ResolvedTypeInfo{
							TypeExpression: cachedIdent("string"),
						},
						Stringability: int(inspector_dto.StringablePrimitive),
					},
				},
			},
			want: false,
		},

		{
			name: "template literal with safe parts",
			expression: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: "prefix-"},
					{
						IsLiteral: false,
						Expression: &ast_domain.Identifier{
							Name: "count",
							GoAnnotations: &ast_domain.GoGeneratorAnnotation{
								ResolvedType: &ast_domain.ResolvedTypeInfo{
									TypeExpression: cachedIdent("int"),
								},
								Stringability: int(inspector_dto.StringablePrimitive),
							},
						},
					},
					{IsLiteral: true, Literal: "-suffix"},
				},
			},
			want: true,
		},
		{
			name: "template literal with unsafe part",
			expression: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: "prefix-"},
					{
						IsLiteral: false,
						Expression: &ast_domain.Identifier{
							Name: "userInput",
							GoAnnotations: &ast_domain.GoGeneratorAnnotation{
								ResolvedType: &ast_domain.ResolvedTypeInfo{
									TypeExpression: cachedIdent("string"),
								},
								Stringability: int(inspector_dto.StringablePrimitive),
							},
						},
					},
				},
			},
			want: false,
		},

		{name: "nil expression", expression: nil, want: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := isExpressionIntrinsicallySafe(tc.expression)

			assert.Equal(t, tc.want, got, "Safety detection for %s", tc.name)
		})
	}
}

func containsHelperCall(statement goast.Stmt, helperName string) bool {
	var found bool
	goast.Inspect(statement, func(n goast.Node) bool {
		if call, ok := n.(*goast.CallExpr); ok {
			if selectorExpression, ok := call.Fun.(*goast.SelectorExpr); ok {
				if pkg, ok := selectorExpression.X.(*goast.Ident); ok && pkg.Name == "pikoruntime" {
					if selectorExpression.Sel.Name == helperName {
						found = true
						return false
					}
				}
			}
		}
		return true
	})
	return found
}

func containsCall(statement goast.Stmt, functionName string) bool {
	var found bool
	goast.Inspect(statement, func(n goast.Node) bool {
		if call, ok := n.(*goast.CallExpr); ok {
			if selectorExpression, ok := call.Fun.(*goast.SelectorExpr); ok {
				if selectorExpression.Sel.Name == functionName {
					found = true
					return false
				}
			}
			if identifier, ok := call.Fun.(*goast.Ident); ok {
				if identifier.Name == functionName {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

func TestSelectBuildClassBytesHelper(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		want      string
		partCount int
	}{
		{name: "partCount 2 returns fixed-arity 2", partCount: 2, want: "BuildClassBytes2Arena"},
		{name: "partCount 4 returns fixed-arity 4", partCount: 4, want: "BuildClassBytes4Arena"},
		{name: "partCount 6 returns fixed-arity 6", partCount: 6, want: "BuildClassBytes6Arena"},
		{name: "partCount 8 returns fixed-arity 8", partCount: 8, want: "BuildClassBytes8Arena"},
		{name: "partCount 1 falls back to variadic", partCount: 1, want: "BuildClassBytesVArena"},
		{name: "partCount 3 falls back to variadic", partCount: 3, want: "BuildClassBytesVArena"},
		{name: "partCount 10 falls back to variadic", partCount: 10, want: "BuildClassBytesVArena"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := selectBuildClassBytesHelper(tc.partCount)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestSelectActionEncoderFunc(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		want     string
		argCount int
	}{
		{name: "argCount 0 returns fixed-arity 0", argCount: 0, want: "EncodeActionPayloadBytes0Arena"},
		{name: "argCount 1 returns fixed-arity 1", argCount: 1, want: "EncodeActionPayloadBytes1Arena"},
		{name: "argCount 2 returns fixed-arity 2", argCount: 2, want: "EncodeActionPayloadBytes2Arena"},
		{name: "argCount 3 returns fixed-arity 3", argCount: 3, want: "EncodeActionPayloadBytes3Arena"},
		{name: "argCount 4 returns fixed-arity 4", argCount: 4, want: "EncodeActionPayloadBytes4Arena"},
		{name: "argCount 5 falls back to variadic", argCount: 5, want: "EncodeActionPayloadBytesArena"},
		{name: "argCount 10 falls back to variadic", argCount: 10, want: "EncodeActionPayloadBytesArena"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := selectActionEncoderFunc(tc.argCount)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestEmitDynamicOnlyClassWriter(t *testing.T) {
	t.Parallel()

	t.Run("TemplateLiteral expression produces BuildClassBytesNArena call", func(t *testing.T) {
		t.Parallel()

		mockParts := []goast.Expr{
			strLit("cls1"),
			strLit("cls2"),
		}

		mockExpr := &mockExpressionEmitter{
			emitTemplateLiteralPartsFunc: func(_ *ast_domain.TemplateLiteral) ([]goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
				return mockParts, nil, nil
			},
		}

		ae := newAttributeEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)

		template := &ast_domain.TemplateLiteral{
			Parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "cls1"},
				{IsLiteral: false, Expression: &ast_domain.StringLiteral{Value: "cls2"}},
			},
		}

		nodeVar := cachedIdent("node")
		statements, diagnostics := ae.emitDynamicOnlyClassWriter(nodeVar, template)

		assert.Empty(t, diagnostics)
		assert.NotEmpty(t, statements, "Should generate statements for template literal class")

		foundHelper := false
		for _, statement := range statements {
			if containsHelperCall(statement, "BuildClassBytes2Arena") {
				foundHelper = true
				break
			}
		}
		assert.True(t, foundHelper, "Should call BuildClassBytes2Arena for 2 parts")
	})

	t.Run("regular Identifier expression produces helper call", func(t *testing.T) {
		t.Parallel()

		mockExpr := &mockExpressionEmitter{
			emitFunc: func(expression ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
				return cachedIdent("dynClass"), nil, nil
			},
		}

		ae := newAttributeEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)

		identifier := &ast_domain.Identifier{
			Name:          "dynClass",
			GoAnnotations: createMockAnnotation("string", inspector_dto.StringablePrimitive),
		}

		nodeVar := cachedIdent("node")
		statements, diagnostics := ae.emitDynamicOnlyClassWriter(nodeVar, identifier)

		assert.Empty(t, diagnostics)
		assert.NotEmpty(t, statements, "Should generate statements for identifier class")

		foundHelper := false
		for _, statement := range statements {
			if containsHelperCall(statement, "ClassesFromStringBytesArena") {
				foundHelper = true
				break
			}
		}
		assert.True(t, foundHelper, "Should call ClassesFromStringBytesArena for string-typed identifier")
	})
}

func TestEmitMergedClassWriter(t *testing.T) {
	t.Parallel()

	t.Run("TemplateLiteral with static prefix produces BuildClassBytesNArena", func(t *testing.T) {
		t.Parallel()

		mockParts := []goast.Expr{
			strLit("cls1"),
			strLit("cls2"),
		}

		mockExpr := &mockExpressionEmitter{
			emitTemplateLiteralPartsFunc: func(_ *ast_domain.TemplateLiteral) ([]goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
				return mockParts, nil, nil
			},
		}

		ae := newAttributeEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)

		template := &ast_domain.TemplateLiteral{
			Parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "cls1"},
				{IsLiteral: false, Expression: &ast_domain.StringLiteral{Value: "cls2"}},
			},
		}

		nodeVar := cachedIdent("node")

		statements, diagnostics := ae.emitMergedClassWriter(nodeVar, "base", template)

		assert.Empty(t, diagnostics)
		assert.NotEmpty(t, statements, "Should generate statements for merged class")

		foundHelper := false
		for _, statement := range statements {
			if containsHelperCall(statement, "BuildClassBytes4Arena") {
				foundHelper = true
				break
			}
		}
		assert.True(t, foundHelper, "Should call BuildClassBytes4Arena for 4 total parts (static + space + 2 dynamic)")
	})

	t.Run("regular expression produces MergeClassesBytesArena call", func(t *testing.T) {
		t.Parallel()

		mockExpr := &mockExpressionEmitter{
			emitFunc: func(expression ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
				return cachedIdent("dynClass"), nil, nil
			},
		}

		ae := newAttributeEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)

		identifier := &ast_domain.Identifier{
			Name:          "dynClass",
			GoAnnotations: createMockAnnotation("map[string]bool", inspector_dto.StringablePrimitive),
		}

		nodeVar := cachedIdent("node")
		statements, diagnostics := ae.emitMergedClassWriter(nodeVar, "base", identifier)

		assert.Empty(t, diagnostics)
		assert.NotEmpty(t, statements, "Should generate statements for merged class with regular expression")

		foundHelper := false
		for _, statement := range statements {
			if containsHelperCall(statement, "MergeClassesBytesArena") {
				foundHelper = true
				break
			}
		}
		assert.True(t, foundHelper, "Should call MergeClassesBytesArena for non-template-literal expression")
	})
}

func TestEmitNonBooleanDynamicAttribute(t *testing.T) {
	t.Parallel()

	t.Run("asset src on piko:img delegates to asset handler", func(t *testing.T) {
		t.Parallel()

		mockExpr := &mockExpressionEmitter{
			emitFunc: func(expression ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
				return cachedIdent("imagePath"), nil, nil
			},
		}
		ae := newAttributeEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)

		dynAttr := &ast_domain.DynamicAttribute{
			Name:          "src",
			Expression:    &ast_domain.Identifier{Name: "imgSrc"},
			GoAnnotations: createMockAnnotation("string", inspector_dto.StringablePrimitive),
		}

		nodeVar := cachedIdent("node")
		statements, diagnostics := ae.emitNonBooleanDynamicAttribute(nodeVar, dynAttr, "piko:img")

		assert.NotEmpty(t, statements, "Asset src attribute should produce statements")
		assert.Empty(t, diagnostics)

		foundResolve := false
		for _, statement := range statements {
			if containsCall(statement, "ResolveModulePath") {
				foundResolve = true
				break
			}
		}
		assert.True(t, foundResolve, "Should generate ResolveModulePath call for asset src attribute")
	})

	t.Run("standard attribute generates writer statements", func(t *testing.T) {
		t.Parallel()

		mockExpr := &mockExpressionEmitter{
			emitFunc: func(expression ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
				return cachedIdent("titleValue"), nil, nil
			},
		}
		ae := newAttributeEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)

		dynAttr := &ast_domain.DynamicAttribute{
			Name:          "title",
			Expression:    &ast_domain.Identifier{Name: "titleVar"},
			GoAnnotations: createMockAnnotation("string", inspector_dto.StringablePrimitive),
		}

		nodeVar := cachedIdent("node")
		statements, diagnostics := ae.emitNonBooleanDynamicAttribute(nodeVar, dynAttr, "div")

		assert.NotEmpty(t, statements, "Standard attribute should produce statements")
		assert.Empty(t, diagnostics)

		foundGetDW := false
		for _, statement := range statements {
			if containsCall(statement, "GetDirectWriter") {
				foundGetDW = true
				break
			}
		}
		assert.True(t, foundGetDW, "Should generate GetDirectWriter call for standard attribute")

		foundSetName := false
		for _, statement := range statements {
			if containsCall(statement, "SetName") {
				foundSetName = true
				break
			}
		}
		assert.True(t, foundSetName, "Should generate SetName call for standard attribute")
	})
}

func containsStringLiteral(statement goast.Stmt, value string) bool {
	found := false
	goast.Inspect(statement, func(n goast.Node) bool {
		if lit, ok := n.(*goast.BasicLit); ok {
			if lit.Value == `"`+value+`"` {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func TestGetSourcePath(t *testing.T) {
	t.Parallel()

	t.Run("nil GoAnnotations returns empty string", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		ne := requireNodeEmitter(t, em)
		ae := requireAttributeEmitter(t, ne)

		result := ae.getSourcePath(nil)
		assert.Equal(t, "", result)
	})

	t.Run("nil OriginalSourcePath returns empty string", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		ne := requireNodeEmitter(t, em)
		ae := requireAttributeEmitter(t, ne)

		ann := &ast_domain.GoGeneratorAnnotation{}

		result := ae.getSourcePath(ann)
		assert.Equal(t, "", result)
	})

	t.Run("valid OriginalSourcePath returns computed relative path", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.config.BaseDir = "/project"
		ne := requireNodeEmitter(t, em)
		ae := requireAttributeEmitter(t, ne)

		srcPath := "/project/components/card.pk"
		ann := &ast_domain.GoGeneratorAnnotation{
			OriginalSourcePath: &srcPath,
		}

		result := ae.getSourcePath(ann)
		assert.Equal(t, "components/card.pk", result)
	})
}
