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
	"testing"
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newInteractiveTestWorkspace(uri protocol.DocumentURI, doc *document, inFlight bool) *workspace {
	ws := newTestWorkspace(func(testWorkspace *workspace) {
		testWorkspace.documents = map[protocol.DocumentURI]*document{}
		testWorkspace.analysisDone = map[protocol.DocumentURI]chan struct{}{}
		testWorkspace.requestedGeneration = map[protocol.DocumentURI]uint64{}
	})
	if doc != nil {
		ws.documents[uri] = doc
	}
	if inFlight {

		ws.analysisDone[uri] = make(chan struct{})
	}
	return ws
}

func TestRunAnalysisForInteractiveRequest_ReturnsCleanCacheImmediately(t *testing.T) {
	t.Parallel()

	uri := protocol.DocumentURI("file:///clean.pk")
	clean := &document{URI: uri, dirty: false}
	ws := newInteractiveTestWorkspace(uri, clean, false)

	start := time.Now()
	doc, err := ws.RunAnalysisForInteractiveRequest(t.Context(), uri)

	require.NoError(t, err)
	assert.Same(t, clean, doc, "a clean cached document must be returned directly")
	assert.Less(t, time.Since(start), interactiveAnalysisBudget, "the clean fast path must not wait")
}

func TestRunAnalysisForInteractiveRequest_BoundedFallbackToLastKnownGood(t *testing.T) {
	t.Parallel()

	uri := protocol.DocumentURI("file:///dirty.pk")
	lastKnownGood := &document{URI: uri, dirty: true}
	ws := newInteractiveTestWorkspace(uri, lastKnownGood, true)

	start := time.Now()
	doc, err := ws.RunAnalysisForInteractiveRequest(t.Context(), uri)
	elapsed := time.Since(start)

	require.NoError(t, err)
	assert.Same(t, lastKnownGood, doc, "must degrade to the last analysed document, not block")
	assert.Less(t, elapsed, interactiveAnalysisBudget+2*time.Second, "must return within the bounded budget, never hang")
}

func TestSetupAnalysisContext_OlderSetupSelfAborts(t *testing.T) {
	t.Parallel()
	workspace := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	ctx := t.Context()

	latestCtx, _, latestToken := workspace.setupAnalysisContext(ctx, uri, analysisRequest{generation: 2})
	require.NotZero(t, latestToken, "the newer generation must take ownership")
	require.NoError(t, latestCtx.Err())

	olderCtx, olderDone, olderToken := workspace.setupAnalysisContext(ctx, uri, analysisRequest{generation: 1})
	assert.Zero(t, olderToken, "an older setup must not take ownership")
	assert.Error(t, olderCtx.Err(), "an older setup must return an already-cancelled context")
	select {
	case <-olderDone:
	default:
		t.Error("an older setup must return a closed done channel")
	}
	assert.NoError(t, latestCtx.Err(), "the newer survivor must remain live after an older setup aborts")
}

func TestSetupAnalysisContext_NewerSupersedesOlder(t *testing.T) {
	t.Parallel()
	workspace := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	ctx := t.Context()

	olderCtx, olderDone, olderToken := workspace.setupAnalysisContext(ctx, uri, analysisRequest{generation: 1})
	require.NotZero(t, olderToken)

	newerCtx, _, newerToken := workspace.setupAnalysisContext(ctx, uri, analysisRequest{generation: 2})
	require.NotZero(t, newerToken)

	assert.Error(t, olderCtx.Err(), "the older analysis must be cancelled by the newer setup")
	select {
	case <-olderDone:
	default:
		t.Error("the older done channel must be closed by the newer setup")
	}
	assert.NoError(t, newerCtx.Err(), "the newer analysis must remain live")
}

func TestSupersede_CancelsOnlyStrictlyOlder(t *testing.T) {
	t.Parallel()
	workspace := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	ctx := t.Context()

	olderCtx, _, _ := workspace.setupAnalysisContext(ctx, uri, analysisRequest{generation: 1})
	workspace.supersede(uri, 2)
	assert.Error(t, olderCtx.Err(), "supersede must cancel a strictly-older in-flight analysis")

	liveCtx, _, _ := workspace.setupAnalysisContext(ctx, uri, analysisRequest{generation: 5})
	workspace.supersede(uri, 5)
	assert.NoError(t, liveCtx.Err(), "supersede with an equal generation must be a no-op")
	workspace.supersede(uri, 3)
	assert.NoError(t, liveCtx.Err(), "supersede with an older generation must be a no-op")
}

func TestCleanup_OnlyOwnerReleasesURI(t *testing.T) {
	t.Parallel()
	workspace := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	ctx := t.Context()

	_, firstDone, firstToken := workspace.setupAnalysisContext(ctx, uri, analysisRequest{generation: 1})
	_, _, secondToken := workspace.setupAnalysisContext(ctx, uri, analysisRequest{generation: 2})
	require.NotEqual(t, firstToken, secondToken)

	workspace.cleanupAnalysisContext(ctx, uri, firstDone, firstToken)

	workspace.mu.RLock()
	owner, owned := workspace.inFlight[uri]
	workspace.mu.RUnlock()
	require.True(t, owned, "the newer owner must retain ownership after the older's cleanup")
	assert.Equal(t, secondToken, owner.token)
}

