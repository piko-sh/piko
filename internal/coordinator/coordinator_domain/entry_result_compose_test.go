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

package coordinator_domain

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_adapters"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/annotator/annotator_test/componentguard"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/cssinliner"
	esbuildconfig "piko.sh/piko/internal/esbuild/config"
	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/resolver/resolver_adapters"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/sourceset/sourceset_adapters"
)

type stagedMockAnnotator struct {
	*mockAnnotator
	stages *annotator_domain.AnnotatorService
}

func (a stagedMockAnnotator) CompleteProjectResult(ctx context.Context, result *annotator_dto.ProjectAnnotationResult, faultTolerant bool) error {
	return a.stages.CompleteProjectResult(ctx, result, faultTolerant)
}

func composeTestImage() *ast_domain.TemplateNode {
	return &ast_domain.TemplateNode{
		TagName:    "piko:img",
		NodeType:   ast_domain.NodeElement,
		Attributes: []ast_domain.HTMLAttribute{{Name: "src", Value: "img/x.jpg"}},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			Srcset: []ast_domain.ResponsiveVariantMetadata{{Density: "2x"}},
		},
	}
}

func composeTestModule() *annotator_dto.VirtualModule {
	return &annotator_dto.VirtualModule{ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
		"page_a": {HashedName: "page_a", Source: &annotator_dto.ParsedComponent{SourcePath: "/project/pages/a.pk"}},
		"page_b": {HashedName: "page_b", Source: &annotator_dto.ParsedComponent{SourcePath: "/project/pages/b.pk"}},
	}}
}

func composeTestPlan(cached *entryResult, freshEvent *annotator_dto.AnnotatedComponentEvent) *entryReusePlan {
	collector := newEntryResultCollector(nil)
	collector.deliver(freshEvent)
	return &entryReusePlan{
		stages:     annotator_domain.NewAnnotatorService(&annotator_domain.AnnotatorServiceConfig{}),
		collector:  collector,
		keys:       map[string]string{"page_a": "key-a", "page_b": "key-b"},
		reused:     map[string]*entryResult{"page_b": cached},
		reannotate: []string{"page_a"},
	}
}

func warning(path, message string) *ast_domain.Diagnostic {
	return &ast_domain.Diagnostic{Severity: ast_domain.Warning, Message: message, SourcePath: path}
}

func TestComposeEntryResults_MergesCachedAndFreshComponents(t *testing.T) {
	t.Parallel()

	module := composeTestModule()
	image := composeTestImage()
	cachedResult := &annotator_dto.AnnotationResult{
		AnnotatedAST:  &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{image}},
		VirtualModule: &annotator_dto.VirtualModule{},
		AssetDependencies: []*annotator_dto.StaticAssetDependency{
			{SourcePath: "img/x.jpg", AssetType: "img", TransformationParams: map[string]string{}},
		},
	}
	shared := warning("/project/partials/card.pk", "shared warning")
	warningA := warning("/project/pages/a.pk", "a warning")
	warningB := warning("/project/pages/b.pk", "b warning")
	freshResult := &annotator_dto.AnnotationResult{AnnotatedAST: &ast_domain.TemplateAST{}}
	plan := composeTestPlan(
		&entryResult{result: cachedResult, diagnostics: []*ast_domain.Diagnostic{warningB, warning("/project/partials/card.pk", "shared warning")}},
		&annotator_dto.AnnotatedComponentEvent{HashedName: "page_a", Result: freshResult, Diagnostics: []*ast_domain.Diagnostic{warningA, shared}},
	)
	fresh := &annotator_dto.ProjectAnnotationResult{
		ComponentResults:        map[string]*annotator_dto.AnnotationResult{"page_a": freshResult},
		VirtualModule:           module,
		AnnotatedComponentCount: 1,
	}

	composed, err := composeEntryResults(t.Context(), plan, &coordinator_dto.BuildRequest{}, fresh, nil)

	require.NoError(t, err)
	assert.Equal(t, 2, composed.AnnotatedComponentCount)
	assert.Same(t, freshResult, composed.ComponentResults["page_a"])
	reused := composed.ComponentResults["page_b"]
	require.NotNil(t, reused)
	assert.NotSame(t, cachedResult, reused)
	assert.Same(t, cachedResult.AnnotatedAST, reused.AnnotatedAST, "annotated ASTs are read-only, so a reused result shares the cached one")
	assert.Same(t, module, reused.VirtualModule)
	assert.Equal(t, []*ast_domain.Diagnostic{warningA, shared, warningB}, composed.AllDiagnostics)
	require.Len(t, composed.FinalAssetManifest, 1)
	assert.NotNil(t, image.GoAnnotations.Srcset, "the cached AST is never written to")
	assert.Equal(t, image.GoAnnotations.Srcset, reused.AnnotatedAST.RootNodes[0].GoAnnotations.Srcset, "the shared AST keeps its node's own srcset")
}

