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
	"slices"
)

// directiveSlot holds one single-instance directive of a node with its kind.
type directiveSlot struct {
	// directive is the directive stored in the slot.
	directive *Directive

	// kind is the directive type the slot holds.
	kind DirectiveType
}

// templateNodeExtras holds optional node fields.
//
// Replacing an optional field leaves shallow copies of the node unchanged.
type templateNodeExtras struct {
	// customEvents maps custom event names to their p-event handlers.
	customEvents map[string][]Directive

	// onEvents maps DOM event names to their p-on handlers.
	onEvents map[string][]Directive

	// binds maps attribute names to their p-bind directives.
	binds map[string]*Directive

	// timelineDirectives maps timeline directive arguments to their p-timeline directives.
	timelineDirectives map[string]*Directive

	// richText holds the text parts of a text node with {{ }} interpolations.
	richText []TextPart

	// diagnostics holds parsing warnings and errors for the node.
	diagnostics []*Diagnostic

	// dynamicAttributes holds the attributes that use the :attr="expr" shorthand.
	dynamicAttributes []DynamicAttribute

	// directives holds directives that have no slot of their own.
	directives []Directive
}

// templateNodeWithExtras stores a node alongside its optional fields in one allocation.
type templateNodeWithExtras struct {
	// extras is the node's extras when it is first built.
	extras templateNodeExtras

	// node is the node, whose extras point at the extras field.
	node TemplateNode
}

// singleDirectiveStorage stores one directive alongside its slot.
type singleDirectiveStorage struct {
	// slots holds the one slot, pointing at directive.
	slots [1]directiveSlot

	// directive is the stored directive.
	directive Directive
}

var (
	// slotDirectives identifies the directive types stored in single-instance slots.
	slotDirectives = [...]bool{
		DirectiveIf: true, DirectiveElseIf: true, DirectiveElse: true, DirectiveFor: true,
		DirectiveShow: true, DirectiveModel: true, DirectiveRef: true, DirectiveMemo: true,
		DirectiveSlot: true, DirectiveClass: true, DirectiveStyle: true, DirectiveText: true,
		DirectiveHTML: true, DirectiveKey: true, DirectiveContext: true, DirectiveScaffold: true,
		DirectiveTimeline: false,
	}
)

// GetDirective finds the first directive of the given type.
//
// Takes kind (DirectiveType) which specifies the type of directive to find.
//
// Returns *Directive which is the matching directive, or nil if the node is nil or has
// none.
func (n *TemplateNode) GetDirective(kind DirectiveType) *Directive {
	if n == nil {
		return nil
	}
	if isSlotDirective(kind) {
		for index := range n.directives {
			if n.directives[index].kind == kind {
				return n.directives[index].directive
			}
		}
		return nil
	}
	directives := n.Directives()
	for index := range directives {
		if directives[index].Type == kind {
			return &directives[index]
		}
	}
	return nil
}

// SetDirective replaces a single-instance directive without changing shallow copies of
// the node.
//
// Takes kind (DirectiveType) which is the slot to set. A type without a slot, or clearing
// an empty slot, leaves the node unchanged.
// Takes directive (*Directive) which is stored, or nil to clear the slot.
//
// Returns *TemplateNode which is the receiver.
func (n *TemplateNode) SetDirective(kind DirectiveType, directive *Directive) *TemplateNode {
	if !isSlotDirective(kind) {
		return n
	}
	index := slices.IndexFunc(n.directives, func(slot directiveSlot) bool { return slot.kind == kind })
	if directive == nil {
		if index >= 0 {
			n.directives = withoutDirectiveSlot(n.directives, index)
		}
		return n
	}
	slots := make([]directiveSlot, 0, len(n.directives)+1)
	for _, slot := range n.directives {
		if slot.kind != kind {
			slots = append(slots, slot)
		}
	}
	slots = append(slots, directiveSlot{directive: directive, kind: kind})
	n.directives = slots
	return n
}

// CustomEvents maps each custom event name to its p-event handlers.
//
// Returns map[string][]Directive which is nil when the node has none.
func (n *TemplateNode) CustomEvents() map[string][]Directive {
	if n.extras == nil {
		return nil
	}
	return n.extras.customEvents
}

// SetCustomEvents replaces the node's p-event handlers.
//
// Takes events (map[string][]Directive) which maps event names to their handlers.
//
// Returns *TemplateNode which is the node.
func (n *TemplateNode) SetCustomEvents(events map[string][]Directive) *TemplateNode {
	extras := n.copyExtras()
	extras.customEvents = events
	n.storeExtras(extras)
	return n
}

// OnEvents maps each DOM event name to its p-on handlers and their modifiers.
//
// Returns map[string][]Directive which is nil when the node has none.
func (n *TemplateNode) OnEvents() map[string][]Directive {
	if n.extras == nil {
		return nil
	}
	return n.extras.onEvents
}

// SetOnEvents replaces the node's p-on handlers.
//
// Takes events (map[string][]Directive) which maps event names to their handlers.
//
// Returns *TemplateNode which is the node.
func (n *TemplateNode) SetOnEvents(events map[string][]Directive) *TemplateNode {
	extras := n.copyExtras()
	extras.onEvents = events
	n.storeExtras(extras)
	return n
}

