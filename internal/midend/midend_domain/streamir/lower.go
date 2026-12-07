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
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/safeconv"
)

const (
	// DefaultMaxStreamOps caps the number of instructions emitted during one stream lowering
	// pass so runaway templates fail cleanly.
	DefaultMaxStreamOps = 1_000_000

	// initialOpsCapacity pre-sizes the raw instruction slice for small templates.
	initialOpsCapacity = 32
)

var (
	// ErrStaticTextLimitExceeded reports static literal bytes exceeding uint32 offset
	// addressing in StreamProgram.StaticText.
	ErrStaticTextLimitExceeded = errors.New("stream static text exceeded uint32 address space")

	// ErrMissingAttributePlans reports a Lower call with a template but no attribute plans.
	// Plans come from the midend's materialisation; lowering a raw tree would write its
	// attributes unescaped.
	ErrMissingAttributePlans = errors.New("stream lowering needs the materialised attribute plans")

	// ErrMissingPartialPlacement reports a Lower call with partial invocations but no
	// partial placement summary.
	ErrMissingPartialPlacement = errors.New("stream lowering needs the partial placement summary")
)

// LowerInput holds all frozen compiler facts required to lower one component's template
// into a flat StreamProgram.
type LowerInput struct {
	// Template is the materialised and folded template AST to lower.
	Template *ast_domain.TemplateAST

	// AttributePlans maps elements and fragments to their materialised AttributePlans.
	// Required whenever Template is set.
	AttributePlans map[*ast_domain.TemplateNode]*midend_dto.AttributePlan

	// IfChains maps conditional chain identifiers to their linked chains.
	IfChains map[uint32]*midend_dto.IfChain

	// MainComponent is the virtual component being lowered.
	MainComponent *annotator_dto.VirtualComponent

	// Components maps every component in the build by its hashed name.
	Components map[string]*annotator_dto.VirtualComponent

	// SVGCatalogue holds the immutable build-time SVG snapshot, or nil when SVG inlining is
	// disabled.
	SVGCatalogue *midend_dto.SVGCatalogueSnapshot

	// Remarks collects opt-in compiler remarks when enabled.
	Remarks *midend_dto.RemarkSink

	// PartialPlacement holds guarded and loop-dependent partial invocation keys. Required
	// whenever Invocations is non-empty.
	PartialPlacement analysis.PartialPlacementSummary

	// ClientScripts holds the annotator's client script facts.
	ClientScripts annotator_dto.ClientScriptFacts

	// Invocations lists the component's canonical partial invocations.
	Invocations []*annotator_dto.PartialInvocation

	// Policy configures compilation options such as StripHTMLComments.
	Policy midend_dto.Policy

	// MaxOps caps the number of emitted StreamOps. Non-positive values default to
	// DefaultMaxStreamOps.
	MaxOps int

	// I18nEnabled reports whether locale-aware link rewriting is active.
	I18nEnabled bool
}

