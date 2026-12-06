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

package driver_markdown

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/cespare/xxhash/v2"

	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/wdk/contextaware"
	"piko.sh/safedisk"
)

const (
	// racyModificationWindow sets how long to hash file contents as well as metadata.
	racyModificationWindow = 2 * time.Second
)

var (
	_ collection_domain.ContentVersionedProvider = (*MarkdownProvider)(nil)

	// errCollectionDirectoryMissing identifies a missing collection root during a walk.
	errCollectionDirectoryMissing = errors.New("collection directory does not exist")
)

// ContentVersion hashes paths, file sizes, modes and modification times throughout the
// collection, including sibling assets.
//
// The digest also includes the contents of files newer than the two-second cutoff to
// distinguish edits with identical metadata. The digest can change as a file ages out of
// that window without another edit.
//
// Takes collectionName (string) which names the collection.
// Takes source (collection_dto.ContentSource) which locates the content.
//
// Returns string which is the digest, or the empty-stream digest if the root is missing.
// Returns error when the walk is cancelled or an entry cannot be inspected or read.
func (m *MarkdownProvider) ContentVersion(ctx context.Context, collectionName string, source collection_dto.ContentSource) (string, error) {
	sandbox := source.Sandbox
	if sandbox == nil {
		sandbox = m.sandbox
	}
	collectionPath := "."
	if !source.IsExternal {
		collectionPath = filepath.Join(keyContent, collectionName)
	}
	racyCutoff := m.clock.Now().Add(-racyModificationWindow)
	hasher := xxhash.New()
	err := sandbox.WalkDir(collectionPath, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == collectionPath && errors.Is(walkErr, fs.ErrNotExist) {
				return errCollectionDirectoryMissing
			}
			return walkErr
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		_, _ = hasher.WriteString(path)
		_, _ = hasher.WriteString("\x00")
		if entry.IsDir() {
			return nil
		}
		return hashFileVersion(ctx, sandbox, path, racyCutoff, hasher)
	})
	if errors.Is(err, errCollectionDirectoryMissing) {
		return hex.EncodeToString(xxhash.New().Sum(nil)), nil
	}
	if err != nil {
		return "", fmt.Errorf("versioning collection %q: %w", collectionName, err)
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// hashFileVersion hashes a file's size, modification time and mode.
//
// For a symbolic link, the metadata and any content come from its target.
//
// Takes sandbox (safedisk.Sandbox) which holds the file.
// Takes path (string) which is the file's path within the sandbox.
// Takes racyCutoff (time.Time) which selects files modified after it for content hashing.
// Takes hasher (*xxhash.Digest) which accumulates the digest.
//
// Returns error when the file cannot be inspected or its contents cannot be hashed.
func hashFileVersion(ctx context.Context, sandbox safedisk.Sandbox, path string, racyCutoff time.Time, hasher *xxhash.Digest) error {
	info, err := sandbox.Stat(path)
	if err != nil {
		return fmt.Errorf("inspecting %s: %w", path, err)
	}
	modified := info.ModTime()
	var metadata [3 * binary.MaxVarintLen64]byte
	encoded := binary.AppendVarint(metadata[:0], info.Size())
	encoded = binary.AppendVarint(encoded, modified.UnixNano())
	encoded = binary.AppendUvarint(encoded, uint64(info.Mode()))
	_, _ = hasher.Write(encoded)
	if modified.After(racyCutoff) {
		return hashFileContent(ctx, sandbox, path, hasher)
	}
	return nil
}

// hashFileContent hashes the file's bytes followed by their length to delimit the entry.
//
// Takes sandbox (safedisk.Sandbox) which holds the file.
// Takes path (string) which is the file's path within the sandbox.
// Takes hasher (*xxhash.Digest) which accumulates the digest.
//
// Returns error when opening, reading or closing the file fails. A read failure takes
// precedence over a close failure and reports the cancellation cause if available.
func hashFileContent(ctx context.Context, sandbox safedisk.Sandbox, path string, hasher *xxhash.Digest) error {
	file, err := sandbox.Open(path)
	if err != nil {
		return fmt.Errorf("opening %s: %w", path, err)
	}
	written, copyErr := io.Copy(hasher, contextaware.NewReader(ctx, file))
	closeErr := file.Close()
	if copyErr != nil {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		return fmt.Errorf("reading %s: %w", path, copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("closing %s: %w", path, closeErr)
	}
	var length [binary.MaxVarintLen64]byte
	_, _ = hasher.Write(binary.AppendVarint(length[:0], written))
	return nil
}
