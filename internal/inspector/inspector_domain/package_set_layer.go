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
	"iter"
	"maps"
	"sync"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

var (
	_ PackageSet = (*layerPackageSet)(nil)

	_ PackageSet = (*stackedPackageSet)(nil)
)

// layerPackageSet maps import paths and source files to packages in one layer.
//
// Eager sets share package maps and create handles on demand. Encoded sets use lazy
// handles from the start.
type layerPackageSet struct {
	// eager maps import paths to materialised packages, or is nil for a set of encoded
	// packages.
	eager map[string]*inspector_dto.Package

	// handles maps import paths to package handles and is built on demand for eager sets.
	handles map[string]*PackageHandle

	// fileToPackage maps source files to import paths and is built on demand when a file
	// index is available.
	fileToPackage map[string]string

	// fileIndex resolves source files directly or is nil when fileToPackage is already
	// populated.
	fileIndex EncodedFileIndex

	// source retains the original type data for reuse, or nil for a set built from handles.
	source *inspector_dto.TypeData

	// handlesOnce guards the single construction of an eager set's handles.
	handlesOnce sync.Once

	// fileMapOnce guards the single construction of fileToPackage from fileIndex.
	fileMapOnce sync.Once
}

// Lookup returns the package at an import path.
//
// Takes packagePath (string) which is the import path.
//
// Returns *inspector_dto.Package which holds the declarations, or nil if unavailable.
// Returns bool which is false when the set holds no usable package at the path.
func (s *layerPackageSet) Lookup(ctx context.Context, packagePath string) (*inspector_dto.Package, bool) {
	pkg, _ := s.entry(ctx, packagePath)
	return pkg, pkg != nil
}

// Handle returns the handle at an import path.
//
// Takes packagePath (string) which is the import path.
//
// Returns *PackageHandle which may be nil even for a known import path.
// Returns bool which reports whether the set contains the path.
func (s *layerPackageSet) Handle(packagePath string) (*PackageHandle, bool) {
	if !s.contains(packagePath) {
		return nil, false
	}
	handle, found := s.handleMap()[packagePath]
	return handle, found
}

// Handles yields every entry's import path and handle.
//
// Returns iter.Seq2[string, *PackageHandle] which yields the entries in no fixed order.
func (s *layerPackageSet) Handles() iter.Seq2[string, *PackageHandle] {
	return maps.All(s.handleMap())
}

// Paths yields every import path in the set.
//
// Returns iter.Seq[string] which yields the paths in no fixed order.
func (s *layerPackageSet) Paths() iter.Seq[string] {
	if s.eager != nil {
		return maps.Keys(s.eager)
	}
	return maps.Keys(s.handles)
}

// All yields every usable package.
//
// Returns iter.Seq2[string, *inspector_dto.Package] which yields import paths and
// packages in no fixed order.
func (s *layerPackageSet) All(ctx context.Context) iter.Seq2[string, *inspector_dto.Package] {
	return func(yield func(string, *inspector_dto.Package) bool) {
		if s.eager != nil {
			yieldEagerPackages(s.eager, yield)
			return
		}
		yieldHandlePackages(ctx, s.handles, yield)
	}
}

// PackageForFile returns the import path of the package owning a source file.
//
// Takes filePath (string) which is the file's path.
//
// Returns string which is the import path.
// Returns bool which is false when no package records the file.
func (s *layerPackageSet) PackageForFile(filePath string) (string, bool) {
	return s.packageForFile(filePath)
}

// Len returns the number of entries in the set.
//
// Returns int which is the entry count.
func (s *layerPackageSet) Len() int {
	if s.eager != nil {
		return len(s.eager)
	}
	return len(s.handles)
}

// fileMapping returns the map from source files to their package, building it from the
// file index on first use.
//
// Returns map[string]string which must not be modified.
func (s *layerPackageSet) fileMapping() map[string]string {
	if s.fileIndex == nil {
		return s.fileToPackage
	}
	s.fileMapOnce.Do(func() {
		mapping := maps.Collect(s.fileIndex.Files())
		s.fileToPackage = mapping
	})
	return s.fileToPackage
}

// packageForFile resolves a source file through the file index when available.
//
// Takes filePath (string) which is the file's path.
//
// Returns string which is the import path.
// Returns bool which is false when no package records the file.
func (s *layerPackageSet) packageForFile(filePath string) (string, bool) {
	if s.fileIndex != nil {
		return s.fileIndex.PackageForFile(filePath)
	}
	packagePath, found := s.fileToPackage[filePath]
	return packagePath, found
}

