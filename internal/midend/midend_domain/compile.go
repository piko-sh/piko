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
	"context"
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_domain/passes"
	"piko.sh/piko/internal/midend/midend_domain/verify"
	"piko.sh/piko/internal/midend/midend_dto"
)

// Compile executes the canonical linear midend pass pipeline for one component. It
// preserves request.Template read-only via copy-on-write slabs, caches analyses lazily on
// PassContext and optionally verifies all tree and stream invariants.
//
// Takes dependencies (CompilerDependencies) which supplies narrow driven ports.
// Takes request (midend_dto.CompileRequest) which holds frozen inputs and policy.
//
// Returns *midend_dto.CompileResult which holds TreeUnit, optional StreamProgram, pass
// reports and opt-in remarks.
// Returns error which is non-nil when compilation is cancelled, policy or inputs are
// invalid, a pass fails or verification detects a broken invariant.
func Compile(
	ctx context.Context,
	dependencies CompilerDependencies,
	request midend_dto.CompileRequest,
) (*midend_dto.CompileResult, error) {
	if cause := context.Cause(ctx); cause != nil {
		return nil, fmt.Errorf("midend compilation cut short before copy: %w", cause)
	}
	if request.MainComponent == nil {
		return nil, ErrNoMainComponent
	}
	if err := ValidatePolicy(request.Policy); err != nil {
		return nil, err
	}

	requestedTarget := request.Policy.TargetFor(request.Kind)
	effectiveTarget, verdict := resolveTargetAndVerdict(requestedTarget, request.MainComponent)

	if err := validateDependenciesForRun(dependencies, request.Policy, request.Kind, effectiveTarget); err != nil {
		return nil, err
	}

	var inputSnapshot *verify.TreeSnapshot
	if request.Policy.VerifyAfterPasses && request.Template != nil {
		var snapshotErr error
		inputSnapshot, snapshotErr = verify.CaptureTreeSnapshot(request.Template)
		if snapshotErr != nil {
			return nil, fmt.Errorf("capturing input snapshot of %s: %w", request.MainComponent.HashedName, snapshotErr)
		}
	}

	clonedTemplate, err := request.Template.Clone()
	if err != nil {
		return nil, fmt.Errorf("compiling %s: %w", request.MainComponent.HashedName, err)
	}
	svgCatalogue := resolveSVGCatalogue(dependencies, request.SVGCatalogue)
	passContext := NewPassContext(clonedTemplate, request, effectiveTarget, svgCatalogue, analysis.PlanModeCompiled)

	if verdict == midend_dto.VerdictTreeCachePolicy && passContext.Remarks.Enabled() {
		passContext.Remarks.Add(midend_dto.Remark{
			Pass:       midend_dto.PassLowerStreamIR,
			Code:       "cache-policy-tree-fallback",
			SourcePath: "",
			Detail:     "kept component on TargetTree because it declares a cache policy",
			Line:       0,
			Column:     0,
			Kind:       midend_dto.RemarkSkipped,
		})
	}

	if clonedTemplate == nil {
		return buildEmptyResult(passContext, requestedTarget, verdict), nil
	}

	reports, err := runPassTable(ctx, dependencies, passContext)
	if err != nil {
		return nil, err
	}

	return finaliseResult(passContext, inputSnapshot, request.Template, requestedTarget, verdict, reports)
}

