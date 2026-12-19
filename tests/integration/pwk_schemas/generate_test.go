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

//go:build integration

package pwk_schemas_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

func TestSchemaGeneration_CommittedPackagesAreCurrent(t *testing.T) {
	if *updateGolden {
		root, err := filepath.Abs(".")
		require.NoError(t, err)
		report := newProjectAt(t, root).generate(t, schemagen_dto.CompatibilityAcceptBreaking)
		require.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
		return
	}

	committed := readTree(t, ".")
	source := t.TempDir()
	require.NoError(t, os.CopyFS(filepath.Join(source, schemasDirectory), os.DirFS(schemasDirectory)))

	generated := newProjectAt(t, source)
	report := generated.generate(t, schemagen_dto.CompatibilityEnforce)
	require.Empty(t, report.AllDiagnostics())
	require.Equal(t, 3, report.GeneratedCount())
	assert.Empty(t, report.ChangedPackages(), "the committed packages are stale; run with -update and review")

	regenerated := generated.files(t)
	require.ElementsMatch(t, slices.Collect(maps.Keys(committed)), slices.Collect(maps.Keys(regenerated)))
	for name, content := range committed {
		require.Equal(t, content, regenerated[name], "%s is stale; run with -update and review", name)
	}
}

func TestSchemaGeneration_RecordedOptionsReproduceCommittedPackages(t *testing.T) {
	committed := readTree(t, ".")
	source := t.TempDir()
	require.NoError(t, os.CopyFS(filepath.Join(source, schemasDirectory), os.DirFS(schemasDirectory)))

	editor := newProjectWith(t, source, true)
	report := editor.generate(t, schemagen_dto.CompatibilityWarn)
	require.Empty(t, report.AllDiagnostics())
	require.Equal(t, 3, report.GeneratedCount())
	assert.Empty(t, report.ChangedPackages(), "the recorded options must give the committed output")
	for index := range report.Packages {
		assert.False(t, report.Packages[index].OptionsMissing, report.Packages[index].Package.Directory)
		assert.False(t, report.Packages[index].OptionsRecorded, report.Packages[index].Package.Directory)
	}
	assert.Equal(t, committed, editor.files(t))
}

func TestSchemaGeneration_PackageLayout(t *testing.T) {
	report := copyProject(t, ".").generate(t, schemagen_dto.CompatibilityEnforce)

	byDirectory := map[string]schemagen_dto.Package{}
	for index := range report.Packages {
		byDirectory[report.Packages[index].Package.Directory] = report.Packages[index].Package
	}
	require.Len(t, byDirectory, 3)

	order := byDirectory["order"]
	assert.Equal(t, "order", order.Name)
	assert.Equal(t, schemagen_dto.PackageSingle, order.Kind)
	assert.Equal(t, moduleName+"/schemas/order", order.ImportPath)

	invoice := byDirectory["billing/invoice"]
	assert.Equal(t, "invoice", invoice.Name)
	assert.Equal(t, schemagen_dto.PackageSingle, invoice.Kind)
	assert.Equal(t, moduleName+"/schemas/billing/invoice", invoice.ImportPath)

	events := byDirectory["events"]
	assert.Equal(t, "events", events.Name)
	assert.Equal(t, schemagen_dto.PackageLineage, events.Kind)
	require.Len(t, events.Sources, 2)
	assert.Equal(t, uint32(1), events.Sources[0].Version)
	assert.Equal(t, uint32(2), events.Sources[1].Version)
}

func TestSchemaGeneration_InvalidLayouts(t *testing.T) {
	testCases := []struct {
		name string
		code string
	}{
		{name: "ambiguous", code: schemagen_dto.CodeLayoutAmbiguous},
		{name: "conflict", code: schemagen_dto.CodePackageConflict},
		{name: "revision_gap", code: schemagen_dto.CodeInvalidRevision},
		{name: "syntax_error", code: "P015"},
		{name: "vet_error", code: "P001"},
		{name: "import_in_revision", code: schemagen_dto.CodeImportInRevision},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			generated := copyProject(t, filepath.Join(projectsDirectory, testCase.name))
			report := generated.generate(t, schemagen_dto.CompatibilityEnforce)

			require.True(t, report.HasErrors())
			assert.Contains(t, diagnosticCodes(report), testCase.code)
			assertGolden(t, testCase.name, generated.describe(t, report))
		})
	}
}

