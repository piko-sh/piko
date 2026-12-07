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
	goast "go/ast"
	"strconv"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/goimportname"
)

const (
	// maxTypeQualifyDepth bounds recursive type qualification to prevent runaway ASTs.
	maxTypeQualifyDepth = 64
)

// typeQualifyContext carries package names and import maps while recursively qualifying
// Go type expressions across partial package boundaries.
type typeQualifyContext struct {
	// partialImports maps local import qualifiers in the partial script to import paths.
	partialImports map[string]string

	// requiredImports records external imports needed by the caller package.
	requiredImports map[string]string

	// partialPkg is the partial component's Go package name.
	partialPkg string

	// invokerPkg is the calling component's Go package name, or empty when unknown.
	invokerPkg string
}

// qualify rewrites typeExpr so exported local type names are qualified with partialPkg
// when partialPkg != invokerPkg.
//
// Takes typeExpr (goast.Expr) which supplies the Go type to qualify.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualify(typeExpr goast.Expr, depth int) (goast.Expr, bool) {
	if typeExpr == nil || depth >= maxTypeQualifyDepth {
		return nil, false
	}
	if qctx.partialPkg == "" || qctx.partialPkg == qctx.invokerPkg {
		return typeExpr, true
	}

	switch typed := typeExpr.(type) {
	case *goast.Ident:
		return qctx.qualifyIdent(typed)
	case *goast.SelectorExpr:
		return qctx.qualifySelector(typed)
	case *goast.StarExpr:
		return qctx.qualifyStar(typed, depth+1)
	case *goast.ArrayType:
		return qctx.qualifyArray(typed, depth+1)
	case *goast.MapType:
		return qctx.qualifyMap(typed, depth+1)
	default:
		return qctx.qualifyComposite(typeExpr, depth+1)
	}
}

// qualifyComposite handles generic, channel, function, struct, interface, paren and
// ellipsis type expressions.
//
// Takes typeExpr (goast.Expr) which supplies the Go type to qualify.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyComposite(typeExpr goast.Expr, depth int) (goast.Expr, bool) {
	switch typed := typeExpr.(type) {
	case *goast.IndexExpr:
		return qctx.qualifyIndex(typed, depth)
	case *goast.IndexListExpr:
		return qctx.qualifyIndexList(typed, depth)
	case *goast.ChanType:
		return qctx.qualifyChan(typed, depth)
	case *goast.FuncType:
		return qctx.qualifyFunc(typed, depth)
	case *goast.StructType:
		return qctx.qualifyStruct(typed, depth)
	case *goast.InterfaceType:
		return qctx.qualifyInterface(typed, depth)
	case *goast.ParenExpr:
		return qctx.qualifyParen(typed, depth)
	case *goast.Ellipsis:
		return qctx.qualifyEllipsis(typed, depth)
	default:
		return nil, false
	}
}

// qualifyIdent preserves predeclared types and qualifies exported package types.
//
// Takes id (*goast.Ident) which names the type.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyIdent(id *goast.Ident) (goast.Expr, bool) {
	if isPredeclaredGoType(id.Name) {
		return ident(id.Name), true
	}
	if goast.IsExported(id.Name) {
		return &goast.SelectorExpr{X: ident(qctx.partialPkg), Sel: ident(id.Name)}, true
	}
	return nil, false
}

// qualifySelector validates an imported pkg.Type selector and records its import path
// when known.
//
// Takes sel (*goast.SelectorExpr) which selects an imported type.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifySelector(sel *goast.SelectorExpr) (goast.Expr, bool) {
	qualifier, ok := sel.X.(*goast.Ident)
	if !ok || sel.Sel == nil || !goast.IsExported(sel.Sel.Name) {
		return nil, false
	}
	qctx.recordSelectorImport(qualifier.Name)
	return &goast.SelectorExpr{X: ident(qualifier.Name), Sel: ident(sel.Sel.Name)}, true
}

