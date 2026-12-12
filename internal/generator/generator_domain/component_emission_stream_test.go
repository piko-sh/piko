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

package generator_domain

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"
	"weak"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/syncmap"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/workbudget"
	"piko.sh/piko/wdk/clock"
)

func emitEveryComponentAtJoin(ctx context.Context, s *generatorService, project *annotator_dto.ProjectAnnotationResult) (*syncmap.Map, error) {
	stream := newComponentEmissionStream(ctx, s.workBudget, 1, s.componentEmitter(nil, nil))
	artefactMap, _, err := stream.finish(ctx, s.workBudget, project, s.generateComponentInto(project, nil, nil))
	return artefactMap, err
}

type emissionCounter struct {
	byHashedName map[string]int
	mu           sync.Mutex
}

func (c *emissionCounter) emitter() *mockCodeEmitterFactory {
	return &mockCodeEmitterFactory{NewEmitterFunc: func() CodeEmitterPort {
		return &mockCodeEmitter{EmitCodeFunc: func(_ context.Context, _ *annotator_dto.AnnotationResult, request generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.byHashedName == nil {
				c.byHashedName = make(map[string]int)
			}
			c.byHashedName[request.HashedName]++
			return []byte("package " + request.HashedName), nil, nil
		}}
	}}
}

func (c *emissionCounter) count(hashedName string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.byHashedName[hashedName]
}

func streamTestProject(hashedNames ...string) *annotator_dto.ProjectAnnotationResult {
	module := &annotator_dto.VirtualModule{ComponentsByHash: make(map[string]*annotator_dto.VirtualComponent)}
	project := &annotator_dto.ProjectAnnotationResult{
		VirtualModule:    module,
		ComponentResults: make(map[string]*annotator_dto.AnnotationResult),
	}
	for _, hashedName := range hashedNames {
		module.ComponentsByHash[hashedName] = &annotator_dto.VirtualComponent{
			HashedName:        hashedName,
			Source:            &annotator_dto.ParsedComponent{SourcePath: "/test/pages/" + hashedName + ".pk"},
			VirtualGoFilePath: "/test/dist/pages/" + hashedName + "/generated.go",
		}
		project.ComponentResults[hashedName] = &annotator_dto.AnnotationResult{VirtualModule: module}
	}
	return project
}

func streamEvent(project *annotator_dto.ProjectAnnotationResult, hashedName string, generation uint64) *annotator_dto.AnnotatedComponentEvent {
	return &annotator_dto.AnnotatedComponentEvent{
		Result:     project.ComponentResults[hashedName],
		HashedName: hashedName,
		SourcePath: "/test/pages/" + hashedName + ".pk",
		Generation: generation,
	}
}

func artefactContent(t *testing.T, artefactMap *syncmap.Map, hashedName string) string {
	t.Helper()
	value, ok := artefactMap.Load("/test/pages/" + hashedName + ".pk")
	require.True(t, ok, hashedName)
	artefact, isArtefact := value.(*EmittedComponent)
	require.True(t, isArtefact, hashedName)
	return string(artefact.Content)
}

func TestEmissionStream_UsesStreamedEmissionOfTheFinalAnnotation(t *testing.T) {
	t.Parallel()

	counter := &emissionCounter{}
	s := newTestService(func(s *generatorService) { s.codeEmitterFactory = counter.emitter() })
	project := streamTestProject("page_a", "page_b")
	stream := newComponentEmissionStream(t.Context(), nil, 7, s.componentEmitter(nil, nil))

	stream.sink().Deliver(streamEvent(project, "page_a", 7))
	artefactMap, stats, err := stream.finish(t.Context(), nil, project, s.generateComponentInto(project, nil, nil))

	require.NoError(t, err)
	assert.Equal(t, 1, stats.Streamed)
	assert.Equal(t, 1, stats.EmittedAtJoin)
	assert.Zero(t, stats.Dropped)
	assert.Positive(t, stats.FirstEmissionStart)
	assert.Equal(t, 1, counter.count("page_a"))
	assert.Equal(t, 1, counter.count("page_b"))
	assert.Equal(t, "package page_a", artefactContent(t, artefactMap, "page_a"))
	assert.Equal(t, "package page_b", artefactContent(t, artefactMap, "page_b"))
}

