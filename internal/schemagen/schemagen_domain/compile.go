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
	"fmt"
	"path"
	"strings"

	"piko.sh/periwinkle"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// periwinkleComponent prefixes the operation name in panic reports.
	periwinkleComponent = "periwinkle."

	// periwinkleCodeImportPath is the Periwinkle code for an import that cannot be resolved.
	// With no import loader configured, every import declaration reports it.
	periwinkleCodeImportPath = "P071"

	// importInRevisionMessage explains why an import in a lineage revision was rejected and
	// what to do instead.
	importInRevisionMessage = "lineage revisions cannot import other schemas, because a published revision must " +
		"never change through an edit to a shared file; copy the declarations of %s into this revision"
)

var (
	// errNoSchemaSources reports an attempt to compile a package with no schema files.
	errNoSchemaSources = errors.New("schema package has no sources")

	// errPeriwinklePanic reports a recovered panic from the Periwinkle compiler.
	errPeriwinklePanic = errors.New("periwinkle compiler panicked")
)

// schemaSource pairs a schema file with its text.
type schemaSource struct {
	// content holds the schema text.
	content []byte

	// source names the file and its revision.
	source schemagen_dto.Source
}

// compiledPackage holds checked schemas and any generated Go files.
type compiledPackage struct {
	// latest holds the newest parsed schema.
	latest *periwinkle.Schema

	// revisions maps each revision number to its parsed schema.
	revisions map[uint32]*periwinkle.Schema

	// latestSource is the newest schema file and its text.
	latestSource schemaSource

	// imports holds the files the newest schema imported, or is nil for none.
	imports *importedFiles

	// files holds the generated Go files.
	files []periwinkle.GeneratedFile

	// diagnostics lists the parse, vet and generation findings.
	diagnostics []schemagen_dto.Diagnostic
}

// ok reports whether the package compiled without errors.
//
// Returns bool which is true when no diagnostic is an error.
func (c *compiledPackage) ok() bool {
	return !schemagen_dto.HasErrors(c.diagnostics)
}

// schemaForSnapshot finds the current schema matching a snapshot revision.
//
// A single current schema matches any snapshot. For a lineage, a snapshot with revision
// zero selects the oldest revision.
//
// Takes pkg (*schemagen_dto.Package) which identifies the schema sources and output
// directory.
// Takes revision (uint32) which is the snapshot's revision number.
//
// Returns *periwinkle.Schema which is the schema to compare.
// Returns schemagen_dto.Source which names its file.
// Returns bool which is false when no revision matches.
func (c *compiledPackage) schemaForSnapshot(pkg *schemagen_dto.Package, revision uint32) (*periwinkle.Schema, schemagen_dto.Source, bool) {
	if pkg.Kind == schemagen_dto.PackageSingle {
		return c.latest, c.latestSource.source, true
	}
	if revision == 0 {
		oldest := pkg.Sources[0]
		return c.revisions[oldest.Version], oldest, true
	}
	for _, source := range pkg.Sources {
		if source.Version == revision {
			return c.revisions[revision], source, true
		}
	}
	return nil, schemagen_dto.Source{}, false
}

// compiler runs the Periwinkle parser, vetter and generator for one package.
type compiler struct {
	// displayPath turns a path inside the schemas directory into a diagnostic path.
	displayPath func(relativePath string) string

	// generateOptions holds the settings shared across packages.
	generateOptions []periwinkle.GenerateOption

	// limits bounds parsing and imports.
	limits schemagen_dto.Limits

	// emitDigest requests digest helpers and their generation checks.
	emitDigest bool
}

// newCompiler builds a compiler for the given project options.
//
// Takes displayPath (func(relativePath string) string) which formats diagnostic paths.
// Takes options (*schemagen_dto.Options) which selects the generated APIs.
// Takes limits (schemagen_dto.Limits) which bound parsing and generation.
//
// Returns *compiler which is ready to compile packages.
func newCompiler(displayPath func(relativePath string) string, options *schemagen_dto.Options, limits schemagen_dto.Limits) *compiler {
	return &compiler{
		displayPath:     displayPath,
		limits:          limits,
		generateOptions: buildGenerateOptions(options, limits),
		emitDigest:      options.EmitDigest != nil && *options.EmitDigest,
	}
}

