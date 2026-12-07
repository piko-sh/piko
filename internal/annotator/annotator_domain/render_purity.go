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

	"piko.sh/piko/internal/annotator/annotator_dto"
)

const (
	// renderExpectedReturnCount counts the state, metadata and error results of Render.
	renderExpectedReturnCount = 3

	// renderStateReturnIndex is the 0-based position of the state return value.
	renderStateReturnIndex = 0

	// renderMetaReturnIndex is the 0-based position of the metadata return value.
	renderMetaReturnIndex = 1

	// renderErrorReturnIndex is the 0-based position of the error return value.
	renderErrorReturnIndex = 2

	// predeclaredNilName is the predeclared Go identifier for a nil value.
	predeclaredNilName = "nil"
)

// renderReturnSlots records the names of the state, metadata, and error return parameters
// of a Render function declaration.
type renderReturnSlots struct {
	// stateName is the named state return parameter, or empty when unnamed or blank.
	stateName string

	// metaName is the named metadata return parameter, or empty when unnamed or blank.
	metaName string

	// errorName is the named error return parameter, or empty when unnamed or blank.
	errorName string

	// totalCount is the total number of return values declared by Render.
	totalCount int

	// hasAnyNamed is true when any return parameter carries a non-blank name.
	hasAnyNamed bool
}

// analyseRenderPurity computes strictly syntactic purity facts for the component's Go
// Render function declaration.
//
// Takes file (*goast.File) which is the component's Go script AST.
// Takes isDefaultRender (bool) which is true only when the component had no user-authored
// Render function and received the framework-injected default Render.
//
// Returns annotator_dto.RenderPurityFacts describing the syntactic purity of Render.
func analyseRenderPurity(file *goast.File, isDefaultRender bool) annotator_dto.RenderPurityFacts {
	if isDefaultRender {
		return annotator_dto.RenderPurityFacts{
			SafeStringFields: nil,
			IsDefaultRender:  true,
			ReturnsEmptyMeta: true,
			ReturnsNilError:  true,
			IsSideEffectFree: true,
		}
	}
	renderDecl := findValidRenderDecl(file)
	if renderDecl == nil {
		return emptyRenderPurityFacts()
	}

	slots := inspectRenderReturnSlots(renderDecl.Type.Results)
	returns := collectDirectReturnStmts(renderDecl.Body)
	if slots.totalCount != renderExpectedReturnCount || len(returns) == 0 {
		return emptyRenderPurityFacts()
	}

	hasDefer := hasDirectDeferStmt(renderDecl.Body)
	nilShadowed := isPredeclaredNilShadowed(file, renderDecl)

	canBeEmptyMeta := (!slots.hasAnyNamed || !hasDefer) &&
		(slots.metaName == "" || !isIdentifierMutatedOrAddressed(renderDecl.Body, slots.metaName))
	canBeNilError := !hasDefer &&
		!nilShadowed &&
		(slots.errorName == "" || !isIdentifierMutatedOrAddressed(renderDecl.Body, slots.errorName))

	facts := evaluateRenderReturns(returns, nilShadowed, canBeEmptyMeta, canBeNilError)
	index := buildFilePurityIndex(file)

	if facts.ReturnsEmptyMeta && facts.ReturnsNilError && !index.hasDotImport {
		reqParam, _ := renderParamNames(renderDecl.Type.Params)
		facts.IsSideEffectFree = isFuncSideEffectFree(index, renderDecl, reqParam, 0, make(map[string]bool))
	}

	canHaveSafeStrings := !hasDefer &&
		!index.hasDotImport &&
		(slots.stateName == "" || !isIdentifierMutatedOrAddressed(renderDecl.Body, slots.stateName))
	if canHaveSafeStrings {
		facts.SafeStringFields = extractSafeStringFields(index, renderDecl, returns)
	}

	return facts
}

