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

package quickpackages

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/tools/go/gcexportdata"
	"golang.org/x/tools/go/packages"
	"piko.sh/json"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/piko/wdk/goroutine"
	"piko.sh/safeconv"
	"piko.sh/safedisk"
)

const (
	// overlayFileMode is the permission mode for temporary overlay files.
	overlayFileMode = 0o600

	// initialExportBufferBytes is the starting capacity of a pooled export data buffer.
	initialExportBufferBytes = 256 * 1024

	// logKeyPackage is the structured logging key for package paths.
	logKeyPackage = "package"

	// logKeyError is the structured logging key for error messages.
	logKeyError = "error"

	// goListStderrLimitBytes bounds the go list diagnostics kept for an error message.
	goListStderrLimitBytes = 64 * 1024

	// goCommandStopGrace is the time a go command has to stop after an interrupt before it
	// is killed.
	goCommandStopGrace = 5 * time.Second
)

var (
	// errGoListTimedOut is the cause given to a go list run stopped by its timeout.
	errGoListTimedOut = errors.New("go list timed out")

	// errGoListOutputTooLarge reports a go list run whose output exceeded the limit.
	errGoListOutputTooLarge = errors.New("go list output exceeds the limit")
)

// parseFileFunc is the signature for ParseFile callbacks used during loading.
type parseFileFunc = func(*token.FileSet, string, []byte) (*ast.File, error)

// logLoadStats logs summary statistics after a successful load.
//
// Takes driverDuration (time.Duration) which is the time spent in go list.
// Takes refineDuration (time.Duration) which is the time spent parsing and type-checking.
// Takes packagesByPath (map[string]*loaderPkg) which contains all loaded packages.
func logLoadStats(ctx context.Context, driverDuration, refineDuration time.Duration, packagesByPath map[string]*loaderPkg) {
	_, l := logger_domain.From(ctx, log)
	exportCount := 0
	sourceCount := 0
	skippedCount := 0
	for _, loader := range packagesByPath {
		if loader.Types == nil {
			continue
		}
		switch {
		case loader.Syntax == nil && !loader.Types.Complete():
			skippedCount++
		case !loader.initial && loader.Syntax == nil:
			exportCount++
		default:
			sourceCount++
		}
	}

	l.Internal(ctx, "load complete",
		logger_domain.Duration("driver", driverDuration),
		logger_domain.Duration("refine", refineDuration),
		logger_domain.Duration("total", driverDuration+refineDuration),
		logger_domain.Int("packages", len(packagesByPath)),
		logger_domain.Int("export", exportCount),
		logger_domain.Int("source", sourceCount),
		logger_domain.Int("skipped", skippedCount),
	)
}

// selectParseInitial returns the ParseFile callback for root packages. If the caller
// provided one, it is used; otherwise a default is returned.
//
// Takes callerParseFile (parseFileFunc) which is the caller-supplied parse callback, or
// nil.
//
// Returns parseFileFunc which is the selected parse callback.
func selectParseInitial(callerParseFile parseFileFunc) parseFileFunc {
	if callerParseFile != nil {
		return callerParseFile
	}
	return func(fileSet *token.FileSet, filename string, src []byte) (*ast.File, error) {
		return parser.ParseFile(fileSet, filename, src, parser.AllErrors|parser.ParseComments|parser.SkipObjectResolution)
	}
}

// parseDep parses a dependency file without comments or identifier resolution.
//
// On success, only init functions and functions declaring type parameters retain their
// bodies.
//
// Takes fileSet (*token.FileSet) which is the shared file set.
// Takes filename (string) which is the path to the source file.
// Takes src ([]byte) which is the file contents.
//
// Returns *ast.File which may be partial when parsing fails.
// Returns error when parsing fails.
func parseDep(fileSet *token.FileSet, filename string, src []byte) (*ast.File, error) {
	file, err := parser.ParseFile(fileSet, filename, src, parser.AllErrors|parser.SkipObjectResolution)
	if err != nil {
		return file, err
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name == "init" {
			continue
		}
		if fn.Type.TypeParams != nil && fn.Type.TypeParams.NumFields() > 0 {
			continue
		}
		fn.Body = nil
	}
	return file, nil
}

// goListPkg is the JSON structure returned by go list -json -deps.
type goListPkg struct {
	// Module is the module containing the package.
	Module *packages.Module

	// Error is the error reported by go list, if any.
	Error *goListError

	// ImportMap maps source import paths to resolved import paths.
	ImportMap map[string]string

	// Dir is the absolute path to the package directory.
	Dir string

	// ImportPath is the canonical import path of the package.
	ImportPath string

	// Name is the package name declared in the source.
	Name string

	// GoFiles is the list of Go source file names.
	GoFiles []string

	// CgoFiles is the list of Go source file names that import "C".
	CgoFiles []string

	// IgnoredGoFiles is the list of Go source file names excluded by build constraints.
	IgnoredGoFiles []string

	// CompiledGoFiles is the list of compiled Go source file names.
	CompiledGoFiles []string

	// EmbedFiles lists the files the package embeds, relative to its directory.
	EmbedFiles []string

	// Imports is the list of import paths used by the package.
	Imports []string

	// DepOnly is true if the package is only a dependency, not a root.
	DepOnly bool

	// Standard is true for a package of the Go standard library.
	Standard bool
}

