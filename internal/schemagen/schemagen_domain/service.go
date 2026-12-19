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
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	// sandboxPurpose names the schemas sandbox in safedisk errors.
	sandboxPurpose = "schemas"

	// schemasFallbackLockFileName names the lock file inside the schemas directory, used
	// when the project root cannot hold the lock directory.
	schemasFallbackLockFileName = ".piko-schemas.lock"

	// snapshotHeaderAllowance reserves space for the snapshot header beyond the schema size
	// limit.
	snapshotHeaderAllowance = 4096
)

var (
	// log records schema generation events.
	log = logger_domain.GetLogger("piko/internal/schemagen/schemagen_domain")

	// ErrPathOutsideSchemas reports a path that is not inside the schemas directory.
	ErrPathOutsideSchemas = errors.New("path is not inside the schemas directory")

	// ErrNotSchemaFile reports a path that does not name a schema file.
	ErrNotSchemaFile = errors.New("path is not a schema file")

	// errLimitExceeded reports that a schema directory is over a configured limit.
	errLimitExceeded = errors.New("schema limit exceeded")
)

// Config describes where a project keeps its schemas and how to generate them.
type Config struct {
	// BaseDirectory is the project root.
	BaseDirectory string

	// SchemasDirectory selects an absolute path or a path relative to BaseDirectory and
	// defaults to "schemas".
	SchemasDirectory string

	// ModuleName supplies the Go module path for imports when known.
	ModuleName string

	// Clock paces waits for the schema lock and defaults to the system clock.
	Clock clock.Clock

	// Options holds the project's generation options and limits.
	Options schemagen_dto.Options

	// UseRecordedOptions restricts generation to packages with usable recorded options.
	UseRecordedOptions bool
}

// Service discovers schema packages and generates their Go code.
//
// With UseRecordedOptions, generation reads the package settings without changing the
// options file. Configured limits still apply.
//
// Concurrency: Goroutines may share a service. Unix and Windows serialise writers
// that share a lock file. Elsewhere, callers must serialise writes to the same package.
type Service struct {
	// factory creates the sandboxes that confine file access to the schemas directory.
	factory safedisk.Factory

	// optionsRecordErr holds any error encoding the configured options record.
	optionsRecordErr error

	// compiler runs Periwinkle for one package.
	compiler *compiler

	// checker compares packages with their snapshots.
	checker *compatibilityChecker

	// locker takes the cross-process write lock.
	locker *schemaLocker

	// importers records which packages import each shared file.
	importers *importerIndex

	// baseDirectory is the project root where the .piko lock directory lives.
	baseDirectory string

	// schemasRoot stores the resolved schema directory.
	schemasRoot string

	// moduleName is the Go module path, or empty.
	moduleName string

	// schemasImportPrefix is the slash-separated schemas directory used in import paths.
	schemasImportPrefix string

	// optionsRecord is the options file written next to each generated package.
	optionsRecord []byte

	// limits holds the resolved limits.
	limits schemagen_dto.Limits

	// useRecordedOptions is true when packages are generated with their recorded options.
	useRecordedOptions bool
}

// NewService creates a schema generation service.
//
// Takes factory (safedisk.Factory) which creates the sandbox for the schemas directory.
// Takes config (*Config) which names the directories and holds the options.
//
// Returns *Service which is ready to use.
func NewService(factory safedisk.Factory, config *Config) *Service {
	schemasDirectory := config.SchemasDirectory
	if schemasDirectory == "" {
		schemasDirectory = schemagen_dto.DefaultSchemasDirectory
	}
	schemasRoot := schemasDirectory
	if !filepath.IsAbs(schemasRoot) {
		schemasRoot = filepath.Join(config.BaseDirectory, schemasDirectory)
	}
	limits := config.Options.Limits.WithDefaults()
	optionsRecord, optionsRecordErr := encodeOptionsRecord(&config.Options)
	service := &Service{
		factory:             factory,
		optionsRecordErr:    optionsRecordErr,
		compiler:            nil,
		checker:             nil,
		locker:              &schemaLocker{clock: cmp.Or(config.Clock, clock.RealClock()), timeout: limits.LockTimeout},
		importers:           newImporterIndex(),
		baseDirectory:       config.BaseDirectory,
		schemasRoot:         schemasRoot,
		moduleName:          config.ModuleName,
		schemasImportPrefix: resolveSchemasImportPrefix(config.BaseDirectory, schemasRoot),
		optionsRecord:       optionsRecord,
		limits:              limits,
		useRecordedOptions:  config.UseRecordedOptions,
	}
	service.compiler = newCompiler(service.displayPath, &config.Options, limits)
	service.checker = &compatibilityChecker{
		displayPath:      service.displayPath,
		limits:           limits,
		maxSnapshotBytes: maxSnapshotBytes(limits),
	}
	return service
}

