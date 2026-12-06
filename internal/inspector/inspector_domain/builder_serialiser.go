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
	"go/token"
	"go/types"
	"sync"

	"golang.org/x/tools/go/packages"
	"piko.sh/goastutil"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/workbudget"
)

const (
	// registrationPackageDirectory is the module directory of the generated registration
	// package.
	registrationPackageDirectory = "dist"

	// initialMethodSetCacheSize is the starting capacity for the method set cache in each
	// encoder.
	initialMethodSetCacheSize = 256

	// initialPrimitiveGuardSize is the starting capacity for the primitive recursion guard
	// map in each encoder.
	initialPrimitiveGuardSize = 16

	// encodeBatchesPerSlot is roughly how many encoding batches each budget slot gets, so a
	// slot is released several times per encode.
	encodeBatchesPerSlot = 4

	// maxEncodeBatchSize caps the packages in one encoding batch, bounding how long one task
	// holds a slot.
	maxEncodeBatchSize = 64
)

// processedPackageResult is a small struct to pass results from worker goroutines back to
// the main aggregator.
type processedPackageResult struct {
	// Package holds the processed package data for storage in the type data map.
	Package *inspector_dto.Package
}

var (
	// getTextMarshalerInterface returns a lazily initialised interface type representing
	// encoding.TextMarshaler.
	getTextMarshalerInterface = sync.OnceValue(func() *types.Interface {
		return getMarshalerInterface("MarshalText")
	})

	// getJSONMarshalerInterface returns a lazily initialised interface type representing
	// encoding/json.Marshaler.
	getJSONMarshalerInterface = sync.OnceValue(func() *types.Interface {
		return getMarshalerInterface("MarshalJSON")
	})

	// encoderPool reuses encoder instances to reduce allocation pressure during type
	// information serialisation.
	encoderPool = sync.Pool{
		New: func() any {
			return &encoder{
				methodSetCache: make(map[types.Type]*types.MethodSet, initialMethodSetCacheSize),
				primitiveGuard: make(map[types.Type]bool, initialPrimitiveGuardSize),
				allPackages:    nil,
				arena:          nil,
				sources:        declarationSources{},
			}
		},
	}

	// pikoSpecialTypes is a lookup map for known Piko types that have dedicated,
	// high-performance formatters in the runtime.
	pikoSpecialTypes = map[string]bool{
		"piko.sh/piko/wdk/maths.Money":   true,
		"piko.sh/piko/wdk/maths.Decimal": true,
		"piko.sh/piko/wdk/maths.BigInt":  true,
	}
)

// encodingPipeline manages the state and execution of concurrent package processing. It
// encapsulates the batching and the budgeted tasks, allowing the main extractAndEncode
// function to remain a simple, high-level orchestrator.
type encodingPipeline struct {
	// budget supplies the encoding tasks' slots, or nil to keep a GOMAXPROCS limit.
	budget *workbudget.Budget

	// allPackages holds all parsed packages keyed by path for cross-package lookups.
	allPackages map[string]*packages.Package

	// results is the channel that receives processed package data from workers.
	results chan processedPackageResult

	// targets lists the packages to encode, each at most once.
	targets []*packages.Package
}

// run encodes packages in bounded batches and waits for all batches to finish.
//
// Returns error when any task fails or the context ends.
func (p *encodingPipeline) run(ctx context.Context) error {
	group, groupCtx := p.budget.NewGroup(ctx)
	for _, batch := range p.batches() {
		group.Go(groupCtx, func(taskCtx context.Context) error {
			return p.encodeBatch(taskCtx, batch)
		})
	}
	err := group.Wait()
	close(p.results)
	return err
}

// encodeBatch encodes one batch of packages with a single encoder.
//
// Takes batch ([]*packages.Package) which holds the packages to encode.
//
// Returns error when the context ends before the batch is done.
func (p *encodingPipeline) encodeBatch(ctx context.Context, batch []*packages.Package) error {
	s := getEncoder(p.allPackages, len(batch))
	defer putEncoder(s)

	for _, pkg := range batch {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		processedPackage := s.processSinglePackage(pkg)
		if processedPackage != nil {
			p.results <- processedPackageResult{Package: processedPackage}
		}
	}
	return nil
}

