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
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	planPartialHash = "partials_card_2222"
	planScope       = "pages_main_1111"
)

func planComponents() map[string]*annotator_dto.VirtualComponent {
	return map[string]*annotator_dto.VirtualComponent{
		"private_hash": {HashedName: "private_hash", PartialName: "private"},
		planPartialHash: {
			HashedName:  planPartialHash,
			PartialName: "card",
			PartialSrc:  "/partials/card",
			IsPublic:    true,
		},
	}
}

func partialInvocation(packageName string) *ast_domain.GoGeneratorAnnotation {
	return &ast_domain.GoGeneratorAnnotation{PartialInfo: &ast_domain.PartialInvocationInfo{PartialPackageName: packageName, InvocationKey: "card_1"}}
}

func stringBinding(name string) *ast_domain.Directive {
	return &ast_domain.Directive{
		Type:          ast_domain.DirectiveBind,
		Arg:           name,
		Expression:    &ast_domain.Identifier{Name: name},
		GoAnnotations: typedAnnotation("string"),
	}
}

func boolBinding(name string) *ast_domain.Directive {
	return &ast_domain.Directive{
		Type:          ast_domain.DirectiveBind,
		Arg:           name,
		Expression:    &ast_domain.Identifier{Name: name},
		GoAnnotations: typedAnnotation("bool"),
	}
}

func staticActionDirective() ast_domain.Directive {
	return ast_domain.Directive{
		Type:          ast_domain.DirectiveOn,
		Modifier:      actionModifierName,
		IsStaticEvent: true,
		Expression: &ast_domain.CallExpression{
			Callee: &ast_domain.Identifier{Name: "save"},
			Args:   []ast_domain.Expression{&ast_domain.StringLiteral{Value: "café"}},
		},
	}
}

func dynamicActionDirective(modifier string) ast_domain.Directive {
	return ast_domain.Directive{
		Type:     ast_domain.DirectiveOn,
		Modifier: modifier,
		Expression: &ast_domain.CallExpression{
			Callee: &ast_domain.Identifier{Name: "save"},
			Args:   []ast_domain.Expression{&ast_domain.Identifier{Name: "item"}},
		},
	}
}