// lowerState holds mutable lowering state for a single Lower invocation.
type lowerState struct {
	// planner computes scope chains and fallback attribute plans.
	planner *analysis.Planner

	// plans caches per-node materialised attribute plans.
	plans map[*ast_domain.TemplateNode]*midend_dto.AttributePlan

	// invocationsByKey indexes canonical partial invocations by InvocationKey.
	invocationsByKey map[string]*annotator_dto.PartialInvocation

	// placement holds guarded and loop-dependent partial invocation key sets.
	placement analysis.PartialPlacementSummary

	// staticSVGSeen maps registered static SVG AssetIDs to their index in staticSVGSymbols.
	staticSVGSeen map[string]uint32

	// unconditionalSVGSeen records static SVG AssetIDs already registered unconditionally at
	// program entry so later occurrences do not re-emit OpRegisterSVGSymbols.
	unconditionalSVGSeen map[string]struct{}

	// rawOps holds uncoalesced stream instructions in emission order.
	rawOps []midend_dto.StreamOp

	// forMetas holds side metadata for OpForBegin instructions.
	forMetas []midend_dto.StreamForMeta

	// partialCalls holds side metadata for OpPartialCall instructions.
	partialCalls []midend_dto.StreamPartialCallMeta

	// attrMetas holds side metadata for dynamic class, style and event ops.
	attrMetas []midend_dto.StreamAttrMeta

	// staticSVGSymbols holds deduplicated static SVG sprite symbols.
	staticSVGSymbols []midend_dto.StreamStaticSVGSymbol

	// dynamicSVGRefs holds side metadata for OpDynamicSVGCall instructions.
	dynamicSVGRefs []midend_dto.StreamDynamicSVGRef

	// rawText accumulates uncoalesced static text spans referenced by rawOps.
	rawText strings.Builder

	// input is the immutable lowering input for this component.
	input LowerInput

	// maxOps caps total emitted instructions.
	maxOps int

	// leadingUnconditionalSVGs counts static SVG symbols first seen before any conditional
	// or loop branch so they can be registered in one batch at program entry.
	leadingUnconditionalSVGs int

	// conditionalDepth tracks nested p-if and p-for lowering depth.
	conditionalDepth int

	// sawConditionalBranch reports whether a p-if or p-for branch has been lowered so later
	// static SVGs register in render order rather than jumping ahead of branch SVGs.
	sawConditionalBranch bool

	// hasCustomTags records whether any lowered or hole node uses a custom or dynamic HTML
	// element tag.
	hasCustomTags bool
}

// streamOptimisationStep describes one StreamProgram optimisation pass invocation.
type streamOptimisationStep struct {
	// run applies the pass to the program.
	//
	// Returns bool which reports whether the rewrite invalidates control-flow links.
	// Returns error which reports a failed pass.
	run func(ctx context.Context) (bool, error)

	// canRun checks whether the pass may run. A nil function permits the pass.
	//
	// Returns bool which reports whether the pass may run.
	canRun func() bool

	// pass identifies the pass in the compilation policy.
	pass midend_dto.PassID

	// needsLinks requests valid control-flow MatchIndex links before running.
	needsLinks bool

	// enforceLimit requests an instruction count check after the pass runs.
	enforceLimit bool
}

// appendOp appends one instruction to rawOps after checking the op limit.
//
// Takes op (midend_dto.StreamOp) which is the instruction to append.
//
// Returns int which is the instruction index, or -1 on failure.
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded when the cap is reached.
func (state *lowerState) appendOp(op midend_dto.StreamOp) (int, error) {
	if len(state.rawOps) >= state.maxOps {
		return -1, fmt.Errorf("emitted %d ops (limit %d): %w", len(state.rawOps)+1, state.maxOps, midend_dto.ErrStreamOpLimitExceeded)
	}
	index := len(state.rawOps)
	state.rawOps = append(state.rawOps, op)
	return index, nil
}

// appendTextSpan writes text into rawText and returns its uint32 offset and length.
//
// Takes text (string) which is the static byte span to store.
//
// Returns offset (uint32) which is the byte start offset in rawText.
// Returns length (uint32) which is the byte length of text.
// Returns err (error) which wraps ErrStaticTextLimitExceeded if the pool exceeds uint32.
func (state *lowerState) appendTextSpan(text string) (offset uint32, length uint32, err error) {
	if len(text) == 0 {
		return 0, 0, nil
	}
	start := state.rawText.Len()
	end := start + len(text)
	if end > math.MaxUint32 {
		return 0, 0, fmt.Errorf("static text length %d exceeds uint32: %w", end, ErrStaticTextLimitExceeded)
	}
	state.rawText.WriteString(text)
	return safeconv.IntToUint32(start), safeconv.IntToUint32(len(text)), nil
}

