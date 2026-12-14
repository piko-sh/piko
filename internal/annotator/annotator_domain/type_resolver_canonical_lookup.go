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
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/typefacts"
)

// resolveNamedTypeInfo resolves a type to its named type DTO, reading the declaring
// package from the type's canonical identity when it carries one.
//
// Only a type without a usable canonical string is resolved from the importer's file,
// through its import aliases.
//
// Takes typeExpression (goast.Expr) which is the alias-qualified type expression.
// Takes canonical (string) which is the canonical type string recorded with it, or empty.
// Takes importerPackagePath (string) which is the importer's package path.
// Takes importerFilePath (string) which is the importer's file path.
//
// Returns *inspector_dto.Type which is the named type, or nil when there is none.
// Returns string which is the package qualifier of the type.
func (tr *TypeResolver) resolveNamedTypeInfo(
	ctx context.Context,
	typeExpression goast.Expr,
	canonical, importerPackagePath, importerFilePath string,
) (*inspector_dto.Type, string) {
	if named, qualifier, ok := tr.inspector.ResolveCanonicalNamedType(ctx, typeExpression, canonical); ok {
		return named, qualifier
	}
	return tr.inspector.ResolveExprToNamedTypeWithMemoization(ctx, typeExpression, importerPackagePath, importerFilePath)
}

// resolveUnderlyingTypeAST resolves a type through any aliases, skipping the resolution
// when the type's canonical identity shows it names no alias.
//
// Takes typeExpression (goast.Expr) which is the alias-qualified type expression.
// Takes canonical (string) which is the canonical type string recorded with it, or empty.
// Takes filePath (string) which is the file the expression was written in.
//
// Returns goast.Expr which is the resolved type expression.
func (tr *TypeResolver) resolveUnderlyingTypeAST(ctx context.Context, typeExpression goast.Expr, canonical, filePath string) goast.Expr {
	if resolved, ok := tr.inspector.ResolveCanonicalUnderlyingAST(ctx, typeExpression, canonical); ok {
		return resolved
	}
	return tr.inspector.ResolveToUnderlyingAST(ctx, typeExpression, filePath)
}

// resolveUnderlyingTypeASTWithContext is resolveUnderlyingTypeAST that also returns the
// file context the resolved expression should be read in.
//
// Takes typeExpression (goast.Expr) which is the alias-qualified type expression.
// Takes canonical (string) which is the canonical type string recorded with it, or empty.
// Takes filePath (string) which is the file the expression was written in.
//
// Returns goast.Expr which is the resolved type expression.
// Returns string which is the file context for it.
func (tr *TypeResolver) resolveUnderlyingTypeASTWithContext(
	ctx context.Context,
	typeExpression goast.Expr,
	canonical, filePath string,
) (goast.Expr, string) {
	if resolved, resolvedFilePath, ok := tr.inspector.ResolveCanonicalUnderlyingASTWithContext(ctx, typeExpression, canonical, filePath); ok {
		return resolved, resolvedFilePath
	}
	return tr.inspector.ResolveToUnderlyingASTWithContext(ctx, typeExpression, filePath)
}

// fieldLookupBase is the resolved base type a field is looked up on.
type fieldLookupBase struct {
	// typeExpression is the resolved, alias-qualified base type.
	typeExpression goast.Expr

	// canonical is the canonical type string of typeExpression, or empty when alias
	// resolution rewrote the type.
	canonical string

	// packageAlias is the package alias used when rendering the type for logs.
	packageAlias string
}

// newSourceTypeInfo builds the resolved type of a type expression written in the
// component's own script, with its canonical type string resolved once from the script's
// imports.
//
// Takes analysisContext (*AnalysisContext) which names the script's package and file.
// Takes typeExpression (goast.Expr) which is the type expression as written.
//
// Returns *ast_domain.ResolvedTypeInfo which is the resolved type, or nil for a nil
// expression.
func (tr *TypeResolver) newSourceTypeInfo(ctx context.Context, analysisContext *AnalysisContext, typeExpression goast.Expr) *ast_domain.ResolvedTypeInfo {
	info := tr.newResolvedTypeInfo(ctx, analysisContext, typeExpression)
	if info == nil || tr.inspector == nil {
		return info
	}
	info.CanonicalTypeString = tr.inspector.CanonicalTypeStringOf(ctx, typeExpression, analysisContext.CurrentGoFullPackagePath, analysisContext.CurrentGoSourcePath)
	return info
}

// collectionPartCanonicals returns the canonical strings of a collection's map key and
// element, read from the collection's own canonical string.
//
// They are returned only when the collection's canonical string vouches for its type
// expression, so the parts line up with the key and element expressions the caller takes
// from the same expression.
//
// Takes collectionTypeInfo (*ast_domain.ResolvedTypeInfo) which is the collection.
//
// Returns key (string) which is the map key's canonical string, or empty.
// Returns element (string) which is the element's canonical string, or empty.
func (tr *TypeResolver) collectionPartCanonicals(ctx context.Context, collectionTypeInfo *ast_domain.ResolvedTypeInfo) (key, element string) {
	if collectionTypeInfo == nil || collectionTypeInfo.CanonicalTypeString == "" {
		return "", ""
	}
	if _, vouched := tr.inspector.ResolveCanonicalUnderlyingAST(ctx, collectionTypeInfo.TypeExpression, collectionTypeInfo.CanonicalTypeString); !vouched {
		return "", ""
	}
	key, element, ok := typefacts.CanonicalCollectionParts(collectionTypeInfo.CanonicalTypeString)
	if !ok {
		return "", ""
	}
	return key, element
}

// sourceFieldListCanonicals builds the canonical type strings of a parameter or result
// list written in the component's own script, one per name as the plain list has.
//
// Takes analysisContext (*AnalysisContext) which names the script's package and file.
// Takes fieldList (*goast.FieldList) which is the list as written.
//
// Returns []string which holds the canonical strings, or nil when any entry has none.
func (tr *TypeResolver) sourceFieldListCanonicals(ctx context.Context, analysisContext *AnalysisContext, fieldList *goast.FieldList) []string {
	if fieldList == nil || tr.inspector == nil {
		return nil
	}
	canonicals := make([]string, 0, fieldList.NumFields())
	for _, field := range fieldList.List {
		canonical := tr.inspector.CanonicalTypeStringOf(ctx, field.Type, analysisContext.CurrentGoFullPackagePath, analysisContext.CurrentGoSourcePath)
		if canonical == "" {
			return nil
		}
		for range max(1, len(field.Names)) {
			canonicals = append(canonicals, canonical)
		}
	}
	return canonicals
}

// addSourceCanonical gives an annotation whose type is written in terms of the
// component's own script (such as a collection of a type named in r.GetCollection[T]) the
// canonical type string resolved from the script's imports, when it has none.
//
// Takes analysisContext (*AnalysisContext) which names the script's package and file.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which is updated in place.
func (tr *TypeResolver) addSourceCanonical(ctx context.Context, analysisContext *AnalysisContext, annotation *ast_domain.GoGeneratorAnnotation) {
	if annotation == nil || annotation.ResolvedType == nil || annotation.ResolvedType.CanonicalTypeString != "" || tr.inspector == nil {
		return
	}
	annotation.ResolvedType.CanonicalTypeString = tr.inspector.CanonicalTypeStringOf(
		ctx, annotation.ResolvedType.TypeExpression, analysisContext.CurrentGoFullPackagePath, analysisContext.CurrentGoSourcePath)
}
