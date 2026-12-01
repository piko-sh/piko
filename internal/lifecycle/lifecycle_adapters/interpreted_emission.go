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

package lifecycle_adapters

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// interpretedEmissionCacheSize bounds how many build results keep their emitted
	// artefacts.
	interpretedEmissionCacheSize = 4
)

// InterpretedEmission emits and caches component artefacts for interpreted builds.
//
// Concurrent requests for the same annotation result share an emission. Error diagnostics
// fail emission and warnings are logged.
type InterpretedEmission struct {
	// builder emits each component with a fresh emitter.
	builder *generator_domain.ComponentArtefactBuilder

	// cache stores emitted artefacts by annotation result under mu.
	cache map[*annotator_dto.ProjectAnnotationResult][]*generator_dto.GeneratedArtefact

	// inFlight tracks active emissions by annotation result under mu.
	inFlight map[*annotator_dto.ProjectAnnotationResult]*emissionCall

	// order records cached results in insertion order under mu.
	order []*annotator_dto.ProjectAnnotationResult

	// emissions counts emissions that ran (cache misses).
	emissions atomic.Int64

	// mu guards cache, order and inFlight.
	mu sync.Mutex

	// policy fixes the emission settings for the emitter's lifetime.
	policy generator_dto.EmissionPolicy
}

var (
	_ ArtefactEmitter = (*InterpretedEmission)(nil)
)

// NewInterpretedEmission creates the dev-i emitter.
//
// Takes builder (*generator_domain.ComponentArtefactBuilder) which emits components.
// Takes policy (generator_dto.EmissionPolicy) which shapes the emitted code.
//
// Returns *InterpretedEmission which emits build results.
func NewInterpretedEmission(builder *generator_domain.ComponentArtefactBuilder, policy generator_dto.EmissionPolicy) *InterpretedEmission {
	return &InterpretedEmission{
		builder:   builder,
		cache:     make(map[*annotator_dto.ProjectAnnotationResult][]*generator_dto.GeneratedArtefact),
		order:     nil,
		inFlight:  make(map[*annotator_dto.ProjectAnnotationResult]*emissionCall),
		policy:    policy,
		emissions: atomic.Int64{},
		mu:        sync.Mutex{},
	}
}

// emissionCall is one emission that concurrent callers for the same result share.
type emissionCall struct {
	// err holds the emission error once done closes.
	err error

	// done signals completion to waiters and is nil for a cache hit.
	done chan struct{}

	// artefacts holds the shared output, ready on a cache hit or after done closes.
	artefacts []*generator_dto.GeneratedArtefact
}

// Emit retrieves or emits the artefacts for an annotation result.
//
// Callers requesting the same result share the emission and its artefacts. Treat the
// returned slice and artefacts as read-only.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the build result.
//
// Returns []*generator_dto.GeneratedArtefact which holds the shared artefacts for the
// emitted components.
// Returns error when emission fails, reports error diagnostics or waiting for another
// caller is cancelled.
func (e *InterpretedEmission) Emit(ctx context.Context, result *annotator_dto.ProjectAnnotationResult) ([]*generator_dto.GeneratedArtefact, error) {
	call, leader := e.join(result)
	if !leader {
		select {
		case <-call.done:
			return call.artefacts, call.err
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for interpreted emission: %w", context.Cause(ctx))
		}
	}
	if call.done == nil {
		return call.artefacts, nil
	}

	call.artefacts, call.err = goroutine.SafeCall1(ctx, "interpreted-emission", func() ([]*generator_dto.GeneratedArtefact, error) {
		return e.emit(ctx, result)
	})
	e.finish(result, call)
	return call.artefacts, call.err
}

// join retrieves cached artefacts or selects a single caller to emit the result.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the build result.
//
// Returns *emissionCall which holds the artefacts directly (done is nil) on a cache hit.
// Returns bool which is true when the caller must run the emission or use the cached
// artefacts, false when it must wait on another caller's emission.
//
// Concurrency: Only one caller emits an uncached result. Other callers can wait on the
// same call.
func (e *InterpretedEmission) join(result *annotator_dto.ProjectAnnotationResult) (*emissionCall, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if artefacts, ok := e.cache[result]; ok {
		return &emissionCall{err: nil, done: nil, artefacts: artefacts}, true
	}
	if call, ok := e.inFlight[result]; ok {
		return call, false
	}
	call := &emissionCall{err: nil, done: make(chan struct{}), artefacts: nil}
	e.inFlight[result] = call
	return call, true
}

// emit runs the component builder over a result.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the build result.
//
// Returns []*generator_dto.GeneratedArtefact which holds the artefacts.
// Returns error when emission fails or reports error diagnostics.
func (e *InterpretedEmission) emit(ctx context.Context, result *annotator_dto.ProjectAnnotationResult) ([]*generator_dto.GeneratedArtefact, error) {
	artefacts, diagnostics, err := e.builder.Build(ctx, result, e.policy)
	e.emissions.Add(1)
	if err != nil {
		return nil, fmt.Errorf("emitting interpreted artefacts: %w", err)
	}
	if ast_domain.HasErrors(diagnostics) {
		return nil, annotator_domain.NewSemanticError(diagnostics)
	}
	if len(diagnostics) > 0 {
		_, l := logger_domain.From(ctx, log)
		l.Warn("Code emission reported warnings", logger_domain.Int("diag_count", len(diagnostics)))
	}
	return artefacts, nil
}

// finish publishes an emission to its waiters and caches a successful one, evicting the
// oldest entry when full.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the build result.
// Takes call (*emissionCall) which holds the outcome.
//
// Concurrency: Closing the call's channel makes the outcome visible to waiting callers.
func (e *InterpretedEmission) finish(result *annotator_dto.ProjectAnnotationResult, call *emissionCall) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.inFlight, result)
	close(call.done)
	if call.err != nil {
		return
	}
	if len(e.order) >= interpretedEmissionCacheSize {
		delete(e.cache, e.order[0])
		e.order = slices.Delete(e.order, 0, 1)
	}
	e.cache[result] = call.artefacts
	e.order = append(e.order, result)
}

// emissionCount returns how many emissions ran rather than being served from the cache.
//
// Returns int64 which is the count.
func (e *InterpretedEmission) emissionCount() int64 {
	return e.emissions.Load()
}