// emptyRenderPurityFacts returns a zero-value RenderPurityFacts with all fields explicit.
//
// Returns annotator_dto.RenderPurityFacts where every purity flag is false.
func emptyRenderPurityFacts() annotator_dto.RenderPurityFacts {
	return annotator_dto.RenderPurityFacts{
		SafeStringFields: nil,
		IsDefaultRender:  false,
		ReturnsEmptyMeta: false,
		ReturnsNilError:  false,
		IsSideEffectFree: false,
	}
}

// findValidRenderDecl returns the top-level Render function declaration with a non-nil
// body and type, or nil when file is nil or has no complete Render function.
//
// Takes file (*goast.File) which is the parsed script file.
//
// Returns *goast.FuncDecl which is the Render declaration, or nil.
func findValidRenderDecl(file *goast.File) *goast.FuncDecl {
	if file == nil {
		return nil
	}
	renderDecl := findRenderFuncDecl(file)
	if renderDecl == nil || renderDecl.Body == nil || renderDecl.Type == nil {
		return nil
	}
	return renderDecl
}

// evaluateRenderReturns checks every direct return statement in Render against the
// syntactic purity conditions for empty metadata and nil error returns.
//
// Takes returns ([]*goast.ReturnStmt) which are all direct return statements in Render.
// Takes nilShadowed (bool) which is true when the predeclared nil is shadowed.
// Takes returnsEmptyMeta (bool) which is the initial candidate value for
// ReturnsEmptyMeta.
// Takes returnsNilError (bool) which is the initial candidate value for ReturnsNilError.
//
// Returns annotator_dto.RenderPurityFacts reflecting every return statement.
func evaluateRenderReturns(
	returns []*goast.ReturnStmt,
	nilShadowed, returnsEmptyMeta, returnsNilError bool,
) annotator_dto.RenderPurityFacts {
	for _, ret := range returns {
		if len(ret.Results) != renderExpectedReturnCount {
			return emptyRenderPurityFacts()
		}
		if returnsEmptyMeta && !isEmptyMetadataExpr(ret.Results[renderMetaReturnIndex], nilShadowed) {
			returnsEmptyMeta = false
		}
		if returnsNilError && !isUnshadowedNilExpr(ret.Results[renderErrorReturnIndex], nilShadowed) {
			returnsNilError = false
		}
	}

	return annotator_dto.RenderPurityFacts{
		SafeStringFields: nil,
		IsDefaultRender:  false,
		ReturnsEmptyMeta: returnsEmptyMeta,
		ReturnsNilError:  returnsNilError,
		IsSideEffectFree: false,
	}
}

// findRenderFuncDecl locates the top-level non-method Render function in file.
//
// Takes file (*goast.File) which is the parsed script file.
//
// Returns *goast.FuncDecl which is the Render declaration, or nil when absent.
func findRenderFuncDecl(file *goast.File) *goast.FuncDecl {
	for _, decl := range file.Decls {
		funcDecl, ok := decl.(*goast.FuncDecl)
		if ok && funcDecl.Recv == nil && funcDecl.Name != nil && funcDecl.Name.Name == renderFuncName {
			return funcDecl
		}
	}
	return nil
}

// inspectRenderReturnSlots extracts return arity and named return parameter details from
// a function's result list.
//
// Takes results (*goast.FieldList) which is the function's return list, or nil.
//
// Returns renderReturnSlots summarising the declared return parameters.
func inspectRenderReturnSlots(results *goast.FieldList) renderReturnSlots {
	var slots renderReturnSlots
	if results == nil {
		return slots
	}
	for _, field := range results.List {
		if len(field.Names) == 0 {
			slots.totalCount++
			continue
		}
		for _, ident := range field.Names {
			assignNamedSlot(&slots, ident.Name)
			slots.totalCount++
		}
	}
	return slots
}

// assignNamedSlot records a named return parameter at the current slot index.
//
// Takes slots (*renderReturnSlots) which accumulates slot metadata.
// Takes name (string) which is the parameter's declared identifier.
func assignNamedSlot(slots *renderReturnSlots, name string) {
	if name == "" || name == sideEffectImportName {
		return
	}
	slots.hasAnyNamed = true
	switch slots.totalCount {
	case renderStateReturnIndex:
		slots.stateName = name
	case renderMetaReturnIndex:
		slots.metaName = name
	case renderErrorReturnIndex:
		slots.errorName = name
	}
}

