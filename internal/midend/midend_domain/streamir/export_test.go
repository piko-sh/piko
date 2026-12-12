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

package streamir

import (
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/midend/midend_domain/analysis"
)

func PlannedLowerInput(t *testing.T, input LowerInput) LowerInput {
	t.Helper()

	if input.Template == nil {
		return input
	}
	if input.AttributePlans == nil {
		planner := analysis.NewPlanner(analysis.PlanContext{
			ClientScripts:          input.ClientScripts,
			MainComponent:          input.MainComponent,
			Components:             input.Components,
			PartialsWithQueryProps: analysis.PartialsWithQueryProps(input.Template, input.Components),
			Mode:                   analysis.PlanModeCompiled,
		})
		plans, err := planner.BuildMaterialisedPlans(input.Template)
		require.NoError(t, err)
		input.AttributePlans = plans
	}
	if len(input.Invocations) > 0 && input.PartialPlacement.GuardedKeys == nil && input.PartialPlacement.LoopDependentKeys == nil {
		input.PartialPlacement = analysis.AnalysePartialPlacement(input.Template, input.Invocations)
	}
	return input
}
