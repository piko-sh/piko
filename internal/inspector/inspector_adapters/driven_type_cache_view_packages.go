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

package inspector_adapters

import (
	"iter"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/inspector/inspector_schema/type_data_pwk"
)

// viewTypeData serves packages from a verified type data frame.
//
// Views and strings borrow the frame and keep it reachable. Use embedded bytes or an
// owned buffer that is never pooled, reused or modified.
type viewTypeData struct {
	// view is the frame's verified root view. Package views point at it.
	view type_data_pwk.TypeDataView
}

// viewEncodedPackage exposes package metadata and named type lookups without decoding the
// package.
type viewEncodedPackage struct {
	// frame is the verified frame the package belongs to.
	frame *viewTypeData

	// path is the package's import path, pinned to the frame.
	path string

	// name is the package's declared name, pinned to the frame.
	name string

	// view is the package's record.
	view type_data_pwk.PackageView

	// restoreEmptyMaps replaces nil import, type and function maps with empty maps on
	// materialisation.
	restoreEmptyMaps bool
}

// viewFileIndex maps source files to package paths in a verified frame.
type viewFileIndex struct {
	// frame is the verified frame holding the mapping.
	frame *viewTypeData
}

var (
	_ inspector_domain.EncodedPackage = (*viewEncodedPackage)(nil)

	_ inspector_domain.EncodedFileIndex = (*viewFileIndex)(nil)
)

// Path returns the package's import path.
//
// Returns string which borrows the path from the frame.
func (p *viewEncodedPackage) Path() string {
	return p.path
}

// Name returns the package's declared name.
//
// Returns string which is the package name.
func (p *viewEncodedPackage) Name() string {
	return p.name
}

// FilePaths yields the paths of the package's files that record imports, in sorted order.
//
// Returns iter.Seq[string] which yields each file path once.
func (p *viewEncodedPackage) FilePaths() iter.Seq[string] {
	return func(yield func(string) bool) {
		for index := range p.view.FileImportsLen() {
			if !yield(p.view.FileImportsKeyPinnedAt(index)) {
				return
			}
		}
	}
}

// HasNamedType searches the sorted type names for a declaration.
//
// Takes typeName (string) which is the type's simple name.
//
// Returns bool which is true when the package declares the type.
func (p *viewEncodedPackage) HasNamedType(typeName string) bool {
	_, found := p.view.FindNamedTypes(typeName)
	return found
}

// Materialise decodes a new package whose strings borrow the frame's bytes.
//
// Returns *inspector_dto.Package which has empty maps in place of nil maps when
// restoreEmptyMaps is set.
func (p *viewEncodedPackage) Materialise() *inspector_dto.Package {
	decoder := newTypeDataDecoder(countPackageRecords(p.view))
	pkg := decoder.pkg(p.view)
	if p.restoreEmptyMaps {
		restoreEmptyPackageMaps(pkg)
	}
	return pkg
}

// PackageForFile returns the import path of the package owning a source file.
//
// Takes filePath (string) which is the file's path.
//
// Returns string which is the import path, pinned to the frame.
// Returns bool which is false when the frame records no such file.
func (i *viewFileIndex) PackageForFile(filePath string) (string, bool) {
	packagePath, found := i.frame.view.FindFileToPackageBytes(filePath)
	if !found {
		return "", false
	}
	return wire.BytesToStringPinned(packagePath), true
}

// Files yields every file path and the import path of its package, in file path order.
//
// Returns iter.Seq2[string, string] which yields each file once.
func (i *viewFileIndex) Files() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for index := range i.frame.view.FileToPackageLen() {
			if !yield(i.frame.view.FileToPackageKeyPinnedAt(index), i.frame.view.FileToPackageValuePinnedAt(index)) {
				return
			}
		}
	}
}

// Len returns the number of files in the frame's mapping.
//
// Returns int which is the file count.
func (i *viewFileIndex) Len() int {
	return i.frame.view.FileToPackageLen()
}

