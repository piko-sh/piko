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
	"go/token"
	"maps"
	"strconv"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// coldSVGMissFuncPrefix begins generated noinline SVG miss helper names.
	coldSVGMissFuncPrefix = annotator_dto.CodegenColdSVGMissNamePrefix

	// coldHoleFuncPrefix begins generated noinline tree-hole helper names.
	coldHoleFuncPrefix = annotator_dto.CodegenColdHoleNamePrefix

	// coldOutlineNoInlineDirective is the Go compiler directive preventing cold helpers from
	// being inlined into hot stream loops.
	coldOutlineNoInlineDirective = "//go:noinline"

	// coldOutlineSrcParamName names the src string parameter of cold SVG fallback helpers.
	coldOutlineSrcParamName = "src"

	// coldOutlineFallbackSrcParamName avoids a clash when EmitContextVarName is configured
	// as "src".
	coldOutlineFallbackSrcParamName = "_pikoSrc"

	// coldOutlineArgPrefix names typed dynamic-attribute parameters on cold SVG miss
	// helpers.
	coldOutlineArgPrefix = "_arg"

	// maxColdOutlineParams caps extra dynamic-attribute parameters passed to a cold SVG miss
	// helper before falling back to inline emission.
	maxColdOutlineParams = 8

	// maxColdOutlineASTDepth bounds AST recursion when inspecting tree-hole statements for
	// outlining safety.
	maxColdOutlineASTDepth = 128

	// coldSVGMissBaseParams counts the fixed (ec, src) parameters on a cold SVG miss helper.
	coldSVGMissBaseParams = 2

	// goTypeNameString names Go's predeclared string type identifier.
	goTypeNameString = "string"
)

// coldOutlineCollector gathers file-local //go:noinline cold helper functions created
// during one EmitStreamBody call.
type coldOutlineCollector struct {
	// decls holds generated cold helper declarations in emission order.
	decls []*goast.FuncDecl

	// svgMissCounter numbers generated _pikoColdSVGMiss<N> helpers.
	svgMissCounter int

	// holeCounter numbers generated _pikoColdHole<N> helpers.
	holeCounter int
}

// nextSVGMissName returns the next unique _pikoColdSVGMiss<N> identifier.
//
// Returns string which names the next SVG miss helper.
func (collector *coldOutlineCollector) nextSVGMissName() string {
	collector.svgMissCounter++
	return coldSVGMissFuncPrefix + strconv.Itoa(collector.svgMissCounter)
}

// nextHoleName returns the next unique _pikoColdHole<N> identifier.
//
// Returns string which names the next tree hole helper.
func (collector *coldOutlineCollector) nextHoleName() string {
	collector.holeCounter++
	return coldHoleFuncPrefix + strconv.Itoa(collector.holeCounter)
}

// appendDecl records a generated cold helper declaration.
//
// Takes decl (*goast.FuncDecl) which supplies the Go declaration.
func (collector *coldOutlineCollector) appendDecl(decl *goast.FuncDecl) {
	if decl != nil {
		collector.decls = append(collector.decls, decl)
	}
}

// asDecls returns collected helper declarations as a []goast.Decl slice.
//
// Returns []goast.Decl which contains the collected helpers in emission order.
func (collector *coldOutlineCollector) asDecls() []goast.Decl {
	if collector == nil || len(collector.decls) == 0 {
		return nil
	}
	result := make([]goast.Decl, len(collector.decls))
	for index, decl := range collector.decls {
		result[index] = decl
	}
	return result
}

// coldOutlineParam describes one typed parameter forwarded from a hot loop into a cold
// //go:noinline SVG miss helper.
type coldOutlineParam struct {
	// typeExpr is the Go parameter type declared on the helper.
	typeExpr goast.Expr

	// argExpr is the Go argument expression evaluated in the caller.
	argExpr goast.Expr

	// name is the helper parameter identifier.
	name string
}

// holeFreeVarChecker verifies that tree-hole statements reference only safe package
// qualifiers, predeclared names, local bindings, ec and arena, and contain no non-local
// control flow.
type holeFreeVarChecker struct {
	// safePackages holds known package import qualifiers allowed in SelectorExpr.
	safePackages map[string]struct{}

	// forbiddenOuterBindings holds active enclosing loop and OpLet variable names that must
	// never be treated as predeclared builtins or package qualifiers.
	forbiddenOuterBindings map[string]struct{}

	// emitCtxName is the DirectEmitContext parameter name (typically "_pikoEC").
	emitCtxName string

	// arenaName is the RenderArena parameter name (typically "arena").
	arenaName string

	// bufName is the register-cached local buffer variable name (typically "b").
	bufName string

	// depth tracks AST traversal recursion depth.
	depth int

	// loopDepth tracks enclosing for/range loops inside the island.
	loopDepth int

	// breakDepth tracks enclosing loops and switches inside the island.
	breakDepth int

	// usesArena reports whether the island references arenaName.
	usesArena bool

	// rejected reports that an unsafe free variable or control flow was found.
	rejected bool
}

// checkStmts inspects every statement in stmts sequentially under bound.
//
// Takes stmts ([]goast.Stmt) which contains the statements to inspect.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
func (checker *holeFreeVarChecker) checkStmts(stmts []goast.Stmt, bound map[string]struct{}) {
	for _, stmt := range stmts {
		if checker.rejected {
			return
		}
		checker.checkStmt(stmt, bound)
	}
}

