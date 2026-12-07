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
	"fmt"
	goast "go/ast"
	"go/token"
	"strconv"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/typefacts"
)

const (
	// maxFixedArityArgs is the maximum number of arguments supported by fixed-arity
	// encoders.
	maxFixedArityArgs = 4

	// actionLiteralDecimalBase is the base of an integer literal action argument.
	actionLiteralDecimalBase = 10

	// actionLiteralFloatBitSize is the bit size of a float literal action argument.
	actionLiteralFloatBitSize = 64
)

// emitEventSlot builds a writer that encodes a client event's render-time arguments as a
// base64 JSON payload.
//
// Takes nodeVar (*goast.Ident) which identifies the node variable in the generated code.
// Takes slot (*midend_dto.AttributeSlot) which is the event slot.
//
// Returns []goast.Stmt which contains the payload and writer statements.
// Returns []*ast_domain.Diagnostic which contains any errors found during processing.
func (ae *attributeEmitter) emitEventSlot(nodeVar *goast.Ident, slot *midend_dto.AttributeSlot) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	statements, dwVar, bufferPointerVar, diagnostics := ae.buildActionPayload(*slot.Event)
	statements = append(statements, ae.buildDirectWriterAttributeIfNotNil(nodeVar, slot.Name, dwVar, bufferPointerVar)...)
	return statements, diagnostics
}

// buildActionPayload creates a DirectWriter with base64-encoded JSON payload for remote,
// helper, or client event handlers.
//
// Takes d (ast_domain.Directive) which specifies the directive to process.
//
// Returns statements ([]goast.Stmt) which contains the statements to build the payload.
// Returns dwVarExpr (goast.Expr) which is the DirectWriter variable for AttributeWriters.
// Returns bufferPointerVarExpr (goast.Expr) which is the buffer pointer variable for nil
// check.
// Returns diagnostics ([]*ast_domain.Diagnostic) which contains any validation errors.
func (ae *attributeEmitter) buildActionPayload(
	d ast_domain.Directive,
) (statements []goast.Stmt, dwVarExpr goast.Expr, bufferPointerVarExpr goast.Expr, diagnostics []*ast_domain.Diagnostic) {
	callExpr, functionName, diagnostic := ae.normaliseAndValidateDirectiveExpression(d)
	if diagnostic != nil {
		return nil, cachedIdent("nil"), cachedIdent("nil"), []*ast_domain.Diagnostic{diagnostic}
	}

	goArgConstructors, argStmts, argDiags := ae.buildActionArgumentuments(callExpr.Args)
	dwVar, bufferPointerVar, payloadStmts := ae.buildPayloadEncodingStatements(functionName.Name, goArgConstructors)
	return append(argStmts, payloadStmts...), dwVar, bufferPointerVar, argDiags
}

// normaliseAndValidateDirectiveExpression converts a directive expression to a call
// expression and checks that it is valid.
//
// Takes d (ast_domain.Directive) which is the directive to process.
//
// Returns *ast_domain.CallExpression which is the call expression form of the directive.
// Returns *ast_domain.Identifier which is the function name from the callee.
// Returns *ast_domain.Diagnostic which describes any error found.
func (ae *attributeEmitter) normaliseAndValidateDirectiveExpression(d ast_domain.Directive) (*ast_domain.CallExpression, *ast_domain.Identifier, *ast_domain.Diagnostic) {
	path := ae.getSourcePath(d.GoAnnotations)

	callExpr := analysis.NormaliseToCallExpr(d.Expression)
	if callExpr == nil {
		return nil, nil, ast_domain.NewDiagnostic(
			ast_domain.Error,
			fmt.Sprintf("Expression for .%s modifier must be a function call or identifier", d.Modifier),
			d.RawExpression,
			d.Location,
			path,
		)
	}

	functionName, ok := callExpr.Callee.(*ast_domain.Identifier)
	if !ok {
		return nil, nil, ast_domain.NewDiagnostic(
			ast_domain.Error,
			fmt.Sprintf("Callee for .%s modifier must be a simple identifier", d.Modifier),
			callExpr.Callee.String(),
			d.Location,
			path,
		)
	}

	return callExpr, functionName, nil
}

// buildActionArgumentuments builds the ActionArgument constructors for all call
// arguments.
//
// Takes arguments ([]ast_domain.Expression) which contains the expressions to convert
// into action arguments.
//
// Returns []goast.Expr which contains the generated argument constructors.
// Returns []goast.Stmt which contains any statements needed for the arguments.
// Returns []*ast_domain.Diagnostic which contains any issues found.
func (ae *attributeEmitter) buildActionArgumentuments(arguments []ast_domain.Expression) ([]goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
	goArgConstructors := make([]goast.Expr, 0, len(arguments))
	var allStmts []goast.Stmt
	var allDiags []*ast_domain.Diagnostic

	for _, argument := range arguments {
		argConstructor, argStmts, argDiags := ae.buildSingleActionArgument(argument)
		goArgConstructors = append(goArgConstructors, argConstructor)
		allStmts = append(allStmts, argStmts...)
		allDiags = append(allDiags, argDiags...)
	}

	return goArgConstructors, allStmts, allDiags
}

