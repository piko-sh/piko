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
	"math"
	"strconv"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/typefacts"
)

const (
	// goASTStarExprTypeName is the struct name of go/ast.StarExpr inspected via reflection
	// without importing go/ast.
	goASTStarExprTypeName = "StarExpr"

	// goASTInterfaceTypeName is the struct name of go/ast.InterfaceType inspected via
	// reflection without importing go/ast.
	goASTInterfaceTypeName = "InterfaceType"

	// goASTArrayTypeName is the struct name of go/ast.ArrayType (used for both slices and
	// arrays) inspected via reflection without importing go/ast.
	goASTArrayTypeName = "ArrayType"

	// mapLoopKeyFallbackName matches the hidden loop key variable emitted for deterministic
	// map loops in the Go stream emitter.
	mapLoopKeyFallbackName = "_pikoKey"

	// tempBufSuffix matches the stack array suffix emitted by OpLet formatters.
	tempBufSuffix = "Buf"

	// hexBase selects base-16 encoding for canonical float bit patterns.
	hexBase = 16

	// decimalBase selects base-10 encoding for canonical integers.
	decimalBase = 10

	// blankIdentName is Go's blank identifier.
	blankIdentName = "_"
)

// canonicalExprKey returns a deterministic structural key for a pure, side-effect-free
// expression. It returns ("", false) for calls, index expressions, division, modulo,
// optional chaining or any expression that may have side effects or emit prerequisite
// statements.
//
// Takes expr (ast_domain.Expression) which is the expression to classify.
//
// Returns string which identifies the expression.
// Returns bool which reports whether the expression has a canonical key.
func canonicalExprKey(expr ast_domain.Expression) (string, bool) {
	if expr == nil {
		return "", false
	}
	var builder strings.Builder
	if !writeCanonicalExprKey(&builder, expr, 0) {
		return "", false
	}
	return builder.String(), true
}

// isPureExpr reports whether expr is a pure expression accepted by canonicalExprKey.
//
// Takes expr (ast_domain.Expression) which is the expression to check.
//
// Returns bool which is true when expr is side-effect-free.
func isPureExpr(expr ast_domain.Expression) bool {
	_, ok := canonicalExprKey(expr)
	return ok
}

// isStrictlyPureAndNonPanicking reports whether expr is a literal, plain identifier or
// non-pointer member chain that cannot panic on evaluation.
//
// Takes expr (ast_domain.Expression) which is the expression to check.
//
// Returns bool which is true when expr cannot panic or have side effects.
func isStrictlyPureAndNonPanicking(expr ast_domain.Expression) bool {
	return isStrictlyPureDepth(expr, 0)
}

// isStrictlyPureDepth checks non-panicking purity with recursion bounded by
// ast_domain.MaxCloneDepth.
//
// Takes expr (ast_domain.Expression) which is the expression to examine.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether evaluation is side-effect-free and cannot panic.
func isStrictlyPureDepth(expr ast_domain.Expression, depth int) bool {
	if expr == nil || depth > ast_domain.MaxCloneDepth {
		return false
	}
	switch typed := expr.(type) {
	case *ast_domain.Identifier:
		return !isSyntheticExprAnnotation(typed.GoAnnotations)
	case *ast_domain.StringLiteral,
		*ast_domain.IntegerLiteral,
		*ast_domain.FloatLiteral,
		*ast_domain.BooleanLiteral,
		*ast_domain.NilLiteral:
		return true
	case *ast_domain.MemberExpression:
		return isNonPointerMemberChain(typed, depth)
	default:
		return false
	}
}

// isNonPointerMemberChain reports whether member accesses a direct struct field on a
// non-pointer base expression.
//
// Takes member (*ast_domain.MemberExpression) which identifies the field access.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether the field chain can be read without a pointer
// dereference.
func isNonPointerMemberChain(member *ast_domain.MemberExpression, depth int) bool {
	if member.Optional || member.Computed || isUnsafeMemberAnnotation(member.GoAnnotations) {
		return false
	}
	if _, ok := member.Property.(*ast_domain.Identifier); !ok {
		return false
	}
	if exprAnnotationMayBePointer(member.Base.GetGoAnnotation()) {
		return false
	}
	return isStrictlyPureDepth(member.Base, depth+1)
}

// exprAnnotationMayBePointer checks resolved type information before a field read.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which carries the expression's Go
// type and code generation metadata.
//
// Returns bool which reports whether annotation's resolved type is a pointer, interface,
// or unresolved type that could panic on dereference.
func exprAnnotationMayBePointer(annotation *ast_domain.GoGeneratorAnnotation) bool {
	if annotation == nil || annotation.ResolvedType == nil {
		return true
	}
	info := annotation.ResolvedType
	canonical := strings.TrimSpace(info.CanonicalTypeString)
	underlying := strings.TrimSpace(info.UnderlyingTypeString)
	if canonical == "" && underlying == "" && info.TypeExpression == nil {
		return true
	}
	if typeStringMayBePointerOrInterface(canonical) || typeStringMayBePointerOrInterface(underlying) {
		return true
	}
	return isGoASTStruct(info.TypeExpression, goASTStarExprTypeName) ||
		isGoASTStruct(info.TypeExpression, goASTInterfaceTypeName)
}

// typeStringMayBePointerOrInterface recognises Go pointer and interface spellings.
//
// Takes typeStr (string) which names the Go type.
//
// Returns bool which reports whether typeStr names a pointer or interface type.
func typeStringMayBePointerOrInterface(typeStr string) bool {
	if typeStr == "" {
		return false
	}
	return strings.HasPrefix(typeStr, "*") ||
		typeStr == "any" ||
		strings.HasPrefix(typeStr, "interface{") ||
		strings.HasPrefix(typeStr, "interface ")
}

