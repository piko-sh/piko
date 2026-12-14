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
	"maps"
	"path"
	"slices"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safedisk"
)

// ValidateOption configures one Validate call.
type ValidateOption func(*validateConfig)

// validateConfig holds the settings of one Validate call.
type validateConfig struct {
	// overlay returns unsaved text for an import path before the disk is read, or is nil.
	overlay func(importPath string) ([]byte, bool)

	// onImports receives the files the checked schema imported, or is nil.
	onImports func(importPaths []string)
}

// Validate checks a schema in memory alongside the other files in its package.
//
// Validation leaves files unchanged and reports breaking changes as warnings.
// Shared schemas need no root record and skip package checks. A service configured
// to use recorded options falls back to its own settings if none are usable.
//
// Takes schemaPath (string) which is the schema file, absolute or relative to the working
// directory.
// Takes content ([]byte) which is the text to check in place of the file on disk.
// Takes options (...ValidateOption) which add an import overlay or report the imported
// files.
//
// Returns []schemagen_dto.Diagnostic which lists the findings for the whole package.
// Returns error which wraps ErrPathOutsideSchemas or ErrNotSchemaFile for an invalid
// path, or reports a file system failure, cancellation or a recovered Periwinkle panic.
func (s *Service) Validate(
	ctx context.Context,
	schemaPath string,
	content []byte,
	options ...ValidateOption,
) ([]schemagen_dto.Diagnostic, error) {
	config := validateConfig{overlay: nil, onImports: nil}
	for _, option := range options {
		if option != nil {
			option(&config)
		}
	}
	relativePath, shared, err := s.relativeSchemaPath(schemaPath)
	if err != nil {
		return nil, err
	}
	if len(content) > s.limits.MaxSchemaBytes {
		return []schemagen_dto.Diagnostic{s.limitDiagnostic(relativePath, int64(len(content)))}, nil
	}
	sandbox, exists, err := s.openSandbox(safedisk.ModeReadOnly)
	if err != nil {
		return nil, err
	}
	if exists {
		defer closeSandbox(ctx, sandbox)
	}
	loader := s.importLoader(sandbox, new(s.limits.MaxTotalSchemaBytes), WithImportOverlay(config.overlay))
	if config.onImports != nil {
		defer func() { config.onImports(slices.Sorted(maps.Keys(loader.Files()))) }()
	}
	if shared {
		return s.validateShared(ctx, relativePath, content, loader)
	}
	return s.validatePackage(ctx, sandbox, exists, relativePath, content, loader)
}

// validatePackage checks a schema in memory alongside the other files in its package.
//
// Takes sandbox (safedisk.Sandbox) which confines reads, or is nil when the schemas
// directory does not exist.
// Takes exists (bool) which is true when the schemas directory exists.
// Takes relativePath (string) which is the slash-separated schema path.
// Takes content ([]byte) which is the text to check.
// Takes loader (*ImportLoader) which resolves the schema's imports.
//
// Returns []schemagen_dto.Diagnostic which lists the findings for the whole package.
// Returns error when file access fails, the context is cancelled or Periwinkle panics.
func (s *Service) validatePackage(
	ctx context.Context,
	sandbox safedisk.Sandbox,
	exists bool,
	relativePath string,
	content []byte,
	loader *ImportLoader,
) ([]schemagen_dto.Diagnostic, error) {
	pkg := singleFilePackage(relativePath)
	packageCompiler := s.compiler
	var diagnostics []schemagen_dto.Diagnostic
	if exists {
		var err error
		pkg, packageCompiler, diagnostics, err = s.validationTarget(ctx, sandbox, relativePath)
		if err != nil {
			return nil, err
		}
	}
	if schemagen_dto.HasErrors(diagnostics) || pkg == nil {
		return diagnostics, nil
	}

	sources, readDiagnostics, err := s.readSources(sandbox, new(s.limits.MaxTotalSchemaBytes), pkg, relativePath, content)
	if err != nil {
		return nil, err
	}
	if len(readDiagnostics) > 0 {
		return append(diagnostics, readDiagnostics...), nil
	}
	compiled, err := packageCompiler.compile(ctx, pkg, sources, false, loader)
	if err != nil {
		return nil, err
	}
	diagnostics = append(diagnostics, compiled.diagnostics...)
	if !compiled.ok() || !exists {
		return diagnostics, nil
	}
	outcome, err := s.checker.check(ctx, sandbox, pkg, compiled, schemagen_dto.CompatibilityWarn)
	if err != nil {
		return nil, err
	}
	return append(diagnostics, outcome.diagnostics...), nil
}

