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
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

type releaseOverlayFake struct {
	*registry_domain.MockMetadataStore
	leaseErr     error
	lease        registry_domain.ReleaseLease
	layerDeletes atomic.Int64
	leaseDeletes atomic.Int64
	leaseExists  bool
}

func newReleaseOverlayFake() *releaseOverlayFake {
	fake := &releaseOverlayFake{MockMetadataStore: &registry_domain.MockMetadataStore{}}
	fake.RunAtomicFunc = func(ctx context.Context, fn func(ctx context.Context, transactionStore registry_domain.MetadataStore) error) error {
		return fn(ctx, fake)
	}
	return fake
}

var (
	_ registry_domain.ReleasePublisher = (*releaseOverlayFake)(nil)
)

func (f *releaseOverlayFake) InsertArtefactLayerIfAbsent(_ context.Context, _ *registry_dto.ArtefactMeta) (bool, error) {
	return false, nil
}

func (f *releaseOverlayFake) DeleteArtefactLayersForRelease(_ context.Context, _ string) error {
	f.layerDeletes.Add(1)
	return nil
}

func (f *releaseOverlayFake) ReclaimArtefactLayersForRelease(_ context.Context, _ string) ([]*registry_dto.ArtefactMeta, error) {
	f.layerDeletes.Add(1)
	return nil, nil
}

func (f *releaseOverlayFake) ClaimRelease(_ context.Context, _, _ string, _, _ int64) (bool, error) {
	return false, nil
}

func (f *releaseOverlayFake) GetRelease(_ context.Context, _ string) (registry_domain.ReleaseLease, bool, error) {
	return f.lease, f.leaseExists, f.leaseErr
}

func (f *releaseOverlayFake) MarkReleasePublished(_ context.Context, _ string, _, _ int64) error {
	return nil
}

func (f *releaseOverlayFake) HeartbeatRelease(_ context.Context, _ string, _ int64) error {
	return nil
}

func (f *releaseOverlayFake) ListExpiredReleases(_ context.Context, _ int64, _ string) ([]string, error) {
	return nil, nil
}

func (f *releaseOverlayFake) DeleteReleaseLease(_ context.Context, _ string) error {
	f.leaseDeletes.Add(1)
	return nil
}

func (f *releaseOverlayFake) DeleteStalePublishingLease(_ context.Context, _ string, _ int64) error {
	return nil
}

func TestRetireRegistryRelease_UsesReleaseOverlay(t *testing.T) {
	t.Parallel()

	overlay := newReleaseOverlayFake()
	container := NewContainer(WithRegistryService(&registry_domain.MockRegistryService{}))
	container.registryMetaStore = &registry_domain.MockMetadataStore{}
	container.registryReleaseOverlay = overlay

	require.NoError(t, container.RetireRegistryRelease(t.Context(), "rel-1"), "retire must succeed")
	assert.Equal(t, int64(1), overlay.layerDeletes.Load(), "the retire must delete layers on the OVERLAY, not the composed meta store")
	assert.Equal(t, int64(1), overlay.leaseDeletes.Load(), "the retire must drop the lease on the overlay")
}

func TestShouldStartReleaseHeartbeat(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		outcome registry_domain.PublishOutcome
		want    bool
	}{
		{registry_domain.PublishOutcomePublished, true},
		{registry_domain.PublishOutcomeAlreadyPublished, true},
		{registry_domain.PublishOutcomeInProgress, false},
		{registry_domain.PublishOutcomeUnsupported, false},
	}
	for _, testCase := range testCases {
		assert.Equal(t, testCase.want, shouldStartReleaseHeartbeat(testCase.outcome),
			"outcome %s must gate the heartbeat correctly", testCase.outcome)
	}
}

func TestShouldReplaceConflictingDevRelease(t *testing.T) {
	t.Parallel()

	for _, devMode := range []string{runModeDev, runModeDevInterpreted} {
		devContainer := NewContainer()
		devContainer.setRunMode(devMode)
		assert.True(t, devContainer.shouldReplaceConflictingDevRelease(),
			"%s without WithReleaseID should replace a stale local release on digest conflict", devMode)
	}

	devWithOverride := NewContainer(WithReleaseID("rel-explicit"))
	devWithOverride.setRunMode(runModeDev)
	assert.False(t, devWithOverride.shouldReplaceConflictingDevRelease(),
		"explicit WithReleaseID must never be auto-retired")

	prodContainer := NewContainer()
	prodContainer.setRunMode(runModeProd)
	assert.False(t, prodContainer.shouldReplaceConflictingDevRelease(),
		"production mode must never auto-retire on digest conflict")

	nonProductionSEO := NewContainer()
	nonProductionSEO.SetSEOProductionMode(false)
	assert.False(t, nonProductionSEO.shouldReplaceConflictingDevRelease(),
		"a non-production SEO flag without a development run mode must not auto-retire")

	unknownMode := NewContainer()
	assert.False(t, unknownMode.shouldReplaceConflictingDevRelease(),
		"unknown mode must fail safe and never auto-retire")
}

