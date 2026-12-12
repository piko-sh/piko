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

package annotator_domain

import (
	"maps"
	"slices"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	es_ast "piko.sh/piko/internal/esbuild/ast"
	"piko.sh/piko/internal/esbuild/css_ast"
)

const (
	// cssWildcardToken is the universal selector token in CSS type and namespace names.
	cssWildcardToken = "*"

	// cssMarkerGlobal is the internal marker class used while preprocessing :global().
	cssMarkerGlobal = "__piko_global__"

	// cssMarkerDeep is the internal marker class used while preprocessing :deep().
	cssMarkerDeep = "__piko_deep__"
)

// scopeSelectorFilterBuilder accumulates conservative selector reachability guards for a
// single CSS scope during CSS scoping.
type scopeSelectorFilterBuilder struct {
	// tags collects concrete lowercased HTML tag names matched by scoped compounds.
	tags map[string]struct{}

	// classes collects concrete CSS class names matched by scoped compounds.
	classes map[string]struct{}

	// ids collects concrete HTML id values matched by scoped compounds.
	ids map[string]struct{}

	// attrNames collects concrete lowercased HTML attribute names matched by scoped
	// compounds.
	attrNames map[string]struct{}

	// scopeID is the component scope identifier being built.
	scopeID string

	// matchAll is true when any scoped compound or rule may match arbitrary elements.
	matchAll bool
}

// compoundGuardCandidates holds the most selective concrete guard of each kind found on a
// single CSS compound selector.
type compoundGuardCandidates struct {
	// id is the lexicographically smallest concrete #id selector on the compound.
	id string

	// class is the lexicographically smallest concrete .class selector on the compound.
	class string

	// attrName is the lexicographically smallest concrete [attr] name on the compound.
	attrName string

	// tag is the lowercased concrete type selector tag name on the compound.
	tag string
}

// markMatchAll marks the scope filter as matching all elements in its scope.
func (b *scopeSelectorFilterBuilder) markMatchAll() {
	if b == nil {
		return
	}
	b.matchAll = true
}

// recordCompound inspects one scoped compound selector and records its single most
// selective concrete guard (ID > Class > AttrName > Tag), or falls back to MatchAll when
// no concrete guard exists.
//
// Takes compound (*css_ast.CompoundSelector) which is the compound selector receiving the
// scope attribute.
// Takes symbols ([]es_ast.Symbol) which resolves class and ID symbol references.
func (b *scopeSelectorFilterBuilder) recordCompound(compound *css_ast.CompoundSelector, symbols []es_ast.Symbol) {
	if b == nil || b.matchAll {
		return
	}
	if compound == nil || len(compound.NestingSelectorLocs) > 0 {
		b.matchAll = true
		return
	}

	candidates := extractCompoundGuardCandidates(compound, b.scopeID, symbols)
	if candidates.id != "" {
		b.addID(candidates.id)
		return
	}
	if candidates.class != "" {
		b.addClass(candidates.class)
		return
	}
	if candidates.attrName != "" {
		b.addAttrName(candidates.attrName)
		return
	}
	if candidates.tag != "" {
		b.addTag(candidates.tag)
		return
	}
	b.matchAll = true
}

// addID records a concrete HTML id guard.
//
// Takes id (string) which is the id value without a leading hash.
func (b *scopeSelectorFilterBuilder) addID(id string) {
	if b.ids == nil {
		b.ids = make(map[string]struct{})
	}
	b.ids[id] = struct{}{}
}

// addClass records a concrete CSS class guard.
//
// Takes className (string) which is the class name without a leading dot.
func (b *scopeSelectorFilterBuilder) addClass(className string) {
	if b.classes == nil {
		b.classes = make(map[string]struct{})
	}
	b.classes[className] = struct{}{}
}

// addAttrName records a concrete lowercased HTML attribute name guard.
//
// Takes attrName (string) which is the attribute name.
func (b *scopeSelectorFilterBuilder) addAttrName(attrName string) {
	if b.attrNames == nil {
		b.attrNames = make(map[string]struct{})
	}
	b.attrNames[attrName] = struct{}{}
}

// addTag records a concrete lowercased HTML tag name guard.
//
// Takes tag (string) which is the tag name.
func (b *scopeSelectorFilterBuilder) addTag(tag string) {
	if b.tags == nil {
		b.tags = make(map[string]struct{})
	}
	b.tags[tag] = struct{}{}
}

// build produces the normalised annotator_dto.ScopeSelectorFilter for this scope.
//
// Returns annotator_dto.ScopeSelectorFilter with sorted, deduplicated guard slices.
func (b *scopeSelectorFilterBuilder) build() annotator_dto.ScopeSelectorFilter {
	if b == nil || b.scopeID == "" {
		return annotator_dto.ScopeSelectorFilter{}
	}
	if b.matchAll {
		return annotator_dto.ScopeSelectorFilter{
			ScopeID:   b.scopeID,
			Tags:      nil,
			Classes:   nil,
			IDs:       nil,
			AttrNames: nil,
			MatchAll:  true,
		}
	}
	return annotator_dto.ScopeSelectorFilter{
		ScopeID:   b.scopeID,
		Tags:      sortedMapKeysOrNil(b.tags),
		Classes:   sortedMapKeysOrNil(b.classes),
		IDs:       sortedMapKeysOrNil(b.ids),
		AttrNames: sortedMapKeysOrNil(b.attrNames),
		MatchAll:  false,
	}
}

