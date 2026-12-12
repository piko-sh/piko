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

package annotator_domain

import (
	"fmt"
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestKeyAnalyser_AnalyseAndSetEffectiveKey(t *testing.T) {
	t.Run("NodeWithoutPFor", func(t *testing.T) {
		analyser := newKeyAnalyser(nil)
		ctx := createTestAnalysisContext()
		node := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
		}

		analyser.AnalyseAndSetEffectiveKey(t.Context(), node, nil, ctx, 0)

		if node.GoAnnotations != nil {
			assert.Nil(t, node.GoAnnotations.EffectiveKeyExpression, "Expected no EffectiveKeyExpression for node without p-for")
		}
	})

	t.Run("NodeWithExplicitPKey", func(t *testing.T) {
		analyser := newKeyAnalyser(nil)
		ctx := createTestAnalysisContext()
		node := (&ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
		}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
			Type:          ast_domain.DirectiveFor,
			RawExpression: "item in items",
		}).SetDirective(ast_domain.DirectiveKey, &ast_domain.Directive{
			Type:          ast_domain.DirectiveKey,
			RawExpression: "item.id",
		})

		analyser.AnalyseAndSetEffectiveKey(t.Context(), node, nil, ctx, 0)

		if node.GoAnnotations != nil {
			assert.Nil(t, node.GoAnnotations.EffectiveKeyExpression, "Expected no EffectiveKeyExpression when p-key is provided")
		}
	})

	t.Run("InvalidForExpression", func(t *testing.T) {
		analyser := newKeyAnalyser(nil)
		ctx := createTestAnalysisContext()
		node := (&ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
		}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
			Type:          ast_domain.DirectiveFor,
			RawExpression: "invalid",
			Expression: &ast_domain.Identifier{
				Name: "invalid",
			},
		})

		analyser.AnalyseAndSetEffectiveKey(t.Context(), node, nil, ctx, 0)
	})

	t.Run("ForExpressionWithoutAnnotation", func(t *testing.T) {
		analyser := newKeyAnalyser(nil)
		ctx := createTestAnalysisContext()
		node := (&ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
			Key:      &ast_domain.StringLiteral{Value: "r.0"},
		}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
			Type:          ast_domain.DirectiveFor,
			RawExpression: "item in items",
			Expression: &ast_domain.ForInExpression{
				ItemVariable: &ast_domain.Identifier{Name: "item"},
				Collection:   &ast_domain.Identifier{Name: "items"},
			},
		})

		analyser.AnalyseAndSetEffectiveKey(t.Context(), node, nil, ctx, 0)

		if node.GoAnnotations != nil {
			assert.Nil(t, node.GoAnnotations.EffectiveKeyExpression, "Expected no EffectiveKeyExpression when collection has no annotation")
		}
	})

	t.Run("ForExpressionWithoutResolvedType", func(t *testing.T) {
		analyser := newKeyAnalyser(nil)
		ctx := createTestAnalysisContext()
		collectionExpr := &ast_domain.Identifier{Name: "items"}
		collectionExpr.GoAnnotations = &ast_domain.GoGeneratorAnnotation{}
		node := (&ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
			Key:      &ast_domain.StringLiteral{Value: "r.0"},
		}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
			Type:          ast_domain.DirectiveFor,
			RawExpression: "item in items",
			Expression: &ast_domain.ForInExpression{
				ItemVariable: &ast_domain.Identifier{Name: "item"},
				Collection:   collectionExpr,
			},
		})

		analyser.AnalyseAndSetEffectiveKey(t.Context(), node, nil, ctx, 0)

		if node.GoAnnotations != nil {
			assert.Nil(t, node.GoAnnotations.EffectiveKeyExpression, "Expected no EffectiveKeyExpression when collection has no resolved type")
		}
	})
}

func TestKeyAnalyser_extractChildPositionFromKey(t *testing.T) {
	tests := []struct {
		keyExpr         ast_domain.Expression
		name            string
		expectedLiteral string
		expectedParts   int
	}{
		{
			name:          "nil expression",
			keyExpr:       nil,
			expectedParts: 0,
		},
		{
			name: "template literal with colon pattern",
			keyExpr: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: "r.0:0:"},
					{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "row"}},
					{IsLiteral: true, Literal: ":0."},
					{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "cell"}},
				},
			},
			expectedParts:   1,
			expectedLiteral: ":0.",
		},
		{
			name: "template literal with single colon",
			keyExpr: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: "prefix."},
					{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "item"}},
					{IsLiteral: true, Literal: ":1."},
				},
			},
			expectedParts:   1,
			expectedLiteral: ":1.",
		},
		{
			name: "template literal with multiple colons - extracts last",
			keyExpr: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: "r:0:"},
					{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "x"}},
					{IsLiteral: true, Literal: ":2:3."},
				},
			},
			expectedParts:   1,
			expectedLiteral: ":3.",
		},
		{
			name: "template literal with no colon",
			keyExpr: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: "prefix."},
					{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "item"}},
					{IsLiteral: true, Literal: ".suffix"},
				},
			},
			expectedParts: 0,
		},
		{
			name:          "string literal - not a template",
			keyExpr:       &ast_domain.StringLiteral{Value: "r.0:0:"},
			expectedParts: 0,
		},
		{
			name:          "identifier - not a template",
			keyExpr:       &ast_domain.Identifier{Name: "item"},
			expectedParts: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			analyser := newKeyAnalyser(nil)
			parts := analyser.extractChildPositionFromKey(tt.keyExpr)

			require.Len(t, parts, tt.expectedParts)
			if tt.expectedParts > 0 && parts[0].IsLiteral {
				assert.Equal(t, tt.expectedLiteral, parts[0].Literal)
			}
		})
	}
}

