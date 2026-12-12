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
	goast "go/ast"
	"go/token"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

// emitStyleAttribute creates the style writer of a node with a dynamic style expression
// or p-show, merging the static style the stage left raw in its merge form. A static
// style without either is a static attribute the stage materialised and is not emitted
// here.
//
// Takes nodeVar (*goast.Ident) which identifies the node variable in the AST.
// Takes node (*ast_domain.TemplateNode) which provides the template node data.
//
// Returns []goast.Stmt which contains the generated statements for the style, or nil when
// the node has no style writer.
// Returns []*ast_domain.Diagnostic which contains any errors found.
func (ae *attributeEmitter) emitStyleAttribute(nodeVar *goast.Ident, node *ast_domain.TemplateNode) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	if !analysis.HasStyleWriter(node) {
		return nil, nil
	}
	staticStyle, dynamicExpr := analysis.WrittenStyle(node)
	return ae.emitDynamicStyle(nodeVar, node, staticStyle, dynamicExpr)
}

// emitDynamicStyle handles dynamic styles with optional p-show directive.
//
// Uses DirectWriter for zero-allocation deferred HTML escaping. Checks the node's p-show
// directive directly instead of using a flag.
//
// Takes nodeVar (*goast.Ident) which identifies the target node variable.
// Takes node (*ast_domain.TemplateNode) which provides the template node.
// Takes staticStyle (string) which contains any static style content.
// Takes dynamicExpr (*ast_domain.Expression) which is the dynamic style.
//
// Returns []goast.Stmt which contains the generated Go statements.
// Returns []*ast_domain.Diagnostic which holds any diagnostics found.
func (ae *attributeEmitter) emitDynamicStyle(
	nodeVar *goast.Ident,
	node *ast_domain.TemplateNode,
	staticStyle string,
	dynamicExpr *ast_domain.Expression,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	styleVar, allStmts, allDiags := ae.buildStyleExpression(staticStyle, dynamicExpr)

	if node.GetDirective(ast_domain.DirectiveShow) != nil {
		styleVar, allStmts, allDiags = ae.applyShowDirective(node, styleVar, allStmts, allDiags)
	}

	allStmts = append(allStmts, ae.buildStyleWithDirectWriter(nodeVar, styleVar)...)

	return allStmts, allDiags
}

// buildStyleExpression builds a style expression from fixed and dynamic sources.
//
// It uses *BytesArena helpers for zero-allocation rendering via arena allocation. A style
// the stage folded into midend_dto.StyleDeclarations lowers to its declarations. Other
// values keep the runtime merge.
//
// Takes staticStyle (string) which is the fixed CSS style string.
// Takes dynamicExpr (*ast_domain.Expression) which is a dynamic style value to process.
//
// Returns goast.Expr which is the final combined style expression as a *[]byte.
// Returns []goast.Stmt which contains any setup statements needed.
// Returns []*ast_domain.Diagnostic which contains any warnings or errors found.
func (ae *attributeEmitter) buildStyleExpression(
	staticStyle string,
	dynamicExpr *ast_domain.Expression,
) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
	var allStmts []goast.Stmt
	var allDiags []*ast_domain.Diagnostic
	var sourceExprs []goast.Expr

	if staticStyle == "" && dynamicExpr != nil {
		if template, ok := (*dynamicExpr).(*ast_domain.TemplateLiteral); ok {
			if parts, prereqs, diagnostics := ae.expressionEmitter.emitTemplateLiteralParts(template); parts != nil {
				helperName := selectBuildStyleBytesHelper(len(parts))
				return callHelperArena(helperName, parts...), prereqs, diagnostics
			}
			return cachedIdent("nil"), allStmts, allDiags
		}
	}

	if dynamicExpr != nil {
		if folded, ok := (*dynamicExpr).(*midend_dto.StyleDeclarations); ok {
			return ae.emitStyleDeclarations(folded)
		}
	}

	if staticStyle != "" {
		sourceExprs = append(sourceExprs, strLit(staticStyle))
	}

	if dynamicExpr != nil {
		goExpr, prereqs, diagnostics := ae.expressionEmitter.emit(*dynamicExpr)
		allStmts = append(allStmts, prereqs...)
		allDiags = append(allDiags, diagnostics...)
		sourceExprs = append(sourceExprs, goExpr)
	}

	var finalStyleVar goast.Expr
	if staticStyle == "" && dynamicExpr != nil {
		ann := analysis.AnnotationFromExpression(*dynamicExpr)
		helperName := getSpecialisedHelperName(ann, "MergeStylesBytesArena", map[string]string{
			"string":            "StylesFromStringBytesArena",
			"map[string]string": "StylesFromStringMapBytesArena",
		})
		finalStyleVar = callHelperArena(helperName, sourceExprs[0])
	} else {
		finalStyleVar = callHelperArena("MergeStylesBytesArena", sourceExprs...)
	}

	return finalStyleVar, allStmts, allDiags
}