// PreparePreview prepares an annotated template for the in-browser WASM playground. It
// runs only partial metadata normalisation, conditional chain linking and preview-mode
// static attribute materialisation using disabled static renderer and SVG catalogue
// ports.
//
// Takes request (midend_dto.PreviewRequest) which holds the preview template and
// component facts.
//
// Returns *midend_dto.CompileResult which holds the preview TreeUnit and reports.
// Returns error which is non-nil when preparation is cancelled, MainComponent is nil, a
// pass fails or verification detects a broken invariant.
func PreparePreview(ctx context.Context, request midend_dto.PreviewRequest) (*midend_dto.CompileResult, error) {
	if cause := context.Cause(ctx); cause != nil {
		return nil, fmt.Errorf("midend preview preparation cut short before copy: %w", cause)
	}
	if request.MainComponent == nil {
		return nil, ErrNoMainComponent
	}

	compileRequest := previewCompileRequest(request)

	var inputSnapshot *verify.TreeSnapshot
	if request.VerifyAfterPasses && request.Template != nil {
		var snapshotErr error
		inputSnapshot, snapshotErr = verify.CaptureTreeSnapshot(request.Template)
		if snapshotErr != nil {
			return nil, fmt.Errorf("capturing preview snapshot of %s: %w", request.MainComponent.HashedName, snapshotErr)
		}
	}

	clonedTemplate, err := request.Template.Clone()
	if err != nil {
		return nil, fmt.Errorf("compiling preview of %s: %w", request.MainComponent.HashedName, err)
	}
	passContext := NewPassContext(clonedTemplate, compileRequest, midend_dto.TargetTree, nil, analysis.PlanModePreview)
	if clonedTemplate == nil {
		return buildEmptyResult(passContext, midend_dto.TargetTree, midend_dto.VerdictTree), nil
	}

	dependencies := CompilerDependencies{
		StaticRenderer: DisabledStaticRenderer(),
		SVGCatalogue:   DisabledSVGCatalogue(),
	}
	reports, err := runPassTable(ctx, dependencies, passContext)
	if err != nil {
		return nil, err
	}

	return finaliseResult(passContext, inputSnapshot, request.Template, midend_dto.TargetTree, midend_dto.VerdictTree, reports)
}

// previewCompileRequest translates a PreviewRequest into an internal CompileRequest with
// all optional rewrite passes turned off.
//
// Takes request (midend_dto.PreviewRequest) which holds the preview inputs.
//
// Returns midend_dto.CompileRequest which is configured for preview preparation.
func previewCompileRequest(request midend_dto.PreviewRequest) midend_dto.CompileRequest {
	kind := request.Kind
	if kind == 0 {
		if request.MainComponent.IsPage {
			kind = midend_dto.ComponentPage
		} else {
			kind = midend_dto.ComponentPartial
		}
	}
	return midend_dto.CompileRequest{
		Template:      request.Template,
		MainComponent: request.MainComponent,
		Components:    request.Components,
		SVGCatalogue:  nil,
		ScopeTable:    nil,
		ScopedCSS:     annotator_dto.ScopedCSSSummary{StyledScopeIDs: nil, SelectorFilters: nil},
		ClientScripts: request.ClientScripts,
		Invocations:   nil,
		Policy: midend_dto.Policy{
			DisabledPasses:       nil,
			MaxRemarks:           0,
			Targets:              midend_dto.TargetSelection{},
			StaticHoisting:       midend_dto.NoKinds,
			Prerendering:         midend_dto.NoKinds,
			FoldClassObjects:     midend_dto.NoKinds,
			FoldStyleObjects:     midend_dto.NoKinds,
			ElideHydrationKeys:   midend_dto.NoKinds,
			ElideScopeAttributes: midend_dto.NoKinds,
			ShortenScopes:        midend_dto.NoKinds,
			PruneTreeOffline:     midend_dto.NoKinds,
			StripHTMLComments:    request.StripHTMLComments,
			CollectRemarks:       request.CollectRemarks,
			VerifyAfterPasses:    request.VerifyAfterPasses,
		},
		Kind:                kind,
		ClientRuntimeActive: true,
		I18nEnabled:         false,
	}
}

// resolveTargetAndVerdict determines the effective compilation target and verdict,
// keeping TargetHTML components that declare a cache policy on TargetTree.
//
// Takes requested (midend_dto.Target) which is the policy-requested target.
// Takes component (*annotator_dto.VirtualComponent) which is the compiled component.
//
// Returns midend_dto.Target which holds the effective back-end target.
// Returns midend_dto.ComponentVerdict which describes the chosen output shape.
func resolveTargetAndVerdict(
	requested midend_dto.Target,
	component *annotator_dto.VirtualComponent,
) (midend_dto.Target, midend_dto.ComponentVerdict) {
	if requested != midend_dto.TargetHTML {
		return midend_dto.TargetTree, midend_dto.VerdictTree
	}
	if analysis.DeclaresCachePolicy(component) {
		return midend_dto.TargetTree, midend_dto.VerdictTreeCachePolicy
	}
	return midend_dto.TargetHTML, midend_dto.VerdictHTML
}