func TestKeyAnalyser_extractPathPartsForNestedLoop(t *testing.T) {
	tests := []struct {
		keyExpr       ast_domain.Expression
		validateParts func(*testing.T, []ast_domain.TemplateLiteralPart)
		name          string
		expectedParts int
	}{
		{
			name:          "nil expression",
			keyExpr:       nil,
			expectedParts: 0,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.Nil(t, parts, "Expected nil parts for nil expression")
			},
		},
		{
			name:          "string literal",
			keyExpr:       &ast_domain.StringLiteral{Value: "r.0:0:"},
			expectedParts: 1,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.True(t, parts[0].IsLiteral)
				assert.Equal(t, "r.0:0:", parts[0].Literal)
			},
		},
		{
			name: "template literal with mixed parts",
			keyExpr: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: "r.0:"},
					{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "__pikoLoopIdx"}},
				},
			},
			expectedParts: 2,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.True(t, parts[0].IsLiteral)
				assert.Equal(t, "r.0:", parts[0].Literal)
				assert.False(t, parts[1].IsLiteral, "Expected non-literal part for index variable")
			},
		},
		{
			name: "template literal with empty parts",
			keyExpr: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{},
			},
			expectedParts: 0,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.Empty(t, parts)
			},
		},
		{
			name: "template literal with only literals",
			keyExpr: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: "r."},
					{IsLiteral: true, Literal: "0:"},
					{IsLiteral: true, Literal: "1."},
				},
			},
			expectedParts: 3,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				for i, part := range parts {
					assert.True(t, part.IsLiteral, "Expected all parts to be literal, part %d is not", i)
				}
			},
		},
		{
			name: "template literal with only expressions",
			keyExpr: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "__pikoLoopIdx"}},
					{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "__pikoLoopIdx2"}},
				},
			},
			expectedParts: 2,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				for i, part := range parts {
					assert.False(t, part.IsLiteral, "Expected all parts to be expressions, part %d is literal", i)
				}
			},
		},
		{
			name:          "identifier expression",
			keyExpr:       &ast_domain.Identifier{Name: "__pikoLoopIdx"},
			expectedParts: 1,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.False(t, parts[0].IsLiteral, "Expected non-literal part for identifier")
			},
		},
		{
			name: "complex expression (binary)",
			keyExpr: &ast_domain.BinaryExpression{
				Left:     &ast_domain.Identifier{Name: "a"},
				Operator: ast_domain.OpPlus,
				Right:    &ast_domain.Identifier{Name: "b"},
			},
			expectedParts: 1,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.False(t, parts[0].IsLiteral, "Expected non-literal part for complex expression")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			analyser := newKeyAnalyser(nil)
			parts := analyser.extractPathPartsForNestedLoop(tt.keyExpr)

			if tt.expectedParts > 0 || parts != nil {
				require.Len(t, parts, tt.expectedParts)
			}

			if tt.validateParts != nil {
				tt.validateParts(t, parts)
			}
		})
	}
}

func TestKeyAnalyser_extractPathPartsFromKey(t *testing.T) {
	tests := []struct {
		keyExpr       ast_domain.Expression
		validateParts func(*testing.T, []ast_domain.TemplateLiteralPart)
		name          string
		expectedParts int
		expectNil     bool
	}{
		{
			name:      "nil expression",
			keyExpr:   nil,
			expectNil: true,
		},
		{
			name:          "pure string literal",
			keyExpr:       &ast_domain.StringLiteral{Value: "r.0:0:"},
			expectedParts: 1,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.True(t, parts[0].IsLiteral)
				assert.Equal(t, "r.0:0:", parts[0].Literal)
			},
		},
		{
			name: "template literal with variable - strips last variable",
			keyExpr: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: "r.0:"},
					{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "item"}},
				},
			},
			expectedParts: 1,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.True(t, parts[0].IsLiteral)
				assert.Equal(t, "r.0:", parts[0].Literal)
			},
		},
		{
			name:      "identifier only - no path",
			keyExpr:   &ast_domain.Identifier{Name: "item"},
			expectNil: true,
		},
		{
			name: "template literal with all literals - keeps all",
			keyExpr: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: "r."},
					{IsLiteral: true, Literal: "0:"},
				},
			},
			expectedParts: 2,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				for _, part := range parts {
					assert.True(t, part.IsLiteral, "Expected all parts to be literal")
				}
			},
		},
		{
			name: "template literal with multiple variables - strips only last",
			keyExpr: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: "r."},
					{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "__pikoLoopIdx"}},
					{IsLiteral: true, Literal: ":0."},
					{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "item"}},
				},
			},
			expectedParts: 3,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {

				require.Len(t, parts, 3)
			},
		},
		{
			name: "template literal empty parts",
			keyExpr: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{},
			},
			expectNil: true,
		},
		{
			name: "complex expression - treated as opaque",
			keyExpr: &ast_domain.BinaryExpression{
				Left:     &ast_domain.Identifier{Name: "a"},
				Operator: ast_domain.OpPlus,
				Right:    &ast_domain.Identifier{Name: "b"},
			},
			expectedParts: 1,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.False(t, parts[0].IsLiteral, "Expected non-literal part for complex expression")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			analyser := newKeyAnalyser(nil)
			parts := analyser.extractPathPartsFromKey(tt.keyExpr)

			if tt.expectNil {
				assert.Nil(t, parts, "Expected nil parts, got %d parts", len(parts))
				return
			}

			require.Len(t, parts, tt.expectedParts)

			if tt.validateParts != nil {
				tt.validateParts(t, parts)
			}
		})
	}
}

