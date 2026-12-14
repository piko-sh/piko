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

package annotator_domain

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/piko/internal/workbudget"
	"piko.sh/safedisk"
)

const (
	// pathSlash is the forward slash character used to separate URL path parts.
	pathSlash = "/"

	// attributeKeyDiagnosticCount is the logging attribute key for diagnostic counts.
	attributeKeyDiagnosticCount = "diagnostic_count"
)

// annotationOptions holds settings that control how the annotation pipeline handles
// errors during processing.
type annotationOptions struct {
	// resolver overrides the default resolver for this request. Used in LSP mode to provide
	// per-module resolvers.
	resolver resolver_domain.ResolverPort

	// sourceReader overrides the service's source reader for one request.
	sourceReader FSReaderPort

	// changedComponents limits the fast-path rebuild to only the specified components (by
	// hashed name).
	//
	// When nil, all components are processed. When set, only components in this set are
	// refreshed, annotated, and have artefacts generated.
	changedComponents map[string]bool

	// typeUniverse is the request's type universe key, computed once by the coordinator, or
	// zero when the caller has none.
	typeUniverse inspector_dto.UniverseKey

	// annotateOnly limits annotation to the listed component hashes. A nil set selects every
	// component, and changedComponents takes precedence.
	annotateOnly map[string]bool

	// goSourcePaths lists the project's Go sources as the coordinator discovered them, or
	// nil when the caller supplied none.
	goSourcePaths []string

	// unchangedSinceCached reports the component files the caller knows still hold the
	// cached introspection's content, so the fast-path refresh does not compare them, or nil
	// to compare every component.
	unchangedSinceCached func(path string) bool

	// componentSinks receive an event per annotated component.
	componentSinks []annotator_dto.AnnotatedComponentSink

	// analysisStatsSink receives statistics for each annotation run when set.
	analysisStatsSink func(BuildAnalysisStats)

	// treeRetention chooses the annotated trees kept once each component's events have been
	// delivered. The zero value keeps every tree.
	treeRetention annotator_dto.TreeRetention

	// parseRetention keeps further parsed templates when releaseTemplates is set.
	parseRetention annotator_dto.ParseRetention

	// entryReusePlanner chooses, after introspection, the components a full build annotates,
	// or nil to annotate every component.
	entryReusePlanner EntryReusePlanner

	// changedEntryPoints restricts full-build annotation to these entry points unless
	// changedComponents is set.
	changedEntryPoints []annotator_dto.EntryPoint

	// faultTolerant allows annotation to continue when errors occur. Used in LSP mode to
	// return partial results instead of stopping on the first error.
	faultTolerant bool

	// recordEditorScopes records the editor scope frames of each annotated component. Only
	// editor requests set it.
	recordEditorScopes bool

	// deferCompletion leaves the project-wide stages and the error decision to the caller,
	// which completes the result through ProjectWideStagesPort.
	deferCompletion bool

	// releaseTemplates releases, once the run has annotated, the parsed templates of the
	// components no other component imports and parseRetention does not keep.
	releaseTemplates bool
}

// AnnotationOption is a function type that changes how annotations behave.
type AnnotationOption func(*annotationOptions)

// annotatorServiceOptions holds optional construction settings for AnnotatorService.
type annotatorServiceOptions struct {
	// compilationLogSandboxFactory creates the sandbox used to prepare the compilation log
	// directory. When nil the log store uses a sandboxing factory restricted to that
	// directory.
	compilationLogSandboxFactory safedisk.Factory

	// workBudget is the process-wide worker budget, or nil to keep per-pool GOMAXPROCS
	// limits.
	workBudget *workbudget.Budget

	// goSourceTree opens a project root's source tree for Go source discovery.
	goSourceTree func(baseDirectory string) sourceset_domain.SourceTreePort

	// memoLimits bounds the memos the service keeps across builds.
	memoLimits annotatorMemoLimits
}

// AnnotatorServiceOption configures an AnnotatorService when it is created.
type AnnotatorServiceOption func(*annotatorServiceOptions)

// AnnotatorService is the main part of the Piko compilation pipeline. It implements
// AnnotatorPort and manages the full annotation workflow.
type AnnotatorService struct {
	// resolver provides path resolution and module information lookup.
	resolver resolver_domain.ResolverPort

	// fsReader reads source files from the file system.
	fsReader FSReaderPort

	// cache stores parsed components for faster repeated lookups.
	cache ComponentCachePort

	// collectionService processes collection directives within components.
	collectionService CollectionServicePort

	// collectionMemo keeps collection expansions while their content is unchanged.
	collectionMemo *boundedmemo.Memo[string, []annotator_dto.EntryPoint]

	// typeInspector builds type information for the code being analysed.
	typeInspector TypeInspectorBuilderPort

	// typeInspectorConfig produces the type inspector's settings per module, or nil to keep
	// the inspector's construction settings.
	typeInspectorConfig func(baseDirectory, moduleName string) inspector_dto.Config

	// virtualisationMemo remembers component rewrites across builds.
	virtualisationMemo *virtualisationMemo

	// componentFacts serves per-content component facts over cache and counts parses.
	componentFacts *ComponentFactsSource

	// componentRegistry provides lookup of registered PKC components. If nil, custom tag
	// collection uses heuristic detection instead.
	componentRegistry ComponentRegistryPort

	// workBudget shares slots across parsing, collection expansion and annotation pools. A
	// nil budget leaves each pool its own GOMAXPROCS limit.
	workBudget *workbudget.Budget

	// goSourceTree opens a project root's source tree when a request carries no Go source
	// list. The request fails if no source tree is available.
	goSourceTree func(baseDirectory string) sourceset_domain.SourceTreePort

	// cssProcessor parses and transforms CSS during component expansion.
	cssProcessor *CSSProcessor

	// logStore holds compilation log entries for the current operation.
	logStore *CompilationLogStore

	// globalTranslationKeys holds the union of project-level translation keys (across all
	// locales) usable with T(). Nil when no project translations are loaded, which disables
	// global key validation.
	globalTranslationKeys map[string]struct{}

	// pathsConfig holds the path settings needed by the annotator for directory resolution,
	// route calculation, and asset URL generation.
	pathsConfig AnnotatorPathsConfig

	// assetsConfig holds asset profiles, screen sizes, and densities for compile-time static
	// asset analysis. Separate from ServerConfig because assets are configured
	// programmatically via WithAssets().
	assetsConfig config.AssetsConfig

	// inMemoryMode skips file system operations such as reading directories.
	inMemoryMode bool

	// counters accumulates the work counters AnnotationStats reports.
	counters annotationCounters
}

