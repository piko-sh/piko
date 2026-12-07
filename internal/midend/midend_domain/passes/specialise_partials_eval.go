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
	"maps"
	"math"
	"slices"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/typefacts"
)

const (
	// maxConstEvalSteps bounds recursive PureValueExpr evaluation steps per field.
	maxConstEvalSteps = 256

	// maxFoldedStringBytes caps string lengths produced by constant '+' folding so repeated
	// concatenations stay strictly bounded.
	maxFoldedStringBytes = 64 * 1024

	// maxPropLookupKeys is the upper bound on alias keys generated per passed prop
	// (GoFieldName, raw propName and PascalCase propName).
	maxPropLookupKeys = 3

	// partialDataVarSuffix separates a partial hashed package name from its invocation key
	// in generated Go state variable names.
	partialDataVarSuffix = "Data_"
)

// constValueKind identifies the primitive type stored inside a constValue.
type constValueKind uint8

const (
	// constKindString holds a folded string literal value.
	constKindString constValueKind = iota + 1

	// constKindInt holds a folded signed integer literal value.
	constKindInt

	// constKindBool holds a folded boolean literal value.
	constKindBool
)

// constValue holds one compile-time evaluated constant value from a PureValueExpr.
type constValue struct {
	// stringVal stores the string payload when kind is constKindString.
	stringVal string

	// intType stores the canonical integer type when known from a typed prop expression, or
	// empty when untyped.
	intType string

	// intVal stores the integer payload when kind is constKindInt.
	intVal int64

	// kind identifies which payload field is active.
	kind constValueKind

	// boolVal stores the boolean payload when kind is constKindBool.
	boolVal bool

	// computedAdd reports whether an integer constant was produced by '+'.
	computedAdd bool
}

// specialisedField describes how one partial Response field read should be rewritten.
type specialisedField struct {
	// passThrough holds a pure caller expression when isConst is false.
	passThrough ast_domain.Expression

	// passThroughRootVar names the Go identifier at the root of passThrough so inner loop
	// shadowing can be detected.
	passThroughRootVar string

	// passThroughType holds the canonical Go type of passThrough.
	passThroughType string

	// constant holds the evaluated literal when isConst is true.
	constant constValue

	// isConst distinguishes compile-time constant folding from prop pass-through.
	isConst bool
}

// invocationSpecialisation holds all foldable fields for one partial invocation.
type invocationSpecialisation struct {
	// fields maps Response struct field names to their specialised replacements.
	fields map[string]specialisedField

	// invocationKey identifies the partial invocation for shadow tracking.
	invocationKey string
}

// buildInvocationSpecialisations evaluates PureRenderSummary fields for every eligible
// side-effect-free partial invocation.
//
// Takes invocations ([]*annotator_dto.PartialInvocation) which lists call sites.
// Takes components (map[string]*annotator_dto.VirtualComponent) which maps hashed names
// to components.
//
// Returns map[string]*invocationSpecialisation which is keyed by generated state variable
// name.
func buildInvocationSpecialisations(
	invocations []*annotator_dto.PartialInvocation,
	components map[string]*annotator_dto.VirtualComponent,
) map[string]*invocationSpecialisation {
	result := make(map[string]*invocationSpecialisation)
	for _, invocation := range invocations {
		if invocation == nil || invocation.PartialHashedName == "" || invocation.InvocationKey == "" {
			continue
		}
		targetComponent := components[invocation.PartialHashedName]
		if !isSpecialisableComponent(targetComponent) {
			continue
		}

		constEnv, passThroughEnv := extractPassedPropEnvs(invocation.PassedProps)
		fields := evaluateSummaryFields(targetComponent.PureRenderSummary, constEnv, passThroughEnv)
		if len(fields) == 0 {
			continue
		}

		dataVar := invocation.PartialHashedName + partialDataVarSuffix + invocation.InvocationKey
		result[dataVar] = &invocationSpecialisation{
			fields:        fields,
			invocationKey: invocation.InvocationKey,
		}
	}
	return result
}

