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
	"context"
	goast "go/ast"
	"go/printer"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestEmit_BasicRangeLoop(t *testing.T) {
	t.Parallel()

	mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
	stringConv := newStringConverter()
	binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
	expressionEmitter := newExpressionEmitter(mockEmitter, binaryEmitter, stringConv)

	mockAstBuilder := &mockAstBuilder{
		emitNodeFunc: func(emitCtx *nodeEmissionContext) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
			return []goast.Stmt{
				&goast.ExprStmt{X: cachedIdent("bodyStmt")},
			}, 1, nil
		},
	}

	forEmitter := newForEmitter(mockEmitter, expressionEmitter, mockAstBuilder)

	collectionVar := "items"
	idxVar := "i"
	itemVar := "item"

	node := (&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Children: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeText, TextContent: "Hello"},
		},
	}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Expression: &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: idxVar},
			ItemVariable:  &ast_domain.Identifier{Name: itemVar},
			Collection: &ast_domain.Identifier{
				Name: "items",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: &collectionVar,
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: &goast.ArrayType{
							Elt: cachedIdent("string"),
						},
					},
				},
			},
		},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			OriginalSourcePath: new("/test/file.pp"),
		},
	})

	parentSlice := cachedIdent("nodes")
	statements, diagnostics := forEmitter.emit(context.Background(), node, parentSlice, "", "")

	require.NotEmpty(t, statements)
	assert.Empty(t, diagnostics)

	foundRange := false
	var checkStmts func([]goast.Stmt) bool
	checkStmts = func(statements []goast.Stmt) bool {
		for _, statement := range statements {
			if rangeStmt, ok := statement.(*goast.RangeStmt); ok {
				foundRange = true
				assert.NotNil(t, rangeStmt.X)
				assert.NotNil(t, rangeStmt.Body)
				return true
			}

			if ifStmt, ok := statement.(*goast.IfStmt); ok {
				if ifStmt.Body != nil && checkStmts(ifStmt.Body.List) {
					return true
				}
			}
		}
		return false
	}
	checkStmts(statements)
	assert.True(t, foundRange, "Should generate a range statement")
}

func TestEmit_UnusedLoopVars(t *testing.T) {
	t.Parallel()

	mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
	stringConv := newStringConverter()
	binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
	expressionEmitter := newExpressionEmitter(mockEmitter, binaryEmitter, stringConv)

	mockAstBuilder := &mockAstBuilder{
		emitNodeFunc: func(emitCtx *nodeEmissionContext) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {

			return []goast.Stmt{
				&goast.ExprStmt{X: &goast.BasicLit{Kind: token.STRING, Value: "\"static\""}},
			}, 1, nil
		},
	}

	forEmitter := newForEmitter(mockEmitter, expressionEmitter, mockAstBuilder)

	collectionVar := "items"
	idxVar := "i"
	itemVar := "item"

	node := (&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Children: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeText, TextContent: "Static"},
		},
	}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Expression: &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: idxVar},
			ItemVariable:  &ast_domain.Identifier{Name: itemVar},
			Collection: &ast_domain.Identifier{
				Name: "items",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: &collectionVar,
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: &goast.ArrayType{
							Elt: cachedIdent("string"),
						},
					},
				},
			},
		},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			OriginalSourcePath: new("/test/file.pp"),
		},
	})

	parentSlice := cachedIdent("nodes")
	statements, _ := forEmitter.emit(context.Background(), node, parentSlice, "", "")

	for _, statement := range statements {
		if rangeStmt, ok := statement.(*goast.RangeStmt); ok {
			assert.Nil(t, rangeStmt.Key, "an unused index is not bound")
			assert.Nil(t, rangeStmt.Value, "an unused item is not bound")
			assert.Equal(t, token.ILLEGAL, rangeStmt.Tok)
			break
		}
	}
}

