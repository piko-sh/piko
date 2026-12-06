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
	"sync/atomic"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	publisherTestURI = protocol.DocumentURI("file:///project/pages/index.pk")
)

type gatedSender struct {
	entered chan uint32
	release chan struct{}
	sent    []uint32
	mu      sync.Mutex
}

func newGatedSender() *gatedSender {
	return &gatedSender{entered: make(chan uint32, 8), release: make(chan struct{}, 8)}
}

func (g *gatedSender) send(_ context.Context, params *protocol.PublishDiagnosticsParams) error {
	g.entered <- params.Version
	<-g.release
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sent = append(g.sent, params.Version)
	return nil
}

func (g *gatedSender) versions() []uint32 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]uint32(nil), g.sent...)
}

func countingRenderer(renders *atomic.Int32) diagnosticsRenderer {
	return func(context.Context) []protocol.Diagnostic {
		renders.Add(1)
		return nil
	}
}

func fullStamp(generation uint64) publishStamp {
	return publishStamp{generation: generation, token: 1, phase: phaseFull}
}

func TestPublishStampBefore(t *testing.T) {
	testCases := []struct {
		name   string
		stamp  publishStamp
		other  publishStamp
		before bool
	}{
		{name: "an older generation is before", stamp: fullStamp(1), other: fullStamp(2), before: true},
		{name: "a newer generation is not before", stamp: fullStamp(3), other: fullStamp(2)},
		{
			name:   "the early publish of a generation is before its full publish",
			stamp:  publishStamp{generation: 2, token: 9, phase: phaseEarly},
			other:  publishStamp{generation: 2, token: 1, phase: phaseFull},
			before: true,
		},
		{
			name:   "an earlier analysis of the same generation is before a later one",
			stamp:  publishStamp{generation: 2, token: 4, phase: phaseFull},
			other:  publishStamp{generation: 2, token: 5, phase: phaseFull},
			before: true,
		},
		{name: "an equal stamp is not before, so a refresh replaces", stamp: fullStamp(2), other: fullStamp(2)},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.before, testCase.stamp.before(testCase.other))
		})
	}
}

func TestDiagnosticsPublisher_ANewerPublishReplacesAPendingOneUnrendered(t *testing.T) {
	sender := newGatedSender()
	publisher := newDiagnosticsPublisher(sender.send)
	var renders atomic.Int32
	require.True(t, publisher.submit(publisherTestURI, fullStamp(1), 1, countingRenderer(&renders), false))
	firstFlushed := make(chan struct{})
	go func() {
		publisher.flush(t.Context(), publisherTestURI)
		close(firstFlushed)
	}()
	assert.Equal(t, uint32(1), <-sender.entered, "the first publish is being sent")

	require.True(t, publisher.submit(publisherTestURI, fullStamp(2), 2, countingRenderer(&renders), false))
	require.True(t, publisher.submit(publisherTestURI, fullStamp(3), 3, countingRenderer(&renders), false))
	secondFlushed := make(chan struct{})
	go func() {
		publisher.flush(t.Context(), publisherTestURI)
		close(secondFlushed)
	}()
	sender.release <- struct{}{}
	assert.Equal(t, uint32(3), <-sender.entered, "the newest pending publish goes next")
	sender.release <- struct{}{}
	<-firstFlushed
	<-secondFlushed

	assert.Equal(t, []uint32{1, 3}, sender.versions())
	assert.Equal(t, int32(2), renders.Load(), "the replaced publish is never rendered")
}

func TestDiagnosticsPublisher_Submit(t *testing.T) {
	testCases := []struct {
		name     string
		first    publishStamp
		second   publishStamp
		accepted bool
	}{
		{name: "an older generation is dropped", first: fullStamp(3), second: fullStamp(2)},
		{
			name:   "an early publish after the full publish of its generation is dropped",
			first:  publishStamp{generation: 4, token: 1, phase: phaseFull},
			second: publishStamp{generation: 4, token: 1, phase: phaseEarly},
		},
		{
			name:     "a full publish after the early publish of its generation is accepted",
			first:    publishStamp{generation: 4, token: 1, phase: phaseEarly},
			second:   publishStamp{generation: 4, token: 1, phase: phaseFull},
			accepted: true,
		},
		{name: "a refresh of the committed analysis is accepted", first: fullStamp(5), second: fullStamp(5), accepted: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			publisher := newDiagnosticsPublisher(func(context.Context, *protocol.PublishDiagnosticsParams) error { return nil })
			require.True(t, publisher.submit(publisherTestURI, testCase.first, 1, noDiagnostics, false))

			assert.Equal(t, testCase.accepted, publisher.submit(publisherTestURI, testCase.second, 2, noDiagnostics, false))
		})
	}
}

