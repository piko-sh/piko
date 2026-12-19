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

package generator_adapters

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"piko.sh/piko/internal/filelock"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/safedisk"
)

const (
	// commitLockDirectory is the directory holding the generation commit lock file.
	commitLockDirectory = "dist"

	// commitLockFileName is the file whose exclusive lock serialises generation commits. Its
	// leading dot keeps it out of embedded directory trees.
	commitLockFileName = ".piko-generation.lock"

	// commitLockRetryInterval is how often a commit waiting for the lock tries again.
	commitLockRetryInterval = 25 * time.Millisecond
)

var (
	_ generator_domain.GenerationFileStorePort = (*SandboxGenerationFileStore)(nil)

	// errNoGenerationSandbox reports a generation file store constructed without a sandbox.
	errNoGenerationSandbox = errors.New("generation file store needs a sandbox")

	// errSymlinkedGenerationPath reports a removal whose path passes through a symbolic
	// link, which could reach files outside the generated tree.
	errSymlinkedGenerationPath = errors.New("generated path passes through a symbolic link")
)

// SandboxGenerationFileStore implements GenerationFileStorePort on a sandbox rooted at
// the project root, so every committed path stays inside the project.
//
// It does not own the sandbox. The caller closes it after the last commit.
type SandboxGenerationFileStore struct {
	// sandbox is the read-write sandbox rooted at the project root.
	sandbox safedisk.Sandbox
}

// commitLock is a held generation commit lock.
type commitLock struct {
	// handle is the open lock file, which holds the lock while open.
	handle safedisk.FileHandle
}

// NewSandboxGenerationFileStore creates a file store over a project-root sandbox.
//
// Takes sandbox (safedisk.Sandbox) which is rooted at the project root in read-write
// mode.
//
// Returns *SandboxGenerationFileStore which commits generations inside the sandbox.
// Returns error when sandbox is nil.
func NewSandboxGenerationFileStore(sandbox safedisk.Sandbox) (*SandboxGenerationFileStore, error) {
	if sandbox == nil {
		return nil, errNoGenerationSandbox
	}
	return &SandboxGenerationFileStore{sandbox: sandbox}, nil
}

// LockCommits waits for the exclusive lock on dist/.piko-generation.lock.
//
// Returns io.Closer which the caller must close to release the lock.
// Returns error when opening or creating the directory or file fails, locking fails
// or the wait is cancelled.
//
// Concurrency: The lock serialises commits across processes until release or process
// exit. Platforms without file locking serialise only commits through the same
// committer.
func (s *SandboxGenerationFileStore) LockCommits(ctx context.Context) (io.Closer, error) {
	if err := s.sandbox.MkdirAll(commitLockDirectory, generator_domain.DirectoryPermission); err != nil {
		return nil, fmt.Errorf("creating the directory of the commit lock: %w", err)
	}
	handle, err := s.sandbox.OpenFile(filepath.Join(commitLockDirectory, commitLockFileName), os.O_RDWR|os.O_CREATE, generator_domain.FilePermission)
	if err != nil {
		return nil, fmt.Errorf("opening the commit lock: %w", err)
	}
	var retry *time.Ticker
	for {
		err := filelock.TryLock(handle.Fd())
		if err == nil {
			if retry != nil {
				retry.Stop()
			}
			return &commitLock{handle: handle}, nil
		}
		if !errors.Is(err, filelock.ErrLocked) {
			return nil, errors.Join(fmt.Errorf("locking the commit lock: %w", err), handle.Close())
		}
		if retry == nil {
			retry = time.NewTicker(commitLockRetryInterval)
		}
		select {
		case <-ctx.Done():
			retry.Stop()
			return nil, errors.Join(fmt.Errorf("waiting for the commit lock: %w", context.Cause(ctx)), handle.Close())
		case <-retry.C:
		}
	}
}

// Close unlocks and closes the generation lock file.
//
// Returns error which joins any unlock and close failures.
//
// Concurrency: Only the lock owner may release the lock, once per commit.
func (l *commitLock) Close() error {
	return errors.Join(filelock.Unlock(l.handle.Fd()), l.handle.Close())
}

