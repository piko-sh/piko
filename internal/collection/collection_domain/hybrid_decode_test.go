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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_adapters"
	"piko.sh/piko/internal/collection/collection_dto"
)

type testBlogPost struct {
	Title string `json:"title"`
	URL   string `json:"URL"`
}

func TestDecodeCollectionBlob_EmptyBlob(t *testing.T) {
	t.Parallel()

	t.Run("nil blob", func(t *testing.T) {
		t.Parallel()
		result, err := DecodeCollectionBlob[testBlogPost](t.Context(), nil)
		assert.NoError(t, err)
		assert.Nil(t, result)
	})

	t.Run("empty slice", func(t *testing.T) {
		t.Parallel()
		result, err := DecodeCollectionBlob[testBlogPost](t.Context(), []byte{})
		assert.NoError(t, err)
		assert.Nil(t, result)
	})
}

func TestDecodeCollectionBlob_InvalidBlob(t *testing.T) {
	t.Parallel()

	_, err := DecodeCollectionBlob[testBlogPost](t.Context(), []byte{0xDE, 0xAD, 0xBE, 0xEF})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "decoding collection blob")
}

func TestDecodeCollectionBlob_RoundTrip(t *testing.T) {
	t.Parallel()

	encoder := collection_adapters.NewPeriwinkleEncoder()
	items := []collection_dto.ContentItem{
		{
			Slug:     "first-post",
			URL:      "/blog/first-post",
			Metadata: map[string]any{"title": "First Post", "URL": "/blog/first-post"},
		},
		{
			Slug:     "second-post",
			URL:      "/blog/second-post",
			Metadata: map[string]any{"title": "Second Post", "URL": "/blog/second-post"},
		},
	}

	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	result, err := DecodeCollectionBlob[testBlogPost](t.Context(), blob)
	require.NoError(t, err)
	require.Len(t, result, 2)

	titles := map[string]bool{}
	for _, item := range result {
		titles[item.Title] = true
	}
	assert.True(t, titles["First Post"], "expected First Post in results")
	assert.True(t, titles["Second Post"], "expected Second Post in results")
}

func TestDecodeCollectionBlob_ConversionFailure(t *testing.T) {
	t.Parallel()

	type strictTarget struct {
		RequiredInt int `json:"required_int"`
	}

	encoder := collection_adapters.NewPeriwinkleEncoder()
	items := []collection_dto.ContentItem{
		{
			Slug:     "a",
			URL:      "/a",
			Metadata: map[string]any{"title": "works", "required_int": 42},
		},
		{
			Slug:     "b",
			URL:      "/b",
			Metadata: map[string]any{"title": "also works", "required_int": 99},
		},
	}

	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	result, err := DecodeCollectionBlob[strictTarget](t.Context(), blob)
	require.NoError(t, err)
	assert.Len(t, result, 2)
}

func TestDecodeCollectionBlob_VerifiesEachBlobOnce(t *testing.T) {
	encoder := &MockEncoder{
		OpenCollectionFunc: func(_ []byte) (collection_dto.EncodedCollection, error) {
			return collection_dto.EncodedItems{
				{Slug: "a", Metadata: map[string]any{"title": "A"}},
				{Slug: "b", MetadataErr: errTestMetadataUnreadable},
				{Slug: "c", Metadata: map[string]any{"title": 7}},
			}, nil
		},
	}
	original := collectionEncoder()
	setCollectionEncoder(encoder)
	openedHybridBlobs.clear()
	t.Cleanup(func() {
		setCollectionEncoder(original)
		openedHybridBlobs.clear()
	})

	blob := []byte("blob-bytes")
	for range 3 {
		result, err := DecodeCollectionBlob[testBlogPost](t.Context(), blob)
		require.NoError(t, err)
		require.Len(t, result, 1)
		assert.Equal(t, "A", result[0].Title)
	}
	assert.Equal(t, int64(1), encoder.OpenCollectionCallCount.Load())

	openedHybridBlobs.forget(blob)
	openedHybridBlobs.forget(nil)
	_, err := DecodeCollectionBlob[testBlogPost](t.Context(), blob)
	require.NoError(t, err)
	assert.Equal(t, int64(2), encoder.OpenCollectionCallCount.Load())
}

func TestOpenedBlobCache_EvictsOldest(t *testing.T) {
	t.Parallel()

	cache := openedBlobCache{maxEntries: 2}
	first := []byte("one")
	second := []byte("two")
	third := []byte("three")

	firstEntry := cache.entryFor(first)
	assert.Same(t, firstEntry, cache.entryFor(first))
	cache.entryFor(second)
	cache.entryFor(third)

	require.Len(t, cache.entries, 2)
	assert.NotSame(t, firstEntry, cache.entryFor(first))
}

func TestSkippedItems_BoundsPositions(t *testing.T) {
	t.Parallel()

	var skipped skippedItems
	for index := range maxSkippedItemExamples + 2 {
		skipped.record(index, errTestMetadataUnreadable)
	}
	assert.Equal(t, maxSkippedItemExamples+2, skipped.count)
	assert.Len(t, skipped.positions, maxSkippedItemExamples)
	assert.ErrorIs(t, skipped.firstErr, errTestMetadataUnreadable)
}
