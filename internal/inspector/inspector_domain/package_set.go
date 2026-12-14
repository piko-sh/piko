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
	"errors"
	"fmt"
	"iter"
	"maps"
	"runtime/debug"
	"sync"
	"sync/atomic"

	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

var (
	// errPackageNotDecodable reports an encoding that produced no package.
	errPackageNotDecodable = errors.New("encoded package cannot be decoded")
)

// EncodedPackage answers structural queries without decoding a package.
//
// Implementations must support concurrent use and keep borrowed storage valid. Pooled
// buffers and mappings that can be released are unsuitable.
type EncodedPackage interface {
	// Path returns the package's import path.
	//
	// Returns string which is the import path.
	Path() string

	// Name returns the package's declared name.
	//
	// Returns string which is the package name, for example "fmt".
	Name() string

	// FilePaths yields the paths of the package's files that record imports.
	//
	// Returns iter.Seq[string] which yields each file path once.
	FilePaths() iter.Seq[string]

	// HasNamedType reports whether the package declares a named type.
	//
	// Takes typeName (string) which is the type's simple name.
	//
	// Returns bool which is true when the package declares the type.
	HasNamedType(typeName string) bool

	// Materialise decodes a package.
	//
	// Corrupt input may cause a panic. The calling handle recovers and records a permanent
	// failure.
	//
	// Returns *inspector_dto.Package which is the decoded package, or nil when the encoding
	// cannot be decoded.
	Materialise() *inspector_dto.Package
}

// PackageHandle serves a decoded package or decodes one on first use.
//
// Successful lookups share the same read-only package. If decoding panics or returns nil,
// the handle records a permanent failure and Package returns (nil, false).
//
// Concurrency: Calls may run concurrently. Do not copy a handle after first use.
type PackageHandle struct {
	// encoded is the package's encoding, or nil for an eager handle.
	encoded EncodedPackage

	// failure stores the decode error and may be read only after poisoned becomes true.
	failure error

	// materialised holds the package once it is available.
	materialised atomic.Pointer[inspector_dto.Package]

	// once guards the single materialisation of encoded.
	once sync.Once

	// poisoned is set when materialisation panicked or produced nothing.
	poisoned atomic.Bool
}

// Package returns the materialised package, decoding it on first use for a lazy handle.
//
// Returns *inspector_dto.Package which is the same pointer on every successful call.
// Returns bool which is false when the handle is nil, holds no package, is poisoned or
// the context ended before decoding.
func (h *PackageHandle) Package(ctx context.Context) (*inspector_dto.Package, bool) {
	if h == nil {
		return nil, false
	}
	if pkg := h.materialised.Load(); pkg != nil {
		return pkg, true
	}
	return h.materialiseSlow(ctx)
}

// Name returns the package's declared name without materialising it.
//
// Returns string which is the package name, or empty when the handle is nil or holds no
// package.
func (h *PackageHandle) Name() string {
	if h == nil {
		return ""
	}
	if pkg := h.materialised.Load(); pkg != nil {
		return pkg.Name
	}
	if h.encoded == nil {
		return ""
	}
	return h.encoded.Name()
}

// HasNamedType reports whether the package declares a named type without materialising
// it.
//
// Takes typeName (string) which is the type's simple name.
//
// Returns bool which is true when the package declares the type.
func (h *PackageHandle) HasNamedType(typeName string) bool {
	if h == nil {
		return false
	}
	if pkg := h.materialised.Load(); pkg != nil {
		_, found := pkg.NamedTypes[typeName]
		return found
	}
	if h.encoded == nil {
		return false
	}
	return h.encoded.HasNamedType(typeName)
}

// FilePaths yields the paths of the package's files that record imports without
// materialising it.
//
// Returns iter.Seq[string] which yields each file path once, or nothing when the handle
// is nil or holds no package.
func (h *PackageHandle) FilePaths() iter.Seq[string] {
	if h == nil {
		return func(func(string) bool) {}
	}
	if pkg := h.materialised.Load(); pkg != nil {
		return maps.Keys(pkg.FileImports)
	}
	if h.encoded == nil {
		return func(func(string) bool) {}
	}
	return h.encoded.FilePaths()
}

// isMaterialised reports whether the handle has a decoded package.
//
// Returns bool which is false for nil or empty handles and for packages that have yet to
// decode successfully.
func (h *PackageHandle) isMaterialised() bool {
	if h == nil {
		return false
	}
	return h.materialised.Load() != nil
}

// isPoisoned reports whether materialising the package failed.
//
// Returns bool which is true once materialisation panicked or produced nothing.
func (h *PackageHandle) isPoisoned() bool {
	if h == nil {
		return false
	}
	return h.poisoned.Load()
}

// failureCause returns why materialising the package failed.
//
// Returns error which describes the failure without a stack trace, or nil when the handle
// is nil or not poisoned.
func (h *PackageHandle) failureCause() error {
	if h == nil || !h.poisoned.Load() {
		return nil
	}
	return h.failure
}

