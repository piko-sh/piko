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
	"context"
	"slices"
	"strings"
	"testing"

	goast "go/ast"
	"go/token"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestEmit_TextNode_StaticContent(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name         string
		textContent  string
		wantEscaped  string
		shouldEscape bool
	}{
		{
			name:         "plain text",
			textContent:  "Hello World",
			wantEscaped:  "Hello World",
			shouldEscape: true,
		},
		{
			name:         "text with special chars",
			textContent:  "Price: $10 & up",
			wantEscaped:  "Price: $10 &amp; up",
			shouldEscape: true,
		},
		{
			name:         "text with HTML entities",
			textContent:  "<script>alert('XSS')</script>",
			wantEscaped:  "&lt;script&gt;alert(&#39;XSS&#39;)&lt;/script&gt;",
			shouldEscape: true,
		},
		{
			name:         "text with quotes",
			textContent:  `He said "Hello"`,
			wantEscaped:  "He said &quot;Hello&quot;",
			shouldEscape: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
			mockAttrEmitter := &mockAttributeEmitter{}
			mockExprEmitter := &mockExpressionEmitter{}
			mockAstBld := &mockAstBuilder{}
			ne := newNodeEmitter(mockEmitter, mockExprEmitter, mockAttrEmitter, mockAstBld)

			node := &ast_domain.TemplateNode{
				NodeType:    ast_domain.NodeText,
				TextContent: tc.textContent,
			}

			_, statements, diagnostics := ne.emit(context.Background(), materialisedFor(t, mockEmitter, node), "")

			require.NotEmpty(t, statements, "Text node should generate statements")
			assert.Empty(t, diagnostics, "Static text should have no diagnostics")

			var foundAssignment bool
			var assignedValue string
			for _, statement := range statements {
				if assignStmt, ok := statement.(*goast.AssignStmt); ok {
					if len(assignStmt.Lhs) > 0 {
						if selector, ok := assignStmt.Lhs[0].(*goast.SelectorExpr); ok {
							if selector.Sel.Name == "TextContent" {
								foundAssignment = true
								if len(assignStmt.Rhs) > 0 {
									if lit, ok := assignStmt.Rhs[0].(*goast.BasicLit); ok {
										assignedValue = lit.Value
									}
								}
							}
						}
					}
				}
			}

			require.True(t, foundAssignment, "Should assign TextContent")

			if tc.shouldEscape {

				assert.Contains(t, assignedValue, tc.wantEscaped, "Should escape HTML entities")
			}
		})
	}
}

func TestEmit_TextNode_RichText_Escaping(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		description    string
		richText       []ast_domain.TextPart
		wantEscapeCall bool
	}{
		{
			name: "XSS attack vector - user input interpolation",
			richText: []ast_domain.TextPart{
				{IsLiteral: true, Literal: "Username: "},
				{
					IsLiteral: false,
					Expression: &ast_domain.Identifier{
						Name: "username",
						GoAnnotations: &ast_domain.GoGeneratorAnnotation{
							BaseCodeGenVarName: new("username"),
							ResolvedType: &ast_domain.ResolvedTypeInfo{
								TypeExpression: cachedIdent("string"),
							},
						},
					},
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{
						ResolvedType: &ast_domain.ResolvedTypeInfo{
							TypeExpression: cachedIdent("string"),
						},
					},
				},
			},
			wantEscapeCall: true,
			description:    "String interpolation MUST be escaped to prevent XSS",
		},
		{
			name: "numeric interpolation - safe from XSS",
			richText: []ast_domain.TextPart{
				{IsLiteral: true, Literal: "Count: "},
				{
					IsLiteral: false,
					Expression: &ast_domain.Identifier{
						Name: "count",
						GoAnnotations: &ast_domain.GoGeneratorAnnotation{
							BaseCodeGenVarName: new("count"),
							ResolvedType: &ast_domain.ResolvedTypeInfo{
								TypeExpression: cachedIdent("int"),
							},
						},
					},
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{
						ResolvedType: &ast_domain.ResolvedTypeInfo{
							TypeExpression: cachedIdent("int"),
						},
					},
				},
			},
			wantEscapeCall: true,
			description:    "Even numeric values should be escaped (defensive)",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
			stringConv := newStringConverter()
			binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
			expressionEmitter := newExpressionEmitter(mockEmitter, binaryEmitter, stringConv)
			mockAttrEmitter := &mockAttributeEmitter{}
			mockAstBld := &mockAstBuilder{}
			ne := newNodeEmitter(mockEmitter, expressionEmitter, mockAttrEmitter, mockAstBld)

			node := (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeText,
			}).SetRichText(tc.richText)

			_, statements, diagnostics := ne.emit(context.Background(), node, "")

			require.NotEmpty(t, statements, "Rich text should generate statements")
			assert.Empty(t, diagnostics, "Should have no diagnostics")

			foundEscapeCall := slices.ContainsFunc(statements, containsEscapeStringCall)

			if tc.wantEscapeCall {
				assert.True(t, foundEscapeCall, "SECURITY: %s", tc.description)
			}
		})
	}
}

