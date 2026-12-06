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
	"sync"

	"piko.sh/piko/internal/lifecycle/lifecycle_adapters"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/lifecycle/lifecycle_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/piko/wdk/goroutine"
	"piko.sh/safedisk"
)

var (
	// errSourceIndexClosed is the cause attached when the watched index shuts down.
	errSourceIndexClosed = errors.New("watched source index closed")

	// errWatcherNotFlat reports a watcher that cannot watch more directories once started.
	errWatcherNotFlat = errors.New("the replace-target watcher cannot add directories once started")
)

// WatcherFactory creates a watcher for local replacement directories.
//
// Takes onOverflow (func()) which runs when the watcher loses events.
//
// Returns lifecycle_domain.FileSystemWatcher which reports file changes.
// Returns error when the watcher cannot be created.
type WatcherFactory func(onOverflow func()) (lifecycle_domain.FileSystemWatcher, error)

// NewFSNotifyWatcherFactory creates fsnotify watchers with the dev server's skip and
// debounce rules.
//
// Takes sandboxFactory (safedisk.Factory) which creates the watcher's sandboxes, or nil.
//
// Returns WatcherFactory which creates fsnotify watchers.
func NewFSNotifyWatcherFactory(sandboxFactory safedisk.Factory) WatcherFactory {
	return func(onOverflow func()) (lifecycle_domain.FileSystemWatcher, error) {
		return lifecycle_adapters.NewFSNotifyWatcher(sandboxFactory, lifecycle_adapters.WithOverflowHandler(onOverflow))
	}
}

// WatchedSourceIndex records client file events and watches local module replacements.
//
// The watcher covers direct entries in replacement module roots and loaded package
// directories. The index reports coverage only while the client has registered file
// watching.
type WatchedSourceIndex struct {
	// index is the process's source index.
	index *sourceset_domain.SourceIndex

	// newWatcher creates the in-process watcher.
	newWatcher WatcherFactory

	// clientCovers reports the paths watched by the client, or is nil before registration.
	clientCovers func(path string) bool

	// stop cancels event forwarding for the active watcher, or is nil when none is running.
	stop context.CancelCauseFunc

	// closure tracks and covers the watched replace-target directories.
	closure *lifecycle_adapters.ReplaceClosureWatch

	// watcher holds the active watcher, or nil before the first directory is requested.
	watcher lifecycle_domain.FileSystemWatcher

	// starting closes when watcher startup finishes and is nil when no startup is in
	// progress.
	starting chan struct{}

	// wg tracks the forwarding goroutine.
	wg sync.WaitGroup

	// mu guards watcher state and client coverage and is released during watcher startup and
	// shutdown.
	mu sync.Mutex

	// clientReportsAdditions records whether the client reports newly created files.
	clientReportsAdditions bool

	// watchFailed disables further startup attempts after a watcher fails to start.
	watchFailed bool

	// closed is true once Close ran.
	closed bool
}

// NewWatchedSourceIndex wraps the process's source index.
//
// Takes index (*sourceset_domain.SourceIndex) which is the process's source index.
// Takes newWatcher (WatcherFactory) which creates the in-process watcher.
//
// Returns *WatchedSourceIndex which watches nothing until a directory is asked for.
func NewWatchedSourceIndex(index *sourceset_domain.SourceIndex, newWatcher WatcherFactory) *WatchedSourceIndex {
	return &WatchedSourceIndex{
		index:                  index,
		newWatcher:             newWatcher,
		clientCovers:           nil,
		stop:                   nil,
		closure:                lifecycle_adapters.NewReplaceClosureWatch(lifecycle_adapters.MaxWatchedReplaceDirectories),
		watcher:                nil,
		starting:               nil,
		wg:                     sync.WaitGroup{},
		mu:                     sync.Mutex{},
		clientReportsAdditions: false,
		watchFailed:            false,
		closed:                 false,
	}
}

// FileChanged records that a file's content changed.
//
// Takes path (string) which is the file's absolute path.
func (w *WatchedSourceIndex) FileChanged(path string) {
	w.index.FileChanged(path)
}

// FileAddedOrRemoved records that an entry appeared, disappeared or was renamed.
//
// Takes path (string) which is the entry's absolute path.
func (w *WatchedSourceIndex) FileAddedOrRemoved(path string) {
	w.index.FileAddedOrRemoved(path)
}

// ChangesSince returns the files reported changed after a version.
//
// Takes base (uint64) which is the version the caller's state reflects.
//
// Returns []string which lists each changed file once.
// Returns uint64 which is the current version.
// Returns bool which is false when the changes since base are not known.
func (w *WatchedSourceIndex) ChangesSince(base uint64) ([]string, uint64, bool) {
	return w.index.ChangesSince(base)
}

// SetCoverage combines the client's coverage with the watched replacement directories. A
// nil predicate withdraws all coverage.
//
// Takes covers (func(path string) bool) which reports the paths the client watches, or
// nil when no client reports changes any more.
// Takes reportsAdditions (bool) which is true when the client reports every addition.
//
// Concurrency: Holds mu while updating the index.
func (w *WatchedSourceIndex) SetCoverage(covers func(path string) bool, reportsAdditions bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.clientCovers = covers
	w.clientReportsAdditions = reportsAdditions
	w.declareCoverageLocked()
}

