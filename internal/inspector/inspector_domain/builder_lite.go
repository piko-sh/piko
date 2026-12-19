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
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"time"

	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

// LiteBuilder derives type information from user source and the bundled standard library
// without type-checking.
//
// Each build returns a fresh overlay on the shared immutable standard library. It omits
// generics, embedded fields, interfaces, methods, type aliases, channel types and
// function types.
type LiteBuilder struct {
	// stdlibLayer is the embedded standard library, shared by every build.
	stdlibLayer *TypeLayer

	// registry resolves standard library references and is read-only after construction.
	registry *typeRegistry

	// config holds the settings for type extraction and querying.
	config inspector_dto.Config
}

// LiteBuild combines the current overlay with the shared standard library.
type LiteBuild struct {
	// overlay holds the packages parsed from the build's sources.
	overlay *TypeLayer

	// packages stacks the overlay layer over the standard library layer.
	packages *stackedPackageSet

	// querier answers type queries over packages.
	querier *TypeQuerier
}

// Packages returns the build's packages, which callers must treat as read-only.
//
// Returns PackageSet which serves the standard library and overlay packages.
func (b *LiteBuild) Packages() PackageSet {
	return b.packages
}

// TypeData materialises every package in the build into new type data.
//
// Returns *inspector_dto.TypeData which holds the standard library and overlay packages.
// Returns error when the context ends before every package is materialised.
func (b *LiteBuild) TypeData(ctx context.Context) (*inspector_dto.TypeData, error) {
	return MaterialiseTypeData(ctx, b.packages)
}

// Querier returns the querier over the build's type data.
//
// Returns *TypeQuerier which answers type queries.
func (b *LiteBuild) Querier() *TypeQuerier {
	return b.querier
}

// typeRegistry resolves standard library types and loads each referenced package on
// demand.
type typeRegistry struct {
	// packages serves the standard library packages.
	packages PackageSet
}

// HasType checks the package's type names without decoding the package.
//
// Takes packagePath (string) which specifies the import path of the package.
// Takes typeName (string) which specifies the name of the type to find.
//
// Returns bool which is true if the package declares the type.
func (r *typeRegistry) HasType(packagePath, typeName string) bool {
	handle, ok := r.packages.Handle(packagePath)
	if !ok || handle == nil {
		return false
	}
	return handle.HasNamedType(typeName)
}

// LookupType finds a type by package path and type name.
//
// Takes packagePath (string) which specifies the import path of the package.
// Takes typeName (string) which specifies the name of the type to find.
//
// Returns *inspector_dto.Type which is the type definition if found.
// Returns bool which is true if the type was found.
func (r *typeRegistry) LookupType(ctx context.Context, packagePath, typeName string) (*inspector_dto.Type, bool) {
	pkg, ok := r.packages.Lookup(ctx, packagePath)
	if !ok {
		return nil, false
	}
	typ, ok := pkg.NamedTypes[typeName]
	return typ, ok
}

// LookupPackage finds a package by its import path.
//
// Takes packagePath (string) which is the import path to look up.
//
// Returns *inspector_dto.Package which is the package if found.
// Returns bool which is true if the package was found.
func (r *typeRegistry) LookupPackage(ctx context.Context, packagePath string) (*inspector_dto.Package, bool) {
	return r.packages.Lookup(ctx, packagePath)
}

// NewLiteBuilder creates a new lite builder with pre-bundled stdlib types.
//
// Takes stdlibData (*inspector_dto.TypeData) which provides pre-built standard library
// type information. The builder never modifies it.
// Takes config (inspector_dto.Config) which specifies the builder settings.
//
// Returns *LiteBuilder which is ready to build.
// Returns error when stdlibData is nil.
func NewLiteBuilder(stdlibData *inspector_dto.TypeData, config inspector_dto.Config) (*LiteBuilder, error) {
	return newLiteBuilder(standardLibraryPackages(stdlibData), config, nil)
}

