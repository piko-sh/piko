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

package driven_code_emitter_go_stream

import (
	"context"
	"errors"
	"fmt"
	goast "go/ast"
	"go/token"
	"strconv"

	"piko.sh/piko/internal/ast/ast_domain"
)

var (
	errTestExpressionDepthExceeded = errors.New("expression nesting depth exceeded")
	errTestUnsupportedOperator     = errors.New("unsupported expression operator")
	testUnaryOperators             = map[ast_domain.UnaryOp]token.Token{
		ast_domain.OpNot:    token.NOT,
		ast_domain.OpNeg:    token.SUB,
		"+":                 token.ADD,
		ast_domain.OpAddrOf: token.AND,
	}
	testBinaryOperators = map[ast_domain.BinaryOp]token.Token{
		ast_domain.OpPlus:  token.ADD,
		ast_domain.OpMinus: token.SUB,
		ast_domain.OpMul:   token.MUL,
		ast_domain.OpDiv:   token.QUO,
		ast_domain.OpMod:   token.REM,
		ast_domain.OpEq:    token.EQL,
		ast_domain.OpNe:    token.NEQ,
		ast_domain.OpLt:    token.LSS,
		ast_domain.OpLe:    token.LEQ,
		ast_domain.OpGt:    token.GTR,
		ast_domain.OpGe:    token.GEQ,
		ast_domain.OpAnd:   token.LAND,
		ast_domain.OpOr:    token.LOR,
	}
)

func withTestEmitters(options *StreamEmitOptions) *StreamEmitOptions {
	if options.ExprEmitter == nil {
		options.ExprEmitter = testExprEmitter
	}
	if options.IslandEmitter == nil {
		options.IslandEmitter = testIslandEmitter
	}
	return options
}

func testExprEmitter(expr ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
	goExpr, err := testEmitExpression(expr, 0)
	if err != nil {
		return ident(identNil), nil, []*ast_domain.Diagnostic{
			ast_domain.NewDiagnostic(ast_domain.Error, err.Error(), "", ast_domain.Location{}, ""),
		}
	}
	return goExpr, nil, nil
}

func testIslandEmitter(_ context.Context, node *ast_domain.TemplateNode, _ *goast.Ident) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
	if node == nil {
		return ident(identNil), nil, nil
	}
	return &goast.CompositeLit{
		Type: &goast.ArrayType{Elt: &goast.StarExpr{X: runtimeSelector("TemplateNode")}},
		Elts: []goast.Expr{testHoleNode(node)},
	}, nil, nil
}

func testHoleNode(node *ast_domain.TemplateNode) goast.Expr {
	elts := []goast.Expr{
		&goast.KeyValueExpr{Key: ident("NodeType"), Value: testNodeTypeExpr(node.NodeType)},
	}
	if node.TagName != "" {
		elts = append(elts, &goast.KeyValueExpr{Key: ident("TagName"), Value: strLit(node.TagName)})
	}
	if len(node.Attributes) > 0 {
		attributeElts := make([]goast.Expr, 0, len(node.Attributes))
		for _, attribute := range node.Attributes {
			attributeElts = append(attributeElts, &goast.CompositeLit{
				Type: runtimeSelector(htmlAttributeTypeName),
				Elts: []goast.Expr{
					&goast.KeyValueExpr{Key: ident("Name"), Value: strLit(attribute.Name)},
					&goast.KeyValueExpr{Key: ident("Value"), Value: strLit(attribute.Value)},
				},
			})
		}
		elts = append(elts, &goast.KeyValueExpr{
			Key:   ident("Attributes"),
			Value: &goast.CompositeLit{Type: &goast.ArrayType{Elt: runtimeSelector(htmlAttributeTypeName)}, Elts: attributeElts},
		})
	}
	return &goast.UnaryExpr{Op: token.AND, X: &goast.CompositeLit{Type: runtimeSelector("TemplateNode"), Elts: elts}}
}

func testNodeTypeExpr(nodeType ast_domain.NodeType) goast.Expr {
	switch nodeType {
	case ast_domain.NodeText:
		return runtimeSelector("NodeText")
	case ast_domain.NodeComment:
		return runtimeSelector("NodeComment")
	case ast_domain.NodeFragment:
		return runtimeSelector("NodeFragment")
	default:
		return runtimeSelector("NodeElement")
	}
}

