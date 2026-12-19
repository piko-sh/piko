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

package inspector_domain

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

type blockingSegmentProvider struct {
	entered chan struct{}
	release chan struct{}
	loads   atomic.Int32
	once    sync.Once
}

func newBlockingSegmentProvider() *blockingSegmentProvider {
	return &blockingSegmentProvider{entered: make(chan struct{}), release: make(chan struct{})}
}

func (p *blockingSegmentProvider) LoadStoreSegments(context.Context, string) ([]TypeStoreSegment, error) {
	p.loads.Add(1)
	p.once.Do(func() { close(p.entered) })
	<-p.release
	return nil, nil
}

func (*blockingSegmentProvider) SaveStoreSegment(context.Context, string, inspector_dto.TypeCacheEntry) (string, error) {
	return "", nil
}

func (*blockingSegmentProvider) InvalidateStoreSegment(context.Context, string) error {
	return nil
}

func (*blockingSegmentProvider) LoadStoreSegment(context.Context, string) (TypeStoreSegment, error) {
	return TypeStoreSegment{}, assert.AnError
}

func (*blockingSegmentProvider) RemoveSupersededStoreSegment(context.Context, TypeStoreSegment) error {
	return nil
}

func TestLayeredFromCacheReadsTheStoreWithoutHoldingLayerMu(t *testing.T) {
	t.Parallel()

	builder := NewTypeBuilder(inspector_dto.Config{})
	provider := newBlockingSegmentProvider()
	builder.store.provider = provider
	entry := &inspector_dto.TypeCacheEntry{StoreKey: "aa", ExternalPackages: []string{"fmt"}, ModulePackageKeys: map[string]string{}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		builder.layeredFromCache(t.Context(), "key", &inspector_dto.TypeBuildRequest{}, entry)
	}()

	<-provider.entered
	locked := builder.layerMu.TryLock()
	if locked {
		builder.layerMu.Unlock()
	}
	close(provider.release)
	<-done

	assert.True(t, locked, "reading persisted segments leaves layerMu free for other builds")
}

func TestEnsureStoreLoadedSharesOneReadAmongConcurrentBuilds(t *testing.T) {
	t.Parallel()

	builder := NewTypeBuilder(inspector_dto.Config{})
	provider := newBlockingSegmentProvider()
	builder.store.provider = provider
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() { assert.NoError(t, builder.ensureStoreLoaded(t.Context(), "aa", nil)) })
	}
	<-provider.entered
	close(provider.release)
	group.Wait()
	require.NoError(t, builder.ensureStoreLoaded(t.Context(), "aa", nil))

	assert.LessOrEqual(t, provider.loads.Load(), int32(4))
	assert.False(t, builder.store.needsPersisted("aa"), "the store is loaded once and then resident")
	loadsAfterInstall := provider.loads.Load()
	require.NoError(t, builder.ensureStoreLoaded(t.Context(), "aa", nil))
	assert.Equal(t, loadsAfterInstall, provider.loads.Load())
}

type failingSegmentProvider struct {
	blockingSegmentProvider
}

func (*failingSegmentProvider) LoadStoreSegments(context.Context, string) ([]TypeStoreSegment, error) {
	return nil, assert.AnError
}

func TestEnsureStoreLoadedLeavesAStoreWhoseReadFailedUnloaded(t *testing.T) {
	t.Parallel()

	builder := NewTypeBuilder(inspector_dto.Config{})
	builder.store.provider = &failingSegmentProvider{}

	require.NoError(t, builder.ensureStoreLoaded(t.Context(), "aa", nil), "a failed read is logged, not returned")

	require.True(t, builder.store.needsPersisted("aa"), "the next build reads the store again")
}

func TestTypeStoreAddReturnsOnlyNewPackagesToSave(t *testing.T) {
	t.Parallel()

	store := newTypeStore(&typeLayerCounters{}, nil)
	first := store.add("aa", "/root", map[string]*inspector_dto.Package{"fmt": {Path: "fmt"}}, nil)
	second := store.add("aa", "/root", map[string]*inspector_dto.Package{"fmt": {Path: "fmt"}, "os": {Path: "os"}}, nil)

	assert.Len(t, first.packages, 1)
	assert.Equal(t, []string{"os"}, slices.Collect(maps.Keys(second.packages)))
	assert.False(t, store.save(t.Context(), second), "a store without a provider saves nothing")
}

