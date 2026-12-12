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

package driven_code_emitter_go_literal

import (
	"context"
	goast "go/ast"
	"go/token"
	paths "path"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_adapters/driven_code_emitter_go_stream"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// defaultStreamEmitCtxName is the DirectEmitContext parameter name inside pikoDirectBody
	// and RenderDirect.
	defaultStreamEmitCtxName = annotator_dto.CodegenEmitCtxVarName

	// defaultStreamBufVarName is the local byte slice variable name inside pikoDirectBody
	// and RenderDirect.
	defaultStreamBufVarName = annotator_dto.CodegenBufLocalVarName

	// buildASTReturnResultCount is the number of values returned by BuildAST (ast, metadata,
	// diagnostics).
	buildASTReturnResultCount = 3

	// renderDirectTrailingStmtCount counts the optional noindex guard, metadata assignment,
	// and final return appended after the direct body block.
	renderDirectTrailingStmtCount = 3
)

// buildStreamDirectBody builds the root setup and direct render body for HTML output.
//
// Takes request (generator_dto.GenerateRequest) which carries package and source
// metadata.
// Takes result (*annotator_dto.AnnotationResult) which supplies script metadata.
// Takes program (*midend_dto.StreamProgram) which is the flat stream IR.
// Takes prelude ([]goast.Stmt) which are BuildAST's statements ahead of root setup.
//
// Returns []goast.Stmt which sets up rootAST and attaches pikoDirectBody.
// Returns []*ast_domain.Diagnostic which collects expression and island diagnostics.
// Returns error when stream body emission fails.
func (b *astBuilder) buildStreamDirectBody(
	ctx context.Context,
	request generator_dto.GenerateRequest,
	result *annotator_dto.AnnotationResult,
	program *midend_dto.StreamProgram,
	prelude []goast.Stmt,
) ([]goast.Stmt, []*ast_domain.Diagnostic, error) {
	mainScope := ""
	if mainComponent, err := generator_domain.GetMainComponent(result); err == nil {
		mainScope = mainComponent.HashedName
	}

	b.partialFailure = streamFailPartial
	defer func() { b.partialFailure = nil }()

	svgHelperPackage := ""
	if len(program.DynamicSVGRefs) > 0 && request.ModuleName != "" {
		svgCatalogueImportPath := paths.Join(request.ModuleName, "dist", annotator_dto.CodegenSVGCatalogueQualifier)
		b.emitter.addImport(svgCatalogueImportPath, "")
		svgHelperPackage = b.emitter.getImportAlias(svgCatalogueImportPath)
		if svgHelperPackage == "" {
			svgHelperPackage = annotator_dto.CodegenSVGCatalogueQualifier
		}
	}

	options := &driven_code_emitter_go_stream.StreamEmitOptions{
		AnnotationResult:   result,
		Remarks:            nil,
		ExprEmitter:        b.expressionEmitter.emit,
		IslandEmitter:      b.streamIslandEmitter(mainScope),
		ValueTextEmitter:   b.streamValueText,
		CaptureTypes:       nil,
		Prelude:            prelude,
		RootASTVarName:     "rootAST",
		EmitContextVarName: defaultStreamEmitCtxName,
		SVGHelperPackage:   svgHelperPackage,
		Request:            request,
	}

	output, err := driven_code_emitter_go_stream.NewStreamEmitter().EmitStreamBody(ctx, program, options)
	if err != nil {
		return nil, nil, err
	}

	for importPath, qualifier := range output.RequiredImports {
		alias := qualifier
		if resolvedQualifier("", importPath) == qualifier {
			alias = ""
		}
		b.emitter.addImport(importPath, alias)
	}
	b.emitter.ctx.directBodyDecls = output.Decls
	if output.EmitDirectEntry {
		b.emitter.ctx.renderDirectDecl = buildRenderDirectFunction(
			request,
			result,
			prelude,
			output.DirectBodyStmts,
			b.emitter.ctx.customTagsVarName,
		)
	}
	return output.BuildASTStmts, output.Diagnostics, nil
}

