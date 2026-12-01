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
	"sync"
	"sync/atomic"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/wdk/goroutine"
)

// InterpretedEmission emits components for interpreted builds and retains the newest
// numbered build for reuse.
//
// Callers share that build's in-flight or successful emission. Unnumbered and superseded
// builds run separately. Warnings are reported, and an error prevents script storage.
// Successful emissions store scripts in start order per script ID, so an older emission
// finishing late cannot overwrite newer code.
type InterpretedEmission struct {
	// builder emits each component with a fresh emitter.
	builder *generator_domain.ComponentArtefactBuilder

	// scripts stores the client scripts of each successful emission.
	scripts generator_domain.PKScriptStorePort

	// latest holds the newest numbered emission in progress or available for reuse.
	latest *emissionCall

	// emissions counts emissions that ran rather than being shared.
	emissions atomic.Int64

	// generations assigns script version numbers in emission start order.
	generations atomic.Uint64

	// mu guards latest.
	mu sync.Mutex

	// policy fixes the emission settings for the emitter's lifetime.
	policy generator_dto.EmissionPolicy
}

var (
	_ ArtefactEmitter = (*InterpretedEmission)(nil)
)

// NewInterpretedEmission creates an emitter for interpreted builds.
//
// Takes builder (*generator_domain.ComponentArtefactBuilder) which emits components.
// Takes scripts (generator_domain.PKScriptStorePort) which stores the client scripts of
// each successful emission.
// Takes policy (generator_dto.EmissionPolicy) which shapes the emitted code.
//
// Returns *InterpretedEmission which emits build results.
func NewInterpretedEmission(
	builder *generator_domain.ComponentArtefactBuilder,
	scripts generator_domain.PKScriptStorePort,
	policy generator_dto.EmissionPolicy,
) *InterpretedEmission {
	return &InterpretedEmission{
		builder:     builder,
		scripts:     scripts,
		latest:      nil,
		emissions:   atomic.Int64{},
		generations: atomic.Uint64{},
		mu:          sync.Mutex{},
		policy:      policy,
	}
}

// emissionCall is one build's emission, shared by every caller for that build.
type emissionCall struct {
	// err holds the emission error once done closes.
	err error

	// done closes when the emission finishes.
	done chan struct{}

	// artefacts holds the shared output once done closes.
	artefacts []*generator_domain.EmittedComponent

	// generation identifies the build.
	generation coordinator_dto.BuildGeneration
}

// Emit builds the component artefacts or shares the latest emission for the same
// generation.
//
// Callers must treat the returned slice and its artefacts as read-only.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the build result.
// Takes generation (coordinator_dto.BuildGeneration) which identifies the build. A zero
// generation always starts a new emission.
//
// Returns []*generator_domain.EmittedComponent which holds the shared artefacts for the
// emitted components.
// Returns error when emission fails, reports error diagnostics or waiting for another
// caller is cancelled.
func (e *InterpretedEmission) Emit(
	ctx context.Context,
	result *annotator_dto.ProjectAnnotationResult,
	generation coordinator_dto.BuildGeneration,
) ([]*generator_domain.EmittedComponent, error) {
	call, leader := e.join(generation)
	if !leader {
		select {
		case <-call.done:
			return call.artefacts, call.err
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for interpreted emission: %w", context.Cause(ctx))
		}
	}
	call.artefacts, call.err = goroutine.SafeCall1(ctx, "interpreted-emission", func() ([]*generator_domain.EmittedComponent, error) {
		return e.emit(ctx, result)
	})
	e.finish(call)
	return call.artefacts, call.err
}

// join reuses the latest emission for the requested generation or starts a separate call.
//
// Takes generation (coordinator_dto.BuildGeneration) which identifies the build.
//
// Returns *emissionCall which is the build's emission.
// Returns bool which is true when the caller must run the emission, false when it shares
// one already running or finished.
//
// Concurrency: Concurrent calls share only the currently retained generation. Older and
// unnumbered builds are emitted independently.
func (e *InterpretedEmission) join(generation coordinator_dto.BuildGeneration) (*emissionCall, bool) {
	call := &emissionCall{err: nil, done: make(chan struct{}), artefacts: nil, generation: generation}
	if generation.IsZero() {
		return call, true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.latest != nil && e.latest.generation == generation {
		return e.latest, false
	}
	if e.latest == nil || !e.latest.generation.NewerThan(generation) {
		e.latest = call
	}
	return call, true
}

// emit runs the component builder over a result and, once it succeeds, stores the
// emission's client scripts.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the build result.
//
// Returns []*generator_domain.EmittedComponent which holds the artefacts.
// Returns error when building fails, diagnostics contain errors, or storing client
// scripts fails.
func (e *InterpretedEmission) emit(ctx context.Context, result *annotator_dto.ProjectAnnotationResult) ([]*generator_domain.EmittedComponent, error) {
	generation := e.generations.Add(1)
	artefacts, diagnostics, err := e.builder.Build(ctx, result, e.policy)
	e.emissions.Add(1)
	if err != nil {
		return nil, fmt.Errorf("emitting interpreted artefacts: %w", err)
	}
	if err := generator_domain.CheckEmissionDiagnostics(ctx, "", diagnostics); err != nil {
		return nil, err
	}
	if err := e.scripts.StoreScripts(ctx, generation, emittedScripts(artefacts)); err != nil {
		return nil, fmt.Errorf("storing interpreted client scripts: %w", err)
	}
	return artefacts, nil
}

// emittedScripts collects the compiled client scripts carried by emitted artefacts.
//
// Takes artefacts ([]*generator_domain.EmittedComponent) which are the emitted artefacts.
//
// Returns []generator_domain.CompiledScript which lists each artefact's script.
func emittedScripts(artefacts []*generator_domain.EmittedComponent) []generator_domain.CompiledScript {
	scripts := make([]generator_domain.CompiledScript, 0, len(artefacts))
	for _, artefact := range artefacts {
		if artefact.JSArtefactID == "" {
			continue
		}
		scripts = append(scripts, generator_domain.CompiledScript{ID: artefact.JSArtefactID, Code: artefact.JSCode})
	}
	return scripts
}

// finish releases waiting callers and discards a failed emission so it can be retried.
//
// Takes call (*emissionCall) which holds the outcome.
//
// Concurrency: Closing the call's channel makes the outcome visible to waiting callers.
func (e *InterpretedEmission) finish(call *emissionCall) {
	e.mu.Lock()
	defer e.mu.Unlock()
	close(call.done)
	if call.err != nil && e.latest == call {
		e.latest = nil
	}
}

// emissionCount returns how many emissions ran rather than being shared.
//
// Returns int64 which is the count.
func (e *InterpretedEmission) emissionCount() int64 {
	return e.emissions.Load()
}
