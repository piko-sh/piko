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
	// cseStageName identifies this pass in cancellation errors.
	cseStageName = "stream expression deduplication"

	// maxCSETempsPerLoop caps stack-buffered CSE temporaries per loop so stack frame growth
	// stays strictly bounded.
	maxCSETempsPerLoop = 16

	// cseTempPrefix names loop-body CSE stack-formatted temporary variables.
	cseTempPrefix = "_pkc"

	// minCSEOccurrences is the minimum repeated use count required to introduce a
	// stack-buffered CSE temporary.
	minCSEOccurrences = 2

	// remarkCodeCSEApplied marks repeated loop formatting deduplicated into a stack-buffered
	// temporary.
	remarkCodeCSEApplied = "cse-format-deduped"
)

// cseEpochKey pairs a barrier epoch with a formatted expression key so CSE never reuses a
// temporary across a side-effect or error barrier.
type cseEpochKey struct {
	// key pairs format and canonical expression key.
	key formatExprKey

	// epoch increments at every side-effect or error barrier in the loop body.
	epoch int
}

// cseCandidate records one depth-zero OpWriteExpr candidate seen inside a loop body.
type cseCandidate struct {
	// expr is the original pure expression at firstIndex.
	expr ast_domain.Expression

	// annotation carries type metadata for the original OpWriteExpr.
	annotation *ast_domain.GoGeneratorAnnotation

	// node carries originating source location metadata.
	node *ast_domain.TemplateNode

	// freeVars records root identifiers referenced by expr for shadow checks.
	freeVars map[string]struct{}

	// key pairs barrier epoch, format and canonical expression key.
	key cseEpochKey

	// firstIndex is the first depth-zero index in the loop body.
	firstIndex int

	// count is the number of dominated unshadowed matching occurrences.
	count int

	// letKind is the matching stack-buffer StreamLetKind.
	letKind midend_dto.StreamLetKind
}

// cseActiveTemp holds one promoted CSE temporary for loop-body rewriting.
type cseActiveTemp struct {
	// freeVars records root identifiers referenced by the original expression.
	freeVars map[string]struct{}

	// tempName is the unique Go local variable name bound by OpLet.
	tempName string

	// firstIndex is the dominating insertion index in the original loop body.
	firstIndex int
}

// cseOptimiser deduplicates repeated pure OpWriteExpr formatting inside
// OpForBegin..OpForEnd loop bodies using stack-allocated byte buffers.
type cseOptimiser struct {
	// program is the StreamProgram being optimised in place.
	program *midend_dto.StreamProgram

	// remarks receives opt-in compiler remarks when enabled.
	remarks *midend_dto.RemarkSink

	// usedNames tracks every identifier already present in program to avoid temporary
	// variable name collisions, computed lazily on first promotion.
	usedNames map[string]struct{}

	// loopHasBarrier records bottom-up whether each ForMetas entry contains any side-effect
	// or error barrier inside its body.
	loopHasBarrier []bool

	// tempCounter generates sequential _pkc<n> names.
	tempCounter int

	// cseTemps counts stack-buffered temporaries inserted across all loops.
	cseTemps int

	// replacedWrites counts OpWriteExpr instructions rewritten to raw bytes.
	replacedWrites int

	// namesTruncated records whether lazy program identifier collection hit depth truncation
	// so CSE fails closed.
	namesTruncated bool
}

