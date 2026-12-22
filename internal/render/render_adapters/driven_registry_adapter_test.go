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

package render_adapters

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/svgasset"
	"piko.sh/piko/internal/testutil/variantlayers"
)

type cancellingRegistryService struct {
	registry_domain.RegistryService
}

type countingReader struct {
	reader io.Reader
	count  *atomic.Int64
}

const (
	generatedReaderCases = 300
	generatedReaderBytes = 96
)

const (
	pooledSVGLoads = 64
)

type hotEditChains struct {
	build   [5]registry_dto.Variant
	runtime [5]registry_dto.Variant
}

func (cancellingRegistryService) GetMultipleArtefacts(context.Context, []string) ([]*registry_dto.ArtefactMeta, error) {
	return nil, context.Canceled
}

func (r countingReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.count.Add(int64(n))
	return n, err
}

func TestApplyConfigDefaults_NilConfig_ReturnsDefaults(t *testing.T) {
	t.Parallel()

	result := applyConfigDefaults(nil)

	require.NotNil(t, result)
	assert.Equal(t, defaultComponentCacheCapacity, result.ComponentCacheCapacity)
	assert.Equal(t, defaultComponentCacheTTLMinutes*time.Minute, result.ComponentCacheTTL)
	assert.Equal(t, defaultSVGCacheCapacity, result.SVGCacheCapacity)
	assert.Equal(t, defaultSVGCacheTTLMinutes*time.Minute, result.SVGCacheTTL)
}

func TestApplyConfigDefaults_ZeroValues_ReturnsDefaults(t *testing.T) {
	t.Parallel()

	result := applyConfigDefaults(&DataLoaderAdapterConfig{})

	assert.Equal(t, defaultComponentCacheCapacity, result.ComponentCacheCapacity)
	assert.Equal(t, defaultComponentCacheTTLMinutes*time.Minute, result.ComponentCacheTTL)
	assert.Equal(t, defaultSVGCacheCapacity, result.SVGCacheCapacity)
	assert.Equal(t, defaultSVGCacheTTLMinutes*time.Minute, result.SVGCacheTTL)
}

func TestApplyConfigDefaults_CustomValues_PreservesValues(t *testing.T) {
	t.Parallel()

	config := &DataLoaderAdapterConfig{
		ComponentCacheCapacity: 50,
		ComponentCacheTTL:      2 * time.Minute,
		SVGCacheCapacity:       100,
		SVGCacheTTL:            10 * time.Minute,
	}

	result := applyConfigDefaults(config)

	assert.Equal(t, 50, result.ComponentCacheCapacity)
	assert.Equal(t, 2*time.Minute, result.ComponentCacheTTL)
	assert.Equal(t, 100, result.SVGCacheCapacity)
	assert.Equal(t, 10*time.Minute, result.SVGCacheTTL)
}

func TestApplyConfigDefaults_PartialValues_FillsMissing(t *testing.T) {
	t.Parallel()

	config := &DataLoaderAdapterConfig{
		ComponentCacheCapacity: 42,
		SVGCacheTTL:            15 * time.Minute,
	}

	result := applyConfigDefaults(config)

	assert.Equal(t, 42, result.ComponentCacheCapacity)
	assert.Equal(t, defaultComponentCacheTTLMinutes*time.Minute, result.ComponentCacheTTL)
	assert.Equal(t, defaultSVGCacheCapacity, result.SVGCacheCapacity)
	assert.Equal(t, 15*time.Minute, result.SVGCacheTTL)
}

func TestIsContextCancellation(t *testing.T) {
	t.Parallel()

	cancelledContext, cancel := context.WithCancel(t.Context())
	cancel()

	tests := []struct {
		ctx  context.Context
		err  error
		name string
		want bool
	}{
		{name: "context canceled", ctx: cancelledContext, err: context.Canceled, want: true},
		{name: "deadline exceeded", ctx: cancelledContext, err: context.DeadlineExceeded, want: true},
		{
			name: "wrapped cancellation",
			ctx:  cancelledContext,
			err:  fmt.Errorf("fetching SVG artefacts: %w", context.Canceled),
			want: true,
		},
		{name: "genuine error", ctx: cancelledContext, err: errors.New("store unavailable"), want: false},
		{name: "nil error", ctx: cancelledContext, err: nil, want: false},
		{
			name: "store deadline on a live context is a real failure",
			ctx:  t.Context(),
			err:  fmt.Errorf("transaction timed out: %w", context.DeadlineExceeded),
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, isContextCancellation(tc.ctx, tc.err))
		})
	}
}

func TestGetAssetRawSVG_ContextCancelled_WrapsCancellation(t *testing.T) {
	t.Parallel()

	config := &DataLoaderAdapterConfig{
		ComponentCacheCapacity: 10,
		ComponentCacheTTL:      time.Minute,
		SVGCacheCapacity:       10,
		SVGCacheTTL:            time.Minute,
	}
	_, svgCache := createCaches(config)
	defer svgCache.StopAllGoroutines()

	adapter := &DataLoaderRegistryAdapter{
		svgCache:      svgCache,
		svgBulkLoader: createSVGBulkLoader(cancellingRegistryService{}),
	}

	result, err := adapter.GetAssetRawSVG(t.Context(), "asset-1")

	require.Error(t, err)
	assert.Nil(t, result)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestGetComponentMetadata_EmptyType_ReturnsError(t *testing.T) {
	t.Parallel()

	config := &DataLoaderAdapterConfig{
		ComponentCacheCapacity: 10,
		ComponentCacheTTL:      1 * time.Minute,
		SVGCacheCapacity:       10,
		SVGCacheTTL:            1 * time.Minute,
	}
	componentCache, svgCache := createCaches(config)
	defer componentCache.StopAllGoroutines()
	defer svgCache.StopAllGoroutines()

	adapter := &DataLoaderRegistryAdapter{
		componentCache: componentCache,
		svgCache:       svgCache,
	}

	result, err := adapter.GetComponentMetadata(t.Context(), "")

	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "empty componentType")
}

