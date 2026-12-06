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
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
)

func mapAnnotation(key, value string) *ast_domain.GoGeneratorAnnotation {
	return &ast_domain.GoGeneratorAnnotation{ResolvedType: &ast_domain.ResolvedTypeInfo{
		TypeExpression: &goast.MapType{Key: goast.NewIdent(key), Value: goast.NewIdent(value)},
	}}
}

func objectOf(valueType string, pairs map[string]ast_domain.Expression) *ast_domain.ObjectLiteral {
	return &ast_domain.ObjectLiteral{Pairs: pairs, GoAnnotations: mapAnnotation("string", valueType)}
}

func foldingPasses(t testing.TB, class, style bool) Set {
	t.Helper()
	passes, err := Select(generator_dto.ProductionPolicy(generator_dto.EmissionSettings{FoldClassObjects: class, FoldStyleObjects: style}), ComponentPage)
	require.NoError(t, err)
	return passes
}

func foldRoots(t testing.TB, passes Set, roots ...*ast_domain.TemplateNode) *Result {
	t.Helper()
	result, err := Run(t.Context(), nil, Input{
		Template:      &ast_domain.TemplateAST{RootNodes: roots},
		MainComponent: &annotator_dto.VirtualComponent{HashedName: testMainScope, IsPage: true},
		Passes:        passes,
	})
	require.NoError(t, err)
	return result
}

func dumpOf(t testing.TB, roots ...*ast_domain.TemplateNode) string {
	t.Helper()
	return ast_domain.DumpAST(t.Context(), &ast_domain.TemplateAST{RootNodes: roots})
}

func TestFoldClassObjects(t *testing.T) {
	t.Parallel()

	boolObject := func() *ast_domain.ObjectLiteral {
		return objectOf("bool", map[string]ast_domain.Expression{
			"card--error":  &ast_domain.Identifier{Name: "hasError"},
			"card--active": &ast_domain.Identifier{Name: "isActive"},
		})
	}
	testCases := []struct {
		node        func() *ast_domain.TemplateNode
		name        string
		want        string
		wantFolded  int
		withoutFold bool
	}{
		{
			name: "a p-class object of bool values over the static class becomes sorted class parts",
			node: func() *ast_domain.TemplateNode {
				return withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "class", Value: "card"}).
					SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Type: ast_domain.DirectiveClass, Expression: boolObject()})
			},
			want:       `classParts("card", isActive ? "card--active", hasError ? "card--error")`,
			wantFolded: 1,
		},
		{
			name: "an object without a static class folds alone",
			node: func() *ast_domain.TemplateNode {
				return element("p").SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Type: ast_domain.DirectiveClass, Expression: boolObject()})
			},
			want:       `classParts("", isActive ? "card--active", hasError ? "card--error")`,
			wantFolded: 1,
		},
		{
			name: "a dynamic class attribute of bool values folds where the writer reads it",
			node: func() *ast_domain.TemplateNode {
				return withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "class", Value: "card"}).SetDynamicAttributes([]ast_domain.DynamicAttribute{
					{Name: "id", Expression: &ast_domain.Identifier{Name: "identifier"}},
					{Name: "class", Expression: boolObject()},
				})
			},
			want:       `classParts("card", isActive ? "card--active", hasError ? "card--error")`,
			wantFolded: 1,
		},
		{
			name: "an empty object folds to the static class",
			node: func() *ast_domain.TemplateNode {
				return withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "class", Value: "base"}).
					SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Type: ast_domain.DirectiveClass, Expression: objectOf("bool", map[string]ast_domain.Expression{})})
			},
			want:       `classParts("base")`,
			wantFolded: 1,
		},
		{
			name: "an object of any values keeps the runtime merge",
			node: func() *ast_domain.TemplateNode {
				return withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "class", Value: "card"}).
					SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Type: ast_domain.DirectiveClass, Expression: objectOf("any", map[string]ast_domain.Expression{"on": &ast_domain.Identifier{Name: "on"}})})
			},
			want: `staticMerge("card", {"on": on})`,
		},
		{
			name: "an identifier of map type keeps the runtime merge",
			node: func() *ast_domain.TemplateNode {
				return element("p").SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
					Type:       ast_domain.DirectiveClass,
					Expression: &ast_domain.Identifier{Name: "classes", GoAnnotations: mapAnnotation("string", "bool")},
				})
			},
			want: "classes",
		},
		{
			name: "an object is left alone when the row is not selected",
			node: func() *ast_domain.TemplateNode {
				return withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "class", Value: "card"}).
					SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Type: ast_domain.DirectiveClass, Expression: boolObject()})
			},
			want:        `staticMerge("card", {"card--active": isActive, "card--error": hasError})`,
			withoutFold: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			original := testCase.node()
			before := dumpOf(t, original)

			result := foldRoots(t, foldingPasses(t, !testCase.withoutFold, true), original)

			folded := result.Template.RootNodes[0]
			slot := DynamicClassExpression(folded)
			require.NotNil(t, slot)
			assert.Equal(t, testCase.want, (*slot).String())
			_, hasStaticClass := folded.GetAttribute(AttributeNameClass)
			assert.False(t, hasStaticClass, "the class writer owns the static class")
			assert.Equal(t, testCase.wantFolded, result.Report.Rewrites[FoldClassObjects])
			assert.Equal(t, before, dumpOf(t, original), "the input node is never written")
		})
	}
}

func TestFoldClassObjects_CopiesOnlyThePathToAFold(t *testing.T) {
	t.Parallel()

	untouched := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText, TextContent: "plain"}
	folding := element("p").SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
		Type:       ast_domain.DirectiveClass,
		Expression: objectOf("bool", map[string]ast_domain.Expression{"on": &ast_domain.Identifier{Name: "on"}}),
	})
	untouchedBranch := fragment(untouched)
	root := fragment(untouchedBranch, fragment(folding))

	result := foldRoots(t, foldingPasses(t, true, false), root)

	foldedRoot := result.Template.RootNodes[0]
	assert.NotSame(t, root, foldedRoot)
	assert.Same(t, untouchedBranch, foldedRoot.Children[0], "a subtree with no fold is shared")
	assert.NotSame(t, folding, foldedRoot.Children[1].Children[0])
	assert.IsType(t, &ClassParts{}, *DynamicClassExpression(foldedRoot.Children[1].Children[0]))
}

func TestFoldClassObjects_IsIdempotent(t *testing.T) {
	t.Parallel()

	node := withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "class", Value: "card"}).
		SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Type: ast_domain.DirectiveClass, Expression: objectOf("bool", map[string]ast_domain.Expression{"on": &ast_domain.Identifier{Name: "on"}})})
	result := foldRoots(t, foldingPasses(t, true, false), node)
	once := dumpOf(t, result.Template.RootNodes...)

	again := rerunRow(t, result, FoldClassObjects)

	assert.Zero(t, again)
	assert.Equal(t, once, dumpOf(t, result.Template.RootNodes...))
}

func rerunRow(t testing.TB, result *Result, row PassName) int {
	t.Helper()
	return rerunRowOf(t, result, row, nil, &annotator_dto.VirtualComponent{HashedName: testMainScope, IsPage: true})
}

func rerunRowOf(t testing.TB, result *Result, row PassName, renderer StaticRenderer, component *annotator_dto.VirtualComponent) int {
	t.Helper()
	work := &unit{template: result.Template, mainComponent: component, slabs: newSlabs(slabBounds{}), renderer: renderer, report: &result.Report}
	rewrites, err := passes[row].rewrite(t.Context(), work)
	require.NoError(t, err)
	return rewrites
}