func TestAttributePlanSources_Slots(t *testing.T) {
	t.Parallel()

	staticAction := staticActionDirective()
	staticPayload := encodeStaticEventPayload(&staticAction)
	widthSrcset := []ast_domain.ResponsiveVariantMetadata{{URL: "/a-320.png", Width: 320}, {URL: "/a-640.png", Width: 640}}
	densitySrcset := []ast_domain.ResponsiveVariantMetadata{{URL: "/a-1x.png", Density: "1x"}, {URL: "/a-2x.png", Density: "2x"}}
	effectiveKey := &ast_domain.StringLiteral{Value: "r.0:1"}

	testCases := []struct {
		node       *ast_domain.TemplateNode
		facts      annotator_dto.ClientScriptFacts
		name       string
		scopeID    string
		hashedName string
		expected   []plannedSlot
	}{
		{
			name:     "text node has no slots",
			node:     &ast_domain.TemplateNode{NodeType: ast_domain.NodeText, TextContent: "hi"},
			scopeID:  planScope,
			expected: []plannedSlot{},
		},
		{
			name:     "element without scope or attributes has no slots",
			node:     &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "br"},
			expected: []plannedSlot{},
		},
		{
			name:     "element in a scope carries the scope",
			node:     &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div"},
			scopeID:  planScope,
			expected: []plannedSlot{{name: "partial", value: planScope, source: attributeSourcePartialScope}},
		},
		{
			name:     "fragment carries no scope",
			node:     &ast_domain.TemplateNode{NodeType: ast_domain.NodeFragment},
			scopeID:  planScope,
			expected: []plannedSlot{},
		},
		{
			name: "an authored partial attribute suppresses scope and partial info",
			node: &ast_domain.TemplateNode{
				NodeType:      ast_domain.NodeElement,
				TagName:       "div",
				Attributes:    []ast_domain.HTMLAttribute{{Name: "partial", Value: "outer inner"}},
				GoAnnotations: partialInvocation(planPartialHash),
			},
			scopeID:  planScope,
			expected: []plannedSlot{{name: "partial", value: "outer inner", source: attributeSourceAuthor}},
		},
		{
			name:    "private partial info replaces the scope",
			node:    &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div", GoAnnotations: partialInvocation("private_hash")},
			scopeID: planScope,
			expected: []plannedSlot{
				{name: "partial", value: "private_hash", source: attributeSourcePartialInfo},
				{name: "partial_name", value: "private", source: attributeSourcePartialInfo},
			},
		},
		{
			name:    "public partial info adds its source",
			node:    &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div", GoAnnotations: partialInvocation(planPartialHash)},
			scopeID: planScope,
			expected: []plannedSlot{
				{name: "partial", value: planPartialHash, source: attributeSourcePartialInfo},
				{name: "partial_name", value: "card", source: attributeSourcePartialInfo},
				{name: "partial_src", value: "/partials/card", source: attributeSourcePartialInfo},
			},
		},
		{
			name:     "unknown partial falls back to the scope",
			node:     &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div", GoAnnotations: partialInvocation("missing")},
			scopeID:  planScope,
			expected: []plannedSlot{{name: "partial", value: planScope, source: attributeSourcePartialScope}},
		},
		{
			name:     "literal key is static and escaped",
			node:     &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "li", Key: &ast_domain.StringLiteral{Value: "a&b"}},
			expected: []plannedSlot{{name: "p-key", value: "a&amp;b", source: AttributeSourceKey}},
		},
		{
			name:     "dynamic key is a writer",
			node:     &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "li", Key: &ast_domain.Identifier{Name: "item"}},
			expected: []plannedSlot{{name: "p-key", source: AttributeSourceKey, kind: AttributeSlotWriter}},
		},
		{
			name: "effective key wins over the node key",
			node: &ast_domain.TemplateNode{
				NodeType:      ast_domain.NodeElement,
				TagName:       "li",
				Key:           &ast_domain.Identifier{Name: "item"},
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{EffectiveKeyExpression: effectiveKey},
			},
			expected: []plannedSlot{{name: "p-key", value: "r.0:1", source: AttributeSourceKey}},
		},
		{
			name:       "ref with a component hash emits both ref attributes",
			node:       (&ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div"}).SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{RawExpression: "card<"}),
			hashedName: planPartialHash,
			expected: []plannedSlot{
				{name: "p-ref", value: "card&lt;", source: attributeSourceRef},
				{name: "data-pk-partial", value: planPartialHash, source: attributeSourceRef},
			},
		},
		{
			name:     "ref without a component hash emits only p-ref",
			node:     (&ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div"}).SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{RawExpression: "card"}),
			expected: []plannedSlot{{name: "p-ref", value: "card", source: attributeSourceRef}},
		},
		{
			name: "static class and style stay in source order",
			node: &ast_domain.TemplateNode{
				NodeType:   ast_domain.NodeElement,
				TagName:    "div",
				Attributes: []ast_domain.HTMLAttribute{{Name: "id", Value: "x"}, {Name: "class", Value: "a&b"}, {Name: "style", Value: "color: red"}},
			},
			expected: []plannedSlot{
				{name: "id", value: "x", source: attributeSourceAuthor},
				{name: "class", value: "a&amp;b", source: attributeSourceAuthor},
				{name: "style", value: "color: red", source: attributeSourceAuthor},
			},
		},
		{
			name: "dynamic class and p-show move class and style to writers",
			node: (&ast_domain.TemplateNode{
				NodeType:   ast_domain.NodeElement,
				TagName:    "div",
				Attributes: []ast_domain.HTMLAttribute{{Name: "class", Value: "a"}, {Name: "id", Value: "x"}, {Name: "style", Value: "color: red"}},
			}).SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Expression: &ast_domain.Identifier{Name: "classes"}}).SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{Expression: &ast_domain.Identifier{Name: "visible"}}),
			expected: []plannedSlot{
				{name: "id", value: "x", source: attributeSourceAuthor},
				{name: "class", source: AttributeSourceClass, kind: AttributeSlotWriter},
				{name: "style", source: AttributeSourceStyle, kind: AttributeSlotWriter},
			},
		},
		{
			name: "dynamic style attribute is a style writer",
			node: (&ast_domain.TemplateNode{
				NodeType:   ast_domain.NodeElement,
				TagName:    "div",
				Attributes: []ast_domain.HTMLAttribute{{Name: "style", Value: "color: red"}},
			}).SetDynamicAttributes([]ast_domain.DynamicAttribute{{Name: "style", Expression: &ast_domain.Identifier{Name: "styles"}}}),
			expected: []plannedSlot{{name: "style", source: AttributeSourceStyle, kind: AttributeSlotWriter}},
		},
		{
			name: "bindings in name order then dynamic attributes in source order",
			node: (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "piko:element",
			}).SetBinds(map[string]*ast_domain.Directive{"title": stringBinding("title"), "disabled": boolBinding("disabled")}).SetDynamicAttributes([]ast_domain.DynamicAttribute{
				{Name: "is", Expression: &ast_domain.Identifier{Name: "tag"}},
				{Name: "hidden", Expression: &ast_domain.Identifier{Name: "hidden"}, GoAnnotations: typedAnnotation("bool")},
				{Name: "aria-label", Expression: &ast_domain.Identifier{Name: "label"}, GoAnnotations: typedAnnotation("string")},
			}),
			expected: []plannedSlot{
				{name: "disabled", source: AttributeSourceBinding, kind: AttributeSlotRuntime},
				{name: "title", source: AttributeSourceBinding, kind: AttributeSlotWriter},
				{name: "hidden", source: AttributeSourceBinding, kind: AttributeSlotRuntime},
				{name: "aria-label", source: AttributeSourceBinding, kind: AttributeSlotWriter},
			},
		},
		{
			name: "responsive image with width descriptors keeps only the author's sizes",
			node: &ast_domain.TemplateNode{
				NodeType:      ast_domain.NodeElement,
				TagName:       "piko:img",
				Attributes:    []ast_domain.HTMLAttribute{{Name: "sizes", Value: "100vw"}},
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{Srcset: widthSrcset},
			},
			expected: []plannedSlot{
				{name: "sizes", value: "100vw", source: attributeSourceAuthor},
				{name: "srcset", value: "/a-320.png 320w, /a-640.png 640w", source: attributeSourceSrcset},
			},
		},
		{
			name: "responsive image with density descriptors has no sizes slot",
			node: &ast_domain.TemplateNode{
				NodeType:      ast_domain.NodeElement,
				TagName:       "piko:img",
				Attributes:    []ast_domain.HTMLAttribute{{Name: "sizes", Value: "100vw"}},
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{Srcset: densitySrcset},
			},
			expected: []plannedSlot{
				{name: "sizes", value: "100vw", source: attributeSourceAuthor},
				{name: "srcset", value: "/a-1x.png 1x, /a-2x.png 2x", source: attributeSourceSrcset},
			},
		},
		{
			name: "events: p-on in name order, then p-event; static payloads are static slots",
			node: (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "button",
			}).SetOnEvents(map[string][]ast_domain.Directive{
				"submit": {dynamicActionDirective(helperModifierName)},
				"click":  {staticAction, dynamicActionDirective("prevent"), {Type: ast_domain.DirectiveOn, Expression: &ast_domain.Identifier{Name: "goHandler"}}},
			}).SetCustomEvents(map[string][]ast_domain.Directive{
				"chosen": {dynamicActionDirective(actionModifierName)},
			}),
			expected: []plannedSlot{
				{name: "p-on:click", value: staticPayload, source: AttributeSourceEvent},
				{name: "p-on:submit", source: AttributeSourceEvent, kind: AttributeSlotWriter},
				{name: "p-event:chosen", source: AttributeSourceEvent, kind: AttributeSlotWriter},
			},
		},
		{
			name: "a handler without a modifier needs a client script",
			node: (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "button",
			}).SetOnEvents(map[string][]ast_domain.Directive{"click": {{Type: ast_domain.DirectiveOn, Expression: &ast_domain.Identifier{Name: "clientHandler"}}}}),
			facts:    annotator_dto.ClientScriptFacts{HasClientScript: true},
			expected: []plannedSlot{{name: "p-on:click", source: AttributeSourceEvent, kind: AttributeSlotWriter}},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			planner := newTestPlanner(planComponents(), PlanContext{ComponentHash: tc.hashedName, ClientScripts: tc.facts})

			plan := planner.plan(tc.node, tc.scopeID)

			assert.Equal(t, tc.expected, summariseSlots(plan))
		})
	}
}

