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
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"golang.org/x/sync/syncmap"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/workbudget"
	"piko.sh/piko/wdk/clock"
)

var (
	// errEmissionAbandoned cancels streamed emission whose build did not reach the join.
	errEmissionAbandoned = errors.New("component emission abandoned before the join")

	// errEmissionJoined ends a stream's context once the join has taken every streamed
	// emission.
	errEmissionJoined = errors.New("component emission stream joined")

	// errReleasedTreeAtJoin reports a component left to emit at the join whose annotated
	// tree its build released, so it cannot be emitted.
	errReleasedTreeAtJoin = errors.New("component's annotated tree was released before its emission")
)

// componentEmissionStats counts how one project generation emitted its components. It is
// reported per generation and never kept globally.
type componentEmissionStats struct {
	// Streamed counts components whose emission during annotation was used.
	Streamed int

	// EmittedAtJoin counts components emitted after annotation finished.
	EmittedAtJoin int

	// Dropped counts streamed emissions not used because they were superseded.
	Dropped int

	// FirstEmissionStart is the time from the start of generation to the first component
	// emission starting, or zero when nothing was emitted.
	FirstEmissionStart time.Duration

	// AnnotationFinished is the time from the start of generation until the annotation
	// result was available.
	AnnotationFinished time.Duration
}

// streamedEmission is one component's emission started from an annotation event.
//
// It records which annotation it emitted, not the annotation itself, and its artefact
// carries no result until the join attaches the final one, so a streamed emission never
// holds the annotated tree its build may release once the event was delivered.
type streamedEmission struct {
	// annotation identifies the annotation the emission used.
	annotation annotationMatch

	// component is the virtual component the emission used.
	component *annotator_dto.VirtualComponent

	// artefact is the emitted artefact, nil when err is set.
	artefact *EmittedComponent

	// err is the emission error.
	err error

	// entryKey is the per-entry annotation key the event carried.
	entryKey string
}

// componentEmissionStream emits components as annotation finishes.
//
// The owner joins the stream before manifest generation or abandons it. A streamed result
// that no longer matches the final component is emitted again at the join.
//
// Concurrency: Workers may use the sink concurrently. Only the generation that created
// the stream may finish or abandon it.
type componentEmissionStream struct {
	// started is when generation started.
	started time.Time

	// clock times the stream's stages.
	clock clock.Clock

	// emit emits one component.
	emit func(ctx context.Context, vc *annotator_dto.VirtualComponent, result *annotator_dto.AnnotationResult, entryKey string) (*EmittedComponent, error)

	// cancel ends the stream's tasks with a cause.
	cancel context.CancelCauseFunc

	// group runs the streamed emissions.
	group *workbudget.Group

	// emissions maps hashed names to their latest streamed emission under mu.
	emissions map[string]*streamedEmission

	// wake signals the dispatcher that events were queued or the intake closed.
	wake chan struct{}

	// dispatched is closed when the dispatcher has started every queued event.
	dispatched chan struct{}

	// pending holds the queued events under mu.
	pending []*annotator_dto.AnnotatedComponentEvent

	// stats accumulates the counts under mu.
	stats componentEmissionStats

	// generation stamps the stream's sink. Events of another generation are dropped.
	generation uint64

	// abandonOnce makes abandon idempotent.
	abandonOnce sync.Once

	// mu guards pending, emissions, stats and closed.
	mu sync.Mutex

	// closed is set once no more events are accepted.
	closed bool
}

