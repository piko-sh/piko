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
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/seo/seo_dto"
	"piko.sh/safedisk"
)

type mockCoordinator struct {
	LastResultOrBuildFunc func(ctx context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error)
}

func (m *mockCoordinator) LastResultOrBuild(ctx context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
	if m.LastResultOrBuildFunc != nil {
		return m.LastResultOrBuildFunc(ctx, request)
	}
	return nil, nil
}

type mockCodeEmitterFactory struct {
	NewEmitterFunc func() CodeEmitterPort
}

func (m *mockCodeEmitterFactory) NewEmitter() CodeEmitterPort {
	if m.NewEmitterFunc != nil {
		return m.NewEmitterFunc()
	}
	return &mockCodeEmitter{}
}

type mockCodeEmitter struct {
	EmitCodeFunc func(ctx context.Context, annotationResult *annotator_dto.AnnotationResult, request generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error)
	Stats        generator_dto.EmissionStats
}

func (m *mockCodeEmitter) EmitCode(ctx context.Context, annotationResult *annotator_dto.AnnotationResult, _ *midend_dto.CompileResult, request generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
	if m.EmitCodeFunc != nil {
		return m.EmitCodeFunc(ctx, annotationResult, request)
	}
	return []byte("package gen"), nil, nil
}

func (m *mockCodeEmitter) EmissionStats() generator_dto.EmissionStats {
	return m.Stats
}

type mockRegisterEmitter struct {
	EmitFunc     func(ctx context.Context, outputPath string, allPackagePaths []string) error
	GenerateFunc func(ctx context.Context, allPackagePaths []string) ([]byte, error)
}

func (m *mockRegisterEmitter) Emit(ctx context.Context, outputPath string, allPackagePaths []string) error {
	if m.EmitFunc != nil {
		return m.EmitFunc(ctx, outputPath, allPackagePaths)
	}
	return nil
}

func (m *mockRegisterEmitter) Generate(ctx context.Context, allPackagePaths []string) ([]byte, error) {
	if m.GenerateFunc != nil {
		return m.GenerateFunc(ctx, allPackagePaths)
	}
	return []byte("package dist"), nil
}

type mockCollectionEmitter struct {
	EmitCollectionFunc func(ctx context.Context, collectionName string, items []collection_dto.ContentItem) (EmittedCollection, error)
}

func (m *mockCollectionEmitter) EmitCollection(ctx context.Context, collectionName string, items []collection_dto.ContentItem) (EmittedCollection, error) {
	if m.EmitCollectionFunc != nil {
		return m.EmitCollectionFunc(ctx, collectionName, items)
	}
	return EmittedCollection{
		PackagePath: "test.module/dist/collections/" + collectionName,
		Files:       []StagedFile{{Path: "dist/collections/" + collectionName + "/data.bin", Content: []byte(collectionName)}},
	}, nil
}

type mockSearchIndexEmitter struct {
	EmitSearchIndexFunc func(ctx context.Context, collectionName string, items []collection_dto.ContentItem, modes []string) ([]StagedFile, error)
}

func (m *mockSearchIndexEmitter) EmitSearchIndex(ctx context.Context, collectionName string, items []collection_dto.ContentItem, modes []string) ([]StagedFile, error) {
	if m.EmitSearchIndexFunc != nil {
		return m.EmitSearchIndexFunc(ctx, collectionName, items, modes)
	}
	return nil, nil
}

type mockPKJSEmitter struct {
	CompileJSFunc func(ctx context.Context, source string, pagePath string, target generator_dto.ClientScriptTarget, moduleName string) (CompiledScript, error)
}

func (m *mockPKJSEmitter) CompileJS(ctx context.Context, source string, pagePath string, target generator_dto.ClientScriptTarget, moduleName string) (CompiledScript, error) {
	if m.CompileJSFunc != nil {
		return m.CompileJSFunc(ctx, source, pagePath, target, moduleName)
	}
	return CompiledScript{ID: "pk-js/" + pagePath + ".js", Code: []byte(source)}, nil
}

type mockI18nEmitter struct {
	EmitI18nFunc func(ctx context.Context) ([]byte, error)
}

func (m *mockI18nEmitter) EmitI18n(ctx context.Context) ([]byte, error) {
	if m.EmitI18nFunc != nil {
		return m.EmitI18nFunc(ctx)
	}
	return nil, nil
}

