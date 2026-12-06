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
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/mod/modfile"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	// MaxWatchedReplaceDirectories limits watched replacement directories before builds fall
	// back to scanning.
	MaxWatchedReplaceDirectories = 2048

	// maxReplaceTargetModules bounds the modules whose replace targets are remembered.
	maxReplaceTargetModules = 64

	// racyGoModWindow excludes recent timestamps from cache reuse because a same-size
	// rewrite may share the timestamp.
	racyGoModWindow = 2 * time.Second
)

var (
	// ErrReplaceWatchLimit reports that the replace-target directories asked for exceed the
	// watch limit, so the ones beyond it are walked instead of watched.
	ErrReplaceWatchLimit = errors.New("replace-target directories exceed the watch limit")
)

// replaceTargetsEntry stores the parsed replacements and file stamp of one go.mod.
type replaceTargetsEntry struct {
	// modTime is go.mod's modification time when it was read.
	modTime time.Time

	// targets lists the directories go.mod replaces modules with.
	targets []string

	// size is go.mod's size when it was read.
	size int64
}

// replaceTargetCache caches local replacement directories by module, go.mod size and
// modification time. Callers may use the cache concurrently.
type replaceTargetCache struct {
	// clock tells whether go.mod changed too recently to trust its stamp.
	clock clock.Clock

	// openSandbox opens a read-only sandbox at a module root.
	openSandbox func(root string) (safedisk.Sandbox, error)

	// entries maps module roots to what is remembered of their go.mod, under mu.
	entries map[string]replaceTargetsEntry

	// order lists the remembered module roots, oldest first, under mu.
	order []string

	// mu guards entries and order.
	mu sync.Mutex
}

// newReplaceTargetCache creates an empty cache of local module replacements.
//
// Returns *replaceTargetCache which reads go.mod through a read-only sandbox at each
// module root.
func newReplaceTargetCache() *replaceTargetCache {
	return &replaceTargetCache{
		clock: clock.RealClock(),
		openSandbox: func(root string) (safedisk.Sandbox, error) {
			return safedisk.NewSandbox(root, safedisk.ModeReadOnly)
		},
		entries: make(map[string]replaceTargetsEntry),
		order:   nil,
		mu:      sync.Mutex{},
	}
}

// targetsOf returns local replacements, rereading go.mod when its stamp changes or is too
// recent to trust.
//
// Takes projectRoot (string) which holds go.mod.
//
// Returns []string which lists absolute replacement directories, or is empty when go.mod
// is missing, unreadable or invalid.
func (c *replaceTargetCache) targetsOf(ctx context.Context, projectRoot string) []string {
	_, l := logger_domain.From(ctx, log)
	sandbox, err := c.openSandbox(projectRoot)
	if err != nil {
		l.Trace(ctx, "Cannot open the module root to read its replace targets",
			logger_domain.String("module_root", projectRoot), logger_domain.Error(err))
		return nil
	}
	defer func() { _ = sandbox.Close() }()
	info, err := sandbox.Stat("go.mod")
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			l.Warn(ctx, "Cannot read go.mod for its replace targets",
				logger_domain.String("module_root", projectRoot), logger_domain.Error(err))
		}
		return nil
	}
	if targets, ok := c.remembered(projectRoot, info); ok {
		return targets
	}
	targets, err := readReplaceTargets(sandbox, projectRoot)
	if err != nil {
		l.Warn(ctx, "Cannot read the replace targets of go.mod",
			logger_domain.String("module_root", projectRoot), logger_domain.Error(err))
	}
	c.remember(projectRoot, replaceTargetsEntry{modTime: info.ModTime(), targets: targets, size: info.Size()})
	return targets
}

