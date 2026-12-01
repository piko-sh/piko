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
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/lifecycle/lifecycle_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/piko/wdk/goroutine"
	"piko.sh/safedisk"

	"github.com/fsnotify/fsnotify"
)

const (
	// eventBufferSize is the buffer capacity for the file event channel.
	eventBufferSize = 100

	// writeQuietPeriod is how long a path must go without further write or chmod events
	// before its coalesced write event is forwarded.
	writeQuietPeriod = 50 * time.Millisecond

	// writeMaxWait caps the delay before reporting a continuously written path.
	writeMaxWait = 500 * time.Millisecond

	// fieldFile is the logging field key for file paths.
	fieldFile = "file"

	// fieldDir is the log field key for directory paths.
	fieldDir = "dir"

	// fieldPathName is the structured logging field key for file paths.
	fieldPathName = "path"
)

var (
	// errWatcherClosed is returned when an operation is attempted on a closed file watcher.
	errWatcherClosed = errors.New("watcher is closed")
)

// fsNotifyWatcher implements lifecycle_domain.FileSystemWatcher using the fsnotify
// library. It distinguishes between static recursive watches for core source directories
// and dynamic file watches for specific asset files that the build process has identified
// as dependencies.
type fsNotifyWatcher struct {
	// scanGroup prevents concurrent scans of the same directory root.
	scanGroup singleflight.Group

	// onOverflow runs after a queue overflow if a handler was supplied.
	onOverflow func()

	// watcher is the underlying fsnotify watcher that monitors file system events.
	watcher *fsnotify.Watcher

	// staticDirs tracks directories added for static watching.
	staticDirs map[string]bool

	// flatDirs tracks directories watched without their subdirectories.
	flatDirs map[string]bool

	// dynamicFiles tracks files that are being watched for changes.
	dynamicFiles map[string]bool

	// shutdownCh signals scan goroutines to stop; closed during shutdown.
	shutdownCh chan struct{}

	// sandboxFactory creates sandboxes for filesystem access within the watcher.
	sandboxFactory safedisk.Factory

	// scanWg tracks initial scans and goroutines that scan new directories.
	scanWg sync.WaitGroup

	// closeOnce guards single execution of close.
	closeOnce sync.Once

	// mu protects the isClosed field during Watch and Close operations.
	mu sync.Mutex

	// isClosed indicates whether the watcher has been closed.
	isClosed bool
}

var (
	_ lifecycle_domain.FileSystemWatcher = (*fsNotifyWatcher)(nil)
)

// Watch installs the initial directory watches and starts the event loop.
//
// Takes staticRecursiveDirs ([]string) which lists directories to watch recursively.
// Takes nonRecursiveDirs ([]string) which lists directories whose direct entries are
// watched. Missing directories are skipped.
//
// Returns <-chan lifecycle_dto.FileEvent which delivers file system events.
// Returns error when the watcher is closed, the context is cancelled, or an initial watch
// cannot be installed.
//
// Concurrency: Safe for concurrent use. Close can run during setup and waits for active
// scans.
func (f *fsNotifyWatcher) Watch(
	ctx context.Context,
	staticRecursiveDirs []string,
	nonRecursiveDirs []string,
) (<-chan lifecycle_dto.FileEvent, error) {
	f.mu.Lock()
	if f.isClosed {
		f.mu.Unlock()
		return nil, errWatcherClosed
	}
	f.scanWg.Add(1)
	f.mu.Unlock()
	defer f.scanWg.Done()

	ctx, l := logger_domain.From(ctx, log)
	out := make(chan lifecycle_dto.FileEvent, eventBufferSize)

	for _, directory := range staticRecursiveDirs {
		l.Trace(ctx, "Scanning static source directory for initial watch setup", logger_domain.String(fieldDir, directory))
		if err := f.scanAndWatchDirectory(ctx, directory); err != nil {
			return nil, fmt.Errorf("installing initial watches: %w", err)
		}
	}
	for _, directory := range nonRecursiveDirs {
		if err := f.addFlatWatch(ctx, directory); err != nil {
			return nil, fmt.Errorf("installing initial watches: %w", err)
		}
	}

	go f.runEventLoop(ctx, out)
	return out, nil
}

