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
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_adapters"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/resolver/resolver_adapters"
	"piko.sh/piko/internal/resolver/resolver_domain"

	esbuildconfig "piko.sh/piko/internal/esbuild/config"
	"piko.sh/piko/internal/sourceset/sourceset_adapters"
)

const (
	retentionFixtureCopies      = 9
	retentionPeakSampleInterval = time.Millisecond
	retentionGCPercent          = 20
)

var (
	retentionSkippedDirectories = map[string]bool{"bin": true, "dist": true, "cmd": true}
)

func newRetentionTestService(t *testing.T, srcDir string) (*annotator_domain.AnnotatorService, resolver_domain.ResolverPort) {
	t.Helper()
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
		CompilationLogLevel: slog.LevelError,
	}, annotator_domain.WithGoSourceTree(sourceset_adapters.NewReadOnlyDiskTree))
	return service, resolver
}

func TestAnnotatorService_TreeRetentionKeepsDiagnosticsAndFacts(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping annotator service project integration tests in short mode")
	}

	srcDir, err := filepath.Abs(filepath.Join("testdata", "01_multi_page_simple", "src"))
	require.NoError(t, err)
	service, resolver := newRetentionTestService(t, srcDir)
	entryPoints := []annotator_dto.EntryPoint{
		{Path: resolver.GetModuleName() + "/main.pk", IsPage: true},
		{Path: resolver.GetModuleName() + "/about.pk", IsPage: true},
	}
	kept := filepath.Join(srcDir, "main.pk")

	batched, _, err := service.AnnotateProject(t.Context(), entryPoints,
		annotator_domain.WithFaultTolerance(), annotator_domain.WithEditorScopes())
	require.NoError(t, err)

	recorder := &streamRecorder{}
	released, _, err := service.AnnotateProject(t.Context(), entryPoints,
		annotator_domain.WithFaultTolerance(), annotator_domain.WithEditorScopes(),
		annotator_domain.WithAnnotatedComponentSink(annotator_dto.AnnotatedComponentSink{Deliver: recorder.deliver}),
		annotator_domain.WithTreeRetention(annotator_dto.TreeRetention{Keep: func(sourcePath string) bool { return sourcePath == kept }}))
	require.NoError(t, err)

	require.ElementsMatch(t, slices.Collect(maps.Keys(batched.ComponentResults)), slices.Collect(maps.Keys(released.ComponentResults)))
	assert.ElementsMatch(t, diagnosticKeys(batched.AllDiagnostics), diagnosticKeys(released.AllDiagnostics))
	assert.Equal(t, batched.FinalAssetManifest, released.FinalAssetManifest)
	releasedCount := 0
	for hashedName, result := range released.ComponentResults {
		sourcePath := released.VirtualModule.ComponentsByHash[hashedName].Source.SourcePath
		batchedResult := batched.ComponentResults[hashedName]
		if sourcePath == kept {
			assert.False(t, result.TreeReleased, hashedName)
			assert.NotNil(t, result.AnnotatedAST, hashedName)
			assert.NotNil(t, result.EditorScopes, hashedName)
			continue
		}
		releasedCount++
		assert.True(t, result.TreeReleased, hashedName)
		assert.Nil(t, result.AnnotatedAST, hashedName)
		assert.Nil(t, result.EditorScopes, hashedName)
		assert.Equal(t, batchedResult.StyleBlock, result.StyleBlock, hashedName)
		assert.Equal(t, batchedResult.AssetDependencies, result.AssetDependencies, hashedName)
		assert.Equal(t, batchedResult.CustomTags, result.CustomTags, hashedName)
		assert.Equal(t, batchedResult.ClientScriptFacts, result.ClientScriptFacts, hashedName)
	}
	require.Positive(t, releasedCount)

	require.Len(t, recorder.events, len(released.ComponentResults))
	for _, event := range recorder.events {
		require.NotNil(t, event.Result.AnnotatedAST, "sinks receive the tree before it is released: %s", event.HashedName)
		assert.False(t, event.Result.TreeReleased)
	}
}

