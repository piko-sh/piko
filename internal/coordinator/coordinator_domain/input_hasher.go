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

package coordinator_domain

// This file provides input hashing for cache key generation.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/pathutil"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/safedisk"
)

const (
	// hashingFileReadWorkers is the number of workers that read and hash files at the same
	// time.
	hashingFileReadWorkers = 16
)

// statFile returns file info for a path, using the sandbox when available or falling back
// to creating a temporary sandbox for the file's directory.
//
// Takes path (string) which specifies the file path to stat.
//
// Returns fs.FileInfo which contains the file metadata.
// Returns error when the sandbox cannot be created or the file cannot be accessed.
func (s *coordinatorService) statFile(ctx context.Context, path string) (fs.FileInfo, error) {
	baseDir := s.resolver.GetBaseDir()

	if s.baseDirSandbox != nil && baseDir != "" {
		if relPath, inside := relativeToBase(baseDir, path); inside {
			return s.baseDirSandbox.Stat(relPath)
		}
	}

	directory := filepath.Dir(path)
	var sandbox safedisk.Sandbox
	var err error
	if s.sandboxFactory != nil {
		sandbox, err = s.sandboxFactory.Create("stat file", directory, safedisk.ModeReadOnly)
	} else {
		sandbox, err = safedisk.NewNoOpSandbox(directory, safedisk.ModeReadOnly)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to create sandbox for %s: %w", directory, err)
	}
	defer func() {
		if closeErr := sandbox.Close(); closeErr != nil {
			_, wl := logger_domain.From(ctx, log)
			wl.Warn("Failed to close sandbox", logger_domain.Error(closeErr), logger_domain.String("dir", directory))
		}
	}()

	return sandbox.Stat(filepath.Base(path))
}

// preparedSources is a build's snapshot with the input files and Tier-2 hash derived from
// it.
type preparedSources struct {
	// snapshot holds the build's view of the sources.
	snapshot *sourceSnapshot

	// inputHash is the Tier-2 input hash.
	inputHash string

	// signature holds the fingerprint computed when the request's sources were prepared.
	signature string

	// inputPaths lists, sorted, the files the input hash covers.
	inputPaths []string

	// generation numbers the build by when its sources were read.
	generation coordinator_dto.BuildGeneration
}

// loadContents reads the contents of the files the input hash covers, through the build's
// snapshot.
//
// Returns map[string][]byte which maps each input file to its content.
// Returns error when a file cannot be read or changed since it was hashed.
func (p *preparedSources) loadContents(ctx context.Context) (map[string][]byte, error) {
	return p.snapshot.contentsFor(ctx, p.inputPaths)
}

// prepareSources snapshots build inputs and hashes them with the request fingerprint.
//
// Discovery, hashing and annotation share the snapshot. Files with trusted cached hashes
// need only be read if their contents are requested.
//
// Takes request (*coordinator_dto.BuildRequest) which describes the build.
//
// Returns *preparedSources which holds the snapshot, input files and hash.
// Returns error when discovery or hashing fails.
func (s *coordinatorService) prepareSources(
	ctx context.Context,
	request *coordinator_dto.BuildRequest,
) (*preparedSources, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "CoordinatorService.prepareSources")
	defer span.End()
	startTime := time.Now()

	generation := s.startGeneration(request)
	snapshot := newSourceSnapshot(s.fsReader, s.clock.Now())
	sortedPaths, err := s.discoverAndSortAllSourcePaths(ctx, snapshot, request.EntryPoints, s.getEffectiveResolver(request))
	if err != nil {
		return nil, err
	}
	filesHash, err := s.snapshotInputHash(ctx, snapshot, sortedPaths)
	if err != nil {
		return nil, err
	}
	signature := requestFingerprint(request)
	inputHash := combineHashes(filesHash, signature)

	inputHashDuration.Record(ctx, float64(time.Since(startTime).Milliseconds()))
	l.Trace("Input hash calculated", logger_domain.String("hash", inputHash), logger_domain.Int("fileCount", len(sortedPaths)))
	return &preparedSources{snapshot: snapshot, inputHash: inputHash, inputPaths: sortedPaths, signature: signature, generation: generation}, nil
}