// remembered returns the targets remembered for a module when go.mod's stamp still
// matches and is old enough to trust.
//
// Takes projectRoot (string) which is the module root.
// Takes info (fs.FileInfo) which describes go.mod now.
//
// Returns []string which is a copy of the remembered targets.
// Returns bool which is false when go.mod must be read again.
//
// Concurrency: The cache copies the targets while holding its lock.
func (c *replaceTargetCache) remembered(projectRoot string, info fs.FileInfo) ([]string, bool) {
	if !info.ModTime().Before(c.clock.Now().Add(-racyGoModWindow)) {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[projectRoot]
	if !ok || entry.size != info.Size() || !entry.modTime.Equal(info.ModTime()) {
		return nil, false
	}
	return append([]string(nil), entry.targets...), true
}

// remember records a module's targets, forgetting the oldest module beyond the bound.
//
// Takes projectRoot (string) which is the module root.
// Takes entry (replaceTargetsEntry) which is what was read.
//
// Concurrency: The cache updates the entries and eviction order under one lock.
func (c *replaceTargetCache) remember(projectRoot string, entry replaceTargetsEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, known := c.entries[projectRoot]; !known {
		c.order = append(c.order, projectRoot)
	}
	c.entries[projectRoot] = entry
	for len(c.order) > maxReplaceTargetModules {
		delete(c.entries, c.order[0])
		c.order = c.order[1:]
	}
}

// FlatDirectoryWatcher can add watches on direct directory entries after startup.
type FlatDirectoryWatcher interface {
	// WatchDirectoriesFlat watches the direct entries of more directories.
	//
	// Takes directories ([]string) which are the directories to watch.
	//
	// Returns error when a watch cannot be installed.
	WatchDirectoriesFlat(ctx context.Context, directories []string) error

	// WatchesDirectory reports whether a directory's direct entries are watched.
	//
	// Takes directory (string) which is the directory to check.
	//
	// Returns bool which is true while a watch is installed.
	WatchesDirectory(directory string) bool
}

// ReplaceClosureWatch watches the direct entries of local replacement roots and the
// directories of replacement packages used by builds.
//
// Callers may request watches concurrently.
type ReplaceClosureWatch struct {
	// watcher installs directory watches after Attach.
	watcher FlatDirectoryWatcher

	// requested holds every directory asked for and accepted within the bound.
	requested map[string]struct{}

	// targets remembers each module's local replace targets.
	targets *replaceTargetCache

	// limit is the most directories accepted.
	limit int

	// mu guards watcher, requested and limitReported.
	mu sync.Mutex

	// limitReported is set once reaching the limit was logged.
	limitReported bool
}

// NewReplaceClosureWatch creates a watch that accepts at most limit directories.
//
// Takes limit (int) which caps the number of directories. A nonpositive limit selects
// MaxWatchedReplaceDirectories.
//
// Returns *ReplaceClosureWatch which watches nothing until a watcher is attached.
func NewReplaceClosureWatch(limit int) *ReplaceClosureWatch {
	if limit <= 0 {
		limit = MaxWatchedReplaceDirectories
	}
	return &ReplaceClosureWatch{
		watcher:   nil,
		requested: make(map[string]struct{}),
		targets:   newReplaceTargetCache(),
		limit:     limit,
		mu:        sync.Mutex{},

		limitReported: false,
	}
}

// LocalReplaceTargets finds the directories named by local replacements in go.mod.
//
// Takes projectRoot (string) which holds go.mod.
//
// Returns []string which lists absolute replacement directories, or is empty when go.mod
// is missing, unreadable or invalid.
func (w *ReplaceClosureWatch) LocalReplaceTargets(ctx context.Context, projectRoot string) []string {
	return w.targets.targetsOf(ctx, projectRoot)
}

// Attach sets the running watcher for future requests.
//
// Takes watcher (FlatDirectoryWatcher) which installs the watches.
//
// Concurrency: The watcher can be replaced while other callers check coverage.
func (w *ReplaceClosureWatch) Attach(watcher FlatDirectoryWatcher) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.watcher = watcher
}

// WatchReplaceDirectories watches direct entries and reinstalls lost directory watches.
//
// Requests before Attach have no effect. Requests beyond the limit leave directories
// unwatched, so builds continue to scan them. The first refusal logs
// ErrReplaceWatchLimit.
//
// Takes directories ([]string) which are the directories to watch.
//
// Concurrency: Directories are reserved under the mutex and watches are installed after
// releasing it.
func (w *ReplaceClosureWatch) WatchReplaceDirectories(ctx context.Context, directories []string) {
	ctx, l := logger_domain.From(ctx, log)
	w.mu.Lock()
	watcher := w.watcher
	if watcher == nil {
		w.mu.Unlock()
		return
	}
	var missing []string
	refused := 0
	for _, directory := range directories {
		if _, accepted := w.requested[directory]; !accepted {
			if len(w.requested) >= w.limit {
				refused++
				continue
			}
			w.requested[directory] = struct{}{}
		}
		if !watcher.WatchesDirectory(directory) {
			missing = append(missing, directory)
		}
	}
	reportLimit := refused > 0 && !w.limitReported
	w.limitReported = w.limitReported || refused > 0
	w.mu.Unlock()
	if reportLimit {
		l.Warn(ctx, "Replace-target directories beyond the watch limit are not watched; the type universe keeps walking their targets",
			logger_domain.Int("limit", w.limit),
			logger_domain.Int("refused", refused),
			logger_domain.Error(ErrReplaceWatchLimit))
	}
	if len(missing) == 0 {
		return
	}
	if err := watcher.WatchDirectoriesFlat(ctx, missing); err != nil {
		l.Warn(ctx, "Could not watch every replace-target package directory; the type universe keeps walking their targets",
			logger_domain.Int("directories", len(missing)),
			logger_domain.Error(err))
	}
}

// Covers reports whether the watcher's directory watches include the path's parent.
//
// Takes path (string) which is the path to check.
//
// Returns bool which is true when the path's directory is watched.
//
// Concurrency: The current watcher is read under the mutex.
func (w *ReplaceClosureWatch) Covers(path string) bool {
	w.mu.Lock()
	watcher := w.watcher
	w.mu.Unlock()
	return watcher != nil && watcher.WatchesDirectory(filepath.Dir(path))
}

// readReplaceTargets reads and parses go.mod for its directory replacements.
//
// Takes sandbox (safedisk.Sandbox) which is rooted at the module.
// Takes projectRoot (string) which resolves relative replacement directories.
//
// Returns []string which lists the absolute directories.
// Returns error when go.mod cannot be read or parsed.
func readReplaceTargets(sandbox safedisk.Sandbox, projectRoot string) ([]string, error) {
	content, err := sandbox.ReadFile("go.mod")
	if err != nil {
		return nil, fmt.Errorf("reading go.mod: %w", err)
	}
	parsed, err := modfile.Parse("go.mod", content, nil)
	if err != nil {
		return nil, fmt.Errorf("parsing go.mod: %w", err)
	}
	var targets []string
	for _, replacement := range parsed.Replace {
		target := replacement.New.Path
		if !modfile.IsDirectoryPath(target) {
			continue
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(projectRoot, target)
		}
		targets = append(targets, filepath.Clean(target))
	}
	return targets, nil
}
