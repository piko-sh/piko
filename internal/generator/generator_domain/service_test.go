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
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/syncmap"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/seo/seo_dto"
	"piko.sh/safedisk"
)

func completeTestPorts(baseSandbox safedisk.Sandbox) GeneratorPorts {
	return GeneratorPorts{
		GeneratedFiles:     fakeGeneratedFiles{},
		Coordinator:        &mockCoordinator{},
		Resolver:           &resolver_domain.MockResolver{},
		RegisterEmitter:    &mockRegisterEmitter{},
		CodeEmitterFactory: &mockCodeEmitterFactory{},
		StaticRenderer:     newPrerenderingStaticRenderer(),
		CollectionEmitter:  DisabledCollectionEmitter(),
		SearchIndexEmitter: DisabledSearchIndexEmitter(),
		PKJSEmitter:        &mockPKJSEmitter{},
		I18nEmitter:        DisabledI18nEmitter(),
		ActionGenerator:    &mockActionGenerator{},
		SEOViewTranslator:  DisabledSEOViewTranslator(),
		OutputReuse:        NewAlwaysRegenerate(),
		BaseSandbox:        baseSandbox,
		SandboxFactory:     nil,
	}
}

func testProductionPolicy() generator_dto.EmissionPolicy {
	return generator_dto.ProductionPolicy(generator_dto.EmissionSettings{StaticHoisting: midend_dto.AllKinds})
}

func TestNewGeneratorService(t *testing.T) {
	t.Parallel()

	t.Run("in-memory mode succeeds", func(t *testing.T) {
		t.Parallel()
		service, err := NewGeneratorService(
			GeneratorPathsConfig{BaseDir: "/test"},
			"",
			completeTestPorts(safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)),
			generator_dto.PlaygroundPolicy(),
			WithInMemoryMode(),
		)
		require.NoError(t, err)
		assert.NotNil(t, service)
	})

	t.Run("WithDistSandbox uses provided sandbox", func(t *testing.T) {
		t.Parallel()
		sandbox := safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)
		defer sandbox.Close()
		service, err := NewGeneratorService(
			GeneratorPathsConfig{BaseDir: "/test"},
			"",
			completeTestPorts(safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)),
			generator_dto.PlaygroundPolicy(),
			WithInMemoryMode(),
			WithDistSandbox(sandbox),
		)
		require.NoError(t, err)
		assert.NotNil(t, service)
	})

	t.Run("requires a named emission policy", func(t *testing.T) {
		t.Parallel()
		_, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: "/test"}, "",
			completeTestPorts(safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)), generator_dto.EmissionPolicy{})
		require.ErrorIs(t, err, generator_dto.ErrNoEmissionPolicy)
	})

	t.Run("rejects prerendering without static hoisting", func(t *testing.T) {
		t.Parallel()
		_, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: "/test"}, "",
			completeTestPorts(safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)),
			generator_dto.ProductionPolicy(generator_dto.EmissionSettings{Prerendering: midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial)}))
		require.ErrorIs(t, err, midend_domain.ErrPassRequirement)
		assert.ErrorContains(t, err, "prerender-static-subtrees requires hoist-static-subtrees")
	})

	t.Run("rejects prerendering without a static renderer", func(t *testing.T) {
		t.Parallel()
		ports := completeTestPorts(safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite))
		ports.StaticRenderer = nil
		_, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: "/test"}, "", ports,
			generator_dto.ProductionPolicy(generator_dto.EmissionSettings{StaticHoisting: midend_dto.AllKinds, Prerendering: midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial)}))
		require.ErrorIs(t, err, midend_domain.ErrMissingStaticRenderer)
	})

	t.Run("accepts a policy that never prerenders without a static renderer", func(t *testing.T) {
		t.Parallel()
		ports := completeTestPorts(safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite))
		ports.StaticRenderer = nil
		_, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: "/test"}, "", ports, generator_dto.PlaygroundPolicy())
		require.NoError(t, err)
	})

	t.Run("rejects a non-positive staged bytes bound", func(t *testing.T) {
		t.Parallel()
		_, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: "/test"}, "",
			completeTestPorts(safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)), generator_dto.PlaygroundPolicy(),
			WithInMemoryMode(), WithMaxStagedBytes(0))
		require.ErrorIs(t, err, errInvalidStagedBytesLimit)
	})

	t.Run("bounds the bytes a generation stages", func(t *testing.T) {
		t.Parallel()
		service, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: "/test"}, "",
			completeTestPorts(safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)), generator_dto.PlaygroundPolicy(),
			WithInMemoryMode(), WithMaxStagedBytes(1024))
		require.NoError(t, err)
		generator, ok := service.(*generatorService)
		require.True(t, ok)
		assert.Equal(t, int64(1024), generator.maxStagedBytes)
	})
}

func TestNewGeneratorService_RejectsEachMissingPort(t *testing.T) {
	t.Parallel()

	removals := map[string]func(*GeneratorPorts){
		"GeneratedFiles":     func(p *GeneratorPorts) { p.GeneratedFiles = nil },
		"Coordinator":        func(p *GeneratorPorts) { p.Coordinator = nil },
		"Resolver":           func(p *GeneratorPorts) { p.Resolver = nil },
		"RegisterEmitter":    func(p *GeneratorPorts) { p.RegisterEmitter = nil },
		"CodeEmitterFactory": func(p *GeneratorPorts) { p.CodeEmitterFactory = nil },
		"CollectionEmitter":  func(p *GeneratorPorts) { p.CollectionEmitter = nil },
		"SearchIndexEmitter": func(p *GeneratorPorts) { p.SearchIndexEmitter = nil },
		"PKJSEmitter":        func(p *GeneratorPorts) { p.PKJSEmitter = nil },
		"I18nEmitter":        func(p *GeneratorPorts) { p.I18nEmitter = nil },
		"ActionGenerator":    func(p *GeneratorPorts) { p.ActionGenerator = nil },
		"SEOViewTranslator":  func(p *GeneratorPorts) { p.SEOViewTranslator = nil },
		"OutputReuse":        func(p *GeneratorPorts) { p.OutputReuse = nil },
	}
	for name, remove := range removals {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ports := completeTestPorts(safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite))
			remove(&ports)

			_, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: "/test"}, "", ports, testProductionPolicy(), WithInMemoryMode())

			require.ErrorIs(t, err, errMissingGeneratorPort)
			assert.ErrorContains(t, err, name)
		})
	}
}

