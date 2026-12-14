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

package union

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/registry/registry_dal/snapshot"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

const (
	baseArtefactID = "base-artefact"
	baseStorageKey = "blobs/base.bin"
)

var (
	errLayer = errors.New("layer failed")
)

type holdingOverlay struct {
	heldSince time.Time
	registry_domain.MockMetadataStore
}

func (o *holdingOverlay) LatestBlobGCHold(context.Context) (time.Time, bool, error) {
	return o.heldSince, true, nil
}

func TestStore_LatestBlobGCHold(t *testing.T) {
	t.Parallel()

	t.Run("asks an overlay that records holds", func(t *testing.T) {
		t.Parallel()
		heldSince := time.Unix(1_700_000_000, 0).UTC()
		store := &Store{base: nil, overlay: &holdingOverlay{heldSince: heldSince}}

		got, found, err := store.LatestBlobGCHold(t.Context())

		require.NoError(t, err)
		assert.True(t, found)
		assert.Equal(t, heldSince, got)
	})

	t.Run("reports no hold for an overlay without hold support", func(t *testing.T) {
		t.Parallel()
		store := &Store{base: nil, overlay: &registry_domain.MockMetadataStore{}}

		_, found, err := store.LatestBlobGCHold(t.Context())

		require.NoError(t, err)
		assert.False(t, found)
	})

	t.Run("reports no hold without an overlay", func(t *testing.T) {
		t.Parallel()
		store := &Store{base: nil, overlay: nil}

		_, found, err := store.LatestBlobGCHold(t.Context())

		require.NoError(t, err)
		assert.False(t, found)
	})
}

func newTestBase() *snapshot.Store {
	tags := registry_dto.TagsFromMap(map[string]string{"kind": "page"})
	return snapshot.New([]*registry_dto.ArtefactMeta{{
		ID:         baseArtefactID,
		SourcePath: "pages/index.pk",
		ActualVariants: []registry_dto.Variant{{
			VariantID:    "source",
			StorageKey:   baseStorageKey,
			Status:       registry_dto.VariantStatusReady,
			MetadataTags: tags,
		}},
	}})
}

func overlayArtefact(id, storageKey string) *registry_dto.ArtefactMeta {
	return &registry_dto.ArtefactMeta{
		ID: id,
		ActualVariants: []registry_dto.Variant{{
			VariantID:  "runtime",
			StorageKey: storageKey,
			Status:     registry_dto.VariantStatusReady,
		}},
	}
}

type failingBase struct {
	*snapshot.Store
}

func (failingBase) GetArtefact(context.Context, string) (*registry_dto.ArtefactMeta, error) {
	return nil, errLayer
}

func (failingBase) GetMultipleArtefacts(context.Context, []string) ([]*registry_dto.ArtefactMeta, error) {
	return nil, errLayer
}

func (failingBase) SearchArtefacts(context.Context, registry_domain.SearchQuery) ([]*registry_dto.ArtefactMeta, error) {
	return nil, errLayer
}

func (failingBase) SearchArtefactsByTagValues(context.Context, string, []string) ([]*registry_dto.ArtefactMeta, error) {
	return nil, errLayer
}

func (failingBase) FindArtefactByVariantStorageKey(context.Context, string) (*registry_dto.ArtefactMeta, error) {
	return nil, errLayer
}

func (failingBase) ListArtefactSummary(context.Context) ([]registry_domain.ArtefactSummary, error) {
	return nil, errLayer
}

func (failingBase) ListRecentArtefacts(context.Context, int) ([]registry_domain.ArtefactListItem, error) {
	return nil, errLayer
}

type inspectingOverlay struct {
	summaryErr error
	recent     []registry_domain.ArtefactListItem
	registry_domain.MockMetadataStore
}

func (o *inspectingOverlay) ListArtefactSummary(context.Context) ([]registry_domain.ArtefactSummary, error) {
	if o.summaryErr != nil {
		return nil, o.summaryErr
	}
	return []registry_domain.ArtefactSummary{{Status: "READY", Count: 2}}, nil
}

func (o *inspectingOverlay) ListVariantSummary(context.Context) ([]registry_domain.VariantSummary, error) {
	return []registry_domain.VariantSummary{{Status: "READY", Count: 3}}, nil
}

func (o *inspectingOverlay) ListRecentArtefacts(context.Context, int) ([]registry_domain.ArtefactListItem, error) {
	if o.summaryErr != nil {
		return nil, o.summaryErr
	}
	return o.recent, nil
}

