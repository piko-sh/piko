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
	"go/build"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/tools/go/packages"
)

const (
	// buildContextFormat prints the build context the go command selects files with, one
	// field per line in the order buildContextFields names them.
	buildContextFormat = "{{with context}}{{.GOOS}}\n{{.GOARCH}}\n{{.Compiler}}\n{{.CgoEnabled}}\n{{.UseAllFiles}}\n" +
		"{{.InstallSuffix}}\n{{join .BuildTags \",\"}}\n{{join .ToolTags \",\"}}\n{{join .ReleaseTags \",\"}}\n" +
		"{{.GOROOT}}\n{{.GOPATH}}{{end}}"

	// buildContextProbePackage is the package the build context query lists, chosen because
	// listing it reads nothing but the standard library's smallest package.
	buildContextProbePackage = "unsafe"

	// gcCompiler names the compiler whose build context the session can mirror.
	gcCompiler = "gc"

	// tagSeparator separates the tags in one line of the build context query.
	tagSeparator = ","

	// reasonSelectionUncertain marks a root whose files changed in a way the session cannot
	// select files for without go list, such as cgo or a package clause change.
	reasonSelectionUncertain = "a root package's file set changed in a way only go list can resolve"
)

// buildContextField indexes the lines buildContextFormat prints.
type buildContextField int

const (
	// contextGOOS is the target operating system.
	contextGOOS buildContextField = iota

	// contextGOARCH is the target architecture.
	contextGOARCH

	// contextCompiler is the compiler.
	contextCompiler

	// contextCgoEnabled says whether cgo is enabled.
	contextCgoEnabled

	// contextUseAllFiles says whether build constraints are ignored.
	contextUseAllFiles

	// contextInstallSuffix is the install suffix.
	contextInstallSuffix

	// contextBuildTags lists the build tags.
	contextBuildTags

	// contextToolTags lists the toolchain's tags.
	contextToolTags

	// contextReleaseTags lists the release tags.
	contextReleaseTags

	// contextGOROOT is the toolchain root.
	contextGOROOT

	// contextGOPATH is the GOPATH.
	contextGOPATH

	// buildContextFields counts the lines buildContextFormat prints.
	buildContextFields
)

var (
	// errUnexpectedBuildContext reports a build context query whose output the session
	// cannot read.
	errUnexpectedBuildContext = errors.New("unexpected build context from go list")
)

// derivedRoot is a root package whose files were selected again without go list.
type derivedRoot struct {
	// meta is the root's metadata with the selected files.
	meta *loaderPkg

	// previous is the root's metadata before the selection.
	previous *loaderPkg

	// reads identifies every file on disk the selection read.
	reads map[string]fileIdentity

	// onDisk holds the sorted names of the Go files the selection found on disk.
	onDisk []string

	// goFiles holds the selected file names as go list reports them.
	goFiles []string

	// ignoredGoFiles holds the excluded file names as go list reports them.
	ignoredGoFiles []string
}

// selectionFiles serves a build context's file reads from the request's overlay and from
// disk, recording what each read from disk returned.
type selectionFiles struct {
	// overlay holds the request's in-memory files.
	overlay map[string][]byte

	// reads receives the identity of every file read from disk.
	reads map[string]fileIdentity

	// onDisk receives each directory's Go file names on disk.
	onDisk map[string][]string

	// disk reads and stats files.
	disk diskAccess
}

// overlayFileInfo describes a file only the overlay holds.
type overlayFileInfo struct {
	// name is the file's base name.
	name string

	// size is the content's length.
	size int64
}

// Name returns the file's base name.
//
// Returns string which is the name.
func (i overlayFileInfo) Name() string { return i.name }

// Size returns the content's length.
//
// Returns int64 which is the length in bytes.
func (i overlayFileInfo) Size() int64 { return i.size }

// Mode returns the mode of a regular file.
//
// Returns fs.FileMode which is zero.
func (overlayFileInfo) Mode() fs.FileMode { return 0 }

