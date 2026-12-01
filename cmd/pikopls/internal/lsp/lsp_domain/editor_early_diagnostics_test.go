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
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

const (
	earlyTestURI  = protocol.DocumentURI("file:///project/pages/index.pk")
	earlyTestPath = "/project/pages/index.pk"
)

type gatedProjectBuilder struct {
	gate      chan struct{}
	finished  chan struct{}
	events    []*annotator_dto.AnnotatedComponentEvent
	firstPath string
}

func (b *gatedProjectBuilder) BuildEditorAnalysis(_ context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.EditorAnalysis, error) {
	defer close(b.finished)
	sink := request.AnnotatedComponentSink()
	b.firstPath = sink.FirstSourcePath
	for _, event := range b.events {
		event.Generation = sink.Generation
		sink.Deliver(event)
	}
	<-b.gate
	return &annotator_dto.EditorAnalysis{}, nil
}

type publishRecorder struct {
	published chan *protocol.PublishDiagnosticsParams
}

func newPublishRecorder() *publishRecorder {
	return &publishRecorder{published: make(chan *protocol.PublishDiagnosticsParams, 8)}
}

func (r *publishRecorder) client() *mockClient {
	return &mockClient{PublishDiagnosticsFunc: func(_ context.Context, params *protocol.PublishDiagnosticsParams) error {
		r.published <- params
		return nil
	}}
}

func earlyTestEvent(path string) *annotator_dto.AnnotatedComponentEvent {
	return &annotator_dto.AnnotatedComponentEvent{
		HashedName: "index_abc",
		SourcePath: path,
		Diagnostics: []*ast_domain.Diagnostic{{
			Severity:   ast_domain.Error,
			Message:    "unknown property",
			SourcePath: earlyTestPath,
			Location:   ast_domain.Location{Line: 3, Column: 5},
		}},
	}
}

func runGatedAnalysis(t *testing.T, builder *gatedProjectBuilder, recorder *publishRecorder, requested, analysed uint64) <-chan struct{} {
	t.Helper()
	ws := createTestWorkspace()
	ws.client = recorder.client()
	ws.coordinator = builder
	ws.requestedGeneration[earlyTestURI] = requested

	analysisDone := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		defer close(analysisDone)
		_, err := ws.runCoordinatorAnalysis(t.Context(), earlyTestURI, analysisOwner{token: 1, gen: analysed}, nil, nil)
		assert.NoError(t, err)
		ws.goroutineWG.Wait()
	})
	t.Cleanup(wg.Wait)
	return analysisDone
}

func TestEarlyDiagnostics_PublishBeforeDependentsFinish(t *testing.T) {
	builder := &gatedProjectBuilder{gate: make(chan struct{}), finished: make(chan struct{}), events: []*annotator_dto.AnnotatedComponentEvent{earlyTestEvent(earlyTestPath)}}
	recorder := newPublishRecorder()
	runGatedAnalysis(t, builder, recorder, 5, 5)

	select {
	case params := <-recorder.published:
		assert.Equal(t, earlyTestURI, params.URI)
		require.Len(t, params.Diagnostics, 1)
		assert.Equal(t, "unknown property", params.Diagnostics[0].Message)
	case <-time.After(10 * time.Second):
		t.Fatal("no early publish arrived")
	}
	select {
	case <-builder.finished:
		t.Fatal("the build finished before the early publish was checked")
	default:
	}
	assert.Equal(t, earlyTestPath, builder.firstPath, "phase 2 starts the triggering component first")
	close(builder.gate)
	<-builder.finished
}

func TestEarlyDiagnostics_DropsSupersededGenerations(t *testing.T) {
	builder := &gatedProjectBuilder{gate: make(chan struct{}), finished: make(chan struct{}), events: []*annotator_dto.AnnotatedComponentEvent{earlyTestEvent(earlyTestPath)}}
	close(builder.gate)
	recorder := newPublishRecorder()
	analysisDone := runGatedAnalysis(t, builder, recorder, 6, 5)

	<-analysisDone
	assert.Empty(t, recorder.published)
}

func TestEarlyDiagnostics_IgnoreOtherComponents(t *testing.T) {
	builder := &gatedProjectBuilder{gate: make(chan struct{}), finished: make(chan struct{}), events: []*annotator_dto.AnnotatedComponentEvent{
		earlyTestEvent("/project/pages/other.pk"),
		earlyTestEvent(earlyTestPath),
		earlyTestEvent(earlyTestPath),
	}}
	close(builder.gate)
	recorder := newPublishRecorder()
	analysisDone := runGatedAnalysis(t, builder, recorder, 2, 2)

	<-analysisDone
	assert.Len(t, recorder.published, 1, "one early publish per analysis, for the triggering component only")
}

func TestEarlyDiagnostics_DeliverDoesNotWaitForThePublish(t *testing.T) {
	ws := createTestWorkspace()
	release := make(chan struct{})
	published := make(chan struct{})
	ws.client = &mockClient{PublishDiagnosticsFunc: func(_ context.Context, _ *protocol.PublishDiagnosticsParams) error {
		<-release
		close(published)
		return nil
	}}
	ws.requestedGeneration[earlyTestURI] = 3
	sink := ws.earlyDiagnosticsSink(t.Context(), earlyTestURI, analysisOwner{token: 1, gen: 3})
	delivered := make(chan struct{})
	go func() {
		event := earlyTestEvent(earlyTestPath)
		event.Generation = 3
		sink.Deliver(event)
		close(delivered)
	}()

	select {
	case <-delivered:
	case <-time.After(10 * time.Second):
		close(release)
		t.Fatal("delivering an annotated component waited for the client publish")
	}
	close(release)
	ws.goroutineWG.Wait()
	select {
	case <-published:
	default:
		t.Fatal("the early publish did not finish on its tracked goroutine")
	}
}
