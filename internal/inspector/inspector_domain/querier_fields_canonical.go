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

package inspector_domain

import (
	goast "go/ast"
	"maps"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/typefacts"
)

// genericSubstitution maps the type parameters of the instantiations enclosing a field to
// their arguments.
type genericSubstitution struct {
	// expressions maps each type parameter to its alias-qualified argument.
	expressions map[string]goast.Expr

	// canonicals maps each type parameter to its argument's canonical string, for the
	// parameters whose instantiation carried one.
	canonicals map[string]string
}

// canonicalArgumentsFor adds the canonical type arguments of an instantiation to those
// inherited from its enclosing instantiations.
//
// Takes inherited (map[string]string) which holds the enclosing levels' arguments.
// Takes namedType (*inspector_dto.Type) which is the generic type being instantiated.
// Takes canonical (string) which is the instantiation's canonical type string, or empty.
//
// Returns map[string]string which holds the arguments in scope for the type's fields.
func canonicalArgumentsFor(inherited map[string]string, namedType *inspector_dto.Type, canonical string) map[string]string {
	arguments, ok := typefacts.CanonicalTypeArguments(canonical)
	if !ok || len(arguments) != len(namedType.TypeParams) {
		return inherited
	}
	combined := make(map[string]string, len(inherited)+len(arguments))
	maps.Copy(combined, inherited)
	for position, parameter := range namedType.TypeParams {
		combined[parameter] = arguments[position]
	}
	return combined
}

// fieldCanonicalTypeString substitutes a receiver's canonical type arguments into a
// field's declared type. It keeps the result only when its shape matches the substituted
// field type.
//
// Takes field (*inspector_dto.Field) which is the declared field.
// Takes declared (goast.Expr) which is the field's type as declared.
// Takes substituted (goast.Expr) which is the field's type after substitution.
// Takes canonicalArguments (map[string]string) which maps type parameters to canonical
// arguments, or nil.
//
// Returns string which is the canonical type string, or empty when substitution changed
// the type without canonical arguments or the field has none.
func fieldCanonicalTypeString(field *inspector_dto.Field, declared, substituted goast.Expr, canonicalArguments map[string]string) string {
	if field == nil || field.CanonicalTypeString == "" {
		return ""
	}
	if declared == substituted {
		return field.CanonicalTypeString
	}
	substitutedString := goastutil.ASTToTypeString(substituted)
	if goastutil.ASTToTypeString(declared) == substitutedString {
		return field.CanonicalTypeString
	}
	canonical := typefacts.SubstituteCanonical(field.CanonicalTypeString, canonicalArguments)
	if canonical == field.CanonicalTypeString || !typefacts.SameShape(substitutedString, canonical) {
		return ""
	}
	return canonical
}
