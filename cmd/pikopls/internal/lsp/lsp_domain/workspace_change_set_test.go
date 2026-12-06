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
	"sync"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
)

type changeSetRecordingBuilder struct {
	analysis   *annotator_dto.EditorAnalysis
	changeSets []*coordinator_dto.ChangeSet
	mu         sync.Mutex
}

func (b *changeSetRecordingBuilder) BuildEditorAnalysis(_ context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.EditorAnalysis, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.changeSets = append(b.changeSets, request.BuildRequest().ChangeSet)
	return b.analysis, nil
}

func (b *changeSetRecordingBuilder) last(t *testing.T) *coordinator_dto.ChangeSet {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	require.NotEmpty(t, b.changeSets)
	return b.changeSets[len(b.changeSets)-1]
}

type unwatchedSourceIndex struct {
	*sourceset_domain.SourceIndex
}

func (unwatchedSourceIndex) WatchModule(context.Context, string) {}

func newChangeSetWorkspace(index SourceIndexPort, builder *changeSetRecordingBuilder) (*workspace, *DocumentCache) {
	cache := NewDocumentCache(WithSourceIndex(index))
	return newTestWorkspace(func(testWorkspace *workspace) {
		testWorkspace.docCache = cache
		testWorkspace.coordinator = builder
	}), cache
}

func changeSetResolver() *resolver_domain.MockResolver {
	return &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/project" }}
}

func newChangeSetIndex() unwatchedSourceIndex {
	index := sourceset_domain.NewSourceIndex(nil)
	index.SetCoverage(func(string) bool { return true }, true)
	return unwatchedSourceIndex{SourceIndex: index}
}

func TestWorkspace_SendsTheChangesSinceTheModulesPreviousAnalysis(t *testing.T) {
	t.Parallel()

	builder := &changeSetRecordingBuilder{analysis: &annotator_dto.EditorAnalysis{}}
	index := newChangeSetIndex()
	w, cache := newChangeSetWorkspace(index, builder)
	resolver := changeSetResolver()
	request := coordinator_dto.NewEditorAnalysis(nil, resolver, "first")

	_, err := w.buildWithChangeSet(t.Context(), request, resolver)
	require.NoError(t, err)
	first := builder.last(t)
	cache.Set(protocol.DocumentURI("file:///project/pages/index.pk"), []byte("edited"))
	_, err = w.buildWithChangeSet(t.Context(), request, resolver)
	require.NoError(t, err)
	second := builder.last(t)

	require.NotNil(t, first)
	assert.False(t, first.Trusted(), "the first analysis has no previous one to start from")
	require.NotNil(t, second)
	assert.True(t, second.Trusted())
	assert.Equal(t, first.Head, second.Base)
	assert.Equal(t, index.Version(), second.Head)
	assert.Equal(t, []string{"/project/pages/index.pk"}, second.Paths)
}

func TestWorkspace_KeepsTheChangeBaseWhenAnalysisProducesNothing(t *testing.T) {
	t.Parallel()

	builder := &changeSetRecordingBuilder{analysis: &annotator_dto.EditorAnalysis{}}
	index := newChangeSetIndex()
	w, cache := newChangeSetWorkspace(index, builder)
	resolver := changeSetResolver()
	request := coordinator_dto.NewEditorAnalysis(nil, resolver, "first")

	_, err := w.buildWithChangeSet(t.Context(), request, resolver)
	require.NoError(t, err)
	base := builder.last(t).Head
	builder.analysis = nil
	cache.Set(protocol.DocumentURI("file:///project/pages/a.pk"), []byte("a"))
	_, err = w.buildWithChangeSet(t.Context(), request, resolver)
	require.NoError(t, err)
	builder.analysis = &annotator_dto.EditorAnalysis{}
	cache.Set(protocol.DocumentURI("file:///project/pages/b.pk"), []byte("b"))
	_, err = w.buildWithChangeSet(t.Context(), request, resolver)
	require.NoError(t, err)

	last := builder.last(t)
	assert.Equal(t, base, last.Base)
	assert.ElementsMatch(t, []string{"/project/pages/a.pk", "/project/pages/b.pk"}, last.Paths)
}

func TestWorkspace_SendsAnUntrustedChangeSetAfterAStructuralChange(t *testing.T) {
	t.Parallel()

	builder := &changeSetRecordingBuilder{analysis: &annotator_dto.EditorAnalysis{}}
	index := newChangeSetIndex()
	w, _ := newChangeSetWorkspace(index, builder)
	resolver := changeSetResolver()
	request := coordinator_dto.NewEditorAnalysis(nil, resolver, "first")

	_, err := w.buildWithChangeSet(t.Context(), request, resolver)
	require.NoError(t, err)
	index.FileAddedOrRemoved("/project/pages/new.pk")
	_, err = w.buildWithChangeSet(t.Context(), request, resolver)
	require.NoError(t, err)

	assert.False(t, builder.last(t).Trusted())
}

func TestWorkspace_SendsNoChangeSetWithoutAnIndex(t *testing.T) {
	t.Parallel()

	builder := &changeSetRecordingBuilder{analysis: &annotator_dto.EditorAnalysis{}}
	w, _ := newChangeSetWorkspace(nil, builder)
	resolver := changeSetResolver()

	_, err := w.buildWithChangeSet(t.Context(), coordinator_dto.NewEditorAnalysis(nil, resolver, "first"), resolver)
	require.NoError(t, err)

	assert.Nil(t, builder.last(t))
}

func TestDocumentCache_AsksTheIndexToWatchEachAnalysedModule(t *testing.T) {
	t.Parallel()

	index := &recordingSourceIndex{}
	cache := NewDocumentCache(WithSourceIndex(index))

	cache.watchModule(t.Context(), "/project")
	NewDocumentCache().watchModule(t.Context(), "/unattached")

	assert.Equal(t, []string{"/project"}, index.modules)
}

func TestWorkspaceFolderPaths_PrefersTheClientsFolders(t *testing.T) {
	t.Parallel()

	params := &protocol.InitializeParams{WorkspaceFolders: []protocol.WorkspaceFolder{
		{URI: "file:///one", Name: "one"},
		{URI: "file:///two", Name: "two"},
	}}

	assert.Equal(t, []string{"/one", "/two"}, workspaceFolderPaths(params, "/root"))
	assert.Equal(t, []string{"/root"}, workspaceFolderPaths(&protocol.InitializeParams{}, "/root"))
	assert.Empty(t, workspaceFolderPaths(nil, ""))
}
