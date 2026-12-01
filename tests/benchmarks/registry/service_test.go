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

package registry_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/cache/cache_adapters/provider_otter"
	"piko.sh/piko/internal/cache/cache_dto"
	"piko.sh/piko/internal/registry/registry_adapters"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

func createBenchmarkCache(b *testing.B, maxWeight uint64) registry_domain.MetadataCache {
	b.Helper()
	otterCache, err := provider_otter.OtterProviderFactory(cache_dto.Options[string, *registry_dto.ArtefactMeta]{
		MaximumWeight: maxWeight,
		Weigher:       registry_adapters.ArtefactMetaWeigher,
	})
	require.NoError(b, err)
	return registry_adapters.NewMetadataCache(otterCache)
}

var (
	blackholeServiceArtefact  *registry_dto.ArtefactMeta
	blackholeServiceArtefacts []*registry_dto.ArtefactMeta
)

func setupRegistryServiceBenchmark(b *testing.B, numArtefacts, variantsPer, tagsPer, profilesPer int) (registry_domain.RegistryService, []string, func()) {
	b.Helper()

	store, artefactIDs, _, _, cleanupPersistent := setupSQLiteBatchBenchmark(b, numArtefacts, variantsPer, tagsPer, profilesPer)

	cache := createBenchmarkCache(b, 512*1024*1024)

	service := registry_domain.NewRegistryService(store, nil, nil, cache)

	cleanup := func() {
		cleanupPersistent()
		_ = cache.Close(context.Background())
	}

	return service, artefactIDs, cleanup
}

func BenchmarkRegistryService_GetArtefact(b *testing.B) {
	b.Run("CacheMiss_Then_CacheHit", func(b *testing.B) {
		service, artefactIDs, cleanup := setupRegistryServiceBenchmark(b, 1, 10, 10, 8)
		defer cleanup()
		artefactID := artefactIDs[0]
		ctx := context.Background()

		_, err := service.GetArtefact(ctx, artefactID)
		require.NoError(b, err)

		b.ReportAllocs()
		b.ResetTimer()

		for b.Loop() {
			artefact, err := service.GetArtefact(ctx, artefactID)
			if err != nil {
				b.Fatalf("GetArtefact failed: %v", err)
			}
			blackholeServiceArtefact = artefact
		}
	})

	b.Run("AlwaysMiss_FromLargeDB", func(b *testing.B) {
		store, _, dbConn, querier, cleanupPersistent := setupSQLiteBatchBenchmark(b, 0, 0, 0, 0)
		defer cleanupPersistent()

		for i := range 1000 {
			seedBenchmarkDataWithID(b, dbConn, querier, fmt.Sprintf("other_artefact_%d", i), 2, 2, 2)
		}
		targetArtefactID := seedBenchmarkDataWithID(b, dbConn, querier, "bench/test-artefact.css", 4, 5, 4)

		cache := createBenchmarkCache(b, 512*1024*1024)
		defer func() { _ = cache.Close(context.Background()) }()

		service := registry_domain.NewRegistryService(store, nil, nil, cache)
		ctx := context.Background()

		b.ReportAllocs()
		b.ResetTimer()

		for b.Loop() {

			cache.Delete(ctx, targetArtefactID)

			artefact, err := service.GetArtefact(ctx, targetArtefactID)
			if err != nil {
				b.Fatalf("GetArtefact failed: %v", err)
			}
			blackholeServiceArtefact = artefact
		}
	})
}

func BenchmarkRegistryService_GetMultipleArtefacts(b *testing.B) {
	b.Run("LargeBatch_AlwaysMiss", func(b *testing.B) {
		store, targetArtefactIDs, _, _, cleanupPersistent := setupSQLiteBatchBenchmark(b, 100, 2, 2, 2)
		defer cleanupPersistent()

		cache := createBenchmarkCache(b, 512*1024*1024)
		defer func() { _ = cache.Close(context.Background()) }()

		service := registry_domain.NewRegistryService(store, nil, nil, cache)
		ctx := context.Background()

		b.ReportAllocs()
		b.ResetTimer()

		for b.Loop() {

			for _, id := range targetArtefactIDs {
				cache.Delete(ctx, id)
			}

			artefacts, err := service.GetMultipleArtefacts(ctx, targetArtefactIDs)
			if err != nil {
				b.Fatalf("GetMultipleArtefacts failed: %v", err)
			}
			if len(artefacts) != 100 {
				b.Fatalf("Expected 100 artefacts, got %d", len(artefacts))
			}
			blackholeServiceArtefacts = artefacts
		}
	})

	b.Run("LargeBatch_AllHits", func(b *testing.B) {
		service, targetArtefactIDs, cleanup := setupRegistryServiceBenchmark(b, 100, 2, 2, 2)
		defer cleanup()
		ctx := context.Background()

		_, err := service.GetMultipleArtefacts(ctx, targetArtefactIDs)
		require.NoError(b, err)

		b.ReportAllocs()
		b.ResetTimer()

		for b.Loop() {
			artefacts, err := service.GetMultipleArtefacts(ctx, targetArtefactIDs)
			if err != nil {
				b.Fatalf("GetMultipleArtefacts failed: %v", err)
			}
			if len(artefacts) != 100 {
				b.Fatalf("Expected 100 artefacts, got %d", len(artefacts))
			}
			blackholeServiceArtefacts = artefacts
		}
	})
}
