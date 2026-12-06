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
	"go/ast"
	"go/token"
)

// SetPackageScope records the name of the package being extracted and the types it
// declares, so own-package names are qualified as the full encoder qualifies them.
//
// Takes packageName (string) which is the package clause name.
// Takes declaredTypes (map[string]struct{}) which holds every type name the package
// declares across its files.
func (r *liteTypeResolver) SetPackageScope(packageName string, declaredTypes map[string]struct{}) {
	r.currentPackageName = packageName
	r.declaredTypes = declaredTypes
}

// declaresType reports whether the current package declares a type with the given name.
//
// Takes name (string) which is the identifier to check.
//
// Returns bool which is true for a type declared in any file of the package, or one the
// registry knows under the current package path.
func (r *liteTypeResolver) declaresType(name string) bool {
	if _, found := r.declaredTypes[name]; found {
		return true
	}
	if r.currentPackage == "" || r.registry == nil {
		return false
	}
	_, found := r.registry.LookupType(r.currentPackage, name)
	return found
}

// collectDeclaredTypeNames collects the package's type names before resolving references
// across its files.
//
// Takes files (map[string]*ast.File) which holds the package's parsed files.
//
// Returns map[string]struct{} which holds the declared type names.
func collectDeclaredTypeNames(files map[string]*ast.File) map[string]struct{} {
	declared := make(map[string]struct{})
	for _, file := range files {
		for _, declaration := range file.Decls {
			genDecl, ok := declaration.(*ast.GenDecl)
			if !ok || genDecl.Tok != token.TYPE {
				continue
			}
			for _, spec := range genDecl.Specs {
				if typeSpec, isTypeSpec := spec.(*ast.TypeSpec); isTypeSpec {
					declared[typeSpec.Name.Name] = struct{}{}
				}
			}
		}
	}
	return declared
}
