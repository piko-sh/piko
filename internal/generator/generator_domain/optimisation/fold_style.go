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
	"cmp"
	"context"
	"maps"
	"slices"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_helpers"
)

var (
	// styleObjectFold selects the style writer for object folding.
	styleObjectFold = objectFold{
		slot:      DynamicStyleExpression,
		form:      styleDeclarationsOf,
		directive: ast_domain.DirectiveStyle,
		attribute: AttributeNameStyle,
	}
)

// foldStyleObjects combines a static style with a string-valued style object at build
// time when the property order preserves expression evaluation order.
//
// Takes unit (*unit) which holds the copy to rewrite.
//
// Returns int which is the number of nodes folded.
// Returns error when the template is deeper than ast_domain.MaxCloneDepth.
func foldStyleObjects(_ context.Context, unit *unit) (int, error) {
	return runFold(unit, FoldStyleObjects, styleObjectFold)
}

// styleDeclarationsOf merges static style declarations with a string-valued style object.
//
// Object properties override static declarations of the same name. Rendering omits empty
// values.
//
// Takes static (string) which is the raw static style the writer merges, or empty.
// Takes dynamic (ast_domain.Expression) which is the writer's dynamic expression.
//
// Returns ast_domain.Expression which is the folded form, or nil when the expression does
// not fold.
// Returns bool which is true for an object of string values whose keys cannot be written
// in build-time order.
func styleDeclarationsOf(static string, dynamic ast_domain.Expression) (ast_domain.Expression, bool) {
	mapType, object, ok := objectOfMapType(dynamic)
	if !ok || !isStringIdent(mapType.Value) {
		return nil, false
	}
	keys, ok := lowerableStyleKeys(object)
	if !ok {
		return nil, true
	}
	var staticDeclarations map[string]string
	if static != "" {
		staticDeclarations = generator_helpers.StyleDeclarationsFromString(static)
	}
	declarations := make([]StyleDeclaration, 0, len(keys)+len(staticDeclarations))
	for _, key := range keys {
		declarations = append(declarations, StyleDeclaration{Value: object.Pairs[key], Property: generator_helpers.StylePropertyName(key)})
	}
	literals := make([]ast_domain.StringLiteral, 0, len(staticDeclarations))
	for property, value := range staticDeclarations {
		if _, replaced := slices.BinarySearchFunc(declarations[:len(keys)], property, compareDeclarationProperty); replaced {
			continue
		}
		literals = append(literals, ast_domain.StringLiteral{GoAnnotations: nil, Value: value, RelativeLocation: ast_domain.Location{}, SourceLength: 0})
		declarations = append(declarations, StyleDeclaration{Value: &literals[len(literals)-1], Property: property})
	}
	slices.SortFunc(declarations, func(a, b StyleDeclaration) int { return cmp.Compare(a.Property, b.Property) })
	return &StyleDeclarations{
		GoAnnotations: object.GoAnnotations,
		Declarations:  declarations,
		Location:      object.RelativeLocation,
		SourceLength:  object.SourceLength,
	}, false
}

// compareDeclarationProperty orders a declaration against a property name.
//
// Takes declaration (StyleDeclaration) which is the declaration.
// Takes property (string) which is the property name.
//
// Returns int which is negative, zero or positive as the declaration's property sorts
// before, with or after the name.
func compareDeclarationProperty(declaration StyleDeclaration, property string) int {
	return cmp.Compare(declaration.Property, property)
}

// lowerableStyleKeys sorts object keys when their normalised property names are distinct,
// nonempty and still in the same order. This preserves expression evaluation order.
//
// Takes object (*ast_domain.ObjectLiteral) which is the style object.
//
// Returns []string which holds the sorted keys.
// Returns bool which is true when the object can be folded.
func lowerableStyleKeys(object *ast_domain.ObjectLiteral) ([]string, bool) {
	keys := slices.Sorted(maps.Keys(object.Pairs))
	previous := ""
	for index, key := range keys {
		name := generator_helpers.StylePropertyName(key)
		if name == "" || (index > 0 && name <= previous) {
			return nil, false
		}
		previous = name
	}
	return keys, true
}
