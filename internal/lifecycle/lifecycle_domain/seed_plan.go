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

// SeedPlan selects the artefacts to seed and the project files to include.
type SeedPlan struct {
	// SourceFilter selects slash-separated project-relative paths. A nil filter includes all
	// eligible source files.
	SourceFilter func(relPath string) bool

	// BaseDir anchors module-relative source artefact IDs at the project root.
	BaseDir string

	// SourceRoots lists the absolute directories whose files are seeded as source assets.
	SourceRoots []string

	// Workers limits concurrent file seeding to at least one worker.
	Workers int

	// Theme seeds theme.css from the website configuration.
	Theme bool

	// Captcha seeds the init script of every enabled client-side captcha provider.
	Captcha bool

	// ExternalSources seeds the .pkc files of external component modules and the files of
	// their declared asset directories.
	ExternalSources bool
}

// workerCount returns the plan's concurrency bound, never below one.
//
// Returns int which is the number of files seeded at once.
func (p SeedPlan) workerCount() int {
	return max(p.Workers, 1)
}