// isHoistableLoopIterable checks whether the loop can use a nonempty guard.
//
// Takes meta (midend_dto.StreamForMeta) which describes the loop iterable.
//
// Returns bool which reports whether meta's iterable can be evaluated in a pre-loop
// non-empty guard (`len(expr) > 0` or `expr > 0`) without side effects or compile errors.
func isHoistableLoopIterable(meta midend_dto.StreamForMeta) bool {
	if !isHoistableLoopIterableDepth(meta.Iterable, 0) {
		return false
	}
	if _, isIntLit := meta.Iterable.(*ast_domain.IntegerLiteral); isIntLit {
		return meta.IsIntRange
	}
	if meta.IterableAnnotation == nil || meta.IterableAnnotation.ResolvedType == nil {
		return false
	}
	info := meta.IterableAnnotation.ResolvedType
	if meta.IsIntRange {
		return isKnownIntegerType(info)
	}
	return isKnownLenCapableType(info)
}

// isKnownIntegerType recognises integer range bounds.
//
// Takes info (*ast_domain.ResolvedTypeInfo) which holds the resolved Go type.
//
// Returns bool which reports whether info resolves to a predeclared signed or unsigned
// integer type matching Go's `expr > 0` integer-range loop guard.
func isKnownIntegerType(info *ast_domain.ResolvedTypeInfo) bool {
	if info == nil {
		return false
	}
	if canonical := strings.TrimSpace(info.CanonicalTypeString); canonical != "" {
		kind := typefacts.BasicKind(canonical)
		return kind == typefacts.KindSignedInteger || kind == typefacts.KindUnsignedInteger
	}
	if identName, ok := analysis.GoASTIdentName(info.TypeExpression); ok {
		kind := typefacts.BasicKind(identName)
		return kind == typefacts.KindSignedInteger || kind == typefacts.KindUnsignedInteger
	}
	return false
}

// isKnownLenCapableType checks whether a loop guard can use len.
//
// Takes info (*ast_domain.ResolvedTypeInfo) which holds the resolved Go type.
//
// Returns bool which reports whether info resolves to a Go slice, array, map or string
// accepted by built-in len(), rejecting channels, iter.Seq, integers and unannotated
// types.
func isKnownLenCapableType(info *ast_domain.ResolvedTypeInfo) bool {
	if info == nil || isKnownIntegerType(info) {
		return false
	}
	if canonical := strings.TrimSpace(info.CanonicalTypeString); canonical != "" {
		if typeStringSupportsLen(canonical) {
			return true
		}
		if underlying := strings.TrimSpace(info.UnderlyingTypeString); underlying != "" {
			return typeStringSupportsLen(underlying)
		}
		return false
	}
	if underlying := strings.TrimSpace(info.UnderlyingTypeString); underlying != "" {
		return typeStringSupportsLen(underlying)
	}
	if isGoASTStruct(info.TypeExpression, goASTArrayTypeName) || isGoASTStruct(info.TypeExpression, goASTMapTypeName) {
		return true
	}
	identName, ok := analysis.GoASTIdentName(info.TypeExpression)
	return ok && identName == typefacts.NameString
}

// typeStringSupportsLen recognises collection types supported by loop guards.
//
// Takes typeStr (string) which names the Go type.
//
// Returns bool which reports whether a Go type string names a slice, array, map or string
// accepted by len().
func typeStringSupportsLen(typeStr string) bool {
	if typeStr == typefacts.NameString {
		return true
	}
	if strings.HasPrefix(typeStr, "[]") || strings.HasPrefix(typeStr, "map[") {
		return true
	}
	return strings.HasPrefix(typeStr, "[") && strings.ContainsRune(typeStr, ']')
}

// isHoistableLoopIterableDepth checks the loop guard expression with bounded recursion.
//
// Takes expr (ast_domain.Expression) which is the expression to examine.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether the iterable is safe to evaluate in a loop guard.
func isHoistableLoopIterableDepth(expr ast_domain.Expression, depth int) bool {
	if expr == nil || depth > ast_domain.MaxCloneDepth {
		return false
	}
	switch typed := expr.(type) {
	case *ast_domain.Identifier:
		return !isSyntheticExprAnnotation(typed.GoAnnotations)
	case *ast_domain.IntegerLiteral:
		return true
	case *ast_domain.MemberExpression:
		if typed.Optional || typed.Computed || isUnsafeMemberAnnotation(typed.GoAnnotations) {
			return false
		}
		if _, isIdent := typed.Property.(*ast_domain.Identifier); !isIdent {
			return false
		}
		return isHoistableLoopIterableDepth(typed.Base, depth+1)
	default:
		return false
	}
}

// writeCanonicalExprKey serialises a pure expression into builder.
//
// Takes builder (*strings.Builder) which receives the canonical key.
// Takes expr (ast_domain.Expression) which is the expression to examine.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether the key was written successfully.
func writeCanonicalExprKey(builder *strings.Builder, expr ast_domain.Expression, depth int) bool {
	if expr == nil || depth > ast_domain.MaxCloneDepth {
		return false
	}
	switch typed := expr.(type) {
	case *ast_domain.Identifier:
		return writeCanonicalIdentifier(builder, typed)
	case *ast_domain.MemberExpression:
		return writeCanonicalMember(builder, typed, depth)
	case *ast_domain.StringLiteral:
		builder.WriteString("str(")
		builder.WriteString(strconv.Quote(typed.Value))
		builder.WriteByte(')')
		return true
	case *ast_domain.IntegerLiteral:
		builder.WriteString("int(")
		builder.WriteString(strconv.FormatInt(typed.Value, decimalBase))
		builder.WriteByte(')')
		return true
	case *ast_domain.FloatLiteral:
		builder.WriteString("flt(")
		builder.WriteString(strconv.FormatUint(math.Float64bits(typed.Value), hexBase))
		builder.WriteByte(')')
		return true
	case *ast_domain.BooleanLiteral:
		if typed.Value {
			builder.WriteString("bool(true)")
		} else {
			builder.WriteString("bool(false)")
		}
		return true
	case *ast_domain.NilLiteral:
		builder.WriteString("nil")
		return true
	case *ast_domain.UnaryExpression:
		return writeCanonicalUnary(builder, typed, depth)
	case *ast_domain.BinaryExpression:
		return writeCanonicalBinary(builder, typed, depth)
	default:
		return false
	}
}

