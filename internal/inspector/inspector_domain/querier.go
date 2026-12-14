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
	goast "go/ast"
	"sync"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/typefacts/typesubst"
)

const (
	// maxAliasResolutionDepth is the maximum number of tries to resolve type aliases before
	// stopping. This prevents endless loops when type aliases form a cycle or are nested too
	// deeply.
	maxAliasResolutionDepth = 20

	// logKeyImporterFile is the logger key for the importer file path.
	logKeyImporterFile = "importer_file"
)

var (
	// aliasResolverPool reuses aliasResolver instances to reduce allocation pressure during
	// type alias resolution.
	aliasResolverPool = sync.Pool{
		New: func() any {
			return &aliasResolver{}
		},
	}
)

// namedTypeCacheKey identifies a named-type lookup by declaring package path and type
// name.
type namedTypeCacheKey struct {
	// packagePath is the import path the qualifier resolved to.
	packagePath string

	// typeName is the simple name of the type, for example "User".
	typeName string

	// typePackageAlias keeps the written qualifier so a lookup through an import alias
	// retains that alias.
	typePackageAlias string
}

// namedTypeCacheValue stores the cached result of a named type lookup.
type namedTypeCacheValue struct {
	// Type holds the resolved named type information.
	Type *inspector_dto.Type

	// PackageName is the resolved package name for the type.
	PackageName string
}

// TypeQuerier resolves Go declarations and type expressions in their package and file
// scopes.
//
// Concurrency: The querier is safe for concurrent use after construction.
type TypeQuerier struct {
	// localFiles provides the overlay files' syntax trees, parsed eagerly or on first use.
	localFiles *localFileSource

	// packages holds package and type information for cross-reference lookups.
	packages PackageSet

	// layers names the layers of a layered build, whose derived indexes are composed from
	// per-layer partials, or nil for a build of its whole closure.
	layers *querierLayers

	// implementationIndex maps interfaces to their implementing types on first use.
	implementationIndex lazyValue[*ImplementationIndex]

	// typeHierarchyIndex maps types to their embedded types on first use.
	typeHierarchyIndex lazyValue[*TypeHierarchyIndex]

	// symbols caches the workspace symbols collected on first use.
	symbols lazyValue[[]inspector_dto.WorkspaceSymbol]

	// namedTypeCache stores resolved named types to avoid repeated lookups.
	namedTypeCache sync.Map

	// underlyingASTCache stores resolved type expressions keyed by the expression and the
	// packages its names resolve to. See underlyingASTCacheKey.
	underlyingASTCache sync.Map

	// localAliasFiles records, per overlay file path, whether the file declares a type
	// alias.
	localAliasFiles sync.Map

	// Config holds the module and directory settings used to find package paths.
	Config inspector_dto.Config
}

// NewTypeQuerier creates a querier over local syntax trees and shared type data.
//
// Takes allScriptBlocksByFile (map[string]*goast.File) which maps local files to their
// parsed syntax trees.
// Takes typeData (*inspector_dto.TypeData) which supplies read-only package and file
// maps, or nil for no packages.
// Takes config (inspector_dto.Config) which supplies the inspector settings.
//
// Returns *TypeQuerier which shares the supplied maps and syntax trees.
func NewTypeQuerier(
	allScriptBlocksByFile map[string]*goast.File,
	typeData *inspector_dto.TypeData,
	config inspector_dto.Config,
) *TypeQuerier {
	if typeData == nil {
		return newTypeQuerierFromPackages(allScriptBlocksByFile, nil, config)
	}
	return newTypeQuerierFromPackages(allScriptBlocksByFile, NewPackageSet(typeData), config)
}

// newTypeQuerierFromPackages creates a querier over a package set.
//
// Takes allScriptBlocksByFile (map[string]*goast.File) which provides the parsed AST
// files for the local package.
// Takes packages (PackageSet) which serves the build's packages, or nil for none.
// Takes config (inspector_dto.Config) which specifies the inspector settings.
//
// Returns *TypeQuerier which is ready to query type information.
func newTypeQuerierFromPackages(
	allScriptBlocksByFile map[string]*goast.File,
	packages PackageSet,
	config inspector_dto.Config,
) *TypeQuerier {
	return &TypeQuerier{
		localFiles:          newEagerLocalFiles(allScriptBlocksByFile),
		packages:            packages,
		Config:              config,
		namedTypeCache:      sync.Map{},
		underlyingASTCache:  sync.Map{},
		localAliasFiles:     sync.Map{},
		implementationIndex: lazyValue[*ImplementationIndex]{},
		typeHierarchyIndex:  lazyValue[*TypeHierarchyIndex]{},
		symbols:             lazyValue[[]inspector_dto.WorkspaceSymbol]{},
		layers:              nil,
	}
}

// newLazyTypeQuerier creates a querier whose overlay files are parsed on first use.
//
// Takes overlay (map[string][]byte) which is the build's overlay. It must not change.
// Takes packages (PackageSet) which serves the build's packages.
// Takes config (inspector_dto.Config) which holds the module settings.
//
// Returns *TypeQuerier which is ready for use.
func newLazyTypeQuerier(overlay map[string][]byte, packages PackageSet, config inspector_dto.Config) *TypeQuerier {
	querier := newTypeQuerierFromPackages(nil, packages, config)
	querier.localFiles = newLazyLocalFiles(overlay)
	return querier
}

