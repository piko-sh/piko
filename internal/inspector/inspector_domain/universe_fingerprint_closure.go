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
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

const (
	// maxReplaceClosureDirectories limits the watched package directories per module root.
	// Beyond this limit every use walks the local replacements.
	maxReplaceClosureDirectories = 2048

	// maxReplaceClosureRoots bounds the module roots whose replace closures are kept. A root
	// beyond it is never trusted, so its replace targets are walked on every use.
	maxReplaceClosureRoots = maxUniverseMemoEntries

	// maxUntrustedFingerprints bounds the fingerprints remembered for unknown replacement
	// closures. Exceeding the bound disables watch-based validation for that module root.
	maxUntrustedFingerprints = 64
)

// replaceTrust is a replace-target change version taken before a walk confirmed a memo
// entry's replace digest.
type replaceTrust struct {
	// version is the change version of the watched set.
	version uint64

	// generation is the module root's replace closure generation the watched set was derived
	// from.
	generation uint64

	// versioned is true when the change source vouched for the whole watched set.
	versioned bool
}

// replaceClosureState records the local replacement package directories loaded for one
// module root.
type replaceClosureState struct {
	// added maps each directory to the generation that added it.
	added map[string]uint64

	// untrusted holds the fingerprints a type build with an unknown replace closure was
	// served under. A memo entry with one of them is never trusted.
	untrusted map[string]struct{}

	// generation increases whenever a directory is added.
	generation uint64

	// overflow is true once the closure or the untrusted set passed its bound. The root is
	// then never trusted.
	overflow bool
}

// replaceClosures keeps the replace closure of every module root. A closure only grows,
// so whatever a build loaded stays watched for as long as its results can be served.
type replaceClosures struct {
	// roots maps module roots to their closures.
	roots map[string]*replaceClosureState

	// generation is the last generation handed out, shared by every root so that a
	// generation is never reused.
	generation uint64

	// mu guards roots and generation.
	mu sync.Mutex
}

// newReplaceClosures creates an empty set of closures.
//
// Returns *replaceClosures which knows no closure.
func newReplaceClosures() *replaceClosures {
	return &replaceClosures{roots: make(map[string]*replaceClosureState), generation: 0, mu: sync.Mutex{}}
}

// stateLocked returns a module root's closure while the caller holds mu, without adding
// one.
//
// Takes moduleRoot (string) which selects the module.
//
// Returns *replaceClosureState which is the root's closure, or nil when it has none.
// Returns bool which is false for an overflowed closure or a missing root when the table
// is full.
func (c *replaceClosures) stateLocked(moduleRoot string) (*replaceClosureState, bool) {
	if state, ok := c.roots[moduleRoot]; ok {
		return state, !state.overflow
	}
	return nil, len(c.roots) < maxReplaceClosureRoots
}

// addStateLocked finds or adds a module root's closure while the caller holds mu.
//
// Takes moduleRoot (string) which selects the module.
//
// Returns *replaceClosureState which is the closure, or nil when the root table is full
// and has no entry for moduleRoot.
// Returns bool which is false when the root may not be trusted, either because its
// closure overflowed or because maxReplaceClosureRoots is reached and none was added.
func (c *replaceClosures) addStateLocked(moduleRoot string) (*replaceClosureState, bool) {
	state, trustable := c.stateLocked(moduleRoot)
	if state != nil || !trustable {
		return state, trustable
	}
	state = &replaceClosureState{
		added:      make(map[string]uint64),
		untrusted:  make(map[string]struct{}),
		generation: 0,
		overflow:   false,
	}
	c.roots[moduleRoot] = state
	return state, true
}

// markOverflowed stops trusting a closure for good and releases what it recorded.
func (s *replaceClosureState) markOverflowed() {
	s.overflow = true
	s.added = nil
	s.untrusted = nil
}

// record adds directories to a module root's closure.
//
// Takes moduleRoot (string) which selects the module.
// Takes directories ([]string) which a build loaded.
//
// Concurrency: The closure lock protects directory sets and their generations.
func (c *replaceClosures) record(moduleRoot string, directories []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state, trustable := c.addStateLocked(moduleRoot)
	if !trustable {
		return
	}
	grew := false
	for _, directory := range directories {
		if _, known := state.added[directory]; known {
			continue
		}
		if len(state.added) >= maxReplaceClosureDirectories {
			state.markOverflowed()
			return
		}
		if !grew {
			c.generation++
			state.generation = c.generation
			grew = true
		}
		state.added[directory] = state.generation
	}
}

