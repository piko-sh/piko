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
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

var (
	errTestCancelled = errors.New("test cancelled")
)

func TestGenerateAll_SingleTopLevelSchema(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema("\tName string\n"))

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	require.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	require.Len(t, report.Packages, 1)

	result := report.Packages[0]
	assert.Equal(t, "order", result.Package.Directory)
	assert.Equal(t, "order", result.Package.Name)
	assert.Equal(t, "example.com/app/schemas/order", result.Package.ImportPath)
	assert.True(t, result.Generated)
	assert.True(t, result.SnapshotAdvanced)
	assert.NotEmpty(t, result.WrittenFiles)
	for _, written := range result.WrittenFiles {
		assert.True(t, strings.HasPrefix(project.read(t, written), generatedHeaderPrefix), written)
	}
	assert.Contains(t, project.read(t, "order/"+snapshotFileName), "revision=0")
}

func TestGenerateAll_NoSchemasDirectory(t *testing.T) {
	project := newTestProject(t)

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	assert.False(t, report.HasErrors())
	assert.Empty(t, report.Packages)
	assert.False(t, project.exists(t, "."), "an empty schemas directory must not be created")
}

func TestCompatibilityModes(t *testing.T) {
	published := orderSchema("\tName string\n")
	breaking := orderSchema("\tName uint32\n")
	testCases := []struct {
		name             string
		mode             schemagen_dto.CompatibilityMode
		wantErrors       bool
		wantGenerated    bool
		wantSnapshotKept bool
	}{
		{name: "enforce fails", mode: schemagen_dto.CompatibilityEnforce, wantErrors: true, wantGenerated: false, wantSnapshotKept: true},
		{name: "warn generates without moving the snapshot", mode: schemagen_dto.CompatibilityWarn, wantErrors: false, wantGenerated: true, wantSnapshotKept: true},
		{name: "accept breaking moves the snapshot", mode: schemagen_dto.CompatibilityAcceptBreaking, wantErrors: false, wantGenerated: true, wantSnapshotKept: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			project := newTestProject(t)
			service := project.service(t, schemagen_dto.Options{})
			project.write(t, "order.pwk", published)
			first, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
			require.NoError(t, err)
			require.False(t, first.HasErrors(), "%v", first.AllDiagnostics())
			snapshotBefore := project.read(t, "order/"+snapshotFileName)
			codeBefore := project.read(t, "order/order_pwk.go")

			project.write(t, "order.pwk", breaking)
			report, err := service.GenerateAll(t.Context(), testCase.mode)
			require.NoError(t, err)

			assert.Equal(t, testCase.wantErrors, report.HasErrors(), "%v", report.AllDiagnostics())
			require.Len(t, report.Packages, 1)
			result := report.Packages[0]
			assert.True(t, result.Breaking)
			assert.Equal(t, testCase.wantGenerated, result.Generated)
			assert.Contains(t, diagnosticCodes(result.Diagnostics), schemagen_dto.CodeBreakingChange)
			assert.Empty(t, result.Sources, "findings without a line keep no source text")
			assert.Equal(t, testCase.wantSnapshotKept, project.read(t, "order/"+snapshotFileName) == snapshotBefore)
			assert.Equal(t, !testCase.wantGenerated, project.read(t, "order/order_pwk.go") == codeBefore)
		})
	}
}

func TestCompatibleChangeAdvancesSnapshot(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})
	project.write(t, "order.pwk", orderSchema("\tName string\n"))
	_, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	project.write(t, "order.pwk", orderSchema("\tName string\n\tNote string @since(1)\n"))
	report, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	require.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	assert.True(t, report.Packages[0].SnapshotAdvanced)
	assert.Contains(t, project.read(t, "order/"+snapshotFileName), "Note")
}

func TestGenerateAll_UnchangedSchemaWritesNothing(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})
	project.write(t, "order.pwk", orderSchema(""))
	_, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	report, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	require.Len(t, report.Packages, 1)
	assert.False(t, report.Packages[0].Changed())
	assert.False(t, report.Packages[0].SnapshotAdvanced)
	assert.True(t, report.Packages[0].Generated)
	assert.Empty(t, report.ChangedPackages())
	assert.Equal(t, 1, report.GeneratedCount())
}

func invoiceRevision(fields string) string {
	return "package billing\n\nschema invoice\n\n@root\ntype Invoice record {\n\tID uint64\n" + fields + "}\n"
}

func TestLineage_NewRevisionIsAllowedAndEditingOneIsNot(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})
	project.write(t, "billing/v1_init.pwk", invoiceRevision(""))
	first, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	require.False(t, first.HasErrors(), "%v", first.AllDiagnostics())
	assert.Contains(t, project.read(t, "billing/"+snapshotFileName), "revision=1")

	project.write(t, "billing/v2_amount.pwk", invoiceRevision("\tAmount string\n"))
	second, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	require.False(t, second.HasErrors(), "%v", second.AllDiagnostics())
	assert.Equal(t, schemagen_dto.PackageLineage, second.Packages[0].Package.Kind)
	assert.Contains(t, project.read(t, "billing/"+snapshotFileName), "revision=2")
	assert.True(t, project.exists(t, "billing/invoice_lineage_pwk.go"))

	project.write(t, "billing/v2_amount.pwk", invoiceRevision("\tAmount uint32\n"))
	third, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	assert.True(t, third.HasErrors())
	assert.True(t, third.Packages[0].Breaking)
	assert.Contains(t, third.AllDiagnostics()[len(third.AllDiagnostics())-1].Message, "billing/v3_<label>.pwk")
}

