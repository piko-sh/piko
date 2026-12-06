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

package driven_code_emitter_go_literal

import (
	"errors"
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/codegenreserved"
)

var (
	// errCodegenConstraintViolated is returned when a script that reaches emission still
	// binds a name generated code reserves. The annotator reports such scripts as
	// diagnostics, so reaching the emitter with one is an internal error.
	errCodegenConstraintViolated = errors.New("internal error: a script binds a name generated code reserves")
)

// assertCodegenConstraints rejects script names reserved by generated code.
//
// The generated file merges imports from the component and its invoked partials, so all
// those imports are checked. Only the emitted component's declarations are checked.
//
// Takes result (*annotator_dto.AnnotationResult) which supplies the invoked partials when
// available.
// Takes mainComponent (*annotator_dto.VirtualComponent) which identifies the component
// being emitted, or is nil when unavailable.
//
// Returns error which wraps errCodegenConstraintViolated for the first violation found.
func assertCodegenConstraints(result *annotator_dto.AnnotationResult, mainComponent *annotator_dto.VirtualComponent) error {
	if mainComponent == nil {
		return nil
	}
	if err := assertNoCodegenViolation(mainComponent, isAnyCodegenViolation); err != nil {
		return err
	}
	if result == nil || result.VirtualModule == nil {
		return nil
	}
	for _, invocation := range result.UniqueInvocations {
		if invocation.PartialHashedName == mainComponent.HashedName {
			continue
		}
		partial := result.VirtualModule.ComponentsByHash[invocation.PartialHashedName]
		if err := assertNoCodegenViolation(partial, isImportCodegenViolation); err != nil {
			return err
		}
	}
	return nil
}

// assertNoCodegenViolation checks one component's rewritten script for the violations a
// filter selects.
//
// Takes component (*annotator_dto.VirtualComponent) which is the component to check. A
// component that is nil or has no script passes.
// Takes selects (func(*annotator_dto.CodegenViolation) bool) which reports whether a
// violation applies to this component's part of the generated file.
//
// Returns error which wraps errCodegenConstraintViolated for the first selected
// violation.
func assertNoCodegenViolation(component *annotator_dto.VirtualComponent, selects func(*annotator_dto.CodegenViolation) bool) error {
	if component == nil || component.RewrittenScriptAST == nil {
		return nil
	}
	violations := codegenreserved.FindViolations(component.RewrittenScriptAST)
	for i := range violations {
		if selects(&violations[i]) {
			return fmt.Errorf("component %s binds %q: %w", component.HashedName, violations[i].Name, errCodegenConstraintViolated)
		}
	}
	return nil
}

// isAnyCodegenViolation includes every reported code generation violation.
//
// Returns bool which is always true.
func isAnyCodegenViolation(_ *annotator_dto.CodegenViolation) bool {
	return true
}

// isImportCodegenViolation selects import violations. An invoked partial contributes its
// imports, not its declarations, to the generated file.
//
// Takes violation (*annotator_dto.CodegenViolation) which is the violation to test.
//
// Returns bool which is true for an import violation.
func isImportCodegenViolation(violation *annotator_dto.CodegenViolation) bool {
	return violation.ImportPath != ""
}