// NewAnnotatorService creates a new AnnotatorService with the provided configuration.
//
// Use slog.LevelDebug for development and compiled modes, slog.LevelWarn for interpreted
// mode.
//
// Construction performs no I/O; the compilation log directory is prepared when the first
// annotation runs.
//
// Takes serviceConfig (*AnnotatorServiceConfig) which specifies the service settings.
// Takes opts (...AnnotatorServiceOption) which provides optional settings such as
// WithCompilationLogSandboxFactory.
//
// Returns *AnnotatorService which is the configured service ready for use.
func NewAnnotatorService(serviceConfig *AnnotatorServiceConfig, opts ...AnnotatorServiceOption) *AnnotatorService {
	options := annotatorServiceOptions{}
	for _, opt := range opts {
		opt(&options)
	}

	var logStoreOptions []CompilationLogStoreOption
	if options.compilationLogSandboxFactory != nil {
		logStoreOptions = append(logStoreOptions, WithLogStoreSandboxFactory(options.compilationLogSandboxFactory))
	}
	logStore := NewCompilationLogStore(
		serviceConfig.EnableDebugLogFiles,
		serviceConfig.DebugLogDir,
		serviceConfig.CompilationLogLevel,
		logStoreOptions...,
	)

	memoLimits := options.memoLimits.withDefaults()

	var assetsConfig config.AssetsConfig
	if serviceConfig.AssetsConfig != nil {
		assetsConfig = *serviceConfig.AssetsConfig
	}

	return &AnnotatorService{
		resolver:              serviceConfig.Resolver,
		fsReader:              serviceConfig.FSReader,
		typeInspector:         serviceConfig.TypeInspector,
		typeInspectorConfig:   serviceConfig.TypeInspectorConfig,
		virtualisationMemo:    newVirtualisationMemo(memoLimits.virtualisedComponents, memoLimits.virtualisationBytes),
		componentFacts:        newComponentFactsSource(serviceConfig.Cache, serviceConfig.PathsConfig, memoLimits),
		cssProcessor:          serviceConfig.CSSProcessor,
		pathsConfig:           serviceConfig.PathsConfig,
		assetsConfig:          assetsConfig,
		globalTranslationKeys: serviceConfig.GlobalTranslationKeys,
		cache:                 serviceConfig.Cache,
		logStore:              logStore,
		collectionService:     serviceConfig.CollectionService,
		collectionMemo:        boundedmemo.New(boundedmemo.WithMaxEntries[string, []annotator_dto.EntryPoint](memoLimits.collectionExpansions)),
		componentRegistry:     serviceConfig.ComponentRegistry,
		workBudget:            options.workBudget,
		goSourceTree:          options.goSourceTree,
		inMemoryMode:          serviceConfig.InMemoryMode,
		counters:              annotationCounters{},
	}
}

// AnnotatorServiceConfig groups the dependencies needed to create an AnnotatorService.
type AnnotatorServiceConfig struct {
	// Resolver provides path resolution and base directory lookup.
	Resolver resolver_domain.ResolverPort

	// FSReader provides file system read operations.
	FSReader FSReaderPort

	// Cache stores processed components to avoid repeated work.
	Cache ComponentCachePort

	// CollectionService handles collection operations for the annotator.
	CollectionService CollectionServicePort

	// TypeInspector provides type information for template compilation.
	TypeInspector TypeInspectorBuilderPort

	// TypeInspectorConfig supplies the effective resolver's type-loading settings for each
	// module, or leaves the inspector's original settings in effect when nil.
	TypeInspectorConfig func(baseDirectory, moduleName string) inspector_dto.Config

	// ComponentRegistry provides lookup of registered PKC components. If nil, custom tag
	// collection uses heuristic detection instead.
	ComponentRegistry ComponentRegistryPort

	// CSSProcessor handles CSS extraction and scoping for component templates.
	CSSProcessor *CSSProcessor

	// AssetsConfig holds asset profiles and responsive image settings for compile-time
	// analysis. If nil, an empty config is used.
	AssetsConfig *config.AssetsConfig

	// PathsConfig holds the path settings needed by the annotator for directory resolution,
	// route calculation, and asset URL generation.
	PathsConfig AnnotatorPathsConfig

	// GlobalTranslationKeys holds the union of project-level translation keys usable with
	// T().
	//
	// Keys span all locales. Nil disables global translation-key validation. The composition
	// root loads these once from the i18n source directory.
	GlobalTranslationKeys map[string]struct{}

	// DebugLogDir specifies the directory for debug log files. Defaults to
	// config.CompilerDebugLogDir.
	DebugLogDir string

	// CompilationLogLevel sets the log level for compilation output.
	CompilationLogLevel slog.Level

	// EnableDebugLogFiles controls whether the compiler writes a detailed debug log for each
	// component. Defaults to config.CompilerEnableDebugLogFiles.
	EnableDebugLogFiles bool

	// InMemoryMode skips filesystem operations such as walking the directory for Go files.
	// Use this for WASM or testing where file I/O is not available.
	InMemoryMode bool
}

// AnnotateProject is the primary entry point for a full project build.
//
// Performs a complete, multi-stage analysis of all components in the dependency graph
// (both pages and partials) and returns a single, full result. Runs both the
// introspection stage (expensive type introspection) and the annotation stage. For
// template-only changes, use AnnotateProjectWithCachedIntrospection to skip the
// introspection stage.
//
// Actions are auto-discovered from the actions/ directory during the introspection stage.
//
// Takes entryPoints ([]annotator_dto.EntryPoint) which specifies the components to
// analyse.
// Takes opts (...AnnotationOption) which configure annotation behaviour.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the complete analysis
// results for all components.
// Returns *CompilationLogStore which contains logs from the compilation.
// Returns error when introspection or annotation fails.
func (s *AnnotatorService) AnnotateProject(
	ctx context.Context,
	entryPoints []annotator_dto.EntryPoint,
	opts ...AnnotationOption,
) (*annotator_dto.ProjectAnnotationResult, *CompilationLogStore, error) {
	options := &annotationOptions{}
	for _, opt := range opts {
		opt(options)
	}

	ctx, span, l := log.Span(ctx, "AnnotatorService.AnnotateProject")
	defer span.End()

	s.logStore.Clear(ctx)
	defer s.logStore.Shutdown(ctx)

	l.Internal(ctx, "--- [PHASE 1] Starting: Type Introspection (Full Build Path) ---")
	phase1Result, err := s.runPhase1Introspection(ctx, entryPoints, options)
	if err != nil {
		if phase1Result != nil && len(phase1Result.Diagnostics) > 0 && phase1Result.ComponentGraph != nil {
			result := annotator_dto.ProjectAnnotationResult{}
			result.AllDiagnostics = phase1Result.Diagnostics
			result.AllSourceContents = phase1Result.ComponentGraph.AllSourceContents
			return &result, s.logStore, err
		}
		return nil, s.logStore, err
	}
	componentGraph := phase1Result.ComponentGraph
	virtualModule := phase1Result.VirtualModule
	typeResolver := phase1Result.TypeResolver
	phase1Diagnostics := phase1Result.Diagnostics
	if ast_domain.HasErrors(phase1Diagnostics) {
		return &annotator_dto.ProjectAnnotationResult{
			ComponentResults:        nil,
			AllDiagnostics:          phase1Diagnostics,
			AllSourceContents:       componentGraph.AllSourceContents,
			FinalAssetManifest:      nil,
			VirtualModule:           nil,
			Types:                   nil,
			EntryKeys:               nil,
			AnnotatedComponentCount: 0,
		}, s.logStore, annotator_dto.NewSemanticError(phase1Diagnostics)
	}
	l.Internal(ctx, "--- [PHASE 1] Finished: Type Introspection Complete ---")

	return s.runPhase2Annotation(ctx, &IntrospectionSnapshot{ComponentGraph: componentGraph, VirtualModule: virtualModule, TypeResolver: typeResolver},
		phase1Diagnostics, nil, options, virtualModule)
}