// validateDependenciesForRun verifies that every driven port required by the active
// passes is present and enabled.
//
// Takes dependencies (CompilerDependencies) which holds the driven ports.
// Takes policy (midend_dto.Policy) which configures active passes.
// Takes kind (midend_dto.ComponentKind) which is the compiled component kind.
// Takes target (midend_dto.Target) which is the effective back-end target.
//
// Returns error which is non-nil when a required driven port is missing or disabled.
func validateDependenciesForRun(
	dependencies CompilerDependencies,
	policy midend_dto.Policy,
	kind midend_dto.ComponentKind,
	target midend_dto.Target,
) error {
	prerenderEntry, ok := findPassEntry(midend_dto.PassPrerenderStaticSubtrees)
	if ok && passRunsFor(prerenderEntry, policy, kind, target) {
		if dependencies.StaticRenderer == nil {
			return ErrMissingStaticRenderer
		}
		if !dependencies.StaticRenderer.IsEnabled() {
			return fmt.Errorf("%w: %w", ErrMissingStaticRenderer, ErrStaticRendererDisabled)
		}
	}
	return nil
}

// resolveSVGCatalogue selects the explicit request snapshot when provided, otherwise
// reading the SVGCataloguePort when enabled.
//
// Takes dependencies (CompilerDependencies) which holds SVGCataloguePort.
// Takes requestSnapshot (*midend_dto.SVGCatalogueSnapshot) which overrides the port when
// non-nil.
//
// Returns *midend_dto.SVGCatalogueSnapshot which is nil when disabled.
func resolveSVGCatalogue(dependencies CompilerDependencies, requestSnapshot *midend_dto.SVGCatalogueSnapshot) *midend_dto.SVGCatalogueSnapshot {
	if requestSnapshot != nil {
		return requestSnapshot
	}
	if dependencies.SVGCatalogue != nil && dependencies.SVGCatalogue.IsEnabled() {
		return dependencies.SVGCatalogue.Snapshot()
	}
	return nil
}

// runPassTable executes every pass in passTable linearly, sizing slabs lazily at the
// first slab-backed pass and invalidating only affected cached analyses.
//
// Takes dependencies (CompilerDependencies) which supplies driven ports.
// Takes passContext (*PassContext) which carries mutable template and lazy caches.
//
// Returns []midend_dto.PassReport which lists pass outcomes in table order.
// Returns error which is non-nil when execution is cancelled or any pass fails.
func runPassTable(ctx context.Context, dependencies CompilerDependencies, passContext *PassContext) ([]midend_dto.PassReport, error) {
	reports := make([]midend_dto.PassReport, len(passTable))
	for index := range passTable {
		entry := &passTable[index]
		if !passRunsFor(entry, passContext.Policy, passContext.Kind, passContext.Target) {
			reports[index] = midend_dto.PassReport{
				Pass:     entry.id,
				Rewrites: 0,
				Refused:  0,
				Ran:      false,
				Changed:  false,
				Skipped:  true,
			}
			continue
		}
		if passContext.Slabs == nil && entry.count != nil {
			if err := sizeSlabs(passContext, index); err != nil {
				return nil, fmt.Errorf("sizing the copies of %s: %w", passContext.MainComponentScope(), err)
			}
		}
		if cause := context.Cause(ctx); cause != nil {
			return nil, fmt.Errorf("midend compilation cut short before %s: %w", entry.id, cause)
		}
		outcome, err := entry.run(ctx, dependencies, passContext)
		if err != nil {
			return nil, fmt.Errorf("%s of %s: %w", entry.id, passContext.MainComponentScope(), err)
		}
		if outcome.Changed {
			passContext.Invalidate(entry.preserves)
		}
		reports[index] = midend_dto.PassReport{
			Pass:     entry.id,
			Rewrites: outcome.Rewrites,
			Refused:  outcome.Refused,
			Ran:      true,
			Changed:  outcome.Changed,
			Skipped:  false,
		}
	}
	return reports, nil
}

