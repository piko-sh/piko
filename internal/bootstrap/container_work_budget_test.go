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
	"testing"

	"github.com/stretchr/testify/assert"
	"piko.sh/piko/internal/workbudget"
)

func TestWorkBudgetIsOnePerContainerWithTheDefaultCapacity(t *testing.T) {
	t.Parallel()

	container := NewContainer()
	budget := container.getWorkBudget()
	assert.Same(t, budget, container.getWorkBudget())
	assert.Equal(t, workbudget.DefaultCapacity(), budget.Capacity())
	assert.Equal(t, workbudget.DefaultEditorReserve(budget.Capacity()), budget.Stats().EditorReserve)
	assert.NotSame(t, budget, NewContainer().getWorkBudget())
}

func TestWorkBudgetCapacityCanBeOverridden(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		capacity int
		expected int
	}{
		{name: "positive capacity is used", capacity: 3, expected: 3},
		{name: "zero keeps the default", capacity: 0, expected: workbudget.DefaultCapacity()},
		{name: "negative keeps the default", capacity: -1, expected: workbudget.DefaultCapacity()},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			budget := NewContainer(WithWorkBudgetCapacity(testCase.capacity)).getWorkBudget()
			assert.Equal(t, testCase.expected, budget.Capacity())
		})
	}
}
