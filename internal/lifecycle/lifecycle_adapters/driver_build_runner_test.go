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

package lifecycle_adapters

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

type heldBuildRegistry struct {
	*registry_domain.MockRegistryService
}

func (*heldBuildRegistry) BlobGCHeld(context.Context) (bool, error) {
	return true, nil
}

func TestBuildBlobHints(t *testing.T) {
	t.Parallel()
	var deleted []string
	store := &registry_domain.MockBlobStore{
		DeleteFunc: func(_ context.Context, key string) error {
			deleted = append(deleted, key)
			return nil
		},
	}
	hints := []registry_dto.GCHint{
		{BackendID: "disk", StorageKey: "republished"},
		{BackendID: "disk", StorageKey: "unknown"},
		{BackendID: "disk", StorageKey: "obsolete"},
	}
	registry := &registry_domain.MockRegistryService{
		PopGCHintsFunc: func(_ context.Context, limit int) ([]registry_dto.GCHint, error) {
			batch := hints[:min(limit, len(hints))]
			hints = hints[len(batch):]
			return batch, nil
		},
		GetBlobStoreFunc: func(string) (registry_domain.BlobStore, error) { return store, nil },
		GetBlobRefCountFunc: func(_ context.Context, key string) (int, error) {
			switch key {
			case "republished":
				return 1, nil
			case "obsolete":
				return 0, nil
			default:
				return 0, errors.New("reference count unavailable")
			}
		},
	}
	service := buildService{registryService: registry}
	service.drainGCHints(t.Context())
	require.Equal(t, []string{"obsolete"}, deleted)
	require.Empty(t, hints)
}

func TestBuildBlobHold(t *testing.T) {
	t.Parallel()
	registry := &heldBuildRegistry{MockRegistryService: &registry_domain.MockRegistryService{}}
	service := buildService{registryService: registry}
	service.drainGCHints(t.Context())
	require.Zero(t, registry.PopGCHintsCallCount.Load())
}

func TestBuildBlobHintLimit(t *testing.T) {
	t.Parallel()
	processed := 0
	registry := &registry_domain.MockRegistryService{
		PopGCHintsFunc: func(_ context.Context, limit int) ([]registry_dto.GCHint, error) {
			processed += limit
			require.LessOrEqual(t, processed, registry_dto.MaxGCItems)
			hints := make([]registry_dto.GCHint, limit)
			for index := range hints {
				hints[index] = registry_dto.GCHint{BackendID: "disk", StorageKey: "current"}
			}
			return hints, nil
		},
		GetBlobStoreFunc: func(string) (registry_domain.BlobStore, error) {
			return &registry_domain.MockBlobStore{}, nil
		},
		GetBlobRefCountFunc: func(context.Context, string) (int, error) { return 1, nil },
	}
	service := buildService{registryService: registry}
	service.drainGCHints(t.Context())
	require.Equal(t, registry_dto.MaxGCItems, processed)
}
