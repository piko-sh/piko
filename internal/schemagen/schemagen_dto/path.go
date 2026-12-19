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

package schemagen_dto

import (
	"path"
	"strings"
)

const (
	// SchemaFileExtension is the file extension of Periwinkle schema files.
	SchemaFileExtension = ".pwk"

	// skippedTestdataDirectory names testdata directories that schema discovery ignores.
	skippedTestdataDirectory = "testdata"
)

// IsSchemaFile recognises visible .pwk filenames, excluding hidden snapshots.
//
// Takes name (string) which is a file name or path.
//
// Returns bool which is true for a visible file ending in .pwk.
func IsSchemaFile(name string) bool {
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	return len(base) > len(SchemaFileExtension) &&
		strings.HasSuffix(base, SchemaFileExtension) &&
		!IsHiddenSchemaName(base)
}

// IsSchemaPath checks whether a path names a schema eligible for generation.
//
// The cleaned path must stay below the schemas directory and contain no testdata
// segment or name starting with a dot or underscore.
//
// Takes relativePath (string) which is a path relative to the schemas directory using
// either path separator.
//
// Returns bool which is true for an eligible .pwk file.
func IsSchemaPath(relativePath string) bool {
	cleaned, ok := cleanSchemaPath(relativePath)
	if !ok {
		return false
	}
	for segment := range strings.SplitSeq(cleaned, "/") {
		if IsHiddenSchemaName(segment) {
			return false
		}
	}
	base := path.Base(cleaned)
	return len(base) > len(SchemaFileExtension) && strings.HasSuffix(base, SchemaFileExtension)
}

// IsSharedSchemaPath checks whether a path names a shared schema file.
//
// Other schemas can import a shared file, but it has no package of its own. The cleaned
// path must stay below the schemas directory and avoid dot-prefixed and testdata
// directories.
//
// Takes relativePath (string) which is a path relative to the schemas directory using
// either path separator.
//
// Returns bool which is true for a visible .pwk file below an underscore-prefixed
// directory.
func IsSharedSchemaPath(relativePath string) bool {
	cleaned, ok := cleanSchemaPath(relativePath)
	if !ok {
		return false
	}
	segments := strings.Split(cleaned, "/")
	directories, base := segments[:len(segments)-1], segments[len(segments)-1]
	if !IsSchemaFile(base) {
		return false
	}
	shared := false
	for _, segment := range directories {
		if strings.HasPrefix(segment, ".") || segment == skippedTestdataDirectory {
			return false
		}
		shared = shared || strings.HasPrefix(segment, "_")
	}
	return shared
}

// IsHiddenSchemaName reports whether a path segment is skipped by schema discovery.
//
// Takes name (string) which is a directory or file base name.
//
// Returns bool which is true for testdata and names beginning with a dot or underscore.
func IsHiddenSchemaName(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == skippedTestdataDirectory
}

// cleanSchemaPath normalises a path relative to the schemas directory.
//
// Takes relativePath (string) which uses either path separator.
//
// Returns string which is the cleaned, slash-separated path.
// Returns bool which is false for an empty path, a leading separator or a path that
// resolves to the schemas directory or above it.
func cleanSchemaPath(relativePath string) (string, bool) {
	if relativePath == "" {
		return "", false
	}
	slashed := strings.ReplaceAll(relativePath, "\\", "/")
	if strings.HasPrefix(slashed, "/") {
		return "", false
	}
	cleaned := path.Clean(slashed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", false
	}
	return cleaned, true
}
