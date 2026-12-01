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
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/i18n/i18n_domain"
)

func localisedPageArtefact(hasSupportedLocales bool) []*EmittedComponent {
	return []*EmittedComponent{
		{
			Component: &annotator_dto.VirtualComponent{
				IsPage:                 true,
				IsPublic:               true,
				HashedName:             "about_hash",
				CanonicalGoPackagePath: "example.com/pages/about",
				Source: &annotator_dto.ParsedComponent{
					SourcePath:    "/project/pages/about.pk",
					ComponentType: "page",
					Script:        &annotator_dto.ParsedScript{HasSupportedLocales: hasSupportedLocales},
				},
			},
			Result: &annotator_dto.AnnotationResult{},
			GeneratedArtefact: generator_dto.GeneratedArtefact{
				SuggestedPath: "/output/pages/about.go",
			},
		},
	}
}

func TestManifestBuilder_RoutePatternsFollowTheWebsiteConfigValue(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		wantPatterns        map[string]string
		name                string
		wantStrategy        string
		i18nConfig          config.I18nConfig
		hasSupportedLocales bool
	}{
		{
			name:                "no locales disables localisation",
			i18nConfig:          config.I18nConfig{},
			hasSupportedLocales: true,
			wantPatterns:        map[string]string{"de": "/about"},
			wantStrategy:        i18n_domain.StrategyDisabled,
		},
		{
			name:                "prefix strategy prefixes every locale",
			i18nConfig:          config.I18nConfig{DefaultLocale: "en", Strategy: i18n_domain.StrategyPrefix, Locales: []string{"en", "fr"}},
			hasSupportedLocales: true,
			wantPatterns:        map[string]string{"en": "/en/about", "fr": "/fr/about"},
			wantStrategy:        i18n_domain.StrategyPrefix,
		},
		{
			name:                "prefix except default leaves the default locale bare",
			i18nConfig:          config.I18nConfig{DefaultLocale: "en", Strategy: i18n_domain.StrategyPrefixExceptDefault, Locales: []string{"en", "fr"}},
			hasSupportedLocales: true,
			wantPatterns:        map[string]string{"en": "/about", "fr": "/fr/about"},
			wantStrategy:        i18n_domain.StrategyPrefixExceptDefault,
		},
		{
			name:                "empty strategy means query only",
			i18nConfig:          config.I18nConfig{DefaultLocale: "en", Locales: []string{"en", "fr"}},
			hasSupportedLocales: true,
			wantPatterns:        map[string]string{"en": "/about", "fr": "/about"},
			wantStrategy:        i18n_domain.StrategyQueryOnly,
		},
		{
			name:                "a page without SupportedLocales keeps the configured default locale only",
			i18nConfig:          config.I18nConfig{DefaultLocale: "fr", Strategy: i18n_domain.StrategyPrefix, Locales: []string{"en", "fr"}},
			hasSupportedLocales: false,
			wantPatterns:        map[string]string{"fr": "/about"},
			wantStrategy:        i18n_domain.StrategyDisabled,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			builder := NewManifestBuilder(GeneratorPathsConfig{PagesSourceDir: "pages"}, "de", "/project",
				config.WebsiteConfig{I18n: tc.i18nConfig})

			manifest, err := builder.Build(localisedPageArtefact(tc.hasSupportedLocales))

			require.NoError(t, err)
			page := manifest.Pages["pages/about.pk"]
			assert.Equal(t, tc.wantPatterns, page.RoutePatterns)
			assert.Equal(t, tc.wantStrategy, page.I18nStrategy)
		})
	}
}

func TestManifestBuilder_InvalidWebsiteConfigFailsTheBuild(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		wantCause  error
		name       string
		i18nConfig config.I18nConfig
	}{
		{
			name:       "unsafe locale code",
			i18nConfig: config.I18nConfig{Strategy: i18n_domain.StrategyPrefix, Locales: []string{"en", "fr/../x"}},
			wantCause:  i18n_domain.ErrInvalidLocaleCode,
		},
		{
			name:       "unknown strategy",
			i18nConfig: config.I18nConfig{Strategy: "subdomain", Locales: []string{"en", "fr"}},
			wantCause:  i18n_domain.ErrInvalidRouteStrategy,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			builder := NewManifestBuilder(GeneratorPathsConfig{PagesSourceDir: "pages"}, "en", "/project",
				config.WebsiteConfig{I18n: tc.i18nConfig})

			manifest, err := builder.Build(localisedPageArtefact(true))

			require.ErrorIs(t, err, ErrInvalidWebsiteConfig)
			require.ErrorIs(t, err, tc.wantCause)
			assert.Nil(t, manifest)
		})
	}
}
