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
	goast "go/ast"
	"go/parser"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_schema/template_ast_pwk"
)

// buildIdentifier converts an identifier.
//
// Takes view (template_ast_pwk.IdentifierView) which is the identifier.
// Takes sourceLength (int) which is the source length to record on it.
//
// Returns *ast_domain.Identifier which is its domain value.
// Returns error when its annotation cannot be converted.
func (b *templateDomainBuilder) buildIdentifier(view template_ast_pwk.IdentifierView, sourceLength int) (*ast_domain.Identifier, error) {
	identifier := &ast_domain.Identifier{Name: view.NamePinned(), SourceLength: sourceLength, RelativeLocation: buildDomainLocation(view.RelativeLocation()), GoAnnotations: nil}
	var err error
	if identifier.GoAnnotations, err = b.buildOptionalAnnotation(view.GoAnnotations()); err != nil {
		return nil, err
	}
	return identifier, nil
}

// buildLoopVariable converts an optional loop variable identifier, which records its own
// source length.
//
// Takes view (template_ast_pwk.IdentifierView) which is the identifier.
// Takes present (bool) which is false when the variable is absent.
//
// Returns *ast_domain.Identifier which is its domain value, or nil.
// Returns error when its annotation cannot be converted.
func (b *templateDomainBuilder) buildLoopVariable(view template_ast_pwk.IdentifierView, present bool) (*ast_domain.Identifier, error) {
	if !present {
		return nil, nil
	}
	return b.buildIdentifier(view, int(view.SourceLength()))
}

// buildOptionalExpression converts an optional expression.
//
// Takes view (template_ast_pwk.ExpressionNodeView) which is the expression node.
// Takes present (bool) which is false when the expression is absent.
//
// Returns ast_domain.Expression which is the expression, or nil.
// Returns error when the expression cannot be converted.
func (b *templateDomainBuilder) buildOptionalExpression(view template_ast_pwk.ExpressionNodeView, present bool) (ast_domain.Expression, error) {
	if !present {
		return nil, nil
	}
	return b.buildExpression(view)
}

// buildExpressionList converts a list of expressions.
//
// Takes count (int) which is the number of expressions.
// Takes expressionAt (func(int) template_ast_pwk.ExpressionNodeView) which reads one.
//
// Returns []ast_domain.Expression which holds the expressions, or nil.
// Returns error when an expression cannot be converted.
func (b *templateDomainBuilder) buildExpressionList(count int, expressionAt func(int) template_ast_pwk.ExpressionNodeView) ([]ast_domain.Expression, error) {
	if count == 0 {
		return nil, nil
	}
	expressions := make([]ast_domain.Expression, count)
	for index := range count {
		expression, err := b.buildExpression(expressionAt(index))
		if err != nil {
			return nil, err
		}
		expressions[index] = expression
	}
	return expressions, nil
}

// buildExpression decodes an expression and charges one visit to the expression budget.
//
// Nodes without a payload decode to nil.
//
// Takes view (template_ast_pwk.ExpressionNodeView) which is the expression node.
//
// Returns ast_domain.Expression which is the expression, or nil.
// Returns error which wraps errCorruptAST when the expression budget runs out, or when a
// nested value cannot be converted.
func (b *templateDomainBuilder) buildExpression(view template_ast_pwk.ExpressionNodeView) (ast_domain.Expression, error) {
	if b.expressionBudget <= 0 {
		return nil, errExpressionBudgetExceeded
	}
	b.expressionBudget--
	if !view.HasPayload() {
		return nil, nil
	}
	payload := view.Payload()
	sourceLength := int(view.SourceLength())
	expression, handled, err := buildLiteralExpression(payload, sourceLength)
	if err != nil {
		return nil, err
	}
	if !handled {
		if expression, err = b.buildCompoundExpression(payload, sourceLength); err != nil {
			return nil, err
		}
	}
	if annotationView, present := view.GoAnnotations(); present {
		annotation, err := b.buildAnnotation(annotationView)
		if err != nil {
			return nil, err
		}
		expression.SetGoAnnotation(annotation)
	}
	return expression, nil
}