func TestLineage_RemovingThePublishedRevisionBreaks(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})
	project.write(t, "billing/v1_init.pwk", invoiceRevision(""))
	project.write(t, "billing/v2_amount.pwk", invoiceRevision("\tAmount string\n"))
	_, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	project.remove(t, "billing/v2_amount.pwk")
	report, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	assert.Contains(t, diagnosticCodes(report.AllDiagnostics()), schemagen_dto.CodeRevisionRemoved)
	assert.True(t, report.HasErrors())
}

func TestLineage_GapInRevisions(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "billing/v1_init.pwk", invoiceRevision(""))
	project.write(t, "billing/v3_late.pwk", invoiceRevision("\tAmount string\n"))

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	assert.True(t, report.HasErrors())
	assert.Contains(t, diagnosticCodes(report.AllDiagnostics()), schemagen_dto.CodeInvalidRevision)
	assert.False(t, project.exists(t, "billing/invoice_lineage_pwk.go"))
}

func TestSingleSchemaConvertedToLineageKeepsSnapshot(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})
	project.write(t, "billing/invoice.pwk", invoiceRevision(""))
	_, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	project.remove(t, "billing/invoice.pwk")
	project.write(t, "billing/v1_init.pwk", invoiceRevision(""))
	project.write(t, "billing/v2_amount.pwk", invoiceRevision("\tAmount uint32\n"))
	report, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	require.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	assert.False(t, project.exists(t, "billing/invoice_pwk.go"), "the single-schema file must be pruned")
	assert.True(t, project.exists(t, "billing/invoice_lineage_pwk.go"))
}

func TestGenerateAll_PrunesOrphansAndKeepsUserFiles(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})
	project.write(t, "order.pwk", orderSchema(""))
	_, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	project.write(t, "order/helpers.go", "package order\n")

	project.remove(t, "order.pwk")
	report, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	require.Len(t, report.Packages, 1)
	assert.True(t, report.Packages[0].Removed)
	assert.False(t, project.exists(t, "order/order_pwk.go"))
	assert.True(t, project.exists(t, "order/helpers.go"))
	assert.True(t, project.exists(t, "order/"+snapshotFileName), "the snapshot is kept")
}

func TestGenerateAll_LayoutErrorDoesNotPruneExistingCode(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})
	project.write(t, "billing/invoice.pwk", invoiceRevision(""))
	_, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	project.write(t, "billing/extra.pwk", invoiceRevision(""))
	report, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	assert.True(t, report.HasErrors())
	assert.Equal(t, []string{schemagen_dto.CodeLayoutAmbiguous}, diagnosticCodes(report.Diagnostics))
	assert.True(t, project.exists(t, "billing/invoice_pwk.go"))
}

func TestGenerateAll_ParseErrorKeepsPeriwinkleCodeAndPosition(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", "package order\n\nschema order\n\n@root\ntype Order record {\n\tID uint64\n\tName strung\n}\n")

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	require.True(t, report.HasErrors())
	diagnostics := report.AllDiagnostics()
	require.NotEmpty(t, diagnostics)
	assert.Regexp(t, `^P[0-9]{3}$`, diagnostics[0].Code)
	assert.Positive(t, diagnostics[0].Line)
	assert.Equal(t, filepath.Join(project.root, "schemas", "order.pwk"), diagnostics[0].File)
	assert.Contains(t, report.AllSources(), diagnostics[0].File)
	assert.False(t, project.exists(t, "order"))
}

func TestGenerateAll_Limits(t *testing.T) {
	testCases := []struct {
		name   string
		limits schemagen_dto.Limits
	}{
		{name: "schema too large", limits: schemagen_dto.Limits{MaxSchemaBytes: 16}},
		{name: "too much schema text", limits: schemagen_dto.Limits{MaxTotalSchemaBytes: 16}},
		{name: "too many packages", limits: schemagen_dto.Limits{MaxPackages: 1}},
		{name: "generated file too large", limits: schemagen_dto.Limits{MaxGeneratedFileBytes: 64}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			project := newTestProject(t)
			project.write(t, "order.pwk", orderSchema(""))
			project.write(t, "billing/invoice.pwk", invoiceRevision(""))

			report, err := project.service(t, schemagen_dto.Options{Limits: testCase.limits}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
			require.NoError(t, err)

			assert.True(t, report.HasErrors())
			codes := diagnosticCodes(report.AllDiagnostics())
			assert.True(t, slices.Contains(codes, schemagen_dto.CodeLimitExceeded) || slices.Contains(codes, schemagen_dto.CodeGenerateFailed), "%v", codes)
		})
	}
}

func TestGenerateAll_Cancelled(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema(""))
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errTestCancelled)

	_, err := project.service(t, schemagen_dto.Options{}).GenerateAll(ctx, schemagen_dto.CompatibilityEnforce)

	require.ErrorIs(t, err, errTestCancelled)
}

func TestDiscover(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})
	empty, err := service.Discover(t.Context())
	require.NoError(t, err)
	assert.Empty(t, empty.Packages)

	project.write(t, "order.pwk", orderSchema(""))
	project.write(t, "billing/v1.pwk", invoiceRevision(""))
	report, err := service.Discover(t.Context())
	require.NoError(t, err)

	require.Len(t, report.Packages, 2)
	assert.Equal(t, "billing", report.Packages[0].Package.Directory)
	assert.False(t, report.Packages[0].Generated)
	assert.False(t, project.exists(t, "order"), "discovery must not write")
	assert.Equal(t, filepath.Join(project.root, "schemas"), service.SchemasRoot())
}

