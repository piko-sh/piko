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
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// dceStageName identifies this pass in cancellation errors.
	dceStageName = "stream dead-code elimination"

	// remarkCodeDCEBranchFolded marks a folded compile-time constant branch.
	remarkCodeDCEBranchFolded = "dce-branch-folded"

	// remarkCodeDCEDeadLet marks an eliminated unread OpLet binding.
	remarkCodeDCEDeadLet = "dce-dead-let"

	// remarkCodeDCEDeadPartial marks an eliminated unread pure OpPartialCall.
	remarkCodeDCEDeadPartial = "dce-dead-partial"

	// partialVarSlotCount is the maximum number of Go local variables defined by one in-body
	// OpPartialCall (data, props, meta, err).
	partialVarSlotCount = 4
)

// constExprKind classifies the compile-time constant value produced by evalConstExpr.
type constExprKind uint8

const (
	// constKindNil represents a nil literal constant.
	constKindNil constExprKind = iota

	// constKindBool represents a boolean constant.
	constKindBool

	// constKindString represents a string constant.
	constKindString

	// constKindInt represents a signed 64-bit integer constant.
	constKindInt

	// constKindFloat represents a 64-bit floating-point constant.
	constKindFloat
)

// constExprValue holds one compile-time constant expression value.
type constExprValue struct {
	// strVal holds the string value when kind is constKindString.
	strVal string

	// intVal holds the signed integer value when kind is constKindInt.
	intVal int64

	// floatVal holds the floating-point value when kind is constKindFloat.
	floatVal float64

	// kind identifies which payload field is active.
	kind constExprKind

	// boolVal holds the boolean value when kind is constKindBool.
	boolVal bool
}

// dceCandidate tracks one potentially eliminable OpLet or pure OpPartialCall.
type dceCandidate struct {
	// defs lists every variable name defined by this instruction.
	defs []string

	// opIndex is the index into program.Ops.
	opIndex int

	// alive becomes true when any name in defs is transitively read.
	alive bool
}

// dceOptimiser folds compile-time constant branches and removes unread pure bindings and
// pure partial calls on a StreamProgram.
type dceOptimiser struct {
	// program is the StreamProgram being optimised in place.
	program *midend_dto.StreamProgram

	// remarks receives opt-in compiler remarks when enabled.
	remarks *midend_dto.RemarkSink

	// foldedBranches counts constant branches simplified during this run.
	foldedBranches int

	// droppedLets counts unread OpLet instructions removed during this run.
	droppedLets int

	// droppedPartials counts unread pure OpPartialCall instructions removed.
	droppedPartials int
}

// truthy evaluates Piko truthiness for a compile-time constant, matching
// pikoruntime.EvaluateTruthiness and EvaluateStringTruthiness.
//
// Returns bool which reports whether the constant is truthy.
func (value constExprValue) truthy() bool {
	switch value.kind {
	case constKindBool:
		return value.boolVal
	case constKindString:
		return value.strVal != "" && value.strVal != "0" && !strings.EqualFold(value.strVal, "false")
	case constKindInt:
		return value.intVal != 0
	case constKindFloat:
		return value.floatVal != 0.0
	default:
		return false
	}
}

// foldBlock folds constant conditional chains within program.Ops[start:end].
//
// Takes start (int) which is the first instruction index.
// Takes end (int) which is the exclusive upper instruction index.
//
// Returns []midend_dto.StreamOp which contains the rewritten instructions.
// Returns bool which reports whether any branch in the block folded.
// Returns error which reports cancellation.
func (opt *dceOptimiser) foldBlock(ctx context.Context, start, end int) ([]midend_dto.StreamOp, bool, error) {
	return rewriteMatchedBlocks(ctx, opt.program.Ops, start, end, midend_dto.OpIfBegin, dceStageName, opt.foldIfChain)
}

