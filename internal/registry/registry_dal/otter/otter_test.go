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

package otter

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

func newTestDAL(t *testing.T) *DAL {
	t.Helper()
	dal, err := NewOtterDAL(Config{Capacity: 1000})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dal.Close()) })
	d, ok := dal.(*DAL)
	require.True(t, ok)
	return d
}

func makeArtefact(id string, variantKeys ...string) *registry_dto.ArtefactMeta {
	now := time.Now()
	variants := make([]registry_dto.Variant, len(variantKeys))
	for i, key := range variantKeys {
		variants[i] = registry_dto.Variant{
			VariantID:  "v-" + key,
			StorageKey: key,
			MimeType:   "image/png",
			CreatedAt:  now,
			Status:     registry_dto.VariantStatusReady,
		}
	}
	return &registry_dto.ArtefactMeta{
		ID:             id,
		SourcePath:     "/test/" + id,
		CreatedAt:      now,
		UpdatedAt:      now,
		ActualVariants: variants,
	}
}

func TestRunAtomic_CommitPreservesMutations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		setup  func(t *testing.T, dal *DAL)
		action func(ctx context.Context, store registry_domain.MetadataStore) error
		verify func(t *testing.T, dal *DAL)
	}{
		{
			name: "upsert artefact persists after commit",
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				return store.AtomicUpdate(ctx, []registry_dto.AtomicAction{
					{Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact("art-1", "sk-1")},
				})
			},
			verify: func(t *testing.T, dal *DAL) {
				art, err := dal.GetArtefact(context.Background(), "art-1")
				require.NoError(t, err)
				assert.Equal(t, "art-1", art.ID)
			},
		},
		{
			name: "delete artefact persists after commit",
			setup: func(t *testing.T, dal *DAL) {
				ctx := context.Background()
				require.NoError(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{{Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact("art-del", "sk-del")}}))
			},
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				return store.AtomicUpdate(ctx, []registry_dto.AtomicAction{
					{Type: registry_dto.ActionTypeDeleteArtefact, ArtefactID: "art-del"},
				})
			},
			verify: func(t *testing.T, dal *DAL) {
				_, err := dal.GetArtefact(context.Background(), "art-del")
				assert.ErrorIs(t, err, registry_domain.ErrArtefactNotFound)
			},
		},
		{
			name: "increment blob ref count persists after commit",
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				count, err := store.IncrementBlobRefCount(ctx, registry_domain.BlobReference{
					StorageKey: "blob-1",
				})
				if err != nil {
					return err
				}
				if count != 1 {
					return errors.New("expected ref count 1")
				}
				return nil
			},
			verify: func(t *testing.T, dal *DAL) {
				count, err := dal.GetBlobRefCount(context.Background(), "blob-1")
				require.NoError(t, err)
				assert.Equal(t, 1, count)
			},
		},
		{
			name: "decrement blob ref count persists after commit",
			setup: func(t *testing.T, dal *DAL) {
				_, err := dal.IncrementBlobRefCount(context.Background(), registry_domain.BlobReference{
					StorageKey: "blob-dec",
				})
				require.NoError(t, err)
				_, err = dal.IncrementBlobRefCount(context.Background(), registry_domain.BlobReference{
					StorageKey: "blob-dec",
				})
				require.NoError(t, err)
			},
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				count, _, err := store.DecrementBlobRefCount(ctx, "blob-dec")
				if err != nil {
					return err
				}
				if count != 1 {
					return errors.New("expected ref count 1")
				}
				return nil
			},
			verify: func(t *testing.T, dal *DAL) {
				count, err := dal.GetBlobRefCount(context.Background(), "blob-dec")
				require.NoError(t, err)
				assert.Equal(t, 1, count)
			},
		},
		{
			name: "add gc hints persists after commit",
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				return store.AtomicUpdate(ctx, []registry_dto.AtomicAction{
					{
						Type: registry_dto.ActionTypeAddGCHints,
						GCHints: []registry_dto.GCHint{
							{BackendID: "local", StorageKey: "gc-1"},
						},
					},
				})
			},
			verify: func(t *testing.T, dal *DAL) {
				hints, err := dal.PopGCHints(context.Background(), 10)
				require.NoError(t, err)
				require.Len(t, hints, 1)
				assert.Equal(t, "gc-1", hints[0].StorageKey)
			},
		},
		{
			name: "variant key index updated after commit",
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				return store.AtomicUpdate(ctx, []registry_dto.AtomicAction{
					{Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact("art-vk", "vk-1")},
				})
			},
			verify: func(t *testing.T, dal *DAL) {
				art, err := dal.FindArtefactByVariantStorageKey(context.Background(), "vk-1")
				require.NoError(t, err)
				assert.Equal(t, "art-vk", art.ID)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dal := newTestDAL(t)
			ctx := context.Background()

			if tt.setup != nil {
				tt.setup(t, dal)
			}

			err := dal.RunAtomic(ctx, tt.action)
			require.NoError(t, err)
			tt.verify(t, dal)
		})
	}
}

