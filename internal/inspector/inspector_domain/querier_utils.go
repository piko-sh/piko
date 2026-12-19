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
	"fmt"
	goast "go/ast"
	"iter"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

// Packages returns the querier's package set.
//
// Returns PackageSet which serves every package of the build, or an empty set when the
// querier has none.
func (ti *TypeQuerier) Packages() PackageSet {
	if ti.packages == nil {
		return emptyLayerPackageSet
	}
	return ti.packages
}

// LookupPackage returns the package at an import path.
//
// Takes packagePath (string) which is the import path.
//
// Returns *inspector_dto.Package which points to the same package on every lookup of the
// path.
// Returns bool which is false when the build has no usable package at the path.
func (ti *TypeQuerier) LookupPackage(ctx context.Context, packagePath string) (*inspector_dto.Package, bool) {
	if ti.packages == nil {
		return nil, false
	}
	return ti.packages.Lookup(ctx, packagePath)
}

// FindPackageDefiningType finds the smallest matching import path without decoding
// packages.
//
// Takes packageName (string) which is the package name to match.
// Takes typeName (string) which is the type the package must declare.
//
// Returns string which is the matching import path.
// Returns bool which is false when no package matches.
func (ti *TypeQuerier) FindPackageDefiningType(ctx context.Context, packageName, typeName string) (string, bool) {
	if ti.packages == nil {
		return "", false
	}
	return findPackageDefiningType(ctx, ti.packages, packageName, typeName)
}

// PackagesDeclaringType lists packages declaring a type without decoding them.
//
// Takes typeName (string) which is the type the package must declare.
//
// Returns iter.Seq2[string, string] which yields import paths and package names in no
// fixed order.
func (ti *TypeQuerier) PackagesDeclaringType(typeName string) iter.Seq2[string, string] {
	if ti.packages == nil {
		return func(func(string, string) bool) {}
	}
	return packagesDeclaringType(ti.packages, typeName)
}

// FindRenderReturnType finds the return type of a component's Render function.
//
// It requires both the package path and the specific file path of the component to
// correctly resolve the function within the proper file-scoped context.
//
// Takes componentPackagePath (string) which specifies the package path of the component.
// Takes componentFilePath (string) which specifies the file path of the component.
//
// Returns goast.Expr which is the return type expression, or nil if the querier is
// uninitialised or the component cannot be found.
func (ti *TypeQuerier) FindRenderReturnType(ctx context.Context, componentPackagePath, componentFilePath string) goast.Expr {
	if ti.packages == nil {
		return nil
	}

	pkg, ok := ti.packages.Lookup(ctx, componentPackagePath)
	if !ok {
		return nil
	}
	localPackageName := pkg.Name

	return ti.FindFuncReturnType(
		ctx,
		localPackageName,
		"Render",
		componentPackagePath,
		componentFilePath,
	)
}

// GetImportsForFile maps import aliases and paths to full package paths.
//
// When the file has an import record and the importing package has a path, its name and
// path also resolve to that path.
//
// Takes importerPackagePath (string) which identifies the importing package.
// Takes importerFilePath (string) which identifies the source file.
//
// Returns map[string]string which is a fresh map, empty when the package or file has no
// import record.
func (ti *TypeQuerier) GetImportsForFile(ctx context.Context, importerPackagePath, importerFilePath string) map[string]string {
	if ti.packages == nil || importerFilePath == "" {
		return make(map[string]string)
	}
	pkg, ok := ti.packages.Lookup(ctx, importerPackagePath)
	if !ok || pkg.FileImports == nil {
		return make(map[string]string)
	}
	fileImports, found := pkg.FileImports[importerFilePath]
	if !found {
		return make(map[string]string)
	}

	importsCopy := make(map[string]string, len(fileImports)+2)

	for alias, path := range fileImports {
		importsCopy[alias] = path
		importsCopy[path] = path
	}

	if pkg.Path != "" {
		importsCopy[pkg.Path] = pkg.Path
		importsCopy[pkg.Name] = pkg.Path
	}

	return importsCopy
}

