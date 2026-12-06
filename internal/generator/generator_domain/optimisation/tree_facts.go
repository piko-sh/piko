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
	"fmt"
	goast "go/ast"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/typefacts"
)

const (
	// AttributeNameClass is the HTML attribute name for CSS classes.
	AttributeNameClass = "class"

	// AttributeNameStyle is the HTML attribute name for inline styles.
	AttributeNameStyle = "style"

	// AttributeNameKey is the HTML attribute name for Piko component keys.
	AttributeNameKey = "p-key"

	// prefAttributeName is the HTML attribute name for preload reference hints.
	prefAttributeName = "p-ref"

	// partialAttrName is the HTML attribute name for partial scope identification.
	partialAttrName = "partial"
)

// AnnotationFromExpression extracts the Go generator annotation from an expression.
//
// Takes expression (ast_domain.Expression) which is the expression to check.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the annotation, or nil if the
// expression is nil or has no annotation.
func AnnotationFromExpression(expression ast_domain.Expression) *ast_domain.GoGeneratorAnnotation {
	if expression == nil {
		return nil
	}

	if ann := getAnnotationFromOperatorExpr(expression); ann != nil {
		return ann
	}

	if ann := getAnnotationFromLiteralExpr(expression); ann != nil {
		return ann
	}

	return getAnnotationFromComplexExpr(expression)
}

// getAnnotationFromOperatorExpr extracts Go generator annotations from an operator
// expression.
//
// Takes expression (ast_domain.Expression) which is the expression to check.
//
// Returns *ast_domain.GoGeneratorAnnotation which holds the Go generator annotations, or
// nil if the expression type is not supported.
func getAnnotationFromOperatorExpr(expression ast_domain.Expression) *ast_domain.GoGeneratorAnnotation {
	switch n := expression.(type) {
	case *ast_domain.MemberExpression:
		return n.GoAnnotations
	case *ast_domain.IndexExpression:
		return n.GoAnnotations
	case *ast_domain.UnaryExpression:
		return n.GoAnnotations
	case *ast_domain.BinaryExpression:
		return n.GoAnnotations
	case *ast_domain.CallExpression:
		return n.GoAnnotations
	case *ast_domain.TernaryExpression:
		return n.GoAnnotations
	}
	return nil
}

// getAnnotationFromLiteralExpr returns the Go-specific annotations from a literal
// expression.
//
// Takes expression (ast_domain.Expression) which is the literal expression to check.
//
// Returns *ast_domain.GoGeneratorAnnotation which holds the annotations for the literal,
// or nil if the expression is not a known literal type.
func getAnnotationFromLiteralExpr(expression ast_domain.Expression) *ast_domain.GoGeneratorAnnotation {
	switch n := expression.(type) {
	case *ast_domain.StringLiteral:
		return n.GoAnnotations
	case *ast_domain.IntegerLiteral:
		return n.GoAnnotations
	case *ast_domain.FloatLiteral:
		return n.GoAnnotations
	case *ast_domain.BooleanLiteral:
		return n.GoAnnotations
	case *ast_domain.NilLiteral:
		return n.GoAnnotations
	case *ast_domain.DecimalLiteral:
		return n.GoAnnotations
	case *ast_domain.BigIntLiteral:
		return n.GoAnnotations
	case *ast_domain.DateTimeLiteral:
		return n.GoAnnotations
	case *ast_domain.DateLiteral:
		return n.GoAnnotations
	case *ast_domain.TimeLiteral:
		return n.GoAnnotations
	case *ast_domain.DurationLiteral:
		return n.GoAnnotations
	case *ast_domain.RuneLiteral:
		return n.GoAnnotations
	}
	return nil
}

// getAnnotationFromComplexExpr extracts Go annotations from a complex expression.
//
// Takes expression (ast_domain.Expression) which is the expression to check.
//
// Returns *ast_domain.GoGeneratorAnnotation which holds the Go annotations if the
// expression is a supported type (identifier, template literal, object literal, or array
// literal), or nil if the type is not supported.
func getAnnotationFromComplexExpr(expression ast_domain.Expression) *ast_domain.GoGeneratorAnnotation {
	switch n := expression.(type) {
	case *ast_domain.Identifier:
		return n.GoAnnotations
	case *ast_domain.TemplateLiteral:
		return n.GoAnnotations
	case *ast_domain.ObjectLiteral:
		return n.GoAnnotations
	case *ast_domain.ArrayLiteral:
		return n.GoAnnotations
	}
	return nil
}

