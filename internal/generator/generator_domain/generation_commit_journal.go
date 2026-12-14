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
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/generator/generator_schema/generation_state_pwk"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// commitJournalPath is the journal of a commit whose files are being replaced. While it
	// exists, the previous generation can be restored from the commit's backups.
	commitJournalPath = distDir + "/.piko-commit.journal"

	// DefaultMaxJournalEntries bounds the files one commit may replace by default.
	DefaultMaxJournalEntries = 1 << 16

	// DefaultMaxJournalBytes sets the default size limit for writing and recovering a commit
	// journal.
	DefaultMaxJournalBytes int64 = 32 << 20

	// maxJournalTokenLength bounds a journalled transaction token.
	maxJournalTokenLength = 64
)

const (
	// recoveryNone keeps a target that already has its previous content.
	recoveryNone recoveryAction = iota

	// recoveryDiscardCopies removes staged and backup copies for a target that was never
	// replaced.
	recoveryDiscardCopies

	// recoveryRestoreBackup moves the backup over the target.
	recoveryRestoreBackup

	// recoveryRemoveTarget removes a target the commit created.
	recoveryRemoveTarget

	// recoveryImpossible identifies a missing target whose previous contents cannot be
	// restored from a backup.
	recoveryImpossible
)

var (
	// errCommitJournalInvalid reports a journal that is truncated, corrupt, of another
	// version or beyond its bounds. Its checksum only fails when the journal was being
	// written, which is before any file was replaced, so it is discarded.
	errCommitJournalInvalid = errors.New("invalid generation commit journal")

	// errTooManyCommitFiles reports a commit replacing more files than the journal bound.
	errTooManyCommitFiles = errors.New("the generation replaces more files than the commit journal allows")

	// errCommitJournalTooLarge reports a journal that exceeds the configured limit.
	errCommitJournalTooLarge = errors.New("the generation's commit journal exceeds its size bound")

	// errInvalidJournalLimit reports a non-positive journal entry limit.
	errInvalidJournalLimit = errors.New("commit journal entry limit must be positive")
)

// commitJournal records the files a commit is about to replace, so a commit interrupted
// while replacing them is rolled back by the next one.
type commitJournal struct {
	// token is the transaction token that names the commit's staged and backup copies.
	token string

	// entries lists the replaced files in commit order.
	entries []commitJournalEntry

	// generation identifies the commit and, together with token, names its file copies.
	generation uint64
}

// commitJournalEntry is one file a journalled commit replaces.
type commitJournalEntry struct {
	// target is the file being replaced.
	target string

	// hadPrevious is true when the target existed before the commit, so a backup of it was
	// kept.
	hadPrevious bool
}

// recoveryAction is what recovery does to one journalled file.
type recoveryAction int

// journalFileState is what recovery finds on disk for one journalled file.
type journalFileState struct {
	// staged is true when the staged copy still exists.
	staged bool

	// backup is true when the backup still exists.
	backup bool

	// target is true when the target exists.
	target bool
}

// encodeCommitJournal serialises a journal as a checksummed Periwinkle frame.
//
// The frame is verified against the limits registered for recovery and against the
// committer's own bounds, so a journal that could not be read back is never written.
//
// Takes journal (commitJournal) which is the journal to persist.
// Takes maxEntries (int) which bounds the entries recovery accepts.
// Takes maxBytes (int64) which bounds the journal size recovery accepts.
//
// Returns []byte which is the encoded journal.
// Returns error when the journal cannot be encoded, wrapping errCommitJournalTooLarge
// when it exceeds the recovery limits.
func encodeCommitJournal(journal commitJournal, maxEntries int, maxBytes int64) ([]byte, error) {
	if len(journal.entries) > maxEntries {
		return nil, fmt.Errorf("%d entries, limit %d: %w", len(journal.entries), maxEntries, errCommitJournalTooLarge)
	}
	entries := make([]generation_state_pwk.CommitJournalEntry, len(journal.entries))
	for index, entry := range journal.entries {
		entries[index] = generation_state_pwk.CommitJournalEntry{Target: entry.target, HadPrevious: entry.hadPrevious}
	}
	commitJournalDefault.Ensure()
	frame, err := generation_state_pwk.EncodeCommitJournal(nil, &generation_state_pwk.CommitJournal{
		Generation: journal.generation,
		Token:      journal.token,
		Entries:    entries,
	}, wire.WithChecksum(true))
	if errors.Is(err, wire.ErrLimitExceeded) {
		return nil, fmt.Errorf("%w: %w", errCommitJournalTooLarge, err)
	}
	if err != nil {
		return nil, fmt.Errorf("encoding the commit journal: %w", err)
	}
	if int64(len(frame)) > maxBytes {
		return nil, fmt.Errorf("%d bytes, limit %d: %w", len(frame), maxBytes, errCommitJournalTooLarge)
	}
	return frame, nil
}

