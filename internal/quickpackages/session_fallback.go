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
	"fmt"
	"os"
	"time"
)

const (
	// defaultMaxFileSetGrowth bounds how far a session's file set may grow past its seed, in
	// file set offsets (roughly source bytes parsed since the seed).
	defaultMaxFileSetGrowth = 64 << 20

	// defaultFullScanInterval bounds how long reloads trust a caller's change set before one
	// compares every root file and directory again, in case the caller missed a change.
	defaultFullScanInterval = 10 * time.Second

	// defaultMaxSupersededBytes bounds the source size of root packages whose latest check
	// is kept beside an older importee, since both stay resident.
	defaultMaxSupersededBytes = 32 << 20

	// reasonUnsupportedGraph marks a graph where a dependency imports a root package, so a
	// re-checked root cannot be propagated into the dependency's export data.
	reasonUnsupportedGraph = "a dependency package imports a root package"

	// reasonUniverseChanged marks a request under a different universe key.
	reasonUniverseChanged = "the universe key changed"

	// reasonOverlaySetChanged marks overlay files added or removed, such as a new
	// component's virtual package or a new user file.
	reasonOverlaySetChanged = "overlay files were added or removed"

	// reasonUnlistedFileChanged marks a changed overlay file that belongs to no root
	// package, for example one a build constraint excluded.
	reasonUnlistedFileChanged = "an overlay file outside the root packages changed"

	// reasonDirectoryChanged marks Go files added to or removed from a root package's
	// directory on disk.
	reasonDirectoryChanged = "go files were added to or removed from a package directory"

	// reasonFileUnreadable marks a root file that can no longer be read.
	reasonFileUnreadable = "a root package file cannot be read"

	// reasonExportDataMissing marks a dependency whose export file has gone, for example
	// after the export cache was trimmed or cleared.
	reasonExportDataMissing = "a dependency's export data file is missing"

	// reasonFileSetBudget marks a file set grown past its budget.
	reasonFileSetBudget = "the file set grew past its budget"

	// reasonMemoryBudget marks superseded root packages past their budget.
	reasonMemoryBudget = "superseded root packages exceed the memory budget"

	// reasonImportsChanged marks a re-parsed root package whose imports differ from the
	// listing.
	reasonImportsChanged = "a root package's imports changed"

	// reasonCheckPanicked marks a reload in which parsing or checking a package panicked.
	// The session is not trusted afterwards.
	reasonCheckPanicked = "parsing or checking a root package panicked"

	// reasonSeedSlotDenied marks a session whose seeding load could not take a type-check
	// slot, so a root package was left unchecked.
	reasonSeedSlotDenied = "the seeding load could not take a type-check slot"

	// testFileSuffix ends the name of a Go test file.
	testFileSuffix = "_test.go"

	// externalTestPackageSuffix ends the name of an external test package.
	externalTestPackageSuffix = "_test"

	// maxExportFilesCheckedPerReload bounds how many dependency export files one reload
	// stats. Successive reloads walk the rest in turn.
	maxExportFilesCheckedPerReload = 64

	// reasonListingErrorSource marks a changed root that go list blamed for a package it
	// could not load, since the error names a position in the root's source.
	reasonListingErrorSource = "a root go list reported an import error for changed"

	// reasonHeaderChanged marks a re-parsed file whose package clause or build constraints
	// changed.
	reasonHeaderChanged = "a file's package clause or build constraints changed"
)

var (
	// ErrSessionStale reports that the session can no longer reload incrementally.
	//
	// Run a full load and seed a new session.
	ErrSessionStale = errors.New("quickpackages: session is stale")
)

// sessionLimits holds the budgets past which a session goes stale.
type sessionLimits struct {
	// maxFileSetGrowth bounds file set growth past the seed.
	maxFileSetGrowth int

	// maxSupersededBytes bounds the source size of superseded root packages.
	maxSupersededBytes int

	// fullScanInterval bounds how long reloads trust a caller's change set.
	fullScanInterval time.Duration
}

// newSessionLimits applies the defaults to the caller's budgets.
//
// Takes options (SessionOptions) which carries the caller's budgets. Zero takes the
// default.
//
// Returns sessionLimits which holds the effective budgets.
func newSessionLimits(options SessionOptions) sessionLimits {
	limits := sessionLimits{
		maxFileSetGrowth:   defaultMaxFileSetGrowth,
		maxSupersededBytes: defaultMaxSupersededBytes,
		fullScanInterval:   defaultFullScanInterval,
	}
	if options.MaxFileSetGrowth > 0 {
		limits.maxFileSetGrowth = options.MaxFileSetGrowth
	}
	if options.MaxSupersededBytes > 0 {
		limits.maxSupersededBytes = options.MaxSupersededBytes
	}
	if options.FullScanInterval > 0 {
		limits.fullScanInterval = options.FullScanInterval
	}
	return limits
}

// staleError marks the session stale and returns the error naming why.
//
// Must be called with mu held.
//
// Takes reason (string) which says why the session cannot reload.
//
// Returns error which wraps ErrSessionStale.
func (s *Session) staleError(reason string) error {
	if s.staleReason == "" {
		s.staleReason = reason
	}
	return fmt.Errorf("%w: %s", ErrSessionStale, s.staleReason)
}

// checkUsable runs the fallback checks that need no re-parse.
//
// Must be called with mu held.
//
// Takes universe (string) which is the request's universe key.
//
// Returns string which is the reason the session cannot reload, or empty.
func (s *Session) checkUsable(universe string) string {
	switch {
	case s.staleReason != "":
		return s.staleReason
	case universe != s.universe:
		return reasonUniverseChanged
	case s.fileSet.Base()-s.seedFileSetBase > s.limits.maxFileSetGrowth:
		return reasonFileSetBudget
	case s.supersededBytes > s.limits.maxSupersededBytes:
		return reasonMemoryBudget
	case s.exportDataMissing():
		return reasonExportDataMissing
	default:
		return ""
	}
}

// exportDataMissing reports whether a dependency's export file has gone.
//
// Each reload stats a bounded window of the export files, resuming where the previous one
// stopped, so a keystroke never stats the whole closure. A cleaned export cache removes
// every file, which the first window already sees.
//
// Must be called with mu held.
//
// Returns bool which is true when a checked export file no longer exists.
func (s *Session) exportDataMissing() bool {
	count := min(len(s.exportFiles), maxExportFilesCheckedPerReload)
	for range count {
		exportFile := s.exportFiles[s.exportCursor%len(s.exportFiles)]
		s.exportCursor = (s.exportCursor + 1) % len(s.exportFiles)
		if _, err := s.statFile(exportFile); errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}