// FindPropsType searches the local script ASTs for a type Props struct.
//
// Takes filePath (string) which specifies which file's AST to search.
//
// Returns goast.Expr which is the Props type expression, or nil if not found.
func (ti *TypeQuerier) FindPropsType(filePath string) goast.Expr {
	file, ok := ti.localFiles.file(filePath)
	if !ok {
		return nil
	}

	var propsType goast.Expr
	goast.Inspect(file, func(n goast.Node) bool {
		if ts, ok := n.(*goast.TypeSpec); ok && ts.Name.Name == "Props" {
			propsType = ts.Name
			return false
		}
		return true
	})
	return propsType
}

// GetAllFieldsAndMethods returns a sorted list of all exported field and method names for
// a given type.
//
// Takes baseType (goast.Expr) which is the type expression to analyse.
// Takes importerPackagePath (string) which is the package path for resolution.
// Takes importerFilePath (string) which provides file-scoped context to correctly resolve
// the base type.
//
// Returns []string which contains the sorted field and method names, or nil if the type
// cannot be resolved.
func (ti *TypeQuerier) GetAllFieldsAndMethods(ctx context.Context, baseType goast.Expr, importerPackagePath, importerFilePath string) []string {
	if baseType == nil {
		return nil
	}

	resolvedBaseType := ti.ResolveToUnderlyingAST(ctx, baseType, importerFilePath)
	namedType, _ := ti.ResolveExprToNamedType(ctx, resolvedBaseType, importerPackagePath, importerFilePath)
	if namedType == nil {
		return nil
	}

	candidates := make(map[string]struct{})
	for _, field := range namedType.Fields {
		candidates[field.Name] = struct{}{}
	}
	for _, method := range namedType.Methods {
		candidates[method.Name] = struct{}{}
	}

	if len(candidates) == 0 {
		return nil
	}

	result := make([]string, 0, len(candidates))
	for name := range candidates {
		result = append(result, name)
	}
	slices.Sort(result)
	return result
}

// FindFileWithImportAlias finds a file that imports a package under a given alias.
//
// Takes packagePath (string) which identifies the package to search.
// Takes alias (string) which is the import alias to match.
// Takes canonicalPath (string) which is the expected import path.
//
// Returns string which is any matching file path, or empty if none matches.
func (ti *TypeQuerier) FindFileWithImportAlias(ctx context.Context, packagePath, alias, canonicalPath string) string {
	if ti.packages == nil {
		return ""
	}

	pkg, ok := ti.packages.Lookup(ctx, packagePath)
	if !ok || pkg.FileImports == nil {
		return ""
	}

	for filePath, fileImports := range pkg.FileImports {
		if targetPath, found := fileImports[alias]; found && targetPath == canonicalPath {
			return filePath
		}
	}

	return ""
}

// FindPackagePathForTypeDTO locates the package path that owns the provided Type DTO. The
// PackagePath is stored directly on the Type DTO for O(1) lookup.
//
// Takes target (*inspector_dto.Type) which is the type to look up.
//
// Returns string which is the package path, or empty if target is nil.
func (*TypeQuerier) FindPackagePathForTypeDTO(target *inspector_dto.Type) string {
	if target == nil {
		return ""
	}
	return target.PackagePath
}

// getNamedTypeByPackageAndName looks up a Type DTO by its package path and type name.
//
// Takes packagePath (string) which specifies the import path of the package.
// Takes typeName (string) which specifies the name of the type to find.
//
// Returns *inspector_dto.Type which is the matching type, or nil if not found.
func (ti *TypeQuerier) getNamedTypeByPackageAndName(ctx context.Context, packagePath, typeName string) *inspector_dto.Type {
	if ti == nil || ti.packages == nil || packagePath == "" || typeName == "" {
		return nil
	}
	if pkg, ok := ti.packages.Lookup(ctx, packagePath); ok && pkg != nil {
		if t, ok := pkg.NamedTypes[typeName]; ok {
			return t
		}
	}
	return nil
}

// Debug returns a formatted string slice detailing the current state of the TypeQuerier.
// It delegates the formatting of each section to helpers.
//
// Takes importerPackagePath (string) which specifies the package path to focus on.
// Takes importerFilePath (string) which specifies the file path to focus on.
//
// Returns []string which contains the formatted debug output lines.
func (ti *TypeQuerier) Debug(ctx context.Context, importerPackagePath, importerFilePath string) []string {
	var lines []string
	lines = append(lines, "--- TYPE INSPECTOR STATE ---", "")
	lines = ti.appendGlobalContext(lines)
	lines = ti.appendFocusedContext(ctx, lines, importerPackagePath, importerFilePath)
	lines = append(lines, "", "--- END INSPECTOR STATE ---")
	return lines
}

