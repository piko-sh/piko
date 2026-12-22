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

package registry_domain_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

type collectionRegistry struct {
	*registry_domain.MockRegistryService
	holdErr error
}

func (r collectionRegistry) BlobGCHeld(context.Context) (bool, error) {
	return false, r.holdErr
}

func TestCollectBlobHints(t *testing.T) {
	t.Parallel()
	failure := errors.New("unavailable")
	registry := &registry_domain.MockRegistryService{}
	held := collectionRegistry{MockRegistryService: registry, holdErr: failure}
	popped, deleted, err := registry_domain.CollectBlobHints(t.Context(), held, 8)
	require.NoError(t, err)
	require.Zero(t, popped)
	require.Zero(t, deleted)
	require.Zero(t, registry.PopGCHintsCallCount.Load())

	registry.PopGCHintsFunc = func(context.Context, int) ([]registry_dto.GCHint, error) {
		return nil, failure
	}
	_, _, err = registry_domain.CollectBlobHints(t.Context(), registry, 8)
	require.ErrorIs(t, err, failure)
	registry.PopGCHintsFunc = func(context.Context, int) ([]registry_dto.GCHint, error) {
		return []registry_dto.GCHint{
			{BackendID: "closed", StorageKey: "a"},
			{BackendID: "missing", StorageKey: "b"},
			{BackendID: "disk", StorageKey: "current"},
			{BackendID: "disk", StorageKey: "unknown"},
			{BackendID: "disk", StorageKey: "failed"},
			{BackendID: "disk", StorageKey: "obsolete"},
		}, nil
	}
	store := &registry_domain.MockBlobStore{
		DeleteFunc: func(_ context.Context, key string) error {
			if key == "failed" {
				return failure
			}
			require.Equal(t, "obsolete", key)
			return nil
		},
	}
	registry.GetBlobStoreFunc = func(backend string) (registry_domain.BlobStore, error) {
		switch backend {
		case "closed":
			return nil, failure
		case "missing":
			return nil, nil
		default:
			return store, nil
		}
	}
	registry.GetBlobRefCountFunc = func(_ context.Context, key string) (int, error) {
		switch key {
		case "current":
			return 1, nil
		case "unknown":
			return 0, failure
		default:
			return 0, nil
		}
	}
	popped, deleted, err = registry_domain.CollectBlobHints(t.Context(), registry, 6)
	require.NoError(t, err)
	require.Equal(t, 6, popped)
	require.Equal(t, 1, deleted)
	require.Equal(t, int64(2), store.DeleteCallCount.Load())
	_, _, err = registry_domain.CollectBlobHints(t.Context(), registry, 1)
	require.Error(t, err)
	require.Equal(t, int64(2), store.DeleteCallCount.Load())
}

func TestCollectBlobHintsCancelled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	cause := errors.New("release superseded")
	store := &registry_domain.MockBlobStore{}
	registry := &registry_domain.MockRegistryService{
		PopGCHintsFunc: func(context.Context, int) ([]registry_dto.GCHint, error) {
			return []registry_dto.GCHint{{BackendID: "disk", StorageKey: "old"}}, nil
		},
		GetBlobStoreFunc: func(string) (registry_domain.BlobStore, error) { return store, nil },
		GetBlobRefCountFunc: func(context.Context, string) (int, error) {
			cancel(cause)
			return 0, nil
		},
	}
	_, _, err := registry_domain.CollectBlobHints(ctx, registry, 1)
	require.ErrorIs(t, err, cause)
	require.Zero(t, store.DeleteCallCount.Load())
	_, _, err = registry_domain.CollectBlobHints(ctx, registry, 1)
	require.ErrorIs(t, err, cause)
	require.Equal(t, int64(1), registry.PopGCHintsCallCount.Load())
}