// ensureUsedNames collects reserved names before the first temporary is allocated.
//
// Returns bool which reports whether all names were collected within the depth limit.
func (opt *cseOptimiser) ensureUsedNames() bool {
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

// nestedLoopHasBarrier checks the recorded side-effect and error barriers for a nested
// loop.
//
// Takes op (midend_dto.StreamOp) which is an OpForBegin instruction.
//
// Returns bool which is true when the loop contains a barrier or has an out-of-range
// metadata index.
func (opt *cseOptimiser) nestedLoopHasBarrier(op midend_dto.StreamOp) bool {
	if int(op.MetaIndex) >= len(opt.loopHasBarrier) {
		return true
	}
	return opt.loopHasBarrier[op.MetaIndex]
}

// optimiseRange deduplicates expressions in matched loops, processing inner loops first.
//
// Takes start (int) which is the first instruction index.
// Takes end (int) which is the exclusive upper instruction index.
//
// Returns ops ([]midend_dto.StreamOp) which contains the rewritten instructions.
// Returns hasBarrier (bool) which reports whether any instruction in the range is a
// barrier.
// Returns changed (bool) which reports whether any loop in the range changed.
// Returns err (error) which reports cancellation.
func (opt *cseOptimiser) optimiseRange(
	ctx context.Context,
	start int,
	end int,
) (ops []midend_dto.StreamOp, hasBarrier bool, changed bool, err error) {
	var out []midend_dto.StreamOp
	for cursor := start; cursor < end; {
		if err := checkStreamContextAt(ctx, cursor, cseStageName); err != nil {
			return nil, false, false, err
		}
		op := opt.program.Ops[cursor]
		endIndex := int(op.MatchIndex)
		if op.Kind != midend_dto.OpForBegin || endIndex <= cursor || endIndex >= end {
			hasBarrier = opt.recordRangeBarrier(op, hasBarrier)
			out = appendIfAllocated(out, op)
			cursor++
			continue
		}
		rewrittenBody, innerHasBarrier, loopChanged, err := opt.optimiseLoop(ctx, cursor, endIndex)
		if err != nil {
			return nil, false, false, err
		}
		hasBarrier = hasBarrier || innerHasBarrier || opIsSideEffectOrErrorBarrier(opt.program, op)
		out = opt.appendCSELoopResult(out, start, cursor, end, endIndex, rewrittenBody, loopChanged)
		cursor = endIndex + 1
	}
	if out == nil {
		return opt.program.Ops[start:end], hasBarrier, false, nil
	}
	return out, hasBarrier, true, nil
}

// recordRangeBarrier counts unmatched loop openings as barriers and checks other
// instructions for side effects or errors.
//
// Takes op (midend_dto.StreamOp) which is the current instruction.
// Takes hasBarrier (bool) which tracks whether an earlier op was a barrier.
//
// Returns bool which reports whether the range contains a barrier through this
// instruction.
func (opt *cseOptimiser) recordRangeBarrier(op midend_dto.StreamOp, hasBarrier bool) bool {
	if op.Kind == midend_dto.OpForBegin {
		if int(op.MetaIndex) < len(opt.loopHasBarrier) {
			opt.loopHasBarrier[op.MetaIndex] = true
		}
		return true
	}
	return hasBarrier || opIsSideEffectOrErrorBarrier(opt.program, op)
}

// optimiseLoop optimises one matched OpForBegin..OpForEnd block bottom-up and records its
// barrier summary in loopHasBarrier.
//
// Takes beginIndex (int) which locates OpForBegin.
// Takes endIndex (int) which locates OpForEnd.
//
// Returns body ([]midend_dto.StreamOp) which holds the optimised loop body.
// Returns hasBarrier (bool) which reports whether the loop body contains any barrier.
// Returns changed (bool) which reports whether the loop body changed.
// Returns err (error) which reports cancellation.
func (opt *cseOptimiser) optimiseLoop(
	ctx context.Context,
	beginIndex int,
	endIndex int,
) (body []midend_dto.StreamOp, hasBarrier bool, changed bool, err error) {
	forOp := opt.program.Ops[beginIndex]
	innerBody, innerHasBarrier, innerChanged, err := opt.optimiseRange(ctx, beginIndex+1, endIndex)
	if err != nil {
		return nil, false, false, err
	}
	if innerHasBarrier && int(forOp.MetaIndex) < len(opt.loopHasBarrier) {
		opt.loopHasBarrier[forOp.MetaIndex] = true
	}
	rewrittenBody, bodyChanged, err := opt.cseLoopBody(ctx, innerBody)
	if err != nil {
		return nil, false, false, err
	}
	return rewrittenBody, innerHasBarrier, innerChanged || bodyChanged, nil
}

// appendCSELoopResult appends an unchanged or rewritten loop to out, lazily allocating
// out only when a loop in [start:end) actually changes.
//
// Takes out ([]midend_dto.StreamOp) which holds rewritten instructions so far.
// Takes start (int) which is the enclosing range start index.
// Takes cursor (int) which is the loop's OpForBegin index.
// Takes end (int) which is the enclosing range exclusive end index.
// Takes endIndex (int) which is the loop's OpForEnd index.
// Takes body ([]midend_dto.StreamOp) which holds the rewritten loop body.
// Takes changed (bool) which reports whether this loop changed.
//
// Returns []midend_dto.StreamOp which holds the updated output slice.
func (opt *cseOptimiser) appendCSELoopResult(
	out []midend_dto.StreamOp,
	start, cursor, end, endIndex int,
	body []midend_dto.StreamOp,
	changed bool,
) []midend_dto.StreamOp {
	if !changed {
		if out == nil {
			return nil
		}
		return append(out, opt.program.Ops[cursor:endIndex+1]...)
	}
	out = copyOnWriteStart(out, opt.program.Ops, start, cursor, end)
	out = append(out, opt.program.Ops[cursor])
	out = append(out, body...)
	return append(out, opt.program.Ops[endIndex])
}

// cseLoopBody finds repeated pure OpWriteExpr formatting within body whose first use is
// unconditional (depth zero), inserts one OpLet at that first use and replaces all
// dominated unshadowed uses with ExprFormatRawBytes.
//
// Takes body ([]midend_dto.StreamOp) which contains the loop body instructions.
//
// Returns []midend_dto.StreamOp which contains the rewritten instructions.
// Returns bool which reports whether any expression was deduplicated.
// Returns error which reports cancellation.
func (opt *cseOptimiser) cseLoopBody(ctx context.Context, body []midend_dto.StreamOp) ([]midend_dto.StreamOp, bool, error) {
	if len(body) < minCSEOccurrences {
		return body, false, nil
	}
	orderedCandidates, err := opt.collectLoopCSECandidates(ctx, body)
	if err != nil || len(orderedCandidates) == 0 {
		return body, false, err
	}

	insertAt, activeTemps, promoted := opt.promoteLoopCSECandidates(orderedCandidates)
	if promoted == 0 {
		return body, false, nil
	}
	rewritten, err := opt.rewriteCSELoopBody(ctx, body, insertAt, activeTemps)
	if err != nil {
		return nil, false, err
	}
	return rewritten, true, nil
}

// promoteLoopCSECandidates assigns temporaries to repeated expressions when all reserved
// names are known.
//
// Takes orderedCandidates ([]*cseCandidate) which lists candidates in order.
//
// Returns map[int]midend_dto.StreamOp which maps insertion indices to OpLet ops.
// Returns map[cseEpochKey]cseActiveTemp which maps keys to active temporaries.
// Returns int which counts promoted temporaries.
func (opt *cseOptimiser) promoteLoopCSECandidates(
	orderedCandidates []*cseCandidate,
) (map[int]midend_dto.StreamOp, map[cseEpochKey]cseActiveTemp, int) {
	var insertAt map[int]midend_dto.StreamOp
	var activeTemps map[cseEpochKey]cseActiveTemp
	promoted := 0

	for _, cand := range orderedCandidates {
		if cand.count < minCSEOccurrences || promoted >= maxCSETempsPerLoop {
			continue
		}
		if !opt.ensureUsedNames() {
			return nil, nil, 0
		}
		if insertAt == nil {
			insertAt = make(map[int]midend_dto.StreamOp)
			activeTemps = make(map[cseEpochKey]cseActiveTemp)
		}
		tempName := nextUniqueTempName(cseTempPrefix, &opt.tempCounter, opt.usedNames)
		insertAt[cand.firstIndex] = midend_dto.StreamOp{
			Expr:           cand.expr,
			ExprAnnotation: cand.annotation,
			Node:           cand.node,
			Name:           tempName,
			TextOffset:     0,
			TextLength:     0,
			MetaIndex:      0,
			MatchIndex:     0,
			Kind:           midend_dto.OpLet,
			Format:         0,
			LetKind:        cand.letKind,
			Flags:          0,
		}
		activeTemps[cand.key] = cseActiveTemp{
			freeVars:   cand.freeVars,
			tempName:   tempName,
			firstIndex: cand.firstIndex,
		}
		promoted++
		opt.cseTemps++
		opt.replacedWrites += cand.count
	}
	return insertAt, activeTemps, promoted
}

// nextCSEEpoch advances epoch when op is a side-effect barrier or opens a nested loop
// containing one.
//
// Takes op (midend_dto.StreamOp) which is the current instruction.
// Takes epoch (int) which is the active barrier epoch.
//
// Returns int which holds the updated barrier epoch.
func (opt *cseOptimiser) nextCSEEpoch(op midend_dto.StreamOp, epoch int) int {
	if op.Kind == midend_dto.OpForBegin && opt.nestedLoopHasBarrier(op) {
		epoch++
	}
	if opIsSideEffectOrErrorBarrier(opt.program, op) {
		epoch++
	}
	return epoch
}

// collectLoopCSECandidates scans body to find every pure OpWriteExpr whose first
// occurrence is at depth zero and counts all dominated unshadowed uses within the same
// side-effect barrier epoch.
//
// Takes body ([]midend_dto.StreamOp) which contains the loop body instructions.
//
// Returns []*cseCandidate which lists the candidates for shared formatting.
// Returns error which reports cancellation.
func (opt *cseOptimiser) collectLoopCSECandidates(
	ctx context.Context,
	body []midend_dto.StreamOp,
) ([]*cseCandidate, error) {
	var byKey map[cseEpochKey]*cseCandidate
	var ordered []*cseCandidate
	var shadowStack []map[string]struct{}
	epoch := 0

	for index := range body {
		if err := checkStreamContextAt(ctx, index, cseStageName); err != nil {
			return nil, err
		}
		op := body[index]
		epoch = opt.nextCSEEpoch(op, epoch)
		if pushed, popped := advanceCSEShadowStack(opt.program, op, &shadowStack); pushed || popped {
			continue
		}
		if len(shadowStack) > 0 {
			recordNestedBlockDefs(opt.program, op, shadowStack[len(shadowStack)-1])
		}
		if op.Kind != midend_dto.OpWriteExpr {
			continue
		}
		if byKey == nil {
			byKey = make(map[cseEpochKey]*cseCandidate)
		}
		if cand := recordCSECandidateOp(op, index, epoch, shadowStack, byKey); cand != nil {
			ordered = append(ordered, cand)
		}
	}
	return ordered, nil
}

// rewriteCSELoopBody binds each promoted expression at its first use and reuses the
// formatted bytes for matching writes until a barrier or shadowing binding.
//
// Takes body ([]midend_dto.StreamOp) which contains the loop body instructions.
// Takes insertAt (map[int]midend_dto.StreamOp) which maps instruction indices to new
// bindings.
// Takes activeTemps (map[cseEpochKey]cseActiveTemp) which maps available expressions to
// their temporary bindings.
//
// Returns []midend_dto.StreamOp which contains the rewritten instructions.
// Returns error which reports cancellation.
func (opt *cseOptimiser) rewriteCSELoopBody(
	ctx context.Context,
	body []midend_dto.StreamOp,
	insertAt map[int]midend_dto.StreamOp,
	activeTemps map[cseEpochKey]cseActiveTemp,
) ([]midend_dto.StreamOp, error) {
	out := make([]midend_dto.StreamOp, 0, len(body)+len(insertAt))
	var shadowStack []map[string]struct{}
	epoch := 0

	for index := range body {
		if err := checkStreamContextAt(ctx, index, cseStageName); err != nil {
			return nil, err
		}
		if letOp, hasInsert := insertAt[index]; hasInsert {
			out = append(out, letOp)
		}
		op := body[index]
		epoch = opt.nextCSEEpoch(op, epoch)
		if pushed, popped := advanceCSEShadowStack(opt.program, op, &shadowStack); pushed || popped {
			out = append(out, op)
			continue
		}
		if len(shadowStack) > 0 {
			recordNestedBlockDefs(opt.program, op, shadowStack[len(shadowStack)-1])
		}
		if op.Kind == midend_dto.OpWriteExpr {
			op = maybeRewriteCSEWrite(op, index, epoch, activeTemps, shadowStack)
		}
		out = append(out, op)
	}
	return out, nil
}

// emitSummaryRemarks emits opt-in PassDeduplicateStreamExpressions remarks when applied.
func (opt *cseOptimiser) emitSummaryRemarks() {
	if opt.cseTemps == 0 || !opt.remarks.Enabled() {
		return
	}
	recordPassRemark(
		opt.remarks,
		midend_dto.PassDeduplicateStreamExpressions,
		nil,
		remarkCodeCSEApplied,
		fmt.Sprintf("deduplicated %d repeated expression write(s) into %d stack temporary(s)", opt.replacedWrites, opt.cseTemps),
	)
}

// optStreamCSE deduplicates repeated pure OpWriteExpr formatting inside
// OpForBegin..OpForEnd loops using stack-allocated byte buffers.
//
// Takes program (*midend_dto.StreamProgram) which contains valid control-flow links prior
// to final coalescing.
// Takes remarks (*midend_dto.RemarkSink) which receives opt-in compiler remarks.
//
// Returns bool which reports whether program.Ops was modified.
// Returns error which reports cancellation.
func optStreamCSE(
	ctx context.Context,
	program *midend_dto.StreamProgram,
	remarks *midend_dto.RemarkSink,
) (bool, error) {
	if program == nil || len(program.Ops) == 0 || len(program.ForMetas) == 0 {
		return false, nil
	}
	optimiser := cseOptimiser{
		program:        program,
		remarks:        remarks,
		usedNames:      nil,
		loopHasBarrier: make([]bool, len(program.ForMetas)),
		tempCounter:    0,
		cseTemps:       0,
		replacedWrites: 0,
		namesTruncated: false,
	}
	rewritten, _, changed, err := optimiser.optimiseRange(ctx, 0, len(program.Ops))
	if err != nil {
		return false, err
	}
	if changed {
		program.Ops = rewritten
	}
	optimiser.emitSummaryRemarks()
	return changed, nil
}

// recordCSECandidateOp increments an existing CSE candidate count or registers a new
// depth-zero candidate in byKey.
//
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
// Takes index (int) which identifies the current instruction.
// Takes epoch (int) which distinguishes expressions separated by barriers.
// Takes shadowStack ([]map[string]struct{}) which tracks names bound by enclosing blocks.
// Takes byKey (map[cseEpochKey]*cseCandidate) which groups candidates by expression and
// epoch.
//
// Returns *cseCandidate which identifies the new candidate, or is nil if none was added.
func recordCSECandidateOp(
	op midend_dto.StreamOp,
	index int,
	epoch int,
	shadowStack []map[string]struct{},
	byKey map[cseEpochKey]*cseCandidate,
) *cseCandidate {
	letKind, ok := letKindForFormat(op.Format)
	if !ok {
		return nil
	}
	canonKey, pure := canonicalExprKey(op.Expr)
	if !pure {
		return nil
	}
	key := cseEpochKey{
		key:   formatExprKey{format: op.Format, exprKey: canonKey},
		epoch: epoch,
	}
	if existing, found := byKey[key]; found {
		if !anyNameShadowed(existing.freeVars, shadowStack) {
			existing.count++
		}
		return nil
	}
	if len(shadowStack) != 0 {
		return nil
	}
	freeVars := make(map[string]struct{})
	if collectFreeIdentifiers(op.Expr, freeVars) {
		return nil
	}
	cand := &cseCandidate{
		expr:       op.Expr,
		annotation: op.ExprAnnotation,
		node:       op.Node,
		freeVars:   freeVars,
		key:        key,
		firstIndex: index,
		count:      1,
		letKind:    letKind,
	}
	byKey[key] = cand
	return cand
}

// advanceCSEShadowStack updates shadowStack for nested OpIfBegin/OpIfEnd and
// OpForBegin/OpForEnd boundaries inside a loop body.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
// Takes shadowStack (*[]map[string]struct{}) which tracks names bound by enclosing
// blocks.
//
// Returns pushed (bool) which reports whether a scope opened.
// Returns popped (bool) which reports whether a scope closed.
func advanceCSEShadowStack(
	program *midend_dto.StreamProgram,
	op midend_dto.StreamOp,
	shadowStack *[]map[string]struct{},
) (pushed bool, popped bool) {
	switch op.Kind {
	case midend_dto.OpIfBegin:
		*shadowStack = append(*shadowStack, make(map[string]struct{}))
		return true, false
	case midend_dto.OpElseIf, midend_dto.OpElse:
		if len(*shadowStack) > 0 {
			(*shadowStack)[len(*shadowStack)-1] = make(map[string]struct{})
		}
		return true, false
	case midend_dto.OpForBegin:
		frame := make(map[string]struct{})
		if int(op.MetaIndex) < len(program.ForMetas) {
			addLoopHeaderLocals(op, program.ForMetas[op.MetaIndex], frame)
		}
		*shadowStack = append(*shadowStack, frame)
		return true, false
	case midend_dto.OpIfEnd, midend_dto.OpForEnd:
		if len(*shadowStack) > 0 {
			*shadowStack = (*shadowStack)[:len(*shadowStack)-1]
		}
		return false, true
	default:
		return false, false
	}
}

// recordNestedBlockDefs records any local variable introduced by op into frame so
// shadowed references inside nested blocks are not replaced.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
// Takes frame (map[string]struct{}) which receives names declared in the block.
func recordNestedBlockDefs(
	program *midend_dto.StreamProgram,
	op midend_dto.StreamOp,
	frame map[string]struct{},
) {
	switch op.Kind {
	case midend_dto.OpLet:
		addNonEmptyName(frame, op.Name)
	case midend_dto.OpPartialCall:
		if int(op.MetaIndex) < len(program.PartialCalls) {
			meta := program.PartialCalls[op.MetaIndex]
			if meta.RunsInBody {
				dataVar, propsVar, metaVar, errVar := partialVarNames(meta)
				addNonEmptyName(frame, dataVar)
				addNonEmptyName(frame, propsVar)
				addNonEmptyName(frame, metaVar)
				addNonEmptyName(frame, errVar)
			}
		}
	default:
	}
}

// maybeRewriteCSEWrite replaces op with ExprFormatRawBytes when op matches an active CSE
// temporary in the same barrier epoch that dominates index and is not shadowed.
//
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
// Takes index (int) which identifies the current instruction.
// Takes epoch (int) which distinguishes expressions separated by barriers.
// Takes activeTemps (map[cseEpochKey]cseActiveTemp) which maps available expressions to
// their temporary bindings.
// Takes shadowStack ([]map[string]struct{}) which tracks names bound by enclosing blocks.
//
// Returns midend_dto.StreamOp which uses the temporary when available, or preserves the
// original write.
func maybeRewriteCSEWrite(
	op midend_dto.StreamOp,
	index int,
	epoch int,
	activeTemps map[cseEpochKey]cseActiveTemp,
	shadowStack []map[string]struct{},
) midend_dto.StreamOp {
	canonKey, pure := canonicalExprKey(op.Expr)
	if !pure {
		return op
	}
	active, found := activeTemps[cseEpochKey{
		key:   formatExprKey{format: op.Format, exprKey: canonKey},
		epoch: epoch,
	}]
	if !found || index < active.firstIndex || anyNameShadowed(active.freeVars, shadowStack) {
		return op
	}
	return midend_dto.StreamOp{
		Expr:           makeTempIdent(active.tempName),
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
