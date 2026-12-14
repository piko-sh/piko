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
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/schemagen/schemagen_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safedisk"
)

const (
	moduleName        = "piko.sh/piko/tests/integration/pwk_schemas"
	schemasDirectory  = "schemas"
	goldenDirectory   = "testdata/golden"
	projectsDirectory = "testdata/projects"
)

var (
	updateGolden = flag.Bool("update", false, "Rewrite the committed schema packages and golden reports")
)

type project struct {
	service *schemagen_domain.Service
	root    string
}

func newProjectAt(t *testing.T, root string) *project {
	t.Helper()
	return newProjectWith(t, root, false)
}

func newProjectWith(t *testing.T, root string, useRecordedOptions bool) *project {
	t.Helper()
	factory, err := safedisk.NewFactory(safedisk.FactoryConfig{
		CWD:               root,
		AllowedPaths:      []string{root},
		Enabled:           true,
		RequireSingleLink: false,
		NoSymlinks:        true,
	})
	require.NoError(t, err)
	service := schemagen_domain.NewService(factory, &schemagen_domain.Config{
		BaseDirectory:      root,
		SchemasDirectory:   schemasDirectory,
		ModuleName:         moduleName,
		Options:            schemagen_dto.Options{},
		UseRecordedOptions: useRecordedOptions,
	})
	return &project{service: service, root: root}
}

func copyProject(t *testing.T, source string) *project {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.CopyFS(root, os.DirFS(source)))
	return newProjectAt(t, root)
}

func (p *project) generate(t *testing.T, mode schemagen_dto.CompatibilityMode) *schemagen_dto.Report {
	t.Helper()
	report, err := p.service.GenerateAll(t.Context(), mode)
	require.NoError(t, err)
	require.NotNil(t, report)
	return report
}

func (p *project) path(relativePath string) string {
	return filepath.Join(p.root, filepath.FromSlash(relativePath))
}

func (p *project) read(t *testing.T, relativePath string) string {
	t.Helper()
	content, err := os.ReadFile(p.path(relativePath))
	require.NoError(t, err)
	return string(content)
}

func (p *project) write(t *testing.T, relativePath, content string) {
	t.Helper()
	target := p.path(relativePath)
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o750))
	require.NoError(t, os.WriteFile(target, []byte(content), 0o600))
}

func (p *project) files(t *testing.T) map[string]string {
	t.Helper()
	return readTree(t, p.root)
}

func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	schemasRoot := filepath.Join(root, schemasDirectory)
	err := filepath.WalkDir(schemasRoot, func(walkPath string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		content, err := os.ReadFile(walkPath)
		if err != nil {
			return err
		}
		relativePath, err := filepath.Rel(root, walkPath)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(relativePath)] = string(content)
		return nil
	})
	require.NoError(t, err)
	return files
}

func (p *project) describe(t *testing.T, report *schemagen_dto.Report) string {
	t.Helper()
	var builder strings.Builder
	builder.WriteString("packages:\n")
	for index := range report.Packages {
		result := &report.Packages[index]
		_, _ = fmt.Fprintf(&builder, "  %s package=%s kind=%s import=%s generated=%t breaking=%t snapshot_advanced=%t options_recorded=%t removed=%t\n",
			result.Package.Directory, result.Package.Name, result.Package.Kind, result.Package.ImportPath,
			result.Generated, result.Breaking, result.SnapshotAdvanced, result.OptionsRecorded, result.Removed)
	}
	builder.WriteString("diagnostics:\n")
	for _, diagnostic := range report.AllDiagnostics() {
		_, _ = fmt.Fprintf(&builder, "  %s\n", p.relative(diagnostic.String()))
	}
	files := p.files(t)
	names := slices.Sorted(maps.Keys(files))
	builder.WriteString("files:\n")
	for _, name := range names {
		content := files[name]
		if strings.HasSuffix(name, ".go") {
			digest := sha256.Sum256([]byte(content))
			_, _ = fmt.Fprintf(&builder, "  %s bytes=%d sha256=%s\n", name, len(content), hex.EncodeToString(digest[:8]))
			continue
		}
		_, _ = fmt.Fprintf(&builder, "  %s\n", name)
	}
	for _, name := range names {
		if strings.HasSuffix(name, ".go") {
			continue
		}
		_, _ = fmt.Fprintf(&builder, "\n--- %s\n%s", name, files[name])
	}
	return builder.String()
}

func (p *project) relative(text string) string {
	return filepath.ToSlash(strings.ReplaceAll(text, p.root+string(filepath.Separator), ""))
}

func assertGolden(t *testing.T, name, content string) {
	t.Helper()
	goldenPath := filepath.Join(goldenDirectory, name+".golden")
	if *updateGolden {
		require.NoError(t, os.MkdirAll(goldenDirectory, 0o750))
		require.NoError(t, os.WriteFile(goldenPath, []byte(content), 0o600))
		return
	}
	committed, err := os.ReadFile(goldenPath)
	require.NoError(t, err, "missing golden file %s; run with -update", goldenPath)
	require.Equal(t, string(committed), content, "%s changed; run with -update and review the difference", goldenPath)
}

func diagnosticCodes(report *schemagen_dto.Report) []string {
	diagnostics := report.AllDiagnostics()
	codes := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		codes = append(codes, diagnostic.Code)
	}
	return codes
}
