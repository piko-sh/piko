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
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestBuildStyleExpression_LowersStringObjectToSortedDeclarations(t *testing.T) {
	t.Parallel()

	stringMap := func() *ast_domain.GoGeneratorAnnotation {
		return createMockAnnotationWithTypeExpr(&goast.MapType{Key: cachedIdent("string"), Value: cachedIdent("string")}, inspector_dto.StringableNone)
	}

	testCases := []struct {
		name        string
		staticStyle string
		pairs       map[string]ast_domain.Expression
		annotation  *ast_domain.GoGeneratorAnnotation
		want        string
		withoutFold bool
	}{
		{
			name:  "two properties",
			pairs: map[string]ast_domain.Expression{"font-size": createTypedIdentifier("size", "string"), "background-color": createTypedIdentifier("colour", "string")},
			want:  `pikoruntime.StyleDeclarations2Arena(arena, "background-color", colour, "font-size", size)`,
		},
		{
			name:        "static declarations merged and replaced at build time",
			staticStyle: "margin: 0; color: red",
			pairs:       map[string]ast_domain.Expression{"color": createTypedIdentifier("colour", "string")},
			want:        `pikoruntime.StyleDeclarations2Arena(arena, "color", colour, "margin", "0")`,
		},
		{
			name:  "camel case keys keep their order in kebab case",
			pairs: map[string]ast_domain.Expression{"fontSize": createTypedIdentifier("size", "string"), "zIndex": createTypedIdentifier("layer", "string"), "color": createTypedIdentifier("colour", "string")},
			want:  `pikoruntime.StyleDeclarations4Arena(arena, "color", colour, "font-size", size, "z-index", layer, "", "")`,
		},
		{
			name:  "keys whose kebab case reorders keep the runtime merge",
			pairs: map[string]ast_domain.Expression{"fontSize": createTypedIdentifier("size", "string"), "font-weight": createTypedIdentifier("weight", "string")},
			want:  `pikoruntime.StylesFromStringMapBytesArena(arena, styles)`,
		},
		{
			name:       "object of any values keeps the runtime merge",
			pairs:      map[string]ast_domain.Expression{"color": createTypedIdentifier("colour", "string")},
			annotation: createMockAnnotationWithTypeExpr(&goast.MapType{Key: cachedIdent("string"), Value: cachedIdent("any")}, inspector_dto.StringableNone),
			want:       `pikoruntime.MergeStylesBytesArena(arena, styles)`,
		},
		{
			name:        "an object with the style fold not selected keeps the runtime merge",
			pairs:       map[string]ast_domain.Expression{"color": createTypedIdentifier("colour", "string")},
			want:        `pikoruntime.StylesFromStringMapBytesArena(arena, styles)`,
			withoutFold: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			mockExpr := &mockExpressionEmitter{
				emitFunc: func(expression ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
					switch typed := expression.(type) {
					case *ast_domain.Identifier:
						return cachedIdent(typed.Name), nil, nil
					case *ast_domain.StringLiteral:
						return strLit(typed.Value), nil, nil
					}
					return cachedIdent("styles"), nil, nil
				},
			}
			settings := foldingSettings
			settings.FoldStyleObjects = allKindsWhen(!testCase.withoutFold)
			ae := newAttributeEmitter(&emitter{ctx: NewEmitterContext()}, mockExpr)
			annotation := testCase.annotation
			if annotation == nil {
				annotation = stringMap()
			}
			node := createMockTemplateNode(ast_domain.NodeElement, "div", "")
			if testCase.staticStyle != "" {
				node.Attributes = []ast_domain.HTMLAttribute{{Name: "style", Value: testCase.staticStyle}}
			}
			node.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{Expression: &ast_domain.ObjectLiteral{Pairs: testCase.pairs, GoAnnotations: annotation}})
			staticStyle, dynamicExpr := analysis.WrittenStyle(materialised(t, node, midend_dto.CompileRequest{Policy: policyForSettings(settings)}))

			styleExpr, _, diagnostics := ae.buildStyleExpression(staticStyle, dynamicExpr)

			assert.Empty(t, diagnostics)
			var buffer bytes.Buffer
			require.NoError(t, printer.Fprint(&buffer, token.NewFileSet(), styleExpr))
			assert.Equal(t, testCase.want, buffer.String())
		})
	}
}

func TestStyleDeclarationsCall_UsesTheVariadicHelperBeyondFourDeclarations(t *testing.T) {
	t.Parallel()

	declarations := make([]styleDeclaration, 5)
	for i := range declarations {
		declarations[i] = styleDeclaration{name: string(rune('a' + i)), value: strLit("1")}
	}

	call, ok := styleDeclarationsCall(declarations).(*goast.CallExpr)
	require.True(t, ok)
	selector, ok := call.Fun.(*goast.SelectorExpr)
	require.True(t, ok)
	assert.Equal(t, styleDeclarationsVHelper, selector.Sel.Name)
	assert.Len(t, call.Args, 11)
}
