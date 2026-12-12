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
	"path"
	"slices"
	"strconv"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/typefacts"
)

const (
	// maxPurityCallDepth bounds local helper recursion when checking syntactic purity and
	// HTML string safety.
	maxPurityCallDepth = 4

	// maxSafeVarFixedPointSteps bounds fixed-point iterations when resolving local safe
	// string variables.
	maxSafeVarFixedPointSteps = 8

	// strconvImportPath is the standard library import path for string conversions.
	strconvImportPath = "strconv"

	// dotImportName is the import alias used for dot imports.
	dotImportName = "."

	// builtinLen is the predeclared len builtin.
	builtinLen = "len"

	// builtinCap is the predeclared cap builtin.
	builtinCap = "cap"

	// builtinMin is the predeclared min builtin.
	builtinMin = "min"

	// builtinMax is the predeclared max builtin.
	builtinMax = "max"
)

var (
	// pureStrconvFuncs lists the allowlisted pure stdlib conversion functions whose outputs
	// never contain HTML metacharacters.
	pureStrconvFuncs = map[string]bool{
		"Itoa":        true,
		"FormatInt":   true,
		"FormatUint":  true,
		"FormatBool":  true,
		"FormatFloat": true,
	}

	// purePredeclaredIdents lists predeclared value identifiers that cannot access mutable
	// state when unshadowed.
	purePredeclaredIdents = map[string]bool{
		"true":  true,
		"false": true,
		"nil":   true,
		"iota":  true,
		"_":     true,
	}
)

// filePurityIndex summarises top-level declarations and imports in a component's Go AST
// for syntactic purity and HTML-safety analysis.
type filePurityIndex struct {
	// localFuncs maps top-level non-method function names to their declarations.
	localFuncs map[string]*goast.FuncDecl

	// packageVars records top-level mutable package variable names.
	packageVars map[string]struct{}

	// packageConsts maps top-level constant names to their initialiser expressions.
	packageConsts map[string]goast.Expr

	// packageConstNames records every top-level constant name, including implicit iota
	// entries without an explicit initialiser expression.
	packageConstNames map[string]struct{}

	// packageDecls records every top-level var, const, type, and function name.
	packageDecls map[string]struct{}

	// localTypes maps top-level named type declarations to their underlying type AST.
	localTypes map[string]goast.Expr

	// localStructs maps top-level struct type names to their declared field types.
	localStructs map[string]map[string]goast.Expr

	// importedNames maps local import identifiers to their unquoted import paths.
	importedNames map[string]string

	// strconvAliases holds every unshadowed local identifier bound to the stdlib strconv
	// package.
	strconvAliases map[string]bool

	// hasDotImport is true when the file uses any dot import, preventing safe name
	// resolution.
	hasDotImport bool
}

// resolveStructFields returns the declared field map when typeExpr resolves to a struct
// declared in the indexed file or an inline struct type.
//
// Takes typeExpr (goast.Expr) which is the type expression to resolve.
// Takes depth (int) which bounds alias resolution to prevent cycles.
//
// Returns map[string]goast.Expr when typeExpr resolves to a struct, or nil otherwise.
func (idx *filePurityIndex) resolveStructFields(typeExpr goast.Expr, depth int) map[string]goast.Expr {
	if typeExpr == nil || depth > maxPurityCallDepth {
		return nil
	}
	switch typed := unwrapParens(typeExpr).(type) {
	case *goast.StructType:
		return indexStructFields(typed)
	case *goast.Ident:
		if fields, isStruct := idx.localStructs[typed.Name]; isStruct {
			return fields
		}
		if underlying, isLocal := idx.localTypes[typed.Name]; isLocal {
			return idx.resolveStructFields(underlying, depth+1)
		}
		return nil
	default:
		return nil
	}
}

// isSafeRangeType reports whether typeExpr resolves to a slice, array, pointer to array,
// map, string, or integer type that can be ranged over without executing arbitrary code
// or blocking on a channel.
//
// Takes typeExpr (goast.Expr) which is the type AST to inspect.
// Takes depth (int) which bounds named type resolution to prevent cycles.
//
// Returns bool which is true only for provably safe rangeable types.
func (idx *filePurityIndex) isSafeRangeType(typeExpr goast.Expr, depth int) bool {
	if typeExpr == nil || depth > maxPurityCallDepth {
		return false
	}
	switch typed := unwrapParens(typeExpr).(type) {
	case *goast.ArrayType, *goast.MapType:
		return true
	case *goast.StarExpr:
		arrayType, isArray := unwrapParens(typed.X).(*goast.ArrayType)
		return isArray && arrayType.Len != nil
	case *goast.Ident:
		if underlying, isLocal := idx.localTypes[typed.Name]; isLocal {
			return idx.isSafeRangeType(underlying, depth+1)
		}
		if _, isDecl := idx.packageDecls[typed.Name]; isDecl {
			return false
		}
		return isPureRangePredeclaredType(typed.Name)
	default:
		return false
	}
}

// purityChecker walks one function body to verify it has no observable side effects.
type purityChecker struct {
	// index provides file-level declarations and imports.
	index *filePurityIndex

	// visiting tracks active helper function names to reject recursion.
	visiting map[string]bool

	// forbiddenParam is the request parameter name that must not be referenced, or empty.
	forbiddenParam string

	// scopes is the lexical scope stack of identifiers declared in the current function,
	// from function parameters/results at index 0 down to the innermost active block.
	scopes []map[string]bool

	// typeScopes mirrors scopes with known syntactic type expressions for locals and
	// parameters.
	typeScopes []map[string]goast.Expr

	// depth is the current helper call depth.
	depth int
}