func TestNew_ReturnsTheOverlayWithoutABase(t *testing.T) {
	t.Parallel()
	overlay := &registry_domain.MockMetadataStore{}

	assert.Same(t, overlay, New(nil, overlay))
	assert.IsType(t, &Store{}, New(newTestBase(), overlay))
}

func TestStore_GetArtefact(t *testing.T) {
	t.Parallel()

	t.Run("merges base and overlay variants", func(t *testing.T) {
		t.Parallel()
		overlay := &registry_domain.MockMetadataStore{GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
			return overlayArtefact(baseArtefactID, "blobs/runtime.bin"), nil
		}}
		store := New(newTestBase(), overlay)

		artefact, err := store.GetArtefact(t.Context(), baseArtefactID)

		require.NoError(t, err)
		assert.Len(t, artefact.ActualVariants, 2)
	})

	t.Run("serves the base when the overlay misses", func(t *testing.T) {
		t.Parallel()
		overlay := &registry_domain.MockMetadataStore{GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
			return nil, registry_domain.ErrArtefactNotFound
		}}

		artefact, err := New(newTestBase(), overlay).GetArtefact(t.Context(), baseArtefactID)

		require.NoError(t, err)
		assert.Equal(t, baseArtefactID, artefact.ID)
	})

	t.Run("reports not found when neither layer has it", func(t *testing.T) {
		t.Parallel()

		_, err := (&Store{base: newTestBase()}).GetArtefact(t.Context(), "missing")

		require.ErrorIs(t, err, registry_domain.ErrArtefactNotFound)
	})

	t.Run("returns overlay errors", func(t *testing.T) {
		t.Parallel()
		overlay := &registry_domain.MockMetadataStore{GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
			return nil, errLayer
		}}

		_, err := New(newTestBase(), overlay).GetArtefact(t.Context(), baseArtefactID)

		require.ErrorIs(t, err, errLayer)
	})

	t.Run("returns base errors", func(t *testing.T) {
		t.Parallel()
		store := &Store{base: failingBase{newTestBase()}}

		_, err := store.GetArtefact(t.Context(), baseArtefactID)

		require.ErrorIs(t, err, errLayer)
	})
}

func TestStore_GetArtefactForUpdate(t *testing.T) {
	t.Parallel()

	overlay := &registry_domain.MockMetadataStore{GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
		return overlayArtefact("overlay-only", "blobs/o.bin"), nil
	}}
	artefact, err := (&Store{base: newTestBase(), overlay: overlay}).GetArtefactForUpdate(t.Context(), "overlay-only")
	require.NoError(t, err)
	assert.Equal(t, "overlay-only", artefact.ID)

	_, err = (&Store{base: newTestBase()}).GetArtefactForUpdate(t.Context(), "missing")
	require.ErrorIs(t, err, registry_domain.ErrArtefactNotFound)

	failing := &registry_domain.MockMetadataStore{GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
		return nil, errLayer
	}}
	_, err = (&Store{base: newTestBase(), overlay: failing}).GetArtefactForUpdate(t.Context(), baseArtefactID)
	require.ErrorIs(t, err, errLayer)

	_, err = (&Store{base: failingBase{newTestBase()}}).GetArtefactForUpdate(t.Context(), baseArtefactID)
	require.ErrorIs(t, err, errLayer)
}

func TestStore_GetMultipleArtefacts(t *testing.T) {
	t.Parallel()

	overlay := &registry_domain.MockMetadataStore{GetMultipleArtefactsFunc: func(context.Context, []string) ([]*registry_dto.ArtefactMeta, error) {
		return []*registry_dto.ArtefactMeta{overlayArtefact("overlay-only", "blobs/o.bin"), nil}, nil
	}}
	store := New(newTestBase(), overlay)

	artefacts, err := store.GetMultipleArtefacts(t.Context(), []string{baseArtefactID, "overlay-only", baseArtefactID, "missing"})

	require.NoError(t, err)
	require.Len(t, artefacts, 2, "duplicates and missing IDs are skipped")
	assert.Equal(t, baseArtefactID, artefacts[0].ID)

	failing := &registry_domain.MockMetadataStore{GetMultipleArtefactsFunc: func(context.Context, []string) ([]*registry_dto.ArtefactMeta, error) {
		return nil, errLayer
	}}
	_, err = New(newTestBase(), failing).GetMultipleArtefacts(t.Context(), []string{baseArtefactID})
	require.ErrorIs(t, err, errLayer)

	_, err = (&Store{base: failingBase{newTestBase()}}).GetMultipleArtefacts(t.Context(), []string{baseArtefactID})
	require.ErrorIs(t, err, errLayer)
}

