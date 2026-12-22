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
	"io"
	"log/slog"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/shutdown"
	storage_mock "piko.sh/piko/internal/storage/storage_adapters/provider_mock"
	"piko.sh/piko/internal/storage/storage_adapters/registry_blob_adapter"
	"piko.sh/piko/internal/storage/storage_domain"
	"piko.sh/piko/internal/storage/storage_dto"
)

type configurablePublisher struct {
	*releaseOverlayFake
	claimErr    error
	lease       registry_domain.ReleaseLease
	claims      atomic.Int32
	publishes   atomic.Int32
	claimWon    bool
	leaseExists bool
}

func (p *configurablePublisher) ClaimRelease(context.Context, string, string, int64, int64) (bool, error) {
	p.claims.Add(1)
	return p.claimWon, p.claimErr
}

func (p *configurablePublisher) MarkReleasePublished(context.Context, string, int64, int64) error {
	p.publishes.Add(1)
	return nil
}

func (p *configurablePublisher) GetRelease(context.Context, string) (registry_domain.ReleaseLease, bool, error) {
	return p.lease, p.leaseExists, nil
}

const (
	// releaseHeartbeatFunction names the release heartbeat goroutine in a stack dump.
	releaseHeartbeatFunction = "(*Container).startRegistryReleaseHeartbeat"

	// releasePublishFunction names the release publish goroutine in a stack dump.
	releasePublishFunction = "(*Container).startReleasePublish"
)

// countGoroutinesRunning returns how many live goroutines have the named function in
// their stack.
func countGoroutinesRunning(t *testing.T, function string) int {
	t.Helper()

	buffer := make([]byte, 1<<20)
	for {
		written := runtime.Stack(buffer, true)
		if written < len(buffer) {
			buffer = buffer[:written]
			break
		}
		buffer = make([]byte, 2*len(buffer))
	}
	count := 0
	for stack := range strings.SplitSeq(string(buffer), "\n\n") {
		if strings.Contains(stack, function) {
			count++
		}
	}
	return count
}

// requireNoGoroutineRunning waits until no live goroutine has the named function in its
// stack, failing the test if one remains.
func requireNoGoroutineRunning(t *testing.T, function string) {
	t.Helper()

	require.Eventually(t, func() bool {
		return countGoroutinesRunning(t, function) == 0
	}, 10*time.Second, 5*time.Millisecond, "a goroutine running %s is still alive", function)
}

func newTestBlobStore(t *testing.T, provider storage_domain.StorageProviderPort) *registry_blob_adapter.BlobStoreAdapter {
	t.Helper()
	store, err := registry_blob_adapter.NewBlobStoreAdapter(registry_blob_adapter.Config{Provider: provider})
	require.NoError(t, err)
	return store
}

func TestGetRegistryService_BuildsDefaultDiskService(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.SetRegistryMetadataCacheConfig(RegistryMetadataCacheConfig{MaxWeight: 1 << 20, TTL: time.Minute})

	service, err := c.GetRegistryService()

	require.NoError(t, err)
	require.NotNil(t, service)
	assert.NotNil(t, c.registryMetaCache)
	assert.NotNil(t, c.GetRegistryInspector())
	assert.DirExists(t, *c.serverConfig.Paths.BaseDir+"/.piko/blobs")
}

func TestGetRegistryService_BuildTimeDefersBlobDurability(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.isBuildTime = true
	c.releaseIDOverride = "release-1"

	service, err := c.GetRegistryService()

	require.NoError(t, err)
	require.NotNil(t, service)
	assert.NotEmpty(t, c.deferredBlobStores)
}

func TestGetRegistryService_EmbeddedModeUsesUnionStores(t *testing.T) {
	testCases := []struct {
		configure    func(c *Container)
		name         string
		wantOverlay  bool
		wantReadOnly bool
	}{
		{name: "read-only embedded base", wantReadOnly: true},
		{
			name:        "embedded base with in-memory overlay",
			configure:   func(c *Container) { c.inMemoryRuntimeStoreEnabled = true },
			wantOverlay: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newShutdownScopedContainer(t)
			c.embeddedPikoFS = fstest.MapFS{"blobs/asset.bin": {Data: []byte("data")}}
			c.releaseIDOverride = "release-1"
			if tc.configure != nil {
				tc.configure(c)
			}

			service, err := c.GetRegistryService()

			require.NoError(t, err)
			require.NotNil(t, service)
			assert.Equal(t, tc.wantOverlay, c.registryBlobOverlay != nil)
			assert.Equal(t, tc.wantReadOnly, c.registryBlobsReadOnly())
			assert.NotNil(t, c.registryReleaseOverlay)
		})
	}
}

