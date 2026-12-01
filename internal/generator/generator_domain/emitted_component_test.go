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
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/generator/generator_dto"
)

func TestSumEmissionStats(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		artefacts []*EmittedComponent
		expected  generator_dto.EmissionStats
	}{
		{name: "no artefacts", artefacts: nil, expected: generator_dto.EmissionStats{}},
		{name: "nil artefacts are skipped", artefacts: []*EmittedComponent{nil, {GeneratedArtefact: generator_dto.GeneratedArtefact{EmissionStats: generator_dto.EmissionStats{ComponentsEmitted: 1}}}}, expected: generator_dto.EmissionStats{ComponentsEmitted: 1}},
		{name: "counters are summed", artefacts: []*EmittedComponent{{GeneratedArtefact: generator_dto.GeneratedArtefact{EmissionStats: generator_dto.EmissionStats{PrivateWalkerCalls: 2}}}, {GeneratedArtefact: generator_dto.GeneratedArtefact{EmissionStats: generator_dto.EmissionStats{PrivateWalkerCalls: 3}}}}, expected: generator_dto.EmissionStats{PrivateWalkerCalls: 5}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.expected, SumEmissionStats(tt.artefacts))
		})
	}
}
