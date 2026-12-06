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

package annotator_domain

import (
	goast "go/ast"
	"go/token"
	"strconv"
	"strings"
)

// typeExpressionKeyWriter records the kind, name, operator and position of each node in a
// Go type expression.
type typeExpressionKeyWriter struct {
	// builder receives the key.
	builder strings.Builder

	// exact reports whether the key represents every node without omitting comments or
	// object links.
	exact bool
}

// typeExpressionKey returns the structural key of a Go type expression.
//
// Takes expression (goast.Expr) which is the expression, possibly nil.
//
// Returns string which is the key.
// Returns bool which is false when the expression cannot be keyed exactly and so must
// keep its own identity.
func typeExpressionKey(expression goast.Expr) (string, bool) {
	writer := &typeExpressionKeyWriter{builder: strings.Builder{}, exact: true}
	writer.expression(expression)
	if !writer.exact {
		return "", false
	}
	return writer.builder.String(), true
}

// tag writes a node marker.
//
// Takes marker (string) which names the node kind.
func (w *typeExpressionKeyWriter) tag(marker string) {
	w.builder.WriteString(marker)
	w.builder.WriteByte('(')
}

// end closes a node marker.
func (w *typeExpressionKeyWriter) end() {
	w.builder.WriteByte(')')
}

// position writes a source position.
//
// Takes position (token.Pos) which is written.
func (w *typeExpressionKeyWriter) position(position token.Pos) {
	w.builder.WriteByte('@')
	w.builder.WriteString(strconv.Itoa(int(position)))
}

// text writes a length-prefixed string.
//
// Takes value (string) which is written.
func (w *typeExpressionKeyWriter) text(value string) {
	w.builder.WriteString(strconv.Itoa(len(value)))
	w.builder.WriteByte(':')
	w.builder.WriteString(value)
}

// expression writes one expression and everything below it.
//
// Takes expression (goast.Expr) which may be nil.
func (w *typeExpressionKeyWriter) expression(expression goast.Expr) {
	if !w.exact {
		return
	}
	if expression == nil {
		w.builder.WriteByte('_')
		return
	}
	switch typed := expression.(type) {
	case *goast.Ident:
		w.ident(typed)
	case *goast.SelectorExpr:
		w.tag("sel")
		w.expression(typed.X)
		w.ident(typed.Sel)
		w.end()
	case *goast.StarExpr:
		w.tag("star")
		w.position(typed.Star)
		w.expression(typed.X)
		w.end()
	case *goast.ArrayType:
		w.tag("array")
		w.position(typed.Lbrack)
		w.expression(typed.Len)
		w.expression(typed.Elt)
		w.end()
	case *goast.MapType:
		w.tag("map")
		w.position(typed.Map)
		w.expression(typed.Key)
		w.expression(typed.Value)
		w.end()
	default:
		w.compoundExpression(expression)
	}
}

// compoundExpression writes the less common expression kinds.
//
// Takes expression (goast.Expr) which is a non-nil expression.
func (w *typeExpressionKeyWriter) compoundExpression(expression goast.Expr) {
	switch typed := expression.(type) {
	case *goast.ChanType:
		w.tag("chan")
		w.position(typed.Begin)
		w.position(typed.Arrow)
		w.builder.WriteString(strconv.Itoa(int(typed.Dir)))
		w.expression(typed.Value)
		w.end()
	case *goast.FuncType:
		w.tag("func")
		w.position(typed.Func)
		w.fieldList(typed.TypeParams)
		w.fieldList(typed.Params)
		w.fieldList(typed.Results)
		w.end()
	case *goast.InterfaceType:
		w.tag("interface")
		w.position(typed.Interface)
		w.fieldList(typed.Methods)
		w.builder.WriteString(strconv.FormatBool(typed.Incomplete))
		w.end()
	case *goast.StructType:
		w.tag("struct")
		w.position(typed.Struct)
		w.fieldList(typed.Fields)
		w.builder.WriteString(strconv.FormatBool(typed.Incomplete))
		w.end()
	default:
		w.operatorExpression(expression)
	}
}

// operatorExpression writes index, ellipsis, parenthesised, literal and operator
// expressions, and marks anything else as not exactly describable.
//
// Takes expression (goast.Expr) which is a non-nil expression.
func (w *typeExpressionKeyWriter) operatorExpression(expression goast.Expr) {
	switch typed := expression.(type) {
	case *goast.IndexExpr:
		w.tag("index")
		w.expression(typed.X)
		w.position(typed.Lbrack)
		w.expression(typed.Index)
		w.position(typed.Rbrack)
		w.end()
	case *goast.IndexListExpr:
		w.tag("indices")
		w.expression(typed.X)
		w.position(typed.Lbrack)
		for _, index := range typed.Indices {
			w.expression(index)
		}
		w.position(typed.Rbrack)
		w.end()
	case *goast.Ellipsis:
		w.tag("ellipsis")
		w.position(typed.Ellipsis)
		w.expression(typed.Elt)
		w.end()
	case *goast.ParenExpr:
		w.tag("paren")
		w.position(typed.Lparen)
		w.expression(typed.X)
		w.position(typed.Rparen)
		w.end()
	case *goast.BasicLit:
		w.basicLiteral(typed)
	case *goast.UnaryExpr:
		w.tag("unary")
		w.position(typed.OpPos)
		w.builder.WriteString(typed.Op.String())
		w.expression(typed.X)
		w.end()
	case *goast.BinaryExpr:
		w.tag("binary")
		w.expression(typed.X)
		w.position(typed.OpPos)
		w.builder.WriteString(typed.Op.String())
		w.expression(typed.Y)
		w.end()
	default:
		w.exact = false
	}
}

// ident writes an identifier. One linked to an object cannot be keyed exactly.
//
// Takes ident (*goast.Ident) which may be nil.
func (w *typeExpressionKeyWriter) ident(ident *goast.Ident) {
	if ident == nil {
		w.builder.WriteByte('_')
		return
	}
	if ident.Obj != nil {
		w.exact = false
		return
	}
	w.tag("ident")
	w.position(ident.NamePos)
	w.text(ident.Name)
	w.end()
}

// basicLiteral writes a literal.
//
// Takes literal (*goast.BasicLit) which may be nil.
func (w *typeExpressionKeyWriter) basicLiteral(literal *goast.BasicLit) {
	if literal == nil {
		w.builder.WriteByte('_')
		return
	}
	w.tag("literal")
	w.position(literal.ValuePos)
	w.builder.WriteString(literal.Kind.String())
	w.text(literal.Value)
	w.end()
}

// fieldList writes a field list. A field carrying a comment cannot be keyed exactly.
//
// Takes fields (*goast.FieldList) which may be nil.
func (w *typeExpressionKeyWriter) fieldList(fields *goast.FieldList) {
	if fields == nil {
		w.builder.WriteByte('_')
		return
	}
	w.tag("fields")
	w.position(fields.Opening)
	for _, field := range fields.List {
		if field == nil || field.Doc != nil || field.Comment != nil {
			w.exact = false
			return
		}
		w.tag("field")
		for _, name := range field.Names {
			w.ident(name)
		}
		w.expression(field.Type)
		w.basicLiteral(field.Tag)
		w.end()
	}
	w.position(fields.Closing)
	w.end()
}
