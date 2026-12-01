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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestArenaSlabNeverMovesHandedOutValues(t *testing.T) {
	t.Parallel()

	slab := newArenaSlab[int](2)
	pointers := make([]*int, 0, 100)
	chunkLengths := make([]int, 0, 6)
	for index := range 100 {
		pointer := slab.next()
		*pointer = index
		pointers = append(pointers, pointer)
		if slab.used == 1 {
			chunkLengths = append(chunkLengths, len(slab.chunk))
		}
	}

	for index, pointer := range pointers {
		require.Equal(t, index, *pointer, "a value handed out earlier keeps its address and content")
	}
	assert.Equal(t, []int{2, 4, 8, 16, 32, 64}, chunkLengths, "chunks double from 2 until 100 values fit")
}

func TestArenaSlabCapsChunkLength(t *testing.T) {
	t.Parallel()

	slab := newArenaSlab[byte](1 << 20)
	chunkStarts := 0
	for range maxArenaChunkBytes + 1 {
		slab.next()
		if slab.used == 1 {
			chunkStarts++
		}
	}

	assert.Len(t, slab.chunk, maxArenaChunkBytes)
	assert.Equal(t, 2, chunkStarts)
}

func TestArenaSlabCapsChunkBytes(t *testing.T) {
	t.Parallel()

	methodSize := int(reflect.TypeFor[inspector_dto.Method]().Size())
	slab := newArenaSlab[inspector_dto.Method](initialMethodSlab)
	largestChunkBytes := 0
	for range 1 << 17 {
		slab.next()
		largestChunkBytes = max(largestChunkBytes, len(slab.chunk)*methodSize)
	}

	assert.LessOrEqual(t, largestChunkBytes, maxArenaChunkBytes, "one chunk never exceeds the byte cap")
	assert.Greater(t, largestChunkBytes, maxArenaChunkBytes-methodSize, "chunks grow to the byte cap")
}

func TestArenaChunkLengthLimit(t *testing.T) {
	t.Parallel()

	assert.Equal(t, maxArenaChunkBytes, arenaChunkLengthLimit(1))
	assert.Equal(t, maxArenaChunkBytes, arenaChunkLengthLimit(0))
	assert.Equal(t, maxArenaChunkBytes/288, arenaChunkLengthLimit(288))
	assert.Equal(t, 1, arenaChunkLengthLimit(maxArenaChunkBytes*2))
}

func TestArenaInitialLengthScalesWithTheBatch(t *testing.T) {
	t.Parallel()

	assert.Equal(t, initialCompositePartSlab, arenaInitialLength(initialCompositePartSlab, maxEncodeBatchSize))
	assert.Equal(t, initialCompositePartSlab, arenaInitialLength(initialCompositePartSlab, maxEncodeBatchSize*2))
	assert.Equal(t, initialCompositePartSlab/8, arenaInitialLength(initialCompositePartSlab, maxEncodeBatchSize/8))
	assert.Equal(t, minArenaInitialLength, arenaInitialLength(initialTypeSlab, 1))
	assert.Equal(t, minArenaInitialLength, arenaInitialLength(initialTypeSlab, 0))
}