// appendGlobalContext adds details about all loaded packages to the debug output.
//
// Takes lines ([]string) which is the existing output to add to.
//
// Returns []string which is the updated output with package details added.
func (ti *TypeQuerier) appendGlobalContext(lines []string) []string {
	lines = append(lines, ">> GLOBAL CONTEXT: All Loaded Packages")
	if ti.packages == nil || ti.packages.Len() == 0 {
		return append(lines, "  (None)")
	}

	pkgPaths := slices.Sorted(ti.packages.Paths())

	for _, path := range pkgPaths {
		lines = append(lines, fmt.Sprintf("  - %s", path))
	}
	return lines
}

// appendFocusedContext adds detailed context for a given package and file.
//
// Takes lines ([]string) which is the existing context lines to append to.
// Takes importerPackagePath (string) which specifies the package path to focus on.
// Takes importerFilePath (string) which specifies the file path for scoped imports.
//
// Returns []string which contains the original lines with focused context appended.
func (ti *TypeQuerier) appendFocusedContext(ctx context.Context, lines []string, importerPackagePath, importerFilePath string) []string {
	if importerPackagePath == "" {
		return lines
	}

	lines = append(lines, "", fmt.Sprintf(">> FOCUSED CONTEXT FOR PACKAGE: %s", importerPackagePath))
	if importerFilePath != "" {
		lines = append(lines, fmt.Sprintf(">> FOCUSED CONTEXT FOR FILE:    %s", importerFilePath))
	}

	pkgData, ok := ti.packages.Lookup(ctx, importerPackagePath)
	if !ok {
		return append(lines, "  (Could not find cached package data for this path)")
	}

	lines = appendPackageInfo(lines, pkgData)
	lines = appendFileScopedImports(lines, pkgData, importerFilePath)
	lines = appendDeclarations(lines, pkgData)
	lines = appendLiveASTImports(ti.localFiles, lines, importerFilePath)
	return lines
}

// PackagePathForFile returns the package import path for a given file path. This is the
// public entry point for callers who need to determine the correct package context after
// resolving through type aliases.
//
// Takes filePath (string) which specifies the file to look up.
//
// Returns string which is the package import path for the file.
func (ti *TypeQuerier) PackagePathForFile(filePath string) string {
	return ti.lookupPackagePathForFile(filePath)
}

// GetFilesForPackage lists files with import records in a package.
//
// Takes packagePath (string) which identifies the package.
//
// Returns []string which lists file paths in no fixed order, or nil if the package or its
// file map is missing.
func (ti *TypeQuerier) GetFilesForPackage(ctx context.Context, packagePath string) []string {
	if ti == nil || ti.packages == nil {
		return nil
	}

	pkg, ok := ti.packages.Lookup(ctx, packagePath)
	if !ok || pkg == nil || pkg.FileImports == nil {
		return nil
	}

	files := make([]string, 0, len(pkg.FileImports))
	for filePath := range pkg.FileImports {
		files = append(files, filePath)
	}
	return files
}

// lookupPackagePathForFile finds a file's package in the package set or derives the
// import path from the base directory and module name.
//
// Takes filePath (string) which is the absolute path to a Go source file.
//
// Returns string which is the import path, or empty if it cannot be determined.
func (ti *TypeQuerier) lookupPackagePathForFile(filePath string) string {
	if filePath == "" {
		return ""
	}

	if ti != nil && ti.packages != nil {
		if packagePath, ok := ti.packages.PackageForFile(filePath); ok {
			return packagePath
		}
	}

	if ti != nil && ti.Config.BaseDir != "" && ti.Config.ModuleName != "" {
		rel, err := filepath.Rel(ti.Config.BaseDir, filepath.Dir(filePath))
		if err == nil {
			rel = filepath.ToSlash(rel)
			rel = strings.Trim(rel, "/.")
			if rel == "" {
				return ti.Config.ModuleName
			}
			return ti.Config.ModuleName + "/" + rel
		}
	}
	return ""
}

