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
	"piko.sh/piko/internal/generator/generator_domain/optimisation"
)

const (
	// classIfHelper is the runtime helper that returns a class when its condition holds.
	classIfHelper = "ClassIf"

	// classPartSeparator separates a lowered class part from the parts before it.
	classPartSeparator = " "
)

// emitClassPartsWriter lowers the class parts the optimisation stage folded.
//
// It writes the static class, then one ClassIf per part, each part after the first
// prefixed with a separator. The parts are in sorted class order, so their value
// prerequisites run in that order before any value is evaluated, as they do for the map
// literal.
//
// Takes nodeVar (*goast.Ident) which is the node to append AttributeWriters to.
// Takes folded (*optimisation.ClassParts) which is the folded class.
//
// Returns []goast.Stmt which contains the statements to emit.
// Returns []*ast_domain.Diagnostic which contains any diagnostics from the conditions.
func (ae *attributeEmitter) emitClassPartsWriter(nodeVar *goast.Ident, folded *optimisation.ClassParts) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	parts := make([]goast.Expr, 0, len(folded.Parts)+2)
	if folded.Static != "" {
		parts = append(parts, strLit(folded.Static))
	}

	var prereqs []goast.Stmt
	var diagnostics []*ast_domain.Diagnostic
	for _, part := range folded.Parts {
		conditionExpr, conditionPrereqs, conditionDiagnostics := ae.expressionEmitter.emit(part.Condition)
		prereqs = append(prereqs, conditionPrereqs...)
		diagnostics = append(diagnostics, conditionDiagnostics...)
		class := part.Class
		if len(parts) > 0 {
			class = classPartSeparator + part.Class
		}
		parts = append(parts, callHelper(classIfHelper, conditionExpr, strLit(class)))
	}

	parts = padClassParts(parts)
	return ae.buildClassWriterStmts(nodeVar, prereqs, selectBuildClassBytesHelper(len(parts)), parts...), diagnostics
}

// emitStringClassWriter merges a static class with a dynamic class expression the
// annotator proved to be a string, passing the static class, a separator and the operands
// of any string concatenation as joined class parts instead of boxing the concatenated
// string into the reflection-based merge.
//
// Takes nodeVar (*goast.Ident) which is the node to append AttributeWriters to.
// Takes staticClass (string) which is the static class value.
// Takes goExpr (goast.Expr) which is the emitted string expression.
// Takes prereqs ([]goast.Stmt) which run before the class is built.
//
// Returns []goast.Stmt which contains the statements to emit.
func (ae *attributeEmitter) emitStringClassWriter(nodeVar *goast.Ident, staticClass string, goExpr goast.Expr, prereqs []goast.Stmt) []goast.Stmt {
	parts := []goast.Expr{strLit(staticClass), strLit(classPartSeparator)}
	parts = appendConcatenationOperands(parts, goExpr)
	parts = padClassParts(parts)
	return ae.buildClassWriterStmts(nodeVar, prereqs, selectBuildClassBytesHelper(len(parts)), parts...)
}

// appendConcatenationOperands appends the operands of a string concatenation in order,
// looking through parentheses, or the expression itself when it is not a concatenation.
// Concatenation is associative, so joining the operands gives the same string.
//
// Takes parts ([]goast.Expr) which receives the operands.
// Takes goExpr (goast.Expr) which is a string-typed expression.
//
// Returns []goast.Expr which is parts with the operands appended.
func appendConcatenationOperands(parts []goast.Expr, goExpr goast.Expr) []goast.Expr {
	switch expression := goExpr.(type) {
	case *goast.ParenExpr:
		return appendConcatenationOperands(parts, expression.X)
	case *goast.BinaryExpr:
		if expression.Op == token.ADD {
			parts = appendConcatenationOperands(parts, expression.X)
			return appendConcatenationOperands(parts, expression.Y)
		}
	}
	return append(parts, goExpr)
}

// padClassParts pads class parts with empty strings to the next fixed-arity
// BuildClassBytes helper, which avoids the variadic helper's slice. An empty part joins
// to nothing.
//
// Takes parts ([]goast.Expr) which are the class parts.
//
// Returns []goast.Expr which has two, four, six or eight parts, or the original parts
// when there are more than eight.
func padClassParts(parts []goast.Expr) []goast.Expr {
	target := len(parts)
	switch {
	case target <= 2:
		target = 2
	case target > classPartsCount8:
		return parts
	case target%2 == 1:
		target++
	}
	for len(parts) < target {
		parts = append(parts, strLit(""))
	}
	return parts
}
