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
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/workbudget"
)

type countingEmitterFactory struct {
	emitErr     error
	diagnostics []*ast_domain.Diagnostic
	requests    []generator_dto.GenerateRequest
	emitters    atomic.Int64
	mu          sync.Mutex
}

func (f *countingEmitterFactory) NewEmitter() CodeEmitterPort {
	f.emitters.Add(1)
	return &mockCodeEmitter{EmitCodeFunc: func(_ context.Context, _ *annotator_dto.AnnotationResult, request generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
		if f.emitErr != nil {
			return nil, nil, f.emitErr
		}
		f.mu.Lock()
		f.requests = append(f.requests, request)
		f.mu.Unlock()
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

func newTestBuilder(t *testing.T, factory CodeEmitterFactoryPort) *ComponentArtefactBuilder {
	t.Helper()
	builder, err := NewComponentArtefactBuilder(factory, nil, &mockPKJSEmitter{}, nil, "/project", "example.org/site")
	require.NoError(t, err)
	return builder
}

func TestComponentArtefactBuilder_Build(t *testing.T) {
	t.Parallel()

	t.Run("rejects a result without a virtual module", func(t *testing.T) {
		t.Parallel()
		builder := newTestBuilder(t, &countingEmitterFactory{})

		_, _, err := builder.Build(t.Context(), &annotator_dto.ProjectAnnotationResult{}, generator_dto.PlaygroundPolicy())

		require.ErrorContains(t, err, "no virtual module")
	})

	t.Run("emits every annotated component with its own emitter", func(t *testing.T) {
		t.Parallel()
		factory := &countingEmitterFactory{}
		builder := newTestBuilder(t, factory)

		artefacts, _, err := builder.Build(t.Context(), builderTestResult([]string{"a", "b"}, "a", "b"), generator_dto.PlaygroundPolicy())

		require.NoError(t, err)
		assert.Len(t, artefacts, 2)
		assert.Equal(t, int64(2), factory.emitters.Load(), "no emitter is shared between components")
	})

	t.Run("carries each emitter's counters on its artefact", func(t *testing.T) {
		t.Parallel()
		stats := generator_dto.EmissionStats{ComponentsEmitted: 1, StaticAttributeSlices: 3, PrivateWalkerCalls: 2}
		factory := &mockCodeEmitterFactory{NewEmitterFunc: func() CodeEmitterPort {
			return &mockCodeEmitter{Stats: stats}
		}}
		builder := newTestBuilder(t, factory)

		artefacts, _, err := builder.Build(t.Context(), builderTestResult([]string{"a", "b"}, "a", "b"), generator_dto.PlaygroundPolicy())

		require.NoError(t, err)
		require.Len(t, artefacts, 2)
		assert.Equal(t, stats, artefacts[0].EmissionStats)
		assert.Equal(t, stats.Add(stats), SumEmissionStats(artefacts))
	})

	t.Run("counts the nodes the optimisation stage hoisted on each artefact", func(t *testing.T) {
		t.Parallel()
		project := builderTestResult([]string{"a"}, "a")
		static := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "p", GoAnnotations: &ast_domain.GoGeneratorAnnotation{IsStatic: true}}
		project.ComponentResults["a"].AnnotatedAST = &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{static}}
		builder := newTestBuilder(t, &mockCodeEmitterFactory{NewEmitterFunc: func() CodeEmitterPort {
			return &mockCodeEmitter{Stats: generator_dto.EmissionStats{ComponentsEmitted: 1}}
		}})

		artefacts, _, err := builder.Build(t.Context(), project, generator_dto.PlaygroundPolicy())

		require.NoError(t, err)
		require.Len(t, artefacts, 1)
		assert.Equal(t, generator_dto.EmissionStats{ComponentsEmitted: 1, StaticNodesHoisted: 1}, artefacts[0].EmissionStats)
	})

	t.Run("emits only the annotated components of a partial result", func(t *testing.T) {
		t.Parallel()
		factory := &countingEmitterFactory{}
		builder := newTestBuilder(t, factory)

		artefacts, _, err := builder.Build(t.Context(), builderTestResult([]string{"a", "b"}, "a"), generator_dto.PlaygroundPolicy())

		require.NoError(t, err)
		require.Len(t, artefacts, 1)
		assert.Equal(t, "a", artefacts[0].Component.HashedName)
	})

	t.Run("rejects an annotation result with no virtual component", func(t *testing.T) {
		t.Parallel()
		builder := newTestBuilder(t, &countingEmitterFactory{})

		artefacts, _, err := builder.Build(t.Context(), builderTestResult([]string{"a"}, "a", "orphan"), generator_dto.PlaygroundPolicy())

		require.ErrorIs(t, err, errIncompleteComponent)
		assert.ErrorContains(t, err, "orphan")
		assert.Nil(t, artefacts)
	})

	t.Run("rejects a policy not built by a named constructor", func(t *testing.T) {
		t.Parallel()
		builder := newTestBuilder(t, &countingEmitterFactory{})

		_, _, err := builder.Build(t.Context(), builderTestResult([]string{"a"}, "a"), generator_dto.EmissionPolicy{})

		require.ErrorIs(t, err, generator_dto.ErrNoEmissionPolicy)
	})

	t.Run("emits with the project virtual module without mutating the result", func(t *testing.T) {
		t.Parallel()
		builder := newTestBuilder(t, &countingEmitterFactory{})
		result := builderTestResult([]string{"a"}, "a")

		artefacts, _, err := builder.Build(t.Context(), result, generator_dto.PlaygroundPolicy())

		require.NoError(t, err)
		require.Len(t, artefacts, 1)
		assert.Same(t, result.VirtualModule, artefacts[0].Result.VirtualModule)
		assert.Nil(t, result.ComponentResults["a"].VirtualModule, "a cached build result is shared, so Build must not write to it")
	})

	t.Run("fails when an emitter fails", func(t *testing.T) {
		t.Parallel()
		builder := newTestBuilder(t, &countingEmitterFactory{emitErr: errors.New("emit failed")})

		artefacts, _, err := builder.Build(t.Context(), builderTestResult([]string{"a"}, "a"), generator_dto.PlaygroundPolicy())

		require.ErrorContains(t, err, "emit failed")
		assert.Nil(t, artefacts)
	})

	t.Run("returns diagnostics to the caller", func(t *testing.T) {
		t.Parallel()
		diagnostic := &ast_domain.Diagnostic{Severity: ast_domain.Warning, Message: "deprecated"}
		builder := newTestBuilder(t, &countingEmitterFactory{diagnostics: []*ast_domain.Diagnostic{diagnostic}})

		_, diagnostics, err := builder.Build(t.Context(), builderTestResult([]string{"a"}, "a"), generator_dto.PlaygroundPolicy())

		require.NoError(t, err)
		assert.Equal(t, []*ast_domain.Diagnostic{diagnostic}, diagnostics)
	})
}

func TestComponentArtefactBuilder_BuildComponentFillsTheArtefact(t *testing.T) {
	t.Parallel()

	builder := newTestBuilder(t, &countingEmitterFactory{})
	vc := builderTestComponent("a")
	annotationResult := &annotator_dto.AnnotationResult{ClientScript: "pk.onConnected(() => {});"}

	artefact, _, err := builder.buildComponent(t.Context(), vc, annotationResult, generator_dto.PlaygroundPolicy())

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
	builder := newTestBuilder(t, factory)

	artefacts, _, err := builder.Build(t.Context(), builderTestResult(hashes, hashes...), generator_dto.PlaygroundPolicy())

	require.NoError(t, err)
	names := make([]string, 0, len(artefacts))
	for _, artefact := range artefacts {
		names = append(names, artefact.Component.HashedName)
	}
	assert.Equal(t, []string{"alpha", "bravo", "charlie", "delta"}, names)
}

func TestComponentArtefactBuilder_BuildEmitsComponentsInParallelUnderTheBudget(t *testing.T) {
	t.Parallel()

	var started sync.WaitGroup
	started.Add(2)
	rendezvous := make(chan struct{})
	var rendezvousCloser sync.WaitGroup
	rendezvousCloser.Go(func() {
		started.Wait()
		close(rendezvous)
	})
	defer rendezvousCloser.Wait()
	factory := &mockCodeEmitterFactory{NewEmitterFunc: func() CodeEmitterPort {
		return &mockCodeEmitter{EmitCodeFunc: func(ctx context.Context, _ *annotator_dto.AnnotationResult, request generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
			started.Done()
			select {
			case <-rendezvous:
				return []byte("package " + request.PackageName), nil, nil
			case <-time.After(10 * time.Second):
				return nil, nil, errors.New("components were emitted one at a time")
			case <-ctx.Done():
				return nil, nil, context.Cause(ctx)
			}
		}}
	}}
	builder, err := NewComponentArtefactBuilder(factory, nil, &mockPKJSEmitter{}, workbudget.New(2, 0), "/project", "example.org/site")
	require.NoError(t, err)

	artefacts, _, err := builder.Build(t.Context(), builderTestResult([]string{"a", "b"}, "a", "b"), generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{}))

	require.NoError(t, err)
	assert.Len(t, artefacts, 2)
}