// newComponentEmissionStream starts a stream and its dispatcher.
//
// Takes budget (*workbudget.Budget) which supplies the emission slots, or nil to keep a
// GOMAXPROCS limit.
// Takes generation (uint64) which stamps the stream's sink.
// Takes emit (func(ctx context.Context, vc *annotator_dto.VirtualComponent, result
// *annotator_dto.AnnotationResult, entryKey string) (*EmittedComponent, error)) which
// emits one component and returns its artefact or error.
//
// Returns *componentEmissionStream which accepts events until finish or abandon.
//
// Concurrency: The dispatcher exits after the intake closes and all queued events have
// started.
func newComponentEmissionStream(
	ctx context.Context,
	budget *workbudget.Budget,
	generation uint64,
	emit func(ctx context.Context, vc *annotator_dto.VirtualComponent, result *annotator_dto.AnnotationResult, entryKey string) (*EmittedComponent, error),
) *componentEmissionStream {
	streamCtx, cancel := context.WithCancelCause(ctx)
	group, groupCtx := budget.NewGroup(streamCtx)
	streamClock := clock.RealClock()
	stream := &componentEmissionStream{
		started:     streamClock.Now(),
		clock:       streamClock,
		emit:        emit,
		cancel:      cancel,
		group:       group,
		emissions:   make(map[string]*streamedEmission),
		wake:        make(chan struct{}, 1),
		dispatched:  make(chan struct{}),
		pending:     nil,
		stats:       componentEmissionStats{},
		generation:  generation,
		abandonOnce: sync.Once{},
		mu:          sync.Mutex{},
		closed:      false,
	}
	go stream.dispatch(groupCtx)
	return stream
}

// sink returns the annotator sink that feeds the stream.
//
// Returns annotator_dto.AnnotatedComponentSink which queues each event.
func (s *componentEmissionStream) sink() annotator_dto.AnnotatedComponentSink {
	return annotator_dto.AnnotatedComponentSink{Deliver: s.deliver, FirstSourcePath: "", Generation: s.generation}
}

// deliver queues one event for emission.
//
// Events of another generation, events without a result and events arriving after the
// intake closed are dropped.
//
// Takes event (*annotator_dto.AnnotatedComponentEvent) which reports an annotated
// component.
//
// Concurrency: Annotation workers may call it concurrently without waiting for budget
// capacity.
func (s *componentEmissionStream) deliver(event *annotator_dto.AnnotatedComponentEvent) {
	if event == nil || event.Result == nil || event.Generation != s.generation {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.pending = append(s.pending, event)
	s.mu.Unlock()
	s.signal()
}

// signal wakes the dispatcher without blocking.
func (s *componentEmissionStream) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// dispatch starts a budgeted task under the group's context for each queued event until
// the intake closes.
func (s *componentEmissionStream) dispatch(ctx context.Context) {
	defer close(s.dispatched)
	for {
		batch, closed := s.takePending()
		for _, event := range batch {
			s.launch(ctx, event)
		}
		if len(batch) > 0 {
			continue
		}
		if closed {
			return
		}
		<-s.wake
	}
}

// takePending removes the queued events.
//
// Returns []*annotator_dto.AnnotatedComponentEvent which holds the queued events.
// Returns bool which is true once the intake has closed.
//
// Concurrency: The stream lock protects queued and completed emissions.
func (s *componentEmissionStream) takePending() ([]*annotator_dto.AnnotatedComponentEvent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	batch := s.pending
	s.pending = nil
	return batch, s.closed
}

// launch starts the emission of one event's component.
//
// Takes event (*annotator_dto.AnnotatedComponentEvent) which holds the component's
// annotation result.
//
// Concurrency: Emission runs in the worker group and publishes its result under the
// stream lock.
func (s *componentEmissionStream) launch(ctx context.Context, event *annotator_dto.AnnotatedComponentEvent) {
	vc := eventComponent(event)
	if vc == nil {
		return
	}
	s.group.Go(ctx, func(taskCtx context.Context) error {
		if taskCtx.Err() != nil {
			return context.Cause(taskCtx)
		}
		s.markEmissionStart()
		artefact, err := s.emit(taskCtx, vc, event.Result, event.EntryKey)
		if artefact != nil {
			artefact.Result = nil
		}
		emission := &streamedEmission{annotation: matchOf(event.Result), component: vc, artefact: artefact, err: err, entryKey: event.EntryKey}
		s.mu.Lock()
		s.emissions[event.HashedName] = emission
		s.mu.Unlock()
		return nil
	})
}

// eventComponent finds the virtual component an event's result belongs to.
//
// Takes event (*annotator_dto.AnnotatedComponentEvent) which reports the component.
//
// Returns *annotator_dto.VirtualComponent which is nil when the result carries no
// complete component. Such a component is emitted at the join.
func eventComponent(event *annotator_dto.AnnotatedComponentEvent) *annotator_dto.VirtualComponent {
	if event.Result.VirtualModule == nil {
		return nil
	}
	vc := event.Result.VirtualModule.ComponentsByHash[event.HashedName]
	if vc == nil || vc.Source == nil {
		return nil
	}
	return vc
}

// markEmissionStart records when the first component emission started.
//
// Concurrency: The stream lock protects the emission statistics.
func (s *componentEmissionStream) markEmissionStart() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stats.FirstEmissionStart == 0 {
		s.stats.FirstEmissionStart = max(s.clock.Now().Sub(s.started), time.Nanosecond)
	}
}

