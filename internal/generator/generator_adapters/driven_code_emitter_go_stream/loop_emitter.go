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
	"context"
	"fmt"
	goast "go/ast"
	"go/token"
	"slices"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/typefacts"
)

// emitForLoop reconstructs a loop with overflow-guarded slices.Grow pre-sizing from
// OpForBegin through its matching OpForEnd.
//
// Takes start (int) which indexes the first operation to emit.
//
// Returns []goast.Stmt which renders the loop.
// Returns int which indexes the next unconsumed operation.
// Returns error when the loop cannot be emitted.
func (state *streamEmitState) emitForLoop(ctx context.Context, start int) ([]goast.Stmt, int, error) {
	if state.controlDepth >= maxStreamControlDepth {
		return nil, start, fmt.Errorf("for nesting exceeded %d: %w", maxStreamControlDepth, midend_dto.ErrUnbalancedControlFlow)
	}
	state.controlDepth++
	defer func() { state.controlDepth-- }()

	op := state.program.Ops[start]
	if int(op.MetaIndex) >= len(state.program.ForMetas) {
		return nil, start, fmt.Errorf("op %d ForMetas index %d: %w", start, op.MetaIndex, ErrOutOfBoundsMetaIndex)
	}
	meta := state.program.ForMetas[op.MetaIndex]

	state.pushOuterScope()
	state.bindOuter(meta.IndexVar)
	state.bindOuter(meta.ItemVar)
	if meta.IsMap {
		state.bindOuter(mapKeyFallbackName)
	}
	bodyStmts, cursor, err := state.emitOpSequence(ctx, start+1, len(state.program.Ops))
	state.popOuterScope()
	if err != nil {
		return nil, cursor, err
	}
	if cursor >= len(state.program.Ops) || state.program.Ops[cursor].Kind != midend_dto.OpForEnd {
		return nil, cursor, fmt.Errorf("missing OpForEnd for loop opened at op %d: %w", start, midend_dto.ErrUnbalancedControlFlow)
	}

	effectiveMeta := pruneUnusedLoopVars(meta, bodyStmts)
	bodyStmts = slices.Concat([]goast.Stmt{state.buildBodyLimitGuard()}, bodyStmts)
	iterExpr, prereqs := state.emitExpr(effectiveMeta.Iterable)
	iterIdent, bindStmts := state.ensureSimpleIdent(iterExpr)
	statements := slices.Concat(prereqs, bindStmts)

	switch {
	case effectiveMeta.IsIntRange:
		statements = append(statements, state.buildIntRangeLoop(iterIdent, effectiveMeta, bodyStmts)...)
	case effectiveMeta.IsMap:
		statements = append(statements, state.buildMapLoop(iterIdent, effectiveMeta, bodyStmts)...)
	default:
		statements = append(statements, state.buildSliceLoop(iterIdent, effectiveMeta, bodyStmts)...)
	}
	return statements, cursor + 1, nil
}

// buildBodyLimitGuard emits a body size check at the start of each loop iteration.
//
// A non-positive cap disables the check. Checking before the body prevents continue from
// skipping the limit. When a loop stops at the cap, the renderer fails the response
// because the body exceeds the limit.
//
// Returns goast.Stmt which breaks the loop when the body exceeds a positive cap.
func (state *streamEmitState) buildBodyLimitGuard() goast.Stmt {
	maxBodyBytes := &goast.SelectorExpr{X: state.emitCtxIdent, Sel: ident("MaxBodyBytes")}
	capIsSet := &goast.BinaryExpr{X: maxBodyBytes, Op: token.GTR, Y: intLit(0)}
	bodyLength := &goast.CallExpr{Fun: ident(builtinLenName), Args: []goast.Expr{state.bufIdent}}
	bodyIsOverCap := &goast.BinaryExpr{X: bodyLength, Op: token.GTR, Y: maxBodyBytes}
	return &goast.IfStmt{
		Cond: &goast.BinaryExpr{X: capIsSet, Op: token.LAND, Y: bodyIsOverCap},
		Body: &goast.BlockStmt{List: []goast.Stmt{&goast.BranchStmt{Tok: token.BREAK}}},
	}
}

