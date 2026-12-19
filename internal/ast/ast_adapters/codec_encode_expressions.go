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

package ast_adapters

import (
	"fmt"
	"slices"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_schema/template_ast_pwk"
	"piko.sh/safeconv"
)

// buildIdentifier converts an identifier used as a loop variable.
//
// Takes identifier (*ast_domain.Identifier) which is the identifier, or nil.
//
// Returns *template_ast_pwk.Identifier which is its value, or nil.
// Returns error when its annotation cannot be converted.
func (b *templateValueBuilder) buildIdentifier(identifier *ast_domain.Identifier) (*template_ast_pwk.Identifier, error) {
	if identifier == nil {
		return nil, nil
	}
	annotation, err := b.buildAnnotation(identifier.GoAnnotations)
	if err != nil {
		return nil, err
	}
	value := b.arena.NewIdentifier()
	*value = template_ast_pwk.Identifier{
		Name:             identifier.Name,
		RelativeLocation: buildLocation(identifier.RelativeLocation),
		SourceLength:     safeconv.IntToInt32(identifier.SourceLength),
		GoAnnotations:    annotation,
	}
	return value, nil
}

// buildExpressionList converts a list of expressions, keeping nil entries as empty
// expression nodes so positions do not move.
//
// Takes expressions ([]ast_domain.Expression) which are the expressions.
//
// Returns []*template_ast_pwk.ExpressionNode which holds the values, or nil.
// Returns error when an expression cannot be converted.
func (b *templateValueBuilder) buildExpressionList(expressions []ast_domain.Expression) ([]*template_ast_pwk.ExpressionNode, error) {
	if len(expressions) == 0 {
		return nil, nil
	}
	values := b.arena.MakeExpressionNodePointers(len(expressions))
	for index, expression := range expressions {
		value, err := b.buildExpression(expression)
		if err != nil {
			return nil, err
		}
		if value == nil {
			value = b.arena.NewExpressionNode()
		}
		values[index] = value
	}
	return values, nil
}

// buildExpression encodes an expression, its source length and its annotation.
//
// Only loop variables store annotations directly on the identifier. Other identifiers
// store annotations on the expression node.
//
// Takes expression (ast_domain.Expression) which is the expression, or nil.
//
// Returns *template_ast_pwk.ExpressionNode which is its value, or nil.
// Returns error when the expression type is unknown or a nested value cannot be
// converted.
func (b *templateValueBuilder) buildExpression(expression ast_domain.Expression) (*template_ast_pwk.ExpressionNode, error) {
	if expression == nil {
		return nil, nil
	}
	payload, handled := b.buildLiteralPayload(expression)
	if !handled {
		var err error
		if payload, err = b.buildCompoundPayload(expression); err != nil {
			return nil, err
		}
	}
	annotation, err := b.buildAnnotation(expression.GetGoAnnotation())
	if err != nil {
		return nil, err
	}
	value := b.arena.NewExpressionNode()
	*value = template_ast_pwk.ExpressionNode{
		Payload:       payload,
		SourceLength:  safeconv.IntToInt32(expression.GetSourceLength()),
		GoAnnotations: annotation,
	}
	return value, nil
}

