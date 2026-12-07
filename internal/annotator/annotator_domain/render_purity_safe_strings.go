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
	"slices"
	"strconv"

	"piko.sh/piko/internal/ast/ast_domain"
)

// localVarCollector gathers local variable declarations and assignments inside a function
// body to identify provably HTML-safe local string variables.
type localVarCollector struct {
	// index provides file-level declarations and imports used to reject shadowing.
	index *filePurityIndex

	// declared records local variable names introduced once at function top level by := or
	// var without shadowing package declarations or imports.
	declared map[string]bool

	// disqualified records names that cannot be proven HTML-safe (params, addressed vars,
	// shadowed vars, closure-mutated vars, nested-block declarations, or complex targets).
	disqualified map[string]bool

	// assignedExprs maps each candidate variable name to every expression assigned to it.
	assignedExprs map[string][]goast.Expr
}

// walkBlock inspects every statement in stmts for local safe string tracking.
//
// Takes stmts ([]goast.Stmt) which are the statements in the block.
// Takes topLevel (bool) which reports whether stmts belong directly to the function body.
func (l *localVarCollector) walkBlock(stmts []goast.Stmt, topLevel bool) {
	for _, stmt := range stmts {
		l.walkStmt(stmt, topLevel)
	}
}

// walkStmt inspects one statement while respecting block nesting and nested closures.
//
// Takes stmt (goast.Stmt) which may be nil.
// Takes topLevel (bool) which is true only for direct statements of the function body.
func (l *localVarCollector) walkStmt(stmt goast.Stmt, topLevel bool) {
	if stmt == nil {
		return
	}
	switch typed := stmt.(type) {
	case *goast.BlockStmt:
		l.walkBlock(typed.List, false)
	case *goast.AssignStmt:
		l.recordAssign(typed, topLevel)
		l.inspectExprList(typed.Lhs)
		l.inspectExprList(typed.Rhs)
	case *goast.DeclStmt:
		l.recordDecl(typed.Decl, topLevel)
		l.inspectDeclExprs(typed.Decl)
	case *goast.RangeStmt:
		l.disqualifyExpr(typed.Key)
		l.disqualifyExpr(typed.Value)
		l.inspectExpr(typed.X)
		l.walkStmt(typed.Body, false)
	case *goast.IncDecStmt:
		l.disqualifyExpr(typed.X)
		l.inspectExpr(typed.X)
	case *goast.ExprStmt:
		l.inspectExpr(typed.X)
	case *goast.ReturnStmt:
		l.inspectExprList(typed.Results)
	case *goast.GoStmt:
		l.inspectExpr(typed.Call)
	case *goast.DeferStmt:
		l.inspectExpr(typed.Call)
	case *goast.SendStmt:
		l.inspectExpr(typed.Chan)
		l.inspectExpr(typed.Value)
	case *goast.LabeledStmt:
		l.walkStmt(typed.Stmt, topLevel)
	case *goast.BranchStmt, *goast.EmptyStmt:
		return
	default:
		l.walkControlStmt(stmt)
	}
}

// walkControlStmt inspects compound control statements whose inner blocks are never
// top-level declarations.
//
// Takes stmt (goast.Stmt) which is the control statement to inspect.
func (l *localVarCollector) walkControlStmt(stmt goast.Stmt) {
	switch typed := stmt.(type) {
	case *goast.IfStmt:
		l.walkStmt(typed.Init, false)
		l.inspectExpr(typed.Cond)
		l.walkStmt(typed.Body, false)
		l.walkStmt(typed.Else, false)
	case *goast.ForStmt:
		l.walkStmt(typed.Init, false)
		l.inspectExpr(typed.Cond)
		l.walkStmt(typed.Post, false)
		l.walkStmt(typed.Body, false)
	case *goast.SwitchStmt:
		l.walkStmt(typed.Init, false)
		l.inspectExpr(typed.Tag)
		l.walkStmt(typed.Body, false)
	case *goast.TypeSwitchStmt:
		l.walkStmt(typed.Init, false)
		l.walkStmt(typed.Assign, false)
		l.walkStmt(typed.Body, false)
	case *goast.SelectStmt:
		l.walkStmt(typed.Body, false)
	case *goast.CaseClause:
		l.inspectExprList(typed.List)
		l.walkBlock(typed.Body, false)
	case *goast.CommClause:
		l.walkStmt(typed.Comm, false)
		l.walkBlock(typed.Body, false)
	default:
		l.disqualifyMutationsInNode(stmt)
	}
}

