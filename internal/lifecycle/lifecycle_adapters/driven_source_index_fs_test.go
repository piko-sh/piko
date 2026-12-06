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

package lifecycle_adapters

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/lifecycle/lifecycle_dto"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
)

type fakeEventWatcher struct {
	events chan lifecycle_dto.FileEvent
	closed bool
}

func (w *fakeEventWatcher) Watch(context.Context, []string, []string) (<-chan lifecycle_dto.FileEvent, error) {
	return w.events, nil
}

func (*fakeEventWatcher) UpdateWatchedFiles(context.Context, []string) error { return nil }

func (w *fakeEventWatcher) Close() error {
	w.closed = true
	return nil
}

type recordingIndex struct {
	sources          sourceset_domain.ProjectSources
	covers           func(string) bool
	log              []string
	running          chan struct{}
	mu               sync.Mutex
	reportsAdditions bool
}

func (r *recordingIndex) SetCoverage(covers func(string) bool, reportsAdditions bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.covers = covers
	r.reportsAdditions = reportsAdditions
}

func (r *recordingIndex) FileChanged(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = append(r.log, "changed "+path)
}

func (r *recordingIndex) FileAddedOrRemoved(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = append(r.log, "structural "+path)
}

func (r *recordingIndex) Sources(string) (sourceset_domain.ProjectSources, error) {
	return r.sources, nil
}

func (r *recordingIndex) Run(ctx context.Context, _ time.Duration) {
	close(r.running)
	<-ctx.Done()
}

func (r *recordingIndex) entries() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.log...)
}

func TestSourceIndexingWatcher_RecordsBeforeForwarding(t *testing.T) {
	inner := &fakeEventWatcher{events: make(chan lifecycle_dto.FileEvent), closed: false}
	index := &recordingIndex{sources: sourceset_domain.ProjectSources{}, covers: nil, log: nil, running: make(chan struct{}), mu: sync.Mutex{}, reportsAdditions: true}
	watcher := NewSourceIndexingWatcher(inner, index, time.Minute)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(errors.New("test finished"))

	forwarded, err := watcher.Watch(ctx, []string{"/project"}, nil)
	require.NoError(t, err)
	<-index.running

	inputs := []lifecycle_dto.FileEvent{
		{Path: "/project/pages/index.pk", Type: lifecycle_dto.FileEventTypeWrite},
		{Path: "/project/pages/new.pk", Type: lifecycle_dto.FileEventTypeCreate},
		{Path: "/project/pages/old.pk", Type: lifecycle_dto.FileEventTypeRemove},
		{Path: "/project/pages/moved.pk", Type: lifecycle_dto.FileEventTypeRename},
	}
	for _, input := range inputs {
		inner.events <- input
		assert.Equal(t, input, <-forwarded)
	}

	assert.Equal(t, []string{
		"changed /project/pages/index.pk",
		"structural /project/pages/new.pk",
		"structural /project/pages/old.pk",
		"structural /project/pages/moved.pk",
	}, index.entries())
}

func TestSourceIndexingWatcher_ClosesWhenTheInnerChannelCloses(t *testing.T) {
	inner := &fakeEventWatcher{events: make(chan lifecycle_dto.FileEvent), closed: false}
	index := &recordingIndex{sources: sourceset_domain.ProjectSources{}, covers: nil, log: nil, running: make(chan struct{}), mu: sync.Mutex{}, reportsAdditions: true}
	watcher := NewSourceIndexingWatcher(inner, index, time.Minute)
	ctx, cancel := context.WithCancelCause(t.Context())

	forwarded, err := watcher.Watch(ctx, nil, nil)
	require.NoError(t, err)
	close(inner.events)
	_, open := <-forwarded
	cancel(errors.New("test finished"))

	assert.False(t, open)
	require.NoError(t, watcher.Close())
	assert.True(t, inner.closed)
}