// sizeSlabs computes copy bounds for every remaining pass to run from startIndex onward
// and allocates PassContext.Slabs once.
//
// Takes passContext (*PassContext) which receives the allocated Slabs.
// Takes startIndex (int) which is the first table row that uses Slabs.
//
// Returns error which is non-nil when template nesting exceeds ast_domain.MaxCloneDepth.
func sizeSlabs(passContext *PassContext, startIndex int) error {
	bounds := passes.SlabBounds{
		Nodes:       0,
		Children:    0,
		Attributes:  0,
		Annotations: 0,
	}
	for index := startIndex; index < len(passTable); index++ {
		entry := &passTable[index]
		if entry.count == nil || !passRunsFor(entry, passContext.Policy, passContext.Kind, passContext.Target) {
			continue
		}
		for _, root := range passContext.Template.RootNodes {
			if err := entry.count(&bounds, root); err != nil {
				return err
			}
		}
	}
	passContext.Slabs = NewSlabs(bounds)
	return nil
}

// buildEmptyResult returns a well-formed CompileResult when request.Template is nil.
//
// Takes passContext (*PassContext) which holds metadata and remarks.
// Takes requestedTarget (midend_dto.Target) which is the requested target.
// Takes verdict (midend_dto.ComponentVerdict) which is the chosen verdict.
//
// Returns *midend_dto.CompileResult which has a nil template and empty statistics.
func buildEmptyResult(
	passContext *PassContext,
	requestedTarget midend_dto.Target,
	verdict midend_dto.ComponentVerdict,
) *midend_dto.CompileResult {
	return &midend_dto.CompileResult{
		Tree: &midend_dto.TreeUnit{
			Template:       nil,
			AttributePlans: nil,
			IfChains:       nil,
		},
		Stream:         nil,
		SchemaVersion:  midend_dto.SchemaVersion,
		PassReports:    nil,
		Remarks:        passContext.Remarks.Remarks(),
		Stats:          midend_dto.LoweringStats{},
		RemarksDropped: passContext.Remarks.Dropped(),
		Target:         requestedTarget,
		Verdict:        verdict,
	}
}

// finaliseResult populates TreeUnit and Stats, and runs structural verification
// when VerifyAfterPasses is enabled.
//
// Takes passContext (*PassContext) which holds compiled outputs and caches.
// Takes inputSnapshot (*verify.TreeSnapshot) which checks input immutability.
// Takes originalInput (*ast_domain.TemplateAST) which is the frozen input tree.
// Takes requestedTarget (midend_dto.Target) which is the requested target.
// Takes verdict (midend_dto.ComponentVerdict) which is the effective verdict.
// Takes reports ([]midend_dto.PassReport) which summarises executed passes.
//
// Returns *midend_dto.CompileResult which holds the compiled component.
// Returns error which reports an analysis or verification failure.
func finaliseResult(
	passContext *PassContext,
	inputSnapshot *verify.TreeSnapshot,
	originalInput *ast_domain.TemplateAST,
	requestedTarget midend_dto.Target,
	verdict midend_dto.ComponentVerdict,
	reports []midend_dto.PassReport,
) (*midend_dto.CompileResult, error) {
	ifChains, err := passContext.IfChains()
	if err != nil {
		return nil, fmt.Errorf("collecting conditional chains of %s: %w", passContext.MainComponentScope(), err)
	}
	attributePlans, err := passContext.AttributePlans()
	if err != nil {
		return nil, fmt.Errorf("collecting attribute plans of %s: %w", passContext.MainComponentScope(), err)
	}

	treeUnit := &midend_dto.TreeUnit{
		Template:       passContext.Template,
		AttributePlans: attributePlans,
		IfChains:       ifChains,
	}

	result := &midend_dto.CompileResult{
		Tree:           treeUnit,
		Stream:         passContext.Stream,
		SchemaVersion:  midend_dto.SchemaVersion,
		PassReports:    reports,
		Remarks:        passContext.Remarks.Remarks(),
		Stats:          buildLoweringStats(passContext.Template, passContext.Stream),
		RemarksDropped: passContext.Remarks.Dropped(),
		Target:         requestedTarget,
		Verdict:        verdict,
	}

	if passContext.Policy.VerifyAfterPasses {
		if verifyErr := inputSnapshot.VerifyUnchanged(originalInput); verifyErr != nil {
			return nil, fmt.Errorf("verifying input immutability of %s: %w", passContext.MainComponentScope(), verifyErr)
		}
		if verifyErr := verify.VerifyTree(treeUnit); verifyErr != nil {
			return nil, fmt.Errorf("verifying tree unit of %s: %w", passContext.MainComponentScope(), verifyErr)
		}
		if passContext.Stream != nil {
			if verifyErr := verify.VerifyStream(passContext.Stream); verifyErr != nil {
				return nil, fmt.Errorf("verifying stream program of %s: %w", passContext.MainComponentScope(), verifyErr)
			}
		}
	}

	return result, nil
}