func TestAttributePlanSources_PartialPropsIsARuntimeSlot(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		withProps bool
	}{
		{name: "a public partial with query-bound props gets a runtime slot", withProps: true},
		{name: "a public partial without query-bound props gets none", withProps: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			planner := newTestPlanner(planComponents(), PlanContext{PartialsWithQueryProps: map[string]bool{planPartialHash: tc.withProps}})
			node := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div", GoAnnotations: partialInvocation(planPartialHash)}

			plan := planner.plan(node, planScope)

			last := plan.Slots[len(plan.Slots)-1]
			if !tc.withProps {
				assert.NotEqual(t, AttributeSourcePartialProps, last.Source)
				assert.Zero(t, plan.RuntimeCount)
				return
			}
			assert.Equal(t, AttributeSourcePartialProps, last.Source)
			assert.Equal(t, AttributeSlotRuntime, last.Kind)
			assert.Equal(t, "card_1", last.InvocationKey)
			assert.Equal(t, 1, plan.RuntimeCount, "partial props must never be appended to a shared static slice")
		})
	}
}

func TestAttributePlanSources_CanonicalOrderAcrossSources(t *testing.T) {
	t.Parallel()

	staticAction := staticActionDirective()
	node := (&ast_domain.TemplateNode{
		NodeType:   ast_domain.NodeElement,
		TagName:    "button",
		Attributes: []ast_domain.HTMLAttribute{{Name: "type", Value: "button"}},
		Key:        &ast_domain.StringLiteral{Value: "r.0"},
	}).SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{RawExpression: "saveButton"}).SetBinds(map[string]*ast_domain.Directive{"title": stringBinding("title")}).SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Expression: &ast_domain.Identifier{Name: "classes"}}).SetOnEvents(map[string][]ast_domain.Directive{"click": {staticAction}})
	planner := newTestPlanner(planComponents(), PlanContext{ComponentHash: planPartialHash})

	plan := planner.plan(node, planScope)

	names := make([]string, 0, len(plan.Slots))
	for _, slot := range plan.Slots {
		names = append(names, slot.Name)
	}
	assert.Equal(t, []string{"partial", "p-key", "p-ref", "data-pk-partial", "type", "p-on:click", "title", "class"}, names)
}