func TestNewGeneratorService_OutputReuseOnlyForProductionAndInterpreted(t *testing.T) {
	t.Parallel()
	reuse, err := NewPageOutputReuse(newFakePageOutputStore(), "build")
	require.NoError(t, err)
	policies := []struct {
		want   error
		policy generator_dto.EmissionPolicy
	}{
		{policy: testProductionPolicy(), want: nil},
		{policy: generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{}), want: nil},
		{policy: generator_dto.PlaygroundPolicy(), want: errOutputReuseOutsideItsOrigins},
	}
	for _, entry := range policies {
		ports := completeTestPorts(safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite))
		ports.OutputReuse = reuse

		_, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: "/test"}, "", ports, entry.policy, WithInMemoryMode())

		if entry.want == nil {
			require.NoError(t, err, entry.policy.Origin.String())
			continue
		}
		require.ErrorIs(t, err, entry.want, entry.policy.Origin.String())
	}
}

func TestGeneratorServiceEnsureDistPackage(t *testing.T) {
	t.Parallel()

	newPorts := completeTestPorts

	t.Run("construction does not touch the filesystem", func(t *testing.T) {
		t.Parallel()
		baseSandbox := safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)
		_, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: "/test"}, "", newPorts(baseSandbox), testProductionPolicy())
		require.NoError(t, err)
		_, statErr := baseSandbox.Stat("dist/generated.go")
		assert.ErrorIs(t, statErr, fs.ErrNotExist)
	})

	t.Run("writes the placeholder through the base sandbox", func(t *testing.T) {
		t.Parallel()
		baseSandbox := safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)
		service, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: "/test"}, "", newPorts(baseSandbox), testProductionPolicy())
		require.NoError(t, err)
		require.NoError(t, service.EnsureDistPackage(t.Context()))
		content, readErr := baseSandbox.ReadFile("dist/generated.go")
		require.NoError(t, readErr)
		assert.Equal(t, distPackageBoilerplate, string(content))
	})

	t.Run("prefers the dist sandbox over the base sandbox", func(t *testing.T) {
		t.Parallel()
		baseSandbox := safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)
		distSandbox := safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)
		service, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: "/test"}, "", newPorts(baseSandbox), testProductionPolicy(),
			WithDistSandbox(distSandbox))
		require.NoError(t, err)
		require.NoError(t, service.EnsureDistPackage(t.Context()))
		_, distErr := distSandbox.Stat("dist/generated.go")
		require.NoError(t, distErr)
		_, baseErr := baseSandbox.Stat("dist/generated.go")
		assert.ErrorIs(t, baseErr, fs.ErrNotExist)
	})

	t.Run("rejects missing sandbox and factory outside in-memory mode", func(t *testing.T) {
		t.Parallel()
		baseDir := t.TempDir()
		_, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: baseDir}, "", newPorts(nil), testProductionPolicy())
		require.ErrorIs(t, err, errMissingBaseSandbox)
	})

	t.Run("creates a sandbox through the factory when base sandbox is nil", func(t *testing.T) {
		t.Parallel()
		baseDir := t.TempDir()
		factory, factoryErr := safedisk.NewFactory(safedisk.FactoryConfig{
			CWD:          baseDir,
			AllowedPaths: []string{baseDir},
			Enabled:      true,
		})
		require.NoError(t, factoryErr)
		ports := newPorts(nil)
		ports.SandboxFactory = factory
		service, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: baseDir}, "", ports, testProductionPolicy())
		require.NoError(t, err)
		_, statErr := os.Stat(filepath.Join(baseDir, "dist", "generated.go"))
		require.ErrorIs(t, statErr, fs.ErrNotExist)
		require.NoError(t, service.EnsureDistPackage(t.Context()))
		_, statErr = os.Stat(filepath.Join(baseDir, "dist", "generated.go"))
		assert.NoError(t, statErr)
	})

	t.Run("does nothing in in-memory mode", func(t *testing.T) {
		t.Parallel()
		baseSandbox := safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)
		service, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: "/test"}, "", newPorts(baseSandbox), testProductionPolicy(),
			WithInMemoryMode())
		require.NoError(t, err)
		require.NoError(t, service.EnsureDistPackage(t.Context()))
		_, statErr := baseSandbox.Stat("dist/generated.go")
		assert.ErrorIs(t, statErr, fs.ErrNotExist)
	})

	t.Run("returns an error when the context is cancelled", func(t *testing.T) {
		t.Parallel()
		baseSandbox := safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)
		service, err := NewGeneratorService(GeneratorPathsConfig{BaseDir: "/test"}, "", newPorts(baseSandbox), testProductionPolicy())
		require.NoError(t, err)
		ctx, cancel := context.WithCancelCause(t.Context())
		cancel(errors.New("build aborted"))
		assert.ErrorIs(t, service.EnsureDistPackage(ctx), context.Canceled)
		_, statErr := baseSandbox.Stat("dist/generated.go")
		assert.ErrorIs(t, statErr, fs.ErrNotExist)
	})
}

func TestResolver(t *testing.T) {
	t.Parallel()

	resolver := &resolver_domain.MockResolver{
		GetModuleNameFunc: func() string { return "custom.module" },
	}
	s := newTestService(func(s *generatorService) {
		s.resolver = resolver
	})

	got := s.Resolver()
	assert.Equal(t, resolver, got)
	assert.Equal(t, "custom.module", got.GetModuleName())
}

