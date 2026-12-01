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

package generator_domain

import (
	"context"
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/logger/logger_domain"
)

// CheckEmissionDiagnostics reports warnings and fails emission when diagnostics contain
// an error.
//
// Takes sourcePath (string) which names what was emitted, for the report, or empty for a
// whole build.
// Takes diagnostics ([]*ast_domain.Diagnostic) which are the emitter's diagnostics.
//
// Returns error which is a *annotator_domain.SemanticError holding every diagnostic when
// any of them is an error, or nil.
func CheckEmissionDiagnostics(ctx context.Context, sourcePath string, diagnostics []*ast_domain.Diagnostic) error {
	if len(diagnostics) == 0 {
		return nil
	}
	if ast_domain.HasErrors(diagnostics) {
		return annotator_domain.NewSemanticError(diagnostics)
	}
	_, l := logger_domain.From(ctx, log)
	l.Warn(ctx, "Code emission reported warnings",
		logger_domain.String(logger_domain.KeySource, sourcePath),
		logger_domain.Int("diag_count", len(diagnostics)),
		logger_domain.String("first_warning", describeFirstDiagnostic(diagnostics)))
	return nil
}

// describeFirstDiagnostic formats the first diagnostic for the warning report.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which holds at least one diagnostic.
//
// Returns string which is the first diagnostic's message and location.
func describeFirstDiagnostic(diagnostics []*ast_domain.Diagnostic) string {
	first := diagnostics[0]
	if first == nil {
		return ""
	}
	return fmt.Sprintf("%s (%s:%d:%d)", first.Message, first.SourcePath, first.Location.Line, first.Location.Column)
}
