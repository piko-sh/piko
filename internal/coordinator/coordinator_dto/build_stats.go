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

// BuildStats counts the work one build did, for tests and measurements. It is reported
// per build and never kept globally.
type BuildStats struct {
	// FilesWalked counts project walks the build made itself. A maintained source index
	// answers without one.
	FilesWalked int

	// FilesRead counts source files read from the reader.
	FilesRead int

	// FilesHashed counts source files whose content was hashed.
	FilesHashed int

	// FilesCompared counts cached component files compared with the build's sources to find
	// which changed since the cached introspection was taken.
	FilesCompared int

	// UniverseFingerprintCalls counts type universe fingerprints computed.
	UniverseFingerprintCalls int

	// Tier1Hit counts introspection cache hits.
	Tier1Hit int

	// Tier1Miss counts introspection cache misses, including stale entries.
	Tier1Miss int

	// Tier2Hit counts annotation cache hits.
	Tier2Hit int

	// Tier2Miss counts annotation cache misses.
	Tier2Miss int
}

// BuildStatsSink receives a build's stats when it finishes.
type BuildStatsSink func(stats BuildStats)
