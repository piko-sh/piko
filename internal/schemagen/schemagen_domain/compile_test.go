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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

func TestBuildGenerateOptions(t *testing.T) {
	limits := schemagen_dto.Limits{}.WithDefaults()
	assert.Len(t, buildGenerateOptions(&schemagen_dto.Options{}, limits), 2)

	accessors := periwinkle.AccessorPinned
	all := buildGenerateOptions(&schemagen_dto.Options{
		Accessors:          &accessors,
		DecodeMode:         new(periwinkle.DecodeModeRoot),
		EmitJSONInspect:    new(false),
		EmitEncoder:        new(false),
		EmitViews:          new(true),
		EmitDecode:         new(false),
		EmitPartialViews:   new(false),
		EmitTrustedView:    new(true),
		EmitBuilder:        new(false),
		EmitVerifyOnEncode: new(false),
		EmitSaltedIdentity: new(true),
		EmitTests:          new(false),
		EmitDigest:         new(true),
		Limits:             schemagen_dto.Limits{},
	}, limits)
	assert.Len(t, all, 15)
}

func TestBuildParseOptions_AppliesEveryLimit(t *testing.T) {
	limits := schemagen_dto.Limits{}.WithDefaults()

	assert.Len(t, buildParseOptions(limits, limits.MaxSchemaBytes, nil), 15)
	assert.Len(t, ParseOptions(schemagen_dto.Limits{}, NewImportLoader(nil)), 15)
}

func TestNewCompiler_EmitDigestFollowsOptions(t *testing.T) {
	limits := schemagen_dto.Limits{}.WithDefaults()
	display := func(relativePath string) string { return relativePath }

	assert.True(t, newCompiler(display, &schemagen_dto.Options{EmitDigest: new(true)}, limits).emitDigest)
	assert.False(t, newCompiler(display, &schemagen_dto.Options{}, limits).emitDigest)
}

func TestGenerateAll_EmitBlockWithoutViewsGenerates(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", "package order\n\nschema order\n\nemit {\n\tviews false\n}\n\n@root\ntype Order record {\n\tID uint64\n}\n")

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	assert.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	assert.True(t, project.exists(t, "order/order_pwk.go"))
	assert.False(t, project.exists(t, "order/order_json_pwk.go"))
}

func TestGenerateAll_JSONInspectIsOffByDefault(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema(""))

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	assert.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	assert.True(t, project.exists(t, "order/order_pwk.go"))
	assert.False(t, project.exists(t, "order/order_json_pwk.go"))
}

func TestGenerateAll_JSONInspectCanBeEnabled(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema(""))

	report, err := project.service(t, schemagen_dto.Options{EmitJSONInspect: new(true)}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	assert.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	assert.True(t, project.exists(t, "order/order_json_pwk.go"))
	assert.Contains(t, project.read(t, "order/"+optionsFileName), "emit-json-inspect=true")
}

func TestGenerateAll_ReportsGenerationWarningsOnce(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", paddedOrderSchema)

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	assert.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	assert.True(t, project.exists(t, "order/order_pwk.go"))
	warnings := countCode(report.AllDiagnostics(), paddingWarningCode)
	assert.Equal(t, 1, warnings, "%v", report.AllDiagnostics())
}

func TestValidate_ReportsVetWarningsOnce(t *testing.T) {
	project := newTestProject(t)
	schemaPath := project.write(t, "order.pwk", paddedOrderSchema)

	diagnostics, err := project.service(t, schemagen_dto.Options{}).Validate(t.Context(), schemaPath, []byte(paddedOrderSchema))

	require.NoError(t, err)
	assert.Equal(t, 1, countCode(diagnostics, paddingWarningCode), "%v", diagnostics)
	assert.False(t, schemagen_dto.HasErrors(diagnostics))
}

func TestValidate_DigestReportsVetWarningsOnce(t *testing.T) {
	project := newTestProject(t)
	schemaPath := project.write(t, "order.pwk", paddedOrderSchema)

	diagnostics, err := project.service(t, schemagen_dto.Options{EmitDigest: new(true)}).Validate(t.Context(), schemaPath, []byte(paddedOrderSchema))

	require.NoError(t, err)
	assert.Equal(t, 1, countCode(diagnostics, paddingWarningCode), "%v", diagnostics)
}

