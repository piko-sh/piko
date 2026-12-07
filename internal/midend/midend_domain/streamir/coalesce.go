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
	"fmt"
	"math"
	"strings"

	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/safeconv"
)

const (
	// defaultLoopIterationEstimate estimates loop repetitions when computing
	// MaxEstimatedBytes for initial buffer sizing.
	defaultLoopIterationEstimate = 4

	// defaultNestedLoopEstimate estimates inner loop repetitions when aggregating nested
	// loop static bytes into an outer loop's StaticBodyBytes.
	defaultNestedLoopEstimate = 2

	// maxNestedLoopContribution caps one direct nested loop's byte contribution to its
	// enclosing loop's StaticBodyBytes.
	maxNestedLoopContribution = 64 << 10

	// maxBufferHintBytes caps MaxEstimatedBytes at 1 MiB so initial slice pre-sizing stays
	// bounded for very large templates.
	maxBufferHintBytes = 1 << 20

	// initialMatchStackCapacity pre-sizes the control-flow matching stack.
	initialMatchStackCapacity = 8
)

// openBlockFrame tracks an open OpIfBegin or OpForBegin while rebuilding reciprocal
// MatchIndex links after coalescing.
type openBlockFrame struct {
	// branches lists OpElseIf and OpElse indices belonging to an OpIfBegin.
	branches []int

	// openIndex is the coalesced instruction index of the opening op.
	openIndex int

	// kind is midend_dto.OpIfBegin or midend_dto.OpForBegin.
	kind midend_dto.StreamOpKind
}

// literalCoalescer merges adjacent OpLiteral spans into one final StaticText buffer while
// rewriting text-bearing non-literal ops.
type literalCoalescer struct {
	// ops collects coalesced instructions.
	ops []midend_dto.StreamOp

	// finalText builds the compacted StaticText string.
	finalText strings.Builder

	// pending holds adjacent literal bytes until the next flush.
	pending strings.Builder
}

// flush emits one OpLiteral when pending holds buffered bytes.
//
// Returns error when finalText exceeds uint32 addressing.
func (coalescer *literalCoalescer) flush() error {
	if coalescer.pending.Len() == 0 {
		return nil
	}
	span := coalescer.pending.String()
	coalescer.pending.Reset()

	offset, length, err := appendCoalescedSpan(&coalescer.finalText, span)
	if err != nil {
		return err
	}
	coalescer.ops = append(coalescer.ops, midend_dto.StreamOp{
		Expr:           nil,
		ExprAnnotation: nil,
		Node:           nil,
		Name:           "",
		TextOffset:     offset,
		TextLength:     length,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           midend_dto.OpLiteral,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	})
	return nil
}

// appendNonLiteral flushes buffered literals and appends op after copying any StaticText
// span op references.
//
// Takes op (midend_dto.StreamOp) which is a non-literal instruction.
// Takes rawText (string) which backs op's pre-coalesce span.
//
// Returns error when finalText exceeds uint32 addressing.
func (coalescer *literalCoalescer) appendNonLiteral(op midend_dto.StreamOp, rawText string) error {
	if err := coalescer.flush(); err != nil {
		return err
	}
	if op.TextLength > 0 {
		span := sliceRawText(rawText, op.TextOffset, op.TextLength)
		offset, length, err := appendCoalescedSpan(&coalescer.finalText, span)
		if err != nil {
			return err
		}
		op.TextOffset = offset
		op.TextLength = length
	} else {
		op.TextOffset = 0
	}
	if isControlFlowOp(op.Kind) {
		op.MatchIndex = 0
	}
	coalescer.ops = append(coalescer.ops, op)
	return nil
}

