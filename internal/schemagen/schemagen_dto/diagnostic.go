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
	"fmt"
)

const (
	// SeverityError marks a finding that stops a package from being generated.
	SeverityError Severity = iota

	// SeverityWarning marks a finding that allows generation to continue.
	SeverityWarning
)

const (
	// CodeLayoutAmbiguous identifies schema files that cannot form one package.
	CodeLayoutAmbiguous = "S001"

	// CodePackageConflict reports a top-level schema and a directory targeting the same
	// package.
	CodePackageConflict = "S002"

	// CodeInvalidRevision reports missing, duplicate or out-of-order lineage revisions.
	CodeInvalidRevision = "S003"

	// CodeSnapshotInvalid reports a compatibility snapshot that cannot be read or parsed.
	CodeSnapshotInvalid = "S004"

	// CodeBreakingChange reports a schema change that breaks the wire contract recorded in
	// the compatibility snapshot.
	CodeBreakingChange = "S005"

	// CodeLimitExceeded reports a schema file, directory or package count over a limit.
	CodeLimitExceeded = "S006"

	// CodeSchemaInvalid reports a schema failure without a more specific Periwinkle code.
	CodeSchemaInvalid = "S007"

	// CodeGenerateFailed reports a generation failure without a Periwinkle code.
	CodeGenerateFailed = "S008"

	// CodeRevisionRemoved reports a lineage that ends before its published revision.
	CodeRevisionRemoved = "S009"

	// CodeInvalidPackagePath reports a schema path that cannot be used as a Go import path.
	CodeInvalidPackagePath = "S010"

	// CodeImportInRevision reports an import declaration in a lineage revision. A published
	// revision must never change through an edit to a shared file.
	CodeImportInRevision = "S011"
)

// Severity distinguishes errors from warnings.
type Severity uint8

// String returns the lower-case name of the severity.
//
// Returns string which is "error", "warning" or "unknown".
func (s Severity) String() string {
	switch s {
	case SeverityError:
		return "error"
	case SeverityWarning:
		return "warning"
	default:
		return "unknown"
	}
}

// Diagnostic describes a schema finding with its Periwinkle code or a Piko S-code.
type Diagnostic struct {
	// Code identifies the rule that was broken.
	Code string

	// Message explains the finding.
	Message string

	// File names the affected schema or directory, or is empty for a general finding.
	File string

	// Line is the one-based line, or zero when unknown.
	Line int

	// Column is the one-based column in Unicode code points, or zero when unknown.
	Column int

	// ImportLine is the one-based line of the import declaration, in the schema being
	// checked, through which File was reached. It is zero when the finding is in the checked
	// schema itself or the import is unknown.
	ImportLine int

	// ImportColumn is the one-based column of that import declaration, or zero.
	ImportColumn int

	// Severity tells errors apart from warnings.
	Severity Severity
}

// IsError reports whether the diagnostic stops generation.
//
// Returns bool which is true for SeverityError.
func (d Diagnostic) IsError() bool {
	return d.Severity == SeverityError
}

// String formats the diagnostic with its location, severity, code and message.
//
// Returns string which reads like "schemas/order.pwk:3:5: error [P050] message".
func (d Diagnostic) String() string {
	switch {
	case d.File != "" && d.Line > 0:
		return fmt.Sprintf("%s:%d:%d: %s [%s] %s", d.File, d.Line, d.Column, d.Severity, d.Code, d.Message)
	case d.File != "":
		return fmt.Sprintf("%s: %s [%s] %s", d.File, d.Severity, d.Code, d.Message)
	default:
		return fmt.Sprintf("%s [%s] %s", d.Severity, d.Code, d.Message)
	}
}

// HasErrors reports whether any diagnostic is an error.
//
// Takes diagnostics ([]Diagnostic) which holds the findings to check.
//
// Returns bool which is true when at least one finding is an error.
func HasErrors(diagnostics []Diagnostic) bool {
	for index := range diagnostics {
		if diagnostics[index].IsError() {
			return true
		}
	}
	return false
}
