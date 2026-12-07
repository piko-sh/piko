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

package analysis

import (
	"reflect"
	"strconv"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/typefacts"
)

const (
	// AttributeNameClass is the HTML attribute name for CSS classes.
	AttributeNameClass = "class"

	// AttributeNameStyle is the HTML attribute name for inline styles.
	AttributeNameStyle = "style"

	// AttributeNameKey is the HTML attribute name for Piko component keys.
	AttributeNameKey = "p-key"

	// RefAttributeName is the HTML attribute name for client ref handles.
	RefAttributeName = "p-ref"

	// PartialAttributeName is the HTML attribute name for partial scopes.
	PartialAttributeName = "partial"

	// PartialNameAttributeName is the attribute naming an invoked partial.
	PartialNameAttributeName = "partial_name"

	// PartialSourceAttributeName is the attribute holding a public partial's source URL.
	PartialSourceAttributeName = "partial_src"

	// ContentTagName is the tag of a page content slot, emitted in place.
	ContentTagName = "piko:content"

	// PikoElementTagName is the tag of an element whose tag is chosen at render time.
	PikoElementTagName = "piko:element"

	// pikoElementIsAttributeName is the attribute naming a piko:element's rendered tag.
	pikoElementIsAttributeName = "is"

	// goASTPackagePath is the standard library package path used when reading legacy
	// TypeExpression values without importing go/ast.
	goASTPackagePath = "go/ast"

	// goASTIdentTypeName is the struct name of go/ast.Ident.
	goASTIdentTypeName = "Ident"

	// goASTMapTypeName is the struct name of go/ast.MapType.
	goASTMapTypeName = "MapType"

	// goASTFieldName is the field name holding an identifier's name.
	goASTFieldName = "Name"

	// goASTFieldKey is the field name holding a map's key type expression.
	goASTFieldKey = "Key"

	// goASTFieldValue is the field name holding a map's value type expression.
	goASTFieldValue = "Value"

	// srcsetDecimalBase formats responsive width descriptors in base 10.
	srcsetDecimalBase = 10

	// srcsetWidthBufSize holds a formatted int width plus trailing 'w'.
	srcsetWidthBufSize = 24

	// srcsetEntryOverhead reserves separators and width descriptor bytes per entry.
	srcsetEntryOverhead = 8
)

// AnnotationFromExpression extracts the Go generator annotation from an expression.
//
// Takes expression (ast_domain.Expression) which is the expression to inspect.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the annotation, or nil when the
// expression is nil or carries no annotation.
func AnnotationFromExpression(expression ast_domain.Expression) *ast_domain.GoGeneratorAnnotation {
	if expression == nil {
		return nil
	}
	return expression.GetGoAnnotation()
}

// EffectiveKeyExpression returns the key expression used for a node, preferring the
// annotator's EffectiveKeyExpression over the structural node.Key.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns ast_domain.Expression which is the effective key expression, or nil.
func EffectiveKeyExpression(node *ast_domain.TemplateNode) ast_domain.Expression {
	if node == nil {
		return nil
	}
	if node.GoAnnotations != nil && node.GoAnnotations.EffectiveKeyExpression != nil {
		return node.GoAnnotations.EffectiveKeyExpression
	}
	return node.Key
}

// isBoolResolvedType reports whether resolved type info denotes the predeclared bool
// type.
//
// Takes info (*ast_domain.ResolvedTypeInfo) which is the resolved type info.
//
// Returns bool which is true only for the predeclared bool type.
func isBoolResolvedType(info *ast_domain.ResolvedTypeInfo) bool {
	if info == nil {
		return false
	}
	if info.CanonicalTypeString != "" {
		return typefacts.BasicKind(info.CanonicalTypeString) == typefacts.KindBool
	}
	identName, ok := GoASTIdentName(info.TypeExpression)
	return ok && typefacts.BasicKind(identName) == typefacts.KindBool
}

// ObjectMapValueTypeName returns the predeclared value type name of an object literal
// resolved to a map with string keys (for example "bool" or "string").
//
// Takes info (*ast_domain.ResolvedTypeInfo) which is the resolved type info of an object
// literal.
//
// Returns string which is the value type identifier name.
// Returns bool which is true when info describes map[string]<ident>.
func ObjectMapValueTypeName(info *ast_domain.ResolvedTypeInfo) (string, bool) {
	if info == nil {
		return "", false
	}
	if info.CanonicalTypeString != "" {
		if strings.HasPrefix(info.CanonicalTypeString, "*") {
			return "", false
		}
		key, element, ok := typefacts.CanonicalCollectionParts(info.CanonicalTypeString)
		if !ok || key != typefacts.NameString || element == "" {
			return "", false
		}
		if strings.ContainsAny(element, " *[](){},;.<") {
			return "", false
		}
		return element, true
	}
	return goASTStringMapValueIdent(info.TypeExpression)
}

