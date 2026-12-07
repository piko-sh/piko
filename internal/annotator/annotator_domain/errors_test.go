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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestNewParseDiagnosticError(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		sourcePath     string
		templateSource string
		diagnostics    []*ast_domain.Diagnostic
	}{
		{
			name:           "creates error with empty diagnostics",
			diagnostics:    []*ast_domain.Diagnostic{},
			sourcePath:     "/test/file.pk",
			templateSource: "<div>test</div>",
		},
		{
			name: "creates error with single diagnostic",
			diagnostics: []*ast_domain.Diagnostic{
				{Message: "test error", Severity: ast_domain.Error},
			},
			sourcePath:     "/test/file.pk",
			templateSource: "<div>test</div>",
		},
		{
			name: "creates error with multiple diagnostics",
			diagnostics: []*ast_domain.Diagnostic{
				{Message: "error 1", Severity: ast_domain.Error},
				{Message: "error 2", Severity: ast_domain.Error},
			},
			sourcePath:     "/test/component.pk",
			templateSource: "<template>content</template>",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result := NewParseDiagnosticError(tc.diagnostics, tc.sourcePath, tc.templateSource)

			require.NotNil(t, result)
			assert.Equal(t, tc.sourcePath, result.SourcePath)
			assert.Equal(t, tc.templateSource, result.TemplateSource)
			assert.Equal(t, tc.diagnostics, result.Diagnostics)
		})
	}
}

func TestParseDiagnosticError_Error(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		sourcePath  string
		expected    string
		diagnostics []*ast_domain.Diagnostic
	}{
		{
			name:        "empty diagnostics",
			diagnostics: []*ast_domain.Diagnostic{},
			sourcePath:  "/test/file.pk",
			expected:    "found 0 parsing errors in /test/file.pk",
		},
		{
			name: "single diagnostic uses singular form",
			diagnostics: []*ast_domain.Diagnostic{
				{Message: "test error"},
			},
			sourcePath: "/test/file.pk",
			expected:   "found 1 parsing error in /test/file.pk",
		},
		{
			name: "multiple diagnostics uses plural form",
			diagnostics: []*ast_domain.Diagnostic{
				{Message: "error 1"},
				{Message: "error 2"},
			},
			sourcePath: "/test/file.pk",
			expected:   "found 2 parsing errors in /test/file.pk",
		},
		{
			name: "many diagnostics",
			diagnostics: []*ast_domain.Diagnostic{
				{Message: "1"}, {Message: "2"}, {Message: "3"},
				{Message: "4"}, {Message: "5"},
			},
			sourcePath: "/components/button.pk",
			expected:   "found 5 parsing errors in /components/button.pk",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := NewParseDiagnosticError(tc.diagnostics, tc.sourcePath, "")
			result := err.Error()

			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestNewCircularDependencyError(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		path []string
	}{
		{
			name: "creates error with empty path",
			path: []string{},
		},
		{
			name: "creates error with single element path",
			path: []string{"A"},
		},
		{
			name: "creates error with two element cycle",
			path: []string{"A", "B"},
		},
		{
			name: "creates error with multi-element cycle",
			path: []string{"A", "B", "C", "A"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result := NewCircularDependencyError(tc.path)

			require.NotNil(t, result)
			assert.Equal(t, tc.path, result.Path)
		})
	}
}

func TestCircularDependencyError_Error(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		expected string
		path     []string
	}{
		{
			name:     "empty path",
			path:     []string{},
			expected: "circular dependency detected: ",
		},
		{
			name:     "single element",
			path:     []string{"A"},
			expected: "circular dependency detected: A",
		},
		{
			name:     "two elements",
			path:     []string{"A", "B"},
			expected: "circular dependency detected: A -> B",
		},
		{
			name:     "full cycle",
			path:     []string{"components/a", "components/b", "components/c", "components/a"},
			expected: "circular dependency detected: components/a -> components/b -> components/c -> components/a",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := NewCircularDependencyError(tc.path)
			result := err.Error()

			assert.Equal(t, tc.expected, result)
		})
	}
}
