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

package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/persistence"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_schema"
	"piko.sh/piko/internal/storage/storage_schema"
)

func TestContainer_TaskDataCodecReadsTheConfig(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	assert.Equal(t, orchestrator_domain.TaskDataCodec{}, c.taskDataCodec(), "unset limits keep the defaults")

	c.serverConfig.Build.TaskDataMaxBytes = new(int64(1 << 20))
	c.serverConfig.Build.TaskConfigMaxBytes = new(int64(-1))
	c.serverConfig.Build.TaskDataMaxDepth = new(16)
	c.serverConfig.Build.TaskDataMaxValues = new(-3)
	assert.Equal(t, orchestrator_domain.TaskDataCodec{MaxDataBytes: 1 << 20, MaxConfigBytes: -1, MaxDataDepth: 16, MaxDataValues: -3}, c.taskDataCodec())
}

func TestTaskAndRecordConfigDefaultsMatchTheCode(t *testing.T) {
	t.Parallel()

	for field, want := range map[string]int64{
		"TaskDataMaxBytes":                orchestrator_domain.DefaultMaxTaskDataBytes,
		"TaskConfigMaxBytes":              orchestrator_domain.DefaultMaxTaskConfigBytes,
		"TaskDataMaxDepth":                orchestrator_domain.DefaultMaxTaskDataDepth,
		"TaskDataMaxValues":               orchestrator_domain.DefaultMaxTaskDataValues,
		"PersistenceMaxRecordBytes":       persistence.DefaultMaxRecordBytes,
		"RegistryMetadataMaxBytes":        registry_schema.DefaultMaxMetadataBytes,
		"StorageObjectMetadataMaxBytes":   storage_schema.DefaultMaxObjectMetadataBytes,
		"StorageTransformerChainMaxBytes": storage_schema.DefaultMaxTransformerChainBytes,
	} {
		structField, found := reflect.TypeFor[config.BuildModeConfig]().FieldByName(field)
		require.True(t, found, field)
		assert.Equal(t, strconv.FormatInt(want, 10), structField.Tag.Get("default"), field)
	}
}

// countingBlobFlusher records flushes and fails with err when set.
type countingBlobFlusher struct {
	err     error
	flushes atomic.Int32
}

func (f *countingBlobFlusher) Flush(context.Context) error {
	f.flushes.Add(1)
	return f.err
}

func TestFlushPersistenceSnapshot(t *testing.T) {
	t.Parallel()

	healthy := &countingBlobFlusher{}
	failing := &countingBlobFlusher{err: errors.New("disk full")}
	c := NewContainer()
	c.deferredBlobStores = []blobFlusher{healthy, failing, healthy}

	err := c.FlushPersistenceSnapshot(t.Context())

	require.ErrorIs(t, err, failing.err)
	assert.Contains(t, err.Error(), "syncing build blobs")
	assert.Equal(t, int32(2), healthy.flushes.Load())
	assert.Equal(t, int32(1), failing.flushes.Load())
}

func TestFlushPersistenceSnapshot_NothingToFlush(t *testing.T) {
	t.Parallel()

	assert.NoError(t, NewContainer().FlushPersistenceSnapshot(t.Context()))
}

func TestFlushPersistenceSnapshot_CheckpointsTheOtterWAL(t *testing.T) {
	c := newShutdownScopedContainer(t)
	registryDAL, err := c.createOtterRegistryDAL()
	require.NoError(t, err)
	store, ok := registryDAL.(registry_domain.MetadataStore)
	require.True(t, ok, "the otter registry DAL is a metadata store")
	_, err = store.IncrementBlobRefCount(t.Context(), registry_domain.BlobReference{StorageKey: "blob-key", StorageBackendID: "disk"})
	require.NoError(t, err)
	walDirectory := filepath.Join(*c.serverConfig.Paths.BaseDir, ".piko", "wal", "persistence")
	snapshots := []string{
		filepath.Join(walDirectory, "registry", "snapshot.piko"),
		filepath.Join(walDirectory, "orchestrator", "snapshot.piko"),
	}
	for _, snapshot := range snapshots {
		require.NoFileExists(t, snapshot, "no snapshot exists before the flush")
	}

	require.NoError(t, c.FlushPersistenceSnapshot(t.Context()))

	for _, snapshot := range snapshots {
		assert.FileExists(t, snapshot, "the flush checkpoints each cache into a snapshot")
	}
}

func TestOtterDALs_ReportAnUnusableWALDirectory(t *testing.T) {
	directory := writeBuildTestProject(t, map[string]string{".piko": "a file where the directory should be"})
	c := NewContainer()
	c.serverConfig.Paths.BaseDir = new(directory)

	registryDAL, registryErr := c.createOtterRegistryDAL()
	orchestratorDAL, orchestratorErr := c.createOtterOrchestratorDAL()

	require.Error(t, registryErr)
	assert.Nil(t, registryDAL)
	require.Error(t, orchestratorErr)
	assert.Nil(t, orchestratorDAL)
	assert.Nil(t, c.dbProvider)
	info, err := os.Stat(filepath.Join(directory, ".piko"))
	require.NoError(t, err)
	assert.False(t, info.IsDir())
}

func TestOtterDALs_ShareOneProvider(t *testing.T) {
	directory := writeBuildTestProject(t, nil)
	c := NewContainer()
	c.serverConfig.Paths.BaseDir = new(directory)

	registryDAL, registryErr := c.createOtterRegistryDAL()
	orchestratorDAL, orchestratorErr := c.createOtterOrchestratorDAL()

	require.NoError(t, registryErr)
	assert.NotNil(t, registryDAL)
	require.NoError(t, orchestratorErr)
	assert.NotNil(t, orchestratorDAL)
	provider, err := c.getOtterProvider()
	require.NoError(t, err)
	assert.Same(t, c.dbProvider, provider)
}
