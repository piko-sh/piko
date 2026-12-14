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
	"path/filepath"
	"slices"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

// findNamedType locates a type DTO from the cache by resolving a package alias from the
// perspective of an importer.
//
// Takes typeName (string) which specifies the name of the type to find.
// Takes typePackageAlias (string) which specifies the package alias used in the importing
// file.
// Takes importerPackagePath (string) which specifies the package path of the importing
// code.
// Takes importerFilePath (string) which specifies the file path of the importing code.
//
// Returns *inspector_dto.Type which is the resolved type, or nil if not found.
// Returns string which is the resolved package path.
func (ti *TypeQuerier) findNamedType(ctx context.Context, typeName, typePackageAlias, importerPackagePath, importerFilePath string) (*inspector_dto.Type, string) {
	packagePath, pathFound := ti.resolvePackagePath(ctx, typePackageAlias, importerPackagePath, importerFilePath)

	if !pathFound {
		return nil, ""
	}

	return ti.lookupTypeInPackage(ctx, typeName, typePackageAlias, packagePath)
}

// lookupTypeInPackage looks up a type in the resolved package and handles alias access
// detection.
//
// Takes typeName (string) which is the name of the type to look up.
// Takes typePackageAlias (string) which is the import alias used to access the type.
// Takes packagePath (string) which is the full import path of the package.
//
// Returns *inspector_dto.Type which is the resolved type, or nil if not found.
// Returns string which is the package alias, or empty if the type was not found.
func (ti *TypeQuerier) lookupTypeInPackage(ctx context.Context, typeName, typePackageAlias, packagePath string) (*inspector_dto.Type, string) {
	pkg, pkgExists := ti.packages.Lookup(ctx, packagePath)
	if !pkgExists || pkg == nil || pkg.NamedTypes == nil {
		return nil, ""
	}

	namedType, typeFound := pkg.NamedTypes[typeName]
	if !typeFound {
		return nil, ""
	}

	if typePackageAlias != pkg.Name {
		aliasAccessType := *namedType
		aliasAccessType.IsAlias = true
		return &aliasAccessType, typePackageAlias
	}

	return namedType, typePackageAlias
}

// resolvePackagePath determines the canonical package import path from a given alias or
// name. It tries resolution strategies in order of priority.
//
// Takes aliasToResolve (string) which is the package alias or name to resolve.
// Takes importerPackagePath (string) which is the import path of the package where the
// lookup is happening.
// Takes importerFilePath (string) which is the file path used for file-scoped import
// resolution.
//
// Returns string which is the resolved canonical package import path.
// Returns bool which indicates whether resolution succeeded.
func (ti *TypeQuerier) resolvePackagePath(ctx context.Context, aliasToResolve, importerPackagePath, importerFilePath string) (string, bool) {
	importerPackage, ok := ti.getImporterPackage(ctx, importerPackagePath)
	if !ok {
		return "", false
	}

	if path, ok := ti.resolveFromFileScope(ctx, aliasToResolve, importerPackage, importerFilePath); ok {
		return path, true
	}

	if path, ok := ti.resolveWithFallbacks(aliasToResolve, importerPackage, importerPackagePath); ok {
		return path, true
	}

	return "", false
}

// getImporterPackage finds the package that owns the importing file.
//
// An unknown absolute path falls back to the command-line-arguments package.
//
// Takes importerPackagePath (string) which names the importing package.
//
// Returns *inspector_dto.Package which holds the package metadata, or nil.
// Returns bool which reports whether either lookup found a package.
func (ti *TypeQuerier) getImporterPackage(ctx context.Context, importerPackagePath string) (*inspector_dto.Package, bool) {
	if ti.packages == nil {
		return nil, false
	}
	importerPackage, ok := ti.packages.Lookup(ctx, importerPackagePath)
	if !ok {
		if filepath.IsAbs(importerPackagePath) {
			if cmdLinePackage, exists := ti.packages.Lookup(ctx, "command-line-arguments"); exists {
				return cmdLinePackage, true
			}
		}
		return nil, false
	}
	return importerPackage, true
}

// resolveFromFileScope attempts to resolve a package alias using the import map of the
// specific file where the lookup is occurring.
//
// Takes aliasToResolve (string) which is the package alias to look up.
// Takes importerPackage (*inspector_dto.Package) which contains the file imports.
// Takes importerFilePath (string) which identifies the file for scoped lookup.
//
// Returns string which is the resolved import path.
// Returns bool which indicates whether the alias was found.
func (ti *TypeQuerier) resolveFromFileScope(ctx context.Context, aliasToResolve string, importerPackage *inspector_dto.Package, importerFilePath string) (string, bool) {
	if importerFilePath == "" {
		return "", false
	}

	fileImports, fileFound := importerPackage.FileImports[importerFilePath]
	if !fileFound {
		return "", false
	}

	if resolvedPath, aliasFound := fileImports[aliasToResolve]; aliasFound {
		return resolvedPath, true
	}

	return ti.resolveByImportedPackageName(ctx, fileImports, aliasToResolve)
}

