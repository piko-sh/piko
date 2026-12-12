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
	"maps"
	"slices"
	"strconv"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

const (
	// maxPureSummaryNodes bounds the total PureValueExpr nodes emitted for one component.
	maxPureSummaryNodes = 64

	// maxPureHelperDepth bounds nested local helper inlining depth.
	maxPureHelperDepth = 4

	// maxPureHelperStmts bounds the statement count inspected in Render or any local helper.
	maxPureHelperStmts = 16

	// pureBoolTrueName is the predeclared Go true identifier.
	pureBoolTrueName = "true"

	// pureBoolFalseName is the predeclared Go false identifier.
	pureBoolFalseName = "false"
)

// pureSummaryBuilder lowers a side-effect-free component's Render function into a bounded
// annotator_dto.PureRenderSummary.
type pureSummaryBuilder struct {
	// index provides file-level declarations and local helper functions.
	index *filePurityIndex

	// visiting tracks active helper and constant names to reject recursion.
	visiting map[string]bool

	// reqParam is Render's request parameter name, or empty when blank or unnamed.
	reqParam string

	// propsParam is Render's props parameter name, or empty when blank or unnamed.
	propsParam string

	// nodeBudget is the remaining number of PureValueExpr nodes allowed in the current
	// lowering operation.
	nodeBudget int
}

// allocNode allocates one PureValueExpr from the remaining node budget.
//
// Takes expr (annotator_dto.PureValueExpr) which is the node value to store.
//
// Returns *annotator_dto.PureValueExpr which is the allocated node, or nil on budget
// exhaustion.
// Returns bool which is true when budget allowed allocation.
func (b *pureSummaryBuilder) allocNode(expr annotator_dto.PureValueExpr) (*annotator_dto.PureValueExpr, bool) {
	if b.nodeBudget <= 0 {
		return nil, false
	}
	b.nodeBudget--
	return &expr, true
}

// cloneExpr deep-clones expr while charging every cloned node against the remaining
// budget so repeated parameter substitution cannot cause exponential blow-up.
//
// Takes expr (*annotator_dto.PureValueExpr) which may be nil.
//
// Returns *annotator_dto.PureValueExpr which is the cloned expression.
// Returns bool which is false when cloning exceeds the node budget.
func (b *pureSummaryBuilder) cloneExpr(expr *annotator_dto.PureValueExpr) (*annotator_dto.PureValueExpr, bool) {
	if expr == nil {
		return nil, true
	}
	left, ok := b.cloneExpr(expr.Left)
	if !ok {
		return nil, false
	}
	right, ok := b.cloneExpr(expr.Right)
	if !ok {
		return nil, false
	}
	cond, ok := b.cloneExpr(expr.Cond)
	if !ok {
		return nil, false
	}
	thenBranch, ok := b.cloneExpr(expr.Then)
	if !ok {
		return nil, false
	}
	elseBranch, ok := b.cloneExpr(expr.Else)
	if !ok {
		return nil, false
	}
	return b.allocNode(annotator_dto.PureValueExpr{
		Left:      left,
		Right:     right,
		Cond:      cond,
		Then:      thenBranch,
		Else:      elseBranch,
		StringVal: expr.StringVal,
		Op:        expr.Op,
		PropField: expr.PropField,
		IntVal:    expr.IntVal,
		Kind:      expr.Kind,
		BoolVal:   expr.BoolVal,
	})
}

// lowerRender extracts pure field summaries from a side-effect-free Render declaration.
//
// Takes renderDecl (*goast.FuncDecl) which is the component's Render function.
//
// Returns *annotator_dto.PureRenderSummary when at least one field lowered cleanly, or
// nil otherwise.
func (b *pureSummaryBuilder) lowerRender(renderDecl *goast.FuncDecl) *annotator_dto.PureRenderSummary {
	if renderDecl == nil || renderDecl.Body == nil || len(renderDecl.Body.List) == 0 || len(renderDecl.Body.List) > maxPureHelperStmts {
		return nil
	}
	if len(collectDirectReturnStmts(renderDecl.Body)) != 1 {
		return nil
	}
	lastStmt := renderDecl.Body.List[len(renderDecl.Body.List)-1]
	retStmt, isReturn := lastStmt.(*goast.ReturnStmt)
	if !isReturn || len(retStmt.Results) != renderExpectedReturnCount {
		return nil
	}
	fieldExprs, ok := extractKeyedStructFields(retStmt.Results[renderStateReturnIndex])
	if !ok || len(fieldExprs) == 0 {
		return nil
	}

	environment, ok := b.collectRenderStraightLineEnv(renderDecl, renderDecl.Body.List[:len(renderDecl.Body.List)-1])
	if !ok {
		return nil
	}

	return b.lowerResponseFields(fieldExprs, environment)
}

