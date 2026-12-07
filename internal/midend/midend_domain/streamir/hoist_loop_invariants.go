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

package streamir

import (
	"context"
	"fmt"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// licmStageName identifies this pass in cancellation errors.
	licmStageName = "stream loop-invariant hoisting"

	// maxLICMHoistsPerLoop caps hoisted stack-buffered temporaries per loop so per-function
	// stack frame size stays small and bounded.
	maxLICMHoistsPerLoop = 16

	// licmTempPrefix names loop-invariant stack-formatted temporary variables.
	licmTempPrefix = "_licm"

	// licmGuardWrapOps counts OpIfBegin, OpForBegin, OpForEnd and OpIfEnd around a hoisted
	// loop block.
	licmGuardWrapOps = 4

	// remarkCodeLICMExprHoisted marks loop-invariant expressions hoisted out of loops into
	// stack buffers.
	remarkCodeLICMExprHoisted = "licm-expr-hoisted"

	// remarkCodeLICMPartialHoisted marks loop-invariant pure partial calls hoisted out of
	// loops behind a non-empty guard.
	remarkCodeLICMPartialHoisted = "licm-partial-hoisted"
)

// formatExprKey uniquely identifies a formatted pure expression by its StreamExprFormat
// and canonical structural expression key.
type formatExprKey struct {
	// exprKey is the deterministic key from canonicalExprKey.
	exprKey string

	// format is the OpWriteExpr formatting mode.
	format midend_dto.StreamExprFormat
}

// hoistedExprInfo describes one hoisted loop-invariant OpLet replacement.
type hoistedExprInfo struct {
	// freeVars records the root identifiers referenced by the original expression so
	// shadowed uses inside nested loops are skipped.
	freeVars map[string]struct{}

	// tempName is the unique Go local variable name bound by OpLet.
	tempName string
}

// licmOptimiser hoists loop-invariant pure OpPartialCall and OpWriteExpr instructions out
// of OpForBegin..OpForEnd loops, innermost-first, behind one shared non-empty loop guard.
type licmOptimiser struct {
	// program is the StreamProgram being optimised in place.
	program *midend_dto.StreamProgram

	// remarks receives opt-in compiler remarks when enabled.
	remarks *midend_dto.RemarkSink

	// usedNames tracks every identifier already present in program to prevent temporary
	// variable name collisions.
	usedNames map[string]struct{}

	// tempCounter generates sequential _licm<n> names.
	tempCounter int

	// hoistedExprs counts hoisted invariant OpWriteExpr temporaries.
	hoistedExprs int

	// hoistedPartials counts hoisted invariant pure OpPartialCall ops.
	hoistedPartials int

	// namesTruncated records whether lazy program identifier collection hit depth truncation
	// so hoisting fails closed.
	namesTruncated bool
}

// ensureUsedNames collects reserved names before the first temporary is allocated.
//
// Returns bool which reports whether all names were collected within the depth limit.
func (opt *licmOptimiser) ensureUsedNames() bool {
	if opt.namesTruncated {
		return false
	}
	if opt.usedNames != nil {
		return true
	}
	used, truncated := collectProgramIdentifiers(opt.program)
	if truncated {
		opt.namesTruncated = true
		return false
	}
	opt.usedNames = used
	return true
}

// optimiseRange recursively optimises loops innermost-first within
// program.Ops[start:end].
//
// Takes start (int) which is the first instruction index.
// Takes end (int) which is the exclusive upper instruction index.
//
// Returns []midend_dto.StreamOp which contains the rewritten instructions.
// Returns bool which reports whether any loop in the range changed.
// Returns error which reports cancellation.
func (opt *licmOptimiser) optimiseRange(ctx context.Context, start, end int) ([]midend_dto.StreamOp, bool, error) {
	return rewriteMatchedBlocks(ctx, opt.program.Ops, start, end, midend_dto.OpForBegin, licmStageName, opt.optimiseLoop)
}