// goListError is the error structure from go list JSON.
type goListError struct {
	// Pos is the position string where the error occurred.
	Pos string

	// Err is the error message text.
	Err string

	// ImportStack lists the packages that led to the failing one, its importer last.
	ImportStack []string
}

// loaderPkg extends packages.Package with loading state.
type loaderPkg struct {
	*packages.Package

	// parseFile is the parse callback for the package.
	parseFile parseFileFunc

	// importMap maps source import paths to resolved import paths.
	importMap map[string]string

	// exportFile is the path to the package's export data, or empty if unavailable.
	exportFile string

	// exportKey is the digest of everything the package's export data depends on, or empty
	// when the package cannot be cached.
	exportKey string

	// directory is the package directory go list reported.
	directory string

	// preds is the list of packages that import this one.
	preds []*loaderPkg

	// dependencies is the list of distinct packages this one imports.
	dependencies []*loaderPkg

	// goFiles is the list of absolute paths to the Go files a source check parses. For a
	// dependency these are the compiled files, which include the output of cgo.
	goFiles []string

	// directoryFiles lists, sorted, the base names of every non-test Go file go list saw in
	// the package directory, whether built, cgo or excluded by build constraints.
	directoryFiles []string

	// importPaths is the list of raw import paths from go list.
	importPaths []string

	// unfinishedDependencies is the count of dependencies not yet type-checked.
	unfinishedDependencies atomic.Int32

	// processing guards against double-enqueue.
	processing atomic.Int32

	// materialise loads a package the load skipped, once, when a package checked from source
	// after all needs it.
	materialise sync.Once

	// initial is true if this is a root package, not DepOnly.
	initial bool

	// standard is true for a package of the Go standard library.
	standard bool

	// cgo is true for a package with cgo files.
	cgo bool

	// needed is true when the load decodes or checks the package. The flag is read-only
	// after loading starts.
	needed bool
}

// overlayJSON is the JSON structure expected by go list -overlay.
type overlayJSON struct {
	// Replace maps logical file paths to temporary file paths.
	Replace map[string]string `json:"replace"`
}

// writeOverlayJSON writes the in-memory overlay to a temporary JSON file in the format
// expected by go list -overlay.
//
// Takes overlay (map[string][]byte) which maps file paths to their content.
//
// Returns the path to the overlay JSON file, a cleanup function, and any error.
func writeOverlayJSON(overlay map[string][]byte) (string, func(), error) {
	noop := func() {}
	if len(overlay) == 0 {
		return "", noop, nil
	}

	overlayFiles := collectOverlayFiles(overlay)
	if len(overlayFiles) == 0 {
		return "", noop, nil
	}

	temporaryDirectory, err := os.MkdirTemp("", "quickpackages-overlay-*")
	if err != nil {
		return "", noop, fmt.Errorf("creating temp dir: %w", err)
	}

	sandbox, sandboxErr := safedisk.NewSandbox(temporaryDirectory, safedisk.ModeReadWrite)
	if sandboxErr != nil {
		_ = os.RemoveAll(temporaryDirectory)
		return "", noop, fmt.Errorf("creating overlay sandbox: %w", sandboxErr)
	}
	cleanupFn := func() {
		_ = sandbox.Close()
		_ = os.RemoveAll(temporaryDirectory)
	}

	overlayPath, err := writeOverlayToDisk(sandbox, overlayFiles, overlay)
	if err != nil {
		cleanupFn()
		return "", noop, err
	}

	return overlayPath, cleanupFn, nil
}

// collectOverlayFiles returns all overlay paths that need to be written to the overlay
// JSON for go list.
//
// All entries are included because on-disk files may have different build tags than their
// overlay replacements (e.g. generated files with //go:build !piko_analysis that the
// overlay replaces with analysis-friendly versions).
//
// Takes overlay (map[string][]byte) which maps logical file paths to their content.
//
// Returns map[string]string mapping logical paths to content strings.
func collectOverlayFiles(overlay map[string][]byte) map[string]string {
	result := make(map[string]string, len(overlay))
	for logicalPath, content := range overlay {
		result[logicalPath] = string(content)
	}
	return result
}

