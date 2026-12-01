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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

func stampedSnapshot(paths ...string) *sourceSnapshot {
	snapshot := newSourceSnapshot(&mockFSReader{Files: map[string][]byte{}}, time.Now())
	for _, path := range paths {
		snapshot.recordStampedHit(path)
	}
	return snapshot
}

func changeSetRequest(changeSet *coordinator_dto.ChangeSet) *coordinator_dto.BuildRequest {
	request := coordinator_dto.NewEditorTargetedAnalysis(nil, nil, nil, "change-set")
	if changeSet != nil {
		request = request.WithChangeSet(*changeSet)
	}
	return request.BuildRequest()
}

func TestUnchangedSinceCached_VouchesForStampedFilesTheChangeSetDoesNotName(t *testing.T) {
	t.Parallel()

	snapshot := stampedSnapshot("/project/a.pk", "/project/b.pk")
	request := changeSetRequest(&coordinator_dto.ChangeSet{Paths: []string{"/project/b.pk"}, Base: 5, Head: 7})
	entry := &IntrospectionCacheEntry{ContentBase: 5}

	unchanged := unchangedSinceCached(t.Context(), request, entry, snapshot, 7)

	require.NotNil(t, unchanged)
	assert.True(t, unchanged("/project/a.pk"))
	assert.False(t, unchanged("/project/b.pk"), "a file the change set names is compared")
	assert.False(t, unchanged("/project/c.pk"), "a file read or served from a buffer is compared")
}

func TestUnchangedSinceCached_ComparesEverythingWhenTheChangeSetDoesNotDescribeTheEntry(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		changeSet   *coordinator_dto.ChangeSet
		name        string
		entryBase   uint64
		contentBase uint64
	}{
		{name: "no change set", changeSet: nil, entryBase: 5, contentBase: 7},
		{name: "change set without a base", changeSet: &coordinator_dto.ChangeSet{Paths: nil, Base: 0, Head: 7}, entryBase: 0, contentBase: 7},
		{name: "entry recorded at another version", changeSet: &coordinator_dto.ChangeSet{Paths: nil, Base: 5, Head: 7}, entryBase: 4, contentBase: 7},
		{name: "entry version unknown", changeSet: &coordinator_dto.ChangeSet{Paths: nil, Base: 5, Head: 7}, entryBase: 0, contentBase: 7},
		{name: "sources read after the change set", changeSet: &coordinator_dto.ChangeSet{Paths: nil, Base: 5, Head: 7}, entryBase: 5, contentBase: 8},
		{name: "sources changed while hashed", changeSet: &coordinator_dto.ChangeSet{Paths: nil, Base: 5, Head: 7}, entryBase: 5, contentBase: 0},
		{name: "head before base", changeSet: &coordinator_dto.ChangeSet{Paths: nil, Base: 7, Head: 5}, entryBase: 7, contentBase: 5},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			snapshot := stampedSnapshot("/project/a.pk")
			entry := &IntrospectionCacheEntry{ContentBase: testCase.entryBase}

			unchanged := unchangedSinceCached(t.Context(), changeSetRequest(testCase.changeSet), entry, snapshot, testCase.contentBase)

			assert.Nil(t, unchanged)
		})
	}
}

func TestSourceSnapshot_ContentBaseNeedsAStableIndexVersion(t *testing.T) {
	h, _, index := newIndexedHarness(t)
	request := coordinator_dto.NewFullBuild([]annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}, "").BuildRequest()

	prepared, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	stable := prepared.snapshot.contentBase(index)
	index.FileChanged("/project/main.go")
	moved := prepared.snapshot.contentBase(index)

	assert.Equal(t, index.Version()-1, stable)
	assert.NotZero(t, stable)
	assert.Zero(t, moved)
	assert.Zero(t, prepared.snapshot.contentBase(nil))
	assert.Zero(t, newSourceSnapshot(h.fsReader, time.Now()).contentBase(index))
}

func TestHashSnapshotPath_RecordsStampedHitsOnlyForFilesItDidNotRead(t *testing.T) {
	h, _, index := newIndexedHarness(t)
	request := coordinator_dto.NewFullBuild([]annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}, "").BuildRequest()

	first, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	h.fsReader.setFile("/project/pages/index.pk", []byte("<template><p>two</p></template>"))
	index.FileChanged("/project/pages/index.pk")
	second, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)

	assert.False(t, first.snapshot.servedFromStampedHash("/project/main.go"), "a first read is not a stamped hit")
	assert.True(t, second.snapshot.servedFromStampedHash("/project/main.go"))
	assert.False(t, second.snapshot.servedFromStampedHash("/project/pages/index.pk"), "a changed file is read again")
}

func TestStoreRefreshedIntrospection_RecordsTheContentBase(t *testing.T) {
	graph := &annotator_dto.ComponentGraph{}
	virtualModule := &annotator_dto.VirtualModule{}
	resolver := &annotator_domain.TypeResolver{}
	cached := &IntrospectionCacheEntry{ComponentGraph: graph, VirtualModule: virtualModule, TypeResolver: resolver, ContentBase: 3, Version: CurrentIntrospectionCacheVersion}
	unchanged := &annotator_domain.IntrospectionSnapshot{ComponentGraph: graph, VirtualModule: virtualModule, TypeResolver: resolver}
	forked := &annotator_domain.IntrospectionSnapshot{ComponentGraph: &annotator_dto.ComponentGraph{}, VirtualModule: &annotator_dto.VirtualModule{}, TypeResolver: resolver}

	testCases := []struct {
		snapshot    *annotator_domain.IntrospectionSnapshot
		name        string
		contentBase uint64
		wantStored  bool
		wantBase    uint64
	}{
		{name: "unchanged at a new version is stored again", snapshot: unchanged, contentBase: 9, wantStored: true, wantBase: 9},
		{name: "unchanged at the same version is not stored", snapshot: unchanged, contentBase: 3, wantStored: false, wantBase: 0},
		{name: "unchanged without a version keeps the entry", snapshot: unchanged, contentBase: 0, wantStored: false, wantBase: 0},
		{name: "a fork records the version", snapshot: forked, contentBase: 9, wantStored: true, wantBase: 9},
		{name: "a fork without a version records none", snapshot: forked, contentBase: 0, wantStored: true, wantBase: 0},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			h := newTestHarness(t)
			t.Cleanup(func() { h.service.Shutdown(context.Background()) })

			h.service.storeRefreshedIntrospection(t.Context(), "key", cached, testCase.snapshot, testCase.contentBase, h.service.invalidationEpoch.Load())

			stored, err := h.introspectionCache.Get(t.Context(), "key")
			if !testCase.wantStored {
				require.ErrorIs(t, err, ErrCacheMiss)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.wantBase, stored.ContentBase)
			assert.Same(t, testCase.snapshot.ComponentGraph, stored.ComponentGraph)
		})
	}
}
