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
	"maps"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/generator/generator_adapters/driven_code_emitter_go_stream"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

type diagnosticEmitter struct {
	diagnostics []*ast_domain.Diagnostic
}

func (e diagnosticEmitter) EmitCode(context.Context, *annotator_dto.AnnotationResult, *midend_dto.CompileResult, generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
	return []byte("package page\n"), e.diagnostics, nil
}

func (diagnosticEmitter) EmissionStats() generator_dto.EmissionStats {
	return generator_dto.EmissionStats{}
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

type sourceScriptEmitter struct{}

func (sourceScriptEmitter) CompileJS(_ context.Context, source, pagePath string, _ generator_dto.ClientScriptTarget, _ string) (generator_domain.CompiledScript, error) {
	if source == "" {
		return generator_domain.CompiledScript{}, nil
	}
	return generator_domain.CompiledScript{ID: "pk-js/" + pagePath + ".js", Code: []byte(source)}, nil
}

type recordingScriptStore struct {
	stamps      *generator_domain.ScriptGenerationStamps
	scripts     map[string]string
	generations []uint64
	mu          sync.Mutex
}

func newRecordingScriptStore() *recordingScriptStore {
	return &recordingScriptStore{stamps: generator_domain.NewScriptGenerationStamps(), scripts: map[string]string{}}
}

func (r *recordingScriptStore) StoreScripts(ctx context.Context, generation uint64, scripts []generator_domain.CompiledScript) error {
	r.mu.Lock()
	r.generations = append(r.generations, generation)
	r.mu.Unlock()
	return r.stamps.Store(ctx, generation, scripts, r, func(_ context.Context, script generator_domain.CompiledScript) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.scripts[script.ID] = string(script.Code)
		return nil
	})
}

func (r *recordingScriptStore) UnchangedScripts(_ context.Context, scripts []generator_domain.CompiledScript) (map[string]struct{}, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	unchanged := map[string]struct{}{}
	for _, script := range scripts {
		if code, found := r.scripts[script.ID]; found && code == string(script.Code) {
			unchanged[script.ID] = struct{}{}
		}
	}
	return unchanged, nil
}

func (r *recordingScriptStore) snapshot() (map[string]string, []uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.scripts), append([]uint64(nil), r.generations...)
}

func newEmissionTestBuilder(t *testing.T, factory generator_domain.CodeEmitterFactoryPort) *generator_domain.ComponentArtefactBuilder {
	t.Helper()
	builder, err := generator_domain.NewComponentArtefactBuilder(factory, nil, sourceScriptEmitter{}, nil, "/project", "example.org/site")
	require.NoError(t, err)
	return builder
}

func newTestEmission(t *testing.T, diagnostics ...*ast_domain.Diagnostic) *InterpretedEmission {
	t.Helper()
	builder := newEmissionTestBuilder(t, diagnosticEmitterFactory{diagnostics: diagnostics})
	return NewInterpretedEmission(builder, newRecordingScriptStore(), generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{}))
}

func build(seq uint64) coordinator_dto.BuildGeneration {
	return coordinator_dto.BuildGeneration{Seq: seq, Kind: coordinator_dto.RequestFull}
}

func newScriptedEmissionTestResult(script string) *annotator_dto.ProjectAnnotationResult {
	result := newEmissionTestResult()
	result.ComponentResults["page_hash"].ClientScript = script
	return result
}

