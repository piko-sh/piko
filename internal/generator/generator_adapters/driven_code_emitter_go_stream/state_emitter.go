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
	"fmt"
	goast "go/ast"
	"go/token"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// identAny is Go's predeclared any type identifier.
	identAny = "any"

	// identBlank is Go's blank identifier.
	identBlank = "_"

	// identNil is Go's nil identifier.
	identNil = "nil"

	// identDirectEmitContext is the runtime emit context type name.
	identDirectEmitContext = "DirectEmitContext"

	// methodSetDirectBody is the TemplateAST method that registers a compiled stream body.
	methodSetDirectBody = "SetDirectBody"

	// methodWriteDirectBody is the pikoBodyState method that writes a compiled stream body
	// with captured BuildAST state.
	methodWriteDirectBody = "WriteDirectBody"

	// methodRelease is the pikoBodyState method that zeroes and returns the state to its
	// pool.
	methodRelease = "Release"

	// syncPackageName is the qualifier for sync.Pool.
	syncPackageName = "sync"

	// bodyStateRecvName is the receiver name on pikoBodyState methods.
	bodyStateRecvName = annotator_dto.CodegenBodyStateRecvVarName

	// diagnosticsVarName is the BuildAST diagnostics slice variable name.
	diagnosticsVarName = "diagnostics"

	// requestVarName is the BuildAST request parameter name.
	requestVarName = "r"

	// pageMetaVarName is the BuildAST page metadata variable name.
	pageMetaVarName = "pageMeta"

	// mainCachePolicyVarName is the BuildAST cache policy variable name.
	mainCachePolicyVarName = "mainCachePolicy"

	// propsVarName is the BuildAST props variable name.
	propsVarName = "props"

	// pageDataVarName is the BuildAST page data variable name.
	pageDataVarName = "pageData"

	// collectionDataVarName is the BuildAST collection data variable name.
	collectionDataVarName = "data"

	// noPropsTypeName is the facade NoProps type name.
	noPropsTypeName = "NoProps"

	// remarkCodeClosureRejected marks a refused allocating closure fallback.
	remarkCodeClosureRejected = "body-state-closure-rejected"

	// bodyLocalStmtsCapPerLocal estimates the statements emitted for each body-local
	// declaration (var declaration, blank assignment, and optional diagnostics defer).
	bodyLocalStmtsCapPerLocal = 3
)

// bodyCapture describes one BuildAST variable carried into pikoDirectBody via the pooled
// pikoBodyState struct.
type bodyCapture struct {
	// typeExpr is the Go type expression of the captured variable.
	typeExpr goast.Expr

	// name is the variable and struct field name.
	name string
}

// bodyStatePlan describes how the direct render body receives captured variables.
type bodyStatePlan struct {
	// statements are the body statements of pikoDirectBody.
	statements []goast.Stmt

	// captures are BuildAST variables copied into pooled pikoBodyState.
	captures []bodyCapture

	// locals are body-local declarations such as diagnostics.
	locals []bodyCapture
}

// bodyIdentCollector walks emitted stream body statements with lexical scoping so free
// variable reads are separated from inner-block declarations.
type bodyIdentCollector struct {
	// freeUsed records identifiers referenced without an enclosing body binding.
	freeUsed map[string]bool

	// topDeclared records identifiers declared directly in the top-level body block.
	topDeclared map[string]bool

	// scopes is the stack of lexical block scopes from outermost to innermost.
	scopes []map[string]struct{}
}

// pushScope opens a new lexical block scope.
func (collector *bodyIdentCollector) pushScope() {
	collector.scopes = append(collector.scopes, make(map[string]struct{}))
}

// popScope closes the innermost lexical block scope.
func (collector *bodyIdentCollector) popScope() {
	if len(collector.scopes) > 0 {
		collector.scopes = collector.scopes[:len(collector.scopes)-1]
	}
}

// bind records name in the current lexical scope and marks topDeclared when declared at
// top level.
//
// Takes name (string) which supplies the Go name.
// Takes isTopLevel (bool) which reports whether the statement belongs to the outermost
// body scope.
func (collector *bodyIdentCollector) bind(name string, isTopLevel bool) {
	if name == "" || name == identBlank {
		return
	}
	if len(collector.scopes) > 0 {
		collector.scopes[len(collector.scopes)-1][name] = struct{}{}
	}
	if isTopLevel {
		collector.topDeclared[name] = true
	}
}

// isBound reports whether name is declared in any active lexical scope.
//
// Takes name (string) which supplies the Go name.
//
// Returns bool which is true when a local declaration shadows the name.
func (collector *bodyIdentCollector) isBound(name string) bool {
	for _, scope := range slices.Backward(collector.scopes) {
		if _, exists := scope[name]; exists {
			return true
		}
	}
	return false
}

// walkStmts walks statements in order, binding top-level declarations when isTopLevel is
// true.
//
// Takes statements ([]goast.Stmt) which contains the statements to process.
// Takes isTopLevel (bool) which reports whether the statement belongs to the outermost
// body scope.
func (collector *bodyIdentCollector) walkStmts(statements []goast.Stmt, isTopLevel bool) {
	for _, statement := range statements {
		collector.walkStmt(statement, isTopLevel)
	}
}