func TestEmit_TextNode_RichText_MarkupFreeValuesAreWrittenTyped(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		typeName string
		want     string
	}{
		{name: "an int is appended as an integer", typeName: "int", want: ".AppendInt(int64(value))"},
		{name: "a uint64 is appended as an unsigned integer", typeName: "uint64", want: ".AppendUint(value)"},
		{name: "a float64 is appended as a float", typeName: "float64", want: ".AppendFloat(value)"},
		{name: "a bool is appended as a boolean", typeName: "bool", want: ".AppendBool(value)"},
		{name: "a float32 keeps its 32-bit string", typeName: "float32", want: ".AppendString(strconv.FormatFloat(float64(value), 'f', -1, 32))"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
			stringConv := newStringConverter()
			expressionEmitter := newExpressionEmitter(mockEmitter, newBinaryOpEmitter(mockEmitter, nil), stringConv)
			ne := newNodeEmitter(mockEmitter, expressionEmitter, &mockAttributeEmitter{}, &mockAstBuilder{})
			annotation := createMockAnnotation(tc.typeName, inspector_dto.StringablePrimitive)
			annotation.BaseCodeGenVarName = new("value")
			node := (&ast_domain.TemplateNode{NodeType: ast_domain.NodeText}).SetRichText([]ast_domain.TextPart{
				{IsLiteral: true, Literal: "Value: "},
				{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "value", GoAnnotations: annotation}, GoAnnotations: annotation},
			})

			_, statements, diagnostics := ne.emit(context.Background(), node, "")

			require.Empty(t, diagnostics)
			assert.Contains(t, printStatements(t, statements), tc.want)
		})
	}
}

func TestEmitContentDirectives_PText_AlwaysEscapes(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		expression     ast_domain.Expression
		expressionType string
		description    string
	}{
		{
			name: "string expression - MUST escape",
			expression: &ast_domain.Identifier{
				Name: "userInput",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: new("userInput"),
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: cachedIdent("string"),
					},
				},
			},
			expressionType: "string",
			description:    "String from p-text MUST be HTML escaped to prevent XSS",
		},
		{
			name: "stringer type - MUST escape",
			expression: &ast_domain.Identifier{
				Name: "obj",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: new("obj"),
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: cachedIdent("MyType"),
					},
					Stringability: int(inspector_dto.StringableViaStringer),
				},
			},
			expressionType: "Stringer",
			description:    "String() output from p-text MUST be HTML escaped",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
			stringConv := newStringConverter()
			binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
			expressionEmitter := newExpressionEmitter(mockEmitter, binaryEmitter, stringConv)
			mockAttrEmitter := &mockAttributeEmitter{}
			mockAstBld := &mockAstBuilder{}
			ne := newNodeEmitter(mockEmitter, expressionEmitter, mockAttrEmitter, mockAstBld)

			node := (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
			}).SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{
				Expression: tc.expression,
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					ResolvedType: tc.expression.GetGoAnnotation().ResolvedType,
				},
			})

			_, statements, diagnostics := ne.emit(context.Background(), node, "")

			require.NotEmpty(t, statements, "p-text should generate statements")
			assert.Empty(t, diagnostics)

			foundEscapeCall := slices.ContainsFunc(statements, containsEscapeStringCall)

			assert.True(t, foundEscapeCall, "SECURITY VIOLATION: %s", tc.description)
		})
	}
}

func TestEmitContentDirectives_PHTML_NeverEscapes(t *testing.T) {
	t.Parallel()

	mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
	stringConv := newStringConverter()
	binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
	expressionEmitter := newExpressionEmitter(mockEmitter, binaryEmitter, stringConv)
	mockAttrEmitter := &mockAttributeEmitter{}
	mockAstBld := &mockAstBuilder{}
	ne := newNodeEmitter(mockEmitter, expressionEmitter, mockAttrEmitter, mockAstBld)

	userInput := "userHTML"
	node := (&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
	}).SetDirective(ast_domain.DirectiveHTML, &ast_domain.Directive{
		Expression: &ast_domain.Identifier{
			Name: "html",
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				BaseCodeGenVarName: &userInput,
				ResolvedType: &ast_domain.ResolvedTypeInfo{
					TypeExpression: cachedIdent("string"),
				},
			},
		},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{
				TypeExpression: cachedIdent("string"),
			},
		},
	})

	_, statements, diagnostics := ne.emit(context.Background(), node, "")

	require.NotEmpty(t, statements, "p-html should generate statements")
	assert.Empty(t, diagnostics)

	foundEscapeCall := slices.ContainsFunc(statements, containsEscapeStringCall)

	assert.False(t, foundEscapeCall, "p-html MUST NOT escape (by design, for trusted HTML)")
}

func TestEmit_ElementNode_BasicProperties(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		tagName  string
		nodeType ast_domain.NodeType
	}{
		{name: "div element", tagName: "div", nodeType: ast_domain.NodeElement},
		{name: "span element", tagName: "span", nodeType: ast_domain.NodeElement},
		{name: "custom element", tagName: "my-component", nodeType: ast_domain.NodeElement},
		{name: "fragment", tagName: "", nodeType: ast_domain.NodeFragment},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
			mockAttrEmitter := &mockAttributeEmitter{}
			mockExprEmitter := &mockExpressionEmitter{}
			mockAstBld := &mockAstBuilder{}
			ne := newNodeEmitter(mockEmitter, mockExprEmitter, mockAttrEmitter, mockAstBld)

			node := &ast_domain.TemplateNode{
				NodeType: tc.nodeType,
				TagName:  tc.tagName,
			}

			varName, statements, diagnostics := ne.emit(context.Background(), node, "")

			require.NotEmpty(t, varName, "Should return temp variable name")
			require.NotEmpty(t, statements, "Should generate statements")
			assert.Empty(t, diagnostics)

			foundNodeType := false
			for _, statement := range statements {
				if assignStmt, ok := statement.(*goast.AssignStmt); ok {
					if len(assignStmt.Lhs) > 0 {
						if selector, ok := assignStmt.Lhs[0].(*goast.SelectorExpr); ok {
							if selector.Sel.Name == "NodeType" {
								foundNodeType = true
							}
						}
					}
				}
			}
			assert.True(t, foundNodeType, "Should assign NodeType")

			if tc.tagName != "" {
				foundTagName := false
				for _, statement := range statements {
					if assignStmt, ok := statement.(*goast.AssignStmt); ok {
						if len(assignStmt.Lhs) > 0 {
							if selector, ok := assignStmt.Lhs[0].(*goast.SelectorExpr); ok {
								if selector.Sel.Name == "TagName" {
									foundTagName = true
								}
							}
						}
					}
				}
				assert.True(t, foundTagName, "Should assign TagName")
			}
		})
	}
}