// pushScope opens a new lexical block scope on the purity checker stack.
func (c *purityChecker) pushScope() {
	c.scopes = append(c.scopes, nil)
	c.typeScopes = append(c.typeScopes, nil)
}

// popScope closes the innermost lexical block scope on the purity checker stack.
func (c *purityChecker) popScope() {
	if len(c.scopes) > 0 {
		c.scopes = c.scopes[:len(c.scopes)-1]
	}
	if len(c.typeScopes) > 0 {
		c.typeScopes = c.typeScopes[:len(c.typeScopes)-1]
	}
}

// bindLocal records name as declared in the innermost active lexical scope.
//
// Takes name (string) which is the declared identifier name.
func (c *purityChecker) bindLocal(name string) {
	c.bindLocalWithType(name, nil)
}

// bindLocalWithType records name and its optional syntactic type expression in the
// innermost active lexical scope.
//
// Takes name (string) which is the declared identifier name.
// Takes typeExpr (goast.Expr) which is the declared type AST, or nil when unknown.
func (c *purityChecker) bindLocalWithType(name string, typeExpr goast.Expr) {
	if name == "" || name == sideEffectImportName || len(c.scopes) == 0 {
		return
	}
	top := len(c.scopes) - 1
	if c.scopes[top] == nil {
		c.scopes[top] = make(map[string]bool)
	}
	c.scopes[top][name] = true
	if len(c.typeScopes) > top {
		if c.typeScopes[top] == nil {
			c.typeScopes[top] = make(map[string]goast.Expr)
		}
		c.typeScopes[top][name] = typeExpr
	}
}

// lookupLocalType returns the syntactic type expression of the innermost local binding
// for name, or nil when unbound or untyped.
//
// Takes name (string) which is the local identifier to look up.
//
// Returns goast.Expr which is the bound type expression, or nil.
func (c *purityChecker) lookupLocalType(name string) goast.Expr {
	for index, scope := range slices.Backward(c.scopes) {
		if scope[name] {
			if index < len(c.typeScopes) {
				return c.typeScopes[index][name]
			}
			return nil
		}
	}
	return nil
}

// bindExprIdent records expr's name in the innermost active scope when expr is a plain
// identifier.
//
// Takes expr (goast.Expr) which may be nil.
func (c *purityChecker) bindExprIdent(expr goast.Expr) {
	if ident, ok := unwrapParens(expr).(*goast.Ident); ok {
		c.bindLocal(ident.Name)
	}
}

// isLocalBound reports whether name is declared in any currently active lexical scope.
//
// Takes name (string) which is the identifier name to look up.
//
// Returns bool which is true when name resolves to an active local binding.
func (c *purityChecker) isLocalBound(name string) bool {
	for _, scope := range slices.Backward(c.scopes) {
		if scope[name] {
			return true
		}
	}
	return false
}

// checkBlock validates every statement in stmts.
//
// Blocks beyond ast_domain.MaxCloneDepth fail even when empty.
//
// Takes stmts ([]goast.Stmt) which are the statements to inspect.
// Takes astDepth (int) which tracks syntax tree depth within the function.
//
// Returns bool which is true when every statement is syntactically side-effect-free.
func (c *purityChecker) checkBlock(stmts []goast.Stmt, astDepth int) bool {
	if astDepth > ast_domain.MaxCloneDepth {
		return false
	}
	for _, stmt := range stmts {
		if !c.checkStmt(stmt, astDepth+1) {
			return false
		}
	}
	return true
}

// checkStmt validates one Go statement for syntactic side-effect freedom.
//
// A nil statement passes. Non-nil statements beyond ast_domain.MaxCloneDepth fail.
//
// Takes stmt (goast.Stmt) which may be nil.
// Takes astDepth (int) which tracks syntax tree depth within the function.
//
// Returns bool which is true when stmt has no observable side effects.
func (c *purityChecker) checkStmt(stmt goast.Stmt, astDepth int) bool {
	if stmt == nil {
		return true
	}
	if astDepth > ast_domain.MaxCloneDepth {
		return false
	}
	switch typed := stmt.(type) {
	case *goast.BlockStmt:
		c.pushScope()
		defer c.popScope()
		return c.checkBlock(typed.List, astDepth+1)
	case *goast.ReturnStmt:
		return c.checkExprList(typed.Results, astDepth+1)
	case *goast.DeclStmt:
		return c.checkDecl(typed.Decl, astDepth+1)
	case *goast.AssignStmt:
		return c.checkAssignStmt(typed, astDepth+1)
	case *goast.IncDecStmt:
		return c.isLocalAssignTarget(typed.X) && c.checkExpr(typed.X, astDepth+1)
	case *goast.ExprStmt:
		return c.checkExpr(typed.X, astDepth+1)
	case *goast.BranchStmt, *goast.EmptyStmt:
		return true
	default:
		return c.checkControlStmt(stmt, astDepth+1)
	}
}