func TestGenerateAll_LineageReportsGenerationWarningsOnce(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order/v1_initial.pwk", paddedOrderSchema)

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	assert.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	assert.Equal(t, 1, countCode(report.AllDiagnostics(), paddingWarningCode), "%v", report.AllDiagnostics())
}

func TestGenerateAll_LineageGenerationErrorsBecomeDiagnostics(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order/v1_initial.pwk", orderSchema("\tOld uint32 = 3 @deprecated\n"))

	report, err := project.service(t, schemagen_dto.Options{EmitDigest: new(true)}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	assert.True(t, report.HasErrors())
	assert.Contains(t, diagnosticCodes(report.AllDiagnostics()), "P096")
	assert.False(t, project.exists(t, "order/order_pwk.go"))
}

func TestGenerateAll_RejectsImportsInLineageRevisions(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/common.pwk", sharedCommonSchema)
	project.write(t, "order/v1_initial.pwk", importingOrderSchema)

	report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	require.True(t, report.HasErrors())
	diagnostics := report.AllDiagnostics()
	require.Len(t, diagnostics, 1, "%v", diagnostics)
	assert.Equal(t, schemagen_dto.CodeImportInRevision, diagnostics[0].Code)
	assert.Equal(t, schemagen_dto.SeverityError, diagnostics[0].Severity)
	assert.Equal(t, 5, diagnostics[0].Line)
	assert.Contains(t, diagnostics[0].Message, "lineage revisions cannot import other schemas")
	assert.Contains(t, diagnostics[0].Message, `copy the declarations of "_shared/common.pwk"`)
	assert.False(t, project.exists(t, "order/order_pwk.go"))
}

func TestRejectImports_KeepsOtherFindings(t *testing.T) {
	diagnostics := rejectImports([]schemagen_dto.Diagnostic{
		{Code: "P071", Message: `invalid import path "../x.pwk"`, Severity: schemagen_dto.SeverityError},
		{Code: "P072", Message: "unknown type", Severity: schemagen_dto.SeverityError},
	})

	assert.Equal(t, schemagen_dto.CodeImportInRevision, diagnostics[0].Code)
	assert.Contains(t, diagnostics[0].Message, `copy the declarations of "../x.pwk"`)
	assert.Equal(t, "P072", diagnostics[1].Code)
	assert.Equal(t, "unknown type", diagnostics[1].Message)
	assert.Nil(t, rejectImports(nil))
	assert.Equal(t, "the imported file", importedName("no quotes"))
}

func TestMapDiagnostics_PointsImportedFindingsAtTheirFile(t *testing.T) {
	compiler := &compiler{displayPath: func(relativePath string) string { return "schemas/" + relativePath }}
	imported := newImportedFiles([]byte(importingOrderSchema), map[string][]byte{"_shared/common.pwk": []byte(sharedCommonSchema)})

	mapped := compiler.mapDiagnostics("order.pwk", []periwinkle.Diagnostic{
		{Code: "P050", File: "_shared/common.pwk", Line: 5, Column: 1, Severity: periwinkle.SeverityWarning},
		{Code: "P013", File: "schemas/order.pwk", Line: 9, Column: 2, Severity: periwinkle.SeverityError},
	}, imported)

	require.Len(t, mapped, 2)
	assert.Equal(t, "schemas/_shared/common.pwk", mapped[0].File)
	assert.Equal(t, 5, mapped[0].ImportLine)
	assert.Equal(t, 1, mapped[0].ImportColumn)
	assert.Equal(t, "schemas/order.pwk", mapped[1].File)
	assert.Zero(t, mapped[1].ImportLine)
}

func TestGenerateAll_LimitsReachPeriwinkleParser(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema("")+"\ntype Extra record {\n\tName string\n}\n")

	report, err := project.service(t, schemagen_dto.Options{Limits: schemagen_dto.Limits{MaxDeclarations: 1}}).
		GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	assert.True(t, report.HasErrors())
	assert.False(t, project.exists(t, "order/order_pwk.go"))
}

