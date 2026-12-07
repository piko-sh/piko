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

package midend_domain

import (
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/passes"
)

const (
	// minimumSlabChunk is the smallest chunk a slab grows by when an estimated bound is
	// exceeded.
	minimumSlabChunk = 8
)

var (
	_ passes.NodeAllocator = (*Slabs)(nil)
)

// Slabs allocates contiguous copy-on-write storage for one midend compilation. Every
// returned slice has capacity equal to its length so callers appending cannot overwrite
// adjacent slab entries.
type Slabs struct {
	// nodes holds copied TemplateNode values.
	nodes []ast_domain.TemplateNode

	// children holds copied child pointer slices.
	children []*ast_domain.TemplateNode

	// attributes holds materialised HTMLAttribute slices.
	attributes []ast_domain.HTMLAttribute

	// annotations holds copied GoGeneratorAnnotation values.
	annotations []ast_domain.GoGeneratorAnnotation
}

// NewSlabs allocates fresh slabs pre-sized to bounds.
//
// Takes bounds (passes.SlabBounds) which holds the estimated upper bounds.
//
// Returns *Slabs which is ready for copy-on-write pass allocations.
func NewSlabs(bounds passes.SlabBounds) *Slabs {
	return &Slabs{
		nodes:       make([]ast_domain.TemplateNode, 0, max(bounds.Nodes, 0)),
		children:    make([]*ast_domain.TemplateNode, 0, max(bounds.Children, 0)),
		attributes:  make([]ast_domain.HTMLAttribute, 0, max(bounds.Attributes, 0)),
		annotations: make([]ast_domain.GoGeneratorAnnotation, 0, max(bounds.Annotations, 0)),
	}
}

// Node returns a shallow copy of original stored in the node slab.
//
// Takes original (*ast_domain.TemplateNode) which is the node to copy.
//
// Returns *ast_domain.TemplateNode which points to the slab-backed copy.
func (slab *Slabs) Node(original *ast_domain.TemplateNode) *ast_domain.TemplateNode {
	if len(slab.nodes) == cap(slab.nodes) {
		slab.nodes = make([]ast_domain.TemplateNode, 0, max(cap(slab.nodes), minimumSlabChunk))
	}
	slab.nodes = append(slab.nodes, *original)
	return &slab.nodes[len(slab.nodes)-1]
}

// EmptyNode returns a zeroed TemplateNode stored in the node slab.
//
// Returns *ast_domain.TemplateNode which has all fields zeroed.
func (slab *Slabs) EmptyNode() *ast_domain.TemplateNode {
	return slab.Node(&ast_domain.TemplateNode{})
}

// Annotation returns a shallow copy of original stored in the annotation slab.
//
// Takes original (*ast_domain.GoGeneratorAnnotation) which is the annotation to copy.
//
// Returns *ast_domain.GoGeneratorAnnotation which points to the slab-backed copy.
func (slab *Slabs) Annotation(original *ast_domain.GoGeneratorAnnotation) *ast_domain.GoGeneratorAnnotation {
	if len(slab.annotations) == cap(slab.annotations) {
		slab.annotations = make([]ast_domain.GoGeneratorAnnotation, 0, max(cap(slab.annotations), minimumSlabChunk))
	}
	slab.annotations = append(slab.annotations, *original)
	return &slab.annotations[len(slab.annotations)-1]
}

// ChildSlice returns a zeroed child slice of length slots with capacity equal to length.
//
// Takes length (int) which is the required number of child slots.
//
// Returns []*ast_domain.TemplateNode which is backed by the children slab.
func (slab *Slabs) ChildSlice(length int) []*ast_domain.TemplateNode {
	if length <= 0 {
		return nil
	}
	if cap(slab.children)-len(slab.children) < length {
		slab.children = make([]*ast_domain.TemplateNode, 0, max(cap(slab.children), length, minimumSlabChunk))
	}
	start := len(slab.children)
	slab.children = slab.children[:start+length]
	return slab.children[start : start+length : start+length]
}

// AttributeSlice returns a zeroed attribute slice of length slots with capacity equal to
// length.
//
// Takes length (int) which is the required number of attribute slots.
//
// Returns []ast_domain.HTMLAttribute which is backed by the attributes slab.
func (slab *Slabs) AttributeSlice(length int) []ast_domain.HTMLAttribute {
	if length <= 0 {
		return nil
	}
	if cap(slab.attributes)-len(slab.attributes) < length {
		slab.attributes = make([]ast_domain.HTMLAttribute, 0, max(cap(slab.attributes), length, minimumSlabChunk))
	}
	start := len(slab.attributes)
	slab.attributes = slab.attributes[:start+length]
	return slab.attributes[start : start+length : start+length]
}