// compile parses and checks the package's schemas and optionally generates Go files.
//
// Schema errors appear in the package diagnostics. Lineage revisions cannot import
// other schemas, even when a loader is available.
//
// Takes pkg (*schemagen_dto.Package) which is the package to compile.
// Takes sources ([]schemaSource) which supplies the schema text in revision order.
// Takes generate (bool) which asks for Go files as well as checks.
// Takes loader (*ImportLoader) which resolves single-schema imports, or nil to leave
// them unresolved.
//
// Returns *compiledPackage which holds the schemas, files and findings.
// Returns error when sources is empty, the context is cancelled or Periwinkle panics.
func (c *compiler) compile(
	ctx context.Context,
	pkg *schemagen_dto.Package,
	sources []schemaSource,
	generate bool,
	loader *ImportLoader,
) (*compiledPackage, error) {
	if len(sources) == 0 {
		return nil, errNoSchemaSources
	}
	compiled := &compiledPackage{
		latest:       nil,
		revisions:    make(map[uint32]*periwinkle.Schema, len(sources)),
		latestSource: sources[len(sources)-1],
		imports:      nil,
		files:        nil,
		diagnostics:  nil,
	}
	if pkg.Kind == schemagen_dto.PackageLineage {
		loader = nil
	} else if loader == nil {
		loader = NewImportLoader(nil, WithImportMaxFileBytes(c.limits.MaxSchemaBytes))
	}
	for index := range sources {
		parsed, diagnostics, imported, err := c.parse(ctx, sources[index], loader)
		if err != nil {
			return nil, err
		}
		compiled.diagnostics = append(compiled.diagnostics, diagnostics...)
		compiled.imports = imported
		if parsed != nil {
			compiled.revisions[sources[index].source.Version] = parsed
		}
	}
	if !compiled.ok() {
		return compiled, nil
	}
	compiled.latest = compiled.revisions[compiled.latestSource.source.Version]

	options := c.optionsFor(pkg)
	var err error
	if pkg.Kind == schemagen_dto.PackageLineage {
		err = c.compileLineage(ctx, pkg, sources, compiled, options, generate)
	} else {
		err = c.compileSingle(ctx, compiled, options, generate)
	}
	if err != nil {
		return nil, err
	}
	return compiled, nil
}

// compileSingle checks one schema and optionally generates Go files.
//
// Digest checks require generation even when the caller discards the Go files.
//
// Takes compiled (*compiledPackage) which holds the parsed schema and receives the
// findings and files.
// Takes options ([]periwinkle.GenerateOption) which configure generation.
// Takes generate (bool) which asks for Go files as well as checks.
//
// Returns error when the context is cancelled or Periwinkle panics.
func (c *compiler) compileSingle(
	ctx context.Context,
	compiled *compiledPackage,
	options []periwinkle.GenerateOption,
	generate bool,
) error {
	file := compiled.latestSource.source.Path
	if !generate && !c.emitDigest {
		vetted, err := callPeriwinkle(ctx, "VetContext", func() ([]periwinkle.Diagnostic, error) {
			return periwinkle.VetContext(ctx, compiled.latest)
		})
		if err != nil {
			return c.failure(ctx, compiled, file, schemagen_dto.CodeSchemaInvalid, err)
		}
		compiled.diagnostics = append(compiled.diagnostics, c.mapDiagnostics(file, vetted, compiled.imports)...)
		return nil
	}
	result, err := callPeriwinkle(ctx, "GenerateWithDiagnosticsContext", func() (periwinkle.GenerateResult, error) {
		return periwinkle.GenerateWithDiagnosticsContext(ctx, compiled.latest, options...)
	})
	if err != nil {
		return c.generationFailure(ctx, compiled, file, err)
	}
	compiled.diagnostics = append(compiled.diagnostics, c.mapDiagnostics(file, result.Diagnostics, compiled.imports)...)
	if generate {
		compiled.files = result.Files
	}
	return nil
}