// Binds returns the attribute names mapped to their p-bind directives.
//
// Returns map[string]*Directive which is nil when the node has none.
func (n *TemplateNode) Binds() map[string]*Directive {
	if n.extras == nil {
		return nil
	}
	return n.extras.binds
}

// SetBinds replaces the node's p-bind directives.
//
// Takes binds (map[string]*Directive) which maps attribute names to their directives.
//
// Returns *TemplateNode which is the node.
func (n *TemplateNode) SetBinds(binds map[string]*Directive) *TemplateNode {
	extras := n.copyExtras()
	extras.binds = binds
	n.storeExtras(extras)
	return n
}

// TimelineDirectives maps each p-timeline argument to its directive.
//
// Returns map[string]*Directive which is nil when the node has none.
func (n *TemplateNode) TimelineDirectives() map[string]*Directive {
	if n.extras == nil {
		return nil
	}
	return n.extras.timelineDirectives
}

// SetTimelineDirectives replaces the node's p-timeline directives.
//
// Takes directives (map[string]*Directive) which maps arguments to their directives.
//
// Returns *TemplateNode which is the node.
func (n *TemplateNode) SetTimelineDirectives(directives map[string]*Directive) *TemplateNode {
	extras := n.copyExtras()
	extras.timelineDirectives = directives
	n.storeExtras(extras)
	return n
}

// RichText returns the literal and expression parts of a parsed text node.
//
// Use OwnText or OwnRawText for rendered text.
//
// Returns []TextPart which is nil when the node has none.
func (n *TemplateNode) RichText() []TextPart {
	if n.extras == nil {
		return nil
	}
	return n.extras.richText
}

// SetRichText replaces the node's interpolated text parts.
//
// Takes parts ([]TextPart) which are the text parts.
//
// Returns *TemplateNode which is the node.
func (n *TemplateNode) SetRichText(parts []TextPart) *TemplateNode {
	extras := n.copyExtras()
	extras.richText = parts
	n.storeExtras(extras)
	return n
}

// Diagnostics returns the parsing warnings and errors recorded on the node.
//
// Returns []*Diagnostic which is nil when the node has none.
func (n *TemplateNode) Diagnostics() []*Diagnostic {
	if n.extras == nil {
		return nil
	}
	return n.extras.diagnostics
}

// SetDiagnostics replaces the node's diagnostics.
//
// Takes diagnostics ([]*Diagnostic) which are the diagnostics.
//
// Returns *TemplateNode which is the node.
func (n *TemplateNode) SetDiagnostics(diagnostics []*Diagnostic) *TemplateNode {
	extras := n.copyExtras()
	extras.diagnostics = diagnostics
	n.storeExtras(extras)
	return n
}

// DynamicAttributes returns the attributes written with the :attr="expr" shorthand, each
// a name and an expression checked at render time.
//
// Returns []DynamicAttribute which is nil when the node has none.
func (n *TemplateNode) DynamicAttributes() []DynamicAttribute {
	if n.extras == nil {
		return nil
	}
	return n.extras.dynamicAttributes
}

// SetDynamicAttributes replaces the node's dynamic attributes.
//
// Takes attributes ([]DynamicAttribute) which are the dynamic attributes.
//
// Returns *TemplateNode which is the node.
func (n *TemplateNode) SetDynamicAttributes(attributes []DynamicAttribute) *TemplateNode {
	extras := n.copyExtras()
	extras.dynamicAttributes = attributes
	n.storeExtras(extras)
	return n
}

// Directives returns the node's unslotted directives.
//
// Returns []Directive which is nil when the node has none.
func (n *TemplateNode) Directives() []Directive {
	if n.extras == nil {
		return nil
	}
	return n.extras.directives
}

// SetDirectives replaces the node's unslotted directives.
//
// Takes directives ([]Directive) which are the directives.
//
// Returns *TemplateNode which is the node.
func (n *TemplateNode) SetDirectives(directives []Directive) *TemplateNode {
	extras := n.copyExtras()
	extras.directives = directives
	n.storeExtras(extras)
	return n
}

// copyExtras returns a copy of the node's extras for a setter to change.
//
// Returns templateNodeExtras which is the copy, empty when the node has none.
func (n *TemplateNode) copyExtras() templateNodeExtras {
	if n.extras == nil {
		return templateNodeExtras{}
	}
	return *n.extras
}

// storeExtras replaces the optional fields and drops their storage when all are nil.
//
// Takes extras (templateNodeExtras) which are the changed extras.
func (n *TemplateNode) storeExtras(extras templateNodeExtras) {
	if extras.isEmpty() {
		n.extras = nil
		return
	}
	n.extras = new(extras)
}

// buildingExtras returns mutable optional fields, creating them when needed.
//
// Use only while building an unshared node.
//
// Returns *templateNodeExtras which is the node's own extras.
func (n *TemplateNode) buildingExtras() *templateNodeExtras {
	if n.extras == nil {
		n.extras = &templateNodeExtras{}
	}
	return n.extras
}

