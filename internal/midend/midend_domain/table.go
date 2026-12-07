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
	"slices"

	"piko.sh/piko/internal/midend/midend_domain/passes"
	"piko.sh/piko/internal/midend/midend_domain/streamir"
	"piko.sh/piko/internal/midend/midend_dto"
)

var (
	// targetTable records which component kinds each back-end target supports.
	targetTable = [midend_dto.TargetHTML + 1]targetEntry{
		midend_dto.TargetTree: {
			name:     "tree",
			supports: midend_dto.AllKinds,
		},
		midend_dto.TargetHTML: {
			name:     "html",
			supports: midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial),
		},
	}

	// passTable is the single canonical ordered list of midend compiler passes. Passes
	// execute linearly in table order, and a pass may require only an earlier pass.
	passTable = [...]passEntry{
		{
			id:             midend_dto.PassNormalisePartialMetadata,
			mandatory:      true,
			supportedKinds: midend_dto.AllKinds,
			targets:        TargetMaskBoth,
			requires:       nil,
			preserves:      AnalysisIfChains | AnalysisPartialPlacement,
			setting:        nil,
			count:          nil,
			run:            runNormalisePartialMetadata,
		},
		{
			id:             midend_dto.PassLowerIfChains,
			mandatory:      true,
			supportedKinds: midend_dto.AllKinds,
			targets:        TargetMaskBoth,
			requires:       nil,
			preserves:      AnalysisPartialPlacement,
			setting:        nil,
			count:          passes.CountLowerIfChains,
			run:            runLowerIfChains,
		},
		{
			id:             midend_dto.PassElideHydrationKeys,
			mandatory:      false,
			supportedKinds: midend_dto.AllKinds,
			targets:        TargetMaskBoth,
			requires:       []midend_dto.PassID{midend_dto.PassLowerIfChains},
			preserves:      AnalysisPartialPlacement,
			setting: func(policy midend_dto.Policy) midend_dto.ComponentKinds {
				return policy.ElideHydrationKeys
			},
			count: passes.CountElideHydrationKeys,
			run:   runElideHydrationKeys,
		},
		{
			id:             midend_dto.PassSpecialisePartials,
			mandatory:      false,
			supportedKinds: midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial),
			targets:        TargetMaskHTML,
			requires:       nil,
			preserves:      AnalysisPartialPlacement,
			setting: func(_ midend_dto.Policy) midend_dto.ComponentKinds {
				return midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial)
			},
			count: passes.CountSpecialisePartials,
			run:   runSpecialisePartials,
		},
		{
			id:             midend_dto.PassMaterialiseStaticAttributes,
			mandatory:      true,
			supportedKinds: midend_dto.AllKinds,
			targets:        TargetMaskBoth,
			requires:       nil,
			preserves:      AnalysisPartialPlacement,
			setting:        nil,
			count:          passes.CountMaterialise,
			run:            runMaterialiseStaticAttributes,
		},
		{
			id:             midend_dto.PassElideScopeAttributes,
			mandatory:      false,
			supportedKinds: midend_dto.AllKinds,
			targets:        TargetMaskBoth,
			requires:       []midend_dto.PassID{midend_dto.PassMaterialiseStaticAttributes},
			preserves:      AnalysisPartialPlacement,
			setting: func(policy midend_dto.Policy) midend_dto.ComponentKinds {
				return policy.ElideScopeAttributes
			},
			count: passes.CountElideScopeAttributes,
			run:   runElideScopeAttributes,
		},
		{
			id:             midend_dto.PassShortenScopes,
			mandatory:      false,
			supportedKinds: midend_dto.AllKinds,
			targets:        TargetMaskBoth,
			requires:       []midend_dto.PassID{midend_dto.PassMaterialiseStaticAttributes},
			preserves:      AnalysisPartialPlacement,
			setting: func(policy midend_dto.Policy) midend_dto.ComponentKinds {
				return policy.ShortenScopes
			},
			count: passes.CountShortenScopes,
			run:   runShortenScopes,
		},
		{
			id:             midend_dto.PassFoldClassObjects,
			mandatory:      false,
			supportedKinds: midend_dto.AllKinds,
			targets:        TargetMaskBoth,
			requires:       nil,
			preserves:      AnalysisPartialPlacement,
			setting: func(policy midend_dto.Policy) midend_dto.ComponentKinds {
				return policy.FoldClassObjects
			},
			count: passes.CountFoldClassObjects,
			run:   runFoldClassObjects,
		},
		{
			id:             midend_dto.PassFoldStyleObjects,
			mandatory:      false,
			supportedKinds: midend_dto.AllKinds,
			targets:        TargetMaskBoth,
			requires:       nil,
			preserves:      AnalysisPartialPlacement,
			setting: func(policy midend_dto.Policy) midend_dto.ComponentKinds {
				return policy.FoldStyleObjects
			},
			count: passes.CountFoldStyleObjects,
			run:   runFoldStyleObjects,
		},
		{
			id:             midend_dto.PassHoistStaticSubtrees,
			mandatory:      false,
			supportedKinds: midend_dto.AllKinds,
			targets:        TargetMaskBoth,
			requires:       nil,
			preserves:      AnalysisPartialPlacement,
			setting: func(policy midend_dto.Policy) midend_dto.ComponentKinds {
				return policy.StaticHoisting
			},
			count: passes.CountHoistStaticSubtrees,
			run:   runHoistStaticSubtrees,
		},
		{
			id:             midend_dto.PassPrerenderStaticSubtrees,
			mandatory:      false,
			supportedKinds: midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial),
			targets:        TargetMaskBoth,
			requires:       []midend_dto.PassID{midend_dto.PassHoistStaticSubtrees},
			preserves:      AnalysisPartialPlacement,
			setting: func(policy midend_dto.Policy) midend_dto.ComponentKinds {
				return policy.Prerendering
			},
			count: passes.CountPrerenderStaticSubtrees,
			run:   runPrerenderStaticSubtrees,
		},
		{
			id:             midend_dto.PassPruneTreeOffline,
			mandatory:      false,
			supportedKinds: midend_dto.KindsOf(midend_dto.ComponentEmail, midend_dto.ComponentPDF),
			targets:        TargetMaskTree,
			requires:       []midend_dto.PassID{midend_dto.PassMaterialiseStaticAttributes},
			preserves:      AnalysisPartialPlacement,
			setting: func(policy midend_dto.Policy) midend_dto.ComponentKinds {
				return policy.PruneTreeOffline
			},
			count: passes.CountPruneTreeOffline,
			run:   runPruneTreeOffline,
		},
		{
			id:             midend_dto.PassLowerStreamIR,
			mandatory:      true,
			supportedKinds: midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial),
			targets:        TargetMaskHTML,
			requires:       nil,
			preserves:      AnalysisAll,
			setting:        nil,
			count:          nil,
			run:            runLowerStreamIR,
		},
	}

	// knownPassIDs caches every canonical midend pass identifier for zero-alloc policy
	// validation lookups.
	knownPassIDs = buildKnownPassIDSet()
)

