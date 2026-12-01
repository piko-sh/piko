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

package sourceset_domain

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"piko.sh/piko/wdk/clock"
)

const (
	// defaultSourceIndexReindexInterval is how often Run rebuilds the index when no interval
	// is given.
	defaultSourceIndexReindexInterval = 10 * time.Minute

	// rootsVersionMultiplier mixes per-directory versions into one combined version.
	rootsVersionMultiplier = 31
)

// SourceIndex tracks source sets and change stamps for project roots.
//
// The owner declares watcher coverage and reports changes. Paths outside that coverage
// require filesystem checks. Callers may query and update the index concurrently.
type SourceIndex struct {
	// treeFor opens the source tree of a project root.
	treeFor func(baseDir string) SourceTreePort

	// clock drives the periodic re-index.
	clock clock.Clock

	// covers identifies paths with complete change reporting, or is nil for no coverage.
	covers func(path string) bool

	// roots holds each walked project root's sources.
	roots map[string]*indexedRoot

	// stamps holds each known file's change stamp, indexed by directory.
	stamps stampTable

	// rootVersions holds a change counter per directory a consumer asked about, bumped by
	// every change reported beneath it.
	rootVersions map[string]uint64

	// journal records the files reported changed, for ChangesSince.
	journal changeJournal

	// mu guards the index's mutable state.
	mu sync.Mutex

	// version increases on every reported change.
	version uint64

	// nextStamp is the next stamp to assign.
	nextStamp uint64

	// walks counts project walks.
	walks uint64

	// reindexes counts calls to Reindex.
	reindexes uint64

	// forgottenStamps counts stamps dropped by additions and removals.
	forgottenStamps uint64

	// walkPerUse makes every Sources call walk, while the owner does not report every
	// addition in the project.
	walkPerUse bool
}

// indexedRoot is one project root's walked sources.
type indexedRoot struct {
	// members holds the absolute paths of every file in sources.
	members map[string]struct{}

	// sources is the last walk's result.
	sources ProjectSources

	// generation increases whenever the root is marked stale, so a walk that raced with a
	// change does not install an out-of-date result.
	generation uint64

	// walked is true once sources holds a walk at the current generation.
	walked bool
}

// SourceIndexStats reports a source index's work.
type SourceIndexStats struct {
	// Walks counts project walks since creation.
	Walks uint64

	// Reindexes counts full re-indexes since creation.
	Reindexes uint64

	// ForgottenStamps counts stamps dropped because a file or directory was added or removed
	// at or above them.
	ForgottenStamps uint64

	// TrackedFiles is the number of files holding a stamp.
	TrackedFiles int
}

// SourceIndexOption configures a SourceIndex.
type SourceIndexOption func(*SourceIndex)

// WithSourceIndexClock sets the clock that drives the periodic re-index.
//
// Takes indexClock (clock.Clock) which supplies tickers.
//
// Returns SourceIndexOption which applies the clock.
func WithSourceIndexClock(indexClock clock.Clock) SourceIndexOption {
	return func(index *SourceIndex) {
		index.clock = indexClock
	}
}

// NewSourceIndex creates an empty index.
//
// Takes treeFor (func(baseDir string) SourceTreePort) which opens a project root's source
// tree for a walk.
// Takes options (...SourceIndexOption) which configure the index.
//
// Returns *SourceIndex which walks each root on first use.
func NewSourceIndex(treeFor func(baseDir string) SourceTreePort, options ...SourceIndexOption) *SourceIndex {
	index := &SourceIndex{
		treeFor:         treeFor,
		clock:           clock.RealClock(),
		covers:          nil,
		roots:           make(map[string]*indexedRoot),
		stamps:          newStampTable(),
		rootVersions:    make(map[string]uint64),
		journal:         changeJournal{changes: nil, floor: 0},
		mu:              sync.Mutex{},
		version:         0,
		nextStamp:       1,
		walks:           0,
		reindexes:       0,
		forgottenStamps: 0,
		walkPerUse:      true,
	}
	for _, option := range options {
		option(index)
	}
	return index
}

// SetCoverage declares which changes the owner reports.
//
// Each call invalidates cached walks and file stamps.
//
// Takes covers (func(path string) bool) which identifies paths with complete change
// reporting. A nil callback covers no paths.
// Takes reportsAdditions (bool) which reports whether the owner tracks all additions and
// removals under each indexed root.
//
// Concurrency: The index calls covers while holding its lock. The callback must return
// promptly without blocking or calling back into the index.
func (x *SourceIndex) SetCoverage(covers func(path string) bool, reportsAdditions bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.covers = covers
	x.walkPerUse = !reportsAdditions
	x.stamps.clear()
	for root := range x.rootVersions {
		x.rootVersions[root]++
	}
	for _, root := range x.roots {
		root.generation++
		root.walked = false
	}
	x.version++
	x.journal.reset(x.version)
}

