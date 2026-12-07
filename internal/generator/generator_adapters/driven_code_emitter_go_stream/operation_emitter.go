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
	"maps"
	"slices"
	"strconv"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/typefacts"
)

const (
	// streamTempPrefix names temporary variables local to pikoDirectBody.
	streamTempPrefix = "_ps"

	// commentOpenPrefix marks the start of an HTML comment.
	commentOpenPrefix = "<!--"

	// commentCloseSuffix marks the end of an HTML comment.
	commentCloseSuffix = "-->"

	// defaultHrefAttrName is the fallback attribute name for OpLocaleHref.
	defaultHrefAttrName = "href"

	// float32BitSize is the bit width passed to strconv.AppendFloat for float32 values.
	float32BitSize = 32

	// float64BitSize is the bit width passed to strconv.AppendFloat.
	float64BitSize = 64

	// mapKeyFallbackName is used when a map loop reads items without an index.
	mapKeyFallbackName = "_pikoKey"

	// maxStreamControlDepth bounds nested OpIf/OpFor reconstruction depth.
	maxStreamControlDepth = 512

	// programBodyBookkeepingStmts counts initLocalBuf, growLocalBuf and flushLocalBuf around
	// the emitted ops.
	programBodyBookkeepingStmts = 3

	// mapLoopInnerBaseCap is the base statement capacity inside a nil-checked deterministic
	// map loop.
	mapLoopInnerBaseCap = 5

	// localeHrefExtraStmts counts flush barrier and attribute append statements emitted for
	// OpLocaleHref.
	localeHrefExtraStmts = 6

	// builtinLenName is Go's predeclared len builtin identifier.
	builtinLenName = "len"
)

// streamEmitState holds mutable per-emission counters and collected imports while
// translating one StreamProgram.
type streamEmitState struct {
	// program is the immutable flat stream IR being emitted.
	program *midend_dto.StreamProgram

	// options holds caller callbacks and configuration.
	options *StreamEmitOptions

	// coldCollector gathers file-local //go:noinline cold helpers for this emission.
	coldCollector *coldOutlineCollector

	// emitCtxIdent is the DirectEmitContext parameter identifier (typically ec).
	emitCtxIdent *goast.Ident

	// bufIdent is the register-cached local byte slice identifier (b).
	bufIdent *goast.Ident

	// arenaIdent is the RenderArena identifier when CapNeedsArena is set.
	arenaIdent *goast.Ident

	// requiredImports maps import paths to qualifiers referenced by emitted ops.
	requiredImports map[string]string

	// diagnostics collects expression or island diagnostics.
	diagnostics []*ast_domain.Diagnostic

	// outerBindings tracks active enclosing p-for and OpLet variable scopes so cold
	// tree-hole outlining never outlines statements referencing shadowed builtins or package
	// qualifiers.
	outerBindings []map[string]struct{}

	// tempCounter generates unique local variable names.
	tempCounter int

	// controlDepth tracks current if/for nesting depth.
	controlDepth int
}

// elseIfBranch pairs the AST node attached to the parent Else slot with the newly created
// IfStmt that owns any subsequent Else clauses.
type elseIfBranch struct {
	// elseNode is either nextIf directly or a BlockStmt containing prereqs + nextIf.
	elseNode goast.Stmt

	// nextIf is the new IfStmt for chaining further branches.
	nextIf *goast.IfStmt
}

// emitProgramBody builds the direct render body and flushes its output buffer.
//
// Returns []goast.Stmt which implements the render body.
// Returns error when a stream operation cannot be emitted.
func (state *streamEmitState) emitProgramBody(ctx context.Context) ([]goast.Stmt, error) {
	statements := make([]goast.Stmt, 0, len(state.program.Ops)+programBodyBookkeepingStmts)
	statements = append(statements, state.initLocalBuf())

	if hint := effectiveRootPreGrow(state.program.BufferHint); hint > 0 {
		state.requireImport(slicesImportPath, slicesImportPath)
		statements = append(statements, state.growLocalBuf(intLit(hint)))
	}

	opStmts, nextIndex, err := state.emitOpSequence(ctx, 0, len(state.program.Ops))
	if err != nil {
		return nil, err
	}
	if nextIndex != len(state.program.Ops) {
		return nil, fmt.Errorf("unexpected stop at op %d of %d: %w", nextIndex, len(state.program.Ops), midend_dto.ErrUnbalancedControlFlow)
	}
	statements = append(statements, opStmts...)
	statements = append(statements, state.flushLocalBuf())
	return statements, nil
}

// emitOpSequence emits instructions starting at start until limit or a block-closing op
// (OpElseIf, OpElse, OpIfEnd, OpForEnd) is encountered.
//
// Takes start (int) which indexes the first operation to emit.
// Takes limit (int) which sets the exclusive upper operation index.
//
// Returns []goast.Stmt which implements the translated operations.
// Returns int which indexes the next unconsumed operation.
// Returns error when emission fails or the context is cancelled.
func (state *streamEmitState) emitOpSequence(
	ctx context.Context,
	start int,
	limit int,
) ([]goast.Stmt, int, error) {
	state.pushOuterScope()
	defer state.popOuterScope()

	statements := make([]goast.Stmt, 0, limit-start)
	index := start
	for index < limit {
		if err := ctx.Err(); err != nil {
			return nil, index, fmt.Errorf("emitting stream ops: %w", context.Cause(ctx))
		}
		op := state.program.Ops[index]
		if isBlockTerminator(op.Kind) {
			return statements, index, nil
		}
		opStmts, nextIndex, err := state.emitSingleOp(ctx, index, op)
		if err != nil {
			return nil, index, err
		}
		statements = append(statements, opStmts...)
		index = nextIndex
	}
	return statements, index, nil
}