func TestRunAtomic_RollbackRestoresState(t *testing.T) {
	t.Parallel()

	errRollback := errors.New("deliberate rollback")

	tests := []struct {
		name   string
		setup  func(t *testing.T, dal *DAL)
		action func(ctx context.Context, store registry_domain.MetadataStore) error
		verify func(t *testing.T, dal *DAL)
	}{
		{
			name: "upsert artefact rolled back",
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				_ = store.AtomicUpdate(ctx, []registry_dto.AtomicAction{
					{Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact("art-rb", "sk-rb")},
				})
				return errRollback
			},
			verify: func(t *testing.T, dal *DAL) {
				_, err := dal.GetArtefact(context.Background(), "art-rb")
				assert.ErrorIs(t, err, registry_domain.ErrArtefactNotFound)
			},
		},
		{
			name: "delete artefact rolled back",
			setup: func(t *testing.T, dal *DAL) {
				ctx := context.Background()
				require.NoError(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{{Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact("art-keep", "sk-keep")}}))
			},
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				_ = store.AtomicUpdate(ctx, []registry_dto.AtomicAction{
					{Type: registry_dto.ActionTypeDeleteArtefact, ArtefactID: "art-keep"},
				})
				return errRollback
			},
			verify: func(t *testing.T, dal *DAL) {
				art, err := dal.GetArtefact(context.Background(), "art-keep")
				require.NoError(t, err)
				assert.Equal(t, "art-keep", art.ID)
			},
		},
		{
			name: "increment blob ref count rolled back",
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				_, _ = store.IncrementBlobRefCount(ctx, registry_domain.BlobReference{
					StorageKey: "blob-rb",
				})
				return errRollback
			},
			verify: func(t *testing.T, dal *DAL) {
				count, err := dal.GetBlobRefCount(context.Background(), "blob-rb")
				require.NoError(t, err)
				assert.Equal(t, 0, count)
			},
		},
		{
			name: "decrement blob ref count rolled back",
			setup: func(t *testing.T, dal *DAL) {
				_, err := dal.IncrementBlobRefCount(context.Background(), registry_domain.BlobReference{
					StorageKey: "blob-dec-rb",
				})
				require.NoError(t, err)
				_, err = dal.IncrementBlobRefCount(context.Background(), registry_domain.BlobReference{
					StorageKey: "blob-dec-rb",
				})
				require.NoError(t, err)
			},
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				_, _, _ = store.DecrementBlobRefCount(ctx, "blob-dec-rb")
				return errRollback
			},
			verify: func(t *testing.T, dal *DAL) {
				count, err := dal.GetBlobRefCount(context.Background(), "blob-dec-rb")
				require.NoError(t, err)
				assert.Equal(t, 2, count)
			},
		},
		{
			name: "decrement to zero rolled back restores blob",
			setup: func(t *testing.T, dal *DAL) {
				_, err := dal.IncrementBlobRefCount(context.Background(), registry_domain.BlobReference{
					StorageKey: "blob-zero-rb",
				})
				require.NoError(t, err)
			},
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				_, shouldDelete, _ := store.DecrementBlobRefCount(ctx, "blob-zero-rb")
				if !shouldDelete {
					return errors.New("expected shouldDelete=true")
				}
				return errRollback
			},
			verify: func(t *testing.T, dal *DAL) {
				count, err := dal.GetBlobRefCount(context.Background(), "blob-zero-rb")
				require.NoError(t, err)
				assert.Equal(t, 1, count)
			},
		},
		{
			name: "gc hints rolled back",
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				_ = store.AtomicUpdate(ctx, []registry_dto.AtomicAction{
					{
						Type: registry_dto.ActionTypeAddGCHints,
						GCHints: []registry_dto.GCHint{
							{BackendID: "local", StorageKey: "gc-rb"},
						},
					},
				})
				return errRollback
			},
			verify: func(t *testing.T, dal *DAL) {
				hints, err := dal.PopGCHints(context.Background(), 10)
				require.NoError(t, err)
				assert.Empty(t, hints)
			},
		},
		{
			name: "variant key index rolled back after upsert",
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				_ = store.AtomicUpdate(ctx, []registry_dto.AtomicAction{
					{Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact("art-vk-rb", "vk-rb")},
				})
				return errRollback
			},
			verify: func(t *testing.T, dal *DAL) {
				_, err := dal.FindArtefactByVariantStorageKey(context.Background(), "vk-rb")
				assert.ErrorIs(t, err, registry_domain.ErrArtefactNotFound)
			},
		},
		{
			name: "variant key index rolled back after delete",
			setup: func(t *testing.T, dal *DAL) {
				ctx := context.Background()
				require.NoError(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{{Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact("art-vk-del", "vk-del")}}))
			},
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {
				_ = store.AtomicUpdate(ctx, []registry_dto.AtomicAction{
					{Type: registry_dto.ActionTypeDeleteArtefact, ArtefactID: "art-vk-del"},
				})
				return errRollback
			},
			verify: func(t *testing.T, dal *DAL) {
				art, err := dal.FindArtefactByVariantStorageKey(context.Background(), "vk-del")
				require.NoError(t, err)
				assert.Equal(t, "art-vk-del", art.ID)
			},
		},
		{
			name: "multiple mutations rolled back atomically",
			setup: func(t *testing.T, dal *DAL) {
				ctx := context.Background()
				require.NoError(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{{Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact("art-multi", "sk-multi")}}))
				_, err := dal.IncrementBlobRefCount(ctx, registry_domain.BlobReference{
					StorageKey: "blob-multi",
				})
				require.NoError(t, err)
			},
			action: func(ctx context.Context, store registry_domain.MetadataStore) error {

				_ = store.AtomicUpdate(ctx, []registry_dto.AtomicAction{
					{Type: registry_dto.ActionTypeDeleteArtefact, ArtefactID: "art-multi"},
				})

				_ = store.AtomicUpdate(ctx, []registry_dto.AtomicAction{
					{Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact("art-new", "sk-new")},
				})

				_, _ = store.IncrementBlobRefCount(ctx, registry_domain.BlobReference{
					StorageKey: "blob-new",
				})
				_, _, _ = store.DecrementBlobRefCount(ctx, "blob-multi")

				_ = store.AtomicUpdate(ctx, []registry_dto.AtomicAction{
					{
						Type:    registry_dto.ActionTypeAddGCHints,
						GCHints: []registry_dto.GCHint{{BackendID: "local", StorageKey: "gc-multi"}},
					},
				})
				return errRollback
			},
			verify: func(t *testing.T, dal *DAL) {
				ctx := context.Background()

				art, err := dal.GetArtefact(ctx, "art-multi")
				require.NoError(t, err)
				assert.Equal(t, "art-multi", art.ID)

				_, err = dal.GetArtefact(ctx, "art-new")
				assert.ErrorIs(t, err, registry_domain.ErrArtefactNotFound)

				count, err := dal.GetBlobRefCount(ctx, "blob-multi")
				require.NoError(t, err)
				assert.Equal(t, 1, count)

				count, err = dal.GetBlobRefCount(ctx, "blob-new")
				require.NoError(t, err)
				assert.Equal(t, 0, count)

				hints, err := dal.PopGCHints(ctx, 10)
				require.NoError(t, err)
				assert.Empty(t, hints)

				_, err = dal.FindArtefactByVariantStorageKey(ctx, "sk-multi")
				require.NoError(t, err)
				_, err = dal.FindArtefactByVariantStorageKey(ctx, "sk-new")
				assert.ErrorIs(t, err, registry_domain.ErrArtefactNotFound)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dal := newTestDAL(t)
			ctx := context.Background()

			if tt.setup != nil {
				tt.setup(t, dal)
			}

			err := dal.RunAtomic(ctx, tt.action)
			assert.Error(t, err)
			tt.verify(t, dal)
		})
	}
}