func TestGenerateSearchIndexes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	tests := []struct {
		name    string
		setup   func(s *generatorService)
		items   map[string][]collection_dto.ContentItem
		wantErr string
	}{
		{
			name:  "disabled emitter emits nothing",
			setup: func(s *generatorService) { s.searchIndexEmitter = DisabledSearchIndexEmitter() },
			items: map[string][]collection_dto.ContentItem{"docs": {{}}},
		},
		{
			name:  "empty items skips",
			setup: func(s *generatorService) { s.searchIndexEmitter = &mockSearchIndexEmitter{} },
			items: nil,
		},
		{
			name:  "success",
			setup: func(s *generatorService) { s.searchIndexEmitter = &mockSearchIndexEmitter{} },
			items: map[string][]collection_dto.ContentItem{"docs": {{URL: "/doc"}}},
		},
		{
			name: "emitter error propagates",
			setup: func(s *generatorService) {
				s.searchIndexEmitter = &mockSearchIndexEmitter{
					EmitSearchIndexFunc: func(_ context.Context, _ string, _ []collection_dto.ContentItem, _ []string) ([]StagedFile, error) {
						return nil, errors.New("index boom")
					},
				}
			},
			items:   map[string][]collection_dto.ContentItem{"docs": {{}}},
			wantErr: "index boom",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService(tc.setup)
			err := s.generateSearchIndexes(ctx, newGenerationStage(1, "/test"), tc.items)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestGenerateI18nFlatBuffer(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	tests := []struct {
		setup     func(s *generatorService)
		name      string
		wantErr   string
		wantFiles []StagedFile
	}{
		{
			name:  "disabled emitter emits nothing",
			setup: func(s *generatorService) { s.i18nEmitter = DisabledI18nEmitter() },
		},
		{
			name:  "no translations stages nothing",
			setup: func(s *generatorService) { s.i18nEmitter = &mockI18nEmitter{} },
		},
		{
			name: "translations are staged as dist/i18n.bin",
			setup: func(s *generatorService) {
				s.i18nEmitter = &mockI18nEmitter{
					EmitI18nFunc: func(context.Context) ([]byte, error) { return []byte("fb"), nil },
				}
			},
			wantFiles: []StagedFile{{Path: "dist/i18n.bin", Content: []byte("fb")}},
		},
		{
			name: "error propagates",
			setup: func(s *generatorService) {
				s.i18nEmitter = &mockI18nEmitter{
					EmitI18nFunc: func(_ context.Context) ([]byte, error) {
						return nil, errors.New("i18n boom")
					},
				}
			},
			wantErr: "i18n boom",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService(tc.setup)
			stage := newGenerationStage(1, "/test")
			err := s.generateI18nFlatBuffer(ctx, stage)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantFiles, stage.files)
		})
	}
}

func TestGenerateStaticCollections(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	emptyVM := &annotator_dto.VirtualModule{
		ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
	}

	tests := []struct {
		setup         func(s *generatorService)
		projectResult *annotator_dto.ProjectAnnotationResult
		name          string
		wantErr       string
		wantPackages  int
	}{
		{
			name:          "disabled emitter emits nothing",
			setup:         func(s *generatorService) { s.collectionEmitter = DisabledCollectionEmitter() },
			projectResult: &annotator_dto.ProjectAnnotationResult{VirtualModule: emptyVM},
		},
		{
			name:          "no collections in module",
			setup:         func(s *generatorService) { s.collectionEmitter = &mockCollectionEmitter{} },
			projectResult: &annotator_dto.ProjectAnnotationResult{VirtualModule: emptyVM},
		},
		{
			name:  "success with items",
			setup: func(s *generatorService) { s.collectionEmitter = &mockCollectionEmitter{} },
			projectResult: &annotator_dto.ProjectAnnotationResult{
				VirtualModule: &annotator_dto.VirtualModule{
					ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
						"hash1": {
							Source: &annotator_dto.ParsedComponent{
								HasCollection:  true,
								CollectionName: "docs",
							},
							VirtualInstances: []annotator_dto.VirtualPageInstance{
								{Slug: "intro", InitialProps: map[string]any{}},
							},
						},
					},
				},
			},
			wantPackages: 1,
		},
		{
			name: "emitter error propagates",
			setup: func(s *generatorService) {
				s.collectionEmitter = &mockCollectionEmitter{
					EmitCollectionFunc: func(_ context.Context, _ string, _ []collection_dto.ContentItem) (EmittedCollection, error) {
						return EmittedCollection{}, errors.New("collection boom")
					},
				}
			},
			projectResult: &annotator_dto.ProjectAnnotationResult{
				VirtualModule: &annotator_dto.VirtualModule{
					ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
						"hash1": {
							Source: &annotator_dto.ParsedComponent{
								HasCollection:  true,
								CollectionName: "docs",
							},
							VirtualInstances: []annotator_dto.VirtualPageInstance{
								{Slug: "intro", InitialProps: map[string]any{}},
							},
						},
					},
				},
			},
			wantErr: "collection boom",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService(tc.setup)
			pkgs, _, err := s.generateStaticCollections(ctx, newGenerationStage(1, "/test"), tc.projectResult)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Len(t, pkgs, tc.wantPackages)
		})
	}
}