func TestRegeneratePackage(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})
	orderPath := project.write(t, "order.pwk", orderSchema(""))
	project.write(t, "billing/v1_init.pwk", invoiceRevision(""))
	_, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	snapshotBefore := project.read(t, "order/"+snapshotFileName)

	project.write(t, "order.pwk", orderSchema("\tName uint32\n"))
	report, err := service.RegeneratePackage(t.Context(), orderPath, schemagen_dto.CompatibilityWarn)
	require.NoError(t, err)
	require.Len(t, report.Packages, 1)
	assert.Equal(t, "order", report.Packages[0].Package.Directory)
	assert.True(t, report.Packages[0].Changed())
	assert.Equal(t, snapshotBefore, project.read(t, "order/"+snapshotFileName), "dev mode never moves the snapshot")
	assert.Contains(t, project.read(t, "order/order_pwk.go"), "Name")

	revisionPath := project.write(t, "billing/v2_amount.pwk", invoiceRevision("\tAmount string\n"))
	lineage, err := service.RegeneratePackage(t.Context(), revisionPath, schemagen_dto.CompatibilityWarn)
	require.NoError(t, err)
	require.Len(t, lineage.Packages, 1)
	assert.Equal(t, "billing", lineage.Packages[0].Package.Directory)
	assert.Len(t, lineage.Packages[0].Package.Sources, 2)

	project.remove(t, "order.pwk")
	removed, err := service.RegeneratePackage(t.Context(), orderPath, schemagen_dto.CompatibilityWarn)
	require.NoError(t, err)
	require.Len(t, removed.Packages, 1)
	assert.True(t, removed.Packages[0].Removed)
	assert.False(t, project.exists(t, "order/order_pwk.go"))
}

func TestRegeneratePackage_RejectsOtherPaths(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})

	_, err := service.RegeneratePackage(t.Context(), filepath.Join(project.root, "pages", "x.pwk"), schemagen_dto.CompatibilityWarn)
	require.ErrorIs(t, err, ErrPathOutsideSchemas)

	_, err = service.RegeneratePackage(t.Context(), filepath.Join(project.root, "schemas", "x.go"), schemagen_dto.CompatibilityWarn)
	require.ErrorIs(t, err, ErrNotSchemaFile)

	_, err = service.RegeneratePackage(t.Context(), filepath.Join(project.root, "schemas", ".drafts", "x.pwk"), schemagen_dto.CompatibilityWarn)
	require.ErrorIs(t, err, ErrNotSchemaFile)

	report, err := service.RegeneratePackage(t.Context(), filepath.Join(project.root, "schemas", "x.pwk"), schemagen_dto.CompatibilityWarn)
	require.NoError(t, err)
	assert.Empty(t, report.Packages, "without a schemas directory there is nothing to do")
}

func TestRegeneratePackage_ReportsConflictingLayout(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema(""))
	conflicting := project.write(t, "order/order.pwk", orderSchema(""))

	report, err := project.service(t, schemagen_dto.Options{}).RegeneratePackage(t.Context(), conflicting, schemagen_dto.CompatibilityWarn)
	require.NoError(t, err)

	assert.True(t, report.HasErrors())
	assert.Equal(t, []string{schemagen_dto.CodePackageConflict}, diagnosticCodes(report.Diagnostics))
	assert.Empty(t, report.Packages)
	assert.False(t, project.exists(t, "order/order_pwk.go"))
}

func TestGenerateAll_RecordsOptionsInEveryMode(t *testing.T) {
	modes := []schemagen_dto.CompatibilityMode{
		schemagen_dto.CompatibilityEnforce,
		schemagen_dto.CompatibilityWarn,
		schemagen_dto.CompatibilityAcceptBreaking,
	}
	for _, mode := range modes {
		t.Run(mode.String(), func(t *testing.T) {
			project := newTestProject(t)
			options := schemagen_dto.Options{EmitTests: new(true)}
			service := project.service(t, options)
			project.write(t, "order.pwk", orderSchema(""))

			report, err := service.GenerateAll(t.Context(), mode)
			require.NoError(t, err)
			require.Len(t, report.Packages, 1)
			assert.True(t, report.Packages[0].OptionsRecorded)
			assert.NotContains(t, report.Packages[0].WrittenFiles, "order/"+optionsFileName)
			encodedOptions, err := encodeOptionsRecord(&options)
			require.NoError(t, err)
			assert.Equal(t, string(encodedOptions), project.read(t, "order/"+optionsFileName))

			again, err := service.GenerateAll(t.Context(), mode)
			require.NoError(t, err)
			require.Len(t, again.Packages, 1)
			assert.False(t, again.Packages[0].OptionsRecorded, "an unchanged options file is not rewritten")

			changed, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), mode)
			require.NoError(t, err)
			require.Len(t, changed.Packages, 1)
			assert.True(t, changed.Packages[0].OptionsRecorded)
			assert.NotContains(t, project.read(t, "order/"+optionsFileName), "emit-tests")
		})
	}
}

