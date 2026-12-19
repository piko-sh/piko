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
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"sync"
	"sync/atomic"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/seo/seo_dto"
)

const (
	// stagedPathRoot is the directory every staged file and orphan lives under.
	stagedPathRoot = distDir + "/"

	// transactionTokenBytes is the number of random bytes in a commit's name token.
	transactionTokenBytes = 8
)

var (
	// ErrStaleGeneration reports a generation at or below one already committed, which is
	// never applied so an older result cannot overwrite a newer one.
	ErrStaleGeneration = errors.New("generation is not newer than the committed generation")

	// errUnnumberedGeneration reports a staged generation or script publication without a
	// generation number.
	errUnnumberedGeneration = errors.New("generation has no number")

	// errInvalidStagedPath reports a staged path that is empty, absolute, not canonical,
	// outside dist/ or staged twice.
	errInvalidStagedPath = errors.New("invalid staged path")

	// errGenerationPartlyPublished reports a generation whose files and manifest were
	// committed but whose orphan removal, client scripts or SEO artefacts failed.
	errGenerationPartlyPublished = errors.New("generation committed but not fully published")

	// errNoStagedGeneration reports a commit without a staged generation.
	errNoStagedGeneration = errors.New("no staged generation to commit")

	// errMissingCommitPort reports a committer constructed without a required port.
	errMissingCommitPort = errors.New("generation commit port is required")
)

// StagedFile is one file of a staged generation.
type StagedFile struct {
	// Path is the slash-separated path relative to the project root, under dist/.
	Path string

	// Content is the complete file content.
	Content []byte
}

// StagedGeneration is everything one GenerateProject call produced, staged in memory
// until a GenerationCommitter applies it. Nothing in it has been written or published.
type StagedGeneration struct {
	// Manifest describes the project's pages, partials and routes. The applier encodes it
	// and commits it last.
	Manifest *pagecontract_dto.Manifest

	// SEOView is the project view the SEO artefacts are generated from after the commit.
	SEOView *seo_dto.ProjectView

	// pageOutputs holds the page outputs recorded in the output ledger once the generation
	// is committed, or nil when the generator always regenerates.
	pageOutputs *stagedPageOutputs

	// Artefacts holds the generated component Go files and the register file.
	Artefacts []*EmittedComponent

	// Files holds the generated collection, search, translation and action files relative to
	// the project root.
	Files []StagedFile

	// ArtefactFiles holds the files of Artefacts, relative to the project root, in path
	// order.
	ArtefactFiles []StagedFile

	// Scripts holds the compiled client scripts stored after the commit, in artefact ID
	// order.
	Scripts []CompiledScript

	// OrphanDirs lists generated component directories with no current component, relative
	// to the project root, removed after the commit.
	OrphanDirs []string

	// ReusedOutputs counts component artefacts whose existing files are kept without staging
	// new content.
	ReusedOutputs int

	// StreamedComponents counts components whose emission during annotation was used.
	StreamedComponents int

	// ComponentsEmittedAtJoin counts components emitted after annotation finished.
	ComponentsEmittedAtJoin int

	// DroppedEmissions counts emissions made during annotation but not used because they
	// were superseded.
	DroppedEmissions int

	// Generation numbers this generation, issued by the project's GenerationSequence. A
	// committer never applies a generation at or below the one committed last.
	Generation uint64
}

// GenerationCommitPorts holds the services required to commit a generation. Builds
// without SEO output use DisabledSEOService.
type GenerationCommitPorts struct {
	// Files is the file system the staged files, the manifest and the orphan removal apply
	// to.
	Files GenerationFileStorePort

	// Scripts stores the generation's client scripts.
	Scripts PKScriptStorePort

	// SEO generates the sitemap and robots.txt from the staged view.
	SEO SEOServicePort
}