// RootsVersion returns a number that changes whenever any change is reported beneath the
// given directories, when the owner reports every change there.
//
// Tracking begins with the first query. Read the version before and after scanning the
// directories to detect reported changes.
//
// Takes roots ([]string) which are the directories, such as local replace targets.
//
// Returns uint64 which is the combined version.
// Returns bool which is false when any directory is not fully covered, so the caller must
// check the directories itself.
//
// Concurrency: The index lock protects change stamps and source sets.
func (x *SourceIndex) RootsVersion(roots []string) (uint64, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.covers == nil || x.walkPerUse {
		return 0, false
	}
	var combined uint64
	for _, root := range roots {
		if !x.covers(filepath.Join(root, "probe.go")) {
			return 0, false
		}
		version, tracked := x.rootVersions[root]
		if !tracked {
			x.rootVersions[root] = 0
		}
		combined = combined*rootsVersionMultiplier + version + 1
	}
	return combined, true
}

// Version returns a number that increases on every reported change.
//
// Returns uint64 which is the current version.
//
// Concurrency: The index lock protects change stamps and source sets.
func (x *SourceIndex) Version() uint64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.version
}

// ChangesSince returns the files reported changed after a version, so a consumer whose
// state reflects that version can update only those files.
//
// Only content changes can be replayed. Additions, removals, reindexing, coverage changes
// or an expired history require a full comparison.
//
// Takes base (uint64) which is the version the consumer's state reflects.
//
// Returns []string which lists each changed file once.
// Returns uint64 which is the current version the answer extends to.
// Returns bool which is false when the changes since base are not known.
//
// Concurrency: The index lock protects change stamps and source sets.
func (x *SourceIndex) ChangesSince(base uint64) ([]string, uint64, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	paths, ok := x.journal.since(base, x.version)
	return paths, x.version, ok
}

// Stamp returns a file's change stamp when the index vouches for it.
//
// Only files in a walked root's source sets are vouched for, since only their changes are
// reported to the index. Any other file must be checked on disk.
//
// Takes path (string) which is the file's absolute path.
//
// Returns uint64 which changes whenever the file is reported changed.
// Returns bool which is false when the index does not vouch for the file.
//
// Concurrency: The index lock protects change stamps and source sets.
func (x *SourceIndex) Stamp(path string) (uint64, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.covers == nil || !x.covers(path) || !x.isMemberLocked(path) {
		return 0, false
	}
	if stamp, ok := x.stamps.get(path); ok {
		return stamp, true
	}
	return x.assignStampLocked(path), true
}

// Sources returns a project root's Go sources and components.
//
// A root is walked on first use, after a reported addition or removal, and on every use
// when coverage does not include additions.
//
// Takes baseDir (string) which is the project root.
//
// Returns ProjectSources which lists the root's sources relative to it, or nothing when
// the root is not a directory.
// Returns error when the walk fails.
//
// Concurrency: The directory walk runs outside the index lock.
func (x *SourceIndex) Sources(baseDir string) (ProjectSources, error) {
	x.mu.Lock()
	root := x.rootLocked(baseDir)
	if root.walked && !x.walkPerUse {
		sources := root.sources
		x.mu.Unlock()
		return sources, nil
	}
	generation := root.generation
	x.walks++
	x.mu.Unlock()

	sources, err := collectRootSources(x.treeFor(baseDir))
	if err != nil {
		return ProjectSources{}, err
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	if root.generation == generation || x.walkPerUse {
		root.sources = sources
		root.members = memberSet(baseDir, sources)
		root.walked = true
	}
	return sources, nil
}

// FileChanged records that a file's content changed.
//
// A file a walked root lists gets a fresh stamp. Any other file's stamp is forgotten, so
// it gets a fresh one if it is ever vouched for, and the stamps never hold more than the
// walked roots' files.
//
// Takes path (string) which is the file's absolute path.
//
// Concurrency: The index lock protects change stamps and source sets.
func (x *SourceIndex) FileChanged(path string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.restampLocked(path)
	x.bumpRootsLocked(path)
	x.version++
	x.journal.record(path, x.version)
}

// FileAddedOrRemoved records that a file or directory appeared, disappeared or was
// renamed, so every root containing it is walked again on next use and every stamp
// beneath it is forgotten, to be assigned afresh when next vouched for.
//
// The work is proportional to the stamps beneath the path, not to every stamp held.
//
// Takes path (string) which is the absolute path of the entry.
//
// Concurrency: The index lock protects change stamps and source sets.
func (x *SourceIndex) FileAddedOrRemoved(path string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for baseDir, root := range x.roots {
		if isWithin(baseDir, path) {
			root.generation++
			root.walked = false
		}
	}
	x.forgottenStamps += x.stamps.forgetBeneath(filepath.Clean(path))
	x.bumpRootsLocked(path)
	x.version++
	x.journal.reset(x.version)
}

// Reindex forgets every walk and stamp, so the next use walks again and every consumer
// hash is recomputed.
//
// Concurrency: The index lock protects change stamps and source sets.
func (x *SourceIndex) Reindex() {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, root := range x.roots {
		root.generation++
		root.walked = false
	}
	x.stamps.clear()
	for root := range x.rootVersions {
		x.rootVersions[root]++
	}
	x.reindexes++
	x.version++
	x.journal.reset(x.version)
}

// Run re-indexes at every interval until ctx is cancelled.
//
// Takes interval (time.Duration) which is the period. Nonpositive intervals select the
// default.
func (x *SourceIndex) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = defaultSourceIndexReindexInterval
	}
	ticker := x.clock.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C():
			x.Reindex()
		}
	}
}

