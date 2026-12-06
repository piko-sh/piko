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
	"testing"

	"piko.sh/piko/internal/colour"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {

	colour.SetEnabled(false)
}

func TestFormatRuntimeDiagnostics(t *testing.T) {
	t.Parallel()

	t.Run("empty diagnostics returns empty string", func(t *testing.T) {
		t.Parallel()

		result := FormatRuntimeDiagnostics(nil, "")
		assert.Equal(t, "", result)
	})

	t.Run("empty slice returns empty string", func(t *testing.T) {
		t.Parallel()

		result := FormatRuntimeDiagnostics([]*pagecontract_dto.RuntimeDiagnostic{}, "")
		assert.Equal(t, "", result)
	})

	t.Run("single error diagnostic", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*pagecontract_dto.RuntimeDiagnostic{
			{
				Severity:   pagecontract_dto.Error,
				Message:    "undefined variable",
				SourcePath: "page.pk",
				Expression: "foo.bar",
				Line:       5,
				Column:     10,
			},
		}
		result := FormatRuntimeDiagnostics(diagnostics, "")
		assert.Contains(t, result, "1 runtime issue")
		assert.Contains(t, result, "error")
		assert.Contains(t, result, "undefined variable")
		assert.Contains(t, result, "page.pk")
		assert.Contains(t, result, "5:10")
		assert.Contains(t, result, "foo.bar")
		assert.Contains(t, result, "^^^^^^^")
	})

	t.Run("warning severity", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*pagecontract_dto.RuntimeDiagnostic{
			{
				Severity:   pagecontract_dto.Warning,
				Message:    "deprecated usage",
				SourcePath: "page.pk",
				Line:       1,
				Column:     1,
			},
		}
		result := FormatRuntimeDiagnostics(diagnostics, "")
		assert.Contains(t, result, "warning")
		assert.Contains(t, result, "deprecated usage")
		assert.NotContains(t, result, "= docs:")
	})

	t.Run("coded diagnostic links to its explanation", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*pagecontract_dto.RuntimeDiagnostic{
			{
				Severity:   pagecontract_dto.Warning,
				Message:    "Cannot access property 'Name' because 'state.User' is nil",
				SourcePath: "page.pk",
				Expression: "state.User.Name",
				Code:       pagecontract_dto.CodeNilPropertyAccess,
				Line:       3,
				Column:     8,
			},
		}
		result := FormatRuntimeDiagnostics(diagnostics, "")
		require.Contains(t, result, "[R003]")
		require.Contains(t, result, "= docs: https://piko.sh/diagnostics/R003 (or run: piko explain R003)")
	})

	t.Run("info severity", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*pagecontract_dto.RuntimeDiagnostic{
			{
				Severity:   pagecontract_dto.Info,
				Message:    "informational",
				SourcePath: "page.pk",
				Line:       1,
				Column:     1,
			},
		}
		result := FormatRuntimeDiagnostics(diagnostics, "")
		assert.Contains(t, result, "info")
	})

	t.Run("default severity", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*pagecontract_dto.RuntimeDiagnostic{
			{
				Severity:   pagecontract_dto.Debug,
				Message:    "debug info",
				SourcePath: "page.pk",
				Line:       1,
				Column:     1,
			},
		}
		result := FormatRuntimeDiagnostics(diagnostics, "")
		assert.Contains(t, result, "debug info")
	})

	t.Run("baseDir joins relative path", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*pagecontract_dto.RuntimeDiagnostic{
			{
				Severity:   pagecontract_dto.Error,
				Message:    "err",
				SourcePath: "templates/page.pk",
				Line:       1,
				Column:     1,
			},
		}
		result := FormatRuntimeDiagnostics(diagnostics, "/project")
		assert.Contains(t, result, "/project/templates/page.pk")
	})

	t.Run("absolute path not joined with baseDir", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*pagecontract_dto.RuntimeDiagnostic{
			{
				Severity:   pagecontract_dto.Error,
				Message:    "err",
				SourcePath: "/abs/path/page.pk",
				Line:       1,
				Column:     1,
			},
		}
		result := FormatRuntimeDiagnostics(diagnostics, "/project")
		assert.Contains(t, result, "/abs/path/page.pk")
		assert.NotContains(t, result, "/project/abs")
	})

	t.Run("empty expression omits expression line", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*pagecontract_dto.RuntimeDiagnostic{
			{
				Severity:   pagecontract_dto.Error,
				Message:    "err",
				SourcePath: "page.pk",
				Expression: "",
				Line:       1,
				Column:     1,
			},
		}
		result := FormatRuntimeDiagnostics(diagnostics, "")
		assert.NotContains(t, result, "^^^")
	})

	t.Run("column 0 uses column 1 for caret", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*pagecontract_dto.RuntimeDiagnostic{
			{
				Severity:   pagecontract_dto.Error,
				Message:    "err",
				SourcePath: "page.pk",
				Expression: "x",
				Line:       1,
				Column:     0,
			},
		}
		result := FormatRuntimeDiagnostics(diagnostics, "")
		assert.Contains(t, result, "^")
	})

	t.Run("multiple diagnostics", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*pagecontract_dto.RuntimeDiagnostic{
			{
				Severity:   pagecontract_dto.Error,
				Message:    "first error",
				SourcePath: "a.pk",
				Line:       1,
				Column:     1,
			},
			{
				Severity:   pagecontract_dto.Warning,
				Message:    "second warning",
				SourcePath: "b.pk",
				Line:       2,
				Column:     5,
			},
		}
		result := FormatRuntimeDiagnostics(diagnostics, "")
		assert.Contains(t, result, "2 runtime issue")
		assert.Contains(t, result, "first error")
		assert.Contains(t, result, "second warning")
	})
}
