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
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

type memoryEntryStore struct {
	entries   map[string]*PersistedAnnotationEntry
	loadErr   error
	loads     int
	factLoads int
	stores    int
	mu        sync.Mutex
}

func newMemoryEntryStore() *memoryEntryStore {
	return &memoryEntryStore{entries: make(map[string]*PersistedAnnotationEntry)}
}

func (s *memoryEntryStore) Load(_ context.Context, key string) (*PersistedAnnotationEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads++
	if s.loadErr != nil {
		return nil, s.loadErr
	}
	entry, ok := s.entries[key]
	if !ok {
		return nil, ErrAnnotationEntryNotFound
	}
	return entry, nil
}

func (s *memoryEntryStore) LoadFacts(ctx context.Context, key string) (*PersistedAnnotationEntry, error) {
	entry, err := s.Load(ctx, key)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.loads--
	s.factLoads++
	s.mu.Unlock()
	facts := *entry.Result
	facts.AnnotatedAST = nil
	facts.UniqueInvocations = nil
	facts.TreeReleased = true
	return &PersistedAnnotationEntry{
		Result:              &facts,
		StyleDigests:        entry.StyleDigests,
		AssetIdentities:     entry.AssetIdentities,
		ShortScopeID:        entry.ShortScopeID,
		ClosureFingerprint:  entry.ClosureFingerprint,
		Diagnostics:         entry.Diagnostics,
		PureRenderSummary:   entry.PureRenderSummary,
		RenderPurity:        entry.RenderPurity,
		ClientRuntimeActive: entry.ClientRuntimeActive,
	}, nil
}

func (s *memoryEntryStore) Store(_ context.Context, key string, entry *PersistedAnnotationEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stores++
	s.entries[key] = entry
	return nil
}

func (s *memoryEntryStore) counts() (int, int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loads, s.stores, len(s.entries)
}

func (h *entryReuseHarness) newProcess(t *testing.T, store AnnotationEntryStorePort) (*coordinatorService, *AnnotationPersistence) {
	t.Helper()
	persistence, err := PersistAnnotations(store)
	require.NoError(t, err)
	service := newCoordinatorService(h.annotator, newMockCache(), newMockIntrospectionCache(), h.reader, h.resolver,
		applyCoordinatorOptions(WithAnnotationPersistence(persistence)))
	return service, persistence
}

func TestAnnotationPersistence_FreshProcessAnnotatesNoUnchangedEntry(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newEntryReuseHarness(t)
	store := newMemoryEntryStore()

	first, firstPersistence := harness.newProcess(t, store)
	_, cold := harness.build(t, first)
	require.Equal(t, 3, cold)
	assert.Equal(t, uint64(3), firstPersistence.Stats().Stored)

	second, secondPersistence := harness.newProcess(t, store)
	composed, warm := harness.build(t, second)

	assert.Zero(t, warm, "a fresh process annotates no unchanged entry")
	assert.Equal(t, AnnotationPersistenceStats{Loaded: 3}, secondPersistence.Stats())
	assertEquivalentToColdBuild(t, harness, composed)
}

func TestAnnotationPersistence_TemplateEditReannotatesTheEntryAndItsImporters(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newEntryReuseHarness(t)
	store := newMemoryEntryStore()
	first, _ := harness.newProcess(t, store)
	_, cold := harness.build(t, first)
	require.Equal(t, 3, cold)

	harness.reader.edit(t, filepath.Join(harness.baseDir, "about.pk"), "<p>This is the about page.</p>", "<p>Edited about page.</p>")
	afterPageEdit, _ := harness.newProcess(t, store)
	composed, annotated := harness.build(t, afterPageEdit)
	assert.Equal(t, 1, annotated, "a page edit re-annotates only that page")
	assertEquivalentToColdBuild(t, harness, composed)

	harness.reader.edit(t, filepath.Join(harness.baseDir, "partials", "header.pk"), "<strong>{{ props.Title }}</strong>", "<em>{{ props.Title }}</em>")
	afterPartialEdit, _ := harness.newProcess(t, store)
	composed, annotated = harness.build(t, afterPartialEdit)
	assert.Equal(t, 3, annotated, "a partial edit re-annotates the partial and every importer")
	assertEquivalentToColdBuild(t, harness, composed)
}