func TestInterpretedEmission_StoresScriptsOnlyAfterASuccessfulEmission(t *testing.T) {
	t.Parallel()

	store := newRecordingScriptStore()
	failing := NewInterpretedEmission(newEmissionTestBuilder(t, diagnosticEmitterFactory{diagnostics: []*ast_domain.Diagnostic{{Severity: ast_domain.Error, Message: "bad"}}}),
		store, generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{}))

	_, err := failing.Emit(t.Context(), newScriptedEmissionTestResult("export const broken = 1;"), build(1))
	require.Error(t, err)
	scripts, generations := store.snapshot()
	assert.Empty(t, scripts, "a failed emission publishes no client script")
	assert.Empty(t, generations)

	succeeding := NewInterpretedEmission(newEmissionTestBuilder(t, diagnosticEmitterFactory{}), store, generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{}))
	artefacts, err := succeeding.Emit(t.Context(), newScriptedEmissionTestResult("export const ok = 1;"), build(1))
	require.NoError(t, err)
	require.Len(t, artefacts, 1)
	assert.Equal(t, "pk-js/pages/page.js", artefacts[0].JSArtefactID)
	scripts, generations = store.snapshot()
	assert.Equal(t, map[string]string{"pk-js/pages/page.js": "export const ok = 1;"}, scripts)
	assert.Equal(t, []uint64{1}, generations)
}

type scriptGatedEmitterFactory struct {
	gates map[string]chan struct{}
}

func (f scriptGatedEmitterFactory) NewEmitter() generator_domain.CodeEmitterPort {
	return scriptGatedEmitter(f)
}

type scriptGatedEmitter scriptGatedEmitterFactory

func (e scriptGatedEmitter) EmitCode(_ context.Context, annotation *annotator_dto.AnnotationResult, _ *midend_dto.CompileResult, _ generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
	if gate, ok := e.gates[annotation.ClientScript]; ok {
		<-gate
	}
	return []byte("package page\n"), nil, nil
}

func (scriptGatedEmitter) EmissionStats() generator_dto.EmissionStats {
	return generator_dto.EmissionStats{}
}

func TestInterpretedEmission_AnOlderEmissionFinishingLateNeverOverwritesANewerOne(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	factory := scriptGatedEmitterFactory{gates: map[string]chan struct{}{"older": release}}
	store := newRecordingScriptStore()
	emission := NewInterpretedEmission(newEmissionTestBuilder(t, factory), store, generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{}))

	var group sync.WaitGroup
	group.Go(func() {
		_, err := emission.Emit(t.Context(), newScriptedEmissionTestResult("older"), build(1))
		assert.NoError(t, err)
	})
	require.Eventually(t, func() bool { return emission.generations.Load() == 1 }, time.Second, time.Millisecond)
	_, err := emission.Emit(t.Context(), newScriptedEmissionTestResult("newer"), build(2))
	require.NoError(t, err)
	close(release)
	group.Wait()

	scripts, generations := store.snapshot()
	assert.Equal(t, "newer", scripts["pk-js/pages/page.js"], "the emission that started later keeps its script")
	assert.Equal(t, []uint64{2, 1}, generations)
}

func TestInterpretedEmission_ErrorDiagnosticsFailTheGeneration(t *testing.T) {
	t.Parallel()

	emission := newTestEmission(t, &ast_domain.Diagnostic{Severity: ast_domain.Error, Message: "bad"})

	_, err := emission.Emit(t.Context(), newEmissionTestResult(), build(1))

	var semanticErr *annotator_dto.SemanticError
	require.ErrorAs(t, err, &semanticErr, "an error diagnostic fails emission instead of producing an empty artefact")
}

func TestInterpretedEmission_WarningsDoNotFail(t *testing.T) {
	t.Parallel()

	emission := newTestEmission(t, &ast_domain.Diagnostic{Severity: ast_domain.Warning, Message: "careful"})

	artefacts, err := emission.Emit(t.Context(), newEmissionTestResult(), build(1))

	require.NoError(t, err)
	require.Len(t, artefacts, 1)
	assert.Equal(t, "package page\n", string(artefacts[0].Content))
}

func TestInterpretedEmission_SharesTheEmissionOfOneBuild(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		first         coordinator_dto.BuildGeneration
		second        coordinator_dto.BuildGeneration
		wantEmissions int64
	}{
		{name: "the same build is emitted once, even for a copied result", first: build(3), second: build(3), wantEmissions: 1},
		{name: "a newer build is emitted again", first: build(3), second: build(4), wantEmissions: 2},
		{name: "an unnumbered build is emitted every time", first: coordinator_dto.BuildGeneration{}, second: coordinator_dto.BuildGeneration{}, wantEmissions: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			emission := newTestEmission(t)

			first, err := emission.Emit(t.Context(), newEmissionTestResult(), tc.first)
			require.NoError(t, err)
			second, err := emission.Emit(t.Context(), newEmissionTestResult(), tc.second)
			require.NoError(t, err)

			assert.Equal(t, tc.wantEmissions, emission.emissionCount())
			if tc.wantEmissions == 1 {
				assert.Equal(t, first, second)
			}
		})
	}
}