// foldIfChain simplifies one OpIfBegin..OpIfEnd conditional chain.
//
// Takes start (int) which is the first instruction index.
// Takes endIndex (int) which identifies the closing instruction.
//
// Returns []midend_dto.StreamOp which contains the rewritten instructions.
// Returns bool which reports whether the chain or any nested branch changed.
// Returns error which reports cancellation.
func (opt *dceOptimiser) foldIfChain(ctx context.Context, start, endIndex int) ([]midend_dto.StreamOp, bool, error) {
	branches, _ := collectIfBranchSpans(opt.program.Ops, start, endIndex)
	out := make([]midend_dto.StreamOp, 0, endIndex-start+1)
	emittedDynamic := false
	chainChanged := false

	for _, branch := range branches {
		headerOp := opt.program.Ops[branch.headerIndex]
		bodyOps, bodyChanged, err := opt.foldBlock(ctx, branch.bodyStart, branch.bodyEnd)
		if err != nil {
			return nil, false, err
		}
		chainChanged = chainChanged || bodyChanged

		if headerOp.Kind == midend_dto.OpElse {
			res, elseFolded := opt.closeFoldedElse(out, headerOp, bodyOps, opt.program.Ops[endIndex], emittedDynamic)
			return res, chainChanged || elseFolded, nil
		}

		truthy, isConst := evalIfBranchCondition(headerOp)
		if isConst {
			opt.foldedBranches++
			chainChanged = true
			if !truthy {
				continue
			}
			return closeFoldedConstTrue(out, headerOp, bodyOps, opt.program.Ops[endIndex], emittedDynamic), true, nil
		}

		if !emittedDynamic {
			headerOp.Kind = midend_dto.OpIfBegin
			emittedDynamic = true
		}
		out = append(out, headerOp)
		out = append(out, bodyOps...)
	}

	if emittedDynamic {
		return append(out, opt.program.Ops[endIndex]), chainChanged, nil
	}
	return nil, chainChanged, nil
}

// closeFoldedElse finalises an OpElse branch during constant-branch folding.
//
// Takes out ([]midend_dto.StreamOp) which contains the preceding branch instructions.
// Takes headerOp (midend_dto.StreamOp) which opens the branch.
// Takes bodyOps ([]midend_dto.StreamOp) which contains the folded branch body.
// Takes endOp (midend_dto.StreamOp) which closes the block.
// Takes emittedDynamic (bool) which reports whether a dynamic branch precedes this one.
//
// Returns []midend_dto.StreamOp which contains the rewritten instructions.
// Returns bool which reports whether the else wrapper was folded away.
func (opt *dceOptimiser) closeFoldedElse(
	out []midend_dto.StreamOp,
	headerOp midend_dto.StreamOp,
	bodyOps []midend_dto.StreamOp,
	endOp midend_dto.StreamOp,
	emittedDynamic bool,
) ([]midend_dto.StreamOp, bool) {
	if !emittedDynamic {
		opt.foldedBranches++
		return bodyOps, true
	}
	out = append(out, headerOp)
	out = append(out, bodyOps...)
	return append(out, endOp), false
}

// eliminateDeadDefs removes unread OpLet bindings and unread pure OpPartialCall
// instructions using worklist backward liveness.
//
// Returns error which reports cancellation.
func (opt *dceOptimiser) eliminateDeadDefs(ctx context.Context) error {
	ops := opt.program.Ops
	if len(ops) == 0 {
		return nil
	}

	candidates, candidateByOp, err := opt.collectDeadCandidates(ctx, ops)
	if err != nil || len(candidates) == 0 {
		return err
	}

	liveVars, truncated, err := opt.collectBaseLiveVars(ctx, ops, candidateByOp)
	if err != nil || truncated {
		return err
	}

	aliveCount, truncated, err := opt.propagateCandidateLiveness(ctx, candidates, liveVars)
	if err != nil || truncated || aliveCount == len(candidates) {
		return err
	}

	deadCount := len(candidates) - aliveCount
	filtered := make([]midend_dto.StreamOp, 0, len(ops)-deadCount)
	for index := range ops {
		candIdx, isCandidate := candidateByOp[index]
		if isCandidate && !candidates[candIdx].alive {
			if ops[index].Kind == midend_dto.OpLet {
				opt.droppedLets++
			} else {
				opt.droppedPartials++
			}
			continue
		}
		filtered = append(filtered, ops[index])
	}
	opt.program.Ops = filtered
	return nil
}