func TestStore_ListAllArtefactIDs(t *testing.T) {
	t.Parallel()

	overlay := &registry_domain.MockMetadataStore{ListAllArtefactIDsFunc: func(context.Context) ([]string, error) {
		return []string{"a-overlay", baseArtefactID}, nil
	}}
	ids, err := New(newTestBase(), overlay).ListAllArtefactIDs(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"a-overlay", baseArtefactID}, ids)

	ids, err = (&Store{base: newTestBase()}).ListAllArtefactIDs(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{baseArtefactID}, ids)

	failing := &registry_domain.MockMetadataStore{ListAllArtefactIDsFunc: func(context.Context) ([]string, error) { return nil, errLayer }}
	_, err = New(newTestBase(), failing).ListAllArtefactIDs(t.Context())
	require.ErrorIs(t, err, errLayer)
}

func TestStore_SearchArtefacts(t *testing.T) {
	t.Parallel()

	t.Run("merges matches from both layers", func(t *testing.T) {
		t.Parallel()
		overlay := &registry_domain.MockMetadataStore{
			SearchArtefactsFunc: func(context.Context, registry_domain.SearchQuery) ([]*registry_dto.ArtefactMeta, error) {
				return []*registry_dto.ArtefactMeta{overlayArtefact("overlay-only", "blobs/o.bin")}, nil
			},
			GetMultipleArtefactsFunc: func(context.Context, []string) ([]*registry_dto.ArtefactMeta, error) {
				return []*registry_dto.ArtefactMeta{overlayArtefact("overlay-only", "blobs/o.bin")}, nil
			},
		}

		results, err := New(newTestBase(), overlay).SearchArtefacts(t.Context(), registry_domain.SearchQuery{SimpleTagQuery: map[string]string{"kind": "page"}})

		require.NoError(t, err)
		assert.Len(t, results, 2)
	})

	t.Run("reports unsupported when no layer can search", func(t *testing.T) {
		t.Parallel()

		_, err := (&Store{base: newTestBase()}).SearchArtefacts(t.Context(), registry_domain.SearchQuery{RawRediSearchQuery: "@kind:{page}"})

		require.ErrorIs(t, err, registry_domain.ErrSearchUnsupported)
	})

	t.Run("returns layer errors", func(t *testing.T) {
		t.Parallel()
		_, err := (&Store{base: failingBase{newTestBase()}}).SearchArtefacts(t.Context(), registry_domain.SearchQuery{})
		require.ErrorIs(t, err, errLayer)

		overlay := &registry_domain.MockMetadataStore{SearchArtefactsFunc: func(context.Context, registry_domain.SearchQuery) ([]*registry_dto.ArtefactMeta, error) {
			return nil, errLayer
		}}
		_, err = New(newTestBase(), overlay).SearchArtefacts(t.Context(), registry_domain.SearchQuery{})
		require.ErrorIs(t, err, errLayer)
	})
}

func TestStore_SearchArtefactsByTagValues(t *testing.T) {
	t.Parallel()

	results, err := (&Store{base: newTestBase()}).SearchArtefactsByTagValues(t.Context(), "kind", []string{"page"})
	require.NoError(t, err)
	assert.Len(t, results, 1)

	overlay := &registry_domain.MockMetadataStore{SearchArtefactsByTagValuesFunc: func(context.Context, string, []string) ([]*registry_dto.ArtefactMeta, error) {
		return nil, errLayer
	}}
	_, err = New(newTestBase(), overlay).SearchArtefactsByTagValues(t.Context(), "kind", []string{"page"})
	require.ErrorIs(t, err, errLayer)

	_, err = (&Store{base: failingBase{newTestBase()}}).SearchArtefactsByTagValues(t.Context(), "kind", nil)
	require.ErrorIs(t, err, errLayer)
}

