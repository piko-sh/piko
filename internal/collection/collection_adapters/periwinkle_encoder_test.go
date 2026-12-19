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

package collection_adapters

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/ast/ast_adapters"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/collection/collection_schema/collection_pwk"
)

var (
	errTestSlugNotFound = errors.New("slug not found in collection")
)

func TestNewPeriwinkleEncoder(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()
	require.NotNil(t, encoder)
}

func TestPeriwinkleEncoder_EncodeCollection_Empty(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()
	_, err := encoder.EncodeCollection(nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, errEmptyCollection)
}

func TestPeriwinkleEncoder_EncodeCollection_EmptySlice(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()
	_, err := encoder.EncodeCollection([]collection_dto.ContentItem{})
	require.Error(t, err)
	assert.ErrorIs(t, err, errEmptyCollection)
}

func TestPeriwinkleEncoder_EncodeCollection_SingleItem(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()

	items := []collection_dto.ContentItem{
		{
			Slug:     "getting-started",
			URL:      "/docs/getting-started",
			Metadata: map[string]any{"title": "Getting Started"},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{TagName: "div"},
				},
			},
		},
	}

	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)
	assert.NotEmpty(t, blob)
}

func TestPeriwinkleEncoder_EncodeCollection_MultipleItems(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()

	items := []collection_dto.ContentItem{
		{
			Slug:     "b-second",
			URL:      "/docs/b-second",
			Metadata: map[string]any{"title": "Second"},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "p"}},
			},
		},
		{
			Slug:     "a-first",
			URL:      "/docs/a-first",
			Metadata: map[string]any{"title": "First"},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "div"}},
			},
		},
	}

	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)
	assert.NotEmpty(t, blob)
}

func TestPeriwinkleEncoder_EncodeCollection_WithExcerptAST(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()

	items := []collection_dto.ContentItem{
		{
			Slug:     "hello",
			URL:      "/blog/hello",
			Metadata: map[string]any{"title": "Hello World"},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "article"}},
			},
			ExcerptAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "p"}},
			},
		},
	}

	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)
	assert.NotEmpty(t, blob)
}

func TestPeriwinkleEncoder_EncodeCollection_NilContentAST(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()

	items := []collection_dto.ContentItem{
		{
			Slug:       "no-content",
			URL:        "/blog/no-content",
			Metadata:   map[string]any{"title": "No Content"},
			ContentAST: nil,
		},
	}

	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)
	assert.NotEmpty(t, blob)
}

func TestPeriwinkleEncoder_EncodeCollection_RejectsEmptySlug(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()

	items := []collection_dto.ContentItem{
		{
			ID:       "missing-slug",
			URL:      "/docs/foo",
			Metadata: map[string]any{},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "div"}},
			},
		},
	}

	_, err := encoder.EncodeCollection(items)
	require.Error(t, err)
	assert.ErrorIs(t, err, errEmptySlug)
	assert.Contains(t, err.Error(), "missing-slug")
}

func TestPeriwinkleEncoder_EncodeCollection_RejectsDuplicateSlug(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()

	items := []collection_dto.ContentItem{
		{
			Slug:     "duplicate",
			URL:      "/docs/a",
			Metadata: map[string]any{},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "div"}},
			},
		},
		{
			Slug:     "duplicate",
			URL:      "/docs/b",
			Metadata: map[string]any{},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "p"}},
			},
		},
	}

	_, err := encoder.EncodeCollection(items)
	require.Error(t, err)
	assert.ErrorIs(t, err, errDuplicateSlug)
	assert.Contains(t, err.Error(), "duplicate")
}

func TestPeriwinkleEncoder_EncodeCollection_RejectsInvalidSlug(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		slug string
	}{
		{name: "control character", slug: "blog/po\x01st"},
		{name: "del character", slug: "blog/po\x7Fst"},
		{name: "leading slash", slug: "/blog"},
		{name: "trailing slash", slug: "blog/"},
		{name: "traversal segment", slug: "blog/../escape"},
		{name: "dot segment", slug: "blog/./post"},
		{name: "empty segment", slug: "blog//post"},
		{name: "invalid utf8", slug: "blog/\xC0\x80"},
		{name: "exceeds length cap", slug: "blog/" + strings.Repeat("a", maxSlugBytes)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			encoder := NewPeriwinkleEncoder()
			items := []collection_dto.ContentItem{
				{
					Slug:     tt.slug,
					Metadata: map[string]any{},
					ContentAST: &ast_domain.TemplateAST{
						RootNodes: []*ast_domain.TemplateNode{{TagName: "div"}},
					},
				},
			}
			_, err := encoder.EncodeCollection(items)
			require.Error(t, err)
			assert.ErrorIs(t, err, errInvalidSlug)
		})
	}
}

