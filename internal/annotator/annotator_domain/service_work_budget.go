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

package annotator_domain

import (
	"piko.sh/piko/internal/workbudget"
)

// WithWorkBudget shares worker slots across graph parsing, collection expansion and
// annotation.
//
// Editor requests have priority. Without a shared budget each pool uses its own
// GOMAXPROCS limit.
//
// Takes budget (*workbudget.Budget) which supplies the slots.
//
// Returns AnnotatorServiceOption which configures the service.
func WithWorkBudget(budget *workbudget.Budget) AnnotatorServiceOption {
	return func(opts *annotatorServiceOptions) {
		opts.workBudget = budget
	}
}

// withWorkBudget makes the parse workers take their slots from the process budget.
//
// Takes budget (*workbudget.Budget) which supplies the slots, or nil to keep a GOMAXPROCS
// limit.
//
// Returns *GraphBuilder which is the same builder, for chaining.
func (gb *GraphBuilder) withWorkBudget(budget *workbudget.Budget) *GraphBuilder {
	gb.budget = budget
	return gb
}
