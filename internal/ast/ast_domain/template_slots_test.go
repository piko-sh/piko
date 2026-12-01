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
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTemplateNodeSize(t *testing.T) {
	nodeType := reflect.TypeFor[TemplateNode]()
	preserveWhitespace, ok := nodeType.FieldByName("PreserveWhitespace")
	require.True(t, ok)
	isHoisted, ok := nodeType.FieldByName("IsHoisted")
	require.True(t, ok)
	require.Equal(t, uintptr(288), nodeType.Size())
	require.Equal(t, uintptr(283), preserveWhitespace.Offset)
	require.Equal(t, uintptr(284), isHoisted.Offset, "the hoisting mark sits in the tail padding, which keeps three bytes")
	require.LessOrEqual(t, reflect.TypeFor[Location]().Size(), uintptr(8))
}

func TestSetDirective(t *testing.T) {
	first := &Directive{RawExpression: "first"}
	second := &Directive{RawExpression: "second"}
	testCases := []struct {
		build func() *TemplateNode
		want  map[DirectiveType]*Directive
		name  string
		slots int
	}{
		{
			name:  "a set directive is read back by its type",
			build: func() *TemplateNode { return (&TemplateNode{}).SetDirective(DirectiveIf, first) },
			want:  map[DirectiveType]*Directive{DirectiveIf: first, DirectiveFor: nil},
			slots: 1,
		},
		{
			name: "setting a type again replaces its directive",
			build: func() *TemplateNode {
				return (&TemplateNode{}).SetDirective(DirectiveIf, first).SetDirective(DirectiveIf, second)
			},
			want:  map[DirectiveType]*Directive{DirectiveIf: second},
			slots: 1,
		},
		{
			name: "directives of different types are kept apart",
			build: func() *TemplateNode {
				return (&TemplateNode{}).SetDirective(DirectiveIf, first).SetDirective(DirectiveClass, second)
			},
			want:  map[DirectiveType]*Directive{DirectiveIf: first, DirectiveClass: second},
			slots: 2,
		},
		{
			name: "a nil directive empties the slot",
			build: func() *TemplateNode {
				return (&TemplateNode{}).SetDirective(DirectiveIf, first).SetDirective(DirectiveIf, nil)
			},
			want:  map[DirectiveType]*Directive{DirectiveIf: nil},
			slots: 0,
		},
		{
			name: "clearing the first of several keeps the rest",
			build: func() *TemplateNode {
				return threeSlotNode(first, second).SetDirective(DirectiveIf, nil)
			},
			want:  map[DirectiveType]*Directive{DirectiveIf: nil, DirectiveFor: first, DirectiveClass: second},
			slots: 2,
		},
		{
			name: "clearing the middle of several keeps the rest",
			build: func() *TemplateNode {
				return threeSlotNode(first, second).SetDirective(DirectiveFor, nil)
			},
			want:  map[DirectiveType]*Directive{DirectiveIf: first, DirectiveFor: nil, DirectiveClass: second},
			slots: 2,
		},
		{
			name: "clearing the last of several keeps the rest",
			build: func() *TemplateNode {
				return threeSlotNode(first, second).SetDirective(DirectiveClass, nil)
			},
			want:  map[DirectiveType]*Directive{DirectiveIf: first, DirectiveFor: first, DirectiveClass: nil},
			slots: 2,
		},
		{
			name:  "a type without a slot is ignored",
			build: func() *TemplateNode { return (&TemplateNode{}).SetDirective(DirectiveOn, first) },
			want:  map[DirectiveType]*Directive{DirectiveOn: nil},
			slots: 0,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			node := testCase.build()
			for kind, want := range testCase.want {
				assert.Same(t, want, node.GetDirective(kind), "directive %s", kind)
			}
			assert.Len(t, node.directives, testCase.slots)
		})
	}
}

