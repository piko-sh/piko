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

package midend_domain

import (
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

// AnalysisMask is a bitmask of lazy analyses cached on PassContext. Passes declare which
// analyses they preserve so only affected caches are cleared on rewrite.
type AnalysisMask uint32

const (
	// AnalysisNone clears every cached analysis when passed to Invalidate.
	AnalysisNone AnalysisMask = 0

	// AnalysisScopeChains caches per-node effective CSS scope chains.
	AnalysisScopeChains AnalysisMask = 1 << iota

	// AnalysisIfChains caches linked p-if/p-else-if/p-else conditional chains.
	AnalysisIfChains

	// AnalysisPartialPlacement caches conditionally guarded and loop-dependent partial
	// invocation keys.
	AnalysisPartialPlacement

	// AnalysisAttributePlans caches materialised per-node AttributePlan values.
	AnalysisAttributePlans

	// AnalysisAll preserves every cached analysis when passed to Invalidate.
	AnalysisAll = AnalysisScopeChains |
		AnalysisIfChains |
		AnalysisPartialPlacement |
		AnalysisAttributePlans
)

// PassContext holds the per-compilation state, copy-on-write slabs and lazy analysis
// caches shared across midend passes.
type PassContext struct {
	// Template is the working copy of the component's template AST.
	Template *ast_domain.TemplateAST

	// MainComponent is the virtual component being compiled.
	MainComponent *annotator_dto.VirtualComponent

	// Components maps every build component by its hashed name.
	Components map[string]*annotator_dto.VirtualComponent

	// SVGCatalogue holds the immutable build-time SVG snapshot, or nil.
	SVGCatalogue *midend_dto.SVGCatalogueSnapshot

	// ScopeTable maps component hashed names to deterministic short scope tokens, or nil.
	ScopeTable *annotator_dto.ScopeTable

	// Slabs supplies copy-on-write storage for rewrite passes.
	Slabs *Slabs

	// Remarks collects opt-in compiler remarks when enabled.
	Remarks *midend_dto.RemarkSink

	// Stream holds the lowered StreamProgram once lower-stream-ir runs.
	Stream *midend_dto.StreamProgram

	// planner is cached lazily from the component planning facts.
	planner *analysis.Planner

	// scopeChains caches per-node effective CSS scope chains.
	scopeChains map[*ast_domain.TemplateNode]string

	// ifChains caches linked conditional chains by ChainID.
	ifChains map[uint32]*midend_dto.IfChain

	// attributePlans caches materialised per-node AttributePlan values.
	attributePlans map[*ast_domain.TemplateNode]*midend_dto.AttributePlan

	// partialsWithQueryProps caches invoked public partials with primitive query-bound
	// props.
	partialsWithQueryProps map[string]bool

	// partialPlacement caches guarded and loop-dependent partial invocation keys.
	partialPlacement analysis.PartialPlacementSummary

	// ScopedCSS lists component scope IDs that received at least one scoped CSS rule.
	ScopedCSS annotator_dto.ScopedCSSSummary

	// ClientScripts holds the annotator's client script facts.
	ClientScripts annotator_dto.ClientScriptFacts

	// Invocations lists the component's partial invocations.
	Invocations []*annotator_dto.PartialInvocation

	// Policy configures pass selection, target and verification.
	Policy midend_dto.Policy

	// validMask records which cached analyses are currently up to date.
	validMask AnalysisMask

	// Kind is the compiled component kind.
	Kind midend_dto.ComponentKind

	// Target is the effective output back-end target.
	Target midend_dto.Target

	// PlanMode selects compiled or preview attribute planning semantics.
	PlanMode analysis.PlanMode

	// ClientRuntimeActive reports whether the project uses the client runtime.
	ClientRuntimeActive bool

	// I18nEnabled reports whether locale-aware URL rewriting is active.
	I18nEnabled bool

	// partialsWithQueryPropsComputed reports whether partialsWithQueryProps has been
	// computed.
	partialsWithQueryPropsComputed bool
}

// NewPassContext initialises a PassContext for one compilation run.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes request (midend_dto.CompileRequest) which supplies frozen component facts.
// Takes target (midend_dto.Target) which is the effective back-end target.
// Takes svgCatalogue (*midend_dto.SVGCatalogueSnapshot) which is the resolved SVG
// snapshot, or nil.
// Takes planMode (analysis.PlanMode) which selects compiled or preview mode.
//
// Returns *PassContext which is ready for pass execution.
func NewPassContext(
	template *ast_domain.TemplateAST,
	request midend_dto.CompileRequest,
	target midend_dto.Target,
	svgCatalogue *midend_dto.SVGCatalogueSnapshot,
	planMode analysis.PlanMode,
) *PassContext {
	return &PassContext{
		Template:                       template,
		MainComponent:                  request.MainComponent,
		Components:                     request.Components,
		SVGCatalogue:                   svgCatalogue,
		ScopeTable:                     request.ScopeTable,
		Slabs:                          nil,
		Remarks:                        midend_dto.NewRemarkSink(request.Policy.CollectRemarks, request.Policy.MaxRemarks),
		Stream:                         nil,
		planner:                        nil,
		scopeChains:                    nil,
		ifChains:                       nil,
		attributePlans:                 nil,
		partialsWithQueryProps:         nil,
		partialPlacement:               analysis.PartialPlacementSummary{GuardedKeys: nil, LoopDependentKeys: nil},
		ScopedCSS:                      request.ScopedCSS,
		ClientScripts:                  request.ClientScripts,
		Invocations:                    request.Invocations,
		Policy:                         request.Policy,
		validMask:                      AnalysisNone,
		Kind:                           request.Kind,
		Target:                         target,
		PlanMode:                       planMode,
		ClientRuntimeActive:            request.ClientRuntimeActive,
		I18nEnabled:                    request.I18nEnabled,
		partialsWithQueryPropsComputed: false,
	}
}

// Invalidate drops every cached analysis whose bit is not set in preserves and releases
// dropped maps so garbage collection can reclaim them promptly.
//
// Takes preserves (AnalysisMask) which lists the analyses guaranteed valid after a pass
// mutates Template.
func (passContext *PassContext) Invalidate(preserves AnalysisMask) {
	dropped := passContext.validMask &^ preserves
	if dropped == AnalysisNone {
		return
	}
	if dropped&AnalysisScopeChains != 0 {
		passContext.scopeChains = nil
	}
	if dropped&AnalysisIfChains != 0 {
		passContext.ifChains = nil
	}
	if dropped&AnalysisPartialPlacement != 0 {
		passContext.partialPlacement = analysis.PartialPlacementSummary{
			GuardedKeys:       nil,
			LoopDependentKeys: nil,
		}
	}
	if dropped&AnalysisAttributePlans != 0 {
		passContext.attributePlans = nil
	}
	passContext.validMask &= preserves
}

// HasAnalysis reports whether every bit in mask is currently cached and valid.
//
// Takes mask (AnalysisMask) which is the analysis mask to query.
//
// Returns bool which is true when mask is non-zero and fully cached.
func (passContext *PassContext) HasAnalysis(mask AnalysisMask) bool {
	return mask != AnalysisNone && passContext.validMask&mask == mask
}

// PlanContext builds the immutable analysis.PlanContext for this compilation.
//
// Returns analysis.PlanContext which is populated from PassContext.
func (passContext *PassContext) PlanContext() analysis.PlanContext {
	if !passContext.partialsWithQueryPropsComputed {
		passContext.partialsWithQueryProps = analysis.PartialsWithQueryProps(passContext.Template, passContext.Components)
		passContext.partialsWithQueryPropsComputed = true
	}
	return analysis.PlanContext{
		ClientScripts:          passContext.ClientScripts,
		MainComponent:          passContext.MainComponent,
		Components:             passContext.Components,
		PartialsWithQueryProps: passContext.partialsWithQueryProps,
		Mode:                   passContext.PlanMode,
	}
}

// Planner returns the lazily constructed attribute planner for this compilation.
//
// Returns *analysis.Planner which is cached on PassContext.
func (passContext *PassContext) Planner() *analysis.Planner {
	if passContext.planner == nil {
		passContext.planner = analysis.NewPlanner(passContext.PlanContext())
	}
	return passContext.planner
}

// MainComponentScope returns the main component's hashed scope identifier, or empty when
// MainComponent is nil.
//
// Returns string which holds the main component scope ID.
func (passContext *PassContext) MainComponentScope() string {
	if passContext.MainComponent == nil {
		return ""
	}
	return passContext.MainComponent.HashedName
}

// ScopeChains lazily computes and caches the effective CSS scope chain of every node in
// Template.
//
// Returns map[*ast_domain.TemplateNode]string which maps nodes to scope chains.
// Returns error which is non-nil when template nesting exceeds ast_domain.MaxCloneDepth.
func (passContext *PassContext) ScopeChains() (map[*ast_domain.TemplateNode]string, error) {
	if passContext.HasAnalysis(AnalysisScopeChains) {
		return passContext.scopeChains, nil
	}
	chains, err := analysis.BuildScopeChains(passContext.Template, passContext.MainComponentScope(), passContext.Components)
	if err != nil {
		return nil, err
	}
	passContext.scopeChains = chains
	passContext.validMask |= AnalysisScopeChains
	return chains, nil
}

// IfChains lazily computes and caches all linked p-if/p-else-if/p-else chains in
// Template.
//
// Returns map[uint32]*midend_dto.IfChain which is keyed by ChainID.
// Returns error which is non-nil when template nesting exceeds ast_domain.MaxCloneDepth.
func (passContext *PassContext) IfChains() (map[uint32]*midend_dto.IfChain, error) {
	if passContext.HasAnalysis(AnalysisIfChains) {
		return passContext.ifChains, nil
	}
	chains, err := analysis.BuildIfChains(passContext.Template)
	if err != nil {
		return nil, err
	}
	passContext.ifChains = chains
	passContext.validMask |= AnalysisIfChains
	return chains, nil
}

// PartialPlacement lazily computes and caches conditionally guarded and loop-dependent
// partial invocation keys.
//
// Returns analysis.PartialPlacementSummary which holds both key sets.
func (passContext *PassContext) PartialPlacement() analysis.PartialPlacementSummary {
	if passContext.HasAnalysis(AnalysisPartialPlacement) {
		return passContext.partialPlacement
	}
	summary := analysis.AnalysePartialPlacement(passContext.Template, passContext.Invocations)
	passContext.partialPlacement = summary
	passContext.validMask |= AnalysisPartialPlacement
	return summary
}

// AttributePlans lazily computes and caches materialised AttributePlans for every element
// and fragment in Template.
//
// Returns map[*ast_domain.TemplateNode]*midend_dto.AttributePlan which maps nodes to
// plans.
// Returns error which is non-nil when template nesting exceeds ast_domain.MaxCloneDepth.
func (passContext *PassContext) AttributePlans() (map[*ast_domain.TemplateNode]*midend_dto.AttributePlan, error) {
	if passContext.HasAnalysis(AnalysisAttributePlans) {
		return passContext.attributePlans, nil
	}
	plans, err := passContext.Planner().BuildMaterialisedPlans(passContext.Template)
	if err != nil {
		return nil, err
	}
	passContext.attributePlans = plans
	passContext.validMask |= AnalysisAttributePlans
	return plans, nil
}