// walkStmt walks one Go statement respecting Go's lexical block scoping rules.
//
// Takes statement (goast.Stmt) which supplies the statement to inspect.
// Takes isTopLevel (bool) which reports whether the statement belongs to the outermost
// body scope.
func (collector *bodyIdentCollector) walkStmt(statement goast.Stmt, isTopLevel bool) {
	if statement == nil {
		return
	}
	switch typed := statement.(type) {
	case *goast.AssignStmt:
		collector.walkAssignStmt(typed, isTopLevel)
	case *goast.DeclStmt:
		collector.walkDeclStmt(typed, isTopLevel)
	case *goast.LabeledStmt:
		collector.walkStmt(typed.Stmt, isTopLevel)
	case *goast.ExprStmt:
		collector.walkExpr(typed.X)
	case *goast.IncDecStmt:
		collector.walkExpr(typed.X)
	case *goast.SendStmt:
		collector.walkExpr(typed.Chan)
		collector.walkExpr(typed.Value)
	case *goast.ReturnStmt:
		for _, result := range typed.Results {
			collector.walkExpr(result)
		}
	case *goast.DeferStmt:
		collector.walkExpr(typed.Call)
	case *goast.GoStmt:
		collector.walkExpr(typed.Call)
	case *goast.BranchStmt, *goast.EmptyStmt:
	default:
		collector.walkControlFlowStmt(statement)
	}
}

// walkControlFlowStmt walks block and branching statements that introduce lexical scopes.
//
// Takes statement (goast.Stmt) which supplies the statement to inspect.
func (collector *bodyIdentCollector) walkControlFlowStmt(statement goast.Stmt) {
	switch typed := statement.(type) {
	case *goast.BlockStmt:
		collector.pushScope()
		collector.walkStmts(typed.List, false)
		collector.popScope()
	case *goast.RangeStmt:
		collector.walkRangeStmt(typed)
	case *goast.ForStmt:
		collector.pushScope()
		collector.walkStmt(typed.Init, false)
		collector.walkExpr(typed.Cond)
		collector.walkStmt(typed.Post, false)
		if typed.Body != nil {
			collector.walkStmts(typed.Body.List, false)
		}
		collector.popScope()
	case *goast.IfStmt:
		collector.pushScope()
		collector.walkStmt(typed.Init, false)
		collector.walkExpr(typed.Cond)
		collector.walkStmt(typed.Body, false)
		collector.walkStmt(typed.Else, false)
		collector.popScope()
	case *goast.SwitchStmt:
		collector.pushScope()
		collector.walkStmt(typed.Init, false)
		collector.walkExpr(typed.Tag)
		collector.walkCaseClauses(typed.Body)
		collector.popScope()
	case *goast.TypeSwitchStmt:
		collector.pushScope()
		collector.walkStmt(typed.Init, false)
		collector.walkStmt(typed.Assign, false)
		collector.walkCaseClauses(typed.Body)
		collector.popScope()
	case *goast.SelectStmt:
		collector.walkCommClauses(typed.Body)
	}
}

// walkAssignStmt evaluates RHS before binding LHS identifiers for :=.
//
// Takes stmt (*goast.AssignStmt) which supplies the statement to inspect.
// Takes isTopLevel (bool) which reports whether the statement belongs to the outermost
// body scope.
func (collector *bodyIdentCollector) walkAssignStmt(stmt *goast.AssignStmt, isTopLevel bool) {
	for _, rhs := range stmt.Rhs {
		collector.walkExpr(rhs)
	}
	if stmt.Tok == token.DEFINE {
		for _, lhs := range stmt.Lhs {
			if id, ok := lhs.(*goast.Ident); ok {
				collector.bind(id.Name, isTopLevel)
			} else {
				collector.walkExpr(lhs)
			}
		}
		return
	}
	for _, lhs := range stmt.Lhs {
		collector.walkExpr(lhs)
	}
}

// walkDeclStmt walks var/const/type declarations inside a statement list.
//
// Takes stmt (*goast.DeclStmt) which supplies the statement to inspect.
// Takes isTopLevel (bool) which reports whether the statement belongs to the outermost
// body scope.
func (collector *bodyIdentCollector) walkDeclStmt(stmt *goast.DeclStmt, isTopLevel bool) {
	genDecl, ok := stmt.Decl.(*goast.GenDecl)
	if !ok {
		return
	}
	for _, spec := range genDecl.Specs {
		switch typed := spec.(type) {
		case *goast.ValueSpec:
			collector.walkExpr(typed.Type)
			for _, value := range typed.Values {
				collector.walkExpr(value)
			}
			for _, id := range typed.Names {
				collector.bind(id.Name, isTopLevel)
			}
		case *goast.TypeSpec:
			collector.walkExpr(typed.Type)
			collector.bind(typed.Name.Name, isTopLevel)
		}
	}
}

// walkRangeStmt walks X in the enclosing scope before binding Key/Value in the loop
// scope.
//
// Takes stmt (*goast.RangeStmt) which supplies the statement to inspect.
func (collector *bodyIdentCollector) walkRangeStmt(stmt *goast.RangeStmt) {
	collector.walkExpr(stmt.X)
	collector.pushScope()
	if stmt.Tok == token.DEFINE {
		if keyID, ok := stmt.Key.(*goast.Ident); ok {
			collector.bind(keyID.Name, false)
		}
		if valID, ok := stmt.Value.(*goast.Ident); ok {
			collector.bind(valID.Name, false)
		}
	} else {
		collector.walkExpr(stmt.Key)
		collector.walkExpr(stmt.Value)
	}
	if stmt.Body != nil {
		collector.walkStmts(stmt.Body.List, false)
	}
	collector.popScope()
}

