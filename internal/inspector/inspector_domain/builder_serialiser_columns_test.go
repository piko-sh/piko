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

package inspector_domain

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/testutil/allocbudget"
)

func TestEncoder_DeclarationColumn(t *testing.T) {
	t.Parallel()

	source := "package maths\n\ntype Money struct {\n\tAmount int\n\t*Embedded\n}\n\nfunc (m Money) MustNumber() string { return \"\" }\n\nfunc (String) String() string { return \"\" }\n\nvar Zero, One = 0, 1\n"
	filePath := filepath.Join(t.TempDir(), "money.go")
	require.NoError(t, os.WriteFile(filePath, []byte(source), 0o600))

	testCases := []struct {
		name         string
		declared     string
		filePath     string
		line, column int
		want         int
	}{
		{name: "a type declared at the export-data column moves to its name", declared: "Money", filePath: filePath, line: 3, column: 1, want: 6},
		{name: "a field moves to its name", declared: "Amount", filePath: filePath, line: 4, column: 1, want: 2},
		{name: "an embedded field moves to the name it embeds", declared: "Embedded", filePath: filePath, line: 5, column: 1, want: 3},
		{name: "a method moves past its receiver to its name", declared: "MustNumber", filePath: filePath, line: 8, column: 1, want: 16},
		{name: "a method named like its receiver type moves to the method name", declared: "String", filePath: filePath, line: 10, column: 1, want: 15},
		{name: "the second name of a value list moves to that name", declared: "One", filePath: filePath, line: 12, column: 1, want: 11},
		{name: "a column the type checker knew is kept", declared: "Money", filePath: filePath, line: 3, column: 6, want: 6},
		{name: "a line without the name keeps the column", declared: "Missing", filePath: filePath, line: 3, column: 1, want: 1},
		{name: "an unreadable file keeps the column", declared: "Money", filePath: filepath.Join(t.TempDir(), "absent.go"), line: 3, column: 1, want: 1},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			s := &encoder{}
			t.Cleanup(s.sources.release)

			assert.Equal(t, testCase.want, s.declarationColumn(testCase.filePath, testCase.line, testCase.column, testCase.declared))
		})
	}
}

func TestEncoder_DeclarationColumnOnACachedFileAllocatesNothing(t *testing.T) {
	testCases := []struct {
		name   string
		source string
		line   int
		want   int
	}{
		{name: "a line ending in a line feed", source: "package maths\n\ntype Money struct{}\n", line: 3, want: 6},
		{name: "a line ending in a carriage return and line feed", source: "package maths\r\n\r\ntype Money struct{}\r\n", line: 3, want: 6},
		{name: "a line past the end of the file", source: "package maths\n", line: 9, want: 1},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			filePath := filepath.Join(t.TempDir(), "money.go")
			require.NoError(t, os.WriteFile(filePath, []byte(testCase.source), 0o600))
			s := &encoder{}
			t.Cleanup(s.sources.release)
			require.Equal(t, testCase.want, s.declarationColumn(filePath, testCase.line, 1, "Money"))

			allocbudget.Assert(t, allocbudget.Budget{Allocs: 0, Bytes: 0}, func() {
				_ = s.declarationColumn(filePath, testCase.line, 1, "Money")
			})
		})
	}
}
