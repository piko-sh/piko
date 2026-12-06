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

package inspector_adapters

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/safedisk"

	"github.com/stretchr/testify/require"
	"piko.sh/json"
)

func TestJSONCache(t *testing.T) {
	cacheKey := "test-key"
	validDataV1 := &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{"version1": {Name: "v1"}}}
	validDataV2 := &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{"version2": {Name: "v2"}}}
	entryV1 := inspector_dto.TypeCacheEntry{TypeData: validDataV1, ModuleRoot: "/project", EncoderVersion: 1}
	entryV2 := inspector_dto.TypeCacheEntry{TypeData: validDataV2, ModuleRoot: "/project", EncoderVersion: 1}

	t.Run("Happy Path: Save and Get successfully with real FS", func(t *testing.T) {
		sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
		require.NoError(t, err)
		cache := NewJSONCache(sandbox)
		err = cache.SaveTypeData(t.Context(), cacheKey, entryV1)
		require.NoError(t, err)
		readData, err := cache.GetTypeData(context.Background(), cacheKey)
		require.NoError(t, err)
		require.Equal(t, &entryV1, readData)
	})

	t.Run("Corruption Test: Should preserve old valid cache if new write fails", func(t *testing.T) {
		mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
		fileName := fmt.Sprintf("typedata-%s.json", cacheKey)
		v1Bytes, _ := json.Marshal(validDataV1)
		mockSandbox.AddFile(fileName, append([]byte(`{"moduleRoot":"/project","encoderVersion":1,"formatVersion":2}`+"\n"+`{"directories":null,"recorded":false}`+"\n"), v1Bytes...))
		mockSandbox.WriteFileAtomicErr = errors.New("mock write failure: simulating crash during write")
		cache := NewJSONCache(mockSandbox)

		err := cache.SaveTypeData(t.Context(), cacheKey, entryV2)
		require.Error(t, err, "Save should fail because of the mock write failure")
		assert.Contains(t, err.Error(), "failed to write cache file atomically")

		readData, err := cache.GetTypeData(context.Background(), cacheKey)
		require.NoError(t, err, "Should still be able to read the original valid file")
		var expectedDataV1 inspector_dto.TypeData
		err = json.Unmarshal(v1Bytes, &expectedDataV1)
		require.NoError(t, err)
		require.Equal(t, &expectedDataV1, readData.TypeData, "The original data (v1) should be preserved")
	})

	t.Run("Self-Healing Test: Should handle and delete corrupt JSON file on read", func(t *testing.T) {
		mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
		fileName := fmt.Sprintf("typedata-%s.json", cacheKey)
		mockSandbox.AddFile(fileName, []byte(`{"moduleRoot":"/project","encoderVersion":1,"formatVersion":2}`+"\n"+`{"directories":null,"recorded":false}`+"\n"+`{"packages": "this is not a valid map"`))
		cache := NewJSONCache(mockSandbox)

		_, err := cache.GetTypeData(context.Background(), cacheKey)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to unmarshal corrupt cache file")

		_, statErr := mockSandbox.Stat(fileName)
		require.True(t, errors.Is(statErr, fs.ErrNotExist), "The corrupt cache file should have been deleted")
	})

	t.Run("The replace-target record survives a round trip", func(t *testing.T) {
		sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
		require.NoError(t, err)
		cache := NewJSONCache(sandbox)
		entry := entryV1
		entry.ReplaceDirectories = []string{"/lib", "/lib/inner"}
		entry.ReplaceDirectoriesRecorded = true

		require.NoError(t, cache.SaveTypeData(t.Context(), cacheKey, entry))
		readData, err := cache.GetTypeData(t.Context(), cacheKey)

		require.NoError(t, err)
		assert.Equal(t, []string{"/lib", "/lib/inner"}, readData.ReplaceDirectories)
		assert.True(t, readData.ReplaceDirectoriesRecorded, "a JSON cache hit trusts the recorded replace closure")
	})

	t.Run("A file of the previous format is deleted and reported", func(t *testing.T) {
		mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
		fileName := fmt.Sprintf("typedata-%s.json", cacheKey)
		v1Bytes, _ := json.Marshal(validDataV1)
		mockSandbox.AddFile(fileName, append([]byte(`{"moduleRoot":"/project","encoderVersion":1}`+"\n"), v1Bytes...))
		cache := NewJSONCache(mockSandbox)

		_, err := cache.GetTypeData(t.Context(), cacheKey)
		require.ErrorIs(t, err, errTypeCacheHeaderMissing)

		_, statErr := mockSandbox.Stat(fileName)
		require.True(t, errors.Is(statErr, fs.ErrNotExist))
	})

	t.Run("A file without a header line is deleted and reported", func(t *testing.T) {
		mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
		fileName := fmt.Sprintf("typedata-%s.json", cacheKey)
		v1Bytes, _ := json.Marshal(validDataV1)
		mockSandbox.AddFile(fileName, v1Bytes)
		cache := NewJSONCache(mockSandbox)

		_, err := cache.GetTypeData(t.Context(), cacheKey)
		require.ErrorIs(t, err, errTypeCacheHeaderMissing)

		_, statErr := mockSandbox.Stat(fileName)
		require.True(t, errors.Is(statErr, fs.ErrNotExist))
	})

	t.Run("GetTypeData with nil sandbox returns error", func(t *testing.T) {
		cache := &JSONCache{}
		_, err := cache.GetTypeData(context.Background(), "key")
		require.Error(t, err)
	})

	t.Run("GetTypeData with empty key returns error", func(t *testing.T) {
		mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
		cache := NewJSONCache(mockSandbox)
		_, err := cache.GetTypeData(context.Background(), "")
		require.Error(t, err)
	})

	t.Run("SaveTypeData with nil sandbox returns error", func(t *testing.T) {
		cache := &JSONCache{}
		err := cache.SaveTypeData(t.Context(), "key", entryV1)
		require.Error(t, err)
	})

	t.Run("SaveTypeData with empty key returns error", func(t *testing.T) {
		mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
		cache := NewJSONCache(mockSandbox)
		err := cache.SaveTypeData(t.Context(), "", entryV1)
		require.Error(t, err)
	})

	t.Run("SaveTypeData with WriteFileAtomic failure returns error", func(t *testing.T) {
		mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
		mockSandbox.WriteFileAtomicErr = errors.New("mock atomic write failure")
		cache := NewJSONCache(mockSandbox)

		err := cache.SaveTypeData(t.Context(), cacheKey, entryV1)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to write cache file atomically")
	})

	t.Run("InvalidateCache succeeds with real FS", func(t *testing.T) {
		sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
		require.NoError(t, err)
		cache := NewJSONCache(sandbox)
		err = cache.SaveTypeData(t.Context(), cacheKey, entryV1)
		require.NoError(t, err)

		err = cache.InvalidateCache(context.Background(), cacheKey)
		require.NoError(t, err)

		_, err = cache.GetTypeData(context.Background(), cacheKey)
		require.Error(t, err, "should get cache miss after invalidation")
	})

	t.Run("InvalidateCache with nil sandbox returns error", func(t *testing.T) {
		cache := &JSONCache{}
		err := cache.InvalidateCache(context.Background(), "key")
		require.Error(t, err)
	})

	t.Run("InvalidateCache with empty key returns error", func(t *testing.T) {
		mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
		cache := NewJSONCache(mockSandbox)
		err := cache.InvalidateCache(context.Background(), "")
		require.Error(t, err)
	})

	t.Run("InvalidateCache for non-existent key is no-op", func(t *testing.T) {
		sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
		require.NoError(t, err)
		cache := NewJSONCache(sandbox)
		err = cache.InvalidateCache(context.Background(), "missing")
		require.NoError(t, err)
	})

	t.Run("ClearCache with nil sandbox returns error", func(t *testing.T) {
		cache := &JSONCache{}
		err := cache.ClearCache(context.Background())
		require.Error(t, err)
	})

	t.Run("ClearCache should remove cached data", func(t *testing.T) {
		sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
		require.NoError(t, err)
		cache := NewJSONCache(sandbox)

		err = cache.SaveTypeData(t.Context(), "key1", entryV1)
		require.NoError(t, err)

		err = cache.ClearCache(context.Background())
		require.NoError(t, err)

		_, err = cache.GetTypeData(context.Background(), "key1")
		require.Error(t, err, "should get cache miss after clear")
	})
}