// AnnotateProjectWithCachedIntrospection annotates template changes using cached type
// information.
//
// Changed components are refreshed in a fork so concurrent readers can keep using the
// cached state.
//
// Takes cachedComponentGraph (*annotator_dto.ComponentGraph) which provides the component
// graph from a previous build.
// Takes cachedVirtualModule (*annotator_dto.VirtualModule) which provides the virtual
// module data from a previous build.
// Takes cachedTypeResolver (*TypeResolver) which provides the type resolver from a
// previous build.
// Takes opts (...AnnotationOption) which provides optional behaviour controls.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the annotation results
// for the project.
// Returns *IntrospectionSnapshot which is the cached state or a refreshed fork, or nil
// when refreshing fails.
// Returns *CompilationLogStore which contains the compilation logs.
// Returns error when refreshing mutable component data fails.
func (s *AnnotatorService) AnnotateProjectWithCachedIntrospection(
	ctx context.Context,
	cachedComponentGraph *annotator_dto.ComponentGraph,
	cachedVirtualModule *annotator_dto.VirtualModule,
	cachedTypeResolver *TypeResolver,
	opts ...AnnotationOption,
) (*annotator_dto.ProjectAnnotationResult, *IntrospectionSnapshot, *CompilationLogStore, error) {
	options := &annotationOptions{}
	for _, opt := range opts {
		opt(options)
	}

	ctx, span, l := log.Span(ctx, "AnnotatorService.AnnotateProjectWithCachedIntrospection")
	defer span.End()

	s.logStore.Clear(ctx)
	defer s.logStore.Shutdown(ctx)

	l.Internal(ctx, "--- [FAST PATH] Skipping Phase 1, using cached type introspection data ---")

	cached := &IntrospectionSnapshot{
		ComponentGraph: cachedComponentGraph,
		VirtualModule:  cachedVirtualModule,
		TypeResolver:   cachedTypeResolver,
	}

	l.Internal(ctx, "[FAST PATH] Re-parsing changed templates, styles, and i18n from current disk state...")
	snapshot, err := s.refreshChangedComponentData(ctx, s.readerFor(options), s.getEffectiveResolver(options), cached, options.unchangedSinceCached)
	if errors.Is(err, ErrIntrospectionStale) {
		l.Internal(ctx, "[FAST PATH] Edit changed an input of type introspection; cached introspection is stale",
			logger_domain.Error(err))
		return nil, nil, s.logStore, fmt.Errorf("fast path cannot reuse cached introspection: %w", err)
	}
	if err != nil {
		l.ReportError(ctx, span, err, "Failed to refresh mutable component data")
		return nil, nil, s.logStore, fmt.Errorf("fast path failed to refresh templates/styles: %w", err)
	}
	l.Internal(ctx, "[FAST PATH] Successfully refreshed mutable content from disk",
		logger_domain.Bool("forked", snapshot != cached))

	applyEntryReusePlanner(ctx, options, &Phase1IntrospectionResult{
		ComponentGraph: snapshot.ComponentGraph,
		VirtualModule:  snapshot.VirtualModule,
		TypeResolver:   snapshot.TypeResolver,
		Diagnostics:    nil,
	})

	snapshot, err = restoreReleasedTemplates(ctx, s.componentSourceFor(s.getEffectiveResolver(options)),
		snapshot, componentsToAnnotate(ctx, snapshot.VirtualModule, options))
	if err != nil {
		l.ReportError(ctx, span, err, "Failed to parse released templates again")
		return nil, nil, s.logStore, fmt.Errorf("fast path failed to restore released templates: %w", err)
	}

	initialDiagnostics := make([]*ast_domain.Diagnostic, 0)

	published := s.templatesReleasedForRun(ctx, options, snapshot)
	result, logs, err := s.runPhase2Annotation(ctx, snapshot, initialDiagnostics, nil, options, published.VirtualModule)
	s.sweepParsesAfterRun(ctx, options, published)
	return result, published, logs, err
}

// RunPhase1IntrospectionAndAnnotate runs the full two-stage annotation pipeline and
// returns both the intermediate introspection results (for Tier 1 caching) and the final
// annotation results (for Tier 2 caching).
//
// Designed for the coordinator's slow path to enable populating the introspection cache
// after a full build.
//
// Actions are auto-discovered from the actions/ directory during the introspection stage.
//
// Takes entryPoints ([]annotator_dto.EntryPoint) which specifies the entry points to
// process.
// Takes opts (...AnnotationOption) which provides optional behaviour controls.
//
// Returns *Phase1Result which contains component graph, virtual module, type resolver,
// annotations, and logs.
// Returns error when introspection or annotation fails.
func (s *AnnotatorService) RunPhase1IntrospectionAndAnnotate(
	ctx context.Context,
	entryPoints []annotator_dto.EntryPoint,
	opts ...AnnotationOption,
) (*Phase1Result, error) {
	options := &annotationOptions{}
	for _, opt := range opts {
		opt(options)
	}

	ctx, span, l := log.Span(ctx, "AnnotatorService.RunPhase1IntrospectionAndAnnotate")
	defer span.End()

	if options.faultTolerant {
		l.Internal(ctx, "Running in FAULT-TOLERANT mode (LSP)")
	} else {
		l.Internal(ctx, "Running in FAST-FAIL mode (Generator)")
	}

	l.Internal(ctx, "--- [PHASE 1] Starting: Type Introspection (Full Build Path) ---")
	phase1Result, phase1Err := s.runPhase1Introspection(ctx, entryPoints, options)
	if phase1Err != nil {
		return s.handlePhase1Error(ctx, phase1Result, phase1Err)
	}

	s.resolveChangedEntryPoints(ctx, options, phase1Result.ComponentGraph)
	applyEntryReusePlanner(ctx, options, phase1Result)

	working, err := restoreReleasedTemplates(ctx, s.componentSourceFor(s.getEffectiveResolver(options)),
		&IntrospectionSnapshot{
			ComponentGraph: phase1Result.ComponentGraph,
			VirtualModule:  phase1Result.VirtualModule,
			TypeResolver:   phase1Result.TypeResolver,
		}, componentsToAnnotate(ctx, phase1Result.VirtualModule, options))
	if err != nil {
		l.ReportError(ctx, span, err, "Failed to parse released templates again")
		return nil, fmt.Errorf("restoring released templates before annotation: %w", err)
	}
	published := s.templatesReleasedForRun(ctx, options, working)
	result, logs, err := s.runPhase2Annotation(ctx, working, phase1Result.Diagnostics, nil, options, published.VirtualModule)
	s.sweepParsesAfterRun(ctx, options, published)
	return &Phase1Result{
		ComponentGraph: published.ComponentGraph,
		VirtualModule:  published.VirtualModule,
		TypeResolver:   published.TypeResolver,
		Annotations:    result,
		Logs:           logs,
	}, err
}

// getEffectiveResolver returns the resolver from options if set, or the service's default
// resolver otherwise.
//
// Takes opts (*annotationOptions) which may contain a resolver override.
//
// Returns resolver_domain.ResolverPort which is the resolver to use.
func (s *AnnotatorService) getEffectiveResolver(opts *annotationOptions) resolver_domain.ResolverPort {
	if opts != nil && opts.resolver != nil {
		return opts.resolver
	}
	return s.resolver
}

// runPhase2Annotation annotates components, streams their results and completes
// project-wide checks.
//
// With deferred completion, the caller runs the project-wide stages and decides the final
// error.
//
// Takes working (*IntrospectionSnapshot) which holds the component graph, the virtual
// module whose components are annotated and the type resolver.
// Takes initialDiagnostics ([]*ast_domain.Diagnostic) which contains any diagnostics from
// earlier phases.
// Takes actions (map[string]ActionInfoProvider) which provides action metadata for
// annotation.
// Takes options (*annotationOptions) which configure the annotation behaviour.
// Takes publishedModule (*annotator_dto.VirtualModule) which is the module the results
// refer to, including any template releases.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the aggregated annotation
// results, diagnostics, and asset manifest.
// Returns *CompilationLogStore which provides the compilation log for this run.
// Returns error when the worker pool fails or severe semantic errors occur.
func (s *AnnotatorService) runPhase2Annotation(
	ctx context.Context,
	working *IntrospectionSnapshot,
	initialDiagnostics []*ast_domain.Diagnostic,
	actions map[string]ActionInfoProvider,
	options *annotationOptions,
	publishedModule *annotator_dto.VirtualModule,
) (*annotator_dto.ProjectAnnotationResult, *CompilationLogStore, error) {
	componentGraph, virtualModule, typeResolver := working.ComponentGraph, working.VirtualModule, working.TypeResolver
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "--- [PHASE 2] Starting: Per-Component Annotation ---")

	s.logStore.PrepareLogDirectory(ctx)

	if actions == nil {
		actions = buildActionsFromManifest(virtualModule.ActionManifest)
	}

	allComponentsToAnnotate := componentsToAnnotate(ctx, virtualModule, options)

	workerConfig := &annotationWorkerConfig{
		componentGraph:  componentGraph,
		virtualModule:   virtualModule,
		publishedModule: publishedModule,
		typeResolver:    typeResolver,
		actions:         actions,
		options:         options,
		analysis:        newBuildAnalysisContext(),
		interner:        newAnnotationInterner(),
	}

	resultsChan := s.runAnnotationWorkerPool(ctx, allComponentsToAnnotate, workerConfig)

	finalResult := &annotator_dto.ProjectAnnotationResult{
		ComponentResults:        make(map[string]*annotator_dto.AnnotationResult, len(allComponentsToAnnotate)),
		AllDiagnostics:          initialDiagnostics,
		AllSourceContents:       componentGraph.AllSourceContents,
		FinalAssetManifest:      nil,
		VirtualModule:           publishedModule,
		Types:                   typeResolver.TypeFacts(),
		EntryKeys:               nil,
		AnnotatedComponentCount: 0,
	}

	severeErrors := aggregateAnnotationResults(resultsChan, finalResult)
	finalResult.AnnotatedComponentCount = len(allComponentsToAnnotate)
	s.recordPhase2(finalResult, len(allComponentsToAnnotate))
	options.reportAnalysisStats(workerConfig.analysis)

	if len(severeErrors) > 0 {
		return finalResult, s.logStore, severeAnnotationError(severeErrors, finalResult.AllDiagnostics)
	}

	if options.deferCompletion {
		return finalResult, s.logStore, nil
	}

	s.runProjectWideStages(ctx, finalResult, allComponentsToAnnotate)

	return handlePhase2Completion(ctx, finalResult, s.logStore, options)
}