// SchemasRoot returns the configured schema directory resolved against the project root.
//
// Returns string which is the directory that holds the project's schemas.
func (s *Service) SchemasRoot() string {
	return s.schemasRoot
}

// Discover finds packages without reading schema contents or generating files.
//
// Returns *schemagen_dto.Report which lists packages and discovery problems, or an empty
// report if the schemas directory is absent.
// Returns error when a read fails or the walk is cancelled.
func (s *Service) Discover(ctx context.Context) (*schemagen_dto.Report, error) {
	sandbox, exists, err := s.openSandbox(safedisk.ModeReadOnly)
	if err != nil || !exists {
		return &schemagen_dto.Report{}, err
	}
	defer closeSandbox(ctx, sandbox)

	layout, complete, diagnostics, err := s.discoverAll(ctx, sandbox)
	if err != nil {
		return nil, err
	}
	report := &schemagen_dto.Report{Sources: nil, Packages: nil, Diagnostics: diagnostics}
	if !complete {
		return report, nil
	}
	report.Packages = make([]schemagen_dto.PackageResult, 0, len(layout.packages))
	for index := range layout.packages {
		report.Packages = append(report.Packages, newPackageResult(layout.packages[index]))
	}
	return report, nil
}

// GenerateAll generates packages and prunes obsolete Go files.
//
// The write lock covers discovery through the last write. Incomplete discovery
// prevents all package writes. A schema error appears in the report and leaves other
// packages free to generate.
//
// Takes mode (schemagen_dto.CompatibilityMode) which controls breaking changes.
//
// Returns *schemagen_dto.Report which lists results and diagnostics, or an empty report
// if the schemas directory is absent.
// Returns error which wraps errSchemaLockTimeout on timeout or reports cancellation,
// invalid options, a file system failure or a recovered compiler panic.
func (s *Service) GenerateAll(ctx context.Context, mode schemagen_dto.CompatibilityMode) (*schemagen_dto.Report, error) {
	ctx, l := logger_domain.From(ctx, log)

	sandbox, exists, err := s.openWritableSandbox()
	if err != nil || !exists {
		return &schemagen_dto.Report{}, err
	}
	defer closeSandbox(ctx, sandbox)

	lock, err := s.acquireWriteLock(ctx, sandbox)
	if err != nil {
		return nil, err
	}
	defer releaseSchemaLock(ctx, lock)

	layout, complete, diagnostics, err := s.discoverAll(ctx, sandbox)
	if err != nil {
		return nil, err
	}
	report := &schemagen_dto.Report{Sources: nil, Packages: nil, Diagnostics: diagnostics}
	if !complete || (len(layout.packages) == 0 && len(layout.orphanDirectories) == 0) {
		return report, nil
	}

	report.Packages, err = s.generateLayout(ctx, sandbox, layout, mode)
	if err != nil {
		return nil, err
	}
	s.importers.replace(report.Packages)

	l.Internal(ctx, "Schema generation finished",
		logger_domain.Int("packages", report.GeneratedCount()),
		logger_domain.Int("changed", len(report.ChangedPackages())),
		logger_domain.String("mode", mode.String()))
	return report, nil
}

