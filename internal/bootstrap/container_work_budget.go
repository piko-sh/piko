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

package bootstrap

import (
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/workbudget"
)

// WithWorkBudgetCapacity limits the number of concurrent pipeline workers across the
// process.
//
// Editor work takes priority. When capacity exceeds one, one slot is reserved while
// editor work runs or waits.
//
// Takes capacity (int) which sets the number of worker slots. Zero or less uses
// GOMAXPROCS.
//
// Returns Option which applies the setting.
func WithWorkBudgetCapacity(capacity int) Option {
	return func(c *Container) {
		c.SetWorkBudgetCapacity(capacity)
	}
}

// SetWorkBudgetCapacity sets the work budget's capacity before the budget is first used.
//
// Takes capacity (int) which is the number of worker slots. Zero or less keeps
// GOMAXPROCS.
func (c *Container) SetWorkBudgetCapacity(capacity int) {
	c.workBudgetCapacityOverride = capacity
}

// getWorkBudget returns the process budget shared by the annotator, type builder and
// generator.
//
// Returns *workbudget.Budget which is created on first use.
func (c *Container) getWorkBudget() *workbudget.Budget {
	c.workBudgetOnce.Do(func() {
		capacity := workbudget.DefaultCapacity()
		if c.workBudgetCapacityOverride > 0 {
			capacity = c.workBudgetCapacityOverride
		}
		c.workBudget = workbudget.New(capacity, workbudget.DefaultEditorReserve(capacity))
		ctx, l := logger_domain.From(c.GetAppContext(), log)
		l.Internal(ctx, "Created pipeline work budget",
			logger_domain.Int("capacity", capacity),
			logger_domain.Int("editor_reserve", workbudget.DefaultEditorReserve(capacity)))
	})
	return c.workBudget
}
