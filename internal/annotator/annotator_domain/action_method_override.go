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
	"go/ast"
	"go/token"
	"maps"
	"net/http"
	"strconv"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/safeconv"
)

const (
	// httpMethodOverrideName is the receiver an action declares to change its HTTP method.
	httpMethodOverrideName = "Method"

	// httpMethodTypeName is the piko type a Method() receiver returns, accepted as a
	// conversion around a method string literal.
	httpMethodTypeName = "HTTPMethod"
)

var (
	// httpMethodConstants maps each exported piko method constant to the HTTP method an
	// action may register under. Its values are the only methods an action accepts.
	httpMethodConstants = map[string]string{
		"MethodGet":     http.MethodGet,
		"MethodHead":    http.MethodHead,
		"MethodPost":    http.MethodPost,
		"MethodPut":     http.MethodPut,
		"MethodDelete":  http.MethodDelete,
		"MethodOptions": http.MethodOptions,
		"MethodPatch":   http.MethodPatch,
	}
)

// httpMethodOverrideKey builds the key that links a Method() receiver to its action
// struct across the files of one package.
//
// Takes packagePath (string) which is the import path of the package.
// Takes structName (string) which is the receiver's struct name.
//
// Returns string which is the lookup key.
func httpMethodOverrideKey(packagePath, structName string) string {
	return packagePath + dotSeparator + structName
}

// extractHTTPMethodOverrides finds every Method() receiver in a parsed file and reads the
// HTTP method it returns.
//
// Takes fset (*token.FileSet) which maps AST positions to source locations.
// Takes file (*ast.File) which is the parsed Go source file to search.
// Takes info (filePathInfo) which provides the package path and relative file path.
//
// Returns map[string]annotator_dto.HTTPMethodOverride which maps httpMethodOverrideKey to
// the receiver found, or nil when the file declares none.
func extractHTTPMethodOverrides(fset *token.FileSet, file *ast.File, info filePathInfo) map[string]annotator_dto.HTTPMethodOverride {
	var overrides map[string]annotator_dto.HTTPMethodOverride

	for _, declaration := range file.Decls {
		funcDecl, ok := declaration.(*ast.FuncDecl)
		if !ok || funcDecl.Name.Name != httpMethodOverrideName || funcDecl.Recv == nil || len(funcDecl.Recv.List) != 1 {
			continue
		}

		structName := receiverStructName(funcDecl.Recv.List[0].Type)
		if structName == "" {
			continue
		}

		if overrides == nil {
			overrides = make(map[string]annotator_dto.HTTPMethodOverride)
		}
		overrides[httpMethodOverrideKey(info.packagePath, structName)] = annotator_dto.HTTPMethodOverride{
			Method:   resolveHTTPMethodFuncBody(file, funcDecl),
			FilePath: info.relPath,
			Line:     fset.Position(funcDecl.Pos()).Line,
		}
	}

	return overrides
}

// receiverStructName returns the struct name of a method receiver type.
//
// Takes expression (ast.Expr) which is the receiver type, such as T, *T, T[K] or *T[K,
// V].
//
// Returns string which is the struct name, or empty for any other receiver form.
func receiverStructName(expression ast.Expr) string {
	if star, ok := expression.(*ast.StarExpr); ok {
		expression = star.X
	}
	switch generic := expression.(type) {
	case *ast.IndexExpr:
		expression = generic.X
	case *ast.IndexListExpr:
		expression = generic.X
	}
	if identifier, ok := expression.(*ast.Ident); ok {
		return identifier.Name
	}
	return ""
}

// resolveHTTPMethodFuncBody reads the HTTP method a Method() receiver returns.
//
// The body must be a single return of a piko Method* constant, an HTTP method string
// literal, or a piko.HTTPMethod conversion of such a literal. Anything else needs a
// runtime value the generator cannot know, so it is reported as unresolved.
//
// Takes file (*ast.File) which supplies the imports used to recognise the piko package.
// Takes funcDecl (*ast.FuncDecl) which is the Method() receiver.
//
// Returns string which is the upper-case HTTP method, or empty when unresolved.
func resolveHTTPMethodFuncBody(file *ast.File, funcDecl *ast.FuncDecl) string {
	if funcDecl.Body == nil || len(funcDecl.Body.List) != 1 {
		return ""
	}
	if funcDecl.Type.Params != nil && len(funcDecl.Type.Params.List) > 0 {
		return ""
	}

	returnStmt, ok := funcDecl.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(returnStmt.Results) != 1 {
		return ""
	}

	pikoAliases, dotImported := pikoImportAliases(file)
	return resolveHTTPMethodExpr(returnStmt.Results[0], pikoAliases, dotImported)
}

