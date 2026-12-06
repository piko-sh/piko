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
	"maps"
	"path"
	"slices"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func testFullAnalysis(result *annotator_dto.ProjectAnnotationResult) *annotator_dto.EditorAnalysis {
	return annotator_domain.AssembleEditorAnalysis(result, annotator_domain.EditorAnalysisScope{ModuleRoot: "/p"})
}

func testDeltaAnalysis(result *annotator_dto.ProjectAnnotationResult) *annotator_dto.EditorAnalysis {
	return annotator_domain.AssembleEditorAnalysis(result, annotator_domain.EditorAnalysisScope{ModuleRoot: "/p", IsDelta: true})
}

func TestModuleAnalysisStateIsKeptPerModule(t *testing.T) {
	ws := createTestWorkspace()
	moduleA := &ModuleContext{ModuleRoot: "/workspace/a"}

	ws.mu.Lock()
	_, committed := ws.moduleStateLocked(moduleA.ModuleRoot).apply(moduleA, testFullAnalysis(&annotator_dto.ProjectAnnotationResult{}), 1)
	ws.mu.Unlock()
	require.True(t, committed)

	assert.True(t, ws.hasModuleBaseResult("/workspace/a"))
	assert.False(t, ws.hasModuleBaseResult("/workspace/b"), "module B never merges into module A's result")
	assert.Nil(t, ws.moduleReverseDependencies("/workspace/b"))
}

func TestModuleAnalysisStateRejectsAnOlderAnalysis(t *testing.T) {
	ws := createTestWorkspace()
	moduleA := &ModuleContext{ModuleRoot: "/workspace/a"}
	newer := testFullAnalysis(&annotator_dto.ProjectAnnotationResult{})
	older := testFullAnalysis(&annotator_dto.ProjectAnnotationResult{})
	ws.mu.Lock()
	defer ws.mu.Unlock()
	state := ws.moduleStateLocked(moduleA.ModuleRoot)

	_, committed := state.apply(moduleA, newer, 7)
	require.True(t, committed)
	_, committed = state.apply(moduleA, older, 6)
	assert.False(t, committed, "an analysis set up earlier cannot replace a newer commit")
	assert.Same(t, newer, state.snapshot.Load())
}

func TestResetScopedAnalysisCacheClearsEveryModule(t *testing.T) {
	ws := createTestWorkspace()
	ws.mu.Lock()
	ws.moduleStateLocked("/workspace/a").apply(&ModuleContext{ModuleRoot: "/workspace/a"}, testFullAnalysis(&annotator_dto.ProjectAnnotationResult{}), 1)
	ws.mu.Unlock()

	ws.resetScopedAnalysisCache()

	assert.False(t, ws.hasModuleBaseResult("/workspace/a"))
}

func TestApplyDeltaKeepsDiagnosticsOfComponentsNotReannotated(t *testing.T) {
	staleOfA := &ast_domain.Diagnostic{Message: "old error in a", SourcePath: "/p/a.pk"}
	keptOfB := &ast_domain.Diagnostic{Message: "error in b", SourcePath: "/p/b.pk"}
	base := testFullAnalysis(&annotator_dto.ProjectAnnotationResult{AllDiagnostics: []*ast_domain.Diagnostic{staleOfA, keptOfB}})
	delta := testDeltaAnalysis(&annotator_dto.ProjectAnnotationResult{
		ComponentResults: map[string]*annotator_dto.AnnotationResult{"a_hash": {}},
		VirtualModule: &annotator_dto.VirtualModule{Graph: &annotator_dto.ComponentGraph{
			Components:       map[string]*annotator_dto.ParsedComponent{"a_hash": {SourcePath: "/p/a.pk"}, "b_hash": {SourcePath: "/p/b.pk"}},
			HashedNameToPath: map[string]string{"a_hash": "/p/a.pk", "b_hash": "/p/b.pk"},
		}},
	})

	applied := applyEditorAnalysis(base, delta)

	assert.Empty(t, applied.Diagnostics.For("/p/a.pk"), "a re-annotated component replaces its diagnostics")
	assert.Equal(t, []*ast_domain.Diagnostic{keptOfB}, applied.Diagnostics.For("/p/b.pk"),
		"only re-annotated components replace their cached diagnostics")
}

