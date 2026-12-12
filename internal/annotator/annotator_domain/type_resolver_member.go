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
	"fmt"

	goast "go/ast"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safeconv"
)

// tryResolveField looks up a field on a struct type.
//
// Handles full field resolution, including:
//   - switching context for external packages
//   - resolving type aliases
//   - working out if the type can be converted to a string
//   - mapping virtual locations to original locations
//
// Takes analysisContext (*AnalysisContext) which provides the current analysis state.
// Takes baseAnn (*ast_domain.GoGeneratorAnnotation) which is the annotation for the
// struct type to search.
// Takes propName (string) which is the name of the field to find.
// Takes location (ast_domain.Location) which is the source location for the result
// annotation.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the annotation for the found field,
// or nil if not found.
// Returns map[string]goast.Expr which contains any type parameters.
// Returns bool which shows whether the field was found.
func (tr *TypeResolver) tryResolveField(
	ctx context.Context,
	analysisContext *AnalysisContext,
	baseAnn *ast_domain.GoGeneratorAnnotation,
	propName string,
	location ast_domain.Location,
) (*ast_domain.GoGeneratorAnnotation, map[string]goast.Expr, bool) {
	ctx, l := logger_domain.From(ctx, log)
	if baseAnn == nil || baseAnn.ResolvedType == nil || baseAnn.ResolvedType.TypeExpression == nil {
		return nil, nil, false
	}

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "[tryResolveField] Starting field lookup",
			logger_domain.String("property_name", propName),
			logger_domain.String("on_base_type", goastutil.ASTToTypeString(baseAnn.ResolvedType.TypeExpression, baseAnn.ResolvedType.PackageAlias)),
			logger_domain.String("initial_context_pkg", analysisContext.CurrentGoFullPackagePath),
			logger_domain.String("initial_context_file", analysisContext.CurrentGoSourcePath),
		)
	}

	importerPackagePath, importerFilePath := tr.determineFieldLookupContext(ctx, analysisContext, baseAnn)

	resolvedBaseTypeAST, effectivePackagePath, effectiveFilePath := tr.resolveBaseType(ctx, baseAnn, importerPackagePath, importerFilePath)

	baseCanonical := ""
	if _, vouched := tr.inspector.ResolveCanonicalUnderlyingAST(baseAnn.ResolvedType.TypeExpression, baseAnn.ResolvedType.CanonicalTypeString); vouched {
		baseCanonical = baseAnn.ResolvedType.CanonicalTypeString
	}
	fieldInfo := tr.inspectFieldInType(ctx, fieldLookupBase{
		typeExpression: resolvedBaseTypeAST,
		canonical:      baseCanonical,
		packageAlias:   baseAnn.ResolvedType.PackageAlias,
	}, propName, effectivePackagePath, effectiveFilePath)
	if fieldInfo == nil {
		return nil, nil, false
	}

	return tr.buildFieldAnnotation(ctx, analysisContext, baseAnn, fieldInfo, location)
}

// determineFieldLookupContext finds the package and file paths to use when looking up
// fields.
//
// Takes analysisContext (*AnalysisContext) which provides the current analysis state.
// Takes baseAnn (*ast_domain.GoGeneratorAnnotation) which describes the base type being
// analysed.
//
// Returns importerPackagePath (string) which is the package path to use for field
// lookups.
// Returns importerFilePath (string) which is the file path to use for field lookups.
func (tr *TypeResolver) determineFieldLookupContext(
	ctx context.Context,
	analysisContext *AnalysisContext,
	baseAnn *ast_domain.GoGeneratorAnnotation,
) (importerPackagePath, importerFilePath string) {
	ctx, l := logger_domain.From(ctx, log)
	importerPackagePath = analysisContext.CurrentGoFullPackagePath
	importerFilePath = analysisContext.CurrentGoSourcePath

	if baseAnn.ResolvedType.CanonicalPackagePath != "" {
		return tr.switchContextForExternalType(ctx, baseAnn, importerPackagePath, importerFilePath)
	}

	l.Trace(ctx, "[tryResolveField] No context switch needed; base type is in the current package.")
	return importerPackagePath, importerFilePath
}