// buildSingleActionArgument builds a single ActionArgument constructor, handling both
// fixed and changing arguments.
//
// Takes argument (ast_domain.Expression) which is the expression to convert into an
// ActionArgument.
//
// Returns goast.Expr which is the constructed ActionArgument composite literal.
// Returns []goast.Stmt which contains statements that must run before the expression.
// Returns []*ast_domain.Diagnostic which contains any problems found during conversion.
func (ae *attributeEmitter) buildSingleActionArgument(argument ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
	argType, argValue, prereqs, diagnostics := ae.emitActionArgumentValue(argument)

	if argType == "e" {
		constructor := &goast.CompositeLit{
			Type: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(actionArgTypeName)},
			Elts: []goast.Expr{
				&goast.KeyValueExpr{Key: cachedIdent("Type"), Value: strLit("e")},
			},
		}
		return constructor, prereqs, diagnostics
	}

	if argType == "f" {
		constructor := &goast.CompositeLit{
			Type: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(actionArgTypeName)},
			Elts: []goast.Expr{
				&goast.KeyValueExpr{Key: cachedIdent("Type"), Value: strLit("f")},
			},
		}
		return constructor, prereqs, diagnostics
	}

	constructor := &goast.CompositeLit{
		Type: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(actionArgTypeName)},
		Elts: []goast.Expr{
			&goast.KeyValueExpr{Key: cachedIdent("Type"), Value: strLit(argType)},
			&goast.KeyValueExpr{Key: cachedIdent(FieldNameValue), Value: argValue},
		},
	}

	return constructor, prereqs, diagnostics
}

// emitActionArgumentValue outputs the value for an action argument, using a fast path for
// fixed literals. A number or boolean literal keeps its type, so the payload encodes it
// exactly as the build-time encoding of an all-static handler does.
//
// Takes argument (ast_domain.Expression) which is the expression to output.
//
// Returns argType (string) which identifies the argument as "s" for static, "v" for
// variable, "e" for event placeholder, or "f" for form placeholder.
// Returns value (goast.Expr) which is the resulting Go expression, or nil for "e" and "f"
// types.
// Returns prereqs ([]goast.Stmt) which holds any statements that must run before the
// value can be used.
// Returns diagnostics ([]*ast_domain.Diagnostic) which holds any errors or warnings
// found.
func (ae *attributeEmitter) emitActionArgumentValue(argument ast_domain.Expression) (argType string, value goast.Expr, prereqs []goast.Stmt, diagnostics []*ast_domain.Diagnostic) {
	if identifier, ok := argument.(*ast_domain.Identifier); ok {
		if identifier.Name == "$event" {
			return "e", nil, nil, nil
		}
		if identifier.Name == "$form" {
			return "f", nil, nil, nil
		}
	}

	switch argNode := argument.(type) {
	case *ast_domain.StringLiteral:
		return analysis.StaticArgumentType, strLit(argNode.Value), nil, nil
	case *ast_domain.IntegerLiteral:
		return analysis.StaticArgumentType, typedLiteral(typefacts.NameInt64, token.INT, strconv.FormatInt(argNode.Value, actionLiteralDecimalBase)), nil, nil
	case *ast_domain.FloatLiteral:
		return analysis.StaticArgumentType, typedLiteral(typefacts.NameFloat64, token.FLOAT, strconv.FormatFloat(argNode.Value, 'g', -1, actionLiteralFloatBitSize)), nil, nil
	case *ast_domain.BooleanLiteral:
		return analysis.StaticArgumentType, cachedIdent(strconv.FormatBool(argNode.Value)), nil, nil
	default:
		value, prereqs, diagnostics = ae.expressionEmitter.emit(argument)
		return "v", value, prereqs, diagnostics
	}
}