func TestKeyAnalyser_replaceItemVariablesWithIndexVariables(t *testing.T) {
	tests := []struct {
		setupContext  func(*AnalysisContext)
		validateParts func(*testing.T, []ast_domain.TemplateLiteralPart)
		name          string
		parts         []ast_domain.TemplateLiteralPart
		expectedParts int
	}{
		{
			name:          "empty parts",
			parts:         []ast_domain.TemplateLiteralPart{},
			expectedParts: 0,
		},
		{
			name: "literal parts only - all kept",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r.0:"},
				{IsLiteral: true, Literal: "0:"},
			},
			expectedParts: 2,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				for i, part := range parts {
					assert.True(t, part.IsLiteral, "Expected part %d to be literal", i)
				}
			},
		},
		{
			name: "item variable filtered out",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r.0:"},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "item"}},
			},
			expectedParts: 1,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.True(t, parts[0].IsLiteral, "Expected remaining part to be literal")
			},
		},
		{
			name: "index variable kept with annotation from symbol table",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r.0:"},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "__pikoLoopIdx"}},
			},
			setupContext: func(ctx *AnalysisContext) {
				ctx.Symbols.Define(Symbol{
					Name:           "__pikoLoopIdx",
					CodeGenVarName: "__pikoLoopIdx",
					TypeInfo: &ast_domain.ResolvedTypeInfo{
						TypeExpression: goast.NewIdent("int"),
					},
				})
			},
			expectedParts: 2,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.False(t, parts[1].IsLiteral, "Expected index variable part to be non-literal")
				identifier, ok := parts[1].Expression.(*ast_domain.Identifier)
				require.True(t, ok, "Expected identifier expression")
				require.NotNil(t, identifier.GoAnnotations, "Expected GoAnnotations to be set from symbol table")
				assert.Equal(t, int(inspector_dto.StringablePrimitive), identifier.GoAnnotations.Stringability,
					"Expected the int loop index to be primitive stringable")
			},
		},
		{
			name: "index variable kept even without symbol table entry",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r.0:"},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "__pikoLoopIdx"}},
			},
			expectedParts: 2,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.False(t, parts[1].IsLiteral, "Expected index variable part to be non-literal")
			},
		},
		{
			name: "multiple item variables filtered",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r."},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "row"}},
				{IsLiteral: true, Literal: ":0."},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "cell"}},
			},
			expectedParts: 2,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				for _, part := range parts {
					assert.True(t, part.IsLiteral, "Expected only literal parts after filtering item variables")
				}
			},
		},
		{
			name: "mixed: literals, index variables, item variables",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r."},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "__pikoLoopIdx"}},
				{IsLiteral: true, Literal: ":0."},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "item"}},
			},
			setupContext: func(ctx *AnalysisContext) {
				ctx.Symbols.Define(Symbol{
					Name:           "__pikoLoopIdx",
					CodeGenVarName: "__pikoLoopIdx",
					TypeInfo: &ast_domain.ResolvedTypeInfo{
						TypeExpression: goast.NewIdent("int"),
					},
				})
			},
			expectedParts: 3,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.True(t, parts[0].IsLiteral, "Expected first part to be literal")
				assert.False(t, parts[1].IsLiteral, "Expected second part to be index variable (non-literal)")
				assert.True(t, parts[2].IsLiteral, "Expected third part to be literal")
			},
		},
		{
			name: "non-identifier expression kept",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r."},
				{IsLiteral: false, Expression: &ast_domain.BinaryExpression{
					Left:     &ast_domain.Identifier{Name: "a"},
					Operator: ast_domain.OpPlus,
					Right:    &ast_domain.Identifier{Name: "b"},
				}},
			},
			expectedParts: 2,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.False(t, parts[1].IsLiteral, "Expected non-literal part for complex expression")
			},
		},
		{
			name: "multiple index variables with different suffixes",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "__pikoLoopIdx"}},
				{IsLiteral: true, Literal: "."},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "__pikoLoopIdx2"}},
			},
			setupContext: func(ctx *AnalysisContext) {
				ctx.Symbols.Define(Symbol{
					Name:           "__pikoLoopIdx",
					CodeGenVarName: "__pikoLoopIdx",
					TypeInfo: &ast_domain.ResolvedTypeInfo{
						TypeExpression: goast.NewIdent("int"),
					},
				})
				ctx.Symbols.Define(Symbol{
					Name:           "__pikoLoopIdx2",
					CodeGenVarName: "__pikoLoopIdx2",
					TypeInfo: &ast_domain.ResolvedTypeInfo{
						TypeExpression: goast.NewIdent("int"),
					},
				})
			},
			expectedParts: 3,
			validateParts: func(t *testing.T, parts []ast_domain.TemplateLiteralPart) {
				assert.False(t, parts[0].IsLiteral, "Expected index variables to be kept")
				assert.False(t, parts[2].IsLiteral, "Expected index variables to be kept")
				assert.True(t, parts[1].IsLiteral, "Expected middle part to be literal")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			analyser := newKeyAnalyser(nil)
			ctx := createTestAnalysisContext()
			if tt.setupContext != nil {
				tt.setupContext(ctx)
			}

			result := analyser.replaceItemVariablesWithIndexVariables(tt.parts, ctx)

			require.Len(t, result, tt.expectedParts)

			if tt.validateParts != nil {
				tt.validateParts(t, result)
			}
		})
	}
}

