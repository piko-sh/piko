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

package coordinator_domain

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"

	"github.com/cespare/xxhash/v2"
	"golang.org/x/sync/errgroup"
)

// hashSnapshotPaths hashes every path into the snapshot, in parallel.
//
// Takes snapshot (*sourceSnapshot) which records the hashes and any content read.
// Takes paths ([]string) which lists the files to hash.
//
// Returns error when file metadata or contents cannot be read.
func (s *coordinatorService) hashSnapshotPaths(ctx context.Context, snapshot *sourceSnapshot, paths []string) error {
	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(hashingFileReadWorkers)
	for _, path := range paths {
		if _, done := snapshot.hashOf(path); done {
			continue
		}
		g.Go(func() error {
			hash, err := s.hashSnapshotPath(gCtx, snapshot, path)
			if err != nil {
				return fmt.Errorf("processing file for hash %s: %w", path, err)
			}
			snapshot.recordHash(path, hash)
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return fmt.Errorf("computing file hashes: %w", err)
	}
	return nil
}

// hashSnapshotPath looks up or computes a source file's content hash.
//
// With a source index the file's stamp decides whether it is read. Otherwise a cached
// hash requires matching size and modification time older than the snapshot's racy
// window. Recent timestamps bypass the cache for both reads and writes. Verification mode
// also bypasses cached hashes.
//
// Takes snapshot (*sourceSnapshot) which reads the file when needed.
// Takes path (string) which is the file to hash.
//
// Returns string which holds the hex-encoded content hash.
// Returns error when file metadata or contents cannot be read.
func (s *coordinatorService) hashSnapshotPath(ctx context.Context, snapshot *sourceSnapshot, path string) (string, error) {
	if !snapshot.diskKeyedCachesApply(path) {
		return snapshot.hashFresh(ctx, path)
	}
	if s.sourceIndex != nil && !s.verifyFileHashesOnHit {
		if stamp, vouched := s.sourceIndex.Stamp(path); vouched {
			return s.hashIndexedPath(ctx, snapshot, path, stamp)
		}
	}
	info, err := s.statFile(ctx, path)
	if err != nil {
		return "", fmt.Errorf("failed to stat file %s: %w", path, err)
	}

	useStatCache := s.fileHashCache != nil && !snapshot.isRacy(info.ModTime())
	if useStatCache && !s.verifyFileHashesOnHit {
		if hash, found := s.fileHashCache.Get(ctx, path, info.ModTime(), info.Size()); found {
			return hash, nil
		}
	}

	content, err := snapshot.ReadFile(ctx, path)
	if err != nil {
		return "", err
	}
	snapshot.stats.hashed.Add(1)
	hash := hashBytes(content)
	if useStatCache {
		s.fileHashCache.Set(ctx, path, info.ModTime(), info.Size(), hash)
	}
	return hash, nil
}

// hashFresh reads and hashes a file without any cache keyed on the disk file, for content
// served from an editor buffer.
//
// Takes path (string) which is the file.
//
// Returns string which is the content hash.
// Returns error when the file cannot be read.
func (s *sourceSnapshot) hashFresh(ctx context.Context, path string) (string, error) {
	content, err := s.ReadFile(ctx, path)
	if err != nil {
		return "", err
	}
	s.stats.hashed.Add(1)
	return hashBytes(content), nil
}

// hashBytes returns the hex-encoded xxhash of content.
//
// Takes content ([]byte) which is the data to hash.
//
// Returns string which is the digest.
func hashBytes(content []byte) string {
	return hexDigest(xxhash.Sum64(content))
}

// hexDigest renders an xxhash sum in hex, byte for byte as hex.EncodeToString of the
// hasher's Sum would, without allocating the intermediate slice.
//
// Takes sum (uint64) which is the xxhash sum.
//
// Returns string which is the 16-character hex digest.
func hexDigest(sum uint64) string {
	var digest [8]byte
	binary.BigEndian.PutUint64(digest[:], sum)
	return hex.EncodeToString(digest[:])
}