func TestGenerateAll_RefusedPackageRecordsNoOptions(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema("\tName string\n"))
	_, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	before := project.read(t, "order/"+optionsFileName)

	project.write(t, "order.pwk", orderSchema(""))
	report, err := project.service(t, schemagen_dto.Options{EmitTests: new(true)}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	require.Len(t, report.Packages, 1)
	assert.True(t, report.Packages[0].Breaking)
	assert.False(t, report.Packages[0].OptionsRecorded)
	assert.Equal(t, before, project.read(t, "order/"+optionsFileName))
}

func TestRegeneratePackage_RecordedOptions(t *testing.T) {
	project := newTestProject(t)
	options := schemagen_dto.Options{EmitTests: new(true), EmitJSONInspect: new(false)}
	orderPath := project.write(t, "order.pwk", orderSchema(""))
	recorded := project.recordedService(t)

	report, err := recorded.RegeneratePackage(t.Context(), orderPath, schemagen_dto.CompatibilityWarn)
	require.NoError(t, err)
	require.Len(t, report.Packages, 1)
	assert.True(t, report.Packages[0].OptionsMissing)
	assert.False(t, report.Packages[0].Generated)
	assert.False(t, report.Packages[0].Changed())
	assert.False(t, project.exists(t, "order"), "nothing is written without recorded options")

	encodedOptions, err := encodeOptionsRecord(&options)
	require.NoError(t, err)
	project.write(t, "order/"+optionsFileName, string(encodedOptions))
	report, err = recorded.RegeneratePackage(t.Context(), orderPath, schemagen_dto.CompatibilityWarn)
	require.NoError(t, err)
	require.Len(t, report.Packages, 1)
	assert.False(t, report.Packages[0].OptionsMissing)
	require.Empty(t, report.Packages[0].Diagnostics)
	assert.True(t, report.Packages[0].Generated)
	assert.False(t, report.Packages[0].OptionsRecorded)
	assert.True(t, slices.ContainsFunc(report.Packages[0].WrittenFiles, func(file string) bool {
		return strings.HasSuffix(file, "_test.go")
	}), "the recorded options turn tests on: %v", report.Packages[0].WrittenFiles)

	project.write(t, "order.pwk", orderSchema("\tName string\n"))
	_, err = recorded.RegeneratePackage(t.Context(), orderPath, schemagen_dto.CompatibilityWarn)
	require.NoError(t, err)
	own, err := project.service(t, options).RegeneratePackage(t.Context(), orderPath, schemagen_dto.CompatibilityWarn)
	require.NoError(t, err)
	require.Len(t, own.Packages, 1)
	assert.False(t, own.Packages[0].Changed(), "the project's own run finds the same files: %v", own.Packages[0].WrittenFiles)
	assert.False(t, own.Packages[0].OptionsRecorded)

	defaults, err := project.service(t, schemagen_dto.Options{}).RegeneratePackage(t.Context(), orderPath, schemagen_dto.CompatibilityWarn)
	require.NoError(t, err)
	require.Len(t, defaults.Packages, 1)
	assert.True(t, defaults.Packages[0].Changed(), "default options would generate different files")
}

func TestRegeneratePackage_RecordedOptionsThatCannotBeUsed(t *testing.T) {
	project := newTestProject(t)
	orderPath := project.write(t, "order.pwk", orderSchema(""))
	project.write(t, "order/"+optionsFileName, "version=99\n")

	report, err := project.recordedService(t).RegeneratePackage(t.Context(), orderPath, schemagen_dto.CompatibilityWarn)

	require.NoError(t, err)
	require.Len(t, report.Packages, 1)
	assert.True(t, report.Packages[0].OptionsMissing)
	assert.False(t, report.Packages[0].Generated)
	assert.Equal(t, "version=99\n", project.read(t, "order/"+optionsFileName))
}

func TestRegeneratePackage_RecordedOptionsReadFailure(t *testing.T) {
	project := newTestProject(t)
	orderPath := project.write(t, "order.pwk", orderSchema(""))
	project.write(t, "order/"+optionsFileName+"/inner", "")

	_, err := project.recordedService(t).RegeneratePackage(t.Context(), orderPath, schemagen_dto.CompatibilityWarn)

	require.Error(t, err)
}

func TestRemovePackage_PrunesTheOptionsFile(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})
	orderPath := project.write(t, "order.pwk", orderSchema(""))
	_, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	require.True(t, project.exists(t, "order/"+optionsFileName))

	project.remove(t, "order.pwk")
	recorded, err := project.recordedService(t).RegeneratePackage(t.Context(), orderPath, schemagen_dto.CompatibilityWarn)
	require.NoError(t, err)
	require.Len(t, recorded.Packages, 1)
	assert.True(t, recorded.Packages[0].Removed)
	assert.NotContains(t, recorded.Packages[0].PrunedFiles, "order/"+optionsFileName)
	assert.False(t, project.exists(t, "order/order_pwk.go"))
	assert.True(t, project.exists(t, "order/"+optionsFileName), "a recorded-options service never removes the options file")

	report, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	require.Len(t, report.Packages, 1)
	assert.True(t, report.Packages[0].Removed)
	assert.Empty(t, report.Packages[0].PrunedFiles)
	assert.False(t, report.Packages[0].Changed(), "no Go file changed")
	assert.False(t, project.exists(t, "order/"+optionsFileName))
	assert.True(t, project.exists(t, "order/"+snapshotFileName), "the snapshot is kept")
}

type failingAtomicWriteSandbox struct {
	safedisk.Sandbox
	err       error
	failAfter int
	writes    int
}

func (s *failingAtomicWriteSandbox) WriteFileAtomic(name string, data []byte, perm fs.FileMode) error {
	s.writes++
	if s.writes > s.failAfter {
		return s.err
	}
	return s.Sandbox.WriteFileAtomic(name, data, perm)
}