func TestPeriwinkleEncoder_RoundTrip_NestedSlug(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()
	items := []collection_dto.ContentItem{
		{
			Slug:     "get-started/introduction",
			Metadata: map[string]any{"title": "Introduction"},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "p"}},
			},
		},
		{
			Slug:     "tutorials",
			Metadata: map[string]any{"title": "Tutorials"},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "h1"}},
			},
		},
	}

	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	for _, item := range items {
		_, _, _, lookupErr := decodeItem(encoder, blob, item.Slug)
		require.NoError(t, lookupErr, "Should find slug: %s", item.Slug)
	}
}

func TestPeriwinkleEncoder_EncodeCollection_RejectsTooManyItems(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()
	items := make([]collection_dto.ContentItem, defaultMaxCollectionItems+1)
	for i := range items {
		items[i] = collection_dto.ContentItem{
			Slug:     fmt.Sprintf("item-%06d", i),
			Metadata: map[string]any{},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "div"}},
			},
		}
	}

	_, err := encoder.EncodeCollection(items)
	require.Error(t, err)
	assert.ErrorIs(t, err, errTooManyItems)
}

func TestPeriwinkleEncoder_DecodeCollectionItem_EmptyBlob(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()
	_, _, _, err := decodeItem(encoder, nil, "/docs/test")
	require.Error(t, err)
	assert.ErrorIs(t, err, errEmptyBlob)
}

func TestPeriwinkleEncoder_DecodeCollectionItem_EmptyByteSlice(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()
	_, _, _, err := decodeItem(encoder, []byte{}, "/docs/test")
	require.Error(t, err)
	assert.ErrorIs(t, err, errEmptyBlob)
}

func TestPeriwinkleEncoder_DecodeCollectionItem_TruncatedBlobIsCorrupt(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()
	_, _, _, err := decodeItem(encoder, []byte{0x01, 0x02, 0x03}, "test")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrCorruptBlob)
	assert.NotErrorIs(t, err, ErrSchemaVersionMismatch)
	assert.Contains(t, err.Error(), "truncated or corrupt")
}

func TestPeriwinkleEncoder_DecodeCollectionItem_SchemaMismatch(t *testing.T) {
	t.Parallel()

	record := collection_pwk.StaticCollection{Items: []collection_pwk.ContentItem{
		{Slug: "actions", Metadata: nil},
	}}
	otherSchema, err := collection_pwk.EncodeStaticCollection(nil, &record,
		wire.WithChecksum(true), wire.WithFingerprintSalt([]byte("other")))
	require.NoError(t, err)

	flatBuffersEra, err := os.ReadFile(filepath.Join("testdata", "flatbuffers_era_data.bin"))
	require.NoError(t, err)

	for name, blob := range map[string][]byte{"other schema": otherSchema, "flatbuffers era": flatBuffersEra} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, _, _, err := decodeItem(NewPeriwinkleEncoder(), blob, "actions")
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrSchemaVersionMismatch)
			assert.NotErrorIs(t, err, ErrCorruptBlob)
			assert.Contains(t, err.Error(), "recompile required")
		})
	}
}

func TestPeriwinkleEncoder_DecodeCollection_CorruptBlob(t *testing.T) {
	t.Parallel()

	blob, err := NewPeriwinkleEncoder().EncodeCollection(buildCollectionFixture(10))
	require.NoError(t, err)

	corrupt := bytes.Clone(blob)
	corrupt[len(corrupt)-1] ^= 0xFF
	_, err = decodeAll(NewPeriwinkleEncoder(), corrupt)
	assert.ErrorIs(t, err, ErrCorruptBlob)

	_, err = decodeAll(NewPeriwinkleEncoder(), blob[:len(blob)/2])
	assert.ErrorIs(t, err, ErrCorruptBlob)
	assert.NotErrorIs(t, err, ErrSchemaVersionMismatch)
}

func TestPeriwinkleEncoder_DecodeCollection_EmptyBlob(t *testing.T) {
	t.Parallel()

	_, err := decodeAll(NewPeriwinkleEncoder(), nil)
	assert.ErrorIs(t, err, errEmptyBlob)
}