// collectRenderStraightLineEnv binds straight-line local variables and constants declared
// before Render's single return statement.
//
// Takes renderDecl (*goast.FuncDecl) which declares the named results that shadow package
// constants.
// Takes stmts ([]goast.Stmt) which are the statements preceding Render's return.
//
// Returns map[string]*annotator_dto.PureValueExpr which maps local names to expressions.
// A nil entry marks an unsupported binding.
// Returns bool which is false when stmts contains control flow that is not straight-line.
func (b *pureSummaryBuilder) collectRenderStraightLineEnv(
	renderDecl *goast.FuncDecl,
	stmts []goast.Stmt,
) (map[string]*annotator_dto.PureValueExpr, bool) {
	environment := make(map[string]*annotator_dto.PureValueExpr)
	seedNamedReturnEnv(environment, renderDecl)
	for _, stmt := range stmts {
		switch typed := stmt.(type) {
		case *goast.AssignStmt:
			if !b.applyRenderAssign(typed, environment) {
				return nil, false
			}
		case *goast.DeclStmt:
			if !b.applyRenderDecl(typed.Decl, environment) {
				return nil, false
			}
		case *goast.EmptyStmt:
			continue
		default:
			return nil, false
		}
	}
	return environment, true
}

// lowerResponseFields lowers every eligible Response struct field in sorted name order
// under a strict shared node cap.
//
// Takes fieldExprs (map[string]goast.Expr) which maps field names to AST expressions.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds Render's local
// bindings.
//
// Returns *annotator_dto.PureRenderSummary holding the lowered fields, or nil when none
// lowered.
func (b *pureSummaryBuilder) lowerResponseFields(
	fieldExprs map[string]goast.Expr,
	environment map[string]*annotator_dto.PureValueExpr,
) *annotator_dto.PureRenderSummary {
	sortedNames := slices.Sorted(maps.Keys(fieldExprs))
	fields := make([]annotator_dto.PureRenderField, 0, len(sortedNames))
	committedNodes := 0

	for _, name := range sortedNames {
		remaining := maxPureSummaryNodes - committedNodes
		if remaining <= 0 {
			break
		}
		b.nodeBudget = remaining
		expr, ok := b.lowerExpr(fieldExprs[name], environment, 0)
		if !ok || expr == nil {
			continue
		}
		nodesUsed := countPureExprNodes(expr)
		if committedNodes+nodesUsed > maxPureSummaryNodes {
			continue
		}
		committedNodes += nodesUsed
		fields = append(fields, annotator_dto.PureRenderField{
			Name: name,
			Expr: expr,
		})
	}
	if len(fields) == 0 {
		return nil
	}
	return &annotator_dto.PureRenderSummary{Fields: fields}
}

// lowerExpr lowers a single Go expression into a PureValueExpr when syntactically pure.
//
// Takes expr (goast.Expr) which is the expression to lower.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds active local
// bindings.
// Takes depth (int) which tracks local helper call depth.
//
// Returns *annotator_dto.PureValueExpr which is the lowered node.
// Returns bool which is false when expr uses unsupported constructs or exceeds budget.
func (b *pureSummaryBuilder) lowerExpr(
	expr goast.Expr,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	switch typed := unwrapParens(expr).(type) {
	case *goast.BasicLit:
		return b.lowerBasicLit(typed)
	case *goast.Ident:
		return b.lowerIdent(typed.Name, environment, depth)
	case *goast.SelectorExpr:
		return b.lowerSelectorExpr(typed, environment, depth)
	case *goast.UnaryExpr:
		return b.lowerUnaryExpr(typed, environment, depth)
	case *goast.BinaryExpr:
		return b.lowerBinaryExpr(typed, environment, depth)
	case *goast.CallExpr:
		return b.lowerCallExpr(typed, environment, depth)
	default:
		return nil, false
	}
}

