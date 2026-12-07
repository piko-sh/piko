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
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

// objectFold selects a writer expression slot and defines how to fold it.
type objectFold struct {
	// slot returns the node's writer expression slot, or nil.
	//
	// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
	//
	// Returns *ast_domain.Expression which points to the writer expression, or is nil when
	// absent.
	slot func(node *ast_domain.TemplateNode) *ast_domain.Expression

	// form folds static and dynamic parts into a folded expression, or returns nil with
	// refused set when runtime merging must be retained.
	//
	// Takes static (string) which supplies the static attribute value.
	// Takes dynamic (ast_domain.Expression) which supplies the dynamic attribute expression.
	//
	// Returns folded (ast_domain.Expression) which contains the folded expression, or nil
	// when no fold applies.
	// Returns refused (bool) which reports whether an eligible fold was refused.
	form func(static string, dynamic ast_domain.Expression) (folded ast_domain.Expression, refused bool)

	// passID identifies the pass for opt-in remark reporting.
	passID midend_dto.PassID

	// attribute names the fallback dynamic attribute.
	attribute string

	// directive names the primary directive carrying the writer expression.
	directive ast_domain.DirectiveType
}

// of computes the folded form of node's writer expression.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns ast_domain.Expression which holds the folded form, or nil.
// Returns bool which is true when an otherwise eligible object was refused.
func (fold objectFold) of(node *ast_domain.TemplateNode) (ast_domain.Expression, bool) {
	slot := fold.slot(node)
	if slot == nil {
		return nil, false
	}
	static, dynamic := "", *slot
	if merge, ok := dynamic.(*midend_dto.StaticMerge); ok {
		static, dynamic = merge.Static, merge.Dynamic
	}
	if dynamic == nil {
		return nil, false
	}
	return fold.form(static, dynamic)
}

// foldWalk holds state for one object-folding pass.
type foldWalk struct {
	// alloc supplies copy-on-write node and slice storage.
	alloc NodeAllocator

	// remarks collects optional compiler remarks.
	remarks *midend_dto.RemarkSink

	// fold defines which writer slot to fold and how.
	fold objectFold

	// folded counts folded nodes.
	folded int

	// refused counts candidates left to runtime merge.
	refused int
}

// rewriteNode folds eligible writer expressions under node via copy-on-write.
//
// Takes node (*ast_domain.TemplateNode) which is the current node.
// Takes depth (int) which is node's nesting depth.
//
// Returns *ast_domain.TemplateNode which is node unchanged or a copy.
// Returns error when depth exceeds ast_domain.MaxCloneDepth.
func (walk *foldWalk) rewriteNode(node *ast_domain.TemplateNode, depth int) (*ast_domain.TemplateNode, error) {
	if node == nil {
		return nil, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("folding a node %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	if node.IsHoisted || node.TagName == analysis.ContentTagName {
		return node, nil
	}
	fresh, err := rewriteChildren(walk.alloc, node, depth, walk.rewriteNode)
	if err != nil {
		return nil, err
	}
	form, refused := walk.fold.of(node)
	if refused {
		walk.refused++
		walk.recordRemark(node, midend_dto.RemarkMissed, "fold-refused", "left object literal to runtime merge")
	}
	if fresh == nil && form == nil {
		return node, nil
	}
	copied := walk.alloc.Node(node)
	if fresh != nil {
		copied.Children = fresh
	}
	if form != nil {
		walk.folded++
		replaceWriterExpression(copied, walk.fold.directive, walk.fold.attribute, form)
		walk.recordRemark(node, midend_dto.RemarkApplied, "folded-object", "folded object literal at build time")
	}
	return copied, nil
}

// recordRemark emits an opt-in remark for a folded or refused candidate.
//
// Takes node (*ast_domain.TemplateNode) which is the node being processed.
// Takes kind (midend_dto.RemarkKind) which classifies the outcome.
// Takes code (string) which is the machine-readable remark code.
// Takes detail (string) which is the human-readable remark message.
func (walk *foldWalk) recordRemark(node *ast_domain.TemplateNode, kind midend_dto.RemarkKind, code, detail string) {
	addNodeRemark(walk.remarks, walk.fold.passID, kind, node, code, detail)
}

// runFold applies fold across every root of template via copy-on-write.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes alloc (NodeAllocator) which supplies copy-on-write storage.
// Takes fold (objectFold) which defines the fold operation.
// Takes remarks (*midend_dto.RemarkSink) which collects optional remarks.
//
// Returns PassOutcome which summarises folded and refused nodes.
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func runFold(
	template *ast_domain.TemplateAST,
	alloc NodeAllocator,
	fold objectFold,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	if template == nil || len(template.RootNodes) == 0 {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, nil
	}
	walk := &foldWalk{
		alloc:   alloc,
		remarks: remarks,
		fold:    fold,
		folded:  0,
		refused: 0,
	}
	for index, root := range template.RootNodes {
		folded, err := walk.rewriteNode(root, 0)
		if err != nil {
			return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
		}
		template.RootNodes[index] = folded
	}
	return PassOutcome{
		Rewrites: walk.folded,
		Refused:  walk.refused,
		Changed:  walk.folded > 0,
	}, nil
}

// countFoldRecursive bounds slab copies allocated by fold under node.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes node (*ast_domain.TemplateNode) which is the subtree root.
// Takes fold (objectFold) which defines the fold operation.
// Takes depth (int) which is node's nesting depth.
//
// Returns bool which is true when fold changes any node in the subtree.
// Returns error when depth exceeds ast_domain.MaxCloneDepth.
func countFoldRecursive(bounds *SlabBounds, node *ast_domain.TemplateNode, fold objectFold, depth int) (bool, error) {
	if node == nil || node.TagName == analysis.ContentTagName {
		return false, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return false, fmt.Errorf("counting fold %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	changed := false
	for _, child := range node.Children {
		childChanged, err := countFoldRecursive(bounds, child, fold, depth+1)
		if err != nil {
			return false, err
		}
		if childChanged {
			changed = true
		}
	}
	if form, _ := fold.of(node); form != nil {
		changed = true
	}
	if changed {
		bounds.Nodes++
		bounds.Children += len(node.Children)
	}
	return changed, nil
}

// replaceWriterExpression copies the directive or dynamic attribute carrying a writer
// expression on node before replacing its expression.
//
// Takes node (*ast_domain.TemplateNode) which is an already copied node.
// Takes kind (ast_domain.DirectiveType) which is the writer's directive kind.
// Takes name (string) which is the writer's dynamic attribute name.
// Takes expression (ast_domain.Expression) which replaces the slot expression.
func replaceWriterExpression(
	node *ast_domain.TemplateNode,
	kind ast_domain.DirectiveType,
	name string,
	expression ast_domain.Expression,
) {
	if directive := node.GetDirective(kind); directive != nil && directive.Expression != nil {
		replaced := *directive
		replaced.Expression = expression
		node.SetDirective(kind, &replaced)
		return
	}
	attributes := slices.Clone(node.DynamicAttributes())
	index := slices.IndexFunc(attributes, func(attribute ast_domain.DynamicAttribute) bool {
		return strings.EqualFold(attribute.Name, name)
	})
	if index >= 0 {
		attributes[index].Expression = expression
		node.SetDynamicAttributes(attributes)
	}
}
