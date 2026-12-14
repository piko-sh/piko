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

package schemagen_domain

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safedisk"
)

const (
	// goFileExtension is the extension of Go source files.
	goFileExtension = ".go"
)

var (
	// errDiscoveryLimit stops a walk once a discovery limit is reached.
	errDiscoveryLimit = errors.New("schema discovery limit reached")
)

// discoveryResult holds the directory listings found by a walk.
type discoveryResult struct {
	// listings maps slash-separated directories to the schema files they hold.
	listings map[string]*directoryListing

	// diagnostics lists the problems found while walking.
	diagnostics []schemagen_dto.Diagnostic

	// complete is false when a limit stopped the walk early.
	complete bool
}

// discoveryWalker walks the schemas directory within the configured limits.
type discoveryWalker struct {
	// sandbox confines reads to the schemas directory.
	sandbox safedisk.Sandbox

	// displayPath turns a path inside the schemas directory into a diagnostic path.
	displayPath func(relativePath string) string

	// result collects the listings and problems.
	result *discoveryResult

	// limits bounds the walk.
	limits schemagen_dto.Limits

	// entries counts the files and directories visited.
	entries int

	// schemaFiles counts the schema files found.
	schemaFiles int
}

// walk scans the schemas directory within the configured discovery limits.
//
// Returns *discoveryResult which holds the listings, or is incomplete when a limit
// stopped the walk.
// Returns error when the directory cannot be read or the context is cancelled.
func (w *discoveryWalker) walk(ctx context.Context) (*discoveryResult, error) {
	w.result = &discoveryResult{listings: map[string]*directoryListing{}, diagnostics: nil, complete: true}
	err := w.sandbox.WalkDir(rootDirectory, func(walkPath string, entry fs.DirEntry, walkErr error) error {
		if err := context.Cause(ctx); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		return w.visit(walkPath, entry)
	})
	if errors.Is(err, errDiscoveryLimit) {
		w.result.complete = false
		return w.result, nil
	}
	if err != nil {
		return nil, fmt.Errorf("walking the schemas directory: %w", err)
	}
	sortListings(w.result.listings)
	return w.result, nil
}

// visit records one entry of the walk.
//
// Takes walkPath (string) which is the slash-separated path of the entry.
// Takes entry (fs.DirEntry) which describes it.
//
// Returns error which is fs.SkipDir to skip a directory, errDiscoveryLimit when a limit
// is reached, or nil.
func (w *discoveryWalker) visit(walkPath string, entry fs.DirEntry) error {
	w.entries++
	if w.entries > w.limits.MaxDirectoryEntries {
		w.addLimitError(rootDirectory, fmt.Sprintf(
			"the schemas directory holds more than %d files and directories", w.limits.MaxDirectoryEntries))
		return errDiscoveryLimit
	}
	walkPath = path.Clean(strings.ReplaceAll(walkPath, "\\", "/"))
	if entry.IsDir() {
		return w.visitDirectory(walkPath, entry.Name())
	}
	return w.visitFile(walkPath, entry)
}

// visitDirectory skips hidden directories and directories beyond the depth limit.
//
// Takes walkPath (string) which is the slash-separated directory.
// Takes name (string) which is its base name.
//
// Returns error which is fs.SkipDir when the directory is skipped.
func (w *discoveryWalker) visitDirectory(walkPath, name string) error {
	if walkPath == rootDirectory {
		w.listingFor(rootDirectory)
		return nil
	}
	if schemagen_dto.IsHiddenSchemaName(name) {
		return fs.SkipDir
	}
	if strings.Count(walkPath, "/")+1 > w.limits.MaxDirectoryDepth {
		w.addLimitError(walkPath, fmt.Sprintf(
			"directory %s/ is more than %d levels deep and was not searched", walkPath, w.limits.MaxDirectoryDepth))
		w.result.complete = false
		return fs.SkipDir
	}
	w.listingFor(walkPath)
	return nil
}

// visitFile records schema files and possible generated output.
//
// Takes walkPath (string) which is the slash-separated file path.
// Takes entry (fs.DirEntry) which describes the file.
//
// Returns error which is errDiscoveryLimit when too many schema files are found.
func (w *discoveryWalker) visitFile(walkPath string, entry fs.DirEntry) error {
	name := entry.Name()
	directory := path.Dir(walkPath)
	if isGeneratedOutputName(name) {
		w.listingFor(directory).hasGeneratedOutput = true
		return nil
	}
	if !schemagen_dto.IsSchemaFile(name) {
		return nil
	}
	if !entry.Type().IsRegular() {
		listing := w.listingFor(directory)
		listing.hasInvalidSchemaFile = true
		listing.invalidSchemaFiles = append(listing.invalidSchemaFiles, name)
		w.result.diagnostics = append(w.result.diagnostics, schemagen_dto.Diagnostic{
			Code:         schemagen_dto.CodeSchemaInvalid,
			Message:      fmt.Sprintf("schema %s is not a regular file; links and special files are not read", walkPath),
			File:         w.displayPath(walkPath),
			Line:         0,
			Column:       0,
			ImportLine:   0,
			ImportColumn: 0,
			Severity:     schemagen_dto.SeverityError,
		})
		return nil
	}
	w.schemaFiles++
	if w.schemaFiles > w.limits.MaxSchemaFiles {
		w.addLimitError(rootDirectory, fmt.Sprintf(
			"the schemas directory holds more than %d schema files", w.limits.MaxSchemaFiles))
		return errDiscoveryLimit
	}
	listing := w.listingFor(directory)
	listing.schemaFiles = append(listing.schemaFiles, name)
	return nil
}