func TestComponentArtefactBuilder_BuildRejectsPrerenderingWithoutHoisting(t *testing.T) {
	t.Parallel()

	factory := &countingEmitterFactory{}
	policy := generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{Prerendering: midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial)})

	_, _, err := newTestBuilder(t, factory).Build(t.Context(), builderTestResult([]string{"a"}, "a"), policy)

	require.ErrorIs(t, err, midend_domain.ErrPassRequirement)
	assert.Empty(t, factory.requests, "nothing is emitted")
}

func TestComponentArtefactBuilder_BuildRejectsPrerenderingWithoutARenderer(t *testing.T) {
	t.Parallel()

	factory := &countingEmitterFactory{}
	policy := generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{StaticHoisting: midend_dto.AllKinds, Prerendering: midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial)})

	_, _, err := newTestBuilder(t, factory).Build(t.Context(), builderTestResult([]string{"a"}, "a"), policy)

	require.ErrorIs(t, err, midend_domain.ErrMissingStaticRenderer)
	assert.Empty(t, factory.requests, "nothing is emitted")
}

func TestComponentArtefactBuilder_BuildReportsTheFirstFailureInHashOrder(t *testing.T) {
	t.Parallel()

	hashes := []string{"delta", "alpha", "charlie", "bravo"}
	var emitted atomic.Int64
	factory := &mockCodeEmitterFactory{NewEmitterFunc: func() CodeEmitterPort {
		return &mockCodeEmitter{EmitCodeFunc: func(_ context.Context, _ *annotator_dto.AnnotationResult, request generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
			emitted.Add(1)
			if request.PackageName == "bravo" || request.PackageName == "delta" {
				return nil, nil, errors.New(request.PackageName + " failed")
			}
			return []byte("package " + request.PackageName), nil, nil
		}}
	}}
	builder, err := NewComponentArtefactBuilder(factory, nil, &mockPKJSEmitter{}, workbudget.New(4, 0), "/project", "example.org/site")
	require.NoError(t, err)

	for range 20 {
		artefacts, diagnostics, err := builder.Build(t.Context(), builderTestResult(hashes, hashes...), generator_dto.PlaygroundPolicy())

		require.ErrorContains(t, err, "component bravo")
		assert.Nil(t, artefacts)
		assert.Nil(t, diagnostics)
	}
	assert.Equal(t, int64(80), emitted.Load(), "a failure never cancels the other components")
}

