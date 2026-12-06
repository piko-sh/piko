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
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

const (
	inlinedPartialFixture = "../../annotator/annotator_test/service/testdata/002_simple_partial/src"
)

func editorHarnessAnalysis(t *testing.T, harness *entryReuseHarness, builder *EditorAnalysisBuilder, request coordinator_dto.PreparedRequest) *annotator_dto.EditorAnalysis {
	t.Helper()
	analysis, err := builder.BuildEditorAnalysis(t.Context(), request)
	require.NoError(t, err)
	require.NotNil(t, analysis)
	assert.Equal(t, harness.baseDir, analysis.ModuleRoot)
	return analysis
}

func newEditorHarnessBuilder(t *testing.T, harness *entryReuseHarness) *EditorAnalysisBuilder {
	t.Helper()
	service := NewService(t.Context(), harness.annotator, newMockCache(), newMockIntrospectionCache(), harness.reader, harness.resolver)
	t.Cleanup(func() { service.Shutdown(context.Background()) })
	return NewEditorAnalysisBuilder(service)
}

func entriesNamed(harness *entryReuseHarness, suffixes ...string) []annotator_dto.EntryPoint {
	var selected []annotator_dto.EntryPoint
	for _, entry := range harness.entries {
		for _, suffix := range suffixes {
			if strings.HasSuffix(entry.Path, suffix) {
				selected = append(selected, entry)
			}
		}
	}
	return selected
}

func TestEditorAnalysis_ScopesOnlyForAnalysedEntries(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newEntryReuseHarness(t)
	builder := newEditorHarnessBuilder(t, harness)

	full := editorHarnessAnalysis(t, harness, builder, coordinator_dto.NewEditorAnalysis(harness.entries, harness.resolver, "editor-full"))
	assert.False(t, full.IsDelta)
	assert.Nil(t, full.DiagnosticPaths)
	require.Len(t, full.Components, 3, "a full editor analysis carries every annotated entry")
	for path, component := range full.Components {
		require.NotNil(t, component.Annotation, path)
		assert.NotNil(t, component.Annotation.EditorScopes, "the first-open full analysis records scopes for %s", path)
	}
	assert.ElementsMatch(t, []string{"about.pk", "main.pk"}, full.ReverseDeps["partials/header.pk"])

	aboutPath := filepath.Join(harness.baseDir, "about.pk")
	harness.reader.edit(t, aboutPath, "<p>This is the about page.</p>", "<p>Edited about page.</p>")
	delta := editorHarnessAnalysis(t, harness, builder,
		coordinator_dto.NewEditorTargetedAnalysis(entriesNamed(harness, "/about.pk"), harness.entries, harness.resolver, "editor-delta"))

	assert.True(t, delta.IsDelta)
	assert.Equal(t, []string{aboutPath}, slices.Collect(maps.Keys(delta.Components)), "a delta carries only the targeted entry")
	assert.NotNil(t, delta.Components[aboutPath].Annotation.EditorScopes, "the targeted entry carries scopes")
	assert.True(t, delta.DiagnosticPaths[aboutPath])
	assert.False(t, delta.DiagnosticPaths[filepath.Join(harness.baseDir, "main.pk")], "an entry not re-annotated keeps its diagnostics")
}

func TestEditorAnalysis_InlinedPartialNodesKeepTheirScope(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newFixtureHarness(t, inlinedPartialFixture, []annotator_dto.EntryPoint{
		{Path: "main.pk", IsPage: true},
		{Path: "partials/card.pk"},
	})
	builder := newEditorHarnessBuilder(t, harness)
	editorHarnessAnalysis(t, harness, builder, coordinator_dto.NewEditorAnalysis(harness.entries, harness.resolver, "editor-full"))

	cardPath := filepath.Join(harness.baseDir, "partials", "card.pk")
	harness.reader.edit(t, cardPath, "<h1>{{ props.Title }}</h1>", "<h2>{{ props.Title }}</h2>")
	delta := editorHarnessAnalysis(t, harness, builder,
		coordinator_dto.NewEditorTargetedAnalysis(harness.entries, harness.entries, harness.resolver, "editor-partial-delta"))

	mainComponent := delta.Component(filepath.Join(harness.baseDir, "main.pk"))
	require.NotNil(t, mainComponent)
	scope := inlinedNodeScope(mainComponent.Annotation, cardPath, "h2")
	require.NotNil(t, scope, "the inlined partial's node carries a scope in the importing page")
	symbol, found := scope.Symbols.Find("props")
	require.True(t, found, "the inlined node resolves the partial's props")
	assert.NotNil(t, symbol.TypeInfo)
	assert.True(t, delta.DiagnosticPaths[cardPath], "the edited partial's diagnostics are re-derived")
	assert.NotNil(t, delta.Component(cardPath), "the partial's own component is re-annotated")
}