// buildIntRangeLoop emits an overflow-guarded pre-grow and integer range loop.
//
// Takes iterIdent (*goast.Ident) which names the evaluated iterable.
// Takes meta (midend_dto.StreamForMeta) which describes the iteration and loop variables.
// Takes bodyStmts ([]goast.Stmt) which holds the generated body statements.
//
// Returns []goast.Stmt which iterates over the integer range.
func (state *streamEmitState) buildIntRangeLoop(
	iterIdent *goast.Ident,
	meta midend_dto.StreamForMeta,
	bodyStmts []goast.Stmt,
) []goast.Stmt {
	statements := make([]goast.Stmt, 0, 2)
	if canPreGrowLoop(meta.StaticBodyBytes) {
		statements = append(statements, state.buildGuardedLoopGrow(castToType("int", iterIdent), meta.StaticBodyBytes))
	}

	loopVar := meta.IndexVar
	if loopVar == "" {
		loopVar = meta.ItemVar
	}
	if meta.IndexVar != "" && meta.ItemVar != "" && meta.IndexVar != meta.ItemVar {
		bodyStmts = append([]goast.Stmt{defineVar(meta.ItemVar, ident(meta.IndexVar))}, bodyStmts...)
	}
	statements = append(statements, buildRangeStmt(loopVar, "", iterIdent, bodyStmts))
	return statements
}

// buildSliceLoop emits an overflow-guarded pre-grow and slice/array/string loop.
//
// Takes iterIdent (*goast.Ident) which names the evaluated iterable.
// Takes meta (midend_dto.StreamForMeta) which describes the iteration and loop variables.
// Takes bodyStmts ([]goast.Stmt) which holds the generated body statements.
//
// Returns []goast.Stmt which iterates over the sequence.
func (state *streamEmitState) buildSliceLoop(
	iterIdent *goast.Ident,
	meta midend_dto.StreamForMeta,
	bodyStmts []goast.Stmt,
) []goast.Stmt {
	statements := make([]goast.Stmt, 0, 2)
	if canPreGrowLoop(meta.StaticBodyBytes) {
		lenExpr := &goast.CallExpr{Fun: ident(builtinLenName), Args: []goast.Expr{iterIdent}}
		statements = append(statements, state.buildGuardedLoopGrow(lenExpr, meta.StaticBodyBytes))
	}
	statements = append(statements, buildRangeStmt(meta.IndexVar, meta.ItemVar, iterIdent, bodyStmts))
	return statements
}

// buildMapLoop emits a map loop that visits keys in sorted order.
//
// Map literals with predeclared ordered keys use direct sorting. Named map types and
// other key types use the runtime sorter.
//
// Takes iterIdent (*goast.Ident) which names the evaluated iterable.
// Takes meta (midend_dto.StreamForMeta) which describes the loop variables and size hint.
// Takes bodyStmts ([]goast.Stmt) which holds the generated loop body.
//
// Returns []goast.Stmt which iterates over the map.
func (state *streamEmitState) buildMapLoop(
	iterIdent *goast.Ident,
	meta midend_dto.StreamForMeta,
	bodyStmts []goast.Stmt,
) []goast.Stmt {
	inner := make([]goast.Stmt, 0, mapLoopInnerBaseCap)
	if canPreGrowLoop(meta.StaticBodyBytes) {
		lenExpr := &goast.CallExpr{Fun: ident(builtinLenName), Args: []goast.Expr{iterIdent}}
		inner = append(inner, state.buildGuardedLoopGrow(lenExpr, meta.StaticBodyBytes))
	}

	mapType, hasMapType := extractMapType(meta.IterableAnnotation)
	if !hasMapType || !isOrderedKeyType(mapType.Key) {
		if !hasMapType && !isAnnotatedMapCollection(meta.IterableAnnotation) {
			inner = append(inner, buildRangeStmt(meta.IndexVar, meta.ItemVar, iterIdent, bodyStmts))
			return []goast.Stmt{wrapNonNilCheck(iterIdent, inner)}
		}
		keysVar := ident(state.nextTempName())
		inner = append(inner,
			defineVar(keysVar.Name, callRuntime("SortedMapKeys", iterIdent)),
			state.buildSortedKeyRange(iterIdent, keysVar, meta, bodyStmts),
		)
		return []goast.Stmt{wrapNonNilCheck(iterIdent, inner)}
	}

	keysVar := ident(state.nextTempName())
	keyTemp := ident(state.nextTempName())
	inner = append(inner,
		defineVar(keysVar.Name, &goast.CallExpr{
			Fun: ident("make"),
			Args: []goast.Expr{
				&goast.ArrayType{Elt: mapType.Key},
				intLit(0),
				&goast.CallExpr{Fun: ident(builtinLenName), Args: []goast.Expr{iterIdent}},
			},
		}),
		&goast.RangeStmt{
			Key: keyTemp,
			Tok: token.DEFINE,
			X:   iterIdent,
			Body: &goast.BlockStmt{
				List: []goast.Stmt{
					&goast.AssignStmt{
						Lhs: []goast.Expr{keysVar},
						Tok: token.ASSIGN,
						Rhs: []goast.Expr{
							&goast.CallExpr{Fun: ident("append"), Args: []goast.Expr{keysVar, keyTemp}},
						},
					},
				},
			},
		},
	)
	state.requireImport(slicesImportPath, slicesImportPath)
	inner = append(inner,
		&goast.ExprStmt{
			X: &goast.CallExpr{
				Fun:  &goast.SelectorExpr{X: ident(slicesImportPath), Sel: ident("Sort")},
				Args: []goast.Expr{keysVar},
			},
		},
		state.buildSortedKeyRange(iterIdent, keysVar, meta, bodyStmts),
	)
	return []goast.Stmt{wrapNonNilCheck(iterIdent, inner)}
}