func TestTypeStoreKeepsAStoreForEveryResidentSession(t *testing.T) {
	t.Parallel()

	store := newTypeStore(&typeLayerCounters{}, nil)
	modules := []string{"aa", "bb", "cc"}
	for range 3 {
		for _, storeKey := range modules {
			store.lookup(storeKey, nil)
		}
	}

	assert.Len(t, store.shards, len(modules), "three modules served round-robin keep their stores resident")
}

type fakeSegmentProvider struct {
	segments   map[string]TypeStoreSegment
	duringSave func(p *fakeSegmentProvider)
	readBack   []string
	saves      int
}

func (p *fakeSegmentProvider) LoadStoreSegments(_ context.Context, storeKey string) ([]TypeStoreSegment, error) {
	var segments []TypeStoreSegment
	for _, name := range slices.Sorted(maps.Keys(p.segments)) {
		if strings.HasPrefix(name, storeKey+"/") {
			segments = append(segments, p.segments[name])
		}
	}
	return segments, nil
}

func (p *fakeSegmentProvider) SaveStoreSegment(_ context.Context, storeKey string, entry inspector_dto.TypeCacheEntry) (string, error) {
	p.saves++
	name := storeKey + "/saved-" + strings.Join(slices.Sorted(maps.Keys(entry.TypeData.Packages)), ",")
	entry.StoreKey = storeKey
	p.segments[name] = TypeStoreSegment{Entry: &entry, SavedAt: time.Unix(int64(100+p.saves), 0), Name: name}
	if p.duringSave != nil {
		p.duringSave(p)
	}
	return name, nil
}

func (p *fakeSegmentProvider) InvalidateStoreSegment(_ context.Context, name string) error {
	delete(p.segments, name)
	return nil
}

func (p *fakeSegmentProvider) LoadStoreSegment(_ context.Context, name string) (TypeStoreSegment, error) {
	p.readBack = append(p.readBack, name)
	stored, ok := p.segments[name]
	if !ok {
		return TypeStoreSegment{}, assert.AnError
	}
	packages := make(map[string]*inspector_dto.Package, len(stored.Entry.TypeData.Packages))
	for path, pkg := range stored.Entry.TypeData.Packages {
		packages[path] = &inspector_dto.Package{Path: pkg.Path, Name: pkg.Name}
	}
	entry := *stored.Entry
	entry.TypeData = &inspector_dto.TypeData{Packages: packages, FileToPackage: map[string]string{}}
	return TypeStoreSegment{Entry: &entry, SavedAt: stored.SavedAt, Name: name}, nil
}

func (p *fakeSegmentProvider) RemoveSupersededStoreSegment(_ context.Context, segment TypeStoreSegment) error {
	if stored, ok := p.segments[segment.Name]; ok && stored.SavedAt.Equal(segment.SavedAt) {
		delete(p.segments, segment.Name)
	}
	return nil
}

func moduleSegment(storeKey, name string, savedAt int64, keys map[string]string) TypeStoreSegment {
	packages := make(map[string]*inspector_dto.Package, len(keys))
	for path := range keys {
		packages[path] = &inspector_dto.Package{Path: path, Name: keys[path]}
	}
	entry := inspector_dto.TypeCacheEntry{
		TypeData:          &inspector_dto.TypeData{Packages: packages, FileToPackage: map[string]string{}},
		ModulePackageKeys: keys,
		StoreKey:          storeKey,
		EncoderVersion:    encoderVersion,
	}
	return TypeStoreSegment{Entry: &entry, SavedAt: time.Unix(savedAt, 0), Name: storeKey + "/" + name}
}

func loadPersistedStore(t *testing.T, store *typeStore, storeKey string, modulePaths ...string) {
	t.Helper()
	persisted, err := store.readPersisted(t.Context(), storeKey, modulePaths)
	require.NoError(t, err)
	store.installPersisted(storeKey, persisted)
}

