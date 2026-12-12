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
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

// SlabBounds holds upper bounds of the node, child slice, attribute and annotation copies
// required by one compilation run.
type SlabBounds struct {
	// Nodes bounds the number of copied TemplateNode values.
	Nodes int

	// Children bounds the total length of copied child pointer slices.
	Children int

	// Attributes bounds the total length of copied HTMLAttribute slices.
	Attributes int

	// Annotations bounds the number of copied GoGeneratorAnnotation values.
	Annotations int
}

// PassOutcome summarises what a single AST rewrite pass changed.
type PassOutcome struct {
	// Rewrites counts nodes or subtrees rewritten by the pass.
	Rewrites int

	// Refused counts eligible candidates left unchanged because a precondition failed.
	Refused int

	// Changed reports whether the template AST was modified.
	Changed bool
}

// rewriteChildren applies a copy-on-write child rewrite to node.Children.
//
// Takes alloc (NodeAllocator) which supplies fresh child slices.
// Takes node (*ast_domain.TemplateNode) which is the parent node.
// Takes depth (int) which is node's depth below the template root.
// Takes rewrite (func(child *ast_domain.TemplateNode, depth int)
// (*ast_domain.TemplateNode, error)) which rewrites one child and returns it unchanged
// when unaffected.
//
// Returns []*ast_domain.TemplateNode which holds a fresh slice from alloc, or nil when no
// child changed.
// Returns error when rewriting any child fails.
func rewriteChildren(
	alloc NodeAllocator,
	node *ast_domain.TemplateNode,
	depth int,
	rewrite func(child *ast_domain.TemplateNode, depth int) (*ast_domain.TemplateNode, error),
) ([]*ast_domain.TemplateNode, error) {
	var fresh []*ast_domain.TemplateNode
	for index, child := range node.Children {
		rewritten, err := rewrite(child, depth+1)
		if err != nil {
			return nil, err
		}
		if rewritten == child && fresh == nil {
			continue
		}
		if fresh == nil {
			fresh = alloc.ChildSlice(len(node.Children))
			copy(fresh, node.Children[:index])
		}
		fresh[index] = rewritten
	}
	return fresh, nil
}

// syntheticAttribute builds an HTMLAttribute synthesised by a midend pass with zero
// source positions.
//
// Takes name (string) which is the attribute name.
// Takes value (string) which is the attribute value.
//
// Returns ast_domain.HTMLAttribute which holds name and value.
func syntheticAttribute(name, value string) ast_domain.HTMLAttribute {
	return ast_domain.HTMLAttribute{
		Name:           name,
		Value:          value,
		Location:       ast_domain.Location{},
		NameLocation:   ast_domain.Location{},
		AttributeRange: ast_domain.Range{},
	}
}

// addNodeRemark records an opt-in remark anchored at node's source position when remarks
// is enabled.
//
// Takes remarks (*midend_dto.RemarkSink) which collects remarks.
// Takes passID (midend_dto.PassID) which identifies the emitting pass.
// Takes kind (midend_dto.RemarkKind) which classifies the remark outcome.
// Takes node (*ast_domain.TemplateNode) which supplies source coordinates.
// Takes code (string) which is the machine-readable remark code.
// Takes detail (string) which is the human-readable remark detail.
func addNodeRemark(
	remarks *midend_dto.RemarkSink,
	passID midend_dto.PassID,
	kind midend_dto.RemarkKind,
	node *ast_domain.TemplateNode,
	code, detail string,
) {
	if !remarks.Enabled() {
		return
	}
	line, column := 0, 0
	if node != nil {
		line = int(node.Location.Line)
		column = int(node.Location.Column)
	}
	remarks.Add(midend_dto.Remark{
		Pass:       passID,
		Code:       code,
		SourcePath: "",
		Detail:     detail,
		Line:       line,
		Column:     column,
		Kind:       kind,
	})
}