func TestGetRegistryService_InMemoryRuntimeStore(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.inMemoryRuntimeStoreEnabled = true
	c.inMemoryRuntimeStoreBytes = 1 << 20

	service, err := c.GetRegistryService()

	require.NoError(t, err)
	assert.NotNil(t, service)
}

func TestGetRegistryService_UsesStorageProvidersForBlobs(t *testing.T) {
	testCases := []struct {
		providers       map[string]storage_domain.StorageProviderPort
		name            string
		defaultProvider string
		wantErr         string
	}{
		{
			name:      "system provider",
			providers: map[string]storage_domain.StorageProviderPort{storage_dto.StorageProviderSystem: storage_mock.NewMockStorageProvider()},
		},
		{
			name:      "explicit provider",
			providers: map[string]storage_domain.StorageProviderPort{"assets": storage_mock.NewMockStorageProvider()},
		},
		{
			name:            "unknown default provider",
			providers:       map[string]storage_domain.StorageProviderPort{"assets": storage_mock.NewMockStorageProvider()},
			defaultProvider: "missing",
			wantErr:         "failed to get blob provider",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newShutdownScopedContainer(t)
			c.storageProviders = tc.providers
			c.storageDefaultProvider = tc.defaultProvider

			service, err := c.GetRegistryService()

			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.Nil(t, service)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, service)
		})
	}
}

func TestGetRegistryService_PropagatesFailures(t *testing.T) {
	dependencyErr := errors.New("dependency unavailable")
	testCases := []struct {
		breakDependency func(c *Container)
		name            string
		wantErr         string
	}{
		{
			name: "metadata store",
			breakDependency: func(c *Container) {
				c.dbProviderOnce.Do(func() {})
				c.dbProviderErr = dependencyErr
			},
			wantErr: "failed to create otter registry DAL",
		},
		{
			name: "blob sandbox",
			breakDependency: func(c *Container) {
				c.sandboxFactoryOnce.Do(func() {})
				c.sandboxFactoryErr = dependencyErr
			},
			wantErr: "failed to create blob storage sandbox",
		},
		{
			name: "event bus",
			breakDependency: func(c *Container) {
				c.eventBusOnce.Do(func() {})
				c.eventBusErr = dependencyErr
			},
			wantErr: "getting event bus for registry service",
		},
		{
			name: "registry database",
			breakDependency: func(c *Container) {
				c.querierDBOnce.Do(func() {})
				c.querierDBErr = dependencyErr
				c.AddDatabase(DatabaseNameRegistry, &DatabaseRegistration{})
			},
			wantErr: "failed to migrate registry database",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newShutdownScopedContainer(t)
			tc.breakDependency(c)

			service, err := c.GetRegistryService()

			require.ErrorIs(t, err, dependencyErr)
			require.ErrorContains(t, err, tc.wantErr)
			assert.Nil(t, service)
			require.ErrorIs(t, c.RetireRegistryRelease(t.Context(), "release-1"), dependencyErr)
		})
	}
}

func TestCreateRegistryMetadataCache_FallsBackWithoutCacheService(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.SetRegistryMetadataCacheConfig(RegistryMetadataCacheConfig{MaxWeight: 1 << 20})
	c.cacheOnce.Do(func() {})
	c.cacheErr = errors.New("cache unavailable")

	assert.Nil(t, c.createRegistryMetadataCache())
}

func TestGetRenderRegistry_BuildsDataLoaderAdapter(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.registryServiceOverride = &registry_domain.MockRegistryService{}

	registry := c.GetRenderRegistry()

	require.NotNil(t, registry)
	assert.Same(t, registry, c.GetRenderRegistry())
}

func TestGetRenderRegistry_PanicsWithoutRegistryService(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.registryOnce.Do(func() {})
	c.registryErr = errors.New("registry unavailable")

	assert.Panics(t, func() { c.GetRenderRegistry() })
}

func TestSetRenderRegistryOverride(t *testing.T) {
	c := newShutdownScopedContainer(t)
	override := &stubRenderRegistryPort{}

	c.SetRenderRegistryOverride(override)

	assert.Same(t, override, c.GetRenderRegistry())
}

