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
	"strings"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/typefacts/typesubst"
)

const (
	// dotSeparator is the dot character used to split qualified field names.
	dotSeparator = "."
)

// fieldSegmentFinder is an internal interface used to mock the TypeQuerier for white-box
// testing of the deep field resolution logic.
type fieldSegmentFinder interface {
	// findFieldInfoSingleSegment retrieves field information for a single path segment.
	//
	// Takes baseType (goast.Expr) which is the type to search for the field.
	// Takes fieldName (string) which is the name of the field to find.
	// Takes importerPackagePath (string) which is the package path of the importer.
	// Takes importerFilePath (string) which is the file path of the importer.
	//
	// Returns *inspector_dto.FieldInfo which contains the field details, or nil if not
	// found.
	findFieldInfoSingleSegment(
		ctx context.Context,
		baseType goast.Expr,
		fieldName string,
		importerPackagePath, importerFilePath string,
	) *inspector_dto.FieldInfo

	// updateContextForNextSegment updates the resolver context for the next path segment.
	//
	// Takes info (*inspector_dto.FieldInfo) which contains the field information for the
	// current segment.
	//
	// Returns nextPackage (string) which is the package path for the next segment.
	// Returns nextFile (string) which is the file path for the next segment.
	updateContextForNextSegment(ctx context.Context, info *inspector_dto.FieldInfo) (nextPackage, nextFile string)
}

var (
	_ fieldSegmentFinder = (*TypeQuerier)(nil)
)

// deepFieldSearchState holds the state used when walking through a dot-separated field
// path.
type deepFieldSearchState struct {
	// base is the AST expression for the type being checked.
	base goast.Expr

	// pkg is the import path of the package containing the current base type.
	pkg string

	// file is the path to the file used for field lookup.
	file string
}

// FindFieldInfo finds information about a field within a type expression. It handles
// single-segment lookups directly and delegates multi-segment (dot-separated) lookups to
// a specialised helper.
//
// Takes baseType (goast.Expr) which is the type expression to search within.
// Takes fieldName (string) which is the field name to find, possibly dot-separated for
// nested fields.
// Takes importerPackagePath (string) which is the package path of the importing code.
// Takes importerFilePath (string) which is the file path of the importing code.
//
// Returns *inspector_dto.FieldInfo which contains the field details, or nil if baseType
// is nil, fieldName is empty, or the field is not found.
func (ti *TypeQuerier) FindFieldInfo(
	ctx context.Context,
	baseType goast.Expr,
	fieldName string,
	importerPackagePath, importerFilePath string,
) *inspector_dto.FieldInfo {
	if baseType == nil || fieldName == "" {
		return nil
	}

	if strings.Contains(fieldName, dotSeparator) {
		return findFieldInfoDeep(ctx, ti, baseType, fieldName, importerPackagePath, importerFilePath)
	}

	return ti.findFieldInfoSingleSegment(ctx, baseType, fieldName, importerPackagePath, importerFilePath)
}

// updateContextForNextSegment finds the package and file for the next lookup.
//
// The field's canonical path takes precedence over dynamic type resolution. If neither
// supplies a context, the defining struct provides it.
//
// Takes info (*inspector_dto.FieldInfo) which supplies the field metadata.
//
// Returns nextPackage (string) which is the package path for the next lookup.
// Returns nextFile (string) which is the file path for the next lookup.
func (ti *TypeQuerier) updateContextForNextSegment(ctx context.Context, info *inspector_dto.FieldInfo) (nextPackage, nextFile string) {
	if pkg, file, ok := ti.findContextFromCanonicalPath(ctx, info); ok {
		return pkg, file
	}

	if pkg, file, ok := ti.findContextByResolvingType(ctx, info); ok {
		return pkg, file
	}

	return info.DefiningPackagePath, info.DefiningFilePath
}

