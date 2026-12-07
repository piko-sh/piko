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
	"cmp"
	"maps"
	"slices"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/typefacts"
)

var (
	// styleObjectFold configures the shared fold walker for p-style objects.
	styleObjectFold = objectFold{
		slot:      analysis.DynamicStyleExpression,
		form:      styleDeclarationsOf,
		passID:    midend_dto.PassFoldStyleObjects,
		attribute: analysis.AttributeNameStyle,
		directive: ast_domain.DirectiveStyle,
	}
)

// CountFoldStyleObjects bounds slab copies allocated by FoldStyleObjects under root.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes root (*ast_domain.TemplateNode) which is a root of the template.
//
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func CountFoldStyleObjects(bounds *SlabBounds, root *ast_domain.TemplateNode) error {
	_, err := countFoldRecursive(bounds, root, styleObjectFold, 0)
	return err
}

// FoldStyleObjects combines a static style string with a map[string]string p-style object
// literal into sorted midend_dto.StyleDeclarations whenever normalised property order
// preserves expression evaluation order.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes alloc (NodeAllocator) which supplies copy-on-write storage.
// Takes remarks (*midend_dto.RemarkSink) which collects optional remarks.
//
// Returns PassOutcome which summarises folded and refused nodes.
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func FoldStyleObjects(
	template *ast_domain.TemplateAST,
	alloc NodeAllocator,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	return runFold(template, alloc, styleObjectFold, remarks)
}

// styleDeclarationsOf merges static style declarations with a string-valued style object
// literal.
//
// Takes static (string) which is the raw static style string, or empty.
// Takes dynamic (ast_domain.Expression) which is the dynamic style expression.
//
// Returns ast_domain.Expression which holds *midend_dto.StyleDeclarations, or nil.
// Returns bool which is true when a string-valued object was refused because kebab-case
// normalisation reordered or duplicated its keys.
func styleDeclarationsOf(static string, dynamic ast_domain.Expression) (ast_domain.Expression, bool) {
	object, ok := stringStyleObject(dynamic)
	if !ok {
		return nil, false
	}
	keys, ok := lowerableStyleKeys(object)
	if !ok {
		return nil, true
	}
	var staticDeclarations map[string]string
	if static != "" {
		staticDeclarations = analysis.StyleDeclarationsFromString(static)
	}
	declarations := make([]midend_dto.StyleDeclaration, 0, len(keys)+len(staticDeclarations))
	for _, key := range keys {
		declarations = append(declarations, midend_dto.StyleDeclaration{
			Value:    object.Pairs[key],
			Property: analysis.StylePropertyName(key),
		})
	}
	literals := make([]ast_domain.StringLiteral, 0, len(staticDeclarations))
	for property, value := range staticDeclarations {
		if _, replaced := slices.BinarySearchFunc(declarations[:len(keys)], property, compareDeclarationProperty); replaced {
			continue
		}
		literals = append(literals, ast_domain.StringLiteral{
			GoAnnotations:    nil,
			Value:            value,
			RelativeLocation: ast_domain.Location{},
			SourceLength:     0,
		})
		declarations = append(declarations, midend_dto.StyleDeclaration{
			Value:    &literals[len(literals)-1],
			Property: property,
		})
	}
	slices.SortFunc(declarations, func(left, right midend_dto.StyleDeclaration) int {
		return cmp.Compare(left.Property, right.Property)
	})
	return &midend_dto.StyleDeclarations{
		GoAnnotations: object.GoAnnotations,
		Declarations:  declarations,
		Location:      object.RelativeLocation,
		SourceLength:  object.SourceLength,
	}, false
}

// stringStyleObject returns expression as an ObjectLiteral when the annotator resolved it
// to map[string]string.
//
// Takes expression (ast_domain.Expression) which is the dynamic style expression.
//
// Returns *ast_domain.ObjectLiteral which is the eligible style object, or nil otherwise.
// Returns bool which reports whether the object has string values eligible for folding.
func stringStyleObject(expression ast_domain.Expression) (*ast_domain.ObjectLiteral, bool) {
	object, ok := expression.(*ast_domain.ObjectLiteral)
	if !ok || object.GoAnnotations == nil {
		return nil, false
	}
	valueType, isStringMap := analysis.ObjectMapValueTypeName(object.GoAnnotations.ResolvedType)
	if !isStringMap || valueType != typefacts.NameString {
		return nil, false
	}
	return object, true
}

// compareDeclarationProperty compares a StyleDeclaration's property name with property
// for binary search.
//
// Takes declaration (midend_dto.StyleDeclaration) which is the declaration.
// Takes property (string) which is the target property name.
//
// Returns int which follows cmp.Compare ordering.
func compareDeclarationProperty(declaration midend_dto.StyleDeclaration, property string) int {
	return cmp.Compare(declaration.Property, property)
}

// lowerableStyleKeys checks whether sorting object keys preserves CSS property order.
//
// Takes object (*ast_domain.ObjectLiteral) which is the style object literal.
//
// Returns []string which lists sorted object keys, or is nil when their CSS names are
// empty or out of order.
// Returns bool which reports whether the CSS names are non-empty and strictly increasing.
func lowerableStyleKeys(object *ast_domain.ObjectLiteral) ([]string, bool) {
	keys := slices.Sorted(maps.Keys(object.Pairs))
	previous := ""
	for index, key := range keys {
		name := analysis.StylePropertyName(key)
		if name == "" || (index > 0 && name <= previous) {
			return nil, false
		}
		previous = name
	}
	return keys, true
}