// ValidatePolicy verifies that policy selects only supported targets, names only known
// optional passes in DisabledPasses, enables each optional pass only for supported
// component kinds, and satisfies every pass dependency edge.
//
// Takes policy (midend_dto.Policy) which configures compilation.
//
// Returns error which wraps ErrTargetUnsupported, ErrUnknownPass,
// ErrMandatoryPassDisabled, ErrPassUnsupported or ErrPassRequirement.
func ValidatePolicy(policy midend_dto.Policy) error {
	if err := validateTargetSelection(policy.Targets); err != nil {
		return err
	}
	if err := validateDisabledPasses(policy.DisabledPasses); err != nil {
		return err
	}
	for index := range passTable {
		if err := validatePassPolicy(&passTable[index], policy); err != nil {
			return err
		}
	}
	return nil
}

// PassTable returns a read-only copy of the canonical midend pass table metadata in
// execution order.
//
// Returns []PassMeta which lists every pass registered in the compiler.
func PassTable() []PassMeta {
	metas := make([]PassMeta, len(passTable))
	for index := range passTable {
		entry := &passTable[index]
		metas[index] = PassMeta{
			ID:             entry.id,
			Requires:       slices.Clone(entry.requires),
			Preserves:      entry.preserves,
			SupportedKinds: entry.supportedKinds,
			Targets:        entry.targets,
			Mandatory:      entry.mandatory,
		}
	}
	return metas
}

// SupportedPassKinds returns the component kinds a pass supports, or NoKinds when id is
// not registered in the pass table.
//
// Takes id (midend_dto.PassID) which is the pass identifier to query.
//
// Returns midend_dto.ComponentKinds which holds supported kinds.
func SupportedPassKinds(id midend_dto.PassID) midend_dto.ComponentKinds {
	entry, ok := findPassEntry(id)
	if !ok {
		return midend_dto.NoKinds
	}
	return entry.supportedKinds
}

