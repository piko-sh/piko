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
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/wdk/clock"
)

const (
	editTestURI    = protocol.DocumentURI("file:///project/pages/typing.pk")
	editTestDelay  = 75 * time.Millisecond
	timerSetupWait = 10 * time.Second
)

var (
	errHashingSuperseded = errors.New("calculating hash for build: analysis superseded by newer document version")
)

type failingProjectBuilder struct {
	err   error
	calls atomic.Int32
}

func (b *failingProjectBuilder) BuildEditorAnalysis(context.Context, coordinator_dto.PreparedRequest) (*annotator_dto.EditorAnalysis, error) {
	b.calls.Add(1)
	return nil, b.err
}

type countingComponentFacts struct {
	calls atomic.Int32
}

func (f *countingComponentFacts) ComponentFacts(context.Context, resolver_domain.ResolverPort, string, []byte) (annotator_dto.ComponentFacts, error) {
	f.calls.Add(1)
	return annotator_dto.ComponentFacts{}, nil
}

func newEditTestServer(t *testing.T, ws *workspace, mockClock *clock.MockClock) *Server {
	t.Helper()
	serverCtx, cancel := context.WithCancelCause(t.Context())
	t.Cleanup(func() { cancel(errors.New("edit analysis test finished")) })
	return &Server{
		workspace:         ws,
		docCache:          ws.docCache,
		serverCtx:         serverCtx,
		clock:             mockClock,
		editAnalysisDelay: editTestDelay,
		analysisSemaphore: make(chan struct{}, maxConcurrentAnalysis),
	}
}

func typeEdit(t *testing.T, server *Server, mockClock *clock.MockClock, index int) uint64 {
	t.Helper()
	baseline := mockClock.TimerCount()
	content := fmt.Appendf(nil, "<template>%d</template>", index)
	gen := server.workspace.UpdateDocument(editTestURI, content, int32(index+1))
	server.runEditAnalysis(editTestURI, gen, content, nil)
	require.True(t, mockClock.AwaitTimerSetup(baseline, timerSetupWait), "the edit analysis waits on the clock")
	return gen
}

func drainEditTestServer(server *Server) {
	server.backgroundWg.Wait()
	server.workspace.goroutineWG.Wait()
}

func TestEditAnalysis_ABurstOfEditsStartsOneAnalysis(t *testing.T) {
	ws := createTestWorkspace()
	mockClock := clock.NewMockClock(time.Unix(1_000, 0))
	server := newEditTestServer(t, ws, mockClock)

	for index := range 3 {
		typeEdit(t, server, mockClock, index)
	}
	ws.mu.RLock()
	started := ws.analysisCounter
	ws.mu.RUnlock()
	assert.Zero(t, started, "no analysis starts while edits keep arriving within the delay")

	mockClock.Advance(editTestDelay)
	drainEditTestServer(server)

	assert.Equal(t, uint64(1), ws.analysisCounter, "the burst costs one analysis, of its last edit")
	assert.Empty(t, ws.scheduledEdits)
}

func TestEditAnalysis_CancelsAnOlderAnalysisAtOnce(t *testing.T) {
	ws := createTestWorkspace()
	mockClock := clock.NewMockClock(time.Unix(1_000, 0))
	server := newEditTestServer(t, ws, mockClock)
	var cancelled atomic.Bool
	ws.inFlight[editTestURI] = analysisOwner{token: 7, gen: 1}
	ws.cancelFuncs[editTestURI] = func(error) { cancelled.Store(true) }
	ws.requestedGeneration[editTestURI] = 1
	ws.nextGeneration = 1

	typeEdit(t, server, mockClock, 1)

	assert.True(t, cancelled.Load(), "the stale analysis stops when the edit arrives, not when its delay ends")
	ws.mu.Lock()
	delete(ws.inFlight, editTestURI)
	ws.mu.Unlock()
	mockClock.Advance(editTestDelay)
	drainEditTestServer(server)
}