// applyShowDirective applies the p-show directive logic to hide elements when the
// condition is false. Uses AppendHiddenToStyleBytes for zero-allocation.
//
// Takes node (*ast_domain.TemplateNode) which contains the p-show directive.
// Takes styleVar (goast.Expr) which is the current style expression (*[]byte).
// Takes allStmts ([]goast.Stmt) which accumulates generated statements.
// Takes allDiags ([]*ast_domain.Diagnostic) which accumulates diagnostics.
//
// Returns goast.Expr which is the updated style variable (*[]byte).
// Returns []goast.Stmt which is the updated list of statements.
// Returns []*ast_domain.Diagnostic which is the updated list of diagnostics.
func (ae *attributeEmitter) applyShowDirective(
	node *ast_domain.TemplateNode,
	styleVar goast.Expr,
	allStmts []goast.Stmt,
	allDiags []*ast_domain.Diagnostic,
) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
	tempStyleVar := cachedIdent(ae.emitter.nextTempName())
	allStmts = append(allStmts, defineAndAssign(tempStyleVar.Name, styleVar))

	condGoExpr, condPrereqs, condDiags := ae.expressionEmitter.emit(node.GetDirective(ast_domain.DirectiveShow).Expression)
	allStmts = append(allStmts, condPrereqs...)
	allDiags = append(allDiags, condDiags...)
	condGoExpr = wrapInTruthinessCallIfNeeded(condGoExpr, node.GetDirective(ast_domain.DirectiveShow).Expression)

	ifStmt := &goast.IfStmt{
		Cond: &goast.UnaryExpr{Op: token.NOT, X: condGoExpr},
		Body: &goast.BlockStmt{List: []goast.Stmt{
			assignExpression(tempStyleVar.Name, callHelper("AppendHiddenToStyleBytes", tempStyleVar)),
		}},
	}
	allStmts = append(allStmts, ifStmt)

	return tempStyleVar, allStmts, allDiags
}

// buildStyleWithDirectWriter emits an escaped style attribute when the style buffer is
// non-nil.
//
// The writer takes ownership of the pooled buffer.
//
// Takes nodeVar (*goast.Ident) which names the node that receives the style.
// Takes styleVar (goast.Expr) which evaluates to a *[]byte holding the style.
//
// Returns []goast.Stmt which contains the generated statements.
func (ae *attributeEmitter) buildStyleWithDirectWriter(nodeVar *goast.Ident, styleVar goast.Expr) []goast.Stmt {
	bufferPointerVar := ae.emitter.nextTempName()
	bufferPointerIdent := cachedIdent(bufferPointerVar)

	return []goast.Stmt{
		defineAndAssign(bufferPointerVar, styleVar),
		ae.buildDirectWriterBlock(nodeVar, analysis.AttributeNameStyle, bufferPointerIdent, "AppendEscapePooledBytes"),
	}
}

// selectBuildStyleBytesHelper returns the appropriate fixed-arity
// BuildStyleStringBytesArena function name based on the number of parts. Uses fixed-arity
// arena functions to avoid variadic slice heap escape and eliminate sync.Pool
// allocations.
//
// Takes partCount (int) which is the number of string parts.
//
// Returns string which is the helper function name.
func selectBuildStyleBytesHelper(partCount int) string {
	switch partCount {
	case 2:
		return "BuildStyleStringBytes2Arena"
	case stylePartsCount3:
		return "BuildStyleStringBytes3Arena"
	case stylePartsCount4:
		return "BuildStyleStringBytes4Arena"
	default:
		return "BuildStyleStringBytesVArena"
	}
}

// selectResolveModulePathBytesHelper returns the name of the fixed-arity
// ResolveModulePathBytes*Arena helper for the given number of template-literal parts.
//
// Fixed arities avoid allocating a variadic argument slice when calling through a
// function variable.
//
// Takes partCount (int) which is the number of string parts.
//
// Returns string which is the helper function name.
// Returns bool which is false when no fixed-arity helper takes that many parts.
func selectResolveModulePathBytesHelper(partCount int) (string, bool) {
	switch partCount {
	case 2:
		return "ResolveModulePathBytes2Arena", true
	case stylePartsCount3:
		return "ResolveModulePathBytes3Arena", true
	case stylePartsCount4:
		return "ResolveModulePathBytes4Arena", true
	default:
		return "", false
	}
}
