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

func TestValidate(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})
	orderPath := project.write(t, "order.pwk", orderSchema("\tName string\n"))
	_, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	codeBefore := project.read(t, "order/order_pwk.go")

	clean, err := service.Validate(t.Context(), orderPath, []byte(orderSchema("\tName string\n")))
	require.NoError(t, err)
	assert.Empty(t, clean)

	broken, err := service.Validate(t.Context(), orderPath, []byte("package order\n\nschema order\n\ntype {\n"))
	require.NoError(t, err)
	require.NotEmpty(t, broken)
	assert.True(t, broken[0].IsError())

	breaking, err := service.Validate(t.Context(), orderPath, []byte(orderSchema("\tName uint32\n")))
	require.NoError(t, err)
	require.NotEmpty(t, breaking)
	assert.False(t, schemagen_dto.HasErrors(breaking), "breaking changes are warnings in the editor")
	assert.Contains(t, diagnosticCodes(breaking), schemagen_dto.CodeBreakingChange)

	assert.Equal(t, codeBefore, project.read(t, "order/order_pwk.go"), "validation must not write")

	tooLarge, err := project.service(t, schemagen_dto.Options{Limits: schemagen_dto.Limits{MaxSchemaBytes: 8}}).Validate(t.Context(), orderPath, []byte(orderSchema("")))
	require.NoError(t, err)
	assert.Equal(t, []string{schemagen_dto.CodeLimitExceeded}, diagnosticCodes(tooLarge))
}

func TestValidate_UnsavedFiles(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})

	withoutDirectory, err := service.Validate(t.Context(), filepath.Join(project.root, "schemas", "new.pwk"), []byte(orderSchema("")))
	require.NoError(t, err)
	assert.Empty(t, withoutDirectory)

	project.write(t, "billing/v1_init.pwk", invoiceRevision(""))
	revision, err := service.Validate(t.Context(), filepath.Join(project.root, "schemas", "billing", "v2_new.pwk"), []byte(invoiceRevision("\tAmount string\n")))
	require.NoError(t, err)
	assert.False(t, schemagen_dto.HasErrors(revision), "%v", revision)

	_, err = service.Validate(t.Context(), filepath.Join(project.root, "other.pwk"), nil)
	require.ErrorIs(t, err, ErrPathOutsideSchemas)
}

func TestValidate_LineageUsesSiblingRevisions(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "billing/v1_init.pwk", invoiceRevision(""))
	secondPath := project.write(t, "billing/v2_amount.pwk", invoiceRevision("\tAmount string\n"))

	diagnostics, err := project.service(t, schemagen_dto.Options{}).Validate(t.Context(), secondPath, []byte(invoiceRevision("\tAmount string\n")))
	require.NoError(t, err)
	assert.False(t, schemagen_dto.HasErrors(diagnostics), "%v", diagnostics)
	assert.Contains(t, diagnosticCodes(diagnostics), "P064", "lineage checks run across sibling revisions")

	project.write(t, "billing/v1_other.pwk", invoiceRevision(""))
	duplicate, err := project.service(t, schemagen_dto.Options{}).Validate(t.Context(), secondPath, []byte(invoiceRevision("")))
	require.NoError(t, err)
	assert.Contains(t, diagnosticCodes(duplicate), schemagen_dto.CodeInvalidRevision)
}

func TestValidate_UsesRecordedOptions(t *testing.T) {
	project := newTestProject(t)
	orderPath := project.write(t, "order.pwk", orderSchema(""))
	recorded := project.recordedService(t)

	diagnostics, err := recorded.Validate(t.Context(), orderPath, []byte(orderSchema("\tName string\n")))
	require.NoError(t, err)
	assert.Empty(t, diagnostics)

	encodedOptions, err := encodeOptionsRecord(&schemagen_dto.Options{EmitTests: new(true)})
	require.NoError(t, err)
	project.write(t, "order/"+optionsFileName, string(encodedOptions))
	diagnostics, err = recorded.Validate(t.Context(), orderPath, []byte(orderSchema("\tName string\n")))
	require.NoError(t, err)
	assert.Empty(t, diagnostics)

	project.remove(t, "order/"+optionsFileName)
	project.write(t, "order/"+optionsFileName+"/inner", "")
	_, err = recorded.Validate(t.Context(), orderPath, []byte(orderSchema("")))
	require.Error(t, err)
}

