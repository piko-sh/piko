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

//go:build integration

package e2e_browser_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeclaredExpectedStatus(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		spec string
		want int
	}{
		{name: "declared status", spec: `{"requestURL": "/x", "expectedStatus": 500}`, want: 500},
		{name: "declared success", spec: `{"requestURL": "/x", "expectedStatus": 200}`, want: 200},
		{name: "not declared", spec: `{"requestURL": "/x"}`, want: 0},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			specPath := filepath.Join(t.TempDir(), "testspec.json")
			require.NoError(t, os.WriteFile(specPath, []byte(testCase.spec), 0o600))

			status, err := declaredExpectedStatus(specPath)

			require.NoError(t, err)
			assert.Equal(t, testCase.want, status)
		})
	}
}
