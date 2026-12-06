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
	"maps"
	"slices"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// partialNameAttributeName is the attribute naming an invoked partial.
	partialNameAttributeName = "partial_name"

	// partialSourceAttributeName is the attribute holding a public partial's source path.
	partialSourceAttributeName = "partial_src"

	// partialPropsAttributeName is the attribute holding a public partial's query-bound
	// props.
	partialPropsAttributeName = "partial_props"

	// refScopeAttributeName is the attribute naming the component that owns a p-ref.
	refScopeAttributeName = "data-pk-partial"

	// srcsetAttributeName is the srcset attribute of a responsive image.
	srcsetAttributeName = "srcset"

	// onEventAttributePrefix prefixes the attribute of a p-on event handler.
	onEventAttributePrefix = "p-on:"

	// customEventAttributePrefix prefixes the attribute of a p-event handler.
	customEventAttributePrefix = "p-event:"

	// pikoElementTagName is the tag of an element whose tag is chosen at render time.
	pikoElementTagName = "piko:element"

	// pikoElementIsAttributeName is the piko:element attribute naming the rendered tag. It
	// sets the tag name and is not emitted as an attribute.
	pikoElementIsAttributeName = "is"
)

// attributePlanSource collects attribute slots from one source.
type attributePlanSource struct {
	// collect appends the source's slots for a node to the plan. It sets each slot's kind,
	// name and payload, and the builder stamps the source.
	collect func(planner *Planner, node *ast_domain.TemplateNode, plan *AttributePlan)

	// source names the row.
	source AttributeSource
}

var (
	// staticAttributeSources orders the attributes materialised at build time, before
	// render-time slots.
	staticAttributeSources = [...]attributePlanSource{
		{source: attributeSourcePartialInfo, collect: collectPartialInfoSlots},
		{source: attributeSourcePartialScope, collect: collectPartialScopeSlot},
		{source: AttributeSourceKey, collect: collectStaticKeySlot},
		{source: attributeSourceRef, collect: collectRefSlots},
		{source: attributeSourceAuthor, collect: collectAuthorSlots},
		{source: attributeSourceSrcset, collect: collectSrcsetSlots},
		{source: AttributeSourceEvent, collect: collectStaticEventSlots},
	}

	// renderTimeAttributeSources orders the slots added to Attributes or AttributeWriters at
	// render time.
	renderTimeAttributeSources = [...]attributePlanSource{
		{source: AttributeSourceKey, collect: collectKeyWriterSlot},
		{source: AttributeSourceBinding, collect: collectBindingSlots},
		{source: AttributeSourceClass, collect: collectClassSlot},
		{source: AttributeSourceStyle, collect: collectStyleSlot},
		{source: AttributeSourceEvent, collect: collectEventWriterSlots},
		{source: AttributeSourcePartialProps, collect: collectPartialPropsSlot},
	}
)

// collectPartialInfoSlots adds metadata to a known partial invocation without its own
// partial attribute. Only public partials receive partial_src.
//
// Takes planner (*Planner) which resolves the invoked component.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slots.
func collectPartialInfoSlots(planner *Planner, node *ast_domain.TemplateNode, plan *AttributePlan) {
	if node.GoAnnotations == nil || node.GoAnnotations.PartialInfo == nil || nodeHasPartialAttribute(node) {
		return
	}
	component := planner.component(node.GoAnnotations.PartialInfo.PartialPackageName)
	if component == nil {
		return
	}
	plan.Slots = append(plan.Slots,
		staticSlot(partialAttrName, ast_domain.EscapeStaticHTML(component.HashedName)),
		staticSlot(partialNameAttributeName, ast_domain.EscapeStaticHTML(component.PartialName)),
	)
	if component.IsPublic {
		plan.Slots = append(plan.Slots, staticSlot(partialSourceAttributeName, ast_domain.EscapeStaticHTML(component.PartialSrc)))
	}
}