// dropEmptyExtras drops the node's extras when every field is nil, after changes made
// through buildingExtras.
func (n *TemplateNode) dropEmptyExtras() {
	if n.extras != nil && n.extras.isEmpty() {
		n.extras = nil
	}
}

// isEmpty reports whether every field of the extras is nil.
//
// Returns bool which is true when the extras hold nothing.
func (e *templateNodeExtras) isEmpty() bool {
	return e.customEvents == nil && e.onEvents == nil && e.binds == nil &&
		e.timelineDirectives == nil && e.richText == nil && e.diagnostics == nil &&
		e.dynamicAttributes == nil && e.directives == nil
}

// newNodeWithExtras allocates a node and its optional fields together.
//
// Returns *TemplateNode which is the zero node with empty extras attached.
func newNodeWithExtras() *TemplateNode {
	pair := &templateNodeWithExtras{}
	pair.node.extras = &pair.extras
	return &pair.node
}

// placeBuiltNode stores a parsed element and its attributes, preserving directive source
// order.
//
// Takes built (*TemplateNode) which is the element without directives, dynamic attributes
// or extras.
// Takes directives ([]Directive) which are the element's directives in source order. They
// are copied.
// Takes dynamicAttributes ([]DynamicAttribute) which are the element's dynamic
// attributes. They are copied.
//
// Returns *TemplateNode which is the placed node.
func placeBuiltNode(built *TemplateNode, directives []Directive, dynamicAttributes []DynamicAttribute) *TemplateNode {
	var node *TemplateNode
	if len(dynamicAttributes) > 0 || slices.ContainsFunc(directives, func(d Directive) bool { return !isSlotDirective(d.Type) }) {
		node = newNodeWithExtras()
		built.extras = node.extras
		built.extras.dynamicAttributes = slices.Clone(dynamicAttributes)
	} else {
		node = new(TemplateNode)
	}
	*node = *built
	node.directives = pendingDirectiveSlots(directives)
	return node
}

// pendingDirectiveSlots copies directives into fresh slots in source order.
//
// Takes directives ([]Directive) which are the directives to copy.
//
// Returns []directiveSlot which is nil when there are no directives.
func pendingDirectiveSlots(directives []Directive) []directiveSlot {
	switch len(directives) {
	case 0:
		return nil
	case 1:
		return newSingleDirectiveSlot(directives[0].Type, directives[0])
	}
	stored := slices.Clone(directives)
	slots := make([]directiveSlot, len(stored))
	for index := range stored {
		slots[index] = directiveSlot{directive: &stored[index], kind: stored[index].Type}
	}
	return slots
}

// newSingleDirectiveSlot stores one directive and its slot in a single allocation.
//
// Takes kind (DirectiveType) which is the slot's type.
// Takes directive (Directive) which is stored.
//
// Returns []directiveSlot which holds the one slot.
func newSingleDirectiveSlot(kind DirectiveType, directive Directive) []directiveSlot {
	storage := &singleDirectiveStorage{}
	storage.directive = directive
	storage.slots[0] = directiveSlot{directive: &storage.directive, kind: kind}
	return storage.slots[:]
}

// putDirectiveSlot inserts or replaces a directive in place. The caller must own the slot
// array.
//
// Takes kind (DirectiveType) which is the slot to set.
// Takes directive (*Directive) which is stored.
func (n *TemplateNode) putDirectiveSlot(kind DirectiveType, directive *Directive) {
	for index := range n.directives {
		if n.directives[index].kind == kind {
			n.directives[index].directive = directive
			return
		}
	}
	n.directives = append(n.directives, directiveSlot{directive: directive, kind: kind})
}

// countSlotDirectives counts the directives whose type has a slot.
//
// Takes directives ([]Directive) which are the directives to count.
//
// Returns int which is the number with a slot.
func countSlotDirectives(directives []Directive) int {
	count := 0
	for index := range directives {
		if isSlotDirective(directives[index].Type) {
			count++
		}
	}
	return count
}

// isSlotDirective reports whether a directive type is stored in a node's directive slots.
//
// Takes kind (DirectiveType) which is the type to check.
//
// Returns bool which is true for the single-instance types with a slot.
func isSlotDirective(kind DirectiveType) bool {
	return int(kind) >= 0 && int(kind) < len(slotDirectives) && slotDirectives[kind]
}

// withoutDirectiveSlot removes the indexed slot.
//
// Removing the first or last slot shares the backing array with no spare capacity.
//
// Takes slots ([]directiveSlot) which are the node's slots.
// Takes index (int) which is the position of the slot to remove.
//
// Returns []directiveSlot which is nil when no slot remains.
func withoutDirectiveSlot(slots []directiveSlot, index int) []directiveSlot {
	switch {
	case len(slots) == 1:
		return nil
	case index == 0:
		return slots[1:len(slots):len(slots)]
	case index == len(slots)-1:
		return slots[:index:index]
	}
	return slices.Concat(slots[:index], slots[index+1:])
}
