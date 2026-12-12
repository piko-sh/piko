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
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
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

	// renderer renders the static subtrees the midend prerenders, or
	// DisabledStaticRenderer() when no policy the builder is used with prerenders.
	renderer midend_domain.StaticRenderer

	// svgCatalogue supplies build-time SVG lookup, or DisabledSVGCatalogue().
	svgCatalogue midend_domain.SVGCataloguePort

	// svgCatalogueLoader loads per-component SVG snapshots on demand when svgCatalogue is
	// disabled.
	svgCatalogueLoader SVGCatalogueLoaderPort

	// svgCatalogueHelperEmitter formats dist/svgcatalogue/svg_catalogue_gen.go when any
	// built component references dynamic <piko:svg :src> directories.
	svgCatalogueHelperEmitter SVGCatalogueHelperEmitter

	// svgLimitWarnings records the SVG catalogue limits already reported. Copies made by the
	// With methods share it.
	svgLimitWarnings *svgLimitWarnings

	// jsEmitter compiles client scripts. It never stores them.
	jsEmitter PKJSEmitterPort

	// budget supplies the emission slots, or nil to keep a GOMAXPROCS limit.
	budget *workbudget.Budget

	// baseDir is the project root.
	baseDir string

	// moduleName is the project module name.
	moduleName string

	// i18nEnabled indicates whether website i18n locale routing is active.
	i18nEnabled bool
}

// NewComponentArtefactBuilder creates a builder.
//
// Takes emitterFactory (CodeEmitterFactoryPort) which creates code emitters.
// Takes renderer (midend_domain.StaticRenderer) which renders the static subtrees the
// midend prerenders, or nil/DisabledStaticRenderer() when no policy the builder is used
// with prerenders.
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
	renderer midend_domain.StaticRenderer,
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
	if renderer == nil {
		renderer = midend_domain.DisabledStaticRenderer()
	}
	return &ComponentArtefactBuilder{
		emitterFactory:            emitterFactory,
		renderer:                  renderer,
		svgCatalogue:              midend_domain.DisabledSVGCatalogue(),
		svgCatalogueLoader:        disabledSVGCatalogueLoader(),
		svgCatalogueHelperEmitter: nil,
		svgLimitWarnings:          newSVGLimitWarnings(),
		jsEmitter:                 jsEmitter,
		budget:                    budget,
		baseDir:                   baseDir,
		moduleName:                moduleName,
		i18nEnabled:               false,
	}, nil
}

// WithSVGCatalogue returns a shallow copy of b configured with catalogue.
//
// Takes catalogue (midend_domain.SVGCataloguePort) which supplies build-time SVG assets,
// or nil to disable SVG inlining.
//
// Returns *ComponentArtefactBuilder configured with catalogue.
func (b *ComponentArtefactBuilder) WithSVGCatalogue(catalogue midend_domain.SVGCataloguePort) *ComponentArtefactBuilder {
	clone := *b
	if catalogue == nil {
		catalogue = midend_domain.DisabledSVGCatalogue()
	}
	clone.svgCatalogue = catalogue
	return &clone
}

// WithSVGCatalogueLoader returns a shallow copy of b configured with loader.
//
// Takes loader (SVGCatalogueLoaderPort) which loads per-component SVG snapshots from
// disk, or nil to disable build-time SVG loading.
//
// Returns *ComponentArtefactBuilder configured with loader.
func (b *ComponentArtefactBuilder) WithSVGCatalogueLoader(loader SVGCatalogueLoaderPort) *ComponentArtefactBuilder {
	clone := *b
	clone.svgCatalogueLoader = orDisabledSVGCatalogueLoader(loader)
	return &clone
}

