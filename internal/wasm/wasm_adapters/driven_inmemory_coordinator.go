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

package wasm_adapters

import (
	"context"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/generator/generator_domain"
)

// InMemoryCoordinator annotates each playground request on demand.
type InMemoryCoordinator struct {
	// annotator provides the annotation service for the project.
	annotator annotator_domain.AnnotatorPort
}

var (
	_ generator_domain.AnnotationProvider = (*InMemoryCoordinator)(nil)
)

// NewInMemoryCoordinator creates a new in-memory coordinator.
//
// Takes annotator (annotator_domain.AnnotatorPort) which provides annotation.
//
// Returns *InMemoryCoordinator which is ready for use.
func NewInMemoryCoordinator(annotator annotator_domain.AnnotatorPort) *InMemoryCoordinator {
	return &InMemoryCoordinator{
		annotator: annotator,
	}
}

// LastResultOrBuild annotates the requested entry points on every call.
//
// Takes request (coordinator_dto.PreparedRequest) which names the entry points.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the result.
// Returns error when annotation fails.
func (c *InMemoryCoordinator) LastResultOrBuild(
	ctx context.Context,
	request coordinator_dto.PreparedRequest,
) (*annotator_dto.ProjectAnnotationResult, error) {
	result, _, err := c.annotator.AnnotateProject(ctx, request.EntryPoints(), nil)
	return result, err
}