// findContextFromCanonicalPath finds the package and file for a field's named type.
//
// Takes info (*inspector_dto.FieldInfo) which supplies the type and its canonical package
// path.
//
// Returns pkg (string) which is the canonical package path.
// Returns file (string) which is the type's defining file or, when unknown, the field's
// defining file.
// Returns ok (bool) which is false when the canonical package path is empty.
func (ti *TypeQuerier) findContextFromCanonicalPath(ctx context.Context, info *inspector_dto.FieldInfo) (pkg, file string, ok bool) {
	if info.CanonicalPackagePath == "" {
		return "", "", false
	}

	pkg = info.CanonicalPackagePath
	file = info.DefiningFilePath

	typeName, _, typeOk := DeconstructTypeExpr(info.Type)
	if !typeOk {
		return pkg, file, true
	}

	pkgData, pkgFound := ti.packages.Lookup(ctx, pkg)
	if !pkgFound || pkgData == nil {
		return pkg, file, true
	}

	typeData, typeFound := pkgData.NamedTypes[typeName]
	if !typeFound || typeData == nil || typeData.DefinedInFilePath == "" {
		return pkg, file, true
	}

	return pkg, typeData.DefinedInFilePath, true
}

// findContextByResolvingType is the fallback strategy for discovering a field's origin by
// dynamically resolving its type expression to a DTO.
//
// Takes info (*inspector_dto.FieldInfo) which contains the field whose type should be
// resolved.
//
// Returns pkg (string) which is the package path where the type is defined.
// Returns file (string) which is the file path where the type is defined.
// Returns ok (bool) which indicates whether resolution succeeded.
func (ti *TypeQuerier) findContextByResolvingType(ctx context.Context, info *inspector_dto.FieldInfo) (pkg, file string, ok bool) {
	namedType, _ := ti.ResolveExprToNamedType(ctx, info.Type, info.DefiningPackagePath, info.DefiningFilePath)
	if namedType == nil || namedType.DefinedInFilePath == "" {
		return "", "", false
	}
	file = namedType.DefinedInFilePath

	if packagePath := ti.FindPackagePathForTypeDTO(namedType); packagePath != "" {
		return packagePath, file, true
	}

	if derivedPackagePath := ti.lookupPackagePathForFile(file); derivedPackagePath != "" {
		return derivedPackagePath, file, true
	}

	return "", "", false
}

// FindFieldType returns the type of a named field within a struct type. It is a
// convenience wrapper around FindFieldInfo.
//
// Takes baseType (goast.Expr) which is the struct type to search within.
// Takes fieldName (string) which is the name of the field to find.
// Takes importerPackagePath (string) which is the package path of the importing code.
// Takes importerFilePath (string) which is the file path of the importing code.
//
// Returns goast.Expr which is the field's type, or nil if not found.
func (ti *TypeQuerier) FindFieldType(
	ctx context.Context,
	baseType goast.Expr,
	fieldName string,
	importerPackagePath, importerFilePath string,
) goast.Expr {
	fieldInfo := ti.FindFieldInfo(ctx, baseType, fieldName, importerPackagePath, importerFilePath)
	if fieldInfo == nil {
		return nil
	}

	resolvedType := ti.ResolveToUnderlyingAST(ctx, fieldInfo.Type, fieldInfo.DefiningFilePath)
	if ti.isCompositeType(resolvedType) {
		return resolvedType
	}

	return fieldInfo.Type
}

// isCompositeType checks if the given AST expression represents a composite type.
//
// Takes expression (goast.Expr) which is the expression to check.
//
// Returns bool which is true if the expression is a map, array, channel, pointer,
// function, index, interface, or struct type.
func (*TypeQuerier) isCompositeType(expression goast.Expr) bool {
	if expression == nil {
		return false
	}

	switch expression.(type) {
	case *goast.MapType, *goast.ArrayType, *goast.ChanType, *goast.StarExpr,
		*goast.FuncType, *goast.IndexExpr, *goast.InterfaceType, *goast.StructType:
		return true
	default:
		return false
	}
}