// resolveHTTPMethodExpr evaluates a constant HTTP method expression.
//
// Takes expression (ast.Expr) which is the returned expression.
// Takes pikoAliases (map[string]struct{}) which holds the names the piko package is
// imported under.
// Takes dotImported (bool) which is true when the piko package is dot-imported.
//
// Returns string which is the upper-case HTTP method, or empty when unresolved.
func resolveHTTPMethodExpr(expression ast.Expr, pikoAliases map[string]struct{}, dotImported bool) string {
	switch typed := expression.(type) {
	case *ast.ParenExpr:
		return resolveHTTPMethodExpr(typed.X, pikoAliases, dotImported)
	case *ast.BasicLit:
		return resolveHTTPMethodLiteral(typed)
	case *ast.SelectorExpr:
		if isPikoQualified(typed, pikoAliases) {
			return httpMethodConstants[typed.Sel.Name]
		}
		return ""
	case *ast.Ident:
		if dotImported {
			return httpMethodConstants[typed.Name]
		}
		return ""
	case *ast.CallExpr:
		if len(typed.Args) != 1 || !isHTTPMethodConversion(typed.Fun, pikoAliases, dotImported) {
			return ""
		}
		return resolveHTTPMethodExpr(typed.Args[0], pikoAliases, dotImported)
	default:
		return ""
	}
}

// resolveHTTPMethodLiteral reads an HTTP method string literal.
//
// Takes literal (*ast.BasicLit) which is the returned literal.
//
// Returns string which is the HTTP method, or empty when the literal is not a string
// naming a method an action may register under.
func resolveHTTPMethodLiteral(literal *ast.BasicLit) string {
	if literal.Kind != token.STRING {
		return ""
	}
	value, err := strconv.Unquote(literal.Value)
	if err != nil {
		return ""
	}
	for method := range maps.Values(httpMethodConstants) {
		if method == value {
			return value
		}
	}
	return ""
}

// isHTTPMethodConversion reports whether a call's function is the piko.HTTPMethod type.
//
// Takes function (ast.Expr) which is the called expression.
// Takes pikoAliases (map[string]struct{}) which holds the names the piko package is
// imported under.
// Takes dotImported (bool) which is true when the piko package is dot-imported.
//
// Returns bool which is true for a piko.HTTPMethod(...) conversion.
func isHTTPMethodConversion(function ast.Expr, pikoAliases map[string]struct{}, dotImported bool) bool {
	switch typed := function.(type) {
	case *ast.SelectorExpr:
		return typed.Sel.Name == httpMethodTypeName && isPikoQualified(typed, pikoAliases)
	case *ast.Ident:
		return dotImported && typed.Name == httpMethodTypeName
	default:
		return false
	}
}

// isPikoQualified reports whether a selector is qualified by the piko package.
//
// Takes selector (*ast.SelectorExpr) which is the qualified identifier.
// Takes pikoAliases (map[string]struct{}) which holds the names the piko package is
// imported under.
//
// Returns bool which is true when the qualifier names the piko package.
func isPikoQualified(selector *ast.SelectorExpr, pikoAliases map[string]struct{}) bool {
	qualifier, ok := selector.X.(*ast.Ident)
	if !ok {
		return false
	}
	_, found := pikoAliases[qualifier.Name]
	return found
}

// pikoImportAliases lists the names a file imports the piko package under.
//
// Takes file (*ast.File) which supplies the import declarations.
//
// Returns map[string]struct{} which holds each alias, "piko" for a plain import.
// Returns bool which is true when the package is dot-imported.
func pikoImportAliases(file *ast.File) (map[string]struct{}, bool) {
	aliases := make(map[string]struct{}, 1)
	dotImported := false

	for _, importSpec := range file.Imports {
		path, err := strconv.Unquote(importSpec.Path.Value)
		if err != nil || path != pikoFacadePath {
			continue
		}
		switch {
		case importSpec.Name == nil:
			aliases["piko"] = struct{}{}
		case importSpec.Name.Name == ".":
			dotImported = true
		case importSpec.Name.Name != "_":
			aliases[importSpec.Name.Name] = struct{}{}
		}
	}

	return aliases, dotImported
}