// checkControlStmt validates branching, looping, and labelled statements for syntactic
// side-effect freedom.
//
// Takes stmt (goast.Stmt) which is a non-nil control statement.
// Takes astDepth (int) which tracks syntax tree depth within the function.
//
// Returns bool which is true when stmt has no observable side effects.
func (c *purityChecker) checkControlStmt(stmt goast.Stmt, astDepth int) bool {
	switch typed := stmt.(type) {
	case *goast.IfStmt:
		c.pushScope()
		defer c.popScope()
		return c.checkStmt(typed.Init, astDepth+1) &&
			c.checkExpr(typed.Cond, astDepth+1) &&
			c.checkStmt(typed.Body, astDepth+1) &&
			c.checkStmt(typed.Else, astDepth+1)
	case *goast.SwitchStmt:
		c.pushScope()
		defer c.popScope()
		return c.checkStmt(typed.Init, astDepth+1) &&
			c.checkExpr(typed.Tag, astDepth+1) &&
			c.checkStmt(typed.Body, astDepth+1)
	case *goast.CaseClause:
		if !c.checkExprList(typed.List, astDepth+1) {
			return false
		}
		c.pushScope()
		defer c.popScope()
		return c.checkBlock(typed.Body, astDepth+1)
	case *goast.ForStmt:
		c.pushScope()
		defer c.popScope()
		return c.checkStmt(typed.Init, astDepth+1) &&
			c.checkExpr(typed.Cond, astDepth+1) &&
			c.checkStmt(typed.Post, astDepth+1) &&
			c.checkStmt(typed.Body, astDepth+1)
	case *goast.RangeStmt:
		return c.checkRangeStmt(typed, astDepth+1)
	case *goast.LabeledStmt:
		return c.checkStmt(typed.Stmt, astDepth+1)
	default:
		return false
	}
}

// checkDecl validates a local declaration statement's value expressions and binds its
// declared names in the current lexical scope.
//
// Takes decl (goast.Decl) which is the declaration inside a DeclStmt.
// Takes astDepth (int) which tracks syntax tree depth within the function.
//
// Returns bool which is true when all initialiser expressions are side-effect-free.
func (c *purityChecker) checkDecl(decl goast.Decl, astDepth int) bool {
	genDecl, ok := decl.(*goast.GenDecl)
	if !ok {
		return false
	}
	for _, spec := range genDecl.Specs {
		switch typed := spec.(type) {
		case *goast.ValueSpec:
			if !c.checkValueSpec(typed, astDepth+1) {
				return false
			}
		case *goast.TypeSpec:
			if typed.Name != nil {
				c.bindLocal(typed.Name.Name)
			}
		}
	}
	return true
}

// checkValueSpec validates a local value specification and binds its declared names with
// any statically known type expressions.
//
// Takes spec (*goast.ValueSpec) which is the local var or const spec.
// Takes astDepth (int) which tracks syntax tree depth within the function.
//
// Returns bool which is true when every initialiser expression is side-effect-free.
func (c *purityChecker) checkValueSpec(spec *goast.ValueSpec, astDepth int) bool {
	if !c.checkExprList(spec.Values, astDepth+1) {
		return false
	}
	for index, ident := range spec.Names {
		var valueExpr goast.Expr
		if index < len(spec.Values) {
			valueExpr = spec.Values[index]
		}
		c.bindLocalWithType(ident.Name, c.inferredLocalType(spec.Type, valueExpr))
	}
	return true
}

// checkAssignStmt validates an assignment or short variable declaration.
//
// Takes stmt (*goast.AssignStmt) which is the assignment statement.
// Takes astDepth (int) which tracks syntax tree depth within the function.
//
// Returns bool which is true when all RHS expressions are pure and all LHS targets are
// local.
func (c *purityChecker) checkAssignStmt(stmt *goast.AssignStmt, astDepth int) bool {
	if !c.checkExprList(stmt.Rhs, astDepth+1) {
		return false
	}
	if stmt.Tok == token.DEFINE {
		return c.bindShortVarDecl(stmt)
	}
	for _, lhs := range stmt.Lhs {
		if !c.isLocalAssignTarget(lhs) {
			return false
		}
	}
	return true
}

// bindShortVarDecl records short variable bindings and rejects attempts to rebind the
// forbidden request parameter.
//
// Takes stmt (*goast.AssignStmt) which is a := statement.
//
// Returns bool which is true when all LHS targets are valid local bindings.
func (c *purityChecker) bindShortVarDecl(stmt *goast.AssignStmt) bool {
	for index, lhs := range stmt.Lhs {
		if c.forbiddenParam != "" && isIdentNamed(lhs, c.forbiddenParam) {
			return false
		}
		ident, ok := unwrapParens(lhs).(*goast.Ident)
		if !ok {
			continue
		}
		var rhsExpr goast.Expr
		if len(stmt.Rhs) == len(stmt.Lhs) {
			rhsExpr = stmt.Rhs[index]
		}
		c.bindLocalWithType(ident.Name, c.inferredLocalType(nil, rhsExpr))
	}
	return true
}