func TestPeriwinkleEncoder_RoundTrip(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()

	items := []collection_dto.ContentItem{
		{
			Slug:     "actions",
			URL:      "/docs/actions",
			Metadata: map[string]any{"title": "Actions", "order": float64(1)},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "div"}},
			},
		},
		{
			Slug:     "getting-started",
			URL:      "/docs/getting-started",
			Metadata: map[string]any{"title": "Getting Started", "order": float64(0)},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "section"}},
			},
		},
	}

	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	metadata, contentAST, excerptAST, err := decodeItem(encoder, blob, "actions")
	require.NoError(t, err)
	assert.NotEmpty(t, contentAST)
	assert.Empty(t, excerptAST)
	assert.Equal(t, "Actions", metadata["title"])
}

func TestPeriwinkleEncoder_RoundTrip_WithExcerpt(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()

	items := []collection_dto.ContentItem{
		{
			Slug:     "post",
			URL:      "/blog/post",
			Metadata: map[string]any{"title": "Post"},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "article"}},
			},
			ExcerptAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "p"}},
			},
		},
	}

	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	metadata, contentAST, excerptAST, err := decodeItem(encoder, blob, "post")
	require.NoError(t, err)
	assert.NotEmpty(t, metadata)
	assert.NotEmpty(t, contentAST)
	assert.NotEmpty(t, excerptAST)
}

func TestPeriwinkleEncoder_DecodeCollectionItem_SlugNotFound(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()

	items := []collection_dto.ContentItem{
		{
			Slug:     "existing",
			URL:      "/docs/existing",
			Metadata: map[string]any{"title": "Existing"},
			ContentAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{{TagName: "div"}},
			},
		},
	}

	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	_, _, _, err = decodeItem(encoder, blob, "nonexistent")
	require.Error(t, err)
	assert.ErrorIs(t, err, errTestSlugNotFound)
}

func TestPeriwinkleEncoder_DecodeCollectionItem_InvalidBlob(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()
	_, _, _, err := decodeItem(encoder, []byte("not a periwinkle frame"), "/docs/test")
	require.Error(t, err)
}

func TestPeriwinkleEncoder_SortsBySlug(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()

	items := []collection_dto.ContentItem{
		{Slug: "z-last", URL: "/z-last", Metadata: map[string]any{}, ContentAST: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{TagName: "div"}}}},
		{Slug: "a-first", URL: "/a-first", Metadata: map[string]any{}, ContentAST: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{TagName: "div"}}}},
		{Slug: "m-middle", URL: "/m-middle", Metadata: map[string]any{}, ContentAST: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{TagName: "div"}}}},
	}

	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	for _, item := range items {
		_, _, _, lookupErr := decodeItem(encoder, blob, item.Slug)
		require.NoError(t, lookupErr, "Should find slug: %s", item.Slug)
	}
}

func TestPeriwinkleEncoder_DecodeCollection_ReturnsItemsInSlugOrder(t *testing.T) {
	t.Parallel()

	items := buildCollectionFixture(100)
	original := slices.Clone(items)

	blob, err := NewPeriwinkleEncoder().EncodeCollection(items)
	require.NoError(t, err)
	assert.Equal(t, original, items, "EncodeCollection must not reorder its input")

	decoded, err := decodeAll(NewPeriwinkleEncoder(), blob)
	require.NoError(t, err)
	require.Len(t, decoded, len(items))
	assert.True(t, slices.IsSortedFunc(decoded, func(a, b collection_dto.EncodedCollectionItem) int {
		return strings.Compare(a.Slug, b.Slug)
	}), "items must be sorted by slug in byte order")
}

func TestPeriwinkleEncoder_RoundTrip_Fixtures(t *testing.T) {
	t.Parallel()

	for _, size := range []int{1, 100, 10_000} {
		t.Run(fmt.Sprintf("items=%d", size), func(t *testing.T) {
			t.Parallel()

			items := buildCollectionFixture(size)
			blob, err := NewPeriwinkleEncoder().EncodeCollection(items)
			require.NoError(t, err)
			decoded, err := decodeAll(NewPeriwinkleEncoder(), blob)
			require.NoError(t, err)

			bySlug := make(map[string]collection_dto.EncodedCollectionItem, len(decoded))
			for _, item := range decoded {
				bySlug[item.Slug] = item
			}
			require.Len(t, bySlug, len(items))

			for index := range items {
				item := &items[index]
				encoded, found := bySlug[item.Slug]
				require.True(t, found, "slug %q", item.Slug)
				wantMetadata, err := encodeItemMetadata(item.Slug, item.Metadata)
				require.NoError(t, err)
				if wantMetadata == nil {
					require.Nil(t, encoded.Metadata, "metadata of %q", item.Slug)
				} else {
					require.Equal(t, roundTripMetadata(t, wantMetadata), encoded.Metadata, "metadata of %q", item.Slug)
				}
				require.Equal(t, mustEncodeAST(t, item.ContentAST), encoded.ContentAST, "content of %q", item.Slug)
				require.Equal(t, mustEncodeAST(t, item.ExcerptAST), encoded.ExcerptAST, "excerpt of %q", item.Slug)
				if size > 200 && index > 200 {
					continue
				}
				metadata, content, excerpt, err := decodeItem(NewPeriwinkleEncoder(), blob, item.Slug)
				require.NoError(t, err)
				assert.Equal(t, encoded.Metadata, metadata)
				assert.Equal(t, encoded.ContentAST, content)
				assert.Equal(t, encoded.ExcerptAST, excerpt)
			}
		})
	}
}

