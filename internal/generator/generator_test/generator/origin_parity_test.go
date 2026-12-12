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
	"bytes"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/lifecycle/lifecycle_adapters"
	"piko.sh/piko/internal/midend/midend_adapters"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/render/render_domain"
)

var (
	expectedOriginParityDifferences = []string{}
	namedInterpretedRowDifferences  = map[midend_dto.ComponentKind][]string{
		midend_dto.ComponentPage:    {},
		midend_dto.ComponentPartial: {},
		midend_dto.ComponentEmail:   {},
		midend_dto.ComponentPDF:     {},
	}
	namedPlaygroundRowDifferences = map[midend_dto.ComponentKind][]string{
		midend_dto.ComponentPage:    {"prerender-static-subtrees"},
		midend_dto.ComponentPartial: {"prerender-static-subtrees"},
		midend_dto.ComponentEmail:   {"elide-hydration-keys"},
		midend_dto.ComponentPDF:     {"elide-hydration-keys"},
	}
	namedPreviewRowDifferences = map[midend_dto.ComponentKind][]string{
		midend_dto.ComponentPage:    {"fold-class-objects", "fold-style-objects", "hoist-static-subtrees", "prerender-static-subtrees"},
		midend_dto.ComponentPartial: {"fold-class-objects", "fold-style-objects", "hoist-static-subtrees", "prerender-static-subtrees"},
		midend_dto.ComponentEmail:   {"elide-hydration-keys", "fold-class-objects", "fold-style-objects", "hoist-static-subtrees"},
		midend_dto.ComponentPDF:     {"elide-hydration-keys", "fold-class-objects", "fold-style-objects", "hoist-static-subtrees"},
	}
)

type originArtefact struct {
	suggestedPath    string
	jsArtefactID     string
	content          []byte
	prerenderedNodes int
}

func TestOriginParity_PoliciesDifferFromProductionOnlyWhereNamed(t *testing.T) {
	t.Parallel()

	for kind, named := range namedInterpretedRowDifferences {
		assert.Equal(t, named, passSetDifferences(selectedRows(t, interpretedGoldenPolicy(), kind), selectedRows(t, productionGoldenPolicy(), kind)), "interpreted, kind %d", kind)
	}
	for kind, named := range namedPlaygroundRowDifferences {
		assert.Equal(t, named, passSetDifferences(selectedRows(t, playgroundGoldenPolicy(), kind), selectedRows(t, productionGoldenPolicy(), kind)), "playground, kind %d", kind)
	}
	for kind, named := range namedPreviewRowDifferences {
		assert.Equal(t, named, passSetDifferences(nil, selectedRows(t, productionGoldenPolicy(), kind)), "preview, kind %d", kind)
	}
}

func selectedRows(t *testing.T, policy generator_dto.EmissionPolicy, kind midend_dto.ComponentKind) map[midend_dto.PassID]bool {
	t.Helper()
	midendPolicy := generator_domain.MidendPolicyFromEmissionSettings(policy.EmissionSettings)
	require.NoError(t, midend_domain.ValidatePolicy(midendPolicy))
	active := make(map[midend_dto.PassID]bool)
	for _, meta := range midend_domain.PassTable() {
		if meta.Mandatory {
			continue
		}
		if !meta.Targets.Allows(midendPolicy.TargetFor(kind)) {
			continue
		}
		if midendPolicy.IsPassDisabled(meta.ID) {
			continue
		}
		var enabled midend_dto.ComponentKinds
		switch meta.ID {
		case midend_dto.PassElideHydrationKeys:
			enabled = midendPolicy.ElideHydrationKeys
		case midend_dto.PassElideScopeAttributes:
			enabled = midendPolicy.ElideScopeAttributes
		case midend_dto.PassShortenScopes:
			enabled = midendPolicy.ShortenScopes
		case midend_dto.PassFoldClassObjects:
			enabled = midendPolicy.FoldClassObjects
		case midend_dto.PassFoldStyleObjects:
			enabled = midendPolicy.FoldStyleObjects
		case midend_dto.PassHoistStaticSubtrees:
			enabled = midendPolicy.StaticHoisting
		case midend_dto.PassPrerenderStaticSubtrees:
			enabled = midendPolicy.Prerendering
		case midend_dto.PassPruneTreeOffline:
			enabled = midendPolicy.PruneTreeOffline
		case midend_dto.PassSpecialisePartials:
			enabled = midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial)
		}
		if enabled.Has(kind) {
			active[meta.ID] = true
		}
	}
	return active
}

