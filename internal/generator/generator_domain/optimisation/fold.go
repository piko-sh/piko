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
	"fmt"
	"slices"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
)

// objectFold selects a writer expression and defines how to fold it.
type objectFold struct {
	// slot returns the node's writer expression slot, or nil when the node has none.
	slot func(node *ast_domain.TemplateNode) *ast_domain.Expression

	// form folds a writer's static value and dynamic expression when possible.
	//
	// A nil result leaves the writer unchanged. The refusal flag marks objects that require
	// a runtime merge.
	form func(static string, dynamic ast_domain.Expression) (folded ast_domain.Expression, refused bool)

	// attribute is the name of the dynamic attribute the writer reads otherwise.
	attribute string

	// directive is the directive whose expression the writer reads before any dynamic
	// attribute.
	directive ast_domain.DirectiveType
}

// foldWalk is the state of one fold row's walk.
type foldWalk struct {
	// slabs hands out the copies.
	slabs *slabs

	// fold is the row's view of a node.
	fold objectFold

	// folded counts the nodes folded.
	folded int

	// refused counts the candidates left to the runtime merge.
	refused int
}

// runFold rewrites eligible writer expressions and counts refusals.
//
// It copies changed nodes and their ancestors while sharing unchanged nodes read-only.
// Marked subtrees and piko:content children have no emitted writers to fold.
//
// Takes unit (*unit) which holds the copy to rewrite.
// Takes row (PassName) which is the row being applied.
// Takes fold (objectFold) which is the row's view of a node.
//
// Returns int which is the number of nodes folded.
// Returns error when the template is deeper than ast_domain.MaxCloneDepth.
func runFold(unit *unit, row PassName, fold objectFold) (int, error) {
	walk := &foldWalk{slabs: unit.slabs, fold: fold, folded: 0, refused: 0}
	for index, root := range unit.template.RootNodes {
		folded, err := walk.node(root, 0)
		if err != nil {
			return 0, err
		}
		unit.template.RootNodes[index] = folded
	}
	unit.report.Refused[row] = walk.refused
	return walk.folded, nil
}

// node applies the fold row to one node and its subtree.
//
// Takes node (*ast_domain.TemplateNode) which is the node, shared or a copy.
// Takes depth (int) which is its depth below the template root.
//
// Returns *ast_domain.TemplateNode which is node itself when nothing in its subtree is
// folded, or its copy.
// Returns error when the subtree is deeper than ast_domain.MaxCloneDepth.
func (walk *foldWalk) node(node *ast_domain.TemplateNode, depth int) (*ast_domain.TemplateNode, error) {
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("folding a node %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	if node.IsHoisted || node.TagName == contentTagName {
		return node, nil
	}
	fresh, err := walk.children(node, depth)
	if err != nil {
		return nil, err
	}
	form, refused := walk.fold.of(node)
	if refused {
		walk.refused++
	}
	if fresh == nil && form == nil {
		return node, nil
	}
	copied := walk.slabs.node(node)
	if fresh != nil {
		copied.Children = fresh
	}
	if form != nil {
		walk.folded++
		replaceWriterExpression(copied, walk.fold.directive, walk.fold.attribute, form)
	}
	return copied, nil
}

// children applies the fold row to the children of a node.
//
// Takes node (*ast_domain.TemplateNode) which is the parent.
// Takes depth (int) which is the parent's depth below the template root.
//
// Returns []*ast_domain.TemplateNode which is a fresh children slice from the slabs, or
// nil when no child changes.
// Returns error when a subtree is deeper than ast_domain.MaxCloneDepth.
func (walk *foldWalk) children(node *ast_domain.TemplateNode, depth int) ([]*ast_domain.TemplateNode, error) {
	var fresh []*ast_domain.TemplateNode
	for index, child := range node.Children {
		folded, err := walk.node(child, depth+1)
		if err != nil {
			return nil, err
		}
		if folded == child && fresh == nil {
			continue
		}
		if fresh == nil {
			fresh = walk.slabs.childSlice(len(node.Children))
			copy(fresh, node.Children[:index])
		}
		fresh[index] = folded
	}
	return fresh, nil
}

// of returns the folded form of a node's writer expression.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
//
// Returns ast_domain.Expression which is the folded form, or nil when the node's writer
// does not fold.
// Returns bool which is true for a candidate the row leaves to the runtime merge.
func (fold objectFold) of(node *ast_domain.TemplateNode) (ast_domain.Expression, bool) {
	slot := fold.slot(node)
	if slot == nil {
		return nil, false
	}
	static, dynamic := "", *slot
	if merge, ok := dynamic.(*StaticMerge); ok {
		static, dynamic = merge.Static, merge.Dynamic
	}
	if dynamic == nil {
		return nil, false
	}
	return fold.form(static, dynamic)
}

// countFold adds what a fold row copies in a subtree to the bounds, so the slabs hold the
// row's copies without growing.
//
// Takes node (*ast_domain.TemplateNode) which is the subtree root.
// Takes fold (objectFold) which is the row's view of a node.
//
// Returns bool which is true when the row changes the subtree.
func (bounds *slabBounds) countFold(node *ast_domain.TemplateNode, fold objectFold) bool {
	if node.TagName == contentTagName {
		return false
	}
	changed := false
	for _, child := range node.Children {
		if bounds.countFold(child, fold) {
			changed = true
		}
	}
	if form, _ := fold.of(node); form != nil {
		changed = true
	}
	if changed {
		bounds.nodes++
		bounds.children += len(node.Children)
	}
	return changed
}

// replaceWriterExpression copies the directive or dynamic attribute holding the writer
// expression before replacing it.
//
// Takes node (*ast_domain.TemplateNode) which is a stage copy whose writer reads the
// directive or the dynamic attribute.
// Takes kind (ast_domain.DirectiveType) which is the writer's directive.
// Takes name (string) which is the writer's dynamic attribute name, matched without case.
// Takes expression (ast_domain.Expression) which replaces the writer's expression.
func replaceWriterExpression(node *ast_domain.TemplateNode, kind ast_domain.DirectiveType, name string, expression ast_domain.Expression) {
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
	attributes[index].Expression = expression
	node.SetDynamicAttributes(attributes)
}
