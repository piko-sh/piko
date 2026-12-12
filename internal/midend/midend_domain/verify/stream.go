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

package verify

import (
	"errors"
	"fmt"

	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// DefaultMaxStreamOps is the default upper bound on instructions allowed in one
	// StreamProgram.
	DefaultMaxStreamOps = 1_000_000

	// initialControlStackDepth is the initial capacity of the control-flow verification
	// stack.
	initialControlStackDepth = 8

	// unknownEnumString is the sentinel returned by String() on out-of-range enums.
	unknownEnumString = "unknown"
)

var (
	// ErrInvalidStreamOpKind reports an out-of-range StreamOpKind value.
	ErrInvalidStreamOpKind = errors.New("stream op has an unknown kind")

	// ErrInvalidStaticTextSpan reports an op whose TextOffset/TextLength falls outside
	// StreamProgram.StaticText.
	ErrInvalidStaticTextSpan = errors.New("stream op static text span is out of bounds")

	// ErrInvalidElsePlacement reports OpElseIf or OpElse placed outside an open OpIf block
	// or after an OpElse branch.
	ErrInvalidElsePlacement = errors.New("stream program has invalid else placement")

	// ErrInvalidMetaIndex reports an out-of-bounds side-table MetaIndex or MatchIndex on a
	// StreamOp.
	ErrInvalidMetaIndex = errors.New("stream op metadata or match index is out of bounds")

	// ErrInvalidHoleCount reports a negative HoleCount or fewer reported holes than
	// OpTreeHole instructions in the program.
	ErrInvalidHoleCount = errors.New("stream program hole count is inconsistent")

	// ErrInvalidExprFormat reports an OpWriteExpr carrying an out-of-range StreamExprFormat
	// value.
	ErrInvalidExprFormat = errors.New("stream op has an unknown expression format")

	// ErrInvalidLetKind reports an OpLet carrying an out-of-range StreamLetKind value.
	ErrInvalidLetKind = errors.New("stream op has an unknown let kind")

	// ErrInvalidLocaleHref reports an OpLocaleHref that violates the static (Expr == nil &&
	// TextLength > 0) or dynamic (Expr != nil && TextLength == 0) contract.
	ErrInvalidLocaleHref = errors.New("stream locale-href op violates static or dynamic contract")
)

// controlFrame tracks one open OpIfBegin or OpForBegin block on the verifier's stack.
type controlFrame struct {
	// branches holds instruction indices of OpElseIf and OpElse ops inside an OpIfBegin
	// frame.
	branches []int

	// openIndex is the instruction index of OpIfBegin or OpForBegin.
	openIndex int

	// kind is midend_dto.OpIfBegin or midend_dto.OpForBegin.
	kind midend_dto.StreamOpKind

	// seenElse is true once an OpElse has been seen inside an OpIfBegin frame.
	seenElse bool
}

// VerifyStream checks all structural invariants on program using DefaultMaxStreamOps.
//
// Takes program (*midend_dto.StreamProgram) which is the stream IR to verify.
//
// Returns error which describes the first violated invariant, or nil when valid.
func VerifyStream(program *midend_dto.StreamProgram) error {
	return verifyStreamWithLimit(program, DefaultMaxStreamOps)
}

// verifyStreamWithLimit checks all structural invariants on program with an explicit
// instruction count limit.
//
// Takes program (*midend_dto.StreamProgram) which is the stream IR to verify.
// Takes maxOps (int) which caps len(program.Ops). Non-positive values default to
// DefaultMaxStreamOps.
//
// Returns error which describes the first violated invariant, or nil when valid.
func verifyStreamWithLimit(program *midend_dto.StreamProgram, maxOps int) error {
	if program == nil {
		return midend_dto.ErrNilStreamProgram
	}
	if maxOps <= 0 {
		maxOps = DefaultMaxStreamOps
	}
	if len(program.Ops) > maxOps {
		return fmt.Errorf("program has %d ops (limit %d): %w", len(program.Ops), maxOps, midend_dto.ErrStreamOpLimitExceeded)
	}
	if program.HoleCount < 0 {
		return fmt.Errorf("negative HoleCount %d: %w", program.HoleCount, ErrInvalidHoleCount)
	}

	stack := make([]controlFrame, 0, initialControlStackDepth)
	treeHoleCount := 0

	for index := range program.Ops {
		op := &program.Ops[index]
		if err := verifyStreamOpBasics(program, index, op); err != nil {
			return err
		}
		if op.Kind == midend_dto.OpTreeHole || op.Kind == midend_dto.OpContentSlot {
			treeHoleCount++
		}
		var err error
		stack, err = advanceControlStack(program, stack, index, op)
		if err != nil {
			return err
		}
	}
	if len(stack) > 0 {
		top := stack[len(stack)-1]
		return fmt.Errorf("unclosed %s opened at op %d: %w", top.kind, top.openIndex, midend_dto.ErrUnbalancedControlFlow)
	}
	if program.HoleCount < treeHoleCount {
		return fmt.Errorf("HoleCount %d is less than %d hole ops: %w", program.HoleCount, treeHoleCount, ErrInvalidHoleCount)
	}
	return verifyDynamicSVGRefs(program)
}

