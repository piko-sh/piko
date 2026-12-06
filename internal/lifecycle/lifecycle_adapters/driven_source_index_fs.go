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
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/lifecycle/lifecycle_dto"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/piko/wdk/goroutine"
)

// sourceChangeRecorder tracks watched files and refreshes the source index.
type sourceChangeRecorder interface {
	// FileChanged records that a file's content changed.
	//
	// Takes path (string) which is the file's absolute path.
	FileChanged(path string)

	// FileAddedOrRemoved records that an entry appeared, disappeared or was renamed.
	//
	// Takes path (string) which is the entry's absolute path.
	FileAddedOrRemoved(path string)

	// SetCoverage declares which changes are reported.
	//
	// Takes covers (func(path string) bool) which reports whether every change to a path is
	// reported.
	// Takes reportsAdditions (bool) which is true when every addition is reported.
	SetCoverage(covers func(path string) bool, reportsAdditions bool)

	// Sources returns a project root's indexed Go sources and components.
	//
	// Takes baseDir (string) which is the project root.
	//
	// Returns sourceset_domain.ProjectSources which lists them relative to the root.
	// Returns error when the root cannot be indexed.
	Sources(baseDir string) (sourceset_domain.ProjectSources, error)

	// Run re-indexes periodically until ctx is cancelled.
	//
	// Takes interval (time.Duration) which is the period.
	Run(ctx context.Context, interval time.Duration)
}

// sourceIndexingWatcher records each change before forwarding the event to a build.
type sourceIndexingWatcher struct {
	// inner is the watcher whose events are reported and forwarded.
	inner lifecycle_domain.FileSystemWatcher

	// recorder receives each change.
	recorder sourceChangeRecorder

	// covers is the coverage declared to the index.
	covers func(path string) bool

	// replaceClosure extends index coverage to watched local module replacements when set.
	replaceClosure *ReplaceClosureWatch

	// cancel stops the forwarding and re-indexing goroutines once Watch has started them.
	cancel context.CancelCauseFunc

	// projectRoot is the watched project's root, the first flat-watched directory.
	projectRoot string

	// reindexInterval is the period of the index's full re-index.
	reindexInterval time.Duration

	// goroutines lets Close wait for event forwarding and re-indexing to finish.
	goroutines sync.WaitGroup

	// mu guards projectRoot, covers, cancel, started and closed.
	mu sync.Mutex

	// started marks a watch that is starting or has started successfully.
	started bool

	// closed is true once Close has been called.
	closed bool
}

var (
	_ lifecycle_domain.FileSystemWatcher = (*sourceIndexingWatcher)(nil)

	// errSourceIndexingWatcherStarted identifies a duplicate call to start watching.
	errSourceIndexingWatcherStarted = errors.New("source indexing watcher is already watching")

	// errSourceIndexingWatcherClosed cancels the watcher's goroutines when it closes.
	errSourceIndexingWatcherClosed = errors.New("source indexing watcher closed")
)

// SourceIndexingWatcherOption configures a source indexing watcher.
type SourceIndexingWatcherOption func(*sourceIndexingWatcher)

// WithReplaceClosureWatch includes watched local module replacements in source index
// coverage.
//
// Takes closure (*ReplaceClosureWatch) which receives the inner watcher.
//
// Returns SourceIndexingWatcherOption which sets the closure watch.
func WithReplaceClosureWatch(closure *ReplaceClosureWatch) SourceIndexingWatcherOption {
	return func(watcher *sourceIndexingWatcher) {
		watcher.replaceClosure = closure
	}
}

// NewSourceIndexingWatcher wraps a watcher so its events also maintain a source index.
//
// Takes inner (lifecycle_domain.FileSystemWatcher) which produces the events.
// Takes recorder (sourceChangeRecorder) which is the index to maintain.
// Takes reindexInterval (time.Duration) which sets the time between full scans.
// Nonpositive values select the index's default.
// Takes options (...SourceIndexingWatcherOption) which configure the watcher.
//
// Returns lifecycle_domain.FileSystemWatcher which forwards the inner watcher's events.
func NewSourceIndexingWatcher(
	inner lifecycle_domain.FileSystemWatcher,
	recorder sourceChangeRecorder,
	reindexInterval time.Duration,
	options ...SourceIndexingWatcherOption,
) lifecycle_domain.FileSystemWatcher {
	watcher := &sourceIndexingWatcher{
		inner:           inner,
		recorder:        recorder,
		reindexInterval: reindexInterval,
		replaceClosure:  nil,
		projectRoot:     "",
		covers:          nil,
		cancel:          nil,
		goroutines:      sync.WaitGroup{},
		mu:              sync.Mutex{},
		started:         false,
		closed:          false,
	}
	for _, option := range options {
		option(watcher)
	}
	return watcher
}