// Close releases all resources held by the watcher.
//
// Returns error when the underlying file watcher fails to close.
//
// Safe for concurrent use. Concurrent callers block until the first call completes.
func (f *fsNotifyWatcher) Close() error {
	var closeErr error
	f.closeOnce.Do(func() {
		f.mu.Lock()
		f.isClosed = true
		close(f.shutdownCh)
		f.mu.Unlock()

		f.scanWg.Wait()

		f.mu.Lock()
		defer f.mu.Unlock()
		if f.watcher != nil {
			closeErr = f.watcher.Close()
		}
		f.staticDirs = make(map[string]bool)
		f.flatDirs = make(map[string]bool)
		f.dynamicFiles = make(map[string]bool)
	})
	if closeErr != nil {
		return fmt.Errorf("closing watcher: %w", closeErr)
	}
	return nil
}

// UpdateWatchedFiles reconciles the watcher's state with the latest list of required
// asset files from the build system.
//
// Takes files ([]string) which specifies the current set of files to watch.
//
// Returns error when the watcher has been closed.
//
// Safe for concurrent use; protects internal state with a mutex.
func (f *fsNotifyWatcher) UpdateWatchedFiles(ctx context.Context, files []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.isClosed {
		return errWatcherClosed
	}

	newFiles := make(map[string]bool, len(files))
	for _, file := range files {
		newFiles[file] = true
	}

	f.addNewDynamicWatches(ctx, newFiles)
	f.removeOldDynamicWatches(ctx, newFiles)

	f.dynamicFiles = newFiles
	return nil
}

// WatchDirectoriesFlat adds watches for direct directory entries after Watch starts.
//
// Multiple callers can add directories concurrently. Missing or already watched
// directories are skipped.
//
// Takes directories ([]string) which are the directories to watch.
//
// Returns error when the watcher is closed or a watch cannot be installed.
func (f *fsNotifyWatcher) WatchDirectoriesFlat(ctx context.Context, directories []string) error {
	var watchErrors []error
	for _, directory := range directories {
		if err := f.addFlatWatch(ctx, directory); err != nil {
			if errors.Is(err, errWatcherClosed) {
				return err
			}
			watchErrors = append(watchErrors, err)
		}
	}
	return errors.Join(watchErrors...)
}

// WatchesDirectory reports whether the direct entries of a directory are under a watch,
// flat or recursive.
//
// Takes directory (string) which is the directory to check.
//
// Returns bool which is true while a watch on the directory is installed.
//
// Concurrency: Safe for concurrent use.
func (f *fsNotifyWatcher) WatchesDirectory(directory string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.isClosed && (f.flatDirs[directory] || f.staticDirs[directory])
}

// addNewDynamicWatches adds watches for files that are new dependencies.
//
// Takes newFiles (map[string]bool) which contains paths to check and watch.
//
// Must be called with mutex held.
func (f *fsNotifyWatcher) addNewDynamicWatches(ctx context.Context, newFiles map[string]bool) {
	_, l := logger_domain.From(ctx, log)
	for file := range newFiles {
		if f.dynamicFiles[file] {
			continue
		}
		if f.isPathCoveredByStaticWatch(file) {
			continue
		}
		if err := f.watcher.Add(file); err != nil {
			l.Warn(ctx, "Failed to add dynamic watch on asset file", logger_domain.String(fieldFile, file), logger_domain.Error(err))
		} else {
			l.Trace(ctx, "Now dynamically watching asset file", logger_domain.String(fieldFile, file))
		}
	}
}

// removeOldDynamicWatches removes watches for files that are no longer dependencies.
//
// Takes newFiles (map[string]bool) which contains the current set of dependency files.
//
// Must be called with mutex held.
func (f *fsNotifyWatcher) removeOldDynamicWatches(ctx context.Context, newFiles map[string]bool) {
	_, l := logger_domain.From(ctx, log)
	for file := range f.dynamicFiles {
		if newFiles[file] {
			continue
		}
		if f.isPathCoveredByStaticWatch(file) {
			continue
		}
		if err := f.watcher.Remove(file); err != nil {
			l.Trace(ctx, "Could not remove dynamic watch (may have been deleted)", logger_domain.String(fieldFile, file), logger_domain.Error(err))
		} else {
			l.Trace(ctx, "Stopped dynamically watching asset file", logger_domain.String(fieldFile, file))
		}
	}
}

