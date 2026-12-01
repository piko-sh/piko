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
	"piko.sh/piko/internal/generator/generator_domain/optimisation"
)

const (
	// styleDeclarations2Helper writes up to two sorted style declarations.
	styleDeclarations2Helper = "StyleDeclarations2Arena"

	// styleDeclarations4Helper writes up to four sorted style declarations.
	styleDeclarations4Helper = "StyleDeclarations4Arena"

	// styleDeclarationsVHelper writes any number of sorted style declarations.
	styleDeclarationsVHelper = "StyleDeclarationsVArena"

	// styleDeclarationsPairs2 is the declaration count of StyleDeclarations2Arena.
	styleDeclarationsPairs2 = 2

	// styleDeclarationsPairs4 is the declaration count of StyleDeclarations4Arena.
	styleDeclarationsPairs4 = 4
)

// styleDeclaration holds a CSS property name and its static value or emitted dynamic
// expression.
type styleDeclaration struct {
	// value is the Go expression of the property value.
	value goast.Expr

	// name is the property name as written to the style attribute.
	name string
}

// emitStyleDeclarations lowers the style declarations the optimisation stage folded to
// one declarations writer. The declarations are sorted by property name, and the values
// the object set follow its sorted key order, so their prerequisites run in the order the
// map literal evaluates them.
//
// Takes folded (*optimisation.StyleDeclarations) which is the folded style.
//
// Returns goast.Expr which is the *[]byte style expression.
// Returns []goast.Stmt which holds the value prerequisites.
// Returns []*ast_domain.Diagnostic which holds any diagnostics from the values.
func (ae *attributeEmitter) emitStyleDeclarations(folded *optimisation.StyleDeclarations) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
	declarations := make([]styleDeclaration, 0, len(folded.Declarations))
	var prereqs []goast.Stmt
	var diagnostics []*ast_domain.Diagnostic
	for _, declaration := range folded.Declarations {
		valueExpr, valuePrereqs, valueDiagnostics := ae.expressionEmitter.emit(declaration.Value)
		prereqs = append(prereqs, valuePrereqs...)
		diagnostics = append(diagnostics, valueDiagnostics...)
		declarations = append(declarations, styleDeclaration{name: declaration.Property, value: valueExpr})
	}
	return styleDeclarationsCall(declarations), prereqs, diagnostics
}

// styleDeclarationsCall builds the call that writes the declarations, padding to the next
// fixed arity with empty declarations, which write nothing.
//
// Takes declarations ([]styleDeclaration) which are the sorted declarations.
//
// Returns goast.Expr which is the helper call.
func styleDeclarationsCall(declarations []styleDeclaration) goast.Expr {
	helperName := styleDeclarationsVHelper
	target := len(declarations)
	switch {
	case target <= styleDeclarationsPairs2:
		helperName, target = styleDeclarations2Helper, styleDeclarationsPairs2
	case target <= styleDeclarationsPairs4:
		helperName, target = styleDeclarations4Helper, styleDeclarationsPairs4
	}

	arguments := make([]goast.Expr, 0, 2*target)
	for _, declaration := range declarations {
		arguments = append(arguments, strLit(declaration.name), declaration.value)
	}
	for len(arguments) < 2*target {
		arguments = append(arguments, strLit(""))
	}
	return callHelperArena(helperName, arguments...)
}
