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
	"context"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/seo/seo_dto"
)

var (
	_ CollectionEmitterPort = disabledCollectionEmitter{}

	_ SearchIndexEmitterPort = disabledSearchIndexEmitter{}

	_ I18nEmitterPort = disabledI18nEmitter{}

	_ PKJSEmitterPort = disabledPKJSEmitter{}

	_ SEOServicePort = disabledSEOService{}

	_ SEOViewTranslatorPort = disabledSEOViewTranslator{}
)

// disabledCollectionEmitter generates no collection packages.
type disabledCollectionEmitter struct{}

// disabledSearchIndexEmitter generates no search indexes.
type disabledSearchIndexEmitter struct{}

// disabledI18nEmitter generates no i18n binary.
type disabledI18nEmitter struct{}

// disabledPKJSEmitter compiles no client scripts.
type disabledPKJSEmitter struct{}

// disabledSEOService generates no SEO artefacts.
type disabledSEOService struct{}

// disabledSEOViewTranslator builds an empty SEO project view.
type disabledSEOViewTranslator struct{}

// DisabledCollectionEmitter supplies an emitter for builds without static collections.
//
// Returns CollectionEmitterPort which emits nothing.
func DisabledCollectionEmitter() CollectionEmitterPort {
	return disabledCollectionEmitter{}
}

// DisabledSearchIndexEmitter supplies an emitter for builds without search indexes.
//
// Returns SearchIndexEmitterPort which emits nothing.
func DisabledSearchIndexEmitter() SearchIndexEmitterPort {
	return disabledSearchIndexEmitter{}
}

// DisabledI18nEmitter supplies an emitter for builds without a translation binary.
//
// Returns I18nEmitterPort which emits nothing.
func DisabledI18nEmitter() I18nEmitterPort {
	return disabledI18nEmitter{}
}

// DisabledPKJSEmitter supplies an emitter for builds without client scripts.
//
// Returns PKJSEmitterPort which compiles nothing.
func DisabledPKJSEmitter() PKJSEmitterPort {
	return disabledPKJSEmitter{}
}

// DisabledSEOService supplies a service for builds without sitemap.xml or robots.txt.
//
// Returns SEOServicePort which generates nothing.
func DisabledSEOService() SEOServicePort {
	return disabledSEOService{}
}

// DisabledSEOViewTranslator returns the view translator paired with DisabledSEOService.
//
// Returns SEOViewTranslatorPort which builds an empty view.
func DisabledSEOViewTranslator() SEOViewTranslatorPort {
	return disabledSEOViewTranslator{}
}

// EmitCollection generates nothing.
//
// Returns EmittedCollection which has no package path.
// Returns error which is always nil.
func (disabledCollectionEmitter) EmitCollection(_ context.Context, _ string, _ []collection_dto.ContentItem) (EmittedCollection, error) {
	return EmittedCollection{}, nil
}

// EmitSearchIndex generates nothing.
//
// Returns []StagedFile which is nil.
// Returns error which is always nil.
func (disabledSearchIndexEmitter) EmitSearchIndex(_ context.Context, _ string, _ []collection_dto.ContentItem, _ []string) ([]StagedFile, error) {
	return nil, nil
}

// EmitI18n generates nothing.
//
// Returns []byte which is nil, so nothing is staged.
// Returns error which is always nil.
func (disabledI18nEmitter) EmitI18n(context.Context) ([]byte, error) {
	return nil, nil
}

// CompileJS compiles nothing.
//
// Returns CompiledScript which has no script ID.
// Returns error which is always nil.
func (disabledPKJSEmitter) CompileJS(_ context.Context, _ string, _ string, _ generator_dto.ClientScriptTarget, _ string) (CompiledScript, error) {
	return CompiledScript{}, nil
}

// GenerateArtefacts generates nothing.
//
// Returns error which is always nil.
func (disabledSEOService) GenerateArtefacts(_ context.Context, _ *seo_dto.ProjectView) error {
	return nil
}

// Translate builds an empty view.
//
// Returns *seo_dto.ProjectView which has no components.
func (disabledSEOViewTranslator) Translate(_ *annotator_dto.ProjectAnnotationResult) *seo_dto.ProjectView {
	return &seo_dto.ProjectView{}
}