func TestComponentArtefactBuilder_BuildFailsWithTheCauseOfACancelledContext(t *testing.T) {
	t.Parallel()

	cause := errors.New("rebuild superseded")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	builder := newTestBuilder(t, &countingEmitterFactory{})

	artefacts, _, err := builder.Build(ctx, builderTestResult([]string{"a", "b"}, "a", "b"), generator_dto.PlaygroundPolicy())

	require.ErrorIs(t, err, cause)
	assert.Nil(t, artefacts)
}

func TestComponentArtefactBuilder_BuildRejectsIncompleteComponents(t *testing.T) {
	t.Parallel()

	tests := []struct {
		breakResult func(result *annotator_dto.ProjectAnnotationResult)
		name        string
		want        string
	}{
		{
			name: "a virtual component without a source",
			breakResult: func(result *annotator_dto.ProjectAnnotationResult) {
				result.VirtualModule.ComponentsByHash["b"].Source = nil
			},
			want: "virtual component b",
		},
		{
			name:        "a nil virtual component",
			breakResult: func(result *annotator_dto.ProjectAnnotationResult) { result.VirtualModule.ComponentsByHash["b"] = nil },
			want:        "virtual component b",
		},
		{
			name:        "a nil annotation result",
			breakResult: func(result *annotator_dto.ProjectAnnotationResult) { result.ComponentResults["b"] = nil },
			want:        "annotation result b",
		},
		{
			name: "an annotation result without a virtual component",
			breakResult: func(result *annotator_dto.ProjectAnnotationResult) {
				result.ComponentResults["orphan"] = &annotator_dto.AnnotationResult{}
			},
			want: "annotation result orphan",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			result := builderTestResult([]string{"a", "b"}, "a", "b")
			tt.breakResult(result)
			factory := &countingEmitterFactory{}
			builder := newTestBuilder(t, factory)

			artefacts, _, err := builder.Build(t.Context(), result, generator_dto.PlaygroundPolicy())

			require.ErrorIs(t, err, errIncompleteComponent)
			assert.ErrorContains(t, err, tt.want)
			assert.Nil(t, artefacts)
			assert.Zero(t, factory.emitters.Load(), "an incomplete result is rejected before any component is emitted")
		})
	}
}