// collectBaseLiveVars gathers free identifiers referenced by every non-candidate
// instruction in ops.
//
// Takes ops ([]midend_dto.StreamOp) which contains the program instructions.
// Takes candidateByOp (map[int]int) which marks removable candidate indices.
//
// Returns map[string]struct{} which holds root live variable names.
// Returns bool which is true when identifier collection hit depth truncation.
// Returns error which reports cancellation.
func (opt *dceOptimiser) collectBaseLiveVars(
	ctx context.Context,
	ops []midend_dto.StreamOp,
	candidateByOp map[int]int,
) (map[string]struct{}, bool, error) {
	liveVars := make(map[string]struct{})
	for index := range ops {
		if index&ctxCheckIntervalMask == 0 {
			if err := checkStreamContext(ctx, dceStageName); err != nil {
				return nil, false, err
			}
		}
		if _, isCandidate := candidateByOp[index]; isCandidate {
			continue
		}
		if collectOpFreeIdentifiers(opt.program, ops[index], liveVars) {
			return nil, true, nil
		}
	}
	return liveVars, false, nil
}

// collectDeadCandidates scans ops for potentially removable OpLet and pure OpPartialCall
// definitions.
//
// Takes ops ([]midend_dto.StreamOp) which contains the instructions to examine.
//
// Returns []dceCandidate which lists potentially removable definitions.
// Returns map[int]int which maps instruction indices to candidate indices.
// Returns error which reports cancellation.
func (opt *dceOptimiser) collectDeadCandidates(
	ctx context.Context,
	ops []midend_dto.StreamOp,
) ([]dceCandidate, map[int]int, error) {
	var candidates []dceCandidate
	var candidateByOp map[int]int

	for index := range ops {
		if index&ctxCheckIntervalMask == 0 {
			if err := checkStreamContext(ctx, dceStageName); err != nil {
				return nil, nil, err
			}
		}
		op := ops[index]
		defs, ok := opt.droppableDefsForOp(op)
		if !ok {
			continue
		}
		if candidateByOp == nil {
			candidateByOp = make(map[int]int)
		}
		candidateByOp[index] = len(candidates)
		candidates = append(candidates, dceCandidate{
			defs:    defs,
			opIndex: index,
			alive:   false,
		})
	}
	return candidates, candidateByOp, nil
}

// droppableDefsForOp returns the defined variable names when op is a candidate for
// dead-code elimination.
//
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
//
// Returns []string which lists the variables defined by the instruction.
// Returns bool which reports whether the instruction can be removed if unused.
func (opt *dceOptimiser) droppableDefsForOp(op midend_dto.StreamOp) ([]string, bool) {
	if op.Kind == midend_dto.OpLet {
		if op.Name == "" || op.Name == blankIdentName || !isStrictlyPureAndNonPanicking(op.Expr) {
			return nil, false
		}
		return []string{op.Name}, true
	}
	if op.Kind != midend_dto.OpPartialCall || int(op.MetaIndex) >= len(opt.program.PartialCalls) {
		return nil, false
	}
	meta := opt.program.PartialCalls[op.MetaIndex]
	if !isPartialPureMetadata(meta) || !allPassedPropsPure(meta) {
		return nil, false
	}
	dataVar, propsVar, metaVar, errVar := partialVarNames(meta)
	defs := make([]string, 0, partialVarSlotCount)
	for _, name := range [...]string{dataVar, propsVar, metaVar, errVar} {
		if name != "" {
			defs = append(defs, name)
		}
	}
	if len(defs) == 0 {
		return nil, false
	}
	return defs, true
}

// propagateCandidateLiveness marks candidates live whenever any variable they define is
// transitively read, using a reverse index and worklist queue.
//
// Takes candidates ([]dceCandidate) which contains definitions eligible for removal.
// Takes liveVars (map[string]struct{}) which records variables needed by surviving
// instructions.
//
// Returns int which counts candidates marked alive.
// Returns bool which is true when identifier collection hit depth truncation.
// Returns error which reports cancellation.
func (opt *dceOptimiser) propagateCandidateLiveness(
	ctx context.Context,
	candidates []dceCandidate,
	liveVars map[string]struct{},
) (int, bool, error) {
	defToCandidates := buildDefToCandidatesIndex(candidates)
	queue := seedLiveCandidateQueue(candidates, liveVars)
	newlyRead := make(map[string]struct{})

	for head := 0; head < len(queue); head++ {
		if head&ctxCheckIntervalMask == 0 {
			if err := checkStreamContext(ctx, dceStageName); err != nil {
				return 0, false, err
			}
		}
		candIdx := queue[head]
		clear(newlyRead)
		if collectOpFreeIdentifiers(opt.program, opt.program.Ops[candidates[candIdx].opIndex], newlyRead) {
			return 0, true, nil
		}
		queue = enqueueDependentCandidates(newlyRead, liveVars, defToCandidates, candidates, queue)
	}
	return len(queue), false, nil
}