// applyHTTPMethodOverride sets an action's HTTP method from its Method() receiver.
//
// Takes action (*annotator_dto.ActionDefinition) which receives the HTTP method.
// Takes overrides (map[string]annotator_dto.HTTPMethodOverride) which holds every
// Method() receiver found in the actions directory.
//
// Returns *ast_domain.Diagnostic which reports a Method() receiver whose return value
// cannot be read at build time, or nil.
func applyHTTPMethodOverride(
	action *annotator_dto.ActionDefinition,
	overrides map[string]annotator_dto.HTTPMethodOverride,
) *ast_domain.Diagnostic {
	override, found := overrides[httpMethodOverrideKey(action.PackagePath, action.StructName)]
	if !found {
		return nil
	}

	if override.Method == "" {
		return newUnreadableHTTPMethodDiagnostic(action, override, "Method() on action struct '"+action.StructName+"'")
	}

	action.HTTPMethod = override.Method
	return nil
}

// applyPromotedHTTPMethodOverride sets an action's HTTP method from a Method() receiver
// the action struct gains from an embedded type.
//
// Discovery reads only the receivers declared on the action struct itself, so the type
// data's method set is what shows a promoted Method(). Its value is read from the
// receivers found in the actions directory. A promoted Method() declared anywhere else
// cannot be read, so it is reported and the action keeps its current method.
//
// Takes action (*annotator_dto.ActionDefinition) which receives the HTTP method.
// Takes actionType (*inspector_dto.Type) which is the action struct's type data.
// Takes overrides (map[string]annotator_dto.HTTPMethodOverride) which holds every
// Method() receiver found in the actions directory.
//
// Returns *ast_domain.Diagnostic which reports a promoted Method() whose return value
// cannot be read at build time, or nil.
func applyPromotedHTTPMethodOverride(
	action *annotator_dto.ActionDefinition,
	actionType *inspector_dto.Type,
	overrides map[string]annotator_dto.HTTPMethodOverride,
) *ast_domain.Diagnostic {
	method := findMethodInType(actionType, httpMethodOverrideName)
	if method == nil || (method.DeclaringPackagePath == action.PackagePath && method.DeclaringTypeName == action.StructName) {
		return nil
	}

	source := "Method() that action struct '" + action.StructName + "' gains from embedded type '" +
		method.DeclaringPackagePath + dotSeparator + method.DeclaringTypeName + "'"

	override, found := overrides[httpMethodOverrideKey(method.DeclaringPackagePath, method.DeclaringTypeName)]
	if !found {
		return ast_domain.NewDiagnosticWithCode(
			ast_domain.Warning,
			"The "+source+" is not declared in the actions directory, so the generator cannot read "+
				"its HTTP method and the action registers as "+action.Method()+". Declare Method() on the "+
				"action struct itself to choose its method",
			action.StructName,
			annotator_dto.CodeActionError,
			ast_domain.Location{Line: safeconv.IntToInt32(action.StructLine), Column: 0},
			action.FilePath,
		)
	}

	if override.Method == "" {
		return newUnreadableHTTPMethodDiagnostic(action, override, "The "+source)
	}

	action.HTTPMethod = override.Method
	return nil
}

// newUnreadableHTTPMethodDiagnostic reports a Method() receiver whose return value is not
// a constant the generator can read.
//
// Takes action (*annotator_dto.ActionDefinition) which is the affected action.
// Takes override (annotator_dto.HTTPMethodOverride) which locates the receiver.
// Takes subject (string) which describes the receiver at the start of the message.
//
// Returns *ast_domain.Diagnostic which is the error to report.
func newUnreadableHTTPMethodDiagnostic(
	action *annotator_dto.ActionDefinition,
	override annotator_dto.HTTPMethodOverride,
	subject string,
) *ast_domain.Diagnostic {
	return ast_domain.NewDiagnosticWithCode(
		ast_domain.Error,
		subject+" must be a single return of a piko.Method* constant (for example `return "+
			"piko.MethodGet`) so the generator can register the route and the client under the "+
			"same HTTP method",
		action.StructName,
		annotator_dto.CodeActionError,
		ast_domain.Location{Line: safeconv.IntToInt32(override.Line), Column: 0},
		override.FilePath,
	)
}