type mockActionGenerator struct {
	GenerateActionsFunc func(ctx context.Context, manifest *annotator_dto.ActionManifest, moduleName string) (GeneratedActions, error)
}

func (m *mockActionGenerator) GenerateActions(ctx context.Context, manifest *annotator_dto.ActionManifest, moduleName string) (GeneratedActions, error) {
	if m.GenerateActionsFunc != nil {
		return m.GenerateActionsFunc(ctx, manifest, moduleName)
	}
	return GeneratedActions{}, nil
}

type mockSEOService struct {
	GenerateArtefactsFunc func(ctx context.Context, view *seo_dto.ProjectView) error
}

func (m *mockSEOService) GenerateArtefacts(ctx context.Context, view *seo_dto.ProjectView) error {
	if m.GenerateArtefactsFunc != nil {
		return m.GenerateArtefactsFunc(ctx, view)
	}
	return nil
}

type mockSEOViewTranslator struct {
	TranslateFunc func(result *annotator_dto.ProjectAnnotationResult) *seo_dto.ProjectView
}

func (m *mockSEOViewTranslator) Translate(result *annotator_dto.ProjectAnnotationResult) *seo_dto.ProjectView {
	if m.TranslateFunc != nil {
		return m.TranslateFunc(result)
	}
	return &seo_dto.ProjectView{}
}

type fakeGeneratedFiles struct {
	err   error
	files []string
}

func (f fakeGeneratedFiles) ListFiles(string) ([]string, error) {
	return f.files, f.err
}

func newPrerenderingStaticRenderer() *midend_domain.MockStaticRenderer {
	return &midend_domain.MockStaticRenderer{
		RenderStaticNodeFunc: func(context.Context, *ast_domain.TemplateNode, render_dto.StaticRenderOptions) ([]byte, error) {
			return []byte("<prerendered>"), nil
		},
		IsEnabledFunc: func() bool { return true },
	}
}

func newTestService(opts ...func(*generatorService)) *generatorService {
	resolver := &resolver_domain.MockResolver{
		GetModuleNameFunc: func() string { return "test.module" },
		GetBaseDirFunc:    func() string { return "/test" },
	}
	s := &generatorService{
		baseDir:            "/test",
		generatedFiles:     fakeGeneratedFiles{},
		coordinator:        &mockCoordinator{},
		resolver:           resolver,
		codeEmitterFactory: &mockCodeEmitterFactory{},
		staticRenderer:     newPrerenderingStaticRenderer(),
		registerEmitter:    &mockRegisterEmitter{},
		manifestBuilder:    NewManifestBuilder(GeneratorPathsConfig{PagesSourceDir: "pages"}, "", "/test", config.WebsiteConfig{}),
		baseSandbox:        safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite),
		collectionEmitter:  DisabledCollectionEmitter(),
		searchIndexEmitter: DisabledSearchIndexEmitter(),
		i18nEmitter:        DisabledI18nEmitter(),
		actionGenerator:    &mockActionGenerator{},
		pkJSEmitter:        &mockPKJSEmitter{},
		seoViewTranslator:  DisabledSEOViewTranslator(),
		policy:             testProductionPolicy(),
		maxStagedBytes:     DefaultMaxStagedBytes,
		generations:        processGenerationSequence(),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

var (
	_ AnnotationProvider     = (*mockCoordinator)(nil)
	_ CodeEmitterFactoryPort = (*mockCodeEmitterFactory)(nil)
	_ CodeEmitterPort        = (*mockCodeEmitter)(nil)
	_ RegisterEmitterPort    = (*mockRegisterEmitter)(nil)
	_ CollectionEmitterPort  = (*mockCollectionEmitter)(nil)
	_ SearchIndexEmitterPort = (*mockSearchIndexEmitter)(nil)
	_ PKJSEmitterPort        = (*mockPKJSEmitter)(nil)
	_ I18nEmitterPort        = (*mockI18nEmitter)(nil)
	_ ActionGeneratorPort    = (*mockActionGenerator)(nil)
	_ SEOServicePort         = (*mockSEOService)(nil)
	_ SEOViewTranslatorPort  = (*mockSEOViewTranslator)(nil)
)
