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
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
)

type countingEmitterFactory struct {
	emitErr     error
	diagnostics []*ast_domain.Diagnostic
	requests    []generator_dto.GenerateRequest
	emitters    atomic.Int64
}

func (f *countingEmitterFactory) NewEmitter() CodeEmitterPort {
	f.emitters.Add(1)
	return &mockCodeEmitter{EmitCodeFunc: func(_ context.Context, _ *annotator_dto.AnnotationResult, request generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
		if f.emitErr != nil {
			return nil, nil, f.emitErr
		}
		f.requests = append(f.requests, request)
		return []byte("package " + request.PackageName), f.diagnostics, nil
	}}
}

func builderTestComponent(hash string) *annotator_dto.VirtualComponent {
	return &annotator_dto.VirtualComponent{
		HashedName:             hash,
		VirtualGoFilePath:      "/project/dist/" + hash + ".go",
		CanonicalGoPackagePath: "example.org/site/dist/" + hash,
		Source:                 &annotator_dto.ParsedComponent{SourcePath: "/project/pages/" + hash + ".pk"},
		IsPage:                 true,
	}
}

func builderTestResult(componentHashes []string, annotatedHashes ...string) *annotator_dto.ProjectAnnotationResult {
	components := make(map[string]*annotator_dto.VirtualComponent, len(componentHashes))
	for _, hash := range componentHashes {
		components[hash] = builderTestComponent(hash)
	}
	results := make(map[string]*annotator_dto.AnnotationResult, len(annotatedHashes))
	for _, hash := range annotatedHashes {
		results[hash] = &annotator_dto.AnnotationResult{}
	}
	return &annotator_dto.ProjectAnnotationResult{
		VirtualModule:    &annotator_dto.VirtualModule{ComponentsByHash: components},
		ComponentResults: results,
	}
}

func TestComponentArtefactBuilder_Build(t *testing.T) {
	t.Parallel()

	t.Run("rejects a result without a virtual module", func(t *testing.T) {
		t.Parallel()
		builder := NewComponentArtefactBuilder(&countingEmitterFactory{}, nil, "/project", "example.org/site", "")

		_, _, err := builder.Build(t.Context(), &annotator_dto.ProjectAnnotationResult{}, generator_dto.EmissionPolicy{})

		require.ErrorContains(t, err, "no virtual module")
	})

	t.Run("emits every annotated component with its own emitter", func(t *testing.T) {
		t.Parallel()
		factory := &countingEmitterFactory{}
		builder := NewComponentArtefactBuilder(factory, nil, "/project", "example.org/site", "")

		artefacts, _, err := builder.Build(t.Context(), builderTestResult([]string{"a", "b"}, "a", "b"), generator_dto.EmissionPolicy{})

		require.NoError(t, err)
		assert.Len(t, artefacts, 2)
		assert.Equal(t, int64(2), factory.emitters.Load(), "no emitter is shared between components")
	})

	t.Run("emits only the annotated components of a partial result", func(t *testing.T) {
		t.Parallel()
		factory := &countingEmitterFactory{}
		builder := NewComponentArtefactBuilder(factory, nil, "/project", "example.org/site", "")

		artefacts, _, err := builder.Build(t.Context(), builderTestResult([]string{"a", "b"}, "a"), generator_dto.EmissionPolicy{})

		require.NoError(t, err)
		require.Len(t, artefacts, 1)
		assert.Equal(t, "a", artefacts[0].Component.HashedName)
	})

	t.Run("skips an annotation result with no virtual component", func(t *testing.T) {
		t.Parallel()
		builder := NewComponentArtefactBuilder(&countingEmitterFactory{}, nil, "/project", "example.org/site", "")

		artefacts, _, err := builder.Build(t.Context(), builderTestResult([]string{"a"}, "a", "orphan"), generator_dto.EmissionPolicy{})

		require.NoError(t, err)
		assert.Len(t, artefacts, 1)
	})

	t.Run("emits with the project virtual module without mutating the result", func(t *testing.T) {
		t.Parallel()
		builder := NewComponentArtefactBuilder(&countingEmitterFactory{}, nil, "/project", "example.org/site", "")
		result := builderTestResult([]string{"a"}, "a")

		artefacts, _, err := builder.Build(t.Context(), result, generator_dto.EmissionPolicy{})

		require.NoError(t, err)
		require.Len(t, artefacts, 1)
		assert.Same(t, result.VirtualModule, artefacts[0].Result.VirtualModule)
		assert.Nil(t, result.ComponentResults["a"].VirtualModule, "a cached build result is shared, so Build must not write to it")
	})

	t.Run("fails when an emitter fails", func(t *testing.T) {
		t.Parallel()
		builder := NewComponentArtefactBuilder(&countingEmitterFactory{emitErr: errors.New("emit failed")}, nil, "/project", "example.org/site", "")

		artefacts, _, err := builder.Build(t.Context(), builderTestResult([]string{"a"}, "a"), generator_dto.EmissionPolicy{})

		require.ErrorContains(t, err, "emit failed")
		assert.Nil(t, artefacts)
	})

	t.Run("returns diagnostics to the caller", func(t *testing.T) {
		t.Parallel()
		diagnostic := &ast_domain.Diagnostic{Severity: ast_domain.Warning, Message: "deprecated"}
		builder := NewComponentArtefactBuilder(&countingEmitterFactory{diagnostics: []*ast_domain.Diagnostic{diagnostic}}, nil, "/project", "example.org/site", "")

		_, diagnostics, err := builder.Build(t.Context(), builderTestResult([]string{"a"}, "a"), generator_dto.EmissionPolicy{})

		require.NoError(t, err)
		assert.Equal(t, []*ast_domain.Diagnostic{diagnostic}, diagnostics)
	})
}