// markAnnotationFinished records when the annotation result became available.
//
// Concurrency: The stream lock protects the emission statistics.
func (s *componentEmissionStream) markAnnotationFinished() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats.AnnotationFinished = s.clock.Now().Sub(s.started)
}

// closeIntake stops accepting events and waits for the dispatcher to start the queued
// ones.
//
// Concurrency: The dispatcher drains queued events before this call returns.
func (s *componentEmissionStream) closeIntake() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.signal()
	<-s.dispatched
}

// abandon stops the stream without using its emissions. It is safe to call after finish.
func (s *componentEmissionStream) abandon() {
	s.abandonOnce.Do(func() {
		s.cancel(errEmissionAbandoned)
		s.closeIntake()
		_ = s.group.Wait()
	})
}

// finish joins streamed emissions and emits components missing from the final output.
//
// A streamed result must match the final component, annotation and entry key. If a
// component needs emission after its tree was released, its artefact records an error.
//
// Takes budget (*workbudget.Budget) which limits parallel emission at the join.
// Takes projectResult (*annotator_dto.ProjectAnnotationResult) which is the final result.
// Takes emitAtJoin (func(ctx context.Context, vc *annotator_dto.VirtualComponent,
// artefactMap *syncmap.Map)) which emits a missing component into the final map.
//
// Returns *syncmap.Map which holds each component's artefact or error by source path.
// Returns componentEmissionStats which counts the work.
// Returns error when the context ends before every component is emitted.
func (s *componentEmissionStream) finish(
	ctx context.Context,
	budget *workbudget.Budget,
	projectResult *annotator_dto.ProjectAnnotationResult,
	emitAtJoin func(ctx context.Context, vc *annotator_dto.VirtualComponent, artefactMap *syncmap.Map),
) (*syncmap.Map, componentEmissionStats, error) {
	ctx, l := logger_domain.From(ctx, log)
	var streamErr error
	s.abandonOnce.Do(func() {
		s.closeIntake()
		streamErr = s.group.Wait()
		s.cancel(errEmissionJoined)
	})
	if streamErr != nil {
		return nil, s.snapshot(), fmt.Errorf("processing components in parallel: %w", streamErr)
	}

	var artefactMap syncmap.Map
	var atJoin []*annotator_dto.VirtualComponent
	for _, hashedName := range slices.Sorted(maps.Keys(projectResult.VirtualModule.ComponentsByHash)) {
		vc := projectResult.VirtualModule.ComponentsByHash[hashedName]
		result := projectResult.ComponentResults[hashedName]
		if emission := s.usableEmission(hashedName, vc, result, projectResult.EntryKeys[hashedName]); emission != nil {
			if emission.artefact != nil {
				emission.artefact.Result = result
			}
			storeEmission(&artefactMap, vc.Source.SourcePath, emission.artefact, emission.err)
			continue
		}
		s.countJoinEmission()
		atJoin = append(atJoin, vc)
	}
	err := runComponentTasks(ctx, budget, len(atJoin), func(taskCtx context.Context, index int) {
		s.markEmissionStart()
		emitAtJoin(taskCtx, atJoin[index], &artefactMap)
	})
	if err != nil {
		return nil, s.snapshot(), fmt.Errorf("processing components in parallel: %w", err)
	}
	s.countDropped()

	stats := s.snapshot()
	l.Internal(ctx, "Component emission joined",
		logger_domain.Int("streamed", stats.Streamed),
		logger_domain.Int("emitted_at_join", stats.EmittedAtJoin),
		logger_domain.Int("dropped", stats.Dropped),
		logger_domain.Duration("first_emission_start", stats.FirstEmissionStart),
		logger_domain.Duration("annotation_finished", stats.AnnotationFinished))
	return &artefactMap, stats, nil
}