// resolveByImportedPackageName finds an imported package by its declared name.
//
// When several packages share a name, the first matching alias in lexical order wins.
//
// Takes fileImports (map[string]string) which maps import aliases to package paths.
// Takes aliasToResolve (string) which is the declared package name to match.
//
// Returns string which is the matching import path, or empty if none matches.
// Returns bool which reports whether a matching package was found.
func (ti *TypeQuerier) resolveByImportedPackageName(ctx context.Context, fileImports map[string]string, aliasToResolve string) (string, bool) {
	aliases := make([]string, 0, len(fileImports))
	for alias := range fileImports {
		aliases = append(aliases, alias)
	}
	slices.Sort(aliases)

	for _, alias := range aliases {
		importedPackagePath := fileImports[alias]
		importedPackageData, pkgDataFound := ti.packages.Lookup(ctx, importedPackagePath)
		if pkgDataFound && importedPackageData.Name == aliasToResolve {
			return importedPackagePath, true
		}
	}
	return "", false
}

// resolveWithFallbacks checks the importing package, known import paths and the
// command-line-arguments package in that order.
//
// Takes aliasToResolve (string) which supplies the alias or path to resolve.
// Takes importerPackage (*inspector_dto.Package) which supplies the importer's name and
// path, or nil.
// Takes importerPackagePath (string) which identifies the importer when its recorded path
// is empty.
//
// Returns string which is the resolved import path, or empty on failure.
// Returns bool which reports whether a fallback matched.
func (ti *TypeQuerier) resolveWithFallbacks(aliasToResolve string, importerPackage *inspector_dto.Package, importerPackagePath string) (string, bool) {
	if importerPackage != nil && importerPackage.Name == aliasToResolve {
		if importerPackage.Path != "" {
			return importerPackage.Path, true
		}
		return importerPackagePath, true
	}

	if _, pkgExists := ti.packages.Handle(aliasToResolve); pkgExists {
		return aliasToResolve, true
	}

	if filepath.IsAbs(aliasToResolve) && aliasToResolve == importerPackagePath {
		if _, exists := ti.packages.Handle("command-line-arguments"); exists {
			return "command-line-arguments", true
		}
	}

	return "", false
}

// findNamedTypeInDotPackage handles looking for a type that may have been dot-imported.
//
// Takes typeName (string) which is the name of the type to find.
// Takes importerPackagePath (string) which is the package path performing the import.
// Takes importerFilePath (string) which is the file path where the import occurs.
//
// Returns *inspector_dto.Type which is the found type, or nil if not found.
// Returns string which is the canonical package name, or empty if not found.
func (ti *TypeQuerier) findNamedTypeInDotPackage(ctx context.Context, typeName, importerPackagePath, importerFilePath string) (*inspector_dto.Type, string) {
	if importerFilePath == "" {
		return nil, ""
	}

	importerPackage, ok := ti.packages.Lookup(ctx, importerPackagePath)
	if !ok {
		return nil, ""
	}

	fileImports, fileFound := importerPackage.FileImports[importerFilePath]
	if !fileFound {
		return nil, ""
	}

	dotImportedPackagePath, isDotImported := fileImports["."]
	if !isDotImported {
		return nil, ""
	}

	dotImportedPackage, ok := ti.packages.Lookup(ctx, dotImportedPackagePath)
	if !ok {
		return nil, ""
	}

	namedType, typeFound := dotImportedPackage.NamedTypes[typeName]
	if !typeFound {
		return nil, ""
	}

	return namedType, dotImportedPackage.Name
}

// resolveLocalAlias tries to resolve one level of a type alias in the local package
// files.
//
// Takes expression (goast.Expr) which is the expression to resolve.
// Takes currentFilePath (string) which identifies the file containing the type.
//
// Returns goast.Expr which is the resolved expression the alias points to.
// Returns string which is the file path for the next step.
// Returns bool which is true when an alias was found and resolved.
func (ti *TypeQuerier) resolveLocalAlias(expression goast.Expr, currentFilePath string) (goast.Expr, string, bool) {
	identifier, isIdent := expression.(*goast.Ident)
	if !isIdent {
		return nil, "", false
	}
	typeName := identifier.Name

	file, ok := ti.localFiles.file(currentFilePath)
	if !ok {
		return nil, "", false
	}

	var (
		nextExpr    goast.Expr
		foundInFile bool
	)
	goast.Inspect(file, func(n goast.Node) bool {
		ts, ok := n.(*goast.TypeSpec)
		if !ok || ts.Name.Name != typeName {
			return true
		}

		if ts.Assign.IsValid() {
			nextExpr = ts.Type
			foundInFile = true
			return false
		}
		return true
	})

	if foundInFile {
		return nextExpr, currentFilePath, true
	}

	return nil, "", false
}

// ResolvePackageAlias resolves a package alias to its canonical import path from a
// specific file and package context. For example, given alias "url" from a file that
// imports "net/url", this returns "net/url".
//
// Takes aliasToResolve (string) which is the package alias to resolve.
// Takes importerPackagePath (string) which is the package path of the importing file.
// Takes importerFilePath (string) which is the file path of the importing file.
//
// Returns string which is the canonical import path, or empty if not found.
func (ti *TypeQuerier) ResolvePackageAlias(ctx context.Context, aliasToResolve, importerPackagePath, importerFilePath string) string {
	canonicalPath, found := ti.resolvePackagePath(ctx, aliasToResolve, importerPackagePath, importerFilePath)
	if !found {
		return ""
	}
	return canonicalPath
}
