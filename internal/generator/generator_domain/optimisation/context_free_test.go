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

	"piko.sh/piko/internal/ast/ast_domain"
)

func TestWritesWithoutContext(t *testing.T) {
	t.Parallel()

	ownNode := fragment()
	ownNode.GoAnnotations = partialInvocation("partials_card_2222")

	testCases := []struct {
		name   string
		node   *ast_domain.TemplateNode
		parent *ast_domain.TemplateNode
		want   bool
	}{
		{name: "at the top level", node: prerenderable("p"), parent: nil, want: true},
		{name: "under an element", node: prerenderable("p"), parent: element("div"), want: true},
		{name: "under a fragment node, which hands it attributes", node: prerenderable("p"), parent: ownNode, want: false},
		{name: "a piko:captcha", node: prerenderable("piko:captcha"), parent: nil, want: false},
		{name: "a piko:captcha deep in the subtree", node: prerenderable("div", prerenderable("span", prerenderable("piko:captcha"))), parent: nil, want: false},
		{name: "a piko:svg", node: prerenderable("piko:svg"), parent: nil, want: false},
		{name: "a custom element", node: prerenderable("my-widget"), parent: nil, want: true},
		{name: "a subtree deeper than the clone limit", node: nestedPrerenderable(ast_domain.MaxCloneDepth + 2), parent: nil, want: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, writesWithoutContext(testCase.node, testCase.parent))
		})
	}
}

func nestedPrerenderable(depth int) *ast_domain.TemplateNode {
	node := prerenderable("span")
	for range depth {
		node = prerenderable("div", node)
	}
	return node
}

func TestFragmentNeedsOwnNode(t *testing.T) {
	t.Parallel()

	withDynamicAttribute := fragment()
	withDynamicAttribute.SetDynamicAttributes([]ast_domain.DynamicAttribute{{Name: "class", Expression: &ast_domain.Identifier{Name: "state"}}})
	partial := fragment()
	partial.GoAnnotations = partialInvocation("partials_card_2222")
	withStaticAttribute := fragment()
	withStaticAttribute.Attributes = []ast_domain.HTMLAttribute{{Name: "class", Value: "card"}}
	withEmptyDynamicAttributes := fragment()
	withEmptyDynamicAttributes.SetDynamicAttributes([]ast_domain.DynamicAttribute{})

	testCases := []struct {
		name string
		node *ast_domain.TemplateNode
		want bool
	}{
		{name: "a plain fragment", node: fragment(), want: false},
		{name: "a fragment with only static attributes", node: withStaticAttribute, want: false},
		{name: "a fragment with an empty dynamic attribute list", node: withEmptyDynamicAttributes, want: false},
		{name: "a fragment with dynamic attributes", node: withDynamicAttribute, want: true},
		{name: "a partial invocation", node: partial, want: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, FragmentNeedsOwnNode(testCase.node))
			assert.Equal(t, testCase.want, lowersAsOwnNode(testCase.node))
		})
	}
	assert.True(t, lowersAsOwnNode(element("div")), "an element is always a node of its own")
}