// collectPartialScopeSlot adds a scope attribute when the element has a scope but no
// partial metadata or author-supplied partial attribute.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slot.
func collectPartialScopeSlot(_ *Planner, node *ast_domain.TemplateNode, plan *AttributePlan) {
	if plan.ScopeID == "" || node.NodeType != ast_domain.NodeElement || nodeHasPartialAttribute(node) {
		return
	}
	if slices.ContainsFunc(plan.Slots, func(slot AttributeSlot) bool { return slot.Source == attributeSourcePartialInfo }) {
		return
	}
	plan.Slots = append(plan.Slots, staticSlot(partialAttrName, ast_domain.EscapeStaticHTML(plan.ScopeID)))
}

// collectStaticKeySlot adds a static p-key for a string literal key.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slot.
func collectStaticKeySlot(_ *Planner, node *ast_domain.TemplateNode, plan *AttributePlan) {
	if literal, ok := getEffectiveKeyExpression(node).(*ast_domain.StringLiteral); ok {
		plan.Slots = append(plan.Slots, staticSlot(AttributeNameKey, ast_domain.EscapeStaticHTML(literal.Value)))
	}
}

// collectKeyWriterSlot adds a p-key writer for a nonliteral key.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slot.
func collectKeyWriterSlot(_ *Planner, node *ast_domain.TemplateNode, plan *AttributePlan) {
	effectiveKey := getEffectiveKeyExpression(node)
	if effectiveKey == nil {
		return
	}
	if _, ok := effectiveKey.(*ast_domain.StringLiteral); ok {
		return
	}
	slot := newAttributeSlot(AttributeSlotWriter, AttributeNameKey)
	slot.Key = effectiveKey
	plan.Slots = append(plan.Slots, slot)
}

// collectRefSlots adds p-ref and, when the component hash is known, data-pk-partial.
//
// Takes planner (*Planner) which provides the component hash.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slots.
func collectRefSlots(planner *Planner, node *ast_domain.TemplateNode, plan *AttributePlan) {
	if !hasRefAttribute(node) {
		return
	}
	plan.Slots = append(plan.Slots, staticSlot(prefAttributeName, ast_domain.EscapeStaticHTML(node.GetDirective(ast_domain.DirectiveRef).RawExpression)))
	if componentHash := planner.facts.ComponentHash; componentHash != "" {
		plan.Slots = append(plan.Slots, staticSlot(refScopeAttributeName, ast_domain.EscapeStaticHTML(componentHash)))
	}
}

// collectAuthorSlots appends static template attributes in source order, skipping class
// or style when a render-time writer supplies them.
//
// Takes planner (*Planner) which says whether writers are rendered.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slots.
func collectAuthorSlots(planner *Planner, node *ast_domain.TemplateNode, plan *AttributePlan) {
	classIsWritten := !planner.facts.RendersWithoutWriters && hasClassWriter(node)
	styleIsWritten := !planner.facts.RendersWithoutWriters && HasStyleWriter(node)
	for i := range node.Attributes {
		attribute := &node.Attributes[i]
		if classIsWritten && strings.EqualFold(attribute.Name, AttributeNameClass) {
			continue
		}
		if styleIsWritten && strings.EqualFold(attribute.Name, AttributeNameStyle) {
			continue
		}
		plan.Slots = append(plan.Slots, staticSlot(attribute.Name, ast_domain.EscapeStaticHTML(attribute.Value)))
	}
}

