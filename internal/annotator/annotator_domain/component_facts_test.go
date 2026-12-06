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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/annotator/annotator_test/componentguard"
)

const (
	factsTestContent = "<template><p>{{ state.Name }}</p></template>\n<script type=\"application/x-go\">\npackage main\n\ntype Response struct{ Name string }\n\nfunc Render() Response { return Response{} }\n</script>\n"
)

func newFactsTestSource() (*ComponentFactsSource, *memoComponentCache) {
	cache := &memoComponentCache{entries: make(map[string]*annotator_dto.ParsedComponent)}
	return NewComponentFactsSource(cache, AnnotatorPathsConfig{PagesSourceDir: "pages", PartialsSourceDir: "partials"}), cache
}

func TestComponentFactsSource_SharesOneParseWithTheGraphBuilder(t *testing.T) {
	t.Parallel()
	source, cache := newFactsTestSource()
	resolver := newGraphBuilderMockResolver("example.com/site", "/site")
	path := "/site/pages/index.pk"

	facts, err := source.ComponentFacts(t.Context(), resolver, path, []byte(factsTestContent))
	require.NoError(t, err)
	assert.NotEmpty(t, facts.ScriptHash)
	assert.NotEmpty(t, facts.Phase1Digest)
	assert.NotEmpty(t, facts.InterfaceDigest)

	builder := NewGraphBuilder(resolver, nil, cache, source.pathsConfig, false).withComponentParses(source.parseLedger())
	fromGraph, err := builder.componentFor(t.Context(), path, []byte(factsTestContent))
	require.NoError(t, err)
	fromSource, err := source.Component(t.Context(), resolver, path, []byte(factsTestContent))
	require.NoError(t, err)

	assert.Same(t, fromGraph, fromSource)
	assert.Equal(t, "page", fromGraph.ComponentType)
	assert.Equal(t, "example.com/site/pages/index.pk", fromGraph.ModuleImportPath)
	assert.Equal(t, annotator_dto.ParseStats{ParsePKCalls: 1, FactsComputed: 1}, source.ParseStats())
}

func TestComponentFactsSource_MemoisesFactsPerContent(t *testing.T) {
	t.Parallel()
	source, _ := newFactsTestSource()
	resolver := newGraphBuilderMockResolver("example.com/site", "/site")
	path := "/site/pages/index.pk"
	edited := strings.Replace(factsTestContent, "<p>", "<p class=\"x\">", 1)

	for range 3 {
		_, err := source.ComponentFacts(t.Context(), resolver, path, []byte(factsTestContent))
		require.NoError(t, err)
		_, err = source.ComponentFacts(t.Context(), resolver, path, []byte(edited))
		require.NoError(t, err)
	}

	assert.Equal(t, annotator_dto.ParseStats{ParsePKCalls: 2, FactsComputed: 2}, source.ParseStats())
}

func TestComponentFactsSource_NeverMergesEntriesAcrossModuleRoots(t *testing.T) {
	t.Parallel()
	source, cache := newFactsTestSource()
	path := "/shared/pages/index.pk"
	resolvers := map[string]*struct {
		baseDir    string
		moduleName string
	}{
		"root a":        {baseDir: "/shared", moduleName: "example.com/a"},
		"root b":        {baseDir: "/shared/pages", moduleName: "example.com/a"},
		"other module":  {baseDir: "/shared", moduleName: "example.com/b"},
		"elsewhere too": {baseDir: "/elsewhere", moduleName: "example.com/a"},
	}

	components := make(map[*annotator_dto.ParsedComponent]string)
	for name, module := range resolvers {
		resolver := newGraphBuilderMockResolver(module.moduleName, module.baseDir)
		_, err := source.ComponentFacts(t.Context(), resolver, path, []byte(factsTestContent))
		require.NoError(t, err)
		component, err := source.Component(t.Context(), resolver, path, []byte(factsTestContent))
		require.NoError(t, err)
		components[component] = name
	}

	assert.Len(t, components, len(resolvers), "each module root and module name keeps its own entry")
	assert.Len(t, cache.entries, len(resolvers))
	assert.Equal(t, uint64(len(resolvers)), source.ParseStats().ParsePKCalls)
	for component, name := range components {
		module := resolvers[name]
		resolver := newGraphBuilderMockResolver(module.moduleName, module.baseDir)
		builder := NewGraphBuilder(resolver, nil, nil, source.pathsConfig, false)
		assert.Equal(t, builder.buildModuleImportPath(path, module.baseDir, component.IsExternal), component.ModuleImportPath, name)
	}
}

