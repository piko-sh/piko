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
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_dto"
)

func TestMockEncoder_EncodeCollection(t *testing.T) {
	t.Parallel()

	t.Run("nil EncodeCollectionFunc returns zero values", func(t *testing.T) {
		t.Parallel()
		m := &MockEncoder{}

		got, err := m.EncodeCollection(nil)

		assert.NoError(t, err)
		assert.Nil(t, got)
		assert.Equal(t, int64(1), m.EncodeCollectionCallCount.Load())
	})

	t.Run("delegates to EncodeCollectionFunc", func(t *testing.T) {
		t.Parallel()
		items := []collection_dto.ContentItem{{Metadata: map[string]any{"title": "A"}}}
		expected := []byte("encoded-blob")
		m := &MockEncoder{
			EncodeCollectionFunc: func(input []collection_dto.ContentItem) ([]byte, error) {
				assert.Equal(t, items, input)
				return expected, nil
			},
		}

		got, err := m.EncodeCollection(items)

		require.NoError(t, err)
		assert.Equal(t, expected, got)
	})

	t.Run("propagates error from EncodeCollectionFunc", func(t *testing.T) {
		t.Parallel()
		wantErr := errors.New("encoding failed")
		m := &MockEncoder{
			EncodeCollectionFunc: func(_ []collection_dto.ContentItem) ([]byte, error) {
				return nil, wantErr
			},
		}

		_, err := m.EncodeCollection(nil)

		assert.ErrorIs(t, err, wantErr)
	})
}

func TestMockEncoder_OpenCollection(t *testing.T) {
	t.Parallel()

	t.Run("nil OpenCollectionFunc returns an empty collection", func(t *testing.T) {
		t.Parallel()
		m := &MockEncoder{}

		items, err := m.OpenCollection([]byte("blob"))

		assert.NoError(t, err)
		assert.Zero(t, items.Len())
		assert.Equal(t, int64(1), m.OpenCollectionCallCount.Load())
	})

	t.Run("delegates to OpenCollectionFunc", func(t *testing.T) {
		t.Parallel()
		want := collection_dto.EncodedItems{{
			Slug:       "hello",
			Metadata:   map[string]any{"title": "Hello"},
			ContentAST: []byte(`<p>Hello</p>`),
			ExcerptAST: []byte(`<p>Hello...</p>`),
		}}
		m := &MockEncoder{
			OpenCollectionFunc: func(blob []byte) (collection_dto.EncodedCollection, error) {
				assert.Equal(t, []byte("blob"), blob)
				return want, nil
			},
		}

		items, err := m.OpenCollection([]byte("blob"))

		require.NoError(t, err)
		assert.Equal(t, want, items)
	})

	t.Run("propagates error from OpenCollectionFunc", func(t *testing.T) {
		t.Parallel()
		wantErr := errors.New("decoding failed")
		m := &MockEncoder{
			OpenCollectionFunc: func(_ []byte) (collection_dto.EncodedCollection, error) {
				return nil, wantErr
			},
		}

		_, err := m.OpenCollection(nil)

		assert.ErrorIs(t, err, wantErr)
	})
}

func TestMockEncoder_ZeroValueIsUsable(t *testing.T) {
	t.Parallel()

	m := &MockEncoder{}

	blob, err := m.EncodeCollection(nil)
	assert.NoError(t, err)
	assert.Nil(t, blob)

	items, err := m.OpenCollection(nil)
	assert.NoError(t, err)
	assert.Zero(t, items.Len())
}

func TestMockEncoder_ConcurrentAccess(t *testing.T) {
	t.Parallel()

	m := &MockEncoder{
		EncodeCollectionFunc: func(_ []collection_dto.ContentItem) ([]byte, error) { return nil, nil },
		OpenCollectionFunc:   func(_ []byte) (collection_dto.EncodedCollection, error) { return collection_dto.EncodedItems(nil), nil },
	}

	const goroutines = 50
	var wg sync.WaitGroup

	for range goroutines {
		wg.Go(func() {
			_, _ = m.EncodeCollection(nil)
			_, _ = m.OpenCollection(nil)
		})
	}

	wg.Wait()

	assert.Equal(t, int64(goroutines), m.EncodeCollectionCallCount.Load())
	assert.Equal(t, int64(goroutines), m.OpenCollectionCallCount.Load())
}
