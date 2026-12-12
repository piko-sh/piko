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

package streamir

import (
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
)

// fragmentDirectChildNeedsTreeHole checks the fragment's children before lowering.
//
// Takes children ([]*ast_domain.TemplateNode) which contains the fragment's direct
// children.
// Takes scopeID (string) which identifies the inherited scope.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether any direct child of a fragment that receives
// inherited static attributes would fall back to OpTreeHole, which would drop those
// inherited attributes unless the enclosing fragment falls back to OpTreeHole instead.
func (state *lowerState) fragmentDirectChildNeedsTreeHole(
	children []*ast_domain.TemplateNode,
	scopeID string,
	depth int,
) bool {
	if depth > ast_domain.MaxCloneDepth {
		return true
	}
	for _, child := range children {
		if state.fragmentChildNeedsTreeHole(child, scopeID, depth) {
			return true
		}
	}
	return false
}

// fragmentChildNeedsTreeHole checks whether a single child node inheriting fragment
// static attributes falls back to OpTreeHole.
//
// Takes child (*ast_domain.TemplateNode) which inherits the fragment attributes.
// Takes scopeID (string) which identifies the inherited scope.
// Takes depth (int) which tracks template nesting.
//
// Returns bool which reports whether the child requires tree rendering.
func (state *lowerState) fragmentChildNeedsTreeHole(
	child *ast_domain.TemplateNode,
	scopeID string,
	depth int,
) bool {
	if child == nil || child.TagName == analysis.ContentTagName || len(child.PrerenderedHTML) > 0 {
		return false
	}
	if hasInvalidForExpression(child) {
		return true
	}
	switch child.NodeType {
	case ast_domain.NodeText, ast_domain.NodeComment, ast_domain.NodeRawHTML:
		return false
	case ast_domain.NodeFragment:
		if analysis.FragmentNeedsOwnNode(child) {
			return false
		}
		childPlan := state.planFor(child, scopeID)
		nestedScope := state.planner.ChildContextScopeID(child, childPlan.ScopeID)
		return state.fragmentDirectChildNeedsTreeHole(child.Children, nestedScope, depth+1)
	case ast_domain.NodeElement:
		return state.inheritedElementChildFallsBackToHole(child, scopeID)
	default:
		return true
	}
}

// inheritedElementChildFallsBackToHole checks an element with inherited attributes.
//
// Takes child (*ast_domain.TemplateNode) which is the child inheriting the fragment
// attributes.
// Takes scopeID (string) which identifies the inherited scope.
//
// Returns bool which reports whether an element child that receives fragment-inherited
// attributes in RenderOrchestrator would fall back to OpTreeHole if lowered directly.
func (state *lowerState) inheritedElementChildFallsBackToHole(
	child *ast_domain.TemplateNode,
	scopeID string,
) bool {
	switch child.TagName {
	case ast_domain.TagPikoSVG, ast_domain.TagPikoA, ast_domain.TagPikoImg:
		return false
	case analysis.PikoElementTagName:
		return true
	}
	if child.TagName == "" || strings.Contains(child.TagName, ":") {
		return true
	}
	if reasonCode, _ := standardElementHoleReason(child, false); reasonCode != "" {
		return true
	}
	return hasPartialPropsSlot(state.planFor(child, scopeID))
}

// hasInvalidForExpression checks the shape of a loop directive.
//
// Takes node (*ast_domain.TemplateNode) which identifies the source template node.
//
// Returns bool which reports whether node carries a p-for directive whose expression is
// not a ForInExpression and therefore falls back to OpTreeHole.
func hasInvalidForExpression(node *ast_domain.TemplateNode) bool {
	forDir := node.GetDirective(ast_domain.DirectiveFor)
	if forDir == nil {
		return false
	}
	_, ok := forDir.Expression.(*ast_domain.ForInExpression)
	return !ok
}
