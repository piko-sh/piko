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

package wasm_adapters

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/wasm/wasm_data"
	"piko.sh/piko/internal/wasm/wasm_domain"
	"piko.sh/piko/internal/wasm/wasm_dto"
)

func TestValidateGenerateRequest_AcceptsEmptySources(t *testing.T) {
	t.Parallel()

	limits := generatorLimits{MaxFileCount: 1, MaxTotalBytes: 1, MaxFileBytes: 1}
	response := validateGenerateRequest(&wasm_dto.GenerateFromSourcesRequest{}, limits)
	assert.Nil(t, response, "empty sources should fall through to the no-files-found path")
}

func TestValidateGenerateRequest_RejectsTooManyFiles(t *testing.T) {
	t.Parallel()

	limits := generatorLimits{MaxFileCount: 2, MaxTotalBytes: 1024, MaxFileBytes: 1024}
	sources := map[string]string{
		"a.pk": "a", "b.pk": "b", "c.pk": "c",
	}
	response := validateGenerateRequest(&wasm_dto.GenerateFromSourcesRequest{Sources: sources}, limits)
	require.NotNil(t, response)
	assert.False(t, response.Success)
	assert.Contains(t, response.Error, "exceeds limit")
}

func TestValidateGenerateRequest_RejectsOversizedFile(t *testing.T) {
	t.Parallel()

	limits := generatorLimits{MaxFileCount: 10, MaxTotalBytes: 1024, MaxFileBytes: 4}
	sources := map[string]string{"big.pk": "longer than four bytes"}
	response := validateGenerateRequest(&wasm_dto.GenerateFromSourcesRequest{Sources: sources}, limits)
	require.NotNil(t, response)
	assert.Contains(t, response.Error, "per-file limit")
}

func TestValidateGenerateRequest_RejectsAggregateOverflow(t *testing.T) {
	t.Parallel()

	limits := generatorLimits{MaxFileCount: 10, MaxTotalBytes: 8, MaxFileBytes: 1024}
	sources := map[string]string{"a.pk": "12345", "b.pk": "12345"}
	response := validateGenerateRequest(&wasm_dto.GenerateFromSourcesRequest{Sources: sources}, limits)
	require.NotNil(t, response)
	assert.Contains(t, response.Error, "aggregate source size")
}

func TestValidateGenerateRequest_AllowsZeroLimitsAsUnlimited(t *testing.T) {
	t.Parallel()

	limits := generatorLimits{}
	sources := map[string]string{"a.pk": strings.Repeat("x", 1024*1024)}
	response := validateGenerateRequest(&wasm_dto.GenerateFromSourcesRequest{Sources: sources}, limits)
	assert.Nil(t, response, "zero on every limit means unlimited")
}

func TestGeneratorAdapter_DefaultLimits(t *testing.T) {
	t.Parallel()

	adapter := NewGeneratorAdapter()
	assert.Equal(t, defaultMaxGenerateSourceFiles, adapter.limits.MaxFileCount)
	assert.Equal(t, defaultMaxGenerateSourceBytes, adapter.limits.MaxTotalBytes)
	assert.Equal(t, defaultMaxGenerateFileBytes, adapter.limits.MaxFileBytes)
}

func TestGeneratorAdapter_WithGeneratorLimitsOverride(t *testing.T) {
	t.Parallel()

	adapter := NewGeneratorAdapter(WithGeneratorLimits(7, 8, 9))
	assert.Equal(t, 7, adapter.limits.MaxFileCount)
	assert.Equal(t, 8, adapter.limits.MaxTotalBytes)
	assert.Equal(t, 9, adapter.limits.MaxFileBytes)
}

func TestGeneratorAdapter_Generate_RejectsOversizeRequest(t *testing.T) {
	t.Parallel()

	adapter := NewGeneratorAdapter(WithGeneratorLimits(1, 1024, 1024))
	request := &wasm_dto.GenerateFromSourcesRequest{
		Sources: map[string]string{"a.pk": "x", "b.pk": "y"},
	}
	response, err := adapter.Generate(t.Context(), request)
	require.NoError(t, err)
	require.NotNil(t, response)
	assert.False(t, response.Success)
	assert.Contains(t, response.Error, "exceeds limit", "the validation gate must reject before stdlib lookup")
}

