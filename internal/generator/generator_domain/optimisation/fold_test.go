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

package optimisation

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_helpers"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/render/render_dto"
)

func itemMember(property string) ast_domain.Expression {
	return &ast_domain.MemberExpression{Base: &ast_domain.Identifier{Name: "item"}, Property: &ast_domain.Identifier{Name: property}}
}

func TestFoldedForms_TheWalkersTheEmitterCallsSeeInsideThem(t *testing.T) {
	t.Parallel()

	item := withAttributes(element("li"), ast_domain.HTMLAttribute{Name: "class", Value: "row"}, ast_domain.HTMLAttribute{Name: "style", Value: "margin: 0"})
	item.SetDirective(ast_domain.DirectiveFor, loopDirective("item"))
	item.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Type: ast_domain.DirectiveClass, Expression: objectOf("bool", map[string]ast_domain.Expression{"on": itemMember("on")})})
	item.SetDirective(ast_domain.DirectiveStyle, styleDirective(objectOf("string", map[string]ast_domain.Expression{"color": itemMember("colour")})))

	folded := foldRoots(t, foldingPasses(t, true, true), item).Template.RootNodes[0]
	require.IsType(t, &ClassParts{}, *DynamicClassExpression(folded))
	require.IsType(t, &StyleDeclarations{}, *DynamicStyleExpression(folded))

	body := *folded
	body.SetDirective(ast_domain.DirectiveFor, nil)
	assert.True(t, ast_domain.LoopBodyUsesNames(&body, []string{"item"}), "a loop variable read only in the folded forms is a read")
	assert.True(t, ast_domain.UsesNames(&body, []string{"item"}))
	assert.False(t, ast_domain.UsesNames(&body, []string{"on", "colour"}), "a member name is not a read of that name")

	dump := dumpOf(t, folded)
	assert.Contains(t, dump, `classParts("row", item.on ? "on")`)
	assert.Contains(t, dump, `styleDeclarations("color": item.colour, "margin": "0")`)
	assert.Equal(t, dump, dumpOf(t, folded.DeepClone()), "a deep clone keeps the folded forms")
	assert.Equal(t, dump, dumpOf(t, folded.Clone()), "a clone keeps the folded forms")
	assert.Equal(t, ast_domain.SerialiseNodeStringWithoutAttributes(folded), ast_domain.SerialiseNodeStringWithoutAttributes(folded.DeepClone()))

	renamed := (*DynamicClassExpression(folded)).TransformIdentifiers(strings.ToUpper)
	assert.Equal(t, `classParts("row", ITEM.ON ? "on")`, renamed.String())
}

func FuzzFoldClassMatchesRuntimeMerge(f *testing.F) {
	f.Add("nav-link", "active", true, "", false)
	f.Add("card", "card--active", true, "card--error", true)
	f.Add("", "b", true, "a", true)
	f.Add("x y", "y z", true, "x", false)
	f.Add("a&b", `"q"`, true, "<", true)
	f.Fuzz(func(t *testing.T, static, firstKey string, firstValue bool, secondKey string, secondValue bool) {
		object := objectOf("bool", map[string]ast_domain.Expression{
			firstKey:  &ast_domain.Identifier{Name: "first"},
			secondKey: &ast_domain.Identifier{Name: "second"},
		})
		scope := map[string]any{"first": firstValue, "second": secondValue}
		node := element("div").SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Type: ast_domain.DirectiveClass, Expression: object})
		if static != "" {
			node.Attributes = []ast_domain.HTMLAttribute{{Name: AttributeNameClass, Value: static}}
		}
		parts, ok := (*DynamicClassExpression(foldRoots(t, foldingPasses(t, true, false), node).Template.RootNodes[0])).(*ClassParts)
		require.True(t, ok, "an object of bool values always folds")

		arena := ast_domain.GetArena()
		defer ast_domain.PutArena(arena)
		classes := map[string]bool{}
		for key, value := range evaluatedObject(t, object, scope) {
			flag, isBool := value.(bool)
			require.True(t, isBool)
			classes[key] = flag
		}
		before := generator_helpers.MergeClassesBytesArena(arena, classes)
		if static != "" {
			before = generator_helpers.MergeClassesBytesArena(arena, static, classes)
		}
		after := generator_helpers.BuildClassBytesVArena(arena, classPartsAsGenerated(t, parts, scope)...)

		assert.Equal(t, renderedWith(t, AttributeNameClass, before), renderedWith(t, AttributeNameClass, after))
	})
}