// checkStmt inspects one Go statement for unsafe free variables or control flow.
//
// Takes stmt (goast.Stmt) which supplies the statement to inspect.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
func (checker *holeFreeVarChecker) checkStmt(stmt goast.Stmt, bound map[string]struct{}) {
	if stmt == nil || checker.rejected {
		return
	}
	if checker.depth >= maxColdOutlineASTDepth {
		checker.rejected = true
		return
	}
	checker.depth++
	defer func() { checker.depth-- }()

	switch typed := stmt.(type) {
	case *goast.EmptyStmt:
		return
	case *goast.ExprStmt:
		checker.checkExpr(typed.X, bound)
	case *goast.IncDecStmt:
		checker.checkExpr(typed.X, bound)
	case *goast.AssignStmt:
		checker.checkAssignStmt(typed, bound)
	case *goast.DeclStmt:
		checker.checkDeclStmt(typed, bound)
	case *goast.BlockStmt:
		checker.checkStmts(typed.List, cloneScopeSet(bound))
	case *goast.IfStmt:
		checker.checkIfStmt(typed, bound)
	case *goast.ForStmt:
		checker.checkForStmt(typed, bound)
	case *goast.RangeStmt:
		checker.checkRangeStmt(typed, bound)
	case *goast.SwitchStmt:
		checker.checkSwitchStmt(typed, bound)
	case *goast.CaseClause:
		checker.checkExprList(typed.List, bound)
		checker.checkStmts(typed.Body, cloneScopeSet(bound))
	case *goast.BranchStmt:
		checker.checkBranchStmt(typed)
	default:
		checker.rejected = true
	}
}

// checkAssignStmt validates assignments and records new := bindings into bound.
//
// Takes stmt (*goast.AssignStmt) which supplies the statement to inspect.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
func (checker *holeFreeVarChecker) checkAssignStmt(stmt *goast.AssignStmt, bound map[string]struct{}) {
	checker.checkExprList(stmt.Rhs, bound)
	if stmt.Tok != token.DEFINE {
		checker.checkExprList(stmt.Lhs, bound)
		return
	}
	for _, lhs := range stmt.Lhs {
		id, ok := lhs.(*goast.Ident)
		if !ok {
			checker.rejected = true
			return
		}
		if id.Name != identBlank {
			bound[id.Name] = struct{}{}
		}
	}
}

// checkDeclStmt validates local var and const declarations inside an island.
//
// Takes stmt (*goast.DeclStmt) which supplies the statement to inspect.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
func (checker *holeFreeVarChecker) checkDeclStmt(stmt *goast.DeclStmt, bound map[string]struct{}) {
	genDecl, ok := stmt.Decl.(*goast.GenDecl)
	if !ok || (genDecl.Tok != token.VAR && genDecl.Tok != token.CONST) {
		checker.rejected = true
		return
	}
	for _, spec := range genDecl.Specs {
		valueSpec, isValue := spec.(*goast.ValueSpec)
		if !isValue {
			checker.rejected = true
			return
		}
		checker.checkExpr(valueSpec.Type, bound)
		checker.checkExprList(valueSpec.Values, bound)
		for _, nameIdent := range valueSpec.Names {
			if nameIdent.Name != identBlank {
				bound[nameIdent.Name] = struct{}{}
			}
		}
	}
}

// checkBranchStmt rejects goto, fallthrough, labelled jumps, or break/continue targeting
// constructs outside the island.
//
// Takes stmt (*goast.BranchStmt) which supplies the statement to inspect.
func (checker *holeFreeVarChecker) checkBranchStmt(stmt *goast.BranchStmt) {
	if stmt.Label != nil {
		checker.rejected = true
		return
	}
	switch stmt.Tok {
	case token.BREAK:
		if checker.breakDepth == 0 {
			checker.rejected = true
		}
	case token.CONTINUE:
		if checker.loopDepth == 0 {
			checker.rejected = true
		}
	default:
		checker.rejected = true
	}
}

// checkIfStmt inspects an if statement within a fresh lexical child scope.
//
// Takes stmt (*goast.IfStmt) which supplies the statement to inspect.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
func (checker *holeFreeVarChecker) checkIfStmt(stmt *goast.IfStmt, bound map[string]struct{}) {
	childScope := cloneScopeSet(bound)
	checker.checkStmt(stmt.Init, childScope)
	checker.checkExpr(stmt.Cond, childScope)
	checker.checkStmt(stmt.Body, childScope)
	checker.checkStmt(stmt.Else, childScope)
}

// checkForStmt inspects a for loop within a fresh lexical child scope.
//
// Takes stmt (*goast.ForStmt) which supplies the statement to inspect.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
func (checker *holeFreeVarChecker) checkForStmt(stmt *goast.ForStmt, bound map[string]struct{}) {
	childScope := cloneScopeSet(bound)
	checker.checkStmt(stmt.Init, childScope)
	checker.checkExpr(stmt.Cond, childScope)
	checker.checkStmt(stmt.Post, childScope)
	checker.loopDepth++
	checker.breakDepth++
	checker.checkStmt(stmt.Body, childScope)
	checker.breakDepth--
	checker.loopDepth--
}

