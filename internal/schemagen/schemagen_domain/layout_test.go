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

package schemagen_domain

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

func TestParseRevisionFilename(t *testing.T) {
	testCases := []struct {
		name        string
		input       string
		wantVersion uint32
		wantOK      bool
	}{
		{name: "number only", input: "v1.pwk", wantVersion: 1, wantOK: true},
		{name: "number and label", input: "v12_add-totals.pwk", wantVersion: 12, wantOK: true},
		{name: "largest version", input: "v4294967295_x.pwk", wantVersion: 4294967295, wantOK: true},
		{name: "overflow", input: "v4294967296.pwk", wantVersion: 0, wantOK: false},
		{name: "zero version", input: "v0_init.pwk", wantVersion: 0, wantOK: false},
		{name: "leading zero", input: "v01.pwk", wantVersion: 0, wantOK: false},
		{name: "empty label", input: "v1_.pwk", wantVersion: 0, wantOK: false},
		{name: "label with dot", input: "v1_a.b.pwk", wantVersion: 0, wantOK: false},
		{name: "missing separator", input: "v1init.pwk", wantVersion: 0, wantOK: false},
		{name: "upper case prefix", input: "V1.pwk", wantVersion: 0, wantOK: false},
		{name: "unversioned", input: "order.pwk", wantVersion: 0, wantOK: false},
		{name: "wrong extension", input: "v1.txt", wantVersion: 0, wantOK: false},
		{name: "prefix only", input: "v.pwk", wantVersion: 0, wantOK: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			version, ok := parseRevisionFilename(testCase.input)
			assert.Equal(t, testCase.wantOK, ok)
			assert.Equal(t, testCase.wantVersion, version)
		})
	}
}

func TestPackageNameFor(t *testing.T) {
	testCases := []struct {
		name      string
		directory string
		want      string
	}{
		{name: "plain", directory: "order", want: "order"},
		{name: "nested", directory: "billing/invoice", want: "invoice"},
		{name: "upper case", directory: "Orders", want: "orders"},
		{name: "dashes and dots", directory: "user-events.v2", want: "user_events_v2"},
		{name: "leading digit", directory: "2024", want: "schema_2024"},
		{name: "keyword", directory: "type", want: "type_schema"},
		{name: "main", directory: "main", want: "main_schema"},
		{name: "only symbols", directory: "---", want: "schema"},
		{name: "non ascii", directory: "café", want: "caf"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, packageNameFor(testCase.directory))
		})
	}
}

func TestIsSchemaFile(t *testing.T) {
	assert.True(t, schemagen_dto.IsSchemaFile("order.pwk"))
	assert.True(t, schemagen_dto.IsSchemaFile("/project/schemas/billing/v1_init.pwk"))
	assert.True(t, schemagen_dto.IsSchemaFile(`C:\project\schemas\order.pwk`))
	assert.False(t, schemagen_dto.IsSchemaFile(snapshotFileName))
	assert.False(t, schemagen_dto.IsSchemaFile(optionsFileName))
	assert.False(t, schemagen_dto.IsSchemaFile("order/"+optionsFileName))
	assert.False(t, schemagen_dto.IsSchemaFile("_draft.pwk"))
	assert.False(t, schemagen_dto.IsSchemaFile(".pwk"))
	assert.False(t, schemagen_dto.IsSchemaFile("order.go"))
}

func testPlanner() *layoutPlanner {
	return &layoutPlanner{
		displayPath:         func(relativePath string) string { return "schemas/" + relativePath },
		moduleName:          testModuleName,
		schemasImportPrefix: "schemas",
		maxRevisions:        4,
	}
}

func listing(goFiles bool, names ...string) *directoryListing {
	return &directoryListing{schemaFiles: names, hasGeneratedOutput: goFiles}
}

