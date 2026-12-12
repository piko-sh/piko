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
	"fmt"
	"slices"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

// hoistDecision classifies how HoistStaticSubtrees transforms one node.
type hoistDecision uint8

const (
	// hoistDescend leaves the node unmarked and recurses into its children.
	hoistDescend hoistDecision = iota

	// hoistKeep leaves the node and its entire subtree untouched.
	hoistKeep

	// hoistMark marks the node IsHoisted = true for package-level reuse.
	hoistMark

	// hoistSplit moves structural directives onto a wrapper fragment and marks the node as
	// its sole hoisted child.
	hoistSplit
)

var (
	// structuralDirectives lists the directives moved onto a hoist wrapper.
	structuralDirectives = [...]ast_domain.DirectiveType{
		ast_domain.DirectiveFor,
		ast_domain.DirectiveIf,
		ast_domain.DirectiveElseIf,
		ast_domain.DirectiveElse,
	}
)

// hoistWalk holds state for one static subtree hoisting pass.
type hoistWalk struct {
	// alloc supplies copy-on-write storage.
	alloc NodeAllocator

	// remarks collects optional compiler remarks.
	remarks *midend_dto.RemarkSink

	// marked counts nodes marked IsHoisted.
	marked int
}

// rewriteNode applies hoisting to node and its descendants via copy-on-write.
//
// Takes node (*ast_domain.TemplateNode) which is the current node.
// Takes depth (int) which is node's nesting depth.
//
// Returns *ast_domain.TemplateNode which holds the unchanged, marked or wrapped node.
// Returns error when depth exceeds ast_domain.MaxCloneDepth.
func (walk *hoistWalk) rewriteNode(node *ast_domain.TemplateNode, depth int) (*ast_domain.TemplateNode, error) {
	if node == nil {
		return nil, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("hoisting a node %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	switch decideHoist(node) {
	case hoistKeep:
		return node, nil
	case hoistMark:
		walk.marked++
		marked := walk.alloc.Node(node)
		marked.IsHoisted = true
		if walk.remarks.Enabled() {
			walk.recordRemark(node, "hoisted-subtree", fmt.Sprintf("hoisted static <%s> subtree", node.TagName))
		}
		return marked, nil
	case hoistSplit:
		walk.marked++
		if walk.remarks.Enabled() {
			walk.recordRemark(node, "hoisted-structural-body", fmt.Sprintf("hoisted static body of <%s>", node.TagName))
		}
		return walk.split(node), nil
	case hoistDescend:
	}
	fresh, err := rewriteChildren(walk.alloc, node, depth, walk.rewriteNode)
	if err != nil {
		return nil, err
	}
	if fresh == nil {
		return node, nil
	}
	copied := walk.alloc.Node(node)
	copied.Children = fresh
	return copied, nil
}

// split moves structural directives onto a wrapper fragment whose sole child is the
// hoisted body copy.
//
// Takes node (*ast_domain.TemplateNode) which is the loop or conditional node.
//
// Returns *ast_domain.TemplateNode which holds the wrapper fragment.
func (walk *hoistWalk) split(node *ast_domain.TemplateNode) *ast_domain.TemplateNode {
	body := walk.alloc.Node(node)
	body.IsHoisted = true
	wrapper := walk.alloc.EmptyNode()
	wrapper.NodeType = ast_domain.NodeFragment
	wrapper.Key = node.Key
	wrapper.Location = node.Location
	wrapper.NodeRange = node.NodeRange
	wrapper.OpeningTagRange = node.OpeningTagRange
	wrapper.ClosingTagRange = node.ClosingTagRange
	if node.GoAnnotations != nil {
		annotation := walk.alloc.Annotation(node.GoAnnotations)
		annotation.OriginalPackageAlias = nil
		annotation.PartialInfo = nil
		wrapper.GoAnnotations = annotation
	}
	for _, kind := range structuralDirectives {
		if directive := node.GetDirective(kind); directive != nil {
			wrapper.SetDirective(kind, directive)
			body.SetDirective(kind, nil)
		}
	}
	wrapper.Children = walk.alloc.ChildSlice(1)
	wrapper.Children[0] = body
	return wrapper
}

// recordRemark emits an opt-in remark when a node is hoisted.
//
// Takes node (*ast_domain.TemplateNode) which is the hoisted node.
// Takes code (string) which is the machine-readable remark code.
// Takes detail (string) which is the human-readable detail.
func (walk *hoistWalk) recordRemark(node *ast_domain.TemplateNode, code, detail string) {
	addNodeRemark(walk.remarks, midend_dto.PassHoistStaticSubtrees, midend_dto.RemarkApplied, node, code, detail)
}

// CountHoistStaticSubtrees bounds copies allocated by HoistStaticSubtrees under root.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes root (*ast_domain.TemplateNode) which is a root of the template.
//
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func CountHoistStaticSubtrees(bounds *SlabBounds, root *ast_domain.TemplateNode) error {
	_, err := countHoistRecursive(bounds, root, 0)
	return err
}

// HoistStaticSubtrees marks request-independent subtrees with IsHoisted = true for
// package-level reuse, wrapping static loop and conditional bodies so their structural
// directives stay outside the hoisted node.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes alloc (NodeAllocator) which supplies copy-on-write storage.
// Takes remarks (*midend_dto.RemarkSink) which collects optional remarks.
//
// Returns PassOutcome which summarises hoisted nodes.
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func HoistStaticSubtrees(
	template *ast_domain.TemplateAST,
	alloc NodeAllocator,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	if template == nil || len(template.RootNodes) == 0 {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, nil
	}
	walk := &hoistWalk{
		alloc:   alloc,
		remarks: remarks,
		marked:  0,
	}
	for index, root := range template.RootNodes {
		hoisted, err := walk.rewriteNode(root, 0)
		if err != nil {
			return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
		}
		template.RootNodes[index] = hoisted
	}
	return PassOutcome{
		Rewrites: walk.marked,
		Refused:  0,
		Changed:  walk.marked > 0,
	}, nil
}

// countHoistRecursive bounds copies allocated by hoisting under node.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes node (*ast_domain.TemplateNode) which is the subtree root.
// Takes depth (int) which is node's nesting depth.
//
// Returns bool which is true when hoisting changes the subtree.
// Returns error when depth exceeds ast_domain.MaxCloneDepth.
func countHoistRecursive(bounds *SlabBounds, node *ast_domain.TemplateNode, depth int) (bool, error) {
	if node == nil {
		return false, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return false, fmt.Errorf("counting hoist %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	switch decideHoist(node) {
	case hoistKeep:
		return false, nil
	case hoistMark:
		bounds.Nodes++
		return true, nil
	case hoistSplit:
		bounds.Nodes += 2
		bounds.Children++
		bounds.Annotations++
		return true, nil
	case hoistDescend:
	}
	changed := false
	for _, child := range node.Children {
		childChanged, err := countHoistRecursive(bounds, child, depth+1)
		if err != nil {
			return false, err
		}
		if childChanged {
			changed = true
		}
	}
	if changed {
		bounds.Nodes++
		bounds.Children += len(node.Children)
	}
	return changed, nil
}

// decideHoist classifies a node for static hoisting.
//
// Takes node (*ast_domain.TemplateNode) which is the node to classify.
//
// Returns hoistDecision guiding the hoist walk.
func decideHoist(node *ast_domain.TemplateNode) hoistDecision {
	switch {
	case node.IsHoisted || node.TagName == analysis.ContentTagName || isHoistWrapper(node):
		return hoistKeep
	case node.GetDirective(ast_domain.DirectiveFor) != nil:
		if loopBodyIsStatic(node) {
			return hoistSplit
		}
		return hoistDescend
	case analysis.IsConditionalNode(node):
		if isStaticBody(node) {
			return hoistSplit
		}
		return hoistDescend
	case isStaticNode(node):
		return hoistMark
	}
	return hoistDescend
}

// isHoistWrapper reports whether node is already a hoist wrapper fragment.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true for a single-child hoisted wrapper fragment.
func isHoistWrapper(node *ast_domain.TemplateNode) bool {
	return node.NodeType == ast_domain.NodeFragment && len(node.Children) == 1 && node.Children[0] != nil && node.Children[0].IsHoisted
}

// isStaticNode reports whether node renders identically on every request.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true when node is static without srcset variants.
func isStaticNode(node *ast_domain.TemplateNode) bool {
	return node.GoAnnotations != nil && node.GoAnnotations.IsStatic && len(node.GoAnnotations.Srcset) == 0
}

// isStaticBody reports whether node and all its children are static once structural
// directives are lifted onto a wrapper.
//
// Takes node (*ast_domain.TemplateNode) which is the branch or loop node.
//
// Returns bool which is true when the body can be hoisted.
func isStaticBody(node *ast_domain.TemplateNode) bool {
	if node.GoAnnotations == nil || !node.GoAnnotations.IsStructurallyStatic || len(node.GoAnnotations.Srcset) > 0 {
		return false
	}
	return !slices.ContainsFunc(node.Children, func(child *ast_domain.TemplateNode) bool {
		return child == nil || child.GoAnnotations == nil || !child.GoAnnotations.IsStatic
	})
}

// loopBodyIsStatic reports whether a p-for node's body is static and references none of
// its loop variables.
//
// Takes node (*ast_domain.TemplateNode) which carries p-for.
//
// Returns bool which is true when the loop body can be hoisted.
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

// loopVariableNames collects the item and index variable names declared by forExpression.
//
// Takes forExpression (*ast_domain.ForInExpression) which is the loop header.
//
// Returns []string which holds the declared loop variable names.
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