// materialiseSlow decodes a lazy handle's package once and reports the outcome.
//
// Returns *inspector_dto.Package which is the materialised package, or nil.
// Returns bool which is false when the handle has no encoding, is poisoned or the context
// ended before decoding started.
func (h *PackageHandle) materialiseSlow(ctx context.Context) (*inspector_dto.Package, bool) {
	if h.encoded == nil || h.poisoned.Load() || ctx.Err() != nil {
		return nil, false
	}
	h.once.Do(func() {
		h.materialiseOnce(ctx)
	})
	pkg := h.materialised.Load()
	return pkg, pkg != nil
}

// materialiseOnce records a permanent failure if decoding panics or returns nil.
//
// Call only through once. A panic is logged with its stack, but the stored error omits
// the stack.
func (h *PackageHandle) materialiseOnce(ctx context.Context) {
	var path string
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}
		ctx, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Materialising an encoded package panicked; the package is unavailable",
			logger_domain.String("package", path),
			logger_domain.String("panic_info", fmt.Sprintf("%v", recovered)),
			logger_domain.String("stack_trace", string(debug.Stack())))
		h.poison(fmt.Errorf("materialising package %q panicked: %v", path, recovered))
	}()
	path = h.encoded.Path()
	pkg := h.encoded.Materialise()
	if pkg == nil {
		h.poison(fmt.Errorf("materialising package %q: %w", path, errPackageNotDecodable))
		return
	}
	h.materialised.Store(pkg)
}

// poison records why materialisation failed and marks the handle as poisoned.
//
// Takes failure (error) which describes the failure.
func (h *PackageHandle) poison(failure error) {
	h.failure = failure
	h.poisoned.Store(true)
}

// EncodedFileIndex maps source files to import paths without decoding packages.
type EncodedFileIndex interface {
	// PackageForFile returns the import path of the package owning a source file.
	//
	// Takes filePath (string) which is the file's path.
	//
	// Returns string which is the import path.
	// Returns bool which is false when no package records the file.
	PackageForFile(filePath string) (string, bool)

	// Files yields every file path and the import path of its package.
	//
	// Returns iter.Seq2[string, string] which yields each file once.
	Files() iter.Seq2[string, string]

	// Len returns the number of files in the index.
	//
	// Returns int which is the file count.
	Len() int
}

// PackageSet supports concurrent, read-only package lookups by import path.
//
// Repeated lookups of the same path return the same package pointer.
type PackageSet interface {
	// Lookup returns the package at an import path, materialising it when needed.
	//
	// Takes packagePath (string) which is the import path.
	//
	// Returns *inspector_dto.Package which holds the declarations, or nil if unavailable.
	// Returns bool which is false when the set holds no usable package at the path or the
	// context ended before the package could be materialised.
	Lookup(ctx context.Context, packagePath string) (*inspector_dto.Package, bool)

	// Handle returns the handle at an import path without materialising it.
	//
	// Takes packagePath (string) which is the import path.
	//
	// Returns *PackageHandle which may be nil even for a known import path.
	// Returns bool which reports whether the set contains the path.
	Handle(packagePath string) (*PackageHandle, bool)

	// Handles yields every entry's import path and handle once, without materialising.
	//
	// Returns iter.Seq2[string, *PackageHandle] which yields the entries in no fixed order.
	Handles() iter.Seq2[string, *PackageHandle]

	// Paths yields every import path in the set once.
	//
	// Returns iter.Seq[string] which yields the paths in no fixed order.
	Paths() iter.Seq[string]

	// All yields every usable package, materialising each one.
	//
	// Returns iter.Seq2[string, *inspector_dto.Package] which yields import paths and
	// packages in no fixed order, stopping early on cancellation.
	All(ctx context.Context) iter.Seq2[string, *inspector_dto.Package]

	// PackageForFile returns the import path of the package owning a source file.
	//
	// Takes filePath (string) which is the file's path.
	//
	// Returns string which is the import path.
	// Returns bool which is false when no package records the file.
	PackageForFile(filePath string) (string, bool)

	// Len returns the number of distinct import paths in the set.
	//
	// Returns int which is the entry count.
	Len() int
}

// typeDataMaterialiser is a package set that can copy itself into type data with its own
// file mapping intact.
type typeDataMaterialiser interface {
	// materialiseTypeData returns the set as type data.
	//
	// Returns *inspector_dto.TypeData which must not be modified.
	// Returns error when the context ends before every package is materialised.
	materialiseTypeData(ctx context.Context) (*inspector_dto.TypeData, error)
}

// packageLookupFunc resolves an import path to its package.
//
// Takes packagePath (string) which is the import path.
//
// Returns *inspector_dto.Package which is the package, or nil when unavailable.
// Returns bool which is false when no usable package exists at the path.
type packageLookupFunc func(packagePath string) (*inspector_dto.Package, bool)

// newEagerPackageHandle wraps an already materialised package.
//
// Takes pkg (*inspector_dto.Package) which is the package, or nil for a handle that
// reports no package.
//
// Returns *PackageHandle which holds pkg.
func newEagerPackageHandle(pkg *inspector_dto.Package) *PackageHandle {
	handle := &PackageHandle{}
	initialiseEagerPackageHandle(handle, pkg)
	return handle
}