func TestSettleGeneration_LeavesAScheduledEditToItsOwnAnalysis(t *testing.T) {
	ws := createTestWorkspace()
	ws.documents[editTestURI] = &document{URI: editTestURI, dirty: true}
	ws.requestedGeneration[editTestURI] = 3

	assert.Equal(t, uint64(3), ws.settleGeneration(editTestURI, 2), "an unscheduled newer generation is re-armed")

	ws.scheduleEdit(editTestURI, 3)
	assert.Zero(t, ws.settleGeneration(editTestURI, 2), "a scheduled edit is not started early by a finishing analysis")

	ws.finishScheduledEdit(editTestURI, 2)
	assert.Equal(t, uint64(3), ws.scheduledEdits[editTestURI], "an older wait does not clear a newer schedule")
	ws.finishScheduledEdit(editTestURI, 3)
	assert.Empty(t, ws.scheduledEdits)
}

func TestEditAnalysis_JoinsAnAnalysisARequestStartedMeanwhile(t *testing.T) {
	ws := createTestWorkspace()
	mockClock := clock.NewMockClock(time.Unix(1_000, 0))
	server := newEditTestServer(t, ws, mockClock)
	var joined sync.WaitGroup
	joined.Add(1)
	var afterDocument atomic.Pointer[document]
	after := func(_ context.Context, analysed *document) {
		afterDocument.Store(analysed)
		joined.Done()
	}

	baseline := mockClock.TimerCount()
	content := []byte("<template>x</template>")
	gen := ws.UpdateDocument(editTestURI, content, 1)
	server.runEditAnalysis(editTestURI, gen, content, after)
	require.True(t, mockClock.AwaitTimerSetup(baseline, timerSetupWait))

	var cancelled atomic.Bool
	requestDone := make(chan struct{})
	ws.mu.Lock()
	ws.inFlight[editTestURI] = analysisOwner{token: 9, gen: gen}
	ws.cancelFuncs[editTestURI] = func(error) { cancelled.Store(true) }
	ws.analysisDone[editTestURI] = requestDone
	ws.mu.Unlock()

	mockClock.Advance(editTestDelay)
	analysed := &document{URI: editTestURI, dirty: false}
	ws.mu.Lock()
	ws.documents[editTestURI] = analysed
	ws.mu.Unlock()
	close(requestDone)
	joined.Wait()
	drainEditTestServer(server)

	assert.False(t, cancelled.Load(), "the request's analysis of the same content is not cancelled")
	assert.Same(t, analysed, afterDocument.Load())
	assert.Zero(t, ws.analysisCounter, "no second analysis of the same generation starts")
}

func TestGetDocumentForCompletion_ReleasesTheOrderBeforeWaiting(t *testing.T) {
	ws := createTestWorkspace()
	analysed := &document{URI: editTestURI, dirty: true}
	ws.documents[editTestURI] = analysed
	done := make(chan struct{})
	ws.analysisDone[editTestURI] = done
	var released atomic.Bool
	ctx := WithOrderingRelease(t.Context(), func() {
		if released.CompareAndSwap(false, true) {
			ws.mu.Lock()
			analysed.dirty = false
			ws.mu.Unlock()
			close(done)
		}
	})
	waitCtx, cancel := context.WithTimeoutCause(ctx, timerSetupWait, errors.New("completion waited without releasing the order"))
	defer cancel()

	result, err := ws.GetDocumentForCompletion(waitCtx, editTestURI)

	require.NoError(t, err)
	require.NoError(t, waitCtx.Err(), "the wait ended because the order was released, not at its deadline")
	assert.True(t, released.Load(), "the edits behind the completion may run while it waits")
	assert.Same(t, analysed, result)
}

