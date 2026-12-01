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
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cespare/xxhash/v2"
)

const (
	// subdirectoryMarker ends a subdirectory's name in a recorded directory's entries.
	subdirectoryMarker = "/"

	// symlinkMarker ends a symbolic link's name in a recorded directory's entries.
	symlinkMarker = "@"

	// testdataDirectory names the directories the go command's patterns never enter.
	testdataDirectory = "testdata"

	// goModFile names a module's definition file, which ends a pattern's walk.
	goModFile = "go.mod"

	// embedDirective opens a line naming files a package embeds.
	embedDirective = "//go:embed"

	// unparsableHeaderMarker opens the digest of a file whose header does not parse, so its
	// digest covers its whole content.
	unparsableHeaderMarker = "unparsable\x00"

	// maxHeaderDigests bounds the process-wide memo of Go file header digests.
	maxHeaderDigests = 1 << 18
)

// recordMode says how much of a directory a recording covers.
type recordMode uint8

const (
	// recordListingEntries records the entries that can change the listing and the headers
	// of the Go files.
	recordListingEntries recordMode = iota

	// recordAllEntries records every entry and the headers of the Go files, for a directory
	// holding embedded files.
	recordAllEntries

	// recordFullContent records every entry and the whole content of every file, for a cgo
	// package whose generated files depend on all of them.
	recordFullContent
)

var (
	// errListingInputUnsettled reports an input changed too recently for its stat to prove
	// that go list saw its current content.
	errListingInputUnsettled = errors.New("a listing input changed while it was listed")

	// errListingInputsTooMany reports a listing that depends on more directories than a
	// persisted listing may record.
	errListingInputsTooMany = errors.New("the listing depends on too many directories")

	// errListingInputChanged reports a recorded input that no longer matches.
	errListingInputChanged = errors.New("a listing input changed")

	// processHeaderDigests remembers Go file header digests across the process's loads.
	processHeaderDigests = newHeaderDigestMemo()

	// goBuildSourceExtensions lists the file extensions the go command selects package
	// sources by, besides .go.
	goBuildSourceExtensions = []string{
		".c", ".cc", ".cxx", ".cpp", ".m", ".h", ".hh", ".hpp", ".hxx", ".f", ".F", ".for", ".f90",
		".s", ".S", ".sx", ".swig", ".swigcxx", ".syso",
	}
)

// listingInputs records what a listing depends on beyond its key, so a later process can
// tell without go list whether the listing still holds.
type listingInputs struct {
	// Files holds the digest of each module and workspace file the listing depends on.
	Files []recordedFile

	// Stats holds the stat of each toolchain file the listing depends on.
	Stats []recordedStat

	// Directories holds the source directories whose entries and Go file headers decide
	// which packages exist and what they import.
	Directories []recordedDirectory

	// Present lists files outside the recorded directories that must still exist, such as
	// cgo output in the build cache and module cache directories.
	Present []string
}

// recordedFile is one file's content digest.
type recordedFile struct {
	// Path is the file's absolute path.
	Path string

	// Digest is the xxhash of the content, or zero when the file was absent.
	Digest uint64

	// Present is true when the file existed.
	Present bool
}

// recordedStat is one file's stat.
type recordedStat struct {
	// Path is the file's absolute path.
	Path string

	// ModTime is the modification time in nanoseconds since the epoch.
	ModTime int64

	// Size is the size in bytes.
	Size int64
}

// recordedDirectory is one source directory's entries and file digests.
type recordedDirectory struct {
	// Path is the directory's absolute path.
	Path string

	// Entries lists directory entry names in sorted order. The recordListingEntries
	// mode keeps only names that can change the package listing.
	Entries []string

	// Sources holds the digests of the Go files' headers, or of every file's content for
	// recordFullContent, sorted by name.
	Sources []recordedSource

	// Mode says how much of the directory is recorded.
	Mode recordMode
}

// recordedSource is one Go file's header digest with the stat that vouches for it.
type recordedSource struct {
	// Name is the file's base name.
	Name string

	// ModTime is the modification time in nanoseconds since the epoch, or zero for a file
	// the overlay held.
	ModTime int64

	// Size is the size in bytes, or -1 for a file the overlay held.
	Size int64

	// Header is the digest of everything go list reads from the file.
	Header uint64
}

// listingObserver reads listing inputs as the go command sees them, through the overlay.
type listingObserver struct {
	// settledBefore is the time every input read from disk must predate for a recording to
	// be kept, or zero when validating.
	settledBefore time.Time

	// overlay holds the in-memory files.
	overlay map[string][]byte

	// overlayEntries maps each directory to the names of the overlay files and
	// subdirectories beneath it.
	overlayEntries map[string][]string

	// headers remembers header digests by stat.
	headers *headerDigestMemo

	// maxDirectories bounds the directories one observation reads.
	maxDirectories int

	// directories counts the directories read.
	directories int
}

