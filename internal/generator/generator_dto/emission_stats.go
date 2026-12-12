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

package generator_dto

// EmissionStats counts the work performed while generating one component.
type EmissionStats struct {
	// ComponentsEmitted counts components whose Go code was emitted successfully.
	ComponentsEmitted int

	// StaticNodesHoisted counts the nodes the optimisation stage hoisted that generated code
	// builds as an AST in a package-level variable.
	StaticNodesHoisted int

	// PrerenderedNodes counts the hoisted nodes the optimisation stage rendered to HTML
	// bytes at generation time.
	PrerenderedNodes int

	// StaticAttributeSlices counts dynamic nodes whose attributes use a package-level slice.
	StaticAttributeSlices int

	// PooledAttributeSlices counts nodes whose attributes use a slice from the render arena.
	PooledAttributeSlices int

	// PrivateWalkerCalls counts decisions the emitter made by walking the template tree
	// itself instead of reading an annotator fact.
	PrivateWalkerCalls int

	// HTMLIslands counts the island roots the html target leaves to the tree path.
	HTMLIslands int

	// HTMLIslandNodes counts the nodes of the html target's island subtrees.
	HTMLIslandNodes int

	// HTMLLoweredNodes counts the nodes the html target's compiled bodies write themselves.
	HTMLLoweredNodes int

	// HTMLCachePolicyFallbacks counts components selected for the html target that stay on
	// the tree target because they declare a cache policy.
	HTMLCachePolicyFallbacks int
}

// Add sums two sets of emission counters.
//
// Takes other (EmissionStats) which is added to the receiver.
//
// Returns EmissionStats which holds the sums.
func (s EmissionStats) Add(other EmissionStats) EmissionStats {
	return EmissionStats{
		ComponentsEmitted:     s.ComponentsEmitted + other.ComponentsEmitted,
		StaticNodesHoisted:    s.StaticNodesHoisted + other.StaticNodesHoisted,
		PrerenderedNodes:      s.PrerenderedNodes + other.PrerenderedNodes,
		StaticAttributeSlices: s.StaticAttributeSlices + other.StaticAttributeSlices,
		PooledAttributeSlices: s.PooledAttributeSlices + other.PooledAttributeSlices,
		PrivateWalkerCalls:    s.PrivateWalkerCalls + other.PrivateWalkerCalls,

		HTMLIslands:              s.HTMLIslands + other.HTMLIslands,
		HTMLIslandNodes:          s.HTMLIslandNodes + other.HTMLIslandNodes,
		HTMLLoweredNodes:         s.HTMLLoweredNodes + other.HTMLLoweredNodes,
		HTMLCachePolicyFallbacks: s.HTMLCachePolicyFallbacks + other.HTMLCachePolicyFallbacks,
	}
}