// getEffectiveResolver selects the request's resolver override or the coordinator
// default.
//
// Takes request (*coordinator_dto.BuildRequest) which may carry a resolver override.
//
// Returns resolver_domain.ResolverPort which is the resolver to use.
func (s *coordinatorService) getEffectiveResolver(request *coordinator_dto.BuildRequest) resolver_domain.ResolverPort {
	if request != nil && request.Resolver != nil {
		return request.Resolver
	}
	return s.resolver
}

// discoverAndSortAllSourcePaths finds all .pk and .go files relevant to the build.
//
// Takes snapshot (*sourceSnapshot) which reads the .pk files discovery follows.
// Takes entryPoints ([]annotator_dto.EntryPoint) which specifies the starting points for
// dependency discovery.
// Takes resolver (resolver_domain.ResolverPort) which provides path resolution.
//
// Returns []string which contains deduplicated, sorted paths to all source files.
// Returns error when component or Go file discovery fails.
func (s *coordinatorService) discoverAndSortAllSourcePaths(
	ctx context.Context,
	snapshot *sourceSnapshot,
	entryPoints []annotator_dto.EntryPoint,
	resolver resolver_domain.ResolverPort,
) ([]string, error) {
	discoverer := &hasherDependencyDiscoverer{
		resolver: resolver,
		importsOf: func(ctx context.Context, path string) ([]string, error) {
			facts, err := s.scriptFactsOf(ctx, snapshot, path)
			if err != nil {
				return nil, err
			}
			return facts.pkImports, nil
		},
	}

	allComponentPaths, err := discoverer.Discover(ctx, getEntrypointPaths(entryPoints))
	if err != nil {
		return nil, fmt.Errorf("failed to discover component paths: %w", err)
	}

	goFilePaths, err := s.collectOriginalGoFilePaths(ctx, resolver)
	if err != nil {
		return nil, fmt.Errorf("failed to discover go file paths: %w", err)
	}

	allSourceFiles := make(map[string]struct{}, len(allComponentPaths)+len(goFilePaths))
	for _, path := range allComponentPaths {
		allSourceFiles[path] = struct{}{}
	}
	for _, path := range goFilePaths {
		allSourceFiles[path] = struct{}{}
	}

	s.includeKnownStyleDependencies(ctx, resolver.GetBaseDir(), allSourceFiles)

	sortedPaths := make([]string, 0, len(allSourceFiles))
	for path := range allSourceFiles {
		sortedPaths = append(sortedPaths, path)
	}
	slices.Sort(sortedPaths)
	return sortedPaths, nil
}

// includeKnownStyleDependencies adds previously discovered stylesheet @import
// dependencies to the hashable file set.
//
// Takes module (string) which selects the module by its base directory.
// Takes allSourceFiles (map[string]struct{}) which receives the tracked stylesheet paths
// that still exist.
func (s *coordinatorService) includeKnownStyleDependencies(ctx context.Context, module string, allSourceFiles map[string]struct{}) {
	for _, cssPath := range s.styleDependencies.Union(module) {
		if ctx.Err() != nil {
			return
		}
		if _, ok := allSourceFiles[cssPath]; ok {
			continue
		}
		if _, err := s.statFile(ctx, cssPath); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				_, l := logger_domain.From(ctx, log)
				l.Warn("Skipping imported stylesheet from input hash; stat failed",
					logger_domain.String("path", cssPath),
					logger_domain.Error(err))
			}
			continue
		}
		allSourceFiles[cssPath] = struct{}{}
	}
}

