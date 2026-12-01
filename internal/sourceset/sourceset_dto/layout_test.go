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

package sourceset_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDefaultLayout(t *testing.T) {
	t.Parallel()

	layout := DefaultLayout("/project", "example.org/site")

	assert.Equal(t, "/project", layout.BaseDir)
	assert.Equal(t, "pages", layout.Pages)
	assert.Equal(t, "lib", layout.Assets)
	assert.Empty(t, layout.E2EPages(), "end-to-end sources are off by default")
}

func TestLayout_E2EDirectories(t *testing.T) {
	t.Parallel()

	layout := DefaultLayout("/project", "example.org/site")
	layout.E2E.Enabled = true
	layout.E2E.Dir = "tests/e2e/"

	assert.Equal(t, "tests/e2e/pages", layout.E2EPages())
	assert.Equal(t, "tests/e2e/partials", layout.E2EPartials())
}