func TestStore_FindArtefactByVariantStorageKey(t *testing.T) {
	t.Parallel()

	artefact, err := (&Store{base: newTestBase()}).FindArtefactByVariantStorageKey(t.Context(), baseStorageKey)
	require.NoError(t, err)
	assert.Equal(t, baseArtefactID, artefact.ID)

	_, err = (&Store{base: newTestBase()}).FindArtefactByVariantStorageKey(t.Context(), "blobs/unknown.bin")
	require.ErrorIs(t, err, registry_domain.ErrArtefactNotFound)

	overlay := &registry_domain.MockMetadataStore{
		FindArtefactByVariantStorageKeyFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
			return overlayArtefact("overlay-only", "blobs/o.bin"), nil
		},
		GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
			return overlayArtefact("overlay-only", "blobs/o.bin"), nil
		},
	}
	artefact, err = New(newTestBase(), overlay).FindArtefactByVariantStorageKey(t.Context(), "blobs/o.bin")
	require.NoError(t, err)
	assert.Equal(t, "overlay-only", artefact.ID)

	failing := &registry_domain.MockMetadataStore{FindArtefactByVariantStorageKeyFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
		return nil, errLayer
	}}
	_, err = New(newTestBase(), failing).FindArtefactByVariantStorageKey(t.Context(), "blobs/o.bin")
	require.ErrorIs(t, err, errLayer)

	_, err = (&Store{base: failingBase{newTestBase()}}).FindArtefactByVariantStorageKey(t.Context(), baseStorageKey)
	require.ErrorIs(t, err, errLayer)
}

func TestStore_WritesWithoutAnOverlayAreReadOnly(t *testing.T) {
	t.Parallel()
	store := &Store{base: newTestBase()}

	hints, err := store.PopGCHints(t.Context(), 10)
	require.NoError(t, err)
	assert.Nil(t, hints)

	require.ErrorIs(t, store.AtomicUpdate(t.Context(), nil), registry_domain.ErrReadOnlyStore)
	_, err = store.IncrementBlobRefCount(t.Context(), registry_domain.BlobReference{StorageKey: "blobs/x.bin"})
	require.ErrorIs(t, err, registry_domain.ErrReadOnlyStore)
	_, _, err = store.DecrementBlobRefCount(t.Context(), "blobs/x.bin")
	require.ErrorIs(t, err, registry_domain.ErrReadOnlyStore)
	count, err := store.GetBlobRefCount(t.Context(), "blobs/x.bin")
	require.NoError(t, err)
	assert.Zero(t, count)
	require.ErrorIs(t, store.RunAtomic(t.Context(), func(context.Context, registry_domain.MetadataStore) error { return nil }), registry_domain.ErrReadOnlyStore)
	require.NoError(t, store.Close())
}

func TestStore_BlobReferencesOwnedByTheBaseStayPinned(t *testing.T) {
	t.Parallel()
	store := &Store{base: newTestBase(), overlay: &registry_domain.MockMetadataStore{}}

	count, err := store.IncrementBlobRefCount(t.Context(), registry_domain.BlobReference{StorageKey: baseStorageKey})
	require.NoError(t, err)
	assert.Equal(t, 1, count)

	count, deleted, err := store.DecrementBlobRefCount(t.Context(), baseStorageKey)
	require.NoError(t, err)
	assert.Equal(t, 1, count)
	assert.False(t, deleted)

	count, err = store.GetBlobRefCount(t.Context(), baseStorageKey)
	require.NoError(t, err)
	assert.Equal(t, 1, count)
}

