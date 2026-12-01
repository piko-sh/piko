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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

func TestReleasedTemplateOf_KeepsTheNamesReferenceChecksRead(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		template string
	}{
		{name: "static names", template: `<div p-ref="panel" modal="confirm" partial_name="card list"></div>`},
		{name: "bound names", template: `<div :p-ref="state.Ref" :modal="state.Modal" :partial_name="state.Name"></div>`},
		{name: "raw html", template: `<div p-html="'x'"></div><section p-ref="outer"><span modal="inner"></span></section>`},
		{name: "no names", template: `<p>plain</p>`},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			tree := parseReferenceTemplate(t, testCase.template, "")

			fromTree := newTemplateNames()
			fromTree.addTree(tree)
			fromReleased := newTemplateNames()
			fromReleased.addReleased(releasedTemplateOf(tree))

			assert.Equal(t, fromTree, fromReleased)
		})
	}
}

func TestRestoreTemplate_ParsesTheSnapshotContent(t *testing.T) {
	t.Parallel()
	path := "/site/pages/index.pk"
	released := &annotator_dto.ParsedComponent{SourcePath: path, ReleasedTemplate: &annotator_dto.ReleasedTemplate{}}
	graph := &annotator_dto.ComponentGraph{
		AllSourceContents: map[string][]byte{path: []byte("<template><p>kept</p></template>\n")},
	}

	restored, err := restoreTemplate(t.Context(), standaloneComponentSource(), graph, released)

	require.NoError(t, err)
	require.NotNil(t, restored.Template)
	assert.Nil(t, restored.ReleasedTemplate)
	assert.NotNil(t, released.ReleasedTemplate)
}

func TestRestoreTemplate_RefusesWhenTheSnapshotLacksTheContent(t *testing.T) {
	t.Parallel()
	released := &annotator_dto.ParsedComponent{SourcePath: "/site/pages/index.pk", ReleasedTemplate: &annotator_dto.ReleasedTemplate{}}
	graph := &annotator_dto.ComponentGraph{AllSourceContents: map[string][]byte{}}

	restored, err := restoreTemplate(t.Context(), standaloneComponentSource(), graph, released)

	require.ErrorIs(t, err, errReleasedTemplateLost)
	require.ErrorIs(t, err, errReleasedContentMissing)
	assert.Nil(t, restored)
}

func TestRestoreTemplate_RefusesContentWithoutATemplate(t *testing.T) {
	t.Parallel()
	path := "/site/pages/index.pk"
	released := &annotator_dto.ParsedComponent{SourcePath: path, ReleasedTemplate: &annotator_dto.ReleasedTemplate{}}
	graph := &annotator_dto.ComponentGraph{AllSourceContents: map[string][]byte{path: []byte("")}}

	restored, err := restoreTemplate(t.Context(), standaloneComponentSource(), graph, released)

	require.ErrorIs(t, err, errReleasedTemplateLost)
	assert.Nil(t, restored)
}

func TestReleaseTemplates_ReleasesOnlyComponentsNothingImportsOrKeeps(t *testing.T) {
	t.Parallel()

	page := releaseTestComponent(t, "/app/pages/home.pk", "page", `<div p-ref="hero">{{ fmt.Sprint(state.X) }} {{ strings.ToUpper }}</div>`)
	importedPage := releaseTestComponent(t, "/app/pages/shared.pk", "page", `<p>shared</p>`)
	openPage := releaseTestComponent(t, "/app/pages/open.pk", "page", `<p>open</p>`)
	partial := releaseTestComponent(t, "/app/partials/card.pk", "partial", `<p>card</p>`)

	snapshot := releaseTestSnapshot(map[string]*annotator_dto.ParsedComponent{
		"home": page, "shared": importedPage, "open": openPage, "card": partial,
	}, map[string]map[string]string{"home": {"card": "card", "shared": "shared"}})
	service := &AnnotatorService{cache: &memoComponentCache{entries: map[string]*annotator_dto.ParsedComponent{}}}

	keepOpen := annotator_dto.ParseRetention{Keep: func(sourcePath string) bool { return sourcePath == "/app/pages/open.pk" }}
	released := service.releaseTemplates(t.Context(), snapshot, keepOpen)

	require.NotSame(t, snapshot, released)
	home := released.ComponentGraph.Components["home"]
	assert.Nil(t, home.Template)
	require.NotNil(t, home.ReleasedTemplate)
	assert.Equal(t, []string{"hero"}, home.ReleasedTemplate.Refs)
	assert.Same(t, home, released.VirtualModule.ComponentsByHash["home"].Source)
	for _, kept := range []string{"shared", "open", "card"} {
		assert.Same(t, snapshot.ComponentGraph.Components[kept], released.ComponentGraph.Components[kept], kept)
	}
	assert.NotNil(t, page.Template, "the snapshot that was released is never written")
	assert.Nil(t, page.ReleasedTemplate)
	assert.Equal(t, templateImportAliases(page), templateImportAliases(home), "released facts give the same template aliases")
	assert.Equal(t, Phase1ProjectionOf(page).Digest(), Phase1ProjectionOf(home).Digest(), "released facts give the same phase 1 projection")
	assert.Same(t, released, service.releaseTemplates(t.Context(), released, keepOpen), "a released snapshot has nothing left to release")
}

