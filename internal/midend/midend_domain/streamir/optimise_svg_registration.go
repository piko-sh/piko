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
	"slices"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/safeconv"
)

const (
	// svgRegStageName identifies this pass in cancellation errors.
	svgRegStageName = "stream SVG registration optimisation"

	// svgBitsetWordBits is the number of symbol indices stored in one uint64 word.
	svgBitsetWordBits = 64

	// hoistedLoopGuardOpsCap counts OpIfBegin, OpIfEnd, OpForBegin and OpForEnd surrounding
	// a hoisted loop registration block.
	hoistedLoopGuardOpsCap = 4

	// remarkCodeSVGRegDeduped marks an eliminated redundant OpRegisterSVGSymbols.
	remarkCodeSVGRegDeduped = "svg-reg-deduped"

	// remarkCodeSVGRegHoisted marks a loop-body SVG registration hoisted to a pre-loop
	// non-empty guard.
	remarkCodeSVGRegHoisted = "svg-reg-hoisted"

	// remarkCodeSVGRegMerged marks adjacent contiguous OpRegisterSVGSymbols merged into a
	// single slice registration.
	remarkCodeSVGRegMerged = "svg-reg-merged"
)

// svgSymbolBitset tracks which indices in StreamProgram.StaticSVGSymbols are guaranteed
// registered along every control-flow path reaching the current op.
type svgSymbolBitset struct {
	// words stores one bit per static SVG symbol index.
	words []uint64
}

// svgSymbolRange represents a half-open range [low, high) of static SVG symbol indices.
type svgSymbolRange struct {
	// low is the inclusive start index in StaticSVGSymbols.
	low int

	// high is the exclusive end index in StaticSVGSymbols.
	high int
}

// svgIfBranchSpan records the header op index and body bounds of one branch inside an
// OpIfBegin..OpIfEnd chain.
type svgIfBranchSpan struct {
	// headerIndex is the index of OpIfBegin, OpElseIf or OpElse.
	headerIndex int

	// bodyStart is the first instruction inside the branch body.
	bodyStart int

	// bodyEnd is the exclusive end index of the branch body.
	bodyEnd int
}

// svgRegistrationOptimiser eliminates redundant OpRegisterSVGSymbols instructions, hoists
// unconditional loop-body registrations behind non-empty loop guards, and merges
// contiguous straight-line registrations.
type svgRegistrationOptimiser struct {
	// program is the StreamProgram being optimised in place.
	program *midend_dto.StreamProgram

	// remarks receives opt-in compiler remarks when enabled.
	remarks *midend_dto.RemarkSink

	// totalSymbols caches len(program.StaticSVGSymbols).
	totalSymbols int

	// changed reports whether any SVG registration op was modified, removed, hoisted or
	// merged.
	changed bool
}

// clone returns an independent copy of the bitset.
//
// Returns svgSymbolBitset which holds an independent copy of the registrations.
func (bitset svgSymbolBitset) clone() svgSymbolBitset {
	return svgSymbolBitset{words: slices.Clone(bitset.words)}
}

// has tests a symbol's registration bit.
//
// Takes symbolIndex (int) which identifies the SVG symbol.
//
// Returns bool which reports whether symbolIndex is marked registered.
func (bitset svgSymbolBitset) has(symbolIndex int) bool {
	if symbolIndex < 0 {
		return false
	}
	wordIndex := symbolIndex / svgBitsetWordBits
	if wordIndex >= len(bitset.words) {
		return false
	}
	bitMask := uint64(1) << uint(symbolIndex%svgBitsetWordBits)
	return bitset.words[wordIndex]&bitMask != 0
}

// set marks symbolIndex as registered.
//
// Takes symbolIndex (int) which identifies the SVG symbol.
func (bitset svgSymbolBitset) set(symbolIndex int) {
	if symbolIndex < 0 {
		return
	}
	wordIndex := symbolIndex / svgBitsetWordBits
	if wordIndex >= len(bitset.words) {
		return
	}
	bitset.words[wordIndex] |= uint64(1) << uint(symbolIndex%svgBitsetWordBits)
}