// verifyDynamicSVGRefs checks that every DynamicSVGRef dynamic attribute value op carries
// a valid kind, format, and in-bounds ValueText span.
//
// Takes program (*midend_dto.StreamProgram) which contains the operations and their
// backing tables.
//
// Returns error which reports the first invalid dynamic SVG attribute operation.
func verifyDynamicSVGRefs(program *midend_dto.StreamProgram) error {
	for refIndex := range program.DynamicSVGRefs {
		ref := &program.DynamicSVGRefs[refIndex]
		for attrIndex := range ref.DynamicAttrs {
			attr := &ref.DynamicAttrs[attrIndex]
			for opIndex := range attr.ValueOps {
				valOp := &attr.ValueOps[opIndex]
				if err := verifyDynamicAttrValueOp(attr.ValueText, opIndex, valOp); err != nil {
					return fmt.Errorf("DynamicSVGRefs[%d].DynamicAttrs[%d].ValueOps[%d]: %w", refIndex, attrIndex, opIndex, err)
				}
			}
		}
	}
	return nil
}

// verifyDynamicAttrValueOp validates one pre-lowered dynamic SVG attribute value op
// against its backing ValueText buffer.
//
// Takes valueText (string) which contains the bytes addressed by literal spans.
// Takes index (int) which identifies the operation in diagnostics.
// Takes op (*midend_dto.StreamOp) which is the operation to check.
//
// Returns error which reports an invalid kind, expression format or text span.
func verifyDynamicAttrValueOp(valueText string, index int, op *midend_dto.StreamOp) error {
	if op.Kind.String() == unknownEnumString {
		return fmt.Errorf("op %d has unknown kind %d: %w", index, op.Kind, ErrInvalidStreamOpKind)
	}
	if op.Kind == midend_dto.OpLiteral || op.TextLength > 0 {
		start := uint64(op.TextOffset)
		end := start + uint64(op.TextLength)
		if end > uint64(len(valueText)) {
			return fmt.Errorf(
				"op %d span [%d:%d] exceeds ValueText length %d: %w",
				index,
				start,
				end,
				len(valueText),
				ErrInvalidStaticTextSpan,
			)
		}
	}
	return verifyStreamOpFormatAndLet(index, op)
}

// verifyStreamOpBasics validates op's kind, StaticText span and side-table MetaIndex.
//
// Takes program (*midend_dto.StreamProgram) which owns the tables.
// Takes index (int) which is op's instruction index.
// Takes op (*midend_dto.StreamOp) which is the instruction to validate.
//
// Returns error which is non-nil when any basic invariant fails.
func verifyStreamOpBasics(program *midend_dto.StreamProgram, index int, op *midend_dto.StreamOp) error {
	if op.Kind.String() == unknownEnumString {
		return fmt.Errorf("op %d has unknown kind %d: %w", index, op.Kind, ErrInvalidStreamOpKind)
	}
	if op.Kind == midend_dto.OpLiteral || op.TextLength > 0 {
		start := uint64(op.TextOffset)
		end := start + uint64(op.TextLength)
		if end > uint64(len(program.StaticText)) {
			return fmt.Errorf(
				"op %d span [%d:%d] exceeds StaticText length %d: %w",
				index,
				start,
				end,
				len(program.StaticText),
				ErrInvalidStaticTextSpan,
			)
		}
	}
	if err := verifyStreamOpFormatAndLet(index, op); err != nil {
		return err
	}
	if op.Kind == midend_dto.OpLocaleHref {
		if err := verifyLocaleHrefOp(index, op); err != nil {
			return err
		}
	}
	return verifyStreamOpMetaIndex(program, index, op)
}

// verifyLocaleHrefOp checks the locale href representation. Static hrefs carry Expr ==
// nil with TextLength > 0, and dynamic hrefs carry Expr != nil with TextLength == 0 and a
// valid StreamExprFormat.
//
// Takes index (int) which identifies the operation in diagnostics.
// Takes op (*midend_dto.StreamOp) which is the operation to check.
//
// Returns error which reports an invalid static or dynamic locale href.
func verifyLocaleHrefOp(index int, op *midend_dto.StreamOp) error {
	if op.Expr == nil {
		if op.TextLength == 0 {
			return fmt.Errorf("op %d static locale-href has empty text span: %w", index, ErrInvalidLocaleHref)
		}
		return nil
	}
	if op.TextLength != 0 {
		return fmt.Errorf("op %d dynamic locale-href has non-zero TextLength %d: %w", index, op.TextLength, ErrInvalidLocaleHref)
	}
	if op.Format.String() == unknownEnumString {
		return fmt.Errorf("op %d dynamic locale-href has unknown expression format %d: %w", index, op.Format, ErrInvalidExprFormat)
	}
	return nil
}

