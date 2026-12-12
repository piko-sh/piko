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
	"path/filepath"
	"runtime/debug"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/logger/logger_domain"
)

// annotationWorkerConfig holds settings for annotation workers.
type annotationWorkerConfig struct {
	// componentGraph holds the dependency graph used during analysis.
	componentGraph *annotator_dto.ComponentGraph

	// virtualModule is the virtual module being processed.
	virtualModule *annotator_dto.VirtualModule

	// publishedModule holds the working virtual module or its fork with released templates.
	publishedModule *annotator_dto.VirtualModule

	// typeResolver provides type information for annotations.
	typeResolver *TypeResolver

	// actions maps action names to their info providers.
	actions map[string]ActionInfoProvider

	// options holds the settings for annotation processing.
	options *annotationOptions

	// analysis holds the facts derived once for the whole run.
	analysis *buildAnalysisContext

	// interner shares annotation content across the run's finished trees, or nil to leave
	// them as annotated.
	interner *annotationInterner
}

// annotationJobResult holds the outcome of processing an annotation job.
type annotationJobResult struct {
	// result holds the annotation output for this job; nil if the job failed.
	result *annotator_dto.AnnotationResult

	// sourcePath identifies the annotated component, or empty for a run-wide failure.
	sourcePath string

	// diagnostics holds the lint issues found for this annotation job.
	diagnostics []*ast_domain.Diagnostic
}

// processAnnotationJob annotates one component under its compilation log session and
// returns the result.
//
// Takes vc (*annotator_dto.VirtualComponent) which is the component to annotate.
// Takes config (*annotationWorkerConfig) which provides the worker settings.
//
// Returns *annotationJobResult which contains the result or error details.
func (s *AnnotatorService) processAnnotationJob(
	ctx context.Context,
	vc *annotator_dto.VirtualComponent,
	config *annotationWorkerConfig,
) *annotationJobResult {
	ctx = s.withComponentLogSession(ctx, vc)
	pipeline := &componentAnnotationPipeline{
		service:            s,
		vc:                 vc,
		componentGraph:     config.componentGraph,
		virtualModule:      config.virtualModule,
		typeResolver:       config.typeResolver,
		actions:            config.actions,
		options:            config.options,
		analysis:           config.analysis,
		diagnostics:        nil,
		componentRegistry:  s.componentRegistry,
		importedStylePaths: nil,
	}
	compResult, compDiags, err := pipeline.run(ctx)

	if err != nil {
		return s.createErrorJobResult(ctx, vc, err)
	}
	if compResult != nil {
		ast_domain.ClearLoopItemMarks(compResult.AnnotatedAST)
	}
	recordTreeFacts(compResult, vc)

	return &annotationJobResult{
		result:      compResult,
		diagnostics: compDiags,
		sourcePath:  vc.Source.SourcePath,
	}
}

// createErrorJobResult creates a job result for a failed annotation.
//
// Takes vc (*annotator_dto.VirtualComponent) which is the component that failed.
// Takes err (error) which is the error that occurred.
//
// Returns *annotationJobResult which holds the error details and a nil result.
func (*AnnotatorService) createErrorJobResult(
	ctx context.Context,
	vc *annotator_dto.VirtualComponent,
	err error,
) *annotationJobResult {
	_, l := logger_domain.From(ctx, log)
	errorDiag := fatalAnnotationDiagnostic(err, vc.Source.SourcePath)
	l.Error(ctx, "Component annotation failed, continuing with others",
		logger_domain.String("component", vc.Source.SourcePath),
		logger_domain.Error(err))

	return &annotationJobResult{
		result:      nil,
		diagnostics: []*ast_domain.Diagnostic{errorDiag},
		sourcePath:  vc.Source.SourcePath,
	}
}

// withComponentLogSession starts a component's compilation log session.
//
// Takes vc (*annotator_dto.VirtualComponent) which is the component being annotated.
//
// Returns context.Context which is derived from ctx and carries the session logger.
func (s *AnnotatorService) withComponentLogSession(ctx context.Context, vc *annotator_dto.VirtualComponent) context.Context {
	relPath, err := filepath.Rel(s.resolver.GetBaseDir(), vc.Source.SourcePath)
	if err != nil {
		relPath = vc.Source.SourcePath
	}

	return logger_domain.WithLogger(ctx, s.logStore.StartSession(ctx, vc.Source.SourcePath, relPath))
}

