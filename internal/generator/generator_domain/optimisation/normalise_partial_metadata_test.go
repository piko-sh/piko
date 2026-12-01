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

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestNormalisePartialMetadata(t *testing.T) {
	t.Parallel()

	card := &annotator_dto.VirtualComponent{HashedName: "partials_card_1111", PartialName: "card", PartialSrc: "/_piko/partial/card", IsPublic: true}
	privateCard := &annotator_dto.VirtualComponent{HashedName: "partials_card_1111", PartialName: "card"}
	page := &annotator_dto.VirtualComponent{HashedName: "pages_main_3333", IsPage: true}
	inner := &annotator_dto.VirtualComponent{HashedName: "partials_inner_2222", PartialName: "inner", PartialSrc: "/_piko/partial/inner", IsPublic: true}
	components := map[string]*annotator_dto.VirtualComponent{card.HashedName: card, inner.HashedName: inner}

	testCases := []struct {
		name  string
		main  *annotator_dto.VirtualComponent
		roots func() []*ast_domain.TemplateNode
		want  []string
	}{
		{
			name:  "a public partial's root element names the partial and its source",
			main:  card,
			roots: func() []*ast_domain.TemplateNode { return []*ast_domain.TemplateNode{element("div")} },
			want:  []string{"div: partial=partials_card_1111 partial_name=card partial_src=/_piko/partial/card"},
		},
		{
			name:  "a private partial's root element has no source",
			main:  privateCard,
			roots: func() []*ast_domain.TemplateNode { return []*ast_domain.TemplateNode{element("div")} },
			want:  []string{"div: partial=partials_card_1111 partial_name=card"},
		},
		{
			name:  "a page's root elements are left alone",
			main:  page,
			roots: func() []*ast_domain.TemplateNode { return []*ast_domain.TemplateNode{element("div")} },
			want:  []string{"div:"},
		},
		{
			name: "a root element that is another partial's root carries both, outer first",
			main: card,
			roots: func() []*ast_domain.TemplateNode {
				root := element("section")
				root.GoAnnotations = &ast_domain.GoGeneratorAnnotation{PartialInfo: &ast_domain.PartialInvocationInfo{PartialPackageName: inner.HashedName}}
				return []*ast_domain.TemplateNode{root}
			},
			want: []string{"section: partial=partials_card_1111 partials_inner_2222 partial_name=card inner partial_src=/_piko/partial/card /_piko/partial/inner"},
		},
		{
			name: "only the first branch of a conditional chain is a root element",
			main: privateCard,
			roots: func() []*ast_domain.TemplateNode {
				return []*ast_domain.TemplateNode{
					element("p").SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{}),
					element("span").SetDirective(ast_domain.DirectiveElseIf, &ast_domain.Directive{}),
					element("em").SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{}),
				}
			},
			want: []string{"p: partial=partials_card_1111 partial_name=card", "span:", "em:"},
		},
		{
			name: "the children of a fragment written in its place are root elements",
			main: privateCard,
			roots: func() []*ast_domain.TemplateNode {
				return []*ast_domain.TemplateNode{fragment(element("h1"), element("h2"))}
			},
			want: []string{"h1: partial=partials_card_1111 partial_name=card", "h2: partial=partials_card_1111 partial_name=card"},
		},
		{
			name: "the children of a fragment with a structural directive are not",
			main: privateCard,
			roots: func() []*ast_domain.TemplateNode {
				return []*ast_domain.TemplateNode{fragment(element("h1")).SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{})}
			},
			want: []string{"h1:"},
		},
		{
			name: "the page content slot is left alone",
			main: privateCard,
			roots: func() []*ast_domain.TemplateNode {
				return []*ast_domain.TemplateNode{element(contentTagName)}
			},
			want: []string{contentTagName + ":"},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			original := &ast_domain.TemplateAST{RootNodes: testCase.roots()}
			before := describeElements(original.RootNodes)
			template := original.Clone()

			require.NoError(t, normalisePartialMetadata(&unit{template: template, mainComponent: testCase.main, components: components}))

			assert.Equal(t, testCase.want, describeElements(template.RootNodes))
			assert.Equal(t, before, describeElements(original.RootNodes), "the input template is never written")
		})
	}
}

func TestNormalisePartialMetadata_CopiesOnlyTheWrittenPath(t *testing.T) {
	t.Parallel()

	shared := make([]ast_domain.HTMLAttribute, 1, 8)
	shared[0] = ast_domain.HTMLAttribute{Name: "class", Value: "card"}
	root := element("div")
	root.Attributes = shared
	untouched := element("span")
	root.Children = []*ast_domain.TemplateNode{untouched}
	original := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{fragment(root)}}
	template := original.Clone()

	require.NoError(t, normalisePartialMetadata(&unit{template: template, mainComponent: &annotator_dto.VirtualComponent{HashedName: "partials_card_1111"}}))

	written := template.RootNodes[0].Children[0]
	assert.NotSame(t, root, written)
	assert.Len(t, written.Attributes, 3)
	assert.Same(t, untouched, written.Children[0], "a node off the written path is shared")
	assert.Len(t, root.Attributes, 1)
	assert.Empty(t, shared[1:2][0].Name, "the shared backing array is not written")
	assert.Same(t, root, original.RootNodes[0].Children[0])
}

func TestNormalisePartialMetadata_RejectsFragmentsNestedTooDeeply(t *testing.T) {
	t.Parallel()

	nested := fragment(element("div"))
	for range ast_domain.MaxCloneDepth + 1 {
		nested = fragment(nested)
	}
	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{nested}}

	err := normalisePartialMetadata(&unit{template: template, mainComponent: &annotator_dto.VirtualComponent{HashedName: "partials_card_1111"}})

	require.ErrorIs(t, err, ast_domain.ErrCloneDepthExceeded)
}

func element(tag string) *ast_domain.TemplateNode {
	node := &ast_domain.TemplateNode{}
	node.NodeType = ast_domain.NodeElement
	node.TagName = tag
	return node
}

func fragment(children ...*ast_domain.TemplateNode) *ast_domain.TemplateNode {
	node := &ast_domain.TemplateNode{}
	node.NodeType = ast_domain.NodeFragment
	node.Children = children
	return node
}

func describeElements(nodes []*ast_domain.TemplateNode) []string {
	var descriptions []string
	for _, node := range nodes {
		if node.NodeType == ast_domain.NodeFragment {
			descriptions = append(descriptions, describeElements(node.Children)...)
			continue
		}
		description := node.TagName + ":"
		for _, attribute := range node.Attributes {
			description += " " + attribute.Name + "=" + attribute.Value
		}
		descriptions = append(descriptions, description)
	}
	return descriptions
}