// NewLiteBuilderFromPackages creates a lite builder that shares standard library package
// handles.
//
// Takes stdlib (PackageSet) which provides read-only standard library types.
// Takes config (inspector_dto.Config) which specifies the builder settings.
//
// Returns *LiteBuilder which can build overlays without decoding every package.
// Returns error when stdlib is nil.
func NewLiteBuilderFromPackages(stdlib PackageSet, config inspector_dto.Config) (*LiteBuilder, error) {
	return newLiteBuilder(layerPackageSetOf(stdlib), config, nil)
}

// Build parses the source files and overlays their types on the standard library.
//
// The builder logs and skips files with syntax errors.
//
// Takes sources (map[string][]byte) which maps file paths to Go source.
//
// Returns *LiteBuild which provides the combined package set and its querier.
// Returns error when cancellation interrupts parsing or type extraction fails.
func (b *LiteBuilder) Build(ctx context.Context, sources map[string][]byte) (*LiteBuild, error) {
	ctx, span, l := log.Span(ctx, "LiteBuilder.Build",
		logger_domain.Int("source_count", len(sources)),
	)
	defer span.End()

	startTime := time.Now()
	l.Internal(ctx, "Starting lite build...")

	fileSet := token.NewFileSet()
	parsedFiles, err := parseLiteSources(ctx, fileSet, sources)
	if err != nil {
		return nil, fmt.Errorf("failed to parse sources: %w", err)
	}

	userPackages, err := newLiteTypeExtractor(fileSet, b.registry, b.config).ExtractFromFiles(ctx, parsedFiles)
	if err != nil {
		return nil, fmt.Errorf("failed to extract types: %w", err)
	}

	overlay := newTypeLayer(layerLiteOverlay, "lite-overlay", userPackages, b.stdlibLayer.partials.counters)
	stacked := stackLayers(b.stdlibLayer, overlay)
	querier := newTypeQuerierFromPackages(parsedFiles, stacked, b.config)
	querier.layers = newQuerierLayers(b.stdlibLayer, overlay)

	l.Internal(ctx, "Lite build complete",
		logger_domain.Int("user_package_count", len(userPackages)),
		logger_domain.Int("total_package_count", stacked.Len()),
		logger_domain.Int64("duration_ms", time.Since(startTime).Milliseconds()),
	)

	return &LiteBuild{overlay: overlay, packages: stacked, querier: querier}, nil
}

// liteBuildError represents an error from lite building. It implements error and gives
// context about which construct was not supported.
type liteBuildError struct {
	// Construct names the unsupported Go language construct, such as "embedded field" or
	// "generic type".
	Construct string

	// TypeName is the type where the error occurred; empty if not applicable.
	TypeName string

	// FilePath is the path to the file that contains the error.
	FilePath string

	// Message holds extra error details added after the position.
	Message string

	// Pos is the source file position; invalid if the location is not known.
	Pos token.Position
}

// Error implements the error interface.
//
// Returns string which contains the construct name, optional type name, file path with
// line number, and an optional message.
func (e *liteBuildError) Error() string {
	var builder strings.Builder
	builder.WriteString("lite mode: ")
	builder.WriteString(e.Construct)
	builder.WriteString(" not supported")
	if e.TypeName != "" {
		builder.WriteString(" in type ")
		builder.WriteString(e.TypeName)
	}
	if e.FilePath != "" {
		builder.WriteString(" (")
		builder.WriteString(e.FilePath)
		if e.Pos.IsValid() {
			builder.WriteString(":")
			_, _ = fmt.Fprintf(&builder, "%d", e.Pos.Line)
		}
		builder.WriteString(")")
	}
	if e.Message != "" {
		builder.WriteString(": ")
		builder.WriteString(e.Message)
	}
	return builder.String()
}

// standardLibraryPackages wraps standard library type data in a layer set.
//
// Takes stdlibData (*inspector_dto.TypeData) which provides the types, or nil.
//
// Returns *layerPackageSet which serves the types, or nil when stdlibData is nil.
func standardLibraryPackages(stdlibData *inspector_dto.TypeData) *layerPackageSet {
	if stdlibData == nil {
		return nil
	}
	return newLayerPackageSetFromTypeData(stdlibData)
}