func TestAnnotationPersistence_GoSurfaceEditInvalidatesThroughTheEntryKey(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newGoPackageReuseHarness(t)
	store := newMemoryEntryStore()
	models := filepath.Join(harness.baseDir, "models", "models.go")
	first, _ := harness.newProcess(t, store)
	_, cold := harness.build(t, first)
	require.Equal(t, 3, cold)

	harness.reader.edit(t, models, "\tEmail string\n", "\tEmail string\n\tPhone string\n")
	afterSurfaceEdit, _ := harness.newProcess(t, store)
	composed, annotated := harness.build(t, afterSurfaceEdit)
	assert.Equal(t, 3, annotated, "a Go surface edit changes every entry key")
	assertEquivalentToColdBuild(t, harness, composed)

	harness.reader.edit(t, models, `return "Hello, " + p.Name`, `return "Hi, " + p.Name`)
	afterBodyEdit, _ := harness.newProcess(t, store)
	composed, annotated = harness.build(t, afterBodyEdit)
	assert.Zero(t, annotated, "a body edit keeps every entry key")
	assertEquivalentToColdBuild(t, harness, composed)
}

func TestAnnotationPersistence_InvalidEntriesAreMisses(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newEntryReuseHarness(t)
	store := newMemoryEntryStore()
	first, _ := harness.newProcess(t, store)
	_, _ = harness.build(t, first)

	store.loadErr = errors.New("checksum mismatch")
	second, persistence := harness.newProcess(t, store)
	composed, annotated := harness.build(t, second)

	assert.Equal(t, 3, annotated)
	assert.Equal(t, uint64(3), persistence.Stats().Rejected)
	assertEquivalentToColdBuild(t, harness, composed)
}

func TestAnnotationPersistence_UnusableEntriesAreRejected(t *testing.T) {
	t.Parallel()
	store := newMemoryEntryStore()
	store.entries["0a"] = &PersistedAnnotationEntry{Result: &annotator_dto.AnnotationResult{}}
	persistence, err := PersistAnnotations(store)
	require.NoError(t, err)

	_, hit := persistence.load(t.Context(), "0a", store.Load)

	assert.False(t, hit)
	assert.Equal(t, uint64(1), persistence.Stats().Rejected)
}

func TestAnnotationPersistence_AStorePanicLosesOnlyThatEntry(t *testing.T) {
	t.Parallel()
	persistence, err := PersistAnnotations(panickingEntryStore{})
	require.NoError(t, err)

	loaded := persistence.loadAll(t.Context(), []string{"0a", "0b"}, nil)
	persistence.persistAll(t.Context(), map[string]*entryResult{"0a": {}, "0b": {}})

	assert.Empty(t, loaded)
	stats := persistence.Stats()
	assert.Equal(t, uint64(2), stats.Rejected)
	assert.Equal(t, uint64(2), stats.StoreFailed)
	assert.Zero(t, stats.Stored)
}

func TestAnnotationPersistence_StoreFailuresAreCounted(t *testing.T) {
	t.Parallel()
	persistence, err := PersistAnnotations(failingEntryStore{})
	require.NoError(t, err)

	persistence.persist(t.Context(), "0a", &entryResult{})
	persistence.persist(t.Context(), "0b", &entryResult{})

	assert.Equal(t, uint64(2), persistence.Stats().StoreFailed)
}

type panickingEntryStore struct{}

func (panickingEntryStore) Load(context.Context, string) (*PersistedAnnotationEntry, error) {
	panic("load")
}

func (panickingEntryStore) LoadFacts(context.Context, string) (*PersistedAnnotationEntry, error) {
	panic("load facts")
}

func (panickingEntryStore) Store(context.Context, string, *PersistedAnnotationEntry) error {
	panic("store")
}

type failingEntryStore struct{}

var (
	errTestStoreFailed = errors.New("store failed")
)

func (failingEntryStore) Load(context.Context, string) (*PersistedAnnotationEntry, error) {
	return nil, ErrAnnotationEntryNotFound
}