// writeCanonicalIdentifier writes a scope-qualified identifier key.
//
// Takes builder (*strings.Builder) which receives the canonical key.
// Takes id (*ast_domain.Identifier) which identifies the variable reference.
//
// Returns bool which reports whether the key was written successfully.
func writeCanonicalIdentifier(builder *strings.Builder, id *ast_domain.Identifier) bool {
	if id.Name == "" || isSyntheticExprAnnotation(id.GoAnnotations) {
		return false
	}
	builder.WriteString("id(")
	builder.WriteString(id.Name)
	if id.GoAnnotations != nil {
		if id.GoAnnotations.BaseCodeGenVarName != nil {
			builder.WriteByte('|')
			builder.WriteString(*id.GoAnnotations.BaseCodeGenVarName)
		}
		if id.GoAnnotations.ResolvedType != nil && id.GoAnnotations.ResolvedType.CanonicalPackagePath != "" {
			builder.WriteByte('|')
			builder.WriteString(id.GoAnnotations.ResolvedType.CanonicalPackagePath)
		}
	}
	builder.WriteByte(')')
	return true
}

// writeCanonicalMember writes a canonical key for a non-optional, non-computed member
// selection expression.
//
// Takes builder (*strings.Builder) which receives the canonical key.
// Takes member (*ast_domain.MemberExpression) which identifies the field access.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether the key was written successfully.
func writeCanonicalMember(builder *strings.Builder, member *ast_domain.MemberExpression, depth int) bool {
	if member.Optional || member.Computed || isUnsafeMemberAnnotation(member.GoAnnotations) {
		return false
	}
	prop, ok := member.Property.(*ast_domain.Identifier)
	if !ok || prop.Name == "" {
		return false
	}
	builder.WriteString("mem(")
	if !writeCanonicalExprKey(builder, member.Base, depth+1) {
		return false
	}
	builder.WriteByte('.')
	builder.WriteString(prop.Name)
	if member.GoAnnotations != nil && member.GoAnnotations.Symbol != nil && member.GoAnnotations.Symbol.Name != "" {
		builder.WriteByte('|')
		builder.WriteString(member.GoAnnotations.Symbol.Name)
	}
	builder.WriteByte(')')
	return true
}

// writeCanonicalUnary writes a canonical key for pure unary operators.
//
// Takes builder (*strings.Builder) which receives the canonical key.
// Takes unary (*ast_domain.UnaryExpression) which holds the unary operator and its
// operand.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether the key was written successfully.
func writeCanonicalUnary(builder *strings.Builder, unary *ast_domain.UnaryExpression, depth int) bool {
	switch unary.Operator {
	case ast_domain.OpNot, ast_domain.OpNeg, ast_domain.OpTruthy:
	default:
		return false
	}
	builder.WriteString("un(")
	builder.WriteString(string(unary.Operator))
	builder.WriteByte(',')
	if !writeCanonicalExprKey(builder, unary.Right, depth+1) {
		return false
	}
	builder.WriteByte(')')
	return true
}

// writeCanonicalBinary writes a canonical key for pure, non-panicking binary operators
// (excluding division, modulo and nullish coalescing).
//
// Takes builder (*strings.Builder) which receives the canonical key.
// Takes binary (*ast_domain.BinaryExpression) which holds the binary operator and its
// operands.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether the key was written successfully.
func writeCanonicalBinary(builder *strings.Builder, binary *ast_domain.BinaryExpression, depth int) bool {
	if !isPureBinaryOperator(binary.Operator) {
		return false
	}
	builder.WriteString("bin(")
	builder.WriteString(string(binary.Operator))
	builder.WriteByte(',')
	if !writeCanonicalExprKey(builder, binary.Left, depth+1) {
		return false
	}
	builder.WriteByte(',')
	if !writeCanonicalExprKey(builder, binary.Right, depth+1) {
		return false
	}
	builder.WriteByte(')')
	return true
}

// isPureBinaryOperator identifies operators supported by expression reuse.
//
// Takes operator (ast_domain.BinaryOp) which identifies the binary operation.
//
// Returns bool which reports whether operator cannot divide by zero or emit prerequisite
// control flow.
func isPureBinaryOperator(operator ast_domain.BinaryOp) bool {
	switch operator {
	case ast_domain.OpEq,
		ast_domain.OpNe,
		ast_domain.OpLooseEq,
		ast_domain.OpLooseNe,
		ast_domain.OpGt,
		ast_domain.OpLt,
		ast_domain.OpGe,
		ast_domain.OpLe,
		ast_domain.OpAnd,
		ast_domain.OpOr,
		ast_domain.OpPlus,
		ast_domain.OpMinus,
		ast_domain.OpMul:
		return true
	default:
		return false
	}
}

// isSyntheticExprAnnotation detects client-only placeholders.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which carries the expression's Go
// type and code generation metadata.
//
// Returns bool which reports whether annotation marks a client-only synthetic placeholder
// ($event, $form).
func isSyntheticExprAnnotation(annotation *ast_domain.GoGeneratorAnnotation) bool {
	if annotation == nil || annotation.ResolvedType == nil {
		return false
	}
	return annotation.ResolvedType.IsSynthetic
}

// isUnsafeMemberAnnotation checks whether field access needs runtime handling.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which carries the expression's Go
// type and code generation metadata.
//
// Returns bool which reports whether a MemberExpression annotation requires map indexing
// or runtime safety checks.
func isUnsafeMemberAnnotation(annotation *ast_domain.GoGeneratorAnnotation) bool {
	if annotation == nil {
		return false
	}
	return annotation.IsMapAccess || annotation.NeedsRuntimeSafetyCheck
}

// collectFreeIdentifiers adds every free root identifier referenced by expr into out. For
// a member chain such as a.B.C, only root identifier a (and its resolved Go codegen root
// when set) is recorded.
//
// Takes expr (ast_domain.Expression) which is the expression to inspect.
// Takes out (map[string]struct{}) which receives referenced identifier names.
//
// Returns bool which reports whether the depth limit left the set of names incomplete.
func collectFreeIdentifiers(expr ast_domain.Expression, out map[string]struct{}) bool {
	return collectFreeIdentifiersDepth(expr, out, 0)
}

