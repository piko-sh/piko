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

package quickpackages

import (
	"encoding/hex"
	"fmt"
	"go/token"
	"go/types"
	"maps"

	"github.com/cespare/xxhash/v2"
)

// importeeTable holds the shared *types.Package for each import path.
//
// A rechecked root replaces the shared package only if its API digest changes. Unchanged
// importers keep the same objects and positions. A changed API triggers rechecking of
// dependent roots.
type importeeTable struct {
	// packages maps each import path to its importee.
	packages map[string]*types.Package

	// digests caches the API digest of importees by import path.
	digests map[string]string
}

// newImporteeTable creates a table over a load's packages.
//
// Takes packagesByPath (map[string]*loaderPkg) which holds every loaded package.
//
// Returns *importeeTable which maps each loaded path to its package.
func newImporteeTable(packagesByPath map[string]*loaderPkg) *importeeTable {
	table := &importeeTable{
		packages: make(map[string]*types.Package, len(packagesByPath)),
		digests:  make(map[string]string),
	}
	for path, listed := range packagesByPath {
		if listed.Types != nil {
			table.packages[path] = listed.Types
		}
	}
	return table
}

// clone returns a copy a reload stages its replacements in.
//
// Returns *importeeTable which shares the packages but not the maps.
func (t *importeeTable) clone() *importeeTable {
	return &importeeTable{packages: maps.Clone(t.packages), digests: maps.Clone(t.digests)}
}

// lookup returns the importee for a resolved import path.
//
// Takes path (string) which is the resolved import path.
//
// Returns *types.Package which is the importee, or nil when the path is unknown.
func (t *importeeTable) lookup(path string) *types.Package {
	return t.packages[path]
}

// sameAPI reports whether a re-checked package has the importee's API digest.
//
// Takes fileSet (*token.FileSet) which resolves both packages' positions.
// Takes path (string) which is the package's import path.
// Takes checked (*types.Package) which is the re-checked package.
//
// Returns bool which is true when both digests are known and equal.
func (t *importeeTable) sameAPI(fileSet *token.FileSet, path string, checked *types.Package) bool {
	importeeDigest, cached := t.digests[path]
	if !cached {
		importeeDigest = apiDigest(fileSet, t.packages[path])
		t.digests[path] = importeeDigest
	}
	return importeeDigest != "" && importeeDigest == apiDigest(fileSet, checked)
}

// replace makes a re-checked package the importee for its path.
//
// Takes path (string) which is the package's import path.
// Takes checked (*types.Package) which is the re-checked package.
func (t *importeeTable) replace(path string, checked *types.Package) {
	t.packages[path] = checked
	delete(t.digests, path)
}

// apiDigest hashes the declarations a package exports and the declarations they reach,
// with the line and column of each.
//
// Function bodies are not hashed, so an edit inside one keeps the digest unless it moves
// a declaration. Moving one changes it, as importers report the declaration's position.
//
// Takes fileSet (*token.FileSet) which resolves the package's positions.
// Takes pkg (*types.Package) which is the package.
//
// Returns digest (string) which is empty for a nil package or if hashing panics.
func apiDigest(fileSet *token.FileSet, pkg *types.Package) (digest string) {
	if pkg == nil {
		return ""
	}
	defer func() {
		if recover() != nil {
			digest = ""
		}
	}()
	walker := &apiWalker{
		fileSet:   fileSet,
		pkg:       pkg,
		hasher:    xxhash.New(),
		qualifier: func(other *types.Package) string { return other.Path() },
		seen:      make(map[types.Type]bool),
	}
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		if token.IsExported(name) {
			walker.object(scope.Lookup(name))
		}
	}
	return hex.EncodeToString(walker.hasher.Sum(nil))
}

// apiWalker hashes a package's declarations, each with its position, following the types
// they mention to the declarations of the same package those reach.
type apiWalker struct {
	// fileSet resolves positions.
	fileSet *token.FileSet

	// pkg is the package whose declarations are hashed.
	pkg *types.Package

	// hasher receives the declarations.
	hasher *xxhash.Digest

	// qualifier names other packages by import path.
	qualifier types.Qualifier

	// seen marks the types already walked, so recursive types end.
	seen map[types.Type]bool
}

// object hashes one declaration, its position and what its type reaches.
//
// Takes object (types.Object) which is the declaration.
func (w *apiWalker) object(object types.Object) {
	position := w.fileSet.Position(object.Pos())
	_, _ = fmt.Fprintf(w.hasher, "%s @%s:%d:%d\n", types.ObjectString(object, w.qualifier), position.Filename, position.Line, position.Column)
	if constant, isConstant := object.(*types.Const); isConstant {
		_, _ = fmt.Fprintf(w.hasher, "= %s\n", constant.Val().ExactString())
	}
	w.walk(object.Type())
}

// walk follows a type to the declarations of the package it reaches.
//
// Takes typ (types.Type) which is the type.
func (w *apiWalker) walk(typ types.Type) {
	if typ == nil || w.seen[typ] {
		return
	}
	w.seen[typ] = true
	switch typ := typ.(type) {
	case *types.Named:
		w.named(typ)
	case *types.Alias:
		if typ.Obj().Pkg() == w.pkg {
			w.object(typ.Obj())
		}
		w.walk(typ.Rhs())
	case *types.Struct:
		for field := range typ.Fields() {
			w.object(field)
		}
	case *types.Interface:
		for method := range typ.ExplicitMethods() {
			w.object(method)
		}
		for embedded := range typ.EmbeddedTypes() {
			w.walk(embedded)
		}
	case *types.Signature:
		w.signature(typ)
	case *types.Pointer:
		w.walk(typ.Elem())
	case *types.Slice:
		w.walk(typ.Elem())
	case *types.Array:
		w.walk(typ.Elem())
	case *types.Chan:
		w.walk(typ.Elem())
	case *types.Map:
		w.walk(typ.Key())
		w.walk(typ.Elem())
	case *types.TypeParam:
		w.walk(typ.Constraint())
	case *types.Union:
		for term := range typ.Terms() {
			w.walk(term.Type())
		}
	}
}

// named hashes a named type of the package, its methods and its underlying type. Named
// types of other packages are left to their own digests.
//
// Takes named (*types.Named) which is the type.
func (w *apiWalker) named(named *types.Named) {
	if named.Obj().Pkg() != w.pkg {
		for argument := range named.TypeArgs().Types() {
			w.walk(argument)
		}
		return
	}
	named = named.Origin()
	w.object(named.Obj())
	for parameter := range named.TypeParams().TypeParams() {
		w.object(parameter.Obj())
	}
	for method := range named.Methods() {
		w.object(method)
	}
	w.walk(named.Underlying())
}

// signature hashes a signature's parameters and results with their positions.
//
// Takes signature (*types.Signature) which is the signature.
func (w *apiWalker) signature(signature *types.Signature) {
	for parameter := range signature.TypeParams().TypeParams() {
		w.object(parameter.Obj())
	}
	for _, tuple := range []*types.Tuple{signature.Params(), signature.Results()} {
		for variable := range tuple.Variables() {
			w.object(variable)
		}
	}
}