// checkRangeStmt inspects a range loop within a fresh lexical child scope.
//
// Takes stmt (*goast.RangeStmt) which supplies the statement to inspect.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
func (checker *holeFreeVarChecker) checkRangeStmt(stmt *goast.RangeStmt, bound map[string]struct{}) {
	checker.checkExpr(stmt.X, bound)
	childScope := cloneScopeSet(bound)
	if stmt.Tok == token.DEFINE {
		checker.bindRangeVar(stmt.Key, childScope)
		checker.bindRangeVar(stmt.Value, childScope)
	} else {
		checker.checkExpr(stmt.Key, bound)
		checker.checkExpr(stmt.Value, bound)
	}
	checker.loopDepth++
	checker.breakDepth++
	checker.checkStmt(stmt.Body, childScope)
	checker.breakDepth--
	checker.loopDepth--
}

// bindRangeVar registers a range key or value identifier into scope.
//
// Takes expr (goast.Expr) which supplies the expression to process.
// Takes scope (map[string]struct{}) which receives the range variable name.
func (checker *holeFreeVarChecker) bindRangeVar(expr goast.Expr, scope map[string]struct{}) {
	if expr == nil {
		return
	}
	id, ok := expr.(*goast.Ident)
	if !ok {
		checker.rejected = true
		return
	}
	if id.Name != identBlank {
		scope[id.Name] = struct{}{}
	}
}

// checkSwitchStmt inspects a switch statement within a fresh lexical scope.
//
// Takes stmt (*goast.SwitchStmt) which supplies the statement to inspect.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
func (checker *holeFreeVarChecker) checkSwitchStmt(stmt *goast.SwitchStmt, bound map[string]struct{}) {
	childScope := cloneScopeSet(bound)
	checker.checkStmt(stmt.Init, childScope)
	checker.checkExpr(stmt.Tag, childScope)
	checker.breakDepth++
	checker.checkStmt(stmt.Body, childScope)
	checker.breakDepth--
}

// checkExprList inspects each expression in list under bound.
//
// Takes list ([]goast.Expr) which contains the entries to inspect.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
func (checker *holeFreeVarChecker) checkExprList(list []goast.Expr, bound map[string]struct{}) {
	for _, expr := range list {
		if checker.rejected {
			return
		}
		checker.checkExpr(expr, bound)
	}
}

// checkExpr inspects one Go expression for unsafe free variables.
//
// Takes expr (goast.Expr) which supplies the expression to process.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
func (checker *holeFreeVarChecker) checkExpr(expr goast.Expr, bound map[string]struct{}) {
	if expr == nil || checker.rejected {
		return
	}
	if checker.depth >= maxColdOutlineASTDepth {
		checker.rejected = true
		return
	}
	checker.depth++
	defer func() { checker.depth-- }()

	switch typed := expr.(type) {
	case *goast.BasicLit:
		return
	case *goast.Ident:
		checker.checkIdent(typed, bound)
	case *goast.SelectorExpr:
		checker.checkSelectorExpr(typed, bound)
	case *goast.CallExpr:
		checker.checkExpr(typed.Fun, bound)
		checker.checkExprList(typed.Args, bound)
	case *goast.UnaryExpr:
		checker.checkExpr(typed.X, bound)
	case *goast.BinaryExpr:
		checker.checkExpr(typed.X, bound)
		checker.checkExpr(typed.Y, bound)
	case *goast.ParenExpr:
		checker.checkExpr(typed.X, bound)
	case *goast.StarExpr:
		checker.checkExpr(typed.X, bound)
	case *goast.IndexExpr:
		checker.checkExpr(typed.X, bound)
		checker.checkExpr(typed.Index, bound)
	case *goast.SliceExpr:
		checker.checkExpr(typed.X, bound)
		checker.checkExpr(typed.Low, bound)
		checker.checkExpr(typed.High, bound)
		checker.checkExpr(typed.Max, bound)
	case *goast.CompositeLit:
		checker.checkCompositeLit(typed, bound, false)
	default:
		checker.checkTypeOrAssertExpr(expr, bound)
	}
}

// checkTypeOrAssertExpr validates type expressions and type assertions inside tree-hole
// statements, rejecting unsupported expression kinds.
//
// Takes expr (goast.Expr) which supplies the expression to process.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
func (checker *holeFreeVarChecker) checkTypeOrAssertExpr(expr goast.Expr, bound map[string]struct{}) {
	switch typed := expr.(type) {
	case *goast.TypeAssertExpr:
		checker.checkExpr(typed.X, bound)
		checker.checkExpr(typed.Type, bound)
	case *goast.ArrayType:
		checker.checkExpr(typed.Len, bound)
		checker.checkExpr(typed.Elt, bound)
	case *goast.MapType:
		checker.checkExpr(typed.Key, bound)
		checker.checkExpr(typed.Value, bound)
	case *goast.InterfaceType:
		if typed.Methods != nil && len(typed.Methods.List) > 0 {
			checker.rejected = true
		}
	case *goast.Ellipsis:
		checker.checkExpr(typed.Elt, bound)
	default:
		checker.rejected = true
	}
}

