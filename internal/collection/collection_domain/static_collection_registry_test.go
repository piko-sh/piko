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
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/ast/ast_adapters"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_adapters"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/collection/collection_schema/collection_pwk"
)

type eagerReferenceCollection struct {
	decodeErr error
	slugIndex map[string]int
	encoded   []collection_dto.EncodedCollectionItem
	items     []map[string]any
}

var (
	errTestMetadataUnreadable = errors.New("test metadata cannot be read")
)

type differentialFixture struct {
	name string
	blob []byte
}

func TestRegisterStaticCollectionBlob(t *testing.T) {
	ResetStaticCollectionRegistry()

	blob := []byte("test collection blob")
	RegisterStaticCollectionBlob(context.Background(), "test-collection", blob)

	assert.True(t, HasStaticCollection("test-collection"))
}

func TestRegisterStaticCollectionBlob_Overwrite(t *testing.T) {
	ResetStaticCollectionRegistry()

	blob1 := []byte("first blob")
	blob2 := []byte("second blob")

	RegisterStaticCollectionBlob(context.Background(), "overwrite-test", blob1)
	RegisterStaticCollectionBlob(context.Background(), "overwrite-test", blob2)

	assert.True(t, HasStaticCollection("overwrite-test"))
}

func TestRegisterStaticCollectionBlob_Multiple(t *testing.T) {
	ResetStaticCollectionRegistry()

	collections := []string{"coll-a", "coll-b", "coll-c"}
	for _, name := range collections {
		RegisterStaticCollectionBlob(context.Background(), name, []byte(name+"-data"))
	}

	for _, name := range collections {
		assert.True(t, HasStaticCollection(name))
	}
}

func TestHasStaticCollection_NotFound(t *testing.T) {
	ResetStaticCollectionRegistry()

	assert.False(t, HasStaticCollection("nonexistent"), "expected HasStaticCollection to return false for nonexistent collection")
}

func TestHasStaticCollection_Found(t *testing.T) {
	ResetStaticCollectionRegistry()

	RegisterStaticCollectionBlob(context.Background(), "exists", []byte("data"))

	assert.True(t, HasStaticCollection("exists"))
}

func TestNewDefaultStaticCollectionRegistry(t *testing.T) {
	registry := NewDefaultStaticCollectionRegistry()
	require.NotNil(t, registry, "NewDefaultStaticCollectionRegistry() returned nil")
}

func TestDefaultStaticCollectionRegistry_Register(t *testing.T) {
	ResetStaticCollectionRegistry()

	registry := NewDefaultStaticCollectionRegistry()
	registry.Register(context.Background(), "registry-test", []byte("data"))

	assert.True(t, HasStaticCollection("registry-test"))
}

func TestDefaultStaticCollectionRegistry_Has(t *testing.T) {
	ResetStaticCollectionRegistry()

	registry := NewDefaultStaticCollectionRegistry()

	assert.False(t, registry.Has("has-test"), "expected Has to return false for unregistered collection")

	RegisterStaticCollectionBlob(context.Background(), "has-test", []byte("data"))

	assert.True(t, registry.Has("has-test"))
}

func TestDefaultStaticCollectionRegistry_List(t *testing.T) {
	ResetStaticCollectionRegistry()

	collections := []string{"list-x", "list-y", "list-z"}
	for _, name := range collections {
		RegisterStaticCollectionBlob(context.Background(), name, []byte("data"))
	}

	registry := NewDefaultStaticCollectionRegistry()
	names := registry.List()

	assert.Len(t, names, len(collections))

	for _, expected := range collections {
		assert.Contains(t, names, expected, "expected collection %q in list", expected)
	}
}

func TestGetStaticCollectionItem_CollectionNotFound(t *testing.T) {
	ResetStaticCollectionRegistry()

	_, _, _, err := GetStaticCollectionItem(context.Background(), "nonexistent", "/some/route")
	assert.Error(t, err)
}

func TestGetStaticCollectionItem_WithRealEncoder(t *testing.T) {
	ResetStaticCollectionRegistry()

	items := []collection_dto.ContentItem{
		{
			ID:   "item-1",
			Slug: "test-item",
			URL:  "/test/item",
			Metadata: map[string]any{
				"title": "Test Item",
			},
		},
	}

	encoder := collection_adapters.NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	RegisterStaticCollectionBlob(context.Background(), "real-test", blob)

	metadata, contentAST, excerptAST, err := GetStaticCollectionItem(context.Background(), "real-test", "test-item")
	require.NoError(t, err)

	assert.Equal(t, "Test Item", metadata["title"])

	_ = contentAST
	_ = excerptAST
}

func TestGetStaticCollectionItem_SlugNotFound(t *testing.T) {
	ResetStaticCollectionRegistry()

	items := []collection_dto.ContentItem{
		{
			ID:   "item-1",
			URL:  "/existing/route",
			Slug: "existing",
		},
	}

	encoder := collection_adapters.NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	RegisterStaticCollectionBlob(context.Background(), "route-test", blob)

	_, _, _, err = GetStaticCollectionItem(context.Background(), "route-test", "nonexistent")
	assert.Error(t, err)
}

func TestGetStaticCollectionItem_IndexSlug(t *testing.T) {
	ResetStaticCollectionRegistry()

	items := []collection_dto.ContentItem{
		{
			ID:   "index-item",
			URL:  "/docs/index",
			Slug: "index",
			Metadata: map[string]any{
				"title": "Index Page",
			},
		},
	}

	encoder := collection_adapters.NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	RegisterStaticCollectionBlob(context.Background(), "index-test", blob)

	metadata, _, _, err := GetStaticCollectionItem(context.Background(), "index-test", "index")
	require.NoError(t, err)

	assert.Equal(t, "Index Page", metadata["title"])
}

