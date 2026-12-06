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

package quickpackages

import (
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cespare/xxhash/v2"
	"piko.sh/piko/wdk/clock"
)

// sessionFiles records the identity of every input file a session's root packages were
// checked from, so a reload can name the packages whose sources changed.
type sessionFiles struct {
	// overlay maps every overlay path to the hash of its content.
	overlay map[string]uint64

	// disk maps every root file read from disk to the identity of the bytes parsed.
	disk map[string]fileIdentity

	// excluded maps every Go file on disk in a root package directory that the build
	// excludes to the identity of the content the listing reflects, so a change to its build
	// constraints is seen. A zero identity is one the session could not vouch for.
	excluded map[string]fileIdentity

	// owner maps every root file to its package's import path.
	owner map[string]string

	// directories maps every root package directory to its sorted Go file names on disk.
	directories map[string][]string

	// packageNames maps every root package directory to the package's name, so a test file
	// there can be checked without listing.
	packageNames map[string]string

	// directoryRoots maps every root package directory to the root's import path.
	directoryRoots map[string]string
}

// fileChanges is what one comparison of a request's inputs found.
type fileChanges struct {
	// changed holds the import paths of roots whose sources changed.
	changed map[string]bool

	// reselect holds the import paths of roots whose file set may have changed, because a Go
	// file in their directory was added, removed or had its build constraints edited.
	reselect map[string]bool
}

// diskScope names the files on disk a comparison reads, or is nil to compare every
// recorded file and directory.
type diskScope map[string]struct{}

// seedFiles carries what a session's file identities are recorded from.
type seedFiles struct {
	// listedAt is when the listing the session was built from was taken.
	listedAt time.Time

	// overlay holds the seed's in-memory files.
	overlay map[string][]byte

	// parsed identifies every file the load parsed.
	parsed map[string]fileIdentity

	// excluded holds the identities of excluded files already known to match the listing,
	// carried over by a rebuild, or nil.
	excluded map[string]fileIdentity

	// disk reads the excluded files the listing describes.
	disk diskAccess
}

// fileReader reads one file's contents.
type fileReader func(path string) ([]byte, error)

// diskAccess reads and stats the files a session compares.
type diskAccess struct {
	// readFile reads a file.
	readFile fileReader

	// statFile stats a file.
	statFile func(name string) (os.FileInfo, error)

	// clock supplies the time a stat is taken at.
	clock clock.Clock
}

// identify returns the identity of a file's current content, reading it only when its
// stat does not prove it unchanged since the previous identity.
//
// Takes path (string) which is the file path.
// Takes previous (fileIdentity) which is the file's recorded identity. Its zero value
// never proves anything.
//
// Returns fileIdentity which identifies the current content.
// Returns error when the file cannot be read.
func (d diskAccess) identify(path string, previous fileIdentity) (fileIdentity, error) {
	statTime := d.clock.Now()
	info, statErr := d.statFile(path)
	if statErr == nil && previous.sameStat(info) {
		return previous, nil
	}
	content, err := d.readFile(path)
	if err != nil {
		return fileIdentity{}, err
	}
	if statErr != nil {
		info = nil
	}
	return diskIdentity(content, info, statTime), nil
}

// read reads a file and identifies its content with the stat taken before the read.
//
// Takes path (string) which is the file path.
//
// Returns fileIdentity which identifies the content.
// Returns []byte which is the content.
// Returns error when the file cannot be read.
func (d diskAccess) read(path string) (fileIdentity, []byte, error) {
	statTime := d.clock.Now()
	info, statErr := d.statFile(path)
	content, err := d.readFile(path)
	if err != nil {
		return fileIdentity{}, nil, err
	}
	if statErr != nil {
		info = nil
	}
	return diskIdentity(content, info, statTime), content, nil
}