func TestEmit_ElementNode_CollectionInitialisation(t *testing.T) {
	t.Parallel()

	mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
	mockAttrEmitter := &mockAttributeEmitter{}
	mockExprEmitter := &mockExpressionEmitter{}
	mockAstBld := &mockAstBuilder{}
	ne := newNodeEmitter(mockEmitter, mockExprEmitter, mockAttrEmitter, mockAstBld)

	nodeWithContent := &ast_domain.TemplateNode{
		NodeType:   ast_domain.NodeElement,
		TagName:    "div",
		Attributes: []ast_domain.HTMLAttribute{{Name: "class", Value: "test"}},
		Children:   []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText}},
	}

	_, statements, diagnostics := ne.emit(context.Background(), nodeWithContent, "")

	require.NotEmpty(t, statements)
	assert.Empty(t, diagnostics)

	requiredPoolCalls := map[string]bool{
		"GetAttrSlice":  false,
		"GetChildSlice": false,
	}

	forbiddenAllocations := map[string]bool{
		"OnEvents":     false,
		"CustomEvents": false,
	}

	for _, statement := range statements {
		if assignStmt, ok := statement.(*goast.AssignStmt); ok {
			if len(assignStmt.Rhs) > 0 {

				if callExpr, ok := assignStmt.Rhs[0].(*goast.CallExpr); ok {
					if funSelector, ok := callExpr.Fun.(*goast.SelectorExpr); ok {
						functionName := funSelector.Sel.Name
						if _, required := requiredPoolCalls[functionName]; required {
							requiredPoolCalls[functionName] = true
						}
					}
				}

				if len(assignStmt.Lhs) > 0 {
					if selector, ok := assignStmt.Lhs[0].(*goast.SelectorExpr); ok {
						fieldName := selector.Sel.Name
						if callExpr, ok := assignStmt.Rhs[0].(*goast.CallExpr); ok {
							if identifier, ok := callExpr.Fun.(*goast.Ident); ok && identifier.Name == "make" {
								if _, isForbidden := forbiddenAllocations[fieldName]; isForbidden {
									forbiddenAllocations[fieldName] = true
								}
							}
						}
					}
				}
			}
		}
	}

	for functionName, found := range requiredPoolCalls {
		assert.True(t, found, "Should call %s pool function when capacity > 0", functionName)
	}
	for fieldName, found := range forbiddenAllocations {
		assert.False(t, found, "Should NOT allocate %s (performance optimisation)", fieldName)
	}

	ne2 := newNodeEmitter(mockEmitter, mockExprEmitter, mockAttrEmitter, mockAstBld)
	nodeEmpty := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "br",
	}

	_, stmtsEmpty, _ := ne2.emit(context.Background(), nodeEmpty, "")

	for _, statement := range stmtsEmpty {
		if assignStmt, ok := statement.(*goast.AssignStmt); ok {
			if len(assignStmt.Rhs) > 0 {
				if callExpr, ok := assignStmt.Rhs[0].(*goast.CallExpr); ok {

					if funSelector, ok := callExpr.Fun.(*goast.SelectorExpr); ok {
						functionName := funSelector.Sel.Name
						if functionName == "GetAttrSlice" || functionName == "GetChildSlice" {
							t.Errorf("Should NOT call %s when capacity is 0", functionName)
						}
					}

					if len(assignStmt.Lhs) > 0 {
						if selector, ok := assignStmt.Lhs[0].(*goast.SelectorExpr); ok {
							fieldName := selector.Sel.Name
							if identifier, ok := callExpr.Fun.(*goast.Ident); ok && identifier.Name == "make" {
								if fieldName == "Attributes" || fieldName == "Children" {
									t.Errorf("Should NOT allocate %s when capacity is 0", fieldName)
								}
							}
						}
					}
				}
			}
		}
	}
}

func TestEmit_ElementNode_WithChildren(t *testing.T) {
	t.Parallel()

	mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
	stringConv := newStringConverter()
	binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
	expressionEmitter := newExpressionEmitter(mockEmitter, binaryEmitter, stringConv)

	mockAstBuilder := &mockAstBuilder{
		emitNodeFunc: func(ctx *nodeEmissionContext) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {

			return []goast.Stmt{
				&goast.ExprStmt{
					X: &goast.CallExpr{
						Fun: cachedIdent("append"),
					},
				},
			}, 1, nil
		},
	}

	mockAttrEmitter := &mockAttributeEmitter{}
	ne := newNodeEmitter(mockEmitter, expressionEmitter, mockAttrEmitter, mockAstBuilder)

	node := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Children: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeText, TextContent: "Child 1"},
			{NodeType: ast_domain.NodeText, TextContent: "Child 2"},
		},
	}

	_, statements, diagnostics := ne.emit(context.Background(), node, "")

	require.NotEmpty(t, statements)
	assert.Empty(t, diagnostics)

	assert.True(t, len(statements) > 5, "Should have statements from parent and children")
}

