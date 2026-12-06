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
	"path"
	"strings"

	"piko.sh/piko/internal/pathutil"
	"piko.sh/piko/internal/sourceset/sourceset_dto"
)

// IsRelevant reports whether a change to a project file matters to the watcher.
//
// Relevant files include the type universe files, non-test Go sources, assets, template
// entry points, component .pkc files and locale JSON files. Editor temporary files are
// ignored.
//
// Takes relPath (string) which identifies the project-relative file using either path
// separator.
//
// Returns bool which is true when the file is relevant.
func (c *Classifier) IsRelevant(relPath string) bool {
	relPath, ok := normaliseRelPath(relPath)
	if !ok || IsTemporaryFile(relPath) {
		return false
	}
	if IsTypeUniverseFile(relPath) {
		return true
	}
	ext := strings.ToLower(path.Ext(relPath))
	if ext == ".go" && !pathutil.HasSuffixFold(relPath, "_test.go") {
		return true
	}
	if underDir(relPath, c.assetsDir) {
		return true
	}
	return c.isSourceOfKind(relPath, ext)
}

// IsCoreSource reports whether a changed source needs a project rebuild.
//
// Takes relPath (string) which identifies the project-relative file using either path
// separator.
//
// Returns bool which is true when the file is a core source.
func (c *Classifier) IsCoreSource(relPath string) bool {
	relPath, ok := normaliseRelPath(relPath)
	if !ok {
		return false
	}
	if IsTypeUniverseFile(relPath) {
		return true
	}
	ext := strings.ToLower(path.Ext(relPath))
	if ext == ".go" {
		return true
	}
	return c.isSourceOfKind(relPath, ext)
}

// isSourceOfKind reports whether a file is an entry-point .pk, a component .pkc or a
// locale .json, by extension and directory.
//
// Takes relPath (string) which is the file's relative path.
// Takes ext (string) which is its lower-case extension.
//
// Returns bool which is true when the file is one of those sources.
func (c *Classifier) isSourceOfKind(relPath, ext string) bool {
	switch ext {
	case ".pk":
		return c.kindOf(relPath) != sourceset_dto.KindUnknown
	case ".pkc":
		return underDir(relPath, c.componentsDir)
	case ".json":
		return underDir(relPath, c.i18nDir)
	}
	return false
}

// IsTypeUniverseFile recognises go.mod, go.sum and vendor/modules.txt at the module root.
// Workspace files do not apply because the loader uses GOWORK=off.
//
// Takes relPath (string) which identifies the project-relative file using either path
// separator.
//
// Returns bool which is true for those files.
func IsTypeUniverseFile(relPath string) bool {
	relPath, ok := normaliseRelPath(relPath)
	if !ok {
		return false
	}
	switch relPath {
	case "go.mod", "go.sum", "vendor/modules.txt":
		return true
	}
	return false
}