// findFieldInfoSingleSegment performs a single-segment field lookup using the recursive
// searcher.
//
// Takes baseType (goast.Expr) which is the type expression to search within.
// Takes fieldName (string) which is the name of the field to find.
// Takes importerPackagePath (string) which is the package path of the caller.
// Takes importerFilePath (string) which is the file path for resolving context.
//
// Returns *inspector_dto.FieldInfo which contains the field details, or nil if not found.
func (ti *TypeQuerier) findFieldInfoSingleSegment(
	ctx context.Context,
	baseType goast.Expr,
	fieldName string,
	importerPackagePath, importerFilePath string,
) *inspector_dto.FieldInfo {
	if baseType == nil || fieldName == "" {
		return nil
	}

	resolvedBaseType, resolvedFilePath := ti.ResolveToUnderlyingASTWithContext(ctx, baseType, importerFilePath)
	resolvedPackagePath := ti.lookupPackagePathForFile(resolvedFilePath)
	if resolvedPackagePath == "" {
		resolvedPackagePath = importerPackagePath
	}

	resolvedBaseType, resolvedPackagePath, resolvedFilePath = ti.switchToDefiningPackageContext(
		ctx, resolvedBaseType, resolvedPackagePath, resolvedFilePath,
	)

	return ti.searchField(ctx, fieldSearchRequest{
		baseType:           resolvedBaseType,
		canonical:          "",
		fieldName:          fieldName,
		packagePath:        resolvedPackagePath,
		filePath:           resolvedFilePath,
		initialPackagePath: importerPackagePath,
		initialFilePath:    importerFilePath,
	})
}

// fieldSearchRequest describes one field search from a resolved base type.
type fieldSearchRequest struct {
	// baseType is the resolved type expression the field is looked up on.
	baseType goast.Expr

	// canonical is the canonical type string of baseType, or empty when it has none.
	canonical string

	// fieldName is the name of the field to find.
	fieldName string

	// packagePath is the import path of the package the base type is read in.
	packagePath string

	// filePath is the file the base type is read in.
	filePath string

	// initialPackagePath is the package path of the original importer.
	initialPackagePath string

	// initialFilePath is the file path of the original importer.
	initialFilePath string
}

// searchField runs the recursive field searcher from a resolved base type.
//
// Takes request (fieldSearchRequest) which describes the search.
//
// Returns *inspector_dto.FieldInfo which contains the field details, or nil if not found.
func (ti *TypeQuerier) searchField(ctx context.Context, request fieldSearchRequest) *inspector_dto.FieldInfo {
	searcher := fsPool.Get()
	defer fsPool.Put(searcher)

	searcher.querier = ti
	searcher.fieldName = request.fieldName
	searcher.initialPackagePath = request.initialPackagePath
	searcher.initialFilePath = request.initialFilePath
	searcher.search(ctx, request.baseType, request.canonical, request.packagePath, request.filePath, nil)

	return searcher.result
}

// switchToDefiningPackageContext resolves a qualified type expression to its named type
// DTO and returns the defining package context.
//
// When normal resolution fails for a qualified expression (e.g. pp.Document), it falls
// back to scanning all loaded packages by name. This handles cases where the importer
// does not directly import the target package, such as generated page packages that
// access promoted fields on types from indirectly referenced packages.
//
// Takes baseType (goast.Expr) which is the type expression to resolve.
// Takes packagePath (string) which is the current package path context.
// Takes filePath (string) which is the current file path context.
//
// Returns goast.Expr which is the possibly updated base type.
// Returns string which is the resolved package path.
// Returns string which is the resolved file path.
func (ti *TypeQuerier) switchToDefiningPackageContext(
	ctx context.Context,
	baseType goast.Expr,
	packagePath, filePath string,
) (resolvedType goast.Expr, resolvedPackagePath string, resolvedFilePath string) {
	namedType, _ := ti.ResolveExprToNamedType(ctx, baseType, packagePath, filePath)
	if namedType != nil {
		if namedType.PackagePath != "" {
			packagePath = namedType.PackagePath
		}
		if namedType.DefinedInFilePath != "" {
			filePath = namedType.DefinedInFilePath
		}
		return baseType, packagePath, filePath
	}

	typeName, pkgAlias, deconstructed := DeconstructTypeExpr(baseType)
	if !deconstructed || pkgAlias == "" {
		return baseType, packagePath, filePath
	}

	definingPackagePath, definingFilePath, found := ti.findPackageByAliasDefiningType(ctx, pkgAlias, typeName)
	if !found {
		return baseType, packagePath, filePath
	}
	if definingFilePath != "" {
		filePath = definingFilePath
	}
	return baseType, definingPackagePath, filePath
}