// lowerBasicLit lowers string and signed integer literals.
//
// Takes lit (*goast.BasicLit) which is the literal node.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerBasicLit(lit *goast.BasicLit) (*annotator_dto.PureValueExpr, bool) {
	switch lit.Kind {
	case token.STRING:
		unquoted, err := strconv.Unquote(lit.Value)
		if err != nil {
			return nil, false
		}
		return b.allocNode(pureStringLitExpr(unquoted))
	case token.INT:
		parsed, err := strconv.ParseInt(lit.Value, 0, 64)
		if err != nil {
			return nil, false
		}
		return b.allocNode(pureIntLitExpr(parsed))
	default:
		return nil, false
	}
}

// lowerIdent resolves an identifier from local bindings, predeclared booleans, or
// package-level constants.
//
// Takes name (string) which is the identifier name.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds local bindings.
// Takes depth (int) which tracks recursion depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerIdent(
	name string,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	if depth == 0 && b.reqParam != "" && name == b.reqParam {
		return nil, false
	}
	if value, inEnvironment := environment[name]; inEnvironment {
		if value == nil {
			return nil, false
		}
		return b.cloneExpr(value)
	}
	if depth == 0 && b.propsParam != "" && name == b.propsParam {
		return nil, false
	}
	if _, isPackageDecl := b.index.packageDecls[name]; !isPackageDecl {
		if name == pureBoolTrueName {
			return b.allocNode(pureBoolLitExpr(true))
		}
		if name == pureBoolFalseName {
			return b.allocNode(pureBoolLitExpr(false))
		}
	}
	return b.lowerPackageConst(name, depth)
}

// lowerPackageConst lowers a package-level constant by name with cycle protection.
//
// Takes name (string) which is the constant name.
// Takes depth (int) which tracks recursion depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerPackageConst(name string, depth int) (*annotator_dto.PureValueExpr, bool) {
	if depth >= maxPureHelperDepth {
		return nil, false
	}
	constExpr, isConst := b.index.packageConsts[name]
	if !isConst {
		return nil, false
	}
	constKey := "const:" + name
	if b.visiting[constKey] {
		return nil, false
	}
	b.visiting[constKey] = true
	defer delete(b.visiting, constKey)
	return b.lowerExpr(constExpr, nil, depth+1)
}

// lowerSelectorExpr lowers direct props.<Field> reads at Render's top level.
//
// Takes sel (*goast.SelectorExpr) which is the selector expression.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which tracks shadowed
// locals.
// Takes depth (int) which must be zero for Render's props parameter to be in scope.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerSelectorExpr(
	sel *goast.SelectorExpr,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	if depth != 0 || b.propsParam == "" || sel.Sel == nil || sel.Sel.Name == "" {
		return nil, false
	}
	ident, ok := unwrapParens(sel.X).(*goast.Ident)
	if !ok || ident.Name != b.propsParam {
		return nil, false
	}
	if _, shadowed := environment[b.propsParam]; shadowed {
		return nil, false
	}
	return b.allocNode(purePropFieldExpr(sel.Sel.Name))
}

// lowerUnaryExpr lowers ! and - unary expressions.
//
// Takes expr (*goast.UnaryExpr) which is the unary expression.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds active
// bindings.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerUnaryExpr(
	expr *goast.UnaryExpr,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	op, allowed := pureUnaryOpString(expr.Op)
	if !allowed {
		return nil, false
	}
	operand, ok := b.lowerExpr(expr.X, environment, depth)
	if !ok {
		return nil, false
	}
	return b.allocNode(annotator_dto.PureValueExpr{
		Left:      operand,
		Right:     nil,
		Cond:      nil,
		Then:      nil,
		Else:      nil,
		StringVal: "",
		Op:        op,
		PropField: "",
		IntVal:    0,
		Kind:      annotator_dto.PureExprUnary,
		BoolVal:   false,
	})
}

// lowerBinaryExpr lowers allowlisted pure binary expressions.
//
// Takes expr (*goast.BinaryExpr) which is the binary expression.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds active
// bindings.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerBinaryExpr(
	expr *goast.BinaryExpr,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	op, allowed := pureBinaryOpString(expr.Op)
	if !allowed {
		return nil, false
	}
	left, ok := b.lowerExpr(expr.X, environment, depth)
	if !ok {
		return nil, false
	}
	right, ok := b.lowerExpr(expr.Y, environment, depth)
	if !ok {
		return nil, false
	}
	return b.allocNode(pureBinaryExpr(op, left, right))
}

