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
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/piko/internal/sourceset/sourceset_dto"
)

const (
	fixtureModule = "example.org/site"
)

func fixtureLayout(e2e bool) sourceset_dto.Layout {
	return sourceset_dto.Layout{
		ModuleName: fixtureModule,
		Pages:      "pages",
		Partials:   "partials",
		Emails:     "emails",
		Pdfs:       "pdfs",
		Components: "components",
		Assets:     "lib",
		I18n:       "locales",
		Schemas:    "schemas",
		E2E:        sourceset_dto.E2ELayout{Dir: "e2e", Enabled: e2e},
	}
}

func fixtureFiles() map[string]string {
	return map[string]string{
		"pages/index.pk":         "",
		"pages/blog/post.pk":     "",
		"pages/!404.pk":          "",
		"pages/!500-599.pk":      "",
		"pages/!error.pk":        "",
		"pages/_draft.pk":        "",
		"pages/.#index.pk":       "",
		"pages/notes.txt":        "",
		"partials/card.pk":       "",
		"emails/welcome.pk":      "",
		"pdfs/invoice.PK":        "",
		"e2e/pages/test.pk":      "",
		"e2e/partials/helper.pk": "",
		"components/button.pkc":  "",
		"lib/deep/pages/odd.pk":  "",
	}
}

func ep(path string, mutate func(*annotator_dto.EntryPoint)) annotator_dto.EntryPoint {
	entryPoint := annotator_dto.EntryPoint{Path: fixtureModule + "/" + path}
	mutate(&entryPoint)
	return entryPoint
}

func page(e *annotator_dto.EntryPoint)    { e.IsPage, e.IsPublic = true, true }
func partial(*annotator_dto.EntryPoint)   {}
func email(e *annotator_dto.EntryPoint)   { e.IsEmail = true }
func pdf(e *annotator_dto.EntryPoint)     { e.IsPdf = true }
func e2ePage(e *annotator_dto.EntryPoint) { e.IsPage, e.IsPublic, e.IsE2EOnly = true, true, true }
func e2ePartial(e *annotator_dto.EntryPoint) {
	e.IsE2EOnly = true
}

func errorPage(status, minCode, maxCode int, catchAll bool) func(*annotator_dto.EntryPoint) {
	return func(e *annotator_dto.EntryPoint) {
		e.IsPublic, e.IsErrorPage = true, true
		e.ErrorStatusCode, e.ErrorStatusCodeMin, e.ErrorStatusCodeMax, e.IsCatchAllError = status, minCode, maxCode, catchAll
	}
}

func expectedEntryPoints(e2e bool) []annotator_dto.EntryPoint {
	expected := []annotator_dto.EntryPoint{
		ep("pages/!404.pk", errorPage(404, 0, 0, false)),
		ep("pages/!500-599.pk", errorPage(0, 500, 599, false)),
		ep("pages/!error.pk", errorPage(0, 0, 0, true)),
		ep("pages/_draft.pk", page),
		ep("pages/blog/post.pk", page),
		ep("pages/index.pk", page),
		ep("partials/card.pk", partial),
		ep("emails/welcome.pk", email),
		ep("pdfs/invoice.PK", pdf),
	}
	if e2e {
		expected = append(expected, ep("e2e/pages/test.pk", e2ePage), ep("e2e/partials/helper.pk", e2ePartial))
	}
	return expected
}

func TestDiscoveryAndClassifyAgree(t *testing.T) {
	t.Parallel()

	for _, e2e := range []bool{false, true} {
		classifier := sourceset_domain.NewClassifier(fixtureLayout(e2e))
		discoverer := sourceset_domain.NewDiscoverer(classifier, newMemoryTree(fixtureFiles()))

		build, err := discoverer.DiscoverForBuild(t.Context())
		require.NoError(t, err)
		assert.Equal(t, expectedEntryPoints(e2e), build, "build discovery, e2e=%v", e2e)

		dev, err := discoverer.DiscoverForDevServer(t.Context())
		require.NoError(t, err)
		assert.ElementsMatch(t, build, dev, "dev discovery finds the same entry points, e2e=%v", e2e)

		var classified []annotator_dto.EntryPoint
		for relPath := range fixtureFiles() {
			entryPoint, _, ok, err := classifier.Classify(relPath)
			require.NoError(t, err)
			if ok {
				classified = append(classified, entryPoint)
			}
		}
		assert.ElementsMatch(t, build, classified, "per-file classification agrees, e2e=%v", e2e)
	}
}

func TestClassifyKinds(t *testing.T) {
	t.Parallel()

	classifier := sourceset_domain.NewClassifier(fixtureLayout(true))
	for relPath, want := range map[string]sourceset_dto.SourceKind{
		"pages/index.pk":         sourceset_dto.KindPage,
		"partials/card.pk":       sourceset_dto.KindPartial,
		"emails/welcome.pk":      sourceset_dto.KindEmail,
		"pdfs/invoice.pk":        sourceset_dto.KindPdf,
		"e2e/pages/test.pk":      sourceset_dto.KindE2EPage,
		"e2e/partials/helper.pk": sourceset_dto.KindE2EPartial,
		"lib/deep/pages/odd.pk":  sourceset_dto.KindUnknown,
		"pagesx/index.pk":        sourceset_dto.KindUnknown,
	} {
		_, kind, ok, err := classifier.Classify(relPath)
		require.NoError(t, err)
		assert.Equal(t, want, kind, relPath)
		assert.Equal(t, want != sourceset_dto.KindUnknown, ok, relPath)
	}
}

func TestClassify_RefusesPathsOutsideTheProject(t *testing.T) {
	t.Parallel()

	classifier := sourceset_domain.NewClassifier(fixtureLayout(false))

	for _, relPath := range []string{"../pages/index.pk", "/pages/index.pk", "pages/../../pages/index.pk"} {
		_, _, ok, err := classifier.Classify(relPath)
		require.NoError(t, err, relPath)
		assert.False(t, ok, "%s must not become an entry point", relPath)
	}
	_, _, ok, err := classifier.Classify("pages/./nested/../index.pk")
	require.NoError(t, err)
	assert.True(t, ok, "a path that stays inside the project is cleaned and classified")
}
