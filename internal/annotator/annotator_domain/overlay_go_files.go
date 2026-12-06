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

package annotator_domain

import (
	"encoding/hex"
	"maps"
	"slices"

	"github.com/cespare/xxhash/v2"
)

// DirtyFilesReader is a reader that knows which files it serves from memory with content
// that differs from disk, such as an editor's unsaved buffers.
type DirtyFilesReader interface {
	// DirtyFiles returns the files whose content as read differs from disk.
	//
	// Returns map[string]struct{} which holds the paths, or nil when none differ.
	// Returns bool which is false when the reader cannot tell, so every file must be treated
	// as possibly different.
	DirtyFiles() (map[string]struct{}, bool)
}

// goFilesForOverlay keeps Go files that differ from disk, or all files when the reader
// cannot compare them.
//
// Takes reader (FSReaderPort) which read the files.
// Takes originalGoFiles (map[string][]byte) which holds every user Go file.
//
// Returns map[string][]byte which holds the files the overlay carries.
func goFilesForOverlay(reader FSReaderPort, originalGoFiles map[string][]byte) map[string][]byte {
	dirtyReader, ok := reader.(DirtyFilesReader)
	if !ok {
		return originalGoFiles
	}
	dirty, known := dirtyReader.DirtyFiles()
	if !known {
		return originalGoFiles
	}
	kept := make(map[string][]byte, len(dirty))
	for path, content := range originalGoFiles {
		if _, isDirty := dirty[path]; isDirty {
			kept[path] = content
		}
	}
	return kept
}

// goSourceHashes hashes every user Go file, so the type builder can tell whether it read
// the same content from disk.
//
// Takes files (map[string][]byte) which holds the files.
//
// Returns map[string]uint64 which maps each path to the xxhash of its content.
func goSourceHashes(files map[string][]byte) map[string]uint64 {
	hashes := make(map[string]uint64, len(files))
	for path, content := range files {
		hashes[path] = xxhash.Sum64(content)
	}
	return hashes
}

// goSourceDigest digests every user Go file by path and content, in path order.
//
// Takes files (map[string][]byte) which holds the files.
//
// Returns string which is the digest.
func goSourceDigest(files map[string][]byte) string {
	hasher := xxhash.New()
	for _, path := range slices.Sorted(maps.Keys(files)) {
		_, _ = hasher.WriteString(path)
		_, _ = hasher.WriteString("\x00")
		_, _ = hasher.Write(files[path])
		_, _ = hasher.WriteString("\x00")
	}
	return hex.EncodeToString(hasher.Sum(nil))
}
