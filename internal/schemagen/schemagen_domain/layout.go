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

package schemagen_domain

import (
	"cmp"
	"fmt"
	"go/token"
	"math"
	"path"
	"slices"
	"strings"

	"golang.org/x/mod/module"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

const (
	// snapshotFileName names the hidden compatibility snapshot in each package.
	snapshotFileName = ".periwinkle-snapshot.pwk"

	// rootDirectory is the slash-separated name of the schemas directory itself.
	rootDirectory = "."

	// revisionPrefix starts every lineage revision filename.
	revisionPrefix = 'v'

	// revisionLabelSeparator separates the revision number from its label.
	revisionLabelSeparator = '_'

	// decimalBase is the base of revision numbers.
	decimalBase = 10

	// fallbackPackageName names a package whose directory name has no usable characters.
	fallbackPackageName = "schema"

	// reservedPackageSuffix is added to a package name that Go reserves.
	reservedPackageSuffix = "_schema"
)

// directoryListing holds the schema files found in one directory.
type directoryListing struct {
	// schemaFiles lists the base names of the regular schema files, sorted.
	schemaFiles []string

	// invalidSchemaFiles lists the base names of non-regular schema files, sorted.
	invalidSchemaFiles []string

	// hasGeneratedOutput reports whether Go files or an options file may need cleanup.
	hasGeneratedOutput bool

	// hasInvalidSchemaFile reports whether a schema file in the directory was skipped
	// because it is not a regular file.
	hasInvalidSchemaFile bool
}

// layoutResult holds the packages found in a set of directory listings.
type layoutResult struct {
	// packages lists the packages, ordered by directory.
	packages []schemagen_dto.Package

	// diagnostics lists the layout problems that were found.
	diagnostics []schemagen_dto.Diagnostic

	// orphanDirectories lists directories with possible generated output but no schema
	// package.
	orphanDirectories []string
}

// layoutPlanner turns directory listings into packages.
type layoutPlanner struct {
	// displayPath turns a path inside the schemas directory into a diagnostic path.
	displayPath func(relativePath string) string

	// moduleName prefixes the import path of each package, or is empty.
	moduleName string

	// schemasImportPrefix is the import path element of the schemas directory.
	schemasImportPrefix string

	// maxRevisions caps the revisions in one lineage.
	maxRevisions int
}

// plan finds the packages described by the listings.
//
// Takes listings (map[string]*directoryListing) which maps slash-separated directories to
// their schema files.
//
// Returns layoutResult which holds the packages, problems and orphan directories.
func (p *layoutPlanner) plan(listings map[string]*directoryListing) layoutResult {
	var result layoutResult
	conflicted := p.planRoot(listings, &result)

	directories := make([]string, 0, len(listings))
	for directory := range listings {
		directories = append(directories, directory)
	}
	slices.Sort(directories)

	claimed := make(map[string]struct{}, len(result.packages))
	for index := range result.packages {
		claimed[result.packages[index].Directory] = struct{}{}
	}

	for _, directory := range directories {
		if directory == rootDirectory {
			continue
		}
		listing := listings[directory]
		if len(listing.schemaFiles) == 0 {
			if isOrphanDirectory(directory, listing, claimed, conflicted) {
				result.orphanDirectories = append(result.orphanDirectories, directory)
			}
			continue
		}
		if _, isConflicted := conflicted[directory]; isConflicted || listing.hasInvalidSchemaFile {
			continue
		}
		p.planDirectory(directory, listing.schemaFiles, &result)
	}

	slices.SortFunc(result.packages, func(left, right schemagen_dto.Package) int {
		return cmp.Compare(left.Directory, right.Directory)
	})
	return result
}

// planRoot adds a separate package for each top-level schema file.
//
// Takes listings (map[string]*directoryListing) which holds every listed directory.
// Takes result (*layoutResult) which receives the packages and problems.
//
// Returns map[string]struct{} which holds the directories that clash with a top-level
// schema file.
func (p *layoutPlanner) planRoot(listings map[string]*directoryListing, result *layoutResult) map[string]struct{} {
	root, ok := listings[rootDirectory]
	if !ok {
		return nil
	}
	var conflicted map[string]struct{}
	for _, name := range root.invalidSchemaFiles {
		directory := strings.TrimSuffix(name, schemagen_dto.SchemaFileExtension)
		if conflicted == nil {
			conflicted = make(map[string]struct{})
		}
		conflicted[directory] = struct{}{}
	}
	for _, name := range root.schemaFiles {
		directory := strings.TrimSuffix(name, schemagen_dto.SchemaFileExtension)
		if clash, exists := listings[directory]; exists && len(clash.schemaFiles) > 0 {
			if conflicted == nil {
				conflicted = make(map[string]struct{})
			}
			conflicted[directory] = struct{}{}
			message := fmt.Sprintf("schema %s and the schema directory %s/ would both generate into %s/; rename one of them",
				name, directory, directory)
			result.diagnostics = append(result.diagnostics, p.errorAt(name, schemagen_dto.CodePackageConflict, message))
			for _, clashing := range clash.schemaFiles {
				result.diagnostics = append(result.diagnostics,
					p.errorAt(path.Join(directory, clashing), schemagen_dto.CodePackageConflict, message))
			}
			continue
		}
		p.addPackage(directory, schemagen_dto.PackageSingle, []schemagen_dto.Source{{Path: name, Version: 0}}, result)
	}
	return conflicted
}

// planDirectory adds the package for a directory below the top of the schemas directory.
//
// Takes directory (string) which is the slash-separated directory.
// Takes names ([]string) which lists its schema files.
// Takes result (*layoutResult) which receives the package or problems.
func (p *layoutPlanner) planDirectory(directory string, names []string, result *layoutResult) {
	sources := make([]schemagen_dto.Source, 0, len(names))
	versioned := 0
	for _, name := range names {
		version, isRevision := parseRevisionFilename(name)
		if isRevision {
			versioned++
		}
		sources = append(sources, schemagen_dto.Source{Path: path.Join(directory, name), Version: version})
	}

	switch {
	case versioned == len(names):
		p.planLineage(directory, sources, result)
	case len(names) == 1:
		p.addPackage(directory, schemagen_dto.PackageSingle, sources, result)
	default:
		result.diagnostics = append(result.diagnostics, p.errorAt(directory, schemagen_dto.CodeLayoutAmbiguous, fmt.Sprintf(
			"directory %s/ holds %d schema files that do not form a lineage; keep one schema per directory, "+
				"or name every file v<N>_<label>%s to make a lineage", directory, len(names), schemagen_dto.SchemaFileExtension)))
	}
}

// planLineage checks the revisions of a lineage directory and adds its package.
//
// Takes directory (string) which is the slash-separated directory.
// Takes sources ([]schemagen_dto.Source) which lists the revision files.
// Takes result (*layoutResult) which receives the package or problems.
func (p *layoutPlanner) planLineage(directory string, sources []schemagen_dto.Source, result *layoutResult) {
	if len(sources) > p.maxRevisions {
		result.diagnostics = append(result.diagnostics, p.errorAt(directory, schemagen_dto.CodeLimitExceeded, fmt.Sprintf(
			"lineage %s/ has %d revisions, more than the limit of %d", directory, len(sources), p.maxRevisions)))
		return
	}
	slices.SortStableFunc(sources, func(left, right schemagen_dto.Source) int {
		return cmp.Or(cmp.Compare(left.Version, right.Version), cmp.Compare(left.Path, right.Path))
	})
	for index := 1; index < len(sources); index++ {
		if sources[index].Version == sources[index-1].Version {
			result.diagnostics = append(result.diagnostics, p.errorAt(sources[index].Path, schemagen_dto.CodeInvalidRevision, fmt.Sprintf(
				"revision v%d is declared by both %s and %s", sources[index].Version,
				path.Base(sources[index-1].Path), path.Base(sources[index].Path))))
			return
		}
	}
	p.addPackage(directory, schemagen_dto.PackageLineage, sources, result)
}

// addPackage adds a package once its directory is known to be a valid import path.
//
// Takes directory (string) which is the slash-separated output directory.
// Takes kind (schemagen_dto.PackageKind) which says whether it is a lineage.
// Takes sources ([]schemagen_dto.Source) which lists its schema files.
// Takes result (*layoutResult) which receives the package or problem.
func (p *layoutPlanner) addPackage(
	directory string,
	kind schemagen_dto.PackageKind,
	sources []schemagen_dto.Source,
	result *layoutResult,
) {
	if err := module.CheckImportPath(directory); err != nil {
		result.diagnostics = append(result.diagnostics, p.errorAt(sources[0].Path, schemagen_dto.CodeInvalidPackagePath, fmt.Sprintf(
			"%s/ cannot be used in a Go import path: %v; rename it using letters, digits, '-', '.' or '_'", directory, err)))
		return
	}
	result.packages = append(result.packages, schemagen_dto.Package{
		Directory:  directory,
		Name:       packageNameFor(directory),
		ImportPath: p.importPathFor(directory),
		Sources:    sources,
		Kind:       kind,
	})
}

// importPathFor builds the import path of a package directory.
//
// Takes directory (string) which is the slash-separated package directory.
//
// Returns string which is the import path, or empty when the module is unknown or the
// schemas directory lies outside the project root.
func (p *layoutPlanner) importPathFor(directory string) string {
	if p.moduleName == "" || p.schemasImportPrefix == "" {
		return ""
	}
	return path.Join(p.moduleName, p.schemasImportPrefix, directory)
}

// errorAt builds an error diagnostic for a path inside the schemas directory.
//
// Takes relativePath (string) which is the slash-separated path the problem is about.
// Takes code (string) which identifies the problem.
// Takes message (string) which explains it.
//
// Returns schemagen_dto.Diagnostic which identifies the failing path and cause.
func (p *layoutPlanner) errorAt(relativePath, code, message string) schemagen_dto.Diagnostic {
	return schemagen_dto.Diagnostic{
		Code:         code,
		Message:      message,
		File:         p.displayPath(relativePath),
		Line:         0,
		Column:       0,
		ImportLine:   0,
		ImportColumn: 0,
		Severity:     schemagen_dto.SeverityError,
	}
}

// isOrphanDirectory reports whether a directory with no regular schema files should have
// its generated Go output pruned.
//
// Takes directory (string) which is the slash-separated directory.
// Takes listing (*directoryListing) which describes the directory's entries.
// Takes claimed (map[string]struct{}) which holds directories claimed by root schemas.
// Takes conflicted (map[string]struct{}) which holds directories protected by root
// conflicts or invalid root schema links.
//
// Returns bool which is true only when pruning is safe.
func isOrphanDirectory(
	directory string,
	listing *directoryListing,
	claimed, conflicted map[string]struct{},
) bool {
	if !listing.hasGeneratedOutput || listing.hasInvalidSchemaFile {
		return false
	}
	_, isClaimed := claimed[directory]
	_, isProtected := conflicted[directory]
	return !isClaimed && !isProtected
}

// parseRevisionFilename reads the revision number from a v<N>[_<label>].pwk filename.
//
// The revision must be a positive 32-bit unsigned integer without leading zeros. Labels
// may contain ASCII letters, digits, underscores and hyphens.
//
// Takes name (string) which is the base name of the file.
//
// Returns uint32 which is the revision number, or zero when the name is not a revision.
// Returns bool which is true when the name is a revision.
func parseRevisionFilename(name string) (uint32, bool) {
	stem, hasExtension := strings.CutSuffix(name, schemagen_dto.SchemaFileExtension)
	if !hasExtension || len(stem) < 2 || stem[0] != revisionPrefix || stem[1] < '1' || stem[1] > '9' {
		return 0, false
	}
	var version uint64
	digitEnd := 1
	for digitEnd < len(stem) && stem[digitEnd] >= '0' && stem[digitEnd] <= '9' {
		version = version*decimalBase + uint64(stem[digitEnd]-'0')
		if version > math.MaxUint32 {
			return 0, false
		}
		digitEnd++
	}
	if digitEnd == len(stem) {
		return uint32(version), true
	}
	if stem[digitEnd] != revisionLabelSeparator || digitEnd+1 == len(stem) {
		return 0, false
	}
	for index := digitEnd + 1; index < len(stem); index++ {
		if !isRevisionLabelByte(stem[index]) {
			return 0, false
		}
	}
	return uint32(version), true
}

// isRevisionLabelByte reports whether a byte may appear in a revision label.
//
// Takes symbol (byte) which is the byte to check.
//
// Returns bool which is true for ASCII letters, digits, '_' and '-'.
func isRevisionLabelByte(symbol byte) bool {
	return (symbol >= 'a' && symbol <= 'z') ||
		(symbol >= 'A' && symbol <= 'Z') ||
		(symbol >= '0' && symbol <= '9') ||
		symbol == '_' ||
		symbol == '-'
}

// packageNameFor converts the final directory name to a Go package name.
//
// The name keeps ASCII letters in lowercase and digits. Other characters become
// underscores, which are trimmed from both ends. Empty names become "schema". A leading
// digit requires the prefix "schema_". Go keywords and "main" take the suffix "_schema".
//
// Takes directory (string) which is the slash-separated package directory.
//
// Returns string which is a valid Go package name.
func packageNameFor(directory string) string {
	base := path.Base(directory)
	var builder strings.Builder
	builder.Grow(len(base))
	for _, character := range base {
		switch {
		case character >= 'A' && character <= 'Z':
			_, _ = builder.WriteRune(character + ('a' - 'A'))
		case character >= 'a' && character <= 'z', character >= '0' && character <= '9', character == '_':
			_, _ = builder.WriteRune(character)
		default:
			_ = builder.WriteByte('_')
		}
	}
	name := strings.Trim(builder.String(), "_")
	switch {
	case name == "":
		return fallbackPackageName
	case name[0] >= '0' && name[0] <= '9':
		name = fallbackPackageName + "_" + name
	case token.IsKeyword(name) || name == "main":
		name += reservedPackageSuffix
	}
	return name
}