// optimiseLoop optimises one matched OpForBegin..OpForEnd block innermost-first.
//
// Takes beginIndex (int) which locates OpForBegin.
// Takes endIndex (int) which locates OpForEnd.
//
// Returns []midend_dto.StreamOp which contains the rewritten loop when modified.
// Returns bool which reports whether the loop or its body changed.
// Returns error which reports cancellation.
func (opt *licmOptimiser) optimiseLoop(
	ctx context.Context,
	beginIndex int,
	endIndex int,
) ([]midend_dto.StreamOp, bool, error) {
	forOp := opt.program.Ops[beginIndex]
	endOp := opt.program.Ops[endIndex]
	innerBody, innerChanged, err := opt.optimiseRange(ctx, beginIndex+1, endIndex)
	if err != nil {
		return nil, false, err
	}
	hoistedLoop, loopChanged, err := opt.hoistLoop(ctx, forOp, innerBody, endOp)
	if err != nil {
		return nil, false, err
	}
	if loopChanged {
		return hoistedLoop, true, nil
	}
	if !innerChanged {
		return nil, false, nil
	}
	out := make([]midend_dto.StreamOp, 0, len(innerBody)+2)
	out = append(out, forOp)
	out = append(out, innerBody...)
	return append(out, endOp), true, nil
}

// hoistLoop analyses one loop body at depth zero and hoists invariant pure partial calls
// and formatted expressions ahead of forOp inside a single non-empty guard wrapping both
// the hoisted ops and the loop.
//
// Takes forOp (midend_dto.StreamOp) which opens the loop.
// Takes body ([]midend_dto.StreamOp) which contains the loop body instructions.
// Takes endOp (midend_dto.StreamOp) which closes the block.
//
// Returns []midend_dto.StreamOp which contains the guarded loop when modified.
// Returns bool which reports whether any instruction was hoisted.
// Returns error which reports cancellation.
func (opt *licmOptimiser) hoistLoop(
	ctx context.Context,
	forOp midend_dto.StreamOp,
	body []midend_dto.StreamOp,
	endOp midend_dto.StreamOp,
) ([]midend_dto.StreamOp, bool, error) {
	if int(forOp.MetaIndex) >= len(opt.program.ForMetas) {
		return nil, false, nil
	}
	meta := opt.program.ForMetas[forOp.MetaIndex]
	if !isHoistableLoopIterable(meta) || sliceContainsLICMBarrier(opt.program, body) {
		return nil, false, nil
	}

	loopLocals := collectLoopLocalIdentifiers(opt.program, forOp, meta, body)
	hoistedOps, hoistedTemps, hoistedPartials, err := opt.scanHoistableLoopOps(ctx, body, loopLocals)
	if err != nil || len(hoistedOps) == 0 {
		return nil, false, err
	}

	rewrittenBody, err := rewriteHoistedLoopBody(ctx, opt.program, body, hoistedTemps, hoistedPartials)
	if err != nil {
		return nil, false, err
	}
	guardFlags := midend_dto.StreamOpFlagIfNonEmpty
	if meta.IsIntRange {
		guardFlags |= midend_dto.StreamOpFlagIfIntRange
	}

	guardOp := midend_dto.StreamOp{
		Expr:           meta.Iterable,
		ExprAnnotation: meta.IterableAnnotation,
		Node:           forOp.Node,
		Name:           "",
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           midend_dto.OpIfBegin,
		Format:         0,
		LetKind:        0,
		Flags:          guardFlags,
	}

	out := make([]midend_dto.StreamOp, 0, len(hoistedOps)+len(rewrittenBody)+licmGuardWrapOps)
	out = append(out, guardOp)
	out = append(out, hoistedOps...)
	out = append(out, forOp)
	out = append(out, rewrittenBody...)
	out = append(out, endOp, controlBoundaryOp(midend_dto.OpIfEnd, forOp.Node))
	return out, true, nil
}

// scanHoistableLoopOps scans body at depth zero for invariant pure partial calls and pure
// formatted expressions, returning hoisted pre-loop ops and lazily allocated rewrite
// lookup tables.
//
// Takes body ([]midend_dto.StreamOp) which contains the loop body instructions.
// Takes loopLocals (map[string]struct{}) which records names bound inside the loop.
//
// Returns []midend_dto.StreamOp which contains instructions moved before the loop.
// Returns map[formatExprKey]hoistedExprInfo which maps expressions to hoisted bindings.
// Returns map[int]struct{} which records the indices of hoisted partial calls.
// Returns error which reports cancellation.
func (opt *licmOptimiser) scanHoistableLoopOps(
	ctx context.Context,
	body []midend_dto.StreamOp,
	loopLocals map[string]struct{},
) ([]midend_dto.StreamOp, map[formatExprKey]hoistedExprInfo, map[int]struct{}, error) {
	var hoistedOps []midend_dto.StreamOp
	var hoistedTemps map[formatExprKey]hoistedExprInfo
	var hoistedPartials map[int]struct{}
	hoistedTempCount := 0
	depth := 0

	for index := range body {
		if index&ctxCheckIntervalMask == 0 {
			if err := checkStreamContext(ctx, licmStageName); err != nil {
				return nil, nil, nil, err
			}
		}
		op := body[index]
		if changed := updateBlockDepth(op.Kind, &depth); changed || depth != 0 {
			continue
		}
		hoistedOp, hoisted := opt.tryHoistDepthZeroOp(op, index, loopLocals, &hoistedTemps, &hoistedPartials, &hoistedTempCount)
		if hoisted {
			hoistedOps = append(hoistedOps, hoistedOp)
		}
	}
	return hoistedOps, hoistedTemps, hoistedPartials, nil
}

