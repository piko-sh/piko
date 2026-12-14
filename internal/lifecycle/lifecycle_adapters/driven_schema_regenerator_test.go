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

package lifecycle_adapters

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/schemagen/schemagen_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safedisk"
)

const (
	regeneratorTestModule = "example.com/app"
	regeneratorOrderV1    = "package order\n\nschema order\n\n@root\ntype Order record {\n\tID uint64\n}\n"
	regeneratorOrderV2    = "package order\n\nschema order\n\n@root\ntype Order record {\n\tID uint64\n\tNote string\n}\n"
)

func newRegeneratorProject(t *testing.T) (string, *SchemaRegenerator) {
	t.Helper()
	root := t.TempDir()
	factory, err := safedisk.NewFactory(safedisk.FactoryConfig{
		CWD:          root,
		AllowedPaths: []string{root},
		Enabled:      true,
	})
	require.NoError(t, err)
	service := schemagen_domain.NewService(factory, &schemagen_domain.Config{
		BaseDirectory:    root,
		SchemasDirectory: "schemas",
		ModuleName:       regeneratorTestModule,
		Options:          schemagen_dto.Options{},
	})
	return root, NewSchemaRegenerator(service, root)
}

func writeRegeneratorSchema(t *testing.T, root, relativePath, content string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(relativePath))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
	require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	return full
}

func TestSchemaRegenerator_GeneratesAndReportsProjectPaths(t *testing.T) {
	t.Parallel()
	root, regenerator := newRegeneratorProject(t)
	schemaPath := writeRegeneratorSchema(t, root, "schemas/order.pwk", regeneratorOrderV1)

	result, err := regenerator.RegenerateSchema(t.Context(), schemaPath)

	require.NoError(t, err)
	assert.False(t, result.Skipped)
	assert.False(t, result.HasErrors)
	assert.Equal(t, "schemas/order", result.Scope)
	assert.Equal(t, []string{regeneratorTestModule + "/schemas/order"}, result.ChangedImportPaths)
	require.NotEmpty(t, result.GeneratedFiles)
	for _, file := range result.GeneratedFiles {
		assert.Regexp(t, `^schemas/order/[^/]+\.go$`, file)
		assert.FileExists(t, filepath.Join(root, filepath.FromSlash(file)))
	}

	again, err := regenerator.RegenerateSchema(t.Context(), schemaPath)
	require.NoError(t, err)
	assert.Empty(t, again.ChangedImportPaths, "an unchanged schema writes nothing")
	assert.Empty(t, again.GeneratedFiles)
}

func TestSchemaRegenerator_BreakingChangeOnlyWarns(t *testing.T) {
	t.Parallel()
	root, regenerator := newRegeneratorProject(t)
	schemaPath := writeRegeneratorSchema(t, root, "schemas/order.pwk", regeneratorOrderV2)
	_, err := regenerator.service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	writeRegeneratorSchema(t, root, "schemas/order.pwk", regeneratorOrderV1)
	result, err := regenerator.RegenerateSchema(t.Context(), schemaPath)

	require.NoError(t, err)
	assert.False(t, result.HasErrors, "dev reload never fails on a breaking change")
	require.NotEmpty(t, result.Diagnostics)
	for _, diagnostic := range result.Diagnostics {
		assert.Equal(t, ast_domain.Warning, diagnostic.Severity, diagnostic.Code)
	}
	assert.NotEmpty(t, result.ChangedImportPaths)
}

func TestSchemaRegenerator_InvalidSchemaReportsErrors(t *testing.T) {
	t.Parallel()
	root, regenerator := newRegeneratorProject(t)
	schemaPath := writeRegeneratorSchema(t, root, "schemas/order.pwk", "package order\n\nschema order\n\ntype Order record {\n\tID Missing\n}\n")

	result, err := regenerator.RegenerateSchema(t.Context(), schemaPath)

	require.NoError(t, err)
	assert.True(t, result.HasErrors)
	assert.NotEmpty(t, result.Diagnostics)
	assert.NotEmpty(t, result.Sources)
	assert.Empty(t, result.ChangedImportPaths)
}

func TestSchemaRegenerator_RemovedSchemaPrunesItsPackage(t *testing.T) {
	t.Parallel()
	root, regenerator := newRegeneratorProject(t)
	schemaPath := writeRegeneratorSchema(t, root, "schemas/order.pwk", regeneratorOrderV1)
	first, err := regenerator.RegenerateSchema(t.Context(), schemaPath)
	require.NoError(t, err)
	require.NotEmpty(t, first.GeneratedFiles)

	require.NoError(t, os.Remove(schemaPath))
	result, err := regenerator.RegenerateSchema(t.Context(), schemaPath)

	require.NoError(t, err)
	assert.Equal(t, []string{regeneratorTestModule + "/schemas/order"}, result.ChangedImportPaths)
	assert.ElementsMatch(t, first.GeneratedFiles, result.GeneratedFiles)
	for _, file := range result.GeneratedFiles {
		assert.NoFileExists(t, filepath.Join(root, filepath.FromSlash(file)))
	}
}