// checkCompositeLit inspects a composite literal, distinguishing struct field keys from
// map or array index keys.
//
// Takes lit (*goast.CompositeLit) which supplies the literal to inspect.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
// Takes inferredStruct (bool) which reports whether the enclosing type implies a struct
// literal.
func (checker *holeFreeVarChecker) checkCompositeLit(
	lit *goast.CompositeLit,
	bound map[string]struct{},
	inferredStruct bool,
) {
	checker.checkExpr(lit.Type, bound)
	allowStructKeys := checker.isSafeStructCompositeType(lit.Type, inferredStruct)
	elemStructs := checker.isSafeStructElementType(lit.Type)

	for _, elt := range lit.Elts {
		if checker.rejected {
			return
		}
		if nestedLit, ok := elt.(*goast.CompositeLit); ok && nestedLit.Type == nil {
			checker.checkCompositeLit(nestedLit, bound, elemStructs)
			continue
		}
		if keyVal, ok := elt.(*goast.KeyValueExpr); ok {
			if !allowStructKeys {
				checker.checkExpr(keyVal.Key, bound)
			} else if _, isIdent := keyVal.Key.(*goast.Ident); !isIdent {
				checker.checkExpr(keyVal.Key, bound)
			}
			checker.checkExpr(keyVal.Value, bound)
			continue
		}
		checker.checkExpr(elt, bound)
	}
}

// isSafeStructCompositeType reports whether bare identifier keys in a composite literal
// of typeExpr are guaranteed to be struct field names.
//
// Takes typeExpr (goast.Expr) which supplies the type expression.
// Takes inferredStruct (bool) which reports whether the enclosing type implies a struct
// literal.
//
// Returns bool which is true when no map or slice key can be mistaken for a field name.
func (checker *holeFreeVarChecker) isSafeStructCompositeType(typeExpr goast.Expr, inferredStruct bool) bool {
	if typeExpr == nil {
		return inferredStruct
	}
	switch typed := typeExpr.(type) {
	case *goast.StructType:
		return true
	case *goast.SelectorExpr:
		pkgIdent, ok := typed.X.(*goast.Ident)
		if !ok {
			return false
		}
		if _, isForbidden := checker.forbiddenOuterBindings[pkgIdent.Name]; isForbidden {
			return false
		}
		if _, isSafePkg := checker.safePackages[pkgIdent.Name]; !isSafePkg {
			return false
		}
		return isKnownSafeStructType(pkgIdent.Name, typed.Sel.Name)
	default:
		return false
	}
}

// isSafeStructElementType reports whether typeExpr is a slice or array whose element type
// is a known struct type.
//
// Takes typeExpr (goast.Expr) which supplies the type expression.
//
// Returns bool which is true when elided element literals are known to be structs.
func (checker *holeFreeVarChecker) isSafeStructElementType(typeExpr goast.Expr) bool {
	arrayType, ok := typeExpr.(*goast.ArrayType)
	if !ok {
		return false
	}
	elt := arrayType.Elt
	if star, isStar := elt.(*goast.StarExpr); isStar {
		elt = star.X
	}
	return checker.isSafeStructCompositeType(elt, false)
}

// checkSelectorExpr validates X in X.Sel, allowing safe package qualifiers unless
// shadowed by an enclosing loop or OpLet binding.
//
// Takes sel (*goast.SelectorExpr) which selects the qualified member.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
func (checker *holeFreeVarChecker) checkSelectorExpr(sel *goast.SelectorExpr, bound map[string]struct{}) {
	if xIdent, ok := sel.X.(*goast.Ident); ok {
		if _, isBound := bound[xIdent.Name]; !isBound {
			if _, isForbidden := checker.forbiddenOuterBindings[xIdent.Name]; isForbidden {
				checker.rejected = true
				return
			}
			if _, isSafePkg := checker.safePackages[xIdent.Name]; isSafePkg {
				return
			}
		}
	}
	checker.checkExpr(sel.X, bound)
}

// checkIdent verifies that id refers only to a local binding, ec, arena or predeclared Go
// identifier, rejecting any active enclosing loop or OpLet binding.
//
// Takes id (*goast.Ident) which names the identifier to inspect.
// Takes bound (map[string]struct{}) which tracks names bound in the current scope.
func (checker *holeFreeVarChecker) checkIdent(id *goast.Ident, bound map[string]struct{}) {
	if id == nil {
		return
	}
	name := id.Name
	if _, isBound := bound[name]; isBound {
		return
	}
	if _, isForbidden := checker.forbiddenOuterBindings[name]; isForbidden {
		checker.rejected = true
		return
	}
	if name == checker.bufName {
		checker.rejected = true
		return
	}
	if name == checker.emitCtxName {
		return
	}
	if name == checker.arenaName {
		checker.usesArena = true
		return
	}
	if isPredeclaredGoIdent(name) {
		return
	}
	checker.rejected = true
}

// tryOutlineDynamicSVGMiss outlines the cold ec.SVGHole miss branch of an
// OpDynamicSVGCall into a package-level //go:noinline helper when all dynamic attribute
// values have statically known Go types.
//
// Takes srcIdent (*goast.Ident) which names the evaluated SVG source.
// Takes ref (midend_dto.StreamDynamicSVGRef) which describes the dynamic SVG reference.
//
// Returns []goast.Stmt which calls the helper.
// Returns bool which reports whether the miss was outlined.
// Returns error when the miss body cannot be emitted.
func (state *streamEmitState) tryOutlineDynamicSVGMiss(
	srcIdent *goast.Ident,
	ref midend_dto.StreamDynamicSVGRef,
) ([]goast.Stmt, bool, error) {
	collector := state.coldCollector
	if collector == nil || !canOutlineDynamicSVGAttrs(ref.DynamicAttrs) {
		return nil, false, nil
	}

	srcParamName := coldOutlineSrcParamName
	if state.emitCtxIdent.Name == srcParamName {
		srcParamName = coldOutlineFallbackSrcParamName
	}
	srcParamIdent := ident(srcParamName)

	helperBody, extraParams, callerPrereqs, err := state.buildOutlinedDynamicSVGMissBody(srcParamIdent, ref)
	if err != nil {
		return nil, false, err
	}

	helperName := collector.nextSVGMissName()
	decl, callArgs := state.buildColdSVGMissDeclAndArgs(helperName, srcParamIdent, srcIdent, extraParams, helperBody)
	collector.appendDecl(decl)

	callStmt := &goast.ExprStmt{
		X: &goast.CallExpr{Fun: ident(helperName), Args: callArgs},
	}
	missStmts := make([]goast.Stmt, 0, len(callerPrereqs)+treeHoleBarrierStmts)
	missStmts = append(missStmts, callerPrereqs...)
	missStmts = append(missStmts, state.withFlushBarrier(callStmt)...)
	return missStmts, true, nil
}

