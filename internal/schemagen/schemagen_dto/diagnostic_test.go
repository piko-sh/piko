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
)

func TestSeverityNames(t *testing.T) {
	assert.Equal(t, "error", SeverityError.String())
	assert.Equal(t, "warning", SeverityWarning.String())
	assert.Equal(t, "unknown", Severity(9).String())
}

func TestDiagnosticString(t *testing.T) {
	testCases := []struct {
		name       string
		want       string
		diagnostic Diagnostic
	}{
		{name: "with position", diagnostic: Diagnostic{Code: "P050", Message: "bad", File: "a.pwk", Line: 3, Column: 4, Severity: SeverityError}, want: "a.pwk:3:4: error [P050] bad"},
		{name: "file only", diagnostic: Diagnostic{Code: "S001", Message: "bad", File: "dir", Severity: SeverityWarning}, want: "dir: warning [S001] bad"},
		{name: "no file", diagnostic: Diagnostic{Code: "S006", Message: "bad", Severity: SeverityError}, want: "error [S006] bad"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, testCase.diagnostic.String())
		})
	}
}