func TestEmit_NilCheckForSlice(t *testing.T) {
	t.Parallel()

	mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
	stringConv := newStringConverter()
	binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
	expressionEmitter := newExpressionEmitter(mockEmitter, binaryEmitter, stringConv)

	mockAstBuilder := &mockAstBuilder{
		emitNodeFunc: func(emitCtx *nodeEmissionContext) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
			return []goast.Stmt{
				&goast.ExprStmt{X: cachedIdent("bodyStmt")},
			}, 1, nil
		},
	}

	forEmitter := newForEmitter(mockEmitter, expressionEmitter, mockAstBuilder)

	collectionVar := "items"
	idxVar := "i"
	itemVar := "item"

	node := (&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Children: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeText, TextContent: "Hello"},
		},
	}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Expression: &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: idxVar},
			ItemVariable:  &ast_domain.Identifier{Name: itemVar},
			Collection: &ast_domain.Identifier{
				Name: "items",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: &collectionVar,
					ResolvedType: &ast_domain.ResolvedTypeInfo{

						TypeExpression: &goast.StarExpr{
							X: &goast.ArrayType{
								Elt: cachedIdent("string"),
							},
						},
					},
				},
			},
		},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			OriginalSourcePath: new("/test/file.pp"),
		},
	})

	parentSlice := cachedIdent("nodes")
	statements, diagnostics := forEmitter.emit(context.Background(), node, parentSlice, "", "")

	require.NotEmpty(t, statements)
	assert.Empty(t, diagnostics)

	foundNilCheck := false
	for _, statement := range statements {
		if ifStmt, ok := statement.(*goast.IfStmt); ok {

			if binExpr, ok := ifStmt.Cond.(*goast.BinaryExpr); ok {
				if binExpr.Op == token.NEQ {
					foundNilCheck = true

					assert.NotNil(t, ifStmt.Body)
					break
				}
			}
		}
	}
	assert.True(t, foundNilCheck, "Pointer type collection should have nil check")
}

func TestEmit_MapIteration(t *testing.T) {
	t.Parallel()

	mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
	stringConv := newStringConverter()
	binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
	expressionEmitter := newExpressionEmitter(mockEmitter, binaryEmitter, stringConv)

	mockAstBuilder := &mockAstBuilder{
		emitNodeFunc: func(emitCtx *nodeEmissionContext) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
			return []goast.Stmt{
				&goast.ExprStmt{X: cachedIdent("bodyStmt")},
			}, 1, nil
		},
	}

	forEmitter := newForEmitter(mockEmitter, expressionEmitter, mockAstBuilder)

	mapVar := "data"
	keyVar := "key"
	valueVar := "value"

	node := (&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Children: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeText, TextContent: "Value"},
		},
	}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Expression: &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: keyVar},
			ItemVariable:  &ast_domain.Identifier{Name: valueVar},
			Collection: &ast_domain.Identifier{
				Name: "data",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: &mapVar,
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: &goast.MapType{
							Key:   cachedIdent("string"),
							Value: cachedIdent("int"),
						},
					},
				},
			},
		},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			OriginalSourcePath: new("/test/file.pp"),
		},
	})

	parentSlice := cachedIdent("nodes")
	statements, diagnostics := forEmitter.emit(context.Background(), node, parentSlice, "", "")

	require.NotEmpty(t, statements)
	assert.Empty(t, diagnostics)

	foundIfStmt := false
	for _, statement := range statements {
		if ifStmt, ok := statement.(*goast.IfStmt); ok {
			foundIfStmt = true
			assert.NotNil(t, ifStmt.Cond, "Map loop should have nil check")
			assert.NotNil(t, ifStmt.Body, "Map loop should have body")
			break
		}
	}
	assert.True(t, foundIfStmt, "Map iteration should generate if statement wrapper")
}

