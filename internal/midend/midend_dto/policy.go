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

package midend_dto

import (
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// PassID is the stable kebab-case identifier of one midend pass.
type PassID string

const (
	// PassNormalisePartialMetadata normalises partial, partial_name and partial_src
	// attributes on partial roots.
	PassNormalisePartialMetadata PassID = "normalise-partial-metadata"

	// PassLowerIfChains links p-if, p-else-if and p-else chains using an explicit ChainID so
	// chains do not depend on p-key.
	PassLowerIfChains PassID = "lower-if-chains"

	// PassShortenScopes replaces hashed scope identifiers with short deterministic scope
	// tokens.
	PassShortenScopes PassID = "shorten-scopes"

	// PassElideHydrationKeys removes p-key attributes that no client runtime needs for
	// hydration or DOM morphing.
	PassElideHydrationKeys PassID = "elide-hydration-keys"

	// PassElideScopeAttributes removes redundant partial scope tokens from elements that do
	// not need them for styling or client behaviour.
	PassElideScopeAttributes PassID = "elide-scope-attributes"

	// PassMaterialiseStaticAttributes bakes canonical static attributes and escaped text
	// into the template copy.
	PassMaterialiseStaticAttributes PassID = "materialise-static-attributes"

	// PassFoldClassObjects folds p-class object literals into ClassParts.
	PassFoldClassObjects PassID = "fold-class-objects"

	// PassFoldStyleObjects folds p-style object literals into sorted StyleDeclarations.
	PassFoldStyleObjects PassID = "fold-style-objects"

	// PassHoistStaticSubtrees marks request-independent subtrees for package-level hoisting.
	PassHoistStaticSubtrees PassID = "hoist-static-subtrees"

	// PassPrerenderStaticSubtrees renders context-free hoisted subtrees to static HTML bytes
	// at build time.
	PassPrerenderStaticSubtrees PassID = "prerender-static-subtrees"

	// PassPruneTreeOffline strips client-only directives and metadata from email and PDF
	// templates.
	PassPruneTreeOffline PassID = "prune-tree-offline"

	// PassLowerStreamIR lowers a web template into a flat StreamProgram.
	PassLowerStreamIR PassID = "lower-stream-ir"

	// PassOptimiseSVGRegistration merges, deduplicates and moves up static SVG sprite symbol
	// registrations on StreamProgram.
	PassOptimiseSVGRegistration PassID = "optimise-svg-registration"

	// PassDeduplicateStreamExpressions reuses repeated pure expressions and p-key formatting
	// inside StreamProgram loops using stack buffers.
	PassDeduplicateStreamExpressions PassID = "deduplicate-stream-expressions"

	// PassHoistLoopInvariants moves pure expressions and pure partial calls that do not
	// change across iterations out of StreamProgram loops behind a non-empty check.
	PassHoistLoopInvariants PassID = "hoist-loop-invariants"

	// PassEliminateDeadStreamCode folds constant conditional branches at build time and
	// removes unused local bindings and unused pure partial calls.
	PassEliminateDeadStreamCode PassID = "eliminate-dead-stream-code"

	// PassElideStreamEscapes skips runtime HTML escaping on expressions proven to hold no
	// special HTML characters such as <, >, & and quotes, and folds static string literals
	// into OpLiteral instructions.
	PassElideStreamEscapes PassID = "elide-stream-escapes"

	// PassSpecialisePartials folds constant-prop pure partial state reads into compile-time
	// literals on TargetHTML templates.
	PassSpecialisePartials PassID = "specialise-partials"
)

// DisabledPasses lists optional passes explicitly disabled for debugging, bisection or
// site-level overrides.
type DisabledPasses []PassID

// Policy configures midend pass selection, target lowering, verification and remark
// collection for one compilation.
type Policy struct {
	// DisabledPasses holds optional passes turned off by name.
	DisabledPasses DisabledPasses

	// MaxRemarks caps the number of remarks collected per component when CollectRemarks is
	// true. Zero selects DefaultMaxRemarks.
	MaxRemarks int

	// Targets selects the output back end per component kind.
	Targets TargetSelection

	// StaticHoisting holds the kinds whose static subtrees are hoisted.
	StaticHoisting ComponentKinds

	// Prerendering holds the kinds whose hoisted subtrees are prerendered.
	Prerendering ComponentKinds

	// FoldClassObjects holds the kinds whose p-class objects are folded.
	FoldClassObjects ComponentKinds

	// FoldStyleObjects holds the kinds whose p-style objects are folded.
	FoldStyleObjects ComponentKinds

	// ElideHydrationKeys holds the kinds whose p-key attributes may be elided.
	ElideHydrationKeys ComponentKinds

	// ElideScopeAttributes holds the kinds whose redundant partial scope attributes may be
	// elided.
	ElideScopeAttributes ComponentKinds

	// ShortenScopes holds the kinds that use short scope tokens.
	ShortenScopes ComponentKinds

	// PruneTreeOffline holds the kinds pruned for offline email or PDF rendering.
	PruneTreeOffline ComponentKinds

	// StripHTMLComments removes HTML comments from compiled output.
	StripHTMLComments bool

	// CollectRemarks enables opt-in compiler remarks on the result.
	CollectRemarks bool

	// VerifyAfterPasses runs the structural IR verifier after compilation.
	VerifyAfterPasses bool
}

// TargetFor returns the target configured for the given component kind.
//
// Takes kind (ComponentKind) which is the kind being compiled.
//
// Returns Target which selects the back end for the component kind.
func (p Policy) TargetFor(kind ComponentKind) Target {
	return p.Targets.For(kind)
}

// IsPassDisabled reports whether a pass is disabled in the policy.
//
// Takes id (PassID) which is the pass identifier to check.
//
// Returns bool which is true when id is listed in DisabledPasses.
func (p Policy) IsPassDisabled(id PassID) bool {
	return p.DisabledPasses.Has(id)
}

// CompileRequest holds all frozen inputs required to compile one component through the
// midend pipeline.
type CompileRequest struct {
	// Template is the frozen annotated template AST. Midend passes never mutate this tree in
	// place.
	Template *ast_domain.TemplateAST

	// MainComponent is the virtual component being compiled.
	MainComponent *annotator_dto.VirtualComponent

	// Components maps every component in the build by its hashed name.
	Components map[string]*annotator_dto.VirtualComponent

	// SVGCatalogue holds the immutable build-time SVG snapshot, or nil when SVG inlining is
	// unavailable or disabled.
	SVGCatalogue *SVGCatalogueSnapshot

	// ScopeTable maps component hashed names to deterministic short scope tokens, or nil
	// when short scopes are unavailable.
	ScopeTable *annotator_dto.ScopeTable

	// ScopedCSS lists the component scope IDs that received at least one scoped CSS rule
	// during annotation.
	ScopedCSS annotator_dto.ScopedCSSSummary

	// ClientScripts holds the annotator's client script facts.
	ClientScripts annotator_dto.ClientScriptFacts

	// Invocations lists the component's partial invocations.
	Invocations []*annotator_dto.PartialInvocation

	// Policy configures pass selection, targets and verification.
	Policy Policy

	// Kind identifies whether the component is a page, partial, email or PDF.
	Kind ComponentKind

	// ClientRuntimeActive reports whether the project uses the client runtime.
	ClientRuntimeActive bool

	// I18nEnabled reports whether locale-aware URL rewriting is active.
	I18nEnabled bool
}

// PreviewRequest holds the inputs for the named PreparePreview operation used by the
// in-browser playground.
type PreviewRequest struct {
	// Template is the frozen annotated template AST.
	Template *ast_domain.TemplateAST

	// MainComponent is the virtual component being previewed.
	MainComponent *annotator_dto.VirtualComponent

	// Components maps every component in the preview build by its hashed name.
	Components map[string]*annotator_dto.VirtualComponent

	// ClientScripts holds the annotator's client script facts.
	ClientScripts annotator_dto.ClientScriptFacts

	// Kind identifies the component kind being previewed.
	Kind ComponentKind

	// StripHTMLComments removes HTML comments from preview output.
	StripHTMLComments bool

	// CollectRemarks enables opt-in compiler remarks for preview diagnostics.
	CollectRemarks bool

	// VerifyAfterPasses runs the structural IR verifier after preview preparation.
	VerifyAfterPasses bool
}

// String returns the canonical string form of the pass identifier.
//
// Returns string which is the kebab-case pass name.
func (id PassID) String() string {
	return string(id)
}

// NewDisabledPasses builds a canonical, sorted and deduplicated set of disabled pass
// identifiers. Empty identifiers are ignored.
//
// Takes ids (...PassID) which are the passes to disable.
//
// Returns DisabledPasses which lists the identifiers in sorted canonical order, or nil
// when none remain.
func NewDisabledPasses(ids ...PassID) DisabledPasses {
	if len(ids) == 0 {
		return nil
	}
	filtered := make([]PassID, 0, len(ids))
	for _, id := range ids {
		if id != "" {
			filtered = append(filtered, id)
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	slices.Sort(filtered)
	return DisabledPasses(slices.Compact(filtered))
}

// Has reports whether the given pass identifier is disabled.
//
// Takes id (PassID) which is the pass identifier to look up.
//
// Returns bool which is true when id is present in the disabled set.
func (d DisabledPasses) Has(id PassID) bool {
	if id == "" || len(d) == 0 {
		return false
	}
	return slices.Contains(d, id)
}

// Strings returns the disabled pass identifiers as a sorted, deduplicated string slice
// suitable for deterministic cache keys and logging.
//
// Returns []string which lists the identifiers in canonical lexical order, or nil when
// empty.
func (d DisabledPasses) Strings() []string {
	if len(d) == 0 {
		return nil
	}
	names := make([]string, 0, len(d))
	for _, id := range d {
		if id != "" {
			names = append(names, string(id))
		}
	}
	if len(names) == 0 {
		return nil
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// IsEmpty reports whether no non-empty pass identifier is disabled.
//
// Returns bool which is true when no pass is disabled.
func (d DisabledPasses) IsEmpty() bool {
	for _, id := range d {
		if id != "" {
			return false
		}
	}
	return true
}

// DefaultPolicy returns the baseline midend policy with static hoisting, class and style
// folding, and email/PDF hydration key elision enabled.
//
// Returns Policy which uses the default compiler passes and target selection.
func DefaultPolicy() Policy {
	return Policy{
		DisabledPasses:       nil,
		MaxRemarks:           0,
		Targets:              TargetSelection{},
		StaticHoisting:       AllKinds,
		Prerendering:         NoKinds,
		FoldClassObjects:     AllKinds,
		FoldStyleObjects:     AllKinds,
		ElideHydrationKeys:   KindsOf(ComponentEmail, ComponentPDF),
		ElideScopeAttributes: NoKinds,
		ShortenScopes:        NoKinds,
		PruneTreeOffline:     NoKinds,
		StripHTMLComments:    false,
		CollectRemarks:       false,
		VerifyAfterPasses:    false,
	}
}

// AllPassIDs returns every canonical midend pass identifier in table order.
//
// Returns []PassID which the caller may modify.
func AllPassIDs() []PassID {
	return []PassID{
		PassNormalisePartialMetadata,
		PassLowerIfChains,
		PassShortenScopes,
		PassElideHydrationKeys,
		PassElideScopeAttributes,
		PassMaterialiseStaticAttributes,
		PassFoldClassObjects,
		PassFoldStyleObjects,
		PassHoistStaticSubtrees,
		PassPrerenderStaticSubtrees,
		PassPruneTreeOffline,
		PassLowerStreamIR,
		PassOptimiseSVGRegistration,
		PassDeduplicateStreamExpressions,
		PassHoistLoopInvariants,
		PassEliminateDeadStreamCode,
		PassElideStreamEscapes,
		PassSpecialisePartials,
	}
}