// verifyStreamOpFormatAndLet checks that OpWriteExpr formats and OpLet kinds are within
// their defined enum ranges.
//
// Takes index (int) which identifies the operation in diagnostics.
// Takes op (*midend_dto.StreamOp) which is the operation to check.
//
// Returns error which reports an unknown expression format or binding kind.
func verifyStreamOpFormatAndLet(index int, op *midend_dto.StreamOp) error {
	if op.Kind == midend_dto.OpWriteExpr && op.Format.String() == unknownEnumString {
		return fmt.Errorf("op %d has unknown expression format %d: %w", index, op.Format, ErrInvalidExprFormat)
	}
	if op.Kind == midend_dto.OpLet && op.LetKind.String() == unknownEnumString {
		return fmt.Errorf("op %d has unknown let kind %d: %w", index, op.LetKind, ErrInvalidLetKind)
	}
	return nil
}

// verifyStreamOpMetaIndex validates op.MetaIndex against the side table for op.Kind.
//
// Takes program (*midend_dto.StreamProgram) which owns the side tables.
// Takes index (int) which is op's instruction index.
// Takes op (*midend_dto.StreamOp) which is the instruction to check.
//
// Returns error which wraps ErrInvalidMetaIndex when MetaIndex is out of bounds.
func verifyStreamOpMetaIndex(program *midend_dto.StreamProgram, index int, op *midend_dto.StreamOp) error {
	switch op.Kind {
	case midend_dto.OpForBegin:
		if int(op.MetaIndex) >= len(program.ForMetas) {
			return fmt.Errorf("op %d ForMetas index %d out of range (%d): %w", index, op.MetaIndex, len(program.ForMetas), ErrInvalidMetaIndex)
		}
	case midend_dto.OpPartialCall:
		if int(op.MetaIndex) >= len(program.PartialCalls) {
			return fmt.Errorf("op %d PartialCalls index %d out of range (%d): %w", index, op.MetaIndex, len(program.PartialCalls), ErrInvalidMetaIndex)
		}
	case midend_dto.OpClassDynamic, midend_dto.OpStyleDynamic, midend_dto.OpEventAttrDynamic:
		if int(op.MetaIndex) >= len(program.AttrMetas) {
			return fmt.Errorf("op %d AttrMetas index %d out of range (%d): %w", index, op.MetaIndex, len(program.AttrMetas), ErrInvalidMetaIndex)
		}
	case midend_dto.OpDynamicSVGCall:
		if int(op.MetaIndex) >= len(program.DynamicSVGRefs) {
			return fmt.Errorf("op %d DynamicSVGRefs index %d out of range (%d): %w", index, op.MetaIndex, len(program.DynamicSVGRefs), ErrInvalidMetaIndex)
		}
	case midend_dto.OpRegisterSVGSymbols:
		return verifyRegisterSVGSymbolsOp(program, index, op)
	default:
	}
	return nil
}

// verifyRegisterSVGSymbolsOp validates the MetaIndex/MatchIndex range on an
// OpRegisterSVGSymbols instruction.
//
// Takes program (*midend_dto.StreamProgram) which contains the operations and their
// backing tables.
// Takes index (int) which identifies the operation in diagnostics.
// Takes op (*midend_dto.StreamOp) which is the operation to check.
//
// Returns error which reports an invalid range in the static symbol table.
func verifyRegisterSVGSymbolsOp(program *midend_dto.StreamProgram, index int, op *midend_dto.StreamOp) error {
	if op.MatchIndex == 0 && op.MetaIndex > 0 {
		return fmt.Errorf(
			"op %d StaticSVGSymbols full-table registration has non-zero MetaIndex %d: %w",
			index,
			op.MetaIndex,
			ErrInvalidMetaIndex,
		)
	}
	if op.MatchIndex > 0 && (op.MetaIndex >= op.MatchIndex || int(op.MatchIndex) > len(program.StaticSVGSymbols)) {
		return fmt.Errorf(
			"op %d StaticSVGSymbols range [%d:%d] out of range (%d): %w",
			index,
			op.MetaIndex,
			op.MatchIndex,
			len(program.StaticSVGSymbols),
			ErrInvalidMetaIndex,
		)
	}
	return nil
}

