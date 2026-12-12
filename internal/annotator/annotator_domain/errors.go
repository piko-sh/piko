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
	"errors"
	"fmt"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
)

// ParseDiagnosticError represents an error that occurred during parsing of a template.
type ParseDiagnosticError struct {
	// SourcePath is the path to the file where the parsing error occurred.
	SourcePath string

	// TemplateSource is the template text that failed to parse.
	TemplateSource string

	// Diagnostics holds the list of parsing errors found in the source file.
	Diagnostics []*ast_domain.Diagnostic
}

// NewParseDiagnosticError creates a new ParseDiagnosticError with the given diagnostics
// and source details.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which contains the parsing errors.
// Takes sourcePath (string) which is the path to the source file.
// Takes templateSource (string) which is the original template content.
//
// Returns *ParseDiagnosticError which wraps the diagnostics with source context.
func NewParseDiagnosticError(diagnostics []*ast_domain.Diagnostic, sourcePath, templateSource string) *ParseDiagnosticError {
	return &ParseDiagnosticError{
		Diagnostics:    diagnostics,
		SourcePath:     sourcePath,
		TemplateSource: templateSource,
	}
}

// Error implements the error interface.
//
// Returns string which contains the number of parsing errors and the source file path.
func (e *ParseDiagnosticError) Error() string {
	if len(e.Diagnostics) == 1 {
		return fmt.Sprintf("found 1 parsing error in %s", e.SourcePath)
	}
	return fmt.Sprintf("found %d parsing errors in %s", len(e.Diagnostics), e.SourcePath)
}

// CircularDependencyError represents a loop in the component graph where packages depend
// on each other in a cycle. It implements the error interface.
type CircularDependencyError struct {
	// Path lists the package names that form the dependency cycle.
	Path []string
}

// NewCircularDependencyError creates a new CircularDependencyError with the given
// dependency path.
//
// Takes path ([]string) which specifies the chain of dependencies that form the cycle.
//
// Returns *CircularDependencyError which represents the circular dependency.
func NewCircularDependencyError(path []string) *CircularDependencyError {
	return &CircularDependencyError{Path: path}
}

// Error implements the error interface.
//
// Returns string which describes the circular dependency path.
func (e *CircularDependencyError) Error() string {
	return fmt.Sprintf("circular dependency detected: %s", strings.Join(e.Path, " -> "))
}

// IsParseSoftError reports whether import discovery can continue after a parse error.
//
// Takes err (error) which is the error to classify.
//
// Returns bool which reports whether err is or wraps a script block parse error or a
// template diagnostic error.
func IsParseSoftError(err error) bool {
	if err == nil {
		return false
	}
	if _, ok := errors.AsType[*scriptBlockParseError](err); ok {
		return true
	}
	_, ok := errors.AsType[*ParseDiagnosticError](err)
	return ok
}