// GenerationCommitter publishes staged generations in order.
//
// It commits files, the generation record and then the manifest in one recoverable
// transaction. Orphan removal, script publication and SEO generation follow the file
// commit. The commit lock serialises writers across processes on platforms with file
// locking. ErrStaleGeneration rejects numbers at or below the committed generation.
type GenerationCommitter struct {
	// files is the file system the generation's files apply to.
	files GenerationFileStorePort

	// scripts stores the generation's client scripts.
	scripts PKScriptStorePort

	// seo generates the SEO artefacts.
	seo SEOServicePort

	// nameToken returns a token unique to one commit, naming its staged and backup copies.
	nameToken func() (string, error)

	// lastPublication closes when the latest commit finishes its publication attempt and is
	// nil before the first commit.
	lastPublication chan struct{}

	// maxJournalBytes bounds the encoded size of one commit's journal.
	maxJournalBytes int64

	// maxJournalEntries bounds the files one commit may replace.
	maxJournalEntries int

	// committedSeen caches the highest observed committed generation to reject stale work
	// before acquiring the commit lock.
	//
	// The generation recorded on disk is authoritative under the lock.
	committedSeen atomic.Uint64

	// swept records whether leftover copies have been cleaned up under the commit lock.
	swept bool

	// mu serialises file commits and guards lastPublication. Publication runs after unlock.
	mu sync.Mutex
}

// committedGeneration records the file commit result and its place in publication order.
type committedGeneration struct {
	// previous closes when the preceding commit finishes its publication attempt and is nil
	// for the first commit.
	previous chan struct{}

	// published closes when this commit finishes its publication attempt.
	published chan struct{}

	// cleanupErr joins errors removing backups and orphan directories.
	cleanupErr error

	// written counts the files replaced.
	written int

	// unchanged counts the files that already held their staged content.
	unchanged int
}

// GenerationCommitterOption configures a GenerationCommitter.
type GenerationCommitterOption func(*GenerationCommitter)

// NewGenerationCommitter creates a committer.
//
// Takes ports (GenerationCommitPorts) which are the file system, script store and SEO
// service to apply generations to.
// Takes options (...GenerationCommitterOption) which adjust its bounds.
//
// Returns *GenerationCommitter which applies staged generations.
// Returns error when a port is nil (wrapping errMissingCommitPort) or a bound is invalid.
func NewGenerationCommitter(ports GenerationCommitPorts, options ...GenerationCommitterOption) (*GenerationCommitter, error) {
	required := []struct {
		name    string
		missing bool
	}{
		{name: "Files", missing: ports.Files == nil},
		{name: "Scripts", missing: ports.Scripts == nil},
		{name: "SEO", missing: ports.SEO == nil},
	}
	for _, port := range required {
		if port.missing {
			return nil, fmt.Errorf("%s: %w", port.name, errMissingCommitPort)
		}
	}
	committer := &GenerationCommitter{
		files:             ports.Files,
		scripts:           ports.Scripts,
		seo:               ports.SEO,
		nameToken:         randomTransactionToken,
		maxJournalBytes:   DefaultMaxJournalBytes,
		maxJournalEntries: DefaultMaxJournalEntries,
		committedSeen:     atomic.Uint64{},
		lastPublication:   nil,
		swept:             false,
		mu:                sync.Mutex{},
	}
	for _, option := range options {
		option(committer)
	}
	if committer.maxJournalEntries <= 0 || committer.maxJournalBytes <= 0 {
		return nil, errInvalidJournalLimit
	}
	return committer, nil
}

// Commit publishes a staged generation's files, manifest, client scripts and SEO
// artefacts.
//
// The commit lock serialises file replacement and orphan removal. Commit recovers
// interrupted replacements and verifies reused files before writing. Identical files keep
// their modification times. A failed replacement triggers rollback. The next commit
// recovers an interrupted transaction.
//
// After releasing the lock, commits update the ledger and publish scripts and SEO
// artefacts in commit order, even after cancellation. A generation superseded before its
// SEO step leaves that step to the newer generation.
//
// Takes staged (*StagedGeneration) which is the generation to apply.
// Takes manifest (StagedFile) which is the encoded manifest, committed last.
//
// Returns error when validation, recovery, verification or file replacement fails. A
// changed or unreadable reused file wraps errReusedPageOutputChanged. Cleanup or
// publication errors wrap errGenerationPartlyPublished and leave the files committed.
func (c *GenerationCommitter) Commit(ctx context.Context, staged *StagedGeneration, manifest StagedFile) error {
	ctx, l := logger_domain.From(ctx, log)
	files, err := c.validatedFileList(staged, manifest)
	if err != nil {
		return err
	}
	committed, err := c.commitLocked(ctx, staged, files)
	if err != nil {
		return err
	}
	defer close(committed.published)
	l.Internal(ctx, "Committed generation files",
		logger_domain.Int("written", committed.written),
		logger_domain.Int("unchanged", committed.unchanged))
	if committed.previous != nil {
		<-committed.previous
	}

	publishCtx := context.WithoutCancel(ctx)
	recordPageOutputs(publishCtx, staged)
	if err := errors.Join(committed.cleanupErr, c.publish(publishCtx, staged)); err != nil {
		return fmt.Errorf("generation %d: %w: %w", staged.Generation, errGenerationPartlyPublished, err)
	}
	return nil
}

