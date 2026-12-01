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

package inspector_domain

import (
	"context"
	"fmt"
	goast "go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cespare/xxhash/v2"
	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/quickpackages"
	"piko.sh/piko/internal/workbudget"
)

const (
	// standardLoaderMode is the set of packages.Load mode flags used by the standard
	// fallback loader. This replicates what quickpackages provides internally but uses the
	// Go team's maintained loading pipeline.
	standardLoaderMode = packages.NeedName |
		packages.NeedTypes |
		packages.NeedSyntax |
		packages.NeedTypesInfo |
		packages.NeedImports |
		packages.NeedDeps |
		packages.NeedModule |
		packages.NeedFiles
)

const (
	// logFieldPackage is the structured-log field key for a package import path.
	logFieldPackage = "package"

	// logFieldError is the structured-log field key for an error message.
	logFieldError = "error"
)

// loadPackagesFromSource wraps the Go packages loader as a pure function that takes all
// configuration and source data as arguments. This is the core logic for the default
// builderPackageLoader implementation.
//
// Takes inspectorConfig (inspector_dto.Config) which specifies the package loading
// settings including module name and build options.
// Takes overlay (map[string][]byte) which provides in-memory file contents to use instead
// of reading from disk.
// Takes budget (*workbudget.Budget) which supplies type-check slots, or nil to keep the
// loader's GOMAXPROCS limit.
//
// Returns []*packages.Package which contains the loaded and validated packages.
// Returns error when packages cannot be loaded or contain errors.
func loadPackagesFromSource(
	ctx context.Context,
	inspectorConfig inspector_dto.Config,
	overlay map[string][]byte,
	budget *workbudget.Budget,
) ([]*packages.Package, error) {
	loaded, err := loadPackagesCounted(ctx, inspectorConfig, overlay, budget)
	return loaded.packages, err
}

// packageLoad is one load's admitted packages and the work it took.
type packageLoad struct {
	// packages holds the admitted root packages.
	packages []*packages.Package

	// stats counts the go list runs, export decodes and type-checks.
	stats quickpackages.LoadStats

	// fromSession records that a session reload produced the packages.
	fromSession bool
}

// loadPackagesCounted runs a full load and counts its work.
//
// Takes inspectorConfig (inspector_dto.Config) which specifies the package loading
// settings including module name and build options.
// Takes overlay (map[string][]byte) which provides in-memory file contents to use instead
// of reading from disk.
// Takes budget (*workbudget.Budget) which supplies type-check slots, or nil to keep the
// loader's GOMAXPROCS limit.
//
// Returns packageLoad which holds the admitted packages and counters.
// Returns error when packages cannot be loaded or contain errors.
func loadPackagesCounted(
	ctx context.Context,
	inspectorConfig inspector_dto.Config,
	overlay map[string][]byte,
	budget *workbudget.Budget,
) (packageLoad, error) {
	return loadPackagesScoped(ctx, inspectorConfig, overlay, budget, quickpackages.LoadScopeDirectImports)
}

// loadPackagesScoped runs a full load over the given dependency scope and counts its
// work.
//
// Takes inspectorConfig (inspector_dto.Config) which specifies the package loading
// settings including module name and build options.
// Takes overlay (map[string][]byte) which provides in-memory file contents to use instead
// of reading from disk.
// Takes budget (*workbudget.Budget) which supplies type-check slots, or nil to keep the
// loader's GOMAXPROCS limit.
// Takes scope (quickpackages.LoadScope) which selects the dependencies decoded. The
// standard loader always loads the full closure.
//
// Returns packageLoad which holds the admitted packages and counters.
// Returns error when packages cannot be loaded or contain errors.
func loadPackagesScoped(
	ctx context.Context,
	inspectorConfig inspector_dto.Config,
	overlay map[string][]byte,
	budget *workbudget.Budget,
	scope quickpackages.LoadScope,
) (packageLoad, error) {
	ctx, span, l := log.Span(ctx, "loadPackagesFromSource")
	defer span.End()

	packagesConfig := buildPackagesConfig(inspectorConfig, overlay)
	patterns := getLoadPatterns(inspectorConfig.ModuleName, overlay)

	l.Internal(ctx, "Calling packages.Load with final configuration...")
	BuilderPackageLoadCount.Add(ctx, 1)
	startTime := time.Now()

	var loadedPackages []*packages.Package
	var stats quickpackages.LoadStats
	var err error
	if inspectorConfig.UseStandardLoader {
		l.Internal(ctx, "Using standard packages.Load (fallback mode)")
		recorder := newParsedSourceRecorder()
		packagesConfig.ParseFile = recorder.parseFile
		loadedPackages, err = loadWithStandardLoader(ctx, packagesConfig, patterns)
		stats.GoListInvocations = 1
		stats.SourceHashes = recorder.hashes()
	} else {
		loadOptions := configLoadOptions(ctx, inspectorConfig, budget)
		loadOptions.Scope = scope
		loadedPackages, stats, err = quickpackages.LoadWithStats(ctx, packagesConfig, loadOptions, patterns...)
	}

	BuilderPackageLoadDuration.Record(ctx, float64(time.Since(startTime).Milliseconds()))

	if err != nil {
		l.Error(ctx, "packages.Load returned an immediate error", logger_domain.Error(err))
		BuilderPackageLoadErrorCount.Add(ctx, 1)
		return packageLoad{}, fmt.Errorf("loading packages: %w", err)
	}
	l.Internal(ctx, "packages.Load call completed.")

	admitted, err := admitLoadedPackages(ctx, loadedPackages, inspectorConfig.TolerateTypeErrors)
	if err != nil {
		return packageLoad{}, err
	}
	return packageLoad{packages: admitted, stats: stats, fromSession: false}, nil
}

