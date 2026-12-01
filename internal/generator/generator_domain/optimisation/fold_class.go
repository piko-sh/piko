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
	goast "go/ast"
	"slices"

	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// stringTypeName is the name of the predeclared string type.
	stringTypeName = "string"
)

var (
	// classObjectFold selects the class writer for object folding.
	classObjectFold = objectFold{
		slot:      DynamicClassExpression,
		form:      classPartsOf,
		directive: ast_domain.DirectiveClass,
		attribute: AttributeNameClass,
	}
)

// foldClassObjects turns a boolean class object into the static class followed by one
// conditional class per key.
//
// Takes unit (*unit) which holds the copy to rewrite.
//
// Returns int which is the number of nodes folded.
// Returns error when the template is deeper than ast_domain.MaxCloneDepth.
func foldClassObjects(_ context.Context, unit *unit) (int, error) {
	return runFold(unit, FoldClassObjects, classObjectFold)
}

// classPartsOf combines the static class with one condition per object key in sorted
// order.
//
// Takes static (string) which is the raw static class the writer merges, or empty.
// Takes dynamic (ast_domain.Expression) which is the writer's dynamic expression.
//
// Returns ast_domain.Expression which is the folded form, or nil when the expression is
// not an object of bool values.
// Returns bool which is always false because every eligible boolean object folds.
func classPartsOf(static string, dynamic ast_domain.Expression) (ast_domain.Expression, bool) {
	object, ok := boolClassObject(dynamic)
	if !ok {
		return nil, false
	}
	parts := make([]ClassPart, 0, len(object.Pairs))
	for class, condition := range object.Pairs {
		parts = append(parts, ClassPart{Condition: condition, Class: class})
	}
	slices.SortFunc(parts, func(a, b ClassPart) int { return cmp.Compare(a.Class, b.Class) })
	return &ClassParts{
		GoAnnotations: object.GoAnnotations,
		Static:        static,
		Parts:         parts,
		Location:      object.RelativeLocation,
		SourceLength:  object.SourceLength,
	}, false
}

// boolClassObject returns a dynamic class expression as an object literal when the
// annotator resolved it to map[string]bool.
//
// Takes expression (ast_domain.Expression) which is the dynamic class expression.
//
// Returns *ast_domain.ObjectLiteral which is the object literal to fold.
// Returns bool which is true when the expression is an object literal of bool values.
func boolClassObject(expression ast_domain.Expression) (*ast_domain.ObjectLiteral, bool) {
	mapType, object, ok := objectOfMapType(expression)
	if !ok || !IsBoolType(mapType.Value) {
		return nil, false
	}
	return object, true
}

// objectOfMapType returns an expression as an object literal, with the map type the
// annotator resolved for it, when that type has string keys.
//
// Takes expression (ast_domain.Expression) which is the expression.
//
// Returns *goast.MapType which is the resolved map type.
// Returns *ast_domain.ObjectLiteral which is the object literal.
// Returns bool which is true when the expression is an object literal of a map type with
// string keys.
func objectOfMapType(expression ast_domain.Expression) (*goast.MapType, *ast_domain.ObjectLiteral, bool) {
	object, ok := expression.(*ast_domain.ObjectLiteral)
	if !ok || object.GoAnnotations == nil || object.GoAnnotations.ResolvedType == nil {
		return nil, nil, false
	}
	mapType, ok := object.GoAnnotations.ResolvedType.TypeExpression.(*goast.MapType)
	if !ok || !isStringIdent(mapType.Key) {
		return nil, nil, false
	}
	return mapType, object, true
}

// isStringIdent reports whether a type expression is the predeclared string type.
//
// Takes typeExpression (goast.Expr) which is the type expression to check.
//
// Returns bool which is true for the string identifier.
func isStringIdent(typeExpression goast.Expr) bool {
	identifier, ok := typeExpression.(*goast.Ident)
	return ok && identifier.Name == stringTypeName
}