func TestEmitMiscDirectives(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		dirField      string
		setupNode     func(*ast_domain.TemplateNode)
		wantFieldName string
	}{

		{
			name:     "p-model directive",
			dirField: "DirModel",
			setupNode: func(node *ast_domain.TemplateNode) {
				formData := "formData"
				node.SetDirective(ast_domain.DirectiveModel, &ast_domain.Directive{
					Expression: &ast_domain.Identifier{
						Name: "model",
						GoAnnotations: &ast_domain.GoGeneratorAnnotation{
							BaseCodeGenVarName: &formData,
						},
					},
				})
			},
			wantFieldName: "DirModel",
		},
		{
			name:     "p-scaffold directive",
			dirField: "DirScaffold",
			setupNode: func(node *ast_domain.TemplateNode) {
				node.SetDirective(ast_domain.DirectiveScaffold, &ast_domain.Directive{
					Expression: &ast_domain.BooleanLiteral{Value: true},
				})
			},
			wantFieldName: "DirScaffold",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
			stringConv := newStringConverter()
			binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
			expressionEmitter := newExpressionEmitter(mockEmitter, binaryEmitter, stringConv)
			mockAttrEmitter := &mockAttributeEmitter{}
			mockAstBld := &mockAstBuilder{}
			ne := newNodeEmitter(mockEmitter, expressionEmitter, mockAttrEmitter, mockAstBld)

			node := &ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
			}
			tc.setupNode(node)

			_, statements, diagnostics := ne.emit(context.Background(), node, "")

			require.NotEmpty(t, statements)
			assert.Empty(t, diagnostics)

			foundAssignment := false
			for _, statement := range statements {
				if assignStmt, ok := statement.(*goast.AssignStmt); ok {
					if len(assignStmt.Lhs) > 0 {
						if selector, ok := assignStmt.Lhs[0].(*goast.SelectorExpr); ok {
							if selector.Sel.Name == tc.wantFieldName {
								foundAssignment = true
								break
							}
						}
					}
				}
			}

			assert.True(t, foundAssignment, "Should assign %s", tc.wantFieldName)
		})
	}
}