// WithSVGCatalogueHelperEmitter returns a shallow copy of b configured with emitter for
// generating the shared dist/svgcatalogue/svg_catalogue_gen.go helper file.
//
// Takes emitter (SVGCatalogueHelperEmitter) which formats the helper source, or nil to
// disable helper generation.
//
// Returns *ComponentArtefactBuilder configured with emitter.
func (b *ComponentArtefactBuilder) WithSVGCatalogueHelperEmitter(emitter SVGCatalogueHelperEmitter) *ComponentArtefactBuilder {
	clone := *b
	clone.svgCatalogueHelperEmitter = emitter
	return &clone
}

// WithI18nEnabled returns a shallow copy of b configured with i18n locale routing active
// when enabled is true.
//
// Takes enabled (bool) which enables runtime locale href resolution when true.
//
// Returns *ComponentArtefactBuilder configured with enabled.
func (b *ComponentArtefactBuilder) WithI18nEnabled(enabled bool) *ComponentArtefactBuilder {
	clone := *b
	clone.i18nEnabled = enabled
	return &clone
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
	artefacts, _, diagnostics, err := b.BuildWithSupportFiles(ctx, result, policy)
	return artefacts, diagnostics, err
}

// BuildWithSupportFiles emits annotated components in parallel and collects both the
// emitted artefacts and any shared support files (such as
// dist/svgcatalogue/svg_catalogue_gen.go) required by those components.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the annotated
// components and their virtual module.
// Takes policy (generator_dto.EmissionPolicy) which shapes the emitted code.
//
// Returns []*EmittedComponent which lists the emitted artefacts in component-hash order.
// Returns []StagedFile which lists generated support files needed by the emitted code.
// Returns []*ast_domain.Diagnostic which collects diagnostics from the emitted components
// in the same order.
// Returns error when the policy was not built by a named constructor, the result or
// virtual module is missing, a component is incomplete, the build is cancelled or an
// emitter fails.
func (b *ComponentArtefactBuilder) BuildWithSupportFiles(
	ctx context.Context,
	result *annotator_dto.ProjectAnnotationResult,
	policy generator_dto.EmissionPolicy,
) ([]*EmittedComponent, []StagedFile, []*ast_domain.Diagnostic, error) {
	if err := policy.Validate(); err != nil {
		return nil, nil, nil, fmt.Errorf("emitting components: %w", err)
	}
	if result == nil || result.VirtualModule == nil {
		return nil, nil, nil, errNoVirtualModule
	}
	if err := checkComponentsComplete(result); err != nil {
		return nil, nil, nil, fmt.Errorf("emitting components: %w", err)
	}

	hashedNames := slices.Sorted(maps.Keys(result.ComponentResults))
	outcomes := make([]componentBuildOutcome, len(hashedNames))
	dynamicSVGs := newDynamicSVGCollector()
	err := runComponentTasks(ctx, b.budget, len(hashedNames), func(taskCtx context.Context, index int) {
		outcomes[index] = b.buildNamedComponentWithSVGs(taskCtx, result, hashedNames[index], policy, dynamicSVGs)
	})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("emitting components: %w", err)
	}
	artefacts, diagnostics, err := collectComponentOutcomes(hashedNames, outcomes)
	if err != nil {
		return nil, nil, nil, err
	}
	supportFiles, err := b.buildSupportFiles(dynamicSVGs)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("emitting support files: %w", err)
	}
	return artefacts, supportFiles, diagnostics, nil
}