func TestEmit_LoopWithConditional(t *testing.T) {
	t.Parallel()

	mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
	stringConv := newStringConverter()
	binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
	expressionEmitter := newExpressionEmitter(mockEmitter, binaryEmitter, stringConv)

	mockAstBuilder := &mockAstBuilder{
		emitNodeFunc: func(emitCtx *nodeEmissionContext) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
			return []goast.Stmt{
				&goast.ExprStmt{X: cachedIdent("bodyStmt")},
			}, 1, nil
		},
	}

	forEmitter := newForEmitter(mockEmitter, expressionEmitter, mockAstBuilder)

	collectionVar := "items"
	conditionVar := "isVisible"
	idxVar := "i"
	itemVar := "item"

	node := (&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Children: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeText, TextContent: "Hello"},
		},
	}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Expression: &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: idxVar},
			ItemVariable:  &ast_domain.Identifier{Name: itemVar},
			Collection: &ast_domain.Identifier{
				Name: "items",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: &collectionVar,
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: &goast.ArrayType{
							Elt: cachedIdent("string"),
						},
					},
				},
			},
		},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			OriginalSourcePath: new("/test/file.pp"),
		},
	}).SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Expression: &ast_domain.Identifier{
			Name: "isVisible",
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				BaseCodeGenVarName: &conditionVar,
				ResolvedType: &ast_domain.ResolvedTypeInfo{
					TypeExpression: cachedIdent("bool"),
				},
			},
		},
	})

	parentSlice := cachedIdent("nodes")
	statements, diagnostics := forEmitter.emit(context.Background(), node, parentSlice, "", "")

	require.NotEmpty(t, statements)
	assert.Empty(t, diagnostics)

	foundRange := false
	var checkForRange func([]goast.Stmt) *goast.RangeStmt
	checkForRange = func(statements []goast.Stmt) *goast.RangeStmt {
		for _, statement := range statements {
			if rangeStmt, ok := statement.(*goast.RangeStmt); ok {
				return rangeStmt
			}

			if ifStmt, ok := statement.(*goast.IfStmt); ok {
				if ifStmt.Body != nil {
					if rangeStmt := checkForRange(ifStmt.Body.List); rangeStmt != nil {
						return rangeStmt
					}
				}
			}
		}
		return nil
	}

	rangeStmt := checkForRange(statements)
	if rangeStmt != nil {
		foundRange = true

		if rangeStmt.Body != nil && len(rangeStmt.Body.List) > 0 {
			hasIfInBody := false
			for _, bodyStmt := range rangeStmt.Body.List {
				if _, ok := bodyStmt.(*goast.IfStmt); ok {
					hasIfInBody = true
					break
				}
			}
			assert.True(t, hasIfInBody, "Loop body should contain if statement for p-if directive")
		}
	}
	assert.True(t, foundRange, "Should generate range statement")
}

func TestEmit_InvalidExpression(t *testing.T) {
	t.Parallel()

	mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
	stringConv := newStringConverter()
	binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
	expressionEmitter := newExpressionEmitter(mockEmitter, binaryEmitter, stringConv)

	mockAstBuilder := &mockAstBuilder{}
	forEmitter := newForEmitter(mockEmitter, expressionEmitter, mockAstBuilder)

	varName := "items"
	node := (&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
	}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Expression: &ast_domain.Identifier{
			Name: "items",
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				BaseCodeGenVarName: &varName,
			},
		},
		RawExpression: "items",
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			OriginalSourcePath: new("/test/file.pp"),
		},
	})

	parentSlice := cachedIdent("nodes")
	statements, diagnostics := forEmitter.emit(context.Background(), node, parentSlice, "", "")

	assert.Empty(t, statements, "Should not generate statements for invalid expression")
	require.NotEmpty(t, diagnostics, "Should have diagnostic for invalid expression")
	assert.Equal(t, ast_domain.Error, diagnostics[0].Severity)
	assert.Contains(t, diagnostics[0].Message, "ForInExpr")
}

