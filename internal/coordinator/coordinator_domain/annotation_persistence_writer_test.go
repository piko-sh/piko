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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/wdk/clock"
)

type gatedEntryStore struct {
	*memoryEntryStore
	entered chan string
	release chan struct{}
}

func newGatedEntryStore() *gatedEntryStore {
	return &gatedEntryStore{memoryEntryStore: newMemoryEntryStore(), entered: make(chan string, 16), release: make(chan struct{})}
}

func (s *gatedEntryStore) Store(ctx context.Context, key string, entry *PersistedAnnotationEntry) error {
	s.entered <- key
	<-s.release
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.memoryEntryStore.Store(ctx, key, entry)
}

func persistBatch(keys ...string) map[string]*entryResult {
	batch := make(map[string]*entryResult, len(keys))
	for _, key := range keys {
		batch[key] = &entryResult{result: &annotator_dto.AnnotationResult{AnnotatedAST: &ast_domain.TemplateAST{}}}
	}
	return batch
}

func startedWriter(t *testing.T, ctx context.Context, store AnnotationEntryStorePort) (*annotationPersistWriter, *AnnotationPersistence) {
	t.Helper()
	persistence, err := PersistAnnotations(store)
	require.NoError(t, err)
	writer := newAnnotationPersistWriter(persistence)
	writer.start(ctx)
	t.Cleanup(func() { writer.close(time.After(time.Minute)) })
	return writer, persistence
}

func TestAnnotationPersistWriter_WritesOnTheCallerUntilStarted(t *testing.T) {
	t.Parallel()
	store := newMemoryEntryStore()
	persistence, err := PersistAnnotations(store)
	require.NoError(t, err)
	writer := newAnnotationPersistWriter(persistence)

	writer.enqueue(t.Context(), persistBatch("0a", "0b"))

	_, stores, _ := store.counts()
	assert.Equal(t, 2, stores)
	assert.True(t, writer.close(time.After(time.Minute)))
}

func TestAnnotationPersistWriter_NeverWritesWithoutAStore(t *testing.T) {
	t.Parallel()
	writer := newAnnotationPersistWriter(NoPersistedAnnotations())
	writer.start(t.Context())

	writer.enqueue(t.Context(), persistBatch("0a"))

	assert.True(t, writer.close(time.After(time.Minute)))
	assert.Equal(t, AnnotationPersistenceStats{}, NoPersistedAnnotations().Stats())
}

func TestAnnotationPersistWriter_EnqueueDoesNotWaitForTheStore(t *testing.T) {
	t.Parallel()
	store := newGatedEntryStore()
	writer, persistence := startedWriter(t, t.Context(), store)

	writer.enqueue(t.Context(), persistBatch("0a"))
	assert.Equal(t, "0a", <-store.entered)
	close(store.release)

	require.True(t, writer.close(time.After(time.Minute)))
	assert.Equal(t, uint64(1), persistence.Stats().Stored)
}

func TestAnnotationPersistWriter_ShutdownDrainsDespiteACancelledContext(t *testing.T) {
	t.Parallel()
	store := newGatedEntryStore()
	ctx, cancel := context.WithCancelCause(t.Context())
	writer, persistence := startedWriter(t, ctx, store)

	writer.enqueue(ctx, persistBatch("0a"))
	writer.enqueue(ctx, persistBatch("0b"))
	cancel(errors.New("the build that started the coordinator ended"))
	close(store.release)

	require.True(t, writer.close(time.After(time.Minute)))
	assert.Equal(t, uint64(2), persistence.Stats().Stored)
	assert.Zero(t, persistence.Stats().StoreFailed)
}

func TestAnnotationPersistWriter_DropsABatchWhenTheQueueIsFull(t *testing.T) {
	t.Parallel()
	store := newGatedEntryStore()
	writer, persistence := startedWriter(t, t.Context(), store)

	writer.enqueue(t.Context(), persistBatch("00"))
	<-store.entered
	for index := range annotationPersistQueueCapacity + 1 {
		writer.enqueue(t.Context(), persistBatch(string(rune('a'+index))+"0"))
	}

	assert.Equal(t, uint64(1), persistence.Stats().Dropped)
	close(store.release)
	require.True(t, writer.close(time.After(time.Minute)))
	assert.Equal(t, uint64(annotationPersistQueueCapacity+1), persistence.Stats().Stored)
}