// buildCompoundExpression converts an identifier or a payload that holds nested
// expressions.
//
// Takes payload (template_ast_pwk.ExpressionPayloadView) which is the payload.
// Takes sourceLength (int) which is the source length of the expression.
//
// Returns ast_domain.Expression which is the expression.
// Returns error which wraps errCorruptAST for an unknown tag, a mismatched payload, or
// when a nested value cannot be converted.
func (b *templateDomainBuilder) buildCompoundExpression(payload template_ast_pwk.ExpressionPayloadView, sourceLength int) (ast_domain.Expression, error) {
	tag := payload.Tag()
	switch tag {
	case template_ast_pwk.ExpressionPayloadTagIdentifier:
		view, ok := payload.AsIdentifier()
		return decodeCompoundPayload(view, ok, tag, sourceLength, b.buildIdentifier)
	case template_ast_pwk.ExpressionPayloadTagMemberExpression:
		view, ok := payload.AsMemberExpression()
		return decodeCompoundPayload(view, ok, tag, sourceLength, b.buildMemberExpression)
	case template_ast_pwk.ExpressionPayloadTagIndexExpression:
		view, ok := payload.AsIndexExpression()
		return decodeCompoundPayload(view, ok, tag, sourceLength, b.buildIndexExpression)
	case template_ast_pwk.ExpressionPayloadTagUnaryExpression:
		view, ok := payload.AsUnaryExpression()
		return decodeCompoundPayload(view, ok, tag, sourceLength, b.buildUnaryExpression)
	case template_ast_pwk.ExpressionPayloadTagBinaryExpression:
		view, ok := payload.AsBinaryExpression()
		return decodeCompoundPayload(view, ok, tag, sourceLength, b.buildBinaryExpression)
	case template_ast_pwk.ExpressionPayloadTagCallExpression:
		view, ok := payload.AsCallExpression()
		return decodeCompoundPayload(view, ok, tag, sourceLength, b.buildCallExpression)
	case template_ast_pwk.ExpressionPayloadTagForInExpression:
		view, ok := payload.AsForInExpression()
		return decodeCompoundPayload(view, ok, tag, sourceLength, b.buildForInExpression)
	case template_ast_pwk.ExpressionPayloadTagArrayLiteral:
		view, ok := payload.AsArrayLiteral()
		return decodeCompoundPayload(view, ok, tag, sourceLength, b.buildArrayLiteral)
	case template_ast_pwk.ExpressionPayloadTagObjectLiteral:
		view, ok := payload.AsObjectLiteral()
		return decodeCompoundPayload(view, ok, tag, sourceLength, b.buildObjectLiteral)
	case template_ast_pwk.ExpressionPayloadTagTernaryExpression:
		view, ok := payload.AsTernaryExpression()
		return decodeCompoundPayload(view, ok, tag, sourceLength, b.buildTernaryExpression)
	case template_ast_pwk.ExpressionPayloadTagTemplateLiteral:
		view, ok := payload.AsTemplateLiteral()
		return decodeCompoundPayload(view, ok, tag, sourceLength, b.buildTemplateLiteral)
	default:
		return nil, fmt.Errorf("%w: expression tag %d", errCorruptAST, tag)
	}
}