// findPackageByAliasDefiningType finds a package named pkgAlias that declares typeName.
//
// Packages that fail to materialise are skipped.
//
// Takes pkgAlias (string) which is the package name to match.
// Takes typeName (string) which is the type the package must declare.
//
// Returns packagePath (string) which is the import path of the package found.
// Returns filePath (string) which is the file declaring the type, or empty when unknown.
// Returns found (bool) which is false when no package matches.
func (ti *TypeQuerier) findPackageByAliasDefiningType(ctx context.Context, pkgAlias, typeName string) (packagePath, filePath string, found bool) {
	if ti.packages == nil {
		return "", "", false
	}
	for _, handle := range ti.packages.Handles() {
		if handle.Name() != pkgAlias || !handle.HasNamedType(typeName) {
			continue
		}
		pkg, ok := handle.Package(ctx)
		if !ok {
			continue
		}
		namedType, declared := pkg.NamedTypes[typeName]
		if !declared {
			continue
		}
		return pkg.Path, namedType.DefinedInFilePath, true
	}
	return "", "", false
}

// findDirectField performs a direct lookup for a field on a single named type DTO.
//
// Takes fieldDefiningPackage (*inspector_dto.Package) which is the package that contains
// the type definition.
// Takes namedType (*inspector_dto.Type) which is the type to search for the field.
// Takes fieldName (string) which is the name of the field to find.
// Takes substitution (genericSubstitution) which maps generic type parameters to their
// concrete type arguments and, where known, their canonical strings.
// Takes initialPackagePath (string) which is the original importer's package path, used
// to resolve substituted generic type arguments that may reference packages not imported
// by the field-defining type.
// Takes initialFilePath (string) which is the original importer's file path for the same
// resolution purpose.
//
// Returns *inspector_dto.FieldInfo which contains the field details, or nil if the field
// is not found or inputs are nil.
func (ti *TypeQuerier) findDirectField(
	ctx context.Context,
	fieldDefiningPackage *inspector_dto.Package,
	namedType *inspector_dto.Type,
	fieldName string,
	substitution genericSubstitution,
	initialPackagePath, initialFilePath string,
) *inspector_dto.FieldInfo {
	if namedType == nil || fieldDefiningPackage == nil {
		return nil
	}

	for _, field := range namedType.Fields {
		if field.Name == fieldName {
			if namedType.DefinedInFilePath == "" {
				return nil
			}
			return ti.createFieldInfo(ctx, fieldResolutionContext{
				Field:              field,
				DefiningPackage:    fieldDefiningPackage,
				DefiningFilePath:   namedType.DefinedInFilePath,
				SubstitutionMap:    substitution.expressions,
				CanonicalArguments: substitution.canonicals,
				ParentTypeName:     namedType.Name,
				InitialPackagePath: initialPackagePath,
				InitialFilePath:    initialFilePath,
			})
		}
	}
	return nil
}

