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
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/testutil/allocbudget"
)

func createTestNode(name string) *TemplateNode {
	return (&TemplateNode{
		NodeType:    NodeElement,
		TagName:     name,
		Location:    Location{Line: 1, Column: 1},
		TextContent: "some text",
		Attributes: []HTMLAttribute{
			{Name: "id", Value: name},
		},
		Key:               &StringLiteral{Value: name + "-key"},
		IsContentEditable: true,
		IsHoisted:         true,
		GoAnnotations: &GoGeneratorAnnotation{
			OriginalPackageAlias: new("main"),
			PartialInfo:          &PartialInvocationInfo{InvocationKey: "key123"},
			DynamicAttributeOrigins: map[string]string{
				"title": "parent",
			},
		},
		Children: []*TemplateNode{},
	}).SetDynamicAttributes([]DynamicAttribute{
		{Name: "title", RawExpression: "'My Title'", Expression: &StringLiteral{Value: "My Title"}},
	}).SetRichText([]TextPart{
		{IsLiteral: true, Literal: "Hello"},
	}).SetOnEvents(map[string][]Directive{
		"click": {{Type: DirectiveOn, Arg: "click", Expression: &Identifier{Name: "doClick"}}},
	}).SetBinds(map[string]*Directive{
		"prop": {Type: DirectiveBind, Arg: "prop", Expression: &Identifier{Name: "propVal"}},
	}).SetDirective(DirectiveIf, &Directive{Type: DirectiveIf, Expression: &Identifier{Name: "show"}}).SetDiagnostics([]*Diagnostic{
		{Message: "A test diagnostic"},
	})
}

