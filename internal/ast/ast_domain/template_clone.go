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

package ast_domain

import (
	"errors"
	"fmt"
	"slices"
)

var (
	// ErrCloneDepthExceeded identifies a tree too deep to clone without sharing nodes.
	ErrCloneDepthExceeded = errors.New("template is deeper than the maximum clone depth")
)

// Clone makes a shallow copy of the node.
//
// Returns *TemplateNode which is a shallow copy of the receiver.
func (n *TemplateNode) Clone() *TemplateNode {
	if n == nil {
		return nil
	}

	var clone *TemplateNode
	if n.extras == nil {
		clone = new(TemplateNode)
	} else {
		clone = newNodeWithExtras()
		*clone.extras = n.extras.clone()
	}
	*clone = TemplateNode{
		Key:                cloneExpression(n.Key),
		GoAnnotations:      cloneGoAnnotations(n.GoAnnotations),
		RuntimeAnnotations: nil,
		AttributeWriters:   cloneDirectWriterSlice(n.AttributeWriters),
		TextContentWriter:  n.TextContentWriter.Clone(),
		TagName:            n.TagName,
		TextContent:        n.TextContent,
		InnerHTML:          n.InnerHTML,
		PrerenderedHTML:    n.PrerenderedHTML,
		Children:           nil,
		Attributes:         cloneHTMLAttributes(n.Attributes),
		Location:           n.Location,
		NodeRange:          n.NodeRange,
		OpeningTagRange:    n.OpeningTagRange,
		ClosingTagRange:    n.ClosingTagRange,
		NodeType:           n.NodeType,
		PreferredFormat:    n.PreferredFormat,
		IsPooled:           false,
		IsContentEditable:  n.IsContentEditable,
		PreserveWhitespace: n.PreserveWhitespace,
		IsHoisted:          n.IsHoisted,
		directives:         cloneDirectiveSlots(n.directives),
		extras:             clone.extras,
	}
	return clone
}

// CloneIfHoisted returns a node that is safe to mutate, copying it when it is a hoisted
// node shared between renders.
//
// Takes node (*TemplateNode) which may be nil or a shared hoisted node.
//
// Returns *TemplateNode which is node itself when it is nil or not hoisted. A hoisted copy
// has its own child slice but shares the child nodes.
func CloneIfHoisted(node *TemplateNode) *TemplateNode {
	if node == nil || !node.IsHoisted {
		return node
	}
	clone := node.Clone()
	clone.IsHoisted = false
	clone.Children = slices.Clone(node.Children)
	clone.PrerenderedHTML = slices.Clone(node.PrerenderedHTML)
	return clone
}

// DeepClone creates a full, deep copy of the TemplateNode and its entire subtree of
// children.
//
// Returns *TemplateNode which is a deep copy of the receiver.
func (n *TemplateNode) DeepClone() *TemplateNode {
	return n.deepCloneWithDepth(0)
}

// Reset clears all fields, making the node ready for reuse. When nodes are
// arena-allocated, the arena handles memory reuse.
func (n *TemplateNode) Reset() {
	n.resetPrimitiveFields()
	n.resetSliceFields()
	n.resetDirectiveFields()
	n.returnPooledResources()
}

// resetPrimitiveFields sets all basic fields back to their zero values.
func (n *TemplateNode) resetPrimitiveFields() {
	n.NodeType = 0
	n.TagName = ""
	n.TextContent = ""
	n.InnerHTML = ""
	n.PreferredFormat = FormatAuto
	n.IsPooled = false
	n.IsContentEditable = false
	n.PreserveWhitespace = false
	n.IsHoisted = false
}

// resetSliceFields clears the node's slices and drops its rarely set fields.
func (n *TemplateNode) resetSliceFields() {
	n.Attributes = nil
	n.Children = nil
	n.PrerenderedHTML = nil
	n.extras = nil
}

// resetDirectiveFields clears all directive and annotation fields to nil.
func (n *TemplateNode) resetDirectiveFields() {
	n.directives = nil
	n.Key = nil
	n.GoAnnotations = nil
}