// layerPackageSetOf returns a package set as a layer set, sharing it when it already is
// one and otherwise copying its handles and file mapping without materialising packages.
//
// Takes packages (PackageSet) which is the set, or nil.
//
// Returns *layerPackageSet which serves the same handles, or nil when packages is nil.
func layerPackageSetOf(packages PackageSet) *layerPackageSet {
	if packages == nil {
		return nil
	}
	if layer, ok := packages.(*layerPackageSet); ok {
		return layer
	}
	handles := make(map[string]*PackageHandle, packages.Len())
	fileToPackage := make(map[string]string)
	for packagePath, handle := range packages.Handles() {
		handles[packagePath] = handle
		if handle == nil {
			continue
		}
		for filePath := range handle.FilePaths() {
			if owner, found := packages.PackageForFile(filePath); found {
				fileToPackage[filePath] = owner
			}
		}
	}
	return newLayerPackageSetFromHandles(handles, fileToPackage)
}

// newLiteBuilder creates a lite builder whose standard library layer counts its index
// partial builds.
//
// Takes stdlib (*layerPackageSet) which provides the standard library types.
// Takes config (inspector_dto.Config) which specifies the builder settings.
// Takes counters (*typeLayerCounters) which counts index partial builds, or nil to count
// nothing.
//
// Returns *LiteBuilder which is ready to build.
// Returns error when stdlib is nil.
func newLiteBuilder(stdlib *layerPackageSet, config inspector_dto.Config, counters *typeLayerCounters) (*LiteBuilder, error) {
	if stdlib == nil {
		return nil, errLiteStandardLibraryMissing
	}
	return &LiteBuilder{
		stdlibLayer: newTypeLayerFromPackageSet(layerLiteStandardLibrary, "lite-stdlib", stdlib, counters),
		registry:    newTypeRegistry(stdlib),
		config:      config,
	}, nil
}

// parseLiteSources parses all source files into ASTs, skipping files that fail to parse.
//
// Takes fileSet (*token.FileSet) which records the build's positions.
// Takes sources (map[string][]byte) which maps file paths to their content.
//
// Returns map[string]*ast.File which maps file paths to their parsed ASTs.
// Returns error when the context is cancelled.
func parseLiteSources(ctx context.Context, fileSet *token.FileSet, sources map[string][]byte) (map[string]*ast.File, error) {
	ctx, l := logger_domain.From(ctx, log)
	parsedFiles := make(map[string]*ast.File, len(sources))

	for path, content := range sources {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		file, err := parser.ParseFile(fileSet, path, content, parser.ParseComments)
		if err != nil {
			l.Warn(ctx, "Failed to parse source file",
				logger_domain.String("path", path),
				logger_domain.Error(err),
			)
			continue
		}
		parsedFiles[path] = file
	}

	return parsedFiles, nil
}

// newTypeRegistry creates a registry over a shared package set.
//
// Takes data (PackageSet) which supplies the standard library packages.
//
// Returns *typeRegistry which can check for a type without decoding its package.
func newTypeRegistry(data PackageSet) *typeRegistry {
	return &typeRegistry{packages: data}
}

// newLiteBuildError creates a new liteBuildError.
//
// Takes construct (string) which specifies the type of Go construct.
// Takes typeName (string) which specifies the name of the type involved.
// Takes filePath (string) which specifies the path to the source file.
// Takes position (token.Position) which specifies the position in the source.
// Takes message (string) which specifies the error message.
//
// Returns *liteBuildError which is the constructed error instance.
func newLiteBuildError(construct, typeName, filePath string, position token.Position, message string) *liteBuildError {
	return &liteBuildError{
		Construct: construct,
		TypeName:  typeName,
		FilePath:  filePath,
		Pos:       position,
		Message:   message,
	}
}