// ModTime returns the zero time, as overlay content has none.
//
// Returns time.Time which is zero.
func (overlayFileInfo) ModTime() time.Time { return time.Time{} }

// IsDir reports that the entry is a file.
//
// Returns bool which is false.
func (overlayFileInfo) IsDir() bool { return false }

// Sys returns nothing.
//
// Returns any which is nil.
func (overlayFileInfo) Sys() any { return nil }

// readDir lists a directory on disk with the overlay's files in it added.
//
// Takes directory (string) which is the directory.
//
// Returns []fs.FileInfo which holds the entries sorted by name.
// Returns error when the directory cannot be listed.
func (f *selectionFiles) readDir(directory string) ([]fs.FileInfo, error) {
	entries, err := os.ReadDir(directory)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("listing %s: %w", directory, err)
	}
	infos := make([]fs.FileInfo, 0, len(entries))
	present := make(map[string]bool, len(entries))
	var onDisk []string
	for _, entry := range entries {
		info, infoErr := entry.Info()
		if infoErr != nil {
			return nil, fmt.Errorf("reading the entry %s: %w", entry.Name(), infoErr)
		}
		infos = append(infos, info)
		present[entry.Name()] = true
		if !entry.IsDir() && isListableGoFile(entry.Name()) {
			onDisk = append(onDisk, entry.Name())
		}
	}
	f.onDisk[directory] = onDisk
	for path, content := range f.overlay {
		if filepath.Dir(path) == directory && !present[filepath.Base(path)] {
			infos = append(infos, overlayFileInfo{name: filepath.Base(path), size: int64(len(content))})
		}
	}
	slices.SortFunc(infos, func(a, b fs.FileInfo) int { return strings.Compare(a.Name(), b.Name()) })
	return infos, nil
}

// openFile opens a file from the overlay or from disk, recording a disk read's identity.
//
// Takes path (string) which is the file.
//
// Returns io.ReadCloser which reads the content.
// Returns error when the file cannot be read.
func (f *selectionFiles) openFile(path string) (io.ReadCloser, error) {
	if content, inOverlay := f.overlay[path]; inOverlay {
		return io.NopCloser(bytes.NewReader(content)), nil
	}
	identity, content, err := f.disk.read(path)
	if err != nil {
		return nil, err
	}
	f.reads[path] = identity
	return io.NopCloser(bytes.NewReader(content)), nil
}

// isDir reports whether a path is a directory on disk or holds an overlay file.
//
// Takes path (string) which is the path.
//
// Returns bool which is true for a directory.
func (f *selectionFiles) isDir(path string) bool {
	if info, err := f.disk.statFile(path); err == nil {
		return info.IsDir()
	}
	prefix := path + string(filepath.Separator)
	for overlayPath := range f.overlay {
		if strings.HasPrefix(overlayPath, prefix) {
			return true
		}
	}
	return false
}

// selectionContext returns the session's build context, asking go list for it on first
// use.
//
// Must be called with mu held.
//
// Returns *build.Context which mirrors the go command's file selection.
// Returns int which counts the go list runs made.
// Returns error when there is no listing to ask with or the query fails.
func (s *Session) selectionContext(ctx context.Context) (*build.Context, int, error) {
	if s.buildContext != nil {
		return s.buildContext, 0, nil
	}
	if s.listing == nil {
		return nil, 0, errUnexpectedBuildContext
	}
	config := s.listing.config(nil, nil, nil)
	buildContext, err := queryBuildContext(ctx, config, s.listing.options.resolvedLimits())
	if err != nil {
		return nil, 1, err
	}
	s.buildContext = buildContext
	return buildContext, 1, nil
}