// walkCaseClauses walks all clauses inside a switch or type-switch body.
//
// Takes body (*goast.BlockStmt) which holds the body to process.
func (collector *bodyIdentCollector) walkCaseClauses(body *goast.BlockStmt) {
	if body == nil {
		return
	}
	for _, stmt := range body.List {
		clause, ok := stmt.(*goast.CaseClause)
		if !ok {
			continue
		}
		for _, expr := range clause.List {
			collector.walkExpr(expr)
		}
		collector.pushScope()
		collector.walkStmts(clause.Body, false)
		collector.popScope()
	}
}

// walkCommClauses walks all communication clauses inside a select body.
//
// Takes body (*goast.BlockStmt) which holds the body to process.
func (collector *bodyIdentCollector) walkCommClauses(body *goast.BlockStmt) {
	if body == nil {
		return
	}
	for _, stmt := range body.List {
		clause, ok := stmt.(*goast.CommClause)
		if !ok {
			continue
		}
		collector.pushScope()
		collector.walkStmt(clause.Comm, false)
		collector.walkStmts(clause.Body, false)
		collector.popScope()
	}
}

// walkExpr walks one Go expression and records unbound identifier reads.
//
// Takes expr (goast.Expr) which supplies the expression to process.
func (collector *bodyIdentCollector) walkExpr(expr goast.Expr) {
	if expr == nil {
		return
	}
	switch typed := expr.(type) {
	case *goast.Ident:
		name := baseIdentName(typed.Name)
		if name != "" && name != identBlank && !collector.isBound(name) {
			collector.freeUsed[name] = true
		}
	case *goast.SelectorExpr:
		collector.walkExpr(typed.X)
	case *goast.CompositeLit:
		collector.walkCompositeLit(typed, false)
	case *goast.FuncLit:
		collector.walkFuncLit(typed)
	case *goast.CallExpr:
		collector.walkExpr(typed.Fun)
		for _, arg := range typed.Args {
			collector.walkExpr(arg)
		}
	case *goast.BinaryExpr:
		collector.walkExpr(typed.X)
		collector.walkExpr(typed.Y)
	case *goast.UnaryExpr:
		collector.walkExpr(typed.X)
	case *goast.ParenExpr:
		collector.walkExpr(typed.X)
	case *goast.StarExpr:
		collector.walkExpr(typed.X)
	case *goast.IndexExpr:
		collector.walkExpr(typed.X)
		collector.walkExpr(typed.Index)
	case *goast.IndexListExpr:
		collector.walkExpr(typed.X)
		for _, index := range typed.Indices {
			collector.walkExpr(index)
		}
	case *goast.SliceExpr:
		collector.walkExpr(typed.X)
		collector.walkExpr(typed.Low)
		collector.walkExpr(typed.High)
		collector.walkExpr(typed.Max)
	default:
		collector.walkTypeOrAssertExpr(expr)
	}
}

// walkTypeOrAssertExpr walks type, assertion and key-value expression nodes.
//
// Takes expr (goast.Expr) which supplies the expression to process.
func (collector *bodyIdentCollector) walkTypeOrAssertExpr(expr goast.Expr) {
	switch typed := expr.(type) {
	case *goast.TypeAssertExpr:
		collector.walkExpr(typed.X)
		collector.walkExpr(typed.Type)
	case *goast.KeyValueExpr:
		collector.walkExpr(typed.Key)
		collector.walkExpr(typed.Value)
	case *goast.ArrayType:
		collector.walkExpr(typed.Len)
		collector.walkExpr(typed.Elt)
	case *goast.MapType:
		collector.walkExpr(typed.Key)
		collector.walkExpr(typed.Value)
	case *goast.ChanType:
		collector.walkExpr(typed.Value)
	case *goast.StructType:
		collector.walkFieldListTypes(typed.Fields)
	case *goast.InterfaceType:
		collector.walkFieldListTypes(typed.Methods)
	case *goast.FuncType:
		collector.walkFieldListTypes(typed.Params)
		collector.walkFieldListTypes(typed.Results)
	case *goast.Ellipsis:
		collector.walkExpr(typed.Elt)
	case *goast.BasicLit:
	}
}

// walkCompositeLit walks a composite literal, inspecting KeyValueExpr.Key for maps,
// slices and arrays while skipping bare field-name keys on struct literals.
//
// Takes lit (*goast.CompositeLit) which supplies the literal to inspect.
// Takes inferredStruct (bool) which reports whether the enclosing type implies a struct
// literal.
func (collector *bodyIdentCollector) walkCompositeLit(lit *goast.CompositeLit, inferredStruct bool) {
	collector.walkExpr(lit.Type)
	isStructLit := isStructCompositeLitType(lit.Type, inferredStruct)
	elemInferredStruct := isStructElementCompositeType(lit.Type)
	valueInferredStruct := isStructMapValueCompositeType(lit.Type)

	for _, elt := range lit.Elts {
		if nestedLit, ok := elt.(*goast.CompositeLit); ok && nestedLit.Type == nil {
			collector.walkCompositeLit(nestedLit, elemInferredStruct)
			continue
		}
		if keyVal, ok := elt.(*goast.KeyValueExpr); ok {
			if !isStructLit {
				collector.walkExpr(keyVal.Key)
			} else if _, isIdent := keyVal.Key.(*goast.Ident); !isIdent {
				collector.walkExpr(keyVal.Key)
			}
			if nestedVal, ok := keyVal.Value.(*goast.CompositeLit); ok && nestedVal.Type == nil {
				collector.walkCompositeLit(nestedVal, valueInferredStruct)
			} else {
				collector.walkExpr(keyVal.Value)
			}
			continue
		}
		collector.walkExpr(elt)
	}
}

