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
	"encoding/binary"
	"encoding/hex"

	"github.com/cespare/xxhash/v2"
)

const (
	// durableKeySecondSeed seeds the second half of a durable key, so its two halves are
	// independent hashes of the same fields.
	durableKeySecondSeed uint64 = 0x9e3779b97f4a7c15

	// durableKeyHalfBytes is the byte length of each 64-bit half of a 128-bit digest.
	durableKeyHalfBytes = 8
)

// durableKeyHasher hashes the fields of a key that identifies a result across processes
// into 128 bits, two independently seeded xxhash digests, so a key kept on disk for many
// builds stays clear of accidental collisions.
type durableKeyHasher struct {
	// first is the unseeded digest.
	first *xxhash.Digest

	// second is the digest seeded with durableKeySecondSeed.
	second *xxhash.Digest
}

// newDurableKeyHasher creates an empty hasher.
//
// Returns *durableKeyHasher which is ready for writes.
func newDurableKeyHasher() *durableKeyHasher {
	return &durableKeyHasher{first: xxhash.New(), second: xxhash.NewWithSeed(durableKeySecondSeed)}
}

// WriteString adds a string to both digests.
//
// Takes field (string) which is written.
//
// Returns int which is the length of field.
// Returns error which is always nil.
func (h *durableKeyHasher) WriteString(field string) (int, error) {
	_, _ = h.first.WriteString(field)
	return h.second.WriteString(field)
}

// hexSum returns the 128-bit key in hex.
//
// Returns string which is the 32-character digest.
func (h *durableKeyHasher) hexSum() string {
	var digest [2 * durableKeyHalfBytes]byte
	binary.BigEndian.PutUint64(digest[:durableKeyHalfBytes], h.first.Sum64())
	binary.BigEndian.PutUint64(digest[durableKeyHalfBytes:], h.second.Sum64())
	return hex.EncodeToString(digest[:])
}
