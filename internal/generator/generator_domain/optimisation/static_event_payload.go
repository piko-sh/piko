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
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_helpers"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

const (
	// StaticArgumentType marks an action argument as a static literal value.
	StaticArgumentType = "s"

	// actionModifierName identifies an action.namespace.Name() handler.
	actionModifierName = "action"

	// helperModifierName is the modifier name for helper actions in event handlers.
	helperModifierName = "helper"
)

// extractStaticArgs converts a slice of expressions into action arguments.
//
// Takes exprs ([]ast_domain.Expression) which contains the expressions to convert.
//
// Returns []pagecontract_dto.ActionArgument which holds the converted arguments.
// Returns bool which is true if all arguments are static.
func extractStaticArgs(exprs []ast_domain.Expression) ([]pagecontract_dto.ActionArgument, bool) {
	arguments := make([]pagecontract_dto.ActionArgument, 0, len(exprs))
	for _, expression := range exprs {
		argument, ok := extractStaticArg(expression)
		if !ok {
			return nil, false
		}
		arguments = append(arguments, argument)
	}
	return arguments, true
}

// extractStaticArg converts a static expression to an ActionArgument.
//
// Takes expression (ast_domain.Expression) which is the expression to convert.
//
// Returns pagecontract_dto.ActionArgument which holds the converted argument value.
// Returns bool which is true if the expression is static, false otherwise.
func extractStaticArg(expression ast_domain.Expression) (pagecontract_dto.ActionArgument, bool) {
	switch e := expression.(type) {
	case *ast_domain.Identifier:
		if e.Name == "$event" {
			return pagecontract_dto.ActionArgument{Type: "e", Value: nil}, true
		}
		if e.Name == "$form" {
			return pagecontract_dto.ActionArgument{Type: "f", Value: nil}, true
		}
		return pagecontract_dto.ActionArgument{}, false
	case *ast_domain.StringLiteral:
		return pagecontract_dto.ActionArgument{Type: StaticArgumentType, Value: e.Value}, true
	case *ast_domain.IntegerLiteral:
		return pagecontract_dto.ActionArgument{Type: StaticArgumentType, Value: e.Value}, true
	case *ast_domain.FloatLiteral:
		return pagecontract_dto.ActionArgument{Type: StaticArgumentType, Value: e.Value}, true
	case *ast_domain.BooleanLiteral:
		return pagecontract_dto.ActionArgument{Type: StaticArgumentType, Value: e.Value}, true
	case *ast_domain.ObjectLiteral:
		staticObject, ok := extractStaticObject(e)
		if !ok {
			return pagecontract_dto.ActionArgument{}, false
		}
		return pagecontract_dto.ActionArgument{Type: StaticArgumentType, Value: staticObject}, true
	case *ast_domain.ArrayLiteral:
		arr, ok := extractStaticArray(e)
		if !ok {
			return pagecontract_dto.ActionArgument{}, false
		}
		return pagecontract_dto.ActionArgument{Type: StaticArgumentType, Value: arr}, true
	default:
		return pagecontract_dto.ActionArgument{}, false
	}
}

// extractStaticValue converts a literal expression, including nested arrays and objects,
// to its Go value.
//
// Takes expression (ast_domain.Expression) which is the expression to extract from.
//
// Returns any which is the extracted value.
// Returns bool which is true if the expression is a static literal.
func extractStaticValue(expression ast_domain.Expression) (any, bool) {
	switch e := expression.(type) {
	case *ast_domain.StringLiteral:
		return e.Value, true
	case *ast_domain.IntegerLiteral:
		return e.Value, true
	case *ast_domain.FloatLiteral:
		return e.Value, true
	case *ast_domain.BooleanLiteral:
		return e.Value, true
	case *ast_domain.ObjectLiteral:
		return extractStaticObject(e)
	case *ast_domain.ArrayLiteral:
		return extractStaticArray(e)
	default:
		return nil, false
	}
}

// extractStaticObject recursively extracts all key-value pairs from an object literal
// into a map[string]any. All values must be static literals.
//
// Takes objectLiteral (*ast_domain.ObjectLiteral) which is the object literal to extract.
//
// Returns map[string]any which holds the extracted key-value pairs.
// Returns bool which is true if all values are static literals.
func extractStaticObject(objectLiteral *ast_domain.ObjectLiteral) (map[string]any, bool) {
	result := make(map[string]any, len(objectLiteral.Pairs))
	for key, valExpr := range objectLiteral.Pairs {
		value, ok := extractStaticValue(valExpr)
		if !ok {
			return nil, false
		}
		result[key] = value
	}
	return result, true
}