// setRange marks every index in [low, high) as registered.
//
// Takes low (int) which is the inclusive lower symbol index.
// Takes high (int) which is the exclusive upper symbol index.
func (bitset svgSymbolBitset) setRange(low, high int) {
	for index := low; index < high; index++ {
		bitset.set(index)
	}
}

// intersectWith replaces bitset with the bitwise intersection of bitset and other.
//
// Takes other (svgSymbolBitset) which holds the registrations to combine.
func (bitset svgSymbolBitset) intersectWith(other svgSymbolBitset) {
	limit := min(len(bitset.words), len(other.words))
	for index := range limit {
		bitset.words[index] &= other.words[index]
	}
	for index := limit; index < len(bitset.words); index++ {
		bitset.words[index] = 0
	}
}

// unionWith adds all bits set in other into bitset.
//
// Takes other (svgSymbolBitset) which holds the registrations to combine.
func (bitset svgSymbolBitset) unionWith(other svgSymbolBitset) {
	limit := min(len(bitset.words), len(other.words))
	for index := range limit {
		bitset.words[index] |= other.words[index]
	}
}

// optimiseBlock removes redundant SVG registrations in the instruction range. A loop may
// run zero times, so only registrations known before it are guaranteed after it.
//
// Takes start (int) which is the first instruction index.
// Takes end (int) which is the exclusive upper instruction index.
// Takes entryKnown (svgSymbolBitset) which records symbols registered on entry.
//
// Returns []midend_dto.StreamOp which contains the rewritten instructions.
// Returns svgSymbolBitset which records guaranteed registrations on exit.
// Returns error which reports cancellation.
func (opt *svgRegistrationOptimiser) optimiseBlock(
	ctx context.Context,
	start int,
	end int,
	entryKnown svgSymbolBitset,
) ([]midend_dto.StreamOp, svgSymbolBitset, error) {
	out := make([]midend_dto.StreamOp, 0, end-start)
	known := entryKnown.clone()

	for cursor := start; cursor < end; {
		if err := checkStreamContextAt(ctx, cursor, svgRegStageName); err != nil {
			return nil, svgSymbolBitset{}, err
		}
		var err error
		out, known, cursor, err = opt.optimiseBlockStep(ctx, cursor, end, known, out)
		if err != nil {
			return nil, svgSymbolBitset{}, err
		}
	}
	return out, known, nil
}

// optimiseBlockStep processes one instruction or matched control-flow block at cursor
// during SVG registration optimisation.
//
// Takes cursor (int) which locates the current instruction.
// Takes end (int) which is the exclusive upper bound of the enclosing block.
// Takes known (svgSymbolBitset) which records symbols registered before cursor.
// Takes out ([]midend_dto.StreamOp) which accumulates rewritten instructions.
//
// Returns nextOut ([]midend_dto.StreamOp) which holds the updated output slice.
// Returns nextKnown (svgSymbolBitset) which records symbols registered after the step.
// Returns nextCursor (int) which locates the next instruction to visit.
// Returns err (error) which reports cancellation.
func (opt *svgRegistrationOptimiser) optimiseBlockStep(
	ctx context.Context,
	cursor int,
	end int,
	known svgSymbolBitset,
	out []midend_dto.StreamOp,
) (nextOut []midend_dto.StreamOp, nextKnown svgSymbolBitset, nextCursor int, err error) {
	op := opt.program.Ops[cursor]
	switch op.Kind {
	case midend_dto.OpRegisterSVGSymbols:
		return opt.optimiseRegOp(op, known, out), known, cursor + 1, nil
	case midend_dto.OpIfBegin:
		endIndex := int(op.MatchIndex)
		if endIndex <= cursor || endIndex >= end {
			return append(out, op), known, cursor + 1, nil
		}
		ifOps, exitKnown, err := opt.optimiseIfChain(ctx, cursor, endIndex, known)
		if err != nil {
			return nil, svgSymbolBitset{}, 0, err
		}
		return append(out, ifOps...), exitKnown, endIndex + 1, nil
	case midend_dto.OpForBegin:
		endIndex := int(op.MatchIndex)
		if endIndex <= cursor || endIndex >= end {
			return append(out, op), known, cursor + 1, nil
		}
		loopOps, err := opt.optimiseForLoop(ctx, cursor, endIndex, known)
		if err != nil {
			return nil, svgSymbolBitset{}, 0, err
		}
		return append(out, loopOps...), known, endIndex + 1, nil
	default:
		return append(out, op), known, cursor + 1, nil
	}
}