// newScopeSelectorFilterBuilder creates a builder for scopeID.
//
// Takes scopeID (string) which identifies the component scope.
//
// Returns *scopeSelectorFilterBuilder ready to record scoped compounds.
func newScopeSelectorFilterBuilder(scopeID string) *scopeSelectorFilterBuilder {
	return &scopeSelectorFilterBuilder{
		tags:      nil,
		classes:   nil,
		ids:       nil,
		attrNames: nil,
		scopeID:   scopeID,
		matchAll:  false,
	}
}

// extractCompoundGuardCandidates scans a single compound selector's type selector and
// subclass selectors to find concrete ID, class, attribute, and tag guards.
//
// Takes compound (*css_ast.CompoundSelector) which is the compound selector to inspect.
// Takes scopeID (string) which identifies the injected [partial~=scopeID] selector to
// ignore.
// Takes symbols ([]es_ast.Symbol) which resolves symbol references.
//
// Returns compoundGuardCandidates holding the best guard of each kind.
func extractCompoundGuardCandidates(
	compound *css_ast.CompoundSelector,
	scopeID string,
	symbols []es_ast.Symbol,
) compoundGuardCandidates {
	var candidates compoundGuardCandidates
	if compound.TypeSelector != nil &&
		compound.TypeSelector.NamespacePrefix == nil &&
		compound.TypeSelector.Name.Text != "" &&
		compound.TypeSelector.Name.Text != cssWildcardToken {
		candidates.tag = strings.ToLower(compound.TypeSelector.Name.Text)
	}

	for _, sub := range compound.SubclassSelectors {
		recordSubclassCandidate(&candidates, sub.Data, scopeID, symbols)
	}
	return candidates
}

// recordSubclassCandidate updates candidates from one SubclassSelector.
//
// Takes candidates (*compoundGuardCandidates) which accumulates the best guard per kind.
// Takes data (css_ast.SS) which is the concrete subclass selector.
// Takes scopeID (string) which identifies the injected scope attribute to skip.
// Takes symbols ([]es_ast.Symbol) which resolves class and ID symbol names.
func recordSubclassCandidate(
	candidates *compoundGuardCandidates,
	data css_ast.SS,
	scopeID string,
	symbols []es_ast.Symbol,
) {
	switch typed := data.(type) {
	case *css_ast.SSHash:
		if idName := resolveSymbolOriginalName(typed.Name.Ref, symbols); idName != "" {
			candidates.id = pickLexSmaller(candidates.id, idName)
		}
	case *css_ast.SSClass:
		className := resolveSymbolOriginalName(typed.Name.Ref, symbols)
		if className != "" && !strings.Contains(className, cssMarkerDeep) && !strings.Contains(className, cssMarkerGlobal) {
			candidates.class = pickLexSmaller(candidates.class, className)
		}
	case *css_ast.SSAttribute:
		if attrName := concreteAttrGuardName(typed, scopeID); attrName != "" {
			candidates.attrName = pickLexSmaller(candidates.attrName, attrName)
		}
	}
}

// concreteAttrGuardName returns the lowercased attribute name for a concrete CSS
// attribute selector, ignoring wildcards and the injected [partial~=scopeID] attribute.
//
// Takes attribute (*css_ast.SSAttribute) which is the attribute selector to inspect.
// Takes scopeID (string) which identifies the injected scope attribute.
//
// Returns string which is the lowercased attribute name, or empty when not a concrete
// user-authored guard.
func concreteAttrGuardName(attribute *css_ast.SSAttribute, scopeID string) string {
	if attribute == nil || attribute.NamespacedName.NamespacePrefix != nil {
		return ""
	}
	name := attribute.NamespacedName.Name.Text
	if name == "" || name == cssWildcardToken {
		return ""
	}
	if name == attributePartial && attribute.MatcherOp == "~=" && attribute.MatcherValue == scopeID {
		return ""
	}
	return strings.ToLower(name)
}

// resolveSymbolOriginalName returns the decoded symbol name for ref when in bounds.
//
// Takes ref (es_ast.Ref) which identifies the symbol in symbols.
// Takes symbols ([]es_ast.Symbol) which is the file's symbol table.
//
// Returns string which is the symbol's original name, or empty when out of bounds.
func resolveSymbolOriginalName(ref es_ast.Ref, symbols []es_ast.Symbol) string {
	index := int(ref.InnerIndex)
	if index < 0 || index >= len(symbols) {
		return ""
	}
	return symbols[index].OriginalName
}

// pickLexSmaller returns candidate when current is empty or candidate sorts before
// current, ensuring deterministic, order-independent guard selection.
//
// Takes current (string) which is the best value seen so far.
// Takes candidate (string) which is the new non-empty candidate.
//
// Returns string which is the deterministic choice.
func pickLexSmaller(current, candidate string) string {
	if current == "" || candidate < current {
		return candidate
	}
	return current
}

// sortedMapKeysOrNil returns the sorted keys of set, or nil when set is empty.
//
// Takes set (map[string]struct{}) which may be nil or empty.
//
// Returns []string which holds the sorted keys, or nil.
func sortedMapKeysOrNil(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(set))
}