func TestComposeEntryResults_DiagnosticsOrderIsStable(t *testing.T) {
	t.Parallel()

	var first []string
	for range 20 {
		plan := composeTestPlan(
			&entryResult{result: &annotator_dto.AnnotationResult{}, diagnostics: []*ast_domain.Diagnostic{warning("/b.pk", "b1"), warning("/b.pk", "b2")}},
			&annotator_dto.AnnotatedComponentEvent{HashedName: "page_a", Diagnostics: []*ast_domain.Diagnostic{warning("/a.pk", "a1")}},
		)
		fresh := &annotator_dto.ProjectAnnotationResult{
			ComponentResults: map[string]*annotator_dto.AnnotationResult{"page_a": {}},
			VirtualModule:    composeTestModule(),
		}
		composed, err := composeEntryResults(t.Context(), plan, &coordinator_dto.BuildRequest{}, fresh, nil)
		require.NoError(t, err)
		messages := make([]string, 0, len(composed.AllDiagnostics))
		for _, diagnostic := range composed.AllDiagnostics {
			messages = append(messages, diagnostic.Message)
		}
		if first == nil {
			first = messages
			continue
		}
		assert.Equal(t, first, messages)
	}
	assert.Equal(t, []string{"a1", "b1", "b2"}, first)
}

func TestComposeEntryResults_ErrorsFollowTheRequestsFaultTolerance(t *testing.T) {
	t.Parallel()

	failing := &ast_domain.Diagnostic{Severity: ast_domain.Error, Message: "broken", SourcePath: "/project/pages/b.pk"}
	compose := func(faultTolerant bool) error {
		plan := composeTestPlan(
			&entryResult{result: &annotator_dto.AnnotationResult{}, diagnostics: []*ast_domain.Diagnostic{failing}},
			&annotator_dto.AnnotatedComponentEvent{HashedName: "page_a"},
		)
		fresh := &annotator_dto.ProjectAnnotationResult{ComponentResults: map[string]*annotator_dto.AnnotationResult{}, VirtualModule: composeTestModule()}
		_, err := composeEntryResults(t.Context(), plan, &coordinator_dto.BuildRequest{FaultTolerant: faultTolerant}, fresh, nil)
		return err
	}

	_, isSemantic := errors.AsType[*annotator_domain.SemanticError](compose(false))
	assert.True(t, isSemantic)
	assert.NoError(t, compose(true))
}

func TestComposeEntryResults_PassesThroughWithoutAPlanOrOnFailure(t *testing.T) {
	t.Parallel()

	fresh := &annotator_dto.ProjectAnnotationResult{}
	result, err := composeEntryResults(t.Context(), nil, &coordinator_dto.BuildRequest{}, fresh, nil)
	assert.Same(t, fresh, result)
	assert.NoError(t, err)

	failure := errors.New("pipeline failed")
	plan := composeTestPlan(&entryResult{}, &annotator_dto.AnnotatedComponentEvent{HashedName: "page_a"})
	result, err = composeEntryResults(t.Context(), plan, &coordinator_dto.BuildRequest{}, fresh, failure)
	assert.Same(t, fresh, result)
	assert.ErrorIs(t, err, failure)
}