// compileLineage checks a lineage and optionally generates Go files.
//
// Takes pkg (*schemagen_dto.Package) which is the lineage.
// Takes sources ([]schemaSource) which holds the revisions in ascending order.
// Takes compiled (*compiledPackage) which holds the parsed revisions and receives the
// findings and files.
// Takes options ([]periwinkle.GenerateOption) which configure generation.
// Takes generate (bool) which asks for Go files as well as checks.
//
// Returns error when the context is cancelled or Periwinkle panics.
func (c *compiler) compileLineage(
	ctx context.Context,
	pkg *schemagen_dto.Package,
	sources []schemaSource,
	compiled *compiledPackage,
	options []periwinkle.GenerateOption,
	generate bool,
) error {
	revisions := make([]periwinkle.LineageRevision, 0, len(sources))
	for index := range sources {
		version := sources[index].source.Version
		revisions = append(revisions, periwinkle.LineageRevision{Schema: compiled.revisions[version], Version: version})
	}
	lineage, err := callPeriwinkle(ctx, "NewLineage", func() (*periwinkle.Lineage, error) {
		return periwinkle.NewLineage(revisions, periwinkle.WithMaxRevisions(c.limits.MaxRevisions))
	})
	if err != nil {
		return c.failure(ctx, compiled, pkg.Directory, lineageErrorCode(err), err)
	}
	if !generate {
		vetted, vetErr := callPeriwinkle(ctx, "VetLineageContext", func() ([]periwinkle.Diagnostic, error) {
			return periwinkle.VetLineageContext(ctx, lineage, options...)
		})
		if vetErr != nil {
			return c.failure(ctx, compiled, pkg.Directory, schemagen_dto.CodeInvalidRevision, vetErr)
		}
		compiled.diagnostics = append(compiled.diagnostics, c.mapDiagnostics(pkg.Directory, vetted, nil)...)
		return nil
	}
	result, err := callPeriwinkle(ctx, "GenerateLineageWithDiagnosticsContext", func() (periwinkle.GenerateResult, error) {
		return periwinkle.GenerateLineageWithDiagnosticsContext(ctx, lineage, options...)
	})
	if err != nil {
		return c.generationFailure(ctx, compiled, pkg.Directory, err)
	}
	compiled.diagnostics = append(compiled.diagnostics, c.mapDiagnostics(pkg.Directory, result.Diagnostics, nil)...)
	compiled.files = result.Files
	return nil
}

// parse parses one schema file.
//
// Takes source (schemaSource) which is the file to parse.
// Takes loader (*ImportLoader) which resolves imports, or is nil for a lineage revision,
// whose imports are reported as not allowed.
//
// Returns *periwinkle.Schema which is the parsed schema, or nil when it has errors.
// Returns []schemagen_dto.Diagnostic which lists the parse findings.
// Returns *importedFiles which holds the files the schema imported, or nil for none.
// Returns error when the context is cancelled or Periwinkle panics.
func (c *compiler) parse(
	ctx context.Context,
	source schemaSource,
	loader *ImportLoader,
) (*periwinkle.Schema, []schemagen_dto.Diagnostic, *importedFiles, error) {
	display := c.displayPath(source.source.Path)
	var schemaLoader periwinkle.SchemaLoader
	if loader != nil {
		schemaLoader = loader
	}
	parsed, err := callPeriwinkle(ctx, "ParseNamedContext", func() (*periwinkle.Schema, error) {
		return periwinkle.ParseNamedContext(ctx, display, source.content, buildParseOptions(c.limits, c.limits.MaxSchemaBytes, schemaLoader)...)
	})
	var imported *importedFiles
	if loader != nil {
		imported = newImportedFiles(source.content, loader.Files())
	}
	if err == nil {
		return parsed, nil, imported, nil
	}
	if errors.Is(err, errPeriwinklePanic) {
		return nil, nil, nil, err
	}
	if cause := context.Cause(ctx); cause != nil {
		return nil, nil, nil, cause
	}
	if parseError, ok := errors.AsType[*periwinkle.ParseError](err); ok && len(parseError.Diagnostics) > 0 {
		mapped := c.mapDiagnostics(source.source.Path, parseError.Diagnostics, imported)
		if loader == nil {
			mapped = rejectImports(mapped)
		}
		return nil, mapped, imported, nil
	}
	return nil, []schemagen_dto.Diagnostic{c.errorDiagnostic(source.source.Path, schemaErrorCode(err), err.Error())}, imported, nil
}