// emitSummaryRemarks emits opt-in compiler remarks summarising DCE rewrites.
func (opt *dceOptimiser) emitSummaryRemarks() {
	if !opt.remarks.Enabled() {
		return
	}
	if opt.foldedBranches > 0 {
		recordPassRemark(
			opt.remarks,
			midend_dto.PassEliminateDeadStreamCode,
			nil,
			remarkCodeDCEBranchFolded,
			fmt.Sprintf("folded %d constant branch(es)", opt.foldedBranches),
		)
	}
	if opt.droppedLets > 0 {
		recordPassRemark(
			opt.remarks,
			midend_dto.PassEliminateDeadStreamCode,
			nil,
			remarkCodeDCEDeadLet,
			fmt.Sprintf("removed %d dead let binding(s)", opt.droppedLets),
		)
	}
	if opt.droppedPartials > 0 {
		recordPassRemark(
			opt.remarks,
			midend_dto.PassEliminateDeadStreamCode,
			nil,
			remarkCodeDCEDeadPartial,
			fmt.Sprintf("removed %d dead pure partial call(s)", opt.droppedPartials),
		)
	}
}

// optStreamDCE folds compile-time constant conditional branches and removes unread OpLet
// bindings and unread pure OpPartialCall instructions.
//
// Takes program (*midend_dto.StreamProgram) which contains valid control-flow links.
// Takes remarks (*midend_dto.RemarkSink) which receives opt-in compiler remarks.
//
// Returns bool which reports whether program.Ops was modified.
// Returns error which reports cancellation.
func optStreamDCE(
	ctx context.Context,
	program *midend_dto.StreamProgram,
	remarks *midend_dto.RemarkSink,
) (bool, error) {
	if program == nil || len(program.Ops) == 0 {
		return false, nil
	}
	optimiser := dceOptimiser{
		program:         program,
		remarks:         remarks,
		foldedBranches:  0,
		droppedLets:     0,
		droppedPartials: 0,
	}
	folded, foldedChanged, err := optimiser.foldBlock(ctx, 0, len(program.Ops))
	if err != nil {
		return false, err
	}
	if foldedChanged {
		program.Ops = folded
	}
	if err := optimiser.eliminateDeadDefs(ctx); err != nil {
		return foldedChanged, err
	}
	changed := foldedChanged || optimiser.droppedLets > 0 || optimiser.droppedPartials > 0
	if len(program.StaticSVGSymbols) > 0 && !programHasSVGRegOp(program.Ops) {
		program.StaticSVGSymbols = nil
	}
	optimiser.emitSummaryRemarks()
	return changed, nil
}

// buildDefToCandidatesIndex groups candidate indices by the variable they define.
//
// Takes candidates ([]dceCandidate) which lists potentially removable definitions.
//
// Returns map[string][]int which indexes candidates by defined variable name.
func buildDefToCandidatesIndex(candidates []dceCandidate) map[string][]int {
	index := make(map[string][]int, len(candidates))
	for candIdx := range candidates {
		for _, defName := range candidates[candIdx].defs {
			index[defName] = append(index[defName], candIdx)
		}
	}
	return index
}

// seedLiveCandidateQueue marks definitions of initially live variables and queues their
// indices.
//
// Takes candidates ([]dceCandidate) which lists potentially removable definitions.
// Takes liveVars (map[string]struct{}) which holds initially live variable names.
//
// Returns []int which lists the initially alive candidate indices.
func seedLiveCandidateQueue(
	candidates []dceCandidate,
	liveVars map[string]struct{},
) []int {
	queue := make([]int, 0, len(candidates))
	for candIdx := range candidates {
		if anyNameInSet(candidates[candIdx].defs, liveVars) {
			candidates[candIdx].alive = true
			queue = append(queue, candIdx)
		}
	}
	return queue
}