// streamValueText formats a stream value with the tree target's string converter when the
// annotator resolved a non-primitive stringability for its type.
//
// The HTML target must render the same text as the tree target. Values formatted by
// String, MarshalText, MustString or JSON, and pointers to such values, therefore go
// through the same expressionEmitter.valueToString the tree uses. Other values return
// false and fall back to runtime.AppendValueEscaped, whose text matches the tree's
// runtime ValueToString fallback.
//
// Takes expr (goast.Expr) which is the emitted value expression.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which carries the resolved type.
//
// Returns goast.Expr which is the string expression, or nil when not applicable.
// Returns bool which reports whether the static conversion applies.
func (b *astBuilder) streamValueText(expr goast.Expr, annotation *ast_domain.GoGeneratorAnnotation) (goast.Expr, bool) {
	if annotation == nil || annotation.ResolvedType == nil {
		return nil, false
	}
	if !annotation.IsPointerToStringable {
		switch inspector_dto.StringabilityMethod(annotation.Stringability) {
		case inspector_dto.StringableViaStringer,
			inspector_dto.StringableViaTextMarshaler,
			inspector_dto.StringableViaPikoFormatter,
			inspector_dto.StringableViaJSON:
		default:
			return nil, false
		}
	}
	return b.expressionEmitter.valueToString(expr, annotation), true
}

// streamIslandEmitter builds the IslandEmitFunc callback used for OpTreeHole instructions
// inside a StreamProgram.
//
// Takes mainScope (string) which is the main component's hashed name.
//
// Returns driven_code_emitter_go_stream.IslandEmitFunc which emits one tree island into
// an arena-backed slice.
func (b *astBuilder) streamIslandEmitter(mainScope string) driven_code_emitter_go_stream.IslandEmitFunc {
	return func(
		ctx context.Context,
		node *ast_domain.TemplateNode,
		arenaVar *goast.Ident,
	) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
		sliceVar := cachedIdent(b.emitter.nextTempName())
		scopeID := mainScope
		if plan, ok := b.emitter.precomputedAttributePlan(node); ok && plan.ScopeID != "" {
			scopeID = plan.ScopeID
		}
		emitCtx := newNodeEmissionContext(nodeEmissionParams{
			Node:                  node,
			ParentSliceExpression: sliceVar,
			Index:                 0,
			Siblings:              []*ast_domain.TemplateNode{node},
			PartialScopeID:        scopeID,
			MainComponentScope:    mainScope,
		})
		nodeStmts, _, diagnostics := b.emitStreamIslandNode(ctx, emitCtx)
		prep := make([]goast.Stmt, 0, len(nodeStmts)+1)
		prep = append(prep, defineAndAssign(sliceVar.Name, &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: arenaVar, Sel: cachedIdent("GetRootNodesSlice")},
			Args: []goast.Expr{intLit(1)},
		}))
		prep = append(prep, nodeStmts...)
		return sliceVar, prep, diagnostics
	}
}