// emitSingleOp translates one stream operation.
//
// Takes index (int) which indexes the current stream operation.
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which implements the operation.
// Returns int which indexes the next unconsumed operation.
// Returns error when the operation cannot be emitted.
func (state *streamEmitState) emitSingleOp(
	ctx context.Context,
	index int,
	op midend_dto.StreamOp,
) ([]goast.Stmt, int, error) {
	switch op.Kind {
	case midend_dto.OpLiteral:
		return state.emitLiteral(op), index + 1, nil
	case midend_dto.OpWriteExpr:
		stmts, err := state.emitWriteExpr(op)
		return stmts, index + 1, err
	case midend_dto.OpBoolAttr:
		return state.emitBoolAttr(op), index + 1, nil
	case midend_dto.OpClassDynamic:
		stmts, err := state.emitClassDynamic(op)
		return stmts, index + 1, err
	case midend_dto.OpStyleDynamic:
		stmts, err := state.emitStyleDynamic(op)
		return stmts, index + 1, err
	case midend_dto.OpEventAttrDynamic:
		stmts, err := state.emitEventAttrDynamic(op)
		return stmts, index + 1, err
	case midend_dto.OpComment:
		return state.emitComment(op), index + 1, nil
	case midend_dto.OpLet:
		stmts, err := state.emitLet(op)
		return stmts, index + 1, err
	case midend_dto.OpIfBegin:
		return state.emitIfChain(ctx, index)
	case midend_dto.OpForBegin:
		return state.emitForLoop(ctx, index)
	case midend_dto.OpElseIf, midend_dto.OpElse, midend_dto.OpIfEnd, midend_dto.OpForEnd:
		return nil, index, fmt.Errorf("unexpected %s at op %d: %w", op.Kind, index, midend_dto.ErrUnbalancedControlFlow)
	case midend_dto.OpPartialCall:
		stmts, err := state.emitPartialCall(op)
		return stmts, index + 1, err
	case midend_dto.OpRegisterSVGSymbols:
		return state.emitRegisterSVGSymbols(op), index + 1, nil
	case midend_dto.OpDynamicSVGCall:
		stmts, err := state.emitDynamicSVGCall(op)
		return stmts, index + 1, err
	case midend_dto.OpLocaleHref:
		return state.emitLocaleHref(op), index + 1, nil
	case midend_dto.OpCSRFAttrs:
		return state.emitCSRFAttrs(), index + 1, nil
	case midend_dto.OpContentSlot:
		return state.emitContentSlot(op), index + 1, nil
	case midend_dto.OpTreeHole:
		stmts, err := state.emitTreeHole(ctx, op)
		return stmts, index + 1, err
	default:
		return nil, index, fmt.Errorf("op %d kind %d: %w", index, op.Kind, ErrUnknownStreamOpKind)
	}
}

// emitLiteral builds a byte buffer append for literal text.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which appends the literal bytes.
func (state *streamEmitState) emitLiteral(op midend_dto.StreamOp) []goast.Stmt {
	text := state.program.LiteralText(op)
	if text == "" {
		return nil
	}
	return []goast.Stmt{state.appendStringLiteral(text)}
}

// emitWriteExpr formats and appends an evaluated expression directly into b.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which writes the formatted expression.
// Returns error when the format is unsupported.
func (state *streamEmitState) emitWriteExpr(op midend_dto.StreamOp) ([]goast.Stmt, error) {
	return state.emitWriteExprTo(state.bufIdent, op)
}

// emitWriteExprTo formats and appends an evaluated expression into targetBuf.
//
// Takes targetBuf (*goast.Ident) which names the destination byte buffer.
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which writes the expression into the target buffer.
// Returns error when the format is unsupported.
func (state *streamEmitState) emitWriteExprTo(targetBuf *goast.Ident, op midend_dto.StreamOp) ([]goast.Stmt, error) {
	expr, prereqs := state.emitExpr(op.Expr)
	appendStmt, err := state.buildWriteExprAppend(targetBuf, expr, op.Format, op.ExprAnnotation)
	if err != nil {
		return nil, err
	}
	if len(prereqs) == 0 {
		return []goast.Stmt{appendStmt}, nil
	}
	return append(prereqs, appendStmt), nil
}