func TestGetAssetRawSVG_EmptyAssetID_ReturnsError(t *testing.T) {
	t.Parallel()

	config := &DataLoaderAdapterConfig{
		ComponentCacheCapacity: 10,
		ComponentCacheTTL:      1 * time.Minute,
		SVGCacheCapacity:       10,
		SVGCacheTTL:            1 * time.Minute,
	}
	componentCache, svgCache := createCaches(config)
	defer componentCache.StopAllGoroutines()
	defer svgCache.StopAllGoroutines()

	adapter := &DataLoaderRegistryAdapter{
		componentCache: componentCache,
		svgCache:       svgCache,
	}

	result, err := adapter.GetAssetRawSVG(t.Context(), "")

	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "empty assetID")
}

func TestClose_NilCaches_DoesNotPanic(t *testing.T) {
	t.Parallel()

	adapter := &DataLoaderRegistryAdapter{}

	assert.NotPanics(t, func() {
		adapter.Close()
	})
}

func TestClose_ValidCaches_StopsGoroutines(t *testing.T) {
	t.Parallel()

	config := &DataLoaderAdapterConfig{
		ComponentCacheCapacity: 10,
		ComponentCacheTTL:      1 * time.Minute,
		SVGCacheCapacity:       10,
		SVGCacheTTL:            1 * time.Minute,
	}
	componentCache, svgCache := createCaches(config)

	adapter := &DataLoaderRegistryAdapter{
		componentCache: componentCache,
		svgCache:       svgCache,
	}

	assert.NotPanics(t, func() {
		adapter.Close()
	})
}

func TestClearComponentCache_NilCache_DoesNotPanic(t *testing.T) {
	t.Parallel()

	adapter := &DataLoaderRegistryAdapter{}

	assert.NotPanics(t, func() {
		adapter.ClearComponentCache(t.Context(), "test-component")
	})
}

func TestClearSvgCache_NilCache_DoesNotPanic(t *testing.T) {
	t.Parallel()

	adapter := &DataLoaderRegistryAdapter{}

	assert.NotPanics(t, func() {
		adapter.ClearSvgCache(t.Context(), "test-svg")
	})
}

func TestGetStats_EmptyCaches_ReturnsZero(t *testing.T) {
	t.Parallel()

	config := &DataLoaderAdapterConfig{
		ComponentCacheCapacity: 10,
		ComponentCacheTTL:      1 * time.Minute,
		SVGCacheCapacity:       10,
		SVGCacheTTL:            1 * time.Minute,
	}
	componentCache, svgCache := createCaches(config)
	defer componentCache.StopAllGoroutines()
	defer svgCache.StopAllGoroutines()

	adapter := &DataLoaderRegistryAdapter{
		componentCache: componentCache,
		svgCache:       svgCache,
	}

	stats := adapter.GetStats()

	assert.Equal(t, 0, stats.ComponentCacheSize)
	assert.Equal(t, 0, stats.SVGCacheSize)
}

func TestGetComponentCacheSize_EmptyCache_ReturnsZero(t *testing.T) {
	t.Parallel()

	config := &DataLoaderAdapterConfig{
		ComponentCacheCapacity: 10,
		ComponentCacheTTL:      1 * time.Minute,
		SVGCacheCapacity:       10,
		SVGCacheTTL:            1 * time.Minute,
	}
	componentCache, svgCache := createCaches(config)
	defer componentCache.StopAllGoroutines()
	defer svgCache.StopAllGoroutines()

	adapter := &DataLoaderRegistryAdapter{
		componentCache: componentCache,
		svgCache:       svgCache,
	}

	assert.Equal(t, 0, adapter.GetComponentCacheSize())
}

func TestGetSVGCacheSize_EmptyCache_ReturnsZero(t *testing.T) {
	t.Parallel()

	config := &DataLoaderAdapterConfig{
		ComponentCacheCapacity: 10,
		ComponentCacheTTL:      1 * time.Minute,
		SVGCacheCapacity:       10,
		SVGCacheTTL:            1 * time.Minute,
	}
	componentCache, svgCache := createCaches(config)
	defer componentCache.StopAllGoroutines()
	defer svgCache.StopAllGoroutines()

	adapter := &DataLoaderRegistryAdapter{
		componentCache: componentCache,
		svgCache:       svgCache,
	}

	assert.Equal(t, 0, adapter.GetSVGCacheSize())
}

func TestBuildLookupSet(t *testing.T) {
	t.Parallel()

	t.Run("empty input returns empty set", func(t *testing.T) {
		t.Parallel()

		result := buildLookupSet(nil)

		assert.Empty(t, result)
	})

	t.Run("single item returns set with one entry", func(t *testing.T) {
		t.Parallel()

		result := buildLookupSet([]string{"alpha"})

		assert.Len(t, result, 1)
		_, exists := result["alpha"]
		assert.True(t, exists)
	})

	t.Run("multiple items returns set with all entries", func(t *testing.T) {
		t.Parallel()

		result := buildLookupSet([]string{"alpha", "beta", "gamma"})

		assert.Len(t, result, 3)
		for _, key := range []string{"alpha", "beta", "gamma"} {
			_, exists := result[key]
			assert.True(t, exists)
		}
	})

	t.Run("duplicates are deduplicated", func(t *testing.T) {
		t.Parallel()

		result := buildLookupSet([]string{"alpha", "alpha", "beta"})

		assert.Len(t, result, 2)
	})
}