// switchContextForExternalType switches the lookup context to an external package.
//
// This helper implements two strategies for determining the correct file context:
//  1. Find the type DTO and use its defining file (when TypeExpr is valid in canonical
//     context)
//  2. Use any file from the canonical package (when TypeExpr has qualifiers only valid
//     from parent context)
//
// Takes baseAnn (*ast_domain.GoGeneratorAnnotation) which contains the resolved type
// information for the external type.
// Takes importerPackagePath (string) which is the package path of the importing context.
// Takes importerFilePath (string) which is the file path of the importing context.
//
// Returns newPackagePath (string) which is the package path to use for the new context.
// Returns newFilePath (string) which is the file path to use for the new context.
func (tr *TypeResolver) switchContextForExternalType(
	ctx context.Context,
	baseAnn *ast_domain.GoGeneratorAnnotation,
	importerPackagePath, importerFilePath string) (newPackagePath,
	newFilePath string,
) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "[tryResolveField] Context Switch needed for external package.",
		logger_domain.String("target_pkg", baseAnn.ResolvedType.CanonicalPackagePath))

	baseTypeDto, _ := tr.resolveNamedTypeInfo(
		ctx,
		baseAnn.ResolvedType.TypeExpression,
		baseAnn.ResolvedType.CanonicalTypeString,
		baseAnn.ResolvedType.CanonicalPackagePath,
		importerFilePath,
	)
	if baseTypeDto != nil && baseTypeDto.DefinedInFilePath != "" {
		newPackagePath = baseAnn.ResolvedType.CanonicalPackagePath
		newFilePath = baseTypeDto.DefinedInFilePath
		if importerFilePath != newFilePath && l.Enabled(ctx, logger_domain.LevelTrace) {
			l.Trace(ctx, "[tryResolveField] Context Switch: Found authoritative defining file.",
				logger_domain.String("old_file", importerFilePath),
				logger_domain.String("new_file", newFilePath))
		}
		return newPackagePath, newFilePath
	}

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "[tryResolveField] Context Switch: Could not find DTO for base type. Trying parent package context.",
			logger_domain.String("type_to_find", goastutil.ASTToTypeString(baseAnn.ResolvedType.TypeExpression, baseAnn.ResolvedType.PackageAlias)),
			logger_domain.String("canonical_pkg", baseAnn.ResolvedType.CanonicalPackagePath))
	}

	pkgFiles := tr.inspector.GetFilesForPackage(baseAnn.ResolvedType.CanonicalPackagePath)
	if len(pkgFiles) > 0 {
		newPackagePath = baseAnn.ResolvedType.CanonicalPackagePath
		newFilePath = pkgFiles[0]
		l.Trace(ctx, "[tryResolveField] Context Switch: Using file from canonical package.",
			logger_domain.String("new_pkg", newPackagePath),
			logger_domain.String("new_file", newFilePath))
		return newPackagePath, newFilePath
	}

	if definingFile := tr.findDefiningFileFromTypeData(baseAnn.ResolvedType.TypeExpression, baseAnn.ResolvedType.CanonicalPackagePath); definingFile != "" {
		newPackagePath = baseAnn.ResolvedType.CanonicalPackagePath
		l.Trace(ctx, "[tryResolveField] Context Switch: Found defining file via type name lookup in canonical package.",
			logger_domain.String("new_pkg", newPackagePath),
			logger_domain.String("new_file", definingFile))
		return newPackagePath, definingFile
	}

	l.Trace(ctx, "[tryResolveField] Context Switch: No files found for canonical package. Keeping original context.",
		logger_domain.String("keeping_pkg", importerPackagePath),
		logger_domain.String("keeping_file", importerFilePath))
	return importerPackagePath, importerFilePath
}

// findDefiningFileFromTypeData looks up a type by name in the canonical package's type
// data and returns the file where it is defined. This handles the case where external
// packages loaded from export data have no file imports registered, but their named types
// still carry the defining file path.
//
// Takes typeExpression (goast.Expr) which is the type expression to look up.
// Takes canonicalPackagePath (string) which is the canonical package path.
//
// Returns string which is the defining file path, or empty if not found.
func (tr *TypeResolver) findDefiningFileFromTypeData(typeExpression goast.Expr, canonicalPackagePath string) string {
	typeName, _, ok := inspector_domain.DeconstructTypeExpr(typeExpression)
	if !ok || typeName == "" {
		return ""
	}

	allPackages := tr.inspector.GetAllPackages()
	canonicalPackage, found := allPackages[canonicalPackagePath]
	if !found || canonicalPackage == nil {
		return ""
	}

	namedType, exists := canonicalPackage.NamedTypes[typeName]
	if !exists || namedType == nil {
		return ""
	}

	return namedType.DefinedInFilePath
}

// resolveBaseType resolves the base type through any aliases and determines the effective
// context.
//
// This helper extracts the logic of resolving type aliases and determining which context
// (package path and file path) should be used for subsequent inspector queries.
//
// Takes baseAnn (*ast_domain.GoGeneratorAnnotation) which specifies the type annotation
// to resolve.
// Takes importerPackagePath (string) which is the package path of the caller.
// Takes importerFilePath (string) which is the file path of the caller.
//
// Returns resolvedAST (goast.Expr) which is the resolved type expression.
// Returns effectivePackagePath (string) which is the package path to use for subsequent
// lookups.
// Returns effectiveFilePath (string) which is the file path to use for subsequent
// lookups.
func (tr *TypeResolver) resolveBaseType(
	ctx context.Context,
	baseAnn *ast_domain.GoGeneratorAnnotation,
	importerPackagePath, importerFilePath string,
) (resolvedAST goast.Expr, effectivePackagePath, effectiveFilePath string) {
	resolvedBaseTypeAST, resolvedFilePath := tr.resolveUnderlyingTypeASTWithContext(ctx, baseAnn.ResolvedType.TypeExpression, baseAnn.ResolvedType.CanonicalTypeString, importerFilePath)
	tr.logAliasResolution(ctx, baseAnn.ResolvedType.TypeExpression, resolvedBaseTypeAST, baseAnn.ResolvedType.PackageAlias)

	effectiveFilePath = importerFilePath
	effectivePackagePath = importerPackagePath
	if resolvedFilePath != "" && resolvedFilePath != importerFilePath {
		effectiveFilePath = resolvedFilePath
		if resolvedPackage := tr.inspector.PackagePathForFile(resolvedFilePath); resolvedPackage != "" {
			effectivePackagePath = resolvedPackage
		}
	}

	return resolvedBaseTypeAST, effectivePackagePath, effectiveFilePath
}

