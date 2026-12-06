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
	"strconv"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
)

var (
	_ ast_domain.ExpressionWithChildren = (*StaticMerge)(nil)

	_ ast_domain.ExpressionWithChildren = (*ClassParts)(nil)

	_ ast_domain.ExpressionWithChildren = (*StyleDeclarations)(nil)
)

// StaticMerge pairs the raw static class or style with its dynamic expression on an
// optimised tree. The writer escapes the merged value once when rendering.
type StaticMerge struct {
	// Dynamic is the dynamic class or style expression, shared read-only with the template
	// the stage copied, or nil when only p-show writes the style.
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

// newStaticMerge builds the merge form of a static value and the dynamic expression of
// its writer.
//
// Takes static (string) which is the author's static value.
// Takes dynamic (ast_domain.Expression) which is the writer's expression, or nil.
//
// Returns *StaticMerge which is the merge form.
func newStaticMerge(static string, dynamic ast_domain.Expression) *StaticMerge {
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

// WrittenClass finds the static class and writer expression. A folded ClassParts
// expression carries its own static class.
//
// Takes node (*ast_domain.TemplateNode) which is a node of a stage tree.
//
// Returns string which is the raw static class, or empty when the writer merges none.
// Returns *ast_domain.Expression which points at the dynamic class expression, or nil
// when the node has no class writer.
func WrittenClass(node *ast_domain.TemplateNode) (string, *ast_domain.Expression) {
	return writtenParts(DynamicClassExpression(node))
}

// WrittenStyle finds the static style and the expression used by the style writer.
//
// A folded StyleDeclarations expression carries its own static style. A p-show without
// p-style has no dynamic style expression.
//
// Takes node (*ast_domain.TemplateNode) which is a node of a stage tree.
//
// Returns string which is the raw static style, or empty when the writer merges none.
// Returns *ast_domain.Expression which points at the dynamic style expression, or nil
// when there is none.
func WrittenStyle(node *ast_domain.TemplateNode) (string, *ast_domain.Expression) {
	return writtenParts(DynamicStyleExpression(node))
}

// writtenParts splits a writer's expression slot into its merged static value and its
// dynamic expression.
//
// Takes slot (*ast_domain.Expression) which is the writer's expression slot, or nil.
//
// Returns string which is the static value of a merge form, or empty.
// Returns *ast_domain.Expression which points at the dynamic expression, or nil.
func writtenParts(slot *ast_domain.Expression) (string, *ast_domain.Expression) {
	if slot == nil {
		return "", nil
	}
	merge, ok := (*slot).(*StaticMerge)
	if !ok {
		return "", slot
	}
	if merge.Dynamic == nil {
		return merge.Static, nil
	}
	return merge.Static, &merge.Dynamic
}

// ClassParts holds the static class and one conditional class per object key in sorted
// order on an optimised tree.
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

// ClassPart is one guarded class of a ClassParts.
type ClassPart struct {
	// Condition is the object's value expression for the class, shared read-only with the
	// template the stage copied.
	Condition ast_domain.Expression

	// Class names the class emitted when Condition holds.
	Class string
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
		transformed.Parts[index] = ClassPart{Condition: part.Condition.TransformIdentifiers(transform), Class: part.Class}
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
		cloned.Parts[index] = ClassPart{Condition: part.Condition.Clone(), Class: part.Class}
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
	for _, part := range folded.Parts {
		visit(part.Condition)
	}
}

// StyleDeclarations holds declarations on an optimised tree in property-name order. A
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

// StyleDeclaration is one property of a StyleDeclarations.
type StyleDeclaration struct {
	// Value is a string literal of the stage's own for a static declaration, or the object's
	// value expression, shared read-only with the template the stage copied.
	Value ast_domain.Expression

	// Property is the property name as written to the style attribute.
	Property string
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
		transformed.Declarations[index] = StyleDeclaration{Value: declaration.Value.TransformIdentifiers(transform), Property: declaration.Property}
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
		cloned.Declarations[index] = StyleDeclaration{Value: declaration.Value.Clone(), Property: declaration.Property}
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
	for _, declaration := range folded.Declarations {
		visit(declaration.Value)
	}
}
