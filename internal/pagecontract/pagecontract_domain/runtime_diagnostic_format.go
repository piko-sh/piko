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

package pagecontract_domain

import (
	"fmt"
	"path/filepath"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/colour"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

var (
	// errorColour is the ANSI colour used for runtime error severity labels.
	errorColour = colour.New(colour.FgRed, colour.Bold)

	// warningColour is the ANSI colour used for runtime warning severity labels.
	warningColour = colour.New(colour.FgYellow, colour.Bold)

	// infoColour is the ANSI colour used for runtime informational severity labels.
	infoColour = colour.New(colour.FgBlue, colour.Bold)

	// pathColour is the ANSI colour used for source file paths in runtime diagnostics.
	pathColour = colour.New(colour.FgCyan)

	// gutterColour is the ANSI colour used for line number gutters in runtime diagnostics.
	gutterColour = colour.New(colour.FgBlue, colour.Bold)

	// messageColour is the ANSI colour used for runtime diagnostic message text.
	messageColour = colour.New(colour.Bold)
)

// FormatRuntimeDiagnostics formats diagnostics for the console.
//
// Takes diagnostics ([]*pagecontract_dto.RuntimeDiagnostic) which contains the runtime
// issues to format.
// Takes baseDir (string) which is the project root directory used to reconstruct absolute
// paths from relative paths for IDE navigation. Pass an empty string to display paths
// as-is.
//
// Returns string which contains the formatted diagnostics, or an empty string when there
// are none.
func FormatRuntimeDiagnostics(diagnostics []*pagecontract_dto.RuntimeDiagnostic, baseDir string) string {
	if len(diagnostics) == 0 {
		return ""
	}

	var builder strings.Builder
	builder.WriteString(errorColour.Sprintf("--> Found %d runtime issue(s):\n\n", len(diagnostics)))

	for _, d := range diagnostics {
		writeRuntimeDiagnostic(&builder, d, baseDir)
	}

	return builder.String()
}

// writeRuntimeDiagnostic writes the diagnostic severity, code, highlighted source
// location, and documentation link.
//
// Takes builder (*strings.Builder) which receives the formatted diagnostic.
// Takes d (*pagecontract_dto.RuntimeDiagnostic) which is the diagnostic to write.
// Takes baseDir (string) which is the project root used to make relative paths absolute,
// or empty to show paths as-is.
func writeRuntimeDiagnostic(builder *strings.Builder, d *pagecontract_dto.RuntimeDiagnostic, baseDir string) {
	primaryColour := runtimeSeverityColour(d.Severity)

	builder.WriteString(primaryColour.Sprintf(" ● %s", d.Severity))
	if d.Code != "" {
		builder.WriteString(messageColour.Sprintf(" [%s]", d.Code))
	}
	builder.WriteString(messageColour.Sprintf(": %s\n", d.Message))

	displayPath := d.SourcePath
	if baseDir != "" && d.SourcePath != "" && !filepath.IsAbs(d.SourcePath) {
		displayPath = filepath.Join(baseDir, d.SourcePath)
	}

	fmt.Fprintf(builder, "   %s %s:%d:%d\n",
		gutterColour.Sprint("-->"),
		pathColour.Sprint(displayPath),
		d.Line,
		d.Column,
	)

	builder.WriteString(gutterColour.Sprint("    |") + "\n")

	if d.Expression != "" {
		fmt.Fprintf(builder, "%s %s\n", gutterColour.Sprint("    |"), d.Expression)

		caretPadding := strings.Repeat(" ", max(d.Column, 1)-1)
		highlight := strings.Repeat("^", max(len(d.Expression), 1))

		fmt.Fprintf(builder, "%s %s%s\n", gutterColour.Sprint("    |"), caretPadding, primaryColour.Sprint(highlight))
	}

	if d.Code != "" {
		fmt.Fprintf(builder, "%s %s\n", gutterColour.Sprint("    = docs:"), ast_domain.DiagnosticDocsLine(d.Code))
	}

	builder.WriteString("\n")
}

// runtimeSeverityColour returns the colour a runtime diagnostic's severity is shown in.
//
// Takes severity (pagecontract_dto.Severity) which is the diagnostic's severity.
//
// Returns colour.Style which is the colour to use.
func runtimeSeverityColour(severity pagecontract_dto.Severity) colour.Style {
	switch severity {
	case pagecontract_dto.Error:
		return errorColour
	case pagecontract_dto.Warning:
		return warningColour
	case pagecontract_dto.Info:
		return infoColour
	default:
		return messageColour
	}
}