// buildOutlinedDynamicSVGMissBody constructs the helper body, forwarded dynamic-attribute
// parameters, and caller prerequisites for a cold SVG miss.
//
// Takes srcParamIdent (*goast.Ident) which names the helper's source parameter.
// Takes ref (midend_dto.StreamDynamicSVGRef) which describes the dynamic SVG reference.
//
// Returns []goast.Stmt which implements the miss handler.
// Returns []coldOutlineParam which describes the captured parameters.
// Returns []goast.Stmt which prepares the caller's arguments.
// Returns error when an attribute cannot be emitted.
func (state *streamEmitState) buildOutlinedDynamicSVGMissBody(
	srcParamIdent *goast.Ident,
	ref midend_dto.StreamDynamicSVGRef,
) ([]goast.Stmt, []coldOutlineParam, []goast.Stmt, error) {
	var srcValueExpr goast.Expr = srcParamIdent
	if state.options.Request.ModuleName != "" {
		srcValueExpr = callRuntime("ResolveModulePath", srcParamIdent, strLit(state.options.Request.ModuleName))
	}
	staticAttrElts := buildDynamicSVGMissStaticAttrs(srcValueExpr, ref)

	if len(ref.DynamicAttrs) == 0 {
		holeNode := buildDynamicSVGMissNode(&goast.CompositeLit{
			Type: &goast.ArrayType{Elt: runtimeSelector(htmlAttributeTypeName)},
			Elts: staticAttrElts,
		})
		return []goast.Stmt{state.callEmitCtx("SVGHole", holeNode)}, nil, nil, nil
	}

	var (
		extraParams   []coldOutlineParam
		callerPrereqs []goast.Stmt
	)
	attrsVar := ident(state.nextTempName())
	helperBody := make([]goast.Stmt, 0, len(ref.DynamicAttrs)*missDynamicAttrStmtsPerAttr+2)
	helperBody = append(helperBody, defineVar(attrsVar.Name, &goast.CompositeLit{
		Type: &goast.ArrayType{Elt: runtimeSelector(htmlAttributeTypeName)},
		Elts: staticAttrElts,
	}))
	for index := range ref.DynamicAttrs {
		attrStmts, err := state.emitOutlinedDynamicSVGMissAttr(
			attrsVar,
			&ref.DynamicAttrs[index],
			&extraParams,
			&callerPrereqs,
		)
		if err != nil {
			return nil, nil, nil, err
		}
		helperBody = append(helperBody, attrStmts...)
	}
	holeNode := buildDynamicSVGMissNode(attrsVar)
	helperBody = append(helperBody, state.callEmitCtx("SVGHole", holeNode))
	return helperBody, extraParams, callerPrereqs, nil
}

// buildColdSVGMissDeclAndArgs constructs the //go:noinline FuncDecl and matching caller
// argument list for an outlined dynamic SVG miss helper.
//
// Takes helperName (string) which names the generated helper.
// Takes srcParamIdent (*goast.Ident) which names the helper's source parameter.
// Takes srcIdent (*goast.Ident) which names the evaluated SVG source.
// Takes extraParams ([]coldOutlineParam) which describes additional captured parameters.
// Takes helperBody ([]goast.Stmt) which contains the generated helper statements.
//
// Returns *goast.FuncDecl which declares the helper.
// Returns []goast.Expr which supplies arguments in parameter order.
func (state *streamEmitState) buildColdSVGMissDeclAndArgs(
	helperName string,
	srcParamIdent *goast.Ident,
	srcIdent *goast.Ident,
	extraParams []coldOutlineParam,
	helperBody []goast.Stmt,
) (*goast.FuncDecl, []goast.Expr) {
	fields := make([]*goast.Field, 0, coldSVGMissBaseParams+len(extraParams))
	fields = append(fields,
		&goast.Field{
			Names: []*goast.Ident{ident(state.emitCtxIdent.Name)},
			Type:  &goast.StarExpr{X: runtimeSelector(identDirectEmitContext)},
		},
		&goast.Field{
			Names: []*goast.Ident{srcParamIdent},
			Type:  ident(goTypeNameString),
		},
	)
	callArgs := make([]goast.Expr, 0, coldSVGMissBaseParams+len(extraParams))
	callArgs = append(callArgs, state.emitCtxIdent, srcIdent)
	for _, param := range extraParams {
		fields = append(fields, &goast.Field{
			Names: []*goast.Ident{ident(param.name)},
			Type:  param.typeExpr,
		})
		callArgs = append(callArgs, param.argExpr)
	}
	return buildColdOutlineFuncDecl(helperName, fields, helperBody), callArgs
}