// readUnchangedSince identifies a file's content when its modification time proves it
// unchanged since a given time, which a stat on either side of the read must agree on.
//
// Takes path (string) which is the file path.
// Takes since (time.Time) which is the time the content must predate.
//
// Returns fileIdentity which identifies the content, or the zero identity when the file
// may have changed since then or cannot be read.
func (d diskAccess) readUnchangedSince(path string, since time.Time) fileIdentity {
	identity, _, err := d.read(path)
	if err != nil || !identity.trustStat || !identity.modTime.Before(since.Add(-racyModificationWindow)) {
		return fileIdentity{}
	}
	if info, statErr := d.statFile(path); statErr != nil || !identity.sameStat(info) {
		return fileIdentity{}
	}
	return identity
}

// recordSessionFiles records the identity of a seeded session's input files from the
// bytes the seeding load parsed, and checks that each root package directory still holds
// the Go files go list saw.
//
// Takes roots (map[string]*sessionRoot) which holds the root packages.
// Takes seed (seedFiles) which carries the overlay, the parsed identities and the
// excluded files' sources.
//
// Returns sessionFiles which holds the identities.
// Returns string which is the reason a session cannot be kept, or empty.
func recordSessionFiles(roots map[string]*sessionRoot, seed seedFiles) (sessionFiles, string) {
	files := sessionFiles{
		overlay:        make(map[string]uint64, len(seed.overlay)),
		disk:           make(map[string]fileIdentity),
		excluded:       make(map[string]fileIdentity),
		owner:          make(map[string]string),
		directories:    make(map[string][]string, len(roots)),
		packageNames:   make(map[string]string, len(roots)),
		directoryRoots: make(map[string]string, len(roots)),
	}
	for path, content := range seed.overlay {
		files.overlay[path] = xxhash.Sum64(content)
	}
	for pkgPath, root := range roots {
		if reason := files.recordRoot(pkgPath, root, seed); reason != "" {
			return files, reason
		}
	}
	return files, ""
}

// recordRoot records the identities of one root package's files and the Go files of its
// directories.
//
// Takes pkgPath (string) which is the root's import path.
// Takes root (*sessionRoot) which is the root.
// Takes seed (seedFiles) which carries the overlay, the parsed identities and the
// excluded files' sources.
//
// Returns string which is the reason a session cannot be kept, or empty.
func (f sessionFiles) recordRoot(pkgPath string, root *sessionRoot, seed seedFiles) string {
	f.packageNames[root.meta.directory] = root.meta.Name
	f.directoryRoots[root.meta.directory] = pkgPath
	for _, file := range root.meta.goFiles {
		f.owner[file] = pkgPath
		if _, inOverlay := seed.overlay[file]; inOverlay {
			continue
		}
		identity, ok := seed.parsed[file]
		if !ok {
			return reasonFileUnreadable
		}
		f.disk[file] = identity
	}
	for _, directory := range packageDirectories(root.meta.goFiles) {
		onDisk := goFileNames(directory)
		if directory == root.meta.directory && !slices.Equal(onDisk, listedOnDisk(directory, root.meta.directoryFiles, seed.overlay, onDisk)) {
			return reasonDirectoryChanged
		}
		f.directories[directory] = onDisk
	}
	f.recordExcluded(root.meta, seed)
	return ""
}

// recordExcluded records the identity of each excluded Go file on disk in a root's
// directory.
//
// Takes meta (*loaderPkg) which is the root's listing.
// Takes seed (seedFiles) which carries the known identities and reads the others.
func (f sessionFiles) recordExcluded(meta *loaderPkg, seed seedFiles) {
	for _, name := range meta.directoryFiles {
		path := filepath.Join(meta.directory, name)
		if _, owned := f.owner[path]; owned {
			continue
		}
		if _, inOverlay := seed.overlay[path]; inOverlay {
			continue
		}
		if identity, known := seed.excluded[path]; known {
			f.excluded[path] = identity
			continue
		}
		f.excluded[path] = seed.disk.readUnchangedSince(path, seed.listedAt)
	}
}