func TestTemplateNode_Clone(t *testing.T) {
	t.Run("should return nil when cloning a nil node", func(t *testing.T) {
		var original *TemplateNode
		clone := original.Clone()
		assert.Nil(t, clone)
	})

	t.Run("should create a shallow copy of a simple node", func(t *testing.T) {
		original := &TemplateNode{
			NodeType:    NodeElement,
			TagName:     "div",
			TextContent: "simple",
		}

		clone := original.Clone()

		require.NotNil(t, clone)
		assert.NotSame(t, original, clone, "Clone should be a new object in memory")
		assert.Equal(t, original.TagName, clone.TagName)
		assert.Equal(t, original.TextContent, clone.TextContent)
	})

	t.Run("should keep the hoisting mark", func(t *testing.T) {
		original := createTestNode("hoisted")

		assert.True(t, original.Clone().IsHoisted)
		assert.True(t, original.DeepClone().IsHoisted)
	})

	t.Run("should not copy children", func(t *testing.T) {
		original := createTestNode("parent")
		original.Children = append(original.Children, createTestNode("child"))

		clone := original.Clone()

		require.NotNil(t, clone)
		assert.Len(t, original.Children, 1, "Original should have one child")
		assert.Nil(t, clone.Children, "Shallow clone's Children slice should be nil")
	})

	t.Run("should create new slice instances, proving two-way independence", func(t *testing.T) {
		original := createTestNode("node-with-slices")
		original.SetDiagnostics([]*Diagnostic{{Message: "An error"}})

		clone := original.Clone()
		require.NotNil(t, clone)

		assert.NotSame(t, &original.Attributes, &clone.Attributes)

		original.Attributes = append(original.Attributes, HTMLAttribute{Name: "class", Value: "test"})
		original.Diagnostics()[0].Message = "Modified Message"

		assert.Len(t, original.Attributes, 2, "Original attributes should be modified")
		assert.Len(t, clone.Attributes, 1, "Clone's attributes should NOT be modified")
		assert.Equal(t, "An error", clone.Diagnostics()[0].Message, "Modifying original's deep value should not affect clone's")

		clone.Attributes[0].Value = "cloned-value"
		assert.Equal(t, "node-with-slices", original.Attributes[0].Value, "Original attribute should be unaffected by clone modification")
	})

	t.Run("should handle nil vs empty slices correctly", func(t *testing.T) {

		withNilSlice := createTestNode("nil-slice-node")
		withNilSlice.SetRichText(nil)
		cloneWithNil := withNilSlice.Clone()
		assert.Nil(t, cloneWithNil.RichText(), "A nil slice should be cloned as a nil slice")

		withEmptySlice := createTestNode("empty-slice-node")
		withEmptySlice.SetRichText([]TextPart{})
		cloneWithEmpty := withEmptySlice.Clone()
		assert.NotNil(t, cloneWithEmpty.RichText(), "An empty slice should be cloned as a non-nil empty slice")
		assert.Len(t, cloneWithEmpty.RichText(), 0, "An empty slice should be cloned as a slice with length 0")
	})

	t.Run("should create new map instances, proving two-way independence", func(t *testing.T) {
		original := createTestNode("node-with-maps")

		clone := original.Clone()
		require.NotNil(t, clone)
		require.NotNil(t, clone.GoAnnotations)

		assert.NotEqual(t, fmt.Sprintf("%p", original.OnEvents()), fmt.Sprintf("%p", clone.OnEvents()), "OnEvents maps should be different instances")
		assert.NotEqual(t, fmt.Sprintf("%p", original.Binds()), fmt.Sprintf("%p", clone.Binds()), "Binds maps should be different instances")
		assert.NotEqual(t, fmt.Sprintf("%p", original.GoAnnotations.DynamicAttributeOrigins), fmt.Sprintf("%p", clone.GoAnnotations.DynamicAttributeOrigins), "DynamicAttributeOrigins maps should be different instances")

		original.OnEvents()["mouseover"] = []Directive{{}}
		delete(original.Binds(), "prop")
		original.GoAnnotations.DynamicAttributeOrigins["disabled"] = "self"

		assert.NotContains(t, clone.OnEvents(), "mouseover")
		assert.Contains(t, clone.Binds(), "prop")
		assert.NotContains(t, clone.GoAnnotations.DynamicAttributeOrigins, "disabled")

		clone.OnEvents()["blur"] = []Directive{{}}
		assert.NotContains(t, original.OnEvents(), "blur", "Original map should be unaffected by clone modification")
	})

	t.Run("should handle nil vs empty maps correctly", func(t *testing.T) {

		withNilMap := createTestNode("nil-map-node")
		withNilMap.SetBinds(nil)
		cloneWithNil := withNilMap.Clone()
		assert.Nil(t, cloneWithNil.Binds(), "A nil map should be cloned as a nil map")

		withEmptyMap := createTestNode("empty-map-node")
		withEmptyMap.SetBinds(make(map[string]*Directive))
		cloneWithEmpty := withEmptyMap.Clone()
		assert.NotNil(t, cloneWithEmpty.Binds(), "An empty map should be cloned as a non-nil empty map")
		assert.Len(t, cloneWithEmpty.Binds(), 0, "An empty map should be cloned as a map with length 0")
	})

	t.Run("should create new instances of pointer fields, proving two-way independence", func(t *testing.T) {
		original := createTestNode("node-with-pointers")

		clone := original.Clone()
		require.NotNil(t, clone)

		assert.NotSame(t, original.GetDirective(DirectiveIf), clone.GetDirective(DirectiveIf))
		assert.NotSame(t, original.GoAnnotations, clone.GoAnnotations)
		assert.NotSame(t, original.Key, clone.Key)

		original.GetDirective(DirectiveIf).RawExpression = "modified"
		original.GoAnnotations.PartialInfo.InvocationKey = "modified-key"

		assert.Equal(t, "", clone.GetDirective(DirectiveIf).RawExpression, "Modification to original DirIf should not be visible in clone")
		assert.Equal(t, "key123", clone.GoAnnotations.PartialInfo.InvocationKey, "Modification to original GoAnnotation should not be visible in clone")

		clone.GetDirective(DirectiveIf).Expression = &BooleanLiteral{}
		assert.IsType(t, &Identifier{}, original.GetDirective(DirectiveIf).Expression, "Original directive expression should be unaffected by clone modification")
	})

	t.Run("should handle pointers to built-in types correctly", func(t *testing.T) {
		pkgAlias := "original"
		original := &TemplateNode{
			GoAnnotations: &GoGeneratorAnnotation{OriginalPackageAlias: &pkgAlias},
		}
		clone := original.Clone()
		require.NotNil(t, clone.GoAnnotations)
		require.NotNil(t, clone.GoAnnotations.OriginalPackageAlias)

		assert.NotSame(t, original.GoAnnotations, clone.GoAnnotations, "The containing GoAnnotations struct should be a new instance")

		assert.Equal(t, original.GoAnnotations.OriginalPackageAlias, clone.GoAnnotations.OriginalPackageAlias, "Pointers to the string should be copied, pointing to the same memory address")
		assert.Equal(t, "original", *clone.GoAnnotations.OriginalPackageAlias)

		pkgAlias = "modified"

		assert.Equal(t, "modified", *original.GoAnnotations.OriginalPackageAlias)
		assert.Equal(t, "modified", *clone.GoAnnotations.OriginalPackageAlias, "Change to the shared underlying variable should be visible via the clone's pointer")
	})
}