// collectFreeIdentifiersDepth walks expr with bounded recursion.
//
// Takes expr (ast_domain.Expression) which is the expression to examine.
// Takes out (map[string]struct{}) which receives the referenced names.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectFreeIdentifiersDepth(expr ast_domain.Expression, out map[string]struct{}, depth int) bool {
	if expr == nil || out == nil {
		return false
	}
	if depth > ast_domain.MaxCloneDepth {
		return true
	}
	nextDepth := depth + 1
	switch typed := expr.(type) {
	case *ast_domain.Identifier:
		recordIdentifierNames(typed, out)
		return false
	case *ast_domain.MemberExpression:
		return collectMemberFreeIdentifiers(typed, out, nextDepth)
	case *ast_domain.IndexExpression:
		return collectIndexFreeIdentifiers(typed, out, nextDepth)
	case *ast_domain.UnaryExpression:
		return collectFreeIdentifiersDepth(typed.Right, out, nextDepth)
	case *ast_domain.BinaryExpression:
		return collectFreeIdentifiersDepth(typed.Left, out, nextDepth) ||
			collectFreeIdentifiersDepth(typed.Right, out, nextDepth)
	case *ast_domain.CallExpression:
		return collectCallFreeIdentifiers(typed, out, nextDepth)
	case *ast_domain.TernaryExpression:
		return collectFreeIdentifiersDepth(typed.Condition, out, nextDepth) ||
			collectFreeIdentifiersDepth(typed.Consequent, out, nextDepth) ||
			collectFreeIdentifiersDepth(typed.Alternate, out, nextDepth)
	case *ast_domain.ForInExpression:
		return collectFreeIdentifiersDepth(typed.Collection, out, nextDepth)
	default:
		return collectCompositeFreeIdentifiers(expr, out, nextDepth)
	}
}

// collectMemberFreeIdentifiers collects free identifiers from a MemberExpression.
//
// Takes member (*ast_domain.MemberExpression) which identifies the field access.
// Takes out (map[string]struct{}) which receives the referenced names.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectMemberFreeIdentifiers(member *ast_domain.MemberExpression, out map[string]struct{}, depth int) bool {
	if collectFreeIdentifiersDepth(member.Base, out, depth) {
		return true
	}
	if member.Computed {
		return collectFreeIdentifiersDepth(member.Property, out, depth)
	}
	if _, isIdent := member.Property.(*ast_domain.Identifier); !isIdent {
		return collectFreeIdentifiersDepth(member.Property, out, depth)
	}
	return false
}

// collectCallFreeIdentifiers collects free identifiers from a CallExpression.
//
// Takes call (*ast_domain.CallExpression) which holds the callee and arguments.
// Takes out (map[string]struct{}) which receives the referenced names.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectCallFreeIdentifiers(call *ast_domain.CallExpression, out map[string]struct{}, depth int) bool {
	if collectFreeIdentifiersDepth(call.Callee, out, depth) {
		return true
	}
	for _, arg := range call.Args {
		if collectFreeIdentifiersDepth(arg, out, depth) {
			return true
		}
	}
	return false
}

// recordIdentifierNames records both the template identifier name and the root Go
// identifier from BaseCodeGenVarName when present.
//
// Takes id (*ast_domain.Identifier) which identifies the variable reference.
// Takes out (map[string]struct{}) which receives the referenced names.
func recordIdentifierNames(id *ast_domain.Identifier, out map[string]struct{}) {
	if id.Name != "" && id.Name != blankIdentName {
		out[id.Name] = struct{}{}
	}
	if id.GoAnnotations == nil || id.GoAnnotations.BaseCodeGenVarName == nil {
		return
	}
	codeGenVar := *id.GoAnnotations.BaseCodeGenVarName
	if codeGenVar == "" || codeGenVar == blankIdentName {
		return
	}
	root, _, _ := strings.Cut(codeGenVar, ".")
	if root != "" && root != blankIdentName {
		out[root] = struct{}{}
	}
}

// collectIndexFreeIdentifiers collects free identifiers from an IndexExpression.
//
// Takes indexExpr (*ast_domain.IndexExpression) which holds the indexed expression and
// its indices.
// Takes out (map[string]struct{}) which receives the referenced names.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectIndexFreeIdentifiers(indexExpr *ast_domain.IndexExpression, out map[string]struct{}, depth int) bool {
	if collectFreeIdentifiersDepth(indexExpr.Base, out, depth) {
		return true
	}
	if collectFreeIdentifiersDepth(indexExpr.Index, out, depth) {
		return true
	}
	for position, indexExpression := range indexExpr.Indices {
		if position > 0 || indexExpression != indexExpr.Index {
			if collectFreeIdentifiersDepth(indexExpression, out, depth) {
				return true
			}
		}
	}
	return false
}

// collectCompositeFreeIdentifiers handles literals and external expression types with
// child expressions.
//
// Takes expr (ast_domain.Expression) which is the expression to examine.
// Takes out (map[string]struct{}) which receives the referenced names.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectCompositeFreeIdentifiers(expr ast_domain.Expression, out map[string]struct{}, depth int) bool {
	switch typed := expr.(type) {
	case *ast_domain.TemplateLiteral:
		return collectTemplateLiteralFreeIdentifiers(typed, out, depth)
	case *ast_domain.ObjectLiteral:
		return collectObjectLiteralFreeIdentifiers(typed, out, depth)
	case *ast_domain.ArrayLiteral:
		return collectExprSliceFreeIdentifiers(typed.Elements, out, depth)
	case ast_domain.ExpressionWithChildren:
		truncated := false
		typed.ChildExpressions(func(child ast_domain.Expression) {
			if !truncated && collectFreeIdentifiersDepth(child, out, depth) {
				truncated = true
			}
		})
		return truncated
	default:
		return false
	}
}

