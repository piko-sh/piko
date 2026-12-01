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
package storage_provider_disk_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/storage"
	"piko.sh/piko/wdk/storage/storage_provider_disk"
)

func TestNewDiskProviderRequiresADirectory(t *testing.T) {
	_, err := storage_provider_disk.NewDiskProvider(storage_provider_disk.Config{})
	require.Error(t, err)
}

func TestDiskProviderFlushesThroughTheFlusherInterface(t *testing.T) {
	for name, durability := range map[string]storage_provider_disk.Durability{
		"immediate": storage_provider_disk.DurabilityImmediate,
		"deferred":  storage_provider_disk.DurabilityDeferred,
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			directory := t.TempDir()

			provider, err := storage_provider_disk.NewDiskProvider(storage_provider_disk.Config{
				BaseDirectory: directory,
				Durability:    durability,
			})
			require.NoError(t, err)

			require.NoError(t, provider.Put(ctx, &storage.PutParams{
				Repository: "blobs",
				Key:        "greeting.txt",
				Reader:     bytes.NewReader([]byte("hello")),
			}))

			flusher, ok := provider.(storage_provider_disk.Flusher)
			require.True(t, ok, "the disk provider implements Flusher")
			require.NoError(t, flusher.Flush(ctx))
			require.NoError(t, provider.Close(ctx))

			reopened, err := storage_provider_disk.NewDiskProvider(storage_provider_disk.Config{BaseDirectory: directory})
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, reopened.Close(ctx)) })

			reader, err := reopened.Get(ctx, storage.GetParams{Repository: "blobs", Key: "greeting.txt"})
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, reader.Close()) })
			data, err := io.ReadAll(reader)
			require.NoError(t, err)
			assert.Equal(t, "hello", string(data), "the object survives close and reopen")
		})
	}
}
