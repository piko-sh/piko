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

package lsp_adapters

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/lifecycle/lifecycle_dto"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
)

type replaceTargetFixture struct {
	index     *sourceset_domain.SourceIndex
	watched   *WatchedSourceIndex
	workspace string
	library   string
}

type gatedWatcherFactory struct {
	fakeWatcherFactory
	entered chan struct{}
	release chan struct{}
}

func (f *gatedWatcherFactory) create(onOverflow func()) (lifecycle_domain.FileSystemWatcher, error) {
	f.entered <- struct{}{}
	<-f.release
	return f.fakeWatcherFactory.create(onOverflow)
}

func newReplaceTargetFixture(t *testing.T, factory WatcherFactory) *replaceTargetFixture {
	t.Helper()
	root := t.TempDir()
	workspace := filepath.Join(root, "app")
	library := filepath.Join(root, "lib")
	require.NoError(t, os.MkdirAll(filepath.Join(library, "inner"), 0o750))
	require.NoError(t, os.MkdirAll(workspace, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(library, "lib.go"), []byte("package lib\n"), 0o600))
	goMod := "module example.com/app\n\ngo 1.27.0\n\nreplace example.com/lib => ../lib\n"
	require.NoError(t, os.WriteFile(filepath.Join(workspace, "go.mod"), []byte(goMod), 0o600))
	index := sourceset_domain.NewSourceIndex(nil)
	if factory == nil {
		factory = NewFSNotifyWatcherFactory(nil)
	}
	watched := NewWatchedSourceIndex(index, factory)
	t.Cleanup(func() { require.NoError(t, watched.Close()) })
	return &replaceTargetFixture{index: index, watched: watched, workspace: workspace, library: library}
}

func (f *replaceTargetFixture) declareClientCoverage() {
	prefix := f.workspace + string(filepath.Separator)
	f.watched.SetCoverage(func(path string) bool { return strings.HasPrefix(path, prefix) }, true)
}

func TestWatchedSourceIndex_VouchesForReplaceDirectoriesOnlyOnceWatched(t *testing.T) {
	fixture := newReplaceTargetFixture(t, nil)
	fixture.declareClientCoverage()
	inner := filepath.Join(fixture.library, "inner")

	_, beforeWatch := fixture.index.RootsVersion([]string{fixture.library})
	fixture.watched.WatchModule(t.Context(), fixture.workspace)
	_, rootWatched := fixture.index.RootsVersion([]string{fixture.library})
	_, innerBeforeClosure := fixture.index.RootsVersion([]string{fixture.library, inner})
	fixture.watched.WatchReplaceDirectories(t.Context(), []string{fixture.library, inner})
	version, closureWatched := fixture.index.RootsVersion([]string{fixture.library, inner})

	assert.False(t, beforeWatch, "the client does not watch a replace target outside its workspace")
	assert.True(t, rootWatched, "watching the module watches its replace targets' roots")
	assert.False(t, innerBeforeClosure, "a package directory is vouched for only once asked for")
	require.True(t, closureWatched)

	require.NoError(t, os.WriteFile(filepath.Join(inner, "added.go"), []byte("package inner\n"), 0o600))
	require.Eventually(t, func() bool {
		changed, ok := fixture.index.RootsVersion([]string{fixture.library, inner})
		return ok && changed != version
	}, 10*time.Second, 10*time.Millisecond, "a change in a watched package directory moves the version")
}

func TestWatchedSourceIndex_DeclaresNothingBeforeTheClient(t *testing.T) {
	fixture := newReplaceTargetFixture(t, nil)

	fixture.watched.WatchModule(t.Context(), fixture.workspace)
	_, beforeClient := fixture.index.RootsVersion([]string{fixture.library})
	fixture.declareClientCoverage()
	_, afterClient := fixture.index.RootsVersion([]string{fixture.library})

	assert.False(t, beforeClient)
	assert.True(t, afterClient)
}

func TestWatchedSourceIndex_WithdrawingTheClientCoverageStopsVouching(t *testing.T) {
	fixture := newReplaceTargetFixture(t, nil)
	fixture.declareClientCoverage()
	fixture.watched.WatchModule(t.Context(), fixture.workspace)
	_, whileDeclared := fixture.index.RootsVersion([]string{fixture.library})

	fixture.watched.SetCoverage(nil, false)
	_, afterWithdrawal := fixture.index.RootsVersion([]string{fixture.library})

	assert.True(t, whileDeclared)
	assert.False(t, afterWithdrawal, "once no client reports changes the index vouches for nothing")
}

func TestWatchedSourceIndex_WatchesALargeTargetByItsClosure(t *testing.T) {
	fixture := newReplaceTargetFixture(t, nil)
	for directory := range 300 {
		require.NoError(t, os.MkdirAll(filepath.Join(fixture.library, fmt.Sprintf("d%03d", directory)), 0o750))
	}
	fixture.declareClientCoverage()
	used := filepath.Join(fixture.library, "d007")

	fixture.watched.WatchReplaceDirectories(t.Context(), []string{fixture.library, used})
	_, closureCovered := fixture.index.RootsVersion([]string{fixture.library, used})
	_, otherCovered := fixture.index.RootsVersion([]string{filepath.Join(fixture.library, "d008")})

	assert.True(t, closureCovered, "a target too large to watch whole is vouched for through its closure")
	assert.False(t, otherCovered, "directories outside the closure stay unwatched")
}

type fakeReplaceWatcher struct {
	events  chan lifecycle_dto.FileEvent
	flat    map[string]bool
	failure error
	closed  bool
	mu      sync.Mutex
}