// isSpecialisableComponent checks whether a partial's render summary can supply field
// replacements.
//
// Takes component (*annotator_dto.VirtualComponent) which describes the partial
// component.
//
// Returns bool which requires a populated summary, side-effect-free rendering, a nil
// error and empty metadata.
func isSpecialisableComponent(component *annotator_dto.VirtualComponent) bool {
	return component != nil &&
		component.RenderPurity.IsSideEffectFree &&
		component.RenderPurity.ReturnsNilError &&
		component.RenderPurity.ReturnsEmptyMeta &&
		component.PureRenderSummary != nil &&
		len(component.PureRenderSummary.Fields) > 0
}

// extractPassedPropEnvs splits PassedProps into constant primitive values and pure
// pass-through caller expressions indexed by Go field name and prop name.
//
// Takes passedProps (map[string]ast_domain.PropValue) which maps prop names to the
// arguments of the invocation.
//
// Returns map[string]constValue which maps prop and field names to constants.
// Returns map[string]specialisedField which maps prop and field names to pure caller
// expressions.
func extractPassedPropEnvs(
	passedProps map[string]ast_domain.PropValue,
) (map[string]constValue, map[string]specialisedField) {
	constEnv := make(map[string]constValue, len(passedProps)*2)
	passThroughEnv := make(map[string]specialisedField, len(passedProps)*2)

	for _, propName := range slices.Sorted(maps.Keys(passedProps)) {
		passed := passedProps[propName]
		if passed.Expression == nil {
			continue
		}
		keys := propLookupKeys(propName, passed.GoFieldName)
		if constant, ok := extractConstExpr(passed.Expression); ok {
			for _, key := range keys {
				constEnv[key] = constant
			}
			continue
		}
		if passField, ok := extractPassThroughProp(passed.Expression); ok {
			for _, key := range keys {
				passThroughEnv[key] = passField
			}
		}
	}

	return constEnv, passThroughEnv
}

// propLookupKeys finds the distinct names that identify a passed prop.
//
// Takes propName (string) which names the template prop.
// Takes goFieldName (string) which names the generated Go field.
//
// Returns []string which lists the distinct Go and template names for the prop.
func propLookupKeys(propName, goFieldName string) []string {
	keys := make([]string, 0, maxPropLookupKeys)
	if goFieldName != "" {
		keys = append(keys, goFieldName)
	}
	if propName != "" && !slices.Contains(keys, propName) {
		keys = append(keys, propName)
	}
	if exported := annotator_dto.ExportedPropFieldName(propName); exported != "" && !slices.Contains(keys, exported) {
		keys = append(keys, exported)
	}
	return keys
}

// extractConstExpr extracts a compile-time primitive constant from expression.
//
// Takes expression (ast_domain.Expression) which supplies the expression to inspect.
//
// Returns constValue which holds the constant when evaluation succeeds.
// Returns bool which reports whether evaluation succeeded.
func extractConstExpr(expression ast_domain.Expression) (constValue, bool) {
	switch typed := expression.(type) {
	case *ast_domain.StringLiteral:
		return constValue{kind: constKindString, stringVal: typed.Value, intType: "", intVal: 0, boolVal: false, computedAdd: false}, true
	case *ast_domain.IntegerLiteral:
		return constValue{
			kind:        constKindInt,
			stringVal:   "",
			intType:     canonicalTypeName(analysis.AnnotationFromExpression(typed)),
			intVal:      typed.Value,
			boolVal:     false,
			computedAdd: false,
		}, true
	case *ast_domain.BooleanLiteral:
		return constValue{kind: constKindBool, stringVal: "", intType: "", intVal: 0, boolVal: typed.Value, computedAdd: false}, true
	case *ast_domain.UnaryExpression:
		return extractConstUnary(typed)
	default:
		return constValue{}, false
	}
}

