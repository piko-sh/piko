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
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/storage/storage_adapters/provider_mock"
	"piko.sh/piko/internal/storage/storage_dto"
)

func TestBuildBlobOverlay_InternalProviderSelection(t *testing.T) {
	t.Parallel()

	t.Run("a sole non-default provider is not used for Piko internals", func(t *testing.T) {
		t.Parallel()

		c := NewContainer()
		c.embeddedPikoFS = fstest.MapFS{}
		c.AddStorageProvider("s3", provider_mock.NewMockStorageProvider())

		overlay, err := c.buildBlobOverlay(true)
		require.NoError(t, err)
		assert.Nil(t, overlay, "an uploads-only provider must not back registry blobs")
		assert.True(t, c.registryBlobsReadOnly())

		name, provider, err := c.selectExplicitStorageProvider()
		require.NoError(t, err)
		assert.Equal(t, "s3", name, "the application storage service still uses the sole provider")
		assert.NotNil(t, provider)
	})

	t.Run("a provider named default is used", func(t *testing.T) {
		t.Parallel()

		c := NewContainer()
		c.embeddedPikoFS = fstest.MapFS{}
		defaultProvider := provider_mock.NewMockStorageProvider()
		c.AddStorageProvider("s3", provider_mock.NewMockStorageProvider())
		c.AddStorageProvider(storage_dto.StorageProviderDefault, defaultProvider)

		overlay, err := c.buildBlobOverlay(true)
		require.NoError(t, err)
		assert.Same(t, defaultProvider, overlay)
		assert.False(t, c.registryBlobsReadOnly())
	})

	t.Run("the configured default provider is used", func(t *testing.T) {
		t.Parallel()

		c := NewContainer()
		s3Provider := provider_mock.NewMockStorageProvider()
		c.AddStorageProvider("s3", s3Provider)
		c.SetStorageDefaultProvider("s3")

		overlay, err := c.buildBlobOverlay(true)
		require.NoError(t, err)
		assert.Same(t, s3Provider, overlay)
	})

	t.Run("the system provider wins over the default", func(t *testing.T) {
		t.Parallel()

		c := NewContainer()
		systemProvider := provider_mock.NewMockStorageProvider()
		c.AddStorageProvider(storage_dto.StorageProviderDefault, provider_mock.NewMockStorageProvider())
		c.AddStorageProvider(storage_dto.StorageProviderSystem, systemProvider)

		overlay, err := c.buildBlobOverlay(true)
		require.NoError(t, err)
		assert.Same(t, systemProvider, overlay)
	})

	t.Run("an unregistered configured default is an error", func(t *testing.T) {
		t.Parallel()

		c := NewContainer()
		c.AddStorageProvider("s3", provider_mock.NewMockStorageProvider())
		c.SetStorageDefaultProvider("missing")

		_, err := c.buildBlobOverlay(true)
		require.Error(t, err)
	})
}

func TestSelectEmbeddedStorageProvider_AbsentStorageSubtreeIsEmpty(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.embeddedPikoFS = fstest.MapFS{
		".pikoembed":      &fstest.MapFile{},
		"blobs/abc/asset": &fstest.MapFile{Data: []byte("x")},
	}

	name, provider, err := c.selectStorageBaseProvider()
	require.NoError(t, err)
	assert.Equal(t, storage_dto.StorageProviderDefault, name)
	require.NotNil(t, provider)

	exists, err := provider.Exists(t.Context(), storage_dto.GetParams{Repository: "uploads", Key: "missing.txt"})
	require.NoError(t, err)
	assert.False(t, exists, "a build with no stored files serves an empty storage provider")
}