func containsEscapeStringCall(statement goast.Stmt) bool {
	found := false
	goast.Inspect(statement, func(n goast.Node) bool {
		if call, ok := n.(*goast.CallExpr); ok {
			if selectorExpression, ok := call.Fun.(*goast.SelectorExpr); ok {

				if pkg, ok := selectorExpression.X.(*goast.Ident); ok {
					if pkg.Name == "html" && selectorExpression.Sel.Name == "EscapeString" {
						found = true
						return false
					}
				}

				if selectorExpression.Sel.Name == "AppendEscapeString" {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

func BenchmarkEmit_TextNode_Static(b *testing.B) {
	mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
	mockAttrEmitter := &mockAttributeEmitter{}
	mockExprEmitter := &mockExpressionEmitter{}
	mockAstBld := &mockAstBuilder{}
	ne := newNodeEmitter(mockEmitter, mockExprEmitter, mockAttrEmitter, mockAstBld)

	node := &ast_domain.TemplateNode{
		NodeType:    ast_domain.NodeText,
		TextContent: "Hello World",
	}

	ctx := context.Background()

	b.ResetTimer()
	for b.Loop() {
		_, _, _ = ne.emit(ctx, node, "")
	}
}

func BenchmarkEmit_ElementNode_Simple(b *testing.B) {
	mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
	mockAttrEmitter := &mockAttributeEmitter{}
	mockExprEmitter := &mockExpressionEmitter{}
	mockAstBld := &mockAstBuilder{}
	ne := newNodeEmitter(mockEmitter, mockExprEmitter, mockAttrEmitter, mockAstBld)

	node := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
	}

	ctx := context.Background()

	b.ResetTimer()
	for b.Loop() {
		_, _, _ = ne.emit(ctx, node, "")
	}
}

func TestExtractLoopIterables_NillabilityReadsTypefacts(t *testing.T) {
	t.Parallel()

	typed := func(typeExpression goast.Expr, underlying string) *ast_domain.GoGeneratorAnnotation {
		return &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{TypeExpression: typeExpression, UnderlyingTypeString: underlying},
		}
	}
	testCases := []struct {
		ann  *ast_domain.GoGeneratorAnnotation
		name string
		want bool
	}{
		{name: "nil annotation", ann: nil, want: true},
		{name: "nil resolved type", ann: &ast_domain.GoGeneratorAnnotation{}, want: true},
		{name: "slice", ann: typed(&goast.ArrayType{Elt: cachedIdent("string")}, ""), want: true},
		{name: "fixed-length array", ann: typed(&goast.ArrayType{Len: intLit(3), Elt: cachedIdent("string")}, ""), want: false},
		{name: "map", ann: typed(&goast.MapType{Key: cachedIdent("string"), Value: cachedIdent("int")}, ""), want: true},
		{name: "int range", ann: typed(cachedIdent("int"), ""), want: false},
		{name: "string", ann: typed(cachedIdent("string"), ""), want: false},
		{name: "named slice", ann: typed(cachedIdent("Items"), "[]string"), want: true},
		{name: "named array", ann: typed(cachedIdent("Grid"), "[4]int"), want: false},
		{name: "pointer", ann: typed(&goast.StarExpr{X: cachedIdent("Items")}, ""), want: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			em := requireEmitter(t)
			em.ctx = NewEmitterContext()
			ne := newNodeEmitter(em, &mockExpressionEmitter{
				emitFunc: func(ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
					return cachedIdent("items"), nil, nil
				},
			}, &mockAttributeEmitter{}, &mockAstBuilder{})
			child := (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "li",
			}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{Expression: &ast_domain.ForInExpression{
				ItemVariable: &ast_domain.Identifier{Name: "item"},
				Collection:   &ast_domain.Identifier{Name: "items", GoAnnotations: tc.ann},
			}})

			_, loopInfoByIndex, diagnostics := ne.extractLoopIterables([]*ast_domain.TemplateNode{child})

			assert.Empty(t, diagnostics)
			require.Contains(t, loopInfoByIndex, 0)
			assert.Equal(t, tc.want, loopInfoByIndex[0].IsNillable)
		})
	}
}

func TestCreateStaticSliceAssignment(t *testing.T) {
	t.Parallel()

	result := createStaticSliceAssignment(cachedIdent("node"), "Children", "staticChildren_1")

	require.NotNil(t, result, "result should not be nil")
	assert.Equal(t, token.ASSIGN, result.Tok, "token should be ASSIGN")

	require.Len(t, result.Lhs, 1, "LHS should have one expression")
	lhsSel := requireSelectorExpr(t, result.Lhs[0], "LHS")
	lhsX := requireIdent(t, lhsSel.X, "LHS selector X")
	assert.Equal(t, "node", lhsX.Name, "LHS X should be 'node'")
	assert.Equal(t, "Children", lhsSel.Sel.Name, "LHS Sel should be 'Children'")

	require.Len(t, result.Rhs, 1, "RHS should have one expression")
	rhsIdent := requireIdent(t, result.Rhs[0], "RHS")
	assert.Equal(t, "staticChildren_1", rhsIdent.Name, "RHS should be 'staticChildren_1'")
}

func TestFindAttributeValue(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		searchName string
		want       string
		attributes []ast_domain.HTMLAttribute
	}{
		{
			name: "found attribute",
			attributes: []ast_domain.HTMLAttribute{
				{Name: "class", Value: "container"},
				{Name: "id", Value: "main"},
			},
			searchName: "id",
			want:       "main",
		},
		{
			name: "not found",
			attributes: []ast_domain.HTMLAttribute{
				{Name: "class", Value: "container"},
			},
			searchName: "id",
			want:       "",
		},
		{
			name:       "empty list",
			attributes: []ast_domain.HTMLAttribute{},
			searchName: "class",
			want:       "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := findAttributeValue(tc.attributes, tc.searchName)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCalculateChildCapacityExpr(t *testing.T) {
	t.Parallel()

	t.Run("no children returns nil", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		ne := requireNodeEmitter(t, em)

		node := &ast_domain.TemplateNode{
			Children: []*ast_domain.TemplateNode{},
		}

		result := ne.calculateChildCapacityExpr(node, map[int]*LoopIterableInfo{})
		assert.Nil(t, result)
	})

	t.Run("2 static children no loops returns intLit(2)", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		ne := requireNodeEmitter(t, em)

		node := &ast_domain.TemplateNode{
			Children: []*ast_domain.TemplateNode{
				{NodeType: ast_domain.NodeText, TextContent: "child1"},
				{NodeType: ast_domain.NodeText, TextContent: "child2"},
			},
		}

		result := ne.calculateChildCapacityExpr(node, map[int]*LoopIterableInfo{})
		require.NotNil(t, result)

		basicLit, ok := result.(*goast.BasicLit)
		require.True(t, ok, "Expected *goast.BasicLit, got %T", result)
		assert.Equal(t, "2", basicLit.Value)
	})

	t.Run("1 static + 1 loop returns BinaryExpr", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		ne := requireNodeEmitter(t, em)

		node := &ast_domain.TemplateNode{
			Children: []*ast_domain.TemplateNode{
				{NodeType: ast_domain.NodeText, TextContent: "static"},
				{NodeType: ast_domain.NodeElement, TagName: "div"},
			},
		}

		loopInfoByIndex := map[int]*LoopIterableInfo{
			1: {VarName: "items"},
		}

		result := ne.calculateChildCapacityExpr(node, loopInfoByIndex)
		require.NotNil(t, result)

		binExpr, ok := result.(*goast.BinaryExpr)
		require.True(t, ok, "Expected *goast.BinaryExpr, got %T", result)
		assert.Equal(t, token.ADD, binExpr.Op)

		leftLit, ok := binExpr.X.(*goast.BasicLit)
		require.True(t, ok, "Expected left to be *goast.BasicLit, got %T", binExpr.X)
		assert.Equal(t, "1", leftLit.Value)

		rightCall, ok := binExpr.Y.(*goast.CallExpr)
		require.True(t, ok, "Expected right to be *goast.CallExpr, got %T", binExpr.Y)
		lenIdent, ok := rightCall.Fun.(*goast.Ident)
		require.True(t, ok, "Expected Fun to be *goast.Ident")
		assert.Equal(t, "len", lenIdent.Name)
	})

	t.Run("only loop children starts with len call", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		ne := requireNodeEmitter(t, em)

		node := &ast_domain.TemplateNode{
			Children: []*ast_domain.TemplateNode{
				{NodeType: ast_domain.NodeElement, TagName: "div"},
			},
		}

		loopInfoByIndex := map[int]*LoopIterableInfo{
			0: {VarName: "loopVar1"},
		}

		result := ne.calculateChildCapacityExpr(node, loopInfoByIndex)
		require.NotNil(t, result)

		callExpr, ok := result.(*goast.CallExpr)
		require.True(t, ok, "Expected *goast.CallExpr, got %T", result)
		lenIdent, ok := callExpr.Fun.(*goast.Ident)
		require.True(t, ok, "Expected Fun to be *goast.Ident")
		assert.Equal(t, "len", lenIdent.Name)

		require.Len(t, callExpr.Args, 1)
		argIdent, ok := callExpr.Args[0].(*goast.Ident)
		require.True(t, ok, "Expected argument to be *goast.Ident")
		assert.Equal(t, "loopVar1", argIdent.Name)
	})

	t.Run("multiple loops produce sum of len calls", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		ne := requireNodeEmitter(t, em)

		node := &ast_domain.TemplateNode{
			Children: []*ast_domain.TemplateNode{
				{NodeType: ast_domain.NodeElement, TagName: "div"},
				{NodeType: ast_domain.NodeElement, TagName: "span"},
			},
		}

		loopInfoByIndex := map[int]*LoopIterableInfo{
			0: {VarName: "items"},
			1: {VarName: "users"},
		}

		result := ne.calculateChildCapacityExpr(node, loopInfoByIndex)
		require.NotNil(t, result)

		binExpr, ok := result.(*goast.BinaryExpr)
		require.True(t, ok, "Expected *goast.BinaryExpr, got %T", result)
		assert.Equal(t, token.ADD, binExpr.Op)

		leftCall, ok := binExpr.X.(*goast.CallExpr)
		require.True(t, ok, "Expected left to be *goast.CallExpr, got %T", binExpr.X)
		leftLenIdent, ok := leftCall.Fun.(*goast.Ident)
		require.True(t, ok)
		assert.Equal(t, "len", leftLenIdent.Name)

		rightCall, ok := binExpr.Y.(*goast.CallExpr)
		require.True(t, ok, "Expected right to be *goast.CallExpr, got %T", binExpr.Y)
		rightLenIdent, ok := rightCall.Fun.(*goast.Ident)
		require.True(t, ok)
		assert.Equal(t, "len", rightLenIdent.Name)
	})
}