// ResolveExprToNamedType resolves a type expression in the importing file's scope.
//
// Takes expression (goast.Expr) which supplies the type expression.
// Takes importerPackagePath (string) which identifies the importing package.
// Takes importerFilePath (string) which identifies the importing file.
//
// Returns *inspector_dto.Type which is the named type, or nil if resolution fails.
// Returns string which is the package name or alias for the resolved type.
func (ti *TypeQuerier) ResolveExprToNamedType(ctx context.Context, expression goast.Expr, importerPackagePath, importerFilePath string) (*inspector_dto.Type, string) {
	if ti.packages == nil {
		return nil, ""
	}

	typeName, pkgAlias, ok := DeconstructTypeExpr(expression)
	if !ok {
		return nil, ""
	}

	if pkgAlias == "" {
		resolvedImporterPath, pathFound := ti.resolvePackagePath(ctx, importerPackagePath, importerPackagePath, importerFilePath)
		if !pathFound {
			resolvedImporterPath = importerPackagePath
		}
		if importerPackage, pkgOk := ti.packages.Lookup(ctx, resolvedImporterPath); pkgOk {
			if namedType, typeFound := importerPackage.NamedTypes[typeName]; typeFound {
				return namedType, importerPackage.Name
			}
		}

		if nt, alias := ti.findNamedTypeInDotPackage(ctx, typeName, resolvedImporterPath, importerFilePath); nt != nil {
			return nt, alias
		}

		return nil, ""
	}

	return ti.findNamedType(ctx, typeName, pkgAlias, importerPackagePath, importerFilePath)
}

// ResolveExprToNamedTypeWithMemoization caches qualified type lookups across concurrent
// callers.
//
// Each lookup resolves the qualifier in the importing file before consulting the cache.
// Unqualified names bypass the cache.
//
// Takes typeExpr (goast.Expr) which is the type expression to resolve.
// Takes importerPackagePath (string) which is the package path of the importer.
// Takes importerFilePath (string) which is the file path of the importer.
//
// Returns *inspector_dto.Type which is the resolved named type, or nil if resolution
// fails.
// Returns string which is the package name where the type is defined.
func (ti *TypeQuerier) ResolveExprToNamedTypeWithMemoization(
	ctx context.Context,
	typeExpr goast.Expr,
	importerPackagePath string,
	importerFilePath string,
) (*inspector_dto.Type, string) {
	_, l := logger_domain.From(ctx, log)
	typeName, pkgAlias, ok := DeconstructTypeExpr(typeExpr)
	if !ok {
		l.Trace(ctx, "Type expression could not be deconstructed, bypassing cache",
			logger_domain.String(logKeyImporterFile, importerFilePath))
		return ti.ResolveExprToNamedType(ctx, typeExpr, importerPackagePath, importerFilePath)
	}

	if pkgAlias == "" || ti.packages == nil {
		return ti.ResolveExprToNamedType(ctx, typeExpr, importerPackagePath, importerFilePath)
	}
	packagePath, pathFound := ti.resolvePackagePath(ctx, pkgAlias, importerPackagePath, importerFilePath)
	if !pathFound {
		return nil, ""
	}

	key := namedTypeCacheKey{packagePath: packagePath, typeName: typeName, typePackageAlias: pkgAlias}
	if cached, hit := ti.checkNamedTypeCache(ctx, key); hit {
		return cached.Type, cached.PackageName
	}

	namedType, packageName := ti.lookupTypeInPackage(ctx, typeName, pkgAlias, packagePath)
	ti.storeNamedTypeCache(ctx, key, namedType, packageName)
	return namedType, packageName
}

// aliasResolver manages the step-by-step process of resolving type aliases. It tracks the
// current expression and file path as resolution progresses.
type aliasResolver struct {
	// ti provides type resolution and lookup services.
	ti *TypeQuerier

	// currentExpr holds the expression being resolved; updated during resolution.
	currentExpr goast.Expr

	// currentFilePath is the path to the file where the current expression is defined.
	currentFilePath string

	// filePathResolved is set once a resolution step assigns currentFilePath, after which
	// the result no longer belongs to the importer's file.
	filePathResolved bool
}

// ResolveToUnderlyingAST recursively resolves a type expression through local and
// cross-package type aliases until it reaches a non-alias type definition. Acts as the
// public entry point, creating and running a new aliasResolver.
//
// Takes typeExpr (goast.Expr) which is the type expression to resolve.
// Takes currentFilePath (string) which is the file path for resolving imports.
//
// Returns goast.Expr which is the resolved non-alias type definition.
func (ti *TypeQuerier) ResolveToUnderlyingAST(ctx context.Context, typeExpr goast.Expr, currentFilePath string) goast.Expr {
	resolvedExpr, _ := ti.ResolveToUnderlyingASTWithContext(ctx, typeExpr, currentFilePath)
	return resolvedExpr
}

