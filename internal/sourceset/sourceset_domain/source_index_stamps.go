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
	"path/filepath"
)

// stampTable holds files' change stamps indexed by directory, so forgetting every stamp
// beneath a path visits only that subtree.
//
// It is not safe for concurrent use. SourceIndex guards it with its mutex.
type stampTable struct {
	// stamps maps each stamped file to its stamp.
	stamps map[string]uint64

	// filesByDirectory maps a directory to the stamped files directly in it.
	filesByDirectory map[string]map[string]struct{}

	// subdirectories maps a directory to its immediate subdirectories that hold, directly or
	// beneath them, a stamped file.
	subdirectories map[string]map[string]struct{}
}

// newStampTable creates an empty table.
//
// Returns stampTable which holds no stamps.
func newStampTable() stampTable {
	return stampTable{
		stamps:           make(map[string]uint64),
		filesByDirectory: make(map[string]map[string]struct{}),
		subdirectories:   make(map[string]map[string]struct{}),
	}
}

// get returns a file's stamp.
//
// Takes path (string) which is the file's absolute path.
//
// Returns uint64 which is the stamp.
// Returns bool which is false when the file holds none.
func (t *stampTable) get(path string) (uint64, bool) {
	stamp, ok := t.stamps[path]
	return stamp, ok
}

// set gives a file a stamp, indexing it under its directory and the directory under each
// of its ancestors.
//
// Takes path (string) which is the file's absolute path.
// Takes stamp (uint64) which is the stamp.
func (t *stampTable) set(path string, stamp uint64) {
	if _, ok := t.stamps[path]; !ok {
		directory := filepath.Dir(path)
		addToSet(t.filesByDirectory, directory, path)
		t.linkAncestors(directory)
	}
	t.stamps[path] = stamp
}

// forget drops one file's stamp.
//
// Takes path (string) which is the file's absolute path.
//
// Returns bool which is true when the file held a stamp.
func (t *stampTable) forget(path string) bool {
	if _, ok := t.stamps[path]; !ok {
		return false
	}
	delete(t.stamps, path)
	directory := filepath.Dir(path)
	removeFromSet(t.filesByDirectory, directory, path)
	t.unlinkIfEmpty(directory)
	return true
}

// forgetBeneath drops the stamp of path itself and of every file beneath it, visiting
// only the stamped files of that subtree.
//
// Takes path (string) which is a file or directory's absolute path.
//
// Returns uint64 which is the number of stamps dropped.
func (t *stampTable) forgetBeneath(path string) uint64 {
	var dropped uint64
	if t.forget(path) {
		dropped++
	}
	if _, ok := t.filesByDirectory[path]; !ok {
		if _, ok := t.subdirectories[path]; !ok {
			return dropped
		}
	}
	pending := []string{path}
	for len(pending) > 0 {
		directory := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for file := range t.filesByDirectory[directory] {
			delete(t.stamps, file)
			dropped++
		}
		delete(t.filesByDirectory, directory)
		for subdirectory := range t.subdirectories[directory] {
			pending = append(pending, subdirectory)
		}
		delete(t.subdirectories, directory)
	}
	removeFromSet(t.subdirectories, filepath.Dir(path), path)
	t.unlinkIfEmpty(filepath.Dir(path))
	return dropped
}

// clear drops every stamp.
func (t *stampTable) clear() {
	clear(t.stamps)
	clear(t.filesByDirectory)
	clear(t.subdirectories)
}

// len returns the number of stamped files.
//
// Returns int which is the count.
func (t *stampTable) len() int {
	return len(t.stamps)
}

// linkAncestors records a directory under each ancestor, stopping at the first link
// already present.
//
// Takes directory (string) which holds a stamped file.
func (t *stampTable) linkAncestors(directory string) {
	for {
		parent := filepath.Dir(directory)
		if parent == directory {
			return
		}
		if _, linked := t.subdirectories[parent][directory]; linked {
			return
		}
		addToSet(t.subdirectories, parent, directory)
		directory = parent
	}
}

// unlinkIfEmpty removes a directory that holds no stamped file and no linked subdirectory
// from its ancestors, upwards while they empty too.
//
// Takes directory (string) which may have lost its last stamped file.
func (t *stampTable) unlinkIfEmpty(directory string) {
	for {
		if len(t.filesByDirectory[directory]) > 0 || len(t.subdirectories[directory]) > 0 {
			return
		}
		delete(t.filesByDirectory, directory)
		delete(t.subdirectories, directory)
		parent := filepath.Dir(directory)
		if parent == directory {
			return
		}
		if _, linked := t.subdirectories[parent][directory]; !linked {
			return
		}
		removeFromSet(t.subdirectories, parent, directory)
		directory = parent
	}
}

// addToSet adds a member to the set stored under a key, creating the set.
//
// Takes sets (map[string]map[string]struct{}) which holds the sets.
// Takes key (string) which names the set.
// Takes member (string) which is added.
func addToSet(sets map[string]map[string]struct{}, key, member string) {
	set, ok := sets[key]
	if !ok {
		set = make(map[string]struct{})
		sets[key] = set
	}
	set[member] = struct{}{}
}

// removeFromSet removes a member from the set stored under a key, dropping the set when
// it empties.
//
// Takes sets (map[string]map[string]struct{}) which holds the sets.
// Takes key (string) which names the set.
// Takes member (string) which is removed.
func removeFromSet(sets map[string]map[string]struct{}, key, member string) {
	set, ok := sets[key]
	if !ok {
		return
	}
	delete(set, member)
	if len(set) == 0 {
		delete(sets, key)
	}
}