// inspectFieldInType calls the inspector to find field information and logs the result.
//
// This helper encapsulates the inspector call and result logging, making the main
// tryResolveField function more focused on the high-level flow.
//
// Takes base (fieldLookupBase) which is the resolved base type to search within.
// Takes propName (string) which is the name of the field to find.
// Takes effectivePackagePath (string) which is the package path for resolution.
// Takes effectiveFilePath (string) which is the file path for resolution.
//
// Returns *inspector_dto.FieldInfo which contains the field details, or nil if the field
// is not found.
func (tr *TypeResolver) inspectFieldInType(
	ctx context.Context,
	base fieldLookupBase,
	propName, effectivePackagePath, effectiveFilePath string,
) *inspector_dto.FieldInfo {
	ctx, l := logger_domain.From(ctx, log)
	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "[tryResolveField] Calling inspector.FindFieldInfo",
			logger_domain.String("property_name", propName),
			logger_domain.String("on_resolved_type", goastutil.ASTToTypeString(base.typeExpression, base.packageAlias)),
			logger_domain.String("using_pkg_context", effectivePackagePath),
			logger_domain.String("using_file_context", effectiveFilePath),
		)
	}
	fieldInfo := tr.inspector.FindFieldInfoCanonical(
		ctx,
		base.typeExpression,
		base.canonical,
		propName,
		effectivePackagePath,
		effectiveFilePath,
	)

	if fieldInfo == nil {
		l.Trace(ctx, "[tryResolveField] Inspector returned no FieldInfo. Field not found.")
		return nil
	}

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "[tryResolveField] Inspector returned FieldInfo successfully.",
			logger_domain.String("found_field_name", fieldInfo.Name),
			logger_domain.String("field_type", goastutil.ASTToTypeString(fieldInfo.Type, fieldInfo.PackageAlias)),
			logger_domain.String("field_canonical_pkg", fieldInfo.CanonicalPackagePath),
		)
	}
	return fieldInfo
}

// logAliasResolution logs whether a type was resolved through an alias.
//
// Takes original (goast.Expr) which is the type expression before lookup.
// Takes resolved (goast.Expr) which is the type expression after lookup.
// Takes packageAlias (string) which is the package alias used for formatting.
func (*TypeResolver) logAliasResolution(
	ctx context.Context,
	original, resolved goast.Expr,
	packageAlias string,
) {
	ctx, l := logger_domain.From(ctx, log)
	if !l.Enabled(ctx, logger_domain.LevelTrace) {
		return
	}
	originalTypeString := goastutil.ASTToTypeString(original, packageAlias)
	resolvedTypeString := goastutil.ASTToTypeString(resolved, packageAlias)
	if originalTypeString != resolvedTypeString {
		l.Trace(ctx, "[tryResolveField] Alias Resolution: Base type was resolved through an alias.",
			logger_domain.String("original_type", originalTypeString),
			logger_domain.String("resolved_underlying_type", resolvedTypeString),
		)
		return
	}
	l.Trace(ctx, "[tryResolveField] Alias Resolution: Base type is not an alias.")
}

// buildFieldAnnotation constructs the final annotation for a resolved field.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis state, source
// paths, and logger.
// Takes fieldInfo (*inspector_dto.FieldInfo) which contains the resolved field details
// including type, location, and tags.
// Takes location (ast_domain.Location) which is the source location of the field access
// expression.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the complete annotation for the
// field with resolved type, symbol, and stringability information.
// Returns map[string]goast.Expr which contains any generic type parameter substitutions
// from the field's parent type.
// Returns bool which is always true since the call only happens when the field has been
// found.
func (tr *TypeResolver) buildFieldAnnotation(
	ctx context.Context,
	analysisContext *AnalysisContext,
	_ *ast_domain.GoGeneratorAnnotation,
	fieldInfo *inspector_dto.FieldInfo,
	location ast_domain.Location,
) (*ast_domain.GoGeneratorAnnotation, map[string]goast.Expr, bool) {
	ctx, l := logger_domain.From(ctx, log)
	finalFieldTypeAST := tr.resolveUnderlyingTypeAST(ctx, fieldInfo.Type, fieldInfo.CanonicalTypeString, fieldInfo.DefiningFilePath)
	canonicalTypeString := fieldInfo.CanonicalTypeString
	if goastutil.ASTToTypeString(finalFieldTypeAST) != goastutil.ASTToTypeString(fieldInfo.Type) {
		canonicalTypeString = ""
		if l.Enabled(ctx, logger_domain.LevelTrace) {
			l.Trace(ctx, "[tryResolveField] Alias Resolution: Resolved field's own type.",
				logger_domain.String("original_field_type", goastutil.ASTToTypeString(fieldInfo.Type, fieldInfo.PackageAlias)),
				logger_domain.String("final_field_type", goastutil.ASTToTypeString(finalFieldTypeAST)),
			)
		}
	}

	finalCanonicalPath, finalPackageAlias := tr.correctFieldTypeContext(ctx, fieldInfo, finalFieldTypeAST)

	resolvedTypeInfo := &ast_domain.ResolvedTypeInfo{
		TypeExpression:          finalFieldTypeAST,
		PackageAlias:            finalPackageAlias,
		CanonicalPackagePath:    finalCanonicalPath,
		CanonicalTypeString:     canonicalTypeString,
		IsSynthetic:             false,
		IsExportedPackageSymbol: false,
		InitialPackagePath:      analysisContext.CurrentGoFullPackagePath,
		InitialFilePath:         analysisContext.CurrentGoSourcePath,
		UnderlyingTypeString:    "",
	}

	stringability, isPointer := tr.determineStringability(ctx, analysisContext, resolvedTypeInfo)
	l.Trace(ctx, "[tryResolveField] Determined stringability for field type.",
		logger_domain.Int("stringability_code", stringability),
		logger_domain.Bool("is_pointer_to_stringable", isPointer),
	)

	virtualLocation := ast_domain.Location{Line: safeconv.IntToInt32(fieldInfo.DefinitionLine), Column: safeconv.IntToInt32(fieldInfo.DefinitionColumn)}
	originalDefLocation := tr.unmapVirtualLocationToOriginal(analysisContext, fieldInfo.DefiningFilePath, virtualLocation)

	finalAnnotation := newAnnotationFull(resolvedTypeInfo, &analysisContext.SFCSourcePath, stringability)
	finalAnnotation.ParentTypeName = &fieldInfo.ParentTypeName
	finalAnnotation.GeneratedSourcePath = &fieldInfo.DefiningFilePath
	finalAnnotation.Symbol = &ast_domain.ResolvedSymbol{
		Name:                fieldInfo.Name,
		ReferenceLocation:   location,
		DeclarationLocation: originalDefLocation,
	}
	finalAnnotation.FieldTag = &fieldInfo.RawTag
	finalAnnotation.IsPointerToStringable = isPointer

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "[tryResolveField] SUCCESS: Field resolved. Returning full annotation.",
			logger_domain.String("final_type", goastutil.ASTToTypeString(finalAnnotation.ResolvedType.TypeExpression, finalAnnotation.ResolvedType.PackageAlias)),
		)
	}
	return finalAnnotation, fieldInfo.SubstMap, true
}