// returnPooledResources returns runtime resources to their pools for reuse.
func (n *TemplateNode) returnPooledResources() {
	if n.RuntimeAnnotations != nil {
		PutRuntimeAnnotation(n.RuntimeAnnotations)
		n.RuntimeAnnotations = nil
	}
	n.AttributeWriters = nil
	if n.TextContentWriter != nil {
		PutDirectWriter(n.TextContentWriter)
		n.TextContentWriter = nil
	}
}

// Clone creates a shallow copy of the TextPart.
//
// Returns TextPart which is a shallow copy of the receiver.
func (tp *TextPart) Clone() TextPart {
	clone := *tp
	if tp.GoAnnotations != nil {
		clone.GoAnnotations = tp.GoAnnotations.Clone()
	}
	if tp.Expression != nil {
		clone.Expression = tp.Expression.Clone()
	}
	return clone
}

// Clone creates a shallow copy of the DynamicAttribute.
//
// Returns DynamicAttribute which is a shallow copy of the receiver.
func (da *DynamicAttribute) Clone() DynamicAttribute {
	clone := *da
	if da.GoAnnotations != nil {
		clone.GoAnnotations = da.GoAnnotations.Clone()
	}
	if da.Expression != nil {
		clone.Expression = da.Expression.Clone()
	}
	return clone
}

// Clone creates a shallow copy of the Directive.
//
// Returns Directive which is a shallow copy of the receiver.
func (d *Directive) Clone() Directive {
	clone := *d
	if d.GoAnnotations != nil {
		clone.GoAnnotations = d.GoAnnotations.Clone()
	}
	if d.ChainKey != nil {
		clone.ChainKey = d.ChainKey.Clone()
	}
	if d.Expression != nil {
		clone.Expression = d.Expression.Clone()
	}
	return clone
}

// Clone creates a deep copy of the PropValue.
//
// Deep cloning the Expression is critical for correct code generation when the same
// partial invocation is processed in different contexts (e.g., SSR inlining). Each
// context may set different BaseCodeGenVarName annotations on the expressions, and
// without deep cloning, these mutations would be shared and cause incorrect code.
//
// Returns PropValue which is a deep copy of the receiver.
func (pv *PropValue) Clone() PropValue {
	var clonedExpr Expression
	if pv.Expression != nil {
		clonedExpr = pv.Expression.Clone()
	}
	return PropValue{
		Expression:        clonedExpr,
		Location:          pv.Location,
		NameLocation:      pv.NameLocation,
		InvokerAnnotation: pv.InvokerAnnotation.Clone(),
		GoFieldName:       pv.GoFieldName,
		IsLoopDependent:   pv.IsLoopDependent,
	}
}

// GetGoAnnotation returns the code generation annotation for this prop value.
//
// Returns *GoGeneratorAnnotation which is the annotation for code generation.
func (pv *PropValue) GetGoAnnotation() *GoGeneratorAnnotation {
	return pv.InvokerAnnotation
}

// SetGoAnnotation sets the code generation annotation for this prop value.
//
// Takes ann (*GoGeneratorAnnotation) which specifies the annotation to use.
func (pv *PropValue) SetGoAnnotation(ann *GoGeneratorAnnotation) {
	pv.InvokerAnnotation = ann
}

// Clone creates a shallow copy of the TemplateAST.
//
// A template with a compiled DirectBody holds its body as code rather than nodes, so it
// cannot be copied.
//
// Returns *TemplateAST which is a shallow copy of the receiver, or nil for a nil
// receiver.
// Returns error which wraps ErrDirectBodyNotSerialisable when the template has a compiled
// DirectBody.
func (ast *TemplateAST) Clone() (*TemplateAST, error) {
	if ast == nil {
		return nil, nil
	}
	if ast.DirectBody != nil {
		return nil, fmt.Errorf("cloning template: %w", ErrDirectBodyNotSerialisable)
	}

	rootNodesCopy := make([]*TemplateNode, len(ast.RootNodes))
	copy(rootNodesCopy, ast.RootNodes)

	diagnosticsCopy := make([]*Diagnostic, len(ast.Diagnostics))
	copy(diagnosticsCopy, ast.Diagnostics)

	return &TemplateAST{
		SourcePath:        ast.SourcePath,
		ExpiresAtUnixNano: ast.ExpiresAtUnixNano,
		Metadata:          ast.Metadata,
		queryContext:      nil,
		RootNodes:         rootNodesCopy,
		Diagnostics:       diagnosticsCopy,
		SourceSize:        ast.SourceSize,
		DirectBody:        nil,
		releaseDirectBody: nil,
		heldResource:      nil,
		Tidied:            ast.Tidied,
		isPooled:          false,
		arena:             nil,
	}, nil
}

