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
	"fmt"

	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// partialInfoSlotBound is the most slots the partial info row adds.
	partialInfoSlotBound = 3

	// refSlotBound is the most slots the ref row adds.
	refSlotBound = 2

	// scopeAndKeySlotBound is the most slots the scope and static key rows add together.
	scopeAndKeySlotBound = 2
)

// materialiseStaticAttributes stores escaped static attributes in canonical order and
// escapes static text.
//
// Class and style values that a runtime writer merges stay raw in StaticMerge unless the
// template omits its writers. Changed nodes and their ancestors are copied. Other nodes
// remain shared with the input.
//
// Takes unit (*unit) which holds the copy to normalise and the component facts.
//
// Returns error when the template is deeper than ast_domain.MaxCloneDepth.
func materialiseStaticAttributes(unit *unit) error {
	bounds := slabBounds{nodes: 0, children: 0, attributes: 0, annotations: 0}
	for _, root := range unit.template.RootNodes {
		if err := bounds.count(root, 0); err != nil {
			return err
		}
		if unit.passes.Has(HoistStaticSubtrees) {
			bounds.countHoist(root)
		}
		if unit.passes.Has(PrerenderStaticSubtrees) {
			bounds.countHoist(root)
		}
		if unit.passes.Has(FoldClassObjects) {
			bounds.countFold(root, classObjectFold)
		}
		if unit.passes.Has(FoldStyleObjects) {
			bounds.countFold(root, styleObjectFold)
		}
	}
	unit.slabs = newSlabs(bounds)
	walk := &materialisationWalk{unit: unit, planner: NewPlanner(unit.planContext()), plan: newAttributePlan("", nil)}
	for index, root := range unit.template.RootNodes {
		materialised, err := walk.node(root, unit.mainComponent.HashedName, 0)
		if err != nil {
			return err
		}
		unit.template.RootNodes[index] = materialised
	}
	return nil
}