// writeOverlayToDisk writes overlay files to a sandbox and produces the overlay JSON file
// for go list.
//
// Takes sandbox (safedisk.Sandbox) which provides sandboxed file system access for
// writing overlay files.
// Takes newFiles (map[string]string) which maps logical paths to content.
// Takes overlay (map[string][]byte) which is the original overlay for raw byte content.
//
// Returns string which is the path to the overlay JSON file.
// Returns error when writing fails.
func writeOverlayToDisk(sandbox safedisk.Sandbox, newFiles map[string]string, overlay map[string][]byte) (string, error) {
	replace := make(map[string]string, len(newFiles))
	i := 0
	for logicalPath := range newFiles {
		content := overlay[logicalPath]
		base := filepath.Base(logicalPath)
		relPath := fmt.Sprintf("%d-%s", i, base)
		if err := sandbox.WriteFile(relPath, content, overlayFileMode); err != nil {
			return "", fmt.Errorf("writing overlay file %s: %w", base, err)
		}
		replace[logicalPath] = filepath.Join(sandbox.Root(), relPath)
		i++
	}

	jsonData, err := json.Marshal(overlayJSON{Replace: replace})
	if err != nil {
		return "", fmt.Errorf("marshalling overlay JSON: %w", err)
	}

	if err := sandbox.WriteFile("overlay.json", jsonData, overlayFileMode); err != nil {
		return "", fmt.Errorf("writing overlay JSON: %w", err)
	}

	return filepath.Join(sandbox.Root(), "overlay.json"), nil
}

// runGoList lists matching packages and their dependencies with their compiled files.
//
// Takes config (*packages.Config) which sets the working directory, environment and build
// flags.
// Takes overlayFile (string) which is the path to the overlay JSON file, or empty if no
// overlay.
// Takes patterns ([]string) which are the package patterns to list.
// Takes limits (loadLimits) which bounds the run's duration and output.
//
// Returns []goListPkg which contains all listed packages including dependencies.
// Returns error when the command fails, is cancelled or produces invalid JSON. A timeout
// wraps errGoListTimedOut and oversized output from a successful run wraps
// errGoListOutputTooLarge.
func runGoList(ctx context.Context, config *packages.Config, overlayFile string, patterns []string, limits loadLimits) ([]goListPkg, error) {
	args := []string{"list", "-json=ImportPath,Name,Dir,GoFiles,CgoFiles,CompiledGoFiles,IgnoredGoFiles,EmbedFiles,Imports,ImportMap,DepOnly,Module,Error,Standard", "-deps", "-compiled", "-e"}
	if overlayFile != "" {
		args = append(args, "-overlay="+overlayFile)
	}
	args = append(args, config.BuildFlags...)
	args = append(args, patterns...)

	stdout, err := runGoCommand(ctx, config, args, limits)
	if err != nil {
		return nil, err
	}

	var result []goListPkg
	decoder := json.NewDecoder(stdout)
	for {
		var pkg goListPkg
		err := decoder.Decode(&pkg)
		if errors.Is(err, io.EOF) {
			return result, nil
		}
		if err != nil {
			return nil, fmt.Errorf("decoding go list output: %w", err)
		}
		result = append(result, pkg)
	}
}

// runGoCommand runs the go command in the configuration's directory and environment and
// returns what it wrote to standard output.
//
// Takes config (*packages.Config) which sets the working directory and environment.
// Takes args ([]string) which are the go command's arguments.
// Takes limits (loadLimits) which bounds the run's duration and output.
//
// Returns *bytes.Buffer which holds the standard output.
// Returns error when the command fails, is cancelled or its output is too large. A
// timeout wraps errGoListTimedOut and oversized output wraps errGoListOutputTooLarge.
func runGoCommand(ctx context.Context, config *packages.Config, args []string, limits loadLimits) (*bytes.Buffer, error) {
	commandCtx, cancel := context.WithTimeoutCause(ctx, limits.goListTimeout,
		fmt.Errorf("%w after %s", errGoListTimedOut, limits.goListTimeout))
	defer cancel()

	cmd := exec.CommandContext(commandCtx, goCommand, args...) //nolint:gosec // go subcommands and flags this package builds
	cmd.Dir = config.Dir
	cmd.Env = config.Env
	cmd.Cancel = func() error { return interruptOrKill(cmd) }
	cmd.WaitDelay = goCommandStopGrace

	stdout := newCappedBuffer(limits.maxGoListOutputBytes)
	stderr := newCappedBuffer(goListStderrLimitBytes)
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		if commandCtx.Err() != nil {
			return nil, fmt.Errorf("go %s stopped: %w", args[0], context.Cause(commandCtx))
		}
		return nil, fmt.Errorf("go %s: %w\nstderr: %s", args[0], err, stderr.text())
	}
	if stdout.truncated {
		return nil, fmt.Errorf("%w: more than %d bytes", errGoListOutputTooLarge, limits.maxGoListOutputBytes)
	}
	return &stdout.buffer, nil
}