// recordSelectorImport adds the import path for qualifierName to requiredImports.
//
// Takes qualifierName (string) which names the imported package.
func (qctx *typeQualifyContext) recordSelectorImport(qualifierName string) {
	if qctx.requiredImports == nil {
		return
	}
	if importPath, found := qctx.partialImports[qualifierName]; found {
		qctx.requiredImports[importPath] = qualifierName
		return
	}
	switch qualifierName {
	case facadePackageQualifier:
		qctx.requiredImports[annotator_dto.CodegenFacadePackagePath] = facadePackageQualifier
	case runtimePackageQualifier:
		qctx.requiredImports[annotator_dto.CodegenRuntimePackagePath] = runtimePackageQualifier
	}
}

// qualifyStar qualifies a pointer type expression.
//
// Takes star (*goast.StarExpr) which contains the pointed-to type.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyStar(star *goast.StarExpr, depth int) (goast.Expr, bool) {
	inner, ok := qctx.qualify(star.X, depth)
	if !ok {
		return nil, false
	}
	return &goast.StarExpr{X: inner}, true
}

// qualifyArray qualifies a slice or fixed-length array type expression.
//
// Takes arr (*goast.ArrayType) which contains the element type and optional length.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyArray(arr *goast.ArrayType, depth int) (goast.Expr, bool) {
	elt, ok := qctx.qualify(arr.Elt, depth)
	if !ok {
		return nil, false
	}
	lenExpr, lenOK := qctx.qualifyArrayLen(arr.Len, depth)
	if !lenOK {
		return nil, false
	}
	return &goast.ArrayType{Len: lenExpr, Elt: elt}, true
}

// qualifyArrayLen preserves constant array lengths and qualifies named constants.
//
// Takes lenExpr (goast.Expr) which specifies the array length.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which gives the array length or is nil for a slice.
// Returns bool which reports whether the caller can use the length expression.
func (qctx *typeQualifyContext) qualifyArrayLen(lenExpr goast.Expr, depth int) (goast.Expr, bool) {
	if lenExpr == nil {
		return nil, true
	}
	switch lenExpr.(type) {
	case *goast.BasicLit, *goast.Ellipsis:
		return lenExpr, true
	default:
		return qctx.qualify(lenExpr, depth)
	}
}

// qualifyMap qualifies a map type expression.
//
// Takes mapType (*goast.MapType) which contains the key and element types.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyMap(mapType *goast.MapType, depth int) (goast.Expr, bool) {
	keyType, keyOK := qctx.qualify(mapType.Key, depth)
	valType, valOK := qctx.qualify(mapType.Value, depth)
	if !keyOK || !valOK {
		return nil, false
	}
	return &goast.MapType{Key: keyType, Value: valType}, true
}

// qualifyIndex qualifies a single-argument generic type instantiation.
//
// Takes indexExpr (*goast.IndexExpr) which contains the generic type and its argument.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyIndex(indexExpr *goast.IndexExpr, depth int) (goast.Expr, bool) {
	base, baseOK := qctx.qualify(indexExpr.X, depth)
	arg, argOK := qctx.qualify(indexExpr.Index, depth)
	if !baseOK || !argOK {
		return nil, false
	}
	return &goast.IndexExpr{X: base, Index: arg}, true
}

// qualifyIndexList qualifies a multi-argument generic type instantiation.
//
// Takes indexList (*goast.IndexListExpr) which contains the generic type and its
// arguments.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyIndexList(indexList *goast.IndexListExpr, depth int) (goast.Expr, bool) {
	base, baseOK := qctx.qualify(indexList.X, depth)
	if !baseOK {
		return nil, false
	}
	indices := make([]goast.Expr, len(indexList.Indices))
	for index, argExpr := range indexList.Indices {
		qualifiedArg, argOK := qctx.qualify(argExpr, depth)
		if !argOK {
			return nil, false
		}
		indices[index] = qualifiedArg
	}
	return &goast.IndexListExpr{X: base, Indices: indices}, true
}

