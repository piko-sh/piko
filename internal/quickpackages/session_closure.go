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
	"context"
	"fmt"
	"go/types"
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	"golang.org/x/tools/go/packages"
)

// recheckOutcome is what one reload's re-checks produced, committed only when the reload
// succeeds.
type recheckOutcome struct {
	// importees is the staged importee table.
	importees *importeeTable

	// current maps each re-checked root to its new check.
	current map[string]*packages.Package

	// rechecked lists the re-checked roots in dependency order.
	rechecked []string

	// apiChanged lists the re-checked roots whose importee was replaced.
	apiChanged []string
}

// rootLevels groups root packages by dependency depth.
//
// A root with no root imports has depth zero. Each importer sits one level above its
// deepest root import.
//
// Takes roots (map[string]*sessionRoot) which holds the root packages.
//
// Returns [][]string which holds each level's sorted import paths.
func rootLevels(roots map[string]*sessionRoot) [][]string {
	depth := make(map[string]int, len(roots))
	var visit func(path string, visiting map[string]bool) int
	visit = func(path string, visiting map[string]bool) int {
		if known, ok := depth[path]; ok {
			return known
		}
		if visiting[path] {
			return 0
		}
		visiting[path] = true
		level := 0
		for _, imported := range resolvedImports(roots[path].meta) {
			if _, isRoot := roots[imported]; isRoot && imported != path {
				level = max(level, visit(imported, visiting)+1)
			}
		}
		delete(visiting, path)
		depth[path] = level
		return level
	}
	deepest := 0
	for _, path := range slices.Sorted(maps.Keys(roots)) {
		deepest = max(deepest, visit(path, map[string]bool{}))
	}
	if len(roots) == 0 {
		return nil
	}
	levels := make([][]string, deepest+1)
	for _, path := range slices.Sorted(maps.Keys(roots)) {
		levels[depth[path]] = append(levels[depth[path]], path)
	}
	return levels
}

// recheck re-checks the changed roots and, level by level, every root that imports a
// replaced importee.
//
// Must be called with mu held.
//
// Takes st (*typeCheckState) which runs the checks against the request's overlay.
// Takes parsed (map[string]*loaderPkg) which holds the re-parsed changed roots.
//
// Returns recheckOutcome which holds the staged importees and new checks.
// Returns error when the context is cancelled.
func (s *Session) recheck(ctx context.Context, st *typeCheckState, parsed map[string]*loaderPkg) (recheckOutcome, error) {
	outcome := recheckOutcome{
		importees:  s.importees.clone(),
		current:    make(map[string]*packages.Package, len(parsed)),
		rechecked:  nil,
		apiChanged: nil,
	}
	replaced := make(map[string]bool)
	for _, level := range s.levels {
		batch := s.levelBatch(level, parsed, replaced)
		if len(batch) == 0 {
			continue
		}
		checkBatch(ctx, st, batch, outcome.importees)
		if err := ctx.Err(); err != nil {
			return outcome, fmt.Errorf("quickpackages: session reload: %w", context.Cause(ctx))
		}
		for _, checked := range batch {
			path := checked.PkgPath
			outcome.current[path] = checked.Package
			outcome.rechecked = append(outcome.rechecked, path)
			if s.importsReplaced(path, replaced) || !outcome.importees.sameAPI(s.fileSet, path, checked.Types) {
				outcome.importees.replace(path, checked.Types)
				replaced[path] = true
				outcome.apiChanged = append(outcome.apiChanged, path)
			}
		}
	}
	return outcome, nil
}

// levelBatch selects roots at one level whose source changed or whose imported package
// was replaced.
//
// Takes level ([]string) which lists the level's roots.
// Takes parsed (map[string]*loaderPkg) which holds the re-parsed changed roots.
// Takes replaced (map[string]bool) which holds the paths whose importee was replaced.
//
// Returns []*loaderPkg which holds the packages to check, in sorted order.
func (s *Session) levelBatch(level []string, parsed map[string]*loaderPkg, replaced map[string]bool) []*loaderPkg {
	var batch []*loaderPkg
	for _, path := range level {
		if reparsed, ok := parsed[path]; ok {
			batch = append(batch, reparsed)
			continue
		}
		if s.importsReplaced(path, replaced) {
			batch = append(batch, s.reuseSyntax(path))
		}
	}
	return batch
}

// importsReplaced reports whether a root imports a path whose importee was replaced.
//
// Takes path (string) which is the root's import path.
// Takes replaced (map[string]bool) which holds the replaced paths.
//
// Returns bool which is true when one of its imports was replaced.
func (s *Session) importsReplaced(path string, replaced map[string]bool) bool {
	for _, imported := range resolvedImports(s.roots[path].meta) {
		if replaced[imported] {
			return true
		}
	}
	return false
}