// handlePhase1Error creates an introspection failure result containing the diagnostics
// available to the language server.
//
// Takes phase1Result (*Phase1IntrospectionResult) which holds partial results and error
// messages from the failed step.
// Takes phase1Err (error) which is the introspection-stage error.
//
// Returns *Phase1Result which holds a basic result with any error messages for the LSP to
// show.
// Returns error which wraps the introspection-stage failure.
func (s *AnnotatorService) handlePhase1Error(
	ctx context.Context,
	phase1Result *Phase1IntrospectionResult,
	phase1Err error,
) (*Phase1Result, error) {
	_, l := logger_domain.From(ctx, log)

	if phase1Result == nil {
		l.Warn(ctx, "Phase 1 failed with a nil introspection result; returning a minimal LSP-safe result")
		return &Phase1Result{
			Logs:           s.logStore,
			ComponentGraph: nil,
			VirtualModule:  nil,
			TypeResolver:   nil,
			Annotations:    nil,
		}, phase1Err
	}

	diagnostics := phase1ErrorDiagnostics(phase1Result, phase1Err)

	l.Internal(ctx, "Phase 1 returned error",
		logger_domain.Error(phase1Err),
		logger_domain.Int(attributeKeyDiagnosticCount, len(diagnostics)),
		logger_domain.Bool("has_component_graph", phase1Result.ComponentGraph != nil),
		logger_domain.Bool("has_virtual_module", phase1Result.VirtualModule != nil))

	if len(diagnostics) > 0 || phase1Result.VirtualModule != nil {
		minimalResult := &annotator_dto.ProjectAnnotationResult{}
		minimalResult.AllDiagnostics = diagnostics
		minimalResult.VirtualModule = phase1Result.VirtualModule
		l.Warn(ctx, "Phase 1 failed, returning minimal result with diagnostics and virtual module for LSP",
			logger_domain.Int(attributeKeyDiagnosticCount, len(diagnostics)))
		return &Phase1Result{
			ComponentGraph: phase1Result.ComponentGraph,
			VirtualModule:  phase1Result.VirtualModule,
			TypeResolver:   phase1Result.TypeResolver,
			Annotations:    minimalResult,
			Logs:           s.logStore,
		}, phase1Err
	}

	l.Warn(ctx, "Phase 1 failed but no diagnostics or virtual module available, returning nil result")
	return &Phase1Result{
		ComponentGraph: phase1Result.ComponentGraph,
		VirtualModule:  phase1Result.VirtualModule,
		TypeResolver:   phase1Result.TypeResolver,
		Annotations:    nil,
		Logs:           s.logStore,
	}, phase1Err
}

// Phase1IntrospectionResult contains the artefacts produced by the introspection stage of
// the annotation pipeline.
type Phase1IntrospectionResult struct {
	// ComponentGraph holds the dependency graph of components found in the source.
	ComponentGraph *annotator_dto.ComponentGraph

	// VirtualModule holds data about the virtual module found during introspection.
	VirtualModule *annotator_dto.VirtualModule

	// TypeResolver provides type information lookup for documentation analysis.
	TypeResolver *TypeResolver

	// Diagnostics holds any errors or warnings found during introspection.
	Diagnostics []*ast_domain.Diagnostic
}

// Phase1Result contains all artefacts produced by the introspection stage together with
// the annotation results and logs.
type Phase1Result struct {
	// ComponentGraph holds the links between components that depend on each other.
	ComponentGraph *annotator_dto.ComponentGraph

	// VirtualModule holds the generated module data for this phase result.
	VirtualModule *annotator_dto.VirtualModule

	// TypeResolver holds the resolver used to look up type information.
	TypeResolver *TypeResolver

	// Annotations holds the results from annotation processing.
	Annotations *annotator_dto.ProjectAnnotationResult

	// Logs holds compiler output and error messages from the analysis phase.
	Logs *CompilationLogStore
}

// runPhase1Introspection executes the expensive type introspection stage of annotation.
// This includes building the component graph, virtualising the module, and initialising
// the type resolver via packages.Load().
//
// The introspection stage can be cached separately from the annotation stage because it
// only depends on <script> blocks and .go files, not on <template>, <style>, or <i18n>
// blocks.
//
// Takes entryPoints ([]annotator_dto.EntryPoint) which specifies the components to
// process.
// Takes options (*annotationOptions) which controls annotation behaviour.
//
// Returns *Phase1IntrospectionResult which contains the component graph, virtual module,
// type resolver, and diagnostics.
// Returns error when graph building, expansion, virtualisation, or type resolver
// initialisation fails.
func (s *AnnotatorService) runPhase1Introspection(
	ctx context.Context,
	entryPoints []annotator_dto.EntryPoint,
	options *annotationOptions,
) (*Phase1IntrospectionResult, error) {
	componentGraph, allDiagnostics, err := s.buildUnifiedGraph(ctx, entryPoints, options)
	if err != nil {
		return newPhase1Result(componentGraph, nil, nil, allDiagnostics), err
	}

	if err := s.checkGraphErrors(ctx, allDiagnostics, options); err != nil {
		return newPhase1Result(componentGraph, nil, nil, allDiagnostics), err
	}

	expandedEntryPoints, collectionDiags, expandErr := s.expandCollectionDirectives(ctx, componentGraph, entryPoints, options)
	allDiagnostics = append(allDiagnostics, collectionDiags...)
	if expandErr != nil {
		return newPhase1Result(componentGraph, nil, nil, allDiagnostics), expandErr
	}

	actionManifest, actionDiscoveryDiags := s.discoverActions(ctx, options)
	allDiagnostics = append(allDiagnostics, actionDiscoveryDiags...)

	virtualModule, err := s.virtualiseModule(ctx, componentGraph, expandedEntryPoints, options)
	if err != nil {
		return newPhase1Result(componentGraph, nil, nil, allDiagnostics), err
	}
	allDiagnostics = append(allDiagnostics, virtualModule.Diagnostics...)

	virtualModule.ActionManifest = actionManifest
	virtualModule.ClientRuntimeActive = computeProjectClientRuntimeActive(virtualModule, s.componentRegistry)

	typeResolver, err := s.initialiseTypeResolver(ctx, virtualModule, options)
	if err != nil {
		return newPhase1Result(componentGraph, virtualModule, nil, allDiagnostics), err
	}

	if actionManifest != nil && len(actionManifest.Actions) > 0 {
		actionTypeDiags := ResolveActionTypes(ctx, actionManifest, typeResolver)
		allDiagnostics = append(allDiagnostics, actionTypeDiags...)
	}

	return newPhase1Result(componentGraph, virtualModule, typeResolver, allDiagnostics), nil
}