// optimiseRegOp trims registered symbols from the ends of a registration range and drops
// the instruction if no symbols remain.
//
// Takes op (midend_dto.StreamOp) which is the registration op.
// Takes known (svgSymbolBitset) which is updated to include the surviving range.
// Takes out ([]midend_dto.StreamOp) which receives surviving instructions.
//
// Returns []midend_dto.StreamOp which holds the updated output slice.
func (opt *svgRegistrationOptimiser) optimiseRegOp(
	op midend_dto.StreamOp,
	known svgSymbolBitset,
	out []midend_dto.StreamOp,
) []midend_dto.StreamOp {
	low, high := svgRegRange(op, opt.totalSymbols)
	trimmedLow, trimmedHigh := trimKnownSVGRange(low, high, known)
	if trimmedLow >= trimmedHigh {
		opt.changed = true
		if opt.remarks.Enabled() {
			opt.recordRemark(op.Node, remarkCodeSVGRegDeduped, fmt.Sprintf("removed redundant SVG registration [%d:%d]", low, high))
		}
		return out
	}
	if trimmedLow != low || trimmedHigh != high {
		opt.changed = true
	}
	known.setRange(trimmedLow, trimmedHigh)
	return append(out, makeSVGRegOp(trimmedLow, trimmedHigh, opt.totalSymbols, op.Node))
}

// optimiseIfChain optimises every branch of an OpIfBegin..OpIfEnd chain and computes the
// join-point intersection when an OpElse branch is present.
//
// Takes start (int) which is the first instruction index.
// Takes endIndex (int) which identifies the closing instruction.
// Takes entryKnown (svgSymbolBitset) which records symbols registered on entry.
//
// Returns []midend_dto.StreamOp which contains the rewritten instructions.
// Returns svgSymbolBitset which records guaranteed registrations on exit.
// Returns error which reports cancellation.
func (opt *svgRegistrationOptimiser) optimiseIfChain(
	ctx context.Context,
	start int,
	endIndex int,
	entryKnown svgSymbolBitset,
) ([]midend_dto.StreamOp, svgSymbolBitset, error) {
	branches, hasElse := collectIfBranchSpans(opt.program.Ops, start, endIndex)
	out := make([]midend_dto.StreamOp, 0, endIndex-start+1)

	var joinedKnown svgSymbolBitset
	hasJoined := false

	for _, branch := range branches {
		out = append(out, opt.program.Ops[branch.headerIndex])
		branchOps, branchExit, err := opt.optimiseBlock(ctx, branch.bodyStart, branch.bodyEnd, entryKnown)
		if err != nil {
			return nil, svgSymbolBitset{}, err
		}
		out = append(out, branchOps...)
		if hasElse {
			if !hasJoined {
				joinedKnown = branchExit.clone()
				hasJoined = true
			} else {
				joinedKnown.intersectWith(branchExit)
			}
		}
	}
	out = append(out, opt.program.Ops[endIndex])

	if hasElse && hasJoined {
		return out, joinedKnown, nil
	}
	return out, entryKnown.clone(), nil
}