func TestComponentArtefactBuilder_BuildFailsAnEmissionCutShortByCancellation(t *testing.T) {
	t.Parallel()

	cause := errors.New("build superseded")
	ctx, cancel := context.WithCancelCause(t.Context())
	factory := &mockCodeEmitterFactory{NewEmitterFunc: func() CodeEmitterPort {
		return &mockCodeEmitter{EmitCodeFunc: func(context.Context, *annotator_dto.AnnotationResult, generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
			cancel(cause)
			cancelled := ast_domain.NewDiagnostic(ast_domain.Warning, "Code generation cancelled.", "", ast_domain.Location{}, "")
			return []byte("package truncated"), []*ast_domain.Diagnostic{cancelled}, nil
		}}
	}}
	builder := newTestBuilder(t, factory)

	artefacts, _, err := builder.Build(ctx, builderTestResult([]string{"a"}, "a"), generator_dto.PlaygroundPolicy())

	require.ErrorIs(t, err, cause)
	assert.Nil(t, artefacts)
}

func TestComponentArtefactBuilder_BuildStopsWhenTheContextEnds(t *testing.T) {
	t.Parallel()

	cause := errors.New("build superseded")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	builder := newTestBuilder(t, &countingEmitterFactory{})

	_, _, err := builder.Build(ctx, builderTestResult([]string{"a"}, "a"), generator_dto.PlaygroundPolicy())

	require.ErrorIs(t, err, cause)
}

func TestComponentArtefactBuilder_BuildComponentRefusesAnIncompleteComponent(t *testing.T) {
	t.Parallel()

	builder := newTestBuilder(t, &countingEmitterFactory{})

	_, _, err := builder.buildComponent(t.Context(), nil, &annotator_dto.AnnotationResult{}, generator_dto.PlaygroundPolicy())
	require.ErrorIs(t, err, errIncompleteComponent)
	_, _, err = builder.Build(t.Context(), nil, generator_dto.PlaygroundPolicy())
	require.ErrorIs(t, err, errNoVirtualModule)
}

type recordingPKJSEmitter struct {
	Error      error
	Result     string
	LastSource string
	LastPage   string
	LastModule string
	LastTarget generator_dto.ClientScriptTarget
	Calls      int
}

func (m *recordingPKJSEmitter) CompileJS(
	_ context.Context,
	source, pagePath string,
	target generator_dto.ClientScriptTarget,
	moduleName string,
) (CompiledScript, error) {
	m.Calls++
	m.LastSource = source
	m.LastPage = pagePath
	m.LastTarget = target
	m.LastModule = moduleName
	if m.Error != nil {
		return CompiledScript{}, m.Error
	}
	return CompiledScript{ID: m.Result, Code: []byte(source)}, nil
}