// lowerCallExpr symbolically inlines a pure non-recursive local helper call.
//
// Takes call (*goast.CallExpr) which is the call expression.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds caller
// bindings.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerCallExpr(
	call *goast.CallExpr,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	if depth >= maxPureHelperDepth || call.Ellipsis.IsValid() {
		return nil, false
	}
	ident, ok := unwrapParens(call.Fun).(*goast.Ident)
	if !ok {
		return nil, false
	}
	if _, shadowed := environment[ident.Name]; shadowed {
		return nil, false
	}
	if b.visiting[ident.Name] {
		return nil, false
	}
	helperDecl, isLocal := b.index.localFuncs[ident.Name]
	if !isLocal || !isEligiblePureHelper(helperDecl) {
		return nil, false
	}
	helperEnvironment, ok := b.bindHelperParams(helperDecl.Type.Params, call.Args, environment, depth)
	if !ok {
		return nil, false
	}
	b.visiting[ident.Name] = true
	defer delete(b.visiting, ident.Name)
	return b.lowerStmtsToPureExpr(helperDecl.Body.List, helperEnvironment, depth+1)
}

// bindHelperParams lowers call arguments and maps them to a helper's parameter names.
//
// Takes params (*goast.FieldList) which declares the helper's parameters.
// Takes args ([]goast.Expr) which are the call-site argument expressions.
// Takes callerEnvironment (map[string]*annotator_dto.PureValueExpr) which holds caller
// bindings.
// Takes depth (int) which tracks helper call depth.
//
// Returns map[string]*annotator_dto.PureValueExpr which maps parameters to arguments.
// Returns bool which is false when arity mismatches, a param is variadic, or an argument
// cannot be lowered.
func (b *pureSummaryBuilder) bindHelperParams(
	params *goast.FieldList,
	args []goast.Expr,
	callerEnvironment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (map[string]*annotator_dto.PureValueExpr, bool) {
	paramNames, ok := extractNonVariadicParamNames(params)
	if !ok || len(paramNames) != len(args) {
		return nil, false
	}
	helperEnvironment := make(map[string]*annotator_dto.PureValueExpr, len(paramNames))
	for index, paramName := range paramNames {
		argValue, lowered := b.lowerExpr(args[index], callerEnvironment, depth)
		if !lowered {
			return nil, false
		}
		if paramName != "" && paramName != sideEffectImportName {
			helperEnvironment[paramName] = argValue
		}
	}
	return helperEnvironment, true
}

// lowerStmtsToPureExpr lowers a helper statement sequence into a single PureValueExpr.
//
// Takes stmts ([]goast.Stmt) which are the remaining statements in the block.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds active
// bindings.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerStmtsToPureExpr(
	stmts []goast.Stmt,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	if len(stmts) == 0 {
		return nil, false
	}
	switch typed := stmts[0].(type) {
	case *goast.ReturnStmt:
		if len(typed.Results) != 1 {
			return nil, false
		}
		return b.lowerExpr(typed.Results[0], environment, depth)
	case *goast.AssignStmt:
		return b.lowerHelperAssign(typed, stmts[1:], environment, depth)
	case *goast.DeclStmt:
		return b.lowerHelperDecl(typed.Decl, stmts[1:], environment, depth)
	case *goast.IfStmt:
		return b.lowerHelperIf(typed, stmts[1:], environment, depth)
	case *goast.SwitchStmt:
		return b.lowerHelperSwitch(typed, stmts[1:], environment, depth)
	case *goast.EmptyStmt:
		return b.lowerStmtsToPureExpr(stmts[1:], environment, depth)
	default:
		return nil, false
	}
}

// lowerHelperIf lowers an if/else statement inside a helper into a PureExprIf chain.
//
// Takes stmt (*goast.IfStmt) which is the if statement.
// Takes rest ([]goast.Stmt) which are the statements following stmt.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds active
// bindings.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerHelperIf(
	stmt *goast.IfStmt,
	rest []goast.Stmt,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	if stmt.Init != nil || stmt.Body == nil {
		return nil, false
	}
	condExpr, ok := b.lowerExpr(stmt.Cond, environment, depth)
	if !ok {
		return nil, false
	}
	if varName, rhs, isSingleAssign := extractSingleVarAssign(stmt.Body.List); isSingleAssign && stmt.Else == nil {
		return b.lowerHelperConditionalAssign(condExpr, varName, rhs, rest, environment, depth)
	}
	thenExpr, ok := b.lowerStmtsToPureExpr(stmt.Body.List, environment, depth)
	if !ok {
		return nil, false
	}
	elseExpr, ok := b.lowerHelperElse(stmt.Else, rest, environment, depth)
	if !ok {
		return nil, false
	}
	return b.allocNode(pureIfExpr(condExpr, thenExpr, elseExpr))
}