// inspectExprList checks expressions for address-of operations and closures.
//
// Takes exprs ([]goast.Expr) which are the expressions to scan.
func (l *localVarCollector) inspectExprList(exprs []goast.Expr) {
	for _, expr := range exprs {
		l.inspectExpr(expr)
	}
}

// inspectExpr walks an expression to disqualify addressed variables and any identifier
// mutated, declared, ranged into, or addressed inside nested function literals.
//
// Takes expr (goast.Expr) which may be nil.
func (l *localVarCollector) inspectExpr(expr goast.Expr) {
	if expr == nil {
		return
	}
	goast.Inspect(expr, func(node goast.Node) bool {
		if node == nil {
			return false
		}
		switch typed := node.(type) {
		case *goast.FuncLit:
			l.disqualifyMutationsInNode(typed.Body)
			return false
		case *goast.UnaryExpr:
			if typed.Op == token.AND {
				l.disqualifyExpr(typed.X)
			}
		}
		return true
	})
}

// inspectDeclExprs inspects initialiser expressions inside a local DeclStmt for closures
// and address-of operations.
//
// Takes decl (goast.Decl) which is the declaration to inspect.
func (l *localVarCollector) inspectDeclExprs(decl goast.Decl) {
	genDecl, ok := decl.(*goast.GenDecl)
	if !ok {
		return
	}
	for _, spec := range genDecl.Specs {
		if valueSpec, isValue := spec.(*goast.ValueSpec); isValue {
			l.inspectExprList(valueSpec.Values)
		}
	}
}

// disqualifyMutationsInNode walks a closure body or unknown statement and disqualifies
// every identifier assigned, declared, incremented, ranged into, or addressed within it.
//
// Takes root (goast.Node) which may be nil.
func (l *localVarCollector) disqualifyMutationsInNode(root goast.Node) {
	if root == nil {
		return
	}
	goast.Inspect(root, func(node goast.Node) bool {
		if node == nil {
			return false
		}
		switch typed := node.(type) {
		case *goast.AssignStmt:
			for _, lhs := range typed.Lhs {
				l.disqualifyExpr(lhs)
			}
		case *goast.DeclStmt:
			addDeclNamesToSet(l.disqualified, typed.Decl)
		case *goast.RangeStmt:
			l.disqualifyExpr(typed.Key)
			l.disqualifyExpr(typed.Value)
		case *goast.IncDecStmt:
			l.disqualifyExpr(typed.X)
		case *goast.UnaryExpr:
			if typed.Op == token.AND {
				l.disqualifyExpr(typed.X)
			}
		}
		return true
	})
}

// shadowsPackageScope reports whether name collides with any package-level declaration or
// imported package name in the file.
//
// Takes name (string) which is the identifier name to check.
//
// Returns bool which is true when name exists at package or file scope.
func (l *localVarCollector) shadowsPackageScope(name string) bool {
	if l.index == nil {
		return false
	}
	if _, isDecl := l.index.packageDecls[name]; isDecl {
		return true
	}
	_, isImport := l.index.importedNames[name]
	return isImport
}

// recordAssign records local declarations or reassignments from an AssignStmt.
//
// Takes stmt (*goast.AssignStmt) which is the assignment statement.
// Takes topLevel (bool) which is true only for direct statements of the function body.
func (l *localVarCollector) recordAssign(stmt *goast.AssignStmt, topLevel bool) {
	if len(stmt.Lhs) != len(stmt.Rhs) {
		for _, lhs := range stmt.Lhs {
			l.disqualifyExpr(lhs)
		}
		return
	}
	for index, lhs := range stmt.Lhs {
		ident, ok := unwrapParens(lhs).(*goast.Ident)
		if !ok || ident.Name == sideEffectImportName {
			l.disqualifyExpr(lhs)
			continue
		}
		l.recordSingleAssign(ident.Name, stmt.Tok, stmt.Rhs[index], topLevel)
	}
}