// DebugDTO describes the packages available to the querier.
//
// Returns map[string][]string which maps import paths to package details or contains an
// "error" entry if the package set is missing.
func (ti *TypeQuerier) DebugDTO(ctx context.Context) map[string][]string {
	if ti.packages == nil {
		return map[string][]string{
			"error": {"TypeData or Packages map is nil."},
		}
	}

	allDumps := make(map[string][]string)

	for path := range ti.packages.Paths() {
		allDumps[path] = ti.DebugPackageDTO(ctx, path)
	}

	return allDumps
}

// DebugPackageDTO returns a detailed string representation of a package's data as stored
// in the TypeData cache.
//
// Acts as a debugging tool for verifying the output of the serialisation stage. It
// formats every piece of information, including types, fields, methods, functions, and
// file-scoped import maps.
//
// Takes packagePath (string) which specifies the import path of the package to inspect.
//
// Returns []string which contains formatted debug lines, or an error message if the
// package is not found.
func (ti *TypeQuerier) DebugPackageDTO(ctx context.Context, packagePath string) []string {
	var lines []string
	lines = append(lines, fmt.Sprintf("--- DEBUG DTO for package: %s ---", packagePath))

	pkg, ok := ti.packages.Lookup(ctx, packagePath)
	if !ok {
		lines = append(lines, "  ERROR: Package not found in TypeData.", "--- END DTO DEBUG ---")
		return lines
	}

	lines = append(lines,
		"[Package Info]",
		fmt.Sprintf("  - Name:    %s", pkg.Name),
		fmt.Sprintf("  - Path:    %s", pkg.Path),
	)
	if pkg.Version != "" {
		lines = append(lines, fmt.Sprintf("  - Version: %s", pkg.Version))
	}
	lines = append(lines, "", "[File-Scoped Imports]")
	lines = append(lines, formatFileImportsLines(pkg.FileImports)...)
	lines = append(lines, "", "[Named Types]")
	lines = append(lines, formatNamedTypesReadable(pkg)...)
	lines = append(lines, "", "[Package-Level Functions]")
	lines = append(lines, formatFuncsReadable(pkg.Funcs)...)
	lines = append(lines, "--- END DTO DEBUG ---")
	return lines
}

// DeconstructTypeExpr extracts the core parts from a type expression AST.
//
// It removes wrapper types such as pointers, arrays, channels, and generics to find the
// base type. If the expression is an unqualified identifier, pkgAlias will be empty.
//
// Takes expression (goast.Expr) which is the type expression to deconstruct.
//
// Returns typeName (string) which is the base type name.
// Returns pkgAlias (string) which is the package alias, or empty if local.
// Returns ok (bool) which indicates whether deconstruction succeeded.
func DeconstructTypeExpr(expression goast.Expr) (typeName, pkgAlias string, ok bool) {
	for {
		switch t := expression.(type) {
		case *goast.StarExpr:
			expression = t.X
		case *goast.ArrayType:
			expression = t.Elt
		case *goast.MapType:
			return "map", "", true
		case *goast.ChanType:
			expression = t.Value
		case *goast.Ident:
			return t.Name, "", true
		case *goast.SelectorExpr:
			if pkgIdent, isIdent := t.X.(*goast.Ident); isIdent {
				return t.Sel.Name, pkgIdent.Name, true
			}
			return "", "", false
		case *goast.IndexExpr:
			expression = t.X
		case *goast.IndexListExpr:
			expression = t.X
		case *goast.ParenExpr:
			expression = t.X

		case *goast.FuncType:
			return "function", "", true
		case *goast.InterfaceType:
			return "interface{}", "", true
		case *goast.StructType:
			return "struct", "", true

		default:
			return "", "", false
		}
	}
}

