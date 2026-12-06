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

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func materialiseRoots(t *testing.T, input Input, roots ...*ast_domain.TemplateNode) *ast_domain.TemplateAST {
	t.Helper()
	input.Template = &ast_domain.TemplateAST{RootNodes: roots}
	if input.MainComponent == nil {
		input.MainComponent = &annotator_dto.VirtualComponent{HashedName: testMainScope, IsPage: true}
	}
	result, err := Run(t.Context(), nil, input)
	require.NoError(t, err)
	return result.Template
}

func attributePairs(node *ast_domain.TemplateNode) []string {
	pairs := make([]string, 0, len(node.Attributes))
	for _, attribute := range node.Attributes {
		pairs = append(pairs, attribute.Name+"="+attribute.Value)
	}
	return pairs
}

func withAttributes(node *ast_domain.TemplateNode, attributes ...ast_domain.HTMLAttribute) *ast_domain.TemplateNode {
	node.Attributes = attributes
	return node
}

func classDirective(name string) *ast_domain.Directive {
	return &ast_domain.Directive{Type: ast_domain.DirectiveClass, Expression: &ast_domain.Identifier{Name: name}}
}

func TestMaterialiseStaticAttributes_WritesTheStaticHalfOfThePlan(t *testing.T) {
	t.Parallel()

	staticAction := staticActionDirective()
	testCases := []struct {
		node  func() *ast_domain.TemplateNode
		name  string
		input Input
		want  []string
	}{
		{
			name: "an element carries its scope, then its escaped author attributes",
			node: func() *ast_domain.TemplateNode {
				return withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "title", Value: `say "hi" & <wave>`})
			},
			want: []string{"partial=" + testMainScope, "title=say &quot;hi&quot; &amp; &lt;wave&gt;"},
		},
		{
			name: "a literal key and a ref come before the author attributes",
			node: func() *ast_domain.TemplateNode {
				node := withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "id", Value: "intro"})
				node.Key = &ast_domain.StringLiteral{Value: "r.0"}
				return node.SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{Type: ast_domain.DirectiveRef, RawExpression: "intro"})
			},
			input: Input{ComponentHash: "pages_main_1111"},
			want:  []string{"partial=" + testMainScope, "p-key=r.0", "p-ref=intro", "data-pk-partial=pages_main_1111", "id=intro"},
		},
		{
			name: "a static event payload is encoded at build time",
			node: func() *ast_domain.TemplateNode {
				return element("button").SetOnEvents(map[string][]ast_domain.Directive{"click": {staticAction}})
			},
			want: []string{"partial=" + testMainScope, "p-on:click=" + encodeStaticEventPayload(&staticAction)},
		},
		{
			name: "a static event handler and a srcset precede a boolean binding, which stays off the tree",
			node: func() *ast_domain.TemplateNode {
				node := element("piko:img")
				node.GoAnnotations = &ast_domain.GoGeneratorAnnotation{Srcset: []ast_domain.ResponsiveVariantMetadata{{URL: "/a-1x.png", Density: "1x"}}}
				return node.SetBinds(map[string]*ast_domain.Directive{"hidden": boolBinding("hidden")}).SetOnEvents(map[string][]ast_domain.Directive{"click": {staticAction}})
			},
			want: []string{"partial=" + testMainScope, "srcset=/a-1x.png 1x", "p-on:click=" + encodeStaticEventPayload(&staticAction)},
		},
		{
			name: "a class merged by a writer leaves the attributes",
			node: func() *ast_domain.TemplateNode {
				node := withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "class", Value: "a&b"}, ast_domain.HTMLAttribute{Name: "id", Value: "x"})
				return node.SetDirective(ast_domain.DirectiveClass, classDirective("classes"))
			},
			want: []string{"partial=" + testMainScope, "id=x"},
		},
		{
			name: "the preview keeps a merged class as an escaped static attribute",
			node: func() *ast_domain.TemplateNode {
				node := withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "class", Value: "a&b"}, ast_domain.HTMLAttribute{Name: "id", Value: "x"})
				return node.SetDirective(ast_domain.DirectiveClass, classDirective("classes"))
			},
			input: Input{RendersWithoutWriters: true},
			want:  []string{"partial=" + testMainScope, "class=a&amp;b", "id=x"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			template := materialiseRoots(t, testCase.input, testCase.node())

			assert.Equal(t, testCase.want, attributePairs(template.RootNodes[0]))
		})
	}
}