// checkGraphErrors handles error recovery for graph processing failures.
//
// Takes allDiagnostics ([]*ast_domain.Diagnostic) which contains errors found during
// graph processing.
// Takes options (*annotationOptions) which controls error handling behaviour.
//
// Returns error when diagnostics contain errors and fast-fail mode is enabled.
func (*AnnotatorService) checkGraphErrors(
	ctx context.Context,
	allDiagnostics []*ast_domain.Diagnostic,
	options *annotationOptions,
) error {
	_, l := logger_domain.From(ctx, log)
	if !ast_domain.HasErrors(allDiagnostics) {
		return nil
	}

	if !options.faultTolerant {
		l.Internal(ctx, "Graph has errors, halting compilation (fast-fail mode)")
		return annotator_dto.NewSemanticError(allDiagnostics)
	}

	l.Internal(ctx, "Graph has errors, but continuing annotation (fault-tolerant mode)",
		logger_domain.Int("error_count", len(allDiagnostics)))
	return nil
}

// buildUnifiedGraph builds a unified component graph from the given entry points.
//
// Takes entryPoints ([]annotator_dto.EntryPoint) which specifies the paths to process.
// Takes options (*annotationOptions) which controls how errors are handled.
//
// Returns *annotator_dto.ComponentGraph which contains the parsed components.
// Returns []*ast_domain.Diagnostic which contains any parsing warnings or errors found.
// Returns error when graph building fails or when parsing errors occur in strict mode.
func (s *AnnotatorService) buildUnifiedGraph(
	ctx context.Context,
	entryPoints []annotator_dto.EntryPoint,
	options *annotationOptions,
) (*annotator_dto.ComponentGraph, []*ast_domain.Diagnostic, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "--- [STAGE 1/9] Starting: Unified Graph Building ---")

	allPaths := make([]string, len(entryPoints))
	for i, ep := range entryPoints {
		allPaths[i] = ep.Path
	}

	graphBuilder := NewGraphBuilder(s.getEffectiveResolver(options), s.readerFor(options), s.cache, s.pathsConfig, options.faultTolerant).
		withWorkBudget(s.workBudget).
		withComponentParses(s.componentFacts.parseLedger())
	componentGraph, graphDiags, err := graphBuilder.Build(ctx, allPaths)
	if err != nil {
		return componentGraph, graphDiags, fmt.Errorf("stage 1 (GraphBuilder) failed fatally: %w", err)
	}

	if ast_domain.HasErrors(graphDiags) {
		if options.faultTolerant {
			l.Warn(ctx, "Graph building found parsing errors, but continuing in fault-tolerant mode (LSP)",
				logger_domain.Int("error_count", len(graphDiags)))
			return componentGraph, graphDiags, nil
		}
		l.Error(ctx, "Graph building failed with critical diagnostics. Halting compilation.")
		return componentGraph, graphDiags, annotator_dto.NewSemanticError(graphDiags)
	}

	l.Internal(ctx, "--- [STAGE 1/9] Finished: Graph Building ---", logger_domain.Int("diagnostics_found", len(graphDiags)), logger_domain.Int("components_found", len(componentGraph.Components)))
	return componentGraph, graphDiags, nil
}

// expandSingleCollectionComponent expands a single collection component into multiple
// entry points.
//
// For static providers (markdown): creates one entry point per content item. For dynamic
// providers (CMS): creates one entry point with a dynamic route pattern.
//
// Takes parsedComp (*annotator_dto.ParsedComponent) which contains the parsed collection
// component with its provider and collection name.
// Takes options (*annotationOptions) which provides settings for the process.
//
// Returns []annotator_dto.EntryPoint which contains the expanded entry points.
// Returns error when the collection directive cannot be processed.
func (s *AnnotatorService) expandSingleCollectionComponent(
	ctx context.Context,
	parsedComp *annotator_dto.ParsedComponent,
	options *annotationOptions,
) ([]annotator_dto.EntryPoint, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Found collection component",
		logger_domain.String(logKeyPath, parsedComp.SourcePath),
		logger_domain.String("collection", parsedComp.CollectionName),
		logger_domain.String("provider", parsedComp.CollectionProvider))

	resolver := s.getEffectiveResolver(options)
	collectionEntryPoints, err := s.collectionService.ProcessCollectionDirective(ctx, s.collectionDirectiveOf(parsedComp, resolver))
	if err != nil {
		return nil, fmt.Errorf("expanding collection directive for %s: %w", parsedComp.SourcePath, err)
	}

	l.Internal(ctx, "Expanded collection directive",
		logger_domain.String(logKeyPath, parsedComp.SourcePath),
		logger_domain.Int("entry_points", len(collectionEntryPoints)))

	return s.convertCollectionToAnnotatorEntryPointsWithResolver(collectionEntryPoints, resolver), nil
}

// convertCollectionToAnnotatorEntryPointsWithResolver converts collection entry points
// into annotator format using the given resolver.
//
// Takes collectionEPs ([]*collection_dto.CollectionEntryPoint) which provides the
// collection entry points to convert.
// Takes resolver (resolver_domain.ResolverPort) which provides path resolution.
//
// Returns []annotator_dto.EntryPoint which contains the converted entry points with paths
// relative to the module.
func (*AnnotatorService) convertCollectionToAnnotatorEntryPointsWithResolver(
	collectionEPs []*collection_dto.CollectionEntryPoint,
	resolver resolver_domain.ResolverPort,
) []annotator_dto.EntryPoint {
	baseDirectory := resolver.GetBaseDir()
	moduleName := resolver.GetModuleName()
	result := make([]annotator_dto.EntryPoint, 0, len(collectionEPs))

	for _, cep := range collectionEPs {
		relativePath, err := filepath.Rel(baseDirectory, cep.Path)
		if err != nil {
			relativePath = cep.Path
		}
		pikoPath := filepath.ToSlash(filepath.Join(moduleName, relativePath))

		result = append(result, annotator_dto.EntryPoint{
			Path:     pikoPath,
			IsPage:   cep.IsPage,
			IsPublic: true,
			IsEmail:  false,
			VirtualPageSource: &annotator_dto.VirtualPageSource{
				TemplatePath:      cep.Path,
				CollectionName:    cep.DynamicCollection,
				ProviderName:      cep.DynamicProvider,
				InitialProps:      cep.InitialProps,
				RouteOverride:     cep.RoutePatternOverride,
				CollectionContext: nil,
			},
			IsE2EOnly:          false,
			ErrorStatusCode:    0,
			ErrorStatusCodeMin: 0,
			ErrorStatusCodeMax: 0,
			IsPdf:              false,
			IsErrorPage:        false,
			IsCatchAllError:    false,
		})
	}

	return result
}

