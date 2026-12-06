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

package service_test

import (
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_adapters"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_test/annotatortest"
	"piko.sh/piko/internal/annotator/annotator_test/componentguard"
	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/resolver/resolver_adapters"

	esbuildconfig "piko.sh/piko/internal/esbuild/config"
	"piko.sh/piko/internal/sourceset/sourceset_adapters"
)

func TestSharedComponentCache_ConcurrentBuildsLeaveCachedComponentsUnchanged(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks fixture modules")
	}
	cache := componentguard.NewCache(annotator_adapters.NewComponentCache())
	cases := []string{"002_simple_partial", "010_deep_prop_forwarding"}
	const buildsPerCase = 3

	var builds sync.WaitGroup
	var finished atomic.Bool
	errs := make(chan error, len(cases)*buildsPerCase)
	for _, name := range cases {
		for range buildsPerCase {
			builds.Go(func() {
				errs <- annotateSharingCache(t, cache, filepath.Join("testdata", name))
			})
		}
	}

	var readers sync.WaitGroup
	readerPasses := make([]int, 2)
	for index := range readerPasses {
		readers.Go(func() {
			for !finished.Load() || readerPasses[index] == 0 {
				_ = cache.Changed()
				readerPasses[index]++
			}
		})
	}

	builds.Wait()
	finished.Store(true)
	readers.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	assert.Positive(t, cache.Recorded())
	assert.Empty(t, cache.Changed(), "concurrent builds wrote to components shared through the component cache")
}

func annotateSharingCache(t *testing.T, cache *componentguard.Cache, casePath string) error {
	t.Helper()
	absSrcDir, err := filepath.Abs(filepath.Join(casePath, "src"))
	if err != nil {
		return err
	}
	resolver := resolver_adapters.NewLocalModuleResolver(absSrcDir)
	if err := resolver.DetectLocalModule(t.Context()); err != nil {
		return err
	}
	typeBuilder := inspector_domain.NewTypeBuilder(
		inspector_dto.Config{BaseDir: absSrcDir, ModuleName: resolver.GetModuleName()},
		inspector_domain.WithProvider(inspector_adapters.NewInMemoryProvider(nil)),
	)
	service := annotator_domain.NewAnnotatorService(&annotator_domain.AnnotatorServiceConfig{
		Resolver:            resolver,
		FSReader:            &realFSReader{},
		TypeInspector:       annotator_domain.NewTypeInspectorBuilderAdapter(typeBuilder.PrepareForBuild),
		TypeInspectorConfig: harnessTypeInspectorConfig,
		CSSProcessor:        annotator_domain.NewCSSProcessor(esbuildconfig.LoaderCSS, &esbuildconfig.Options{MinifyWhitespace: true, MinifySyntax: true}, resolver),
		PathsConfig:         annotator_domain.AnnotatorPathsConfig{},
		Cache:               cache,
		CompilationLogLevel: slog.LevelInfo,
	}, annotator_domain.WithGoSourceTree(sourceset_adapters.NewReadOnlyDiskTree))
	_, _, _, err = annotatortest.AnnotateEntry(t.Context(), service, resolver, filepath.ToSlash(filepath.Join(resolver.GetModuleName(), "main.pk")))
	return err
}