func TestApplyDeltaReplacesDiagnosticsOfInlinedPartials(t *testing.T) {
	stalePartial := &ast_domain.Diagnostic{Message: "fixed error in card", SourcePath: "/p/partials/card.pk"}
	keptOther := &ast_domain.Diagnostic{Message: "error in other", SourcePath: "/p/pages/other.pk"}
	base := testFullAnalysis(&annotator_dto.ProjectAnnotationResult{AllDiagnostics: []*ast_domain.Diagnostic{stalePartial, keptOther}})
	delta := testDeltaAnalysis(&annotator_dto.ProjectAnnotationResult{
		ComponentResults: map[string]*annotator_dto.AnnotationResult{"index_hash": {}},
		VirtualModule: &annotator_dto.VirtualModule{Graph: &annotator_dto.ComponentGraph{
			Components: map[string]*annotator_dto.ParsedComponent{
				"index_hash": {SourcePath: "/p/pages/index.pk", PikoImports: []annotator_dto.PikoImport{{Path: "mod/partials/card.pk"}}},
				"card_hash":  {SourcePath: "/p/partials/card.pk"},
				"other_hash": {SourcePath: "/p/pages/other.pk"},
			},
			HashedNameToPath: map[string]string{"index_hash": "/p/pages/index.pk", "card_hash": "/p/partials/card.pk", "other_hash": "/p/pages/other.pk"},
		}},
	})

	applied := applyEditorAnalysis(base, delta)

	assert.Empty(t, applied.Diagnostics.For("/p/partials/card.pk"), "a partial inlined by a re-annotated entry has its diagnostics re-derived")
	assert.Equal(t, []*ast_domain.Diagnostic{keptOther}, applied.Diagnostics.For("/p/pages/other.pk"))
}

func testComponentDelta(sourcePath string, diagnostics ...*ast_domain.Diagnostic) *annotator_dto.EditorAnalysis {
	hashedName := sourcePath + "_hash"
	return testDeltaAnalysis(&annotator_dto.ProjectAnnotationResult{
		ComponentResults: map[string]*annotator_dto.AnnotationResult{hashedName: {}},
		AllDiagnostics:   diagnostics,
		VirtualModule: &annotator_dto.VirtualModule{Graph: &annotator_dto.ComponentGraph{
			Components:       map[string]*annotator_dto.ParsedComponent{hashedName: {SourcePath: sourcePath}},
			HashedNameToPath: map[string]string{hashedName: sourcePath},
			PathToHashedName: map[string]string{sourcePath: hashedName},
		}},
	})
}

func testTwoComponentFull(diagnostics ...*ast_domain.Diagnostic) *annotator_dto.EditorAnalysis {
	return testFullAnalysis(&annotator_dto.ProjectAnnotationResult{
		ComponentResults: map[string]*annotator_dto.AnnotationResult{"a_hash": {}, "b_hash": {}},
		AllDiagnostics:   diagnostics,
		VirtualModule: &annotator_dto.VirtualModule{Graph: &annotator_dto.ComponentGraph{
			Components:       map[string]*annotator_dto.ParsedComponent{"a_hash": {SourcePath: "/p/a.pk"}, "b_hash": {SourcePath: "/p/b.pk"}},
			HashedNameToPath: map[string]string{"a_hash": "/p/a.pk", "b_hash": "/p/b.pk"},
			PathToHashedName: map[string]string{"/p/a.pk": "a_hash", "/p/b.pk": "b_hash"},
		}},
	})
}

func TestModuleAnalysisStateMergesAnOlderDeltaThatFinishesLast(t *testing.T) {
	moduleContext := &ModuleContext{ModuleRoot: "/p"}
	staleOfA := &ast_domain.Diagnostic{Message: "stale error in a", SourcePath: "/p/a.pk"}
	staleOfB := &ast_domain.Diagnostic{Message: "stale error in b", SourcePath: "/p/b.pk"}
	currentOfA := &ast_domain.Diagnostic{Message: "current error in a", SourcePath: "/p/a.pk"}
	currentOfB := &ast_domain.Diagnostic{Message: "current error in b", SourcePath: "/p/b.pk"}
	state := &moduleAnalysisState{snapshot: newEditorModuleSnapshot(nil)}

	_, committed := state.apply(moduleContext, testTwoComponentFull(staleOfA, staleOfB), 1)
	require.True(t, committed)
	deltaOfA := testComponentDelta("/p/a.pk", currentOfA)
	deltaOfB := testComponentDelta("/p/b.pk", currentOfB)

	_, committed = state.apply(moduleContext, deltaOfB, 3)
	require.True(t, committed)
	applied, committed := state.apply(moduleContext, deltaOfA, 2)

	current := state.snapshot.Load()
	assert.True(t, committed, "an older delta of another file merges into the current snapshot")
	assert.Same(t, current, applied, "the applied snapshot is the module's current snapshot")
	assert.Equal(t, []*ast_domain.Diagnostic{currentOfA}, current.Diagnostics.For("/p/a.pk"))
	assert.Equal(t, []*ast_domain.Diagnostic{currentOfB}, current.Diagnostics.For("/p/b.pk"))
	assert.Same(t, deltaOfA.Component("/p/a.pk"), current.Component("/p/a.pk"))
	assert.Same(t, deltaOfB.Component("/p/b.pk"), current.Component("/p/b.pk"))
	assert.Same(t, deltaOfB.VirtualModule, current.VirtualModule, "module-wide facts stay with the newer commit")
}

