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
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
)

type diagnosticEmitter struct {
	diagnostics []*ast_domain.Diagnostic
}

func (e diagnosticEmitter) EmitCode(context.Context, *annotator_dto.AnnotationResult, generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
	return []byte("package page\n"), e.diagnostics, nil
}

type diagnosticEmitterFactory struct {
	diagnostics []*ast_domain.Diagnostic
}

func (f diagnosticEmitterFactory) NewEmitter() generator_domain.CodeEmitterPort {
	return diagnosticEmitter(f)
}

func newEmissionTestResult() *annotator_dto.ProjectAnnotationResult {
	component := &annotator_dto.VirtualComponent{
		HashedName:        "page_hash",
		VirtualGoFilePath: "/project/dist/pages/page/generated.go",
		Source:            &annotator_dto.ParsedComponent{SourcePath: "/project/pages/page.pk"},
		IsPage:            true,
	}
	return &annotator_dto.ProjectAnnotationResult{
		VirtualModule:    &annotator_dto.VirtualModule{ComponentsByHash: map[string]*annotator_dto.VirtualComponent{"page_hash": component}},
		ComponentResults: map[string]*annotator_dto.AnnotationResult{"page_hash": {}},
	}
}

func newTestEmission(diagnostics ...*ast_domain.Diagnostic) *InterpretedEmission {
	builder := generator_domain.NewComponentArtefactBuilder(diagnosticEmitterFactory{diagnostics: diagnostics}, nil, "/project", "example.org/site", "")
	return NewInterpretedEmission(builder, generator_dto.EmissionPolicy{})
}

func TestInterpretedEmission_ErrorDiagnosticsFailTheGeneration(t *testing.T) {
	t.Parallel()

	emission := newTestEmission(&ast_domain.Diagnostic{Severity: ast_domain.Error, Message: "bad"})

	_, err := emission.Emit(t.Context(), newEmissionTestResult())

	var semanticErr *annotator_domain.SemanticError
	require.ErrorAs(t, err, &semanticErr, "an error diagnostic fails emission instead of producing an empty artefact")
}

func TestInterpretedEmission_WarningsDoNotFail(t *testing.T) {
	t.Parallel()

	emission := newTestEmission(&ast_domain.Diagnostic{Severity: ast_domain.Warning, Message: "careful"})

	artefacts, err := emission.Emit(t.Context(), newEmissionTestResult())

	require.NoError(t, err)
	require.Len(t, artefacts, 1)
	assert.Equal(t, "package page\n", string(artefacts[0].Content))
}

func TestInterpretedEmission_ReusesAnEmittedResult(t *testing.T) {
	t.Parallel()

	emission := newTestEmission()
	result := newEmissionTestResult()

	first, err := emission.Emit(t.Context(), result)
	require.NoError(t, err)
	second, err := emission.Emit(t.Context(), result)
	require.NoError(t, err)

	assert.Equal(t, first, second)
	assert.Equal(t, int64(1), emission.emissionCount(), "a Tier-2 hit returns the same result, so emission runs once")

	_, err = emission.Emit(t.Context(), newEmissionTestResult())
	require.NoError(t, err)
	assert.Equal(t, int64(2), emission.emissionCount(), "a different result is emitted")
}

func TestInterpretedBuild_EmissionErrorKeepsThePreviousGeneration(t *testing.T) {
	t.Parallel()
	const moduleName = "emission_error_module"
	orchestrator, projectRoot := newTestOrchestrator(t, moduleName, &fakePool{interpreter: &fakeInterpreter{compile: registeringCompile}}, nil)
	page := newTestArtefact(projectRoot, moduleName, "pages/a.pk", "package a\n")
	runner, err := orchestrator.BuildRunner(t.Context(), newProjectResult(page))
	require.NoError(t, err)
	manifestBefore := orchestrator.cachedManifest
	require.NotNil(t, manifestBefore)

	broken := newProjectResult(newTestArtefact(projectRoot, moduleName, "pages/a.pk", "package a // broken\n"))
	seedEmissionError(broken, annotator_domain.NewSemanticError([]*ast_domain.Diagnostic{{Severity: ast_domain.Error, Message: "bad"}}))

	for _, mark := range []func(context.Context, *annotator_dto.ProjectAnnotationResult) error{orchestrator.MarkDirty, orchestrator.MarkComponentsDirty} {
		var semanticErr *annotator_domain.SemanticError
		require.ErrorAs(t, mark(t.Context(), broken), &semanticErr)
	}
	_, err = orchestrator.BuildRunner(t.Context(), broken)
	require.Error(t, err)

	assert.Empty(t, orchestrator.dirtyCodeCache, "no broken code is staged")
	assert.Same(t, manifestBefore, orchestrator.cachedManifest, "the installed generation keeps serving")
	assert.Same(t, page, orchestrator.artefactByPackagePath[page.Component.CanonicalGoPackagePath])
	assert.NotNil(t, runner)
}

