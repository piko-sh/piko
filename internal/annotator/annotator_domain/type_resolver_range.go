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

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/typefacts"
)

// rangeTypeInfo returns the type that a p-for loop or the len built-in works on.
//
// Go looks through a named type, such as `type Tags map[string]int`, to its underlying
// type when it ranges over a value or takes its length. This does the same, so a named
// map, slice, array or string behaves like the type it is built on.
//
// Takes analysisContext (*AnalysisContext) which supplies the current file context.
// Takes typeInfo (*ast_domain.ResolvedTypeInfo) which is the collection type.
//
// Returns *ast_domain.ResolvedTypeInfo which describes the underlying type of a named
// type, read in the package that declares it. It is typeInfo itself when typeInfo does
// not name a type or the named type cannot be found.
func (tr *TypeResolver) rangeTypeInfo(
	ctx context.Context,
	analysisContext *AnalysisContext,
	typeInfo *ast_domain.ResolvedTypeInfo,
) *ast_domain.ResolvedTypeInfo {
	if tr == nil || tr.inspector == nil || analysisContext == nil || typeInfo == nil || !isDeclaredTypeName(typeInfo.TypeExpression) {
		return typeInfo
	}

	importerPackagePath, importerFilePath := tr.determineInspectorContext(ctx, analysisContext, typeInfo)
	namedType, qualifier := tr.resolveNamedTypeInfo(
		ctx,
		typeInfo.TypeExpression,
		typeInfo.CanonicalTypeString,
		importerPackagePath,
		importerFilePath,
	)
	if namedType == nil || namedType.IsAlias || len(namedType.TypeParams) > 0 || namedType.UnderlyingTypeString == "" {
		return typeInfo
	}

	underlying := inspector_domain.ParseTypeExpression(namedType.UnderlyingTypeString)
	if !isRangeShape(underlying) {
		return typeInfo
	}
	if qualified, ok := tr.inspector.ResolveCanonicalUnderlyingAST(ctx, underlying, namedType.CanonicalUnderlyingTypeString); ok {
		underlying = qualified
	}

	return &ast_domain.ResolvedTypeInfo{
		TypeExpression:          underlying,
		PackageAlias:            qualifier,
		CanonicalPackagePath:    namedType.PackagePath,
		CanonicalTypeString:     namedType.CanonicalUnderlyingTypeString,
		IsSynthetic:             typeInfo.IsSynthetic,
		IsExportedPackageSymbol: false,
		InitialPackagePath:      namedType.PackagePath,
		InitialFilePath:         namedType.DefinedInFilePath,
		UnderlyingTypeString:    "",
	}
}

// collectionPartContext returns the analysis context in which the key and element type
// expressions of a collection type are read.
//
// A collection type declared in another package names its parts with that package's
// imports, so its parts are read in that package.
//
// Takes analysisContext (*AnalysisContext) which is the current context.
// Takes collectionTypeInfo (*ast_domain.ResolvedTypeInfo) which is the collection type.
//
// Returns *AnalysisContext which is the declaring package's context, or analysisContext
// when the collection is declared in the current package or its package has no files.
func (tr *TypeResolver) collectionPartContext(ctx context.Context, analysisContext *AnalysisContext, collectionTypeInfo *ast_domain.ResolvedTypeInfo) *AnalysisContext {
	if tr.inspector == nil || collectionTypeInfo == nil || collectionTypeInfo.CanonicalPackagePath == "" ||
		collectionTypeInfo.CanonicalPackagePath == analysisContext.CurrentGoFullPackagePath {
		return analysisContext
	}
	packageFiles := tr.inspector.GetFilesForPackage(ctx, collectionTypeInfo.CanonicalPackagePath)
	if len(packageFiles) == 0 {
		return analysisContext
	}
	return analysisContext.ForNewPackageContext(
		collectionTypeInfo.CanonicalPackagePath,
		analysisContext.CurrentGoPackageName,
		packageFiles[0],
		analysisContext.SFCSourcePath,
	)
}

// isDeclaredTypeName reports whether a type expression names a declared, non-generic
// type, such as Tags or models.Tags, rather than a type literal or a predeclared type.
//
// Takes expression (goast.Expr) which is the type expression to check.
//
// Returns bool which is true for a declared type name.
func isDeclaredTypeName(expression goast.Expr) bool {
	switch typed := expression.(type) {
	case *goast.Ident:
		return !typefacts.IsPredeclared(typed.Name)
	case *goast.SelectorExpr:
		return true
	}
	return false
}

// isRangeShape reports whether an underlying type expression has a shape that Go can
// range over or take the length of.
//
// Takes expression (goast.Expr) which is the underlying type expression.
//
// Returns bool which is true for an array, slice, map, channel or function type, or a
// predeclared type such as string or int.
func isRangeShape(expression goast.Expr) bool {
	switch typed := expression.(type) {
	case *goast.ArrayType, *goast.MapType, *goast.ChanType, *goast.FuncType:
		return true
	case *goast.Ident:
		return typefacts.IsPredeclared(typed.Name)
	}
	return false
}