func TestRunAtomic_ReadsReflectMutationsWithinTransaction(t *testing.T) {
	t.Parallel()

	dal := newTestDAL(t)
	ctx := context.Background()

	err := dal.RunAtomic(ctx, func(ctx context.Context, store registry_domain.MetadataStore) error {

		_ = store.AtomicUpdate(ctx, []registry_dto.AtomicAction{
			{Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact("art-read", "sk-read")},
		})

		art, err := store.GetArtefact(ctx, "art-read")
		require.NoError(t, err)
		assert.Equal(t, "art-read", art.ID)

		_, err = store.IncrementBlobRefCount(ctx, registry_domain.BlobReference{
			StorageKey: "blob-read",
		})
		require.NoError(t, err)

		count, err := store.GetBlobRefCount(ctx, "blob-read")
		require.NoError(t, err)
		assert.Equal(t, 1, count)

		return nil
	})
	require.NoError(t, err)
}

func TestRunAtomic_NestedTransactionReturnsError(t *testing.T) {
	t.Parallel()

	dal := newTestDAL(t)
	ctx := context.Background()

	err := dal.RunAtomic(ctx, func(ctx context.Context, store registry_domain.MetadataStore) error {
		return store.RunAtomic(ctx, func(ctx context.Context, _ registry_domain.MetadataStore) error {
			return nil
		})
	})
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "nested transactions are not supported")
}