// deriveRoots selects the files of the given roots again with the session's build
// context.
//
// Must be called with mu held.
//
// Takes overlay (map[string][]byte) which holds the request's in-memory files.
// Takes paths ([]string) which are the roots' import paths.
//
// Returns map[string]*derivedRoot which holds each root's new file set.
// Returns int which counts the go list runs the build context needed.
// Returns string which is the stale reason when a root needs go list, or empty.
func (s *Session) deriveRoots(ctx context.Context, overlay map[string][]byte, paths []string) (map[string]*derivedRoot, int, string) {
	buildContext, runs, err := s.selectionContext(ctx)
	if err != nil {
		return nil, runs, reasonSelectionUncertain
	}
	derived := make(map[string]*derivedRoot, len(paths))
	for _, path := range slices.Sorted(slices.Values(paths)) {
		root, reason := s.deriveRoot(*buildContext, overlay, s.roots[path].meta)
		if reason != "" {
			return nil, runs, reason
		}
		derived[path] = root
	}
	return derived, runs, ""
}

// deriveRoot selects one root's files with a build context reading the request's files.
//
// Takes buildContext (build.Context) which mirrors the go command.
// Takes overlay (map[string][]byte) which holds the request's in-memory files.
// Takes meta (*loaderPkg) which is the root's current metadata.
//
// Returns *derivedRoot which holds the root's new file set.
// Returns string which is the stale reason when only go list can resolve the files.
func (s *Session) deriveRoot(buildContext build.Context, overlay map[string][]byte, meta *loaderPkg) (*derivedRoot, string) {
	if hasListError(meta.Errors) || len(meta.importMap) > 0 || meta.cgo {
		return nil, reasonSelectionUncertain
	}
	disk := diskAccess{readFile: s.readFile, statFile: s.statFile, clock: s.clock}
	selected, files, err := selectPackageFiles(buildContext, overlay, disk, meta.directory)
	if err != nil || !selectionIsPlain(selected) || selected.Name != meta.Name {
		return nil, reasonSelectionUncertain
	}
	next := newRootCheck(meta)
	next.Errors = meta.Errors
	maps.Copy(next.Imports, meta.Imports)
	next.goFiles = absoluteFiles(meta.directory, selected.GoFiles)
	next.GoFiles = next.goFiles
	next.directoryFiles = listableNames(selected.GoFiles, selected.IgnoredGoFiles)
	return &derivedRoot{
		meta:           next,
		previous:       meta,
		reads:          files.reads,
		onDisk:         files.onDisk[meta.directory],
		goFiles:        selected.GoFiles,
		ignoredGoFiles: selected.IgnoredGoFiles,
	}, ""
}

// selectPackageFiles selects a package directory's files with a build context that reads
// the overlay before the disk.
//
// Takes buildContext (build.Context) which mirrors the go command.
// Takes overlay (map[string][]byte) which holds the in-memory files.
// Takes disk (diskAccess) which reads and stats files on disk.
// Takes directory (string) which is the package directory.
//
// Returns *build.Package which holds the selection.
// Returns *selectionFiles which recorded what was read from disk.
// Returns error when the directory holds no buildable package or a file is invalid.
func selectPackageFiles(buildContext build.Context, overlay map[string][]byte, disk diskAccess, directory string) (*build.Package, *selectionFiles, error) {
	files := &selectionFiles{
		overlay: overlay,
		reads:   make(map[string]fileIdentity),
		onDisk:  make(map[string][]string, 1),
		disk:    disk,
	}
	buildContext.ReadDir = files.readDir
	buildContext.OpenFile = files.openFile
	buildContext.IsDir = files.isDir
	selected, err := buildContext.ImportDir(directory, 0)
	if err != nil {
		return selected, files, fmt.Errorf("selecting the files of %s: %w", directory, err)
	}
	return selected, files, nil
}

// derivedReadsMatch reports whether every derived root's files were parsed from the bytes
// the selection read, so no save fell between the two.
//
// Takes derived (map[string]*derivedRoot) which holds the derived roots.
// Takes overlay (map[string][]byte) which holds the request's in-memory files.
// Takes parsed (map[string]fileIdentity) which identifies the parsed files.
//
// Returns bool which is true when every parsed file matches its read.
func derivedReadsMatch(derived map[string]*derivedRoot, overlay map[string][]byte, parsed map[string]fileIdentity) bool {
	for _, root := range derived {
		for _, file := range root.meta.goFiles {
			if _, inOverlay := overlay[file]; inOverlay {
				continue
			}
			read, wasRead := root.reads[file]
			identity, wasParsed := parsed[file]
			if !wasRead || !wasParsed || read.hash != identity.hash {
				return false
			}
		}
	}
	return true
}