func TestPublishReleaseLayer(t *testing.T) {
	testCases := []struct {
		publisher     *configurablePublisher
		name          string
		wantLog       string
		wantLogLevel  slog.Level
		wantPublishes int32
		wantHeartbeat bool
	}{
		{
			name:          "publishes and starts the heartbeat",
			publisher:     &configurablePublisher{claimWon: true},
			wantPublishes: 1,
			wantHeartbeat: true,
		},
		{
			name: "joins a release another node already published",
			publisher: &configurablePublisher{
				leaseExists: true,
				lease: registry_domain.ReleaseLease{
					ReleaseID:     "release-1",
					PublishDigest: seedDigestOrPanic(nil),
					State:         registry_domain.ReleaseStatePublished,
				},
			},
			wantHeartbeat: true,
		},
		{
			name:         "reports a claim failure",
			publisher:    &configurablePublisher{claimErr: errors.New("database down")},
			wantLog:      "Publishing release layers into the shared overlay failed",
			wantLogLevel: slog.LevelWarn,
		},
		{
			name: "reports a digest conflict",
			publisher: &configurablePublisher{
				leaseExists: true,
				lease:       registry_domain.ReleaseLease{ReleaseID: "release-1", PublishDigest: "another-digest", State: registry_domain.ReleaseStatePublished},
			},
			wantLog:      "Release digest conflict",
			wantLogLevel: slog.LevelError,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newShutdownScopedContainer(t)
			c.releaseIDOverride = "release-1"
			tc.publisher.releaseOverlayFake = newReleaseOverlayFake()
			ctx, recorder := newRecordingContext(t)
			requireNoGoroutineRunning(t, releaseHeartbeatFunction)

			c.publishReleaseLayer(ctx, tc.publisher, nil, nil)

			assert.Equal(t, int32(1), tc.publisher.claims.Load(), "the release is claimed once")
			assert.Equal(t, tc.wantPublishes, tc.publisher.publishes.Load())
			wantHeartbeats := 0
			if tc.wantHeartbeat {
				wantHeartbeats = 1
			}
			assert.Equal(t, wantHeartbeats, countGoroutinesRunning(t, releaseHeartbeatFunction))
			if tc.wantLog == "" {
				assert.Zero(t, recorder.countAtOrAbove(slog.LevelWarn), "a clean publish logs no warning")
				return
			}
			assert.True(t, recorder.logged(tc.wantLogLevel, tc.wantLog), "expected the log %q", tc.wantLog)
		})
	}
}

func TestPublishReleaseLayer_IgnoresStoresWithoutPublishing(t *testing.T) {
	c := newShutdownScopedContainer(t)
	ctx, recorder := newRecordingContext(t)
	requireNoGoroutineRunning(t, releaseHeartbeatFunction)

	c.publishReleaseLayer(ctx, &registry_domain.MockMetadataStore{}, nil, nil)

	assert.Zero(t, recorder.count(), "a store that cannot publish is skipped without logging")
	assert.Zero(t, countGoroutinesRunning(t, releaseHeartbeatFunction))
}

func TestStartReleasePublish_StopsOnShutdown(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.releaseIDOverride = "release-1"
	publisher := &configurablePublisher{releaseOverlayFake: newReleaseOverlayFake(), claimWon: true}
	requireNoGoroutineRunning(t, releaseHeartbeatFunction)

	c.startReleasePublish(publisher, nil, nil)

	require.Eventually(t, func() bool {
		return countGoroutinesRunning(t, releaseHeartbeatFunction) == 1
	}, 10*time.Second, 5*time.Millisecond, "the publish starts the release heartbeat")
	assert.Equal(t, int32(1), publisher.publishes.Load())

	shutdown.Cleanup(t.Context(), 10*time.Second)

	requireNoGoroutineRunning(t, releaseHeartbeatFunction)
	requireNoGoroutineRunning(t, releasePublishFunction)
}

func TestBuildReleaseBlobReplicator(t *testing.T) {
	t.Run("nil without an embedded base", func(t *testing.T) {
		c := newShutdownScopedContainer(t)

		assert.Nil(t, c.buildReleaseBlobReplicator(nil, nil))
	})

	t.Run("built when an overlay exists", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		c.embeddedPikoFS = fstest.MapFS{}
		c.registryBlobOverlay = storage_mock.NewMockStorageProvider()

		assert.NotNil(t, c.buildReleaseBlobReplicator(nil, &registry_domain.MockMetadataStore{}))
	})
}

func TestReleaseBlobReplicator_CopiesVariantAndChunks(t *testing.T) {
	sourceProvider := storage_mock.NewMockStorageProvider()
	source := newTestBlobStore(t, sourceProvider)
	require.NoError(t, source.Put(t.Context(), "variant-key", strings.NewReader("variant")))
	require.NoError(t, source.Put(t.Context(), "chunk-key", strings.NewReader("chunk")))
	overlay := newTestBlobStore(t, storage_mock.NewMockStorageProvider())
	replicator := &releaseBlobReplicator{
		sourceStores: map[string]registry_domain.BlobStore{"disk": source},
		overlayMeta:  &registry_domain.MockMetadataStore{},
		overlayStore: overlay,
	}

	err := replicator.replicate(t.Context(), &registry_dto.Variant{
		StorageBackendID: "disk",
		StorageKey:       "variant-key",
		Chunks:           []registry_dto.VariantChunk{{StorageBackendID: "disk", StorageKey: "chunk-key"}},
	})

	require.NoError(t, err)
	for _, key := range []string{"variant-key", "chunk-key"} {
		reader, getErr := overlay.Get(t.Context(), key)
		require.NoError(t, getErr)
		data, readErr := io.ReadAll(reader)
		require.NoError(t, readErr)
		require.NoError(t, reader.Close())
		assert.NotEmpty(t, data)
	}
}