func TestStoreEntryResults_ServesOnlyWhileImportedStylesheetsAreUnchanged(t *testing.T) {
	t.Parallel()

	service := newTargetedTestService(&mockAnnotator{})
	collector := newEntryResultCollector(nil)
	collector.deliver(&annotator_dto.AnnotatedComponentEvent{HashedName: "page_a"})
	result := &annotator_dto.ProjectAnnotationResult{ComponentResults: map[string]*annotator_dto.AnnotationResult{
		"page_a": {ImportedStylePaths: []string{"/project/styles/theme.css"}},
	}}
	contents := map[string][]byte{"/project/styles/theme.css": []byte("a { color: red }")}

	service.storeEntryResults(t.Context(), entryKeySet{keys: map[string]string{"page_a": "key-a"}, durable: false}, collector, result, contents, 0, nil)

	_, hit := service.reusableEntry(t.Context(), "key-a", nil, contents, nil)
	assert.True(t, hit)
	_, hit = service.reusableEntry(t.Context(), "key-a", nil, map[string][]byte{"/project/styles/theme.css": []byte("a { color: blue }")}, nil)
	assert.False(t, hit, "an edited stylesheet is a miss")
	_, hit = service.reusableEntry(t.Context(), "key-a", nil, map[string][]byte{}, nil)
	assert.False(t, hit, "an unreadable stylesheet is a miss")
	_, hit = service.reusableEntry(t.Context(), "", nil, contents, nil)
	assert.False(t, hit)
}

func TestStoreEntryResults_SkipsInvalidatedBuildsAndEditorScopes(t *testing.T) {
	t.Parallel()

	service := newTargetedTestService(&mockAnnotator{})
	collector := newEntryResultCollector(nil)
	collector.deliver(&annotator_dto.AnnotatedComponentEvent{HashedName: "page_a"})
	collector.deliver(&annotator_dto.AnnotatedComponentEvent{HashedName: "page_b"})
	result := &annotator_dto.ProjectAnnotationResult{ComponentResults: map[string]*annotator_dto.AnnotationResult{
		"page_a": {},
		"page_b": {EditorScopes: annotator_dto.NewEditorScopeFrames(annotator_dto.EditorScopeFrameKey{}, &annotator_dto.EditorScope{})},
	}}
	keys := entryKeySet{keys: map[string]string{"page_a": "key-a", "page_b": "key-b"}, durable: false}

	service.invalidationEpoch.Add(1)
	service.storeEntryResults(t.Context(), keys, collector, result, nil, 0, nil)
	assert.Equal(t, 0, service.entryResults.size())

	service.storeEntryResults(t.Context(), keys, collector, result, nil, 1, nil)
	assert.Equal(t, 1, service.entryResults.size(), "results with editor scopes are not kept")

	require.NoError(t, service.Invalidate(t.Context()))
	assert.Equal(t, 0, service.entryResults.size(), "invalidation clears per-entry results")
}

func TestPlanEntryReuse_OnlyFullBuildsWithProjectWideStagesTakePart(t *testing.T) {
	t.Parallel()

	module := composeTestModule()
	entry := &IntrospectionCacheEntry{VirtualModule: module, TypeResolver: &annotator_domain.TypeResolver{}}
	contents := map[string][]byte{"/project/pages/a.pk": []byte("a"), "/project/pages/b.pk": []byte("b")}

	plain := newTargetedTestService(&mockAnnotator{})
	assert.Nil(t, plain.planEntryReuse(t.Context(), &coordinator_dto.BuildRequest{}, entry, "tier1", contents, nil))

	staged := newTargetedTestService(&mockAnnotator{})
	staged.annotator = stagedMockAnnotator{mockAnnotator: &mockAnnotator{}, stages: annotator_domain.NewAnnotatorService(&annotator_domain.AnnotatorServiceConfig{})}
	editor := &coordinator_dto.BuildRequest{Kind: coordinator_dto.RequestEditor}
	assert.Nil(t, staged.planEntryReuse(t.Context(), editor, entry, "tier1", contents, nil))

	request := &coordinator_dto.BuildRequest{}
	cold := staged.planEntryReuse(t.Context(), request, entry, "tier1", contents, nil)
	require.NotNil(t, cold)
	assert.Equal(t, []string{"page_a", "page_b"}, cold.reannotate)

	staged.entryResults.put(cold.keys["page_b"], &entryResult{result: &annotator_dto.AnnotationResult{}})
	warm := staged.planEntryReuse(t.Context(), request, entry, "tier1", contents, nil)
	require.NotNil(t, warm)
	assert.Equal(t, []string{"page_a"}, warm.reannotate)
	assert.Contains(t, warm.reused, "page_b")
	assert.Len(t, warm.annotationOptions(), 2)
	assert.Nil(t, (*entryReusePlan)(nil).annotationOptions())
}