// OpenEmbeddedTypeData opens a trusted bundle and decodes each package at most once, on
// first use.
//
// Only use bundles checked by VerifyEmbeddedTypeData before embedding. Opening checks the
// frame size, schema identity, directory, slab offsets and record references. It skips
// checksum, UTF-8 and canonical checks.
//
// Takes data ([]byte) which holds the immutable embedded bundle, compressed or plain.
//
// Returns inspector_domain.PackageSet which borrows the plain frame or a private
// decompressed buffer.
// Returns error when the bundle is empty, cannot be decompressed or fails the trusted
// frame checks.
func OpenEmbeddedTypeData(data []byte) (inspector_domain.PackageSet, error) {
	bundleFrame, err := embeddedFrame(data)
	if err != nil {
		return nil, err
	}
	view, err := type_data_pwk.OpenTypeDataTrustedFull(bundleFrame, embeddedTypeDataLimits())
	if err != nil {
		return nil, classifyTypeDataOpenError(err)
	}
	frame, packages := wrapViewTypeData(&view, false)
	return inspector_domain.NewEncodedPackageSet(packages, &viewFileIndex{frame: frame}), nil
}

// openViewTypeData verifies a frame and exposes its packages without decoding them.
//
// Takes data ([]byte) which backs the package views and must stay unchanged.
// Takes limits (*wire.VerifyLimits) which control verification, or nil for the registered
// limits.
// Takes restoreEmptyMaps (bool) which restores empty maps when decoding cached packages.
//
// Returns *viewTypeData which holds the verified frame.
// Returns []inspector_domain.EncodedPackage which lists the packages in import path
// order.
// Returns error which wraps errTypeDataSchemaMismatch for an incompatible schema or
// version, errTypeDataLimitExceeded for a limit violation or errCorruptTypeData for other
// verification failures.
func openViewTypeData(data []byte, limits *wire.VerifyLimits, restoreEmptyMaps bool) (*viewTypeData, []inspector_domain.EncodedPackage, error) {
	typeDataDefault.Ensure()
	view, err := type_data_pwk.OpenTypeData(data, limits)
	if err != nil {
		return nil, nil, classifyTypeDataOpenError(err)
	}
	frame, packages := wrapViewTypeData(&view, restoreEmptyMaps)
	return frame, packages, nil
}

// wrapViewTypeData creates package views that share the opened frame.
//
// Takes view (*type_data_pwk.TypeDataView) which supplies the root view to copy.
// Takes restoreEmptyMaps (bool) which restores empty maps when decoding cached packages.
//
// Returns *viewTypeData which holds the frame.
// Returns []inspector_domain.EncodedPackage which lists the packages in import path
// order.
func wrapViewTypeData(view *type_data_pwk.TypeDataView, restoreEmptyMaps bool) (*viewTypeData, []inspector_domain.EncodedPackage) {
	frame := &viewTypeData{view: *view}
	count := frame.view.PackagesLen()
	storage := make([]viewEncodedPackage, count)
	packages := make([]inspector_domain.EncodedPackage, count)
	for index := range count {
		packageView := frame.view.PackagesValueAt(index)
		storage[index] = viewEncodedPackage{
			frame: frame,
			path:  frame.view.PackagesKeyPinnedAt(index),
			name:  packageView.NamePinned(),
			view:  packageView,

			restoreEmptyMaps: restoreEmptyMaps,
		}
		packages[index] = &storage[index]
	}
	return frame, packages
}

// restoreEmptyPackageMaps gives a freshly decoded package empty import, type and function
// maps where decoding left them nil.
//
// Takes pkg (*inspector_dto.Package) which is not yet shared.
func restoreEmptyPackageMaps(pkg *inspector_dto.Package) {
	if pkg.FileImports == nil {
		pkg.FileImports = make(map[string]map[string]string)
	}
	if pkg.NamedTypes == nil {
		pkg.NamedTypes = make(map[string]*inspector_dto.Type)
	}
	if pkg.Funcs == nil {
		pkg.Funcs = make(map[string]*inspector_dto.Function)
	}
}
