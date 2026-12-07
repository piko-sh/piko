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

package registry_dto

import (
	"piko.sh/piko/internal/capabilities/capabilities_dto"
)

const (
	// maxSelectionDepth bounds the resolution-stack size when validating a derived variant.
	maxSelectionDepth = 8
)

// variantSelectionCache memoises variant resolution within a single SelectVariant or
// IsVariantValid call, so each variant ID is resolved at most once.
type variantSelectionCache struct {
	// selected records each variant ID's resolved best variant, nil included, so a repeated
	// lookup does not re-walk the dependency chain.
	selected map[string]*Variant

	// resolving holds the variant IDs currently on the resolution stack, so a dependency
	// cycle resolves to nil instead of recursing without end.
	resolving map[string]struct{}
}

// SelectVariant returns the best valid variant for id, or nil when none is valid.
//
// Resolution is memoised for the duration of the call, so each variant ID is resolved at
// most once even when a corrupt graph presents many same-ID candidates at every level.
//
// Takes id (string) which is the variant ID to select.
// Takes preferRelease (string) which is the release to prefer when set.
//
// Returns *Variant which is the chosen variant, or nil when none is valid.
func (a *ArtefactMeta) SelectVariant(id, preferRelease string) *Variant {
	return a.selectVariant(id, preferRelease, newVariantSelectionCache())
}

// SelectVariantByStorageKey returns the variant with the exact storage key, without a
// validity check.
//
// A content-addressed URL is a request for those specific bytes, and the HTML that
// references it was generated against them, so it must be served even when a newer source
// has since made the variant stale by name. This keeps in-flight HTML working across a
// rolling deploy and through a source replacement.
//
// Takes storageKey (string) which is the exact key to find.
//
// Returns *Variant which has that storage key, or nil when none does.
func (a *ArtefactMeta) SelectVariantByStorageKey(storageKey string) *Variant {
	for i := range a.ActualVariants {
		if a.ActualVariants[i].StorageKey == storageKey {
			return &a.ActualVariants[i]
		}
	}
	return nil
}

// IsVariantValid reports whether a variant may be served by name.
//
// Takes v (*Variant) which is the variant to check.
// Takes preferRelease (string) which is the release preferred when resolving the parent.
//
// Returns bool which is true when the variant may be served by name.
func (a *ArtefactMeta) IsVariantValid(v *Variant, preferRelease string) bool {
	return a.isVariantValid(v, preferRelease, newVariantSelectionCache())
}

// selectVariant is SelectVariant sharing a resolution cache across the recursion.
//
// Takes id (string) which is the variant ID to select.
// Takes preferRelease (string) which is the release to prefer when set.
// Takes cache (*variantSelectionCache) which memoises resolution across the recursion.
//
// Returns *Variant which is the chosen valid variant, or nil.
func (a *ArtefactMeta) selectVariant(id, preferRelease string, cache *variantSelectionCache) *Variant {
	if selected, resolved := cache.selected[id]; resolved {
		return selected
	}
	if _, inProgress := cache.resolving[id]; inProgress {
		return nil
	}
	if len(cache.resolving) >= maxSelectionDepth {
		return nil
	}

	cache.resolving[id] = struct{}{}
	best := a.bestValidVariant(id, preferRelease, cache)
	delete(cache.resolving, id)
	cache.selected[id] = best
	return best
}

// bestValidVariant returns the highest-precedence valid variant for id, without
// consulting or writing the memoisation entry for id itself.
//
// The precedence is outranks: a runtime-produced variant first, then a variant from the
// preferred release, then the newest by CreatedAt. Each candidate's validity is checked
// through the shared cache, so a parent chain resolves at most once.
//
// Takes id (string) which is the variant ID to select.
// Takes preferRelease (string) which is the release to prefer when set.
// Takes cache (*variantSelectionCache) which memoises parent resolution.
//
// Returns *Variant which is the chosen valid variant, or nil when none is valid.
func (a *ArtefactMeta) bestValidVariant(id, preferRelease string, cache *variantSelectionCache) *Variant {
	return highestPrecedence(a.ActualVariants, id, preferRelease, func(candidate *Variant) bool {
		return a.isVariantValid(candidate, preferRelease, cache)
	})
}