// correctFieldTypeContext fixes the package path and alias for a resolved field type when
// the original values are incorrect.
//
// Takes fieldInfo (*inspector_dto.FieldInfo) which contains the field details.
// Takes finalFieldTypeAST (goast.Expr) which is the AST node for the field type.
//
// Returns finalCanonicalPath (string) which is the fixed package path.
// Returns finalPackageAlias (string) which is the fixed package alias.
func (tr *TypeResolver) correctFieldTypeContext(
	ctx context.Context,
	fieldInfo *inspector_dto.FieldInfo,
	finalFieldTypeAST goast.Expr,
) (finalCanonicalPath, finalPackageAlias string) {
	ctx, l := logger_domain.From(ctx, log)
	finalCanonicalPath = fieldInfo.CanonicalPackagePath
	finalPackageAlias = fieldInfo.PackageAlias

	if !tr.fieldTypeNeedsCorrection(finalFieldTypeAST, fieldInfo) {
		return finalCanonicalPath, finalPackageAlias
	}

	l.Trace(ctx, "[tryResolveField] Correcting context for resolved alias.")
	correctedPath, correctedAlias := tr.resolveCorrectFieldContext(ctx, fieldInfo, finalFieldTypeAST)

	if correctedPath != "" {
		finalCanonicalPath = correctedPath
	}
	if correctedAlias != "" {
		finalPackageAlias = correctedAlias
	}

	return finalCanonicalPath, finalPackageAlias
}

// fieldTypeNeedsCorrection checks if the resolved field type differs from the original.
//
// Takes finalFieldTypeAST (goast.Expr) which is the resolved type expression.
// Takes fieldInfo (*inspector_dto.FieldInfo) which contains the original type.
//
// Returns bool which is true when the types differ and need correction.
func (*TypeResolver) fieldTypeNeedsCorrection(finalFieldTypeAST goast.Expr, fieldInfo *inspector_dto.FieldInfo) bool {
	return goastutil.ASTToTypeString(finalFieldTypeAST) != goastutil.ASTToTypeString(fieldInfo.Type)
}

// resolveCorrectFieldContext finds the correct package path and alias for a resolved
// field type.
//
// Takes fieldInfo (*inspector_dto.FieldInfo) which describes the field being resolved.
// Takes finalFieldTypeAST (goast.Expr) which is the AST expression for the field type.
//
// Returns canonicalPath (string) which is the full package path for the type, or empty if
// the type cannot be resolved.
// Returns packageAlias (string) which is the package alias used in the type expression,
// or empty if the type cannot be resolved.
func (tr *TypeResolver) resolveCorrectFieldContext(
	ctx context.Context,
	fieldInfo *inspector_dto.FieldInfo,
	finalFieldTypeAST goast.Expr) (canonicalPath,
	packageAlias string,
) {
	ctx, l := logger_domain.From(ctx, log)
	canonical := ""
	if finalFieldTypeAST == fieldInfo.Type {
		canonical = fieldInfo.CanonicalTypeString
	}
	underlyingTypeDTO, _ := tr.resolveNamedTypeInfo(
		ctx,
		finalFieldTypeAST,
		canonical,
		fieldInfo.DefiningPackagePath,
		fieldInfo.DefiningFilePath,
	)
	if underlyingTypeDTO == nil {
		return "", ""
	}

	trueCanonicalPath := tr.inspector.FindPackagePathForTypeDTO(underlyingTypeDTO)
	if trueCanonicalPath == "" {
		return "", ""
	}

	l.Trace(ctx, "[tryResolveField] Found true canonical path for underlying type.",
		logger_domain.String("path", trueCanonicalPath))

	_, newAlias, _ := inspector_domain.DeconstructTypeExpr(finalFieldTypeAST)
	return trueCanonicalPath, newAlias
}

