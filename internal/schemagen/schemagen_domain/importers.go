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
	"maps"
	"sync"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

// importerIndex tracks the packages that import each shared file.
type importerIndex struct {
	// byFile maps each imported path to the directories of the packages that import it.
	byFile map[string]map[string]struct{}

	// byPackage maps each package directory to the paths it imports.
	byPackage map[string][]string

	// mu guards the maps and complete.
	mu sync.Mutex

	// complete is true once a full run has recorded the imports of every package.
	complete bool
}

// replace rebuilds the index from a full run.
//
// The index retains each Imports slice. Callers must leave the slices unchanged.
//
// Takes results ([]schemagen_dto.PackageResult) which lists all packages and imports.
//
// Concurrency: Readers see either the previous index or the complete replacement.
func (x *importerIndex) replace(results []schemagen_dto.PackageResult) {
	x.mu.Lock()
	defer x.mu.Unlock()
	clear(x.byFile)
	clear(x.byPackage)
	for index := range results {
		x.setLocked(results[index].Package.Directory, results[index].Imports)
	}
	x.complete = true
}

// update records the imports of the packages a run regenerated.
//
// The index retains each Imports slice. Callers must leave the slices unchanged.
//
// Takes results ([]schemagen_dto.PackageResult) which lists the regenerated packages.
//
// Concurrency: Readers see all changes from the run together.
func (x *importerIndex) update(results []schemagen_dto.PackageResult) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for index := range results {
		x.setLocked(results[index].Package.Directory, results[index].Imports)
	}
}

// packagesImporting returns the packages that import a file.
//
// Takes importPath (string) which is the slash-separated path of the shared file.
//
// Returns map[string]struct{} which copies the matching directories, or nil for none.
// Returns bool which is false until a full run has recorded every package's imports.
//
// Concurrency: Both results describe the same snapshot of the index.
func (x *importerIndex) packagesImporting(importPath string) (map[string]struct{}, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return maps.Clone(x.byFile[importPath]), x.complete
}

// setLocked replaces the imports recorded for one package.
//
// The caller must hold x.mu.
//
// Takes directory (string) which is the package directory.
// Takes imports ([]string) which the index retains without copying.
func (x *importerIndex) setLocked(directory string, imports []string) {
	for _, importPath := range x.byPackage[directory] {
		delete(x.byFile[importPath], directory)
		if len(x.byFile[importPath]) == 0 {
			delete(x.byFile, importPath)
		}
	}
	delete(x.byPackage, directory)
	if len(imports) == 0 {
		return
	}
	x.byPackage[directory] = imports
	for _, importPath := range imports {
		if x.byFile[importPath] == nil {
			x.byFile[importPath] = make(map[string]struct{})
		}
		x.byFile[importPath][directory] = struct{}{}
	}
}

// newImporterIndex creates an empty index.
//
// Returns *importerIndex which records no imports and is not complete.
func newImporterIndex() *importerIndex {
	return &importerIndex{
		byFile:    make(map[string]map[string]struct{}),
		byPackage: make(map[string][]string),
		mu:        sync.Mutex{},
		complete:  false,
	}
}