func TestSchemaRegenerator_SharedFileRegeneratesItsImporters(t *testing.T) {
	t.Parallel()
	root, regenerator := newRegeneratorProject(t)
	sharedPath := writeRegeneratorSchema(t, root, "schemas/_shared/money.pwk", "package shared\n\nschema money\n\ntype Money struct {\n\tUnits uint64\n}\n")
	writeRegeneratorSchema(t, root, "schemas/order.pwk", "package order\n\nschema order\n\nimport \"_shared/money.pwk\"\n\n@root\ntype Order record {\n\tID uint64\n\tTotal Money\n}\n")
	writeRegeneratorSchema(t, root, "schemas/user.pwk", strings.ReplaceAll(regeneratorOrderV1, "order", "user"))
	_, err := regenerator.service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	writeRegeneratorSchema(t, root, "schemas/_shared/money.pwk", "package shared\n\nschema money\n\ntype Money struct {\n\tUnits uint64\n\tCents uint8\n}\n")
	result, err := regenerator.RegenerateSchema(t.Context(), sharedPath)

	require.NoError(t, err)
	assert.False(t, result.Skipped)
	assert.Equal(t, []string{regeneratorTestModule + "/schemas/order"}, result.ChangedImportPaths)
	assert.Equal(t, "schemas/order", result.Scope)
}

func TestSchemaRegenerator_SkipsPathsThatAreNotSchemas(t *testing.T) {
	t.Parallel()
	root, regenerator := newRegeneratorProject(t)

	for _, path := range []string{
		filepath.Join(root, "schemas", ".old", "order.pwk"),
		filepath.Join(root, "elsewhere", "order.pwk"),
		filepath.Join(root, "schemas", "order.txt"),
	} {
		result, err := regenerator.RegenerateSchema(t.Context(), path)
		require.NoError(t, err, path)
		assert.True(t, result.Skipped, path)
	}

	empty := NewSchemaRegenerator(nil, root)
	result, err := empty.RegenerateSchema(t.Context(), filepath.Join(root, "schemas", "order.pwk"))
	require.NoError(t, err)
	assert.True(t, result.Skipped)
}

func TestSchemaRegenerator_CancelledContextFails(t *testing.T) {
	t.Parallel()
	root, regenerator := newRegeneratorProject(t)
	schemaPath := writeRegeneratorSchema(t, root, "schemas/order.pwk", regeneratorOrderV1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := regenerator.RegenerateSchema(ctx, schemaPath)

	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestSchemaRegenerator_ProjectPath(t *testing.T) {
	t.Parallel()
	root, regenerator := newRegeneratorProject(t)

	assert.Equal(t, "schemas/order", regenerator.projectPath(filepath.Join(root, "schemas", "order")))
	outside := filepath.Join(filepath.Dir(root), "elsewhere")
	assert.Equal(t, filepath.ToSlash(outside), regenerator.projectPath(outside))
}

func TestSchemaRegenerator_LayoutErrorIsScopedToTheFile(t *testing.T) {
	t.Parallel()
	root, regenerator := newRegeneratorProject(t)
	schemaPath := writeRegeneratorSchema(t, root, "schemas/billing/invoice.pwk", regeneratorOrderV1)
	writeRegeneratorSchema(t, root, "schemas/billing/receipt.pwk", regeneratorOrderV1)

	result, err := regenerator.RegenerateSchema(t.Context(), schemaPath)

	require.NoError(t, err)
	assert.True(t, result.HasErrors)
	assert.Equal(t, "schemas/billing/invoice.pwk", result.Scope)
	assert.Empty(t, result.ChangedImportPaths)
}

type failingAfterFirstWriteSandbox struct {
	safedisk.Sandbox
	writes int
	err    error
}

func (s *failingAfterFirstWriteSandbox) WriteFileAtomic(name string, data []byte, perm fs.FileMode) error {
	s.writes++
	if s.writes > 1 {
		return s.err
	}
	return s.Sandbox.WriteFileAtomic(name, data, perm)
}

type failingAfterFirstWriteFactory struct {
	safedisk.Factory
	err error
}

func (f *failingAfterFirstWriteFactory) Create(purpose, directory string, mode safedisk.Mode) (safedisk.Sandbox, error) {
	sandbox, err := f.Factory.Create(purpose, directory, mode)
	if err != nil || mode != safedisk.ModeReadWrite {
		return sandbox, err
	}
	return &failingAfterFirstWriteSandbox{Sandbox: sandbox, err: f.err}, nil
}

func TestSchemaRegenerator_ReturnsPartialGeneratedFilesOnWriteError(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	baseFactory, err := safedisk.NewFactory(safedisk.FactoryConfig{
		CWD:          root,
		AllowedPaths: []string{root},
		Enabled:      true,
	})
	require.NoError(t, err)
	writeErr := errors.New("disk full")
	service := schemagen_domain.NewService(&failingAfterFirstWriteFactory{
		Factory: baseFactory,
		err:     writeErr,
	}, &schemagen_domain.Config{
		BaseDirectory:    root,
		SchemasDirectory: "schemas",
		ModuleName:       regeneratorTestModule,
		Options:          schemagen_dto.Options{EmitTests: new(true)},
	})
	regenerator := NewSchemaRegenerator(service, root)
	schemaPath := writeRegeneratorSchema(t, root, "schemas/order.pwk", regeneratorOrderV1)

	result, err := regenerator.RegenerateSchema(t.Context(), schemaPath)
	require.ErrorIs(t, err, writeErr)
	assert.Equal(t, "schemas/order", result.Scope)
	assert.Len(t, result.GeneratedFiles, 1)
}