// WatchModule watches the direct entries of the module's local replacement roots.
//
// Takes moduleRoot (string) which holds the module's go.mod.
func (w *WatchedSourceIndex) WatchModule(ctx context.Context, moduleRoot string) {
	if moduleRoot == "" {
		return
	}
	targets := w.closure.LocalReplaceTargets(ctx, moduleRoot)
	if len(targets) == 0 {
		return
	}
	w.WatchReplaceDirectories(ctx, targets)
}

// WatchReplaceDirectories adds nonrecursive watches up to the shared directory limit.
// Concurrent calls share a watcher.
//
// Takes directories ([]string) which are replace targets' roots and the directories of
// their loaded packages.
func (w *WatchedSourceIndex) WatchReplaceDirectories(ctx context.Context, directories []string) {
	if !w.ensureWatcher(ctx) {
		return
	}
	w.closure.WatchReplaceDirectories(ctx, directories)
}

// Close stops the watcher and waits for the forwarding goroutine. A watcher still
// starting is closed by its starter once it sees the index closed.
//
// Returns error when the watcher fails to close.
func (w *WatchedSourceIndex) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	watcher, stop := w.watcher, w.stop
	w.watcher, w.stop = nil, nil
	w.mu.Unlock()

	var closeErr error
	if stop != nil {
		stop(errSourceIndexClosed)
	}
	if watcher != nil {
		closeErr = watcher.Close()
	}
	w.wg.Wait()
	return closeErr
}

// ensureWatcher starts the watcher once. Concurrent callers wait for startup or
// cancellation.
//
// Returns bool which is true while a watcher is running.
//
// Concurrency: The watcher is created and started without the mutex held.
func (w *WatchedSourceIndex) ensureWatcher(ctx context.Context) bool {
	ctx, l := logger_domain.From(ctx, log)

	w.mu.Lock()
	switch {
	case w.closed || w.watchFailed:
		w.mu.Unlock()
		return false
	case w.watcher != nil:
		w.mu.Unlock()
		return true
	case w.starting != nil:
		starting := w.starting
		w.mu.Unlock()
		select {
		case <-starting:
		case <-ctx.Done():
			return false
		}
		return w.running()
	}
	starting := make(chan struct{})
	w.starting = starting
	w.mu.Unlock()
	defer close(starting)

	if err := w.startWatcher(); err != nil {
		w.mu.Lock()
		w.starting = nil
		w.watchFailed = true
		w.mu.Unlock()
		l.Warn(ctx, "Could not watch local replace targets; the type universe keeps walking them", logger_domain.Error(err))
		return false
	}
	return w.running()
}

// running reports whether a watcher is running.
//
// Returns bool which is true when the index has an active watcher.
//
// Concurrency: Takes mu to read the watcher.
func (w *WatchedSourceIndex) running() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.watcher != nil
}

// startWatcher starts forwarding file events from local replacement directories.
//
// The watcher accepts more directories as soon as it becomes visible. If the index closes
// during startup, the watcher closes without forwarding events.
//
// Returns error when the watcher cannot start, cannot watch more directories or fails to
// close during startup.
//
// Concurrency: Holds mu while attaching the watcher and starting the forwarding
// goroutine.
func (w *WatchedSourceIndex) startWatcher() error {
	watcher, err := w.newWatcher(w.index.Reindex)
	if err != nil {
		return err
	}
	flat, ok := watcher.(lifecycle_adapters.FlatDirectoryWatcher)
	if !ok {
		return errors.Join(errWatcherNotFlat, watcher.Close())
	}
	forwardCtx, stop := context.WithCancelCause(context.Background())
	events, err := watcher.Watch(forwardCtx, nil, nil)
	if err != nil {
		stop(err)
		return errors.Join(err, watcher.Close())
	}

	w.mu.Lock()
	w.starting = nil
	if w.closed {
		w.mu.Unlock()
		stop(errSourceIndexClosed)
		return watcher.Close()
	}
	w.closure.Attach(flat)
	w.watcher, w.stop = watcher, stop
	w.wg.Go(func() {
		defer goroutine.RecoverPanic(forwardCtx, "lsp.replaceTargetWatch")
		w.forward(forwardCtx, events)
	})
	w.mu.Unlock()
	return nil
}

// forward reports each watched event to the index until the watcher's channel closes or
// the index shuts down.
//
// Takes events (<-chan lifecycle_dto.FileEvent) which are the watcher's events.
func (w *WatchedSourceIndex) forward(ctx context.Context, events <-chan lifecycle_dto.FileEvent) {
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			if event.Type == lifecycle_dto.FileEventTypeWrite {
				w.index.FileChanged(event.Path)
				continue
			}
			w.index.FileAddedOrRemoved(event.Path)
		}
	}
}

// declareCoverageLocked updates the index with the client and replacement directory
// coverage. The caller holds mu.
func (w *WatchedSourceIndex) declareCoverageLocked() {
	if w.clientCovers == nil {
		w.index.SetCoverage(nil, false)
		return
	}
	clientCovers := w.clientCovers
	closure := w.closure
	w.index.SetCoverage(func(path string) bool {
		return clientCovers(path) || closure.Covers(path)
	}, w.clientReportsAdditions)
}