// emitLiteral appends an OpLiteral carrying text when text is non-empty.
//
// Takes text (string) which is already-escaped static HTML markup.
//
// Returns error when op or static text limits are exceeded.
func (state *lowerState) emitLiteral(text string) error {
	if text == "" {
		return nil
	}
	offset, length, err := state.appendTextSpan(text)
	if err != nil {
		return err
	}
	_, err = state.appendOp(midend_dto.StreamOp{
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
	return err
}

// emitTreeHole appends an OpTreeHole for node and records an opt-in fallback remark.
//
// Takes node (*ast_domain.TemplateNode) which is the unlowered subtree root.
// Takes code (string) which is the machine-readable fallback reason code.
// Takes detail (string) which explains why lowering fell back.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitTreeHole(node *ast_domain.TemplateNode, code, detail string) error {
	if node != nil && isCustomTagName(node.TagName) {
		state.hasCustomTags = true
	}
	state.recordRemark(midend_dto.RemarkFallback, node, code, detail)
	_, err := state.appendOp(midend_dto.StreamOp{
		Expr:           nil,
		ExprAnnotation: nil,
		Node:           node,
		Name:           "",
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           midend_dto.OpTreeHole,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	})
	return err
}

// recordRemark emits one opt-in remark when Remarks is enabled.
//
// Takes kind (midend_dto.RemarkKind) which classifies the remark outcome.
// Takes node (*ast_domain.TemplateNode) which provides source location, or nil.
// Takes code (string) which is the machine-readable remark code.
// Takes detail (string) which is the human-readable explanation.
func (state *lowerState) recordRemark(
	kind midend_dto.RemarkKind,
	node *ast_domain.TemplateNode,
	code string,
	detail string,
) {
	if !state.input.Remarks.Enabled() {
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
	state.input.Remarks.Add(midend_dto.Remark{
		Pass:       midend_dto.PassLowerStreamIR,
		Code:       code,
		SourcePath: sourcePath,
		Detail:     detail,
		Line:       line,
		Column:     column,
		Kind:       kind,
	})
}

// planFor returns the materialised AttributePlan for node under scopeID, reading from
// cached plans before falling back to on-demand planning.
//
// Takes node (*ast_domain.TemplateNode) which is the element or fragment.
// Takes scopeID (string) which is the parent's child context scope chain.
//
// Returns *midend_dto.AttributePlan which holds the node's planned slots.
func (state *lowerState) planFor(node *ast_domain.TemplateNode, scopeID string) *midend_dto.AttributePlan {
	if state.plans != nil {
		if plan, ok := state.plans[node]; ok && plan != nil {
			return plan
		}
	}
	return new(state.planner.PlanMaterialised(node, scopeID))
}

// emitHoistedPartialCalls emits OpPartialCall instructions with RunsInBody set to false
// for every unguarded, non-loop-dependent partial invocation in topological dependency
// order.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitHoistedPartialCalls() error {
	if len(state.input.Invocations) == 0 {
		return nil
	}
	hoisted := make([]*annotator_dto.PartialInvocation, 0, len(state.input.Invocations))
	for _, invocation := range state.input.Invocations {
		if invocation == nil {
			continue
		}
		if state.placement.GuardedKeys[invocation.InvocationKey] || state.placement.LoopDependentKeys[invocation.InvocationKey] {
			continue
		}
		hoisted = append(hoisted, invocation)
	}
	for _, invocation := range sortInvocationsTopologically(hoisted) {
		if err := state.emitPartialCall(invocation, false, nil); err != nil {
			return err
		}
	}
	return nil
}

// emitOwnPartialCallBeforeIf emits node's own OpPartialCall immediately before OpIfBegin
// when node is an inlined partial's own conditional root and its invocation is guarded or
// loop-dependent.
//
// Takes node (*ast_domain.TemplateNode) which is the conditional partial root.
//
// Returns string which holds the invocation key, or is empty if no call was emitted.
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitOwnPartialCallBeforeIf(node *ast_domain.TemplateNode) (string, error) {
	if len(state.input.Invocations) == 0 || node == nil || node.GoAnnotations == nil || node.GoAnnotations.PartialInfo == nil {
		return "", nil
	}
	key := node.GoAnnotations.PartialInfo.InvocationKey
	invocation, ok := state.invocationsByKey[key]
	if !ok {
		return "", nil
	}
	if !state.placement.GuardedKeys[key] && !state.placement.LoopDependentKeys[key] {
		return "", nil
	}
	if err := state.emitPartialCall(invocation, true, node); err != nil {
		return "", err
	}
	return key, nil
}

// emitGovernedPartialCalls emits OpPartialCall instructions with RunsInBody set to true
// for partial invocations directly governed by scopeNode.
//
// Takes scopeNode (*ast_domain.TemplateNode) which is the loop or conditional root node.
// Takes includeLoopDependent (bool) which includes loop-dependent invocations in addition
// to conditionally guarded ones.
// Takes excludeKey (string) which omits an invocation key already emitted before
// OpIfBegin, or empty.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitGovernedPartialCalls(
	scopeNode *ast_domain.TemplateNode,
	includeLoopDependent bool,
	excludeKey string,
) error {
	if len(state.input.Invocations) == 0 || scopeNode == nil {
		return nil
	}
	governed := collectGovernedPartialInvocations(scopeNode, state.invocationsByKey)
	if len(governed) == 0 {
		return nil
	}
	selected := make([]*annotator_dto.PartialInvocation, 0, len(governed))
	for _, invocation := range governed {
		key := invocation.InvocationKey
		if excludeKey != "" && key == excludeKey {
			continue
		}
		if state.placement.GuardedKeys[key] || (includeLoopDependent && state.placement.LoopDependentKeys[key]) {
			selected = append(selected, invocation)
		}
	}
	for _, invocation := range sortInvocationsTopologically(selected) {
		if err := state.emitPartialCall(invocation, true, scopeNode); err != nil {
			return err
		}
	}
	return nil
}