func TestTemplateNode_DeepClone(t *testing.T) {
	t.Run("should return nil when deep-cloning a nil node", func(t *testing.T) {
		var original *TemplateNode
		clone := original.DeepClone()
		assert.Nil(t, clone)
	})

	t.Run("should behave like shallow clone for a node with no children", func(t *testing.T) {
		original := createTestNode("simple-node")
		clone := original.DeepClone()

		require.NotNil(t, clone)
		assert.NotSame(t, original, clone)
		assert.Equal(t, original.TagName, clone.TagName)
		assert.Empty(t, clone.Children)
	})

	t.Run("should recursively clone children, making them independent", func(t *testing.T) {
		root := createTestNode("root")
		child := createTestNode("child")
		grandchild := createTestNode("grandchild")

		child.Children = append(child.Children, grandchild)
		root.Children = append(root.Children, child)

		clone := root.DeepClone()
		require.NotNil(t, clone)
		require.Len(t, clone.Children, 1)
		require.Len(t, clone.Children[0].Children, 1)

		cloneChild := clone.Children[0]
		cloneGrandchild := cloneChild.Children[0]

		assert.NotSame(t, root, clone, "Root should be a new object")
		assert.NotSame(t, child, cloneChild, "Child should be a new object")
		assert.NotSame(t, grandchild, cloneGrandchild, "Grandchild should be a new object")
		assert.NotSame(t, &root.Children, &clone.Children, "Children slice header should be different")
	})

	t.Run("should deep clone complex expression trees", func(t *testing.T) {
		originalIdent := &Identifier{Name: "originalName"}
		original := (&TemplateNode{}).SetDirective(DirectiveIf, &Directive{
			Expression: &BinaryExpression{
				Left:     &IntegerLiteral{Value: 1},
				Operator: OpPlus,
				Right:    originalIdent,
			},
		})

		clone := original.DeepClone()
		require.NotNil(t, clone.GetDirective(DirectiveIf))
		require.NotNil(t, clone.GetDirective(DirectiveIf).Expression)
		clonedExpr, ok := clone.GetDirective(DirectiveIf).Expression.(*BinaryExpression)
		require.True(t, ok)
		clonedIdent, ok := clonedExpr.Right.(*Identifier)
		require.True(t, ok)

		originalIdent.Name = "modifiedName"

		assert.NotSame(t, originalIdent, clonedIdent)
		assert.Equal(t, "originalName", clonedIdent.Name)
	})

	t.Run("should create a completely independent tree (full modification test)", func(t *testing.T) {
		root := createTestNode("root")
		child1 := createTestNode("child1")
		child2 := createTestNode("child2")
		grandchild := createTestNode("grandchild")

		child2.Children = append(child2.Children, grandchild)
		root.Children = []*TemplateNode{child1, child2}

		clone := root.DeepClone()
		require.NotNil(t, clone)
		cloneChild1 := clone.Children[0]
		cloneChild2 := clone.Children[1]
		cloneGrandchild := cloneChild2.Children[0]

		root.TagName = "new-root-name"
		root.TextContent = "modified text"
		root.Attributes = append(root.Attributes, HTMLAttribute{Name: "data-mod", Value: "true"})
		root.DynamicAttributes()[0].RawExpression = "new expression"
		root.OnEvents()["mouseover"] = []Directive{{}}
		root.OnEvents()["click"][0].Arg = "modified-click"
		root.GetDirective(DirectiveIf).Expression = &BooleanLiteral{}
		root.Key = &StringLiteral{Value: "new-key"}
		root.GoAnnotations.OriginalPackageAlias = new("new-pkg")
		child1.TagName = "new-child1-name"
		grandchild.TagName = "new-grandchild-name"
		child2.Children = append(child2.Children, createTestNode("new-sibling"))

		assert.Equal(t, "root", clone.TagName)
		assert.Equal(t, "some text", clone.TextContent)
		assert.Len(t, clone.Attributes, 1)
		assert.Equal(t, "'My Title'", clone.DynamicAttributes()[0].RawExpression)
		assert.Len(t, clone.OnEvents(), 1)
		assert.NotContains(t, clone.OnEvents(), "mouseover")
		assert.Equal(t, "click", clone.OnEvents()["click"][0].Arg)
		assert.Equal(t, "show", clone.GetDirective(DirectiveIf).Expression.String())
		assert.Equal(t, `"root-key"`, clone.Key.String())
		require.NotNil(t, clone.GoAnnotations.OriginalPackageAlias)
		assert.Equal(t, "main", *clone.GoAnnotations.OriginalPackageAlias)
		assert.Equal(t, "child1", cloneChild1.TagName)
		assert.Equal(t, "grandchild", cloneGrandchild.TagName)
		assert.Len(t, cloneChild2.Children, 1)

		clone.TagName = "cloned-root-name"
		clone.Attributes[0].Value = "cloned-id"
		cloneGrandchild.TagName = "cloned-grandchild"
		clone.Children = clone.Children[:1]

		assert.Equal(t, "new-root-name", root.TagName)
		assert.Equal(t, "root", root.Attributes[0].Value)
		assert.Equal(t, "new-grandchild-name", grandchild.TagName)
		assert.Len(t, root.Children, 2, "Original should still have 2 children")
	})
}