func TestNormaliseLookupSlug(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		in     string
		want   string
		wantOK bool
	}{
		{name: "plain slug", in: "tutorials/intro", want: "tutorials/intro", wantOK: true},
		{name: "trailing slash trimmed", in: "tutorials/", want: "tutorials", wantOK: true},
		{name: "leading slash trimmed", in: "/tutorials", want: "tutorials", wantOK: true},
		{name: "both slashes trimmed", in: "/tutorials/", want: "tutorials", wantOK: true},
		{name: "empty resolves to index", in: "", want: rootIndexSlug, wantOK: true},
		{name: "lone slash resolves to index", in: "/", want: rootIndexSlug, wantOK: true},
		{name: "double slashes resolve to index", in: "//", want: rootIndexSlug, wantOK: true},
		{name: "literal index passes through", in: "index", want: "index", wantOK: true},
		{name: "overlong ASCII key rejected", in: strings.Repeat("a", maxLookupSlugBytes+10), want: "", wantOK: false},
		{name: "overlong multi-byte UTF-8 key rejected", in: strings.Repeat("日", maxLookupSlugBytes/3+2), want: "", wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := normaliseLookupSlug(tt.in)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestGetStaticCollectionItem_TrailingSlashResolvesToIndex(t *testing.T) {
	ResetStaticCollectionRegistry()

	items := []collection_dto.ContentItem{
		{
			ID:   "tut-index",
			URL:  "/docs/tutorials/",
			Slug: "tutorials",
			Metadata: map[string]any{
				"title": "Tutorials",
			},
		},
	}

	encoder := collection_adapters.NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	RegisterStaticCollectionBlob(context.Background(), "trailing-slash-test", blob)

	metadata, _, _, err := GetStaticCollectionItem(context.Background(), "trailing-slash-test", "tutorials/")
	require.NoError(t, err)
	assert.Equal(t, "Tutorials", metadata["title"])
}

func TestGetStaticCollectionItem_RootEmptyResolvesToIndex(t *testing.T) {
	ResetStaticCollectionRegistry()

	items := []collection_dto.ContentItem{
		{
			ID:       "root-index",
			Slug:     rootIndexSlug,
			Metadata: map[string]any{"title": "Welcome"},
		},
	}
	encoder := collection_adapters.NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	RegisterStaticCollectionBlob(context.Background(), "root-index-test", blob)

	metadata, _, _, err := GetStaticCollectionItem(context.Background(), "root-index-test", "")
	require.NoError(t, err)
	assert.Equal(t, "Welcome", metadata["title"])
}

func TestGetStaticCollectionItems_CollectionNotFound(t *testing.T) {
	ResetStaticCollectionRegistry()

	_, err := GetStaticCollectionItems(context.Background(), "nonexistent")
	assert.Error(t, err)
}

func TestGetStaticCollectionItems_ReturnsAllItems(t *testing.T) {
	ResetStaticCollectionRegistry()

	items := []collection_dto.ContentItem{
		{
			ID:   "item-1",
			URL:  "/blog/post-1",
			Slug: "post-1",
			Metadata: map[string]any{
				"title": "Post 1",
			},
		},
		{
			ID:   "item-2",
			URL:  "/blog/post-2",
			Slug: "post-2",
			Metadata: map[string]any{
				"title": "Post 2",
			},
		},
		{
			ID:   "item-3",
			URL:  "/blog/post-3",
			Slug: "post-3",
			Metadata: map[string]any{
				"title": "Post 3",
			},
		},
	}

	encoder := collection_adapters.NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	RegisterStaticCollectionBlob(context.Background(), "all-items-test", blob)

	allItems, err := GetStaticCollectionItems(context.Background(), "all-items-test")
	require.NoError(t, err)

	assert.Len(t, allItems, 3)

	for i, item := range allItems {
		title, ok := item["title"].(string)
		if !assert.True(t, ok, "item %d: expected title to be string", i) {
			continue
		}
		assert.NotEmpty(t, title, "item %d: expected non-empty title", i)
	}
}

func TestGetStaticCollectionItems_EncoderRejectsEmptyCollection(t *testing.T) {
	ResetStaticCollectionRegistry()

	items := []collection_dto.ContentItem{}

	encoder := collection_adapters.NewPeriwinkleEncoder()
	_, err := encoder.EncodeCollection(items)
	require.Error(t, err)

	assert.ErrorContains(t, err, "empty")
}

func TestGetStaticCollectionItems_UnregisteredCollection(t *testing.T) {
	ResetStaticCollectionRegistry()

	_, err := GetStaticCollectionItems(context.Background(), "nonexistent-collection")
	assert.Error(t, err)
}

func TestGetStaticCollectionItems_NotFoundListingConcurrentWithRegistration(t *testing.T) {
	ResetStaticCollectionRegistry()
	t.Cleanup(ResetStaticCollectionRegistry)

	const (
		writers              = 64
		collectionsPerWriter = 16
		readers              = 4
	)

	blob, err := collection_adapters.NewPeriwinkleEncoder().EncodeCollection([]collection_dto.ContentItem{{ID: "1", URL: "/a", Slug: "a"}})
	require.NoError(t, err)

	stop := make(chan struct{})
	var readersDone sync.WaitGroup
	for range readers {
		readersDone.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				_, err := GetStaticCollectionItems(context.Background(), "missing")
				assert.Error(t, err)
			}
		})
	}

	var writersDone sync.WaitGroup
	for writer := range writers {
		writersDone.Go(func() {
			for collection := range collectionsPerWriter {
				RegisterStaticCollectionBlob(context.Background(), "collection-"+strconv.Itoa(writer)+"-"+strconv.Itoa(collection), blob)
			}
		})
	}
	writersDone.Wait()
	close(stop)
	readersDone.Wait()

	assert.Len(t, NewDefaultStaticCollectionRegistry().List(), writers*collectionsPerWriter)
}

func TestDefaultStaticCollectionRegistry_GetItem(t *testing.T) {
	ResetStaticCollectionRegistry()

	items := []collection_dto.ContentItem{
		{
			ID:   "registry-item",
			URL:  "/registry/item",
			Slug: "item",
			Metadata: map[string]any{
				"title": "Registry Item",
			},
		},
	}

	encoder := collection_adapters.NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	RegisterStaticCollectionBlob(context.Background(), "get-item-test", blob)

	registry := NewDefaultStaticCollectionRegistry()
	result, err := registry.GetItem(context.Background(), "get-item-test", "item")
	require.NoError(t, err)

	assert.Equal(t, "Registry Item", result.Metadata["title"])
}

func TestDefaultStaticCollectionRegistry_GetItem_NotFound(t *testing.T) {
	ResetStaticCollectionRegistry()

	registry := NewDefaultStaticCollectionRegistry()
	_, err := registry.GetItem(context.Background(), "nonexistent", "/some/route")
	assert.Error(t, err)
}

