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

package passes

import (
	"context"
	"fmt"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/render/render_dto"
)

// prerenderWalk holds state for one build-time static subtree prerendering run.
type prerenderWalk struct {
	// alloc supplies copy-on-write storage.
	alloc NodeAllocator

	// renderer renders qualified runtime forms into static HTML bytes.
	renderer StaticNodeRenderer

	// planner computes scope chains while descending the tree.
	planner *analysis.Planner

	// remarks collects optional compiler remarks.
	remarks *midend_dto.RemarkSink

	// forms builds runtime forms for hoisted candidates.
	forms analysis.RuntimeFormBuilder

	// folded counts hoisted nodes prerendered to HTML bytes.
	folded int

	// refused counts hoisted candidates left unprerendered.
	refused int

	// stripHTMLComments controls comment stripping during static rendering.
	stripHTMLComments bool
}

// rewriteNode visits node and prerenders any eligible hoisted subtree.
//
// Takes node (*ast_domain.TemplateNode) which is the current node.
// Takes parent (*ast_domain.TemplateNode) which is the nearest ancestor lowered as its
// own node, or nil at top level.
// Takes contextScopeID (string) which is the parent context scope chain.
// Takes depth (int) which is node's nesting depth.
//
// Returns *ast_domain.TemplateNode which is node unchanged or a copy.
// Returns error when depth exceeds MaxCloneDepth or rendering fails.
func (walk *prerenderWalk) rewriteNode(
	ctx context.Context,
	node, parent *ast_domain.TemplateNode,
	contextScopeID string,
	depth int,
) (*ast_domain.TemplateNode, error) {
	if node == nil {
		return nil, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("prerendering a node %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	if node.IsHoisted {
		return walk.fold(ctx, node, parent, contextScopeID)
	}
	if node.TagName == analysis.ContentTagName {
		return node, nil
	}
	childScopeID := walk.planner.ChildContextScopeID(node, walk.planner.EffectiveScopeID(node, contextScopeID))
	childParent := parent
	if analysis.LowersAsOwnNode(node) {
		childParent = node
	}
	var fresh []*ast_domain.TemplateNode
	for index, child := range node.Children {
		prerendered, err := walk.rewriteNode(ctx, child, childParent, childScopeID, depth+1)
		if err != nil {
			return nil, err
		}
		if prerendered == child && fresh == nil {
			continue
		}
		if fresh == nil {
			fresh = walk.alloc.ChildSlice(len(node.Children))
			copy(fresh, node.Children[:index])
		}
		fresh[index] = prerendered
	}
	if fresh == nil {
		return node, nil
	}
	copied := walk.alloc.Node(node)
	copied.Children = fresh
	return copied, nil
}

// fold prerenders one hoisted node when it is context-free and has only static
// attributes.
//
// Takes node (*ast_domain.TemplateNode) which is the hoisted subtree root.
// Takes parent (*ast_domain.TemplateNode) which is the nearest enclosing node.
// Takes contextScopeID (string) which is the parent context scope chain.
//
// Returns *ast_domain.TemplateNode which holds the prerendered copy, or node unchanged
// when ineligible.
// Returns error when building the runtime form or rendering fails.
func (walk *prerenderWalk) fold(
	ctx context.Context,
	node, parent *ast_domain.TemplateNode,
	contextScopeID string,
) (*ast_domain.TemplateNode, error) {
	if node.PrerenderedHTML != nil || node.GoAnnotations == nil || !node.GoAnnotations.IsFullyPrerenderable {
		return node, nil
	}
	if !analysis.WritesWithoutContext(node, parent) {
		walk.refused++
		walk.recordRemark(node, midend_dto.RemarkMissed, "requires-render-context", "subtree requires request-time render context")
		return node, nil
	}
	form, err := walk.forms.Build(node, contextScopeID)
	if err != nil {
		return nil, err
	}
	if form == nil {
		walk.refused++
		walk.recordRemark(node, midend_dto.RemarkMissed, "has-render-time-attributes", "subtree requires render-time attribute slots")
		return node, nil
	}
	rendered, err := walk.renderer.RenderStaticNode(
		ctx,
		form,
		render_dto.StaticRenderOptions{StripHTMLComments: walk.stripHTMLComments},
	)
	if err != nil {
		return nil, fmt.Errorf("prerendering <%s>: %w", node.TagName, err)
	}
	walk.folded++
	folded := walk.alloc.Node(node)
	folded.PrerenderedHTML = rendered
	if walk.remarks.Enabled() {
		walk.recordRemark(node, midend_dto.RemarkApplied, "prerendered-subtree", fmt.Sprintf("prerendered <%s> (%d bytes)", node.TagName, len(rendered)))
	}
	return folded, nil
}

// recordRemark emits an opt-in remark for a prerendered or refused subtree.
//
// Takes node (*ast_domain.TemplateNode) which is the candidate root node.
// Takes kind (midend_dto.RemarkKind) which classifies the outcome.
// Takes code (string) which is the machine-readable remark code.
// Takes detail (string) which is the human-readable remark detail.
func (walk *prerenderWalk) recordRemark(node *ast_domain.TemplateNode, kind midend_dto.RemarkKind, code, detail string) {
	addNodeRemark(walk.remarks, midend_dto.PassPrerenderStaticSubtrees, kind, node, code, detail)
}

// CountPrerenderStaticSubtrees bounds slab copies allocated by PrerenderStaticSubtrees
// under root.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes root (*ast_domain.TemplateNode) which is a root of the template.
//
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func CountPrerenderStaticSubtrees(bounds *SlabBounds, root *ast_domain.TemplateNode) error {
	return CountHoistStaticSubtrees(bounds, root)
}

// PrerenderStaticSubtrees renders eligible hoisted static subtrees to HTML bytes at build
// time and stores the rendered bytes on copied nodes.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes alloc (NodeAllocator) which supplies copy-on-write storage.
// Takes planContext (analysis.PlanContext) which holds component planning facts.
// Takes renderer (StaticNodeRenderer) which renders static runtime forms.
// Takes stripHTMLComments (bool) which removes comments from rendered bytes.
// Takes remarks (*midend_dto.RemarkSink) which collects optional remarks.
//
// Returns PassOutcome which summarises prerendered and refused subtrees.
// Returns error when depth exceeds MaxCloneDepth or rendering fails.
func PrerenderStaticSubtrees(
	ctx context.Context,
	template *ast_domain.TemplateAST,
	alloc NodeAllocator,
	planContext analysis.PlanContext,
	renderer StaticNodeRenderer,
	stripHTMLComments bool,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	if template == nil || len(template.RootNodes) == 0 {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, nil
	}
	planner := analysis.NewPlanner(planContext)
	mainScope := ""
	if planContext.MainComponent != nil {
		mainScope = planContext.MainComponent.HashedName
	}
	walk := &prerenderWalk{
		alloc:             alloc,
		renderer:          renderer,
		planner:           planner,
		remarks:           remarks,
		forms:             analysis.NewRuntimeFormBuilder(planner),
		folded:            0,
		refused:           0,
		stripHTMLComments: stripHTMLComments,
	}
	for index, root := range template.RootNodes {
		prerendered, err := walk.rewriteNode(ctx, root, nil, mainScope, 0)
		if err != nil {
			return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
		}
		template.RootNodes[index] = prerendered
	}
	return PassOutcome{
		Rewrites: walk.folded,
		Refused:  walk.refused,
		Changed:  walk.folded > 0,
	}, nil
}
