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
	"piko.sh/piko/internal/inspector/inspector_dto"
)

const (
	// initialCompositePartSlab is the initial capacity of the CompositePart slab.
	initialCompositePartSlab = 2048

	// initialFieldSlab is the initial capacity of the Field slab.
	initialFieldSlab = 1024

	// initialMethodSlab is the initial capacity of the Method slab.
	initialMethodSlab = 512

	// initialFunctionSlab is the initial capacity of the Function slab.
	initialFunctionSlab = 256

	// initialVariableSlab is the initial capacity of the Variable slab.
	initialVariableSlab = 256

	// initialTypeSlab is the initial capacity of the Type slab.
	initialTypeSlab = 256

	// minArenaInitialLength is the smallest first chunk a slab starts with.
	minArenaInitialLength = 16
)

// encoderArena provides slab-allocated DTO structs for the encoding pipeline. Each call
// to a getter method returns a pointer into a chunk, avoiding individual heap
// allocations.
type encoderArena struct {
	// compositeParts is the slab for CompositePart structs.
	compositeParts arenaSlab[inspector_dto.CompositePart]

	// fields is the slab for Field structs.
	fields arenaSlab[inspector_dto.Field]

	// methods is the slab for Method structs.
	methods arenaSlab[inspector_dto.Method]

	// functions is the slab for Function structs.
	functions arenaSlab[inspector_dto.Function]

	// variables is the slab for Variable structs.
	variables arenaSlab[inspector_dto.Variable]

	// types is the slab for Type structs.
	types arenaSlab[inspector_dto.Type]
}

// newEncoderArena sizes the arena's first chunks for the batch. Smaller batches retain
// smaller chunks through their encoded values.
//
// Takes batchPackages (int) which is the number of packages the arena encodes.
//
// Returns *encoderArena which owns the initial chunks.
func newEncoderArena(batchPackages int) *encoderArena {
	return &encoderArena{
		compositeParts: newArenaSlab[inspector_dto.CompositePart](arenaInitialLength(initialCompositePartSlab, batchPackages)),
		fields:         newArenaSlab[inspector_dto.Field](arenaInitialLength(initialFieldSlab, batchPackages)),
		methods:        newArenaSlab[inspector_dto.Method](arenaInitialLength(initialMethodSlab, batchPackages)),
		functions:      newArenaSlab[inspector_dto.Function](arenaInitialLength(initialFunctionSlab, batchPackages)),
		variables:      newArenaSlab[inspector_dto.Variable](arenaInitialLength(initialVariableSlab, batchPackages)),
		types:          newArenaSlab[inspector_dto.Type](arenaInitialLength(initialTypeSlab, batchPackages)),
	}
}

// arenaInitialLength scales a full batch's initial slab length to a batch's package
// count.
//
// Takes fullBatchLength (int) which is the length for maxEncodeBatchSize packages.
// Takes batchPackages (int) which is the batch's package count.
//
// Returns int which is the scaled length, at least minArenaInitialLength.
func arenaInitialLength(fullBatchLength, batchPackages int) int {
	scaled := fullBatchLength * min(max(batchPackages, 1), maxEncodeBatchSize) / maxEncodeBatchSize
	return max(scaled, minArenaInitialLength)
}

// CompositePart returns a zeroed CompositePart from the arena.
//
// Returns *inspector_dto.CompositePart bump-allocated from a chunk.
func (a *encoderArena) CompositePart() *inspector_dto.CompositePart {
	return a.compositeParts.next()
}

// Field returns a zeroed Field from the arena.
//
// Returns *inspector_dto.Field bump-allocated from a chunk.
func (a *encoderArena) Field() *inspector_dto.Field {
	return a.fields.next()
}

// Method returns a zeroed Method from the arena.
//
// Returns *inspector_dto.Method bump-allocated from a chunk.
func (a *encoderArena) Method() *inspector_dto.Method {
	return a.methods.next()
}

// Function returns a zeroed Function from the arena.
//
// Returns *inspector_dto.Function bump-allocated from a chunk.
func (a *encoderArena) Function() *inspector_dto.Function {
	return a.functions.next()
}

// Variable returns a zeroed Variable from the arena.
//
// Returns *inspector_dto.Variable bump-allocated from a chunk.
func (a *encoderArena) Variable() *inspector_dto.Variable {
	return a.variables.next()
}

// Type returns a zeroed Type from the arena.
//
// Returns *inspector_dto.Type bump-allocated from a chunk.
func (a *encoderArena) Type() *inspector_dto.Type {
	return a.types.next()
}