// collectObjectLiteralFreeIdentifiers collects free identifiers from map values in
// literal.
//
// Takes literal (*ast_domain.ObjectLiteral) which holds object key-value pairs.
// Takes out (map[string]struct{}) which receives the referenced names.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectObjectLiteralFreeIdentifiers(
	literal *ast_domain.ObjectLiteral,
	out map[string]struct{},
	depth int,
) bool {
	for _, value := range literal.Pairs {
		if collectFreeIdentifiersDepth(value, out, depth) {
			return true
		}
	}
	return false
}

// collectExprSliceFreeIdentifiers collects free identifiers from every item in exprs.
//
// Takes exprs ([]ast_domain.Expression) which holds the expressions to inspect.
// Takes out (map[string]struct{}) which receives the referenced names.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectExprSliceFreeIdentifiers(
	exprs []ast_domain.Expression,
	out map[string]struct{},
	depth int,
) bool {
	for _, element := range exprs {
		if collectFreeIdentifiersDepth(element, out, depth) {
			return true
		}
	}
	return false
}

// collectTemplateLiteralFreeIdentifiers collects free identifiers from dynamic parts of
// literal.
//
// Takes literal (*ast_domain.TemplateLiteral) which holds static and dynamic parts.
// Takes out (map[string]struct{}) which receives the referenced names.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectTemplateLiteralFreeIdentifiers(
	literal *ast_domain.TemplateLiteral,
	out map[string]struct{},
	depth int,
) bool {
	for index := range literal.Parts {
		if !literal.Parts[index].IsLiteral && collectFreeIdentifiersDepth(literal.Parts[index].Expression, out, depth) {
			return true
		}
	}
	return false
}

// collectNodeFreeIdentifiers conservatively walks every node in a template subtree (such
// as an OpTreeHole or dynamic SVG fallback) and records all referenced identifiers and
// partial invocation variables.
//
// Takes node (*ast_domain.TemplateNode) which identifies the source template node.
// Takes out (map[string]struct{}) which receives the referenced names.
//
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectNodeFreeIdentifiers(node *ast_domain.TemplateNode, out map[string]struct{}) bool {
	return collectNodeFreeIdentifiersDepth(node, out, 0)
}

// collectNodeFreeIdentifiersDepth walks node's subtree with bounded recursion.
//
// Takes node (*ast_domain.TemplateNode) which identifies the source template node.
// Takes out (map[string]struct{}) which receives the referenced names.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which is true when node or expression nesting exceeds
// ast_domain.MaxCloneDepth.
func collectNodeFreeIdentifiersDepth(node *ast_domain.TemplateNode, out map[string]struct{}, depth int) bool {
	if node == nil || out == nil {
		return false
	}
	if depth > ast_domain.MaxCloneDepth {
		return true
	}
	truncated := false
	ast_domain.WalkNodeExpressions(node, func(expr ast_domain.Expression) {
		if !truncated && collectFreeIdentifiers(expr, out) {
			truncated = true
		}
	})
	if truncated {
		return true
	}
	if collectNodeAnnotationIdentifiers(node.GoAnnotations, out) {
		return true
	}
	for _, child := range node.Children {
		if collectNodeFreeIdentifiersDepth(child, out, depth+1) {
			return true
		}
	}
	return false
}

// collectNodeAnnotationIdentifiers collects identifiers from node's key expression and
// partial invocation metadata.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which carries node metadata.
// Takes out (map[string]struct{}) which receives the referenced names.
//
// Returns bool which is true when key expression traversal exceeded
// ast_domain.MaxCloneDepth.
func collectNodeAnnotationIdentifiers(
	annotation *ast_domain.GoGeneratorAnnotation,
	out map[string]struct{},
) bool {
	if annotation == nil {
		return false
	}
	if annotation.EffectiveKeyExpression != nil && collectFreeIdentifiers(annotation.EffectiveKeyExpression, out) {
		return true
	}
	if info := annotation.PartialInfo; info != nil && info.InvocationKey != "" {
		recordPartialVarNames(info.PartialPackageName, info.InvocationKey, out)
	}
	return false
}

// collectOpFreeIdentifiers records every identifier referenced by op and any side-table
// metadata entry it points to.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
// Takes out (map[string]struct{}) which receives the referenced names.
//
// Returns bool which reports whether the depth limit left the set of names incomplete.
func collectOpFreeIdentifiers(
	program *midend_dto.StreamProgram,
	op midend_dto.StreamOp,
	out map[string]struct{},
) bool {
	switch op.Kind {
	case midend_dto.OpWriteExpr,
		midend_dto.OpBoolAttr,
		midend_dto.OpLet,
		midend_dto.OpIfBegin,
		midend_dto.OpElseIf,
		midend_dto.OpLocaleHref,
		midend_dto.OpContentSlot:
		return collectFreeIdentifiers(op.Expr, out)
	case midend_dto.OpForBegin:
		if collectFreeIdentifiers(op.Expr, out) {
			return true
		}
		if int(op.MetaIndex) < len(program.ForMetas) {
			return collectFreeIdentifiers(program.ForMetas[op.MetaIndex].Iterable, out)
		}
	case midend_dto.OpClassDynamic, midend_dto.OpStyleDynamic, midend_dto.OpEventAttrDynamic:
		if collectFreeIdentifiers(op.Expr, out) {
			return true
		}
		return collectAttrMetaFreeIdentifiers(program, op.MetaIndex, out)
	case midend_dto.OpPartialCall:
		return collectPartialMetaFreeIdentifiers(program, op.MetaIndex, out)
	case midend_dto.OpDynamicSVGCall:
		return collectDynamicSVGRefFreeIdentifiers(program, op.MetaIndex, out)
	case midend_dto.OpTreeHole:
		return collectNodeFreeIdentifiers(op.Node, out)
	default:
	}
	return false
}

