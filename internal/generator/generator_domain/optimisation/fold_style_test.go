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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
)

func styleDirective(expression ast_domain.Expression) *ast_domain.Directive {
	return &ast_domain.Directive{Type: ast_domain.DirectiveStyle, Expression: expression}
}

func TestFoldStyleObjects(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		node        func() *ast_domain.TemplateNode
		name        string
		want        string
		wantFolded  int
		wantRefused int
		withoutFold bool
	}{
		{
			name: "an object of string values becomes declarations sorted by property",
			node: func() *ast_domain.TemplateNode {
				return element("p").SetDirective(ast_domain.DirectiveStyle, styleDirective(objectOf("string", map[string]ast_domain.Expression{
					"font-size":        &ast_domain.Identifier{Name: "size"},
					"background-color": &ast_domain.Identifier{Name: "colour"},
				})))
			},
			want:       `styleDeclarations("background-color": colour, "font-size": size)`,
			wantFolded: 1,
		},
		{
			name: "static declarations are parsed and a property the object sets replaces the static one",
			node: func() *ast_domain.TemplateNode {
				return withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "style", Value: "margin: 0; color: red"}).
					SetDirective(ast_domain.DirectiveStyle, styleDirective(objectOf("string", map[string]ast_domain.Expression{"color": &ast_domain.Identifier{Name: "colour"}})))
			},
			want:       `styleDeclarations("color": colour, "margin": "0")`,
			wantFolded: 1,
		},
		{
			name: "camel case keys keep their order in kebab case",
			node: func() *ast_domain.TemplateNode {
				return element("p").SetDirective(ast_domain.DirectiveStyle, styleDirective(objectOf("string", map[string]ast_domain.Expression{
					"fontSize": &ast_domain.Identifier{Name: "size"},
					"zIndex":   &ast_domain.Identifier{Name: "layer"},
					"color":    &ast_domain.Identifier{Name: "colour"},
				})))
			},
			want:       `styleDeclarations("color": colour, "font-size": size, "z-index": layer)`,
			wantFolded: 1,
		},
		{
			name: "a dynamic style attribute folds where the writer reads it",
			node: func() *ast_domain.TemplateNode {
				return withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "style", Value: "margin: 0"}).SetDynamicAttributes([]ast_domain.DynamicAttribute{
					{Name: "style", Expression: objectOf("string", map[string]ast_domain.Expression{"color": &ast_domain.Identifier{Name: "colour"}})},
				})
			},
			want:       `styleDeclarations("color": colour, "margin": "0")`,
			wantFolded: 1,
		},
		{
			name: "keys whose kebab case reorders are refused and keep the runtime merge",
			node: func() *ast_domain.TemplateNode {
				return element("p").SetDirective(ast_domain.DirectiveStyle, styleDirective(objectOf("string", map[string]ast_domain.Expression{
					"fontSize":    &ast_domain.Identifier{Name: "size"},
					"font-weight": &ast_domain.Identifier{Name: "weight"},
				})))
			},
			want:        `{"font-weight": weight, "fontSize": size}`,
			wantRefused: 1,
		},
		{
			name: "an object of any values keeps the runtime merge",
			node: func() *ast_domain.TemplateNode {
				return element("p").SetDirective(ast_domain.DirectiveStyle, styleDirective(objectOf("any", map[string]ast_domain.Expression{"color": &ast_domain.Identifier{Name: "colour"}})))
			},
			want: `{"color": colour}`,
		},
		{
			name: "an object is left alone when the row is not selected",
			node: func() *ast_domain.TemplateNode {
				return withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "style", Value: "margin: 0"}).
					SetDirective(ast_domain.DirectiveStyle, styleDirective(objectOf("string", map[string]ast_domain.Expression{"color": &ast_domain.Identifier{Name: "colour"}})))
			},
			want:        `staticMerge("margin: 0", {"color": colour})`,
			withoutFold: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			original := testCase.node()
			before := dumpOf(t, original)

			result := foldRoots(t, foldingPasses(t, true, !testCase.withoutFold), original)

			folded := result.Template.RootNodes[0]
			slot := DynamicStyleExpression(folded)
			require.NotNil(t, slot)
			assert.Equal(t, testCase.want, (*slot).String())
			_, hasStaticStyle := folded.GetAttribute(AttributeNameStyle)
			assert.False(t, hasStaticStyle, "the style writer owns the static style")
			assert.Equal(t, testCase.wantFolded, result.Report.Rewrites[FoldStyleObjects])
			assert.Equal(t, testCase.wantRefused, result.Report.Refused[FoldStyleObjects])
			assert.Equal(t, before, dumpOf(t, original), "the input node is never written")
		})
	}
}

func TestFoldStyleObjects_LeavesAStyleOnlyPShowWritesAlone(t *testing.T) {
	t.Parallel()

	node := withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "style", Value: "color: red"}).
		SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{Type: ast_domain.DirectiveShow, Expression: &ast_domain.Identifier{Name: "visible"}})

	result := foldRoots(t, foldingPasses(t, true, true), node)

	assert.Zero(t, result.Report.Rewrites[FoldStyleObjects])
	static, dynamic := WrittenStyle(result.Template.RootNodes[0])
	assert.Equal(t, "color: red", static)
	assert.Nil(t, dynamic)
}

func TestFoldStyleObjects_IsIdempotent(t *testing.T) {
	t.Parallel()

	node := withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "style", Value: "margin: 0"}).
		SetDirective(ast_domain.DirectiveStyle, styleDirective(objectOf("string", map[string]ast_domain.Expression{"color": &ast_domain.Identifier{Name: "colour"}})))
	result := foldRoots(t, foldingPasses(t, false, true), node)
	once := dumpOf(t, result.Template.RootNodes...)

	again := rerunRow(t, result, FoldStyleObjects)

	assert.Zero(t, again)
	assert.Equal(t, once, dumpOf(t, result.Template.RootNodes...))
}