func TestTypeStore_CompactsSupersededModuleSegments(t *testing.T) {
	t.Parallel()

	provider := &fakeSegmentProvider{segments: map[string]TypeStoreSegment{}}
	older := moduleSegment("store", "older", 1, map[string]string{"example.com/a": "a-old", "example.com/b": "b-one"})
	newer := moduleSegment("store", "newer", 2, map[string]string{"example.com/a": "a-new"})
	provider.segments[older.Name] = older
	provider.segments[newer.Name] = newer
	counters := &typeLayerCounters{}
	memo := newModuleEncodeMemo(16)
	store := newTypeStore(counters, memo)
	store.provider = provider

	loadPersistedStore(t, store, "store")

	_, staleAdmitted := memo.get("a-old")
	assert.False(t, staleAdmitted, "a superseded encoding is not admitted")
	newest, ok := memo.get("a-new")
	require.True(t, ok)
	assert.Equal(t, "a-new", newest.Name())
	_, ok = memo.get("b-one")
	assert.True(t, ok)
	require.Len(t, provider.segments, 1, "the two segments are replaced by one compacted segment")
	for _, segment := range provider.segments {
		assert.Equal(t, map[string]string{"example.com/a": "a-new", "example.com/b": "b-one"}, segment.Entry.ModulePackageKeys)
	}
	assert.Equal(t, int64(1), counters.segmentsCompacted.Load())
}

func TestTypeStore_CompactionKeepsTheSegmentItWroteOverAnExistingOne(t *testing.T) {
	t.Parallel()

	provider := &fakeSegmentProvider{segments: map[string]TypeStoreSegment{}}
	sameName := moduleSegment("store", "saved-example.com/a,example.com/b", 1, map[string]string{"example.com/a": "a-old", "example.com/b": "b-one"})
	newer := moduleSegment("store", "newer", 2, map[string]string{"example.com/a": "a-new"})
	provider.segments[sameName.Name] = sameName
	provider.segments[newer.Name] = newer
	store := newTypeStore(&typeLayerCounters{}, newModuleEncodeMemo(16))
	store.provider = provider

	loadPersistedStore(t, store, "store")

	require.Equal(t, []string{sameName.Name}, slices.Sorted(maps.Keys(provider.segments)),
		"the compacted segment replaced the one of the same name and is not deleted with the superseded ones")
	assert.Equal(t, map[string]string{"example.com/a": "a-new", "example.com/b": "b-one"}, provider.segments[sameName.Name].Entry.ModulePackageKeys)
}

func TestTypeStore_OrdersSegmentsSavedAtTheSameTimeByName(t *testing.T) {
	t.Parallel()

	provider := &fakeSegmentProvider{segments: map[string]TypeStoreSegment{}}
	first := moduleSegment("store", "b-segment", 5, map[string]string{"example.com/a": "a-from-b"})
	second := moduleSegment("store", "a-segment", 5, map[string]string{"example.com/a": "a-from-a"})
	provider.segments[first.Name] = first
	provider.segments[second.Name] = second
	memo := newModuleEncodeMemo(16)
	store := newTypeStore(&typeLayerCounters{}, memo)
	store.provider = provider

	loadPersistedStore(t, store, "store")

	_, kept := memo.get("a-from-b")
	assert.True(t, kept, "a tie on the save time is broken by the segment name, so every process picks the same encoding")
}

func TestTypeStore_DropsSegmentsFullySupersededByOne(t *testing.T) {
	t.Parallel()

	provider := &fakeSegmentProvider{segments: map[string]TypeStoreSegment{}}
	older := moduleSegment("store", "older", 1, map[string]string{"example.com/a": "a-old"})
	newer := moduleSegment("store", "newer", 2, map[string]string{"example.com/a": "a-new", "example.com/b": "b-one"})
	provider.segments[older.Name] = older
	provider.segments[newer.Name] = newer
	store := newTypeStore(&typeLayerCounters{}, newModuleEncodeMemo(16))
	store.provider = provider

	loadPersistedStore(t, store, "store")

	assert.Equal(t, 0, provider.saves, "nothing is rewritten when one segment already holds every survivor")
	assert.Equal(t, []string{"store/newer"}, slices.Sorted(maps.Keys(provider.segments)))
}

func TestTypeStore_LeavesDisjointModuleSegments(t *testing.T) {
	t.Parallel()

	provider := &fakeSegmentProvider{segments: map[string]TypeStoreSegment{}}
	first := moduleSegment("store", "first", 1, map[string]string{"example.com/a": "a-one"})
	second := moduleSegment("store", "second", 2, map[string]string{"example.com/b": "b-one"})
	provider.segments[first.Name] = first
	provider.segments[second.Name] = second
	store := newTypeStore(&typeLayerCounters{}, newModuleEncodeMemo(16))
	store.provider = provider

	loadPersistedStore(t, store, "store")

	assert.Len(t, provider.segments, 2)
	assert.Equal(t, 0, provider.saves)
}