// snapshot returns a module root's closure for watching.
//
// Takes moduleRoot (string) which selects the module.
//
// Returns []string which lists the closure's directories, sorted.
// Returns uint64 which is the closure's generation.
// Returns bool which is false when the root may not be trusted.
//
// Concurrency: The closure lock protects directory sets and their generations.
func (c *replaceClosures) snapshot(moduleRoot string) ([]string, uint64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state, trustable := c.stateLocked(moduleRoot)
	if !trustable {
		return nil, 0, false
	}
	if state == nil {
		return nil, 0, true
	}
	return slices.Sorted(maps.Keys(state.added)), state.generation, true
}

// generationOf returns a module root's closure generation and whether a fingerprint may
// be trusted.
//
// Takes moduleRoot (string) which selects the module.
// Takes fingerprint (string) which is the memo entry's fingerprint.
//
// Returns uint64 which is the closure's generation.
// Returns bool which is false when the root or the fingerprint may not be trusted.
//
// Concurrency: The closure lock protects directory sets and their generations.
func (c *replaceClosures) generationOf(moduleRoot, fingerprint string) (uint64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state, trustable := c.stateLocked(moduleRoot)
	if !trustable {
		return 0, false
	}
	if state == nil {
		return 0, true
	}
	_, untrusted := state.untrusted[fingerprint]
	return state.generation, !untrusted
}

// coveredAt reports whether every directory was in a module root's closure at a
// generation.
//
// Takes moduleRoot (string) which selects the module.
// Takes directories ([]string) which are the directories to check.
// Takes generation (uint64) which is the generation of the trust.
//
// Returns bool which is true when each directory was added no later than generation and
// the root may be trusted.
//
// Concurrency: The closure lock protects directory sets and their generations.
func (c *replaceClosures) coveredAt(moduleRoot string, directories []string, generation uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	state, trustable := c.stateLocked(moduleRoot)
	if !trustable {
		return false
	}
	if state == nil {
		return len(directories) == 0
	}
	for _, directory := range directories {
		added, known := state.added[directory]
		if !known || added > generation {
			return false
		}
	}
	return true
}

// partitionAt splits a module root's closure at two generations.
//
// Takes moduleRoot (string) which selects the module.
// Takes trusted (uint64) which is the generation a walk confirmed.
// Takes current (uint64) which is a later generation.
//
// Returns previous ([]string) which lists the directories added no later than trusted,
// sorted.
// Returns added ([]string) which lists the directories added after trusted and no later
// than current, sorted.
// Returns ok (bool) which is false when the root may not be trusted.
//
// Concurrency: The closure lock protects directory sets and their generations.
func (c *replaceClosures) partitionAt(moduleRoot string, trusted, current uint64) (previous, added []string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state, trustable := c.stateLocked(moduleRoot)
	if !trustable {
		return nil, nil, false
	}
	if state == nil {
		return nil, nil, true
	}
	for directory, generation := range state.added {
		switch {
		case generation <= trusted:
			previous = append(previous, directory)
		case generation <= current:
			added = append(added, directory)
		}
	}
	slices.Sort(previous)
	slices.Sort(added)
	return previous, added, true
}

// distrust records that a build with an unknown replace closure was served under a
// fingerprint, so a memo entry with it is never trusted again.
//
// Takes moduleRoot (string) which selects the module.
// Takes fingerprint (string) which is the fingerprint the build was served under.
//
// Concurrency: The closure lock protects directory sets and their generations.
func (c *replaceClosures) distrust(moduleRoot, fingerprint string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state, trustable := c.addStateLocked(moduleRoot)
	if !trustable {
		return
	}
	if _, known := state.untrusted[fingerprint]; known {
		return
	}
	if len(state.untrusted) >= maxUntrustedFingerprints {
		state.markOverflowed()
		return
	}
	state.untrusted[fingerprint] = struct{}{}
}