// tryResolveMethod looks up a method on a type.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis state.
// Takes baseAnn (*ast_domain.GoGeneratorAnnotation) which is the annotation for the type
// to search.
// Takes propName (string) which is the method name to find.
// Takes location (ast_domain.Location) which is the source location for errors.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the method annotation.
// Returns bool which is true when the method was found.
func (tr *TypeResolver) tryResolveMethod(
	ctx context.Context,
	analysisContext *AnalysisContext,
	baseAnn *ast_domain.GoGeneratorAnnotation,
	propName string,
	location ast_domain.Location,
) (*ast_domain.GoGeneratorAnnotation, bool) {
	ctx, l := logger_domain.From(ctx, log)
	if baseAnn == nil || baseAnn.ResolvedType == nil || baseAnn.ResolvedType.TypeExpression == nil {
		return nil, false
	}

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "[tryResolveMethod] Starting method lookup",
			logger_domain.String("property_name", propName),
			logger_domain.String("on_base_type", goastutil.ASTToTypeString(baseAnn.ResolvedType.TypeExpression, baseAnn.ResolvedType.PackageAlias)),
			logger_domain.String("initial_context_pkg", analysisContext.CurrentGoFullPackagePath),
		)
	}

	importerPackagePath, importerFilePath := tr.determineMethodLookupContext(ctx, analysisContext, baseAnn)

	l.Trace(ctx, "[tryResolveMethod] Resolved final context for inspector call",
		logger_domain.String("using_pkg_context", importerPackagePath),
		logger_domain.String("using_file_context", importerFilePath),
	)

	methodInfo := tr.inspector.FindMethodInfoCanonical(
		ctx,
		baseAnn.ResolvedType.TypeExpression,
		baseAnn.ResolvedType.CanonicalTypeString,
		propName,
		importerPackagePath,
		importerFilePath,
	)

	if methodInfo == nil {
		l.Trace(ctx, "[tryResolveMethod] Inspector returned no method info. Method not found.")
		return nil, false
	}

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "[tryResolveMethod] SUCCESS: Found method info.",
			logger_domain.String("signature", methodInfo.Signature.ToSignatureString()),
			logger_domain.Int("defLine", methodInfo.DefinitionLine),
			logger_domain.Int("defColumn", methodInfo.DefinitionColumn),
			logger_domain.String("defFile", methodInfo.DefinitionFilePath))
	}

	return tr.buildMethodAnnotation(analysisContext, baseAnn, methodInfo, propName, location), true
}

// determineMethodLookupContext determines the correct context for method lookup.
//
// Takes analysisContext (*AnalysisContext) which provides the current analysis state.
// Takes baseAnn (*GoGeneratorAnnotation) which contains the base type info.
//
// Returns importerPackagePath (string) which is the package path to use.
// Returns importerFilePath (string) which is the file path to use.
func (tr *TypeResolver) determineMethodLookupContext(
	ctx context.Context,
	analysisContext *AnalysisContext,
	baseAnn *ast_domain.GoGeneratorAnnotation,
) (importerPackagePath, importerFilePath string) {
	importerPackagePath = analysisContext.CurrentGoFullPackagePath
	importerFilePath = analysisContext.CurrentGoSourcePath

	if baseAnn.ResolvedType.CanonicalPackagePath != "" {
		importerPackagePath = baseAnn.ResolvedType.CanonicalPackagePath

		baseTypeDto, _ := tr.resolveNamedTypeInfo(
			ctx,
			baseAnn.ResolvedType.TypeExpression,
			baseAnn.ResolvedType.CanonicalTypeString,
			importerPackagePath,
			importerFilePath,
		)
		if baseTypeDto != nil && baseTypeDto.DefinedInFilePath != "" {
			importerFilePath = baseTypeDto.DefinedInFilePath
		}
	}

	return importerPackagePath, importerFilePath
}

// buildMethodAnnotation constructs an annotation for a resolved method.
//
// Takes ctx (*AnalysisContext) which provides the analysis state and source path.
// Takes baseAnn (*ast_domain.GoGeneratorAnnotation) which supplies the base type
// information to inherit.
// Takes methodInfo (*inspector_dto.Method) which contains the method definition details.
// Takes propName (string) which specifies the property name for the symbol.
// Takes location (ast_domain.Location) which indicates the reference location.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the constructed annotation with
// resolved type and symbol information.
func (tr *TypeResolver) buildMethodAnnotation(
	ctx *AnalysisContext,
	baseAnn *ast_domain.GoGeneratorAnnotation,
	methodInfo *inspector_dto.Method,
	propName string,
	location ast_domain.Location,
) *ast_domain.GoGeneratorAnnotation {
	virtualLocation := ast_domain.Location{
		Line:   safeconv.IntToInt32(methodInfo.DefinitionLine),
		Column: safeconv.IntToInt32(methodInfo.DefinitionColumn),
	}

	originalDefLocation := tr.unmapVirtualLocationToOriginal(ctx, methodInfo.DefinitionFilePath, virtualLocation)
	annotation := ast_domain.GoGeneratorAnnotation{}
	annotation.GeneratedSourcePath = new(methodInfo.DefinitionFilePath)
	annotation.ResolvedType = &ast_domain.ResolvedTypeInfo{
		TypeExpression:          goast.NewIdent(typeFunction),
		PackageAlias:            baseAnn.ResolvedType.PackageAlias,
		CanonicalPackagePath:    baseAnn.ResolvedType.CanonicalPackagePath,
		CanonicalTypeString:     "",
		IsSynthetic:             false,
		IsExportedPackageSymbol: false,
		InitialPackagePath:      "",
		InitialFilePath:         "",
		UnderlyingTypeString:    "",
	}
	annotation.Symbol = &ast_domain.ResolvedSymbol{
		Name:                propName,
		ReferenceLocation:   location,
		DeclarationLocation: originalDefLocation,
	}
	annotation.OriginalSourcePath = &ctx.SFCSourcePath
	annotation.Stringability = int(inspector_dto.StringableNone)
	return &annotation
}