// emitOutlinedDynamicSVGMissAttr lowers one dynamic SVG attribute into helper body
// statements while capturing its caller-evaluated argument in params.
//
// Takes attrsVar (*goast.Ident) which names the attribute slice.
// Takes attr (*midend_dto.StreamDynamicSVGAttr) which describes the dynamic SVG
// attribute.
// Takes params (*[]coldOutlineParam) which holds the helper parameters.
// Takes prereqs (*[]goast.Stmt) which must run before the value expression.
//
// Returns []goast.Stmt which writes the attribute in the helper.
// Returns error when an attribute operation cannot be emitted.
func (state *streamEmitState) emitOutlinedDynamicSVGMissAttr(
	attrsVar *goast.Ident,
	attr *midend_dto.StreamDynamicSVGAttr,
	params *[]coldOutlineParam,
	prereqs *[]goast.Stmt,
) ([]goast.Stmt, error) {
	if attr.IsBool {
		condExpr, condPrereqs := state.emitExpr(attr.BoolExpr)
		condExpr = wrapTruthiness(condExpr, attr.BoolAnnotation)
		*prereqs = append(*prereqs, condPrereqs...)

		paramName := coldOutlineArgPrefix + strconv.Itoa(len(*params))
		*params = append(*params, coldOutlineParam{
			typeExpr: ident("bool"),
			argExpr:  condExpr,
			name:     paramName,
		})
		return []goast.Stmt{
			&goast.IfStmt{
				Cond: ident(paramName),
				Body: &goast.BlockStmt{
					List: []goast.Stmt{appendHTMLAttributeStmt(attrsVar, attr.Name, strLit(""))},
				},
			},
		}, nil
	}

	valBufVar := ident(state.nextTempName())
	statements := make([]goast.Stmt, 0, len(attr.ValueOps)+2)
	statements = append(statements, declareByteSliceVar(valBufVar))
	for opIndex := range attr.ValueOps {
		valOp := attr.ValueOps[opIndex]
		if valOp.Kind == midend_dto.OpLiteral {
			text := sliceDynamicSVGAttrText(attr.ValueText, valOp.TextOffset, valOp.TextLength)
			if text != "" {
				statements = append(statements, appendTargetSpread(valBufVar, strLit(text)))
			}
			continue
		}
		expr, exprPrereqs := state.emitExpr(valOp.Expr)
		*prereqs = append(*prereqs, exprPrereqs...)

		paramName := coldOutlineArgPrefix + strconv.Itoa(len(*params))
		param, format, annotation := state.coldWriteExprParam(paramName, valOp, expr)
		*params = append(*params, param)
		appendStmt, err := state.buildWriteExprAppend(valBufVar, ident(paramName), format, annotation)
		if err != nil {
			return nil, err
		}
		statements = append(statements, appendStmt)
	}
	return append(statements, appendHTMLAttributeStmt(attrsVar, attr.Name, castToType(goTypeNameString, valBufVar))), nil
}

// tryOutlineTreeHole outlines a multi-statement OpTreeHole island builder into a
// package-level //go:noinline helper when its only free variables are ec and arena.
//
// Takes prepStmts ([]goast.Stmt) which prepares the node slice.
// Takes nodesCall (goast.Stmt) which renders the prepared nodes.
//
// Returns []goast.Stmt which calls the outlined helper.
// Returns bool which reports whether the hole was outlined.
func (state *streamEmitState) tryOutlineTreeHole(
	prepStmts []goast.Stmt,
	nodesCall goast.Stmt,
) ([]goast.Stmt, bool) {
	collector := state.coldCollector
	if collector == nil || len(prepStmts) == 0 {
		return nil, false
	}

	islandStmts := make([]goast.Stmt, 0, len(prepStmts)+1)
	islandStmts = append(islandStmts, prepStmts...)
	islandStmts = append(islandStmts, nodesCall)

	usesArena, ok := state.canOutlineHoleStatements(islandStmts)
	if !ok {
		return nil, false
	}
	if usesArena && state.emitCtxIdent.Name == state.arenaIdent.Name {
		return nil, false
	}

	helperName := collector.nextHoleName()
	fields := []*goast.Field{
		{
			Names: []*goast.Ident{ident(state.emitCtxIdent.Name)},
			Type:  &goast.StarExpr{X: runtimeSelector(identDirectEmitContext)},
		},
	}
	callArgs := []goast.Expr{state.emitCtxIdent}
	if usesArena {
		fields = append(fields, &goast.Field{
			Names: []*goast.Ident{ident(state.arenaIdent.Name)},
			Type:  &goast.StarExpr{X: runtimeSelector("RenderArena")},
		})
		callArgs = append(callArgs, state.arenaIdent)
	}

	collector.appendDecl(buildColdOutlineFuncDecl(helperName, fields, islandStmts))

	callStmt := &goast.ExprStmt{
		X: &goast.CallExpr{Fun: ident(helperName), Args: callArgs},
	}
	return state.withFlushBarrier(callStmt), true
}

// canOutlineHoleStatements checks whether statements can safely move into a file-local
// helper taking only ec (and optionally arena).
//
// Takes statements ([]goast.Stmt) which contains the statements to process.
//
// Returns usesArena (bool) which reports whether the statements reference the arena.
// Returns ok (bool) which reports whether the statements can move into a helper.
func (state *streamEmitState) canOutlineHoleStatements(statements []goast.Stmt) (usesArena bool, ok bool) {
	checker := holeFreeVarChecker{
		safePackages:           state.collectSafeHolePackages(),
		forbiddenOuterBindings: state.collectOuterBindings(),
		emitCtxName:            state.emitCtxIdent.Name,
		arenaName:              state.arenaIdent.Name,
		bufName:                state.bufIdent.Name,
		depth:                  0,
		loopDepth:              0,
		breakDepth:             0,
		usesArena:              false,
		rejected:               false,
	}
	checker.checkStmts(statements, make(map[string]struct{}))
	return checker.usesArena, !checker.rejected
}

