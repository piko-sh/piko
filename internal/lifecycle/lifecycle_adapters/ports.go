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

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/generator/generator_domain"
)

// ArtefactEmitter produces component artefacts for the interpreted runner.
type ArtefactEmitter interface {
	// Emit returns the artefacts of a build result.
	//
	// Takes result (*annotator_dto.ProjectAnnotationResult) which is the build result.
	// Takes generation (coordinator_dto.BuildGeneration) which identifies the build.
	//
	// Returns []*generator_domain.EmittedComponent which holds the artefacts.
	// Returns error when emission fails.
	Emit(ctx context.Context, result *annotator_dto.ProjectAnnotationResult, generation coordinator_dto.BuildGeneration) ([]*generator_domain.EmittedComponent, error)
}
