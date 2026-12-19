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

package pagecontract_adapters

import (
	"fmt"
	"math"
	"testing"

	"piko.sh/periwinkle/wire"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

func mustEncodeManifest(tb testing.TB, manifest *pagecontract_dto.Manifest) []byte {
	tb.Helper()
	encoded, err := EncodeManifest(manifest)
	require.NoError(tb, err)
	return encoded
}

func sampleManifest() *pagecontract_dto.Manifest {
	return syntheticManifest(3)
}

func syntheticManifest(pageCount int) *pagecontract_dto.Manifest {
	manifest := &pagecontract_dto.Manifest{
		Pages:                    make(map[string]pagecontract_dto.ManifestPageEntry, pageCount),
		Partials:                 make(map[string]pagecontract_dto.ManifestPartialEntry),
		Emails:                   make(map[string]pagecontract_dto.ManifestEmailEntry),
		Pdfs:                     make(map[string]pagecontract_dto.ManifestPdfEntry),
		ErrorPages:               make(map[string]pagecontract_dto.ManifestErrorPageEntry),
		PartialScripts:           make(map[string]string),
		WebsiteConfigFingerprint: "sha256:5f0c",
	}
	for index := range pageCount {
		manifest.Pages[fmt.Sprintf("pages/section_%d/page_%d.pk", index%7, index)] = syntheticPage(index)
		if index%3 == 0 {
			partialName := fmt.Sprintf("partial_%d", index)
			manifest.Partials[fmt.Sprintf("partials/%s.pk", partialName)] = pagecontract_dto.ManifestPartialEntry{
				PackagePath:        fmt.Sprintf("example.com/site/dist/partials/%s", partialName),
				OriginalSourcePath: fmt.Sprintf("partials/%s.pk", partialName),
				PartialName:        partialName,
				PartialSrc:         fmt.Sprintf("partials/%s.pk", partialName),
				RoutePattern:       fmt.Sprintf("/_piko/partials/%s", partialName),
				StyleBlock:         ".partial{display:block}",
				JSArtefactID:       fmt.Sprintf("pk-js/partials/%s.js", partialName),
				IsE2EOnly:          index%6 == 0,
				HasPreview:         index%9 == 0,
			}
			manifest.PartialScripts[fmt.Sprintf("pk-js/partials/%s.js", partialName)] = partialName
		}
		if index%5 == 0 {
			emailName := fmt.Sprintf("emails/welcome_%d.pk", index)
			manifest.Emails[emailName] = pagecontract_dto.ManifestEmailEntry{
				PackagePath:         "example.com/site/dist/" + emailName,
				OriginalSourcePath:  emailName,
				StyleBlock:          "body{margin:0}",
				HasSupportedLocales: true,
				LocalTranslations:   syntheticTranslations(index),
				HasPreview:          true,
			}
			pdfName := fmt.Sprintf("pdfs/invoice_%d.pk", index)
			manifest.Pdfs[pdfName] = pagecontract_dto.ManifestPdfEntry{
				PackagePath:        "example.com/site/dist/" + pdfName,
				OriginalSourcePath: pdfName,
				StyleBlock:         "@page{size:A4}",
				LocalTranslations:  i18n_domain.Translations{"en-GB": nil},
			}
		}
	}
	manifest.ErrorPages["pages/!404.pk"] = pagecontract_dto.ManifestErrorPageEntry{
		PackagePath:        "example.com/site/dist/pages/not_found",
		OriginalSourcePath: "pages/!404.pk",
		ScopePath:          "/",
		StyleBlock:         ".error{colour:red}",
		JSArtefactIDs:      []string{"pk-js/pages/not_found.js"},
		CustomTags:         []string{"site-header"},
		StatusCode:         404,
	}
	manifest.ErrorPages["pages/docs/!5xx.pk"] = pagecontract_dto.ManifestErrorPageEntry{
		PackagePath:        "example.com/site/dist/pages/docs/server_error",
		OriginalSourcePath: "pages/docs/!5xx.pk",
		ScopePath:          "/docs/",
		StatusCodeMin:      500,
		StatusCodeMax:      599,
		IsE2EOnly:          true,
	}
	manifest.ErrorPages["pages/!error.pk"] = pagecontract_dto.ManifestErrorPageEntry{
		PackagePath:        "example.com/site/dist/pages/error",
		OriginalSourcePath: "pages/!error.pk",
		ScopePath:          "/",
		IsCatchAll:         true,
	}
	return manifest
}

func syntheticPage(index int) pagecontract_dto.ManifestPageEntry {
	return pagecontract_dto.ManifestPageEntry{
		RoutePatterns: map[string]string{
			"en-GB": fmt.Sprintf("/section-%d/page-%d", index%7, index),
			"fr-FR": fmt.Sprintf("/fr/rubrique-%d/page-%d", index%7, index),
		},
		LocalTranslations:        syntheticTranslations(index),
		CachePolicyFuncName:      funcNameWhen(index%2 == 0, "CachePolicy"),
		I18nStrategy:             "prefix_except_default",
		StyleBlock:               fmt.Sprintf(".page-%d{colour:#%06x}", index, index*2654435761%0xffffff),
		JSArtefactIDs:            []string{fmt.Sprintf("pk-js/pages/page_%d.js", index), "pk-js/shared/runtime.js"},
		PackagePath:              fmt.Sprintf("example.com/site/dist/pages/section_%d/page_%d", index%7, index),
		MiddlewareFuncName:       funcNameWhen(index%3 == 0, "Middleware"),
		SupportedLocalesFuncName: "SupportedLocales",
		AuthPolicyFuncName:       funcNameWhen(index%4 == 0, "AuthPolicy"),
		OriginalSourcePath:       fmt.Sprintf("pages/section_%d/page_%d.pk", index%7, index),
		AssetRefs: []pagecontract_dto.AssetRef{
			{Kind: "svg", Path: fmt.Sprintf("icons/icon_%d.svg", index%11)},
			{Kind: "img", Path: "images/hero.png"},
		},
		CustomTags:          []string{"site-header", "site-footer", fmt.Sprintf("widget-%d", index%4)},
		HasCachePolicy:      index%2 == 0,
		HasMiddleware:       index%3 == 0,
		HasSupportedLocales: true,
		HasAuthPolicy:       index%4 == 0,
		IsE2EOnly:           index%13 == 0,
		HasPreview:          index%5 == 0,
		UsesCaptcha:         index%17 == 0,
	}
}

func funcNameWhen(declared bool, name string) string {
	if !declared {
		return ""
	}
	return name
}

func syntheticTranslations(index int) i18n_domain.Translations {
	return i18n_domain.Translations{
		"en-GB": {
			"title":   fmt.Sprintf("Page %d", index),
			"summary": "Hello ${user.name}, you have one item|You have ${count} items",
			"unicode": "Größe 日本",
		},
		"fr-FR": {
			"title": fmt.Sprintf("Page %d en français", index),
		},
		"de-DE": nil,
	}
}

func TestEncodeManifest_RejectsNilManifest(t *testing.T) {
	t.Parallel()

	encoded, err := EncodeManifest(nil)

	require.ErrorIs(t, err, ErrNilManifest)
	assert.Nil(t, encoded)
}

func TestEncodeManifest_IsDeterministic(t *testing.T) {
	t.Parallel()

	first := mustEncodeManifest(t, syntheticManifest(50))
	for range 5 {
		assert.Equal(t, first, mustEncodeManifest(t, syntheticManifest(50)))
	}
}

func TestEncodeManifest_RejectsInvalidUTF8(t *testing.T) {
	t.Parallel()

	_, err := EncodeManifest(&pagecontract_dto.Manifest{WebsiteConfigFingerprint: "\xff\xfe"})

	require.Error(t, err)
}

func TestEncodeManifest_RejectsInvalidErrorPageStatus(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		entry pagecontract_dto.ManifestErrorPageEntry
	}{
		{name: "missing code", entry: pagecontract_dto.ManifestErrorPageEntry{}},
		{name: "code above 599", entry: pagecontract_dto.ManifestErrorPageEntry{StatusCode: math.MaxInt64}},
		{name: "range below 100", entry: pagecontract_dto.ManifestErrorPageEntry{StatusCodeMin: math.MinInt64, StatusCodeMax: 404}},
		{name: "reversed range", entry: pagecontract_dto.ManifestErrorPageEntry{StatusCodeMin: 500, StatusCodeMax: 400}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			manifest := &pagecontract_dto.Manifest{ErrorPages: map[string]pagecontract_dto.ManifestErrorPageEntry{"pages/!x.pk": testCase.entry}}
			_, err := EncodeManifest(manifest)
			require.ErrorIs(t, err, ErrInvalidErrorPageStatus)
		})
	}
}

