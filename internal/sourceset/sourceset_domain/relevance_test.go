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

func TestSchemaFilesAreRelevantCoreSources(t *testing.T) {
	t.Parallel()

	layout := fixtureLayout(false)
	layout.BaseDir = "/project"
	classifier := sourceset_domain.NewClassifier(layout)

	testCases := []struct {
		relPath string
		want    bool
	}{
		{relPath: "schemas/order.pwk", want: true},
		{relPath: "schemas/billing/invoice/v1_invoice.pwk", want: true},
		{relPath: "schemas\\billing\\invoice.pwk", want: true},
		{relPath: "schemas/ORDER.PWK", want: false},
		{relPath: "schemas/billing/.periwinkle-snapshot.pwk", want: false},
		{relPath: "schemas/billing/.piko-schema-options", want: false},
		{relPath: "schemas/_draft.pwk", want: false},
		{relPath: "schemas/_old/order.pwk", want: true},
		{relPath: "schemas/_shared/money.pwk", want: true},
		{relPath: "schemas/_shared/_draft.pwk", want: false},
		{relPath: "schemas/.git/order.pwk", want: false},
		{relPath: "schemas/testdata/order.pwk", want: false},
		{relPath: "schemas/billing/testdata/order.pwk", want: false},
		{relPath: "schemas/order.pwk~", want: false},
		{relPath: "schemas/.#order.pwk", want: false},
		{relPath: "pages/order.pwk", want: false},
		{relPath: "order.pwk", want: false},
		{relPath: "schemas/notes.txt", want: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.relPath, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, classifier.IsSchemaSource(testCase.relPath), "IsSchemaSource")
			assert.Equal(t, testCase.want, classifier.IsRelevant(testCase.relPath), "IsRelevant")
			assert.Equal(t, testCase.want, classifier.IsCoreSource(testCase.relPath), "IsCoreSource")
		})
	}
}

func TestIsSchemaSource_RejectsPathsOutsideTheProject(t *testing.T) {
	t.Parallel()

	layout := fixtureLayout(false)
	layout.BaseDir = "/project"
	classifier := sourceset_domain.NewClassifier(layout)

	assert.False(t, classifier.IsSchemaSource("../schemas/order.pwk"))
	assert.True(t, classifier.IsRelevant("schemas/order/order.go"), "generated Go next to a schema is a Go source")
}

func TestSchemaFilesAreIgnoredWithoutASchemasDirectory(t *testing.T) {
	t.Parallel()

	layout := fixtureLayout(false)
	layout.BaseDir = "/project"
	layout.Schemas = ""
	classifier := sourceset_domain.NewClassifier(layout)

	assert.False(t, classifier.IsSchemaSource("schemas/order.pwk"))
	assert.False(t, classifier.IsRelevant("schemas/order.pwk"))
}

func TestSchemaPackageKey(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		schemas string
		relPath string
		want    string
	}{
		{schemas: "schemas", relPath: "schemas/order.pwk", want: "schemas/order"},
		{schemas: "schemas", relPath: "schemas\\billing\\invoice.pwk", want: "schemas/billing"},
		{schemas: "./schemas/", relPath: "schemas/order.pwk", want: "schemas/order"},
		{schemas: "/project/schemas", relPath: "schemas/order.pwk", want: "schemas/order"},
		{schemas: "/project/schemas", relPath: "schemas/billing/v1_invoice.pwk", want: "schemas/billing"},
		{schemas: "schemas", relPath: "pages/order.pwk", want: "pages/order.pwk"},
		{schemas: "schemas", relPath: "schemas\\_shared\\money.pwk", want: "schemas/_shared/money.pwk"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.schemas+"/"+testCase.relPath, func(t *testing.T) {
			t.Parallel()
			layout := fixtureLayout(false)
			layout.BaseDir = "/project"
			layout.Schemas = testCase.schemas
			classifier := sourceset_domain.NewClassifier(layout)

			assert.Equal(t, testCase.want, classifier.SchemaPackageKey(testCase.relPath))
		})
	}
}