// listedOnDisk returns the listed Go files that exist on disk, excluding files supplied
// only by the overlay.
//
// Takes directory (string) which is the directory.
// Takes listed ([]string) which holds the sorted base names go list saw.
// Takes overlay (map[string][]byte) which holds the in-memory files.
// Takes onDisk ([]string) which holds the sorted base names on disk.
//
// Returns []string which holds the sorted base names.
func listedOnDisk(directory string, listed []string, overlay map[string][]byte, onDisk []string) []string {
	kept := make([]string, 0, len(listed))
	for _, name := range listed {
		_, inOverlay := overlay[filepath.Join(directory, name)]
		if _, found := slices.BinarySearch(onDisk, name); inOverlay && !found {
			continue
		}
		kept = append(kept, name)
	}
	return kept
}

// diff compares a request's inputs with the recorded ones.
//
// A root file moving into or out of the overlay, as an editor buffer opens or closes, is
// compared by content like any other edit. A Go file joining, leaving or changing among a
// root directory's excluded files marks the root for reselection. Only other files
// outside the root packages joining or leaving the overlay make the session stale.
//
// Takes overlay (map[string][]byte) which holds the request's in-memory files.
// Takes disk (diskAccess) which reads and stats files.
// Takes scope (diskScope) which names the files on disk that may have changed, or is nil
// to compare every recorded file and directory.
//
// Returns fileChanges which holds the changed roots and the roots to reselect.
// Returns sessionFiles which holds the request's identities, to commit after a successful
// reload.
// Returns string which is the reason the session cannot reload, or empty.
func (f sessionFiles) diff(overlay map[string][]byte, disk diskAccess, scope diskScope) (fileChanges, sessionFiles, string) {
	next := sessionFiles{
		overlay:        make(map[string]uint64, len(overlay)),
		disk:           f.nextDisk(overlay, scope),
		excluded:       f.excluded,
		owner:          f.owner,
		directories:    f.directories,
		packageNames:   f.packageNames,
		directoryRoots: f.directoryRoots,
	}
	found := fileChanges{changed: make(map[string]bool), reselect: make(map[string]bool)}
	if reason := f.diffOverlay(overlay, next, found); reason != "" {
		return found, next, reason
	}
	if reason := f.diffOverlayDepartures(overlay, disk, next, found); reason != "" {
		return found, next, reason
	}
	if reason := f.diffDisk(overlay, disk, scope, next.disk, found); reason != "" {
		return found, next, reason
	}
	f.diffExcluded(overlay, disk, scope, found)
	if scope != nil {
		return found, next, ""
	}
	return found, next, f.diffDirectories(found)
}

// nextDisk starts the disk identities of a request's comparison.
//
// Takes overlay (map[string][]byte) which holds the request's in-memory files.
// Takes scope (diskScope) which names the files the comparison reads, or is nil.
//
// Returns map[string]fileIdentity which is empty for a full comparison, or holds every
// recorded identity outside the overlay for a scoped one.
func (f sessionFiles) nextDisk(overlay map[string][]byte, scope diskScope) map[string]fileIdentity {
	if scope == nil {
		return make(map[string]fileIdentity, len(f.disk))
	}
	identities := maps.Clone(f.disk)
	for path := range overlay {
		delete(identities, path)
	}
	return identities
}

// previousHash returns the recorded hash of a file, from the overlay or disk.
//
// Takes path (string) which is the file path.
//
// Returns uint64 which is the hash.
// Returns bool which is false when the file was not recorded.
func (f sessionFiles) previousHash(path string) (uint64, bool) {
	if hash, ok := f.overlay[path]; ok {
		return hash, true
	}
	if identity, ok := f.disk[path]; ok {
		return identity.hash, true
	}
	return 0, false
}

// diffOverlay compares the request's overlay with the recorded files.
//
// Takes overlay (map[string][]byte) which holds the request's in-memory files.
// Takes next (sessionFiles) which receives the request's identities.
// Takes found (fileChanges) which receives the changed and reselected roots.
//
// Returns string which is the reason the session cannot reload, or empty.
func (f sessionFiles) diffOverlay(overlay map[string][]byte, next sessionFiles, found fileChanges) string {
	for path, content := range overlay {
		hash := xxhash.Sum64(content)
		next.overlay[path] = hash
		previous, known := f.previousHash(path)
		if known && hash == previous {
			continue
		}
		owner, isRootFile := f.owner[path]
		directoryRoot, inRootDirectory := f.directoryRoot(path)
		switch {
		case isRootFile && known:
			found.changed[owner] = true
		case f.listsTestFile(path, content):
		case inRootDirectory:
			found.reselect[directoryRoot] = true
		case !known:
			return reasonOverlaySetChanged
		default:
			return reasonUnlistedFileChanged
		}
	}
	return ""
}