func TestEmitPTextDirective(t *testing.T) {
	t.Parallel()

	t.Run("non-nillable type produces direct statements", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.ctx = NewEmitterContext()
		em.AnnotationResult = &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		}
		ne := requireNodeEmitter(t, em)

		textVarName := "myText"
		directive := &ast_domain.Directive{
			Expression: &ast_domain.Identifier{
				Name: textVarName,
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: &textVarName,
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: cachedIdent("string"),
					},
					Stringability: int(inspector_dto.StringablePrimitive),
				},
			},
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				ResolvedType: &ast_domain.ResolvedTypeInfo{
					TypeExpression: cachedIdent("string"),
				},
				Stringability: int(inspector_dto.StringablePrimitive),
			},
		}

		handled, statements, diagnostics := ne.emitPTextDirective(cachedIdent("tmpNode"), directive)
		assert.True(t, handled, "Directive should be handled")
		assert.NotEmpty(t, statements, "Expected statements for text writer")
		assert.Empty(t, diagnostics, "Expected no diagnostics")

		for _, statement := range statements {
			_, isIf := statement.(*goast.IfStmt)
			assert.False(t, isIf, "Non-nillable type should not produce an IfStmt")
		}
	})

	t.Run("nillable type produces nil-guarded statements", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.ctx = NewEmitterContext()
		em.AnnotationResult = &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		}
		ne := requireNodeEmitter(t, em)

		textVarName := "myText"
		directive := &ast_domain.Directive{
			Expression: &ast_domain.Identifier{
				Name: textVarName,
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: &textVarName,
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: &goast.StarExpr{X: cachedIdent("string")},
					},
					Stringability: int(inspector_dto.StringablePrimitive),
				},
			},
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				ResolvedType: &ast_domain.ResolvedTypeInfo{
					TypeExpression: &goast.StarExpr{X: cachedIdent("string")},
				},
				Stringability: int(inspector_dto.StringablePrimitive),
			},
		}

		handled, statements, diagnostics := ne.emitPTextDirective(cachedIdent("tmpNode"), directive)
		assert.True(t, handled, "Directive should be handled")
		assert.NotEmpty(t, statements, "Expected statements for nil-guarded text writer")
		assert.Empty(t, diagnostics, "Expected no diagnostics")

		lastStmt := statements[len(statements)-1]
		ifStmt, isIf := lastStmt.(*goast.IfStmt)
		require.True(t, isIf, "Nillable type should produce a nil-guard IfStmt")

		binExpr, ok := ifStmt.Cond.(*goast.BinaryExpr)
		require.True(t, ok, "Condition should be a BinaryExpr")
		assert.Equal(t, token.NEQ, binExpr.Op, "Condition should use != operator")
	})
}

func TestEmitPHTMLDirective(t *testing.T) {
	t.Parallel()

	t.Run("non-nillable type produces assignment statements", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.ctx = NewEmitterContext()
		em.AnnotationResult = &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		}
		ne := requireNodeEmitter(t, em)

		htmlVarName := "myHTML"
		directive := &ast_domain.Directive{
			Expression: &ast_domain.Identifier{
				Name: htmlVarName,
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: &htmlVarName,
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: cachedIdent("string"),
					},
					Stringability: int(inspector_dto.StringablePrimitive),
				},
			},
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				ResolvedType: &ast_domain.ResolvedTypeInfo{
					TypeExpression: cachedIdent("string"),
				},
				Stringability: int(inspector_dto.StringablePrimitive),
			},
		}

		handled, statements, diagnostics := ne.emitPHTMLDirective(cachedIdent("tmpNode"), directive)
		assert.True(t, handled, "Directive should be handled")
		assert.NotEmpty(t, statements, "Expected assignment statements")
		assert.Empty(t, diagnostics, "Expected no diagnostics")

		lastStmt := statements[len(statements)-1]
		_, isIf := lastStmt.(*goast.IfStmt)
		assert.False(t, isIf, "Non-nillable type should not produce an IfStmt")

		assignStmt, isAssign := lastStmt.(*goast.AssignStmt)
		require.True(t, isAssign, "Expected an AssignStmt for InnerHTML")
		assert.Equal(t, token.ASSIGN, assignStmt.Tok)
	})

	t.Run("nillable type produces nil-guarded statements", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.ctx = NewEmitterContext()
		em.AnnotationResult = &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		}
		ne := requireNodeEmitter(t, em)

		htmlVarName := "myHTML"
		directive := &ast_domain.Directive{
			Expression: &ast_domain.Identifier{
				Name: htmlVarName,
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: &htmlVarName,
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: &goast.StarExpr{X: cachedIdent("string")},
					},
					Stringability: int(inspector_dto.StringablePrimitive),
				},
			},
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				ResolvedType: &ast_domain.ResolvedTypeInfo{
					TypeExpression: &goast.StarExpr{X: cachedIdent("string")},
				},
				Stringability: int(inspector_dto.StringablePrimitive),
			},
		}

		handled, statements, diagnostics := ne.emitPHTMLDirective(cachedIdent("tmpNode"), directive)
		assert.True(t, handled, "Directive should be handled")
		assert.NotEmpty(t, statements, "Expected statements for nil-guarded HTML")
		assert.Empty(t, diagnostics, "Expected no diagnostics")

		lastStmt := statements[len(statements)-1]
		ifStmt, isIf := lastStmt.(*goast.IfStmt)
		require.True(t, isIf, "Nillable type should produce a nil-guard IfStmt")

		binExpr, ok := ifStmt.Cond.(*goast.BinaryExpr)
		require.True(t, ok, "Condition should be a BinaryExpr")
		assert.Equal(t, token.NEQ, binExpr.Op, "Condition should use != operator")
	})
}

