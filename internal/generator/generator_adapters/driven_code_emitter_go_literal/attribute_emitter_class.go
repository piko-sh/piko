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

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

// emitClassAttribute builds the class writer of a node with a dynamic class expression.
//
// It merges the static class the stage left raw in its merge form, using DirectWriter
// with *Bytes helpers for zero-allocation rendering. A class the stage folded into
// midend_dto.ClassParts lowers to its parts. Any other expression keeps its lowering. A
// static class without a dynamic expression is a static attribute the stage materialised
// and is not emitted here.
//
// Takes nodeVar (*goast.Ident) which is the node variable for AttributeWriters.
// Takes node (*ast_domain.TemplateNode) which holds the class attribute data.
//
// Returns []goast.Stmt which holds the built statements, or nil if the node has no
// dynamic class expression.
// Returns []*ast_domain.Diagnostic which holds any diagnostics from parsing dynamic
// expressions.
func (ae *attributeEmitter) emitClassAttribute(nodeVar *goast.Ident, node *ast_domain.TemplateNode) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	staticClass, dynamicExpr := analysis.WrittenClass(node)
	if dynamicExpr == nil {
		return nil, nil
	}

	if folded, ok := (*dynamicExpr).(*midend_dto.ClassParts); ok {
		return ae.emitClassPartsWriter(nodeVar, folded)
	}
	if staticClass == "" {
		return ae.emitDynamicOnlyClassWriter(nodeVar, *dynamicExpr)
	}

	return ae.emitMergedClassWriter(nodeVar, staticClass, *dynamicExpr)
}

// emitDynamicOnlyClassWriter creates a class attribute using DirectWriter for rendering
// without memory allocation.
//
// Takes nodeVar (*goast.Ident) which is the node to append AttributeWriters to.
// Takes dynamicExpr (ast_domain.Expression) which is the dynamic expression.
//
// Returns []goast.Stmt which contains the statements to emit.
// Returns []*ast_domain.Diagnostic which contains any diagnostics found.
func (ae *attributeEmitter) emitDynamicOnlyClassWriter(nodeVar *goast.Ident, dynamicExpr ast_domain.Expression) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	if tl, ok := dynamicExpr.(*ast_domain.TemplateLiteral); ok {
		parts, prereqs, diagnostics := ae.expressionEmitter.emitTemplateLiteralParts(tl)
		if len(parts) > 0 {
			parts = padClassParts(parts)
			return ae.buildClassWriterStmts(nodeVar, prereqs, selectBuildClassBytesHelper(len(parts)), parts...), diagnostics
		}
		return nil, diagnostics
	}

	goExpr, prereqs, diagnostics := ae.expressionEmitter.emit(dynamicExpr)
	ann := analysis.AnnotationFromExpression(dynamicExpr)

	if ann != nil && isExpressionStringType(ann.ResolvedType) {
		if parts := appendConcatenationOperands(nil, goExpr); len(parts) > 1 {
			parts = padClassParts(parts)
			return ae.buildClassWriterStmts(nodeVar, prereqs, selectBuildClassBytesHelper(len(parts)), parts...), diagnostics
		}
	}

	helperName := getSpecialisedHelperName(ann, mergeClassesBytesArenaHelper, map[string]string{
		"string":                 "ClassesFromStringBytesArena",
		"[]string":               "ClassesFromSliceBytesArena",
		"map[string]bool":        mergeClassesBytesArenaHelper,
		"map[string]interface{}": mergeClassesBytesArenaHelper,
	})

	return ae.buildClassWriterStmts(nodeVar, prereqs, helperName, goExpr), diagnostics
}

// emitMergedClassWriter creates a class attribute that combines static and dynamic values
// using DirectWriter for zero-allocation rendering.
//
// Takes nodeVar (*goast.Ident) which is the node to append AttributeWriters to.
// Takes staticClass (string) which is the static class value to merge.
// Takes dynamicExpr (ast_domain.Expression) which is the dynamic expression.
//
// Returns []goast.Stmt which contains the statements to emit.
// Returns []*ast_domain.Diagnostic which contains any diagnostics produced.
func (ae *attributeEmitter) emitMergedClassWriter(nodeVar *goast.Ident, staticClass string, dynamicExpr ast_domain.Expression) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	if tl, ok := dynamicExpr.(*ast_domain.TemplateLiteral); ok {
		parts, prereqs, diagnostics := ae.expressionEmitter.emitTemplateLiteralParts(tl)
		allParts := make([]goast.Expr, 0, len(parts)+2)
		allParts = append(allParts, strLit(staticClass), strLit(" "))
		allParts = append(allParts, parts...)
		allParts = padClassParts(allParts)
		return ae.buildClassWriterStmts(nodeVar, prereqs, selectBuildClassBytesHelper(len(allParts)), allParts...), diagnostics
	}

	goExpr, prereqs, diagnostics := ae.expressionEmitter.emit(dynamicExpr)
	if ann := analysis.AnnotationFromExpression(dynamicExpr); ann != nil && isExpressionStringType(ann.ResolvedType) {
		return ae.emitStringClassWriter(nodeVar, staticClass, goExpr, prereqs), diagnostics
	}

	return ae.buildClassWriterStmts(nodeVar, prereqs, mergeClassesBytesArenaHelper, strLit(staticClass), goExpr), diagnostics
}

// buildClassWriterStmts emits an arena-backed writer that HTML-escapes the class value at
// render time.
//
// Takes nodeVar (*goast.Ident) which is the node variable to attach writers to.
// Takes prereqs ([]goast.Stmt) which are statements to run before the helper.
// Takes helperName (string) which is the name of the *BytesArena helper function.
// Takes arguments (...goast.Expr) which are the arguments for the helper function.
//
// Returns []goast.Stmt which contains the generated statements.
func (ae *attributeEmitter) buildClassWriterStmts(nodeVar *goast.Ident, prereqs []goast.Stmt, helperName string, arguments ...goast.Expr) []goast.Stmt {
	bufferPointerVar := ae.emitter.nextTempName()
	bufferPointerIdent := cachedIdent(bufferPointerVar)

	statements := make([]goast.Stmt, 0, len(prereqs)+2)
	statements = append(statements, prereqs...)

	arenaArgs := make([]goast.Expr, 0, len(arguments)+1)
	arenaArgs = append(arenaArgs, cachedIdent(arenaVarName))
	arenaArgs = append(arenaArgs, arguments...) //nolint:gocritic // non-variadic + variadic append

	statements = append(statements,
		defineAndAssign(bufferPointerVar, &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(helperName)},
			Args: arenaArgs,
		}),
		ae.buildDirectWriterBlock(nodeVar, analysis.AttributeNameClass, bufferPointerIdent, "AppendEscapePooledBytes"),
	)

	return statements
}

// selectBuildClassBytesHelper returns the fixed-arity BuildClassBytesArena function name
// for the given part count. Uses fixed-arity arena functions to avoid variadic slice heap
// escape and remove sync.Pool churn.
//
// Takes partCount (int) which is the number of string parts.
//
// Returns string which is the helper function name.
func selectBuildClassBytesHelper(partCount int) string {
	switch partCount {
	case 2:
		return "BuildClassBytes2Arena"
	case classPartsCount4:
		return "BuildClassBytes4Arena"
	case classPartsCount6:
		return "BuildClassBytes6Arena"
	case classPartsCount8:
		return "BuildClassBytes8Arena"
	default:
		return "BuildClassBytesVArena"
	}
}