// tryHoistDepthZeroOp checks one depth-zero instruction for LICM hoisting.
//
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
// Takes index (int) which identifies the current instruction.
// Takes loopLocals (map[string]struct{}) which records names bound inside the loop.
// Takes hoistedTemps (*map[formatExprKey]hoistedExprInfo) which maps invariant
// expressions to their temporary bindings.
// Takes hoistedPartials (*map[int]struct{}) which records the indices of hoisted partial
// calls.
// Takes hoistedTempCount (*int) which counts temporary bindings moved outside the loop.
//
// Returns midend_dto.StreamOp which holds the instruction to emit before the loop.
// Returns bool which reports whether an instruction was hoisted.
func (opt *licmOptimiser) tryHoistDepthZeroOp(
	op midend_dto.StreamOp,
	index int,
	loopLocals map[string]struct{},
	hoistedTemps *map[formatExprKey]hoistedExprInfo,
	hoistedPartials *map[int]struct{},
	hoistedTempCount *int,
) (midend_dto.StreamOp, bool) {
	if op.Kind == midend_dto.OpPartialCall {
		if opt.tryHoistPartialCall(op, loopLocals) {
			if *hoistedPartials == nil {
				*hoistedPartials = make(map[int]struct{})
			}
			(*hoistedPartials)[index] = struct{}{}
			opt.hoistedPartials++
			return op, true
		}
		return midend_dto.StreamOp{}, false
	}
	if op.Kind != midend_dto.OpWriteExpr || *hoistedTempCount >= maxLICMHoistsPerLoop {
		return midend_dto.StreamOp{}, false
	}
	letOp, ok := opt.tryHoistWriteExpr(op, loopLocals, hoistedTemps)
	if !ok {
		return midend_dto.StreamOp{}, false
	}
	*hoistedTempCount++
	opt.hoistedExprs++
	return letOp, true
}

// tryHoistPartialCall checks whether an in-body pure OpPartialCall is loop-invariant.
// Hoisting removes the partial's variables from loopLocals so later reads can also move.
//
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
// Takes loopLocals (map[string]struct{}) which records names bound inside the loop.
//
// Returns bool which reports whether the partial call can move outside the loop.
func (opt *licmOptimiser) tryHoistPartialCall(
	op midend_dto.StreamOp,
	loopLocals map[string]struct{},
) bool {
	if int(op.MetaIndex) >= len(opt.program.PartialCalls) {
		return false
	}
	meta := opt.program.PartialCalls[op.MetaIndex]
	if !meta.RunsInBody || meta.IsDefaultRender {
		return false
	}
	if !isPartialPureMetadata(meta) || !allPassedPropsPure(meta) {
		return false
	}
	if partialPropsUseAny(meta, loopLocals) {
		return false
	}
	dataVar, propsVar, metaVar, errVar := partialVarNames(meta)
	delete(loopLocals, dataVar)
	delete(loopLocals, propsVar)
	delete(loopLocals, metaVar)
	delete(loopLocals, errVar)
	return true
}

