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

package ast_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parseNameUsageExpression(t *testing.T, source string) Expression {
	t.Helper()
	expression, diagnostics := NewExpressionParser(t.Context(), source, "test.pk").ParseExpression(t.Context())
	require.Empty(t, diagnostics, "parsing %q", source)
	require.NotNil(t, expression)
	return expression
}

func isItem(name string) bool {
	return name == "item"
}

func TestExpressionUsesName(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		source string
		want   bool
	}{
		{name: "bare identifier", source: "item", want: true},
		{name: "member base", source: "item.Name", want: true},
		{name: "member property is not a read", source: "state.item", want: false},
		{name: "deep member property is not a read", source: "state.item.item", want: false},
		{name: "computed index is a read", source: "state[item]", want: true},
		{name: "call argument", source: "format(item)", want: true},
		{name: "callee", source: "item()", want: true},
		{name: "ternary branch", source: "state.Ok ? item : 0", want: true},
		{name: "binary operand", source: "1 + item", want: true},
		{name: "unary operand", source: "!item", want: true},
		{name: "template literal part", source: "`a ${item} b`", want: true},
		{name: "array element", source: "[1, item]", want: true},
		{name: "object value", source: "{ key: item }", want: true},
		{name: "object key is not a read", source: "{ item: 1 }", want: false},
		{name: "linked message key path is not a read", source: "@item.label", want: false},
		{name: "unrelated identifier", source: "other", want: false},
		{name: "member property then base read", source: "state.item + item", want: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			expression := parseNameUsageExpression(t, testCase.source)

			assert.Equal(t, testCase.want, ExpressionUsesName(expression, isItem))
		})
	}
}

func TestExpressionUsesName_NilExpression(t *testing.T) {
	t.Parallel()

	assert.False(t, ExpressionUsesName(nil, isItem))
}

func TestExpressionUsesName_DepthBeyondLimitIsReportedAsUse(t *testing.T) {
	t.Parallel()

	var expression Expression = &Identifier{Name: "other"}
	for range maxWalkDepth + 1 {
		expression = &UnaryExpression{Operator: OpNot, Right: expression}
	}

	assert.True(t, ExpressionUsesName(expression, isItem))
}

func directiveOf(expression Expression) *Directive {
	return &Directive{Expression: expression}
}

func loopOver(item string, collection Expression) *Directive {
	return directiveOf(&ForInExpression{ItemVariable: &Identifier{Name: item}, Collection: collection})
}

func elementWith(configure func(*TemplateNode), children ...*TemplateNode) *TemplateNode {
	node := &TemplateNode{NodeType: NodeElement, TagName: "div", Children: children}
	configure(node)
	return node
}

