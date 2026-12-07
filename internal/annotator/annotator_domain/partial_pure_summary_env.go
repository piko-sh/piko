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

	"piko.sh/piko/internal/annotator/annotator_dto"
)

// envBinding holds one staged variable update for parallel assignments and multi-name
// declarations.
type envBinding struct {
	// value is the lowered expression bound to name, or nil when invalidated.
	value *annotator_dto.PureValueExpr

	// name is the local variable identifier to bind.
	name string
}

// envUndoEntry records a binding before an update, including whether the name existed.
type envUndoEntry struct {
	// previousValue is the value stored under name before modification.
	previousValue *annotator_dto.PureValueExpr

	// name is the modified variable identifier.
	name string

	// existed reports whether name was present in environment before modification.
	existed bool
}

// applyRenderAssign updates local bindings for a Render assignment.
//
// Parallel assignments read the previous bindings. A mismatch between target and value
// counts invalidates each target with an identifiable root.
//
// Takes stmt (*goast.AssignStmt) which is the assignment statement.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which stores the bindings.
//
// Returns bool which is false for unsupported assignment operators.
func (b *pureSummaryBuilder) applyRenderAssign(stmt *goast.AssignStmt, environment map[string]*annotator_dto.PureValueExpr) bool {
	if stmt.Tok != token.DEFINE && stmt.Tok != token.ASSIGN {
		return false
	}
	if len(stmt.Lhs) != len(stmt.Rhs) {
		for _, lhs := range stmt.Lhs {
			invalidateEnvRoot(environment, lhs)
		}
		return true
	}
	if len(stmt.Lhs) == 1 {
		b.applySingleRenderBinding(stmt.Lhs[0], stmt.Rhs[0], environment)
		return true
	}
	updates := make([]envBinding, 0, len(stmt.Lhs))
	for index, lhs := range stmt.Lhs {
		if update, hasUpdate := b.stageRenderBinding(lhs, stmt.Rhs[index], environment); hasUpdate {
			updates = append(updates, update)
		}
	}
	for _, update := range updates {
		environment[update.name] = update.value
	}
	return true
}

// applySingleRenderBinding updates one local binding in Render.
//
// Takes lhs (goast.Expr) which is the assignment target.
// Takes rhs (goast.Expr) which is the assigned expression.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which receives the binding.
func (b *pureSummaryBuilder) applySingleRenderBinding(
	lhs, rhs goast.Expr,
	environment map[string]*annotator_dto.PureValueExpr,
) {
	if update, hasUpdate := b.stageRenderBinding(lhs, rhs, environment); hasUpdate {
		environment[update.name] = update.value
	}
}

// stageRenderBinding computes a binding from the current environment without changing the
// map.
//
// Takes lhs (goast.Expr) which is the assignment target.
// Takes rhs (goast.Expr) which is the assigned expression.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds prior bindings.
//
// Returns envBinding which names the target and holds its lowered value. A nil value
// invalidates the target binding.
// Returns bool which is false when the assignment targets the blank identifier or has no
// root identifier.
func (b *pureSummaryBuilder) stageRenderBinding(
	lhs, rhs goast.Expr,
	environment map[string]*annotator_dto.PureValueExpr,
) (envBinding, bool) {
	ident, ok := unwrapParens(lhs).(*goast.Ident)
	if !ok {
		root := exprRootIdentName(lhs)
		if root == "" || root == sideEffectImportName {
			return envBinding{value: nil, name: ""}, false
		}
		return envBinding{value: nil, name: root}, true
	}
	if ident.Name == sideEffectImportName {
		return envBinding{value: nil, name: ""}, false
	}
	b.nodeBudget = maxPureSummaryNodes
	value, lowered := b.lowerExpr(rhs, environment, 0)
	if !lowered {
		value = nil
	}
	return envBinding{value: value, name: ident.Name}, true
}

// applyRenderDecl updates environment for a straight-line local var or const declaration
// in Render.
//
// Takes decl (goast.Decl) which is the local declaration.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which stores the bindings.
//
// Returns bool which is false for non-general declarations.
func (b *pureSummaryBuilder) applyRenderDecl(decl goast.Decl, environment map[string]*annotator_dto.PureValueExpr) bool {
	genDecl, ok := decl.(*goast.GenDecl)
	if !ok {
		return false
	}
	for _, spec := range genDecl.Specs {
		valueSpec, isValue := spec.(*goast.ValueSpec)
		if !isValue {
			continue
		}
		b.applyRenderValueSpec(valueSpec, environment)
	}
	return true
}