// listingFor returns the listing of a directory, creating it when needed.
//
// Takes directory (string) which is the slash-separated directory.
//
// Returns *directoryListing which is the listing.
func (w *discoveryWalker) listingFor(directory string) *directoryListing {
	listing, ok := w.result.listings[directory]
	if !ok {
		listing = &directoryListing{
			schemaFiles:          nil,
			invalidSchemaFiles:   nil,
			hasGeneratedOutput:   false,
			hasInvalidSchemaFile: false,
		}
		w.result.listings[directory] = listing
	}
	return listing
}

// addLimitError records that a discovery limit was reached.
//
// Takes relativePath (string) which is the path the limit applies to.
// Takes message (string) which explains the limit.
func (w *discoveryWalker) addLimitError(relativePath, message string) {
	w.result.diagnostics = append(w.result.diagnostics, schemagen_dto.Diagnostic{
		Code:         schemagen_dto.CodeLimitExceeded,
		Message:      message,
		File:         w.displayPath(relativePath),
		Line:         0,
		Column:       0,
		ImportLine:   0,
		ImportColumn: 0,
		Severity:     schemagen_dto.SeverityError,
	})
}

// listDirectories reads the given directories without walking below them.
//
// A directory that does not exist is left out.
//
// Takes sandbox (safedisk.Sandbox) which confines reads to the schemas directory.
// Takes directories ([]string) which lists slash-separated directories to read.
// Takes maxEntries (int) which caps the entries read from each directory.
//
// Returns map[string]*directoryListing which maps each existing directory to its listing.
// Returns error when a directory cannot be read or holds too many entries.
func listDirectories(
	ctx context.Context,
	sandbox safedisk.Sandbox,
	directories []string,
	maxEntries int,
) (map[string]*directoryListing, error) {
	listings := make(map[string]*directoryListing, len(directories))
	for _, directory := range directories {
		if err := context.Cause(ctx); err != nil {
			return nil, err
		}
		entries, exists, err := readDirectoryBounded(sandbox, directory, maxEntries)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		listings[directory] = listingFromEntries(entries)
	}
	return listings, nil
}

// readDirectoryBounded reads at most maxEntries+1 entries from a directory so a huge
// directory cannot exhaust memory before the limit check fires.
//
// Takes sandbox (safedisk.Sandbox) which confines reads to the schemas directory.
// Takes directory (string) which is the slash-separated directory to read.
// Takes maxEntries (int) which caps the entries read from the directory.
//
// Returns []fs.DirEntry which holds the directory's entries.
// Returns bool which is false when the directory does not exist.
// Returns error when the directory cannot be read or exceeds maxEntries.
func readDirectoryBounded(sandbox safedisk.Sandbox, directory string, maxEntries int) ([]fs.DirEntry, bool, error) {
	handle, err := sandbox.Open(directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("reading schema directory %q: %w", directory, err)
	}
	defer func() { _ = handle.Close() }()

	entries, err := handle.ReadDir(maxEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, fmt.Errorf("reading schema directory %q: %w", directory, err)
	}
	if len(entries) > maxEntries {
		return nil, true, fmt.Errorf("%w: schema directory %q holds more than %d entries",
			errLimitExceeded, directory, maxEntries)
	}
	return entries, true, nil
}

// listingFromEntries builds a listing from the entries of one directory.
//
// Takes entries ([]fs.DirEntry) which are the directory's entries.
//
// Returns *directoryListing which holds the regular and invalid schema files, sorted.
func listingFromEntries(entries []fs.DirEntry) *directoryListing {
	listing := &directoryListing{
		schemaFiles:          nil,
		invalidSchemaFiles:   nil,
		hasGeneratedOutput:   false,
		hasInvalidSchemaFile: false,
	}
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case entry.IsDir():
		case isGeneratedOutputName(name):
			listing.hasGeneratedOutput = true
		case schemagen_dto.IsSchemaFile(name):
			if entry.Type().IsRegular() {
				listing.schemaFiles = append(listing.schemaFiles, name)
			} else {
				listing.hasInvalidSchemaFile = true
				listing.invalidSchemaFiles = append(listing.invalidSchemaFiles, name)
			}
		}
	}
	slices.Sort(listing.schemaFiles)
	slices.Sort(listing.invalidSchemaFiles)
	return listing
}

// sortListings sorts the schema files of every listing.
//
// Takes listings (map[string]*directoryListing) which holds the listings to sort.
func sortListings(listings map[string]*directoryListing) {
	for _, listing := range listings {
		slices.Sort(listing.schemaFiles)
		slices.Sort(listing.invalidSchemaFiles)
	}
}

// isGeneratedOutputName identifies candidate files for cleanup after schema removal.
//
// Takes name (string) which is the file's base name.
//
// Returns bool which is true for a visible Go file or the options file.
func isGeneratedOutputName(name string) bool {
	return name == optionsFileName || (strings.HasSuffix(name, goFileExtension) && !schemagen_dto.IsHiddenSchemaName(name))
}