// walkFuncLit walks a function literal with a nested scope binding its parameters and
// named results.
//
// Takes lit (*goast.FuncLit) which supplies the literal to inspect.
func (collector *bodyIdentCollector) walkFuncLit(lit *goast.FuncLit) {
	if lit.Type != nil {
		collector.walkFieldListTypes(lit.Type.Params)
		collector.walkFieldListTypes(lit.Type.Results)
	}
	collector.pushScope()
	if lit.Type != nil {
		collector.bindFieldListNames(lit.Type.Params)
		collector.bindFieldListNames(lit.Type.Results)
	}
	if lit.Body != nil {
		collector.walkStmts(lit.Body.List, false)
	}
	collector.popScope()
}

// walkFieldListTypes walks type expressions in a field list.
//
// Takes list (*goast.FieldList) which contains the entries to inspect.
func (collector *bodyIdentCollector) walkFieldListTypes(list *goast.FieldList) {
	if list == nil {
		return
	}
	for _, field := range list.List {
		collector.walkExpr(field.Type)
	}
}

// bindFieldListNames binds parameter or result names in the current scope.
//
// Takes list (*goast.FieldList) which contains the entries to inspect.
func (collector *bodyIdentCollector) bindFieldListNames(list *goast.FieldList) {
	if list == nil {
		return
	}
	for _, field := range list.List {
		for _, name := range field.Names {
			collector.bind(name.Name, false)
		}
	}
}

// setDirectBodyStmts builds BuildAST statements that populate the pooled body state (when
// captures exist) and attach the compiled body to rootASTVar.
//
// Takes rootASTVar (*goast.Ident) which names the root template AST.
// Takes nextTemp (func() string) which allocates temporary variable names.
//
// Returns []goast.Stmt which attaches the render function and any release callback.
func (plan *bodyStatePlan) setDirectBodyStmts(
	rootASTVar *goast.Ident,
	nextTemp func() string,
) []goast.Stmt {
	if len(plan.captures) == 0 {
		return []goast.Stmt{
			buildSetDirectBodyCall(
				rootASTVar,
				ident(annotator_dto.CodegenDirectBodyDeclName),
				ident(identNil),
			),
		}
	}

	stateVar := ident(nextTemp())
	statements := make([]goast.Stmt, 0, len(plan.captures)+2)
	statements = append(statements, defineVar(stateVar.Name, &goast.TypeAssertExpr{
		X: &goast.CallExpr{
			Fun: &goast.SelectorExpr{
				X:   ident(annotator_dto.CodegenBodyStatePoolDeclName),
				Sel: ident("Get"),
			},
		},
		Type: &goast.StarExpr{X: ident(annotator_dto.CodegenBodyStateDeclName)},
	}))

	for _, capture := range plan.captures {
		statements = append(statements, &goast.AssignStmt{
			Lhs: []goast.Expr{&goast.SelectorExpr{X: stateVar, Sel: ident(capture.name)}},
			Tok: token.ASSIGN,
			Rhs: []goast.Expr{ident(capture.name)},
		})
	}

	return append(statements, buildSetDirectBodyCall(
		rootASTVar,
		&goast.SelectorExpr{X: stateVar, Sel: ident(methodWriteDirectBody)},
		&goast.SelectorExpr{X: stateVar, Sel: ident(methodRelease)},
	))
}

// declarations builds the direct render function or, for a body with captures, the pooled
// state type and its render and release methods.
//
// Takes emitCtxVar (*goast.Ident) which names the runtime render context.
//
// Returns []goast.Decl which declares the render function and any pooled state.
func (plan *bodyStatePlan) declarations(emitCtxVar *goast.Ident) []goast.Decl {
	if len(plan.captures) == 0 {
		return []goast.Decl{
			&goast.FuncDecl{
				Name: ident(annotator_dto.CodegenDirectBodyDeclName),
				Type: directBodyFuncType(emitCtxVar),
				Body: &goast.BlockStmt{List: plan.bodyList(emitCtxVar, nil)},
			},
		}
	}

	recvIdent := ident(bodyStateRecvName)
	unpack := make([]goast.Stmt, 0, len(plan.captures))
	for _, capture := range plan.captures {
		unpack = append(unpack, defineVar(capture.name, &goast.SelectorExpr{
			X:   recvIdent,
			Sel: ident(capture.name),
		}))
	}

	return []goast.Decl{
		plan.stateTypeDecl(),
		buildBodyStatePoolDecl(),
		buildBodyStateReleaseDecl(),
		&goast.FuncDecl{
			Recv: bodyStateRecvFieldList(),
			Name: ident(methodWriteDirectBody),
			Type: directBodyFuncType(emitCtxVar),
			Body: &goast.BlockStmt{List: plan.bodyList(emitCtxVar, unpack)},
		},
	}
}

// bodyList prepends state unpack and body-local declarations ahead of the stream body
// statements. When diagnostics is declared locally, a deferred flush copies any appended
// runtime diagnostics onto emitCtxVar.Diagnostics so early returns never drop
// diagnostics.
//
// Takes emitCtxVar (*goast.Ident) which names the runtime render context.
// Takes unpack ([]goast.Stmt) which controls whether captured state is unpacked.
//
// Returns []goast.Stmt which contains setup and rendering statements.
func (plan *bodyStatePlan) bodyList(emitCtxVar *goast.Ident, unpack []goast.Stmt) []goast.Stmt {
	statements := make([]goast.Stmt, 0, len(unpack)+bodyLocalStmtsCapPerLocal*len(plan.locals)+len(plan.statements))
	statements = append(statements, unpack...)
	for _, local := range plan.locals {
		statements = append(statements,
			&goast.DeclStmt{
				Decl: &goast.GenDecl{
					Tok: token.VAR,
					Specs: []goast.Spec{
						&goast.ValueSpec{
							Names: []*goast.Ident{ident(local.name)},
							Type:  local.typeExpr,
						},
					},
				},
			},
			assignBlank(ident(local.name)),
		)
		if local.name == diagnosticsVarName && emitCtxVar != nil {
			statements = append(statements, buildDiagnosticsFlushDefer(emitCtxVar))
		}
	}
	return append(statements, plan.statements...)
}