// applyRenderValueSpec binds names from one local ValueSpec into environment.
//
// Takes spec (*goast.ValueSpec) which holds the declared names and optional initialisers.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which stores the bindings.
func (b *pureSummaryBuilder) applyRenderValueSpec(spec *goast.ValueSpec, environment map[string]*annotator_dto.PureValueExpr) {
	if len(spec.Names) == 1 {
		ident := spec.Names[0]
		if ident.Name == sideEffectImportName {
			return
		}
		environment[ident.Name] = b.lowerRenderSpecValue(spec, 0, environment)
		return
	}
	updates := make([]envBinding, 0, len(spec.Names))
	for index, ident := range spec.Names {
		if ident.Name == sideEffectImportName {
			continue
		}
		updates = append(updates, envBinding{
			value: b.lowerRenderSpecValue(spec, index, environment),
			name:  ident.Name,
		})
	}
	for _, update := range updates {
		environment[update.name] = update.value
	}
}

// lowerRenderSpecValue lowers one initialiser in a Render ValueSpec against environment.
//
// Takes spec (*goast.ValueSpec) which holds the declared initialisers.
// Takes index (int) which indexes the name being bound.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds prior bindings.
//
// Returns *annotator_dto.PureValueExpr which is the lowered value, or nil if absent or
// unlowerable.
func (b *pureSummaryBuilder) lowerRenderSpecValue(
	spec *goast.ValueSpec,
	index int,
	environment map[string]*annotator_dto.PureValueExpr,
) *annotator_dto.PureValueExpr {
	if index >= len(spec.Values) {
		return nil
	}
	b.nodeBudget = maxPureSummaryNodes
	value, lowered := b.lowerExpr(spec.Values[index], environment, 0)
	if !lowered {
		return nil
	}
	return value
}

// lowerHelperAssign binds local variables in a helper and continues lowering rest.
//
// Takes stmt (*goast.AssignStmt) which is the assignment statement.
// Takes rest ([]goast.Stmt) which are the statements following stmt.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds local names.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerHelperAssign(
	stmt *goast.AssignStmt,
	rest []goast.Stmt,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	if (stmt.Tok != token.DEFINE && stmt.Tok != token.ASSIGN) || len(stmt.Lhs) != len(stmt.Rhs) {
		return nil, false
	}
	if environment == nil {
		environment = make(map[string]*annotator_dto.PureValueExpr, len(stmt.Lhs))
	}
	if len(stmt.Lhs) == 1 {
		return b.lowerSingleHelperAssign(stmt.Lhs[0], stmt.Rhs[0], rest, environment, depth)
	}
	updates := make([]envBinding, 0, len(stmt.Lhs))
	for index, lhs := range stmt.Lhs {
		ident, ok := unwrapParens(lhs).(*goast.Ident)
		if !ok {
			return nil, false
		}
		value, lowered := b.lowerExpr(stmt.Rhs[index], environment, depth)
		if !lowered {
			return nil, false
		}
		if ident.Name != sideEffectImportName {
			updates = append(updates, envBinding{value: value, name: ident.Name})
		}
	}
	undo := applyEnvBindings(environment, updates, nil)
	result, resultOK := b.lowerStmtsToPureExpr(rest, environment, depth)
	restoreEnvBindings(environment, undo)
	return result, resultOK
}

// lowerSingleHelperAssign lowers the remaining statements with one temporary binding.
//
// Takes lhs (goast.Expr) which is the single assignment target.
// Takes rhs (goast.Expr) which is the assigned expression.
// Takes rest ([]goast.Stmt) which are the statements following the assignment.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds local names.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerSingleHelperAssign(
	lhs, rhs goast.Expr,
	rest []goast.Stmt,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	ident, ok := unwrapParens(lhs).(*goast.Ident)
	if !ok {
		return nil, false
	}
	value, lowered := b.lowerExpr(rhs, environment, depth)
	if !lowered {
		return nil, false
	}
	if ident.Name == sideEffectImportName {
		return b.lowerStmtsToPureExpr(rest, environment, depth)
	}
	previousValue, existed := environment[ident.Name]
	environment[ident.Name] = value
	result, resultOK := b.lowerStmtsToPureExpr(rest, environment, depth)
	if existed {
		environment[ident.Name] = previousValue
	} else {
		delete(environment, ident.Name)
	}
	return result, resultOK
}

