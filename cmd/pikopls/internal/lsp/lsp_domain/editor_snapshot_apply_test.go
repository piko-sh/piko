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

package lsp_domain

import (
	"context"
	"go/ast"
	"maps"
	"path"
	"strconv"
	"strings"
	"sync"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/symboltable"
)

const (
	snapshotModuleRoot = "/p"
	snapshotModuleName = "mod"
)

var (
	snapshotPages = []string{"pages/a.pk", "pages/b.pk", "pages/c.pk"}
)

type snapshotTypeFacts struct{ key string }

func (f snapshotTypeFacts) TypeFactsKey() string { return f.key }

func (snapshotTypeFacts) Weaken() annotator_dto.WeakTypeFacts { return nil }

type snapshotTestBuilder struct {
	builds int
	mu     sync.Mutex
}

func snapshotGraph() *annotator_dto.VirtualModule {
	graph := &annotator_dto.ComponentGraph{
		Components:       make(map[string]*annotator_dto.ParsedComponent),
		PathToHashedName: make(map[string]string),
		HashedNameToPath: make(map[string]string),
	}
	for _, page := range snapshotPages {
		absolute := path.Join(snapshotModuleRoot, page)
		hashed := strings.TrimSuffix(path.Base(page), ".pk") + "_hash"
		graph.Components[hashed] = &annotator_dto.ParsedComponent{SourcePath: absolute}
		graph.PathToHashedName[absolute] = hashed
		graph.HashedNameToPath[hashed] = absolute
	}
	return &annotator_dto.VirtualModule{Graph: graph}
}

func (b *snapshotTestBuilder) BuildEditorAnalysis(_ context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.EditorAnalysis, error) {
	b.mu.Lock()
	b.builds++
	build := b.builds
	b.mu.Unlock()
	results := make(map[string]*annotator_dto.AnnotationResult)
	var diagnostics []*ast_domain.Diagnostic
	for _, entry := range request.EntryPoints() {
		relative := strings.TrimPrefix(entry.Path, snapshotModuleName+"/")
		hashed := strings.TrimSuffix(path.Base(relative), ".pk") + "_hash"
		node := newTestNode("div", 1, 1)
		results[hashed] = &annotator_dto.AnnotationResult{
			AnnotatedAST: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}},
			EditorScopes: testScopeFrames(&annotator_dto.EditorScope{Symbols: symboltable.New(nil)}),
		}
		diagnostics = append(diagnostics, &ast_domain.Diagnostic{Message: "build " + strconv.Itoa(build), SourcePath: path.Join(snapshotModuleRoot, relative)})
	}
	kind := request.BuildRequest().RequestKind()
	return annotator_domain.AssembleEditorAnalysis(&annotator_dto.ProjectAnnotationResult{
		ComponentResults: results,
		VirtualModule:    snapshotGraph(),
		AllDiagnostics:   diagnostics,
		Types:            snapshotTypeFacts{key: "types"},
	}, annotator_domain.EditorAnalysisScope{ModuleRoot: snapshotModuleRoot, Generation: uint64(build), IsDelta: !kind.CoversProject()}), nil
}

func snapshotEntries() []annotator_dto.EntryPoint {
	entries := make([]annotator_dto.EntryPoint, 0, len(snapshotPages))
	for _, page := range snapshotPages {
		entries = append(entries, annotator_dto.EntryPoint{Path: snapshotModuleName + "/" + page, IsPage: true})
	}
	return entries
}

func snapshotURI(page string) protocol.DocumentURI {
	return protocol.DocumentURI("file://" + path.Join(snapshotModuleRoot, page))
}

func newSnapshotWorkspace(t *testing.T) (*workspace, *ModuleContext) {
	t.Helper()
	ws := createTestWorkspace()
	ws.coordinator = &snapshotTestBuilder{}
	ws.modules = make(map[string]*moduleAnalysisState)
	moduleCtx := &ModuleContext{ModuleRoot: snapshotModuleRoot, ModuleName: snapshotModuleName}
	gen := ws.UpdateDocument(snapshotURI(snapshotPages[0]), []byte("<template><div></div></template>"), 1)
	_, err := ws.runFullAnalysis(t.Context(), t.Context(), snapshotURI(snapshotPages[0]), moduleCtx, snapshotEntries(), gen, 1)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, ws.Close(context.Background())) })
	return ws, moduleCtx
}

func TestApplyEditorAnalysis_FullAnalysisReplacesTheSnapshot(t *testing.T) {
	base := testFullAnalysis(&annotator_dto.ProjectAnnotationResult{})
	full := testFullAnalysis(&annotator_dto.ProjectAnnotationResult{})

	assert.Same(t, full, applyEditorAnalysis(base, full))
}