func TestEmitCollections(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	tests := []struct {
		setup   func(s *generatorService)
		items   map[string][]collection_dto.ContentItem
		name    string
		wantErr string
		wantLen int
	}{
		{
			name:  "single collection success",
			setup: func(s *generatorService) { s.collectionEmitter = &mockCollectionEmitter{} },
			items: map[string][]collection_dto.ContentItem{
				"docs": {{URL: "/docs/intro"}},
			},
			wantLen: 1,
		},
		{
			name:  "multiple collections",
			setup: func(s *generatorService) { s.collectionEmitter = &mockCollectionEmitter{} },
			items: map[string][]collection_dto.ContentItem{
				"docs": {{URL: "/docs/intro"}},
				"blog": {{URL: "/blog/hello"}},
			},
			wantLen: 2,
		},
		{
			name:  "disabled emitter registers no package for any collection",
			setup: func(s *generatorService) { s.collectionEmitter = DisabledCollectionEmitter() },
			items: map[string][]collection_dto.ContentItem{
				"docs": {{URL: "/docs/intro"}},
				"blog": {{URL: "/blog/hello"}},
			},
			wantLen: 0,
		},
		{
			name: "emitter error wraps collection name",
			setup: func(s *generatorService) {
				s.collectionEmitter = &mockCollectionEmitter{
					EmitCollectionFunc: func(_ context.Context, _ string, _ []collection_dto.ContentItem) (EmittedCollection, error) {
						return EmittedCollection{}, errors.New("emit fail")
					},
				}
			},
			items: map[string][]collection_dto.ContentItem{
				"docs": {{URL: "/docs/intro"}},
			},
			wantErr: `"docs"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService(tc.setup)
			stage := newGenerationStage(1, "/test")
			pkgs, generated, err := s.emitCollections(ctx, stage, tc.items)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Len(t, pkgs, tc.wantLen)
			assert.Len(t, generated, tc.wantLen)
			assert.Len(t, stage.files, tc.wantLen)
		})
	}
}

func TestCollectionGeneration_CancellationReturnsTheCause(t *testing.T) {
	t.Parallel()

	items := map[string][]collection_dto.ContentItem{"docs": {{URL: "/docs/intro"}}}
	tests := []struct {
		run  func(ctx context.Context, s *generatorService) error
		name string
	}{
		{
			name: "collection emission stops with the cause",
			run: func(ctx context.Context, s *generatorService) error {
				_, _, err := s.emitCollections(ctx, newGenerationStage(1, "/test"), items)
				return err
			},
		},
		{
			name: "search index generation stops with the cause",
			run: func(ctx context.Context, s *generatorService) error {
				return s.generateSearchIndexes(ctx, newGenerationStage(1, "/test"), items)
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cause := errors.New("build superseded")
			ctx, cancel := context.WithCancelCause(t.Context())
			cancel(cause)

			s := newTestService(func(s *generatorService) {
				s.collectionEmitter = &mockCollectionEmitter{}
				s.searchIndexEmitter = &mockSearchIndexEmitter{}
			})

			require.ErrorIs(t, tc.run(ctx, s), cause)
		})
	}
}

func TestFinaliseProjectGeneration_StagesTheTranslatedSEOView(t *testing.T) {
	t.Parallel()

	projectResult := &annotator_dto.ProjectAnnotationResult{
		VirtualModule: &annotator_dto.VirtualModule{
			ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			Graph: &annotator_dto.ComponentGraph{
				PathToHashedName: map[string]string{},
			},
		},
	}
	translated := &seo_dto.ProjectView{Components: []seo_dto.ComponentView{{HashedName: "page_home"}}}
	s := newTestService(func(s *generatorService) {
		s.seoViewTranslator = &mockSEOViewTranslator{
			TranslateFunc: func(result *annotator_dto.ProjectAnnotationResult) *seo_dto.ProjectView {
				assert.Same(t, projectResult, result)
				return translated
			},
		}
	})

	staged, err := s.finaliseProjectGeneration(t.Context(), newGenerationStage(1, "/test"), projectResult, nil, nil, nil, "")

	require.NoError(t, err)
	assert.Same(t, translated, staged.SEOView)
}

func TestEmitClientSideJS(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	tests := []struct {
		name             string
		setup            func(s *generatorService)
		annotationResult *annotator_dto.AnnotationResult
		want             string
	}{
		{
			name:             "empty client script returns empty",
			setup:            func(s *generatorService) { s.pkJSEmitter = &mockPKJSEmitter{} },
			annotationResult: &annotator_dto.AnnotationResult{},
			want:             "",
		},
		{
			name:  "success returns artefact ID",
			setup: func(s *generatorService) { s.pkJSEmitter = &mockPKJSEmitter{} },
			annotationResult: &annotator_dto.AnnotationResult{
				ClientScript: "console.log('hi')",
			},
			want: "pk-js/pages/checkout.js",
		},
		{
			name: "emitter error returns empty with warning",
			setup: func(s *generatorService) {
				s.pkJSEmitter = &mockPKJSEmitter{
					CompileJSFunc: func(_ context.Context, _ string, _ string, _ generator_dto.ClientScriptTarget, _ string) (CompiledScript, error) {
						return CompiledScript{}, errors.New("js fail")
					},
				}
			},
			annotationResult: &annotator_dto.AnnotationResult{
				ClientScript: "console.log('hi')",
			},
			want: "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService(tc.setup)
			request := generator_dto.GenerateRequest{
				SourcePath: "/test/pages/checkout.pk",
				BaseDir:    "/test",
			}
			got := emitClientScriptFor(ctx, s, request, tc.annotationResult, &annotator_dto.VirtualComponent{IsPage: true})
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestEmitClientSideJS_PassesTargetToEmitter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		component *annotator_dto.VirtualComponent
		name      string
		want      generator_dto.ClientScriptTarget
	}{
		{
			name:      "page",
			component: &annotator_dto.VirtualComponent{IsPage: true},
			want:      generator_dto.PageScriptTarget(),
		},
		{
			name:      "partial outside the default partials directory",
			component: &annotator_dto.VirtualComponent{PartialName: "layout"},
			want:      generator_dto.PartialScriptTarget("layout"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var received generator_dto.ClientScriptTarget
			s := newTestService(func(s *generatorService) {
				s.pkJSEmitter = &mockPKJSEmitter{
					CompileJSFunc: func(_ context.Context, _ string, pagePath string, target generator_dto.ClientScriptTarget, _ string) (CompiledScript, error) {
						received = target
						return CompiledScript{ID: "pk-js/" + pagePath + ".js"}, nil
					},
				}
			})
			request := generator_dto.GenerateRequest{SourcePath: "/test/components/layout.pk", BaseDir: "/test"}
			annotationResult := &annotator_dto.AnnotationResult{ClientScript: "pk.onConnected(() => {});"}

			got := emitClientScriptFor(t.Context(), s, request, annotationResult, tt.component)

			assert.Equal(t, "pk-js/components/layout.js", got)
			assert.Equal(t, tt.want, received)
		})
	}
}

func TestEmitClientSideJS_SkipsAComponentWithNoKnownKind(t *testing.T) {
	t.Parallel()

	emitted := false
	s := newTestService(func(s *generatorService) {
		s.pkJSEmitter = &mockPKJSEmitter{
			CompileJSFunc: func(context.Context, string, string, generator_dto.ClientScriptTarget, string) (CompiledScript, error) {
				emitted = true
				return CompiledScript{ID: "pk-js/components/layout.js"}, nil
			},
		}
	})
	request := generator_dto.GenerateRequest{SourcePath: "/test/components/layout.pk", BaseDir: "/test"}
	annotationResult := &annotator_dto.AnnotationResult{ClientScript: "pk.onConnected(() => {});"}

	got := emitClientScriptFor(t.Context(), s, request, annotationResult, &annotator_dto.VirtualComponent{})

	assert.Empty(t, got)
	assert.False(t, emitted)
}

func TestCompileActionsJS_CompilesAPlainModuleFromTheStagedBytes(t *testing.T) {
	t.Parallel()

	var received generator_dto.ClientScriptTarget
	var receivedPath, receivedSource string
	s := newTestService(func(s *generatorService) {
		s.pkJSEmitter = &mockPKJSEmitter{
			CompileJSFunc: func(_ context.Context, source string, pagePath string, target generator_dto.ClientScriptTarget, _ string) (CompiledScript, error) {
				received = target
				receivedPath = pagePath
				receivedSource = source
				return CompiledScript{ID: "pk-js/" + pagePath + ".js", Code: []byte("compiled")}, nil
			},
		}
	})
	stage := newGenerationStage(1, "/test")

	err := s.compileActionsJS(t.Context(), stage, []byte("export const action = {};"))

	require.NoError(t, err)
	assert.Equal(t, "pk/actions.gen", receivedPath)
	assert.Equal(t, "export const action = {};", receivedSource)
	assert.Equal(t, generator_dto.ModuleScriptTarget(), received)
	assert.Equal(t, CompiledScript{ID: "pk-js/pk/actions.gen.js", Code: []byte("compiled")}, stage.scripts["pk-js/pk/actions.gen.js"])
}

func TestCompileActionsJS_FailsLoudly(t *testing.T) {
	t.Parallel()

	s := newTestService(func(s *generatorService) {
		s.pkJSEmitter = &mockPKJSEmitter{
			CompileJSFunc: func(context.Context, string, string, generator_dto.ClientScriptTarget, string) (CompiledScript, error) {
				return CompiledScript{}, errors.New("transpile boom")
			},
		}
	})

	err := s.compileActionsJS(t.Context(), newGenerationStage(1, "/test"), []byte("broken"))

	require.ErrorContains(t, err, "transpile boom")
}

func TestGenerateSingleArtefact(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	vc := &annotator_dto.VirtualComponent{
		HashedName:             "hash_abc",
		CanonicalGoPackagePath: "test.module/dist/pages/hash_abc",
		Source:                 &annotator_dto.ParsedComponent{SourcePath: "/test/pages/index.pk"},
	}
	sourcePath := "/test/pages/index.pk"

	tests := []struct {
		name    string
		setup   func(s *generatorService)
		wantErr string
	}{
		{
			name: "success creates artefact",
			setup: func(s *generatorService) {
				s.codeEmitterFactory = &mockCodeEmitterFactory{}
			},
		},
		{
			name: "emit error propagates",
			setup: func(s *generatorService) {
				s.codeEmitterFactory = &mockCodeEmitterFactory{
					NewEmitterFunc: func() CodeEmitterPort {
						return &mockCodeEmitter{
							EmitCodeFunc: func(_ context.Context, _ *annotator_dto.AnnotationResult, _ generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
								return nil, nil, errors.New("emit boom")
							},
						}
					},
				}
			},
			wantErr: "emit boom",
		},
		{
			name: "emit diagnostics return semantic error",
			setup: func(s *generatorService) {
				s.codeEmitterFactory = &mockCodeEmitterFactory{
					NewEmitterFunc: func() CodeEmitterPort {
						return &mockCodeEmitter{
							EmitCodeFunc: func(_ context.Context, _ *annotator_dto.AnnotationResult, _ generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
								diagnostic := ast_domain.NewDiagnostic(ast_domain.Error, "bad code", "", ast_domain.Location{}, sourcePath)
								return nil, []*ast_domain.Diagnostic{diagnostic}, nil
							},
						}
					},
				}
			},
			wantErr: "semantic validation error",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService(tc.setup)
			request := generator_dto.GenerateRequest{
				SourcePath: sourcePath,
				OutputPath: "/test/dist/pages/hash_abc/generated.go",
				BaseDir:    "/test",
			}
			annotationResult := &annotator_dto.AnnotationResult{
				VirtualModule: &annotator_dto.VirtualModule{
					ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
						"hash_abc": vc,
					},
				},
			}
			artefact, err := s.generateSingleArtefact(ctx, request, annotationResult, vc)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, artefact)
			assert.NotEmpty(t, artefact.Content)
			assert.Equal(t, vc, artefact.Component)
		})
	}
}

func TestRunAnnotationPhase(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	tests := []struct {
		name    string
		setup   func(s *generatorService)
		wantErr string
	}{
		{
			name: "success",
			setup: func(s *generatorService) {
				s.coordinator = &mockCoordinator{
					LastResultOrBuildFunc: func(_ context.Context, _ coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
						return &annotator_dto.ProjectAnnotationResult{
							ComponentResults: map[string]*annotator_dto.AnnotationResult{},
						}, nil
					},
				}
			},
		},
		{
			name: "semantic error formats diagnostics",
			setup: func(s *generatorService) {
				s.coordinator = &mockCoordinator{
					LastResultOrBuildFunc: func(_ context.Context, _ coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
						diagnostic := ast_domain.NewDiagnostic(ast_domain.Error, "parse error", "", ast_domain.Location{}, "/test/index.pk")
						return &annotator_dto.ProjectAnnotationResult{
								AllSourceContents: map[string][]byte{},
							},
							annotator_dto.NewSemanticError([]*ast_domain.Diagnostic{diagnostic})
					},
				}
			},
			wantErr: "compilation failed during analysis",
		},
		{
			name: "generic error wraps",
			setup: func(s *generatorService) {
				s.coordinator = &mockCoordinator{
					LastResultOrBuildFunc: func(_ context.Context, _ coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
						return nil, errors.New("connection lost")
					},
				}
			},
			wantErr: "fatal error during analysis",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService(tc.setup)
			result, err := s.runAnnotationPhase(ctx, coordinator_dto.NewFullBuild(nil, generatorCausationID))
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, result)
		})
	}
}

func TestBuildManifestAndRegister(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	tests := []struct {
		name    string
		setup   func(s *generatorService)
		wantErr string
	}{
		{
			name:  "success",
			setup: func(*generatorService) {},
		},
		{
			name: "register generate error",
			setup: func(s *generatorService) {
				s.registerEmitter = &mockRegisterEmitter{
					GenerateFunc: func(_ context.Context, _ []string) ([]byte, error) {
						return nil, errors.New("register boom")
					},
				}
			},
			wantErr: "register boom",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService(tc.setup)
			artefacts := []*EmittedComponent{}
			manifest, resultArtefacts, err := s.buildManifestAndRegister(ctx, artefacts, []string{"pkg/a"})
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, manifest)

			assert.Len(t, resultArtefacts, 1)
		})
	}
}

func TestGenerateActionFiles(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	withActions := &annotator_dto.ProjectAnnotationResult{
		VirtualModule: &annotator_dto.VirtualModule{
			ActionManifest: &annotator_dto.ActionManifest{
				Actions: []annotator_dto.ActionDefinition{{Name: "createUser"}},
			},
		},
	}

	tests := []struct {
		setup         func(s *generatorService)
		projectResult *annotator_dto.ProjectAnnotationResult
		wantFiles     map[string]string
		name          string
		wantPath      string
		wantErr       string
		wantScript    string
	}{
		{
			name:          "nil manifest stages the stub",
			setup:         func(*generatorService) {},
			projectResult: &annotator_dto.ProjectAnnotationResult{VirtualModule: &annotator_dto.VirtualModule{}},
			wantFiles:     map[string]string{"dist/ts/actions.gen.ts": emptyActionsStub},
			wantScript:    emptyActionsStub,
		},
		{
			name:  "empty manifest stages the stub",
			setup: func(*generatorService) {},
			projectResult: &annotator_dto.ProjectAnnotationResult{
				VirtualModule: &annotator_dto.VirtualModule{ActionManifest: &annotator_dto.ActionManifest{}},
			},
			wantFiles:  map[string]string{"dist/ts/actions.gen.ts": emptyActionsStub},
			wantScript: emptyActionsStub,
		},
		{
			name: "actions stage their code and compile the staged TypeScript",
			setup: func(s *generatorService) {
				s.actionGenerator = &mockActionGenerator{
					GenerateActionsFunc: func(context.Context, *annotator_dto.ActionManifest, string) (GeneratedActions, error) {
						return GeneratedActions{
							RegistryCode:   []byte("package actions // registry"),
							WrapperCode:    []byte("package actions // wrappers"),
							TypeScriptCode: []byte("export const action = { createUser };"),
						}, nil
					},
				}
			},
			projectResult: withActions,
			wantPath:      "test.module/dist/actions",
			wantFiles: map[string]string{
				"dist/actions/registry.go": "package actions // registry",
				"dist/actions/wrappers.go": "package actions // wrappers",
				"dist/ts/actions.gen.ts":   "export const action = { createUser };",
			},
			wantScript: "export const action = { createUser };",
		},
		{
			name: "generator error propagates",
			setup: func(s *generatorService) {
				s.actionGenerator = &mockActionGenerator{
					GenerateActionsFunc: func(context.Context, *annotator_dto.ActionManifest, string) (GeneratedActions, error) {
						return GeneratedActions{}, errors.New("action boom")
					},
				}
			},
			projectResult: withActions,
			wantErr:       "action boom",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService(tc.setup)
			stage := newGenerationStage(1, "/test")
			path, err := s.generateActionFiles(ctx, stage, tc.projectResult)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantPath, path)
			staged := make(map[string]string, len(stage.files))
			for _, file := range stage.files {
				staged[file.Path] = string(file.Content)
			}
			assert.Equal(t, tc.wantFiles, staged)
			assert.Equal(t, tc.wantScript, string(stage.scripts["pk-js/pk/actions.gen.js"].Code))
		})
	}
}

func TestFindOrphanedInDir(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	components := map[string]*annotator_dto.VirtualComponent{"hash_abc": {}, "hash_def": {}}

	tests := []struct {
		listed      fakeGeneratedFiles
		name        string
		wantErr     string
		wantOrphans []string
	}{
		{
			name:   "a missing directory has no orphans",
			listed: fakeGeneratedFiles{},
		},
		{
			name:    "a listing failure fails loudly",
			listed:  fakeGeneratedFiles{err: errors.New("read fail")},
			wantErr: "read fail",
		},
		{
			name: "no orphans",
			listed: fakeGeneratedFiles{files: []string{
				"dist/pages/hash_abc/generated.go",
				"dist/pages/hash_def/generated.go",
			}},
		},
		{
			name: "orphan directories are listed once, sorted",
			listed: fakeGeneratedFiles{files: []string{
				"dist/pages/hash_abc/generated.go",
				"dist/pages/hash_zed/generated.go",
				"dist/pages/hash_orphan/generated.go",
				"dist/pages/hash_orphan/nested/more.go",
			}},
			wantOrphans: []string{"dist/pages/hash_orphan", "dist/pages/hash_zed"},
		},
		{
			name:   "files directly in the target directory are skipped",
			listed: fakeGeneratedFiles{files: []string{"dist/pages/some_file.go"}},
		},
		{
			name:   "files outside the target directory are skipped",
			listed: fakeGeneratedFiles{files: []string{"dist/pagesextra/hash_orphan/generated.go"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService(func(s *generatorService) {
				s.generatedFiles = tc.listed
			})
			orphans, err := s.findOrphanedInDir(ctx, "dist/pages", components)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantOrphans, orphans)
		})
	}
}

func TestFindOrphanedDirs(t *testing.T) {
	t.Parallel()

	s := newTestService(func(s *generatorService) {
		s.generatedFiles = fakeGeneratedFiles{files: []string{
			"dist/pages/hash_orphan/generated.go",
			"dist/partials/hash_orphan/generated.go",
			"dist/emails/hash_orphan/generated.go",
		}}
	})

	vm := &annotator_dto.VirtualModule{
		ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
	}
	orphans, err := s.findOrphanedDirs(t.Context(), vm)

	require.NoError(t, err)
	assert.Equal(t, []string{"dist/pages/hash_orphan", "dist/partials/hash_orphan", "dist/emails/hash_orphan"}, orphans)
}

func TestAggregateArtefactsAndDiagnostics(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	tests := []struct {
		storeItems map[string]any
		name       string
		wantErr    string
		allDiags   []*ast_domain.Diagnostic
		wantLen    int
	}{
		{
			name:       "empty map returns empty slices",
			storeItems: map[string]any{},
			wantLen:    0,
		},
		{
			name: "successful artefacts collected",
			storeItems: map[string]any{
				"/test/pages/index.pk": &EmittedComponent{
					Component: &annotator_dto.VirtualComponent{
						CanonicalGoPackagePath: "test.module/dist/pages/hash_abc",
					},
					GeneratedArtefact: generator_dto.GeneratedArtefact{
						Content:       []byte("package gen"),
						SuggestedPath: "/test/dist/pages/hash_abc/generated.go",
					},
				},
			},
			wantLen: 1,
		},
		{
			name: "error value creates diagnostic",
			storeItems: map[string]any{
				"/test/pages/broken.pk": errors.New("generation failed"),
			},
			allDiags: nil,
			wantErr:  "project generation failed",
		},
		{
			name: "semantic error unwraps diagnostics",
			storeItems: map[string]any{
				"/test/pages/broken.pk": annotator_dto.NewSemanticError([]*ast_domain.Diagnostic{
					ast_domain.NewDiagnostic(ast_domain.Error, "type mismatch", "", ast_domain.Location{}, "/test/pages/broken.pk"),
				}),
			},
			wantErr: "project generation failed",
		},
		{
			name:       "project-level error diagnostics trigger failure",
			storeItems: map[string]any{},
			allDiags: []*ast_domain.Diagnostic{
				ast_domain.NewDiagnostic(ast_domain.Error, "global error", "", ast_domain.Location{}, ""),
			},
			wantErr: "project generation failed",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService()

			var artefactMap syncmap.Map
			for k, v := range tc.storeItems {
				artefactMap.Store(k, v)
			}

			projectResult := &annotator_dto.ProjectAnnotationResult{
				AllDiagnostics:    tc.allDiags,
				AllSourceContents: map[string][]byte{},
			}
			artefacts, pkgPaths, err := s.aggregateArtefactsAndDiagnostics(ctx, &artefactMap, projectResult)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Len(t, artefacts, tc.wantLen)
			if tc.wantLen > 0 {
				assert.NotEmpty(t, pkgPaths)
			}
		})
	}
}

func TestGenerateComponent(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	t.Run("component with valid result produces artefact", func(t *testing.T) {
		t.Parallel()

		s := newTestService(func(s *generatorService) {
			s.codeEmitterFactory = &mockCodeEmitterFactory{}
		})

		vc := &annotator_dto.VirtualComponent{
			HashedName:             "hash_abc",
			CanonicalGoPackagePath: "test.module/dist/pages/hash_abc",
			Source:                 &annotator_dto.ParsedComponent{SourcePath: "/test/pages/index.pk"},
		}

		projectResult := &annotator_dto.ProjectAnnotationResult{
			ComponentResults: map[string]*annotator_dto.AnnotationResult{
				"hash_abc": {
					VirtualModule: &annotator_dto.VirtualModule{
						ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
							"hash_abc": vc,
						},
					},
				},
			},
		}

		var artefactMap syncmap.Map
		wctx := &workerContext{
			projectResult: projectResult,
			artefactMap:   &artefactMap,
		}

		s.generateComponent(ctx, vc, wctx)

		value, ok := artefactMap.Load("/test/pages/index.pk")
		require.True(t, ok)
		_, isArtefact := value.(*EmittedComponent)
		assert.True(t, isArtefact)
	})

	t.Run("missing hash stores error", func(t *testing.T) {
		t.Parallel()

		s := newTestService()

		vc := &annotator_dto.VirtualComponent{
			HashedName: "hash_missing",
			Source:     &annotator_dto.ParsedComponent{SourcePath: "/test/pages/missing.pk"},
		}

		projectResult := &annotator_dto.ProjectAnnotationResult{
			ComponentResults: map[string]*annotator_dto.AnnotationResult{},
		}

		var artefactMap syncmap.Map
		wctx := &workerContext{
			projectResult: projectResult,
			artefactMap:   &artefactMap,
		}

		s.generateComponent(ctx, vc, wctx)

		value, ok := artefactMap.Load("/test/pages/missing.pk")
		require.True(t, ok)
		_, isErr := value.(error)
		assert.True(t, isErr)
	})
}

func TestGenerateProject(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	sourcePath := "/test/pages/index.pk"

	makeProjectResultWithComponent := func() *annotator_dto.ProjectAnnotationResult {
		return &annotator_dto.ProjectAnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				Graph: &annotator_dto.ComponentGraph{
					PathToHashedName: map[string]string{sourcePath: "hash_abc"},
				},
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
					"hash_abc": {
						HashedName:             "hash_abc",
						CanonicalGoPackagePath: "test.module/dist/pages/hash_abc",
						IsPage:                 true,
						Source: &annotator_dto.ParsedComponent{
							SourcePath: sourcePath,
						},
						VirtualGoFilePath: "/test/dist/pages/hash_abc/generated.go",
					},
				},
			},
			ComponentResults: map[string]*annotator_dto.AnnotationResult{
				"hash_abc": {
					AnnotatedAST: &ast_domain.TemplateAST{SourcePath: &sourcePath},
					VirtualModule: &annotator_dto.VirtualModule{
						ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
							"hash_abc": {
								HashedName:             "hash_abc",
								CanonicalGoPackagePath: "test.module/dist/pages/hash_abc",
								Source:                 &annotator_dto.ParsedComponent{SourcePath: sourcePath},
							},
						},
					},
				},
			},
			AllSourceContents: map[string][]byte{sourcePath: []byte("<template></template>")},
		}
	}

	tests := []struct {
		name    string
		setup   func(s *generatorService)
		wantErr string
		wantLen int
	}{
		{
			name: "empty components returns empty result",
			setup: func(s *generatorService) {
				s.coordinator = &mockCoordinator{
					LastResultOrBuildFunc: func(_ context.Context, _ coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
						return &annotator_dto.ProjectAnnotationResult{
							ComponentResults: map[string]*annotator_dto.AnnotationResult{},
						}, nil
					},
				}
			},
			wantLen: 0,
		},
		{
			name: "happy path with 1 component",
			setup: func(s *generatorService) {
				s.coordinator = &mockCoordinator{
					LastResultOrBuildFunc: func(_ context.Context, _ coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
						return makeProjectResultWithComponent(), nil
					},
				}
				s.codeEmitterFactory = &mockCodeEmitterFactory{}
			},

			wantLen: 2,
		},
		{
			name: "annotation phase failure",
			setup: func(s *generatorService) {
				s.coordinator = &mockCoordinator{
					LastResultOrBuildFunc: func(_ context.Context, _ coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
						return nil, errors.New("annotation boom")
					},
				}
			},
			wantErr: "annotation boom",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService(tc.setup)
			staged, err := s.GenerateProject(ctx, nil)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, staged.Manifest)
			assert.Len(t, staged.Artefacts, tc.wantLen)
			assert.Positive(t, staged.Generation)
			for _, artefact := range staged.Artefacts {
				relative, relErr := filepath.Rel("/test", artefact.SuggestedPath)
				require.NoError(t, relErr)
				assert.Contains(t, stagedPaths(staged.ArtefactFiles), filepath.ToSlash(relative))
			}
		})
	}
}

func TestEmitEveryComponentAtJoin(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	sourcePath := "/test/pages/index.pk"

	tests := []struct {
		name    string
		setup   func(s *generatorService)
		project *annotator_dto.ProjectAnnotationResult
		wantErr string
	}{
		{
			name:  "0 components produces empty map",
			setup: func(*generatorService) {},
			project: &annotator_dto.ProjectAnnotationResult{
				VirtualModule: &annotator_dto.VirtualModule{
					ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
				},
			},
		},
		{
			name: "1 component success",
			setup: func(s *generatorService) {
				s.codeEmitterFactory = &mockCodeEmitterFactory{}
			},
			project: &annotator_dto.ProjectAnnotationResult{
				VirtualModule: &annotator_dto.VirtualModule{
					ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
						"hash_abc": {
							HashedName:             "hash_abc",
							CanonicalGoPackagePath: "test.module/dist/pages/hash_abc",
							IsPage:                 true,
							Source: &annotator_dto.ParsedComponent{
								SourcePath: sourcePath,
							},
							VirtualGoFilePath: "/test/dist/pages/hash_abc/generated.go",
						},
					},
				},
				ComponentResults: map[string]*annotator_dto.AnnotationResult{
					"hash_abc": {
						VirtualModule: &annotator_dto.VirtualModule{
							ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
								"hash_abc": {
									HashedName:             "hash_abc",
									CanonicalGoPackagePath: "test.module/dist/pages/hash_abc",
									Source:                 &annotator_dto.ParsedComponent{SourcePath: sourcePath},
								},
							},
						},
					},
				},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService(tc.setup)
			artefactMap, err := emitEveryComponentAtJoin(ctx, s, tc.project)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, artefactMap)
		})
	}
}

func TestFinaliseProjectGeneration(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	tests := []struct {
		name    string
		setup   func(s *generatorService)
		wantErr string
	}{
		{
			name:  "success appends collection and action paths",
			setup: func(*generatorService) {},
		},
		{
			name: "register error propagates",
			setup: func(s *generatorService) {
				s.registerEmitter = &mockRegisterEmitter{
					GenerateFunc: func(_ context.Context, _ []string) ([]byte, error) {
						return nil, errors.New("register boom")
					},
				}
			},
			wantErr: "register boom",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestService(tc.setup)
			projectResult := &annotator_dto.ProjectAnnotationResult{
				VirtualModule: &annotator_dto.VirtualModule{
					ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
				},
			}
			staged, err := s.finaliseProjectGeneration(
				ctx, newGenerationStage(1, "/test"), projectResult,
				[]*EmittedComponent{},
				[]string{"pkg/a"},
				[]string{"pkg/collection"},
				"pkg/actions",
			)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, staged.Manifest)

			assert.NotEmpty(t, staged.Artefacts)
			assert.Equal(t, []string{"dist/piko_register.go"}, stagedPaths(staged.ArtefactFiles))
			assert.Empty(t, staged.Files)
		})
	}
}

func TestEnsureDistPackageExists(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		setup   func() safedisk.Sandbox
		wantErr string
	}{
		{
			name: "placeholder exists (Stat ok)",
			setup: func() safedisk.Sandbox {
				sandbox := safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)
				defer sandbox.Close()
				_ = sandbox.MkdirAll("dist", 0o750)
				_ = sandbox.WriteFile("dist/generated.go", []byte("package dist\n"), 0o640)
				return sandbox
			},
		},
		{
			name: "placeholder missing creates it",
			setup: func() safedisk.Sandbox {
				sandbox := safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)
				defer sandbox.Close()
				return sandbox
			},
		},
		{
			name: "nil sandbox and nil factory returns error",
			setup: func() safedisk.Sandbox {
				return nil
			},
			wantErr: errMissingBaseSandbox.Error(),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			sandbox := tc.setup()
			baseDir := filepath.Join(t.TempDir(), "project")

			err := ensureDistPackageExists(t.Context(), baseDir, sandbox, nil)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func emitClientScriptFor(
	ctx context.Context,
	s *generatorService,
	request generator_dto.GenerateRequest,
	annotationResult *annotator_dto.AnnotationResult,
	vc *annotator_dto.VirtualComponent,
) string {
	if vc.Source == nil {
		vc.Source = &annotator_dto.ParsedComponent{SourcePath: request.SourcePath}
	}
	builder, err := NewComponentArtefactBuilder(&countingEmitterFactory{}, nil, s.pkJSEmitter, nil, request.BaseDir, request.ModuleName)
	if err != nil {
		return err.Error()
	}
	script, _, err := builder.compileClientScript(ctx, vc, annotationResult)
	if err != nil {
		return err.Error()
	}
	return script.ID
}

func stagedPaths(files []StagedFile) []string {
	result := make([]string, 0, len(files))
	for _, file := range files {
		result = append(result, file.Path)
	}
	return result
}

func TestGenerateProjectOnce_RequestsAUsedOnceBuild(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		generate func(s *generatorService) error
		name     string
		usedOnce bool
	}{
		{
			name:     "once",
			usedOnce: true,
			generate: func(s *generatorService) error {
				_, err := s.GenerateProjectOnce(t.Context(), nil)
				return err
			},
		},
		{
			name:     "kept",
			usedOnce: false,
			generate: func(s *generatorService) error {
				_, err := s.GenerateProject(t.Context(), nil)
				return err
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			var lifetime coordinator_dto.ResultLifetime
			var sinkSet bool
			s := newTestService(func(s *generatorService) {
				s.coordinator = &mockCoordinator{
					LastResultOrBuildFunc: func(_ context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
						lifetime = request.BuildRequest().Lifetime
						sinkSet = request.AnnotatedComponentSink().Deliver != nil
						return &annotator_dto.ProjectAnnotationResult{}, nil
					},
				}
			})

			require.NoError(t, testCase.generate(s))

			assert.Equal(t, testCase.usedOnce, lifetime.UsedOnce())
			assert.True(t, sinkSet, "both operations stream their components")
		})
	}
}
