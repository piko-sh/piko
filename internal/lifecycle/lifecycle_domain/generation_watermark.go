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

package lifecycle_domain

import (
	"sync/atomic"

	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

// generationWatermark remembers the newest generation seen, for side effects that only
// the newest build should cause.
type generationWatermark struct {
	// seq is the highest generation number seen.
	seq atomic.Uint64
}

// observe records a generation and reports whether it is the newest seen.
//
// Takes generation (coordinator_dto.BuildGeneration) which was just delivered.
//
// Returns bool which is true for the newest generation so far, and for a result that
// carries no generation.
func (w *generationWatermark) observe(generation coordinator_dto.BuildGeneration) bool {
	if generation.IsZero() {
		return true
	}
	for {
		current := w.seq.Load()
		if generation.Seq <= current {
			return false
		}
		if w.seq.CompareAndSwap(current, generation.Seq) {
			return true
		}
	}
}