// recordSingleAssign updates candidate tracking for one identifier assignment.
//
// Takes name (string) which is the target variable name.
// Takes operatorToken (token.Token) which is the assignment operator token.
// Takes rhs (goast.Expr) which is the assigned expression.
// Takes topLevel (bool) which is true only for direct statements of the function body.
func (l *localVarCollector) recordSingleAssign(name string, operatorToken token.Token, rhs goast.Expr, topLevel bool) {
	switch operatorToken {
	case token.DEFINE:
		if !topLevel || l.declared[name] || l.shadowsPackageScope(name) {
			l.disqualified[name] = true
			return
		}
		l.declared[name] = true
		l.assignedExprs[name] = append(l.assignedExprs[name], rhs)
	case token.ASSIGN, token.ADD_ASSIGN:
		l.assignedExprs[name] = append(l.assignedExprs[name], rhs)
	default:
		l.disqualified[name] = true
	}
}

// recordDecl records local var/const declarations from a DeclStmt.
//
// Takes decl (goast.Decl) which is the local declaration.
// Takes topLevel (bool) which is true only for direct statements of the function body.
func (l *localVarCollector) recordDecl(decl goast.Decl, topLevel bool) {
	if !topLevel {
		addDeclNamesToSet(l.disqualified, decl)
		return
	}
	genDecl, ok := decl.(*goast.GenDecl)
	if !ok {
		return
	}
	for _, spec := range genDecl.Specs {
		switch typed := spec.(type) {
		case *goast.ValueSpec:
			l.recordValueSpec(typed)
		case *goast.TypeSpec:
			if typed.Name != nil && typed.Name.Name != sideEffectImportName {
				l.disqualified[typed.Name.Name] = true
			}
		}
	}
}

// recordValueSpec records one top-level local ValueSpec's bindings.
//
// Takes spec (*goast.ValueSpec) which is the var or const spec.
func (l *localVarCollector) recordValueSpec(spec *goast.ValueSpec) {
	if len(spec.Values) != len(spec.Names) {
		for _, ident := range spec.Names {
			l.disqualified[ident.Name] = true
		}
		return
	}
	for index, ident := range spec.Names {
		if ident.Name == sideEffectImportName {
			continue
		}
		if l.declared[ident.Name] || l.shadowsPackageScope(ident.Name) {
			l.disqualified[ident.Name] = true
			continue
		}
		l.declared[ident.Name] = true
		l.assignedExprs[ident.Name] = append(l.assignedExprs[ident.Name], spec.Values[index])
	}
}

// disqualifyExpr marks the root identifier of expr as ineligible for local safe string
// tracking.
//
// Takes expr (goast.Expr) which may be nil.
func (l *localVarCollector) disqualifyExpr(expr goast.Expr) {
	if root := exprRootIdentName(expr); root != "" && root != sideEffectImportName {
		l.disqualified[root] = true
	}
}

// extractSafeStringFields returns the sorted Response struct field names whose value in
// every return statement of Render is syntactically proven to be an HTML-safe string.
//
// Takes index (*filePurityIndex) which holds file-level declarations and imports.
// Takes renderDecl (*goast.FuncDecl) which is the Render function declaration.
// Takes returns ([]*goast.ReturnStmt) which are all direct return statements in Render.
//
// Returns []string which holds the sorted HTML-safe field names, or nil when none apply.
func extractSafeStringFields(
	index *filePurityIndex,
	renderDecl *goast.FuncDecl,
	returns []*goast.ReturnStmt,
) []string {
	returnFieldMaps := make([]map[string]goast.Expr, 0, len(returns))
	for _, ret := range returns {
		if len(ret.Results) != renderExpectedReturnCount {
			return nil
		}
		fields, ok := extractKeyedStructFields(ret.Results[renderStateReturnIndex])
		if !ok || len(fields) == 0 {
			return nil
		}
		returnFieldMaps = append(returnFieldMaps, fields)
	}

	localBindings := collectFuncLocalBindings(renderDecl)
	localSafeVars := collectSafeLocalStringVars(index, renderDecl, localBindings, 0, make(map[string]bool))

	var safeFields []string
	for fieldName, firstExpr := range returnFieldMaps[0] {
		if !isFieldSafeAcrossReturns(index, fieldName, firstExpr, returnFieldMaps[1:], localSafeVars, localBindings) {
			continue
		}
		safeFields = append(safeFields, fieldName)
	}
	if len(safeFields) == 0 {
		return nil
	}
	slices.Sort(safeFields)
	return safeFields
}