// ResolveToUnderlyingASTWithContext follows type aliases and returns the file in which to
// interpret the result.
//
// Equivalent lookups can share cached results. If resolution stays in the importer's
// file, the result uses the caller's file. If no rewrite is needed, the result is the
// caller's expression.
//
// Takes typeExpr (goast.Expr) which is the type expression to resolve.
// Takes currentFilePath (string) which is the file context for resolution.
//
// Returns goast.Expr which is the resolved non-alias type expression.
// Returns string which is the file path context for interpreting the result.
func (ti *TypeQuerier) ResolveToUnderlyingASTWithContext(ctx context.Context, typeExpr goast.Expr, currentFilePath string) (goast.Expr, string) {
	_, l := logger_domain.From(ctx, log)
	if typeExpr == nil {
		return nil, currentFilePath
	}

	typeExprString := goastutil.ASTToTypeString(typeExpr)

	cacheKey := ti.underlyingASTCacheKeyOf(ctx, typeExpr, typeExprString, currentFilePath)
	if cachedVal, cacheOk := ti.underlyingASTCache.Load(cacheKey); cacheOk {
		if cached, typeOk := cachedVal.(underlyingASTCacheValue); typeOk {
			l.Trace(ctx, "ResolveToUnderlyingASTWithContext: CACHE HIT",
				logger_domain.String("typeExprString", typeExprString),
				logger_domain.String("currentFilePath", currentFilePath),
				logger_domain.String("cached.resolvedExprString", cached.resolvedExprString),
				logger_domain.String("cached.resolvedFilePath", cached.filePathFor(currentFilePath)),
			)
			if cached.unchanged {
				return typeExpr, currentFilePath
			}
			return ParseTypeExpression(cached.resolvedExprString), cached.filePathFor(currentFilePath)
		}
	}

	resolver := getAliasResolver(ti, typeExpr, currentFilePath)
	defer putAliasResolver(resolver)

	resolvedExpr := resolver.resolve(ctx)

	finalExpr := resolver.fullyQualifyCurrentExpression(ctx, resolvedExpr)
	finalFilePath := resolver.currentFilePath

	if ctx.Err() != nil {
		return finalExpr, finalFilePath
	}
	resolvedExprString := goastutil.ASTToTypeString(finalExpr)
	l.Trace(ctx, "ResolveToUnderlyingASTWithContext: CACHE STORE",
		logger_domain.String("typeExprString", typeExprString),
		logger_domain.String("currentFilePath", currentFilePath),
		logger_domain.String("resolvedExprString", resolvedExprString),
		logger_domain.String("finalFilePath", finalFilePath),
	)
	ti.underlyingASTCache.Store(cacheKey, newUnderlyingASTCacheValue(
		resolvedExprString, finalFilePath, !resolver.filePathResolved, finalExpr == typeExpr,
	))

	return finalExpr, finalFilePath
}

// resolve expands type aliases until it reaches the final type. It stops when no more
// aliases can be found or the maximum depth is reached.
//
// Returns goast.Expr which is the fully resolved type expression, or the current
// expression if the maximum depth is reached.
func (r *aliasResolver) resolve(ctx context.Context) goast.Expr {
	for range maxAliasResolutionDepth {
		var changedInIteration bool

		originalBaseType := extractBaseTypeExpr(r.currentExpr)

		if resolvedComposite, changed := r.ti.resolveCompositeInnerTypes(ctx, r.currentExpr, r.currentFilePath); changed {
			r.currentExpr = resolvedComposite
			changedInIteration = true
			r.updateFilePathFromOriginalBase(ctx, originalBaseType)
		}

		if r.resolveNextAlias(ctx) {
			changedInIteration = true
			continue
		}

		if !changedInIteration {
			return r.currentExpr
		}
	}

	return r.currentExpr
}

// updateFilePathFromOriginalBase updates the resolver's file path by looking up the
// cached result of the original base type expression. This is called after initial
// resolution with the base type that was extracted before resolution began.
//
// This is needed because initial resolution creates inner resolvers that work out and
// cache the correct file paths, but those inner resolvers' state does not pass back to
// the outer resolver. By looking up the cache for the original base type (e.g.
// facade.SearchResult), we get the correct resolved file path (e.g. runtime/types.go)
// that was worked out by the inner resolver.
//
// Takes originalBaseType (goast.Expr) which is the base type expression extracted before
// initial resolution.
func (r *aliasResolver) updateFilePathFromOriginalBase(ctx context.Context, originalBaseType goast.Expr) {
	if originalBaseType == nil {
		return
	}

	baseTypeString := goastutil.ASTToTypeString(originalBaseType)
	cacheKey := r.ti.underlyingASTCacheKeyOf(ctx, originalBaseType, baseTypeString, r.currentFilePath)

	if cachedVal, cacheOk := r.ti.underlyingASTCache.Load(cacheKey); cacheOk {
		if cached, typeOk := cachedVal.(underlyingASTCacheValue); typeOk {
			if !cached.inImporterFile && cached.resolvedFilePath != "" && cached.resolvedFilePath != r.currentFilePath {
				r.setFilePath(cached.resolvedFilePath)
				return
			}
		}
	}

	packagePath := r.ti.lookupPackagePathForFile(r.currentFilePath)
	namedType, _ := r.ti.ResolveExprToNamedType(ctx, originalBaseType, packagePath, r.currentFilePath)
	if namedType != nil && namedType.DefinedInFilePath != "" {
		r.setFilePath(namedType.DefinedInFilePath)
	}
}

// setFilePath moves resolution to the file a resolution step reached.
//
// Takes filePath (string) which is the file the current expression is now read in.
func (r *aliasResolver) setFilePath(filePath string) {
	r.currentFilePath = filePath
	r.filePathResolved = true
}