// buildLiteralPayload converts an identifier or a literal, which hold no nested
// expressions.
//
// Takes expression (ast_domain.Expression) which is the expression.
//
// Returns template_ast_pwk.ExpressionPayload which is the payload.
// Returns bool which is false when the expression is not an identifier or a literal.
func (b *templateValueBuilder) buildLiteralPayload(expression ast_domain.Expression) (template_ast_pwk.ExpressionPayload, bool) {
	switch typed := expression.(type) {
	case *ast_domain.Identifier:
		value := b.arena.NewIdentifier()
		*value = template_ast_pwk.Identifier{
			Name:             typed.Name,
			RelativeLocation: buildLocation(typed.RelativeLocation),
			SourceLength:     safeconv.IntToInt32(typed.SourceLength),
			GoAnnotations:    nil,
		}
		return template_ast_pwk.ExpressionPayloadIdentifier{Value: value}, true
	case *ast_domain.StringLiteral:
		value := b.arena.NewStringLiteral()
		*value = template_ast_pwk.StringLiteral{Value: typed.Value, RelativeLocation: buildLocation(typed.RelativeLocation)}
		return template_ast_pwk.ExpressionPayloadStringLiteral{Value: value}, true
	case *ast_domain.IntegerLiteral:
		value := b.arena.NewIntegerLiteral()
		*value = template_ast_pwk.IntegerLiteral{Value: typed.Value, RelativeLocation: buildLocation(typed.RelativeLocation)}
		return template_ast_pwk.ExpressionPayloadIntegerLiteral{Value: value}, true
	case *ast_domain.FloatLiteral:
		value := b.arena.NewFloatLiteral()
		*value = template_ast_pwk.FloatLiteral{Value: typed.Value, RelativeLocation: buildLocation(typed.RelativeLocation)}
		return template_ast_pwk.ExpressionPayloadFloatLiteral{Value: value}, true
	case *ast_domain.BooleanLiteral:
		value := b.arena.NewBooleanLiteral()
		*value = template_ast_pwk.BooleanLiteral{Value: typed.Value, RelativeLocation: buildLocation(typed.RelativeLocation)}
		return template_ast_pwk.ExpressionPayloadBooleanLiteral{Value: value}, true
	case *ast_domain.NilLiteral:
		value := b.arena.NewNilLiteral()
		*value = template_ast_pwk.NilLiteral{RelativeLocation: buildLocation(typed.RelativeLocation)}
		return template_ast_pwk.ExpressionPayloadNilLiteral{Value: value}, true
	case *ast_domain.RuneLiteral:
		value := b.arena.NewRuneLiteral()
		*value = template_ast_pwk.RuneLiteral{Value: typed.Value, RelativeLocation: buildLocation(typed.RelativeLocation)}
		return template_ast_pwk.ExpressionPayloadRuneLiteral{Value: value}, true
	case *ast_domain.DecimalLiteral:
		value := b.arena.NewDecimalLiteral()
		*value = template_ast_pwk.DecimalLiteral{Value: typed.Value, RelativeLocation: buildLocation(typed.RelativeLocation)}
		return template_ast_pwk.ExpressionPayloadDecimalLiteral{Value: value}, true
	case *ast_domain.BigIntLiteral:
		value := b.arena.NewBigIntLiteral()
		*value = template_ast_pwk.BigIntLiteral{Value: typed.Value, RelativeLocation: buildLocation(typed.RelativeLocation)}
		return template_ast_pwk.ExpressionPayloadBigIntLiteral{Value: value}, true
	default:
		return b.buildTemporalLiteralPayload(expression)
	}
}

// buildTemporalLiteralPayload converts a date, time, date-time or duration literal.
//
// Takes expression (ast_domain.Expression) which is the expression.
//
// Returns template_ast_pwk.ExpressionPayload which is the payload.
// Returns bool which is false when the expression is not a temporal literal.
func (b *templateValueBuilder) buildTemporalLiteralPayload(expression ast_domain.Expression) (template_ast_pwk.ExpressionPayload, bool) {
	switch typed := expression.(type) {
	case *ast_domain.DateTimeLiteral:
		value := b.arena.NewDateTimeLiteral()
		*value = template_ast_pwk.DateTimeLiteral{Value: typed.Value, RelativeLocation: buildLocation(typed.RelativeLocation)}
		return template_ast_pwk.ExpressionPayloadDateTimeLiteral{Value: value}, true
	case *ast_domain.DateLiteral:
		value := b.arena.NewDateLiteral()
		*value = template_ast_pwk.DateLiteral{Value: typed.Value, RelativeLocation: buildLocation(typed.RelativeLocation)}
		return template_ast_pwk.ExpressionPayloadDateLiteral{Value: value}, true
	case *ast_domain.TimeLiteral:
		value := b.arena.NewTimeLiteral()
		*value = template_ast_pwk.TimeLiteral{Value: typed.Value, RelativeLocation: buildLocation(typed.RelativeLocation)}
		return template_ast_pwk.ExpressionPayloadTimeLiteral{Value: value}, true
	case *ast_domain.DurationLiteral:
		value := b.arena.NewDurationLiteral()
		*value = template_ast_pwk.DurationLiteral{Value: typed.Value, RelativeLocation: buildLocation(typed.RelativeLocation)}
		return template_ast_pwk.ExpressionPayloadDurationLiteral{Value: value}, true
	default:
		return nil, false
	}
}