// isFieldSafeAcrossReturns reports whether fieldName is present in every return map and
// every corresponding expression is syntactically HTML-safe.
//
// Takes index (*filePurityIndex) which provides file-level declarations.
// Takes fieldName (string) which is the candidate Response field name.
// Takes firstExpr (goast.Expr) which is the field's expression in the first return.
// Takes remainingReturns ([]map[string]goast.Expr) which are the remaining return maps.
// Takes localSafeVars (map[string]bool) which holds proven HTML-safe local variables.
// Takes localBindings (map[string]bool) which holds all local bindings in Render.
//
// Returns bool which is true when every return statement assigns an HTML-safe string.
func isFieldSafeAcrossReturns(
	index *filePurityIndex,
	fieldName string,
	firstExpr goast.Expr,
	remainingReturns []map[string]goast.Expr,
	localSafeVars, localBindings map[string]bool,
) bool {
	if !isHTMLSafeStringExpr(index, firstExpr, localSafeVars, localBindings, 0, 0, make(map[string]bool)) {
		return false
	}
	for _, fieldMap := range remainingReturns {
		expr, present := fieldMap[fieldName]
		if !present {
			return false
		}
		if !isHTMLSafeStringExpr(index, expr, localSafeVars, localBindings, 0, 0, make(map[string]bool)) {
			return false
		}
	}
	return true
}

// extractKeyedStructFields extracts fieldName -> expr from a keyed composite literal.
//
// Takes expr (goast.Expr) which is the state return expression.
//
// Returns map[string]goast.Expr which holds the keyed field expressions.
// Returns bool which is false when expr is not a keyed composite literal.
func extractKeyedStructFields(expr goast.Expr) (map[string]goast.Expr, bool) {
	unwrapped := unwrapParens(expr)
	if unary, isUnary := unwrapped.(*goast.UnaryExpr); isUnary && unary.Op == token.AND {
		unwrapped = unwrapParens(unary.X)
	}
	lit, ok := unwrapped.(*goast.CompositeLit)
	if !ok {
		return nil, false
	}
	fields := make(map[string]goast.Expr, len(lit.Elts))
	for _, element := range lit.Elts {
		kv, isKV := element.(*goast.KeyValueExpr)
		if !isKV {
			return nil, false
		}
		ident, isIdent := kv.Key.(*goast.Ident)
		if !isIdent || ident.Name == "" {
			return nil, false
		}
		if _, duplicate := fields[ident.Name]; duplicate {
			return nil, false
		}
		fields[ident.Name] = kv.Value
	}
	return fields, true
}