func TestEmissionStream_MatchesTheFinalVirtualComponentByHashedName(t *testing.T) {
	t.Parallel()

	counter := &emissionCounter{}
	s := newTestService(func(s *generatorService) { s.codeEmitterFactory = counter.emitter() })
	streamed := streamTestProject("page_a")
	copied := *streamed.VirtualModule.ComponentsByHash["page_a"]
	final := &annotator_dto.ProjectAnnotationResult{
		VirtualModule: &annotator_dto.VirtualModule{
			ComponentsByHash: map[string]*annotator_dto.VirtualComponent{"page_a": &copied},
		},
		ComponentResults: streamed.ComponentResults,
	}
	stream := newComponentEmissionStream(t.Context(), nil, 4, s.componentEmitter(nil, nil))

	stream.sink().Deliver(streamEvent(streamed, "page_a", 4))
	_, stats, err := stream.finish(t.Context(), nil, final, s.generateComponentInto(final, nil, nil))

	require.NoError(t, err)
	assert.Equal(t, 1, stats.Streamed, "a copy of the same virtual component does not force a second emission")
	assert.Equal(t, 1, counter.count("page_a"))
}

func TestEmissionStream_TheJoinEndsTheStreamWithANamedCause(t *testing.T) {
	t.Parallel()

	s := newTestService()
	project := streamTestProject("page_a")
	stream := newComponentEmissionStream(t.Context(), nil, 1, s.componentEmitter(nil, nil))
	var cause error
	cancel := stream.cancel
	stream.cancel = func(reason error) {
		cause = reason
		cancel(reason)
	}

	_, _, err := stream.finish(t.Context(), nil, project, s.generateComponentInto(project, nil, nil))

	require.NoError(t, err)
	require.ErrorIs(t, cause, errEmissionJoined)
}

func TestEmissionStream_DropsSupersededEmissions(t *testing.T) {
	t.Parallel()

	counter := &emissionCounter{}
	s := newTestService(func(s *generatorService) { s.codeEmitterFactory = counter.emitter() })
	superseded := streamTestProject("page_a")
	final := streamTestProject("page_a")
	stream := newComponentEmissionStream(t.Context(), nil, 3, s.componentEmitter(nil, nil))

	stream.sink().Deliver(streamEvent(superseded, "page_a", 3))
	artefactMap, stats, err := stream.finish(t.Context(), nil, final, s.generateComponentInto(final, nil, nil))

	require.NoError(t, err)
	assert.Zero(t, stats.Streamed)
	assert.Equal(t, 1, stats.EmittedAtJoin)
	assert.Equal(t, 1, stats.Dropped)
	assert.Equal(t, 2, counter.count("page_a"))
	value, _ := artefactMap.Load("/test/pages/page_a.pk")
	artefact, isArtefact := value.(*EmittedComponent)
	require.True(t, isArtefact)
	assert.Same(t, final.ComponentResults["page_a"], artefact.Result)
}

func TestEmissionStream_IgnoresEventsOfAnotherGeneration(t *testing.T) {
	t.Parallel()

	counter := &emissionCounter{}
	s := newTestService(func(s *generatorService) { s.codeEmitterFactory = counter.emitter() })
	project := streamTestProject("page_a")
	stream := newComponentEmissionStream(t.Context(), nil, 5, s.componentEmitter(nil, nil))

	stream.deliver(streamEvent(project, "page_a", 4))
	_, stats, err := stream.finish(t.Context(), nil, project, s.generateComponentInto(project, nil, nil))

	require.NoError(t, err)
	assert.Zero(t, stats.Streamed)
	assert.Zero(t, stats.Dropped)
	assert.Equal(t, 1, counter.count("page_a"))
}