func TestLayoutPlanner_Plan(t *testing.T) {
	result := testPlanner().plan(map[string]*directoryListing{
		".":               listing(false, "order.pwk", "user.pwk"),
		"order":           listing(true),
		"billing":         listing(false, "v2_amount.pwk", "v1_init.pwk"),
		"billing/invoice": listing(false, "invoice.pwk"),
		"stale":           listing(true),
		"empty":           listing(false),
	})

	require.Empty(t, result.diagnostics)
	require.Len(t, result.packages, 4)
	assert.Equal(t, []string{"stale"}, result.orphanDirectories)

	billing := result.packages[0]
	assert.Equal(t, "billing", billing.Directory)
	assert.Equal(t, schemagen_dto.PackageLineage, billing.Kind)
	assert.Equal(t, []schemagen_dto.Source{
		{Path: "billing/v1_init.pwk", Version: 1},
		{Path: "billing/v2_amount.pwk", Version: 2},
	}, billing.Sources)

	invoice := result.packages[1]
	assert.Equal(t, "billing/invoice", invoice.Directory)
	assert.Equal(t, "invoice", invoice.Name)
	assert.Equal(t, "example.com/app/schemas/billing/invoice", invoice.ImportPath)
	assert.Equal(t, schemagen_dto.PackageSingle, invoice.Kind)

	order := result.packages[2]
	assert.Equal(t, "order", order.Directory)
	assert.Equal(t, []schemagen_dto.Source{{Path: "order.pwk", Version: 0}}, order.Sources)
	assert.Equal(t, "user", result.packages[3].Directory)
}

func TestLayoutPlanner_PlanProblems(t *testing.T) {
	testCases := []struct {
		listings map[string]*directoryListing
		name     string
		wantCode string
	}{
		{
			name:     "several unversioned schemas",
			listings: map[string]*directoryListing{"billing": listing(false, "a.pwk", "b.pwk")},
			wantCode: schemagen_dto.CodeLayoutAmbiguous,
		},
		{
			name:     "mixed revisions and plain schema",
			listings: map[string]*directoryListing{"billing": listing(false, "v1.pwk", "extra.pwk")},
			wantCode: schemagen_dto.CodeLayoutAmbiguous,
		},
		{
			name: "top-level schema clashes with a directory",
			listings: map[string]*directoryListing{
				".":     listing(false, "order.pwk"),
				"order": listing(false, "order.pwk"),
			},
			wantCode: schemagen_dto.CodePackageConflict,
		},
		{
			name:     "repeated revision number",
			listings: map[string]*directoryListing{"billing": listing(false, "v1_a.pwk", "v1_b.pwk")},
			wantCode: schemagen_dto.CodeInvalidRevision,
		},
		{
			name:     "too many revisions",
			listings: map[string]*directoryListing{"billing": listing(false, "v1.pwk", "v2.pwk", "v3.pwk", "v4.pwk", "v5.pwk")},
			wantCode: schemagen_dto.CodeLimitExceeded,
		},
		{
			name:     "directory not usable in an import path",
			listings: map[string]*directoryListing{"bad name": listing(false, "x.pwk")},
			wantCode: schemagen_dto.CodeInvalidPackagePath,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			result := testPlanner().plan(testCase.listings)
			assert.Empty(t, result.packages)
			require.NotEmpty(t, result.diagnostics)
			assert.Equal(t, testCase.wantCode, result.diagnostics[0].Code)
			assert.True(t, result.diagnostics[0].IsError())
		})
	}
}

func TestLayoutPlanner_ImportPathWithoutModule(t *testing.T) {
	planner := testPlanner()
	planner.moduleName = ""
	assert.Empty(t, planner.importPathFor("order"))
}

func TestSingleFilePackage(t *testing.T) {
	top := singleFilePackage("v1_order.pwk")
	assert.Equal(t, schemagen_dto.PackageSingle, top.Kind)
	assert.Equal(t, uint32(0), top.Sources[0].Version)

	revision := singleFilePackage("billing/v3_x.pwk")
	assert.Equal(t, schemagen_dto.PackageLineage, revision.Kind)
	assert.Equal(t, uint32(3), revision.Sources[0].Version)
	assert.Equal(t, "billing", revision.Directory)
}

func TestPackageDirectoryFor(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name         string
		relativePath string
		want         string
	}{
		{name: "schema at the root generates into its own directory", relativePath: "order.pwk", want: "order"},
		{name: "schema in a directory generates into that directory", relativePath: "billing/v1_invoice.pwk", want: "billing"},
		{name: "nested schema", relativePath: "a/b/c.pwk", want: "a/b"},
		{name: "native separators are accepted", relativePath: filepath.Join("a", "b", "c.pwk"), want: "a/b"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, packageDirectoryFor(filepath.ToSlash(testCase.relativePath)))
		})
	}
}