// Stats returns the index's work counters.
//
// Returns SourceIndexStats which holds the counters.
//
// Concurrency: The index lock protects change stamps and source sets.
func (x *SourceIndex) Stats() SourceIndexStats {
	x.mu.Lock()
	defer x.mu.Unlock()
	return SourceIndexStats{Walks: x.walks, Reindexes: x.reindexes, ForgottenStamps: x.forgottenStamps, TrackedFiles: x.stamps.len()}
}

// bumpRootsLocked advances the version of every tracked directory containing path. The
// caller holds mu.
//
// Takes path (string) which is the changed entry.
func (x *SourceIndex) bumpRootsLocked(path string) {
	for root := range x.rootVersions {
		if isWithin(root, path) || isWithin(path, root) {
			x.rootVersions[root]++
		}
	}
}

// rootLocked returns a root's entry, creating an unwalked one. The caller holds mu.
//
// Takes baseDir (string) which is the project root.
//
// Returns *indexedRoot which is the root's entry.
func (x *SourceIndex) rootLocked(baseDir string) *indexedRoot {
	root, ok := x.roots[baseDir]
	if !ok {
		root = &indexedRoot{sources: ProjectSources{GoFiles: nil, PKFiles: nil}, members: nil, generation: 0, walked: false}
		x.roots[baseDir] = root
	}
	return root
}

// isMemberLocked reports whether a walked root lists path. The caller holds mu.
//
// Takes path (string) which is the file's absolute path.
//
// Returns bool which is true when a walked root lists the file.
func (x *SourceIndex) isMemberLocked(path string) bool {
	for _, root := range x.roots {
		if !root.walked {
			continue
		}
		if _, ok := root.members[path]; ok {
			return true
		}
	}
	return false
}

// restampLocked gives a walked root's file a fresh stamp and forgets any other file's
// stamp. The caller holds mu.
//
// Takes path (string) which is the file's absolute path.
func (x *SourceIndex) restampLocked(path string) {
	if x.isMemberLocked(path) {
		x.assignStampLocked(path)
		return
	}
	x.stamps.forget(path)
}

// assignStampLocked gives a file a fresh stamp. The caller holds mu.
//
// Takes path (string) which is the file's absolute path.
//
// Returns uint64 which is the new stamp.
func (x *SourceIndex) assignStampLocked(path string) uint64 {
	stamp := x.nextStamp
	x.nextStamp++
	x.stamps.set(path, stamp)
	return stamp
}

// collectRootSources walks a root, returning no sources when it is not a directory.
//
// Takes tree (SourceTreePort) which reads the root.
//
// Returns ProjectSources which lists the root's sources.
// Returns error when the walk fails.
func collectRootSources(tree SourceTreePort) (ProjectSources, error) {
	info, err := tree.Stat(".")
	if err != nil || !info.IsDir() {
		return ProjectSources{GoFiles: nil, PKFiles: nil}, nil
	}
	sources, err := CollectProjectSources(tree)
	if err != nil {
		return ProjectSources{}, fmt.Errorf("indexing project sources: %w", err)
	}
	return sources, nil
}

// memberSet returns the absolute paths of a root's sources.
//
// Takes baseDir (string) which is the root.
// Takes sources (ProjectSources) which lists its sources relative to it.
//
// Returns map[string]struct{} which holds each absolute path.
func memberSet(baseDir string, sources ProjectSources) map[string]struct{} {
	members := make(map[string]struct{}, len(sources.GoFiles)+len(sources.PKFiles))
	for _, relPath := range sources.GoFiles {
		members[filepath.Join(baseDir, filepath.FromSlash(relPath))] = struct{}{}
	}
	for _, relPath := range sources.PKFiles {
		members[filepath.Join(baseDir, filepath.FromSlash(relPath))] = struct{}{}
	}
	return members
}

// isWithin reports whether path is directory or lies beneath it.
//
// Takes directory (string) which is the containing directory.
// Takes path (string) which is the path to test.
//
// Returns bool which is true when path is directory or beneath it.
func isWithin(directory, path string) bool {
	if path == directory {
		return true
	}
	directory = strings.TrimSuffix(directory, string(filepath.Separator))
	return len(path) > len(directory) && path[len(directory)] == filepath.Separator && strings.HasPrefix(path, directory)
}
