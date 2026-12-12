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

package midend_dto

import (
	"strconv"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// AttributeSource identifies the origin of an attribute slot. Static sources precede
// render-time sources regardless of enum order.
type AttributeSource uint8

const (
	// AttributeSourcePartialInfo is the partial, partial_name and partial_src metadata of a
	// partial invocation.
	AttributeSourcePartialInfo AttributeSource = iota

	// AttributeSourcePartialScope is the partial attribute carrying the CSS scope chain of
	// an element that receives no partial info.
	AttributeSourcePartialScope

	// AttributeSourceKey is the p-key attribute from the node's effective key.
	AttributeSourceKey

	// AttributeSourceRef is the p-ref attribute and its companion scope attribute, when
	// present.
	AttributeSourceRef

	// AttributeSourceAuthor is a static attribute written in the template.
	AttributeSourceAuthor

	// AttributeSourceBinding is a p-bind directive or a dynamic attribute other than class
	// and style.
	AttributeSourceBinding

	// AttributeSourceClass is a class attribute built from a dynamic class expression.
	AttributeSourceClass

	// AttributeSourceStyle is a style attribute built from a dynamic style expression or
	// p-show.
	AttributeSourceStyle

	// AttributeSourceSrcset is the srcset or sizes attribute of a responsive piko:img.
	AttributeSourceSrcset

	// AttributeSourceEvent is a p-on or p-event attribute read by the client.
	AttributeSourceEvent

	// AttributeSourcePartialProps is the partial_props query of a public partial with
	// query-bound props.
	AttributeSourcePartialProps

	// AttributeSourceMaterialised is a static attribute the midend has already materialised
	// on the node.
	AttributeSourceMaterialised
)

// AttributeSlotKind says where an attribute slot is stored and when its value is known.
type AttributeSlotKind uint8

const (
	// AttributeSlotStatic is an Attributes entry whose name and value are known at build
	// time. It may live in a shared package-level slice.
	AttributeSlotStatic AttributeSlotKind = iota

	// AttributeSlotRuntime is an Attributes entry appended at render time, such as a boolean
	// binding. Its node needs a slice of its own.
	AttributeSlotRuntime

	// AttributeSlotWriter is an AttributeWriters entry whose value is written at render
	// time.
	AttributeSlotWriter
)

var (
	_ ast_domain.ExpressionWithChildren = (*StaticMerge)(nil)

	_ ast_domain.ExpressionWithChildren = (*ClassParts)(nil)

	_ ast_domain.ExpressionWithChildren = (*StyleDeclarations)(nil)
)

// AttributeSlot is one attribute a node emits, as decided by the attribute planner.
type AttributeSlot struct {
	// Key is the dynamic key expression of a writer key slot.
	Key ast_domain.Expression

	// Binding is the dynamic attribute of a binding slot.
	Binding *ast_domain.DynamicAttribute

	// Event is the directive of an event slot.
	Event *ast_domain.Directive

	// Partial is the invoked component of a partial props slot.
	Partial *annotator_dto.VirtualComponent

	// Name is the attribute name.
	Name string

	// Value is the escaped value of a static slot.
	Value string

	// InvocationKey is the partial invocation key of a partial props slot.
	InvocationKey string

	// Source is where the slot comes from.
	Source AttributeSource

	// Kind says where the slot is stored and when its value is known.
	Kind AttributeSlotKind
}

// AttributeEntry holds a single static attribute name and its escaped value.
type AttributeEntry struct {
	// Name is the attribute name.
	Name string

	// Value is the escaped attribute value.
	Value string
}

// AttributePlan records each attribute's position and storage kind and the capacities
// required for the node's attribute slices.
type AttributePlan struct {
	// ScopeID is the node's effective CSS scope chain.
	ScopeID string

	// Slots holds the attributes in canonical order.
	Slots []AttributeSlot

	// StaticCount is the number of static slots.
	StaticCount int

	// RuntimeCount is the number of runtime Attributes slots.
	RuntimeCount int

	// WriterCount is the number of AttributeWriters slots.
	WriterCount int
}

// IsFullyStatic reports whether every slot of the plan is known at build time, as a
// hoisted node requires.
//
// Returns bool which is true when the plan has no runtime or writer slot.
func (plan *AttributePlan) IsFullyStatic() bool {
	return plan == nil || (plan.RuntimeCount == 0 && plan.WriterCount == 0)
}

// FirstRenderTimeSlot returns the first slot whose value is only known at render time.
//
// Returns AttributeSlot which is the first runtime or writer slot.
// Returns bool which is false when every slot is static.
func (plan *AttributePlan) FirstRenderTimeSlot() (AttributeSlot, bool) {
	if plan == nil {
		return NewAttributeSlot(AttributeSlotStatic, ""), false
	}
	for _, slot := range plan.Slots {
		if slot.Kind != AttributeSlotStatic {
			return slot, true
		}
	}
	return NewAttributeSlot(AttributeSlotStatic, ""), false
}

// StaticEntries returns the static slots as name and value pairs in canonical order.
//
// Returns []AttributeEntry which holds the static attributes, or nil when there are none.
func (plan *AttributePlan) StaticEntries() []AttributeEntry {
	if plan == nil || plan.StaticCount == 0 {
		return nil
	}
	entries := make([]AttributeEntry, 0, plan.StaticCount)
	for _, slot := range plan.Slots {
		if slot.Kind == AttributeSlotStatic {
			entries = append(entries, AttributeEntry{Name: slot.Name, Value: slot.Value})
		}
	}
	return entries
}

// RenderTimeSlots returns the slots that are emitted as render-time code when the static
// slots live in a shared slice.
//
// Returns []AttributeSlot which holds the runtime and writer slots in canonical order.
func (plan *AttributePlan) RenderTimeSlots() []AttributeSlot {
	if plan == nil {
		return []AttributeSlot{}
	}
	slots := make([]AttributeSlot, 0, plan.RuntimeCount+plan.WriterCount)
	for _, slot := range plan.Slots {
		if slot.Kind != AttributeSlotStatic {
			slots = append(slots, slot)
		}
	}
	return slots
}

// Recount updates StaticCount, RuntimeCount and WriterCount from Slots.
func (plan *AttributePlan) Recount() {
	if plan == nil {
		return
	}
	plan.StaticCount, plan.RuntimeCount, plan.WriterCount = 0, 0, 0
	for _, slot := range plan.Slots {
		switch slot.Kind {
		case AttributeSlotStatic:
			plan.StaticCount++
		case AttributeSlotRuntime:
			plan.RuntimeCount++
		case AttributeSlotWriter:
			plan.WriterCount++
		}
	}
}

// StaticMerge pairs the raw static class or style with its dynamic expression on a
// compiled tree. The writer escapes the merged value once when rendering.
type StaticMerge struct {
	// Dynamic is the dynamic class or style expression, shared read-only with the input
	// template, or nil when only p-show writes the style.
	Dynamic ast_domain.Expression

	// GoAnnotations is the annotation of Dynamic, shared read-only, or nil without Dynamic.
	GoAnnotations *ast_domain.GoGeneratorAnnotation

	// Static is the author's static class or style, as decoded by the parser.
	Static string

	// Location is the source position of Dynamic.
	Location ast_domain.Location

	// SourceLength is the source length of Dynamic.
	SourceLength int
}

// NewStaticMerge builds the merge form of a static value and the dynamic expression of
// its writer.
//
// Takes static (string) which is the author's static value.
// Takes dynamic (ast_domain.Expression) which is the writer's expression, or nil.
//
// Returns *StaticMerge which is the merge form.
func NewStaticMerge(static string, dynamic ast_domain.Expression) *StaticMerge {
	merge := &StaticMerge{
		Dynamic:       dynamic,
		GoAnnotations: nil,
		Static:        static,
		Location:      ast_domain.Location{},
		SourceLength:  0,
	}
	if dynamic != nil {
		merge.GoAnnotations = dynamic.GetGoAnnotation()
		merge.Location = dynamic.GetRelativeLocation()
		merge.SourceLength = dynamic.GetSourceLength()
	}
	return merge
}

// String returns the form as staticMerge("static", dynamic).
//
// Returns string which is the textual form.
func (merge *StaticMerge) String() string {
	var builder strings.Builder
	builder.WriteString("staticMerge(")
	builder.WriteString(strconv.Quote(merge.Static))
	if merge.Dynamic != nil {
		builder.WriteString(", ")
		builder.WriteString(merge.Dynamic.String())
	}
	builder.WriteString(")")
	return builder.String()
}

// TransformIdentifiers returns a copy whose dynamic expression has its identifiers
// transformed.
//
// Takes transform (func(string) string) which transforms each identifier name.
//
// Returns ast_domain.Expression which is the transformed copy.
func (merge *StaticMerge) TransformIdentifiers(transform func(string) string) ast_domain.Expression {
	transformed := *merge
	if merge.Dynamic != nil {
		transformed.Dynamic = merge.Dynamic.TransformIdentifiers(transform)
	}
	return &transformed
}

// Clone returns a deep copy of the form.
//
// Returns ast_domain.Expression which is the copy, or nil for a nil receiver.
func (merge *StaticMerge) Clone() ast_domain.Expression {
	if merge == nil {
		return nil
	}
	cloned := *merge
	if merge.Dynamic != nil {
		cloned.Dynamic = merge.Dynamic.Clone()
	}
	cloned.GoAnnotations = merge.GoAnnotations.Clone()
	return &cloned
}

// GetRelativeLocation returns the source position of the dynamic expression.
//
// Returns ast_domain.Location which is the position.
func (merge *StaticMerge) GetRelativeLocation() ast_domain.Location { return merge.Location }

// SetLocation sets the source position and length of the form.
//
// Takes location (ast_domain.Location) which is the position.
// Takes length (int) which is the span in bytes.
func (merge *StaticMerge) SetLocation(location ast_domain.Location, length int) {
	merge.Location, merge.SourceLength = location, length
}

// GetGoAnnotation returns the annotation of the dynamic expression.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the annotation, or nil.
func (merge *StaticMerge) GetGoAnnotation() *ast_domain.GoGeneratorAnnotation {
	return merge.GoAnnotations
}

// SetGoAnnotation sets the form's annotation.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which is the annotation.
func (merge *StaticMerge) SetGoAnnotation(annotation *ast_domain.GoGeneratorAnnotation) {
	merge.GoAnnotations = annotation
}

// GetSourceLength returns the source length of the dynamic expression.
//
// Returns int which is the span in bytes.
func (merge *StaticMerge) GetSourceLength() int { return merge.SourceLength }

// ChildExpressions calls visit with the dynamic expression, so walkers see the names it
// reads.
//
// Takes visit (func(child ast_domain.Expression)) which receives the dynamic expression,
// possibly nil.
func (merge *StaticMerge) ChildExpressions(visit func(child ast_domain.Expression)) {
	visit(merge.Dynamic)
}

// ClassPart is one guarded class of a ClassParts expression.
type ClassPart struct {
	// Condition is the object's value expression for the class, shared read-only with the
	// input template.
	Condition ast_domain.Expression

	// Class names the class emitted when Condition holds.
	Class string
}

// ClassParts holds the static class and one conditional class per object key in sorted
// order on a compiled tree.
type ClassParts struct {
	// GoAnnotations is the annotation of the object literal it was folded from, shared
	// read-only.
	GoAnnotations *ast_domain.GoGeneratorAnnotation

	// Static is the author's static class, raw, or empty.
	Static string

	// Parts holds one guarded class per key of the object, in sorted key order.
	Parts []ClassPart

	// Location is the source position of the object literal.
	Location ast_domain.Location

	// SourceLength is the source length of the object literal.
	SourceLength int
}

// String returns the form as classParts("static", condition ? "class", ...).
//
// Returns string which is the textual form.
func (folded *ClassParts) String() string {
	var builder strings.Builder
	builder.WriteString("classParts(")
	builder.WriteString(strconv.Quote(folded.Static))
	for _, part := range folded.Parts {
		builder.WriteString(", ")
		builder.WriteString(part.Condition.String())
		builder.WriteString(" ? ")
		builder.WriteString(strconv.Quote(part.Class))
	}
	builder.WriteString(")")
	return builder.String()
}

// TransformIdentifiers returns a copy whose conditions have their identifiers
// transformed.
//
// Takes transform (func(string) string) which transforms each identifier name.
//
// Returns ast_domain.Expression which is the transformed copy.
func (folded *ClassParts) TransformIdentifiers(transform func(string) string) ast_domain.Expression {
	transformed := *folded
	transformed.Parts = make([]ClassPart, len(folded.Parts))
	for index, part := range folded.Parts {
		transformed.Parts[index] = ClassPart{
			Condition: part.Condition.TransformIdentifiers(transform),
			Class:     part.Class,
		}
	}
	return &transformed
}

// Clone returns a deep copy of the form.
//
// Returns ast_domain.Expression which is the copy, or nil for a nil receiver.
func (folded *ClassParts) Clone() ast_domain.Expression {
	if folded == nil {
		return nil
	}
	cloned := *folded
	cloned.Parts = make([]ClassPart, len(folded.Parts))
	for index, part := range folded.Parts {
		cloned.Parts[index] = ClassPart{
			Condition: part.Condition.Clone(),
			Class:     part.Class,
		}
	}
	cloned.GoAnnotations = folded.GoAnnotations.Clone()
	return &cloned
}

// GetRelativeLocation returns the source position of the object literal.
//
// Returns ast_domain.Location which is the position.
func (folded *ClassParts) GetRelativeLocation() ast_domain.Location { return folded.Location }

// SetLocation sets the source position and length of the form.
//
// Takes location (ast_domain.Location) which is the position.
// Takes length (int) which is the span in bytes.
func (folded *ClassParts) SetLocation(location ast_domain.Location, length int) {
	folded.Location, folded.SourceLength = location, length
}

// GetGoAnnotation returns the annotation of the object literal.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the annotation, or nil.
func (folded *ClassParts) GetGoAnnotation() *ast_domain.GoGeneratorAnnotation {
	return folded.GoAnnotations
}

// SetGoAnnotation sets the form's annotation.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which is the annotation.
func (folded *ClassParts) SetGoAnnotation(annotation *ast_domain.GoGeneratorAnnotation) {
	folded.GoAnnotations = annotation
}

// GetSourceLength returns the source length of the object literal.
//
// Returns int which is the span in bytes.
func (folded *ClassParts) GetSourceLength() int { return folded.SourceLength }

// ChildExpressions calls visit with each condition, so walkers see the names they read.
//
// Takes visit (func(child ast_domain.Expression)) which receives each condition.
func (folded *ClassParts) ChildExpressions(visit func(child ast_domain.Expression)) {
	if folded == nil {
		return
	}
	for _, part := range folded.Parts {
		visit(part.Condition)
	}
}

// StyleDeclaration is one property of a StyleDeclarations expression.
type StyleDeclaration struct {
	// Value is a string literal for a static declaration, or the object's value expression
	// shared read-only with the input template.
	Value ast_domain.Expression

	// Property is the property name as written to the style attribute.
	Property string
}

// StyleDeclarations holds declarations on a compiled tree in property-name order. A
// dynamic property replaces a static declaration of the same name.
type StyleDeclarations struct {
	// GoAnnotations is the annotation of the object literal it was folded from, shared
	// read-only.
	GoAnnotations *ast_domain.GoGeneratorAnnotation

	// Declarations holds one declaration per property, sorted by property name.
	Declarations []StyleDeclaration

	// Location is the source position of the object literal.
	Location ast_domain.Location

	// SourceLength is the source length of the object literal.
	SourceLength int
}

// String returns the form as styleDeclarations("property": value, ...).
//
// Returns string which is the textual form.
func (folded *StyleDeclarations) String() string {
	var builder strings.Builder
	builder.WriteString("styleDeclarations(")
	for index, declaration := range folded.Declarations {
		if index > 0 {
			builder.WriteString(", ")
		}
		builder.WriteString(strconv.Quote(declaration.Property))
		builder.WriteString(": ")
		builder.WriteString(declaration.Value.String())
	}
	builder.WriteString(")")
	return builder.String()
}

// TransformIdentifiers returns a copy whose values have their identifiers transformed.
//
// Takes transform (func(string) string) which transforms each identifier name.
//
// Returns ast_domain.Expression which is the transformed copy.
func (folded *StyleDeclarations) TransformIdentifiers(transform func(string) string) ast_domain.Expression {
	transformed := *folded
	transformed.Declarations = make([]StyleDeclaration, len(folded.Declarations))
	for index, declaration := range folded.Declarations {
		transformed.Declarations[index] = StyleDeclaration{
			Value:    declaration.Value.TransformIdentifiers(transform),
			Property: declaration.Property,
		}
	}
	return &transformed
}

// Clone returns a deep copy of the form.
//
// Returns ast_domain.Expression which is the copy, or nil for a nil receiver.
func (folded *StyleDeclarations) Clone() ast_domain.Expression {
	if folded == nil {
		return nil
	}
	cloned := *folded
	cloned.Declarations = make([]StyleDeclaration, len(folded.Declarations))
	for index, declaration := range folded.Declarations {
		cloned.Declarations[index] = StyleDeclaration{
			Value:    declaration.Value.Clone(),
			Property: declaration.Property,
		}
	}
	cloned.GoAnnotations = folded.GoAnnotations.Clone()
	return &cloned
}

// GetRelativeLocation returns the source position of the object literal.
//
// Returns ast_domain.Location which is the position.
func (folded *StyleDeclarations) GetRelativeLocation() ast_domain.Location { return folded.Location }

// SetLocation sets the source position and length of the form.
//
// Takes location (ast_domain.Location) which is the position.
// Takes length (int) which is the span in bytes.
func (folded *StyleDeclarations) SetLocation(location ast_domain.Location, length int) {
	folded.Location, folded.SourceLength = location, length
}

// GetGoAnnotation returns the annotation of the object literal.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the annotation, or nil.
func (folded *StyleDeclarations) GetGoAnnotation() *ast_domain.GoGeneratorAnnotation {
	return folded.GoAnnotations
}

// SetGoAnnotation sets the form's annotation.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which is the annotation.
func (folded *StyleDeclarations) SetGoAnnotation(annotation *ast_domain.GoGeneratorAnnotation) {
	folded.GoAnnotations = annotation
}

// GetSourceLength returns the source length of the object literal.
//
// Returns int which is the span in bytes.
func (folded *StyleDeclarations) GetSourceLength() int { return folded.SourceLength }

// ChildExpressions calls visit with each value, so walkers see the names they read.
//
// Takes visit (func(child ast_domain.Expression)) which receives each value.
func (folded *StyleDeclarations) ChildExpressions(visit func(child ast_domain.Expression)) {
	if folded == nil {
		return
	}
	for _, declaration := range folded.Declarations {
		visit(declaration.Value)
	}
}

// NewAttributeSlot builds an empty slot of the given kind and name.
//
// Takes kind (AttributeSlotKind) which says where the slot is stored.
// Takes name (string) which is the attribute name.
//
// Returns AttributeSlot which has zeroed payload fields.
func NewAttributeSlot(kind AttributeSlotKind, name string) AttributeSlot {
	return AttributeSlot{
		Key:           nil,
		Binding:       nil,
		Event:         nil,
		Partial:       nil,
		Name:          name,
		Value:         "",
		InvocationKey: "",
		Source:        AttributeSourcePartialInfo,
		Kind:          kind,
	}
}