func TestTemplateAST_Cloning(t *testing.T) {
	createOriginalAST := func() *TemplateAST {
		ast := &TemplateAST{
			RootNodes: []*TemplateNode{
				createTestNode("root1"),
				createTestNode("root2"),
			},
			Diagnostics: []*Diagnostic{{Message: "An error"}},
		}
		ast.RootNodes[0].Children = append(ast.RootNodes[0].Children, createTestNode("child"))
		return ast
	}

	t.Run("shallow clone of TemplateAST", func(t *testing.T) {
		originalAST := createOriginalAST()
		clone, cloneErr := originalAST.Clone()
		require.NoError(t, cloneErr)
		require.NotNil(t, clone)
		assert.NotSame(t, originalAST, clone)

		assert.NotSame(t, &originalAST.RootNodes, &clone.RootNodes)
		assert.NotSame(t, &originalAST.Diagnostics, &clone.Diagnostics)

		assert.Same(t, originalAST.RootNodes[0], clone.RootNodes[0])
		assert.Same(t, originalAST.Diagnostics[0], clone.Diagnostics[0])

		originalAST.RootNodes[0].TagName = "modified-root"
		assert.Equal(t, "modified-root", clone.RootNodes[0].TagName)
	})

	t.Run("deep clone of TemplateAST", func(t *testing.T) {
		originalAST := createOriginalAST()
		deepClone, cloneErr := originalAST.DeepClone()
		require.NoError(t, cloneErr)
		require.NotNil(t, deepClone)
		assert.NotSame(t, originalAST, deepClone)

		assert.NotSame(t, &originalAST.RootNodes, &deepClone.RootNodes)

		assert.NotSame(t, originalAST.RootNodes[0], deepClone.RootNodes[0])
		assert.NotSame(t, originalAST.RootNodes[0].Children[0], deepClone.RootNodes[0].Children[0])

		originalAST.RootNodes[0].Children[0].TagName = "modified-child"
		assert.Equal(t, "child", deepClone.RootNodes[0].Children[0].TagName)

		deepClone.RootNodes[1].TagName = "cloned-root2"
		assert.Equal(t, "root2", originalAST.RootNodes[1].TagName)
	})
}

