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

package coordinator_adapters

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/cespare/xxhash/v2"

	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	// collectionContentDirectory is the project directory static collections read.
	collectionContentDirectory = "content"

	// racyContentWindow limits reuse of hashes for recently modified files because same-size
	// rewrites can share a modification time.
	racyContentWindow = 2 * time.Second

	// contentDigestSeparator ends each field of the content digest, so adjacent fields
	// cannot run together.
	contentDigestSeparator = "\x00"

	// contentRootMarker starts the field naming a module content directory, so its entries
	// cannot be confused with the project's.
	contentRootMarker = "root:"

	// defaultContentVersionEntryLimit bounds how many entries one digest walks unless
	// configured otherwise.
	defaultContentVersionEntryLimit = 1_000_000

	// DefaultContentVersionFileLimit bounds the size of one content file the digest reads
	// unless configured otherwise.
	DefaultContentVersionFileLimit = 1 << 30

	// contentMemoKeySeparator joins a walked root and a path into a memo key.
	contentMemoKeySeparator = "\x00"
)

// DiskContentVersion digests a project's content directory, and the directories its
// collections source content from in other modules, by the path, mode, size and content
// hash of every entry, so the version follows the bytes and not their timestamps.
//
// Each file's content hash is remembered with the size and modification time it was read
// at. A later digest in the same process reuses it while the file's stat is unchanged and
// older than the racy window, so an unchanged file is read once per process. Only the
// files of the latest digest are remembered. Safe for concurrent use.
type DiskContentVersion struct {
	// openSandbox opens a read-only sandbox at a project root.
	openSandbox func(baseDir string) (safedisk.Sandbox, error)

	// openContentRoot opens a read-only sandbox confined to one module content directory.
	openContentRoot func(root string) (safedisk.Sandbox, error)

	// clock tells which files were modified recently.
	clock clock.Clock

	// remembered maps a walked root and path to the content hash last read, under mu.
	remembered map[string]rememberedContentHash

	// entryLimit bounds how many entries one digest walks.
	entryLimit int

	// fileLimit bounds the size of one content file the digest reads.
	fileLimit int64

	// mu guards remembered and is never held while a file is read.
	mu sync.Mutex
}

// rememberedContentHash is a content file's hash and the stat it was read at.
type rememberedContentHash struct {
	// size is the file's size when it was read.
	size int64

	// modTimeNanos is the file's modification time when it was read.
	modTimeNanos int64

	// hash is the xxhash of the file's content.
	hash uint64
}

// DiskContentVersionOption configures a content digester.
type DiskContentVersionOption func(*DiskContentVersion)

// contentWalk is the state of one digest across the directories it walks.
type contentWalk struct {
	// hasher receives every digested field.
	hasher *xxhash.Digest

	// racySince is the earliest modification time whose remembered hash is not trusted.
	racySince time.Time

	// previous holds the hashes remembered before this digest and must remain read-only.
	previous map[string]rememberedContentHash

	// next collects the hashes this digest read or reused.
	next map[string]rememberedContentHash

	// root names the directory being walked in memo keys.
	root string

	// fileLimit bounds the size of one content file.
	fileLimit int64

	// remaining is how many more entries the walk may visit.
	remaining int
}

var (
	_ coordinator_domain.ContentVersionPort = (*DiskContentVersion)(nil)

	// ErrContentVersionFileLimit is returned when a collection content file is larger than
	// the digest reads.
	ErrContentVersionFileLimit = errors.New("collection content file exceeds the digest size limit")

	// ErrContentVersionEntryLimit is returned when collection content holds more entries
	// than one digest may walk.
	ErrContentVersionEntryLimit = errors.New("collection content exceeds the digest entry limit")
)

// WithContentVersionClock sets the clock that tells which files were modified recently.
//
// Takes contentClock (clock.Clock) which replaces the real clock when not nil.
//
// Returns DiskContentVersionOption which sets the clock.
func WithContentVersionClock(contentClock clock.Clock) DiskContentVersionOption {
	return func(digester *DiskContentVersion) {
		if contentClock != nil {
			digester.clock = contentClock
		}
	}
}

// WithContentVersionEntryLimit sets how many entries one digest may walk across the
// project's content directory and every module content directory.
//
// Takes limit (int) which replaces the default when positive.
//
// Returns DiskContentVersionOption which sets the limit.
func WithContentVersionEntryLimit(limit int) DiskContentVersionOption {
	return func(digester *DiskContentVersion) {
		if limit > 0 {
			digester.entryLimit = limit
		}
	}
}