// expandCollectionDirectives processes collection directives and turns them into separate
// entry points.
//
// Takes componentGraph (*annotator_dto.ComponentGraph) which holds the parsed components
// to check for collection directives.
// Takes entryPoints ([]annotator_dto.EntryPoint) which provides the starting entry points
// to expand.
// Takes options (*annotationOptions) which provides the resolver override.
//
// Returns []annotator_dto.EntryPoint which contains the expanded entry points.
// Returns []*ast_domain.Diagnostic which contains any warning diagnostics for skipped
// collection components.
// Returns error when expanding a collection component fails for a reason other than a
// missing provider.
func (s *AnnotatorService) expandCollectionDirectives(
	ctx context.Context,
	componentGraph *annotator_dto.ComponentGraph,
	entryPoints []annotator_dto.EntryPoint,
	options *annotationOptions,
) ([]annotator_dto.EntryPoint, []*ast_domain.Diagnostic, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "--- [STAGE 1.5/9] Starting: Collection Directive Expansion ---")

	if s.collectionService == nil {
		l.Internal(ctx, "No collection service configured, skipping collection expansion")
		return entryPoints, nil, nil
	}

	resolver := s.getEffectiveResolver(options)
	var expandedEntryPoints []annotator_dto.EntryPoint
	var diagnostics []*ast_domain.Diagnostic
	collectionComponentPaths := make(map[string]bool)

	expansions, err := s.expandCollectionComponents(ctx, componentGraph, options)
	if err != nil {
		return nil, nil, err
	}
	for _, expansion := range expansions {
		expandedEntryPoints = append(expandedEntryPoints, expansion.entryPoints...)
		if expansion.diagnostic != nil {
			diagnostics = append(diagnostics, expansion.diagnostic)
		}
		collectionComponentPaths[expansion.sourcePath] = true
	}

	for _, ep := range entryPoints {
		resolvedPath, _ := resolver.ResolvePKPath(ctx, ep.Path, "")
		if !collectionComponentPaths[resolvedPath] {
			expandedEntryPoints = append(expandedEntryPoints, ep)
		}
	}

	l.Internal(ctx, "--- [STAGE 1.5/9] Finished: Collection Directive Expansion ---",
		logger_domain.Int("original_count", len(entryPoints)),
		logger_domain.Int("expanded_count", len(expandedEntryPoints)))

	return expandedEntryPoints, diagnostics, nil
}

// discoverActions scans the actions/ directory and discovers action structs that embed
// piko.ActionMetadata. This is stage 1.6 of the introspection pipeline.
//
// Takes options (*annotationOptions) which provides the resolver override.
//
// Returns *annotator_dto.ActionManifest which contains the discovered actions.
// Returns []*ast_domain.Diagnostic which contains any warnings or errors.
func (s *AnnotatorService) discoverActions(
	ctx context.Context,
	options *annotationOptions,
) (*annotator_dto.ActionManifest, []*ast_domain.Diagnostic) {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "--- [STAGE 1.6/9] Starting: Action Discovery ---")

	resolver := s.getEffectiveResolver(options)

	var opts []ActionDiscovererOption
	if s.inMemoryMode {
		opts = append(opts, WithActionDiscovererInMemoryMode())
	}
	discoverer := NewActionDiscoverer(resolver, s.readerFor(options), s.pathsConfig, opts...)

	manifest, diagnostics := discoverer.Discover(ctx)

	l.Internal(ctx, "--- [STAGE 1.6/9] Finished: Action Discovery ---",
		logger_domain.Int("action_count", len(manifest.Actions)),
		logger_domain.Int(attributeKeyDiagnosticCount, len(diagnostics)))

	return manifest, diagnostics
}

// calculateBaseRoutePathWithResolver converts a source file path into a URL route path
// using the given resolver.
//
// Takes sourcePath (string) which is the full path to the source file.
// Takes resolver (resolver_domain.ResolverPort) which provides the base directory.
//
// Returns string which is the URL path for routing.
func (s *AnnotatorService) calculateBaseRoutePathWithResolver(
	sourcePath string,
	resolver resolver_domain.ResolverPort,
) string {
	baseDirectory := resolver.GetBaseDir()
	pagesDir := filepath.Join(baseDirectory, s.pathsConfig.PagesSourceDir)

	relPath, err := filepath.Rel(pagesDir, sourcePath)
	if err != nil {
		return pathSlash
	}

	urlPath := filepath.ToSlash(relPath)
	urlPath = strings.TrimSuffix(urlPath, ".pk")

	if urlPath == "index" {
		return pathSlash
	}
	if trimmed, found := strings.CutSuffix(urlPath, "/index"); found {
		return pathSlash + trimmed + pathSlash
	}

	if !strings.HasPrefix(urlPath, pathSlash) {
		urlPath = pathSlash + urlPath
	}

	return urlPath
}

// virtualiseModule creates a virtual module from the component graph.
//
// Takes componentGraph (*annotator_dto.ComponentGraph) which defines how components
// relate to each other.
// Takes entryPoints ([]annotator_dto.EntryPoint) which lists the starting points for the
// analysis.
// Takes options (*annotationOptions) which provides the resolver settings.
//
// Returns *annotator_dto.VirtualModule which contains the virtual module with source
// overlays.
// Returns error when collecting Go files fails or when creating the virtual module fails.
func (s *AnnotatorService) virtualiseModule(
	ctx context.Context,
	componentGraph *annotator_dto.ComponentGraph,
	entryPoints []annotator_dto.EntryPoint,
	options *annotationOptions,
) (*annotator_dto.VirtualModule, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "--- [STAGE 2/9] Starting: Module Virtualisation ---")

	resolver := s.getEffectiveResolver(options)
	originalGoFiles, err := s.collectOriginalGoFilesWithResolver(ctx, resolver, s.readerFor(options), options.goSourcePaths)
	if err != nil {
		return nil, fmt.Errorf("stage 2 (ModuleVirtualiser) failed to collect Go files: %w", err)
	}

	overlayGoFiles := goFilesForOverlay(s.readerFor(options), originalGoFiles)
	virtualModule, err := NewModuleVirtualiser(resolver, s.pathsConfig, withVirtualisationMemo(s.virtualisationMemo)).
		Virtualise(ctx, componentGraph, overlayGoFiles, entryPoints)
	if err == nil {
		virtualModule.GoSourceDigest = goSourceDigest(originalGoFiles)
		virtualModule.GoSourceHashes = goSourceHashes(originalGoFiles)
		s.counters.componentsVirtualised.Add(uint64(len(virtualModule.ComponentsByHash)))
	}
	if err != nil {
		return nil, fmt.Errorf("stage 2 (ModuleVirtualiser) failed: %w", err)
	}

	l.Internal(ctx, "--- [STAGE 2/9] Finished: Module Virtualisation ---", logger_domain.Int("overlay_files", len(virtualModule.SourceOverlay)))
	return virtualModule, nil
}

// initialiseTypeResolver prepares the type facts for the virtual module and creates a
// shared TypeResolver over them.
//
// The request takes its loader configuration from the single configuration producer for
// the effective resolver, so an override never reaches another build.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which contains the source overlay.
// Takes options (*annotationOptions) which provides the resolver override and the type
// universe key carried from the coordinator.
//
// Returns *TypeResolver which provides type information queries.
// Returns error when the type facts cannot be prepared.
func (s *AnnotatorService) initialiseTypeResolver(
	ctx context.Context,
	virtualModule *annotator_dto.VirtualModule,
	options *annotationOptions,
) (*TypeResolver, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "--- [STAGE 3/9] Starting: Type Inspection ---")

	inspector, typeFacts, err := s.typeInspector.PrepareTypes(ctx, s.typeBuildRequest(virtualModule, options))
	if err != nil {
		diagnostics := convertTypeInspectorErrorToDiagnostics(ctx, err, virtualModule, s.fsReader)
		if len(diagnostics) > 0 {
			l.Internal(ctx, "Converted Go compile errors to diagnostics", logger_domain.Int("count", len(diagnostics)))
			return nil, annotator_dto.NewSemanticError(diagnostics)
		}
		return nil, fmt.Errorf("stage 3 (TypeInspector) failed to build from virtual module: %w", err)
	}

	typeResolver := NewTypeResolver(inspector, virtualModule, s.collectionService)
	typeResolver.typeFacts = typeFacts
	s.counters.typeResolverBuilds.Add(1)
	l.Internal(ctx, "--- [STAGE 3/9] Finished: Type Inspection & Shared TypeResolver created ---")
	return typeResolver, nil
}

// typeBuildRequest assembles the type build request for a virtual module.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which supplies the overlay.
// Takes options (*annotationOptions) which supplies the resolver override and universe
// key.
//
// Returns *inspector_dto.TypeBuildRequest which is the request.
func (s *AnnotatorService) typeBuildRequest(virtualModule *annotator_dto.VirtualModule, options *annotationOptions) *inspector_dto.TypeBuildRequest {
	request := s.typeLoadRequest(options)
	request.Overlay = virtualModule.SourceOverlay
	request.GoSourceDigest = virtualModule.GoSourceDigest
	request.GoSourceHashes = virtualModule.GoSourceHashes
	return request
}