func TestStore_DelegatesOverlayWrites(t *testing.T) {
	t.Parallel()

	var updated []registry_dto.AtomicAction
	overlay := &registry_domain.MockMetadataStore{
		PopGCHintsFunc: func(context.Context, int) ([]registry_dto.GCHint, error) {
			return []registry_dto.GCHint{{StorageKey: "blobs/old.bin"}}, nil
		},
		AtomicUpdateFunc: func(_ context.Context, actions []registry_dto.AtomicAction) error {
			updated = actions
			return nil
		},
		IncrementBlobRefCountFunc: func(context.Context, registry_domain.BlobReference) (int, error) { return 2, nil },
		DecrementBlobRefCountFunc: func(context.Context, string) (int, bool, error) { return 0, true, nil },
		GetBlobRefCountFunc:       func(context.Context, string) (int, error) { return 5, nil },
		RunAtomicFunc: func(ctx context.Context, fn func(context.Context, registry_domain.MetadataStore) error) error {
			return fn(ctx, &registry_domain.MockMetadataStore{})
		},
		CloseFunc: func() error { return errLayer },
	}
	store := New(newTestBase(), overlay)

	hints, err := store.PopGCHints(t.Context(), 1)
	require.NoError(t, err)
	assert.Len(t, hints, 1)

	baseCopy := overlayArtefact(baseArtefactID, baseStorageKey)
	require.NoError(t, store.AtomicUpdate(t.Context(), []registry_dto.AtomicAction{
		{Type: registry_dto.ActionTypeUpsertArtefact, ArtefactID: baseArtefactID, Artefact: baseCopy},
		{Type: registry_dto.ActionTypeAddGCHints},
	}))
	require.Len(t, updated, 2)
	assert.Equal(t, registry_dto.ActionTypeAddGCHints, updated[1].Type)

	count, err := store.IncrementBlobRefCount(t.Context(), registry_domain.BlobReference{StorageKey: "blobs/o.bin"})
	require.NoError(t, err)
	assert.Equal(t, 2, count)
	_, deleted, err := store.DecrementBlobRefCount(t.Context(), "blobs/o.bin")
	require.NoError(t, err)
	assert.True(t, deleted)
	count, err = store.GetBlobRefCount(t.Context(), "blobs/o.bin")
	require.NoError(t, err)
	assert.Equal(t, 5, count)

	require.NoError(t, store.RunAtomic(t.Context(), func(_ context.Context, transactionStore registry_domain.MetadataStore) error {
		assert.IsType(t, &Store{}, transactionStore, "the transaction still sees the union")
		return nil
	}))
	require.ErrorIs(t, store.Close(), errLayer)
}

func TestStore_AtomicUpdateReturnsBaseErrors(t *testing.T) {
	t.Parallel()
	store := &Store{base: failingBase{newTestBase()}, overlay: &registry_domain.MockMetadataStore{}}

	err := store.AtomicUpdate(t.Context(), []registry_dto.AtomicAction{
		{Type: registry_dto.ActionTypeUpsertArtefact, ArtefactID: baseArtefactID, Artefact: overlayArtefact(baseArtefactID, baseStorageKey)},
	})

	require.ErrorIs(t, err, errLayer)
}

func TestStore_Summaries(t *testing.T) {
	t.Parallel()
	store := &Store{base: newTestBase(), overlay: &inspectingOverlay{}}

	artefacts, err := store.ListArtefactSummary(t.Context())
	require.NoError(t, err)
	assert.NotEmpty(t, artefacts)

	variants, err := store.ListVariantSummary(t.Context())
	require.NoError(t, err)
	assert.NotEmpty(t, variants)

	withoutInspector, err := (&Store{base: newTestBase(), overlay: &registry_domain.MockMetadataStore{}}).ListVariantSummary(t.Context())
	require.NoError(t, err)
	assert.NotEmpty(t, withoutInspector)

	_, err = (&Store{base: newTestBase(), overlay: &inspectingOverlay{summaryErr: errLayer}}).ListArtefactSummary(t.Context())
	require.ErrorIs(t, err, errLayer)

	_, err = (&Store{base: failingBase{newTestBase()}}).ListArtefactSummary(t.Context())
	require.ErrorIs(t, err, errLayer)
}

func TestStore_ListRecentArtefacts(t *testing.T) {
	t.Parallel()
	overlay := &inspectingOverlay{recent: []registry_domain.ArtefactListItem{
		{ID: baseArtefactID, UpdatedAt: 1 << 40},
		{ID: "overlay-only", UpdatedAt: 1 << 41},
	}}

	items, err := (&Store{base: newTestBase(), overlay: overlay}).ListRecentArtefacts(t.Context(), 1)
	require.NoError(t, err)
	require.Len(t, items, 1, "the limit applies after merging")
	assert.Equal(t, "overlay-only", items[0].ID)

	items, err = (&Store{base: newTestBase(), overlay: overlay}).ListRecentArtefacts(t.Context(), 0)
	require.NoError(t, err)
	assert.Len(t, items, 2)

	_, err = (&Store{base: newTestBase(), overlay: &inspectingOverlay{summaryErr: errLayer}}).ListRecentArtefacts(t.Context(), 5)
	require.ErrorIs(t, err, errLayer)

	_, err = (&Store{base: failingBase{newTestBase()}}).ListRecentArtefacts(t.Context(), 5)
	require.ErrorIs(t, err, errLayer)
}
