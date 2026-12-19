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
	"fmt"
	"path/filepath"
	"slices"

	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/schemagen/schemagen_adapters"
	"piko.sh/piko/internal/schemagen/schemagen_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

// SchemaRegenerator updates generated packages for the development watcher.
type SchemaRegenerator struct {
	// service generates the schema packages.
	service *schemagen_domain.Service

	// baseDirectory is the project root that watcher paths are relative to.
	baseDirectory string
}

var (
	_ lifecycle_domain.SchemaRegenerator = (*SchemaRegenerator)(nil)
)

// NewSchemaRegenerator creates a schema regenerator for the dev watcher.
//
// Takes service (*schemagen_domain.Service) which generates the schema packages.
// Takes baseDirectory (string) which is the project root.
//
// Returns *SchemaRegenerator which is ready to use.
func NewSchemaRegenerator(service *schemagen_domain.Service, baseDirectory string) *SchemaRegenerator {
	return &SchemaRegenerator{service: service, baseDirectory: baseDirectory}
}

// RegenerateSchema regenerates a package and warns about breaking changes.
//
// A missing service or a path outside the configured schemas marks the result as skipped.
//
// Takes schemaPath (string) which is the changed schema file.
//
// Returns lifecycle_domain.SchemaRegeneration which holds the diagnostics, the changed
// import paths and the project-relative paths of the files written or removed.
// Returns error when the schemas directory cannot be read or written, or the context is
// cancelled.
func (r *SchemaRegenerator) RegenerateSchema(ctx context.Context, schemaPath string) (lifecycle_domain.SchemaRegeneration, error) {
	if r.service == nil {
		return skippedSchemaRegeneration(), nil
	}
	report, err := r.service.RegeneratePackage(ctx, schemaPath, schemagen_dto.CompatibilityWarn)
	if errors.Is(err, schemagen_domain.ErrNotSchemaFile) || errors.Is(err, schemagen_domain.ErrPathOutsideSchemas) {
		return skippedSchemaRegeneration(), nil
	}
	if err != nil {
		return r.partialRegeneration(report, schemaPath), fmt.Errorf("regenerating the schema package: %w", err)
	}

	diagnostics := report.AllDiagnostics()
	result := lifecycle_domain.SchemaRegeneration{
		Sources:            report.AllSources(),
		Scope:              r.scope(report, schemaPath),
		Diagnostics:        schemagen_adapters.ToASTDiagnostics(diagnostics),
		ChangedImportPaths: nil,
		GeneratedFiles:     nil,
		HasErrors:          schemagen_dto.HasErrors(diagnostics),
		Skipped:            false,
	}
	for index := range report.Packages {
		pkg := &report.Packages[index]
		if !pkg.Changed() {
			continue
		}
		importPath := pkg.Package.ImportPath
		if importPath == "" {
			importPath = pkg.Package.Directory
		}
		result.ChangedImportPaths = append(result.ChangedImportPaths, importPath)
		result.GeneratedFiles = r.appendGeneratedFiles(result.GeneratedFiles, pkg)
	}
	return result, nil
}

// partialRegeneration preserves the scope and any generated or pruned paths completed
// before RegeneratePackage returned an error so echo suppression still covers them.
//
// Takes report (*schemagen_dto.Report) which may hold partial package results.
// Takes schemaPath (string) which is the changed schema file.
//
// Returns lifecycle_domain.SchemaRegeneration which holds the scope and partial paths.
func (r *SchemaRegenerator) partialRegeneration(report *schemagen_dto.Report, schemaPath string) lifecycle_domain.SchemaRegeneration {
	result := lifecycle_domain.SchemaRegeneration{
		Sources:            nil,
		Scope:              r.scope(report, schemaPath),
		Diagnostics:        nil,
		ChangedImportPaths: nil,
		GeneratedFiles:     nil,
		HasErrors:          false,
		Skipped:            false,
	}
	if report == nil {
		return result
	}
	for index := range report.Packages {
		result.GeneratedFiles = r.appendGeneratedFiles(result.GeneratedFiles, &report.Packages[index])
	}
	return result
}

// appendGeneratedFiles appends the project-relative paths of a package's written and
// pruned files.
//
// Takes paths ([]string) which receives the paths.
// Takes pkg (*schemagen_dto.PackageResult) which lists the files.
//
// Returns []string which is paths with the package's files appended.
func (r *SchemaRegenerator) appendGeneratedFiles(paths []string, pkg *schemagen_dto.PackageResult) []string {
	for _, file := range slices.Concat(pkg.WrittenFiles, pkg.PrunedFiles) {
		paths = append(paths, r.projectPath(r.schemasPath(file)))
	}
	return paths
}

// scope names the package a report covers, or the schema file when the report holds no
// single package.
//
// Takes report (*schemagen_dto.Report) which is the regeneration result.
// Takes schemaPath (string) which is the changed schema file.
//
// Returns string which is a project-relative, slash-separated path.
func (r *SchemaRegenerator) scope(report *schemagen_dto.Report, schemaPath string) string {
	if report != nil && len(report.Packages) == 1 && report.Packages[0].Package.Directory != "" {
		return r.projectPath(r.schemasPath(report.Packages[0].Package.Directory))
	}
	return r.projectPath(schemaPath)
}

// schemasPath resolves a relative path under the schemas directory.
//
// Takes relativePath (string) which is the path inside the schemas directory.
//
// Returns string which is the joined path.
func (r *SchemaRegenerator) schemasPath(relativePath string) string {
	return filepath.Join(r.service.SchemasRoot(), filepath.FromSlash(relativePath))
}

// projectPath converts a path to the slash-separated form used by the watcher.
//
// Takes target (string) which is the path to convert.
//
// Returns string which is relative to the project when possible. External paths are
// absolute unless resolution fails.
func (r *SchemaRegenerator) projectPath(target string) string {
	base, baseErr := filepath.Abs(r.baseDirectory)
	absolute, targetErr := filepath.Abs(target)
	if baseErr != nil || targetErr != nil {
		return filepath.ToSlash(filepath.Clean(target))
	}
	relative, err := filepath.Rel(base, absolute)
	if err != nil || !filepath.IsLocal(relative) {
		return filepath.ToSlash(absolute)
	}
	return filepath.ToSlash(relative)
}

// skippedSchemaRegeneration reports that the watcher skipped a schema path.
//
// Returns lifecycle_domain.SchemaRegeneration which is marked Skipped and holds nothing
// else.
func skippedSchemaRegeneration() lifecycle_domain.SchemaRegeneration {
	return lifecycle_domain.SchemaRegeneration{
		Sources:            nil,
		Scope:              "",
		Diagnostics:        nil,
		ChangedImportPaths: nil,
		GeneratedFiles:     nil,
		HasErrors:          false,
		Skipped:            true,
	}
}