// buildWriteExprAppend selects the exact zero-alloc append helper for format.
//
// Takes targetBuf (*goast.Ident) which names the destination byte buffer.
// Takes expr (goast.Expr) which supplies the expression to process.
// Takes format (midend_dto.StreamExprFormat) which selects the output encoding.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which describes the resolved
// expression type.
//
// Returns goast.Stmt which appends the formatted value.
// Returns error when the format is unsupported.
func (state *streamEmitState) buildWriteExprAppend(
	targetBuf *goast.Ident,
	expr goast.Expr,
	format midend_dto.StreamExprFormat,
	annotation *ast_domain.GoGeneratorAnnotation,
) (goast.Stmt, error) {
	switch format {
	case midend_dto.ExprFormatEscapedString:
		if isByteSliceAnnotation(annotation) {
			return assignTargetBuf(targetBuf, callRuntime("AppendHTMLEscapedBytes", targetBuf, expr)), nil
		}
		return assignTargetBuf(targetBuf, callRuntime("AppendHTMLEscaped", targetBuf, expr)), nil
	case midend_dto.ExprFormatRawString, midend_dto.ExprFormatRawBytes:
		return appendTargetSpread(targetBuf, expr), nil
	case midend_dto.ExprFormatInt64:
		return assignTargetBuf(targetBuf, callRuntime("AppendIntFast", targetBuf, castToType(typeNameInt64, expr))), nil
	case midend_dto.ExprFormatUint64:
		return assignTargetBuf(targetBuf, callRuntime("AppendUintFast", targetBuf, castToType(typeNameUint64, expr))), nil
	case midend_dto.ExprFormatFloat64:
		state.requireImport(strconvImportPath, strconvImportPath)
		bitSize := float64BitSize
		if isFloat32Annotation(annotation) {
			bitSize = float32BitSize
		}
		return assignTargetBuf(targetBuf, &goast.CallExpr{
			Fun: &goast.SelectorExpr{X: ident(strconvImportPath), Sel: ident("AppendFloat")},
			Args: []goast.Expr{
				targetBuf,
				castToType(typeNameFloat64, expr),
				&goast.BasicLit{Kind: token.CHAR, Value: "'f'"},
				intLit(-1),
				intLit(bitSize),
			},
		}), nil
	case midend_dto.ExprFormatBool:
		state.requireImport(strconvImportPath, strconvImportPath)
		return assignTargetBuf(targetBuf, &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: ident(strconvImportPath), Sel: ident("AppendBool")},
			Args: []goast.Expr{targetBuf, expr},
		}), nil
	case midend_dto.ExprFormatAny:
		if state.options.ValueTextEmitter != nil {
			if text, ok := state.options.ValueTextEmitter(expr, annotation); ok {
				return assignTargetBuf(targetBuf, callRuntime("AppendHTMLEscaped", targetBuf, text)), nil
			}
		}
		return assignTargetBuf(targetBuf, callRuntime("AppendValueEscaped", targetBuf, expr)), nil
	case midend_dto.ExprFormatFNVString:
		return assignTargetBuf(targetBuf, callRuntime("AppendFNVString", targetBuf, expr)), nil
	case midend_dto.ExprFormatFNVInt64:
		return assignTargetBuf(targetBuf, callRuntime("AppendFNVInt64", targetBuf, castToType(typeNameInt64, expr))), nil
	case midend_dto.ExprFormatFNVUint64:
		return assignTargetBuf(targetBuf, callRuntime("AppendFNVUint64", targetBuf, castToType(typeNameUint64, expr))), nil
	case midend_dto.ExprFormatFNVFloat64:
		return assignTargetBuf(targetBuf, callRuntime("AppendFNVFloat64", targetBuf, castToType(typeNameFloat64, expr))), nil
	case midend_dto.ExprFormatFNVAny:
		return assignTargetBuf(targetBuf, callRuntime("AppendFNVAny", targetBuf, expr)), nil
	default:
		return nil, fmt.Errorf("expression format %d: %w", format, ErrUnknownExprFormat)
	}
}

// emitComment guards comment output on !ec.StripHTMLComments.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which writes the comment when HTML comments are enabled.
func (state *streamEmitState) emitComment(op midend_dto.StreamOp) []goast.Stmt {
	text := state.program.LiteralText(op)
	if text == "" {
		text = op.Name
	}
	if !strings.HasPrefix(text, commentOpenPrefix) {
		text = commentOpenPrefix + text + commentCloseSuffix
	}
	return []goast.Stmt{
		&goast.IfStmt{
			Cond: &goast.UnaryExpr{
				Op: token.NOT,
				X:  &goast.SelectorExpr{X: state.emitCtxIdent, Sel: ident("StripHTMLComments")},
			},
			Body: &goast.BlockStmt{
				List: []goast.Stmt{state.appendStringLiteral(text)},
			},
		},
	}
}

// emitIfChain reconstructs a Go if/else-if/else chain from OpIfBegin through its matching
// OpIfEnd.
//
// Takes start (int) which indexes the first operation to emit.
//
// Returns []goast.Stmt which implements the conditional chain.
// Returns int which indexes the next unconsumed operation.
// Returns error when the chain cannot be emitted.
func (state *streamEmitState) emitIfChain(ctx context.Context, start int) ([]goast.Stmt, int, error) {
	if state.controlDepth >= maxStreamControlDepth {
		return nil, start, fmt.Errorf("if nesting exceeded %d: %w", maxStreamControlDepth, midend_dto.ErrUnbalancedControlFlow)
	}
	state.controlDepth++
	defer func() { state.controlDepth-- }()

	beginOp := state.program.Ops[start]
	condExpr, prereqs := state.emitExpr(beginOp.Expr)
	if beginOp.Flags&midend_dto.StreamOpFlagIfNonEmpty != 0 {
		if beginOp.Flags&midend_dto.StreamOpFlagIfIntRange != 0 {
			condExpr = &goast.BinaryExpr{X: condExpr, Op: token.GTR, Y: intLit(0)}
		} else {
			condExpr = &goast.BinaryExpr{
				X:  &goast.CallExpr{Fun: ident(builtinLenName), Args: []goast.Expr{condExpr}},
				Op: token.GTR,
				Y:  intLit(0),
			}
		}
	} else {
		condExpr = wrapTruthiness(condExpr, beginOp.ExprAnnotation)
	}

	bodyStmts, cursor, err := state.emitOpSequence(ctx, start+1, len(state.program.Ops))
	if err != nil {
		return nil, cursor, err
	}

	rootIf := &goast.IfStmt{
		Cond: condExpr,
		Body: &goast.BlockStmt{List: bodyStmts},
	}
	nextIndex, err := state.emitIfChainTail(ctx, rootIf, cursor)
	if err != nil {
		return nil, nextIndex, err
	}
	return append(prereqs, rootIf), nextIndex, nil
}

