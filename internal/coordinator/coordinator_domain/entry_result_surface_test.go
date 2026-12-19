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
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/inspector/inspector_domain"
)

const (
	entryReuseGoPackageFixture = "testdata/entry_reuse_go_package/src"
)

type staticTypeFacts struct {
	key string
}

func (f staticTypeFacts) TypeFactsKey() string { return f.key }

func (staticTypeFacts) Weaken() annotator_dto.WeakTypeFacts { return nil }

func newGoPackageReuseHarness(t *testing.T) *entryReuseHarness {
	t.Helper()
	return newFixtureHarness(t, entryReuseGoPackageFixture, []annotator_dto.EntryPoint{
		{Path: "main.pk", IsPage: true},
		{Path: "about.pk", IsPage: true},
		{Path: "partials/header.pk"},
	})
}

func TestEntryReuse_GoPackageEditsReuseEntriesOnlyWhileTheSurfaceIsUnchanged(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newGoPackageReuseHarness(t)
	service := harness.newCoordinator()
	models := filepath.Join(harness.baseDir, "models", "models.go")

	_, cold, coldStats := harness.buildWithStats(t, service)
	require.Equal(t, 3, cold)
	require.Equal(t, 1, coldStats.Tier1Miss)

	steps := []struct {
		name        string
		old         string
		replacement string
		annotated   int
	}{
		{name: "body edit on one line", old: `return "Hello, " + p.Name`, replacement: `return "Hi, " + p.Name`, annotated: 0},
		{name: "field added", old: "\tEmail string\n", replacement: "\tEmail string\n\tPhone string\n", annotated: 3},
		{name: "body edit after every declaration", old: `return Profile{Name: normalise("Alice")`, replacement: `return Profile{Name: normalise("Alice" + "")`, annotated: 0},
		{name: "struct tag changed", old: "`json:\"name\"`", replacement: "`json:\"full_name\"`", annotated: 3},
		{name: "method added", old: "type Level int\n", replacement: "type Level int\n\nfunc (l Level) Next() Level { return l + 1 }\n", annotated: 3},
		{name: "body edit after a surface edit", old: `return "Hi, " + p.Name`, replacement: `return "Hey, " + p.Name`, annotated: 0},
		{name: "method signature changed", old: "func (p Profile) Initials() string {\n\treturn p.Name[:1]\n}", replacement: "func (p Profile) Initials() []byte {\n\treturn []byte(p.Name[:1])\n}", annotated: 3},
		{name: "method removed", old: "func (p Profile) Initials() []byte {\n\treturn []byte(p.Name[:1])\n}", replacement: "var _ = []byte(nil)", annotated: 3},
		{name: "stringability changed by adding String", old: "func (l Level) Next() Level { return l + 1 }\n", replacement: "func (l Level) Next() Level { return l + 1 }\n\nfunc (l Level) String() string { return \"level\" }\n", annotated: 3},
		{name: "type parameter constraint changed", old: "func First[T any]", replacement: "func First[T comparable]", annotated: 3},
		{name: "body edit moving later declarations", old: `return "Hey, " + p.Name`, replacement: "greeting := \"Hey, \"\n\treturn greeting + p.Name", annotated: 3},
		{name: "body edit moving a declaration templates reference", old: "\treturn name\n", replacement: "\ttrimmed := name\n\treturn trimmed\n", annotated: 3},
		{name: "body edit with the moved layout", old: "greeting := \"Hey, \"", replacement: "greeting := \"Hello again, \"", annotated: 0},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			harness.reader.edit(t, models, step.old, step.replacement)
			composed, annotated, stats := harness.buildWithStats(t, service)

			assert.Equal(t, 1, stats.Tier1Miss, "a Go edit rebuilds the introspection")
			assert.Equal(t, step.annotated, annotated)
			assertEquivalentToColdBuild(t, harness, composed)
		})
	}
}

func TestPackageSurfaceMemo_KeepsTheMostRecentTypeBuilds(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	memo := newPackageSurfaceMemo()
	prepared := &inspector_domain.PreparedTypes{}
	for index := range packageSurfaceMemoLimit + 1 {
		memo.surfacesOf(ctx, prepared, fmt.Sprintf("example.com/module%d", index))
	}
	memo.surfacesOf(ctx, prepared, fmt.Sprintf("example.com/module%d", packageSurfaceMemoLimit))

	stats := memo.surfaces.Stats()
	assert.Equal(t, packageSurfaceMemoLimit, stats.Entries)
	assert.Equal(t, uint64(1), stats.Hits)
	assert.Equal(t, uint64(1), stats.Evictions)
}

func TestEntryKeysFor_FallsBackToTheIntrospectionAndTypeFactsKeys(t *testing.T) {
	t.Parallel()

	service := newTargetedTestService(&mockAnnotator{})
	module := entryKeyTestModule()
	contents := entryKeyTestContents()
	request := &coordinator_dto.BuildRequest{}
	keysFor := func(tier1Key, typesKey string) map[string]string {
		keys, durable := service.entryKeysFor(t.Context(), request, nil, module, staticTypeFacts{key: typesKey}, tier1Key, contents)
		assert.False(t, durable, "introspection-key fallbacks are never durable")
		return keys
	}

	base := keysFor("tier1", "types-1")
	require.Len(t, base, 4)

	assert.Equal(t, base, keysFor("tier1", "types-1"))
	assert.NotEqual(t, base["page_b"], keysFor("tier1", "types-2")["page_b"], "other type facts are another key")
	assert.NotEqual(t, base["page_b"], keysFor("tier1-other", "types-1")["page_b"])
	assert.Nil(t, keysFor("", "types-1"), "without a surface or introspection key there is no key")
}

func TestWriteActionManifestFields_TracksTheActions(t *testing.T) {
	t.Parallel()

	digest := func(manifest *annotator_dto.ActionManifest) string {
		recorder := &fieldRecorder{}
		require.NoError(t, writeActionManifestFields(recorder, manifest))
		return recorder.joined()
	}
	manifest := annotator_dto.NewActionManifest()
	manifest.AddAction(annotator_dto.ActionDefinition{Name: "email.contact", StructName: "ContactAction"})
	edited := annotator_dto.NewActionManifest()
	edited.AddAction(annotator_dto.ActionDefinition{Name: "email.contact", StructName: "ContactAction", HTTPMethod: "PUT"})

	assert.Equal(t, digest(manifest), digest(manifest))
	assert.NotEqual(t, digest(manifest), digest(edited))
	assert.NotEqual(t, digest(nil), digest(manifest))
}

type fieldRecorder struct {
	fields []string
}

func (r *fieldRecorder) WriteString(field string) (int, error) {
	r.fields = append(r.fields, field)
	return len(field), nil
}

func (r *fieldRecorder) joined() string {
	joined := ""
	for _, field := range r.fields {
		joined += field
	}
	return joined
}