// DynamicClassExpression returns the dynamic class expression slot on a node.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns *ast_domain.Expression which points to the class expression slot, or nil.
func DynamicClassExpression(node *ast_domain.TemplateNode) *ast_domain.Expression {
	if node == nil {
		return nil
	}
	if directive := node.GetDirective(ast_domain.DirectiveClass); directive != nil && directive.Expression != nil {
		return &directive.Expression
	}
	dynamicAttrs := node.DynamicAttributes()
	for index := range dynamicAttrs {
		if strings.EqualFold(dynamicAttrs[index].Name, AttributeNameClass) {
			return &dynamicAttrs[index].Expression
		}
	}
	return nil
}

// DynamicStyleExpression returns the dynamic style expression slot on a node.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns *ast_domain.Expression which points to the style expression slot, or nil.
func DynamicStyleExpression(node *ast_domain.TemplateNode) *ast_domain.Expression {
	if node == nil {
		return nil
	}
	if directive := node.GetDirective(ast_domain.DirectiveStyle); directive != nil && directive.Expression != nil {
		return &directive.Expression
	}
	dynamicAttrs := node.DynamicAttributes()
	for index := range dynamicAttrs {
		if strings.EqualFold(dynamicAttrs[index].Name, AttributeNameStyle) {
			return &dynamicAttrs[index].Expression
		}
	}
	return nil
}

// WrittenClass finds the raw static class and dynamic writer expression on a materialised
// node.
//
// Takes node (*ast_domain.TemplateNode) which is a compiled template node.
//
// Returns string which is the raw static class, or empty when none is merged.
// Returns *ast_domain.Expression which points to the dynamic class expression, or nil.
func WrittenClass(node *ast_domain.TemplateNode) (string, *ast_domain.Expression) {
	return writtenParts(DynamicClassExpression(node))
}

// WrittenStyle finds the raw static style and dynamic writer expression on a materialised
// node.
//
// Takes node (*ast_domain.TemplateNode) which is a compiled template node.
//
// Returns string which is the raw static style, or empty when none is merged.
// Returns *ast_domain.Expression which points to the dynamic style expression, or nil.
func WrittenStyle(node *ast_domain.TemplateNode) (string, *ast_domain.Expression) {
	return writtenParts(DynamicStyleExpression(node))
}

// HasClassWriter reports whether a node's class attribute is built by a writer.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns bool which is true when a dynamic class expression exists.
func HasClassWriter(node *ast_domain.TemplateNode) bool {
	return DynamicClassExpression(node) != nil
}

// HasStyleWriter reports whether a node's style attribute is built by a writer.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns bool which is true when a dynamic style expression or p-show exists.
func HasStyleWriter(node *ast_domain.TemplateNode) bool {
	if node == nil {
		return false
	}
	return DynamicStyleExpression(node) != nil || node.GetDirective(ast_domain.DirectiveShow) != nil
}

// HasRefAttribute reports whether a node carries a non-empty p-ref directive.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns bool which is true when the node has a named p-ref directive.
func HasRefAttribute(node *ast_domain.TemplateNode) bool {
	if node == nil {
		return false
	}
	ref := node.GetDirective(ast_domain.DirectiveRef)
	return ref != nil && ref.RawExpression != ""
}

// nodeHasPartialAttribute reports whether a node already carries a static partial
// attribute.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns bool which is true when an attribute named partial is present.
func nodeHasPartialAttribute(node *ast_domain.TemplateNode) bool {
	if node == nil {
		return false
	}
	for index := range node.Attributes {
		if node.Attributes[index].Name == PartialAttributeName {
			return true
		}
	}
	return false
}

// IsPlannedNode reports whether a node is an element or fragment that receives an
// attribute plan.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns bool which is true for an element or fragment.
func IsPlannedNode(node *ast_domain.TemplateNode) bool {
	return node != nil && (node.NodeType == ast_domain.NodeElement || node.NodeType == ast_domain.NodeFragment)
}

// DeclaresCachePolicy reports whether a component declares a cache policy.
//
// Takes component (*annotator_dto.VirtualComponent) which is the component to inspect.
//
// Returns bool which is true when the component script defines a cache policy.
func DeclaresCachePolicy(component *annotator_dto.VirtualComponent) bool {
	return component != nil && component.Source != nil && component.Source.Script != nil && component.Source.Script.HasCachePolicy
}