func TestDiagnosticsPublisher_FlushWaitsForTheActiveSender(t *testing.T) {
	sender := newGatedSender()
	publisher := newDiagnosticsPublisher(sender.send)
	publisher.submit(publisherTestURI, publishStamp{generation: 1, token: 1, phase: phaseEarly}, 1, noDiagnostics, false)
	go publisher.flush(t.Context(), publisherTestURI)
	<-sender.entered

	publisher.submit(publisherTestURI, fullStamp(1), 2, noDiagnostics, false)
	fullFlushed := make(chan struct{})
	go func() {
		publisher.flush(t.Context(), publisherTestURI)
		close(fullFlushed)
	}()
	sender.release <- struct{}{}
	<-sender.entered
	select {
	case <-fullFlushed:
		t.Fatal("the full publish's flush returned before the full publish was sent")
	default:
	}
	sender.release <- struct{}{}
	<-fullFlushed

	assert.Equal(t, []uint32{1, 2}, sender.versions(), "the early publish is sent before the full one, never after")
}

func TestDiagnosticsPublisher_ARemovedDocumentsLaneIsForgottenOnceSent(t *testing.T) {
	var sent []protocol.PublishDiagnosticsParams
	publisher := newDiagnosticsPublisher(func(_ context.Context, params *protocol.PublishDiagnosticsParams) error {
		sent = append(sent, *params)
		return nil
	})
	publisher.submit(publisherTestURI, fullStamp(1), 1, failureDiagnostics("broken"), false)
	publisher.submit(publisherTestURI, fullStamp(2), 1, noDiagnostics, true)

	publisher.flush(t.Context(), publisherTestURI)

	require.Len(t, sent, 1)
	assert.Empty(t, sent[0].Diagnostics, "the close clears the document's diagnostics")
	assert.NotNil(t, sent[0].Diagnostics)
	assert.Empty(t, publisher.lanes)
}

func TestDiagnosticsPublisher_APanickingRendererReleasesTheLane(t *testing.T) {
	var sent atomic.Int32
	publisher := newDiagnosticsPublisher(func(context.Context, *protocol.PublishDiagnosticsParams) error {
		sent.Add(1)
		return nil
	})
	publisher.submit(publisherTestURI, fullStamp(1), 1, func(context.Context) []protocol.Diagnostic { panic("render broke") }, false)
	require.Panics(t, func() { publisher.flush(t.Context(), publisherTestURI) })

	publisher.submit(publisherTestURI, fullStamp(2), 2, noDiagnostics, false)
	publisher.flush(t.Context(), publisherTestURI)

	assert.Equal(t, int32(1), sent.Load())
}

func TestSubmitAffectedDiagnostics(t *testing.T) {
	const dependentPath = "/project/partials/card.pk"
	dependentURI := documentURIForPath(dependentPath)
	testCases := []struct {
		name          string
		dependentEdit bool
		want          int
	}{
		{name: "an open dependent gets the triggering analysis's diagnostics", want: 1},
		{name: "a dependent edited after the analysis started is left to its own analysis", dependentEdit: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := newPublishRecorder()
			ws := createTestWorkspace()
			ws.client = recorder.client()
			ws.UpdateDocument(dependentURI, []byte("<template></template>"), 1)
			triggering := ws.UpdateDocument(editTestURI, []byte("<template></template>"), 1)
			if testCase.dependentEdit {
				ws.UpdateDocument(dependentURI, []byte("<template>x</template>"), 2)
			}
			snapshot := testFullAnalysis(&annotator_dto.ProjectAnnotationResult{AllDiagnostics: []*ast_domain.Diagnostic{{
				Severity:   ast_domain.Error,
				Message:    "unknown prop",
				SourcePath: dependentPath,
				Location:   ast_domain.Location{Line: 1, Column: 1},
			}}})

			submitted := ws.submitAffectedDiagnostics(snapshot, []string{"partials/card.pk"}, &ModuleContext{ModuleRoot: "/project"}, analysisOwner{token: 1, gen: triggering})
			for _, uri := range submitted {
				ws.publisher.flush(t.Context(), uri)
			}

			require.Len(t, recorder.published, testCase.want)
			if testCase.want > 0 {
				published := <-recorder.published
				assert.Equal(t, dependentURI, published.URI)
				assert.Equal(t, uint32(1), published.Version)
				require.Len(t, published.Diagnostics, 1)
				assert.Equal(t, "unknown prop", published.Diagnostics[0].Message)
			}
		})
	}
}
