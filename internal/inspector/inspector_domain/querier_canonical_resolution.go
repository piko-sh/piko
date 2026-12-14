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

	"piko.sh/goastutil"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/typefacts"
)

const (
	// qualifiedKeysBufferSize is how many named types of one canonical type string are
	// listed on the stack before the list moves to the heap.
	qualifiedKeysBufferSize = 8
)

// ResolveCanonicalNamedType looks up a named type using the canonical identity recorded
// for the same expression. It rejects type aliases to avoid reusing an identity after
// alias expansion.
//
// Takes expression (goast.Expr) which is the alias-qualified type expression.
// Takes canonical (string) which is the canonical type string recorded with it.
//
// Returns *inspector_dto.Type which is the named type, or nil for a predeclared type.
// Returns string which is the package qualifier written in the expression, or the
// declaring package's name when the expression is unqualified.
// Returns bool which is false when the canonical string is absent, does not describe the
// expression, or names a type alias or a type the data does not hold. The caller then
// resolves the expression from its source file.
func (ti *TypeQuerier) ResolveCanonicalNamedType(ctx context.Context, expression goast.Expr, canonical string) (*inspector_dto.Type, string, bool) {
	named, pkg, qualifier, ok := ti.canonicalNamedType(ctx, expression, canonical)
	if !ok || named == nil {
		return nil, "", ok
	}
	if qualifier == "" {
		return named, pkg.Name, true
	}
	return named, qualifier, true
}

// canonicalNamedType finds the named type at the head of an expression through the
// canonical type string recorded for that same expression.
//
// Takes expression (goast.Expr) which is the alias-qualified type expression.
// Takes canonical (string) which is the canonical type string recorded with it.
//
// Returns *inspector_dto.Type which is the named type, or nil for a predeclared type.
// Returns *inspector_dto.Package which is the declaring package, or nil.
// Returns string which is the qualifier written in the expression.
// Returns bool which is false when the canonical string cannot vouch for the expression
// or names a type alias or an unknown type.
func (ti *TypeQuerier) canonicalNamedType(ctx context.Context, expression goast.Expr, canonical string) (*inspector_dto.Type, *inspector_dto.Package, string, bool) {
	if expression == nil || canonical == "" || ti.packages == nil {
		return nil, nil, "", false
	}
	typeName, qualifier, ok := DeconstructTypeExpr(expression)
	if !ok || !typefacts.SameShape(goastutil.ASTToTypeString(expression), canonical) {
		return nil, nil, "", false
	}
	key, ok := canonicalHeadKey(canonical)
	if !ok || key.Name != typeName {
		return nil, nil, "", false
	}
	if key.PackagePath == "" {
		return nil, nil, qualifier, true
	}
	pkg, found := ti.packages.Lookup(ctx, key.PackagePath)
	if !found || pkg == nil {
		return nil, nil, "", false
	}
	named, found := pkg.NamedTypes[key.Name]
	if !found || named == nil || named.IsAlias {
		return nil, nil, "", false
	}
	return named, pkg, qualifier, true
}

// ResolveCanonicalUnderlyingAST resolves a type expression from its canonical identity
// when every named type is known, none is an alias and qualifiers use declared package
// names. It qualifies bare names when the identity places them in a single package.
//
// Takes expression (goast.Expr) which is the alias-qualified type expression.
// Takes canonical (string) which is the canonical type string recorded with it.
//
// Returns goast.Expr which is the expression, with unqualified names qualified.
// Returns bool which is false when the canonical string cannot vouch for the expression.
// The caller then resolves it from its source file.
func (ti *TypeQuerier) ResolveCanonicalUnderlyingAST(ctx context.Context, expression goast.Expr, canonical string) (goast.Expr, bool) {
	if expression == nil || canonical == "" || ti.packages == nil {
		return nil, false
	}
	plain := goastutil.ASTToTypeString(expression)
	if !typefacts.SameShape(plain, canonical) {
		return nil, false
	}
	if !ti.namesNoAlias(ctx, canonical) {
		return nil, false
	}
	qualifierPaths, ok := typefacts.QualifierPaths(plain, canonical)
	if !ok {
		return ti.qualifyBareOwnPackageNames(ctx, expression, canonical)
	}
	for qualifier, packagePath := range qualifierPaths {
		pkg, found := ti.packages.Lookup(ctx, packagePath)
		if !found || pkg == nil || pkg.Name != qualifier {
			return nil, false
		}
	}
	return expression, true
}

// qualifyBareOwnPackageNames qualifies bare type names when all named types belong to one
// package.
//
// Takes expression (goast.Expr) which contains the unqualified names.
// Takes canonical (string) which identifies the types by import path.
//
// Returns goast.Expr which uses the package's declared name.
// Returns bool which is false when no single package can be identified, a qualifier names
// another package or the expression is unsupported.
func (ti *TypeQuerier) qualifyBareOwnPackageNames(ctx context.Context, expression goast.Expr, canonical string) (goast.Expr, bool) {
	var buffer [qualifiedKeysBufferSize]typefacts.TypeKey
	keys, ok := typefacts.AppendQualifiedKeys(buffer[:0], canonical)
	if !ok || len(keys) == 0 {
		return nil, false
	}
	packagePath := keys[0].PackagePath
	for _, key := range keys[1:] {
		if key.PackagePath != packagePath {
			return nil, false
		}
	}
	pkg, found := ti.packages.Lookup(ctx, packagePath)
	if !found || pkg == nil || pkg.Name == "" {
		return nil, false
	}
	return qualifyBareNames(expression, pkg.Name)
}