func TestValidate_ReportsDigestErrorsForSingleSchemas(t *testing.T) {
	project := newTestProject(t)
	content := orderSchema("\tOld uint32 = 3 @deprecated\n")
	schemaPath := project.write(t, "order.pwk", content)
	service := project.service(t, schemagen_dto.Options{EmitDigest: new(true)})

	diagnostics, err := service.Validate(t.Context(), schemaPath, []byte(content))

	require.NoError(t, err)
	assert.Contains(t, diagnosticCodes(diagnostics), "P096")

	plain, err := project.service(t, schemagen_dto.Options{}).Validate(t.Context(), schemaPath, []byte(content))
	require.NoError(t, err)
	assert.NotContains(t, diagnosticCodes(plain), "P096")
}

func TestGenerateAll_ViewsOffGeneratesWithoutJSONInspect(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema(""))

	report, err := project.service(t, schemagen_dto.Options{EmitViews: new(false)}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	assert.NoError(t, err)
	assert.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	assert.False(t, project.exists(t, "order/order_json_pwk.go"))
}

func TestGenerateAll_IncompatibleOptionsAreReported(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema(""))

	report, err := project.service(t, schemagen_dto.Options{EmitViews: new(false), EmitJSONInspect: new(true)}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	assert.NoError(t, err)
	assert.True(t, report.HasErrors())
	assert.Contains(t, diagnosticCodes(report.AllDiagnostics()), schemagen_dto.CodeGenerateFailed)
}

func TestErrorCodes(t *testing.T) {
	assert.Equal(t, schemagen_dto.CodeLimitExceeded, lineageErrorCode(periwinkle.ErrTooManyRevisions))
	assert.Equal(t, schemagen_dto.CodeInvalidRevision, lineageErrorCode(periwinkle.ErrDuplicateRevisionVersion))
	assert.Equal(t, schemagen_dto.CodeLimitExceeded, schemaErrorCode(periwinkle.ErrSchemaLimit))
	assert.Equal(t, schemagen_dto.CodeSchemaInvalid, schemaErrorCode(errors.New("other")))
	assert.Equal(t, schemagen_dto.SeverityWarning, mapSeverity(periwinkle.SeverityWarning))
	assert.Equal(t, schemagen_dto.SeverityError, mapSeverity(periwinkle.SeverityError))
}

func TestRevisionLabel(t *testing.T) {
	assert.Equal(t, "order.pwk", revisionLabel(schemagen_dto.Source{Path: "order.pwk", Version: 0}))
	assert.Equal(t, "v2 (v2_x.pwk)", revisionLabel(schemagen_dto.Source{Path: "billing/v2_x.pwk", Version: 2}))
}

func TestMapDiagnosticsUsesFallbackPath(t *testing.T) {
	compiler := &compiler{displayPath: func(relativePath string) string { return "schemas/" + relativePath }}
	mapped := compiler.mapDiagnostics("order.pwk", []periwinkle.Diagnostic{{Code: "P050", Message: "m", Line: -1, Column: 3, Severity: periwinkle.SeverityWarning}}, nil)
	assert.Equal(t, []schemagen_dto.Diagnostic{{Code: "P050", Message: "m", File: "schemas/order.pwk", Line: 0, Column: 3, Severity: schemagen_dto.SeverityWarning}}, mapped)
	assert.Nil(t, compiler.mapDiagnostics("x", nil, nil))
}

func TestGenerateAll_EmitDigest(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema("\tName string\n"))

	report, err := project.service(t, schemagen_dto.Options{EmitDigest: new(true)}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)

	require.NoError(t, err)
	assert.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
	assert.True(t, project.exists(t, "order/order_digest_pwk.go"))
	assert.Contains(t, project.read(t, "order/"+optionsFileName), "emit-digest=true")
}

func TestCompiler_EmptySourcesReturnsError(t *testing.T) {
	c := &compiler{displayPath: func(relativePath string) string { return relativePath }}

	_, err := c.compile(t.Context(), &schemagen_dto.Package{Directory: "order", Name: "order"}, nil, false, nil)

	require.ErrorIs(t, err, errNoSchemaSources)
}

func TestCallPeriwinkle_RecoversPanicWithoutStackInError(t *testing.T) {
	_, err := callPeriwinkle(t.Context(), "TestOp", func() (int, error) {
		panic("unexpected nil node")
	})

	require.ErrorIs(t, err, errPeriwinklePanic)
	assert.Contains(t, err.Error(), "unexpected nil node")
	assert.NotContains(t, err.Error(), "goroutine ")
}
