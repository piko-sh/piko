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

package annotator_dto

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// semanticErrorDetailLimit caps how many failing diagnostics a SemanticError names in
	// its message. One file can fail once per expression, so the tail is counted instead.
	semanticErrorDetailLimit = 5
)

// SemanticError represents an error found during semantic analysis or code emission. It
// implements the error interface.
type SemanticError struct {
	// Diagnostics holds the errors and warnings found during analysis.
	Diagnostics []*ast_domain.Diagnostic
}

// NewSemanticError creates a new SemanticError with the given diagnostics.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which contains the diagnostic messages
// describing the semantic issues found.
//
// Returns *SemanticError which wraps the diagnostics for error reporting.
func NewSemanticError(diagnostics []*ast_domain.Diagnostic) *SemanticError {
	return &SemanticError{
		Diagnostics: diagnostics,
	}
}

// Error implements the error interface.
//
// Returns string which counts the semantic validation errors and warnings, followed by
// the failing diagnostics up to semanticErrorDetailLimit.
func (e *SemanticError) Error() string {
	_, _, warningCount, errorCount := getDiagnosticCounts(e.Diagnostics)

	summary := fmt.Sprintf("found %d semantic validation errors and %d semantic validation warnings", errorCount, warningCount)
	if len(e.Diagnostics) == 1 {
		summary = "found 1 semantic validation error"
	}

	details := describeErrorDiagnostics(e.Diagnostics)
	if details == "" {
		return summary
	}
	return summary + ": " + details
}

// FormatAllDiagnostics formats all diagnostics grouped by source file into a string that
// is easy to read.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which provides the list of diagnostics to
// format.
// Takes sourceContents (map[string][]byte) which maps file paths to their source code for
// context display.
//
// Returns string which contains the formatted output, or an empty string if there are no
// diagnostics.
func FormatAllDiagnostics(diagnostics []*ast_domain.Diagnostic, sourceContents map[string][]byte) string {
	if len(diagnostics) == 0 {
		return ""
	}

	var builder strings.Builder

	diagnosticsByFile := make(map[string][]*ast_domain.Diagnostic)
	for _, diagnostic := range diagnostics {
		if diagnostic == nil {
			continue
		}
		if diagnostic.SourcePath == "" {
			builder.WriteString(diagnostic.Error() + "\n(Source path was missing for this diagnostic)\n\n")
			continue
		}
		diagnosticsByFile[diagnostic.SourcePath] = append(diagnosticsByFile[diagnostic.SourcePath], diagnostic)
	}

	for _, path := range slices.Sorted(maps.Keys(diagnosticsByFile)) {
		diagnosticsForFile := diagnosticsByFile[path]
		source, ok := sourceContents[path]

		if !ok {
			_, _ = fmt.Fprintf(&builder, "--> Found %d issue(s) in %s (source code unavailable for formatting):\n", len(diagnosticsForFile), path)
			for _, diagnostic := range diagnosticsForFile {
				builder.WriteString(" ● " + diagnostic.Error() + "\n")
			}
			builder.WriteString("\n")
			continue
		}

		builder.WriteString(ast_domain.FormatDiagnostics(path, string(source), diagnosticsForFile))
	}

	return builder.String()
}

// describeErrorDiagnostics lists the error-severity diagnostics behind a SemanticError's
// count.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which are the analysis results.
//
// Returns string which describes the failing diagnostics, or empty when none are errors.
func describeErrorDiagnostics(diagnostics []*ast_domain.Diagnostic) string {
	described := make([]string, 0, min(len(diagnostics), semanticErrorDetailLimit))
	omitted := 0

	for _, diagnostic := range diagnostics {
		if diagnostic == nil || diagnostic.Severity != ast_domain.Error {
			continue
		}
		if len(described) >= semanticErrorDetailLimit {
			omitted++
			continue
		}
		described = append(described, diagnostic.Error())
	}

	if len(described) == 0 {
		return ""
	}
	if omitted > 0 {
		described = append(described, fmt.Sprintf("and %d more", omitted))
	}
	return strings.Join(described, "; ")
}

// getDiagnosticCounts counts diagnostics by severity level.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which contains the diagnostics to count.
//
// Returns debugCount (int) which is the number of debug-level diagnostics.
// Returns infoCount (int) which is the number of info-level diagnostics.
// Returns warningCount (int) which is the number of warning-level diagnostics.
// Returns errorCount (int) which is the number of error-level diagnostics.
func getDiagnosticCounts(diagnostics []*ast_domain.Diagnostic) (debugCount int, infoCount int, warningCount int, errorCount int) {
	for _, diagnostic := range diagnostics {
		if diagnostic == nil {
			continue
		}
		if diagnostic.Severity == ast_domain.Debug {
			debugCount++
		}
		if diagnostic.Severity == ast_domain.Info {
			infoCount++
		}
		if diagnostic.Severity == ast_domain.Warning {
			warningCount++
		}
		if diagnostic.Severity == ast_domain.Error {
			errorCount++
		}
	}

	return debugCount, infoCount, warningCount, errorCount
}