// commitLocked commits files, removes orphan directories and reserves the generation's
// publication turn.
//
// Takes staged (*StagedGeneration) which is the generation to apply.
// Takes files ([]StagedFile) which are the files in commit order.
//
// Returns committedGeneration which describes the commit and its publication turn.
// Returns error when the lock cannot be taken, the preparation fails or the files could
// not be committed.
//
// Concurrency: The committer and file store locks cover file replacement and orphan
// removal. Both are released before publication.
func (c *GenerationCommitter) commitLocked(ctx context.Context, staged *StagedGeneration, files []StagedFile) (committedGeneration, error) {
	ctx, l := logger_domain.From(ctx, log)
	c.mu.Lock()
	defer c.mu.Unlock()
	lock, err := c.files.LockCommits(ctx)
	if err != nil {
		return committedGeneration{}, fmt.Errorf("committing generation %d: taking the commit lock: %w", staged.Generation, err)
	}
	defer func() {
		if err := lock.Close(); err != nil {
			l.Warn(ctx, "Could not release the generation commit lock", logger_domain.Error(err))
		}
	}()
	if err := c.prepare(ctx, staged); err != nil {
		return committedGeneration{}, fmt.Errorf("committing generation %d: %w", staged.Generation, err)
	}
	transaction, err := c.replaceFiles(ctx, staged.Generation, files)
	if err != nil {
		return committedGeneration{}, fmt.Errorf("committing generation %d: %w", staged.Generation, err)
	}
	c.committedSeen.Store(max(c.committedSeen.Load(), staged.Generation))
	committed := committedGeneration{
		previous:   c.lastPublication,
		published:  make(chan struct{}),
		cleanupErr: errors.Join(transaction.discardBackups(), c.removeOrphans(ctx, staged.OrphanDirs)),
		written:    len(transaction.steps),
		unchanged:  transaction.unchanged,
	}
	c.lastPublication = committed.published
	return committed, nil
}

// validatedFileList validates the generation and paths and lists the staged files, ending
// with the generation record and manifest.
//
// Takes staged (*StagedGeneration) which is the generation to apply.
// Takes manifest (StagedFile) which is the encoded manifest.
//
// Returns []StagedFile which lists the files in commit order.
// Returns error when the generation is missing, unnumbered or known to be stale, its
// record cannot be encoded, or a path is invalid.
func (c *GenerationCommitter) validatedFileList(staged *StagedGeneration, manifest StagedFile) ([]StagedFile, error) {
	if staged == nil {
		return nil, errNoStagedGeneration
	}
	if staged.Generation == 0 {
		return nil, errUnnumberedGeneration
	}
	if seen := c.committedSeen.Load(); staged.Generation <= seen {
		return nil, fmt.Errorf("committing generation %d after %d: %w", staged.Generation, seen, ErrStaleGeneration)
	}
	files := make([]StagedFile, 0, len(staged.Files)+len(staged.ArtefactFiles)+2)
	files = append(files, staged.Files...)
	files = append(files, staged.ArtefactFiles...)
	record, err := encodeGenerationRecord(staged.Generation)
	if err != nil {
		return nil, fmt.Errorf("recording generation %d: %w", staged.Generation, err)
	}
	files = append(files, StagedFile{Path: generationRecordPath, Content: record}, manifest)
	if err := validateStagedPaths(files, staged.OrphanDirs); err != nil {
		return nil, fmt.Errorf("committing generation %d: %w", staged.Generation, err)
	}
	return files, nil
}

