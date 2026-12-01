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
	"fmt"
)

// liteTypeNamer renders type names with the source file's import aliases or with full
// package paths.
type liteTypeNamer interface {
	// identName renders an unqualified identifier.
	//
	// Takes name (string) which is the identifier.
	//
	// Returns string which is the rendered name.
	identName(name string) string

	// selectorName renders a package-qualified name.
	//
	// Takes alias (string) which is the import alias used in the source file.
	// Takes name (string) which is the selected name.
	//
	// Returns string which is the rendered name.
	// Returns error when the alias cannot be rendered.
	selectorName(alias, name string) (string, error)
}

// aliasTypeNamer preserves import aliases and qualifies the current package's types with
// its declared name.
type aliasTypeNamer struct {
	// resolver supplies the current package's name and declared types.
	resolver *liteTypeResolver
}

// identName qualifies a type declared in the current package by the package name.
//
// Predeclared types and names the package does not declare (such as type parameters) stay
// unqualified.
//
// Takes name (string) which is the identifier.
//
// Returns string which is the rendered name.
func (n aliasTypeNamer) identName(name string) string {
	if !n.resolver.declaresType(name) || n.resolver.currentPackageName == "" {
		return name
	}
	return n.resolver.currentPackageName + "." + name
}

// selectorName returns the alias-qualified name.
//
// Takes alias (string) which is the import alias.
// Takes name (string) which is the selected name.
//
// Returns string which is alias.name.
// Returns error which is always nil.
func (aliasTypeNamer) selectorName(alias, name string) (string, error) {
	return alias + "." + name, nil
}

// canonicalTypeNamer renders names qualified by full import paths.
type canonicalTypeNamer struct {
	// resolver supplies the current package, its type registry and the file's import map.
	resolver *liteTypeResolver
}

// identName qualifies a type declared in the current package by its import path.
//
// Predeclared types and names the package does not declare (such as type parameters) stay
// unqualified.
//
// Takes name (string) which is the identifier.
//
// Returns string which is the canonical name.
func (n canonicalTypeNamer) identName(name string) string {
	if !n.resolver.declaresType(name) || n.resolver.currentPackage == "" {
		return name
	}
	return n.resolver.currentPackage + "." + name
}

// selectorName resolves the import alias to its package path.
//
// Takes alias (string) which is the import alias.
// Takes name (string) which is the selected name.
//
// Returns string which is the path-qualified name.
// Returns error when the alias is not imported by the current file.
func (n canonicalTypeNamer) selectorName(alias, name string) (string, error) {
	packagePath, found := n.resolver.importMap[alias]
	if !found {
		return "", fmt.Errorf("unknown package alias: %s", alias)
	}
	return packagePath + "." + name, nil
}