func TestValidateGenerateRequestZeroDisablesLimits(t *testing.T) {
	t.Parallel()

	request := &wasm_dto.GenerateFromSourcesRequest{
		Sources: map[string]string{"a.pk": strings.Repeat("x", 64), "b.pk": "y"},
	}
	assert.Nil(t, validateGenerateRequest(request, generatorLimits{}))
	assert.NotNil(t, validateGenerateRequest(request, generatorLimits{MaxFileBytes: 8}))
}

func TestGeneratorAdapter_Generate_RejectsNilRequest(t *testing.T) {
	t.Parallel()

	adapter := NewGeneratorAdapter()
	response, err := adapter.Generate(t.Context(), nil)
	require.NoError(t, err)
	require.NotNil(t, response)
	assert.False(t, response.Success)
	assert.Contains(t, response.Error, "nil")
}

func TestConvertArtefacts_PrecedenceGeneratorWinsOverFSWriter(t *testing.T) {
	t.Parallel()

	adapter := NewGeneratorAdapter()
	fsWriter := NewInMemoryFSWriter()
	require.NoError(t, fsWriter.WriteFile(t.Context(), "shared/path.go", []byte("from-fs")))

	generatorArtefacts := []*generator_domain.EmittedComponent{{
		GeneratedArtefact: generator_dto.GeneratedArtefact{
			SuggestedPath: "shared/path.go",
			Content:       []byte("from-generator"),
		},
	}}

	result := adapter.convertArtefacts(generatorArtefacts, fsWriter, nil, nil)
	assert.Len(t, result, 1, "duplicate path must be deduplicated")
	assert.Equal(t, "from-generator", result[0].Content, "generator artefact wins on collision")
}

func TestConvertArtefacts_PrecedenceFSWriterWinsOverPKJS(t *testing.T) {
	t.Parallel()

	adapter := NewGeneratorAdapter()
	fsWriter := NewInMemoryFSWriter()
	require.NoError(t, fsWriter.WriteFile(t.Context(), "pk-js/pages/x.js", []byte("from-fs")))

	pkJSEmitter := NewInMemoryPKJSEmitter()
	require.NoError(t, pkJSEmitter.Put("pk-js/pages/x.js", "from-pkjs"))

	result := adapter.convertArtefacts(nil, fsWriter, pkJSEmitter, nil)
	assert.Len(t, result, 1)
	assert.Equal(t, "from-fs", result[0].Content, "fsWriter precedes pkJSEmitter on duplicate paths")
}

func TestConvertArtefacts_MergesUniquePathsFromAllThreeSources(t *testing.T) {
	t.Parallel()

	adapter := NewGeneratorAdapter()
	fsWriter := NewInMemoryFSWriter()
	require.NoError(t, fsWriter.WriteFile(t.Context(), "register.go", []byte("reg")))

	pkJSEmitter := NewInMemoryPKJSEmitter()
	require.NoError(t, pkJSEmitter.Put("pk-js/components/c.js", "comp"))

	generatorArtefacts := []*generator_domain.EmittedComponent{{
		GeneratedArtefact: generator_dto.GeneratedArtefact{
			SuggestedPath: "pages/p.go",
			Content:       []byte("page"),
		},
	}}

	result := adapter.convertArtefacts(generatorArtefacts, fsWriter, pkJSEmitter, nil)
	require.Len(t, result, 3)

	paths := make(map[string]string, len(result))
	for _, artefact := range result {
		paths[artefact.Path] = artefact.Content
	}
	assert.Equal(t, "page", paths["pages/p.go"])
	assert.Equal(t, "reg", paths["register.go"])
	assert.Equal(t, "comp", paths["pk-js/components/c.js"])
}

func TestParsePositiveInt(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		input   string
		want    int
		wantErr bool
	}{
		"positive":      {"42", 42, false},
		"zero rejected": {"0", 0, true},
		"negative":      {"-1", 0, true},
		"empty":         {"", 0, true},
		"non-digit":     {"abc", 0, true},
	}
	for name, scenario := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := parsePositiveInt(scenario.input)
			if scenario.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, scenario.want, got)
		})
	}
}

func TestLocationFromError_ParsesGoStyleLineColumn(t *testing.T) {
	t.Parallel()

	err := newPositionedError("file.pkc:12:7: parse error: unexpected EOF")
	loc := locationFromError(err, "components/foo.pkc")
	assert.Equal(t, "components/foo.pkc", loc.FilePath)
	assert.Equal(t, 12, loc.Line)
	assert.Equal(t, 7, loc.Column)
}