func TestSourceIndexingWatcher_DeclaresTheWatchedDirectoriesAsCoverage(t *testing.T) {
	inner := &fakeEventWatcher{events: make(chan lifecycle_dto.FileEvent), closed: false}
	index := &recordingIndex{sources: sourceset_domain.ProjectSources{}, covers: nil, log: nil, running: make(chan struct{}), mu: sync.Mutex{}, reportsAdditions: true}
	watcher := NewSourceIndexingWatcher(inner, index, time.Minute)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(errors.New("test finished"))

	_, err := watcher.Watch(ctx, []string{"/project/pages", "/project/internal"}, []string{"/project"})
	require.NoError(t, err)
	<-index.running

	index.mu.Lock()
	covers, reportsAdditions := index.covers, index.reportsAdditions
	index.mu.Unlock()
	assert.True(t, reportsAdditions)
	assert.True(t, covers("/project/pages/index.pk"))
	assert.True(t, covers("/project/internal/db/db.go"))
	assert.True(t, covers("/project/main.go"))
	assert.False(t, covers("/project/models/user.go"))
	assert.False(t, covers("/project/pagesextra/x.pk"))
}

type watchedRootsWatcher struct {
	base      *fakeEventWatcher
	recursive []string
}

func (w *watchedRootsWatcher) Watch(ctx context.Context, recursiveDirs, nonRecursiveDirs []string) (<-chan lifecycle_dto.FileEvent, error) {
	w.recursive = recursiveDirs
	return w.base.Watch(ctx, recursiveDirs, nonRecursiveDirs)
}

func (w *watchedRootsWatcher) UpdateWatchedFiles(ctx context.Context, files []string) error {
	return w.base.UpdateWatchedFiles(ctx, files)
}

func (w *watchedRootsWatcher) Close() error { return w.base.Close() }

func TestSourceIndexingWatcher_WatchesEveryIndexedSourceDirectory(t *testing.T) {
	inner := &watchedRootsWatcher{base: &fakeEventWatcher{events: make(chan lifecycle_dto.FileEvent), closed: false}, recursive: nil}
	index := &recordingIndex{
		sources: sourceset_domain.ProjectSources{
			GoFiles: []string{"main.go", "models/user.go", "internal/db/db.go"},
			PKFiles: []string{"pages/index.pk"},
		},
		covers: nil, log: nil, running: make(chan struct{}), mu: sync.Mutex{}, reportsAdditions: false,
	}
	watcher := NewSourceIndexingWatcher(inner, index, time.Minute)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(errors.New("test finished"))

	forwarded, err := watcher.Watch(ctx, []string{"/project/pages", "/project/internal"}, []string{"/project", "/project/vendor"})
	require.NoError(t, err)
	<-index.running

	assert.ElementsMatch(t, []string{"/project/pages", "/project/internal", "/project/models"}, inner.recursive)
	index.mu.Lock()
	assert.True(t, index.reportsAdditions, "every indexed source is watched, so walks need not repeat")
	assert.True(t, index.covers("/project/models/user.go"))
	index.mu.Unlock()

	inner.base.events <- lifecycle_dto.FileEvent{Path: "/project/reports", Type: lifecycle_dto.FileEventTypeCreate}
	<-forwarded

	index.mu.Lock()
	defer index.mu.Unlock()
	assert.False(t, index.reportsAdditions, "a new top-level directory is not watched, so walks resume")
}

func TestSourceIndexingWatcher_CloseStopsTheWatcherGoroutines(t *testing.T) {
	inner := &fakeEventWatcher{events: make(chan lifecycle_dto.FileEvent), closed: false}
	index := &recordingIndex{sources: sourceset_domain.ProjectSources{}, covers: nil, log: nil, running: make(chan struct{}), mu: sync.Mutex{}, reportsAdditions: true}
	watcher := NewSourceIndexingWatcher(inner, index, time.Minute)

	forwarded, err := watcher.Watch(t.Context(), []string{"/project"}, nil)
	require.NoError(t, err)
	<-index.running

	require.NoError(t, watcher.Close())

	assert.True(t, inner.closed)
	select {
	case _, open := <-forwarded:
		assert.False(t, open)
	default:
		require.FailNow(t, "the forwarded channel is still open after Close returned")
	}
	require.NoError(t, watcher.Close())
}