// decodeCommitJournal validates the persisted commit journal.
//
// It verifies the frame and its checksum and checks for a nonzero generation, an
// alphanumeric token and canonical, distinct target paths.
//
// Takes data ([]byte) which is the persisted journal.
// Takes maxEntries (int) which bounds the entries accepted.
// Takes maxBytes (int64) which bounds the journal size accepted.
//
// Returns commitJournal which is the journal.
// Returns error when any check fails, wrapping errCommitJournalInvalid.
func decodeCommitJournal(data []byte, maxEntries int, maxBytes int64) (commitJournal, error) {
	if int64(len(data)) > maxBytes {
		return commitJournal{}, fmt.Errorf("%d bytes, limit %d: %w", len(data), maxBytes, errCommitJournalInvalid)
	}
	commitJournalDefault.Ensure()
	view, err := generation_state_pwk.OpenCommitJournal(data, nil)
	if err != nil {
		return commitJournal{}, fmt.Errorf("%w: %w", errCommitJournalInvalid, err)
	}
	generation := view.Generation()
	if generation == 0 {
		return commitJournal{}, fmt.Errorf("generation zero: %w", errCommitJournalInvalid)
	}
	token := view.Token()
	if len(token) > maxJournalTokenLength || !validTransactionToken(token) {
		return commitJournal{}, fmt.Errorf("token %q: %w", token, errCommitJournalInvalid)
	}
	if count := view.EntriesLen(); count > maxEntries {
		return commitJournal{}, fmt.Errorf("%d entries, limit %d: %w", count, maxEntries, errCommitJournalInvalid)
	}
	entries, err := readJournalEntries(view)
	if err != nil {
		return commitJournal{}, err
	}
	return commitJournal{token: token, entries: entries, generation: generation}, nil
}

// readJournalEntries reads a journal's entries.
//
// Takes view (generation_state_pwk.CommitJournalView) which is the verified journal.
//
// Returns []commitJournalEntry which holds the entries in commit order.
// Returns error when an entry is invalid or repeated, wrapping errCommitJournalInvalid.
func readJournalEntries(view generation_state_pwk.CommitJournalView) ([]commitJournalEntry, error) {
	count := view.EntriesLen()
	entries := make([]commitJournalEntry, 0, count)
	seen := make(map[string]struct{}, count)
	for index := range count {
		entry := view.EntriesAt(index)
		target := entry.Target()
		if err := validateStagedPath(target); err != nil {
			return nil, fmt.Errorf("%w: %w", errCommitJournalInvalid, err)
		}
		if _, repeated := seen[target]; repeated {
			return nil, fmt.Errorf("target %s repeated: %w", target, errCommitJournalInvalid)
		}
		seen[target] = struct{}{}
		entries = append(entries, commitJournalEntry{target: target, hadPrevious: entry.HadPrevious()})
	}
	return entries, nil
}

// decideRecovery picks what recovery does to one journalled file from what is on disk.
//
// Takes entry (commitJournalEntry) which is the journalled file.
// Takes state (journalFileState) which is what is on disk.
//
// Returns recoveryAction which is the step to take.
func decideRecovery(entry commitJournalEntry, state journalFileState) recoveryAction {
	switch {
	case state.staged:
		return recoveryDiscardCopies
	case state.backup:
		return recoveryRestoreBackup
	case !entry.hadPrevious:
		if state.target {
			return recoveryRemoveTarget
		}
		return recoveryNone
	case state.target:
		return recoveryNone
	default:
		return recoveryImpossible
	}
}