// emitIfChainTail attaches any OpElseIf and OpElse clauses onto rootIf and consumes the
// closing OpIfEnd.
//
// Takes rootIf (*goast.IfStmt) which receives the remaining branches.
// Takes cursor (int) which indexes the next branch operation.
//
// Returns int which indexes the next unconsumed operation.
// Returns error when the remaining branches cannot be emitted.
func (state *streamEmitState) emitIfChainTail(
	ctx context.Context,
	rootIf *goast.IfStmt,
	cursor int,
) (int, error) {
	current := rootIf
	seenElse := false
	for cursor < len(state.program.Ops) {
		op := state.program.Ops[cursor]
		switch op.Kind {
		case midend_dto.OpElseIf:
			if seenElse {
				return cursor, fmt.Errorf("else-if after else at op %d: %w", cursor, midend_dto.ErrUnbalancedControlFlow)
			}
			branch, nextCursor, err := state.emitElseIfBranch(ctx, op, cursor)
			if err != nil {
				return nextCursor, err
			}
			current.Else = branch.elseNode
			current = branch.nextIf
			cursor = nextCursor
		case midend_dto.OpElse:
			if seenElse {
				return cursor, fmt.Errorf("duplicate else at op %d: %w", cursor, midend_dto.ErrUnbalancedControlFlow)
			}
			seenElse = true
			elseBody, nextCursor, err := state.emitOpSequence(ctx, cursor+1, len(state.program.Ops))
			if err != nil {
				return nextCursor, err
			}
			current.Else = &goast.BlockStmt{List: elseBody}
			cursor = nextCursor
		case midend_dto.OpIfEnd:
			return cursor + 1, nil
		default:
			return cursor, fmt.Errorf("unterminated if block at op %d (%s): %w", cursor, op.Kind, midend_dto.ErrUnbalancedControlFlow)
		}
	}
	return cursor, fmt.Errorf("missing OpIfEnd before end of program: %w", midend_dto.ErrUnbalancedControlFlow)
}

// emitElseIfBranch builds one else-if branch, preserving short-circuit prerequisite
// evaluation inside an else block when prereqs exist.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
// Takes cursor (int) which indexes the next branch operation.
//
// Returns elseIfBranch which contains the branch and its attachment point.
// Returns int which indexes the next unconsumed operation.
// Returns error when the branch cannot be emitted.
func (state *streamEmitState) emitElseIfBranch(
	ctx context.Context,
	op midend_dto.StreamOp,
	cursor int,
) (elseIfBranch, int, error) {
	condExpr, prereqs := state.emitExpr(op.Expr)
	condExpr = wrapTruthiness(condExpr, op.ExprAnnotation)

	bodyStmts, nextCursor, err := state.emitOpSequence(ctx, cursor+1, len(state.program.Ops))
	if err != nil {
		return elseIfBranch{elseNode: nil, nextIf: nil}, nextCursor, err
	}

	nextIf := &goast.IfStmt{
		Cond: condExpr,
		Body: &goast.BlockStmt{List: bodyStmts},
	}
	if len(prereqs) == 0 {
		return elseIfBranch{elseNode: nextIf, nextIf: nextIf}, nextCursor, nil
	}
	block := &goast.BlockStmt{List: append(prereqs, nextIf)}
	return elseIfBranch{elseNode: block, nextIf: nextIf}, nextCursor, nil
}

// emitPartialCall emits a partial Render invocation inside the stream body, honouring
// RenderPurityFacts and inserting a flush barrier before FailPartial. Hoisted partials
// (!meta.RunsInBody) already executed in BuildAST's prelude.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which renders the partial in the appropriate scope.
// Returns error when the partial cannot be emitted.
func (state *streamEmitState) emitPartialCall(op midend_dto.StreamOp) ([]goast.Stmt, error) {
	if int(op.MetaIndex) >= len(state.program.PartialCalls) {
		return nil, fmt.Errorf("PartialCalls index %d: %w", op.MetaIndex, ErrOutOfBoundsMetaIndex)
	}
	meta := state.program.PartialCalls[op.MetaIndex]
	if !meta.RunsInBody || meta.IsDefaultRender {
		return nil, nil
	}
	return state.emitInBodyPartialRender(meta)
}

// emitInBodyPartialRender builds props, calls pkg.Render(r, props) and emits a flushed
// FailPartial + return guard when ReturnsNilError is false.
//
// Takes meta (midend_dto.StreamPartialCallMeta) which describes the operation.
//
// Returns []goast.Stmt which renders the partial and handles render failures.
// Returns error when the partial cannot be emitted.
func (state *streamEmitState) emitInBodyPartialRender(meta midend_dto.StreamPartialCallMeta) ([]goast.Stmt, error) {
	pkgName := partialPackageName(meta)
	if !isValidGoIdentifier(pkgName) {
		return nil, fmt.Errorf("partial package %q: %w", pkgName, ErrInvalidPartialIdentifier)
	}
	key := meta.InvocationKey
	if key == "" && meta.Invocation != nil {
		key = meta.Invocation.InvocationKey
	}
	propsVarName := "props_" + key
	dataVarName := pkgName + "Data_" + key
	if key == "" || !isValidGoIdentifier(propsVarName) || !isValidGoIdentifier(dataVarName) {
		return nil, fmt.Errorf("partial invocation key %q: %w", key, ErrInvalidPartialIdentifier)
	}

	propsExpr, prereqs := state.buildPartialPropsExpr(meta, pkgName)
	statements := make([]goast.Stmt, 0, len(prereqs)+mapLoopInnerBaseCap)
	statements = append(statements, prereqs...)
	statements = append(statements, defineVar(propsVarName, propsExpr))

	dataVar := ident(dataVarName)
	metaLHS := goast.Expr(ident(identBlank))
	if !meta.ReturnsEmptyMeta {
		metaLHS = ident(pkgName + "Meta_" + key)
	}
	errLHS := goast.Expr(ident(identBlank))
	var errIdent *goast.Ident
	if !meta.ReturnsNilError {
		errIdent = ident(pkgName + "Err_" + key)
		errLHS = errIdent
	}

	renderCall := &goast.CallExpr{
		Fun:  &goast.SelectorExpr{X: ident(pkgName), Sel: ident("Render")},
		Args: []goast.Expr{ident(requestVarName), ident(propsVarName)},
	}
	statements = append(statements, &goast.AssignStmt{
		Lhs: []goast.Expr{dataVar, metaLHS, errLHS},
		Tok: token.DEFINE,
		Rhs: []goast.Expr{renderCall},
	})

	if errIdent != nil {
		statements = append(statements, &goast.IfStmt{
			Cond: &goast.BinaryExpr{X: errIdent, Op: token.NEQ, Y: ident(identNil)},
			Body: &goast.BlockStmt{
				List: []goast.Stmt{
					state.flushLocalBuf(),
					state.callEmitCtx("FailPartial", errIdent),
					&goast.ReturnStmt{},
				},
			},
		})
	}
	statements = append(statements, assignBlank(dataVar))
	if !meta.ReturnsEmptyMeta {
		statements = append(statements, assignBlank(metaLHS))
	}
	return statements, nil
}