func TestApplyEditorAnalysis_DeltaWritesOnlyTargetedComponents(t *testing.T) {
	builder := &snapshotTestBuilder{}
	entries := snapshotEntries()
	base, err := builder.BuildEditorAnalysis(t.Context(), coordinator_dto.NewEditorAnalysis(entries, nil, "full"))
	require.NoError(t, err)
	delta, err := builder.BuildEditorAnalysis(t.Context(), coordinator_dto.NewEditorTargetedAnalysis(entries[1:2], entries, nil, "delta"))
	require.NoError(t, err)
	baseComponents := len(base.Components)

	applied := applyEditorAnalysis(base, delta)

	assert.Len(t, base.Components, baseComponents, "the base snapshot is not modified")
	bPath := path.Join(snapshotModuleRoot, snapshotPages[1])
	assert.Same(t, delta.Components[bPath], applied.Components[bPath])
	for _, untouched := range []string{snapshotPages[0], snapshotPages[2]} {
		untouchedPath := path.Join(snapshotModuleRoot, untouched)
		assert.Same(t, base.Components[untouchedPath], applied.Components[untouchedPath])
		assert.Equal(t, base.Diagnostics.For(untouchedPath), applied.Diagnostics.For(untouchedPath))
	}
	assert.Equal(t, delta.Diagnostics.For(bPath), applied.Diagnostics.For(bPath))
	assert.False(t, applied.IsDelta)
	assert.Nil(t, applied.DiagnosticPaths)
	assert.Equal(t, delta.Generation, applied.Generation)
}

func TestApplyEditorAnalysis_DeltaInheritsWhatItDoesNotCarry(t *testing.T) {
	base := testFullAnalysis(&annotator_dto.ProjectAnnotationResult{VirtualModule: snapshotGraph(), Types: snapshotTypeFacts{key: "base"}})
	delta := &annotator_dto.EditorAnalysis{IsDelta: true}

	applied := applyEditorAnalysis(base, delta)

	assert.Same(t, base.VirtualModule, applied.VirtualModule)
	assert.Equal(t, base.Types, applied.Types)
	assert.Equal(t, base.ReverseDeps, applied.ReverseDeps)
}

func TestEditorSnapshot_KeystrokesPinOneSnapshotPerModule(t *testing.T) {
	ws, moduleCtx := newSnapshotWorkspace(t)
	entries := snapshotEntries()

	for keystroke := range 10 {
		uri := snapshotURI(snapshotPages[keystroke%len(snapshotPages)])
		gen := ws.UpdateDocument(uri, []byte("<template><div>"+strings.Repeat("x", keystroke)+"</div></template>"), int32(keystroke+2))
		document, err := ws.runScopedAnalysis(t.Context(), t.Context(), uri, moduleCtx, entries, gen, uint64(keystroke+2))
		require.NoError(t, err)
		require.NotNil(t, document)
	}

	ws.mu.RLock()
	defer ws.mu.RUnlock()
	require.Len(t, ws.modules, 1)
	current := ws.modules[snapshotModuleRoot].snapshot.Load()
	pinned := map[*annotator_dto.EditorAnalysis]bool{current: true}
	require.Len(t, ws.documents, len(snapshotPages))
	for uri, document := range ws.documents {
		pinned[document.snapshot()] = true
		filePath, err := uriToPath(uri)
		require.NoError(t, err)
		assert.Same(t, current.Component(filePath).Annotation, document.annotation(), "the document holds its own component")
	}
	assert.Len(t, pinned, 1, "documents and module state pin one snapshot per module")
}

func TestEditorSnapshot_ApplyConcurrentWithFeatureReads(t *testing.T) {
	ws, moduleCtx := newSnapshotWorkspace(t)
	builder := &snapshotTestBuilder{}
	entries := snapshotEntries()
	firstURI := snapshotURI(snapshotPages[0])
	firstPath := path.Join(snapshotModuleRoot, snapshotPages[0])
	document, ok := ws.GetDocument(firstURI)
	require.True(t, ok)

	var wg sync.WaitGroup
	wg.Go(func() {
		for round := range 200 {
			delta, err := builder.BuildEditorAnalysis(context.Background(),
				coordinator_dto.NewEditorTargetedAnalysis(entries[round%len(entries):round%len(entries)+1], entries, nil, "race"))
			if err != nil {
				return
			}
			ws.mu.Lock()
			ws.moduleStateLocked(snapshotModuleRoot).apply(moduleCtx, delta, uint64(round+2))
			ws.mu.Unlock()
		}
	})
	for range 4 {
		wg.Go(func() {
			for range 200 {
				snapshot := document.snapshot()
				if component := snapshot.Component(firstPath); component != nil && component.Annotation != nil {
					_, _ = annotator_domain.EditorScopeOf(component.Annotation, component.Annotation.AnnotatedAST.RootNodes[0])
				}
				_ = snapshot.Diagnostics.For(firstPath)
				_ = len(snapshot.ReverseDeps)
				_ = document.virtualModule()
				_ = ws.moduleTypeFacts()
				_ = ws.moduleReverseDependencies(snapshotModuleRoot)
			}
		})
	}
	wg.Wait()

	assert.Same(t, ws.modules[snapshotModuleRoot].snapshot.Load(), document.snapshot())
}