type failingAtomicWriteFactory struct {
	safedisk.Factory
	err       error
	failAfter int
}

func (f *failingAtomicWriteFactory) Create(purpose, directory string, mode safedisk.Mode) (safedisk.Sandbox, error) {
	sandbox, err := f.Factory.Create(purpose, directory, mode)
	if err != nil || mode != safedisk.ModeReadWrite {
		return sandbox, err
	}
	return &failingAtomicWriteSandbox{Sandbox: sandbox, failAfter: f.failAfter, err: f.err}, nil
}

func TestGenerateAll_SymlinkedSchemaIsNotPrunedOrPartiallyRegenerated(t *testing.T) {
	t.Run("directory with only symlinked schema is not pruned as orphan", func(t *testing.T) {
		project := newTestProject(t)
		service := project.service(t, schemagen_dto.Options{})
		project.write(t, "billing/invoice.pwk", invoiceRevision(""))
		_, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
		require.NoError(t, err)
		require.True(t, project.exists(t, "billing/invoice_pwk.go"))

		project.remove(t, "billing/invoice.pwk")
		target := project.write(t, "real.txt", invoiceRevision(""))
		require.NoError(t, os.Symlink(target, filepath.Join(project.root, "schemas", "billing", "invoice.pwk")))

		report, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
		require.NoError(t, err)
		assert.True(t, report.HasErrors())
		assert.Contains(t, diagnosticCodes(report.AllDiagnostics()), schemagen_dto.CodeSchemaInvalid)
		assert.True(t, project.exists(t, "billing/invoice_pwk.go"), "generated files must not be pruned when a schema is symlinked")
	})

	t.Run("root symlinked schema does not prune its package directory", func(t *testing.T) {
		project := newTestProject(t)
		service := project.service(t, schemagen_dto.Options{})
		project.write(t, "order.pwk", orderSchema(""))
		_, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
		require.NoError(t, err)
		require.True(t, project.exists(t, "order/order_pwk.go"))

		project.remove(t, "order.pwk")
		target := project.write(t, "real.txt", orderSchema(""))
		require.NoError(t, os.Symlink(target, filepath.Join(project.root, "schemas", "order.pwk")))

		report, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
		require.NoError(t, err)
		assert.True(t, report.HasErrors())
		assert.True(t, project.exists(t, "order/order_pwk.go"))
	})

	t.Run("lineage containing a symlinked revision is skipped", func(t *testing.T) {
		project := newTestProject(t)
		service := project.service(t, schemagen_dto.Options{})
		project.write(t, "billing/v1_init.pwk", invoiceRevision(""))
		project.write(t, "billing/v2_amount.pwk", invoiceRevision("\tAmount string\n"))
		_, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
		require.NoError(t, err)
		codeBefore := project.read(t, "billing/invoice_lineage_pwk.go")

		project.remove(t, "billing/v2_amount.pwk")
		target := project.write(t, "real.txt", invoiceRevision("\tAmount string\n"))
		require.NoError(t, os.Symlink(target, filepath.Join(project.root, "schemas", "billing", "v2_amount.pwk")))

		report, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
		require.NoError(t, err)
		assert.True(t, report.HasErrors())
		assert.Contains(t, diagnosticCodes(report.AllDiagnostics()), schemagen_dto.CodeSchemaInvalid)
		assert.Equal(t, codeBefore, project.read(t, "billing/invoice_lineage_pwk.go"), "lineage must not be regenerated without the symlinked revision")
	})
}

func TestGenerateAll_MaxDirectoryDepthPreventsWritesAndPruning(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema(""))
	project.write(t, "stale/old_pwk.go", generatedHeaderPrefix+"v1.0.0. DO NOT EDIT.\n\npackage stale\n")
	project.write(t, "deep/nested/hidden.pwk", orderSchema(""))

	report, err := project.service(t, schemagen_dto.Options{
		Limits: schemagen_dto.Limits{MaxDirectoryDepth: 1},
	}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	assert.True(t, report.HasErrors())
	assert.Contains(t, diagnosticCodes(report.AllDiagnostics()), schemagen_dto.CodeLimitExceeded)
	assert.Empty(t, report.Packages)
	assert.False(t, project.exists(t, "order/order_pwk.go"), "incomplete discovery must not write packages")
	assert.True(t, project.exists(t, "stale/old_pwk.go"), "incomplete discovery must not prune orphans")
}

func TestResolveSchemasImportPrefix(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()

	assert.Equal(t, "schemas", resolveSchemasImportPrefix(base, filepath.Join(base, "schemas")))
	assert.Equal(t, "data/schemas", resolveSchemasImportPrefix(base, filepath.Join(base, "data", "schemas")))
	assert.Equal(t, ".", resolveSchemasImportPrefix(base, base))
	assert.Empty(t, resolveSchemasImportPrefix(base, outside))
	assert.Empty(t, resolveSchemasImportPrefix(base, filepath.Join(base, "..", "other", "schemas")))

	project := newTestProject(t)
	service := NewService(project.factory, &Config{
		BaseDirectory:    project.root,
		SchemasDirectory: outside,
		ModuleName:       testModuleName,
	})
	assert.Empty(t, service.planner().importPathFor("order"), "schemas outside the project must not produce a corrupted import path")

	insideService := NewService(project.factory, &Config{
		BaseDirectory:    project.root,
		SchemasDirectory: filepath.Join(project.root, "custom", "schemas"),
		ModuleName:       testModuleName,
	})
	assert.Equal(t, testModuleName+"/custom/schemas/order", insideService.planner().importPathFor("order"))
}