func TestComponentArtefactBuilder_CompileClientScript(t *testing.T) {
	t.Parallel()

	partialComponent := func(sourcePath, partialName string) *annotator_dto.VirtualComponent {
		return &annotator_dto.VirtualComponent{
			Source:      &annotator_dto.ParsedComponent{SourcePath: sourcePath},
			PartialName: partialName,
		}
	}

	tests := []struct {
		emitterError        error
		component           *annotator_dto.VirtualComponent
		name                string
		script              string
		emitterID           string
		wantID              string
		wantPage            string
		wantTarget          generator_dto.ClientScriptTarget
		wantCalls           int
		wantErrorDiagnostic bool
	}{
		{
			name:       "forwards derived inputs and returns artefact id",
			component:  partialComponent("/project/partials/demo.pk", "demo"),
			script:     "export const x = 1",
			emitterID:  "pk-js/partials/demo.js",
			wantID:     "pk-js/partials/demo.js",
			wantCalls:  1,
			wantPage:   "partials/demo",
			wantTarget: generator_dto.PartialScriptTarget("demo"),
		},
		{
			name:       "passes the partial name of a partial outside the default partials directory",
			component:  partialComponent("/project/components/layout.pk", "layout"),
			script:     "pk.onConnected(() => {})",
			emitterID:  "pk-js/components/layout.js",
			wantID:     "pk-js/components/layout.js",
			wantCalls:  1,
			wantPage:   "components/layout",
			wantTarget: generator_dto.PartialScriptTarget("layout"),
		},
		{
			name: "passes a page target for a page",
			component: &annotator_dto.VirtualComponent{
				Source: &annotator_dto.ParsedComponent{SourcePath: "/project/pages/home.pk"},
				IsPage: true,
			},
			script:     "pk.onConnected(() => {})",
			emitterID:  "pk-js/pages/home.js",
			wantID:     "pk-js/pages/home.js",
			wantCalls:  1,
			wantPage:   "pages/home",
			wantTarget: generator_dto.PageScriptTarget(),
		},
		{
			name:      "returns empty when ClientScript is absent",
			component: partialComponent("/project/partials/demo.pk", "demo"),
			script:    "",
			emitterID: "unused",
		},
		{
			name:      "skips a component with no known kind",
			component: partialComponent("/project/components/layout.pk", ""),
			script:    "pk.onConnected(() => {})",
			emitterID: "pk-js/components/layout.js",
		},
		{
			name:      "skips a missing component",
			component: nil,
			script:    "pk.onConnected(() => {})",
			emitterID: "pk-js/pages/home.js",
		},
		{
			name:      "skips a component without a source",
			component: &annotator_dto.VirtualComponent{IsPage: true},
			script:    "pk.onConnected(() => {})",
			emitterID: "pk-js/pages/home.js",
		},
		{
			name:                "reports a compile failure as an error diagnostic",
			component:           partialComponent("/project/partials/demo.pk", "demo"),
			script:              "broken",
			emitterError:        errors.New("transpile failed"),
			wantCalls:           1,
			wantPage:            "partials/demo",
			wantTarget:          generator_dto.PartialScriptTarget("demo"),
			wantErrorDiagnostic: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			emitter := &recordingPKJSEmitter{Result: tt.emitterID, Error: tt.emitterError}
			builder, err := NewComponentArtefactBuilder(&countingEmitterFactory{}, nil, emitter, nil, "/project", "example.com/mod")
			require.NoError(t, err)

			got, diagnostics, err := builder.compileClientScript(t.Context(), tt.component, &annotator_dto.AnnotationResult{ClientScript: tt.script})
			require.NoError(t, err)

			assert.Equal(t, tt.wantErrorDiagnostic, ast_domain.HasErrors(diagnostics))
			if tt.wantErrorDiagnostic {
				assert.Equal(t, "/project/partials/demo.pk", diagnostics[0].SourcePath)
				assert.Contains(t, diagnostics[0].Message, "transpile failed")
			}
			assert.Equal(t, tt.wantID, got.ID)
			assert.Equal(t, tt.wantCalls, emitter.Calls)
			if tt.wantCalls == 0 || tt.wantID == "" {
				return
			}
			assert.Equal(t, tt.script, string(got.Code))
			assert.Equal(t, tt.script, emitter.LastSource)
			assert.Equal(t, tt.wantPage, emitter.LastPage)
			assert.Equal(t, "example.com/mod", emitter.LastModule)
			assert.Equal(t, tt.wantTarget, emitter.LastTarget)
		})
	}
}

