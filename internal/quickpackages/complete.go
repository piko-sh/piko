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
	"go/token"
	"go/types"
	"runtime"
	"sync"
	"sync/atomic"

	"golang.org/x/tools/go/packages"
	"piko.sh/safeconv"
)

// CompleteRequest carries the packages CompletePackages loads in full.
type CompleteRequest struct {
	// Packages lists packages returned by quickpackages, including complete packages that
	// should be loaded again.
	Packages []*packages.Package

	// Load configures completion workers and type-check slots. Completion ignores its load
	// scope.
	Load LoadOptions
}

// IsPartial reports whether a loaded dependency contains only declarations referenced by
// other packages' export data.
//
// A partial package has export data, no syntax and incomplete types. A hand-built package
// without export data is never partial.
//
// Takes pkg (*packages.Package) which is the package.
//
// Returns bool which is true for a partial package. CompletePackages loads it in full.
func IsPartial(pkg *packages.Package) bool {
	return pkg != nil && pkg.Types != nil && pkg.ExportFile != "" && len(pkg.Syntax) == 0 && !pkg.Types.Complete()
}

// CompletePackages loads full package declarations into a private type universe and file
// set.
//
// Use it when a direct-imports load returns only part of a dependency's API. Completion
// leaves previously returned packages unchanged.
//
// Takes request (CompleteRequest) which lists the packages and settings.
//
// Returns map[string]*packages.Package which maps the import path of every package
// reachable from the requested ones to its private copy. The requested ones are complete,
// the others hold what the requested export data referenced.
// Returns LoadStats which counts the export decodes and source checks.
// Returns error when the context ends before the load is done.
func CompletePackages(ctx context.Context, request CompleteRequest) (map[string]*packages.Package, LoadStats, error) {
	fileSet := token.NewFileSet()
	packagesByPath, seeds := copyPackageGraph(request.Packages, fileSet)
	markNeededFrom(seeds)
	state := newTypeCheckState(fileSet, completionSizes(request.Packages), nil, request.Load.typeCheckSlots(), request.Load.RecordDefinitionsOnly)
	state.workers = request.Load.resolvedLimits().workers
	state.exports = newExportEntryCodec(request.Load)
	defer func() { _ = state.exports.close() }()
	state.run(ctx, packagesByPath)
	if ctx.Err() != nil {
		return nil, LoadStats{}, fmt.Errorf("quickpackages: completing packages: %w", context.Cause(ctx))
	}
	state.fillSkipped(packagesByPath)
	completed := make(map[string]*packages.Package, len(packagesByPath))
	for path, loader := range packagesByPath {
		completed[path] = loader.Package
	}
	stats := state.stats()
	stats.PackagesListed = len(packagesByPath)
	return completed, stats, nil
}

// copyPackageGraph copies the reachable packages and their import relationships into a
// private file set.
//
// Takes requested ([]*packages.Package) which are the packages to complete.
// Takes fileSet (*token.FileSet) which is the private file set.
//
// Returns map[string]*loaderPkg which holds every reachable package by import path.
// Returns []*loaderPkg which contains the requested packages and packages without export
// data as seeds for completion.
func copyPackageGraph(requested []*packages.Package, fileSet *token.FileSet) (map[string]*loaderPkg, []*loaderPkg) {
	originals := make(map[string]*packages.Package)
	pending := make([]*packages.Package, 0, len(requested))
	pending = append(pending, requested...)
	for len(pending) > 0 {
		pkg := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if pkg == nil {
			continue
		}
		if _, seen := originals[pkg.PkgPath]; seen {
			continue
		}
		originals[pkg.PkgPath] = pkg
		for _, imported := range pkg.Imports {
			pending = append(pending, imported)
		}
	}
	packagesByPath := make(map[string]*loaderPkg, len(originals))
	for path, original := range originals {
		packagesByPath[path] = copyLoaderPackage(original, fileSet)
	}
	for path, original := range originals {
		wireCopiedImports(packagesByPath[path], original, packagesByPath)
	}
	seeds := make([]*loaderPkg, 0, len(requested))
	for _, pkg := range requested {
		if pkg != nil {
			seeds = append(seeds, packagesByPath[pkg.PkgPath])
		}
	}
	for _, copied := range packagesByPath {
		if copied.exportFile == "" {
			seeds = append(seeds, copied)
		}
	}
	return packagesByPath, seeds
}

