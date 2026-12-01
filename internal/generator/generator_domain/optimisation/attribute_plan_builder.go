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
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// PlanContext holds the facts of one component's emission that its attribute plans read.
type PlanContext struct {
	// ClientScripts holds the annotator's client script facts, which decide whether an event
	// handler without a modifier becomes an attribute.
	ClientScripts annotator_dto.ClientScriptFacts

	// MainComponent supplies the emitted component's CSS scope when known.
	MainComponent *annotator_dto.VirtualComponent

	// Components maps the hashed names of the build's components to the components, for the
	// partials the template invokes.
	Components map[string]*annotator_dto.VirtualComponent

	// PartialsWithQueryProps contains the hashed names of invoked public partials with
	// query-bound primitive props.
	PartialsWithQueryProps map[string]bool

	// ComponentHash is the hashed name written to data-pk-partial beside a p-ref, or empty
	// to omit the attribute.
	ComponentHash string

	// RendersWithoutWriters preserves static class and style attributes for renderers that
	// skip writers.
	RendersWithoutWriters bool
}

// Planner determines attribute order, slice capacity and CSS scope for each node of a
// component.
type Planner struct {
	// mainComponentScope is the hashed name of the component being emitted.
	mainComponentScope string

	// facts holds the emission's component facts.
	facts PlanContext
}

// NewPlanner creates the planner for one emission.
//
// Takes facts (PlanContext) which holds the emission's component facts.
//
// Returns *Planner which is ready to plan nodes.
func NewPlanner(facts PlanContext) *Planner {
	mainComponentScope := ""
	if facts.MainComponent != nil {
		mainComponentScope = facts.MainComponent.HashedName
	}
	return &Planner{facts: facts, mainComponentScope: mainComponentScope}
}

// PlanMaterialised keeps the node's existing static attributes in order and appends the
// planned render-time slots.
//
// Takes node (*ast_domain.TemplateNode) which is a node of the stage's template.
// Takes contextScopeID (string) which is the scope chain its parent hands its children.
//
// Returns AttributePlan which holds the node's effective scope and, for elements and
// fragments, its attribute slots.
func (planner *Planner) PlanMaterialised(node *ast_domain.TemplateNode, contextScopeID string) AttributePlan {
	plan := newAttributePlan(planner.EffectiveScopeID(node, contextScopeID), nil)
	if !isPlannedNode(node) {
		return plan
	}
	for i := range node.Attributes {
		slot := staticSlot(node.Attributes[i].Name, node.Attributes[i].Value)
		slot.Source = attributeSourceMaterialised
		plan.Slots = append(plan.Slots, slot)
	}
	planner.planRenderTime(node, &plan)
	return plan
}

// collectRow runs one source row and stamps its slots with the row's source.
//
// Takes planner (*Planner) which holds the component facts.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slots.
// Takes row (attributePlanSource) which is the row to run.
func collectRow(planner *Planner, node *ast_domain.TemplateNode, plan *AttributePlan, row attributePlanSource) {
	first := len(plan.Slots)
	row.collect(planner, node, plan)
	for i := first; i < len(plan.Slots); i++ {
		plan.Slots[i].Source = row.source
	}
}

// isPlannedNode reports whether the node is an element or fragment.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
//
// Returns bool which is true for an element or a fragment.
func isPlannedNode(node *ast_domain.TemplateNode) bool {
	return node.NodeType == ast_domain.NodeElement || node.NodeType == ast_domain.NodeFragment
}

// newAttributePlan builds an empty plan for a scope.
//
// Takes scopeID (string) which is the node's effective scope chain.
// Takes slots ([]AttributeSlot) which is the empty slot buffer, possibly nil.
//
// Returns AttributePlan which has no slots.
func newAttributePlan(scopeID string, slots []AttributeSlot) AttributePlan {
	return AttributePlan{ScopeID: scopeID, Slots: slots, StaticCount: 0, RuntimeCount: 0, WriterCount: 0}
}

// EffectiveScopeID returns the scope chain a node carries, derived once from the scope
// its parent hands its children.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
// Takes contextScopeID (string) which is the parent's child scope.
//
// Returns string which is the node's scope chain.
func (planner *Planner) EffectiveScopeID(node *ast_domain.TemplateNode, contextScopeID string) string {
	return getEffectivePartialScopeID(node, contextScopeID, planner.mainComponentScope)
}

