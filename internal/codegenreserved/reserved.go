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

package codegenreserved

import (
	goast "go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/goimportname"
)

var (
	// codegenImports lists every package generated code references, in path order.
	codegenImports = []annotator_dto.CodegenImport{
		{Path: "cmp", Qualifier: "cmp"},
		{Path: "fmt", Qualifier: "fmt"},
		{Path: "html", Qualifier: "html"},
		{Path: annotator_dto.CodegenFacadePackagePath, Qualifier: annotator_dto.CodegenFacadeQualifier},
		{Path: annotator_dto.CodegenRuntimePackagePath, Qualifier: annotator_dto.CodegenRuntimeQualifier},
		{Path: "piko.sh/safeconv", Qualifier: "safeconv"},
		{Path: "slices", Qualifier: "slices"},
		{Path: "sort", Qualifier: "sort"},
		{Path: "strconv", Qualifier: "strconv"},
		{Path: "strings", Qualifier: "strings"},
		{Path: "sync", Qualifier: "sync"},
	}

	// codegenReservedDeclNames lists the package-level names generated code declares for
	// every component.
	codegenReservedDeclNames = []string{
		annotator_dto.CodegenBuildASTDeclName,
		annotator_dto.CodegenRenderDirectDeclName,
		annotator_dto.CodegenCustomTagsDeclName,
		annotator_dto.CodegenDeferredComponentsDeclName,
		annotator_dto.CodegenDirectBodyDeclName,
		annotator_dto.CodegenBodyStateDeclName,
		annotator_dto.CodegenBodyStatePoolDeclName,
		annotator_dto.CodegenBodyStateRecvVarName,
		annotator_dto.CodegenBufLocalVarName,
		annotator_dto.CodegenEmitCtxVarName,
		annotator_dto.CodegenSVGSymbolsDeclName,
		annotator_dto.CodegenSVGCatalogueQualifier,
	}

	// codegenReservedDeclPrefixes lists the prefixes of the counted names generated code
	// declares. A name is reserved when a run of digits is all that follows the prefix.
	codegenReservedDeclPrefixes = []string{
		annotator_dto.CodegenFetcherNamePrefix,
		annotator_dto.CodegenTempVarNamePrefix,
		annotator_dto.CodegenStaticNodeNamePrefix,
		annotator_dto.CodegenStaticAttrsNamePrefix,
		annotator_dto.CodegenLoopIterNamePrefix,
		annotator_dto.CodegenColdSVGMissNamePrefix,
		annotator_dto.CodegenColdHoleNamePrefix,
	}
)

// Imports returns the packages generated code references, with their qualifiers.
//
// Returns []annotator_dto.CodegenImport which is a fresh copy in path order.
func Imports() []annotator_dto.CodegenImport {
	return slices.Clone(codegenImports)
}

// codegenReservedQualifierPath reports the package generated code refers to by a
// qualifier.
//
// Takes qualifier (string) which is the local import name to look up.
//
// Returns string which is the package path generated code needs under that qualifier.
// Returns bool which is true when generated code uses the qualifier.
func codegenReservedQualifierPath(qualifier string) (string, bool) {
	for _, reserved := range codegenImports {
		if reserved.Qualifier == qualifier {
			return reserved.Path, true
		}
	}
	return "", false
}

// isCodegenReservedDeclName reports whether generated code may declare a package-level
// name itself.
//
// Takes name (string) which is the declared name to test.
//
// Returns bool which is true when a script declaring the name would collide with
// generated code.
func isCodegenReservedDeclName(name string) bool {
	if slices.Contains(codegenReservedDeclNames, name) {
		return true
	}
	for _, prefix := range codegenReservedDeclPrefixes {
		suffix, found := strings.CutPrefix(name, prefix)
		if found && isAllDigits(suffix) {
			return true
		}
	}
	return false
}

// FindViolations reports script names that conflict with generated imports or
// declarations.
//
// Imports are checked first, then package-level declarations in source order. An import
// may use a reserved qualifier for the same package. Methods are excluded because their
// names belong to their receivers.
//
// Takes file (*goast.File) which is the script AST, or nil to yield no violations.
//
// Returns []annotator_dto.CodegenViolation which lists the collisions, or nil when there
// are none.
func FindViolations(file *goast.File) []annotator_dto.CodegenViolation {
	if file == nil {
		return nil
	}
	violations := findImportViolations(file)
	for _, identifier := range declaredIdentifiers(file) {
		if isCodegenReservedDeclName(identifier.Name) {
			violations = append(violations, annotator_dto.CodegenViolation{
				Node:         identifier,
				Name:         identifier.Name,
				ImportPath:   "",
				ReservedPath: "",
			})
			continue
		}
		if reservedPath, reserved := codegenReservedQualifierPath(identifier.Name); reserved {
			violations = append(violations, annotator_dto.CodegenViolation{
				Node:         identifier,
				Name:         identifier.Name,
				ImportPath:   "",
				ReservedPath: reservedPath,
			})
		}
	}
	return violations
}