// admitReplaceClosure verifies that a persisted build's replacement directories match the
// cached universe fingerprint.
//
// For newly discovered directories, it checks their contents against the original walk
// when watch coverage is complete. Otherwise it walks the targets again. A changed digest
// invalidates the entry. A build with unrecorded directories disables later reuse based
// only on watch coverage.
//
// Takes config (inspector_dto.Config) which is the loader configuration.
// Takes universe (inspector_dto.UniverseKey) which is the key the build was found under,
// or zero when the key was computed from the memo.
// Takes directories ([]string) which are the build's replace-target package directories.
// Takes recorded (bool) which is false when the build did not record its directories.
//
// Returns bool which is true when the build may be served.
func (f *UniverseFingerprinter) admitReplaceClosure(
	ctx context.Context,
	config inspector_dto.Config,
	universe inspector_dto.UniverseKey,
	directories []string,
	recorded bool,
) bool {
	if recorded {
		f.closures.record(config.BaseDir, directories)
	}
	if f.settings.replaceVersions == nil {
		return true
	}
	entry, ok := f.currentEntry(ctx, config)
	if !ok || (!universe.IsZero() && universe.Fingerprint != entry.fingerprint) {
		return false
	}
	if len(entry.replaceTargets) == 0 {
		return true
	}
	if !entry.trust.versioned {
		if !recorded {
			f.closures.distrust(config.BaseDir, entry.fingerprint)
		}
		return true
	}
	if recorded && f.closures.coveredAt(config.BaseDir, directories, entry.trust.generation) {
		return true
	}
	if !recorded {
		f.closures.distrust(config.BaseDir, entry.fingerprint)
		return f.confirmByWalk(ctx, config.BaseDir, entry)
	}
	if f.confirmGrowthByRecheck(ctx, config.BaseDir, entry) {
		return true
	}
	return f.confirmByWalk(ctx, config.BaseDir, entry)
}

// confirmGrowthByRecheck verifies newly watched replacement directories against the
// original walk.
//
// The old set's change version must still match. Watches start before the new directories
// are reread so later changes remain visible. Incomplete walk data requires a full walk.
//
// Takes moduleRoot (string) which selects the module.
// Takes entry (universeMemoEntry) which is the trusted memo entry.
//
// Returns bool which is true when the entry is now trusted for the grown closure.
func (f *UniverseFingerprinter) confirmGrowthByRecheck(ctx context.Context, moduleRoot string, entry universeMemoEntry) bool {
	if len(entry.directoryDigests) == 0 || !entry.trust.versioned {
		return false
	}
	previous, _, trustable := f.closures.partitionAt(moduleRoot, entry.trust.generation, entry.trust.generation)
	if !trustable {
		return false
	}
	version, ok := f.settings.replaceVersions.RootsVersion(watchedReplaceSet(entry.replaceTargets, previous))
	if !ok || version != entry.trust.version {
		return false
	}
	trust := f.takeReplaceTrust(ctx, moduleRoot, entry.replaceTargets)
	if !trust.versioned {
		return false
	}
	_, added, trustable := f.closures.partitionAt(moduleRoot, entry.trust.generation, trust.generation)
	if !trustable {
		return false
	}
	for _, directory := range added {
		walked, read := entry.directoryDigests[directory]
		if !read {
			return false
		}
		current, err := replaceDirectoryDigest(directory)
		if err != nil || current != walked {
			return false
		}
	}
	f.closureRechecks.Add(1)
	f.memo.trust(moduleRoot, entry, trust)
	return true
}

// currentEntry returns the module's memo entry, computing it when there is none.
//
// Takes config (inspector_dto.Config) which is the loader configuration.
//
// Returns universeMemoEntry which is the current entry.
// Returns bool which is false when the entry cannot be computed.
func (f *UniverseFingerprinter) currentEntry(ctx context.Context, config inspector_dto.Config) (universeMemoEntry, bool) {
	stamp, err := f.stampOf(config)
	if err != nil {
		return universeMemoEntry{}, false
	}
	if entry, ok := f.memo.lookup(config.BaseDir, stamp); ok {
		return entry, true
	}
	if _, err := f.UniverseKey(ctx, config); err != nil {
		return universeMemoEntry{}, false
	}
	return f.memo.lookup(config.BaseDir, stamp)
}

// confirmByWalk walks a memo entry's replace targets and trusts the entry again when its
// digest is unchanged, or drops it otherwise.
//
// Takes moduleRoot (string) which selects the module.
// Takes entry (universeMemoEntry) which is the entry to confirm.
//
// Returns bool which is true when the digest is unchanged.
func (f *UniverseFingerprinter) confirmByWalk(ctx context.Context, moduleRoot string, entry universeMemoEntry) bool {
	trust := f.takeReplaceTrust(ctx, moduleRoot, entry.replaceTargets)
	digest, err := f.replaceDigest(ctx, entry.replaceTargets)
	if err != nil || digest != entry.replaceDigest {
		f.memo.forget(moduleRoot, entry.fingerprint)
		return false
	}
	f.memo.trust(moduleRoot, entry, trust)
	return true
}

