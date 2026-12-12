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
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

// PlanMode distinguishes normal compiled attribute planning from writer-free playground
// preview planning.
type PlanMode uint8

const (
	// PlanModeCompiled plans attributes for Go code emission, where dynamic class and style
	// expressions own merging static class and style values.
	PlanModeCompiled PlanMode = iota

	// PlanModePreview preserves static class and style attributes directly on the preview
	// tree because the playground renders without attribute writers.
	PlanModePreview
)

// PlanContext holds the immutable component facts read by the attribute planner.
type PlanContext struct {
	// MainComponent supplies the compiled component's CSS scope when known.
	MainComponent *annotator_dto.VirtualComponent

	// Components maps hashed component names to their metadata.
	Components map[string]*annotator_dto.VirtualComponent

	// PartialsWithQueryProps holds hashed names of invoked public partials with query-bound
	// primitive props.
	PartialsWithQueryProps map[string]bool

	// ClientScripts holds the annotator's client script facts.
	ClientScripts annotator_dto.ClientScriptFacts

	// Mode selects compiled or preview attribute planning semantics.
	Mode PlanMode
}

// Planner determines canonical attribute order, slot kinds and CSS scope for each node of
// a component.
type Planner struct {
	// mainComponentScope is the hashed name of the main component.
	mainComponentScope string

	// facts holds the component facts read while planning.
	facts PlanContext
}

// NewPlanner creates an attribute planner for one component compilation.
//
// Takes facts (PlanContext) which holds the component facts.
//
// Returns *Planner which is ready to plan nodes.
func NewPlanner(facts PlanContext) *Planner {
	mainComponentScope := ""
	if facts.MainComponent != nil {
		mainComponentScope = facts.MainComponent.HashedName
	}
	return &Planner{
		mainComponentScope: mainComponentScope,
		facts:              facts,
	}
}

// EffectiveScopeID returns the CSS scope chain carried by node under contextScopeID.
//
// Takes node (*ast_domain.TemplateNode) which is the node being planned.
// Takes contextScopeID (string) which is the parent's child context scope.
//
// Returns string which is the effective CSS scope chain.
func (planner *Planner) EffectiveScopeID(node *ast_domain.TemplateNode, contextScopeID string) string {
	return EffectivePartialScopeID(node, contextScopeID, planner.mainComponentScope)
}

// ChildContextScopeID computes the CSS scope chain passed to node's children.
//
// Takes node (*ast_domain.TemplateNode) which is the parent node.
// Takes scopeID (string) which is the parent's effective scope chain.
//
// Returns string which is the child context scope chain.
func (planner *Planner) ChildContextScopeID(node *ast_domain.TemplateNode, scopeID string) string {
	return ChildContextScopeID(node, scopeID, planner.facts.Components)
}

// Plan builds the full attribute plan (static slots followed by render-time slots) for a
// pre-materialisation node.
//
// Takes node (*ast_domain.TemplateNode) which is the node to plan.
// Takes contextScopeID (string) which is the parent's child context scope.
//
// Returns midend_dto.AttributePlan which holds the node's scope and slots.
func (planner *Planner) Plan(node *ast_domain.TemplateNode, contextScopeID string) midend_dto.AttributePlan {
	plan := newEmptyAttributePlan("", nil)
	planner.PlanStatic(node, contextScopeID, &plan)
	planner.PlanRenderTime(node, &plan)
	return plan
}

// PlanStatic builds the static half of a node's attribute plan into plan, reusing plan's
// backing slot slice.
//
// Takes node (*ast_domain.TemplateNode) which is the node to plan.
// Takes contextScopeID (string) which is the parent's child context scope.
// Takes plan (*midend_dto.AttributePlan) which receives the static slots.
func (planner *Planner) PlanStatic(node *ast_domain.TemplateNode, contextScopeID string, plan *midend_dto.AttributePlan) {
	*plan = newEmptyAttributePlan(planner.EffectiveScopeID(node, contextScopeID), plan.Slots[:0])
	if !IsPlannedNode(node) {
		return
	}
	for _, row := range staticAttributeSources {
		collectRow(planner, node, plan, row)
	}
	plan.Recount()
}

// PlanRenderTime appends the render-time half of a node's attribute plan.
//
// Takes node (*ast_domain.TemplateNode) which is the node to plan.
// Takes plan (*midend_dto.AttributePlan) which receives the render-time slots.
func (planner *Planner) PlanRenderTime(node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) {
	if !IsPlannedNode(node) {
		return
	}
	for _, row := range renderTimeAttributeSources {
		collectRow(planner, node, plan, row)
	}
	plan.Recount()
}

// PlanMaterialised keeps a materialised node's static attributes in order and appends its
// render-time slots.
//
// Takes node (*ast_domain.TemplateNode) which is a materialised node.
// Takes contextScopeID (string) which is the parent's child context scope.
//
// Returns midend_dto.AttributePlan which holds the node's scope and slots.
func (planner *Planner) PlanMaterialised(node *ast_domain.TemplateNode, contextScopeID string) midend_dto.AttributePlan {
	plan := newEmptyAttributePlan(planner.EffectiveScopeID(node, contextScopeID), nil)
	if !IsPlannedNode(node) {
		return plan
	}
	for index := range node.Attributes {
		slot := staticSlot(node.Attributes[index].Name, node.Attributes[index].Value)
		slot.Source = midend_dto.AttributeSourceMaterialised
		plan.Slots = append(plan.Slots, slot)
	}
	planner.PlanRenderTime(node, &plan)
	return plan
}

