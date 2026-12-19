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

package pwkframetest

import (
	"slices"
	"testing"

	"piko.sh/periwinkle/wire"
)

const (
	// bodyFlipCount sets the target number of single-bit changes across a frame's body.
	bodyFlipCount = 32

	// shortPrefixLength is a truncation inside the smallest header.
	shortPrefixLength = 4

	// bitsPerByte is the number of bits that a single-bit change can pick from.
	bitsPerByte = 8
)

// AddFuzzSeeds adds each frame and its damaged copies to a fuzz seed corpus.
//
// Takes f (*testing.F) which receives the seeds.
// Takes frames (...[]byte) which are valid frames from real encoders.
func AddFuzzSeeds(f *testing.F, frames ...[]byte) {
	f.Helper()
	for _, frame := range frames {
		for _, seed := range FuzzSeeds(frame) {
			f.Add(seed)
		}
	}
}

// FuzzSeeds builds a corpus of intact, truncated and single-bit variants of a frame.
//
// Takes frame ([]byte) which supplies the original bytes.
//
// Returns [][]byte which starts with an intact copy. Each seed owns its bytes.
func FuzzSeeds(frame []byte) [][]byte {
	seeds := [][]byte{slices.Clone(frame)}
	lengths := []int{0, 1, shortPrefixLength, wire.ShortHeaderSize - 1, wire.ShortHeaderSize, wire.HeaderSize - 1, wire.HeaderSize, len(frame) / 2, len(frame) - 1}
	slices.Sort(lengths)
	for _, length := range slices.Compact(lengths) {
		if length >= 0 && length < len(frame) {
			seeds = append(seeds, slices.Clone(frame[:length]))
		}
	}
	for position := range min(len(frame), wire.HeaderSize) {
		seeds = append(seeds, flipBit(frame, position, position%bitsPerByte))
	}
	if body := len(frame) - wire.HeaderSize; body > 0 {
		step := max(body/bodyFlipCount, 1)
		for position := wire.HeaderSize; position < len(frame); position += step {
			seeds = append(seeds, flipBit(frame, position, position%bitsPerByte))
		}
	}
	return seeds
}

// flipBit returns a copy of a frame with one bit inverted.
//
// Takes frame ([]byte) which is the frame to copy.
// Takes position (int) which is the byte to change.
// Takes bit (int) which is the bit to invert, from 0 to 7.
//
// Returns []byte which is the changed copy.
func flipBit(frame []byte, position, bit int) []byte {
	flipped := slices.Clone(frame)
	flipped[position] ^= 1 << bit
	return flipped
}