// checkRangeStmt validates a for-range loop for syntactic purity.
//
// Takes stmt (*goast.RangeStmt) which is the range statement.
// Takes astDepth (int) which tracks syntax tree depth within the function.
//
// Returns bool which is true when the iterable, targets, and body are side-effect-free.
func (c *purityChecker) checkRangeStmt(stmt *goast.RangeStmt, astDepth int) bool {
	if !c.checkExpr(stmt.X, astDepth+1) || !c.isSafeRangeExpr(stmt.X) {
		return false
	}
	c.pushScope()
	defer c.popScope()
	if stmt.Tok == token.DEFINE {
		if c.forbiddenParam != "" && (isIdentNamed(stmt.Key, c.forbiddenParam) || isIdentNamed(stmt.Value, c.forbiddenParam)) {
			return false
		}
		c.bindExprIdent(stmt.Key)
		c.bindExprIdent(stmt.Value)
		return c.checkStmt(stmt.Body, astDepth+1)
	}
	if stmt.Key != nil && !c.isLocalAssignTarget(stmt.Key) {
		return false
	}
	if stmt.Value != nil && !c.isLocalAssignTarget(stmt.Value) {
		return false
	}
	return c.checkStmt(stmt.Body, astDepth+1)
}

// isLocalAssignTarget reports whether lhs writes only to a plain local identifier (never
// a package var, import, selector that could auto-dereference a pointer, star expression,
// or index).
//
// Takes lhs (goast.Expr) which is an assignment target expression.
//
// Returns bool which is true when writing to lhs cannot mutate external state.
func (c *purityChecker) isLocalAssignTarget(lhs goast.Expr) bool {
	ident, ok := unwrapParens(lhs).(*goast.Ident)
	if !ok {
		return false
	}
	return c.isMutableLocalIdent(ident.Name)
}

// isMutableLocalIdent reports whether name is a safe local variable target.
//
// Takes name (string) which is the identifier name.
//
// Returns bool which is true for blank identifiers or active local bindings that are not
// the forbidden request parameter.
func (c *purityChecker) isMutableLocalIdent(name string) bool {
	if name == sideEffectImportName {
		return true
	}
	if name == "" || (c.forbiddenParam != "" && name == c.forbiddenParam) {
		return false
	}
	return c.isLocalBound(name)
}

// checkExprList validates every expression in exprs.
//
// Lists beyond ast_domain.MaxCloneDepth fail even when empty.
//
// Takes exprs ([]goast.Expr) which are the expressions to check.
// Takes astDepth (int) which tracks syntax tree depth within the function.
//
// Returns bool which is true when every expression is side-effect-free.
func (c *purityChecker) checkExprList(exprs []goast.Expr, astDepth int) bool {
	if astDepth > ast_domain.MaxCloneDepth {
		return false
	}
	for _, expr := range exprs {
		if !c.checkExpr(expr, astDepth+1) {
			return false
		}
	}
	return true
}

// checkExpr validates one Go expression for syntactic side-effect freedom.
//
// A nil expression passes. Non-nil expressions beyond ast_domain.MaxCloneDepth fail.
//
// Takes expr (goast.Expr) which may be nil.
// Takes astDepth (int) which tracks syntax tree depth within the function.
//
// Returns bool which is true when expr is syntactically side-effect-free.
func (c *purityChecker) checkExpr(expr goast.Expr, astDepth int) bool {
	if expr == nil {
		return true
	}
	if astDepth > ast_domain.MaxCloneDepth {
		return false
	}
	switch typed := expr.(type) {
	case *goast.BasicLit:
		return true
	case *goast.ParenExpr:
		return c.checkExpr(typed.X, astDepth+1)
	case *goast.Ident:
		return c.checkIdent(typed.Name)
	case *goast.SelectorExpr:
		return c.checkExpr(typed.X, astDepth+1)
	case *goast.BinaryExpr:
		return c.checkExpr(typed.X, astDepth+1) && c.checkExpr(typed.Y, astDepth+1)
	case *goast.UnaryExpr:
		return c.checkUnaryExpr(typed, astDepth+1)
	case *goast.CompositeLit:
		return c.checkCompositeLit(typed, astDepth+1)
	case *goast.IndexExpr:
		return c.checkExpr(typed.X, astDepth+1) && c.checkExpr(typed.Index, astDepth+1)
	case *goast.SliceExpr:
		return c.checkExpr(typed.X, astDepth+1) &&
			c.checkExpr(typed.Low, astDepth+1) &&
			c.checkExpr(typed.High, astDepth+1) &&
			c.checkExpr(typed.Max, astDepth+1)
	case *goast.StarExpr:
		return c.checkExpr(typed.X, astDepth+1)
	case *goast.CallExpr:
		return c.checkCallExpr(typed, astDepth+1)
	default:
		return false
	}
}

// checkIdent accepts active local bindings, file-level constants and unshadowed
// predeclared values.
//
// Takes name (string) which is the referenced identifier name.
//
// Returns bool which is true when referencing name is pure.
func (c *purityChecker) checkIdent(name string) bool {
	if c.forbiddenParam != "" && name == c.forbiddenParam {
		return false
	}
	if c.isLocalBound(name) {
		return true
	}
	if _, isPackageConst := c.index.packageConstNames[name]; isPackageConst {
		return true
	}
	if _, isPackageDecl := c.index.packageDecls[name]; isPackageDecl {
		return false
	}
	if _, isImport := c.index.importedNames[name]; isImport {
		return false
	}
	return purePredeclaredIdents[name]
}