// headerDigestMemo remembers header digests of Go files by path and stat.
//
// Safe for concurrent use.
type headerDigestMemo struct {
	// digests maps file paths to their digests, under mu.
	digests map[string]recordedSource

	// mu guards digests.
	mu sync.Mutex
}

// lookup returns a remembered digest for a file with the given stat.
//
// Takes path (string) which is the file's path.
// Takes info (os.FileInfo) which is its current stat.
//
// Returns uint64 which is the digest.
// Returns bool which is false when no digest is remembered for that stat.
//
// Concurrency: Safe for concurrent use.
func (m *headerDigestMemo) lookup(path string, info os.FileInfo) (uint64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	remembered, found := m.digests[path]
	if !found || remembered.Size != info.Size() || remembered.ModTime != info.ModTime().UnixNano() {
		return 0, false
	}
	return remembered.Header, true
}

// remember caches a file's header digest after the caller verifies its modification
// time is older than racyModificationWindow.
//
// Takes path (string) which is the file's path.
// Takes source (recordedSource) which holds the stat and digest.
//
// Concurrency: Safe for concurrent use.
func (m *headerDigestMemo) remember(path string, source recordedSource) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.digests) >= maxHeaderDigests {
		clear(m.digests)
	}
	m.digests[path] = source
}

// walkPattern reads every directory a pattern ending in /... may match beneath a root,
// reusing recorded header digests.
//
// Takes root (string) which is the pattern's directory.
// Takes recorded (map[string]*recordedDirectory) which receives the directories.
// Takes previous (map[string]*recordedDirectory) which holds the recorded directories, or
// nil.
//
// Returns []string which lists the go.mod files of nested modules the walk stopped at.
// Returns error when a directory cannot be read, an input is unsettled, there are too
// many directories or the context ends.
func (o *listingObserver) walkPattern(ctx context.Context, root string, recorded, previous map[string]*recordedDirectory) ([]string, error) {
	var nested []string
	pending := []string{root}
	for len(pending) > 0 {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		directory := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		before := previous[directory]
		mode := recordListingEntries
		if before != nil {
			mode = before.Mode
		}
		observed, err := o.directory(directory, mode, before)
		if err != nil {
			return nil, err
		}
		recorded[directory] = &observed
		walked, modules := o.subdirectories(&observed)
		pending = append(pending, walked...)
		nested = append(nested, modules...)
	}
	return nested, nil
}

// subdirectories splits a directory's subdirectories into those a pattern walk enters and
// the nested modules it stops at.
//
// Takes observed (*recordedDirectory) which is the directory.
//
// Returns []string which lists the subdirectories to walk.
// Returns []string which lists the go.mod files of the nested modules.
func (o *listingObserver) subdirectories(observed *recordedDirectory) (walked, nested []string) {
	for _, entry := range observed.Entries {
		name, isDirectory := strings.CutSuffix(entry, subdirectoryMarker)
		if !isDirectory || !walkedByPatterns(name) {
			continue
		}
		subdirectory := filepath.Join(observed.Path, name)
		if o.isModuleRoot(subdirectory) {
			nested = append(nested, filepath.Join(subdirectory, goModFile))
			continue
		}
		walked = append(walked, subdirectory)
	}
	return walked, nested
}