// buildRenderDirectFunction constructs the single-pass RenderDirect entry point for an
// island-free HTML component (!CapNeedsArena). It runs the rewritten BuildAST prelude and
// writes HTML directly into ec without allocating a TemplateAST or body-state wrapper.
//
// Takes request (generator_dto.GenerateRequest) which carries collection settings.
// Takes result (*annotator_dto.AnnotationResult) which supplies metadata and noindex
// flags.
// Takes prelude ([]goast.Stmt) which are BuildAST's prelude statements before root setup.
// Takes directBodyStmts ([]goast.Stmt) which are the emitted stream body statements.
// Takes customTagsVarName (string) which names the package-level customTags slice.
//
// Returns *goast.FuncDecl which is the complete RenderDirect function declaration.
func buildRenderDirectFunction(
	request generator_dto.GenerateRequest,
	result *annotator_dto.AnnotationResult,
	prelude []goast.Stmt,
	directBodyStmts []goast.Stmt,
	customTagsVarName string,
) *goast.FuncDecl {
	preludeRest := prelude
	if len(preludeRest) > 0 && isDiagnosticsVarDecl(preludeRest[0]) {
		preludeRest = preludeRest[1:]
	}
	rewrittenPrelude, _ := rewriteDirectRenderStmtList(preludeRest)

	isCollectionPage := len(request.VirtualInstances) > 0
	unusedAcks := buildUnusedVarAcknowledgements(isCollectionPage)
	internalMetaLit := buildInternalMetadataLiteral(result, customTagsVarName)

	statements := make([]goast.Stmt, 0, len(rewrittenPrelude)+1+len(unusedAcks)+renderDirectTrailingStmtCount)
	statements = append(statements, rewrittenPrelude...)
	statements = append(statements, &goast.BlockStmt{List: directBodyStmts})
	statements = append(statements, unusedAcks...)
	if result.SitemapNoindex {
		statements = append(statements, buildNoindexDefaultStatement())
	}
	statements = append(statements,
		assignExpression("internalMetaResult", internalMetaLit),
		&goast.ReturnStmt{
			Results: []goast.Expr{
				cachedIdent("internalMetaResult"),
				cachedIdent(DiagnosticsVarName),
			},
		},
	)

	decl := createRenderDirectFunctionSignature()
	decl.Body.List = statements
	return decl
}

// createRenderDirectFunctionSignature builds the FuncDecl signature for RenderDirect,
// taking request data, props, and a DirectEmitContext, and returning named metadata and
// diagnostics results.
//
// Returns *goast.FuncDecl which has an empty body ready to populate.
func createRenderDirectFunctionSignature() *goast.FuncDecl {
	return &goast.FuncDecl{
		Name: cachedIdent(annotator_dto.CodegenRenderDirectDeclName),
		Type: &goast.FuncType{
			Params: &goast.FieldList{
				List: []*goast.Field{
					{
						Names: []*goast.Ident{cachedIdent(RequestVarName)},
						Type:  &goast.StarExpr{X: &goast.SelectorExpr{X: cachedIdent(facadePackageName), Sel: cachedIdent("RequestData")}},
					},
					{
						Names: []*goast.Ident{cachedIdent("propsData")},
						Type:  cachedIdent(goTypeAny),
					},
					{
						Names: []*goast.Ident{cachedIdent(defaultStreamEmitCtxName)},
						Type:  &goast.StarExpr{X: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent("DirectEmitContext")}},
					},
				},
			},
			Results: &goast.FieldList{
				List: []*goast.Field{
					{
						Names: []*goast.Ident{cachedIdent("internalMetaResult")},
						Type:  &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(identInternalMetadata)},
					},
					{
						Names: []*goast.Ident{cachedIdent(DiagnosticsVarName)},
						Type:  &goast.ArrayType{Elt: &goast.StarExpr{X: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent("RuntimeDiagnostic")}}},
					},
				},
			},
		},
		Body: &goast.BlockStmt{},
	}
}

// isDiagnosticsVarDecl reports whether statement is the prelude's `var diagnostics`
// declaration, which RenderDirect omits because diagnostics is a named return parameter.
//
// Takes statement (goast.Stmt) which is the statement to inspect.
//
// Returns bool which is true when statement declares diagnostics.
func isDiagnosticsVarDecl(statement goast.Stmt) bool {
	declStmt, ok := statement.(*goast.DeclStmt)
	if !ok {
		return false
	}
	genDecl, ok := declStmt.Decl.(*goast.GenDecl)
	if !ok || genDecl.Tok != token.VAR || len(genDecl.Specs) != 1 {
		return false
	}
	valueSpec, ok := genDecl.Specs[0].(*goast.ValueSpec)
	if !ok || len(valueSpec.Names) != 1 {
		return false
	}
	return valueSpec.Names[0].Name == DiagnosticsVarName
}