func inlinedNodeScope(annotation *annotator_dto.AnnotationResult, sourcePath, tagName string) *annotator_dto.EditorScope {
	for node, scope := range annotator_domain.EditorScopesOf(annotation) {
		annotations := node.GoAnnotations
		if node.TagName != tagName || annotations == nil || annotations.OriginalSourcePath == nil || *annotations.OriginalSourcePath != sourcePath {
			continue
		}
		return scope
	}
	return nil
}

type stubGenerationSource struct {
	outcome coordinator_dto.BuildOutcome
	err     error
}

func (s stubGenerationSource) GetOrBuildGeneration(context.Context, coordinator_dto.PreparedRequest) (coordinator_dto.BuildOutcome, error) {
	return s.outcome, s.err
}

func TestEditorAnalysisBuilder_RejectsNonEditorRequests(t *testing.T) {
	builder := &EditorAnalysisBuilder{coordinator: stubGenerationSource{}}

	analysis, err := builder.BuildEditorAnalysis(t.Context(), coordinator_dto.NewFullBuild([]annotator_dto.EntryPoint{{Path: "m/a.pk"}}, "full"))

	require.ErrorIs(t, err, errNotEditorRequest)
	assert.Nil(t, analysis)
}

func TestEditorAnalysisBuilder_KeepsPartialResultWithItsError(t *testing.T) {
	buildErr := errors.New("semantic errors")
	result := &annotator_dto.ProjectAnnotationResult{AllDiagnostics: []*ast_domain.Diagnostic{{Message: "bad", SourcePath: "/p/a.pk"}}}
	builder := &EditorAnalysisBuilder{coordinator: stubGenerationSource{
		outcome: coordinator_dto.BuildOutcome{Result: result, Generation: coordinator_dto.BuildGeneration{Seq: 9, Kind: coordinator_dto.RequestEditorTargeted}},
		err:     buildErr,
	}}

	analysis, err := builder.BuildEditorAnalysis(t.Context(),
		coordinator_dto.NewEditorTargetedAnalysis([]annotator_dto.EntryPoint{{Path: "m/a.pk"}}, nil, nil, "delta"))

	require.ErrorIs(t, err, buildErr)
	require.NotNil(t, analysis)
	assert.True(t, analysis.IsDelta)
	assert.Equal(t, uint64(9), analysis.Generation)
	assert.Len(t, analysis.Diagnostics.For("/p/a.pk"), 1)
}

func TestEditorAnalysisBuilder_NoResultIsNil(t *testing.T) {
	builder := &EditorAnalysisBuilder{coordinator: stubGenerationSource{}}

	analysis, err := builder.BuildEditorAnalysis(t.Context(), coordinator_dto.NewEditorAnalysis(nil, nil, "empty"))

	require.NoError(t, err)
	assert.Nil(t, analysis)
}

func TestEditorAnalysis_FullResultIsLeftToTheEditor(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newEntryReuseHarness(t)
	cache := newMockCache()
	service := NewService(t.Context(), harness.annotator, cache, newMockIntrospectionCache(), harness.reader, harness.resolver)
	t.Cleanup(func() { service.Shutdown(context.Background()) })
	builder := NewEditorAnalysisBuilder(service)

	full := editorHarnessAnalysis(t, harness, builder, coordinator_dto.NewEditorAnalysis(harness.entries, harness.resolver, "editor-full"))
	require.Len(t, full.Components, 3)
	_, found := service.GetLastSuccessfulBuild()
	assert.False(t, found, "the coordinator does not keep a full editor analysis as its last result")
	cache.mu.Lock()
	assert.Zero(t, cache.setCalls, "nor in the Tier 2 cache")
	cache.mu.Unlock()

	aboutPath := filepath.Join(harness.baseDir, "about.pk")
	harness.reader.edit(t, aboutPath, "<p>This is the about page.</p>", "<p>Edited about page.</p>")
	editorHarnessAnalysis(t, harness, builder,
		coordinator_dto.NewEditorTargetedAnalysis(entriesNamed(harness, "/about.pk"), harness.entries, harness.resolver, "editor-delta"))
	cache.mu.Lock()
	assert.Equal(t, 1, cache.setCalls, "a targeted editor analysis is still cached")
	cache.mu.Unlock()
}