func TestDefaultStaticCollectionRegistry_GetAllItems(t *testing.T) {
	ResetStaticCollectionRegistry()

	items := []collection_dto.ContentItem{
		{
			ID:   "all-1",
			URL:  "/all/1",
			Slug: "1",
			Metadata: map[string]any{
				"title": "Item 1",
			},
		},
		{
			ID:   "all-2",
			URL:  "/all/2",
			Slug: "2",
			Metadata: map[string]any{
				"title": "Item 2",
			},
		},
	}

	encoder := collection_adapters.NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	RegisterStaticCollectionBlob(context.Background(), "get-all-test", blob)

	registry := NewDefaultStaticCollectionRegistry()
	allItems, err := registry.GetAllItems(t.Context(), "get-all-test")
	require.NoError(t, err)

	assert.Len(t, allItems, 2)
}

func TestStaticCollectionRegistry_ConcurrentRegister(t *testing.T) {
	ResetStaticCollectionRegistry()

	var wg sync.WaitGroup
	numGoroutines := 100

	for i := range numGoroutines {
		index := i
		wg.Go(func() {
			name := "concurrent-" + string(rune('A'+index%26))
			RegisterStaticCollectionBlob(context.Background(), name, []byte("data"))
		})
	}

	wg.Wait()

	registry := NewDefaultStaticCollectionRegistry()
	names := registry.List()
	assert.NotEmpty(t, names, "expected at least one collection to be registered")
}

func TestStaticCollectionRegistry_ConcurrentRead(t *testing.T) {
	ResetStaticCollectionRegistry()

	items := []collection_dto.ContentItem{
		{
			ID:   "concurrent-item",
			URL:  "/concurrent/item",
			Slug: "item",
			Metadata: map[string]any{
				"title": "Concurrent Item",
			},
		},
	}

	encoder := collection_adapters.NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	RegisterStaticCollectionBlob(context.Background(), "concurrent-read", blob)

	var wg sync.WaitGroup
	numGoroutines := 100

	for range numGoroutines {
		wg.Go(func() {
			_, _, _, err := GetStaticCollectionItem(context.Background(), "concurrent-read", "item")
			assert.NoError(t, err)
		})
	}

	wg.Wait()
}

func TestStaticCollectionRegistry_ConcurrentHas(t *testing.T) {
	ResetStaticCollectionRegistry()

	RegisterStaticCollectionBlob(context.Background(), "has-concurrent", []byte("data"))

	var wg sync.WaitGroup
	numGoroutines := 100

	for range numGoroutines {
		wg.Go(func() {
			assert.True(t, HasStaticCollection("has-concurrent"))
		})
	}

	wg.Wait()
}

func TestResetStaticCollectionRegistry(t *testing.T) {
	ResetStaticCollectionRegistry()

	for _, name := range []string{"reset-a", "reset-b"} {
		RegisterStaticCollectionBlob(context.Background(), name, []byte("data"))
	}

	registry := NewDefaultStaticCollectionRegistry()
	require.Len(t, registry.List(), 2, "expected 2 collections before reset")

	ResetStaticCollectionRegistry()

	assert.Empty(t, registry.List(), "expected 0 collections after reset")
}

func TestNewDefaultASTDecoder(t *testing.T) {
	decoder := NewDefaultASTDecoder()
	require.NotNil(t, decoder, "NewDefaultASTDecoder() returned nil")
}

func TestGetStaticCollectionNavigation_NotFound(t *testing.T) {
	ResetStaticCollectionRegistry()

	_, err := GetStaticCollectionNavigation(
		context.Background(),
		"nonexistent-nav",
		collection_dto.DefaultNavigationConfig(),
	)
	assert.Error(t, err)
}

func TestGetStaticCollectionNavigation_BuildsTree(t *testing.T) {
	ResetStaticCollectionRegistry()

	items := []collection_dto.ContentItem{
		{
			ID:     "intro",
			Slug:   "intro",
			URL:    "/docs/intro",
			Locale: "en",
			Metadata: map[string]any{
				"Title": "Introduction",
				"Navigation": map[string]any{
					"Groups": map[string]any{
						"sidebar": map[string]any{
							"Section": "guides",
							"Order":   float64(1),
						},
					},
				},
			},
		},
		{
			ID:     "install",
			Slug:   "install",
			URL:    "/docs/install",
			Locale: "en",
			Metadata: map[string]any{
				"Title": "Installation",
				"Navigation": map[string]any{
					"Groups": map[string]any{
						"sidebar": map[string]any{
							"Section": "guides",
							"Order":   float64(2),
						},
					},
				},
			},
		},
	}

	encoder := collection_adapters.NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	RegisterStaticCollectionBlob(context.Background(), "nav-test", blob)

	groups, err := GetStaticCollectionNavigation(
		context.Background(),
		"nav-test",
		collection_dto.NavigationConfig{
			IncludeHidden:  false,
			DefaultOrder:   999,
			GroupBySection: true,
		},
	)
	require.NoError(t, err)

	require.NotNil(t, groups, "Expected non-nil navigation groups")

	assert.Contains(t, groups.Groups, "sidebar")
}

func TestGetStaticCollectionNavigation_CachesResult(t *testing.T) {
	ResetStaticCollectionRegistry()

	items := []collection_dto.ContentItem{
		{
			ID:     "cached-item",
			Slug:   "cached",
			URL:    "/docs/cached",
			Locale: "en",
			Metadata: map[string]any{
				"Title": "Cached",
				"Navigation": map[string]any{
					"Groups": map[string]any{
						"sidebar": map[string]any{
							"Section": "guides",
							"Order":   float64(1),
						},
					},
				},
			},
		},
	}

	encoder := collection_adapters.NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection(items)
	require.NoError(t, err)

	RegisterStaticCollectionBlob(context.Background(), "cache-test", blob)

	config := collection_dto.NavigationConfig{
		IncludeHidden:  false,
		DefaultOrder:   999,
		GroupBySection: true,
	}

	first, err := GetStaticCollectionNavigation(context.Background(), "cache-test", config)
	require.NoError(t, err)

	second, err := GetStaticCollectionNavigation(context.Background(), "cache-test", config)
	require.NoError(t, err)

	assert.Same(t, first, second, "expected same pointer from cached navigation")
}

func TestTryGetCachedNavigation_CacheMiss(t *testing.T) {
	ResetStaticCollectionRegistry()

	freshItems := []map[string]any{
		{"Title": "Not from registry"},
	}

	_, ok := TryGetCachedNavigation(
		context.Background(),
		freshItems,
		collection_dto.DefaultNavigationConfig(),
	)
	assert.False(t, ok, "expected cache miss for items not from the registry")
}