func TestAttributePlanSources_StaticSlotsPrecedeEveryRenderTimeSlot(t *testing.T) {
	t.Parallel()

	staticAction := staticActionDirective()
	testCases := []struct {
		node     *ast_domain.TemplateNode
		name     string
		expected []plannedSlot
	}{
		{
			name: "a static event payload precedes a boolean binding",
			node: (&ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "button"}).SetBinds(map[string]*ast_domain.Directive{"disabled": boolBinding("disabled")}).SetOnEvents(map[string][]ast_domain.Directive{"click": {staticAction}}),
			expected: []plannedSlot{
				{name: "p-on:click", value: encodeStaticEventPayload(&staticAction), source: AttributeSourceEvent, kind: AttributeSlotStatic},
				{name: "disabled", source: AttributeSourceBinding, kind: AttributeSlotRuntime},
			},
		},
		{
			name: "partial props follow every static slot",
			node: &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div", GoAnnotations: partialInvocation(planPartialHash)},
			expected: []plannedSlot{
				{name: "partial", value: planPartialHash, source: attributeSourcePartialInfo, kind: AttributeSlotStatic},
				{name: "partial_name", value: "card", source: attributeSourcePartialInfo, kind: AttributeSlotStatic},
				{name: "partial_src", value: "/partials/card", source: attributeSourcePartialInfo, kind: AttributeSlotStatic},
				{name: "partial_props", source: AttributeSourcePartialProps, kind: AttributeSlotRuntime},
			},
		},
		{
			name: "a srcset precedes a boolean binding",
			node: (&ast_domain.TemplateNode{
				NodeType:      ast_domain.NodeElement,
				TagName:       "piko:img",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{Srcset: []ast_domain.ResponsiveVariantMetadata{{URL: "/a-1x.png", Density: "1x"}}},
			}).SetBinds(map[string]*ast_domain.Directive{"hidden": boolBinding("hidden")}),
			expected: []plannedSlot{
				{name: "srcset", value: "/a-1x.png 1x", source: attributeSourceSrcset, kind: AttributeSlotStatic},
				{name: "hidden", source: AttributeSourceBinding, kind: AttributeSlotRuntime},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			plan := newTestPlanner(planComponents(), PlanContext{PartialsWithQueryProps: map[string]bool{planPartialHash: true}}).plan(tc.node, "")

			assert.Equal(t, tc.expected, summariseSlots(plan))
		})
	}
}