// extractConstUnary extracts a negated integer or inverted boolean literal.
//
// Takes unary (*ast_domain.UnaryExpression) which supplies the expression to inspect.
//
// Returns constValue which holds the constant when evaluation succeeds.
// Returns bool which reports whether evaluation succeeded.
func extractConstUnary(unary *ast_domain.UnaryExpression) (constValue, bool) {
	if unary.Operator == "-" {
		if intLit, ok := unary.Right.(*ast_domain.IntegerLiteral); ok && intLit.Value != math.MinInt64 {
			intType := canonicalTypeName(analysis.AnnotationFromExpression(unary))
			if intType == "" {
				intType = canonicalTypeName(analysis.AnnotationFromExpression(intLit))
			}
			return constValue{
				kind:        constKindInt,
				stringVal:   "",
				intType:     intType,
				intVal:      -intLit.Value,
				boolVal:     false,
				computedAdd: false,
			}, true
		}
	}
	if unary.Operator == "!" {
		if boolLit, ok := unary.Right.(*ast_domain.BooleanLiteral); ok {
			return constValue{kind: constKindBool, stringVal: "", intType: "", intVal: 0, boolVal: !boolLit.Value, computedAdd: false}, true
		}
	}
	return constValue{}, false
}

// canonicalTypeName returns annotation's canonical Go type string, or empty.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which carries the resolved Go
// type.
//
// Returns string which is the resolved type name, or empty when unavailable.
func canonicalTypeName(annotation *ast_domain.GoGeneratorAnnotation) string {
	if annotation == nil || annotation.ResolvedType == nil {
		return ""
	}
	return annotation.ResolvedType.CanonicalTypeString
}

// isSub64SignedIntType checks the width of a canonical signed integer type.
//
// Takes canonical (string) which names the resolved Go type.
//
// Returns bool which reports whether canonical names a signed integer type narrower than
// 64 bits (int8, int16 or int32).
func isSub64SignedIntType(canonical string) bool {
	return canonical == typefacts.NameInt8 ||
		canonical == typefacts.NameInt16 ||
		canonical == typefacts.NameInt32
}

// extractPassThroughProp checks whether expression is a strictly pure caller identifier
// or non-optional member chain with resolved code-gen variable name and canonical Go
// type.
//
// Takes expression (ast_domain.Expression) which supplies the expression to inspect.
//
// Returns specialisedField which describes the caller expression and its type.
// Returns bool which reports whether the expression can pass through unchanged.
func extractPassThroughProp(expression ast_domain.Expression) (specialisedField, bool) {
	rootVar, ok := purePassThroughRootVar(expression, 0)
	if !ok {
		return specialisedField{}, false
	}
	annotation := analysis.AnnotationFromExpression(expression)
	if annotation == nil || annotation.ResolvedType == nil || annotation.ResolvedType.CanonicalTypeString == "" {
		return specialisedField{}, false
	}
	return specialisedField{
		passThrough:        expression,
		passThroughRootVar: rootVar,
		passThroughType:    annotation.ResolvedType.CanonicalTypeString,
		constant:           constValue{},
		isConst:            false,
	}, true
}

// isPlainMemberAccess checks whether a member access can pass through without a runtime
// guard.
//
// Takes member (*ast_domain.MemberExpression) which supplies the member access to
// inspect.
//
// Returns bool which reports whether member is a direct non-optional, non-computed,
// non-map, non-nil-checked struct member access.
func isPlainMemberAccess(member *ast_domain.MemberExpression) bool {
	if member == nil || member.Optional || member.Computed {
		return false
	}
	return member.GoAnnotations == nil || (!member.GoAnnotations.IsMapAccess && !member.GoAnnotations.NeedsRuntimeSafetyCheck)
}