// isControlFlowOp reports whether kind participates in reciprocal MatchIndex control-flow
// linking rebuilt by linkControlFlowMatches.
//
// Takes kind (midend_dto.StreamOpKind) which is the instruction kind to check.
//
// Returns bool which is true for conditional and loop boundary ops.
func isControlFlowOp(kind midend_dto.StreamOpKind) bool {
	switch kind {
	case midend_dto.OpIfBegin,
		midend_dto.OpElseIf,
		midend_dto.OpElse,
		midend_dto.OpIfEnd,
		midend_dto.OpForBegin,
		midend_dto.OpForEnd:
		return true
	default:
		return false
	}
}

// coalesceProgram merges adjacent OpLiteral instructions into contiguous spans of
// program.StaticText, updates all reciprocal MatchIndex links, computes
// StreamForMeta.StaticBodyBytes and populates StreamProgram.BufferHint.
//
// Takes program (*midend_dto.StreamProgram) which holds uncoalesced ops.
// Takes rawText (string) which backs the TextOffset/TextLength spans of program.Ops prior
// to coalescing.
//
// Returns error when StaticText overflows uint32 addressing.
func coalesceProgram(program *midend_dto.StreamProgram, rawText string) error {
	coalescer := literalCoalescer{
		ops:       make([]midend_dto.StreamOp, 0, len(program.Ops)),
		finalText: strings.Builder{},
		pending:   strings.Builder{},
	}
	coalescer.finalText.Grow(len(rawText))

	for index := range program.Ops {
		op := program.Ops[index]
		if op.Kind == midend_dto.OpLiteral {
			if op.TextLength > 0 {
				coalescer.pending.WriteString(sliceRawText(rawText, op.TextOffset, op.TextLength))
			}
			continue
		}
		if err := coalescer.appendNonLiteral(op, rawText); err != nil {
			return err
		}
	}
	if err := coalescer.flush(); err != nil {
		return err
	}

	program.StaticText = coalescer.finalText.String()
	program.Ops = coalescer.ops

	linkControlFlowMatches(program)
	computeLoopStaticBodyBytes(program)
	program.BufferHint = computeBufferHint(program)
	return nil
}

// appendCoalescedSpan writes span to builder and returns its uint32 offset and length.
//
// Takes builder (*strings.Builder) which accumulates StaticText.
// Takes span (string) which is the byte slice to append.
//
// Returns offset (uint32) which locates the span in bytes.
// Returns length (uint32) which counts the appended bytes.
// Returns err (error) which wraps ErrStaticTextLimitExceeded if the pool exceeds uint32.
func appendCoalescedSpan(builder *strings.Builder, span string) (offset uint32, length uint32, err error) {
	start := builder.Len()
	end := start + len(span)
	if end > math.MaxUint32 {
		return 0, 0, fmt.Errorf("coalesced static text length %d exceeds uint32: %w", end, ErrStaticTextLimitExceeded)
	}
	builder.WriteString(span)
	return safeconv.IntToUint32(start), safeconv.IntToUint32(len(span)), nil
}

// sliceRawText returns rawText[offset : offset+length], or empty when out of bounds.
//
// Takes rawText (string) which is the backing buffer.
// Takes offset (uint32) which is the start byte offset.
// Takes length (uint32) which is the span byte length.
//
// Returns string which holds the requested slice.
func sliceRawText(rawText string, offset, length uint32) string {
	start := uint64(offset)
	end := start + uint64(length)
	if length == 0 || end > uint64(len(rawText)) {
		return ""
	}
	return rawText[start:end]
}

// linkControlFlowMatches sets reciprocal MatchIndex fields on OpIfBegin, OpElseIf,
// OpElse, OpIfEnd, OpForBegin and OpForEnd instructions.
//
// Takes program (*midend_dto.StreamProgram) which receives matching instruction indices
// in place.
func linkControlFlowMatches(program *midend_dto.StreamProgram) {
	stack := make([]openBlockFrame, 0, initialMatchStackCapacity)
	for index := range program.Ops {
		switch program.Ops[index].Kind {
		case midend_dto.OpIfBegin, midend_dto.OpForBegin:
			stack = append(stack, openBlockFrame{branches: nil, openIndex: index, kind: program.Ops[index].Kind})
		case midend_dto.OpElseIf, midend_dto.OpElse:
			recordIfBranch(stack, index)
		case midend_dto.OpIfEnd:
			stack = closeMatchedFrame(program.Ops, stack, index, midend_dto.OpIfBegin)
		case midend_dto.OpForEnd:
			stack = closeMatchedFrame(program.Ops, stack, index, midend_dto.OpForBegin)
		default:
		}
	}
}