func TestKeyAnalyser_buildExpressionFromParts(t *testing.T) {
	tests := []struct {
		validateResult func(*testing.T, ast_domain.Expression)
		name           string
		expectedType   string
		parts          []ast_domain.TemplateLiteralPart
	}{
		{
			name:         "empty parts - returns empty string literal",
			parts:        []ast_domain.TemplateLiteralPart{},
			expectedType: "*ast_domain.StringLiteral",
			validateResult: func(t *testing.T, expression ast_domain.Expression) {
				strLit, ok := expression.(*ast_domain.StringLiteral)
				require.True(t, ok, "Expected StringLiteral, got %T", expression)
				assert.Equal(t, "", strLit.Value)
			},
		},
		{
			name: "only literals - merges into single string literal",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r."},
				{IsLiteral: true, Literal: "0:"},
				{IsLiteral: true, Literal: "1."},
			},
			expectedType: "*ast_domain.StringLiteral",
			validateResult: func(t *testing.T, expression ast_domain.Expression) {
				strLit, ok := expression.(*ast_domain.StringLiteral)
				require.True(t, ok, "Expected StringLiteral, got %T", expression)
				assert.Equal(t, "r.0:1.", strLit.Value)
			},
		},
		{
			name: "single literal - returns string literal",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "static"},
			},
			expectedType: "*ast_domain.StringLiteral",
			validateResult: func(t *testing.T, expression ast_domain.Expression) {
				strLit, ok := expression.(*ast_domain.StringLiteral)
				require.True(t, ok, "Expected StringLiteral, got %T", expression)
				assert.Equal(t, "static", strLit.Value)
			},
		},
		{
			name: "single dynamic part - returns expression directly",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "__pikoLoopIdx"}},
			},
			expectedType: "*ast_domain.Identifier",
			validateResult: func(t *testing.T, expression ast_domain.Expression) {
				identifier, ok := expression.(*ast_domain.Identifier)
				require.True(t, ok, "Expected Identifier, got %T", expression)
				assert.Equal(t, "__pikoLoopIdx", identifier.Name)
			},
		},
		{
			name: "mixed literal and dynamic - creates template literal",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r.0:"},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "__pikoLoopIdx"}},
			},
			expectedType: "*ast_domain.TemplateLiteral",
			validateResult: func(t *testing.T, expression ast_domain.Expression) {
				templ, ok := expression.(*ast_domain.TemplateLiteral)
				require.True(t, ok, "Expected TemplateLiteral, got %T", expression)
				assert.Len(t, templ.Parts, 2)
			},
		},
		{
			name: "consecutive literals merged - creates template literal",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "a"},
				{IsLiteral: true, Literal: "b"},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "x"}},
				{IsLiteral: true, Literal: "c"},
				{IsLiteral: true, Literal: "d"},
			},
			expectedType: "*ast_domain.TemplateLiteral",
			validateResult: func(t *testing.T, expression ast_domain.Expression) {
				templ, ok := expression.(*ast_domain.TemplateLiteral)
				require.True(t, ok, "Expected TemplateLiteral, got %T", expression)

				assert.Len(t, templ.Parts, 3)
				assert.True(t, templ.Parts[0].IsLiteral)
				assert.Equal(t, "ab", templ.Parts[0].Literal)
				assert.True(t, templ.Parts[2].IsLiteral)
				assert.Equal(t, "cd", templ.Parts[2].Literal)
			},
		},
		{
			name: "multiple dynamic parts - creates template literal",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "a"}},
				{IsLiteral: true, Literal: "."},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "b"}},
			},
			expectedType: "*ast_domain.TemplateLiteral",
			validateResult: func(t *testing.T, expression ast_domain.Expression) {
				templ, ok := expression.(*ast_domain.TemplateLiteral)
				require.True(t, ok, "Expected TemplateLiteral, got %T", expression)
				assert.Len(t, templ.Parts, 3)
			},
		},
		{
			name: "dynamic followed by literal - creates template literal",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "index"}},
				{IsLiteral: true, Literal: ".suffix"},
			},
			expectedType: "*ast_domain.TemplateLiteral",
			validateResult: func(t *testing.T, expression ast_domain.Expression) {
				templ, ok := expression.(*ast_domain.TemplateLiteral)
				require.True(t, ok, "Expected TemplateLiteral, got %T", expression)
				assert.Len(t, templ.Parts, 2)
			},
		},
		{
			name: "complex expression as dynamic part",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "prefix."},
				{IsLiteral: false, Expression: &ast_domain.BinaryExpression{
					Left:     &ast_domain.Identifier{Name: "a"},
					Operator: ast_domain.OpPlus,
					Right:    &ast_domain.Identifier{Name: "b"},
				}},
			},
			expectedType: "*ast_domain.TemplateLiteral",
			validateResult: func(t *testing.T, expression ast_domain.Expression) {
				templ, ok := expression.(*ast_domain.TemplateLiteral)
				require.True(t, ok, "Expected TemplateLiteral, got %T", expression)
				assert.Len(t, templ.Parts, 2)
				_, ok = templ.Parts[1].Expression.(*ast_domain.BinaryExpression)
				assert.True(t, ok, "Expected second part to contain BinaryExpr")
			},
		},
		{
			name: "empty literals filtered out during merge",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: ""},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "x"}},
				{IsLiteral: true, Literal: ""},
			},
			expectedType: "*ast_domain.Identifier",
			validateResult: func(t *testing.T, expression ast_domain.Expression) {

				identifier, ok := expression.(*ast_domain.Identifier)
				require.True(t, ok, "Expected Identifier after empty literal filtering, got %T", expression)
				assert.Equal(t, "x", identifier.Name)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			analyser := newKeyAnalyser(nil)
			loc := ast_domain.Location{Line: 1, Column: 1}

			expression := analyser.buildExpressionFromParts(tt.parts, loc)

			require.NotNil(t, expression, "Expected non-nil expression")

			actualType := fmt.Sprintf("%T", expression)
			assert.Equal(t, tt.expectedType, actualType)

			if tt.validateResult != nil {
				tt.validateResult(t, expression)
			}
		})
	}
}

func createTestAnalysisContext() *AnalysisContext {
	return &AnalysisContext{
		Symbols:                  NewSymbolTable(nil),
		Diagnostics:              new([]*ast_domain.Diagnostic),
		CurrentGoFullPackagePath: "test/package",
		CurrentGoPackageName:     "test",
		CurrentGoSourcePath:      "/test/file.go",
		SFCSourcePath:            "/test/file.phtml",
	}
}

func TestNeedsDotSeparator(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		parts    []ast_domain.TemplateLiteralPart
		expected bool
	}{
		{
			name:     "empty parts returns true",
			parts:    []ast_domain.TemplateLiteralPart{},
			expected: true,
		},
		{
			name: "last part is non-literal returns true",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r.0:"},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "index"}},
			},
			expected: true,
		},
		{
			name: "last part is literal ending with dot returns false",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r.0."},
			},
			expected: false,
		},
		{
			name: "last part is literal not ending with dot returns true",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r.0:"},
			},
			expected: true,
		},
		{
			name: "single literal with just a dot returns false",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "."},
			},
			expected: false,
		},
		{
			name: "single literal empty string returns true",
			parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: ""},
			},
			expected: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result := needsDotSeparator(tc.parts)

			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestCloneIdentifier(t *testing.T) {
	t.Parallel()

	t.Run("nil returns nil", func(t *testing.T) {
		t.Parallel()

		result := cloneIdentifier(nil)

		assert.Nil(t, result)
	})

	t.Run("clones all fields", func(t *testing.T) {
		t.Parallel()

		original := &ast_domain.Identifier{
			Name:             "myVar",
			RelativeLocation: ast_domain.Location{Line: 5, Column: 10},
			SourceLength:     5,
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				Stringability: 1,
			},
		}

		clone := cloneIdentifier(original)

		require.NotNil(t, clone)
		assert.Equal(t, original.Name, clone.Name)
		assert.Equal(t, original.RelativeLocation, clone.RelativeLocation)
		assert.Equal(t, original.SourceLength, clone.SourceLength)
		assert.Equal(t, original.GoAnnotations, clone.GoAnnotations)
	})

	t.Run("clone is a separate object", func(t *testing.T) {
		t.Parallel()

		original := &ast_domain.Identifier{
			Name:         "index",
			SourceLength: 3,
		}

		clone := cloneIdentifier(original)

		require.NotNil(t, clone)

		clone.Name = "modified"
		assert.Equal(t, "index", original.Name)
		assert.Equal(t, "modified", clone.Name)
	})
}