func passSetDifferences(a, b map[midend_dto.PassID]bool) []string {
	var diffs []string
	for _, meta := range midend_domain.PassTable() {
		if meta.Mandatory {
			continue
		}
		if a[meta.ID] != b[meta.ID] {
			diffs = append(diffs, string(meta.ID))
		}
	}
	if len(diffs) == 0 {
		return []string{}
	}
	return diffs
}

func TestOriginParity_ProductionAndInterpretedEmitTheSameArtefacts(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the origin parity harness in short mode")
	}
	resetGoldenCaches()

	var differences []string
	for _, tc := range goldenTestCases(t) {
		t.Run(tc.Name, func(t *testing.T) {
			found := originParityDifferences(t, tc)
			for _, difference := range found {
				t.Log(difference)
			}
			differences = append(differences, found...)
		})
	}
	t.Logf("origin parity differences: %d", len(differences))
	assert.ElementsMatch(t, expectedOriginParityDifferences, differences,
		"the production and interpreted origins must differ only where listed; a fixed difference is removed from the list")
}

func originParityDifferences(t *testing.T, tc testCase) []string {
	t.Helper()
	spec := loadTestSpec(t, tc)
	stack := newGoldenStack(t, filepath.Join(tc.Path, "src"), spec, productionGoldenPolicy())

	var annotation *annotator_dto.ProjectAnnotationResult
	productionStaged, productionErr := stack.generatorService.GenerateProject(t.Context(), stack.entryPoints,
		generator_domain.WithAnnotationReady(func(result *annotator_dto.ProjectAnnotationResult) {
			annotation = result
		}))
	productionArtefacts, _ := stagedOutput(productionStaged)
	if annotation == nil {
		require.Error(t, productionErr, "annotation can only be missing when production fails")
		return nil
	}

	builder, err := generator_domain.NewComponentArtefactBuilder(stack.codeEmitterFactory, midend_adapters.NewStaticRendererAdapter(render_domain.NewRenderOrchestrator(nil, nil, nil, nil)), stack.jsEmitter, nil, stack.absSrcDir, stack.moduleName)
	require.NoError(t, err)
	interpretedArtefacts, interpretedErr := lifecycle_adapters.NewInterpretedEmission(builder, stack.jsEmitter, interpretedGoldenPolicy()).Emit(t.Context(), annotation, coordinator_dto.BuildGeneration{})
	differences := compareOrigins(tc.Name, productionArtefacts, productionErr, interpretedArtefacts, interpretedErr)

	playgroundArtefacts, playgroundDiagnostics, playgroundErr := builder.Build(t.Context(), annotation, playgroundGoldenPolicy())
	if playgroundErr == nil {
		playgroundErr = generator_domain.CheckEmissionDiagnostics(t.Context(), "", playgroundDiagnostics)
	}
	return append(differences, unnamedPlaygroundDifferences(tc.Name, productionArtefacts, productionErr, playgroundArtefacts, playgroundErr)...)
}