// getEffectiveKeyExpression returns the key expression to use for a node, using the
// progressive enrichment strategy.
//
// It prefers the EffectiveKeyExpression (set by the annotator) over the structural
// node.Key (set by the keyAssigner).
//
// Takes node (*ast_domain.TemplateNode) which is the template node to get the key
// expression from.
//
// Returns ast_domain.Expression which is the key expression to use.
func getEffectiveKeyExpression(node *ast_domain.TemplateNode) ast_domain.Expression {
	if node.GoAnnotations != nil && node.GoAnnotations.EffectiveKeyExpression != nil {
		return node.GoAnnotations.EffectiveKeyExpression
	}

	return node.Key
}

// IsBoolType reports whether a Go AST type expression represents a bool type.
//
// Takes typeExpr (goast.Expr) which is the type expression to check.
//
// Returns bool which is true if the expression is a bool type identifier.
func IsBoolType(typeExpr goast.Expr) bool {
	if typeExpr == nil {
		return false
	}
	if identifier, ok := typeExpr.(*goast.Ident); ok {
		return typefacts.BasicKind(identifier.Name) == typefacts.KindBool
	}
	return false
}

// DynamicClassExpression returns the dynamic class expression from a template node.
//
// Takes node (*ast_domain.TemplateNode) which is the template node to check.
//
// Returns *ast_domain.Expression which is the dynamic class expression, or nil if none is
// found.
func DynamicClassExpression(node *ast_domain.TemplateNode) *ast_domain.Expression {
	if node.GetDirective(ast_domain.DirectiveClass) != nil && node.GetDirective(ast_domain.DirectiveClass).Expression != nil {
		return &node.GetDirective(ast_domain.DirectiveClass).Expression
	}

	for i := range node.DynamicAttributes() {
		if strings.EqualFold(node.DynamicAttributes()[i].Name, AttributeNameClass) {
			return &node.DynamicAttributes()[i].Expression
		}
	}

	return nil
}

// DynamicStyleExpression returns the dynamic style expression from a template node.
//
// Takes node (*ast_domain.TemplateNode) which is the template node to check.
//
// Returns *ast_domain.Expression which is the style expression, or nil if the node has no
// dynamic style.
func DynamicStyleExpression(node *ast_domain.TemplateNode) *ast_domain.Expression {
	if node.GetDirective(ast_domain.DirectiveStyle) != nil && node.GetDirective(ast_domain.DirectiveStyle).Expression != nil {
		return &node.GetDirective(ast_domain.DirectiveStyle).Expression
	}

	for i := range node.DynamicAttributes() {
		if strings.EqualFold(node.DynamicAttributes()[i].Name, AttributeNameStyle) {
			return &node.DynamicAttributes()[i].Expression
		}
	}

	return nil
}

// nodeHasPartialAttribute reports whether the node already carries partial metadata.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true if the node has a partial attribute.
func nodeHasPartialAttribute(node *ast_domain.TemplateNode) bool {
	for i := range node.Attributes {
		if node.Attributes[i].Name == partialAttrName {
			return true
		}
	}
	return false
}

// shouldUseWidthDescriptors checks whether to use width (w) or density (x) descriptors in
// a srcset attribute.
//
// Takes srcset ([]ast_domain.ResponsiveVariantMetadata) which contains the image variants
// to check.
//
// Returns bool which is true if all variants have a width set, or false if any variant
// has no width set.
func shouldUseWidthDescriptors(srcset []ast_domain.ResponsiveVariantMetadata) bool {
	for _, variant := range srcset {
		if variant.Width == 0 {
			return false
		}
	}
	return true
}

// buildSrcsetValue formats image variants as a srcset attribute using width or density
// descriptors.
//
// Takes srcset ([]ast_domain.ResponsiveVariantMetadata) which contains the image variants
// to format.
// Takes useWidthDescriptors (bool) which selects width descriptors when true, density
// descriptors when false.
//
// Returns string which is the formatted srcset attribute value.
func buildSrcsetValue(srcset []ast_domain.ResponsiveVariantMetadata, useWidthDescriptors bool) string {
	srcsetParts := make([]string, 0, len(srcset))
	for _, variant := range srcset {
		descriptor := variant.Density
		if useWidthDescriptors {
			descriptor = fmt.Sprintf("%dw", variant.Width)
		}
		srcsetParts = append(srcsetParts, fmt.Sprintf("%s %s", variant.URL, descriptor))
	}
	return strings.Join(srcsetParts, ", ")
}
