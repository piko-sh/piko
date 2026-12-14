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

	"piko.sh/piko/internal/typefacts"
)

const (
	// unresolvedQualifierPath stands in the cache key for a qualifier the importer file does
	// not resolve. No import path contains it.
	unresolvedQualifierPath = "\x00"
)

// underlyingASTCacheKey identifies an alias lookup by its resolved packages and qualifier
// spellings. Importer scope contributes only when it affects resolution.
type underlyingASTCacheKey struct {
	// typeExprString retains the expression's original qualifiers so cached results preserve
	// their spelling.
	typeExprString string

	// qualifierPaths holds the import path each qualifier resolves to in the importer file,
	// in order of appearance, one per line.
	qualifierPaths string

	// scope describes the importer's own scope, or zero when the expression has no names
	// resolved in it.
	scope underlyingASTScope
}

// underlyingASTScope is the part of an importer's scope that unqualified names, and names
// qualified by the importer package's own name, resolve in.
type underlyingASTScope struct {
	// packagePath is the import path of the importer's package.
	packagePath string

	// unqualifiedPackagePath is the package unqualified names are looked up in, as
	// ResolveExprToNamedType resolves it from the importer package and file.
	unqualifiedPackagePath string

	// dotImportPath is the package the importer file dot-imports, or empty.
	dotImportPath string

	// aliasDeclaringFile is the importer file when it is an overlay file that declares a
	// type alias, whose declarations are read from that file alone, or empty otherwise.
	aliasDeclaringFile string
}

// underlyingASTCacheValue stores the cached result of alias resolution.
type underlyingASTCacheValue struct {
	// resolvedExprString is the string form of the resolved type expression.
	resolvedExprString string

	// resolvedFilePath is the path to the file where the resolved type is defined, or empty
	// when inImporterFile is set.
	resolvedFilePath string

	// inImporterFile is true when resolution never left the importer's file, so the result
	// is interpreted in whichever file asked.
	inImporterFile bool

	// unchanged is true when resolution returned the input expression itself.
	unchanged bool
}

// filePathFor returns the file the cached result is interpreted in for one importer.
//
// Takes importerFilePath (string) which is the file the query came from.
//
// Returns string which is the importer's file when resolution never left it, otherwise
// the file resolution reached.
func (value underlyingASTCacheValue) filePathFor(importerFilePath string) string {
	if value.inImporterFile {
		return importerFilePath
	}
	return value.resolvedFilePath
}

// newUnderlyingASTCacheValue builds the cache entry for a completed resolution, dropping
// the importer's file path when resolution never left it.
//
// Takes resolvedExprString (string) which is the resolved expression's text.
// Takes resolvedFilePath (string) which is the file resolution finished in.
// Takes inImporterFile (bool) which is true when resolution never left the importer file.
// Takes unchanged (bool) which is true when the input expression was returned as is.
//
// Returns underlyingASTCacheValue which holds no importer-specific path.
func newUnderlyingASTCacheValue(resolvedExprString, resolvedFilePath string, inImporterFile, unchanged bool) underlyingASTCacheValue {
	if inImporterFile {
		resolvedFilePath = ""
	}
	return underlyingASTCacheValue{
		resolvedExprString: resolvedExprString,
		resolvedFilePath:   resolvedFilePath,
		inImporterFile:     inImporterFile,
		unchanged:          unchanged,
	}
}

// underlyingASTCacheKeyOf builds the alias resolution cache key for an expression written
// in a file, resolving each qualifier the way alias resolution does.
//
// Takes expression (goast.Expr) which is the type expression as written.
// Takes expressionString (string) which is the expression's text form.
// Takes filePath (string) which is the file the expression is written in.
//
// Returns underlyingASTCacheKey which holds no importer file path unless the file's own
// alias declarations take part.
func (ti *TypeQuerier) underlyingASTCacheKeyOf(ctx context.Context, expression goast.Expr, expressionString, filePath string) underlyingASTCacheKey {
	packagePath := ti.lookupPackagePathForFile(filePath)
	collector := underlyingNameCollector{
		querier:        ti,
		packagePath:    packagePath,
		filePath:       filePath,
		ownPackageName: ti.packageNameOf(ctx, packagePath),
		qualifierPaths: strings.Builder{},
		usesOwnScope:   false,
	}
	goast.Inspect(expression, func(node goast.Node) bool {
		return collector.visit(ctx, node)
	})

	key := underlyingASTCacheKey{
		typeExprString: expressionString,
		qualifierPaths: collector.qualifierPaths.String(),
		scope:          underlyingASTScope{},
	}
	if collector.usesOwnScope {
		key.scope = ti.underlyingASTScopeOf(ctx, packagePath, filePath)
	}
	return key
}

