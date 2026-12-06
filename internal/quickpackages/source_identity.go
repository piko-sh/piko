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
	"maps"
	"os"
	"sync"
	"time"

	"github.com/cespare/xxhash/v2"
)

const (
	// racyModificationWindow is how far a file's modification time must precede the stat
	// that recorded it before an unchanged stat proves unchanged content. A write within the
	// file system's timestamp granularity of the stat could otherwise keep the time.
	racyModificationWindow = 2 * time.Second
)

// fileIdentity identifies the exact bytes a file was parsed from, and the stat taken
// before they were read.
type fileIdentity struct {
	// modTime is the modification time the stat reported.
	modTime time.Time

	// size is the size the stat reported.
	size int64

	// hash is the xxhash of the bytes parsed.
	hash uint64

	// trustStat reports whether the file's modification time preceded a successful stat by
	// the required safety window.
	trustStat bool
}

// sameStat reports whether a fresh stat proves the file still holds the identified bytes.
//
// Takes info (os.FileInfo) which is the fresh stat.
//
// Returns bool which is true when the stat is trusted and unchanged.
func (identity fileIdentity) sameStat(info os.FileInfo) bool {
	return identity.trustStat && info.Size() == identity.size && info.ModTime().Equal(identity.modTime)
}

// sourceRecorder records the identity of every source file a load or reload parses, from
// the bytes the parser was handed.
//
// Safe for concurrent use.
type sourceRecorder struct {
	// identities maps file paths to their identities, under mu.
	identities map[string]fileIdentity

	// mu guards identities.
	mu sync.Mutex
}

// newSourceRecorder creates an empty recorder.
//
// Returns *sourceRecorder which records nothing yet.
func newSourceRecorder() *sourceRecorder {
	return &sourceRecorder{identities: make(map[string]fileIdentity), mu: sync.Mutex{}}
}

// record stores a file's identity.
//
// Takes path (string) which is the file path.
// Takes identity (fileIdentity) which identifies its parsed bytes.
//
// Concurrency: Safe for concurrent use.
func (r *sourceRecorder) record(path string, identity fileIdentity) {
	r.mu.Lock()
	r.identities[path] = identity
	r.mu.Unlock()
}

// snapshot returns a copy of the recorded identities.
//
// Returns map[string]fileIdentity which maps file paths to their identities.
//
// Concurrency: Safe for concurrent use.
func (r *sourceRecorder) snapshot() map[string]fileIdentity {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.identities)
}

// sourceHashes reduces identities to the content hashes callers key on.
//
// Takes identities (map[string]fileIdentity) which holds the identities.
//
// Returns map[string]uint64 which maps file paths to the hashes of their parsed bytes.
func sourceHashes(identities map[string]fileIdentity) map[string]uint64 {
	hashes := make(map[string]uint64, len(identities))
	for path, identity := range identities {
		hashes[path] = identity.hash
	}
	return hashes
}

// diskIdentity identifies bytes read from disk with the stat taken before the read.
//
// Takes content ([]byte) which is the content read.
// Takes info (os.FileInfo) which is the stat taken before the read, or nil when it
// failed.
// Takes statTime (time.Time) which is when the stat was taken.
//
// Returns fileIdentity which trusts the stat only when it matches the content's size and
// the modification time precedes the stat by the racy window.
func diskIdentity(content []byte, info os.FileInfo, statTime time.Time) fileIdentity {
	identity := contentIdentity(content)
	if info == nil {
		return identity
	}
	identity.modTime = info.ModTime()
	identity.size = info.Size()
	identity.trustStat = info.Size() == int64(len(content)) && info.ModTime().Before(statTime.Add(-racyModificationWindow))
	return identity
}

// contentIdentity identifies bytes that were not read from a file, such as an overlay
// entry, which no stat can vouch for.
//
// Takes content ([]byte) which is the content.
//
// Returns fileIdentity which carries only the content hash.
func contentIdentity(content []byte) fileIdentity {
	return fileIdentity{modTime: time.Time{}, size: int64(len(content)), hash: xxhash.Sum64(content), trustStat: false}
}