// collectOriginalGoFilePaths walks the project directory to find all relevant .go files.
//
// Takes resolver (ResolverPort) which provides the base directory path.
//
// Returns []string which contains absolute paths to discovered Go files.
// Returns error when the directory walk fails.
func (s *coordinatorService) collectOriginalGoFilePaths(ctx context.Context, resolver resolver_domain.ResolverPort) ([]string, error) {
	baseDir := resolver.GetBaseDir()
	if baseDir == "" {
		return nil, nil
	}

	sandbox, needsClose, err := s.getOrCreateSandbox(baseDir)
	if err != nil {
		return nil, fmt.Errorf("obtaining sandbox for Go file collection: %w", err)
	}
	if needsClose {
		defer func() {
			if closeErr := sandbox.Close(); closeErr != nil {
				_, wl := logger_domain.From(ctx, log)
				wl.Warn("Failed to close sandbox", logger_domain.Error(closeErr), logger_domain.String("dir", baseDir))
			}
		}()
	}

	fi, err := sandbox.Stat(".")
	if err != nil || !fi.IsDir() {
		return nil, nil
	}

	var goFilePaths []string
	err = sandbox.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return s.handleDirEntry(d.Name())
		}
		if isRelevantGoFile(d.Name()) {
			goFilePaths = append(goFilePaths, filepath.Join(baseDir, path))
		}
		return nil
	})
	return goFilePaths, err
}

// collectAllPKFilePaths finds .pk files across the project, matching the extension
// without regard to case.
//
// Takes resolver (resolver_domain.ResolverPort) which provides the base directory.
//
// Returns []string which contains absolute paths to all .pk files.
// Returns error when the directory walk fails.
func (s *coordinatorService) collectAllPKFilePaths(ctx context.Context, resolver resolver_domain.ResolverPort) ([]string, error) {
	baseDir := resolver.GetBaseDir()
	if baseDir == "" {
		return nil, nil
	}

	sandbox, needsClose, err := s.getOrCreateSandbox(baseDir)
	if err != nil {
		return nil, fmt.Errorf("obtaining sandbox for PK file collection: %w", err)
	}
	if needsClose {
		defer func() {
			if closeErr := sandbox.Close(); closeErr != nil {
				_, wl := logger_domain.From(ctx, log)
				wl.Warn("Failed to close sandbox", logger_domain.Error(closeErr), logger_domain.String("dir", baseDir))
			}
		}()
	}

	fi, err := sandbox.Stat(".")
	if err != nil || !fi.IsDir() {
		return nil, nil
	}

	var pkFilePaths []string
	err = sandbox.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return s.handleDirEntry(d.Name())
		}
		if pathutil.HasSuffixFold(d.Name(), ".pk") {
			pkFilePaths = append(pkFilePaths, filepath.Join(baseDir, path))
		}
		return nil
	})
	return pkFilePaths, err
}

// getOrCreateSandbox returns the existing baseDirSandbox if it matches the requested
// baseDir, or creates a temporary one.
//
// Takes baseDir (string) which specifies the directory path for the sandbox.
//
// Returns safedisk.Sandbox which is the existing or newly created sandbox.
// Returns bool which indicates a new sandbox was created and must be closed by the
// caller.
// Returns error when the sandbox cannot be created.
func (s *coordinatorService) getOrCreateSandbox(baseDir string) (safedisk.Sandbox, bool, error) {
	if s.baseDirSandbox != nil && s.baseDirSandboxPath == baseDir {
		return s.baseDirSandbox, false, nil
	}
	var sandbox safedisk.Sandbox
	var err error
	if s.sandboxFactory != nil {
		sandbox, err = s.sandboxFactory.Create("base dir fallback", baseDir, safedisk.ModeReadOnly)
	} else {
		sandbox, err = safedisk.NewNoOpSandbox(baseDir, safedisk.ModeReadOnly)
	}
	if err != nil {
		return nil, false, fmt.Errorf("failed to create sandbox for baseDir: %w", err)
	}
	return sandbox, true, nil
}

// handleDirEntry checks if a directory should be skipped during traversal.
//
// Takes name (string) which is the directory name to check.
//
// Returns error when the directory should be skipped (returns fs.SkipDir for hidden
// directories, vendor, dist, and node_modules directories).
func (*coordinatorService) handleDirEntry(name string) error {
	if len(name) > 1 && name[0] == '.' {
		return fs.SkipDir
	}
	switch name {
	case "vendor", "dist", "node_modules":
		return fs.SkipDir
	default:
		return nil
	}
}