func TestRunAnalysisForInteractiveRequest_ReleasesTheOrderBeforeWaiting(t *testing.T) {
	ws := createTestWorkspace()
	analysed := &document{URI: editTestURI, dirty: true}
	ws.documents[editTestURI] = analysed
	done := make(chan struct{})
	ws.analysisDone[editTestURI] = done
	var released atomic.Bool
	ctx := WithOrderingRelease(t.Context(), func() {
		if released.CompareAndSwap(false, true) {
			ws.mu.Lock()
			analysed.dirty = false
			ws.mu.Unlock()
			close(done)
		}
	})

	result, err := ws.RunAnalysisForInteractiveRequest(ctx, editTestURI)

	require.NoError(t, err)
	assert.True(t, released.Load())
	assert.Same(t, analysed, result)
}

func TestRunFullAnalysis_ACancelledAnalysisPublishesNoFailure(t *testing.T) {
	ws := createTestWorkspace()
	var published []string
	var publishedMu sync.Mutex
	ws.client = &mockClient{PublishDiagnosticsFunc: func(_ context.Context, params *protocol.PublishDiagnosticsParams) error {
		publishedMu.Lock()
		defer publishedMu.Unlock()
		for _, diagnostic := range params.Diagnostics {
			published = append(published, diagnostic.Message)
		}
		return nil
	}}
	builder := &failingProjectBuilder{err: errHashingSuperseded}
	ws.coordinator = builder
	ws.requestedGeneration[editTestURI] = 2
	analysisCtx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("analysis superseded by newer document version"))
	moduleCtx := &ModuleContext{ModuleRoot: "/project", Resolver: &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/project" }}}

	result, err := ws.runFullAnalysis(t.Context(), analysisCtx, editTestURI, moduleCtx, nil, 2, 1)
	ws.goroutineWG.Wait()

	require.Error(t, err)
	assert.ErrorIs(t, err, errHashingSuperseded)
	assert.Nil(t, result)
	publishedMu.Lock()
	defer publishedMu.Unlock()
	for _, message := range published {
		assert.False(t, strings.HasPrefix(message, "Analysis failed"), "a superseded analysis is not reported to the user as a failure: %s", message)
	}
}

func TestEarlyDiagnostics_CarryTheVersionOfTheirGeneration(t *testing.T) {
	builder := &gatedProjectBuilder{gate: make(chan struct{}), finished: make(chan struct{}), events: []*annotator_dto.AnnotatedComponentEvent{earlyTestEvent(earlyTestPath)}}
	close(builder.gate)
	recorder := newPublishRecorder()
	ws := createTestWorkspace()
	ws.client = recorder.client()
	ws.coordinator = builder
	ws.requestedGeneration[earlyTestURI] = 4
	ws.versions[earlyTestURI] = 11

	_, err := ws.runCoordinatorAnalysis(t.Context(), earlyTestURI, analysisOwner{token: 1, gen: 4}, nil, nil)
	ws.goroutineWG.Wait()

	require.NoError(t, err)
	require.Len(t, recorder.published, 1)
	assert.Equal(t, uint32(11), (<-recorder.published).Version)
}

func TestCommitAnalysedDocument_PublishesTheCommittedVersion(t *testing.T) {
	recorder := newPublishRecorder()
	ws := createTestWorkspace()
	ws.client = recorder.client()
	analysed := ws.UpdateDocument(editTestURI, []byte("<template>6</template>"), 6)
	require.True(t, ws.commitAnalysedDocument(editTestURI, &document{URI: editTestURI}, analysisOwner{token: 1, gen: analysed}, noDiagnostics))
	ws.UpdateDocument(editTestURI, []byte("<template>9</template>"), 9)

	ws.publisher.flush(t.Context(), editTestURI)

	require.Len(t, recorder.published, 1)
	assert.Equal(t, uint32(6), (<-recorder.published).Version, "diagnostics describe the analysed version, not the latest typed one")
}