// typeLoadRequest returns a type build request carrying only the universe key and the
// loader configuration, before the module is virtualised.
//
// Takes options (*annotationOptions) which supply the universe and resolver.
//
// Returns *inspector_dto.TypeBuildRequest which has no overlay.
func (s *AnnotatorService) typeLoadRequest(options *annotationOptions) *inspector_dto.TypeBuildRequest {
	var universe inspector_dto.UniverseKey
	if options != nil {
		universe = options.typeUniverse
	}
	var loaderConfig inspector_dto.Config
	if resolver := s.getEffectiveResolver(options); resolver != nil && s.typeInspectorConfig != nil {
		loaderConfig = s.typeInspectorConfig(resolver.GetBaseDir(), resolver.GetModuleName())
	}
	return &inspector_dto.TypeBuildRequest{Overlay: nil, Universe: universe, GoSourceDigest: "", GoSourceHashes: nil, Config: loaderConfig}
}

// collectOriginalGoFilesWithResolver reads the project's Go sources.
//
// A coordinator request carries the Go source list its snapshot discovered, so the files
// are only read. Callers without a coordinator (tests, single-file tools) discover the
// list with the same source-set policy.
//
// Takes resolver (resolver_domain.ResolverPort) which provides the project root.
// Takes reader (FSReaderPort) which reads the files.
// Takes goSourcePaths ([]string) which is the request's Go source list, or nil when the
// caller supplied none.
//
// Returns map[string][]byte which contains the file paths and their contents.
// Returns error when discovery fails or a file cannot be read.
func (s *AnnotatorService) collectOriginalGoFilesWithResolver(
	ctx context.Context,
	resolver resolver_domain.ResolverPort,
	reader FSReaderPort,
	goSourcePaths []string,
) (map[string][]byte, error) {
	ctx, l := logger_domain.From(ctx, log)
	_, span, _ := l.Span(ctx, "AnnotatorService.collectOriginalGoFiles")
	defer span.End()

	if s.inMemoryMode {
		return make(map[string][]byte), nil
	}

	baseDirectory := resolver.GetBaseDir()
	if goSourcePaths == nil {
		discovered, err := discoverGoSourcePaths(s.goSourceTree, baseDirectory)
		if err != nil {
			return nil, fmt.Errorf("collecting Go files from %q: %w", baseDirectory, err)
		}
		goSourcePaths = discovered
	}

	goFiles := make(map[string][]byte, len(goSourcePaths))
	for _, path := range goSourcePaths {
		if err := readAndStoreGoFile(ctx, reader, path, goFiles); err != nil {
			return nil, err
		}
	}
	return goFiles, nil
}

// readerFor returns the reader a request reads sources through.
//
// Takes options (*annotationOptions) which may carry a per-request reader.
//
// Returns FSReaderPort which is that reader, or the service's reader.
func (s *AnnotatorService) readerFor(options *annotationOptions) FSReaderPort {
	if options != nil && options.sourceReader != nil {
		return options.sourceReader
	}
	return s.fsReader
}

// resolveChangedEntryPoints maps requested entry points to the component hashes that
// restrict annotation.
//
// Takes options (*annotationOptions) which is updated in place.
// Takes graph (*annotator_dto.ComponentGraph) which maps source paths to hashed names.
func (s *AnnotatorService) resolveChangedEntryPoints(ctx context.Context, options *annotationOptions, graph *annotator_dto.ComponentGraph) {
	if options.changedComponents != nil || len(options.changedEntryPoints) == 0 || graph == nil {
		return
	}
	ctx, l := logger_domain.From(ctx, log)

	resolver := s.getEffectiveResolver(options)
	changed := make(map[string]bool, len(options.changedEntryPoints))
	for _, entryPoint := range options.changedEntryPoints {
		path := entryPoint.Path
		if entryPoint.VirtualPageSource != nil && entryPoint.VirtualPageSource.TemplatePath != "" {
			path = entryPoint.VirtualPageSource.TemplatePath
		}
		if !filepath.IsAbs(path) {
			resolved, err := resolver.ResolvePKPath(ctx, path, "")
			if err != nil {
				continue
			}
			path = resolved
		}
		if hashedName, ok := graph.PathToHashedName[path]; ok {
			changed[hashedName] = true
		}
	}

	if len(changed) == 0 {
		l.Internal(ctx, "No changed entry point matched a component; annotating every component")
		return
	}
	l.Internal(ctx, "Scoped annotation to the changed entry points",
		logger_domain.Int("targeted_components", len(changed)),
		logger_domain.Int("total_components", len(graph.Components)))
	options.changedComponents = changed
}

// phase1ErrorDiagnostics recovers diagnostics from a failed introspection.
//
// Takes phase1Result (*Phase1IntrospectionResult) which may hold diagnostics.
// Takes phase1Err (error) which may wrap a SemanticError with fallback diagnostics.
//
// Returns []*ast_domain.Diagnostic which comes from phase1Result when it has diagnostics,
// otherwise from phase1Err, or is nil when neither supplies diagnostics.
func phase1ErrorDiagnostics(phase1Result *Phase1IntrospectionResult, phase1Err error) []*ast_domain.Diagnostic {
	if phase1Result != nil && len(phase1Result.Diagnostics) > 0 {
		return phase1Result.Diagnostics
	}
	if semanticErr, ok := errors.AsType[*annotator_dto.SemanticError](phase1Err); ok {
		return semanticErr.Diagnostics
	}
	return nil
}

// providerNotFoundDiagnostic builds a warning diagnostic for a collection component whose
// provider is not registered.
//
// Takes comp (*annotator_dto.ParsedComponent) which provides the source path and provider
// name for the diagnostic.
//
// Returns *ast_domain.Diagnostic which is a warning-severity diagnostic with code T153.
func providerNotFoundDiagnostic(comp *annotator_dto.ParsedComponent) *ast_domain.Diagnostic {
	return ast_domain.NewDiagnosticWithCode(
		ast_domain.Warning,
		fmt.Sprintf(
			"Collection provider %q is not registered. "+
				"Pages using p-collection with this provider will not be available. "+
				"To enable it, %s",
			comp.CollectionProvider,
			providerEnableHint(comp.CollectionProvider),
		),
		fmt.Sprintf("p-collection provider=%q", comp.CollectionProvider),
		annotator_dto.CodeCollectionProviderNotFound,
		ast_domain.Location{},
		comp.SourcePath,
	)
}

// providerEnableHint returns a user-facing hint for how to enable a given collection
// provider.
//
// Takes providerName (string) which is the name of the missing provider.
//
// Returns string which is the hint text.
func providerEnableHint(providerName string) string {
	switch providerName {
	case "markdown":
		return "pass piko.WithMarkdownParser(...) to piko.New()."
	default:
		return fmt.Sprintf("register a provider named %q with piko.New().", providerName)
	}
}

// WithGoSourceTree sets how the service opens a project's source tree to discover its Go
// sources when a request carries no Go source list.
//
// Takes openTree (func(baseDirectory string) sourceset_domain.SourceTreePort) which opens
// the tree rooted at a project directory through a read-only sandbox.
//
// Returns AnnotatorServiceOption which wires the discovery tree.
func WithGoSourceTree(openTree func(baseDirectory string) sourceset_domain.SourceTreePort) AnnotatorServiceOption {
	return func(opts *annotatorServiceOptions) {
		opts.goSourceTree = openTree
	}
}

// WithCompilationLogSandboxFactory sets the sandbox factory the compilation log store
// uses to create its log directory.
//
// Takes factory (safedisk.Factory) which creates the log directory sandbox.
//
// Returns AnnotatorServiceOption which configures the compilation log store.
func WithCompilationLogSandboxFactory(factory safedisk.Factory) AnnotatorServiceOption {
	return func(opts *annotatorServiceOptions) {
		opts.compilationLogSandboxFactory = factory
	}
}

