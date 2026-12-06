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

package generator_test

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_domain/optimisation"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/render/render_domain"
)

var (
	dumpPasses = flag.Bool("dump-passes", false, "write each component's template dump after normalisation and after each optimisation row, with the stage report, to the test's artifact directory (kept with -artifacts)")
	rowMarkers = []struct {
		row    optimisation.PassName
		marker string
	}{
		{row: optimisation.HoistStaticSubtrees, marker: "[HOISTED]"},
		{row: optimisation.PrerenderStaticSubtrees, marker: "[PRERENDERED "},
		{row: optimisation.FoldClassObjects, marker: "classParts("},
		{row: optimisation.FoldStyleObjects, marker: "styleDeclarations("},
	}
)

func assertStageProperties(t *testing.T, policy generator_dto.EmissionPolicy, artefacts []*generator_domain.EmittedComponent) {
	t.Helper()
	for _, artefact := range artefacts {
		if artefact.Component == nil || artefact.Result == nil || artefact.Result.AnnotatedAST == nil {
			continue
		}
		component := artefact.Component
		selected, err := optimisation.Select(policy, optimisation.ComponentKindOf(generator_dto.GenerateRequest{
			IsPage: component.IsPage, IsEmail: component.IsEmail, IsPdf: component.IsPdf,
		}))
		require.NoError(t, err)
		input := optimisation.Input{
			Template:          artefact.Result.AnnotatedAST,
			MainComponent:     component,
			ClientScripts:     artefact.Result.ClientScriptFacts,
			ComponentHash:     component.HashedName,
			StripHTMLComments: policy.StripHTMLComments,
		}
		if artefact.Result.VirtualModule != nil {
			input.Components = artefact.Result.VirtualModule.ComponentsByHash
		}
		frozen := dumpTemplate(t, input.Template)

		full := runStageWith(t, input, selected)
		assert.Equal(t, dumpTemplate(t, full.Template), dumpTemplate(t, runStageWith(t, input, selected).Template), "%s: two runs differ", component.HashedName)

		previous := runStageWith(t, input, optimisation.NoPasses)
		stages := []stageDump{{name: "normalise", result: previous}}
		prefix := optimisation.NoPasses
		for _, row := range rowMarkers {
			if !selected.Has(row.row) {
				continue
			}
			prefix |= 1 << row.row
			current := runStageWith(t, input, prefix)
			assertRowShowsAndKeepsEarlierRows(t, component.HashedName, row.row, previous, current)
			added := prefix.DifferencesFrom(previous.Passes)
			require.Len(t, added, 1)
			stages = append(stages, stageDump{name: added[0], result: current})
			previous = current
		}
		assert.Equal(t, dumpTemplate(t, full.Template), dumpTemplate(t, previous.Template), "%s: the rows applied one by one differ from one run", component.HashedName)

		assert.Equal(t, frozen, dumpTemplate(t, input.Template), "%s: the stage wrote the shared annotated template", component.HashedName)
		for _, row := range rowMarkers {
			assert.NotContains(t, frozen, row.marker, "%s: an annotated template carries a stage form", component.HashedName)
		}
		if *dumpPasses {
			writeStageDumps(t, component.HashedName, stages)
		}
	}
}

type stageDump struct {
	result *optimisation.Result
	name   string
}

func assertRowShowsAndKeepsEarlierRows(t *testing.T, componentName string, row optimisation.PassName, before, after *optimisation.Result) {
	t.Helper()
	beforeDump, afterDump := dumpTemplate(t, before.Template), dumpTemplate(t, after.Template)
	if after.Report.Rewrites[row] > 0 {
		assert.NotEqual(t, beforeDump, afterDump, "%s: row %d reports %d rewrites but the tree did not change", componentName, row, after.Report.Rewrites[row])
	} else {
		assert.Equal(t, beforeDump, afterDump, "%s: row %d reports no rewrite but the tree changed", componentName, row)
	}
	for _, earlier := range rowMarkers {
		if earlier.row >= row {
			break
		}
		assert.Equal(t, strings.Count(beforeDump, earlier.marker), strings.Count(afterDump, earlier.marker), "%s: row %d changed the result of row %d", componentName, row, earlier.row)
		assert.Equal(t, before.Report.Rewrites[earlier.row], after.Report.Rewrites[earlier.row])
	}
}

func runStageWith(t *testing.T, input optimisation.Input, passes optimisation.Set) *optimisation.Result {
	t.Helper()
	input.Passes = passes
	result, err := optimisation.Run(t.Context(), render_domain.NewRenderOrchestrator(nil, nil, nil, nil), input)
	require.NoError(t, err)
	return result
}

func dumpTemplate(t *testing.T, template *ast_domain.TemplateAST) string {
	t.Helper()
	return ast_domain.DumpAST(t.Context(), template)
}

func writeStageDumps(t *testing.T, componentName string, stages []stageDump) {
	t.Helper()
	directory := filepath.Join(t.ArtifactDir(), componentName)
	require.NoError(t, os.MkdirAll(directory, 0o750))
	for index, stage := range stages {
		content := fmt.Sprintf("%s\nrewrites %v refused %v\n", dumpTemplate(t, stage.result.Template), stage.result.Report.Rewrites, stage.result.Report.Refused)
		path := filepath.Join(directory, fmt.Sprintf("%02d-%s.dump", index, stage.name))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	t.Logf("optimisation dumps of %s in %s", componentName, directory)
}