// buildPayloadEncodingStatements builds statements that encode the payload to base64 JSON
// using a pooled DirectWriter for zero-allocation rendering.
//
// For argCount <= 4, uses fixed-arity encoder functions to avoid slice allocation. For
// argCount > 4, falls back to the slice-based variadic form.
//
// Takes functionName (string) which specifies the function name for the payload.
// Takes argConstructors ([]goast.Expr) which provides the argument builder expressions.
//
// Returns dwVarExpr (goast.Expr) which is the DirectWriter variable for AttributeWriters.
// Returns bufferPointerVarExpr (goast.Expr) which is the buffer pointer variable for nil
// check.
// Returns statements ([]goast.Stmt) which contains the statements that do the encoding.
//
// Generated code pattern (fixed-arity, 0-4 args):
//
//	bpVar := pikoruntime.EncodeActionPayloadBytes2(
//	    functionName, arg0, arg1)
//	dwVar := pikoruntime.GetDirectWriter()
//	dwVar.AppendPooledBytes(bpVar)
//
// Generated code pattern (variadic, >4 args):
//
//	bpVar := pikoruntime.EncodeActionPayloadBytes(
//	    ActionPayload{...})
//	dwVar := pikoruntime.GetDirectWriter()
//	dwVar.AppendPooledBytes(bpVar)
func (ae *attributeEmitter) buildPayloadEncodingStatements(functionName string, argConstructors []goast.Expr) (dwVarExpr goast.Expr, bufferPointerVarExpr goast.Expr, statements []goast.Stmt) {
	bufferPointerVar := cachedIdent(ae.emitter.nextTempName())
	dwVar := cachedIdent(ae.emitter.nextTempName())

	encodeCallExpr := ae.buildEncodeActionPayloadCall(functionName, argConstructors)

	statements = []goast.Stmt{
		defineAndAssign(bufferPointerVar.Name, encodeCallExpr),
		defineAndAssign(dwVar.Name, &goast.CallExpr{
			Fun: &goast.SelectorExpr{X: cachedIdent(arenaVarName), Sel: cachedIdent("GetDirectWriter")},
		}),
		&goast.ExprStmt{X: &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: dwVar, Sel: cachedIdent("AppendPooledBytes")},
			Args: []goast.Expr{bufferPointerVar},
		}},
	}

	dwVarExpr = dwVar
	bufferPointerVarExpr = bufferPointerVar
	return dwVarExpr, bufferPointerVarExpr, statements
}

// buildEncodeActionPayloadCall builds a call expression to encode an action payload.
//
// Uses fixed-arity arena functions when argCount <= 4 to avoid slice allocation. All
// variants use arena-aware functions to eliminate sync.Pool allocations.
//
// Takes functionName (string) which is the action function name.
// Takes argConstructors ([]goast.Expr) which are the ActionArgument composite literals.
//
// Returns goast.Expr which is the call expression for the encoder.
func (*attributeEmitter) buildEncodeActionPayloadCall(functionName string, argConstructors []goast.Expr) goast.Expr {
	argCount := len(argConstructors)

	if argCount <= maxFixedArityArgs {
		encoderName := selectActionEncoderFunc(argCount)
		arguments := make([]goast.Expr, 0, argCount+2)
		arguments = append(arguments, cachedIdent(arenaVarName), strLit(functionName))
		arguments = append(arguments, argConstructors...)
		return &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(encoderName)},
			Args: arguments,
		}
	}

	payloadLit := &goast.CompositeLit{
		Type: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent("ActionPayload")},
		Elts: []goast.Expr{
			&goast.KeyValueExpr{Key: cachedIdent("Function"), Value: strLit(functionName)},
			&goast.KeyValueExpr{Key: cachedIdent("Args"), Value: &goast.CompositeLit{
				Type: &goast.ArrayType{Elt: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(actionArgTypeName)}},
				Elts: argConstructors,
			}},
		},
	}
	return &goast.CallExpr{
		Fun:  &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent("EncodeActionPayloadBytesArena")},
		Args: []goast.Expr{cachedIdent(arenaVarName), payloadLit},
	}
}

// selectActionEncoderFunc returns the fixed-arity arena encoder function name for the
// given argument count. Uses arena-aware functions to eliminate sync.Pool allocations.
//
// Takes argCount (int) which specifies the number of arguments to encode.
//
// Returns string which is the name of the appropriate encoder function.
func selectActionEncoderFunc(argCount int) string {
	switch argCount {
	case 0:
		return "EncodeActionPayloadBytes0Arena"
	case 1:
		return "EncodeActionPayloadBytes1Arena"
	case 2:
		return "EncodeActionPayloadBytes2Arena"
	case actionArgsCount3:
		return "EncodeActionPayloadBytes3Arena"
	case actionArgsCount4:
		return "EncodeActionPayloadBytes4Arena"
	default:
		return "EncodeActionPayloadBytesArena"
	}
}

// typedLiteral builds a conversion of a basic literal to a named type, such as int64(42),
// so the literal is boxed with that type rather than its default type.
//
// Takes typeName (string) which is the type to convert to.
// Takes kind (token.Token) which is the literal kind.
// Takes value (string) which is the literal text.
//
// Returns *goast.CallExpr which is the conversion expression.
func typedLiteral(typeName string, kind token.Token, value string) *goast.CallExpr {
	return &goast.CallExpr{
		Fun:  cachedIdent(typeName),
		Args: []goast.Expr{&goast.BasicLit{Kind: kind, Value: value}},
	}
}
