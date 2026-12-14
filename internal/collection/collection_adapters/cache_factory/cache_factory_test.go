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

package cache_factory

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/cache/cache_dto"
	"piko.sh/piko/internal/collection/collection_domain"
)

func TestCreateHybridCollectionCache_CreatesACache(t *testing.T) {
	created, err := createHybridCollectionCache(nil, "hybrid", cache_dto.Options[string, collection_domain.HybridCacheValue]{
		Namespace:      "hybrid-test",
		MaximumEntries: 16,
	})
	require.NoError(t, err)

	cache, ok := created.(cache_domain.ProviderPort[string, collection_domain.HybridCacheValue])
	require.True(t, ok, "got %T", created)
	t.Cleanup(func() { _ = cache.Close(context.Background()) })
}

func TestCreateHybridCollectionCache_RejectsWrongOptionsType(t *testing.T) {
	_, err := createHybridCollectionCache(nil, "hybrid", cache_dto.Options[string, string]{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid options type")
}

func TestCreateHybridCollectionCache_ReportsInvalidOptions(t *testing.T) {
	_, err := createHybridCollectionCache(nil, "hybrid", cache_dto.Options[string, collection_domain.HybridCacheValue]{
		MaximumEntries: -1,
	})
	require.ErrorContains(t, err, "failed to create hybrid collection cache")
}

func TestHybridCollectionCacheFactoryIsRegistered(t *testing.T) {
	factory, found := cache_domain.GetProviderFactory("hybrid-collections")
	require.True(t, found)
	require.NotNil(t, factory)
}