// takeReplaceTrust samples the change version for replacement roots and loaded package
// directories, registering missing watches before sampling again.
//
// Takes moduleRoot (string) which selects the module.
// Takes targets ([]string) which are the module's replace targets.
//
// Returns replaceTrust which is unversioned when the set is not watched.
func (f *UniverseFingerprinter) takeReplaceTrust(ctx context.Context, moduleRoot string, targets []string) replaceTrust {
	unversioned := replaceTrust{version: 0, generation: 0, versioned: false}
	if f.settings.replaceVersions == nil || len(targets) == 0 {
		return unversioned
	}
	directories, generation, trustable := f.closures.snapshot(moduleRoot)
	if !trustable {
		return unversioned
	}
	watched := watchedReplaceSet(targets, directories)
	version, ok := f.settings.replaceVersions.RootsVersion(watched)
	if !ok {
		watcher, watches := f.settings.replaceVersions.(ReplaceDirectoryWatcherPort)
		if !watches {
			return unversioned
		}
		watcher.WatchReplaceDirectories(ctx, watched)
		version, ok = f.settings.replaceVersions.RootsVersion(watched)
		if !ok {
			return unversioned
		}
	}
	return replaceTrust{version: version, generation: generation, versioned: true}
}

// replaceTargetsUnchanged checks whether the watched replacement set still has the
// version recorded by the last confirming walk.
//
// Takes moduleRoot (string) which selects the module.
// Takes entry (universeMemoEntry) which is the memo entry.
//
// Returns bool which is true when the closure has not grown and the change version still
// matches.
func (f *UniverseFingerprinter) replaceTargetsUnchanged(moduleRoot string, entry universeMemoEntry) bool {
	if !entry.trust.versioned || f.settings.replaceVersions == nil {
		return false
	}
	generation, trusted := f.closures.generationOf(moduleRoot, entry.fingerprint)
	if !trusted || generation != entry.trust.generation {
		return false
	}
	directories, generation, trustable := f.closures.snapshot(moduleRoot)
	if !trustable || generation != entry.trust.generation {
		return false
	}
	version, ok := f.settings.replaceVersions.RootsVersion(watchedReplaceSet(entry.replaceTargets, directories))
	return ok && version == entry.trust.version
}

// watchedReplaceSet lists replacement module roots and loaded package directories for
// nonrecursive watches.
//
// Takes targets ([]string) which are the replace targets.
// Takes directories ([]string) which are the closure directories.
//
// Returns []string which holds the directories, sorted and without duplicates.
func watchedReplaceSet(targets, directories []string) []string {
	watched := slices.Concat(targets, directories)
	slices.Sort(watched)
	return slices.Compact(watched)
}

// replaceClosureOf returns the directories of the loaded packages that belong to local
// replace targets, following every import.
//
// Takes loaded ([]*packages.Package) which are the load's packages.
//
// Returns []string which holds the directories, sorted and without duplicates.
func replaceClosureOf(loaded []*packages.Package) []string {
	seen := make(map[*packages.Package]struct{}, len(loaded))
	directories := make(map[string]struct{})
	pending := slices.Clone(loaded)
	for len(pending) > 0 {
		pkg := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if pkg == nil {
			continue
		}
		if _, visited := seen[pkg]; visited {
			continue
		}
		seen[pkg] = struct{}{}
		if pkg.Module != nil && isLocalReplace(pkg.Module) {
			if directory := packageDirectory(pkg); directory != "" {
				directories[directory] = struct{}{}
			}
		}
		for _, imported := range pkg.Imports {
			pending = append(pending, imported)
		}
	}
	return slices.Sorted(maps.Keys(directories))
}

// packageDirectory uses the directory of the package's first Go file, or derives the
// directory from the replacement root and package path.
//
// Takes pkg (*packages.Package) which belongs to a locally replaced module.
//
// Returns string which is the directory, empty when it cannot be derived.
func packageDirectory(pkg *packages.Package) string {
	if len(pkg.GoFiles) > 0 {
		return filepath.Dir(pkg.GoFiles[0])
	}
	module := pkg.Module
	base := module.Dir
	if module.Replace != nil && module.Replace.Dir != "" {
		base = module.Replace.Dir
	}
	if base == "" {
		return ""
	}
	if pkg.PkgPath == module.Path {
		return filepath.Clean(base)
	}
	relative, inside := strings.CutPrefix(pkg.PkgPath, module.Path+"/")
	if !inside {
		return ""
	}
	return filepath.Join(base, filepath.FromSlash(relative))
}