// purePassThroughRootVar validates that expression is a pure identifier or non-optional,
// non-computed member chain and returns the root Go variable name.
//
// Takes expression (ast_domain.Expression) which supplies the expression to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns string which names the root Go variable, or is empty on failure.
// Returns bool which reports whether the access chain is pure and resolved.
func purePassThroughRootVar(expression ast_domain.Expression, depth int) (string, bool) {
	if expression == nil || depth > maxSpecialiseExprDepth {
		return "", false
	}
	switch typed := expression.(type) {
	case *ast_domain.Identifier:
		if typed.GoAnnotations == nil || typed.GoAnnotations.BaseCodeGenVarName == nil || *typed.GoAnnotations.BaseCodeGenVarName == "" {
			return "", false
		}
		rootVar, _, _ := strings.Cut(*typed.GoAnnotations.BaseCodeGenVarName, ".")
		if rootVar == "" {
			return "", false
		}
		return rootVar, true
	case *ast_domain.MemberExpression:
		if !isPlainMemberAccess(typed) {
			return "", false
		}
		if _, ok := typed.Property.(*ast_domain.Identifier); !ok {
			return "", false
		}
		return purePassThroughRootVar(typed.Base, depth+1)
	default:
		return "", false
	}
}

// evaluateSummaryFields evaluates every field in summary against constEnv and
// passThroughEnv.
//
// Takes summary (*annotator_dto.PureRenderSummary) which describes the partial's pure
// render expressions.
// Takes constEnv (map[string]constValue) which maps prop names to known constants.
// Takes passThroughEnv (map[string]specialisedField) which maps prop names to caller
// expressions.
//
// Returns map[string]specialisedField which maps eligible field names to their
// replacements.
func evaluateSummaryFields(
	summary *annotator_dto.PureRenderSummary,
	constEnv map[string]constValue,
	passThroughEnv map[string]specialisedField,
) map[string]specialisedField {
	fields := make(map[string]specialisedField, len(summary.Fields))
	for _, field := range summary.Fields {
		if field.Name == "" || field.Expr == nil {
			continue
		}
		steps := maxConstEvalSteps
		if constant, ok := evalPureValueExpr(field.Expr, constEnv, &steps); ok {
			fields[field.Name] = specialisedField{
				passThrough:        nil,
				passThroughRootVar: "",
				passThroughType:    "",
				constant:           constant,
				isConst:            true,
			}
			continue
		}
		if field.Expr.Kind == annotator_dto.PureExprPropField {
			if passField, ok := passThroughEnv[field.Expr.PropField]; ok {
				fields[field.Name] = passField
			}
		}
	}
	return fields
}

// evalPureValueExpr evaluates one PureValueExpr against constEnv within the remaining
// step budget.
//
// Takes expr (*annotator_dto.PureValueExpr) which supplies the expression to inspect.
// Takes constEnv (map[string]constValue) which maps prop names to known constants.
// Takes steps (*int) which tracks the remaining shared evaluation budget.
//
// Returns constValue which holds the constant when evaluation succeeds.
// Returns bool which reports whether evaluation succeeded.
func evalPureValueExpr(
	expr *annotator_dto.PureValueExpr,
	constEnv map[string]constValue,
	steps *int,
) (constValue, bool) {
	if expr == nil || steps == nil || *steps <= 0 {
		return constValue{}, false
	}
	*steps--

	switch expr.Kind {
	case annotator_dto.PureExprStringLit:
		return constValue{kind: constKindString, stringVal: expr.StringVal, intType: "", intVal: 0, boolVal: false, computedAdd: false}, true
	case annotator_dto.PureExprIntLit:
		return constValue{kind: constKindInt, stringVal: "", intType: "", intVal: expr.IntVal, boolVal: false, computedAdd: false}, true
	case annotator_dto.PureExprBoolLit:
		return constValue{kind: constKindBool, stringVal: "", intType: "", intVal: 0, boolVal: expr.BoolVal, computedAdd: false}, true
	case annotator_dto.PureExprPropField:
		value, ok := constEnv[expr.PropField]
		return value, ok
	case annotator_dto.PureExprUnary:
		return evalPureUnary(expr, constEnv, steps)
	case annotator_dto.PureExprBinary:
		return evalPureBinary(expr, constEnv, steps)
	case annotator_dto.PureExprIf:
		cond, ok := evalPureValueExpr(expr.Cond, constEnv, steps)
		if !ok || cond.kind != constKindBool {
			return constValue{}, false
		}
		if cond.boolVal {
			return evalPureValueExpr(expr.Then, constEnv, steps)
		}
		return evalPureValueExpr(expr.Else, constEnv, steps)
	default:
		return constValue{}, false
	}
}