// DeepClone creates a full, deep copy of the TemplateAST and its entire node tree.
//
// The queryContext field is not cloned as it is runtime state. Nodes deeper than
// MaxCloneDepth are shared rather than copied; DeepCloneChecked rejects such trees.
//
// Returns *TemplateAST which is an independent copy with cloned nodes and diagnostics, or
// nil for a nil receiver.
// Returns error which wraps ErrDirectBodyNotSerialisable when the template has a compiled
// DirectBody.
func (ast *TemplateAST) DeepClone() (*TemplateAST, error) {
	if ast == nil {
		return nil, nil
	}
	if ast.DirectBody != nil {
		return nil, fmt.Errorf("deep cloning template: %w", ErrDirectBodyNotSerialisable)
	}

	diagnosticsCopy := make([]*Diagnostic, len(ast.Diagnostics))
	copy(diagnosticsCopy, ast.Diagnostics)

	return &TemplateAST{
		SourcePath:        ast.SourcePath,
		ExpiresAtUnixNano: ast.ExpiresAtUnixNano,
		Metadata:          ast.Metadata,
		queryContext:      nil,
		RootNodes:         DeepCloneSlice(ast.RootNodes),
		Diagnostics:       diagnosticsCopy,
		SourceSize:        ast.SourceSize,
		DirectBody:        nil,
		releaseDirectBody: nil,
		heldResource:      nil,
		Tidied:            ast.Tidied,
		isPooled:          false,
		arena:             nil,
	}, nil
}

// Clone creates a deep copy of the PartialInvocationInfo.
//
// Returns *PartialInvocationInfo which is the copied instance, or nil if the receiver is
// nil.
func (p *PartialInvocationInfo) Clone() *PartialInvocationInfo {
	if p == nil {
		return nil
	}

	clone := &PartialInvocationInfo{
		InvocationKey:        p.InvocationKey,
		PartialAlias:         p.PartialAlias,
		PartialPackageName:   p.PartialPackageName,
		RequestOverrides:     nil,
		PassedProps:          nil,
		InvokerPackageAlias:  p.InvokerPackageAlias,
		Location:             p.Location,
		InvokerInvocationKey: p.InvokerInvocationKey,
	}

	if p.RequestOverrides != nil {
		clone.RequestOverrides = make(map[string]PropValue, len(p.RequestOverrides))
		for k, v := range p.RequestOverrides {
			clone.RequestOverrides[k] = v.Clone()
		}
	}

	if p.PassedProps != nil {
		clone.PassedProps = make(map[string]PropValue, len(p.PassedProps))
		for k, v := range p.PassedProps {
			clone.PassedProps[k] = v.Clone()
		}
	}

	return clone
}

// DeepCloneChecked copies a template tree and rejects depths at which DeepClone would
// share nodes.
//
// Returns *TemplateAST which is an independent copy, or nil for a nil tree.
// Returns error when the tree is deeper than MaxCloneDepth, wrapping
// ErrCloneDepthExceeded, or when the template has a compiled DirectBody, wrapping
// ErrDirectBodyNotSerialisable.
func (ast *TemplateAST) DeepCloneChecked() (*TemplateAST, error) {
	if ast == nil {
		return nil, nil
	}
	if err := ast.RequireTree(); err != nil {
		return nil, err
	}
	for _, root := range ast.RootNodes {
		if err := checkCloneDepth(root, 0); err != nil {
			return nil, err
		}
	}
	return ast.DeepClone()
}

