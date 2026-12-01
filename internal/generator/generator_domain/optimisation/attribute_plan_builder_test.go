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
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestAttributePlanner_ChildContextScopeID(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		node          *ast_domain.TemplateNode
		parentScopeID string
		componentHash map[string]*annotator_dto.VirtualComponent
		want          string
	}{
		{
			name:          "nil GoAnnotations returns parentScopeID",
			node:          &ast_domain.TemplateNode{},
			parentScopeID: "parent",
			componentHash: map[string]*annotator_dto.VirtualComponent{},
			want:          "parent",
		},
		{
			name: "nil PartialInfo returns parentScopeID",
			node: &ast_domain.TemplateNode{
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{},
			},
			parentScopeID: "parent",
			componentHash: map[string]*annotator_dto.VirtualComponent{},
			want:          "parent",
		},
		{
			name: "component not found returns parentScopeID",
			node: &ast_domain.TemplateNode{
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					PartialInfo: &ast_domain.PartialInvocationInfo{
						PartialPackageName: "nonexistent",
					},
				},
			},
			parentScopeID: "parent",
			componentHash: map[string]*annotator_dto.VirtualComponent{},
			want:          "parent",
		},
		{
			name: "found component with different scope combines child and parent",
			node: &ast_domain.TemplateNode{
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					PartialInfo: &ast_domain.PartialInvocationInfo{
						PartialPackageName: "child_hash",
					},
				},
			},
			parentScopeID: "parent_scope",
			componentHash: map[string]*annotator_dto.VirtualComponent{
				"child_hash": {HashedName: "child_scope"},
			},
			want: "child_scope parent_scope",
		},
		{
			name: "found component with same scope as parent returns child scope only",
			node: &ast_domain.TemplateNode{
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					PartialInfo: &ast_domain.PartialInvocationInfo{
						PartialPackageName: "same_hash",
					},
				},
			},
			parentScopeID: "same_scope",
			componentHash: map[string]*annotator_dto.VirtualComponent{
				"same_hash": {HashedName: "same_scope"},
			},
			want: "same_scope",
		},
		{
			name: "empty parentScopeID returns child scope only",
			node: &ast_domain.TemplateNode{
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					PartialInfo: &ast_domain.PartialInvocationInfo{
						PartialPackageName: "child_hash",
					},
				},
			},
			parentScopeID: "",
			componentHash: map[string]*annotator_dto.VirtualComponent{
				"child_hash": {HashedName: "child_scope"},
			},
			want: "child_scope",
		},
		{
			name: "parent already contains child scope returns child scope only",
			node: &ast_domain.TemplateNode{
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					PartialInfo: &ast_domain.PartialInvocationInfo{
						PartialPackageName: "child_hash",
					},
				},
			},
			parentScopeID: "child_scope other_scope",
			componentHash: map[string]*annotator_dto.VirtualComponent{
				"child_hash": {HashedName: "child_scope"},
			},
			want: "child_scope",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			planner := newTestPlanner(tc.componentHash, PlanContext{})

			got := planner.ChildContextScopeID(tc.node, tc.parentScopeID)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestAttributePlanner_EffectiveScopeIsDerivedOnce(t *testing.T) {
	t.Parallel()

	mainScope := testMainScope
	partialScope := "partials_card_2222"
	testCases := []struct {
		alias        *string
		name         string
		contextScope string
		want         string
	}{
		{name: "no alias keeps the context", contextScope: "outer", want: "outer"},
		{name: "slotted content joins the receiving partial", alias: &mainScope, contextScope: "partials_slot_3333", want: "partials_slot_3333 " + testMainScope},
		{name: "a partial root joins its parent", alias: &partialScope, contextScope: testMainScope, want: partialScope + " " + testMainScope},
		{name: "a partial's inner element keeps its own scope", alias: &partialScope, contextScope: partialScope + " " + testMainScope, want: partialScope},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			planner := newTestPlanner(nil, PlanContext{})
			node := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "p"}
			if tc.alias != nil {
				node.GoAnnotations = &ast_domain.GoGeneratorAnnotation{OriginalPackageAlias: tc.alias}
			}

			plan := planner.plan(node, tc.contextScope)

			assert.Equal(t, tc.want, plan.ScopeID)
			assert.Equal(t, []plannedSlot{{name: "partial", value: tc.want, source: attributeSourcePartialScope}}, summariseSlots(plan))
		})
	}
}

func TestAttributePlanner_EventHasAttribute(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		modifier  string
		hasScript bool
		want      bool
	}{
		{name: "action always", modifier: actionModifierName, want: true},
		{name: "helper always", modifier: helperModifierName, want: true},
		{name: "no modifier with a client script", hasScript: true, want: true},
		{name: "no modifier without a client script", want: false},
		{name: "other modifier never", modifier: "prevent", hasScript: true, want: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			planner := newTestPlanner(nil, PlanContext{ClientScripts: annotator_dto.ClientScriptFacts{HasClientScript: tc.hasScript}})
			directive := &ast_domain.Directive{Type: ast_domain.DirectiveOn, Modifier: tc.modifier}

			assert.Equal(t, tc.want, planner.eventHasAttribute(directive, &ast_domain.TemplateNode{}))
		})
	}
}

func TestIsBooleanBinding(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		annotation *ast_domain.GoGeneratorAnnotation
		expression ast_domain.Expression
		name       string
		want       bool
	}{
		{name: "own bool annotation", annotation: typedAnnotation("bool"), want: true},
		{name: "own string annotation", annotation: typedAnnotation("string"), want: false},
		{name: "expression bool annotation", expression: &ast_domain.Identifier{Name: "x", GoAnnotations: typedAnnotation("bool")}, want: true},
		{name: "no annotation anywhere", expression: &ast_domain.Identifier{Name: "x"}, want: false},
		{name: "annotation without a resolved type", annotation: &ast_domain.GoGeneratorAnnotation{}, want: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, isBooleanBinding(tc.annotation, tc.expression))
		})
	}
}

func TestNewPlanner_ToleratesMissingComponents(t *testing.T) {
	t.Parallel()

	planner := NewPlanner(PlanContext{})
	node := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div", GoAnnotations: partialInvocation("anything")}

	plan := planner.plan(node, "scope")

	assert.Equal(t, []plannedSlot{{name: "partial", value: "scope", source: attributeSourcePartialScope}}, summariseSlots(plan))
}