// rewriteDirectRenderStmtList copies prelude statements, converting BuildAST's 3-value
// early returns into RenderDirect's 2-value returns without mutating the original AST.
//
// Takes statements ([]goast.Stmt) which are the statements to rewrite.
//
// Returns []goast.Stmt which holds the rewritten statements.
// Returns bool which is true when any statement was rewritten.
func rewriteDirectRenderStmtList(statements []goast.Stmt) ([]goast.Stmt, bool) {
	rewritten := make([]goast.Stmt, len(statements))
	changed := false
	for index, statement := range statements {
		updated, stmtChanged := rewriteDirectRenderStmt(statement)
		rewritten[index] = updated
		if stmtChanged {
			changed = true
		}
	}
	return rewritten, changed
}

// rewriteDirectRenderStmt rewrites 3-value ReturnStmt nodes inside control-flow
// statements into 2-value ReturnStmt nodes for RenderDirect. Expressions (including
// FuncLit) are not traversed, so returns inside closures are untouched.
//
// Takes statement (goast.Stmt) which is the statement to inspect.
//
// Returns goast.Stmt which is the original or rewritten statement.
// Returns bool which reports whether a new node was allocated.
func rewriteDirectRenderStmt(statement goast.Stmt) (goast.Stmt, bool) {
	switch typed := statement.(type) {
	case *goast.ReturnStmt:
		if len(typed.Results) != buildASTReturnResultCount {
			return statement, false
		}
		return &goast.ReturnStmt{
			Results: []goast.Expr{typed.Results[1], typed.Results[2]},
		}, true
	case *goast.BlockStmt:
		rewritten, changed := rewriteDirectRenderStmtList(typed.List)
		if !changed {
			return statement, false
		}
		return &goast.BlockStmt{List: rewritten}, true
	case *goast.IfStmt:
		newBody, bodyChanged := rewriteDirectRenderStmt(typed.Body)
		newElse := typed.Else
		elseChanged := false
		if typed.Else != nil {
			newElse, elseChanged = rewriteDirectRenderStmt(typed.Else)
		}
		if !bodyChanged && !elseChanged {
			return statement, false
		}
		cloned := *typed
		if block, ok := newBody.(*goast.BlockStmt); ok {
			cloned.Body = block
		}
		cloned.Else = newElse
		return &cloned, true
	default:
		return statement, false
	}
}

// streamFailPartial handles a failing partial Render call inside a tree island emitted
// within pikoDirectBody by flushing the local buffer, recording the failure on ec, and
// returning.
//
// Takes errVar (*goast.Ident) which is the partial Render error variable.
//
// Returns goast.Stmt which guards errVar, flushes ec.Buf, and calls ec.FailPartial.
func streamFailPartial(errVar *goast.Ident, _ string) goast.Stmt {
	return &goast.IfStmt{
		Cond: &goast.BinaryExpr{X: errVar, Op: token.NEQ, Y: cachedIdent(GoKeywordNil)},
		Body: &goast.BlockStmt{List: []goast.Stmt{
			&goast.AssignStmt{
				Lhs: []goast.Expr{&goast.SelectorExpr{X: cachedIdent(defaultStreamEmitCtxName), Sel: cachedIdent("Buf")}},
				Tok: token.ASSIGN,
				Rhs: []goast.Expr{cachedIdent(defaultStreamBufVarName)},
			},
			&goast.ExprStmt{X: &goast.CallExpr{
				Fun:  &goast.SelectorExpr{X: cachedIdent(defaultStreamEmitCtxName), Sel: cachedIdent("FailPartial")},
				Args: []goast.Expr{errVar},
			}},
			&goast.ReturnStmt{},
		}},
	}
}
