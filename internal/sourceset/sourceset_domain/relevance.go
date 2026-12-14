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
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/piko/internal/sourceset/sourceset_dto"
)

// IsRelevant reports whether a change to a project file matters to the watcher.
//
// Relevant files include the type universe files, non-test Go sources, assets, template
// entry points, component .pkc files, locale JSON files and schema .pwk files. Editor
// temporary files are ignored.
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

// IsSchemaSource identifies visible Periwinkle source files in the schemas directory,
// including shared files in directories whose names start with an underscore.
//
// Takes relPath (string) which identifies the project-relative file using either path
// separator.
//
// Returns bool which is true for a schema file.
func (c *Classifier) IsSchemaSource(relPath string) bool {
	relPath, ok := normaliseRelPath(relPath)
	if !ok || IsTemporaryFile(relPath) {
		return false
	}
	return c.isSchemaFile(relPath)
}

// SchemaPackageKey names the schema package a schema file belongs to.
//
// A file directly in the schemas directory is its own package and is keyed by its path
// without the extension. A file in a subdirectory belongs to that directory's package. A
// shared file is keyed by its own path, because it can affect any package that imports
// it.
//
// Takes relPath (string) which identifies the project-relative schema file using either
// path separator.
//
// Returns string which identifies the package, or the normalised path when the file is
// not a schema.
func (c *Classifier) SchemaPackageKey(relPath string) string {
	normalised, ok := normaliseRelPath(relPath)
	if !ok || !c.isSchemaFile(normalised) {
		return relPath
	}
	if schemagen_dto.IsSharedSchemaPath(normalised[len(c.schemasDir)+1:]) {
		return normalised
	}
	directory := path.Dir(normalised)
	if directory == c.schemasDir {
		return strings.TrimSuffix(normalised, schemagen_dto.SchemaFileExtension)
	}
	return directory
}

// isSchemaFile checks whether a normalised path names a visible or shared schema in the
// schemas directory.
//
// Takes relPath (string) which is the normalised relative path.
//
// Returns bool which is true for a schema file.
func (c *Classifier) isSchemaFile(relPath string) bool {
	if !underDir(relPath, c.schemasDir) {
		return false
	}
	relative := relPath[len(c.schemasDir)+1:]
	return schemagen_dto.IsSchemaPath(relative) || schemagen_dto.IsSharedSchemaPath(relative)
}

// isSourceOfKind reports whether a file is an entry-point .pk, a component .pkc, a locale
// .json or a schema .pwk, by extension and directory.
//
// Hidden schema files, such as the compatibility snapshot, are not sources. Shared files
// in directories whose names start with an underscore are.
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
	case schemagen_dto.SchemaFileExtension:
		return c.isSchemaFile(relPath)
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