// WithContentVersionFileLimit sets the largest content file the digest reads. A larger
// file fails the digest.
//
// Takes limit (int64) which replaces the default when positive.
//
// Returns DiskContentVersionOption which sets the limit.
func WithContentVersionFileLimit(limit int64) DiskContentVersionOption {
	return func(digester *DiskContentVersion) {
		if limit > 0 {
			digester.fileLimit = limit
		}
	}
}

// WithContentRootSandbox sets how a module content directory is opened.
//
// Takes openContentRoot (func(root string) (safedisk.Sandbox, error)) which replaces the
// default sandbox confined to the directory when not nil.
//
// Returns DiskContentVersionOption which sets the opener.
func WithContentRootSandbox(openContentRoot func(root string) (safedisk.Sandbox, error)) DiskContentVersionOption {
	return func(digester *DiskContentVersion) {
		if openContentRoot != nil {
			digester.openContentRoot = openContentRoot
		}
	}
}

// NewDiskContentVersion creates a content digester.
//
// Takes openSandbox (func(baseDir string) (safedisk.Sandbox, error)) which opens a
// read-only sandbox at a project root.
// Takes options (...DiskContentVersionOption) which adjust the digester.
//
// Returns *DiskContentVersion which digests content directories.
func NewDiskContentVersion(openSandbox func(baseDir string) (safedisk.Sandbox, error), options ...DiskContentVersionOption) *DiskContentVersion {
	digester := &DiskContentVersion{
		openSandbox:     openSandbox,
		openContentRoot: openContentRootSandbox,
		clock:           clock.RealClock(),
		remembered:      nil,
		entryLimit:      defaultContentVersionEntryLimit,
		fileLimit:       DefaultContentVersionFileLimit,
		mu:              sync.Mutex{},
	}
	for _, option := range options {
		option(digester)
	}
	return digester
}

// ContentVersion digests the project's content directory and every module content
// directory. A missing directory has a fixed contribution.
//
// Takes baseDir (string) which is the project root.
// Takes contentRoots ([]string) which are the module content directories.
//
// Returns string which is the digest.
// Returns error when a directory cannot be walked, holds more entries than the limit,
// holds a file larger than the file limit, or the context ends during the walk.
//
// Concurrency: Safe for concurrent use. The remembered hashes are read and replaced under
// the mutex, which is not held while files are read.
func (d *DiskContentVersion) ContentVersion(ctx context.Context, baseDir string, contentRoots []string) (string, error) {
	d.mu.Lock()
	previous := d.remembered
	d.mu.Unlock()
	walk := &contentWalk{
		hasher:    xxhash.New(),
		racySince: d.clock.Now().Add(-racyContentWindow),
		previous:  previous,
		next:      make(map[string]rememberedContentHash, len(previous)),
		root:      baseDir,
		fileLimit: d.fileLimit,
		remaining: d.entryLimit,
	}
	sandbox, err := d.openSandbox(baseDir)
	if err != nil {
		return "", fmt.Errorf("opening project for content digest: %w", err)
	}
	err = walk.directory(ctx, sandbox, collectionContentDirectory)
	_ = sandbox.Close()
	if err != nil {
		return "", fmt.Errorf("walking content directory: %w", err)
	}
	for _, root := range contentRoots {
		if err := d.digestContentRoot(ctx, walk, root); err != nil {
			return "", fmt.Errorf("walking module content directory %q: %w", root, err)
		}
	}
	d.mu.Lock()
	d.remembered = walk.next
	d.mu.Unlock()
	return hex.EncodeToString(walk.hasher.Sum(nil)), nil
}

// digestContentRoot adds one module content directory to the digest.
//
// Takes walk (*contentWalk) which receives the directory.
// Takes root (string) which is the directory.
//
// Returns error when the directory cannot be walked.
func (d *DiskContentVersion) digestContentRoot(ctx context.Context, walk *contentWalk, root string) error {
	_, _ = walk.hasher.WriteString(contentRootMarker + root)
	_, _ = walk.hasher.WriteString(contentDigestSeparator)
	sandbox, err := d.openContentRoot(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = sandbox.Close() }()
	walk.root = root
	return walk.directory(ctx, sandbox, ".")
}