// admitLoadedPackages fails a load on untolerated package errors and drops packages that
// could not be loaded.
//
// Takes loadedPackages ([]*packages.Package) which holds the loaded root packages.
// Takes tolerateTypeErrors (bool) which tolerates type and parse errors.
//
// Returns []*packages.Package which holds the valid root packages.
// Returns error when a package error is not tolerated.
func admitLoadedPackages(ctx context.Context, loadedPackages []*packages.Package, tolerateTypeErrors bool) ([]*packages.Package, error) {
	if err := aggregatePackageErrors(ctx, loadedPackages, tolerateTypeErrors); err != nil {
		BuilderPackageLoadErrorCount.Add(ctx, 1)
		return nil, fmt.Errorf("aggregating package errors: %w", err)
	}
	return filterValidPackages(ctx, loadedPackages), nil
}

// parsedSourceRecorder records the hash of every source file the standard loader parses,
// from the bytes it hands the parser.
//
// Safe for concurrent use.
type parsedSourceRecorder struct {
	// recorded maps file paths to content hashes, under mu.
	recorded map[string]uint64

	// mu guards recorded.
	mu sync.Mutex
}

// newParsedSourceRecorder creates an empty recorder.
//
// Returns *parsedSourceRecorder which records nothing yet.
func newParsedSourceRecorder() *parsedSourceRecorder {
	return &parsedSourceRecorder{recorded: make(map[string]uint64), mu: sync.Mutex{}}
}

// parseFile records a file's hash and parses it as the standard loader's default does.
//
// Takes fset (*token.FileSet) which receives the file.
// Takes filename (string) which is the file path.
// Takes src ([]byte) which is the content the loader read.
//
// Returns *goast.File which is the parsed file.
// Returns error when parsing fails.
//
// Concurrency: Safe for concurrent use.
func (r *parsedSourceRecorder) parseFile(fset *token.FileSet, filename string, src []byte) (*goast.File, error) {
	hash := xxhash.Sum64(src)
	r.mu.Lock()
	r.recorded[filename] = hash
	r.mu.Unlock()
	return parser.ParseFile(fset, filename, src, parser.AllErrors|parser.ParseComments)
}

// hashes returns a copy of the recorded hashes.
//
// Returns map[string]uint64 which maps file paths to content hashes.
//
// Concurrency: Safe for concurrent use.
func (r *parsedSourceRecorder) hashes() map[string]uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.recorded)
}

// loadWithStandardLoader uses golang.org/x/tools/go/packages.Load as a stable fallback.
//
// Takes cfg (*packages.Config) which holds the package loading configuration.
// Takes patterns ([]string) which lists the package patterns to load.
//
// Returns []*packages.Package which contains the loaded packages.
// Returns error when package loading fails.
func loadWithStandardLoader(ctx context.Context, cfg *packages.Config, patterns []string) ([]*packages.Package, error) {
	cfg.Context = ctx
	cfg.Mode = standardLoaderMode
	return packages.Load(cfg, patterns...)
}