func TestComponentFactsSource_RemembersAFailedParse(t *testing.T) {
	t.Parallel()
	source, _ := newFactsTestSource()
	resolver := newGraphBuilderMockResolver("example.com/site", "/site")
	path := "/site/pages/broken.pk"
	broken := []byte("<template><p>{{ a + }}</p></template>")

	facts, err := source.ComponentFacts(t.Context(), resolver, path, broken)
	require.NoError(t, err)
	component, componentErr := source.Component(t.Context(), resolver, path, broken)

	assert.True(t, strings.HasPrefix(facts.Phase1Digest, unparsablePhase1Prefix))
	require.Error(t, componentErr)
	assert.NotNil(t, component, "the partial component is served for fault-tolerant consumers")
	assert.Equal(t, uint64(1), source.ParseStats().ParsePKCalls, "a failed parse is not repeated for the same content")
}

func TestComponentFactsSource_KeysAnUnparsableComponentByItsContent(t *testing.T) {
	t.Parallel()
	source := NewComponentFactsSource(nil, AnnotatorPathsConfig{})

	first, err := source.ComponentFacts(t.Context(), nil, "broken.pk", []byte("<template><p>{{ a + }}</p></template>"))
	require.NoError(t, err)
	second, err := source.ComponentFacts(t.Context(), nil, "broken.pk", []byte("<template><p>{{ a - }}</p></template>"))
	require.NoError(t, err)

	assert.True(t, strings.HasPrefix(first.Phase1Digest, unparsablePhase1Prefix), "a parse failure is marked, not dropped")
	assert.NotEqual(t, first.Phase1Digest, second.Phase1Digest, "two different broken files do not share a key")
}

func TestComponentFacts_Phase1DigestSeesTheInjectedFacadeImport(t *testing.T) {
	t.Parallel()
	source := NewComponentFactsSource(nil, AnnotatorPathsConfig{})

	plain, err := source.ComponentFacts(t.Context(), nil, "a.pk", []byte("<template><p>x</p></template>"))
	require.NoError(t, err)
	facade, err := source.ComponentFacts(t.Context(), nil, "a.pk", []byte("<template><p>{{ piko.Version }}</p></template>"))
	require.NoError(t, err)

	assert.NotEqual(t, plain.Phase1Digest, facade.Phase1Digest, "virtualisation imports the facade, so a template starting to use it changes introspection")
}

func TestPKImportsOfScript_ReadsBackquotedImports(t *testing.T) {
	t.Parallel()

	imports, err := pkImportsOfScript("package main\n\nimport (\n\tcard `partials/card.pk`\n\t\"strings\"\n\tbadge \"partials/badge.pk\"\n)\n")

	require.NoError(t, err)
	assert.Equal(t, []string{"partials/card.pk", "partials/badge.pk"}, imports)
}

func TestWithDefaultBoilerplate_LeavesTheParsedComponentUnchanged(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		content  string
		wantSame bool
	}{
		{name: "no script", content: "<template><p>x</p></template>"},
		{name: "script without defaults", content: "<template><p>x</p></template>\n<script type=\"application/x-go\">\npackage main\n\ntype Props struct{}\n</script>\n"},
		{name: "defaults without the facade import", content: "<template><p>x</p></template>\n<script type=\"application/x-go\">\npackage main\n\nfunc Render() {}\n\nfunc CachePolicy() {}\n</script>\n"},
		{name: "everything present", wantSame: true, content: "<template><p>x</p></template>\n<script type=\"application/x-go\">\npackage main\n\nimport \"piko.sh/piko\"\n\nfunc Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {\n\treturn piko.NoResponse{}, piko.Metadata{}, nil\n}\n\nfunc CachePolicy(r *piko.RequestData) piko.CachePolicy {\n\treturn piko.CachePolicy{}\n}\n</script>\n"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			parsed, _, err := ParsePK(t.Context(), []byte(tc.content), "/site/pages/a.pk")
			require.NoError(t, err)
			before := componentguard.Fingerprint(parsed)

			virtualised := withDefaultBoilerplate(parsed)

			assert.Equal(t, before, componentguard.Fingerprint(parsed))
			require.NotNil(t, virtualised.Script)
			assert.True(t, hasDefaultBoilerplate(virtualised.Script.AST))
			if tc.wantSame {
				assert.Same(t, parsed, virtualised)
				return
			}
			assert.NotSame(t, parsed, virtualised)
			assert.Same(t, parsed.Template, virtualised.Template)
		})
	}
}