func TestRunAtomic_EmptyTransactionIsNoOp(t *testing.T) {
	t.Parallel()

	dal := newTestDAL(t)
	ctx := context.Background()

	require.NoError(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{{Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact("art-empty", "sk-empty")}}))

	err := dal.RunAtomic(ctx, func(_ context.Context, _ registry_domain.MetadataStore) error {
		return nil
	})
	require.NoError(t, err)

	art, err := dal.GetArtefact(ctx, "art-empty")
	require.NoError(t, err)
	assert.Equal(t, "art-empty", art.ID)
}

func TestRunAtomic_TransactionCloseDoesNotCloseParent(t *testing.T) {
	t.Parallel()

	dal := newTestDAL(t)
	ctx := context.Background()

	err := dal.RunAtomic(ctx, func(_ context.Context, store registry_domain.MetadataStore) error {
		return store.Close()
	})
	require.NoError(t, err)

	_, err = dal.GetArtefact(ctx, "nonexistent")
	assert.ErrorIs(t, err, registry_domain.ErrArtefactNotFound)
}

func TestDAL_OwnsBuildLayers(t *testing.T) {
	t.Parallel()

	assert.True(t, newTestDAL(t).OwnsBuildLayers(),
		"the in-process store is private to generation, so build writes own its layers")
}