// RegeneratePackage updates the package affected by a schema change.
//
// Removing the last schema prunes generated files. When recorded options are required,
// generation skips packages without usable settings and reports OptionsMissing.
//
// Changes to a shared file regenerate its known importers. Until a full run records
// the imports, a shared file change regenerates all packages.
//
// Takes schemaPath (string) which is the changed schema file, absolute or relative to the
// working directory.
// Takes mode (schemagen_dto.CompatibilityMode) which controls breaking changes.
//
// Returns *schemagen_dto.Report which lists affected packages and diagnostics, or an
// empty report if the schemas directory is absent.
// Returns error which wraps ErrPathOutsideSchemas, ErrNotSchemaFile or
// errSchemaLockTimeout, or reports cancellation, invalid options, a file system failure
// or a recovered compiler panic.
func (s *Service) RegeneratePackage(
	ctx context.Context,
	schemaPath string,
	mode schemagen_dto.CompatibilityMode,
) (*schemagen_dto.Report, error) {
	relativePath, shared, err := s.relativeSchemaPath(schemaPath)
	if err != nil {
		return nil, err
	}
	sandbox, exists, err := s.openWritableSandbox()
	if err != nil || !exists {
		return &schemagen_dto.Report{}, err
	}
	defer closeSandbox(ctx, sandbox)

	lock, err := s.acquireWriteLock(ctx, sandbox)
	if err != nil {
		return nil, err
	}
	defer releaseSchemaLock(ctx, lock)

	if shared {
		return s.regenerateImporters(ctx, sandbox, relativePath, mode)
	}
	pkg, diagnostics, err := s.locatePackage(ctx, sandbox, relativePath)
	if err != nil {
		return nil, err
	}
	report := &schemagen_dto.Report{Sources: nil, Packages: nil, Diagnostics: diagnostics}
	if schemagen_dto.HasErrors(diagnostics) {
		return report, nil
	}
	if pkg != nil && !s.useRecordedOptions && s.optionsRecordErr != nil {
		return nil, fmt.Errorf("encoding the schema options record: %w", s.optionsRecordErr)
	}

	var result schemagen_dto.PackageResult
	if pkg == nil {
		result, err = s.removePackage(ctx, sandbox, packageDirectoryFor(relativePath))
	} else {
		result, err = s.generatePackage(ctx, sandbox, new(s.limits.MaxTotalSchemaBytes), pkg, mode)
	}
	report.Packages = []schemagen_dto.PackageResult{result}
	s.importers.update(report.Packages)
	return report, err
}

// regenerateImporters regenerates the packages that import a shared file while the caller
// holds the write lock.
//
// Takes sandbox (safedisk.Sandbox) which confines access to the schemas directory.
// Takes sharedPath (string) which is the slash-separated shared file path.
// Takes mode (schemagen_dto.CompatibilityMode) which controls breaking changes.
//
// Returns *schemagen_dto.Report which holds the regenerated packages.
// Returns error when the context is cancelled, options are invalid, file access fails
// or the compiler panics.
func (s *Service) regenerateImporters(
	ctx context.Context,
	sandbox safedisk.Sandbox,
	sharedPath string,
	mode schemagen_dto.CompatibilityMode,
) (*schemagen_dto.Report, error) {
	layout, complete, diagnostics, err := s.discoverAll(ctx, sandbox)
	if err != nil {
		return nil, err
	}
	report := &schemagen_dto.Report{Sources: nil, Packages: nil, Diagnostics: diagnostics}
	if !complete {
		return report, nil
	}
	if importers, known := s.importers.packagesImporting(sharedPath); known {
		layout.packages = slices.DeleteFunc(layout.packages, func(pkg schemagen_dto.Package) bool {
			_, imports := importers[pkg.Directory]
			return !imports
		})
		layout.orphanDirectories = nil
	}
	report.Packages, err = s.generateLayout(ctx, sandbox, layout, mode)
	if err != nil {
		return nil, err
	}
	s.importers.update(report.Packages)
	return report, nil
}