func TestFindJSVariant(t *testing.T) {
	t.Parallel()

	t.Run("returns nil for empty variants", func(t *testing.T) {
		t.Parallel()

		result := findJSVariant(&registry_dto.ArtefactMeta{})

		assert.Nil(t, result)
	})

	t.Run("returns nil when no component-js variant exists", func(t *testing.T) {
		t.Parallel()

		variants := []registry_dto.Variant{
			{
				VariantID:    "v1",
				MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "component-css"}),
			},
		}

		result := findJSVariant(&registry_dto.ArtefactMeta{ActualVariants: variants})

		assert.Nil(t, result)
	})

	t.Run("returns nil when component-js exists but role is not entrypoint", func(t *testing.T) {
		t.Parallel()

		variants := []registry_dto.Variant{
			{
				VariantID:    "v1",
				MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "component-js", "role": "minified"}),
			},
		}

		result := findJSVariant(&registry_dto.ArtefactMeta{ActualVariants: variants})

		assert.Nil(t, result)
	})

	t.Run("returns matching variant", func(t *testing.T) {
		t.Parallel()

		variants := []registry_dto.Variant{
			{
				VariantID:    "v1",
				MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "component-css"}),
			},
			{
				VariantID:    "v2",
				StorageKey:   "dist/component.js",
				MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "component-js", "role": "entrypoint"}),
			},
		}

		result := findJSVariant(&registry_dto.ArtefactMeta{ActualVariants: variants})

		require.NotNil(t, result)
		assert.Equal(t, "v2", result.VariantID)
	})

	t.Run("returns first matching variant when multiple exist", func(t *testing.T) {
		t.Parallel()

		variants := []registry_dto.Variant{
			{
				VariantID:    "first",
				MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "component-js", "role": "entrypoint"}),
			},
			{
				VariantID:    "second",
				MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "component-js", "role": "entrypoint"}),
			},
		}

		result := findJSVariant(&registry_dto.ArtefactMeta{ActualVariants: variants})

		require.NotNil(t, result)
		assert.Equal(t, "first", result.VariantID)
	})
}

func TestFindSVGVariant(t *testing.T) {
	t.Parallel()

	t.Run("returns nil for empty variants", func(t *testing.T) {
		t.Parallel()

		artefact := &registry_dto.ArtefactMeta{}

		result := findSVGVariant(artefact)

		assert.Nil(t, result)
	})

	t.Run("prefers minified-svg over source", func(t *testing.T) {
		t.Parallel()

		artefact := &registry_dto.ArtefactMeta{
			ActualVariants: []registry_dto.Variant{
				{
					VariantID:    "source-v",
					MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "source"}),
					Status:       registry_dto.VariantStatusReady,
				},
				{
					VariantID:    "minified-v",
					MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "minified-svg"}),
					Status:       registry_dto.VariantStatusReady,
				},
			},
		}

		result := findSVGVariant(artefact)

		require.NotNil(t, result)
		assert.Equal(t, "minified-v", result.VariantID)
	})

	for _, status := range []registry_dto.VariantStatus{registry_dto.VariantStatusStale, registry_dto.VariantStatusPending} {
		t.Run("falls back to source while minified-svg is "+string(status), func(t *testing.T) {
			t.Parallel()

			artefact := &registry_dto.ArtefactMeta{
				ActualVariants: []registry_dto.Variant{
					{
						VariantID:    "minified-v",
						MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "minified-svg"}),
						Status:       status,
					},
					{
						VariantID:    "source-v",
						MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "source"}),
						Status:       registry_dto.VariantStatusReady,
					},
				},
			}

			result := findSVGVariant(artefact)

			require.NotNil(t, result)
			assert.Equal(t, "source-v", result.VariantID,
				"a minified variant that is still being rebuilt holds the previous drawing")
		})
	}

	t.Run("falls back to source when no minified variant", func(t *testing.T) {
		t.Parallel()

		artefact := &registry_dto.ArtefactMeta{
			ActualVariants: []registry_dto.Variant{
				{
					VariantID:    "source-v",
					MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "source"}),
				},
			},
		}

		result := findSVGVariant(artefact)

		require.NotNil(t, result)
		assert.Equal(t, "source-v", result.VariantID)
	})

	t.Run("returns nil when no matching type", func(t *testing.T) {
		t.Parallel()

		artefact := &registry_dto.ArtefactMeta{
			ActualVariants: []registry_dto.Variant{
				{
					VariantID:    "v1",
					MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "component-js"}),
				},
			},
		}

		result := findSVGVariant(artefact)

		assert.Nil(t, result)
	})
}

func TestParseRawSVGData(t *testing.T) {
	t.Parallel()

	t.Run("simple SVG", func(t *testing.T) {
		t.Parallel()

		parsed := parseRawSVGData(t.Context(), "icon-home", []byte(`<svg viewBox="0 0 24 24"><path d="M12 2"></path></svg>`))

		require.Len(t, parsed.Attributes, 1)
		assert.Equal(t, "viewBox", parsed.Attributes[0].Name)
		assert.Equal(t, "0 0 24 24", parsed.Attributes[0].Value)
		assert.Equal(t, `<path d="M12 2"></path>`, parsed.InnerHTML)
		assert.Equal(t, `<symbol id="icon-home" viewBox="0 0 24 24"><path d="M12 2"></path></symbol>`, parsed.CachedSymbol)
	})

	t.Run("no matching tag falls back to full HTML", func(t *testing.T) {
		t.Parallel()

		parsed := parseRawSVGData(t.Context(), "not-svg", []byte(`<div>hello</div>`))

		assert.Empty(t, parsed.Attributes)
		assert.Equal(t, `<div>hello</div>`, parsed.InnerHTML)
	})

	t.Run("fallback copies raw bytes instead of aliasing pooled buffer", func(t *testing.T) {
		t.Parallel()

		backing := []byte(`<div>fallback-content</div>`)
		parsed := parseRawSVGData(t.Context(), "fallback-copy", backing)

		for index := range backing {
			backing[index] = 'X'
		}

		assert.Equal(t, `<div>fallback-content</div>`, parsed.InnerHTML)
		assert.Contains(t, parsed.CachedSymbol, `<div>fallback-content</div>`)
	})

	t.Run("case insensitive matching", func(t *testing.T) {
		t.Parallel()

		parsed := parseRawSVGData(t.Context(), "upper", []byte(`<SVG viewBox="0 0 24 24"><path d="M12 2"></path></SVG>`))

		require.Len(t, parsed.Attributes, 1)
		assert.Equal(t, "viewBox", parsed.Attributes[0].Name)
		assert.Equal(t, `<path d="M12 2"></path>`, parsed.InnerHTML)
	})

	t.Run("self-closing tag returns empty innerHTML", func(t *testing.T) {
		t.Parallel()

		parsed := parseRawSVGData(t.Context(), "self-close", []byte(`<svg viewBox="0 0 24 24"/>`))

		require.Len(t, parsed.Attributes, 1)
		assert.Equal(t, "0 0 24 24", parsed.Attributes[0].Value)
		assert.Equal(t, "", parsed.InnerHTML)
	})

	t.Run("empty input returns empty values", func(t *testing.T) {
		t.Parallel()

		parsed := parseRawSVGData(t.Context(), "empty", nil)

		assert.Empty(t, parsed.Attributes)
		assert.Equal(t, "", parsed.InnerHTML)
	})

	t.Run("whitespace around SVG", func(t *testing.T) {
		t.Parallel()

		parsed := parseRawSVGData(t.Context(), "spaced", []byte("  \n  <svg viewBox=\"0 0 24 24\"><path/></svg>  \n  "))

		require.Len(t, parsed.Attributes, 1)
		assert.Equal(t, "0 0 24 24", parsed.Attributes[0].Value)
		assert.Equal(t, "<path/>", parsed.InnerHTML)
	})
}