// validateShared parses a shared schema and its imports without requiring a root record.
//
// Takes relativePath (string) which is the slash-separated shared file path.
// Takes content ([]byte) which is the text to check.
// Takes loader (*ImportLoader) which resolves the file's imports.
//
// Returns []schemagen_dto.Diagnostic which lists the parse findings.
// Returns error when the context is cancelled or Periwinkle panics.
func (s *Service) validateShared(
	ctx context.Context,
	relativePath string,
	content []byte,
	loader *ImportLoader,
) ([]schemagen_dto.Diagnostic, error) {
	source := schemaSource{content: content, source: schemagen_dto.Source{Path: relativePath, Version: 0}}
	_, diagnostics, _, err := s.compiler.parse(ctx, source, loader)
	return diagnostics, err
}

// validationTarget selects a schema's package and compiler, even for an unsaved file.
//
// Takes sandbox (safedisk.Sandbox) which confines reads to the schemas directory.
// Takes relativePath (string) which is the slash-separated schema path.
//
// Returns *schemagen_dto.Package which is nil when no valid package matches.
// Returns *compiler which checks the package.
// Returns []schemagen_dto.Diagnostic which lists layout problems of the package.
// Returns error when a directory or the options file cannot be read.
func (s *Service) validationTarget(
	ctx context.Context,
	sandbox safedisk.Sandbox,
	relativePath string,
) (*schemagen_dto.Package, *compiler, []schemagen_dto.Diagnostic, error) {
	pkg, diagnostics, err := s.locatePackageFor(ctx, sandbox, relativePath, true)
	if err != nil {
		return nil, nil, nil, err
	}
	if pkg == nil {
		return nil, s.compiler, diagnostics, nil
	}
	packageCompiler, _, err := s.compilerFor(ctx, sandbox, pkg.Directory)
	if err != nil {
		return nil, nil, nil, err
	}
	return pkg, packageCompiler, diagnostics, nil
}

// WithValidateImportOverlay checks for unsaved imports before reading from disk.
//
// Takes lookup (func(importPath string) ([]byte, bool)) which receives a path relative
// to the schemas directory and returns the file contents and true, or false to use disk.
//
// Returns ValidateOption which applies the overlay.
func WithValidateImportOverlay(lookup func(importPath string) ([]byte, bool)) ValidateOption {
	return func(config *validateConfig) {
		config.overlay = lookup
	}
}

// WithValidateImports reports direct and indirect imports loaded during validation.
//
// Validation skips the callback if the path is invalid, the text exceeds the size
// limit or the sandbox fails to open.
//
// Takes record (func(importPaths []string)) which receives the sorted paths relative
// to the schemas directory when the check ends.
//
// Returns ValidateOption which applies the callback.
func WithValidateImports(record func(importPaths []string)) ValidateOption {
	return func(config *validateConfig) {
		config.onImports = record
	}
}

// singleFilePackage builds a package for one schema file that is not on disk yet.
//
// Takes relativePath (string) which is the slash-separated schema path.
//
// Returns *schemagen_dto.Package which holds the file as its only source.
func singleFilePackage(relativePath string) *schemagen_dto.Package {
	directory := packageDirectoryFor(relativePath)
	version, isRevision := parseRevisionFilename(path.Base(relativePath))
	kind := schemagen_dto.PackageSingle
	if isRevision && path.Dir(relativePath) != rootDirectory {
		kind = schemagen_dto.PackageLineage
	} else {
		version = 0
	}
	return &schemagen_dto.Package{
		Directory:  directory,
		Name:       packageNameFor(directory),
		ImportPath: "",
		Sources:    []schemagen_dto.Source{{Path: relativePath, Version: version}},
		Kind:       kind,
	}
}