// evalPureUnary evaluates a pure unary operation (! or -).
//
// Takes expr (*annotator_dto.PureValueExpr) which supplies the expression to inspect.
// Takes constEnv (map[string]constValue) which maps prop names to known constants.
// Takes steps (*int) which tracks the remaining shared evaluation budget.
//
// Returns constValue which holds the constant when evaluation succeeds.
// Returns bool which reports whether evaluation succeeded.
func evalPureUnary(
	expr *annotator_dto.PureValueExpr,
	constEnv map[string]constValue,
	steps *int,
) (constValue, bool) {
	operand, ok := evalPureValueExpr(expr.Left, constEnv, steps)
	if !ok {
		return constValue{}, false
	}
	switch expr.Op {
	case "!":
		if operand.kind != constKindBool {
			return constValue{}, false
		}
		return boolConst(!operand.boolVal), true
	case "-":
		if operand.kind != constKindInt || operand.intVal == math.MinInt64 || isSub64SignedIntType(operand.intType) {
			return constValue{}, false
		}
		return constValue{
			kind:        constKindInt,
			stringVal:   "",
			intType:     operand.intType,
			intVal:      -operand.intVal,
			boolVal:     false,
			computedAdd: operand.computedAdd,
		}, true
	default:
		return constValue{}, false
	}
}

// evalPureBinary evaluates a pure binary operation (==, !=, <, <=, >, >=, &&, ||, +).
//
// Takes expr (*annotator_dto.PureValueExpr) which supplies the expression to inspect.
// Takes constEnv (map[string]constValue) which maps prop names to known constants.
// Takes steps (*int) which tracks the remaining shared evaluation budget.
//
// Returns constValue which holds the constant when evaluation succeeds.
// Returns bool which reports whether evaluation succeeded.
func evalPureBinary(
	expr *annotator_dto.PureValueExpr,
	constEnv map[string]constValue,
	steps *int,
) (constValue, bool) {
	left, ok := evalPureValueExpr(expr.Left, constEnv, steps)
	if !ok {
		return constValue{}, false
	}
	if expr.Op == "&&" || expr.Op == "||" {
		return evalPureLogical(expr.Op, left, expr.Right, constEnv, steps)
	}

	right, ok := evalPureValueExpr(expr.Right, constEnv, steps)
	if !ok || left.kind != right.kind {
		return constValue{}, false
	}

	switch expr.Op {
	case "==":
		return boolConst(constEqual(left, right)), true
	case "!=":
		return boolConst(!constEqual(left, right)), true
	case "<", "<=", ">", ">=":
		return evalPureOrder(expr.Op, left, right)
	case "+":
		return evalPureAdd(left, right)
	default:
		return constValue{}, false
	}
}

