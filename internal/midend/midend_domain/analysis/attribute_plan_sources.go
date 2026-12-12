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

package analysis

import (
	"maps"
	"slices"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// partialPropsAttributeName is the attribute holding a public partial's query-bound
	// props.
	partialPropsAttributeName = "partial_props"

	// srcsetAttributeName is the srcset attribute of a responsive piko:img.
	srcsetAttributeName = "srcset"

	// onEventAttributePrefix prefixes p-on event handler attributes.
	onEventAttributePrefix = "p-on:"

	// customEventAttributePrefix prefixes p-event handler attributes.
	customEventAttributePrefix = "p-event:"
)

// attributePlanSource collects attribute slots from one source category.
type attributePlanSource struct {
	// collect appends attribute slots from this source.
	//
	// Takes planner (*Planner) which provides the planner state.
	// Takes node (*ast_domain.TemplateNode) which supplies the attributes.
	// Takes plan (*midend_dto.AttributePlan) which receives the slots.
	collect func(planner *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan)

	// source stamps the origin on every slot collected by this row.
	source midend_dto.AttributeSource
}

var (
	// staticAttributeSources orders static attributes materialised at build time before
	// render-time slots.
	staticAttributeSources = [...]attributePlanSource{
		{source: midend_dto.AttributeSourcePartialInfo, collect: collectPartialInfoSlots},
		{source: midend_dto.AttributeSourcePartialScope, collect: collectPartialScopeSlot},
		{source: midend_dto.AttributeSourceKey, collect: collectStaticKeySlot},
		{source: midend_dto.AttributeSourceRef, collect: collectRefSlots},
		{source: midend_dto.AttributeSourceAuthor, collect: collectAuthorSlots},
		{source: midend_dto.AttributeSourceSrcset, collect: collectSrcsetSlots},
		{source: midend_dto.AttributeSourceEvent, collect: collectStaticEventSlots},
	}

	// renderTimeAttributeSources orders runtime and writer attribute slots.
	renderTimeAttributeSources = [...]attributePlanSource{
		{source: midend_dto.AttributeSourceKey, collect: collectKeyWriterSlot},
		{source: midend_dto.AttributeSourceBinding, collect: collectBindingSlots},
		{source: midend_dto.AttributeSourceClass, collect: collectClassSlot},
		{source: midend_dto.AttributeSourceStyle, collect: collectStyleSlot},
		{source: midend_dto.AttributeSourceEvent, collect: collectEventWriterSlots},
		{source: midend_dto.AttributeSourcePartialProps, collect: collectPartialPropsSlot},
	}
)

// collectPartialInfoSlots adds metadata to a known partial invocation lacking an existing
// partial attribute.
//
// Takes planner (*Planner) which resolves the invoked component.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*midend_dto.AttributePlan) which receives the slots.
func collectPartialInfoSlots(planner *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
	if node.GoAnnotations == nil || node.GoAnnotations.PartialInfo == nil || nodeHasPartialAttribute(node) {
		return
	}
	component := planner.component(node.GoAnnotations.PartialInfo.PartialPackageName)
	if component == nil {
		return
	}
	plan.Slots = append(plan.Slots,
		staticSlot(PartialAttributeName, ast_domain.EscapeStaticHTML(component.HashedName)),
		staticSlot(PartialNameAttributeName, ast_domain.EscapeStaticHTML(component.PartialName)),
	)
	if component.IsPublic {
		plan.Slots = append(plan.Slots, staticSlot(PartialSourceAttributeName, ast_domain.EscapeStaticHTML(component.PartialSrc)))
	}
}

// collectPartialScopeSlot adds a scope partial attribute when the element has an
// effective scope and no partial metadata or author partial attribute.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*midend_dto.AttributePlan) which receives the slot.
func collectPartialScopeSlot(_ *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
	if plan.ScopeID == "" || node.NodeType != ast_domain.NodeElement || nodeHasPartialAttribute(node) {
		return
	}
	if slices.ContainsFunc(plan.Slots, func(slot midend_dto.AttributeSlot) bool {
		return slot.Source == midend_dto.AttributeSourcePartialInfo
	}) {
		return
	}
	plan.Slots = append(plan.Slots, staticSlot(PartialAttributeName, ast_domain.EscapeStaticHTML(plan.ScopeID)))
}