func TestAnnotationPersistWriter_DropsBatchesAfterClose(t *testing.T) {
	t.Parallel()
	store := newMemoryEntryStore()
	writer, persistence := startedWriter(t, t.Context(), store)
	require.True(t, writer.close(time.After(time.Minute)))

	writer.enqueue(t.Context(), persistBatch("0a"))

	assert.Equal(t, uint64(1), persistence.Stats().Dropped)
	assert.Zero(t, persistence.Stats().Stored)
}

func TestAnnotationPersistWriter_CloseGivesUpAtTheDeadline(t *testing.T) {
	t.Parallel()
	store := newGatedEntryStore()
	writer, _ := startedWriter(t, t.Context(), store)
	writer.enqueue(t.Context(), persistBatch("0a"))
	<-store.entered
	deadline := make(chan time.Time)

	closed := make(chan bool, 1)
	go func() { closed <- writer.close(deadline) }()
	close(deadline)

	assert.False(t, <-closed, "a stuck store does not hold shutdown past the deadline")
	close(store.release)
}

func TestStoreEntryResults_PersistsOffTheBuildPath(t *testing.T) {
	t.Parallel()
	store := newGatedEntryStore()
	persistence, err := PersistAnnotations(store)
	require.NoError(t, err)
	service := newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(), nil, nil,
		applyCoordinatorOptions(WithAnnotationPersistence(persistence)))
	service.persistWriter.start(t.Context())
	t.Cleanup(func() { service.persistWriter.close(time.After(time.Minute)) })
	collector := newEntryResultCollector(nil)
	collector.deliver(&annotator_dto.AnnotatedComponentEvent{HashedName: "page_a"})
	result := &annotator_dto.ProjectAnnotationResult{ComponentResults: map[string]*annotator_dto.AnnotationResult{
		"page_a": {AnnotatedAST: &ast_domain.TemplateAST{}},
	}}

	stored := make(chan struct{})
	go func() {
		service.storeEntryResults(t.Context(), entryKeySet{keys: map[string]string{"page_a": "0a"}, durable: true}, collector, result, nil, 0, nil)
		close(stored)
	}()
	assert.Eventually(t, func() bool {
		select {
		case <-stored:
			return true
		default:
			return false
		}
	}, 5*time.Second, time.Millisecond, "the build stores its entries without waiting for the entry store")
	assert.True(t, service.entryResults.contains("0a"))

	close(store.release)
	<-stored
	require.True(t, service.persistWriter.close(time.After(time.Minute)))
	assert.Equal(t, uint64(1), persistence.Stats().Stored)
}

func TestShutdown_OneDeadlineEndsBothWaitsAndCancelsThePersistWriter(t *testing.T) {
	t.Parallel()

	mockClock := clock.NewMockClock(time.Unix(0, 0))
	store := newGatedEntryStore()
	persistence, err := PersistAnnotations(store)
	require.NoError(t, err)
	service := newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(),
		&mockFSReader{Files: map[string][]byte{}}, &resolver_domain.MockResolver{},
		applyCoordinatorOptions(withClock(mockClock), WithAnnotationPersistence(persistence), WithShutdownTimeout(time.Minute)))
	service.persistWriter.start(t.Context())
	service.persistWriter.enqueue(t.Context(), persistBatch("0a"))
	<-store.entered

	baseline := mockClock.TimerCount()
	stopped := make(chan struct{})
	go func() {
		service.Shutdown(t.Context())
		close(stopped)
	}()
	require.True(t, mockClock.AwaitTimerSetup(baseline, 10*time.Second))
	mockClock.Advance(time.Minute)

	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		require.Fail(t, "Shutdown did not end at its deadline")
	}
	assert.Equal(t, baseline+1, mockClock.TimerCount(), "one timer bounds both waits")
	close(store.release)
	require.Eventually(t, func() bool { return persistence.Stats().StoreFailed == 1 }, 10*time.Second, time.Millisecond,
		"the write still running at the deadline is cancelled")
}
