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

	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/typefacts"
)

// LookupNamed looks up a declared type by package import path and type name.
//
// Takes packagePath (string) which is the declaring package's full import path.
// Takes typeName (string) which is the type's name within that package.
//
// Returns *inspector_dto.Type which is the declared type, or nil when it is not known.
func (ti *TypeQuerier) LookupNamed(ctx context.Context, packagePath, typeName string) *inspector_dto.Type {
	return ti.getNamedTypeByPackageAndName(ctx, packagePath, typeName)
}

// LookupCanonical looks up the declaration named by a canonical type string. It ignores
// type arguments and rejects composite types.
//
// Takes canonical (string) which is a canonical type string from the type data.
//
// Returns *inspector_dto.Type which is the declared type, or nil when the string names no
// known named type.
func (ti *TypeQuerier) LookupCanonical(ctx context.Context, canonical string) *inspector_dto.Type {
	key, ok := typefacts.KeyOfCanonical(canonical)
	if !ok {
		return nil
	}
	return ti.LookupNamed(ctx, key.PackagePath, key.Name)
}

// fieldQualifierPath finds a qualifier's import path in a field's canonical identity
// without consulting the import table.
//
// Takes field (*inspector_dto.Field) which carries the plain and canonical type strings.
// Takes qualifier (string) which is the package qualifier to resolve.
//
// Returns string which is the import path.
// Returns bool which is false when the field has no canonical identity or the qualifier
// does not appear in its type string (for example a substituted type argument).
func fieldQualifierPath(field *inspector_dto.Field, qualifier string) (string, bool) {
	if field == nil || field.CanonicalTypeString == "" {
		return "", false
	}
	paths, ok := typefacts.QualifierPaths(field.TypeString, field.CanonicalTypeString)
	if !ok {
		return "", false
	}
	path, found := paths[qualifier]
	return path, found
}