// buildSortedKeyRange ranges over sorted map keys, binding the key variable and, when the
// loop reads it, looking up the item for each key.
//
// Takes iterIdent (*goast.Ident) which names the evaluated map.
// Takes keysVar (*goast.Ident) which names the sorted key slice.
// Takes meta (midend_dto.StreamForMeta) which describes the loop variables.
// Takes bodyStmts ([]goast.Stmt) which holds the generated body statements.
//
// Returns goast.Stmt which is the range loop over the sorted keys.
func (*streamEmitState) buildSortedKeyRange(
	iterIdent *goast.Ident,
	keysVar *goast.Ident,
	meta midend_dto.StreamForMeta,
	bodyStmts []goast.Stmt,
) goast.Stmt {
	keyVarName := resolveMapLoopKeyVar(meta)
	loopBody := bodyStmts
	if meta.ItemVar != "" && meta.ItemVar != identBlank {
		lookupStmt := defineVar(meta.ItemVar, &goast.IndexExpr{X: iterIdent, Index: ident(keyVarName)})
		loopBody = append([]goast.Stmt{lookupStmt}, bodyStmts...)
	}
	return buildRangeStmt(identBlank, keyVarName, keysVar, loopBody)
}

// buildGuardedLoopGrow guards buffer growth against overflow and the loop size limit.
//
// Takes countExpr (goast.Expr) which evaluates to the iteration count.
// Takes staticBytes (int) which counts literal bytes per iteration.
//
// Returns goast.Stmt which reserves bounded space or is nil when preallocation is
// disabled.
func (state *streamEmitState) buildGuardedLoopGrow(countExpr goast.Expr, staticBytes int) goast.Stmt {
	if !canPreGrowLoop(staticBytes) {
		return nil
	}
	state.requireImport(slicesImportPath, slicesImportPath)
	countVar := ident(state.nextTempName())
	maxCount := maxLoopPreGrowBytes / staticBytes

	return &goast.IfStmt{
		Init: defineVar(countVar.Name, countExpr),
		Cond: &goast.BinaryExpr{
			X:  &goast.BinaryExpr{X: countVar, Op: token.GTR, Y: intLit(0)},
			Op: token.LAND,
			Y:  &goast.BinaryExpr{X: countVar, Op: token.LEQ, Y: intLit(maxCount)},
		},
		Body: &goast.BlockStmt{
			List: []goast.Stmt{
				state.growLocalBuf(&goast.BinaryExpr{
					X:  countVar,
					Op: token.MUL,
					Y:  intLit(staticBytes),
				}),
			},
		},
	}
}

// canPreGrowLoop reports whether staticBytes is within the bounded loop pre-grow range.
//
// Takes staticBytes (int) which counts literal bytes per iteration.
//
// Returns bool which is true when the loop may grow its buffer up front.
func canPreGrowLoop(staticBytes int) bool {
	return staticBytes > 0 && staticBytes <= maxLoopPreGrowBytes
}

