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
	"errors"
	"fmt"
	"hash"
	"io/fs"
)

const (
	// defaultMaxReplaceTargetEntries bounds how many directory entries one fingerprint
	// visits across all local replace targets.
	defaultMaxReplaceTargetEntries = 250_000
)

var (
	// ErrReplaceTargetTooLarge reports a set of local replace targets with more entries than
	// the fingerprint may visit.
	ErrReplaceTargetTooLarge = errors.New("local replace targets exceed the fingerprint entry limit")
)

// FingerprintOption configures a UniverseFingerprinter.
type FingerprintOption func(*fingerprintOptions)

// fingerprintOptions holds the fingerprint's limits.
type fingerprintOptions struct {
	// replaceVersions reports changes beneath replace targets, sparing their stat walk on a
	// memo hit, or nil to walk them on every hit.
	replaceVersions ReplaceTargetVersionsPort

	// maxReplaceTargetEntries limits how many directory entries the fingerprint can visit
	// across replace targets.
	maxReplaceTargetEntries int
}

// ReplaceTargetVersionsPort reports whether anything changed in the directories that hold
// a module's local replace sources, from a long-lived process's file events.
type ReplaceTargetVersionsPort interface {
	// RootsVersion returns a number that changes whenever an entry directly inside one of
	// the directories changes.
	//
	// Takes roots ([]string) which are the replace targets' roots and the directories of
	// their loaded packages.
	//
	// Returns uint64 which is the version.
	// Returns bool which is false when a directory's entries are not all watched.
	RootsVersion(roots []string) (uint64, bool)
}

// ReplaceDirectoryWatcherPort is implemented by a ReplaceTargetVersionsPort that can
// start watching directories on request, so the replace-target packages a build loads
// become watched without watching the whole replace target.
type ReplaceDirectoryWatcherPort interface {
	// WatchReplaceDirectories watches the direct entries of each directory, within the
	// watcher's own bound. Directories it cannot watch stay unvouched.
	//
	// Takes directories ([]string) which are the directories to watch.
	WatchReplaceDirectories(ctx context.Context, directories []string)
}

// SourceChangeJournalPort is implemented by a ReplaceTargetVersionsPort whose file
// watcher can name the files it reported changed since a version, so a module's type
// session re-reads only those on a reload.
type SourceChangeJournalPort interface {
	// Version returns a number that increases on every reported change.
	//
	// Returns uint64 which is the current version.
	Version() uint64

	// ChangesSince returns the files reported changed after a version.
	//
	// Takes base (uint64) which is the version the consumer's state reflects.
	//
	// Returns []string which lists each changed file once.
	// Returns uint64 which is the version the answer extends to.
	// Returns bool which is false when only content changes were not all that happened since
	// base, or the history no longer reaches it.
	ChangesSince(base uint64) ([]string, uint64, bool)
}

// WithReplaceTargetVersions lets a memo hit trust a change version for the replace
// targets instead of walking them.
//
// Takes versions (ReplaceTargetVersionsPort) which reports changes beneath them.
//
// Returns FingerprintOption which applies the port.
func WithReplaceTargetVersions(versions ReplaceTargetVersionsPort) FingerprintOption {
	return func(options *fingerprintOptions) {
		options.replaceVersions = versions
	}
}

// WithMaxReplaceTargetEntries sets how many directory entries the fingerprint may visit
// across all local replace targets before failing with ErrReplaceTargetTooLarge.
//
// Takes limit (int) which bounds the walk. Values below one retain the default.
//
// Returns FingerprintOption which applies the limit.
func WithMaxReplaceTargetEntries(limit int) FingerprintOption {
	return func(options *fingerprintOptions) {
		if limit > 0 {
			options.maxReplaceTargetEntries = limit
		}
	}
}

// hashDependencyContents writes go.mod and go.sum, each length-prefixed so an empty or
// missing file cannot shift the other.
//
// Takes hasher (hash.Hash) which receives the contents.
// Takes goMod ([]byte) which is go.mod, nil when missing.
// Takes goSum ([]byte) which is go.sum, nil when missing.
//
// Returns error when writing to the hasher fails.
func hashDependencyContents(hasher hash.Hash, goMod, goSum []byte) error {
	for _, content := range [][]byte{goMod, goSum} {
		if _, err := fmt.Fprintf(hasher, "%d\x1f", len(content)); err != nil {
			return fmt.Errorf("writing dependency file length: %w", err)
		}
		if _, err := hasher.Write(content); err != nil {
			return fmt.Errorf("writing dependency file content: %w", err)
		}
	}
	return nil
}

// isNotExist reports whether err means the file or directory is absent.
//
// Takes err (error) which is the error to classify.
//
// Returns bool which is true for fs.ErrNotExist.
func isNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}
