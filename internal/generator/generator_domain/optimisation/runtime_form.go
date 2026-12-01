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
	"errors"
	"fmt"

	"piko.sh/piko/internal/ast/ast_domain"
)

var (
	// errRuntimeFormTooDeep reports a static subtree deeper than ast_domain.MaxCloneDepth,
	// whose runtime form cannot be built.
	errRuntimeFormTooDeep = errors.New("static subtree exceeds the maximum depth for prerendering")
)

// runtimeFormBuilder builds the nodes and attributes that a hoisted subtree would contain
// at runtime.
type runtimeFormBuilder struct {
	// planner plans each node's render-time attributes and carries the scope chain.
	planner *Planner

	// plan is the plan every node is checked with, so its slot buffer is reused.
	plan AttributePlan
}

// runtimeForm copies the node type, tag and text of a hoisted subtree.
//
// Elements and fragments share escaped static attributes read-only. They must have no
// render-time slots under the inherited scope. The copy omits keys, directives and
// annotations.
//
// Takes node (*ast_domain.TemplateNode) which is the static subtree root. It is not
// changed.
// Takes contextScopeID (string) which is the scope chain the root's parent hands it.
//
// Returns *ast_domain.TemplateNode which is the runtime form, or nil when a node of the
// subtree needs render-time attribute work.
// Returns error when the subtree is deeper than ast_domain.MaxCloneDepth.
func (builder *runtimeFormBuilder) runtimeForm(node *ast_domain.TemplateNode, contextScopeID string) (*ast_domain.TemplateNode, error) {
	return builder.formAtDepth(node, contextScopeID, 0)
}

// formAtDepth builds the runtime form of one node and its children.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
// Takes contextScopeID (string) which is the scope chain its parent hands it.
// Takes depth (int) which is its depth below the subtree root.
//
// Returns *ast_domain.TemplateNode which is the form, or nil when a node needs
// render-time attribute work.
// Returns error when the subtree is too deep.
func (builder *runtimeFormBuilder) formAtDepth(node *ast_domain.TemplateNode, contextScopeID string, depth int) (*ast_domain.TemplateNode, error) {
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("building the runtime form at depth %d: %w", depth, errRuntimeFormTooDeep)
	}
	form := new(ast_domain.TemplateNode)
	form.NodeType = node.NodeType
	form.TagName = node.TagName
	form.TextContent = node.TextContent
	if !isPlannedNode(node) {
		return form, nil
	}
	builder.plan = newAttributePlan(builder.planner.EffectiveScopeID(node, contextScopeID), builder.plan.Slots[:0])
	builder.planner.planRenderTime(node, &builder.plan)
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
		childForm, err := builder.formAtDepth(child, childScopeID, depth+1)
		if err != nil || childForm == nil {
			return nil, err
		}
		form.Children[index] = childForm
	}
	return form, nil
}