func TestExtractComponentMetadata(t *testing.T) {
	t.Parallel()

	t.Run("returns nil when no JS variant", func(t *testing.T) {
		t.Parallel()

		artefact := &registry_dto.ArtefactMeta{
			ActualVariants: []registry_dto.Variant{
				{MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "component-css"})},
			},
		}

		result := extractComponentMetadata(artefact, map[string]struct{}{}, "/artefacts", nil)

		assert.Nil(t, result)
	})

	t.Run("returns nil when JS variant has no tag name", func(t *testing.T) {
		t.Parallel()

		artefact := &registry_dto.ArtefactMeta{
			ActualVariants: []registry_dto.Variant{
				{MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "component-js", "role": "entrypoint"})},
			},
		}

		result := extractComponentMetadata(artefact, map[string]struct{}{}, "/artefacts", nil)

		assert.Nil(t, result)
	})

	t.Run("returns nil when tag name not in requested set", func(t *testing.T) {
		t.Parallel()

		artefact := &registry_dto.ArtefactMeta{
			ActualVariants: []registry_dto.Variant{
				{MetadataTags: registry_dto.TagsFromMap(map[string]string{
					"type":    "component-js",
					"role":    "entrypoint",
					"tagName": "my-widget",
				})},
			},
		}

		result := extractComponentMetadata(artefact, map[string]struct{}{"other-widget": {}}, "/artefacts", nil)

		assert.Nil(t, result)
	})

	t.Run("returns metadata when tag name is requested", func(t *testing.T) {
		t.Parallel()

		artefact := &registry_dto.ArtefactMeta{
			ActualVariants: []registry_dto.Variant{
				{
					StorageKey: "dist/widget.js",
					MetadataTags: registry_dto.TagsFromMap(map[string]string{
						"type":    "component-js",
						"role":    "entrypoint",
						"tagName": "my-widget",
					}),
				},
			},
		}

		result := extractComponentMetadata(artefact, map[string]struct{}{"my-widget": {}}, "/artefacts", nil)

		require.NotNil(t, result)
		assert.Equal(t, "my-widget", result.TagName)
		assert.Equal(t, "/artefacts/dist/widget.js", result.BaseJSPath)
	})
}

func TestBuildComponentResults(t *testing.T) {
	t.Parallel()

	t.Run("empty artefacts returns empty map", func(t *testing.T) {
		t.Parallel()

		result := buildComponentResults(nil, map[string]struct{}{"test": {}}, "/artefacts", nil)

		assert.Empty(t, result)
	})

	t.Run("filters artefacts to requested types", func(t *testing.T) {
		t.Parallel()

		artefacts := []*registry_dto.ArtefactMeta{
			{
				ActualVariants: []registry_dto.Variant{
					{
						StorageKey: "dist/a.js",
						MetadataTags: registry_dto.TagsFromMap(map[string]string{
							"type":    "component-js",
							"role":    "entrypoint",
							"tagName": "widget-a",
						}),
					},
				},
			},
			{
				ActualVariants: []registry_dto.Variant{
					{
						StorageKey: "dist/b.js",
						MetadataTags: registry_dto.TagsFromMap(map[string]string{
							"type":    "component-js",
							"role":    "entrypoint",
							"tagName": "widget-b",
						}),
					},
				},
			},
		}

		requested := map[string]struct{}{"widget-a": {}}
		result := buildComponentResults(artefacts, requested, "/artefacts", nil)

		assert.Len(t, result, 1)
		assert.Contains(t, result, "widget-a")
	})
}

func TestSVGBufferPool_GetAndPut(t *testing.T) {
	t.Parallel()

	bufferPtr, ok := svgBufferPool.New().(*[]byte)
	require.True(t, ok)
	assert.Empty(t, *bufferPtr)
	assert.Equal(t, defaultSVGBufferCapacity, cap(*bufferPtr))

	svgBufferPool.Put(bufferPtr)
	reused, ok := svgBufferPool.Get().(*[]byte)
	require.True(t, ok)
	require.NotNil(t, reused)
	svgBufferPool.Put(reused)
}

func TestReadRawSVGFromArtefact_NilArtefact_ReturnsError(t *testing.T) {
	t.Parallel()

	buffer, err := readRawSVGFromArtefact(t.Context(), nil, nil)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "nil artefact")
	assert.Nil(t, buffer)
}

func TestReadRawSVGFromArtefact_NoSuitableVariant_ReturnsError(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{
		ID: "test-svg",
		ActualVariants: []registry_dto.Variant{
			{MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "component-js"})},
		},
	}

	buffer, err := readRawSVGFromArtefact(t.Context(), nil, artefact)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "no suitable variant")
	assert.Nil(t, buffer)
}