// lowerHelperConditionalAssign binds the variable to a conditional expression before
// lowering the remaining statements.
//
// Takes condExpr (*annotator_dto.PureValueExpr) which is the lowered if condition.
// Takes varName (string) which is the reassigned local variable.
// Takes rhs (goast.Expr) which is the new value assigned when condExpr holds.
// Takes rest ([]goast.Stmt) which are the statements after the if.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds active
// bindings.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerHelperConditionalAssign(
	condExpr *annotator_dto.PureValueExpr,
	varName string,
	rhs goast.Expr,
	rest []goast.Stmt,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	previousValue, exists := environment[varName]
	if !exists || previousValue == nil {
		return nil, false
	}
	thenValue, ok := b.lowerExpr(rhs, environment, depth)
	if !ok {
		return nil, false
	}
	elseValue, ok := b.cloneExpr(previousValue)
	if !ok {
		return nil, false
	}
	merged, ok := b.allocNode(pureIfExpr(condExpr, thenValue, elseValue))
	if !ok {
		return nil, false
	}
	environment[varName] = merged
	result, resultOK := b.lowerStmtsToPureExpr(rest, environment, depth)
	environment[varName] = previousValue
	return result, resultOK
}

// lowerHelperElse lowers an if statement's else branch or falls through to rest.
//
// Takes elseStmt (goast.Stmt) which may be nil, a *goast.BlockStmt, or a *goast.IfStmt.
// Takes rest ([]goast.Stmt) which are the statements following the if.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds active
// bindings.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerHelperElse(
	elseStmt goast.Stmt,
	rest []goast.Stmt,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	if elseStmt == nil {
		return b.lowerStmtsToPureExpr(rest, environment, depth)
	}
	switch typed := elseStmt.(type) {
	case *goast.BlockStmt:
		return b.lowerStmtsToPureExpr(typed.List, environment, depth)
	case *goast.IfStmt:
		return b.lowerHelperIf(typed, rest, environment, depth)
	default:
		return nil, false
	}
}

// lowerHelperSwitch lowers a switch statement inside a helper into nested PureExprIf
// nodes.
//
// Takes stmt (*goast.SwitchStmt) which is the switch statement.
// Takes rest ([]goast.Stmt) which are the statements following the switch.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds active
// bindings.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerHelperSwitch(
	stmt *goast.SwitchStmt,
	rest []goast.Stmt,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	if stmt.Init != nil || stmt.Body == nil || len(stmt.Body.List) == 0 {
		return nil, false
	}
	var tagExpr *annotator_dto.PureValueExpr
	if stmt.Tag != nil {
		var ok bool
		tagExpr, ok = b.lowerExpr(stmt.Tag, environment, depth)
		if !ok {
			return nil, false
		}
	}

	clauses, defaultClause, ok := splitSwitchClauses(stmt.Body.List)
	if !ok {
		return nil, false
	}
	fallback, ok := b.lowerSwitchFallback(defaultClause, rest, environment, depth)
	if !ok {
		return nil, false
	}

	current := fallback
	for _, clause := range slices.Backward(clauses) {
		thenExpr, lowered := b.lowerStmtsToPureExpr(clause.Body, environment, depth)
		if !lowered {
			return nil, false
		}
		condExpr, condOK := b.lowerSwitchCaseCond(tagExpr, clause.List, environment, depth)
		if !condOK {
			return nil, false
		}
		next, allocOK := b.allocNode(pureIfExpr(condExpr, thenExpr, current))
		if !allocOK {
			return nil, false
		}
		current = next
	}
	return current, true
}

// lowerSwitchFallback lowers the default clause of a switch or the statements after it.
//
// Takes defaultClause (*goast.CaseClause) which may be nil.
// Takes rest ([]goast.Stmt) which are the statements after the switch.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds active
// bindings.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerSwitchFallback(
	defaultClause *goast.CaseClause,
	rest []goast.Stmt,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	if defaultClause != nil {
		return b.lowerStmtsToPureExpr(defaultClause.Body, environment, depth)
	}
	return b.lowerStmtsToPureExpr(rest, environment, depth)
}