// collectAttrMetaFreeIdentifiers collects free identifiers from one StreamAttrMeta entry.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
// Takes metaIndex (uint32) which selects the instruction's metadata entry.
// Takes out (map[string]struct{}) which receives the referenced names.
//
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectAttrMetaFreeIdentifiers(
	program *midend_dto.StreamProgram,
	metaIndex uint32,
	out map[string]struct{},
) bool {
	if int(metaIndex) >= len(program.AttrMetas) {
		return false
	}
	meta := program.AttrMetas[metaIndex]
	if collectFreeIdentifiers(meta.ShowExpr, out) {
		return true
	}
	if meta.ClassParts != nil && collectFreeIdentifiers(meta.ClassParts, out) {
		return true
	}
	if meta.StyleDeclarations != nil && collectFreeIdentifiers(meta.StyleDeclarations, out) {
		return true
	}
	return meta.EventDirective != nil && collectFreeIdentifiers(meta.EventDirective.Expression, out)
}

// collectPartialMetaFreeIdentifiers collects free identifiers from PassedProps of one
// StreamPartialCallMeta entry.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
// Takes metaIndex (uint32) which selects the instruction's metadata entry.
// Takes out (map[string]struct{}) which receives the referenced names.
//
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectPartialMetaFreeIdentifiers(
	program *midend_dto.StreamProgram,
	metaIndex uint32,
	out map[string]struct{},
) bool {
	if int(metaIndex) >= len(program.PartialCalls) {
		return false
	}
	meta := program.PartialCalls[metaIndex]
	if meta.Invocation == nil {
		return false
	}
	for _, passed := range meta.Invocation.PassedProps {
		if collectFreeIdentifiers(passed.Expression, out) {
			return true
		}
	}
	return false
}

// collectDynamicSVGRefFreeIdentifiers collects free identifiers from one
// StreamDynamicSVGRef entry.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
// Takes metaIndex (uint32) which selects the instruction's metadata entry.
// Takes out (map[string]struct{}) which receives the referenced names.
//
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectDynamicSVGRefFreeIdentifiers(
	program *midend_dto.StreamProgram,
	metaIndex uint32,
	out map[string]struct{},
) bool {
	if int(metaIndex) >= len(program.DynamicSVGRefs) {
		return false
	}
	ref := program.DynamicSVGRefs[metaIndex]
	if collectFreeIdentifiers(ref.SrcExpr, out) || collectNodeFreeIdentifiers(ref.FallbackNode, out) {
		return true
	}
	for index := range ref.DynamicAttrs {
		if collectDynamicSVGAttrFreeIdentifiers(&ref.DynamicAttrs[index], out) {
			return true
		}
	}
	return false
}

// collectDynamicSVGAttrFreeIdentifiers collects free identifiers from one dynamic SVG
// attribute entry.
//
// Takes attr (*midend_dto.StreamDynamicSVGAttr) which describes the attribute.
// Takes out (map[string]struct{}) which receives the referenced names.
//
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectDynamicSVGAttrFreeIdentifiers(
	attr *midend_dto.StreamDynamicSVGAttr,
	out map[string]struct{},
) bool {
	if attr.IsBool {
		return collectFreeIdentifiers(attr.BoolExpr, out)
	}
	for opIndex := range attr.ValueOps {
		if collectFreeIdentifiers(attr.ValueOps[opIndex].Expr, out) {
			return true
		}
	}
	return false
}

// collectProgramIdentifiers gathers every identifier referenced or declared in program so
// generated temporary names never collide with existing bindings.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
//
// Returns map[string]struct{} which contains the reserved names, or nil when identifier
// collection was truncated.
// Returns bool which reports whether traversal exceeded ast_domain.MaxCloneDepth.
func collectProgramIdentifiers(program *midend_dto.StreamProgram) (map[string]struct{}, bool) {
	used := make(map[string]struct{})
	if program == nil {
		return used, false
	}
	for index := range program.Ops {
		op := program.Ops[index]
		if op.Kind == midend_dto.OpLet && op.Name != "" && op.Name != blankIdentName {
			used[op.Name] = struct{}{}
			used[op.Name+tempBufSuffix] = struct{}{}
		}
		if collectOpFreeIdentifiers(program, op, used) {
			return nil, true
		}
	}
	for index := range program.ForMetas {
		meta := &program.ForMetas[index]
		if meta.IndexVar != "" {
			used[meta.IndexVar] = struct{}{}
		}
		if meta.ItemVar != "" {
			used[meta.ItemVar] = struct{}{}
		}
	}
	for index := range program.PartialCalls {
		meta := program.PartialCalls[index]
		dataVar, propsVar, metaVar, errVar := partialVarNames(meta)
		addNonEmptyName(used, dataVar)
		addNonEmptyName(used, propsVar)
		addNonEmptyName(used, metaVar)
		addNonEmptyName(used, errVar)
	}
	return used, false
}

// partialVarNames returns the Go local variable names emitted by emitInBodyPartialRender
// for meta, matching driven_code_emitter_go_stream.
//
// Takes meta (midend_dto.StreamPartialCallMeta) which describes the partial invocation.
//
// Returns dataVar (string) which names the partial data variable.
// Returns propsVar (string) which names the props variable.
// Returns metaVar (string) which names the metadata variable.
// Returns errVar (string) which names the error variable.
func partialVarNames(meta midend_dto.StreamPartialCallMeta) (dataVar, propsVar, metaVar, errVar string) {
	pkgName := ""
	if meta.Invocation != nil && meta.Invocation.PartialHashedName != "" {
		pkgName = meta.Invocation.PartialHashedName
	} else if meta.Component != nil {
		pkgName = meta.Component.HashedName
	}
	key := meta.InvocationKey
	if key == "" && meta.Invocation != nil {
		key = meta.Invocation.InvocationKey
	}
	if key == "" {
		return "", "", "", ""
	}
	propsVar = "props_" + key
	if pkgName != "" {
		dataVar = pkgName + "Data_" + key
		metaVar = pkgName + "Meta_" + key
		errVar = pkgName + "Err_" + key
	}
	return dataVar, propsVar, metaVar, errVar
}

