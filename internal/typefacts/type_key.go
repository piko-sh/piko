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

package typefacts

import (
	"strings"
)

// TypeKey identifies a named type independently of the alias it is imported under.
type TypeKey struct {
	// PackagePath is the declaring package's import path, or empty for predeclared types.
	PackagePath string

	// Name is the type's name within its package.
	Name string
}

// String renders the key as an import-path-qualified name, such as
// piko.sh/piko/wdk/maths.Decimal.
//
// Returns string which is the rendered key.
func (k TypeKey) String() string {
	if k.PackagePath == "" {
		return k.Name
	}
	var builder strings.Builder
	builder.Grow(len(k.PackagePath) + 1 + len(k.Name))
	builder.WriteString(k.PackagePath)
	builder.WriteByte('.')
	builder.WriteString(k.Name)
	return builder.String()
}

// KeyOfCanonical returns the identity key of the named type a canonical type string
// names.
//
// A canonical type string qualifies every package by its full import path, such as
// example.org/app/models.User or example.org/app/models.Box[int]. Type arguments are
// dropped, so the key identifies the generic type itself. Pointers, slices, maps and
// other composite shapes name no single type and return false, as do unqualified names
// other than predeclared types (type parameters are unqualified).
//
// Takes canonical (string) which is the canonical type string.
//
// Returns TypeKey which is the identity key of the named type.
// Returns bool which is false when the string does not name a single named type.
func KeyOfCanonical(canonical string) (TypeKey, bool) {
	head, _, _ := strings.Cut(canonical, "[")
	if head == "" || strings.ContainsAny(head, " *[](){},;<") {
		return TypeKey{}, false
	}
	packagePath, name, found := strings.CutLast(head, ".")
	if !found {
		if _, predeclared := basicKinds[head]; predeclared {
			return TypeKey{PackagePath: "", Name: head}, true
		}
		return TypeKey{}, false
	}
	if packagePath == "" || name == "" {
		return TypeKey{}, false
	}
	return TypeKey{PackagePath: packagePath, Name: name}, true
}