// isVariantValid is IsVariantValid sharing a resolution cache across the recursion.
//
// A source variant is always valid, a non-ready variant never is, and an unstamped
// variant is gated on ready status alone. A stamped derived variant is valid when its
// parent (resolved through the shared cache) still carries the content hash it was
// derived from and its transform's capability version matches the capability's current
// version.
//
// Takes v (*Variant) which is the variant to check.
// Takes preferRelease (string) which is the release preferred when resolving the parent.
// Takes cache (*variantSelectionCache) which memoises resolution across the recursion.
//
// Returns bool which is true when the variant may be served by name.
func (a *ArtefactMeta) isVariantValid(v *Variant, preferRelease string, cache *variantSelectionCache) bool {
	if v.Kind == KindSource {
		return true
	}
	if v.Status != VariantStatusReady {
		return false
	}
	if v.Kind == KindUnknown {
		return true
	}

	parent := a.selectVariant(v.Transform.ParentVariantID, preferRelease, cache)
	if parent == nil || parent.ContentHash != v.Transform.ParentContentHash {
		return false
	}
	if v.Transform.CapabilityVersion != capabilities_dto.Version(capabilities_dto.Capability(v.Transform.CapabilityName)) {
		return false
	}
	return true
}

// newVariantSelectionCache returns an empty resolution cache for one SelectVariant or
// IsVariantValid call.
//
// Returns *variantSelectionCache with its maps initialised.
func newVariantSelectionCache() *variantSelectionCache {
	return &variantSelectionCache{
		selected:  make(map[string]*Variant),
		resolving: make(map[string]struct{}),
	}
}

// ActiveVariantByID returns the active variant for id among variants.
//
// It applies the outranks precedence with no release preference and no validity or status
// check: runtime-produced variants first, then the newest CreatedAt, with equal
// timestamps keeping the first match. The registry and the artefact compiler use it to
// find the variant currently in use, for example the parent a new variant derives from.
//
// Takes variants ([]Variant) which contains the candidates in lookup order.
// Takes id (string) which identifies the variant to find.
//
// Returns *Variant which points into variants, or nil when no ID matches.
func ActiveVariantByID(variants []Variant, id string) *Variant {
	return highestPrecedence(variants, id, "", nil)
}

// highestPrecedence returns the accepted variant for id that ranks highest by outranks.
//
// Takes variants ([]Variant) which contains the candidates in lookup order.
// Takes id (string) which identifies the variant to find.
// Takes preferRelease (string) which is the release to prefer when set.
// Takes accept (func(*Variant) bool) which filters candidates, or nil to accept all.
//
// Returns *Variant which points into variants, or nil when no accepted variant has id.
func highestPrecedence(variants []Variant, id, preferRelease string, accept func(*Variant) bool) *Variant {
	var best *Variant
	for i := range variants {
		candidate := &variants[i]
		if candidate.VariantID != id || (accept != nil && !accept(candidate)) {
			continue
		}
		if outranks(candidate, best, preferRelease) {
			best = candidate
		}
	}
	return best
}

// outranks reports whether candidate takes precedence over current for serving one
// variant ID.
//
// This is the single precedence rule for same-ID variants. Highest first: a variant the
// running server produced, since a runtime write layers over every release; then a
// variant of preferRelease when it is set, so a canary serves its own release; then the
// newest by CreatedAt. Ties keep current, so the earlier listed variant wins.
//
// Takes candidate (*Variant) which is the variant being considered.
// Takes current (*Variant) which is the best so far, or nil.
// Takes preferRelease (string) which is the release to prefer when set.
//
// Returns bool which is true when candidate should replace current.
func outranks(candidate, current *Variant, preferRelease string) bool {
	if current == nil {
		return true
	}
	candidateRuntime, currentRuntime := candidate.Producer == ProducerRuntime, current.Producer == ProducerRuntime
	if candidateRuntime != currentRuntime {
		return candidateRuntime
	}
	if preferRelease != "" {
		candidatePreferred, currentPreferred := candidate.BuildRelease == preferRelease, current.BuildRelease == preferRelease
		if candidatePreferred != currentPreferred {
			return candidatePreferred
		}
	}
	return candidate.CreatedAt.After(current.CreatedAt)
}