// fieldResolutionContext bundles the resolution parameters for createFieldInfo.
type fieldResolutionContext struct {
	// Field holds the raw field definition to resolve.
	Field *inspector_dto.Field

	// DefiningPackage holds the package where the field is declared.
	DefiningPackage *inspector_dto.Package

	// DefiningFilePath holds the file path where the field is declared.
	DefiningFilePath string

	// SubstitutionMap holds the generic type argument substitutions to apply.
	SubstitutionMap map[string]goast.Expr

	// CanonicalArguments holds the canonical strings of the substituted type arguments,
	// where the instantiation carried one.
	CanonicalArguments map[string]string

	// ParentTypeName holds the name of the type that owns the field.
	ParentTypeName string

	// InitialPackagePath holds the package path of the original importer.
	InitialPackagePath string

	// InitialFilePath holds the file path of the original importer.
	InitialFilePath string
}

// createFieldInfo builds a rich FieldInfo DTO from a raw Field DTO.
//
// The InitialPackagePath and InitialFilePath on the resolution context provide the
// original importer's context, used to resolve substituted generic type arguments that
// may reference packages not imported by the field-defining type.
//
// Takes resolution (fieldResolutionContext) which bundles the field, package, file path,
// substitution map, and importer context for resolution.
//
// Returns *inspector_dto.FieldInfo which contains the fully resolved field metadata
// including type information and package paths.
func (ti *TypeQuerier) createFieldInfo(
	ctx context.Context,
	resolution fieldResolutionContext,
) *inspector_dto.FieldInfo {
	propName, isRequired := parseFieldTags(resolution.Field)
	initialAST := FieldTypeExpression(resolution.Field)
	fieldTypeAST := typesubst.Type(initialAST, resolution.SubstitutionMap)

	canonicalPath, pkgAlias := ti.resolveFieldPackageIdentifiers(
		ctx, fieldTypeAST, resolution.Field, resolution.DefiningPackage, resolution.DefiningFilePath, resolution.InitialPackagePath, resolution.InitialFilePath,
	)

	resolvedAST, finalPath, finalAlias := ti.handleUnqualifiedIdentifier(
		ctx, fieldTypeAST, resolution.DefiningPackage, resolution.DefiningFilePath, canonicalPath, pkgAlias,
	)

	return &inspector_dto.FieldInfo{
		Name:                 resolution.Field.Name,
		Type:                 resolvedAST,
		PackageAlias:         finalAlias,
		CanonicalPackagePath: finalPath,
		CanonicalTypeString:  fieldCanonicalTypeString(resolution.Field, initialAST, fieldTypeAST, resolution.CanonicalArguments),
		IsRequired:           isRequired,
		PropName:             propName,
		SubstMap:             resolution.SubstitutionMap,
		ParentTypeName:       resolution.ParentTypeName,
		DefiningFilePath:     resolution.DefiningFilePath,
		DefiningPackagePath:  resolution.DefiningPackage.Path,
		DefinitionLine:       resolution.Field.DefinitionLine,
		DefinitionColumn:     resolution.Field.DefinitionColumn,
		RawTag:               resolution.Field.RawTag,
		InitialPackagePath:   resolution.InitialPackagePath,
		InitialFilePath:      resolution.InitialFilePath,
	}
}

// resolveFieldPackageIdentifiers determines the canonical import path and local package
// alias for a field's type.
//
// Takes fieldTypeAST (goast.Expr) which is the AST expression for the field's type.
// Takes field (*inspector_dto.Field) which contains the field metadata.
// Takes fieldDefiningPackage (*inspector_dto.Package) which is the package where the
// field is defined.
// Takes fieldDefiningFilePath (string) which is the file path where the field is defined.
// Takes initialPackagePath (string) which is the original importer's package path, used
// as a fallback for resolving qualified types from generic type arguments.
// Takes initialFilePath (string) which is the original importer's file path, used as a
// fallback for resolving qualified types from generic type arguments.
//
// Returns canonicalPath (string) which is the resolved canonical import path.
// Returns pkgAlias (string) which is the local package alias for the type.
func (ti *TypeQuerier) resolveFieldPackageIdentifiers(
	ctx context.Context,
	fieldTypeAST goast.Expr,
	field *inspector_dto.Field,
	fieldDefiningPackage *inspector_dto.Package,
	fieldDefiningFilePath string,
	initialPackagePath, initialFilePath string,
) (canonicalPath, pkgAlias string) {
	_, pkgAliasFromAST, _ := DeconstructTypeExpr(fieldTypeAST)

	if pkgAliasFromAST == "" {
		canonicalPath, pkgAlias = fieldDefiningPackage.Path, fieldDefiningPackage.Name
	} else if path, found := fieldQualifierPath(field, pkgAliasFromAST); found {
		canonicalPath, pkgAlias = path, pkgAliasFromAST
	} else {
		canonicalPath, pkgAlias = ti.resolveQualifiedFieldTypeWithFallback(
			ctx, pkgAliasFromAST, fieldDefiningPackage, fieldDefiningFilePath, initialPackagePath, initialFilePath,
		)
	}

	if field.PackagePath != "" {
		canonicalPath = field.PackagePath
	}

	return canonicalPath, pkgAlias
}