func TestTypeStore_CompactionKeepsOnlyTheCompactedEncodingsResident(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	provider := &fakeSegmentProvider{segments: map[string]TypeStoreSegment{}}
	older := moduleSegment("store", "older", 1, map[string]string{"example.com/a": "a-old", "example.com/b": "b-one"})
	newer := moduleSegment("store", "newer", 2, map[string]string{"example.com/a": "a-new"})
	provider.segments[older.Name] = older
	provider.segments[newer.Name] = newer
	counters := &typeLayerCounters{}
	memo := newModuleEncodeMemo(16)
	store := newTypeStore(counters, memo)
	store.provider = provider

	loadPersistedStore(t, store, "store")

	require.Len(t, provider.readBack, 1, "the compacted segment is read back once")
	compacted := provider.segments[provider.readBack[0]]
	require.NotNil(t, compacted.Entry)
	for key, original := range map[string]*inspector_dto.Package{
		"a-new": newer.Entry.TypeData.Packages["example.com/a"],
		"b-one": older.Entry.TypeData.Packages["example.com/b"],
	} {
		resident, ok := memo.get(key)
		require.True(t, ok)
		require.NotNil(t, resident)
		residentPackage, ok := resident.Package(ctx)
		require.True(t, ok)
		assert.NotSame(t, original, residentPackage, "%s is not kept from a replaced segment", key)
	}
	assert.Equal(t, []string{provider.readBack[0]}, slices.Sorted(maps.Keys(provider.segments)))
	assert.Equal(t, int64(3), counters.segmentsLoaded.Load())
}

func TestTypeStore_CompactionNeverRemovesASegmentSavedMeanwhile(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		saved func(p *fakeSegmentProvider) TypeStoreSegment
	}{
		{
			name: "a new segment under a new name",
			saved: func(*fakeSegmentProvider) TypeStoreSegment {
				return moduleSegment("store", "elsewhere", 50, map[string]string{"example.com/c": "c-one"})
			},
		},
		{
			name: "the same packages and keys as a loaded segment, saved again",
			saved: func(*fakeSegmentProvider) TypeStoreSegment {
				return moduleSegment("store", "older", 50, map[string]string{"example.com/a": "a-old", "example.com/b": "b-one"})
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			provider := &fakeSegmentProvider{segments: map[string]TypeStoreSegment{}}
			older := moduleSegment("store", "older", 1, map[string]string{"example.com/a": "a-old", "example.com/b": "b-one"})
			newer := moduleSegment("store", "newer", 2, map[string]string{"example.com/a": "a-new"})
			provider.segments[older.Name] = older
			provider.segments[newer.Name] = newer
			concurrent := testCase.saved(provider)
			provider.duringSave = func(p *fakeSegmentProvider) {
				p.segments[concurrent.Name] = concurrent
			}
			store := newTypeStore(&typeLayerCounters{}, newModuleEncodeMemo(16))
			store.provider = provider

			loadPersistedStore(t, store, "store")

			kept, ok := provider.segments[concurrent.Name]
			require.True(t, ok, "a segment another process saved during compaction is kept")
			assert.Equal(t, concurrent.SavedAt, kept.SavedAt)
			assert.NotContains(t, provider.segments, newer.Name)
		})
	}
}

