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
	"context"

	"piko.sh/piko/internal/workbudget"
)

// runComponentTasks runs one task per component index within the work budget and waits
// for all tasks to finish.
//
// Takes budget (*workbudget.Budget) which supplies the slots, or nil to keep a GOMAXPROCS
// limit.
// Takes count (int) which is the number of components.
// Takes task (func(ctx context.Context, index int)) which emits the component at index.
//
// Returns error when the context ends before every task ran, or a task panicked.
func runComponentTasks(ctx context.Context, budget *workbudget.Budget, count int, task func(ctx context.Context, index int)) error {
	group, groupCtx := budget.NewGroup(ctx)
	for index := range count {
		group.Go(groupCtx, func(taskCtx context.Context) error {
			if taskCtx.Err() != nil {
				return context.Cause(taskCtx)
			}
			task(taskCtx, index)
			return nil
		})
	}
	return group.Wait()
}
