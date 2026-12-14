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

package sourceset_domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/sourceset/sourceset_domain"
)

func TestWatchRoots(t *testing.T) {
	t.Parallel()

	layout := fixtureLayout(true)
	layout.BaseDir = "/project"
	classifier := sourceset_domain.NewClassifier(layout)

	assert.Equal(t, []string{
		"/project/actions", "/project/cmd", "/project/components", "/project/e2e/pages",
		"/project/e2e/partials", "/project/emails", "/project/internal", "/project/lib",
		"/project/locales", "/project/pages", "/project/partials", "/project/pdfs", "/project/pkg",
		"/project/schemas",
	}, classifier.WatchRoots())
}

func TestWatchRoots_SkipsAnEmptySchemasDirectory(t *testing.T) {
	t.Parallel()

	layout := fixtureLayout(false)
	layout.BaseDir = "/project"
	layout.Schemas = ""
	classifier := sourceset_domain.NewClassifier(layout)

	assert.NotContains(t, classifier.WatchRoots(), "/project/schemas")
}

func TestWatchRoots_IgnoresDirectoriesOutsideTheProject(t *testing.T) {
	t.Parallel()

	layout := fixtureLayout(false)
	layout.BaseDir = "/project"
	layout.Assets = "/elsewhere/lib"
	layout.Pages = "/project/site/pages"
	layout.Partials = "../shared/partials"
	classifier := sourceset_domain.NewClassifier(layout)

	roots := classifier.WatchRoots()

	assert.Contains(t, roots, "/project/site/pages", "an absolute directory inside the project is kept")
	assert.NotContains(t, roots, "/elsewhere/lib")
	assert.NotContains(t, roots, "/shared/partials")
}