// collectSafeLocalStringVars finds local variables in decl whose every assigned
// expression is syntactically proven to produce an HTML-safe string.
//
// Takes index (*filePurityIndex) which holds file-level declarations.
// Takes decl (*goast.FuncDecl) which is the function to inspect.
// Takes localBindings (map[string]bool) which holds all local bindings in decl.
// Takes depth (int) which is the current helper call depth.
// Takes visiting (map[string]bool) which tracks active helpers to avoid recursion.
//
// Returns map[string]bool holding the names of provably HTML-safe local variables.
func collectSafeLocalStringVars(
	index *filePurityIndex,
	decl *goast.FuncDecl,
	localBindings map[string]bool,
	depth int,
	visiting map[string]bool,
) map[string]bool {
	collector := &localVarCollector{
		index:         index,
		declared:      make(map[string]bool),
		disqualified:  make(map[string]bool),
		assignedExprs: make(map[string][]goast.Expr),
	}
	addFieldNamesToSet(collector.disqualified, decl.Type.Params)
	addFieldNamesToSet(collector.disqualified, decl.Type.Results)
	collector.walkBlock(decl.Body.List, true)

	safeVars := make(map[string]bool)
	for range maxSafeVarFixedPointSteps {
		changed := false
		for name, exprs := range collector.assignedExprs {
			if safeVars[name] || !collector.declared[name] || collector.disqualified[name] || len(exprs) == 0 {
				continue
			}
			if allExprsHTMLSafe(index, exprs, safeVars, localBindings, depth, visiting) {
				safeVars[name] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return safeVars
}

// allExprsHTMLSafe reports whether every expression in exprs is syntactically HTML-safe.
//
// Takes index (*filePurityIndex) which provides file-level declarations.
// Takes exprs ([]goast.Expr) which are the expressions to verify.
// Takes localSafeVars (map[string]bool) which holds currently proven HTML-safe locals.
// Takes localBindings (map[string]bool) which holds all local bindings in the function.
// Takes depth (int) which tracks helper call depth.
// Takes visiting (map[string]bool) which prevents recursive helper traversal.
//
// Returns bool which is true when every expression is HTML-safe.
func allExprsHTMLSafe(
	index *filePurityIndex,
	exprs []goast.Expr,
	localSafeVars, localBindings map[string]bool,
	depth int,
	visiting map[string]bool,
) bool {
	for _, expr := range exprs {
		if !isHTMLSafeStringExpr(index, expr, localSafeVars, localBindings, depth, 0, visiting) {
			return false
		}
	}
	return true
}

// isHTMLSafeStringExpr reports whether expr is syntactically proven to evaluate to a
// string containing none of & < > " '.
//
// Takes index (*filePurityIndex) which provides file-level declarations and imports.
// Takes expr (goast.Expr) which is the expression to classify.
// Takes localSafeVars (map[string]bool) which holds proven HTML-safe local variables.
// Takes localBindings (map[string]bool) which holds all local bindings in the function.
// Takes callDepth (int) which tracks helper call depth.
// Takes exprDepth (int) which tracks expression nesting up to ast_domain.MaxCloneDepth.
// Takes visiting (map[string]bool) which prevents recursive helper traversal.
//
// Returns bool which is true only when expr is guaranteed to yield an HTML-safe string.
func isHTMLSafeStringExpr(
	index *filePurityIndex,
	expr goast.Expr,
	localSafeVars, localBindings map[string]bool,
	callDepth, exprDepth int,
	visiting map[string]bool,
) bool {
	if expr == nil || exprDepth > ast_domain.MaxCloneDepth {
		return false
	}
	switch typed := expr.(type) {
	case *goast.ParenExpr:
		return isHTMLSafeStringExpr(index, typed.X, localSafeVars, localBindings, callDepth, exprDepth+1, visiting)
	case *goast.BasicLit:
		return isHTMLSafeStringLit(typed)
	case *goast.Ident:
		return isHTMLSafeIdent(index, typed.Name, localSafeVars, localBindings, callDepth, visiting)
	case *goast.BinaryExpr:
		return typed.Op == token.ADD &&
			isHTMLSafeStringExpr(index, typed.X, localSafeVars, localBindings, callDepth, exprDepth+1, visiting) &&
			isHTMLSafeStringExpr(index, typed.Y, localSafeVars, localBindings, callDepth, exprDepth+1, visiting)
	case *goast.CallExpr:
		return isHTMLSafeCallExpr(index, typed, localBindings, callDepth, visiting)
	default:
		return false
	}
}

// isHTMLSafeStringLit reports whether lit is a string literal with no HTML
// metacharacters.
//
// Takes lit (*goast.BasicLit) which is the literal node to inspect.
//
// Returns bool which is true when lit unquotes cleanly and contains none of & < > " '.
func isHTMLSafeStringLit(lit *goast.BasicLit) bool {
	if lit.Kind != token.STRING {
		return false
	}
	unquoted, err := strconv.Unquote(lit.Value)
	if err != nil {
		return false
	}
	return !ast_domain.NeedsStaticHTMLEscape(unquoted)
}

// isHTMLSafeIdent reports whether name refers to a proven HTML-safe local variable or
// unshadowed package constant.
//
// Takes index (*filePurityIndex) which holds package constants.
// Takes name (string) which is the identifier name.
// Takes localSafeVars (map[string]bool) which holds proven HTML-safe locals.
// Takes localBindings (map[string]bool) which holds all local bindings in scope.
// Takes depth (int) which tracks recursion depth.
// Takes visiting (map[string]bool) which prevents cyclic constant resolution.
//
// Returns bool which is true when name is proven HTML-safe.
func isHTMLSafeIdent(
	index *filePurityIndex,
	name string,
	localSafeVars, localBindings map[string]bool,
	depth int,
	visiting map[string]bool,
) bool {
	if localSafeVars[name] {
		return true
	}
	if localBindings[name] || depth >= maxPurityCallDepth {
		return false
	}
	constExpr, isConst := index.packageConsts[name]
	if !isConst {
		return false
	}
	constKey := "const:" + name
	if visiting[constKey] {
		return false
	}
	visiting[constKey] = true
	safe := isHTMLSafeStringExpr(index, constExpr, nil, nil, depth+1, 0, visiting)
	delete(visiting, constKey)
	return safe
}

// isHTMLSafeCallExpr reports whether call invokes either an unshadowed allowlisted
// strconv conversion or a pure local non-recursive helper whose every return expression
// is HTML-safe.
//
// Takes index (*filePurityIndex) which holds file-level declarations and imports.
// Takes call (*goast.CallExpr) which is the call expression to inspect.
// Takes localBindings (map[string]bool) which holds all local bindings in the caller.
// Takes depth (int) which tracks helper call depth.
// Takes visiting (map[string]bool) which prevents recursive helper traversal.
//
// Returns bool which is true when call is guaranteed to return an HTML-safe string.
func isHTMLSafeCallExpr(
	index *filePurityIndex,
	call *goast.CallExpr,
	localBindings map[string]bool,
	depth int,
	visiting map[string]bool,
) bool {
	switch fun := unwrapParens(call.Fun).(type) {
	case *goast.SelectorExpr:
		ident, ok := unwrapParens(fun.X).(*goast.Ident)
		return ok &&
			index.strconvAliases[ident.Name] &&
			!localBindings[ident.Name] &&
			pureStrconvFuncs[fun.Sel.Name]
	case *goast.Ident:
		return isHTMLSafeLocalHelperCall(index, fun.Name, localBindings, depth, visiting)
	default:
		return false
	}
}

// isHTMLSafeLocalHelperCall checks whether a local helper function is pure,
// non-recursive, has no defer, and returns only HTML-safe strings on every path.
//
// Takes index (*filePurityIndex) which maps local helper names to declarations.
// Takes name (string) which is the helper function name.
// Takes localBindings (map[string]bool) which holds the caller's local bindings.
// Takes depth (int) which tracks helper call depth.
// Takes visiting (map[string]bool) which prevents recursive traversal.
//
// Returns bool which is true when every return of name is proven HTML-safe.
func isHTMLSafeLocalHelperCall(
	index *filePurityIndex,
	name string,
	localBindings map[string]bool,
	depth int,
	visiting map[string]bool,
) bool {
	if localBindings[name] || visiting[name] || depth >= maxPurityCallDepth {
		return false
	}
	helperDecl, isLocal := index.localFuncs[name]
	if !isLocal || helperDecl.Body == nil || helperDecl.Type == nil {
		return false
	}
	if !isSingleStringReturnHelper(helperDecl) || hasDirectDeferStmt(helperDecl.Body) {
		return false
	}
	returns := collectDirectReturnStmts(helperDecl.Body)
	if len(returns) == 0 {
		return false
	}
	visiting[name] = true
	defer delete(visiting, name)

	if !isFuncSideEffectFree(index, helperDecl, "", depth+1, visiting) {
		return false
	}
	helperBindings := collectFuncLocalBindings(helperDecl)
	helperSafeVars := collectSafeLocalStringVars(index, helperDecl, helperBindings, depth+1, visiting)
	for _, ret := range returns {
		if len(ret.Results) != 1 {
			return false
		}
		if !isHTMLSafeStringExpr(index, ret.Results[0], helperSafeVars, helperBindings, depth+1, 0, visiting) {
			return false
		}
	}
	return true
}

// isSingleStringReturnHelper reports whether decl declares a single string result with no
// named-return mutation.
//
// Takes decl (*goast.FuncDecl) which is the helper function declaration.
//
// Returns bool which is true when decl returns a single string value safely.
func isSingleStringReturnHelper(decl *goast.FuncDecl) bool {
	if decl.Type.Results == nil || len(decl.Type.Results.List) != 1 {
		return false
	}
	resultField := decl.Type.Results.List[0]
	if !isIdentNamed(resultField.Type, "string") {
		return false
	}
	if len(resultField.Names) > 1 {
		return false
	}
	if len(resultField.Names) == 1 {
		name := resultField.Names[0].Name
		if name != "" && name != sideEffectImportName && isIdentifierMutatedOrAddressed(decl.Body, name) {
			return false
		}
	}
	return true
}