// recordPartialVarNames reserves the invocation's props name when a key exists. A package
// name also reserves the data, metadata and error names.
//
// Takes pkgName (string) which is the partial's hashed package name.
// Takes key (string) which identifies the partial invocation.
// Takes out (map[string]struct{}) which receives the referenced names.
func recordPartialVarNames(pkgName, key string, out map[string]struct{}) {
	if key == "" {
		return
	}
	out["props_"+key] = struct{}{}
	if pkgName != "" {
		out[pkgName+"Data_"+key] = struct{}{}
		out[pkgName+"Meta_"+key] = struct{}{}
		out[pkgName+"Err_"+key] = struct{}{}
	}
}

// addNonEmptyName inserts name into target when non-empty and not "_".
//
// Takes target (map[string]struct{}) which holds the set of names.
// Takes name (string) which identifies the variable.
func addNonEmptyName(target map[string]struct{}, name string) {
	if name != "" && name != blankIdentName {
		target[name] = struct{}{}
	}
}

// isPartialPureMetadata checks the partial's recorded render effects.
//
// Takes meta (midend_dto.StreamPartialCallMeta) which describes the partial invocation.
//
// Returns bool which reports whether meta proves a side-effect-free partial Render call
// with empty metadata and nil error.
func isPartialPureMetadata(meta midend_dto.StreamPartialCallMeta) bool {
	if !meta.ReturnsNilError || !meta.ReturnsEmptyMeta {
		return false
	}
	if meta.IsDefaultRender {
		return true
	}
	return meta.Component != nil && meta.Component.RenderPurity.IsSideEffectFree
}

// allPassedPropsPure checks expressions supplied to a partial.
//
// Takes meta (midend_dto.StreamPartialCallMeta) which describes the partial invocation.
//
// Returns bool which reports whether every PassedProps expression on meta is
// side-effect-free.
func allPassedPropsPure(meta midend_dto.StreamPartialCallMeta) bool {
	if meta.Invocation == nil {
		return true
	}
	for _, passed := range meta.Invocation.PassedProps {
		if passed.Expression != nil && !isPureExpr(passed.Expression) {
			return false
		}
	}
	return true
}

// letKindForFormat maps a stack-buffer-optimisable OpWriteExpr format to its matching
// StreamLetKind.
//
// Takes format (midend_dto.StreamExprFormat) which selects the expression's output
// format.
//
// Returns midend_dto.StreamLetKind which selects the temporary binding operation.
// Returns bool which reports whether the format supports a binding.
func letKindForFormat(format midend_dto.StreamExprFormat) (midend_dto.StreamLetKind, bool) {
	switch format {
	case midend_dto.ExprFormatInt64:
		return midend_dto.LetKindFormatInt64, true
	case midend_dto.ExprFormatUint64:
		return midend_dto.LetKindFormatUint64, true
	case midend_dto.ExprFormatEscapedString:
		return midend_dto.LetKindFormatEscaped, true
	case midend_dto.ExprFormatFNVInt64:
		return midend_dto.LetKindFormatFNVInt64, true
	case midend_dto.ExprFormatFNVString:
		return midend_dto.LetKindFormatFNVString, true
	default:
		return 0, false
	}
}

// makeTempIdent constructs a synthetic Identifier carrying BaseCodeGenVarName so both
// mechanical and full expression emitters resolve it directly.
//
// Takes name (string) which identifies the variable.
//
// Returns *ast_domain.Identifier which references the generated variable.
func makeTempIdent(name string) *ast_domain.Identifier {
	var annotation ast_domain.GoGeneratorAnnotation
	annotation.BaseCodeGenVarName = new(name)
	var identifier ast_domain.Identifier
	identifier.Name = name
	identifier.GoAnnotations = &annotation
	return &identifier
}

// nextUniqueTempName picks the next unused temporary variable name with prefix whose
// stack buffer partner (<name>Buf) is also unused, and records both.
//
// Takes prefix (string) which starts each generated name.
// Takes counter (*int) which tracks the next candidate suffix.
// Takes used (map[string]struct{}) which records names already reserved.
//
// Returns string which holds the newly reserved name.
func nextUniqueTempName(prefix string, counter *int, used map[string]struct{}) string {
	for {
		*counter++
		candidate := prefix + strconv.Itoa(*counter)
		bufCandidate := candidate + tempBufSuffix
		if _, exists := used[candidate]; exists {
			continue
		}
		if _, exists := used[bufCandidate]; exists {
			continue
		}
		used[candidate] = struct{}{}
		used[bufCandidate] = struct{}{}
		return candidate
	}
}

// exprSharesAnyName checks a reference against a set of blocked names.
//
// Takes expr (ast_domain.Expression) which is the expression to examine.
// Takes blocked (map[string]struct{}) which lists names that prevent moving the
// expression.
//
// Returns bool which reports whether any free identifier of expr appears in blocked, or
// true when identifier collection exceeded ast_domain.MaxCloneDepth.
func exprSharesAnyName(expr ast_domain.Expression, blocked map[string]struct{}) bool {
	if len(blocked) == 0 {
		return false
	}
	names := make(map[string]struct{})
	if collectFreeIdentifiers(expr, names) {
		return true
	}
	for name := range names {
		if _, found := blocked[name]; found {
			return true
		}
	}
	return false
}

// opIsSideEffectOrErrorBarrier identifies instructions that constrain evaluation order.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
//
// Returns bool which reports whether op can mutate observable state, abort rendering, or
// return an error so optimisations must not hoist or reuse values across it.
func opIsSideEffectOrErrorBarrier(program *midend_dto.StreamProgram, op midend_dto.StreamOp) bool {
	switch op.Kind {
	case midend_dto.OpTreeHole, midend_dto.OpDynamicSVGCall, midend_dto.OpContentSlot:
		return true
	case midend_dto.OpPartialCall:
		if program == nil || int(op.MetaIndex) >= len(program.PartialCalls) {
			return true
		}
		meta := program.PartialCalls[op.MetaIndex]
		return !isPartialPureMetadata(meta) || !allPassedPropsPure(meta)
	case midend_dto.OpWriteExpr,
		midend_dto.OpBoolAttr,
		midend_dto.OpLet,
		midend_dto.OpIfBegin,
		midend_dto.OpElseIf,
		midend_dto.OpLocaleHref:
		return exprContainsCall(op.Expr)
	case midend_dto.OpForBegin:
		if exprContainsCall(op.Expr) {
			return true
		}
		return program != nil && int(op.MetaIndex) < len(program.ForMetas) &&
			exprContainsCall(program.ForMetas[op.MetaIndex].Iterable)
	case midend_dto.OpClassDynamic, midend_dto.OpStyleDynamic, midend_dto.OpEventAttrDynamic:
		if exprContainsCall(op.Expr) {
			return true
		}
		return attrMetaContainsCall(program, op.MetaIndex)
	default:
		return false
	}
}

