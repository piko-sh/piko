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

package render_domain

const (
	// fnvOffset64 is the FNV-1a 64-bit offset basis.
	fnvOffset64 = 14695981039346656037

	// fnvPrime64 is the FNV-1a 64-bit prime.
	fnvPrime64 = 1099511628211
)

// fnvHasher computes a 64-bit FNV-1a hash inline. It gives the same sums as
// hash/fnv.New64a without an interface call per write or a pooled hasher, and it stays on
// the stack.
type fnvHasher struct {
	// sum is the running hash.
	sum uint64
}

// Write folds bytes into the hash.
//
// Takes data ([]byte) which is the input to hash.
//
// Returns int which is len(data).
// Returns error which is always nil.
func (h *fnvHasher) Write(data []byte) (int, error) {
	sum := h.sum
	for _, character := range data {
		sum ^= uint64(character)
		sum *= fnvPrime64
	}
	h.sum = sum
	return len(data), nil
}

// Sum64 returns the hash of everything written so far.
//
// Returns uint64 which is the FNV-1a sum.
func (h *fnvHasher) Sum64() uint64 {
	return h.sum
}

// newFNVHasher returns a fresh stack-friendly FNV-1a 64-bit hasher; nothing is pooled.
//
// Returns *fnvHasher which starts at the FNV-1a offset basis.
func newFNVHasher() *fnvHasher {
	return &fnvHasher{sum: fnvOffset64}
}