// optimiseForLoop hoists unconditional loop-body SVG registrations ahead of OpForBegin
// inside a non-empty loop guard when doing so preserves exact sprite order and avoids
// side-effecting re-evaluation.
//
// Takes start (int) which is the first instruction index.
// Takes endIndex (int) which identifies the closing instruction.
// Takes entryKnown (svgSymbolBitset) which records symbols registered on entry.
//
// Returns []midend_dto.StreamOp which contains the rewritten instructions.
// Returns error which reports cancellation.
func (opt *svgRegistrationOptimiser) optimiseForLoop(
	ctx context.Context,
	start int,
	endIndex int,
	entryKnown svgSymbolBitset,
) ([]midend_dto.StreamOp, error) {
	forOp := opt.program.Ops[start]
	var hoistedRanges []svgSymbolRange
	hoistedSet := newSVGSymbolBitset(opt.totalSymbols)

	if int(forOp.MetaIndex) < len(opt.program.ForMetas) {
		meta := opt.program.ForMetas[forOp.MetaIndex]
		if isHoistableLoopIterable(meta) {
			hoistedRanges, hoistedSet = opt.collectHoistableLoopSVGRanges(start+1, endIndex, entryKnown)
		}
	}

	bodyKnown := entryKnown.clone()
	bodyKnown.unionWith(hoistedSet)
	bodyOps, _, err := opt.optimiseBlock(ctx, start+1, endIndex, bodyKnown)
	if err != nil {
		return nil, err
	}

	if len(hoistedRanges) == 0 {
		out := make([]midend_dto.StreamOp, 0, len(bodyOps)+2)
		out = append(out, forOp)
		out = append(out, bodyOps...)
		out = append(out, opt.program.Ops[endIndex])
		return out, nil
	}

	opt.changed = true
	mergedHoisted := mergeContiguousRanges(hoistedRanges)
	meta := opt.program.ForMetas[forOp.MetaIndex]
	guardFlags := midend_dto.StreamOpFlagIfNonEmpty
	if meta.IsIntRange {
		guardFlags |= midend_dto.StreamOpFlagIfIntRange
	}

	if opt.remarks.Enabled() {
		opt.recordRemark(forOp.Node, remarkCodeSVGRegHoisted, fmt.Sprintf("hoisted %d SVG registration range(s) before loop", len(mergedHoisted)))
	}

	out := make([]midend_dto.StreamOp, 0, len(mergedHoisted)+len(bodyOps)+hoistedLoopGuardOpsCap)
	out = append(out, midend_dto.StreamOp{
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
	})
	for _, hoistedRange := range mergedHoisted {
		out = append(out, makeSVGRegOp(hoistedRange.low, hoistedRange.high, opt.totalSymbols, forOp.Node))
	}
	out = append(out, controlBoundaryOp(midend_dto.OpIfEnd, forOp.Node), forOp)
	out = append(out, bodyOps...)
	out = append(out, opt.program.Ops[endIndex])
	return out, nil
}

// collectHoistableLoopSVGRanges scans the loop body at nesting depth zero, collecting
// unregistered OpRegisterSVGSymbols ranges until an earlier op could register an
// unregistered SVG first (preserving exact sprite order).
//
// Takes bodyStart (int) which is the first loop body instruction index.
// Takes bodyEnd (int) which is the exclusive upper loop body index.
// Takes entryKnown (svgSymbolBitset) which records symbols registered on entry.
//
// Returns []svgSymbolRange which lists the ranges to move before the loop.
// Returns svgSymbolBitset which records the symbols in those ranges.
func (opt *svgRegistrationOptimiser) collectHoistableLoopSVGRanges(
	bodyStart int,
	bodyEnd int,
	entryKnown svgSymbolBitset,
) ([]svgSymbolRange, svgSymbolBitset) {
	knownOrHoisted := entryKnown.clone()
	hoistedSet := newSVGSymbolBitset(opt.totalSymbols)
	var ranges []svgSymbolRange

	for cursor := bodyStart; cursor < bodyEnd; {
		op := opt.program.Ops[cursor]
		if opt.opBlocksSVGHoist(op) {
			return ranges, hoistedSet
		}
		if op.Kind == midend_dto.OpIfBegin || op.Kind == midend_dto.OpForBegin {
			nestedEnd, ok := opt.skipSafeNestedSVGBlock(cursor, bodyEnd, knownOrHoisted)
			if !ok {
				return ranges, hoistedSet
			}
			cursor = nestedEnd + 1
			continue
		}
		if op.Kind == midend_dto.OpRegisterSVGSymbols {
			ranges = opt.recordHoistableSVGRange(op, knownOrHoisted, hoistedSet, ranges)
		}
		cursor++
	}
	return ranges, hoistedSet
}