// checkUnaryExpr rejects channel receives and taking addresses of non-local state.
//
// Takes expr (*goast.UnaryExpr) which is the unary expression to inspect.
// Takes astDepth (int) which tracks syntax tree depth within the function.
//
// Returns bool which is true when expr is side-effect-free.
func (c *purityChecker) checkUnaryExpr(expr *goast.UnaryExpr, astDepth int) bool {
	if expr.Op == token.ARROW {
		return false
	}
	if expr.Op == token.AND {
		root := exprRootIdentName(expr.X)
		if root != "" && !c.isLocalBound(root) {
			if _, isPackageVar := c.index.packageVars[root]; isPackageVar {
				return false
			}
			if _, isImport := c.index.importedNames[root]; isImport {
				return false
			}
		}
	}
	return c.checkExpr(expr.X, astDepth+1)
}

// checkCompositeLit checks every value expression in a composite literal and validates
// keyed element keys whenever the literal type is not provably a struct.
//
// Takes lit (*goast.CompositeLit) which is the composite literal to inspect.
// Takes astDepth (int) which tracks syntax tree depth within the function.
//
// Returns bool which is true when every element expression is side-effect-free.
func (c *purityChecker) checkCompositeLit(lit *goast.CompositeLit, astDepth int) bool {
	isKnownStruct := c.isKnownStructLiteralType(lit.Type)
	for _, element := range lit.Elts {
		if kv, ok := element.(*goast.KeyValueExpr); ok {
			_, isIdentKey := kv.Key.(*goast.Ident)
			if (!isKnownStruct || !isIdentKey) && !c.checkExpr(kv.Key, astDepth+1) {
				return false
			}
			if !c.checkExpr(kv.Value, astDepth+1) {
				return false
			}
			continue
		}
		if !c.checkExpr(element, astDepth+1) {
			return false
		}
	}
	return true
}

// isKnownStructLiteralType reports whether typeExpr syntactically names an inline struct
// type or a struct type declared in the current file.
//
// Takes typeExpr (goast.Expr) which is the composite literal's type, or nil.
//
// Returns bool which is true only when keyed elements are guaranteed to be struct fields.
func (c *purityChecker) isKnownStructLiteralType(typeExpr goast.Expr) bool {
	if typeExpr == nil {
		return false
	}
	switch typed := unwrapParens(typeExpr).(type) {
	case *goast.StructType:
		return true
	case *goast.Ident:
		if c.isLocalBound(typed.Name) {
			return false
		}
		return c.index.resolveStructFields(typed, 0) != nil
	default:
		return false
	}
}

// inferredLocalType returns the syntactic type expression for a local declaration when
// one is explicitly written or directly implied by its initialiser.
//
// Takes explicitType (goast.Expr) which is the declared type, or nil.
// Takes valueExpr (goast.Expr) which is the initialiser expression, or nil.
//
// Returns goast.Expr which is the inferred type expression, or nil when unknown.
func (c *purityChecker) inferredLocalType(explicitType, valueExpr goast.Expr) goast.Expr {
	if explicitType != nil {
		return explicitType
	}
	return c.resolveExprType(valueExpr, 0)
}

// resolveExprType returns a syntactic type expression for simple expressions whose type
// can be determined locally within the current file.
//
// Takes expr (goast.Expr) which may be nil.
// Takes astDepth (int) which tracks selector chain recursion depth.
//
// Returns goast.Expr which is the resolved type expression, or nil when unknown.
func (c *purityChecker) resolveExprType(expr goast.Expr, astDepth int) goast.Expr {
	if expr == nil || astDepth > ast_domain.MaxCloneDepth {
		return nil
	}
	switch typed := unwrapParens(expr).(type) {
	case *goast.CompositeLit:
		return typed.Type
	case *goast.Ident:
		return c.lookupLocalType(typed.Name)
	case *goast.SelectorExpr:
		baseType := c.resolveExprType(typed.X, astDepth+1)
		if baseType == nil || typed.Sel == nil {
			return nil
		}
		if star, isPtr := unwrapParens(baseType).(*goast.StarExpr); isPtr {
			baseType = star.X
		}
		fields := c.index.resolveStructFields(baseType, 0)
		if fields == nil {
			return nil
		}
		return fields[typed.Sel.Name]
	default:
		return nil
	}
}

// isSafeRangeExpr reports whether ranging over expr is provably side-effect-free,
// rejecting channels, iterator functions, and values of unknown type.
//
// Takes expr (goast.Expr) which is the range target expression.
//
// Returns bool which is true only when expr is provably an integer, string, slice, array,
// pointer to array, or map.
func (c *purityChecker) isSafeRangeExpr(expr goast.Expr) bool {
	if expr == nil {
		return false
	}
	switch typed := unwrapParens(expr).(type) {
	case *goast.BasicLit:
		return typed.Kind == token.INT || typed.Kind == token.STRING
	case *goast.SliceExpr:
		return true
	case *goast.CompositeLit:
		return c.index.isSafeRangeType(typed.Type, 0)
	case *goast.CallExpr:
		return c.isSafeRangeCall(typed)
	case *goast.Ident:
		return c.isSafeRangeIdent(typed.Name)
	case *goast.SelectorExpr:
		return c.index.isSafeRangeType(c.resolveExprType(typed, 0), 0)
	default:
		return false
	}
}

// isSafeRangeCall reports whether call invokes an unshadowed predeclared builtin that
// always produces a safe rangeable integer or string value.
//
// Takes call (*goast.CallExpr) which is the call expression being ranged over.
//
// Returns bool which is true only for safe predeclared builtins and conversions.
func (c *purityChecker) isSafeRangeCall(call *goast.CallExpr) bool {
	ident, ok := unwrapParens(call.Fun).(*goast.Ident)
	if !ok || c.isLocalBound(ident.Name) {
		return false
	}
	_, isPackageDecl := c.index.packageDecls[ident.Name]
	return !isPackageDecl && isPureRangeProducingBuiltin(ident.Name)
}