func TestEmissionStream_DeliverDoesNotWaitForTheBudget(t *testing.T) {
	t.Parallel()

	budget := workbudget.New(1, 0)
	release, err := budget.AcquireSlot(t.Context())
	require.NoError(t, err)
	s := newTestService()
	project := streamTestProject("page_a", "page_b", "page_c")
	stream := newComponentEmissionStream(t.Context(), budget, 1, s.componentEmitter(nil, nil))

	for _, hashedName := range []string{"page_a", "page_b", "page_c"} {
		stream.sink().Deliver(streamEvent(project, hashedName, 1))
	}
	release()

	artefactMap, stats, err := stream.finish(t.Context(), budget, project, s.generateComponentInto(project, nil, nil))
	require.NoError(t, err)
	assert.Equal(t, 3, stats.Streamed)
	for _, hashedName := range []string{"page_a", "page_b", "page_c"} {
		assert.Equal(t, "package gen", artefactContent(t, artefactMap, hashedName))
	}
	assert.LessOrEqual(t, budget.Stats().PeakInUse, 1)
}

func TestEmissionStream_AbandonStopsAndLaterEventsAreDropped(t *testing.T) {
	t.Parallel()

	counter := &emissionCounter{}
	s := newTestService(func(s *generatorService) { s.codeEmitterFactory = counter.emitter() })
	project := streamTestProject("page_a")
	stream := newComponentEmissionStream(t.Context(), nil, 1, s.componentEmitter(nil, nil))

	stream.abandon()
	stream.abandon()
	stream.sink().Deliver(streamEvent(project, "page_a", 1))

	assert.Zero(t, counter.count("page_a"))
}

func TestGenerateProject_StreamsComponentsFromTheAnnotationSink(t *testing.T) {
	t.Parallel()

	counter := &emissionCounter{}
	project := streamTestProject("page_a", "page_b")
	for _, result := range project.ComponentResults {
		result.AnnotatedAST = &ast_domain.TemplateAST{}
	}
	var ready *annotator_dto.ProjectAnnotationResult
	s := newTestService(func(s *generatorService) {
		s.codeEmitterFactory = counter.emitter()
		s.coordinator = &mockCoordinator{
			LastResultOrBuildFunc: func(_ context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
				sink := request.AnnotatedComponentSink()
				sink.Deliver(streamEvent(project, "page_a", sink.Generation))
				sink.Deliver(streamEvent(project, "page_b", sink.Generation))
				return project, nil
			},
		}
	})

	staged, err := s.GenerateProject(t.Context(), nil,
		WithAnnotationReady(func(result *annotator_dto.ProjectAnnotationResult) { ready = result }))

	require.NoError(t, err)
	require.NotNil(t, staged.Manifest)
	assert.Len(t, staged.Artefacts, 3)
	assert.Same(t, project, ready)
	assert.Equal(t, 2, staged.StreamedComponents)
	assert.Zero(t, staged.ComponentsEmittedAtJoin)
	assert.Zero(t, staged.DroppedEmissions)
	assert.Equal(t, 1, counter.count("page_a"))
	assert.Equal(t, 1, counter.count("page_b"))
}

func TestComponentEmissionStream_TimesItsStagesWithItsClock(t *testing.T) {
	t.Parallel()

	s := newTestService()
	stream := newComponentEmissionStream(t.Context(), s.workBudget, 1, s.componentEmitter(nil, nil))
	defer stream.abandon()
	mockClock := clock.NewMockClock(time.Unix(0, 0))
	stream.clock = mockClock
	stream.started = mockClock.Now()

	mockClock.Advance(3 * time.Second)
	stream.markEmissionStart()
	mockClock.Advance(2 * time.Second)
	stream.markAnnotationFinished()

	stream.mu.Lock()
	stats := stream.stats
	stream.mu.Unlock()
	assert.Equal(t, 3*time.Second, stats.FirstEmissionStart)
	assert.Equal(t, 5*time.Second, stats.AnnotationFinished)
}

func releasedCopy(result *annotator_dto.AnnotationResult) *annotator_dto.AnnotationResult {
	released := *result
	released.AnnotatedAST = nil
	released.EditorScopes = nil
	released.TreeReleased = true
	return &released
}