// buildCompoundPayload converts an expression that holds nested expressions.
//
// Takes expression (ast_domain.Expression) which is the expression.
//
// Returns template_ast_pwk.ExpressionPayload which is the payload.
// Returns error when the expression type is unknown or a nested value cannot be
// converted.
func (b *templateValueBuilder) buildCompoundPayload(expression ast_domain.Expression) (template_ast_pwk.ExpressionPayload, error) {
	switch typed := expression.(type) {
	case *ast_domain.MemberExpression:
		return b.buildMemberPayload(typed)
	case *ast_domain.IndexExpression:
		return b.buildIndexPayload(typed)
	case *ast_domain.UnaryExpression:
		return b.buildUnaryPayload(typed)
	case *ast_domain.BinaryExpression:
		return b.buildBinaryPayload(typed)
	case *ast_domain.CallExpression:
		return b.buildCallPayload(typed)
	case *ast_domain.ForInExpression:
		return b.buildForInPayload(typed)
	case *ast_domain.ArrayLiteral:
		elements, err := b.buildExpressionList(typed.Elements)
		if err != nil {
			return nil, err
		}
		value := b.arena.NewArrayLiteral()
		*value = template_ast_pwk.ArrayLiteral{Elements: elements, RelativeLocation: buildLocation(typed.RelativeLocation)}
		return template_ast_pwk.ExpressionPayloadArrayLiteral{Value: value}, nil
	case *ast_domain.ObjectLiteral:
		return b.buildObjectPayload(typed)
	case *ast_domain.TernaryExpression:
		return b.buildTernaryPayload(typed)
	case *ast_domain.TemplateLiteral:
		return b.buildTemplateLiteralPayload(typed)
	default:
		return nil, fmt.Errorf("unhandled expression type for encoding: %T", expression)
	}
}

// buildMemberPayload converts a member access.
//
// Takes expression (*ast_domain.MemberExpression) which is the access.
//
// Returns template_ast_pwk.ExpressionPayload which is the payload.
// Returns error when an operand cannot be converted.
func (b *templateValueBuilder) buildMemberPayload(expression *ast_domain.MemberExpression) (template_ast_pwk.ExpressionPayload, error) {
	value := b.arena.NewMemberExpression()
	*value = template_ast_pwk.MemberExpression{Optional: expression.Optional, Computed: expression.Computed, RelativeLocation: buildLocation(expression.RelativeLocation), Base: nil, Property: nil}
	var err error
	if value.Base, err = b.buildExpression(expression.Base); err != nil {
		return nil, err
	}
	if value.Property, err = b.buildExpression(expression.Property); err != nil {
		return nil, err
	}
	return template_ast_pwk.ExpressionPayloadMemberExpression{Value: value}, nil
}