// evalPureLogical evaluates short-circuiting boolean && and || operations.
//
// Takes operator (string) which selects the operation.
// Takes left (constValue) which supplies the left operand.
// Takes rightExpr (*annotator_dto.PureValueExpr) which supplies the right operand if
// evaluation reaches it.
// Takes constEnv (map[string]constValue) which maps prop names to known constants.
// Takes steps (*int) which tracks the remaining shared evaluation budget.
//
// Returns constValue which holds the constant when evaluation succeeds.
// Returns bool which reports whether evaluation succeeded.
func evalPureLogical(
	operator string,
	left constValue,
	rightExpr *annotator_dto.PureValueExpr,
	constEnv map[string]constValue,
	steps *int,
) (constValue, bool) {
	if left.kind != constKindBool {
		return constValue{}, false
	}
	if operator == "&&" && !left.boolVal {
		return boolConst(false), true
	}
	if operator == "||" && left.boolVal {
		return boolConst(true), true
	}
	right, ok := evalPureValueExpr(rightExpr, constEnv, steps)
	if !ok || right.kind != constKindBool {
		return constValue{}, false
	}
	return right, true
}

// constEqual compares the payloads of two constants of the same kind.
//
// Takes left (constValue) which supplies the left operand.
// Takes right (constValue) which supplies the right operand.
//
// Returns bool which reports whether the constant values are equal.
func constEqual(left, right constValue) bool {
	switch left.kind {
	case constKindString:
		return left.stringVal == right.stringVal
	case constKindInt:
		return left.intVal == right.intVal
	case constKindBool:
		return left.boolVal == right.boolVal
	default:
		return false
	}
}

// evalPureOrder evaluates an ordered comparison (<, <=, >, >=) on string or int
// constants.
//
// Takes operator (string) which selects the operation.
// Takes left (constValue) which supplies the left operand.
// Takes right (constValue) which supplies the right operand.
//
// Returns constValue which holds the constant when evaluation succeeds.
// Returns bool which reports whether evaluation succeeded.
func evalPureOrder(operator string, left, right constValue) (constValue, bool) {
	switch left.kind {
	case constKindInt:
		switch operator {
		case "<":
			return boolConst(left.intVal < right.intVal), true
		case "<=":
			return boolConst(left.intVal <= right.intVal), true
		case ">":
			return boolConst(left.intVal > right.intVal), true
		case ">=":
			return boolConst(left.intVal >= right.intVal), true
		}
	case constKindString:
		switch operator {
		case "<":
			return boolConst(left.stringVal < right.stringVal), true
		case "<=":
			return boolConst(left.stringVal <= right.stringVal), true
		case ">":
			return boolConst(left.stringVal > right.stringVal), true
		case ">=":
			return boolConst(left.stringVal >= right.stringVal), true
		}
	default:
	}
	return constValue{}, false
}

// evalPureAdd folds addition for two constants of the same kind. It rejects oversized
// strings, int64 overflow and integer operands typed narrower than 64 bits.
//
// Takes left (constValue) which supplies the left operand.
// Takes right (constValue) which supplies the right operand.
//
// Returns constValue which holds the constant when evaluation succeeds.
// Returns bool which reports whether evaluation succeeded.
func evalPureAdd(left, right constValue) (constValue, bool) {
	switch left.kind {
	case constKindString:
		if len(left.stringVal)+len(right.stringVal) > maxFoldedStringBytes {
			return constValue{}, false
		}
		return constValue{
			kind:        constKindString,
			stringVal:   left.stringVal + right.stringVal,
			intType:     "",
			intVal:      0,
			boolVal:     false,
			computedAdd: false,
		}, true
	case constKindInt:
		if isSub64SignedIntType(left.intType) || isSub64SignedIntType(right.intType) {
			return constValue{}, false
		}
		if (right.intVal > 0 && left.intVal > math.MaxInt64-right.intVal) ||
			(right.intVal < 0 && left.intVal < math.MinInt64-right.intVal) {
			return constValue{}, false
		}
		return constValue{
			kind:        constKindInt,
			stringVal:   "",
			intType:     "",
			intVal:      left.intVal + right.intVal,
			boolVal:     false,
			computedAdd: true,
		}, true
	default:
		return constValue{}, false
	}
}

