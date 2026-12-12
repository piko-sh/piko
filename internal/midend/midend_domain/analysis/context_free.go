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
	"errors"
	"fmt"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

var (
	// ErrRuntimeFormTooDeep reports a static subtree deeper than ast_domain.MaxCloneDepth
	// whose runtime form cannot be built.
	ErrRuntimeFormTooDeep = errors.New("static subtree exceeds the maximum depth for prerendering")

	// renderTimeElementTags lists element tags whose HTML depends on request-time services
	// or settings.
	renderTimeElementTags = map[string]bool{
		ast_domain.TagPikoSVG:     true,
		ast_domain.TagPikoA:       true,
		ast_domain.TagPikoImg:     true,
		ast_domain.TagPikoVideo:   true,
		ast_domain.TagPikoPicture: true,
		ast_domain.TagPikoCaptcha: true,
	}
)

// RuntimeFormBuilder builds the simplified node tree that a hoisted static subtree
// produces at render time so a StaticRenderer can render it.
type RuntimeFormBuilder struct {
	// planner checks render-time attribute slots and tracks scope chains.
	planner *Planner

	// plan is reused across nodes to avoid per-node slot buffer allocations.
	plan midend_dto.AttributePlan
}

// NewRuntimeFormBuilder creates a RuntimeFormBuilder backed by planner.
//
// Takes planner (*Planner) which checks attribute plans and scope chains.
//
// Returns RuntimeFormBuilder which is ready to build runtime forms.
func NewRuntimeFormBuilder(planner *Planner) RuntimeFormBuilder {
	return RuntimeFormBuilder{
		planner: planner,
		plan:    newEmptyAttributePlan("", nil),
	}
}

// Build constructs the runtime form of a hoisted static subtree, or returns nil when any
// node in the subtree requires render-time attribute work.
//
// Takes node (*ast_domain.TemplateNode) which is the hoisted subtree root.
// Takes contextScopeID (string) which is the parent context scope chain.
//
// Returns *ast_domain.TemplateNode which is the runtime form, or nil when render-time
// attribute slots exist.
// Returns error which is non-nil when the subtree exceeds ast_domain.MaxCloneDepth.
func (builder *RuntimeFormBuilder) Build(node *ast_domain.TemplateNode, contextScopeID string) (*ast_domain.TemplateNode, error) {
	return builder.buildAtDepth(node, contextScopeID, 0)
}

// buildAtDepth recursively constructs the runtime form of node at depth.
//
// Takes node (*ast_domain.TemplateNode) which is the current node.
// Takes contextScopeID (string) which is the parent context scope chain.
// Takes depth (int) which is the current subtree depth.
//
// Returns *ast_domain.TemplateNode which is nil when render-time work is required.
// Returns error which is non-nil when depth exceeds ast_domain.MaxCloneDepth.
func (builder *RuntimeFormBuilder) buildAtDepth(
	node *ast_domain.TemplateNode,
	contextScopeID string,
	depth int,
) (*ast_domain.TemplateNode, error) {
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("building the runtime form at depth %d: %w", depth, ErrRuntimeFormTooDeep)
	}
	form := new(ast_domain.TemplateNode)
	form.NodeType = node.NodeType
	form.TagName = node.TagName
	form.TextContent = node.TextContent
	if !IsPlannedNode(node) {
		return form, nil
	}
	builder.plan = newEmptyAttributePlan(builder.planner.EffectiveScopeID(node, contextScopeID), builder.plan.Slots[:0])
	builder.planner.PlanRenderTime(node, &builder.plan)
	if !builder.plan.IsFullyStatic() {
		return nil, nil
	}
	form.Attributes = node.Attributes
	if len(node.Children) == 0 {
		return form, nil
	}
	childScopeID := builder.planner.ChildContextScopeID(node, builder.plan.ScopeID)
	form.Children = make([]*ast_domain.TemplateNode, len(node.Children))
	for index, child := range node.Children {
		childForm, err := builder.buildAtDepth(child, childScopeID, depth+1)
		if err != nil || childForm == nil {
			return nil, err
		}
		form.Children[index] = childForm
	}
	return form, nil
}

// FragmentNeedsOwnNode reports whether a fragment must be lowered as its own node rather
// than emitting its children directly in its parent's place.
//
// Takes node (*ast_domain.TemplateNode) which is the fragment to inspect.
//
// Returns bool which is true when the fragment invokes a partial, carries dynamic
// attributes, or carries authored static attributes to propagate.
func FragmentNeedsOwnNode(node *ast_domain.TemplateNode) bool {
	if node == nil {
		return false
	}
	return (node.GoAnnotations != nil && node.GoAnnotations.PartialInfo != nil) ||
		len(node.DynamicAttributes()) > 0 ||
		fragmentHasStaticAttributes(node.Attributes)
}

// fragmentHasStaticAttributes reports whether a fragment carries any authored static
// attribute beyond internal scope and key markers.
//
// Takes attributes ([]ast_domain.HTMLAttribute) which are the fragment's static
// attributes.
//
// Returns bool which is true when at least one non-internal attribute is present.
func fragmentHasStaticAttributes(attributes []ast_domain.HTMLAttribute) bool {
	for _, attribute := range attributes {
		if attribute.Name != PartialAttributeName && attribute.Name != AttributeNameKey {
			return true
		}
	}
	return false
}

// LowersAsOwnNode reports whether node emits its own container node rather than expanding
// directly in its parent's children list.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns bool which is false only for transparent fragments.
func LowersAsOwnNode(node *ast_domain.TemplateNode) bool {
	return node != nil && (node.NodeType != ast_domain.NodeFragment || FragmentNeedsOwnNode(node))
}

// WritesWithoutContext reports whether a static subtree can be prerendered at build time
// without request-time services or attributes inherited from a fragment ancestor.
//
// Takes node (*ast_domain.TemplateNode) which is the subtree root.
// Takes parent (*ast_domain.TemplateNode) which is the nearest ancestor lowered as its
// own node, or nil at the template root.
//
// Returns bool which is true when the subtree is context free.
func WritesWithoutContext(node, parent *ast_domain.TemplateNode) bool {
	if node == nil {
		return false
	}
	if parent != nil && parent.NodeType == ast_domain.NodeFragment {
		return false
	}
	return !holdsRenderTimeElement(node, 0)
}

// holdsRenderTimeElement reports whether node or any descendant is a tag that requires
// request-time services to render.
//
// Takes node (*ast_domain.TemplateNode) which is the subtree root.
// Takes depth (int) which is the current recursion depth.
//
// Returns bool which is true when a render-time tag is found or depth exceeds
// ast_domain.MaxCloneDepth.
func holdsRenderTimeElement(node *ast_domain.TemplateNode, depth int) bool {
	if node == nil {
		return false
	}
	if depth > ast_domain.MaxCloneDepth {
		return true
	}
	if renderTimeElementTags[node.TagName] {
		return true
	}
	for _, child := range node.Children {
		if holdsRenderTimeElement(child, depth+1) {
			return true
		}
	}
	return false
}