// stateTypeDecl builds the pikoBodyState struct type declaration.
//
// Returns goast.Decl which declares the captured state structure.
func (plan *bodyStatePlan) stateTypeDecl() goast.Decl {
	fields := make([]*goast.Field, 0, len(plan.captures))
	for _, capture := range plan.captures {
		fields = append(fields, &goast.Field{
			Names: []*goast.Ident{ident(capture.name)},
			Type:  capture.typeExpr,
		})
	}
	return &goast.GenDecl{
		Tok: token.TYPE,
		Specs: []goast.Spec{
			&goast.TypeSpec{
				Name: ident(annotator_dto.CodegenBodyStateDeclName),
				Type: &goast.StructType{Fields: &goast.FieldList{List: fields}},
			},
		},
	}
}

// buildDiagnosticsFlushDefer builds a deferred copy of render diagnostics to the context.
//
// Takes emitCtxVar (*goast.Ident) which names the runtime render context.
//
// Returns goast.Stmt which flushes diagnostics when rendering returns.
func buildDiagnosticsFlushDefer(emitCtxVar *goast.Ident) goast.Stmt {
	diagIdent := ident(diagnosticsVarName)
	ecDiagSel := &goast.SelectorExpr{X: emitCtxVar, Sel: ident("Diagnostics")}
	return &goast.DeferStmt{
		Call: &goast.CallExpr{
			Fun: &goast.FuncLit{
				Type: &goast.FuncType{Params: &goast.FieldList{}},
				Body: &goast.BlockStmt{
					List: []goast.Stmt{
						&goast.IfStmt{
							Cond: &goast.BinaryExpr{
								X:  &goast.CallExpr{Fun: ident(builtinLenName), Args: []goast.Expr{diagIdent}},
								Op: token.GTR,
								Y:  intLit(0),
							},
							Body: &goast.BlockStmt{
								List: []goast.Stmt{
									&goast.AssignStmt{
										Lhs: []goast.Expr{ecDiagSel},
										Tok: token.ASSIGN,
										Rhs: []goast.Expr{
											&goast.CallExpr{
												Fun:      ident("append"),
												Args:     []goast.Expr{ecDiagSel, diagIdent},
												Ellipsis: token.Pos(1),
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

// planStreamBodyState computes the pooled body state layout for bodyStmts and prelude.
// Any read prelude variable whose Go type is unknown or shadowed in the body fails loudly
// instead of falling back to an allocating FuncLit.
//
// Takes bodyStmts ([]goast.Stmt) which holds the generated body statements.
// Takes prelude ([]goast.Stmt) which contains setup statements preceding the render body.
// Takes captureTypes (map[string]goast.Expr) which maps captured names to Go types.
// Takes remarks (*midend_dto.RemarkSink) which receives emission remarks.
// Takes sourcePath (string) which identifies the component for diagnostics.
//
// Returns *bodyStatePlan which describes how to store captured values.
// Returns error when a capture has no usable Go type or is shadowed.
func planStreamBodyState(
	bodyStmts []goast.Stmt,
	prelude []goast.Stmt,
	captureTypes map[string]goast.Expr,
	remarks *midend_dto.RemarkSink,
	sourcePath string,
) (*bodyStatePlan, error) {
	plan := &bodyStatePlan{
		statements: bodyStmts,
		captures:   nil,
		locals:     nil,
	}
	used, declared := collectBodyIdentifiers(bodyStmts)
	for _, name := range collectPreludeDeclaredNames(prelude) {
		if !used[name] || isColdOutlineHelperName(name) {
			continue
		}
		if name == diagnosticsVarName {
			plan.locals = append(plan.locals, bodyCapture{
				typeExpr: &goast.ArrayType{Elt: &goast.StarExpr{X: runtimeSelector("RuntimeDiagnostic")}},
				name:     name,
			})
			continue
		}
		typeExpr, known := captureTypes[name]
		if !known {
			return nil, rejectClosureFallback(remarks, sourcePath, name, "type cannot be named in pooled pikoBodyState")
		}
		if declared[name] {
			return nil, rejectClosureFallback(remarks, sourcePath, name, "variable is redeclared inside stream body")
		}
		plan.captures = append(plan.captures, bodyCapture{
			typeExpr: typeExpr,
			name:     name,
		})
	}
	return plan, nil
}

// rejectClosureFallback records a Remark and returns ErrUnnameableBodyCapture.
//
// Takes remarks (*midend_dto.RemarkSink) which receives emission remarks.
// Takes sourcePath (string) which identifies the component for diagnostics.
// Takes varName (string) which names the captured variable.
// Takes reason (string) which explains why the capture cannot be represented.
//
// Returns error which reports the unnameable body capture.
func rejectClosureFallback(
	remarks *midend_dto.RemarkSink,
	sourcePath string,
	varName string,
	reason string,
) error {
	detail := fmt.Sprintf("capture %q rejected: %s", varName, reason)
	remarks.Add(midend_dto.Remark{
		Pass:       midend_dto.PassLowerStreamIR,
		Code:       remarkCodeClosureRejected,
		SourcePath: sourcePath,
		Detail:     detail,
		Line:       0,
		Column:     0,
		Kind:       midend_dto.RemarkFallback,
	})
	return fmt.Errorf("%s: %w", detail, ErrUnnameableBodyCapture)
}

// collectCaptureTypes builds the nameable Go type table for BuildAST prelude variables
// from AnnotationResult and caller overrides.
//
// Takes result (*annotator_dto.AnnotationResult) which contains the annotation results.
// Takes extra (map[string]goast.Expr) which supplies additional capture types.
//
// Returns map[string]goast.Expr which maps captured variables to their Go types.
func collectCaptureTypes(
	result *annotator_dto.AnnotationResult,
	extra map[string]goast.Expr,
) map[string]goast.Expr {
	return collectCaptureTypesWithImports(result, extra, nil)
}

// collectCaptureTypesWithImports builds the nameable Go type table and records any
// external package imports referenced by qualified partial capture types.
//
// Takes result (*annotator_dto.AnnotationResult) which contains the annotation results.
// Takes extra (map[string]goast.Expr) which supplies additional capture types.
// Takes requiredImports (map[string]string) which collects imports needed by the caller.
//
// Returns map[string]goast.Expr which maps captured variables to their qualified Go
// types.
func collectCaptureTypesWithImports(
	result *annotator_dto.AnnotationResult,
	extra map[string]goast.Expr,
	requiredImports map[string]string,
) map[string]goast.Expr {
	types := map[string]goast.Expr{
		requestVarName:         &goast.StarExpr{X: facadeSelector("RequestData")},
		pageMetaVarName:        facadeSelector("Metadata"),
		mainCachePolicyVarName: facadeSelector("CachePolicy"),
		arenaVarName:           &goast.StarExpr{X: runtimeSelector("RenderArena")},
		collectionDataVarName:  ident(identAny),
	}
	addAnnotationCaptureTypes(types, result, requiredImports)
	for name, typeExpr := range extra {
		if typeExpr != nil {
			types[name] = typeExpr
		}
	}
	return types
}

// addAnnotationCaptureTypes populates main component props, pageData and hoisted partial
// capture types from AnnotationResult.
//
// Takes types (map[string]goast.Expr) which collects Go types by capture name.
// Takes result (*annotator_dto.AnnotationResult) which contains the annotation results.
// Takes requiredImports (map[string]string) which collects imports needed by the caller.
func addAnnotationCaptureTypes(
	types map[string]goast.Expr,
	result *annotator_dto.AnnotationResult,
	requiredImports map[string]string,
) {
	if result == nil || result.VirtualModule == nil {
		return
	}
	mainComponent := findMainComponent(result)
	if mainComponent != nil {
		types[propsVarName] = extractComponentPropsType(mainComponent)
		if responseType := extractRenderResponseType(mainComponent); responseType != nil {
			types[pageDataVarName] = responseType
		}
	}
	for _, invocation := range result.UniqueInvocations {
		addPartialInvocationCaptureTypes(types, result, invocation, requiredImports)
	}
}

// addPartialInvocationCaptureTypes records hoisted partial Render variables.
//
// Takes types (map[string]goast.Expr) which collects Go types by capture name.
// Takes result (*annotator_dto.AnnotationResult) which contains the annotation results.
// Takes invocation (*annotator_dto.PartialInvocation) which describes the partial
// invocation.
// Takes requiredImports (map[string]string) which collects imports needed by the caller.
func addPartialInvocationCaptureTypes(
	types map[string]goast.Expr,
	result *annotator_dto.AnnotationResult,
	invocation *annotator_dto.PartialInvocation,
	requiredImports map[string]string,
) {
	if invocation == nil {
		return
	}
	packageName := invocation.PartialHashedName
	partial, ok := result.VirtualModule.ComponentsByHash[packageName]
	if !ok || partial == nil || partial.Source == nil || partial.Source.Script == nil {
		return
	}
	key := invocation.InvocationKey
	partialImports := collectComponentScriptImports(partial)
	types[packageName+"Meta_"+key] = facadeSelector("Metadata")
	types[packageName+"Err_"+key] = ident("error")
	rawProps := partial.Source.Script.PropsTypeExpression
	if rawProps == nil {
		rawProps = facadeSelector(noPropsTypeName)
	}
	types["props_"+key] = qualifyTypeForCallerWithImports(rawProps, packageName, invocation.InvokerHashedName, partialImports, requiredImports)
	qualifyCtx := typeQualifyContext{
		partialImports:  partialImports,
		requiredImports: requiredImports,
		partialPkg:      packageName,
		invokerPkg:      invocation.InvokerHashedName,
	}
	if responseType, ok := qualifyCtx.qualify(extractRenderResponseType(partial), 0); ok && responseType != nil {
		types[packageName+"Data_"+key] = responseType
	}
}

// findMainComponent locates the main VirtualComponent in AnnotationResult.
//
// Takes result (*annotator_dto.AnnotationResult) which contains the annotation results.
//
// Returns *annotator_dto.VirtualComponent which identifies the main component or is nil
// when absent.
func findMainComponent(result *annotator_dto.AnnotationResult) *annotator_dto.VirtualComponent {
	if result == nil || result.AnnotatedAST == nil || result.AnnotatedAST.SourcePath == nil ||
		result.VirtualModule == nil || result.VirtualModule.Graph == nil {
		return nil
	}
	hashedName, ok := result.VirtualModule.Graph.PathToHashedName[*result.AnnotatedAST.SourcePath]
	if !ok {
		return nil
	}
	return result.VirtualModule.ComponentsByHash[hashedName]
}

// extractComponentPropsType returns a component's Props type expression or piko.NoProps
// when unset.
//
// Takes component (*annotator_dto.VirtualComponent) which provides the component
// metadata.
//
// Returns goast.Expr which denotes the props type or piko.NoProps.
func extractComponentPropsType(component *annotator_dto.VirtualComponent) goast.Expr {
	if component != nil && component.Source != nil && component.Source.Script != nil &&
		component.Source.Script.PropsTypeExpression != nil {
		return component.Source.Script.PropsTypeExpression
	}
	return facadeSelector(noPropsTypeName)
}

// extractRenderResponseType finds the first return type of component's Render function,
// if known.
//
// Takes component (*annotator_dto.VirtualComponent) which provides the component
// metadata.
//
// Returns goast.Expr which denotes the first render result or is nil when unknown.
func extractRenderResponseType(component *annotator_dto.VirtualComponent) goast.Expr {
	if component == nil {
		return nil
	}
	if component.Source != nil && component.Source.Script != nil &&
		component.Source.Script.RenderReturnTypeExpression != nil {
		return component.Source.Script.RenderReturnTypeExpression
	}
	if component.RewrittenScriptAST == nil {
		return nil
	}
	for _, declaration := range component.RewrittenScriptAST.Decls {
		funcDecl, ok := declaration.(*goast.FuncDecl)
		if !ok || funcDecl.Recv != nil || funcDecl.Name == nil || funcDecl.Name.Name != "Render" {
			continue
		}
		if funcDecl.Type.Results == nil || len(funcDecl.Type.Results.List) == 0 {
			return nil
		}
		return funcDecl.Type.Results.List[0].Type
	}
	return nil
}

// buildSetDirectBodyCall constructs rootAST.SetDirectBody(renderFunc, release).
//
// Takes rootASTVar (*goast.Ident) which names the root template AST.
// Takes renderFunc (goast.Expr) which identifies the render function.
// Takes release (goast.Expr) which identifies the state release callback, or nil.
//
// Returns goast.Stmt which attaches the render and release callbacks.
func buildSetDirectBodyCall(rootASTVar *goast.Ident, renderFunc, release goast.Expr) goast.Stmt {
	return &goast.ExprStmt{
		X: &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: rootASTVar, Sel: ident(methodSetDirectBody)},
			Args: []goast.Expr{renderFunc, release},
		},
	}
}

// directBodyFuncType builds func(ec *pikoruntime.DirectEmitContext).
//
// Takes emitCtxVar (*goast.Ident) which names the runtime render context.
//
// Returns *goast.FuncType which describes the direct render callback.
func directBodyFuncType(emitCtxVar *goast.Ident) *goast.FuncType {
	return &goast.FuncType{
		Params: &goast.FieldList{
			List: []*goast.Field{
				{
					Names: []*goast.Ident{emitCtxVar},
					Type:  &goast.StarExpr{X: runtimeSelector(identDirectEmitContext)},
				},
			},
		},
	}
}

// bodyStateRecvFieldList builds the method receiver (_pikoState *pikoBodyState).
//
// Returns *goast.FieldList which declares the pointer receiver on pikoBodyState.
func bodyStateRecvFieldList() *goast.FieldList {
	return &goast.FieldList{
		List: []*goast.Field{
			{
				Names: []*goast.Ident{ident(bodyStateRecvName)},
				Type:  &goast.StarExpr{X: ident(annotator_dto.CodegenBodyStateDeclName)},
			},
		},
	}
}

// buildBodyStatePoolDecl declares var pikoBodyStatePool = sync.Pool{...}.
//
// Returns goast.Decl which declares the state pool.
func buildBodyStatePoolDecl() goast.Decl {
	newFunc := &goast.FuncLit{
		Type: &goast.FuncType{
			Results: &goast.FieldList{List: []*goast.Field{{Type: ident(identAny)}}},
		},
		Body: &goast.BlockStmt{
			List: []goast.Stmt{
				&goast.ReturnStmt{
					Results: []goast.Expr{
						&goast.CallExpr{
							Fun:  ident("new"),
							Args: []goast.Expr{ident(annotator_dto.CodegenBodyStateDeclName)},
						},
					},
				},
			},
		},
	}
	return &goast.GenDecl{
		Tok: token.VAR,
		Specs: []goast.Spec{
			&goast.ValueSpec{
				Names: []*goast.Ident{ident(annotator_dto.CodegenBodyStatePoolDeclName)},
				Values: []goast.Expr{
					&goast.CompositeLit{
						Type: &goast.SelectorExpr{X: ident(syncPackageName), Sel: ident("Pool")},
						Elts: []goast.Expr{&goast.KeyValueExpr{Key: ident("New"), Value: newFunc}},
					},
				},
			},
		},
	}
}

// buildBodyStateReleaseDecl declares func (_pikoState *pikoBodyState) Release().
//
// Returns goast.Decl which declares the state release method.
func buildBodyStateReleaseDecl() goast.Decl {
	recvIdent := ident(bodyStateRecvName)
	return &goast.FuncDecl{
		Recv: bodyStateRecvFieldList(),
		Name: ident(methodRelease),
		Type: &goast.FuncType{Params: &goast.FieldList{}},
		Body: &goast.BlockStmt{
			List: []goast.Stmt{
				&goast.IfStmt{
					Cond: &goast.BinaryExpr{
						X:  recvIdent,
						Op: token.EQL,
						Y:  ident(identNil),
					},
					Body: &goast.BlockStmt{List: []goast.Stmt{&goast.ReturnStmt{}}},
				},
				&goast.AssignStmt{
					Lhs: []goast.Expr{&goast.StarExpr{X: recvIdent}},
					Tok: token.ASSIGN,
					Rhs: []goast.Expr{&goast.CompositeLit{Type: ident(annotator_dto.CodegenBodyStateDeclName)}},
				},
				&goast.ExprStmt{
					X: &goast.CallExpr{
						Fun: &goast.SelectorExpr{
							X:   ident(annotator_dto.CodegenBodyStatePoolDeclName),
							Sel: ident("Put"),
						},
						Args: []goast.Expr{recvIdent},
					},
				},
			},
		},
	}
}

// collectPreludeDeclaredNames returns variable names declared by BuildAST's prelude in
// declaration order, starting with the request parameter "r".
//
// Takes prelude ([]goast.Stmt) which contains setup statements preceding the render body.
//
// Returns []string which lists names in declaration order beginning with the request.
func collectPreludeDeclaredNames(prelude []goast.Stmt) []string {
	names := make([]string, 0, len(prelude)+1)
	seen := map[string]struct{}{requestVarName: {}}
	names = append(names, requestVarName)

	appendUnique := func(name string) {
		if name == "" || name == identBlank {
			return
		}
		if _, exists := seen[name]; exists {
			return
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}

	for _, statement := range prelude {
		collectStmtDeclaredNames(statement, appendUnique)
	}
	return names
}

// collectStmtDeclaredNames invokes visit for every variable bound by statement.
//
// Takes statement (goast.Stmt) which supplies the statement to inspect.
// Takes visit (func(string)) which receives each declared name.
func collectStmtDeclaredNames(statement goast.Stmt, visit func(string)) {
	switch typed := statement.(type) {
	case *goast.AssignStmt:
		if typed.Tok != token.DEFINE {
			return
		}
		for _, lhs := range typed.Lhs {
			if id, ok := lhs.(*goast.Ident); ok {
				visit(id.Name)
			}
		}
	case *goast.DeclStmt:
		appendGenDeclVarNames(typed.Decl, visit)
	}
}

// appendGenDeclVarNames invokes visit for every variable name declared by decl.
//
// Takes decl (goast.Decl) which supplies the Go declaration.
// Takes visit (func(string)) which receives each declared name.
func appendGenDeclVarNames(decl goast.Decl, visit func(string)) {
	genDecl, ok := decl.(*goast.GenDecl)
	if !ok || genDecl.Tok != token.VAR {
		return
	}
	for _, spec := range genDecl.Specs {
		valueSpec, isValue := spec.(*goast.ValueSpec)
		if !isValue {
			continue
		}
		for _, id := range valueSpec.Names {
			visit(id.Name)
		}
	}
}

// collectBodyIdentifiers records free identifier references and top-level declarations
// inside statements using lexical block scoping.
//
// Takes statements ([]goast.Stmt) which contains the statements to process.
//
// Returns used (map[string]bool) which records free references.
// Returns declared (map[string]bool) which records declarations at body scope.
func collectBodyIdentifiers(statements []goast.Stmt) (used, declared map[string]bool) {
	collector := &bodyIdentCollector{
		freeUsed:    make(map[string]bool),
		topDeclared: make(map[string]bool),
		scopes:      []map[string]struct{}{make(map[string]struct{})},
	}
	collector.walkStmts(statements, true)
	return collector.freeUsed, collector.topDeclared
}

// isStructCompositeLitType reports whether bare identifier keys in a composite literal of
// typeExpr represent struct field names rather than map/slice keys.
//
// Takes typeExpr (goast.Expr) which supplies the type expression.
// Takes inferredStruct (bool) which reports whether the enclosing type implies a struct
// literal.
//
// Returns bool which is false when the keys may be map or slice keys.
func isStructCompositeLitType(typeExpr goast.Expr, inferredStruct bool) bool {
	if typeExpr == nil {
		return inferredStruct
	}
	switch typeExpr.(type) {
	case *goast.MapType, *goast.ArrayType:
		return false
	case *goast.StructType, *goast.Ident, *goast.SelectorExpr:
		return true
	default:
		return false
	}
}

// isStructElementCompositeType reports whether elements of an array/slice type are struct
// composite literals when their type is elided.
//
// Takes typeExpr (goast.Expr) which supplies the type expression.
//
// Returns bool which is true when the elements have struct fields.
func isStructElementCompositeType(typeExpr goast.Expr) bool {
	arrayType, ok := typeExpr.(*goast.ArrayType)
	if !ok {
		return false
	}
	elt := arrayType.Elt
	if star, isStar := elt.(*goast.StarExpr); isStar {
		elt = star.X
	}
	return isStructCompositeLitType(elt, false)
}

// isStructMapValueCompositeType reports whether values of a map type are struct composite
// literals when their type is elided.
//
// Takes typeExpr (goast.Expr) which supplies the type expression.
//
// Returns bool which is true when the map values have struct fields.
func isStructMapValueCompositeType(typeExpr goast.Expr) bool {
	mapType, ok := typeExpr.(*goast.MapType)
	if !ok {
		return false
	}
	valueType := mapType.Value
	if star, isStar := valueType.(*goast.StarExpr); isStar {
		valueType = star.X
	}
	return isStructCompositeLitType(valueType, false)
}