// findImportViolations lists the imports whose qualifier generated code uses for another
// package.
//
// Takes file (*goast.File) which is the script AST.
//
// Returns []annotator_dto.CodegenViolation which lists the colliding imports in source
// order.
func findImportViolations(file *goast.File) []annotator_dto.CodegenViolation {
	var violations []annotator_dto.CodegenViolation
	for _, spec := range importSpecs(file) {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		qualifier := importQualifier(spec, path)
		if qualifier == annotator_dto.CodegenSVGCatalogueQualifier && !strings.HasSuffix(path, "/dist/"+annotator_dto.CodegenSVGCatalogueQualifier) {
			violations = append(violations, annotator_dto.CodegenViolation{
				Node:         spec,
				Name:         qualifier,
				ImportPath:   path,
				ReservedPath: "dist/" + annotator_dto.CodegenSVGCatalogueQualifier,
			})
			continue
		}
		reservedPath, reserved := codegenReservedQualifierPath(qualifier)
		if !reserved || reservedPath == path {
			continue
		}
		violations = append(violations, annotator_dto.CodegenViolation{
			Node:         spec,
			Name:         qualifier,
			ImportPath:   path,
			ReservedPath: reservedPath,
		})
	}
	return violations
}

// importSpecs lists a script's import specs in source order, read from its declarations
// so a copied AST whose Imports field was not kept in step is read correctly.
//
// Takes file (*goast.File) which is the script AST.
//
// Returns []*goast.ImportSpec which are the script's imports.
func importSpecs(file *goast.File) []*goast.ImportSpec {
	var specs []*goast.ImportSpec
	for _, declaration := range file.Decls {
		genDecl, isGenDecl := declaration.(*goast.GenDecl)
		if !isGenDecl || genDecl.Tok != token.IMPORT {
			continue
		}
		for _, spec := range genDecl.Specs {
			if importSpec, ok := spec.(*goast.ImportSpec); ok {
				specs = append(specs, importSpec)
			}
		}
	}
	return specs
}

// importQualifier returns the local name an import is referenced by.
//
// Takes spec (*goast.ImportSpec) which is the import to name.
// Takes path (string) which is the unquoted import path.
//
// Returns string which is the explicit alias, or the package's assumed name.
func importQualifier(spec *goast.ImportSpec, path string) string {
	if spec.Name != nil {
		return spec.Name.Name
	}
	return goimportname.Assumed(path)
}

// declaredIdentifiers lists the identifiers a script declares at package level, in source
// order, excluding methods and imports.
//
// Takes file (*goast.File) which is the script AST.
//
// Returns []*goast.Ident which are the declared identifiers.
func declaredIdentifiers(file *goast.File) []*goast.Ident {
	identifiers := make([]*goast.Ident, 0, len(file.Decls))
	for _, declaration := range file.Decls {
		switch typed := declaration.(type) {
		case *goast.FuncDecl:
			if typed.Recv == nil && typed.Name != nil {
				identifiers = append(identifiers, typed.Name)
			}
		case *goast.GenDecl:
			if typed.Tok != token.IMPORT {
				identifiers = append(identifiers, genDeclIdentifiers(typed)...)
			}
		}
	}
	return identifiers
}

// genDeclIdentifiers lists the identifiers a const, var or type declaration binds.
//
// Takes declaration (*goast.GenDecl) which is the declaration to read.
//
// Returns []*goast.Ident which are the bound identifiers in source order.
func genDeclIdentifiers(declaration *goast.GenDecl) []*goast.Ident {
	var identifiers []*goast.Ident
	for _, spec := range declaration.Specs {
		switch typed := spec.(type) {
		case *goast.TypeSpec:
			if typed.Name != nil {
				identifiers = append(identifiers, typed.Name)
			}
		case *goast.ValueSpec:
			identifiers = append(identifiers, typed.Names...)
		}
	}
	return identifiers
}

// isAllDigits reports whether a string is one or more ASCII digits.
//
// Takes text (string) which is the string to test.
//
// Returns bool which is true when the string is a non-empty run of digits.
func isAllDigits(text string) bool {
	if text == "" {
		return false
	}
	for index := range len(text) {
		if text[index] < '0' || text[index] > '9' {
			return false
		}
	}
	return true
}