// tryHoistWriteExpr checks whether a depth-zero OpWriteExpr is loop-invariant and returns
// the hoisted OpLet instruction when a new temporary is created.
//
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
// Takes loopLocals (map[string]struct{}) which records names bound inside the loop.
// Takes hoistedTemps (*map[formatExprKey]hoistedExprInfo) which maps invariant
// expressions to their temporary bindings.
//
// Returns midend_dto.StreamOp which holds the temporary binding.
// Returns bool which reports whether the write needs a new hoisted binding.
func (opt *licmOptimiser) tryHoistWriteExpr(
	op midend_dto.StreamOp,
	loopLocals map[string]struct{},
	hoistedTemps *map[formatExprKey]hoistedExprInfo,
) (midend_dto.StreamOp, bool) {
	letKind, ok := letKindForFormat(op.Format)
	if !ok {
		return midend_dto.StreamOp{}, false
	}
	canonKey, pure := canonicalExprKey(op.Expr)
	if !pure {
		return midend_dto.StreamOp{}, false
	}
	key := formatExprKey{format: op.Format, exprKey: canonKey}
	if _, alreadyHoisted := (*hoistedTemps)[key]; alreadyHoisted {
		return midend_dto.StreamOp{}, false
	}
	freeVars := make(map[string]struct{})
	if collectFreeIdentifiers(op.Expr, freeVars) || mapsShareKey(freeVars, loopLocals) {
		return midend_dto.StreamOp{}, false
	}
	if !opt.ensureUsedNames() {
		return midend_dto.StreamOp{}, false
	}

	tempName := nextUniqueTempName(licmTempPrefix, &opt.tempCounter, opt.usedNames)
	if *hoistedTemps == nil {
		*hoistedTemps = make(map[formatExprKey]hoistedExprInfo)
	}
	(*hoistedTemps)[key] = hoistedExprInfo{
		freeVars: freeVars,
		tempName: tempName,
	}
	return midend_dto.StreamOp{
		Expr:           op.Expr,
		ExprAnnotation: op.ExprAnnotation,
		Node:           op.Node,
		Name:           tempName,
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           midend_dto.OpLet,
		Format:         0,
		LetKind:        letKind,
		Flags:          0,
	}, true
}

// emitSummaryRemarks records opt-in PassHoistLoopInvariants summary remarks.
func (opt *licmOptimiser) emitSummaryRemarks() {
	if !opt.remarks.Enabled() {
		return
	}
	if opt.hoistedExprs > 0 {
		recordPassRemark(
			opt.remarks,
			midend_dto.PassHoistLoopInvariants,
			nil,
			remarkCodeLICMExprHoisted,
			fmt.Sprintf("hoisted %d loop-invariant expression(s)", opt.hoistedExprs),
		)
	}
	if opt.hoistedPartials > 0 {
		recordPassRemark(
			opt.remarks,
			midend_dto.PassHoistLoopInvariants,
			nil,
			remarkCodeLICMPartialHoisted,
			fmt.Sprintf("hoisted %d loop-invariant pure partial call(s)", opt.hoistedPartials),
		)
	}
}

// optStreamLICM hoists loop-invariant pure partial calls and formatted expressions out of
// loops behind a non-empty loop guard.
//
// Takes program (*midend_dto.StreamProgram) which contains valid control-flow links.
// Takes remarks (*midend_dto.RemarkSink) which receives opt-in compiler remarks.
//
// Returns bool which reports whether program.Ops was modified.
// Returns error which reports cancellation.
func optStreamLICM(
	ctx context.Context,
	program *midend_dto.StreamProgram,
	remarks *midend_dto.RemarkSink,
) (bool, error) {
	if program == nil || len(program.Ops) == 0 || len(program.ForMetas) == 0 {
		return false, nil
	}
	optimiser := licmOptimiser{
		program:         program,
		remarks:         remarks,
		usedNames:       nil,
		tempCounter:     0,
		hoistedExprs:    0,
		hoistedPartials: 0,
		namesTruncated:  false,
	}
	rewritten, changed, err := optimiser.optimiseRange(ctx, 0, len(program.Ops))
	if err != nil {
		return false, err
	}
	if changed {
		program.Ops = rewritten
	}
	optimiser.emitSummaryRemarks()
	return changed, nil
}

// sliceContainsLICMBarrier checks whether moving instructions could change their effects.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
// Takes ops ([]midend_dto.StreamOp) which contains the instructions to examine.
//
// Returns bool which reports whether ops contains any side-effect or error barrier across
// which loop-invariant expressions must not be hoisted.
func sliceContainsLICMBarrier(program *midend_dto.StreamProgram, ops []midend_dto.StreamOp) bool {
	for index := range ops {
		if opIsSideEffectOrErrorBarrier(program, ops[index]) {
			return true
		}
	}
	return false
}

