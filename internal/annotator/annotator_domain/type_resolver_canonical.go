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
	"strings"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/typefacts"
)

// returnTypeCanonicalPath reads the import path behind a return type's package alias from
// the signature's canonical identity.
//
// The inspector stores each result twice, qualified by the defining file's aliases and by
// full import paths, so the alias maps to its path without resolving it against the
// defining or calling file's imports.
//
// Takes sig (*inspector_dto.FunctionSignature) which holds the results.
// Takes packageAlias (string) which is the alias qualifying the first result.
//
// Returns string which is the import path the alias stands for.
// Returns bool which is false when the signature has no canonical results (for example
// after generic substitution) or the alias does not qualify the first result. The caller
// then resolves the alias through the importer's file.
func returnTypeCanonicalPath(sig *inspector_dto.FunctionSignature, packageAlias string) (string, bool) {
	if sig == nil || packageAlias == "" || len(sig.Results) == 0 || len(sig.CanonicalResults) != len(sig.Results) {
		return "", false
	}
	if sig.CanonicalResults[0] == "" {
		return "", false
	}
	paths, ok := typefacts.QualifierPaths(sig.Results[0], sig.CanonicalResults[0])
	if !ok {
		return "", false
	}
	path, found := paths[packageAlias]
	return path, found
}

// signatureResultCanonical returns the canonical type string of one result of a
// signature.
//
// Takes sig (*inspector_dto.FunctionSignature) which holds the results.
// Takes index (int) which selects the result.
//
// Returns string which is the canonical result type, or empty when the signature carries
// no canonical results (for example after generic substitution).
func signatureResultCanonical(sig *inspector_dto.FunctionSignature, index int) string {
	if sig == nil || index < 0 || index >= len(sig.Results) || len(sig.CanonicalResults) != len(sig.Results) {
		return ""
	}
	return sig.CanonicalResults[index]
}

// resolvedTypeIdentity returns the alias-independent identity of a resolved type.
//
// Takes info (*ast_domain.ResolvedTypeInfo) which is the resolved type.
//
// Returns string which is the type's canonical identity.
// Returns bool which is false when the type is qualified and carries no canonical type
// string matching its expression.
func resolvedTypeIdentity(info *ast_domain.ResolvedTypeInfo) (string, bool) {
	if info == nil || info.TypeExpression == nil {
		return "", false
	}
	return typefacts.CanonicalIdentity(goastutil.ASTToTypeString(info.TypeExpression, info.PackageAlias), info.CanonicalTypeString)
}

// expectedParamCanonical returns the canonical type string of the parameter an argument
// is assigned to.
//
// Takes sig (*inspector_dto.FunctionSignature) which holds the parameters.
// Takes argIndex (int) which is the argument's position.
// Takes isVariadic (bool) which reports whether the last parameter is variadic.
//
// Returns string which is the canonical parameter type, or empty when the signature
// carries no canonical parameters.
func expectedParamCanonical(sig *inspector_dto.FunctionSignature, argIndex int, isVariadic bool) string {
	if sig == nil || len(sig.Params) == 0 || len(sig.CanonicalParams) != len(sig.Params) {
		return ""
	}
	if isVariadic && argIndex >= len(sig.Params)-1 {
		return strings.TrimPrefix(sig.CanonicalParams[len(sig.CanonicalParams)-1], "...")
	}
	if argIndex < 0 || argIndex >= len(sig.CanonicalParams) {
		return ""
	}
	return sig.CanonicalParams[argIndex]
}