// opBlocksSVGHoist checks whether an instruction constrains SVG registration order.
//
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
//
// Returns bool which reports whether op directly blocks hoisting any later loop SVG
// registrations ahead of it.
func (opt *svgRegistrationOptimiser) opBlocksSVGHoist(op midend_dto.StreamOp) bool {
	switch op.Kind {
	case midend_dto.OpTreeHole, midend_dto.OpDynamicSVGCall, midend_dto.OpContentSlot:
		return true
	case midend_dto.OpPartialCall:
		return opt.partialCallBlocksSVGHoist(op)
	default:
		return false
	}
}

// skipSafeNestedSVGBlock checks whether a nested OpIfBegin/OpForBegin block inside a loop
// cannot register an unknown SVG symbol, returning its MatchIndex.
//
// Takes cursor (int) which identifies the nested block header.
// Takes bodyEnd (int) which is the exclusive upper loop body index.
// Takes knownOrHoisted (svgSymbolBitset) which tracks prior and hoisted registrations.
//
// Returns int which identifies the closing instruction when safe.
// Returns bool which reports whether scanning can skip the block.
func (opt *svgRegistrationOptimiser) skipSafeNestedSVGBlock(
	cursor int,
	bodyEnd int,
	knownOrHoisted svgSymbolBitset,
) (int, bool) {
	nestedEnd := int(opt.program.Ops[cursor].MatchIndex)
	if nestedEnd <= cursor || nestedEnd >= bodyEnd {
		return 0, false
	}
	if opt.blockMayRegisterUnknownSVG(cursor+1, nestedEnd, knownOrHoisted) {
		return 0, false
	}
	return nestedEnd, true
}

// recordHoistableSVGRange trims known symbols from op and appends any remaining range to
// ranges while marking it in knownOrHoisted and hoistedSet.
//
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
// Takes knownOrHoisted (svgSymbolBitset) which tracks prior and hoisted registrations.
// Takes hoistedSet (svgSymbolBitset) which records symbols moved before the loop.
// Takes ranges ([]svgSymbolRange) which holds the registration ranges in emission order.
//
// Returns []svgSymbolRange which includes the remaining range after trimming known
// symbols.
func (opt *svgRegistrationOptimiser) recordHoistableSVGRange(
	op midend_dto.StreamOp,
	knownOrHoisted svgSymbolBitset,
	hoistedSet svgSymbolBitset,
	ranges []svgSymbolRange,
) []svgSymbolRange {
	low, high := svgRegRange(op, opt.totalSymbols)
	trimmedLow, trimmedHigh := trimKnownSVGRange(low, high, knownOrHoisted)
	if trimmedLow < trimmedHigh {
		ranges = append(ranges, svgSymbolRange{low: trimmedLow, high: trimmedHigh})
		knownOrHoisted.setRange(trimmedLow, trimmedHigh)
		hoistedSet.setRange(trimmedLow, trimmedHigh)
	}
	return ranges
}

// blockMayRegisterUnknownSVG checks a block for registrations outside the known set.
//
// Takes start (int) which is the first instruction index.
// Takes end (int) which is the exclusive upper instruction index.
// Takes known (svgSymbolBitset) which records symbols already registered.
//
// Returns bool which reports whether ops[start:end] contains any op that might register
// an SVG symbol not already marked in known.
func (opt *svgRegistrationOptimiser) blockMayRegisterUnknownSVG(
	start int,
	end int,
	known svgSymbolBitset,
) bool {
	for index := start; index < end; index++ {
		op := opt.program.Ops[index]
		switch op.Kind {
		case midend_dto.OpTreeHole, midend_dto.OpDynamicSVGCall, midend_dto.OpContentSlot:
			return true
		case midend_dto.OpPartialCall:
			if opt.partialCallBlocksSVGHoist(op) {
				return true
			}
		case midend_dto.OpRegisterSVGSymbols:
			low, high := svgRegRange(op, opt.totalSymbols)
			trimmedLow, trimmedHigh := trimKnownSVGRange(low, high, known)
			if trimmedLow < trimmedHigh {
				return true
			}
		default:
		}
	}
	return false
}