func TestEditAnalysis_ContinuousEditsStartAnAnalysisWithinTheBoundedWait(t *testing.T) {
	const cadence = 50 * time.Millisecond
	const boundedWait = 400 * time.Millisecond
	ws := createTestWorkspace()
	mockClock := clock.NewMockClock(time.Unix(1_000, 0))
	server := newEditTestServer(t, ws, mockClock)
	server.maxEditAnalysisWait = boundedWait

	for elapsed := time.Duration(0); elapsed < boundedWait; elapsed += cadence {
		typeEdit(t, server, mockClock, int(elapsed/cadence))
		assert.Zero(t, analysesStarted(ws), "no analysis starts before the bounded wait at %s", elapsed)
		mockClock.Advance(cadence)
	}
	require.True(t, drainWithin(t, server))

	assert.Equal(t, uint64(1), analysesStarted(ws), "the burst's analysis starts at the bounded wait although edits continue")
}

func TestBoundEditDelay(t *testing.T) {
	start := time.Unix(1_000, 0)
	testCases := []struct {
		name       string
		elapsed    time.Duration
		delay      time.Duration
		maxWait    time.Duration
		wantDelay  time.Duration
		wantForced bool
	}{
		{name: "a wait inside the bound is kept", elapsed: 100 * time.Millisecond, delay: 75 * time.Millisecond, maxWait: 400 * time.Millisecond, wantDelay: 75 * time.Millisecond},
		{name: "a wait past the bound is cut to it", elapsed: 350 * time.Millisecond, delay: 75 * time.Millisecond, maxWait: 400 * time.Millisecond, wantDelay: 50 * time.Millisecond, wantForced: true},
		{name: "an edit after the bound starts at once", elapsed: 500 * time.Millisecond, delay: 75 * time.Millisecond, maxWait: 400 * time.Millisecond, wantForced: true},
		{name: "an edit that starts at once is not forced", elapsed: 500 * time.Millisecond, maxWait: 400 * time.Millisecond},
		{name: "no bound leaves the wait alone", elapsed: 500 * time.Millisecond, delay: 75 * time.Millisecond, maxWait: -1, wantDelay: 75 * time.Millisecond},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			server := &Server{clock: clock.NewMockClock(start.Add(testCase.elapsed)), maxEditAnalysisWait: testCase.maxWait}

			delay, forced := server.boundEditDelay(start, testCase.delay)

			assert.Equal(t, testCase.wantDelay, delay)
			assert.Equal(t, testCase.wantForced, forced)
		})
	}
}

func TestEditAnalysis_ASupersededEditComputesNoCacheHint(t *testing.T) {
	ws := createTestWorkspace()
	facts := &countingComponentFacts{}
	ws.componentFacts = facts
	ws.documents[editTestURI] = &document{URI: editTestURI, Content: cacheHintPage(cacheHintTemplate, "x"), dirty: false}
	mockClock := clock.NewMockClock(time.Unix(1_000, 0))
	server := newEditTestServer(t, ws, mockClock)
	older := cacheHintPage(cacheHintTemplate, "xy")
	olderGeneration := ws.UpdateDocument(editTestURI, older, 2)
	ws.UpdateDocument(editTestURI, cacheHintPage(cacheHintTemplate, "xyz"), 3)

	server.runEditAnalysis(editTestURI, olderGeneration, older, nil)
	require.True(t, drainWithin(t, server))

	assert.Zero(t, facts.calls.Load(), "no component facts are looked up for an edit a newer one replaced")
	assert.Zero(t, mockClock.TimerCount(), "no wait is scheduled for it")
	assert.Zero(t, analysesStarted(ws))
}

func TestSupersede_LeavesAForcedAnalysisRunning(t *testing.T) {
	testCases := []struct {
		name          string
		forced        bool
		wantCancelled bool
	}{
		{name: "an analysis waited out normally is cancelled by a newer edit", wantCancelled: true},
		{name: "a forced analysis keeps running", forced: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ws := createTestWorkspace()
			var cancelled atomic.Bool
			ws.inFlight[editTestURI] = analysisOwner{token: 7, gen: 1}
			ws.cancelFuncs[editTestURI] = func(error) { cancelled.Store(true) }
			if testCase.forced {
				ws.forced[editTestURI] = forcedAnalysis{token: 7}
			}

			ws.supersede(editTestURI, 2)

			assert.Equal(t, testCase.wantCancelled, cancelled.Load())
		})
	}
}