func TestComponentArtefactBuilder_BuildComponentFillsTheArtefact(t *testing.T) {
	t.Parallel()

	builder := NewComponentArtefactBuilder(&countingEmitterFactory{}, &mockPKJSEmitter{}, "/project", "example.org/site", "")
	vc := builderTestComponent("a")
	annotationResult := &annotator_dto.AnnotationResult{ClientScript: "pk.onConnected(() => {});"}

	artefact, _, err := builder.buildComponent(t.Context(), vc, annotationResult, generator_dto.EmissionPolicy{})

	require.NoError(t, err)
	assert.Equal(t, "package a", string(artefact.Content))
	assert.Equal(t, vc.VirtualGoFilePath, artefact.SuggestedPath)
	assert.Same(t, vc, artefact.Component)
	assert.Same(t, annotationResult, artefact.Result)
	assert.Equal(t, "pk-js/pages/a.js", artefact.JSArtefactID)
}

func TestComponentArtefactBuilder_BuildEmitsInAFixedOrder(t *testing.T) {
	t.Parallel()

	factory := &countingEmitterFactory{}
	hashes := []string{"delta", "alpha", "charlie", "bravo"}
	builder := NewComponentArtefactBuilder(factory, nil, "/project", "example.org/site", "")

	artefacts, _, err := builder.Build(t.Context(), builderTestResult(hashes, hashes...), generator_dto.EmissionPolicy{})

	require.NoError(t, err)
	names := make([]string, 0, len(artefacts))
	for _, artefact := range artefacts {
		names = append(names, artefact.Component.HashedName)
	}
	assert.Equal(t, []string{"alpha", "bravo", "charlie", "delta"}, names)
}

func TestComponentArtefactBuilder_BuildSkipsIncompleteComponents(t *testing.T) {
	t.Parallel()

	result := builderTestResult([]string{"whole", "sourceless"}, "whole", "sourceless", "orphan")
	result.VirtualModule.ComponentsByHash["sourceless"].Source = nil
	result.VirtualModule.ComponentsByHash["orphan"] = nil
	builder := NewComponentArtefactBuilder(&countingEmitterFactory{}, nil, "/project", "example.org/site", "")

	artefacts, _, err := builder.Build(t.Context(), result, generator_dto.EmissionPolicy{})

	require.NoError(t, err)
	require.Len(t, artefacts, 1, "an incomplete component is skipped rather than crashing emission")
	assert.Equal(t, "whole", artefacts[0].Component.HashedName)
}

func TestComponentArtefactBuilder_BuildStopsWhenTheContextEnds(t *testing.T) {
	t.Parallel()

	cause := errors.New("build superseded")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	builder := NewComponentArtefactBuilder(&countingEmitterFactory{}, nil, "/project", "example.org/site", "")

	_, _, err := builder.Build(ctx, builderTestResult([]string{"a"}, "a"), generator_dto.EmissionPolicy{})

	require.ErrorIs(t, err, cause)
}

func TestComponentArtefactBuilder_BuildComponentRefusesAnIncompleteComponent(t *testing.T) {
	t.Parallel()

	builder := NewComponentArtefactBuilder(&countingEmitterFactory{}, nil, "/project", "example.org/site", "")

	_, _, err := builder.buildComponent(t.Context(), nil, &annotator_dto.AnnotationResult{}, generator_dto.EmissionPolicy{})
	require.ErrorIs(t, err, errIncompleteComponent)
	_, _, err = builder.Build(t.Context(), nil, generator_dto.EmissionPolicy{})
	require.ErrorIs(t, err, errNoVirtualModule)
}