// handleUnknownMember creates a diagnostic for an unknown field or method access.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis state for adding
// diagnostics.
// Takes baseAnn (*ast_domain.GoGeneratorAnnotation) which is the annotation of the base
// expression being accessed.
// Takes propName (string) which is the name of the unknown property.
// Takes n (*ast_domain.MemberExpression) which is the member expression node.
// Takes location (ast_domain.Location) which is the source location for the diagnostic.
//
// Returns *ast_domain.GoGeneratorAnnotation which is a fallback annotation for error
// recovery.
func (tr *TypeResolver) handleUnknownMember(
	ctx context.Context,
	analysisContext *AnalysisContext,
	baseAnn *ast_domain.GoGeneratorAnnotation,
	propName string,
	n *ast_domain.MemberExpression,
	location ast_domain.Location,
) *ast_domain.GoGeneratorAnnotation {
	baseTypeName := goastutil.ASTToTypeString(baseAnn.ResolvedType.TypeExpression, baseAnn.ResolvedType.PackageAlias)
	message := fmt.Sprintf("Property '%s' does not exist on type '%s'", propName, baseTypeName)

	if propName == "length" && tr.isLenable(ctx, analysisContext, baseAnn.ResolvedType) {
		message += ". Did you mean to use the built-in len() function? (e.g., len(variable))"
		analysisContext.addDiagnosticForExpression(ast_domain.Error, message, n, location.Add(n.RelativeLocation), n.GoAnnotations, annotator_dto.CodeUndefinedMember)
		return newFallbackAnnotation()
	}

	importerPackagePath, importerFilePath := tr.determineMethodLookupContext(ctx, analysisContext, baseAnn)

	suggestions := tr.inspector.GetAllFieldsAndMethods(
		ctx,
		baseAnn.ResolvedType.TypeExpression,
		importerPackagePath,
		importerFilePath,
	)

	if suggestion := findClosestMatch(propName, suggestions); suggestion != "" {
		message += fmt.Sprintf(". Did you mean '%s'?", suggestion)
	}

	analysisContext.addDiagnosticForExpression(ast_domain.Error, message, n, location.Add(n.RelativeLocation), n.GoAnnotations, annotator_dto.CodeUndefinedMember)
	return newFallbackAnnotation()
}

// findCallSignature finds the function signature for a method call expression.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis context.
// Takes callee (*ast_domain.MemberExpression) which is the method call expression to look
// up.
//
// Returns *inspector_dto.FunctionSignature which is the found signature, or nil if not
// found.
// Returns *ast_domain.GoGeneratorAnnotation which is the base annotation from the callee.
// Returns *inspector_dto.Method which holds the method details if this is a method call,
// or nil for package functions.
// Returns bool which is true when the signature was found.
func (tr *TypeResolver) findCallSignature(
	ctx context.Context,
	analysisContext *AnalysisContext,
	callee *ast_domain.MemberExpression,
) (*inspector_dto.FunctionSignature, *ast_domain.GoGeneratorAnnotation, *inspector_dto.Method, bool) {
	ctx, l := logger_domain.From(ctx, log)
	baseAnn := getAnnotationFromExpression(callee.Base)
	if baseAnn == nil {
		return nil, nil, nil, false
	}
	prop, ok := callee.Property.(*ast_domain.Identifier)
	if !ok {
		return nil, baseAnn, nil, false
	}

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "[DEEP_DEBUG] findCallSignature",
			logger_domain.String(logKeyCallee, callee.String()),
			logger_domain.String("baseType", tr.logAnn(baseAnn)),
			logger_domain.String("methodName", prop.Name),
		)
	}

	if baseAnn.ResolvedType != nil && baseAnn.ResolvedType.TypeExpression == nil {
		sig, ann, found := tr.findPackageFunctionSignature(ctx, analysisContext, baseAnn, prop.Name, callee)
		return sig, ann, nil, found
	}

	if baseAnn.ResolvedType != nil {
		return tr.findMethodOnTypeSignature(ctx, analysisContext, baseAnn, prop.Name, callee)
	}

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "  -> Outcome: Signature NOT found.", logger_domain.String(logKeyCallee, callee.String()))
	}
	return nil, baseAnn, nil, false
}