func TestEmitCollectionInitialisers(t *testing.T) {
	t.Parallel()

	t.Run("empty node with no attrs or children returns minimal statements", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.AnnotationResult = &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		}
		ne := requireNodeEmitter(t, em)

		node := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "br",
		}

		nodeVar := cachedIdent("tmpNode")
		statements, usedStaticAttrs := initialiseCollections(t, ne, nodeVar, node, "")

		assert.Empty(t, statements, "Empty node should produce no collection init statements")
		assert.False(t, usedStaticAttrs, "Empty node should not use static attrs")
	})

	t.Run("node with static attributes produces attribute statements", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.ctx = NewEmitterContext()
		em.AnnotationResult = &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		}
		ne := requireNodeEmitter(t, em)

		node := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
			Attributes: []ast_domain.HTMLAttribute{
				{Name: "class", Value: "test"},
				{Name: "id", Value: "my-div"},
			},
		}

		nodeVar := cachedIdent("tmpNode")
		statements, usedStaticAttrs := initialiseCollections(t, ne, nodeVar, node, "")

		require.NotEmpty(t, statements, "Should produce statements for attribute allocation")

		assert.True(t, usedStaticAttrs, "All-static attributes with static emitter should use static attrs")

		foundAttrAssignment := false
		for _, statement := range statements {
			if assignStmt, ok := statement.(*goast.AssignStmt); ok {
				if len(assignStmt.Lhs) > 0 {
					if selectorExpression, ok := assignStmt.Lhs[0].(*goast.SelectorExpr); ok {
						if selectorExpression.Sel.Name == "Attributes" {
							foundAttrAssignment = true
						}
					}
				}
			}
		}
		assert.True(t, foundAttrAssignment, "Should assign to Attributes field")
	})

	t.Run("node with dynamic attributes allocates writer slice", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.ctx = NewEmitterContext()
		em.AnnotationResult = &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		}
		ne := requireNodeEmitter(t, em)

		node := (&ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
		}).SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{
				Name:       "title",
				Expression: &ast_domain.Identifier{Name: "titleVal"},
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: cachedIdent("string"),
					},
				},
			},
		})

		nodeVar := cachedIdent("tmpNode")
		statements, _ := initialiseCollections(t, ne, nodeVar, node, "")

		require.NotEmpty(t, statements, "Should produce statements for attribute writer allocation")

		foundWriterPool := false
		for _, statement := range statements {
			if assignStmt, ok := statement.(*goast.AssignStmt); ok {
				if len(assignStmt.Rhs) > 0 {
					if callExpr, ok := assignStmt.Rhs[0].(*goast.CallExpr); ok {
						if selectorExpression, ok := callExpr.Fun.(*goast.SelectorExpr); ok {
							if selectorExpression.Sel.Name == "GetAttrWriterSlice" {
								foundWriterPool = true
							}
						}
					}
				}
			}
		}
		assert.True(t, foundWriterPool, "Should call GetAttrWriterSlice for node with dynamic attributes")
	})

	t.Run("node with children allocates children slice", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.ctx = NewEmitterContext()
		em.AnnotationResult = &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		}
		ne := requireNodeEmitter(t, em)

		node := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
			Children: []*ast_domain.TemplateNode{
				{NodeType: ast_domain.NodeText, TextContent: "Hello"},
				{NodeType: ast_domain.NodeText, TextContent: "World"},
			},
		}

		nodeVar := cachedIdent("tmpNode")
		statements, _ := initialiseCollections(t, ne, nodeVar, node, "")

		require.NotEmpty(t, statements, "Should produce statements for children allocation")

		foundChildPool := false
		for _, statement := range statements {
			if assignStmt, ok := statement.(*goast.AssignStmt); ok {
				if len(assignStmt.Rhs) > 0 {
					if callExpr, ok := assignStmt.Rhs[0].(*goast.CallExpr); ok {
						if selectorExpression, ok := callExpr.Fun.(*goast.SelectorExpr); ok {
							if selectorExpression.Sel.Name == "GetChildSlice" {
								foundChildPool = true
							}
						}
					}
				}
			}
		}
		assert.True(t, foundChildPool, "Should call GetChildSlice for node with children")
	})

	t.Run("static emitter registers static attrs when all attributes are static", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.ctx = NewEmitterContext()
		em.AnnotationResult = &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		}

		se := newStaticEmitter(em)
		em.staticEmitter = se
		ne := requireNodeEmitter(t, em)

		node := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
			Attributes: []ast_domain.HTMLAttribute{
				{Name: "class", Value: "container"},
			},
		}

		nodeVar := cachedIdent("tmpNode")
		statements, usedStaticAttrs := initialiseCollections(t, ne, nodeVar, node, "scope1")

		assert.True(t, usedStaticAttrs, "Should flag that static attrs were used")
		require.NotEmpty(t, statements, "Should produce static assignment statements")

		assignStmt, ok := statements[0].(*goast.AssignStmt)
		require.True(t, ok, "First statement should be AssignStmt")
		assert.Equal(t, token.ASSIGN, assignStmt.Tok)
	})
}

