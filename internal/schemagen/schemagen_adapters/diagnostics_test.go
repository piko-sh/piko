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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

func TestToASTDiagnostics(t *testing.T) {
	assert.Nil(t, ToASTDiagnostics(nil))

	converted := ToASTDiagnostics([]schemagen_dto.Diagnostic{
		{Code: "P050", Message: "bad field", File: "schemas/order.pwk", Line: 7, Column: 2, Severity: schemagen_dto.SeverityError},
		{Code: "S005", Message: "breaking", File: "schemas/order.pwk", Severity: schemagen_dto.SeverityWarning},
	})

	require.Len(t, converted, 2)
	assert.Equal(t, "P050", converted[0].Code)
	assert.Equal(t, "bad field", converted[0].Message)
	assert.Equal(t, "schemas/order.pwk", converted[0].SourcePath)
	assert.Equal(t, ast_domain.Location{Line: 7, Column: 2}, converted[0].Location)
	assert.Equal(t, ast_domain.Error, converted[0].Severity)
	assert.Equal(t, ast_domain.Warning, converted[1].Severity)
}
