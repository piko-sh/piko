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
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/maypok86/otter/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/wdk/clock"
)

func newSnapshotTestAdapter(t *testing.T) (*DataLoaderRegistryAdapter, *otter.Cache[string, *render_domain.ParsedSvgData]) {
	t.Helper()

	config := &DataLoaderAdapterConfig{
		ComponentCacheCapacity: 10,
		ComponentCacheTTL:      time.Minute,
		SVGCacheCapacity:       10,
		SVGCacheTTL:            time.Minute,
	}
	componentCache, svgCache := createCaches(config)
	t.Cleanup(func() {
		componentCache.StopAllGoroutines()
		svgCache.StopAllGoroutines()
	})
	return &DataLoaderRegistryAdapter{componentCache: componentCache, svgCache: svgCache, clock: clock.RealClock()}, svgCache
}

func TestGetAssetRawSVG_SnapshotServesReadsAndClearSvgCacheDropsEntry(t *testing.T) {
	t.Parallel()

	adapter, svgCache := newSnapshotTestAdapter(t)

	versionOne := &render_domain.ParsedSvgData{InnerHTML: `<path d="v1"/>`}
	versionTwo := &render_domain.ParsedSvgData{InnerHTML: `<path d="v2"/>`}
	svgCache.Set("icons/star.svg", versionOne)

	got, err := adapter.GetAssetRawSVG(t.Context(), "icons/star.svg")
	require.NoError(t, err)
	assert.Same(t, versionOne, got)
	require.NotNil(t, adapter.svgSnapshot.Load(), "the first read must fill the snapshot")

	svgCache.Invalidate("icons/star.svg")
	got, err = adapter.GetAssetRawSVG(t.Context(), "icons/star.svg")
	require.NoError(t, err)
	assert.Same(t, versionOne, got, "the snapshot serves the entry until otter would refresh it")

	adapter.ClearSvgCache(t.Context(), "icons/star.svg")
	svgCache.Set("icons/star.svg", versionTwo)
	got, err = adapter.GetAssetRawSVG(t.Context(), "icons/star.svg")
	require.NoError(t, err)
	assert.Same(t, versionTwo, got, "ClearSvgCache must drop the snapshot entry")
}

func TestGetAssetRawSVG_SnapshotEntryPastItsRefreshTimeGoesToOtter(t *testing.T) {
	t.Parallel()

	adapter, svgCache := newSnapshotTestAdapter(t)
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	adapter.clock = clock.NewMockClock(now)
	stale := &render_domain.ParsedSvgData{InnerHTML: `<path d="old"/>`}
	fresh := &render_domain.ParsedSvgData{InnerHTML: `<path d="new"/>`}
	snapshot := map[string]svgSnapshotEntry{"icons/star.svg": {data: stale, validUntilNano: now.Add(-time.Second).UnixNano()}}
	adapter.svgSnapshot.Store(&snapshot)
	svgCache.Set("icons/star.svg", fresh)

	got, err := adapter.GetAssetRawSVG(t.Context(), "icons/star.svg")
	require.NoError(t, err)
	assert.Same(t, fresh, got)

	stored := (*adapter.svgSnapshot.Load())["icons/star.svg"]
	assert.Same(t, fresh, stored.data, "the reloaded value replaces the expired snapshot entry")
	entry, ok := svgCache.GetEntryQuietly("icons/star.svg")
	require.True(t, ok)
	assert.Equal(t, min(entry.RefreshableAtNano, entry.ExpiresAtNano), stored.validUntilNano)
}

func TestStoreSvgSnapshotEntry_SkipsStaleLoadAfterDrop(t *testing.T) {
	t.Parallel()

	adapter, svgCache := newSnapshotTestAdapter(t)
	stale := &render_domain.ParsedSvgData{InnerHTML: `<path d="old"/>`}
	svgCache.Set("icons/star.svg", stale)

	generation := adapter.svgSnapshotGeneration.Load()
	adapter.dropSVGSnapshotEntry("icons/star.svg")
	adapter.storeSVGSnapshotEntry("icons/star.svg", stale, generation)

	assert.Nil(t, adapter.svgSnapshot.Load(), "a load that began before the drop must not fill the snapshot")
}

func TestStoreSvgSnapshotEntry_SkipsDataOtterNoLongerHolds(t *testing.T) {
	t.Parallel()

	adapter, svgCache := newSnapshotTestAdapter(t)
	svgCache.Set("icons/star.svg", &render_domain.ParsedSvgData{})

	adapter.storeSVGSnapshotEntry("icons/star.svg", &render_domain.ParsedSvgData{}, adapter.svgSnapshotGeneration.Load())

	assert.Nil(t, adapter.svgSnapshot.Load())
}

func TestStoreSvgSnapshotEntry_StopsAtCap(t *testing.T) {
	t.Parallel()

	adapter, svgCache := newSnapshotTestAdapter(t)
	full := make(map[string]svgSnapshotEntry, svgSnapshotMaxEntries)
	for index := range svgSnapshotMaxEntries {
		full["icons/"+strconv.Itoa(index)] = svgSnapshotEntry{data: &render_domain.ParsedSvgData{}, validUntilNano: 1}
	}
	adapter.svgSnapshot.Store(&full)
	extra := &render_domain.ParsedSvgData{}
	svgCache.Set("icons/extra.svg", extra)

	adapter.storeSVGSnapshotEntry("icons/extra.svg", extra, adapter.svgSnapshotGeneration.Load())

	snapshot := adapter.svgSnapshot.Load()
	require.NotNil(t, snapshot)
	assert.Len(t, *snapshot, svgSnapshotMaxEntries)
	assert.NotContains(t, *snapshot, "icons/extra.svg")
}