// initialiseEagerPackageHandle stores a decoded package in a zero handle.
//
// Takes handle (*PackageHandle) which must be a zero handle not yet shared.
// Takes pkg (*inspector_dto.Package) which is the package, or nil for a handle that
// reports no package.
func initialiseEagerPackageHandle(handle *PackageHandle, pkg *inspector_dto.Package) {
	if pkg != nil {
		handle.materialised.Store(pkg)
	}
}

// NewEncodedPackageSet builds a lazy package set that borrows its file index.
//
// Each package is decoded at most once on first lookup. For duplicate import paths, the
// last package wins.
//
// Takes packages ([]EncodedPackage) which supplies the encoded packages.
// Takes fileIndex (EncodedFileIndex) which maps source files to their package, or nil for
// a set that maps no files.
//
// Returns PackageSet which serves the packages.
func NewEncodedPackageSet(packages []EncodedPackage, fileIndex EncodedFileIndex) PackageSet {
	return newLayerPackageSetFromEncoded(packages, fileIndex)
}

// NewPackageSet wraps decoded type data for read-only lookups.
//
// Takes typeData (*inspector_dto.TypeData) which supplies the packages and file mapping,
// or nil for an empty set.
//
// Returns PackageSet which shares both maps and the packages with typeData.
func NewPackageSet(typeData *inspector_dto.TypeData) PackageSet {
	return newLayerPackageSetFromTypeData(typeData)
}

// MaterialiseTypeData gathers the available packages and their file mapping.
//
// Takes set (PackageSet) which supplies the packages, or nil for empty type data.
//
// Returns *inspector_dto.TypeData which may share the original maps and packages and
// must be treated as read-only.
// Returns error when the context ends before every package is materialised.
func MaterialiseTypeData(ctx context.Context, set PackageSet) (*inspector_dto.TypeData, error) {
	if set == nil {
		return &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{}, FileToPackage: map[string]string{}}, nil
	}
	if materialiser, ok := set.(typeDataMaterialiser); ok {
		return materialiser.materialiseTypeData(ctx)
	}
	packages := make(map[string]*inspector_dto.Package, set.Len())
	fileToPackage := make(map[string]string)
	for packagePath, pkg := range set.All(ctx) {
		packages[packagePath] = pkg
		for filePath := range pkg.FileImports {
			if owner, found := set.PackageForFile(filePath); found {
				fileToPackage[filePath] = owner
			}
		}
	}
	if err := materialisationCause(ctx); err != nil {
		return nil, err
	}
	return &inspector_dto.TypeData{Packages: packages, FileToPackage: fileToPackage}, nil
}

// materialisationCause reports why a context stopped a materialising iteration.
//
// Returns error which wraps the context's cause, or nil while the context is live.
func materialisationCause(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("materialising packages: %w", context.Cause(ctx))
}

// findPackageDefiningType finds the smallest matching import path without decoding
// packages.
//
// Takes set (PackageSet) which is the set to scan.
// Takes packageName (string) which is the package name to match.
// Takes typeName (string) which is the type the package must declare.
//
// Returns string which is the matching import path.
// Returns bool which is false when no package matches or the context ended.
func findPackageDefiningType(ctx context.Context, set PackageSet, packageName, typeName string) (string, bool) {
	var found string
	for packagePath, handle := range set.Handles() {
		if ctx.Err() != nil {
			return "", false
		}
		if handle == nil || (found != "" && packagePath >= found) {
			continue
		}
		if handle.Name() != packageName || !handle.HasNamedType(typeName) {
			continue
		}
		found = packagePath
	}
	return found, found != ""
}

// packagesDeclaringType lists packages declaring a type without decoding them.
//
// Takes set (PackageSet) which is the set to scan.
// Takes typeName (string) which is the type the package must declare.
//
// Returns iter.Seq2[string, string] which yields import paths and package names in no
// fixed order.
func packagesDeclaringType(set PackageSet, typeName string) iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for packagePath, handle := range set.Handles() {
			if handle == nil || !handle.HasNamedType(typeName) {
				continue
			}
			if !yield(packagePath, handle.Name()) {
				return
			}
		}
	}
}

// lookupInSet resolves import paths through a package set under a context.
//
// Takes set (PackageSet) which holds the packages.
//
// Returns packageLookupFunc which looks packages up in set.
func lookupInSet(ctx context.Context, set PackageSet) packageLookupFunc {
	return func(packagePath string) (*inspector_dto.Package, bool) {
		return set.Lookup(ctx, packagePath)
	}
}

// lookupInMap resolves import paths through decoded packages.
//
// Takes packages (map[string]*inspector_dto.Package) which maps import paths to
// packages.
//
// Returns packageLookupFunc which looks packages up in packages.
func lookupInMap(packages map[string]*inspector_dto.Package) packageLookupFunc {
	return func(packagePath string) (*inspector_dto.Package, bool) {
		pkg := packages[packagePath]
		return pkg, pkg != nil
	}
}