func svgArtefactWithMinifiedAndSource() *registry_dto.ArtefactMeta {
	return &registry_dto.ArtefactMeta{
		ID: "lib/icons/play.svg",
		ActualVariants: []registry_dto.Variant{
			{
				VariantID:    "minified",
				MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "minified-svg"}),
				Status:       registry_dto.VariantStatusReady,
			},
			{
				VariantID:    "source",
				MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "source"}),
				Status:       registry_dto.VariantStatusReady,
			},
		},
	}
}

func TestReadRawSVGFromArtefact_FallsBackToSourceWhenMinifiedBlobMissing(t *testing.T) {
	t.Parallel()

	const sourceSVG = `<svg viewBox="0 0 24 24"><path d="M8 5v14l11-7z"></path></svg>`

	registry := &registry_domain.MockRegistryService{
		GetVariantDataFunc: func(_ context.Context, variant *registry_dto.Variant) (io.ReadCloser, error) {
			if variant.VariantID == "source" {
				return io.NopCloser(bytes.NewReader([]byte(sourceSVG))), nil
			}
			return nil, registry_domain.ErrBlobNotFound
		},
	}

	buffer, err := readRawSVGFromArtefact(t.Context(), registry, svgArtefactWithMinifiedAndSource())
	require.NoError(t, err)
	defer putSVGBuffer(buffer)

	assert.Equal(t, sourceSVG, string(*buffer))
}

func TestReadRawSVGFromArtefact_ErrorsWhenBothBlobsMissing(t *testing.T) {
	t.Parallel()

	registry := &registry_domain.MockRegistryService{
		GetVariantDataFunc: func(context.Context, *registry_dto.Variant) (io.ReadCloser, error) {
			return nil, registry_domain.ErrBlobNotFound
		},
	}

	buffer, err := readRawSVGFromArtefact(t.Context(), registry, svgArtefactWithMinifiedAndSource())

	require.Error(t, err)
	assert.ErrorIs(t, err, registry_domain.ErrBlobNotFound)
	assert.Nil(t, buffer)
}

func TestReadRawSVGFromArtefact_DoesNotFallBackOnNonMissingBlobError(t *testing.T) {
	t.Parallel()

	readErr := errors.New("permission denied")
	var sourceRequested bool

	registry := &registry_domain.MockRegistryService{
		GetVariantDataFunc: func(_ context.Context, variant *registry_dto.Variant) (io.ReadCloser, error) {
			if variant.VariantID == "source" {
				sourceRequested = true
			}
			return nil, readErr
		},
	}

	buffer, err := readRawSVGFromArtefact(t.Context(), registry, svgArtefactWithMinifiedAndSource())

	require.Error(t, err)
	assert.ErrorIs(t, err, readErr)
	assert.Nil(t, buffer)
	assert.False(t, sourceRequested, "source fallback must not be attempted on a non-missing-blob error")
}

func TestReadRawSVGFromArtefact_RejectsOversizedStream(t *testing.T) {
	t.Parallel()

	oversized := strings.Repeat("a", svgasset.DefaultMaxInputBytes+1024)
	var totalBytesRead atomic.Int64
	registry := &registry_domain.MockRegistryService{
		GetVariantDataFunc: func(context.Context, *registry_dto.Variant) (io.ReadCloser, error) {
			reader := strings.NewReader(oversized)
			return io.NopCloser(countingReader{reader: reader, count: &totalBytesRead}), nil
		},
	}

	buffer, err := readRawSVGFromArtefact(t.Context(), registry, svgArtefactWithMinifiedAndSource())

	require.Error(t, err)
	assert.ErrorIs(t, err, svgasset.ErrInputTooLarge)
	assert.Nil(t, buffer)
	assert.LessOrEqual(t, totalBytesRead.Load(), int64(svgasset.DefaultMaxInputBytes)+1,
		"stream read must stop at DefaultMaxInputBytes+1 bytes")
}

func TestReadRawSVGFromArtefact_HonoursContextCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	registry := &registry_domain.MockRegistryService{
		GetVariantDataFunc: func(context.Context, *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(`<svg viewBox="0 0 24 24"><path/></svg>`)), nil
		},
	}

	buffer, err := readRawSVGFromArtefact(ctx, registry, svgArtefactWithMinifiedAndSource())

	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, buffer)
}

func TestSVGBulkLoader_StopsProcessingWhenCancelled(t *testing.T) {
	t.Parallel()

	for _, batchSize := range []int{3, sequentialSVGThreshold + 4} {
		t.Run("batch_"+strconv.Itoa(batchSize), func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			var variantReads atomic.Int32
			artefacts := make([]*registry_dto.ArtefactMeta, batchSize)
			ids := make([]string, batchSize)
			for index := range batchSize {
				id := fmt.Sprintf("icons/cancel-%d.svg", index)
				ids[index] = id
				artefacts[index] = &registry_dto.ArtefactMeta{
					ID: id,
					ActualVariants: []registry_dto.Variant{
						{
							VariantID:    "source",
							MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "source"}),
							Status:       registry_dto.VariantStatusReady,
						},
					},
				}
			}

			registry := &registry_domain.MockRegistryService{
				GetMultipleArtefactsFunc: func(context.Context, []string) ([]*registry_dto.ArtefactMeta, error) {
					return artefacts, nil
				},
				GetVariantDataFunc: func(context.Context, *registry_dto.Variant) (io.ReadCloser, error) {
					variantReads.Add(1)
					return io.NopCloser(strings.NewReader(`<svg><path/></svg>`)), nil
				},
			}

			loader := createSVGBulkLoader(registry)
			results, err := loader.BulkLoad(ctx, ids)

			require.Error(t, err)
			assert.ErrorIs(t, err, context.Canceled)
			assert.Nil(t, results)
			assert.Zero(t, variantReads.Load(), "cancelled SVG batch must not read variant streams")
		})
	}
}