// buildPartialPropsExpr constructs the props composite literal for a partial.
//
// Takes meta (midend_dto.StreamPartialCallMeta) which describes the operation.
// Takes pkgName (string) which names the Go package.
//
// Returns goast.Expr which constructs the partial's props.
// Returns []goast.Stmt which prepares their values.
func (state *streamEmitState) buildPartialPropsExpr(
	meta midend_dto.StreamPartialCallMeta,
	pkgName string,
) (goast.Expr, []goast.Stmt) {
	var propsType goast.Expr = facadeSelector(noPropsTypeName)
	if meta.Component != nil && meta.Component.Source != nil &&
		meta.Component.Source.Script != nil &&
		meta.Component.Source.Script.PropsTypeExpression != nil {
		invokerPkg := ""
		if meta.Invocation != nil {
			invokerPkg = meta.Invocation.InvokerHashedName
		}
		propsType = qualifyTypeForCallerWithImports(
			meta.Component.Source.Script.PropsTypeExpression,
			pkgName,
			invokerPkg,
			collectComponentScriptImports(meta.Component),
			state.requiredImports,
		)
	}

	literal := &goast.CompositeLit{Type: propsType, Elts: []goast.Expr{}}
	if meta.Invocation == nil || len(meta.Invocation.PassedProps) == 0 {
		return literal, nil
	}

	prereqs := make([]goast.Stmt, 0, len(meta.Invocation.PassedProps))
	for _, propName := range slices.Sorted(maps.Keys(meta.Invocation.PassedProps)) {
		passed := meta.Invocation.PassedProps[propName]
		valueExpr, valuePrereqs := state.emitExpr(passed.Expression)
		prereqs = append(prereqs, valuePrereqs...)
		fieldName := passed.GoFieldName
		if fieldName == "" {
			fieldName = annotator_dto.ExportedPropFieldName(propName)
		}
		literal.Elts = append(literal.Elts, &goast.KeyValueExpr{
			Key:   ident(fieldName),
			Value: valueExpr,
		})
	}
	return literal, prereqs
}

// emitRegisterSVGSymbols flushes local buffer around ec.RegisterSVGSymbols.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which registers symbols with the render context.
func (state *streamEmitState) emitRegisterSVGSymbols(op midend_dto.StreamOp) []goast.Stmt {
	if len(state.program.StaticSVGSymbols) == 0 {
		return nil
	}
	sliceExpr := &goast.SliceExpr{X: ident(svgSymbolsVarName)}
	if op.MatchIndex > 0 {
		sliceExpr.Low = intLit(int(op.MetaIndex))
		sliceExpr.High = intLit(int(op.MatchIndex))
	}
	return state.withFlushBarrier(state.callEmitCtx("RegisterSVGSymbols", sliceExpr))
}

// emitLocaleHref resolves a locale-aware href via ec.ResolveLocaleHref with a flush
// barrier, then appends the escaped href attribute directly into the local byte buffer.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which resolves and escapes the localised link.
func (state *streamEmitState) emitLocaleHref(op midend_dto.StreamOp) []goast.Stmt {
	var (
		hrefExpr goast.Expr
		prereqs  []goast.Stmt
	)
	if op.Expr == nil {
		hrefExpr = strLit(state.program.LiteralText(op))
	} else {
		hrefExpr, prereqs = state.emitExpr(op.Expr)
		hrefExpr = coerceLocaleHrefToString(hrefExpr, op)
	}

	resolvedVar := ident(state.nextTempName())
	hasLangIdent := ident("false")
	if op.Name != "" {
		hasLangIdent = ident(identTrue)
	}
	resolveStmt := defineVar(resolvedVar.Name, &goast.CallExpr{
		Fun: &goast.SelectorExpr{X: state.emitCtxIdent, Sel: ident("ResolveLocaleHref")},
		Args: []goast.Expr{
			hrefExpr,
			strLit(op.Name),
			hasLangIdent,
		},
	})

	statements := make([]goast.Stmt, 0, len(prereqs)+localeHrefExtraStmts)
	statements = append(statements, prereqs...)
	statements = append(statements, state.withFlushBarrier(resolveStmt)...)
	statements = append(statements,
		state.appendStringLiteral(" "+defaultHrefAttrName+"=\""),
		state.assignBuf(callRuntime("AppendHTMLEscaped", state.bufIdent, resolvedVar)),
		state.appendStringLiteral("\""),
	)
	return statements
}

// emitCSRFAttrs flushes local buffer around ec.WriteCSRFAttrs().
//
// Returns []goast.Stmt which writes the CSRF attributes.
func (state *streamEmitState) emitCSRFAttrs() []goast.Stmt {
	return state.withFlushBarrier(state.callEmitCtx("WriteCSRFAttrs"))
}

