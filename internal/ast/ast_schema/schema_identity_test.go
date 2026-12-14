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

package ast_schema

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/ast/ast_schema/template_ast_pwk"
)

const (
	pinnedCompatibilityID uint64 = 0x809533f7b95d64db
)

func TestTemplateASTSchemaCompatibilityIDIsPinned(t *testing.T) {
	t.Parallel()

	assert.Equal(t, pinnedCompatibilityID, template_ast_pwk.ExpectedTemplateASTSchemaCompatibilityID,
		"template_ast.pwk changed incompatibly; expect cached AST files to rebuild")
	assert.Equal(t, pinnedCompatibilityID, template_ast_pwk.ExpectedDiagnosticListSchemaCompatibilityID,
		"the diagnostics root shares the template AST schema identity")
}
