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

package annotator_dto

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestNewSemanticError(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		diagnostics []*ast_domain.Diagnostic
	}{
		{
			name:        "creates error with empty diagnostics",
			diagnostics: []*ast_domain.Diagnostic{},
		},
		{
			name: "creates error with single diagnostic",
			diagnostics: []*ast_domain.Diagnostic{
				{Message: "undefined variable", Severity: ast_domain.Error},
			},
		},
		{
			name: "creates error with mixed severity diagnostics",
			diagnostics: []*ast_domain.Diagnostic{
				{Message: "error 1", Severity: ast_domain.Error},
				{Message: "warning 1", Severity: ast_domain.Warning},
				{Message: "error 2", Severity: ast_domain.Error},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			result := NewSemanticError(testCase.diagnostics)

			require.NotNil(t, result)
			assert.Equal(t, testCase.diagnostics, result.Diagnostics)
		})
	}
}

func TestSemanticError_Error(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		expected    string
		diagnostics []*ast_domain.Diagnostic
	}{
		{
			name:        "empty diagnostics",
			diagnostics: []*ast_domain.Diagnostic{},
			expected:    "found 0 semantic validation errors and 0 semantic validation warnings",
		},
		{
			name: "single error uses singular form and names the failure",
			diagnostics: []*ast_domain.Diagnostic{
				{Message: "test error", Severity: ast_domain.Error, SourcePath: "pages/main.pk"},
			},
			expected: "found 1 semantic validation error: " +
				"error in pages/main.pk at line 0, col 0: test error",
		},
		{
			name: "multiple errors are all named",
			diagnostics: []*ast_domain.Diagnostic{
				{Message: "error 1", Severity: ast_domain.Error, SourcePath: "a.pk"},
				{Message: "error 2", Severity: ast_domain.Error, SourcePath: "b.pk"},
			},
			expected: "found 2 semantic validation errors and 0 semantic validation warnings: " +
				"error in a.pk at line 0, col 0: error 1; " +
				"error in b.pk at line 0, col 0: error 2",
		},
		{
			name: "warnings are counted but not named",
			diagnostics: []*ast_domain.Diagnostic{
				{Message: "error 1", Severity: ast_domain.Error, SourcePath: "a.pk"},
				{Message: "warning 1", Severity: ast_domain.Warning, SourcePath: "b.pk"},
				{Message: "warning 2", Severity: ast_domain.Warning, SourcePath: "c.pk"},
			},
			expected: "found 1 semantic validation errors and 2 semantic validation warnings: " +
				"error in a.pk at line 0, col 0: error 1",
		},
		{
			name: "warnings only carries no detail",
			diagnostics: []*ast_domain.Diagnostic{
				{Message: "warning 1", Severity: ast_domain.Warning},
				{Message: "warning 2", Severity: ast_domain.Warning},
			},
			expected: "found 0 semantic validation errors and 2 semantic validation warnings",
		},
		{
			name:        "nil diagnostics carry no detail",
			diagnostics: []*ast_domain.Diagnostic{nil, nil},
			expected:    "found 0 semantic validation errors and 0 semantic validation warnings",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			err := NewSemanticError(testCase.diagnostics)
			result := err.Error()

			assert.Equal(t, testCase.expected, result)
		})
	}
}

func TestSemanticError_Error_CapsTheNamedDiagnostics(t *testing.T) {
	t.Parallel()

	diagnostics := make([]*ast_domain.Diagnostic, 0, semanticErrorDetailLimit+3)
	for index := range semanticErrorDetailLimit + 3 {
		diagnostics = append(diagnostics, &ast_domain.Diagnostic{
			Message:    fmt.Sprintf("error %d", index),
			Severity:   ast_domain.Error,
			SourcePath: "a.pk",
		})
	}

	result := NewSemanticError(diagnostics).Error()

	assert.Contains(t, result, "error 0")
	assert.Contains(t, result, fmt.Sprintf("error %d", semanticErrorDetailLimit-1))
	assert.NotContains(t, result, fmt.Sprintf("error %d", semanticErrorDetailLimit),
		"one file can fail once per expression, so the message must not grow without bound")
	assert.Contains(t, result, "and 3 more",
		"the omitted diagnostics are counted so the reader knows the list is partial")
}