// Watch starts forwarding file events and periodically refreshes the source index.
//
// Watch adds recursive watches for top-level directories containing indexed sources. A
// missing or unreadable project root leaves the index scanning on every use.
//
// Takes recursiveDirs ([]string) which are watched recursively.
// Takes nonRecursiveDirs ([]string) which are watched flat.
//
// Returns <-chan lifecycle_dto.FileEvent which delivers the forwarded events.
// Returns error when the watcher is closed, a watch is already starting or running, or
// the inner watcher fails to start. An inner startup failure permits a retry.
//
// Concurrency: Cancellation or Close stops forwarding and periodic scans. If the inner
// event channel closes, forwarding ends but scans continue. Forwarding closes its output
// channel when it ends.
func (w *sourceIndexingWatcher) Watch(ctx context.Context, recursiveDirs []string, nonRecursiveDirs []string) (<-chan lifecycle_dto.FileEvent, error) {
	w.mu.Lock()
	switch {
	case w.closed:
		w.mu.Unlock()
		return nil, errWatcherClosed
	case w.started:
		w.mu.Unlock()
		return nil, errSourceIndexingWatcherStarted
	}
	w.started = true
	w.mu.Unlock()

	recursive, complete := w.sourceWatchRoots(recursiveDirs, nonRecursiveDirs)
	events, err := w.inner.Watch(ctx, recursive, nonRecursiveDirs)
	if err != nil {
		w.mu.Lock()
		w.started = false
		w.mu.Unlock()
		return nil, err
	}
	projectCovers := watchCoverage(recursive, nonRecursiveDirs)
	covers := w.withReplaceClosure(projectCovers)
	w.recorder.SetCoverage(covers, complete)
	watchCtx, cancel := context.WithCancelCause(ctx)
	forwarded := make(chan lifecycle_dto.FileEvent)

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		cancel(errSourceIndexingWatcherClosed)
		return nil, errWatcherClosed
	}
	w.covers = covers
	w.cancel = cancel
	w.goroutines.Go(func() {
		defer goroutine.RecoverPanic(watchCtx, "lifecycle.sourceIndexReindex")
		w.recorder.Run(watchCtx, w.reindexInterval)
	})
	w.goroutines.Go(func() { w.forward(watchCtx, events, forwarded, projectCovers) })
	return forwarded, nil
}

// UpdateWatchedFiles passes the watched file set to the inner watcher.
//
// Takes files ([]string) which are the files to watch.
//
// Returns error when the inner watcher fails.
func (w *sourceIndexingWatcher) UpdateWatchedFiles(ctx context.Context, files []string) error {
	return w.inner.UpdateWatchedFiles(ctx, files)
}

// Close stops forwarding and periodic scans, closes the inner watcher and waits for the
// watcher's goroutines to finish.
//
// Returns error when the inner watcher fails to close.
//
// Concurrency: Safe to call more than once and concurrently with Watch.
func (w *sourceIndexingWatcher) Close() error {
	w.mu.Lock()
	w.closed = true
	cancel := w.cancel
	w.mu.Unlock()
	if cancel != nil {
		cancel(errSourceIndexingWatcherClosed)
	}
	err := w.inner.Close()
	w.goroutines.Wait()
	return err
}

// withReplaceClosure attaches the started inner watcher to the replace closure watch and
// extends the coverage with the directories it watches.
//
// Takes covers (func(path string) bool) which is the coverage of the configured roots.
//
// Returns func(path string) bool which also covers the replace closure.
func (w *sourceIndexingWatcher) withReplaceClosure(covers func(path string) bool) func(path string) bool {
	if w.replaceClosure == nil {
		return covers
	}
	flat, ok := w.inner.(FlatDirectoryWatcher)
	if !ok {
		return covers
	}
	w.replaceClosure.Attach(flat)
	closure := w.replaceClosure
	return func(path string) bool {
		return covers(path) || closure.Covers(path)
	}
}

