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
	"context"
	"fmt"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/render/render_dto"
)

// prerenderStaticSubtrees renders eligible hoisted subtrees to HTML at build time.
//
// A subtree must have only static attributes and require no rendering context. Ineligible
// subtrees keep their hoist marks. The folded node keeps its tag and children, and the
// input tree remains unchanged.
//
// Takes unit (*unit) which holds the hoisted copy, the static renderer and its options.
//
// Returns int which is the number of nodes folded.
// Returns error when a subtree is too deep or rendering fails.
func prerenderStaticSubtrees(ctx context.Context, unit *unit) (int, error) {
	walk := &prerenderWalk{
		unit:    unit,
		forms:   runtimeFormBuilder{planner: NewPlanner(unit.planContext()), plan: newAttributePlan("", nil)},
		folded:  0,
		refused: 0,
	}
	for index, root := range unit.template.RootNodes {
		prerendered, err := walk.node(ctx, root, nil, unit.mainComponent.HashedName, 0)
		if err != nil {
			return 0, err
		}
		unit.template.RootNodes[index] = prerendered
	}
	unit.report.Refused[PrerenderStaticSubtrees] = walk.refused
	return walk.folded, nil
}

// prerenderWalk is the state of one prerender walk.
type prerenderWalk struct {
	// unit is the stage's unit, which owns the slabs and the renderer.
	unit *unit

	// forms builds the runtime form of each candidate.
	forms runtimeFormBuilder

	// folded counts the nodes folded.
	folded int

	// refused counts the candidates left hoisted.
	refused int
}

// node applies the prerender row to one node and its subtree.
//
// Takes node (*ast_domain.TemplateNode) which is the node, shared or a copy.
// Takes parent (*ast_domain.TemplateNode) which is the nearest ancestor lowered as a node
// of its own, or nil at the top level.
// Takes contextScopeID (string) which is the scope chain its parent hands it.
// Takes depth (int) which is its depth below the template root.
//
// Returns *ast_domain.TemplateNode which is node itself when nothing in its subtree is
// folded, or its copy.
// Returns error when the subtree is too deep or rendering fails.
func (walk *prerenderWalk) node(
	ctx context.Context,
	node, parent *ast_domain.TemplateNode,
	contextScopeID string,
	depth int,
) (*ast_domain.TemplateNode, error) {
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("prerendering a node %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	if node.IsHoisted {
		return walk.fold(ctx, node, parent, contextScopeID)
	}
	if node.TagName == contentTagName {
		return node, nil
	}
	childScopeID := walk.forms.planner.ChildContextScopeID(node, walk.forms.planner.EffectiveScopeID(node, contextScopeID))
	childParent := parent
	if lowersAsOwnNode(node) {
		childParent = node
	}
	var fresh []*ast_domain.TemplateNode
	for index, child := range node.Children {
		prerendered, err := walk.node(ctx, child, childParent, childScopeID, depth+1)
		if err != nil {
			return nil, err
		}
		if prerendered == child && fresh == nil {
			continue
		}
		if fresh == nil {
			fresh = walk.unit.slabs.childSlice(len(node.Children))
			copy(fresh, node.Children[:index])
		}
		fresh[index] = prerendered
	}
	if fresh == nil {
		return node, nil
	}
	copied := walk.unit.slabs.node(node)
	copied.Children = fresh
	return copied, nil
}

// fold renders a marked node's subtree and stores the bytes on a copy of the node, when
// the subtree qualifies.
//
// Takes node (*ast_domain.TemplateNode) which is the marked node.
// Takes parent (*ast_domain.TemplateNode) which is the nearest ancestor lowered as a node
// of its own, or nil at the top level.
// Takes contextScopeID (string) which is the scope chain its parent hands it.
//
// Returns *ast_domain.TemplateNode which is the folded copy, or node itself when it is
// not folded.
// Returns error when the subtree is too deep or rendering fails.
func (walk *prerenderWalk) fold(
	ctx context.Context,
	node, parent *ast_domain.TemplateNode,
	contextScopeID string,
) (*ast_domain.TemplateNode, error) {
	if node.PrerenderedHTML != nil || node.GoAnnotations == nil || !node.GoAnnotations.IsFullyPrerenderable {
		return node, nil
	}
	if !writesWithoutContext(node, parent) {
		walk.refused++
		return node, nil
	}
	form, err := walk.forms.runtimeForm(node, contextScopeID)
	if err != nil {
		return nil, err
	}
	if form == nil {
		walk.refused++
		return node, nil
	}
	rendered, err := walk.unit.renderer.RenderStaticNode(ctx, form, render_dto.StaticRenderOptions{StripHTMLComments: walk.unit.stripHTMLComments})
	if err != nil {
		return nil, fmt.Errorf("prerendering <%s>: %w", node.TagName, err)
	}
	walk.folded++
	folded := walk.unit.slabs.node(node)
	folded.PrerenderedHTML = rendered
	return folded, nil
}
