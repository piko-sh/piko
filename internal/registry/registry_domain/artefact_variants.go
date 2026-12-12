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

package registry_domain

import (
	"context"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

// sourceWritePlan is the variant list a source write produces and the variants it removes
// from the artefact.
type sourceWritePlan struct {
	// variants holds the new source first, followed by the retained variants in their
	// original order.
	variants []registry_dto.Variant

	// superseded holds the variants the write removes, whose blob references the caller must
	// release.
	superseded []registry_dto.Variant
}

// buildLayerOwner is an optional MetadataStore capability. A store that reports true is
// private to the generation that writes it, so a build write may remove the other layers
// it holds (see planSourceWrite).
type buildLayerOwner interface {
	// OwnsBuildLayers reports whether the current build generation owns every layer.
	//
	// Returns bool which is true when build writes may remove other layers.
	OwnsBuildLayers() bool
}

// supersedesOtherLayers reports whether a source write removes the variants of every
// other layer.
//
// Only a build write into a store that generation owns does so. A store shared with
// running servers, such as a SQL registry, keeps their runtime layers.
//
// Takes variant (*registry_dto.Variant) which is the stamped source variant.
//
// Returns bool which is true when the write supersedes the other layers.
func (s *registryService) supersedesOtherLayers(variant *registry_dto.Variant) bool {
	return s.ownsBuildLayers && isBuildWrite(variant)
}

// planSourceWrite works out how a new source variant replaces an artefact's variants.
//
// A source write always replaces the source in its own layer (the variants sharing its
// BuildRelease) and marks that layer's dependants of the source stale, so the compiler
// rebuilds them. What happens to the other layers depends on who is writing and where:
//
//   - A build write into a store generation owns (see buildLayerOwner), such as the local
//     build-time store, supersedes and removes every variant outside its layer: a runtime
//     source and chain the dev server stored while a component was edited, and the layers
//     of earlier releases (an earlier VCS revision). Leaving them would let the runtime
//     copy outrank the new build source for ever, since selection prefers
//     runtime-produced variants, and would export stale layers in the build snapshot.
//   - A runtime write comes from a running server, and a build write may reach a store
//     that running servers share. Either one layers over the other layers and leaves them
//     untouched, because a release layer is immutable and may be shared with other
//     instances of that release, and a runtime layer belongs to the servers.
//
// Takes existingArtefact (*registry_dto.ArtefactMeta) which holds the variants to plan
// over.
// Takes newSourceVariant (*registry_dto.Variant) which is the stamped source being
// written.
// Takes supersedesOtherLayers (bool) which is true when the write removes every other
// layer (see registryService.supersedesOtherLayers).
//
// Returns sourceWritePlan which holds the final variant list and the superseded variants.
func planSourceWrite(
	ctx context.Context,
	existingArtefact *registry_dto.ArtefactMeta,
	newSourceVariant *registry_dto.Variant,
	supersedesOtherLayers bool,
) sourceWritePlan {
	ctx, l := logger_domain.From(ctx, log)
	plan := sourceWritePlan{variants: []registry_dto.Variant{*newSourceVariant}, superseded: nil}
	dependencyMap := BuildDependencyMap(existingArtefact.DesiredProfiles)
	invalidatedIDs := getInvalidatedVariants(dependencyMap, map[string]struct{}{sourceVariantID: {}})

	var invalidatedCount int64
	for i := range existingArtefact.ActualVariants {
		oldVariant := existingArtefact.ActualVariants[i]
		sameLayer := oldVariant.BuildRelease == newSourceVariant.BuildRelease
		if !sameLayer && !supersedesOtherLayers {
			plan.variants = append(plan.variants, oldVariant)
			continue
		}
		if !sameLayer || oldVariant.VariantID == sourceVariantID {
			plan.superseded = append(plan.superseded, oldVariant)
			continue
		}
		if _, isInvalidated := invalidatedIDs[oldVariant.VariantID]; isInvalidated {
			l.Trace(ctx, "Marking variant as STALE", logger_domain.String(logKeyVariantID, oldVariant.VariantID))
			oldVariant.Status = registry_dto.VariantStatusStale
			invalidatedCount++
		}
		plan.variants = append(plan.variants, oldVariant)
	}

	if invalidatedCount > 0 {
		registryServiceVariantInvalidationCount.Add(ctx, invalidatedCount)
		l.Trace(ctx, "Cascading invalidation complete", logger_domain.Int64("invalidatedCount", invalidatedCount))
	}
	return plan
}

// isSourceWriteNoOp reports whether writing a source with the given storage key would
// leave the artefact as it is, so the write can be skipped.
//
// A runtime write is a no-op when the active source (the one selection serves) already
// holds the content. A build write is a no-op when its layer already holds the content
// and, if it supersedes the other layers, no other layer remains, since otherwise the
// write still has variants to remove (see planSourceWrite).
//
// Takes existingArtefact (*registry_dto.ArtefactMeta) which holds the current variants,
// or nil for a new artefact.
// Takes newSourceVariant (*registry_dto.Variant) which is the stamped source being
// written.
// Takes supersedesOtherLayers (bool) which is true when the write removes every other
// layer.
//
// Returns bool which is true when the write would change nothing.
func isSourceWriteNoOp(
	existingArtefact *registry_dto.ArtefactMeta,
	newSourceVariant *registry_dto.Variant,
	supersedesOtherLayers bool,
) bool {
	if existingArtefact == nil {
		return false
	}
	if !isBuildWrite(newSourceVariant) {
		return getOldSourceStorageKey(existingArtefact, false) == newSourceVariant.StorageKey
	}
	layerHoldsContent := false
	for i := range existingArtefact.ActualVariants {
		variant := &existingArtefact.ActualVariants[i]
		if variant.BuildRelease != newSourceVariant.BuildRelease {
			if supersedesOtherLayers {
				return false
			}
			continue
		}
		if variant.VariantID == sourceVariantID {
			layerHoldsContent = variant.StorageKey == newSourceVariant.StorageKey
		}
	}
	return layerHoldsContent
}

// isBuildWrite reports whether a stamped source variant was written by generation rather
// than by a running server.
//
// Takes variant (*registry_dto.Variant) which is the stamped source variant.
//
// Returns bool which is true for a build-origin write.
func isBuildWrite(variant *registry_dto.Variant) bool {
	return variant.Origin == registry_dto.VariantOriginBuild
}

// getOldSourceStorageKey returns the storage key of the active source variant if one
// exists.
//
// Takes existingArtefact (*registry_dto.ArtefactMeta) which holds the artefact metadata
// to search for a source variant.
// Takes isNewArtefact (bool) which indicates whether this is a new artefact.
//
// Returns string which is the storage key of the active source variant, or an empty
// string if not found or if this is a new artefact.
func getOldSourceStorageKey(existingArtefact *registry_dto.ArtefactMeta, isNewArtefact bool) string {
	if isNewArtefact || existingArtefact == nil {
		return ""
	}
	oldSourceVariant := registry_dto.ActiveVariantByID(existingArtefact.ActualVariants, sourceVariantID)
	if oldSourceVariant == nil {
		return ""
	}
	return oldSourceVariant.StorageKey
}

// prepareVariantList replaces variants with the same ID and release layer.
//
// The function marks newVariant ready and appends it after the retained variants.
//
// Takes existingVariants ([]registry_dto.Variant) which contains the current list of
// variants.
// Takes newVariant (*registry_dto.Variant) which is the variant to add or replace.
//
// Returns []registry_dto.Variant which is the updated list with the new variant added.
// Returns variantReplacementInfo which holds details of any replaced variant.
func prepareVariantList(
	ctx context.Context,
	existingVariants []registry_dto.Variant,
	newVariant *registry_dto.Variant,
) ([]registry_dto.Variant, variantReplacementInfo) {
	ctx, l := logger_domain.From(ctx, log)
	var info variantReplacementInfo
	finalVariants := make([]registry_dto.Variant, 0, len(existingVariants)+1)

	for i := range existingVariants {
		variant := &existingVariants[i]
		if variant.VariantID == newVariant.VariantID && variant.BuildRelease == newVariant.BuildRelease {
			l.Trace(ctx, "Found existing variant with same ID, will replace it",
				logger_domain.String("existingStorageKey", variant.StorageKey),
				logger_domain.String("newStorageKey", newVariant.StorageKey))
			info.found = true
			info.oldStorageKey = variant.StorageKey
			info.oldChunks = variant.Chunks
			info.backendID = variant.StorageBackendID
		} else {
			finalVariants = append(finalVariants, *variant)
		}
	}

	newVariant.Status = registry_dto.VariantStatusReady
	finalVariants = append(finalVariants, *newVariant)
	return finalVariants, info
}

// getInvalidatedVariants finds all direct and transitive dependants of the invalid
// variants.
//
// Takes dependencyMap (map[string]string) which maps variant names to the identifiers
// they depend on.
// Takes initiallyInvalidated (map[string]struct{}) which contains variants that are
// already known to be invalid.
//
// Returns map[string]struct{} which contains all invalid variants, including both the
// initial set and any that depend on them.
func getInvalidatedVariants(dependencyMap map[string]string, initiallyInvalidated map[string]struct{}) map[string]struct{} {
	invalidatedSet := make(map[string]struct{})
	queue := make([]string, 0, len(initiallyInvalidated))

	for id := range initiallyInvalidated {
		if _, exists := invalidatedSet[id]; !exists {
			invalidatedSet[id] = struct{}{}
			queue = append(queue, id)
		}
	}

	for i := 0; i < len(queue); i++ {
		invalidatedDep := queue[i]

		for profileName, depID := range dependencyMap {
			if depID == invalidatedDep {
				if _, alreadyInvalidated := invalidatedSet[profileName]; !alreadyInvalidated {
					invalidatedSet[profileName] = struct{}{}
					queue = append(queue, profileName)
				}
			}
		}
	}

	return invalidatedSet
}
