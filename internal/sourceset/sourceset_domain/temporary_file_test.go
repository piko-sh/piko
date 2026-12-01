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

package sourceset_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsTemporaryFile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		path string
		want bool
	}{
		{name: "tilde backup", path: "pages/index.pk~", want: true},
		{name: "vim swap", path: "pages/.index.pk.swp", want: true},
		{name: "tmp file", path: "assets/logo.svg.tmp", want: true},
		{name: "vim probe", path: "pages/4913", want: true},
		{name: "vim probe nested", path: "assets/4913", want: true},
		{name: "uppercase swap", path: "pages/INDEX.SWP", want: true},
		{name: "sed in-place temp", path: "assets/sed0Ob8Ey", want: true},
		{name: "sed in-place temp with digits", path: "pages/sedabc123", want: true},
		{name: "emacs lock file", path: "pages/.#index.pk", want: true},
		{name: "emacs auto-save file", path: "assets/#logo.svg#", want: true},
		{name: "jetbrains safe-write temp", path: "assets/logo.svg___jb_tmp___", want: true},
		{name: "jetbrains safe-write backup", path: "pages/index.pk___jb_old___", want: true},
		{name: "normal pk", path: "pages/index.pk", want: false},
		{name: "normal svg", path: "assets/logo.svg", want: false},
		{name: "tilde in middle", path: "pages/file~backup.pk", want: false},
		{name: "word starting with sed", path: "assets/sedan.svg", want: false},
		{name: "sed prefix with extension", path: "assets/sedabc.js", want: false},
		{name: "lower-case word starting with sed", path: "assets/sediments", want: false},
		{name: "sed prefix too long", path: "assets/sedA1b2c3d4", want: false},
		{name: "single hash", path: "assets/#", want: false},
		{name: "hash in middle", path: "pages/c#sharp.pk", want: false},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, IsTemporaryFile(testCase.path))
		})
	}
}