// diffOverlayDepartures reads from disk the recorded overlay files the request's overlay
// no longer holds. Only root files and Go files of root directories may leave it.
//
// Takes overlay (map[string][]byte) which holds the request's in-memory files.
// Takes disk (diskAccess) which reads the files that left the overlay.
// Takes next (sessionFiles) which receives their identities.
// Takes found (fileChanges) which receives the changed and reselected roots.
//
// Returns string which is the reason the session cannot reload, or empty.
func (f sessionFiles) diffOverlayDepartures(overlay map[string][]byte, disk diskAccess, next sessionFiles, found fileChanges) string {
	for path, previous := range f.overlay {
		if _, kept := overlay[path]; kept {
			continue
		}
		owner, isRootFile := f.owner[path]
		if !isRootFile {
			if reason := f.diffNonRootDeparture(path, disk, found); reason != "" {
				return reason
			}
			continue
		}
		identity, err := disk.identify(path, fileIdentity{})
		if errors.Is(err, fs.ErrNotExist) {
			found.reselect[owner] = true
			continue
		}
		if err != nil {
			return reasonFileUnreadable
		}
		next.disk[path] = identity
		if identity.hash != previous {
			found.changed[owner] = true
		}
	}
	return ""
}

// diffNonRootDeparture compares a file outside the root packages that left the overlay.
//
// Takes path (string) which is the file's path.
// Takes disk (diskAccess) which reads the file.
// Takes found (fileChanges) which receives the reselected roots.
//
// Returns string which is the reason the session cannot reload, or empty when the file is
// a test file that leaves the listing as it was or a Go file of a root directory.
func (f sessionFiles) diffNonRootDeparture(path string, disk diskAccess, found fileChanges) string {
	if f.testFileOnDiskUnchanged(path, disk) {
		return ""
	}
	if directoryRoot, inRootDirectory := f.directoryRoot(path); inRootDirectory {
		found.reselect[directoryRoot] = true
		return ""
	}
	return reasonOverlaySetChanged
}

// diffDisk compares the root files read from disk with the recorded ones, re-reading only
// those whose stat does not prove them unchanged.
//
// Takes overlay (map[string][]byte) which holds the request's in-memory files. A file now
// in the overlay was compared by diffOverlay.
// Takes disk (diskAccess) which reads and stats files.
// Takes scope (diskScope) which names the files to compare, or is nil for all.
// Takes identities (map[string]fileIdentity) which receives the files' current
// identities.
// Takes found (fileChanges) which receives the changed and reselected roots.
//
// Returns string which is the reason the session cannot reload, or empty.
func (f sessionFiles) diffDisk(overlay map[string][]byte, disk diskAccess, scope diskScope, identities map[string]fileIdentity, found fileChanges) string {
	return visitRecorded(f.disk, scope, func(path string, previous fileIdentity) string {
		if _, inOverlay := overlay[path]; inOverlay {
			return ""
		}
		identity, err := disk.identify(path, previous)
		if errors.Is(err, fs.ErrNotExist) {
			delete(identities, path)
			found.reselect[f.owner[path]] = true
			return ""
		}
		if err != nil {
			return reasonFileUnreadable
		}
		identities[path] = identity
		if identity.hash != previous.hash {
			found.changed[f.owner[path]] = true
		}
		return ""
	})
}