// resolveNextAlias tries to resolve an alias using a two-step approach.
//
// Returns bool which is true if an alias was resolved in either step.
func (r *aliasResolver) resolveNextAlias(ctx context.Context) bool {
	if r.tryResolveLocalAlias(ctx) {
		return true
	}
	if r.tryResolveDTOAlias(ctx) {
		return true
	}

	return false
}

// tryResolveLocalAlias tries to resolve the current expression as an alias defined in the
// same file.
//
// Returns bool which is true when the alias is found and the resolver state is updated
// with the resolved expression.
func (r *aliasResolver) tryResolveLocalAlias(ctx context.Context) bool {
	normalisedExpr := r.normaliseForLocalLookup(ctx, r.currentExpr)

	nextExpr, nextFilePath, found := r.ti.resolveLocalAlias(normalisedExpr, r.currentFilePath)
	if !found {
		return false
	}

	r.currentExpr = nextExpr
	r.setFilePath(nextFilePath)
	return true
}

// tryResolveDTOAlias tries to resolve the current expression as a cross-package alias
// using the cached DTO. It updates the resolver's state on success.
//
// Returns bool which is true when the alias was resolved.
func (r *aliasResolver) tryResolveDTOAlias(ctx context.Context) bool {
	_, l := logger_domain.From(ctx, log)
	packagePath := r.ti.lookupPackagePathForFile(r.currentFilePath)
	namedType, _ := r.ti.ResolveExprToNamedType(ctx, r.currentExpr, packagePath, r.currentFilePath)
	if namedType == nil || !namedType.IsAlias {
		return false
	}
	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "tryResolveDTOAlias: found alias",
			logger_domain.String("currentExpr", goastutil.ASTToTypeString(r.currentExpr)),
			logger_domain.String("namedType.TypeString", namedType.TypeString),
			logger_domain.String("namedType.DefinedInFilePath", namedType.DefinedInFilePath),
			logger_domain.Strings("namedType.TypeParams", namedType.TypeParams),
		)
	}

	aliasTarget := AliasTargetExpression(namedType)
	r.currentExpr = r.instantiateAliasTarget(namedType, aliasTarget)
	r.updateFilePathForResolvedAlias(ctx, namedType, aliasTarget)
	return true
}

// instantiateAliasTarget replaces a generic alias's type parameters in its target with
// the type arguments written on the current expression.
//
// Takes namedType (*inspector_dto.Type) which is the alias being resolved.
// Takes aliasTarget (goast.Expr) which is the alias's target, parsed once from its type
// string.
//
// Returns goast.Expr which is the instantiated target, or aliasTarget unchanged when the
// alias is not generic or the number of arguments does not match the number of
// parameters.
func (r *aliasResolver) instantiateAliasTarget(namedType *inspector_dto.Type, aliasTarget goast.Expr) goast.Expr {
	if len(namedType.TypeParams) == 0 {
		return aliasTarget
	}
	typeArgs := extractGenericTypeArguments(r.currentExpr)
	if len(typeArgs) != len(namedType.TypeParams) {
		return aliasTarget
	}

	substMap := make(map[string]goast.Expr, len(namedType.TypeParams))
	for i, paramName := range namedType.TypeParams {
		substMap[paramName] = typeArgs[i]
	}
	return typesubst.Type(aliasTarget, substMap)
}

// updateFilePathForResolvedAlias updates the file path to point to where the resolved
// alias type is defined.
//
// Takes namedType (*inspector_dto.Type) which is the alias type to resolve.
// Takes aliasTypeAST (goast.Expr) which is the alias's target as declared.
func (r *aliasResolver) updateFilePathForResolvedAlias(ctx context.Context, namedType *inspector_dto.Type, aliasTypeAST goast.Expr) {
	_, l := logger_domain.From(ctx, log)
	aliasPackagePath := r.ti.lookupPackagePathForFile(namedType.DefinedInFilePath)
	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "tryResolveDTOAlias: resolving target type",
			logger_domain.String("aliasTypeAST", goastutil.ASTToTypeString(aliasTypeAST)),
			logger_domain.String("aliasPackagePath", aliasPackagePath),
			logger_domain.String("namedType.DefinedInFilePath", namedType.DefinedInFilePath),
		)
	}

	resolvedType, _ := r.ti.ResolveExprToNamedType(ctx, aliasTypeAST, aliasPackagePath, namedType.DefinedInFilePath)
	r.setFilePath(r.determineResolvedFilePath(ctx, resolvedType, namedType))
	l.Trace(ctx, "tryResolveDTOAlias: updated file path",
		logger_domain.String("r.currentFilePath", r.currentFilePath),
	)
}

// determineResolvedFilePath finds the best file path for the resolved alias.
//
// Takes resolvedType (*inspector_dto.Type) which is the resolved target type.
// Takes namedType (*inspector_dto.Type) which is the original named alias type.
//
// Returns string which is the file path from resolvedType if it is set, otherwise from
// namedType, or empty if neither has a path.
func (*aliasResolver) determineResolvedFilePath(ctx context.Context, resolvedType, namedType *inspector_dto.Type) string {
	_, l := logger_domain.From(ctx, log)
	if resolvedType != nil && resolvedType.DefinedInFilePath != "" {
		l.Trace(ctx, "tryResolveDTOAlias: resolved target type",
			logger_domain.String("resolvedType.Name", resolvedType.Name),
			logger_domain.String("resolvedType.DefinedInFilePath", resolvedType.DefinedInFilePath),
		)
		return resolvedType.DefinedInFilePath
	}
	if namedType.DefinedInFilePath != "" {
		l.Trace(ctx, "tryResolveDTOAlias: fallback to alias defining file",
			logger_domain.String("namedType.DefinedInFilePath", namedType.DefinedInFilePath),
		)
		return namedType.DefinedInFilePath
	}
	return ""
}

