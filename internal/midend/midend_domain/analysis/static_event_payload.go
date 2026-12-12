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
	"encoding/base64"
	"math"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

const (
	// StaticArgumentType marks an action argument as a static literal value.
	StaticArgumentType = "s"

	// ActionModifierName identifies an action.namespace.Name() handler.
	ActionModifierName = "action"

	// HelperModifierName identifies a helper action handler.
	HelperModifierName = "helper"

	// eventArgumentType marks an implicit or explicit $event argument.
	eventArgumentType = "e"

	// formArgumentType marks a $form argument.
	formArgumentType = "f"

	// staticPayloadInitialPadding reserves initial JSON envelope bytes.
	staticPayloadInitialPadding = 16
)

// NormaliseToCallExpr keeps a call expression or wraps a bare handler identifier in a
// call with an implicit $event argument.
//
// Takes expression (ast_domain.Expression) which is the handler expression.
//
// Returns *ast_domain.CallExpression which is nil when expression is neither a call nor
// an identifier.
func NormaliseToCallExpr(expression ast_domain.Expression) *ast_domain.CallExpression {
	if callExpr, isCall := expression.(*ast_domain.CallExpression); isCall {
		return callExpr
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

// hasStaticEventPayload reports whether directive is marked static and all its handler
// arguments can be encoded at build time.
//
// Takes directive (*ast_domain.Directive) which is the event directive.
//
// Returns bool which is true when the directive payload is build-time static.
func hasStaticEventPayload(directive *ast_domain.Directive) bool {
	if directive == nil || !directive.IsStaticEvent {
		return false
	}
	_, _, ok := staticEventCall(directive)
	return ok
}

// encodeStaticEventPayload encodes a static event directive's handler call as URL-safe
// raw base64 JSON matching the runtime action encoder byte for byte.
//
// Takes directive (*ast_domain.Directive) which holds the event expression.
//
// Returns string which is the base64 payload, or empty when not static.
func encodeStaticEventPayload(directive *ast_domain.Directive) string {
	functionName, arguments, ok := staticEventCall(directive)
	if !ok {
		return ""
	}
	return EncodeStaticActionPayload(pagecontract_dto.ActionPayload{
		Function: functionName,
		Args:     arguments,
	})
}

// EncodeStaticActionPayload encodes an ActionPayload as URL-safe raw base64 over
// ASCII-only JSON. The JSON comes from ast_domain.EncodeActionPayloadJSON, the encoder
// the runtime action payload helpers also use, so build-time and runtime payloads are
// byte-identical.
//
// Takes payload (pagecontract_dto.ActionPayload) which is the payload to encode.
//
// Returns string which is the base64-encoded payload.
func EncodeStaticActionPayload(payload pagecontract_dto.ActionPayload) string {
	buffer := make([]byte, 0, len(payload.Function)+len(payload.Args)*staticPayloadInitialPadding+staticPayloadInitialPadding)
	ast_domain.EncodeActionPayloadJSON(&buffer, &payload)
	return base64.RawURLEncoding.EncodeToString(buffer)
}

// BuildEventAttributeName constructs the HTML attribute name for an event directive,
// appending dot-separated modifiers when present.
//
// Takes prefix (string) which is "p-on:" or "p-event:".
// Takes eventName (string) which is the DOM or custom event name.
// Takes modifiers ([]string) which lists user-facing modifiers.
//
// Returns string which is the complete HTML attribute name.
func BuildEventAttributeName(prefix, eventName string, modifiers []string) string {
	if len(modifiers) == 0 {
		return prefix + eventName
	}
	if len(modifiers) == 1 {
		return prefix + eventName + "." + modifiers[0]
	}
	var builder strings.Builder
	size := len(prefix) + len(eventName)
	for _, modifier := range modifiers {
		size += 1 + len(modifier)
	}
	builder.Grow(size)
	builder.WriteString(prefix)
	builder.WriteString(eventName)
	for _, modifier := range modifiers {
		builder.WriteByte('.')
		builder.WriteString(modifier)
	}
	return builder.String()
}

// staticEventCall extracts the handler name and static arguments from an event directive
// when every argument is a static literal or $event/$form.
//
// Takes directive (*ast_domain.Directive) which holds the event expression.
//
// Returns string which is the handler function name.
// Returns []pagecontract_dto.ActionArgument which holds the extracted arguments.
// Returns bool which is false when the call is not statically encodable.
func staticEventCall(directive *ast_domain.Directive) (string, []pagecontract_dto.ActionArgument, bool) {
	if directive == nil {
		return "", nil, false
	}
	callExpr := NormaliseToCallExpr(directive.Expression)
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

// extractStaticArgs converts every call argument expression into a static ActionArgument.
//
// Takes exprs ([]ast_domain.Expression) which are the call arguments.
//
// Returns []pagecontract_dto.ActionArgument which holds converted arguments.
// Returns bool which is true when every argument is static.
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

// extractStaticArg converts one expression into an ActionArgument when static.
//
// Takes expression (ast_domain.Expression) which is the argument expression.
//
// Returns pagecontract_dto.ActionArgument which holds the encoded argument.
// Returns bool which reports whether the argument is static.
func extractStaticArg(expression ast_domain.Expression) (pagecontract_dto.ActionArgument, bool) {
	switch typed := expression.(type) {
	case *ast_domain.Identifier:
		if typed.Name == "$event" {
			return pagecontract_dto.ActionArgument{Type: eventArgumentType, Value: nil}, true
		}
		if typed.Name == "$form" {
			return pagecontract_dto.ActionArgument{Type: formArgumentType, Value: nil}, true
		}
		return pagecontract_dto.ActionArgument{}, false
	case *ast_domain.StringLiteral:
		return pagecontract_dto.ActionArgument{Type: StaticArgumentType, Value: typed.Value}, true
	case *ast_domain.IntegerLiteral:
		return pagecontract_dto.ActionArgument{Type: StaticArgumentType, Value: typed.Value}, true
	case *ast_domain.FloatLiteral:
		if math.IsNaN(typed.Value) || math.IsInf(typed.Value, 0) {
			return pagecontract_dto.ActionArgument{}, false
		}
		return pagecontract_dto.ActionArgument{Type: StaticArgumentType, Value: typed.Value}, true
	case *ast_domain.BooleanLiteral:
		return pagecontract_dto.ActionArgument{Type: StaticArgumentType, Value: typed.Value}, true
	case *ast_domain.ObjectLiteral:
		staticObject, ok := extractStaticObject(typed, 1)
		if !ok {
			return pagecontract_dto.ActionArgument{}, false
		}
		return pagecontract_dto.ActionArgument{Type: StaticArgumentType, Value: staticObject}, true
	case *ast_domain.ArrayLiteral:
		staticArray, ok := extractStaticArray(typed, 1)
		if !ok {
			return pagecontract_dto.ActionArgument{}, false
		}
		return pagecontract_dto.ActionArgument{Type: StaticArgumentType, Value: staticArray}, true
	default:
		return pagecontract_dto.ActionArgument{}, false
	}
}

// extractStaticValue converts a literal expression into its Go value.
//
// Takes expression (ast_domain.Expression) which is the literal expression.
// Takes depth (int) which bounds recursive nesting against
// ast_domain.MaxActionPayloadDepth.
//
// Returns any which holds the Go value.
// Returns bool which reports whether the expression is static.
func extractStaticValue(expression ast_domain.Expression, depth int) (any, bool) {
	if depth > ast_domain.MaxActionPayloadDepth {
		return nil, false
	}
	switch typed := expression.(type) {
	case *ast_domain.StringLiteral:
		return typed.Value, true
	case *ast_domain.IntegerLiteral:
		return typed.Value, true
	case *ast_domain.FloatLiteral:
		if math.IsNaN(typed.Value) || math.IsInf(typed.Value, 0) {
			return nil, false
		}
		return typed.Value, true
	case *ast_domain.BooleanLiteral:
		return typed.Value, true
	case *ast_domain.ObjectLiteral:
		return extractStaticObject(typed, depth+1)
	case *ast_domain.ArrayLiteral:
		return extractStaticArray(typed, depth+1)
	default:
		return nil, false
	}
}

// extractStaticObject extracts an ObjectLiteral into a map[string]any when every value is
// static.
//
// Takes objectLiteral (*ast_domain.ObjectLiteral) which is the object literal.
// Takes depth (int) which bounds recursive nesting against
// ast_domain.MaxActionPayloadDepth.
//
// Returns map[string]any which holds the object properties.
// Returns bool which reports whether every value was static.
func extractStaticObject(objectLiteral *ast_domain.ObjectLiteral, depth int) (map[string]any, bool) {
	if depth > ast_domain.MaxActionPayloadDepth {
		return nil, false
	}
	result := make(map[string]any, len(objectLiteral.Pairs))
	for key, valueExpr := range objectLiteral.Pairs {
		value, ok := extractStaticValue(valueExpr, depth)
		if !ok {
			return nil, false
		}
		result[key] = value
	}
	return result, true
}

// extractStaticArray extracts an ArrayLiteral into a []any when every element is static.
//
// Takes arrayLiteral (*ast_domain.ArrayLiteral) which is the array literal.
// Takes depth (int) which bounds recursive nesting against
// ast_domain.MaxActionPayloadDepth.
//
// Returns []any which holds the array elements.
// Returns bool which reports whether every element was static.
func extractStaticArray(arrayLiteral *ast_domain.ArrayLiteral, depth int) ([]any, bool) {
	if depth > ast_domain.MaxActionPayloadDepth {
		return nil, false
	}
	result := make([]any, 0, len(arrayLiteral.Elements))
	for _, elementExpr := range arrayLiteral.Elements {
		value, ok := extractStaticValue(elementExpr, depth)
		if !ok {
			return nil, false
		}
		result = append(result, value)
	}
	return result, true
}