// createPackages creates root and dependency packages from a go list result.
//
// Takes listed ([]goListPkg) which is the go list JSON output.
// Takes fileSet (*token.FileSet) which is the shared file set.
// Takes parseInitial (parseFileFunc) which is the parse callback for root packages.
// Takes parseDepFn (parseFileFunc) which is the parse callback for dependency packages.
//
// Returns map[string]*loaderPkg which contains all packages keyed by import path.
// Returns []*packages.Package which contains only the root packages.
func createPackages(
	listed []goListPkg,
	fileSet *token.FileSet,
	parseInitial, parseDepFn parseFileFunc,
) (map[string]*loaderPkg, []*packages.Package) {
	packagesByPath := make(map[string]*loaderPkg, len(listed))
	var roots []*packages.Package

	packageSlab := make([]packages.Package, len(listed))
	loaderSlab := make([]loaderPkg, len(listed))

	for i := range listed {
		listing := &listed[i]
		goFiles := absoluteFiles(listing.Dir, listing.GoFiles)

		pkg := &packageSlab[i]
		pkg.ID = listing.ImportPath
		pkg.PkgPath = listing.ImportPath
		pkg.Name = listing.Name
		pkg.Fset = fileSet
		pkg.GoFiles = goFiles
		if listing.DepOnly && len(listing.CompiledGoFiles) > 0 {
			pkg.CompiledGoFiles = absoluteFiles(listing.Dir, listing.CompiledGoFiles)
		}
		pkg.Module = listing.Module
		pkg.Imports = make(map[string]*packages.Package)

		if listing.Error != nil {
			pkg.Errors = append(pkg.Errors, packages.Error{
				Pos:  listing.Error.Pos,
				Msg:  listing.Error.Err,
				Kind: packages.ListError,
			})
		}

		loader := &loaderSlab[i]
		loader.Package = pkg
		loader.goFiles = goFiles
		if pkg.CompiledGoFiles != nil {
			loader.goFiles = pkg.CompiledGoFiles
		}
		loader.standard = listing.Standard
		loader.cgo = len(listing.CgoFiles) > 0
		loader.directory = listing.Dir
		loader.directoryFiles = listedDirectoryFiles(listing)
		loader.importPaths = listing.Imports
		loader.importMap = listing.ImportMap
		loader.initial = !listing.DepOnly
		if loader.initial {
			loader.parseFile = parseInitial
		} else {
			loader.parseFile = parseDepFn
		}
		packagesByPath[listing.ImportPath] = loader

		if loader.initial {
			roots = append(roots, pkg)
		}
	}

	return packagesByPath, roots
}

// wireImports resolves import paths and counts dependencies for each package.
//
// Takes packagesByPath (map[string]*loaderPkg) which contains all packages keyed by
// import path.
func wireImports(packagesByPath map[string]*loaderPkg) {
	for _, loader := range packagesByPath {
		depCount := 0
		for _, importPath := range loader.importPaths {
			resolved := resolveImportPath(loader.importMap, importPath)
			dep, ok := packagesByPath[resolved]
			if !ok {
				continue
			}
			loader.Imports[importPath] = dep.Package
			dep.preds = append(dep.preds, loader)
			loader.dependencies = append(loader.dependencies, dep)
			depCount++
		}

		for sourcePath, resolvedPath := range loader.importMap {
			if dep, ok := loader.Imports[resolvedPath]; ok {
				loader.Imports[sourcePath] = dep
			}
		}
		loader.unfinishedDependencies.Store(safeconv.IntToInt32(depCount))
	}
}

// resolveImportPath looks up the import path used by go list for a source import.
//
// Takes importMap (map[string]string) which maps source paths to resolved paths.
// Takes importPath (string) which is the import path to resolve.
//
// Returns string which is the mapped path or the original path if no mapping exists.
func resolveImportPath(importMap map[string]string, importPath string) string {
	if importMap != nil {
		if mapped, ok := importMap[importPath]; ok {
			return mapped
		}
	}
	return importPath
}

// typeCheckState holds shared state for the parallel type-checking pass.
type typeCheckState struct {
	// exportBufPool recycles byte buffers used for reading export data files. Each buffer is
	// used for a single io.ReadAll then returned to the pool after gcexportdata.Read
	// finishes decoding.
	exportBufPool sync.Pool

	// sizes provides type size information for the target arch.
	sizes types.Sizes

	// readFile reads a file by path. Defaults to os.ReadFile; injectable for testing.
	readFile func(string) ([]byte, error)

	// openFile opens a file by path. Defaults to os.Open; injectable for testing.
	openFile func(string) (io.ReadCloser, error)

	// statFile stats a file before it is read, so a session can later skip re-reading it
	// while its stat is unchanged, or nil to skip the stat.
	statFile func(string) (os.FileInfo, error)

	// clock supplies the time a stat is taken at.
	clock clock.Clock

	// sources records the identity of every source file parsed.
	sources *sourceRecorder

	// overlay maps file paths to in-memory content.
	overlay map[string][]byte

	// exportImports is shared across gcexportdata.Read calls.
	exportImports map[string]*types.Package

	// fileSet is the shared file set for all packages.
	fileSet *token.FileSet

	// acquireSlot takes one type-check slot, bounding concurrent type-check workers.
	acquireSlot SlotAcquirer

	// cache holds the export data written for dependencies, or nil when dependencies without
	// export data are checked from source every time.
	cache *exportCache

	// exports reads cached export data entries, or nil when the load has no export cache.
	exports *exportEntryCodec

	// definitionsOnly records only TypesInfo.Defs for root packages.
	definitionsOnly bool

	// panicked is set when loading or checking a package panicked.
	panicked atomic.Bool

	// vanished is set when a listed source file no longer exists, which a load listed while
	// the file was being replaced or removed then sees.
	vanished atomic.Bool

	// exportDecodes counts packages decoded from export data.
	exportDecodes atomic.Int64

	// typeChecked counts packages type-checked from source.
	typeChecked atomic.Int64

	// skipped counts packages the load neither decoded nor checked.
	skipped atomic.Int64

	// exportsWritten counts packages whose export data the pass wrote to the cache.
	exportsWritten atomic.Int64

	// workers bounds the goroutines loading packages concurrently.
	workers int

	// exportMu gives decoders exclusive access to packages while they insert or complete
	// entries in exportImports. Encoders and registrations can run concurrently.
	exportMu sync.RWMutex

	// registerMu serialises registrations, which write exportImports while holding exportMu
	// only for reading.
	registerMu sync.Mutex
}