// buildSupportFiles formats any shared support files collected during a Build.
//
// Takes dynamicSVGs (*dynamicSVGCollector) which collects dynamic directories for shared
// lookup helpers.
//
// Returns []StagedFile which contains shared support files.
// Returns error when a helper cannot be generated.
func (b *ComponentArtefactBuilder) buildSupportFiles(dynamicSVGs *dynamicSVGCollector) ([]StagedFile, error) {
	if b.svgCatalogueHelperEmitter == nil || dynamicSVGs == nil {
		return nil, nil
	}
	snapshot := dynamicSVGs.snapshot()
	if snapshot == nil {
		return nil, nil
	}
	content, err := b.svgCatalogueHelperEmitter(svgCatalogueHelperPackageName, snapshot)
	if err != nil {
		return nil, err
	}
	if len(content) == 0 {
		return nil, nil
	}
	return []StagedFile{{Path: svgCatalogueHelperStagedPath, Content: content}}, nil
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

// buildNamedComponentWithSVGs emits a component and collects its dynamic SVG directories.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the annotated
// component.
// Takes hashedName (string) which names the component.
// Takes policy (generator_dto.EmissionPolicy) which selects emission settings.
// Takes dynamicSVGs (*dynamicSVGCollector) which collects referenced SVG directories.
//
// Returns componentBuildOutcome which holds the artefact and diagnostics, or the error.
func (b *ComponentArtefactBuilder) buildNamedComponentWithSVGs(
	ctx context.Context,
	result *annotator_dto.ProjectAnnotationResult,
	hashedName string,
	policy generator_dto.EmissionPolicy,
	dynamicSVGs *dynamicSVGCollector,
) componentBuildOutcome {
	annotationResult := result.ComponentResults[hashedName]
	if annotationResult.VirtualModule == nil {
		withModule := *annotationResult
		withModule.VirtualModule = result.VirtualModule
		annotationResult = &withModule
	}
	artefact, diagnostics, err := b.buildComponentWithSVGs(ctx, result.VirtualModule.ComponentsByHash[hashedName], annotationResult, policy, dynamicSVGs)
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
	return b.buildComponentWithSVGs(ctx, vc, annotationResult, policy, nil)
}

// buildComponentWithSVGs generates one component and collects its dynamic SVG lookups.
//
// Takes vc (*annotator_dto.VirtualComponent) which identifies the component.
// Takes annotationResult (*annotator_dto.AnnotationResult) which supplies its template.
// Takes policy (generator_dto.EmissionPolicy) which configures generation.
// Takes dynamicSVGs (*dynamicSVGCollector) which collects shared lookup directories.
//
// Returns *EmittedComponent which contains the generated component.
// Returns []*ast_domain.Diagnostic which lists generation diagnostics.
// Returns error when the component is incomplete or generation fails.
func (b *ComponentArtefactBuilder) buildComponentWithSVGs(
	ctx context.Context,
	vc *annotator_dto.VirtualComponent,
	annotationResult *annotator_dto.AnnotationResult,
	policy generator_dto.EmissionPolicy,
	dynamicSVGs *dynamicSVGCollector,
) (*EmittedComponent, []*ast_domain.Diagnostic, error) {
	if vc == nil || vc.Source == nil || annotationResult == nil {
		return nil, nil, errIncompleteComponent
	}
	request := newComponentRequest(vc, policy, b.baseDir, b.moduleName)
	request.I18nEnabled = b.i18nEnabled
	return b.emitRequestWithDynamicSVGs(ctx, request, annotationResult, vc, dynamicSVGs)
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
	return b.emitRequestWithDynamicSVGs(ctx, request, annotationResult, vc, nil)
}

// emitRequestWithDynamicSVGs emits a component while recording any discovered dynamic SVG
// directories in dynamicSVGs.
//
// Takes request (generator_dto.GenerateRequest) which specifies the component generation
// settings.
// Takes annotationResult (*annotator_dto.AnnotationResult) which supplies the component's
// annotated template.
// Takes vc (*annotator_dto.VirtualComponent) which identifies the component being
// generated.
// Takes dynamicSVGs (*dynamicSVGCollector) which collects dynamic directories for shared
// lookup helpers.
//
// Returns *EmittedComponent which contains the generated component.
// Returns []*ast_domain.Diagnostic which lists emission diagnostics.
// Returns error when catalogue loading or emission fails.
func (b *ComponentArtefactBuilder) emitRequestWithDynamicSVGs(
	ctx context.Context,
	request generator_dto.GenerateRequest,
	annotationResult *annotator_dto.AnnotationResult,
	vc *annotator_dto.VirtualComponent,
	dynamicSVGs *dynamicSVGCollector,
) (*EmittedComponent, []*ast_domain.Diagnostic, error) {
	catalogue, err := b.resolveCatalogueForComponent(ctx, annotationResult, dynamicSVGs)
	if err != nil {
		return nil, nil, fmt.Errorf("loading svg catalogue for %s: %w", request.SourcePath, err)
	}
	return b.emitRequestWithCatalogue(ctx, request, annotationResult, vc, catalogue)
}

// resolveCatalogueForComponent selects the SVG catalogue port for one component,
// preferring an explicitly configured static catalogue and otherwise loading referenced
// SVGs through svgCatalogueLoader.
//
// Takes annotationResult (*annotator_dto.AnnotationResult) which supplies the component's
// annotated template.
// Takes dynamicSVGs (*dynamicSVGCollector) which collects dynamic directories for shared
// lookup helpers.
//
// Returns midend_domain.SVGCataloguePort which provides SVG assets for this component.
// Returns error when loading the component catalogue fails.
func (b *ComponentArtefactBuilder) resolveCatalogueForComponent(
	ctx context.Context,
	annotationResult *annotator_dto.AnnotationResult,
	dynamicSVGs *dynamicSVGCollector,
) (midend_domain.SVGCataloguePort, error) {
	if b.svgCatalogue != nil && b.svgCatalogue.IsEnabled() {
		dynamicSVGs.record(b.svgCatalogue.Snapshot())
		return b.svgCatalogue, nil
	}
	if annotationResult == nil || annotationResult.AnnotatedAST == nil {
		return midend_domain.DisabledSVGCatalogue(), nil
	}
	snapshot, _, err := loadComponentSVGCatalogue(ctx, b.svgCatalogueLoader, b.svgLimitWarnings, annotationResult.AnnotatedAST)
	if err != nil {
		return nil, err
	}
	if snapshot == nil {
		return midend_domain.DisabledSVGCatalogue(), nil
	}
	dynamicSVGs.record(snapshot)
	return staticSVGCataloguePort{snapshot: snapshot}, nil
}

// emitRequestWithCatalogue emits a component using catalogueOverride as its SVG catalogue
// port so callers that already loaded SVG digests for cache keying do not re-read disk
// files.
//
// Takes request (generator_dto.GenerateRequest) which specifies the component generation
// settings.
// Takes annotationResult (*annotator_dto.AnnotationResult) which supplies the component's
// annotated template.
// Takes vc (*annotator_dto.VirtualComponent) which identifies the component being
// generated.
// Takes catalogueOverride (midend_domain.SVGCataloguePort) which supplies a
// component-specific SVG catalogue.
//
// Returns *EmittedComponent which contains the generated component.
// Returns []*ast_domain.Diagnostic which lists emission diagnostics.
// Returns error when component emission fails.
func (b *ComponentArtefactBuilder) emitRequestWithCatalogue(
	ctx context.Context,
	request generator_dto.GenerateRequest,
	annotationResult *annotator_dto.AnnotationResult,
	vc *annotator_dto.VirtualComponent,
	catalogueOverride midend_domain.SVGCataloguePort,
) (*EmittedComponent, []*ast_domain.Diagnostic, error) {
	catalogue := catalogueOverride
	if catalogue == nil {
		catalogue = midend_domain.DisabledSVGCatalogue()
	}
	compiled, err := compileComponent(ctx, b.renderer, catalogue, request, annotationResult, vc)
	if err != nil {
		return nil, nil, fmt.Errorf("optimising %s: %w", request.SourcePath, err)
	}
	codeEmitter := b.emitterFactory.NewEmitter()
	code, diagnostics, err := codeEmitter.EmitCode(ctx, annotationResult, compiled, request)
	if err != nil {
		return nil, nil, fmt.Errorf("fatal error emitting code for %s: %w", request.SourcePath, err)
	}
	if cause := context.Cause(ctx); cause != nil {
		return nil, nil, fmt.Errorf("emission of %s cut short: %w", request.SourcePath, cause)
	}
	logCodeEmissionDebug(ctx, request.SourcePath, code)

	useShortScopes := shouldUseShortScopes(request)
	script, scriptDiagnostics, err := b.compileClientScriptWithScope(ctx, vc, annotationResult, useShortScopes)
	if err != nil {
		return nil, nil, fmt.Errorf("compiling the client script of %s: %w", request.SourcePath, err)
	}
	diagnostics = append(diagnostics, scriptDiagnostics...)
	return &EmittedComponent{
		Result:     annotationResult,
		Component:  vc,
		styleBlock: resolveComponentStyleBlock(annotationResult, useShortScopes),
		GeneratedArtefact: generator_dto.GeneratedArtefact{
			SuggestedPath: request.OutputPath,
			Content:       code,
			JSArtefactID:  script.ID,
			JSCode:        script.Code,
			OutputKey:     "",
			EmissionStats: withStageCounts(ctx, codeEmitter.EmissionStats(), compiled),
			ReusedOutput:  false,
		},
	}, diagnostics, nil
}

// withStageCounts adds the midend stage's hoisting, prerendering and html lowering counts
// to an emitter's counts and to the generator's metrics. A component kept on the tree
// target because of its cache policy is logged, so the build names it.
//
// Takes stats (generator_dto.EmissionStats) which holds the emitter's counts.
// Takes compiled (*midend_dto.CompileResult) which holds the stage's reports and
// lowering.
//
// Returns generator_dto.EmissionStats which holds the emitter's counts with the stage's.
func withStageCounts(ctx context.Context, stats generator_dto.EmissionStats, compiled *midend_dto.CompileResult) generator_dto.EmissionStats {
	if compiled == nil {
		return stats
	}
	hoistRewrites := 0
	prerenderRewrites := 0
	for _, report := range compiled.PassReports {
		switch report.Pass {
		case midend_dto.PassHoistStaticSubtrees:
			hoistRewrites = report.Rewrites
		case midend_dto.PassPrerenderStaticSubtrees:
			prerenderRewrites = report.Rewrites
		default:
		}
	}
	stats.PrerenderedNodes = prerenderRewrites
	stats.StaticNodesHoisted = hoistRewrites - stats.PrerenderedNodes
	staticNodesHoistedCount.Add(ctx, int64(stats.StaticNodesHoisted))
	prerenderedNodesCount.Add(ctx, int64(stats.PrerenderedNodes))
	if compiled.Stream != nil {
		stats.HTMLIslands = compiled.Stats.HoleCount
		stats.HTMLIslandNodes = compiled.Stats.HoleNodes
		stats.HTMLLoweredNodes = compiled.Stats.LoweredNodes
	}
	if compiled.Verdict == midend_dto.VerdictTreeCachePolicy {
		stats.HTMLCachePolicyFallbacks = 1
		ctx, l := logger_domain.From(ctx, log)
		l.Info(ctx, "Component stays on the tree target because it declares a cache policy",
			logger_domain.String("component", compiledName(compiled)))
	}
	return stats
}

// compiledName names the component of a compile result for the build log.
//
// Takes compiled (*midend_dto.CompileResult) which is the result.
//
// Returns string which is the template's source path, or empty when it has none.
func compiledName(compiled *midend_dto.CompileResult) string {
	if compiled == nil || compiled.Tree == nil || compiled.Tree.Template == nil || compiled.Tree.Template.SourcePath == nil {
		return ""
	}
	return *compiled.Tree.Template.SourcePath
}

// shouldUseShortScopes reports whether request emits short scope tokens for its component
// kind under the configured emission policy.
//
// Takes request (generator_dto.GenerateRequest) which specifies the component generation
// settings.
//
// Returns bool which is false when the component keeps its full scope hash.
func shouldUseShortScopes(request generator_dto.GenerateRequest) bool {
	return request.Policy.ShortenScopes.Has(generator_dto.ComponentKindOf(request)) &&
		!request.Policy.DisabledPasses.Has(midend_dto.PassShortenScopes)
}

// compileComponent compiles a component's template through the pure midend pipeline.
//
// Takes renderer (midend_domain.StaticRenderer) which renders the subtrees the prerender
// pass folds.
// Takes svgCatalogue (midend_domain.SVGCataloguePort) which supplies build-time SVG
// assets.
// Takes request (generator_dto.GenerateRequest) which carries the emission policy and the
// component's kind.
// Takes annotationResult (*annotator_dto.AnnotationResult) which holds the annotated
// template and the build's components.
// Takes vc (*annotator_dto.VirtualComponent) which is the component being emitted.
//
// Returns *midend_dto.CompileResult which holds the compiled tree unit and stream IR.
// Returns error when the settings select an invalid set of passes or compilation fails.
func compileComponent(
	ctx context.Context,
	renderer midend_domain.StaticRenderer,
	svgCatalogue midend_domain.SVGCataloguePort,
	request generator_dto.GenerateRequest,
	annotationResult *annotator_dto.AnnotationResult,
	vc *annotator_dto.VirtualComponent,
) (*midend_dto.CompileResult, error) {
	deps := midend_domain.CompilerDependencies{
		StaticRenderer: renderer,
		SVGCatalogue:   svgCatalogue,
	}
	if deps.StaticRenderer == nil {
		deps.StaticRenderer = midend_domain.DisabledStaticRenderer()
	}
	if deps.SVGCatalogue == nil {
		deps.SVGCatalogue = midend_domain.DisabledSVGCatalogue()
	}
	var (
		components          map[string]*annotator_dto.VirtualComponent
		scopeTable          *annotator_dto.ScopeTable
		clientRuntimeActive = true
	)
	if annotationResult.VirtualModule != nil {
		components = annotationResult.VirtualModule.ComponentsByHash
		scopeTable = annotationResult.VirtualModule.ScopeTable
		clientRuntimeActive = annotationResult.VirtualModule.ClientRuntimeActive
	}
	return midend_domain.Compile(ctx, deps, midend_dto.CompileRequest{
		Template:            annotationResult.AnnotatedAST,
		MainComponent:       vc,
		Components:          components,
		SVGCatalogue:        nil,
		ScopeTable:          scopeTable,
		ScopedCSS:           annotationResult.ScopedCSSSummary,
		ClientScripts:       annotationResult.ClientScriptFacts,
		Invocations:         annotationResult.UniqueInvocations,
		Policy:              MidendPolicyFromEmissionSettings(request.Policy.EmissionSettings),
		Kind:                generator_dto.ComponentKindOf(request),
		ClientRuntimeActive: clientRuntimeActive,
		I18nEnabled:         request.I18nEnabled,
	})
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
	return b.compileClientScriptWithScope(ctx, vc, annotationResult, false)
}

// compileClientScriptWithScope compiles a component's client script, attaching the
// component's effective scope token (short when useShortScopes is true) so the module
// exports __PARTIAL_ID__ when the component has a scope identifier.
//
// Takes vc (*annotator_dto.VirtualComponent) which identifies the component being
// generated.
// Takes annotationResult (*annotator_dto.AnnotationResult) which supplies the component's
// annotated template.
// Takes useShortScopes (bool) which selects shortened component scope tokens.
//
// Returns CompiledScript which contains the compiled client script.
// Returns []*ast_domain.Diagnostic which lists script diagnostics.
// Returns error when compilation fails.
func (b *ComponentArtefactBuilder) compileClientScriptWithScope(
	ctx context.Context,
	vc *annotator_dto.VirtualComponent,
	annotationResult *annotator_dto.AnnotationResult,
	useShortScopes bool,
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
	if scopeToken := vc.EffectiveScopeID(useShortScopes); scopeToken != "" {
		target = target.WithScopeToken(scopeToken)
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
