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
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_helpers"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/render/render_dto"
)

const (
	escapingClassStatic = "lead"
	escapingClassRest   = `"quoted" & <more>`
	escapingClassWhole  = escapingClassStatic + " " + escapingClassRest
)

var (
	renderedClassAttribute = regexp.MustCompile(` class="[^"]*"`)
)

type classEscapingCase struct {
	build      func(arena *ast_domain.RenderArena) *[]byte
	node       func() *ast_domain.TemplateNode
	name       string
	wantHelper string
}

func classEscapingCases() []classEscapingCase {
	return []classEscapingCase{
		{
			name:       "static class merged with a dynamic string",
			wantHelper: "BuildClassBytes4Arena",
			node: func() *ast_domain.TemplateNode {
				return classEscapingNode(escapingClassStatic, createTypedIdentifier("rest", "string"))
			},
			build: func(arena *ast_domain.RenderArena) *[]byte {
				return generator_helpers.BuildClassBytes4Arena(arena, escapingClassStatic, " ", escapingClassRest, "")
			},
		},
		{
			name:       "dynamic string only",
			wantHelper: "ClassesFromStringBytesArena",
			node: func() *ast_domain.TemplateNode {
				return classEscapingNode("", createTypedIdentifier("whole", "string"))
			},
			build: func(arena *ast_domain.RenderArena) *[]byte {
				return generator_helpers.ClassesFromStringBytesArena(arena, escapingClassWhole)
			},
		},
		{
			name:       "static class merged with a map",
			wantHelper: mergeClassesBytesArenaHelper,
			node: func() *ast_domain.TemplateNode {
				return classEscapingNode(escapingClassStatic, createTypedIdentifier("classes", "map[string]bool"))
			},
			build: func(arena *ast_domain.RenderArena) *[]byte {
				return generator_helpers.MergeClassesBytesArena(arena, escapingClassStatic, map[string]bool{escapingClassRest: true})
			},
		},
		{
			name:       "static class merged with a bool object",
			wantHelper: "BuildClassBytes2Arena",
			node: func() *ast_domain.TemplateNode {
				return classEscapingNode(escapingClassStatic, &ast_domain.ObjectLiteral{
					Pairs:         map[string]ast_domain.Expression{escapingClassRest: createTypedIdentifier("enabled", "bool")},
					GoAnnotations: createMockAnnotationWithTypeExpr(&goast.MapType{Key: cachedIdent("string"), Value: cachedIdent("bool")}, inspector_dto.StringableNone),
				})
			},
			build: func(arena *ast_domain.RenderArena) *[]byte {
				return generator_helpers.BuildClassBytes2Arena(arena, escapingClassStatic, generator_helpers.ClassIf(true, " "+escapingClassRest))
			},
		},
	}
}

func classEscapingNode(staticClass string, dynamic ast_domain.Expression) *ast_domain.TemplateNode {
	node := createMockTemplateNode(ast_domain.NodeElement, "p", "")
	if staticClass != "" {
		node.Attributes = []ast_domain.HTMLAttribute{{Name: analysis.AttributeNameClass, Value: staticClass}}
	}
	node.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Expression: dynamic})
	return node
}

func emittedPooledBytesMethod(t *testing.T, statements []goast.Stmt) string {
	t.Helper()
	var method string
	for _, statement := range statements {
		for node := range goast.Preorder(statement) {
			call, ok := node.(*goast.CallExpr)
			if !ok {
				continue
			}
			selector, ok := call.Fun.(*goast.SelectorExpr)
			if ok && strings.HasPrefix(selector.Sel.Name, "Append") && strings.HasSuffix(selector.Sel.Name, "PooledBytes") {
				method = selector.Sel.Name
			}
		}
	}
	require.NotEmpty(t, method, "the class writer appends no pooled bytes")
	return method
}