func TestIsInvocationLoopDependentRecursive(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		invocation       *annotator_dto.PartialInvocation
		invocationsByKey map[string]*annotator_dto.PartialInvocation
		name             string
		want             bool
	}{
		{
			name: "loop-independent (all static props)",
			invocation: &annotator_dto.PartialInvocation{
				InvocationKey: "key1",
				PassedProps: map[string]ast_domain.PropValue{
					"title": {
						Expression:      &ast_domain.StringLiteral{Value: "Static Title"},
						IsLoopDependent: false,
					},
					"count": {
						Expression:      &ast_domain.IntegerLiteral{Value: 42},
						IsLoopDependent: false,
					},
				},
			},
			invocationsByKey: map[string]*annotator_dto.PartialInvocation{},
			want:             false,
		},
		{
			name: "loop-dependent (one prop depends on loop var)",
			invocation: &annotator_dto.PartialInvocation{
				InvocationKey: "key2",
				PassedProps: map[string]ast_domain.PropValue{
					"title": {
						Expression:      &ast_domain.StringLiteral{Value: "Static"},
						IsLoopDependent: false,
					},
					"itemName": {
						Expression:      &ast_domain.Identifier{Name: "item"},
						IsLoopDependent: true,
					},
				},
			},
			invocationsByKey: map[string]*annotator_dto.PartialInvocation{},
			want:             true,
		},
		{
			name: "loop-dependent (multiple loop-dependent props)",
			invocation: &annotator_dto.PartialInvocation{
				InvocationKey: "key3",
				PassedProps: map[string]ast_domain.PropValue{
					"index": {
						Expression:      &ast_domain.Identifier{Name: "i"},
						IsLoopDependent: true,
					},
					"value": {
						Expression:      &ast_domain.Identifier{Name: "item"},
						IsLoopDependent: true,
					},
				},
			},
			invocationsByKey: map[string]*annotator_dto.PartialInvocation{},
			want:             true,
		},
		{
			name: "empty props (loop-independent)",
			invocation: &annotator_dto.PartialInvocation{
				InvocationKey: "key4",
				PassedProps:   map[string]ast_domain.PropValue{},
			},
			invocationsByKey: map[string]*annotator_dto.PartialInvocation{},
			want:             false,
		},
		{
			name: "loop-dependent via dependency chain",
			invocation: &annotator_dto.PartialInvocation{
				InvocationKey: "child_key",
				PassedProps: map[string]ast_domain.PropValue{
					"prop": {
						Expression:      &ast_domain.Identifier{Name: "state"},
						IsLoopDependent: false,
					},
				},
				DependsOn: []string{"parent_key"},
			},
			invocationsByKey: map[string]*annotator_dto.PartialInvocation{
				"parent_key": {
					InvocationKey: "parent_key",
					PassedProps: map[string]ast_domain.PropValue{
						"item_id": {
							Expression:      &ast_domain.Identifier{Name: "item"},
							IsLoopDependent: true,
						},
					},
				},
			},
			want: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			visited := make(map[string]bool)
			got := isInvocationLoopDependentRecursive(tc.invocation, tc.invocationsByKey, visited)

			assert.Equal(t, tc.want, got, "Loop dependency detection for %s", tc.name)
		})
	}
}

func BenchmarkEmit_BasicLoop(b *testing.B) {
	mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
	stringConv := newStringConverter()
	binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
	expressionEmitter := newExpressionEmitter(mockEmitter, binaryEmitter, stringConv)

	mockAstBuilder := &mockAstBuilder{
		emitNodeFunc: func(emitCtx *nodeEmissionContext) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
			return []goast.Stmt{
				&goast.ExprStmt{X: cachedIdent("bodyStmt")},
			}, 1, nil
		},
	}

	forEmitter := newForEmitter(mockEmitter, expressionEmitter, mockAstBuilder)

	collectionVar := "items"
	idxVar := "i"
	itemVar := "item"

	node := (&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Children: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeText, TextContent: "Hello"},
		},
	}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Expression: &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: idxVar},
			ItemVariable:  &ast_domain.Identifier{Name: itemVar},
			Collection: &ast_domain.Identifier{
				Name: "items",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: &collectionVar,
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: &goast.ArrayType{
							Elt: cachedIdent("string"),
						},
					},
				},
			},
		},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			OriginalSourcePath: new("/test/file.pp"),
		},
	})

	parentSlice := cachedIdent("nodes")
	ctx := context.Background()

	b.ResetTimer()
	for b.Loop() {
		_, _ = forEmitter.emit(ctx, node, parentSlice, "", "")
	}
}