// optionsFor builds the generation options of a package.
//
// Takes pkg (*schemagen_dto.Package) which supplies the package name.
//
// Returns []periwinkle.GenerateOption which holds the shared options and the package
// name.
func (c *compiler) optionsFor(pkg *schemagen_dto.Package) []periwinkle.GenerateOption {
	options := make([]periwinkle.GenerateOption, 0, len(c.generateOptions)+1)
	options = append(options, c.generateOptions...)
	return append(options, periwinkle.WithPackageOverride(pkg.Name))
}

// generationFailure records the compiler's diagnostics or a generation error.
//
// Takes compiled (*compiledPackage) which receives the findings.
// Takes relativePath (string) which is the file or directory the failure is about.
// Takes err (error) which is the generation error.
//
// Returns error when the context is cancelled or Periwinkle panics.
func (c *compiler) generationFailure(ctx context.Context, compiled *compiledPackage, relativePath string, err error) error {
	if vetError, ok := errors.AsType[*periwinkle.VetError](err); ok && len(vetError.Diagnostics) > 0 {
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		compiled.diagnostics = append(compiled.diagnostics, c.mapDiagnostics(relativePath, vetError.Diagnostics, compiled.imports)...)
		if !compiled.ok() {
			return nil
		}
	}
	return c.failure(ctx, compiled, relativePath, schemagen_dto.CodeGenerateFailed, err)
}

// failure records a compiler error as a diagnostic unless the run must stop.
//
// A recovered Periwinkle panic takes precedence over cancellation.
//
// Takes compiled (*compiledPackage) which receives the finding.
// Takes relativePath (string) which names the affected file or directory.
// Takes code (string) which identifies the diagnostic.
// Takes err (error) which is the compiler error.
//
// Returns error which reports the panic or cancellation, or nil for a recorded finding.
func (c *compiler) failure(ctx context.Context, compiled *compiledPackage, relativePath, code string, err error) error {
	if errors.Is(err, errPeriwinklePanic) {
		return err
	}
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	compiled.diagnostics = append(compiled.diagnostics, c.errorDiagnostic(relativePath, code, err.Error()))
	return nil
}

// mapDiagnostics converts Periwinkle findings into schema diagnostics.
//
// A finding inside an imported file names that file under the schemas directory and
// records the import declaration in the checked schema that reached it.
//
// Takes fallbackPath (string) which is used when a finding names no file.
// Takes findings ([]periwinkle.Diagnostic) which are the Periwinkle findings.
// Takes imported (*importedFiles) which holds the files the schema imported, or is nil.
//
// Returns []schemagen_dto.Diagnostic which keeps each finding's code, position and
// severity.
func (c *compiler) mapDiagnostics(
	fallbackPath string,
	findings []periwinkle.Diagnostic,
	imported *importedFiles,
) []schemagen_dto.Diagnostic {
	if len(findings) == 0 {
		return nil
	}
	mapped := make([]schemagen_dto.Diagnostic, 0, len(findings))
	for index := range findings {
		finding := &findings[index]
		file := finding.File
		origin, isImported := imported.origin(file)
		switch {
		case file == "":
			file = c.displayPath(fallbackPath)
		case isImported:
			file = c.displayPath(finding.File)
		}
		mapped = append(mapped, schemagen_dto.Diagnostic{
			Code:         finding.Code,
			Message:      finding.Message,
			File:         file,
			Line:         max(finding.Line, 0),
			Column:       max(finding.Column, 0),
			ImportLine:   origin.line,
			ImportColumn: origin.column,
			Severity:     mapSeverity(finding.Severity),
		})
	}
	return mapped
}

// errorDiagnostic builds an error diagnostic for a path inside the schemas directory.
//
// Takes relativePath (string) which is the file or directory the error is about.
// Takes code (string) which identifies the error.
// Takes message (string) which explains it.
//
// Returns schemagen_dto.Diagnostic which identifies the failing path and cause.
func (c *compiler) errorDiagnostic(relativePath, code, message string) schemagen_dto.Diagnostic {
	return schemagen_dto.Diagnostic{
		Code:         code,
		Message:      message,
		File:         c.displayPath(relativePath),
		Line:         0,
		Column:       0,
		ImportLine:   0,
		ImportColumn: 0,
		Severity:     schemagen_dto.SeverityError,
	}
}

