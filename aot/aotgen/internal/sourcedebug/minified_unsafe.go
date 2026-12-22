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

//go:build !safe && !(js && wasm)

package sourcedebug

import (
	"unsafe"
)

const (
	// addressProvenance reports that this build can tell whether written bytes are a
	// slice of the minifier's input.
	addressProvenance = true
)

// inputOffset returns the offset of written within input when written is a slice of
// input's backing array, or noOrigin. It compares addresses only and never reads
// through a derived pointer.
//
// Takes input ([]byte) which is the minifier's input buffer.
// Takes written ([]byte) which is the slice the minifier wrote.
//
// Returns int which is the offset in input, or noOrigin.
func inputOffset(input, written []byte) int {
	if len(input) == 0 || len(written) == 0 {
		return noOrigin
	}
	base := uintptr(unsafe.Pointer(unsafe.SliceData(input)))
	address := uintptr(unsafe.Pointer(unsafe.SliceData(written)))
	if address < base {
		return noOrigin
	}
	offset := address - base
	if offset > uintptr(len(input)) || uintptr(len(written)) > uintptr(len(input))-offset {
		return noOrigin
	}
	return int(offset)
}