func TestCommitAnalysedDocument_AForcedAnalysisCommitsItsSupersededGeneration(t *testing.T) {
	testCases := []struct {
		name          string
		forcedToken   uint64
		committedGen  uint64
		wantCommitted bool
	}{
		{name: "a forced analysis newer than the committed one commits", forcedToken: 5, wantCommitted: true},
		{name: "an analysis that was not forced does not", forcedToken: 0},
		{name: "a forced analysis older than the committed one does not", forcedToken: 5, committedGen: 99},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := newPublishRecorder()
			ws := createTestWorkspace()
			ws.client = recorder.client()
			analysedContent := []byte("<template>typed</template>")
			analysed := ws.UpdateDocument(editTestURI, analysedContent, 4)
			if testCase.forcedToken != 0 {
				ws.forced[editTestURI] = forcedAnalysis{content: analysedContent, token: testCase.forcedToken, version: 4}
			}
			ws.committed[editTestURI] = analysisOwner{token: 1, gen: testCase.committedGen}
			ws.UpdateDocument(editTestURI, []byte("<template>typed more</template>"), 5)

			committed := ws.commitAnalysedDocument(editTestURI, &document{URI: editTestURI, Content: []byte("newer")},
				analysisOwner{token: 5, gen: analysed}, noDiagnostics)
			ws.publisher.flush(t.Context(), editTestURI)

			require.Equal(t, testCase.wantCommitted, committed)
			if !testCase.wantCommitted {
				assert.Empty(t, recorder.published)
				return
			}
			stored, _ := ws.GetDocument(editTestURI)
			assert.True(t, stored.dirty, "the latest content still needs its own analysis")
			assert.Equal(t, analysedContent, stored.Content, "the document keeps the content it analysed")
			require.Len(t, recorder.published, 1)
			assert.Equal(t, uint32(4), (<-recorder.published).Version, "its diagnostics describe the version it analysed")
		})
	}
}

func TestEditAnalysis_AnEditPastTheBoundedWaitLeavesNoScheduleBehind(t *testing.T) {
	ws := createTestWorkspace()
	mockClock := clock.NewMockClock(time.Unix(1_000, 0))
	server := newEditTestServer(t, ws, mockClock)
	server.maxEditAnalysisWait = 400 * time.Millisecond
	ws.burstStart[editTestURI] = mockClock.Now().Add(-time.Second)
	ws.lastEditAt[editTestURI] = mockClock.Now().Add(-10 * time.Millisecond)
	content := []byte("<template>late</template>")

	server.runEditAnalysis(editTestURI, ws.UpdateDocument(editTestURI, content, 1), content, nil)
	require.True(t, drainWithin(t, server))

	assert.Equal(t, uint64(1), analysesStarted(ws), "the edit past the bound is analysed at once")
	assert.Empty(t, ws.scheduledEdits, "no schedule is left to stop a later re-arm")
}

func TestAwaitForcedAnalysis_GivesUpAfterTheBoundedWait(t *testing.T) {
	ws := createTestWorkspace()
	mockClock := clock.NewMockClock(time.Unix(1_000, 0))
	server := newEditTestServer(t, ws, mockClock)
	server.maxEditAnalysisWait = 400 * time.Millisecond
	ws.inFlight[editTestURI] = analysisOwner{token: 7, gen: 1}
	ws.forced[editTestURI] = forcedAnalysis{token: 7}
	ws.analysisDone[editTestURI] = make(chan struct{})
	baseline := mockClock.TimerCount()
	waited := make(chan bool, 1)

	go func() { waited <- server.awaitForcedAnalysis(t.Context(), editTestURI) }()
	require.True(t, mockClock.AwaitTimerSetup(baseline, timerSetupWait))
	mockClock.Advance(400 * time.Millisecond)

	assert.True(t, <-waited, "a forced analysis that does not finish stops holding back later edits")
}