func TestJSONCacheTreatsAFileBeyondTheSizeBoundAsAMiss(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	entry := inspector_dto.TypeCacheEntry{TypeData: testTypeData(), ModuleRoot: "/project", EncoderVersion: 1}
	require.NoError(t, NewJSONCache(sandbox).SaveTypeData(t.Context(), "key", entry))

	_, err = NewJSONCache(sandbox, WithJSONCacheMaxFileBytes(16)).GetTypeData(t.Context(), "key")

	require.ErrorIs(t, err, safedisk.ErrFileExceedsLimit)
	_, err = NewJSONCache(sandbox, WithJSONCacheMaxFileBytes(0)).GetTypeData(t.Context(), "key")
	require.NoError(t, err, "a non-positive bound keeps the default")
}

func TestReadJSONCacheModuleRootAllowsAFullyEscapedRoot(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	moduleRoot := strings.Repeat("\x01", maxTypeCacheModuleRootLength)
	entry := inspector_dto.TypeCacheEntry{TypeData: testTypeData(), ModuleRoot: moduleRoot, EncoderVersion: 1}
	require.NoError(t, NewJSONCache(sandbox).SaveTypeData(t.Context(), "key", entry))

	read, err := readJSONCacheModuleRoot(sandbox, jsonCacheFileName("key"))

	require.NoError(t, err)
	assert.Equal(t, moduleRoot, read)
}

func TestReadJSONCacheModuleRootReportsAnOverlongHeader(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	fileName := jsonCacheFileName("key")
	require.NoError(t, os.WriteFile(filepath.Join(directory, fileName), []byte(strings.Repeat("a", maxJSONCacheHeaderLength+1)), 0o644))

	_, err = readJSONCacheModuleRoot(sandbox, fileName)

	require.ErrorIs(t, err, errJSONCacheHeaderTooLong)
	assert.NotErrorIs(t, err, errTypeCacheHeaderMissing)
}
