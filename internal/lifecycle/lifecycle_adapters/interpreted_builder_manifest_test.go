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

package lifecycle_adapters

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/generator/generator_domain"
)

const (
	manifestTestCardJS = "pk-js/partials/card.js"
)

func newManifestTestArtefact(projectRoot, moduleName, relativePath, componentType, content string) *generator_domain.EmittedComponent {
	artefact := newTestArtefact(projectRoot, moduleName, relativePath, content)
	artefact.Component.IsPublic = true
	artefact.Component.IsPage = componentType == "page"
	artefact.Component.Source.ComponentType = componentType
	artefact.Component.Source.ModuleImportPath = moduleName + "/" + relativePath
	artefact.Component.Source.Script = &annotator_dto.ParsedScript{}
	if componentType == "partial" {
		artefact.Component.PartialName = strings.TrimSuffix(strings.TrimPrefix(relativePath, "partials/"), ".pk")
		artefact.JSArtefactID = manifestTestCardJS
	}
	return artefact
}

func newPartialProjectResult(rebuilt []*generator_domain.EmittedComponent, all ...*generator_domain.EmittedComponent) *annotator_dto.ProjectAnnotationResult {
	result := newProjectResult(all...)
	seedArtefacts(result, rebuilt)
	result.ComponentResults = make(map[string]*annotator_dto.AnnotationResult, len(rebuilt))
	for _, artefact := range rebuilt {
		result.ComponentResults[artefact.Component.HashedName] = artefact.Result
	}
	return result
}

func newFullProjectResult(artefacts ...*generator_domain.EmittedComponent) *annotator_dto.ProjectAnnotationResult {
	return newPartialProjectResult(artefacts, artefacts...)
}

func cachedPageKeys(orchestrator *InterpretedBuildOrchestrator) []string {
	orchestrator.stateLock.RLock()
	defer orchestrator.stateLock.RUnlock()
	return slices.Sorted(maps.Keys(orchestrator.cachedManifest.Pages))
}

func TestMarkDirtyMergesAPartialResultIntoTheManifest(t *testing.T) {
	t.Parallel()
	const moduleName = "mark_dirty_partial_result"
	orchestrator, projectRoot := newTestOrchestrator(t, moduleName, &fakePool{interpreter: &fakeInterpreter{compile: registeringCompile}}, nil)
	home := newManifestTestArtefact(projectRoot, moduleName, "pages/home.pk", "page", "package home\n")
	about := newManifestTestArtefact(projectRoot, moduleName, "pages/about.pk", "page", "package about\n")
	_, err := orchestrator.BuildRunner(t.Context(), newFullProjectResult(home, about), anyBuild)
	require.NoError(t, err)
	require.Equal(t, []string{"pages/about.pk", "pages/home.pk"}, cachedPageKeys(orchestrator))

	editedAbout := newManifestTestArtefact(projectRoot, moduleName, "pages/about.pk", "page", "package about // edited\n")
	require.NoError(t, orchestrator.MarkDirty(t.Context(), newPartialProjectResult(
		[]*generator_domain.EmittedComponent{editedAbout}, home, editedAbout), anyBuild))

	assert.Equal(t, []string{"pages/about.pk", "pages/home.pk"}, cachedPageKeys(orchestrator),
		"a result that rebuilt only some components must not drop the others' routes")
	assert.Equal(t, []string{"pages/about.pk"}, keysOf(orchestrator.dirtyCodeCache))
}

func TestMarkDirtyReplacesTheManifestForAFullResult(t *testing.T) {
	t.Parallel()
	const moduleName = "mark_dirty_full_result"
	orchestrator, projectRoot := newTestOrchestrator(t, moduleName, &fakePool{interpreter: &fakeInterpreter{compile: registeringCompile}}, nil)
	home := newManifestTestArtefact(projectRoot, moduleName, "pages/home.pk", "page", "package home\n")
	about := newManifestTestArtefact(projectRoot, moduleName, "pages/about.pk", "page", "package about\n")
	_, err := orchestrator.BuildRunner(t.Context(), newFullProjectResult(home, about), anyBuild)
	require.NoError(t, err)

	require.NoError(t, orchestrator.MarkDirty(t.Context(), newFullProjectResult(home), anyBuild))

	assert.Equal(t, []string{"pages/home.pk"}, cachedPageKeys(orchestrator),
		"a result covering its whole virtual module is authoritative")
}

func TestMarkDirtyRebuildsTheReverseDependencyMap(t *testing.T) {
	t.Parallel()
	const moduleName = "example.org/apps/mark_dirty_reverse_deps/v2"
	orchestrator, projectRoot := newTestOrchestrator(t, moduleName, &fakePool{interpreter: &fakeInterpreter{compile: registeringCompile}}, nil)
	card := newManifestTestArtefact(projectRoot, moduleName, "partials/card.pk", "partial", "package card\n")
	home := newManifestTestArtefact(projectRoot, moduleName, "pages/home.pk", "page", "package home\n")
	_, err := orchestrator.BuildRunner(t.Context(), newFullProjectResult(card, home), anyBuild)
	require.NoError(t, err)
	require.Empty(t, orchestrator.GetAffectedComponents("partials/card.pk"))

	homeImportingCard := withPikoImports(newManifestTestArtefact(projectRoot, moduleName, "pages/home.pk", "page", "package home // imports card\n"),
		moduleName+"/partials/card.pk")
	require.NoError(t, orchestrator.MarkDirty(t.Context(), newPartialProjectResult(
		[]*generator_domain.EmittedComponent{homeImportingCard}, card, homeImportingCard), anyBuild))

	assert.Equal(t, []string{"pages/home.pk"}, orchestrator.GetAffectedComponents("partials/card.pk"),
		"an import added by the edit must be followed by later targeted rebuilds")
}

