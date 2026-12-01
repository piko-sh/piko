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
	"testing"

	"piko.sh/piko/internal/colour"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {

	colour.SetEnabled(false)
}

func TestAppendDiagnostic(t *testing.T) {
	t.Parallel()

	t.Run("append to empty slice", func(t *testing.T) {
		t.Parallel()

		var diagnostics []*pagecontract_dto.RuntimeDiagnostic
		diagnostics = AppendDiagnostic(diagnostics, &pagecontract_dto.RuntimeDiagnostic{
			Severity:   pagecontract_dto.Error,
			Message:    "test message",
			SourcePath: "file.pk",
			Expression: "expr",
			Line:       10,
			Column:     5,
		})
		require.Len(t, diagnostics, 1)
		d := diagnostics[0]
		assert.Equal(t, pagecontract_dto.Error, d.Severity)
		assert.Equal(t, "test message", d.Message)
		assert.Equal(t, "file.pk", d.SourcePath)
		assert.Equal(t, "expr", d.Expression)
		assert.Equal(t, 10, d.Line)
		assert.Equal(t, 5, d.Column)
	})

	t.Run("append multiple", func(t *testing.T) {
		t.Parallel()

		var diagnostics []*pagecontract_dto.RuntimeDiagnostic
		diagnostics = AppendDiagnostic(diagnostics, &pagecontract_dto.RuntimeDiagnostic{Severity: pagecontract_dto.Error, Message: "first", SourcePath: "a.pk", Expression: "x", Line: 1, Column: 1})
		diagnostics = AppendDiagnostic(diagnostics, &pagecontract_dto.RuntimeDiagnostic{Severity: pagecontract_dto.Warning, Message: "second", SourcePath: "b.pk", Expression: "y", Line: 2, Column: 3})
		require.Len(t, diagnostics, 2)
		assert.Equal(t, "first", diagnostics[0].Message)
		assert.Equal(t, "second", diagnostics[1].Message)
	})
}

func TestValidatePikoElementTagName(t *testing.T) {
	t.Parallel()

	t.Run("valid tag passes through", func(t *testing.T) {
		t.Parallel()

		var diagnostics []*pagecontract_dto.RuntimeDiagnostic
		result, diagnostics := ValidatePikoElementTagName("h2", diagnostics, "test.pk", "state.Tag", 1, 1)
		assert.Equal(t, "h2", result)
		assert.Empty(t, diagnostics)
	})

	t.Run("piko:a passes through", func(t *testing.T) {
		t.Parallel()

		var diagnostics []*pagecontract_dto.RuntimeDiagnostic
		result, diagnostics := ValidatePikoElementTagName("piko:a", diagnostics, "test.pk", "state.Tag", 1, 1)
		assert.Equal(t, "piko:a", result)
		assert.Empty(t, diagnostics)
	})

	t.Run("empty tag falls back to div", func(t *testing.T) {
		t.Parallel()

		var diagnostics []*pagecontract_dto.RuntimeDiagnostic
		result, diagnostics := ValidatePikoElementTagName("", diagnostics, "test.pk", "state.Tag", 1, 1)
		assert.Equal(t, "div", result)
		require.Len(t, diagnostics, 1)
		assert.Contains(t, diagnostics[0].Message, "empty tag name")
	})

	t.Run("piko:partial rejected", func(t *testing.T) {
		t.Parallel()

		var diagnostics []*pagecontract_dto.RuntimeDiagnostic
		result, diagnostics := ValidatePikoElementTagName("piko:partial", diagnostics, "test.pk", "state.Tag", 5, 10)
		assert.Equal(t, "div", result)
		require.Len(t, diagnostics, 1)
		assert.Contains(t, diagnostics[0].Message, "cannot target 'piko:partial'")
		assert.Equal(t, 5, diagnostics[0].Line)
		assert.Equal(t, 10, diagnostics[0].Column)
	})

	t.Run("piko:slot rejected", func(t *testing.T) {
		t.Parallel()

		var diagnostics []*pagecontract_dto.RuntimeDiagnostic
		result, diagnostics := ValidatePikoElementTagName("piko:slot", diagnostics, "test.pk", "state.Tag", 1, 1)
		assert.Equal(t, "div", result)
		require.Len(t, diagnostics, 1)
	})

	t.Run("piko:element rejected", func(t *testing.T) {
		t.Parallel()

		var diagnostics []*pagecontract_dto.RuntimeDiagnostic
		result, diagnostics := ValidatePikoElementTagName("piko:element", diagnostics, "test.pk", "state.Tag", 1, 1)
		assert.Equal(t, "div", result)
		require.Len(t, diagnostics, 1)
	})
}