// buildPackagesConfig creates the base settings for package loading. It is a pure helper
// function that takes all needed data as arguments.
//
// When using quickpackages, Mode/ParseFile/Fset are handled internally. When using the
// standard loader, loadWithStandardLoader sets the Mode.
//
// Takes inspectorConfig (inspector_dto.Config) which sets the base folder, build flags,
// and environment values for package loading.
// Takes overlay (map[string][]byte) which provides file contents held in memory that
// replace files on disk.
//
// Returns *packages.Config which holds loader settings and a shallow copy of overlay.
func buildPackagesConfig(inspectorConfig inspector_dto.Config, overlay map[string][]byte) *packages.Config {
	overlayCopy := make(map[string][]byte, len(overlay))
	maps.Copy(overlayCopy, overlay)

	packagesConfig := &packages.Config{
		Dir:        inspectorConfig.BaseDir,
		Env:        loaderEnvironment(inspectorConfig),
		BuildFlags: loaderBuildFlags(inspectorConfig.BuildFlags),
		Overlay:    overlayCopy,
	}

	return packagesConfig
}

// loaderEnvironment returns the environment the package loader runs the go command with.
//
// The toolchain probe runs with the same environment, so the type universe key models the
// toolchain the loader resolves.
//
// Takes inspectorConfig (inspector_dto.Config) which supplies the cache and platform
// overrides.
//
// Returns []string which is the process environment plus the overrides, the automatic
// toolchain selection and the disabled workspace mode.
func loaderEnvironment(inspectorConfig inspector_dto.Config) []string {
	environment := os.Environ()
	if inspectorConfig.GOCACHE != "" {
		environment = append(environment, "GOCACHE="+inspectorConfig.GOCACHE)
	}
	if inspectorConfig.GOMODCACHE != "" {
		environment = append(environment, "GOMODCACHE="+inspectorConfig.GOMODCACHE)
	}
	if inspectorConfig.GOOS != "" {
		environment = append(environment, "GOOS="+inspectorConfig.GOOS)
	}
	if inspectorConfig.GOARCH != "" {
		environment = append(environment, "GOARCH="+inspectorConfig.GOARCH)
	}
	return append(environment, "GOTOOLCHAIN=auto", "GOWORK=off")
}

// getLoadPatterns returns the load patterns for packages.Load.
//
// When moduleName is set, returns the standard Go module pattern to load all packages.
// When moduleName is empty, returns the file paths from the overlay for projects without
// a go.mod file.
//
// Takes moduleName (string) which is the module name, or empty if there is none.
// Takes overlay (map[string][]byte) which holds the file contents to load.
//
// Returns []string which contains the patterns or file paths to load.
func getLoadPatterns(moduleName string, overlay map[string][]byte) []string {
	if moduleName != "" {
		return []string{"./..."}
	}

	filePaths := make([]string, 0, len(overlay))
	for path := range overlay {
		filePaths = append(filePaths, path)
	}
	return filePaths
}

// aggregatePackageErrors checks all loaded packages and gathers any errors into one
// combined error.
//
// Only errors from root (initial) packages are treated as fatal. For dependency packages,
// only ListError (missing modules, version conflicts) is aggregated. TypeError and
// ParseError from dependencies are skipped because quickpackages does not run the CGo
// preprocessor, so CGo dependency packages commonly have undefined-type errors that are
// harmless and will cascade to root packages if they genuinely matter.
//
// Takes loadedPackages ([]*packages.Package) which contains the root packages to check
// (including their transitive dependency graph).
// Takes tolerateTypeErrors (bool) which allows type-checking errors to be omitted from
// the aggregated failure.
//
// Returns error when one or more packages contain errors.
func aggregatePackageErrors(ctx context.Context, loadedPackages []*packages.Package, tolerateTypeErrors bool) error {
	ctx, l := logger_domain.From(ctx, log)
	var allErrors []string

	rootPaths := make(map[string]struct{}, len(loadedPackages))
	for _, pkg := range loadedPackages {
		rootPaths[pkg.PkgPath] = struct{}{}
	}

	packages.Visit(loadedPackages, nil, func(pkg *packages.Package) {
		if len(pkg.Errors) > 0 {
			l.Internal(ctx, "Found potential errors in loaded package", logger_domain.String(logFieldPackage, pkg.PkgPath), logger_domain.Int("error_count", len(pkg.Errors)))
		}
		_, isRoot := rootPaths[pkg.PkgPath]
		for _, err := range pkg.Errors {
			if fatal := reportPackageError(ctx, pkg.PkgPath, err, isRoot, tolerateTypeErrors); fatal {
				allErrors = append(allErrors, err.Error())
			}
		}
	})

	if len(allErrors) > 0 {
		l.Error(ctx, "Found one or more errors across all loaded packages.", logger_domain.Int("total_errors", len(allErrors)))
		return fmt.Errorf("errors found during package loading: %s", strings.Join(allErrors, "; "))
	}

	l.Internal(ctx, "No errors found in any loaded packages.")
	return nil
}