// lowerHelperDecl binds local const or var declarations in a helper and continues
// lowering rest.
//
// Takes decl (goast.Decl) which is the local declaration.
// Takes rest ([]goast.Stmt) which are the statements following decl.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which holds local names.
// Takes depth (int) which tracks helper call depth.
//
// Returns *annotator_dto.PureValueExpr which holds the lowered expression.
// Returns bool which reports whether lowering succeeded.
func (b *pureSummaryBuilder) lowerHelperDecl(
	decl goast.Decl,
	rest []goast.Stmt,
	environment map[string]*annotator_dto.PureValueExpr,
	depth int,
) (*annotator_dto.PureValueExpr, bool) {
	genDecl, ok := decl.(*goast.GenDecl)
	if !ok {
		return nil, false
	}
	if environment == nil {
		environment = make(map[string]*annotator_dto.PureValueExpr, len(genDecl.Specs))
	}
	var undo []envUndoEntry
	for _, spec := range genDecl.Specs {
		var specOK bool
		undo, specOK = b.applyHelperValueSpec(spec, environment, undo, depth)
		if !specOK {
			restoreEnvBindings(environment, undo)
			return nil, false
		}
	}
	result, resultOK := b.lowerStmtsToPureExpr(rest, environment, depth)
	restoreEnvBindings(environment, undo)
	return result, resultOK
}

// applyHelperValueSpec binds a declaration and records the previous bindings.
//
// Takes spec (goast.Spec) which must declare one value per name.
// Takes environment (map[string]*annotator_dto.PureValueExpr) which is updated in place.
// Takes undo ([]envUndoEntry) which accumulates mutations for rollback.
// Takes depth (int) which tracks helper call depth.
//
// Returns []envUndoEntry which includes the prior bindings needed to undo the updates.
// Returns bool which is false when spec cannot be lowered.
func (b *pureSummaryBuilder) applyHelperValueSpec(
	spec goast.Spec,
	environment map[string]*annotator_dto.PureValueExpr,
	undo []envUndoEntry,
	depth int,
) ([]envUndoEntry, bool) {
	valueSpec, isValue := spec.(*goast.ValueSpec)
	if !isValue || len(valueSpec.Names) != len(valueSpec.Values) {
		return undo, false
	}
	if len(valueSpec.Names) == 1 {
		value, lowered := b.lowerExpr(valueSpec.Values[0], environment, depth)
		if !lowered {
			return undo, false
		}
		name := valueSpec.Names[0].Name
		if name == sideEffectImportName {
			return undo, true
		}
		previousValue, existed := environment[name]
		undo = append(undo, envUndoEntry{previousValue: previousValue, name: name, existed: existed})
		environment[name] = value
		return undo, true
	}
	updates := make([]envBinding, 0, len(valueSpec.Names))
	for index, ident := range valueSpec.Names {
		value, lowered := b.lowerExpr(valueSpec.Values[index], environment, depth)
		if !lowered {
			return undo, false
		}
		if ident.Name != sideEffectImportName {
			updates = append(updates, envBinding{value: value, name: ident.Name})
		}
	}
	return applyEnvBindings(environment, updates, undo), true
}

// applyEnvBindings applies staged updates in order and records each previous binding.
//
// Takes environment (map[string]*annotator_dto.PureValueExpr) which is updated in place.
// Takes updates ([]envBinding) which holds the staged bindings in order.
// Takes undo ([]envUndoEntry) which receives the prior values.
//
// Returns []envUndoEntry which includes one new entry per update.
func applyEnvBindings(
	environment map[string]*annotator_dto.PureValueExpr,
	updates []envBinding,
	undo []envUndoEntry,
) []envUndoEntry {
	for _, update := range updates {
		previousValue, existed := environment[update.name]
		undo = append(undo, envUndoEntry{previousValue: previousValue, name: update.name, existed: existed})
		environment[update.name] = update.value
	}
	return undo
}

// restoreEnvBindings undoes updates in reverse order so repeated names regain their
// original bindings.
//
// Takes environment (map[string]*annotator_dto.PureValueExpr) which is restored in place.
// Takes undo ([]envUndoEntry) which holds the mutations in application order.
func restoreEnvBindings(environment map[string]*annotator_dto.PureValueExpr, undo []envUndoEntry) {
	for _, entry := range slices.Backward(undo) {
		if entry.existed {
			environment[entry.name] = entry.previousValue
		} else {
			delete(environment, entry.name)
		}
	}
}