func TestReplaceBlankIdentifierInIdentifier(t *testing.T) {
	t.Parallel()

	t.Run("blank identifier is replaced with clone of new variable", func(t *testing.T) {
		t.Parallel()

		blank := &ast_domain.Identifier{Name: "_"}
		newVar := &ast_domain.Identifier{
			Name:         "__pikoLoopIdx",
			SourceLength: 13,
		}

		result := replaceBlankIdentifierInIdentifier(blank, newVar)

		require.NotNil(t, result)
		identifier, ok := result.(*ast_domain.Identifier)
		require.True(t, ok)
		assert.Equal(t, "__pikoLoopIdx", identifier.Name)

		assert.NotSame(t, newVar, identifier)
	})

	t.Run("non-blank identifier is returned as-is", func(t *testing.T) {
		t.Parallel()

		original := &ast_domain.Identifier{Name: "item"}
		newVar := &ast_domain.Identifier{Name: "__pikoLoopIdx"}

		result := replaceBlankIdentifierInIdentifier(original, newVar)

		require.NotNil(t, result)
		identifier, ok := result.(*ast_domain.Identifier)
		require.True(t, ok)
		assert.Equal(t, "item", identifier.Name)
		assert.Same(t, original, identifier)
	})
}

func TestCreateIndexVariableIdentifier(t *testing.T) {
	t.Parallel()

	t.Run("creates identifier with correct name and annotations", func(t *testing.T) {
		t.Parallel()

		typeInfo := &ast_domain.ResolvedTypeInfo{
			TypeExpression: goast.NewIdent("int"),
		}

		identifier := createIndexVariableIdentifier("__pikoLoopIdx", typeInfo)

		require.NotNil(t, identifier)
		assert.Equal(t, "__pikoLoopIdx", identifier.Name)
		assert.Equal(t, 0, identifier.SourceLength)

		require.NotNil(t, identifier.GoAnnotations)
		assert.Equal(t, int(inspector_dto.StringablePrimitive), identifier.GoAnnotations.Stringability)
		require.NotNil(t, identifier.GoAnnotations.BaseCodeGenVarName)
		assert.Equal(t, "__pikoLoopIdx", *identifier.GoAnnotations.BaseCodeGenVarName)
		assert.Equal(t, typeInfo, identifier.GoAnnotations.ResolvedType)
	})

	t.Run("annotations have correct default values", func(t *testing.T) {
		t.Parallel()

		typeInfo := &ast_domain.ResolvedTypeInfo{
			TypeExpression: goast.NewIdent("string"),
		}

		identifier := createIndexVariableIdentifier("index", typeInfo)

		require.NotNil(t, identifier.GoAnnotations)
		assert.Nil(t, identifier.GoAnnotations.EffectiveKeyExpression)
		assert.Nil(t, identifier.GoAnnotations.DynamicCollectionInfo)
		assert.Nil(t, identifier.GoAnnotations.StaticCollectionLiteral)
		assert.Nil(t, identifier.GoAnnotations.ParentTypeName)
		assert.Nil(t, identifier.GoAnnotations.Symbol)
		assert.Nil(t, identifier.GoAnnotations.PartialInfo)
		assert.False(t, identifier.GoAnnotations.IsStatic)
		assert.False(t, identifier.GoAnnotations.NeedsCSRF)
		assert.False(t, identifier.GoAnnotations.NeedsRuntimeSafetyCheck)
		assert.False(t, identifier.GoAnnotations.IsPointerToStringable)
		assert.False(t, identifier.GoAnnotations.IsCollectionCall)
		assert.False(t, identifier.GoAnnotations.IsMapAccess)
	})
}

func TestReplaceBlankIdentifierInExpr(t *testing.T) {
	t.Parallel()

	t.Run("nil expression returns nil", func(t *testing.T) {
		t.Parallel()

		newVar := &ast_domain.Identifier{Name: "__pikoLoopIdx"}

		result := replaceBlankIdentifierInExpr(nil, newVar)

		assert.Nil(t, result)
	})

	t.Run("blank identifier in template literal is replaced", func(t *testing.T) {
		t.Parallel()

		newVar := &ast_domain.Identifier{
			Name:         "__pikoLoopIdx",
			SourceLength: 13,
		}
		literal := &ast_domain.TemplateLiteral{
			Parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r.0."},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "_"}},
			},
		}

		result := replaceBlankIdentifierInExpr(literal, newVar)

		require.NotNil(t, result)
		tl, ok := result.(*ast_domain.TemplateLiteral)
		require.True(t, ok)
		require.Equal(t, 2, len(tl.Parts))
		identifier, ok := tl.Parts[1].Expression.(*ast_domain.Identifier)
		require.True(t, ok)
		assert.Equal(t, "__pikoLoopIdx", identifier.Name)
	})

	t.Run("non-blank identifier in template literal is unchanged", func(t *testing.T) {
		t.Parallel()

		newVar := &ast_domain.Identifier{Name: "__pikoLoopIdx"}
		literal := &ast_domain.TemplateLiteral{
			Parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r.0."},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "item"}},
			},
		}

		result := replaceBlankIdentifierInExpr(literal, newVar)

		assert.Same(t, literal, result)
	})

	t.Run("unknown expression type is returned as-is", func(t *testing.T) {
		t.Parallel()

		newVar := &ast_domain.Identifier{Name: "__pikoLoopIdx"}
		expression := &ast_domain.StringLiteral{Value: "static"}

		result := replaceBlankIdentifierInExpr(expression, newVar)

		assert.Same(t, expression, result)
	})
}

func TestKeyAnalyser_annotateEffectiveKey(t *testing.T) {
	t.Parallel()

	ka := newKeyAnalyser(nil)

	t.Run("nil expression does not panic", func(t *testing.T) {
		t.Parallel()

		ka.annotateEffectiveKey(nil)
	})

	t.Run("template literal gets string annotation", func(t *testing.T) {
		t.Parallel()

		tl := &ast_domain.TemplateLiteral{
			Parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r.0."},
			},
		}

		ka.annotateEffectiveKey(tl)

		require.NotNil(t, tl.GoAnnotations)
		require.NotNil(t, tl.GoAnnotations.ResolvedType)
		identifier, ok := tl.GoAnnotations.ResolvedType.TypeExpression.(*goast.Ident)
		require.True(t, ok)
		assert.Equal(t, "string", identifier.Name)
	})

	t.Run("string literal gets string annotation", func(t *testing.T) {
		t.Parallel()

		sl := &ast_domain.StringLiteral{Value: "static-key"}

		ka.annotateEffectiveKey(sl)

		require.NotNil(t, sl.GoAnnotations)
		require.NotNil(t, sl.GoAnnotations.ResolvedType)
		identifier, ok := sl.GoAnnotations.ResolvedType.TypeExpression.(*goast.Ident)
		require.True(t, ok)
		assert.Equal(t, "string", identifier.Name)
	})

	t.Run("other expression type is not annotated", func(t *testing.T) {
		t.Parallel()

		id := &ast_domain.Identifier{Name: "index"}

		ka.annotateEffectiveKey(id)

		assert.Nil(t, id.GoAnnotations)
	})
}

