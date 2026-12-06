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

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_domain/optimisation"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/workbudget"
)

var (
	// errNoVirtualModule reports that the build supplied no virtual module for emission.
	errNoVirtualModule = errors.New("build result has no virtual module")

	// errIncompleteComponent reports a component without a source or annotation.
	errIncompleteComponent = errors.New("component has no source or annotation result")

	// errNoCodeEmitterFactory reports a builder constructed without a code emitter factory.
	errNoCodeEmitterFactory = errors.New("component artefact builder needs a code emitter factory")

	// errNoPKJSEmitter reports a builder constructed without a client script emitter.
	errNoPKJSEmitter = errors.New("component artefact builder needs a client script emitter")
)

// ComponentArtefactBuilder emits Go code and client scripts from annotated components.
//
// Each component uses a fresh emitter, including during overlapping builds, and
// components are emitted in parallel under the work budget.
type ComponentArtefactBuilder struct {
	// emitterFactory creates a fresh code emitter per component.
	emitterFactory CodeEmitterFactoryPort

	// renderer renders the static subtrees the optimisation stage prerenders, or nil when no
	// policy the builder is used with prerenders.
	renderer optimisation.StaticRenderer

	// jsEmitter compiles client scripts. It never stores them.
	jsEmitter PKJSEmitterPort

	// budget supplies the emission slots, or nil to keep a GOMAXPROCS limit.
	budget *workbudget.Budget

	// baseDir is the project root.
	baseDir string

	// moduleName is the project module name.
	moduleName string
}

// NewComponentArtefactBuilder creates a builder.
//
// Takes emitterFactory (CodeEmitterFactoryPort) which creates code emitters.
// Takes renderer (optimisation.StaticRenderer) which renders the static subtrees the
// optimisation stage prerenders, or nil only when no policy the builder is used with
// prerenders, since such a build then fails.
// Takes jsEmitter (PKJSEmitterPort) which compiles client scripts.
// Takes budget (*workbudget.Budget) which supplies the emission slots, or nil to keep a
// GOMAXPROCS limit.
// Takes baseDir (string) which is the project root.
// Takes moduleName (string) which is the project module name.
//
// Returns *ComponentArtefactBuilder which emits components.
// Returns error when the emitter factory or the client script emitter is nil.
func NewComponentArtefactBuilder(
	emitterFactory CodeEmitterFactoryPort,
	renderer optimisation.StaticRenderer,
	jsEmitter PKJSEmitterPort,
	budget *workbudget.Budget,
	baseDir, moduleName string,
) (*ComponentArtefactBuilder, error) {
	if emitterFactory == nil {
		return nil, errNoCodeEmitterFactory
	}
	if jsEmitter == nil {
		return nil, errNoPKJSEmitter
	}
	return &ComponentArtefactBuilder{
		emitterFactory: emitterFactory,
		renderer:       renderer,
		jsEmitter:      jsEmitter,
		budget:         budget,
		baseDir:        baseDir,
		moduleName:     moduleName,
	}, nil
}

// Build emits annotated components in parallel and collects results in component-hash
// order.
//
// Each component with an annotation must be complete. Components without an annotation
// are skipped. Build fills a missing virtual module on a shallow copy of the annotation.
//
// Workers finish the remaining components after an emission fails. The first failure in
// component-hash order is reported, regardless of scheduling.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the annotated
// components and their virtual module.
// Takes policy (generator_dto.EmissionPolicy) which shapes the emitted code.
//
// Returns []*EmittedComponent which lists the emitted artefacts in component-hash order.
// Returns []*ast_domain.Diagnostic which collects diagnostics from the emitted components
// in the same order.
// Returns error when the policy was not built by a named constructor, the result or
// virtual module is missing, a component is incomplete, the build is cancelled or an
// emitter fails.
func (b *ComponentArtefactBuilder) Build(
	ctx context.Context,
	result *annotator_dto.ProjectAnnotationResult,
	policy generator_dto.EmissionPolicy,
) ([]*EmittedComponent, []*ast_domain.Diagnostic, error) {
	if err := policy.Validate(); err != nil {
		return nil, nil, fmt.Errorf("emitting components: %w", err)
	}
	if result == nil || result.VirtualModule == nil {
		return nil, nil, errNoVirtualModule
	}
	if err := checkComponentsComplete(result); err != nil {
		return nil, nil, fmt.Errorf("emitting components: %w", err)
	}

	hashedNames := slices.Sorted(maps.Keys(result.ComponentResults))
	outcomes := make([]componentBuildOutcome, len(hashedNames))
	err := runComponentTasks(ctx, b.budget, len(hashedNames), func(taskCtx context.Context, index int) {
		outcomes[index] = b.buildNamedComponent(taskCtx, result, hashedNames[index], policy)
	})
	if err != nil {
		return nil, nil, fmt.Errorf("emitting components: %w", err)
	}
	return collectComponentOutcomes(hashedNames, outcomes)
}