func TestReleaseBlobReplicator_SkipsAlreadyReplicatedKeys(t *testing.T) {
	overlayMeta := &registry_domain.MockMetadataStore{
		GetBlobRefCountFunc: func(context.Context, string) (int, error) { return 1, nil },
	}
	replicator := &releaseBlobReplicator{
		sourceStores: map[string]registry_domain.BlobStore{},
		overlayMeta:  overlayMeta,
		overlayStore: newTestBlobStore(t, storage_mock.NewMockStorageProvider()),
	}

	require.NoError(t, replicator.replicate(t.Context(), &registry_dto.Variant{StorageBackendID: "missing", StorageKey: "key"}))
}

func TestReleaseBlobReplicator_ReportsFailures(t *testing.T) {
	readErr := errors.New("read failed")
	writeErr := errors.New("write failed")
	failingOverlayProvider := storage_mock.NewMockStorageProvider()
	failingOverlayProvider.SetPutError(writeErr)

	testCases := []struct {
		source  registry_domain.BlobStore
		overlay storage_domain.StorageProviderPort
		variant *registry_dto.Variant
		wantIs  error
		name    string
		wantErr string
	}{
		{
			name:    "unknown backend",
			overlay: storage_mock.NewMockStorageProvider(),
			variant: &registry_dto.Variant{StorageBackendID: "missing", StorageKey: "key"},
			wantErr: "no blob store for backend 'missing'",
		},
		{
			name: "source read fails",
			source: &registry_domain.MockBlobStore{GetFunc: func(context.Context, string) (io.ReadCloser, error) {
				return nil, readErr
			}},
			overlay: storage_mock.NewMockStorageProvider(),
			variant: &registry_dto.Variant{StorageBackendID: "disk", StorageKey: "key"},
			wantIs:  readErr,
		},
		{
			name: "overlay write fails",
			source: &registry_domain.MockBlobStore{GetFunc: func(context.Context, string) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("data")), nil
			}},
			overlay: failingOverlayProvider,
			variant: &registry_dto.Variant{StorageBackendID: "disk", StorageKey: "key"},
			wantErr: "writing blob 'key' to the shared store",
		},
		{
			name: "chunk read fails",
			source: &registry_domain.MockBlobStore{GetFunc: func(_ context.Context, key string) (io.ReadCloser, error) {
				if key == "chunk" {
					return nil, readErr
				}
				return io.NopCloser(strings.NewReader("data")), nil
			}},
			overlay: storage_mock.NewMockStorageProvider(),
			variant: &registry_dto.Variant{
				StorageBackendID: "disk",
				StorageKey:       "key",
				Chunks:           []registry_dto.VariantChunk{{StorageBackendID: "disk", StorageKey: "chunk"}},
			},
			wantIs: readErr,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			sources := map[string]registry_domain.BlobStore{}
			if tc.source != nil {
				sources["disk"] = tc.source
			}
			replicator := &releaseBlobReplicator{
				sourceStores: sources,
				overlayMeta:  &registry_domain.MockMetadataStore{},
				overlayStore: newTestBlobStore(t, tc.overlay),
			}

			err := replicator.replicate(t.Context(), tc.variant)

			require.Error(t, err)
			if tc.wantIs != nil {
				require.ErrorIs(t, err, tc.wantIs)
			}
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
			}
		})
	}
}

func TestLoadRegistrySeed(t *testing.T) {
	c := newShutdownScopedContainer(t)
	seed, err := c.loadRegistrySeed()
	require.NoError(t, err, "a project without a .piko directory publishes nothing")
	assert.Empty(t, seed)

	c.embeddedPikoFS = fstest.MapFS{}
	seed, err = c.loadRegistrySeed()
	require.NoError(t, err, "an embedded seed without a snapshot publishes nothing")
	assert.Empty(t, seed)
}

// seedDigestOrPanic returns the seed digest of artefacts, for table entries that cannot
// report an error.
func seedDigestOrPanic(artefacts []*registry_dto.ArtefactMeta) string {
	digest, err := registry_domain.SeedDigest(artefacts)
	if err != nil {
		panic(err)
	}
	return digest
}