// WriteFile writes a new file with the generated file mode and syncs it, creating missing
// parent directories. The mode is set explicitly, so the process umask cannot narrow it.
//
// Takes path (string) which is the slash-separated file path relative to the project
// root. It must not exist.
// Takes data ([]byte) which is the content.
//
// Returns error when ctx is cancelled, the path exists, or the directory, the file or the
// sync fails. A partly written file is removed.
func (s *SandboxGenerationFileStore) WriteFile(ctx context.Context, path string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("writing %s: %w", path, context.Cause(ctx))
	}
	name := filepath.FromSlash(path)
	if err := s.sandbox.MkdirAll(filepath.Dir(name), generator_domain.DirectoryPermission); err != nil {
		return fmt.Errorf("creating the directory of %s: %w", path, err)
	}
	file, err := s.sandbox.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, generator_domain.FilePermission)
	if err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	if err := writeSynced(file, bytes.NewReader(data)); err != nil {
		return errors.Join(fmt.Errorf("writing %s: %w", path, err), s.removeIfPresent(name))
	}
	return nil
}

// KeepCopy preserves a file at a new path using a hard link when possible and a copy
// otherwise.
//
// Takes from (string) which is the file to keep.
// Takes to (string) which is the new path. It must not exist.
//
// Returns error when the new path exists or neither a link nor a copy can be made.
func (s *SandboxGenerationFileStore) KeepCopy(from, to string) error {
	fromName, toName := filepath.FromSlash(from), filepath.FromSlash(to)
	linkErr := s.sandbox.Link(fromName, toName)
	if linkErr == nil {
		return nil
	}
	if errors.Is(linkErr, fs.ErrExist) {
		return fmt.Errorf("keeping %s at %s: %w", from, to, linkErr)
	}
	source, err := s.sandbox.Open(fromName)
	if err != nil {
		return fmt.Errorf("opening %s to keep a copy: %w", from, err)
	}
	defer func() { _ = source.Close() }()
	copied, err := s.sandbox.OpenFile(toName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, generator_domain.FilePermission)
	if err != nil {
		return fmt.Errorf("creating the copy %s: %w", to, err)
	}
	if err := writeSynced(copied, source); err != nil {
		return errors.Join(fmt.Errorf("copying %s to %s: %w", from, to, err), s.removeIfPresent(toName))
	}
	return nil
}

// Rename moves a file over another, replacing it atomically.
//
// Takes from (string) which is the file to move.
// Takes to (string) which is its new path.
//
// Returns error when the rename fails.
func (s *SandboxGenerationFileStore) Rename(from, to string) error {
	return s.sandbox.Rename(filepath.FromSlash(from), filepath.FromSlash(to))
}

// SyncDirectory syncs a directory so the renames into it survive a crash. It does nothing
// on a platform that cannot sync a directory.
//
// Takes path (string) which is the directory to sync.
//
// Returns error when opening, syncing or closing the directory fails.
func (s *SandboxGenerationFileStore) SyncDirectory(path string) error {
	if !directorySyncSupported {
		return nil
	}
	directory, err := s.sandbox.Open(filepath.FromSlash(path))
	if err != nil {
		return fmt.Errorf("opening directory %s: %w", path, err)
	}
	syncErr := directory.Sync()
	closeErr := directory.Close()
	if err := errors.Join(syncErr, closeErr); err != nil {
		return fmt.Errorf("syncing directory %s: %w", path, err)
	}
	return nil
}

// Remove removes a file or an empty directory.
//
// Takes path (string) which is the entry to remove.
//
// Returns error when the entry cannot be removed.
func (s *SandboxGenerationFileStore) Remove(path string) error {
	return s.sandbox.Remove(filepath.FromSlash(path))
}

// RemoveAll removes a directory tree without following symbolic links.
//
// A link in the supplied path prevents removal. Links inside the target directory are
// removed along with its other entries.
//
// Takes path (string) which is the directory to remove.
//
// Returns error when the removal fails or wraps errSymlinkedGenerationPath when the path
// passes through a symbolic link.
func (s *SandboxGenerationFileStore) RemoveAll(path string) error {
	if err := s.refuseSymlinkedPath(path); err != nil {
		return err
	}
	return s.sandbox.RemoveAll(filepath.FromSlash(path))
}

