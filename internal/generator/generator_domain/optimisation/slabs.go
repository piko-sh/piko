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
	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// minimumSlabChunk is the smallest chunk a slab grows by when a bound was too small.
	minimumSlabChunk = 8
)

// slabBounds holds upper bounds of what one stage run copies.
type slabBounds struct {
	// nodes bounds the number of node copies.
	nodes int

	// children bounds the number of children slots of the copies.
	children int

	// attributes bounds the number of materialised attributes.
	attributes int

	// annotations bounds the number of annotation copies.
	annotations int
}

// slabs allocates storage for one optimisation run. Returned slices have capacity equal
// to length so appending cannot overwrite adjacent storage.
type slabs struct {
	// nodes holds the node copies.
	nodes []ast_domain.TemplateNode

	// children holds the children slots of the copies.
	children []*ast_domain.TemplateNode

	// attributes holds the materialised attributes.
	attributes []ast_domain.HTMLAttribute

	// annotations holds the annotation copies of the hoist row's wrappers.
	annotations []ast_domain.GoGeneratorAnnotation
}

// newSlabs allocates the slabs for the counted bounds.
//
// Takes bounds (slabBounds) which holds the counted bounds.
//
// Returns *slabs which is empty, with the bounds as capacity.
func newSlabs(bounds slabBounds) *slabs {
	return &slabs{
		nodes:       make([]ast_domain.TemplateNode, 0, bounds.nodes),
		children:    make([]*ast_domain.TemplateNode, 0, bounds.children),
		attributes:  make([]ast_domain.HTMLAttribute, 0, bounds.attributes),
		annotations: make([]ast_domain.GoGeneratorAnnotation, 0, bounds.annotations),
	}
}

// node returns a copy of a node held in the slab.
//
// Takes original (*ast_domain.TemplateNode) which is the node to copy.
//
// Returns *ast_domain.TemplateNode which is the copy.
func (slab *slabs) node(original *ast_domain.TemplateNode) *ast_domain.TemplateNode {
	if len(slab.nodes) == cap(slab.nodes) {
		slab.nodes = make([]ast_domain.TemplateNode, 0, max(cap(slab.nodes), minimumSlabChunk))
	}
	slab.nodes = append(slab.nodes, *original)
	return &slab.nodes[len(slab.nodes)-1]
}

// emptyNode returns an empty node held in the slab.
//
// Returns *ast_domain.TemplateNode which has every field unset.
func (slab *slabs) emptyNode() *ast_domain.TemplateNode {
	return slab.node(&ast_domain.TemplateNode{})
}

// annotation returns a copy of an annotation held in the slab.
//
// Takes original (*ast_domain.GoGeneratorAnnotation) which is the annotation to copy. The
// copy shares everything it points to with the original.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the copy.
func (slab *slabs) annotation(original *ast_domain.GoGeneratorAnnotation) *ast_domain.GoGeneratorAnnotation {
	if len(slab.annotations) == cap(slab.annotations) {
		slab.annotations = make([]ast_domain.GoGeneratorAnnotation, 0, max(cap(slab.annotations), minimumSlabChunk))
	}
	slab.annotations = append(slab.annotations, *original)
	return &slab.annotations[len(slab.annotations)-1]
}

// childSlice returns a zeroed children slice of a length from the slab.
//
// Takes length (int) which is the number of children.
//
// Returns []*ast_domain.TemplateNode which has that length and capacity.
func (slab *slabs) childSlice(length int) []*ast_domain.TemplateNode {
	if cap(slab.children)-len(slab.children) < length {
		slab.children = make([]*ast_domain.TemplateNode, 0, max(cap(slab.children), length, minimumSlabChunk))
	}
	start := len(slab.children)
	slab.children = slab.children[:start+length]
	return slab.children[start : start+length : start+length]
}

// attributeSlice returns a zeroed attribute slice of a length from the slab.
//
// Takes length (int) which is the number of attributes.
//
// Returns []ast_domain.HTMLAttribute which has that length and capacity.
func (slab *slabs) attributeSlice(length int) []ast_domain.HTMLAttribute {
	if cap(slab.attributes)-len(slab.attributes) < length {
		slab.attributes = make([]ast_domain.HTMLAttribute, 0, max(cap(slab.attributes), length, minimumSlabChunk))
	}
	start := len(slab.attributes)
	slab.attributes = slab.attributes[:start+length]
	return slab.attributes[start : start+length : start+length]
}