// calculateIntrospectionHash hashes the inputs to type introspection across the project.
//
// The key covers Go files, script blocks, template references and directives, and the
// type universe fingerprint. Other template, style and translation edits preserve the
// key.
//
// Takes request (*coordinator_dto.BuildRequest) which may carry a resolver override.
//
// Returns string which is the computed hash of introspection-affecting content.
// Returns map[string]string which maps file paths to their individual hashes.
// Returns error when file discovery or hashing fails.
func (s *coordinatorService) calculateIntrospectionHash(
	ctx context.Context,
	request *coordinator_dto.BuildRequest,
) (string, map[string]string, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "CoordinatorService.calculateIntrospectionHash")
	defer span.End()
	startTime := time.Now()

	resolver := s.getEffectiveResolver(request)
	pkPaths, err := s.collectAllPKFilePaths(ctx, resolver)
	if err != nil {
		return "", nil, fmt.Errorf("collecting pk file paths for introspection hash: %w", err)
	}
	goPaths, err := s.collectOriginalGoFilePaths(ctx, resolver)
	if err != nil {
		return "", nil, fmt.Errorf("collecting go file paths for introspection hash: %w", err)
	}
	sortedPaths := slices.Concat(pkPaths, goPaths)
	slices.Sort(sortedPaths)
	sortedPaths = slices.Compact(sortedPaths)

	hash, scriptHashes, err := s.snapshotIntrospectionHash(ctx, s.buildSnapshot(ctx), sortedPaths)
	if err != nil {
		return "", nil, err
	}

	introspectionHashDuration.Record(ctx, float64(time.Since(startTime).Milliseconds()))
	l.Trace("Introspection hash calculated",
		logger_domain.String("hash", hash),
		logger_domain.Int("pk_file_count", len(scriptHashes)),
		logger_domain.Int("total_file_count", len(sortedPaths)))
	return hash, scriptHashes, nil
}

// hasherDependencyDiscoverer finds all .pk file paths for an input hasher. It focuses on
// speed and path collection rather than detailed error messages.
type hasherDependencyDiscoverer struct {
	// resolver handles path resolution for module and import lookups.
	resolver resolver_domain.ResolverPort

	// importsOf returns a .pk file's .pk imports, reading it through the build snapshot.
	importsOf func(ctx context.Context, path string) ([]string, error)
}

// Discover finds all .pk files reachable from the given entry points.
//
// Takes entryPointPaths ([]string) which specifies the starting paths to search from.
//
// Returns []string which contains all discovered file paths.
// Returns error when entry points cannot be processed or imports fail.
func (d *hasherDependencyDiscoverer) Discover(ctx context.Context, entryPointPaths []string) ([]string, error) {
	queue := make([]string, 0, len(entryPointPaths))
	visited := make(map[string]bool)

	if err := d.enqueueEntryPoints(ctx, entryPointPaths, &queue, visited); err != nil {
		return nil, fmt.Errorf("enqueuing entry points for dependency discovery: %w", err)
	}

	if err := d.processImportQueue(ctx, &queue, visited); err != nil {
		return nil, fmt.Errorf("processing import queue for dependency discovery: %w", err)
	}

	return queue, nil
}

// enqueueEntryPoints resolves entry point paths and adds them to the queue.
//
// Takes paths ([]string) which contains the entry point paths to process.
// Takes queue (*[]string) which receives the resolved paths for processing.
// Takes visited (map[string]bool) which tracks paths already processed.
//
// Returns error when an entry point cannot be resolved.
func (d *hasherDependencyDiscoverer) enqueueEntryPoints(ctx context.Context, paths []string, queue *[]string, visited map[string]bool) error {
	moduleName := d.resolver.GetModuleName()
	for _, path := range paths {
		resolvedPath, err := d.resolveEntryPoint(ctx, path, moduleName)
		if err != nil {
			return fmt.Errorf("resolving entry point %q: %w", path, err)
		}
		if !visited[resolvedPath] {
			*queue = append(*queue, resolvedPath)
			visited[resolvedPath] = true
		}
	}
	return nil
}