func (failingEntryStore) LoadFacts(context.Context, string) (*PersistedAnnotationEntry, error) {
	return nil, ErrAnnotationEntryNotFound
}

func (failingEntryStore) Store(context.Context, string, *PersistedAnnotationEntry) error {
	return errTestStoreFailed
}

func TestAnnotationPersistence_NoPersistedAnnotationsNeverTouchesAStore(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newEntryReuseHarness(t)
	service := harness.newCoordinator()

	_, annotated := harness.build(t, service)
	_, again := harness.build(t, harness.newCoordinator())

	assert.Equal(t, 3, annotated)
	assert.Equal(t, 3, again, "without persistence a fresh coordinator annotates everything")
	assert.False(t, service.annotationPersistence.Persists())
	assert.Equal(t, AnnotationPersistenceStats{}, service.annotationPersistence.Stats())
}

func TestAnnotationPersistence_OnlyDurableKeysReachTheStore(t *testing.T) {
	t.Parallel()
	store := newMemoryEntryStore()
	persistence, err := PersistAnnotations(store)
	require.NoError(t, err)
	service := newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(), nil, nil,
		applyCoordinatorOptions(WithAnnotationPersistence(persistence)))
	collector := newEntryResultCollector(nil)
	collector.deliver(&annotator_dto.AnnotatedComponentEvent{HashedName: "page_a"})
	result := &annotator_dto.ProjectAnnotationResult{ComponentResults: map[string]*annotator_dto.AnnotationResult{
		"page_a": {AnnotatedAST: &ast_domain.TemplateAST{}},
	}}

	service.storeEntryResults(t.Context(), entryKeySet{keys: map[string]string{"page_a": "0a"}, durable: false}, collector, result, nil, 0, nil)
	service.entryResults.clear()
	plan := service.planEntries(t.Context(), nil, newEntryResultCollector(nil),
		entryKeySet{keys: map[string]string{"page_a": "0a"}, durable: false}, entryKeyModule("page_a"), nil, nil)
	loads, stores, _ := store.counts()

	assert.Empty(t, plan.reused)
	assert.Zero(t, loads)
	assert.Zero(t, stores)

	service.storeEntryResults(t.Context(), entryKeySet{keys: map[string]string{"page_a": "0a"}, durable: true}, collector, result, nil, 0, nil)
	_, stores, persisted := store.counts()
	assert.Equal(t, 1, stores)
	assert.Equal(t, 1, persisted)

	service.entryResults.clear()
	plan = service.planEntries(t.Context(), nil, newEntryResultCollector(nil),
		entryKeySet{keys: map[string]string{"page_a": "0a"}, durable: true}, entryKeyModule("page_a"), nil, nil)
	loads, _, _ = store.counts()
	assert.Contains(t, plan.reused, "page_a", "a durable key is served from the store")
	assert.Equal(t, 1, loads)
}

func entryKeyModule(hashedNames ...string) *annotator_dto.VirtualModule {
	module := &annotator_dto.VirtualModule{ComponentsByHash: make(map[string]*annotator_dto.VirtualComponent)}
	for _, hashedName := range hashedNames {
		module.ComponentsByHash[hashedName] = &annotator_dto.VirtualComponent{}
	}
	return module
}

func TestPersistAnnotations_NeedsAStore(t *testing.T) {
	t.Parallel()
	_, err := PersistAnnotations(nil)

	require.ErrorIs(t, err, errNoAnnotationEntryStore)
	assert.False(t, NoPersistedAnnotations().Persists())
	assert.False(t, (*AnnotationPersistence)(nil).Persists())
}

func TestNewEagerEntryPersister_OnlyForUsedOnceBuildsThatPersist(t *testing.T) {
	t.Parallel()

	h := newTestHarness(t)
	defer h.service.Shutdown(t.Context())
	once := coordinator_dto.NewOneShotBuild(nil, "once").BuildRequest()
	kept := coordinator_dto.NewFullBuild(nil, "kept").BuildRequest()

	assert.Nil(t, h.service.newEagerEntryPersister(t.Context(), once, nil, nil), "nothing is persisted without annotation persistence")
	persistence, err := PersistAnnotations(newMemoryEntryStore())
	require.NoError(t, err)
	h.service.annotationPersistence = persistence
	assert.NotNil(t, h.service.newEagerEntryPersister(t.Context(), once, nil, nil))
	assert.Nil(t, h.service.newEagerEntryPersister(t.Context(), kept, nil, nil), "a kept build stores its entries once it completes")
	assert.Nil(t, h.service.newEagerEntryPersister(t.Context(), nil, nil, nil))
}