// collectSafeHolePackages builds the set of known import qualifiers allowed on
// SelectorExpr.X inside an outlined tree-hole helper, excluding any names declared in
// BuildAST's prelude.
//
// Returns map[string]struct{} which contains unshadowed package names available inside
// the helper.
func (state *streamEmitState) collectSafeHolePackages() map[string]struct{} {
	packages := map[string]struct{}{
		runtimePackageQualifier: {},
		facadePackageQualifier:  {},
	}
	for _, qualifier := range state.requiredImports {
		if qualifier != "" {
			packages[qualifier] = struct{}{}
		}
	}
	if state.options != nil {
		for _, preludeName := range collectPreludeDeclaredNames(state.options.Prelude) {
			delete(packages, preludeName)
		}
	}
	return packages
}

// isKnownSafeStructType reports whether pkgName.typeName is a known runtime or facade
// struct type whose composite literal keys are always field names.
//
// Takes pkgName (string) which names the Go package.
// Takes typeName (string) which names the Go type.
//
// Returns bool which is true for a type in the known list.
func isKnownSafeStructType(pkgName, typeName string) bool {
	switch pkgName {
	case runtimePackageQualifier:
		switch typeName {
		case "TemplateNode", "HTMLAttribute", "ActionArgument", "SVGSymbolRef",
			"RuntimeAnnotation", "RuntimeDiagnostic", "InternalMetadata", "Location", "Range":
			return true
		}
	case facadePackageQualifier:
		switch typeName {
		case "NoProps", "Metadata", "CachePolicy", "RequestData":
			return true
		}
	}
	return false
}

// isColdOutlineHelperName reports whether name is a generated file-local cold helper
// identifier that must never be captured into pikoBodyState.
//
// Takes name (string) which supplies the Go name.
//
// Returns bool which is true when capture must skip the name.
func isColdOutlineHelperName(name string) bool {
	return strings.HasPrefix(name, coldSVGMissFuncPrefix) || strings.HasPrefix(name, coldHoleFuncPrefix)
}

// buildColdOutlineFuncDecl constructs a package-level //go:noinline function declaration.
//
// Takes name (string) which supplies the Go name.
// Takes params ([]*goast.Field) which holds the helper parameters.
// Takes body ([]goast.Stmt) which holds the body to process.
//
// Returns *goast.FuncDecl which declares the non-inlineable helper.
func buildColdOutlineFuncDecl(
	name string,
	params []*goast.Field,
	body []goast.Stmt,
) *goast.FuncDecl {
	return &goast.FuncDecl{
		Doc:  noInlineDocGroup(),
		Name: ident(name),
		Type: &goast.FuncType{
			Params: &goast.FieldList{List: params},
		},
		Body: &goast.BlockStmt{List: body},
	}
}

// noInlineDocGroup constructs the //go:noinline compiler directive comment attached
// directly above a cold helper function declaration.
//
// Returns *goast.CommentGroup which contains the compiler directive disabling inlining.
func noInlineDocGroup() *goast.CommentGroup {
	return &goast.CommentGroup{
		List: []*goast.Comment{
			{
				Slash: token.NoPos,
				Text:  coldOutlineNoInlineDirective,
			},
		},
	}
}

// canOutlineDynamicSVGAttrs reports whether every dynamic attribute in attrs can be
// passed into a typed cold SVG miss helper within maxColdOutlineParams.
//
// Takes attrs ([]midend_dto.StreamDynamicSVGAttr) which contains the attributes to
// inspect.
//
// Returns bool which is false when any attribute has to stay inline.
func canOutlineDynamicSVGAttrs(attrs []midend_dto.StreamDynamicSVGAttr) bool {
	paramCount := 0
	for index := range attrs {
		attrParams, ok := countDynamicSVGAttrParams(&attrs[index])
		if !ok {
			return false
		}
		paramCount += attrParams
		if paramCount > maxColdOutlineParams {
			return false
		}
	}
	return true
}

// countDynamicSVGAttrParams counts forwarded parameters needed for one dynamic attribute,
// returning false if any value op cannot be typed statically.
//
// Takes attr (*midend_dto.StreamDynamicSVGAttr) which describes the dynamic SVG
// attribute.
//
// Returns int which counts required parameters.
// Returns bool which reports whether every parameter type is known.
func countDynamicSVGAttrParams(attr *midend_dto.StreamDynamicSVGAttr) (int, bool) {
	if attr.IsBool {
		return 1, true
	}
	paramCount := 0
	for opIndex := range attr.ValueOps {
		valOp := attr.ValueOps[opIndex]
		if valOp.Kind == midend_dto.OpLiteral {
			continue
		}
		if valOp.Kind != midend_dto.OpWriteExpr || coldParamTypeForWriteExpr(valOp.Format, valOp.ExprAnnotation) == nil {
			return 0, false
		}
		paramCount++
	}
	return paramCount, true
}