// handleMap returns the set's handles, creating eager handles in one slice on first use.
//
// Returns map[string]*PackageHandle which must not be modified.
func (s *layerPackageSet) handleMap() map[string]*PackageHandle {
	if s.eager == nil {
		return s.handles
	}
	s.handlesOnce.Do(func() {
		storage := make([]PackageHandle, len(s.eager))
		handles := make(map[string]*PackageHandle, len(s.eager))
		index := 0
		for packagePath, pkg := range s.eager {
			handle := &storage[index]
			initialiseEagerPackageHandle(handle, pkg)
			handles[packagePath] = handle
			index++
		}
		s.handles = handles
	})
	return s.handles
}

// entry looks up a package and distinguishes an unusable entry from an absent path.
//
// Even an unusable entry shadows the same path in a lower layer.
//
// Takes packagePath (string) which is the import path.
//
// Returns *inspector_dto.Package which is the package, or nil when the entry is absent or
// unusable.
// Returns bool which is true when the set has an entry at the path.
func (s *layerPackageSet) entry(ctx context.Context, packagePath string) (*inspector_dto.Package, bool) {
	if s.eager != nil {
		pkg, present := s.eager[packagePath]
		return pkg, present
	}
	handle, present := s.handles[packagePath]
	if !present {
		return nil, false
	}
	if handle == nil {
		return nil, true
	}
	pkg, ok := handle.Package(ctx)
	if !ok {
		return nil, true
	}
	return pkg, true
}

// contains reports whether the set has an entry at an import path.
//
// Takes packagePath (string) which is the import path.
//
// Returns bool which is true when the set has an entry at the path.
func (s *layerPackageSet) contains(packagePath string) bool {
	if s.eager != nil {
		_, present := s.eager[packagePath]
		return present
	}
	_, present := s.handles[packagePath]
	return present
}

// materialiseTypeData returns the set as type data, reusing the source type data when the
// set was built from one.
//
// Returns *inspector_dto.TypeData which must not be modified.
// Returns error when the context ends before every package is materialised.
func (s *layerPackageSet) materialiseTypeData(ctx context.Context) (*inspector_dto.TypeData, error) {
	if s.source != nil {
		return s.source, nil
	}
	packages := maps.Collect(s.All(ctx))
	if err := materialisationCause(ctx); err != nil {
		return nil, err
	}
	return &inspector_dto.TypeData{Packages: packages, FileToPackage: s.fileMapping()}, nil
}

// stackedPackageSet combines two layers without copying their maps.
//
// The module layer takes precedence for both import paths and source files.
type stackedPackageSet struct {
	// module is the upper layer, consulted first.
	module *layerPackageSet

	// view is the base layer, consulted when the module lacks an entry.
	view *layerPackageSet

	// shadowed counts the module paths that also appear in the view.
	shadowed int
}

// Lookup returns the package at an import path.
//
// A module entry hides the same path in the view even if the module entry is nil.
//
// Takes packagePath (string) which is the import path.
//
// Returns *inspector_dto.Package which holds the declarations, or nil if unavailable.
// Returns bool which reports whether the selected entry has a usable package.
func (s *stackedPackageSet) Lookup(ctx context.Context, packagePath string) (*inspector_dto.Package, bool) {
	if pkg, present := s.module.entry(ctx, packagePath); present {
		return pkg, pkg != nil
	}
	pkg, _ := s.view.entry(ctx, packagePath)
	return pkg, pkg != nil
}

// Handle returns the handle at an import path, preferring the module layer.
//
// Takes packagePath (string) which is the import path.
//
// Returns *PackageHandle which may be nil even for a known import path.
// Returns bool which is false when neither layer has an entry at the path.
func (s *stackedPackageSet) Handle(packagePath string) (*PackageHandle, bool) {
	if handle, found := s.module.Handle(packagePath); found {
		return handle, true
	}
	return s.view.Handle(packagePath)
}

// Handles yields the module layer's entries, then the view's entries the module does not
// shadow.
//
// Returns iter.Seq2[string, *PackageHandle] which yields each path once.
func (s *stackedPackageSet) Handles() iter.Seq2[string, *PackageHandle] {
	return func(yield func(string, *PackageHandle) bool) {
		for packagePath, handle := range s.module.Handles() {
			if !yield(packagePath, handle) {
				return
			}
		}
		for packagePath, handle := range s.view.Handles() {
			if s.shadowed > 0 && s.module.contains(packagePath) {
				continue
			}
			if !yield(packagePath, handle) {
				return
			}
		}
	}
}

// Paths yields every import path once.
//
// Returns iter.Seq[string] which yields the paths in no fixed order.
func (s *stackedPackageSet) Paths() iter.Seq[string] {
	return func(yield func(string) bool) {
		for packagePath := range s.module.Paths() {
			if !yield(packagePath) {
				return
			}
		}
		for packagePath := range s.view.Paths() {
			if s.shadowed > 0 && s.module.contains(packagePath) {
				continue
			}
			if !yield(packagePath) {
				return
			}
		}
	}
}

