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
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

// invalidFileDiagnostics builds diagnostics for non-regular schema files in listed
// directories that concern the target schema or package.
//
// Takes listings (map[string]*directoryListing) which holds the listed directories.
// Takes relativePath (string) which is the schema path.
// Takes packageDirectory (string) which is its package directory.
//
// Returns []schemagen_dto.Diagnostic which lists invalid schema file errors.
func (s *Service) invalidFileDiagnostics(
	listings map[string]*directoryListing,
	relativePath, packageDirectory string,
) []schemagen_dto.Diagnostic {
	var diagnostics []schemagen_dto.Diagnostic
	for directory, listing := range listings {
		for _, name := range listing.invalidSchemaFiles {
			filePath := name
			if directory != rootDirectory {
				filePath = path.Join(directory, name)
			}
			diagnostic := s.errorDiagnostic(filePath, schemagen_dto.CodeSchemaInvalid, fmt.Sprintf(
				"schema %s is not a regular file; links and special files are not read", filePath))
			if s.diagnosticConcerns(diagnostic, relativePath, packageDirectory) {
				diagnostics = append(diagnostics, diagnostic)
			}
		}
	}
	return diagnostics
}

// diagnosticConcerns reports whether a layout finding concerns the schema or its package.
//
// Takes diagnostic (schemagen_dto.Diagnostic) which is the layout finding.
// Takes relativePath (string) which is the schema path.
// Takes packageDirectory (string) which is its package directory.
//
// Returns bool which is true when the finding names the schema, the directory or a file
// inside it.
func (s *Service) diagnosticConcerns(diagnostic schemagen_dto.Diagnostic, relativePath, packageDirectory string) bool {
	directoryPath := s.displayPath(packageDirectory)
	return diagnostic.File == s.displayPath(relativePath) ||
		diagnostic.File == directoryPath ||
		strings.HasPrefix(diagnostic.File, directoryPath+string(filepath.Separator))
}

// readLimitDiagnostic reports a schema file over the size limit or the remaining run
// budget.
//
// Takes relativePath (string) which is the schema path.
// Takes size (int64) which is its size in bytes.
// Takes limit (int64) which is the cap the read used.
//
// Returns schemagen_dto.Diagnostic which identifies the failing path and cause.
func (s *Service) readLimitDiagnostic(relativePath string, size, limit int64) schemagen_dto.Diagnostic {
	if limit < int64(s.limits.MaxSchemaBytes) {
		return s.totalBudgetDiagnostic(relativePath)
	}
	return s.limitDiagnostic(relativePath, size)
}

// totalBudgetDiagnostic reports a schema that does not fit in the bytes left in the run.
//
// Takes relativePath (string) which is the schema path.
//
// Returns schemagen_dto.Diagnostic which identifies the failing path and cause.
func (s *Service) totalBudgetDiagnostic(relativePath string) schemagen_dto.Diagnostic {
	return s.errorDiagnostic(relativePath, schemagen_dto.CodeLimitExceeded, fmt.Sprintf(
		"the schemas read in one run exceed %d bytes", s.limits.MaxTotalSchemaBytes))
}

// limitDiagnostic reports a schema file over the size limit.
//
// Takes relativePath (string) which is the schema path.
// Takes size (int64) which is its size in bytes.
//
// Returns schemagen_dto.Diagnostic which identifies the failing path and cause.
func (s *Service) limitDiagnostic(relativePath string, size int64) schemagen_dto.Diagnostic {
	return s.errorDiagnostic(relativePath, schemagen_dto.CodeLimitExceeded, fmt.Sprintf(
		"schema is %d bytes, more than the limit of %d", size, s.limits.MaxSchemaBytes))
}

// errorDiagnostic builds an error diagnostic for a path inside the schemas directory.
//
// Takes relativePath (string) which is the file or directory the error is about.
// Takes code (string) which identifies the error.
// Takes message (string) which explains it.
//
// Returns schemagen_dto.Diagnostic which identifies the failing path and cause.
func (s *Service) errorDiagnostic(relativePath, code, message string) schemagen_dto.Diagnostic {
	return schemagen_dto.Diagnostic{
		Code:         code,
		Message:      message,
		File:         s.displayPath(relativePath),
		Line:         0,
		Column:       0,
		ImportLine:   0,
		ImportColumn: 0,
		Severity:     schemagen_dto.SeverityError,
	}
}

// attachSources retains the schema bytes that diagnostics point into, so the report can
// show their source lines without holding every schema it read.
//
// Takes result (*schemagen_dto.PackageResult) which receives the text.
// Takes sources ([]schemaSource) which holds the schema text.
// Takes imported (*importedFiles) which holds the imported files, or is nil.
// Takes displayPath (func(string) string) which builds the diagnostic path of a file.
func attachSources(
	result *schemagen_dto.PackageResult,
	sources []schemaSource,
	imported *importedFiles,
	displayPath func(string) string,
) {
	if len(result.Diagnostics) == 0 {
		return
	}
	referenced := make(map[string]struct{}, len(result.Diagnostics))
	for index := range result.Diagnostics {
		if result.Diagnostics[index].Line > 0 {
			referenced[result.Diagnostics[index].File] = struct{}{}
		}
	}
	attach := func(relativePath string, content []byte) {
		file := displayPath(relativePath)
		if _, ok := referenced[file]; !ok {
			return
		}
		if result.Sources == nil {
			result.Sources = make(map[string][]byte, len(referenced))
		}
		result.Sources[file] = content
	}
	for index := range sources {
		attach(sources[index].source.Path, sources[index].content)
	}
	for importPath, content := range imported.contents() {
		attach(importPath, content)
	}
}
