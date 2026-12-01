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

package sourceset_domain

import (
	"cmp"
	"slices"
)

const (
	// changeJournalLimit bounds the journal before it discards its older half.
	changeJournalLimit = 4096
)

// journalledChange is one reported content change.
type journalledChange struct {
	// path is the changed file's absolute path.
	path string

	// version is the index version the change produced.
	version uint64
}

// changeJournal records the files reported changed since its floor, so a consumer that
// knows the index version its state reflects can learn exactly what changed after it.
//
// Anything that may change files without naming each of them, such as an addition, a
// removal, a re-index or a coverage change, raises the floor instead, and versions below
// the floor can no longer be answered.
type changeJournal struct {
	// changes holds the recorded changes in version order.
	changes []journalledChange

	// floor is the oldest version the journal answers from.
	floor uint64
}

// record appends a content change.
//
// Takes path (string) which is the changed file.
// Takes version (uint64) which is the version the change produced.
func (j *changeJournal) record(path string, version uint64) {
	if len(j.changes) >= changeJournalLimit {
		forgotten := len(j.changes) / 2
		j.floor = j.changes[forgotten-1].version
		j.changes = slices.Delete(j.changes, 0, forgotten)
	}
	j.changes = append(j.changes, journalledChange{path: path, version: version})
}

// reset forgets every change and answers only from version onwards.
//
// Takes version (uint64) which is the new floor.
func (j *changeJournal) reset(version uint64) {
	j.changes = j.changes[:0]
	j.floor = version
}

// since returns the files changed after base, each once.
//
// Takes base (uint64) which is the version the caller's state reflects.
// Takes head (uint64) which is the current version.
//
// Returns []string which lists the changed files.
// Returns bool which is false when the journal cannot answer for base.
func (j *changeJournal) since(base, head uint64) ([]string, bool) {
	if base < j.floor || base > head {
		return nil, false
	}
	start, _ := slices.BinarySearchFunc(j.changes, base+1, func(change journalledChange, version uint64) int {
		return cmp.Compare(change.version, version)
	})
	seen := make(map[string]struct{}, len(j.changes)-start)
	paths := make([]string, 0, len(j.changes)-start)
	for _, change := range j.changes[start:] {
		if _, duplicate := seen[change.path]; duplicate {
			continue
		}
		seen[change.path] = struct{}{}
		paths = append(paths, change.path)
	}
	return paths, true
}