// findPackageFunctionSignature looks up a function in a package.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis state.
// Takes baseAnn (*ast_domain.GoGeneratorAnnotation) which contains the resolved package
// information.
// Takes functionName (string) which is the name of the function to find.
// Takes callee (*ast_domain.MemberExpression) which is the member expression being
// resolved.
//
// Returns *inspector_dto.FunctionSignature which is the found signature, or nil if not
// found.
// Returns *ast_domain.GoGeneratorAnnotation which is the base annotation.
// Returns bool which is true if the function was found.
func (tr *TypeResolver) findPackageFunctionSignature(
	ctx context.Context,
	analysisContext *AnalysisContext,
	baseAnn *ast_domain.GoGeneratorAnnotation,
	functionName string,
	callee *ast_domain.MemberExpression,
) (*inspector_dto.FunctionSignature, *ast_domain.GoGeneratorAnnotation, bool) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "  -> Path: Trying as package function.",
		logger_domain.String("packageAlias", baseAnn.ResolvedType.PackageAlias))

	sig := tr.inspector.FindFuncSignature(
		baseAnn.ResolvedType.PackageAlias,
		functionName,
		analysisContext.CurrentGoFullPackagePath,
		analysisContext.CurrentGoSourcePath,
	)

	if sig != nil {
		if l.Enabled(ctx, logger_domain.LevelTrace) {
			l.Trace(ctx, "  -> Outcome: Found signature.", logger_domain.String(logKeyCallee, callee.String()))
		}
		return sig, baseAnn, true
	}

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "  -> Outcome: Signature NOT found.", logger_domain.String(logKeyCallee, callee.String()))
	}
	return nil, baseAnn, false
}

// findMethodOnTypeSignature looks up a method on a type.
//
// Takes analysisContext (*AnalysisContext) which provides the current analysis state.
// Takes baseAnn (*ast_domain.GoGeneratorAnnotation) which holds the resolved base type
// details.
// Takes methodName (string) which specifies the method to find.
// Takes callee (*ast_domain.MemberExpression) which is the member expression being
// resolved.
//
// Returns *inspector_dto.FunctionSignature which is the method signature.
// Returns *ast_domain.GoGeneratorAnnotation which is the base annotation for context.
// Returns *inspector_dto.Method which provides extra method details.
// Returns bool which is true when the method was found.
func (tr *TypeResolver) findMethodOnTypeSignature(
	ctx context.Context,
	analysisContext *AnalysisContext,
	baseAnn *ast_domain.GoGeneratorAnnotation,
	methodName string,
	callee *ast_domain.MemberExpression,
) (*inspector_dto.FunctionSignature, *ast_domain.GoGeneratorAnnotation, *inspector_dto.Method, bool) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "  -> Path: Trying as method on a type.",
		logger_domain.String("packageAlias", baseAnn.ResolvedType.PackageAlias))

	importerPackagePath := analysisContext.CurrentGoFullPackagePath
	importerFilePath := analysisContext.CurrentGoSourcePath

	l.Trace(ctx, "[findCallSignature] Initial context for method lookup",
		logger_domain.String("pkg", importerPackagePath),
		logger_domain.String("file", importerFilePath),
	)

	importerPackagePath, importerFilePath = tr.resolveExternalTypeContext(
		ctx, baseAnn, importerPackagePath, importerFilePath)

	methodInfo := tr.inspector.FindMethodInfoCanonical(
		ctx,
		baseAnn.ResolvedType.TypeExpression,
		baseAnn.ResolvedType.CanonicalTypeString,
		methodName,
		importerPackagePath,
		importerFilePath,
	)

	if methodInfo != nil {
		if l.Enabled(ctx, logger_domain.LevelTrace) {
			l.Trace(ctx, "  -> Outcome: Found method info.",
				logger_domain.String(logKeyCallee, callee.String()),
				logger_domain.String("definingPackage", methodInfo.DeclaringPackagePath),
				logger_domain.String("definingFile", methodInfo.DefinitionFilePath))
		}
		return &methodInfo.Signature, baseAnn, methodInfo, true
	}

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "  -> Outcome: Method NOT found.", logger_domain.String(logKeyCallee, callee.String()))
	}
	return nil, baseAnn, nil, false
}

// resolveExternalTypeContext narrows the lookup context to a base type's location.
//
// When the base type comes from an external package, the package and file paths are
// switched to that package's defining file so the following method lookup searches the
// right place. The inputs are returned unchanged when the base type is local.
//
// Takes baseAnn (*ast_domain.GoGeneratorAnnotation) which describes the base type.
// Takes importerPackagePath (string) which is the current package path to start from.
// Takes importerFilePath (string) which is the current file path to start from.
//
// Returns string which is the package path to use for the lookup.
// Returns string which is the file path to use for the lookup.
func (tr *TypeResolver) resolveExternalTypeContext(
	ctx context.Context,
	baseAnn *ast_domain.GoGeneratorAnnotation,
	importerPackagePath, importerFilePath string) (packagePath,
	filePath string,
) {
	ctx, l := logger_domain.From(ctx, log)
	if baseAnn.ResolvedType.CanonicalPackagePath == "" {
		l.Trace(ctx, "[findCallSignature] No context switch needed; base type is in the current package.")
		return importerPackagePath, importerFilePath
	}

	l.Trace(ctx, "[findCallSignature] Context Switch: Base type is from an external package.",
		logger_domain.String("old_pkg_path", importerPackagePath),
		logger_domain.String("new_pkg_path", baseAnn.ResolvedType.CanonicalPackagePath),
	)
	importerPackagePath = baseAnn.ResolvedType.CanonicalPackagePath

	baseTypeDto, _ := tr.resolveNamedTypeInfo(
		ctx,
		baseAnn.ResolvedType.TypeExpression,
		baseAnn.ResolvedType.CanonicalTypeString,
		importerPackagePath,
		importerFilePath,
	)
	if baseTypeDto == nil || baseTypeDto.DefinedInFilePath == "" {
		l.Trace(ctx, "[findCallSignature] Context Switch: Could not find specific DTO for base type; proceeding with best-effort file path.")
		return importerPackagePath, importerFilePath
	}

	l.Trace(ctx, "[findCallSignature] Context Switch: Found specific defining file for base type.",
		logger_domain.String("old_file_path", importerFilePath),
		logger_domain.String("new_file_path", baseTypeDto.DefinedInFilePath),
	)
	return importerPackagePath, baseTypeDto.DefinedInFilePath
}

