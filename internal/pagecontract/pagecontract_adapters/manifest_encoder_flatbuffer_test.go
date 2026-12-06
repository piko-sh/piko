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
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	gen_fb "piko.sh/piko/internal/pagecontract/pagecontract_schema/pagecontract_schema_gen"
)

func TestPackManifest(t *testing.T) {
	builder := flatbuffers.NewBuilder(initialBuilderSize)

	manifest := &pagecontract_dto.Manifest{
		Pages: map[string]pagecontract_dto.ManifestPageEntry{
			"pages/test.pk": {
				PackagePath:        "test.com/pages/test",
				OriginalSourcePath: "pages/test.pk",
			},
		},
		Partials: map[string]pagecontract_dto.ManifestPartialEntry{},
		Emails:   map[string]pagecontract_dto.ManifestEmailEntry{},
	}

	rootOffset := packManifest(builder, manifest)
	assert.NotZero(t, rootOffset, "packManifest returned zero offset")

	builder.Finish(rootOffset)
	data := builder.FinishedBytes()

	fbManifest := gen_fb.GetRootAsManifestFB(data, 0)
	require.NotNil(t, fbManifest, "Failed to parse packed manifest")

	assert.Equal(t, 1, fbManifest.PagesLength(), "Expected 1 page, got %d", fbManifest.PagesLength())
}

func TestPackPageEntry(t *testing.T) {
	builder := flatbuffers.NewBuilder(initialBuilderSize)

	entry := &pagecontract_dto.ManifestPageEntry{
		PackagePath:        "test.com/pages/test",
		OriginalSourcePath: "pages/test.pk",
		RoutePatterns: map[string]string{
			"en": "/test",
			"fr": "/essai",
		},
		I18nStrategy:             "prefix",
		StyleBlock:               ".test { color: blue; }",
		AssetRefs:                []pagecontract_dto.AssetRef{{Kind: "image", Path: "/test.svg"}},
		CustomTags:               []string{"custom-tag"},
		HasCachePolicy:           true,
		CachePolicyFuncName:      "CachePolicy",
		HasMiddleware:            false,
		HasSupportedLocales:      true,
		SupportedLocalesFuncName: "SupportedLocales",
		LocalTranslations: i18n_domain.Translations{
			"en": {"key": "value"},
		},
	}

	offset := packPageEntry(builder, entry)
	assert.NotZero(t, offset, "packPageEntry returned zero offset")

	builder2 := flatbuffers.NewBuilder(initialBuilderSize)
	entryOffset := packPageEntry(builder2, entry)
	keyOffset := builder2.CreateString("test_key")

	gen_fb.PageEntryMapItemFBStart(builder2)
	gen_fb.PageEntryMapItemFBAddKey(builder2, keyOffset)
	gen_fb.PageEntryMapItemFBAddValue(builder2, entryOffset)
	itemOffset := gen_fb.PageEntryMapItemFBEnd(builder2)

	assert.NotZero(t, itemOffset, "Failed to create page entry map item")
}

func TestPackPartialEntry(t *testing.T) {
	builder := flatbuffers.NewBuilder(initialBuilderSize)

	entry := &pagecontract_dto.ManifestPartialEntry{
		PackagePath:        "test.com/partials/card",
		OriginalSourcePath: "partials/card.pk",
		PartialName:        "partials-card",
		PartialSrc:         "/_piko/partial/partials-card",
		RoutePattern:       "/_piko/partial/partials-card",
		StyleBlock:         ".card { display: block; }",
	}

	offset := packPartialEntry(builder, entry)
	assert.NotZero(t, offset, "packPartialEntry returned zero offset")
}

func TestPackEmailEntry(t *testing.T) {
	builder := flatbuffers.NewBuilder(initialBuilderSize)

	entry := &pagecontract_dto.ManifestEmailEntry{
		PackagePath:         "test.com/emails/welcome",
		OriginalSourcePath:  "emails/welcome.pk",
		StyleBlock:          "body { font-family: sans-serif; }",
		HasSupportedLocales: true,
		LocalTranslations: i18n_domain.Translations{
			"en": {"subject": "Welcome"},
			"fr": {"subject": "Bienvenue"},
		},
	}

	offset := packEmailEntry(builder, entry)
	assert.NotZero(t, offset, "packEmailEntry returned zero offset")
}