// SupportedTargetKinds returns the component kinds supported by target, or NoKinds for an
// unknown target.
//
// Takes target (midend_dto.Target) which is the back-end target to query.
//
// Returns midend_dto.ComponentKinds which holds supported kinds.
func SupportedTargetKinds(target midend_dto.Target) midend_dto.ComponentKinds {
	if int(target) >= len(targetTable) {
		return midend_dto.NoKinds
	}
	return targetTable[target].supports
}

// validatePassPolicy checks kind support and prerequisite pass edges for one table row.
//
// Takes entry (*passEntry) which is the pass row to check.
// Takes policy (midend_dto.Policy) which configures pass selection.
//
// Returns error which wraps ErrPassUnsupported or ErrPassRequirement.
func validatePassPolicy(entry *passEntry, policy midend_dto.Policy) error {
	if entry.mandatory {
		return nil
	}
	enabledKinds := effectivePassKinds(entry, policy)
	if unsupported := enabledKinds.Without(entry.supportedKinds); unsupported != midend_dto.NoKinds {
		return fmt.Errorf("%s for %s: %w", entry.id, unsupported, ErrPassUnsupported)
	}
	for _, requiredID := range entry.requires {
		requiredEntry, ok := findPassEntry(requiredID)
		if !ok || requiredEntry.mandatory {
			continue
		}
		requiredKinds := effectivePassKinds(requiredEntry, policy)
		if missing := enabledKinds.Without(requiredKinds); missing != midend_dto.NoKinds {
			return fmt.Errorf("%s requires %s for %s: %w", entry.id, requiredEntry.id, missing, ErrPassRequirement)
		}
	}
	return nil
}

// validateTargetSelection checks that every component kind chooses a known target
// supporting that kind.
//
// Takes selection (midend_dto.TargetSelection) which holds per-kind targets.
//
// Returns error which wraps ErrTargetUnsupported on any invalid target choice.
func validateTargetSelection(selection midend_dto.TargetSelection) error {
	for target := range midend_dto.Target(len(targetTable)) {
		if unsupported := selection.KindsUsing(target).Without(targetTable[target].supports); unsupported != midend_dto.NoKinds {
			return fmt.Errorf("%s target for %s: %w", targetTable[target].name, unsupported, ErrTargetUnsupported)
		}
	}
	for kind := midend_dto.ComponentPage; kind <= midend_dto.ComponentPDF; kind++ {
		if int(selection.For(kind)) >= len(targetTable) {
			return fmt.Errorf("unknown target %d for %s: %w", selection.For(kind), kind, ErrTargetUnsupported)
		}
	}
	return nil
}

// validateDisabledPasses checks that every entry in disabled names a known optional pass.
//
// Takes disabled (midend_dto.DisabledPasses) which lists disabled pass IDs.
//
// Returns error which wraps ErrUnknownPass or ErrMandatoryPassDisabled.
func validateDisabledPasses(disabled midend_dto.DisabledPasses) error {
	for _, id := range disabled {
		if id == "" {
			continue
		}
		entry, ok := findPassEntry(id)
		if !ok {
			if isKnownUnregisteredPassID(id) {
				continue
			}
			return fmt.Errorf("pass %q: %w", id, ErrUnknownPass)
		}
		if entry.mandatory {
			return fmt.Errorf("pass %q: %w", id, ErrMandatoryPassDisabled)
		}
	}
	return nil
}

// isKnownUnregisteredPassID checks the identifier against the canonical pass list.
//
// Takes id (midend_dto.PassID) which is the pass identifier to check.
//
// Returns bool which reports whether AllPassIDs includes the identifier.
func isKnownUnregisteredPassID(id midend_dto.PassID) bool {
	_, ok := knownPassIDs[id]
	return ok
}