func TestAnnotatorService_TreeRetentionBoundsPeakHeap(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the large-fixture peak heap guard in short mode")
	}

	srcDir := buildRetentionFixture(t)
	previous := debug.SetGCPercent(retentionGCPercent)
	t.Cleanup(func() { debug.SetGCPercent(previous) })

	keptPage := filepath.Join(srcDir, "pages", "actions", "button.pk")
	streamedPeak, streamedComponents, streamedDiagnostics := measureAnnotationPeak(t, srcDir,
		annotator_dto.TreeRetention{Keep: func(sourcePath string) bool { return sourcePath == keptPage }})
	batchedPeak, batchedComponents, batchedDiagnostics := measureAnnotationPeak(t, srcDir, annotator_dto.TreeRetention{})

	t.Logf("components %d; peak heap growth: every tree kept %.1f MiB, one tree kept %.1f MiB",
		batchedComponents, float64(batchedPeak)/(1<<20), float64(streamedPeak)/(1<<20))
	require.Equal(t, batchedComponents, streamedComponents)
	require.Greater(t, batchedComponents, 300)
	require.ElementsMatch(t, batchedDiagnostics, streamedDiagnostics)
	require.Less(t, float64(streamedPeak), 0.85*float64(batchedPeak),
		"releasing trees as components finish must keep the run's peak heap well below holding every tree")
}

func measureAnnotationPeak(t *testing.T, srcDir string, retention annotator_dto.TreeRetention) (uint64, int, []string) {
	t.Helper()
	runtime.GC()
	service, resolver := newRetentionTestService(t, srcDir)
	entryPoints := discoverRetentionEntryPoints(t, srcDir, resolver.GetModuleName())
	runtime.GC()
	baseline := heapObjectBytes()

	stop := make(chan struct{})
	var peak uint64
	var wg sync.WaitGroup
	wg.Go(func() {
		ticker := time.NewTicker(retentionPeakSampleInterval)
		defer ticker.Stop()
		for {
			peak = max(peak, heapObjectBytes())
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
		}
	})
	result, _, err := service.AnnotateProject(t.Context(), entryPoints,
		annotator_domain.WithFaultTolerance(), annotator_domain.WithEditorScopes(), annotator_domain.WithTreeRetention(retention))
	close(stop)
	wg.Wait()
	require.NoError(t, err)
	require.NotNil(t, result)
	runtime.KeepAlive(service)
	return peak - min(peak, baseline), len(result.ComponentResults), diagnosticKeys(result.AllDiagnostics)
}

func heapObjectBytes() uint64 {
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(samples)
	return samples[0].Value.Uint64()
}

func discoverRetentionEntryPoints(t *testing.T, srcDir, moduleName string) []annotator_dto.EntryPoint {
	t.Helper()
	var entryPoints []annotator_dto.EntryPoint
	for _, folder := range []string{"pages", "partials"} {
		require.NoError(t, filepath.WalkDir(filepath.Join(srcDir, folder), func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil || entry.IsDir() || !strings.HasSuffix(path, ".pk") {
				return walkErr
			}
			relative, err := filepath.Rel(srcDir, path)
			if err != nil {
				return err
			}
			entryPoints = append(entryPoints, annotator_dto.EntryPoint{Path: moduleName + "/" + filepath.ToSlash(relative), IsPage: folder == "pages"})
			return nil
		}))
	}
	return entryPoints
}

func buildRetentionFixture(t *testing.T) string {
	t.Helper()
	return buildRetentionFixtureWithCopies(t, retentionFixtureCopies)
}

func buildRetentionFixtureWithCopies(t *testing.T, copies int) string {
	t.Helper()
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	require.NoError(t, err)
	source := filepath.Join(repoRoot, "examples", "scenarios", "019_m3e_components", "src")
	destination := filepath.Join(t.TempDir(), "src")
	copyRetentionTree(t, source, destination, true)
	pinRetentionReplace(t, destination, repoRoot)
	pagesDir := filepath.Join(destination, "pages")
	entries, err := os.ReadDir(pagesDir)
	require.NoError(t, err)
	for copyIndex := 1; copyIndex <= copies; copyIndex++ {
		copyDir := filepath.Join(pagesDir, "copy"+strconv.Itoa(copyIndex))
		for _, entry := range entries {
			copyRetentionTree(t, filepath.Join(pagesDir, entry.Name()), filepath.Join(copyDir, entry.Name()), false)
		}
	}
	return destination
}

func copyRetentionTree(t *testing.T, source, destination string, skipBuildOutputs bool) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if skipBuildOutputs && relative != "." && (retentionSkippedDirectories[entry.Name()] || strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(destination, relative), 0o750)
		}
		if skipBuildOutputs && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "go.work" || entry.Name() == "go.work.sum") {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(destination, relative), content, 0o600)
	}))
}

func pinRetentionReplace(t *testing.T, moduleRoot, repoRoot string) {
	t.Helper()
	goModPath := filepath.Join(moduleRoot, "go.mod")
	content, err := os.ReadFile(goModPath)
	require.NoError(t, err)
	lines := strings.Split(string(content), "\n")
	for index, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "replace piko.sh/piko =>") {
			lines[index] = "replace piko.sh/piko => " + repoRoot
		}
	}
	require.NoError(t, os.WriteFile(goModPath, []byte(strings.Join(lines, "\n")), 0o600))
}