// enqueueDependentCandidates queues definitions made live by newly read variables.
//
// Takes newlyRead (map[string]struct{}) which holds identifiers read by one live op.
// Takes liveVars (map[string]struct{}) which accumulates all live identifiers.
// Takes defToCandidates (map[string][]int) which maps defined names to candidates.
// Takes candidates ([]dceCandidate) which stores candidate liveness flags.
// Takes queue ([]int) which accumulates newly live candidate indices.
//
// Returns []int which holds the updated worklist queue.
func enqueueDependentCandidates(
	newlyRead map[string]struct{},
	liveVars map[string]struct{},
	defToCandidates map[string][]int,
	candidates []dceCandidate,
	queue []int,
) []int {
	for name := range newlyRead {
		if _, alreadyLive := liveVars[name]; alreadyLive {
			continue
		}
		liveVars[name] = struct{}{}
		for _, dependentIdx := range defToCandidates[name] {
			if candidates[dependentIdx].alive {
				continue
			}
			candidates[dependentIdx].alive = true
			queue = append(queue, dependentIdx)
		}
	}
	return queue
}

// closeFoldedConstTrue unwraps a statically true branch or converts it into a trailing
// OpElse when earlier dynamic branches remain.
//
// Takes out ([]midend_dto.StreamOp) which contains the preceding branch instructions.
// Takes headerOp (midend_dto.StreamOp) which opens the branch.
// Takes bodyOps ([]midend_dto.StreamOp) which contains the folded branch body.
// Takes endOp (midend_dto.StreamOp) which closes the block.
// Takes emittedDynamic (bool) which reports whether a dynamic branch precedes this one.
//
// Returns []midend_dto.StreamOp which contains the rewritten instructions.
func closeFoldedConstTrue(
	out []midend_dto.StreamOp,
	headerOp midend_dto.StreamOp,
	bodyOps []midend_dto.StreamOp,
	endOp midend_dto.StreamOp,
	emittedDynamic bool,
) []midend_dto.StreamOp {
	if !emittedDynamic {
		return bodyOps
	}
	out = append(out, controlBoundaryOp(midend_dto.OpElse, headerOp.Node))
	out = append(out, bodyOps...)
	return append(out, endOp)
}

// programHasSVGRegOp checks the program for static SVG registrations.
//
// Takes ops ([]midend_dto.StreamOp) which contains the instructions to examine.
//
// Returns bool which reports whether ops contains at least one OpRegisterSVGSymbols
// instruction.
func programHasSVGRegOp(ops []midend_dto.StreamOp) bool {
	for index := range ops {
		if ops[index].Kind == midend_dto.OpRegisterSVGSymbols {
			return true
		}
	}
	return false
}

// anyNameInSet tests names for membership in the set.
//
// Takes names ([]string) which lists the names to look up.
// Takes target (map[string]struct{}) which holds the set of names.
//
// Returns bool which reports whether any string in names exists in target.
func anyNameInSet(names []string, target map[string]struct{}) bool {
	for _, name := range names {
		if _, found := target[name]; found {
			return true
		}
	}
	return false
}

// evalIfBranchCondition evaluates a compile-time constant OpIfBegin or OpElseIf
// condition, respecting StreamOpFlagIfNonEmpty and StreamOpFlagIfIntRange guard flags.
//
// Takes op (midend_dto.StreamOp) which is the instruction to examine.
//
// Returns truthy (bool) which reports whether the constant condition is truthy.
// Returns isConst (bool) which reports whether the condition is constant.
func evalIfBranchCondition(op midend_dto.StreamOp) (truthy bool, isConst bool) {
	if op.Flags&midend_dto.StreamOpFlagIfNonEmpty != 0 {
		if op.Flags&midend_dto.StreamOpFlagIfIntRange != 0 {
			if intLit, ok := op.Expr.(*ast_domain.IntegerLiteral); ok {
				return intLit.Value > 0, true
			}
		}
		return false, false
	}
	value, ok := evalConstExpr(op.Expr, 0)
	if !ok {
		return false, false
	}
	return value.truthy(), true
}

// evalConstExpr evaluates pure compile-time literal, unary and binary expressions with
// bounded recursion.
//
// Takes expr (ast_domain.Expression) which is the expression to examine.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns constExprValue which holds the constant result.
// Returns bool which reports whether evaluation succeeded.
func evalConstExpr(expr ast_domain.Expression, depth int) (constExprValue, bool) {
	if expr == nil || depth > ast_domain.MaxCloneDepth {
		return constExprValue{}, false
	}
	switch typed := expr.(type) {
	case *ast_domain.BooleanLiteral:
		return constExprValue{kind: constKindBool, boolVal: typed.Value, strVal: "", intVal: 0, floatVal: 0}, true
	case *ast_domain.StringLiteral:
		return constExprValue{kind: constKindString, strVal: typed.Value, intVal: 0, floatVal: 0, boolVal: false}, true
	case *ast_domain.IntegerLiteral:
		return constExprValue{kind: constKindInt, intVal: typed.Value, strVal: "", floatVal: 0, boolVal: false}, true
	case *ast_domain.FloatLiteral:
		return constExprValue{kind: constKindFloat, floatVal: typed.Value, strVal: "", intVal: 0, boolVal: false}, true
	case *ast_domain.NilLiteral:
		return constExprValue{kind: constKindNil, strVal: "", intVal: 0, floatVal: 0, boolVal: false}, true
	case *ast_domain.UnaryExpression:
		return evalConstUnary(typed, depth+1)
	case *ast_domain.BinaryExpression:
		return evalConstBinary(typed, depth+1)
	default:
		return constExprValue{}, false
	}
}