// boolConst constructs a boolean constValue.
//
// Takes value (bool) which supplies the input value.
//
// Returns constValue which contains the boolean constant.
func boolConst(value bool) constValue {
	return constValue{kind: constKindBool, stringVal: "", intType: "", intVal: 0, boolVal: value, computedAdd: false}
}

// identVarName returns the Go code-gen variable name for identifier.
//
// Takes identifier (*ast_domain.Identifier) which names the variable to resolve.
//
// Returns string which names the generated variable or falls back to the identifier name.
func identVarName(identifier *ast_domain.Identifier) string {
	if identifier == nil {
		return ""
	}
	if identifier.GoAnnotations != nil && identifier.GoAnnotations.BaseCodeGenVarName != nil && *identifier.GoAnnotations.BaseCodeGenVarName != "" {
		return *identifier.GoAnnotations.BaseCodeGenVarName
	}
	return identifier.Name
}

// memberGoFieldName returns the Go struct field name for member.
//
// Takes member (*ast_domain.MemberExpression) which supplies the member access to
// inspect.
// Takes property (*ast_domain.Identifier) which names the accessed field.
//
// Returns string which names the resolved Go field or falls back to the property name.
func memberGoFieldName(member *ast_domain.MemberExpression, property *ast_domain.Identifier) string {
	if member != nil && member.GoAnnotations != nil && member.GoAnnotations.Symbol != nil && member.GoAnnotations.Symbol.Name != "" {
		return member.GoAnnotations.Symbol.Name
	}
	if property == nil {
		return ""
	}
	return property.Name
}

// isCompatibleConstType reports whether annotation's resolved Go type accepts constant
// without changing Go type or overflow semantics.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which carries the resolved Go
// type.
// Takes constant (constValue) which contains the folded value.
//
// Returns bool which reports whether the constant fits the resolved type without changing
// its semantics.
func isCompatibleConstType(annotation *ast_domain.GoGeneratorAnnotation, constant constValue) bool {
	canonical := canonicalTypeName(annotation)
	if canonical == "" {
		return false
	}
	switch constant.kind {
	case constKindString:
		return canonical == typefacts.NameString
	case constKindInt:
		return isCompatibleSignedIntConst(canonical, constant)
	case constKindBool:
		return canonical == typefacts.NameBool
	default:
		return false
	}
}

// isCompatibleSignedIntConst checks whether a folded integer can replace a field read.
//
// The minimum int64 has no positive signed magnitude for a negated integer literal. For
// int8, int16 and int32 it also rejects computed sums to preserve Go overflow behaviour.
//
// Takes canonical (string) which names the resolved Go type.
// Takes constant (constValue) which contains the folded value.
//
// Returns bool which reports whether the constant is safe to substitute.
func isCompatibleSignedIntConst(canonical string, constant constValue) bool {
	if constant.intVal == math.MinInt64 {
		return false
	}
	switch canonical {
	case typefacts.NameInt8:
		return !constant.computedAdd && constant.intVal >= math.MinInt8 && constant.intVal <= math.MaxInt8
	case typefacts.NameInt16:
		return !constant.computedAdd && constant.intVal >= math.MinInt16 && constant.intVal <= math.MaxInt16
	case typefacts.NameInt32:
		return !constant.computedAdd && constant.intVal >= math.MinInt32 && constant.intVal <= math.MaxInt32
	case typefacts.NameInt:
		return constant.intVal >= math.MinInt && constant.intVal <= math.MaxInt
	case typefacts.NameInt64:
		return true
	default:
		return false
	}
}

// isCompatiblePassThroughType compares the resolved field type with the caller's type.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which carries the resolved Go
// type.
// Takes passThroughType (string) which names the caller expression's canonical Go type.
//
// Returns bool which reports whether annotation's canonical Go type matches
// passThroughType exactly.
func isCompatiblePassThroughType(annotation *ast_domain.GoGeneratorAnnotation, passThroughType string) bool {
	if passThroughType == "" || annotation == nil || annotation.ResolvedType == nil {
		return false
	}
	return annotation.ResolvedType.CanonicalTypeString == passThroughType
}