func TestMarkComponentsDirtyKeepsPartialScriptsOfARebuiltPage(t *testing.T) {
	t.Parallel()
	const moduleName = "mark_components_dirty_partial_js"
	orchestrator, projectRoot := newTestOrchestrator(t, moduleName, &fakePool{interpreter: &fakeInterpreter{compile: registeringCompile}}, nil)
	card := newManifestTestArtefact(projectRoot, moduleName, "partials/card.pk", "partial", "package card\n")
	newHome := func(content string) *generator_domain.EmittedComponent {
		return withPikoImports(newManifestTestArtefact(projectRoot, moduleName, "pages/home.pk", "page", content), moduleName+"/partials/card.pk")
	}
	_, err := orchestrator.BuildRunner(t.Context(), newFullProjectResult(card, newHome("package home\n")), anyBuild)
	require.NoError(t, err)
	require.Equal(t, []string{manifestTestCardJS}, orchestrator.cachedManifest.Pages["pages/home.pk"].JSArtefactIDs)

	editedHome := newHome("package home // style edit\n")
	require.NoError(t, orchestrator.MarkComponentsDirty(t.Context(), newPartialProjectResult(
		[]*generator_domain.EmittedComponent{editedHome}, card, editedHome), anyBuild))

	orchestrator.stateLock.RLock()
	defer orchestrator.stateLock.RUnlock()
	assert.Equal(t, []string{manifestTestCardJS}, orchestrator.cachedManifest.Pages["pages/home.pk"].JSArtefactIDs,
		"a page rebuilt without its partials must keep their client scripts")
	assert.Equal(t, map[string]string{manifestTestCardJS: "card"}, orchestrator.cachedManifest.PartialScripts,
		"the page must still be able to name the partial of each client script")
}

func TestRemoveComponentDropsItsManifestEntries(t *testing.T) {
	t.Parallel()
	const moduleName = "remove_component_manifest"
	orchestrator, projectRoot := newTestOrchestrator(t, moduleName, &fakePool{interpreter: &fakeInterpreter{compile: registeringCompile}}, nil)
	card := newManifestTestArtefact(projectRoot, moduleName, "partials/card.pk", "partial", "package card\n")
	home := newManifestTestArtefact(projectRoot, moduleName, "pages/home.pk", "page", "package home\n")
	old := newManifestTestArtefact(projectRoot, moduleName, "pages/old.pk", "page", "package old\n")
	_, err := orchestrator.BuildRunner(t.Context(), newFullProjectResult(card, home, old), anyBuild)
	require.NoError(t, err)

	orchestrator.RemoveComponent(t.Context(), "pages/old.pk")
	orchestrator.RemoveComponent(t.Context(), "partials/card.pk")

	assert.Equal(t, []string{"pages/home.pk"}, cachedPageKeys(orchestrator),
		"merging partial builds never drops entries, so removal must")
	assert.NotContains(t, orchestrator.cachedManifest.Partials, "partials/card.pk")
}

func newWebsiteConfigOrchestrator(t *testing.T, moduleName string, websiteConfig config.WebsiteConfig) (*InterpretedBuildOrchestrator, string) {
	t.Helper()
	projectRoot := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectRoot, "config.json"),
		[]byte(`{"i18n":{"defaultLocale":"en","strategy":"prefix","locales":["en","de"]}}`), 0o600))
	return NewInterpretedBuildOrchestrator(&InterpretedBuildOrchestratorDependencies{
		InterpreterPool: &fakePool{interpreter: &fakeInterpreter{compile: registeringCompile}},
		ModuleName:      moduleName,
		ProjectRoot:     projectRoot,
		Emission:        seededEmission{},
		PathsConfig:     generator_domain.GeneratorPathsConfig{PagesSourceDir: "pages"},
		WebsiteConfig:   websiteConfig,
	}), projectRoot
}

func TestInterpretedManifestRoutesFollowTheWebsiteConfigValue(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		websiteConfig config.WebsiteConfig
		wantPatterns  map[string]string
		name          string
		moduleName    string
	}{
		{
			name:          "the resolved value gives prefixed routes",
			moduleName:    "dev_i_website_config_value",
			websiteConfig: config.WebsiteConfig{I18n: config.I18nConfig{DefaultLocale: "en", Strategy: "prefix", Locales: []string{"en", "fr"}}},
			wantPatterns:  map[string]string{"en": "/en/home", "fr": "/fr/home"},
		},
		{
			name:          "config.json is never read beside the value",
			moduleName:    "dev_i_website_config_no_file",
			websiteConfig: config.WebsiteConfig{},
			wantPatterns:  map[string]string{"en": "/home"},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			orchestrator, projectRoot := newWebsiteConfigOrchestrator(t, tc.moduleName, tc.websiteConfig)
			home := newManifestTestArtefact(projectRoot, tc.moduleName, "pages/home.pk", "page", "package home\n")
			home.Component.Source.Script.HasSupportedLocales = true

			_, err := orchestrator.BuildRunner(t.Context(), newFullProjectResult(home), anyBuild)
			require.NoError(t, err)

			orchestrator.stateLock.RLock()
			defer orchestrator.stateLock.RUnlock()
			assert.Equal(t, tc.wantPatterns, orchestrator.cachedManifest.Pages["pages/home.pk"].RoutePatterns)
		})
	}
}