// runAnnotationWorkerPool annotates components in parallel.
//
// A component panic yields a fatal diagnostic for that component. If the group stops
// early, the channel also delivers a diagnostic for the incomplete run.
//
// Takes components (map[string]*annotator_dto.VirtualComponent) which lists the
// components to annotate.
// Takes config (*annotationWorkerConfig) which sets worker behaviour.
//
// Returns <-chan *annotationJobResult which delivers results until the workers finish.
//
// Concurrency: Each task holds a budget slot. The pool submits tasks in hashed-name
// order, with components requested by sinks first. The channel closes after all workers
// return.
func (s *AnnotatorService) runAnnotationWorkerPool(
	ctx context.Context,
	components map[string]*annotator_dto.VirtualComponent,
	config *annotationWorkerConfig,
) <-chan *annotationJobResult {
	results := make(chan *annotationJobResult, len(components)+1)
	group, groupCtx := s.workBudget.NewGroup(ctx)

	go func() {
		for _, vc := range config.options.streamOrder(components) {
			group.Go(groupCtx, func(taskCtx context.Context) error {
				if taskCtx.Err() != nil {
					return context.Cause(taskCtx)
				}
				jobResult := s.processAnnotationJobRecovering(taskCtx, vc, config)
				config.publishResult(jobResult)
				config.freezeResult(jobResult)
				config.options.streamAnnotatedComponent(taskCtx, vc, jobResult)
				config.options.releaseUnretainedTree(vc, jobResult)
				results <- jobResult
				return nil
			})
		}
		if err := group.Wait(); err != nil {
			results <- annotationPoolFailureResult(err)
		}
		close(results)
	}()

	return results
}

// publishResult points a finished component's result at the published module, before the
// result is shared with any sink.
//
// Takes jobResult (*annotationJobResult) which holds the component's result, if any.
func (c *annotationWorkerConfig) publishResult(jobResult *annotationJobResult) {
	if c == nil || c.publishedModule == nil || jobResult == nil || jobResult.result == nil {
		return
	}
	if jobResult.result.VirtualModule == c.virtualModule {
		jobResult.result.VirtualModule = c.publishedModule
	}
}

// freezeResult interns the tree of a finished component, after which it is read-only.
//
// Takes jobResult (*annotationJobResult) which holds the component's result, if any.
func (c *annotationWorkerConfig) freezeResult(jobResult *annotationJobResult) {
	if c == nil || jobResult == nil || jobResult.result == nil {
		return
	}
	c.interner.freeze(jobResult.result.AnnotatedAST)
}

// processAnnotationJobRecovering annotates one component, turning a panic into a fatal
// diagnostic for that component so the other components are still annotated.
//
// Takes vc (*annotator_dto.VirtualComponent) which is the component to annotate.
// Takes config (*annotationWorkerConfig) which provides the worker settings.
//
// Returns jobResult (*annotationJobResult) which holds the result, or a nil result and a
// fatal diagnostic when the annotation panicked.
func (s *AnnotatorService) processAnnotationJobRecovering(
	ctx context.Context,
	vc *annotator_dto.VirtualComponent,
	config *annotationWorkerConfig,
) (jobResult *annotationJobResult) {
	defer func() {
		if recovered := recover(); recovered != nil {
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "Recovered from a panic while annotating a component",
				logger_domain.String("component", vc.Source.SourcePath),
				logger_domain.String("recovered", fmt.Sprint(recovered)),
				logger_domain.String("stack", string(debug.Stack())))
			jobResult = &annotationJobResult{
				result:      nil,
				diagnostics: []*ast_domain.Diagnostic{fatalAnnotationDiagnostic(fmt.Errorf("annotation panicked: %v", recovered), vc.Source.SourcePath)},
				sourcePath:  vc.Source.SourcePath,
			}
		}
	}()
	return s.processAnnotationJob(ctx, vc, config)
}

// annotationPoolFailureResult reports that the annotation run stopped before every
// component was annotated.
//
// Takes err (error) which is the cancellation cause that stopped the run.
//
// Returns *annotationJobResult which carries a nil result and one error diagnostic.
func annotationPoolFailureResult(err error) *annotationJobResult {
	return &annotationJobResult{
		result:      nil,
		diagnostics: []*ast_domain.Diagnostic{fatalAnnotationDiagnostic(fmt.Errorf("annotation stopped before every component was annotated: %w", err), "")},
		sourcePath:  "",
	}
}

// fatalAnnotationDiagnostic builds the error diagnostic reported for a component whose
// annotation failed.
//
// Takes err (error) which is the failure.
// Takes sourcePath (string) which identifies the component, or is empty for a run-wide
// failure.
//
// Returns *ast_domain.Diagnostic which is placed at the start of the component.
func fatalAnnotationDiagnostic(err error, sourcePath string) *ast_domain.Diagnostic {
	return ast_domain.NewDiagnosticWithCode(
		ast_domain.Error,
		fmt.Sprintf("Fatal error during annotation: %v", err),
		"",
		annotator_dto.CodeFatalAnnotationError,
		ast_domain.Location{Line: 1, Column: 1},
		sourcePath,
	)
}