func TestSourceIndexingWatcher_RefusesASecondWatch(t *testing.T) {
	inner := &fakeEventWatcher{events: make(chan lifecycle_dto.FileEvent), closed: false}
	index := &recordingIndex{sources: sourceset_domain.ProjectSources{}, covers: nil, log: nil, running: make(chan struct{}), mu: sync.Mutex{}, reportsAdditions: true}
	watcher := NewSourceIndexingWatcher(inner, index, time.Minute)
	t.Cleanup(func() { _ = watcher.Close() })

	_, err := watcher.Watch(t.Context(), []string{"/project"}, nil)
	require.NoError(t, err)
	<-index.running

	second, err := watcher.Watch(t.Context(), []string{"/project"}, nil)

	require.ErrorIs(t, err, errSourceIndexingWatcherStarted)
	assert.Nil(t, second)
}

func TestSourceIndexingWatcher_RefusesWatchAfterClose(t *testing.T) {
	inner := &fakeEventWatcher{events: make(chan lifecycle_dto.FileEvent), closed: false}
	index := &recordingIndex{sources: sourceset_domain.ProjectSources{}, covers: nil, log: nil, running: make(chan struct{}), mu: sync.Mutex{}, reportsAdditions: true}
	watcher := NewSourceIndexingWatcher(inner, index, time.Minute)
	require.NoError(t, watcher.Close())

	forwarded, err := watcher.Watch(t.Context(), []string{"/project"}, nil)

	require.ErrorIs(t, err, errWatcherClosed)
	assert.Nil(t, forwarded)
}

type fakeFlatEventWatcher struct {
	fakeEventWatcher
	flat []string
	mu   sync.Mutex
}

func (w *fakeFlatEventWatcher) WatchDirectoriesFlat(_ context.Context, directories []string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.flat = append(w.flat, directories...)
	return nil
}

func (w *fakeFlatEventWatcher) WatchesDirectory(directory string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Contains(w.flat, directory)
}

func TestSourceIndexingWatcher_IndexesReplacementChangesWithoutForwardingThem(t *testing.T) {
	inner := &fakeFlatEventWatcher{fakeEventWatcher: fakeEventWatcher{events: make(chan lifecycle_dto.FileEvent), closed: false}, flat: nil, mu: sync.Mutex{}}
	index := &recordingIndex{sources: sourceset_domain.ProjectSources{}, covers: nil, log: nil, running: make(chan struct{}), mu: sync.Mutex{}, reportsAdditions: true}
	closure := NewReplaceClosureWatch(0)
	watcher := NewSourceIndexingWatcher(inner, index, time.Minute, WithReplaceClosureWatch(closure))
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(errors.New("test finished"))

	forwarded, err := watcher.Watch(ctx, []string{"/project"}, nil)
	require.NoError(t, err)
	<-index.running
	closure.WatchReplaceDirectories(ctx, []string{"/library/wdk"})

	inner.events <- lifecycle_dto.FileEvent{Path: "/library/wdk/facade.go", Type: lifecycle_dto.FileEventTypeWrite}
	projectEvent := lifecycle_dto.FileEvent{Path: "/project/pages/index.pk", Type: lifecycle_dto.FileEventTypeWrite}
	inner.events <- projectEvent

	assert.Equal(t, projectEvent, <-forwarded, "the replacement change reaches the index only")
	assert.Equal(t, []string{
		"changed /library/wdk/facade.go",
		"changed /project/pages/index.pk",
	}, index.entries())
}