// resolveQualifiedFieldTypeWithFallback resolves a field's package alias in the defining
// file, then in the importing file.
//
// A substituted generic argument can refer to a package imported only by the caller.
//
// Takes pkgAliasFromAST (string) which is the alias in the source expression.
// Takes fieldDefiningPackage (*inspector_dto.Package) which declares the field.
// Takes fieldDefiningFilePath (string) which locates the field's defining file.
// Takes initialPackagePath (string) which identifies the original importer.
// Takes initialFilePath (string) which supplies the importer's file scope.
//
// Returns canonicalPath (string) which is the resolved import path or the original alias
// when neither scope resolves it.
// Returns pkgAlias (string) which is the original alias.
func (ti *TypeQuerier) resolveQualifiedFieldTypeWithFallback(
	ctx context.Context,
	pkgAliasFromAST string,
	fieldDefiningPackage *inspector_dto.Package,
	fieldDefiningFilePath string,
	initialPackagePath, initialFilePath string,
) (canonicalPath, pkgAlias string) {
	_, l := logger_domain.From(ctx, log)
	canonicalPath, pkgAlias = resolveQualifiedFieldType(pkgAliasFromAST, fieldDefiningPackage, fieldDefiningFilePath)

	l.Trace(ctx, "[resolveQualifiedFieldTypeWithFallback] Initial resolution",
		logger_domain.String("alias", pkgAliasFromAST),
		logger_domain.String("resolved_path", canonicalPath),
		logger_domain.String("field_pkg", fieldDefiningPackage.Path),
		logger_domain.String("initial_pkg", initialPackagePath),
		logger_domain.String("initial_file", initialFilePath),
	)

	if canonicalPath == pkgAliasFromAST && initialPackagePath != "" && initialFilePath != "" {
		initialPackage, ok := ti.packages.Lookup(ctx, initialPackagePath)
		if ok && initialPackage != nil {
			altPath, altAlias := resolveQualifiedFieldType(pkgAliasFromAST, initialPackage, initialFilePath)
			l.Trace(ctx, "[resolveQualifiedFieldTypeWithFallback] Fallback resolution",
				logger_domain.String("alias", pkgAliasFromAST),
				logger_domain.String("alt_path", altPath),
				logger_domain.String("alt_alias", altAlias),
			)
			if altPath != pkgAliasFromAST {
				return altPath, altAlias
			}
		} else {
			l.Trace(ctx, "[resolveQualifiedFieldTypeWithFallback] Fallback failed - initial pkg not found",
				logger_domain.String("initial_pkg", initialPackagePath),
				logger_domain.Bool("found_in_map", ok),
			)
		}
	}

	return canonicalPath, pkgAlias
}