func FuzzFoldStyleMatchesRuntimeMerge(f *testing.F) {
	f.Add("color: red; margin: 0", "color", "blue", "padding", "1px")
	f.Add("", "background-color", "  ", "font-size", "16px")
	f.Add("font-size: 12px", "fontSize", "14px", "margin", "")
	f.Add("a:1;a:2", "a", "", "b", "x")
	f.Add("content: '<b>'", "color", `"red"`, "width", "1px")
	f.Fuzz(func(t *testing.T, static, firstKey, firstValue, secondKey, secondValue string) {
		object := objectOf("string", map[string]ast_domain.Expression{
			firstKey:  &ast_domain.Identifier{Name: "first"},
			secondKey: &ast_domain.Identifier{Name: "second"},
		})
		scope := map[string]any{"first": firstValue, "second": secondValue}
		node := element("div").SetDirective(ast_domain.DirectiveStyle, styleDirective(object))
		if static != "" {
			node.Attributes = []ast_domain.HTMLAttribute{{Name: AttributeNameStyle, Value: static}}
		}
		declarations, ok := (*DynamicStyleExpression(foldRoots(t, foldingPasses(t, false, true), node).Template.RootNodes[0])).(*StyleDeclarations)
		if !ok {
			return
		}

		arena := ast_domain.GetArena()
		defer ast_domain.PutArena(arena)
		styles := map[string]string{}
		for key, value := range evaluatedObject(t, object, scope) {
			text, isString := value.(string)
			require.True(t, isString)
			styles[key] = text
		}
		before := generator_helpers.StylesFromStringMapBytesArena(arena, styles)
		if static != "" {
			before = generator_helpers.MergeStylesBytesArena(arena, static, styles)
		}
		namesAndValues := make([]string, 0, 2*len(declarations.Declarations))
		for _, declaration := range declarations.Declarations {
			namesAndValues = append(namesAndValues, declaration.Property, evaluated[string](t, declaration.Value, scope))
		}
		after := generator_helpers.StyleDeclarationsVArena(arena, namesAndValues...)

		assert.Equal(t, renderedWith(t, AttributeNameStyle, before), renderedWith(t, AttributeNameStyle, after))
	})
}

func evaluatedObject(t *testing.T, object *ast_domain.ObjectLiteral, scope map[string]any) map[string]any {
	t.Helper()
	values, ok := ast_domain.EvaluateExpression(object, scope).(map[string]any)
	require.True(t, ok)
	return values
}

func evaluated[T any](t *testing.T, expression ast_domain.Expression, scope map[string]any) T {
	t.Helper()
	value, ok := ast_domain.EvaluateExpression(expression, scope).(T)
	require.True(t, ok, "%s evaluates to %T", expression, value)
	return value
}

func classPartsAsGenerated(t *testing.T, folded *ClassParts, scope map[string]any) []string {
	t.Helper()
	parts := make([]string, 0, len(folded.Parts)+1)
	if folded.Static != "" {
		parts = append(parts, folded.Static)
	}
	for _, part := range folded.Parts {
		class := part.Class
		if len(parts) > 0 {
			class = " " + class
		}
		parts = append(parts, generator_helpers.ClassIf(evaluated[bool](t, part.Condition, scope), class))
	}
	return parts
}

func renderedWith(t *testing.T, name string, value *[]byte) string {
	t.Helper()
	node := element("div")
	if value != nil {
		node.Attributes = []ast_domain.HTMLAttribute{{Name: name, Value: ast_domain.EscapeStaticHTML(string(*value))}}
	}
	rendered, err := render_domain.NewRenderOrchestrator(nil, nil, nil, nil).RenderStaticNode(t.Context(), node, render_dto.StaticRenderOptions{})
	require.NoError(t, err)
	return string(rendered)
}