// diffExcluded marks for reselection the roots whose excluded Go files on disk changed or
// went.
//
// Takes overlay (map[string][]byte) which holds the request's in-memory files. A file now
// in the overlay was compared by diffOverlay.
// Takes disk (diskAccess) which reads and stats files.
// Takes scope (diskScope) which names the files to compare, or is nil for all.
// Takes found (fileChanges) which receives the reselected roots.
func (f sessionFiles) diffExcluded(overlay map[string][]byte, disk diskAccess, scope diskScope, found fileChanges) {
	_ = visitRecorded(f.excluded, scope, func(path string, previous fileIdentity) string {
		if _, inOverlay := overlay[path]; inOverlay {
			return ""
		}
		identity, err := disk.identify(path, previous)
		if err != nil || identity.hash != previous.hash {
			found.reselect[f.directoryRoots[filepath.Dir(path)]] = true
		}
		return ""
	})
}

// diffDirectories marks for reselection the roots whose directory on disk gained or lost
// Go files.
//
// Takes found (fileChanges) which receives the reselected roots.
//
// Returns string which is the stale reason when a directory that is not a root's own
// changed, or empty.
func (f sessionFiles) diffDirectories(found fileChanges) string {
	for directory, names := range f.directories {
		if slices.Equal(goFileNames(directory), names) {
			continue
		}
		directoryRoot, isRootDirectory := f.directoryRoots[directory]
		if !isRootDirectory {
			return reasonDirectoryChanged
		}
		found.reselect[directoryRoot] = true
	}
	return ""
}

// directoryRoot returns the root whose directory holds a non-test Go file.
//
// Takes path (string) which is the file's path.
//
// Returns string which is the root's import path.
// Returns bool which is false when the file is not such a file.
func (f sessionFiles) directoryRoot(path string) (string, bool) {
	if !isListableGoFile(filepath.Base(path)) {
		return "", false
	}
	root, ok := f.directoryRoots[filepath.Dir(path)]
	return root, ok
}

// withReselected returns the identities with the reselected roots' new file sets, copying
// every map it changes.
//
// Takes reselected (map[string]*derivedRoot) which holds the reselected roots.
//
// Returns sessionFiles which owns the new files and records the excluded ones.
func (f sessionFiles) withReselected(reselected map[string]*derivedRoot) sessionFiles {
	if len(reselected) == 0 {
		return f
	}
	next := f
	next.owner = maps.Clone(f.owner)
	next.directories = maps.Clone(f.directories)
	next.excluded = maps.Clone(f.excluded)
	for path, root := range reselected {
		next.reselectRoot(path, root)
	}
	return next
}

// reselectRoot moves one reselected root's files into the identities, which must own
// copies of the maps it changes.
//
// Takes path (string) which is the root's import path.
// Takes root (*derivedRoot) which holds its previous and new file sets.
func (f sessionFiles) reselectRoot(path string, root *derivedRoot) {
	directory := root.meta.directory
	for _, file := range root.previous.goFiles {
		delete(f.owner, file)
		delete(f.disk, file)
	}
	for _, name := range root.previous.directoryFiles {
		delete(f.excluded, filepath.Join(directory, name))
	}
	for _, file := range root.meta.goFiles {
		f.owner[file] = path
	}
	for _, name := range root.meta.directoryFiles {
		file := filepath.Join(directory, name)
		identity, read := root.reads[file]
		if _, owned := f.owner[file]; read && !owned {
			f.excluded[file] = identity
		}
	}
	f.directories[directory] = root.onDisk
}

// listsTestFile reports whether a test file in a root package's directory leaves the
// listing as it was.
//
// Such a file parses and names the package or its external test package. go list reads a
// test file only for its package clause and imports, and the session lists no tests, so
// any other change to it is irrelevant.
//
// Takes path (string) which is the file's path.
// Takes content ([]byte) which is the file's content.
//
// Returns bool which is true when the file is such a test file.
func (f sessionFiles) listsTestFile(path string, content []byte) bool {
	if !strings.HasSuffix(path, testFileSuffix) {
		return false
	}
	packageName, isRootDirectory := f.packageNames[filepath.Dir(path)]
	if !isRootDirectory {
		return false
	}
	file, err := parser.ParseFile(token.NewFileSet(), path, content, parser.ImportsOnly)
	if err != nil || file.Name == nil {
		return false
	}
	return file.Name.Name == packageName || file.Name.Name == packageName+externalTestPackageSuffix
}