// checkCloneDepth reports whether a subtree fits within MaxCloneDepth.
//
// Takes node (*TemplateNode) which is the subtree root. An empty tree fits.
// Takes depth (int) which is the node's depth.
//
// Returns error which wraps ErrCloneDepthExceeded when a node lies below the bound.
func checkCloneDepth(node *TemplateNode, depth int) error {
	if node == nil {
		return nil
	}
	if depth > MaxCloneDepth {
		return fmt.Errorf("node at depth %d: %w", depth, ErrCloneDepthExceeded)
	}
	for _, child := range node.Children {
		if err := checkCloneDepth(child, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// deepCloneWithDepth creates a deep copy with depth tracking to prevent stack overflow.
//
// Takes depth (int) which tracks the current recursion level.
//
// Returns *TemplateNode which is the cloned node with all children copied.
func (n *TemplateNode) deepCloneWithDepth(depth int) *TemplateNode {
	if n == nil {
		return nil
	}

	if depth > MaxCloneDepth {
		return n.Clone()
	}

	clone := n.Clone()

	if len(n.Children) > 0 {
		clone.Children = deepCloneSliceWithDepth(n.Children, depth+1)
	}

	return clone
}

// DeepCloneSlice creates a deep copy of a slice of TemplateNode pointers.
//
// Takes nodes ([]*TemplateNode) which is the slice to clone.
//
// Returns []*TemplateNode which is a new slice containing cloned nodes.
func DeepCloneSlice(nodes []*TemplateNode) []*TemplateNode {
	return deepCloneSliceWithDepth(nodes, 0)
}

// cloneHTMLAttributes creates a copy of an HTMLAttribute slice.
//
// Takes attrs ([]HTMLAttribute) which is the slice to copy.
//
// Returns []HTMLAttribute which is a new slice with copied elements.
func cloneHTMLAttributes(attrs []HTMLAttribute) []HTMLAttribute {
	return slices.Clone(attrs)
}

// cloneDynamicAttributes creates a deep copy of a DynamicAttribute slice.
//
// Takes attrs ([]DynamicAttribute) which is the slice to copy.
//
// Returns []DynamicAttribute which is a new slice with cloned elements.
func cloneDynamicAttributes(attrs []DynamicAttribute) []DynamicAttribute {
	dynAttrsCopy := make([]DynamicAttribute, len(attrs))
	for i := range attrs {
		dynAttrsCopy[i] = attrs[i].Clone()
	}
	return dynAttrsCopy
}

// cloneDirectives creates a deep copy of a slice of directives.
//
// Takes directives ([]Directive) which is the slice to copy.
//
// Returns []Directive which is a new slice with cloned elements.
func cloneDirectives(directives []Directive) []Directive {
	directivesCopy := make([]Directive, len(directives))
	for i := range directives {
		directivesCopy[i] = directives[i].Clone()
	}
	return directivesCopy
}

// cloneRichTextParts creates a deep copy of a TextPart slice.
//
// Takes parts ([]TextPart) which is the slice to copy.
//
// Returns []TextPart which is a new slice with cloned elements, or nil if parts is nil.
func cloneRichTextParts(parts []TextPart) []TextPart {
	if parts == nil {
		return nil
	}
	partsCopy := make([]TextPart, len(parts))
	for i := range parts {
		partsCopy[i] = parts[i].Clone()
	}
	return partsCopy
}

// cloneDiagnostics creates a deep copy of a slice of diagnostics.
//
// Takes diagnostics ([]*Diagnostic) which is the slice to clone.
//
// Returns []*Diagnostic which is a new slice with cloned elements, or nil if the input is
// nil.
func cloneDiagnostics(diagnostics []*Diagnostic) []*Diagnostic {
	if diagnostics == nil {
		return nil
	}
	diagnosticsCopy := make([]*Diagnostic, len(diagnostics))
	for i, d := range diagnostics {
		diagnosticsCopy[i] = d.Clone()
	}
	return diagnosticsCopy
}

// cloneEventDirectiveMap creates a deep copy of an event directive map.
//
// Takes events (map[string][]Directive) which is the source map to copy.
//
// Returns map[string][]Directive which is a new map with cloned directives.
// Returns nil when the input is nil.
func cloneEventDirectiveMap(events map[string][]Directive) map[string][]Directive {
	if events == nil {
		return nil
	}
	eventsCopy := make(map[string][]Directive, len(events))
	for k, v := range events {
		vCopy := make([]Directive, len(v))
		for i := range v {
			vCopy[i] = v[i].Clone()
		}
		eventsCopy[k] = vCopy
	}
	return eventsCopy
}

// cloneBindsMap creates a deep copy of a binds map.
//
// Takes binds (map[string]*Directive) which is the map to copy.
//
// Returns map[string]*Directive which is a new map with copied directives, or nil if the
// input is nil.
func cloneBindsMap(binds map[string]*Directive) map[string]*Directive {
	if binds == nil {
		return nil
	}
	bindsCopy := make(map[string]*Directive, len(binds))
	for k, v := range binds {
		bindsCopy[k] = cloneDirective(v)
	}
	return bindsCopy
}

// cloneGoAnnotations creates a copy of a GoGeneratorAnnotation.
//
// Takes ann (*GoGeneratorAnnotation) which is the annotation to copy.
//
// Returns *GoGeneratorAnnotation which is a deep copy, or nil if ann is nil.
func cloneGoAnnotations(ann *GoGeneratorAnnotation) *GoGeneratorAnnotation {
	if ann == nil {
		return nil
	}
	return ann.Clone()
}

// cloneDirectiveSlots copies slots and their directives into fresh storage.
//
// Takes slots ([]directiveSlot) which are the slots to copy.
//
// Returns []directiveSlot which holds a clone of every directive, or nil for none.
func cloneDirectiveSlots(slots []directiveSlot) []directiveSlot {
	switch {
	case len(slots) == 0:
		return nil
	case len(slots) == 1 && slots[0].directive != nil:
		return newSingleDirectiveSlot(slots[0].kind, slots[0].directive.Clone())
	}
	directives := make([]Directive, len(slots))
	cloned := make([]directiveSlot, len(slots))
	for index, slot := range slots {
		cloned[index].kind = slot.kind
		if slot.directive != nil {
			directives[index] = slot.directive.Clone()
			cloned[index].directive = &directives[index]
		}
	}
	return cloned
}

// clone deep-copies a node's rarely set fields.
//
// Returns templateNodeExtras which is the copy.
func (e *templateNodeExtras) clone() templateNodeExtras {
	return templateNodeExtras{
		customEvents:       cloneEventDirectiveMap(e.customEvents),
		onEvents:           cloneEventDirectiveMap(e.onEvents),
		binds:              cloneBindsMap(e.binds),
		timelineDirectives: cloneBindsMap(e.timelineDirectives),
		richText:           cloneRichTextParts(e.richText),
		diagnostics:        cloneDiagnostics(e.diagnostics),
		dynamicAttributes:  cloneDynamicAttributes(e.dynamicAttributes),
		directives:         cloneDirectives(e.directives),
	}
}

// cloneDirective creates a copy of the given directive.
//
// When d is nil, returns nil.
//
// Takes d (*Directive) which is the directive to copy.
//
// Returns *Directive which is a new copy of the directive.
func cloneDirective(d *Directive) *Directive {
	if d == nil {
		return nil
	}
	return new(d.Clone())
}

// cloneExpression returns a deep copy of the given expression.
//
// When e is nil, returns nil.
//
// Takes e (Expression) which is the expression to copy.
//
// Returns Expression which is the copied expression, or nil if e was nil.
func cloneExpression(e Expression) Expression {
	if e == nil {
		return nil
	}
	return e.Clone()
}

// deepCloneSliceWithDepth creates a copy of a slice of template nodes while tracking the
// current cloning depth.
//
// Takes nodes ([]*TemplateNode) which is the slice of nodes to copy.
// Takes depth (int) which tracks how many levels deep the copy has gone.
//
// Returns []*TemplateNode which is a full copy of the input slice, or nil if the input is
// nil.
func deepCloneSliceWithDepth(nodes []*TemplateNode, depth int) []*TemplateNode {
	if nodes == nil {
		return nil
	}

	clonedSlice := make([]*TemplateNode, len(nodes))
	for i, node := range nodes {
		clonedSlice[i] = node.deepCloneWithDepth(depth)
	}
	return clonedSlice
}