func TestRegeneratePackage_ReturnsPartialWrittenPathsOnWriteError(t *testing.T) {
	project := newTestProject(t)
	orderPath := project.write(t, "order.pwk", orderSchema("\tName string\n"))
	writeErr := errors.New("disk full")
	service := NewService(&failingAtomicWriteFactory{
		Factory:   project.factory,
		failAfter: 1,
		err:       writeErr,
	}, &Config{
		BaseDirectory:    project.root,
		SchemasDirectory: "schemas",
		ModuleName:       testModuleName,
		Options:          schemagen_dto.Options{EmitTests: new(true)},
	})

	report, err := service.RegeneratePackage(t.Context(), orderPath, schemagen_dto.CompatibilityWarn)
	require.ErrorIs(t, err, writeErr)
	require.NotNil(t, report)
	require.Len(t, report.Packages, 1)
	assert.Len(t, report.Packages[0].WrittenFiles, 1, "already-written paths must be returned for echo suppression")
}

func TestGenerateAll_UnknownAccessorBitsFailLoudly(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema(""))
	unknown := ^periwinkle.AccessorsAll

	_, err := project.service(t, schemagen_dto.Options{
		Accessors: new(periwinkle.AccessorPinned | unknown),
	}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.ErrorIs(t, err, errUnknownAccessorBits)
	assert.False(t, project.exists(t, "order/order_pwk.go"))
}

func TestReadSources_StopsReadingOnceTheRunBudgetIsSpent(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "billing/v1.pwk", invoiceRevision(""))
	project.write(t, "billing/v2.pwk", invoiceRevision(""))
	service := project.service(t, schemagen_dto.Options{})
	sandbox, exists, err := service.openSandbox(safedisk.ModeReadOnly)
	require.NoError(t, err)
	require.True(t, exists)
	defer func() { _ = sandbox.Close() }()

	pkg := &schemagen_dto.Package{Directory: "billing", Sources: []schemagen_dto.Source{
		{Path: "billing/v1.pwk", Version: 1},
		{Path: "billing/v2.pwk", Version: 2},
	}}
	firstSize := int64(len(invoiceRevision("")))
	sources, diagnostics, err := service.readSources(sandbox, new(firstSize), pkg, "", nil)

	require.NoError(t, err)
	require.Len(t, sources, 1)
	require.Len(t, diagnostics, 1)
	assert.Equal(t, schemagen_dto.CodeLimitExceeded, diagnostics[0].Code)
	assert.Contains(t, diagnostics[0].Message, "in one run")

	_, diagnostics, err = service.readSources(sandbox, new(firstSize-1), pkg, "", nil)
	require.NoError(t, err)
	require.Len(t, diagnostics, 2)
	assert.Contains(t, diagnostics[0].Message, "in one run")
}

func TestGenerateAll_LockTimeoutStopsTheRun(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema(""))
	mockClock := clock.NewMockClock(time.Unix(0, 0))
	service := NewService(project.factory, &Config{
		BaseDirectory:    project.root,
		SchemasDirectory: "schemas",
		ModuleName:       testModuleName,
		Clock:            mockClock,
		Options:          schemagen_dto.Options{Limits: schemagen_dto.Limits{LockTimeout: time.Minute}},
	})
	sandbox, exists, err := service.openWritableSandbox()
	require.NoError(t, err)
	require.True(t, exists)
	defer func() { _ = sandbox.Close() }()
	held, err := service.acquireWriteLock(t.Context(), sandbox)
	require.NoError(t, err)
	defer func() { _ = held.Close() }()

	baseline := mockClock.TimerCount()
	runErr := make(chan error, 1)
	go func() {
		_, generateErr := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
		runErr <- generateErr
	}()
	require.Eventually(t, func() bool { return mockClock.TimerCount() >= baseline+2 }, 2*time.Second, time.Millisecond)
	mockClock.Advance(time.Minute)

	select {
	case err := <-runErr:
		require.ErrorIs(t, err, errSchemaLockTimeout)
	case <-time.After(2 * time.Second):
		require.Fail(t, "the run did not time out waiting for the lock")
	}
	assert.False(t, project.exists(t, "order/order_pwk.go"))
}

func importSchema(imports, fields string) string {
	return "package order\n\nschema order\n\n" + imports + "\n@root\ntype Order record {\n\tID uint64\n" + fields + "}\n"
}

func sharedSchema(name, imports, body string) string {
	return "package shared\n\nschema " + name + "\n\n" + imports + "\n" + body
}

func TestGenerateAll_ResolvesAliasedAndUnaliasedImports(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/money.pwk", sharedSchema("money", "", "type Money struct {\n\tUnits uint64\n}\n"))
	project.write(t, "_shared/audit.pwk", sharedSchema("audit", "", "type Event struct {\n\tWhen uint64\n}\n"))
	project.write(t, "order.pwk", importSchema("import \"_shared/money.pwk\"\nimport audit \"_shared/audit.pwk\"\n", "\tTotal Money\n\tCreated audit.Event\n"))

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	require.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	require.Len(t, report.Packages, 1)
	assert.Equal(t, []string{"_shared/audit.pwk", "_shared/money.pwk"}, report.Packages[0].Imports)
	assert.True(t, project.exists(t, "order/order_pwk.go"))
	assert.False(t, project.exists(t, "_shared/money_pwk.go"))
	snapshot := project.read(t, "order/"+snapshotFileName)
	assert.Contains(t, snapshot, snapshotImportMarker+`"_shared/money.pwk" bytes=`)
	assert.Contains(t, snapshot, "type Money struct")
}