func TestParseRawSVGData_HonoursParserLimits(t *testing.T) {
	t.Parallel()

	var deep strings.Builder
	deep.WriteString(`<svg viewBox="0 0 1 1">`)
	for range 2000 {
		deep.WriteString("<g>")
	}
	for range 2000 {
		deep.WriteString("</g>")
	}
	deep.WriteString(`</svg>`)

	parsed := parseRawSVGData(t.Context(), "too-deep", []byte(deep.String()))

	assert.Empty(t, parsed.InnerHTML, "an asset past a parser limit is not embedded verbatim")
	assert.NotContains(t, parsed.CachedSymbol, "<g>")
}

func TestDataLoaderRegistryAdapter_UpsertArtefactMergesProfiles(t *testing.T) {
	t.Parallel()

	registry := &registry_domain.MockRegistryService{
		UpsertArtefactFunc: func(
			_ context.Context, artefactID, _ string, _ io.Reader, _ string,
			desiredProfiles []registry_dto.NamedProfile,
		) (*registry_dto.ArtefactMeta, error) {
			return &registry_dto.ArtefactMeta{ID: artefactID, DesiredProfiles: desiredProfiles}, nil
		},
	}
	adapter := NewDataLoaderRegistryAdapter(registry, nil, "/_piko/assets")

	_, err := adapter.UpsertArtefact(t.Context(), "lib/img/banner.png", "lib/img/banner.png", nil, "default",
		[]registry_dto.NamedProfile{{Name: "image_w640_webp"}})

	require.NoError(t, err)
	assert.Equal(t, int64(1), registry.UpsertArtefactProfileMergeCallCount.Load(),
		"a render-time registration must add its profiles to the ones other usages and the build registered, never replace them")
}

func TestDataLoaderRegistryAdapter_ServesTheRegistrysVariantOverGeneratedLayers(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(20261210, 7))
	for index := range generatedReaderCases {
		data := make([]byte, generatedReaderBytes)
		for position := range data {
			data[position] = byte(random.UintN(256))
		}
		assertRenderReadersServeTheRegistrysVariant(t, fmt.Sprintf("generated-%d.js", index), data)
	}
}

func FuzzDataLoaderRegistryAdapter_ServesTheRegistrysVariant(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{1, 0, 0, 2, 0, 0, 0, 1, 2, 3, 0, 0, 0, 1, 0})
	f.Add([]byte{2, 1, 2, 1, 0, 0, 1, 0, 0, 0, 0, 0, 2, 0, 0, 0, 1, 1, 0, 4, 1, 0, 0})
	f.Add([]byte{3, 0, 3, 0, 1, 2, 0, 0, 3, 1, 1, 2, 0, 0, 0, 0, 2, 5, 9, 1, 0, 2, 7, 4, 1, 0, 0, 6})
	f.Add([]byte("a dev edit layered over the build's minified module"))

	f.Fuzz(func(t *testing.T, data []byte) {
		assertRenderReadersServeTheRegistrysVariant(t, "fuzzed.js", data)
	})
}

func assertRenderReadersServeTheRegistrysVariant(t *testing.T, artefactID string, data []byte) {
	t.Helper()
	artefact := variantlayers.Generate(data)
	artefact.ID = artefactID

	isEntrypoint := func(variant *registry_dto.Variant) bool { return isComponentEntrypoint(variant) }
	assert.Same(t, artefact.ServableVariantMatching(isEntrypoint, ""), findJSVariant(artefact),
		"the component entrypoint is the registry's servable entrypoint (input %v)", data)

	servable := findServableVariant(artefact)
	assertMinifiedOrServedSource(t, data, artefact, servable, func(variant *registry_dto.Variant) bool {
		return variant.VariantID == minifiedVariantID
	}, "findServableVariant")
	svg := findSVGVariant(artefact)
	assertMinifiedOrServedSource(t, data, artefact, svg, func(variant *registry_dto.Variant) bool {
		return variant.MetadataTags.Get(registry_dto.TagType) == "minified-svg"
	}, "findSVGVariant")

	adapter := newGeneratedArtefactAdapter(t, artefact)
	servePath := adapter.GetArtefactServePath(context.Background(), artefactID)
	if servable == nil {
		assert.Empty(t, servePath, "an artefact with nothing servable has no serve path (input %v)", data)
	} else {
		assert.Equal(t, invalidationTestServeBase+"/"+servable.StorageKey, servePath,
			"the serve path names the variant the registry rule selects (input %v)", data)
	}
	if svg == nil {
		return
	}
	parsed, err := adapter.GetAssetRawSVG(context.Background(), artefactID)
	require.NoError(t, err)
	require.NotNil(t, parsed)
	assert.Contains(t, parsed.InnerHTML, generatedBlobMarker(svg.StorageKey),
		"the rendered SVG holds the bytes of the variant the registry rule selects (input %v)", data)
}

func assertMinifiedOrServedSource(
	t *testing.T,
	data []byte,
	artefact *registry_dto.ArtefactMeta,
	result *registry_dto.Variant,
	isMinified func(*registry_dto.Variant) bool,
	label string,
) {
	t.Helper()
	isReadyMinified := func(variant *registry_dto.Variant) bool {
		return isMinified(variant) && variant.Status == registry_dto.VariantStatusReady
	}
	source := artefact.ServableVariantMatching(func(variant *registry_dto.Variant) bool {
		return variant.MetadataTags.Get(registry_dto.TagType) == "source"
	}, "")
	if source == nil {
		assert.Same(t, artefact.ServableVariantMatching(isReadyMinified, ""), result,
			"%s without a source serves the registry's ready minified variant (input %v)", label, data)
		return
	}
	require.NotNil(t, result, "%s has a source to serve (input %v)", label, data)
	if result == source {
		for index := range artefact.ActualVariants {
			candidate := &artefact.ActualVariants[index]
			if isReadyMinified(candidate) && variantlayers.DescendsFrom(artefact, candidate, source) {
				assert.Failf(t, "minified output passed over",
					"%s served the source %s though %s is a ready minified variant of it (input %v)",
					label, source.StorageKey, candidate.StorageKey, data)
			}
		}
		return
	}
	assert.True(t, isReadyMinified(result), "%s served %s, which is neither the source nor ready minified output (input %v)",
		label, result.StorageKey, data)
	assert.True(t, result.Transform.ParentVariantID == "" || variantlayers.DescendsFrom(artefact, result, source),
		"%s served the minified %s, which was made from another source than the served %s (input %v)",
		label, result.StorageKey, source.StorageKey, data)
}