func TestInterpretedBuild_EmissionErrorKeepsThePreviousGeneration(t *testing.T) {
	t.Parallel()
	const moduleName = "emission_error_module"
	orchestrator, projectRoot := newTestOrchestrator(t, moduleName, &fakePool{interpreter: &fakeInterpreter{compile: registeringCompile}}, nil)
	page := newTestArtefact(projectRoot, moduleName, "pages/a.pk", "package a\n")
	runner, err := orchestrator.BuildRunner(t.Context(), newProjectResult(page), build(1))
	require.NoError(t, err)
	manifestBefore := orchestrator.cachedManifest
	require.NotNil(t, manifestBefore)

	broken := newProjectResult(newTestArtefact(projectRoot, moduleName, "pages/a.pk", "package a // broken\n"))
	seedEmissionError(broken, annotator_dto.NewSemanticError([]*ast_domain.Diagnostic{{Severity: ast_domain.Error, Message: "bad"}}))

	for _, mark := range []func(context.Context, *annotator_dto.ProjectAnnotationResult, coordinator_dto.BuildGeneration) error{orchestrator.MarkDirty, orchestrator.MarkComponentsDirty} {
		var semanticErr *annotator_dto.SemanticError
		require.ErrorAs(t, mark(t.Context(), broken, build(2)), &semanticErr)
	}
	_, err = orchestrator.BuildRunner(t.Context(), broken, build(2))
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

func (e gatedEmitter) EmitCode(context.Context, *annotator_dto.AnnotationResult, *midend_dto.CompileResult, generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
	e.started <- struct{}{}
	<-e.release
	return []byte("package page\n"), nil, nil
}

func (gatedEmitter) EmissionStats() generator_dto.EmissionStats {
	return generator_dto.EmissionStats{}
}

func TestInterpretedEmission_ConcurrentCallsForOneResultShareAnEmission(t *testing.T) {
	t.Parallel()

	factory := gatedEmitterFactory{started: make(chan struct{}, 2), release: make(chan struct{})}
	emission := NewInterpretedEmission(newEmissionTestBuilder(t, factory), newRecordingScriptStore(), generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{}))
	result := newEmissionTestResult()

	var group sync.WaitGroup
	outcomes := make([][]*generator_domain.EmittedComponent, 2)
	group.Go(func() {
		artefacts, err := emission.Emit(t.Context(), result, build(1))
		assert.NoError(t, err)
		outcomes[0] = artefacts
	})
	<-factory.started
	group.Go(func() {
		artefacts, err := emission.Emit(t.Context(), result, build(1))
		assert.NoError(t, err)
		outcomes[1] = artefacts
	})
	require.Eventually(t, func() bool {
		emission.mu.Lock()
		defer emission.mu.Unlock()
		return emission.latest != nil
	}, time.Second, time.Millisecond)
	close(factory.release)
	group.Wait()

	assert.Equal(t, int64(1), emission.emissionCount(), "the second caller waits for the first emission")
	assert.Equal(t, outcomes[0], outcomes[1])
}

func TestInterpretedEmission_AWaiterGivesUpWithItsContext(t *testing.T) {
	t.Parallel()

	factory := gatedEmitterFactory{started: make(chan struct{}, 1), release: make(chan struct{})}
	emission := NewInterpretedEmission(newEmissionTestBuilder(t, factory), newRecordingScriptStore(), generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{}))
	result := newEmissionTestResult()

	var group sync.WaitGroup
	group.Go(func() {
		_, err := emission.Emit(t.Context(), result, build(1))
		assert.NoError(t, err)
	})
	<-factory.started
	cause := errors.New("request gone")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)

	_, err := emission.Emit(ctx, result, build(1))

	require.ErrorIs(t, err, cause)
	close(factory.release)
	group.Wait()
}