func TestSchemaGeneration_BreakingChange(t *testing.T) {
	testCases := []struct {
		name             string
		mode             schemagen_dto.CompatibilityMode
		wantErrors       bool
		wantGenerated    bool
		wantSnapshotMove bool
	}{
		{name: "enforce", mode: schemagen_dto.CompatibilityEnforce, wantErrors: true, wantGenerated: false, wantSnapshotMove: false},
		{name: "warn", mode: schemagen_dto.CompatibilityWarn, wantErrors: false, wantGenerated: true, wantSnapshotMove: false},
		{name: "accept_breaking", mode: schemagen_dto.CompatibilityAcceptBreaking, wantErrors: false, wantGenerated: true, wantSnapshotMove: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			generated := copyProject(t, filepath.Join(projectsDirectory, "breaking"))
			first := generated.generate(t, schemagen_dto.CompatibilityEnforce)
			require.False(t, first.HasErrors(), "%v", first.AllDiagnostics())
			baselineSnapshot := generated.read(t, "schemas/order/.periwinkle-snapshot.pwk")
			baselineFiles := generated.files(t)

			generated.write(t, "schemas/order.pwk", generated.read(t, "next/order.pwk"))
			report := generated.generate(t, testCase.mode)

			assert.Equal(t, testCase.wantErrors, report.HasErrors())
			assert.Contains(t, diagnosticCodes(report), schemagen_dto.CodeBreakingChange)
			require.Len(t, report.Packages, 1)
			assert.True(t, report.Packages[0].Breaking)
			assert.Equal(t, testCase.wantGenerated, report.Packages[0].Generated)
			assert.Equal(t, testCase.wantSnapshotMove, report.Packages[0].SnapshotAdvanced)

			snapshot := generated.read(t, "schemas/order/.periwinkle-snapshot.pwk")
			if testCase.wantSnapshotMove {
				assert.NotEqual(t, baselineSnapshot, snapshot)
				assert.NotContains(t, snapshot, "Customer")
			} else {
				assert.Equal(t, baselineSnapshot, snapshot)
			}
			if !testCase.wantGenerated {
				for name, content := range baselineFiles {
					if name == "schemas/order.pwk" {
						continue
					}
					assert.Equal(t, content, generated.read(t, name), "%s changed although generation failed", name)
				}
			}
			assertGolden(t, "breaking_"+testCase.name, generated.describe(t, report))
		})
	}
}

func TestSchemaGeneration_SharedImportsAreSnapshottedAndChecked(t *testing.T) {
	generated := copyProject(t, filepath.Join(projectsDirectory, "imports"))
	first := generated.generate(t, schemagen_dto.CompatibilityEnforce)
	require.False(t, first.HasErrors(), "%v", first.AllDiagnostics())
	require.Len(t, first.Packages, 1)
	assert.Equal(t, []string{"_shared/audit.pwk", "_shared/money.pwk"}, first.Packages[0].Imports)
	assert.NotContains(t, generated.files(t), "schemas/_shared/shared_pwk.go")
	assertGolden(t, "imports_generated", generated.describe(t, first))
	baselineSnapshot := generated.read(t, "schemas/order/.periwinkle-snapshot.pwk")

	generated.write(t, "schemas/_shared/money.pwk", generated.read(t, "next/_shared/money.pwk"))
	report := generated.generate(t, schemagen_dto.CompatibilityEnforce)

	require.True(t, report.HasErrors())
	assert.True(t, report.Packages[0].Breaking)
	assert.Contains(t, diagnosticCodes(report), schemagen_dto.CodeBreakingChange)
	assert.Equal(t, baselineSnapshot, generated.read(t, "schemas/order/.periwinkle-snapshot.pwk"))
	assertGolden(t, "imports_breaking_shared_change", generated.describe(t, report))
}

func TestSchemaGeneration_LineageRevisions(t *testing.T) {
	t.Run("new_revision_is_allowed", func(t *testing.T) {
		generated := copyProject(t, filepath.Join(projectsDirectory, "lineage"))
		first := generated.generate(t, schemagen_dto.CompatibilityEnforce)
		require.False(t, first.HasErrors(), "%v", first.AllDiagnostics())

		generated.write(t, "schemas/events/v3_owned.pwk", generated.read(t, "next/v3_owned.pwk"))
		report := generated.generate(t, schemagen_dto.CompatibilityEnforce)

		require.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
		require.Len(t, report.Packages, 1)
		assert.True(t, report.Packages[0].Generated)
		assert.True(t, report.Packages[0].SnapshotAdvanced)
		assert.Contains(t, generated.read(t, "schemas/events/.periwinkle-snapshot.pwk"), "revision=3")
		assertGolden(t, "lineage_new_revision", generated.describe(t, report))
	})

	t.Run("editing_the_latest_revision_breaks", func(t *testing.T) {
		generated := copyProject(t, filepath.Join(projectsDirectory, "lineage"))
		first := generated.generate(t, schemagen_dto.CompatibilityEnforce)
		require.False(t, first.HasErrors(), "%v", first.AllDiagnostics())
		baselineSnapshot := generated.read(t, "schemas/events/.periwinkle-snapshot.pwk")

		generated.write(t, "schemas/events/v2_titled.pwk", generated.read(t, "next/v2_titled.pwk"))
		report := generated.generate(t, schemagen_dto.CompatibilityEnforce)

		require.True(t, report.HasErrors())
		assert.Contains(t, diagnosticCodes(report), schemagen_dto.CodeBreakingChange)
		assert.Equal(t, baselineSnapshot, generated.read(t, "schemas/events/.periwinkle-snapshot.pwk"))
		assertGolden(t, "lineage_edited_revision", generated.describe(t, report))
	})
}

func TestSchemaGeneration_RemovedSchemaIsPruned(t *testing.T) {
	generated := copyProject(t, filepath.Join(projectsDirectory, "breaking"))
	first := generated.generate(t, schemagen_dto.CompatibilityEnforce)
	require.False(t, first.HasErrors(), "%v", first.AllDiagnostics())

	require.NoError(t, os.Remove(generated.path("schemas/order.pwk")))
	report := generated.generate(t, schemagen_dto.CompatibilityEnforce)

	require.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	files := generated.files(t)
	for name := range files {
		assert.NotEqual(t, ".go", filepath.Ext(name), "%s was not pruned", name)
	}
	assert.NotContains(t, files, "schemas/order/.piko-schema-options", "options record must be removed when schema is deleted")
	assert.Contains(t, files, "schemas/order/.periwinkle-snapshot.pwk", "compatibility snapshot must be retained when schema is deleted")
}
