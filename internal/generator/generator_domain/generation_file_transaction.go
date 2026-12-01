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

package generator_domain

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

const (
	// transactionFileMarker separates a target path from the generation suffix of its staged
	// and backup copies.
	transactionFileMarker = ".piko-gen-"

	// transactionStagedSuffix ends the name of a staged copy written beside its target.
	transactionStagedSuffix = ".tmp"

	// transactionBackupSuffix ends the name of the previous content kept until the
	// generation is committed.
	transactionBackupSuffix = ".bak"
)

// fileTransaction replaces a set of files together and preserves the modification times
// of unchanged files.
//
// Each changed target stays present during replacement. A failed transaction restores the
// previous files and removes its staged copies and newly created directories. The owner
// journals replacements and retains backups until the commit point.
type fileTransaction struct {
	// files is the file system the transaction writes to.
	files GenerationFileStorePort

	// createdDirSet holds the entries of createdDirs.
	createdDirSet map[string]struct{}

	// nameSuffix combines the marker, generation and transaction token used in staged and
	// backup file names.
	nameSuffix string

	// token is unique to the transaction. It is journalled to name its copies.
	token string

	// createdDirs lists the directories created for staged copies, removed again when the
	// transaction fails.
	createdDirs []string

	// steps records each file's progress, in commit order.
	steps []fileTransactionStep

	// unchanged counts the files left alone because their targets already held their bytes.
	unchanged int

	// generation numbers the transaction's commit.
	generation uint64
}

// fileTransactionStep is the progress of one file in a transaction.
type fileTransactionStep struct {
	// target is the file the transaction replaces.
	target string

	// staged is the copy written beside the target.
	staged string

	// backup holds the previous target while the transaction runs.
	backup string

	// hadPrevious is true when the target existed when the file was staged.
	hadPrevious bool

	// written is true once the staged copy exists.
	written bool

	// backedUp is true once the previous target was kept at backup.
	backedUp bool

	// replaced is true once the staged copy became the target.
	replaced bool
}

// newFileTransaction creates a transaction for one generation.
//
// Takes files (GenerationFileStorePort) which is the file system to write to.
// Takes generation (uint64) which names the staged and backup copies.
// Takes token (string) which makes the names unique to this transaction, so no other
// process or transaction writes the same staged or backup copy.
//
// Returns *fileTransaction which has written nothing yet.
func newFileTransaction(files GenerationFileStorePort, generation uint64, token string) *fileTransaction {
	return &fileTransaction{
		files:         files,
		createdDirSet: make(map[string]struct{}),
		nameSuffix:    transactionNameSuffix(generation, token),
		token:         token,
		createdDirs:   nil,
		steps:         nil,
		unchanged:     0,
		generation:    generation,
	}
}

// stage writes every file whose target does not already hold its bytes beside its target,
// noting whether the target exists.
//
// Takes stagedFiles ([]StagedFile) which are the files to write.
//
// Returns error when ctx is cancelled or a comparison, existence check or write fails.
func (t *fileTransaction) stage(ctx context.Context, stagedFiles []StagedFile) error {
	for _, file := range stagedFiles {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("staging %s: %w", file.Path, context.Cause(ctx))
		}
		unchanged, err := t.files.HoldsContent(file.Path, file.Content)
		if err != nil {
			return fmt.Errorf("comparing %s with its staged content: %w", file.Path, err)
		}
		if unchanged {
			t.unchanged++
			continue
		}
		hadPrevious, err := t.files.Exists(file.Path)
		if err != nil {
			return fmt.Errorf("checking %s: %w", file.Path, err)
		}
		if err := t.recordMissingDirs(file.Path); err != nil {
			return err
		}
		t.steps = append(t.steps, fileTransactionStep{
			target:      file.Path,
			staged:      file.Path + t.nameSuffix + transactionStagedSuffix,
			backup:      file.Path + t.nameSuffix + transactionBackupSuffix,
			hadPrevious: hadPrevious,
			written:     false,
			backedUp:    false,
			replaced:    false,
		})
		step := &t.steps[len(t.steps)-1]
		if err := t.files.WriteFile(ctx, step.staged, file.Content); err != nil {
			return fmt.Errorf("staging %s: %w", file.Path, err)
		}
		step.written = true
	}
	return nil
}

// recordMissingDirs remembers the parent directories of target that do not exist yet, up
// to and including dist, so a failed transaction removes the directories its writes
// created.
//
// Takes target (string) which is the file about to be staged.
//
// Returns error when a directory's existence cannot be decided.
func (t *fileTransaction) recordMissingDirs(target string) error {
	for directory := path.Dir(target); directory != "." && directory != "/"; directory = path.Dir(directory) {
		if _, recorded := t.createdDirSet[directory]; recorded {
			continue
		}
		exists, err := t.files.Exists(directory)
		if err != nil {
			return fmt.Errorf("checking directory %s: %w", directory, err)
		}
		if exists {
			return nil
		}
		t.createdDirSet[directory] = struct{}{}
		t.createdDirs = append(t.createdDirs, directory)
	}
	return nil
}

