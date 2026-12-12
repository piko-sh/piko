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

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEmissionStats_Add(t *testing.T) {
	t.Parallel()

	first := EmissionStats{ComponentsEmitted: 1, StaticNodesHoisted: 2, PrerenderedNodes: 3, StaticAttributeSlices: 4, PooledAttributeSlices: 5, PrivateWalkerCalls: 6, HTMLIslands: 7, HTMLIslandNodes: 8, HTMLLoweredNodes: 9, HTMLCachePolicyFallbacks: 1}
	second := EmissionStats{ComponentsEmitted: 10, StaticNodesHoisted: 20, PrerenderedNodes: 30, StaticAttributeSlices: 40, PooledAttributeSlices: 50, PrivateWalkerCalls: 60, HTMLIslands: 70, HTMLIslandNodes: 80, HTMLLoweredNodes: 90, HTMLCachePolicyFallbacks: 2}

	assert.Equal(t, EmissionStats{ComponentsEmitted: 11, StaticNodesHoisted: 22, PrerenderedNodes: 33, StaticAttributeSlices: 44, PooledAttributeSlices: 55, PrivateWalkerCalls: 66, HTMLIslands: 77, HTMLIslandNodes: 88, HTMLLoweredNodes: 99, HTMLCachePolicyFallbacks: 3}, first.Add(second))
}