// run schedules packages in dependency order and waits for the workers to finish.
//
// Takes packagesByPath (map[string]*loaderPkg) which contains all packages.
func (st *typeCheckState) run(ctx context.Context, packagesByPath map[string]*loaderPkg) {
	st.exportImports = make(map[string]*types.Package, len(packagesByPath))
	for pkgPath, loader := range packagesByPath {
		st.exportImports[pkgPath] = types.NewPackage(pkgPath, loader.Name)
	}

	ready := make(chan *loaderPkg, len(packagesByPath))
	var outstanding sync.WaitGroup
	for _, loader := range packagesByPath {
		if loader.unfinishedDependencies.Load() == 0 {
			outstanding.Add(1)
			ready <- loader
		}
	}

	var workers sync.WaitGroup
	for range min(max(1, st.workers), max(1, len(packagesByPath))) {
		workers.Go(func() {
			for loader := range ready {
				st.process(ctx, loader, ready, &outstanding)
			}
		})
	}
	outstanding.Wait()
	close(ready)
	workers.Wait()
}

// newTypeCheckState creates the shared state of one type-checking pass.
//
// Takes fileSet (*token.FileSet) which is the shared file set.
// Takes sizes (types.Sizes) which provides type size information.
// Takes overlay (map[string][]byte) which provides in-memory file contents.
// Takes acquireSlot (SlotAcquirer) which bounds concurrent type-checks.
// Takes definitionsOnly (bool) which records only TypesInfo.Defs for root packages.
//
// Returns *typeCheckState which reads files from disk unless the overlay holds them.
func newTypeCheckState(
	fileSet *token.FileSet,
	sizes types.Sizes,
	overlay map[string][]byte,
	acquireSlot SlotAcquirer,
	definitionsOnly bool,
) *typeCheckState {
	return &typeCheckState{
		readFile: os.ReadFile,
		openFile: func(name string) (io.ReadCloser, error) {
			return os.Open(name) //nolint:gosec // trusted go list output
		},
		statFile:        nil,
		clock:           clock.RealClock(),
		sources:         newSourceRecorder(),
		fileSet:         fileSet,
		sizes:           sizes,
		overlay:         overlay,
		exportImports:   nil,
		acquireSlot:     acquireSlot,
		definitionsOnly: definitionsOnly,
		exportBufPool:   sync.Pool{},
		exportDecodes:   atomic.Int64{},
		typeChecked:     atomic.Int64{},
		skipped:         atomic.Int64{},
		panicked:        atomic.Bool{},
		vanished:        atomic.Bool{},
		workers:         defaultLoadWorkers,
		cache:           nil,
		exports:         nil,
		exportsWritten:  atomic.Int64{},
		exportMu:        sync.RWMutex{},
		registerMu:      sync.Mutex{},
	}
}

// stats returns the counters of the pass.
//
// Returns LoadStats which counts export decodes and source type-checks and carries the
// hashes of the sources parsed. The go list count is the caller's.
func (st *typeCheckState) stats() LoadStats {
	return LoadStats{
		SourceHashes:        sourceHashes(st.sources.snapshot()),
		GoListInvocations:   0,
		ListingsRestored:    0,
		ExportDecodes:       int(st.exportDecodes.Load()),
		PackagesTypeChecked: int(st.typeChecked.Load()),
		PackagesListed:      0,
		PackagesCached:      0,
		PackagesSkipped:     int(st.skipped.Load()),
	}
}

// process loads a ready package and queues importers whose dependencies have finished.
//
// A package that is already being processed or whose context was cancelled before
// processing is skipped.
//
// Takes loader (*loaderPkg) which is the ready package.
// Takes ready (chan<- *loaderPkg) which receives the importers that become ready. It has
// room for every package, so a send never blocks.
// Takes outstanding (*sync.WaitGroup) which counts the queued packages not yet processed.
func (st *typeCheckState) process(ctx context.Context, loader *loaderPkg, ready chan<- *loaderPkg, outstanding *sync.WaitGroup) {
	defer outstanding.Done()
	if ctx.Err() != nil || loader.processing.Add(1) != 1 {
		return
	}
	st.guard(ctx, loader, func() { st.loadSinglePackage(ctx, loader) })

	for _, importer := range loader.preds {
		if importer.unfinishedDependencies.Add(-1) == 0 {
			outstanding.Add(1)
			ready <- importer
		}
	}
}