func TestMaterialiseStaticAttributes_ThePreviewDropsDirectivesItWroteAsAttributes(t *testing.T) {
	t.Parallel()

	staticAction := staticActionDirective()
	writtenAction := dynamicActionDirective(actionModifierName)
	goHandler := dynamicActionDirective("prevent")
	node := func() *ast_domain.TemplateNode {
		return element("button").
			SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{Type: ast_domain.DirectiveRef, RawExpression: "submit"}).
			SetOnEvents(map[string][]ast_domain.Directive{"click": {staticAction, writtenAction}, "focus": {goHandler}}).
			SetCustomEvents(map[string][]ast_domain.Directive{"saved": {staticAction}})
	}
	testCases := []struct {
		name             string
		input            Input
		wantRef          bool
		wantOnEvents     map[string]int
		wantCustomEvents map[string]int
	}{
		{
			name:             "production keeps every directive for its lowering",
			input:            Input{},
			wantRef:          true,
			wantOnEvents:     map[string]int{"click": 2, "focus": 1},
			wantCustomEvents: map[string]int{"saved": 1},
		},
		{
			name:             "the preview drops the ref and the handlers with a build-time payload",
			input:            Input{RendersWithoutWriters: true},
			wantRef:          false,
			wantOnEvents:     map[string]int{"click": 1, "focus": 1},
			wantCustomEvents: map[string]int{},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			input := node()
			template := materialiseRoots(t, testCase.input, input)
			button := template.RootNodes[0]

			assert.Equal(t, []string{
				"partial=" + testMainScope,
				"p-ref=submit",
				"p-on:click=" + encodeStaticEventPayload(&staticAction),
				"p-event:saved=" + encodeStaticEventPayload(&staticAction),
			}, attributePairs(button))
			assert.Equal(t, testCase.wantRef, button.GetDirective(ast_domain.DirectiveRef) != nil)
			assert.Equal(t, testCase.wantOnEvents, handlerCounts(button.OnEvents()))
			assert.Equal(t, testCase.wantCustomEvents, handlerCounts(button.CustomEvents()))
			assert.NotNil(t, input.GetDirective(ast_domain.DirectiveRef), "the input keeps its ref")
			assert.Equal(t, map[string]int{"click": 2, "focus": 1}, handlerCounts(input.OnEvents()), "the input keeps its handlers")
			assert.Equal(t, map[string]int{"saved": 1}, handlerCounts(input.CustomEvents()), "the input keeps its handlers")
		})
	}
}

func handlerCounts(events map[string][]ast_domain.Directive) map[string]int {
	counts := make(map[string]int, len(events))
	for eventName, handlers := range events {
		counts[eventName] = len(handlers)
	}
	return counts
}

func TestMaterialiseStaticAttributes_EscapesStaticTextOnce(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		text string
		want string
	}{
		{name: "markup", text: "<b>bold</b> & more", want: "&lt;b&gt;bold&lt;/b&gt; &amp; more"},
		{name: "an entity the parser decoded is escaped again, once", text: "&amp;", want: "&amp;amp;"},
		{name: "plain text is kept", text: "plain", want: "plain"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			paragraph := element("p")
			paragraph.Children = []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText, TextContent: testCase.text}}

			template := materialiseRoots(t, Input{}, paragraph)

			assert.Equal(t, testCase.want, template.RootNodes[0].Children[0].TextContent)
		})
	}
}