// findFuncDeclInCurrentContext finds a function declaration in the current component.
//
// Takes ctx (*AnalysisContext) which provides the package context to search.
// Takes functionName (string) which specifies the function name to find.
//
// Returns *goast.FuncDecl which is the matching declaration, or nil if not found.
func (tr *TypeResolver) findFuncDeclInCurrentContext(ctx *AnalysisContext, functionName string) *goast.FuncDecl {
	if ctx == nil {
		return nil
	}
	vc, ok := tr.virtualModule.ComponentsByGoPath[ctx.CurrentGoFullPackagePath]
	if !ok || vc == nil {
		return nil
	}

	if vc.Source.Script == nil || vc.Source.Script.AST == nil {
		return nil
	}

	for _, declaration := range vc.Source.Script.AST.Decls {
		if functionDeclaration, isFunc := declaration.(*goast.FuncDecl); isFunc {
			if functionDeclaration.Recv == nil && functionDeclaration.Name != nil && functionDeclaration.Name.Name == functionName {
				return functionDeclaration
			}
		}
	}
	return nil
}

// findUnexportedFuncDeclInCurrentContext searches for an unexported function with the
// given name in the current component's script AST.
//
// This helps provide useful error messages when users try to call unexported functions
// from templates. Unexported functions (names starting with a lowercase letter) are not
// registered as symbols but may exist in the source.
//
// Takes ctx (*AnalysisContext) which provides the package context to search.
// Takes functionName (string) which specifies the function name to find.
//
// Returns *goast.FuncDecl which is the matching unexported declaration, or nil if not
// found or if the function is exported.
func (tr *TypeResolver) findUnexportedFuncDeclInCurrentContext(ctx *AnalysisContext, functionName string) *goast.FuncDecl {
	if ctx == nil {
		return nil
	}
	vc, ok := tr.virtualModule.ComponentsByGoPath[ctx.CurrentGoFullPackagePath]
	if !ok || vc == nil {
		return nil
	}
	if vc.Source.Script == nil || vc.Source.Script.AST == nil {
		return nil
	}
	if !isUnexportedName(functionName) {
		return nil
	}

	for _, declaration := range vc.Source.Script.AST.Decls {
		if functionDeclaration := matchUnexportedFuncDecl(declaration, functionName); functionDeclaration != nil {
			return functionDeclaration
		}
	}
	return nil
}

// parseSignatureFromFuncDecl extracts a function signature from a Go AST function
// declaration.
//
// Takes functionDeclaration (*goast.FuncDecl) which is the function declaration to parse.
// Takes ctx (*AnalysisContext) which provides the current package context.
//
// Returns *inspector_dto.FunctionSignature which contains the parsed parameter and return
// types, or nil if functionDeclaration or functionDeclaration.Type is nil.
func (tr *TypeResolver) parseSignatureFromFuncDecl(functionDeclaration *goast.FuncDecl, ctx *AnalysisContext) *inspector_dto.FunctionSignature {
	if functionDeclaration == nil || functionDeclaration.Type == nil {
		return nil
	}
	return &inspector_dto.FunctionSignature{
		Params:               parseFieldListTypeStrings(functionDeclaration.Type.Params, ctx.CurrentGoPackageName),
		Results:              parseFieldListTypeStrings(functionDeclaration.Type.Results, ctx.CurrentGoPackageName),
		CanonicalParams:      tr.sourceFieldListCanonicals(ctx, functionDeclaration.Type.Params),
		CanonicalResults:     tr.sourceFieldListCanonicals(ctx, functionDeclaration.Type.Results),
		ParamNames:           nil,
		TypeParamNames:       nil,
		TypeParamConstraints: nil,
	}
}

// isUnexportedName reports whether the name starts with a lowercase letter.
//
// Takes name (string) which is the identifier to check.
//
// Returns bool which is true if the name begins with a lowercase ASCII letter.
func isUnexportedName(name string) bool {
	return len(name) > 0 && name[0] >= 'a' && name[0] <= 'z'
}

// matchUnexportedFuncDecl checks if a declaration is a matching unexported function.
//
// Takes declaration (goast.Decl) which is the declaration to check.
// Takes functionName (string) which is the function name to match.
//
// Returns *goast.FuncDecl which is the matching function, or nil if the declaration is
// not a function, is a method, or has a different name.
func matchUnexportedFuncDecl(declaration goast.Decl, functionName string) *goast.FuncDecl {
	functionDeclaration, isFunc := declaration.(*goast.FuncDecl)
	if !isFunc {
		return nil
	}
	if functionDeclaration.Recv != nil || functionDeclaration.Name == nil {
		return nil
	}
	if functionDeclaration.Name.Name != functionName {
		return nil
	}
	return functionDeclaration
}