func TestAttributePlanSources_ResponsiveImageEmitsTheAuthorsSizesOnce(t *testing.T) {
	t.Parallel()

	widthSrcset := []ast_domain.ResponsiveVariantMetadata{{URL: "/a-320.png", Width: 320}, {URL: "/a-640.png", Width: 640}}
	testCases := []struct {
		name       string
		attributes []ast_domain.HTMLAttribute
		wantSizes  []string
	}{
		{name: "lower-case sizes", attributes: []ast_domain.HTMLAttribute{{Name: "sizes", Value: "(max-width: 600px) 100vw, 50vw"}}, wantSizes: []string{"(max-width: 600px) 100vw, 50vw"}},
		{name: "mixed-case sizes", attributes: []ast_domain.HTMLAttribute{{Name: "Sizes", Value: "100vw"}}, wantSizes: []string{"100vw"}},
		{name: "no sizes", attributes: []ast_domain.HTMLAttribute{{Name: "alt", Value: "a"}}, wantSizes: nil},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			node := &ast_domain.TemplateNode{
				NodeType:      ast_domain.NodeElement,
				TagName:       "piko:img",
				Attributes:    tc.attributes,
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{Srcset: widthSrcset},
			}
			planner := newTestPlanner(planComponents(), PlanContext{})

			plan := planner.plan(node, "")

			var sizes []string
			for _, slot := range plan.Slots {
				if strings.EqualFold(slot.Name, "sizes") {
					sizes = append(sizes, slot.Value)
				}
			}
			assert.Equal(t, tc.wantSizes, sizes)
		})
	}
}

func TestAttributePlanSources_StaticSlotsAreEscaped(t *testing.T) {
	t.Parallel()

	const unsafeValue = `x" onmouseover="alert(1) & <b>`
	escapedValue := ast_domain.EscapeStaticHTML(unsafeValue)
	components := map[string]*annotator_dto.VirtualComponent{
		planPartialHash: {
			HashedName:  unsafeValue,
			PartialName: unsafeValue,
			PartialSrc:  unsafeValue,
			IsPublic:    true,
		},
	}

	testCases := []struct {
		node       *ast_domain.TemplateNode
		name       string
		scopeID    string
		hashedName string
		expected   []plannedSlot
	}{
		{
			name:    "partial info",
			node:    &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div", GoAnnotations: partialInvocation(planPartialHash)},
			scopeID: planScope,
			expected: []plannedSlot{
				{name: "partial", value: escapedValue, source: attributeSourcePartialInfo},
				{name: "partial_name", value: escapedValue, source: attributeSourcePartialInfo},
				{name: "partial_src", value: escapedValue, source: attributeSourcePartialInfo},
			},
		},
		{
			name:     "partial scope",
			node:     &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div"},
			scopeID:  unsafeValue,
			expected: []plannedSlot{{name: "partial", value: escapedValue, source: attributeSourcePartialScope}},
		},
		{
			name: "ref scope",
			node: (&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
			}).SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{Type: ast_domain.DirectiveRef, RawExpression: "panel"}),
			hashedName: unsafeValue,
			expected: []plannedSlot{
				{name: "p-ref", value: "panel", source: attributeSourceRef},
				{name: "data-pk-partial", value: escapedValue, source: attributeSourceRef},
			},
		},
		{
			name: "srcset",
			node: &ast_domain.TemplateNode{
				NodeType:      ast_domain.NodeElement,
				TagName:       "piko:img",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{Srcset: []ast_domain.ResponsiveVariantMetadata{{URL: unsafeValue, Density: "1x"}}},
			},
			expected: []plannedSlot{{name: "srcset", value: escapedValue + " 1x", source: attributeSourceSrcset}},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			planner := newTestPlanner(components, PlanContext{ComponentHash: tc.hashedName})

			assert.Equal(t, tc.expected, summariseSlots(planner.plan(tc.node, tc.scopeID)))
		})
	}
}