func TestSweepParsesAfterRun_KeepsReleasedCopiesAndDropsEarlierContents(t *testing.T) {
	t.Parallel()

	page := releaseTestComponent(t, "/app/pages/home.pk", "page", `<p>home</p>`)
	stalePage := releaseTestComponent(t, "/app/pages/home.pk", "page", `<p>older content</p>`)
	partial := releaseTestComponent(t, "/app/partials/card.pk", "partial", `<p>card</p>`)
	foreign := releaseTestComponent(t, "/elsewhere/pages/other.pk", "page", `<p>other module</p>`)
	snapshot := releaseTestSnapshot(map[string]*annotator_dto.ParsedComponent{"home": page, "card": partial}, nil)
	snapshot.ComponentGraph.AllSourceContents["/app/pages/home.pk"] = []byte("home content")
	snapshot.ComponentGraph.AllSourceContents["/app/partials/card.pk"] = []byte("card content")

	resolver := &resolver_domain.MockResolver{
		GetBaseDirFunc:    func() string { return "/app" },
		GetModuleNameFunc: func() string { return "app" },
	}
	key := func(path, content string) string { return generateCacheKey("/app", "app", path, []byte(content)) }
	cache := &memoComponentCache{entries: map[string]*annotator_dto.ParsedComponent{
		key("/app/pages/home.pk", "home content"):    page,
		key("/app/pages/home.pk", "older content"):   stalePage,
		key("/app/partials/card.pk", "card content"): partial,
		"foreign": foreign,
	}}
	service := &AnnotatorService{cache: cache, resolver: resolver}
	options := &annotationOptions{}
	WithTemplateRelease(annotator_dto.ParseRetention{})(options)

	published := service.templatesReleasedForRun(t.Context(), options, snapshot)
	service.sweepParsesAfterRun(t.Context(), options, published)

	require.Len(t, cache.entries, 3, "the parse of an earlier content of a graph file is dropped")
	cachedHome := cache.entries[key("/app/pages/home.pk", "home content")]
	require.NotNil(t, cachedHome)
	assert.NotSame(t, page, cachedHome, "the parse is replaced by a copy, never written")
	assert.Nil(t, cachedHome.Template)
	assert.Same(t, published.ComponentGraph.Components["home"].ReleasedTemplate, cachedHome.ReleasedTemplate)
	assert.NotNil(t, page.Template)
	assert.Same(t, partial, cache.entries[key("/app/partials/card.pk", "card content")])
	assert.Same(t, foreign, cache.entries["foreign"], "a file outside the graph is left alone")
}

func TestReleaseTemplates_ReturnsTheSnapshotWhenNothingIsReleasable(t *testing.T) {
	t.Parallel()

	partial := releaseTestComponent(t, "/app/partials/card.pk", "partial", `<p>card</p>`)
	snapshot := releaseTestSnapshot(map[string]*annotator_dto.ParsedComponent{"card": partial}, nil)
	service := &AnnotatorService{cache: &memoComponentCache{entries: map[string]*annotator_dto.ParsedComponent{}}}

	assert.Same(t, snapshot, service.releaseTemplates(t.Context(), snapshot, annotator_dto.ParseRetention{}))

}

func TestNewExpansionContext_RefusesAReleasedTemplate(t *testing.T) {
	t.Parallel()

	page := releaseTestComponent(t, "/app/pages/home.pk", "page", `<p>home</p>`)
	graph := &annotator_dto.ComponentGraph{Components: map[string]*annotator_dto.ParsedComponent{"home": releasedCopyOf(page)}}

	_, _, _, err := newExpansionContext(&PartialExpander{}, graph, "home")

	require.ErrorIs(t, err, errTemplateReleased)
}

func releaseTestComponent(t *testing.T, sourcePath, componentType, template string) *annotator_dto.ParsedComponent {
	t.Helper()
	return &annotator_dto.ParsedComponent{
		SourcePath:    sourcePath,
		ComponentType: componentType,
		Template:      parseReferenceTemplate(t, template, ""),
	}
}

func releaseTestSnapshot(components map[string]*annotator_dto.ParsedComponent, imports map[string]map[string]string) *IntrospectionSnapshot {
	graph := &annotator_dto.ComponentGraph{
		Components:        components,
		AllSourceContents: map[string][]byte{},
		PathToHashedName:  map[string]string{},
		HashedNameToPath:  map[string]string{},
	}
	virtualModule := &annotator_dto.VirtualModule{
		Graph:              graph,
		ComponentsByHash:   map[string]*annotator_dto.VirtualComponent{},
		ComponentsByGoPath: map[string]*annotator_dto.VirtualComponent{},
	}
	for hashedName, component := range components {
		graph.PathToHashedName[component.SourcePath] = hashedName
		graph.HashedNameToPath[hashedName] = component.SourcePath
		virtualModule.ComponentsByHash[hashedName] = &annotator_dto.VirtualComponent{
			Source:          component,
			HashedName:      hashedName,
			PikoAliasToHash: imports[hashedName],
		}
	}
	return &IntrospectionSnapshot{ComponentGraph: graph, VirtualModule: virtualModule, TypeResolver: nil}
}