// scanAndWatchDirectory walks a directory tree, adding every subdirectory to the
// underlying fsnotify watcher and recording it in the staticDirs map.
//
// Takes root (string) which specifies the directory path to scan and watch.
//
// Returns error when the watcher is closed, the context is cancelled, or the directory
// walk fails.
//
// Safe for concurrent use. Uses singleflight to prevent concurrent scans of the same
// directory root.
func (f *fsNotifyWatcher) scanAndWatchDirectory(ctx context.Context, root string) error {
	f.mu.Lock()
	if f.isClosed {
		f.mu.Unlock()
		return errWatcherClosed
	}
	f.mu.Unlock()

	_, err, _ := f.scanGroup.Do(root, func() (any, error) {
		walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-f.shutdownCh:
				return errWatcherClosed
			default:
			}
			return f.walkDirCallback(ctx, path, d, err)
		})
		if walkErr != nil && !errors.Is(walkErr, fs.SkipAll) {
			return nil, fmt.Errorf("walkDir failed for %s: %w", root, walkErr)
		}
		return nil, nil
	})
	if err != nil {
		return fmt.Errorf("scanning and watching directory %q: %w", root, err)
	}

	return nil
}

// walkDirCallback handles a single directory entry during a directory scan.
//
// Takes path (string) which is the file system path being visited.
// Takes d (fs.DirEntry) which holds details about the directory entry.
// Takes walkErr (error) which is any error found while reading the path.
//
// Returns error when adding a watch fails; returns nil to skip files and errors, or
// fs.SkipDir to skip excluded directories.
func (f *fsNotifyWatcher) walkDirCallback(ctx context.Context, path string, d fs.DirEntry, walkErr error) error {
	if walkErr != nil {
		_, l := logger_domain.From(ctx, log)
		l.Internal(ctx, "Skipping path due to walk error", logger_domain.String(fieldPathName, path), logger_domain.Error(walkErr))
		return nil
	}
	if !d.IsDir() {
		return nil
	}
	if f.shouldSkipDirectory(ctx, path, d) {
		return fs.SkipDir
	}
	if err := f.tryAddStaticWatch(ctx, path); err != nil {
		return fmt.Errorf("adding static watch for %q: %w", path, err)
	}
	return nil
}

// shouldSkipDirectory determines if a directory should be skipped during scanning.
//
// Takes path (string) which is the full path to the directory.
// Takes d (fs.DirEntry) which provides directory entry information.
//
// Returns bool which is true when the directory should be skipped.
func (*fsNotifyWatcher) shouldSkipDirectory(ctx context.Context, path string, d fs.DirEntry) bool {
	info, err := d.Info()
	if err != nil {
		return true
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	baseName := filepath.Base(path)
	if baseName == "node_modules" || baseName == ".git" {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "Skipping large or irrelevant directory", logger_domain.String(fieldDir, path))
		return true
	}
	return false
}

// tryAddStaticWatch attempts to add a static watch for a directory.
//
// Takes path (string) which specifies the directory to watch.
//
// Returns error when the watcher is closed or the watch cannot be installed.
//
// Safe for concurrent use; protects internal state with a mutex.
func (f *fsNotifyWatcher) tryAddStaticWatch(ctx context.Context, path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.isClosed {
		return errWatcherClosed
	}
	if f.staticDirs[path] {
		return nil
	}

	_, l := logger_domain.From(ctx, log)
	if addErr := f.watcher.Add(path); addErr != nil {
		return fmt.Errorf("adding static watch for %q: %w", path, addErr)
	}
	f.staticDirs[path] = true
	l.Trace(ctx, "Now watching static directory", logger_domain.String(fieldDir, path))
	return nil
}

