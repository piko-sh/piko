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

package coordinator_domain

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

type statDiskReader struct {
	failures map[string]error
}

func (r statDiskReader) ReadFile(_ context.Context, path string) ([]byte, error) {
	if err, failed := r.failures[path]; failed {
		return nil, err
	}
	return os.ReadFile(path) //nolint:gosec // reads files under a test directory
}

func (r statDiskReader) StatFile(_ context.Context, path string) (fs.FileInfo, error) {
	if err, failed := r.failures[path]; failed {
		return nil, err
	}
	return os.Stat(path)
}

func assetTestService(reader statDiskReader) *coordinatorService {
	return newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(), reader, nil, applyCoordinatorOptions())
}

func TestAssetIdentitiesOf_RecordsWhatEachCheckFound(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	present := filepath.Join(directory, "present.svg")
	require.NoError(t, os.WriteFile(present, []byte("<svg/>"), 0o600))
	missing := filepath.Join(directory, "missing.svg")
	service := assetTestService(statDiskReader{})

	identities, ok := service.assetIdentitiesOf(t.Context(), &annotator_dto.AnnotationResult{CheckedAssets: []annotator_dto.AssetCheck{
		{Path: present, State: annotator_dto.AssetPresent},
		{Path: missing, State: annotator_dto.AssetMissing},
	}})

	require.True(t, ok)
	assert.Equal(t, assetIdentityMissing, identities[missing])
	assert.Contains(t, identities[present], assetIdentityPresentPrefix+"6:")
	assert.True(t, service.assetsUnchanged(t.Context(), identities))
}

func TestAssetIdentitiesOf_RefusesResultsRestingOnAnUnverifiableState(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	present := filepath.Join(directory, "present.svg")
	require.NoError(t, os.WriteFile(present, []byte("<svg/>"), 0o600))
	forbidden := filepath.Join(directory, "forbidden.svg")
	service := assetTestService(statDiskReader{failures: map[string]error{forbidden: fs.ErrPermission}})

	for name, checks := range map[string][]annotator_dto.AssetCheck{
		"a check that found an unreadable file":  {{Path: present, State: annotator_dto.AssetUnreadable}},
		"an asset that cannot be identified now": {{Path: forbidden, State: annotator_dto.AssetPresent}},
		"an asset added since its check":         {{Path: present, State: annotator_dto.AssetMissing}},
		"an asset removed since its check":       {{Path: filepath.Join(directory, "gone.svg"), State: annotator_dto.AssetPresent}},
	} {
		_, ok := service.assetIdentitiesOf(t.Context(), &annotator_dto.AnnotationResult{CheckedAssets: checks})
		assert.False(t, ok, name)
	}
}

func TestAssetsUnchanged_SeesAnAssetAddedRemovedOrChanged(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	asset := filepath.Join(directory, "asset.svg")
	service := assetTestService(statDiskReader{})
	missingIdentities, ok := service.assetIdentitiesOf(t.Context(), &annotator_dto.AnnotationResult{CheckedAssets: []annotator_dto.AssetCheck{
		{Path: asset, State: annotator_dto.AssetMissing},
	}})
	require.True(t, ok)

	require.NoError(t, os.WriteFile(asset, []byte("<svg/>"), 0o600))
	assert.False(t, service.assetsUnchanged(t.Context(), missingIdentities), "an added asset invalidates the entry")

	presentIdentities, ok := service.assetIdentitiesOf(t.Context(), &annotator_dto.AnnotationResult{CheckedAssets: []annotator_dto.AssetCheck{
		{Path: asset, State: annotator_dto.AssetPresent},
	}})
	require.True(t, ok)
	later := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(asset, later, later))
	assert.False(t, service.assetsUnchanged(t.Context(), presentIdentities), "a replaced asset invalidates the entry")

	require.NoError(t, os.Remove(asset))
	assert.False(t, service.assetsUnchanged(t.Context(), presentIdentities), "a removed asset invalidates the entry")
}

func TestAssetIdentity_AnInMemoryFileIsIdentifiedBySize(t *testing.T) {
	t.Parallel()
	reader := &mockFSReader{Files: map[string][]byte{"/p/lib/logo.svg": []byte("<svg/>")}}
	service := newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(), reader, nil, applyCoordinatorOptions())

	identity, state := service.assetIdentity(t.Context(), "/p/lib/logo.svg")
	assert.Equal(t, annotator_dto.AssetPresent, state)
	assert.Equal(t, assetIdentityPresentPrefix+"6", identity)

	identity, state = service.assetIdentity(t.Context(), "/p/lib/gone.svg")
	assert.Equal(t, annotator_dto.AssetMissing, state)
	assert.Equal(t, assetIdentityMissing, identity)
}

func TestAssetIdentity_ADirectoryOrAFailureIsUnreadable(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	service := assetTestService(statDiskReader{failures: map[string]error{"/p/flaky.svg": errors.New("device not ready")}})

	_, state := service.assetIdentity(t.Context(), directory)
	assert.Equal(t, annotator_dto.AssetUnreadable, state)
	_, state = service.assetIdentity(t.Context(), "/p/flaky.svg")
	assert.Equal(t, annotator_dto.AssetUnreadable, state)

	withoutReader := newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(), nil, nil, applyCoordinatorOptions())
	_, state = withoutReader.assetIdentity(t.Context(), "/p/any.svg")
	assert.Equal(t, annotator_dto.AssetUnreadable, state)
}

func TestReusableEntry_RejectsAnEntryWhoseAssetAppeared(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	asset := filepath.Join(directory, "asset.svg")
	service := assetTestService(statDiskReader{})
	service.entryResults.put("0a", &entryResult{
		result:          &annotator_dto.AnnotationResult{},
		assetIdentities: map[string]string{asset: assetIdentityMissing},
	})

	_, hit := service.reusableEntry(t.Context(), "0a", nil, nil, nil)
	require.True(t, hit)

	require.NoError(t, os.WriteFile(asset, []byte("<svg/>"), 0o600))
	_, hit = service.reusableEntry(t.Context(), "0a", nil, nil, nil)
	assert.False(t, hit)
}

func TestStoreEntryResults_SkipsAnEntryWithAnUnreadableAsset(t *testing.T) {
	t.Parallel()
	store := newMemoryEntryStore()
	persistence, err := PersistAnnotations(store)
	require.NoError(t, err)
	service := newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(), statDiskReader{}, nil,
		applyCoordinatorOptions(WithAnnotationPersistence(persistence)))
	collector := newEntryResultCollector(nil)
	collector.deliver(&annotator_dto.AnnotatedComponentEvent{HashedName: "page_a"})
	result := &annotator_dto.ProjectAnnotationResult{ComponentResults: map[string]*annotator_dto.AnnotationResult{
		"page_a": {CheckedAssets: []annotator_dto.AssetCheck{{Path: "/p/flaky.svg", State: annotator_dto.AssetUnreadable}}},
	}}

	service.storeEntryResults(t.Context(), entryKeySet{keys: map[string]string{"page_a": "0a"}, durable: true}, collector, result, nil, 0, nil)

	assert.False(t, service.entryResults.contains("0a"))
	_, stores, _ := store.counts()
	assert.Zero(t, stores, "a result resting on a failed read is not persisted")
}