// collectStaticKeySlot adds a static p-key for a string literal key.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*midend_dto.AttributePlan) which receives the slot.
func collectStaticKeySlot(_ *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
	if literal, ok := EffectiveKeyExpression(node).(*ast_domain.StringLiteral); ok {
		plan.Slots = append(plan.Slots, staticSlot(AttributeNameKey, ast_domain.EscapeStaticHTML(literal.Value)))
	}
}

// collectKeyWriterSlot adds a p-key writer slot for a dynamic key expression.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*midend_dto.AttributePlan) which receives the slot.
func collectKeyWriterSlot(_ *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
	effectiveKey := EffectiveKeyExpression(node)
	if effectiveKey == nil {
		return
	}
	if _, ok := effectiveKey.(*ast_domain.StringLiteral); ok {
		return
	}
	slot := midend_dto.NewAttributeSlot(midend_dto.AttributeSlotWriter, AttributeNameKey)
	slot.Key = effectiveKey
	plan.Slots = append(plan.Slots, slot)
}

// collectRefSlots adds the p-ref attribute.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*midend_dto.AttributePlan) which receives the slot.
func collectRefSlots(_ *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
	if !HasRefAttribute(node) {
		return
	}
	plan.Slots = append(plan.Slots, staticSlot(RefAttributeName, ast_domain.EscapeStaticHTML(node.GetDirective(ast_domain.DirectiveRef).RawExpression)))
}

// collectAuthorSlots appends author static attributes in source order, skipping class or
// style when a compiled render-time writer owns them.
//
// Takes planner (*Planner) which supplies the planning mode.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*midend_dto.AttributePlan) which receives the slots.
func collectAuthorSlots(planner *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
	previewMode := planner.facts.Mode == PlanModePreview
	classIsWritten := !previewMode && HasClassWriter(node)
	styleIsWritten := !previewMode && HasStyleWriter(node)
	for index := range node.Attributes {
		attribute := &node.Attributes[index]
		if classIsWritten && strings.EqualFold(attribute.Name, AttributeNameClass) {
			continue
		}
		if styleIsWritten && strings.EqualFold(attribute.Name, AttributeNameStyle) {
			continue
		}
		plan.Slots = append(plan.Slots, staticSlot(attribute.Name, ast_domain.EscapeStaticHTML(attribute.Value)))
	}
}

// collectBindingSlots collects sorted p-bind directives followed by dynamic attributes in
// source order, omitting class, style and piko:element is.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*midend_dto.AttributePlan) which receives the slots.
func collectBindingSlots(_ *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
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
	dynamicAttrs := node.DynamicAttributes()
	for index := range dynamicAttrs {
		dynamicAttribute := &dynamicAttrs[index]
		if strings.EqualFold(dynamicAttribute.Name, AttributeNameClass) || strings.EqualFold(dynamicAttribute.Name, AttributeNameStyle) {
			continue
		}
		if node.TagName == PikoElementTagName && strings.EqualFold(dynamicAttribute.Name, pikoElementIsAttributeName) {
			continue
		}
		plan.Slots = append(plan.Slots, bindingSlot(dynamicAttribute))
	}
}

// collectClassSlot adds a writer slot for dynamic class expressions.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*midend_dto.AttributePlan) which receives the slot.
func collectClassSlot(_ *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
	if HasClassWriter(node) {
		plan.Slots = append(plan.Slots, midend_dto.NewAttributeSlot(midend_dto.AttributeSlotWriter, AttributeNameClass))
	}
}

// collectStyleSlot adds a writer slot for dynamic style or p-show directives.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*midend_dto.AttributePlan) which receives the slot.
func collectStyleSlot(_ *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
	if HasStyleWriter(node) {
		plan.Slots = append(plan.Slots, midend_dto.NewAttributeSlot(midend_dto.AttributeSlotWriter, AttributeNameStyle))
	}
}