// addFlatWatch watches one directory's own entries without descending into
// subdirectories, skipping a directory that does not exist.
//
// Takes directory (string) which is the directory to watch.
//
// Returns error when the watcher is closed or the watch cannot be installed.
//
// Concurrency: Safe for concurrent use. Close can run during watch installation.
func (f *fsNotifyWatcher) addFlatWatch(ctx context.Context, directory string) error {
	f.mu.Lock()
	closed, watched := f.isClosed, f.flatDirs[directory] || f.staticDirs[directory]
	f.mu.Unlock()
	if closed {
		return errWatcherClosed
	}
	if watched {
		return nil
	}
	addErr := f.watcher.Add(directory)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.isClosed {
		return errWatcherClosed
	}
	if addErr != nil {
		if errors.Is(addErr, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("adding flat watch for %q: %w", directory, addErr)
	}
	f.flatDirs[directory] = true
	_, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Now watching directory without subdirectories", logger_domain.String(fieldDir, directory))
	return nil
}

// removeStaticWatch removes a watch on a directory that was deleted or renamed.
//
// Takes directory (string) which specifies the directory path to stop watching.
//
// Safe for concurrent use; protects access to the static directories map with a mutex.
func (f *fsNotifyWatcher) removeStaticWatch(ctx context.Context, directory string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.staticDirs[directory] {
		return
	}
	_, l := logger_domain.From(ctx, log)
	if err := f.watcher.Remove(directory); err != nil {
		l.Trace(ctx, "Failed removing static watch (directory likely already gone)", logger_domain.String(fieldPathName, directory), logger_domain.Error(err))
	} else {
		l.Trace(ctx, "Stopped watching static directory", logger_domain.String(fieldPathName, directory))
	}
	delete(f.staticDirs, directory)
}

// runEventLoop consumes fsnotify events and forwards debounced writes from the watcher
// goroutine.
//
// Takes out (chan<- lifecycle_dto.FileEvent) which receives file events.
func (f *fsNotifyWatcher) runEventLoop(ctx context.Context, out chan<- lifecycle_dto.FileEvent) {
	defer close(out)
	defer goroutine.RecoverPanic(ctx, "lifecycle.fsnotifyEventLoop")
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "FSNotify event loop started.")

	writes := newWriteDebouncer(writeQuietPeriod, writeMaxWait)
	flushTimer := time.NewTimer(writeMaxWait)
	flushTimer.Stop()
	defer flushTimer.Stop()

	for {
		var flushC <-chan time.Time
		if deadline, pending := writes.nextDeadline(); pending {
			flushTimer.Reset(time.Until(deadline))
			flushC = flushTimer.C
		} else {
			flushTimer.Stop()
		}

		select {
		case <-ctx.Done():
			l.Internal(ctx, "FSNotify event loop context closed.")
			return
		case ev, ok := <-f.watcher.Events:
			if !ok {
				l.Internal(ctx, "FSNotify events channel closed.")
				return
			}
			f.handleFsnotifyEvent(ctx, ev, writes, out)
		case <-flushC:
			for _, ev := range writes.takeDue(time.Now()) {
				f.forwardEvent(ctx, ev, out)
			}
		case wErr, ok := <-f.watcher.Errors:
			if !ok {
				l.Internal(ctx, "FSNotify errors channel closed.")
				return
			}
			f.handleWatcherError(ctx, wErr)
		}
	}
}

// handleFsnotifyEvent processes a raw watcher event.
//
// Writes and chmod events are debounced. Create, remove, and rename events are forwarded
// immediately and discard queued writes for the same path.
//
// Takes ev (fsnotify.Event) which is the raw file system event to process.
// Takes writes (*writeDebouncer) which holds back write and chmod events.
// Takes out (chan<- lifecycle_dto.FileEvent) which receives the converted event if it
// passes filtering.
func (f *fsNotifyWatcher) handleFsnotifyEvent(
	ctx context.Context,
	ev fsnotify.Event,
	writes *writeDebouncer,
	out chan<- lifecycle_dto.FileEvent,
) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Raw fsnotify event", logger_domain.String("event", ev.String()))

	if f.shouldIgnoreEvent(ctx, ev) {
		return
	}
	if isCoalescedEvent(ev) {
		writes.record(ev, time.Now())
		l.Trace(ctx, "Holding write event until the file is quiet", logger_domain.String(fieldPathName, ev.Name))
		return
	}
	writes.discard(ev.Name)

	f.handleDirectoryCreation(ctx, ev)
	f.handleDirectoryRemoval(ctx, ev)
	f.forwardEvent(ctx, ev, out)
}

// handleWatcherError logs watcher errors and calls the overflow handler after a queue
// overflow.
//
// Takes wErr (error) which is the watcher's error.
func (f *fsNotifyWatcher) handleWatcherError(ctx context.Context, wErr error) {
	_, l := logger_domain.From(ctx, log)
	l.Error(ctx, "FSNotify error", logger_domain.String("error", wErr.Error()))
	if !errors.Is(wErr, fsnotify.ErrEventOverflow) {
		return
	}
	f.forgetLostFlatWatches()
	if f.onOverflow != nil {
		f.onOverflow()
	}
}

// forgetLostFlatWatches drops flat watches the kernel has removed so they can be
// reinstalled.
//
// Concurrency: Safe for concurrent use.
func (f *fsNotifyWatcher) forgetLostFlatWatches() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.isClosed || len(f.flatDirs) == 0 {
		return
	}
	live := make(map[string]struct{}, len(f.flatDirs))
	for _, path := range f.watcher.WatchList() {
		live[path] = struct{}{}
	}
	for directory := range f.flatDirs {
		if _, watched := live[directory]; !watched {
			delete(f.flatDirs, directory)
		}
	}
}