// normaliseForLocalLookup simplifies a selector expression like pkg.Type to just Type
// when the current file is in that package. This lets resolveLocalAlias find the type.
//
// Takes expression (goast.Expr) which is the expression to simplify.
//
// Returns goast.Expr which is the simplified expression, or the original if no change is
// needed.
func (r *aliasResolver) normaliseForLocalLookup(ctx context.Context, expression goast.Expr) goast.Expr {
	selectorExpression, ok := expression.(*goast.SelectorExpr)
	if !ok {
		return expression
	}

	pkgIdent, isIdent := selectorExpression.X.(*goast.Ident)
	if !isIdent {
		return expression
	}

	localPackagePath := r.ti.lookupPackagePathForFile(r.currentFilePath)
	if localPackagePath == "" {
		return expression
	}

	if pkg, pkgOK := r.ti.packages.Lookup(ctx, localPackagePath); pkgOK && pkg != nil && pkg.Name == pkgIdent.Name {
		return selectorExpression.Sel
	}
	return expression
}

// fullyQualifyCurrentExpression qualifies a type expression with its declaring package's
// name.
//
// Takes expression (goast.Expr) which is the expression to qualify.
//
// Returns goast.Expr which is the qualified expression, or the original if the type or
// package cannot be resolved.
func (r *aliasResolver) fullyQualifyCurrentExpression(ctx context.Context, expression goast.Expr) goast.Expr {
	packagePath := r.ti.lookupPackagePathForFile(r.currentFilePath)
	namedType, _ := r.ti.ResolveExprToNamedType(ctx, expression, packagePath, r.currentFilePath)
	if namedType == nil {
		return expression
	}

	typePackagePath := r.ti.FindPackagePathForTypeDTO(namedType)
	if typePackagePath == "" {
		return expression
	}

	pkg, ok := r.ti.packages.Lookup(ctx, typePackagePath)
	if !ok || pkg == nil {
		return expression
	}

	return qualifyTypeExpression(expression, pkg.Name)
}

// GetAllSymbols collects the build's workspace symbols and caches successful results.
//
// Returns []inspector_dto.WorkspaceSymbol which is shared across calls and must be
// treated as read-only. The slice is empty when no packages are available.
// Returns error when cancellation interrupts the scan.
func (ti *TypeQuerier) GetAllSymbols(ctx context.Context) ([]inspector_dto.WorkspaceSymbol, error) {
	if ti.packages == nil {
		return []inspector_dto.WorkspaceSymbol{}, nil
	}
	return ti.symbols.get(ctx, func(ctx context.Context) ([]inspector_dto.WorkspaceSymbol, error) {
		if ti.layers != nil {
			return ti.layers.allSymbols(ctx)
		}
		return collectSortedSymbols(ctx, ti.packages)
	})
}

// GetImplementationIndex returns the implementation index, building it lazily if needed.
// The index maps interfaces to the types that implement them.
//
// Returns *ImplementationIndex which provides interface implementation lookups.
// Returns error when the context ends before every package is scanned.
func (ti *TypeQuerier) GetImplementationIndex(ctx context.Context) (*ImplementationIndex, error) {
	return ti.implementationIndex.get(ctx, func(ctx context.Context) (*ImplementationIndex, error) {
		if ti.layers != nil {
			return ti.layers.implementationIndex(ctx)
		}
		return newImplementationIndexFromPackages(ctx, ti.packages)
	})
}

// GetTypeHierarchyIndex returns the type hierarchy index, building it lazily if needed.
// The index tracks embedded type relationships for Go's composition.
//
// Returns *TypeHierarchyIndex which provides type embedding lookups.
// Returns error when the context ends before every package is scanned.
func (ti *TypeQuerier) GetTypeHierarchyIndex(ctx context.Context) (*TypeHierarchyIndex, error) {
	return ti.typeHierarchyIndex.get(ctx, func(ctx context.Context) (*TypeHierarchyIndex, error) {
		if ti.layers != nil {
			return ti.layers.typeHierarchyIndex(ctx, ti.packages)
		}
		return newTypeHierarchyIndexFromPackages(ctx, ti.packages)
	})
}