func TestClearingASlotAtEitherEndAllocatesNothing(t *testing.T) {
	directive := &Directive{RawExpression: "loop"}
	testCases := []struct {
		name  string
		kinds []DirectiveType
		clear DirectiveType
	}{
		{name: "the only slot", kinds: []DirectiveType{DirectiveFor}, clear: DirectiveFor},
		{name: "the first slot", kinds: []DirectiveType{DirectiveFor, DirectiveIf}, clear: DirectiveFor},
		{name: "the last slot", kinds: []DirectiveType{DirectiveFor, DirectiveIf}, clear: DirectiveIf},
		{name: "an empty slot", kinds: []DirectiveType{DirectiveFor}, clear: DirectiveIf},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			original := &TemplateNode{}
			for _, kind := range testCase.kinds {
				original.SetDirective(kind, directive)
			}
			allocations := testing.AllocsPerRun(100, func() {
				node := *original
				node.SetDirective(testCase.clear, nil)
			})
			assert.Zero(t, allocations)
		})
	}
}

func TestClearingASlotOnAShallowCopyLeavesTheOriginalAlone(t *testing.T) {
	first := &Directive{RawExpression: "first"}
	second := &Directive{RawExpression: "second"}
	original := (&TemplateNode{}).SetDirective(DirectiveIf, first).SetDirective(DirectiveFor, second)
	shallowCopy := *original

	shallowCopy.SetDirective(DirectiveIf, nil)
	shallowCopy.SetDirective(DirectiveShow, first)

	assert.Same(t, first, original.GetDirective(DirectiveIf))
	assert.Same(t, second, original.GetDirective(DirectiveFor))
	assert.Nil(t, original.GetDirective(DirectiveShow))
	assert.Len(t, original.directives, 2)
	assert.Nil(t, shallowCopy.GetDirective(DirectiveIf))
	assert.Same(t, first, shallowCopy.GetDirective(DirectiveShow))
}

func threeSlotNode(first, second *Directive) *TemplateNode {
	return (&TemplateNode{}).
		SetDirective(DirectiveIf, first).
		SetDirective(DirectiveFor, first).
		SetDirective(DirectiveClass, second)
}

func TestGetDirectiveReadsUnslottedDirectives(t *testing.T) {
	node := (&TemplateNode{}).SetDirectives([]Directive{{Type: DirectiveOn, RawExpression: "click"}})

	directive := node.GetDirective(DirectiveOn)

	require.NotNil(t, directive)
	assert.Equal(t, "click", directive.RawExpression)
	assert.Nil(t, (*TemplateNode)(nil).GetDirective(DirectiveIf))
}

func TestShallowCopiesKeepTheirOwnSlotsAndExtras(t *testing.T) {
	original := (&TemplateNode{}).
		SetDirective(DirectiveIf, &Directive{RawExpression: "original"}).
		SetBinds(map[string]*Directive{"title": {RawExpression: "original"}})
	copied := *original

	copied.SetDirective(DirectiveIf, &Directive{RawExpression: "copy"})
	copied.SetDirective(DirectiveFor, &Directive{RawExpression: "copy"})
	copied.SetBinds(nil)

	assert.Equal(t, "original", original.GetDirective(DirectiveIf).RawExpression)
	assert.Nil(t, original.GetDirective(DirectiveFor))
	assert.Contains(t, original.Binds(), "title")
	assert.Nil(t, copied.Binds())
}