func TestTryGetCachedNavigation_EmptySlice(t *testing.T) {
	ResetStaticCollectionRegistry()

	_, ok := TryGetCachedNavigation(
		context.Background(),
		[]map[string]any{},
		collection_dto.DefaultNavigationConfig(),
	)
	assert.False(t, ok, "expected cache miss for empty slice")
}

func TestMetadataToContentItems(t *testing.T) {
	t.Run("EmptyInput", func(t *testing.T) {
		result := metadataToContentItems(nil)
		assert.Len(t, result, 0)
	})

	t.Run("PopulatesFieldsFromMetadata", func(t *testing.T) {
		items := []map[string]any{
			{
				"ID":     "item-1",
				"Slug":   "intro",
				"Locale": "en",
				"URL":    "/docs/intro",
				"Title":  "Introduction",
			},
		}

		result := metadataToContentItems(items)
		require.Len(t, result, 1)

		item := result[0]
		assert.Equal(t, "item-1", item.ID)
		assert.Equal(t, "intro", item.Slug)
		assert.Equal(t, "en", item.Locale)
		assert.Equal(t, "/docs/intro", item.URL)
	})

	t.Run("MissingKeysUseZeroValues", func(t *testing.T) {
		items := []map[string]any{
			{"Title": "No ID or URL"},
		}

		result := metadataToContentItems(items)
		require.Len(t, result, 1)

		item := result[0]
		assert.Empty(t, item.ID)
		assert.Empty(t, item.URL)

	})
}

func TestRegisterStaticCollectionBlob_ConcurrentWithReadersLosesNoCollection(t *testing.T) {
	ResetStaticCollectionRegistry()
	t.Cleanup(ResetStaticCollectionRegistry)

	const writers = 32

	encoder := collection_adapters.NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection([]collection_dto.ContentItem{
		{ID: "item-1", URL: "/blog/post-1", Slug: "post-1", Metadata: map[string]any{"title": "Post 1"}},
	})
	require.NoError(t, err)
	RegisterStaticCollectionBlob(context.Background(), "base", blob)

	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				items, getErr := GetStaticCollectionItems(context.Background(), "base")
				if !assert.NoError(t, getErr, "a registered collection must stay visible during writes") {
					return
				}
				if !assert.Len(t, items, 1) {
					return
				}
			}
		})
	}

	var writersDone sync.WaitGroup
	for index := range writers {
		writersDone.Go(func() {
			RegisterStaticCollectionBlob(context.Background(), "collection-"+strconv.Itoa(index), blob)
		})
	}
	writersDone.Wait()
	close(stop)
	readers.Wait()

	assert.Len(t, NewDefaultStaticCollectionRegistry().List(), writers+1,
		"concurrent copy-on-write registration must not drop a collection")
}

func BenchmarkGetStaticCollectionItems_Parallel(b *testing.B) {
	ResetStaticCollectionRegistry()
	b.Cleanup(ResetStaticCollectionRegistry)

	encoder := collection_adapters.NewPeriwinkleEncoder()
	blob, err := encoder.EncodeCollection([]collection_dto.ContentItem{
		{ID: "item-1", URL: "/blog/post-1", Slug: "post-1", Metadata: map[string]any{"title": "Post 1"}},
	})
	require.NoError(b, err)
	for _, name := range []string{"blog", "docs", "news", "guides"} {
		RegisterStaticCollectionBlob(context.Background(), name, blob)
	}

	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := GetStaticCollectionItems(context.Background(), "docs"); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

func TestResolveMetadata(t *testing.T) {
	errDecodeFailed := errors.New("decode failed")

	encodedItems := []collection_dto.EncodedCollectionItem{
		{Slug: "corrupt", MetadataErr: errTestMetadataUnreadable},
		{Slug: "empty"},
		{Slug: "null"},
		{Slug: "valid", Metadata: map[string]any{"title": "Valid"}},
	}

	testCases := []struct {
		openErr      error
		wantMetadata map[string]any
		wantErrIs    error
		name         string
		slug         string
		wantErr      bool
	}{
		{
			name:         "valid metadata is decoded",
			slug:         "valid",
			wantMetadata: map[string]any{"title": "Valid"},
		},
		{
			name:      "missing slug is reported as not in blob",
			slug:      "missing",
			wantErr:   true,
			wantErrIs: errSlugNotFound,
		},
		{
			name:      "open error is propagated",
			slug:      "valid",
			openErr:   errDecodeFailed,
			wantErr:   true,
			wantErrIs: errDecodeFailed,
		},
		{
			name:    "corrupt metadata JSON is propagated",
			slug:    "corrupt",
			wantErr: true,
		},
		{
			name:         "an item without metadata resolves to an empty map",
			slug:         "empty",
			wantMetadata: map[string]any{},
		},
		{
			name:         "null metadata resolves to an empty map",
			slug:         "null",
			wantMetadata: map[string]any{},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			data := newOpenedTestCollection(encodedItems, testCase.openErr)

			metadata, contentAST, excerptAST, err := getItemFromData(t.Context(), nil, data, "docs", testCase.slug)

			assert.Nil(t, contentAST)
			assert.Nil(t, excerptAST)
			if testCase.wantErr {
				require.Error(t, err)
				assert.Nil(t, metadata)
				assert.Contains(t, err.Error(), testCase.slug)
				if testCase.wantErrIs != nil {
					assert.ErrorIs(t, err, testCase.wantErrIs)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.wantMetadata, metadata)
		})
	}
}

func TestGetItemFromData_CorruptMetadataIsReported(t *testing.T) {
	data := newOpenedTestCollection([]collection_dto.EncodedCollectionItem{{Slug: "broken", MetadataErr: errTestMetadataUnreadable}}, nil)

	for range 2 {
		metadata, contentAST, excerptAST, err := getItemFromData(t.Context(), nil, data, "docs", "broken")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "decoding metadata")
		assert.Nil(t, metadata)
		assert.Nil(t, contentAST)
		assert.Nil(t, excerptAST)
	}
	items, err := data.allItemsSlice(t.Context())
	require.NoError(t, err)
	assert.Empty(t, items, "an item with corrupt metadata is not usable")
}

