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

package annotator_dto

import (
	"cmp"
	"slices"
)

// PureExprKind identifies the syntactic form of a PureValueExpr node.
type PureExprKind uint8

const (
	// PureExprStringLit represents a constant string literal.
	PureExprStringLit PureExprKind = iota + 1

	// PureExprIntLit represents a constant signed integer literal.
	PureExprIntLit

	// PureExprBoolLit represents a constant boolean literal.
	PureExprBoolLit

	// PureExprPropField represents a direct read of props.<PropField>.
	PureExprPropField

	// PureExprUnary represents a pure unary operation (! or -).
	PureExprUnary

	// PureExprBinary represents a pure binary operation (==, !=, <, <=, >, >=, &&, ||, +).
	PureExprBinary

	// PureExprIf represents a conditional expression (Cond ? Then : Else).
	PureExprIf
)

// PureValueExpr holds a pure, serialisable value expression node extracted syntactically
// from a side-effect-free component's Render function.
type PureValueExpr struct {
	// Left holds the left operand for PureExprBinary or the single operand for
	// PureExprUnary.
	Left *PureValueExpr `json:"left,omitempty"`

	// Right holds the right operand for PureExprBinary.
	Right *PureValueExpr `json:"right,omitempty"`

	// Cond holds the boolean condition for PureExprIf.
	Cond *PureValueExpr `json:"cond,omitempty"`

	// Then holds the true-branch expression for PureExprIf.
	Then *PureValueExpr `json:"then,omitempty"`

	// Else holds the false-branch expression for PureExprIf.
	Else *PureValueExpr `json:"else,omitempty"`

	// StringVal holds the string literal value for PureExprStringLit.
	StringVal string `json:"stringVal,omitempty"`

	// Op holds the operator token for PureExprUnary or PureExprBinary.
	Op string `json:"op,omitempty"`

	// PropField holds the field name read from props for PureExprPropField.
	PropField string `json:"propField,omitempty"`

	// IntVal holds the signed integer literal value for PureExprIntLit.
	IntVal int64 `json:"intVal,omitempty"`

	// Kind identifies which expression variant this node represents.
	Kind PureExprKind `json:"kind"`

	// BoolVal holds the boolean literal value for PureExprBoolLit.
	BoolVal bool `json:"boolVal,omitempty"`
}

// PureRenderField associates one Response struct field name with its pure expression.
type PureRenderField struct {
	// Expr holds the pure expression that computes this Response field.
	Expr *PureValueExpr `json:"expr"`

	// Name is the Response struct field name.
	Name string `json:"name"`
}

// PureRenderSummary holds a bounded syntactic pure-value expression summary of a
// side-effect-free component's Render Response fields.
type PureRenderSummary struct {
	// Fields lists the extracted Response fields sorted by Name.
	Fields []PureRenderField `json:"fields,omitempty"`
}

// Field looks up the pure value expression for a Response struct field by name.
//
// Takes fieldName (string) which is the Response struct field name.
//
// Returns *PureValueExpr which is the field's expression when found.
// Returns bool which is true when the summary contains fieldName.
func (s *PureRenderSummary) Field(fieldName string) (*PureValueExpr, bool) {
	if s == nil || fieldName == "" || len(s.Fields) == 0 {
		return nil, false
	}
	index, found := slices.BinarySearchFunc(s.Fields, fieldName, func(field PureRenderField, target string) int {
		return cmp.Compare(field.Name, target)
	})
	if !found {
		return nil, false
	}
	return s.Fields[index].Expr, true
}
