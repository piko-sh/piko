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

	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

// buildGenerationKey is the context key carrying the generation of the running build.
type buildGenerationKey struct{}

// startGeneration assigns a sequence number before the build takes its source snapshot.
//
// Takes request (*coordinator_dto.BuildRequest) which is the build being started.
//
// Returns coordinator_dto.BuildGeneration which is the build's generation.
func (s *coordinatorService) startGeneration(request *coordinator_dto.BuildRequest) coordinator_dto.BuildGeneration {
	return coordinator_dto.BuildGeneration{
		Seq:  s.generationSeq.Add(1),
		Kind: request.RequestKind(),
	}
}

// withBuildGeneration records a build's generation in a context.
//
// Takes generation (coordinator_dto.BuildGeneration) which is the build's generation.
//
// Returns context.Context which carries the build generation.
func withBuildGeneration(ctx context.Context, generation coordinator_dto.BuildGeneration) context.Context {
	return context.WithValue(ctx, buildGenerationKey{}, generation)
}

// generationOf returns the generation a context carries.
//
// Returns coordinator_dto.BuildGeneration which is the zero generation when there is
// none.
func generationOf(ctx context.Context) coordinator_dto.BuildGeneration {
	if generation, ok := ctx.Value(buildGenerationKey{}).(coordinator_dto.BuildGeneration); ok {
		return generation
	}
	return coordinator_dto.BuildGeneration{}
}
