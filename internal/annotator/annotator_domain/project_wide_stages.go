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

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

// ProjectWideStagesPort checks references and aggregates assets across a complete
// project's component results.
//
// Callers can combine cached and fresh results. These checks leave each component's
// annotated AST unchanged.
type ProjectWideStagesPort interface {
	// CompleteProjectResult runs the project-wide stages over every component of the
	// result's virtual module, removes duplicate diagnostics and decides the error.
	//
	// The stages only read the component results, so their ASTs may be shared with other
	// readers.
	//
	// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the component
	// results and their diagnostics. It receives the project-wide diagnostics and assets.
	// Takes faultTolerant (bool) which keeps errors as diagnostics instead of failing.
	//
	// Returns error which is a SemanticError when the result has errors and faultTolerant is
	// false.
	CompleteProjectResult(ctx context.Context, result *annotator_dto.ProjectAnnotationResult, faultTolerant bool) error
}

var (
	_ ProjectWideStagesPort = (*AnnotatorService)(nil)
)

// WithDeferredCompletion annotates only the named components and leaves the project-wide
// stages and the error decision to the caller.
//
// The fast-path refresh still considers every component, so the returned snapshot is
// current. The caller merges the result with its other component results and completes it
// through ProjectWideStagesPort.CompleteProjectResult.
//
// Takes hashedNames ([]string) which lists the components to annotate.
//
// Returns AnnotationOption which applies the setting.
func WithDeferredCompletion(hashedNames []string) AnnotationOption {
	return func(o *annotationOptions) {
		o.annotateOnly = make(map[string]bool, len(hashedNames))
		for _, name := range hashedNames {
			o.annotateOnly[name] = true
		}
		o.deferCompletion = true
	}
}

// EntryReusePlanner chooses, once introspection has built the virtual module and its type
// facts, the components a full build annotates. The caller supplies the others and
// completes the result through ProjectWideStagesPort.CompleteProjectResult.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which holds every component.
// Takes typeFacts (annotator_dto.TypeFacts) which are the build's type facts.
//
// Returns []string which lists the components to annotate.
// Returns bool which is false to annotate every component and complete the result as
// usual.
type EntryReusePlanner func(
	ctx context.Context,
	virtualModule *annotator_dto.VirtualModule,
	typeFacts annotator_dto.TypeFacts,
) ([]string, bool)

// WithEntryReusePlanner lets a full build annotate only the components the planner
// chooses, deferring completion to the caller as WithDeferredCompletion does.
//
// The planner is consulted only for unscoped, non-editor builds whose introspection
// reported no diagnostics, since a composed result could not carry them.
//
// Takes planner (EntryReusePlanner) which chooses the components.
//
// Returns AnnotationOption which applies the setting.
func WithEntryReusePlanner(planner EntryReusePlanner) AnnotationOption {
	return func(o *annotationOptions) {
		o.entryReusePlanner = planner
	}
}

// applyEntryReusePlanner restricts annotation to the components selected for this build.
//
// Takes options (*annotationOptions) which hold the planner and receive the scope.
// Takes phase1Result (*Phase1IntrospectionResult) which holds the introspection outputs.
func applyEntryReusePlanner(ctx context.Context, options *annotationOptions, phase1Result *Phase1IntrospectionResult) {
	if options.entryReusePlanner == nil || phase1Result == nil || phase1Result.VirtualModule == nil || phase1Result.TypeResolver == nil {
		return
	}
	if options.changedComponents != nil || options.annotateOnly != nil || options.recordEditorScopes || len(phase1Result.Diagnostics) > 0 {
		return
	}
	annotate, ok := options.entryReusePlanner(ctx, phase1Result.VirtualModule, phase1Result.TypeResolver.TypeFacts())
	if !ok {
		return
	}
	WithDeferredCompletion(annotate)(options)
}

// CompleteProjectResult runs the project-wide stages over a merged project result.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which holds every component's
// result and diagnostics.
// Takes faultTolerant (bool) which keeps errors as diagnostics instead of failing.
//
// Returns error which is a SemanticError when errors remain and faultTolerant is false.
func (s *AnnotatorService) CompleteProjectResult(
	ctx context.Context,
	result *annotator_dto.ProjectAnnotationResult,
	faultTolerant bool,
) error {
	if result == nil || result.VirtualModule == nil {
		return nil
	}
	s.runProjectWideStages(ctx, result, result.VirtualModule.ComponentsByHash)
	options := &annotationOptions{}
	options.faultTolerant = faultTolerant
	_, _, err := handlePhase2Completion(ctx, result, s.logStore, options)
	return err
}

// componentsToAnnotate selects the components to annotate.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which holds every component.
// Takes options (*annotationOptions) which may scope the run.
//
// Returns map[string]*annotator_dto.VirtualComponent which holds the selected components
// by hashed name.
func componentsToAnnotate(
	ctx context.Context,
	virtualModule *annotator_dto.VirtualModule,
	options *annotationOptions,
) map[string]*annotator_dto.VirtualComponent {
	scope := options.changedComponents
	if scope == nil {
		scope = options.annotateOnly
	}
	if scope == nil {
		return virtualModule.ComponentsByHash
	}
	filtered := make(map[string]*annotator_dto.VirtualComponent, len(scope))
	for name, component := range virtualModule.ComponentsByHash {
		if scope[name] {
			filtered[name] = component
		}
	}
	_, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Scoped phase 2 annotation to selected components",
		logger_domain.Int("total_components", len(virtualModule.ComponentsByHash)),
		logger_domain.Int("targeted_components", len(filtered)))
	return filtered
}

// runProjectWideStages runs the stages that need every component's annotation result.
// These are the unresolved reference checks and asset aggregation.
//
// Takes finalResult (*annotator_dto.ProjectAnnotationResult) which holds the component
// results and receives the diagnostics and assets found.
// Takes annotatedComponents (map[string]*annotator_dto.VirtualComponent) which are the
// components whose references are checked.
func (s *AnnotatorService) runProjectWideStages(
	ctx context.Context,
	finalResult *annotator_dto.ProjectAnnotationResult,
	annotatedComponents map[string]*annotator_dto.VirtualComponent,
) {
	finalResult.AllDiagnostics = append(finalResult.AllDiagnostics, checkUnresolvedReferences(
		ctx, finalResult.VirtualModule, annotatedComponents, finalResult.ComponentResults, s.pathsConfig.PartialsSourceDir)...)
	runAssetAggregation(ctx, finalResult)
}

// runAssetAggregation gathers assets from all components into a single manifest.
//
// Takes finalResult (*annotator_dto.ProjectAnnotationResult) which holds component
// results and receives the final asset manifest.
func runAssetAggregation(
	ctx context.Context,
	finalResult *annotator_dto.ProjectAnnotationResult,
) {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "--- [STAGE 9/9] Starting: Project-Wide Asset Aggregation ---")

	allResultsSlice := make([]*annotator_dto.AnnotationResult, 0, len(finalResult.ComponentResults))
	for _, result := range finalResult.ComponentResults {
		allResultsSlice = append(allResultsSlice, result)
	}

	finalResult.FinalAssetManifest = AggregateProjectAssets(allResultsSlice)
	l.Internal(ctx, "--- [STAGE 9/9] Finished: Asset Aggregation ---",
		logger_domain.Int("unique_assets_found", len(finalResult.FinalAssetManifest)))
}
