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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

func TestExtractStaticArg(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		expression ast_domain.Expression
		wantVal    any
		name       string
		wantType   string
		wantOK     bool
	}{
		{
			name:       "$event identifier",
			expression: &ast_domain.Identifier{Name: "$event"},
			wantType:   "e",
			wantVal:    nil,
			wantOK:     true,
		},
		{
			name:       "$form identifier",
			expression: &ast_domain.Identifier{Name: "$form"},
			wantType:   "f",
			wantVal:    nil,
			wantOK:     true,
		},
		{
			name:       "non-special identifier returns false",
			expression: &ast_domain.Identifier{Name: "userId"},
			wantOK:     false,
		},
		{
			name:       "StringLiteral",
			expression: &ast_domain.StringLiteral{Value: "hello"},
			wantType:   StaticArgumentType,
			wantVal:    "hello",
			wantOK:     true,
		},
		{
			name:       "IntegerLiteral",
			expression: &ast_domain.IntegerLiteral{Value: int64(42)},
			wantType:   StaticArgumentType,
			wantVal:    int64(42),
			wantOK:     true,
		},
		{
			name:       "FloatLiteral",
			expression: &ast_domain.FloatLiteral{Value: 3.14},
			wantType:   StaticArgumentType,
			wantVal:    3.14,
			wantOK:     true,
		},
		{
			name:       "BooleanLiteral",
			expression: &ast_domain.BooleanLiteral{Value: true},
			wantType:   StaticArgumentType,
			wantVal:    true,
			wantOK:     true,
		},
		{
			name: "unsupported expression returns false",
			expression: &ast_domain.BinaryExpression{
				Operator: ast_domain.OpPlus,
				Left:     &ast_domain.IntegerLiteral{Value: 1},
				Right:    &ast_domain.IntegerLiteral{Value: 2},
			},
			wantOK: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			argument, ok := extractStaticArg(tc.expression)

			assert.Equal(t, tc.wantOK, ok)

			if !tc.wantOK {
				return
			}

			assert.Equal(t, tc.wantType, argument.Type)
			assert.Equal(t, tc.wantVal, argument.Value)
		})
	}
}

func TestExtractStaticArgs(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		exprs    []ast_domain.Expression
		wantArgs []pagecontract_dto.ActionArgument
		wantOK   bool
	}{
		{
			name:     "empty arguments",
			exprs:    []ast_domain.Expression{},
			wantArgs: []pagecontract_dto.ActionArgument{},
			wantOK:   true,
		},
		{
			name: "all static arguments",
			exprs: []ast_domain.Expression{
				&ast_domain.StringLiteral{Value: "hello"},
				&ast_domain.IntegerLiteral{Value: int64(42)},
				&ast_domain.BooleanLiteral{},
			},
			wantArgs: []pagecontract_dto.ActionArgument{
				{Type: StaticArgumentType, Value: "hello"},
				{Type: StaticArgumentType, Value: int64(42)},
				{Type: StaticArgumentType, Value: false},
			},
			wantOK: true,
		},
		{
			name: "one non-static makes all fail",
			exprs: []ast_domain.Expression{
				&ast_domain.StringLiteral{Value: "hello"},
				&ast_domain.Identifier{Name: "dynamicVar"},
			},
			wantArgs: nil,
			wantOK:   false,
		},
		{
			name: "mixed types including $event",
			exprs: []ast_domain.Expression{
				&ast_domain.Identifier{Name: "$event"},
				&ast_domain.FloatLiteral{Value: 1.5},
			},
			wantArgs: []pagecontract_dto.ActionArgument{
				{Type: "e"},
				{Type: StaticArgumentType, Value: 1.5},
			},
			wantOK: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			arguments, ok := extractStaticArgs(tc.exprs)

			assert.Equal(t, tc.wantOK, ok)

			if !tc.wantOK {
				assert.Nil(t, arguments)
				return
			}

			require.Len(t, arguments, len(tc.wantArgs))
			for i, wantArg := range tc.wantArgs {
				assert.Equal(t, wantArg.Type, arguments[i].Type, "argument[%d] type mismatch", i)
				assert.Equal(t, wantArg.Value, arguments[i].Value, "argument[%d] value mismatch", i)
			}
		})
	}
}

