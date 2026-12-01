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

package coordinator_domain

import (
	"context"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

// generationSource is the part of the coordinator an editor analysis is served from.
type generationSource interface {
	// GetOrBuildGeneration retrieves or builds the annotation result with its generation.
	//
	// Takes request (coordinator_dto.PreparedRequest) which describes the build.
	//
	// Returns coordinator_dto.BuildOutcome which holds the result and its generation.
	// Returns error when the build fails or is cancelled.
	GetOrBuildGeneration(ctx context.Context, request coordinator_dto.PreparedRequest) (coordinator_dto.BuildOutcome, error)
}

// EditorAnalysisBuilder returns full or targeted editor analyses for a module.
type EditorAnalysisBuilder struct {
	// coordinator builds or serves the annotation results.
	coordinator generationSource
}

// NewEditorAnalysisBuilder creates the editor origin operation over a coordinator.
//
// Takes coordinator (CoordinatorService) which builds the results.
//
// Returns *EditorAnalysisBuilder which serves editor analyses.
func NewEditorAnalysisBuilder(coordinator CoordinatorService) *EditorAnalysisBuilder {
	return &EditorAnalysisBuilder{coordinator: coordinator}
}

// BuildEditorAnalysis retrieves or builds an editor request's analysis.
//
// A fault-tolerant build that reports errors still returns its partial analysis with the
// error.
//
// Takes request (coordinator_dto.PreparedRequest) which must be an editor request.
//
// Returns *annotator_dto.EditorAnalysis which is the module's analysis, or nil when the
// build produced no result.
// Returns error when the request is not an editor request, or the build fails or is
// cancelled.
func (b *EditorAnalysisBuilder) BuildEditorAnalysis(
	ctx context.Context,
	request coordinator_dto.PreparedRequest,
) (*annotator_dto.EditorAnalysis, error) {
	buildRequest := request.BuildRequest()
	kind := buildRequest.RequestKind()
	if !kind.IsEditor() {
		return nil, errNotEditorRequest
	}
	outcome, err := b.coordinator.GetOrBuildGeneration(ctx, request)
	if outcome.Result == nil {
		return nil, err
	}
	moduleRoot := ""
	if buildRequest.Resolver != nil {
		moduleRoot = buildRequest.Resolver.GetBaseDir()
	}
	return annotator_domain.AssembleEditorAnalysis(outcome.Result, annotator_domain.EditorAnalysisScope{
		ModuleRoot: moduleRoot,
		Generation: outcome.Generation.Seq,
		IsDelta:    !kind.CoversProject(),
	}), err
}
