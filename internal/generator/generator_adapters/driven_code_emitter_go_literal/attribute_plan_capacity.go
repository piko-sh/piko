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
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_domain/optimisation"
)

// attributeCapacity counts one slot per static or runtime attribute. Conditional runtime
// slots can leave spare capacity.
//
// Takes plan (*optimisation.AttributePlan) which is the node's attribute plan.
//
// Returns int which is the Attributes capacity.
func attributeCapacity(plan *optimisation.AttributePlan) int {
	return plan.StaticCount + plan.RuntimeCount
}

// canShareStaticSlice reports whether an element can share its static attributes across
// renders.
//
// Runtime attributes require a private slice. Writers use a separate slice and do not
// affect sharing.
//
// Takes plan (*optimisation.AttributePlan) which is the node's attribute plan.
// Takes nodeType (ast_domain.NodeType) which is the type of the planned node.
//
// Returns bool which is true when the static slots may be hoisted into a shared slice.
func canShareStaticSlice(plan *optimisation.AttributePlan, nodeType ast_domain.NodeType) bool {
	return nodeType == ast_domain.NodeElement && plan.StaticCount > 0 && plan.RuntimeCount == 0
}
