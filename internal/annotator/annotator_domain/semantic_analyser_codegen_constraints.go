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
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/codegenreserved"
	"piko.sh/safeconv"
)

// analyseCodegenConstraints reports every import qualifier and package-level name a
// component's script binds that the code generated for the component reserves, located in
// the .pk file.
//
// The rule is codegenreserved.FindViolations over the script as written, so the LSP and
// dev-i show the conflict at annotation. The emitter only asserts that no violation
// reached it.
//
// Takes component (*annotator_dto.VirtualComponent) which is the component whose script
// is checked. A component without a script yields nothing.
//
// Returns []*ast_domain.Diagnostic which holds one error per violation, in source order.
func analyseCodegenConstraints(component *annotator_dto.VirtualComponent) []*ast_domain.Diagnostic {
	if component == nil || component.Source == nil || component.Source.Script == nil {
		return nil
	}
	script := component.Source.Script
	violations := codegenreserved.FindViolations(script.AST)
	if len(violations) == 0 {
		return nil
	}

	diagnostics := make([]*ast_domain.Diagnostic, 0, len(violations))
	for i := range violations {
		diagnostics = append(diagnostics, ast_domain.NewDiagnosticWithCode(
			ast_domain.Error,
			codegenViolationMessage(&violations[i]),
			violations[i].Name,
			annotator_dto.CodeReservedGeneratedName,
			codegenViolationLocation(script, &violations[i]),
			component.Source.SourcePath,
		))
	}
	return diagnostics
}

// codegenViolationMessage describes one violation and how to resolve it.
//
// Takes violation (*annotator_dto.CodegenViolation) which is the collision to describe.
//
// Returns string which is the diagnostic message.
func codegenViolationMessage(violation *annotator_dto.CodegenViolation) string {
	if violation.ImportPath != "" {
		return fmt.Sprintf(
			"Script import %q uses the name %q, which piko's generated code uses for %q. "+
				"Give the import a different alias.",
			violation.ImportPath, violation.Name, violation.ReservedPath,
		)
	}
	if violation.ReservedPath != "" {
		return fmt.Sprintf(
			"Script declares %q, which piko's generated code uses as the import name for %q. "+
				"Rename the declaration.",
			violation.Name, violation.ReservedPath,
		)
	}
	return fmt.Sprintf(
		"Script declares %q, which piko generates for this component. Rename the declaration.",
		violation.Name,
	)
}

// codegenViolationLocation places a violation in the .pk file by offsetting its position
// in the script by the line the script starts on.
//
// Takes script (*annotator_dto.ParsedScript) which provides the file set and start line.
// Takes violation (*annotator_dto.CodegenViolation) which is the collision to place.
//
// Returns ast_domain.Location which is the violation's line and column in the .pk file,
// or the script's start when no position is recorded.
func codegenViolationLocation(script *annotator_dto.ParsedScript, violation *annotator_dto.CodegenViolation) ast_domain.Location {
	startLine := max(script.ScriptStartLocation.Line, 1)
	if script.Fset == nil || violation.Node == nil || !violation.Node.Pos().IsValid() {
		return ast_domain.Location{Line: startLine, Column: 1}
	}
	position := script.Fset.Position(violation.Node.Pos())
	return ast_domain.Location{Line: startLine + safeconv.IntToInt32(position.Line) - 1, Column: safeconv.IntToInt32(position.Column)}
}