// collectSrcsetSlots adds a static srcset slot for responsive piko:img nodes.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*midend_dto.AttributePlan) which receives the slot.
func collectSrcsetSlots(_ *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
	if node.TagName != ast_domain.TagPikoImg || node.GoAnnotations == nil || len(node.GoAnnotations.Srcset) == 0 {
		return
	}
	useWidthDescriptors := shouldUseWidthDescriptors(node.GoAnnotations.Srcset)
	srcsetValue := buildSrcsetValue(node.GoAnnotations.Srcset, useWidthDescriptors)
	plan.Slots = append(plan.Slots, staticSlot(srcsetAttributeName, ast_domain.EscapeStaticHTML(srcsetValue)))
}

// collectStaticEventSlots adds client event attributes whose payloads are known at build
// time.
//
// Takes planner (*Planner) which holds client script facts.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*midend_dto.AttributePlan) which receives the slots.
func collectStaticEventSlots(planner *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
	forEachEventAttribute(planner, node, func(name string, directive *ast_domain.Directive) {
		if !directive.IsStaticEvent {
			return
		}
		if payload := encodeStaticEventPayload(directive); payload != "" {
			plan.Slots = append(plan.Slots, staticSlot(name, payload))
		}
	})
}

// collectEventWriterSlots adds writer slots for dynamic client event handlers.
//
// Takes planner (*Planner) which holds client script facts.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*midend_dto.AttributePlan) which receives the slots.
func collectEventWriterSlots(planner *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
	forEachEventAttribute(planner, node, func(name string, directive *ast_domain.Directive) {
		if hasStaticEventPayload(directive) {
			return
		}
		slot := midend_dto.NewAttributeSlot(midend_dto.AttributeSlotWriter, name)
		slot.Event = directive
		plan.Slots = append(plan.Slots, slot)
	})
}

// forEachEventAttribute visits client event directives in deterministic name order with
// p-on handlers before p-event handlers.
//
// Takes planner (*Planner) which holds client script facts.
// Takes node (*ast_domain.TemplateNode) which carries the handlers.
// Takes visit (func(name string, directive *ast_domain.Directive)) which is called for
// each attribute-producing handler.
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
			handlers := group.events[eventName]
			for index := range handlers {
				directive := &handlers[index]
				if planner.EventHasAttribute(directive, node) {
					visit(BuildEventAttributeName(group.prefix, eventName, directive.EventModifiers), directive)
				}
			}
		}
	}
}

// collectPartialPropsSlot adds a runtime partial_props slot for public partials with
// query-bound primitive props.
//
// Takes planner (*Planner) which holds component metadata and query prop facts.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*midend_dto.AttributePlan) which receives the slot.
func collectPartialPropsSlot(planner *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
	if node.GoAnnotations == nil || node.GoAnnotations.PartialInfo == nil {
		return
	}
	partialInfo := node.GoAnnotations.PartialInfo
	component := planner.component(partialInfo.PartialPackageName)
	if component == nil || !component.IsPublic || !planner.facts.PartialsWithQueryProps[partialInfo.PartialPackageName] {
		return
	}
	slot := midend_dto.NewAttributeSlot(midend_dto.AttributeSlotRuntime, partialPropsAttributeName)
	slot.Partial = component
	slot.InvocationKey = partialInfo.InvocationKey
	plan.Slots = append(plan.Slots, slot)
}

// staticSlot builds a static attribute slot with an already escaped value.
//
// Takes name (string) which is the attribute name.
// Takes value (string) which is the escaped attribute value.
//
// Returns midend_dto.AttributeSlot which holds the static slot.
func staticSlot(name, value string) midend_dto.AttributeSlot {
	slot := midend_dto.NewAttributeSlot(midend_dto.AttributeSlotStatic, name)
	slot.Value = value
	return slot
}

// bindingSlot builds a runtime slot for boolean bindings and a writer slot for all other
// dynamic attribute bindings.
//
// Takes dynamicAttribute (*ast_domain.DynamicAttribute) which is the binding.
//
// Returns midend_dto.AttributeSlot which describes the binding.
func bindingSlot(dynamicAttribute *ast_domain.DynamicAttribute) midend_dto.AttributeSlot {
	kind := midend_dto.AttributeSlotWriter
	if isBooleanBinding(dynamicAttribute.GoAnnotations, dynamicAttribute.Expression) {
		kind = midend_dto.AttributeSlotRuntime
	}
	slot := midend_dto.NewAttributeSlot(kind, dynamicAttribute.Name)
	slot.Binding = dynamicAttribute
	return slot
}
