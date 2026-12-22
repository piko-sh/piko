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

package orchestrator_adapters

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

func TestReadyVariantRefresh_RechecksAfterCollectionAndPreservesDependencies(t *testing.T) {
	artefact := emptyOutputArtefact("hash-1")
	artefact.ActualVariants = append(artefact.ActualVariants,
		registry_dto.Variant{VariantID: "minified", Status: registry_dto.VariantStatusReady, ContentHash: "minified-1"})
	registry := refreshRegistry(artefact)
	missing := true
	bridge := NewArtefactWorkflowBridge(registry, nil, &mockTaskDispatcher{}, nil,
		WithReadyVariantRefresh(func(_ *registry_dto.ArtefactMeta, profile string) bool {
			return missing && profile == "minified"
		}))

	pending, err := bridge.UnbuiltProfiles(t.Context(), []string{artefact.ID})
	require.NoError(t, err)
	require.Equal(t, []string{"minified"}, pending[artefact.ID])

	dispatched, err := bridge.ReconcileArtefacts(t.Context(), []string{artefact.ID})
	require.NoError(t, err)
	require.Equal(t, 1, dispatched)

	missing = false
	dispatched, err = bridge.ReconcileArtefacts(t.Context(), []string{artefact.ID})
	require.NoError(t, err)
	require.Zero(t, dispatched)

	pending, err = bridge.UnbuiltProfiles(t.Context(), []string{artefact.ID})
	require.NoError(t, err)
	require.Empty(t, pending)

	needed, err := bridge.profileDispatchRequirement(artefact.ID, "minified")(t.Context())
	require.NoError(t, err)
	require.False(t, needed)

	missing = true
	artefact.ActualVariants[0].Status = registry_dto.VariantStatusStale
	needed, err = bridge.profileDispatchRequirement(artefact.ID, "minified")(t.Context())
	require.NoError(t, err)
	require.False(t, needed, "metadata refresh must still wait for input dependencies")
}

func TestReadyVariantRefresh_RebuildsEachContentHashOnlyOnce(t *testing.T) {
	artefact := emptyOutputArtefact("hash-1")
	artefact.ActualVariants = append(artefact.ActualVariants,
		registry_dto.Variant{VariantID: "minified", Status: registry_dto.VariantStatusReady, ContentHash: "minified-1"})
	registry := refreshRegistry(artefact)
	bridge := NewArtefactWorkflowBridge(registry, nil, &mockTaskDispatcher{}, nil,
		WithReadyVariantRefresh(func(*registry_dto.ArtefactMeta, string) bool { return true }))

	dispatched, err := bridge.ReconcileArtefacts(t.Context(), []string{artefact.ID})
	require.NoError(t, err)
	require.Equal(t, 1, dispatched, "the first request rebuilds the variant")

	dispatched, err = bridge.ReconcileArtefacts(t.Context(), []string{artefact.ID})
	require.NoError(t, err)
	assert.Zero(t, dispatched, "a rebuild that produced the same content is not asked for again")

	pending, err := bridge.UnbuiltProfiles(t.Context(), []string{artefact.ID})
	require.NoError(t, err)
	assert.Empty(t, pending)

	artefact.ActualVariants[1].ContentHash = "minified-2"
	dispatched, err = bridge.ReconcileArtefacts(t.Context(), []string{artefact.ID})
	require.NoError(t, err)
	assert.Equal(t, 1, dispatched, "new content may be refreshed once")
}

func TestReadyVariantRefresh_SkipsProfilesWithoutAVariant(t *testing.T) {
	t.Parallel()

	calls := 0
	bridge := NewArtefactWorkflowBridge(nil, nil, nil, nil,
		WithReadyVariantRefresh(func(*registry_dto.ArtefactMeta, string) bool {
			calls++
			return true
		}))

	_, wanted := bridge.readyVariantRefresh(emptyOutputArtefact("hash-1"), "minified")
	assert.False(t, wanted, "a profile with no variant has nothing to refresh")
	assert.Zero(t, calls)
}

func TestRefreshedVariants_StartsAgainWhenFull(t *testing.T) {
	t.Parallel()

	var record refreshedVariants
	first := refreshKey{artefactID: "artefact", profile: "minified", contentHash: "hash-0"}
	record.record(first)
	for index := 1; index < maxRefreshedVariants; index++ {
		record.record(refreshKey{artefactID: "artefact", profile: "minified", contentHash: fmt.Sprintf("hash-%d", index)})
	}
	assert.True(t, record.contains(first))
	assert.Len(t, record.keys, maxRefreshedVariants)

	latest := refreshKey{artefactID: "artefact", profile: "minified", contentHash: "latest"}
	record.record(latest)
	assert.True(t, record.contains(latest))
	assert.False(t, record.contains(first), "a full record starts again")
	assert.Len(t, record.keys, 1)
}

func refreshRegistry(artefact *registry_dto.ArtefactMeta) *registry_domain.MockRegistryService {
	return &registry_domain.MockRegistryService{
		GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) { return artefact, nil },
		GetMultipleArtefactsFunc: func(context.Context, []string) ([]*registry_dto.ArtefactMeta, error) {
			return []*registry_dto.ArtefactMeta{artefact}, nil
		},
	}
}

func TestShouldBuildProfile_BuildsAProfileWithoutAReadyVariant(t *testing.T) {
	t.Parallel()

	artefact := emptyOutputArtefact("hash-1")
	bridge := NewArtefactWorkflowBridge(nil, nil, nil, nil)

	assert.True(t, bridge.shouldBuildProfile(artefact, "minified"), "a desired profile with no variant is built")
	assert.False(t, bridge.shouldBuildProfile(artefact, "unknown"), "a profile that is not desired is not built")
}