// collectDirectReturnStmts gathers every return statement belonging directly to body,
// skipping nested function literals.
//
// Takes body (*goast.BlockStmt) which is the Render function body.
//
// Returns []*goast.ReturnStmt which holds all direct return statements.
func collectDirectReturnStmts(body *goast.BlockStmt) []*goast.ReturnStmt {
	var returns []*goast.ReturnStmt
	goast.Inspect(body, func(node goast.Node) bool {
		if node == nil {
			return false
		}
		if _, isFuncLit := node.(*goast.FuncLit); isFuncLit {
			return false
		}
		if ret, isReturn := node.(*goast.ReturnStmt); isReturn {
			returns = append(returns, ret)
			return false
		}
		return true
	})
	return returns
}

// hasDirectDeferStmt reports whether body contains any defer statement outside nested
// function literals.
//
// Takes body (*goast.BlockStmt) which is the Render function body.
//
// Returns bool which is true when at least one defer statement is present.
func hasDirectDeferStmt(body *goast.BlockStmt) bool {
	found := false
	goast.Inspect(body, func(node goast.Node) bool {
		if found || node == nil {
			return false
		}
		if _, isFuncLit := node.(*goast.FuncLit); isFuncLit {
			return false
		}
		if _, isDefer := node.(*goast.DeferStmt); isDefer {
			found = true
			return false
		}
		return true
	})
	return found
}

// isPredeclaredNilShadowed reports whether the predeclared identifier "nil" is declared
// or bound anywhere in file's package scope or inside renderDecl.
//
// Takes file (*goast.File) which provides package-level declarations and imports.
// Takes renderDecl (*goast.FuncDecl) which is the Render function declaration.
//
// Returns bool which is true when "nil" is shadowed anywhere in scope.
func isPredeclaredNilShadowed(file *goast.File, renderDecl *goast.FuncDecl) bool {
	if packageScopeDeclaresIdent(file, predeclaredNilName) {
		return true
	}
	if fieldListDeclaresIdent(renderDecl.Type.Params, predeclaredNilName) ||
		fieldListDeclaresIdent(renderDecl.Type.Results, predeclaredNilName) ||
		fieldListDeclaresIdent(renderDecl.Type.TypeParams, predeclaredNilName) {
		return true
	}
	return blockDeclaresIdent(renderDecl.Body, predeclaredNilName)
}

// packageScopeDeclaresIdent reports whether file declares name at package level.
//
// Takes file (*goast.File) which is the script file to inspect.
// Takes name (string) which is the identifier name to look for.
//
// Returns bool which is true when an import, function, type, const, or var declares name.
func packageScopeDeclaresIdent(file *goast.File, name string) bool {
	for _, imp := range file.Imports {
		if imp.Name != nil && imp.Name.Name == name {
			return true
		}
	}
	for _, decl := range file.Decls {
		if declDeclaresIdent(decl, name) {
			return true
		}
	}
	return false
}

// declDeclaresIdent reports whether a single top-level or local declaration binds name.
//
// Takes decl (goast.Decl) which is the declaration to inspect.
// Takes name (string) which is the identifier name to check.
//
// Returns bool which is true when decl introduces name.
func declDeclaresIdent(decl goast.Decl, name string) bool {
	switch typed := decl.(type) {
	case *goast.FuncDecl:
		return typed.Recv == nil && typed.Name != nil && typed.Name.Name == name
	case *goast.GenDecl:
		for _, spec := range typed.Specs {
			if specDeclaresIdent(spec, name) {
				return true
			}
		}
	}
	return false
}