// componentBuildOutcome is one component's emission within a Build.
type componentBuildOutcome struct {
	// err is the emission error, or nil.
	err error

	// artefact is the emitted artefact, nil when err is set.
	artefact *EmittedComponent

	// diagnostics holds the emitter's diagnostics.
	diagnostics []*ast_domain.Diagnostic
}

// buildNamedComponent emits one component of a result, supplying the result's virtual
// module on a shallow copy when its annotation lacks one.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the component.
// Takes hashedName (string) which names the component.
// Takes policy (generator_dto.EmissionPolicy) which shapes the emitted code.
//
// Returns componentBuildOutcome which holds the artefact and diagnostics, or the error.
func (b *ComponentArtefactBuilder) buildNamedComponent(
	ctx context.Context,
	result *annotator_dto.ProjectAnnotationResult,
	hashedName string,
	policy generator_dto.EmissionPolicy,
) componentBuildOutcome {
	annotationResult := result.ComponentResults[hashedName]
	if annotationResult.VirtualModule == nil {
		withModule := *annotationResult
		withModule.VirtualModule = result.VirtualModule
		annotationResult = &withModule
	}
	artefact, diagnostics, err := b.buildComponent(ctx, result.VirtualModule.ComponentsByHash[hashedName], annotationResult, policy)
	return componentBuildOutcome{err: err, artefact: artefact, diagnostics: diagnostics}
}

// collectComponentOutcomes joins the outcomes of a Build in component-hash order.
//
// Takes hashedNames ([]string) which names the components in sorted order.
// Takes outcomes ([]componentBuildOutcome) which holds each component's outcome at the
// same index.
//
// Returns []*EmittedComponent which lists the artefacts in component-hash order.
// Returns []*ast_domain.Diagnostic which concatenates the diagnostics in the same order.
// Returns error which names the first failed component in component-hash order.
func collectComponentOutcomes(
	hashedNames []string,
	outcomes []componentBuildOutcome,
) ([]*EmittedComponent, []*ast_domain.Diagnostic, error) {
	artefacts := make([]*EmittedComponent, 0, len(outcomes))
	var diagnostics []*ast_domain.Diagnostic
	for index, outcome := range outcomes {
		if outcome.err != nil {
			return nil, nil, fmt.Errorf("generating artefact for component %s: %w", hashedNames[index], outcome.err)
		}
		diagnostics = append(diagnostics, outcome.diagnostics...)
		artefacts = append(artefacts, outcome.artefact)
	}
	return artefacts, diagnostics, nil
}

// buildComponent emits one component with a fresh emitter.
//
// Takes vc (*annotator_dto.VirtualComponent) which identifies the virtual component to
// emit.
// Takes annotationResult (*annotator_dto.AnnotationResult) which is its annotation.
// Takes policy (generator_dto.EmissionPolicy) which shapes the emitted code.
//
// Returns *EmittedComponent which holds the code and client script ID.
// Returns []*ast_domain.Diagnostic which holds the emitter's diagnostics.
// Returns error when the component or its annotation is missing, or the emitter fails
// outright.
func (b *ComponentArtefactBuilder) buildComponent(
	ctx context.Context,
	vc *annotator_dto.VirtualComponent,
	annotationResult *annotator_dto.AnnotationResult,
	policy generator_dto.EmissionPolicy,
) (*EmittedComponent, []*ast_domain.Diagnostic, error) {
	if vc == nil || vc.Source == nil || annotationResult == nil {
		return nil, nil, errIncompleteComponent
	}
	return b.emitRequest(ctx, newComponentRequest(vc, policy, b.baseDir, b.moduleName), annotationResult, vc)
}