// testFileOnDiskUnchanged reports whether a test file that left the overlay leaves the
// listing as it was, whether it is now read from disk or is gone.
//
// Takes path (string) which is the file's path.
// Takes disk (diskAccess) which reads the file.
//
// Returns bool which is true when the departure leaves the listing as it was.
func (f sessionFiles) testFileOnDiskUnchanged(path string, disk diskAccess) bool {
	if !strings.HasSuffix(path, testFileSuffix) {
		return false
	}
	if _, isRootDirectory := f.packageNames[filepath.Dir(path)]; !isRootDirectory {
		return false
	}
	content, err := disk.readFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	return err == nil && f.listsTestFile(path, content)
}

// hashes returns the content hash of every recorded file.
//
// Returns map[string]uint64 which maps file paths to the hashes of their parsed bytes.
func (f sessionFiles) hashes() map[string]uint64 {
	hashes := make(map[string]uint64, len(f.overlay)+len(f.disk))
	maps.Copy(hashes, f.overlay)
	for path, identity := range f.disk {
		hashes[path] = identity.hash
	}
	return hashes
}

// packageDirectories returns the sorted distinct directories of a package's files.
//
// Takes files ([]string) which holds absolute file paths.
//
// Returns []string which holds the directories.
func packageDirectories(files []string) []string {
	directories := make(map[string]struct{}, 1)
	for _, file := range files {
		directories[filepath.Dir(file)] = struct{}{}
	}
	return slices.Sorted(maps.Keys(directories))
}

// goFileNames lists the Go files of a directory on disk that go list considers.
//
// Takes directory (string) which is the directory.
//
// Returns []string which holds the sorted file names, or empty when the directory cannot
// be read, for example because only the overlay holds it.
func goFileNames(directory string) []string {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !isListableGoFile(entry.Name()) {
			continue
		}
		names = append(names, entry.Name())
	}
	return names
}

// listedDirectoryFiles returns the sorted base names of every Go file go list saw in a
// package directory that goFileNames would also list.
//
// Takes listed (*goListPkg) which is the package's listing.
//
// Returns []string which holds the base names.
func listedDirectoryFiles(listed *goListPkg) []string {
	return listableNames(listed.GoFiles, listed.CgoFiles, listed.IgnoredGoFiles)
}

// listableNames returns, sorted and without duplicates, the names among groups of Go file
// names that goFileNames would also list.
//
// Takes groups (...[]string) which hold base names.
//
// Returns []string which holds the listable names.
func listableNames(groups ...[]string) []string {
	var names []string
	for _, group := range groups {
		for _, name := range group {
			if isListableGoFile(name) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// isListableGoFile reports whether a file name is a non-test Go file that go list
// considers. Names starting with an underscore or a dot are ignored by the go command.
//
// Takes name (string) which is the base name.
//
// Returns bool which is true for such a file.
func isListableGoFile(name string) bool {
	return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, testFileSuffix) &&
		!strings.HasPrefix(name, "_") && !strings.HasPrefix(name, ".")
}

// visitRecorded calls visit for each recorded identity the scope covers, stopping at the
// first reason it returns.
//
// Takes recorded (map[string]fileIdentity) which holds the identities.
// Takes scope (diskScope) which names the files to visit, or is nil for all.
// Takes visit (func(path string, previous fileIdentity) string) which compares each
// selected file with its recorded identity.
//
// Returns string which is the first reason visit returned, or empty.
func visitRecorded(recorded map[string]fileIdentity, scope diskScope, visit func(path string, previous fileIdentity) string) string {
	if scope == nil {
		for path, previous := range recorded {
			if reason := visit(path, previous); reason != "" {
				return reason
			}
		}
		return ""
	}
	for path := range scope {
		previous, isRecorded := recorded[path]
		if !isRecorded {
			continue
		}
		if reason := visit(path, previous); reason != "" {
			return reason
		}
	}
	return ""
}