func TestAnnotationPersistence_AUsedOnceBuildLoadsEntriesWithoutKeepingThem(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		usedOnce bool
		wantKept bool
	}{
		{name: "a kept build keeps the loaded entries in memory", usedOnce: false, wantKept: true},
		{name: "a used-once build serves the loaded entries without keeping them", usedOnce: true, wantKept: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newMemoryEntryStore()
			persistence, err := PersistAnnotations(store)
			require.NoError(t, err)
			service := newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(), nil, nil,
				applyCoordinatorOptions(WithAnnotationPersistence(persistence)))
			collector := newEntryResultCollector(nil)
			collector.deliver(&annotator_dto.AnnotatedComponentEvent{HashedName: "page_a"})
			result := &annotator_dto.ProjectAnnotationResult{ComponentResults: map[string]*annotator_dto.AnnotationResult{
				"page_a": {AnnotatedAST: &ast_domain.TemplateAST{}},
			}}
			keys := entryKeySet{keys: map[string]string{"page_a": "0a"}, durable: true, usedOnce: tc.usedOnce}
			service.storeEntryResults(t.Context(), keys, collector, result, nil, 0, nil)
			service.entryResults.clear()

			plan := service.planEntries(t.Context(), nil, newEntryResultCollector(nil), keys, entryKeyModule("page_a"), nil, nil)

			assert.Contains(t, plan.reused, "page_a", "the persisted entry serves the build")
			assert.Equal(t, tc.wantKept, service.entryResults.contains("0a"))
		})
	}
}

func TestAnnotationPersistence_AUsedOnceBuildLoadsWithoutTheTreesNobodyNeeds(t *testing.T) {
	t.Parallel()

	noTree := func(string, *annotator_dto.VirtualComponent) bool { return false }
	tests := []struct {
		demand       coordinator_dto.TreeDemand
		name         string
		usedOnce     bool
		wantFactLoad bool
	}{
		{name: "a used-once build skips a tree nobody needs", usedOnce: true, demand: noTree, wantFactLoad: true},
		{name: "a used-once build without a demand decodes the tree", usedOnce: true, demand: nil, wantFactLoad: false},
		{name: "a kept build decodes the tree whatever the demand", usedOnce: false, demand: noTree, wantFactLoad: false},
		{
			name:     "a used-once build decodes a tree its consumer needs",
			usedOnce: true,
			demand:   func(string, *annotator_dto.VirtualComponent) bool { return true },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newMemoryEntryStore()
			persistence, err := PersistAnnotations(store)
			require.NoError(t, err)
			service := newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(), nil, nil,
				applyCoordinatorOptions(WithAnnotationPersistence(persistence)))
			collector := newEntryResultCollector(nil)
			collector.deliver(&annotator_dto.AnnotatedComponentEvent{HashedName: "page_a"})
			result := &annotator_dto.ProjectAnnotationResult{ComponentResults: map[string]*annotator_dto.AnnotationResult{
				"page_a": {AnnotatedAST: &ast_domain.TemplateAST{}},
			}}
			keys := entryKeySet{keys: map[string]string{"page_a": "0a"}, durable: true, usedOnce: tc.usedOnce, treeDemand: tc.demand}
			service.storeEntryResults(t.Context(), keys, collector, result, nil, 0, nil)
			service.entryResults.clear()

			plan := service.planEntries(t.Context(), nil, newEntryResultCollector(nil), keys, entryKeyModule("page_a"), nil, nil)

			require.Contains(t, plan.reused, "page_a")
			assert.Equal(t, tc.wantFactLoad, plan.reused["page_a"].result.TreeReleased)
			store.mu.Lock()
			defer store.mu.Unlock()
			assert.Equal(t, tc.wantFactLoad, store.factLoads == 1)
		})
	}
}
