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
	"piko.sh/piko/internal/annotator/annotator_dto"
)

// lastResults tracks the latest full-build result and the latest successful full-build
// result.
//
// A failed full build can replace the current result. A targeted build replaces neither
// result.
type lastResults struct {
	// current holds the latest full-build result, including a partial result on failure.
	// Invalidation clears it.
	current *annotator_dto.ProjectAnnotationResult

	// successful holds the latest successful full-build result until invalidation.
	successful *annotator_dto.ProjectAnnotationResult
}

// record stores a full build's result under its final state.
//
// Takes st (state) which is the state the build reached.
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the build's result, nil
// when it produced none.
func (r *lastResults) record(st state, result *annotator_dto.ProjectAnnotationResult) {
	r.current = result
	if st == stateReady && result != nil {
		r.successful = result
	}
}

// forget drops both results, as Invalidate requires.
func (r *lastResults) forget() {
	r.current = nil
	r.successful = nil
}