func TestTemplateNode_Reset(t *testing.T) {
	t.Parallel()

	node := createTestNode("reset-test")
	node.SetDirective(DirectiveFor, &Directive{Type: DirectiveFor, RawExpression: "item in items"})
	node.SetDirective(DirectiveShow, &Directive{Type: DirectiveShow, RawExpression: "visible"})
	node.SetDirective(DirectiveModel, &Directive{Type: DirectiveModel, RawExpression: "inputVal"})
	node.SetDirective(DirectiveElse, &Directive{Type: DirectiveElse})
	node.SetDirective(DirectiveElseIf, &Directive{Type: DirectiveElseIf, RawExpression: "cond2"})
	node.SetDirective(DirectiveRef, &Directive{Type: DirectiveRef, RawExpression: "myRef"})
	node.SetDirective(DirectiveSlot, &Directive{Type: DirectiveSlot, RawExpression: "header"})
	node.SetDirective(DirectiveClass, &Directive{Type: DirectiveClass})
	node.SetDirective(DirectiveStyle, &Directive{Type: DirectiveStyle})
	node.SetDirective(DirectiveText, &Directive{Type: DirectiveText})
	node.SetDirective(DirectiveContext, &Directive{Type: DirectiveContext})
	node.SetDirective(DirectiveScaffold, &Directive{Type: DirectiveScaffold})

	node.Reset()

	assert.Equal(t, NodeType(0), node.NodeType, "NodeType should be zeroed")
	assert.Equal(t, "", node.TagName, "TagName should be empty")
	assert.Equal(t, "", node.TextContent, "TextContent should be empty")
	assert.Equal(t, "", node.InnerHTML, "InnerHTML should be empty")
	assert.Equal(t, FormatAuto, node.PreferredFormat, "PreferredFormat should be FormatAuto")
	assert.False(t, node.IsPooled, "IsPooled should be false")
	assert.False(t, node.IsContentEditable, "IsContentEditable should be false")
	assert.False(t, node.PreserveWhitespace, "PreserveWhitespace should be false")
	assert.False(t, node.IsHoisted, "IsHoisted should be false")

	assert.Nil(t, node.Attributes, "Attributes should be nil")
	assert.Nil(t, node.Children, "Children should be nil")
	assert.Nil(t, node.PrerenderedHTML, "PrerenderedHTML should be nil")

	assert.Nil(t, node.GetDirective(DirectiveIf), "DirIf should be nil")
	assert.Nil(t, node.GetDirective(DirectiveElseIf), "DirElseIf should be nil")
	assert.Nil(t, node.GetDirective(DirectiveElse), "DirElse should be nil")
	assert.Nil(t, node.GetDirective(DirectiveFor), "DirFor should be nil")
	assert.Nil(t, node.GetDirective(DirectiveShow), "DirShow should be nil")
	assert.Nil(t, node.GetDirective(DirectiveModel), "DirModel should be nil")
	assert.Nil(t, node.GetDirective(DirectiveRef), "DirRef should be nil")
	assert.Nil(t, node.GetDirective(DirectiveSlot), "DirSlot should be nil")
	assert.Nil(t, node.GetDirective(DirectiveClass), "DirClass should be nil")
	assert.Nil(t, node.GetDirective(DirectiveStyle), "DirStyle should be nil")
	assert.Nil(t, node.GetDirective(DirectiveText), "DirText should be nil")
	assert.Nil(t, node.GetDirective(DirectiveHTML), "DirHTML should be nil")
	assert.Nil(t, node.GetDirective(DirectiveKey), "DirKey should be nil")
	assert.Nil(t, node.GetDirective(DirectiveContext), "DirContext should be nil")
	assert.Nil(t, node.GetDirective(DirectiveScaffold), "DirScaffold should be nil")
	assert.Nil(t, node.Key, "Key should be nil")
	assert.Nil(t, node.GoAnnotations, "GoAnnotations should be nil")
}

func TestPropValue_GetSetGoAnnotation(t *testing.T) {
	t.Parallel()

	t.Run("set annotation and get it back", func(t *testing.T) {
		t.Parallel()
		pv := &PropValue{}
		ann := &GoGeneratorAnnotation{
			DynamicAttributeOrigins: map[string]string{"foo": "bar"},
		}
		pv.SetGoAnnotation(ann)
		result := pv.GetGoAnnotation()
		assert.Same(t, ann, result, "GetGoAnnotation should return the same annotation that was set")
	})

	t.Run("nil annotation returns nil", func(t *testing.T) {
		t.Parallel()
		pv := &PropValue{}
		result := pv.GetGoAnnotation()
		assert.Nil(t, result, "GetGoAnnotation on a fresh PropValue should return nil")
	})
}

func TestPartialInvocationInfoCloneKeepsEveryField(t *testing.T) {
	t.Parallel()

	original := &PartialInvocationInfo{
		InvocationKey:        "child_key",
		PartialAlias:         "card",
		PartialPackageName:   "partials_card",
		RequestOverrides:     map[string]PropValue{"lang": {}},
		PassedProps:          map[string]PropValue{"title": {}},
		InvokerPackageAlias:  "partials_layout",
		InvokerInvocationKey: "parent_key",
		Location:             Location{Line: 3, Column: 5},
	}

	clone := original.Clone()

	assert.Equal(t, original, clone)
	assert.NotSame(t, original, clone)
}