// buildIndexPayload converts an index access, including every type argument of a generic
// instantiation.
//
// Takes expression (*ast_domain.IndexExpression) which is the access.
//
// Returns template_ast_pwk.ExpressionPayload which is the payload.
// Returns error when an operand cannot be converted.
func (b *templateValueBuilder) buildIndexPayload(expression *ast_domain.IndexExpression) (template_ast_pwk.ExpressionPayload, error) {
	value := b.arena.NewIndexExpression()
	*value = template_ast_pwk.IndexExpression{Optional: expression.Optional, RelativeLocation: buildLocation(expression.RelativeLocation), Base: nil, Index: nil, Indices: nil}
	var err error
	if value.Base, err = b.buildExpression(expression.Base); err != nil {
		return nil, err
	}
	if value.Index, err = b.buildExpression(expression.Index); err != nil {
		return nil, err
	}
	if value.Indices, err = b.buildExpressionList(expression.Indices); err != nil {
		return nil, err
	}
	return template_ast_pwk.ExpressionPayloadIndexExpression{Value: value}, nil
}

// buildUnaryPayload converts a unary operation.
//
// Takes expression (*ast_domain.UnaryExpression) which is the operation.
//
// Returns template_ast_pwk.ExpressionPayload which is the payload.
// Returns error when the operator is unknown or the operand cannot be converted.
func (b *templateValueBuilder) buildUnaryPayload(expression *ast_domain.UnaryExpression) (template_ast_pwk.ExpressionPayload, error) {
	operator := slices.Index(unaryOperators[:], expression.Operator)
	if operator < 0 {
		return nil, fmt.Errorf("unknown unary operator %q", expression.Operator)
	}
	value := b.arena.NewUnaryExpression()
	*value = template_ast_pwk.UnaryExpression{
		Operator:         template_ast_pwk.UnaryOperator(safeconv.IntToUint8(operator)),
		RelativeLocation: buildLocation(expression.RelativeLocation),
		Right:            nil,
	}
	var err error
	if value.Right, err = b.buildExpression(expression.Right); err != nil {
		return nil, err
	}
	return template_ast_pwk.ExpressionPayloadUnaryExpression{Value: value}, nil
}

// buildBinaryPayload converts a binary operation.
//
// Takes expression (*ast_domain.BinaryExpression) which is the operation.
//
// Returns template_ast_pwk.ExpressionPayload which is the payload.
// Returns error when the operator is unknown or an operand cannot be converted.
func (b *templateValueBuilder) buildBinaryPayload(expression *ast_domain.BinaryExpression) (template_ast_pwk.ExpressionPayload, error) {
	operator := slices.Index(binaryOperators[:], expression.Operator)
	if operator < 0 {
		return nil, fmt.Errorf("unknown binary operator %q", expression.Operator)
	}
	value := b.arena.NewBinaryExpression()
	*value = template_ast_pwk.BinaryExpression{
		Operator:         template_ast_pwk.BinaryOperator(safeconv.IntToUint8(operator)),
		RelativeLocation: buildLocation(expression.RelativeLocation),
		Left:             nil,
		Right:            nil,
	}
	var err error
	if value.Left, err = b.buildExpression(expression.Left); err != nil {
		return nil, err
	}
	if value.Right, err = b.buildExpression(expression.Right); err != nil {
		return nil, err
	}
	return template_ast_pwk.ExpressionPayloadBinaryExpression{Value: value}, nil
}

// buildCallPayload converts a call.
//
// Takes expression (*ast_domain.CallExpression) which is the call.
//
// Returns template_ast_pwk.ExpressionPayload which is the payload.
// Returns error when the callee or an argument cannot be converted.
func (b *templateValueBuilder) buildCallPayload(expression *ast_domain.CallExpression) (template_ast_pwk.ExpressionPayload, error) {
	value := b.arena.NewCallExpression()
	*value = template_ast_pwk.CallExpression{
		LeftParenthesisLocation:  buildLocation(expression.LparenLocation),
		RightParenthesisLocation: buildLocation(expression.RparenLocation),
		RelativeLocation:         buildLocation(expression.RelativeLocation),
		Callee:                   nil,
		Arguments:                nil,
	}
	var err error
	if value.Callee, err = b.buildExpression(expression.Callee); err != nil {
		return nil, err
	}
	if value.Arguments, err = b.buildExpressionList(expression.Args); err != nil {
		return nil, err
	}
	return template_ast_pwk.ExpressionPayloadCallExpression{Value: value}, nil
}