func TestPeriwinkleEncoder_RoundTrip_LargeAST(t *testing.T) {
	t.Parallel()

	items := []collection_dto.ContentItem{{
		Slug:       "long-read",
		Metadata:   map[string]any{"title": "Long read"},
		ContentAST: fixtureAST(0, 5_000),
	}}
	blob, err := NewPeriwinkleEncoder().EncodeCollection(items)
	require.NoError(t, err)

	_, content, _, err := decodeItem(NewPeriwinkleEncoder(), blob, "long-read")
	require.NoError(t, err)
	assert.Greater(t, len(content), defaultMaxCollectionItems, "the AST must be larger than the item cap to show the cap does not limit byte fields")
	assert.Equal(t, mustEncodeAST(t, items[0].ContentAST), content)
}

func TestPeriwinkleEncoder_ByteFlipSweepNeverPanics(t *testing.T) {
	t.Parallel()

	blob, err := NewPeriwinkleEncoder().EncodeCollection(buildCollectionFixture(8))
	require.NoError(t, err)

	encoder := NewPeriwinkleEncoder()
	for offset := range blob {
		for _, mask := range []byte{0x01, 0x80, 0xFF} {
			corrupt := bytes.Clone(blob)
			corrupt[offset] ^= mask
			require.NotPanics(t, func() {
				items, decodeErr := decodeAll(encoder, corrupt)
				if decodeErr == nil {
					for _, item := range items {
						_, _, _, _ = decodeItem(encoder, corrupt, item.Slug)
					}
					return
				}
				assert.True(t, errors.Is(decodeErr, ErrCorruptBlob) || errors.Is(decodeErr, ErrSchemaVersionMismatch),
					"offset %d mask %#x: unexpected error %v", offset, mask, decodeErr)
			}, "offset %d mask %#x", offset, mask)
		}
	}
	for length := range len(blob) {
		_, decodeErr := decodeAll(encoder, blob[:length])
		require.Error(t, decodeErr, "truncated to %d bytes", length)
	}
}

func mustEncodeAST(t *testing.T, tree *ast_domain.TemplateAST) []byte {
	t.Helper()
	if tree == nil {
		return nil
	}
	encoded, err := ast_adapters.EncodeAST(tree)
	require.NoError(t, err)
	return encoded
}

func TestPeriwinkleEncoder_DeterministicMetadataMapEncoding(t *testing.T) {
	t.Parallel()

	encoder := NewPeriwinkleEncoder()

	metadata := map[string]any{
		"title":       "Sample post",
		"description": "Why deterministic builds matter",
		"tags":        []string{"build", "determinism"},
		"navigation": map[string]any{
			"groups": map[string]any{
				"sidebar": map[string]any{"label": "Sidebar", "order": 1, "hidden": false},
				"footer":  map[string]any{"label": "Footer", "order": 2, "hidden": false},
				"top":     map[string]any{"label": "Top", "order": 3, "hidden": true},
			},
		},
		"authors": []string{"alice", "bob"},
		"meta":    map[string]any{"alpha": 1, "beta": 2, "gamma": 3, "delta": 4, "epsilon": 5},
	}

	items := []collection_dto.ContentItem{
		{
			Slug:       "deterministic",
			URL:        "/deterministic",
			Metadata:   metadata,
			ContentAST: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{TagName: "div"}}},
		},
	}

	const runs = 16
	first, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	for i := 1; i < runs; i++ {
		again, err := encoder.EncodeCollection(items)
		require.NoError(t, err)
		require.Equal(t, first, again, "encoding run %d differs from run 0; metadata map iteration is not deterministic", i)
	}
}

func TestValidateSlug_EmptyReturnsErrorWithoutPanic(t *testing.T) {
	t.Parallel()

	assert.NotPanics(t, func() {
		err := validateSlug("")
		require.Error(t, err)
	})
}