// emitContentSlot renders a runtime <piko:content> AST via ec.Nodes with a flush barrier.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which renders the content slot.
func (state *streamEmitState) emitContentSlot(op midend_dto.StreamOp) []goast.Stmt {
	astExpr, prereqs := state.emitContentSlotExpr(op)
	contentVar := ident(state.nextTempName())
	nodesCall := state.callEmitCtx("Nodes", &goast.SelectorExpr{
		X:   contentVar,
		Sel: ident("RootNodes"),
	}, ident(identNil))

	ifStmt := &goast.IfStmt{
		Init: defineVar(contentVar.Name, astExpr),
		Cond: &goast.BinaryExpr{X: contentVar, Op: token.NEQ, Y: ident(identNil)},
		Body: &goast.BlockStmt{List: state.withFlushBarrier(nodesCall)},
	}
	if len(prereqs) == 0 {
		return []goast.Stmt{ifStmt}
	}
	return append(prereqs, ifStmt)
}

// emitContentSlotExpr resolves the expression producing the content AST.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns goast.Expr which evaluates to the content AST.
// Returns []goast.Stmt which prepares the content expression.
func (state *streamEmitState) emitContentSlotExpr(op midend_dto.StreamOp) (goast.Expr, []goast.Stmt) {
	if op.Expr != nil {
		return state.emitExpr(op.Expr)
	}
	return callRuntime("GetContentAST", &goast.CallExpr{
		Fun: &goast.SelectorExpr{
			X:   ident(requestVarName),
			Sel: ident("CollectionData"),
		},
	}), nil
}

// initLocalBuf emits b := ec.Buf.
//
// Returns goast.Stmt which initialises the local buffer from the context.
func (state *streamEmitState) initLocalBuf() goast.Stmt {
	return defineVar(state.bufIdent.Name, &goast.SelectorExpr{
		X:   state.emitCtxIdent,
		Sel: ident("Buf"),
	})
}

// flushLocalBuf emits the structural barrier ec.Buf = b before any ec.* call or return.
//
// Returns goast.Stmt which copies the local buffer header to the context.
func (state *streamEmitState) flushLocalBuf() goast.Stmt {
	return &goast.AssignStmt{
		Lhs: []goast.Expr{&goast.SelectorExpr{X: state.emitCtxIdent, Sel: ident("Buf")}},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{state.bufIdent},
	}
}

// reloadLocalBuf emits b = ec.Buf immediately after an ec.* call returns.
//
// Returns goast.Stmt which refreshes the local buffer header from the context.
func (state *streamEmitState) reloadLocalBuf() goast.Stmt {
	return state.assignBuf(&goast.SelectorExpr{
		X:   state.emitCtxIdent,
		Sel: ident("Buf"),
	})
}

// withFlushBarrier wraps callStmts between ec.Buf = b and b = ec.Buf.
//
// Takes callStmts (...goast.Stmt) which contains the calls requiring a synchronised
// buffer.
//
// Returns []goast.Stmt which flushes before the calls and reloads afterward.
func (state *streamEmitState) withFlushBarrier(callStmts ...goast.Stmt) []goast.Stmt {
	statements := make([]goast.Stmt, 0, len(callStmts)+2)
	statements = append(statements, state.flushLocalBuf())
	statements = append(statements, callStmts...)
	statements = append(statements, state.reloadLocalBuf())
	return statements
}

// assignBuf emits b = rhs.
//
// Takes rhs (goast.Expr) which supplies the assigned value.
//
// Returns goast.Stmt which assigns the local buffer.
func (state *streamEmitState) assignBuf(rhs goast.Expr) goast.Stmt {
	return assignTargetBuf(state.bufIdent, rhs)
}

// growLocalBuf emits b = slices.Grow(b, sizeExpr).
//
// Takes sizeExpr (goast.Expr) which specifies how many additional bytes to reserve.
//
// Returns goast.Stmt which reserves additional buffer capacity.
func (state *streamEmitState) growLocalBuf(sizeExpr goast.Expr) goast.Stmt {
	return state.assignBuf(&goast.CallExpr{
		Fun:  &goast.SelectorExpr{X: ident(slicesImportPath), Sel: ident("Grow")},
		Args: []goast.Expr{state.bufIdent, sizeExpr},
	})
}

// appendStringLiteral emits b = append(b, "text"...).
//
// Takes text (string) which supplies the literal bytes.
//
// Returns goast.Stmt which appends the literal bytes.
func (state *streamEmitState) appendStringLiteral(text string) goast.Stmt {
	return state.appendSpread(strLit(text))
}

// appendSpread emits b = append(b, expr...).
//
// Takes expr (goast.Expr) which supplies the expression to process.
//
// Returns goast.Stmt which appends the expression's bytes.
func (state *streamEmitState) appendSpread(expr goast.Expr) goast.Stmt {
	return state.assignBuf(&goast.CallExpr{
		Fun:      ident("append"),
		Args:     []goast.Expr{state.bufIdent, expr},
		Ellipsis: token.Pos(1),
	})
}

// callEmitCtx builds an ec.<method>(args...) expression statement.
//
// Takes method (string) which names the context method.
// Takes args (...goast.Expr) which supplies the call arguments in order.
//
// Returns goast.Stmt which calls the context method.
func (state *streamEmitState) callEmitCtx(method string, args ...goast.Expr) goast.Stmt {
	return &goast.ExprStmt{
		X: &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: state.emitCtxIdent, Sel: ident(method)},
			Args: args,
		},
	}
}

// emitExpr translates an expression with the configured expression emitter, collecting
// its diagnostics.
//
// Takes expr (ast_domain.Expression) which supplies the expression to process.
//
// Returns goast.Expr which computes the expression.
// Returns []goast.Stmt which prepares the expression's inputs.
func (state *streamEmitState) emitExpr(expr ast_domain.Expression) (goast.Expr, []goast.Stmt) {
	goExpr, prereqs, diags := state.options.ExprEmitter(expr)
	state.diagnostics = append(state.diagnostics, diags...)
	return goExpr, prereqs
}