// guard records a panic during package loading or checking as a package error and logs
// the stack.
//
// Takes loader (*loaderPkg) which is the package the work is for.
// Takes work (func()) which loads or checks it.
func (st *typeCheckState) guard(ctx context.Context, loader *loaderPkg, work func()) {
	err := goroutine.SafeCall(ctx, "quickpackages.check", func() error {
		work()
		return nil
	})
	if err == nil {
		return
	}
	st.panicked.Store(true)
	loader.Errors = append(loader.Errors, packages.Error{
		Pos:  "",
		Msg:  fmt.Sprintf("loading %s: %v", loader.PkgPath, err),
		Kind: packages.UnknownError,
	})
	if loader.Types == nil {
		loader.Types = types.NewPackage(loader.PkgPath, loader.Name)
	}
}

// loadSinglePackage loads the package only if the current scope requires it.
//
// Takes loader (*loaderPkg) which is the package to load.
func (st *typeCheckState) loadSinglePackage(ctx context.Context, loader *loaderPkg) {
	if !loader.needed {
		return
	}
	st.loadPackage(ctx, loader)
}

// loadPackage checks root packages from source and tries export data for dependencies.
//
// When export data is unavailable or unreadable, skipped imports are loaded before the
// source check.
//
// Takes loader (*loaderPkg) which is the package to load.
func (st *typeCheckState) loadPackage(ctx context.Context, loader *loaderPkg) {
	if ctx.Err() != nil {
		return
	}

	if loader.PkgPath == unsafePath {
		loader.Types = types.Unsafe
		st.registerExportPkg(loader.PkgPath, types.Unsafe)
		return
	}

	if !loader.initial && loader.exportFile != "" {
		if st.loadFromExportData(ctx, loader) {
			return
		}
	}

	st.materialiseImports(ctx, loader)
	loader.Syntax = st.parsePackageFiles(ctx, loader)
	loader.Types = types.NewPackage(loader.PkgPath, loader.Name)
	st.typeCheckPackage(ctx, loader)
	st.registerExportPkg(loader.PkgPath, loader.Types)
	if !loader.initial {
		st.storeExportData(ctx, loader)
	}
}

// storeExportData writes the export data of a dependency checked from source to the
// cache, so later loads decode it, and drops the syntax the check no longer needs.
//
// A package with errors is not stored, so every load checks it again and reports them.
//
// Takes loader (*loaderPkg) which is the checked dependency.
//
// Concurrency: Encodes under a read lock on the shared package map, so it runs alongside
// registrations and other encodes but not decodes.
func (st *typeCheckState) storeExportData(ctx context.Context, loader *loaderPkg) {
	if st.cache == nil || loader.exportKey == "" || len(loader.Errors) > 0 || ctx.Err() != nil {
		return
	}
	_, l := logger_domain.From(ctx, log)
	var data bytes.Buffer
	st.exportMu.RLock()
	err := gcexportdata.Write(&data, st.fileSet, loader.Types)
	st.exportMu.RUnlock()
	if err != nil {
		l.Warn(ctx, "failed to encode export data",
			logger_domain.String(logKeyPackage, loader.PkgPath),
			logger_domain.String(logKeyError, err.Error()),
		)
		return
	}
	entry, err := st.cache.store(loader.exportKey, data.Bytes())
	if err != nil {
		l.Warn(ctx, "failed to store export data",
			logger_domain.String(logKeyPackage, loader.PkgPath),
			logger_domain.String(logKeyError, err.Error()),
		)
		return
	}
	loader.exportFile = entry
	loader.ExportFile = entry
	loader.Syntax = nil
	st.exportsWritten.Add(1)
}

// loadFromExportData reads type information for a dependency from its cached export file.
//
// Takes loader (*loaderPkg) which is the package to load export data for.
//
// Returns bool which is true if export data was loaded successfully.
//
// Concurrency: Concurrent decodes serialise access to the shared package map.
func (st *typeCheckState) loadFromExportData(ctx context.Context, loader *loaderPkg) bool {
	if ctx.Err() != nil || st.exports == nil {
		return false
	}

	_, l := logger_domain.From(ctx, log)

	exportBuffer, ok := st.exportBufPool.Get().(*bytes.Buffer)
	if !ok || exportBuffer == nil {
		exportBuffer = bytes.NewBuffer(make([]byte, 0, initialExportBufferBytes))
	} else {
		exportBuffer.Reset()
	}
	if err := st.readExportFile(loader.exportFile, exportBuffer); err != nil {
		st.exportBufPool.Put(exportBuffer)
		l.Warn(ctx, "failed to read export data bytes",
			logger_domain.String(logKeyPackage, loader.PkgPath),
			logger_domain.String(logKeyError, err.Error()),
		)
		return false
	}

	data, err := st.exports.decode(exportBuffer.Bytes())
	if err != nil {
		st.exportBufPool.Put(exportBuffer)
		l.Internal(ctx, "ignoring an export cache entry that cannot be read; checking the package from source",
			logger_domain.String(logKeyPackage, loader.PkgPath),
			logger_domain.String(logKeyError, err.Error()),
		)
		return false
	}

	st.exportMu.Lock()
	pkg, err := gcexportdata.Read(exactExportReader(data), st.fileSet, st.exportImports, loader.PkgPath)
	st.exportMu.Unlock()

	st.exportBufPool.Put(exportBuffer)

	if err != nil {
		l.Warn(ctx, "failed to read export data",
			logger_domain.String(logKeyPackage, loader.PkgPath),
			logger_domain.String(logKeyError, err.Error()),
		)
		return false
	}

	loader.Types = pkg
	loader.TypesSizes = st.sizes
	st.exportDecodes.Add(1)
	return true
}