// ToExportedName converts a string to its exported Go form by making the first letter
// upper case (e.g., "name" becomes "Name").
//
// Takes s (string) which is the name to convert.
//
// Returns string which is the input with its first letter capitalised.
func ToExportedName(s string) string {
	if s == "" {
		return ""
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// appendPackageInfo adds the package name and version to the debug output.
//
// Takes lines ([]string) which holds the existing output lines.
// Takes pkgData (*inspector_dto.Package) which holds the package details.
//
// Returns []string which contains the updated lines with package information.
func appendPackageInfo(lines []string, pkgData *inspector_dto.Package) []string {
	lines = append(lines, fmt.Sprintf("  - Package Name: %s", pkgData.Name))
	if pkgData.Version != "" {
		lines = append(lines, fmt.Sprintf("  - Version: %s", pkgData.Version))
	}
	return lines
}

// appendFileScopedImports adds stored import data to the debug output.
//
// Takes lines ([]string) which is the current output to add to.
// Takes pkgData (*inspector_dto.Package) which holds the stored import data.
// Takes importerFilePath (string) which marks the current file in the output.
//
// Returns []string which is the output with formatted import details added.
func appendFileScopedImports(lines []string, pkgData *inspector_dto.Package, importerFilePath string) []string {
	lines = append(lines, "  - File-Scoped Imports (from cached data):")
	if len(pkgData.FileImports) == 0 {
		return append(lines, "    (None)")
	}

	filePaths := make([]string, 0, len(pkgData.FileImports))
	for path := range pkgData.FileImports {
		filePaths = append(filePaths, path)
	}
	slices.Sort(filePaths)

	for _, path := range filePaths {
		contextMarker := ""
		if path == importerFilePath {
			contextMarker = "  <-- CURRENT CONTEXT"
		}
		lines = append(lines, fmt.Sprintf("    --- File: %s%s ---", path, contextMarker))

		importMap := pkgData.FileImports[path]
		aliases := make([]string, 0, len(importMap))
		for alias := range importMap {
			aliases = append(aliases, alias)
		}
		slices.Sort(aliases)

		for _, alias := range aliases {
			lines = append(lines, fmt.Sprintf("      * %-20s -> %s", importAliasQuote+alias+importAliasQuote, importMap[alias]))
		}
	}
	return lines
}

// appendDeclarations adds cached type and function declarations to the debug output.
//
// Takes lines ([]string) which holds the existing debug output lines.
// Takes pkgData (*inspector_dto.Package) which provides the cached declarations.
//
// Returns []string which contains the lines with declarations appended.
func appendDeclarations(lines []string, pkgData *inspector_dto.Package) []string {
	lines = append(lines, "  - Declarations (from cached data):")
	var declsFound bool

	if len(pkgData.NamedTypes) > 0 {
		typeNames := make([]string, 0, len(pkgData.NamedTypes))
		for name := range pkgData.NamedTypes {
			typeNames = append(typeNames, name)
		}
		slices.Sort(typeNames)
		for _, name := range typeNames {
			lines = append(lines, fmt.Sprintf("    * type %s ...", name))
		}
		declsFound = true
	}

	if len(pkgData.Funcs) > 0 {
		functionNames := make([]string, 0, len(pkgData.Funcs))
		for name := range pkgData.Funcs {
			functionNames = append(functionNames, name)
		}
		slices.Sort(functionNames)
		for _, name := range functionNames {
			lines = append(lines, fmt.Sprintf("    * func %s(...)", name))
		}
		declsFound = true
	}

	if !declsFound {
		lines = append(lines, "    (None)")
	}
	return lines
}

// appendLiveASTImports adds import details from the current live AST to the debug output.
//
// Takes localFiles (*localFileSource) which provides the parsed overlay files.
// Takes lines ([]string) which is the current debug output to add to.
// Takes importerFilePath (string) which names the file to get imports from.
//
// Returns []string which is the updated debug output with import details added.
func appendLiveASTImports(localFiles *localFileSource, lines []string, importerFilePath string) []string {
	if importerFilePath == "" {
		return lines
	}

	file, ok := localFiles.file(importerFilePath)
	if !ok {
		return lines
	}

	lines = append(lines, "  - Live AST Imports (from current file):")
	if len(file.Imports) == 0 {
		return append(lines, "    (No imports in AST)")
	}

	for _, imp := range file.Imports {
		var alias string
		if imp.Name != nil {
			alias = imp.Name.Name
		} else {
			alias = "(default)"
		}
		lines = append(lines, fmt.Sprintf("    * import %-15s %s", importAliasQuote+alias+importAliasQuote, imp.Path.Value))
	}
	return lines
}
