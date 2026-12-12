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
)

func TestEmit_MapLoopNamesKeyWhenOnlyItemIsUsed(t *testing.T) {
	t.Parallel()

	mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
	expressionEmitter := newExpressionEmitter(mockEmitter, newBinaryOpEmitter(mockEmitter, nil), newStringConverter())
	mockAstBuilder := &mockAstBuilder{
		emitNodeFunc: func(*nodeEmissionContext) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
			return []goast.Stmt{&goast.ExprStmt{X: &goast.CallExpr{Fun: cachedIdent("use"), Args: []goast.Expr{cachedIdent("value")}}}}, 1, nil
		},
	}
	forEmitter := newForEmitter(mockEmitter, expressionEmitter, mockAstBuilder)

	mapVar := "data"
	child := (&ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "span"}).
		SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{Expression: &ast_domain.Identifier{Name: "value"}})
	node := (&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Children: []*ast_domain.TemplateNode{child},
	}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Expression: &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: "key"},
			ItemVariable:  &ast_domain.Identifier{Name: "value"},
			Collection: &ast_domain.Identifier{
				Name: "data",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					BaseCodeGenVarName: &mapVar,
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: &goast.MapType{Key: cachedIdent("string"), Value: cachedIdent("int")},
					},
				},
			},
		},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{OriginalSourcePath: new("/test/file.pk")},
	})

	statements, diagnostics := forEmitter.emit(t.Context(), node, cachedIdent("nodes"), "", "")
	require.Empty(t, diagnostics)

	var out bytes.Buffer
	require.NoError(t, printer.Fprint(&out, token.NewFileSet(), &goast.BlockStmt{List: statements}))
	assert.Contains(t, out.String(), "value := ")
	assert.Contains(t, out.String(), "for _, key := range sortedKeys")
}

func TestBuildMapKeyExtraction_SortsNumericKeys(t *testing.T) {
	t.Parallel()

	for _, keyType := range []string{"int", "int64", "uint8", "float64"} {
		em := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
		fe := &forEmitter{emitter: em}
		statements := fe.buildMapKeyExtraction(cachedIdent("data"), cachedIdent(keyType))
		var out bytes.Buffer
		require.NoError(t, printer.Fprint(&out, token.NewFileSet(), &goast.BlockStmt{List: statements}))
		assert.Contains(t, out.String(), "slices.Sort(sortedKeys)", "%s keys are sorted with slices.Sort", keyType)
		_, hasSlicesImport := em.ctx.requiredImports["slices"]
		assert.True(t, hasSlicesImport, "slices import must be registered for %s keys", keyType)
	}

	fe := &forEmitter{}
	for _, keyType := range []goast.Expr{&goast.SelectorExpr{X: cachedIdent("pkg"), Sel: cachedIdent("Key")}, nil} {
		statements := fe.buildMapKeyExtraction(cachedIdent("data"), keyType)
		var out bytes.Buffer
		require.NoError(t, printer.Fprint(&out, token.NewFileSet(), &goast.BlockStmt{List: statements}))
		assert.Contains(t, out.String(), "sortedKeys := pikoruntime.SortedMapKeys(data)",
			"a named key type, or a named map whose key type is unknown, sorts at runtime instead of iterating in random order")
	}
}

func TestEmitterNonPanicErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("emitDeterministicMapLoopWithContext returns diagnostic for non-map type", func(t *testing.T) {
		t.Parallel()

		fe := &forEmitter{emitter: &emitter{config: EmitterConfig{SourcePath: "pages/bad.pk"}}}
		stmts, diags := fe.emitDeterministicMapLoopWithContext(t.Context(), &mapLoopContext{
			node: &ast_domain.TemplateNode{},
			collAnn: &ast_domain.GoGeneratorAnnotation{
				ResolvedType: &ast_domain.ResolvedTypeInfo{TypeExpression: cachedIdent("int")},
			},
		})
		assert.Nil(t, stmts)
		require.Len(t, diags, 1)
		assert.Equal(t, ast_domain.Error, diags[0].Severity)
	})

	t.Run("emitSafeMemberAccess and buildNilAccessDiagnostic handle non-identifier property without panicking", func(t *testing.T) {
		t.Parallel()

		em := &emitter{config: EmitterConfig{SourcePath: "pages/bad.pk"}, ctx: NewEmitterContext()}
		ee := newExpressionEmitter(em, newBinaryOpEmitter(em, nil), newStringConverter())
		member := &ast_domain.MemberExpression{
			Base:     &ast_domain.Identifier{Name: "obj"},
			Property: &ast_domain.StringLiteral{Value: "prop"},
		}
		expr, _, diags := ee.emitSafeMemberAccess(member, &ast_domain.GoGeneratorAnnotation{})
		assert.Equal(t, cachedIdent(goKeywordNil), expr)
		require.NotEmpty(t, diags)

		diagCall := ee.buildNilAccessDiagnostic(member, &ast_domain.GoGeneratorAnnotation{})
		assert.NotNil(t, diagCall)
	})

	t.Run("emitPointerToStringerIIFE falls back to ValueToString for non-pointer type", func(t *testing.T) {
		t.Parallel()

		sc := newStringConverter()
		expr := sc.emitPointerToStringerIIFE(cachedIdent("v"), &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{TypeExpression: cachedIdent("string")},
		})
		var out bytes.Buffer
		require.NoError(t, printer.Fprint(&out, token.NewFileSet(), expr))
		assert.Contains(t, out.String(), "ValueToString(v)")
	})
}