// processImportQueue discovers imports from each file in the queue.
//
// Takes queue (*[]string) which holds the file paths to process.
// Takes visited (map[string]bool) which tracks already processed files.
//
// Returns error when import discovery fails for any file in the queue.
func (d *hasherDependencyDiscoverer) processImportQueue(ctx context.Context, queue *[]string, visited map[string]bool) error {
	for i := 0; i < len(*queue); i++ {
		currentPath := (*queue)[i]
		if err := d.discoverImportsFromFile(ctx, currentPath, queue, visited); err != nil {
			return fmt.Errorf("discovering imports from %s: %w", currentPath, err)
		}
	}
	return nil
}

// discoverImportsFromFile extracts and resolves imports from a single file.
//
// Takes currentPath (string) which is the file path to extract imports from.
// Takes queue (*[]string) which collects resolved paths for processing.
// Takes visited (map[string]bool) which tracks paths already found.
//
// Returns error when import extraction or path resolution fails.
func (d *hasherDependencyDiscoverer) discoverImportsFromFile(ctx context.Context, currentPath string, queue *[]string, visited map[string]bool) error {
	imports, err := d.importsOf(ctx, currentPath)
	if err != nil {
		return fmt.Errorf("extracting imports from %s: %w", currentPath, err)
	}
	for _, importPath := range imports {
		resolved, err := d.resolver.ResolvePKPath(ctx, importPath, currentPath)
		if err != nil {
			return fmt.Errorf("failed to resolve import '%s' in '%s': %w", importPath, currentPath, err)
		}
		if !visited[resolved] {
			*queue = append(*queue, resolved)
			visited[resolved] = true
		}
	}
	return nil
}

// resolveEntryPoint resolves a single entry point path to an absolute path.
//
// Takes path (string) which is the entry point path to resolve.
// Takes moduleName (string) which is the module name for path prefixing.
//
// Returns string which is the resolved absolute path.
// Returns error when the path cannot be resolved.
func (d *hasherDependencyDiscoverer) resolveEntryPoint(ctx context.Context, path, moduleName string) (string, error) {
	pathToResolve := path
	if !strings.HasPrefix(path, moduleName+"/") {
		pathToResolve = filepath.ToSlash(filepath.Join(moduleName, path))
	}

	if filepath.IsAbs(pathToResolve) {
		return pathToResolve, nil
	}

	resolved, err := d.resolver.ResolvePKPath(ctx, pathToResolve, "")
	if err != nil {
		return "", fmt.Errorf("cannot resolve entry point '%s': %w", path, err)
	}
	return resolved, nil
}

// signatureOf returns a request's signature, reusing the one computed when its sources
// were prepared.
//
// Takes request (*coordinator_dto.BuildRequest) which identifies the build target.
// Takes prepared (*preparedSources) which may be nil.
//
// Returns string which is the signature.
func signatureOf(request *coordinator_dto.BuildRequest, prepared *preparedSources) string {
	if prepared != nil && prepared.signature != "" {
		return prepared.signature
	}
	return buildRequestSignature(request)
}

// isRelevantGoFile checks if a filename is a Go source file that is not a test.
//
// Takes name (string) which is the filename to check.
//
// Returns bool which is true if the file ends with .go but not _test.go.
func isRelevantGoFile(name string) bool {
	return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")
}

// getEntrypointPaths extracts the path strings from a list of entry points.
//
// Takes entryPoints ([]annotator_dto.EntryPoint) which contains the entry points to get
// paths from.
//
// Returns []string which contains the path from each entry point.
func getEntrypointPaths(entryPoints []annotator_dto.EntryPoint) []string {
	paths := make([]string, len(entryPoints))
	for i, ep := range entryPoints {
		paths[i] = ep.Path
	}
	return paths
}

// relativeToBase returns path relative to baseDir by slicing, without the allocation
// filepath.Rel makes. Paths reaching it are built with filepath.Join, so they are clean.
//
// Takes baseDir (string) which is the project root.
// Takes path (string) which identifies the candidate file beneath baseDir.
//
// Returns string which holds the project-relative path.
// Returns bool which reports whether the path lies strictly beneath baseDir.
func relativeToBase(baseDir, path string) (string, bool) {
	base := strings.TrimSuffix(baseDir, string(filepath.Separator))
	if len(path) <= len(base)+1 || !strings.HasPrefix(path, base) || path[len(base)] != filepath.Separator {
		return "", false
	}
	return path[len(base)+1:], true
}