// isSafeRangeIdent reports whether identifier name resolves to a local of safe rangeable
// type or a file-level integer/string constant.
//
// Takes name (string) which is the identifier name being ranged over.
//
// Returns bool which is true when ranging over name is provably side-effect-free.
func (c *purityChecker) isSafeRangeIdent(name string) bool {
	if localType := c.lookupLocalType(name); localType != nil {
		return c.index.isSafeRangeType(localType, 0)
	}
	if c.isLocalBound(name) {
		return false
	}
	constExpr, isConst := c.index.packageConsts[name]
	if !isConst {
		return false
	}
	lit, ok := unwrapParens(constExpr).(*goast.BasicLit)
	return ok && (lit.Kind == token.INT || lit.Kind == token.STRING)
}

// checkCallExpr validates that a function call invokes only an allowlisted strconv
// conversion, a pure predeclared builtin, or a pure non-recursive local helper.
//
// Takes call (*goast.CallExpr) which is the call expression to inspect.
// Takes astDepth (int) which tracks syntax tree depth within the function.
//
// Returns bool which is true when the call and all arguments are side-effect-free.
func (c *purityChecker) checkCallExpr(call *goast.CallExpr, astDepth int) bool {
	if !c.checkExprList(call.Args, astDepth+1) {
		return false
	}
	switch fun := unwrapParens(call.Fun).(type) {
	case *goast.SelectorExpr:
		ident, ok := unwrapParens(fun.X).(*goast.Ident)
		return ok &&
			c.index.strconvAliases[ident.Name] &&
			!c.isLocalBound(ident.Name) &&
			pureStrconvFuncs[fun.Sel.Name]
	case *goast.Ident:
		return c.checkLocalOrPredeclaredCall(fun.Name)
	default:
		return false
	}
}

// checkLocalOrPredeclaredCall checks an unqualified call target by name.
//
// Takes name (string) which is the called identifier name.
//
// Returns bool which is true when name resolves to an allowlisted builtin or a pure
// non-recursive local helper within maxPurityCallDepth.
func (c *purityChecker) checkLocalOrPredeclaredCall(name string) bool {
	if c.isLocalBound(name) {
		return false
	}
	if _, isPackageDecl := c.index.packageDecls[name]; !isPackageDecl && isPurePredeclaredCall(name) {
		return true
	}
	helperDecl, isLocal := c.index.localFuncs[name]
	if !isLocal || c.visiting[name] || c.depth >= maxPurityCallDepth {
		return false
	}
	c.visiting[name] = true
	pure := isFuncSideEffectFree(c.index, helperDecl, "", c.depth+1, c.visiting)
	delete(c.visiting, name)
	return pure
}

// buildFilePurityIndex indexes top-level imports, functions, variables, and constants in
// file for syntactic purity analysis.
//
// Takes file (*goast.File) which may be nil.
//
// Returns *filePurityIndex populated from file.
func buildFilePurityIndex(file *goast.File) *filePurityIndex {
	index := &filePurityIndex{
		localFuncs:        make(map[string]*goast.FuncDecl),
		packageVars:       make(map[string]struct{}),
		packageConsts:     make(map[string]goast.Expr),
		packageConstNames: make(map[string]struct{}),
		packageDecls:      make(map[string]struct{}),
		localTypes:        make(map[string]goast.Expr),
		localStructs:      make(map[string]map[string]goast.Expr),
		importedNames:     make(map[string]string),
		strconvAliases:    make(map[string]bool),
		hasDotImport:      false,
	}
	if file == nil {
		return index
	}
	indexImports(file, index)
	indexTopLevelDecls(file, index)
	for alias, importPath := range index.importedNames {
		if importPath == strconvImportPath {
			if _, shadowed := index.packageDecls[alias]; !shadowed {
				index.strconvAliases[alias] = true
			}
		}
	}
	return index
}

// indexImports records all imports in file into index.
//
// Takes file (*goast.File) which supplies the import list.
// Takes index (*filePurityIndex) which receives the import entries.
func indexImports(file *goast.File, index *filePurityIndex) {
	for _, imp := range file.Imports {
		if imp.Path == nil {
			continue
		}
		unquoted, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if imp.Name != nil {
			if imp.Name.Name == dotImportName {
				index.hasDotImport = true
				continue
			}
			if imp.Name.Name == sideEffectImportName {
				continue
			}
			index.importedNames[imp.Name.Name] = unquoted
			continue
		}
		index.importedNames[path.Base(unquoted)] = unquoted
	}
}

// indexTopLevelDecls records top-level functions, vars, consts, and types from file.
//
// Takes file (*goast.File) which supplies the declarations.
// Takes index (*filePurityIndex) which receives the declaration entries.
func indexTopLevelDecls(file *goast.File, index *filePurityIndex) {
	for _, decl := range file.Decls {
		switch typed := decl.(type) {
		case *goast.FuncDecl:
			if typed.Recv == nil && typed.Name != nil {
				index.localFuncs[typed.Name.Name] = typed
				index.packageDecls[typed.Name.Name] = struct{}{}
			}
		case *goast.GenDecl:
			indexTopLevelGenDecl(typed, index)
		}
	}
}

