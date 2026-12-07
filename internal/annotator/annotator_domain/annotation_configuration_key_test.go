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

package annotator_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/component/component_dto"
	"piko.sh/piko/internal/config"
	esbuildconfig "piko.sh/piko/internal/esbuild/config"
)

type listingComponentRegistry struct {
	tags []string
}

func (r *listingComponentRegistry) IsRegistered(string) bool { return false }

func (r *listingComponentRegistry) All() []component_dto.ComponentDefinition {
	definitions := make([]component_dto.ComponentDefinition, 0, len(r.tags))
	for _, tag := range r.tags {
		definitions = append(definitions, component_dto.ComponentDefinition{TagName: tag})
	}
	return definitions
}

func configurationKeyService() *AnnotatorService {
	return &AnnotatorService{
		pathsConfig:           AnnotatorPathsConfig{PagesSourceDir: "pages", PartialsSourceDir: "partials"},
		assetsConfig:          config.AssetsConfig{},
		globalTranslationKeys: map[string]struct{}{"home.title": {}, "home.body": {}},
		cssProcessor:          NewCSSProcessor(esbuildconfig.LoaderLocalCSS, &esbuildconfig.Options{MinifyWhitespace: true}, nil),
		componentRegistry:     &listingComponentRegistry{tags: []string{"my-card", "My-Badge"}},
	}
}

func TestAnnotationConfigurationKey_ChangesWithEveryInput(t *testing.T) {
	t.Parallel()
	base, known := configurationKeyService().AnnotationConfigurationKey(t.Context())
	require.True(t, known)

	again, _ := configurationKeyService().AnnotationConfigurationKey(t.Context())
	assert.Equal(t, base, again, "the same configuration gives the same key")

	for _, testCase := range []struct {
		change func(*AnnotatorService)
		name   string
	}{
		{name: "paths", change: func(s *AnnotatorService) { s.pathsConfig.PagesSourceDir = "views" }},
		{name: "assets", change: func(s *AnnotatorService) { s.assetsConfig.Image.Screens = map[string]int{"sm": 640} }},
		{name: "translation keys", change: func(s *AnnotatorService) { s.globalTranslationKeys["home.footer"] = struct{}{} }},
		{name: "CSS settings", change: func(s *AnnotatorService) {
			s.cssProcessor = NewCSSProcessor(esbuildconfig.LoaderLocalCSS, &esbuildconfig.Options{MinifySyntax: true}, nil)
		}},
		{name: "in-memory mode", change: func(s *AnnotatorService) { s.inMemoryMode = true }},
		{name: "registered tags", change: func(s *AnnotatorService) {
			s.componentRegistry = &listingComponentRegistry{tags: []string{"my-card"}}
		}},
		{name: "no registry", change: func(s *AnnotatorService) { s.componentRegistry = nil }},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			service := configurationKeyService()
			testCase.change(service)

			key, known := service.AnnotationConfigurationKey(t.Context())

			require.True(t, known)
			assert.NotEqual(t, base, key)
		})
	}
}

func TestAnnotationConfigurationKey_IgnoresTagCaseAndOrder(t *testing.T) {
	t.Parallel()
	service := configurationKeyService()
	reordered := configurationKeyService()
	reordered.componentRegistry = &listingComponentRegistry{tags: []string{"my-badge", "MY-CARD"}}

	first, _ := service.AnnotationConfigurationKey(t.Context())
	second, _ := reordered.AnnotationConfigurationKey(t.Context())

	assert.Equal(t, first, second)
}

func TestAnnotationSeamKey_DeterministicAndSensitiveToInputs(t *testing.T) {
	t.Parallel()

	base := AnnotationSeamKey("cfg-1", "fp-aaa", false)
	again := AnnotationSeamKey("cfg-1", "fp-aaa", false)
	assert.Equal(t, base, again)
	assert.Len(t, base, 32, "seam key must be a 128-bit hex digest")

	assert.NotEqual(t, base, AnnotationSeamKey("cfg-2", "fp-aaa", false), "base key change must alter seam key")
	assert.NotEqual(t, base, AnnotationSeamKey("cfg-1", "fp-bbb", false), "closure fingerprint change must alter seam key")
	assert.NotEqual(t, base, AnnotationSeamKey("cfg-1", "fp-aaa", true), "ClientRuntimeActive toggle must alter seam key")
}