func newGeneratedArtefactAdapter(t *testing.T, artefact *registry_dto.ArtefactMeta) *DataLoaderRegistryAdapter {
	t.Helper()
	registry := &registry_domain.MockRegistryService{
		GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
			return artefact, nil
		},
		GetMultipleArtefactsFunc: func(context.Context, []string) ([]*registry_dto.ArtefactMeta, error) {
			return []*registry_dto.ArtefactMeta{artefact}, nil
		},
		GetVariantDataFunc: func(_ context.Context, variant *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(`<svg viewBox="0 0 1 1"><path id="` + generatedBlobMarker(variant.StorageKey) + `"></path></svg>`)), nil
		},
	}
	return newInvalidationTestAdapter(t, registry)
}

func generatedBlobMarker(storageKey string) string {
	return "blob-" + strings.NewReplacer("/", "-", "_", "-").Replace(storageKey)
}

func TestGetAssetRawSVG_CachedEntriesSurviveLaterLoadsThroughThePooledBuffer(t *testing.T) {
	t.Parallel()

	blobs := map[string]string{
		"first":     `<svg viewBox="0 0 24 24" class="first &amp; only" title="Tom &amp; &quot;Jerry&quot;"><path id="first-path" d="M1 1"/></svg>`,
		"malformed": `<svg viewBox="0 0 8 8"><path d="M0 0"></g></svg>`,
	}
	for index := range pooledSVGLoads {
		blobs[fmt.Sprintf("other-%d", index)] = fmt.Sprintf(`<svg viewBox="9 9 99 99" class="zzzz-%04d" title="xxxxxxxxxxxxxxxxxxxxxxxx"><path id="other-%04d" d="M9 9"/></svg>`, index, index)
	}
	adapter := newPooledSVGAdapter(t, blobs)

	first := loadSVG(t, adapter, "first")
	malformed := loadSVG(t, adapter, "malformed")
	firstSnapshot := cloneParsedSVG(first)
	malformedSnapshot := cloneParsedSVG(malformed)
	for index := range pooledSVGLoads {
		loadSVG(t, adapter, fmt.Sprintf("other-%d", index))
	}

	assert.Equal(t, firstSnapshot, cloneParsedSVG(first), "a later load through the pooled buffer must not change a cached SVG")
	assert.Equal(t, malformedSnapshot, cloneParsedSVG(malformed), "a later load must not change a cached verbatim fallback")
	assert.Equal(t, firstSnapshot, cloneParsedSVG(loadSVG(t, adapter, "first")), "the cache serves the SVG as first parsed")
}

func newPooledSVGAdapter(t *testing.T, blobs map[string]string) *DataLoaderRegistryAdapter {
	t.Helper()
	artefactFor := func(id string) *registry_dto.ArtefactMeta {
		return &registry_dto.ArtefactMeta{ID: id, ActualVariants: []registry_dto.Variant{{
			VariantID:    "source",
			StorageKey:   id,
			MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "source"}),
			Status:       registry_dto.VariantStatusReady,
		}}}
	}
	registry := &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, id string) (*registry_dto.ArtefactMeta, error) {
			return artefactFor(id), nil
		},
		GetMultipleArtefactsFunc: func(_ context.Context, ids []string) ([]*registry_dto.ArtefactMeta, error) {
			artefacts := make([]*registry_dto.ArtefactMeta, 0, len(ids))
			for _, id := range ids {
				artefacts = append(artefacts, artefactFor(id))
			}
			return artefacts, nil
		},
		GetVariantDataFunc: func(_ context.Context, variant *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(blobs[variant.StorageKey])), nil
		},
	}
	return newInvalidationTestAdapter(t, registry)
}

func loadSVG(t *testing.T, adapter *DataLoaderRegistryAdapter, id string) *render_domain.ParsedSvgData {
	t.Helper()
	parsed, err := adapter.GetAssetRawSVG(context.Background(), id)
	require.NoError(t, err)
	require.NotNil(t, parsed)
	return parsed
}

func cloneParsedSVG(parsed *render_domain.ParsedSvgData) render_domain.ParsedSvgData {
	clone := render_domain.ParsedSvgData{
		InnerHTML:         strings.Clone(parsed.InnerHTML),
		CachedSymbol:      strings.Clone(parsed.CachedSymbol),
		CachedDefs:        strings.Clone(parsed.CachedDefs),
		EscapedArtefactID: strings.Clone(parsed.EscapedArtefactID),
		Attributes:        slices.Clone(parsed.Attributes),
	}
	for index, attribute := range clone.Attributes {
		clone.Attributes[index] = ast_domain.HTMLAttribute{
			Name:           strings.Clone(attribute.Name),
			Value:          strings.Clone(attribute.Value),
			Location:       attribute.Location,
			NameLocation:   attribute.NameLocation,
			AttributeRange: attribute.AttributeRange,
		}
	}
	return clone
}

func TestHotEditMovesTheComponentURLToTheEdit(t *testing.T) {
	t.Parallel()

	artefact, chains := hotEditedComponentArtefact()

	meta := extractComponentMetadata(artefact, map[string]struct{}{"pp-button": {}}, "/_piko/assets", nil)

	require.NotNil(t, meta)
	assert.Equal(t, path.Join("/_piko/assets", chains.runtime[1].StorageKey), meta.BaseJSPath,
		"the page must load the module compiled from the edit, not the earlier build's")
}