// ListFiles lists the regular files under a directory without following symbolic links.
//
// Takes path (string) which is the directory to list. A missing directory lists nothing.
//
// Returns []string which holds the slash-separated file paths relative to the project
// root.
// Returns error when the directory cannot be walked.
func (s *SandboxGenerationFileStore) ListFiles(path string) ([]string, error) {
	var files []string
	err := s.sandbox.WalkDir(filepath.FromSlash(path), func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if entry.Type().IsRegular() {
			files = append(files, filepath.ToSlash(name))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("listing %s: %w", path, err)
	}
	return files, nil
}

// Exists reports whether an entry exists.
//
// Takes path (string) which is the entry to check.
//
// Returns bool which is true when the entry exists.
// Returns error when the entry cannot be checked for a reason other than its absence.
func (s *SandboxGenerationFileStore) Exists(path string) (bool, error) {
	_, err := s.sandbox.Stat(filepath.FromSlash(path))
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// ReadFile reads a small file, refusing one larger than limit before reading it.
//
// Takes path (string) which is the file to read.
// Takes limit (int64) which bounds the bytes read.
//
// Returns []byte which is the file's content.
// Returns error when the file is missing (wrapping fs.ErrNotExist), is larger than limit
// or cannot be read.
func (s *SandboxGenerationFileStore) ReadFile(path string, limit int64) ([]byte, error) {
	data, _, err := s.sandbox.ReadFileLimit(filepath.FromSlash(path), limit)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	return data, nil
}

// HoldsContent reports whether a file already holds exactly the given bytes with the
// generated file mode, where the platform reports permission bits. The size is compared
// before anything is read, and the read is bounded by the expected size.
//
// Takes path (string) which is the slash-separated file path relative to the project
// root.
// Takes data ([]byte) which is the content it must hold.
//
// Returns bool which is true when the file is a regular file with the generated mode
// holding exactly data.
// Returns error when the file exists but cannot be checked or read.
func (s *SandboxGenerationFileStore) HoldsContent(path string, data []byte) (bool, error) {
	name := filepath.FromSlash(path)
	info, err := s.sandbox.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking %s: %w", path, err)
	}
	if !holdsGeneratedMode(info.Mode(), filePermissionsReported) || info.Size() != int64(len(data)) {
		return false, nil
	}
	if len(data) == 0 {
		return true, nil
	}
	current, _, err := s.sandbox.ReadFileLimit(name, int64(len(data)))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, safedisk.ErrFileExceedsLimit) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", path, err)
	}
	return bytes.Equal(current, data), nil
}

// refuseSymlinkedPath checks that no existing component of a path is a symbolic link.
//
// Takes path (string) which is the slash-separated path relative to the project root.
//
// Returns error which wraps errSymlinkedGenerationPath naming the first linked component,
// or the failure to check one.
func (s *SandboxGenerationFileStore) refuseSymlinkedPath(path string) error {
	components := strings.Split(path, "/")
	for i := range components {
		prefix := strings.Join(components[:i+1], "/")
		info, err := s.sandbox.Lstat(filepath.FromSlash(prefix))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("checking %s: %w", prefix, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: %w", prefix, errSymlinkedGenerationPath)
		}
	}
	return nil
}

// removeIfPresent removes a partly written file.
//
// Takes name (string) which is the sandbox-relative file name.
//
// Returns error when the file exists but cannot be removed.
func (s *SandboxGenerationFileStore) removeIfPresent(name string) error {
	if err := s.sandbox.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing the partly written %s: %w", name, err)
	}
	return nil
}

// writeSynced gives a newly created file the generated file mode, fills it from content,
// syncs and closes it.
//
// Takes file (safedisk.FileHandle) which is the new file. It is always closed.
// Takes content (io.Reader) which supplies the bytes.
//
// Returns error joining the failed mode change, write, sync and close.
func writeSynced(file safedisk.FileHandle, content io.Reader) error {
	err := file.Chmod(generator_domain.FilePermission)
	if err == nil {
		_, err = io.Copy(file, content)
	}
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

// holdsGeneratedMode checks for a regular file with the generated permissions on
// platforms that expose them.
//
// Takes mode (fs.FileMode) which is the file's mode.
// Takes permissionsReported (bool) which is true where permission bits are meaningful.
//
// Returns bool which is true when the file needs no rewrite for its mode.
func holdsGeneratedMode(mode fs.FileMode, permissionsReported bool) bool {
	if !mode.IsRegular() {
		return false
	}
	return !permissionsReported || mode.Perm() == generator_domain.FilePermission
}
