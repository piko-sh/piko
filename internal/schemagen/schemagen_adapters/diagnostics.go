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

package schemagen_adapters

import (
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safeconv"
)

// ToASTDiagnostics converts schema findings to template diagnostics without losing codes,
// positions or severity.
//
// Takes diagnostics ([]schemagen_dto.Diagnostic) which are the schema findings.
//
// Returns []*ast_domain.Diagnostic which holds one converted diagnostic per finding, or
// nil when there are none.
func ToASTDiagnostics(diagnostics []schemagen_dto.Diagnostic) []*ast_domain.Diagnostic {
	if len(diagnostics) == 0 {
		return nil
	}
	converted := make([]*ast_domain.Diagnostic, 0, len(diagnostics))
	for index := range diagnostics {
		converted = append(converted, toASTDiagnostic(diagnostics[index]))
	}
	return converted
}

// toASTDiagnostic converts one schema diagnostic into a template diagnostic.
//
// Takes diagnostic (schemagen_dto.Diagnostic) which is the schema finding.
//
// Returns *ast_domain.Diagnostic which keeps the code, file, position and severity.
func toASTDiagnostic(diagnostic schemagen_dto.Diagnostic) *ast_domain.Diagnostic {
	return ast_domain.NewDiagnosticWithCode(
		astSeverity(diagnostic.Severity),
		diagnostic.Message,
		"",
		diagnostic.Code,
		ast_domain.Location{
			Line:   safeconv.IntToInt32(diagnostic.Line),
			Column: safeconv.IntToInt32(diagnostic.Column),
		},
		diagnostic.File,
	)
}

// astSeverity converts a schema severity into a template severity.
//
// Takes severity (schemagen_dto.Severity) which is the schema severity.
//
// Returns ast_domain.Severity which is Warning for a warning and Error otherwise.
func astSeverity(severity schemagen_dto.Severity) ast_domain.Severity {
	if severity == schemagen_dto.SeverityWarning {
		return ast_domain.Warning
	}
	return ast_domain.Error
}