// indexTopLevelGenDecl records specs from a top-level var, const, or type declaration.
//
// Takes genDecl (*goast.GenDecl) which is the top-level general declaration.
// Takes index (*filePurityIndex) which receives the declaration entries.
func indexTopLevelGenDecl(genDecl *goast.GenDecl, index *filePurityIndex) {
	for _, spec := range genDecl.Specs {
		switch typed := spec.(type) {
		case *goast.ValueSpec:
			indexTopLevelValueSpec(genDecl.Tok, typed, index)
		case *goast.TypeSpec:
			if typed.Name != nil && typed.Name.Name != sideEffectImportName {
				index.packageDecls[typed.Name.Name] = struct{}{}
				index.localTypes[typed.Name.Name] = typed.Type
				if structType, isStruct := unwrapParens(typed.Type).(*goast.StructType); isStruct {
					index.localStructs[typed.Name.Name] = indexStructFields(structType)
				}
			}
		}
	}
}

// indexStructFields maps each named field in structType to its syntactic type expression.
//
// Takes structType (*goast.StructType) which is the struct definition to inspect.
//
// Returns map[string]goast.Expr holding the struct's field types (non-nil even when
// empty).
func indexStructFields(structType *goast.StructType) map[string]goast.Expr {
	fields := make(map[string]goast.Expr)
	if structType == nil || structType.Fields == nil {
		return fields
	}
	for _, field := range structType.Fields.List {
		for _, ident := range field.Names {
			if ident.Name != "" && ident.Name != sideEffectImportName {
				fields[ident.Name] = field.Type
			}
		}
	}
	return fields
}

// indexTopLevelValueSpec records names from one top-level var or const spec.
//
// Takes operatorToken (token.Token) which is token.VAR or token.CONST.
// Takes spec (*goast.ValueSpec) which holds the declared names and values.
// Takes index (*filePurityIndex) which receives the entries.
func indexTopLevelValueSpec(operatorToken token.Token, spec *goast.ValueSpec, index *filePurityIndex) {
	for valueIndex, ident := range spec.Names {
		if ident.Name == sideEffectImportName {
			continue
		}
		index.packageDecls[ident.Name] = struct{}{}
		if operatorToken == token.VAR {
			index.packageVars[ident.Name] = struct{}{}
		}
		if operatorToken == token.CONST {
			index.packageConstNames[ident.Name] = struct{}{}
			if valueIndex < len(spec.Values) {
				index.packageConsts[ident.Name] = spec.Values[valueIndex]
			}
		}
	}
}

// renderParamNames returns the declared names of the first (request) and second (props)
// parameters of a Render function, or empty strings when unnamed or blank.
//
// Takes params (*goast.FieldList) which is Render's parameter list.
//
// Returns reqParam (string) which is the request parameter name.
// Returns propsParam (string) which is the props parameter name.
func renderParamNames(params *goast.FieldList) (reqParam, propsParam string) {
	if params == nil {
		return "", ""
	}
	position := 0
	for _, field := range params.List {
		if len(field.Names) == 0 {
			position++
			continue
		}
		for _, ident := range field.Names {
			name := ident.Name
			if name == sideEffectImportName {
				name = ""
			}
			switch position {
			case 0:
				reqParam = name
			case 1:
				propsParam = name
			}
			position++
		}
	}
	return reqParam, propsParam
}

// isFuncSideEffectFree checks whether decl's body is syntactically side-effect-free.
//
// Takes index (*filePurityIndex) which holds file-level declarations and imports.
// Takes decl (*goast.FuncDecl) which is the function declaration to inspect.
// Takes forbiddenParam (string) which is the request parameter name that must not be
// referenced, or empty for helper functions.
// Takes depth (int) which is the current helper call depth.
// Takes visiting (map[string]bool) which tracks active helpers to prevent recursion.
//
// Returns bool which is true when decl is syntactically side-effect-free.
func isFuncSideEffectFree(
	index *filePurityIndex,
	decl *goast.FuncDecl,
	forbiddenParam string,
	depth int,
	visiting map[string]bool,
) bool {
	if decl == nil || decl.Body == nil || depth > maxPurityCallDepth {
		return false
	}
	initialScope := make(map[string]bool)
	initialTypes := make(map[string]goast.Expr)
	addFieldNamesToSet(initialScope, decl.Type.Params)
	addFieldNamesToSet(initialScope, decl.Type.Results)
	addFieldNamesToSet(initialScope, decl.Type.TypeParams)
	addFieldTypesToMap(initialTypes, decl.Type.Params)
	addFieldTypesToMap(initialTypes, decl.Type.Results)
	checker := &purityChecker{
		index:          index,
		scopes:         []map[string]bool{initialScope},
		typeScopes:     []map[string]goast.Expr{initialTypes},
		visiting:       visiting,
		forbiddenParam: forbiddenParam,
		depth:          depth,
	}
	return checker.checkBlock(decl.Body.List, 0)
}

// addFieldTypesToMap records the declared type AST for each non-blank parameter or result
// in fields.
//
// Takes target (map[string]goast.Expr) which receives the name-to-type entries.
// Takes fields (*goast.FieldList) which may be nil.
func addFieldTypesToMap(target map[string]goast.Expr, fields *goast.FieldList) {
	if fields == nil {
		return
	}
	for _, field := range fields.List {
		for _, ident := range field.Names {
			if ident.Name != "" && ident.Name != sideEffectImportName {
				target[ident.Name] = field.Type
			}
		}
	}
}

