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

package schemagen_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReport(t *testing.T) {
	var empty *Report
	assert.False(t, empty.HasErrors())
	assert.Nil(t, empty.AllDiagnostics())
	assert.Nil(t, empty.AllSources())
	assert.Zero(t, empty.GeneratedCount())
	assert.Nil(t, empty.ChangedPackages())
	assert.Nil(t, (&Report{}).AllDiagnostics())

	warning := Diagnostic{Code: "P064", Severity: SeverityWarning}
	failure := Diagnostic{Code: "P050", Severity: SeverityError}
	report := &Report{
		Sources:     map[string][]byte{"root": []byte("r")},
		Diagnostics: []Diagnostic{warning},
		Packages: []PackageResult{
			{Package: Package{Directory: "a"}, Generated: true, WrittenFiles: []string{"a/a_pwk.go"}},
			{Package: Package{Directory: "b"}, Diagnostics: []Diagnostic{failure}, Sources: map[string][]byte{"b.pwk": []byte("b")}},
			{Package: Package{Directory: "c"}, PrunedFiles: []string{"c/c_pwk.go"}, Removed: true},
		},
	}
	assert.True(t, report.HasErrors())
	assert.Equal(t, []Diagnostic{warning, failure}, report.AllDiagnostics())
	assert.Equal(t, map[string][]byte{"root": []byte("r"), "b.pwk": []byte("b")}, report.AllSources())
	assert.Equal(t, 1, report.GeneratedCount())
	changed := report.ChangedPackages()
	require.Len(t, changed, 2)
	assert.Equal(t, "a", changed[0].Directory)
	assert.Equal(t, "c", changed[1].Directory)

	assert.False(t, (&Report{Diagnostics: []Diagnostic{warning}}).HasErrors())
	assert.True(t, (&Report{Diagnostics: []Diagnostic{failure}}).HasErrors())
}
