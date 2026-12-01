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

package coordinator_dto

import (
	"piko.sh/piko/internal/annotator/annotator_dto"
)

// BuildGeneration identifies a build by request kind and start order.
type BuildGeneration struct {
	// Seq orders builds by start time, with zero reserved for an unnumbered build.
	Seq uint64

	// Kind is the request kind that produced the result.
	Kind RequestKind
}

// IsZero reports whether the generation is unset.
//
// Returns bool which is true when Seq is zero.
func (g BuildGeneration) IsZero() bool {
	return g.Seq == 0
}

// NewerThan reports whether this generation started after another.
//
// Takes other (BuildGeneration) which is the generation to compare with.
//
// Returns bool which is true when this generation's Seq is higher.
func (g BuildGeneration) NewerThan(other BuildGeneration) bool {
	return g.Seq > other.Seq
}

// BuildOutcome pairs a result with the generation assigned to the request.
//
// Cache hits can share the same result object across generations.
type BuildOutcome struct {
	// Result holds the annotation output, or is nil when there was nothing to build.
	Result *annotator_dto.ProjectAnnotationResult

	// Generation is the build's place in start order.
	Generation BuildGeneration
}