// buildLoweringStats computes LoweringStats from a lowered StreamProgram.
//
// Takes template (*ast_domain.TemplateAST) which is the template the program was lowered
// from.
// Takes program (*midend_dto.StreamProgram) which may be nil for TargetTree.
//
// Returns midend_dto.LoweringStats which summarises nodes, holes and static bytes.
func buildLoweringStats(template *ast_domain.TemplateAST, program *midend_dto.StreamProgram) midend_dto.LoweringStats {
	if program == nil {
		return midend_dto.LoweringStats{
			LoweredNodes:    0,
			HoleCount:       0,
			HoleNodes:       0,
			StaticBytes:     0,
			StaticSVGCount:  0,
			DynamicSVGCount: 0,
		}
	}
	holeRoots := treeHoleRoots(program)
	loweredNodes, holeNodes := countNodesByOutput(template.RootNodes, holeRoots, false)
	return midend_dto.LoweringStats{
		LoweredNodes:    loweredNodes,
		HoleCount:       program.HoleCount,
		HoleNodes:       holeNodes,
		StaticBytes:     len(program.StaticText),
		StaticSVGCount:  len(program.StaticSVGSymbols),
		DynamicSVGCount: len(program.DynamicSVGRefs),
	}
}

// treeHoleRoots collects the template nodes the program leaves to the tree path.
//
// Takes program (*midend_dto.StreamProgram) which is the lowered program.
//
// Returns map[*ast_domain.TemplateNode]struct{} which holds the root node of each hole.
func treeHoleRoots(program *midend_dto.StreamProgram) map[*ast_domain.TemplateNode]struct{} {
	roots := make(map[*ast_domain.TemplateNode]struct{}, program.HoleCount)
	for index := range program.Ops {
		operation := &program.Ops[index]
		isHole := operation.Kind == midend_dto.OpTreeHole || operation.Kind == midend_dto.OpContentSlot
		if isHole && operation.Node != nil {
			roots[operation.Node] = struct{}{}
		}
	}
	return roots
}

// countNodesByOutput counts the nodes written by the compiled body and the nodes left to
// tree holes.
//
// The template has already passed the midend's nesting check, so recursion is bounded by
// ast_domain.MaxCloneDepth.
//
// Takes nodes ([]*ast_domain.TemplateNode) which is the sibling list to count.
// Takes holeRoots (map[*ast_domain.TemplateNode]struct{}) which holds each hole's root.
// Takes insideHole (bool) which reports whether an ancestor is a hole root.
//
// Returns loweredNodes (int) which counts nodes outside every hole.
// Returns holeNodes (int) which counts hole roots and their descendants.
func countNodesByOutput(
	nodes []*ast_domain.TemplateNode,
	holeRoots map[*ast_domain.TemplateNode]struct{},
	insideHole bool,
) (loweredNodes, holeNodes int) {
	for _, node := range nodes {
		if node == nil {
			continue
		}
		_, isHoleRoot := holeRoots[node]
		inHole := insideHole || isHoleRoot
		if inHole {
			holeNodes++
		} else {
			loweredNodes++
		}
		childLowered, childHole := countNodesByOutput(node.Children, holeRoots, inHole)
		loweredNodes += childLowered
		holeNodes += childHole
	}
	return loweredNodes, holeNodes
}
