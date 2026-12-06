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

package inspector_domain

import (
	goast "go/ast"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/typefacts"
	"piko.sh/piko/internal/typefacts/typesubst"
)

// ParseTypeExpression parses a rendered type string and returns a structural copy. The
// caller owns the returned expression and may rewrite it.
//
// Takes typeString (string) which is a rendered Go type, such as map[string][]*dto.User.
//
// Returns goast.Expr which is the parsed type expression.
func ParseTypeExpression(typeString string) goast.Expr {
	return goastutil.TypeStringToAST(typeString)
}

// FieldTypeExpression returns a field's declared type as an expression.
//
// Takes field (*inspector_dto.Field) which is the field.
//
// Returns goast.Expr which is the parsed type, or nil when field is nil.
func FieldTypeExpression(field *inspector_dto.Field) goast.Expr {
	if field == nil {
		return nil
	}
	return ParseTypeExpression(field.TypeString)
}

// FirstResultExpression returns a signature's first result type as an expression.
//
// Takes signature (*inspector_dto.FunctionSignature) which is the signature.
//
// Returns goast.Expr which is the parsed type, or nil when there is no result.
func FirstResultExpression(signature *inspector_dto.FunctionSignature) goast.Expr {
	if signature == nil || len(signature.Results) == 0 {
		return nil
	}
	return ParseTypeExpression(signature.Results[0])
}

// VariableTypeExpression returns a package variable's type as an expression.
//
// Takes variable (*inspector_dto.Variable) which is the variable.
//
// Returns goast.Expr which is the parsed type, or nil when variable is nil.
func VariableTypeExpression(variable *inspector_dto.Variable) goast.Expr {
	if variable == nil {
		return nil
	}
	return ParseTypeExpression(variable.TypeString)
}

// AliasTargetExpression returns the type a named type declares, its alias target or
// underlying definition, as an expression.
//
// Takes namedType (*inspector_dto.Type) which is the named type.
//
// Returns goast.Expr which is the parsed type.
func AliasTargetExpression(namedType *inspector_dto.Type) goast.Expr {
	return ParseTypeExpression(namedType.TypeString)
}

// qualifyTypeExpression prefixes every unqualified, non-built-in type name in a type
// expression with a package name, as rendering it with that package alias would, and
// returns a new tree without rendering or parsing.
//
// Takes expression (goast.Expr) which is the type expression. It is not modified.
// Takes packageName (string) which is the qualifier.
//
// Returns goast.Expr which is the qualified expression.
func qualifyTypeExpression(expression goast.Expr, packageName string) goast.Expr {
	if expression == nil || packageName == "" {
		return expression
	}
	switch node := expression.(type) {
	case *goast.Ident:
		if typefacts.IsPredeclared(node.Name) {
			return node
		}
		return &goast.SelectorExpr{X: goast.NewIdent(packageName), Sel: goast.NewIdent(node.Name)}
	case *goast.StarExpr:
		return &goast.StarExpr{Star: node.Star, X: qualifyTypeExpression(node.X, packageName)}
	case *goast.ArrayType:
		return &goast.ArrayType{Lbrack: node.Lbrack, Len: node.Len, Elt: qualifyTypeExpression(node.Elt, packageName)}
	case *goast.Ellipsis:
		return &goast.Ellipsis{Ellipsis: node.Ellipsis, Elt: qualifyTypeExpression(node.Elt, packageName)}
	case *goast.MapType:
		return &goast.MapType{Map: node.Map, Key: qualifyTypeExpression(node.Key, packageName), Value: qualifyTypeExpression(node.Value, packageName)}
	case *goast.ChanType:
		return &goast.ChanType{Begin: node.Begin, Arrow: node.Arrow, Dir: node.Dir, Value: qualifyTypeExpression(node.Value, packageName)}
	case *goast.ParenExpr:
		return &goast.ParenExpr{Lparen: node.Lparen, X: qualifyTypeExpression(node.X, packageName), Rparen: node.Rparen}
	default:
		return qualifyCompositeTypeExpression(expression, packageName)
	}
}

// qualifyCompositeTypeExpression qualifies the type expressions that hold field lists or
// type arguments.
//
// Takes expression (goast.Expr) which is the type expression.
// Takes packageName (string) which is the qualifier.
//
// Returns goast.Expr which is the qualified expression, or expression itself for kinds
// that hold no type names to qualify.
func qualifyCompositeTypeExpression(expression goast.Expr, packageName string) goast.Expr {
	switch node := expression.(type) {
	case *goast.FuncType:
		return &goast.FuncType{
			Func:       node.Func,
			TypeParams: node.TypeParams,
			Params:     qualifyFieldListTypes(node.Params, packageName),
			Results:    qualifyFieldListTypes(node.Results, packageName),
		}
	case *goast.InterfaceType:
		return &goast.InterfaceType{Interface: node.Interface, Methods: qualifyFieldListTypes(node.Methods, packageName), Incomplete: node.Incomplete}
	case *goast.StructType:
		return &goast.StructType{Struct: node.Struct, Fields: qualifyFieldListTypes(node.Fields, packageName), Incomplete: node.Incomplete}
	case *goast.IndexExpr:
		return &goast.IndexExpr{X: qualifyTypeExpression(node.X, packageName), Lbrack: node.Lbrack, Index: qualifyTypeExpression(node.Index, packageName), Rbrack: node.Rbrack}
	case *goast.IndexListExpr:
		indices := make([]goast.Expr, len(node.Indices))
		for position, index := range node.Indices {
			indices[position] = qualifyTypeExpression(index, packageName)
		}
		return &goast.IndexListExpr{X: qualifyTypeExpression(node.X, packageName), Lbrack: node.Lbrack, Indices: indices, Rbrack: node.Rbrack}
	default:
		return expression
	}
}

// qualifyFieldListTypes copies a field list with each field's type qualified.
//
// Takes fields (*goast.FieldList) which is the list, or nil.
// Takes packageName (string) which is the qualifier.
//
// Returns *goast.FieldList which is the copy, or nil.
func qualifyFieldListTypes(fields *goast.FieldList, packageName string) *goast.FieldList {
	if fields == nil {
		return nil
	}
	list := make([]*goast.Field, len(fields.List))
	for position, field := range fields.List {
		list[position] = &goast.Field{Doc: field.Doc, Names: field.Names, Type: qualifyTypeExpression(field.Type, packageName), Tag: field.Tag, Comment: field.Comment}
	}
	return &goast.FieldList{Opening: fields.Opening, List: list, Closing: fields.Closing}
}

// SubstituteTypeStrings substitutes type parameters in each of a list of rendered type
// strings and renders the results.
//
// Takes typeStrings ([]string) which are the declared type strings.
// Takes substitutions (map[string]goast.Expr) which maps type parameters to arguments.
//
// Returns []string which holds the substituted type strings, one per input.
func SubstituteTypeStrings(typeStrings []string, substitutions map[string]goast.Expr) []string {
	substituted := make([]string, len(typeStrings))
	for position, typeString := range typeStrings {
		substituted[position] = goastutil.ASTToTypeString(typesubst.Type(ParseTypeExpression(typeString), substitutions))
	}
	return substituted
}