// WithFaultTolerance enables fault-tolerant mode for the annotator.
//
// In fault-tolerant mode, the annotator keeps processing code even when it finds errors.
// This lets LSP features work on valid parts of the code. Without this option, the
// annotator stops at the first error (generator mode).
//
// Returns AnnotationOption which sets up the annotator for fault tolerance.
func WithFaultTolerance() AnnotationOption {
	return func(opts *annotationOptions) {
		opts.faultTolerant = true
	}
}

// WithResolver sets a custom resolver for this request, replacing the default.
//
// Use this in LSP mode to provide a resolver that has been set up for the specific
// project being checked.
//
// Takes resolver (resolver_domain.ResolverPort) which provides path resolution for the
// current request.
//
// Returns AnnotationOption which configures the resolver for the request.
func WithResolver(resolver resolver_domain.ResolverPort) AnnotationOption {
	return func(opts *annotationOptions) {
		opts.resolver = resolver
	}
}

// WithEditorScopes records scope frames for the components an editor request annotates.
//
// Returns AnnotationOption which enables recording.
func WithEditorScopes() AnnotationOption {
	return func(opts *annotationOptions) {
		opts.recordEditorScopes = true
	}
}

// WithGoSourcePaths supplies the project's Go sources, discovered once by the
// coordinator, so annotation reads them without walking the project again.
//
// Takes paths ([]string) which are the absolute Go source paths.
//
// Returns AnnotationOption which records the list.
func WithGoSourcePaths(paths []string) AnnotationOption {
	return func(opts *annotationOptions) {
		opts.goSourcePaths = paths
	}
}

// WithTypeUniverse carries the request's type universe key, computed once by the
// coordinator, into the type build so it is not recomputed.
//
// Takes key (inspector_dto.UniverseKey) which is the request's universe key.
//
// Returns AnnotationOption which records the key.
func WithTypeUniverse(key inspector_dto.UniverseKey) AnnotationOption {
	return func(opts *annotationOptions) {
		opts.typeUniverse = key
	}
}

// WithSourceReader makes this request read source files through reader instead of the
// service's reader.
//
// Takes reader (FSReaderPort) which reads the sources, typically a per-build snapshot.
//
// Returns AnnotationOption which applies it.
func WithSourceReader(reader FSReaderPort) AnnotationOption {
	return func(opts *annotationOptions) {
		opts.sourceReader = reader
	}
}

// WithUnchangedSinceCached skips refreshing components known to match the cached content.
//
// Report a component as unchanged only when its cached template, styles and translations
// are current.
//
// Takes unchanged (func(path string) bool) which reports whether a component file is
// known to be unchanged since the cached introspection was taken.
//
// Returns AnnotationOption which applies it.
func WithUnchangedSinceCached(unchanged func(path string) bool) AnnotationOption {
	return func(opts *annotationOptions) {
		opts.unchangedSinceCached = unchanged
	}
}

// WithChangedComponents limits a fast-path rebuild to only the specified components
// (identified by their hashed names).
//
// Components not in this set are skipped during template refresh, annotation, and
// artefact generation. This dramatically reduces rebuild time when only a small subset of
// components are affected by a file change.
//
// When this option is not provided, all components are processed (existing behaviour).
//
// Takes hashedNames ([]string) which lists the hashed names of components that need
// rebuilding (the changed file plus its transitive dependents).
//
// Returns AnnotationOption which scopes the rebuild to the given components.
func WithChangedComponents(hashedNames []string) AnnotationOption {
	return func(opts *annotationOptions) {
		opts.changedComponents = make(map[string]bool, len(hashedNames))
		for _, name := range hashedNames {
			opts.changedComponents[name] = true
		}
	}
}

// WithChangedEntryPoints restricts annotation while retaining type introspection for the
// full project.
//
// If no requested entry point matches the component graph, every component is annotated.
//
// Takes entryPoints ([]annotator_dto.EntryPoint) which lists the entry points to
// annotate.
//
// Returns AnnotationOption which scopes annotation to those entry points.
func WithChangedEntryPoints(entryPoints []annotator_dto.EntryPoint) AnnotationOption {
	return func(opts *annotationOptions) {
		opts.changedEntryPoints = entryPoints
	}
}

// newPhase1Result creates a Phase1IntrospectionResult with fields in a set order.
//
// Takes graph (*annotator_dto.ComponentGraph) which provides the component dependency
// graph.
// Takes vm (*annotator_dto.VirtualModule) which represents the virtual module.
// Takes tr (*TypeResolver) which resolves type information.
// Takes diagnostics ([]*ast_domain.Diagnostic) which contains any diagnostics found.
//
// Returns *Phase1IntrospectionResult which is the assembled result.
func newPhase1Result(
	graph *annotator_dto.ComponentGraph,
	vm *annotator_dto.VirtualModule,
	tr *TypeResolver,
	diagnostics []*ast_domain.Diagnostic,
) *Phase1IntrospectionResult {
	return &Phase1IntrospectionResult{
		ComponentGraph: graph,
		VirtualModule:  vm,
		TypeResolver:   tr,
		Diagnostics:    diagnostics,
	}
}

// readAndStoreGoFile reads a Go source file and stores it in the given map.
//
// Takes reader (FSReaderPort) which provides file system read access.
// Takes path (string) which is the path of the file to read.
// Takes goFiles (map[string][]byte) which holds file contents by path.
//
// Returns error when the file cannot be read.
func readAndStoreGoFile(ctx context.Context, reader FSReaderPort, path string, goFiles map[string][]byte) error {
	content, err := reader.ReadFile(ctx, path)
	if err != nil {
		return fmt.Errorf("failed to read go source file '%s': %w", path, err)
	}
	goFiles[path] = content
	return nil
}

// severeAnnotationError reports the severe errors met while collecting per-component
// annotation results, together with any error diagnostics, so the real cause is never
// replaced by an empty semantic error summary.
//
// Takes severeErrors ([]error) which are the collection failures. It must not be empty.
// Takes diagnostics ([]*ast_domain.Diagnostic) which are the diagnostics gathered so far.
//
// Returns error which wraps every severe error and, when the diagnostics hold errors, a
// *SemanticError carrying them.
func severeAnnotationError(severeErrors []error, diagnostics []*ast_domain.Diagnostic) error {
	severeErr := fmt.Errorf("per-component annotation failed: %w", errors.Join(severeErrors...))
	if !ast_domain.HasErrors(diagnostics) {
		return severeErr
	}
	return errors.Join(severeErr, annotator_dto.NewSemanticError(diagnostics))
}

// getMainComponent finds the main virtual component for an annotation result. This is a
// key helper for reading the output of the annotation pipeline.
//
// Takes result (*annotator_dto.AnnotationResult) which holds the annotated AST and
// virtual module data to search.
//
// Returns *annotator_dto.VirtualComponent which is the found main component.
// Returns error when result is nil, required fields are missing, or internal data is not
// consistent.
func getMainComponent(result *annotator_dto.AnnotationResult) (*annotator_dto.VirtualComponent, error) {
	if result == nil || result.VirtualModule == nil {
		return nil, errors.New("internal error: result or its virtual module is nil")
	}

	if result.AnnotatedAST == nil || result.AnnotatedAST.SourcePath == nil {
		return nil, errors.New("internal error: annotation result for a component is missing its AST or source path")
	}

	sourcePath := *result.AnnotatedAST.SourcePath
	hashedName, ok := result.VirtualModule.Graph.PathToHashedName[sourcePath]
	if !ok {
		return nil, fmt.Errorf("internal error: inconsistency, could not find hash for source path '%s'", sourcePath)
	}

	vc, ok := result.VirtualModule.ComponentsByHash[hashedName]
	if !ok {
		return nil, fmt.Errorf("internal error: inconsistency, could not find virtual component for hash '%s'", hashedName)
	}

	return vc, nil
}