// All yields every usable package once, preferring the module layer.
//
// Returns iter.Seq2[string, *inspector_dto.Package] which yields import paths and
// packages in no fixed order.
func (s *stackedPackageSet) All(ctx context.Context) iter.Seq2[string, *inspector_dto.Package] {
	return func(yield func(string, *inspector_dto.Package) bool) {
		for packagePath, pkg := range s.module.All(ctx) {
			if !yield(packagePath, pkg) {
				return
			}
		}
		for packagePath, pkg := range s.view.All(ctx) {
			if s.shadowed > 0 && s.module.contains(packagePath) {
				continue
			}
			if !yield(packagePath, pkg) {
				return
			}
		}
	}
}

// PackageForFile returns the import path of the package owning a source file, preferring
// the module layer's mapping.
//
// Takes filePath (string) which is the file's path.
//
// Returns string which is the import path.
// Returns bool which is false when neither layer records the file.
func (s *stackedPackageSet) PackageForFile(filePath string) (string, bool) {
	if packagePath, found := s.module.packageForFile(filePath); found {
		return packagePath, true
	}
	return s.view.packageForFile(filePath)
}

// Len returns the number of distinct import paths across both layers.
//
// Returns int which is the entry count.
func (s *stackedPackageSet) Len() int {
	return s.view.Len() + s.module.Len() - s.shadowed
}

// materialiseTypeData merges both layers into new maps with module entries taking
// precedence and shadowing lower-layer packages even when unusable.
//
// Returns *inspector_dto.TypeData which holds new maps over the layers' packages.
// Returns error when the context ends before every package is materialised.
func (s *stackedPackageSet) materialiseTypeData(ctx context.Context) (*inspector_dto.TypeData, error) {
	merged := &inspector_dto.TypeData{
		Packages:      make(map[string]*inspector_dto.Package, s.Len()),
		FileToPackage: make(map[string]string, len(s.view.fileMapping())+len(s.module.fileMapping())),
	}
	maps.Insert(merged.Packages, s.All(ctx))
	if err := materialisationCause(ctx); err != nil {
		return nil, err
	}
	moduleFiles := s.module.fileMapping()
	for filePath, packagePath := range s.view.fileMapping() {
		if _, shadowed := moduleFiles[filePath]; shadowed {
			continue
		}
		if _, usable := merged.Packages[packagePath]; usable {
			merged.FileToPackage[filePath] = packagePath
		}
	}
	for filePath, packagePath := range moduleFiles {
		if _, usable := merged.Packages[packagePath]; usable {
			merged.FileToPackage[filePath] = packagePath
		}
	}
	return merged, nil
}

// newLayerPackageSet takes ownership of the packages and indexes files with imports.
//
// Takes encoded (map[string]*inspector_dto.Package) which maps import paths to packages.
//
// Returns *layerPackageSet which serves the packages.
func newLayerPackageSet(encoded map[string]*inspector_dto.Package) *layerPackageSet {
	return newLayerPackageSetFromTypeData(typeDataFromPackages(encoded))
}

// newLayerPackageSetFromTypeData shares the type data maps without modifying them.
//
// Takes typeData (*inspector_dto.TypeData) which holds the packages and file mapping, or
// nil for an empty set.
//
// Returns *layerPackageSet which serves the packages.
func newLayerPackageSetFromTypeData(typeData *inspector_dto.TypeData) *layerPackageSet {
	set := &layerPackageSet{
		eager:         nil,
		handles:       nil,
		fileToPackage: nil,
		fileIndex:     nil,
		source:        typeData,
		handlesOnce:   sync.Once{},
		fileMapOnce:   sync.Once{},
	}
	if typeData != nil {
		set.eager = typeData.Packages
		set.fileToPackage = typeData.FileToPackage
	}
	if set.eager == nil {
		set.eager = map[string]*inspector_dto.Package{}
	}
	if set.fileToPackage == nil {
		set.fileToPackage = map[string]string{}
	}
	return set
}

// newLayerPackageSetFromHandles takes ownership of both maps and shares the handles.
//
// Takes handles (map[string]*PackageHandle) which maps import paths to handles.
// Takes fileToPackage (map[string]string) which maps source files to their package.
//
// Returns *layerPackageSet which serves the handles.
func newLayerPackageSetFromHandles(handles map[string]*PackageHandle, fileToPackage map[string]string) *layerPackageSet {
	return &layerPackageSet{
		eager:         nil,
		handles:       handles,
		fileToPackage: fileToPackage,
		fileIndex:     nil,
		source:        nil,
		handlesOnce:   sync.Once{},
		fileMapOnce:   sync.Once{},
	}
}