// prepare rolls back an interrupted commit before checking the generation number and
// verifying reused files.
//
// The first commit also removes leftover copies. Call with the commit lock held.
//
// Takes staged (*StagedGeneration) which is the generation to apply.
//
// Returns error when the rollback fails, the generation is stale or a reused page output
// changed.
func (c *GenerationCommitter) prepare(ctx context.Context, staged *StagedGeneration) error {
	if err := c.recoverInterruptedCommit(ctx); err != nil {
		return fmt.Errorf("recovering an interrupted commit: %w", err)
	}
	if !c.swept {
		c.sweepLeftovers(ctx)
		c.swept = true
	}
	committed, err := readCommittedGeneration(ctx, c.files)
	if err != nil {
		return err
	}
	c.committedSeen.Store(max(c.committedSeen.Load(), committed))
	if staged.Generation <= committed {
		return fmt.Errorf("after %d: %w", committed, ErrStaleGeneration)
	}
	return staged.pageOutputs.verifyReused(ctx)
}

// replaceFiles stages, journals and replaces the files, then removes the journal, which
// commits them. A failure before the journal is removed rolls the transaction back.
//
// Takes generation (uint64) which numbers the commit.
// Takes files ([]StagedFile) which are the files in commit order.
//
// Returns *fileTransaction which holds the backups to discard.
// Returns error when the files could not be committed. The previous files are restored.
func (c *GenerationCommitter) replaceFiles(ctx context.Context, generation uint64, files []StagedFile) (*fileTransaction, error) {
	token, err := c.nameToken()
	if err != nil {
		return nil, fmt.Errorf("naming the staged copies: %w", err)
	}
	transaction := newFileTransaction(c.files, generation, token)
	if err := transaction.stage(ctx, files); err != nil {
		c.abandon(ctx, transaction, false)
		return nil, err
	}
	if err := c.writeJournal(ctx, transaction); err != nil {
		c.abandon(ctx, transaction, true)
		return nil, err
	}
	for _, step := range []func() error{transaction.replace, transaction.syncDirectories, c.removeJournal} {
		if err := step(); err != nil {
			c.abandon(ctx, transaction, true)
			return nil, err
		}
	}
	return transaction, nil
}

// abandon rolls a failed transaction back and removes its journal once nothing is left to
// restore. When the rollback is incomplete the journal is kept, so the next commit
// finishes it.
//
// Takes transaction (*fileTransaction) which failed.
// Takes journalled (bool) which is true once the journal may have been written.
func (c *GenerationCommitter) abandon(ctx context.Context, transaction *fileTransaction, journalled bool) {
	ctx, l := logger_domain.From(ctx, log)
	rollbackErr := transaction.rollback()
	if rollbackErr != nil {
		l.Error(ctx, "Rolling back a failed generation left files behind; the next commit finishes the rollback",
			logger_domain.Error(rollbackErr))
	}
	if !journalled || rollbackErr != nil {
		return
	}
	if err := c.removeJournal(); err != nil {
		l.Warn(ctx, "Could not remove the journal of a rolled back commit; the next commit removes it",
			logger_domain.Error(err))
	}
}

// sweepLeftovers removes staged and backup copies left by failed commits.
//
// It runs under the commit lock after rollback. Cleanup failures are logged and leftover
// copies are ignored.
func (c *GenerationCommitter) sweepLeftovers(ctx context.Context) {
	ctx, l := logger_domain.From(ctx, log)
	files, err := c.files.ListFiles(distDir)
	if err != nil {
		l.Warn(ctx, "Could not list dist for leftover generation copies", logger_domain.Error(err))
		return
	}
	var failures []error
	removed := 0
	for _, filePath := range files {
		if !isTransactionLeftover(filePath) {
			continue
		}
		if err := c.files.Remove(filePath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, fmt.Errorf("removing %s: %w", filePath, err))
			continue
		}
		removed++
	}
	if removed > 0 {
		l.Notice(ctx, "Removed copies left behind by an interrupted generation commit", logger_domain.Int("removed", removed))
	}
	if err := errors.Join(failures...); err != nil {
		l.Warn(ctx, "Could not remove every leftover generation copy", logger_domain.Error(err))
	}
}