func TestInterpretedEmission_AFailedEmissionIsNotCached(t *testing.T) {
	t.Parallel()

	emission := newTestEmission(t, &ast_domain.Diagnostic{Severity: ast_domain.Error, Message: "bad"})
	result := newEmissionTestResult()

	_, firstErr := emission.Emit(t.Context(), result, build(1))
	_, secondErr := emission.Emit(t.Context(), result, build(1))

	require.Error(t, firstErr)
	require.Error(t, secondErr)
	assert.Equal(t, int64(2), emission.emissionCount(), "a failure is retried, not served from the cache")
}

func TestInterpretedEmission_ANewerBuildReleasesThePreviousOne(t *testing.T) {
	t.Parallel()

	emission := newTestEmission(t)
	released := make(chan struct{})
	previous := newEmissionTestResult()
	runtime.AddCleanup(previous.ComponentResults["page_hash"], func(done chan struct{}) { close(done) }, released)
	_, err := emission.Emit(t.Context(), previous, build(1))
	require.NoError(t, err)
	previous = nil

	_, err = emission.Emit(t.Context(), newEmissionTestResult(), build(2))
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		runtime.GC()
		select {
		case <-released:
			return true
		default:
			return false
		}
	}, 10*time.Second, 10*time.Millisecond, "the previous build's annotation and artefacts are collectable")
	assert.Nil(t, previous)
}

type staticCataloguePortForTest struct {
	snapshot *midend_dto.SVGCatalogueSnapshot
}

func (p staticCataloguePortForTest) Snapshot() *midend_dto.SVGCatalogueSnapshot { return p.snapshot }
func (p staticCataloguePortForTest) IsEnabled() bool                            { return p.snapshot != nil }

var (
	_ midend_domain.SVGCataloguePort = staticCataloguePortForTest{}
)

func TestInterpretedEmission_EmitsDynamicSVGCatalogueHelper(t *testing.T) {
	t.Parallel()

	snapshot := &midend_dto.SVGCatalogueSnapshot{
		DynamicDirectories: map[string]midend_dto.SVGDynamicDirectoryEntry{
			"icons/": {
				DirectoryPrefix: "icons/",
				HelperName:      "LookupSVG_icons",
				Entries: []midend_dto.SVGAssetEntry{
					{
						AssetID:      "icons/star.svg",
						EscapedID:    "icons-star",
						SymbolMarkup: `<symbol id="icons-star"><path d="M0 0"/></symbol>`,
						OpenTagAttrs: `viewBox="0 0 24 24"`,
						ViewBox:      "0 0 24 24",
						Valid:        true,
					},
				},
			},
		},
	}

	builder := newEmissionTestBuilder(t, diagnosticEmitterFactory{}).
		WithSVGCatalogue(staticCataloguePortForTest{snapshot: snapshot}).
		WithSVGCatalogueHelperEmitter(driven_code_emitter_go_stream.EmitSVGCatalogueHelper)
	emission := NewInterpretedEmission(
		builder,
		newRecordingScriptStore(),
		generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{}),
	)

	artefacts, supportFiles, err := emission.EmitWithSupportFiles(t.Context(), newEmissionTestResult(), build(1))
	require.NoError(t, err)
	require.Len(t, artefacts, 1)
	require.Len(t, supportFiles, 1)
	assert.Equal(t, "dist/svgcatalogue/svg_catalogue_gen.go", supportFiles[0].Path)
	assert.Contains(t, string(supportFiles[0].Content), "package svgcatalogue")
	assert.Contains(t, string(supportFiles[0].Content), "icons/star.svg")

	packages := supportFilesToPackages(supportFiles)
	require.Contains(t, packages, "dist/svgcatalogue")
	assert.Contains(t, packages["dist/svgcatalogue"]["svg_catalogue_gen.go"], "package svgcatalogue")
}