// lowerSwitchCaseCond lowers a switch case expression list into a boolean PureValueExpr.
//
// Takes tagExpr (*annotator_dto.PureValueExpr) which is the lowered switch tag, or nil
// for a tagless switch.
// Takes items ([]goast.Expr) which are the case expressions.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds active
// bindings.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerSwitchCaseCond(
	tagExpr *annotator_dto.PureValueExpr,
	items []goast.Expr,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	if len(items) == 0 {
		return nil, false
	}
	var combined *annotator_dto.PureValueExpr
	for _, item := range items {
		cond, ok := b.lowerSingleCaseItem(tagExpr, item, environment, depth)
		if !ok {
			return nil, false
		}
		if combined == nil {
			combined = cond
			continue
		}
		joined, allocOK := b.allocNode(pureBinaryExpr("||", combined, cond))
		if !allocOK {
			return nil, false
		}
		combined = joined
	}
	return combined, true
}

// lowerSingleCaseItem lowers one expression in a switch case list.
//
// Takes tagExpr (*annotator_dto.PureValueExpr) which is the switch tag or nil.
// Takes item (goast.Expr) which is the case item expression.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds active
// bindings.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerSingleCaseItem(
	tagExpr *annotator_dto.PureValueExpr,
	item goast.Expr,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	itemExpr, ok := b.lowerExpr(item, environment, depth)
	if !ok {
		return nil, false
	}
	if tagExpr == nil {
		return itemExpr, true
	}
	tagClone, ok := b.cloneExpr(tagExpr)
	if !ok {
		return nil, false
	}
	return b.allocNode(pureBinaryExpr("==", tagClone, itemExpr))
}

// extractPureRenderSummary extracts a bounded pure-value expression summary for a
// side-effect-free component's Render Response fields.
//
// Takes file (*goast.File) which is the component's rewritten Go script AST.
// Takes purity (annotator_dto.RenderPurityFacts) which must prove Render is
// side-effect-free and non-default.
//
// Returns *annotator_dto.PureRenderSummary when at least one Response field can be
// summarised purely, or nil otherwise.
func extractPureRenderSummary(file *goast.File, purity annotator_dto.RenderPurityFacts) *annotator_dto.PureRenderSummary {
	if !purity.IsSideEffectFree || purity.IsDefaultRender || file == nil {
		return nil
	}
	renderDecl := findValidRenderDecl(file)
	if renderDecl == nil {
		return nil
	}
	index := buildFilePurityIndex(file)
	if index.hasDotImport {
		return nil
	}
	reqParam, propsParam := renderParamNames(renderDecl.Type.Params)
	builder := &pureSummaryBuilder{
		index:      index,
		visiting:   make(map[string]bool),
		reqParam:   reqParam,
		propsParam: propsParam,
		nodeBudget: maxPureSummaryNodes,
	}
	return builder.lowerRender(renderDecl)
}

// isEligiblePureHelper reports whether decl is a small, defer-free, single-return helper
// function eligible for symbolic inlining.
//
// Takes decl (*goast.FuncDecl) which is the candidate helper declaration.
//
// Returns bool which is true when decl meets structural limits.
func isEligiblePureHelper(decl *goast.FuncDecl) bool {
	if decl == nil || decl.Body == nil || decl.Type == nil {
		return false
	}
	if len(decl.Body.List) == 0 || len(decl.Body.List) > maxPureHelperStmts {
		return false
	}
	if hasDirectDeferStmt(decl.Body) {
		return false
	}
	results := inspectRenderReturnSlots(decl.Type.Results)
	return results.totalCount == 1 && !results.hasAnyNamed
}

// extractNonVariadicParamNames returns the ordered parameter names of a helper function,
// rejecting variadic parameters.
//
// Takes params (*goast.FieldList) which may be nil.
//
// Returns []string which lists parameter names in declaration order.
// Returns bool which is false when any parameter is variadic.
func extractNonVariadicParamNames(params *goast.FieldList) ([]string, bool) {
	if params == nil {
		return nil, true
	}
	var names []string
	for _, field := range params.List {
		if _, isVariadic := field.Type.(*goast.Ellipsis); isVariadic {
			return nil, false
		}
		if len(field.Names) == 0 {
			names = append(names, "")
			continue
		}
		for _, ident := range field.Names {
			names = append(names, ident.Name)
		}
	}
	return names, true
}