// ServableVariantByID returns the variant to serve by name for id.
//
// This is the one rule every reader uses to turn a variant ID into bytes. It is
// SelectVariant's choice whenever a valid candidate exists. While a rebuild is pending,
// so that no candidate is valid yet (a derived variant whose parent has just been
// replaced and not yet recompiled), it falls back to the highest-precedence candidate
// whose bytes exist (the same outranks rule, without the validity check), so the artefact
// keeps serving its last bytes for the rebuild window instead of vanishing.
//
// Takes id (string) which is the variant ID to resolve.
// Takes preferRelease (string) which is the release to prefer when set.
//
// Returns *Variant which is the variant to serve, or nil when no variant has the ID.
func (a *ArtefactMeta) ServableVariantByID(id, preferRelease string) *Variant {
	if selected := a.SelectVariant(id, preferRelease); selected != nil {
		return selected
	}
	return highestPrecedence(a.ActualVariants, id, preferRelease, hasServableBytes)
}

// hasServableBytes reports whether a variant's blob can be served, whatever its validity:
// a ready or stale variant has written its bytes, and a variant without a status predates
// status tracking. A pending variant has not been written yet.
//
// Takes variant (*Variant) which is the variant to check.
//
// Returns bool which is true when the variant's bytes exist.
func hasServableBytes(variant *Variant) bool {
	return variant.Status == VariantStatusReady || variant.Status == VariantStatusStale || variant.Status == ""
}

// ServableVariantMatching returns the variant to serve among those match accepts.
//
// The first accepted variant names the variant ID, which is then resolved with
// ServableVariantByID, so a runtime or newer chain wins over an earlier one listed first.
// When the resolved variant is not itself accepted, the first accepted variant is
// returned.
//
// Takes match (func(*Variant) bool) which accepts the wanted variants, typically by tag.
// Takes preferRelease (string) which is the release to prefer when set.
//
// Returns *Variant which is the variant to serve, or nil when none is accepted.
func (a *ArtefactMeta) ServableVariantMatching(match func(*Variant) bool, preferRelease string) *Variant {
	var first *Variant
	for i := range a.ActualVariants {
		if match(&a.ActualVariants[i]) {
			first = &a.ActualVariants[i]
			break
		}
	}
	if first == nil {
		return nil
	}
	if servable := a.ServableVariantByID(first.VariantID, preferRelease); servable != nil && match(servable) {
		return servable
	}
	return first
}

// SelectEncodedVariant returns the variant that carries base's bytes in the given content
// encoding.
//
// A candidate carries the encoding in its contentEncoding tag, or, for variants written
// before tags were used, is named after base with the encoding as a suffix (for example
// "source_br"). The lineage rule is SelectDescendant's, so a compressed body always
// belongs to the variant the request addressed and never to another chain of the same
// artefact.
//
// Takes base (*Variant) which is the variant being served.
// Takes encoding (string) which is the content encoding wanted, such as "br" or "gzip".
//
// Returns *Variant which is the encoded variant, or nil when base has none.
func (a *ArtefactMeta) SelectEncodedVariant(base *Variant, encoding string) *Variant {
	legacyID := base.VariantID + "_" + encoding
	return a.SelectDescendant(base, func(candidate *Variant) bool {
		return candidate.MetadataTags.Get(TagContentEncoding) == encoding || candidate.VariantID == legacyID
	})
}