// emitPartialCall appends one OpPartialCall and its side metadata.
//
// Takes invocation (*annotator_dto.PartialInvocation) which is the invocation.
// Takes runsInBody (bool) which reports whether Render runs at the call site.
// Takes node (*ast_domain.TemplateNode) which is the originating node, or nil.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitPartialCall(
	invocation *annotator_dto.PartialInvocation,
	runsInBody bool,
	node *ast_domain.TemplateNode,
) error {
	var component *annotator_dto.VirtualComponent
	if state.input.Components != nil {
		component = state.input.Components[invocation.PartialHashedName]
	}
	purity := resolvePartialPurity(component)
	metaIndex := safeconv.IntToUint32(len(state.partialCalls))
	state.partialCalls = append(state.partialCalls, midend_dto.StreamPartialCallMeta{
		Invocation:       invocation,
		Component:        component,
		InvocationKey:    invocation.InvocationKey,
		IsDefaultRender:  purity.IsDefaultRender,
		ReturnsEmptyMeta: purity.ReturnsEmptyMeta,
		ReturnsNilError:  purity.ReturnsNilError,
		RunsInBody:       runsInBody,
	})
	_, err := state.appendOp(midend_dto.StreamOp{
		Expr:           nil,
		ExprAnnotation: nil,
		Node:           node,
		Name:           invocation.InvocationKey,
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      metaIndex,
		MatchIndex:     0,
		Kind:           midend_dto.OpPartialCall,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	})
	return err
}

// buildProgram finalises state into a coalesced StreamProgram with exact capabilities and
// buffer hints.
//
// Returns *midend_dto.StreamProgram which contains the coalesced instructions.
// Returns error which reports instruction overflow, optimisation failure or coalescing
// failure.
func (state *lowerState) buildProgram(ctx context.Context) (*midend_dto.StreamProgram, error) {
	ops := state.rawOps
	if state.leadingUnconditionalSVGs > 0 {
		if len(ops) >= state.maxOps {
			return nil, fmt.Errorf("emitted %d ops (limit %d): %w", len(ops)+1, state.maxOps, midend_dto.ErrStreamOpLimitExceeded)
		}
		matchIndex := uint32(0)
		if state.leadingUnconditionalSVGs < len(state.staticSVGSymbols) {
			matchIndex = safeconv.IntToUint32(state.leadingUnconditionalSVGs)
		}
		registerOp := midend_dto.StreamOp{
			Expr:           nil,
			ExprAnnotation: nil,
			Node:           nil,
			Name:           "",
			TextOffset:     0,
			TextLength:     0,
			MetaIndex:      0,
			MatchIndex:     matchIndex,
			Kind:           midend_dto.OpRegisterSVGSymbols,
			Format:         0,
			LetKind:        0,
			Flags:          0,
		}
		ops = slices.Insert(ops, 0, registerOp)
	}

	program := &midend_dto.StreamProgram{
		StaticText:       "",
		Ops:              ops,
		ForMetas:         state.forMetas,
		PartialCalls:     state.partialCalls,
		AttrMetas:        state.attrMetas,
		StaticSVGSymbols: state.staticSVGSymbols,
		DynamicSVGRefs:   state.dynamicSVGRefs,
		BufferHint:       midend_dto.StreamBufferHint{StaticRootBytes: 0, MaxEstimatedBytes: 0},
		HoleCount:        0,
		Capabilities:     0,
	}

	if err := state.runStreamOptimisationPasses(ctx, program); err != nil {
		return nil, err
	}

	if err := coalesceProgram(program, state.rawText.String()); err != nil {
		return nil, err
	}
	computeCapabilities(program, state.hasCustomTags)
	return program, nil
}