// splitSwitchClauses separates non-default case clauses from the optional default clause.
//
// Takes list ([]goast.Stmt) which is a switch body's statement list.
//
// Returns []*goast.CaseClause which are the non-default clauses in source order.
// Returns *goast.CaseClause which is the default clause, or nil when absent.
// Returns bool which is false when any element is malformed or multiple defaults exist.
func splitSwitchClauses(list []goast.Stmt) ([]*goast.CaseClause, *goast.CaseClause, bool) {
	clauses := make([]*goast.CaseClause, 0, len(list))
	var defaultClause *goast.CaseClause
	for _, stmt := range list {
		clause, ok := stmt.(*goast.CaseClause)
		if !ok {
			return nil, nil, false
		}
		if len(clause.List) == 0 {
			if defaultClause != nil {
				return nil, nil, false
			}
			defaultClause = clause
			continue
		}
		clauses = append(clauses, clause)
	}
	return clauses, defaultClause, true
}

// extractSingleVarAssign checks whether stmts is a single `name = rhs` assignment.
//
// Takes stmts ([]goast.Stmt) which is an if-body statement list.
//
// Returns name (string) which is the assigned identifier.
// Returns rhs (goast.Expr) which is the assigned expression.
// Returns ok (bool) which is true when stmts matches a single simple assignment.
func extractSingleVarAssign(stmts []goast.Stmt) (name string, rhs goast.Expr, ok bool) {
	if len(stmts) != 1 {
		return "", nil, false
	}
	assign, isAssign := stmts[0].(*goast.AssignStmt)
	if !isAssign || assign.Tok != token.ASSIGN || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
		return "", nil, false
	}
	ident, isIdent := unwrapParens(assign.Lhs[0]).(*goast.Ident)
	if !isIdent || ident.Name == "" || ident.Name == sideEffectImportName {
		return "", nil, false
	}
	return ident.Name, assign.Rhs[0], true
}

// seedNamedReturnEnv inserts nil entries into environment for every non-blank named
// return parameter of renderDecl so they cannot fall through to package constants.
//
// Takes environment (map[string]*annotator_dto.PureValueExpr) which receives the unknown
// entries.
// Takes renderDecl (*goast.FuncDecl) which may be nil.
func seedNamedReturnEnv(environment map[string]*annotator_dto.PureValueExpr, renderDecl *goast.FuncDecl) {
	if renderDecl == nil || renderDecl.Type == nil || renderDecl.Type.Results == nil {
		return
	}
	for _, field := range renderDecl.Type.Results.List {
		for _, ident := range field.Names {
			if ident.Name != "" && ident.Name != sideEffectImportName {
				environment[ident.Name] = nil
			}
		}
	}
}

// invalidateEnvRoot marks the root identifier of expr as unlowerable in environment.
//
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds local bindings.
// Takes expr (goast.Expr) which is an assignment LHS expression.
func invalidateEnvRoot(environment map[string]*annotator_dto.PureValueExpr, expr goast.Expr) {
	if root := exprRootIdentName(expr); root != "" && root != sideEffectImportName {
		environment[root] = nil
	}
}

// countPureExprNodes counts the total PureValueExpr nodes in an expression tree.
//
// Takes expr (*annotator_dto.PureValueExpr) which may be nil.
//
// Returns int which is the node count.
func countPureExprNodes(expr *annotator_dto.PureValueExpr) int {
	if expr == nil {
		return 0
	}
	return 1 +
		countPureExprNodes(expr.Left) +
		countPureExprNodes(expr.Right) +
		countPureExprNodes(expr.Cond) +
		countPureExprNodes(expr.Then) +
		countPureExprNodes(expr.Else)
}

// pureStringLitExpr builds a PureExprStringLit node.
//
// Takes value (string) which is the string literal value.
//
// Returns annotator_dto.PureValueExpr representing value.
func pureStringLitExpr(value string) annotator_dto.PureValueExpr {
	return annotator_dto.PureValueExpr{
		Left:      nil,
		Right:     nil,
		Cond:      nil,
		Then:      nil,
		Else:      nil,
		StringVal: value,
		Op:        "",
		PropField: "",
		IntVal:    0,
		Kind:      annotator_dto.PureExprStringLit,
		BoolVal:   false,
	}
}

// pureIntLitExpr builds a PureExprIntLit node.
//
// Takes value (int64) which is the integer literal value.
//
// Returns annotator_dto.PureValueExpr representing value.
func pureIntLitExpr(value int64) annotator_dto.PureValueExpr {
	return annotator_dto.PureValueExpr{
		Left:      nil,
		Right:     nil,
		Cond:      nil,
		Then:      nil,
		Else:      nil,
		StringVal: "",
		Op:        "",
		PropField: "",
		IntVal:    value,
		Kind:      annotator_dto.PureExprIntLit,
		BoolVal:   false,
	}
}