// emitRequest emits a component with a fresh emitter from the optimised template.
//
// It selects the component's optimisation rows, runs the optimisation stage on a copy of
// its template and hands the result to the emitter. The optimised template is released
// when the emitter returns. The artefact keeps the original annotation.
//
// Takes request (generator_dto.GenerateRequest) which specifies the generation.
// Takes annotationResult (*annotator_dto.AnnotationResult) which is the annotation.
// Takes vc (*annotator_dto.VirtualComponent) which identifies the virtual component to
// emit.
//
// Returns *EmittedComponent which holds the code and client script ID.
// Returns []*ast_domain.Diagnostic which holds the emitter's diagnostics.
// Returns error when the optimisations cannot be selected or run, or the emitter fails
// outright.
func (b *ComponentArtefactBuilder) emitRequest(
	ctx context.Context,
	request generator_dto.GenerateRequest,
	annotationResult *annotator_dto.AnnotationResult,
	vc *annotator_dto.VirtualComponent,
) (*EmittedComponent, []*ast_domain.Diagnostic, error) {
	optimised, err := optimiseComponent(ctx, b.renderer, request, annotationResult, vc)
	if err != nil {
		return nil, nil, fmt.Errorf("optimising %s: %w", request.SourcePath, err)
	}
	codeEmitter := b.emitterFactory.NewEmitter()
	code, diagnostics, err := codeEmitter.EmitCode(ctx, annotationResult, optimised, request)
	if err != nil {
		return nil, nil, fmt.Errorf("fatal error emitting code for %s: %w", request.SourcePath, err)
	}
	if cause := context.Cause(ctx); cause != nil {
		return nil, nil, fmt.Errorf("emission of %s cut short: %w", request.SourcePath, cause)
	}
	logCodeEmissionDebug(ctx, request.SourcePath, code)

	script, scriptDiagnostics, err := b.compileClientScript(ctx, vc, annotationResult)
	if err != nil {
		return nil, nil, fmt.Errorf("compiling the client script of %s: %w", request.SourcePath, err)
	}
	diagnostics = append(diagnostics, scriptDiagnostics...)
	return &EmittedComponent{
		Result:    annotationResult,
		Component: vc,
		GeneratedArtefact: generator_dto.GeneratedArtefact{
			SuggestedPath: request.OutputPath,
			Content:       code,
			JSArtefactID:  script.ID,
			JSCode:        script.Code,
			OutputKey:     "",
			EmissionStats: withStageCounts(ctx, codeEmitter.EmissionStats(), optimised.Report),
			ReusedOutput:  false,
		},
	}, diagnostics, nil
}

// withStageCounts adds the optimisation stage's hoisting and prerendering counts to an
// emitter's counts and to the generator's metrics.
//
// Takes stats (generator_dto.EmissionStats) which holds the emitter's counts.
// Takes report (optimisation.Report) which counts the work of each row.
//
// Returns generator_dto.EmissionStats which holds the emitter's counts with the stage's.
func withStageCounts(ctx context.Context, stats generator_dto.EmissionStats, report optimisation.Report) generator_dto.EmissionStats {
	stats.PrerenderedNodes = report.Rewrites[optimisation.PrerenderStaticSubtrees]
	stats.StaticNodesHoisted = report.Rewrites[optimisation.HoistStaticSubtrees] - stats.PrerenderedNodes
	staticNodesHoistedCount.Add(ctx, int64(stats.StaticNodesHoisted))
	prerenderedNodesCount.Add(ctx, int64(stats.PrerenderedNodes))
	return stats
}