// newLayerPackageSetFromEncoded wraps encoded packages in handles that decode on first
// use.
//
// Takes encoded ([]EncodedPackage) which supplies packages in order, with the last
// package at each import path taking precedence.
// Takes fileIndex (EncodedFileIndex) which maps source files to their package, or nil for
// a set that maps no files.
//
// Returns *layerPackageSet which serves the packages.
func newLayerPackageSetFromEncoded(encoded []EncodedPackage, fileIndex EncodedFileIndex) *layerPackageSet {
	set := &layerPackageSet{
		eager:         nil,
		handles:       newEncodedPackageHandles(encoded),
		fileToPackage: nil,
		fileIndex:     fileIndex,
		source:        nil,
		handlesOnce:   sync.Once{},
		fileMapOnce:   sync.Once{},
	}
	if fileIndex == nil {
		set.fileToPackage = map[string]string{}
	}
	return set
}

// newEncodedPackageHandles creates a lazy handle for each distinct import path.
//
// Takes encoded ([]EncodedPackage) which supplies packages in order, with the last
// package at each import path taking precedence.
//
// Returns map[string]*PackageHandle which maps import paths to the handles.
func newEncodedPackageHandles(encoded []EncodedPackage) map[string]*PackageHandle {
	storage := make([]PackageHandle, len(encoded))
	handles := make(map[string]*PackageHandle, len(encoded))
	for index, pkg := range encoded {
		handle := &storage[index]
		handle.encoded = pkg
		handles[pkg.Path()] = handle
	}
	return handles
}

// newEagerPackageHandles wraps materialised packages in handles.
//
// A nil handle marks a package with no encoded type information.
//
// Takes packages (map[string]*inspector_dto.Package) which maps paths to packages or nil.
//
// Returns map[string]*PackageHandle which maps import paths to the handles.
func newEagerPackageHandles(packages map[string]*inspector_dto.Package) map[string]*PackageHandle {
	storage := make([]PackageHandle, len(packages))
	handles := make(map[string]*PackageHandle, len(packages))
	index := 0
	for packagePath, pkg := range packages {
		if pkg == nil {
			handles[packagePath] = nil
			continue
		}
		handle := &storage[index]
		initialiseEagerPackageHandle(handle, pkg)
		handles[packagePath] = handle
		index++
	}
	return handles
}

// newLayerPackageSetFromHandleMap takes ownership of the map and indexes files without
// decoding packages.
//
// Takes handles (map[string]*PackageHandle) which maps import paths to handles.
//
// Returns *layerPackageSet which serves the handles.
func newLayerPackageSetFromHandleMap(handles map[string]*PackageHandle) *layerPackageSet {
	fileToPackage := make(map[string]string)
	for packagePath, handle := range handles {
		if handle == nil {
			continue
		}
		if pkg := handle.materialised.Load(); pkg != nil {
			for filePath := range pkg.FileImports {
				fileToPackage[filePath] = packagePath
			}
			continue
		}
		for filePath := range handle.FilePaths() {
			fileToPackage[filePath] = packagePath
		}
	}
	return newLayerPackageSetFromHandles(handles, fileToPackage)
}

// yieldEagerPackages yields every non-nil package of an eager layer until yield stops.
//
// Takes eager (map[string]*inspector_dto.Package) which maps package paths to decoded
// packages.
// Takes yield (func(string, *inspector_dto.Package) bool) which receives each package.
func yieldEagerPackages(eager map[string]*inspector_dto.Package, yield func(string, *inspector_dto.Package) bool) {
	for packagePath, pkg := range eager {
		if pkg == nil {
			continue
		}
		if !yield(packagePath, pkg) {
			return
		}
	}
}

// yieldHandlePackages materialises and yields every usable package handle until yield
// stops or the context ends, skipping nil handles and handles that fail to materialise.
//
// Takes handles (map[string]*PackageHandle) which maps package paths to handles.
// Takes yield (func(string, *inspector_dto.Package) bool) which receives each package.
func yieldHandlePackages(ctx context.Context, handles map[string]*PackageHandle, yield func(string, *inspector_dto.Package) bool) {
	for packagePath, handle := range handles {
		if ctx.Err() != nil {
			return
		}
		if handle == nil {
			continue
		}
		pkg, ok := handle.Package(ctx)
		if !ok {
			continue
		}
		if !yield(packagePath, pkg) {
			return
		}
	}
}

// newStackedPackageSet overlays a module layer on a base view without copying either
// layer.
//
// Takes view (*layerPackageSet) which is the base layer.
// Takes module (*layerPackageSet) which takes precedence over the view.
//
// Returns *stackedPackageSet which serves both layers.
func newStackedPackageSet(view, module *layerPackageSet) *stackedPackageSet {
	shadowed := 0
	for packagePath := range module.Paths() {
		if view.contains(packagePath) {
			shadowed++
		}
	}
	return &stackedPackageSet{module: module, view: view, shadowed: shadowed}
}