func TestExtrasAccessors(t *testing.T) {
	events := map[string][]Directive{"click": {{RawExpression: "go"}}}
	testCases := []struct {
		set  func(node *TemplateNode)
		read func(node *TemplateNode) any
		want any
		name string
	}{
		{
			name: "custom events",
			set:  func(node *TemplateNode) { node.SetCustomEvents(events) },
			read: func(node *TemplateNode) any { return node.CustomEvents() },
			want: events,
		},
		{
			name: "dom events",
			set:  func(node *TemplateNode) { node.SetOnEvents(events) },
			read: func(node *TemplateNode) any { return node.OnEvents() },
			want: events,
		},
		{
			name: "binds",
			set:  func(node *TemplateNode) { node.SetBinds(map[string]*Directive{"title": nil}) },
			read: func(node *TemplateNode) any { return node.Binds() },
			want: map[string]*Directive{"title": nil},
		},
		{
			name: "timeline directives",
			set:  func(node *TemplateNode) { node.SetTimelineDirectives(map[string]*Directive{"hidden": nil}) },
			read: func(node *TemplateNode) any { return node.TimelineDirectives() },
			want: map[string]*Directive{"hidden": nil},
		},
		{
			name: "rich text",
			set:  func(node *TemplateNode) { node.SetRichText([]TextPart{{Literal: "a", IsLiteral: true}}) },
			read: func(node *TemplateNode) any { return node.RichText() },
			want: []TextPart{{Literal: "a", IsLiteral: true}},
		},
		{
			name: "diagnostics",
			set:  func(node *TemplateNode) { node.SetDiagnostics([]*Diagnostic{{Message: "m"}}) },
			read: func(node *TemplateNode) any { return node.Diagnostics() },
			want: []*Diagnostic{{Message: "m"}},
		},
		{
			name: "dynamic attributes",
			set:  func(node *TemplateNode) { node.SetDynamicAttributes([]DynamicAttribute{{Name: "title"}}) },
			read: func(node *TemplateNode) any { return node.DynamicAttributes() },
			want: []DynamicAttribute{{Name: "title"}},
		},
		{
			name: "unslotted directives",
			set:  func(node *TemplateNode) { node.SetDirectives([]Directive{{Type: DirectiveOn}}) },
			read: func(node *TemplateNode) any { return node.Directives() },
			want: []Directive{{Type: DirectiveOn}},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			node := &TemplateNode{}
			assert.Nil(t, node.extras)
			assert.True(t, reflect.ValueOf(testCase.read(node)).IsNil(), "a node without extras reads nil")

			testCase.set(node)

			require.NotNil(t, node.extras)
			assert.Equal(t, testCase.want, testCase.read(node))
		})
	}
}

func TestStoringOnlyNilExtrasDropsThem(t *testing.T) {
	node := (&TemplateNode{}).SetOnEvents(map[string][]Directive{}).SetBinds(map[string]*Directive{})

	node.SetOnEvents(nil)
	require.NotNil(t, node.extras, "an empty but set map keeps the extras")
	node.SetBinds(nil)

	assert.Nil(t, node.extras)
}

func TestCloneCopiesSlotsAndExtras(t *testing.T) {
	original := (&TemplateNode{}).
		SetDirective(DirectiveIf, &Directive{RawExpression: "visible"}).
		SetOnEvents(map[string][]Directive{"click": {{RawExpression: "go"}}})

	clone := original.Clone()
	clone.GetDirective(DirectiveIf).RawExpression = "changed"
	clone.OnEvents()["click"][0].RawExpression = "changed"

	assert.Equal(t, "visible", original.GetDirective(DirectiveIf).RawExpression)
	assert.Equal(t, "go", original.OnEvents()["click"][0].RawExpression)
}

func TestResetDropsSlotsAndExtras(t *testing.T) {
	node := (&TemplateNode{}).
		SetDirective(DirectiveIf, &Directive{}).
		SetDiagnostics([]*Diagnostic{{Message: "m"}})

	node.Reset()

	assert.Nil(t, node.directives)
	assert.Nil(t, node.extras)
}

func TestSettingAbsentExtrasToNilAllocatesNothing(t *testing.T) {
	testCases := []struct {
		set  func(*TemplateNode)
		name string
	}{
		{name: "custom events", set: func(node *TemplateNode) { node.SetCustomEvents(nil) }},
		{name: "on events", set: func(node *TemplateNode) { node.SetOnEvents(nil) }},
		{name: "binds", set: func(node *TemplateNode) { node.SetBinds(nil) }},
		{name: "timeline directives", set: func(node *TemplateNode) { node.SetTimelineDirectives(nil) }},
		{name: "rich text", set: func(node *TemplateNode) { node.SetRichText(nil) }},
		{name: "diagnostics", set: func(node *TemplateNode) { node.SetDiagnostics(nil) }},
		{name: "dynamic attributes", set: func(node *TemplateNode) { node.SetDynamicAttributes(nil) }},
		{name: "unslotted directives", set: func(node *TemplateNode) { node.SetDirectives(nil) }},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			node := &TemplateNode{}

			allocations := testing.AllocsPerRun(100, func() { testCase.set(node) })

			assert.Zero(t, allocations)
			assert.Nil(t, node.extras)
		})
	}
}
