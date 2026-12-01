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
	"sync"
)

const (
	// stampedHashesLimit bounds the number of cached stamped hashes before the cache clears.
	stampedHashesLimit = 200_000
)

// stampedHash is a content hash recorded at a source index stamp.
type stampedHash struct {
	// hash is the content hash.
	hash string

	// stamp is the index stamp the hash was computed at.
	stamp uint64
}

// stampedHashes memoises content hashes by source index stamp, so an unchanged file is
// neither stated nor read.
type stampedHashes struct {
	// entries maps a path to its last hash.
	entries map[string]stampedHash

	// mu guards entries.
	mu sync.Mutex
}

// get returns the hash recorded for path at stamp.
//
// Takes path (string) which is the file.
// Takes stamp (uint64) which is the file's current stamp.
//
// Returns string which is the hash.
// Returns bool which is false when no hash is recorded at that stamp.
//
// Concurrency: The cache lock protects stamped hashes.
func (m *stampedHashes) get(path string, stamp uint64) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.entries[path]
	if !ok || entry.stamp != stamp {
		return "", false
	}
	return entry.hash, true
}

// set records the hash for path at stamp.
//
// Takes path (string) which is the file.
// Takes stamp (uint64) which is the stamp the content was read at.
// Takes hash (string) which is the content hash.
//
// Concurrency: The cache lock protects stamped hashes.
func (m *stampedHashes) set(path string, stamp uint64, hash string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil || len(m.entries) >= stampedHashesLimit {
		m.entries = make(map[string]stampedHash)
	}
	m.entries[path] = stampedHash{hash: hash, stamp: stamp}
}

// hashIndexedPath returns a file's content hash through the source index, reading the
// file only when its stamp changed since the last read.
//
// The stamp is taken before the read, so a change reported during the read gives a new
// stamp and the next build reads again.
//
// Takes snapshot (*sourceSnapshot) which reads the file when needed.
// Takes path (string) which is the file to hash.
// Takes stamp (uint64) which is the file's current index stamp.
//
// Returns string which holds the hex-encoded content hash.
// Returns error when the file cannot be read.
func (s *coordinatorService) hashIndexedPath(ctx context.Context, snapshot *sourceSnapshot, path string, stamp uint64) (string, error) {
	if hash, ok := s.indexedHashes.get(path, stamp); ok {
		snapshot.recordStampedHit(path)
		return hash, nil
	}
	content, err := snapshot.ReadFile(ctx, path)
	if err != nil {
		return "", err
	}
	snapshot.stats.hashed.Add(1)
	hash := hashBytes(content)
	s.indexedHashes.set(path, stamp, hash)
	return hash, nil
}
