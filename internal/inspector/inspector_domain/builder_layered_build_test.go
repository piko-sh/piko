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

package inspector_domain

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

const (
	layeredModuleName = "example.com/layered"
)

func writeLayeredModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	return root
}

func layeredModuleFiles() map[string]string {
	return map[string]string{
		"go.mod":         "module " + layeredModuleName + "\n\ngo 1.22\n",
		"app/app.go":     "package app\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/layered/leaf\"\n)\n\ntype App struct {\n\tLeaf leaf.Leaf\n}\n\nfunc (App) String() string { return fmt.Sprint(\"app\") }\n",
		"leaf/leaf.go":   "package leaf\n\ntype Leaf struct {\n\tName string\n}\n",
		"other/other.go": "package other\n\nimport \"strings\"\n\ntype Other struct {\n\tBuilder strings.Builder\n}\n",
	}
}

func overlayOf(t *testing.T, root string) map[string][]byte {
	t.Helper()
	return readGoSources(t, root)
}

func prepareLayered(t *testing.T, builder *TypeBuilder, root string, overlay map[string][]byte) *PreparedTypes {
	t.Helper()
	prepared, err := builder.PrepareForBuild(t.Context(), &inspector_dto.TypeBuildRequest{
		Overlay:  overlay,
		Universe: inspector_dto.UniverseKey{},
		Config:   inspector_dto.Config{BaseDir: root, ModuleName: layeredModuleName},
	})
	require.NoError(t, err)
	return prepared
}

func prepareWhole(t *testing.T, root string, overlay map[string][]byte) *PreparedTypes {
	t.Helper()
	config := inspector_dto.Config{BaseDir: root, ModuleName: layeredModuleName}
	return prepareLayered(t, NewTypeBuilder(config, WithoutTypeLayers()), root, overlay)
}

func withEditedFile(overlay map[string][]byte, path string, content string) map[string][]byte {
	edited := make(map[string][]byte, len(overlay))
	maps.Copy(edited, overlay)
	edited[path] = []byte(content)
	return edited
}

func TestExternalEncodingsAreDeterministicAcrossLoads(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeLayeredModule(t, layeredModuleFiles())
	config := inspector_dto.Config{BaseDir: root, ModuleName: layeredModuleName}

	first := prepareLayered(t, NewTypeBuilder(config), root, overlayOf(t, root))
	second := prepareLayered(t, NewTypeBuilder(config), root, overlayOf(t, root))

	require.Len(t, first.Layers(), 2)
	require.Len(t, second.Layers(), 2)
	assert.Equal(t, mustMaterialise(t, first.Layers()[0].Packages()).Packages, mustMaterialise(t, second.Layers()[0].Packages()).Packages)
	assert.Equal(t, first.mustTypeData(t), second.mustTypeData(t))
}

func TestScriptEditEncodesOnlyTheEditedModulePackage(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeLayeredModule(t, layeredModuleFiles())
	builder := NewTypeBuilder(inspector_dto.Config{BaseDir: root, ModuleName: layeredModuleName})
	overlay := overlayOf(t, root)

	cold := prepareLayered(t, builder, root, overlay)
	require.Len(t, cold.Layers(), 2)
	modulePackages := cold.Layers()[1].Packages().Len()
	require.Equal(t, 3, modulePackages)

	otherPath := filepath.Join(root, "other", "other.go")
	edited := withEditedFile(overlay, otherPath, "package other\n\nimport \"strings\"\n\ntype Other struct {\n\tBuilder strings.Builder\n\tCount   int\n}\n")
	warm := prepareLayered(t, builder, root, edited)

	assert.Equal(t, 1, warm.Stats().PackagesEncoded)
	assert.Same(t, cold.Layers()[0], warm.Layers()[0])
	assert.Equal(t, prepareWhole(t, root, edited).mustTypeData(t), warm.mustTypeData(t))

	leafPath := filepath.Join(root, "leaf", "leaf.go")
	leafEdit := withEditedFile(edited, leafPath, "package leaf\n\ntype Leaf struct {\n\tName string\n\tAge  int\n}\n")
	dependents := prepareLayered(t, builder, root, leafEdit)
	assert.Equal(t, 2, dependents.Stats().PackagesEncoded)
	assert.LessOrEqual(t, dependents.Stats().PackagesEncoded, modulePackages)
	assert.Equal(t, prepareWhole(t, root, leafEdit).mustTypeData(t), dependents.mustTypeData(t))
}