// checkNamedTypeCache checks the cache for a resolved type and logs metrics.
//
// Takes key (namedTypeCacheKey) which identifies the type to look up.
//
// Returns namedTypeCacheValue which contains the cached type data if found.
// Returns bool which indicates whether the cache lookup was successful.
func (ti *TypeQuerier) checkNamedTypeCache(ctx context.Context, key namedTypeCacheKey) (namedTypeCacheValue, bool) {
	ctx, l := logger_domain.From(ctx, log)
	cachedVal, cacheOk := ti.namedTypeCache.Load(key)
	if !cacheOk {
		QuerierCacheMissCount.Add(ctx, 1)
		l.Trace(ctx, "Cache MISS for type resolution",
			logger_domain.String("type_name", key.typeName),
			logger_domain.String("pkg_alias", key.typePackageAlias),
			logger_domain.String("package_path", key.packagePath))
		return namedTypeCacheValue{}, false
	}

	cached, typeOk := cachedVal.(namedTypeCacheValue)
	if !typeOk {
		QuerierCacheMissCount.Add(ctx, 1)
		return namedTypeCacheValue{}, false
	}

	QuerierCacheHitCount.Add(ctx, 1)
	l.Trace(ctx, "Cache HIT for type resolution",
		logger_domain.String("type_name", key.typeName),
		logger_domain.String("pkg_alias", key.typePackageAlias),
		logger_domain.String("package_path", key.packagePath),
		logger_domain.String("resolved_pkg", cached.PackageName))
	return cached, true
}

// storeNamedTypeCache saves a resolved type in the cache and writes a log entry. A
// cancelled lookup is not cached, as it may have missed packages.
//
// Takes key (namedTypeCacheKey) which identifies the cache entry.
// Takes namedType (*inspector_dto.Type) which is the resolved type to store.
// Takes packageName (string) which is the package name for the resolved type.
func (ti *TypeQuerier) storeNamedTypeCache(ctx context.Context, key namedTypeCacheKey, namedType *inspector_dto.Type, packageName string) {
	if ctx.Err() != nil {
		return
	}
	_, l := logger_domain.From(ctx, log)
	ti.namedTypeCache.Store(key, namedTypeCacheValue{Type: namedType, PackageName: packageName})
	l.Trace(ctx, "Cache entry stored",
		logger_domain.String("type_name", key.typeName),
		logger_domain.String("pkg_alias", key.typePackageAlias),
		logger_domain.String("package_path", key.packagePath),
		logger_domain.String("resolved_pkg", packageName))
}

// resolveCompositeInnerTypes resolves aliases in pointer, slice, array, map and
// instantiated types. It leaves function, channel, struct and interface literals
// unchanged.
//
// Takes expression (goast.Expr) which is the type expression to resolve.
// Takes filePath (string) which identifies the source file for context.
//
// Returns goast.Expr which is the resolved type expression.
// Returns bool which indicates whether the type was resolved.
func (ti *TypeQuerier) resolveCompositeInnerTypes(ctx context.Context, expression goast.Expr, filePath string) (goast.Expr, bool) {
	switch t := expression.(type) {
	case *goast.StarExpr:
		return ti.resolveStarExprInner(ctx, t, filePath)
	case *goast.ArrayType:
		return ti.resolveArrayTypeInner(ctx, t, filePath)
	case *goast.MapType:
		return ti.resolveMapTypeInner(ctx, t, filePath)
	case *goast.IndexExpr:
		return ti.resolveIndexExprInner(ctx, t, filePath)
	case *goast.IndexListExpr:
		return ti.resolveIndexListExprInner(ctx, t, filePath)
	}
	return expression, false
}

// resolveStarExprInner resolves the inner expression of a pointer type.
//
// Takes t (*goast.StarExpr) which is the pointer type expression to resolve.
// Takes filePath (string) which identifies the source file for context.
//
// Returns goast.Expr which is the resolved expression, possibly with a new underlying
// type.
// Returns bool which is true if the inner expression was resolved to a different type.
func (ti *TypeQuerier) resolveStarExprInner(ctx context.Context, t *goast.StarExpr, filePath string) (goast.Expr, bool) {
	x := ti.ResolveToUnderlyingAST(ctx, t.X, filePath)
	if x != t.X {
		return &goast.StarExpr{X: x}, true
	}
	return t, false
}

// resolveArrayTypeInner resolves the element type of an array type.
//
// Takes t (*goast.ArrayType) which is the array type to resolve.
// Takes filePath (string) which is the path of the file containing the type.
//
// Returns goast.Expr which is the resolved array type expression.
// Returns bool which indicates whether the element type was resolved.
func (ti *TypeQuerier) resolveArrayTypeInner(ctx context.Context, t *goast.ArrayType, filePath string) (goast.Expr, bool) {
	elt := ti.ResolveToUnderlyingAST(ctx, t.Elt, filePath)
	if elt != t.Elt {
		return &goast.ArrayType{Len: t.Len, Elt: elt}, true
	}
	return t, false
}

// resolveMapTypeInner resolves the key and value types of a map type.
//
// Takes t (*goast.MapType) which is the map type to resolve.
// Takes filePath (string) which identifies the file containing the type.
//
// Returns goast.Expr which is the resolved map type expression.
// Returns bool which is true when either the key or value type was resolved.
func (ti *TypeQuerier) resolveMapTypeInner(ctx context.Context, t *goast.MapType, filePath string) (goast.Expr, bool) {
	key := ti.ResolveToUnderlyingAST(ctx, t.Key, filePath)
	value := ti.ResolveToUnderlyingAST(ctx, t.Value, filePath)
	if key != t.Key || value != t.Value {
		return &goast.MapType{Key: key, Value: value}, true
	}
	return t, false
}