func releasedStreamProject(identity uint64) (*annotator_dto.ProjectAnnotationResult, *annotator_dto.AnnotatedComponentEvent) {
	project := streamTestProject("page_a")
	full := project.ComponentResults["page_a"]
	full.AnnotatedAST = &ast_domain.TemplateAST{}
	full.Identity = identity
	event := streamEvent(project, "page_a", 9)
	project.ComponentResults["page_a"] = releasedCopy(full)
	return project, event
}

func loadArtefact(t *testing.T, s *generatorService, project *annotator_dto.ProjectAnnotationResult, event *annotator_dto.AnnotatedComponentEvent) (*EmittedComponent, componentEmissionStats) {
	t.Helper()
	stream := newComponentEmissionStream(t.Context(), nil, 9, s.componentEmitter(nil, nil))
	stream.sink().Deliver(event)
	artefactMap, stats, err := stream.finish(t.Context(), nil, project, s.generateComponentInto(project, nil, nil))
	require.NoError(t, err)
	value, ok := artefactMap.Load("/test/pages/page_a.pk")
	require.True(t, ok)
	artefact, isArtefact := value.(*EmittedComponent)
	require.True(t, isArtefact, "%v", value)
	return artefact, stats
}

func TestEmissionStream_UsesAStreamedEmissionWhoseTreeWasReleased(t *testing.T) {
	t.Parallel()

	counter := &emissionCounter{}
	s := newTestService(func(s *generatorService) { s.codeEmitterFactory = counter.emitter() })
	project, event := releasedStreamProject(42)

	artefact, stats := loadArtefact(t, s, project, event)

	assert.Equal(t, 1, stats.Streamed, "the released copy shares the annotation's identity")
	assert.Zero(t, stats.EmittedAtJoin)
	assert.Equal(t, 1, counter.count("page_a"))
	assert.Same(t, project.ComponentResults["page_a"], artefact.Result, "the artefact carries the final result, not the streamed tree")
}

func TestEmissionStream_DoesNotKeepAStreamedTree(t *testing.T) {
	t.Parallel()

	counter := &emissionCounter{}
	s := newTestService(func(s *generatorService) { s.codeEmitterFactory = counter.emitter() })
	project, event := releasedStreamProject(43)
	tree := weak.Make(event.Result.AnnotatedAST)

	artefact, stats := loadArtefact(t, s, project, event)
	event = nil
	runtime.GC()

	require.Equal(t, 1, stats.Streamed)
	require.NotNil(t, artefact)
	assert.Nil(t, event)
	assert.Nil(t, tree.Value(), "once emitted, the streamed tree is held by nothing the generation keeps")
}

func TestEmissionStream_RefusesToEmitAReleasedTreeAtTheJoin(t *testing.T) {
	t.Parallel()

	counter := &emissionCounter{}
	s := newTestService(func(s *generatorService) { s.codeEmitterFactory = counter.emitter() })
	project, _ := releasedStreamProject(44)
	stream := newComponentEmissionStream(t.Context(), nil, 9, s.componentEmitter(nil, nil))

	artefactMap, stats, err := stream.finish(t.Context(), nil, project, s.generateComponentInto(project, nil, nil))

	require.NoError(t, err)
	assert.Equal(t, 1, stats.EmittedAtJoin)
	assert.Zero(t, counter.count("page_a"), "a component without its tree is never emitted")
	value, ok := artefactMap.Load("/test/pages/page_a.pk")
	require.True(t, ok)
	emissionErr, isErr := value.(error)
	require.True(t, isErr, "%v", value)
	assert.ErrorIs(t, emissionErr, errReleasedTreeAtJoin)
}

func TestEmissionStream_MatchesAnUnidentifiedResultByPointer(t *testing.T) {
	t.Parallel()

	counter := &emissionCounter{}
	s := newTestService(func(s *generatorService) { s.codeEmitterFactory = counter.emitter() })
	project := streamTestProject("page_a")
	copied := *project.ComponentResults["page_a"]
	event := streamEvent(project, "page_a", 9)
	event.Result = &copied

	_, stats := loadArtefact(t, s, project, event)

	assert.Zero(t, stats.Streamed, "a copy without an identity is another annotation")
	assert.Equal(t, 1, stats.EmittedAtJoin)
}