// importLoader builds the import loader for one package, charging the run's budget.
//
// Takes sandbox (safedisk.Sandbox) which confines reads, or is nil when the schemas
// directory does not exist.
// Takes remainingBytes (*int64) which counts how many more bytes the run can read from
// disk.
// Takes options (...ImportLoaderOption) which add settings such as an overlay.
//
// Returns *ImportLoader which reads imports within the service's limits.
func (s *Service) importLoader(sandbox safedisk.Sandbox, remainingBytes *int64, options ...ImportLoaderOption) *ImportLoader {
	return NewImportLoader(sandbox, slices.Concat([]ImportLoaderOption{
		WithImportMaxFileBytes(s.limits.MaxSchemaBytes),
		WithImportByteBudget(remainingBytes),
	}, options)...)
}

// generateLayout generates every package of a layout and prunes its orphan directories
// while the caller holds the write lock.
//
// Takes sandbox (safedisk.Sandbox) which confines writes to the schemas directory.
// Takes layout (layoutResult) which holds the packages and orphan directories.
// Takes mode (schemagen_dto.CompatibilityMode) which controls breaking changes.
//
// Returns []schemagen_dto.PackageResult which holds one result per package and one per
// orphan directory that had files removed.
// Returns error when the context is cancelled, options are invalid, file access fails
// or the compiler panics.
func (s *Service) generateLayout(
	ctx context.Context,
	sandbox safedisk.Sandbox,
	layout layoutResult,
	mode schemagen_dto.CompatibilityMode,
) ([]schemagen_dto.PackageResult, error) {
	if len(layout.packages) > 0 && !s.useRecordedOptions && s.optionsRecordErr != nil {
		return nil, fmt.Errorf("encoding the schema options record: %w", s.optionsRecordErr)
	}

	remainingBytes := new(s.limits.MaxTotalSchemaBytes)
	results := make([]schemagen_dto.PackageResult, 0, len(layout.packages)+len(layout.orphanDirectories))
	for index := range layout.packages {
		if err := context.Cause(ctx); err != nil {
			return nil, err
		}
		result, err := s.generatePackage(ctx, sandbox, remainingBytes, &layout.packages[index], mode)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	for _, directory := range layout.orphanDirectories {
		result, err := s.removePackage(ctx, sandbox, directory)
		if err != nil {
			return nil, err
		}
		if result.Removed {
			results = append(results, result)
		}
	}
	return results, nil
}

// generatePackage checks a package and writes the files allowed by the compatibility
// mode.
//
// Takes sandbox (safedisk.Sandbox) which confines access to the schemas directory.
// Takes remainingBytes (*int64) which counts how many more bytes the run can read from
// disk.
// Takes pkg (*schemagen_dto.Package) which identifies the schema sources and output
// directory.
// Takes mode (schemagen_dto.CompatibilityMode) which controls breaking changes.
//
// Returns schemagen_dto.PackageResult which holds the findings and written files.
// Returns error when the context is cancelled, file access fails or the compiler panics.
func (s *Service) generatePackage(
	ctx context.Context,
	sandbox safedisk.Sandbox,
	remainingBytes *int64,
	pkg *schemagen_dto.Package,
	mode schemagen_dto.CompatibilityMode,
) (schemagen_dto.PackageResult, error) {
	result := newPackageResult(*pkg)
	packageCompiler, recorded, err := s.compilerFor(ctx, sandbox, pkg.Directory)
	if err != nil {
		return result, err
	}
	if !recorded {
		result.OptionsMissing = true
		return result, nil
	}
	sources, readDiagnostics, err := s.readSources(sandbox, remainingBytes, pkg, "", nil)
	if err != nil {
		return result, err
	}
	if len(readDiagnostics) > 0 {
		result.Diagnostics = readDiagnostics
		return result, nil
	}

	compiled, err := packageCompiler.compile(ctx, pkg, sources, true, s.importLoader(sandbox, remainingBytes))
	if err != nil {
		return result, err
	}
	result.Diagnostics = compiled.diagnostics
	result.Imports = compiled.imports.paths()
	if !compiled.ok() {
		attachSources(&result, sources, compiled.imports, s.displayPath)
		return result, nil
	}

	outcome, err := s.checker.check(ctx, sandbox, pkg, compiled, mode)
	if err != nil {
		return result, err
	}
	result.Diagnostics = append(result.Diagnostics, outcome.diagnostics...)
	result.Breaking = outcome.breaking
	attachSources(&result, sources, compiled.imports, s.displayPath)
	if (outcome.breaking || outcome.snapshotUnreadable) && mode == schemagen_dto.CompatibilityEnforce {
		return result, nil
	}

	err = s.writePackage(ctx, sandbox, pkg, compiled, mode, &result)
	return result, err
}

// writePackage saves generated Go files before the options file and snapshot.
//
// Runs that use recorded options leave the options file untouched. Warn mode never
// writes a snapshot. A failure leaves earlier writes in place.
//
// Takes sandbox (safedisk.Sandbox) which confines writes to the schemas directory.
// Takes pkg (*schemagen_dto.Package) which identifies the schema sources and output
// directory.
// Takes compiled (*compiledPackage) which holds the generated files and newest schema.
// Takes mode (schemagen_dto.CompatibilityMode) which controls snapshot updates.
// Takes result (*schemagen_dto.PackageResult) which receives what was written.
//
// Returns error when a file cannot be written or the context is cancelled.
func (s *Service) writePackage(
	ctx context.Context,
	sandbox safedisk.Sandbox,
	pkg *schemagen_dto.Package,
	compiled *compiledPackage,
	mode schemagen_dto.CompatibilityMode,
	result *schemagen_dto.PackageResult,
) error {
	writer := &packageWriter{sandbox: sandbox, maxFileBytes: s.limits.MaxGeneratedFileBytes}
	var err error
	result.WrittenFiles, result.PrunedFiles, err = writer.writeGenerated(ctx, pkg.Directory, compiled.files)
	if err != nil {
		return err
	}
	result.Generated = true

	if !s.useRecordedOptions {
		result.OptionsRecorded, err = writer.writeIfChanged(path.Join(pkg.Directory, optionsFileName), s.optionsRecord)
		if err != nil {
			return err
		}
	}
	if mode == schemagen_dto.CompatibilityWarn {
		return nil
	}
	result.SnapshotAdvanced, err = writer.writeIfChanged(path.Join(pkg.Directory, snapshotFileName), encodeSnapshot(compiled.latestSource, compiled.imports.contents()))
	return err
}

// removePackage prunes generated Go files for a package with no remaining schemas.
//
// The snapshot stays in place to check any restored schema. The options file is removed
// unless the service uses recorded options. Only Go files appear in PrunedFiles.
//
// Takes sandbox (safedisk.Sandbox) which confines access to the schemas directory.
// Takes directory (string) which is the slash-separated package directory.
//
// Returns schemagen_dto.PackageResult which lists the pruned Go files and is marked
// Removed when anything was removed.
// Returns error when the directory cannot be read or a file cannot be removed.
func (s *Service) removePackage(
	ctx context.Context,
	sandbox safedisk.Sandbox,
	directory string,
) (schemagen_dto.PackageResult, error) {
	pkg := schemagen_dto.Package{
		Directory:  directory,
		Name:       packageNameFor(directory),
		ImportPath: s.planner().importPathFor(directory),
		Sources:    nil,
		Kind:       schemagen_dto.PackageSingle,
	}
	result := newPackageResult(pkg)
	writer := &packageWriter{sandbox: sandbox, maxFileBytes: s.limits.MaxGeneratedFileBytes}
	pruned, err := writer.pruneGenerated(ctx, directory, nil)
	result.PrunedFiles = pruned
	if err != nil {
		return result, err
	}
	optionsRemoved := false
	if !s.useRecordedOptions {
		optionsRemoved, err = removeOptionsRecord(sandbox, directory)
		if err != nil {
			return result, err
		}
	}
	result.Removed = len(pruned) > 0 || optionsRemoved
	return result, nil
}

// readSources reads package schemas within the shared byte budget.
//
// Each read is capped by the smaller of the file limit and the bytes left in the run, so
// no file is read once the budget is spent. The override shares the supplied bytes and
// does not count against the disk read budget.
//
// Takes sandbox (safedisk.Sandbox) which confines reads, or is nil when the schemas
// directory does not exist yet.
// Takes remainingBytes (*int64) which counts how many more bytes the run can read from
// disk.
// Takes pkg (*schemagen_dto.Package) which lists the files.
// Takes overridePath (string) which names a file whose text is given, or is empty.
// Takes overrideContent ([]byte) which is the text of overridePath.
//
// Returns []schemaSource which holds the text of each file in source order.
// Returns []schemagen_dto.Diagnostic which reports files over a limit.
// Returns error when a file cannot be read.
func (s *Service) readSources(
	sandbox safedisk.Sandbox,
	remainingBytes *int64,
	pkg *schemagen_dto.Package,
	overridePath string,
	overrideContent []byte,
) ([]schemaSource, []schemagen_dto.Diagnostic, error) {
	sources := make([]schemaSource, 0, len(pkg.Sources))
	var diagnostics []schemagen_dto.Diagnostic
	for _, source := range pkg.Sources {
		if source.Path == overridePath && overridePath != "" {
			sources = append(sources, schemaSource{content: overrideContent, source: source})
			continue
		}
		if sandbox == nil {
			return nil, nil, fmt.Errorf("reading schema %q: %w", source.Path, fs.ErrNotExist)
		}
		limit := min(int64(s.limits.MaxSchemaBytes), *remainingBytes)
		if limit <= 0 {
			diagnostics = append(diagnostics, s.totalBudgetDiagnostic(source.Path))
			continue
		}
		content, size, err := sandbox.ReadFileLimit(source.Path, limit)
		if errors.Is(err, safedisk.ErrFileExceedsLimit) {
			diagnostics = append(diagnostics, s.readLimitDiagnostic(source.Path, size, limit))
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("reading schema %q: %w", source.Path, err)
		}
		*remainingBytes -= int64(len(content))
		sources = append(sources, schemaSource{content: content, source: source})
	}
	return sources, diagnostics, nil
}

// discoverAll walks the schemas directory and plans its packages.
//
// Takes sandbox (safedisk.Sandbox) which confines reads to the schemas directory.
//
// Returns layoutResult which holds the packages and orphan directories.
// Returns bool which is false when a limit stopped discovery, so nothing may be generated
// or pruned.
// Returns []schemagen_dto.Diagnostic which lists the walk and layout problems.
// Returns error when the directory cannot be read or the context is cancelled.
func (s *Service) discoverAll(ctx context.Context, sandbox safedisk.Sandbox) (layoutResult, bool, []schemagen_dto.Diagnostic, error) {
	walker := &discoveryWalker{
		sandbox:     sandbox,
		displayPath: s.displayPath,
		result:      nil,
		limits:      s.limits,
		entries:     0,
		schemaFiles: 0,
	}
	discovered, err := walker.walk(ctx)
	if err != nil {
		return layoutResult{}, false, nil, err
	}
	if !discovered.complete {
		return layoutResult{}, false, discovered.diagnostics, nil
	}
	layout := s.planner().plan(discovered.listings)
	diagnostics := slices.Concat(discovered.diagnostics, layout.diagnostics)
	if len(layout.packages) > s.limits.MaxPackages {
		diagnostics = append(diagnostics, s.errorDiagnostic(rootDirectory, schemagen_dto.CodeLimitExceeded, fmt.Sprintf(
			"the schemas directory defines %d packages, more than the limit of %d", len(layout.packages), s.limits.MaxPackages)))
		return layoutResult{}, false, diagnostics, nil
	}
	return layout, true, diagnostics, nil
}

// locatePackage finds the package containing a schema without scanning unrelated
// directories.
//
// Takes sandbox (safedisk.Sandbox) which confines reads to the schemas directory.
// Takes relativePath (string) which is the slash-separated schema path.
//
// Returns *schemagen_dto.Package which is the package, or nil when the file and its
// package no longer exist.
// Returns []schemagen_dto.Diagnostic which lists layout problems of the package.
// Returns error when a directory cannot be read.
func (s *Service) locatePackage(
	ctx context.Context,
	sandbox safedisk.Sandbox,
	relativePath string,
) (*schemagen_dto.Package, []schemagen_dto.Diagnostic, error) {
	return s.locatePackageFor(ctx, sandbox, relativePath, false)
}

// locatePackageFor finds the package containing a schema, optionally including an unsaved
// in-memory schema alongside sibling revisions on disk.
//
// Takes sandbox (safedisk.Sandbox) which confines reads to the schemas directory.
// Takes relativePath (string) which is the slash-separated schema path.
// Takes includeUnsaved (bool) which adds relativePath to its directory listing when it is
// not yet on disk.
//
// Returns *schemagen_dto.Package which is the package, or nil when no valid package
// matches.
// Returns []schemagen_dto.Diagnostic which lists invalid files, layout problems of the
// package, or a directory with more entries than the limit.
// Returns error when a directory cannot be read.
func (s *Service) locatePackageFor(
	ctx context.Context,
	sandbox safedisk.Sandbox,
	relativePath string,
	includeUnsaved bool,
) (*schemagen_dto.Package, []schemagen_dto.Diagnostic, error) {
	directory := path.Dir(relativePath)
	packageDirectory := packageDirectoryFor(relativePath)
	directories := []string{directory}
	switch {
	case directory == rootDirectory:
		directories = append(directories, packageDirectory)
	case !strings.Contains(directory, "/"):
		directories = append(directories, rootDirectory)
	}
	listings, err := listDirectories(ctx, sandbox, directories, s.limits.MaxDirectoryEntries)
	if errors.Is(err, errLimitExceeded) {
		return nil, []schemagen_dto.Diagnostic{s.errorDiagnostic(packageDirectory, schemagen_dto.CodeLimitExceeded, err.Error())}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if includeUnsaved {
		includeVirtualSchema(listings, relativePath)
	}
	diagnostics := s.invalidFileDiagnostics(listings, relativePath, packageDirectory)
	layout := s.planner().plan(listings)
	for _, diagnostic := range layout.diagnostics {
		if s.diagnosticConcerns(diagnostic, relativePath, packageDirectory) {
			diagnostics = append(diagnostics, diagnostic)
		}
	}
	for index := range layout.packages {
		if layout.packages[index].Directory == packageDirectory {
			return &layout.packages[index], diagnostics, nil
		}
	}
	return nil, diagnostics, nil
}

// compilerFor returns the compiler to use for a package.
//
// A service that uses recorded options builds a compiler from the package's options file.
// An options file that cannot be used is logged and treated as missing.
//
// Takes sandbox (safedisk.Sandbox) which confines reads to the schemas directory.
// Takes directory (string) which is the slash-separated package directory.
//
// Returns *compiler which compiles the package, or is the service's own compiler when the
// package has no usable recorded options.
// Returns bool which is false when the service uses recorded options and the package has
// none that can be used.
// Returns error when the options file cannot be read.
func (s *Service) compilerFor(ctx context.Context, sandbox safedisk.Sandbox, directory string) (*compiler, bool, error) {
	if !s.useRecordedOptions {
		return s.compiler, true, nil
	}
	options, found, err := readOptionsRecord(sandbox, directory)
	if errors.Is(err, errOptionsRecordInvalid) {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "The recorded schema options cannot be used; run piko generate to rewrite them",
			logger_domain.String("directory", directory), logger_domain.Error(err))
		return s.compiler, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !found {
		return s.compiler, false, nil
	}
	return newCompiler(s.displayPath, &options, s.limits), true, nil
}

// planner prepares package layout rules for the service's module.
//
// Returns *layoutPlanner which uses the configured import prefix and revision limit.
func (s *Service) planner() *layoutPlanner {
	return &layoutPlanner{
		displayPath:         s.displayPath,
		moduleName:          s.moduleName,
		schemasImportPrefix: s.schemasImportPrefix,
		maxRevisions:        s.limits.MaxRevisions,
	}
}

// displayPath resolves a diagnostic path under the schema directory.
//
// Takes relativePath (string) which is slash-separated.
//
// Returns string which is the path used in diagnostics.
func (s *Service) displayPath(relativePath string) string {
	if relativePath == rootDirectory {
		return s.schemasRoot
	}
	return filepath.Join(s.schemasRoot, filepath.FromSlash(relativePath))
}

// resolveSchemasImportPrefix finds the schema import prefix within the project.
//
// Takes baseDirectory (string) which is the project root.
// Takes schemasRoot (string) which is the resolved schemas directory.
//
// Returns string which is the slash-separated prefix, or empty if schemasRoot cannot
// be resolved inside baseDirectory.
func resolveSchemasImportPrefix(baseDirectory, schemasRoot string) string {
	baseRoot, baseErr := filepath.Abs(baseDirectory)
	absSchemasRoot, schemasErr := filepath.Abs(schemasRoot)
	if baseErr != nil || schemasErr != nil {
		return ""
	}
	relative, err := filepath.Rel(baseRoot, absSchemasRoot)
	if err != nil || !filepath.IsLocal(relative) {
		return ""
	}
	return filepath.ToSlash(relative)
}

// includeVirtualSchema ensures an unsaved schema path appears in its directory listing so
// layout planning validates it alongside sibling revisions on disk.
//
// Takes listings (map[string]*directoryListing) which receives the virtual schema entry.
// Takes relativePath (string) which is the slash-separated schema path.
func includeVirtualSchema(listings map[string]*directoryListing, relativePath string) {
	directory := path.Dir(relativePath)
	name := path.Base(relativePath)
	listing, exists := listings[directory]
	if !exists {
		listing = &directoryListing{
			schemaFiles:          nil,
			invalidSchemaFiles:   nil,
			hasGeneratedOutput:   false,
			hasInvalidSchemaFile: false,
		}
		listings[directory] = listing
	}
	if slices.Contains(listing.schemaFiles, name) || slices.Contains(listing.invalidSchemaFiles, name) {
		return
	}
	listing.schemaFiles = append(listing.schemaFiles, name)
	slices.Sort(listing.schemaFiles)
}

// newPackageResult creates an empty result for a package.
//
// Takes pkg (schemagen_dto.Package) which identifies the package to report.
//
// Returns schemagen_dto.PackageResult which names the package.
func newPackageResult(pkg schemagen_dto.Package) schemagen_dto.PackageResult {
	return schemagen_dto.PackageResult{
		Sources:          nil,
		Package:          pkg,
		Diagnostics:      nil,
		WrittenFiles:     nil,
		PrunedFiles:      nil,
		Imports:          nil,
		Generated:        false,
		Breaking:         false,
		SnapshotAdvanced: false,
		OptionsRecorded:  false,
		OptionsMissing:   false,
		Removed:          false,
	}
}

// packageDirectoryFor returns the package directory of a schema file.
//
// A file at the top of the schemas directory generates into a directory named after it.
// Any other file generates into its own directory.
//
// Takes relativePath (string) which is the slash-separated schema path.
//
// Returns string which is the slash-separated package directory.
func packageDirectoryFor(relativePath string) string {
	directory := path.Dir(relativePath)
	if directory == rootDirectory {
		return strings.TrimSuffix(relativePath, schemagen_dto.SchemaFileExtension)
	}
	return directory
}