// resolveIndexExprInner resolves a generic type expression with one type argument.
//
// Takes t (*goast.IndexExpr) which is the generic type expression to resolve.
// Takes filePath (string) which is the path to the source file for context.
//
// Returns goast.Expr which is the resolved expression with type arguments replaced.
// Returns bool which is true when the resolution changed the expression.
func (ti *TypeQuerier) resolveIndexExprInner(ctx context.Context, t *goast.IndexExpr, filePath string) (goast.Expr, bool) {
	x := ti.ResolveToUnderlyingAST(ctx, t.X, filePath)
	index := ti.ResolveToUnderlyingAST(ctx, t.Index, filePath)

	if resolvedIndexX, ok := x.(*goast.IndexExpr); ok {
		return &goast.IndexExpr{X: resolvedIndexX.X, Index: index}, true
	}
	if resolvedIndexListX, ok := x.(*goast.IndexListExpr); ok {
		return &goast.IndexExpr{X: resolvedIndexListX.X, Index: index}, true
	}

	if x != t.X || index != t.Index {
		return &goast.IndexExpr{X: x, Index: index}, true
	}
	return t, false
}

// resolveIndexListExprInner resolves a generic type expression with multiple type
// arguments to its underlying form.
//
// Takes t (*goast.IndexListExpr) which is the generic type expression to resolve.
// Takes filePath (string) which identifies the source file for context.
//
// Returns goast.Expr which is the resolved expression with substituted types.
// Returns bool which indicates whether any resolution occurred.
func (ti *TypeQuerier) resolveIndexListExprInner(ctx context.Context, t *goast.IndexListExpr, filePath string) (goast.Expr, bool) {
	x := ti.ResolveToUnderlyingAST(ctx, t.X, filePath)
	changed := x != t.X
	indices := make([]goast.Expr, len(t.Indices))
	for i, a := range t.Indices {
		ra := ti.ResolveToUnderlyingAST(ctx, a, filePath)
		if ra != a {
			changed = true
		}
		indices[i] = ra
	}

	if resolvedIndexX, ok := x.(*goast.IndexExpr); ok {
		return &goast.IndexListExpr{X: resolvedIndexX.X, Indices: indices}, true
	}
	if resolvedIndexListX, ok := x.(*goast.IndexListExpr); ok {
		return &goast.IndexListExpr{X: resolvedIndexListX.X, Indices: indices}, true
	}

	if changed {
		return &goast.IndexListExpr{X: x, Indices: indices}, true
	}
	return t, false
}

// getAliasResolver gets an aliasResolver from the pool and sets it up for use.
//
// Takes ti (*TypeQuerier) which provides type query methods.
// Takes expression (goast.Expr) which is the expression to resolve aliases for.
// Takes filePath (string) which is the path to the file containing the expression.
//
// Returns *aliasResolver which is a pooled resolver ready for use.
func getAliasResolver(ti *TypeQuerier, expression goast.Expr, filePath string) *aliasResolver {
	r, ok := aliasResolverPool.Get().(*aliasResolver)
	if !ok {
		r = &aliasResolver{}
	}
	r.ti = ti
	r.currentExpr = expression
	r.currentFilePath = filePath
	r.filePathResolved = false
	return r
}

// putAliasResolver resets the alias resolver and returns it to the pool.
//
// Takes r (*aliasResolver) which is the resolver to reset and return.
func putAliasResolver(r *aliasResolver) {
	r.ti = nil
	r.currentExpr = nil
	r.currentFilePath = ""
	r.filePathResolved = false
	aliasResolverPool.Put(r)
}

// extractBaseTypeExpr extracts the base type from a wrapped type expression. For example,
// from `*pkg.Type[T]`, it extracts `pkg.Type`.
//
// Takes expression (goast.Expr) which is the type expression to unwrap.
//
// Returns goast.Expr which is the base type after removing pointer, index, and array
// wrappers.
// Returns nil if the expression cannot be reduced to a simple identifier or selector.
func extractBaseTypeExpr(expression goast.Expr) goast.Expr {
	for {
		switch t := expression.(type) {
		case *goast.StarExpr:
			expression = t.X
		case *goast.IndexExpr:
			expression = t.X
		case *goast.IndexListExpr:
			expression = t.X
		case *goast.ArrayType:
			expression = t.Elt
		case *goast.Ident, *goast.SelectorExpr:
			return expression
		default:
			return nil
		}
	}
}

// estimateSymbolCount estimates the space needed for workspace symbols.
//
// Takes packages (PackageSet) which supplies the declarations to count.
//
// Returns int which counts functions, named types, methods and fields.
func estimateSymbolCount(ctx context.Context, packages PackageSet) int {
	count := 0
	for _, pkg := range packages.All(ctx) {
		count += len(pkg.Funcs)
		for _, typeInfo := range pkg.NamedTypes {
			if typeInfo == nil {
				continue
			}
			count++
			count += len(typeInfo.Methods)
			count += len(typeInfo.Fields)
		}
	}
	return count
}

// collectPackageSymbols gathers all symbols from a single package.
//
// Takes symbols ([]inspector_dto.WorkspaceSymbol) which is the slice to add new symbols
// to.
// Takes pkg (*inspector_dto.Package) which holds the package data.
// Takes packagePath (string) which is the import path of the package.
//
// Returns []inspector_dto.WorkspaceSymbol which has the input symbols plus all type and
// function symbols found in the package.
func collectPackageSymbols(symbols []inspector_dto.WorkspaceSymbol, pkg *inspector_dto.Package, packagePath string) []inspector_dto.WorkspaceSymbol {
	symbols = collectTypeSymbols(symbols, pkg, packagePath)
	symbols = collectFunctionSymbols(symbols, pkg, packagePath)
	return symbols
}