const (
	entryReuseFixture = "../../annotator/annotator_test/service_project/testdata/01_multi_page_simple/src"
)

type overlayReader struct {
	overrides map[string][]byte
	mu        sync.Mutex
}

func (r *overlayReader) ReadFile(_ context.Context, path string) ([]byte, error) {
	r.mu.Lock()
	content, ok := r.overrides[path]
	r.mu.Unlock()
	if ok {
		return content, nil
	}
	return os.ReadFile(path)
}

func (r *overlayReader) StatFile(_ context.Context, filePath string) (fs.FileInfo, error) {
	r.mu.Lock()
	content, ok := r.overrides[filePath]
	r.mu.Unlock()
	if ok {
		return cssinliner.NewMemoryFileInfo(filePath, content), nil
	}
	return os.Stat(filePath)
}

func (r *overlayReader) edit(t *testing.T, path, old, replacement string) {
	t.Helper()
	content, err := r.ReadFile(t.Context(), path)
	require.NoError(t, err)
	require.Contains(t, string(content), old)
	r.mu.Lock()
	r.overrides[path] = []byte(strings.Replace(string(content), old, replacement, 1))
	r.mu.Unlock()
}

type entryReuseHarness struct {
	annotator *annotator_domain.AnnotatorService
	cache     *componentguard.Cache
	resolver  resolver_domain.ResolverPort
	reader    *overlayReader
	baseDir   string
	entries   []annotator_dto.EntryPoint
}

func newEntryReuseHarness(t *testing.T) *entryReuseHarness {
	t.Helper()
	return newFixtureHarness(t, entryReuseFixture, []annotator_dto.EntryPoint{
		{Path: "main.pk", IsPage: true},
		{Path: "about.pk", IsPage: true},
		{Path: "partials/header.pk"},
	})
}

func newFixtureHarness(t *testing.T, fixture string, relativeEntries []annotator_dto.EntryPoint) *entryReuseHarness {
	t.Helper()
	baseDir, err := filepath.Abs(fixture)
	require.NoError(t, err)
	resolver := resolver_adapters.NewLocalModuleResolver(baseDir)
	require.NoError(t, resolver.DetectLocalModule(t.Context()))
	reader := &overlayReader{overrides: make(map[string][]byte), mu: sync.Mutex{}}
	inspectorConfig := func(baseDir, moduleName string) inspector_dto.Config {
		return inspector_dto.Config{BaseDir: baseDir, ModuleName: moduleName}
	}
	typeBuilder := inspector_domain.NewTypeBuilder(
		inspectorConfig(baseDir, resolver.GetModuleName()),
		inspector_domain.WithProvider(inspector_adapters.NewInMemoryProvider(nil)),
	)
	cache := componentguard.NewCache(annotator_adapters.NewComponentCache())
	annotator := annotator_domain.NewAnnotatorService(&annotator_domain.AnnotatorServiceConfig{
		Resolver:            resolver,
		FSReader:            reader,
		TypeInspector:       annotator_domain.NewTypeInspectorBuilderAdapter(typeBuilder.PrepareForBuild),
		TypeInspectorConfig: inspectorConfig,
		CSSProcessor: annotator_domain.NewCSSProcessor(esbuildconfig.LoaderCSS,
			&esbuildconfig.Options{MinifyWhitespace: true, MinifySyntax: true}, resolver),
		Cache:               cache,
		CompilationLogLevel: slog.LevelInfo,
	}, annotator_domain.WithGoSourceTree(sourceset_adapters.NewReadOnlyDiskTree))
	entries := make([]annotator_dto.EntryPoint, len(relativeEntries))
	for index, entry := range relativeEntries {
		entry.Path = resolver.GetModuleName() + "/" + entry.Path
		entries[index] = entry
	}
	return &entryReuseHarness{
		annotator: annotator,
		cache:     cache,
		resolver:  resolver,
		reader:    reader,
		baseDir:   baseDir,
		entries:   entries,
	}
}

func (h *entryReuseHarness) newCoordinator() *coordinatorService {
	return newCoordinatorService(h.annotator, newMockCache(), newMockIntrospectionCache(), h.reader, h.resolver, applyCoordinatorOptions())
}

