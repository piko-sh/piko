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

package lifecycle_domain

import (
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

// GenerationUpdate is one build result offered to the publisher.
type GenerationUpdate struct {
	// Result is the annotated build.
	Result *annotator_dto.ProjectAnnotationResult

	// ChangedPaths lists the components rebuilt by a targeted update and is nil for a full
	// update.
	ChangedPaths []string

	// Generation is the build's place in start order.
	Generation coordinator_dto.BuildGeneration

	// Targeted is true when Result covers only the rebuilt components.
	Targeted bool

	// ReloadRoutes asks a targeted build to rebuild the router too, so a new page becomes
	// routable.
	ReloadRoutes bool
}

// PublishOutcome reports what Publish did with an update.
type PublishOutcome struct {
	// Applied is true when the update reached the runner.
	Applied bool

	// Superseded is true when the update was dropped because a newer generation was already
	// applied.
	Superseded bool

	// NeedsFullRebuild reports whether a dropped update may contain changes that still need
	// a full rebuild.
	NeedsFullRebuild bool
}

// preparedRoutes is a router built for a generation, not yet serving.
type preparedRoutes struct {
	// commit installs the prepared router when a route change is pending.
	commit RouteCommit
}

// discard releases the router if it was not committed.
func (p preparedRoutes) discard() {
	if p.commit != nil {
		p.commit.Discard()
	}
}

// NewFullUpdate offers a full build for publication.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which supplies the full project's
// annotation output.
// Takes generation (coordinator_dto.BuildGeneration) which is its generation.
//
// Returns GenerationUpdate which requests publication of the full build and its routes.
func NewFullUpdate(result *annotator_dto.ProjectAnnotationResult, generation coordinator_dto.BuildGeneration) GenerationUpdate {
	return GenerationUpdate{
		Result:       result,
		ChangedPaths: nil,
		Generation:   generation,
		Targeted:     false,
		ReloadRoutes: true,
	}
}

// newTargetedUpdate offers a targeted build for publication.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which supplies the changed
// components' annotation output.
// Takes generation (coordinator_dto.BuildGeneration) which is its generation.
// Takes changedPaths ([]string) which lists the rebuilt components.
// Takes reloadRoutes (bool) which asks for a router rebuild.
//
// Returns GenerationUpdate which requests publication of the changed components.
func newTargetedUpdate(
	result *annotator_dto.ProjectAnnotationResult,
	generation coordinator_dto.BuildGeneration,
	changedPaths []string,
	reloadRoutes bool,
) GenerationUpdate {
	return GenerationUpdate{
		Result:       result,
		ChangedPaths: changedPaths,
		Generation:   generation,
		Targeted:     true,
		ReloadRoutes: reloadRoutes,
	}
}