// hasListError reports whether go list reported an error for a package, which only go
// list can report again.
//
// Takes errs ([]packages.Error) which are the package's errors.
//
// Returns bool which is true when one is a listing error.
func hasListError(errs []packages.Error) bool {
	return slices.ContainsFunc(errs, func(packageError packages.Error) bool { return packageError.Kind == packages.ListError })
}

// selectionIsPlain reports whether a selected package has only Go files that need no cgo,
// so its listing holds nothing the selection does not give.
//
// Takes selected (*build.Package) which is the selection.
//
// Returns bool which is true for such a package.
func selectionIsPlain(selected *build.Package) bool {
	if selected.BinaryOnly || len(selected.GoFiles) == 0 {
		return false
	}
	for _, group := range [][]string{
		selected.CgoFiles, selected.InvalidGoFiles, selected.CFiles, selected.CXXFiles, selected.MFiles,
		selected.FFiles, selected.SwigFiles, selected.SwigCXXFiles,
	} {
		if len(group) > 0 {
			return false
		}
	}
	return true
}

// queryBuildContext asks the go command for the build context it selects files with, so
// that the session's selections match go list's under the same environment, build flags
// and toolchain.
//
// Takes config (*packages.Config) which sets the directory, environment and build flags.
// Takes limits (loadLimits) which bounds the run.
//
// Returns *build.Context which mirrors the go command's context without file system
// hooks.
// Returns error when the query fails or its output cannot be read.
func queryBuildContext(ctx context.Context, config *packages.Config, limits loadLimits) (*build.Context, error) {
	args := slices.Concat([]string{"list", "-e", "-find", "-f", buildContextFormat}, config.BuildFlags, []string{buildContextProbePackage})
	output, err := runGoCommand(ctx, config, args, limits)
	if err != nil {
		return nil, fmt.Errorf("querying the build context: %w", err)
	}
	return parseBuildContext(output.String())
}

// parseBuildContext reads the output of buildContextFormat.
//
// Takes output (string) which is the query's output.
//
// Returns *build.Context which holds the fields read.
// Returns error when the output does not have the expected shape or names a compiler or
// setting the session cannot mirror.
func parseBuildContext(output string) (*build.Context, error) {
	fields := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
	if len(fields) != int(buildContextFields) {
		return nil, fmt.Errorf("%w: %d fields", errUnexpectedBuildContext, len(fields))
	}
	cgoEnabled, cgoErr := strconv.ParseBool(fields[contextCgoEnabled])
	useAllFiles, allErr := strconv.ParseBool(fields[contextUseAllFiles])
	if err := errors.Join(cgoErr, allErr); err != nil {
		return nil, fmt.Errorf("%w: %w", errUnexpectedBuildContext, err)
	}
	if fields[contextCompiler] != gcCompiler || useAllFiles {
		return nil, fmt.Errorf("%w: compiler %q, all files %t", errUnexpectedBuildContext, fields[contextCompiler], useAllFiles)
	}
	return &build.Context{
		GOOS:          fields[contextGOOS],
		GOARCH:        fields[contextGOARCH],
		Compiler:      fields[contextCompiler],
		CgoEnabled:    cgoEnabled,
		InstallSuffix: fields[contextInstallSuffix],
		BuildTags:     splitTags(fields[contextBuildTags]),
		ToolTags:      splitTags(fields[contextToolTags]),
		ReleaseTags:   splitTags(fields[contextReleaseTags]),
		GOROOT:        fields[contextGOROOT],
		GOPATH:        fields[contextGOPATH],
	}, nil
}

// splitTags splits one line of tags.
//
// Takes line (string) which holds the comma-separated tags.
//
// Returns []string which holds the tags, or nil for an empty line.
func splitTags(line string) []string {
	if line == "" {
		return nil
	}
	return strings.Split(line, tagSeparator)
}
