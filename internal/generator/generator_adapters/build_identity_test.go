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

package generator_adapters

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFileIdentity(t *testing.T) {
	t.Parallel()

	tests := []struct {
		change    func(t *testing.T, path string)
		name      string
		wantEqual bool
	}{
		{
			name:      "an untouched file keeps its identity",
			change:    func(*testing.T, string) {},
			wantEqual: true,
		},
		{
			name: "a rebuilt file of another size changes its identity",
			change: func(t *testing.T, path string) {
				t.Helper()
				require.NoError(t, os.WriteFile(path, []byte("a longer binary"), 0o600))
			},
		},
		{
			name: "a rebuilt file with a new modification time changes its identity",
			change: func(t *testing.T, path string) {
				t.Helper()
				later := time.Now().Add(time.Hour)
				require.NoError(t, os.Chtimes(path, later, later))
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "piko")
			require.NoError(t, os.WriteFile(path, []byte("binary"), 0o600))

			before := fileIdentity(path)
			tc.change(t, path)
			after := fileIdentity(path)

			require.NotEmpty(t, before)
			assert.Equal(t, tc.wantEqual, before == after)
		})
	}
}

func TestFileIdentity_MissingFileHasNoIdentity(t *testing.T) {
	t.Parallel()

	assert.Empty(t, fileIdentity(filepath.Join(t.TempDir(), "absent")))
}

func TestRunningBuildIdentity_IdentifiesTheTestBinary(t *testing.T) {
	t.Parallel()

	assert.NotEmpty(t, RunningBuildIdentity())
}