// copyLoaderPackage copies a listed package's metadata and shares its source file list
// and module with the original.
//
// Takes original (*packages.Package) which is the package as loaded.
// Takes fileSet (*token.FileSet) which is the private file set.
//
// Returns *loaderPkg which has no types, syntax or imports yet.
func copyLoaderPackage(original *packages.Package, fileSet *token.FileSet) *loaderPkg {
	pkg := &packages.Package{
		ID:              original.ID,
		Name:            original.Name,
		PkgPath:         original.PkgPath,
		GoFiles:         original.GoFiles,
		CompiledGoFiles: original.CompiledGoFiles,
		ExportFile:      original.ExportFile,
		Fset:            fileSet,
		Module:          original.Module,
		Imports:         make(map[string]*packages.Package, len(original.Imports)),
	}
	return &loaderPkg{
		Package:                pkg,
		parseFile:              parseDep,
		importMap:              nil,
		exportFile:             original.ExportFile,
		directory:              "",
		preds:                  nil,
		dependencies:           nil,
		goFiles:                checkedFiles(original),
		directoryFiles:         nil,
		importPaths:            nil,
		unfinishedDependencies: atomic.Int32{},
		processing:             atomic.Int32{},
		materialise:            sync.Once{},
		initial:                false,
		needed:                 false,
		exportKey:              "",
		standard:               false,
		cgo:                    false,
	}
}

// wireCopiedImports points a copied package's imports at the copies, under the same
// source import paths, and counts its distinct dependencies.
//
// Takes copied (*loaderPkg) which is the copy to wire.
// Takes original (*packages.Package) which is the package as loaded.
// Takes packagesByPath (map[string]*loaderPkg) which holds every copy by import path.
func wireCopiedImports(copied *loaderPkg, original *packages.Package, packagesByPath map[string]*loaderPkg) {
	distinct := make(map[string]struct{}, len(original.Imports))
	for source, imported := range original.Imports {
		if imported == nil {
			continue
		}
		dependency := packagesByPath[imported.PkgPath]
		copied.Imports[source] = dependency.Package
		if _, counted := distinct[imported.PkgPath]; counted {
			continue
		}
		distinct[imported.PkgPath] = struct{}{}
		copied.dependencies = append(copied.dependencies, dependency)
		dependency.preds = append(dependency.preds, copied)
	}
	copied.unfinishedDependencies.Store(safeconv.IntToInt32(len(copied.dependencies)))
}

// checkedFiles selects a package's compiled files, including cgo output, or its Go files
// if the load did not record compiled files.
//
// Takes pkg (*packages.Package) which is the package as loaded.
//
// Returns []string which holds the absolute paths.
func checkedFiles(pkg *packages.Package) []string {
	if len(pkg.CompiledGoFiles) > 0 {
		return pkg.CompiledGoFiles
	}
	return pkg.GoFiles
}

// completionSizes returns the type sizes the requested packages were loaded with.
//
// Takes requested ([]*packages.Package) which are the packages to complete.
//
// Returns types.Sizes which is the sizes of the first package that records them, or the
// gc sizes of the running architecture.
func completionSizes(requested []*packages.Package) types.Sizes {
	for _, pkg := range requested {
		if pkg != nil && pkg.TypesSizes != nil {
			return pkg.TypesSizes
		}
	}
	return types.SizesFor("gc", runtime.GOARCH)
}
