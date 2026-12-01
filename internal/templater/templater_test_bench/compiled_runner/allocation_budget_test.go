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

//go:build bench

package compiled_bench_test

import (
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

type renderAllocationBudget struct {
	name     string
	path     string
	spec     *TemplaterBenchSpec
	maxAlloc int
}

var (
	renderAllocationsPattern = regexp.MustCompile(`PIKO_RENDER_ALLOCATIONS=(\d+)`)
)

func renderAllocationBudgets() []renderAllocationBudget {
	generatorSpec := func(name string) *TemplaterBenchSpec {
		return &TemplaterBenchSpec{Description: "generator golden " + name, TargetPage: "pages/main.pk", ExpectedText: "<"}
	}
	return []renderAllocationBudget{
		{name: "01_static_page", path: filepath.Join("testdata", "01_static_page"), spec: nil, maxAlloc: 10},
		{name: "02_simple_dynamic_page", path: filepath.Join("testdata", "02_simple_dynamic_page"), spec: nil, maxAlloc: 111},
		{name: "009_attributes_static_and_dynamic", path: filepath.Join(generatorGoldenCorpus, "009_attributes_static_and_dynamic"), spec: generatorSpec("009"), maxAlloc: 10},
		{name: "068_for_loop_capacity_calculation", path: filepath.Join(generatorGoldenCorpus, "068_for_loop_capacity_calculation"), spec: generatorSpec("068"), maxAlloc: 12},
		{name: "075_logical_and_operator", path: filepath.Join(generatorGoldenCorpus, "075_logical_and_operator"), spec: generatorSpec("075"), maxAlloc: 10},
	}
}

func TestCompiledRunner_RenderAllocationBudgets(t *testing.T) {
	if testing.Short() {
		t.Skip("render allocation budgets generate and compile each case")
	}
	for _, budget := range renderAllocationBudgets() {
		t.Run(budget.name, func(t *testing.T) {
			bc := benchmarkCase{Name: budget.name, Path: budget.path}
			spec := loadBudgetSpec(t, bc, budget.spec)
			tempDir := stageRenderCase(t, bc, spec)
			arguments := []string{"test", "-mod=mod", "-tags", "bench", "-run=^TestCompiledRenderAllocationBudget$", "-count=1", "-v"}
			out, err := runFixtureCommand(tempDir, spec, arguments, "PIKO_RENDER_ALLOCATION_BUDGET="+strconv.Itoa(budget.maxAlloc))
			match := renderAllocationsPattern.FindSubmatch(out)
			if match != nil {
				t.Logf("%s: %s render allocations per request (budget %d)", budget.name, match[1], budget.maxAlloc)
			}
			require.NoError(t, err, "allocation budget: %s", out)
			require.NotNil(t, match, "fixture did not report its allocations: %s", out)
		})
	}
}

func loadBudgetSpec(t *testing.T, bc benchmarkCase, spec *TemplaterBenchSpec) TemplaterBenchSpec {
	t.Helper()
	if spec != nil {
		return *spec
	}
	return loadBenchSpec(t, bc)
}