func newOpenedTestCollection(encoded []collection_dto.EncodedCollectionItem, openErr error) *staticCollectionData {
	opened := &openedStaticCollection{openErr: openErr}
	if openErr == nil {
		opened.items = collection_dto.EncodedItems(encoded)
		opened.metadata = make([]atomic.Pointer[itemMetadata], len(encoded))
	}
	data := &staticCollectionData{name: "docs", blob: []byte("blob")}
	data.openOnce.Do(func() {
		data.opened = opened
	})
	return data
}

func TestDescribeDecodeFailure(t *testing.T) {
	mismatchErr := fmt.Errorf("decoding: %w", collection_adapters.ErrSchemaVersionMismatch)
	assert.Equal(t, "Skipping collection blob: schema version mismatch (recompile required)", describeDecodeFailure(mismatchErr))

	_, truncatedErr := collection_adapters.NewPeriwinkleEncoder().OpenCollection([]byte{0x01, 0x02})
	require.ErrorIs(t, truncatedErr, collection_adapters.ErrCorruptBlob)
	assert.Equal(t, "Skipping collection blob: truncated or corrupt", describeDecodeFailure(truncatedErr))
}

func TestRegisterStaticCollectionBlob_CorruptBlobIsReportedOnLookup(t *testing.T) {
	ResetStaticCollectionRegistry()
	t.Cleanup(ResetStaticCollectionRegistry)

	blob, err := collection_adapters.NewPeriwinkleEncoder().EncodeCollection([]collection_dto.ContentItem{
		{ID: "1", Slug: "post", Metadata: map[string]any{"Title": "Post"}},
	})
	require.NoError(t, err)
	corrupt := append([]byte(nil), blob...)
	corrupt[len(corrupt)-1] ^= 0xFF

	RegisterStaticCollectionBlob(t.Context(), "corrupt", corrupt)

	items, err := GetStaticCollectionItems(context.Background(), "corrupt")
	require.ErrorIs(t, err, collection_adapters.ErrCorruptBlob)
	assert.Nil(t, items)

	_, _, _, err = GetStaticCollectionItem(t.Context(), "corrupt", "post")
	require.ErrorIs(t, err, collection_adapters.ErrCorruptBlob)
}

func TestRegisterStaticCollectionBlob_TruncatedBlobReportsError(t *testing.T) {
	ResetStaticCollectionRegistry()
	t.Cleanup(ResetStaticCollectionRegistry)

	RegisterStaticCollectionBlob(t.Context(), "truncated", []byte{0x01, 0x02, 0x03})

	items, err := GetStaticCollectionItems(context.Background(), "truncated")
	require.ErrorIs(t, err, collection_adapters.ErrCorruptBlob)
	assert.Nil(t, items)
}

func TestTryGetCachedNavigation_StaleGenerationMissesAfterReregistration(t *testing.T) {
	ResetStaticCollectionRegistry()
	t.Cleanup(ResetStaticCollectionRegistry)

	encoder := collection_adapters.NewPeriwinkleEncoder()
	firstBlob, err := encoder.EncodeCollection([]collection_dto.ContentItem{
		{ID: "1", Slug: "first", Metadata: map[string]any{"ID": "1", "Slug": "first", "Title": "First"}},
	})
	require.NoError(t, err)
	secondBlob, err := encoder.EncodeCollection([]collection_dto.ContentItem{
		{ID: "2", Slug: "second", Metadata: map[string]any{"ID": "2", "Slug": "second", "Title": "Second"}},
	})
	require.NoError(t, err)

	RegisterStaticCollectionBlob(t.Context(), "docs", firstBlob)
	firstItems, err := GetStaticCollectionItems(context.Background(), "docs")
	require.NoError(t, err)

	config := collection_dto.DefaultNavigationConfig()
	_, hit := TryGetCachedNavigation(t.Context(), firstItems, config)
	require.True(t, hit, "current generation items must hit navigation cache")

	RegisterStaticCollectionBlob(t.Context(), "docs", secondBlob)
	_, hit = TryGetCachedNavigation(t.Context(), firstItems, config)
	assert.False(t, hit, "stale generation items must miss navigation cache after re-registration")
}

func TestLookupStaticCollectionItem(t *testing.T) {
	ResetStaticCollectionRegistry()
	t.Cleanup(ResetStaticCollectionRegistry)

	blob, err := collection_adapters.NewPeriwinkleEncoder().EncodeCollection([]collection_dto.ContentItem{
		{ID: "1", Slug: "guides/start", URL: "/guides/start", Metadata: map[string]any{"title": "Start"}},
	})
	require.NoError(t, err)
	RegisterStaticCollectionBlob(t.Context(), "metadata-test", blob)

	type page struct {
		Title string `json:"title"`
	}
	metadata, err := LookupStaticCollectionItem(t.Context(), "metadata-test", "/guides/start/")
	require.NoError(t, err)
	var got page
	require.NoError(t, metadata.Into(reflect.ValueOf(&got).Elem()))
	assert.Equal(t, "Start", got.Title)
	title, found := metadata.LookupString("title")
	require.True(t, found)
	assert.Equal(t, "Start", title)

	_, err = LookupStaticCollectionItem(t.Context(), "metadata-test", "absent")
	require.ErrorIs(t, err, errSlugNotFound)

	_, err = LookupStaticCollectionItem(t.Context(), "metadata-test", strings.Repeat("a", maxLookupSlugBytes+1))
	require.ErrorIs(t, err, errSlugNotFound)

	_, err = LookupStaticCollectionItem(t.Context(), "missing-collection", "guides/start")
	require.Error(t, err)

	loader := newDefaultCollectionItemsLoader()
	metadata, err = loader.GetItemMetadata(t.Context(), "metadata-test", "guides/start")
	require.NoError(t, err)
	title, found = metadata.LookupString("title")
	require.True(t, found)
	assert.Equal(t, "Start", title)
}