// collectBindingSlots orders p-bind directives by name, then appends other dynamic
// attributes except class and style in source order. Boolean attributes are present only
// when true.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slots.
func collectBindingSlots(_ *Planner, node *ast_domain.TemplateNode, plan *AttributePlan) {
	if binds := node.Binds(); len(binds) > 0 {
		for _, name := range slices.Sorted(maps.Keys(binds)) {
			plan.Slots = append(plan.Slots, bindingSlot(&ast_domain.DynamicAttribute{
				Name:           name,
				Expression:     binds[name].Expression,
				GoAnnotations:  binds[name].GoAnnotations,
				RawExpression:  "",
				Location:       ast_domain.Location{},
				NameLocation:   ast_domain.Location{},
				AttributeRange: ast_domain.Range{},
			}))
		}
	}
	for i := range node.DynamicAttributes() {
		dynamicAttribute := &node.DynamicAttributes()[i]
		if strings.EqualFold(dynamicAttribute.Name, AttributeNameClass) || strings.EqualFold(dynamicAttribute.Name, AttributeNameStyle) {
			continue
		}
		if node.TagName == pikoElementTagName && strings.EqualFold(dynamicAttribute.Name, pikoElementIsAttributeName) {
			continue
		}
		plan.Slots = append(plan.Slots, bindingSlot(dynamicAttribute))
	}
}

// collectClassSlot adds a writer that merges a dynamic class expression with the static
// class.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slot.
func collectClassSlot(_ *Planner, node *ast_domain.TemplateNode, plan *AttributePlan) {
	if hasClassWriter(node) {
		plan.Slots = append(plan.Slots, newAttributeSlot(AttributeSlotWriter, AttributeNameClass))
	}
}

// collectStyleSlot adds a writer that merges static style with a dynamic style expression
// or p-show.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slot.
func collectStyleSlot(_ *Planner, node *ast_domain.TemplateNode, plan *AttributePlan) {
	if HasStyleWriter(node) {
		plan.Slots = append(plan.Slots, newAttributeSlot(AttributeSlotWriter, AttributeNameStyle))
	}
}

// collectSrcsetSlots adds a static srcset from a responsive piko:img's variants. An
// explicit sizes attribute stays in source order with the author's other attributes.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slot.
func collectSrcsetSlots(_ *Planner, node *ast_domain.TemplateNode, plan *AttributePlan) {
	if node.TagName != ast_domain.TagPikoImg || node.GoAnnotations == nil || len(node.GoAnnotations.Srcset) == 0 {
		return
	}
	useWidthDescriptors := shouldUseWidthDescriptors(node.GoAnnotations.Srcset)
	plan.Slots = append(plan.Slots, staticSlot(srcsetAttributeName, ast_domain.EscapeStaticHTML(buildSrcsetValue(node.GoAnnotations.Srcset, useWidthDescriptors))))
}

// collectStaticEventSlots adds client event attributes whose handlers and arguments are
// static.
//
// Takes planner (*Planner) which reads the client script facts.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slots.
func collectStaticEventSlots(planner *Planner, node *ast_domain.TemplateNode, plan *AttributePlan) {
	forEachEventAttribute(planner, node, func(name string, directive *ast_domain.Directive) {
		if !directive.IsStaticEvent {
			return
		}
		if payload := encodeStaticEventPayload(directive); payload != "" {
			plan.Slots = append(plan.Slots, staticSlot(name, payload))
		}
	})
}

// collectEventWriterSlots adds a writer for each client event whose payload requires
// evaluation at render time.
//
// Takes planner (*Planner) which reads the client script facts.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slots.
func collectEventWriterSlots(planner *Planner, node *ast_domain.TemplateNode, plan *AttributePlan) {
	forEachEventAttribute(planner, node, func(name string, directive *ast_domain.Directive) {
		if hasStaticEventPayload(directive) {
			return
		}
		slot := newAttributeSlot(AttributeSlotWriter, name)
		slot.Event = directive
		plan.Slots = append(plan.Slots, slot)
	})
}