// buildForInPayload converts a loop header.
//
// Takes expression (*ast_domain.ForInExpression) which is the header.
//
// Returns template_ast_pwk.ExpressionPayload which is the payload.
// Returns error when a variable or the collection cannot be converted.
func (b *templateValueBuilder) buildForInPayload(expression *ast_domain.ForInExpression) (template_ast_pwk.ExpressionPayload, error) {
	indexVariable, itemVariable, err := b.buildLoopVariables(expression)
	if err != nil {
		return nil, err
	}
	collection, err := b.buildExpression(expression.Collection)
	if err != nil {
		return nil, err
	}
	value := b.arena.NewForInExpression()
	*value = template_ast_pwk.ForInExpression{
		RelativeLocation: buildLocation(expression.RelativeLocation),
		IndexVariable:    indexVariable,
		ItemVariable:     itemVariable,
		Collection:       collection,
	}
	return template_ast_pwk.ExpressionPayloadForInExpression{Value: value}, nil
}

// buildLoopVariables converts the index and item variables of a loop header.
//
// Takes expression (*ast_domain.ForInExpression) which is the header.
//
// Returns indexVariable (*template_ast_pwk.Identifier) which is the index variable, or
// nil.
// Returns itemVariable (*template_ast_pwk.Identifier) which is the item variable, or nil.
// Returns err (error) when a variable's annotation cannot be converted.
func (b *templateValueBuilder) buildLoopVariables(expression *ast_domain.ForInExpression) (indexVariable, itemVariable *template_ast_pwk.Identifier, err error) {
	if indexVariable, err = b.buildIdentifier(expression.IndexVariable); err != nil {
		return nil, nil, err
	}
	if itemVariable, err = b.buildIdentifier(expression.ItemVariable); err != nil {
		return nil, nil, err
	}
	return indexVariable, itemVariable, nil
}

// buildObjectPayload encodes an object literal and preserves nil entries as empty
// expression nodes.
//
// Takes expression (*ast_domain.ObjectLiteral) which is the literal.
//
// Returns template_ast_pwk.ExpressionPayload which is the payload.
// Returns error when a value cannot be converted.
func (b *templateValueBuilder) buildObjectPayload(expression *ast_domain.ObjectLiteral) (template_ast_pwk.ExpressionPayload, error) {
	value := b.arena.NewObjectLiteral()
	*value = template_ast_pwk.ObjectLiteral{RelativeLocation: buildLocation(expression.RelativeLocation), Pairs: nil}
	if len(expression.Pairs) > 0 {
		value.Pairs = make(map[string]*template_ast_pwk.ExpressionNode, len(expression.Pairs))
		for key, pairExpression := range expression.Pairs {
			pairValue, err := b.buildExpression(pairExpression)
			if err != nil {
				return nil, err
			}
			if pairValue == nil {
				pairValue = b.arena.NewExpressionNode()
			}
			value.Pairs[key] = pairValue
		}
	}
	return template_ast_pwk.ExpressionPayloadObjectLiteral{Value: value}, nil
}

// buildTernaryPayload converts a conditional expression.
//
// Takes expression (*ast_domain.TernaryExpression) which is the conditional.
//
// Returns template_ast_pwk.ExpressionPayload which is the payload.
// Returns error when an operand cannot be converted.
func (b *templateValueBuilder) buildTernaryPayload(expression *ast_domain.TernaryExpression) (template_ast_pwk.ExpressionPayload, error) {
	value := b.arena.NewTernaryExpression()
	*value = template_ast_pwk.TernaryExpression{RelativeLocation: buildLocation(expression.RelativeLocation), Condition: nil, Consequent: nil, Alternate: nil}
	var err error
	if value.Condition, err = b.buildExpression(expression.Condition); err != nil {
		return nil, err
	}
	if value.Consequent, err = b.buildExpression(expression.Consequent); err != nil {
		return nil, err
	}
	if value.Alternate, err = b.buildExpression(expression.Alternate); err != nil {
		return nil, err
	}
	return template_ast_pwk.ExpressionPayloadTernaryExpression{Value: value}, nil
}