func TestKeyAnalyser_attachEffectiveKeyToNode(t *testing.T) {
	t.Parallel()

	ka := newKeyAnalyser(nil)

	t.Run("creates GoAnnotations if nil", func(t *testing.T) {
		t.Parallel()

		node := &ast_domain.TemplateNode{}
		key := &ast_domain.StringLiteral{Value: "r.0"}

		ka.attachEffectiveKeyToNode(node, key)

		require.NotNil(t, node.GoAnnotations)
		assert.Equal(t, key, node.GoAnnotations.EffectiveKeyExpression)
	})

	t.Run("uses existing GoAnnotations", func(t *testing.T) {
		t.Parallel()

		node := &ast_domain.TemplateNode{
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				Stringability: 1,
			},
		}
		key := &ast_domain.StringLiteral{Value: "r.0"}

		ka.attachEffectiveKeyToNode(node, key)

		assert.Equal(t, key, node.GoAnnotations.EffectiveKeyExpression)

		assert.Equal(t, 1, node.GoAnnotations.Stringability)
	})
}

func TestKeyAnalyser_fixBlankIdentifierInChildKeys(t *testing.T) {
	t.Parallel()

	t.Run("nil node does not panic", func(t *testing.T) {
		t.Parallel()

		ka := newKeyAnalyser(nil)
		newVar := &ast_domain.Identifier{Name: "__pikoLoopIdx"}

		assert.NotPanics(t, func() {
			ka.fixBlankIdentifierInChildKeys(nil, newVar)
		})
	})

	t.Run("nil newIndexVar does not panic", func(t *testing.T) {
		t.Parallel()

		ka := newKeyAnalyser(nil)
		node := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
		}

		assert.NotPanics(t, func() {
			ka.fixBlankIdentifierInChildKeys(node, nil)
		})
	})

	t.Run("replaces blank identifier in child key", func(t *testing.T) {
		t.Parallel()

		ka := newKeyAnalyser(nil)
		newVar := &ast_domain.Identifier{
			Name:         "__pikoLoopIdx",
			SourceLength: 13,
		}
		child := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "span",
			Key:      &ast_domain.Identifier{Name: "_"},
		}
		parent := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
			Children: []*ast_domain.TemplateNode{child},
		}

		ka.fixBlankIdentifierInChildKeys(parent, newVar)

		identifier, ok := child.Key.(*ast_domain.Identifier)
		require.True(t, ok)
		assert.Equal(t, "__pikoLoopIdx", identifier.Name)
	})

	t.Run("does not descend into children with DirFor", func(t *testing.T) {
		t.Parallel()

		ka := newKeyAnalyser(nil)
		newVar := &ast_domain.Identifier{Name: "__pikoLoopIdx"}
		grandchild := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "em",
			Key:      &ast_domain.Identifier{Name: "_"},
		}
		child := (&ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "span",
			Children: []*ast_domain.TemplateNode{grandchild},
		}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{Type: ast_domain.DirectiveFor, RawExpression: "item in items"})
		parent := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
			Children: []*ast_domain.TemplateNode{child},
		}

		ka.fixBlankIdentifierInChildKeys(parent, newVar)

		identifier, ok := grandchild.Key.(*ast_domain.Identifier)
		require.True(t, ok)
		assert.Equal(t, "_", identifier.Name)
	})
}

func TestFixBlankIdentifierInNodeKey(t *testing.T) {
	t.Parallel()

	t.Run("nil node does not panic", func(t *testing.T) {
		t.Parallel()

		newVar := &ast_domain.Identifier{Name: "__pikoLoopIdx"}

		assert.NotPanics(t, func() {
			fixBlankIdentifierInNodeKey(nil, newVar)
		})
	})

	t.Run("node with nil key is unchanged", func(t *testing.T) {
		t.Parallel()

		node := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
		}
		newVar := &ast_domain.Identifier{Name: "__pikoLoopIdx"}

		fixBlankIdentifierInNodeKey(node, newVar)

		assert.Nil(t, node.Key)
	})

	t.Run("node with blank key is replaced", func(t *testing.T) {
		t.Parallel()

		node := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
			Key:      &ast_domain.Identifier{Name: "_"},
		}
		newVar := &ast_domain.Identifier{Name: "__pikoLoopIdx"}

		fixBlankIdentifierInNodeKey(node, newVar)

		identifier, ok := node.Key.(*ast_domain.Identifier)
		require.True(t, ok)
		assert.Equal(t, "__pikoLoopIdx", identifier.Name)
	})

	t.Run("node with DirFor stops recursion", func(t *testing.T) {
		t.Parallel()

		child := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "span",
			Key:      &ast_domain.Identifier{Name: "_"},
		}
		node := (&ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
			Children: []*ast_domain.TemplateNode{child},
		}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{Type: ast_domain.DirectiveFor, RawExpression: "item in items"})
		newVar := &ast_domain.Identifier{Name: "__pikoLoopIdx"}

		fixBlankIdentifierInNodeKey(node, newVar)

		identifier, ok := child.Key.(*ast_domain.Identifier)
		require.True(t, ok)
		assert.Equal(t, "_", identifier.Name)
	})
}

