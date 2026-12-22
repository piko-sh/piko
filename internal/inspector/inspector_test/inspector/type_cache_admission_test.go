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

package inspector_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/inspector/inspector_schema/type_data_pwk"
	"piko.sh/safedisk"
)

func TestPersistedTypeDataRoundTripIsAdmitted(t *testing.T) {
	ctx := t.Context()
	if testing.Short() {
		t.Skip("skipping persisted type data round trip in short mode")
	}

	projectDir := "./testdata/06_complex"
	config := inspector_dto.Config{BaseDir: projectDir, ModuleName: "testproject_complex"}
	sources := getSourceContentsForTest(t, projectDir)
	cacheDirectory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(cacheDirectory, safedisk.ModeReadWrite)
	require.NoError(t, err)

	cold := inspector_domain.NewTypeBuilder(config, inspector_domain.WithProvider(inspector_adapters.NewBinaryTypeCache(sandbox)))
	coldPrepared, err := cold.PrepareForBuild(t.Context(), &inspector_dto.TypeBuildRequest{Config: config, Overlay: sources})
	require.NoError(t, err)
	require.False(t, coldPrepared.Stats().FromDiskCache)

	warm := inspector_domain.NewTypeBuilder(config, inspector_domain.WithProvider(inspector_adapters.NewBinaryTypeCache(sandbox)))
	warmPrepared, err := warm.PrepareForBuild(t.Context(), &inspector_dto.TypeBuildRequest{Config: config, Overlay: sources})
	require.NoError(t, err)

	assert.True(t, warmPrepared.Stats().FromDiskCache, "a persisted entry from the current encoder must be admitted")
	assert.Equal(t, coldPrepared.Key(), warmPrepared.Key())
	coldData, err := coldPrepared.TypeData(ctx)
	require.NoError(t, err)
	warmData, err := warmPrepared.TypeData(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, slices.Collect(maps.Keys(coldData.Packages)), slices.Collect(maps.Keys(warmData.Packages)))
	assert.Equal(t, coldData.FileToPackage, warmData.FileToPackage)
	require.Len(t, warmPrepared.Layers(), 2)
	assert.Equal(t, int64(2), warm.LayerStats().StoreSegmentsLoaded)

	entries, err := os.ReadDir(cacheDirectory)
	require.NoError(t, err)
	var cacheFiles, segmentFiles []string
	var segmentBytes int64
	for _, entry := range entries {
		switch {
		case strings.HasPrefix(entry.Name(), "typedata-"):
			cacheFiles = append(cacheFiles, filepath.Join(cacheDirectory, entry.Name()))
		case strings.HasPrefix(entry.Name(), "typestore-"):
			segmentFiles = append(segmentFiles, entry.Name())
			info, err := entry.Info()
			require.NoError(t, err)
			segmentBytes += info.Size()
		}
	}
	require.Len(t, cacheFiles, 1)
	require.Len(t, segmentFiles, 2)
	content, err := os.ReadFile(cacheFiles[0])
	require.NoError(t, err)
	frameHeader, err := wire.ParseHeader(content)
	require.NoError(t, err, "the cache file starts with a periwinkle frame")
	assert.Equal(t, type_data_pwk.RootTypeCacheHeaderSectionID, frameHeader.RootSectionID,
		"the first frame is the type cache header")
	assert.Less(t, int64(len(content)), segmentBytes)
}

func TestStaleModuleSegmentsAreCompactedOnLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping persisted module segment compaction in short mode")
	}

	projectDir := "./testdata/06_complex"
	config := inspector_dto.Config{BaseDir: projectDir, ModuleName: "testproject_complex"}
	sources := getSourceContentsForTest(t, projectDir)
	edited := maps.Clone(sources)
	modelsPath, err := filepath.Abs(filepath.Join(projectDir, "db", "models.go"))
	require.NoError(t, err)
	edited[modelsPath] = append(slices.Clone(sources[modelsPath]), "\nfunc AddedAfterTheFirstBuild() int { return 1 }\n"...)
	cacheDirectory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(cacheDirectory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	cache := inspector_adapters.NewBinaryTypeCache(sandbox)
	build := func(overlay map[string][]byte) inspector_domain.TypeLayerStats {
		builder := inspector_domain.NewTypeBuilder(config, inspector_domain.WithProvider(cache))
		_, err := builder.PrepareForBuild(t.Context(), &inspector_dto.TypeBuildRequest{Config: config, Overlay: overlay})
		require.NoError(t, err)
		return builder.LayerStats()
	}

	build(sources)
	build(edited)
	stale := moduleSegmentKeys(t, cache, cacheDirectory)
	require.Len(t, stale, 2, "the edit saved the re-encoded packages as a second module segment")
	compacting := build(edited)
	current := moduleSegmentKeys(t, cache, cacheDirectory)
	next := build(edited)

	assert.Equal(t, int64(1), compacting.ModuleSegmentCompactions)
	assert.Equal(t, int64(4), compacting.StoreSegmentsLoaded, "the compacted segment is read back in place of the two it replaced")
	require.Len(t, current, 1, "the superseded module segment is dropped")
	newest := maps.Clone(stale[0])
	maps.Copy(newest, stale[1])
	assert.Equal(t, newest, current[0], "the compacted segment holds the newest encoding of every package")
	assert.Zero(t, next.ModuleSegmentCompactions)
	assert.Equal(t, int64(2), next.StoreSegmentsLoaded, "the next load reads one external and one module segment")
	assert.Equal(t, current, moduleSegmentKeys(t, cache, cacheDirectory))
}

func moduleSegmentKeys(t *testing.T, cache *inspector_adapters.BinaryTypeCache, directory string) []map[string]string {
	t.Helper()
	entries, err := os.ReadDir(directory)
	require.NoError(t, err)
	storeKeys := map[string]bool{}
	for _, entry := range entries {
		if name, found := strings.CutPrefix(entry.Name(), "typestore-"); found {
			storeKeys[strings.SplitN(name, "-", 2)[0]] = true
		}
	}
	require.Len(t, storeKeys, 1)
	segments, err := cache.LoadStoreSegments(t.Context(), slices.Collect(maps.Keys(storeKeys))[0])
	require.NoError(t, err)
	slices.SortFunc(segments, func(left, right inspector_domain.TypeStoreSegment) int { return left.SavedAt.Compare(right.SavedAt) })
	var keys []map[string]string
	for _, segment := range segments {
		if segment.Entry.ModulePackageKeys != nil {
			keys = append(keys, segment.Entry.ModulePackageKeys)
		}
	}
	return keys
}
