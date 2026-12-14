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

package wasm_adapters

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"sync"

	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/wasm/wasm_domain"
)

var (
	// errStdlibLoadFuncMissing reports a loader built without a load function.
	errStdlibLoadFuncMissing = errors.New("no load function configured and no preloaded data")

	// errStdlibDecoderMissing reports a loader built without a decoder.
	errStdlibDecoderMissing = errors.New("no decoder configured")

	// errStdlibDecoderReturnedNothing reports a decoder that returned no package set.
	errStdlibDecoderReturnedNothing = errors.New("decoder returned no packages")

	_ wasm_domain.StdlibLoaderPort = (*stdlibLoader)(nil)

	_ wasm_domain.StdlibTypes = (*stdlibTypes)(nil)
)

// stdlibLoader loads standard library types from an embedded bundle.
type stdlibLoader struct {
	// data caches the bundled types after the first successful load.
	data wasm_domain.StdlibTypes

	// loadFunc returns the raw stdlib type data; nil means preloaded data is used.
	loadFunc func() ([]byte, error)

	// decoder opens the bundle as a package set.
	//
	// Returns inspector_domain.PackageSet which provides the bundled packages.
	// Returns error when decoding fails.
	decoder func([]byte) (inspector_domain.PackageSet, error)

	// packageList holds the standard library package import paths.
	packageList []string

	// mu synchronises concurrent access to data and packageList.
	mu sync.RWMutex
}

// StdlibLoaderOption configures how the standard library loader behaves.
type StdlibLoaderOption func(*stdlibLoader)

// Load caches the first successfully decoded set of standard library packages.
//
// Returns wasm_domain.StdlibTypes which provides the cached types.
// Returns error when the loader or decoder is missing, fails or returns no package set.
//
// Concurrency: Concurrent calls may load and decode the bundle in parallel. Successful
// calls share the first cached result.
func (l *stdlibLoader) Load() (wasm_domain.StdlibTypes, error) {
	l.mu.RLock()
	if l.data != nil {
		cached := l.data
		l.mu.RUnlock()
		return cached, nil
	}
	loadFunc := l.loadFunc
	decoder := l.decoder
	l.mu.RUnlock()

	if loadFunc == nil {
		return nil, errStdlibLoadFuncMissing
	}

	rawData, err := loadFunc()
	if err != nil {
		return nil, fmt.Errorf("failed to load stdlib data: %w", err)
	}

	if decoder == nil {
		return nil, errStdlibDecoderMissing
	}

	data, err := decoder(rawData)
	if err != nil {
		return nil, fmt.Errorf("failed to decode stdlib data: %w", err)
	}

	if data == nil {
		return nil, fmt.Errorf("failed to decode stdlib data: %w", errStdlibDecoderReturnedNothing)
	}

	types := newStdlibTypes(data)
	packageList := slices.Collect(types.Paths())

	l.mu.Lock()
	if l.data != nil {
		cached := l.data
		l.mu.Unlock()
		return cached, nil
	}
	l.data = types
	l.packageList = packageList
	l.mu.Unlock()

	return types, nil
}

// GetPackageList returns the cached import paths without loading the bundle.
//
// Returns []string which is nil until a load succeeds.
//
// Concurrency: Callers may read the shared slice during Load but must not modify it.
func (l *stdlibLoader) GetPackageList() []string {
	l.mu.RLock()
	list := l.packageList
	l.mu.RUnlock()
	return list
}

// stdlibTypes looks up standard library types in a package set.
type stdlibTypes struct {
	// packages serves the decoded packages.
	packages inspector_domain.PackageSet
}

// Lookup finds a bundled package and decodes it on first use.
//
// Takes packagePath (string) which is the import path.
//
// Returns *inspector_dto.Package which is the shared read-only package, or nil.
// Returns bool which is false if the package is missing or cannot be decoded.
func (s *stdlibTypes) Lookup(ctx context.Context, packagePath string) (*inspector_dto.Package, bool) {
	return s.packages.Lookup(ctx, packagePath)
}

// Has reports whether a package is bundled at an import path without decoding it.
//
// Takes packagePath (string) which is the import path.
//
// Returns bool which is true when the package is bundled.
func (s *stdlibTypes) Has(packagePath string) bool {
	_, found := s.packages.Handle(packagePath)
	return found
}

// Paths yields the import path of every bundled package.
//
// Returns iter.Seq[string] which yields the paths in no fixed order.
func (s *stdlibTypes) Paths() iter.Seq[string] {
	return s.packages.Paths()
}

// FindTypeAcrossPackages finds the first usable declaration in import path order.
//
// Packages that fail to decode do not hide matches in other packages.
//
// Takes typeName (string) which is the unqualified type name.
//
// Returns packagePath (string) which is the declaring package's import path.
// Returns namedType (*inspector_dto.Type) which is the shared declaration, or nil.
// Returns found (bool) which reports whether a usable declaration was found.
func (s *stdlibTypes) FindTypeAcrossPackages(ctx context.Context, typeName string) (packagePath string, namedType *inspector_dto.Type, found bool) {
	declaring := make(map[string]*inspector_domain.PackageHandle)
	for candidatePath, handle := range s.packages.Handles() {
		if handle.HasNamedType(typeName) {
			declaring[candidatePath] = handle
		}
	}
	for _, candidatePath := range slices.Sorted(maps.Keys(declaring)) {
		pkg, ok := declaring[candidatePath].Package(ctx)
		if !ok {
			continue
		}
		if namedType, found = pkg.NamedTypes[typeName]; found {
			return candidatePath, namedType, true
		}
	}
	return "", nil, false
}

// Packages returns the underlying standard library package set.
//
// Returns inspector_domain.PackageSet which callers may share for read-only access.
func (s *stdlibTypes) Packages() inspector_domain.PackageSet {
	return s.packages
}

// newStdlibTypes exposes bundled packages to the WASM runtime.
//
// Takes packages (inspector_domain.PackageSet) which may decode packages on demand.
//
// Returns wasm_domain.StdlibTypes which shares the supplied package set.
func newStdlibTypes(packages inspector_domain.PackageSet) wasm_domain.StdlibTypes {
	return &stdlibTypes{packages: packages}
}

// WithLoadFunc sets a custom function to load the raw stdlib data. Use it for testing or
// when using a different data source.
//
// Takes loadFunction (func() ([]byte, error)) which provides the raw stdlib data.
//
// Returns StdlibLoaderOption which sets up the loader to use the custom load function.
func WithLoadFunc(loadFunction func() ([]byte, error)) StdlibLoaderOption {
	return func(l *stdlibLoader) {
		l.loadFunc = loadFunction
	}
}

// WithDecoder selects the decoder for the standard library bundle.
//
// Takes decodeFunction (func([]byte) (inspector_domain.PackageSet, error)) which opens
// the bundle and must support concurrent calls to Load.
//
// Returns StdlibLoaderOption which installs the decoder.
func WithDecoder(decodeFunction func([]byte) (inspector_domain.PackageSet, error)) StdlibLoaderOption {
	return func(l *stdlibLoader) {
		l.decoder = decodeFunction
	}
}

// NewStdlibLoader creates a new stdlib loader.
//
// Takes opts (...StdlibLoaderOption) which configures the loader behaviour.
//
// Returns wasm_domain.StdlibLoaderPort which is the configured loader ready for use.
func NewStdlibLoader(opts ...StdlibLoaderOption) wasm_domain.StdlibLoaderPort {
	l := &stdlibLoader{}

	for _, opt := range opts {
		opt(l)
	}

	return l
}
