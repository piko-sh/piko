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
	"slices"

	"piko.sh/piko/internal/ast/ast_domain"
)

// hoistDecision is what the hoist row does with one node.
type hoistDecision uint8

const (
	// hoistDescend leaves the node as it is and decides each child.
	hoistDescend hoistDecision = iota

	// hoistKeep leaves the node and its subtree as they are.
	hoistKeep

	// hoistMark marks the node, whose whole subtree is built once.
	hoistMark

	// hoistSplit moves the node's structural directives onto a wrapper fragment and marks
	// the node, which becomes the wrapper's only child.
	hoistSplit
)

var (
	// structuralDirectives are the directives a split moves onto the wrapper.
	structuralDirectives = [...]ast_domain.DirectiveType{
		ast_domain.DirectiveFor,
		ast_domain.DirectiveIf,
		ast_domain.DirectiveElseIf,
		ast_domain.DirectiveElse,
	}
)

// hoistStaticSubtrees marks request-independent subtrees for reuse.
//
// Static loop bodies that do not read the loop variables and static conditional bodies
// keep their directives on a wrapper. Marked nodes and their ancestors are copied. Other
// nodes remain shared with the input.
//
// Takes unit (*unit) which holds the normalised copy to rewrite.
//
// Returns int which is the number of nodes marked.
// Returns error when the template is deeper than ast_domain.MaxCloneDepth.
func hoistStaticSubtrees(_ context.Context, unit *unit) (int, error) {
	walk := &hoistWalk{slabs: unit.slabs, marked: 0}
	for index, root := range unit.template.RootNodes {
		hoisted, err := walk.node(root, 0)
		if err != nil {
			return 0, err
		}
		unit.template.RootNodes[index] = hoisted
	}
	return walk.marked, nil
}

// hoistWalk is the state of one hoist walk.
type hoistWalk struct {
	// slabs hands out the copies.
	slabs *slabs

	// marked counts the nodes marked.
	marked int
}

// node applies the hoist row to one node and its subtree.
//
// Takes node (*ast_domain.TemplateNode) which is the node, shared or a copy.
// Takes depth (int) which is its depth below the template root.
//
// Returns *ast_domain.TemplateNode which is node itself when nothing in its subtree
// changes, its marked copy, or the wrapper that replaces it.
// Returns error when the subtree is deeper than ast_domain.MaxCloneDepth.
func (walk *hoistWalk) node(node *ast_domain.TemplateNode, depth int) (*ast_domain.TemplateNode, error) {
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("hoisting a node %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	switch decideHoist(node) {
	case hoistKeep:
		return node, nil
	case hoistMark:
		walk.marked++
		marked := walk.slabs.node(node)
		marked.IsHoisted = true
		return marked, nil
	case hoistSplit:
		walk.marked++
		return walk.split(node), nil
	case hoistDescend:
	}
	var fresh []*ast_domain.TemplateNode
	for index, child := range node.Children {
		hoisted, err := walk.node(child, depth+1)
		if err != nil {
			return nil, err
		}
		if hoisted == child && fresh == nil {
			continue
		}
		if fresh == nil {
			fresh = walk.slabs.childSlice(len(node.Children))
			copy(fresh, node.Children[:index])
		}
		fresh[index] = hoisted
	}
	if fresh == nil {
		return node, nil
	}
	copied := walk.slabs.node(node)
	copied.Children = fresh
	return copied, nil
}

// split moves structural directives onto a fragment whose only child is the hoisted node.
// The wrapper retains the key and source positions for conditional branches and passes
// the parent's scope to the child.
//
// Takes node (*ast_domain.TemplateNode) which is the branch or loop node.
//
// Returns *ast_domain.TemplateNode which is the wrapper.
func (walk *hoistWalk) split(node *ast_domain.TemplateNode) *ast_domain.TemplateNode {
	body := walk.slabs.node(node)
	body.IsHoisted = true
	wrapper := walk.slabs.emptyNode()
	wrapper.NodeType = ast_domain.NodeFragment
	wrapper.Key = node.Key
	wrapper.Location = node.Location
	wrapper.NodeRange = node.NodeRange
	wrapper.OpeningTagRange = node.OpeningTagRange
	wrapper.ClosingTagRange = node.ClosingTagRange
	if node.GoAnnotations != nil {
		annotation := walk.slabs.annotation(node.GoAnnotations)
		annotation.OriginalPackageAlias = nil
		wrapper.GoAnnotations = annotation
	}
	for _, kind := range structuralDirectives {
		if directive := node.GetDirective(kind); directive != nil {
			wrapper.SetDirective(kind, directive)
			body.SetDirective(kind, nil)
		}
	}
	wrapper.Children = walk.slabs.childSlice(1)
	wrapper.Children[0] = body
	return wrapper
}