func TestEncodeManifest_RejectsUnknownI18nStrategy(t *testing.T) {
	t.Parallel()

	manifest := &pagecontract_dto.Manifest{Pages: map[string]pagecontract_dto.ManifestPageEntry{"pages/a.pk": {I18nStrategy: "subdomain"}}}

	_, err := EncodeManifest(manifest)

	require.ErrorIs(t, err, ErrUnknownI18nStrategy)
}

func TestEncodeManifest_FailsWhenTheReaderLimitIsTooSmall(t *testing.T) {
	t.Cleanup(manifestDefault.Reset)
	encoded := mustEncodeManifest(t, sampleManifest())

	ConfigureFrameLimits(FrameLimits{MaxManifestBytes: 64})
	_, err := EncodeManifest(sampleManifest())
	require.ErrorIs(t, err, wire.ErrLimitExceeded)

	_, err = NewPeriwinkleManifestProviderFromBytes(encoded).Load(t.Context())
	require.ErrorIs(t, err, wire.ErrLimitExceeded, "the provider applies the same limit")
}

func TestEncodeManifest_RoundTripsEveryStatusForm(t *testing.T) {
	t.Parallel()

	manifest := sampleManifest()
	loaded, err := NewPeriwinkleManifestProviderFromBytes(mustEncodeManifest(t, manifest)).Load(t.Context())

	require.NoError(t, err)
	assert.Equal(t, manifest.ErrorPages, loaded.ErrorPages)
}

func TestEncodeManifest_RoundTripsPages(t *testing.T) {
	t.Parallel()

	manifest := sampleManifest()
	loaded, err := NewPeriwinkleManifestProviderFromBytes(mustEncodeManifest(t, manifest)).Load(t.Context())

	require.NoError(t, err)
	assert.Equal(t, manifest.Pages, loaded.Pages)
}

func TestConvertMapErr_ReturnsNilForEmptyInput(t *testing.T) {
	t.Parallel()

	converted, err := convertMapErr(map[string]int{}, func(value *int) (int, error) { return *value, nil })

	require.NoError(t, err)
	assert.Nil(t, converted)
}

func TestConvertMap_ReturnsNilForEmptyInput(t *testing.T) {
	t.Parallel()

	assert.Nil(t, convertMap(map[string]int{}, func(value *int) int { return *value }))
	assert.Equal(t, map[string]int{"a": 2}, convertMap(map[string]int{"a": 1}, func(value *int) int { return *value + 1 }))
}