// attrMetaContainsCall checks calls in attribute metadata.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
// Takes metaIndex (uint32) which selects the instruction's metadata entry.
//
// Returns bool which reports whether any expression stored in AttrMetas[metaIndex]
// contains a function or method call.
func attrMetaContainsCall(program *midend_dto.StreamProgram, metaIndex uint32) bool {
	if program == nil || int(metaIndex) >= len(program.AttrMetas) {
		return false
	}
	meta := program.AttrMetas[metaIndex]
	if exprContainsCall(meta.ShowExpr) {
		return true
	}
	if meta.ClassParts != nil && exprContainsCall(meta.ClassParts) {
		return true
	}
	if meta.StyleDeclarations != nil && exprContainsCall(meta.StyleDeclarations) {
		return true
	}
	return meta.EventDirective != nil && exprContainsCall(meta.EventDirective.Expression)
}

// exprContainsCall scans an expression for possible calls.
//
// Takes expr (ast_domain.Expression) which is the expression to examine.
//
// Returns bool which reports whether expr contains any CallExpression or exceeds
// ast_domain.MaxCloneDepth (failing closed).
func exprContainsCall(expr ast_domain.Expression) bool {
	return exprContainsCallDepth(expr, 0)
}

// exprContainsCallDepth walks expr with bounded recursion to detect calls.
//
// Takes expr (ast_domain.Expression) which is the expression to examine.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether a call is present or the depth limit was exceeded.
func exprContainsCallDepth(expr ast_domain.Expression, depth int) bool {
	if expr == nil {
		return false
	}
	if depth > ast_domain.MaxCloneDepth {
		return true
	}
	nextDepth := depth + 1
	switch typed := expr.(type) {
	case *ast_domain.CallExpression:
		return true
	case *ast_domain.MemberExpression:
		return exprContainsCallDepth(typed.Base, nextDepth) ||
			exprContainsCallDepth(typed.Property, nextDepth)
	case *ast_domain.UnaryExpression:
		return exprContainsCallDepth(typed.Right, nextDepth)
	case *ast_domain.BinaryExpression:
		return exprContainsCallDepth(typed.Left, nextDepth) ||
			exprContainsCallDepth(typed.Right, nextDepth)
	case *ast_domain.TernaryExpression:
		return exprContainsCallDepth(typed.Condition, nextDepth) ||
			exprContainsCallDepth(typed.Consequent, nextDepth) ||
			exprContainsCallDepth(typed.Alternate, nextDepth)
	default:
		return compositeExprContainsCall(expr, nextDepth)
	}
}

// compositeExprContainsCall checks index, template, object, array, and child-bearing
// expressions for nested CallExpression nodes.
//
// Takes expr (ast_domain.Expression) which is the expression to examine.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether a child may contain a call.
func compositeExprContainsCall(expr ast_domain.Expression, depth int) bool {
	switch typed := expr.(type) {
	case *ast_domain.IndexExpression:
		return indexExprContainsCall(typed, depth)
	case *ast_domain.TemplateLiteral:
		return templateLiteralContainsCall(typed, depth)
	case *ast_domain.ObjectLiteral:
		for _, value := range typed.Pairs {
			if exprContainsCallDepth(value, depth) {
				return true
			}
		}
		return false
	case *ast_domain.ArrayLiteral:
		return exprSliceContainsCall(typed.Elements, depth)
	case ast_domain.ExpressionWithChildren:
		found := false
		typed.ChildExpressions(func(child ast_domain.Expression) {
			if !found && exprContainsCallDepth(child, depth) {
				found = true
			}
		})
		return found
	default:
		return false
	}
}

// indexExprContainsCall checks the operands of an indexed access.
//
// Takes indexExpr (*ast_domain.IndexExpression) which holds the indexed expression and
// its indices.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether base, index, or any multi-index contains a call.
func indexExprContainsCall(indexExpr *ast_domain.IndexExpression, depth int) bool {
	return exprContainsCallDepth(indexExpr.Base, depth) ||
		exprContainsCallDepth(indexExpr.Index, depth) ||
		exprSliceContainsCall(indexExpr.Indices, depth)
}

// templateLiteralContainsCall checks interpolated expressions for calls.
//
// Takes literal (*ast_domain.TemplateLiteral) which holds the template's static and
// dynamic parts.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether any dynamic part of literal contains a call.
func templateLiteralContainsCall(literal *ast_domain.TemplateLiteral, depth int) bool {
	for index := range literal.Parts {
		if !literal.Parts[index].IsLiteral && exprContainsCallDepth(literal.Parts[index].Expression, depth) {
			return true
		}
	}
	return false
}

// exprSliceContainsCall scans expressions for possible calls.
//
// Takes exprs ([]ast_domain.Expression) which contains the expressions to scan.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether any expression in exprs contains a call.
func exprSliceContainsCall(exprs []ast_domain.Expression, depth int) bool {
	for _, item := range exprs {
		if exprContainsCallDepth(item, depth) {
			return true
		}
	}
	return false
}

// isNameShadowed checks active lexical scopes for a binding.
//
// Takes name (string) which identifies the variable.
// Takes shadowStack ([]map[string]struct{}) which tracks names bound by enclosing blocks.
//
// Returns bool which reports whether name appears in any active lexical shadow frame.
func isNameShadowed(name string, shadowStack []map[string]struct{}) bool {
	if name == "" {
		return false
	}
	for index := range shadowStack {
		if _, found := shadowStack[index][name]; found {
			return true
		}
	}
	return false
}
