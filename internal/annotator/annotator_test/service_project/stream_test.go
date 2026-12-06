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

package service_project_test

import (
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_adapters"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/resolver/resolver_adapters"

	esbuildconfig "piko.sh/piko/internal/esbuild/config"
	"piko.sh/piko/internal/sourceset/sourceset_adapters"
)

type streamRecorder struct {
	events []*annotator_dto.AnnotatedComponentEvent
	mu     sync.Mutex
}

func (r *streamRecorder) deliver(event *annotator_dto.AnnotatedComponentEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
}

func TestAnnotatorService_StreamingLeavesTheResultUnchanged(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping annotator service project integration tests in short mode")
	}

	srcDir, err := filepath.Abs(filepath.Join("testdata", "01_multi_page_simple", "src"))
	require.NoError(t, err)
	resolver := resolver_adapters.NewLocalModuleResolver(srcDir)
	require.NoError(t, resolver.DetectLocalModule(t.Context()))
	service := annotator_domain.NewAnnotatorService(&annotator_domain.AnnotatorServiceConfig{
		Resolver: resolver,
		FSReader: &realFSReader{},
		TypeInspector: annotator_domain.NewTypeInspectorBuilderAdapter(inspector_domain.NewTypeBuilder(
			inspector_dto.Config{BaseDir: srcDir, ModuleName: resolver.GetModuleName()},
			inspector_domain.WithProvider(inspector_adapters.NewInMemoryProvider(nil)),
		).PrepareForBuild),
		TypeInspectorConfig: harnessTypeInspectorConfig,
		CSSProcessor: annotator_domain.NewCSSProcessor(esbuildconfig.LoaderCSS,
			&esbuildconfig.Options{MinifyWhitespace: true, MinifySyntax: true}, resolver),
		Cache:               annotator_adapters.NewComponentCache(),
		CompilationLogLevel: slog.LevelInfo,
	}, annotator_domain.WithGoSourceTree(sourceset_adapters.NewReadOnlyDiskTree))
	entryPoints := []annotator_dto.EntryPoint{
		{Path: resolver.GetModuleName() + "/main.pk", IsPage: true},
		{Path: resolver.GetModuleName() + "/about.pk", IsPage: true},
	}

	plain, _, err := service.AnnotateProject(t.Context(), entryPoints)
	require.NoError(t, err)

	recorder := &streamRecorder{}
	streamed, _, err := service.AnnotateProject(t.Context(), entryPoints,
		annotator_domain.WithAnnotatedComponentSink(annotator_dto.AnnotatedComponentSink{
			Deliver: recorder.deliver, FirstSourcePath: filepath.Join(srcDir, "about.pk"), Generation: 9,
		}))
	require.NoError(t, err)

	require.Len(t, recorder.events, len(streamed.ComponentResults))
	for _, event := range recorder.events {
		assert.Equal(t, uint64(9), event.Generation)
		assert.Same(t, streamed.ComponentResults[event.HashedName], event.Result, event.HashedName)
		assert.Equal(t, streamed.VirtualModule.ComponentsByHash[event.HashedName].Source.SourcePath, event.SourcePath)
	}

	require.ElementsMatch(t, slices.Collect(maps.Keys(plain.ComponentResults)), slices.Collect(maps.Keys(streamed.ComponentResults)))
	for hashedName, plainResult := range plain.ComponentResults {
		assert.Equal(t, ast_domain.DumpAST(t.Context(), plainResult.AnnotatedAST),
			ast_domain.DumpAST(t.Context(), streamed.ComponentResults[hashedName].AnnotatedAST), hashedName)
	}
	assert.Equal(t, plain.FinalAssetManifest, streamed.FinalAssetManifest)
	assert.ElementsMatch(t, diagnosticKeys(plain.AllDiagnostics), diagnosticKeys(streamed.AllDiagnostics))
}

func diagnosticKeys(diagnostics []*ast_domain.Diagnostic) []string {
	keys := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		keys = append(keys, fmt.Sprintf("%s:%d:%d:%s", diagnostic.SourcePath, diagnostic.Location.Line, diagnostic.Location.Column, diagnostic.Message))
	}
	return keys
}