// countHoist adds what the hoist row copies in a subtree to the bounds, so the slabs hold
// the row's copies without growing.
//
// Takes node (*ast_domain.TemplateNode) which is the subtree root.
//
// Returns bool which is true when the row changes the subtree.
func (bounds *slabBounds) countHoist(node *ast_domain.TemplateNode) bool {
	switch decideHoist(node) {
	case hoistKeep:
		return false
	case hoistMark:
		bounds.nodes++
		return true
	case hoistSplit:
		bounds.nodes += 2
		bounds.children++
		bounds.annotations++
		return true
	case hoistDescend:
	}
	changed := false
	for _, child := range node.Children {
		if bounds.countHoist(child) {
			changed = true
		}
	}
	if changed {
		bounds.nodes++
		bounds.children += len(node.Children)
	}
	return changed
}

// decideHoist checks a node's loop first, then its conditional directives, then the node
// itself.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
//
// Returns hoistDecision which is the row's decision.
func decideHoist(node *ast_domain.TemplateNode) hoistDecision {
	switch {
	case node.IsHoisted || node.TagName == contentTagName || isHoistWrapper(node):
		return hoistKeep
	case node.GetDirective(ast_domain.DirectiveFor) != nil:
		if loopBodyIsStatic(node) {
			return hoistSplit
		}
		return hoistDescend
	case node.GetDirective(ast_domain.DirectiveIf) != nil ||
		node.GetDirective(ast_domain.DirectiveElseIf) != nil ||
		node.GetDirective(ast_domain.DirectiveElse) != nil:
		if isStaticBody(node) {
			return hoistSplit
		}
		return hoistDescend
	case isStaticNode(node):
		return hoistMark
	}
	return hoistDescend
}

// isHoistWrapper identifies a hoist fragment whose only child is marked.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true for a wrapper.
func isHoistWrapper(node *ast_domain.TemplateNode) bool {
	return node.NodeType == ast_domain.NodeFragment && len(node.Children) == 1 && node.Children[0].IsHoisted
}

// isStaticNode reports whether a node renders the same on every request and can be built
// once.
//
// The decision reads the annotator's IsStatic fact, which already requires every
// descendant to be static. A node with srcset data is left to the emitter's dynamic path,
// which writes its srcset attribute.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true when the node can be hoisted.
func isStaticNode(node *ast_domain.TemplateNode) bool {
	return node.GoAnnotations != nil && node.GoAnnotations.IsStatic && len(node.GoAnnotations.Srcset) == 0
}

// isStaticBody reports whether the node and all its children are static after removing
// its structural directives.
//
// Takes node (*ast_domain.TemplateNode) which is the branch or loop node.
//
// Returns bool which is true when the node is structurally static, carries no srcset data
// and every child is static.
func isStaticBody(node *ast_domain.TemplateNode) bool {
	if node.GoAnnotations == nil || !node.GoAnnotations.IsStructurallyStatic || len(node.GoAnnotations.Srcset) > 0 {
		return false
	}
	return !slices.ContainsFunc(node.Children, func(child *ast_domain.TemplateNode) bool {
		return child.GoAnnotations == nil || !child.GoAnnotations.IsStatic
	})
}

// loopBodyIsStatic checks whether the loop body is static without its p-for and p-if
// directives. The loop condition can still use loop variables.
//
// Takes node (*ast_domain.TemplateNode) which carries the p-for.
//
// Returns bool which is true when the body can be hoisted.
func loopBodyIsStatic(node *ast_domain.TemplateNode) bool {
	forExpression, ok := node.GetDirective(ast_domain.DirectiveFor).Expression.(*ast_domain.ForInExpression)
	if !ok || !isStaticBody(node) {
		return false
	}
	body := *node
	body.SetDirective(ast_domain.DirectiveFor, nil)
	body.SetDirective(ast_domain.DirectiveIf, nil)
	return !ast_domain.LoopBodyUsesNames(&body, loopVariableNames(forExpression))
}

// loopVariableNames lists the variables a p-for declares.
//
// Takes forExpression (*ast_domain.ForInExpression) which is the loop expression.
//
// Returns []string which holds the item and index variable names that are present.
func loopVariableNames(forExpression *ast_domain.ForInExpression) []string {
	names := make([]string, 0, 2)
	if forExpression.ItemVariable != nil {
		names = append(names, forExpression.ItemVariable.Name)
	}
	if forExpression.IndexVariable != nil {
		names = append(names, forExpression.IndexVariable.Name)
	}
	return names
}