func TestEachImportSetSeesExactlyItsOwnClosure(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	files := layeredModuleFiles()
	files["page/page.go"] = "package page\n\nimport \"encoding/csv\"\n\ntype Page struct {\n\tReader *csv.Reader\n}\n"
	root := writeLayeredModule(t, files)
	builder := NewTypeBuilder(inspector_dto.Config{BaseDir: root, ModuleName: layeredModuleName})
	withCSV := overlayOf(t, root)
	withoutCSV := withEditedFile(withCSV, filepath.Join(root, "page", "page.go"), "package page\n\ntype Page struct {\n\tName string\n}\n")

	first := prepareLayered(t, builder, root, withCSV)
	second := prepareLayered(t, builder, root, withoutCSV)

	assert.Contains(t, first.mustTypeData(t).Packages, "encoding/csv")
	assert.NotContains(t, second.mustTypeData(t).Packages, "encoding/csv")
	assert.Equal(t, prepareWhole(t, root, withCSV).mustTypeData(t), first.mustTypeData(t))
	assert.Equal(t, prepareWhole(t, root, withoutCSV).mustTypeData(t), second.mustTypeData(t))
	assert.NotSame(t, first.Layers()[0], second.Layers()[0])
	assert.Same(t, first.mustTypeData(t).Packages["strings"], second.mustTypeData(t).Packages["strings"])
	assert.Equal(t, 1, second.Stats().PackagesEncoded)
	assert.Equal(t, 1, builder.LayerStats().Stores)
}

func TestLocalReplaceTargetEditKeepsTheBaseView(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	files := layeredModuleFiles()
	files["go.mod"] = "module " + layeredModuleName + "\n\ngo 1.22\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ./lib\n"
	files["lib/go.mod"] = "module example.com/lib\n\ngo 1.22\n"
	files["lib/lib.go"] = "package lib\n\ntype Lib struct {\n\tN int\n}\n"
	files["app/app.go"] = "package app\n\nimport \"example.com/lib\"\n\ntype App struct {\n\tLib lib.Lib\n}\n"
	root := writeLayeredModule(t, files)
	builder := NewTypeBuilder(inspector_dto.Config{BaseDir: root, ModuleName: layeredModuleName})
	overlay := map[string][]byte{}
	for path, content := range overlayOf(t, root) {
		if filepath.Dir(filepath.Dir(path)) != filepath.Join(root, "lib") && filepath.Dir(path) != filepath.Join(root, "lib") {
			overlay[path] = content
		}
	}

	before := prepareLayered(t, builder, root, overlay)
	require.Len(t, before.Layers(), 2)
	require.Contains(t, slices.Collect(before.Layers()[1].Packages().Paths()), "example.com/lib")

	require.NoError(t, os.WriteFile(filepath.Join(root, "lib", "lib.go"), []byte("package lib\n\ntype Lib struct {\n\tN int\n\tM string\n}\n"), 0o644))
	after := prepareLayered(t, builder, root, overlay)

	assert.NotEqual(t, before.Key(), after.Key())
	assert.Same(t, before.Layers()[0], after.Layers()[0])
	assert.Equal(t, 2, after.Stats().PackagesEncoded)
	assert.Equal(t, prepareWhole(t, root, overlay).mustTypeData(t), after.mustTypeData(t))
}

func TestOneStorePerUniverseKey(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeLayeredModule(t, layeredModuleFiles())
	builder := NewTypeBuilder(inspector_dto.Config{BaseDir: root, ModuleName: layeredModuleName})
	overlay := overlayOf(t, root)
	otherPath := filepath.Join(root, "other", "other.go")

	var previous *PreparedTypes
	for edit := range 3 {
		prepared := prepareLayered(t, builder, root, withEditedFile(overlay, otherPath,
			fmt.Sprintf("package other\n\ntype Other struct {\n\tField%d int\n}\n", edit)))
		if previous != nil {
			assert.Same(t, previous.mustTypeData(t).Packages["fmt"], prepared.mustTypeData(t).Packages["fmt"])
		}
		previous = prepared
	}
	stats := builder.LayerStats()
	assert.Equal(t, 1, stats.Stores)
	assert.Equal(t, 1, stats.Views)
}

func TestViewIndexPartialsAreBuiltOncePerView(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeLayeredModule(t, layeredModuleFiles())
	builder := NewTypeBuilder(inspector_dto.Config{BaseDir: root, ModuleName: layeredModuleName})
	overlay := overlayOf(t, root)
	otherPath := filepath.Join(root, "other", "other.go")

	for edit := range 10 {
		edited := withEditedFile(overlay, otherPath, fmt.Sprintf("package other\n\nimport \"strings\"\n\ntype Other struct {\n\tBuilder strings.Builder\n}\n\nfunc (Other) Edit%d() {}\n", edit))
		prepared := prepareLayered(t, builder, root, edited)
		querier := prepared.Querier()
		querier.mustImplementationIndex(t)
		querier.mustTypeHierarchyIndex(t)
		querier.mustAllSymbols(t)
		if edit == 9 {
			whole := prepareWhole(t, root, edited).Querier()
			assert.Equal(t, whole.mustImplementationIndex(t).interfaceToImplementors, querier.mustImplementationIndex(t).interfaceToImplementors)
			assert.Equal(t, whole.mustTypeHierarchyIndex(t).embeddedToTypes, querier.mustTypeHierarchyIndex(t).embeddedToTypes)
			assert.ElementsMatch(t, whole.mustAllSymbols(t), querier.mustAllSymbols(t))
		}
	}
	stats := builder.LayerStats()
	assert.Equal(t, int64(3), stats.ViewIndexPartialBuilds)
	assert.Equal(t, int64(30), stats.ModuleIndexPartialBuilds)
}