// collectLoopLocalIdentifiers collects all identifiers introduced by the loop header,
// depth-zero OpLet bindings and depth-zero in-body partial calls inside body.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
// Takes forOp (midend_dto.StreamOp) which opens the loop.
// Takes meta (midend_dto.StreamForMeta) which describes the loop iterable.
// Takes body ([]midend_dto.StreamOp) which contains the loop body instructions.
//
// Returns map[string]struct{} which contains the names bound within the loop.
func collectLoopLocalIdentifiers(
	program *midend_dto.StreamProgram,
	forOp midend_dto.StreamOp,
	meta midend_dto.StreamForMeta,
	body []midend_dto.StreamOp,
) map[string]struct{} {
	locals := make(map[string]struct{})
	addLoopHeaderLocals(forOp, meta, locals)
	depth := 0
	for index := range body {
		op := body[index]
		if changed := updateBlockDepth(op.Kind, &depth); changed || depth != 0 {
			continue
		}
		recordLoopBodyLocal(program, op, locals)
	}
	return locals
}

// updateBlockDepth adjusts depth for control-flow open and close ops, reporting whether
// kind was a boundary instruction.
//
// Takes kind (midend_dto.StreamOpKind) which identifies the instruction.
// Takes depth (*int) which tracks the current nesting depth.
//
// Returns bool which reports whether the instruction marks a block boundary.
func updateBlockDepth(kind midend_dto.StreamOpKind, depth *int) bool {
	switch kind {
	case midend_dto.OpIfBegin, midend_dto.OpForBegin:
		*depth++
		return true
	case midend_dto.OpIfEnd, midend_dto.OpForEnd:
		if *depth > 0 {
			*depth--
		}
		return true
	default:
		return false
	}
}

// recordLoopBodyLocal adds any local variable declared by a depth-zero OpLet or in-body
// OpPartialCall into locals.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
// Takes locals (map[string]struct{}) which receives names bound in the loop body.
func recordLoopBodyLocal(
	program *midend_dto.StreamProgram,
	op midend_dto.StreamOp,
	locals map[string]struct{},
) {
	if op.Kind == midend_dto.OpLet {
		addNonEmptyName(locals, op.Name)
		return
	}
	if op.Kind != midend_dto.OpPartialCall || int(op.MetaIndex) >= len(program.PartialCalls) {
		return
	}
	pMeta := program.PartialCalls[op.MetaIndex]
	if !pMeta.RunsInBody {
		return
	}
	dataVar, propsVar, metaVar, errVar := partialVarNames(pMeta)
	addNonEmptyName(locals, dataVar)
	addNonEmptyName(locals, propsVar)
	addNonEmptyName(locals, metaVar)
	addNonEmptyName(locals, errVar)
}

// addLoopHeaderLocals inserts loop index, item, source ForInExpression binding names and
// map fallback key variables into target.
//
// Takes forOp (midend_dto.StreamOp) which opens the loop.
// Takes meta (midend_dto.StreamForMeta) which describes the loop iterable.
// Takes target (map[string]struct{}) which holds the set of names.
func addLoopHeaderLocals(
	forOp midend_dto.StreamOp,
	meta midend_dto.StreamForMeta,
	target map[string]struct{},
) {
	addNonEmptyName(target, meta.IndexVar)
	addNonEmptyName(target, meta.ItemVar)
	if meta.IsMap {
		target[mapLoopKeyFallbackName] = struct{}{}
	}
	if forOp.Node == nil {
		return
	}
	forDir := forOp.Node.GetDirective(ast_domain.DirectiveFor)
	if forDir == nil {
		return
	}
	forExpr, ok := forDir.Expression.(*ast_domain.ForInExpression)
	if !ok {
		return
	}
	if forExpr.IndexVariable != nil {
		addNonEmptyName(target, forExpr.IndexVariable.Name)
	}
	if forExpr.ItemVariable != nil {
		addNonEmptyName(target, forExpr.ItemVariable.Name)
	}
}

// partialPropsUseAny checks partial arguments for blocked names.
//
// Takes meta (midend_dto.StreamPartialCallMeta) which describes the partial invocation.
// Takes blocked (map[string]struct{}) which lists names that prevent moving the
// expression.
//
// Returns bool which reports whether any PassedProps expression on meta references a
// variable in blocked.
func partialPropsUseAny(meta midend_dto.StreamPartialCallMeta, blocked map[string]struct{}) bool {
	if meta.Invocation == nil {
		return false
	}
	for _, passed := range meta.Invocation.PassedProps {
		if exprSharesAnyName(passed.Expression, blocked) {
			return true
		}
	}
	return false
}

