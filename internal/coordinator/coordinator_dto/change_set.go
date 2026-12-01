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

// ChangeSet names the source files that may have changed between two versions of the
// caller's source index, so a build whose cached state reflects the older version need
// compare only those files.
//
// The coordinator trusts it only when the cached state it forks was recorded at Base and
// the build's own sources were read at Head. Otherwise it compares every file.
type ChangeSet struct {
	// Paths lists the absolute paths of every file reported changed after Base, up to and
	// including Head.
	Paths []string

	// Base is the source index version the change set starts from. Zero is never trusted.
	Base uint64

	// Head is the source index version the change set extends to.
	Head uint64
}

// Trusted reports whether the change set can describe a cached state.
//
// Returns bool which is false for a nil change set or one without a base version.
func (c *ChangeSet) Trusted() bool {
	return c != nil && c.Base != 0 && c.Head >= c.Base
}