// runStreamOptimisationPasses executes enabled StreamProgram optimisation passes in
// canonical order prior to final literal coalescing.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
//
// Returns error which reports cancellation, a pass failure or an instruction limit
// violation.
func (state *lowerState) runStreamOptimisationPasses(ctx context.Context, program *midend_dto.StreamProgram) error {
	linksDirty := true
	for _, step := range state.optimisationSteps(program) {
		if cause := context.Cause(ctx); cause != nil {
			return fmt.Errorf("stream optimisation cancelled: %w", cause)
		}
		if err := state.runStreamOptimisationStep(ctx, program, step, &linksDirty); err != nil {
			return err
		}
	}
	return nil
}

// runStreamOptimisationStep executes one enabled StreamProgram optimisation step,
// refreshing control-flow links lazily when required.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions.
// Takes step (streamOptimisationStep) which describes the pass to invoke.
// Takes linksDirty (*bool) which tracks whether MatchIndex links are stale.
//
// Returns error which reports cancellation, pass failure or op-limit overflow.
func (state *lowerState) runStreamOptimisationStep(
	ctx context.Context,
	program *midend_dto.StreamProgram,
	step streamOptimisationStep,
	linksDirty *bool,
) error {
	if state.input.Policy.IsPassDisabled(step.pass) || (step.canRun != nil && !step.canRun()) {
		return nil
	}
	if step.needsLinks && *linksDirty {
		linkControlFlowMatches(program)
		*linksDirty = false
	}
	changed, err := step.run(ctx)
	if err != nil {
		return err
	}
	if changed {
		*linksDirty = true
	}
	if step.enforceLimit {
		return state.enforceOpLimit(program)
	}
	return nil
}

// optimisationSteps returns the ordered StreamProgram optimisation pipeline.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
//
// Returns []streamOptimisationStep which lists the passes in execution order.
func (state *lowerState) optimisationSteps(program *midend_dto.StreamProgram) []streamOptimisationStep {
	hasOps := func() bool { return len(program.Ops) > 0 }
	hasLoops := func() bool { return len(program.Ops) > 0 && len(program.ForMetas) > 0 }
	hasSVGs := func() bool { return len(program.Ops) > 0 && len(program.StaticSVGSymbols) > 0 }
	return []streamOptimisationStep{
		{
			run:          func(ctx context.Context) (bool, error) { return optStreamDCE(ctx, program, state.input.Remarks) },
			canRun:       hasOps,
			pass:         midend_dto.PassEliminateDeadStreamCode,
			needsLinks:   true,
			enforceLimit: false,
		},
		{
			run: func(ctx context.Context) (bool, error) {
				return false, optEscapeElision(
					ctx, program, &state.rawText, state.input.MainComponent,
					state.input.Invocations, state.input.Components, state.input.Remarks,
				)
			},
			canRun:       hasOps,
			pass:         midend_dto.PassElideStreamEscapes,
			needsLinks:   false,
			enforceLimit: false,
		},
		{
			run:          func(ctx context.Context) (bool, error) { return optSVGRegistration(ctx, program, state.input.Remarks) },
			canRun:       hasSVGs,
			pass:         midend_dto.PassOptimiseSVGRegistration,
			needsLinks:   true,
			enforceLimit: true,
		},
		{
			run:          func(ctx context.Context) (bool, error) { return optStreamLICM(ctx, program, state.input.Remarks) },
			canRun:       hasLoops,
			pass:         midend_dto.PassHoistLoopInvariants,
			needsLinks:   true,
			enforceLimit: true,
		},
		{
			run:          func(ctx context.Context) (bool, error) { return optStreamCSE(ctx, program, state.input.Remarks) },
			canRun:       hasLoops,
			pass:         midend_dto.PassDeduplicateStreamExpressions,
			needsLinks:   true,
			enforceLimit: true,
		},
	}
}