func TestCommitAnalysedDocument_RejectsStaleGeneration(t *testing.T) {
	t.Parallel()
	workspace := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")

	first := workspace.UpdateDocument(uri, []byte("v1"), 1)
	second := workspace.UpdateDocument(uri, []byte("v2"), 2)
	require.Equal(t, uint64(1), first)
	require.Equal(t, uint64(2), second)

	committed := workspace.commitAnalysedDocument(uri, &document{URI: uri, dirty: false}, analysisOwner{token: 1, gen: first}, noDiagnostics)
	assert.False(t, committed, "a stale-generation result must be rejected")
	stored, _ := workspace.GetDocument(uri)
	assert.True(t, stored.dirty, "dirty must remain set after a rejected stale commit")

	committed = workspace.commitAnalysedDocument(uri, &document{URI: uri, dirty: false}, analysisOwner{token: 1, gen: second}, noDiagnostics)
	assert.True(t, committed, "the latest-generation result must commit")
	stored, _ = workspace.GetDocument(uri)
	assert.False(t, stored.dirty, "dirty must clear once the latest content commits")
}

func TestCommitAnalysedDocument_TracksCommittedVersion(t *testing.T) {
	t.Parallel()
	workspace := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")

	first := workspace.UpdateDocument(uri, []byte("v50"), 50)
	require.True(t, workspace.commitAnalysedDocument(uri, &document{URI: uri}, analysisOwner{token: 1, gen: first}, noDiagnostics))
	assert.Equal(t, int32(50), workspace.committedVersion[uri])

	second := workspace.UpdateDocument(uri, []byte("v51"), 51)
	assert.Equal(t, int32(50), workspace.committedVersion[uri], "committed version must lag the requested version until commit")

	assert.False(t, workspace.commitAnalysedDocument(uri, &document{URI: uri}, analysisOwner{token: 1, gen: first}, noDiagnostics))
	assert.Equal(t, int32(50), workspace.committedVersion[uri])

	assert.True(t, workspace.commitAnalysedDocument(uri, &document{URI: uri}, analysisOwner{token: 1, gen: second}, noDiagnostics))
	assert.Equal(t, int32(51), workspace.committedVersion[uri])
}

func TestSettleGeneration(t *testing.T) {
	t.Parallel()
	workspace := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	ctx := t.Context()

	assert.Zero(t, workspace.settleGeneration(uri, 0), "an unknown document needs no re-arm")

	generation := workspace.UpdateDocument(uri, []byte("v1"), 1)

	assert.Equal(t, generation, workspace.settleGeneration(uri, 0), "a newer pending edit must re-arm the latest generation")

	assert.Zero(t, workspace.settleGeneration(uri, generation), "the just-attempted latest generation must not re-arm itself")

	_, _, _ = workspace.setupAnalysisContext(ctx, uri, analysisRequest{generation: generation})
	assert.Zero(t, workspace.settleGeneration(uri, 0), "an owned URI must not re-arm")

	require.True(t, workspace.commitAnalysedDocument(uri, &document{URI: uri, dirty: false}, analysisOwner{token: 1, gen: generation}, noDiagnostics))
	assert.Zero(t, workspace.settleGeneration(uri, 0), "a clean document needs no re-arm")
}

func TestUpdateDocument_GenerationsAreOrderedAcrossDocuments(t *testing.T) {
	t.Parallel()
	workspace := createTestWorkspace()
	page := protocol.DocumentURI("file:///project/pages/index.pk")
	partial := protocol.DocumentURI("file:///project/partials/card.pk")

	pageFirst := workspace.UpdateDocument(page, []byte("v1"), 1)
	partialFirst := workspace.UpdateDocument(partial, []byte("v1"), 1)
	pageSecond := workspace.UpdateDocument(page, []byte("v2"), 2)

	assert.Less(t, pageFirst, partialFirst, "an edit of another document takes a later generation")
	assert.Less(t, partialFirst, pageSecond)
	assert.Equal(t, pageSecond, workspace.currentGeneration(page))
	assert.Equal(t, partialFirst, workspace.currentGeneration(partial))
}

func TestDocumentAt(t *testing.T) {
	t.Parallel()
	uri := protocol.DocumentURI("file:///project/pages/index.pk")
	testCases := []struct {
		prepare func(workspace *workspace) uint64
		name    string
		want    bool
	}{
		{
			name: "the committed document of the asked generation is returned",
			prepare: func(workspace *workspace) uint64 {
				generation := workspace.UpdateDocument(uri, []byte("v1"), 1)
				workspace.commitAnalysedDocument(uri, &document{URI: uri}, analysisOwner{token: 1, gen: generation}, noDiagnostics)
				return generation
			},
			want: true,
		},
		{
			name: "a generation whose analysis has not committed has no document",
			prepare: func(workspace *workspace) uint64 {
				return workspace.UpdateDocument(uri, []byte("v1"), 1)
			},
		},
		{
			name: "an edit after the asked generation hides its document",
			prepare: func(workspace *workspace) uint64 {
				generation := workspace.UpdateDocument(uri, []byte("v1"), 1)
				workspace.commitAnalysedDocument(uri, &document{URI: uri}, analysisOwner{token: 1, gen: generation}, noDiagnostics)
				workspace.UpdateDocument(uri, []byte("v2"), 2)
				return generation
			},
		},
		{
			name: "a newer committed generation is not the asked one",
			prepare: func(workspace *workspace) uint64 {
				generation := workspace.UpdateDocument(uri, []byte("v1"), 1)
				newer := workspace.UpdateDocument(uri, []byte("v2"), 2)
				workspace.commitAnalysedDocument(uri, &document{URI: uri}, analysisOwner{token: 1, gen: newer}, noDiagnostics)
				return generation
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			workspace := createTestWorkspace()
			generation := testCase.prepare(workspace)

			document, found := workspace.documentAt(uri, generation)

			assert.Equal(t, testCase.want, found)
			assert.Equal(t, testCase.want, document != nil)
		})
	}
}