// advanceControlStack validates and updates the control-flow nesting stack for one
// instruction.
//
// Takes program (*midend_dto.StreamProgram) which holds all ops.
// Takes stack ([]controlFrame) which is the active control-flow stack.
// Takes index (int) which is op's instruction index.
// Takes op (*midend_dto.StreamOp) which is the current instruction.
//
// Returns []controlFrame which holds the updated stack.
// Returns error which is non-nil when control flow or MatchIndex pairing is invalid.
func advanceControlStack(
	program *midend_dto.StreamProgram,
	stack []controlFrame,
	index int,
	op *midend_dto.StreamOp,
) ([]controlFrame, error) {
	switch op.Kind {
	case midend_dto.OpIfBegin, midend_dto.OpForBegin:
		return append(stack, controlFrame{
			branches:  nil,
			openIndex: index,
			kind:      op.Kind,
			seenElse:  false,
		}), nil
	case midend_dto.OpElseIf:
		if len(stack) == 0 || stack[len(stack)-1].kind != midend_dto.OpIfBegin {
			return nil, fmt.Errorf("op %d else-if without open if block: %w", index, ErrInvalidElsePlacement)
		}
		if stack[len(stack)-1].seenElse {
			return nil, fmt.Errorf("op %d else-if after else: %w", index, ErrInvalidElsePlacement)
		}
		stack[len(stack)-1].branches = append(stack[len(stack)-1].branches, index)
		return stack, nil
	case midend_dto.OpElse:
		if len(stack) == 0 || stack[len(stack)-1].kind != midend_dto.OpIfBegin {
			return nil, fmt.Errorf("op %d else without open if block: %w", index, ErrInvalidElsePlacement)
		}
		if stack[len(stack)-1].seenElse {
			return nil, fmt.Errorf("op %d duplicate else in if block: %w", index, ErrInvalidElsePlacement)
		}
		stack[len(stack)-1].seenElse = true
		stack[len(stack)-1].branches = append(stack[len(stack)-1].branches, index)
		return stack, nil
	case midend_dto.OpIfEnd:
		return popMatchingFrame(program, stack, index, op, midend_dto.OpIfBegin)
	case midend_dto.OpForEnd:
		return popMatchingFrame(program, stack, index, op, midend_dto.OpForBegin)
	default:
		return stack, nil
	}
}

// popMatchingFrame pops the top controlFrame, verifies it matches expectedKind and checks
// reciprocal MatchIndex links when set.
//
// Takes program (*midend_dto.StreamProgram) which holds all ops.
// Takes stack ([]controlFrame) which is the active control-flow stack.
// Takes closeIndex (int) which is the closing instruction index.
// Takes closeOp (*midend_dto.StreamOp) which is the closing instruction.
// Takes expectedKind (midend_dto.StreamOpKind) which is OpIfBegin or OpForBegin.
//
// Returns []controlFrame which excludes the matched frame.
// Returns error which is non-nil when frames do not match or MatchIndex is inconsistent.
func popMatchingFrame(
	program *midend_dto.StreamProgram,
	stack []controlFrame,
	closeIndex int,
	closeOp *midend_dto.StreamOp,
	expectedKind midend_dto.StreamOpKind,
) ([]controlFrame, error) {
	if len(stack) == 0 {
		return nil, fmt.Errorf("op %d %s without matching %s: %w", closeIndex, closeOp.Kind, expectedKind, midend_dto.ErrUnbalancedControlFlow)
	}
	top := stack[len(stack)-1]
	if top.kind != expectedKind {
		return nil, fmt.Errorf(
			"op %d %s closes %s opened at op %d: %w",
			closeIndex,
			closeOp.Kind,
			top.kind,
			top.openIndex,
			midend_dto.ErrUnbalancedControlFlow,
		)
	}
	openOp := &program.Ops[top.openIndex]
	if openOp.MatchIndex != 0 && int(openOp.MatchIndex) != closeIndex {
		return nil, fmt.Errorf(
			"op %d %s MatchIndex %d does not match close op %d: %w",
			top.openIndex,
			openOp.Kind,
			openOp.MatchIndex,
			closeIndex,
			ErrInvalidMetaIndex,
		)
	}
	if closeOp.MatchIndex != 0 && int(closeOp.MatchIndex) != top.openIndex {
		return nil, fmt.Errorf(
			"op %d %s MatchIndex %d does not match open op %d: %w",
			closeIndex,
			closeOp.Kind,
			closeOp.MatchIndex,
			top.openIndex,
			ErrInvalidMetaIndex,
		)
	}
	for _, branchIndex := range top.branches {
		branchOp := &program.Ops[branchIndex]
		if branchOp.MatchIndex != 0 && int(branchOp.MatchIndex) != closeIndex {
			return nil, fmt.Errorf(
				"op %d %s MatchIndex %d does not match close op %d: %w",
				branchIndex,
				branchOp.Kind,
				branchOp.MatchIndex,
				closeIndex,
				ErrInvalidMetaIndex,
			)
		}
	}
	return stack[:len(stack)-1], nil
}