// BuildMaterialisedPlans computes and caches materialised attribute plans for every
// element and fragment in template in one bounded walk.
//
// Takes template (*ast_domain.TemplateAST) which is the materialised template.
//
// Returns map[*ast_domain.TemplateNode]*midend_dto.AttributePlan which is nil when
// template is nil.
// Returns error which is non-nil when nesting exceeds ast_domain.MaxCloneDepth.
func (planner *Planner) BuildMaterialisedPlans(
	template *ast_domain.TemplateAST,
) (map[*ast_domain.TemplateNode]*midend_dto.AttributePlan, error) {
	if template == nil {
		return nil, nil
	}
	plans := make(map[*ast_domain.TemplateNode]*midend_dto.AttributePlan)
	for _, root := range template.RootNodes {
		if err := planner.collectMaterialisedPlans(root, planner.mainComponentScope, 0, plans); err != nil {
			return nil, err
		}
	}
	return plans, nil
}

// EventHasAttribute reports whether an event directive becomes a client HTML attribute.
//
// Takes directive (*ast_domain.Directive) which is the event directive.
// Takes node (*ast_domain.TemplateNode) which carries directive.
//
// Returns bool which is true when directive produces an HTML attribute.
func (planner *Planner) EventHasAttribute(directive *ast_domain.Directive, node *ast_domain.TemplateNode) bool {
	if directive == nil {
		return false
	}
	switch directive.Modifier {
	case ActionModifierName, HelperModifierName:
		return true
	case "":
		return directiveHasClientScript(planner.facts.ClientScripts, directive, node)
	default:
		return false
	}
}

// EventIsStaticAttribute reports whether an event directive can be materialised as a
// static client HTML attribute at build time.
//
// Takes directive (*ast_domain.Directive) which is the event directive.
// Takes node (*ast_domain.TemplateNode) which carries directive.
//
// Returns bool which is true when the event becomes a static attribute.
func (planner *Planner) EventIsStaticAttribute(directive *ast_domain.Directive, node *ast_domain.TemplateNode) bool {
	return planner.EventHasAttribute(directive, node) && hasStaticEventPayload(directive)
}

// component looks up a virtual component by hashed name.
//
// Takes hashedName (string) which is the hashed component identifier.
//
// Returns *annotator_dto.VirtualComponent which is nil when absent.
func (planner *Planner) component(hashedName string) *annotator_dto.VirtualComponent {
	return planner.facts.Components[hashedName]
}

// collectMaterialisedPlans walks node and caches materialised plans for every element and
// fragment.
//
// Takes node (*ast_domain.TemplateNode) which is the current node.
// Takes contextScopeID (string) which is the parent's child context scope.
// Takes depth (int) which is the current nesting depth.
// Takes plans (map[*ast_domain.TemplateNode]*midend_dto.AttributePlan) which stores the
// computed plans.
//
// Returns error which is non-nil when depth exceeds ast_domain.MaxCloneDepth.
func (planner *Planner) collectMaterialisedPlans(
	node *ast_domain.TemplateNode,
	contextScopeID string,
	depth int,
	plans map[*ast_domain.TemplateNode]*midend_dto.AttributePlan,
) error {
	if node == nil {
		return nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return fmt.Errorf("planning attributes %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	effectiveScope := planner.EffectiveScopeID(node, contextScopeID)
	if IsPlannedNode(node) {
		plans[node] = new(planner.PlanMaterialised(node, contextScopeID))
	}
	childScope := planner.ChildContextScopeID(node, effectiveScope)
	for _, child := range node.Children {
		if err := planner.collectMaterialisedPlans(child, childScope, depth+1, plans); err != nil {
			return err
		}
	}
	return nil
}

// isBooleanBinding reports whether a dynamic binding resolves to bool so its HTML
// attribute is emitted only when true.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which is the binding's annotation,
// possibly nil.
// Takes expression (ast_domain.Expression) which is the bound expression.
//
// Returns bool which is true when the resolved type is predeclared bool.
func isBooleanBinding(annotation *ast_domain.GoGeneratorAnnotation, expression ast_domain.Expression) bool {
	if annotation == nil {
		annotation = AnnotationFromExpression(expression)
	}
	return annotation != nil && isBoolResolvedType(annotation.ResolvedType)
}

// collectRow runs one attribute source row and stamps its slots with its source tag.
//
// Takes planner (*Planner) which holds the component facts.
// Takes node (*ast_domain.TemplateNode) which is the node being planned.
// Takes plan (*midend_dto.AttributePlan) which receives the slots.
// Takes row (attributePlanSource) which is the source row to execute.
func collectRow(planner *Planner, node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan, row attributePlanSource) {
	first := len(plan.Slots)
	row.collect(planner, node, plan)
	for index := first; index < len(plan.Slots); index++ {
		plan.Slots[index].Source = row.source
	}
}

// newEmptyAttributePlan builds an empty AttributePlan reusing slots when given.
//
// Takes scopeID (string) which is the node's effective CSS scope chain.
// Takes slots ([]midend_dto.AttributeSlot) which is an empty buffer or nil.
//
// Returns midend_dto.AttributePlan which has zero counts.
func newEmptyAttributePlan(scopeID string, slots []midend_dto.AttributeSlot) midend_dto.AttributePlan {
	return midend_dto.AttributePlan{
		ScopeID:      scopeID,
		Slots:        slots,
		StaticCount:  0,
		RuntimeCount: 0,
		WriterCount:  0,
	}
}