// qualifyChan qualifies a channel type expression.
//
// Takes chanType (*goast.ChanType) which specifies the channel direction and element
// type.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyChan(chanType *goast.ChanType, depth int) (goast.Expr, bool) {
	valType, ok := qctx.qualify(chanType.Value, depth)
	if !ok {
		return nil, false
	}
	return &goast.ChanType{Dir: chanType.Dir, Value: valType}, true
}

// qualifyFunc qualifies a function signature type expression.
//
// Takes fnType (*goast.FuncType) which contains the parameter and result types.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyFunc(fnType *goast.FuncType, depth int) (goast.Expr, bool) {
	params, paramsOK := qctx.qualifyFieldList(fnType.Params, depth)
	results, resultsOK := qctx.qualifyFieldList(fnType.Results, depth)
	if !paramsOK || !resultsOK {
		return nil, false
	}
	return &goast.FuncType{Params: params, Results: results}, true
}

// qualifyStruct qualifies an inline struct type expression.
//
// Takes structType (*goast.StructType) which contains the struct fields.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyStruct(structType *goast.StructType, depth int) (goast.Expr, bool) {
	fields, ok := qctx.qualifyFieldList(structType.Fields, depth)
	if !ok {
		return nil, false
	}
	return &goast.StructType{Fields: fields, Incomplete: structType.Incomplete}, true
}

// qualifyInterface qualifies an inline interface type expression.
//
// Takes ifaceType (*goast.InterfaceType) which contains the interface methods.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyInterface(ifaceType *goast.InterfaceType, depth int) (goast.Expr, bool) {
	methods, ok := qctx.qualifyFieldList(ifaceType.Methods, depth)
	if !ok {
		return nil, false
	}
	return &goast.InterfaceType{Methods: methods, Incomplete: ifaceType.Incomplete}, true
}

// qualifyParen qualifies a parenthesised type expression.
//
// Takes paren (*goast.ParenExpr) which encloses the type expression.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyParen(paren *goast.ParenExpr, depth int) (goast.Expr, bool) {
	inner, ok := qctx.qualify(paren.X, depth)
	if !ok {
		return nil, false
	}
	return &goast.ParenExpr{X: inner}, true
}

// qualifyEllipsis qualifies a variadic parameter ellipsis type expression.
//
// Takes ellipsis (*goast.Ellipsis) which contains the optional element type.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyEllipsis(ellipsis *goast.Ellipsis, depth int) (goast.Expr, bool) {
	if ellipsis.Elt == nil {
		return &goast.Ellipsis{}, true
	}
	elt, ok := qctx.qualify(ellipsis.Elt, depth)
	if !ok {
		return nil, false
	}
	return &goast.Ellipsis{Elt: elt}, true
}

// qualifyFieldList recursively qualifies every field type in list.
//
// Takes list (*goast.FieldList) which contains the fields to qualify.
// Takes depth (int) which counts enclosing type expressions.
//
// Returns *goast.FieldList which holds the qualified fields.
// Returns bool which reports whether the type can be named by the caller.
func (qctx *typeQualifyContext) qualifyFieldList(list *goast.FieldList, depth int) (*goast.FieldList, bool) {
	if list == nil {
		return nil, true
	}
	fields := make([]*goast.Field, len(list.List))
	for index, field := range list.List {
		qualifiedType, ok := qctx.qualify(field.Type, depth)
		if !ok {
			return nil, false
		}
		fields[index] = &goast.Field{
			Names: field.Names,
			Type:  qualifiedType,
			Tag:   field.Tag,
		}
	}
	return &goast.FieldList{List: fields}, true
}

// qualifyTypeForCaller recursively qualifies exported type identifiers in a partial's
// props type expression when the partial lives in a different package from its invoker.
//
// Takes typeExpr (goast.Expr) which supplies the Go type to qualify.
// Takes partialPkg (string) which names the package declaring the partial.
// Takes invokerPkg (string) which names the package invoking the partial.
//
// Returns goast.Expr which holds the qualified type or the original on failure.
func qualifyTypeForCaller(typeExpr goast.Expr, partialPkg, invokerPkg string) goast.Expr {
	return qualifyTypeForCallerWithImports(typeExpr, partialPkg, invokerPkg, nil, nil)
}

