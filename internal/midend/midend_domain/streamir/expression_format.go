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

package streamir

import (
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/typefacts"
)

const (
	// goASTMapTypeName is the struct name of go/ast.MapType.
	goASTMapTypeName = "MapType"
)

// directiveAnnotation returns the GoGeneratorAnnotation of directive, falling back to its
// expression's annotation when unset on the directive itself.
//
// Takes directive (*ast_domain.Directive) which is the directive to inspect.
//
// Returns *ast_domain.GoGeneratorAnnotation which is nil if no annotation exists.
func directiveAnnotation(directive *ast_domain.Directive) *ast_domain.GoGeneratorAnnotation {
	if directive == nil {
		return nil
	}
	if directive.GoAnnotations != nil {
		return directive.GoAnnotations
	}
	return analysis.AnnotationFromExpression(directive.Expression)
}

// loopVariableNames determines the active loop index and item variable names, leaving
// unused variables empty.
//
// Takes node (*ast_domain.TemplateNode) which is the loop root node.
// Takes forExpr (*ast_domain.ForInExpression) which defines the loop variables.
//
// Returns indexVar (string) which names the index, or is empty when unused.
// Returns itemVar (string) which names the item, or is empty when unused.
func loopVariableNames(node *ast_domain.TemplateNode, forExpr *ast_domain.ForInExpression) (indexVar string, itemVar string) {
	if forExpr.IndexVariable != nil && ast_domain.LoopBodyUsesNames(node, []string{forExpr.IndexVariable.Name}) {
		indexVar = forExpr.IndexVariable.Name
	}
	if forExpr.ItemVariable != nil && ast_domain.LoopBodyUsesNames(node, []string{forExpr.ItemVariable.Name}) {
		itemVar = forExpr.ItemVariable.Name
	}
	return indexVar, itemVar
}

// classifyLoopCollection detects whether a p-for collection iterates a Go map or an
// integer range without importing go/ast. The annotator's CollectionKind wins for maps,
// since it resolves named map types through their underlying type.
//
// Takes collection (ast_domain.Expression) which is the loop iterable.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which carries type info.
//
// Returns isMap (bool) which reports whether the collection is a map.
// Returns isIntRange (bool) which reports whether the loop ranges over an integer.
func classifyLoopCollection(
	collection ast_domain.Expression,
	annotation *ast_domain.GoGeneratorAnnotation,
) (isMap bool, isIntRange bool) {
	if annotation != nil && annotation.CollectionKind == ast_domain.CollectionMap {
		return true, false
	}
	if annotation != nil && annotation.ResolvedType != nil {
		return classifyResolvedCollection(annotation.ResolvedType)
	}
	if _, ok := collection.(*ast_domain.IntegerLiteral); ok {
		return false, true
	}
	return false, false
}

// classifyResolvedCollection classifies a ResolvedTypeInfo as a map, an integer range, or
// another positional collection.
//
// Takes info (*ast_domain.ResolvedTypeInfo) which holds canonical or legacy type
// metadata.
//
// Returns isMap (bool) which reports whether the collection is a map.
// Returns isIntRange (bool) which reports whether the loop ranges over an integer.
func classifyResolvedCollection(info *ast_domain.ResolvedTypeInfo) (isMap bool, isIntRange bool) {
	if info.CanonicalTypeString != "" {
		if key, _, ok := typefacts.CanonicalCollectionParts(info.CanonicalTypeString); ok && key != "" {
			return true, false
		}
		kind := typefacts.BasicKind(info.CanonicalTypeString)
		return false, kind == typefacts.KindSignedInteger || kind == typefacts.KindUnsignedInteger
	}
	if isGoASTStruct(info.TypeExpression, goASTMapTypeName) {
		return true, false
	}
	if identName, ok := analysis.GoASTIdentName(info.TypeExpression); ok {
		kind := typefacts.BasicKind(identName)
		return false, kind == typefacts.KindSignedInteger || kind == typefacts.KindUnsignedInteger
	}
	return false, false
}

