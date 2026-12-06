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

func TestIsRelevantAndIsCoreSource(t *testing.T) {
	t.Parallel()

	layout := fixtureLayout(true)
	layout.BaseDir = "/project"
	classifier := sourceset_domain.NewClassifier(layout)

	for relPath, want := range map[string]bool{
		"emails/welcome.pk":       true,
		"pdfs/invoice.pk":         true,
		"e2e/pages/test.pk":       true,
		"pages/index.pk":          true,
		"components/button.pkc":   true,
		"locales/en.json":         true,
		"lib/logo.svg":            true,
		"pkg/thing/thing.go":      true,
		"pkg/thing/thing_test.go": false,
		"pages/index.pk~":         false,
		"README.md":               false,
	} {
		assert.Equal(t, want, classifier.IsRelevant(relPath), relPath)
	}
	assert.True(t, classifier.IsRelevant("pages\\index.pk"), "either separator is accepted")
	assert.False(t, classifier.IsRelevant("../outside/pages/index.pk"), "a path that leaves the project is never relevant")
	assert.False(t, classifier.IsRelevant("pkg/thing/THING_TEST.go"), "test files of any case are not relevant")
	assert.True(t, classifier.IsCoreSource("emails/welcome.pk"))
	assert.False(t, classifier.IsCoreSource("lib/logo.svg"))
}

func TestTypeUniverseFilesAreRelevantCoreSources(t *testing.T) {
	t.Parallel()

	layout := fixtureLayout(true)
	layout.BaseDir = "/project"
	classifier := sourceset_domain.NewClassifier(layout)

	for relPath, want := range map[string]bool{
		"go.mod":                  true,
		"go.sum":                  true,
		"vendor/modules.txt":      true,
		"go.work":                 false,
		"lib/go.mod":              false,
		"vendor/example/x/go.mod": false,
	} {
		assert.Equal(t, want, sourceset_domain.IsTypeUniverseFile(relPath), relPath)
		assert.Equal(t, want, classifier.IsCoreSource(relPath), relPath)
	}
	assert.True(t, classifier.IsRelevant("go.sum"))
	assert.Equal(t, []string{"/project", "/project/vendor"}, classifier.ModuleWatchDirs())
}
