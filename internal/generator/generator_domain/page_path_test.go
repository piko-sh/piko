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

package generator_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestComponentPagePath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		sourcePath string
		baseDir    string
		expected   string
	}{
		{
			name:       "partial under base directory",
			sourcePath: "/project/partials/integrations/grid.pk",
			baseDir:    "/project",
			expected:   "partials/integrations/grid",
		},
		{
			name:       "page at project root",
			sourcePath: "/project/pages/home.pk",
			baseDir:    "/project",
			expected:   "pages/home",
		},
		{
			name:       "relative source path with matching base",
			sourcePath: "project/pages/home.pk",
			baseDir:    "project",
			expected:   "pages/home",
		},
		{
			name:       "a sibling directory sharing the base's prefix is outside it",
			sourcePath: "/project-other/pages/home.pk",
			baseDir:    "/project",
			expected:   "home",
		},
		{
			name:       "a name starting with dots is still inside the base",
			sourcePath: "/project/..hidden/page.pk",
			baseDir:    "/project",
			expected:   "..hidden/page",
		},
		{
			name:       "source outside base falls back to filename",
			sourcePath: "/elsewhere/page.pk",
			baseDir:    "/project",
			expected:   "page",
		},
		{
			name:       "nested directories keep forward slashes",
			sourcePath: "/project/nested/dir/comp.pk",
			baseDir:    "/project",
			expected:   "nested/dir/comp",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			result := componentPagePath(tt.sourcePath, tt.baseDir)
			assert.Equal(t, tt.expected, result)
		})
	}
}