func TestGetDiagnosticCounts(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		diagnostics   []*ast_domain.Diagnostic
		expectedDebug int
		expectedInfo  int
		expectedWarn  int
		expectedError int
	}{
		{
			name:          "empty diagnostics",
			diagnostics:   []*ast_domain.Diagnostic{},
			expectedDebug: 0,
			expectedInfo:  0,
			expectedWarn:  0,
			expectedError: 0,
		},
		{
			name: "all errors",
			diagnostics: []*ast_domain.Diagnostic{
				{Severity: ast_domain.Error},
				{Severity: ast_domain.Error},
			},
			expectedDebug: 0,
			expectedInfo:  0,
			expectedWarn:  0,
			expectedError: 2,
		},
		{
			name: "all warnings",
			diagnostics: []*ast_domain.Diagnostic{
				{Severity: ast_domain.Warning},
				{Severity: ast_domain.Warning},
				{Severity: ast_domain.Warning},
			},
			expectedDebug: 0,
			expectedInfo:  0,
			expectedWarn:  3,
			expectedError: 0,
		},
		{
			name: "all info",
			diagnostics: []*ast_domain.Diagnostic{
				{Severity: ast_domain.Info},
			},
			expectedDebug: 0,
			expectedInfo:  1,
			expectedWarn:  0,
			expectedError: 0,
		},
		{
			name: "all debug",
			diagnostics: []*ast_domain.Diagnostic{
				{Severity: ast_domain.Debug},
				{Severity: ast_domain.Debug},
			},
			expectedDebug: 2,
			expectedInfo:  0,
			expectedWarn:  0,
			expectedError: 0,
		},
		{
			name: "mixed severities",
			diagnostics: []*ast_domain.Diagnostic{
				{Severity: ast_domain.Debug},
				{Severity: ast_domain.Info},
				{Severity: ast_domain.Warning},
				{Severity: ast_domain.Error},
				{Severity: ast_domain.Error},
				{Severity: ast_domain.Warning},
			},
			expectedDebug: 1,
			expectedInfo:  1,
			expectedWarn:  2,
			expectedError: 2,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			debugCount, infoCount, warnCount, errorCount := getDiagnosticCounts(testCase.diagnostics)

			assert.Equal(t, testCase.expectedDebug, debugCount, "debug count mismatch")
			assert.Equal(t, testCase.expectedInfo, infoCount, "info count mismatch")
			assert.Equal(t, testCase.expectedWarn, warnCount, "warning count mismatch")
			assert.Equal(t, testCase.expectedError, errorCount, "error count mismatch")
		})
	}
}

func TestFormatAllDiagnostics(t *testing.T) {
	t.Parallel()

	t.Run("returns empty string for no diagnostics", func(t *testing.T) {
		t.Parallel()

		result := FormatAllDiagnostics(nil, nil)
		assert.Empty(t, result)

		result = FormatAllDiagnostics([]*ast_domain.Diagnostic{}, map[string][]byte{})
		assert.Empty(t, result)
	})

	t.Run("handles diagnostic without source path", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*ast_domain.Diagnostic{
			{
				Message:    "test error",
				SourcePath: "",
				Severity:   ast_domain.Error,
			},
		}

		result := FormatAllDiagnostics(diagnostics, nil)

		assert.Contains(t, result, "Source path was missing for this diagnostic")
	})

	t.Run("handles missing source content", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*ast_domain.Diagnostic{
			{
				Message:    "test error",
				SourcePath: "/missing/file.pk",
				Severity:   ast_domain.Error,
			},
		}

		result := FormatAllDiagnostics(diagnostics, map[string][]byte{})

		assert.Contains(t, result, "source code unavailable for formatting")
		assert.Contains(t, result, "/missing/file.pk")
	})

	t.Run("groups diagnostics by file", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*ast_domain.Diagnostic{
			{Message: "error 1", SourcePath: "/a.pk", Severity: ast_domain.Error},
			{Message: "error 2", SourcePath: "/b.pk", Severity: ast_domain.Error},
			{Message: "error 3", SourcePath: "/a.pk", Severity: ast_domain.Error},
		}

		result := FormatAllDiagnostics(diagnostics, map[string][]byte{})

		assert.Contains(t, result, "/a.pk")
		assert.Contains(t, result, "/b.pk")

		assert.True(t, strings.Contains(result, "2 issue(s) in /a.pk") ||
			strings.Contains(result, "1 issue(s) in /a.pk"))
	})

	t.Run("sorts files alphabetically", func(t *testing.T) {
		t.Parallel()

		diagnostics := []*ast_domain.Diagnostic{
			{Message: "z error", SourcePath: "/z/file.pk", Severity: ast_domain.Error},
			{Message: "a error", SourcePath: "/a/file.pk", Severity: ast_domain.Error},
			{Message: "m error", SourcePath: "/m/file.pk", Severity: ast_domain.Error},
		}

		result := FormatAllDiagnostics(diagnostics, map[string][]byte{})

		aIndex := strings.Index(result, "/a/file.pk")
		mIndex := strings.Index(result, "/m/file.pk")
		zIndex := strings.Index(result, "/z/file.pk")

		assert.True(t, aIndex < mIndex, "a should appear before m")
		assert.True(t, mIndex < zIndex, "m should appear before z")
	})
}
