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

package cli

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"piko.sh/periwinkle"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safeconv"
)

const (
	// revisionFilePrefix starts every lineage revision filename.
	revisionFilePrefix = "v"

	// revisionLabelSeparator separates the revision number from its label.
	revisionLabelSeparator = "_"

	// nameListSeparator joins names listed in error messages.
	nameListSeparator = ", "
)

var (
	// errSchemaInspectNoRevision reports a frame that no schema revision matches.
	errSchemaInspectNoRevision = errors.New("the frame was not written with this schema; check the schema and --salt")

	// errSchemaInspectUnknownRoot reports a --root that the schema does not declare.
	errSchemaInspectUnknownRoot = errors.New("unknown root record")

	// errSchemaInspectRootMismatch reports a --root that is not the frame's root.
	errSchemaInspectRootMismatch = errors.New("the frame has a different root record")

	// errSchemaInspectFrameRoot reports a frame whose root section is not a root of the
	// schema.
	errSchemaInspectFrameRoot = errors.New("the frame's root section is not a root record of the schema")
)

// selectRevision finds a schema revision that can read a frame.
//
// Only revisions with the frame's compatibility ID qualify. A fingerprint match on a
// full header takes precedence. Otherwise the newest compatible revision wins.
//
// Takes revisions ([]schemaRevision) which lists the parsed schemas in ascending order.
// Takes header (*wire.Header) which is the frame header.
// Takes salt ([]byte) which is the fingerprint salt, or empty for none.
//
// Returns schemaRevision which is the matching revision.
// Returns error when no revision matches or the salt is too long.
func selectRevision(revisions []schemaRevision, header *wire.Header, salt []byte) (schemaRevision, error) {
	fullHeader := header.Flags&wire.FlagShortHeader == 0
	compatible := -1
	for index, revision := range slices.Backward(revisions) {
		identity, err := revision.schema.Identity(salt)
		if err != nil {
			return schemaRevision{}, fmt.Errorf("%s: %w", revision.file, err)
		}
		if identity.CompatibilityID != header.SchemaCompatibilityID {
			continue
		}
		if fullHeader && identity.Fingerprint == header.SchemaFingerprint {
			return revision, nil
		}
		if compatible < 0 {
			compatible = index
		}
	}
	if compatible >= 0 {
		return revisions[compatible], nil
	}
	files := make([]string, 0, len(revisions))
	for index := range revisions {
		files = append(files, revisions[index].file)
	}
	return schemaRevision{}, fmt.Errorf("%w (frame schema compatibility ID 0x%016x, schema files: %s)",
		errSchemaInspectNoRevision, header.SchemaCompatibilityID, strings.Join(files, nameListSeparator))
}

// checkFrameRoot checks that the frame's root is a root record of the schema, and the one
// named with --root when given.
//
// Takes parsed (*periwinkle.Schema) which is the selected schema.
// Takes header (*wire.Header) which is the frame header.
// Takes requested (string) which is the --root value, or empty.
//
// Returns error when the requested root is unknown or differs from the frame's root, or
// the frame's root section is not a root of the schema.
func checkFrameRoot(parsed *periwinkle.Schema, header *wire.Header, requested string) error {
	roots := rootSectionsOf(parsed)
	names := slices.Sorted(maps.Keys(roots))
	if requested != "" {
		sectionID, found := roots[requested]
		if !found {
			return fmt.Errorf("%w %q (roots: %s)", errSchemaInspectUnknownRoot, requested, strings.Join(names, nameListSeparator))
		}
		if sectionID != header.RootSectionID {
			return fmt.Errorf("%w: --root %s is section %d but the frame's root is section %d (roots: %s)",
				errSchemaInspectRootMismatch, requested, sectionID, header.RootSectionID, strings.Join(names, nameListSeparator))
		}
		return nil
	}
	for _, sectionID := range roots {
		if sectionID == header.RootSectionID {
			return nil
		}
	}
	return fmt.Errorf("%w (frame root section %d, roots: %s)", errSchemaInspectFrameRoot,
		header.RootSectionID, strings.Join(names, nameListSeparator))
}

// rootSectionsOf maps each root record of a parsed schema to its section ID.
//
// Takes parsed (*periwinkle.Schema) which is the schema.
//
// Returns map[string]uint16 which maps root names to section IDs.
func rootSectionsOf(parsed *periwinkle.Schema) map[string]uint16 {
	rootSections := make(map[string]uint16)
	for _, section := range parsed.Sections() {
		if section.IsRoot {
			rootSections[section.Name] = section.ID
		}
	}
	roots := make(map[string]uint16, len(rootSections))
	for _, name := range parsed.Roots() {
		if sectionID, found := rootSections[name]; found {
			roots[name] = sectionID
		}
	}
	return roots
}

// parseRevisionFilename reads the revision number from a v<N>[_<label>].pwk filename.
//
// The revision is a positive 32-bit number without leading zeros. Labels may hold ASCII
// letters, digits, underscores and hyphens.
//
// Takes name (string) which is the base name of the file.
//
// Returns uint32 which is the revision number, or zero when the name is not a revision.
// Returns bool which is true when the name is a revision.
func parseRevisionFilename(name string) (uint32, bool) {
	stem, hasExtension := strings.CutSuffix(name, schemagen_dto.SchemaFileExtension)
	stem, hasPrefix := strings.CutPrefix(stem, revisionFilePrefix)
	if !hasExtension || !hasPrefix {
		return 0, false
	}
	digits, label, hasLabel := strings.Cut(stem, revisionLabelSeparator)
	if digits == "" || digits[0] == '0' || (hasLabel && (label == "" || !isRevisionLabel(label))) {
		return 0, false
	}
	version, err := strconv.ParseUint(digits, 10, 32)
	if err != nil {
		return 0, false
	}
	return safeconv.Uint64ToUint32(version), true
}

// isRevisionLabel reports whether a revision label holds only ASCII letters, digits,
// underscores and hyphens.
//
// Takes label (string) which is the label after the revision number.
//
// Returns bool which is true for a valid label.
func isRevisionLabel(label string) bool {
	for _, character := range label {
		valid := (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || character == '_' || character == '-'
		if !valid {
			return false
		}
	}
	return true
}

// sortSchemaFiles orders schema files by revision and then by path.
//
// Takes files ([]schemaFile) which is sorted in place.
func sortSchemaFiles(files []schemaFile) {
	slices.SortFunc(files, func(left, right schemaFile) int {
		return cmp.Or(cmp.Compare(left.version, right.version), cmp.Compare(left.absolute, right.absolute))
	})
}