func initialiseCollections(t *testing.T, ne *nodeEmitter, nodeVar *goast.Ident, node *ast_domain.TemplateNode, scopeID string) ([]goast.Stmt, bool) {
	t.Helper()
	node = materialisedInScope(t, node, scopeID, ne.emitter.config.HashedName)
	plan := ne.emitter.planner().PlanMaterialised(node, scopeID)
	statements, _ := ne.emitCollectionInitialisers(nodeVar, node, nil, &plan)
	for _, statement := range statements {
		assignment, ok := statement.(*goast.AssignStmt)
		if !ok || len(assignment.Rhs) != 1 {
			continue
		}
		if identifier, ok := assignment.Rhs[0].(*goast.Ident); ok && strings.HasPrefix(identifier.Name, staticAttrsNamePrefix) {
			return statements, true
		}
	}
	return statements, false
}

func TestExtractLoopIterables(t *testing.T) {
	t.Parallel()

	t.Run("no children with for directives returns empty result", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.AnnotationResult = &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		}
		ne := requireNodeEmitter(t, em)

		children := []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeText, TextContent: "hello"},
			{NodeType: ast_domain.NodeElement, TagName: "span"},
		}

		extractStmts, loopInfoByIndex, diagnostics := ne.extractLoopIterables(children)

		assert.Empty(t, extractStmts, "Should produce no extract statements")
		assert.Empty(t, loopInfoByIndex, "Should produce no loop info entries")
		assert.Empty(t, diagnostics, "Should produce no diagnostics")
	})

	t.Run("child with non-ForInExpr directive is skipped", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.AnnotationResult = &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		}
		ne := requireNodeEmitter(t, em)

		children := []*ast_domain.TemplateNode{
			(&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
			}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
				Expression: &ast_domain.Identifier{Name: "notAForInExpr"},
			}),
		}

		extractStmts, loopInfoByIndex, diagnostics := ne.extractLoopIterables(children)

		assert.Empty(t, extractStmts, "Should produce no extract statements for non-ForInExpr")
		assert.Empty(t, loopInfoByIndex, "Should produce no loop info for non-ForInExpr")
		assert.Empty(t, diagnostics)
	})

	t.Run("child with DirFor having ForInExpr extracts iterable", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.ctx = NewEmitterContext()
		em.AnnotationResult = &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		}

		mockExprEmitter := &mockExpressionEmitter{
			emitFunc: func(expression ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
				return cachedIdent("pageData_Items"), nil, nil
			},
		}

		ne := newNodeEmitter(em, mockExprEmitter, &mockAttributeEmitter{}, &mockAstBuilder{})

		collectionAnn := &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{
				TypeExpression: &goast.ArrayType{Elt: cachedIdent("string")},
			},
		}

		children := []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeText, TextContent: "before"},
			(&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "li",
			}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
				Expression: &ast_domain.ForInExpression{
					IndexVariable: &ast_domain.Identifier{Name: "i"},
					ItemVariable:  &ast_domain.Identifier{Name: "item"},
					Collection: &ast_domain.Identifier{
						Name:          "items",
						GoAnnotations: collectionAnn,
					},
				},
			}),
		}

		extractStmts, loopInfoByIndex, diagnostics := ne.extractLoopIterables(children)

		assert.NotEmpty(t, extractStmts, "Should produce assignment statements for extracted iterable")
		assert.Empty(t, diagnostics, "Should produce no diagnostics")

		require.Len(t, loopInfoByIndex, 1, "Should have one loop info entry")
		loopInfo, exists := loopInfoByIndex[1]
		require.True(t, exists, "Loop info should be at index 1 (second child)")

		assert.NotEmpty(t, loopInfo.VarName, "VarName should be set")
		assert.NotNil(t, loopInfo.CollectionExpression, "CollectionExpr should be set")
		assert.True(t, loopInfo.IsNillable, "Slice type should be nillable")
	})

	t.Run("multiple for-loop children each get separate loop info", func(t *testing.T) {
		t.Parallel()

		em := requireEmitter(t)
		em.ctx = NewEmitterContext()
		em.AnnotationResult = &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		}

		mockExprEmitter := &mockExpressionEmitter{
			emitFunc: func(expression ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
				return cachedIdent("mockCollection"), nil, nil
			},
		}

		ne := newNodeEmitter(em, mockExprEmitter, &mockAttributeEmitter{}, &mockAstBuilder{})

		makeForChild := func(collectionName string) *ast_domain.TemplateNode {
			return (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "li",
			}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
				Expression: &ast_domain.ForInExpression{
					ItemVariable: &ast_domain.Identifier{Name: "item"},
					Collection: &ast_domain.Identifier{
						Name: collectionName,
						GoAnnotations: &ast_domain.GoGeneratorAnnotation{
							ResolvedType: &ast_domain.ResolvedTypeInfo{
								TypeExpression: &goast.ArrayType{Elt: cachedIdent("int")},
							},
						},
					},
				},
			})
		}

		children := []*ast_domain.TemplateNode{
			makeForChild("items1"),
			{NodeType: ast_domain.NodeText, TextContent: "between"},
			makeForChild("items2"),
		}

		_, loopInfoByIndex, diagnostics := ne.extractLoopIterables(children)

		assert.Empty(t, diagnostics)
		assert.Len(t, loopInfoByIndex, 2, "Should have two loop info entries")

		_, hasIdx0 := loopInfoByIndex[0]
		_, hasIdx2 := loopInfoByIndex[2]
		assert.True(t, hasIdx0, "Should have loop info for child at index 0")
		assert.True(t, hasIdx2, "Should have loop info for child at index 2")

		assert.NotEqual(t, loopInfoByIndex[0].VarName, loopInfoByIndex[2].VarName,
			"Each loop iterable should have a unique variable name")
	})
}