// buildGenerateOptions converts project settings to Periwinkle generation options.
//
// Explicit settings override the schema's emit block. DecodeMode takes precedence
// over EmitDecode.
//
// Takes options (*schemagen_dto.Options) which are the project options.
// Takes limits (schemagen_dto.Limits) which hold the generated output budgets.
//
// Returns []periwinkle.GenerateOption which holds the options, without a package name.
func buildGenerateOptions(options *schemagen_dto.Options, limits schemagen_dto.Limits) []periwinkle.GenerateOption {
	generateOptions := []periwinkle.GenerateOption{
		periwinkle.WithMaxGeneratedFileBytes(limits.MaxGeneratedFileBytes),
		periwinkle.WithMaxGeneratedTotalBytes(limits.MaxGeneratedTotalBytes),
	}
	if options.Accessors != nil {
		generateOptions = append(generateOptions, periwinkle.WithAccessors(*options.Accessors))
	}
	for _, flag := range []struct {
		value *bool
		apply func(bool) periwinkle.GenerateOption
	}{
		{value: options.EmitJSONInspect, apply: periwinkle.WithEmitJSONInspect},
		{value: options.EmitEncoder, apply: periwinkle.WithEmitEncoder},
		{value: options.EmitBuilder, apply: periwinkle.WithEmitBuilder},
		{value: options.EmitViews, apply: periwinkle.WithEmitViews},
		{value: options.EmitDecode, apply: periwinkle.WithEmitDecode},
		{value: options.EmitPartialViews, apply: periwinkle.WithEmitPartialViews},
		{value: options.EmitTrustedView, apply: periwinkle.WithEmitTrustedView},
		{value: options.EmitVerifyOnEncode, apply: periwinkle.WithEmitVerifyOnEncode},
		{value: options.EmitSaltedIdentity, apply: periwinkle.WithEmitSaltedIdentity},
		{value: options.EmitTests, apply: periwinkle.WithEmitTests},
		{value: options.EmitDigest, apply: periwinkle.WithEmitDigest},
	} {
		if flag.value != nil {
			generateOptions = append(generateOptions, flag.apply(*flag.value))
		}
	}
	if options.DecodeMode != nil {
		generateOptions = append(generateOptions, periwinkle.WithDecodeMode(*options.DecodeMode))
	}
	return generateOptions
}

// buildParseOptions turns the limits into Periwinkle parse options.
//
// Takes limits (schemagen_dto.Limits) which hold the parse and import limits.
// Takes maxSchemaBytes (int) which caps the parsed schema text in bytes.
// Takes loader (periwinkle.SchemaLoader) which resolves imports, or is nil.
//
// Returns []periwinkle.ParseOption which holds the parse options.
func buildParseOptions(limits schemagen_dto.Limits, maxSchemaBytes int, loader periwinkle.SchemaLoader) []periwinkle.ParseOption {
	return []periwinkle.ParseOption{
		periwinkle.WithImportLoader(loader),
		periwinkle.WithMaxImportDepth(limits.MaxImportDepth),
		periwinkle.WithMaxImportedFiles(limits.MaxImportedFiles),
		periwinkle.WithMaxTotalSchemaBytes(limits.MaxSchemaBytesWithImports),
		periwinkle.WithMaxSchemaBytes(maxSchemaBytes),
		periwinkle.WithMaxTokens(limits.MaxTokens),
		periwinkle.WithMaxTypeDepth(limits.MaxTypeDepth),
		periwinkle.WithMaxDeclarations(limits.MaxDeclarations),
		periwinkle.WithMaxRoots(limits.MaxRoots),
		periwinkle.WithMaxFields(limits.MaxFields),
		periwinkle.WithMaxIdentifierBytes(limits.MaxIdentifierBytes),
		periwinkle.WithMaxDiagnostics(limits.MaxDiagnostics),
		periwinkle.WithMaxTypeExpansion(limits.MaxTypeExpansion),
		periwinkle.WithMaxGraphWalkSteps(limits.MaxGraphWalkSteps),
		periwinkle.WithMaxGraphPathDepth(limits.MaxGraphPathDepth),
	}
}