func TestConfigureStaticCollectionLimits_AppliesToRegisteredCollections(t *testing.T) {
	ResetStaticCollectionRegistry()
	t.Cleanup(func() {
		collection_adapters.ConfigureFrameLimits(collection_adapters.CollectionLimits{})
		ResetStaticCollectionRegistry()
	})

	blob, err := collection_adapters.NewPeriwinkleEncoder().EncodeCollection([]collection_dto.ContentItem{
		{ID: "1", Slug: "a", Metadata: map[string]any{"title": "A"}},
		{ID: "2", Slug: "b", Metadata: map[string]any{"title": "B"}},
	})
	require.NoError(t, err)
	RegisterStaticCollectionBlob(t.Context(), "limits-test", blob)

	items, err := GetStaticCollectionItems(context.Background(), "limits-test")
	require.NoError(t, err)
	require.Len(t, items, 2)

	ConfigureStaticCollectionLimits(collection_adapters.CollectionLimits{MaxItems: 1})

	_, err = GetStaticCollectionItems(context.Background(), "limits-test")
	require.ErrorIs(t, err, collection_adapters.ErrCorruptBlob, "the opened collection must be reopened under the new limits")

	ConfigureStaticCollectionLimits(collection_adapters.CollectionLimits{})
	items, err = GetStaticCollectionItems(context.Background(), "limits-test")
	require.NoError(t, err)
	assert.Len(t, items, 2)
}

func newEagerReferenceCollection(blob []byte) *eagerReferenceCollection {
	encoded, err := decodeCollectionForTest(blob)
	if err != nil {
		return &eagerReferenceCollection{decodeErr: err}
	}
	reference := &eagerReferenceCollection{
		encoded:   encoded,
		items:     make([]map[string]any, 0, len(encoded)),
		slugIndex: make(map[string]int, len(encoded)),
	}
	for index := range encoded {
		item := &encoded[index]
		if item.Slug == "" || !utf8.ValidString(item.Slug) {
			continue
		}
		metadata, err := item.Metadata, item.MetadataErr
		if err != nil {
			continue
		}
		if metadata == nil {
			metadata = make(map[string]any)
		}
		reference.slugIndex[item.Slug] = len(reference.items)
		reference.items = append(reference.items, metadata)
	}
	return reference
}

func (reference *eagerReferenceCollection) lookup(collectionName, rawSlug string) (map[string]any, *collection_dto.EncodedCollectionItem, error) {
	slug, ok := normaliseLookupSlug(rawSlug)
	if !ok {
		if reference.decodeErr != nil {
			return nil, nil, fmt.Errorf("finding item in collection %q: %w", collectionName, reference.decodeErr)
		}
		return nil, nil, fmt.Errorf("finding item in collection %q: %w: slug length %d exceeds cap %d",
			collectionName, errSlugNotFound, len(rawSlug), maxLookupSlugBytes)
	}
	if reference.decodeErr != nil {
		return nil, nil, fmt.Errorf("finding item %q in collection %q: %w", slug, collectionName, reference.decodeErr)
	}
	position, found := slices.BinarySearchFunc(reference.encoded, slug, func(item collection_dto.EncodedCollectionItem, target string) int {
		return strings.Compare(item.Slug, target)
	})
	if !found {
		return nil, nil, fmt.Errorf("finding item %q in collection %q: %w",
			slug, collectionName, errSlugNotFound)
	}
	item := &reference.encoded[position]
	if index, indexed := reference.slugIndex[slug]; indexed {
		return reference.items[index], item, nil
	}
	metadata, err := item.Metadata, item.MetadataErr
	if err == nil && len(metadata) == 0 {
		return nil, item, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("decoding metadata for item %q in collection %q: %w", slug, collectionName, err)
	}
	return metadata, item, nil
}

func differentialFixtures(t *testing.T) []differentialFixture {
	t.Helper()
	realistic := encodeDifferentialBlob(t, 500)

	edgeCases, err := collection_pwk.EncodeStaticCollection(nil, &collection_pwk.StaticCollection{Items: []collection_pwk.ContentItem{
		{Slug: "empty"},
		{Slug: "index", Metadata: inlineStringMap("Title", "Home", "Slug", "index")},
		{Slug: "not-an-object", Metadata: new(wire.ListValue(wire.StringValue("a"), wire.StringValue("b")))},
		{Slug: "null", Metadata: new(wire.NullValue())},
		{Slug: "with-ast", Metadata: inlineStringMap("Title", "AST"), ContentAST: encodeDifferentialAST(t, "Body"), ExcerptAST: encodeDifferentialAST(t, "Excerpt")},
	}}, wire.WithChecksum(true))
	require.NoError(t, err)

	corrupt := slices.Clone(realistic)
	corrupt[len(corrupt)-1] ^= 0xFF

	staleSchema, err := os.ReadFile(filepath.Join("..", "collection_adapters", "testdata", "flatbuffers_era_data.bin"))
	require.NoError(t, err)

	return []differentialFixture{
		{name: "realistic", blob: realistic},
		{name: "edge cases", blob: edgeCases},
		{name: "corrupt", blob: corrupt},
		{name: "truncated", blob: realistic[:len(realistic)/2]},
		{name: "stale schema", blob: staleSchema},
	}
}

func encodeDifferentialBlob(t *testing.T, count int) []byte {
	t.Helper()
	items := make([]collection_dto.ContentItem, count)
	for index := range count {
		slug := fmt.Sprintf("post-%04d", index)
		switch index % 3 {
		case 1:
			slug = fmt.Sprintf("café/記事-%04d", index)
		case 2:
			slug = fmt.Sprintf("guides/section-%d/page-%04d", index%7, index)
		}
		if index == 0 {
			slug = rootIndexSlug
		}
		item := collection_dto.ContentItem{
			ID:   fmt.Sprintf("item-%d", index),
			Slug: slug,
			URL:  "/docs/" + slug,
			Metadata: map[string]any{
				"ID":     fmt.Sprintf("item-%d", index),
				"Slug":   slug,
				"URL":    "/docs/" + slug,
				"Locale": []string{"en", "fr"}[index%2],
				"Title":  fmt.Sprintf("Page %d", index),
				"Tags":   []any{"go", fmt.Sprintf("tag-%d", index%5)},
				"Navigation": map[string]any{
					"Groups": map[string]any{
						"sidebar": map[string]any{"Section": fmt.Sprintf("section-%d", index%4), "Order": float64(index % 9)},
					},
				},
			},
			ContentAST: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
				NodeType: ast_domain.NodeElement,
				TagName:  "p",
				Children: []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText, TextContent: fmt.Sprintf("Body %d", index)}},
			}}},
		}
		if index%4 == 0 {
			item.ExcerptAST = &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
				NodeType: ast_domain.NodeText, TextContent: fmt.Sprintf("Excerpt %d", index),
			}}}
		}
		items[index] = item
	}
	blob, err := collection_adapters.NewPeriwinkleEncoder().EncodeCollection(items)
	require.NoError(t, err)
	return blob
}