// enforceOpLimit checks that expansion passes have not grown program.Ops past maxOps.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded when the program exceeds
// the limit.
func (state *lowerState) enforceOpLimit(program *midend_dto.StreamProgram) error {
	if len(program.Ops) > state.maxOps {
		return fmt.Errorf("optimised %d ops (limit %d): %w", len(program.Ops), state.maxOps, midend_dto.ErrStreamOpLimitExceeded)
	}
	return nil
}

// Lower compiles a materialised web template AST into a flat, coalesced StreamProgram
// with exact capabilities, buffer sizing hints and reciprocal control-flow match indices.
//
// Takes input (LowerInput) which supplies the template AST, attribute plans, SVG
// catalogue snapshot and compilation settings.
//
// Returns *midend_dto.StreamProgram which contains the lowered instructions.
// Returns error which reports cancellation, excessive nesting, or an instruction or
// static text limit violation.
func Lower(ctx context.Context, input LowerInput) (*midend_dto.StreamProgram, error) {
	if cause := context.Cause(ctx); cause != nil {
		return nil, fmt.Errorf("stream lowering cancelled: %w", cause)
	}

	state, err := newLowerState(input)
	if err != nil {
		return nil, err
	}

	if input.Template != nil {
		if err := state.emitHoistedPartialCalls(); err != nil {
			return nil, err
		}
		mainScope := ""
		if input.MainComponent != nil {
			mainScope = input.MainComponent.HashedName
		}
		if err := state.lowerSiblings(ctx, input.Template.RootNodes, mainScope, nil, 0); err != nil {
			return nil, err
		}
	}

	return state.buildProgram(ctx)
}

// newLowerState prepares cached plans, partial placement and invocation lookup tables for
// one Lower run.
//
// Takes input (LowerInput) which supplies the template and component facts.
//
// Returns *lowerState which holds the initial lowering state.
// Returns error which wraps ErrMissingAttributePlans or ErrMissingPartialPlacement when a
// required input is absent.
func newLowerState(input LowerInput) (*lowerState, error) {
	maxOps := input.MaxOps
	if maxOps <= 0 {
		maxOps = DefaultMaxStreamOps
	}

	planner := analysis.NewPlanner(analysis.PlanContext{
		ClientScripts:          input.ClientScripts,
		MainComponent:          input.MainComponent,
		Components:             input.Components,
		PartialsWithQueryProps: analysis.PartialsWithQueryProps(input.Template, input.Components),
		Mode:                   analysis.PlanModeCompiled,
	})

	plans := input.AttributePlans
	if plans == nil && input.Template != nil {
		return nil, ErrMissingAttributePlans
	}

	placement := input.PartialPlacement
	if placement.GuardedKeys == nil && placement.LoopDependentKeys == nil && len(input.Invocations) > 0 {
		return nil, ErrMissingPartialPlacement
	}

	invocationsByKey := make(map[string]*annotator_dto.PartialInvocation, len(input.Invocations))
	for _, invocation := range input.Invocations {
		if invocation != nil {
			invocationsByKey[invocation.InvocationKey] = invocation
		}
	}

	return &lowerState{
		planner:                  planner,
		plans:                    plans,
		invocationsByKey:         invocationsByKey,
		placement:                placement,
		staticSVGSeen:            nil,
		unconditionalSVGSeen:     nil,
		rawOps:                   make([]midend_dto.StreamOp, 0, initialOpsCapacity),
		forMetas:                 nil,
		partialCalls:             nil,
		attrMetas:                nil,
		staticSVGSymbols:         nil,
		dynamicSVGRefs:           nil,
		rawText:                  strings.Builder{},
		input:                    input,
		maxOps:                   maxOps,
		leadingUnconditionalSVGs: 0,
		conditionalDepth:         0,
		sawConditionalBranch:     false,
		hasCustomTags:            false,
	}, nil
}

