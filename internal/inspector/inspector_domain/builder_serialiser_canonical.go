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
	"go/types"
)

// canonicalQualifier renders package qualifiers as full import paths.
//
// Takes imported (*types.Package) which is the package to qualify.
//
// Returns string which is the package's import path, or empty for nil packages.
func canonicalQualifier(imported *types.Package) string {
	if imported == nil {
		return ""
	}
	return imported.Path()
}

// encodeCanonicalTypeName renders the same type as encodeTypeName with full import paths
// for package qualifiers.
//
// Takes typ (types.Type) which is the type to render.
//
// Returns string which is the canonical type string.
func encodeCanonicalTypeName(typ types.Type) string {
	return encodeTypeName(typ, canonicalQualifier)
}
