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

package generator_helpers

import (
	"fmt"

	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

var (
	// rejectedPikoElementTags lists tag names that cannot be used as the resolved target of
	// a <piko:element :is="..."> at runtime.
	rejectedPikoElementTags = map[string]bool{
		"piko:partial": true,
		"piko:slot":    true,
		"piko:element": true,
	}
)

// AppendDiagnostic appends d to diagnostics and returns the updated slice. Uses
// return-style (like Go's built-in append) so the caller's slice variable stays
// stack-allocated.
//
// Takes diagnostics ([]*pagecontract_dto.RuntimeDiagnostic) which is the slice to append
// to.
// Takes d (*pagecontract_dto.RuntimeDiagnostic) which is the diagnostic to append.
//
// Returns []*pagecontract_dto.RuntimeDiagnostic which is the updated slice.
func AppendDiagnostic(
	diagnostics []*pagecontract_dto.RuntimeDiagnostic,
	d *pagecontract_dto.RuntimeDiagnostic,
) []*pagecontract_dto.RuntimeDiagnostic {
	return append(diagnostics, d)
}

// ValidatePikoElementTagName checks that a dynamically resolved tag name for
// <piko:element :is="..."> is valid. If the tag is empty or a rejected target, it appends
// a runtime diagnostic and returns "div" as a safe fallback.
//
// Takes tag (string) which is the resolved tag name.
// Takes diagnostics ([]*pagecontract_dto.RuntimeDiagnostic) which collects runtime
// issues.
// Takes sourcePath (string) which identifies the source file.
// Takes expression (string) which is the original :is expression.
// Takes line (int) which is the line number.
// Takes column (int) which is the column number.
//
// Returns string which is the validated tag name or "div" if invalid.
// Returns []*pagecontract_dto.RuntimeDiagnostic which is the updated diagnostics slice.
func ValidatePikoElementTagName(
	tag string,
	diagnostics []*pagecontract_dto.RuntimeDiagnostic,
	sourcePath, expression string,
	line, column int,
) (string, []*pagecontract_dto.RuntimeDiagnostic) {
	if tag == "" {
		diagnostics = AppendDiagnostic(diagnostics, &pagecontract_dto.RuntimeDiagnostic{
			Severity:   pagecontract_dto.Error,
			Message:    "<piko:element> resolved to an empty tag name",
			Code:       pagecontract_dto.CodeEmptyElementTag,
			SourcePath: sourcePath,
			Expression: expression,
			Line:       line,
			Column:     column,
		})
		return "div", diagnostics
	}
	if rejectedPikoElementTags[tag] {
		diagnostics = AppendDiagnostic(diagnostics, &pagecontract_dto.RuntimeDiagnostic{
			Severity:   pagecontract_dto.Error,
			Message:    fmt.Sprintf("<piko:element> cannot target '%s'", tag),
			Code:       pagecontract_dto.CodeRejectedElementTag,
			SourcePath: sourcePath,
			Expression: expression,
			Line:       line,
			Column:     column,
		})
		return "div", diagnostics
	}
	return tag, diagnostics
}
