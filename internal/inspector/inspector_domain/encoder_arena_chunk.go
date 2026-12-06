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

package inspector_domain

import (
	"reflect"
)

const (
	// maxArenaChunkBytes limits the backing storage retained by a single surviving arena
	// value.
	maxArenaChunkBytes = 64 << 10
)

// arenaSlab allocates values in fixed chunks so existing pointers remain valid as the
// slab grows.
//
// New chunks double in size up to maxChunkLength.
type arenaSlab[T any] struct {
	// chunk is the chunk being filled.
	chunk []T

	// used indexes the first free slot in the current chunk.
	used int

	// maxChunkLength is the most values one chunk holds, so a chunk stays within
	// maxArenaChunkBytes.
	maxChunkLength int
}

// newArenaSlab creates a slab whose first chunk holds initialLength values, or fewer when
// that many would exceed maxArenaChunkBytes.
//
// Takes initialLength (int) which sizes the first chunk.
//
// Returns arenaSlab[T] which is ready for use.
func newArenaSlab[T any](initialLength int) arenaSlab[T] {
	maxChunkLength := arenaChunkLengthLimit(reflect.TypeFor[T]().Size())
	return arenaSlab[T]{
		chunk:          make([]T, min(max(initialLength, 1), maxChunkLength)),
		used:           0,
		maxChunkLength: maxChunkLength,
	}
}

// arenaChunkLengthLimit returns how many values of a size fit in maxArenaChunkBytes.
//
// Takes elementSize (uintptr) which is the size of one value in bytes.
//
// Returns int which is the limit, at least one.
func arenaChunkLengthLimit(elementSize uintptr) int {
	if elementSize == 0 {
		return maxArenaChunkBytes
	}
	return max(int(maxArenaChunkBytes/elementSize), 1)
}

// next returns a pointer to a zeroed value, starting a new chunk when the current one is
// full.
//
// Returns *T which stays valid for the life of the slab's chunks.
func (s *arenaSlab[T]) next() *T {
	if s.used >= len(s.chunk) {
		s.chunk = make([]T, min(len(s.chunk)*2, s.maxChunkLength))
		s.used = 0
	}
	p := &s.chunk[s.used]
	s.used++
	return p
}