func TestStoreSvgSnapshotEntry_KeepsSnapshotForSameEntry(t *testing.T) {
	t.Parallel()

	adapter, svgCache := newSnapshotTestAdapter(t)
	data := &render_domain.ParsedSvgData{}
	svgCache.Set("icons/star.svg", data)
	adapter.storeSVGSnapshotEntry("icons/star.svg", data, adapter.svgSnapshotGeneration.Load())
	first := adapter.svgSnapshot.Load()
	require.NotNil(t, first)

	adapter.storeSVGSnapshotEntry("icons/star.svg", data, adapter.svgSnapshotGeneration.Load())

	assert.Same(t, first, adapter.svgSnapshot.Load(), "storing the same entry again must not rebuild the map")
}

func TestGetAssetRawSVG_SnapshotIsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()

	adapter, _ := newSnapshotTestAdapter(t)
	adapter.svgBulkLoader = otter.BulkLoaderFunc[string, *render_domain.ParsedSvgData](
		func(_ context.Context, keys []string) (map[string]*render_domain.ParsedSvgData, error) {
			loaded := make(map[string]*render_domain.ParsedSvgData, len(keys))
			for _, key := range keys {
				loaded[key] = &render_domain.ParsedSvgData{InnerHTML: key}
			}
			return loaded, nil
		})

	var waitGroup sync.WaitGroup
	for worker := range 8 {
		waitGroup.Go(func() {
			for index := range 200 {
				id := "icons/" + strconv.Itoa((worker+index)%8)
				if index%50 == 0 {
					adapter.ClearSvgCache(t.Context(), id)
				}
				data, err := adapter.GetAssetRawSVG(t.Context(), id)
				assert.NoError(t, err)
				assert.NotNil(t, data)
			}
		})
	}
	waitGroup.Wait()
}

func TestDataLoaderRegistryAdapter_CloseClearsSvgSnapshot(t *testing.T) {
	t.Parallel()

	adapter, svgCache := newSnapshotTestAdapter(t)
	svgCache.Set("icons/star.svg", &render_domain.ParsedSvgData{})
	_, err := adapter.GetAssetRawSVG(t.Context(), "icons/star.svg")
	require.NoError(t, err)
	require.NotNil(t, adapter.svgSnapshot.Load())

	adapter.Close()

	assert.Nil(t, adapter.svgSnapshot.Load())
}

func TestDataLoaderRegistryAdapter_CloseBlocksInFlightSnapshotStore(t *testing.T) {
	t.Parallel()

	adapter, svgCache := newSnapshotTestAdapter(t)
	data := &render_domain.ParsedSvgData{InnerHTML: `<path d="in-flight"/>`}
	svgCache.Set("icons/race.svg", data)

	generationBeforeClose := adapter.svgSnapshotGeneration.Load()
	adapter.Close()
	adapter.storeSVGSnapshotEntry("icons/race.svg", data, generationBeforeClose)

	assert.Nil(t, adapter.svgSnapshot.Load(), "in-flight load from before Close must not repopulate svgSnapshot")
}

func TestBuildParsedSVGData_EscapesArtefactID(t *testing.T) {
	t.Parallel()

	data := buildParsedSVGData(t.Context(), `icons/a"b.svg`, nil, "<path/>")

	assert.Equal(t, "icons/a&quot;b.svg", data.EscapedArtefactID)
}

func TestBulkGetComponentMetadataAndAssetRawSVG(t *testing.T) {
	t.Parallel()

	adapter, _ := newSnapshotTestAdapter(t)
	adapter.componentBulkLoader = otter.BulkLoaderFunc[string, *render_dto.ComponentMetadata](
		func(_ context.Context, keys []string) (map[string]*render_dto.ComponentMetadata, error) {
			loaded := make(map[string]*render_dto.ComponentMetadata, len(keys))
			for _, key := range keys {
				loaded[key] = &render_dto.ComponentMetadata{TagName: key}
			}
			return loaded, nil
		})
	adapter.svgBulkLoader = otter.BulkLoaderFunc[string, *render_domain.ParsedSvgData](
		func(_ context.Context, keys []string) (map[string]*render_domain.ParsedSvgData, error) {
			loaded := make(map[string]*render_domain.ParsedSvgData, len(keys))
			for _, key := range keys {
				loaded[key] = &render_domain.ParsedSvgData{InnerHTML: "<path/>", EscapedArtefactID: key}
			}
			return loaded, nil
		})

	components, err := adapter.BulkGetComponentMetadata(t.Context(), []string{"hero", "card"})
	require.NoError(t, err)
	assert.Len(t, components, 2)
	assert.Equal(t, "hero", components["hero"].TagName)

	adapter.ClearComponentCache(t.Context(), "hero")

	svgs, err := adapter.BulkGetAssetRawSVG(t.Context(), []string{"icons/a.svg", "icons/b.svg"})
	require.NoError(t, err)
	assert.Len(t, svgs, 2)
	assert.Equal(t, "icons/a.svg", svgs["icons/a.svg"].EscapedArtefactID)

	warnSVGSpriteFallback(t.Context(), "icons/bad.svg")
}
