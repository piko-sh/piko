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

	"piko.sh/piko/internal/inspector/inspector_dto"
)

// ResolveCanonicalNamedType calls the configured lookup or reports that the canonical
// identity could not be resolved.
//
// Takes expression (goast.Expr) which is the alias-qualified type expression.
// Takes canonical (string) which is the canonical type string recorded with it.
//
// Returns *inspector_dto.Type which is the named type, or nil.
// Returns string which is the package qualifier, or empty.
// Returns bool which is false unless the function field says otherwise.
func (m *MockTypeQuerier) ResolveCanonicalNamedType(ctx context.Context, expression goast.Expr, canonical string) (*inspector_dto.Type, string, bool) {
	if m.ResolveCanonicalNamedTypeFunc != nil {
		return m.ResolveCanonicalNamedTypeFunc(ctx, expression, canonical)
	}
	return nil, "", false
}

// ResolveCanonicalUnderlyingAST calls the configured lookup or reports that the canonical
// identity could not be resolved.
//
// Takes expression (goast.Expr) which is the alias-qualified type expression.
// Takes canonical (string) which is the canonical type string recorded with it.
//
// Returns goast.Expr which is the expression, or nil.
// Returns bool which is false unless the function field says otherwise.
func (m *MockTypeQuerier) ResolveCanonicalUnderlyingAST(ctx context.Context, expression goast.Expr, canonical string) (goast.Expr, bool) {
	if m.ResolveCanonicalUnderlyingASTFunc != nil {
		return m.ResolveCanonicalUnderlyingASTFunc(ctx, expression, canonical)
	}
	return nil, false
}

// ResolveCanonicalUnderlyingASTWithContext calls the configured lookup or reports that
// the canonical identity could not be resolved.
//
// Takes expression (goast.Expr) which is the alias-qualified type expression.
// Takes canonical (string) which is the canonical type string recorded with it.
// Takes importerFilePath (string) which is the importer's file.
//
// Returns goast.Expr which is the expression, or nil.
// Returns string which is the file context, or empty.
// Returns bool which is false unless the function field says otherwise.
func (m *MockTypeQuerier) ResolveCanonicalUnderlyingASTWithContext(ctx context.Context, expression goast.Expr, canonical, importerFilePath string) (goast.Expr, string, bool) {
	if m.ResolveCanonicalUnderlyingASTWithContextFunc != nil {
		return m.ResolveCanonicalUnderlyingASTWithContextFunc(ctx, expression, canonical, importerFilePath)
	}
	return nil, "", false
}

// FindFieldInfoCanonical delegates to FindFieldInfoCanonicalFunc if set, otherwise to
// FindFieldInfo.
//
// Takes baseType (goast.Expr) which is the type to search within.
// Takes canonical (string) which is the canonical type string of baseType.
// Takes fieldName (string) which is the field to find.
// Takes importerPackagePath (string) which is the importer's package path.
// Takes importerFilePath (string) which is the importer's file path.
//
// Returns *inspector_dto.FieldInfo which is the field, or nil.
func (m *MockTypeQuerier) FindFieldInfoCanonical(
	ctx context.Context,
	baseType goast.Expr,
	canonical, fieldName string,
	importerPackagePath, importerFilePath string,
) *inspector_dto.FieldInfo {
	if m.FindFieldInfoCanonicalFunc != nil {
		return m.FindFieldInfoCanonicalFunc(ctx, baseType, canonical, fieldName, importerPackagePath, importerFilePath)
	}
	return m.FindFieldInfo(ctx, baseType, fieldName, importerPackagePath, importerFilePath)
}

// CanonicalTypeStringOf delegates to CanonicalTypeStringOfFunc if set, otherwise returns
// an empty string.
//
// Takes expression (goast.Expr) which is the type expression as written.
// Takes importerPackagePath (string) which is the package it is written in.
// Takes importerFilePath (string) which is the file it is written in.
//
// Returns string which is the canonical type string, or empty.
func (m *MockTypeQuerier) CanonicalTypeStringOf(ctx context.Context, expression goast.Expr, importerPackagePath, importerFilePath string) string {
	if m.CanonicalTypeStringOfFunc != nil {
		return m.CanonicalTypeStringOfFunc(ctx, expression, importerPackagePath, importerFilePath)
	}
	return ""
}

// FindMethodInfoCanonical delegates to FindMethodInfoCanonicalFunc if set, otherwise to
// FindMethodInfo.
//
// Takes baseType (goast.Expr) which is the type to search.
// Takes canonical (string) which is the canonical type string of baseType.
// Takes methodName (string) which is the method to find.
// Takes importerPackagePath (string) which is the importer's package path.
// Takes importerFilePath (string) which is the importer's file path.
//
// Returns *inspector_dto.Method which is the method, or nil.
func (m *MockTypeQuerier) FindMethodInfoCanonical(ctx context.Context, baseType goast.Expr, canonical, methodName, importerPackagePath, importerFilePath string) *inspector_dto.Method {
	if m.FindMethodInfoCanonicalFunc != nil {
		return m.FindMethodInfoCanonicalFunc(ctx, baseType, canonical, methodName, importerPackagePath, importerFilePath)
	}
	return m.FindMethodInfo(ctx, baseType, methodName, importerPackagePath, importerFilePath)
}

// FindMethodSignatureCanonical delegates to FindMethodSignatureCanonicalFunc if set,
// otherwise to FindMethodSignature.
//
// Takes baseType (goast.Expr) which is the type to search.
// Takes canonical (string) which is the canonical type string of baseType.
// Takes methodName (string) which is the method to find.
// Takes importerPackagePath (string) which is the importer's package path.
// Takes importerFilePath (string) which is the importer's file path.
//
// Returns *inspector_dto.FunctionSignature which is the signature, or nil.
func (m *MockTypeQuerier) FindMethodSignatureCanonical(ctx context.Context, baseType goast.Expr, canonical, methodName, importerPackagePath, importerFilePath string) *inspector_dto.FunctionSignature {
	if m.FindMethodSignatureCanonicalFunc != nil {
		return m.FindMethodSignatureCanonicalFunc(ctx, baseType, canonical, methodName, importerPackagePath, importerFilePath)
	}
	return m.FindMethodSignature(ctx, baseType, methodName, importerPackagePath, importerFilePath)
}