// forward reports each event to the index and then passes on the events of the project.
//
// An event inside a watched local module replacement and outside the project only
// updates the index, because the build handles project files alone.
//
// Takes events (<-chan lifecycle_dto.FileEvent) which are the inner watcher's events.
// Takes forwarded (chan<- lifecycle_dto.FileEvent) which receives indexed events and
// closes when forwarding ends.
// Takes projectCovers (func(path string) bool) which reports whether a path belongs to
// the project's watched directories.
func (w *sourceIndexingWatcher) forward(
	ctx context.Context,
	events <-chan lifecycle_dto.FileEvent,
	forwarded chan<- lifecycle_dto.FileEvent,
	projectCovers func(path string) bool,
) {
	defer close(forwarded)
	defer goroutine.RecoverPanic(ctx, "lifecycle.sourceIndexForward")
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			w.record(event)
			if w.replacementOnly(event.Path, projectCovers) {
				continue
			}
			select {
			case forwarded <- event:
			case <-ctx.Done():
				return
			}
		}
	}
}

// replacementOnly reports whether a path lies in a watched local module replacement and
// outside the project.
//
// Takes path (string) which is the changed path.
// Takes projectCovers (func(path string) bool) which reports project coverage.
//
// Returns bool which is true when only the index needs the change.
func (w *sourceIndexingWatcher) replacementOnly(path string, projectCovers func(path string) bool) bool {
	return w.replaceClosure != nil && w.replaceClosure.Covers(path) && !projectCovers(path)
}

// record reports writes as content changes and other events as changes to the source set.
//
// Takes event (lifecycle_dto.FileEvent) which is the change.
func (w *sourceIndexingWatcher) record(event lifecycle_dto.FileEvent) {
	if event.Type == lifecycle_dto.FileEventTypeWrite {
		w.recorder.FileChanged(event.Path)
		return
	}
	w.recorder.FileAddedOrRemoved(event.Path)
	w.degradeOnNewTopLevelDirectory(event)
}

// degradeOnNewTopLevelDirectory marks index coverage incomplete when an extensionless
// entry appears directly under the project root.
//
// Takes event (lifecycle_dto.FileEvent) which is the change.
//
// Concurrency: The watcher reads the current root and its coverage together under mu.
func (w *sourceIndexingWatcher) degradeOnNewTopLevelDirectory(event lifecycle_dto.FileEvent) {
	w.mu.Lock()
	projectRoot, covers := w.projectRoot, w.covers
	w.mu.Unlock()
	if projectRoot == "" || event.Type != lifecycle_dto.FileEventTypeCreate {
		return
	}
	if filepath.Dir(event.Path) != projectRoot || filepath.Ext(event.Path) != "" {
		return
	}
	w.recorder.SetCoverage(covers, false)
}

// sourceWatchRoots adds to the recursive watch roots every top-level project directory
// that holds an indexed source.
//
// Takes recursiveDirs ([]string) which are the configured recursive roots.
// Takes flatDirs ([]string) which are the flat roots, the first being the project root.
//
// Returns []string which holds the recursive roots to watch.
// Returns bool which is true when every indexed source is under a watch.
//
// Concurrency: The watcher stores the indexed project root under mu.
func (w *sourceIndexingWatcher) sourceWatchRoots(recursiveDirs, flatDirs []string) ([]string, bool) {
	if len(flatDirs) == 0 {
		return recursiveDirs, false
	}
	projectRoot := flatDirs[0]
	sources, err := w.recorder.Sources(projectRoot)
	if err != nil {
		return recursiveDirs, false
	}
	w.mu.Lock()
	w.projectRoot = projectRoot
	w.mu.Unlock()
	covered := watchCoverage(recursiveDirs, flatDirs)
	roots := slices.Clone(recursiveDirs)
	for _, relPath := range slices.Concat(sources.GoFiles, sources.PKFiles) {
		topLevel, _, nested := strings.Cut(relPath, "/")
		if !nested {
			continue
		}
		absolute := filepath.Join(projectRoot, filepath.FromSlash(relPath))
		if covered(absolute) {
			continue
		}
		directory := filepath.Join(projectRoot, topLevel)
		if !slices.Contains(roots, directory) {
			roots = append(roots, directory)
			covered = watchCoverage(roots, flatDirs)
		}
	}
	return roots, true
}

// watchCoverage tests paths against recursive watch roots and direct children of flat
// watch roots.
//
// Takes recursiveDirs ([]string) which are watched recursively.
// Takes flatDirs ([]string) which are watched without descending.
//
// Returns func(path string) bool which reports whether a path is covered.
func watchCoverage(recursiveDirs, flatDirs []string) func(path string) bool {
	recursive := slices.Clone(recursiveDirs)
	flat := slices.Clone(flatDirs)
	return func(path string) bool {
		if slices.Contains(flat, filepath.Dir(path)) {
			return true
		}
		for _, directory := range recursive {
			if strings.HasPrefix(path, strings.TrimSuffix(directory, string(filepath.Separator))+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
}