// coldParamTypeForWriteExpr returns the Go parameter type used to forward one OpWriteExpr
// value into a cold SVG miss helper, or nil when unsupported.
//
// Takes format (midend_dto.StreamExprFormat) which selects the output encoding.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which describes the resolved
// expression type.
//
// Returns goast.Expr which denotes the parameter type or is nil for unsupported formats.
func coldParamTypeForWriteExpr(
	format midend_dto.StreamExprFormat,
	annotation *ast_domain.GoGeneratorAnnotation,
) goast.Expr {
	switch format {
	case midend_dto.ExprFormatEscapedString, midend_dto.ExprFormatRawString:
		if isByteSliceAnnotation(annotation) {
			return &goast.ArrayType{Elt: ident("byte")}
		}
		return ident(goTypeNameString)
	case midend_dto.ExprFormatRawBytes:
		return &goast.ArrayType{Elt: ident("byte")}
	case midend_dto.ExprFormatInt64, midend_dto.ExprFormatFNVInt64:
		return ident("int64")
	case midend_dto.ExprFormatUint64, midend_dto.ExprFormatFNVUint64:
		return ident("uint64")
	case midend_dto.ExprFormatFloat64, midend_dto.ExprFormatFNVFloat64:
		return ident("float64")
	case midend_dto.ExprFormatBool:
		return ident("bool")
	case midend_dto.ExprFormatAny, midend_dto.ExprFormatFNVAny:
		return ident(identAny)
	case midend_dto.ExprFormatFNVString:
		return ident(goTypeNameString)
	default:
		return nil
	}
}

// coldWriteExprParam selects the helper argument for a write expression.
//
// The caller converts values with resolved stringability to text before passing them to
// the helper. Other values keep their format-specific types.
//
// Takes paramName (string) which names the helper parameter.
// Takes valOp (midend_dto.StreamOp) which is the write expression operation.
// Takes expr (goast.Expr) which is the emitted expression.
//
// Returns coldOutlineParam which describes the parameter and argument.
// Returns midend_dto.StreamExprFormat which selects the helper's output format.
// Returns *ast_domain.GoGeneratorAnnotation which supplies the helper's type information.
func (state *streamEmitState) coldWriteExprParam(
	paramName string,
	valOp midend_dto.StreamOp,
	expr goast.Expr,
) (coldOutlineParam, midend_dto.StreamExprFormat, *ast_domain.GoGeneratorAnnotation) {
	if valOp.Format == midend_dto.ExprFormatAny && state.options.ValueTextEmitter != nil {
		if text, ok := state.options.ValueTextEmitter(expr, valOp.ExprAnnotation); ok {
			return coldOutlineParam{
				typeExpr: ident(goTypeNameString),
				argExpr:  text,
				name:     paramName,
			}, midend_dto.ExprFormatEscapedString, nil
		}
	}
	return coldOutlineParam{
		typeExpr: coldParamTypeForWriteExpr(valOp.Format, valOp.ExprAnnotation),
		argExpr:  coldArgExprForWriteExpr(valOp.Format, valOp.ExprAnnotation, expr),
		name:     paramName,
	}, valOp.Format, valOp.ExprAnnotation
}

// coldArgExprForWriteExpr converts expr at the cold helper call site so it matches the
// helper parameter type produced by coldParamTypeForWriteExpr.
//
// Takes format (midend_dto.StreamExprFormat) which selects the output encoding.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which describes the resolved
// expression type.
// Takes expr (goast.Expr) which supplies the expression to process.
//
// Returns goast.Expr which supplies the argument in the helper's expected type.
func coldArgExprForWriteExpr(
	format midend_dto.StreamExprFormat,
	annotation *ast_domain.GoGeneratorAnnotation,
	expr goast.Expr,
) goast.Expr {
	switch format {
	case midend_dto.ExprFormatRawString:
		if isByteSliceAnnotation(annotation) {
			return expr
		}
		return castToType(goTypeNameString, expr)
	case midend_dto.ExprFormatInt64, midend_dto.ExprFormatFNVInt64:
		return castToType("int64", expr)
	case midend_dto.ExprFormatUint64, midend_dto.ExprFormatFNVUint64:
		return castToType("uint64", expr)
	case midend_dto.ExprFormatFloat64, midend_dto.ExprFormatFNVFloat64:
		return castToType("float64", expr)
	default:
		return expr
	}
}

// isPredeclaredGoIdent reports whether name is a predeclared Go universe identifier or
// the blank identifier.
//
// Takes name (string) which supplies the Go name.
//
// Returns bool which is true when the name needs no capture.
func isPredeclaredGoIdent(name string) bool {
	switch name {
	case identBlank, identNil, "true", "false", "iota",
		"bool", "byte", "complex64", "complex128", "error",
		"float32", "float64", "int", "int8", "int16", "int32", "int64",
		"rune", goTypeNameString, "uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		identAny, "comparable",
		"append", "cap", "clear", "close", "complex", "copy", "delete",
		"imag", "len", "make", "max", "min", "new", "panic", "print", "println",
		"real", "recover":
		return true
	default:
		return false
	}
}

// cloneScopeSet returns a shallow copy of src for lexical child scope checks.
//
// Takes src (map[string]struct{}) which holds the parent scope's bindings.
//
// Returns map[string]struct{} which holds a shallow copy of the bindings.
func cloneScopeSet(src map[string]struct{}) map[string]struct{} {
	dst := make(map[string]struct{}, len(src))
	maps.Copy(dst, src)
	return dst
}