// pruneUnusedLoopVars clears range variable names that the loop body never reads.
//
// Takes meta (midend_dto.StreamForMeta) which describes the operation.
// Takes bodyStmts ([]goast.Stmt) which holds the generated body statements.
//
// Returns midend_dto.StreamForMeta which retains only referenced loop variable names.
func pruneUnusedLoopVars(meta midend_dto.StreamForMeta, bodyStmts []goast.Stmt) midend_dto.StreamForMeta {
	reads, _ := collectBodyIdentifiers(bodyStmts)
	if meta.IndexVar != "" && meta.IndexVar != identBlank && !reads[meta.IndexVar] {
		meta.IndexVar = ""
	}
	if meta.ItemVar != "" && meta.ItemVar != identBlank && !reads[meta.ItemVar] {
		meta.ItemVar = ""
	}
	return meta
}

// extractMapType returns the Go MapType from annotation when available.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which describes the resolved
// expression type.
//
// Returns *goast.MapType which describes the map type.
// Returns bool which reports whether a map type was found.
func extractMapType(annotation *ast_domain.GoGeneratorAnnotation) (*goast.MapType, bool) {
	if annotation == nil || annotation.ResolvedType == nil {
		return nil, false
	}
	mapType, ok := annotation.ResolvedType.TypeExpression.(*goast.MapType)
	return mapType, ok
}

// isOrderedKeyType reports whether keyType is a predeclared cmp.Ordered type.
//
// Takes keyType (goast.Expr) which specifies the map key type.
//
// Returns bool which is true when the keys can be sorted directly.
func isOrderedKeyType(keyType goast.Expr) bool {
	id, ok := keyType.(*goast.Ident)
	if !ok {
		return false
	}
	switch typefacts.BasicKind(id.Name) {
	case typefacts.KindString, typefacts.KindSignedInteger, typefacts.KindUnsignedInteger, typefacts.KindFloat:
		return true
	default:
		return false
	}
}

// resolveMapLoopKeyVar picks the loop key variable for deterministic map loops.
//
// Takes meta (midend_dto.StreamForMeta) which describes the operation.
//
// Returns string which names the key used for map iteration.
func resolveMapLoopKeyVar(meta midend_dto.StreamForMeta) string {
	if meta.IndexVar != "" && meta.IndexVar != identBlank {
		return meta.IndexVar
	}
	if meta.ItemVar != "" && meta.ItemVar != identBlank {
		return mapKeyFallbackName
	}
	return identBlank
}

// buildRangeStmt constructs a Go range loop, omitting unused key/value idents.
//
// Takes keyVar (string) which names the range key.
// Takes valueVar (string) which names the range value.
// Takes iterExpr (goast.Expr) which evaluates to the iterable.
// Takes body ([]goast.Stmt) which holds the body to process.
//
// Returns *goast.RangeStmt which iterates over the supplied expression.
func buildRangeStmt(keyVar, valueVar string, iterExpr goast.Expr, body []goast.Stmt) *goast.RangeStmt {
	hasKey := keyVar != "" && keyVar != identBlank
	hasValue := valueVar != "" && valueVar != identBlank

	stmt := &goast.RangeStmt{
		X:    iterExpr,
		Body: &goast.BlockStmt{List: body},
	}
	switch {
	case hasKey && hasValue:
		stmt.Key = ident(keyVar)
		stmt.Value = ident(valueVar)
		stmt.Tok = token.DEFINE
	case hasKey:
		stmt.Key = ident(keyVar)
		stmt.Tok = token.DEFINE
	case hasValue:
		stmt.Key = ident(identBlank)
		stmt.Value = ident(valueVar)
		stmt.Tok = token.DEFINE
	}
	return stmt
}

// wrapNonNilCheck wraps statements in if target != nil { ... }.
//
// Takes target (*goast.Ident) which supplies the operand of the nil check.
// Takes statements ([]goast.Stmt) which contains the statements to process.
//
// Returns goast.Stmt which runs the statements when the target is non-nil.
func wrapNonNilCheck(target *goast.Ident, statements []goast.Stmt) goast.Stmt {
	return &goast.IfStmt{
		Cond: &goast.BinaryExpr{X: target, Op: token.NEQ, Y: ident(identNil)},
		Body: &goast.BlockStmt{List: statements},
	}
}

// isAnnotatedMapCollection reports whether the annotator classified the iterable as a
// map, which covers named map types whose type expression is not a map literal type.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which describes the iterable.
//
// Returns bool which is true for a map collection.
func isAnnotatedMapCollection(annotation *ast_domain.GoGeneratorAnnotation) bool {
	return annotation != nil && annotation.CollectionKind == ast_domain.CollectionMap
}