func TestKeyAnalyser_appendIndexToKeyParts(t *testing.T) {
	t.Parallel()

	ka := newKeyAnalyser(nil)

	t.Run("empty parts gets dot and index", func(t *testing.T) {
		t.Parallel()

		indexVar := &ast_domain.Identifier{Name: "__pikoLoopIdx"}

		result := ka.appendIndexToKeyParts(nil, indexVar)

		require.Len(t, result, 2)
		assert.True(t, result[0].IsLiteral)
		assert.Equal(t, ".", result[0].Literal)
		assert.False(t, result[1].IsLiteral)
		identifier, ok := result[1].Expression.(*ast_domain.Identifier)
		require.True(t, ok)
		assert.Equal(t, "__pikoLoopIdx", identifier.Name)
	})

	t.Run("parts ending with dot do not get extra dot", func(t *testing.T) {
		t.Parallel()

		parts := []ast_domain.TemplateLiteralPart{
			{IsLiteral: true, Literal: "r.0.", Expression: nil, RelativeLocation: ast_domain.Location{}},
		}
		indexVar := &ast_domain.Identifier{Name: "__pikoLoopIdx"}

		result := ka.appendIndexToKeyParts(parts, indexVar)

		require.Len(t, result, 2)
		assert.True(t, result[0].IsLiteral)
		assert.Equal(t, "r.0.", result[0].Literal)
		assert.False(t, result[1].IsLiteral)
	})

	t.Run("parts ending with non-dot literal get dot separator", func(t *testing.T) {
		t.Parallel()

		parts := []ast_domain.TemplateLiteralPart{
			{IsLiteral: true, Literal: "r.0:", Expression: nil, RelativeLocation: ast_domain.Location{}},
		}
		indexVar := &ast_domain.Identifier{Name: "__pikoLoopIdx"}

		result := ka.appendIndexToKeyParts(parts, indexVar)

		require.Len(t, result, 3)
		assert.True(t, result[0].IsLiteral)
		assert.Equal(t, "r.0:", result[0].Literal)
		assert.True(t, result[1].IsLiteral)
		assert.Equal(t, ".", result[1].Literal)
		assert.False(t, result[2].IsLiteral)
	})
}

func TestCreateStringTypeAnnotation(t *testing.T) {
	t.Parallel()

	t.Run("returns annotation with string type", func(t *testing.T) {
		t.Parallel()

		ann := createStringTypeAnnotation()

		require.NotNil(t, ann)
		require.NotNil(t, ann.ResolvedType)
		assert.Equal(t, 1, ann.Stringability)
		assert.Nil(t, ann.EffectiveKeyExpression)
		assert.Nil(t, ann.BaseCodeGenVarName)
		assert.False(t, ann.IsStatic)
		assert.False(t, ann.NeedsCSRF)
	})
}

func TestNewKeyAnalyser_Constructor(t *testing.T) {
	t.Parallel()

	t.Run("nil resolver accepted", func(t *testing.T) {
		t.Parallel()

		ka := newKeyAnalyser(nil)

		require.NotNil(t, ka)
		assert.Nil(t, ka.typeResolver)
	})

	t.Run("stores resolver reference", func(t *testing.T) {
		t.Parallel()

		tr := &TypeResolver{}
		ka := newKeyAnalyser(tr)

		require.NotNil(t, ka)
		assert.Same(t, tr, ka.typeResolver)
	})
}

func TestReplaceItemVariableInChildKeys(t *testing.T) {
	t.Parallel()

	keyOf := func(parts ...ast_domain.TemplateLiteralPart) ast_domain.Expression {
		return &ast_domain.TemplateLiteral{Parts: parts}
	}
	literal := func(text string) ast_domain.TemplateLiteralPart {
		return ast_domain.TemplateLiteralPart{IsLiteral: true, Literal: text}
	}
	variable := func(identifier *ast_domain.Identifier) ast_domain.TemplateLiteralPart {
		return ast_domain.TemplateLiteralPart{Expression: identifier}
	}
	loopItem := func(identifier *ast_domain.Identifier, depth int) ast_domain.TemplateLiteralPart {
		return ast_domain.TemplateLiteralPart{Expression: identifier, LoopItemDepth: depth}
	}
	variableNames := func(key ast_domain.Expression) []string {
		var names []string
		for _, part := range key.(*ast_domain.TemplateLiteral).Parts {
			if identifier, ok := part.Expression.(*ast_domain.Identifier); ok {
				names = append(names, identifier.Name)
			}
		}
		return names
	}
	loopOver := func(item *ast_domain.Identifier) *ast_domain.Directive {
		return &ast_domain.Directive{Expression: &ast_domain.ForInExpression{ItemVariable: item}}
	}

	category := &ast_domain.Identifier{Name: "category"}
	item := &ast_domain.Identifier{Name: "item"}
	shadowingCategory := &ast_domain.Identifier{Name: "category"}
	newIndex := &ast_domain.Identifier{Name: "__pikoLoopIdx"}
	grandchild := &ast_domain.TemplateNode{Key: keyOf(literal("r.0."), loopItem(category, 1), literal(":1:0"))}
	nestedLoop := (&ast_domain.TemplateNode{
		Key:      keyOf(literal("r.0."), loopItem(category, 1), literal(":2."), loopItem(item, 2)),
		Children: []*ast_domain.TemplateNode{grandchild},
	}).SetDirective(ast_domain.DirectiveFor, loopOver(item))
	shadowingLoop := (&ast_domain.TemplateNode{
		Key: keyOf(literal("r.0."), loopItem(category, 1), literal(":3."), loopItem(shadowingCategory, 2)),
	}).SetDirective(ast_domain.DirectiveFor, loopOver(shadowingCategory))
	heading := &ast_domain.TemplateNode{Key: keyOf(literal("r.0."), loopItem(category, 1), literal(":0"))}
	userKeyed := &ast_domain.TemplateNode{Key: keyOf(literal("r.0."), loopItem(category, 1), literal(":4."), variable(&ast_domain.Identifier{Name: "category"}))}
	loop := (&ast_domain.TemplateNode{
		Key:      keyOf(literal("r.0."), loopItem(category, 1)),
		Children: []*ast_domain.TemplateNode{heading, nestedLoop, shadowingLoop, userKeyed},
	}).SetDirective(ast_domain.DirectiveFor, loopOver(category))

	replaceItemVariableInChildKeys(loop, category, newIndex)

	assert.Equal(t, []string{"__pikoLoopIdx"}, variableNames(heading.Key))
	assert.Equal(t, []string{"__pikoLoopIdx", "item"}, variableNames(nestedLoop.Key))
	assert.Equal(t, []string{"__pikoLoopIdx"}, variableNames(grandchild.Key))
	assert.Equal(t, []string{"__pikoLoopIdx", "category"}, variableNames(shadowingLoop.Key), "a loop redeclaring the name keeps its own part")
	assert.Equal(t, []string{"__pikoLoopIdx", "category"}, variableNames(userKeyed.Key), "a user-written key mentioning the name is untouched")

	t.Run("ignores nil and blank item variables", func(t *testing.T) {
		t.Parallel()

		blankKeyed := &ast_domain.TemplateNode{Key: keyOf(literal("r.0."), loopItem(category, 1))}
		parent := &ast_domain.TemplateNode{Children: []*ast_domain.TemplateNode{blankKeyed}}

		replaceItemVariableInChildKeys(nil, category, newIndex)
		replaceItemVariableInChildKeys(parent, nil, newIndex)
		replaceItemVariableInChildKeys(parent, category, nil)
		replaceItemVariableInChildKeys(parent, &ast_domain.Identifier{Name: "_"}, newIndex)

		assert.Equal(t, []string{"category"}, variableNames(blankKeyed.Key))
	})
}