// specDeclaresIdent reports whether a ValueSpec or TypeSpec declares name.
//
// Takes spec (goast.Spec) which is the specification to check.
// Takes name (string) which is the identifier name to look for.
//
// Returns bool which is true when spec declares name.
func specDeclaresIdent(spec goast.Spec, name string) bool {
	switch typed := spec.(type) {
	case *goast.ValueSpec:
		for _, ident := range typed.Names {
			if ident.Name == name {
				return true
			}
		}
	case *goast.TypeSpec:
		return typed.Name != nil && typed.Name.Name == name
	}
	return false
}

// fieldListDeclaresIdent reports whether any field in fields declares name.
//
// Takes fields (*goast.FieldList) which may be nil.
// Takes name (string) which is the identifier name to look for.
//
// Returns bool which is true when a field name matches name.
func fieldListDeclaresIdent(fields *goast.FieldList, name string) bool {
	if fields == nil {
		return false
	}
	for _, field := range fields.List {
		for _, ident := range field.Names {
			if ident.Name == name {
				return true
			}
		}
	}
	return false
}

// blockDeclaresIdent reports whether any statement in body introduces a local binding
// named target.
//
// Takes body (*goast.BlockStmt) which is the block to inspect.
// Takes target (string) which is the identifier name to look for.
//
// Returns bool which is true when target is declared anywhere inside body.
func blockDeclaresIdent(body *goast.BlockStmt, target string) bool {
	shadowed := false
	goast.Inspect(body, func(node goast.Node) bool {
		if shadowed || node == nil {
			return false
		}
		if nodeDeclaresLocalIdent(node, target) {
			shadowed = true
			return false
		}
		return true
	})
	return shadowed
}

// nodeDeclaresLocalIdent reports whether a single AST node binds target as a local
// declaration.
//
// Takes node (goast.Node) which is the node to check.
// Takes target (string) which is the identifier name to match.
//
// Returns bool which is true when node declares target.
func nodeDeclaresLocalIdent(node goast.Node, target string) bool {
	switch typed := node.(type) {
	case *goast.AssignStmt:
		return typed.Tok == token.DEFINE && exprListContainsIdent(typed.Lhs, target)
	case *goast.RangeStmt:
		return typed.Tok == token.DEFINE && (isIdentNamed(typed.Key, target) || isIdentNamed(typed.Value, target))
	case *goast.DeclStmt:
		return declDeclaresIdent(typed.Decl, target)
	case *goast.FuncLit:
		return fieldListDeclaresIdent(typed.Type.Params, target) || fieldListDeclaresIdent(typed.Type.Results, target)
	}
	return false
}

// isIdentifierMutatedOrAddressed reports whether target appears as the root of any
// assignment target, increment/decrement, range target, or address-of expression inside
// body (including inside nested closures).
//
// Takes body (*goast.BlockStmt) which is the function body to search.
// Takes target (string) which is the named return identifier to check.
//
// Returns bool which is true when target may be written or addressed.
func isIdentifierMutatedOrAddressed(body *goast.BlockStmt, target string) bool {
	mutated := false
	goast.Inspect(body, func(node goast.Node) bool {
		if mutated || node == nil {
			return false
		}
		if nodeMutatesOrAddressesIdent(node, target) {
			mutated = true
			return false
		}
		return true
	})
	return mutated
}

// nodeMutatesOrAddressesIdent reports whether a single AST node writes to or takes the
// address of target.
//
// Takes node (goast.Node) which is the node to inspect.
// Takes target (string) which is the identifier name to check.
//
// Returns bool which is true when node mutates or addresses target.
func nodeMutatesOrAddressesIdent(node goast.Node, target string) bool {
	switch typed := node.(type) {
	case *goast.AssignStmt:
		return exprListRootsIdent(typed.Lhs, target)
	case *goast.IncDecStmt:
		return exprRootIdentName(typed.X) == target
	case *goast.RangeStmt:
		return exprRootIdentName(typed.Key) == target || exprRootIdentName(typed.Value) == target
	case *goast.UnaryExpr:
		return typed.Op == token.AND && exprRootIdentName(typed.X) == target
	}
	return false
}