// buildTemplateLiteralPayload converts a template literal.
//
// Takes expression (*ast_domain.TemplateLiteral) which is the literal.
//
// Returns template_ast_pwk.ExpressionPayload which is the payload.
// Returns error when an interpolated expression cannot be converted.
func (b *templateValueBuilder) buildTemplateLiteralPayload(expression *ast_domain.TemplateLiteral) (template_ast_pwk.ExpressionPayload, error) {
	value := b.arena.NewTemplateLiteral()
	*value = template_ast_pwk.TemplateLiteral{RelativeLocation: buildLocation(expression.RelativeLocation), Parts: nil}
	if len(expression.Parts) > 0 {
		value.Parts = b.arena.MakeTemplateLiteralParts(len(expression.Parts))
		for index := range expression.Parts {
			part := &expression.Parts[index]
			partValue := template_ast_pwk.TemplateLiteralPart{IsLiteral: part.IsLiteral, Literal: part.Literal, Location: buildLocation(part.RelativeLocation), Expression: nil}
			var err error
			if partValue.Expression, err = b.buildExpression(part.Expression); err != nil {
				return nil, err
			}
			value.Parts[index] = partValue
		}
	}
	return template_ast_pwk.ExpressionPayloadTemplateLiteral{Value: value}, nil
}

// buildTypeInformation converts resolved type information.
//
// The Go type expression is stored as its printed form and parsed again on decode.
//
// Takes typeInformation (*ast_domain.ResolvedTypeInfo) which is the information, or nil.
//
// Returns *template_ast_pwk.ResolvedTypeInformation which is its value, or nil.
func (b *templateValueBuilder) buildTypeInformation(typeInformation *ast_domain.ResolvedTypeInfo) *template_ast_pwk.ResolvedTypeInformation {
	if typeInformation == nil {
		return nil
	}
	value := b.arena.NewResolvedTypeInformation()
	*value = template_ast_pwk.ResolvedTypeInformation{
		UnderlyingTypeString:    typeInformation.UnderlyingTypeString,
		PackageAlias:            typeInformation.PackageAlias,
		CanonicalPackagePath:    typeInformation.CanonicalPackagePath,
		InitialPackagePath:      typeInformation.InitialPackagePath,
		InitialFilePath:         typeInformation.InitialFilePath,
		IsSynthetic:             typeInformation.IsSynthetic,
		IsExportedPackageSymbol: typeInformation.IsExportedPackageSymbol,
		CanonicalTypeString:     typeInformation.CanonicalTypeString,
		TypeExpressionString:    "",
	}
	if typeInformation.TypeExpression != nil {
		value.TypeExpressionString = goastutil.ASTToTypeString(typeInformation.TypeExpression)
	}
	return value
}

// buildSymbol converts a resolved symbol.
//
// Takes symbol (*ast_domain.ResolvedSymbol) which is the symbol, or nil.
//
// Returns *template_ast_pwk.ResolvedSymbol which is its value, or nil.
func (b *templateValueBuilder) buildSymbol(symbol *ast_domain.ResolvedSymbol) *template_ast_pwk.ResolvedSymbol {
	if symbol == nil {
		return nil
	}
	value := b.arena.NewResolvedSymbol()
	*value = template_ast_pwk.ResolvedSymbol{
		Name:                symbol.Name,
		ReferenceLocation:   buildLocation(symbol.ReferenceLocation),
		DeclarationLocation: buildLocation(symbol.DeclarationLocation),
	}
	return value
}