func TestEditorSnapshot_FallbackInsideAnInlinedPartialResolves(t *testing.T) {
	pagePath := "/p/pages/index.pk"
	partialPath := "/p/partials/card.pk"
	pageTable := symboltable.New(nil)
	pageTable.Define(symboltable.Symbol{Name: "state", TypeInfo: &ast_domain.ResolvedTypeInfo{TypeExpression: ast.NewIdent("Response")}})
	partialTable := symboltable.New(nil)
	partialTable.Define(symboltable.Symbol{Name: "props", TypeInfo: &ast_domain.ResolvedTypeInfo{TypeExpression: ast.NewIdent("Props")}})
	pageNode := markTestOrigin(newTestNode("main", 1, 1), testPageHash, pagePath)
	inlinedNode := markTestPartialRoot(newTestNode("h1", 2, 1), partialPath)
	graph := &annotator_dto.ComponentGraph{
		Components: map[string]*annotator_dto.ParsedComponent{
			"index_hash": {SourcePath: pagePath, PikoImports: []annotator_dto.PikoImport{{Path: "mod/partials/card.pk"}}},
			"card_hash":  {SourcePath: partialPath},
		},
		PathToHashedName: map[string]string{pagePath: "index_hash", partialPath: "card_hash"},
		HashedNameToPath: map[string]string{"index_hash": pagePath, "card_hash": partialPath},
	}
	base := testFullAnalysis(&annotator_dto.ProjectAnnotationResult{VirtualModule: &annotator_dto.VirtualModule{Graph: graph}})
	virtualModule := withTestComponents(&annotator_dto.VirtualModule{Graph: graph})
	delta := testDeltaAnalysis(&annotator_dto.ProjectAnnotationResult{
		VirtualModule: virtualModule,
		ComponentResults: map[string]*annotator_dto.AnnotationResult{"index_hash": {
			AnnotatedAST:  &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{pageNode, inlinedNode}},
			VirtualModule: virtualModule,
			EditorScopes:  testPageAndPartialFrames(pageTable, partialTable),
		}},
	})
	ws := createTestWorkspace()
	ws.docCache.Set("file://"+protocol.DocumentURI(pagePath), []byte("<template></template>"))
	module := newEditorModuleSnapshot(applyEditorAnalysis(base, delta))

	document := ws.createDocumentFromAnalysis(t.Context(), protocol.DocumentURI("file://"+pagePath), module.Load(), module, &ModuleContext{})

	require.NotNil(t, document.resolveIdentifierFromNode(t.Context(), "props", inlinedNode), "the inlined node resolves in the partial's scope")
	resolved := document.resolveIdentifierFromFallbackContext(t.Context(), "props")
	require.NotNil(t, resolved, "the fallback reaches the inlined partial's scope")
	assert.Equal(t, "Props", resolved.TypeExpression.(*ast.Ident).Name)
	assert.Equal(t, "mod/pages", document.ownPackageScope().CurrentGoFullPackagePath, "the page's own scope comes first")
}

func benchmarkEditorSnapshot(componentCount int) (*annotator_dto.EditorAnalysis, *annotator_dto.EditorAnalysis) {
	components := make(map[string]*annotator_dto.EditorComponent, componentCount)
	diagnostics := make([]*ast_domain.Diagnostic, 0, componentCount/10)
	for index := range componentCount {
		sourcePath := snapshotModuleRoot + "/pages/component_" + strconv.Itoa(index) + ".pk"
		components[sourcePath] = &annotator_dto.EditorComponent{SourcePath: sourcePath}
		if index%10 == 0 {
			diagnostics = append(diagnostics, &ast_domain.Diagnostic{SourcePath: sourcePath, Message: "warning"})
		}
	}
	base := &annotator_dto.EditorAnalysis{
		Components:  components,
		Diagnostics: annotator_dto.IndexDiagnostics(diagnostics),
		ModuleRoot:  snapshotModuleRoot,
	}
	editedPath := snapshotModuleRoot + "/pages/component_0.pk"
	delta := &annotator_dto.EditorAnalysis{
		Components:      map[string]*annotator_dto.EditorComponent{editedPath: {SourcePath: editedPath}},
		Diagnostics:     annotator_dto.IndexDiagnostics(nil),
		DiagnosticPaths: map[string]bool{editedPath: true},
		ModuleRoot:      snapshotModuleRoot,
		IsDelta:         true,
	}
	return base, delta
}

func BenchmarkApplyEditorAnalysisDeltaOn500Components(b *testing.B) {
	base, delta := benchmarkEditorSnapshot(500)
	b.ReportAllocs()
	for b.Loop() {
		base = applyEditorAnalysis(base, delta)
	}
}

func BenchmarkCloneEditorComponentsOf500(b *testing.B) {
	base, _ := benchmarkEditorSnapshot(500)
	b.ReportAllocs()
	for b.Loop() {
		_ = maps.Clone(base.Components)
	}
}