func TestEncodeStaticEventPayload(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		directive *ast_domain.Directive
		name      string
		wantEmpty bool
	}{
		{
			name: "valid Identifier expression",
			directive: &ast_domain.Directive{
				Expression: &ast_domain.Identifier{Name: "handleClick"},
			},
			wantEmpty: false,
		},
		{
			name: "valid CallExpr with static arguments",
			directive: &ast_domain.Directive{
				Expression: &ast_domain.CallExpression{
					Callee: &ast_domain.Identifier{Name: "submitForm"},
					Args: []ast_domain.Expression{
						&ast_domain.StringLiteral{Value: "formId"},
					},
				},
			},
			wantEmpty: false,
		},
		{
			name: "valid CallExpr with string and integer arguments",
			directive: &ast_domain.Directive{
				Expression: &ast_domain.CallExpression{
					Callee: &ast_domain.Identifier{Name: "submitForm"},
					Args: []ast_domain.Expression{
						&ast_domain.StringLiteral{Value: "data"},
						&ast_domain.IntegerLiteral{Value: 10},
					},
				},
			},
			wantEmpty: false,
		},
		{
			name: "string literal expression returns empty",
			directive: &ast_domain.Directive{
				Expression: &ast_domain.StringLiteral{Value: "not a function"},
			},
			wantEmpty: true,
		},
		{
			name: "non-normalisable expression returns empty",
			directive: &ast_domain.Directive{
				Expression: &ast_domain.BinaryExpression{
					Operator: ast_domain.OpPlus,
					Left:     &ast_domain.IntegerLiteral{Value: 1},
					Right:    &ast_domain.IntegerLiteral{Value: 2},
				},
			},
			wantEmpty: true,
		},
		{
			name: "non-Identifier callee returns empty",
			directive: &ast_domain.Directive{
				Expression: &ast_domain.CallExpression{
					Callee: &ast_domain.MemberExpression{
						Base:     &ast_domain.Identifier{Name: "obj"},
						Property: &ast_domain.Identifier{Name: "method"},
					},
					Args: []ast_domain.Expression{},
				},
			},
			wantEmpty: true,
		},
		{
			name: "CallExpr with non-static argument returns empty",
			directive: &ast_domain.Directive{
				Expression: &ast_domain.CallExpression{
					Callee: &ast_domain.Identifier{Name: "doAction"},
					Args: []ast_domain.Expression{
						&ast_domain.Identifier{Name: "dynamicVar"},
					},
				},
			},
			wantEmpty: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result := encodeStaticEventPayload(tc.directive)

			if tc.wantEmpty {
				assert.Empty(t, result, "Expected empty payload")
			} else {
				assert.NotEmpty(t, result, "Expected non-empty encoded payload")
			}
		})
	}
}

func TestNormaliseToCallExpr(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		expression ast_domain.Expression
		name       string
		wantArgs   int
		wantNil    bool
	}{
		{
			name: "CallExpr passed through unchanged",
			expression: &ast_domain.CallExpression{
				Callee: &ast_domain.Identifier{Name: "doSomething"},
				Args: []ast_domain.Expression{
					&ast_domain.StringLiteral{Value: "arg1"},
				},
			},
			wantNil:  false,
			wantArgs: 1,
		},
		{
			name:       "Identifier wrapped in CallExpr with implicit $event",
			expression: &ast_domain.Identifier{Name: "handleClick"},
			wantNil:    false,
			wantArgs:   1,
		},
		{
			name: "BinaryExpression returns nil",
			expression: &ast_domain.BinaryExpression{
				Operator: ast_domain.OpPlus,
				Left:     &ast_domain.IntegerLiteral{Value: 1},
				Right:    &ast_domain.IntegerLiteral{Value: 2},
			},
			wantNil: true,
		},
		{
			name:       "StringLiteral returns nil",
			expression: &ast_domain.StringLiteral{Value: "not a call"},
			wantNil:    true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result := NormaliseToCallExpr(tc.expression)

			if tc.wantNil {
				assert.Nil(t, result)
				return
			}

			require.NotNil(t, result)
			assert.Len(t, result.Args, tc.wantArgs)

			if ce, ok := tc.expression.(*ast_domain.CallExpression); ok {
				assert.Same(t, ce, result, "CallExpr should be passed through without wrapping")
			}

			if identifier, ok := tc.expression.(*ast_domain.Identifier); ok {
				assert.Same(t, identifier, result.Callee, "callee should be the original identifier")
				require.Len(t, result.Args, 1)
				eventArg, ok := result.Args[0].(*ast_domain.Identifier)
				require.True(t, ok, "implicit argument should be an Identifier")
				assert.Equal(t, "$event", eventArg.Name)
			}
		})
	}
}
