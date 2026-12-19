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
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/tools/go/packages"
)

// fillRequest carries what filling the export cache needs.
type fillRequest struct {
	// packagesByPath holds every listed package, wired, with export keys and the entries
	// already cached.
	packagesByPath map[string]*loaderPkg

	// overlay maps file paths to in-memory content.
	overlay map[string][]byte

	// sizes provides type size information for the target architecture.
	sizes types.Sizes

	// cache receives the export data written.
	cache *exportCache

	// options carries the type-check slots and worker limit.
	options LoadOptions
}

// fillExportCache checks from source, in a private type universe, every dependency whose
// export data is not cached, writes its export data and points the listed package at the
// entry.
//
// The load then decodes the entries exactly as it would have had they already been
// cached, so what it returns never depends on the state of the cache.
//
// Takes request (fillRequest) which carries the packages and the cache.
//
// Returns int which counts the packages written to the cache.
// Returns bool which is true when a listed source file no longer existed.
func fillExportCache(ctx context.Context, request fillRequest) (int, bool) {
	fileSet := token.NewFileSet()
	copies := make(map[string]*loaderPkg, len(request.packagesByPath))
	var seeds []*loaderPkg
	for path, listed := range request.packagesByPath {
		copied := newFillPackage(listed, fileSet)
		copies[path] = copied
		if !listed.initial && listed.exportFile == "" {
			seeds = append(seeds, copied)
		}
	}
	if len(seeds) == 0 {
		return 0, false
	}
	wireImports(copies)
	markNeededFrom(seeds)
	state := newTypeCheckState(fileSet, request.sizes, request.overlay, request.options.typeCheckSlots(), true)
	state.workers = request.options.resolvedLimits().workers
	state.cache = request.cache
	state.exports = request.cache.exports
	state.run(ctx, copies)
	for path, copied := range copies {
		if listed := request.packagesByPath[path]; listed.exportFile == "" && copied.exportFile != "" {
			listed.exportFile = copied.exportFile
			listed.ExportFile = copied.exportFile
		}
	}
	return int(state.exportsWritten.Load()), state.vanished.Load()
}

// fillParser returns the parser a fill checks a dependency with. A standard library
// package's files are named from $GOROOT, as the compiler names them in its export data,
// so positions do not depend on where the toolchain is installed.
//
// Takes listed (*loaderPkg) which is the package as listed.
//
// Returns parseFileFunc which parses the package's files.
func fillParser(listed *loaderPkg) parseFileFunc {
	goRoot, isStandard := standardGoRoot(listed)
	if !isStandard {
		return parseDep
	}
	return func(fileSet *token.FileSet, filename string, src []byte) (*ast.File, error) {
		if relative, found := strings.CutPrefix(filepath.ToSlash(filename), goRoot+"/"); found {
			filename = goRootPlaceholder + "/" + relative
		}
		return parseDep(fileSet, filename, src)
	}
}

// newFillPackage copies a listed package's metadata into the private universe of a fill,
// as a dependency, so even a root a dependency imports is checked like one.
//
// Takes listed (*loaderPkg) which is the package as listed.
// Takes fileSet (*token.FileSet) which is the fill's file set.
//
// Returns *loaderPkg which has no types, syntax or imports yet.
func newFillPackage(listed *loaderPkg, fileSet *token.FileSet) *loaderPkg {
	return &loaderPkg{
		Package: &packages.Package{
			ID:         listed.ID,
			Name:       listed.Name,
			PkgPath:    listed.PkgPath,
			Fset:       fileSet,
			Module:     listed.Module,
			ExportFile: listed.exportFile,
			Imports:    make(map[string]*packages.Package, len(listed.importPaths)),
			Errors:     slices.Clone(listed.Errors),
		},
		parseFile:              fillParser(listed),
		importMap:              listed.importMap,
		exportFile:             listed.exportFile,
		exportKey:              listed.exportKey,
		directory:              listed.directory,
		preds:                  nil,
		dependencies:           nil,
		goFiles:                listed.goFiles,
		directoryFiles:         nil,
		importPaths:            listed.importPaths,
		unfinishedDependencies: atomic.Int32{},
		processing:             atomic.Int32{},
		materialise:            sync.Once{},
		initial:                false,
		needed:                 false,
		standard:               listed.standard,
		cgo:                    listed.cgo,
	}
}