func FuzzDecodeCollection(f *testing.F) {
	encoder := NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection(buildCollectionFixture(4))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(blob)
	f.Add([]byte{})
	f.Add([]byte("not a periwinkle frame"))

	f.Fuzz(func(t *testing.T, data []byte) {
		items, decodeErr := decodeAll(encoder, data)
		if decodeErr != nil {
			require.Nil(t, items, "failed decode returned non-nil items: %v", decodeErr)
			return
		}
		for _, item := range items {
			_, _, _, _ = decodeItem(encoder, data, item.Slug)
		}
	})
}

func decodeAll(encoder *PeriwinkleEncoder, blob []byte) ([]collection_dto.EncodedCollectionItem, error) {
	collection, err := encoder.OpenCollection(blob)
	if err != nil {
		return nil, err
	}
	items := make([]collection_dto.EncodedCollectionItem, collection.Len())
	for index := range items {
		items[index] = collection.Item(index)
	}
	return items, nil
}

func decodeItem(encoder *PeriwinkleEncoder, blob []byte, slug string) (metadata map[string]any, contentAST, excerptAST []byte, err error) {
	collection, err := encoder.OpenCollection(blob)
	if err != nil {
		return nil, nil, nil, err
	}
	index, found := collection.Find(slug)
	if !found {
		return nil, nil, nil, fmt.Errorf("%w: %s", errTestSlugNotFound, slug)
	}
	item := collection.Item(index)
	return item.Metadata, item.ContentAST, item.ExcerptAST, item.MetadataErr
}

func TestPeriwinkleEncoder_OpenCollectionFindsItems(t *testing.T) {
	t.Parallel()

	items := buildCollectionFixture(50)
	encoder := NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	collection, err := encoder.OpenCollection(blob)
	require.NoError(t, err)
	require.Equal(t, len(items), collection.Len())
	for _, item := range items {
		index, found := collection.Find(item.Slug)
		require.True(t, found, "slug %q", item.Slug)
		assert.Equal(t, item.Slug, collection.Item(index).Slug)
		metadata, metadataErr := collection.Metadata(index)
		require.NoError(t, metadataErr)
		assert.Equal(t, collection.Item(index).Metadata, metadata)
	}
	_, found := collection.Find("missing/slug")
	assert.False(t, found)

	_, err = encoder.OpenCollection(nil)
	require.ErrorIs(t, err, errEmptyBlob)
}

func TestConfigureFrameLimits_BoundsCollectionBlobs(t *testing.T) {
	t.Cleanup(staticCollectionDefault.Reset)

	encoder := NewPeriwinkleEncoder()
	items := buildCollectionFixture(3)
	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	ConfigureFrameLimits(CollectionLimits{MaxItems: 2})
	_, err = encoder.EncodeCollection(items)
	require.ErrorIs(t, err, errTooManyItems)
	_, err = encoder.OpenCollection(blob)
	require.ErrorIs(t, err, ErrCorruptBlob)

	ConfigureFrameLimits(CollectionLimits{MaxBytes: 64})
	_, err = encoder.EncodeCollection(items)
	require.Error(t, err)

	ConfigureFrameLimits(CollectionLimits{})
	_, err = encoder.OpenCollection(blob)
	require.NoError(t, err)

	limits := CollectionVerifyLimits()
	assert.Equal(t, uint64(defaultCollectionMaxBytes), limits.MaxBytes)
	assert.Equal(t, uint32(defaultMaxCollectionItems), limits.MaxSliceLength)
}

func TestUnconfiguredCollectionBlobsEnforceTheirPreset(t *testing.T) {
	staticCollectionDefault.Reset()
	t.Cleanup(staticCollectionDefault.Reset)

	unsealed, err := collection_pwk.EncodeStaticCollection(nil, &collection_pwk.StaticCollection{},
		wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	_, err = collection_pwk.OpenStaticCollection(unsealed, new(wire.DefaultVerifyLimits()))
	require.NoError(t, err, "the standard limits accept a blob without a checksum")

	_, err = NewPeriwinkleEncoder().OpenCollection(unsealed)
	require.ErrorIs(t, err, ErrCorruptBlob, "an unconfigured package still requires a checksum")
	assert.True(t, CollectionVerifyLimits().RequireFingerprint)
	assert.True(t, CollectionVerifyLimits().RequireChecksum)
	assert.Equal(t, uint32(defaultMaxCollectionItems), CollectionVerifyLimits().MaxSliceLength)
}
