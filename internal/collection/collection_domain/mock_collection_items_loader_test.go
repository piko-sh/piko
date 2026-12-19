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

package collection_domain

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_dto"
)

func TestMockCollectionItemsLoader_GetItemMetadata(t *testing.T) {
	t.Parallel()

	t.Run("nil GetItemMetadataFunc returns zero values", func(t *testing.T) {
		t.Parallel()
		m := &MockCollectionItemsLoader{}

		got, err := m.GetItemMetadata(t.Context(), "blog", "hello")

		assert.NoError(t, err)
		assert.Nil(t, got)
		assert.Equal(t, int64(1), m.GetItemMetadataCallCount.Load())
	})

	t.Run("delegates to GetItemMetadataFunc", func(t *testing.T) {
		t.Parallel()
		expected := collection_dto.MetadataMap{"title": "Hello"}
		m := &MockCollectionItemsLoader{
			GetItemMetadataFunc: func(_ context.Context, collectionName, slug string) (collection_dto.ItemMetadata, error) {
				assert.Equal(t, "blog", collectionName)
				assert.Equal(t, "hello", slug)
				return expected, nil
			},
		}

		got, err := m.GetItemMetadata(t.Context(), "blog", "hello")

		require.NoError(t, err)
		assert.Equal(t, expected, got)
	})

	t.Run("propagates error from GetItemMetadataFunc", func(t *testing.T) {
		t.Parallel()
		wantErr := errors.New("collection not found")
		m := &MockCollectionItemsLoader{
			GetItemMetadataFunc: func(context.Context, string, string) (collection_dto.ItemMetadata, error) { return nil, wantErr },
		}

		_, err := m.GetItemMetadata(t.Context(), "missing", "hello")

		assert.ErrorIs(t, err, wantErr)
	})
}

func TestMockCollectionItemsLoader_ConcurrentAccess(t *testing.T) {
	t.Parallel()

	m := &MockCollectionItemsLoader{
		GetItemMetadataFunc: func(context.Context, string, string) (collection_dto.ItemMetadata, error) { return nil, nil },
	}

	const goroutines = 50
	var wg sync.WaitGroup

	for range goroutines {
		wg.Go(func() {
			_, _ = m.GetItemMetadata(t.Context(), "blog", "hello")
		})
	}

	wg.Wait()

	assert.Equal(t, int64(goroutines), m.GetItemMetadataCallCount.Load())
}