func TestLocationFromError_NoMatchYieldsBareLocation(t *testing.T) {
	t.Parallel()

	err := newPositionedError("opaque error with no position")
	loc := locationFromError(err, "components/foo.pkc")
	assert.Equal(t, "components/foo.pkc", loc.FilePath)
	assert.Zero(t, loc.Line)
	assert.Zero(t, loc.Column)
}

func newPositionedError(s string) error {
	return &fixedError{message: s}
}

type fixedError struct {
	message string
}

func (e *fixedError) Error() string {
	return e.message
}

func TestNewSourceEntryPoint(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name       string
		sourcePath string
		wantPath   string
		wantPage   bool
		wantPublic bool
	}{
		{name: "page", sourcePath: "pages/home.pk", wantPath: "playground/pages/home.pk", wantPage: true, wantPublic: true},
		{name: "pages deeper in the tree is not the pages directory", sourcePath: "app/pages/home.pk", wantPath: "playground/app/pages/home.pk"},
		{name: "partial", sourcePath: "partials/card.pk", wantPath: "playground/partials/card.pk", wantPage: false},
		{name: "error page is public but not routable", sourcePath: "pages/!404.pk", wantPath: "playground/pages/!404.pk", wantPublic: true},
		{name: "misnamed error page stays private", sourcePath: "pages/!oops.pk", wantPath: "playground/pages/!oops.pk"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			entryPoint := newSourceEntryPoint("playground", testCase.sourcePath)
			assert.Equal(t, testCase.wantPath, entryPoint.Path)
			assert.Equal(t, testCase.wantPage, entryPoint.IsPage)
			assert.Equal(t, testCase.wantPublic, entryPoint.IsPublic)
		})
	}
}

func TestGeneratorAdapter_DiscoverEntryPoints(t *testing.T) {
	t.Parallel()

	sources := map[string]string{
		"pages/home.pk":            "<template></template>",
		"partials/card.pk":         "<template></template>",
		"components/pp-button.pkc": "<template></template>",
		"main.go":                  "package main",
	}

	entryPoints := NewGeneratorAdapter().discoverEntryPoints(sources, "playground")

	paths := make([]string, 0, len(entryPoints))
	for _, entryPoint := range entryPoints {
		paths = append(paths, entryPoint.Path)
	}
	assert.ElementsMatch(t, []string{"playground/pages/home.pk", "playground/partials/card.pk"}, paths)
}

func TestGeneratorAdapter_CreateGeneratorService(t *testing.T) {
	t.Parallel()

	adapter := NewGeneratorAdapter()
	request := &wasm_dto.GenerateFromSourcesRequest{}
	annotator := NewInMemoryAnnotatorService(map[string]string{}, "playground", nil)

	writer, service, failure := adapter.createGeneratorService(t.Context(), request, "playground", annotator)

	require.Nil(t, failure)
	assert.NotNil(t, writer)
	assert.NotNil(t, service)
}

func TestWASMPageSourcesFollowTheirManifestPackages(t *testing.T) {
	adapter := NewGeneratorAdapter()
	manifest := &pagecontract_dto.Manifest{Pages: map[string]pagecontract_dto.ManifestPageEntry{}}
	var inputs []*generator_domain.EmittedComponent
	for _, name := range []string{"right", "left"} {
		path := "pages/" + name + ".pk"
		pkg := "example.test/dist/" + name
		manifest.Pages[path] = pagecontract_dto.ManifestPageEntry{PackagePath: pkg, OriginalSourcePath: path}
		inputs = append(inputs, &generator_domain.EmittedComponent{Component: &annotator_dto.VirtualComponent{CanonicalGoPackagePath: pkg, IsPage: true}, GeneratedArtefact: generator_dto.GeneratedArtefact{SuggestedPath: "dist/" + name + "/page.go"}})
	}
	exported := adapter.convertManifest(manifest)
	actual := adapter.convertArtefacts(inputs, NewInMemoryFSWriter(), nil, manifest)
	for i, want := range []string{"pages/right.pk", "pages/left.pk"} {
		require.Equal(t, want, actual[i].SourcePath)
		require.Equal(t, want, exported.Pages[want].OriginalSourcePath)
	}
}