// pureBoolLitExpr builds a PureExprBoolLit node.
//
// Takes value (bool) which is the boolean literal value.
//
// Returns annotator_dto.PureValueExpr representing value.
func pureBoolLitExpr(value bool) annotator_dto.PureValueExpr {
	return annotator_dto.PureValueExpr{
		Left:      nil,
		Right:     nil,
		Cond:      nil,
		Then:      nil,
		Else:      nil,
		StringVal: "",
		Op:        "",
		PropField: "",
		IntVal:    0,
		Kind:      annotator_dto.PureExprBoolLit,
		BoolVal:   value,
	}
}

// purePropFieldExpr builds a PureExprPropField node.
//
// Takes fieldName (string) which is the field read from props.
//
// Returns annotator_dto.PureValueExpr representing props.<fieldName>.
func purePropFieldExpr(fieldName string) annotator_dto.PureValueExpr {
	return annotator_dto.PureValueExpr{
		Left:      nil,
		Right:     nil,
		Cond:      nil,
		Then:      nil,
		Else:      nil,
		StringVal: "",
		Op:        "",
		PropField: fieldName,
		IntVal:    0,
		Kind:      annotator_dto.PureExprPropField,
		BoolVal:   false,
	}
}

// pureBinaryExpr builds a PureExprBinary node.
//
// Takes op (string) which is the operator token.
// Takes left (*annotator_dto.PureValueExpr) which is the left operand.
// Takes right (*annotator_dto.PureValueExpr) which is the right operand.
//
// Returns annotator_dto.PureValueExpr representing left op right.
func pureBinaryExpr(op string, left, right *annotator_dto.PureValueExpr) annotator_dto.PureValueExpr {
	return annotator_dto.PureValueExpr{
		Left:      left,
		Right:     right,
		Cond:      nil,
		Then:      nil,
		Else:      nil,
		StringVal: "",
		Op:        op,
		PropField: "",
		IntVal:    0,
		Kind:      annotator_dto.PureExprBinary,
		BoolVal:   false,
	}
}

// pureUnaryOpString returns the operator string for an allowed unary token.
//
// Takes operatorToken (token.Token) which is the unary operator token.
//
// Returns string which holds the operator text or is empty for an unsupported token.
// Returns bool which reports whether the token is supported.
func pureUnaryOpString(operatorToken token.Token) (string, bool) {
	switch operatorToken {
	case token.NOT:
		return "!", true
	case token.SUB:
		return "-", true
	default:
		return "", false
	}
}

// pureBinaryOpString returns the operator string for an allowed binary token.
//
// Takes operatorToken (token.Token) which is the binary operator token.
//
// Returns string which holds the operator text or is empty for an unsupported token.
// Returns bool which reports whether the token is supported.
func pureBinaryOpString(operatorToken token.Token) (string, bool) {
	switch operatorToken {
	case token.EQL:
		return "==", true
	case token.NEQ:
		return "!=", true
	case token.LSS:
		return "<", true
	case token.LEQ:
		return "<=", true
	case token.GTR:
		return ">", true
	case token.GEQ:
		return ">=", true
	case token.LAND:
		return "&&", true
	case token.LOR:
		return "||", true
	case token.ADD:
		return "+", true
	default:
		return "", false
	}
}

// pureIfExpr builds a PureExprIf node.
//
// Takes cond (*annotator_dto.PureValueExpr) which is the branch condition.
// Takes thenExpr (*annotator_dto.PureValueExpr) which is the true branch.
// Takes elseExpr (*annotator_dto.PureValueExpr) which is the false branch.
//
// Returns annotator_dto.PureValueExpr which selects a branch based on cond.
func pureIfExpr(cond, thenExpr, elseExpr *annotator_dto.PureValueExpr) annotator_dto.PureValueExpr {
	return annotator_dto.PureValueExpr{
		Left:      nil,
		Right:     nil,
		Cond:      cond,
		Then:      thenExpr,
		Else:      elseExpr,
		StringVal: "",
		Op:        "",
		PropField: "",
		IntVal:    0,
		Kind:      annotator_dto.PureExprIf,
		BoolVal:   false,
	}
}
