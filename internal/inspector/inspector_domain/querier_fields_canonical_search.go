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

	"piko.sh/piko/internal/inspector/inspector_dto"
)

// FindFieldInfoCanonical looks up a field using the canonical identity recorded for its
// base type. Aliases and dotted field paths follow the same lookup rules as
// FindFieldInfo.
//
// Takes baseType (goast.Expr) which is the alias-qualified type to search within.
// Takes canonical (string) which is the canonical type string of baseType, or empty.
// Takes fieldName (string) which is the field name, possibly dot-separated.
// Takes importerPackagePath (string) which is the package path of the importing code.
// Takes importerFilePath (string) which is the file path of the importing code.
//
// Returns *inspector_dto.FieldInfo which contains the field details, or nil when the
// field is not found.
func (ti *TypeQuerier) FindFieldInfoCanonical(
	ctx context.Context,
	baseType goast.Expr,
	canonical, fieldName string,
	importerPackagePath, importerFilePath string,
) *inspector_dto.FieldInfo {
	if baseType == nil || fieldName == "" {
		return nil
	}
	if canonical == "" || strings.Contains(fieldName, dotSeparator) {
		return ti.FindFieldInfo(ctx, baseType, fieldName, importerPackagePath, importerFilePath)
	}

	namedType, _, _, resolved := ti.canonicalNamedType(ctx, baseType, canonical)
	if !resolved || namedType == nil || !ti.namesNoAlias(ctx, canonical) {
		return ti.findFieldInfoSingleSegment(ctx, baseType, fieldName, importerPackagePath, importerFilePath)
	}

	packagePath := namedType.PackagePath
	if packagePath == "" {
		packagePath = importerPackagePath
	}
	filePath := namedType.DefinedInFilePath
	if filePath == "" {
		filePath = importerFilePath
	}

	return ti.searchField(ctx, fieldSearchRequest{
		baseType:           baseType,
		canonical:          canonical,
		fieldName:          fieldName,
		packagePath:        packagePath,
		filePath:           filePath,
		initialPackagePath: importerPackagePath,
		initialFilePath:    importerFilePath,
	})
}