func (h *entryReuseHarness) build(t *testing.T, service *coordinatorService) (*annotator_dto.ProjectAnnotationResult, int) {
	t.Helper()
	var annotated atomic.Int64
	request := coordinator_dto.NewFullBuild(h.entries, "entry-reuse-test").
		WithAnnotatedComponentSink(annotator_dto.AnnotatedComponentSink{
			Deliver: func(*annotator_dto.AnnotatedComponentEvent) { annotated.Add(1) },
		}).BuildRequest()
	prepared, err := service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	result, err := service.executeBuild(t.Context(), prepared.inputHash, request, prepared.loadContents, prepared.snapshot)
	require.NoError(t, err)
	require.NotNil(t, result)
	return result, int(annotated.Load())
}

func TestEntryReuse_TemplateEditReannotatesOnlyAffectedEntries(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newEntryReuseHarness(t)
	service := harness.newCoordinator()

	_, cold := harness.build(t, service)
	assert.Equal(t, 3, cold, "the first build annotates every component")

	harness.reader.edit(t, filepath.Join(harness.baseDir, "about.pk"), "<p>This is the about page.</p>", "<p>Edited about page.</p>")
	composed, edited := harness.build(t, service)
	assert.Equal(t, 1, edited, "a page edit re-annotates only that page")
	assertEquivalentToColdBuild(t, harness, composed)

	harness.reader.edit(t, filepath.Join(harness.baseDir, "partials", "header.pk"), "<strong>{{ props.Title }}</strong>", "<em>{{ props.Title }}</em>")
	composed, edited = harness.build(t, service)
	assert.Equal(t, 3, edited, "a partial edit re-annotates the partial and every importer")
	assertEquivalentToColdBuild(t, harness, composed)

	harness.reader.edit(t, filepath.Join(harness.baseDir, "main.pk"), "Welcome Home", "Welcome Back")
	composed, edited = harness.build(t, service)
	assert.Equal(t, 1, edited)
	assertEquivalentToColdBuild(t, harness, composed)
}

func assertEquivalentToColdBuild(t *testing.T, harness *entryReuseHarness, composed *annotator_dto.ProjectAnnotationResult) {
	t.Helper()
	cold, _ := harness.build(t, harness.newCoordinator())
	assertEquivalentResults(t, cold, composed)
}

func assertEquivalentResults(t *testing.T, cold, composed *annotator_dto.ProjectAnnotationResult) {
	t.Helper()
	require.ElementsMatch(t, slices.Collect(maps.Keys(cold.ComponentResults)), slices.Collect(maps.Keys(composed.ComponentResults)))
	for hashedName, coldResult := range cold.ComponentResults {
		composedResult := composed.ComponentResults[hashedName]
		assert.Equal(t, ast_domain.DumpAST(t.Context(), coldResult.AnnotatedAST), ast_domain.DumpAST(t.Context(), composedResult.AnnotatedAST), hashedName)
		assert.Equal(t, ast_domain.SerialiseASTToGoFileContent(coldResult.AnnotatedAST, "test"),
			ast_domain.SerialiseASTToGoFileContent(composedResult.AnnotatedAST, "test"), hashedName)
		assert.Equal(t, coldResult.StyleBlock, composedResult.StyleBlock, hashedName)
		assert.Equal(t, coldResult.AssetDependencies, composedResult.AssetDependencies, hashedName)
		assert.Same(t, composed.VirtualModule, composedResult.VirtualModule, hashedName)
	}
	assert.Equal(t, cold.FinalAssetManifest, composed.FinalAssetManifest)
	assert.Equal(t, cold.AnnotatedComponentCount, composed.AnnotatedComponentCount)
	assert.ElementsMatch(t, diagnosticIdentities(cold.AllDiagnostics), diagnosticIdentities(composed.AllDiagnostics))
}

func diagnosticIdentities(diagnostics []*ast_domain.Diagnostic) []string {
	identities := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		identities = append(identities, fmt.Sprintf("%s:%d:%d:%s:%s", diagnostic.SourcePath,
			diagnostic.Location.Line, diagnostic.Location.Column, diagnostic.Severity, diagnostic.Message))
	}
	return identities
}
