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

package driven_code_emitter_go_literal

import (
	goast "go/ast"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/typefacts"
)

// isStringType checks whether a Go AST type expression is a string type.
//
// Takes expression (goast.Expr) which is the type expression to check.
//
// Returns bool which is true if the expression represents a string type.
func isStringType(expression goast.Expr) bool {
	if identifier, ok := expression.(*goast.Ident); ok {
		return typefacts.BasicKind(identifier.Name) == typefacts.KindString
	}
	return false
}

// isBoolType checks whether a Go AST type expression is the predeclared bool type.
//
// Takes expression (goast.Expr) which is the type expression to check.
//
// Returns bool which is true when expression is the bool identifier.
func isBoolType(expression goast.Expr) bool {
	identifier, ok := expression.(*goast.Ident)
	return ok && identifier.Name == typefacts.NameBool
}

// isNillableType checks if a resolved type can be nil.
//
// A missing type is treated as nillable, so callers keep their nil guards.
//
// Takes typeInfo (*ast_domain.ResolvedTypeInfo) which is the resolved type to check.
//
// Returns bool which is true if the type can be nil.
func isNillableType(typeInfo *ast_domain.ResolvedTypeInfo) bool {
	if typeInfo == nil || typeInfo.TypeExpression == nil {
		return true
	}
	return typefacts.IsNillable(typeInfo.TypeRef())
}

// isBasicGoType checks if a type expression is a built-in Go type that does not need an
// import (such as string, int, bool). This helps avoid adding imports for basic types.
//
// Takes typeExpr (goast.Expr) which is the type expression to check.
//
// Returns bool which is true if the type is a built-in basic type.
func isBasicGoType(typeExpr goast.Expr) bool {
	if typeExpr == nil {
		return false
	}
	identifier, ok := typeExpr.(*goast.Ident)
	return ok && typefacts.IsPredeclared(identifier.Name)
}

// isNumeric reports whether the given type is a Go integer or floating-point type,
// directly or through its underlying type.
//
// Takes typeInfo (*ast_domain.ResolvedTypeInfo) which provides the type to check.
//
// Returns bool which is true when the type is numeric, such as int, float64, byte or a
// named type whose underlying type is one of those.
func isNumeric(typeInfo *ast_domain.ResolvedTypeInfo) bool {
	return typefacts.IsNumeric(typeInfo.TypeRef())
}

// isExpressionStringType checks whether the given resolved type info represents a string
// type.
//
// Takes typeInfo (*ast_domain.ResolvedTypeInfo) which provides the resolved type to
// check.
//
// Returns bool which is true if the type is a string, or false otherwise.
func isExpressionStringType(typeInfo *ast_domain.ResolvedTypeInfo) bool {
	if typeInfo == nil || typeInfo.TypeExpression == nil {
		return false
	}
	if identifier, ok := typeInfo.TypeExpression.(*goast.Ident); ok {
		return typefacts.BasicKind(identifier.Name) == typefacts.KindString
	}
	return false
}

// shouldSkipEscaping checks if HTML escaping can be skipped for a value based on its
// type.
//
// Takes ann (*ast_domain.GoGeneratorAnnotation) which provides type information for the
// value being checked.
//
// Returns bool which is true when the value's type is a safe primitive that does not
// require HTML escaping.
func shouldSkipEscaping(ann *ast_domain.GoGeneratorAnnotation) bool {
	if ann == nil || ann.ResolvedType == nil {
		return false
	}
	if inspector_dto.StringabilityMethod(ann.Stringability) != inspector_dto.StringablePrimitive {
		return false
	}
	typeIdent, ok := ann.ResolvedType.TypeExpression.(*goast.Ident)
	return ok && typefacts.IsMarkupFreePrimitive(typeIdent.Name)
}

// isSyntheticAnnotation checks whether an annotation contains a synthetic type.
//
// Takes ann (*ast_domain.GoGeneratorAnnotation) which provides the annotation to check.
//
// Returns bool which is true if the annotation's resolved type is synthetic.
func isSyntheticAnnotation(ann *ast_domain.GoGeneratorAnnotation) bool {
	if ann == nil || ann.ResolvedType == nil {
		return false
	}
	return ann.ResolvedType.IsSynthetic
}

// getSyntheticTypeName returns a type name suitable for error messages.
//
// Takes typeInfo (*ast_domain.ResolvedTypeInfo) which provides the synthetic type.
//
// Returns string containing the type name for error reporting.
func getSyntheticTypeName(typeInfo *ast_domain.ResolvedTypeInfo) string {
	if typeInfo == nil || typeInfo.TypeExpression == nil {
		return "unknown"
	}
	if identifier, ok := typeInfo.TypeExpression.(*goast.Ident); ok {
		return identifier.Name
	}
	return goastutil.ASTToTypeString(typeInfo.TypeExpression, typeInfo.PackageAlias)
}