func TestModuleSymbolsCoverOnlyTheModuleLayer(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeLayeredModule(t, layeredModuleFiles())
	builder := NewTypeBuilder(inspector_dto.Config{BaseDir: root, ModuleName: layeredModuleName})
	prepared := prepareLayered(t, builder, root, overlayOf(t, root))

	symbols := prepared.Querier().mustModuleSymbols(t)
	require.NotEmpty(t, symbols)
	for _, symbol := range symbols {
		_, inModule := prepared.Layers()[1].Packages().Handle(symbol.PackagePath)
		assert.True(t, inModule, symbol.PackagePath)
	}
	assert.Greater(t, len(prepared.Querier().mustAllSymbols(t)), len(symbols))
}

type layerFixtureSpec struct {
	ModuleName  string `json:"moduleName"`
	ShouldError bool   `json:"shouldError"`
}

type layerFixture struct {
	overlay map[string][]byte
	config  inspector_dto.Config
	name    string
}

func loadLayerFixtures(t *testing.T) []layerFixture {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "inspector_test", "builder", "testdata"))
	require.NoError(t, err)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)

	fixtures := make([]layerFixture, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		specBytes, err := os.ReadFile(filepath.Join(root, entry.Name(), "testspec.json"))
		require.NoError(t, err)
		var spec layerFixtureSpec
		require.NoError(t, json.Unmarshal(specBytes, &spec))
		if spec.ShouldError {
			continue
		}
		sourceDir := filepath.Join(root, entry.Name(), "src")
		fixtures = append(fixtures, layerFixture{
			overlay: readGoSources(t, sourceDir),
			config:  inspector_dto.Config{BaseDir: sourceDir, ModuleName: spec.ModuleName},
			name:    entry.Name(),
		})
	}
	return fixtures
}

func readGoSources(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	sources := map[string][]byte{}
	require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return walkErr
		}
		content, err := os.ReadFile(path)
		sources[path] = content
		return err
	}))
	return sources
}

func prepareFixture(t *testing.T, builder *TypeBuilder, fixture layerFixture) *PreparedTypes {
	t.Helper()
	prepared, err := builder.PrepareForBuild(t.Context(), &inspector_dto.TypeBuildRequest{
		Overlay:  fixture.overlay,
		Universe: inspector_dto.UniverseKey{},
		Config:   fixture.config,
	})
	require.NoError(t, err, fixture.name)
	return prepared
}

func TestLayeredTypeDataEqualsWholeClosureOnEveryFixture(t *testing.T) {
	if testing.Short() {
		t.Skip("loads every inspector builder fixture")
	}
	layeredCount := 0
	for _, fixture := range loadLayerFixtures(t) {
		t.Run(fixture.name, func(t *testing.T) {
			whole := prepareFixture(t, NewTypeBuilder(fixture.config, WithoutTypeLayers()), fixture)
			layered := prepareFixture(t, NewTypeBuilder(fixture.config), fixture)

			require.Nil(t, whole.Layers())
			require.Equal(t, whole.mustTypeData(t), layered.mustTypeData(t))
			if fixture.config.ModuleName != "" {
				require.Len(t, layered.Layers(), 2)
				layeredCount++
			}

			wholeQuerier, layeredQuerier := whole.Querier(), layered.Querier()
			require.Equal(t, wholeQuerier.mustImplementationIndex(t).interfaceToImplementors,
				layeredQuerier.mustImplementationIndex(t).interfaceToImplementors)
			require.Equal(t, wholeQuerier.mustTypeHierarchyIndex(t).typeToEmbedded,
				layeredQuerier.mustTypeHierarchyIndex(t).typeToEmbedded)
			require.Equal(t, wholeQuerier.mustTypeHierarchyIndex(t).embeddedToTypes,
				layeredQuerier.mustTypeHierarchyIndex(t).embeddedToTypes)
			require.ElementsMatch(t, wholeQuerier.mustAllSymbols(t), layeredQuerier.mustAllSymbols(t))
		})
	}
	require.Positive(t, layeredCount)
}