// removeOrphans removes the generated directories the generation no longer has. Call with
// the commit lock held, so no later commit writes into a directory being removed.
//
// Takes orphans ([]string) which are the directories to remove.
//
// Returns error which joins the removal failures.
func (c *GenerationCommitter) removeOrphans(ctx context.Context, orphans []string) error {
	ctx, l := logger_domain.From(ctx, log)
	var failures []error
	for _, orphan := range orphans {
		l.Internal(ctx, "Removing orphaned generated directory", logger_domain.String("path", orphan))
		if err := c.files.RemoveAll(orphan); err != nil {
			failures = append(failures, fmt.Errorf("removing orphaned directory %s: %w", orphan, err))
		}
	}
	return errors.Join(failures...)
}

// publish publishes client scripts and SEO artefacts after the files commit.
//
// It attempts each step even if an earlier one fails. The SEO artefacts are left to a
// newer committed generation when one exists, so an older view never replaces a newer
// one.
//
// Takes staged (*StagedGeneration) which is the committed generation.
//
// Returns error which joins the publication failures.
func (c *GenerationCommitter) publish(ctx context.Context, staged *StagedGeneration) error {
	ctx, l := logger_domain.From(ctx, log)
	var failures []error
	if err := c.scripts.StoreScripts(ctx, staged.Generation, staged.Scripts); err != nil {
		failures = append(failures, fmt.Errorf("storing client scripts: %w", err))
	}
	committed, err := readCommittedGeneration(ctx, c.files)
	if err != nil {
		failures = append(failures, err)
	}
	if committed > staged.Generation {
		l.Internal(ctx, "Leaving the SEO artefacts to a newer committed generation",
			logger_domain.Uint64("generation", staged.Generation),
			logger_domain.Uint64("committed", committed))
		return errors.Join(failures...)
	}
	view := staged.SEOView
	if view == nil {
		view = &seo_dto.ProjectView{}
	}
	if err := c.seo.GenerateArtefacts(ctx, view); err != nil {
		failures = append(failures, fmt.Errorf("generating SEO artefacts: %w", err))
	}
	return errors.Join(failures...)
}

// randomTransactionToken returns a random token for a commit's staged and backup copies.
//
// Returns string which is the token in hexadecimal.
// Returns error when the system's random source fails.
func randomTransactionToken() (string, error) {
	token := make([]byte, transactionTokenBytes)
	if _, err := rand.Read(token); err != nil {
		return "", fmt.Errorf("reading random bytes: %w", err)
	}
	return hex.EncodeToString(token), nil
}

// recordPageOutputs saves the committed generation's outputs for reuse. A failure is
// reported, and the next build regenerates any unrecorded output.
//
// Takes staged (*StagedGeneration) which was committed.
func recordPageOutputs(ctx context.Context, staged *StagedGeneration) {
	ctx, l := logger_domain.From(ctx, log)
	if err := staged.pageOutputs.record(ctx); err != nil {
		l.Warn(ctx, "Could not record every committed page output; those pages are regenerated by the next build",
			logger_domain.Error(err))
	}
}

// validateStagedPaths checks that every staged file and orphan path is canonical,
// relative, under dist/ and that no file is staged twice.
//
// Takes files ([]StagedFile) which are the files to commit.
// Takes orphans ([]string) which are the directories to remove.
//
// Returns error which wraps errInvalidStagedPath and names the first bad path.
func validateStagedPaths(files []StagedFile, orphans []string) error {
	seen := make(map[string]struct{}, len(files))
	for _, file := range files {
		if err := validateStagedPath(file.Path); err != nil {
			return err
		}
		if _, duplicate := seen[file.Path]; duplicate {
			return fmt.Errorf("%q staged twice: %w", file.Path, errInvalidStagedPath)
		}
		seen[file.Path] = struct{}{}
	}
	for _, orphan := range orphans {
		if err := validateStagedPath(orphan); err != nil {
			return err
		}
	}
	return nil
}

// validateStagedPath checks one staged path.
//
// Takes stagedPath (string) which is the path to check.
//
// Returns error which wraps errInvalidStagedPath when the path is not a canonical
// relative path under dist/.
func validateStagedPath(stagedPath string) error {
	if stagedPath == "" || path.IsAbs(stagedPath) || path.Clean(stagedPath) != stagedPath ||
		!strings.HasPrefix(stagedPath, stagedPathRoot) || strings.Contains(stagedPath, "\\") {
		return fmt.Errorf("%q: %w", stagedPath, errInvalidStagedPath)
	}
	return nil
}