// buildKnownPassIDSet builds the lookup map of all canonical midend pass IDs.
//
// Returns map[midend_dto.PassID]struct{} which contains every ID in AllPassIDs.
func buildKnownPassIDSet() map[midend_dto.PassID]struct{} {
	ids := midend_dto.AllPassIDs()
	set := make(map[midend_dto.PassID]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	return set
}

// findPassEntry locates a pass row by identifier in passTable.
//
// Takes id (midend_dto.PassID) which is the identifier to find.
//
// Returns *passEntry which identifies the matching pass.
// Returns bool which reports whether the pass was found.
func findPassEntry(id midend_dto.PassID) (*passEntry, bool) {
	for index := range passTable {
		if passTable[index].id == id {
			return &passTable[index], true
		}
	}
	return nil, false
}

// effectivePassKinds returns the kinds on which an optional pass runs after applying
// policy.DisabledPasses.
//
// Takes entry (*passEntry) which is an optional pass row.
// Takes policy (midend_dto.Policy) which configures pass selection.
//
// Returns midend_dto.ComponentKinds which holds the effective kinds.
func effectivePassKinds(entry *passEntry, policy midend_dto.Policy) midend_dto.ComponentKinds {
	if policy.IsPassDisabled(entry.id) {
		return midend_dto.NoKinds
	}
	return entry.setting(policy)
}

// passRunsFor reports whether entry should execute for kind and target under policy.
//
// Takes entry (*passEntry) which is the pass row.
// Takes policy (midend_dto.Policy) which configures pass selection.
// Takes kind (midend_dto.ComponentKind) which is the compiled component kind.
// Takes target (midend_dto.Target) which is the effective back-end target.
//
// Returns bool which is true when the pass should run.
func passRunsFor(
	entry *passEntry,
	policy midend_dto.Policy,
	kind midend_dto.ComponentKind,
	target midend_dto.Target,
) bool {
	if !entry.targets.Allows(target) {
		return false
	}
	if entry.mandatory {
		return entry.supportedKinds.Has(kind)
	}
	return effectivePassKinds(entry, policy).Has(kind)
}

// runNormalisePartialMetadata executes PassNormalisePartialMetadata.
//
// Takes passContext (*PassContext) which holds template and component facts.
//
// Returns passes.PassOutcome which summarises the rewrites.
// Returns error which reports a pass failure.
func runNormalisePartialMetadata(_ context.Context, _ CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error) {
	return passes.NormalisePartialMetadata(passContext.Template, passContext.MainComponent, passContext.Components, passContext.Remarks)
}

// runLowerIfChains executes PassLowerIfChains.
//
// Takes passContext (*PassContext) which holds template and slabs.
//
// Returns passes.PassOutcome which summarises the rewrites.
// Returns error which reports a pass failure.
func runLowerIfChains(_ context.Context, _ CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error) {
	return passes.LowerIfChains(passContext.Template, passContext.Slabs, passContext.Remarks)
}

// runElideHydrationKeys executes PassElideHydrationKeys.
//
// Takes passContext (*PassContext) which holds template and slabs.
//
// Returns passes.PassOutcome which summarises the rewrites.
// Returns error which reports a pass failure.
func runElideHydrationKeys(_ context.Context, _ CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error) {
	outcome, err := passes.ElideHydrationKeysWithOptions(passContext.Template, passContext.Slabs, passes.ElideHydrationKeysOptions{
		Kind:                passContext.Kind,
		ClientRuntimeActive: passContext.ClientRuntimeActive,
	}, passContext.Remarks)
	if err != nil {
		return passes.PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
	}
	return outcome, nil
}

// runSpecialisePartials executes PassSpecialisePartials on TargetHTML builds.
//
// Takes passContext (*PassContext) which holds template, invocations, components and
// slabs.
//
// Returns passes.PassOutcome which summarises the rewrites.
// Returns error which reports a pass failure.
func runSpecialisePartials(_ context.Context, _ CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error) {
	return passes.SpecialisePartials(
		passContext.Template,
		passContext.Slabs,
		passContext.Invocations,
		passContext.Components,
		passContext.Remarks,
	)
}

// runElideScopeAttributes executes PassElideScopeAttributes.
//
// Takes passContext (*PassContext) which holds the component and its writable template.
//
// Returns passes.PassOutcome which summarises the rewrites.
// Returns error which reports a pass failure.
func runElideScopeAttributes(_ context.Context, _ CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error) {
	outcome, err := passes.ElideScopeAttributes(passContext.Template, passContext.Slabs, passes.ElideScopeOptions{
		ScopedCSS:           passContext.ScopedCSS,
		MainScopeID:         passContext.MainComponentScope(),
		ClientRuntimeActive: passContext.ClientRuntimeActive,
	}, passContext.Remarks)
	if err != nil {
		return passes.PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
	}
	return outcome, nil
}

// runShortenScopes shortens the component's scope identifiers.
//
// Takes passContext (*PassContext) which holds the component and its writable template.
//
// Returns passes.PassOutcome which summarises the rewrites.
// Returns error which reports a pass failure.
func runShortenScopes(_ context.Context, _ CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error) {
	outcome, err := passes.ShortenScopes(passContext.Template, passContext.Slabs, passContext.ScopeTable, passContext.Components, passContext.Remarks)
	if err != nil {
		return passes.PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
	}
	return outcome, nil
}

// runPruneTreeOffline executes PassPruneTreeOffline for Email and PDF trees.
//
// Takes passContext (*PassContext) which holds the component and its writable template.
//
// Returns passes.PassOutcome which summarises the rewrites.
// Returns error which reports a pass failure.
func runPruneTreeOffline(_ context.Context, _ CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error) {
	return passes.PruneTreeOffline(passContext.Template, passContext.Slabs, passContext.Remarks)
}

// runMaterialiseStaticAttributes executes PassMaterialiseStaticAttributes.
//
// Takes passContext (*PassContext) which holds template, slabs and plan context.
//
// Returns passes.PassOutcome which summarises the rewrites.
// Returns error which reports a pass failure.
func runMaterialiseStaticAttributes(_ context.Context, _ CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error) {
	return passes.MaterialiseStaticAttributes(passContext.Template, passContext.Slabs, passContext.PlanContext(), passContext.Remarks)
}

// runFoldClassObjects executes PassFoldClassObjects.
//
// Takes passContext (*PassContext) which holds template and slabs.
//
// Returns passes.PassOutcome which summarises the rewrites.
// Returns error which reports a pass failure.
func runFoldClassObjects(_ context.Context, _ CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error) {
	return passes.FoldClassObjects(passContext.Template, passContext.Slabs, passContext.Remarks)
}

// runFoldStyleObjects executes PassFoldStyleObjects.
//
// Takes passContext (*PassContext) which holds template and slabs.
//
// Returns passes.PassOutcome which summarises the rewrites.
// Returns error which reports a pass failure.
func runFoldStyleObjects(_ context.Context, _ CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error) {
	return passes.FoldStyleObjects(passContext.Template, passContext.Slabs, passContext.Remarks)
}

// runHoistStaticSubtrees executes PassHoistStaticSubtrees.
//
// Takes passContext (*PassContext) which holds template and slabs.
//
// Returns passes.PassOutcome which summarises the rewrites.
// Returns error which reports a pass failure.
func runHoistStaticSubtrees(_ context.Context, _ CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error) {
	return passes.HoistStaticSubtrees(passContext.Template, passContext.Slabs, passContext.Remarks)
}

// runPrerenderStaticSubtrees executes PassPrerenderStaticSubtrees.
//
// Takes dependencies (CompilerDependencies) which supplies the StaticRenderer port.
// Takes passContext (*PassContext) which holds template, slabs and plan context.
//
// Returns passes.PassOutcome which summarises the rewrites.
// Returns error which reports a pass failure.
func runPrerenderStaticSubtrees(ctx context.Context, dependencies CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error) {
	return passes.PrerenderStaticSubtrees(
		ctx,
		passContext.Template,
		passContext.Slabs,
		passContext.PlanContext(),
		dependencies.StaticRenderer,
		passContext.Policy.StripHTMLComments,
		passContext.Remarks,
	)
}

// runLowerStreamIR lowers the compiled template to a StreamProgram using the built-in
// streamir.Lower implementation for TargetHTML builds.
//
// Takes passContext (*PassContext) which holds the compiled AST and lazy analyses.
//
// Returns passes.PassOutcome which summarises the rewrites.
// Returns error which reports a pass failure.
func runLowerStreamIR(ctx context.Context, _ CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error) {
	program, err := lowerStreamDefault(ctx, passContext)
	if err != nil {
		return passes.PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
	}
	passContext.Stream = program
	opCount := 0
	if program != nil {
		opCount = len(program.Ops)
	}
	return passes.PassOutcome{
		Rewrites: opCount,
		Refused:  0,
		Changed:  false,
	}, nil
}

// lowerStreamDefault runs the built-in streamir.Lower pass using analyses cached lazily
// on passContext.
//
// Takes passContext (*PassContext) which holds the compiled AST and component facts.
//
// Returns *midend_dto.StreamProgram which holds the lowered operations.
// Returns error which reports a lowering failure.
func lowerStreamDefault(ctx context.Context, passContext *PassContext) (*midend_dto.StreamProgram, error) {
	attributePlans, err := passContext.AttributePlans()
	if err != nil {
		return nil, err
	}
	ifChains, err := passContext.IfChains()
	if err != nil {
		return nil, err
	}
	return streamir.Lower(ctx, streamir.LowerInput{
		Template:         passContext.Template,
		AttributePlans:   attributePlans,
		IfChains:         ifChains,
		MainComponent:    passContext.MainComponent,
		Components:       passContext.Components,
		SVGCatalogue:     passContext.SVGCatalogue,
		Remarks:          passContext.Remarks,
		PartialPlacement: passContext.PartialPlacement(),
		ClientScripts:    passContext.ClientScripts,
		Invocations:      passContext.Invocations,
		Policy:           passContext.Policy,
		MaxOps:           0,
		I18nEnabled:      passContext.I18nEnabled,
	})
}