func TestManifestSourcePathsCoversEveryComponentKind(t *testing.T) {
	t.Parallel()

	manifest := &pagecontract_dto.Manifest{
		Pages:      map[string]pagecontract_dto.ManifestPageEntry{"pages/home.pk": {PackagePath: "example.test/dist/home", OriginalSourcePath: "pages/home.pk"}},
		Partials:   map[string]pagecontract_dto.ManifestPartialEntry{"partials/card.pk": {PackagePath: "example.test/dist/card", OriginalSourcePath: "partials/card.pk"}},
		Emails:     map[string]pagecontract_dto.ManifestEmailEntry{"emails/welcome.pk": {PackagePath: "example.test/dist/welcome", OriginalSourcePath: "emails/welcome.pk"}},
		Pdfs:       map[string]pagecontract_dto.ManifestPdfEntry{"pdfs/invoice.pk": {PackagePath: "example.test/dist/invoice", OriginalSourcePath: "pdfs/invoice.pk"}},
		ErrorPages: map[string]pagecontract_dto.ManifestErrorPageEntry{"pages/!404.pk": {PackagePath: "example.test/dist/notfound", OriginalSourcePath: "pages/!404.pk"}},
	}

	assert.Equal(t, map[string]string{
		"example.test/dist/home":     "pages/home.pk",
		"example.test/dist/card":     "partials/card.pk",
		"example.test/dist/welcome":  "emails/welcome.pk",
		"example.test/dist/invoice":  "pdfs/invoice.pk",
		"example.test/dist/notfound": "pages/!404.pk",
	}, manifestSourcePaths(manifest))
	assert.Empty(t, manifestSourcePaths(nil))
}

func TestWASMPublicPageRoutePatterns(t *testing.T) {
	response, err := NewGeneratorAdapter(WithStdlibDataGetter(embeddedStdlibTypes)).Generate(t.Context(), &wasm_dto.GenerateFromSourcesRequest{
		Sources:    map[string]string{"pages/alpha.pk": "<template><p>A</p></template>", "pages/group/beta.pk": "<template><p>B</p></template>"},
		ModuleName: "example.test/app",
	})
	require.NoError(t, err)
	require.True(t, response.Success, response.Error)
	for file, route := range map[string]string{"pages/alpha.pk": "/alpha", "pages/group/beta.pk": "/group/beta"} {
		p := response.Manifest.Pages[file]
		require.Equal(t, file, p.OriginalSourcePath)
		require.Equal(t, route, p.RoutePatterns["en"])
	}
}

func TestWASMGenerateReturnsTheStagedActionsModule(t *testing.T) {
	response, err := NewGeneratorAdapter(WithStdlibDataGetter(embeddedStdlibTypes)).Generate(t.Context(), &wasm_dto.GenerateFromSourcesRequest{
		Sources:    map[string]string{"pages/index.pk": "<template><p>A</p></template>"},
		ModuleName: "example.test/app",
	})
	require.NoError(t, err)
	require.True(t, response.Success, response.Error)

	byPath := make(map[string]wasm_dto.GeneratedArtefact, len(response.Artefacts))
	for _, artefact := range response.Artefacts {
		byPath[artefact.Path] = artefact
	}
	typeScript, ok := byPath["dist/ts/actions.gen.ts"]
	require.True(t, ok, "the staged actions TypeScript reaches the playground: %v", response.Artefacts)
	actionsScript, ok := byPath["pk-js/pk/actions.gen.js"]
	require.True(t, ok, "the actions module is compiled from the staged TypeScript")
	assert.Contains(t, typeScript.Content, "export const action = {}")
	assert.Contains(t, actionsScript.Content, "export const action = {}")
}

func TestApplyStagedGenerationKeepsRealActionsAndStoresScripts(t *testing.T) {
	t.Parallel()

	fsWriter := NewInMemoryFSWriter()
	scripts := NewInMemoryPKJSEmitter()
	staged := &generator_domain.StagedGeneration{
		Files: []generator_domain.StagedFile{
			{Path: "dist/actions/registry.go", Content: []byte("package actions")},
			{Path: "dist/ts/actions.gen.ts", Content: []byte("export const action = { user };")},
		},
		Scripts:    []generator_domain.CompiledScript{{ID: "pk-js/pk/actions.gen.js", Code: []byte("export const action = { user };")}},
		Generation: 1,
	}

	require.NoError(t, applyStagedGeneration(t.Context(), staged, fsWriter, scripts))

	assert.Equal(t, "package actions", string(fsWriter.GetWrittenFiles()["dist/actions/registry.go"]))
	assert.Equal(t, "export const action = { user };", scripts.GetArtefacts()["pk-js/pk/actions.gen.js"])
}

func embeddedStdlibTypes() (wasm_domain.StdlibTypes, error) {
	packages, err := wasm_data.GetStdlibPackages()
	if err != nil {
		return nil, err
	}
	return newStdlibTypes(packages), nil
}