func TestRestoreBlobReferences(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dal := newTestDAL(t)
	first := makeArtefact("script", "source/shared.js", "minified/script.js")
	first.ActualVariants[1].Chunks = []registry_dto.VariantChunk{{StorageKey: "chunk/shared"}, {StorageKey: "chunk/end"}}
	second := makeArtefact("other", "source/shared.js")
	second.ActualVariants[0].Chunks = []registry_dto.VariantChunk{{StorageKey: "chunk/shared"}}
	require.NoError(t, dal.artefacts.Set(ctx, first.ID, first))
	require.NoError(t, dal.artefacts.Set(ctx, second.ID, second))

	cache := dal.artefacts
	for range 2 {
		restored, err := Restore(ctx, cache, 0)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, restored.Close()) })
		dal = restored
		for key, want := range map[string]int{
			"source/shared.js": 2, "minified/script.js": 1, "chunk/shared": 2, "chunk/end": 1, "missing": 0,
		} {
			count, err := dal.GetBlobRefCount(ctx, key)
			require.NoError(t, err)
			require.Equal(t, want, count, key)
		}
	}
	for _, key := range []string{"source/shared.js", "chunk/shared"} {
		count, obsolete, err := dal.DecrementBlobRefCount(ctx, key)
		require.NoError(t, err)
		require.False(t, obsolete)
		require.Equal(t, 1, count)
		count, obsolete, err = dal.DecrementBlobRefCount(ctx, key)
		require.NoError(t, err)
		require.True(t, obsolete)
		require.Zero(t, count)
	}
}

func TestRestoreInvalidRegistry(t *testing.T) {
	t.Parallel()
	cache := newTestDAL(t).artefacts

	recovered, err := Restore(t.Context(), nil, 0)
	require.Nil(t, recovered)
	require.ErrorIs(t, err, errInvalidRecovery)

	cancelled, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("recovery cancelled")
	cancel(cause)
	recovered, err = Restore(cancelled, cache, 0)
	require.Nil(t, recovered)
	require.ErrorIs(t, err, cause)

	require.NoError(t, cache.Set(t.Context(), "wrong", makeArtefact("actual", "source/key")))
	recovered, err = Restore(t.Context(), cache, 0)
	require.Nil(t, recovered)
	require.ErrorIs(t, err, errInvalidRecovery)
}

func TestSharedVariantAfterDeletion(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dal := newTestDAL(t)
	for _, id := range []string{"a", "b"} {
		require.NoError(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{{
			Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact(id, "shared"),
		}}))
	}
	require.NoError(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{{
		Type: registry_dto.ActionTypeDeleteArtefact, ArtefactID: "b",
	}}))
	got, err := dal.FindArtefactByVariantStorageKey(ctx, "shared")
	require.NoError(t, err)
	require.Equal(t, "a", got.ID)
}

func TestPublishedMetadataIsIndependent(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dal := newTestDAL(t)
	meta := makeArtefact("test", "key")
	require.NoError(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{{Type: registry_dto.ActionTypeUpsertArtefact, Artefact: meta}}))
	meta.ActualVariants[0].StorageKey = "external"
	saved, err := dal.GetArtefact(ctx, "test")
	require.NoError(t, err)
	require.Equal(t, "key", saved.ActualVariants[0].StorageKey)
	stored, err := dal.FindArtefactByVariantStorageKey(ctx, "key")
	require.NoError(t, err)
	stored.ActualVariants[0].StorageKey = "result"
	saved, err = dal.GetArtefact(ctx, "test")
	require.NoError(t, err)
	require.Equal(t, "key", saved.ActualVariants[0].StorageKey)
}