// buildActionsFromManifest converts an ActionManifest into a map of ActionInfoProvider
// for use in semantic analysis. This enables auto-discovery of actions without requiring
// callers to pass an explicit actions map.
//
// Takes manifest (*annotator_dto.ActionManifest) which contains discovered actions.
//
// Returns map[string]ActionInfoProvider which maps action names to their info.
func buildActionsFromManifest(manifest *annotator_dto.ActionManifest) map[string]ActionInfoProvider {
	if manifest == nil || len(manifest.Actions) == 0 {
		return nil
	}

	actions := make(map[string]ActionInfoProvider, len(manifest.Actions))
	for i := range manifest.Actions {
		action := &manifest.Actions[i]
		actions[action.Name] = action
	}
	return actions
}

// aggregateAnnotationResults collects results from the results channel and stores them in
// the final result.
//
// Takes resultsChan (<-chan *annotationJobResult) which provides annotation job results
// to collect.
// Takes finalResult (*annotator_dto.ProjectAnnotationResult) which receives the collected
// diagnostics and component results.
//
// Returns []error which contains serious errors found during collection.
func aggregateAnnotationResults(
	resultsChan <-chan *annotationJobResult,
	finalResult *annotator_dto.ProjectAnnotationResult,
) []error {
	severeErrors := make([]error, 0)

	for jobResult := range resultsChan {
		finalResult.AllDiagnostics = append(finalResult.AllDiagnostics, jobResult.diagnostics...)

		if jobResult.result == nil {
			continue
		}

		mainComponent, err := mainComponentOf(jobResult)
		if err != nil {
			severeErrors = append(severeErrors, fmt.Errorf("annotating component %q: %w", jobResult.sourcePath, err))
			continue
		}
		finalResult.ComponentResults[mainComponent.HashedName] = jobResult.result
	}

	return severeErrors
}

// mainComponentOf finds a result's virtual component by template source path, falling
// back to the job's path after tree release.
//
// Takes jobResult (*annotationJobResult) which holds a non-nil result.
//
// Returns *annotator_dto.VirtualComponent which is the component.
// Returns error when the result cannot be matched to a component.
func mainComponentOf(jobResult *annotationJobResult) (*annotator_dto.VirtualComponent, error) {
	if !jobResult.result.TreeReleased {
		return getMainComponent(jobResult.result)
	}
	virtualModule := jobResult.result.VirtualModule
	if virtualModule == nil || virtualModule.Graph == nil {
		return nil, errors.New("internal error: released result has no virtual module")
	}
	hashedName, ok := virtualModule.Graph.PathToHashedName[jobResult.sourcePath]
	if !ok {
		return nil, fmt.Errorf("internal error: inconsistency, could not find hash for source path '%s'", jobResult.sourcePath)
	}
	component, ok := virtualModule.ComponentsByHash[hashedName]
	if !ok {
		return nil, fmt.Errorf("internal error: inconsistency, could not find virtual component for hash '%s'", hashedName)
	}
	return component, nil
}

// handlePhase2Completion returns annotation results and reports build errors according to
// the fault-tolerance setting.
//
// Takes finalResult (*annotator_dto.ProjectAnnotationResult) which contains the
// annotation results to check.
// Takes logStore (*CompilationLogStore) which holds build log entries.
// Takes options (*annotationOptions) which controls fault tolerance behaviour.
//
// Returns *annotator_dto.ProjectAnnotationResult which is the processed result with
// duplicate diagnostics removed.
// Returns *CompilationLogStore which is the unchanged log store.
// Returns error when there are build errors and fault tolerance is off.
func handlePhase2Completion(
	ctx context.Context,
	finalResult *annotator_dto.ProjectAnnotationResult,
	logStore *CompilationLogStore,
	options *annotationOptions,
) (*annotator_dto.ProjectAnnotationResult, *CompilationLogStore, error) {
	ctx, l := logger_domain.From(ctx, log)
	finalResult.AllDiagnostics = ast_domain.DeduplicateDiagnostics(finalResult.AllDiagnostics)

	if ast_domain.HasErrors(finalResult.AllDiagnostics) {
		if options.faultTolerant {
			l.Warn(ctx, "Compilation has errors, but returning partial results for LSP",
				logger_domain.Int("error_count", len(finalResult.AllDiagnostics)))
			return finalResult, logStore, nil
		}
		l.Error(ctx, "Compilation failed with errors during per-component annotation.")
		return finalResult, logStore, annotator_dto.NewSemanticError(finalResult.AllDiagnostics)
	}

	l.Internal(ctx, "All project components annotated successfully.")
	return finalResult, logStore, nil
}
