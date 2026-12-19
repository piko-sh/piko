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

// CanonicalTypeStringOf resolves the package names in a source expression to full import
// paths using the declaring file's imports and the importer's own package.
//
// Takes expression (goast.Expr) which is the type expression as written.
// Takes importerPackagePath (string) which is the package the expression is written in.
// Takes importerFilePath (string) which is the file the expression is written in.
//
// Returns string which is the canonical type string, or empty when a qualifier does not
// resolve or the expression has a shape the canonical form does not cover (function,
// struct and interface literals).
func (ti *TypeQuerier) CanonicalTypeStringOf(ctx context.Context, expression goast.Expr, importerPackagePath, importerFilePath string) string {
	if expression == nil || ti.packages == nil {
		return ""
	}
	scope := canonicalSourceScope{querier: ti, packagePath: importerPackagePath, filePath: importerFilePath}
	var builder strings.Builder
	if !scope.write(ctx, &builder, expression) {
		return ""
	}
	return builder.String()
}

// canonicalSourceScope renders user-written type expressions in canonical form for one
// file of one package.
type canonicalSourceScope struct {
	// querier resolves qualifiers and declared names.
	querier *TypeQuerier

	// packagePath is the import path of the package the expression is written in.
	packagePath string

	// filePath is the file the expression is written in.
	filePath string
}

// write renders an expression in canonical form.
//
// Takes builder (*strings.Builder) which receives the rendering.
// Takes expression (goast.Expr) which is the type expression as written.
//
// Returns bool which is false when a name cannot be placed in a package or the shape is
// not covered.
func (scope canonicalSourceScope) write(ctx context.Context, builder *strings.Builder, expression goast.Expr) bool {
	switch typed := expression.(type) {
	case *goast.Ident:
		return scope.writeIdent(ctx, builder, typed.Name)
	case *goast.SelectorExpr:
		return scope.writeSelector(ctx, builder, typed)
	case *goast.StarExpr:
		builder.WriteString("*")
		return scope.write(ctx, builder, typed.X)
	case *goast.ArrayType:
		return scope.writeArray(ctx, builder, typed)
	case *goast.MapType:
		builder.WriteString("map[")
		if !scope.write(ctx, builder, typed.Key) {
			return false
		}
		builder.WriteString("]")
		return scope.write(ctx, builder, typed.Value)
	case *goast.IndexExpr:
		return scope.writeInstantiation(ctx, builder, typed.X, []goast.Expr{typed.Index})
	case *goast.IndexListExpr:
		return scope.writeInstantiation(ctx, builder, typed.X, typed.Indices)
	}
	return false
}

// writeIdent preserves predeclared names and qualifies names declared by the package or a
// dot import with their import paths.
//
// Takes builder (*strings.Builder) which receives the rendering.
// Takes name (string) which is the name as written.
//
// Returns bool which is false for any other name, such as a type parameter.
func (scope canonicalSourceScope) writeIdent(ctx context.Context, builder *strings.Builder, name string) bool {
	if typefacts.IsPredeclared(name) {
		builder.WriteString(name)
		return true
	}
	packagePath := ""
	if scope.querier.LookupNamed(ctx, scope.packagePath, name) != nil {
		packagePath = scope.packagePath
	} else if named, _ := scope.querier.findNamedTypeInDotPackage(ctx, name, scope.packagePath, scope.filePath); named != nil {
		packagePath = named.PackagePath
	}
	if packagePath == "" {
		return false
	}
	builder.WriteString(packagePath)
	builder.WriteString(".")
	builder.WriteString(name)
	return true
}

// writeSelector renders a qualified name with the qualifier replaced by the import path
// it names in the file.
//
// Takes builder (*strings.Builder) which receives the rendering.
// Takes selector (*goast.SelectorExpr) which is the qualified name as written.
//
// Returns bool which is false when the qualifier is not imported by the file.
func (scope canonicalSourceScope) writeSelector(ctx context.Context, builder *strings.Builder, selector *goast.SelectorExpr) bool {
	qualifier, isIdent := selector.X.(*goast.Ident)
	if !isIdent {
		return false
	}
	packagePath := scope.querier.qualifierPath(ctx, qualifier.Name, scope.packagePath, scope.filePath)
	if packagePath == "" {
		return false
	}
	builder.WriteString(packagePath)
	builder.WriteString(".")
	builder.WriteString(selector.Sel.Name)
	return true
}

// writeArray renders a slice or a fixed-length array.
//
// Takes builder (*strings.Builder) which receives the rendering.
// Takes array (*goast.ArrayType) which is the array type as written.
//
// Returns bool which is false when the length is not a literal or the element cannot be
// rendered.
func (scope canonicalSourceScope) writeArray(ctx context.Context, builder *strings.Builder, array *goast.ArrayType) bool {
	builder.WriteString("[")
	if array.Len != nil {
		length, isLiteral := array.Len.(*goast.BasicLit)
		if !isLiteral {
			return false
		}
		builder.WriteString(length.Value)
	}
	builder.WriteString("]")
	return scope.write(ctx, builder, array.Elt)
}

// writeInstantiation renders a generic type with its type arguments.
//
// Takes builder (*strings.Builder) which receives the rendering.
// Takes base (goast.Expr) which is the generic type.
// Takes arguments ([]goast.Expr) which are the type arguments.
//
// Returns bool which is false when any part cannot be rendered.
func (scope canonicalSourceScope) writeInstantiation(ctx context.Context, builder *strings.Builder, base goast.Expr, arguments []goast.Expr) bool {
	if !scope.write(ctx, builder, base) {
		return false
	}
	builder.WriteString("[")
	for position, argument := range arguments {
		if position > 0 {
			builder.WriteString(", ")
		}
		if !scope.write(ctx, builder, argument) {
			return false
		}
	}
	builder.WriteString("]")
	return true
}

// qualifierPath maps a file's import alias, imported package name or own package name to
// its import path.
//
// Takes qualifier (string) which is the qualifier as written.
// Takes importerPackagePath (string) which is the package the file belongs to.
// Takes importerFilePath (string) which is the file.
//
// Returns string which is the import path, or empty when the qualifier is unknown.
func (ti *TypeQuerier) qualifierPath(ctx context.Context, qualifier, importerPackagePath, importerFilePath string) string {
	importerPackage, ok := ti.getImporterPackage(ctx, importerPackagePath)
	if !ok {
		return ""
	}
	if path, found := ti.resolveFromFileScope(ctx, qualifier, importerPackage, importerFilePath); found {
		return path
	}
	if importerPackage.Name == qualifier {
		return importerPackage.Path
	}
	return ""
}