type gatedEmitterFactory struct {
	started chan struct{}
	release chan struct{}
}

func (f gatedEmitterFactory) NewEmitter() generator_domain.CodeEmitterPort {
	return gatedEmitter(f)
}

type gatedEmitter gatedEmitterFactory

func (e gatedEmitter) EmitCode(context.Context, *annotator_dto.AnnotationResult, generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
	e.started <- struct{}{}
	<-e.release
	return []byte("package page\n"), nil, nil
}

func TestInterpretedEmission_ConcurrentCallsForOneResultShareAnEmission(t *testing.T) {
	t.Parallel()

	factory := gatedEmitterFactory{started: make(chan struct{}, 2), release: make(chan struct{})}
	emission := NewInterpretedEmission(generator_domain.NewComponentArtefactBuilder(factory, nil, "/project", "example.org/site", ""), generator_dto.EmissionPolicy{})
	result := newEmissionTestResult()

	var group sync.WaitGroup
	outcomes := make([][]*generator_dto.GeneratedArtefact, 2)
	group.Go(func() {
		artefacts, err := emission.Emit(t.Context(), result)
		assert.NoError(t, err)
		outcomes[0] = artefacts
	})
	<-factory.started
	group.Go(func() {
		artefacts, err := emission.Emit(t.Context(), result)
		assert.NoError(t, err)
		outcomes[1] = artefacts
	})
	require.Eventually(t, func() bool {
		emission.mu.Lock()
		defer emission.mu.Unlock()
		return len(emission.inFlight) == 1
	}, time.Second, time.Millisecond)
	close(factory.release)
	group.Wait()

	assert.Equal(t, int64(1), emission.emissionCount(), "the second caller waits for the first emission")
	assert.Equal(t, outcomes[0], outcomes[1])
}

func TestInterpretedEmission_AWaiterGivesUpWithItsContext(t *testing.T) {
	t.Parallel()

	factory := gatedEmitterFactory{started: make(chan struct{}, 1), release: make(chan struct{})}
	emission := NewInterpretedEmission(generator_domain.NewComponentArtefactBuilder(factory, nil, "/project", "example.org/site", ""), generator_dto.EmissionPolicy{})
	result := newEmissionTestResult()

	var group sync.WaitGroup
	group.Go(func() {
		_, err := emission.Emit(t.Context(), result)
		assert.NoError(t, err)
	})
	<-factory.started
	cause := errors.New("request gone")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)

	_, err := emission.Emit(ctx, result)

	require.ErrorIs(t, err, cause)
	close(factory.release)
	group.Wait()
}

func TestInterpretedEmission_AFailedEmissionIsNotCached(t *testing.T) {
	t.Parallel()

	emission := newTestEmission(&ast_domain.Diagnostic{Severity: ast_domain.Error, Message: "bad"})
	result := newEmissionTestResult()

	_, firstErr := emission.Emit(t.Context(), result)
	_, secondErr := emission.Emit(t.Context(), result)

	require.Error(t, firstErr)
	require.Error(t, secondErr)
	assert.Equal(t, int64(2), emission.emissionCount(), "a failure is retried, not served from the cache")
}

func TestInterpretedEmission_KeepsAtMostItsBoundOfResults(t *testing.T) {
	t.Parallel()

	emission := newTestEmission()
	first := newEmissionTestResult()
	_, err := emission.Emit(t.Context(), first)
	require.NoError(t, err)
	for range interpretedEmissionCacheSize {
		_, err := emission.Emit(t.Context(), newEmissionTestResult())
		require.NoError(t, err)
	}

	assert.Len(t, emission.order, interpretedEmissionCacheSize)
	assert.Len(t, emission.cache, interpretedEmissionCacheSize)
	_, err = emission.Emit(t.Context(), first)
	require.NoError(t, err)
	assert.Equal(t, int64(interpretedEmissionCacheSize+2), emission.emissionCount(), "the oldest result was evicted and is emitted again")
}