func TestModuleAnalysisStateOlderDeltaDoesNotOverwriteANewerDeltaOfTheSamePath(t *testing.T) {
	moduleContext := &ModuleContext{ModuleRoot: "/p"}
	olderOfA := &ast_domain.Diagnostic{Message: "older error in a", SourcePath: "/p/a.pk"}
	newerOfA := &ast_domain.Diagnostic{Message: "newer error in a", SourcePath: "/p/a.pk"}
	state := &moduleAnalysisState{snapshot: newEditorModuleSnapshot(nil)}
	state.apply(moduleContext, testTwoComponentFull(), 1)
	newerDelta := testComponentDelta("/p/a.pk", newerOfA)

	state.apply(moduleContext, newerDelta, 3)
	state.apply(moduleContext, testComponentDelta("/p/a.pk", olderOfA), 2)

	current := state.snapshot.Load()
	assert.Equal(t, []*ast_domain.Diagnostic{newerOfA}, current.Diagnostics.For("/p/a.pk"))
	assert.Same(t, newerDelta.Component("/p/a.pk"), current.Component("/p/a.pk"))
}

func TestModuleAnalysisStateOlderFullKeepsPathsOfNewerDeltas(t *testing.T) {
	moduleContext := &ModuleContext{ModuleRoot: "/p"}
	fullOfA := &ast_domain.Diagnostic{Message: "full error in a", SourcePath: "/p/a.pk"}
	fullOfB := &ast_domain.Diagnostic{Message: "full error in b", SourcePath: "/p/b.pk"}
	deltaOfB := &ast_domain.Diagnostic{Message: "delta error in b", SourcePath: "/p/b.pk"}
	state := &moduleAnalysisState{snapshot: newEditorModuleSnapshot(nil)}
	state.apply(moduleContext, testTwoComponentFull(), 1)
	newerDelta := testComponentDelta("/p/b.pk", deltaOfB)
	olderFull := testTwoComponentFull(fullOfA, fullOfB)

	state.apply(moduleContext, newerDelta, 3)
	_, committed := state.apply(moduleContext, olderFull, 2)

	current := state.snapshot.Load()
	assert.True(t, committed)
	assert.Equal(t, []*ast_domain.Diagnostic{fullOfA}, current.Diagnostics.For("/p/a.pk"))
	assert.Equal(t, []*ast_domain.Diagnostic{deltaOfB}, current.Diagnostics.For("/p/b.pk"))
	assert.Same(t, olderFull.Component("/p/a.pk"), current.Component("/p/a.pk"))
	assert.Same(t, newerDelta.Component("/p/b.pk"), current.Component("/p/b.pk"))
	assert.True(t, state.hasInitialBuild)
}

func TestModuleAnalysisStateOlderDeltaIsDroppedAfterANewerFull(t *testing.T) {
	moduleContext := &ModuleContext{ModuleRoot: "/p"}
	state := &moduleAnalysisState{snapshot: newEditorModuleSnapshot(nil)}
	newerFull := testTwoComponentFull()
	state.apply(moduleContext, newerFull, 5)

	applied, committed := state.apply(moduleContext, testComponentDelta("/p/a.pk"), 4)

	assert.False(t, committed)
	assert.Same(t, newerFull, applied, "a rejected analysis reports the module's current snapshot")
	assert.Same(t, newerFull, state.snapshot.Load())
}

func TestResetScopedAnalysisCacheMarksEveryDocumentDirty(t *testing.T) {
	ws := createTestWorkspace()
	page := protocol.DocumentURI("file:///workspace/a/pages/index.pk")
	partial := protocol.DocumentURI("file:///workspace/a/partials/card.pk")
	ws.documents[page] = &document{URI: page}
	ws.documents[partial] = &document{URI: partial}
	require.NotNil(t, ws.getCachedCleanDocument(t.Context(), page))

	ws.resetScopedAnalysisCache()

	assert.Nil(t, ws.getCachedCleanDocument(t.Context(), page), "a Go file change must force open pages to be re-analysed")
	assert.Nil(t, ws.getCachedCleanDocument(t.Context(), partial))
}

func snapshotComponentPaths(t *testing.T, ws *workspace) []string {
	t.Helper()
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	snapshot := ws.modules[snapshotModuleRoot].snapshot.Load()
	require.NotNil(t, snapshot)
	return slices.Collect(maps.Keys(snapshot.Components))
}