// shouldIgnoreEvent checks if the event should be ignored.
//
// Takes ev (fsnotify.Event) which is the file system event to check.
//
// Returns bool which is true when the event should be ignored, such as editor backup or
// swap files and vim's directory write-probe file.
func (*fsNotifyWatcher) shouldIgnoreEvent(ctx context.Context, ev fsnotify.Event) bool {
	if sourceset_domain.IsTemporaryFile(ev.Name) {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "Ignoring editor temporary file", logger_domain.String(fieldFile, ev.Name))
		return true
	}
	return false
}

// handleDirectoryCreation processes a create event for a new directory inside a
// statically watched tree.
//
// Takes ev (fsnotify.Event) which is the filesystem event to process.
//
// Spawns a goroutine to scan and watch the new directory and its children. Safe for
// concurrent use; guards internal state with a mutex.
func (f *fsNotifyWatcher) handleDirectoryCreation(ctx context.Context, ev fsnotify.Event) {
	if !ev.Has(fsnotify.Create) {
		return
	}

	parentDir := filepath.Dir(ev.Name)
	fileName := filepath.Base(ev.Name)
	var sandbox safedisk.Sandbox
	var err error
	if f.sandboxFactory != nil {
		sandbox, err = f.sandboxFactory.Create("fsnotify-stat", parentDir, safedisk.ModeReadOnly)
	} else {
		sandbox, err = safedisk.NewNoOpSandbox(parentDir, safedisk.ModeReadOnly)
	}
	if err != nil {
		return
	}
	defer func() { _ = sandbox.Close() }()

	info, err := sandbox.Stat(fileName)
	if err != nil || !info.IsDir() {
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.isClosed || !f.isPathCoveredByStaticWatch(ev.Name) {
		return
	}

	_, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Detected new directory in static tree; scanning recursively", logger_domain.String(fieldDir, ev.Name))
	dirToScan := ev.Name
	f.scanWg.Go(func() {
		select {
		case <-f.shutdownCh:
			return
		default:
		}

		if serr := f.scanAndWatchDirectory(ctx, dirToScan); serr != nil {
			l.Warn(ctx, "Failed to scan newly created directory", logger_domain.String(fieldDir, dirToScan), logger_domain.Error(serr))
		}
	})
}

// handleDirectoryRemoval handles the case when a watched directory is removed or renamed.
//
// Takes ev (fsnotify.Event) which specifies the file system event to process.
func (f *fsNotifyWatcher) handleDirectoryRemoval(ctx context.Context, ev fsnotify.Event) {
	if ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename) {
		f.removeStaticWatch(ctx, ev.Name)
		f.removeFlatWatch(ev.Name)
	}
}

// removeFlatWatch forgets a flat watch on a directory that was deleted or renamed, so a
// directory created again at the path can be watched again.
//
// Takes directory (string) which is the directory that went away.
//
// Concurrency: Safe for concurrent use.
func (f *fsNotifyWatcher) removeFlatWatch(directory string) {
	f.mu.Lock()
	watched := !f.isClosed && f.flatDirs[directory]
	delete(f.flatDirs, directory)
	f.mu.Unlock()
	if !watched {
		return
	}
	_ = f.watcher.Remove(directory)
}

// forwardEvent sends a file system event to the output channel.
//
// Takes ev (fsnotify.Event) which is the file system event to send.
// Takes out (chan<- lifecycle_dto.FileEvent) which receives the converted event.
func (f *fsNotifyWatcher) forwardEvent(ctx context.Context, ev fsnotify.Event, out chan<- lifecycle_dto.FileEvent) {
	outEvt := lifecycle_dto.FileEvent{
		Path: ev.Name,
		Type: f.resolveEventType(ev),
	}
	select {
	case out <- outEvt:
	case <-ctx.Done():
	}
}

// resolveEventType maps a raw fsnotify operation to a domain event type.
//
// Rename events are disambiguated by stat-ing the path: fsnotify reports a Rename against
// the old path when a file is moved away and, on some platforms, against the new path
// when a file is moved in. Treating it purely as a removal loses the new path, so an
// existing path is reported as a create and a missing path as a removal.
//
// Takes ev (fsnotify.Event) which is the raw file system event.
//
// Returns lifecycle_dto.FileEventType which is the resolved domain event type.
func (f *fsNotifyWatcher) resolveEventType(ev fsnotify.Event) lifecycle_dto.FileEventType {
	if !ev.Has(fsnotify.Rename) {
		return mapToFileEventType(ev.Op)
	}

	if f.pathExists(ev.Name) {
		return lifecycle_dto.FileEventTypeCreate
	}
	return lifecycle_dto.FileEventTypeRemove
}