func TestUsesNames(t *testing.T) {
	t.Parallel()

	item := func() Expression { return &Identifier{Name: "item"} }
	noChange := func(*TemplateNode) {}
	testCases := []struct {
		node *TemplateNode
		name string
		want bool
	}{
		{name: "nil node", node: nil, want: false},
		{name: "no expressions", node: elementWith(noChange), want: false},
		{name: "p-if", node: elementWith(func(node *TemplateNode) { node.SetDirective(DirectiveIf, directiveOf(item())) }), want: true},
		{name: "p-context", node: elementWith(func(node *TemplateNode) { node.SetDirective(DirectiveContext, directiveOf(item())) }), want: true},
		{name: "p-scaffold", node: elementWith(func(node *TemplateNode) { node.SetDirective(DirectiveScaffold, directiveOf(item())) }), want: true},
		{name: "p-ref raw string", node: elementWith(func(node *TemplateNode) { node.SetDirective(DirectiveRef, &Directive{RawExpression: "item"}) }), want: false},
		{name: "p-slot raw string", node: elementWith(func(node *TemplateNode) { node.SetDirective(DirectiveSlot, &Directive{RawExpression: "item"}) }), want: false},
		{name: "key", node: elementWith(func(node *TemplateNode) { node.Key = item() }), want: true},
		{name: "effective key", node: elementWith(func(node *TemplateNode) {
			node.GoAnnotations = &GoGeneratorAnnotation{EffectiveKeyExpression: item()}
		}), want: true},
		{name: "dynamic attribute", node: elementWith(func(node *TemplateNode) {
			node.SetDynamicAttributes([]DynamicAttribute{{Name: "title", Expression: item()}})
		}), want: true},
		{name: "rich text", node: elementWith(func(node *TemplateNode) {
			node.SetRichText([]TextPart{{Expression: item()}})
		}), want: true},
		{name: "event handler", node: elementWith(func(node *TemplateNode) {
			node.SetOnEvents(map[string][]Directive{"click": {{Expression: item()}}})
		}), want: true},
		{name: "child", node: elementWith(noChange, elementWith(func(node *TemplateNode) { node.SetDirective(DirectiveShow, directiveOf(item())) })), want: true},
		{name: "own p-for collection", node: elementWith(func(node *TemplateNode) { node.SetDirective(DirectiveFor, loopOver("row", item())) }), want: true},
		{name: "own p-for shadows its body", node: elementWith(func(node *TemplateNode) {
			node.SetDirective(DirectiveFor, loopOver("item", &Identifier{Name: "rows"}))
			node.SetDirective(DirectiveText, directiveOf(item()))
		}, elementWith(func(node *TemplateNode) { node.SetDirective(DirectiveText, directiveOf(item())) })), want: false},
		{name: "nested p-for shadows only its subtree", node: elementWith(noChange,
			elementWith(func(node *TemplateNode) {
				node.SetDirective(DirectiveFor, loopOver("item", &Identifier{Name: "rows"}))
				node.SetDirective(DirectiveText, directiveOf(item()))
			}),
			elementWith(func(node *TemplateNode) { node.SetDirective(DirectiveText, directiveOf(item())) }),
		), want: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, UsesNames(testCase.node, []string{"item"}))
		})
	}
}

func TestUsesNames_ShadowingKeepsOtherNamesVisible(t *testing.T) {
	t.Parallel()

	node := elementWith(func(node *TemplateNode) {
		node.SetDirective(DirectiveFor, loopOver("item", &Identifier{Name: "rows"}))
		node.SetDirective(DirectiveText, directiveOf(&Identifier{Name: "index"}))
	})

	assert.True(t, UsesNames(node, []string{"item", "index"}))
	assert.False(t, UsesNames(node, []string{"item"}))
}

func TestUsesNames_EmptyNames(t *testing.T) {
	t.Parallel()

	node := elementWith(func(node *TemplateNode) { node.SetDirective(DirectiveText, directiveOf(&Identifier{Name: "item"})) })

	assert.False(t, UsesNames(node, nil))
}

func TestLoopBodyUsesNames(t *testing.T) {
	t.Parallel()

	loopNode := elementWith(func(node *TemplateNode) {
		node.SetDirective(DirectiveFor, loopOver("item", &Identifier{Name: "rows"}))
		node.SetDirective(DirectiveText, directiveOf(&Identifier{Name: "item"}))
	})
	unusedLoopNode := elementWith(func(node *TemplateNode) {
		node.SetDirective(DirectiveFor, loopOver("item", &Identifier{Name: "item"}))
	})

	assert.True(t, LoopBodyUsesNames(loopNode, []string{"item"}))
	assert.False(t, LoopBodyUsesNames(unusedLoopNode, []string{"item"}))
}

func TestUsesNames_DepthBeyondLimitIsReportedAsUse(t *testing.T) {
	t.Parallel()

	root := elementWith(func(*TemplateNode) {})
	current := root
	for range maxWalkDepth + 1 {
		child := elementWith(func(*TemplateNode) {})
		current.Children = []*TemplateNode{child}
		current = child
	}

	assert.True(t, UsesNames(root, []string{"item"}))
}

func TestUsesNames_EffectiveKeyReplacesRawKey(t *testing.T) {
	t.Parallel()

	node := elementWith(func(node *TemplateNode) {
		node.Key = &Identifier{Name: "item"}
		node.GoAnnotations = &GoGeneratorAnnotation{EffectiveKeyExpression: &Identifier{Name: "index"}}
	})

	assert.False(t, UsesNames(node, []string{"item"}))
	assert.True(t, UsesNames(node, []string{"index"}))
}