func encodeDifferentialAST(t *testing.T, text string) []byte {
	t.Helper()
	encoded, err := ast_adapters.EncodeAST(&ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
		NodeType: ast_domain.NodeElement,
		TagName:  "p",
		Children: []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText, TextContent: text}},
	}}})
	require.NoError(t, err)
	return encoded
}

func differentialLookupSlugs(reference *eagerReferenceCollection) []string {
	slugs := []string{"", "/", "missing", "/missing/", strings.Repeat("x", maxLookupSlugBytes+10), "post-0001/", "/" + rootIndexSlug}
	for index := range reference.encoded {
		slugs = append(slugs, reference.encoded[index].Slug, "/"+reference.encoded[index].Slug+"/")
	}
	return slugs
}

func assertLookupMatchesReference(t *testing.T, reference *eagerReferenceCollection, collectionName, slug string) {
	t.Helper()
	wantMetadata, wantItem, wantErr := reference.lookup(collectionName, slug)
	metadata, contentAST, excerptAST, err := GetStaticCollectionItem(t.Context(), collectionName, slug)

	if wantErr != nil {
		require.Error(t, err, "slug %q", slug)
		assert.Equal(t, wantErr.Error(), err.Error(), "slug %q", slug)
		for _, sentinel := range []error{errSlugNotFound, collection_adapters.ErrCorruptBlob, collection_adapters.ErrSchemaVersionMismatch} {
			assert.Equal(t, errors.Is(wantErr, sentinel), errors.Is(err, sentinel), "slug %q sentinel %v", slug, sentinel)
		}
		return
	}
	require.NoError(t, err, "slug %q", slug)
	assert.Equal(t, wantMetadata, metadata, "slug %q", slug)
	assertASTMatchesBytes(t, wantItem.ContentAST, contentAST)
	assertASTMatchesBytes(t, wantItem.ExcerptAST, excerptAST)
}

func assertASTMatchesBytes(t *testing.T, encoded []byte, got *ast_domain.TemplateAST) {
	t.Helper()
	if len(encoded) == 0 {
		assert.Nil(t, got)
		return
	}
	want, err := ast_adapters.DecodeASTForRender(t.Context(), encoded)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func mapIdentity(metadata map[string]any) uintptr {
	return reflect.ValueOf(metadata).Pointer()
}

func TestStaticCollectionLazy_MatchesEagerReference(t *testing.T) {
	for _, fixture := range differentialFixtures(t) {
		for _, allItemsFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/all_items_first=%t", fixture.name, allItemsFirst), func(t *testing.T) {
				ResetStaticCollectionRegistry()
				t.Cleanup(ResetStaticCollectionRegistry)
				reference := newEagerReferenceCollection(fixture.blob)

				RegisterStaticCollectionBlob(t.Context(), "differential", fixture.blob)

				data, err := getCollectionData("differential")
				require.NoError(t, err)
				assert.Nil(t, data.opened, "registration must not open the blob")

				var allItems []map[string]any
				if allItemsFirst {
					allItems, err = GetStaticCollectionItems(context.Background(), "differential")
					if reference.decodeErr != nil {
						require.Error(t, err)
						assert.ErrorContains(t, err, reference.decodeErr.Error())
						assert.Nil(t, allItems)
					} else {
						require.NoError(t, err)
					}
				}
				for _, slug := range differentialLookupSlugs(reference) {
					assertLookupMatchesReference(t, reference, "differential", slug)
				}
				if !allItemsFirst {
					allItems, err = GetStaticCollectionItems(context.Background(), "differential")
					if reference.decodeErr != nil {
						require.Error(t, err)
						assert.ErrorContains(t, err, reference.decodeErr.Error())
						assert.Nil(t, allItems)
					} else {
						require.NoError(t, err)
					}
				}

				if reference.decodeErr != nil {
					return
				}

				assert.Equal(t, reference.items, allItems, "all items must match the eager decode in order and content")
				again, err := GetStaticCollectionItems(context.Background(), "differential")
				require.NoError(t, err)
				assert.Equal(t, sliceDataPointer(allItems), sliceDataPointer(again), "all items must be the same slice on every call")
				assertMetadataShared(t, reference, allItems)
			})
		}
	}
}

func assertMetadataShared(t *testing.T, reference *eagerReferenceCollection, allItems []map[string]any) {
	t.Helper()
	for slug, index := range reference.slugIndex {
		metadata, _, _, err := GetStaticCollectionItem(t.Context(), "differential", slug)
		require.NoError(t, err)
		assert.Equal(t, mapIdentity(allItems[index]), mapIdentity(metadata), "slug %q must share its metadata map", slug)
	}
}

func TestStaticCollectionLazy_NavigationMatchesEagerReference(t *testing.T) {
	ResetStaticCollectionRegistry()
	t.Cleanup(ResetStaticCollectionRegistry)
	blob := encodeDifferentialBlob(t, 500)
	reference := newEagerReferenceCollection(blob)
	RegisterStaticCollectionBlob(t.Context(), "differential", blob)

	configs := []collection_dto.NavigationConfig{
		{Locale: "en", DefaultOrder: 999, GroupBySection: true},
		{Locale: "fr", IncludeHidden: true},
		{Locale: "en", DefaultOrder: 5},
	}
	for _, config := range configs {
		want := NewNavigationBuilder().BuildNavigationGroups(t.Context(), metadataToContentItems(reference.items), config)

		groups, err := GetStaticCollectionNavigation(t.Context(), "differential", config)
		require.NoError(t, err)
		assert.Equal(t, want, groups)

		items, err := GetStaticCollectionItems(context.Background(), "differential")
		require.NoError(t, err)
		cached, hit := TryGetCachedNavigation(t.Context(), items, config)
		require.True(t, hit, "the all-items slice must hit the navigation cache")
		assert.Same(t, groups, cached)

		again, err := GetStaticCollectionNavigation(t.Context(), "differential", config)
		require.NoError(t, err)
		assert.Same(t, groups, again)

		_, hit = TryGetCachedNavigation(t.Context(), slices.Clone(items), config)
		assert.False(t, hit, "a copy of the all-items slice must miss the navigation cache")
	}
}

