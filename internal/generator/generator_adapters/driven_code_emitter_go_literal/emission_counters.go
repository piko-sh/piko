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

package driven_code_emitter_go_literal

import (
	"sync/atomic"

	"piko.sh/piko/internal/generator/generator_dto"
)

// emissionCounters counts the work of one emission for EmissionStats.
//
// The counters are atomic so that sub-emitters sharing an emitter, including tests that
// drive them from parallel goroutines, never race.
type emissionCounters struct {
	// componentsEmitted counts components whose Go code was emitted successfully.
	componentsEmitted atomic.Int64

	// staticAttributeSlices counts dynamic nodes whose attributes use a package-level slice.
	staticAttributeSlices atomic.Int64

	// pooledAttributeSlices counts nodes whose attributes use a render arena slice.
	pooledAttributeSlices atomic.Int64

	// privateWalkerCalls counts decisions made by walking the template tree instead of
	// reading an annotator fact.
	privateWalkerCalls atomic.Int64
}

// reset zeroes every counter at the start of an emission.
func (c *emissionCounters) reset() {
	c.componentsEmitted.Store(0)
	c.staticAttributeSlices.Store(0)
	c.pooledAttributeSlices.Store(0)
	c.privateWalkerCalls.Store(0)
}

// snapshot copies the counters into the generator's DTO.
//
// The hoisting, prerendering and html lowering counts are the optimisation stage's, which
// the generator adds from the stage's result. The emitter leaves them zero.
//
// Returns generator_dto.EmissionStats which holds the current counts.
func (c *emissionCounters) snapshot() generator_dto.EmissionStats {
	return generator_dto.EmissionStats{
		ComponentsEmitted:     int(c.componentsEmitted.Load()),
		StaticNodesHoisted:    0,
		PrerenderedNodes:      0,
		StaticAttributeSlices: int(c.staticAttributeSlices.Load()),
		PooledAttributeSlices: int(c.pooledAttributeSlices.Load()),
		PrivateWalkerCalls:    int(c.privateWalkerCalls.Load()),

		HTMLIslands:              0,
		HTMLIslandNodes:          0,
		HTMLLoweredNodes:         0,
		HTMLCachePolicyFallbacks: 0,
	}
}

// EmissionStats reports the work of the last EmitCode call.
//
// Returns generator_dto.EmissionStats which counts the emission's decisions.
func (em *emitter) EmissionStats() generator_dto.EmissionStats {
	return em.stats.snapshot()
}