func testEmitExpression(expr ast_domain.Expression, depth int) (goast.Expr, error) {
	if expr == nil {
		return ident(identNil), nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("depth %d exceeds limit %d: %w", depth, ast_domain.MaxCloneDepth, errTestExpressionDepthExceeded)
	}
	switch typed := expr.(type) {
	case *ast_domain.StringLiteral:
		return strLit(typed.Value), nil
	case *ast_domain.IntegerLiteral:
		return &goast.BasicLit{Kind: token.INT, Value: strconv.FormatInt(typed.Value, 10)}, nil
	case *ast_domain.FloatLiteral:
		return &goast.BasicLit{Kind: token.FLOAT, Value: strconv.FormatFloat(typed.Value, 'f', -1, float64BitSize)}, nil
	case *ast_domain.BooleanLiteral:
		return ident(strconv.FormatBool(typed.Value)), nil
	case *ast_domain.NilLiteral:
		return ident(identNil), nil
	case *ast_domain.Identifier:
		return ident(typed.Name), nil
	case *ast_domain.MemberExpression:
		return testEmitMember(typed, depth)
	case *ast_domain.IndexExpression:
		return testEmitIndex(typed, depth)
	case *ast_domain.CallExpression:
		return testEmitCall(typed, depth)
	case *ast_domain.UnaryExpression:
		return testEmitUnary(typed, depth)
	case *ast_domain.BinaryExpression:
		return testEmitBinary(typed, depth)
	default:
		return ident(identNil), nil
	}
}

func testEmitMember(expr *ast_domain.MemberExpression, depth int) (goast.Expr, error) {
	baseExpr, err := testEmitExpression(expr.Base, depth+1)
	if err != nil {
		return nil, err
	}
	if property, ok := expr.Property.(*ast_domain.Identifier); ok {
		return &goast.SelectorExpr{X: baseExpr, Sel: ident(property.Name)}, nil
	}
	propertyExpr, err := testEmitExpression(expr.Property, depth+1)
	if err != nil {
		return nil, err
	}
	return &goast.IndexExpr{X: baseExpr, Index: propertyExpr}, nil
}

func testEmitIndex(expr *ast_domain.IndexExpression, depth int) (goast.Expr, error) {
	baseExpr, err := testEmitExpression(expr.Base, depth+1)
	if err != nil {
		return nil, err
	}
	indexExpr, err := testEmitExpression(expr.Index, depth+1)
	if err != nil {
		return nil, err
	}
	return &goast.IndexExpr{X: baseExpr, Index: indexExpr}, nil
}

func testEmitCall(expr *ast_domain.CallExpression, depth int) (goast.Expr, error) {
	calleeExpr, err := testEmitExpression(expr.Callee, depth+1)
	if err != nil {
		return nil, err
	}
	arguments := make([]goast.Expr, 0, len(expr.Args))
	for _, argument := range expr.Args {
		argumentExpr, argumentErr := testEmitExpression(argument, depth+1)
		if argumentErr != nil {
			return nil, argumentErr
		}
		arguments = append(arguments, argumentExpr)
	}
	return &goast.CallExpr{Fun: calleeExpr, Args: arguments}, nil
}

func testEmitUnary(expr *ast_domain.UnaryExpression, depth int) (goast.Expr, error) {
	operator, ok := testUnaryOperators[expr.Operator]
	if !ok {
		return nil, fmt.Errorf("unsupported unary operator %q: %w", expr.Operator, errTestUnsupportedOperator)
	}
	rightExpr, err := testEmitExpression(expr.Right, depth+1)
	if err != nil {
		return nil, err
	}
	return &goast.UnaryExpr{Op: operator, X: rightExpr}, nil
}

func testEmitBinary(expr *ast_domain.BinaryExpression, depth int) (goast.Expr, error) {
	operator, ok := testBinaryOperators[expr.Operator]
	if !ok {
		return nil, fmt.Errorf("unsupported binary operator %q: %w", expr.Operator, errTestUnsupportedOperator)
	}
	leftExpr, err := testEmitExpression(expr.Left, depth+1)
	if err != nil {
		return nil, err
	}
	rightExpr, err := testEmitExpression(expr.Right, depth+1)
	if err != nil {
		return nil, err
	}
	return &goast.BinaryExpr{X: leftExpr, Op: operator, Y: rightExpr}, nil
}