// collectTypeSymbols gathers type, method, and field symbols from a package.
//
// Takes symbols ([]inspector_dto.WorkspaceSymbol) which is the slice to add new symbols
// to.
// Takes pkg (*inspector_dto.Package) which provides the package to read types from.
// Takes packagePath (string) which is the import path for the package.
//
// Returns []inspector_dto.WorkspaceSymbol which contains the input symbols plus all type,
// method, and field symbols found in the package.
func collectTypeSymbols(symbols []inspector_dto.WorkspaceSymbol, pkg *inspector_dto.Package, packagePath string) []inspector_dto.WorkspaceSymbol {
	for typeName, typeInfo := range pkg.NamedTypes {
		if typeInfo == nil {
			continue
		}
		symbols = append(symbols, inspector_dto.WorkspaceSymbol{
			Name:          typeName,
			Kind:          "type",
			ContainerName: "",
			FilePath:      typeInfo.DefinedInFilePath,
			Line:          typeInfo.DefinitionLine,
			Column:        typeInfo.DefinitionColumn,
			PackagePath:   packagePath,
			PackageName:   pkg.Name,
		})
		symbols = collectMethodSymbols(symbols, typeInfo.Methods, typeName, packagePath, pkg.Name)
		symbols = collectFieldSymbols(symbols, typeInfo.Fields, typeName, packagePath, pkg.Name)
	}
	return symbols
}

// collectMethodSymbols adds method symbols for a type to the given slice.
//
// Takes symbols ([]inspector_dto.WorkspaceSymbol) which is the slice to append method
// symbols to.
// Takes methods ([]*inspector_dto.Method) which contains the methods to add.
// Takes typeName (string) which is the name of the type that owns the methods.
// Takes packagePath (string) which is the import path of the package.
// Takes packageName (string) which is the name of the package.
//
// Returns []inspector_dto.WorkspaceSymbol which contains the input symbols with all
// method symbols added.
func collectMethodSymbols(symbols []inspector_dto.WorkspaceSymbol, methods []*inspector_dto.Method, typeName, packagePath, packageName string) []inspector_dto.WorkspaceSymbol {
	for _, method := range methods {
		if method == nil {
			continue
		}
		symbols = append(symbols, inspector_dto.WorkspaceSymbol{
			Name:          method.Name,
			Kind:          "method",
			ContainerName: typeName,
			FilePath:      method.DefinitionFilePath,
			Line:          method.DefinitionLine,
			Column:        method.DefinitionColumn,
			PackagePath:   packagePath,
			PackageName:   packageName,
		})
	}
	return symbols
}

// collectFieldSymbols collects exported field symbols from a type's fields.
//
// Takes symbols ([]inspector_dto.WorkspaceSymbol) which is the slice to add results to.
// Takes fields ([]*inspector_dto.Field) which contains the fields to check.
// Takes typeName (string) which is the name of the parent type.
// Takes packagePath (string) which is the import path of the package.
// Takes packageName (string) which is the short name of the package.
//
// Returns []inspector_dto.WorkspaceSymbol which contains the original symbols plus any
// exported field symbols found.
func collectFieldSymbols(symbols []inspector_dto.WorkspaceSymbol, fields []*inspector_dto.Field, typeName, packagePath, packageName string) []inspector_dto.WorkspaceSymbol {
	for _, field := range fields {
		if field == nil || field.Name == "" {
			continue
		}
		if !isExportedName(field.Name) {
			continue
		}
		symbols = append(symbols, inspector_dto.WorkspaceSymbol{
			Name:          field.Name,
			Kind:          "field",
			ContainerName: typeName,
			FilePath:      field.DefinitionFilePath,
			Line:          field.DefinitionLine,
			Column:        field.DefinitionColumn,
			PackagePath:   packagePath,
			PackageName:   packageName,
		})
	}
	return symbols
}

// collectFunctionSymbols gathers all function symbols from a package.
//
// Takes symbols ([]inspector_dto.WorkspaceSymbol) which is the slice to add symbols to.
// Takes pkg (*inspector_dto.Package) which holds the package function data.
// Takes packagePath (string) which is the import path for the package.
//
// Returns []inspector_dto.WorkspaceSymbol which holds the original symbols plus any
// function symbols found in the package.
func collectFunctionSymbols(symbols []inspector_dto.WorkspaceSymbol, pkg *inspector_dto.Package, packagePath string) []inspector_dto.WorkspaceSymbol {
	for functionName, funcInfo := range pkg.Funcs {
		if funcInfo == nil {
			continue
		}
		symbols = append(symbols, inspector_dto.WorkspaceSymbol{
			Name:          functionName,
			Kind:          "function",
			ContainerName: "",
			FilePath:      funcInfo.DefinitionFilePath,
			Line:          funcInfo.DefinitionLine,
			Column:        funcInfo.DefinitionColumn,
			PackagePath:   packagePath,
			PackageName:   pkg.Name,
		})
	}
	return symbols
}

// isExportedName checks whether a Go identifier is exported.
//
// Takes name (string) which is the identifier to check.
//
// Returns bool which is true if the name starts with an uppercase letter.
func isExportedName(name string) bool {
	return len(name) > 0 && name[0] >= 'A' && name[0] <= 'Z'
}