func TestStaticCollectionLazy_NavigationCacheHitBeforeNavigationCall(t *testing.T) {
	ResetStaticCollectionRegistry()
	t.Cleanup(ResetStaticCollectionRegistry)
	blob := encodeDifferentialBlob(t, 50)
	RegisterStaticCollectionBlob(t.Context(), "differential", blob)

	items, err := GetStaticCollectionItems(context.Background(), "differential")
	require.NoError(t, err)

	config := collection_dto.NavigationConfig{Locale: "en"}
	cached, hit := TryGetCachedNavigation(t.Context(), items, config)
	require.True(t, hit)
	groups, err := GetStaticCollectionNavigation(t.Context(), "differential", config)
	require.NoError(t, err)
	assert.Same(t, cached, groups)
}

func TestStaticCollectionLazy_OpenErrorIsCachedAndReturnedOnEveryAccess(t *testing.T) {
	ResetStaticCollectionRegistry()
	t.Cleanup(ResetStaticCollectionRegistry)
	blob := encodeDifferentialBlob(t, 10)
	corrupt := slices.Clone(blob)
	corrupt[len(corrupt)-1] ^= 0xFF
	RegisterStaticCollectionBlob(t.Context(), "corrupt", corrupt)

	data, err := getCollectionData("corrupt")
	require.NoError(t, err)
	require.Nil(t, data.opened)

	_, _, _, firstErr := GetStaticCollectionItem(t.Context(), "corrupt", "post-0003")
	require.ErrorIs(t, firstErr, collection_adapters.ErrCorruptBlob)
	opened := data.opened
	require.NotNil(t, opened)
	require.ErrorIs(t, opened.openErr, collection_adapters.ErrCorruptBlob)

	for range 3 {
		_, _, _, err := GetStaticCollectionItem(t.Context(), "corrupt", "post-0003")
		require.ErrorIs(t, err, collection_adapters.ErrCorruptBlob)
		items, err := GetStaticCollectionItems(context.Background(), "corrupt")
		require.ErrorIs(t, err, collection_adapters.ErrCorruptBlob)
		assert.Nil(t, items)
	}
	assert.Same(t, opened, data.opened, "the blob must be opened only once")
}

func TestStaticCollectionLazy_ConcurrentFirstAccess(t *testing.T) {
	ResetStaticCollectionRegistry()
	t.Cleanup(ResetStaticCollectionRegistry)
	blob := encodeDifferentialBlob(t, 300)
	reference := newEagerReferenceCollection(blob)
	RegisterStaticCollectionBlob(t.Context(), "concurrent", blob)

	const goroutines = 64
	slugs := make([]string, 0, len(reference.encoded))
	for index := range reference.encoded {
		slugs = append(slugs, reference.encoded[index].Slug)
	}

	type observation struct {
		metadata map[string]uintptr
		content  map[string]*ast_domain.TemplateAST
		allItems uintptr
	}
	observations := make([]observation, goroutines)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for worker := range goroutines {
		workers.Go(func() {
			<-start
			seen := observation{metadata: make(map[string]uintptr, len(slugs)), content: make(map[string]*ast_domain.TemplateAST, len(slugs))}
			for offset := range slugs {
				slug := slugs[(offset+worker*7)%len(slugs)]
				metadata, contentAST, _, err := GetStaticCollectionItem(t.Context(), "concurrent", slug)
				if !assert.NoError(t, err) {
					return
				}
				seen.metadata[slug] = mapIdentity(metadata)
				seen.content[slug] = contentAST
				if offset == worker%len(slugs) {
					items, err := GetStaticCollectionItems(context.Background(), "concurrent")
					if !assert.NoError(t, err) {
						return
					}
					seen.allItems = sliceDataPointer(items)
					if _, err := GetStaticCollectionNavigation(t.Context(), "concurrent", collection_dto.NavigationConfig{Locale: "en"}); !assert.NoError(t, err) {
						return
					}
				}
			}
			observations[worker] = seen
		})
	}
	close(start)
	workers.Wait()

	items, err := GetStaticCollectionItems(context.Background(), "concurrent")
	require.NoError(t, err)
	assert.Equal(t, reference.items, items)
	for worker := range observations {
		assert.Equal(t, sliceDataPointer(items), observations[worker].allItems, "worker %d saw a different all-items slice", worker)
		for slug, index := range reference.slugIndex {
			assert.Equal(t, mapIdentity(items[index]), observations[worker].metadata[slug], "worker %d saw a different metadata map for %q", worker, slug)
		}
	}
	for _, slug := range slugs {
		_, contentAST, _, err := GetStaticCollectionItem(t.Context(), "concurrent", slug)
		require.NoError(t, err)
		for worker := range observations {
			if observations[worker].content[slug] != contentAST {
				assert.Equal(t, contentAST, observations[worker].content[slug], "a racing AST decode must be equal to the cached one")
			}
		}
	}
}

func decodeCollectionForTest(blob []byte) ([]collection_dto.EncodedCollectionItem, error) {
	collection, err := collection_adapters.NewPeriwinkleEncoder().OpenCollection(blob)
	if err != nil {
		return nil, err
	}
	items := make([]collection_dto.EncodedCollectionItem, collection.Len())
	for index := range items {
		items[index] = collection.Item(index)
	}
	return items, nil
}

func inlineStringMap(pairs ...string) *wire.Value {
	entries := make(map[string]wire.Value, len(pairs)/2)
	for index := 0; index+1 < len(pairs); index += 2 {
		entries[pairs[index]] = wire.StringValue(pairs[index+1])
	}
	return new(wire.MapValue(entries))
}

func TestCollectionEncoderInstallsThePeriwinkleEncoderOnFirstUse(t *testing.T) {
	original := staticCollectionRegistry.encoder.Load()
	staticCollectionRegistry.encoder.Store(nil)
	t.Cleanup(func() {
		staticCollectionRegistry.encoder.Store(original)
	})

	first := collectionEncoder()
	second := collectionEncoder()

	require.NotNil(t, first)
	assert.IsType(t, collection_adapters.NewPeriwinkleEncoder(), first)
	assert.Equal(t, first, second)
}

func TestCollectionEncoderKeepsAnOverride(t *testing.T) {
	original := collectionEncoder()
	override := &MockEncoder{}
	setCollectionEncoder(override)
	t.Cleanup(func() {
		setCollectionEncoder(original)
	})

	assert.Same(t, override, collectionEncoder())
}