func TestRestoreQueries(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cache := newTestDAL(t).artefacts
	first := makeArtefact("first", "main", "preview")
	first.DesiredProfiles = []registry_dto.NamedProfile{{Profile: registry_dto.DesiredProfile{
		ResultingTags: registry_dto.TagsFromMap(map[string]string{"lang": "日本語"}),
	}}}
	first.ActualVariants[0].MetadataTags = registry_dto.TagsFromMap(map[string]string{"ext": "go"})
	first.ActualVariants[0].Chunks = []registry_dto.VariantChunk{{StorageKey: "chunk"}}
	first.ActualVariants[1].SizeBytes = 38
	second := makeArtefact("second", "aux")
	second.UpdatedAt = first.UpdatedAt.Add(-time.Second)
	require.NoError(t, cache.Set(ctx, first.ID, first))
	require.NoError(t, cache.Set(ctx, second.ID, second))
	dal, err := Restore(ctx, cache, 0)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dal.Close()) })
	checkRestoredQueries(t, ctx, dal)
	require.NoError(t, dal.RunAtomic(ctx, func(ctx context.Context, store registry_domain.MetadataStore) error {
		checkRestoredQueries(t, ctx, store)
		return nil
	}))
	recent, err := dal.ListRecentArtefacts(ctx, 1)
	require.NoError(t, err)
	require.Len(t, recent, 1)
	require.Equal(t, "first", recent[0].ID)
	require.EqualValues(t, 38, recent[0].TotalSize)
	artefacts, err := dal.ListArtefactSummary(ctx)
	require.NoError(t, err)
	require.Len(t, artefacts, 1)
	require.EqualValues(t, 2, artefacts[0].Count)
	variants, err := dal.ListVariantSummary(ctx)
	require.NoError(t, err)
	require.Len(t, variants, 1)
	require.EqualValues(t, 3, variants[0].Count)
}

func checkRestoredQueries(t *testing.T, ctx context.Context, store registry_domain.MetadataStore) {
	t.Helper()
	ids, err := store.ListAllArtefactIDs(ctx)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"first", "second"}, ids)
	batch, err := store.GetMultipleArtefacts(ctx, []string{"second", "absent", "first"})
	require.NoError(t, err)
	require.Len(t, batch, 2)
	require.Equal(t, "second", batch[0].ID)
	query := registry_domain.SearchQuery{SimpleTagQuery: map[string]string{"lang": "日本語", "ext": "go"}}
	results, err := store.SearchArtefacts(ctx, query)
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, "first", results[0].ID)
	results[0].ID = "edited"
	tagged, err := store.SearchArtefactsByTagValues(ctx, "ext", []string{"go", "js", "go"})
	require.NoError(t, err)
	require.Len(t, tagged, 1)
	require.Equal(t, "first", tagged[0].ID)
	tagged[0].ID = "edited"
	for _, key := range []string{"chunk", "main", "preview"} {
		found, err := store.FindArtefactByVariantStorageKey(ctx, key)
		require.NoError(t, err)
		require.Equal(t, "first", found.ID)
	}
	_, err = store.FindArtefactByVariantStorageKey(ctx, "missing")
	require.ErrorIs(t, err, registry_domain.ErrArtefactNotFound)
	query.SimpleTagQuery["ext"] = "unknown"
	results, err = store.SearchArtefacts(ctx, query)
	require.NoError(t, err)
	require.Empty(t, results)
}

func TestHintPagesAndRollback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dal := newTestDAL(t)
	hints := make([]registry_dto.GCHint, registry_dto.MaxGCHintPageSize+1)
	hints[0].StorageKey = "first"
	hints[len(hints)-1].StorageKey = "last"
	require.NoError(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{{Type: registry_dto.ActionTypeAddGCHints, GCHints: hints}}))
	rollback := errors.New("abort")
	err := dal.RunAtomic(ctx, func(ctx context.Context, store registry_domain.MetadataStore) error {
		got, err := store.PopGCHints(ctx, 0)
		require.NoError(t, err)
		require.Len(t, got, registry_dto.DefaultGCBatchSize)
		require.Equal(t, "first", got[0].StorageKey)
		require.NoError(t, store.AtomicUpdate(ctx, []registry_dto.AtomicAction{{Type: registry_dto.ActionTypeAddGCHints, GCHints: got}}))
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	page, err := dal.PopGCHints(ctx, len(hints)+5)
	require.NoError(t, err)
	require.Len(t, page, registry_dto.MaxGCHintPageSize)
	require.Equal(t, "first", page[0].StorageKey)
	page, err = dal.PopGCHints(ctx, -1)
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, "last", page[0].StorageKey)
	require.Nil(t, dal.gcHints)
}