func TestGenerateAll_ResolvesDiamondImports(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/base.pwk", sharedSchema("base", "", "type Money struct {\n\tUnits uint64\n}\n"))
	project.write(t, "_shared/left.pwk", sharedSchema("left", "import \"_shared/base.pwk\"\n", "type Left struct {\n\tAmount Money\n}\n"))
	project.write(t, "_shared/right.pwk", sharedSchema("right", "import \"_shared/base.pwk\"\n", "type Right struct {\n\tAmount Money\n}\n"))
	project.write(t, "order.pwk", importSchema("import \"_shared/left.pwk\"\nimport \"_shared/right.pwk\"\n", "\tA Left\n\tB Right\n"))

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	require.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	assert.Equal(t, []string{"_shared/base.pwk", "_shared/left.pwk", "_shared/right.pwk"}, report.Packages[0].Imports)
}

func TestGenerateAll_ReportsImportCycles(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/a.pwk", sharedSchema("a", "import \"_shared/b.pwk\"\n", "type A struct {\n\tX uint8\n}\n"))
	project.write(t, "_shared/b.pwk", sharedSchema("b", "import \"_shared/a.pwk\"\n", "type B struct {\n\tY uint8\n}\n"))
	project.write(t, "order.pwk", importSchema("import \"_shared/a.pwk\"\n", ""))

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	assert.True(t, report.HasErrors())
	assert.Contains(t, diagnosticCodes(report.AllDiagnostics()), "P070")
	assert.False(t, project.exists(t, "order/order_pwk.go"))
}

func TestGenerateAll_RefusesImportsOutsideTheSchemas(t *testing.T) {
	testCases := []struct {
		name       string
		setup      func(t *testing.T, project *testProject)
		importPath string
		code       string
	}{
		{name: "parent directory", importPath: "../outside.pwk", code: "P071"},
		{name: "absolute path", importPath: "/etc/passwd.pwk", code: "P071"},
		{name: "not a schema file", importPath: "_shared/notes.txt", code: "P072", setup: func(t *testing.T, project *testProject) {
			t.Helper()
			project.write(t, "_shared/notes.txt", sharedCommonSchema)
		}},
		{name: "missing file", importPath: "_shared/missing.pwk", code: "P072"},
		{name: "linked file", importPath: "_shared/common.pwk", code: "P072", setup: func(t *testing.T, project *testProject) {
			t.Helper()
			require.NoError(t, os.MkdirAll(filepath.Join(project.root, "schemas", "_shared"), 0o750))
			target := filepath.Join(project.root, "schemas", "real.txt")
			require.NoError(t, os.WriteFile(target, []byte(sharedCommonSchema), 0o600))
			require.NoError(t, os.Symlink(target, filepath.Join(project.root, "schemas", "_shared", "common.pwk")))
		}},
		{name: "linked directory", importPath: "_linked/common.pwk", code: "P072", setup: func(t *testing.T, project *testProject) {
			t.Helper()
			project.write(t, "_shared/common.pwk", sharedCommonSchema)
			require.NoError(t, os.Symlink(filepath.Join(project.root, "schemas", "_shared"), filepath.Join(project.root, "schemas", "_linked")))
		}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			project := newTestProject(t)
			if testCase.setup != nil {
				testCase.setup(t, project)
			}
			project.write(t, "order.pwk", importSchema("import \""+testCase.importPath+"\"\n", ""))

			report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

			require.NoError(t, err)
			assert.True(t, report.HasErrors())
			assert.Contains(t, diagnosticCodes(report.AllDiagnostics()), testCase.code, "%v", report.AllDiagnostics())
			assert.False(t, project.exists(t, "order/order_pwk.go"))
		})
	}
}

func TestGenerateAll_AppliesImportLimits(t *testing.T) {
	testCases := []struct {
		name   string
		limits schemagen_dto.Limits
	}{
		{name: "imported files", limits: schemagen_dto.Limits{MaxImportedFiles: 1}},
		{name: "import depth", limits: schemagen_dto.Limits{MaxImportDepth: 1}},
		{name: "bytes with imports", limits: schemagen_dto.Limits{MaxSchemaBytesWithImports: 200}},
		{name: "run budget", limits: schemagen_dto.Limits{MaxTotalSchemaBytes: 200}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			project := newTestProject(t)
			project.write(t, "_shared/base.pwk", sharedSchema("base", "", "type Money struct {\n\tUnits uint64\n}\n"))
			project.write(t, "_shared/left.pwk", sharedSchema("left", "import \"_shared/base.pwk\"\n", "type Left struct {\n\tAmount Money\n}\n"))
			project.write(t, "order.pwk", importSchema("import \"_shared/left.pwk\"\n", "\tA Left\n"))

			report, err := project.service(t, schemagen_dto.Options{Limits: testCase.limits}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

			require.NoError(t, err)
			assert.True(t, report.HasErrors(), "%v", report.AllDiagnostics())
			assert.False(t, project.exists(t, "order/order_pwk.go"))
		})
	}
}