// collectFuncLocalBindings finds parameter, named result and local variable names outside
// nested function literals. These names can shadow package constants, strconv and
// helpers.
//
// Takes decl (*goast.FuncDecl) which is the function declaration to scan.
//
// Returns map[string]bool listing every locally declared identifier name.
func collectFuncLocalBindings(decl *goast.FuncDecl) map[string]bool {
	bindings := make(map[string]bool)
	addFieldNamesToSet(bindings, decl.Type.Params)
	addFieldNamesToSet(bindings, decl.Type.Results)
	addFieldNamesToSet(bindings, decl.Type.TypeParams)
	if decl.Body == nil {
		return bindings
	}
	goast.Inspect(decl.Body, func(node goast.Node) bool {
		if node == nil {
			return false
		}
		if _, isFuncLit := node.(*goast.FuncLit); isFuncLit {
			return false
		}
		recordLocalBindingNode(bindings, node)
		return true
	})
	return bindings
}

// addFieldNamesToSet inserts all non-blank parameter or result names into target.
//
// Takes target (map[string]bool) which receives the names.
// Takes fields (*goast.FieldList) which may be nil.
func addFieldNamesToSet(target map[string]bool, fields *goast.FieldList) {
	if fields == nil {
		return
	}
	for _, field := range fields.List {
		for _, ident := range field.Names {
			if ident.Name != "" && ident.Name != sideEffectImportName {
				target[ident.Name] = true
			}
		}
	}
}

// recordLocalBindingNode adds any identifier bound by node into target.
//
// Takes target (map[string]bool) which receives the names.
// Takes node (goast.Node) which is the statement node to inspect.
func recordLocalBindingNode(target map[string]bool, node goast.Node) {
	switch typed := node.(type) {
	case *goast.AssignStmt:
		if typed.Tok == token.DEFINE {
			for _, lhs := range typed.Lhs {
				if ident, ok := lhs.(*goast.Ident); ok && ident.Name != sideEffectImportName {
					target[ident.Name] = true
				}
			}
		}
	case *goast.RangeStmt:
		if typed.Tok == token.DEFINE {
			addIdentToSet(target, typed.Key)
			addIdentToSet(target, typed.Value)
		}
	case *goast.DeclStmt:
		addDeclNamesToSet(target, typed.Decl)
	}
}

// addIdentToSet inserts expr's name into target when expr is a non-blank identifier.
//
// Takes target (map[string]bool) which receives the name.
// Takes expr (goast.Expr) which may be nil.
func addIdentToSet(target map[string]bool, expr goast.Expr) {
	if ident, ok := expr.(*goast.Ident); ok && ident.Name != "" && ident.Name != sideEffectImportName {
		target[ident.Name] = true
	}
}

// addDeclNamesToSet inserts all value and type names from decl into target.
//
// Takes target (map[string]bool) which receives the names.
// Takes decl (goast.Decl) which is the declaration to inspect.
func addDeclNamesToSet(target map[string]bool, decl goast.Decl) {
	genDecl, ok := decl.(*goast.GenDecl)
	if !ok {
		return
	}
	for _, spec := range genDecl.Specs {
		switch typed := spec.(type) {
		case *goast.ValueSpec:
			for _, ident := range typed.Names {
				addIdentToSet(target, ident)
			}
		case *goast.TypeSpec:
			addIdentToSet(target, typed.Name)
		}
	}
}

// isPurePredeclaredCall reports whether name is a predeclared Go builtin or conversion
// that cannot perform I/O or mutate caller-visible state.
//
// The builtins len, cap, min and max qualify, as do conversions to bool, string and every
// integer and floating-point type, classified through typefacts.BasicKind.
//
// Takes name (string) which is the unshadowed callee identifier.
//
// Returns bool which is true when the call is pure.
func isPurePredeclaredCall(name string) bool {
	switch name {
	case builtinLen, builtinCap, builtinMin, builtinMax:
		return true
	}
	switch typefacts.BasicKind(name) {
	case typefacts.KindBool, typefacts.KindString, typefacts.KindSignedInteger, typefacts.KindUnsignedInteger, typefacts.KindFloat:
		return true
	default:
		return false
	}
}

// isPureRangePredeclaredType reports whether name is a predeclared type that can be
// ranged over without invoking user code or channel operations, meaning string or any
// integer type as classified by typefacts.BasicKind.
//
// Takes name (string) which is the type identifier.
//
// Returns bool which is true for string and integer types.
func isPureRangePredeclaredType(name string) bool {
	switch typefacts.BasicKind(name) {
	case typefacts.KindString, typefacts.KindSignedInteger, typefacts.KindUnsignedInteger:
		return true
	default:
		return false
	}
}

// isPureRangeProducingBuiltin reports whether name is a predeclared builtin or conversion
// whose result is always an integer or a string and so is safe to range over.
//
// Takes name (string) which is the unshadowed callee identifier.
//
// Returns bool which is true for len, cap and conversions to string or integer types.
func isPureRangeProducingBuiltin(name string) bool {
	if name == builtinLen || name == builtinCap {
		return true
	}
	return isPureRangePredeclaredType(name)
}