// readExportFile appends a cache entry to buffer up to one byte beyond the stored size
// limit.
//
// Takes path (string) which identifies the cache file.
// Takes buffer (*bytes.Buffer) which receives the data and must be empty on entry.
//
// Returns error which wraps errExportCacheEntryTooLarge when the entry exceeds the limit
// or reports a failure to open or read the file.
func (st *typeCheckState) readExportFile(path string, buffer *bytes.Buffer) error {
	file, err := st.openFile(path)
	if err != nil {
		return fmt.Errorf("opening export file: %w", err)
	}
	limit := st.exports.maxStoredBytes()
	_, err = buffer.ReadFrom(io.LimitReader(file, limit+1))
	_ = file.Close()
	if err != nil {
		return fmt.Errorf("reading export file: %w", err)
	}
	if int64(buffer.Len()) > limit {
		return fmt.Errorf("%w: more than %d bytes", errExportCacheEntryTooLarge, limit)
	}
	return nil
}

// registerExportPkg adds a loaded package to the shared export imports map so that
// gcexportdata.Read can find it when loading dependents.
//
// Takes pkgPath (string) which is the import path of the package.
// Takes pkg (*types.Package) which is the loaded type information.
//
// Concurrency: safe for concurrent use; excludes decodes through exportMu and other
// registrations through registerMu, so it never waits for an encode.
func (st *typeCheckState) registerExportPkg(pkgPath string, pkg *types.Package) {
	st.exportMu.RLock()
	st.registerMu.Lock()
	st.exportImports[pkgPath] = pkg
	st.registerMu.Unlock()
	st.exportMu.RUnlock()
}

// parsePackageFiles parses source files in order and records read and parse errors on the
// package.
//
// Takes loader (*loaderPkg) which is the package whose files to parse.
//
// Returns []*ast.File which includes partial syntax trees returned by the parser.
// Cancellation returns the files parsed so far.
func (st *typeCheckState) parsePackageFiles(ctx context.Context, loader *loaderPkg) []*ast.File {
	syntax := make([]*ast.File, 0, len(loader.goFiles))
	for _, filename := range loader.goFiles {
		if ctx.Err() != nil {
			return syntax
		}
		src, err := st.readSource(filename)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				st.vanished.Store(true)
			}
			loader.Errors = append(loader.Errors, packages.Error{
				Msg:  fmt.Sprintf("reading %s: %v", filename, err),
				Kind: packages.ParseError,
			})
			continue
		}

		file, err := loader.parseFile(st.fileSet, filename, src)
		if err != nil {
			loader.Errors = append(loader.Errors, packages.Error{
				Msg:  fmt.Sprintf("parsing %s: %v", filename, err),
				Kind: packages.ParseError,
			})
			if file == nil {
				continue
			}
		}
		syntax = append(syntax, file)
	}
	return syntax
}

// readSource returns a source file's content, from the overlay or disk, and records the
// identity of exactly the bytes returned.
//
// When the state stats files, the stat is taken before the read, so a write after it
// always changes what a later stat reports.
//
// Takes filename (string) which is the file path.
//
// Returns []byte which is the content.
// Returns error when the file cannot be read.
func (st *typeCheckState) readSource(filename string) ([]byte, error) {
	if src, ok := st.overlay[filename]; ok {
		st.sources.record(filename, contentIdentity(src))
		return src, nil
	}
	var info os.FileInfo
	statTime := st.clock.Now()
	if st.statFile != nil {
		if stat, err := st.statFile(filename); err == nil {
			info = stat
		}
	}
	src, err := st.readFile(filename)
	if err != nil {
		return nil, err
	}
	st.sources.record(filename, diskIdentity(src, info, statTime))
	return src, nil
}

// typeCheckPackage runs the Go type checker on a single package.
//
// Takes loader (*loaderPkg) which is the package to type-check.
func (st *typeCheckState) typeCheckPackage(ctx context.Context, loader *loaderPkg) {
	if ctx.Err() != nil {
		return
	}

	st.checkWith(ctx, loader, importerFunc(func(path string) (*types.Package, error) {
		if path == unsafePath {
			return types.Unsafe, nil
		}
		dep := loader.Imports[path]
		if dep == nil {
			return nil, fmt.Errorf("quickpackages: no package for import %q", path)
		}
		if dep.Types != nil && dep.Types.Complete() {
			return dep.Types, nil
		}
		return nil, fmt.Errorf("quickpackages: package %q not yet type-checked", path)
	}))
}