func TestTemplateASTDeepCloneChecked(t *testing.T) {
	t.Parallel()

	nested := func(depth int) *TemplateAST {
		root := &TemplateNode{NodeType: NodeElement, TagName: "div"}
		node := root
		for range depth {
			child := &TemplateNode{NodeType: NodeElement, TagName: "div"}
			node.Children = []*TemplateNode{child}
			node = child
		}
		return &TemplateAST{RootNodes: []*TemplateNode{root}}
	}
	testCases := []struct {
		tree    *TemplateAST
		name    string
		wantErr bool
	}{
		{name: "a tree within the bound is copied", tree: nested(MaxCloneDepth)},
		{name: "a tree beyond the bound is refused", tree: nested(MaxCloneDepth + 1), wantErr: true},
		{name: "a nil tree copies to nil", tree: nil},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			clone, err := testCase.tree.DeepCloneChecked()

			if testCase.wantErr {
				require.ErrorIs(t, err, ErrCloneDepthExceeded)
				assert.Nil(t, clone)
				return
			}
			require.NoError(t, err)
			if testCase.tree == nil {
				assert.Nil(t, clone)
				return
			}
			assert.NotSame(t, testCase.tree.RootNodes[0], clone.RootNodes[0])
		})
	}
}

func TestDeepCloneAllocationBudget(t *testing.T) {
	testCases := []struct {
		name   string
		source string
		budget allocbudget.Budget
		hoist  bool
	}{
		{
			name:   "an element with static attributes",
			source: `<div class="card" id="main"></div>`,
			budget: allocbudget.Budget{Allocs: 4.5, Bytes: 600},
		},
		{
			name:   "a hoisted element copies its mark without allocating",
			source: `<div class="card" id="main"></div>`,
			hoist:  true,
			budget: allocbudget.Budget{Allocs: 4.5, Bytes: 600},
		},
		{
			name:   "an element with one slotted directive shares the directive and its slot",
			source: `<div p-if="visible"></div>`,
			budget: allocbudget.Budget{Allocs: 5.5, Bytes: 690},
		},
		{
			name:   "an element with two slotted directives",
			source: `<li p-for="item in items" p-show="item.on"></li>`,
			budget: allocbudget.Budget{Allocs: 11.5, Bytes: 1170},
		},
		{
			name:   "an element with an event and a dynamic attribute shares its node and extras",
			source: `<button p-on:click="save()" :disabled="busy"></button>`,
			budget: allocbudget.Budget{Allocs: 10.5, Bytes: 1480},
		},
		{
			name:   "interpolated text shares its node and extras",
			source: `<p>{{ name }}</p>`,
			budget: allocbudget.Budget{Allocs: 7.5, Bytes: 1040},
		},
		{
			name:   "a representative template",
			source: representativeTemplate,
			budget: allocbudget.Budget{Allocs: 84.5, Bytes: 10520},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tree, err := Parse(t.Context(), testCase.source, "budget.pk", nil)
			require.NoError(t, err)
			tree.RootNodes[0].IsHoisted = testCase.hoist

			allocbudget.Assert(t, testCase.budget, func() {
				copied, cloneErr := tree.DeepClone()
				require.NoError(t, cloneErr)
				require.NotNil(t, copied)
			})
		})
	}
}

func TestDeepCloneKeepsSlotsAndExtrasIndependent(t *testing.T) {
	testCases := []struct {
		name   string
		source string
		kind   DirectiveType
	}{
		{name: "a single slotted directive", source: `<div p-if="visible"></div>`, kind: DirectiveIf},
		{name: "several slotted directives", source: `<li p-for="item in items" p-show="item.on"></li>`, kind: DirectiveShow},
		{name: "a slotted directive beside extras", source: `<a p-if="ok" :href="url"></a>`, kind: DirectiveIf},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			tree, err := Parse(t.Context(), testCase.source, "clone.pk", nil)
			require.NoError(t, err)
			original := tree.RootNodes[0]

			clone := original.DeepClone()
			clone.GetDirective(testCase.kind).RawExpression = "changed"
			clone.SetDiagnostics([]*Diagnostic{{Message: "changed"}})

			assert.NotEqual(t, "changed", original.GetDirective(testCase.kind).RawExpression)
			assert.Empty(t, original.Diagnostics())
			assert.Equal(t, original.DynamicAttributes(), clone.DynamicAttributes())
			assert.Equal(t, len(original.directives), len(clone.directives))
		})
	}
}