// pathExists reports whether a path currently exists on disk, using a sandbox scoped to
// the parent directory so the watcher does not read outside its watched trees.
//
// Takes path (string) which is the absolute path to stat.
//
// Returns bool which is true when the path exists.
func (f *fsNotifyWatcher) pathExists(path string) bool {
	parentDir := filepath.Dir(path)
	fileName := filepath.Base(path)

	var sandbox safedisk.Sandbox
	var err error
	if f.sandboxFactory != nil {
		sandbox, err = f.sandboxFactory.Create("fsnotify-rename-stat", parentDir, safedisk.ModeReadOnly)
	} else {
		sandbox, err = safedisk.NewNoOpSandbox(parentDir, safedisk.ModeReadOnly)
	}
	if err != nil {
		return false
	}
	defer func() { _ = sandbox.Close() }()

	if _, statErr := sandbox.Stat(fileName); statErr != nil {
		return false
	}
	return true
}

// isPathCoveredByStaticWatch checks if a file's parent directory or any ancestor is
// already monitored by a static recursive watch, making a specific file watch redundant.
//
// Takes filePath (string) which is the path to check for coverage.
//
// Returns bool which is true if the path is covered by an existing watch.
//
// Must be called within a lock.
func (f *fsNotifyWatcher) isPathCoveredByStaticWatch(filePath string) bool {
	directory := filepath.Dir(filePath)
	for {
		if f.staticDirs[directory] {
			return true
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			break
		}
		directory = parent
	}
	return false
}

// FSNotifyWatcherOption configures an fsnotify-based watcher.
type FSNotifyWatcherOption func(*fsNotifyWatcher)

// WithOverflowHandler registers a callback for lost events after a kernel queue overflow.
//
// Takes handler (func()) which is called on the event loop goroutine.
//
// Returns FSNotifyWatcherOption which sets the handler.
func WithOverflowHandler(handler func()) FSNotifyWatcherOption {
	return func(watcher *fsNotifyWatcher) {
		watcher.onOverflow = handler
	}
}

// NewFSNotifyWatcher creates a new, uninitialised fsnotify-based watcher.
//
// Takes sandboxFactory (safedisk.Factory) which creates sandboxes for filesystem access.
// Takes options (...FSNotifyWatcherOption) which configure the watcher.
//
// Returns lifecycle_domain.FileSystemWatcher which is ready to be configured and started.
// Returns error when the underlying fsnotify watcher cannot be created.
func NewFSNotifyWatcher(sandboxFactory safedisk.Factory, options ...FSNotifyWatcherOption) (lifecycle_domain.FileSystemWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("unable to create fsnotify watcher: %w", err)
	}
	watcher := &fsNotifyWatcher{
		onOverflow:     nil,
		scanGroup:      singleflight.Group{},
		watcher:        w,
		staticDirs:     make(map[string]bool),
		flatDirs:       make(map[string]bool),
		dynamicFiles:   make(map[string]bool),
		shutdownCh:     make(chan struct{}),
		sandboxFactory: sandboxFactory,
		scanWg:         sync.WaitGroup{},
		closeOnce:      sync.Once{},
		mu:             sync.Mutex{},
		isClosed:       false,
	}
	for _, option := range options {
		option(watcher)
	}
	return watcher, nil
}

// mapToFileEventType converts an fsnotify operation bitmask to the domain's event type.
//
// Takes op (fsnotify.Op) which is the filesystem operation bitmask to convert.
//
// Returns lifecycle_dto.FileEventType which represents the mapped domain event type, or
// FileEventTypeUnknown if the operation is not recognised.
func mapToFileEventType(op fsnotify.Op) lifecycle_dto.FileEventType {
	switch {
	case op&fsnotify.Create != 0:
		return lifecycle_dto.FileEventTypeCreate
	case op&fsnotify.Write != 0:
		return lifecycle_dto.FileEventTypeWrite
	case op&fsnotify.Remove != 0:
		return lifecycle_dto.FileEventTypeRemove
	case op&fsnotify.Rename != 0:
		return lifecycle_dto.FileEventTypeRename
	}
	return lifecycle_dto.FileEventTypeUnknown
}