// buildArrayLiteral converts an array literal.
//
// Takes view (template_ast_pwk.ArrayLiteralView) which is the literal.
// Takes sourceLength (int) which is its source length.
//
// Returns ast_domain.Expression which is the literal.
// Returns error when an element cannot be converted.
func (b *templateDomainBuilder) buildArrayLiteral(view template_ast_pwk.ArrayLiteralView, sourceLength int) (ast_domain.Expression, error) {
	elements, err := b.buildExpressionList(view.ElementsLen(), view.ElementsAt)
	if err != nil {
		return nil, err
	}
	return &ast_domain.ArrayLiteral{Elements: elements, RelativeLocation: buildDomainLocation(view.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil}, nil
}

// buildMemberExpression converts a member access.
//
// Takes view (template_ast_pwk.MemberExpressionView) which is the access.
// Takes sourceLength (int) which is its source length.
//
// Returns ast_domain.Expression which is the access.
// Returns error when an operand cannot be converted.
func (b *templateDomainBuilder) buildMemberExpression(view template_ast_pwk.MemberExpressionView, sourceLength int) (ast_domain.Expression, error) {
	expression := &ast_domain.MemberExpression{
		Optional:         view.Optional(),
		Computed:         view.Computed(),
		RelativeLocation: buildDomainLocation(view.RelativeLocation()),
		SourceLength:     sourceLength,
		Base:             nil,
		Property:         nil,
		GoAnnotations:    nil,
	}
	var err error
	if expression.Base, err = b.buildOptionalExpression(view.Base()); err != nil {
		return nil, err
	}
	if expression.Property, err = b.buildOptionalExpression(view.Property()); err != nil {
		return nil, err
	}
	return expression, nil
}

// buildIndexExpression converts an index access, including every type argument of a
// generic instantiation.
//
// Takes view (template_ast_pwk.IndexExpressionView) which is the access.
// Takes sourceLength (int) which is its source length.
//
// Returns ast_domain.Expression which is the access.
// Returns error when an operand cannot be converted.
func (b *templateDomainBuilder) buildIndexExpression(view template_ast_pwk.IndexExpressionView, sourceLength int) (ast_domain.Expression, error) {
	expression := &ast_domain.IndexExpression{
		Optional:         view.Optional(),
		RelativeLocation: buildDomainLocation(view.RelativeLocation()),
		SourceLength:     sourceLength,
		Base:             nil,
		Index:            nil,
		GoAnnotations:    nil,
		Indices:          nil,
	}
	var err error
	if expression.Base, err = b.buildOptionalExpression(view.Base()); err != nil {
		return nil, err
	}
	if expression.Index, err = b.buildOptionalExpression(view.Index()); err != nil {
		return nil, err
	}
	if expression.Indices, err = b.buildExpressionList(view.IndicesLen(), view.IndicesAt); err != nil {
		return nil, err
	}
	return expression, nil
}

// buildUnaryExpression converts a unary operation.
//
// Takes view (template_ast_pwk.UnaryExpressionView) which is the operation.
// Takes sourceLength (int) which is its source length.
//
// Returns ast_domain.Expression which is the operation.
// Returns error when the operand cannot be converted.
func (b *templateDomainBuilder) buildUnaryExpression(view template_ast_pwk.UnaryExpressionView, sourceLength int) (ast_domain.Expression, error) {
	operator := int(view.Operator())
	if operator >= len(unaryOperators) {
		return nil, fmt.Errorf("%w: unary operator %d", errCorruptAST, operator)
	}
	expression := &ast_domain.UnaryExpression{
		Operator:         unaryOperators[operator],
		RelativeLocation: buildDomainLocation(view.RelativeLocation()),
		SourceLength:     sourceLength,
		Right:            nil,
		GoAnnotations:    nil,
	}
	var err error
	if expression.Right, err = b.buildOptionalExpression(view.Right()); err != nil {
		return nil, err
	}
	return expression, nil
}

// buildBinaryExpression converts a binary operation.
//
// Takes view (template_ast_pwk.BinaryExpressionView) which is the operation.
// Takes sourceLength (int) which is its source length.
//
// Returns ast_domain.Expression which is the operation.
// Returns error when an operand cannot be converted.
func (b *templateDomainBuilder) buildBinaryExpression(view template_ast_pwk.BinaryExpressionView, sourceLength int) (ast_domain.Expression, error) {
	operator := int(view.Operator())
	if operator >= len(binaryOperators) {
		return nil, fmt.Errorf("%w: binary operator %d", errCorruptAST, operator)
	}
	expression := &ast_domain.BinaryExpression{
		Operator:         binaryOperators[operator],
		RelativeLocation: buildDomainLocation(view.RelativeLocation()),
		SourceLength:     sourceLength,
		Left:             nil,
		Right:            nil,
		GoAnnotations:    nil,
	}
	var err error
	if expression.Left, err = b.buildOptionalExpression(view.Left()); err != nil {
		return nil, err
	}
	if expression.Right, err = b.buildOptionalExpression(view.Right()); err != nil {
		return nil, err
	}
	return expression, nil
}

// buildCallExpression converts a call.
//
// Takes view (template_ast_pwk.CallExpressionView) which is the call.
// Takes sourceLength (int) which is its source length.
//
// Returns ast_domain.Expression which is the call.
// Returns error when the callee or an argument cannot be converted.
func (b *templateDomainBuilder) buildCallExpression(view template_ast_pwk.CallExpressionView, sourceLength int) (ast_domain.Expression, error) {
	expression := &ast_domain.CallExpression{
		RelativeLocation: buildDomainLocation(view.RelativeLocation()),
		LparenLocation:   buildDomainLocation(view.LeftParenthesisLocation()),
		RparenLocation:   buildDomainLocation(view.RightParenthesisLocation()),
		SourceLength:     sourceLength,
		Callee:           nil,
		GoAnnotations:    nil,
		Args:             nil,
	}
	var err error
	if expression.Callee, err = b.buildOptionalExpression(view.Callee()); err != nil {
		return nil, err
	}
	if expression.Args, err = b.buildExpressionList(view.ArgumentsLen(), view.ArgumentsAt); err != nil {
		return nil, err
	}
	return expression, nil
}

// buildForInExpression converts a loop header.
//
// Takes view (template_ast_pwk.ForInExpressionView) which is the header.
// Takes sourceLength (int) which is its source length.
//
// Returns ast_domain.Expression which is the header.
// Returns error when a variable or the collection cannot be converted.
func (b *templateDomainBuilder) buildForInExpression(view template_ast_pwk.ForInExpressionView, sourceLength int) (ast_domain.Expression, error) {
	indexVariable, itemVariable, err := b.buildLoopVariables(view)
	if err != nil {
		return nil, err
	}
	collection, err := b.buildOptionalExpression(view.Collection())
	if err != nil {
		return nil, err
	}
	return &ast_domain.ForInExpression{
		RelativeLocation: buildDomainLocation(view.RelativeLocation()),
		SourceLength:     sourceLength,
		IndexVariable:    indexVariable,
		ItemVariable:     itemVariable,
		Collection:       collection,
		GoAnnotations:    nil,
	}, nil
}

// buildLoopVariables converts the index and item variables of a loop header.
//
// Takes view (template_ast_pwk.ForInExpressionView) which is the header.
//
// Returns indexVariable (*ast_domain.Identifier) which is the index variable, or nil.
// Returns itemVariable (*ast_domain.Identifier) which is the item variable, or nil.
// Returns err (error) when a variable's annotation cannot be converted.
func (b *templateDomainBuilder) buildLoopVariables(view template_ast_pwk.ForInExpressionView) (indexVariable, itemVariable *ast_domain.Identifier, err error) {
	if indexVariable, err = b.buildLoopVariable(view.IndexVariable()); err != nil {
		return nil, nil, err
	}
	if itemVariable, err = b.buildLoopVariable(view.ItemVariable()); err != nil {
		return nil, nil, err
	}
	return indexVariable, itemVariable, nil
}

// buildObjectLiteral converts an object literal.
//
// Takes view (template_ast_pwk.ObjectLiteralView) which is the literal.
// Takes sourceLength (int) which is its source length.
//
// Returns ast_domain.Expression which is the literal.
// Returns error when a value cannot be converted.
func (b *templateDomainBuilder) buildObjectLiteral(view template_ast_pwk.ObjectLiteralView, sourceLength int) (ast_domain.Expression, error) {
	expression := &ast_domain.ObjectLiteral{RelativeLocation: buildDomainLocation(view.RelativeLocation()), SourceLength: sourceLength, Pairs: nil, GoAnnotations: nil}
	if count := view.PairsLen(); count > 0 {
		expression.Pairs = make(map[string]ast_domain.Expression, count)
		for index := range count {
			value, err := b.buildExpression(view.PairsValueAt(index))
			if err != nil {
				return nil, err
			}
			expression.Pairs[view.PairsKeyPinnedAt(index)] = value
		}
	}
	return expression, nil
}

// buildTernaryExpression converts a conditional expression.
//
// Takes view (template_ast_pwk.TernaryExpressionView) which is the conditional.
// Takes sourceLength (int) which is its source length.
//
// Returns ast_domain.Expression which is the conditional.
// Returns error when an operand cannot be converted.
func (b *templateDomainBuilder) buildTernaryExpression(view template_ast_pwk.TernaryExpressionView, sourceLength int) (ast_domain.Expression, error) {
	expression := &ast_domain.TernaryExpression{
		RelativeLocation: buildDomainLocation(view.RelativeLocation()),
		SourceLength:     sourceLength,
		Condition:        nil,
		Consequent:       nil,
		Alternate:        nil,
		GoAnnotations:    nil,
	}
	var err error
	if expression.Condition, err = b.buildOptionalExpression(view.Condition()); err != nil {
		return nil, err
	}
	if expression.Consequent, err = b.buildOptionalExpression(view.Consequent()); err != nil {
		return nil, err
	}
	if expression.Alternate, err = b.buildOptionalExpression(view.Alternate()); err != nil {
		return nil, err
	}
	return expression, nil
}

// buildTemplateLiteral converts a template literal.
//
// Takes view (template_ast_pwk.TemplateLiteralView) which is the literal.
// Takes sourceLength (int) which is its source length.
//
// Returns ast_domain.Expression which is the literal.
// Returns error when an interpolated expression cannot be converted.
func (b *templateDomainBuilder) buildTemplateLiteral(view template_ast_pwk.TemplateLiteralView, sourceLength int) (ast_domain.Expression, error) {
	expression := &ast_domain.TemplateLiteral{RelativeLocation: buildDomainLocation(view.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil, Parts: nil}
	if count := view.PartsLen(); count > 0 {
		expression.Parts = make([]ast_domain.TemplateLiteralPart, count)
		for index := range count {
			partView := view.PartsAt(index)
			part := ast_domain.TemplateLiteralPart{
				IsLiteral:        partView.IsLiteral(),
				Literal:          partView.LiteralPinned(),
				RelativeLocation: buildDomainLocation(partView.Location()),
				Expression:       nil,
				LoopItemDepth:    0,
			}
			var err error
			if part.Expression, err = b.buildOptionalExpression(partView.Expression()); err != nil {
				return nil, err
			}
			expression.Parts[index] = part
		}
	}
	return expression, nil
}

// buildTypeInformation converts resolved type information, parsing the stored type
// expression text back into a Go expression.
//
// Takes view (template_ast_pwk.ResolvedTypeInformationView) which is the information.
//
// Returns *ast_domain.ResolvedTypeInfo which is its domain value.
// Returns error when the stored type expression is not a Go expression.
func (b *templateDomainBuilder) buildTypeInformation(view template_ast_pwk.ResolvedTypeInformationView) (*ast_domain.ResolvedTypeInfo, error) {
	typeInformation := &ast_domain.ResolvedTypeInfo{
		PackageAlias:            view.PackageAliasPinned(),
		CanonicalPackagePath:    view.CanonicalPackagePathPinned(),
		CanonicalTypeString:     view.CanonicalTypeStringPinned(),
		UnderlyingTypeString:    view.UnderlyingTypeStringPinned(),
		InitialPackagePath:      view.InitialPackagePathPinned(),
		InitialFilePath:         view.InitialFilePathPinned(),
		IsSynthetic:             view.IsSynthetic(),
		IsExportedPackageSymbol: view.IsExportedPackageSymbol(),
		TypeExpression:          nil,
	}
	if typeString := view.TypeExpressionString(); typeString != "" {
		expression, err := b.typeExpression(typeString)
		if err != nil {
			return nil, err
		}
		typeInformation.TypeExpression = expression
	}
	return typeInformation, nil
}

// buildOptionalTypeInformation converts optional resolved type information.
//
// Takes view (template_ast_pwk.ResolvedTypeInformationView) which is the information.
// Takes present (bool) which is false when it is absent.
//
// Returns *ast_domain.ResolvedTypeInfo which is its domain value, or nil.
// Returns error when the stored type expression is not a Go expression.
func (b *templateDomainBuilder) buildOptionalTypeInformation(view template_ast_pwk.ResolvedTypeInformationView, present bool) (*ast_domain.ResolvedTypeInfo, error) {
	if !present {
		return nil, nil
	}
	return b.buildTypeInformation(view)
}

// typeExpression parses a persisted type expression, once per decode.
//
// Takes typeString (string) which is the persisted expression text.
//
// Returns goast.Expr which is the parsed expression, shared by every reference to the
// same text in the decoded template.
// Returns error when the text is not a Go expression.
func (b *templateDomainBuilder) typeExpression(typeString string) (goast.Expr, error) {
	if expression, parsed := b.typeExpressions[typeString]; parsed {
		return expression, nil
	}
	expression, err := parser.ParseExpr(typeString)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to re-parse type expression string '%s': %w", errCorruptAST, typeString, err)
	}
	if b.typeExpressions == nil {
		b.typeExpressions = make(map[string]goast.Expr)
	}
	b.typeExpressions[typeString] = expression
	return expression, nil
}

// buildPropertyValues converts the properties of a partial invocation.
//
// Takes count (int) which is the number of properties.
// Takes nameAt (func(int) string) which reads a property name.
// Takes valueAt (func(int) template_ast_pwk.PropertyValueView) which reads a property value.
//
// Returns map[string]ast_domain.PropValue which maps names to values, or nil.
// Returns error when an expression or annotation cannot be converted.
func (b *templateDomainBuilder) buildPropertyValues(count int, nameAt func(int) string, valueAt func(int) template_ast_pwk.PropertyValueView) (map[string]ast_domain.PropValue, error) {
	if count == 0 {
		return nil, nil
	}
	properties := make(map[string]ast_domain.PropValue, count)
	for index := range count {
		view := valueAt(index)
		property := ast_domain.PropValue{
			GoFieldName:       view.GoFieldNamePinned(),
			Location:          buildDomainLocation(view.Location()),
			NameLocation:      buildDomainLocation(view.NameLocation()),
			IsLoopDependent:   view.IsLoopDependent(),
			Expression:        nil,
			InvokerAnnotation: nil,
		}
		var err error
		if property.Expression, err = b.buildOptionalExpression(view.Expression()); err != nil {
			return nil, err
		}
		if property.InvokerAnnotation, err = b.buildOptionalAnnotation(view.InvokerAnnotation()); err != nil {
			return nil, err
		}
		properties[nameAt(index)] = property
	}
	return properties, nil
}

// buildInvocation converts a partial invocation, once per record.
//
// Takes view (template_ast_pwk.PartialInvocationInformationView) which is the invocation.
//
// Returns *ast_domain.PartialInvocationInfo which is its shared domain value.
// Returns error when a prop cannot be converted.
func (b *templateDomainBuilder) buildInvocation(view template_ast_pwk.PartialInvocationInformationView) (*ast_domain.PartialInvocationInfo, error) {
	recordIndex := view.RecordIndex()
	if invocation, decoded := b.invocations[recordIndex]; decoded {
		return invocation, nil
	}
	if b.invocations == nil {
		b.invocations = make(map[uint32]*ast_domain.PartialInvocationInfo)
	}
	invocation := &ast_domain.PartialInvocationInfo{
		InvocationKey:        view.InvocationKeyPinned(),
		PartialAlias:         view.PartialAliasPinned(),
		PartialPackageName:   view.PartialPackageNamePinned(),
		InvokerPackageAlias:  view.InvokerPackageAliasPinned(),
		InvokerInvocationKey: view.InvokerInvocationKeyPinned(),
		Location:             buildDomainLocation(view.Location()),
		RequestOverrides:     nil,
		PassedProps:          nil,
	}
	b.invocations[recordIndex] = invocation
	var err error
	if invocation.RequestOverrides, err = b.buildPropertyValues(view.RequestOverridesLen(), view.RequestOverridesKeyPinnedAt, view.RequestOverridesValueAt); err != nil {
		return nil, fmt.Errorf("unpacking RequestOverrides: %w", err)
	}
	if invocation.PassedProps, err = b.buildPropertyValues(view.PassedPropertiesLen(), view.PassedPropertiesKeyPinnedAt, view.PassedPropertiesValueAt); err != nil {
		return nil, fmt.Errorf("unpacking PassedProps: %w", err)
	}
	return invocation, nil
}

// buildOptionalAnnotation converts an optional generator annotation.
//
// Takes view (template_ast_pwk.GoGeneratorAnnotationView) which is the annotation.
// Takes present (bool) which is false when it is absent.
//
// Returns *ast_domain.GoGeneratorAnnotation which is its shared domain value, or nil.
// Returns error when the annotation cannot be converted.
func (b *templateDomainBuilder) buildOptionalAnnotation(view template_ast_pwk.GoGeneratorAnnotationView, present bool) (*ast_domain.GoGeneratorAnnotation, error) {
	if !present {
		return nil, nil
	}
	return b.buildAnnotation(view)
}

// buildAnnotation decodes each annotation record once, including cyclic references
// through partial invocations.
//
// Takes view (template_ast_pwk.GoGeneratorAnnotationView) which is the annotation.
//
// Returns *ast_domain.GoGeneratorAnnotation which is its shared domain value.
// Returns error which wraps errCorruptAST for an unknown collection kind, or when a
// nested value cannot be converted.
func (b *templateDomainBuilder) buildAnnotation(view template_ast_pwk.GoGeneratorAnnotationView) (*ast_domain.GoGeneratorAnnotation, error) {
	recordIndex := view.RecordIndex()
	if annotation, decoded := b.annotations[recordIndex]; decoded {
		return annotation, nil
	}
	collectionKind := ast_domain.CollectionKind(view.CollectionKind())
	if collectionKind > ast_domain.CollectionMap {
		return nil, fmt.Errorf("%w: unknown collection kind %d", errCorruptAST, collectionKind)
	}
	if b.annotations == nil {
		b.annotations = make(map[uint32]*ast_domain.GoGeneratorAnnotation)
	}
	annotation := &ast_domain.GoGeneratorAnnotation{
		NeedsCSRF:               view.NeedsCSRF(),
		IsStatic:                view.IsStatic(),
		IsStructurallyStatic:    view.IsStructurallyStatic(),
		Stringability:           int(view.Stringability()),
		IsPointerToStringable:   view.IsPointerToStringable(),
		NeedsRuntimeSafetyCheck: view.NeedsRuntimeSafetyCheck(),
		IsCollectionCall:        view.IsCollectionCall(),
		IsHybridCollection:      view.IsHybridCollection(),
		IsMapAccess:             view.IsMapAccess(),
		IsFullyPrerenderable:    view.IsFullyPrerenderable(),
		IsTypeInstantiation:     view.IsTypeInstantiation(),
		CollectionKind:          collectionKind,
		BaseCodeGenVarName:      optionalString(view.BaseCodeGenerationVariableNamePinned()),
		OriginalPackageAlias:    optionalString(view.OriginalPackageAliasPinned()),
		OriginalSourcePath:      optionalString(view.OriginalSourcePathPinned()),
		GeneratedSourcePath:     optionalString(view.GeneratedSourcePathPinned()),
		ParentTypeName:          optionalString(view.ParentTypeNamePinned()),
		FieldTag:                optionalString(view.FieldTagPinned()),
		SourceInvocationKey:     optionalString(view.SourceInvocationKeyPinned()),
		Symbol:                  buildOptionalSymbol(view.Symbol()),
		Srcset:                  buildDomainSourceSet(view),
		EffectiveKeyExpression:  nil,
		DynamicCollectionInfo:   nil,
		StaticCollectionLiteral: nil,
		DynamicAttributeOrigins: nil,
		ResolvedType:            nil,
		PartialInfo:             nil,
		PropDataSource:          nil,
		StaticCollectionData:    nil,
	}
	b.annotations[recordIndex] = annotation
	if err := b.buildAnnotationReferences(view, annotation); err != nil {
		return nil, err
	}
	if count := view.DynamicAttributeOriginsLen(); count > 0 {
		annotation.DynamicAttributeOrigins = make(map[string]string, count)
		for index := range count {
			annotation.DynamicAttributeOrigins[view.DynamicAttributeOriginsKeyPinnedAt(index)] = view.DynamicAttributeOriginsValuePinnedAt(index)
		}
	}
	return annotation, nil
}

// buildAnnotationReferences converts the type, prop source, partial invocation and key
// expression an annotation refers to.
//
// Takes view (template_ast_pwk.GoGeneratorAnnotationView) which is the annotation.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which receives the values.
//
// Returns error when a referenced value cannot be converted.
func (b *templateDomainBuilder) buildAnnotationReferences(view template_ast_pwk.GoGeneratorAnnotationView, annotation *ast_domain.GoGeneratorAnnotation) error {
	var err error
	if annotation.ResolvedType, err = b.buildOptionalTypeInformation(view.ResolvedType()); err != nil {
		return fmt.Errorf("unpacking ResolvedType: %w", err)
	}
	if sourceView, present := view.PropertyDataSource(); present {
		source := &ast_domain.PropDataSource{
			BaseCodeGenVarName: optionalString(sourceView.BaseCodeGenerationVariableNamePinned()),
			Symbol:             buildOptionalSymbol(sourceView.Symbol()),
			ResolvedType:       nil,
		}
		if source.ResolvedType, err = b.buildOptionalTypeInformation(sourceView.ResolvedType()); err != nil {
			return fmt.Errorf("unpacking PropDataSource: %w", err)
		}
		annotation.PropDataSource = source
	}
	if invocationView, present := view.PartialInformation(); present {
		if annotation.PartialInfo, err = b.buildInvocation(invocationView); err != nil {
			return fmt.Errorf("unpacking PartialInfo: %w", err)
		}
	}
	if annotation.EffectiveKeyExpression, err = b.buildOptionalExpression(view.EffectiveKeyExpression()); err != nil {
		return fmt.Errorf("unpacking EffectiveKeyExpression: %w", err)
	}
	return nil
}

// decodeCompoundPayload checks a union accessor result before calling convert.
//
// Takes view (V) which is the decoded union variant.
// Takes ok (bool) which reports whether the union held that variant.
// Takes tag (template_ast_pwk.ExpressionPayloadTag) which names the variant tag.
// Takes sourceLength (int) which is the source length of the expression.
// Takes convert (func(V, int) (E, error)) which converts view.
//
// Returns ast_domain.Expression which is the decoded expression.
// Returns error which wraps errCorruptAST when ok is false or convert fails.
func decodeCompoundPayload[V any, E ast_domain.Expression](
	view V,
	ok bool,
	tag template_ast_pwk.ExpressionPayloadTag,
	sourceLength int,
	convert func(V, int) (E, error),
) (ast_domain.Expression, error) {
	if !ok {
		return nil, fmt.Errorf("%w: unexpected expression payload for tag %d", errCorruptAST, tag)
	}
	return convert(view, sourceLength)
}

// decodeLiteralPayload checks a union accessor result before calling convert.
//
// Takes view (V) which is the decoded union variant.
// Takes ok (bool) which reports whether the union held that variant.
// Takes tag (template_ast_pwk.ExpressionPayloadTag) which names the variant tag.
// Takes convert (func(V) ast_domain.Expression) which converts view.
//
// Returns ast_domain.Expression which is the decoded literal.
// Returns bool which is true because the tag matched a literal variant.
// Returns error which wraps errCorruptAST when ok is false.
func decodeLiteralPayload[V any](
	view V,
	ok bool,
	tag template_ast_pwk.ExpressionPayloadTag,
	convert func(V) ast_domain.Expression,
) (ast_domain.Expression, bool, error) {
	if !ok {
		return nil, true, fmt.Errorf("%w: unexpected literal payload for tag %d", errCorruptAST, tag)
	}
	return convert(view), true, nil
}

// buildLiteralExpression converts a literal payload, which holds no nested expressions.
//
// Takes payload (template_ast_pwk.ExpressionPayloadView) which is the payload.
// Takes sourceLength (int) which is the source length of the expression.
//
// Returns ast_domain.Expression which is the literal.
// Returns bool which is false when the payload is not a literal.
// Returns error which wraps errCorruptAST when the union payload disagrees with its tag.
func buildLiteralExpression(payload template_ast_pwk.ExpressionPayloadView, sourceLength int) (ast_domain.Expression, bool, error) {
	tag := payload.Tag()
	switch tag {
	case template_ast_pwk.ExpressionPayloadTagStringLiteral:
		view, ok := payload.AsStringLiteral()
		return decodeLiteralPayload(view, ok, tag, func(v template_ast_pwk.StringLiteralView) ast_domain.Expression {
			return &ast_domain.StringLiteral{Value: v.ValuePinned(), RelativeLocation: buildDomainLocation(v.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil}
		})
	case template_ast_pwk.ExpressionPayloadTagIntegerLiteral:
		view, ok := payload.AsIntegerLiteral()
		return decodeLiteralPayload(view, ok, tag, func(v template_ast_pwk.IntegerLiteralView) ast_domain.Expression {
			return &ast_domain.IntegerLiteral{Value: v.Value(), RelativeLocation: buildDomainLocation(v.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil}
		})
	case template_ast_pwk.ExpressionPayloadTagFloatLiteral:
		view, ok := payload.AsFloatLiteral()
		return decodeLiteralPayload(view, ok, tag, func(v template_ast_pwk.FloatLiteralView) ast_domain.Expression {
			return &ast_domain.FloatLiteral{Value: v.Value(), RelativeLocation: buildDomainLocation(v.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil}
		})
	case template_ast_pwk.ExpressionPayloadTagBooleanLiteral:
		view, ok := payload.AsBooleanLiteral()
		return decodeLiteralPayload(view, ok, tag, func(v template_ast_pwk.BooleanLiteralView) ast_domain.Expression {
			return &ast_domain.BooleanLiteral{Value: v.Value(), RelativeLocation: buildDomainLocation(v.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil}
		})
	case template_ast_pwk.ExpressionPayloadTagNilLiteral:
		view, ok := payload.AsNilLiteral()
		return decodeLiteralPayload(view, ok, tag, func(v template_ast_pwk.NilLiteralView) ast_domain.Expression {
			return &ast_domain.NilLiteral{RelativeLocation: buildDomainLocation(v.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil}
		})
	case template_ast_pwk.ExpressionPayloadTagRuneLiteral:
		view, ok := payload.AsRuneLiteral()
		return decodeLiteralPayload(view, ok, tag, func(v template_ast_pwk.RuneLiteralView) ast_domain.Expression {
			return &ast_domain.RuneLiteral{Value: v.Value(), RelativeLocation: buildDomainLocation(v.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil}
		})
	default:
		return buildExtendedLiteralExpression(payload, sourceLength)
	}
}

// buildExtendedLiteralExpression converts numeric and temporal literal payloads.
//
// Takes payload (template_ast_pwk.ExpressionPayloadView) which is the payload.
// Takes sourceLength (int) which is the source length of the expression.
//
// Returns ast_domain.Expression which is the literal.
// Returns bool which is false when the payload is not a literal.
// Returns error which wraps errCorruptAST when the union payload disagrees with its tag.
func buildExtendedLiteralExpression(payload template_ast_pwk.ExpressionPayloadView, sourceLength int) (ast_domain.Expression, bool, error) {
	tag := payload.Tag()
	switch tag {
	case template_ast_pwk.ExpressionPayloadTagDecimalLiteral:
		view, ok := payload.AsDecimalLiteral()
		return decodeLiteralPayload(view, ok, tag, func(v template_ast_pwk.DecimalLiteralView) ast_domain.Expression {
			return &ast_domain.DecimalLiteral{Value: v.ValuePinned(), RelativeLocation: buildDomainLocation(v.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil}
		})
	case template_ast_pwk.ExpressionPayloadTagBigIntLiteral:
		view, ok := payload.AsBigIntLiteral()
		return decodeLiteralPayload(view, ok, tag, func(v template_ast_pwk.BigIntLiteralView) ast_domain.Expression {
			return &ast_domain.BigIntLiteral{Value: v.ValuePinned(), RelativeLocation: buildDomainLocation(v.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil}
		})
	case template_ast_pwk.ExpressionPayloadTagDateTimeLiteral:
		view, ok := payload.AsDateTimeLiteral()
		return decodeLiteralPayload(view, ok, tag, func(v template_ast_pwk.DateTimeLiteralView) ast_domain.Expression {
			return &ast_domain.DateTimeLiteral{Value: v.ValuePinned(), RelativeLocation: buildDomainLocation(v.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil}
		})
	case template_ast_pwk.ExpressionPayloadTagDateLiteral:
		view, ok := payload.AsDateLiteral()
		return decodeLiteralPayload(view, ok, tag, func(v template_ast_pwk.DateLiteralView) ast_domain.Expression {
			return &ast_domain.DateLiteral{Value: v.ValuePinned(), RelativeLocation: buildDomainLocation(v.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil}
		})
	case template_ast_pwk.ExpressionPayloadTagTimeLiteral:
		view, ok := payload.AsTimeLiteral()
		return decodeLiteralPayload(view, ok, tag, func(v template_ast_pwk.TimeLiteralView) ast_domain.Expression {
			return &ast_domain.TimeLiteral{Value: v.ValuePinned(), RelativeLocation: buildDomainLocation(v.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil}
		})
	case template_ast_pwk.ExpressionPayloadTagDurationLiteral:
		view, ok := payload.AsDurationLiteral()
		return decodeLiteralPayload(view, ok, tag, func(v template_ast_pwk.DurationLiteralView) ast_domain.Expression {
			return &ast_domain.DurationLiteral{Value: v.ValuePinned(), RelativeLocation: buildDomainLocation(v.RelativeLocation()), SourceLength: sourceLength, GoAnnotations: nil}
		})
	default:
		return nil, false, nil
	}
}

// buildOptionalSymbol converts an optional resolved symbol.
//
// Takes view (template_ast_pwk.ResolvedSymbolView) which is the symbol.
// Takes present (bool) which is false when it is absent.
//
// Returns *ast_domain.ResolvedSymbol which is its domain value, or nil.
func buildOptionalSymbol(view template_ast_pwk.ResolvedSymbolView, present bool) *ast_domain.ResolvedSymbol {
	if !present {
		return nil
	}
	return &ast_domain.ResolvedSymbol{
		Name:                view.NamePinned(),
		ReferenceLocation:   buildDomainLocation(view.ReferenceLocation()),
		DeclarationLocation: buildDomainLocation(view.DeclarationLocation()),
	}
}

// optionalString converts a nullable string.
//
// Takes value (string) which is the string.
// Takes present (bool) which is false when it is null.
//
// Returns *string which points to the string, or nil when it is null.
func optionalString(value string, present bool) *string {
	if !present {
		return nil
	}
	return new(value)
}

// buildDomainSourceSet converts the responsive image variants of an annotation.
//
// Takes view (template_ast_pwk.GoGeneratorAnnotationView) which is the annotation.
//
// Returns []ast_domain.ResponsiveVariantMetadata which holds the variants, or nil.
func buildDomainSourceSet(view template_ast_pwk.GoGeneratorAnnotationView) []ast_domain.ResponsiveVariantMetadata {
	count := view.SourceSetLen()
	if count == 0 {
		return nil
	}
	variants := make([]ast_domain.ResponsiveVariantMetadata, count)
	for index := range count {
		variant := view.SourceSetAt(index)
		variants[index] = ast_domain.ResponsiveVariantMetadata{
			Width:      int(variant.Width()),
			Height:     int(variant.Height()),
			Density:    variant.DensityPinned(),
			VariantKey: variant.VariantKeyPinned(),
			URL:        variant.URLPinned(),
		}
	}
	return variants
}