// mapsShareKey checks two sets for overlap.
//
// Takes left (map[string]struct{}) which is the first operand.
// Takes right (map[string]struct{}) which is the second operand.
//
// Returns bool which reports whether left and right have any key in common.
func mapsShareKey(left, right map[string]struct{}) bool {
	for key := range left {
		if _, found := right[key]; found {
			return true
		}
	}
	return false
}

// rewriteHoistedLoopBody drops hoisted partial calls and rewrites every unshadowed
// matching OpWriteExpr in body to read its hoisted raw-bytes temp.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
// Takes body ([]midend_dto.StreamOp) which contains the loop body instructions.
// Takes hoistedTemps (map[formatExprKey]hoistedExprInfo) which maps invariant expressions
// to their temporary bindings.
// Takes hoistedPartials (map[int]struct{}) which records the indices of hoisted partial
// calls.
//
// Returns []midend_dto.StreamOp which contains the rewritten instructions.
// Returns error which reports cancellation.
func rewriteHoistedLoopBody(
	ctx context.Context,
	program *midend_dto.StreamProgram,
	body []midend_dto.StreamOp,
	hoistedTemps map[formatExprKey]hoistedExprInfo,
	hoistedPartials map[int]struct{},
) ([]midend_dto.StreamOp, error) {
	out := make([]midend_dto.StreamOp, 0, len(body))
	var shadowStack []map[string]struct{}

	for index := range body {
		if index&ctxCheckIntervalMask == 0 {
			if err := checkStreamContext(ctx, licmStageName); err != nil {
				return nil, err
			}
		}
		if _, hoisted := hoistedPartials[index]; hoisted {
			continue
		}
		op := body[index]
		if pushed, popped := advanceCSEShadowStack(program, op, &shadowStack); pushed || popped {
			out = append(out, op)
			continue
		}
		if len(shadowStack) > 0 {
			recordNestedBlockDefs(program, op, shadowStack[len(shadowStack)-1])
		}
		if op.Kind == midend_dto.OpWriteExpr {
			out = append(out, maybeReplaceWithRawBytesTemp(op, hoistedTemps, shadowStack))
			continue
		}
		out = append(out, op)
	}
	return out, nil
}

// maybeReplaceWithRawBytesTemp rewrites op to ExprFormatRawBytes reading the hoisted
// temporary when op matches a key in temps and none of its free identifiers is shadowed
// in shadowStack.
//
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
// Takes temps (map[formatExprKey]hoistedExprInfo) which maps hoisted expressions to their
// temporary bindings.
// Takes shadowStack ([]map[string]struct{}) which tracks names bound by enclosing blocks.
//
// Returns midend_dto.StreamOp which uses the temporary when available, or preserves the
// original write.
func maybeReplaceWithRawBytesTemp(
	op midend_dto.StreamOp,
	temps map[formatExprKey]hoistedExprInfo,
	shadowStack []map[string]struct{},
) midend_dto.StreamOp {
	if len(temps) == 0 {
		return op
	}
	canonKey, pure := canonicalExprKey(op.Expr)
	if !pure {
		return op
	}
	info, found := temps[formatExprKey{format: op.Format, exprKey: canonKey}]
	if !found || anyNameShadowed(info.freeVars, shadowStack) {
		return op
	}
	return midend_dto.StreamOp{
		Expr:           makeTempIdent(info.tempName),
		ExprAnnotation: nil,
		Node:           op.Node,
		Name:           "",
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           midend_dto.OpWriteExpr,
		Format:         midend_dto.ExprFormatRawBytes,
		LetKind:        0,
		Flags:          0,
	}
}

// anyNameShadowed checks whether nested bindings hide any free variable.
//
// Takes freeVars (map[string]struct{}) which lists names referenced by the expression.
// Takes shadowStack ([]map[string]struct{}) which tracks names bound by enclosing blocks.
//
// Returns bool which reports whether any identifier in freeVars is shadowed by an
// enclosing nested loop frame in shadowStack.
func anyNameShadowed(freeVars map[string]struct{}, shadowStack []map[string]struct{}) bool {
	for _, frame := range shadowStack {
		if mapsShareKey(freeVars, frame) {
			return true
		}
	}
	return false
}