// partialCallBlocksSVGHoist checks the render effects of a partial call.
//
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
//
// Returns bool which reports whether an OpPartialCall may have side effects or return an
// error, preventing SVG registrations after it from being hoisted ahead of the loop.
func (opt *svgRegistrationOptimiser) partialCallBlocksSVGHoist(op midend_dto.StreamOp) bool {
	if int(op.MetaIndex) >= len(opt.program.PartialCalls) {
		return true
	}
	meta := opt.program.PartialCalls[op.MetaIndex]
	return !isPartialPureMetadata(meta) || !meta.ReturnsNilError
}

// mergeContiguousSVGRegs coalesces contiguous OpRegisterSVGSymbols ranges within the same
// straight-line basic block into a single registration call.
//
// Takes ops ([]midend_dto.StreamOp) which contains the instructions to examine.
//
// Returns []midend_dto.StreamOp which contains the rewritten instructions.
// Returns error which reports cancellation.
func (opt *svgRegistrationOptimiser) mergeContiguousSVGRegs(
	ctx context.Context,
	ops []midend_dto.StreamOp,
) ([]midend_dto.StreamOp, error) {
	out := make([]midend_dto.StreamOp, 0, len(ops))
	activeIndex := -1
	activeLow := 0
	activeHigh := 0

	for index := range ops {
		if err := checkStreamContextAt(ctx, index, svgRegStageName); err != nil {
			return nil, err
		}
		op := ops[index]
		if op.Kind == midend_dto.OpRegisterSVGSymbols {
			out, activeIndex, activeLow, activeHigh = opt.mergeSVGRegOp(op, out, activeIndex, activeLow, activeHigh)
			continue
		}
		if breaksSVGRegMergeWindow(op.Kind) {
			activeIndex = -1
		}
		out = append(out, op)
	}
	return out, nil
}

// mergeSVGRegOp merges op into the active contiguous registration window when adjacent,
// or opens a new merge window in out.
//
// Takes op (midend_dto.StreamOp) which is an OpRegisterSVGSymbols instruction.
// Takes out ([]midend_dto.StreamOp) which holds merged instructions so far.
// Takes activeIndex (int) which locates the active registration in out, or -1.
// Takes activeLow (int) which is the active window's inclusive lower symbol index.
// Takes activeHigh (int) which is the active window's exclusive upper symbol index.
//
// Returns nextOut ([]midend_dto.StreamOp) which holds the updated instruction slice.
// Returns nextIndex (int) which locates the active registration window.
// Returns nextLow (int) which is the updated window lower bound.
// Returns nextHigh (int) which is the updated window upper bound.
func (opt *svgRegistrationOptimiser) mergeSVGRegOp(
	op midend_dto.StreamOp,
	out []midend_dto.StreamOp,
	activeIndex int,
	activeLow int,
	activeHigh int,
) (nextOut []midend_dto.StreamOp, nextIndex int, nextLow int, nextHigh int) {
	low, high := svgRegRange(op, opt.totalSymbols)
	if activeIndex >= 0 && activeHigh == low {
		out[activeIndex] = makeSVGRegOp(activeLow, high, opt.totalSymbols, out[activeIndex].Node)
		opt.changed = true
		if opt.remarks.Enabled() {
			opt.recordRemark(op.Node, remarkCodeSVGRegMerged, fmt.Sprintf("merged contiguous SVG registration into [%d:%d]", activeLow, high))
		}
		return out, activeIndex, activeLow, high
	}
	return append(out, op), len(out), low, high
}