// buildPropertyValues converts the properties of a partial invocation.
//
// Takes properties (map[string]ast_domain.PropValue) which maps property names to values.
//
// Returns map[string]template_ast_pwk.PropertyValue which holds the values, or nil.
// Returns error when an expression or annotation cannot be converted.
func (b *templateValueBuilder) buildPropertyValues(properties map[string]ast_domain.PropValue) (map[string]template_ast_pwk.PropertyValue, error) {
	if len(properties) == 0 {
		return nil, nil
	}
	values := make(map[string]template_ast_pwk.PropertyValue, len(properties))
	for name, property := range properties {
		value := template_ast_pwk.PropertyValue{
			GoFieldName:       property.GoFieldName,
			Location:          buildLocation(property.Location),
			NameLocation:      buildLocation(property.NameLocation),
			IsLoopDependent:   property.IsLoopDependent,
			Expression:        nil,
			InvokerAnnotation: nil,
		}
		var err error
		if value.Expression, err = b.buildExpression(property.Expression); err != nil {
			return nil, fmt.Errorf("property %q: %w", name, err)
		}
		if value.InvokerAnnotation, err = b.buildAnnotation(property.InvokerAnnotation); err != nil {
			return nil, fmt.Errorf("property %q: %w", name, err)
		}
		values[name] = value
	}
	return values, nil
}

// buildInvocation converts a partial invocation, once per distinct pointer.
//
// Takes invocation (*ast_domain.PartialInvocationInfo) which is the invocation, or nil.
//
// Returns *template_ast_pwk.PartialInvocationInformation which is its shared value, or nil.
// Returns error when a prop cannot be converted.
func (b *templateValueBuilder) buildInvocation(invocation *ast_domain.PartialInvocationInfo) (*template_ast_pwk.PartialInvocationInformation, error) {
	if invocation == nil {
		return nil, nil
	}
	if value, converted := b.invocations[invocation]; converted {
		return value, nil
	}
	if b.invocations == nil {
		b.invocations = make(map[*ast_domain.PartialInvocationInfo]*template_ast_pwk.PartialInvocationInformation)
	}
	value := b.arena.NewPartialInvocationInformation()
	*value = template_ast_pwk.PartialInvocationInformation{
		InvocationKey:        invocation.InvocationKey,
		PartialAlias:         invocation.PartialAlias,
		PartialPackageName:   invocation.PartialPackageName,
		InvokerPackageAlias:  invocation.InvokerPackageAlias,
		InvokerInvocationKey: invocation.InvokerInvocationKey,
		Location:             buildLocation(invocation.Location),
		RequestOverrides:     nil,
		PassedProperties:     nil,
	}
	b.invocations[invocation] = value
	var err error
	if value.RequestOverrides, err = b.buildPropertyValues(invocation.RequestOverrides); err != nil {
		return nil, fmt.Errorf("building RequestOverrides: %w", err)
	}
	if value.PassedProperties, err = b.buildPropertyValues(invocation.PassedProps); err != nil {
		return nil, fmt.Errorf("building PassedProps: %w", err)
	}
	return value, nil
}