// exprFormatForValue selects the StreamExprFormat for a standard escaped text or HTML
// attribute expression.
//
// Takes expr (ast_domain.Expression) which is the expression to format.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which holds resolved type
// information, or nil.
//
// Returns midend_dto.StreamExprFormat which matches the expression's Go type.
func exprFormatForValue(expr ast_domain.Expression, annotation *ast_domain.GoGeneratorAnnotation) midend_dto.StreamExprFormat {
	switch resolvedBasicKind(expr, annotation) {
	case typefacts.KindString:
		return midend_dto.ExprFormatEscapedString
	case typefacts.KindSignedInteger:
		return midend_dto.ExprFormatInt64
	case typefacts.KindUnsignedInteger:
		return midend_dto.ExprFormatUint64
	case typefacts.KindFloat:
		return midend_dto.ExprFormatFloat64
	case typefacts.KindBool:
		return midend_dto.ExprFormatBool
	default:
		return midend_dto.ExprFormatAny
	}
}

// exprFormatForKey formats integers and booleans directly for dynamic keys. Strings,
// floats and other types use FNV hashing.
//
// Takes expr (ast_domain.Expression) which is the key expression.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which holds resolved type
// information, or nil.
//
// Returns midend_dto.StreamExprFormat which selects the key encoding.
func exprFormatForKey(expr ast_domain.Expression, annotation *ast_domain.GoGeneratorAnnotation) midend_dto.StreamExprFormat {
	switch resolvedBasicKind(expr, annotation) {
	case typefacts.KindSignedInteger:
		return midend_dto.ExprFormatInt64
	case typefacts.KindUnsignedInteger:
		return midend_dto.ExprFormatUint64
	case typefacts.KindBool:
		return midend_dto.ExprFormatBool
	case typefacts.KindFloat:
		return midend_dto.ExprFormatFNVFloat64
	case typefacts.KindString:
		return midend_dto.ExprFormatFNVString
	default:
		return midend_dto.ExprFormatFNVAny
	}
}

// resolvedBasicKind determines the predeclared basic typefacts.Kind of expr using
// ResolvedTypeInfo or literal expression kinds without importing go/ast.
//
// Takes expr (ast_domain.Expression) which is the expression to classify.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which supplies resolved type
// metadata, or nil.
//
// Returns typefacts.Kind which is typefacts.KindOther for named or unknown types.
func resolvedBasicKind(expr ast_domain.Expression, annotation *ast_domain.GoGeneratorAnnotation) typefacts.Kind {
	if annotation == nil {
		annotation = analysis.AnnotationFromExpression(expr)
	}
	if annotation != nil && annotation.ResolvedType != nil {
		info := annotation.ResolvedType
		if info.CanonicalTypeString != "" {
			return typefacts.BasicKind(info.CanonicalTypeString)
		}
		if identName, ok := analysis.GoASTIdentName(info.TypeExpression); ok {
			return typefacts.BasicKind(identName)
		}
	}
	switch expr.(type) {
	case *ast_domain.StringLiteral:
		return typefacts.KindString
	case *ast_domain.IntegerLiteral:
		return typefacts.KindSignedInteger
	case *ast_domain.FloatLiteral:
		return typefacts.KindFloat
	case *ast_domain.BooleanLiteral:
		return typefacts.KindBool
	default:
		return typefacts.KindOther
	}
}

// isStringConcatExpression reports whether a binary '+' expression concatenates strings
// rather than adding numbers.
//
// Takes binary (*ast_domain.BinaryExpression) which has Operator "+".
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which may carry type info.
//
// Returns bool which is true when the expression resolves to string or has a string
// literal operand.
func isStringConcatExpression(binary *ast_domain.BinaryExpression, annotation *ast_domain.GoGeneratorAnnotation) bool {
	if resolvedBasicKind(binary, annotation) == typefacts.KindString {
		return true
	}
	if _, ok := binary.Left.(*ast_domain.StringLiteral); ok {
		return true
	}
	_, rightIsString := binary.Right.(*ast_domain.StringLiteral)
	return rightIsString
}

// isGoASTStruct reports whether value is a non-nil pointer to a struct named typeName in
// package go/ast.
//
// Takes value (any) which is the interface value to check.
// Takes typeName (string) which is the expected struct name.
//
// Returns bool which is true when matched.
func isGoASTStruct(value any, typeName string) bool {
	_, ok := analysis.GoASTStructValue(value, typeName)
	return ok
}