// isEmptyMetadataExpr checks for an empty metadata result.
//
// Takes expr (goast.Expr) which is the returned metadata expression.
// Takes nilShadowed (bool) which is true when the predeclared nil is shadowed.
//
// Returns bool which reports whether expr is unshadowed nil or an empty literal of type
// Metadata or pkg.Metadata.
func isEmptyMetadataExpr(expr goast.Expr, nilShadowed bool) bool {
	unwrapped := unwrapParens(expr)
	if isUnshadowedNilExpr(unwrapped, nilShadowed) {
		return true
	}
	lit, ok := unwrapped.(*goast.CompositeLit)
	if !ok || len(lit.Elts) != 0 {
		return false
	}
	return isMetadataTypeExpr(lit.Type)
}

// isMetadataTypeExpr reports whether expr names Metadata or <pkg>.Metadata.
//
// Takes expr (goast.Expr) which is a composite literal's type expression.
//
// Returns bool which is true for Metadata or pkg.Metadata.
func isMetadataTypeExpr(expr goast.Expr) bool {
	switch typed := unwrapParens(expr).(type) {
	case *goast.Ident:
		return typed.Name == metadataStruct
	case *goast.SelectorExpr:
		return typed.Sel != nil && typed.Sel.Name == metadataStruct
	}
	return false
}

// isUnshadowedNilExpr reports whether expr is the predeclared identifier nil when nil is
// not shadowed.
//
// Takes expr (goast.Expr) which is the expression to inspect.
// Takes nilShadowed (bool) which is true when nil is shadowed in scope.
//
// Returns bool which is true only for an unshadowed nil identifier.
func isUnshadowedNilExpr(expr goast.Expr, nilShadowed bool) bool {
	if nilShadowed {
		return false
	}
	return isIdentNamed(unwrapParens(expr), predeclaredNilName)
}

// unwrapParens strips surrounding parentheses from an expression.
//
// Takes expr (goast.Expr) which may be wrapped in parentheses.
//
// Returns goast.Expr which is the innermost non-parenthesised expression.
func unwrapParens(expr goast.Expr) goast.Expr {
	for {
		paren, ok := expr.(*goast.ParenExpr)
		if !ok {
			return expr
		}
		expr = paren.X
	}
}

// exprListContainsIdent reports whether any expression in list is directly the identifier
// named target.
//
// Takes list ([]goast.Expr) which are the expressions to inspect.
// Takes target (string) which is the identifier name to match.
//
// Returns bool which is true when target appears directly in list.
func exprListContainsIdent(list []goast.Expr, target string) bool {
	for _, expr := range list {
		if isIdentNamed(expr, target) {
			return true
		}
	}
	return false
}

// exprListRootsIdent reports whether any expression in list is rooted at target.
//
// Takes list ([]goast.Expr) which are the LHS expressions to check.
// Takes target (string) which is the identifier name to match.
//
// Returns bool which is true when any element is rooted at target.
func exprListRootsIdent(list []goast.Expr, target string) bool {
	for _, expr := range list {
		if exprRootIdentName(expr) == target {
			return true
		}
	}
	return false
}

// exprRootIdentName returns the root identifier name of an addressable expression such as
// meta, meta.Title, or meta.Items[0].
//
// Takes expr (goast.Expr) which may be nil.
//
// Returns string which is the root identifier name, or empty when none applies.
func exprRootIdentName(expr goast.Expr) string {
	for {
		switch typed := expr.(type) {
		case *goast.Ident:
			return typed.Name
		case *goast.SelectorExpr:
			expr = typed.X
		case *goast.IndexExpr:
			expr = typed.X
		case *goast.ParenExpr:
			expr = typed.X
		case *goast.StarExpr:
			expr = typed.X
		default:
			return ""
		}
	}
}

// isIdentNamed reports whether expr is an identifier with the given name.
//
// Takes expr (goast.Expr) which may be nil.
// Takes name (string) which is the expected identifier name.
//
// Returns bool which is true when expr is an *goast.Ident matching name.
func isIdentNamed(expr goast.Expr, name string) bool {
	ident, ok := expr.(*goast.Ident)
	return ok && ident.Name == name
}