// ChildContextScopeID finds the CSS scope inherited by the children. Partial invocations
// prepend the invoked partial's scope so parent CSS can style its elements.
//
// Takes node (*ast_domain.TemplateNode) which is the parent node.
// Takes scopeID (string) which is the parent's effective scope.
//
// Returns string which is the scope its children are planned with.
func (planner *Planner) ChildContextScopeID(node *ast_domain.TemplateNode, scopeID string) string {
	if node.GoAnnotations == nil || node.GoAnnotations.PartialInfo == nil {
		return scopeID
	}
	component := planner.component(node.GoAnnotations.PartialInfo.PartialPackageName)
	if component == nil {
		return scopeID
	}
	childScope := component.HashedName
	if scopeID != "" && scopeID != childScope && !containsScope(scopeID, childScope) {
		return childScope + scopeSeparator + scopeID
	}
	return childScope
}

// plan builds a node's attribute plan with static slots before render-time slots.
//
// Takes node (*ast_domain.TemplateNode) which is the node to plan, as the annotator left
// it.
// Takes contextScopeID (string) which is the scope chain its parent hands its children.
//
// Returns AttributePlan which holds the node's effective scope and, for elements and
// fragments, its attribute slots.
func (planner *Planner) plan(node *ast_domain.TemplateNode, contextScopeID string) AttributePlan {
	plan := newAttributePlan("", nil)
	planner.planStatic(node, contextScopeID, &plan)
	planner.planRenderTime(node, &plan)
	return plan
}

// planStatic builds the static half of a node's attribute plan into a caller's plan,
// reusing its slot buffer.
//
// Takes node (*ast_domain.TemplateNode) which is the node to plan.
// Takes contextScopeID (string) which is the scope chain its parent hands its children.
// Takes plan (*AttributePlan) which is reset to the node's scope and receives its static
// slots.
func (planner *Planner) planStatic(node *ast_domain.TemplateNode, contextScopeID string, plan *AttributePlan) {
	*plan = newAttributePlan(planner.EffectiveScopeID(node, contextScopeID), plan.Slots[:0])
	if !isPlannedNode(node) {
		return
	}
	for _, row := range staticAttributeSources {
		collectRow(planner, node, plan, row)
	}
	plan.count()
}

// planRenderTime appends the render-time half of a node's attribute plan.
//
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes plan (*AttributePlan) which receives the slots.
func (planner *Planner) planRenderTime(node *ast_domain.TemplateNode, plan *AttributePlan) {
	if !isPlannedNode(node) {
		return
	}
	for _, row := range renderTimeAttributeSources {
		collectRow(planner, node, plan, row)
	}
	plan.count()
}

// component returns the module component with the given hashed name.
//
// Takes hashedName (string) which is the component's hashed name.
//
// Returns *annotator_dto.VirtualComponent which is the component, or nil when the module
// has none by that name.
func (planner *Planner) component(hashedName string) *annotator_dto.VirtualComponent {
	return planner.facts.Components[hashedName]
}

// eventHasAttribute selects action and helper handlers for client attributes. It also
// selects unmodified handlers whose component has a client script.
//
// Takes directive (*ast_domain.Directive) which is the event directive.
// Takes node (*ast_domain.TemplateNode) which carries the directive.
//
// Returns bool which is true when the directive becomes an attribute.
func (planner *Planner) eventHasAttribute(directive *ast_domain.Directive, node *ast_domain.TemplateNode) bool {
	switch directive.Modifier {
	case actionModifierName, helperModifierName:
		return true
	case "":
		return directiveHasClientScript(planner.facts.ClientScripts, directive, node)
	default:
		return false
	}
}

// eventIsStaticAttribute reports whether the client attribute for an event can be encoded
// at build time.
//
// Takes directive (*ast_domain.Directive) which is the event directive.
// Takes node (*ast_domain.TemplateNode) which carries the directive.
//
// Returns bool which is true when materialisation writes the directive's attribute.
func (planner *Planner) eventIsStaticAttribute(directive *ast_domain.Directive, node *ast_domain.TemplateNode) bool {
	return planner.eventHasAttribute(directive, node) && hasStaticEventPayload(directive)
}

// isBooleanBinding reports whether a binding resolves to bool, so that its attribute is
// present only when true.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which is the binding's own
// annotation, possibly nil.
// Takes expression (ast_domain.Expression) which is the bound expression, whose
// annotation is read when the binding has none.
//
// Returns bool which is true when the resolved type is bool.
func isBooleanBinding(annotation *ast_domain.GoGeneratorAnnotation, expression ast_domain.Expression) bool {
	if annotation == nil {
		annotation = AnnotationFromExpression(expression)
	}
	return annotation != nil && annotation.ResolvedType != nil && IsBoolType(annotation.ResolvedType.TypeExpression)
}