// evalConstUnary evaluates constant !, ~ and unary - expressions.
//
// Takes unary (*ast_domain.UnaryExpression) which holds the unary operator and its
// operand.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns constExprValue which holds the constant result.
// Returns bool which reports whether evaluation succeeded.
func evalConstUnary(unary *ast_domain.UnaryExpression, depth int) (constExprValue, bool) {
	right, ok := evalConstExpr(unary.Right, depth)
	if !ok {
		return constExprValue{}, false
	}
	switch unary.Operator {
	case ast_domain.OpNot:
		return constExprValue{kind: constKindBool, boolVal: !right.truthy(), strVal: "", intVal: 0, floatVal: 0}, true
	case ast_domain.OpTruthy:
		return constExprValue{kind: constKindBool, boolVal: right.truthy(), strVal: "", intVal: 0, floatVal: 0}, true
	case ast_domain.OpNeg:
		if right.kind == constKindInt {
			return constExprValue{kind: constKindInt, intVal: -right.intVal, strVal: "", floatVal: 0, boolVal: false}, true
		}
		if right.kind == constKindFloat {
			return constExprValue{kind: constKindFloat, floatVal: -right.floatVal, strVal: "", intVal: 0, boolVal: false}, true
		}
		return constExprValue{}, false
	default:
		return constExprValue{}, false
	}
}

// evalConstBinary evaluates constant ==, !=, && and || expressions.
//
// Takes binary (*ast_domain.BinaryExpression) which holds the binary operator and its
// operands.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns constExprValue which holds the constant result.
// Returns bool which reports whether evaluation succeeded.
func evalConstBinary(binary *ast_domain.BinaryExpression, depth int) (constExprValue, bool) {
	left, leftOK := evalConstExpr(binary.Left, depth)
	if !leftOK {
		return constExprValue{}, false
	}
	right, rightOK := evalConstExpr(binary.Right, depth)
	if !rightOK {
		return constExprValue{}, false
	}
	switch binary.Operator {
	case ast_domain.OpAnd:
		if !left.truthy() {
			return left, true
		}
		return right, true
	case ast_domain.OpOr:
		if left.truthy() {
			return left, true
		}
		return right, true
	case ast_domain.OpEq:
		equal, ok := compareConstValuesEqual(left, right)
		if !ok {
			return constExprValue{}, false
		}
		return constExprValue{kind: constKindBool, boolVal: equal, strVal: "", intVal: 0, floatVal: 0}, true
	case ast_domain.OpNe:
		equal, ok := compareConstValuesEqual(left, right)
		if !ok {
			return constExprValue{}, false
		}
		return constExprValue{kind: constKindBool, boolVal: !equal, strVal: "", intVal: 0, floatVal: 0}, true
	default:
		return constExprValue{}, false
	}
}

// compareConstValuesEqual compares two same-kind compile-time constants for strict
// equality.
//
// Takes left (constExprValue) which is the first operand.
// Takes right (constExprValue) which is the second operand.
//
// Returns equal (bool) which reports whether the constants are equal.
// Returns ok (bool) which reports whether their kinds support comparison.
func compareConstValuesEqual(left, right constExprValue) (equal bool, ok bool) {
	if left.kind != right.kind {
		return false, false
	}
	switch left.kind {
	case constKindNil:
		return true, true
	case constKindBool:
		return left.boolVal == right.boolVal, true
	case constKindString:
		return left.strVal == right.strVal, true
	case constKindInt:
		return left.intVal == right.intVal, true
	case constKindFloat:
		return left.floatVal == right.floatVal, true
	default:
		return false, false
	}
}