// optimiseComponent selects a component's optimisation rows and runs the stage on its
// template.
//
// Takes renderer (optimisation.StaticRenderer) which renders the subtrees the prerender
// row folds.
// Takes request (generator_dto.GenerateRequest) which carries the emission policy and the
// component's kind.
// Takes annotationResult (*annotator_dto.AnnotationResult) which holds the annotated
// template and the build's components.
// Takes vc (*annotator_dto.VirtualComponent) which is the component being emitted.
//
// Returns *optimisation.Result which holds the optimised template.
// Returns error when the settings select an invalid set of rows or the stage fails.
func optimiseComponent(
	ctx context.Context,
	renderer optimisation.StaticRenderer,
	request generator_dto.GenerateRequest,
	annotationResult *annotator_dto.AnnotationResult,
	vc *annotator_dto.VirtualComponent,
) (*optimisation.Result, error) {
	passes, err := optimisation.Select(request.Policy, optimisation.ComponentKindOf(request))
	if err != nil {
		return nil, err
	}
	input := optimisation.Input{
		Template:              annotationResult.AnnotatedAST,
		MainComponent:         vc,
		Components:            nil,
		ClientScripts:         annotationResult.ClientScriptFacts,
		ComponentHash:         request.HashedName,
		Passes:                passes,
		StripHTMLComments:     request.Policy.StripHTMLComments,
		RendersWithoutWriters: false,
	}
	if annotationResult.VirtualModule != nil {
		input.Components = annotationResult.VirtualModule.ComponentsByHash
	}
	return optimisation.Run(ctx, renderer, input)
}

// compileClientScript compiles a component's client script without storing it. The script
// travels on the artefact and is stored when the generation is published.
//
// A script that fails to compile is reported as an error diagnostic at the script's
// location, so the build fails instead of shipping the page without its script.
// Cancellation is returned as the context's cause and reports nothing.
//
// Takes vc (*annotator_dto.VirtualComponent) which identifies the component that owns the
// client script.
// Takes annotationResult (*annotator_dto.AnnotationResult) which holds the script.
//
// Returns CompiledScript which is the compiled script, or empty when there is no script
// or it could not be compiled.
// Returns []*ast_domain.Diagnostic which holds the compile failure, if any.
// Returns error when the context is cancelled during the compile.
func (b *ComponentArtefactBuilder) compileClientScript(
	ctx context.Context,
	vc *annotator_dto.VirtualComponent,
	annotationResult *annotator_dto.AnnotationResult,
) (CompiledScript, []*ast_domain.Diagnostic, error) {
	if annotationResult.ClientScript == "" {
		return CompiledScript{}, nil, nil
	}
	ctx, l := logger_domain.From(ctx, log)
	if vc == nil || vc.Source == nil {
		l.Warn(ctx, "Skipping client-side JS of a component without a source")
		return CompiledScript{}, nil, nil
	}
	target, err := clientScriptTargetFor(vc)
	if err != nil {
		l.Warn(ctx, "Failed to decide the target of the client-side JS, continuing without it",
			logger_domain.String(logger_domain.KeySource, vc.Source.SourcePath), logger_domain.Error(err))
		return CompiledScript{}, nil, nil
	}
	pagePath := componentPagePath(vc.Source.SourcePath, b.baseDir)
	compiled, err := b.jsEmitter.CompileJS(ctx, annotationResult.ClientScript, pagePath, target, b.moduleName)
	if cause := context.Cause(ctx); cause != nil {
		return CompiledScript{}, nil, cause
	}
	if err != nil {
		return CompiledScript{}, []*ast_domain.Diagnostic{ast_domain.NewDiagnosticWithCode(ast_domain.Error,
			fmt.Sprintf("client script failed to compile: %v", err), "",
			annotator_dto.CodeClientScriptError, vc.Source.ClientScriptLocation, vc.Source.SourcePath)}, nil
	}
	return compiled, nil, nil
}

// checkComponentsComplete checks that every annotation belongs to a virtual component and
// that every virtual component has a source.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the annotated
// components and their virtual module.
//
// Returns error which wraps errIncompleteComponent and names the first incomplete
// component in hash order, or nil when all are complete.
func checkComponentsComplete(result *annotator_dto.ProjectAnnotationResult) error {
	for _, hashedName := range slices.Sorted(maps.Keys(result.VirtualModule.ComponentsByHash)) {
		vc := result.VirtualModule.ComponentsByHash[hashedName]
		if vc == nil || vc.Source == nil {
			return fmt.Errorf("virtual component %s: %w", hashedName, errIncompleteComponent)
		}
	}
	for _, hashedName := range slices.Sorted(maps.Keys(result.ComponentResults)) {
		if result.ComponentResults[hashedName] == nil {
			return fmt.Errorf("annotation result %s: %w", hashedName, errIncompleteComponent)
		}
		if _, ok := result.VirtualModule.ComponentsByHash[hashedName]; !ok {
			return fmt.Errorf("annotation result %s has no virtual component: %w", hashedName, errIncompleteComponent)
		}
	}
	return nil
}