// reportPackageError logs a single package-load error and reports whether it is fatal.
//
// Benign errors and non-root non-list errors are always skipped; type and parse errors
// are skipped when best-effort introspection is enabled; only list errors and untolerated
// root errors abort.
//
// Takes pkgPath (string) which is the package the error came from.
// Takes err (packages.Error) which is the error under consideration.
// Takes isRoot (bool) which is true when pkgPath is a root package.
// Takes tolerateTypeErrors (bool) which enables best-effort introspection.
//
// Returns bool which is true when the error must abort package loading.
func reportPackageError(ctx context.Context, pkgPath string, err packages.Error, isRoot, tolerateTypeErrors bool) bool {
	_, l := logger_domain.From(ctx, log)
	message := err.Error()
	if isIgnorablePackageError(message) {
		l.Internal(ctx, "Ignoring benign package error",
			logger_domain.String(logFieldPackage, pkgPath),
			logger_domain.String(logFieldError, message))
		return false
	}

	if !isRoot && err.Kind != packages.ListError {
		l.Internal(ctx, "Skipping non-root package error",
			logger_domain.String(logFieldPackage, pkgPath),
			logger_domain.String(logFieldError, message),
			logger_domain.String("kind", errorKindName(err.Kind)))
		return false
	}

	if tolerateTypeErrors && err.Kind != packages.ListError {
		l.Warn(ctx, "Tolerating package error in best-effort introspection; generation continues on partial type information",
			logger_domain.String(logFieldPackage, pkgPath),
			logger_domain.String(logFieldError, message),
			logger_domain.String("kind", errorKindName(err.Kind)))
		return false
	}

	l.Warn(ctx, "Package error detail", logger_domain.String(logFieldPackage, pkgPath), logger_domain.String(logFieldError, message))
	return true
}

// errorKindName returns a human-readable name for a packages.ErrorKind value.
//
// Takes kind (packages.ErrorKind) which is the error kind to name.
//
// Returns string which is the human-readable name of the error kind.
func errorKindName(kind packages.ErrorKind) string {
	switch kind {
	case packages.ListError:
		return "ListError"
	case packages.ParseError:
		return "ParseError"
	case packages.TypeError:
		return "TypeError"
	default:
		return "UnknownError"
	}
}

// filterValidPackages removes packages that could not be loaded properly from the result
// set. This handles cases where packages.Load returns package objects with empty names
// due to build constraints excluding all files or directories having no Go files.
//
// Takes pkgs ([]*packages.Package) which is the loaded package list.
//
// Returns []*packages.Package with invalid packages removed.
func filterValidPackages(ctx context.Context, pkgs []*packages.Package) []*packages.Package {
	ctx, l := logger_domain.From(ctx, log)
	valid := make([]*packages.Package, 0, len(pkgs))
	for _, pkg := range pkgs {
		if pkg.Name == "" {
			l.Internal(ctx, "Filtering out package with empty name",
				logger_domain.String(logFieldPackage, pkg.PkgPath))
			continue
		}
		valid = append(valid, pkg)
	}
	return valid
}

// isIgnorablePackageError checks whether an error message is a harmless package loading
// error that can be safely ignored.
//
// Ignored errors include:
//   - "and not used": benign in virtual Go files where imports may be added for type
//     resolution. Matches both "imported and not used" and "imported as X and not used"
//     formats.
//   - "no Go files in": a directory was included as a pattern but contains no Go source
//     files. This occurs when the project root or a scaffold directory has no compilable
//     files.
//   - "build constraints exclude all Go files in": a directory has Go files but all are
//     excluded by build tags. Common in test fixtures and scaffold directories.
//
// Takes message (string) which is the error message to check.
//
// Returns bool which is true if the error can be safely ignored.
func isIgnorablePackageError(message string) bool {
	if strings.Contains(message, "and not used") {
		return true
	}
	if strings.Contains(message, "no Go files in") {
		return true
	}
	if strings.Contains(message, "build constraints exclude all Go files in") {
		return true
	}

	if strings.Contains(message, "undefined: _C") || strings.Contains(message, "undefined: _Ctype") {
		return true
	}
	return false
}

// loaderBuildFlags disables VCS stamping unless the caller sets a buildvcs flag.
//
// Type analysis works without VCS metadata, even when git cannot read the repository.
//
// Takes flags ([]string) which are the configured build flags.
//
// Returns []string which holds the original flags when buildvcs is set, or a copy with
// VCS stamping disabled.
func loaderBuildFlags(flags []string) []string {
	for _, flag := range flags {
		if strings.HasPrefix(flag, "-buildvcs") || strings.HasPrefix(flag, "--buildvcs") {
			return flags
		}
	}
	return append(slices.Clone(flags), "-buildvcs=false")
}