func newConflictCheckContainer(t *testing.T, runMode string, overlay *releaseOverlayFake) *Container {
	t.Helper()
	container := NewContainer(WithReleaseID("rel-conflict"))
	container.setRunMode(runMode)
	container.registryReleaseOverlay = overlay
	container.registryReleaseSeed = []*registry_dto.ArtefactMeta{{ID: "pages/index.pk"}}
	return container
}

func TestVerifyReleaseHasNoConflict(t *testing.T) {
	t.Parallel()

	seedDigest, err := registry_domain.SeedDigest([]*registry_dto.ArtefactMeta{{ID: "pages/index.pk"}})
	require.NoError(t, err)
	publishedElsewhere := registry_domain.ReleaseLease{
		ReleaseID: "rel-conflict", PublishDigest: "another-build", State: registry_domain.ReleaseStatePublished,
	}
	testCases := []struct {
		configure    func(*releaseOverlayFake)
		name         string
		runMode      string
		wantConflict bool
	}{
		{
			name:         "production refuses a release another build published",
			runMode:      runModeProd,
			configure:    func(f *releaseOverlayFake) { f.lease, f.leaseExists = publishedElsewhere, true },
			wantConflict: true,
		},
		{
			name:         "an unknown run mode refuses a release another build published",
			runMode:      "",
			configure:    func(f *releaseOverlayFake) { f.lease, f.leaseExists = publishedElsewhere, true },
			wantConflict: true,
		},
		{
			name:    "production accepts its own published release",
			runMode: runModeProd,
			configure: func(f *releaseOverlayFake) {
				f.lease = registry_domain.ReleaseLease{PublishDigest: seedDigest, State: registry_domain.ReleaseStatePublished}
				f.leaseExists = true
			},
		},
		{
			name:      "production accepts a release nobody published yet",
			runMode:   runModeProd,
			configure: func(*releaseOverlayFake) {},
		},
		{
			name:      "an unreadable lease does not stop the node serving its own base",
			runMode:   runModeProd,
			configure: func(f *releaseOverlayFake) { f.leaseErr = errors.New("store offline") },
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			overlay := newReleaseOverlayFake()
			testCase.configure(overlay)
			container := newConflictCheckContainer(t, testCase.runMode, overlay)

			err := container.verifyReleaseHasNoConflict(t.Context())

			if !testCase.wantConflict {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, registry_domain.ErrReleaseDigestConflict)
			assert.Contains(t, err.Error(), "rel-conflict")
			assert.Zero(t, overlay.layerDeletes.Load(), "a conflict must never replace the other build's release")
		})
	}
}

func TestVerifyReleaseHasNoConflict_SkippedInDevelopment(t *testing.T) {
	t.Parallel()

	overlay := newReleaseOverlayFake()
	overlay.lease = registry_domain.ReleaseLease{PublishDigest: "another-build", State: registry_domain.ReleaseStatePublished}
	overlay.leaseExists = true
	container := NewContainer()
	container.setRunMode(runModeDev)
	container.registryReleaseOverlay = overlay
	container.registryReleaseSeed = []*registry_dto.ArtefactMeta{{ID: "pages/index.pk"}}

	require.NoError(t, container.verifyReleaseHasNoConflict(t.Context()))
}

func TestVerifyReleaseHasNoConflict_DerivedReleaseIDOnlyWarns(t *testing.T) {
	t.Parallel()

	for _, runMode := range []string{runModeProd, ""} {
		overlay := newReleaseOverlayFake()
		overlay.lease = registry_domain.ReleaseLease{PublishDigest: "another-build", State: registry_domain.ReleaseStatePublished}
		overlay.leaseExists = true
		container := NewContainer()
		container.setRunMode(runMode)
		container.registryReleaseOverlay = overlay
		container.registryReleaseSeed = []*registry_dto.ArtefactMeta{{ID: "pages/index.pk"}}

		require.NoError(t, container.verifyReleaseHasNoConflict(t.Context()),
			"a conflict on a release id that WithReleaseID did not set must not stop the node in mode %q", runMode)
		assert.Zero(t, overlay.layerDeletes.Load(), "a conflict must never replace the other build's release")
	}
}

func TestVerifyReleaseHasNoConflict_WithoutAnEmbeddedReleaseHasNothingToCheck(t *testing.T) {
	t.Parallel()

	container := NewContainer()
	container.setRunMode(runModeProd)

	require.NoError(t, container.verifyReleaseHasNoConflict(t.Context()))
}