// requireImport records a Go import path needed by the generated stream code.
//
// Takes path (string) which identifies the imported package.
// Takes qualifier (string) which names the package in generated code.
func (state *streamEmitState) requireImport(path, qualifier string) {
	if path != "" {
		state.requiredImports[path] = qualifier
	}
}

// nextTempName returns the next unique local variable name.
//
// Returns string which names a fresh local variable.
func (state *streamEmitState) nextTempName() string {
	state.tempCounter++
	return streamTempPrefix + strconv.Itoa(state.tempCounter)
}

// pushOuterScope opens a lexical scope for tracking enclosing loop and OpLet bindings.
func (state *streamEmitState) pushOuterScope() {
	state.outerBindings = append(state.outerBindings, make(map[string]struct{}))
}

// popOuterScope closes the innermost enclosing binding scope.
func (state *streamEmitState) popOuterScope() {
	if len(state.outerBindings) > 0 {
		state.outerBindings = state.outerBindings[:len(state.outerBindings)-1]
	}
}

// bindOuter records name in the current enclosing binding scope.
//
// Takes name (string) which supplies the Go name.
func (state *streamEmitState) bindOuter(name string) {
	if name == "" || name == identBlank || len(state.outerBindings) == 0 {
		return
	}
	state.outerBindings[len(state.outerBindings)-1][name] = struct{}{}
}

// collectOuterBindings returns the union of all active enclosing loop and OpLet variable
// names.
//
// Returns map[string]struct{} which contains all active enclosing bindings.
func (state *streamEmitState) collectOuterBindings() map[string]struct{} {
	if len(state.outerBindings) == 0 {
		return nil
	}
	var merged map[string]struct{}
	for _, scope := range state.outerBindings {
		for name := range scope {
			if merged == nil {
				merged = make(map[string]struct{})
			}
			merged[name] = struct{}{}
		}
	}
	return merged
}

// ensureSimpleIdent binds expr to a fresh local variable unless expr is already an
// identifier, preventing double evaluation.
//
// Takes expr (goast.Expr) which supplies the expression to process.
//
// Returns *goast.Ident which names the evaluated expression.
// Returns []goast.Stmt which binds the expression once when needed.
func (state *streamEmitState) ensureSimpleIdent(expr goast.Expr) (*goast.Ident, []goast.Stmt) {
	if existing, ok := expr.(*goast.Ident); ok {
		return existing, nil
	}
	name := state.nextTempName()
	return ident(name), []goast.Stmt{defineVar(name, expr)}
}

// newStreamEmitState constructs per-emission state for program.
//
// Takes program (*midend_dto.StreamProgram) which contains the stream operations.
// Takes options (*StreamEmitOptions) which configures stream emission.
// Takes emitCtxName (string) which names the runtime render context.
//
// Returns *streamEmitState which tracks imports and local names for this program.
func newStreamEmitState(
	program *midend_dto.StreamProgram,
	options *StreamEmitOptions,
	emitCtxName string,
) *streamEmitState {
	return &streamEmitState{
		program: program,
		options: options,
		coldCollector: &coldOutlineCollector{
			decls:          nil,
			svgMissCounter: 0,
			holeCounter:    0,
		},
		emitCtxIdent:    ident(emitCtxName),
		bufIdent:        ident(localBufVarName),
		arenaIdent:      ident(arenaVarName),
		requiredImports: make(map[string]string),
		diagnostics:     nil,
		outerBindings:   nil,
		tempCounter:     0,
		controlDepth:    0,
	}
}

// coerceLocaleHrefToString guarantees hrefExpr has Go type string before passing it to
// DirectEmitContext.ResolveLocaleHref.
//
// Takes hrefExpr (goast.Expr) which produces the URL value.
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns goast.Expr which provides a string URL.
func coerceLocaleHrefToString(hrefExpr goast.Expr, op midend_dto.StreamOp) goast.Expr {
	if _, isStringLit := op.Expr.(*ast_domain.StringLiteral); isStringLit {
		return hrefExpr
	}
	if op.Format == midend_dto.ExprFormatEscapedString || op.Format == midend_dto.ExprFormatRawString {
		if isByteSliceAnnotation(op.ExprAnnotation) {
			return castToType("string", hrefExpr)
		}
		if isStringAnnotation(op.ExprAnnotation) {
			return hrefExpr
		}
	}
	return callRuntime("ValueToString", hrefExpr)
}

// isBlockTerminator reports whether kind closes or branches an open block.
//
// Takes kind (midend_dto.StreamOpKind) which identifies the stream operation kind.
//
// Returns bool which is true when the current block ends at this operation.
func isBlockTerminator(kind midend_dto.StreamOpKind) bool {
	return kind == midend_dto.OpElseIf ||
		kind == midend_dto.OpElse ||
		kind == midend_dto.OpIfEnd ||
		kind == midend_dto.OpForEnd
}

// effectiveRootPreGrow bounds StreamBufferHint to [0, maxRootPreGrowBytes].
//
// Takes hint (midend_dto.StreamBufferHint) which specifies the estimated output size in
// bytes.
//
// Returns int which gives the bounded reservation size in bytes.
func effectiveRootPreGrow(hint midend_dto.StreamBufferHint) int {
	size := hint.StaticRootBytes
	if size <= 0 {
		return 0
	}
	capLimit := hint.MaxEstimatedBytes
	if capLimit <= 0 || capLimit > maxRootPreGrowBytes {
		capLimit = maxRootPreGrowBytes
	}
	return min(size, capLimit)
}

