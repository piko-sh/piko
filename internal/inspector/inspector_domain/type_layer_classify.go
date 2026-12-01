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
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"
)

const (
	// layeringDisabledNoModule reports a build without a module name, whose packages cannot
	// be told apart from external ones.
	layeringDisabledNoModule = "no module name"

	// layeringDisabledExternalImportsModule reports an external package importing a
	// module-layer package, which would make the external encoding depend on user code.
	layeringDisabledExternalImportsModule = "an external package imports a module package"

	// layeringDisabledExternalWithSyntax reports an external package type-checked from
	// source, whose encoding would differ from its export-data encoding.
	layeringDisabledExternalWithSyntax = "an external package was loaded from source"
)

// layerClassification splits a build's discovered packages into the external closure and
// the module layer.
type layerClassification struct {
	// disabledReason says why the build cannot be layered, or empty when it can.
	disabledReason string

	// disabledPackage names the package that disabled layering, when one did.
	disabledPackage string

	// externalPaths lists standard library and external module package paths in sorted
	// order, excluding local replacements.
	externalPaths []string

	// modulePaths lists, sorted, the module-layer packages.
	modulePaths []string
}

// classifyLayers separates standard library and external module packages from the user
// module and its local replacements.
//
// Packages without module metadata outside the standard library stay in the module layer.
// Layering requires a module name and is disabled if an external package imports a module
// package or was type-checked from source.
//
// Takes allPackages (map[string]*packages.Package) which holds the discovered packages,
// already filtered for internal packages the user module cannot import.
// Takes moduleName (string) which is the user module path.
//
// Returns layerClassification which holds the sorted split or the reason layering is
// disabled.
func classifyLayers(allPackages map[string]*packages.Package, moduleName string) layerClassification {
	classification := layerClassification{
		disabledReason:  "",
		disabledPackage: "",
		externalPaths:   make([]string, 0, len(allPackages)),
		modulePaths:     make([]string, 0),
	}
	if moduleName == "" {
		classification.disabledReason = layeringDisabledNoModule
		return classification
	}
	for path, pkg := range allPackages {
		if !isExternalPackage(pkg, moduleName) {
			classification.modulePaths = append(classification.modulePaths, path)
			continue
		}
		classification.externalPaths = append(classification.externalPaths, path)
		if reason := externalPackageBreaksLayering(pkg, moduleName); reason != "" {
			classification.disabledReason = reason
			classification.disabledPackage = path
		}
	}
	slices.Sort(classification.externalPaths)
	slices.Sort(classification.modulePaths)
	return classification
}

// externalPackageBreaksLayering reports why an external package prevents layering.
//
// Takes pkg (*packages.Package) which is an external package.
// Takes moduleName (string) which is the user module path.
//
// Returns string which is the reason, or empty when the package is a normal external
// package.
func externalPackageBreaksLayering(pkg *packages.Package, moduleName string) string {
	if len(pkg.Syntax) > 0 {
		return layeringDisabledExternalWithSyntax
	}
	for _, imported := range pkg.Imports {
		if imported != nil && !isExternalPackage(imported, moduleName) {
			return layeringDisabledExternalImportsModule
		}
	}
	return ""
}

// isExternalPackage reports whether a package belongs in the external type store.
//
// Takes pkg (*packages.Package) which is the package to classify.
// Takes moduleName (string) which is the user module path.
//
// Returns bool which is true for standard library packages and packages of modules other
// than the user module and its local filesystem replace targets.
func isExternalPackage(pkg *packages.Package, moduleName string) bool {
	if pkg.Module == nil {
		return isStandardLibraryPath(pkg.PkgPath)
	}
	if pkg.Module.Main || pkg.Module.Path == moduleName {
		return false
	}
	return !isLocalReplace(pkg.Module)
}

// isLocalReplace reports whether a module is replaced by a local filesystem directory,
// which makes its packages user-editable.
//
// Takes module (*packages.Module) which is the package's module.
//
// Returns bool which is true when the replacement has no version.
func isLocalReplace(module *packages.Module) bool {
	return module.Replace != nil && module.Replace.Version == ""
}

// isStandardLibraryPath reports whether a path without module metadata has a first
// element free of dots.
//
// Takes path (string) which is the import path.
//
// Returns bool which is true for standard library paths.
func isStandardLibraryPath(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return first != "" && !strings.Contains(first, ".")
}