// recordRemark emits one opt-in PassOptimiseSVGRegistration remark when Remarks is
// enabled.
//
// Takes node (*ast_domain.TemplateNode) which identifies the source template node.
// Takes code (string) which identifies the diagnostic.
// Takes detail (string) which explains the diagnostic.
func (opt *svgRegistrationOptimiser) recordRemark(node *ast_domain.TemplateNode, code, detail string) {
	if !opt.remarks.Enabled() {
		return
	}
	sourcePath := ""
	line := 0
	column := 0
	if node != nil {
		line = int(node.Location.Line)
		column = int(node.Location.Column)
		if node.GoAnnotations != nil && node.GoAnnotations.OriginalSourcePath != nil {
			sourcePath = *node.GoAnnotations.OriginalSourcePath
		}
	}
	opt.remarks.Add(midend_dto.Remark{
		Pass:       midend_dto.PassOptimiseSVGRegistration,
		Code:       code,
		SourcePath: sourcePath,
		Detail:     detail,
		Line:       line,
		Column:     column,
		Kind:       midend_dto.RemarkApplied,
	})
}

// optSVGRegistration runs forward availability deduplication, contiguous range merging
// and non-empty-guarded loop hoisting on program.Ops.
//
// Takes program (*midend_dto.StreamProgram) which contains valid control-flow links.
// Takes remarks (*midend_dto.RemarkSink) which receives opt-in compiler remarks.
//
// Returns bool which reports whether program.Ops was modified.
// Returns error which reports cancellation.
func optSVGRegistration(
	ctx context.Context,
	program *midend_dto.StreamProgram,
	remarks *midend_dto.RemarkSink,
) (bool, error) {
	if program == nil || len(program.StaticSVGSymbols) == 0 || len(program.Ops) == 0 {
		return false, nil
	}
	optimiser := svgRegistrationOptimiser{
		program:      program,
		remarks:      remarks,
		totalSymbols: len(program.StaticSVGSymbols),
		changed:      false,
	}
	optimised, _, err := optimiser.optimiseBlock(ctx, 0, len(program.Ops), newSVGSymbolBitset(optimiser.totalSymbols))
	if err != nil {
		return false, err
	}
	merged, err := optimiser.mergeContiguousSVGRegs(ctx, optimised)
	if err != nil {
		return false, err
	}
	if optimiser.changed {
		program.Ops = merged
	}
	return optimiser.changed, nil
}

// newSVGSymbolBitset allocates a zeroed bitset covering symbolCount entries.
//
// Takes symbolCount (int) which is the number of symbols to track.
//
// Returns svgSymbolBitset which tracks registrations with all bits initially clear.
func newSVGSymbolBitset(symbolCount int) svgSymbolBitset {
	if symbolCount <= 0 {
		return svgSymbolBitset{words: nil}
	}
	wordCount := (symbolCount + svgBitsetWordBits - 1) / svgBitsetWordBits
	return svgSymbolBitset{words: make([]uint64, wordCount)}
}

// svgRegRange normalises an OpRegisterSVGSymbols instruction into [low, high).
//
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
// Takes totalSymbols (int) which is the size of the symbol table.
//
// Returns low (int) which gives the inclusive lower bound.
// Returns high (int) which gives the exclusive upper bound.
func svgRegRange(op midend_dto.StreamOp, totalSymbols int) (low int, high int) {
	if op.MatchIndex == 0 {
		return 0, totalSymbols
	}
	low = int(op.MetaIndex)
	high = min(int(op.MatchIndex), totalSymbols)
	return low, high
}

// trimKnownSVGRange shrinks [low, high) from both ends to drop leading and trailing
// symbol indices already marked in known.
//
// Takes low (int) which is the inclusive lower symbol index.
// Takes high (int) which is the exclusive upper symbol index.
// Takes known (svgSymbolBitset) which records symbols already registered.
//
// Returns trimmedLow (int) which gives the first remaining index.
// Returns trimmedHigh (int) which gives the exclusive upper index.
func trimKnownSVGRange(low, high int, known svgSymbolBitset) (trimmedLow int, trimmedHigh int) {
	for low < high && known.has(low) {
		low++
	}
	for high > low && known.has(high-1) {
		high--
	}
	return low, high
}