// recordIfBranch records an OpElseIf or OpElse index on the active OpIfBegin stack frame.
//
// Takes stack ([]openBlockFrame) which holds currently open blocks.
// Takes index (int) which is the branch op index.
func recordIfBranch(stack []openBlockFrame, index int) {
	if len(stack) == 0 || stack[len(stack)-1].kind != midend_dto.OpIfBegin {
		return
	}
	stack[len(stack)-1].branches = append(stack[len(stack)-1].branches, index)
}

// closeMatchedFrame pops the top frame when it matches expectedKind and sets reciprocal
// MatchIndex links between open, branches and closeIndex.
//
// Takes ops ([]midend_dto.StreamOp) which is the program instruction slice.
// Takes stack ([]openBlockFrame) which holds currently open blocks.
// Takes closeIndex (int) which is the closing op index.
// Takes expectedKind (midend_dto.StreamOpKind) which is OpIfBegin or OpForBegin.
//
// Returns []openBlockFrame which excludes the matched frame.
func closeMatchedFrame(
	ops []midend_dto.StreamOp,
	stack []openBlockFrame,
	closeIndex int,
	expectedKind midend_dto.StreamOpKind,
) []openBlockFrame {
	if len(stack) == 0 || stack[len(stack)-1].kind != expectedKind {
		return stack
	}
	frame := stack[len(stack)-1]
	endIdx := safeconv.IntToUint32(closeIndex)
	ops[frame.openIndex].MatchIndex = endIdx
	ops[closeIndex].MatchIndex = safeconv.IntToUint32(frame.openIndex)
	for _, branchIndex := range frame.branches {
		ops[branchIndex].MatchIndex = endIdx
	}
	return stack[:len(stack)-1]
}

// computeLoopStaticBodyBytes computes StreamForMeta.StaticBodyBytes for every OpForBegin
// instruction in program, walking backwards so inner loops are computed before their
// enclosing outer loops.
//
// Takes program (*midend_dto.StreamProgram) which receives the per-loop byte counts.
func computeLoopStaticBodyBytes(program *midend_dto.StreamProgram) {
	for index := len(program.Ops) - 1; index >= 0; index-- {
		op := &program.Ops[index]
		if op.Kind != midend_dto.OpForBegin || int(op.MetaIndex) >= len(program.ForMetas) {
			continue
		}
		endIndex := int(op.MatchIndex)
		if endIndex <= index || endIndex >= len(program.Ops) {
			continue
		}
		program.ForMetas[op.MetaIndex].StaticBodyBytes = sumLoopStaticBodyBytes(
			program.Ops[index+1:endIndex],
			program.ForMetas,
		)
	}
}

// sumLoopStaticBodyBytes sums unconditional OpLiteral bytes at nesting depth zero inside
// slice ops plus bounded contributions from direct nested OpForBegin loops, skipping
// conditional blocks.
//
// Takes ops ([]midend_dto.StreamOp) which is the slice of body instructions.
// Takes forMetas ([]midend_dto.StreamForMeta) which holds inner loop byte counts.
//
// Returns int which holds bounded per-iteration static byte count.
func sumLoopStaticBodyBytes(ops []midend_dto.StreamOp, forMetas []midend_dto.StreamForMeta) int {
	nestedDepth := 0
	total := 0
	for index := range ops {
		switch ops[index].Kind {
		case midend_dto.OpIfBegin:
			nestedDepth++
		case midend_dto.OpForBegin:
			if nestedDepth == 0 && int(ops[index].MetaIndex) < len(forMetas) {
				innerBytes := forMetas[ops[index].MetaIndex].StaticBodyBytes
				contribution := nestedLoopContribution(innerBytes)
				total = saturatingAddCapped(total, contribution, maxBufferHintBytes)
			}
			nestedDepth++
		case midend_dto.OpIfEnd, midend_dto.OpForEnd:
			if nestedDepth > 0 {
				nestedDepth--
			}
		case midend_dto.OpLiteral:
			if nestedDepth == 0 {
				total = saturatingAddCapped(total, int(ops[index].TextLength), maxBufferHintBytes)
			}
		default:
		}
	}
	return total
}