func (w *fakeReplaceWatcher) Watch(context.Context, []string, []string) (<-chan lifecycle_dto.FileEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failure != nil {
		return nil, w.failure
	}
	return w.events, nil
}

func (w *fakeReplaceWatcher) WatchDirectoriesFlat(_ context.Context, directories []string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, directory := range directories {
		w.flat[directory] = true
	}
	return nil
}

func (w *fakeReplaceWatcher) WatchesDirectory(directory string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.closed && w.flat[directory]
}

func (*fakeReplaceWatcher) UpdateWatchedFiles(context.Context, []string) error { return nil }

func (w *fakeReplaceWatcher) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.closed = true
		close(w.events)
	}
	return nil
}

type fakeWatcherFactory struct {
	failure  error
	watchers []*fakeReplaceWatcher
	mu       sync.Mutex
}

func (f *fakeWatcherFactory) create(func()) (lifecycle_domain.FileSystemWatcher, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	watcher := &fakeReplaceWatcher{events: make(chan lifecycle_dto.FileEvent), flat: map[string]bool{}, failure: f.failure}
	f.watchers = append(f.watchers, watcher)
	return watcher, nil
}

func TestWatchedSourceIndex_StartsOneWatcherAndForwardsEvents(t *testing.T) {
	factory := &fakeWatcherFactory{}
	fixture := newReplaceTargetFixture(t, factory.create)
	fixture.declareClientCoverage()

	fixture.watched.WatchModule(t.Context(), fixture.workspace)
	fixture.watched.WatchReplaceDirectories(t.Context(), []string{fixture.library, filepath.Join(fixture.library, "inner")})
	require.Len(t, factory.watchers, 1)
	assert.True(t, factory.watchers[0].WatchesDirectory(fixture.library))
	assert.True(t, factory.watchers[0].WatchesDirectory(filepath.Join(fixture.library, "inner")))
	version, ok := fixture.index.RootsVersion([]string{fixture.library})
	require.True(t, ok)

	factory.watchers[0].events <- lifecycle_dto.FileEvent{Path: filepath.Join(fixture.library, "lib.go"), Type: lifecycle_dto.FileEventTypeWrite}
	require.Eventually(t, func() bool {
		changed, _ := fixture.index.RootsVersion([]string{fixture.library})
		return changed != version
	}, 5*time.Second, time.Millisecond)

	require.NoError(t, fixture.watched.Close())
	assert.True(t, factory.watchers[0].closed)
	fixture.watched.WatchModule(t.Context(), fixture.workspace)
	assert.Len(t, factory.watchers, 1, "a closed index starts no watcher")
}

func TestWatchedSourceIndex_KeepsWalkingWhenTheWatchFails(t *testing.T) {
	factory := &fakeWatcherFactory{failure: errors.New("no inotify instances left")}
	fixture := newReplaceTargetFixture(t, factory.create)
	fixture.declareClientCoverage()

	fixture.watched.WatchModule(t.Context(), fixture.workspace)
	fixture.watched.WatchModule(t.Context(), fixture.workspace)
	_, ok := fixture.index.RootsVersion([]string{fixture.library})

	assert.False(t, ok)
	require.Len(t, factory.watchers, 1, "a failed watcher is not retried on every request")
	assert.True(t, factory.watchers[0].closed)
}

func TestWatchedSourceIndex_ForwardsTheJournal(t *testing.T) {
	fixture := newReplaceTargetFixture(t, (&fakeWatcherFactory{}).create)
	fixture.declareClientCoverage()
	base := fixture.index.Version()

	fixture.watched.FileChanged(filepath.Join(fixture.workspace, "main.go"))
	paths, head, ok := fixture.watched.ChangesSince(base)
	fixture.watched.FileAddedOrRemoved(filepath.Join(fixture.workspace, "new.go"))
	_, _, afterStructural := fixture.watched.ChangesSince(head)

	require.True(t, ok)
	assert.Equal(t, []string{filepath.Join(fixture.workspace, "main.go")}, paths)
	assert.Equal(t, fixture.index.Version()-1, head)
	assert.False(t, afterStructural)
}

func TestWatchedSourceIndex_StartsTheWatcherWithoutHoldingItsLock(t *testing.T) {
	factory := &gatedWatcherFactory{entered: make(chan struct{}, 2), release: make(chan struct{})}
	fixture := newReplaceTargetFixture(t, factory.create)
	fixture.declareClientCoverage()
	started := make(chan bool, 2)
	for range 2 {
		go func() { started <- fixture.watched.ensureWatcher(t.Context()) }()
	}
	<-factory.entered

	fixture.watched.SetCoverage(nil, false)
	close(factory.release)

	assert.True(t, <-started)
	assert.True(t, <-started, "a caller arriving during the start waits for it")
	assert.Len(t, factory.watchers, 1, "concurrent callers start one watcher")
}

func TestWatchedSourceIndex_AWatcherStartedAfterCloseIsClosedAgain(t *testing.T) {
	factory := &gatedWatcherFactory{entered: make(chan struct{}, 1), release: make(chan struct{})}
	fixture := newReplaceTargetFixture(t, factory.create)
	started := make(chan bool, 1)
	go func() { started <- fixture.watched.ensureWatcher(t.Context()) }()
	<-factory.entered

	require.NoError(t, fixture.watched.Close())
	close(factory.release)

	assert.False(t, <-started)
	require.Len(t, factory.watchers, 1)
	assert.True(t, factory.watchers[0].closed, "the late watcher does not outlive the index")
}