// extractStaticArray recursively extracts all elements from an array literal into a
// []any. All elements must be static literals.
//
// Takes arr (*ast_domain.ArrayLiteral) which is the array literal to extract.
//
// Returns []any which holds the extracted element values.
// Returns bool which is true if all elements are static literals.
func extractStaticArray(arr *ast_domain.ArrayLiteral) ([]any, bool) {
	result := make([]any, 0, len(arr.Elements))
	for _, elemExpr := range arr.Elements {
		value, ok := extractStaticValue(elemExpr)
		if !ok {
			return nil, false
		}
		result = append(result, value)
	}
	return result, true
}

// encodeStaticEventPayload encodes a directive's static arguments as base64 JSON.
//
// Takes d (*ast_domain.Directive) which contains the event handler expression.
//
// Returns string which is the base64-encoded payload, or empty when the call is not
// static.
func encodeStaticEventPayload(d *ast_domain.Directive) string {
	functionName, arguments, ok := staticEventCall(d)
	if !ok {
		return ""
	}
	return generator_helpers.EncodeStaticActionPayload(pagecontract_dto.ActionPayload{
		Function: functionName,
		Args:     arguments,
	})
}

// hasStaticEventPayload reports whether the directive is marked static and its arguments
// can be encoded at build time.
//
// Takes d (*ast_domain.Directive) which is the event directive.
//
// Returns bool which is true when the directive's payload is known at build time.
func hasStaticEventPayload(d *ast_domain.Directive) bool {
	if !d.IsStaticEvent {
		return false
	}
	_, _, ok := staticEventCall(d)
	return ok
}

// staticEventCall reads the handler call of an event directive whose callee is a name and
// whose arguments are all static.
//
// Takes d (*ast_domain.Directive) which contains the event handler expression.
//
// Returns string which is the handler's name.
// Returns []pagecontract_dto.ActionArgument which holds the static arguments.
// Returns bool which is false when the call is not static.
func staticEventCall(d *ast_domain.Directive) (string, []pagecontract_dto.ActionArgument, bool) {
	callExpr := NormaliseToCallExpr(d.Expression)
	if callExpr == nil {
		return "", nil, false
	}
	functionName, ok := callExpr.Callee.(*ast_domain.Identifier)
	if !ok {
		return "", nil, false
	}
	arguments, valid := extractStaticArgs(callExpr.Args)
	if !valid {
		return "", nil, false
	}
	return functionName.Name, arguments, true
}

// buildEventAttributeName constructs the full HTML attribute name for an event directive,
// appending any user-facing modifiers after the event name.
//
// Takes prefix (string) which is "p-on:" or "p-event:".
// Takes eventName (string) which is the DOM event name (e.g., "click").
// Takes modifiers ([]string) which holds user-facing modifiers (e.g., ["prevent",
// "stop"]).
//
// Returns string which is the complete attribute name (e.g., "p-on:click.prevent.stop").
func buildEventAttributeName(prefix, eventName string, modifiers []string) string {
	if len(modifiers) == 0 {
		return fmt.Sprintf("%s%s", prefix, eventName)
	}
	return fmt.Sprintf("%s%s.%s", prefix, eventName, strings.Join(modifiers, "."))
}

// NormaliseToCallExpr keeps a call expression or wraps a bare handler name in a call with
// an implicit $event argument.
//
// Takes expression (ast_domain.Expression) which is the expression to convert.
//
// Returns *ast_domain.CallExpression which is the converted call expression, or nil if
// the expression is neither a CallExpr nor an Identifier.
func NormaliseToCallExpr(expression ast_domain.Expression) *ast_domain.CallExpression {
	if ce, isCall := expression.(*ast_domain.CallExpression); isCall {
		return ce
	}

	if identifier, isIdent := expression.(*ast_domain.Identifier); isIdent {
		return &ast_domain.CallExpression{
			Callee: identifier,
			Args: []ast_domain.Expression{
				&ast_domain.Identifier{
					Name:             "$event",
					GoAnnotations:    nil,
					RelativeLocation: ast_domain.Location{},
					SourceLength:     0,
				},
			},
			GoAnnotations:    nil,
			RelativeLocation: ast_domain.Location{},
			LparenLocation:   ast_domain.Location{},
			RparenLocation:   ast_domain.Location{},
			SourceLength:     0,
		}
	}

	return nil
}