func TestReplaceItemVariableInChildKeys_NestedLoopsReusingItemName(t *testing.T) {
	t.Parallel()

	source := `<div p-for="item in state.Groups"><section p-for="item in item.Children"><b p-key="item">x</b><i>y</i></section></div>`
	tree, err := ast_domain.ParseAndTransform(t.Context(), source, "nested.pk")
	require.NoError(t, err)
	require.Len(t, tree.RootNodes, 1)

	keyVariableNames := func(key ast_domain.Expression) []string {
		literal, ok := key.(*ast_domain.TemplateLiteral)
		require.True(t, ok, "expected a template literal key, got %T", key)
		var names []string
		for _, part := range literal.Parts {
			if identifier, isIdentifier := part.Expression.(*ast_domain.Identifier); isIdentifier {
				names = append(names, identifier.Name)
			}
		}
		return names
	}
	itemVariableOf := func(node *ast_domain.TemplateNode) *ast_domain.Identifier {
		forExpression, ok := node.GetDirective(ast_domain.DirectiveFor).Expression.(*ast_domain.ForInExpression)
		require.True(t, ok)
		return forExpression.ItemVariable
	}

	outerLoop := tree.RootNodes[0]
	innerLoop := outerLoop.Children[0]
	userKeyed := innerLoop.Children[0]
	plain := innerLoop.Children[1]

	replaceItemVariableInChildKeys(outerLoop, itemVariableOf(outerLoop), &ast_domain.Identifier{Name: "__pikoLoopIdx0"})
	replaceItemVariableInChildKeys(innerLoop, itemVariableOf(innerLoop), &ast_domain.Identifier{Name: "__pikoLoopIdx1"})

	assert.Equal(t, []string{"__pikoLoopIdx0", "__pikoLoopIdx1"}, keyVariableNames(plain.Key))
	assert.Equal(t, []string{"__pikoLoopIdx0", "__pikoLoopIdx1", "item"}, keyVariableNames(userKeyed.Key), "a user-written p-key is never rewritten")
}

func TestReplaceItemVariableInChildKeys_RewritesADeepClone(t *testing.T) {
	t.Parallel()

	source := `<ul p-for="item in state.Items"><li>{{ item }}</li></ul>`
	tree, err := ast_domain.ParseAndTransform(t.Context(), source, "clone.pk")
	require.NoError(t, err)
	loop := mustTemplateDeepClone(t, tree).RootNodes[0]
	forExpression, ok := loop.GetDirective(ast_domain.DirectiveFor).Expression.(*ast_domain.ForInExpression)
	require.True(t, ok)

	replaceItemVariableInChildKeys(loop, forExpression.ItemVariable, &ast_domain.Identifier{Name: "__pikoLoopIdx0"})

	literal, ok := loop.Children[0].Key.(*ast_domain.TemplateLiteral)
	require.True(t, ok)
	var names []string
	for _, part := range literal.Parts {
		if identifier, isIdentifier := part.Expression.(*ast_domain.Identifier); isIdentifier {
			names = append(names, identifier.Name)
		}
	}
	assert.Equal(t, []string{"__pikoLoopIdx0"}, names, "a cloned tree's loop item parts are found by their mark, not by pointer")
}

func TestLoopKeyRewrite_KeepsConditionalChainsLinked(t *testing.T) {
	t.Parallel()

	chain := `<b p-if="state.A">a</b><i p-else-if="state.B">b</i><u p-else>c</u>`
	testCases := []struct {
		rewrite func(loop *ast_domain.TemplateNode, forExpression *ast_domain.ForInExpression)
		name    string
		loop    string
	}{
		{
			name: "loop keyed by its item variable",
			loop: `<li p-for="item in state.Items">` + chain + `</li>`,
			rewrite: func(loop *ast_domain.TemplateNode, forExpression *ast_domain.ForInExpression) {
				replaceItemVariableInChildKeys(loop, forExpression.ItemVariable, &ast_domain.Identifier{Name: "__pikoLoopIdx"})
			},
		},
		{
			name: "loop with a blank index variable",
			loop: `<li p-for="(_, item) in state.Items">` + chain + `</li>`,
			rewrite: func(loop *ast_domain.TemplateNode, _ *ast_domain.ForInExpression) {
				newKeyAnalyser(nil).fixBlankIdentifierInChildKeys(loop, &ast_domain.Identifier{Name: "__pikoLoopIdx"})
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			tree, err := ast_domain.ParseAndTransform(t.Context(), testCase.loop, "chain.pk")
			require.NoError(t, err)
			loop := tree.RootNodes[0]
			forExpression, ok := loop.GetDirective(ast_domain.DirectiveFor).Expression.(*ast_domain.ForInExpression)
			require.True(t, ok)
			require.Len(t, loop.Children, 3)
			ifNode, elseIfNode, elseNode := loop.Children[0], loop.Children[1], loop.Children[2]
			keyBefore := ifNode.Key.String()

			testCase.rewrite(loop, forExpression)

			require.NotEqual(t, keyBefore, ifNode.Key.String(), "the rewrite changes the p-if node's key")
			assert.Equal(t, ifNode.Key.String(), elseIfNode.GetDirective(ast_domain.DirectiveElseIf).ChainKey.String())
			assert.Equal(t, ifNode.Key.String(), elseNode.GetDirective(ast_domain.DirectiveElse).ChainKey.String())
		})
	}
}

func mustTemplateDeepClone(t testing.TB, template *ast_domain.TemplateAST) *ast_domain.TemplateAST {
	t.Helper()
	copied, err := template.DeepClone()
	require.NoError(t, err)
	return copied
}