func snapshotDiagnosticPaths(t *testing.T, ws *workspace) []string {
	t.Helper()
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	snapshot := ws.modules[snapshotModuleRoot].snapshot.Load()
	var paths []string
	for _, page := range snapshotPages {
		absolute := path.Join(snapshotModuleRoot, page)
		if len(snapshot.Diagnostics.For(absolute)) > 0 {
			paths = append(paths, absolute)
		}
	}
	return paths
}

func TestEditorSnapshot_KeepsAnnotatedComponentsOnlyForOpenDocuments(t *testing.T) {
	ws, moduleCtx := newSnapshotWorkspace(t)
	first := path.Join(snapshotModuleRoot, snapshotPages[0])
	second := path.Join(snapshotModuleRoot, snapshotPages[1])
	allPaths := []string{first, second, path.Join(snapshotModuleRoot, snapshotPages[2])}

	assert.ElementsMatch(t, []string{first}, snapshotComponentPaths(t, ws), "a full analysis keeps only the open document's component")
	assert.ElementsMatch(t, allPaths, snapshotDiagnosticPaths(t, ws), "diagnostics are kept for every component")

	uri := snapshotURI(snapshotPages[1])
	gen := ws.UpdateDocument(uri, []byte("<template><p></p></template>"), 1)
	document, err := ws.runScopedAnalysis(t.Context(), t.Context(), uri, moduleCtx, snapshotEntries(), gen, 2)
	require.NoError(t, err)
	require.NotNil(t, document.annotation(), "a document opened later is analysed afresh")
	assert.ElementsMatch(t, []string{first, second}, snapshotComponentPaths(t, ws))

	ws.RemoveDocument(t.Context(), snapshotURI(snapshotPages[0]))
	assert.ElementsMatch(t, []string{second}, snapshotComponentPaths(t, ws), "closing a document drops its component")
	assert.ElementsMatch(t, allPaths, snapshotDiagnosticPaths(t, ws))
}

func TestModuleAnalysisState_RetainComponentsLeavesTheSnapshotWhenNothingIsDropped(t *testing.T) {
	analysis := testFullAnalysis(&annotator_dto.ProjectAnnotationResult{})
	analysis.Components = map[string]*annotator_dto.EditorComponent{"/p/a.pk": {SourcePath: "/p/a.pk"}}
	state := &moduleAnalysisState{snapshot: newEditorModuleSnapshot(analysis)}

	assert.Same(t, analysis, state.retainComponents(func(string) bool { return true }))
	assert.Nil(t, (&moduleAnalysisState{snapshot: newEditorModuleSnapshot(nil)}).retainComponents(func(string) bool { return false }))

	pruned := state.retainComponents(func(string) bool { return false })
	assert.NotSame(t, analysis, pruned)
	assert.Empty(t, pruned.Components)
	assert.Len(t, analysis.Components, 1, "the earlier snapshot is not modified")
}

func TestModuleAnalysisStateMergesAnOlderAnalysisOnlyFromTheSameTypeBuild(t *testing.T) {
	testCases := []struct {
		olderTypes    annotator_dto.TypeFacts
		name          string
		wantCommitted bool
	}{
		{name: "an older delta of the same type build merges", olderTypes: snapshotTypeFacts{key: "build-1"}, wantCommitted: true},
		{name: "an older delta that carries no type facts merges", wantCommitted: true},
		{name: "an older delta of another type build is dropped", olderTypes: snapshotTypeFacts{key: "build-0"}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			moduleContext := &ModuleContext{ModuleRoot: "/p"}
			state := &moduleAnalysisState{snapshot: newEditorModuleSnapshot(nil)}
			full := testTwoComponentFull()
			full.Types = snapshotTypeFacts{key: "build-1"}
			state.apply(moduleContext, full, 1)
			newer := testComponentDelta("/p/b.pk")
			state.apply(moduleContext, newer, 3)
			older := testComponentDelta("/p/a.pk", &ast_domain.Diagnostic{Message: "older error in a", SourcePath: "/p/a.pk"})
			older.Types = testCase.olderTypes

			_, committed := state.apply(moduleContext, older, 2)

			current := state.snapshot.Load()
			assert.Equal(t, testCase.wantCommitted, committed)
			assert.Equal(t, "build-1", current.Types.TypeFactsKey(), "the snapshot keeps its own type build")
			if testCase.wantCommitted {
				assert.Same(t, older.Component("/p/a.pk"), current.Component("/p/a.pk"))
				return
			}
			assert.Same(t, full.Component("/p/a.pk"), current.Component("/p/a.pk"), "components annotated against other types are not mixed in")
		})
	}
}