// directory walks one directory of a sandbox into the digest. A missing directory adds
// nothing.
//
// Takes sandbox (safedisk.Sandbox) which reads the directory.
// Takes path (string) which is the directory within the sandbox.
//
// Returns error when the walk fails, exceeds the entry limit or the context ends.
func (w *contentWalk) directory(ctx context.Context, sandbox safedisk.Sandbox, path string) error {
	err := sandbox.WalkDir(path, func(entryPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		w.remaining--
		if w.remaining < 0 {
			return ErrContentVersionEntryLimit
		}
		return w.entry(sandbox, entryPath, entry)
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// entry hashes one content path and, for a file, its mode, size and contents.
//
// Takes sandbox (safedisk.Sandbox) which reads the file.
// Takes path (string) which is the entry's path within the sandbox.
// Takes entry (fs.DirEntry) which is the entry.
//
// Returns error when the entry cannot be described or read, or the file is larger than
// the limit.
func (w *contentWalk) entry(sandbox safedisk.Sandbox, path string, entry fs.DirEntry) error {
	_, _ = w.hasher.WriteString(path)
	_, _ = w.hasher.WriteString(contentDigestSeparator)
	if entry.IsDir() {
		return nil
	}
	info, err := entry.Info()
	if err != nil {
		return err
	}
	writeContentEntryIdentity(w.hasher, info)
	if !info.Mode().IsRegular() {
		return nil
	}
	hash, err := w.contentHash(sandbox, path, info)
	if err != nil {
		return err
	}
	_, _ = w.hasher.WriteString(strconv.FormatUint(hash, 16))
	_, _ = w.hasher.WriteString(contentDigestSeparator)
	return nil
}

// contentHash returns a file's content hash, reusing the remembered one while the file's
// stat is unchanged and older than the racy window.
//
// Takes sandbox (safedisk.Sandbox) which reads the file.
// Takes path (string) which is the file's path within the sandbox.
// Takes info (fs.FileInfo) which is the file's stat.
//
// Returns uint64 which is the xxhash of the content.
// Returns error when the file cannot be read or is larger than the limit.
func (w *contentWalk) contentHash(sandbox safedisk.Sandbox, path string, info fs.FileInfo) (uint64, error) {
	key := w.root + contentMemoKeySeparator + path
	current := rememberedContentHash{size: info.Size(), modTimeNanos: info.ModTime().UnixNano(), hash: 0}
	racy := !info.ModTime().Before(w.racySince)
	if remembered, ok := w.previous[key]; ok && !racy &&
		remembered.size == current.size && remembered.modTimeNanos == current.modTimeNanos {
		w.next[key] = remembered
		return remembered.hash, nil
	}
	hash, err := hashContentFile(sandbox, path, w.fileLimit)
	if err != nil {
		return 0, err
	}
	if !racy {
		current.hash = hash
		w.next[key] = current
	}
	return hash, nil
}

// openContentRootSandbox opens a read-only sandbox confined to one module content
// directory.
//
// Takes root (string) which is the directory.
//
// Returns safedisk.Sandbox which reads only beneath root.
// Returns error when the sandbox cannot be created, wrapping fs.ErrNotExist when the
// directory is missing.
func openContentRootSandbox(root string) (safedisk.Sandbox, error) {
	if _, err := os.Stat(root); err != nil {
		return nil, err
	}
	factory, err := safedisk.NewFactory(safedisk.FactoryConfig{Enabled: true, AllowedPaths: []string{root}, CWD: root})
	if err != nil {
		return nil, fmt.Errorf("creating sandbox factory for %q: %w", root, err)
	}
	return factory.Create("collection content root", root, safedisk.ModeReadOnly)
}

// writeContentEntryIdentity writes a content file's mode and size.
//
// Takes hasher (*xxhash.Digest) which receives the fields.
// Takes info (fs.FileInfo) which describes the file.
func writeContentEntryIdentity(hasher *xxhash.Digest, info fs.FileInfo) {
	_, _ = hasher.WriteString(info.Mode().String())
	_, _ = hasher.WriteString(contentDigestSeparator)
	_, _ = hasher.WriteString(strconv.FormatInt(info.Size(), 10))
	_, _ = hasher.WriteString(contentDigestSeparator)
}

// hashContentFile streams a file into a content hash, refusing one larger than limit.
//
// Takes sandbox (safedisk.Sandbox) which reads the file.
// Takes path (string) which is the file's path within the sandbox.
// Takes limit (int64) which bounds its size.
//
// Returns uint64 which is the xxhash of the content.
// Returns error when the file cannot be read or is larger than limit, wrapping
// ErrContentVersionFileLimit.
func hashContentFile(sandbox safedisk.Sandbox, path string, limit int64) (uint64, error) {
	file, err := sandbox.Open(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = file.Close() }()
	hasher := xxhash.New()
	read, err := io.Copy(hasher, io.LimitReader(file, limit+1))
	if err != nil {
		return 0, fmt.Errorf("reading %s: %w", path, err)
	}
	if read > limit {
		return 0, fmt.Errorf("%s is larger than %d bytes: %w", path, limit, ErrContentVersionFileLimit)
	}
	return hasher.Sum64(), nil
}