// collectGovernedPartialInvocations collects every distinct partial invocation directly
// governed by scopeNode, stopping at deeper loops or conditionals.
//
// Takes scopeNode (*ast_domain.TemplateNode) which is the loop or conditional root node.
// Takes invocationsByKey (map[string]*annotator_dto.PartialInvocation) which resolves
// canonical invocation records.
//
// Returns []*annotator_dto.PartialInvocation which lists calls in deterministic traversal
// order.
func collectGovernedPartialInvocations(
	scopeNode *ast_domain.TemplateNode,
	invocationsByKey map[string]*annotator_dto.PartialInvocation,
) []*annotator_dto.PartialInvocation {
	var governed []*annotator_dto.PartialInvocation
	seen := make(map[string]struct{})
	collectGovernedPartialsRecursive(scopeNode, scopeNode, 0, invocationsByKey, &governed, seen)
	return governed
}

// collectGovernedPartialsRecursive walks node's subtree until a deeper loop or
// conditional boundary is reached.
//
// Takes node (*ast_domain.TemplateNode) which is the current node.
// Takes scopeNode (*ast_domain.TemplateNode) which is the governing scope root.
// Takes depth (int) which is the current recursion depth.
// Takes invocationsByKey (map[string]*annotator_dto.PartialInvocation) which indexes
// canonical invocation records.
// Takes out (*[]*annotator_dto.PartialInvocation) which receives matches.
// Takes seen (map[string]struct{}) which deduplicates invocation keys.
func collectGovernedPartialsRecursive(
	node *ast_domain.TemplateNode,
	scopeNode *ast_domain.TemplateNode,
	depth int,
	invocationsByKey map[string]*annotator_dto.PartialInvocation,
	out *[]*annotator_dto.PartialInvocation,
	seen map[string]struct{},
) {
	if node == nil || depth > ast_domain.MaxCloneDepth {
		return
	}
	if node != scopeNode && (node.GetDirective(ast_domain.DirectiveFor) != nil || analysis.IsConditionalNode(node)) {
		return
	}
	if node.GoAnnotations != nil && node.GoAnnotations.PartialInfo != nil {
		key := node.GoAnnotations.PartialInfo.InvocationKey
		if _, exists := seen[key]; !exists {
			if invocation, ok := invocationsByKey[key]; ok {
				seen[key] = struct{}{}
				*out = append(*out, invocation)
			}
		}
	}
	for _, child := range node.Children {
		collectGovernedPartialsRecursive(child, scopeNode, depth+1, invocationsByKey, out, seen)
	}
}

// sortInvocationsTopologically orders invocations so every dependency appears before any
// invocation that depends on it, preserving input order as a tie-breaker.
//
// Takes invocations ([]*annotator_dto.PartialInvocation) which are the invocations to
// order.
//
// Returns []*annotator_dto.PartialInvocation which lists calls in topological dependency
// order.
func sortInvocationsTopologically(invocations []*annotator_dto.PartialInvocation) []*annotator_dto.PartialInvocation {
	if len(invocations) <= 1 {
		return invocations
	}
	byKey := make(map[string]*annotator_dto.PartialInvocation, len(invocations))
	for _, invocation := range invocations {
		if invocation != nil {
			byKey[invocation.InvocationKey] = invocation
		}
	}

	sorted := make([]*annotator_dto.PartialInvocation, 0, len(invocations))
	visited := make(map[string]bool, len(invocations))
	inProgress := make(map[string]bool, len(invocations))

	var visit func(invocation *annotator_dto.PartialInvocation)
	visit = func(invocation *annotator_dto.PartialInvocation) {
		if invocation == nil || visited[invocation.InvocationKey] || inProgress[invocation.InvocationKey] {
			return
		}
		inProgress[invocation.InvocationKey] = true
		for _, depKey := range invocation.DependsOn {
			if dep, ok := byKey[depKey]; ok {
				visit(dep)
			}
		}
		delete(inProgress, invocation.InvocationKey)
		visited[invocation.InvocationKey] = true
		sorted = append(sorted, invocation)
	}

	for _, invocation := range invocations {
		visit(invocation)
	}
	return sorted
}