func TestPackErrorPageEntry(t *testing.T) {
	builder := flatbuffers.NewBuilder(initialBuilderSize)

	entry := &pagecontract_dto.ManifestErrorPageEntry{
		PackagePath:        "test.com/dist/partials/pages_404_abc123",
		OriginalSourcePath: "pages/!404.pk",
		ScopePath:          "/",
		StyleBlock:         ".error { color: red; }",
		JSArtefactIDs:      []string{"pk-js/pages/error.js"},
		CustomTags:         []string{"error-display"},
		StatusCode:         404,
		IsCatchAll:         false,
		IsE2EOnly:          false,
	}

	offset := packErrorPageEntry(builder, entry)
	assert.NotZero(t, offset, "packErrorPageEntry returned zero offset")
}

func TestPackAssetRef(t *testing.T) {
	builder := flatbuffers.NewBuilder(initialBuilderSize)

	ref := pagecontract_dto.AssetRef{
		Kind: "image",
		Path: "/assets/logo.svg",
	}

	offset := packAssetRef(builder, ref)
	assert.NotZero(t, offset, "packAssetRef returned zero offset")
}

func TestPackRoutePatterns(t *testing.T) {
	tests := []struct {
		patterns map[string]string
		name     string
		wantZero bool
	}{
		{
			name:     "empty patterns",
			patterns: map[string]string{},
			wantZero: true,
		},
		{
			name:     "nil patterns",
			patterns: nil,
			wantZero: true,
		},
		{
			name: "single pattern",
			patterns: map[string]string{
				"en": "/test",
			},
			wantZero: false,
		},
		{
			name: "multiple patterns",
			patterns: map[string]string{
				"en": "/test",
				"fr": "/essai",
				"de": "/prüfung",
			},
			wantZero: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			builder := flatbuffers.NewBuilder(initialBuilderSize)
			offset := packRoutePatterns(builder, tt.patterns)

			assert.False(t, tt.wantZero && offset != 0, "Expected zero offset for empty/nil patterns")
			assert.False(t, !tt.wantZero && offset == 0, "Expected non-zero offset for valid patterns")
		})
	}
}

func TestPackLocaleTranslations(t *testing.T) {
	tests := []struct {
		translations i18n_domain.Translations
		name         string
		wantZero     bool
	}{
		{
			name:         "empty translations",
			translations: i18n_domain.Translations{},
			wantZero:     true,
		},
		{
			name:         "nil translations",
			translations: nil,
			wantZero:     true,
		},
		{
			name: "single locale",
			translations: i18n_domain.Translations{
				"en": {"greeting": "Hello"},
			},
			wantZero: false,
		},
		{
			name: "multiple locales",
			translations: i18n_domain.Translations{
				"en": {"greeting": "Hello", "farewell": "Goodbye"},
				"fr": {"greeting": "Bonjour", "farewell": "Au revoir"},
			},
			wantZero: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			builder := flatbuffers.NewBuilder(initialBuilderSize)
			offset := packLocaleTranslations(builder, tt.translations)

			assert.False(t, tt.wantZero && offset != 0, "Expected zero offset for empty/nil translations")
			assert.False(t, !tt.wantZero && offset == 0, "Expected non-zero offset for valid translations")
		})
	}
}

func TestPackStringSlice(t *testing.T) {
	tests := []struct {
		name     string
		slice    []string
		wantZero bool
	}{
		{
			name:     "empty slice",
			slice:    []string{},
			wantZero: true,
		},
		{
			name:     "nil slice",
			slice:    nil,
			wantZero: true,
		},
		{
			name:     "single item",
			slice:    []string{"item1"},
			wantZero: false,
		},
		{
			name:     "multiple items",
			slice:    []string{"item1", "item2", "item3"},
			wantZero: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			builder := flatbuffers.NewBuilder(initialBuilderSize)
			offset := packStringSlice(builder, tt.slice)

			assert.False(t, tt.wantZero && offset != 0, "Expected zero offset for empty/nil slice")
			assert.False(t, !tt.wantZero && offset == 0, "Expected non-zero offset for valid slice")
		})
	}
}

