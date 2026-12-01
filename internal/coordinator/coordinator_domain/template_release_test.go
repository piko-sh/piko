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

package coordinator_domain

import (
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

func TestTemplateRelease_TierOneKeepsOnlyImportedAndRetainedTemplates(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	testCases := []struct {
		retention annotator_dto.ParseRetention
		kept      map[string]bool
		name      string
	}{
		{
			name:      "no retention keeps the imported partial",
			retention: annotator_dto.ParseRetention{},
			kept:      map[string]bool{"main.pk": false, "about.pk": false, "header.pk": true},
		},
		{
			name:      "an open document keeps its template",
			retention: annotator_dto.ParseRetention{Keep: func(sourcePath string) bool { return strings.HasSuffix(sourcePath, "about.pk") }},
			kept:      map[string]bool{"main.pk": false, "about.pk": true, "header.pk": true},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			harness := newEntryReuseHarness(t)
			introspection := newMockIntrospectionCache()
			service := newCoordinatorService(harness.annotator, newMockCache(), introspection, harness.reader, harness.resolver, applyCoordinatorOptions())

			result, _ := harness.buildRetaining(t, service, testCase.retention)

			entry := onlyIntrospectionEntry(t, introspection)
			require.Len(t, entry.ComponentGraph.Components, len(testCase.kept))
			for _, component := range entry.ComponentGraph.Components {
				name := filepath.Base(component.SourcePath)
				if testCase.kept[name] {
					assert.NotNil(t, component.Template, name)
					assert.Nil(t, component.ReleasedTemplate, name)
					continue
				}
				assert.Nil(t, component.Template, name)
				assert.NotNil(t, component.ReleasedTemplate, name)
			}
			assert.Same(t, entry.VirtualModule, result.VirtualModule, "the result holds the released module")
			require.Empty(t, harness.cache.Changed(), "release never writes a shared component")
		})
	}
}

func TestTemplateRelease_ParsesAreBoundedAndOutputUnchanged(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	keepPages := annotator_dto.ParseRetention{Keep: func(string) bool { return true }}
	steps := []struct {
		name           string
		path           string
		old            string
		replacement    string
		wantParses     uint64
		wantKeptParses uint64
	}{
		{name: "page template edit", path: "about.pk", old: "<p>This is the about page.</p>", replacement: "<p>Edited about page.</p>", wantParses: 1, wantKeptParses: 1},
		{name: "page script interface edit parses the edited page and the released page it annotates again", path: "about.pk", old: "func Render(", replacement: "type Extra struct{}\n\nfunc Render(", wantParses: 2, wantKeptParses: 1},
		{name: "partial template edit parses the released importers again", path: filepath.Join("partials", "header.pk"), old: "<strong>{{ props.Title }}</strong>", replacement: "<em>{{ props.Title }}</em>", wantParses: 3, wantKeptParses: 1},
		{name: "script interface edit parses the released pages again", path: filepath.Join("partials", "header.pk"), old: "Title string `prop:\"title\"`", replacement: "Title string `prop:\"title\"`\n    Subtitle string `prop:\"subtitle\"`", wantParses: 3, wantKeptParses: 1},
		{name: "second page template edit", path: "main.pk", old: "Welcome Home", replacement: "Welcome Back", wantParses: 1, wantKeptParses: 1},
	}
	for _, retention := range []struct {
		parse annotator_dto.ParseRetention
		name  string
	}{{name: "released", parse: annotator_dto.ParseRetention{}}, {name: "kept", parse: keepPages}} {
		t.Run(retention.name, func(t *testing.T) {
			harness := newEntryReuseHarness(t)
			service := harness.newCoordinator()
			parses := func() uint64 { return harness.annotator.ParseStats().ParsePKCalls }

			harness.buildRetaining(t, service, retention.parse)
			require.Equal(t, uint64(3), parses(), "a cold build parses each component once")

			for _, step := range steps {
				harness.reader.edit(t, filepath.Join(harness.baseDir, step.path), step.old, step.replacement)
				before := parses()
				composed, _ := harness.buildRetaining(t, service, retention.parse)
				want := step.wantParses
				if retention.parse.Keep != nil {
					want = step.wantKeptParses
				}
				assert.Equal(t, want, parses()-before, step.name)
				assert.LessOrEqual(t, parses()-before, uint64(len(composed.VirtualModule.ComponentsByHash)), "%s: at most one parse per component", step.name)
				cold, _ := harness.buildRetaining(t, harness.newCoordinator(), retention.parse)
				assertEquivalentResults(t, cold, composed)
			}

			before := parses()
			harness.buildRetaining(t, service, retention.parse)
			assert.Equal(t, before, parses(), "an unchanged rebuild parses nothing")
			require.Empty(t, harness.cache.Changed(), "no build wrote to a component shared through the component cache")
		})
	}
}

func (h *entryReuseHarness) buildRetaining(t *testing.T, service *coordinatorService, retention annotator_dto.ParseRetention) (*annotator_dto.ProjectAnnotationResult, int) {
	t.Helper()
	var annotated atomic.Int64
	request := coordinator_dto.NewFullBuild(h.entries, "template-release-test").
		WithParseRetention(retention).
		WithAnnotatedComponentSink(annotator_dto.AnnotatedComponentSink{
			Deliver: func(*annotator_dto.AnnotatedComponentEvent) { annotated.Add(1) },
		}).BuildRequest()
	prepared, err := service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	result, err := service.executeBuild(t.Context(), prepared.inputHash, request, prepared.loadContents, prepared.snapshot)
	require.NoError(t, err)
	require.NotNil(t, result)
	return result, int(annotated.Load())
}

func onlyIntrospectionEntry(t *testing.T, introspection *mockIntrospectionCache) *IntrospectionCacheEntry {
	t.Helper()
	introspection.mu.Lock()
	defer introspection.mu.Unlock()
	require.Len(t, introspection.entries, 1)
	for _, entry := range introspection.entries {
		return entry
	}
	return nil
}

func TestTemplateRelease_TargetedEditorEditParsesOnlyTheEditedPage(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newEntryReuseHarness(t)
	service := harness.newCoordinator()
	parses := func() uint64 { return harness.annotator.ParseStats().ParsePKCalls }
	about := []annotator_dto.EntryPoint{harness.entries[1]}

	harness.buildRetaining(t, service, annotator_dto.ParseRetention{})
	edits := []struct {
		name        string
		old         string
		replacement string
	}{
		{name: "template edit", old: "<p>This is the about page.</p>", replacement: "<p>Edited about page.</p>"},
		{name: "script interface edit", old: "func Render(", replacement: "type Extra struct{}\n\nfunc Render("},
		{name: "second template edit", old: "<p>Edited about page.</p>", replacement: "<p>Edited again.</p>"},
	}
	for _, edit := range edits {
		harness.reader.edit(t, filepath.Join(harness.baseDir, "about.pk"), edit.old, edit.replacement)
		before := parses()
		request := coordinator_dto.NewEditorTargetedAnalysis(about, harness.entries, harness.resolver, "template-release-editor").BuildRequest()
		prepared, err := service.prepareSources(t.Context(), request)
		require.NoError(t, err)
		_, err = service.executeBuild(t.Context(), prepared.inputHash, request, prepared.loadContents, prepared.snapshot)
		require.NoError(t, err)
		assert.Equal(t, uint64(1), parses()-before, "%s: a keystroke parses only the edited content", edit.name)
	}
}