// isModuleRoot reports whether a directory holds a go.mod file, through the overlay.
//
// Takes directory (string) which is the directory.
//
// Returns bool which is true for a nested module's root.
func (o *listingObserver) isModuleRoot(directory string) bool {
	path := filepath.Join(directory, goModFile)
	if _, inOverlay := o.overlay[path]; inOverlay {
		return true
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// directory reads one directory's entries and Go file headers.
//
// Takes path (string) which is the directory.
// Takes mode (recordMode) which says how much of the directory to record.
// Takes previous (*recordedDirectory) which is the directory as recorded, whose digests
// are reused for files whose stat is unchanged, or nil.
//
// Returns recordedDirectory which describes the directory.
// Returns error when it cannot be read, an input is unsettled or there are too many
// directories.
func (o *listingObserver) directory(path string, mode recordMode, previous *recordedDirectory) (recordedDirectory, error) {
	o.directories++
	if o.directories > o.maxDirectories {
		return recordedDirectory{}, fmt.Errorf("%w: more than %d", errListingInputsTooMany, o.maxDirectories)
	}
	entries, err := os.ReadDir(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return recordedDirectory{}, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := o.settled(path); err != nil {
		return recordedDirectory{}, err
	}
	observed := recordedDirectory{Path: path, Entries: nil, Sources: nil, Mode: mode}
	names := make(map[string]bool, len(entries))
	for _, entry := range entries {
		name := entryName(entry)
		names[name] = true
		if mode != recordListingEntries || recordsEntry(name) {
			observed.Entries = append(observed.Entries, name)
		}
	}
	for _, name := range o.overlayEntries[path] {
		if !names[name] && (mode != recordListingEntries || recordsEntry(name)) {
			observed.Entries = append(observed.Entries, name)
		}
	}
	slices.Sort(observed.Entries)
	observed.Entries = slices.Compact(observed.Entries)
	if err := o.recordSources(&observed, previous); err != nil {
		return recordedDirectory{}, err
	}
	return observed, nil
}

// recordSources records the header of each Go file among a directory's entries, or the
// content of every file for recordFullContent.
//
// Takes observed (*recordedDirectory) which receives the headers.
// Takes previous (*recordedDirectory) which is the directory as recorded, or nil.
//
// Returns error when a file cannot be read or is unsettled.
func (o *listingObserver) recordSources(observed *recordedDirectory, previous *recordedDirectory) error {
	var known map[string]recordedSource
	if previous != nil {
		known = make(map[string]recordedSource, len(previous.Sources))
		for _, source := range previous.Sources {
			known[source.Name] = source
		}
	}
	full := observed.Mode == recordFullContent
	for _, name := range observed.Entries {
		isFile := !strings.HasSuffix(name, subdirectoryMarker) && !strings.HasSuffix(name, symlinkMarker)
		if !strings.HasSuffix(name, ".go") && (!full || !isFile) {
			continue
		}
		source, err := o.source(filepath.Join(observed.Path, name), known[name], full)
		if err != nil {
			return err
		}
		observed.Sources = append(observed.Sources, source)
	}
	return nil
}

// source reads one file's digest, from the overlay or from disk, reusing a recorded or
// remembered digest while the file's stat is unchanged.
//
// Takes path (string) which is the file.
// Takes previous (recordedSource) which is the file as recorded, or zero.
// Takes full (bool) which digests the whole content rather than a Go file's header.
//
// Returns recordedSource which describes the file.
// Returns error when the file cannot be read or is unsettled.
func (o *listingObserver) source(path string, previous recordedSource, full bool) (recordedSource, error) {
	name := filepath.Base(path)
	digest := headerDigest
	if full {
		digest = xxhash.Sum64
	}
	if content, inOverlay := o.overlay[path]; inOverlay {
		return recordedSource{Name: name, ModTime: 0, Size: -1, Header: digest(content)}, nil
	}
	statTime := time.Now()
	info, err := os.Stat(path)
	if err != nil {
		return recordedSource{}, fmt.Errorf("stating %s: %w", path, err)
	}
	if err := o.settledInfo(info); err != nil {
		return recordedSource{}, err
	}
	observed := recordedSource{Name: name, ModTime: info.ModTime().UnixNano(), Size: info.Size(), Header: 0}
	if previous.Size == observed.Size && previous.ModTime == observed.ModTime && previous.Size >= 0 {
		observed.Header = previous.Header
		return observed, nil
	}
	if remembered, found := o.headers.lookup(path, info); found && !full {
		observed.Header = remembered
		return observed, nil
	}
	content, err := os.ReadFile(path) //nolint:gosec // a source file in a directory the listing depends on
	if err != nil {
		return recordedSource{}, fmt.Errorf("reading %s: %w", path, err)
	}
	observed.Header = digest(content)
	if !full && int64(len(content)) == info.Size() && info.ModTime().Before(statTime.Add(-racyModificationWindow)) {
		o.headers.remember(path, observed)
	}
	return observed, nil
}

// settled checks that a path's modification time predates the listing by the racy window,
// when recording.
//
// Takes path (string) which is the path.
//
// Returns error wrapping errListingInputUnsettled when it does not.
func (o *listingObserver) settled(path string) error {
	if o.settledBefore.IsZero() {
		return nil
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stating %s: %w", path, err)
	}
	return o.settledInfo(info)
}

// settledInfo checks that a stat's modification time predates the listing by the racy
// window, when recording.
//
// Takes info (os.FileInfo) which is the stat.
//
// Returns error wrapping errListingInputUnsettled when it does not.
func (o *listingObserver) settledInfo(info os.FileInfo) error {
	if o.settledBefore.IsZero() || info.ModTime().Before(o.settledBefore.Add(-racyModificationWindow)) {
		return nil
	}
	return fmt.Errorf("%w: %s", errListingInputUnsettled, info.Name())
}

// file records a module or workspace file's content digest, through the overlay.
//
// Takes path (string) which is the file.
//
// Returns recordedFile which describes it, absent or present.
// Returns error when it cannot be read or is unsettled.
func (o *listingObserver) file(path string) (recordedFile, error) {
	if content, inOverlay := o.overlay[path]; inOverlay {
		return recordedFile{Path: path, Digest: xxhash.Sum64(content), Present: true}, nil
	}
	if err := o.settled(path); err != nil {
		return recordedFile{}, err
	}
	content, err := os.ReadFile(path) //nolint:gosec // a module file the go command reads
	if errors.Is(err, fs.ErrNotExist) {
		return recordedFile{Path: path, Digest: 0, Present: false}, nil
	}
	if err != nil {
		return recordedFile{}, fmt.Errorf("reading %s: %w", path, err)
	}
	return recordedFile{Path: path, Digest: xxhash.Sum64(content), Present: true}, nil
}

// headerDigest hashes the Go source through the final import, including build constraints
// and the cgo preamble, plus any later embed directives.
//
// Takes content ([]byte) which is the file's content.
//
// Returns uint64 which is the digest. A file whose header does not parse is digested
// whole.
func headerDigest(content []byte) uint64 {
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "", content, parser.ImportsOnly)
	if err != nil || file == nil || file.Name == nil {
		return xxhash.Sum64(append([]byte(unparsableHeaderMarker), content...))
	}
	end := file.Name.End()
	for _, declaration := range file.Decls {
		if general, isGeneral := declaration.(*ast.GenDecl); isGeneral && general.Tok == token.IMPORT {
			end = max(end, general.End())
		}
	}
	offset := min(fileSet.File(file.Pos()).Offset(end), len(content))
	digest := xxhash.New()
	_, _ = digest.Write(content[:offset])
	rest := content[offset:]
	for len(rest) > 0 && bytes.Contains(rest, []byte(embedDirective)) {
		line, remainder, _ := bytes.Cut(rest, []byte("\n"))
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte(embedDirective)) {
			_, _ = digest.Write(line)
		}
		rest = remainder
	}
	return digest.Sum64()
}

// overlayEntriesByDirectory maps each directory that holds an overlay file, directly or
// beneath it, to the names of the overlay files and subdirectories in it.
//
// Takes overlay (map[string][]byte) which holds the in-memory files.
//
// Returns map[string][]string which holds the names, unsorted.
func overlayEntriesByDirectory(overlay map[string][]byte) map[string][]string {
	entries := make(map[string]map[string]bool)
	add := func(directory, name string) {
		if entries[directory] == nil {
			entries[directory] = make(map[string]bool)
		}
		entries[directory][name] = true
	}
	for path := range overlay {
		add(filepath.Dir(path), filepath.Base(path))
		for directory := filepath.Dir(path); filepath.Dir(directory) != directory; directory = filepath.Dir(directory) {
			add(filepath.Dir(directory), filepath.Base(directory)+subdirectoryMarker)
		}
	}
	result := make(map[string][]string, len(entries))
	for directory, names := range entries {
		result[directory] = slices.Collect(maps.Keys(names))
	}
	return result
}

// entryName names a directory entry as a recorded directory lists it.
//
// Takes entry (fs.DirEntry) which is the entry.
//
// Returns string which is the name, marked for a subdirectory or symbolic link.
func entryName(entry fs.DirEntry) string {
	switch {
	case entry.Type()&fs.ModeSymlink != 0:
		return entry.Name() + symlinkMarker
	case entry.IsDir():
		return entry.Name() + subdirectoryMarker
	default:
		return entry.Name()
	}
}

// recordsEntry reports whether a directory entry can affect the package listing. These
// entries include directories, symbolic links, source files with recognised extensions
// and go.mod.
//
// Takes name (string) which is the entry's marked name.
//
// Returns bool which is true for such an entry.
func recordsEntry(name string) bool {
	if strings.HasSuffix(name, subdirectoryMarker) || strings.HasSuffix(name, symlinkMarker) || name == goModFile {
		return true
	}
	extension := filepath.Ext(name)
	return extension == ".go" || slices.Contains(goBuildSourceExtensions, extension)
}

// walkedByPatterns reports whether the go command's /... patterns enter a subdirectory.
//
// Takes name (string) which is the subdirectory's name.
//
// Returns bool which is false for names starting with a dot or underscore and for
// testdata.
func walkedByPatterns(name string) bool {
	return !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_") && name != testdataDirectory
}

// newHeaderDigestMemo creates an empty memo.
//
// Returns *headerDigestMemo which remembers nothing yet.
func newHeaderDigestMemo() *headerDigestMemo {
	return &headerDigestMemo{digests: make(map[string]recordedSource), mu: sync.Mutex{}}
}