// nestedLoopContribution returns the bounded byte estimate contributed by one direct
// inner loop to its enclosing loop's StaticBodyBytes.
//
// Takes innerStaticBytes (int) which is the inner loop's StaticBodyBytes.
//
// Returns int which is clamped to [0, maxNestedLoopContribution].
func nestedLoopContribution(innerStaticBytes int) int {
	return saturatingMulCapped(innerStaticBytes, defaultNestedLoopEstimate, maxNestedLoopContribution)
}

// saturatingAddCapped returns first + second clamped to [0, limit] without int overflow.
//
// Takes first (int) which is the first non-negative addend.
// Takes second (int) which is the second non-negative addend.
// Takes limit (int) which sets the inclusive upper bound.
//
// Returns int which is clamped to [0, limit].
func saturatingAddCapped(first, second, limit int) int {
	if limit <= 0 {
		return 0
	}
	if first < 0 {
		first = 0
	}
	if second < 0 {
		second = 0
	}
	if first >= limit || second >= limit-first {
		return limit
	}
	return first + second
}

// saturatingMulCapped returns value * factor clamped to [0, limit] without int overflow.
//
// Takes value (int) which is the non-negative multiplicand.
// Takes factor (int) which is the non-negative multiplier.
// Takes limit (int) which sets the inclusive upper bound.
//
// Returns int which is clamped to [0, limit].
func saturatingMulCapped(value, factor, limit int) int {
	if value <= 0 || factor <= 0 || limit <= 0 {
		return 0
	}
	if value > limit/factor {
		return limit
	}
	return value * factor
}

// computeBufferHint computes StaticRootBytes and a bounded MaxEstimatedBytes reservation
// cap from coalesced ops.
//
// Takes program (*midend_dto.StreamProgram) which holds coalesced ops and populated
// ForMetas.
//
// Returns midend_dto.StreamBufferHint which describes initial buffer sizing.
func computeBufferHint(program *midend_dto.StreamProgram) midend_dto.StreamBufferHint {
	rootStaticBytes := 0
	estimatedLoopBytes := 0
	depth := 0

	for index := range program.Ops {
		op := &program.Ops[index]
		switch op.Kind {
		case midend_dto.OpIfBegin:
			depth++
		case midend_dto.OpForBegin:
			if depth == 0 && int(op.MetaIndex) < len(program.ForMetas) {
				loopEstimate := saturatingMulCapped(
					program.ForMetas[op.MetaIndex].StaticBodyBytes,
					defaultLoopIterationEstimate,
					maxBufferHintBytes,
				)
				estimatedLoopBytes = saturatingAddCapped(estimatedLoopBytes, loopEstimate, maxBufferHintBytes)
			}
			depth++
		case midend_dto.OpIfEnd, midend_dto.OpForEnd:
			if depth > 0 {
				depth--
			}
		case midend_dto.OpLiteral:
			if depth == 0 {
				rootStaticBytes += int(op.TextLength)
			}
		default:
		}
	}

	return midend_dto.StreamBufferHint{
		StaticRootBytes:   rootStaticBytes,
		MaxEstimatedBytes: saturatingAddCapped(rootStaticBytes, estimatedLoopBytes, maxBufferHintBytes),
	}
}