// forEachEventAttribute visits client event attributes in name order, with p-on handlers
// before p-event handlers.
//
// Takes planner (*Planner) which reads the client script facts.
// Takes node (*ast_domain.TemplateNode) which carries the handlers.
// Takes visit (func(name string, directive *ast_domain.Directive)) which receives each
// handler.
func forEachEventAttribute(planner *Planner, node *ast_domain.TemplateNode, visit func(name string, directive *ast_domain.Directive)) {
	for _, group := range [...]struct {
		events map[string][]ast_domain.Directive
		prefix string
	}{
		{events: node.OnEvents(), prefix: onEventAttributePrefix},
		{events: node.CustomEvents(), prefix: customEventAttributePrefix},
	} {
		if len(group.events) == 0 {
			continue
		}
		for _, eventName := range slices.Sorted(maps.Keys(group.events)) {
			for i := range group.events[eventName] {
				directive := &group.events[eventName][i]
				if planner.eventHasAttribute(directive, node) {
					visit(buildEventAttributeName(group.prefix, eventName, directive.EventModifiers), directive)
				}
			}
		}
	}
}

// collectPartialPropsSlot adds a render-time partial_props query for a public partial
// with query-bound primitive props.
//
// Takes planner (*Planner) which resolves the invoked component.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slot.
func collectPartialPropsSlot(planner *Planner, node *ast_domain.TemplateNode, plan *AttributePlan) {
	if node.GoAnnotations == nil || node.GoAnnotations.PartialInfo == nil {
		return
	}
	partialInfo := node.GoAnnotations.PartialInfo
	component := planner.component(partialInfo.PartialPackageName)
	if component == nil || !component.IsPublic || !planner.facts.PartialsWithQueryProps[partialInfo.PartialPackageName] {
		return
	}
	slot := newAttributeSlot(AttributeSlotRuntime, partialPropsAttributeName)
	slot.Partial = component
	slot.InvocationKey = partialInfo.InvocationKey
	plan.Slots = append(plan.Slots, slot)
}

// staticSlot builds a static slot.
//
// Takes name (string) which is the attribute name.
// Takes value (string) which is the already escaped attribute value.
//
// Returns AttributeSlot which is the static slot.
func staticSlot(name, value string) AttributeSlot {
	slot := newAttributeSlot(AttributeSlotStatic, name)
	slot.Value = value
	return slot
}

// newAttributeSlot builds a slot of the given kind and name with no payload. The builder
// stamps its source.
//
// Takes kind (AttributeSlotKind) which says where the slot is stored.
// Takes name (string) which is the attribute name.
//
// Returns AttributeSlot which is the empty slot.
func newAttributeSlot(kind AttributeSlotKind, name string) AttributeSlot {
	return AttributeSlot{
		Key:           nil,
		Binding:       nil,
		Event:         nil,
		Partial:       nil,
		Name:          name,
		Value:         "",
		InvocationKey: "",
		Source:        attributeSourcePartialInfo,
		Kind:          kind,
	}
}

// bindingSlot creates a runtime attribute for a boolean binding and a writer for other
// bindings.
//
// Takes dynamicAttribute (*ast_domain.DynamicAttribute) which is the binding.
//
// Returns AttributeSlot which is the binding slot.
func bindingSlot(dynamicAttribute *ast_domain.DynamicAttribute) AttributeSlot {
	kind := AttributeSlotWriter
	if isBooleanBinding(dynamicAttribute.GoAnnotations, dynamicAttribute.Expression) {
		kind = AttributeSlotRuntime
	}
	slot := newAttributeSlot(kind, dynamicAttribute.Name)
	slot.Binding = dynamicAttribute
	return slot
}

// hasRefAttribute reports whether a node's p-ref becomes a static attribute.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true when the node has a p-ref with a name.
func hasRefAttribute(node *ast_domain.TemplateNode) bool {
	ref := node.GetDirective(ast_domain.DirectiveRef)
	return ref != nil && ref.RawExpression != ""
}

// hasClassWriter reports whether a node's class attribute is built by a writer.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true when a dynamic class expression exists.
func hasClassWriter(node *ast_domain.TemplateNode) bool {
	return DynamicClassExpression(node) != nil
}

// HasStyleWriter reports whether a node's style attribute is built by a writer.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true when a dynamic style expression or p-show exists.
func HasStyleWriter(node *ast_domain.TemplateNode) bool {
	return DynamicStyleExpression(node) != nil || node.GetDirective(ast_domain.DirectiveShow) != nil
}