// literalFromConst builds a typed AST literal expression for constant, cloning
// ResolvedType and source path metadata from original without sharing pointers.
//
// Takes constant (constValue) which contains the folded value.
// Takes original (*ast_domain.MemberExpression) which supplies the source to copy.
//
// Returns ast_domain.Expression which contains the typed literal, or nil when the
// constant cannot be represented.
// Returns bool which reports whether a literal was built.
func literalFromConst(constant constValue, original *ast_domain.MemberExpression) (ast_domain.Expression, bool) {
	annotation := literalAnnotationFrom(original.GoAnnotations)
	switch constant.kind {
	case constKindString:
		return &ast_domain.StringLiteral{
			GoAnnotations:    annotation,
			Value:            constant.stringVal,
			RelativeLocation: original.RelativeLocation,
			SourceLength:     original.SourceLength,
		}, true
	case constKindInt:
		if constant.intVal == math.MinInt64 {
			return nil, false
		}
		if constant.intVal < 0 {
			return &ast_domain.UnaryExpression{
				Right: &ast_domain.IntegerLiteral{
					GoAnnotations:    literalAnnotationFrom(original.GoAnnotations),
					RelativeLocation: original.RelativeLocation,
					Value:            -constant.intVal,
					SourceLength:     original.SourceLength,
				},
				GoAnnotations:    annotation,
				Operator:         "-",
				RelativeLocation: original.RelativeLocation,
				SourceLength:     original.SourceLength,
			}, true
		}
		return &ast_domain.IntegerLiteral{
			GoAnnotations:    annotation,
			RelativeLocation: original.RelativeLocation,
			Value:            constant.intVal,
			SourceLength:     original.SourceLength,
		}, true
	case constKindBool:
		return &ast_domain.BooleanLiteral{
			GoAnnotations:    annotation,
			RelativeLocation: original.RelativeLocation,
			Value:            constant.boolVal,
			SourceLength:     original.SourceLength,
		}, true
	default:
		return nil, false
	}
}

// literalAnnotationFrom returns a detached copy of original carrying only type and
// source-path metadata suitable for a folded constant literal.
//
// Takes original (*ast_domain.GoGeneratorAnnotation) which supplies the source to copy.
//
// Returns *ast_domain.GoGeneratorAnnotation which carries detached type and source
// metadata, or is nil when original is nil.
func literalAnnotationFrom(original *ast_domain.GoGeneratorAnnotation) *ast_domain.GoGeneratorAnnotation {
	if original == nil {
		return nil
	}
	cloned := original.Clone()
	cloned.Symbol = nil
	cloned.BaseCodeGenVarName = nil
	cloned.PropDataSource = nil
	cloned.SourceInvocationKey = nil
	cloned.IsMapAccess = false
	cloned.NeedsRuntimeSafetyCheck = false
	return cloned
}

// isLiteralExpression recognises primitive constants, including negated numeric literals.
//
// Takes expression (ast_domain.Expression) which supplies the expression to inspect.
//
// Returns bool which reports whether expression is a folded primitive literal, including
// unary negated numeric literals.
func isLiteralExpression(expression ast_domain.Expression) bool {
	switch typed := expression.(type) {
	case *ast_domain.StringLiteral, *ast_domain.IntegerLiteral, *ast_domain.FloatLiteral, *ast_domain.BooleanLiteral:
		return true
	case *ast_domain.UnaryExpression:
		if typed.Operator != ast_domain.OpNeg {
			return false
		}
		switch typed.Right.(type) {
		case *ast_domain.IntegerLiteral, *ast_domain.FloatLiteral:
			return true
		default:
			return false
		}
	default:
		return false
	}
}