// replace keeps each previous target as a backup and renames its staged copy over it, so
// the target is replaced in one step and never missing.
//
// Returns error when a target cannot be backed up or replaced.
func (t *fileTransaction) replace() error {
	for i := range t.steps {
		step := &t.steps[i]
		if step.hadPrevious {
			if err := t.files.KeepCopy(step.target, step.backup); err != nil {
				return fmt.Errorf("keeping the previous %s: %w", step.target, err)
			}
			step.backedUp = true
		}
		if err := t.files.Rename(step.staged, step.target); err != nil {
			return fmt.Errorf("replacing %s: %w", step.target, err)
		}
		step.replaced = true
	}
	return nil
}

// syncDirectories makes renames durable by flushing directories containing replaced
// targets and the parents of new directories.
//
// Returns error when a directory cannot be synced.
func (t *fileTransaction) syncDirectories() error {
	directories := make(map[string]struct{}, len(t.steps))
	for _, step := range t.steps {
		directories[path.Dir(step.target)] = struct{}{}
	}
	for _, created := range t.createdDirs {
		directories[path.Dir(created)] = struct{}{}
	}
	for _, directory := range slices.Sorted(maps.Keys(directories)) {
		if err := t.files.SyncDirectory(directory); err != nil {
			return fmt.Errorf("syncing directory %s: %w", directory, err)
		}
	}
	return nil
}

// rollback restores every replaced target, removes the staged copies and the directories
// created for them.
//
// Returns error joining every step that could not be undone. The caller keeps the commit
// journal then, so the next commit finishes the rollback.
func (t *fileTransaction) rollback() error {
	var failures []error
	for i := len(t.steps) - 1; i >= 0; i-- {
		if err := t.restore(&t.steps[i]); err != nil {
			failures = append(failures, err)
		}
	}
	directories := slices.Clone(t.createdDirs)
	slices.SortFunc(directories, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	for _, directory := range directories {
		if err := removeIfPresent(t.files, directory); err != nil {
			failures = append(failures, fmt.Errorf("removing directory %s: %w", directory, err))
		}
	}
	return errors.Join(failures...)
}

// restore undoes one step.
//
// Takes step (*fileTransactionStep) which is the step to undo.
//
// Returns error when the previous file cannot be restored or a copy removed.
func (t *fileTransaction) restore(step *fileTransactionStep) error {
	switch {
	case step.replaced && step.backedUp:
		if err := t.files.Rename(step.backup, step.target); err != nil {
			return fmt.Errorf("restoring %s: %w", step.target, err)
		}
		return nil
	case step.replaced:
		return removeIfPresent(t.files, step.target)
	case step.backedUp:
		if err := removeIfPresent(t.files, step.backup); err != nil {
			return err
		}
	}
	if step.written {
		return removeIfPresent(t.files, step.staged)
	}
	return nil
}

// discardBackups removes the previous files once every target is replaced and the journal
// is gone.
//
// Returns error joining every backup that could not be removed. The targets are already
// committed, so a leftover backup is never read and the next process's first commit
// removes it.
func (t *fileTransaction) discardBackups() error {
	var failures []error
	for _, step := range t.steps {
		if !step.backedUp {
			continue
		}
		if err := t.files.Remove(step.backup); err != nil {
			failures = append(failures, fmt.Errorf("removing the previous copy %s: %w", step.backup, err))
		}
	}
	return errors.Join(failures...)
}

// journal describes the transaction's staged steps for the commit journal.
//
// Returns commitJournal which lists every file the transaction replaces.
func (t *fileTransaction) journal() commitJournal {
	journal := commitJournal{token: t.token, entries: make([]commitJournalEntry, 0, len(t.steps)), generation: t.generation}
	for _, step := range t.steps {
		journal.entries = append(journal.entries, commitJournalEntry{target: step.target, hadPrevious: step.hadPrevious})
	}
	return journal
}

// transactionNameSuffix names the staged and backup copies of one commit, before their
// own suffixes.
//
// Takes generation (uint64) which numbers the commit.
// Takes token (string) which is unique to the commit.
//
// Returns string which is the marker, the generation and the token.
func transactionNameSuffix(generation uint64, token string) string {
	return transactionFileMarker + strconv.FormatUint(generation, 10) + "-" + token
}

// isTransactionLeftover reports whether a file is a staged or backup copy a failed or
// interrupted transaction left behind.
//
// Takes filePath (string) which is the slash-separated file path.
//
// Returns bool which is true for a staged or backup copy.
func isTransactionLeftover(filePath string) bool {
	name := path.Base(filePath)
	return strings.Contains(name, transactionFileMarker) &&
		(strings.HasSuffix(name, transactionStagedSuffix) || strings.HasSuffix(name, transactionBackupSuffix))
}