func hotEditedComponentArtefact() (*registry_dto.ArtefactMeta, hotEditChains) {
	generatedAt := time.Date(2026, 12, 10, 6, 8, 1, 0, time.UTC)
	editedAt := generatedAt.Add(10 * time.Second)
	build := hotEditChain("one", registry_dto.ProducerBuild, "unversioned", generatedAt)
	runtime := hotEditChain("hot", registry_dto.ProducerRuntime, "", editedAt)
	artefact := &registry_dto.ArtefactMeta{
		ID: "app/components/pp-button.pkc",
		ActualVariants: []registry_dto.Variant{
			runtime[0], build[0], build[1], build[2], build[3], build[4],
			runtime[1], runtime[2], runtime[3], runtime[4],
		},
	}
	return artefact, hotEditChains{build: build, runtime: runtime}
}

func hotEditChain(label string, producer registry_dto.VariantProducer, release string, createdAt time.Time) [5]registry_dto.Variant {
	variant := func(id, parentID, parentHash string, kind registry_dto.VariantKind, tags map[string]string) registry_dto.Variant {
		return registry_dto.Variant{
			CreatedAt:        createdAt,
			MetadataTags:     registry_dto.TagsFromMap(tags),
			VariantID:        id,
			StorageKey:       "generated/pp-button_" + label + "_" + id,
			StorageBackendID: "local_disk_cache",
			ContentHash:      label + "-" + id,
			Status:           registry_dto.VariantStatusReady,
			BuildRelease:     release,
			Kind:             kind,
			Producer:         producer,
			Transform:        registry_dto.VariantTransform{ParentVariantID: parentID, ParentContentHash: parentHash},
		}
	}
	source := variant("source", "", "", registry_dto.KindSource, map[string]string{"type": "source"})
	compiled := variant("compiled_js", "source", source.ContentHash, registry_dto.KindDerived,
		map[string]string{"type": "component-js", "role": "entrypoint", "tagName": "pp-button"})
	minified := variant("minified", "compiled_js", compiled.ContentHash, registry_dto.KindDerived,
		map[string]string{"type": "minified-js"})
	gzip := variant("gzip", "minified", minified.ContentHash, registry_dto.KindDerived,
		map[string]string{"type": "compressed-js", "contentEncoding": "gzip"})
	brotli := variant("br", "minified", minified.ContentHash, registry_dto.KindDerived,
		map[string]string{"type": "compressed-js", "contentEncoding": "br"})
	return [5]registry_dto.Variant{source, compiled, minified, gzip, brotli}
}

func TestScriptServePathFollowsADevEdit(t *testing.T) {
	t.Parallel()

	generatedAt := time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)
	variant := func(id, key, hash, parentHash string, producer registry_dto.VariantProducer, createdAt time.Time) registry_dto.Variant {
		kind, tags, parentID := registry_dto.KindDerived, map[string]string{"type": "minified-js"}, "source"
		if id == "source" {
			kind, tags, parentID = registry_dto.KindSource, map[string]string{"type": "source"}, ""
		}
		return registry_dto.Variant{
			VariantID: id, StorageKey: key, ContentHash: hash, Kind: kind, Producer: producer, CreatedAt: createdAt,
			Status: registry_dto.VariantStatusReady, MetadataTags: registry_dto.TagsFromMap(tags),
			Transform: registry_dto.VariantTransform{ParentVariantID: parentID, ParentContentHash: parentHash},
		}
	}
	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
		variant("source", "runtime/page.js", "runtime-source", "", registry_dto.ProducerRuntime, generatedAt.Add(time.Hour)),
		variant("source", "build/page.js", "build-source", "", registry_dto.ProducerBuild, generatedAt),
		variant(minifiedVariantID, "build/page.min.js", "build-min", "build-source", registry_dto.ProducerBuild, generatedAt),
	}}

	served := findServableVariant(artefact)
	require.NotNil(t, served)
	assert.Equal(t, "runtime/page.js", served.StorageKey, "the earlier build's minified script is not the edited script")

	artefact.ActualVariants = append(artefact.ActualVariants,
		variant(minifiedVariantID, "runtime/page.min.js", "runtime-min", "runtime-source", registry_dto.ProducerRuntime, generatedAt.Add(2*time.Hour)))
	served = findServableVariant(artefact)
	require.NotNil(t, served)
	assert.Equal(t, "runtime/page.min.js", served.StorageKey)
}

func TestInlineSVGFollowsADevEdit(t *testing.T) {
	t.Parallel()

	generatedAt := time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)
	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
		{VariantID: "source", StorageKey: "build/icon.svg", ContentHash: "build-source", Kind: registry_dto.KindSource,
			Status: registry_dto.VariantStatusReady, Producer: registry_dto.ProducerBuild, CreatedAt: generatedAt,
			MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "source"})},
		{VariantID: "minified", StorageKey: "build/icon.min.svg", ContentHash: "build-min", Kind: registry_dto.KindDerived,
			Status: registry_dto.VariantStatusReady, Producer: registry_dto.ProducerBuild, CreatedAt: generatedAt,
			MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "minified-svg"}),
			Transform:    registry_dto.VariantTransform{ParentVariantID: "source", ParentContentHash: "build-source"}},
		{VariantID: "source", StorageKey: "runtime/icon.svg", ContentHash: "runtime-source", Kind: registry_dto.KindSource,
			Status: registry_dto.VariantStatusReady, Producer: registry_dto.ProducerRuntime, CreatedAt: generatedAt.Add(time.Hour),
			MetadataTags: registry_dto.TagsFromMap(map[string]string{"type": "source"})},
	}}

	preferred := findSVGVariant(artefact)
	require.NotNil(t, preferred)
	assert.Equal(t, "runtime/icon.svg", preferred.StorageKey, "the earlier build's minified SVG is not the edited SVG")

	source := findServedSourceVariant(artefact)
	require.NotNil(t, source)
	assert.Equal(t, "runtime/icon.svg", source.StorageKey)
}
