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

// ResultLifetime says how long the coordinator keeps a build's result once the build has
// handed it to its callers.
type ResultLifetime uint8

const (
	// ResultKept retains the build result as the latest result, in the result cache and as
	// per-entry results.
	ResultKept ResultLifetime = iota

	// ResultUsedOnce gives one caller a build whose result the coordinator neither shares
	// nor caches.
	//
	// The sink must consume freshly annotated trees as events arrive because they are
	// released after delivery. Per-entry persistence still applies.
	ResultUsedOnce
)

// UsedOnce reports whether the result is used once and then dropped.
//
// Returns bool which is true for ResultUsedOnce.
func (l ResultLifetime) UsedOnce() bool {
	return l == ResultUsedOnce
}