type registryFaults struct {
	cache_domain.ProviderPort[string, *registry_dto.ArtefactMeta]
	readErr, writeErr, removeErr, commitErr, rollbackErr error
}

type faultyTransaction struct {
	cache_domain.TransactionCache[string, *registry_dto.ArtefactMeta]
	faults *registryFaults
}

func (f *registryFaults) BeginTransaction(ctx context.Context) cache_domain.TransactionCache[string, *registry_dto.ArtefactMeta] {
	return &faultyTransaction{TransactionCache: cache_domain.BeginTransaction(ctx, f.ProviderPort), faults: f}
}

func (tx *faultyTransaction) GetIfPresent(ctx context.Context, key string) (*registry_dto.ArtefactMeta, bool, error) {
	if tx.faults.readErr != nil {
		return nil, false, tx.faults.readErr
	}
	return tx.TransactionCache.GetIfPresent(ctx, key)
}

func (tx *faultyTransaction) Set(ctx context.Context, key string, meta *registry_dto.ArtefactMeta, tags ...string) error {
	if tx.faults.writeErr != nil {
		return tx.faults.writeErr
	}
	return tx.TransactionCache.Set(ctx, key, meta, tags...)
}

func (tx *faultyTransaction) Invalidate(ctx context.Context, key string) error {
	if tx.faults.removeErr != nil {
		return tx.faults.removeErr
	}
	return tx.TransactionCache.Invalidate(ctx, key)
}

func (tx *faultyTransaction) Commit(ctx context.Context) error {
	if tx.faults.commitErr != nil {
		return tx.faults.commitErr
	}
	return tx.TransactionCache.Commit(ctx)
}

func (tx *faultyTransaction) Rollback(ctx context.Context) error {
	return errors.Join(tx.TransactionCache.Rollback(ctx), tx.faults.rollbackErr)
}

func TestRegistryTransactionFailures(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	meta := makeArtefact("first", "file")
	meta.ActualVariants[0].MetadataTags = registry_dto.TagsFromMap(map[string]string{"kind": "script"})
	faults := &registryFaults{ProviderPort: newTestDAL(t).artefacts}
	require.NoError(t, faults.Set(ctx, meta.ID, meta))
	dal, err := Restore(ctx, faults, 1)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dal.Close()) })
	require.NoError(t, dal.HealthCheck(ctx))
	change := registry_dto.AtomicAction{Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact(meta.ID, "changed")}
	remove := registry_dto.AtomicAction{Type: registry_dto.ActionTypeDeleteArtefact, ArtefactID: meta.ID}
	add := registry_dto.AtomicAction{Type: registry_dto.ActionTypeAddGCHints, GCHints: []registry_dto.GCHint{{StorageKey: "pending"}}}
	for _, action := range []registry_dto.AtomicAction{{}, {Type: registry_dto.ActionTypeDeleteArtefact},
		{Type: registry_dto.ActionTypeUpsertArtefact}, {Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact("")}} {
		require.ErrorIs(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{action}), errInvalidAction)
	}
	require.ErrorIs(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{change, add, add}), errHintCapacity)
	faults.readErr = errors.New("read failed")
	require.ErrorIs(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{change}), faults.readErr)
	faults.readErr = nil
	faults.writeErr = errors.New("write failed")
	require.ErrorIs(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{change}), faults.writeErr)
	faults.writeErr = nil
	faults.removeErr = errors.New("remove failed")
	require.ErrorIs(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{remove}), faults.removeErr)
	faults.removeErr = nil
	faults.commitErr, faults.rollbackErr = errors.New("commit failed"), errors.New("rollback failed")
	err = dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{remove, add})
	require.ErrorIs(t, err, faults.commitErr)
	require.ErrorIs(t, err, faults.rollbackErr)
	hints, err := dal.PopGCHints(ctx, 5)
	require.NoError(t, err)
	require.Empty(t, hints)
	found, err := dal.SearchArtefactsByTagValues(ctx, "kind", []string{"script"})
	require.NoError(t, err)
	require.Len(t, found, 1)
	require.Equal(t, meta, found[0])
	_, err = dal.FindArtefactByVariantStorageKey(ctx, "changed")
	require.ErrorIs(t, err, registry_domain.ErrArtefactNotFound)
	got, err := dal.FindArtefactByVariantStorageKey(ctx, "file")
	require.NoError(t, err)
	require.Equal(t, meta, got)
}