func TestTypeStore_CompactionDropsPackagesNoLongerInTheModule(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name         string
		segments     []TypeStoreSegment
		modulePaths  []string
		wantSegments []map[string]string
		wantMemo     []string
	}{
		{
			name: "a compaction leaves out a removed package",
			segments: []TypeStoreSegment{
				moduleSegment("store", "older", 1, map[string]string{"example.com/a": "a-old", "example.com/b": "b-one", "example.com/gone": "gone-one"}),
				moduleSegment("store", "newer", 2, map[string]string{"example.com/a": "a-new"}),
			},
			modulePaths:  []string{"example.com/a", "example.com/b"},
			wantSegments: []map[string]string{{"example.com/a": "a-new", "example.com/b": "b-one"}},
			wantMemo:     []string{"a-new", "b-one"},
		},
		{
			name: "a segment holding every survivor and a removed package is rewritten",
			segments: []TypeStoreSegment{
				moduleSegment("store", "older", 1, map[string]string{"example.com/a": "a-old"}),
				moduleSegment("store", "newer", 2, map[string]string{"example.com/a": "a-new", "example.com/gone": "gone-one"}),
			},
			modulePaths:  []string{"example.com/a"},
			wantSegments: []map[string]string{{"example.com/a": "a-new"}},
			wantMemo:     []string{"a-new"},
		},
		{
			name: "a removed package alone does not rewrite the store",
			segments: []TypeStoreSegment{
				moduleSegment("store", "first", 1, map[string]string{"example.com/a": "a-one"}),
				moduleSegment("store", "second", 2, map[string]string{"example.com/gone": "gone-one"}),
			},
			modulePaths:  []string{"example.com/a"},
			wantSegments: []map[string]string{{"example.com/a": "a-one"}, {"example.com/gone": "gone-one"}},
			wantMemo:     []string{"a-one", "gone-one"},
		},
		{
			name: "an unknown package set keeps every package",
			segments: []TypeStoreSegment{
				moduleSegment("store", "older", 1, map[string]string{"example.com/a": "a-old", "example.com/gone": "gone-one"}),
				moduleSegment("store", "newer", 2, map[string]string{"example.com/a": "a-new"}),
			},
			modulePaths:  nil,
			wantSegments: []map[string]string{{"example.com/a": "a-new", "example.com/gone": "gone-one"}},
			wantMemo:     []string{"a-new", "gone-one"},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			provider := &fakeSegmentProvider{segments: map[string]TypeStoreSegment{}}
			for _, segment := range testCase.segments {
				provider.segments[segment.Name] = segment
			}
			memo := newModuleEncodeMemo(16)
			store := newTypeStore(&typeLayerCounters{}, memo)
			store.provider = provider

			loadPersistedStore(t, store, "store", testCase.modulePaths...)

			var segments []map[string]string
			for _, name := range slices.Sorted(maps.Keys(provider.segments)) {
				segments = append(segments, provider.segments[name].Entry.ModulePackageKeys)
			}
			assert.ElementsMatch(t, testCase.wantSegments, segments)
			assert.ElementsMatch(t, testCase.wantMemo, slices.Collect(maps.Keys(memo.entries)))
		})
	}
}

func TestTypeStore_AdmitsEncodedSegmentsWithoutMaterialisingThem(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	encoded := &fakeEncodedPackage{name: "fake", materialise: func() *inspector_dto.Package {
		return &inspector_dto.Package{Path: "example.com/fake", Name: "fake"}
	}}
	segment := TypeStoreSegment{
		Entry:    &inspector_dto.TypeCacheEntry{StoreKey: "store", EncoderVersion: encoderVersion},
		Packages: []EncodedPackage{encoded},
		Name:     "store/lazy",
	}
	provider := &fakeSegmentProvider{segments: map[string]TypeStoreSegment{segment.Name: segment}}
	store := newTypeStore(&typeLayerCounters{}, newModuleEncodeMemo(16))
	store.provider = provider

	loadPersistedStore(t, store, "store")

	assert.Zero(t, encoded.materialiseCalls.Load(), "admission does not materialise an encoded segment")
	found, missing := store.lookup("store", []string{"example.com/fake"})
	require.Empty(t, missing)
	require.NotNil(t, found["example.com/fake"])
	assert.False(t, found["example.com/fake"].isMaterialised())
	pkg, ok := found["example.com/fake"].Package(ctx)
	require.True(t, ok)
	assert.Equal(t, "fake", pkg.Name)
	assert.Equal(t, int64(1), encoded.materialiseCalls.Load())

	wrongStore := segment
	wrongStore.Entry = &inspector_dto.TypeCacheEntry{StoreKey: "other", EncoderVersion: encoderVersion}
	_, err := admitStoreSegment(wrongStore, "store")
	require.ErrorIs(t, err, errStoreSegmentStoreKey)
	empty := TypeStoreSegment{Entry: &inspector_dto.TypeCacheEntry{StoreKey: "store", EncoderVersion: encoderVersion}}
	_, err = admitStoreSegment(empty, "store")
	require.ErrorIs(t, err, errCacheEntryEmpty)
}