func renderClassWriter(t *testing.T, method string, build func(arena *ast_domain.RenderArena) *[]byte) string {
	t.Helper()
	arena := ast_domain.GetArena()
	defer ast_domain.PutArena(arena)

	writer := arena.GetDirectWriter()
	writer.SetName(analysis.AttributeNameClass)
	appendMethod := reflect.ValueOf(writer).MethodByName(method)
	require.True(t, appendMethod.IsValid(), "DirectWriter has no method %s", method)
	appendMethod.Call([]reflect.Value{reflect.ValueOf(build(arena))})

	node := &ast_domain.TemplateNode{
		NodeType:         ast_domain.NodeElement,
		TagName:          "p",
		AttributeWriters: []*ast_domain.DirectWriter{writer},
	}
	rendered, err := render_domain.NewRenderOrchestrator(nil, nil, nil, nil).RenderStaticNode(t.Context(), node, render_dto.StaticRenderOptions{})
	require.NoError(t, err)
	return renderedClassAttribute.FindString(string(rendered))
}

func renderStaticClass(t *testing.T, class string) string {
	t.Helper()
	node := &ast_domain.TemplateNode{
		NodeType:      ast_domain.NodeElement,
		TagName:       "p",
		Attributes:    []ast_domain.HTMLAttribute{{Name: analysis.AttributeNameClass, Value: class}},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{IsFullyPrerenderable: true},
	}
	rendered := renderHoistedSubtree(t, render_domain.NewRenderOrchestrator(nil, nil, nil, nil), node)
	return renderedClassAttribute.FindString(rendered)
}

func TestEmitClassAttribute_EscapesLikeTheStaticClass(t *testing.T) {
	t.Parallel()

	staticOnly := renderStaticClass(t, escapingClassWhole)
	assert.Equal(t, ` class="lead &quot;quoted&quot; &amp; &lt;more&gt;"`, staticOnly)

	for _, testCase := range classEscapingCases() {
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

			statements, diagnostics := ae.emitClassAttribute(cachedIdent("node"), materialised(t, testCase.node(), midend_dto.CompileRequest{Policy: policyForSettings(foldingSettings)}))
			require.Empty(t, diagnostics)
			require.True(t, slicesContainHelperCall(statements, testCase.wantHelper), "expected a call to %s", testCase.wantHelper)

			assert.Equal(t, staticOnly, renderClassWriter(t, emittedPooledBytesMethod(t, statements), testCase.build))
		})
	}
}

func TestEmitClassAttribute_TemplateLiteralPartsArePadded(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		staticClass string
		wantHelper  string
		partCount   int
	}{
		{name: "dynamic only with one part", partCount: 1, wantHelper: "BuildClassBytes2Arena"},
		{name: "dynamic only with three parts", partCount: 3, wantHelper: "BuildClassBytes4Arena"},
		{name: "dynamic only with seven parts", partCount: 7, wantHelper: "BuildClassBytes8Arena"},
		{name: "merged with one part", staticClass: "base", partCount: 1, wantHelper: "BuildClassBytes4Arena"},
		{name: "merged with three parts", staticClass: "base", partCount: 3, wantHelper: "BuildClassBytes6Arena"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			parts := make([]goast.Expr, testCase.partCount)
			for i := range parts {
				parts[i] = cachedIdent("part")
			}
			mockExpr := &mockExpressionEmitter{
				emitTemplateLiteralPartsFunc: func(_ *ast_domain.TemplateLiteral) ([]goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
					return parts, nil, nil
				},
			}
			ae := newAttributeEmitter(&emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}, mockExpr)

			statements, diagnostics := ae.emitClassAttribute(cachedIdent("node"), materialised(t, classEscapingNode(testCase.staticClass, &ast_domain.TemplateLiteral{}), midend_dto.CompileRequest{}))
			require.Empty(t, diagnostics)
			assert.True(t, slicesContainHelperCall(statements, testCase.wantHelper), "expected a call to %s", testCase.wantHelper)
			assert.False(t, slicesContainHelperCall(statements, "BuildClassBytesVArena"))
		})
	}
}

func slicesContainHelperCall(statements []goast.Stmt, helperName string) bool {
	for _, statement := range statements {
		if containsHelperCall(statement, helperName) {
			return true
		}
	}
	return false
}
