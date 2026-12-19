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

package pwkframe

import (
	"sync"

	"piko.sh/periwinkle/wire"
)

const (
	// maxPooledScratchFrameBytes prevents large frames from keeping large buffers pooled.
	maxPooledScratchFrameBytes = 4 << 20
)

var (
	// verifyScratchPool lends each verification its own scratch storage.
	verifyScratchPool = sync.Pool{
		New: func() any {
			return new(wire.VerifyScratch)
		},
	}
)

// OpenWithScratch opens a frame with the root's current verification limits.
//
// Each call resets its own scratch storage when the opener returns. The pool keeps the
// storage only if the frame was at most 4 MiB.
//
// Takes root (*RootDefault) which holds the limits registered for the root.
// Takes data ([]byte) which must stay unchanged while the view is in use.
// Takes open (func([]byte, *wire.VerifyLimits) (View, error)) which verifies the frame
// and must not retain the scratch storage.
//
// Returns View which borrows the verified bytes from data.
// Returns error which passes through any failure from open.
func OpenWithScratch[View any](root *RootDefault, data []byte, open func([]byte, *wire.VerifyLimits) (View, error)) (View, error) {
	scratch, ok := verifyScratchPool.Get().(*wire.VerifyScratch)
	if !ok {
		scratch = new(wire.VerifyScratch)
	}
	limits := root.Current()
	limits.Scratch = scratch
	view, err := open(data, &limits)
	scratch.Reset()
	if len(data) <= maxPooledScratchFrameBytes {
		verifyScratchPool.Put(scratch)
	}
	return view, err
}