// isByteSliceAnnotation reports whether annotation's resolved type is []byte.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which describes the resolved
// expression type.
//
// Returns bool which is false when the type is unknown.
func isByteSliceAnnotation(annotation *ast_domain.GoGeneratorAnnotation) bool {
	if annotation == nil || annotation.ResolvedType == nil {
		return false
	}
	arrayType, ok := annotation.ResolvedType.TypeExpression.(*goast.ArrayType)
	if !ok || arrayType.Len != nil {
		return false
	}
	elt, ok := arrayType.Elt.(*goast.Ident)
	return ok && (elt.Name == typefacts.NameByte || elt.Name == typefacts.NameUint8)
}

// isFloat32Annotation reports whether annotation proves a Go float32 type.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which describes the resolved
// expression type.
//
// Returns bool which is false when the type is unknown.
func isFloat32Annotation(annotation *ast_domain.GoGeneratorAnnotation) bool {
	if annotation == nil || annotation.ResolvedType == nil {
		return false
	}
	if annotation.ResolvedType.CanonicalTypeString == typefacts.NameFloat32 {
		return true
	}
	id, ok := annotation.ResolvedType.TypeExpression.(*goast.Ident)
	return ok && id.Name == typefacts.NameFloat32
}

// isBoolAnnotation reports whether annotation proves a Go bool type.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which describes the resolved
// expression type.
//
// Returns bool which is false when the type is unknown.
func isBoolAnnotation(annotation *ast_domain.GoGeneratorAnnotation) bool {
	if annotation == nil || annotation.ResolvedType == nil {
		return false
	}
	id, ok := annotation.ResolvedType.TypeExpression.(*goast.Ident)
	return ok && id.Name == typefacts.NameBool
}

// isStringAnnotation reports whether annotation proves a Go string type.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which describes the resolved
// expression type.
//
// Returns bool which is false when the type is unknown.
func isStringAnnotation(annotation *ast_domain.GoGeneratorAnnotation) bool {
	if annotation == nil || annotation.ResolvedType == nil {
		return false
	}
	id, ok := annotation.ResolvedType.TypeExpression.(*goast.Ident)
	return ok && id.Name == typefacts.NameString
}

// wrapTruthiness wraps expr in pikoruntime.EvaluateTruthiness (or
// EvaluateStringTruthiness for strings) unless annotation already proves bool.
//
// Takes expr (goast.Expr) which supplies the expression to process.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which describes the resolved
// expression type.
//
// Returns goast.Expr which evaluates the expression as a boolean.
func wrapTruthiness(expr goast.Expr, annotation *ast_domain.GoGeneratorAnnotation) goast.Expr {
	if isBoolAnnotation(annotation) {
		return expr
	}
	if isStringAnnotation(annotation) {
		return callRuntime("EvaluateStringTruthiness", expr)
	}
	return callRuntime("EvaluateTruthiness", expr)
}

// partialPackageName extracts the partial's Go package name from metadata.
//
// Takes meta (midend_dto.StreamPartialCallMeta) which describes the operation.
//
// Returns string which names the partial's Go package.
func partialPackageName(meta midend_dto.StreamPartialCallMeta) string {
	if meta.Invocation != nil && meta.Invocation.PartialHashedName != "" {
		return meta.Invocation.PartialHashedName
	}
	if meta.Component != nil {
		return meta.Component.HashedName
	}
	return ""
}

// defineVar emits name := rhs.
//
// Takes name (string) which supplies the Go name.
// Takes rhs (goast.Expr) which supplies the assigned value.
//
// Returns *goast.AssignStmt which declares and initialises the variable.
func defineVar(name string, rhs goast.Expr) *goast.AssignStmt {
	return &goast.AssignStmt{
		Lhs: []goast.Expr{ident(name)},
		Tok: token.DEFINE,
		Rhs: []goast.Expr{rhs},
	}
}

// assignBlank emits _ = expr.
//
// Takes expr (goast.Expr) which supplies the expression to process.
//
// Returns *goast.AssignStmt which evaluates and discards the expression.
func assignBlank(expr goast.Expr) *goast.AssignStmt {
	return &goast.AssignStmt{
		Lhs: []goast.Expr{ident(identBlank)},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{expr},
	}
}

// castToType wraps expr in typeName(expr).
//
// Takes typeName (string) which names the Go type.
// Takes expr (goast.Expr) which supplies the expression to process.
//
// Returns *goast.CallExpr which converts the expression to the named type.
func castToType(typeName string, expr goast.Expr) *goast.CallExpr {
	return &goast.CallExpr{
		Fun:  ident(typeName),
		Args: []goast.Expr{expr},
	}
}

// runtimeSelector builds pikoruntime.<name>.
//
// Takes name (string) which supplies the Go name.
//
// Returns *goast.SelectorExpr which selects the runtime package member.
func runtimeSelector(name string) *goast.SelectorExpr {
	return &goast.SelectorExpr{X: ident(runtimePackageQualifier), Sel: ident(name)}
}

// facadeSelector builds piko.<name>.
//
// Takes name (string) which supplies the Go name.
//
// Returns *goast.SelectorExpr which selects the facade package member.
func facadeSelector(name string) *goast.SelectorExpr {
	return &goast.SelectorExpr{X: ident(facadePackageQualifier), Sel: ident(name)}
}

// callRuntime builds pikoruntime.<name>(args...).
//
// Takes name (string) which supplies the Go name.
// Takes args (...goast.Expr) which supplies the call arguments in order.
//
// Returns *goast.CallExpr which invokes the runtime function.
func callRuntime(name string, args ...goast.Expr) *goast.CallExpr {
	return &goast.CallExpr{
		Fun:  runtimeSelector(name),
		Args: args,
	}
}