// checkWith runs the Go type checker on a parsed package, resolving its imports through
// importer.
//
// Takes loader (*loaderPkg) which is the package to type-check. Its Types must be set.
// Takes importer (types.Importer) which resolves the package's imports.
func (st *typeCheckState) checkWith(ctx context.Context, loader *loaderPkg, importer types.Importer) {
	info := newTypesInfo(loader.initial, st.definitionsOnly)

	typesConfig := &types.Config{
		Importer:                 importer,
		IgnoreFuncBodies:         !loader.initial,
		DisableUnusedImportCheck: !loader.initial,
		Error: func(err error) {
			packageError := packages.Error{
				Kind: packages.TypeError,
			}
			if typeError, ok := errors.AsType[types.Error](err); ok {
				packageError.Pos = st.fileSet.Position(typeError.Pos).String()
				packageError.Msg = typeError.Msg
			} else {
				packageError.Msg = err.Error()
			}
			loader.Errors = append(loader.Errors, packageError)
		},
		Sizes: st.sizes,
	}
	if loader.Module != nil && loader.Module.GoVersion != "" {
		typesConfig.GoVersion = "go" + loader.Module.GoVersion
	}

	if !st.runChecker(ctx, loader, typesConfig, info) {
		return
	}
	st.typeChecked.Add(1)

	loader.TypesInfo = info
	loader.TypesSizes = st.sizes
}

// runChecker acquires a type-check slot and releases it even if the checker panics.
//
// Takes loader (*loaderPkg) which is the package to check.
// Takes typesConfig (*types.Config) which configures the checker.
// Takes info (*types.Info) which receives the recorded facts.
//
// Returns bool which reports whether the checker ran, including checks that found type
// errors.
func (st *typeCheckState) runChecker(ctx context.Context, loader *loaderPkg, typesConfig *types.Config, info *types.Info) bool {
	release, err := st.acquireSlot(ctx)
	if err != nil {
		loader.Errors = append(loader.Errors, packages.Error{
			Msg:  fmt.Sprintf("waiting for a type-check slot: %v", err),
			Kind: packages.UnknownError,
		})
		return false
	}
	defer release()
	_ = types.NewChecker(typesConfig, st.fileSet, loader.Types, info).Files(loader.Syntax)
	return true
}

// newTypesInfo returns the types.Info a root package records into, or nil for a
// dependency.
//
// Takes initial (bool) which indicates whether this is a root package.
// Takes definitionsOnly (bool) which records only Defs.
//
// Returns *types.Info which collects root-package type information, or is nil for a
// dependency.
func newTypesInfo(initial, definitionsOnly bool) *types.Info {
	if !initial {
		return nil
	}
	if definitionsOnly {
		return &types.Info{
			Types:        nil,
			Defs:         make(map[*ast.Ident]types.Object),
			Uses:         nil,
			Implicits:    nil,
			Instances:    nil,
			Scopes:       nil,
			Selections:   nil,
			FileVersions: nil,
		}
	}
	return &types.Info{
		Types:        make(map[ast.Expr]types.TypeAndValue),
		Defs:         make(map[*ast.Ident]types.Object),
		Uses:         make(map[*ast.Ident]types.Object),
		Implicits:    make(map[ast.Node]types.Object),
		Instances:    make(map[*ast.Ident]types.Instance),
		Scopes:       make(map[ast.Node]*types.Scope),
		Selections:   make(map[*ast.SelectorExpr]*types.Selection),
		FileVersions: make(map[*ast.File]string),
	}
}

// absoluteFiles joins file names go list reported to the package directory, keeping names
// that are already absolute, such as the output of cgo.
//
// Takes directory (string) which is the package directory.
// Takes names ([]string) which are the file names.
//
// Returns []string which holds the absolute paths.
func absoluteFiles(directory string, names []string) []string {
	paths := make([]string, len(names))
	for index, name := range names {
		if filepath.IsAbs(name) {
			paths[index] = name
			continue
		}
		paths[index] = filepath.Join(directory, name)
	}
	return paths
}

// interruptOrKill asks the go command to stop, which also stops the tools it started, and
// kills it where interrupts are not supported.
//
// Takes command (*exec.Cmd) which is the running go command.
//
// Returns error when the process cannot be signalled.
func interruptOrKill(command *exec.Cmd) error {
	if err := command.Process.Signal(os.Interrupt); err != nil {
		return command.Process.Kill()
	}
	return nil
}

// goarch extracts the GOARCH value from the environment, the last one winning as it does
// for the go command, defaulting to the runtime architecture.
//
// Takes env ([]string) which is the environment variable list.
//
// Returns string which is the target architecture.
func goarch(env []string) string {
	for _, e := range slices.Backward(env) {
		if v, ok := strings.CutPrefix(e, "GOARCH="); ok {
			return v
		}
	}
	return runtime.GOARCH
}

// importerFunc implements types.Importer via a function value.
type importerFunc func(path string) (*types.Package, error)

// Import satisfies the types.Importer interface.
//
// Takes path (string) which is the import path to resolve.
//
// Returns *Package which contains the imported package types.
// Returns error when the import path cannot be resolved.
func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }
