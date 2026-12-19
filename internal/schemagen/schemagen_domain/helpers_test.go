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
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safedisk"
)

const (
	testModuleName     = "example.com/app"
	paddingWarningCode = "P050"
	paddedOrderSchema  = "package order\n\nschema order\n\ntype Point struct {\n\tA uint8\n\tB uint64\n\tC uint8\n}\n\n" +
		"@root\ntype Order record {\n\tID uint64\n\tLocation Point\n}\n"
	importingOrderSchema = "package order\n\nschema order\n\nimport \"_shared/common.pwk\"\n\n@root\ntype Order record {\n\tID uint64\n\tTotal Money\n}\n"
	sharedCommonSchema   = "package shared\n\nschema common\n\ntype Money struct {\n\tUnits uint64\n}\n"
)

type testProject struct {
	factory safedisk.Factory
	root    string
}

func newTestProject(t *testing.T) *testProject {
	t.Helper()
	root := t.TempDir()
	factory, err := safedisk.NewFactory(safedisk.FactoryConfig{
		CWD:               root,
		AllowedPaths:      []string{root},
		Enabled:           true,
		RequireSingleLink: false,
		NoSymlinks:        false,
	})
	require.NoError(t, err)
	return &testProject{root: root, factory: factory}
}

func (p *testProject) service(t *testing.T, options schemagen_dto.Options) *Service {
	t.Helper()
	return NewService(p.factory, &Config{
		BaseDirectory:    p.root,
		SchemasDirectory: "schemas",
		ModuleName:       testModuleName,
		Options:          options,
	})
}

func (p *testProject) recordedService(t *testing.T) *Service {
	t.Helper()
	return NewService(p.factory, &Config{
		BaseDirectory:      p.root,
		SchemasDirectory:   "schemas",
		ModuleName:         testModuleName,
		Options:            schemagen_dto.Options{},
		UseRecordedOptions: true,
	})
}

func (p *testProject) write(t *testing.T, relativePath, content string) string {
	t.Helper()
	full := filepath.Join(p.root, "schemas", filepath.FromSlash(relativePath))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
	require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	return full
}

func (p *testProject) read(t *testing.T, relativePath string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(p.root, "schemas", filepath.FromSlash(relativePath)))
	require.NoError(t, err)
	return string(content)
}

func (p *testProject) exists(t *testing.T, relativePath string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(p.root, "schemas", filepath.FromSlash(relativePath)))
	return err == nil
}

func (p *testProject) remove(t *testing.T, relativePath string) {
	t.Helper()
	require.NoError(t, os.Remove(filepath.Join(p.root, "schemas", filepath.FromSlash(relativePath))))
}

func orderSchema(fields string) string {
	return fmt.Sprintf("package order\n\nschema order\n\n@root\ntype Order record {\n\tID uint64\n%s}\n", fields)
}

func diagnosticCodes(diagnostics []schemagen_dto.Diagnostic) []string {
	codes := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		codes = append(codes, diagnostic.Code)
	}
	return codes
}

func countCode(diagnostics []schemagen_dto.Diagnostic, code string) int {
	count := 0
	for _, diagnostic := range diagnostics {
		if diagnostic.Code == code {
			count++
		}
	}
	return count
}