// callPeriwinkle converts a compiler panic into an error.
//
// The panic handler logs the stack trace once and keeps it out of the returned error.
//
// Takes operation (string) which names the Periwinkle function being called.
// Takes call (func() (T, error)) which executes the Periwinkle call.
//
// Returns result (T) which is the call result, or the zero value on panic.
// Returns err (error) which is the call error or wraps errPeriwinklePanic.
func callPeriwinkle[T any](ctx context.Context, operation string, call func() (T, error)) (result T, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			panicErr := goroutine.HandlePanicRecovery(ctx, periwinkleComponent+operation, recovered)
			err = fmt.Errorf("%w in %s: %v", errPeriwinklePanic, operation, panicErr.Value)
		}
	}()
	return call()
}

// mapSeverity converts a Periwinkle severity into a schema severity.
//
// Takes severity (periwinkle.Severity) which is the Periwinkle severity.
//
// Returns schemagen_dto.Severity which is a warning only for a Periwinkle warning.
func mapSeverity(severity periwinkle.Severity) schemagen_dto.Severity {
	if severity == periwinkle.SeverityWarning {
		return schemagen_dto.SeverityWarning
	}
	return schemagen_dto.SeverityError
}

// lineageErrorCode chooses the code for an error from building a lineage.
//
// Takes err (error) which is the error from periwinkle.NewLineage.
//
// Returns string which is CodeLimitExceeded for too many revisions and
// CodeInvalidRevision otherwise.
func lineageErrorCode(err error) string {
	if errors.Is(err, periwinkle.ErrTooManyRevisions) {
		return schemagen_dto.CodeLimitExceeded
	}
	return schemagen_dto.CodeInvalidRevision
}

// schemaErrorCode chooses the code for a parse error that carries no findings.
//
// Takes err (error) which is the parse error.
//
// Returns string which is CodeLimitExceeded for a size limit and CodeSchemaInvalid
// otherwise.
func schemaErrorCode(err error) string {
	if errors.Is(err, periwinkle.ErrSchemaLimit) {
		return schemagen_dto.CodeLimitExceeded
	}
	return schemagen_dto.CodeSchemaInvalid
}

// rejectImports rewrites unresolved imports as forbidden imports in a lineage revision.
//
// Takes diagnostics ([]schemagen_dto.Diagnostic) which are the parse findings, changed in
// place.
//
// Returns []schemagen_dto.Diagnostic which is the same slice.
func rejectImports(diagnostics []schemagen_dto.Diagnostic) []schemagen_dto.Diagnostic {
	for index := range diagnostics {
		finding := &diagnostics[index]
		if finding.Code != periwinkleCodeImportPath {
			continue
		}
		*finding = schemagen_dto.Diagnostic{
			Code:         schemagen_dto.CodeImportInRevision,
			Message:      fmt.Sprintf(importInRevisionMessage, importedName(finding.Message)),
			File:         finding.File,
			Line:         finding.Line,
			Column:       finding.Column,
			ImportLine:   0,
			ImportColumn: 0,
			Severity:     schemagen_dto.SeverityError,
		}
	}
	return diagnostics
}

// importedName finds the quoted import path in a Periwinkle import finding.
//
// Takes message (string) which is the finding's message.
//
// Returns string which is the quoted path, or "the imported file" when the message quotes
// none.
func importedName(message string) string {
	start := strings.Index(message, `"`)
	end := strings.LastIndex(message, `"`)
	if start < 0 || end <= start {
		return "the imported file"
	}
	return message[start : end+1]
}

// revisionLabel names a revision for messages.
//
// Takes source (schemagen_dto.Source) which is the revision file.
//
// Returns string which is "v<N> (<file>)" for a revision and the file name otherwise.
func revisionLabel(source schemagen_dto.Source) string {
	if source.Version == 0 {
		return path.Base(source.Path)
	}
	return fmt.Sprintf("v%d (%s)", source.Version, path.Base(source.Path))
}
