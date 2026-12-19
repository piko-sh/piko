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

package annotator_domain

import (
	"context"
	goast "go/ast"
	"iter"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/component/component_dto"
	"piko.sh/piko/internal/cssinliner"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

// AnnotatorPort defines the interface for annotating Piko templates and projects.
type AnnotatorPort interface {
	// AnnotateProject processes entry points and generates annotations for a project.
	// Actions are auto-discovered from the actions/ directory.
	//
	// Takes entryPoints ([]annotator_dto.EntryPoint) which specifies the starting points for
	// annotation.
	// Takes opts (...AnnotationOption) which configures annotation behaviour.
	//
	// Returns *annotator_dto.ProjectAnnotationResult which contains the generated
	// annotations.
	// Returns *CompilationLogStore which holds compilation logs from the process.
	// Returns error when annotation fails.
	AnnotateProject(
		ctx context.Context,
		entryPoints []annotator_dto.EntryPoint,
		opts ...AnnotationOption,
	) (*annotator_dto.ProjectAnnotationResult, *CompilationLogStore, error)

	// AnnotateProjectWithCachedIntrospection annotates a project using cached type
	// information.
	//
	// Cached arguments are unchanged; updated components are refreshed into a fork.
	//
	// Takes cachedComponentGraph (*annotator_dto.ComponentGraph) which contains the
	// component relationships from a previous build.
	// Takes cachedVirtualModule (*annotator_dto.VirtualModule) which holds the cached module
	// structure with ActionManifest for action auto-discovery.
	// Takes cachedTypeResolver (*TypeResolver) which provides previously resolved type
	// information.
	// Takes opts (...AnnotationOption) which configures annotation behaviour.
	//
	// The cached arguments are never written to; changed components are refreshed into a
	// fork.
	//
	// Returns *annotator_dto.ProjectAnnotationResult which contains the annotated project
	// data.
	// Returns *IntrospectionSnapshot which is the cached state or refreshed fork that
	// callers may cache. It is nil when refresh fails.
	// Returns *CompilationLogStore which holds compilation messages and warnings.
	// Returns error when annotation fails.
	AnnotateProjectWithCachedIntrospection(
		ctx context.Context,
		cachedComponentGraph *annotator_dto.ComponentGraph,
		cachedVirtualModule *annotator_dto.VirtualModule,
		cachedTypeResolver *TypeResolver,
		opts ...AnnotationOption,
	) (*annotator_dto.ProjectAnnotationResult, *IntrospectionSnapshot, *CompilationLogStore, error)

	// RunPhase1IntrospectionAndAnnotate runs the full two-phase annotation pipeline and
	// returns both introspection and annotation results.
	//
	// The introspection results can be cached by the coordinator to Tier 1. Actions are
	// auto-discovered from the actions/ directory.
	//
	// Takes entryPoints ([]annotator_dto.EntryPoint) which specifies the code locations to
	// analyse.
	// Takes opts (...AnnotationOption) which configures the annotation behaviour.
	//
	// Returns *Phase1Result which contains both introspection and annotation data. Each call
	// returns a result the caller owns and may complete, never one shared with another call.
	// Returns error when the pipeline fails.
	RunPhase1IntrospectionAndAnnotate(
		ctx context.Context,
		entryPoints []annotator_dto.EntryPoint,
		opts ...AnnotationOption,
	) (*Phase1Result, error)
}

// ActionInfoProvider provides information about an action, such as its HTTP method.
type ActionInfoProvider interface {
	// Method returns the HTTP method for this request.
	//
	// Returns string which is the HTTP method (for example, GET, POST, or PUT).
	Method() string
}

// ActionParamProvider extends ActionInfoProvider with parameter type information,
// enabling argument validation against the action's Call method signature.
// Implementations that satisfy it will have their arguments validated at annotation time.
type ActionParamProvider interface {
	// GetCallParamTypes returns the parameter types of the action's Call method.
	//
	// Returns []annotator_dto.ActionTypeInfo which describes each parameter.
	// Returns nil or empty slice if the action takes no parameters.
	GetCallParamTypes() []annotator_dto.ActionTypeInfo
}

// FSReaderPort defines the contract for a file system reader, abstracting I/O.
type FSReaderPort = cssinliner.FSReaderPort

// ComponentRegistryPort defines the contract for looking up registered PKC components.
// This port allows the annotator to check if a tag name is a known component without
// depending directly on the component domain package.
type ComponentRegistryPort interface {
	// IsRegistered checks whether a tag name is a known registered component. The lookup is
	// case-insensitive.
	//
	// Takes tagName (string) which is the tag name to check.
	//
	// Returns bool which is true if the tag name is registered, false otherwise.
	IsRegistered(tagName string) bool

	// All returns every registered component. The annotation configuration key lists their
	// tags.
	//
	// Returns []component_dto.ComponentDefinition which lists the components.
	All() []component_dto.ComponentDefinition
}

// ComponentCachePort defines the contract for a cache that stores the results of parsing
// individual .pk component files.
type ComponentCachePort interface {
	// GetOrSet retrieves a parsed component from the cache, or executes the loader function
	// exactly once on a cache miss, stores the result, and returns it to all callers. This
	// provides built-in protection against cache stampedes.
	//
	// Takes key (string) which identifies the cached component.
	// Takes loader (func) which fetches the component on a cache miss.
	//
	// Returns *ParsedComponent which is the cached or freshly loaded component.
	// Returns error when the loader fails or the context is cancelled.
	GetOrSet(
		ctx context.Context,
		key string,
		loader func(ctx context.Context) (*annotator_dto.ParsedComponent, error),
	) (*annotator_dto.ParsedComponent, error)

	// Clear removes all entries from the cache.
	Clear(ctx context.Context)

	// Sweep replaces each cached component with the callback result, removing the entry if
	// the callback returns nil.
	//
	// Takes sweep (func(key string, component *annotator_dto.ParsedComponent)
	// *annotator_dto.ParsedComponent) which receives each entry's key and component. It must
	// not call the cache.
	Sweep(ctx context.Context, sweep func(key string, component *annotator_dto.ParsedComponent) *annotator_dto.ParsedComponent)
}

// PackageLookup finds packages by import path or by the types they declare.
type PackageLookup interface {
	// LookupPackage looks up a package by import path.
	//
	// Takes packagePath (string) which is the import path.
	//
	// Returns *inspector_dto.Package which points to the same package on every lookup of the
	// path.
	// Returns bool which is false when the build has no usable package at the path.
	LookupPackage(ctx context.Context, packagePath string) (*inspector_dto.Package, bool)

	// FindPackageDefiningType returns the smallest import path whose package has the given
	// name and declares the given type.
	//
	// Takes packageName (string) which is the package name to match.
	// Takes typeName (string) which is the type the package must declare.
	//
	// Returns string which is the matching import path.
	// Returns bool which is false when no package matches.
	FindPackageDefiningType(ctx context.Context, packageName, typeName string) (string, bool)

	// PackagesDeclaringType yields the import path and package name of every package that
	// declares the given type.
	//
	// Takes typeName (string) which is the type the package must declare.
	//
	// Returns iter.Seq2[string, string] which yields import paths and package names in no
	// fixed order.
	PackagesDeclaringType(typeName string) iter.Seq2[string, string]
}

// TypeInspectorPort provides type query capabilities for semantic analysis. It abstracts
// inspector_domain.TypeQuerier to enable unit testing of type resolution logic without
// requiring the full type inspection infrastructure.
type TypeInspectorPort interface {
	PackageLookup

	// ResolveToUnderlyingAST resolves a type expression to its underlying AST form. For type
	// aliases, this follows the chain to the actual underlying type.
	//
	// Takes typeExpr (goast.Expr) which is the type expression to resolve.
	// Takes currentFilePath (string) which is the file path for context.
	//
	// Returns goast.Expr which is the underlying type expression.
	ResolveToUnderlyingAST(ctx context.Context, typeExpr goast.Expr, currentFilePath string) goast.Expr

	// ResolveToUnderlyingASTWithContext resolves a type expression and returns both the
	// underlying AST and the file path where the type is defined.
	//
	// Takes typeExpr (goast.Expr) which is the type expression to resolve.
	// Takes currentFilePath (string) which is the file path for context.
	//
	// Returns goast.Expr which is the underlying type expression.
	// Returns string which is the file path where the type is defined.
	ResolveToUnderlyingASTWithContext(ctx context.Context, typeExpr goast.Expr, currentFilePath string) (goast.Expr, string)

	// ResolveExprToNamedType resolves a type expression to its named type DTO.
	//
	// Takes typeExpr (goast.Expr) which is the type expression to resolve.
	// Takes importerPackagePath (string) which is the package path of the importer.
	// Takes importerFilePath (string) which is the file path of the importer.
	//
	// Returns *inspector_dto.Type which is the resolved type DTO.
	// Returns string which is the package name.
	ResolveExprToNamedType(ctx context.Context, typeExpr goast.Expr, importerPackagePath, importerFilePath string) (*inspector_dto.Type, string)

	// ResolveExprToNamedTypeWithMemoization resolves a type expression to its named type DTO
	// with memoization for performance.
	//
	// Takes typeExpr (goast.Expr) which is the type expression to resolve.
	// Takes importerPackagePath (string) which is the package path of the importer.
	// Takes importerFilePath (string) which is the file path of the importer.
	//
	// Returns *inspector_dto.Type which is the resolved type DTO.
	// Returns string which is the package name.
	ResolveExprToNamedTypeWithMemoization(ctx context.Context, typeExpr goast.Expr, importerPackagePath, importerFilePath string) (*inspector_dto.Type, string)

	// ResolveCanonicalNamedType resolves a type expression to its named type DTO from the
	// canonical type string recorded with it, without consulting any import alias.
	//
	// Takes expression (goast.Expr) which is the alias-qualified type expression.
	// Takes canonical (string) which is the canonical type string recorded with it.
	//
	// Returns *inspector_dto.Type which is the named type, or nil for a predeclared type.
	// Returns string which is the package qualifier written in the expression.
	// Returns bool which is false when the canonical string cannot vouch for the expression,
	// so the caller resolves it from its source file instead.
	ResolveCanonicalNamedType(ctx context.Context, expression goast.Expr, canonical string) (*inspector_dto.Type, string, bool)

	// LookupCanonical returns the named type a canonical type string names.
	//
	// Takes canonical (string) which is a canonical type string from the type data.
	//
	// Returns *inspector_dto.Type which is the declared type, or nil when the string names
	// no known named type.
	LookupCanonical(ctx context.Context, canonical string) *inspector_dto.Type

	// CanonicalTypeStringOf builds the canonical type string of a type expression written in
	// user source, resolving each import alias once from the file's imports.
	//
	// Takes expression (goast.Expr) which is the type expression as written.
	// Takes importerPackagePath (string) which is the package it is written in.
	// Takes importerFilePath (string) which is the file it is written in.
	//
	// Returns string which is the canonical type string, or empty when it cannot be built.
	CanonicalTypeStringOf(ctx context.Context, expression goast.Expr, importerPackagePath, importerFilePath string) string

	// ResolveCanonicalUnderlyingAST returns a type expression unchanged when its canonical
	// identity shows that alias resolution has nothing to do.
	//
	// Takes expression (goast.Expr) which is the alias-qualified type expression.
	// Takes canonical (string) which is the canonical type string recorded with it.
	//
	// Returns goast.Expr which is the expression.
	// Returns bool which is false when the canonical string cannot vouch for it.
	ResolveCanonicalUnderlyingAST(ctx context.Context, expression goast.Expr, canonical string) (goast.Expr, bool)

	// ResolveCanonicalUnderlyingASTWithContext is ResolveCanonicalUnderlyingAST that also
	// returns the file context the expression should be read in.
	//
	// Takes expression (goast.Expr) which is the alias-qualified type expression.
	// Takes canonical (string) which is the canonical type string recorded with it.
	// Takes importerFilePath (string) which is the file the expression was resolved from.
	//
	// Returns goast.Expr which is the expression.
	// Returns string which is the file context.
	// Returns bool which is false when the canonical string cannot vouch for it.
	ResolveCanonicalUnderlyingASTWithContext(ctx context.Context, expression goast.Expr, canonical, importerFilePath string) (goast.Expr, string, bool)

	// GetImportsForFile returns the import map for a specific file.
	//
	// Takes packagePath (string) which is the package path.
	// Takes filePath (string) which is the file path.
	//
	// Returns map[string]string which maps import aliases to canonical paths.
	GetImportsForFile(ctx context.Context, packagePath, filePath string) map[string]string

	// ResolvePackageAlias resolves a package alias to its canonical import path.
	//
	// Takes alias (string) which is the package alias to resolve.
	// Takes importerPackagePath (string) which is the package path of the importer.
	// Takes importerFilePath (string) which is the file path of the importer.
	//
	// Returns string which is the canonical package path.
	ResolvePackageAlias(ctx context.Context, alias, importerPackagePath, importerFilePath string) string

	// GetFilesForPackage returns all file paths for a given package.
	//
	// Takes packagePath (string) which is the package path.
	//
	// Returns []string which contains the file paths in the package.
	GetFilesForPackage(ctx context.Context, packagePath string) []string

	// PackagePathForFile returns the package path for a given file.
	//
	// Takes filePath (string) which is the file path.
	//
	// Returns string which is the package path containing the file.
	PackagePathForFile(filePath string) string

	// FindFuncSignature finds the signature of a package-level function.
	//
	// Takes packageAlias (string) which is the package alias.
	// Takes functionName (string) which is the function name.
	// Takes importerPackagePath (string) which is the package path of the importer.
	// Takes importerFilePath (string) which is the file path of the importer.
	//
	// Returns *inspector_dto.FunctionSignature which is the function signature, or nil if
	// not found.
	FindFuncSignature(ctx context.Context, packageAlias, functionName, importerPackagePath, importerFilePath string) *inspector_dto.FunctionSignature

	// FindPackageVariable finds a package-level variable by name.
	//
	// Takes packageAlias (string) which is the package alias.
	// Takes varName (string) which is the variable name.
	// Takes importerPackagePath (string) which is the package path of the importer.
	// Takes importerFilePath (string) which is the file path of the importer.
	//
	// Returns *inspector_dto.Variable which is the variable information, or nil if not
	// found.
	FindPackageVariable(ctx context.Context, packageAlias, varName, importerPackagePath, importerFilePath string) *inspector_dto.Variable

	// FindFieldInfo finds information about a struct field.
	//
	// Takes typeExpr (goast.Expr) which is the struct type expression.
	// Takes fieldName (string) which is the field name.
	// Takes packagePath (string) which is the package path.
	// Takes filePath (string) which is the file path.
	//
	// Returns *inspector_dto.FieldInfo which is the field information, or nil if not found.
	FindFieldInfo(ctx context.Context, typeExpr goast.Expr, fieldName, packagePath, filePath string) *inspector_dto.FieldInfo

	// FindFieldInfoCanonical finds a field on a type, reading the type's declaring package
	// from its canonical identity when that identity vouches for the expression.
	//
	// Takes typeExpr (goast.Expr) which is the struct type expression.
	// Takes canonical (string) which is the canonical type string of typeExpr, or empty.
	// Takes fieldName (string) which is the field name.
	// Takes packagePath (string) which is the importer's package path.
	// Takes filePath (string) which is the importer's file path.
	//
	// Returns *inspector_dto.FieldInfo which is the field information, or nil if not found.
	FindFieldInfoCanonical(ctx context.Context, typeExpr goast.Expr, canonical, fieldName, packagePath, filePath string) *inspector_dto.FieldInfo

	// FindMethodSignature finds the signature of a method on a type.
	//
	// Takes typeExpr (goast.Expr) which is the receiver type expression.
	// Takes methodName (string) which is the method name.
	// Takes packagePath (string) which is the package path.
	// Takes filePath (string) which is the file path.
	//
	// Returns *inspector_dto.FunctionSignature which is the method signature, or nil if not
	// found.
	FindMethodSignature(ctx context.Context, typeExpr goast.Expr, methodName, packagePath, filePath string) *inspector_dto.FunctionSignature

	// FindMethodInfo finds detailed information about a method on a type.
	//
	// Takes typeExpr (goast.Expr) which is the receiver type expression.
	// Takes methodName (string) which is the method name.
	// Takes packagePath (string) which is the package path.
	// Takes filePath (string) which is the file path.
	//
	// Returns *inspector_dto.Method which is the method information, or nil if not found.
	FindMethodInfo(ctx context.Context, typeExpr goast.Expr, methodName, packagePath, filePath string) *inspector_dto.Method

	// FindMethodInfoCanonical finds a method's definition on a type, reading the type's
	// declaring package from the canonical string recorded with it.
	//
	// Takes typeExpr (goast.Expr) which is the receiver type expression.
	// Takes canonical (string) which is the canonical type string of typeExpr, or empty.
	// Takes methodName (string) which is the method name.
	// Takes packagePath (string) which is the importer's package path.
	// Takes filePath (string) which is the importer's file path.
	//
	// Returns *inspector_dto.Method which is the method, or nil if not found.
	FindMethodInfoCanonical(ctx context.Context, typeExpr goast.Expr, canonical, methodName, packagePath, filePath string) *inspector_dto.Method

	// FindMethodSignatureCanonical finds a method's signature on a type, reading the type's
	// declaring package from the canonical string recorded with it.
	//
	// Takes typeExpr (goast.Expr) which is the receiver type expression.
	// Takes canonical (string) which is the canonical type string of typeExpr, or empty.
	// Takes methodName (string) which is the method name.
	// Takes packagePath (string) which is the importer's package path.
	// Takes filePath (string) which is the importer's file path.
	//
	// Returns *inspector_dto.FunctionSignature which is the signature, or nil if not found.
	FindMethodSignatureCanonical(ctx context.Context, typeExpr goast.Expr, canonical, methodName, packagePath, filePath string) *inspector_dto.FunctionSignature

	// GetAllFieldsAndMethods returns all field and method names for a type.
	//
	// Takes typeExpr (goast.Expr) which is the type expression.
	// Takes packagePath (string) which is the package path.
	// Takes filePath (string) which is the file path.
	//
	// Returns []string which contains the names of all fields and methods.
	GetAllFieldsAndMethods(ctx context.Context, typeExpr goast.Expr, packagePath, filePath string) []string

	// FindPackagePathForTypeDTO finds the canonical package path for a type DTO.
	//
	// Takes typeDTO (*inspector_dto.Type) which is the type to look up.
	//
	// Returns string which is the canonical package path.
	FindPackagePathForTypeDTO(typeDTO *inspector_dto.Type) string

	// Debug returns a slice of debug information strings about the type inspector state for
	// the given package and file context.
	//
	// Takes importerPackagePath (string) which is the package path to inspect.
	// Takes importerFilePath (string) which is the file path to inspect.
	//
	// Returns []string which contains formatted debug information.
	Debug(ctx context.Context, importerPackagePath, importerFilePath string) []string
}

// TypeInspectorBuilderPort prepares the Go type facts one annotation resolves types
// against.
//
// Each process binds the port to its origin's named type operation (build, development,
// editor or lite) when it is composed, so the request carries no origin flag.
type TypeInspectorBuilderPort interface {
	// PrepareTypes builds or reuses the type facts for a request.
	//
	// Takes request (*inspector_dto.TypeBuildRequest) which supplies the loader
	// settings, type universe key and overlay.
	//
	// Returns TypeInspectorPort which queries the request's type facts.
	// Returns annotator_dto.TypeFacts which identifies those facts, or nil when the
	// implementation provides no handle.
	// Returns error when the build fails.
	PrepareTypes(ctx context.Context, request *inspector_dto.TypeBuildRequest) (TypeInspectorPort, annotator_dto.TypeFacts, error)
}