func TestRegistryCancellation(t *testing.T) {
	t.Parallel()
	dal := newTestDAL(t)
	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("new build requested")
	err := dal.RunAtomic(ctx, func(ctx context.Context, store registry_domain.MetadataStore) error {
		require.NoError(t, store.AtomicUpdate(ctx, []registry_dto.AtomicAction{{
			Type: registry_dto.ActionTypeUpsertArtefact, Artefact: makeArtefact("uncommitted", "key"),
		}}))
		cancel(cause)
		_, err := store.PopGCHints(ctx, 1)
		require.ErrorIs(t, err, cause)
		return nil
	})
	require.ErrorIs(t, err, cause)
	_, err = dal.GetArtefact(t.Context(), "uncommitted")
	require.ErrorIs(t, err, registry_domain.ErrArtefactNotFound)
	require.ErrorIs(t, dal.AtomicUpdate(ctx, nil), cause)
	_, err = dal.FindArtefactByVariantStorageKey(ctx, "missing")
	require.ErrorIs(t, err, cause)
	_, err = dal.GetMultipleArtefacts(ctx, nil)
	require.ErrorIs(t, err, cause)
	_, err = dal.SearchArtefactsByTagValues(ctx, "key", []string{"value"})
	require.ErrorIs(t, err, cause)
	_, err = dal.ListAllArtefactIDs(ctx)
	require.ErrorIs(t, err, cause)
	_, err = dal.PopGCHints(ctx, 1)
	require.ErrorIs(t, err, cause)
	_, err = dal.ListRecentArtefacts(ctx, 1)
	require.ErrorIs(t, err, cause)
	_, err = dal.ListArtefactSummary(ctx)
	require.ErrorIs(t, err, cause)
	_, err = dal.ListVariantSummary(ctx)
	require.ErrorIs(t, err, cause)
}

func FuzzRestoreVariantOwnership(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 1, 0, 7})
	f.Add([]byte{3, 3, 3})
	f.Fuzz(func(t *testing.T, keys []byte) {
		if len(keys) > 64 {
			t.Skip()
		}
		ctx := t.Context()
		cache := newTestDAL(t).artefacts
		owners := make(map[string]int)
		for index, value := range keys {
			id, key := string(rune('A'+index)), string(rune('a'+value%8))
			artefact := makeArtefact(id, key)
			artefact.ActualVariants[0].Chunks = []registry_dto.VariantChunk{{StorageKey: key}}
			require.NoError(t, cache.Set(ctx, id, artefact))
			owners[key]++
		}
		dal, err := Restore(ctx, cache, 0)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, dal.Close()) })
		for index, value := range keys {
			id, key := string(rune('A'+index)), string(rune('a'+value%8))
			count, err := dal.GetBlobRefCount(ctx, key)
			require.NoError(t, err)
			require.Equal(t, 2*owners[key], count)
			require.NoError(t, dal.AtomicUpdate(ctx, []registry_dto.AtomicAction{{Type: registry_dto.ActionTypeDeleteArtefact, ArtefactID: id}}))
			owners[key]--
			for part := range 2 {
				_, obsolete, err := dal.DecrementBlobRefCount(ctx, key)
				require.NoError(t, err)
				require.Equal(t, owners[key] == 0 && part == 1, obsolete)
			}
			got, err := dal.FindArtefactByVariantStorageKey(ctx, key)
			if owners[key] == 0 {
				require.ErrorIs(t, err, registry_domain.ErrArtefactNotFound)
				continue
			}
			require.NoError(t, err)
			require.Equal(t, key, got.ActualVariants[0].StorageKey)
			got.ID = "edited"
		}
	})
}