// SelectDescendant returns the newest ready variant match accepts that was derived from
// base, directly or through intermediate variants.
//
// Lineage is followed through each variant's recorded parent ID and parent content hash,
// so a compressed variant of a minified variant of base counts as base's descendant.
// Variants written without a recorded parent cannot prove their lineage; one of those is
// returned only when no accepted candidate records a parent at all, which keeps artefacts
// written before lineage was recorded servable.
//
// Takes base (*Variant) which is the variant the result must descend from.
// Takes match (func(*Variant) bool) which accepts the wanted variants.
//
// Returns *Variant which is the chosen descendant, or nil when base has none.
func (a *ArtefactMeta) SelectDescendant(base *Variant, match func(*Variant) bool) *Variant {
	accepts := func(candidate *Variant) bool { return !isSameVariant(candidate, base) && match(candidate) }
	best, recordedCandidateSeen := a.newestReadyDescendant(base, accepts)
	if best != nil || recordedCandidateSeen {
		return best
	}
	return a.firstUnrecordedCandidate(accepts)
}

// newestReadyDescendant returns the newest ready accepted variant whose recorded lineage
// reaches base.
//
// Takes base (*Variant) which is the variant the result must descend from.
// Takes accepts (func(*Variant) bool) which accepts the wanted variants.
//
// Returns *Variant which is the newest such descendant, or nil.
// Returns bool which is true when any accepted variant records a parent at all.
func (a *ArtefactMeta) newestReadyDescendant(base *Variant, accepts func(*Variant) bool) (*Variant, bool) {
	var best *Variant
	recordedCandidateSeen := false
	for i := range a.ActualVariants {
		candidate := &a.ActualVariants[i]
		if candidate.Transform.ParentVariantID == "" || !accepts(candidate) {
			continue
		}
		recordedCandidateSeen = true
		if candidate.Status != VariantStatusReady || !a.descendsFrom(candidate, base) {
			continue
		}
		if best == nil || candidate.CreatedAt.After(best.CreatedAt) {
			best = candidate
		}
	}
	return best, recordedCandidateSeen
}

// firstUnrecordedCandidate returns the first accepted variant that records no parent and
// is ready or carries no status, as variants written before lineage was recorded do.
//
// Takes accepts (func(*Variant) bool) which accepts the wanted variants.
//
// Returns *Variant which is the first such variant, or nil.
func (a *ArtefactMeta) firstUnrecordedCandidate(accepts func(*Variant) bool) *Variant {
	for i := range a.ActualVariants {
		candidate := &a.ActualVariants[i]
		if candidate.Transform.ParentVariantID != "" || !accepts(candidate) {
			continue
		}
		if candidate.Status == VariantStatusReady || candidate.Status == "" {
			return candidate
		}
	}
	return nil
}

// descendsFrom reports whether variant was derived from ancestor, following recorded
// parents for at most maxSelectionDepth steps.
//
// Takes variant (*Variant) which is the variant whose lineage is followed.
// Takes ancestor (*Variant) which is the variant to reach.
//
// Returns bool which is true when a recorded parent chain leads to ancestor's ID and
// content.
func (a *ArtefactMeta) descendsFrom(variant, ancestor *Variant) bool {
	parentID, parentHash := variant.Transform.ParentVariantID, variant.Transform.ParentContentHash
	for range maxSelectionDepth {
		if parentID == "" {
			return false
		}
		if parentID == ancestor.VariantID && parentHash == ancestor.ContentHash {
			return true
		}
		parent := a.variantWithContent(parentID, parentHash)
		if parent == nil {
			return false
		}
		parentID, parentHash = parent.Transform.ParentVariantID, parent.Transform.ParentContentHash
	}
	return false
}

// variantWithContent returns the variant with the given ID and content hash.
//
// Takes id (string) which is the variant ID.
// Takes contentHash (string) which is the content the variant must hold.
//
// Returns *Variant which is the first such variant, or nil when none exists.
func (a *ArtefactMeta) variantWithContent(id, contentHash string) *Variant {
	for i := range a.ActualVariants {
		if a.ActualVariants[i].VariantID == id && a.ActualVariants[i].ContentHash == contentHash {
			return &a.ActualVariants[i]
		}
	}
	return nil
}

// isSameVariant reports whether two variant values describe the same stored variant.
//
// Takes left (*Variant) which is one variant.
// Takes right (*Variant) which is the other.
//
// Returns bool which is true when both share their ID, storage key and content hash.
func isSameVariant(left, right *Variant) bool {
	return left.VariantID == right.VariantID && left.StorageKey == right.StorageKey && left.ContentHash == right.ContentHash
}