func TestPackSlice(t *testing.T) {
	tests := []struct {
		name     string
		refs     []pagecontract_dto.AssetRef
		wantZero bool
	}{
		{
			name:     "empty slice",
			refs:     []pagecontract_dto.AssetRef{},
			wantZero: true,
		},
		{
			name:     "nil slice",
			refs:     nil,
			wantZero: true,
		},
		{
			name: "single item",
			refs: []pagecontract_dto.AssetRef{
				{Kind: "image", Path: "/test.svg"},
			},
			wantZero: false,
		},
		{
			name: "multiple items",
			refs: []pagecontract_dto.AssetRef{
				{Kind: "image", Path: "/test1.svg"},
				{Kind: "script", Path: "/test2.js"},
			},
			wantZero: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			builder := flatbuffers.NewBuilder(initialBuilderSize)
			offset := packSlice(builder, tt.refs, packAssetRef)

			assert.False(t, tt.wantZero && offset != 0, "Expected zero offset for empty/nil slice")
			assert.False(t, !tt.wantZero && offset == 0, "Expected non-zero offset for valid slice")
		})
	}
}

func TestPackMap(t *testing.T) {
	tests := []struct {
		m        map[string]string
		name     string
		wantZero bool
	}{
		{
			name:     "empty map",
			m:        map[string]string{},
			wantZero: true,
		},
		{
			name:     "nil map",
			m:        nil,
			wantZero: true,
		},
		{
			name: "single entry",
			m: map[string]string{
				"key1": "value1",
			},
			wantZero: false,
		},
		{
			name: "multiple entries",
			m: map[string]string{
				"key1": "value1",
				"key2": "value2",
			},
			wantZero: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			builder := flatbuffers.NewBuilder(initialBuilderSize)

			packer := func(b *flatbuffers.Builder, k, v string) flatbuffers.UOffsetT {
				keyOff := b.CreateString(k)
				valOff := b.CreateString(v)
				gen_fb.RoutePatternMapItemFBStart(b)
				gen_fb.RoutePatternMapItemFBAddLocale(b, keyOff)
				gen_fb.RoutePatternMapItemFBAddPattern(b, valOff)
				return gen_fb.RoutePatternMapItemFBEnd(b)
			}

			offset := packMap(builder, tt.m, packer)

			assert.False(t, tt.wantZero && offset != 0, "Expected zero offset for empty/nil map")
			assert.False(t, !tt.wantZero && offset == 0, "Expected non-zero offset for valid map")
		})
	}
}

func TestDeterministicOutput(t *testing.T) {
	manifest := &pagecontract_dto.Manifest{
		Pages: map[string]pagecontract_dto.ManifestPageEntry{
			"pages/a.pk": {
				PackagePath:        "test.com/pages/a",
				OriginalSourcePath: "pages/a.pk",
			},
			"pages/b.pk": {
				PackagePath:        "test.com/pages/b",
				OriginalSourcePath: "pages/b.pk",
			},
			"pages/c.pk": {
				PackagePath:        "test.com/pages/c",
				OriginalSourcePath: "pages/c.pk",
			},
		},
		Partials: map[string]pagecontract_dto.ManifestPartialEntry{},
		Emails:   map[string]pagecontract_dto.ManifestEmailEntry{},
	}

	builder1 := flatbuffers.NewBuilder(initialBuilderSize)
	root1 := packManifest(builder1, manifest)
	builder1.Finish(root1)
	bytes1 := builder1.FinishedBytes()

	builder2 := flatbuffers.NewBuilder(initialBuilderSize)
	root2 := packManifest(builder2, manifest)
	builder2.Finish(root2)
	bytes2 := builder2.FinishedBytes()

	assert.Equal(t, len(bytes1), len(bytes2), "Output lengths differ: %d vs %d", len(bytes1), len(bytes2))

	fb1 := gen_fb.GetRootAsManifestFB(bytes1, 0)
	fb2 := gen_fb.GetRootAsManifestFB(bytes2, 0)

	assert.Equal(t, fb1.PagesLength(), fb2.PagesLength(),
		"Page counts differ: %d vs %d", fb1.PagesLength(), fb2.PagesLength())
}