// qualifyBareNames rewrites every unqualified, non-predeclared name in a type expression
// as qualifier.name, leaving names already qualified by qualifier as they are.
//
// Takes expression (goast.Expr) which is the type expression.
// Takes qualifier (string) which is the package name to qualify by.
//
// Returns goast.Expr which is the rewritten expression.
// Returns bool which is false for a shape that is not covered or a name qualified by
// another package.
func qualifyBareNames(expression goast.Expr, qualifier string) (goast.Expr, bool) {
	switch typed := expression.(type) {
	case *goast.Ident:
		if typefacts.IsPredeclared(typed.Name) {
			return typed, true
		}
		return &goast.SelectorExpr{X: goast.NewIdent(qualifier), Sel: goast.NewIdent(typed.Name)}, true
	case *goast.SelectorExpr:
		written, isIdent := typed.X.(*goast.Ident)
		return typed, isIdent && written.Name == qualifier
	case *goast.StarExpr:
		element, ok := qualifyBareNames(typed.X, qualifier)
		return &goast.StarExpr{X: element}, ok
	case *goast.ArrayType:
		element, ok := qualifyBareNames(typed.Elt, qualifier)
		return &goast.ArrayType{Len: typed.Len, Elt: element}, ok
	case *goast.MapType:
		key, keyOK := qualifyBareNames(typed.Key, qualifier)
		value, valueOK := qualifyBareNames(typed.Value, qualifier)
		return &goast.MapType{Key: key, Value: value}, keyOK && valueOK
	}
	return nil, false
}

// ResolveCanonicalUnderlyingASTWithContext resolves a type expression from its canonical
// identity and identifies the file in which to interpret the result.
//
// A pointer, slice, array or instantiation of a named type uses that type's declaring
// file. Other expressions keep the importer's file.
//
// Takes expression (goast.Expr) which is the alias-qualified type expression.
// Takes canonical (string) which is the canonical type string recorded with it.
// Takes importerFilePath (string) which is the file the expression was resolved from.
//
// Returns goast.Expr which is the expression.
// Returns string which is the file context for the expression.
// Returns bool which is false when the canonical string cannot vouch for the expression.
func (ti *TypeQuerier) ResolveCanonicalUnderlyingASTWithContext(ctx context.Context, expression goast.Expr, canonical, importerFilePath string) (goast.Expr, string, bool) {
	resolved, ok := ti.ResolveCanonicalUnderlyingAST(ctx, expression, canonical)
	if !ok {
		return nil, "", false
	}
	base := extractBaseTypeExpr(expression)
	if base == nil || base == expression {
		return resolved, importerFilePath, true
	}
	key, ok := canonicalHeadKey(canonical)
	if !ok || key.PackagePath == "" {
		return resolved, importerFilePath, true
	}
	if named := ti.LookupNamed(ctx, key.PackagePath, key.Name); named != nil && named.DefinedInFilePath != "" {
		return resolved, named.DefinedInFilePath, true
	}
	return resolved, importerFilePath, true
}

// canonicalHeadKey returns the named type at the head of a canonical type string, after
// the pointer, slice, array, channel and parenthesis wrappers DeconstructTypeExpr looks
// through.
//
// Takes canonical (string) which is a canonical type string.
//
// Returns typefacts.TypeKey which identifies the head type.
// Returns bool which is false when the head is not a named or predeclared type.
func canonicalHeadKey(canonical string) (typefacts.TypeKey, bool) {
	head := canonical
	for {
		stripped := stripCanonicalWrapper(head)
		if stripped == head {
			break
		}
		head = stripped
	}
	return typefacts.KeyOfCanonical(head)
}

// stripCanonicalWrapper removes one outer pointer, slice, array, channel or parenthesis
// wrapper from a canonical type string.
//
// Takes canonical (string) which is a canonical type string.
//
// Returns string which is the wrapped element, or the string unchanged when it has no
// such wrapper.
func stripCanonicalWrapper(canonical string) string {
	for _, prefix := range []string{"*", "[]", "<-chan ", "chan<- ", "chan "} {
		if rest, found := strings.CutPrefix(canonical, prefix); found {
			return rest
		}
	}
	if inner, found := strings.CutPrefix(canonical, "("); found && strings.HasSuffix(inner, ")") {
		return strings.TrimSuffix(inner, ")")
	}
	if rest, found := strings.CutPrefix(canonical, "["); found {
		if length, element, found := strings.Cut(rest, "]"); found && length != "" && strings.Trim(length, "0123456789") == "" {
			return element
		}
	}
	return canonical
}

// namesNoAlias reports whether every named type a canonical type string refers to is
// known and is not a type alias, so alias resolution has nothing to rewrite.
//
// Takes canonical (string) which is a canonical type string.
//
// Returns bool which is true when no named type in it is an alias or unknown.
func (ti *TypeQuerier) namesNoAlias(ctx context.Context, canonical string) bool {
	var buffer [qualifiedKeysBufferSize]typefacts.TypeKey
	keys, ok := typefacts.AppendQualifiedKeys(buffer[:0], canonical)
	if !ok {
		return false
	}
	for _, key := range keys {
		named := ti.LookupNamed(ctx, key.PackagePath, key.Name)
		if named == nil || named.IsAlias {
			return false
		}
	}
	return true
}