// handleUnqualifiedIdentifier checks a resolved type AST for special cases like
// dot-imports or missing qualifications.
//
// Takes resolvedAST (goast.Expr) which is the type expression to check.
// Takes fieldDefiningPackage (*inspector_dto.Package) which provides the package context
// where the field is defined.
// Takes fieldDefiningFilePath (string) which is the path to the source file.
// Takes canonicalPath (string) which is the canonical import path of the type.
// Takes pkgAlias (string) which is the current package alias.
//
// Returns finalAST (goast.Expr) which is the potentially re-qualified AST.
// Returns finalPath (string) which is the updated canonical path.
// Returns finalAlias (string) which is the updated package alias.
func (ti *TypeQuerier) handleUnqualifiedIdentifier(
	ctx context.Context,
	resolvedAST goast.Expr,
	fieldDefiningPackage *inspector_dto.Package,
	fieldDefiningFilePath, canonicalPath, pkgAlias string,
) (finalAST goast.Expr, finalPath, finalAlias string) {
	identifier, ok := resolvedAST.(*goast.Ident)
	if !ok {
		return resolvedAST, canonicalPath, pkgAlias
	}

	if dotType, dotPackageName := ti.findNamedTypeInDotPackage(ctx, identifier.Name, fieldDefiningPackage.Path, fieldDefiningFilePath); dotType != nil {
		newAST := &goast.SelectorExpr{X: goast.NewIdent(dotPackageName), Sel: identifier}
		newPath := ""
		if fileImports, ok := fieldDefiningPackage.FileImports[fieldDefiningFilePath]; ok {
			newPath = fileImports[dotSeparator]
		}
		return newAST, newPath, dotPackageName
	}

	if canonicalPath != fieldDefiningPackage.Path && canonicalPath != "" {
		if correctAlias := findCorrectAliasForPath(fieldDefiningPackage, fieldDefiningFilePath, canonicalPath); correctAlias != "" {
			newAST := &goast.SelectorExpr{X: goast.NewIdent(correctAlias), Sel: identifier}
			return newAST, canonicalPath, correctAlias
		}
	}
	return resolvedAST, canonicalPath, pkgAlias
}

// findFieldInfoDeep resolves a dotted field path.
//
// Takes finder (fieldSegmentFinder) which resolves single field segments.
// Takes baseType (goast.Expr) which is the starting type for resolution.
// Takes fieldName (string) which is the dot-separated field path to resolve.
// Takes importerPackagePath (string) which is the package context for lookups.
// Takes importerFilePath (string) which is the file context for lookups.
//
// Returns *inspector_dto.FieldInfo which contains the resolved field info, or nil when
// any part of the path cannot be found.
func findFieldInfoDeep(
	ctx context.Context,
	finder fieldSegmentFinder,
	baseType goast.Expr,
	fieldName string,
	importerPackagePath, importerFilePath string,
) *inspector_dto.FieldInfo {
	segments := strings.Split(fieldName, dotSeparator)
	var lastInfo *inspector_dto.FieldInfo

	state := deepFieldSearchState{
		base: baseType,
		pkg:  importerPackagePath,
		file: importerFilePath,
	}

	_, l := logger_domain.From(ctx, log)
	for i, segment := range segments {
		info := finder.findFieldInfoSingleSegment(ctx, state.base, segment, state.pkg, state.file)
		if info == nil {
			l.Warn(ctx, "[DEEP-DIVE] Segment lookup FAILED. Halting resolution.",
				logger_domain.String("failed_segment", segment),
				logger_domain.String("on_base_ast", goastutil.ASTToTypeString(state.base)),
				logger_domain.String("in_pkg_context", state.pkg),
			)
			return nil
		}
		lastInfo = info

		isLastSegment := i == len(segments)-1
		if !isLastSegment {
			state = prepareForNextSegment(ctx, finder, info, state)
		}
	}

	if lastInfo != nil {
		lastInfo.PropName = fieldName
	}

	return lastInfo
}