// usableEmission returns the streamed emission of a component when it used the final
// annotation (the same annotation, or a copy of it such as the one left when its tree is
// released), virtual component (by hashed name) and entry key, and marks it used.
//
// Takes hashedName (string) which names the component.
// Takes vc (*annotator_dto.VirtualComponent) which is the final virtual component.
// Takes result (*annotator_dto.AnnotationResult) which is the final annotation, or nil.
// Takes entryKey (string) which is the final per-entry annotation key, or empty.
//
// Returns *streamedEmission which is nil when the component must be emitted at the join.
//
// Concurrency: The stream lock protects queued and completed emissions.
func (s *componentEmissionStream) usableEmission(
	hashedName string,
	vc *annotator_dto.VirtualComponent,
	result *annotator_dto.AnnotationResult,
	entryKey string,
) *streamedEmission {
	s.mu.Lock()
	defer s.mu.Unlock()
	emission, ok := s.emissions[hashedName]
	if !ok || vc == nil || vc.Source == nil || emission.component == nil || emission.component.HashedName != vc.HashedName ||
		!emission.annotation.matches(result) || emission.entryKey != entryKey {
		return nil
	}
	delete(s.emissions, hashedName)
	s.stats.Streamed++
	return emission
}

// countJoinEmission counts one component emitted at the join.
//
// Concurrency: The stream lock protects the emission statistics.
func (s *componentEmissionStream) countJoinEmission() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats.EmittedAtJoin++
}

// countDropped counts the streamed emissions left unused.
//
// Concurrency: The stream lock protects the emission statistics.
func (s *componentEmissionStream) countDropped() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats.Dropped += len(s.emissions)
	clear(s.emissions)
}

// snapshot returns the counts so far.
//
// Returns componentEmissionStats which is a copy of the counts.
//
// Concurrency: The stream lock protects the emission statistics.
func (s *componentEmissionStream) snapshot() componentEmissionStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// storeEmission stores a component's artefact, or its error, under its source path.
//
// Takes artefactMap (*syncmap.Map) which holds the outcomes by source path.
// Takes sourcePath (string) which is the component's source path.
// Takes artefact (*EmittedComponent) which is the emitted artefact.
// Takes err (error) which is the emission error. It takes precedence when set.
func storeEmission(artefactMap *syncmap.Map, sourcePath string, artefact *EmittedComponent, err error) {
	if err != nil {
		artefactMap.Store(sourcePath, err)
		return
	}
	artefactMap.Store(sourcePath, artefact)
}

// annotationMatch identifies a streamed annotation by its identity, falling back to the
// result itself when no identity is available.
type annotationMatch struct {
	// unidentified is the result itself when it carries no identity, else nil.
	unidentified *annotator_dto.AnnotationResult

	// identity is the annotation's identity, or zero when it carries none.
	identity uint64
}

// matchOf records how to recognise an annotation.
//
// Takes result (*annotator_dto.AnnotationResult) which is the annotation emitted.
//
// Returns annotationMatch which holds its identity, or the result when it has none.
func matchOf(result *annotator_dto.AnnotationResult) annotationMatch {
	if result != nil && result.Identity != 0 {
		return annotationMatch{unidentified: nil, identity: result.Identity}
	}
	return annotationMatch{unidentified: result, identity: 0}
}

// matches reports whether a final result is the annotation recorded.
//
// Takes result (*annotator_dto.AnnotationResult) which is the final result, or nil.
//
// Returns bool which is true for the same annotation or a copy of it.
func (m annotationMatch) matches(result *annotator_dto.AnnotationResult) bool {
	if result == nil {
		return false
	}
	if m.identity != 0 {
		return result.Identity == m.identity
	}
	return m.unidentified == result
}