// makeSVGRegOp constructs an OpRegisterSVGSymbols for [low, high), using MatchIndex 0
// when the range covers every symbol in StaticSVGSymbols.
//
// Takes low (int) which is the inclusive lower symbol index.
// Takes high (int) which is the exclusive upper symbol index.
// Takes totalSymbols (int) which is the size of the symbol table.
// Takes node (*ast_domain.TemplateNode) which identifies the source template node.
//
// Returns midend_dto.StreamOp which registers the specified symbol range.
func makeSVGRegOp(low, high, totalSymbols int, node *ast_domain.TemplateNode) midend_dto.StreamOp {
	metaIndex := uint32(0)
	matchIndex := uint32(0)
	if low != 0 || high != totalSymbols {
		metaIndex = safeconv.IntToUint32(low)
		matchIndex = safeconv.IntToUint32(high)
	}
	return midend_dto.StreamOp{
		Expr:           nil,
		ExprAnnotation: nil,
		Node:           node,
		Name:           "",
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      metaIndex,
		MatchIndex:     matchIndex,
		Kind:           midend_dto.OpRegisterSVGSymbols,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	}
}

// collectIfBranchSpans partitions ops[start:endIndex] into its top-level OpIfBegin,
// OpElseIf and OpElse branch spans.
//
// Takes ops ([]midend_dto.StreamOp) which contains the instructions to examine.
// Takes start (int) which is the first instruction index.
// Takes endIndex (int) which identifies the closing instruction.
//
// Returns branches ([]svgIfBranchSpan) which lists the branches in execution order.
// Returns hasElse (bool) which reports whether the chain includes an else branch.
func collectIfBranchSpans(
	ops []midend_dto.StreamOp,
	start int,
	endIndex int,
) (branches []svgIfBranchSpan, hasElse bool) {
	depth := 0
	currentHeader := start
	for index := start + 1; index < endIndex; index++ {
		switch ops[index].Kind {
		case midend_dto.OpIfBegin, midend_dto.OpForBegin:
			depth++
		case midend_dto.OpIfEnd, midend_dto.OpForEnd:
			if depth > 0 {
				depth--
			}
		case midend_dto.OpElseIf, midend_dto.OpElse:
			if depth != 0 {
				continue
			}
			branches = append(branches, svgIfBranchSpan{
				headerIndex: currentHeader,
				bodyStart:   currentHeader + 1,
				bodyEnd:     index,
			})
			currentHeader = index
			hasElse = hasElse || ops[index].Kind == midend_dto.OpElse
		default:
		}
	}
	branches = append(branches, svgIfBranchSpan{
		headerIndex: currentHeader,
		bodyStart:   currentHeader + 1,
		bodyEnd:     endIndex,
	})
	return branches, hasElse
}

// mergeContiguousRanges merges adjacent half-open ranges [a, b) and [b, c) in encounter
// order without reordering non-contiguous ranges.
//
// Takes ranges ([]svgSymbolRange) which holds the registration ranges in emission order.
//
// Returns []svgSymbolRange which contains the merged ranges in input order.
func mergeContiguousRanges(ranges []svgSymbolRange) []svgSymbolRange {
	if len(ranges) <= 1 {
		return ranges
	}
	merged := make([]svgSymbolRange, 0, len(ranges))
	for _, current := range ranges {
		if len(merged) > 0 && merged[len(merged)-1].high == current.low {
			merged[len(merged)-1].high = current.high
			continue
		}
		merged = append(merged, current)
	}
	return merged
}

// breaksSVGRegMergeWindow identifies instructions that end a run of mergeable
// registrations.
//
// Takes kind (midend_dto.StreamOpKind) which identifies the instruction.
//
// Returns bool which reports whether kind ends a straight-line merge window for
// contiguous OpRegisterSVGSymbols instructions.
func breaksSVGRegMergeWindow(kind midend_dto.StreamOpKind) bool {
	if isControlFlowOp(kind) {
		return true
	}
	switch kind {
	case midend_dto.OpDynamicSVGCall,
		midend_dto.OpTreeHole,
		midend_dto.OpContentSlot,
		midend_dto.OpPartialCall:
		return true
	default:
		return false
	}
}