func TestDetermineLoopVarNames(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		node        *ast_domain.TemplateNode
		forExpr     *ast_domain.ForInExpression
		wantIdxVar  string
		wantItemVar string
	}{
		{
			name: "both vars unused become blank identifiers",
			node: &ast_domain.TemplateNode{
				NodeType:    ast_domain.NodeElement,
				TagName:     "div",
				TextContent: "Static text",
			},
			forExpr: &ast_domain.ForInExpression{
				IndexVariable: &ast_domain.Identifier{Name: "i"},
				ItemVariable:  &ast_domain.Identifier{Name: "item"},
			},
			wantIdxVar:  "_",
			wantItemVar: "_",
		},
		{
			name: "index variable used in dynamic attribute",
			node: (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
			}).SetDynamicAttributes([]ast_domain.DynamicAttribute{
				{
					Name:       "data-index",
					Expression: &ast_domain.Identifier{Name: "i"},
				},
			}),
			forExpr: &ast_domain.ForInExpression{
				IndexVariable: &ast_domain.Identifier{Name: "i"},
				ItemVariable:  &ast_domain.Identifier{Name: "item"},
			},
			wantIdxVar:  "i",
			wantItemVar: "_",
		},
		{
			name: "item variable used in dynamic attribute",
			node: (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
			}).SetDynamicAttributes([]ast_domain.DynamicAttribute{
				{
					Name:       "data-value",
					Expression: &ast_domain.Identifier{Name: "item"},
				},
			}),
			forExpr: &ast_domain.ForInExpression{
				IndexVariable: &ast_domain.Identifier{Name: "i"},
				ItemVariable:  &ast_domain.Identifier{Name: "item"},
			},
			wantIdxVar:  "_",
			wantItemVar: "item",
		},
		{
			name: "both vars used in subtree",
			node: (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
			}).SetDynamicAttributes([]ast_domain.DynamicAttribute{
				{
					Name:       "data-index",
					Expression: &ast_domain.Identifier{Name: "i"},
				},
				{
					Name:       "data-value",
					Expression: &ast_domain.Identifier{Name: "item"},
				},
			}),
			forExpr: &ast_domain.ForInExpression{
				IndexVariable: &ast_domain.Identifier{Name: "i"},
				ItemVariable:  &ast_domain.Identifier{Name: "item"},
			},
			wantIdxVar:  "i",
			wantItemVar: "item",
		},
		{
			name: "nil index variable produces blank identifier",
			node: (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
			}).SetDynamicAttributes([]ast_domain.DynamicAttribute{
				{
					Name:       "data-value",
					Expression: &ast_domain.Identifier{Name: "item"},
				},
			}),
			forExpr: &ast_domain.ForInExpression{
				IndexVariable: nil,
				ItemVariable:  &ast_domain.Identifier{Name: "item"},
			},
			wantIdxVar:  "_",
			wantItemVar: "item",
		},
		{
			name: "nil item variable produces blank identifier",
			node: (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
			}).SetDynamicAttributes([]ast_domain.DynamicAttribute{
				{
					Name:       "data-index",
					Expression: &ast_domain.Identifier{Name: "i"},
				},
			}),
			forExpr: &ast_domain.ForInExpression{
				IndexVariable: &ast_domain.Identifier{Name: "i"},
				ItemVariable:  nil,
			},
			wantIdxVar:  "i",
			wantItemVar: "_",
		},
		{
			name: "item read only by p-scaffold is bound",
			node: (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
			}).SetDirective(ast_domain.DirectiveScaffold, &ast_domain.Directive{Expression: &ast_domain.Identifier{Name: "item"}}),
			forExpr: &ast_domain.ForInExpression{
				IndexVariable: &ast_domain.Identifier{Name: "i"},
				ItemVariable:  &ast_domain.Identifier{Name: "item"},
			},
			wantIdxVar:  "_",
			wantItemVar: "item",
		},
		{
			name: "item read only by a nested p-for collection is bound",
			node: &ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
				Children: []*ast_domain.TemplateNode{(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "span",
				}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{Expression: &ast_domain.ForInExpression{
					ItemVariable: &ast_domain.Identifier{Name: "child"},
					Collection: &ast_domain.MemberExpression{
						Base:     &ast_domain.Identifier{Name: "item"},
						Property: &ast_domain.Identifier{Name: "Children"},
					},
				}})},
			},
			forExpr: &ast_domain.ForInExpression{
				ItemVariable: &ast_domain.Identifier{Name: "item"},
			},
			wantIdxVar:  "_",
			wantItemVar: "item",
		},
		{
			name: "member property named like the item is not a read",
			node: (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
			}).SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{Expression: &ast_domain.MemberExpression{
				Base:     &ast_domain.Identifier{Name: "state"},
				Property: &ast_domain.Identifier{Name: "Heading"},
			}}),
			forExpr: &ast_domain.ForInExpression{
				ItemVariable: &ast_domain.Identifier{Name: "Heading"},
			},
			wantIdxVar:  "_",
			wantItemVar: "_",
		},
		{
			name: "item shadowed by a nested p-for is not a read",
			node: &ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
				Children: []*ast_domain.TemplateNode{(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "span",
				}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{Expression: &ast_domain.ForInExpression{
					ItemVariable: &ast_domain.Identifier{Name: "item"},
					Collection:   &ast_domain.Identifier{Name: "names"},
				}}).SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{Expression: &ast_domain.Identifier{Name: "item"}})},
			},
			forExpr: &ast_domain.ForInExpression{
				ItemVariable: &ast_domain.Identifier{Name: "item"},
			},
			wantIdxVar:  "_",
			wantItemVar: "_",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
			stringConv := newStringConverter()
			binaryEmitter := newBinaryOpEmitter(mockEmitter, nil)
			expressionEmitter := newExpressionEmitter(mockEmitter, binaryEmitter, stringConv)
			mockAstBuilder := &mockAstBuilder{}
			fe := newForEmitter(mockEmitter, expressionEmitter, mockAstBuilder)

			idxVar, itemVar := fe.determineLoopVarNames(tc.node, tc.forExpr)

			assert.Equal(t, tc.wantIdxVar, idxVar, "index variable name")
			assert.Equal(t, tc.wantItemVar, itemVar, "item variable name")
		})
	}
}

func TestRangeStatement(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		key   string
		value string
		want  string
	}{
		{name: "both variables read", key: "index", value: "item", want: "for index, item := range items {\n}"},
		{name: "only the item read", key: BlankIdentifier, value: "item", want: "for _, item := range items {\n}"},
		{name: "only the index read", key: "index", value: BlankIdentifier, want: "for index, _ := range items {\n}"},
		{name: "neither read, as in a hoisted body", key: BlankIdentifier, value: BlankIdentifier, want: "for range items {\n}"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var buffer bytes.Buffer
			require.NoError(t, printer.Fprint(&buffer, token.NewFileSet(), rangeStatement(testCase.key, testCase.value, cachedIdent("items"), nil)))
			assert.Equal(t, testCase.want, buffer.String())
		})
	}
}