// underlyingASTScopeOf describes the importer scope unqualified names resolve in.
//
// Takes packagePath (string) which is the importer's package.
// Takes filePath (string) which is the importer's file.
//
// Returns underlyingASTScope which mirrors the lookups ResolveExprToNamedType and
// resolveLocalAlias make for an unqualified name.
func (ti *TypeQuerier) underlyingASTScopeOf(ctx context.Context, packagePath, filePath string) underlyingASTScope {
	unqualifiedPackagePath, found := ti.resolvePackagePath(ctx, packagePath, packagePath, filePath)
	if !found {
		unqualifiedPackagePath = packagePath
	}
	scope := underlyingASTScope{
		packagePath:            packagePath,
		unqualifiedPackagePath: unqualifiedPackagePath,
		dotImportPath:          "",
		aliasDeclaringFile:     "",
	}
	if ti.packages != nil {
		if unqualifiedPackage, ok := ti.packages.Lookup(ctx, unqualifiedPackagePath); ok && unqualifiedPackage != nil {
			scope.dotImportPath = unqualifiedPackage.FileImports[filePath]["."]
		}
	}
	if ti.localFileDeclaresTypeAlias(filePath) {
		scope.aliasDeclaringFile = filePath
	}
	return scope
}

// packageNameOf returns the declared name of a package.
//
// Takes packagePath (string) which is the package's import path.
//
// Returns string which is the package name, or empty when the package is unknown.
func (ti *TypeQuerier) packageNameOf(ctx context.Context, packagePath string) string {
	if ti.packages == nil {
		return ""
	}
	if pkg, ok := ti.packages.Lookup(ctx, packagePath); ok && pkg != nil {
		return pkg.Name
	}
	return ""
}

// localFileDeclaresTypeAlias reports whether an overlay file declares any type alias,
// which resolveLocalAlias reads from that file alone.
//
// Takes filePath (string) which is the file to check.
//
// Returns bool which is true when the file is an overlay file with a type alias.
func (ti *TypeQuerier) localFileDeclaresTypeAlias(filePath string) bool {
	if declares, known := ti.localAliasFiles.Load(filePath); known {
		if declaresAlias, ok := declares.(bool); ok {
			return declaresAlias
		}
	}
	declaresAlias := false
	if file, ok := ti.localFiles.file(filePath); ok {
		for node := range goast.Preorder(file) {
			if typeSpec, isTypeSpec := node.(*goast.TypeSpec); isTypeSpec && typeSpec.Assign.IsValid() {
				declaresAlias = true
				break
			}
		}
	}
	ti.localAliasFiles.Store(filePath, declaresAlias)
	return declaresAlias
}

// underlyingNameCollector walks a type expression, recording the import path of each
// qualifier and whether any name resolves in the importer's own scope.
type underlyingNameCollector struct {
	// querier resolves qualifiers.
	querier *TypeQuerier

	// packagePath is the importer's package.
	packagePath string

	// filePath is the importer's file.
	filePath string

	// ownPackageName is the importer package's name. A qualifier spelt this way is read as
	// an unqualified name by local alias lookup.
	ownPackageName string

	// qualifierPaths receives one resolved import path per qualifier.
	qualifierPaths strings.Builder

	// usesOwnScope is set when a name resolves in the importer's own scope.
	usesOwnScope bool
}

// visit records one node of the expression for goast.Inspect.
//
// Takes node (goast.Node) which is the node being visited.
//
// Returns bool which is false for names, whose children need no visit.
func (collector *underlyingNameCollector) visit(ctx context.Context, node goast.Node) bool {
	switch typed := node.(type) {
	case *goast.SelectorExpr:
		qualifier, isIdent := typed.X.(*goast.Ident)
		if !isIdent {
			return true
		}
		collector.recordQualifier(ctx, qualifier.Name)
		return false
	case *goast.Ident:
		if !typefacts.IsPredeclared(typed.Name) {
			collector.usesOwnScope = true
		}
		return false
	}
	return true
}

// recordQualifier appends the import path a qualifier resolves to.
//
// Takes qualifier (string) which is the qualifier as written.
func (collector *underlyingNameCollector) recordQualifier(ctx context.Context, qualifier string) {
	if qualifier == collector.ownPackageName {
		collector.usesOwnScope = true
	}
	packagePath, found := collector.querier.resolvePackagePath(ctx, qualifier, collector.packagePath, collector.filePath)
	if !found {
		packagePath = unresolvedQualifierPath
	}
	collector.qualifierPaths.WriteString(packagePath)
	collector.qualifierPaths.WriteString("\n")
}