// qualifyTypeForCallerWithImports qualifies typeExpr for invokerPkg and records any
// external package imports referenced inside composite types.
//
// Takes typeExpr (goast.Expr) which supplies the Go type to qualify.
// Takes partialPkg (string) which names the package declaring the partial.
// Takes invokerPkg (string) which names the package invoking the partial.
// Takes partialImports (map[string]string) which maps the partial's import names to
// paths.
// Takes requiredImports (map[string]string) which collects imports needed by the caller.
//
// Returns goast.Expr which holds the qualified type or the original on failure.
func qualifyTypeForCallerWithImports(
	typeExpr goast.Expr,
	partialPkg, invokerPkg string,
	partialImports, requiredImports map[string]string,
) goast.Expr {
	if typeExpr == nil || partialPkg == "" || partialPkg == invokerPkg {
		return typeExpr
	}
	qualifyCtx := typeQualifyContext{
		partialImports:  partialImports,
		requiredImports: requiredImports,
		partialPkg:      partialPkg,
		invokerPkg:      invokerPkg,
	}
	if qualified, ok := qualifyCtx.qualify(typeExpr, 0); ok && qualified != nil {
		return qualified
	}
	return typeExpr
}

// qualifyExportedPartialType recursively qualifies a partial's return type for use from
// another package, or returns false when unexported or unnameable.
//
// Takes typeExpr (goast.Expr) which supplies the Go type to qualify.
// Takes partialPkg (string) which names the package declaring the partial.
//
// Returns goast.Expr which holds the qualified type expression.
// Returns bool which reports whether the type can be named by the caller.
func qualifyExportedPartialType(typeExpr goast.Expr, partialPkg string) (goast.Expr, bool) {
	qualifyCtx := typeQualifyContext{
		partialImports:  nil,
		requiredImports: nil,
		partialPkg:      partialPkg,
		invokerPkg:      "",
	}
	return qualifyCtx.qualify(typeExpr, 0)
}

// collectComponentScriptImports maps local import qualifiers declared in a component's
// script AST to their unquoted Go import paths.
//
// Takes component (*annotator_dto.VirtualComponent) which supplies the script imports.
//
// Returns map[string]string which maps script import names to paths.
func collectComponentScriptImports(component *annotator_dto.VirtualComponent) map[string]string {
	if component == nil {
		return nil
	}
	var file *goast.File
	switch {
	case component.RewrittenScriptAST != nil:
		file = component.RewrittenScriptAST
	case component.Source != nil && component.Source.Script != nil:
		file = component.Source.Script.AST
	}
	if file == nil {
		return nil
	}
	result := make(map[string]string, len(file.Imports))
	for _, spec := range file.Imports {
		if spec == nil || spec.Path == nil {
			continue
		}
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		qualifier := goimportname.Assumed(importPath)
		if spec.Name != nil && spec.Name.Name != "" && spec.Name.Name != identBlank && spec.Name.Name != "." {
			qualifier = spec.Name.Name
		}
		if qualifier != "" {
			result[qualifier] = importPath
		}
	}
	return result
}

// baseIdentName strips any inline comment marker (such as "/*_UNRESOLVED_*/") appended to
// an identifier by the expression emitter.
//
// Takes name (string) which supplies the Go identifier to inspect.
//
// Returns string which holds the base identifier.
func baseIdentName(name string) string {
	base, _, _ := strings.Cut(name, "/*")
	return strings.TrimSpace(base)
}

// isPredeclaredGoType reports whether name is a Go predeclared type identifier that never
// requires package qualification.
//
// Takes name (string) which supplies the Go identifier to inspect.
//
// Returns bool which reports whether the name denotes a predeclared Go type.
func isPredeclaredGoType(name string) bool {
	switch name {
	case "any", "bool", "byte", "comparable",
		"complex64", "complex128", "error",
		"float32", "float64",
		"int", "int8", "int16", "int32", "int64",
		"rune", "string",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr":
		return true
	default:
		return false
	}
}