// shouldUseWidthDescriptors reports whether srcset variants should use width descriptors
// instead of density descriptors.
//
// Takes srcset ([]ast_domain.ResponsiveVariantMetadata) which holds image variants.
//
// Returns bool which is true when every variant specifies a non-zero width.
func shouldUseWidthDescriptors(srcset []ast_domain.ResponsiveVariantMetadata) bool {
	for _, variant := range srcset {
		if variant.Width == 0 {
			return false
		}
	}
	return true
}

// buildSrcsetValue formats responsive image variants as a srcset attribute value.
//
// Takes srcset ([]ast_domain.ResponsiveVariantMetadata) which holds image variants.
// Takes useWidthDescriptors (bool) which selects width descriptors when true.
//
// Returns string which is the formatted srcset value.
func buildSrcsetValue(srcset []ast_domain.ResponsiveVariantMetadata, useWidthDescriptors bool) string {
	if len(srcset) == 0 {
		return ""
	}
	var builder strings.Builder
	estimated := 0
	for _, variant := range srcset {
		estimated += len(variant.URL) + len(variant.Density) + srcsetEntryOverhead
	}
	builder.Grow(estimated)
	var widthBuf [srcsetWidthBufSize]byte
	for index, variant := range srcset {
		if index > 0 {
			builder.WriteString(", ")
		}
		builder.WriteString(variant.URL)
		builder.WriteByte(' ')
		if useWidthDescriptors {
			formatted := strconv.AppendInt(widthBuf[:0], int64(variant.Width), srcsetDecimalBase)
			formatted = append(formatted, 'w')
			builder.Write(formatted)
		} else {
			builder.WriteString(variant.Density)
		}
	}
	return builder.String()
}

// writtenParts splits a writer expression slot into its merged static value and dynamic
// expression.
//
// Takes slot (*ast_domain.Expression) which is the writer expression slot.
//
// Returns string which is the raw static value of a StaticMerge, or empty.
// Returns *ast_domain.Expression which points to the dynamic expression, or nil.
func writtenParts(slot *ast_domain.Expression) (string, *ast_domain.Expression) {
	if slot == nil {
		return "", nil
	}
	merge, ok := (*slot).(*midend_dto.StaticMerge)
	if !ok {
		return "", slot
	}
	if merge.Dynamic == nil {
		return merge.Static, nil
	}
	return merge.Static, &merge.Dynamic
}

// GoASTIdentName extracts the Name field from a *go/ast.Ident stored behind an interface
// without importing go/ast.
//
// Takes expression (any) which is the type expression interface value.
//
// Returns string which is the identifier name.
// Returns bool which is true when expression is a non-nil *go/ast.Ident.
func GoASTIdentName(expression any) (string, bool) {
	structValue, ok := GoASTStructValue(expression, goASTIdentTypeName)
	if !ok {
		return "", false
	}
	nameField := structValue.FieldByName(goASTFieldName)
	if !nameField.IsValid() || nameField.Kind() != reflect.String {
		return "", false
	}
	return nameField.String(), true
}

// goASTStringMapValueIdent inspects a *go/ast.MapType stored behind an interface without
// importing go/ast and returns its value identifier name when the key type is the
// predeclared string identifier.
//
// Takes expression (any) which is the type expression interface value.
//
// Returns string which is the value identifier name.
// Returns bool which is true when expression is map[string]<ident>.
func goASTStringMapValueIdent(expression any) (string, bool) {
	structValue, ok := GoASTStructValue(expression, goASTMapTypeName)
	if !ok {
		return "", false
	}
	keyField := structValue.FieldByName(goASTFieldKey)
	valueField := structValue.FieldByName(goASTFieldValue)
	if !keyField.IsValid() || !valueField.IsValid() || keyField.IsNil() || valueField.IsNil() {
		return "", false
	}
	keyName, ok := GoASTIdentName(keyField.Interface())
	if !ok || keyName != typefacts.NameString {
		return "", false
	}
	return GoASTIdentName(valueField.Interface())
}

// GoASTStructValue unwraps a non-nil pointer to a named struct declared in package
// go/ast.
//
// Takes value (any) which is the interface value to unwrap.
// Takes typeName (string) which is the expected struct type name.
//
// Returns reflect.Value which holds the dereferenced struct.
// Returns bool which is true when the value matches the expected go/ast struct.
func GoASTStructValue(value any, typeName string) (reflect.Value, bool) {
	if value == nil {
		return reflect.Value{}, false
	}
	reflected := reflect.ValueOf(value)
	if reflected.Kind() != reflect.Pointer || reflected.IsNil() {
		return reflect.Value{}, false
	}
	element := reflected.Elem()
	elementType := element.Type()
	if element.Kind() != reflect.Struct || elementType.PkgPath() != goASTPackagePath || elementType.Name() != typeName {
		return reflect.Value{}, false
	}
	return element, true
}