// count adds the bounds of a subtree.
//
// Takes node (*ast_domain.TemplateNode) which is the subtree root.
// Takes depth (int) which is its depth below the template root.
//
// Returns error when the subtree is deeper than ast_domain.MaxCloneDepth.
func (bounds *slabBounds) count(node *ast_domain.TemplateNode, depth int) error {
	if depth > ast_domain.MaxCloneDepth {
		return fmt.Errorf("materialising a node %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	if isPlannedNode(node) || len(node.Children) > 0 || ast_domain.NeedsStaticHTMLEscape(node.TextContent) {
		bounds.nodes++
		bounds.children += len(node.Children)
	}
	if isPlannedNode(node) {
		bounds.attributes += staticSlotBound(node)
	}
	for _, child := range node.Children {
		if err := bounds.count(child, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// staticSlotBound returns an upper bound of the static slots of a node's plan.
//
// Takes node (*ast_domain.TemplateNode) which is an element or fragment.
//
// Returns int which is the bound.
func staticSlotBound(node *ast_domain.TemplateNode) int {
	bound := len(node.Attributes) + scopeAndKeySlotBound
	if node.GoAnnotations != nil && node.GoAnnotations.PartialInfo != nil {
		bound += partialInfoSlotBound
	}
	if node.GetDirective(ast_domain.DirectiveRef) != nil {
		bound += refSlotBound
	}
	if node.TagName == ast_domain.TagPikoImg {
		bound++
	}
	for _, handlers := range node.OnEvents() {
		bound += len(handlers)
	}
	for _, handlers := range node.CustomEvents() {
		bound += len(handlers)
	}
	return bound
}

// materialisationWalk is the state of one materialisation walk.
type materialisationWalk struct {
	// unit is the stage's unit, which owns the slabs.
	unit *unit

	// planner plans the static half of each node.
	planner *Planner

	// plan is the plan every node is planned into, so its slot buffer is reused.
	plan AttributePlan
}

// node materialises one node and its subtree.
//
// Takes node (*ast_domain.TemplateNode) which is the node, shared with the input or a
// copy.
// Takes contextScopeID (string) which is the scope chain its parent hands it.
// Takes depth (int) which is its depth below the template root.
//
// Returns *ast_domain.TemplateNode which is node itself when nothing in its subtree
// changes, or its materialised copy.
// Returns error when the subtree is deeper than ast_domain.MaxCloneDepth.
func (walk *materialisationWalk) node(node *ast_domain.TemplateNode, contextScopeID string, depth int) (*ast_domain.TemplateNode, error) {
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("materialising a node %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	walk.planner.planStatic(node, contextScopeID, &walk.plan)
	attributes, attributesChanged := walk.attributes(node, walk.plan.Slots)
	children, childrenChanged, err := walk.children(node, walk.planner.ChildContextScopeID(node, walk.plan.ScopeID), depth)
	if err != nil {
		return nil, err
	}
	text := ast_domain.EscapeStaticHTML(node.TextContent)
	staticClass, staticStyle := walk.writtenStatics(node)
	convertsDirectives := walk.convertsRenderedDirectives(node)
	if !attributesChanged && !childrenChanged && text == node.TextContent && staticClass == "" && staticStyle == "" && !convertsDirectives {
		return node, nil
	}
	materialised := walk.unit.slabs.node(node)
	materialised.Attributes = attributes
	materialised.Children = children
	materialised.TextContent = text
	if staticClass != "" {
		writeClassMerge(materialised, staticClass)
	}
	if staticStyle != "" {
		writeStyleMerge(materialised, staticStyle)
	}
	if convertsDirectives {
		walk.clearConvertedDirectives(materialised)
	}
	return materialised, nil
}

// convertsRenderedDirectives detects p-ref and static event directives already
// represented by attributes in a writer-free template.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
//
// Returns bool which is true when the node's copy must drop those directives.
func (walk *materialisationWalk) convertsRenderedDirectives(node *ast_domain.TemplateNode) bool {
	if !walk.unit.rendersWithoutWriters || !isPlannedNode(node) {
		return false
	}
	return hasRefAttribute(node) ||
		walk.hasStaticEventAttribute(node, node.OnEvents()) ||
		walk.hasStaticEventAttribute(node, node.CustomEvents())
}

// clearConvertedDirectives removes p-ref and event directives already materialised as
// static attributes. Dynamic handlers and those without attributes remain.
//
// Takes node (*ast_domain.TemplateNode) which is a stage copy.
func (walk *materialisationWalk) clearConvertedDirectives(node *ast_domain.TemplateNode) {
	if hasRefAttribute(node) {
		node.SetDirective(ast_domain.DirectiveRef, nil)
	}
	if walk.hasStaticEventAttribute(node, node.OnEvents()) {
		node.SetOnEvents(walk.withoutStaticEventAttributes(node, node.OnEvents()))
	}
	if walk.hasStaticEventAttribute(node, node.CustomEvents()) {
		node.SetCustomEvents(walk.withoutStaticEventAttributes(node, node.CustomEvents()))
	}
}

// hasStaticEventAttribute reports whether any handler of a group became a static
// attribute.
//
// Takes node (*ast_domain.TemplateNode) which carries the handlers.
// Takes events (map[string][]ast_domain.Directive) which is one group of handlers.
//
// Returns bool which is true when at least one handler did.
func (walk *materialisationWalk) hasStaticEventAttribute(node *ast_domain.TemplateNode, events map[string][]ast_domain.Directive) bool {
	for _, handlers := range events {
		for index := range handlers {
			if walk.planner.eventIsStaticAttribute(&handlers[index], node) {
				return true
			}
		}
	}
	return false
}

// withoutStaticEventAttributes returns a fresh group of handlers without those that
// became static attributes.
//
// Takes node (*ast_domain.TemplateNode) which carries the handlers.
// Takes events (map[string][]ast_domain.Directive) which is one group of handlers.
//
// Returns map[string][]ast_domain.Directive which holds the remaining handlers, or nil
// when none remains.
func (walk *materialisationWalk) withoutStaticEventAttributes(
	node *ast_domain.TemplateNode,
	events map[string][]ast_domain.Directive,
) map[string][]ast_domain.Directive {
	remaining := make(map[string][]ast_domain.Directive, len(events))
	for eventName, handlers := range events {
		var kept []ast_domain.Directive
		for index := range handlers {
			if !walk.planner.eventIsStaticAttribute(&handlers[index], node) {
				kept = append(kept, handlers[index])
			}
		}
		if len(kept) > 0 {
			remaining[eventName] = kept
		}
	}
	if len(remaining) == 0 {
		return nil
	}
	return remaining
}

// attributes returns the static slots of the node's attribute plan.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
// Takes slots ([]AttributeSlot) which are its static slots.
//
// Returns []ast_domain.HTMLAttribute which is the node's own slice when the slots equal
// it or the node is not an element or fragment, or a fresh slice from the slab.
// Returns bool which is true when the slice is fresh.
func (walk *materialisationWalk) attributes(node *ast_domain.TemplateNode, slots []AttributeSlot) ([]ast_domain.HTMLAttribute, bool) {
	if !isPlannedNode(node) || slotsEqualAttributes(slots, node.Attributes) {
		return node.Attributes, false
	}
	if len(slots) == 0 {
		return nil, true
	}
	attributes := walk.unit.slabs.attributeSlice(len(slots))
	for index := range slots {
		attributes[index] = syntheticAttribute(slots[index].Name, slots[index].Value)
	}
	return attributes, true
}

// children materialises a node's children.
//
// Takes node (*ast_domain.TemplateNode) which is the parent.
// Takes childScopeID (string) which is the scope chain it hands its children.
// Takes depth (int) which is the parent's depth.
//
// Returns []*ast_domain.TemplateNode which is the parent's own slice when no child
// changes, or a fresh slice from the slab.
// Returns bool which is true when the slice is fresh.
// Returns error when a subtree is too deep.
func (walk *materialisationWalk) children(
	node *ast_domain.TemplateNode,
	childScopeID string,
	depth int,
) ([]*ast_domain.TemplateNode, bool, error) {
	var fresh []*ast_domain.TemplateNode
	for index, child := range node.Children {
		materialised, err := walk.node(child, childScopeID, depth+1)
		if err != nil {
			return nil, false, err
		}
		if materialised == child && fresh == nil {
			continue
		}
		if fresh == nil {
			fresh = walk.unit.slabs.childSlice(len(node.Children))
			copy(fresh, node.Children[:index])
		}
		fresh[index] = materialised
	}
	if fresh == nil {
		return node.Children, false, nil
	}
	return fresh, true, nil
}

// writtenStatics returns the static class and style a node's writers merge, which move
// into merge forms.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
//
// Returns string which is the static class a class writer merges, or empty.
// Returns string which is the static style a style writer merges, or empty.
func (walk *materialisationWalk) writtenStatics(node *ast_domain.TemplateNode) (staticClass, staticStyle string) {
	if walk.unit.rendersWithoutWriters || !isPlannedNode(node) {
		return "", ""
	}
	if hasClassWriter(node) {
		staticClass, _ = node.GetAttribute(AttributeNameClass)
	}
	if HasStyleWriter(node) {
		staticStyle, _ = node.GetAttribute(AttributeNameStyle)
	}
	return staticClass, staticStyle
}

// writeClassMerge puts the merge form of a static class where the node's class writer
// reads its expression.
//
// Takes node (*ast_domain.TemplateNode) which is a stage copy with a class writer.
// Takes static (string) which is the raw static class.
func writeClassMerge(node *ast_domain.TemplateNode, static string) {
	replaceWriterExpression(node, ast_domain.DirectiveClass, AttributeNameClass, newStaticMerge(static, *DynamicClassExpression(node)))
}

// writeStyleMerge puts the merge form of a static style where the node's style writer
// reads its expression or, when only p-show writes the style, in a p-style directive of
// the stage's own.
//
// Takes node (*ast_domain.TemplateNode) which is a stage copy with a style writer.
// Takes static (string) which is the raw static style.
func writeStyleMerge(node *ast_domain.TemplateNode, static string) {
	if slot := DynamicStyleExpression(node); slot != nil {
		replaceWriterExpression(node, ast_domain.DirectiveStyle, AttributeNameStyle, newStaticMerge(static, *slot))
		return
	}
	node.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
		Expression:     newStaticMerge(static, nil),
		ChainKey:       nil,
		GoAnnotations:  nil,
		Arg:            "",
		Modifier:       "",
		RawExpression:  "",
		EventModifiers: nil,
		Location:       node.Location,
		NameLocation:   node.Location,
		AttributeRange: ast_domain.Range{},
		Type:           ast_domain.DirectiveStyle,
		IsStaticEvent:  false,
	})
}

// slotsEqualAttributes reports whether static slots hold exactly an attribute slice's
// names and values, in order.
//
// Takes slots ([]AttributeSlot) which are the static slots.
// Takes attributes ([]ast_domain.HTMLAttribute) which is the slice.
//
// Returns bool which is true when they match.
func slotsEqualAttributes(slots []AttributeSlot, attributes []ast_domain.HTMLAttribute) bool {
	if len(slots) != len(attributes) {
		return false
	}
	for index := range slots {
		if slots[index].Name != attributes[index].Name || slots[index].Value != attributes[index].Value {
			return false
		}
	}
	return true
}