// buildAnnotation encodes each distinct annotation pointer once, including cyclic
// references through partial invocations.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which is the annotation, or nil.
//
// Returns *template_ast_pwk.GoGeneratorAnnotation which is its shared value, or nil.
// Returns error which wraps ErrNonPersistedAnnotation when rejectNonPersisted is set and
// the annotation carries a field the format does not hold, or when a nested value cannot
// be converted.
func (b *templateValueBuilder) buildAnnotation(annotation *ast_domain.GoGeneratorAnnotation) (*template_ast_pwk.GoGeneratorAnnotation, error) {
	if annotation == nil {
		return nil, nil
	}
	if value, converted := b.annotations[annotation]; converted {
		return value, nil
	}
	if field := nonPersistedFieldOf(annotation); b.rejectNonPersisted && field != "" {
		return nil, fmt.Errorf("%w: %s", ErrNonPersistedAnnotation, field)
	}
	if b.annotations == nil {
		b.annotations = make(map[*ast_domain.GoGeneratorAnnotation]*template_ast_pwk.GoGeneratorAnnotation)
	}
	value := b.arena.NewGoGeneratorAnnotation()
	*value = template_ast_pwk.GoGeneratorAnnotation{
		ResolvedType:                   b.buildTypeInformation(annotation.ResolvedType),
		Symbol:                         b.buildSymbol(annotation.Symbol),
		BaseCodeGenerationVariableName: annotation.BaseCodeGenVarName,
		OriginalPackageAlias:           annotation.OriginalPackageAlias,
		OriginalSourcePath:             annotation.OriginalSourcePath,
		GeneratedSourcePath:            annotation.GeneratedSourcePath,
		ParentTypeName:                 annotation.ParentTypeName,
		FieldTag:                       annotation.FieldTag,
		NeedsCSRF:                      annotation.NeedsCSRF,
		IsStatic:                       annotation.IsStatic,
		DynamicAttributeOrigins:        annotation.DynamicAttributeOrigins,
		IsStructurallyStatic:           annotation.IsStructurallyStatic,
		Stringability:                  safeconv.IntToInt32(annotation.Stringability),
		IsPointerToStringable:          annotation.IsPointerToStringable,
		NeedsRuntimeSafetyCheck:        annotation.NeedsRuntimeSafetyCheck,
		SourceInvocationKey:            annotation.SourceInvocationKey,
		IsCollectionCall:               annotation.IsCollectionCall,
		IsHybridCollection:             annotation.IsHybridCollection,
		IsMapAccess:                    annotation.IsMapAccess,
		IsFullyPrerenderable:           annotation.IsFullyPrerenderable,
		IsTypeInstantiation:            annotation.IsTypeInstantiation,
		CollectionKind:                 uint8(annotation.CollectionKind),
		SourceSet:                      b.buildSourceSet(annotation.Srcset),
		PropertyDataSource:             nil,
		PartialInformation:             nil,
		EffectiveKeyExpression:         nil,
	}
	b.annotations[annotation] = value
	if source := annotation.PropDataSource; source != nil {
		value.PropertyDataSource = b.arena.NewPropertyDataSource()
		*value.PropertyDataSource = template_ast_pwk.PropertyDataSource{
			ResolvedType:                   b.buildTypeInformation(source.ResolvedType),
			Symbol:                         b.buildSymbol(source.Symbol),
			BaseCodeGenerationVariableName: source.BaseCodeGenVarName,
		}
	}
	var err error
	if value.PartialInformation, err = b.buildInvocation(annotation.PartialInfo); err != nil {
		return nil, fmt.Errorf("building PartialInfo: %w", err)
	}
	if value.EffectiveKeyExpression, err = b.buildExpression(annotation.EffectiveKeyExpression); err != nil {
		return nil, fmt.Errorf("building EffectiveKeyExpression: %w", err)
	}
	return value, nil
}

// buildSourceSet converts the responsive image variants of an annotation.
//
// Takes variants ([]ast_domain.ResponsiveVariantMetadata) which are the variants.
//
// Returns []template_ast_pwk.ResponsiveVariantMetadata which holds the values, or nil.
func (b *templateValueBuilder) buildSourceSet(variants []ast_domain.ResponsiveVariantMetadata) []template_ast_pwk.ResponsiveVariantMetadata {
	if len(variants) == 0 {
		return nil
	}
	values := b.arena.MakeResponsiveVariantMetadatas(len(variants))
	for index, variant := range variants {
		values[index] = template_ast_pwk.ResponsiveVariantMetadata{
			Width:      safeconv.IntToInt32(variant.Width),
			Height:     safeconv.IntToInt32(variant.Height),
			Density:    variant.Density,
			VariantKey: variant.VariantKey,
			URL:        variant.URL,
		}
	}
	return values
}