// reuseSyntax prepares an unchanged root for a re-check against replaced importees,
// keeping its parsed files and their parse errors.
//
// Takes path (string) which is the root's import path.
//
// Returns *loaderPkg which is ready to check.
func (s *Session) reuseSyntax(path string) *loaderPkg {
	root := s.roots[path]
	checked := newRootCheck(root.meta)
	checked.Syntax = root.current.Syntax
	for _, packageError := range root.current.Errors {
		if packageError.Kind == packages.ParseError {
			checked.Errors = append(checked.Errors, packageError)
		}
	}
	return checked
}

// newRootCheck creates a fresh package for one re-check of a root, carrying the listing's
// metadata.
//
// The export file is omitted because it describes the root's previous sources.
//
// Takes meta (*loaderPkg) which is the root as listed.
//
// Returns *loaderPkg which has no syntax, types or errors yet.
func newRootCheck(meta *loaderPkg) *loaderPkg {
	pkg := &packages.Package{
		ID:         meta.ID,
		PkgPath:    meta.PkgPath,
		Name:       meta.Name,
		Fset:       meta.Fset,
		GoFiles:    meta.GoFiles,
		Module:     meta.Module,
		ExportFile: "",
		Imports:    make(map[string]*packages.Package, len(meta.Imports)),
	}
	return &loaderPkg{
		Package:                pkg,
		parseFile:              meta.parseFile,
		importMap:              meta.importMap,
		exportFile:             "",
		directory:              meta.directory,
		preds:                  nil,
		dependencies:           nil,
		goFiles:                meta.goFiles,
		directoryFiles:         meta.directoryFiles,
		importPaths:            meta.importPaths,
		unfinishedDependencies: atomic.Int32{},
		processing:             atomic.Int32{},
		materialise:            sync.Once{},
		initial:                true,
		needed:                 true,
		exportKey:              "",
		standard:               false,
		cgo:                    false,
	}
}

// checkBatch type-checks one level's packages concurrently, resolving imports through the
// staged importees.
//
// Takes st (*typeCheckState) which runs the checks.
// Takes batch ([]*loaderPkg) which holds the packages.
// Takes importees (*importeeTable) which is read, not written, during the batch.
func checkBatch(ctx context.Context, st *typeCheckState, batch []*loaderPkg, importees *importeeTable) {
	var group sync.WaitGroup
	for _, checked := range batch {
		checked.Types = types.NewPackage(checked.PkgPath, checked.Name)
		importer := sessionImporter(checked.importMap, importees)
		group.Go(func() {
			st.guard(ctx, checked, func() { st.checkWith(ctx, checked, importer) })
		})
	}
	group.Wait()
}

// sessionImporter resolves a package's imports through the session's importees.
//
// Takes importMap (map[string]string) which maps the package's source imports to import
// paths.
// Takes importees (*importeeTable) which holds the importees.
//
// Returns types.Importer which resolves imports.
func sessionImporter(importMap map[string]string, importees *importeeTable) types.Importer {
	return importerFunc(func(path string) (*types.Package, error) {
		if path == unsafePath {
			return types.Unsafe, nil
		}
		if imported := importees.lookup(resolveImportPath(importMap, path)); imported != nil {
			return imported, nil
		}
		return nil, fmt.Errorf("quickpackages: no package for import %q", path)
	})
}

// wireRoots connects roots to the latest imported packages, copying an existing root only
// if its imports need to change.
//
// Takes rechecked (map[string]*packages.Package) which holds this reload's new checks.
func (s *Session) wireRoots(rechecked map[string]*packages.Package) {
	for _, level := range s.levels {
		for _, path := range level {
			root := s.roots[path]
			_, fresh := rechecked[path]
			if !fresh && !s.importsStale(root) {
				continue
			}
			wired := *root.current
			wired.Imports = make(map[string]*packages.Package, len(root.meta.Imports))
			for source, imported := range root.meta.Imports {
				wired.Imports[source] = s.latest(imported.PkgPath, imported)
			}
			root.current = &wired
		}
	}
}

// importsStale reports whether a root's imports point at an earlier check of another
// root.
//
// Takes root (*sessionRoot) which is the root.
//
// Returns bool which is true when an import must be rewired.
func (s *Session) importsStale(root *sessionRoot) bool {
	for _, imported := range root.current.Imports {
		if other, isRoot := s.roots[imported.PkgPath]; isRoot && other.current != imported {
			return true
		}
	}
	return false
}

// latest returns the current checked root for an import path or its listed dependency.
//
// Takes path (string) which is the import path.
// Takes listed (*packages.Package) which is the package as listed.
//
// Returns *packages.Package which is the latest package.
func (s *Session) latest(path string, listed *packages.Package) *packages.Package {
	if root, isRoot := s.roots[path]; isRoot {
		return root.current
	}
	return listed
}

// resolvedImports lists a package's resolved import paths in sorted order without
// duplicates.
//
// Takes listed (*loaderPkg) which is the package.
//
// Returns []string which holds the resolved import paths.
func resolvedImports(listed *loaderPkg) []string {
	resolved := make([]string, 0, len(listed.importPaths))
	for _, importPath := range listed.importPaths {
		resolved = append(resolved, resolveImportPath(listed.importMap, importPath))
	}
	slices.Sort(resolved)
	return slices.Compact(resolved)
}