func TestValidate_UnsavedLineageFileChecksSiblingRevisions(t *testing.T) {
	project := newTestProject(t)
	service := project.service(t, schemagen_dto.Options{})
	project.write(t, "billing/v1_init.pwk", invoiceRevision(""))

	t.Run("revision gap is caught before saving", func(t *testing.T) {
		diagnostics, err := service.Validate(
			t.Context(),
			filepath.Join(project.root, "schemas", "billing", "v3_gap.pwk"),
			[]byte(invoiceRevision("\tAmount string\n")),
		)
		require.NoError(t, err)
		assert.True(t, schemagen_dto.HasErrors(diagnostics), "expected revision gap error, got %v", diagnostics)
		assert.Contains(t, diagnosticCodes(diagnostics), schemagen_dto.CodeInvalidRevision)
	})

	t.Run("root name mismatch is caught before saving", func(t *testing.T) {
		differentRoot := "package billing\n\nschema invoice\n\n@root\ntype Receipt record {\n\tID uint64\n}\n"
		diagnostics, err := service.Validate(
			t.Context(),
			filepath.Join(project.root, "schemas", "billing", "v2_wrong_root.pwk"),
			[]byte(differentRoot),
		)
		require.NoError(t, err)
		assert.True(t, schemagen_dto.HasErrors(diagnostics), "expected root mismatch error, got %v", diagnostics)
	})

	t.Run("duplicate revision number is caught before saving", func(t *testing.T) {
		diagnostics, err := service.Validate(
			t.Context(),
			filepath.Join(project.root, "schemas", "billing", "v1_duplicate.pwk"),
			[]byte(invoiceRevision("")),
		)
		require.NoError(t, err)
		assert.Contains(t, diagnosticCodes(diagnostics), schemagen_dto.CodeInvalidRevision)
	})

	t.Run("compatible revision runs cross-revision checks", func(t *testing.T) {
		diagnostics, err := service.Validate(
			t.Context(),
			filepath.Join(project.root, "schemas", "billing", "v2_amount.pwk"),
			[]byte(invoiceRevision("\tAmount string\n")),
		)
		require.NoError(t, err)
		assert.False(t, schemagen_dto.HasErrors(diagnostics), "%v", diagnostics)
		assert.Contains(t, diagnosticCodes(diagnostics), "P064")
	})
}

func TestValidate_CrowdedDirectoryIsADiagnostic(t *testing.T) {
	project := newTestProject(t)
	content := invoiceRevision("")
	schemaPath := project.write(t, "billing/v1.pwk", content)
	project.write(t, "billing/notes.txt", "")
	project.write(t, "billing/more.txt", "")
	service := project.service(t, schemagen_dto.Options{Limits: schemagen_dto.Limits{MaxDirectoryEntries: 2}})

	diagnostics, err := service.Validate(t.Context(), schemaPath, []byte(content))

	require.NoError(t, err)
	require.Len(t, diagnostics, 1)
	assert.Equal(t, schemagen_dto.CodeLimitExceeded, diagnostics[0].Code)

	report, err := service.RegeneratePackage(t.Context(), schemaPath, schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	assert.True(t, report.HasErrors())
	assert.Empty(t, report.Packages)
}

func TestValidate_ChecksSharedFilesOnTheirOwn(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/base.pwk", sharedSchema("base", "", "type Money struct {\n\tUnits uint64\n}\n"))
	sharedPath := project.write(t, "_shared/left.pwk", sharedSchema("left", "import \"_shared/base.pwk\"\n", "type Left struct {\n\tAmount Money\n}\n"))
	service := project.service(t, schemagen_dto.Options{})
	var imports []string

	diagnostics, err := service.Validate(t.Context(), sharedPath, []byte(project.read(t, "_shared/left.pwk")),
		WithValidateImports(func(importPaths []string) { imports = importPaths }))

	require.NoError(t, err)
	assert.Empty(t, diagnostics)
	assert.Equal(t, []string{"_shared/base.pwk"}, imports)

	broken, err := service.Validate(t.Context(), sharedPath, []byte(sharedSchema("left", "import \"_shared/base.pwk\"\n", "type Left struct {\n\tAmount Missing\n}\n")))
	require.NoError(t, err)
	assert.Contains(t, diagnosticCodes(broken), "P072")
}

func TestValidate_UsesTheImportOverlay(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/money.pwk", sharedSchema("money", "", "type Money struct {\n\tUnits uint64\n}\n"))
	content := importSchema("import \"_shared/money.pwk\"\n", "\tTotal Money\n")
	schemaPath := project.write(t, "order.pwk", content)
	overlay := func(importPath string) ([]byte, bool) {
		if importPath != "_shared/money.pwk" {
			return nil, false
		}
		return []byte(sharedSchema("money", "", "type Money struct {\n\tUnits Missing\n}\n")), true
	}
	var imports []string

	diagnostics, err := project.service(t, schemagen_dto.Options{}).Validate(t.Context(), schemaPath, []byte(content),
		WithValidateImportOverlay(overlay), WithValidateImports(func(importPaths []string) { imports = importPaths }))

	require.NoError(t, err)
	require.NotEmpty(t, diagnostics)
	assert.Equal(t, "P072", diagnostics[0].Code)
	assert.Equal(t, filepath.Join(project.root, "schemas", "_shared", "money.pwk"), diagnostics[0].File)
	assert.Equal(t, 5, diagnostics[0].ImportLine)
	assert.Equal(t, []string{"_shared/money.pwk"}, imports)
}