func TestGenerateAll_ImportedFindingsNameTheImportedFile(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/point.pwk", sharedSchema("point", "", "type Point struct {\n\tA uint8\n\tB uint64\n\tC uint8\n}\n"))
	project.write(t, "order.pwk", importSchema("import \"_shared/point.pwk\"\n", "\tLocation Point\n"))

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	require.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	diagnostics := report.AllDiagnostics()
	require.Len(t, diagnostics, 1)
	assert.Equal(t, paddingWarningCode, diagnostics[0].Code)
	assert.Equal(t, filepath.Join(project.root, "schemas", "_shared", "point.pwk"), diagnostics[0].File)
	assert.Equal(t, 5, diagnostics[0].ImportLine)
	assert.Equal(t, 1, diagnostics[0].ImportColumn)
}

func TestGenerateAll_ImportedParseErrorsKeepTheirSource(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/broken.pwk", sharedSchema("broken", "", "type Broken struct {\n\tX Missing\n}\n"))
	project.write(t, "order.pwk", importSchema("import \"_shared/broken.pwk\"\n", "\tB Broken\n"))

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	require.True(t, report.HasErrors())
	shared := filepath.Join(project.root, "schemas", "_shared", "broken.pwk")
	assert.Equal(t, shared, report.AllDiagnostics()[0].File)
	assert.Contains(t, report.AllSources(), shared)
	assert.Equal(t, []string{"_shared/broken.pwk"}, report.Packages[0].Imports)
}

func TestGenerateAll_SharedFileBreakingChangeIsCaught(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/money.pwk", sharedSchema("money", "", "type Money struct {\n\tUnits uint64\n}\n"))
	project.write(t, "order.pwk", importSchema("import \"_shared/money.pwk\"\n", "\tTotal Money\n"))
	service := project.service(t, schemagen_dto.Options{})
	first, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	require.False(t, first.HasErrors(), "%v", first.AllDiagnostics())

	project.write(t, "_shared/money.pwk", sharedSchema("money", "", "type Money struct {\n\tUnits uint32\n}\n"))
	second, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	assert.True(t, second.HasErrors())
	assert.True(t, second.Packages[0].Breaking)
	assert.Contains(t, diagnosticCodes(second.AllDiagnostics()), schemagen_dto.CodeBreakingChange)
}

func TestGenerateAll_SnapshotWithoutRecordedImportIsUnreadable(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/money.pwk", sharedSchema("money", "", "type Money struct {\n\tUnits uint64\n}\n"))
	project.write(t, "order.pwk", importSchema("import \"_shared/money.pwk\"\n", "\tTotal Money\n"))
	project.write(t, "order/"+snapshotFileName, snapshotGeneratedLine+snapshotRevisionMarker+"0\n"+
		importSchema("import \"_shared/money.pwk\"\n", "\tTotal Money\n"))

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	assert.Contains(t, diagnosticCodes(report.AllDiagnostics()), schemagen_dto.CodeSnapshotInvalid)
}

func TestRegeneratePackage_SharedFileRegeneratesItsImporters(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/money.pwk", sharedSchema("money", "", "type Money struct {\n\tUnits uint64\n}\n"))
	project.write(t, "order.pwk", importSchema("import \"_shared/money.pwk\"\n", "\tTotal Money\n"))
	project.write(t, "invoice.pwk", strings.ReplaceAll(importSchema("import \"_shared/money.pwk\"\n", "\tTotal Money\n"), "order", "invoice"))
	project.write(t, "user.pwk", strings.ReplaceAll(orderSchema(""), "order", "user"))
	service := project.service(t, schemagen_dto.Options{})
	_, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	sharedPath := project.write(t, "_shared/money.pwk", sharedSchema("money", "", "type Money struct {\n\tUnits uint64\n\tCents uint8\n}\n"))
	report, err := service.RegeneratePackage(t.Context(), sharedPath, schemagen_dto.CompatibilityWarn)

	require.NoError(t, err)
	directories := make([]string, 0, len(report.Packages))
	for _, result := range report.Packages {
		directories = append(directories, result.Package.Directory)
	}
	assert.ElementsMatch(t, []string{"invoice", "order"}, directories)
	assert.Contains(t, project.read(t, "order/order_pwk.go"), "Cents")
	assert.Contains(t, project.read(t, "invoice/invoice_pwk.go"), "Cents")

	unused := project.write(t, "_shared/unused.pwk", sharedSchema("unused", "", "type Unused struct {\n\tX uint8\n}\n"))
	report, err = service.RegeneratePackage(t.Context(), unused, schemagen_dto.CompatibilityWarn)
	require.NoError(t, err)
	assert.Empty(t, report.Packages)
}

func TestRegeneratePackage_SharedFileWithoutAFullRunRegeneratesEveryPackage(t *testing.T) {
	project := newTestProject(t)
	sharedPath := project.write(t, "_shared/money.pwk", sharedSchema("money", "", "type Money struct {\n\tUnits uint64\n}\n"))
	project.write(t, "order.pwk", importSchema("import \"_shared/money.pwk\"\n", "\tTotal Money\n"))
	project.write(t, "user.pwk", strings.ReplaceAll(orderSchema(""), "order", "user"))

	report, err := project.service(t, schemagen_dto.Options{}).RegeneratePackage(t.Context(), sharedPath, schemagen_dto.CompatibilityWarn)

	require.NoError(t, err)
	require.Len(t, report.Packages, 2)
	assert.True(t, project.exists(t, "order/order_pwk.go"))
	assert.True(t, project.exists(t, "user/user_pwk.go"))
}