func TestMaterialiseStaticAttributes_MovesAWrittenStaticValueIntoAMergeForm(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		node        func() *ast_domain.TemplateNode
		written     func(node *ast_domain.TemplateNode) (string, *ast_domain.Expression)
		name        string
		wantStatic  string
		wantDynamic string
	}{
		{
			name: "a p-class directive",
			node: func() *ast_domain.TemplateNode {
				return withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "class", Value: `card "x"`}).SetDirective(ast_domain.DirectiveClass, classDirective("classes"))
			},
			written:     WrittenClass,
			wantStatic:  `card "x"`,
			wantDynamic: "classes",
		},
		{
			name: "a dynamic class attribute",
			node: func() *ast_domain.TemplateNode {
				return withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "class", Value: "card"}).SetDynamicAttributes([]ast_domain.DynamicAttribute{
					{Name: "id", Expression: &ast_domain.Identifier{Name: "identifier"}},
					{Name: "class", Expression: &ast_domain.Identifier{Name: "classes"}},
				})
			},
			written:     WrittenClass,
			wantStatic:  "card",
			wantDynamic: "classes",
		},
		{
			name: "a p-style directive",
			node: func() *ast_domain.TemplateNode {
				return withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "style", Value: "color: red"}).SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{Type: ast_domain.DirectiveStyle, Expression: &ast_domain.Identifier{Name: "styles"}})
			},
			written:     WrittenStyle,
			wantStatic:  "color: red",
			wantDynamic: "styles",
		},
		{
			name: "a style only p-show writes",
			node: func() *ast_domain.TemplateNode {
				return withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "style", Value: "color: red"}).SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{Type: ast_domain.DirectiveShow, Expression: &ast_domain.Identifier{Name: "visible"}})
			},
			written:     WrittenStyle,
			wantStatic:  "color: red",
			wantDynamic: "",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			original := testCase.node()
			before := ast_domain.DumpAST(t.Context(), &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{original}})

			template := materialiseRoots(t, Input{}, original)

			static, dynamic := testCase.written(template.RootNodes[0])
			assert.Equal(t, testCase.wantStatic, static)
			if testCase.wantDynamic == "" {
				assert.Nil(t, dynamic)
			} else {
				require.NotNil(t, dynamic)
				assert.Equal(t, testCase.wantDynamic, (*dynamic).String())
			}
			assert.Equal(t, before, ast_domain.DumpAST(t.Context(), &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{original}}), "the input node is never written")
			originalStatic, _ := testCase.written(original)
			assert.Empty(t, originalStatic, "the input keeps no merge form")
		})
	}
}

func TestMaterialiseStaticAttributes_CopiesOnlyThePathToAChange(t *testing.T) {
	t.Parallel()

	unchangedText := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText, TextContent: "plain"}
	changedText := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText, TextContent: "a & b"}
	unchangedFragment := fragment(unchangedText)
	root := fragment(unchangedFragment, changedText)
	original := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}}
	before := ast_domain.DumpAST(t.Context(), original)

	result, err := Run(t.Context(), nil, Input{Template: original, MainComponent: &annotator_dto.VirtualComponent{IsPage: true}, Passes: NoPasses})

	require.NoError(t, err)
	materialisedRoot := result.Template.RootNodes[0]
	assert.NotSame(t, root, materialisedRoot, "the root is on the path to a change")
	assert.Same(t, unchangedFragment, materialisedRoot.Children[0], "a subtree with no change is shared")
	assert.NotSame(t, changedText, materialisedRoot.Children[1])
	assert.Equal(t, "a &amp; b", materialisedRoot.Children[1].TextContent)
	assert.Same(t, root, original.RootNodes[0])
	assert.Equal(t, before, ast_domain.DumpAST(t.Context(), original), "the input template is never written")
}

func TestMaterialiseStaticAttributes_CostsAFewAllocationsHoweverManyNodesChange(t *testing.T) {
	allocationsFor := func(elements int) float64 {
		children := make([]*ast_domain.TemplateNode, 0, elements)
		for range elements {
			paragraph := withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "id", Value: "x"})
			paragraph.Children = []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText, TextContent: "text"}}
			children = append(children, paragraph)
		}
		root := element("div")
		root.Children = children
		input := Input{
			Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}},
			MainComponent: &annotator_dto.VirtualComponent{HashedName: testMainScope, IsPage: true},
			Passes:        NoPasses,
		}
		return testing.AllocsPerRun(20, func() {
			_, err := Run(t.Context(), nil, input)
			require.NoError(t, err)
		})
	}

	assert.Equal(t, allocationsFor(10), allocationsFor(200), "every element changes, so its copy and attributes must come from the slabs")
}

func TestStaticMerge_WalkersSeeTheNamesOfItsDynamicExpression(t *testing.T) {
	t.Parallel()

	paragraph := withAttributes(element("p"), ast_domain.HTMLAttribute{Name: "class", Value: "card"}).SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{Name: "class", Expression: &ast_domain.MemberExpression{Base: &ast_domain.Identifier{Name: "item"}, Property: &ast_domain.Identifier{Name: "classes"}}},
	})

	template := materialiseRoots(t, Input{}, paragraph)

	merged := template.RootNodes[0]
	_, isMerge := merged.DynamicAttributes()[0].Expression.(*StaticMerge)
	require.True(t, isMerge)
	assert.True(t, ast_domain.UsesNames(merged, []string{"item"}))
	assert.False(t, ast_domain.UsesNames(merged, []string{"classes"}), "a member name is not a read of that name")
	assert.True(t, strings.HasPrefix(merged.DynamicAttributes()[0].Expression.String(), `staticMerge("card", `))
}