// batches splits the packages into encoding batches, about encodeBatchesPerSlot per
// budget slot and at most maxEncodeBatchSize packages each.
//
// Returns [][]*packages.Package which holds every package exactly once.
func (p *encodingPipeline) batches() [][]*packages.Package {
	slots := p.budget.Capacity()
	if slots == 0 {
		slots = workbudget.DefaultCapacity()
	}
	size := min(maxEncodeBatchSize, max(1, len(p.targets)/(slots*encodeBatchesPerSlot)))

	batches := make([][]*packages.Package, 0, len(p.targets)/size+1)
	current := make([]*packages.Package, 0, size)
	for _, pkg := range p.targets {
		current = append(current, pkg)
		if len(current) == size {
			batches = append(batches, current)
			current = make([]*packages.Package, 0, size)
		}
	}
	if len(current) > 0 {
		batches = append(batches, current)
	}
	return batches
}

// collectPackages drains the results channel into a map keyed by package path.
//
// Returns map[string]*inspector_dto.Package which holds every encoded package.
func (p *encodingPipeline) collectPackages() map[string]*inspector_dto.Package {
	encoded := make(map[string]*inspector_dto.Package, len(p.targets))
	for result := range p.results {
		encoded[result.Package.Path] = result.Package
	}
	return encoded
}

// ExtractAndEncodeForTest provides an exported wrapper for white-box testing of the
// encoding logic.
//
// Takes loadedPackages ([]*packages.Package) which contains the parsed Go packages to
// process.
// Takes moduleName (string) which is the user's module path for filtering internal
// packages from external dependencies. Pass empty string to disable filtering.
//
// Returns *inspector_dto.TypeData which holds the extracted type information.
// Returns error when extraction or encoding fails.
func ExtractAndEncodeForTest(ctx context.Context, loadedPackages []*packages.Package, moduleName string) (*inspector_dto.TypeData, error) {
	return extractAndEncode(ctx, nil, loadedPackages, moduleName)
}

// getEncoder retrieves an encoder from the pool and sets it up for use.
//
// Takes allPackages (map[string]*packages.Package) which provides the parsed packages for
// cross-reference lookups.
// Takes batchPackages (int) which sizes the arena for the batch it encodes.
//
// Returns *encoder which is ready for use with the given packages.
func getEncoder(allPackages map[string]*packages.Package, batchPackages int) *encoder {
	s, ok := encoderPool.Get().(*encoder)
	if !ok {
		s = &encoder{
			methodSetCache: make(map[types.Type]*types.MethodSet, initialMethodSetCacheSize),
			primitiveGuard: make(map[types.Type]bool, initialPrimitiveGuardSize),
			allPackages:    nil,
			arena:          nil,
			sources:        declarationSources{},
		}
	}
	s.allPackages = allPackages
	s.arena = newEncoderArena(batchPackages)
	return s
}

// putEncoder resets the encoder and returns it to the pool.
//
// Takes s (*encoder) which is the encoder to reset and return.
func putEncoder(s *encoder) {
	s.allPackages = nil
	s.arena = nil
	s.sources.release()
	clear(s.methodSetCache)
	clear(s.primitiveGuard)
	encoderPool.Put(s)
}

// extractAndEncode converts live package data into an encodable DTO format. It
// orchestrates a concurrent encoding pipeline.
//
// Takes budget (*workbudget.Budget) which supplies the encoding tasks' slots, or nil to
// keep a GOMAXPROCS limit.
// Takes loadedPackages ([]*packages.Package) which provides the loaded Go packages to
// process.
// Takes moduleName (string) which is the user's module path for filtering internal
// packages from external dependencies.
//
// Returns *inspector_dto.TypeData which contains the encoded type information for all
// discovered packages.
// Returns error when completing a partial package or the encoding pipeline fails.
func extractAndEncode(
	ctx context.Context,
	budget *workbudget.Budget,
	loadedPackages []*packages.Package,
	moduleName string,
) (*inspector_dto.TypeData, error) {
	allPackages := discoverAllPackages(loadedPackages, moduleName)
	if len(allPackages) == 0 {
		return &inspector_dto.TypeData{
			Packages:      make(map[string]*inspector_dto.Package),
			FileToPackage: make(map[string]string),
		}, nil
	}

	targets := make([]*packages.Package, 0, len(allPackages))
	for _, pkg := range allPackages {
		targets = append(targets, pkg)
	}
	encoded, err := encodeCompleting(ctx, budget, allPackages, targets)
	if err != nil {
		return nil, err
	}
	return typeDataFromPackages(encoded), nil
}

// encodePackages encodes a subset of the discovered packages, resolving cross-package
// lookups against every discovered package exactly as a whole-closure encode does. A
// partial package is completed from its export data first.
//
// Takes budget (*workbudget.Budget) which supplies the encoding tasks' slots, or nil to
// keep a GOMAXPROCS limit.
// Takes allPackages (map[string]*packages.Package) which holds every discovered package.
// Takes targets ([]*packages.Package) which lists the packages to encode.
//
// Returns map[string]*inspector_dto.Package which maps each encoded package's path to its
// encoding.
// Returns error when the encoding pipeline fails to run.
func encodePackages(
	ctx context.Context,
	budget *workbudget.Budget,
	allPackages map[string]*packages.Package,
	targets []*packages.Package,
) (map[string]*inspector_dto.Package, error) {
	return encodeCompleting(ctx, budget, allPackages, targets)
}