func TestNewComponentArtefactBuilder_RequiresItsPorts(t *testing.T) {
	t.Parallel()

	_, err := NewComponentArtefactBuilder(nil, nil, &recordingPKJSEmitter{}, nil, "/project", "example.com/mod")
	require.ErrorIs(t, err, errNoCodeEmitterFactory)

	_, err = NewComponentArtefactBuilder(&countingEmitterFactory{}, nil, nil, nil, "/project", "example.com/mod")
	require.ErrorIs(t, err, errNoPKJSEmitter)
}

func TestWitness_AnIncompleteComponentFailsEveryOrigin(t *testing.T) {
	builder := newTestBuilder(t, &countingEmitterFactory{})
	result := builderTestResult([]string{"a"}, "a", "orphan")

	_, _, err := builder.Build(t.Context(), result, generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{}))

	assert.Error(t, err, "production rejects an annotation result without a virtual component, so interpreted emission must too")
}

type resultRecordingEmitter struct {
	record func(compiled *midend_dto.CompileResult)
}

func (e *resultRecordingEmitter) EmitCode(_ context.Context, _ *annotator_dto.AnnotationResult, compiled *midend_dto.CompileResult, _ generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
	e.record(compiled)
	return []byte("package gen"), nil, nil
}

func (*resultRecordingEmitter) EmissionStats() generator_dto.EmissionStats {
	return generator_dto.EmissionStats{}
}

func TestComponentArtefactBuilder_TheOptimisedTemplateIsReleasedWhenEmissionReturns(t *testing.T) {
	var mutex sync.Mutex
	var emitted []weak.Pointer[midend_dto.CompileResult]
	factory := &mockCodeEmitterFactory{NewEmitterFunc: func() CodeEmitterPort {
		return &resultRecordingEmitter{record: func(compiled *midend_dto.CompileResult) {
			mutex.Lock()
			defer mutex.Unlock()
			emitted = append(emitted, weak.Make(compiled))
		}}
	}}
	project := builderTestResult([]string{"a", "b"}, "a", "b")
	for _, result := range project.ComponentResults {
		paragraph := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "p"}
		result.AnnotatedAST = &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{paragraph}}
	}

	artefacts, _, err := newTestBuilder(t, factory).Build(t.Context(), project, generator_dto.PlaygroundPolicy())

	require.NoError(t, err)
	require.Len(t, emitted, 2)
	runtime.GC()
	runtime.GC()
	for _, pointer := range emitted {
		assert.Nil(t, pointer.Value(), "nothing keeps a stage result once its component is emitted")
	}
	assert.Len(t, artefacts, 2)
}

func TestWithStageCounts_ReportsTheHTMLLowering(t *testing.T) {
	t.Parallel()

	compiled := &midend_dto.CompileResult{
		Stream: &midend_dto.StreamProgram{},
		Stats: midend_dto.LoweringStats{
			LoweredNodes: 5,
			HoleCount:    2,
			HoleNodes:    7,
		},
		Verdict: midend_dto.VerdictHTML,
	}

	stats := withStageCounts(t.Context(), generator_dto.EmissionStats{ComponentsEmitted: 1}, compiled)

	assert.Equal(t, generator_dto.EmissionStats{ComponentsEmitted: 1, HTMLIslands: 2, HTMLIslandNodes: 7, HTMLLoweredNodes: 5}, stats)
}

func TestWithStageCounts_CountsACachePolicyFallback(t *testing.T) {
	t.Parallel()

	compiled := &midend_dto.CompileResult{Verdict: midend_dto.VerdictTreeCachePolicy}

	stats := withStageCounts(t.Context(), generator_dto.EmissionStats{}, compiled)

	assert.Equal(t, 1, stats.HTMLCachePolicyFallbacks)
	assert.Zero(t, stats.HTMLIslands)
}

func TestWithStageCounts_LeavesTheTreeTargetUncounted(t *testing.T) {
	t.Parallel()

	stats := withStageCounts(t.Context(), generator_dto.EmissionStats{}, &midend_dto.CompileResult{})

	assert.Equal(t, generator_dto.EmissionStats{}, stats)
}