// recoverInterruptedCommit restores the files of an interrupted commit.
//
// Recovery holds the commit lock and restores files in reverse commit order before
// removing the journal. Repeating an interrupted recovery finishes the same rollback. An
// invalid journal is discarded because a torn journal can only precede file replacement.
//
// Returns error when a journalled file cannot be inspected or restored. The journal is
// kept so the next commit tries again.
func (c *GenerationCommitter) recoverInterruptedCommit(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)
	data, err := c.files.ReadFile(commitJournalPath, c.maxJournalBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading the commit journal: %w", err)
	}
	journal, err := decodeCommitJournal(data, c.maxJournalEntries, c.maxJournalBytes)
	if err != nil {
		l.Warn(ctx, "Discarding a commit journal that cannot be read; it was torn before any file was replaced",
			logger_domain.Error(err))
		return c.removeJournal()
	}
	l.Notice(ctx, "Rolling back a generation commit that was interrupted while replacing its files",
		logger_domain.Uint64("generation", journal.generation),
		logger_domain.Int("files", len(journal.entries)))
	directories, err := c.rollBackJournal(ctx, journal)
	if err != nil {
		return err
	}
	if err := c.syncRecoveredDirectories(directories); err != nil {
		return err
	}
	return c.removeJournal()
}

// rollBackJournal restores every journalled file in reverse commit order.
//
// Takes journal (commitJournal) which lists the files.
//
// Returns []string which holds the directories whose entries changed.
// Returns error when a file cannot be inspected or restored.
func (c *GenerationCommitter) rollBackJournal(ctx context.Context, journal commitJournal) ([]string, error) {
	_, l := logger_domain.From(ctx, log)
	suffix := transactionNameSuffix(journal.generation, journal.token)
	changed := make(map[string]struct{})
	for _, entry := range slices.Backward(journal.entries) {
		staged := entry.target + suffix + transactionStagedSuffix
		backup := entry.target + suffix + transactionBackupSuffix
		state, err := c.inspectJournalledFile(entry.target, staged, backup)
		if err != nil {
			return nil, err
		}
		action := decideRecovery(entry, state)
		if action == recoveryImpossible {
			l.Error(ctx, "A journalled file is missing with no backup to restore; it is left as it is",
				logger_domain.String("path", entry.target))
			continue
		}
		if err := c.applyRecovery(action, entry.target, staged, backup); err != nil {
			return nil, err
		}
		if action != recoveryNone {
			changed[path.Dir(entry.target)] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(changed)), nil
}

// inspectJournalledFile reports which of a journalled file's target and copies exist.
//
// Takes target (string) which is the journalled file.
// Takes staged (string) which is its staged copy.
// Takes backup (string) which is its backup.
//
// Returns journalFileState which is what exists.
// Returns error when existence cannot be decided.
func (c *GenerationCommitter) inspectJournalledFile(target, staged, backup string) (journalFileState, error) {
	var state journalFileState
	for _, probe := range []struct {
		found *bool
		path  string
	}{{found: &state.staged, path: staged}, {found: &state.backup, path: backup}, {found: &state.target, path: target}} {
		exists, err := c.files.Exists(probe.path)
		if err != nil {
			return journalFileState{}, fmt.Errorf("checking %s: %w", probe.path, err)
		}
		*probe.found = exists
	}
	return state, nil
}

// applyRecovery takes one recovery step.
//
// Takes action (recoveryAction) which is the step.
// Takes target (string) which is the journalled file.
// Takes staged (string) which is its staged copy.
// Takes backup (string) which is its backup.
//
// Returns error when the step fails.
func (c *GenerationCommitter) applyRecovery(action recoveryAction, target, staged, backup string) error {
	switch action {
	case recoveryDiscardCopies:
		return errors.Join(removeIfPresent(c.files, staged), removeIfPresent(c.files, backup))
	case recoveryRestoreBackup:
		if err := c.files.Rename(backup, target); err != nil {
			return fmt.Errorf("restoring %s: %w", target, err)
		}
		return nil
	case recoveryRemoveTarget:
		return removeIfPresent(c.files, target)
	default:
		return nil
	}
}

// syncRecoveredDirectories makes recovery's renames and removals durable.
//
// Takes directories ([]string) which are the directories whose entries changed.
//
// Returns error when a directory cannot be synced.
func (c *GenerationCommitter) syncRecoveredDirectories(directories []string) error {
	for _, directory := range directories {
		if err := c.files.SyncDirectory(directory); err != nil {
			return fmt.Errorf("syncing directory %s: %w", directory, err)
		}
	}
	return nil
}

// writeJournal makes the transaction journal and its directory entry durable before file
// replacement begins.
//
// Takes transaction (*fileTransaction) which has staged its files.
//
// Returns error when the transaction replaces more files than the bound, the journal is
// larger than recovery reads, or the journal cannot be written.
func (c *GenerationCommitter) writeJournal(ctx context.Context, transaction *fileTransaction) error {
	if len(transaction.steps) > c.maxJournalEntries {
		return fmt.Errorf("%d files, limit %d: %w", len(transaction.steps), c.maxJournalEntries, errTooManyCommitFiles)
	}
	journal, err := encodeCommitJournal(transaction.journal(), c.maxJournalEntries, c.maxJournalBytes)
	if err != nil {
		return err
	}
	if err := c.files.WriteFile(ctx, commitJournalPath, journal); err != nil {
		return fmt.Errorf("writing the commit journal: %w", err)
	}
	if err := c.files.SyncDirectory(distDir); err != nil {
		return fmt.Errorf("syncing the commit journal: %w", err)
	}
	return nil
}

// removeJournal makes journal removal durable, finalising the replacement files as the
// committed generation.
//
// Returns error when the journal cannot be removed or its directory synced.
func (c *GenerationCommitter) removeJournal() error {
	if err := removeIfPresent(c.files, commitJournalPath); err != nil {
		return fmt.Errorf("removing the commit journal: %w", err)
	}
	if err := c.files.SyncDirectory(distDir); err != nil {
		return fmt.Errorf("syncing the removal of the commit journal: %w", err)
	}
	return nil
}

// WithMaxJournalEntries bounds the files one commit may replace. A generation replacing
// more is refused before anything is written.
//
// Takes limit (int) which is the bound. It must be positive.
//
// Returns GenerationCommitterOption which sets the bound.
func WithMaxJournalEntries(limit int) GenerationCommitterOption {
	return func(committer *GenerationCommitter) {
		committer.maxJournalEntries = limit
	}
}

// WithMaxJournalBytes bounds the encoded size of one commit's journal, which is also the
// most recovery reads. A generation whose journal is larger is refused before any file is
// replaced.
//
// Takes limit (int64) which is the bound. It must be positive.
//
// Returns GenerationCommitterOption which sets the bound.
func WithMaxJournalBytes(limit int64) GenerationCommitterOption {
	return func(committer *GenerationCommitter) {
		committer.maxJournalBytes = limit
	}
}

// validTransactionToken accepts one to maxJournalTokenLength ASCII letters and digits.
//
// Takes token (string) which is the token.
//
// Returns bool which is true for a usable token.
func validTransactionToken(token string) bool {
	if token == "" || len(token) > maxJournalTokenLength {
		return false
	}
	for _, character := range []byte(token) {
		isDigit := character >= '0' && character <= '9'
		isLetter := (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z')
		if !isDigit && !isLetter {
			return false
		}
	}
	return true
}

// removeIfPresent removes an entry, treating one already gone as removed.
//
// Takes files (GenerationFileStorePort) which is the file system.
// Takes target (string) which is the entry to remove.
//
// Returns error when the entry exists but cannot be removed.
func removeIfPresent(files GenerationFileStorePort, target string) error {
	if err := files.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing %s: %w", target, err)
	}
	return nil
}