func unnamedPlaygroundDifferences(
	caseName string,
	productionArtefacts []*generator_domain.EmittedComponent, productionErr error,
	playgroundArtefacts []*generator_domain.EmittedComponent, playgroundErr error,
) []string {
	switch {
	case productionErr != nil && playgroundErr != nil:
		return nil
	case productionErr != nil:
		return []string{fmt.Sprintf("%s: production rejects what the playground accepts", caseName)}
	case playgroundErr != nil:
		return []string{fmt.Sprintf("%s: the playground rejects what production accepts", caseName)}
	}

	production := originArtefactsByComponent(productionArtefacts)
	playground := originArtefactsByComponent(playgroundArtefacts)
	var differences []string
	for _, hashedName := range slices.Sorted(maps.Keys(production)) {
		expected := production[hashedName]
		actual, ok := playground[hashedName]
		if !ok {
			differences = append(differences, fmt.Sprintf("%s/%s: emitted only by production", caseName, hashedName))
			continue
		}
		name := caseName + "/" + hashedName
		if expected.prerenderedNodes > 0 {
			expected.content = actual.content
		}
		differences = append(differences, compareOriginArtefact(name, expected, actual)...)
	}
	for _, hashedName := range slices.Sorted(maps.Keys(playground)) {
		if _, ok := production[hashedName]; !ok {
			differences = append(differences, fmt.Sprintf("%s/%s: emitted only by the playground", caseName, hashedName))
		}
	}
	return differences
}

func compareOrigins(
	caseName string,
	productionArtefacts []*generator_domain.EmittedComponent, productionErr error,
	interpretedArtefacts []*generator_domain.EmittedComponent, interpretedErr error,
) []string {
	switch {
	case productionErr != nil && interpretedErr != nil:
		return nil
	case productionErr != nil:
		return []string{fmt.Sprintf("%s: production rejects what interpreted emission accepts", caseName)}
	case interpretedErr != nil:
		return []string{fmt.Sprintf("%s: interpreted emission rejects what production accepts", caseName)}
	}

	production := originArtefactsByComponent(productionArtefacts)
	interpreted := originArtefactsByComponent(interpretedArtefacts)
	var differences []string
	for _, hashedName := range slices.Sorted(maps.Keys(production)) {
		expected := production[hashedName]
		actual, ok := interpreted[hashedName]
		if !ok {
			differences = append(differences, fmt.Sprintf("%s/%s: emitted only by production", caseName, hashedName))
			continue
		}
		differences = append(differences, compareOriginArtefact(caseName+"/"+hashedName, expected, actual)...)
	}
	for _, hashedName := range slices.Sorted(maps.Keys(interpreted)) {
		if _, ok := production[hashedName]; !ok {
			differences = append(differences, fmt.Sprintf("%s/%s: emitted only by interpreted emission", caseName, hashedName))
		}
	}
	return differences
}

func compareOriginArtefact(name string, production, interpreted originArtefact) []string {
	var differences []string
	if production.suggestedPath != interpreted.suggestedPath {
		differences = append(differences, fmt.Sprintf("%s: output path %q (production) vs %q (interpreted)", name, production.suggestedPath, interpreted.suggestedPath))
	}
	if production.jsArtefactID != interpreted.jsArtefactID {
		differences = append(differences, fmt.Sprintf("%s: client script %q (production) vs %q (interpreted)", name, production.jsArtefactID, interpreted.jsArtefactID))
	}
	if !bytes.Equal(production.content, interpreted.content) {
		differences = append(differences, name+": generated Go code differs")
	}
	return differences
}

func originArtefactsByComponent(artefacts []*generator_domain.EmittedComponent) map[string]originArtefact {
	byComponent := make(map[string]originArtefact, len(artefacts))
	for _, artefact := range artefacts {
		if artefact == nil || artefact.Component == nil {
			continue
		}
		byComponent[artefact.Component.HashedName] = originArtefact{
			suggestedPath:    artefact.SuggestedPath,
			jsArtefactID:     artefact.JSArtefactID,
			content:          artefact.Content,
			prerenderedNodes: artefact.EmissionStats.PrerenderedNodes,
		}
	}
	return byComponent
}