// prepareForNextSegment transforms the state for the subsequent step of a deep field
// search. It determines the next AST base expression and the next file/package context.
//
// Takes finder (fieldSegmentFinder) which resolves single field segments and updates the
// lookup context.
// Takes info (*inspector_dto.FieldInfo) which contains the resolved field information
// from the current segment.
//
// Returns deepFieldSearchState which holds the updated base type, package path, and file
// path for the next segment lookup.
func prepareForNextSegment(ctx context.Context, finder fieldSegmentFinder, info *inspector_dto.FieldInfo, _ deepFieldSearchState) deepFieldSearchState {
	resolvedType := info.Type
	if querier, ok := finder.(*TypeQuerier); ok {
		resolvedType = querier.ResolveToUnderlyingAST(ctx, info.Type, info.DefiningFilePath)
	}

	nextBaseAST := goastutil.UnqualifyTypeExpr(resolvedType)

	infoForContext := *info
	infoForContext.Type = resolvedType

	nextPackage, nextFile := finder.updateContextForNextSegment(ctx, &infoForContext)

	return deepFieldSearchState{
		base: nextBaseAST,
		pkg:  nextPackage,
		file: nextFile,
	}
}

// parseFieldTags extracts the property name and required status from a field's struct
// tags.
//
// Takes field (*inspector_dto.Field) which holds the struct field metadata.
//
// Returns propName (string) which is the property name from the "prop" tag, or the field
// name if no tag is set.
// Returns isRequired (bool) which is true when the field is marked as required.
func parseFieldTags(field *inspector_dto.Field) (propName string, isRequired bool) {
	tags := inspector_dto.ParseStructTag(field.RawTag)
	isRequired = isFieldRequired(tags)

	propName = field.Name
	if taggedName, ok := tags["prop"]; ok {
		propName, _, _ = strings.Cut(taggedName, ",")
	}
	return propName, isRequired
}

// isFieldRequired checks whether a field has the required validation tag.
//
// Takes tags (map[string]string) which holds the struct field tags.
//
// Returns bool which is true if the validate tag contains "required".
func isFieldRequired(tags map[string]string) bool {
	validateTag, ok := tags["validate"]
	return ok && strings.Contains(validateTag, "required")
}

// resolveQualifiedFieldType finds the full import path for a type that includes a package
// name (e.g., "models.User").
//
// Takes pkgAliasFromAST (string) which is the package alias found in the source code.
// Takes fieldDefiningPackage (*inspector_dto.Package) which is the package where the
// field is defined.
// Takes fieldDefiningFilePath (string) which is the path to the file that contains the
// field.
//
// Returns canonicalPath (string) which is the full import path for the package.
// Returns pkgAlias (string) which is the package alias from the source code.
func resolveQualifiedFieldType(
	pkgAliasFromAST string,
	fieldDefiningPackage *inspector_dto.Package,
	fieldDefiningFilePath string,
) (canonicalPath, pkgAlias string) {
	pkgAlias = pkgAliasFromAST

	if fieldDefiningPackage.Name == pkgAliasFromAST {
		return fieldDefiningPackage.Path, pkgAlias
	}

	if fileImports, ok := fieldDefiningPackage.FileImports[fieldDefiningFilePath]; ok {
		if path, found := fileImports[pkgAliasFromAST]; found {
			return path, pkgAlias
		}
	}

	return pkgAliasFromAST, pkgAlias
}

// findCorrectAliasForPath finds the correct import alias for a given canonical path
// within a file's scope.
//
// Takes fieldDefiningPackage (*inspector_dto.Package) which provides the package
// containing file import information.
// Takes fieldDefiningFilePath (string) which specifies the file to search for imports.
// Takes canonicalPath (string) which is the import path to find an alias for.
//
// Returns string which is the import alias, or empty string if not found.
func findCorrectAliasForPath(fieldDefiningPackage *inspector_dto.Package, fieldDefiningFilePath, canonicalPath string) string {
	if fileImports, ok := fieldDefiningPackage.FileImports[fieldDefiningFilePath]; ok {
		for alias, path := range fileImports {
			if path == canonicalPath && alias != dotSeparator && alias != "_" {
				return alias
			}
		}
	}
	return ""
}