// typeDataFromPackages wraps encoded packages in a TypeData and maps every file with
// imports to its package.
//
// Takes encoded (map[string]*inspector_dto.Package) which holds the packages.
//
// Returns *inspector_dto.TypeData which holds the packages and their file mapping.
func typeDataFromPackages(encoded map[string]*inspector_dto.Package) *inspector_dto.TypeData {
	typeData := &inspector_dto.TypeData{
		Packages:      encoded,
		FileToPackage: make(map[string]string),
	}
	for _, pkg := range encoded {
		for filePath := range pkg.FileImports {
			typeData.FileToPackage[filePath] = pkg.Path
		}
	}
	return typeData
}

// newEncodingPipeline creates and initialises a new encoding pipeline.
//
// Takes budget (*workbudget.Budget) which supplies the encoding tasks' slots.
// Takes allPackages (map[string]*packages.Package) which provides the packages for
// cross-package lookups.
// Takes targets ([]*packages.Package) which lists the packages to encode.
//
// Returns *encodingPipeline which is the initialised pipeline ready for use.
func newEncodingPipeline(budget *workbudget.Budget, allPackages map[string]*packages.Package, targets []*packages.Package) *encodingPipeline {
	return &encodingPipeline{
		budget:      budget,
		allPackages: allPackages,
		targets:     targets,
		results:     make(chan processedPackageResult, len(targets)),
	}
}

// isRegistrationPackage identifies the generated dist registration package, whose imports
// are traversed without encoding the package itself.
//
// Takes packagePath (string) which is the package's import path.
// Takes moduleName (string) which is the user module path.
//
// Returns bool which is true for the registration package.
func isRegistrationPackage(packagePath, moduleName string) bool {
	return moduleName != "" && packagePath == moduleName+"/"+registrationPackageDirectory
}

// discoverAllPackages finds all unique packages by searching the dependency graph
// starting from the given packages. It skips internal packages from external modules that
// the user's code cannot import.
//
// Takes initialPackages ([]*packages.Package) which provides the starting packages from
// which to discover all dependencies.
// Takes moduleName (string) which is the user's module path for filtering internal
// packages. When empty, no filtering is done.
//
// Returns map[string]*packages.Package which maps package paths to their package objects
// for all discovered packages.
func discoverAllPackages(initialPackages []*packages.Package, moduleName string) map[string]*packages.Package {
	allPackages := make(map[string]*packages.Package, len(initialPackages)*2)
	seen := make(map[string]struct{}, len(initialPackages)*2)
	queue := make([]*packages.Package, 0, len(initialPackages))
	queue = append(queue, initialPackages...)

	for len(queue) > 0 {
		pkg := queue[0]
		queue = queue[1:]

		if _, ok := seen[pkg.PkgPath]; ok {
			continue
		}
		seen[pkg.PkgPath] = struct{}{}

		if moduleName != "" && !goastutil.ShouldIncludeInternalPackage(moduleName, pkg.PkgPath, pkg.Module != nil) {
			continue
		}

		if !isRegistrationPackage(pkg.PkgPath, moduleName) {
			allPackages[pkg.PkgPath] = pkg
		}

		for _, importedPackage := range pkg.Imports {
			if _, ok := seen[importedPackage.PkgPath]; !ok {
				queue = append(queue, importedPackage)
			}
		}
	}
	return allPackages
}

// getMarshalerInterface constructs a types.Interface for a marshaler method.
//
// Takes methodName (string) which specifies the name of the marshal method.
//
// Returns *types.Interface which defines an interface with a single method that takes no
// arguments and returns ([]byte, error).
func getMarshalerInterface(methodName string) *types.Interface {
	byteSliceType := types.NewSlice(types.Typ[types.Uint8])
	errorType := types.Universe.Lookup("error").Type()
	marshalMethod := types.NewFunc(token.NoPos, nil, methodName,
		types.NewSignatureType(nil, nil, nil, nil,
			types.NewTuple(
				types.NewVar(token.NoPos, nil, "", byteSliceType),
				types.NewVar(token.NoPos, nil, "", errorType),
			), false),
	)
	return types.NewInterfaceType([]*types.Func{marshalMethod}, nil).Complete()
}
